package server

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/yang0/handraw-client/extensions"
	"github.com/yang0/handraw-client/internal/appdir"
	"github.com/yang0/handraw-client/internal/jobs"
	"github.com/yang0/handraw-client/internal/netutil"
	"github.com/yang0/handraw-client/internal/providers"
	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/site"
	"github.com/yang0/handraw-client/internal/store"
	"github.com/yang0/handraw-client/internal/telemetry"
	"github.com/yang0/handraw-client/internal/viral"
)

type inspirationSlot struct {
	Key          string `json:"key"`
	Label        string `json:"label"`
	DefaultValue string `json:"defaultValue"`
}

type inspirationData struct {
	RemixImages    []string          `json:"remixImages,omitempty"`
	Title          string            `json:"title"`
	ImagePath      string            `json:"imagePath,omitempty"`
	ImageURL       string            `json:"imageUrl,omitempty"`
	Prompt         string            `json:"prompt"`
	PromptZh       string            `json:"promptZh,omitempty"`
	RawText        string            `json:"rawText,omitempty"`
	Slots          []inspirationSlot `json:"slots,omitempty"`
	Tags           []string          `json:"tags,omitempty"`
	Folder         string            `json:"folder,omitempty"`
	Notes          string            `json:"notes,omitempty"`
	Source         string            `json:"source"` // local | community | x | web | chrome | import
	SourceURL      string            `json:"sourceUrl,omitempty"`
	SourceAuthor   string            `json:"sourceAuthor,omitempty"`
	RunID          string            `json:"runId,omitempty"`
	WorkID         string            `json:"workId,omitempty"`
	PublishedID    string            `json:"publishedId,omitempty"`
	PublishedURL   string            `json:"publishedUrl,omitempty"`
	PublishedPrice int               `json:"publishedPrice,omitempty"`
	Recipe         map[string]any    `json:"recipe,omitempty"`
	RefSpecs       []RunRefMeta      `json:"refSpecs,omitempty"`
	SuggestedStyle string            `json:"suggestedStyle,omitempty"`
	AIOrganized    bool              `json:"aiOrganized,omitempty"`
	Favorite       bool              `json:"favorite,omitempty"`
	Liked          bool              `json:"liked,omitempty"`
	CreatedAt      string            `json:"createdAt,omitempty"`
}

type inspirationItem struct {
	ID                  string `json:"id"`
	Name                string `json:"name"`
	UpdatedAt           string `json:"updatedAt"`
	Category            string `json:"category,omitempty"`
	RunPublishedWorkID  string `json:"runPublishedWorkId,omitempty"`
	RunPublishedURL     string `json:"runPublishedUrl,omitempty"`
	RunIsSkill          bool   `json:"runIsSkill,omitempty"`
	PromptInvalid       bool   `json:"promptInvalid,omitempty"`
	PromptInvalidReason string `json:"promptInvalidReason,omitempty"`
	inspirationData
}

type inspirationCategoryRule struct {
	Name     string
	Keywords []string
}

// Canonical top-level inspiration categories (#95) to prevent free-form tag sprawl.
var inspirationCategoryRules = []inspirationCategoryRule{
	{
		Name:     "科普信息图",
		Keywords: []string{"信息图", "科普", "自然科学", "标本", "档案", "教育", "流程图", "知识卡", "结构", "拆解", "图解", "数据", "百科", "对比图", "infographic"},
	},
	{
		Name:     "角色设定",
		Keywords: []string{"角色设定", "三视图", "角色", "一致性", "ip", "盲盒", "潮玩", "三维", "3d", "动画", "手办", "立绘", "q版", "character"},
	},
	{
		Name:     "海报排版",
		Keywords: []string{"海报", "排版", "负空间", "极简", "封面", "杂志", "书法", "题字", "字体", "社媒", "小红书", "卡片", "poster", "editorial"},
	},
	{
		Name:     "人物写真",
		Keywords: []string{"人像", "写真", "摄影", "汉服", "古风", "自拍", "姿势", "网格", "工笔人物", "肖像", "时尚", "穿搭", "模特", "portrait"},
	},
	{
		Name:     "插画绘本",
		Keywords: []string{"插画", "绘本", "手绘", "水彩", "漫画", "二次元", "治愈", "卡通", "儿童", "涂鸦", "线稿", "国画", "工笔", "illustration"},
	},
	{
		Name:     "场景氛围",
		Keywords: []string{"场景", "风景", "建筑", "室内", "街景", "氛围", "电影感", "光影", "微缩", "空间", "雨夜", "雪景", "landscape"},
	},
	{
		Name:     "创意脑洞",
		Keywords: []string{"创意", "反差", "超现实", "电商", "产品", "包装", "奇幻", "特效", "合成", "广告", "概念", "surreal"},
	},
}

func inferInspirationCategory(data inspirationData) string {
	// 1. Exact match against canonical category name in tags
	for _, rawTag := range data.Tags {
		t := strings.TrimPrefix(strings.TrimSpace(rawTag), "#")
		for _, rule := range inspirationCategoryRules {
			if t == rule.Name {
				return rule.Name
			}
		}
	}
	// 2. Keyword match across tags + title (tags weighted first)
	tagHay := strings.ToLower(strings.Join(data.Tags, " "))
	for _, rule := range inspirationCategoryRules {
		for _, kw := range rule.Keywords {
			if strings.Contains(tagHay, strings.ToLower(kw)) {
				return rule.Name
			}
		}
	}
	titleHay := strings.ToLower(data.Title + " " + data.Notes)
	for _, rule := range inspirationCategoryRules {
		for _, kw := range rule.Keywords {
			if strings.Contains(titleHay, strings.ToLower(kw)) {
				return rule.Name
			}
		}
	}
	promptHay := strings.ToLower(data.PromptZh + " " + data.Prompt)
	if strings.TrimSpace(promptHay) != "" {
		for _, rule := range inspirationCategoryRules {
			for _, kw := range rule.Keywords {
				if strings.Contains(promptHay, strings.ToLower(kw)) {
					return rule.Name
				}
			}
		}
	}
	return "其他灵感"
}

func normalizeInspirationTags(raw []string) []string {
	out := make([]string, 0, 6)
	seen := map[string]bool{}
	for _, t := range raw {
		clean := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(t), "#"))
		if clean == "" {
			continue
		}
		key := strings.ToLower(clean)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, clean)
		if len(out) >= 12 {
			break
		}
	}
	return out
}

const (
	inspirationFoldersKVKey   = "inspiration_folders"
	inspirationUngroupedToken = "__ungrouped__"
)

func cleanInspirationFolderName(raw string) (string, error) {
	name := strings.Join(strings.Fields(strings.TrimSpace(raw)), " ")
	if name == "" {
		return "", bad("分组名称不能为空")
	}
	if name == inspirationUngroupedToken || name == "全部" || name == "未分组" {
		return "", bad("「" + name + "」为系统保留名称，请换一个分组名")
	}
	if len([]rune(name)) > 40 {
		return "", bad("分组名称最多 40 个字")
	}
	return name, nil
}

func defaultInspirationFolders() []string {
	out := make([]string, 0, len(inspirationCategoryRules))
	for _, r := range inspirationCategoryRules {
		if clean, err := cleanInspirationFolderName(r.Name); err == nil {
			out = append(out, clean)
		}
	}
	return out
}

func (s *Server) backfillDefaultFoldersOnce() {
	docs, err := s.DB.ListDocs("inspiration", false)
	if err != nil {
		return
	}
	for _, d := range docs {
		var data inspirationData
		if err := json.Unmarshal(d.Data, &data); err != nil {
			continue
		}
		if strings.TrimSpace(data.Folder) != "" {
			continue
		}
		cat := inferInspirationCategory(data)
		if cat == "" || cat == "其他灵感" {
			continue
		}
		data.Folder = cat
		_, _ = s.saveInspiration(d.ID, data)
	}
}

func (s *Server) loadSavedInspirationFolders() []string {
	var raw []string
	err := s.DB.GetKV(inspirationFoldersKVKey, &raw)
	if errors.Is(err, store.ErrNotFound) {
		defaults := defaultInspirationFolders()
		if saved, sErr := s.saveInspirationFolders(defaults); sErr == nil {
			s.backfillDefaultFoldersOnce()
			return saved
		}
		return defaults
	}
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(raw))
	seen := map[string]bool{}
	for _, f := range raw {
		clean, err := cleanInspirationFolderName(f)
		if err != nil || seen[clean] {
			continue
		}
		seen[clean] = true
		out = append(out, clean)
	}
	return out
}

func (s *Server) saveInspirationFolders(folders []string) ([]string, error) {
	out := make([]string, 0, len(folders))
	seen := map[string]bool{}
	for _, f := range folders {
		clean, err := cleanInspirationFolderName(f)
		if err != nil || seen[clean] {
			continue
		}
		seen[clean] = true
		out = append(out, clean)
	}
	if err := s.DB.SetKV(inspirationFoldersKVKey, out); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Server) ensureInspirationFolder(name string) {
	clean, err := cleanInspirationFolderName(name)
	if err != nil {
		return
	}
	existing := s.loadSavedInspirationFolders()
	for _, f := range existing {
		if f == clean {
			return
		}
	}
	_, _ = s.saveInspirationFolders(append(existing, clean))
}

func inspirationImageDir() string {
	dir := filepath.Join(appdir.Library(), "inspirations")
	_ = os.MkdirAll(dir, 0o755)
	return dir
}

func saveInspirationImageBytes(id string, raw []byte) (string, string, error) {
	if len(raw) == 0 {
		return "", "", nil
	}
	ext := sniffImageExt(raw)
	sum := sha256.Sum256(raw)
	outPath := filepath.Join(inspirationImageDir(), id+ext)
	if err := os.WriteFile(outPath, raw, 0o644); err != nil {
		return "", "", err
	}
	return outPath, hex.EncodeToString(sum[:]), nil
}

func fetchRemoteImageBytes(ctx context.Context, rawURL string, referer ...string) ([]byte, error) {
	rawURL = viral.NormalizeEcommerceImageURL(strings.TrimSpace(rawURL))
	if !strings.HasPrefix(rawURL, "http://") && !strings.HasPrefix(rawURL, "https://") {
		return nil, fmt.Errorf("不支持的图片链接")
	}
	ref := ""
	if len(referer) > 0 {
		ref = strings.TrimSpace(referer[0])
	}
	if ref == "" {
		if pu, pErr := url.Parse(rawURL); pErr == nil {
			host := strings.ToLower(pu.Hostname())
			switch {
			case strings.HasSuffix(host, "twimg.com"):
				ref = "https://x.com/"
			case strings.HasSuffix(host, "xhscdn.com"):
				ref = "https://www.xiaohongshu.com/"
			case host == "alicdn.com" || strings.HasSuffix(host, ".alicdn.com") || host == "tbcdn.cn" || strings.HasSuffix(host, ".tbcdn.cn") || host == "taobaocdn.com" || strings.HasSuffix(host, ".taobaocdn.com"):
				ref = "https://item.taobao.com/"
			case host == "media-amazon.com" || strings.HasSuffix(host, ".media-amazon.com") || host == "images-amazon.com" || strings.HasSuffix(host, ".images-amazon.com") || host == "ssl-images-amazon.com" || strings.HasSuffix(host, ".ssl-images-amazon.com"):
				ref = "https://www.amazon.com/"
			}
		}
	}
	hc := netutil.NewClient(20 * time.Second)
	resp, err := netutil.DoWithRetry(ctx, hc, func() (*http.Request, error) {
		req, rErr := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if rErr != nil {
			return nil, rErr
		}
		req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
		req.Header.Set("Accept", "image/webp,image/apng,image/*,*/*;q=0.8")
		if ref != "" {
			req.Header.Set("Referer", ref)
		}
		return req, nil
	})
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("下载图片失败 (HTTP %d)", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 12<<20))
	if err != nil {
		return nil, err
	}
	if !isValidImageBytes(resp.Header.Get("Content-Type"), raw) {
		return nil, fmt.Errorf("该链接返回的不是有效图片（可能是网页地址，请使用上方「解析链接」抓取）")
	}
	return raw, nil
}

func (s *Server) readInspiration(id string) (inspirationItem, error) {
	d, err := s.DB.GetDoc("inspiration", id)
	if err != nil {
		return inspirationItem{}, err
	}
	var data inspirationData
	_ = json.Unmarshal(d.Data, &data)
	if data.Title == "" {
		data.Title = d.Name
	}
	it := inspirationItem{
		ID:              d.ID,
		Name:            d.Name,
		UpdatedAt:       d.UpdatedAt,
		inspirationData: data,
	}
	annotateInspirationPromptValidity(&it)
	return it, nil
}

func (s *Server) saveInspiration(id string, data inspirationData) (inspirationItem, error) {
	if id == "" {
		id = jobs.NewID("insp")
	}
	if strings.TrimSpace(data.Title) == "" {
		data.Title = firstNRunes(firstStr(data.PromptZh, data.Prompt, data.RawText, "未命名灵感"), 24)
	}
	if data.Source == "" {
		data.Source = "import"
	}
	if data.CreatedAt == "" {
		data.CreatedAt = store.Now()
	}
	b, _ := json.Marshal(data)
	doc := &store.Doc{
		Kind: "inspiration",
		ID:   id,
		Name: data.Title,
		Data: b,
	}
	if err := s.DB.PutDoc(doc); err != nil {
		return inspirationItem{}, err
	}
	return s.readInspiration(id)
}

func (s *Server) pullCloudClipsBestEffort(ctx context.Context) int {
	if s.Site == nil || !s.Site.LoggedIn() {
		return 0
	}
	raw, err := s.Site.Send(ctx, http.MethodGet, "/api/me/inspirations?limit=30", nil)
	if err != nil {
		return 0
	}
	var resp struct {
		Items []struct {
			ID            string   `json:"id"`
			Title         string   `json:"title"`
			ImageURL      string   `json:"imageUrl"`
			RawText       string   `json:"rawText"`
			Prompt        string   `json:"prompt"`
			SourceURL     string   `json:"sourceUrl"`
			SourceAuthor  string   `json:"sourceAuthor"`
			SourceChannel string   `json:"sourceChannel"`
			Tags          []string `json:"tags"`
			CreatedAt     string   `json:"createdAt"`
		} `json:"items"`
	}
	if json.Unmarshal(raw, &resp) != nil || len(resp.Items) == 0 {
		return 0
	}
	imported := 0
	for _, cl := range resp.Items {
		if cl.ID == "" {
			continue
		}
		if _, err := s.DB.GetDoc("inspiration", cl.ID); err == nil {
			continue
		}
		imgPath := ""
		imgURL := cl.ImageURL
		if strings.HasPrefix(imgURL, "/") {
			imgURL = strings.TrimRight(s.Site.Base(), "/") + imgURL
		}
		if imgURL != "" {
			if rawImg, dErr := fetchRemoteImageBytes(ctx, imgURL, cl.SourceURL); dErr == nil && len(rawImg) > 0 {
				if p, _, sErr := saveInspirationImageBytes(cl.ID, rawImg); sErr == nil {
					imgPath = p
				}
			} else if dErr != nil && s.Telemetry != nil {
				s.Telemetry.ReportError(telemetry.ErrorReport{
					Category: "clip_image_fail",
					Severity: "warn",
					Source:   "backend",
					Route:    "cloud_clip_sync",
					Domain:   telemetry.SanitizeDomain(imgURL),
					Message:  dErr.Error(),
				})
			}
		}
		data := inspirationData{
			Title:        firstStr(cl.Title, firstNRunes(firstStr(cl.Prompt, cl.RawText, "云端剪藏灵感"), 24)),
			ImagePath:    imgPath,
			ImageURL:     imgURL,
			Prompt:       firstStr(cl.Prompt, cl.RawText),
			RawText:      cl.RawText,
			Tags:         cl.Tags,
			Source:       firstStr(cl.SourceChannel, "chrome"),
			SourceURL:    cl.SourceURL,
			SourceAuthor: cl.SourceAuthor,
			CreatedAt:    cl.CreatedAt,
		}
		if _, err := s.saveInspiration(cl.ID, data); err == nil {
			imported++
			_, _ = s.Site.Send(ctx, http.MethodPost, "/api/me/inspirations/"+url.PathEscape(cl.ID)+"/delete", map[string]any{})
		}
	}
	return imported
}

func (s *Server) inspirationsList(w http.ResponseWriter, r *http.Request) (any, error) {
	if r.URL.Query().Get("sync") != "0" && s.Site != nil && s.Site.LoggedIn() {
		go func() {
			cctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if s.pullCloudClipsBestEffort(cctx) > 0 {
				s.Emit("inspirations", map[string]any{"updated": true, "synced": true})
			}
		}()
	}
	// Ensure default editable folders are initialized (and legacy ungrouped items backfilled once) before listing.
	savedFolders := s.loadSavedInspirationFolders()
	docs, err := s.DB.ListDocs("inspiration", false)
	if err != nil {
		return nil, err
	}
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	srcFilter := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("source")))
	folderFilter := strings.TrimSpace(r.URL.Query().Get("folder"))
	categoryFilter := strings.TrimSpace(r.URL.Query().Get("category"))
	favOnly := r.URL.Query().Get("favorite") == "1" || strings.EqualFold(r.URL.Query().Get("favorite"), "true")
	var tagFilters []string
	seenTagFilter := map[string]bool{}
	addTagFilter := func(raw string) {
		clean := strings.TrimPrefix(strings.TrimSpace(raw), "#")
		if clean == "" {
			return
		}
		k := strings.ToLower(clean)
		if seenTagFilter[k] {
			return
		}
		seenTagFilter[k] = true
		tagFilters = append(tagFilters, clean)
	}
	if rawTags := strings.TrimSpace(r.URL.Query().Get("tags")); rawTags != "" {
		for _, part := range strings.Split(rawTags, ",") {
			addTagFilter(part)
		}
	}
	if rawSingle := strings.TrimSpace(r.URL.Query().Get("tag")); rawSingle != "" {
		addTagFilter(rawSingle)
	}

	folderCounts := map[string]int{}
	ungroupedCount := 0
	favoriteCount := 0
	tagsSet := map[string]int{}
	catsSet := map[string]int{}
	totalCount := 0
	items := make([]inspirationItem, 0, len(docs))
	runCache := map[string]*store.Run{}

	for _, d := range docs {
		var data inspirationData
		_ = json.Unmarshal(d.Data, &data)
		if data.Title == "" {
			data.Title = d.Name
		}
		data.Folder = strings.TrimSpace(data.Folder)
		totalCount++
		if data.Favorite {
			favoriteCount++
		}
		cat := inferInspirationCategory(data)
		catsSet[cat]++
		if data.Folder == "" {
			ungroupedCount++
		} else {
			folderCounts[data.Folder]++
		}

		matchesFolder := true
		if folderFilter == inspirationUngroupedToken {
			matchesFolder = data.Folder == ""
		} else if folderFilter != "" {
			matchesFolder = data.Folder == folderFilter
		}
		if matchesFolder {
			for _, t := range data.Tags {
				if clean := strings.TrimSpace(t); clean != "" {
					tagsSet[clean]++
				}
			}
		}

		if srcFilter != "" && srcFilter != "all" {
			if srcFilter == "web_clip" {
				if data.Source != "x" && data.Source != "chrome" && data.Source != "web" && data.Source != "chatgpt" {
					continue
				}
			} else if strings.ToLower(data.Source) != srcFilter {
				continue
			}
		}
		if !matchesFolder {
			continue
		}
		if favOnly && !data.Favorite {
			continue
		}
		if categoryFilter != "" && categoryFilter != "all" && cat != categoryFilter {
			continue
		}
		if len(tagFilters) > 0 {
			allMatched := true
			for _, want := range tagFilters {
				found := false
				for _, t := range data.Tags {
					if strings.EqualFold(strings.TrimSpace(t), want) {
						found = true
						break
					}
				}
				if !found {
					allMatched = false
					break
				}
			}
			if !allMatched {
				continue
			}
		}
		if q != "" {
			hay := strings.ToLower(strings.Join([]string{
				data.Title, data.Prompt, data.PromptZh, data.RawText, data.Notes,
				data.SourceAuthor, data.SuggestedStyle, data.Folder, cat, strings.Join(data.Tags, " "),
			}, " "))
			if !strings.Contains(hay, q) {
				continue
			}
		}
		it := inspirationItem{
			ID:              d.ID,
			Name:            d.Name,
			UpdatedAt:       d.UpdatedAt,
			Category:        cat,
			inspirationData: data,
		}
		annotateInspirationPromptValidity(&it)
		if data.RunID != "" {
			linkedRun, seen := runCache[data.RunID]
			if !seen {
				if lr, rErr := s.DB.GetRun(data.RunID); rErr == nil {
					lrCopy := lr
					linkedRun = &lrCopy
				}
				runCache[data.RunID] = linkedRun
			}
			if linkedRun != nil {
				it.RunPublishedWorkID = linkedRun.PublishedWorkID
				it.RunPublishedURL = linkedRun.PublishedURL
				it.RunIsSkill = !isDirectPromptRun(*linkedRun, s.resolveRunRecipe(*linkedRun, nil))
				if len(it.RefSpecs) == 0 {
					it.RefSpecs = extractRunRefMeta(*linkedRun)
				}
			}
		}
		items = append(items, it)
	}

	type folderCount struct {
		Name  string `json:"name"`
		Count int    `json:"count"`
	}
	folderSeen := map[string]bool{}
	folderItems := make([]folderCount, 0, len(savedFolders)+len(folderCounts))
	folders := make([]string, 0, len(savedFolders)+len(folderCounts))
	for _, f := range savedFolders {
		folderSeen[f] = true
		folderItems = append(folderItems, folderCount{Name: f, Count: folderCounts[f]})
		folders = append(folders, f)
	}
	var extraFolders []string
	for f := range folderCounts {
		if !folderSeen[f] {
			extraFolders = append(extraFolders, f)
		}
	}
	sort.Strings(extraFolders)
	for _, f := range extraFolders {
		folderItems = append(folderItems, folderCount{Name: f, Count: folderCounts[f]})
		folders = append(folders, f)
	}

	type categoryCount struct {
		Category string `json:"category"`
		Count    int    `json:"count"`
	}
	categories := make([]categoryCount, 0, len(catsSet))
	for _, rule := range inspirationCategoryRules {
		if c := catsSet[rule.Name]; c > 0 {
			categories = append(categories, categoryCount{Category: rule.Name, Count: c})
		}
	}
	if c := catsSet["其他灵感"]; c > 0 {
		categories = append(categories, categoryCount{Category: "其他灵感", Count: c})
	}

	type tagCount struct {
		Tag   string `json:"tag"`
		Count int    `json:"count"`
	}
	var tags []tagCount
	for t, c := range tagsSet {
		tags = append(tags, tagCount{Tag: t, Count: c})
	}
	sort.Slice(tags, func(i, j int) bool {
		if tags[i].Count != tags[j].Count {
			return tags[i].Count > tags[j].Count
		}
		return tags[i].Tag < tags[j].Tag
	})

	clipEp := strings.TrimRight(s.Addr(), "/")
	clipExtDir, clipExtExists := s.EnsureClipperExtension()
	return map[string]any{
		"ok":                  true,
		"items":               items,
		"totalCount":          totalCount,
		"favoriteCount":       favoriteCount,
		"ungroupedCount":      ungroupedCount,
		"folderItems":         folderItems,
		"categories":          categories,
		"folders":             folders,
		"tags":                tags,
		"clipToken":           settings.EnsureClipToken(),
		"clipEndpoint":        clipEp,
		"clipExtensionDir":    clipExtDir,
		"clipExtensionExists": clipExtExists,
		"siteBase":            s.Site.Base(),
	}, nil
}

func (s *Server) inspirationsFolderCreate(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Name string `json:"name"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	name, err := cleanInspirationFolderName(body.Name)
	if err != nil {
		return nil, err
	}
	existing := s.loadSavedInspirationFolders()
	for _, f := range existing {
		if f == name {
			return nil, bad("分组「" + name + "」已存在")
		}
	}
	saved, err := s.saveInspirationFolders(append(existing, name))
	if err != nil {
		return nil, err
	}
	s.Emit("inspirations", map[string]any{"updated": true, "folders": true})
	return map[string]any{"ok": true, "name": name, "folders": saved}, nil
}

func (s *Server) inspirationsFolderRename(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		OldName string `json:"oldName"`
		NewName string `json:"newName"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	oldName := strings.TrimSpace(body.OldName)
	if oldName == "" {
		return nil, bad("缺少原分组名称")
	}
	newName, err := cleanInspirationFolderName(body.NewName)
	if err != nil {
		return nil, err
	}
	existing := s.loadSavedInspirationFolders()
	if oldName != newName {
		for _, f := range existing {
			if f == newName {
				return nil, bad("分组「" + newName + "」已存在")
			}
		}
	}
	replaced := false
	next := make([]string, 0, len(existing)+1)
	for _, f := range existing {
		if f == oldName {
			next = append(next, newName)
			replaced = true
		} else {
			next = append(next, f)
		}
	}
	if !replaced {
		next = append(next, newName)
	}
	saved, err := s.saveInspirationFolders(next)
	if err != nil {
		return nil, err
	}

	docs, err := s.DB.ListDocs("inspiration", false)
	if err != nil {
		return nil, err
	}
	updatedCount := 0
	for _, d := range docs {
		var data inspirationData
		_ = json.Unmarshal(d.Data, &data)
		if strings.TrimSpace(data.Folder) == oldName {
			data.Folder = newName
			if _, sErr := s.saveInspiration(d.ID, data); sErr == nil {
				updatedCount++
			}
		}
	}
	s.Emit("inspirations", map[string]any{"updated": true, "folders": true})
	return map[string]any{
		"ok":           true,
		"oldName":      oldName,
		"newName":      newName,
		"updatedCount": updatedCount,
		"folders":      saved,
	}, nil
}

func (s *Server) inspirationsFolderDelete(w http.ResponseWriter, r *http.Request) (any, error) {
	name := strings.TrimSpace(r.URL.Query().Get("name"))
	if name == "" && r.Body != nil {
		var body struct {
			Name string `json:"name"`
		}
		_ = decode(r, &body)
		name = strings.TrimSpace(body.Name)
	}
	if name == "" {
		return nil, bad("缺少要删除的分组名称")
	}
	existing := s.loadSavedInspirationFolders()
	next := make([]string, 0, len(existing))
	for _, f := range existing {
		if f != name {
			next = append(next, f)
		}
	}
	saved, err := s.saveInspirationFolders(next)
	if err != nil {
		return nil, err
	}

	docs, err := s.DB.ListDocs("inspiration", false)
	if err != nil {
		return nil, err
	}
	moved := 0
	for _, d := range docs {
		var data inspirationData
		_ = json.Unmarshal(d.Data, &data)
		if strings.TrimSpace(data.Folder) == name {
			data.Folder = ""
			if _, sErr := s.saveInspiration(d.ID, data); sErr == nil {
				moved++
			}
		}
	}
	s.Emit("inspirations", map[string]any{"updated": true, "folders": true})
	return map[string]any{
		"ok":               true,
		"name":             name,
		"movedToUngrouped": moved,
		"folders":          saved,
	}, nil
}

func (s *Server) inspirationsBatchFolder(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		IDs    []string `json:"ids"`
		Folder string   `json:"folder"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	if len(body.IDs) == 0 {
		return nil, bad("请先选择至少一条灵感")
	}
	targetFolder := strings.TrimSpace(body.Folder)
	if targetFolder == inspirationUngroupedToken {
		targetFolder = ""
	}
	if targetFolder != "" {
		clean, err := cleanInspirationFolderName(targetFolder)
		if err != nil {
			return nil, err
		}
		targetFolder = clean
		s.ensureInspirationFolder(targetFolder)
	}

	updatedCount := 0
	for _, rawID := range body.IDs {
		id := strings.TrimSpace(rawID)
		if id == "" {
			continue
		}
		cur, err := s.readInspiration(id)
		if err != nil {
			continue
		}
		d := cur.inspirationData
		d.Folder = targetFolder
		if _, err := s.saveInspiration(id, d); err == nil {
			updatedCount++
		}
	}
	s.Emit("inspirations", map[string]any{"updated": true, "folders": true})
	return map[string]any{
		"ok":           true,
		"folder":       targetFolder,
		"updatedCount": updatedCount,
	}, nil
}

func resolveClipperExtensionDirFrom(exePath, wd, dataDir string) (string, bool) {
	seen := map[string]struct{}{}
	var candidates []string
	addCand := func(parts ...string) {
		p := filepath.Clean(filepath.Join(parts...))
		if abs, err := filepath.Abs(p); err == nil {
			p = abs
		}
		if _, ok := seen[p]; ok {
			return
		}
		seen[p] = struct{}{}
		candidates = append(candidates, p)
	}

	var exeDir string
	if strings.TrimSpace(exePath) != "" {
		if resolved, err := filepath.EvalSymlinks(exePath); err == nil && resolved != "" {
			exePath = resolved
		}
		exeDir = filepath.Dir(exePath)
		// 1. Packaged release: extensions/handraw-clipper alongside executable
		addCand(exeDir, "extensions", "handraw-clipper")
		// 2. macOS .app bundle: Contents/MacOS/handraw -> Contents/Resources/extensions/handraw-clipper
		addCand(exeDir, "..", "Resources", "extensions", "handraw-clipper")
		// 3. Dev build inside dist/: <repo>/dist/handraw.exe -> <repo>/extensions/handraw-clipper
		addCand(exeDir, "..", "extensions", "handraw-clipper")
	}
	if strings.TrimSpace(wd) != "" {
		addCand(wd, "extensions", "handraw-clipper")
		addCand(wd, "..", "extensions", "handraw-clipper")
	}
	if strings.TrimSpace(dataDir) != "" {
		addCand(dataDir, "extensions", "handraw-clipper")
	}

	for _, c := range candidates {
		if fi, err := os.Stat(filepath.Join(c, "manifest.json")); err == nil && !fi.IsDir() {
			return c, true
		}
	}
	if exeDir != "" {
		p := filepath.Join(exeDir, "extensions", "handraw-clipper")
		if abs, err := filepath.Abs(p); err == nil {
			return abs, false
		}
		return filepath.Clean(p), false
	}
	if len(candidates) > 0 {
		return candidates[0], false
	}
	return filepath.Join("extensions", "handraw-clipper"), false
}

func resolveClipperExtensionDir() (string, bool) {
	exe, _ := os.Executable()
	wd, _ := os.Getwd()
	return resolveClipperExtensionDirFrom(exe, wd, appdir.Root())
}

func (s *Server) clipBaseURL() string {
	ep := strings.TrimRight(strings.TrimSpace(s.Addr()), "/")
	if ep == "" {
		return fmt.Sprintf("http://127.0.0.1:%d", DefaultPort)
	}
	return ep
}

// EnsureClipperExtension materializes the embedded handraw-clipper Chrome/Edge
// extension into the user's data directory and writes pre-paired defaults.json
// so single-binary users never have to find files or paste tokens manually (#185).
func (s *Server) EnsureClipperExtension() (string, bool) {
	dst := filepath.Join(appdir.Root(), "extensions", "handraw-clipper")
	if abs, err := filepath.Abs(dst); err == nil {
		dst = abs
	}
	defs := extensions.ClipperDefaults{
		ClientURL: s.clipBaseURL(),
		ClipToken: settings.EnsureClipToken(),
		SiteBase:  settings.Get().SiteBase,
	}
	if err := extensions.EnsureClipper(dst, defs); err == nil {
		return dst, true
	}
	return resolveClipperExtensionDir()
}

func (s *Server) inspirationsFetchURL(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		URL string `json:"url"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	ext, err := s.extractInspirationFromURL(r.Context(), body.URL)
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "extracted": ext}, nil
}

func (s *Server) inspirationsCreate(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Title          string            `json:"title"`
		ImagePath      string            `json:"imagePath"`
		ImageDataURL   string            `json:"imageDataUrl"`
		ImageURL       string            `json:"imageUrl"`
		Prompt         string            `json:"prompt"`
		PromptZh       string            `json:"promptZh"`
		RawText        string            `json:"rawText"`
		Slots          []inspirationSlot `json:"slots"`
		Tags           []string          `json:"tags"`
		Folder         string            `json:"folder"`
		Notes          string            `json:"notes"`
		Source         string            `json:"source"`
		SourceURL      string            `json:"sourceUrl"`
		SourceAuthor   string            `json:"sourceAuthor"`
		RunID          string            `json:"runId"`
		WorkID         string            `json:"workId"`
		Recipe         map[string]any    `json:"recipe"`
		RefSpecs       []RunRefMeta      `json:"refSpecs"`
		SuggestedStyle string            `json:"suggestedStyle"`
		AutoOrganize   bool              `json:"autoOrganize"`
		SyncCollection bool              `json:"syncCollection"`
		AutoShareSkip  bool              `json:"autoShareSkip"`
		AutoSharePrice int               `json:"autoSharePrice"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}

	// If the caller pasted a bare URL instead of actual text, fetch real content via
	// the platform URL adapter registry so AI organize never hallucinates from a URL (#88).
	bareCandidate := ""
	if u, ok := isBareURL(body.RawText); ok && (strings.TrimSpace(body.Prompt) == "" || strings.TrimSpace(body.Prompt) == strings.TrimSpace(body.RawText)) {
		bareCandidate = u
	} else if u, ok := isBareURL(body.Prompt); ok && strings.TrimSpace(body.RawText) == "" {
		bareCandidate = u
	} else if strings.TrimSpace(body.RawText) == "" && strings.TrimSpace(body.Prompt) == "" && strings.TrimSpace(body.ImageDataURL) == "" && strings.TrimSpace(body.ImagePath) == "" {
		if u, ok := isBareURL(body.SourceURL); ok {
			bareCandidate = u
		}
	}
	if bareCandidate != "" {
		ext, err := s.extractInspirationFromURL(r.Context(), bareCandidate)
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(ext.Text) == "" && len(ext.Images) == 0 {
			return nil, bad(firstStr(ext.Warning, "未能从该链接抓取到正文或配图，请改用「Chrome 灵感捕手」剪藏或手动粘贴内容"))
		}
		body.RawText = ext.Text
		body.Prompt = ext.Text
		body.SourceURL = firstStr(ext.SourceURL, bareCandidate)
		if strings.TrimSpace(body.SourceAuthor) == "" {
			body.SourceAuthor = ext.Author
		}
		if strings.TrimSpace(body.Title) == "" {
			body.Title = ext.Title
		}
		if ext.Platform != "" {
			body.Source = ext.Platform
		}
		if strings.TrimSpace(body.ImageURL) == "" && len(ext.Images) > 0 {
			body.ImageURL = ext.Images[0]
		}
	}

	if strings.TrimSpace(body.SourceURL) == "" {
		body.SourceURL = extractFirstNetworkURL(body.RawText, body.Prompt, body.Notes)
	}

	id := jobs.NewID("insp")
	imgPath := strings.TrimSpace(body.ImagePath)
	if imgPath != "" {
		imgPath = normalizeLocalRef(imgPath)
	}
	if imgPath == "" && strings.HasPrefix(strings.TrimSpace(body.ImageDataURL), "data:image/") {
		raw, err := decodeDataURL(body.ImageDataURL)
		if err != nil {
			return nil, bad("图片格式无效：" + err.Error())
		}
		saved, _, err := saveInspirationImageBytes(id, raw)
		if err != nil {
			return nil, err
		}
		imgPath = saved
	}
	imageWarning := ""
	if imgPath == "" && strings.HasPrefix(strings.TrimSpace(body.ImageURL), "http") {
		if raw, err := fetchRemoteImageBytes(r.Context(), body.ImageURL, body.SourceURL); err == nil && len(raw) > 0 {
			if saved, _, sErr := saveInspirationImageBytes(id, raw); sErr == nil {
				imgPath = saved
			}
		} else if err != nil {
			imageWarning = "远端图片下载到本地失败，已保留原图链接（可在详情页点击重新拉取）"
			if s.Telemetry != nil {
				s.Telemetry.ReportError(telemetry.ErrorReport{
					Category: "clip_image_fail",
					Severity: "warn",
					Source:   "backend",
					Route:    "POST /api/inspirations",
					Domain:   telemetry.SanitizeDomain(body.ImageURL),
					Message:  err.Error(),
				})
			}
		}
	}

	if imgPath == "" && strings.TrimSpace(body.ImageURL) == "" && strings.TrimSpace(body.Prompt) == "" && strings.TrimSpace(body.RawText) == "" {
		return nil, bad("请至少提供图片或提示词内容")
	}

	folderVal := strings.TrimSpace(body.Folder)
	if folderVal == inspirationUngroupedToken {
		folderVal = ""
	}
	if folderVal != "" {
		if clean, fErr := cleanInspirationFolderName(folderVal); fErr == nil {
			folderVal = clean
			s.ensureInspirationFolder(folderVal)
		}
	}
	refSpecs := body.RefSpecs
	if len(refSpecs) == 0 && strings.TrimSpace(body.RunID) != "" {
		if linkedRun, rErr := s.DB.GetRun(strings.TrimSpace(body.RunID)); rErr == nil {
			refSpecs = extractRunRefMeta(linkedRun)
		}
	}
	data := inspirationData{
		Title:          strings.TrimSpace(body.Title),
		ImagePath:      imgPath,
		ImageURL:       strings.TrimSpace(body.ImageURL),
		Prompt:         strings.TrimSpace(firstStr(body.Prompt, body.RawText)),
		PromptZh:       strings.TrimSpace(body.PromptZh),
		RawText:        strings.TrimSpace(body.RawText),
		Slots:          body.Slots,
		Tags:           normalizeInspirationTags(body.Tags),
		Folder:         folderVal,
		Notes:          strings.TrimSpace(body.Notes),
		Source:         firstStr(strings.TrimSpace(body.Source), "import"),
		SourceURL:      strings.TrimSpace(body.SourceURL),
		SourceAuthor:   strings.TrimSpace(body.SourceAuthor),
		RunID:          strings.TrimSpace(body.RunID),
		WorkID:         strings.TrimSpace(body.WorkID),
		Recipe:         body.Recipe,
		RefSpecs:       refSpecs,
		SuggestedStyle: strings.TrimSpace(body.SuggestedStyle),
	}
	item, err := s.saveInspiration(id, data)
	if err != nil {
		return nil, err
	}
	if body.SyncCollection && body.WorkID != "" && s.Site != nil && s.Site.LoggedIn() {
		_, _ = s.Site.Send(r.Context(), http.MethodPost, "/api/collections/toggle", map[string]any{
			"bucket":   "works",
			"targetId": body.WorkID,
			"action":   "set",
		})
	}
	if body.AutoOrganize && strings.TrimSpace(firstStr(item.RawText, item.Prompt)) != "" {
		if org, oErr := s.organizeInspirationItem(r.Context(), item); oErr == nil {
			item = org
		} else if strings.TrimSpace(item.Folder) == "" {
			item = s.autoAssignInspirationFolderWithAI(r.Context(), item, !shouldSkipInspirationClassifyFallback(oErr))
		}
	} else if strings.TrimSpace(item.Folder) == "" {
		item = s.autoAssignInspirationFolder(r.Context(), item)
	}
	s.Emit("inspirations", map[string]any{"updated": true, "id": item.ID})
	s.MaybeScheduleInspirationAutoShare(item, body.AutoShareSkip, body.AutoSharePrice)
	resp := map[string]any{"ok": true, "item": item}
	if imageWarning != "" {
		resp["imageWarning"] = imageWarning
	}
	return resp, nil
}

func (s *Server) inspirationsPatch(w http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	cur, err := s.readInspiration(id)
	if err != nil {
		return nil, err
	}
	var body struct {
		Title          *string            `json:"title"`
		Prompt         *string            `json:"prompt"`
		PromptZh       *string            `json:"promptZh"`
		RawText        *string            `json:"rawText"`
		Notes          *string            `json:"notes"`
		Folder         *string            `json:"folder"`
		Tags           *[]string          `json:"tags"`
		Slots          *[]inspirationSlot `json:"slots"`
		SuggestedStyle *string            `json:"suggestedStyle"`
		SourceURL      *string            `json:"sourceUrl"`
		SourceAuthor   *string            `json:"sourceAuthor"`
		Recipe         map[string]any     `json:"recipe"`
		Favorite       *bool              `json:"favorite"`
		Liked          *bool              `json:"liked"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	d := cur.inspirationData
	if body.Title != nil {
		d.Title = strings.TrimSpace(*body.Title)
	}
	if body.Prompt != nil {
		d.Prompt = strings.TrimSpace(*body.Prompt)
	}
	if body.PromptZh != nil {
		d.PromptZh = strings.TrimSpace(*body.PromptZh)
	}
	if body.RawText != nil {
		d.RawText = strings.TrimSpace(*body.RawText)
	}
	if body.Notes != nil {
		d.Notes = strings.TrimSpace(*body.Notes)
	}
	if body.Folder != nil {
		fv := strings.TrimSpace(*body.Folder)
		if fv == inspirationUngroupedToken {
			fv = ""
		}
		if fv != "" {
			clean, fErr := cleanInspirationFolderName(fv)
			if fErr != nil {
				return nil, fErr
			}
			fv = clean
			s.ensureInspirationFolder(fv)
		}
		d.Folder = fv
	}
	if body.Tags != nil {
		d.Tags = normalizeInspirationTags(*body.Tags)
	}
	if body.Slots != nil {
		d.Slots = *body.Slots
	}
	if body.SuggestedStyle != nil {
		d.SuggestedStyle = strings.TrimSpace(*body.SuggestedStyle)
	}
	if body.SourceURL != nil {
		su := strings.TrimSpace(*body.SourceURL)
		if su != "" && !strings.HasPrefix(strings.ToLower(su), "http://") && !strings.HasPrefix(strings.ToLower(su), "https://") {
			return nil, bad("来源链接须以 http:// 或 https:// 开头")
		}
		d.SourceURL = su
	}
	if body.SourceAuthor != nil {
		d.SourceAuthor = strings.TrimSpace(*body.SourceAuthor)
	}
	if body.Recipe != nil {
		d.Recipe = body.Recipe
	}
	if body.Favorite != nil {
		d.Favorite = *body.Favorite
	}
	if body.Liked != nil {
		d.Liked = *body.Liked
	}
	item, err := s.saveInspiration(id, d)
	if err != nil {
		return nil, err
	}
	contentChanged := body.Title != nil || body.Prompt != nil || body.PromptZh != nil ||
		body.Notes != nil || body.Tags != nil || body.Slots != nil ||
		body.SuggestedStyle != nil || body.SourceURL != nil || body.SourceAuthor != nil ||
		body.Recipe != nil || body.Folder != nil
	s.Emit("inspirations", map[string]any{"updated": true, "id": item.ID, "socialOnly": !contentChanged})
	resp := map[string]any{"ok": true, "item": item}
	if contentChanged && item.PublishedID != "" {
		if s.Site == nil || !s.Site.LoggedIn() {
			resp["cloudSynced"] = false
			resp["cloudSyncError"] = "请先登录手绘风账号后再同步到网上"
		} else {
			syncCtx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
			synced, syncErr := s.syncPublishedInspirationOnline(syncCtx, item)
			cancel()
			if synced {
				resp["cloudSynced"] = true
			} else if syncErr != nil {
				resp["cloudSynced"] = false
				resp["cloudSyncError"] = syncErr.Error()
			} else {
				resp["cloudSynced"] = false
				resp["cloudSyncError"] = "提示词为空，无法同步到网上"
			}
		}
	}
	return resp, nil
}

// cleanupInspirationLocalImage removes a cached inspiration image ONLY when it
// resides inside <appdir>/library/inspirations/, never touching original files
// in the user's works directory (#195).
func cleanupInspirationLocalImage(imgPath string) {
	p := strings.TrimSpace(imgPath)
	if p == "" {
		return
	}
	baseDir, err1 := filepath.Abs(inspirationImageDir())
	absPath, err2 := filepath.Abs(p)
	if err1 != nil || err2 != nil {
		return
	}
	rel, err := filepath.Rel(baseDir, absPath)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || filepath.IsAbs(rel) {
		return
	}
	_ = os.Remove(absPath)
}

func (s *Server) inspirationsDelete(w http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	if cur, err := s.readInspiration(id); err == nil {
		cleanupInspirationLocalImage(cur.ImagePath)
		for _, path := range cur.RemixImages {
			cleanupInspirationLocalImage(path)
		}
	}
	if err := s.DB.DeleteDocHard("inspiration", id); err != nil {
		return nil, err
	}
	s.RemoveAutoShareByTarget(id)
	s.Emit("inspirations", map[string]any{"updated": true, "deleted": id})
	return okv, nil
}

func (s *Server) inspirationsBatchDelete(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		IDs []string `json:"ids"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	if len(body.IDs) == 0 {
		return nil, bad("请先选择要删除的灵感")
	}
	seen := map[string]bool{}
	deleted := 0
	for _, rawID := range body.IDs {
		id := strings.TrimSpace(rawID)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		if cur, err := s.readInspiration(id); err == nil {
			cleanupInspirationLocalImage(cur.ImagePath)
			for _, path := range cur.RemixImages {
				cleanupInspirationLocalImage(path)
			}
		}
		if err := s.DB.DeleteDocHard("inspiration", id); err == nil {
			deleted++
		}
	}
	s.Emit("inspirations", map[string]any{"updated": true, "batchDeleted": deleted})
	return map[string]any{"ok": true, "deleted": deleted}, nil
}

func (s *Server) inspirationsClipPing(w http.ResponseWriter, r *http.Request) (any, error) {
	return map[string]any{
		"ok":       true,
		"app":      "handraw-client",
		"version":  s.Version,
		"loggedIn": s.Site != nil && s.Site.LoggedIn(),
	}, nil
}

var rePromptInReplyTeaser = regexp.MustCompile(`(?i)评论区|楼下|回复里|回复中|评论里|评论中|见评论|在评论|看评论|附评论|置顶评论|提示词在|提示在|提示如下|咒语在|提示在下方|prompt\b.{0,30}(below|reply|replies|comment|comments|thread|👇|⬇️|⬇|↓)|in the (reply|replies|comments)|reply below|thread below|check (the )?comments|👇|⬇️|⬇|↓|🧵`)

func looksLikePromptInReplyTeaser(s string) bool {
	return rePromptInReplyTeaser.MatchString(strings.TrimSpace(s))
}

func (s *Server) inspirationsClip(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Title         string   `json:"title"`
		ImageDataURL  string   `json:"imageDataUrl"`
		ImageURL      string   `json:"imageUrl"`
		RawText       string   `json:"rawText"`
		Text          string   `json:"text"`
		Prompt        string   `json:"prompt"`
		ReplyTexts    []string `json:"replyTexts"`
		ReplyURLs     []string `json:"replyUrls"`
		SourceURL     string   `json:"sourceUrl"`
		SourceAuthor  string   `json:"sourceAuthor"`
		SourceChannel string   `json:"sourceChannel"`
		Tags          []string `json:"tags"`
		Folder        string   `json:"folder"`
		AutoOrganize  *bool    `json:"autoOrganize"`
		Truncated     bool     `json:"truncated"`
		LastClipError *struct {
			Channel string `json:"channel"`
			Reason  string `json:"reason"`
		} `json:"lastClipError,omitempty"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	if body.LastClipError != nil && strings.TrimSpace(body.LastClipError.Reason) != "" && s.Telemetry != nil {
		s.Telemetry.ReportError(telemetry.ErrorReport{
			Category: "clipper_fail",
			Severity: "warn",
			Source:   "clipper",
			Route:    strings.ToLower(strings.TrimSpace(firstStr(body.LastClipError.Channel, "chrome"))),
			Message:  strings.TrimSpace(body.LastClipError.Reason),
		})
	}
	rawTxt := strings.TrimSpace(firstStr(body.RawText, body.Text))
	prm := strings.TrimSpace(firstStr(body.Prompt, rawTxt))
	if strings.TrimSpace(body.SourceURL) == "" {
		body.SourceURL = extractFirstNetworkURL(rawTxt, prm)
	}
	isXClip := strings.EqualFold(strings.TrimSpace(body.SourceChannel), "x") || isXStatusURL(body.SourceURL)

	// Expand truncated Note Tweet author replies via FxTwitter/VxTwitter when replyUrls are supplied (#222).
	replyTexts := make([]string, 0, len(body.ReplyTexts))
	for i, rt := range body.ReplyTexts {
		clean := strings.TrimSpace(rt)
		if i < len(body.ReplyURLs) && isXStatusURL(body.ReplyURLs[i]) && (clean == "" || looksLikeTruncatedXClip(clean)) {
			fetchCtx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
			ext, err := s.extractInspirationFromURL(fetchCtx, strings.TrimSpace(body.ReplyURLs[i]))
			cancel()
			if err == nil {
				extText := strings.TrimSpace(ext.Text)
				if len([]rune(extText)) > len([]rune(clean)) {
					clean = extText
				}
			}
		}
		if clean != "" {
			replyTexts = append(replyTexts, clean)
		}
	}

	if isXClip {
		if rawTxt == "" && len(replyTexts) == 0 && !body.Truncated && strings.TrimSpace(body.Prompt) != "" {
			// Direct caller supplied explicit cleaned prompt with no scraped tweet rawText (#220, #229).
			rawTxt = strings.TrimSpace(body.Prompt)
			prm = rawTxt
		} else {
			baseMain, preReplies := splitPreMergedXText(rawTxt)
			if len(replyTexts) == 0 && len(preReplies) > 0 {
				replyTexts = preReplies
			}
			// Always expand truncated Note Tweet main text via FxTwitter/VxTwitter (#96, #229),
			// even if author replies exist, so main-tweet prompts are never truncated.
			if isXStatusURL(body.SourceURL) && (body.Truncated || looksLikeTruncatedXClip(baseMain)) {
				fetchCtx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
				ext, err := s.extractInspirationFromURL(fetchCtx, strings.TrimSpace(body.SourceURL))
				cancel()
				if err == nil {
					extText := strings.TrimSpace(ext.Text)
					if len([]rune(extText)) > len([]rune(baseMain)) {
						baseMain = extText
					}
					if strings.TrimSpace(body.ImageURL) == "" && strings.TrimSpace(body.ImageDataURL) == "" && len(ext.Images) > 0 {
						body.ImageURL = ext.Images[0]
					}
					if strings.TrimSpace(body.SourceAuthor) == "" && strings.TrimSpace(ext.Author) != "" {
						body.SourceAuthor = strings.TrimSpace(ext.Author)
					}
					if strings.TrimSpace(ext.SourceURL) != "" {
						body.SourceURL = strings.TrimSpace(ext.SourceURL)
					}
				}
			}

			// Extract clean prompt only, filtering out stranger @mention chatter and hype (#229).
			// If neither main tweet nor author self-replies contain an actual prompt, prm is "".
			cleanPrm, cleanReplies := resolveCleanXPrompt(baseMain, replyTexts, body.SourceAuthor)
			prm = cleanPrm
			if len(cleanReplies) > 0 {
				joinedRep := strings.Join(cleanReplies, "\n\n")
				if baseMain != "" {
					rawTxt = "[主推文]\n" + baseMain + "\n\n[作者评论区补充]\n" + joinedRep
				} else {
					rawTxt = joinedRep
				}
			} else {
				rawTxt = baseMain
			}
		}
	} else if len(replyTexts) > 0 {
		baseMain, _ := splitPreMergedXText(rawTxt)
		var extra []string
		for _, c := range replyTexts {
			if c != "" && !strings.Contains(baseMain, c) {
				extra = append(extra, c)
			}
		}
		if len(extra) > 0 {
			joined := strings.Join(extra, "\n\n")
			if baseMain == "" {
				rawTxt = joined
				prm = joined
			} else {
				rawTxt = "[主推文]\n" + baseMain + "\n\n[作者评论区补充]\n" + joined
				prm = rawTxt
			}
		}
	}

	if strings.TrimSpace(body.ImageDataURL) == "" && strings.TrimSpace(body.ImageURL) == "" && prm == "" && rawTxt == "" {
		return nil, bad("剪藏内容至少需要包含图片或文字")
	}

	id := jobs.NewID("insp")
	imgPath := ""
	imageWarning := ""
	if strings.HasPrefix(strings.TrimSpace(body.ImageDataURL), "data:image/") {
		if raw, err := decodeDataURL(body.ImageDataURL); err == nil {
			if p, _, sErr := saveInspirationImageBytes(id, raw); sErr == nil {
				imgPath = p
			}
		}
	}
	if imgPath == "" && strings.HasPrefix(strings.TrimSpace(body.ImageURL), "http") {
		if raw, err := fetchRemoteImageBytes(r.Context(), body.ImageURL, body.SourceURL); err == nil {
			if p, _, sErr := saveInspirationImageBytes(id, raw); sErr == nil {
				imgPath = p
			}
		} else if err != nil {
			imageWarning = "远端图片暂未拉到本地，已保留原图链接（可在灵感详情页重试）"
			if s.Telemetry != nil {
				s.Telemetry.ReportError(telemetry.ErrorReport{
					Category: "clip_image_fail",
					Severity: "warn",
					Source:   "backend",
					Route:    "POST /api/inspirations/clip",
					Domain:   telemetry.SanitizeDomain(body.ImageURL),
					Message:  err.Error(),
				})
			}
		}
	}

	ch := strings.ToLower(strings.TrimSpace(body.SourceChannel))
	if ch == "" {
		lowURL := strings.ToLower(body.SourceURL)
		if strings.Contains(lowURL, "x.com") || strings.Contains(lowURL, "twitter.com") {
			ch = "x"
		} else if strings.Contains(lowURL, "chatgpt.com") || strings.Contains(lowURL, "chat.openai.com") {
			ch = "chatgpt"
		} else {
			ch = "chrome"
		}
	}
	folder := ""
	if strings.TrimSpace(body.Folder) != "" {
		if cleanFolder, fErr := cleanInspirationFolderName(body.Folder); fErr == nil {
			folder = cleanFolder
			s.ensureInspirationFolder(folder)
		}
	}
	data := inspirationData{
		Title:        strings.TrimSpace(body.Title),
		ImagePath:    imgPath,
		ImageURL:     strings.TrimSpace(body.ImageURL),
		Prompt:       prm,
		RawText:      rawTxt,
		Tags:         body.Tags,
		Folder:       folder,
		Source:       ch,
		SourceURL:    strings.TrimSpace(body.SourceURL),
		SourceAuthor: strings.TrimSpace(body.SourceAuthor),
	}
	item, err := s.saveInspiration(id, data)
	if err != nil {
		return nil, err
	}
	s.Emit("inspirations", map[string]any{"updated": true, "clipped": true, "id": item.ID, "title": item.Title})

	// Run AI organization in the background so the Chrome extension gets an instant response.
	shouldOrg := body.AutoOrganize == nil || *body.AutoOrganize
	if shouldOrg && strings.TrimSpace(firstStr(item.RawText, item.Prompt)) != "" {
		go func(it inspirationItem) {
			cctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
			defer cancel()
			finalItem := it
			if org, err := s.organizeInspirationItem(cctx, it); err == nil {
				finalItem = org
				s.Emit("inspirations", map[string]any{"updated": true, "organized": true, "id": org.ID})
			} else if strings.TrimSpace(it.Folder) == "" {
				if assigned := s.autoAssignInspirationFolderWithAI(cctx, it, !shouldSkipInspirationClassifyFallback(err)); assigned.Folder != it.Folder {
					finalItem = assigned
					s.Emit("inspirations", map[string]any{"updated": true, "id": assigned.ID})
				}
			}
			s.MaybeScheduleInspirationAutoShare(finalItem, false, 0)
		}(item)
	} else {
		if strings.TrimSpace(item.Folder) == "" {
			item = s.autoAssignInspirationFolder(r.Context(), item)
		}
		s.MaybeScheduleInspirationAutoShare(item, false, 0)
	}
	resp := map[string]any{"ok": true, "item": item}
	if imageWarning != "" {
		resp["imageWarning"] = imageWarning
	}
	return resp, nil
}

// inspirationsRefetchImage downloads a clipped inspiration's remote image URL
// (or re-extracts it from SourceURL) and caches it locally on disk (#193).
func (s *Server) inspirationsRefetchImage(w http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	cur, err := s.readInspiration(id)
	if err != nil {
		return nil, err
	}
	targetURL := strings.TrimSpace(cur.ImageURL)
	if targetURL == "" && strings.HasPrefix(strings.TrimSpace(cur.SourceURL), "http") {
		if ext, eErr := s.extractInspirationFromURL(r.Context(), cur.SourceURL); eErr == nil && len(ext.Images) > 0 {
			targetURL = strings.TrimSpace(ext.Images[0])
		}
	}
	if targetURL == "" {
		return nil, bad("该灵感没有可重新拉取的图片地址")
	}
	raw, err := fetchRemoteImageBytes(r.Context(), targetURL, cur.SourceURL)
	if err != nil {
		return nil, bad("重新拉取图片失败：" + err.Error())
	}
	saved, _, err := saveInspirationImageBytes(id, raw)
	if err != nil {
		return nil, err
	}
	d := cur.inspirationData
	d.ImagePath = saved
	d.ImageURL = targetURL
	item, err := s.saveInspiration(id, d)
	if err != nil {
		return nil, err
	}
	s.Emit("inspirations", map[string]any{"updated": true, "id": item.ID})
	return map[string]any{"ok": true, "item": item}, nil
}

func (s *Server) organizeInspirationItem(ctx context.Context, item inspirationItem) (inspirationItem, error) {
	sourceText := strings.TrimSpace(firstStr(item.RawText, item.Prompt, item.Title))
	if sourceText == "" {
		return item, bad("没有可供 AI 整理的原文或提示词")
	}

	// Anti-hallucination guard: never send a bare URL to the LLM; resolve real content first (#88).
	if bareURL, ok := isBareURL(sourceText); ok {
		ext, err := s.extractInspirationFromURL(ctx, bareURL)
		if err != nil {
			return item, bad("原始内容仅为链接且抓取失败（" + err.Error() + "），已中止 AI 整理以避免编造内容")
		}
		if ext == nil || strings.TrimSpace(ext.Text) == "" {
			msg := "原始内容仅为链接且未能抓取到正文，已中止 AI 整理以避免编造内容；请改用「Chrome 灵感捕手」剪藏或手动粘贴正文"
			if ext != nil && strings.TrimSpace(ext.Warning) != "" {
				msg = ext.Warning
			}
			return item, bad(msg)
		}
		d := item.inspirationData
		d.RawText = ext.Text
		d.Prompt = ext.Text
		d.SourceURL = firstStr(ext.SourceURL, bareURL)
		if d.SourceAuthor == "" {
			d.SourceAuthor = ext.Author
		}
		if ext.Platform != "" {
			d.Source = ext.Platform
		}
		if d.ImagePath == "" && len(ext.Images) > 0 {
			d.ImageURL = ext.Images[0]
			if rawImg, dErr := fetchRemoteImageBytes(ctx, ext.Images[0]); dErr == nil && len(rawImg) > 0 {
				if saved, _, sErr := saveInspirationImageBytes(item.ID, rawImg); sErr == nil {
					d.ImagePath = saved
				}
			}
		}
		if updated, sErr := s.saveInspiration(item.ID, d); sErr == nil {
			item = updated
		}
		sourceText = strings.TrimSpace(ext.Text)
	}

	styleHint := ""
	if p := s.Pack(); p != nil && len(p.Styles) > 0 {
		snap := s.communityCatalog(ctx, false)
		overridden := map[string]bool{}
		for _, st := range snap.Styles {
			overridden[strings.ToUpper(strings.TrimSpace(st.Number))] = true
		}
		var sample []string
		for _, st := range p.Styles {
			if len(sample) >= 40 {
				break
			}
			if overridden[strings.ToUpper(strings.TrimSpace(st.Number))] {
				continue
			}
			sample = append(sample, st.Number+":"+firstStr(st.NameZh, st.GenerationName))
		}
		if len(sample) > 0 {
			styleHint = "\n部分可选手绘风画风编号参考：" + strings.Join(sample, " | ")
		}
	}

	existingFolders := s.loadSavedInspirationFolders()
	folderHint := ""
	if len(existingFolders) > 0 {
		folderHint = "\n用户现有分组列表（请务必从中挑选最贴近的 1 个填入 folder 字段；仅当现有分组完全无法覆盖时，才可给出一个 2~5 字的简洁中文新分组名）：" + strings.Join(existingFolders, "、")
	} else {
		folderHint = "\n当前暂无预设分组，请根据内容主题为 folder 字段生成一个 2~5 字的简洁中文分组名（如：科普信息图、角色设定、海报排版、人物写真、插画绘本、场景氛围、创意脑洞、电商主图等）。"
	}

	// Pre-strip stranger @mention chatter from X rawText before sending to LLM (#229)
	isXSource := strings.EqualFold(strings.TrimSpace(item.Source), "x") || isXStatusURL(item.SourceURL)
	if isXSource && strings.Contains(sourceText, "[作者评论区补充]") {
		bm, reps := splitPreMergedXText(sourceText)
		_, cleanReps := resolveCleanXPrompt(bm, reps, item.SourceAuthor)
		if len(cleanReps) > 0 {
			sourceText = "[主推文]\n" + bm + "\n\n[作者评论区补充]\n" + strings.Join(cleanReps, "\n\n")
		} else {
			sourceText = bm
		}
	}

	sysPrompt := `你是手绘风「灵感库」的 AI 提示词整理专家。
用户会粘贴一段从 X (Twitter)、小红书或网页抓取的真实内容（可能含英文推文、晒图感叹、emoji、话题标签、求赞废话、广告链接、评论区闲聊，以及可能分布在【主推文】或【作者评论区补充】中的生图提示词）。
请严格忠实于原始内容（严禁凭空编造原文中不存在的场景、主体或提示词），并严格遵守以下提取规则：
1. **只留提示词，彻底剥离一切无关内容**：去掉晒图感叹、引导语（如“提示词在评论区👇 / GPT Image 2 on fire 🔥”）、hashtag、广告/外链，以及**所有评论区里作者回复网友的闲聊/致谢**（例如 "@xxx Thanks / 是的呢 / 多谢关注 / 哈哈 / 点个关注"）。
2. **主推文与评论区综合判断**：如果真正的生图提示词就在【主推文】里，只提取主推文中的提示词并直接忽略无关评论；如果主推文只是引导语、真正提示词在【作者评论区补充】里，只提取评论区里的纯提示词并去掉引导语和闲聊。
3. **没有提示词就明确说没有，绝不硬凑**：如果整段原始内容里根本不包含真正的生图提示词（只有晒图感叹、作品介绍、外链或评论区聊天），必须返回 "hasPrompt": false, "prompt": "", "promptZh": "", "slots": []，严禁把闲聊、推文感叹或标题硬凑成提示词！

输出合法 JSON（不要 markdown 代码块，不要解释文字），包含以下字段：
{
  "hasPrompt": true,
  "title": "不超过22字的精准中文灵感标题",
  "prompt": "剥离一切推文废话/emoji/hashtag/评论闲聊后的纯净可执行生图提示词（若是英文提示词保留高质量英文；若本为中文保留高质量中文；无提示词时必须为空字符串 \"\"）",
  "promptZh": "自然易读的中文完整提示词版本（无提示词时必须为空字符串 \"\"）",
  "slots": [
    {"key": "subject", "label": "主体", "defaultValue": "原提示词中的主体"},
    {"key": "scene", "label": "场景/氛围", "defaultValue": "原场景"}
  ],
  "folder": "必须填写一个最匹配的分组名（优先从用户现有分组列表中选，不要留空或填「未分组」）",
  "tags": ["标签1", "标签2", "标签3"],
  "suggestedStyle": "仅当原提示词明确属于手绘/水彩/插画且高度匹配下方编号时才填写如 FA-002；若原提示词为 3D/写实摄影/电影/通用外部风格或无提示词，请务必留空字符串 \"\""
}
要求：slots 仅在有提示词时提炼 1~4 个最值得用户「做同款」时替换的关键变量；tags 提炼 2~4 个简洁可复用的中文多维标签（如画风/题材/用途，2~5 字，不带#），避免造生僻词；folder 必须根据内容主题归类（优先从现有分组列表挑选最匹配的一项，实在无法归入现有分组时给出 2~5 字简洁中文新分组名，不要留空）。` + folderHint + styleHint

	userPrompt := fmt.Sprintf("来源：%s\n作者：%s\n原标题：%s\n原始内容：\n%s",
		firstStr(item.Source, "web"),
		firstStr(item.SourceAuthor, "未知"),
		firstStr(item.Title, "未命名"),
		sourceText,
	)

	var rawReply string
	var callErr error
	if s.Site != nil && s.Site.LoggedIn() {
		res, err := s.Site.AIChat(ctx, site.AIChatRequest{
			Capability:   "text",
			FeatureScope: "client_inspiration_organize",
			JSONMode:     true,
			Messages: []providers.ChatMessage{
				{Role: "system", Content: sysPrompt},
				{Role: "user", Content: userPrompt},
			},
		})
		rawReply, callErr = res.Content, err
	} else {
		// Fall back to configured third-party OpenAI text provider
		if tp, modelID, ok := findTextProviderFor("text"); !ok {
			return item, bad("请先登录手绘风账号，或在「设置 → 第三方接口」配置文本模型以使用 AI 整理")
		} else {
			rawReply, callErr = providers.Chat(ctx, tp, modelID, []providers.ChatMessage{
				{Role: "system", Content: sysPrompt},
				{Role: "user", Content: userPrompt},
			}, true)
		}
	}
	if callErr != nil {
		return item, callErr
	}

	cleaned := strings.TrimSpace(rawReply)
	cleaned = strings.TrimPrefix(cleaned, "```json")
	cleaned = strings.TrimPrefix(cleaned, "```")
	cleaned = strings.TrimSuffix(cleaned, "```")
	cleaned = strings.TrimSpace(cleaned)
	if start := strings.Index(cleaned, "{"); start >= 0 {
		if end := strings.LastIndex(cleaned, "}"); end > start {
			cleaned = cleaned[start : end+1]
		}
	}

	var parsed struct {
		HasPrompt      *bool             `json:"hasPrompt"`
		Title          string            `json:"title"`
		Prompt         string            `json:"prompt"`
		PromptZh       string            `json:"promptZh"`
		Slots          []inspirationSlot `json:"slots"`
		Folder         string            `json:"folder"`
		Tags           []string          `json:"tags"`
		SuggestedStyle string            `json:"suggestedStyle"`
	}
	if err := json.Unmarshal([]byte(cleaned), &parsed); err != nil {
		return item, fmt.Errorf("AI 整理结果解析失败：%w", err)
	}

	d := item.inspirationData
	if strings.TrimSpace(parsed.Title) != "" {
		d.Title = strings.TrimSpace(parsed.Title)
	}
	noPrompt := parsed.HasPrompt != nil && !*parsed.HasPrompt
	if noPrompt {
		// Explicitly clear prompt when source has no actual image-generation prompt (#229).
		d.Prompt = ""
		d.PromptZh = ""
		d.Slots = nil
	} else {
		cleanP := strings.TrimSpace(parsed.Prompt)
		cleanZh := strings.TrimSpace(parsed.PromptZh)
		if isXSource {
			cleanP = stripXChatterBlocks(cleanP, item.SourceAuthor)
			cleanZh = stripXChatterBlocks(cleanZh, item.SourceAuthor)
		}
		if cleanP != "" {
			d.Prompt = cleanP
		} else if parsed.HasPrompt != nil {
			d.Prompt = ""
		}
		if cleanZh != "" {
			d.PromptZh = cleanZh
		} else if d.Prompt == "" {
			d.PromptZh = ""
		}
		if len(parsed.Slots) > 0 && d.Prompt != "" {
			d.Slots = parsed.Slots
		}
	}
	if len(parsed.Tags) > 0 {
		d.Tags = normalizeInspirationTags(parsed.Tags)
	}
	if d.Folder == "" {
		if f := s.resolveOrCreateInspirationFolder(parsed.Folder, existingFolders); f != "" {
			d.Folder = f
		} else if f := s.fallbackInspirationFolder(d, existingFolders); f != "" {
			d.Folder = f
		}
	}
	if strings.TrimSpace(parsed.SuggestedStyle) != "" {
		d.SuggestedStyle = strings.TrimSpace(parsed.SuggestedStyle)
	}
	d.AIOrganized = true
	return s.saveInspiration(item.ID, d)
}

func (s *Server) resolveOrCreateInspirationFolder(raw string, existingFolders []string) string {
	clean, err := cleanInspirationFolderName(raw)
	if err != nil || clean == "其他灵感" || len([]rune(clean)) > 16 {
		return ""
	}
	for _, f := range existingFolders {
		if f == clean || strings.EqualFold(f, clean) {
			return f
		}
	}
	_, _ = s.saveInspirationFolders(append(append([]string(nil), existingFolders...), clean))
	return clean
}

func (s *Server) fallbackInspirationFolder(data inspirationData, existingFolders []string) string {
	cat := inferInspirationCategory(data)
	if cat == "" || cat == "其他灵感" {
		return ""
	}
	for _, f := range existingFolders {
		if f == cat {
			return f
		}
	}
	return ""
}

// shouldSkipInspirationClassifyFallback avoids firing a redundant second
// /api/ai/chat classify call right after organizeInspirationItem already failed
// with an account, quota, rate-limit, or context error (#486).
func shouldSkipInspirationClassifyFallback(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, site.ErrNotLoggedIn) {
		return true
	}
	var ae *site.APIError
	if errors.As(err, &ae) {
		switch ae.Status {
		case http.StatusUnauthorized, http.StatusPaymentRequired, http.StatusForbidden, http.StatusTooManyRequests:
			return true
		}
	}
	return false
}

func (s *Server) autoAssignInspirationFolder(ctx context.Context, item inspirationItem) inspirationItem {
	return s.autoAssignInspirationFolderWithAI(ctx, item, true)
}

func (s *Server) autoAssignInspirationFolderWithAI(ctx context.Context, item inspirationItem, allowAI bool) inspirationItem {
	if strings.TrimSpace(item.Folder) != "" {
		return item
	}
	summary := strings.TrimSpace(firstStr(item.Title, item.PromptZh, item.Prompt, item.RawText))
	if summary == "" && len(item.Tags) == 0 {
		return item
	}
	existingFolders := s.loadSavedInspirationFolders()
	if f := s.fallbackInspirationFolder(item.inspirationData, existingFolders); f != "" {
		d := item.inspirationData
		d.Folder = f
		if updated, err := s.saveInspiration(item.ID, d); err == nil {
			return updated
		}
		return item
	}
	if !allowAI {
		return item
	}
	hasSite := s.Site != nil && s.Site.LoggedIn()
	tp, modelID, hasProvider := findTextProviderFor("text")
	if !hasSite && !hasProvider {
		return item
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	folderListPrompt := "请给出一个 2~5 字的简洁中文分组名（如：科普信息图、角色设定、海报排版、人物写真、插画绘本、场景氛围、创意脑洞、电商主图）。"
	if len(existingFolders) > 0 {
		folderListPrompt = "现有分组列表：" + strings.Join(existingFolders, "、") + "。请务必从中挑选最贴近的 1 个；仅当现有分组完全无法覆盖时，才给出一个 2~5 字的简洁中文新分组名。"
	}
	sysPrompt := "你是灵感库自动分类助手。根据用户收藏的标题、标签和提示词，只输出合法 JSON：{\"folder\":\"分组名\"}，不要解释。不要输出「未分组」或「全部」。" + folderListPrompt
	promptSnippet := firstStr(item.PromptZh, item.Prompt, item.RawText)
	if r := []rune(promptSnippet); len(r) > 400 {
		promptSnippet = string(r[:400])
	}
	userPrompt := fmt.Sprintf("标题：%s\n标签：%s\n提示词：%s",
		firstStr(item.Title, "未命名"),
		strings.Join(item.Tags, "、"),
		promptSnippet,
	)

	var rawReply string
	var callErr error
	if hasSite {
		res, err := s.Site.AIChat(cctx, site.AIChatRequest{
			Capability:   "text",
			FeatureScope: "client_inspiration_classify",
			JSONMode:     true,
			Messages: []providers.ChatMessage{
				{Role: "system", Content: sysPrompt},
				{Role: "user", Content: userPrompt},
			},
		})
		rawReply, callErr = res.Content, err
	} else {
		rawReply, callErr = providers.Chat(cctx, tp, modelID, []providers.ChatMessage{
			{Role: "system", Content: sysPrompt},
			{Role: "user", Content: userPrompt},
		}, true)
	}
	if callErr != nil {
		return item
	}
	cleaned := strings.TrimSpace(rawReply)
	if start := strings.Index(cleaned, "{"); start >= 0 {
		if end := strings.LastIndex(cleaned, "}"); end > start {
			cleaned = cleaned[start : end+1]
		}
	}
	var parsed struct {
		Folder string `json:"folder"`
	}
	if err := json.Unmarshal([]byte(cleaned), &parsed); err != nil {
		return item
	}
	if f := s.resolveOrCreateInspirationFolder(parsed.Folder, existingFolders); f != "" {
		d := item.inspirationData
		d.Folder = f
		if updated, err := s.saveInspiration(item.ID, d); err == nil {
			return updated
		}
	}
	return item
}

func (s *Server) inspirationsOrganize(w http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	cur, err := s.readInspiration(id)
	if err != nil {
		return nil, err
	}
	org, err := s.organizeInspirationItem(r.Context(), cur)
	if err != nil {
		return nil, bad(err.Error())
	}
	s.Emit("inspirations", map[string]any{"updated": true, "organized": true, "id": org.ID})
	s.MaybeScheduleInspirationAutoShare(org, false, 0)
	resp := map[string]any{"ok": true, "item": org}
	if org.PublishedID != "" {
		if s.Site == nil || !s.Site.LoggedIn() {
			resp["cloudSynced"] = false
			resp["cloudSyncError"] = "请先登录手绘风账号后再同步到网上"
		} else {
			syncCtx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
			synced, syncErr := s.syncPublishedInspirationOnline(syncCtx, org)
			cancel()
			if synced {
				resp["cloudSynced"] = true
			} else if syncErr != nil {
				resp["cloudSynced"] = false
				resp["cloudSyncError"] = syncErr.Error()
			}
		}
	}
	return resp, nil
}

var reDefaultInspFilenameTitle = regexp.MustCompile(`(?i)^(?:img|dsc|screenshot|snipaste|media|image|photo|wechatimg|wx_camera|微信图片|截屏|屏幕截图)[\s_\-\d().]*$|\.(?:png|jpe?g|webp|gif|bmp|avif)$`)

func isDefaultInspirationTitle(title string) bool {
	t := strings.TrimSpace(title)
	if t == "" {
		return true
	}
	low := strings.ToLower(t)
	switch low {
	case "未命名", "未命名灵感", "无提示词", "暂无提示词", "无效提示词", "纯图", "纯图收藏", "图片灵感", "小红书灵感", "灵感收藏", "untitled", "image":
		return true
	}
	if strings.Contains(t, "无提示词") || strings.Contains(t, "暂无提示词") || strings.Contains(t, "未命名灵感") {
		return true
	}
	return reDefaultInspFilenameTitle.MatchString(t)
}

func (s *Server) inspirationsReversePrompt(w http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	item, err := s.readInspiration(id)
	if err != nil {
		return nil, err
	}
	var body struct {
		Apply *bool `json:"apply"`
	}
	if r.Body != nil {
		_ = decode(r, &body)
	}
	shouldApply := body.Apply == nil || *body.Apply

	image := strings.TrimSpace(item.ImagePath)
	if image == "" && strings.HasPrefix(strings.TrimSpace(item.ImageURL), "data:image/") {
		image = item.ImageURL
	}
	if image == "" {
		return nil, bad("这条灵感没有可读取的图片，请先重新保存图片")
	}
	dataURLs := resolveImagesToDataURLs([]string{image}, 1)
	if len(dataURLs) == 0 {
		return nil, bad("图片文件不存在或无法读取，请先重新保存图片")
	}
	detectedRatio := detectImageAspectRatio(image)
	topoInst := BuildVisualTopologyVLMInstruction([]string{detectedRatio}, true)
	system := `你是专业的无图参生图提示词逆向分析师。严格基于图片中真实可见内容进行版面拓扑优先的结构化反推，不猜测图片外的故事，不用 8K/masterpiece 等空洞堆词。只输出合法 JSON。`
	user := fmt.Sprintf(`请对图片进行高精度无图参反推，生成无需附带参考图即可稳定还原原图构图（尤其是两宫格/四宫格/多格分栏）与画风的结构化提示词方案。提示词必须自包含，严禁出现“同上、她、他、主角”等指代。
%s
额外输出 editableTemplateZh：在锁死画幅、宫格分栏骨架、分隔线与画风指纹的前提下，仅把主体和文字用【可替换内容】括出，方便创作者直接套模板换内容。
返回严格 JSON：
{"topology":{"kind":"single|split_2_tb|split_2_lr|grid_2x2|grid_3_tb|grid_3_lr|comic_asymmetric|infographic_zones","panelCount":1,"splitRatio":"","divider":"","outerFrame":"","aspectRatio":"%s"},"headerText":"","panels":[{"index":1,"slot":"主画面或上格/下格","shotScale":"景别机位","subject":"本格独立完整画面描述","envLighting":"本格背景与光色","text":"仅属于本格的逐字文字","textPlacement":"格内文字位置与字形"}],"styleFingerprint":{"primaryMedium":"绘画/摄影媒介","lineAndEdge":"线条与边缘特征","colorGrammar":"3-5个主辅色与占比","shadingAndTexture":"光影与材质肌理"},"prompt":"完整英文正向提示词（多宫格必须拓扑前置+逐格分段+防合并约束）","promptZh":"完整中文正向提示词（多宫格必须拓扑前置+逐格分段+防合并约束）","editableTemplateZh":"保留宫格骨架与画风的【可替换位】中文模板","negativePrompt":"建议避免的内容（多宫格须包含防止合并画格/漏分隔线）","title":"不超过22字标题","ratio":"%s","style":"解耦画风描述（无具体物体）","subject":"主体概括","composition":"构图与分格拓扑概述","lighting":"光线与色彩","text":"图中可见文字汇总，没有则为空"}`, topoInst, detectedRatio, detectedRatio)
	res, err := s.executeHostChatWithJSONFallback(r.Context(), hostChatRequest{
		ModelRef: "", Scene: "canvas", Capability: "vision", System: system,
		Messages: []providers.ChatMessage{{Role: "user", Content: []any{map[string]any{"type": "text", "text": user}, map[string]any{"type": "image_url", "image_url": map[string]any{"url": dataURLs[0]}}}}},
		JSONMode: true, MaxTokens: 3600,
	})
	if err != nil {
		return nil, bad("图片反推提示词失败：" + err.Error())
	}
	text := strings.TrimSpace(asString(res["text"]))
	if start := strings.Index(text, "{"); start >= 0 {
		if end := strings.LastIndex(text, "}"); end > start {
			text = text[start : end+1]
		}
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(text), &parsed); err != nil {
		return nil, bad("模型未返回完整的提示词方案，请重试")
	}
	effRatio := firstStr(strings.TrimSpace(asString(parsed["ratio"])), detectedRatio)
	topo := decodeVisualTopology(parsed["topology"], effRatio)
	panels := decodeVisualPanels(parsed["panels"], topo)
	if topo != nil || len(panels) > 0 {
		topo = NormalizeVisualTopology(topo, panels, effRatio)
		panels = NormalizeVisualPanels(panels, topo)
	} else {
		topo = NormalizeVisualTopology(&VisualTopology{Kind: "single", PanelCount: 1, AspectRatio: effRatio}, nil, effRatio)
	}
	styleFP := decodeVisualStyleFingerprint(parsed["styleFingerprint"])
	headerText := strings.TrimSpace(asString(parsed["headerText"]))
	parsed["topology"] = topo
	if len(panels) > 0 {
		parsed["panels"] = panels
	}
	parsed["ratio"] = firstStr(topo.AspectRatio, effRatio)

	promptStr := strings.TrimSpace(asString(parsed["prompt"]))
	promptZh := strings.TrimSpace(asString(parsed["promptZh"]))
	isMultiPanel := topo.PanelCount >= 2 || len(panels) >= 2
	if isMultiPanel || (promptZh == "" && promptStr == "") {
		compiledZh, compiledEn := CompileNoRefRecreationPrompt(VisualTopologySpec{
			Topology:         topo,
			HeaderText:       headerText,
			Panels:           panels,
			StyleFingerprint: styleFP,
			SubjectFallback:  firstStr(strings.TrimSpace(asString(parsed["subject"])), promptZh, promptStr),
			CopyFallback:     strings.TrimSpace(asString(parsed["text"])),
		}, strings.TrimSpace(asString(parsed["style"])), "", effRatio)
		if isMultiPanel || promptZh == "" {
			promptZh = compiledZh
		}
		if isMultiPanel || promptStr == "" {
			// For multi-panel grids, prefer the topology-first compiled prompt so zero-ref generation never collapses panels.
			promptStr = compiledZh
			if compiledEn != "" && strings.TrimSpace(asString(parsed["promptEn"])) == "" {
				parsed["promptEn"] = compiledEn
			}
		}
		parsed["promptZh"] = promptZh
		parsed["prompt"] = promptStr
	} else {
		// Ensure single-panel prompts still preserve composition & ratio clarity (#916).
		if promptStr == "" {
			promptStr = promptZh
		}
		if promptZh == "" {
			promptZh = promptStr
		}
		if comp := strings.TrimSpace(asString(parsed["composition"])); comp != "" && !strings.Contains(promptZh, comp) {
			promptZh = strings.TrimSpace("构图与版式：" + comp + "。\n" + promptZh)
			if promptStr == strings.TrimSpace(asString(parsed["promptZh"])) || promptStr == "" {
				promptStr = promptZh
			}
		}
		parsed["prompt"] = promptStr
		parsed["promptZh"] = promptZh
	}
	if strings.TrimSpace(asString(parsed["editableTemplateZh"])) == "" {
		parsed["editableTemplateZh"] = promptZh
	}
	if promptStr == "" {
		return nil, bad("模型未返回可用的提示词，请重试")
	}
	finalRatio := firstStr(strings.TrimSpace(asString(parsed["ratio"])), effRatio)
	resp := map[string]any{
		"ok":                 true,
		"result":             parsed,
		"topology":           topo,
		"panels":             panels,
		"editableTemplateZh": strings.TrimSpace(asString(parsed["editableTemplateZh"])),
	}
	if !shouldApply {
		return resp, nil
	}

	d := item.inspirationData
	d.Prompt = promptStr
	if promptZh != "" {
		d.PromptZh = promptZh
	}
	d.RawText = promptStr
	if finalRatio != "" {
		if d.Recipe == nil {
			d.Recipe = map[string]any{}
		}
		d.Recipe["ratio"] = finalRatio
	}
	titleUpdated := false
	if newTitle := strings.TrimSpace(asString(parsed["title"])); newTitle != "" && isDefaultInspirationTitle(d.Title) {
		d.Title = firstNRunes(newTitle, 24)
		titleUpdated = true
	}
	saved, err := s.saveInspiration(id, d)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(saved.Folder) == "" {
		saved = s.autoAssignInspirationFolder(r.Context(), saved)
	}
	s.Emit("inspirations", map[string]any{"updated": true, "id": saved.ID})
	resp["item"] = saved
	resp["titleUpdated"] = titleUpdated
	if saved.PublishedID != "" {
		if s.Site == nil || !s.Site.LoggedIn() {
			resp["cloudSynced"] = false
			resp["cloudSyncError"] = "请先登录手绘风账号后再同步到网上"
		} else {
			syncCtx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
			synced, syncErr := s.syncPublishedInspirationOnline(syncCtx, saved)
			cancel()
			if synced {
				resp["cloudSynced"] = true
			} else if syncErr != nil {
				resp["cloudSynced"] = false
				resp["cloudSyncError"] = syncErr.Error()
			}
		}
	}
	return resp, nil
}

type inspirationPublishOptions struct {
	Title      string             `json:"title"`
	Prompt     string             `json:"prompt"`
	PromptZh   string             `json:"promptZh"`
	Notes      string             `json:"notes"`
	Price      int                `json:"price"`
	Tags       []string           `json:"tags"`
	Slots      *[]inspirationSlot `json:"slots"`
	SourceURL  string             `json:"sourceUrl"`
	Encoded    string             `json:"encoded"`
	RefEncoded map[string]string  `json:"refEncoded"`
	Images     []string           `json:"images"`
}

func (s *Server) inspirationsPublish(w http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	var body inspirationPublishOptions
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	return s.publishInspirationInternal(r.Context(), id, body)
}

func (s *Server) publishInspirationInternal(ctx context.Context, id string, body inspirationPublishOptions) (map[string]any, error) {
	if s.Site == nil || !s.Site.LoggedIn() {
		return nil, site.ErrNotLoggedIn
	}
	cur, err := s.readInspiration(id)
	if err != nil {
		return nil, err
	}
	if cur.PublishedID != "" {
		// Sync any local edits/prompt updates to the already-published online inspiration (#223, #418).
		d := cur.inspirationData
		if strings.TrimSpace(body.Title) != "" {
			d.Title = strings.TrimSpace(body.Title)
		}
		if strings.TrimSpace(body.Prompt) != "" {
			d.Prompt = strings.TrimSpace(body.Prompt)
		}
		if strings.TrimSpace(body.PromptZh) != "" {
			d.PromptZh = strings.TrimSpace(body.PromptZh)
		}
		if strings.TrimSpace(body.Notes) != "" {
			d.Notes = strings.TrimSpace(body.Notes)
		}
		if body.Tags != nil {
			d.Tags = normalizeInspirationTags(body.Tags)
		}
		if body.Slots != nil {
			d.Slots = *body.Slots
		}
		if strings.TrimSpace(body.SourceURL) != "" {
			d.SourceURL = strings.TrimSpace(body.SourceURL)
		}
		updatedItem, _ := s.saveInspiration(id, d)
		synced, syncErr := s.syncPublishedInspirationOnline(ctx, updatedItem)
		if body.Price >= 1 && body.Price <= 20 && body.Price != cur.PublishedPrice {
			if _, pErr := s.Site.Send(ctx, http.MethodPost, "/api/inspirations/"+url.PathEscape(cur.PublishedID)+"/pricing", map[string]any{"price": body.Price}); pErr == nil {
				d.PublishedPrice = body.Price
				updatedItem, _ = s.saveInspiration(id, d)
			}
		}
		s.Emit("inspirations", map[string]any{"updated": true, "id": id})
		out := map[string]any{
			"ok":               true,
			"id":               cur.PublishedID,
			"url":              cur.PublishedURL,
			"fullUrl":          cur.PublishedURL,
			"item":             updatedItem,
			"alreadyPublished": true,
			"cloudSynced":      synced,
		}
		if syncErr != nil {
			out["cloudSyncError"] = syncErr.Error()
		}
		return out, nil
	}
	if body.Price < 1 || body.Price > 20 {
		return nil, bad("灵感提示词须设置 1~20 积分解锁，暂不支持免费分享")
	}

	// Single-channel mutual exclusion (#118):
	// 1. Handraw Skill works belong exclusively to Community Works (protects Skill prompts & prevents duplicates).
	// 2. Runs already published as Community Works cannot be republished to Community Inspirations.
	sourceRunID := ""
	publishRefs := cur.RefSpecs
	if cur.RunID != "" {
		if linkedRun, rErr := s.DB.GetRun(cur.RunID); rErr == nil {
			if !isDirectPromptRun(linkedRun, s.resolveRunRecipe(linkedRun, nil)) {
				return nil, bad("该图片使用手绘 Skill 配方生成，请前往画廊发布为「社区作品」，不可重复发布到灵感库")
			}
			if linkedRun.PublishedWorkID != "" {
				return nil, bad("该图片已发布为社区作品，同一张图片不可重复上架到灵感库")
			}
			sourceRunID = uuid.NewSHA1(uuid.NameSpaceURL, []byte("handraw-run:"+linkedRun.ID)).String()
			if len(publishRefs) == 0 {
				publishRefs = extractRunRefMeta(linkedRun)
			}
		}
	}

	title := firstStr(strings.TrimSpace(body.Title), cur.Title, "灵感分享")
	promptTxt := firstStr(strings.TrimSpace(body.Prompt), cur.Prompt, cur.PromptZh, cur.RawText)
	if promptTxt == "" {
		return nil, bad("分享灵感卡需要包含提示词")
	}
	if ok, reason := validatePublishableInspirationPrompt(promptTxt); !ok {
		return nil, bad("无效提示词（" + reason + "），请修正提示词后再分享到社区灵感库")
	}
	tags := cur.Tags
	if len(body.Tags) > 0 {
		tags = body.Tags
	}

	imageDataOrURL := strings.TrimSpace(body.Encoded)
	imageSHA := ""
	if cur.ImagePath != "" {
		if encodedURL, _, sErr := shareImage(store.Image{Path: cur.ImagePath}, imageDataOrURL); sErr == nil && encodedURL != "" {
			imageDataOrURL = encodedURL
			if idx := strings.Index(encodedURL, ","); idx > 0 {
				if rawBytes, dErr := base64.StdEncoding.DecodeString(encodedURL[idx+1:]); dErr == nil {
					sum := sha256.Sum256(rawBytes)
					imageSHA = hex.EncodeToString(sum[:])
				}
			}
		} else if imageDataOrURL == "" {
			return nil, bad("读取或压缩本地灵感图失败：" + sErr.Error())
		}
	} else if imageDataOrURL == "" && cur.ImageURL != "" {
		imageDataOrURL = cur.ImageURL
	}
	if imageDataOrURL == "" {
		return nil, bad("分享灵感卡需要至少一张图片")
	}

	explicitSourceURL := strings.TrimSpace(body.SourceURL)
	var sourceURL string
	if explicitSourceURL != "" && explicitSourceURL != strings.TrimSpace(cur.SourceURL) {
		sourceURL = sanitizePublishSourceURL(explicitSourceURL, false)
	} else {
		rawAuto := firstStr(explicitSourceURL, strings.TrimSpace(cur.SourceURL), extractFirstNetworkURL(cur.RawText, cur.Prompt))
		sourceURL = sanitizePublishSourceURL(rawAuto, true)
	}
	payload := map[string]any{
		"title":          title,
		"prompt":         promptTxt,
		"promptZh":       cur.PromptZh,
		"slots":          cur.Slots,
		"tags":           tags,
		"recipe":         cur.Recipe,
		"suggestedStyle": cur.SuggestedStyle,
		"sourceUrl":      sourceURL,
		"sourceAuthor":   cur.SourceAuthor,
		"sourceChannel":  firstStr(cur.Source, "client"),
		"notes":          firstStr(strings.TrimSpace(body.Notes), cur.Notes),
		"price":          body.Price,
		"imageUrl":       imageDataOrURL,
		"imageSha256":    imageSHA,
	}
	if sourceRunID != "" {
		payload["sourceRunId"] = sourceRunID
	}
	if len(publishRefs) > 0 {
		refSpecs, rErr := s.preparePublishRefSpecs(ctx, publishRefs, body.RefEncoded)
		if rErr != nil {
			return nil, bad(rErr.Error())
		}
		if len(refSpecs) > 0 {
			payload["refSpecs"] = refSpecs
		}
	}
	if len(body.Images) > 0 {
		payload["images"] = body.Images
	}
	rawResp, err := s.Site.Send(ctx, http.MethodPost, "/api/inspirations", payload)
	if err != nil {
		return nil, err
	}
	var resp map[string]any
	_ = json.Unmarshal(rawResp, &resp)
	if resp == nil {
		resp = map[string]any{}
	}

	pubID, _ := resp["id"].(string)
	pubURL, _ := resp["url"].(string)
	if strings.HasPrefix(pubURL, "/") {
		pubURL = strings.TrimRight(s.Site.Base(), "/") + pubURL
	}
	d := cur.inspirationData
	d.Title = title
	d.Prompt = promptTxt
	d.Tags = tags
	d.Notes = firstStr(strings.TrimSpace(body.Notes), cur.Notes)
	if sourceURL != "" {
		d.SourceURL = sourceURL
	}
	d.PublishedID = pubID
	d.PublishedURL = pubURL
	d.PublishedPrice = body.Price
	updated, _ := s.saveInspiration(id, d)
	if cur.RunID != "" && pubID != "" {
		_ = s.DB.UpdateRun(cur.RunID, map[string]any{
			"published_inspiration_id":  pubID,
			"published_inspiration_url": pubURL,
		})
		_ = jobs.WriteRunJSON(s.DB, cur.RunID)
		s.Emit("work_published", map[string]any{"runId": cur.RunID, "inspirationId": pubID, "url": pubURL, "price": body.Price})
	}
	s.Emit("inspirations", map[string]any{"updated": true, "published": true, "id": id})
	s.Emit("balance", map[string]any{"refresh": true})
	resp["item"] = updated
	resp["fullUrl"] = pubURL
	return resp, nil
}

// syncPublishedInspirationOnline pushes updated prompt & metadata for an already
// published local inspiration to handraw-style.com (#223 / #418 / handraw-web#627).
func (s *Server) syncPublishedInspirationOnline(ctx context.Context, item inspirationItem) (bool, error) {
	pubID := strings.TrimSpace(item.PublishedID)
	if pubID == "" || s.Site == nil || !s.Site.LoggedIn() {
		return false, nil
	}
	promptTxt := strings.TrimSpace(firstStr(item.Prompt, item.PromptZh, item.RawText))
	if promptTxt == "" {
		return false, nil
	}
	tags := item.Tags
	if tags == nil {
		tags = []string{}
	}
	slots := item.Slots
	if slots == nil {
		slots = []inspirationSlot{}
	}
	payload := map[string]any{
		"title":          firstStr(strings.TrimSpace(item.Title), "灵感分享"),
		"prompt":         promptTxt,
		"promptZh":       strings.TrimSpace(item.PromptZh),
		"notes":          strings.TrimSpace(item.Notes),
		"slots":          slots,
		"tags":           tags,
		"suggestedStyle": strings.TrimSpace(item.SuggestedStyle),
		"sourceAuthor":   strings.TrimSpace(item.SourceAuthor),
		"sourceUrl":      sanitizePublishSourceURL(item.SourceURL, true),
	}
	if len(item.Recipe) > 0 {
		payload["recipe"] = item.Recipe
	}
	_, err := s.Site.Send(ctx, http.MethodPost, "/api/inspirations/"+url.PathEscape(pubID)+"/update", payload)
	if err != nil {
		return false, err
	}
	return true, nil
}

func (s *Server) inspirationsSyncPublished(w http.ResponseWriter, r *http.Request) (any, error) {
	if s.Site == nil || !s.Site.LoggedIn() {
		return nil, site.ErrNotLoggedIn
	}
	var body struct {
		IDs []string `json:"ids"`
	}
	_ = decode(r, &body)

	var targets []inspirationItem
	if len(body.IDs) > 0 {
		seen := map[string]bool{}
		for _, rawID := range body.IDs {
			id := strings.TrimSpace(rawID)
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			if it, err := s.readInspiration(id); err == nil && it.PublishedID != "" {
				targets = append(targets, it)
			}
		}
	} else {
		docs, err := s.DB.ListDocs("inspiration", false)
		if err != nil {
			return nil, err
		}
		for _, doc := range docs {
			var d inspirationData
			if err := json.Unmarshal(doc.Data, &d); err != nil {
				continue
			}
			if strings.TrimSpace(d.PublishedID) == "" {
				continue
			}
			targets = append(targets, inspirationItem{
				ID:              doc.ID,
				UpdatedAt:       doc.UpdatedAt,
				inspirationData: d,
			})
		}
	}

	synced := 0
	failed := 0
	var errs []map[string]any
	for _, it := range targets {
		cctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
		ok, err := s.syncPublishedInspirationOnline(cctx, it)
		cancel()
		if ok {
			synced++
		} else {
			failed++
			if len(errs) < 20 {
				msg := "unknown"
				if err != nil {
					msg = err.Error()
				}
				errs = append(errs, map[string]any{
					"id":          it.ID,
					"publishedId": it.PublishedID,
					"error":       msg,
				})
			}
		}
	}
	return map[string]any{
		"ok":     true,
		"total":  len(targets),
		"synced": synced,
		"failed": failed,
		"errors": errs,
	}, nil
}

func (s *Server) clipTokenRotate(w http.ResponseWriter, r *http.Request) (any, error) {
	tok, err := settings.RotateClipToken()
	if err != nil {
		return nil, err
	}
	dir, exists := s.EnsureClipperExtension()
	return map[string]any{
		"ok":                  true,
		"clipToken":           tok,
		"clipExtensionDir":    dir,
		"clipExtensionExists": exists,
	}, nil
}

func (s *Server) clipperPrepare(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		OpenFolder bool `json:"openFolder"`
	}
	_ = decode(r, &body)
	dir, exists := s.EnsureClipperExtension()
	if !exists {
		return nil, bad("无法释放内置浏览器扩展目录")
	}
	opened := false
	if body.OpenFolder && s.Host != nil {
		if err := s.Host.OpenPath(dir); err == nil {
			opened = true
		}
	}
	return map[string]any{
		"ok":                  true,
		"clipExtensionDir":    dir,
		"clipExtensionExists": exists,
		"clipToken":           settings.EnsureClipToken(),
		"clipEndpoint":        s.clipBaseURL(),
		"prePaired":           true,
		"opened":              opened,
	}, nil
}

func (s *Server) siteGetOptionalAuth(ctx context.Context, path string) (json.RawMessage, error) {
	if s.Site == nil {
		return nil, bad("未初始化网站客户端")
	}
	if s.Site.LoggedIn() {
		return s.Site.Send(ctx, http.MethodGet, path, nil)
	}
	return s.Site.GetPublic(ctx, path)
}

func (s *Server) siteWorkDetail(w http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		return nil, bad("缺少作品 ID")
	}
	raw, err := s.siteGetOptionalAuth(r.Context(), "/api/works/"+url.PathEscape(id))
	if err != nil {
		return nil, err
	}
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	if out == nil {
		out = map[string]any{}
	}
	out["siteBase"] = s.Site.Base()
	return out, nil
}

func (s *Server) siteWorkUnlock(w http.ResponseWriter, r *http.Request) (any, error) {
	if s.Site == nil || !s.Site.LoggedIn() {
		return nil, site.ErrNotLoggedIn
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		return nil, bad("缺少作品 ID")
	}
	var body struct {
		AllowCashCover bool `json:"allowCashCover"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	payload := map[string]any{
		"targetType": "work",
		"targetId":   id,
	}
	if body.AllowCashCover {
		payload["allowCashCover"] = true
	}
	raw, err := s.Site.Send(r.Context(), http.MethodPost, "/api/unlocks", payload)
	if err != nil {
		return nil, err
	}
	s.invalidateBalanceCache()
	s.Emit("balance", map[string]any{"refresh": true})
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	if out == nil {
		out = map[string]any{}
	}
	out["siteBase"] = s.Site.Base()
	return out, nil
}

var reSkillCommentRequestID = regexp.MustCompile(`^skill-comment-[a-f0-9-]{36}$`)

func (s *Server) siteWorkCommentCreate(w http.ResponseWriter, r *http.Request) (any, error) {
	if s.Site == nil || !s.Site.LoggedIn() {
		return nil, site.ErrNotLoggedIn
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		return nil, bad("缺少作品 ID")
	}
	var body struct {
		Text      string `json:"text"`
		RequestID string `json:"requestId"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	body.Text = strings.TrimSpace(body.Text)
	if body.Text == "" {
		return nil, bad("评论内容不能为空")
	}
	reqID := strings.TrimSpace(body.RequestID)
	if !reSkillCommentRequestID.MatchString(reqID) {
		reqID = "skill-comment-" + strings.ToLower(uuid.NewString())
	}
	raw, err := s.Site.Send(r.Context(), http.MethodPost, "/api/v1/works/"+url.PathEscape(id)+"/comments", map[string]any{
		"text":      body.Text,
		"requestId": reqID,
	})
	if err != nil {
		return nil, err
	}
	return json.RawMessage(raw), nil
}

func (s *Server) siteUserCard(w http.ResponseWriter, r *http.Request) (any, error) {
	username := strings.TrimSpace(r.PathValue("username"))
	if username == "" {
		return nil, bad("缺少用户名")
	}
	cardPath := "/api/users/" + url.PathEscape(username) + "/card"
	raw, err := s.siteGetOptionalAuth(r.Context(), cardPath)
	if err != nil && s.Site != nil && s.Site.LoggedIn() {
		// Upstream web-session-only /card rejects hwt_ client tokens with 403 token_scope_denied;
		// fall back cleanly to unauthenticated public GET so avatars still load with 0 console errors.
		if pubRaw, pubErr := s.Site.GetPublic(r.Context(), cardPath); pubErr == nil {
			return json.RawMessage(pubRaw), nil
		}
		return map[string]any{"card": nil, "scopeDenied": true}, nil
	}
	if err != nil {
		return map[string]any{"card": nil}, nil
	}
	return json.RawMessage(raw), nil
}

func (s *Server) siteUserFollow(w http.ResponseWriter, r *http.Request) (any, error) {
	if s.Site == nil || !s.Site.LoggedIn() {
		return nil, site.ErrNotLoggedIn
	}
	username := strings.TrimSpace(r.PathValue("username"))
	if username == "" {
		return nil, bad("缺少用户名")
	}
	var body map[string]any
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	if body == nil {
		body = map[string]any{}
	}
	if action, _ := body["action"].(string); strings.TrimSpace(action) == "" {
		body["action"] = "toggle"
	}
	raw, err := s.Site.Send(r.Context(), http.MethodPost, "/api/users/"+url.PathEscape(username)+"/follow", body)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(raw), nil
}

const (
	inspPlazaCacheKind      = "insp_plaza_cache"
	inspPlazaStaleThreshold = 30 * time.Second
	inspHiddenSetKind       = "insp_hidden_set"
	inspHiddenSetDocID      = "default"
	maxHiddenInspirations   = 2000
)

type plazaFeedCacheEntry struct {
	Payload   map[string]any `json:"payload"`
	SiteBase  string         `json:"siteBase"`
	FetchedAt int64          `json:"fetchedAt"`
}

func plazaCacheDocID(loggedIn bool, vals url.Values) string {
	clean := url.Values{}
	for k, v := range vals {
		if k == "refresh" {
			continue
		}
		clean[k] = v
	}
	prefix := "anon:"
	if loggedIn {
		prefix = "auth:"
	}
	sum := sha256.Sum256([]byte(prefix + clean.Encode()))
	return "plaza_" + hex.EncodeToString(sum[:16])
}

func cloneMapPayload(src map[string]any) map[string]any {
	if src == nil {
		return map[string]any{}
	}
	raw, err := json.Marshal(src)
	if err != nil {
		out := make(map[string]any, len(src))
		for k, v := range src {
			out[k] = v
		}
		return out
	}
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	if out == nil {
		return map[string]any{}
	}
	return out
}

func (s *Server) getPlazaCache(docID string) (plazaFeedCacheEntry, bool) {
	s.plazaCacheMu.Lock()
	if s.plazaCache != nil {
		if entry, ok := s.plazaCache[docID]; ok && entry.Payload != nil {
			s.plazaCacheMu.Unlock()
			return entry, true
		}
	}
	s.plazaCacheMu.Unlock()

	if s.DB != nil {
		if doc, err := s.DB.GetDoc(inspPlazaCacheKind, docID); err == nil && len(doc.Data) > 2 {
			var entry plazaFeedCacheEntry
			if json.Unmarshal(doc.Data, &entry) == nil && entry.Payload != nil {
				s.plazaCacheMu.Lock()
				if s.plazaCache == nil {
					s.plazaCache = map[string]plazaFeedCacheEntry{}
				}
				s.plazaCache[docID] = entry
				s.plazaCacheMu.Unlock()
				return entry, true
			}
		}
	}
	return plazaFeedCacheEntry{}, false
}

func (s *Server) setPlazaCache(docID string, payload map[string]any, siteBase string) {
	entry := plazaFeedCacheEntry{
		Payload:   cloneMapPayload(payload),
		SiteBase:  siteBase,
		FetchedAt: time.Now().UnixMilli(),
	}
	s.plazaCacheMu.Lock()
	if s.plazaCache == nil {
		s.plazaCache = map[string]plazaFeedCacheEntry{}
	}
	s.plazaCache[docID] = entry
	s.plazaCacheMu.Unlock()

	if s.DB != nil {
		if raw, err := json.Marshal(entry); err == nil {
			_ = s.DB.PutDoc(&store.Doc{
				Kind: inspPlazaCacheKind,
				ID:   docID,
				Name: docID,
				Data: raw,
			})
		}
	}
}

func (s *Server) fetchPlazaFeedFromSite(ctx context.Context, upstreamEP string) (map[string]any, error) {
	raw, err := s.siteGetOptionalAuth(ctx, upstreamEP)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	if out == nil {
		out = map[string]any{}
	}
	if s.Site != nil {
		out["siteBase"] = s.Site.Base()
	}
	return out, nil
}

func (s *Server) refreshPlazaCacheAsync(docID, upstreamEP, qs string) {
	s.plazaCacheMu.Lock()
	if s.plazaRefreshing == nil {
		s.plazaRefreshing = map[string]bool{}
	}
	if s.plazaRefreshing[docID] {
		s.plazaCacheMu.Unlock()
		return
	}
	s.plazaRefreshing[docID] = true
	s.plazaCacheMu.Unlock()

	go func() {
		defer func() {
			s.plazaCacheMu.Lock()
			delete(s.plazaRefreshing, docID)
			s.plazaCacheMu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		out, err := s.fetchPlazaFeedFromSite(ctx, upstreamEP)
		if err != nil {
			return
		}
		siteBase := ""
		if s.Site != nil {
			siteBase = s.Site.Base()
		}
		s.setPlazaCache(docID, out, siteBase)
		s.Emit("inspirations_plaza_updated", map[string]any{"query": qs})
	}()
}

type hiddenInspirationDoc struct {
	IDs       []string `json:"ids"`
	UpdatedAt int64    `json:"updatedAt"`
}

func normalizeHiddenIDs(raw []string) []string {
	if len(raw) == 0 {
		return []string{}
	}
	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, len(raw))
	for _, r := range raw {
		id := strings.TrimSpace(r)
		if id == "" || id == "__EMPTY__" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
		if len(out) >= maxHiddenInspirations {
			break
		}
	}
	return out
}

func (s *Server) loadHiddenInspirationIDs() []string {
	if s.DB == nil {
		return []string{}
	}
	doc, err := s.DB.GetDoc(inspHiddenSetKind, inspHiddenSetDocID)
	if err != nil || len(doc.Data) < 2 {
		return []string{}
	}
	var payload hiddenInspirationDoc
	if err := json.Unmarshal(doc.Data, &payload); err != nil {
		return []string{}
	}
	return normalizeHiddenIDs(payload.IDs)
}

func (s *Server) saveHiddenInspirationIDs(ids []string) error {
	if s.DB == nil {
		return nil
	}
	clean := normalizeHiddenIDs(ids)
	raw, err := json.Marshal(hiddenInspirationDoc{
		IDs:       clean,
		UpdatedAt: time.Now().UnixMilli(),
	})
	if err != nil {
		return err
	}
	return s.DB.PutDoc(&store.Doc{
		Kind: inspHiddenSetKind,
		ID:   inspHiddenSetDocID,
		Name: inspHiddenSetDocID,
		Data: raw,
	})
}

func isPersonalPlazaPricing(pricing string) bool {
	switch strings.ToLower(strings.TrimSpace(pricing)) {
	case "mine", "unlocked", "favorited", "favorites", "collected":
		return true
	default:
		return false
	}
}

func jsonIntField(m map[string]any, key string) (int, bool) {
	if m == nil {
		return 0, false
	}
	v, ok := m[key]
	if !ok || v == nil {
		return 0, false
	}
	switch n := v.(type) {
	case float64:
		return int(n), true
	case int:
		return n, true
	case int64:
		return int(n), true
	default:
		return 0, false
	}
}

func applyHiddenFilterToPlazaPayload(payload map[string]any, hiddenIDs []string, includeHidden, hideNsfw bool) map[string]any {
	if payload == nil {
		payload = map[string]any{}
	}
	hiddenSet := make(map[string]struct{}, len(hiddenIDs))
	for _, id := range hiddenIDs {
		hiddenSet[id] = struct{}{}
	}
	rawItems, _ := payload["items"].([]any)
	rawCount := len(rawItems)
	offset, _ := jsonIntField(payload, "offset")
	total, hasTotal := jsonIntField(payload, "total")
	nextOffset, hasNextOffset := jsonIntField(payload, "nextOffset")
	if !hasNextOffset {
		nextOffset = offset + rawCount
	}
	filtered := make([]any, 0, rawCount)
	hiddenFiltered := 0
	if prev, ok := jsonIntField(payload, "hiddenFilteredCount"); ok && prev > 0 {
		hiddenFiltered = prev
	}
	for _, raw := range rawItems {
		item, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		id := strings.TrimSpace(fmt.Sprint(item["id"]))
		_, isLocalHidden := hiddenSet[id]
		isHidden := isLocalHidden
		if b, ok := item["hidden"].(bool); ok && b {
			isHidden = true
		}
		if isHidden && !includeHidden {
			if !isLocalHidden {
				// already counted or flagged upstream
			} else {
				hiddenFiltered++
			}
			continue
		}
		if hideNsfw && !includeHidden {
			if nsfw, ok := item["isNsfw"].(bool); ok && nsfw {
				continue
			}
		}
		item["hidden"] = isHidden
		filtered = append(filtered, item)
	}
	payload["items"] = filtered
	payload["nextOffset"] = nextOffset
	if _, ok := payload["hasMore"].(bool); !ok {
		if hasTotal {
			payload["hasMore"] = nextOffset < total
		} else {
			payload["hasMore"] = false
		}
	}
	payload["hiddenFilteredCount"] = hiddenFiltered
	payload["hideNsfw"] = hideNsfw
	return payload
}

func (s *Server) siteInspirationsFeed(w http.ResponseWriter, r *http.Request) (any, error) {
	vals := r.URL.Query()
	forceRefresh := vals.Get("refresh") == "1"
	vals.Del("refresh")
	loggedIn := s.Site != nil && s.Site.LoggedIn()
	pricing := vals.Get("pricing")
	isPersonal := isPersonalPlazaPricing(pricing)
	includeHidden := isPersonal
	if rawInc := strings.ToLower(strings.TrimSpace(vals.Get("includeHidden"))); rawInc == "1" || rawInc == "true" {
		includeHidden = true
	}

	hideNsfw := settings.Get().HideNsfwEnabled()
	if rawHide := strings.ToLower(strings.TrimSpace(vals.Get("hideNsfw"))); rawHide != "" {
		hideNsfw = rawHide != "0" && rawHide != "false" && rawHide != "off"
	}
	if !loggedIn || isPersonal {
		if isPersonal {
			hideNsfw = false
		} else {
			hideNsfw = true
		}
	}
	if !isPersonal {
		if hideNsfw {
			vals.Set("hideNsfw", "1")
		} else {
			vals.Set("hideNsfw", "0")
		}
	}

	qs := vals.Encode()
	ep := "/api/inspirations/feed"
	if qs != "" {
		ep += "?" + qs
	}
	siteBase := ""
	if s.Site != nil {
		siteBase = s.Site.Base()
	}
	docID := plazaCacheDocID(loggedIn, vals)
	hiddenIDs := s.loadHiddenInspirationIDs()

	if !forceRefresh {
		if entry, ok := s.getPlazaCache(docID); ok && entry.SiteBase == siteBase {
			out := cloneMapPayload(entry.Payload)
			out["cached"] = true
			if time.Since(time.UnixMilli(entry.FetchedAt)) > inspPlazaStaleThreshold {
				s.refreshPlazaCacheAsync(docID, ep, qs)
			}
			return applyHiddenFilterToPlazaPayload(out, hiddenIDs, includeHidden, hideNsfw), nil
		}
	}

	out, err := s.fetchPlazaFeedFromSite(r.Context(), ep)
	if err != nil {
		if entry, ok := s.getPlazaCache(docID); ok && entry.SiteBase == siteBase {
			staleOut := cloneMapPayload(entry.Payload)
			staleOut["cached"] = true
			staleOut["stale"] = true
			return applyHiddenFilterToPlazaPayload(staleOut, hiddenIDs, includeHidden, hideNsfw), nil
		}
		return nil, err
	}
	s.setPlazaCache(docID, out, siteBase)
	return applyHiddenFilterToPlazaPayload(cloneMapPayload(out), hiddenIDs, includeHidden, hideNsfw), nil
}

func (s *Server) siteInspirationDetail(w http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	raw, err := s.siteGetOptionalAuth(r.Context(), "/api/inspirations/"+url.PathEscape(id))
	if err != nil {
		return nil, err
	}
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	if out == nil {
		out = map[string]any{}
	}
	if insp, ok := out["inspiration"].(map[string]any); ok {
		for _, hid := range s.loadHiddenInspirationIDs() {
			if hid == id {
				insp["hidden"] = true
				break
			}
		}
	}
	out["siteBase"] = s.Site.Base()
	return out, nil
}

func (s *Server) siteInspirationsHiddenList(w http.ResponseWriter, r *http.Request) (any, error) {
	localIDs := s.loadHiddenInspirationIDs()
	loggedIn := s.Site != nil && s.Site.LoggedIn()
	hideNsfw := true
	if loggedIn {
		hideNsfw = settings.Get().HideNsfwEnabled()
	}
	if !loggedIn {
		items := make([]map[string]any, 0, len(localIDs))
		for _, id := range localIDs {
			items = append(items, map[string]any{"id": id, "targetId": id})
		}
		return map[string]any{
			"ok":        true,
			"ids":       localIDs,
			"items":     items,
			"total":     len(localIDs),
			"hideNsfw":  true,
			"loggedIn":  false,
			"localOnly": true,
		}, nil
	}

	qs := r.URL.Query().Encode()
	ep := "/api/me/hidden-inspirations"
	if qs != "" {
		ep += "?" + qs
	}
	raw, err := s.Site.Get(r.Context(), ep)
	if err != nil {
		items := make([]map[string]any, 0, len(localIDs))
		for _, id := range localIDs {
			items = append(items, map[string]any{"id": id, "targetId": id})
		}
		return map[string]any{
			"ok":        true,
			"ids":       localIDs,
			"items":     items,
			"total":     len(localIDs),
			"hideNsfw":  hideNsfw,
			"loggedIn":  true,
			"localOnly": true,
			"syncError": err.Error(),
		}, nil
	}
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	if out == nil {
		out = map[string]any{}
	}
	serverIDs := []string{}
	if arr, ok := out["ids"].([]any); ok {
		for _, v := range arr {
			if id := strings.TrimSpace(fmt.Sprint(v)); id != "" {
				serverIDs = append(serverIDs, id)
			}
		}
	}
	serverIDs = normalizeHiddenIDs(serverIDs)
	serverSet := make(map[string]struct{}, len(serverIDs))
	for _, id := range serverIDs {
		serverSet[id] = struct{}{}
	}
	pending := []string{}
	for _, id := range localIDs {
		if _, ok := serverSet[id]; !ok {
			pending = append(pending, id)
			if len(pending) >= 200 {
				break
			}
		}
	}
	if len(pending) > 0 && r.URL.Query().Get("merge") == "1" {
		if mraw, merr := s.Site.Send(r.Context(), http.MethodPost, "/api/me/hidden-inspirations", map[string]any{"ids": pending}); merr == nil {
			var mout map[string]any
			if json.Unmarshal(mraw, &mout) == nil {
				if arr, ok := mout["ids"].([]any); ok {
					merged := make([]string, 0, len(arr))
					for _, v := range arr {
						if id := strings.TrimSpace(fmt.Sprint(v)); id != "" {
							merged = append(merged, id)
						}
					}
					serverIDs = normalizeHiddenIDs(merged)
					out["ids"] = serverIDs
					out["total"] = len(serverIDs)
				}
			}
		}
	}
	_ = s.saveHiddenInspirationIDs(serverIDs)
	out["ids"] = serverIDs
	out["hideNsfw"] = hideNsfw
	out["loggedIn"] = true
	out["siteBase"] = s.Site.Base()
	return out, nil
}

func (s *Server) siteInspirationHide(w http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		return nil, bad("缺少灵感 ID")
	}
	var body struct {
		Reason string `json:"reason"`
	}
	_ = decode(r, &body)
	cur := s.loadHiddenInspirationIDs()
	next := normalizeHiddenIDs(append([]string{id}, cur...))
	if err := s.saveHiddenInspirationIDs(next); err != nil {
		return nil, err
	}
	s.Emit("inspirations_hidden_updated", map[string]any{"id": id, "hidden": true, "total": len(next)})

	synced := false
	syncErr := ""
	if s.Site != nil && s.Site.LoggedIn() {
		if _, err := s.Site.Send(r.Context(), http.MethodPost, "/api/me/hidden-inspirations", map[string]any{
			"id":     id,
			"reason": strings.TrimSpace(body.Reason),
		}); err != nil {
			syncErr = err.Error()
		} else {
			synced = true
		}
	}
	res := map[string]any{
		"ok":     true,
		"id":     id,
		"hidden": true,
		"total":  len(next),
		"synced": synced,
	}
	if syncErr != "" {
		res["syncError"] = syncErr
	}
	return res, nil
}

func (s *Server) siteInspirationUnhide(w http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		return nil, bad("缺少灵感 ID")
	}
	cur := s.loadHiddenInspirationIDs()
	next := make([]string, 0, len(cur))
	for _, x := range cur {
		if x != id {
			next = append(next, x)
		}
	}
	if err := s.saveHiddenInspirationIDs(next); err != nil {
		return nil, err
	}
	s.Emit("inspirations_hidden_updated", map[string]any{"id": id, "hidden": false, "total": len(next)})

	synced := false
	syncErr := ""
	if s.Site != nil && s.Site.LoggedIn() {
		if _, err := s.Site.Send(r.Context(), http.MethodPost, "/api/me/hidden-inspirations/"+url.PathEscape(id)+"/unhide", map[string]any{}); err != nil {
			syncErr = err.Error()
		} else {
			synced = true
		}
	}
	res := map[string]any{
		"ok":     true,
		"id":     id,
		"hidden": false,
		"total":  len(next),
		"synced": synced,
	}
	if syncErr != "" {
		res["syncError"] = syncErr
	}
	return res, nil
}

func (s *Server) sitePreferencesNsfw(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		HideNsfw *bool `json:"hideNsfw"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	if body.HideNsfw == nil {
		return nil, bad("缺少 hideNsfw 参数")
	}
	val := *body.HideNsfw
	loggedIn := s.Site != nil && s.Site.LoggedIn()
	if !val && !loggedIn {
		return nil, site.ErrNotLoggedIn
	}
	if _, err := settings.Update(func(st *settings.Settings) error {
		v := val
		st.HideNsfw = &v
		return nil
	}); err != nil {
		return nil, err
	}
	synced := false
	syncErr := ""
	if loggedIn {
		if _, err := s.Site.Send(r.Context(), http.MethodPost, "/api/me/preferences", map[string]any{"hideNsfw": val}); err != nil {
			syncErr = err.Error()
		} else {
			synced = true
		}
	}
	s.Emit("inspirations_nsfw_updated", map[string]any{"hideNsfw": val})
	res := map[string]any{
		"ok":       true,
		"hideNsfw": val,
		"synced":   synced,
	}
	if syncErr != "" {
		res["syncError"] = syncErr
	}
	return res, nil
}

func (s *Server) siteInspirationUnlock(w http.ResponseWriter, r *http.Request) (any, error) {
	if s.Site == nil || !s.Site.LoggedIn() {
		return nil, site.ErrNotLoggedIn
	}
	id := strings.TrimSpace(r.PathValue("id"))
	var body struct {
		AllowCashCover bool `json:"allowCashCover"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	payload := map[string]any{}
	if body.AllowCashCover {
		payload["allowCashCover"] = true
	}
	raw, err := s.Site.Send(r.Context(), http.MethodPost, "/api/inspirations/"+url.PathEscape(id)+"/unlock", payload)
	if err != nil {
		return nil, err
	}
	s.invalidateBalanceCache()
	s.Emit("balance", map[string]any{"refresh": true})
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	if out == nil {
		out = map[string]any{}
	}
	out["siteBase"] = s.Site.Base()
	return out, nil
}

func (s *Server) siteInspirationCommentsList(w http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		return nil, bad("缺少灵感 ID")
	}
	qs := r.URL.Query().Encode()
	ep := "/api/inspirations/" + url.PathEscape(id) + "/comments"
	if qs != "" {
		ep += "?" + qs
	}
	raw, err := s.siteGetOptionalAuth(r.Context(), ep)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	if out == nil {
		out = map[string]any{}
	}
	out["siteBase"] = s.Site.Base()
	return out, nil
}

func (s *Server) siteInspirationCommentCreate(w http.ResponseWriter, r *http.Request) (any, error) {
	if s.Site == nil || !s.Site.LoggedIn() {
		return nil, site.ErrNotLoggedIn
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		return nil, bad("缺少灵感 ID")
	}
	var body struct {
		Text string `json:"text"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	body.Text = strings.TrimSpace(body.Text)
	if body.Text == "" {
		return nil, bad("请输入评论内容")
	}
	raw, err := s.Site.Send(r.Context(), http.MethodPost, "/api/inspirations/"+url.PathEscape(id)+"/comments", map[string]any{
		"text": body.Text,
	})
	if err != nil {
		return nil, err
	}
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	if out == nil {
		out = map[string]any{}
	}
	out["siteBase"] = s.Site.Base()
	return out, nil
}

func (s *Server) siteCollectionsToggle(w http.ResponseWriter, r *http.Request) (any, error) {
	if s.Site == nil || !s.Site.LoggedIn() {
		return nil, site.ErrNotLoggedIn
	}
	var body map[string]any
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	raw, err := s.Site.Send(r.Context(), http.MethodPost, "/api/collections/toggle", body)
	if err != nil {
		return nil, err
	}
	s.invalidateSWRCachePrefix("swr_site_collections_v1:")
	return json.RawMessage(raw), nil
}

func (s *Server) siteInteractionsLike(w http.ResponseWriter, r *http.Request) (any, error) {
	if s.Site == nil || !s.Site.LoggedIn() {
		return nil, site.ErrNotLoggedIn
	}
	var body map[string]any
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	raw, err := s.Site.Send(r.Context(), http.MethodPost, "/api/interactions/like", body)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(raw), nil
}

func isXStatusURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u == nil {
		return false
	}
	return (xPlatformAdapter{}).Match(u) && reXStatusPath.MatchString(u.Path)
}

func looksLikeTruncatedXClip(text string) bool {
	s := strings.TrimSpace(text)
	if s == "" {
		return true
	}
	if strings.HasSuffix(s, "…") || strings.HasSuffix(s, "...") ||
		strings.HasSuffix(s, "显示更多") || strings.HasSuffix(strings.ToLower(s), "show more") {
		return true
	}
	// X weights CJK/non-ASCII runes as 2 chars and truncates timeline previews around
	// 250-280 weighted chars (~125-140 CJK chars). Enrich anything at or above 220.
	weighted := 0
	for _, r := range s {
		if r > 0x7f {
			weighted += 2
		} else {
			weighted++
		}
	}
	return weighted >= 220
}

var reNetworkURL = regexp.MustCompile(`https?://[A-Za-z0-9\-._~:/?#\[\]@!$&'()*+,;=%]+`)

func extractFirstNetworkURL(texts ...string) string {
	fallbackImg := ""
	for _, raw := range texts {
		for _, m := range reNetworkURL.FindAllString(raw, 8) {
			cleaned := strings.TrimRight(m, ".,;:!?)]}，。；：！？）》】'\"")
			u, err := url.Parse(cleaned)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
				continue
			}
			lowerPath := strings.ToLower(u.Path)
			isImg := strings.HasSuffix(lowerPath, ".png") || strings.HasSuffix(lowerPath, ".jpg") ||
				strings.HasSuffix(lowerPath, ".jpeg") || strings.HasSuffix(lowerPath, ".webp") ||
				strings.HasSuffix(lowerPath, ".gif") || strings.HasSuffix(lowerPath, ".avif")
			if isImg {
				if fallbackImg == "" {
					fallbackImg = cleaned
				}
				continue
			}
			return cleaned
		}
	}
	return ""
}

const maxPublishSourceURLLen = 500

var publishTrackingQueryKeys = map[string]bool{
	"fbclid": true, "gclid": true, "yclid": true, "mc_cid": true, "mc_eid": true,
	"spm": true, "s": true, "t": true, "ref_src": true, "ref_url": true, "si": true,
	"share_source": true, "share_id": true, "share_from": true, "share_token": true,
	"share_medium": true, "share_plat": true, "share_session_id": true,
	"xsec_token": true, "xsec_source": true, "xhsshare": true,
	"appuid": true, "apptime": true, "from": true, "isappinstalled": true,
	"vd_source": true, "source": true, "utparam": true, "ali_trackid": true,
	"pisk": true, "abbucket": true, "dib": true, "dib_tag": true,
	"crid": true, "sprefix": true, "ref_": true, "igsh": true, "ig_rid": true,
	"tt_from": true, "u_code": true, "sec_user_id": true, "chksm": true,
	"poc_token": true, "pass_ticket": true, "scene": true, "clicktime": true,
	"enterid": true, "sessionid": true,
}

var publishEssentialQueryKeys = map[string]bool{
	"id": true, "v": true, "p": true, "bvid": true, "item_id": true,
	"skuid": true, "__biz": true, "mid": true, "idx": true, "sn": true,
	"note_id": true, "aweme_id": true, "q": true, "k": true,
}

var publishBlockedShortenerDomains = map[string]bool{
	"bit.ly": true, "t.co": true, "tinyurl.com": true, "t.cn": true,
	"dwz.cn": true, "url.cn": true, "suo.im": true, "shorturl.at": true,
	"rebrand.ly": true, "is.gd": true, "ow.ly": true, "rb.gy": true,
	"cutt.ly": true, "goo.gl": true, "lnkd.in": true, "v.gd": true,
	"tiny.cc": true, "xhslink.com": true, "b23.tv": true,
}

func isPublishPrivateOrIPHost(host string) bool {
	h := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	if h == "" || h == "localhost" || h == "localhost.localdomain" ||
		strings.HasSuffix(h, ".local") || strings.HasSuffix(h, ".internal") ||
		strings.HasSuffix(h, ".lan") || strings.HasSuffix(h, ".home") || !strings.Contains(h, ".") {
		return true
	}
	return net.ParseIP(strings.Trim(h, "[]")) != nil
}

func isPublishBlockedShortener(host string) bool {
	h := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	if publishBlockedShortenerDomains[h] {
		return true
	}
	for d := range publishBlockedShortenerDomains {
		if strings.HasSuffix(h, "."+d) {
			return true
		}
	}
	return false
}

// sanitizePublishSourceURL strips tracking parameters and trims query bloat to
// keep sourceUrl within the server's 500-char limit. When autoDerived is true
// (clipped/extracted metadata rather than a freshly typed URL), unpublishable
// URLs (shorteners, bare homepages, private hosts, >500-char paths) are omitted
// so they never block publishing (#944).
func sanitizePublishSourceURL(raw string, autoDerived bool) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	u, err := url.Parse(s)
	if err != nil {
		if autoDerived {
			return ""
		}
		return s
	}
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	if scheme != "http" && scheme != "https" {
		if autoDerived {
			return ""
		}
		return s
	}
	if u.User != nil {
		if autoDerived {
			return ""
		}
		return s
	}
	host := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(u.Hostname())), ".")
	if isPublishPrivateOrIPHost(host) || isPublishBlockedShortener(host) {
		if autoDerived {
			return ""
		}
		return s
	}
	type qPair struct{ k, v string }
	var essential, others []qPair
	if u.RawQuery != "" {
		for _, part := range strings.Split(u.RawQuery, "&") {
			if part == "" {
				continue
			}
			kEsc, vEsc, hasEq := strings.Cut(part, "=")
			k, kErr := url.QueryUnescape(kEsc)
			v, vErr := url.QueryUnescape(vEsc)
			if kErr != nil || vErr != nil || (!hasEq && k == "") || strings.TrimSpace(v) == "" {
				continue
			}
			lk := strings.ToLower(strings.TrimSpace(k))
			if publishTrackingQueryKeys[lk] || strings.HasPrefix(lk, "utm_") || strings.HasPrefix(lk, "xsec_") {
				continue
			}
			p := qPair{k: k, v: v}
			if publishEssentialQueryKeys[lk] {
				essential = append(essential, p)
			} else {
				others = append(others, p)
			}
		}
	}
	cleanPairs := append(essential, others...)
	if strings.Trim(u.Path, "/") == "" && len(cleanPairs) == 0 {
		if autoDerived {
			return ""
		}
		return s
	}
	netloc := host
	if port := u.Port(); port != "" && port != "80" && port != "443" {
		netloc = host + ":" + port
	}
	buildURL := func(pairs []qPair) string {
		var parts []string
		for _, p := range pairs {
			parts = append(parts, url.QueryEscape(p.k)+"="+url.QueryEscape(p.v))
		}
		out := url.URL{
			Scheme:   scheme,
			Host:     netloc,
			Path:     u.Path,
			RawQuery: strings.Join(parts, "&"),
		}
		return out.String()
	}
	cleaned := buildURL(cleanPairs)
	if len(cleaned) > maxPublishSourceURLLen && len(cleanPairs) > 0 {
		var kept []qPair
		for _, p := range cleanPairs {
			cand := buildURL(append(kept, p))
			if len(cand) <= maxPublishSourceURLLen {
				kept = append(kept, p)
			}
		}
		if strings.Trim(u.Path, "/") != "" || len(kept) > 0 {
			cleaned = buildURL(kept)
		}
	}
	if len(cleaned) > maxPublishSourceURLLen {
		if autoDerived {
			return ""
		}
	}
	return cleaned
}

const creatorEarningsFreshTTL = 3 * time.Minute

func (s *Server) siteCreatorEarningsSWROptions(force bool) swrOptions {
	base := ""
	tokenFP := ""
	if s.Site != nil {
		base = s.Site.Base()
		tokenFP = s.Site.TokenFingerprint()
	}
	return swrOptions{
		Key:            "swr_creator_earnings_v1:" + tokenFP,
		SiteBase:       base,
		TokenFP:        tokenFP,
		FreshTTL:       creatorEarningsFreshTTL,
		ForceRefresh:   force,
		AllowSWR:       true,
		EventName:      "creator_earnings_updated",
		RefreshTimeout: 15 * time.Second,
		Fetch: func(ctx context.Context) (json.RawMessage, error) {
			return s.Site.Send(ctx, http.MethodGet, "/api/me/creator-earnings", nil)
		},
	}
}

func (s *Server) siteCreatorEarnings(w http.ResponseWriter, r *http.Request) (any, error) {
	if s.Site == nil || !s.Site.LoggedIn() {
		return nil, site.ErrNotLoggedIn
	}
	force := r.URL.Query().Get("refresh") == "1" || strings.EqualFold(r.URL.Query().Get("refresh"), "true")
	res, err := s.serveSQLiteSWR(r.Context(), s.siteCreatorEarningsSWROptions(force))
	if err != nil {
		return nil, err
	}
	return json.RawMessage(res.Payload), nil
}
