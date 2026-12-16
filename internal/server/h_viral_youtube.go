package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/yang0/handraw-client/internal/appdir"
	"github.com/yang0/handraw-client/internal/netutil"
	"github.com/yang0/handraw-client/internal/viral"
)

const (
	ytTVSamsungUA      = "Mozilla/5.0 (SMART-TV; Linux; Tizen 2.4.0) AppleWebKit/538.1 (KHTML, like Gecko) Version/2.4.0 TV Safari/538.1"
	ytCacheMaxBytes    = 140 * 1024 * 1024
	ytCacheChunkBytes  = 1 * 1024 * 1024
	ytCacheWorkers     = 3
)

var (
	ytStreamIDRe     = regexp.MustCompile(`(?:[?&]v=|youtu\.be/|/shorts/|/live/|/embed/)([A-Za-z0-9_-]{8,16})`)
	ytTVJSURLRe      = regexp.MustCompile(`"jsUrl"\s*:\s*"([^"]+)"`)
	ytTVVisitorRe    = regexp.MustCompile(`"visitorData"\s*:\s*"([^"]+)"`)
	ytTVSTSRe        = regexp.MustCompile(`signatureTimestamp:(\d+)`)
	ytTVPlayerMu     sync.Mutex
	ytTVPlayerCache  = map[string]ytCachedTVPlayer{}
)

type ytCachedTVPlayer struct {
	PlayerKey string
	STS       int
	PlayerJS  string
	CachedAt  time.Time
}

type ytTVFormat struct {
	Itag            int    `json:"itag"`
	URL             string `json:"url"`
	SignatureCipher string `json:"signatureCipher"`
	Cipher          string `json:"cipher"`
	MimeType        string `json:"mimeType"`
	Width           int    `json:"width"`
	Height          int    `json:"height"`
	ContentLength   string `json:"contentLength"`
}

func extractYouTubeVideoID(raw string) string {
	s := strings.TrimSpace(raw)
	if m := ytStreamIDRe.FindStringSubmatch(s); len(m) == 2 {
		return m[1]
	}
	if len(s) == 11 && !strings.ContainsAny(s, " /?:&") {
		return s
	}
	return ""
}

func parseYTCipherFields(f ytTVFormat) (rawURL, encSig, sigParam string) {
	if u := strings.TrimSpace(f.URL); u != "" {
		return u, "", "sig"
	}
	cipher := strings.TrimSpace(f.SignatureCipher)
	if cipher == "" {
		cipher = strings.TrimSpace(f.Cipher)
	}
	if cipher == "" {
		return "", "", "sig"
	}
	q, err := url.ParseQuery(cipher)
	if err != nil {
		return "", "", "sig"
	}
	sp := strings.TrimSpace(q.Get("sp"))
	if sp == "" {
		sp = "sig"
	}
	return strings.TrimSpace(q.Get("url")), strings.TrimSpace(q.Get("s")), sp
}

func fetchYouTubeTVPlayer(ctx context.Context, hc *http.Client) (playerKey string, sts int, playerJS string, visitorData string, err error) {
	reqTV, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://www.youtube.com/tv", nil)
	if err != nil {
		return "", 0, "", "", err
	}
	reqTV.Header.Set("User-Agent", ytTVSamsungUA)
	reqTV.Header.Set("Accept-Language", "en-US,en;q=0.9")
	respTV, err := hc.Do(reqTV)
	if err != nil {
		return "", 0, "", "", fmt.Errorf("访问 youtube.com/tv 失败：%w", err)
	}
	tvRaw, readErr := io.ReadAll(io.LimitReader(respTV.Body, 4<<20))
	respTV.Body.Close()
	if readErr != nil {
		return "", 0, "", "", readErr
	}
	if respTV.StatusCode >= 400 {
		return "", 0, "", "", fmt.Errorf("youtube.com/tv 返回 HTTP %d", respTV.StatusCode)
	}
	tvHTML := string(tvRaw)
	if m := ytTVVisitorRe.FindStringSubmatch(tvHTML); len(m) == 2 {
		visitorData = m[1]
	}
	jsMatch := ytTVJSURLRe.FindStringSubmatch(tvHTML)
	if len(jsMatch) != 2 || strings.TrimSpace(jsMatch[1]) == "" {
		return "", 0, "", visitorData, fmt.Errorf("未在 youtube.com/tv 找到播放器脚本地址")
	}
	jsRel := strings.ReplaceAll(strings.TrimSpace(jsMatch[1]), `\/`, `/`)
	playerKey = jsRel

	ytTVPlayerMu.Lock()
	cached, ok := ytTVPlayerCache[playerKey]
	ytTVPlayerMu.Unlock()
	if ok && cached.STS > 0 && cached.PlayerJS != "" && time.Since(cached.CachedAt) < 6*time.Hour {
		return cached.PlayerKey, cached.STS, cached.PlayerJS, visitorData, nil
	}

	jsURL := jsRel
	if strings.HasPrefix(jsURL, "/") {
		jsURL = "https://www.youtube.com" + jsURL
	}
	reqJS, err := http.NewRequestWithContext(ctx, http.MethodGet, jsURL, nil)
	if err != nil {
		return "", 0, "", visitorData, err
	}
	reqJS.Header.Set("User-Agent", ytTVSamsungUA)
	respJS, err := hc.Do(reqJS)
	if err != nil {
		return "", 0, "", visitorData, fmt.Errorf("下载 YouTube 播放器脚本失败：%w", err)
	}
	jsRaw, jsErr := io.ReadAll(io.LimitReader(respJS.Body, 8<<20))
	respJS.Body.Close()
	if jsErr != nil {
		return "", 0, "", visitorData, jsErr
	}
	if respJS.StatusCode >= 400 {
		return "", 0, "", visitorData, fmt.Errorf("下载播放器脚本返回 HTTP %d", respJS.StatusCode)
	}
	playerJS = string(jsRaw)
	if m := ytTVSTSRe.FindStringSubmatch(playerJS); len(m) == 2 {
		sts, _ = strconv.Atoi(m[1])
	}
	if sts <= 0 {
		return "", 0, "", visitorData, fmt.Errorf("未从播放器脚本解析出 signatureTimestamp")
	}

	ytTVPlayerMu.Lock()
	if len(ytTVPlayerCache) >= 4 {
		ytTVPlayerCache = map[string]ytCachedTVPlayer{}
	}
	ytTVPlayerCache[playerKey] = ytCachedTVPlayer{
		PlayerKey: playerKey,
		STS:       sts,
		PlayerJS:  playerJS,
		CachedAt:  time.Now(),
	}
	ytTVPlayerMu.Unlock()
	return playerKey, sts, playerJS, visitorData, nil
}

// POST /api/viral/youtube/prepare-stream (#580)
// Lightweight pure-Go endpoint (zero goja, zero mp4ff) that resolves TVHTML5 muxed MP4
// metadata & cipher inputs for the client WebView's native V8 solver.
func (s *Server) viralYouTubePrepareStream(_ http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		URL              string   `json:"url"`
		CachedPlayerKeys []string `json:"cachedPlayerKeys"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	vid := extractYouTubeVideoID(req.URL)
	if vid == "" {
		return nil, bad("无法从链接识别 YouTube 视频 ID")
	}

	hc := netutil.NewClient(25 * time.Second)
	playerKey, sts, playerJS, visitorData, err := fetchYouTubeTVPlayer(r.Context(), hc)
	if err != nil {
		return nil, bad(err.Error())
	}

	payload := map[string]any{
		"context": map[string]any{
			"client": map[string]any{
				"clientName":    "TVHTML5",
				"clientVersion": "5.20260707",
				"deviceMake":    "Samsung",
				"deviceModel":   "UKS9800",
				"osName":        "Tizen",
				"osVersion":     "2.4.0",
				"hl":            "en",
				"gl":            "US",
				"visitorData":   visitorData,
			},
		},
		"videoId": vid,
		"playbackContext": map[string]any{
			"contentPlaybackContext": map[string]any{
				"signatureTimestamp": sts,
			},
		},
		"contentCheckOk": true,
		"racyCheckOk":    true,
	}
	rawBody, _ := json.Marshal(payload)
	pReq, err := http.NewRequestWithContext(r.Context(), http.MethodPost, "https://www.youtube.com/youtubei/v1/player?prettyPrint=false", strings.NewReader(string(rawBody)))
	if err != nil {
		return nil, err
	}
	pReq.Header.Set("Content-Type", "application/json")
	pReq.Header.Set("User-Agent", ytTVSamsungUA)
	pReq.Header.Set("Origin", "https://www.youtube.com")
	pReq.Header.Set("Referer", "https://www.youtube.com/tv")
	pReq.Header.Set("X-YouTube-Client-Name", "7")
	pReq.Header.Set("X-YouTube-Client-Version", "5.20260707")
	if visitorData != "" {
		pReq.Header.Set("X-Goog-Visitor-Id", visitorData)
	}

	pResp, err := hc.Do(pReq)
	if err != nil {
		return nil, bad("请求 YouTube 播放接口失败：" + err.Error())
	}
	pBytes, readErr := io.ReadAll(io.LimitReader(pResp.Body, 4<<20))
	pResp.Body.Close()
	if readErr != nil {
		return nil, readErr
	}
	if pResp.StatusCode >= 400 {
		return nil, bad(fmt.Sprintf("YouTube 播放接口返回 HTTP %d", pResp.StatusCode))
	}

	var pr struct {
		PlayabilityStatus struct {
			Status string `json:"status"`
			Reason string `json:"reason"`
		} `json:"playabilityStatus"`
		VideoDetails struct {
			LengthSeconds string `json:"lengthSeconds"`
		} `json:"videoDetails"`
		StreamingData struct {
			Formats         []ytTVFormat `json:"formats"`
			AdaptiveFormats []ytTVFormat `json:"adaptiveFormats"`
		} `json:"streamingData"`
	}
	if err := json.Unmarshal(pBytes, &pr); err != nil {
		return nil, bad("解析 YouTube 播放接口响应失败")
	}
	if strings.ToUpper(strings.TrimSpace(pr.PlayabilityStatus.Status)) != "OK" {
		reason := strings.TrimSpace(pr.PlayabilityStatus.Reason)
		if reason == "" {
			reason = pr.PlayabilityStatus.Status
		}
		return nil, bad("YouTube 视频暂不可下载：" + reason)
	}

	// Prefer single-file muxed audio+video MP4 (itag=18) so zero muxer dependency is needed,
	// falling back to single-track <=480p/<=720p H.264 MP4 for frame scrubbing if formats is empty.
	var picked *ytTVFormat
	isMuxed := false
	for i := range pr.StreamingData.Formats {
		f := &pr.StreamingData.Formats[i]
		mt := strings.ToLower(f.MimeType)
		if !strings.HasPrefix(mt, "video/mp4") {
			continue
		}
		cl, _ := strconv.ParseInt(strings.TrimSpace(f.ContentLength), 10, 64)
		if cl > ytCacheMaxBytes {
			continue
		}
		if f.Itag == 18 || picked == nil {
			picked = f
			isMuxed = true
			if f.Itag == 18 {
				break
			}
		}
	}
	if picked == nil {
		for i := range pr.StreamingData.AdaptiveFormats {
			f := &pr.StreamingData.AdaptiveFormats[i]
			mt := strings.ToLower(f.MimeType)
			if !strings.HasPrefix(mt, "video/mp4") || (strings.Contains(mt, "codecs=") && !strings.Contains(mt, "avc1")) {
				continue
			}
			cl, _ := strconv.ParseInt(strings.TrimSpace(f.ContentLength), 10, 64)
			if cl > ytCacheMaxBytes {
				continue
			}
			if f.Height > 0 && f.Height <= 720 {
				if picked == nil || (f.Height == 480) || (picked.Height != 480 && f.Height > picked.Height) {
					picked = f
				}
			}
		}
	}
	if picked == nil {
		return nil, bad("该 YouTube 视频未返回可缓存的 MP4 视频流（可能超过 140MB 上限或为直播流）")
	}

	rawURL, encSig, sigParam := parseYTCipherFields(*picked)
	if rawURL == "" {
		return nil, bad("未能从 YouTube 播放流中解析出有效下载地址")
	}
	nVal := ""
	if parsedU, pErr := url.Parse(rawURL); pErr == nil {
		nVal = parsedU.Query().Get("n")
	}
	contentLen, _ := strconv.ParseInt(strings.TrimSpace(picked.ContentLength), 10, 64)
	durSec, _ := strconv.Atoi(strings.TrimSpace(pr.VideoDetails.LengthSeconds))

	clientHasPre := false
	for _, k := range req.CachedPlayerKeys {
		if k == playerKey {
			clientHasPre = true
			break
		}
	}
	sendJS := playerJS
	if clientHasPre || (encSig == "" && nVal == "") {
		sendJS = ""
	}

	return map[string]any{
		"ok":            true,
		"videoId":       vid,
		"itag":          picked.Itag,
		"muxed":         isMuxed,
		"rawUrl":        rawURL,
		"encSig":        encSig,
		"sigParam":      sigParam,
		"nVal":          nVal,
		"playerKey":     playerKey,
		"playerJS":      sendJS,
		"contentLength": contentLen,
		"durationSec":   durSec,
		"userAgent":     ytTVSamsungUA,
	}, nil
}

func isSafeYouTubeMediaURL(raw string) (*url.URL, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u == nil {
		return nil, false
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return nil, false
	}
	host := strings.ToLower(u.Hostname())
	if host != "googlevideo.com" && !strings.HasSuffix(host, ".googlevideo.com") {
		return nil, false
	}
	if !strings.Contains(u.Path, "videoplayback") {
		return nil, false
	}
	return u, true
}

func downloadYouTubeMP4RangeChunked(ctx context.Context, hc *http.Client, rawURL, ua, dstPath string, expectedLen int64) (int64, error) {
	if expectedLen > ytCacheMaxBytes {
		return 0, fmt.Errorf("视频体积超过 140MB 上限")
	}
	f, err := os.Create(dstPath)
	if err != nil {
		return 0, err
	}
	defer f.Close()

	// When contentLength is known and >= 2MB, download concurrently in 1MB Range chunks for high proxy throughput.
	if expectedLen >= 2*ytCacheChunkBytes {
		if err := f.Truncate(expectedLen); err != nil {
			return 0, err
		}
		type chunkJob struct{ start, end int64 }
		var jobs []chunkJob
		for off := int64(0); off < expectedLen; off += ytCacheChunkBytes {
			end := off + ytCacheChunkBytes - 1
			if end >= expectedLen {
				end = expectedLen - 1
			}
			jobs = append(jobs, chunkJob{start: off, end: end})
		}

		ctxRun, cancel := context.WithCancel(ctx)
		defer cancel()
		ch := make(chan chunkJob, len(jobs))
		for _, j := range jobs {
			ch <- j
		}
		close(ch)

		var (
			wg       sync.WaitGroup
			errMu    sync.Mutex
			firstErr error
		)
		setErr := func(e error) {
			errMu.Lock()
			if firstErr == nil {
				firstErr = e
				cancel()
			}
			errMu.Unlock()
		}

		for w := 0; w < ytCacheWorkers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for jb := range ch {
					if ctxRun.Err() != nil {
						return
					}
					var data []byte
					var lastErr error
					for attempt := 0; attempt < 3; attempt++ {
						if ctxRun.Err() != nil {
							return
						}
						req, rErr := http.NewRequestWithContext(ctxRun, http.MethodGet, rawURL, nil)
						if rErr != nil {
							lastErr = rErr
							break
						}
						if ua != "" {
							req.Header.Set("User-Agent", ua)
						}
						req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", jb.start, jb.end))
						resp, doErr := hc.Do(req)
						if doErr != nil {
							lastErr = doErr
							continue
						}
						b, rdErr := io.ReadAll(io.LimitReader(resp.Body, ytCacheChunkBytes+64))
						resp.Body.Close()
						if resp.StatusCode == http.StatusPartialContent || resp.StatusCode == http.StatusOK {
							if rdErr == nil && int64(len(b)) == jb.end-jb.start+1 {
								data = b
								lastErr = nil
								break
							}
							lastErr = fmt.Errorf("分片长度异常（期望 %d，实际 %d）", jb.end-jb.start+1, len(b))
						} else {
							lastErr = fmt.Errorf("YouTube CDN 返回 HTTP %d", resp.StatusCode)
							if resp.StatusCode == http.StatusForbidden {
								break
							}
						}
					}
					if lastErr != nil {
						setErr(lastErr)
						return
					}
					if _, wErr := f.WriteAt(data, jb.start); wErr != nil {
						setErr(wErr)
						return
					}
				}
			}()
		}
		wg.Wait()
		if firstErr != nil {
			return 0, firstErr
		}
		return expectedLen, nil
	}

	// Single-stream fallback for small files or unknown content-length.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return 0, err
	}
	if ua != "" {
		req.Header.Set("User-Agent", ua)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return 0, fmt.Errorf("YouTube CDN 返回 HTTP %d", resp.StatusCode)
	}
	n, err := io.Copy(f, io.LimitReader(resp.Body, ytCacheMaxBytes+1))
	if err != nil {
		return 0, err
	}
	if n > ytCacheMaxBytes {
		return 0, fmt.Errorf("视频体积超过 140MB 上限")
	}
	return n, nil
}

// POST /api/viral/youtube/cache-mp4 (#580)
// Downloads the solved YouTube googlevideo MP4 to local appdir.ViralMedia() and attaches it
// to the target ViralItem so remix.js can load <video> for manual user frame capture.
func (s *Server) viralYouTubeCacheMP4(_ http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		ItemID        string `json:"itemId"`
		PostID        string `json:"postId"`
		FinalURL      string `json:"finalUrl"`
		UserAgent     string `json:"userAgent"`
		ContentLength int64  `json:"contentLength"`
		DurationSec   int    `json:"durationSec"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if _, ok := isSafeYouTubeMediaURL(req.FinalURL); !ok {
		return nil, bad("无效的 YouTube 媒体流地址")
	}
	ua := strings.TrimSpace(req.UserAgent)
	if ua == "" {
		ua = ytTVSamsungUA
	}

	dir := appdir.ViralMedia()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	tmpFile, err := os.CreateTemp(dir, "yt_mp4_*.tmp")
	if err != nil {
		return nil, err
	}
	tmpPath := tmpFile.Name()
	_ = tmpFile.Close()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.Remove(tmpPath)
		}
	}()

	dlCtx, cancel := context.WithTimeout(r.Context(), 120*time.Second)
	defer cancel()
	hc := netutil.NewClient(45 * time.Second)
	totalBytes, err := downloadYouTubeMP4RangeChunked(dlCtx, hc, req.FinalURL, ua, tmpPath, req.ContentLength)
	if err != nil {
		return nil, bad("缓存 YouTube 本地 MP4 失败：" + err.Error())
	}
	if totalBytes < 4096 {
		return nil, bad("下载的 YouTube 视频不完整")
	}
	headFile, err := os.Open(tmpPath)
	if err != nil {
		return nil, err
	}
	head := make([]byte, 64)
	nHead, _ := io.ReadFull(headFile, head)
	_ = headFile.Close()
	ext, ok := detectViralVideoExt(head[:nHead], "video/mp4")
	if !ok {
		return nil, bad("下载的内容不是有效 MP4 视频流")
	}

	name := fmt.Sprintf("vid_%s%s", strings.ReplaceAll(uuid.NewString(), "-", "")[:12], ext)
	dst := filepath.Join(dir, name)
	if err := os.Rename(tmpPath, dst); err != nil {
		return nil, err
	}
	cleanupTmp = false

	itemID := strings.TrimSpace(req.ItemID)
	postID := strings.TrimSpace(req.PostID)
	var updatedPost *viral.RadarPost
	if postID != "" {
		if radar := s.viralRadar(); radar != nil {
			if p, pErr := radar.SetPostVideoURL(postID, dst); pErr == nil && p != nil {
				updatedPost = p
				if itemID == "" && strings.TrimSpace(p.SavedViralID) != "" && p.SavedViralID != "saved" {
					itemID = strings.TrimSpace(p.SavedViralID)
				}
			}
		}
	}
	if itemID != "" {
		doc, err := s.DB.GetDoc(viralDocKind, itemID)
		if err == nil {
			if it, ok := decodeViralItem(doc); ok {
				oldVideo := strings.TrimSpace(it.VideoPath)
				it.VideoPath = dst
				it.ContentType = viral.ContentVideo
				if req.DurationSec > 0 && it.Metrics.DurationSec == 0 {
					it.Metrics.DurationSec = req.DurationSec
				}
				if saved, sErr := s.saveViralItem(it); sErr == nil {
					if oldVideo != "" && oldVideo != dst && isSubPathOf(dir, oldVideo) {
						_ = os.Remove(oldVideo)
					}
					s.Emit("viral", map[string]any{"action": "video_cached", "id": saved.ID, "postId": postID, "videoPath": dst})
					return map[string]any{"ok": true, "videoPath": dst, "size": totalBytes, "item": saved, "post": updatedPost}, nil
				}
			}
		}
	}
	if postID != "" {
		s.Emit("viral", map[string]any{"action": "video_cached", "postId": postID, "videoPath": dst})
	}
	return map[string]any{"ok": true, "videoPath": dst, "size": totalBytes, "post": updatedPost}, nil
}
