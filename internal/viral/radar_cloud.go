package viral

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
)

// RankFeedAccountID tags materialized Hot Ranking posts stored for local reading,
// free single-post deep-fetch, and 1-click remix without polluting the Radar waterfall (#540).
const RankFeedAccountID = "rank_feed"

// ManualIngestAccountID tags standalone single-URL ingest posts dispatched to the isolated
// Chrome deep-fetch lane without polluting the Radar account waterfall (#567).
const ManualIngestAccountID = "manual_ingest"

func isHiddenInternalAccountID(id string) bool {
	return id == RankFeedAccountID || id == ManualIngestAccountID
}

// UpsertManualIngestPost persists or updates a standalone URL-ingest post for async deep-fetch (#567).
func (s *RadarService) UpsertManualIngestPost(in RadarPost) (*RadarPost, error) {
	in.AccountID = ManualIngestAccountID
	return s.upsertEphemeralPost(in, ManualIngestAccountID)
}

// UpsertRankPost persists or returns an existing RadarPost for a Hot Ranking card so the user
// can run free deep-fetch (direct Go / Chrome extension) and 1-click remix inside the Radar modal.
func (s *RadarService) UpsertRankPost(in RadarPost) (*RadarPost, error) {
	return s.upsertEphemeralPost(in, RankFeedAccountID)
}

func (s *RadarService) upsertEphemeralPost(in RadarPost, accountID string) (*RadarPost, error) {
	plat := NormalizePlatform(in.Platform)
	if plat == "" {
		plat = PlatformOther
	}
	srcURL := PreserveAccessURL(plat, strings.TrimSpace(in.SourceURL))
	ck := CanonicalKeyFor(plat, srcURL, strings.TrimSpace(in.ID))
	if ck == "" {
		ck = fmt.Sprintf("%s:rank:%s", plat, strings.ReplaceAll(uuid.New().String(), "-", "")[:12])
	}
	postID := "rp_" + strings.ReplaceAll(ck, ":", "_")
	nowStr := time.Now().UTC().Format(time.RFC3339)

	normalizeMediaList := func(cover string, rawList []string) []string {
		var out []string
		seen := map[string]bool{}
		add := func(raw string) {
			u := normalizeHTTPURL(raw)
			if u == "" || seen[u] {
				return
			}
			seen[u] = true
			out = append(out, u)
		}
		for _, u := range rawList {
			add(u)
		}
		if cover != "" {
			if !seen[cover] {
				out = append([]string{cover}, out...)
			}
		}
		return out
	}

	inRank := in.Rank
	if inRank == 0 && in.Metrics.Rank > 0 {
		inRank = in.Metrics.Rank
	}
	inGrowthPct := in.GrowthPct
	if inGrowthPct == 0 && in.Metrics.GrowthPct != 0 {
		inGrowthPct = in.Metrics.GrowthPct
	}
	if inRank > 0 && in.Metrics.Rank == 0 {
		in.Metrics.Rank = inRank
	}
	if inGrowthPct != 0 && in.Metrics.GrowthPct == 0 {
		in.Metrics.GrowthPct = inGrowthPct
	}

	if prev, err := s.GetPost(postID); err == nil && prev != nil {
		changed := false
		if strings.TrimSpace(in.Title) != "" && prev.Title == "" {
			prev.Title = strings.TrimSpace(in.Title)
			changed = true
		}
		if strings.TrimSpace(in.Summary) != "" && prev.Summary == "" {
			prev.Summary = trimRuneLen(strings.TrimSpace(in.Summary), 500)
			changed = true
		}
		if srcURL != "" && (prev.SourceURL == "" || strings.Contains(srcURL, "xsec_token=")) {
			prev.SourceURL = srcURL
			changed = true
		}
		if cu := normalizeHTTPURL(in.CoverURL); cu != "" && prev.CoverURL == "" {
			prev.CoverURL = cu
			changed = true
		}
		if len(in.MediaURLs) > 0 {
			mergedMedia := normalizeMediaList(prev.CoverURL, append(append([]string(nil), prev.MediaURLs...), in.MediaURLs...))
			if len(mergedMedia) > len(prev.MediaURLs) {
				prev.MediaURLs = mergedMedia
				changed = true
			}
		}
		if pub := strings.TrimSpace(in.PublishedAt); pub != "" && (prev.PublishedAt == "" || prev.PublishedAt == prev.FetchedAt) {
			prev.PublishedAt = pub
			changed = true
		}
		if in.Metrics.Views > prev.Metrics.Views {
			prev.Metrics.Views = in.Metrics.Views
			changed = true
		}
		if in.Metrics.Likes > prev.Metrics.Likes {
			prev.Metrics.Likes = in.Metrics.Likes
			changed = true
		}
		if in.Metrics.Collects > prev.Metrics.Collects {
			prev.Metrics.Collects = in.Metrics.Collects
			changed = true
		}
		if in.Metrics.Comments > prev.Metrics.Comments {
			prev.Metrics.Comments = in.Metrics.Comments
			changed = true
		}
		if in.Metrics.Shares > prev.Metrics.Shares {
			prev.Metrics.Shares = in.Metrics.Shares
			changed = true
		}
		if in.Metrics.Followers > 0 && (prev.Metrics.Followers == 0 || in.Metrics.Followers > prev.Metrics.Followers) {
			prev.Metrics.Followers = in.Metrics.Followers
			changed = true
		}
		if in.Metrics.Heat > prev.Metrics.Heat {
			prev.Metrics.Heat = in.Metrics.Heat
			changed = true
		}
		if in.Metrics.DurationSec > 0 && prev.Metrics.DurationSec == 0 {
			prev.Metrics.DurationSec = in.Metrics.DurationSec
			changed = true
		}
		if in.Metrics.ImageCount > prev.Metrics.ImageCount {
			prev.Metrics.ImageCount = in.Metrics.ImageCount
			changed = true
		}
		if inRank > 0 && (prev.Rank == 0 || prev.Metrics.Rank == 0) {
			if prev.Rank == 0 {
				prev.Rank = inRank
			}
			if prev.Metrics.Rank == 0 {
				prev.Metrics.Rank = inRank
			}
			changed = true
		}
		if inGrowthPct != 0 && (prev.GrowthPct == 0 || prev.Metrics.GrowthPct == 0) {
			if prev.GrowthPct == 0 {
				prev.GrowthPct = inGrowthPct
			}
			if prev.Metrics.GrowthPct == 0 {
				prev.Metrics.GrowthPct = inGrowthPct
			}
			changed = true
		}
		if changed {
			_ = s.savePost(prev)
		}
		return prev, nil
	}

	coverURL := normalizeHTTPURL(in.CoverURL)
	mediaURLs := normalizeMediaList(coverURL, in.MediaURLs)
	post := &RadarPost{
		ID:           postID,
		CanonicalKey: ck,
		AccountID:    accountID,
		Platform:     plat,
		AuthorName:   strings.TrimSpace(in.AuthorName),
		AuthorAvatar: normalizeHTTPURL(in.AuthorAvatar),
		Group:        strings.TrimSpace(in.Group),
		ContentType:  strings.TrimSpace(in.ContentType),
		Title:        strings.TrimSpace(in.Title),
		Summary:      trimRuneLen(strings.TrimSpace(in.Summary), 500),
		SourceURL:    srcURL,
		CoverURL:     coverURL,
		MediaURLs:    mediaURLs,
		PublishedAt:  strings.TrimSpace(in.PublishedAt),
		FetchedAt:    nowStr,
		Metrics:      in.Metrics,
		Rank:         inRank,
		GrowthPct:    inGrowthPct,
		IsRead:       true,
	}
	if err := s.savePost(post); err != nil {
		return nil, err
	}
	return post, nil
}

// CloudAccountInput carries account identity discovered via Handraw Cloud Relay (#540, #546).
type CloudAccountInput struct {
	Platform     string            `json:"platform"`    // wechat_article | wechat_channels | xiaohongshu | douyin
	LibraryTier  string            `json:"libraryTier"` // premium | broad
	Name         string            `json:"name"`
	Account      string            `json:"account"` // WeChat alias / account id
	WxID         string            `json:"wxId"`    // WeChat origin id (gh_...)
	BizInfo      string            `json:"bizInfo"` // WeChat biz / Channels finderId
	UserID       string            `json:"userId"`  // XHS userId / Douyin uid
	SecUID       string            `json:"secUid"`  // Douyin secUid
	AvatarURL    string            `json:"avatarUrl"`
	Bio          string            `json:"bio"`
	Followers    int64             `json:"followers"`
	Group        string            `json:"group"`
	ProfileURL   string            `json:"profileUrl"`
	BindPassSlot *bool             `json:"bindPassSlot,omitempty"`
	Extra        map[string]string `json:"extra"`
}

// CloudAccountLibraryTier returns the canonical cloud library tier ("premium" or "broad") for a cloud account.
func CloudAccountLibraryTier(acc RadarAccount) string {
	if acc.CloudParams != nil {
		if t := strings.ToLower(strings.TrimSpace(acc.CloudParams["libraryTier"])); t == "premium" || t == "broad" {
			return t
		}
	}
	switch acc.Platform {
	case PlatformWechatChannels:
		return "broad"
	case PlatformXiaohongshu:
		return "premium"
	case PlatformDouyin:
		return "premium"
	default:
		// Legacy WeChat cloud accounts added prior to #546 used wechat.user_works (broad)
		return "broad"
	}
}

// CloudSlotKeyForAccount returns the canonical account_key used when binding/matching a 30-day Viral Data Pass slot.
func CloudSlotKeyForAccount(acc RadarAccount) string {
	if acc.CloudParams != nil {
		for _, k := range []string{"bizInfo", "wxId", "account", "userId", "secUid", "uid", "name"} {
			if v := strings.TrimSpace(acc.CloudParams[k]); v != "" {
				return strings.ToLower(v)
			}
		}
	}
	return strings.ToLower(firstNonEmptyStr(acc.Handle, strings.TrimPrefix(strings.TrimSpace(acc.PlatformUserID), "name:"), acc.Name))
}

// AddCloudAccount registers or updates a cloud-monitored account (WeChat Official Account, Channels, Xiaohongshu, Douyin).
// Cloud accounts are strictly manual/on-demand and are never auto-polled in the background.
func (s *RadarService) AddCloudAccount(in CloudAccountInput) (*RadarAccount, bool, error) {
	plat := NormalizePlatform(in.Platform)
	if plat != PlatformWechatArticle && plat != PlatformWechatChannels && plat != PlatformXiaohongshu && plat != PlatformDouyin {
		return nil, false, fmt.Errorf("云端对标追踪支持公众号、小红书、抖音与视频号")
	}
	libTier := strings.ToLower(strings.TrimSpace(in.LibraryTier))
	if libTier != "premium" && libTier != "broad" {
		switch plat {
		case PlatformWechatChannels:
			libTier = "broad"
		case PlatformXiaohongshu, PlatformDouyin:
			libTier = "premium"
		default:
			libTier = "broad"
		}
	}
	if plat == PlatformWechatChannels {
		libTier = "broad"
	}
	if plat == PlatformXiaohongshu {
		libTier = "premium"
	}

	name := strings.TrimSpace(in.Name)
	account := strings.TrimSpace(in.Account)
	wxID := strings.TrimSpace(in.WxID)
	bizInfo := strings.TrimSpace(in.BizInfo)
	userID := strings.TrimSpace(in.UserID)
	secUID := strings.TrimSpace(in.SecUID)
	if name == "" {
		name = firstNonEmptyStr(account, wxID, bizInfo, userID, secUID)
	}
	if name == "" {
		return nil, false, fmt.Errorf("缺少账号名称或标识")
	}

	userKey := firstNonEmptyStr(userID, secUID, bizInfo, wxID, account, "name:"+name)
	params := map[string]string{
		"libraryTier": libTier,
	}
	if account != "" {
		params["account"] = account
	}
	if wxID != "" {
		params["wxId"] = wxID
	}
	if bizInfo != "" {
		params["bizInfo"] = bizInfo
	}
	if userID != "" {
		params["userId"] = userID
	}
	if secUID != "" {
		params["secUid"] = secUID
	}
	if name != "" {
		params["name"] = name
	}
	for k, v := range in.Extra {
		if strings.TrimSpace(k) != "" && strings.TrimSpace(v) != "" {
			params[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}

	profileURL := strings.TrimSpace(in.ProfileURL)
	if profileURL == "" {
		switch plat {
		case PlatformWechatArticle:
			profileURL = "https://mp.weixin.qq.com/#handraw_cloud=" + userKey
		case PlatformWechatChannels:
			profileURL = "https://channels.weixin.qq.com/#handraw_cloud=" + userKey
		case PlatformXiaohongshu:
			profileURL = "https://www.xiaohongshu.com/user/profile/" + userKey
		case PlatformDouyin:
			profileURL = "https://www.douyin.com/user/" + firstNonEmptyStr(secUID, userKey)
		}
	}

	nowStr := time.Now().UTC().Format(time.RFC3339)

	// Deduplicate against existing accounts of the same platform.
	for _, existing := range s.ListAccounts() {
		if existing.Platform != plat {
			continue
		}
		sameID := strings.EqualFold(existing.PlatformUserID, userKey)
		sameName := existing.Engine == RadarEngineCloud && strings.EqualFold(strings.TrimSpace(existing.Name), name)
		if sameID || sameName {
			existing.Engine = RadarEngineCloud
			existing.Name = name
			if account != "" {
				existing.Handle = account
			}
			if strings.TrimSpace(in.AvatarURL) != "" {
				existing.AvatarURL = normalizeHTTPURL(in.AvatarURL)
			}
			if strings.TrimSpace(in.Bio) != "" {
				existing.Bio = trimRuneLen(strings.TrimSpace(in.Bio), 180)
			}
			if in.Followers > existing.Followers {
				existing.Followers = in.Followers
			}
			if strings.TrimSpace(in.Group) != "" {
				existing.Group = strings.TrimSpace(in.Group)
			}
			existing.CloudParams = params
			existing.UpdatedAt = nowStr
			if err := s.saveAccount(&existing); err != nil {
				return nil, false, err
			}
			s.emit("viral_radar", map[string]any{"action": "account_added", "accountId": existing.ID})
			return &existing, false, nil
		}
	}

	acc := &RadarAccount{
		ID:             "ra_" + strings.ReplaceAll(uuid.New().String(), "-", "")[:12],
		Platform:       plat,
		Engine:         RadarEngineCloud,
		ProfileURL:     profileURL,
		PlatformUserID: userKey,
		CloudParams:    params,
		Name:           name,
		Handle:         account,
		AvatarURL:      normalizeHTTPURL(in.AvatarURL),
		Bio:            trimRuneLen(strings.TrimSpace(in.Bio), 180),
		Followers:      in.Followers,
		Group:          strings.TrimSpace(in.Group),
		Enabled:        true,
		Status:         RadarStatusIdle,
		CreatedAt:      nowStr,
		UpdatedAt:      nowStr,
	}
	if err := s.saveAccount(acc); err != nil {
		return nil, false, err
	}
	s.emit("viral_radar", map[string]any{"action": "account_added", "accountId": acc.ID})
	return acc, true, nil
}

// CloudQueryParamsForAccount builds the canonical action & params for querying a cloud account's works.
func CloudQueryParamsForAccount(acc RadarAccount) (action string, params map[string]any, ok bool) {
	libTier := CloudAccountLibraryTier(acc)
	switch acc.Platform {
	case PlatformWechatArticle:
		p := map[string]any{"page": 1}
		if acc.CloudParams != nil {
			if v := strings.TrimSpace(acc.CloudParams["account"]); v != "" {
				p["account"] = v
			}
			if v := strings.TrimSpace(acc.CloudParams["wxId"]); v != "" {
				p["wxId"] = v
			}
			if v := strings.TrimSpace(acc.CloudParams["bizInfo"]); v != "" {
				p["bizInfo"] = v
			}
			if libTier == "premium" {
				if v := strings.TrimSpace(acc.CloudParams["name"]); v != "" {
					p["accountName"] = v
				}
			}
		}
		if len(p) == 1 {
			if h := strings.TrimSpace(acc.Handle); h != "" {
				p["account"] = h
			} else if uid := strings.TrimPrefix(strings.TrimSpace(acc.PlatformUserID), "name:"); uid != "" {
				p["account"] = uid
			} else {
				return "", nil, false
			}
		}
		if libTier == "premium" {
			return "wechat.user_works_premium", p, true
		}
		return "wechat.user_works", p, true
	case PlatformXiaohongshu:
		uid := ""
		if acc.CloudParams != nil {
			uid = firstNonEmptyStr(acc.CloudParams["userId"], acc.CloudParams["account"])
		}
		if uid == "" {
			uid = firstNonEmptyStr(acc.Handle, strings.TrimPrefix(strings.TrimSpace(acc.PlatformUserID), "name:"))
		}
		if uid == "" {
			return "", nil, false
		}
		return "xhs.user_works", map[string]any{
			"userId": uid,
			"page":   1,
		}, true
	case PlatformDouyin:
		uid := ""
		secUID := ""
		if acc.CloudParams != nil {
			uid = firstNonEmptyStr(acc.CloudParams["userId"], acc.CloudParams["uid"], acc.CloudParams["account"])
			secUID = strings.TrimSpace(acc.CloudParams["secUid"])
		}
		if uid == "" && secUID == "" {
			uid = firstNonEmptyStr(acc.Handle, strings.TrimPrefix(strings.TrimSpace(acc.PlatformUserID), "name:"))
		}
		if uid == "" && secUID == "" {
			return "", nil, false
		}
		p := map[string]any{"page": 1}
		if uid != "" {
			p["userId"] = uid
		}
		if secUID != "" {
			p["secUid"] = secUID
		}
		if libTier == "broad" {
			return "douyin.user_works_broad", p, true
		}
		return "douyin.user_works", p, true
	case PlatformWechatChannels:
		nick := strings.TrimSpace(acc.Name)
		if nick == "" && acc.CloudParams != nil {
			nick = firstNonEmptyStr(acc.CloudParams["name"], acc.CloudParams["account"])
		}
		if nick == "" {
			nick = firstNonEmptyStr(acc.Handle, strings.TrimPrefix(strings.TrimSpace(acc.PlatformUserID), "name:"))
		}
		if nick == "" {
			return "", nil, false
		}
		return "channels.user_works", map[string]any{
			"nickname": nick,
			"page":     1,
		}, true
	default:
		return "", nil, false
	}
}

// CloudDetailQueryForPost returns the cloud detail action & params for a cloud post.
func CloudDetailQueryForPost(post *RadarPost) (action string, params map[string]any, ok bool) {
	if post == nil {
		return "", nil, false
	}
	rawID := ""
	if idx := strings.LastIndex(post.CanonicalKey, ":"); idx >= 0 && idx+1 < len(post.CanonicalKey) {
		rawID = strings.TrimSpace(post.CanonicalKey[idx+1:])
	}
	if rawID == "" {
		rawID = strings.TrimSpace(post.ID)
	}
	if rawID == "" || strings.HasPrefix(rawID, "http") {
		return "", nil, false
	}
	switch post.Platform {
	case PlatformWechatArticle:
		return "wechat.work_detail", map[string]any{"workUuid": rawID}, true
	case PlatformWechatChannels:
		if src := SanitizeHTTPURL(post.SourceURL); src != "" && strings.Contains(strings.ToLower(src), "weixin.qq.com/sph/") {
			return "channels.video_download", map[string]any{"url": src}, true
		}
		return "channels.work_detail", map[string]any{"videoId": rawID}, true
	case PlatformXiaohongshu:
		return "xhs.work_detail", map[string]any{"noteId": rawID}, true
	case PlatformDouyin:
		return "douyin.work_detail", map[string]any{"workId": rawID}, true
	default:
		return "", nil, false
	}
}

// ApplyCloudPostDetail persists fetched cloud detail fields onto an existing RadarPost.
func (s *RadarService) ApplyCloudPostDetail(postID, title, summary, fullText, videoURL, coverURL string, m Metrics) (*RadarPost, error) {
	post, err := s.GetPost(postID)
	if err != nil {
		return nil, err
	}
	if t := strings.TrimSpace(title); t != "" && post.Title == "" {
		post.Title = t
	}
	if sm := strings.TrimSpace(summary); sm != "" {
		post.Summary = trimRuneLen(sm, 500)
	}
	if ft := strings.TrimSpace(fullText); ft != "" {
		post.FullText = trimRuneLen(ft, 16000)
	}
	if vu := normalizeHTTPURL(videoURL); vu != "" {
		post.VideoURL = vu
	}
	if cu := normalizeHTTPURL(coverURL); cu != "" && post.CoverURL == "" {
		post.CoverURL = cu
	}
	if m.Views > post.Metrics.Views {
		post.Metrics.Views = m.Views
	}
	if m.Likes > post.Metrics.Likes {
		post.Metrics.Likes = m.Likes
	}
	if m.Collects > post.Metrics.Collects {
		post.Metrics.Collects = m.Collects
	}
	if m.Comments > post.Metrics.Comments {
		post.Metrics.Comments = m.Comments
	}
	if m.Shares > post.Metrics.Shares {
		post.Metrics.Shares = m.Shares
	}
	if m.DurationSec > 0 && post.Metrics.DurationSec == 0 {
		post.Metrics.DurationSec = m.DurationSec
	}
	post.FullFetchedAt = time.Now().UTC().Format(time.RFC3339)
	if err := s.savePost(post); err != nil {
		return nil, err
	}
	s.emit("viral_radar", map[string]any{"action": "post_updated", "postId": post.ID})
	return post, nil
}

// SetPostLocalVideoPath updates a RadarPost's VideoURL to a verified local cached MP4 path (#571).
func (s *RadarService) SetPostLocalVideoPath(postID, localPath string) (*RadarPost, error) {
	lp := strings.TrimSpace(localPath)
	if lp == "" || !filepath.IsAbs(lp) {
		return nil, fmt.Errorf("invalid local video path")
	}
	st, err := os.Stat(lp)
	if err != nil || st.IsDir() || st.Size() == 0 {
		return nil, fmt.Errorf("local video file missing")
	}
	post, err := s.GetPost(postID)
	if err != nil {
		return nil, err
	}
	post.VideoURL = lp
	post.ContentType = ContentVideo
	if err := s.savePost(post); err != nil {
		return nil, err
	}
	s.emit("viral_radar", map[string]any{"action": "post_updated", "postId": post.ID})
	return post, nil
}
