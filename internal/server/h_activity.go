package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	siteActivitiesCacheKey = "site_activities_v1"
	siteActivitiesCacheTTL = 3 * time.Minute
	siteActivitiesTimeout  = 10 * time.Second
)

var (
	reActivityTopicID     = regexp.MustCompile(`^[A-Za-z0-9_-]{3,80}$`)
	reActivityTitlePrefix = regexp.MustCompile(`^活动贴[：:]\s*`)
)

type siteActivityItem struct {
	ID            string `json:"id"`
	Title         string `json:"title"`
	RawTitle      string `json:"rawTitle,omitempty"`
	Summary       string `json:"summary,omitempty"`
	Category      string `json:"category,omitempty"`
	CategoryLabel string `json:"categoryLabel,omitempty"`
	CoverImage    string `json:"coverImage,omitempty"`
	URL           string `json:"url,omitempty"`
	Href          string `json:"href"`
	ReplyCount    int    `json:"replyCount,omitempty"`
	MarkedAtMs    int64  `json:"markedAtMs,omitempty"`
}

type siteActivitiesFeed struct {
	SiteBase         string             `json:"siteBase"`
	CachedAt         time.Time          `json:"cachedAt"`
	Offline          bool               `json:"offline,omitempty"`
	Stale            bool               `json:"stale,omitempty"`
	ActiveActivity   *siteActivityItem  `json:"activeActivity"`
	ActiveActivities []siteActivityItem `json:"activeActivities"`
}

func normalizeSiteActivity(base string, raw siteActivityItem) (siteActivityItem, bool) {
	id := strings.TrimSpace(raw.ID)
	if id == "" || !reActivityTopicID.MatchString(id) {
		return siteActivityItem{}, false
	}
	rawTitle := strings.TrimSpace(raw.RawTitle)
	title := strings.TrimSpace(raw.Title)
	if rawTitle == "" {
		rawTitle = title
	}
	if title == "" {
		title = rawTitle
	}
	title = strings.TrimSpace(reActivityTitlePrefix.ReplaceAllString(title, ""))
	if title == "" {
		title = rawTitle
	}
	if title == "" {
		return siteActivityItem{}, false
	}
	href := discoveryLink(base, "work", id)
	u := strings.TrimSpace(raw.URL)
	if u == "" {
		u = "/t/" + url.PathEscape(id)
	}
	return siteActivityItem{
		ID:            id,
		Title:         title,
		RawTitle:      rawTitle,
		Summary:       strings.TrimSpace(raw.Summary),
		Category:      strings.TrimSpace(raw.Category),
		CategoryLabel: strings.TrimSpace(raw.CategoryLabel),
		CoverImage:    strings.TrimSpace(raw.CoverImage),
		URL:           u,
		Href:          href,
		ReplyCount:    max(0, raw.ReplyCount),
		MarkedAtMs:    max(int64(0), raw.MarkedAtMs),
	}, true
}

func (s *Server) fetchSiteActivities(ctx context.Context, base string) (siteActivitiesFeed, bool) {
	if s.Site == nil || strings.TrimSpace(base) == "" {
		return siteActivitiesFeed{}, false
	}
	ctx, cancel := context.WithTimeout(ctx, siteActivitiesTimeout)
	defer cancel()

	var items []siteActivityItem
	fetched := false

	// Primary fast path: lightweight 60s-cached community pulse endpoint (handraw-web#1024).
	var pulseRes struct {
		OK             bool              `json:"ok"`
		ActiveActivity *siteActivityItem `json:"activeActivity"`
	}
	if err := s.Site.Public(ctx, http.MethodGet, "/api/community/pulse", nil, &pulseRes); err == nil {
		fetched = true
		if pulseRes.ActiveActivity != nil {
			if norm, ok := normalizeSiteActivity(base, *pulseRes.ActiveActivity); ok {
				items = append(items, norm)
			}
		}
	}

	// Fallback / secondary path when pulse didn't succeed: /api/boot?surface=discover.
	if !fetched {
		var bootRes struct {
			ActiveActivity   *siteActivityItem  `json:"activeActivity"`
			ActiveActivities []siteActivityItem `json:"activeActivities"`
		}
		if err := s.Site.Public(ctx, http.MethodGet, "/api/boot?surface=discover", nil, &bootRes); err == nil {
			fetched = true
			seen := map[string]bool{}
			for _, raw := range bootRes.ActiveActivities {
				if norm, ok := normalizeSiteActivity(base, raw); ok && !seen[norm.ID] {
					seen[norm.ID] = true
					items = append(items, norm)
				}
			}
			if bootRes.ActiveActivity != nil {
				if norm, ok := normalizeSiteActivity(base, *bootRes.ActiveActivity); ok && !seen[norm.ID] {
					items = append([]siteActivityItem{norm}, items...)
				}
			}
		}
	}

	if !fetched {
		return siteActivitiesFeed{}, false
	}
	if items == nil {
		items = []siteActivityItem{}
	}
	var primary *siteActivityItem
	if len(items) > 0 {
		cp := items[0]
		primary = &cp
	}
	feed := siteActivitiesFeed{
		SiteBase:         base,
		CachedAt:         time.Now(),
		ActiveActivity:   primary,
		ActiveActivities: items,
	}
	if s.DB != nil {
		_ = s.DB.SetKV(siteActivitiesCacheKey, feed)
	}
	return feed, true
}

func (s *Server) refreshSiteActivitiesAsync(base string) {
	s.activitiesRefreshMu.Lock()
	if s.activitiesRefreshing {
		s.activitiesRefreshMu.Unlock()
		return
	}
	s.activitiesRefreshing = true
	s.activitiesRefreshMu.Unlock()

	go func() {
		defer func() {
			s.activitiesRefreshMu.Lock()
			s.activitiesRefreshing = false
			s.activitiesRefreshMu.Unlock()
		}()
		feed, ok := s.fetchSiteActivities(context.Background(), base)
		if ok {
			actID := ""
			if feed.ActiveActivity != nil {
				actID = feed.ActiveActivity.ID
			}
			s.Emit("activities_updated", map[string]any{
				"count":            len(feed.ActiveActivities),
				"activeActivityId": actID,
			})
		}
	}()
}

// siteActivities serves GET /api/site/activities (SWR-cached active community activities, #939).
func (s *Server) siteActivities(_ http.ResponseWriter, r *http.Request) (any, error) {
	base := ""
	if s.Site != nil {
		base = strings.TrimSpace(s.Site.Base())
	}
	forceRefresh := r.URL.Query().Get("refresh") == "1"
	var cached siteActivitiesFeed
	hasCache := false
	if s.DB != nil && base != "" {
		if s.DB.GetKV(siteActivitiesCacheKey, &cached) == nil && cached.SiteBase == base && cached.ActiveActivities != nil {
			hasCache = true
		}
	}
	if !forceRefresh && hasCache && time.Since(cached.CachedAt) < siteActivitiesCacheTTL {
		return cached, nil
	}
	if !forceRefresh && r.URL.Query().Get("swr") == "1" && hasCache {
		s.refreshSiteActivitiesAsync(base)
		staleCopy := cached
		staleCopy.Stale = true
		return staleCopy, nil
	}
	feed, ok := s.fetchSiteActivities(r.Context(), base)
	if !ok {
		if hasCache {
			cached.Offline = true
			return cached, nil
		}
		return siteActivitiesFeed{
			SiteBase:         base,
			Offline:          true,
			ActiveActivity:   nil,
			ActiveActivities: []siteActivityItem{},
		}, nil
	}
	return feed, nil
}

type siteActivitySubmitRequest struct {
	ImagePath     string `json:"imagePath"`
	Text          string `json:"text"`
	SharedPrompt  string `json:"sharedPrompt"`
	IncludePrompt bool   `json:"includePrompt"`
	MountedStyle  string `json:"mountedStyle"`
	MountedLayout string `json:"mountedLayout"`
}

func detectImageMimeByExt(absPath string) string {
	switch strings.ToLower(filepath.Ext(absPath)) {
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".webp":
		return "image/webp"
	case ".gif":
		return "image/gif"
	case ".bmp":
		return "image/bmp"
	case ".avif":
		return "image/avif"
	default:
		if mt := mime.TypeByExtension(filepath.Ext(absPath)); strings.HasPrefix(mt, "image/") {
			return mt
		}
		return "image/png"
	}
}

// siteActivitySubmit handles POST /api/site/activities/{id}/submit (#939).
// Uploads an optional local work image to /api/studio/uploads (cat="forum") and posts
// directly to /api/forum/topics/{id}/replies with optional opt-in sharedPrompt.
func (s *Server) siteActivitySubmit(_ http.ResponseWriter, r *http.Request) (any, error) {
	if s.Site == nil || !s.Site.LoggedIn() {
		return nil, &apiError{Status: 401, Msg: "请先登录手绘风账号后再一键投稿", Code: "auth_required"}
	}
	topicID := strings.TrimSpace(r.PathValue("id"))
	if !reActivityTopicID.MatchString(topicID) {
		return nil, bad("无效的活动帖子编号")
	}

	var req siteActivitySubmitRequest
	if err := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 256<<10)).Decode(&req); err != nil {
		return nil, bad("请求格式错误：" + err.Error())
	}

	rawImgPath := strings.TrimSpace(req.ImagePath)
	text := strings.TrimSpace(req.Text)
	sharedPrompt := ""
	if req.IncludePrompt {
		sharedPrompt = strings.TrimSpace(req.SharedPrompt)
		if len([]rune(sharedPrompt)) > 4000 {
			sharedPrompt = string([]rune(sharedPrompt)[:4000])
		}
	}
	if rawImgPath == "" && len([]rune(text)) < 2 {
		return nil, bad("请先选择一张本地图片，或填写至少 2 个字的回复内容")
	}
	if len([]rune(text)) > 3000 {
		text = string([]rune(text)[:3000])
	}

	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()

	var uploadedURLs []string
	if rawImgPath != "" {
		// Reject explicit path traversal segments on relative inputs before resolving.
		if !filepath.IsAbs(rawImgPath) && !strings.HasPrefix(rawImgPath, "/files/") {
			for _, seg := range strings.Split(strings.ReplaceAll(rawImgPath, "\\", "/"), "/") {
				if seg == ".." {
					return nil, bad("图片路径不合法")
				}
			}
		}
		absPath, err := s.resolvePublishMediaPath(rawImgPath)
		if err != nil {
			return nil, err
		}
		rawBytes, err := os.ReadFile(absPath)
		if err != nil {
			return nil, bad("读取本地图片失败：" + err.Error())
		}
		mimeType := detectImageMimeByExt(absPath)
		dataURL := "data:" + mimeType + ";base64," + base64.StdEncoding.EncodeToString(rawBytes)
		var upRes struct {
			OK   bool   `json:"ok"`
			URL  string `json:"url"`
			Path string `json:"path"`
		}
		if err := s.Site.Do(ctx, http.MethodPost, "/api/studio/uploads", map[string]any{
			"dataUrl": dataURL,
			"nameZh":  filepath.Base(absPath),
			"cat":     "forum",
		}, &upRes); err != nil {
			return nil, fmt.Errorf("上传图片到社区失败：%w", err)
		}
		hosted := strings.TrimSpace(upRes.URL)
		if hosted == "" {
			hosted = strings.TrimSpace(upRes.Path)
		}
		if hosted == "" {
			return nil, bad("社区图床未返回图片地址")
		}
		uploadedURLs = append(uploadedURLs, hosted)
	}

	if text == "" && len(uploadedURLs) > 0 {
		text = "来交一张桌面端作品参加活动！"
	}

	payload := map[string]any{
		"text":          text,
		"images":        uploadedURLs,
		"mountedStyle":  strings.TrimSpace(req.MountedStyle),
		"mountedLayout": strings.TrimSpace(req.MountedLayout),
	}
	if sharedPrompt != "" {
		payload["sharedPrompt"] = sharedPrompt
		payload["includePrompt"] = true
	}

	var replyRes struct {
		OK             bool     `json:"ok"`
		TopicID        string   `json:"topicId"`
		ReplyID        string   `json:"replyId"`
		Rewarded       int      `json:"rewarded"`
		RewardedFree1k int      `json:"rewardedFree1k"`
		Credits        int      `json:"credits"`
		Images         []string `json:"images"`
		SharedPrompt   string   `json:"sharedPrompt"`
	}
	replyPath := "/api/forum/topics/" + url.PathEscape(topicID) + "/replies"
	if err := s.Site.Do(ctx, http.MethodPost, replyPath, payload, &replyRes); err != nil {
		return nil, fmt.Errorf("提交活动投稿失败：%w", err)
	}

	// Refresh local balance cache immediately so +1 1K reward surfaces in topbar.
	s.invalidateBalanceCache()
	s.Emit("balance", map[string]any{"source": "activity_submit", "topicId": topicID})

	topicURL := discoveryLink(s.Site.Base(), "work", topicID)
	return map[string]any{
		"ok":             true,
		"topicId":        topicID,
		"replyId":        replyRes.ReplyID,
		"topicUrl":       topicURL,
		"rewarded":       replyRes.Rewarded,
		"rewardedFree1k": replyRes.RewardedFree1k,
		"credits":        replyRes.Credits,
		"images":         replyRes.Images,
		"sharedPrompt":   replyRes.SharedPrompt,
	}, nil
}
