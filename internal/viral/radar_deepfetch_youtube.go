package viral

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/yang0/handraw-client/internal/appdir"
)

var (
	ytAPIKeyRe      = regexp.MustCompile(`"INNERTUBE_API_KEY"\s*:\s*"([^"]+)"`)
	ytClientVerRe   = regexp.MustCompile(`"INNERTUBE_CLIENT_VERSION"\s*:\s*"([^"]+)"`)
	ytMetaDescRe    = regexp.MustCompile(`(?is)<meta[^>]+name=["']description["'][^>]+content=["']([^"']+)["']`)
	ytCommentContRe = regexp.MustCompile(`"continuationCommand"\s*:\s*\{\s*"token"\s*:\s*"([^"]{20,})"`)
	ytShortNumRe    = regexp.MustCompile(`(?i)^\s*([\d,.]+)\s*([KMB万亿])?\s*$`)
)

func parseYouTubeShortCount(raw string) int64 {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0
	}
	m := ytShortNumRe.FindStringSubmatch(s)
	if len(m) < 2 {
		digits := strings.Map(func(r rune) rune {
			if r >= '0' && r <= '9' {
				return r
			}
			return -1
		}, s)
		n, _ := strconv.ParseInt(digits, 10, 64)
		return n
	}
	numStr := strings.ReplaceAll(m[1], ",", "")
	val, err := strconv.ParseFloat(numStr, 64)
	if err != nil {
		return 0
	}
	unit := strings.ToUpper(strings.TrimSpace(m[2]))
	switch unit {
	case "K":
		val *= 1e3
	case "M":
		val *= 1e6
	case "B":
		val *= 1e9
	case "万":
		val *= 1e4
	case "亿":
		val *= 1e8
	}
	return int64(val)
}

func extractYouTubeJSONVar(page string, markers ...string) string {
	for _, marker := range markers {
		idx := strings.Index(page, marker)
		if idx < 0 {
			continue
		}
		blob := extractBalancedJSONObject(page[idx+len(marker):])
		if blob != "" {
			return blob
		}
	}
	return ""
}

// extractYouTubeCommentsContinuation finds the comments section continuation token
// inside ytInitialData JSON.
func extractYouTubeCommentsContinuation(initialDataJSON string) string {
	if initialDataJSON == "" {
		return ""
	}
	// Prefer the token near "comments-section" or "engagement-panel-comments-section".
	for _, anchor := range []string{`"comments-section"`, `"comment-item-section"`, `"engagement-panel-comments-section"`} {
		if idx := strings.Index(initialDataJSON, anchor); idx >= 0 {
			end := idx + 3500
			if end > len(initialDataJSON) {
				end = len(initialDataJSON)
			}
			if m := ytCommentContRe.FindStringSubmatch(initialDataJSON[idx:end]); len(m) == 2 {
				return m[1]
			}
		}
	}
	// Fallback: search backwards slightly from comments-section if token precedes identifier.
	if idx := strings.Index(initialDataJSON, `"comments-section"`); idx > 0 {
		start := idx - 2500
		if start < 0 {
			start = 0
		}
		all := ytCommentContRe.FindAllStringSubmatch(initialDataJSON[start:idx], -1)
		if len(all) > 0 {
			return all[len(all)-1][1]
		}
	}
	return ""
}

// extractYouTubeLikeCountFromInitialData extracts like count from ytInitialData JSON.
func extractYouTubeLikeCountFromInitialData(initialDataJSON string) int64 {
	if initialDataJSON == "" {
		return 0
	}
	// New 2024-2026 segmentedLikeDislikeButtonViewModel format: "likeCount":12345
	reLikeInt := regexp.MustCompile(`"likeCount"\s*:\s*(\d+)`)
	if m := reLikeInt.FindStringSubmatch(initialDataJSON); len(m) == 2 {
		if n, err := strconv.ParseInt(m[1], 10, 64); err == nil && n > 0 {
			return n
		}
	}
	// Accessibility label fallback: "like this video along with 1,234 other people"
	reLikeLabel := regexp.MustCompile(`(?i)like this video along with ([\d,]+) other`)
	if m := reLikeLabel.FindStringSubmatch(initialDataJSON); len(m) == 2 {
		if n := parseYouTubeShortCount(m[1]); n > 0 {
			return n
		}
	}
	return 0
}

// parseYouTubeCommentsFromNextJSON extracts top comments from both modern
// commentEntityPayload mutations and legacy commentRenderer nodes (#557).
func parseYouTubeCommentsFromNextJSON(raw []byte, limit int) []RadarComment {
	if limit <= 0 {
		limit = 20
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil
	}
	out := make([]RadarComment, 0, limit)
	seen := map[string]bool{}
	add := func(c RadarComment) {
		c.Content = strings.TrimSpace(c.Content)
		c.Author = strings.TrimSpace(c.Author)
		c.Time = strings.TrimSpace(c.Time)
		if c.Content == "" || len(out) >= limit {
			return
		}
		key := c.Author + "|" + c.Content
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, c)
	}

	// 1. Modern YouTube (2024-2026): frameworkUpdates.entityBatchUpdate.mutations[].payload.commentEntityPayload
	if fu, ok := doc["frameworkUpdates"].(map[string]any); ok {
		if ebu, ok := fu["entityBatchUpdate"].(map[string]any); ok {
			if muts, ok := ebu["mutations"].([]any); ok {
				for _, m := range muts {
					mm, ok := m.(map[string]any)
					if !ok {
						continue
					}
					payload, _ := mm["payload"].(map[string]any)
					cep, _ := payload["commentEntityPayload"].(map[string]any)
					if cep == nil {
						continue
					}
					props, _ := cep["properties"].(map[string]any)
					authorObj, _ := cep["author"].(map[string]any)
					toolbar, _ := cep["toolbar"].(map[string]any)
					contentObj, _ := props["content"].(map[string]any)
					content, _ := contentObj["content"].(string)
					author, _ := authorObj["displayName"].(string)
					pubTime, _ := props["publishedTime"].(string)
					likeStr, _ := toolbar["likeCountLiked"].(string)
					if likeStr == "" {
						likeStr, _ = toolbar["likeCountNotliked"].(string)
					}
					if likeStr == "" {
						likeStr, _ = toolbar["likeCountA11y"].(string)
					}
					add(RadarComment{
						Author:  author,
						Content: content,
						Likes:   parseYouTubeShortCount(likeStr),
						Time:    pubTime,
					})
				}
			}
		}
	}

	// 2. Legacy fallback: walk JSON tree for commentRenderer objects
	if len(out) == 0 {
		var walk func(v any)
		walk = func(v any) {
			if len(out) >= limit {
				return
			}
			switch cur := v.(type) {
			case map[string]any:
				if cr, ok := cur["commentRenderer"].(map[string]any); ok {
					author := ytReadText(cr["authorText"])
					content := ytReadText(cr["contentText"])
					pubTime := ytReadText(cr["publishedTimeText"])
					likes := parseYouTubeShortCount(ytReadText(cr["voteCount"]))
					add(RadarComment{
						Author:  author,
						Content: content,
						Likes:   likes,
						Time:    pubTime,
					})
					return
				}
				for _, child := range cur {
					walk(child)
				}
			case []any:
				for _, child := range cur {
					walk(child)
				}
			}
		}
		walk(doc)
	}
	return out
}

func ytReadText(v any) string {
	m, ok := v.(map[string]any)
	if !ok {
		return ""
	}
	if s, ok := m["simpleText"].(string); ok && strings.TrimSpace(s) != "" {
		return strings.TrimSpace(s)
	}
	if runs, ok := m["runs"].([]any); ok {
		var sb strings.Builder
		for _, r := range runs {
			if rm, ok := r.(map[string]any); ok {
				if t, ok := rm["text"].(string); ok {
					sb.WriteString(t)
				}
			}
		}
		return strings.TrimSpace(sb.String())
	}
	return ""
}

func fetchYouTubeTopComments(ctx context.Context, hc *http.Client, apiKey, clientVer, contToken string, limit int) []RadarComment {
	if apiKey == "" || contToken == "" {
		return nil
	}
	if clientVer == "" {
		clientVer = "2.20250101.00.00"
	}
	bodyObj := map[string]any{
		"context": map[string]any{
			"client": map[string]any{
				"clientName":    "WEB",
				"clientVersion": clientVer,
				"hl":            "zh-CN",
			},
		},
		"continuation": contToken,
	}
	bodyBytes, err := json.Marshal(bodyObj)
	if err != nil {
		return nil
	}
	cCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	endpoint := "https://www.youtube.com/youtubei/v1/next?key=" + url.QueryEscape(apiKey)
	req, err := http.NewRequestWithContext(cCtx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", radarBrowserUA)
	req.Header.Set("Origin", "https://www.youtube.com")
	req.Header.Set("Referer", "https://www.youtube.com/")
	resp, err := hc.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil
	}
	return parseYouTubeCommentsFromNextJSON(raw, limit)
}

// fetchYouTubeCaptionTranscript fetches a concise plain-text transcript from
// captionTracks (preferring zh-Hans / zh / en) when available.
func fetchYouTubeCaptionTranscript(ctx context.Context, hc *http.Client, tracks []struct {
	BaseURL      string `json:"baseUrl"`
	LanguageCode string `json:"languageCode"`
}) string {
	if len(tracks) == 0 {
		return ""
	}
	chosen := ""
	for _, want := range []string{"zh-Hans", "zh-CN", "zh", "zh-Hant", "en"} {
		for _, tr := range tracks {
			if strings.EqualFold(tr.LanguageCode, want) || strings.HasPrefix(strings.ToLower(tr.LanguageCode), strings.ToLower(want)) {
				if u := strings.TrimSpace(tr.BaseURL); u != "" {
					chosen = u
					break
				}
			}
		}
		if chosen != "" {
			break
		}
	}
	if chosen == "" {
		chosen = strings.TrimSpace(tracks[0].BaseURL)
	}
	if chosen == "" {
		return ""
	}
	if !strings.Contains(chosen, "fmt=") {
		if strings.Contains(chosen, "?") {
			chosen += "&fmt=json3"
		} else {
			chosen += "?fmt=json3"
		}
	}
	cCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(cCtx, http.MethodGet, chosen, nil)
	if err != nil {
		return ""
	}
	req.Header.Set("User-Agent", radarBrowserUA)
	resp, err := hc.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return ""
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return ""
	}
	var j3 struct {
		Events []struct {
			Segs []struct {
				UTF8 string `json:"utf8"`
			} `json:"segs"`
		} `json:"events"`
	}
	if json.Unmarshal(raw, &j3) != nil || len(j3.Events) == 0 {
		return ""
	}
	var parts []string
	for _, ev := range j3.Events {
		var line strings.Builder
		for _, seg := range ev.Segs {
			line.WriteString(seg.UTF8)
		}
		clean := strings.Join(strings.Fields(line.String()), " ")
		if clean != "" && clean != "[Music]" && clean != "[音乐]" {
			parts = append(parts, clean)
		}
	}
	txt := strings.TrimSpace(strings.Join(parts, "\n"))
	if r := []rune(txt); len(r) > 6000 {
		txt = string(r[:6000]) + "\n…（字幕已截断）"
	}
	return txt
}

// downloadYouTubeLocalMP4 uses local yt-dlp (when installed) to cache a <=720p MP4
// into appdir.ViralMedia() so YouTube videos play natively without Error 153 and
// support frame extraction in "做同款图文" (#557).
// Returns (localPath, needsLoginHint).
func downloadYouTubeLocalMP4(ctx context.Context, watchURL, vid string, hc *http.Client) (string, bool) {
	ytdlp, err := exec.LookPath("yt-dlp")
	if err != nil || strings.TrimSpace(ytdlp) == "" || vid == "" {
		return "", false
	}
	mediaDir := appdir.ViralMedia()
	if err := os.MkdirAll(mediaDir, 0o755); err != nil {
		return "", false
	}
	dstPath := filepath.Join(mediaDir, "yt_"+vid+".mp4")
	if st, err := os.Stat(dstPath); err == nil && !st.IsDir() && st.Size() > 16*1024 {
		return dstPath, false
	}

	proxyArg := ""
	if hc != nil {
		if tr, ok := hc.Transport.(*http.Transport); ok && tr.Proxy != nil {
			if req, rErr := http.NewRequest(http.MethodGet, watchURL, nil); rErr == nil {
				if pu, pErr := tr.Proxy(req); pErr == nil && pu != nil && pu.String() != "" {
					proxyArg = pu.String()
				}
			}
		}
	}

	cleanupParts := func() {
		if matches, _ := filepath.Glob(filepath.Join(mediaDir, "yt_"+vid+".part.*")); len(matches) > 0 {
			for _, m := range matches {
				_ = os.Remove(m)
			}
		}
	}

	runOnce := func(cookieBrowser string) (string, string) {
		dlCtx, cancel := context.WithTimeout(ctx, 75*time.Second)
		defer cancel()
		tmpTpl := filepath.Join(mediaDir, "yt_"+vid+".part.%(ext)s")
		args := []string{
			"--no-playlist",
			"--no-warnings",
			"--no-progress",
			"--max-filesize", "150M",
			"-f", "best[ext=mp4][height<=720]/bestvideo[ext=mp4][height<=720]+bestaudio[ext=m4a]/best[height<=720]/best",
			"--merge-output-format", "mp4",
			"-o", tmpTpl,
		}
		if proxyArg != "" {
			args = append(args, "--proxy", proxyArg)
		}
		if cookieBrowser != "" {
			args = append(args, "--cookies-from-browser", cookieBrowser)
		}
		args = append(args, watchURL)

		cmd := exec.CommandContext(dlCtx, ytdlp, args...)
		hideCmdWindow(cmd)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			cleanupParts()
			return "", stderr.String()
		}
		cand := filepath.Join(mediaDir, "yt_"+vid+".part.mp4")
		if st, err := os.Stat(cand); err == nil && st.Size() > 16*1024 {
			_ = os.Remove(dstPath)
			if os.Rename(cand, dstPath) == nil {
				return dstPath, ""
			}
			return cand, ""
		}
		if matches, _ := filepath.Glob(filepath.Join(mediaDir, "yt_"+vid+".part.*")); len(matches) > 0 {
			for _, m := range matches {
				if st, err := os.Stat(m); err == nil && st.Size() > 16*1024 {
					finalPath := filepath.Join(mediaDir, "yt_"+vid+filepath.Ext(m))
					_ = os.Remove(finalPath)
					if os.Rename(m, finalPath) == nil {
						return finalPath, ""
					}
					return m, ""
				}
			}
		}
		return "", stderr.String()
	}

	// 1. Try anonymous keyless download first (zero browser dependency).
	localPath, errOut := runOnce("")
	if localPath != "" {
		return localPath, false
	}

	// 2. If YouTube gated the video behind bot-check or age/login verification,
	// silently reuse local Chrome/Edge cookies without opening any browser window (#557).
	lowErr := strings.ToLower(errOut)
	isAuthGate := strings.Contains(lowErr, "sign in") ||
		strings.Contains(lowErr, "not a bot") ||
		strings.Contains(lowErr, "confirm your age") ||
		strings.Contains(lowErr, "cookies")
	if isAuthGate {
		for _, browser := range []string{"chrome", "edge"} {
			if ctx.Err() != nil {
				break
			}
			if p, _ := runOnce(browser); p != "" {
				return p, false
			}
		}
		return "", true
	}
	return "", false
}

func fetchYouTubePostDeepDirect(ctx context.Context, hc *http.Client, post *RadarPost, out *DeepFetchWorkerReport, onProgress func(int, string, string)) error {
	if hc == nil {
		hc = &http.Client{Timeout: 25 * time.Second}
	}
	if onProgress != nil {
		onProgress(18, "fetching", "正在请求 YouTube 视频页面…")
	}
	vid := ""
	if m := dfYTWatchIDRe.FindStringSubmatch(post.SourceURL); len(m) == 2 {
		vid = m[1]
	}
	watchURL := post.SourceURL
	if vid != "" {
		watchURL = "https://www.youtube.com/watch?v=" + vid
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, watchURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", radarBrowserUA)
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9,en-US;q=0.8,en;q=0.7")
	req.Header.Set("Cookie", "CONSENT=YES+cb; SOCS=CAI")
	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("访问 YouTube 视频页失败：%w", err)
	}
	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, 6<<20))
	resp.Body.Close()
	if readErr != nil {
		return readErr
	}
	if resp.StatusCode >= 400 {
		return fmt.Errorf("YouTube 视频页返回 HTTP %d", resp.StatusCode)
	}
	if onProgress != nil {
		onProgress(42, "extracting", "页面已加载，正在提取完整简介、点赞与热门评论…")
	}
	page := string(raw)

	playerBlob := extractYouTubeJSONVar(page,
		`var ytInitialPlayerResponse = `,
		`ytInitialPlayerResponse = `,
		`window["ytInitialPlayerResponse"] = `,
	)
	initialDataBlob := extractYouTubeJSONVar(page,
		`var ytInitialData = `,
		`ytInitialData = `,
		`window["ytInitialData"] = `,
	)

	var (
		desc       string
		captionTrk []struct {
			BaseURL      string `json:"baseUrl"`
			LanguageCode string `json:"languageCode"`
		}
	)
	if playerBlob != "" {
		var pr struct {
			VideoDetails struct {
				Title            string   `json:"title"`
				Author           string   `json:"author"`
				ShortDescription string   `json:"shortDescription"`
				LengthSeconds    string   `json:"lengthSeconds"`
				ViewCount        string   `json:"viewCount"`
				Keywords         []string `json:"keywords"`
				Thumbnail        struct {
					Thumbnails []struct {
						URL string `json:"url"`
					} `json:"thumbnails"`
				} `json:"thumbnail"`
			} `json:"videoDetails"`
			Microformat struct {
				PlayerMicroformatRenderer struct {
					PublishDate string `json:"publishDate"`
					Description struct {
						SimpleText string `json:"simpleText"`
					} `json:"description"`
				} `json:"playerMicroformatRenderer"`
			} `json:"microformat"`
			Captions struct {
				PlayerCaptionsTracklistRenderer struct {
					CaptionTracks []struct {
						BaseURL      string `json:"baseUrl"`
						LanguageCode string `json:"languageCode"`
					} `json:"captionTracks"`
				} `json:"playerCaptionsTracklistRenderer"`
			} `json:"captions"`
		}
		if err := json.Unmarshal([]byte(playerBlob), &pr); err == nil {
			out.Title = strings.TrimSpace(pr.VideoDetails.Title)
			out.AuthorName = strings.TrimSpace(pr.VideoDetails.Author)
			desc = firstNonEmptyStr(
				strings.TrimSpace(pr.VideoDetails.ShortDescription),
				strings.TrimSpace(pr.Microformat.PlayerMicroformatRenderer.Description.SimpleText),
			)
			out.Tags = pr.VideoDetails.Keywords
			if thumbs := pr.VideoDetails.Thumbnail.Thumbnails; len(thumbs) > 0 {
				best := normalizeHTTPURL(thumbs[len(thumbs)-1].URL)
				out.CoverURL = best
				out.MediaURLs = []string{best}
			}
			views, _ := strconv.ParseInt(strings.TrimSpace(pr.VideoDetails.ViewCount), 10, 64)
			dur, _ := strconv.Atoi(strings.TrimSpace(pr.VideoDetails.LengthSeconds))
			likes := extractYouTubeLikeCountFromInitialData(initialDataBlob)
			out.Metrics = &Metrics{
				Views:        views,
				Likes:        likes,
				DurationSec:  dur,
				MetricSource: "api",
			}
			if pub := strings.TrimSpace(pr.Microformat.PlayerMicroformatRenderer.PublishDate); pub != "" {
				out.PublishedAt = pub
			}
			captionTrk = pr.Captions.PlayerCaptionsTracklistRenderer.CaptionTracks
		}
	}

	if desc == "" {
		if m := ytMetaDescRe.FindStringSubmatch(page); len(m) == 2 {
			desc = strings.TrimSpace(html.UnescapeString(m[1]))
		}
	}
	if desc != "" {
		out.Summary = trimRuneLen(desc, 360)
	}

	// Fetch caption transcript when available (especially helpful when description is brief).
	transcript := fetchYouTubeCaptionTranscript(ctx, hc, captionTrk)
	switch {
	case desc != "" && transcript != "":
		out.FullText = desc + "\n\n【视频字幕】\n" + transcript
	case desc != "":
		out.FullText = desc
	case transcript != "":
		out.FullText = "【视频字幕】\n" + transcript
	}

	// Fetch top comments via keyless youtubei/v1/next continuation.
	apiKey := ""
	if m := ytAPIKeyRe.FindStringSubmatch(page); len(m) == 2 {
		apiKey = m[1]
	}
	clientVer := ""
	if m := ytClientVerRe.FindStringSubmatch(page); len(m) == 2 {
		clientVer = m[1]
	}
	if contTok := extractYouTubeCommentsContinuation(initialDataBlob); contTok != "" && apiKey != "" {
		if comments := fetchYouTubeTopComments(ctx, hc, apiKey, clientVer, contTok, 20); len(comments) > 0 {
			out.TopComments = comments
		}
	}

	// Download local playable MP4 via yt-dlp when installed (eliminates iframe Error 153 & enables frame remix).
	videoNeedsLogin := false
	if vid != "" {
		if _, lpErr := exec.LookPath("yt-dlp"); lpErr == nil {
			if onProgress != nil {
				onProgress(68, "extracting", "正在静默缓存本地可播 MP4 视频（≤720p）…")
			}
			localMP4, needsLogin := downloadYouTubeLocalMP4(ctx, watchURL, vid, hc)
			videoNeedsLogin = needsLogin
			if localMP4 != "" {
				out.VideoURL = localMP4
				out.ContentType = "video"
			}
		}
	}

	if out.Title == "" && out.FullText == "" && out.VideoURL == "" && len(out.TopComments) == 0 {
		return fmt.Errorf("未能从 YouTube 页面提取视频详情（请检查网络代理是否可正常访问 YouTube）")
	}
	if videoNeedsLogin && out.VideoURL == "" {
		out.Message = "已抓回简介与热评（视频触发 YouTube 风控验证，可直接点击内嵌播放器观看或在已登录 Chrome 中用灵感捕手收录）"
	}
	if onProgress != nil {
		onProgress(92, "extracting", "YouTube 视频元数据、评论与媒体整理完成…")
	}
	return nil
}
