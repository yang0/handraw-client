package viral

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Eyevinn/mp4ff/mp4"
	"github.com/yang0/handraw-client/internal/appdir"
)

const (
	ytMaxLocalMP4Bytes = 140 * 1024 * 1024
	// Use 1 MiB concurrent Range chunks for reliable proxy throughput.
	ytDownloadChunkLen = 1 * 1024 * 1024
	ytDownloadWorkers  = 3
	ytTVSamsungUA      = "Mozilla/5.0 (SMART-TV; Linux; Tizen 2.4.0) AppleWebKit/538.1 (KHTML, like Gecko) Version/2.4.0 TV Safari/538.1"
)

var (
	ytVisitorDataRe = regexp.MustCompile(`"visitorData"\s*:\s*"([^"]+)"`)
	ytTVJSURLRe     = regexp.MustCompile(`"jsUrl"\s*:\s*"([^"]+)"`)
	ytSTSRe         = regexp.MustCompile(`signatureTimestamp:(\d+)`)
)

type ytInnertubeClientSpec struct {
	Name              string
	ClientName        string
	ClientVersion     string
	DeviceMake        string
	DeviceModel       string
	OSName            string
	OSVersion         string
	AndroidSDKVersion int
	UserAgent         string
}

var ytNativeFallbackClients = []ytInnertubeClientSpec{
	{
		Name:          "IOS",
		ClientName:    "IOS",
		ClientVersion: "20.10.4",
		DeviceModel:   "iPhone16,2",
		OSVersion:     "18.3.2.22D82",
		UserAgent:     "com.google.ios.youtube/20.10.4 (iPhone16,2; U; CPU iOS 18_3_2 like Mac OS X;)",
	},
	{
		Name:              "ANDROID",
		ClientName:        "ANDROID",
		ClientVersion:     "20.10.38",
		AndroidSDKVersion: 34,
		UserAgent:         "com.google.android.youtube/20.10.38 (Linux; U; Android 14; gzip)",
	},
}

type ytPlayerFormat struct {
	Itag            int    `json:"itag"`
	URL             string `json:"url"`
	SignatureCipher string `json:"signatureCipher"`
	MimeType        string `json:"mimeType"`
	Bitrate         int64  `json:"bitrate"`
	Width           int    `json:"width"`
	Height          int    `json:"height"`
	ContentLength   string `json:"contentLength"`
}

type ytPlayerResponse struct {
	PlayabilityStatus struct {
		Status string `json:"status"`
		Reason string `json:"reason"`
	} `json:"playabilityStatus"`
	StreamingData struct {
		Formats         []ytPlayerFormat `json:"formats"`
		AdaptiveFormats []ytPlayerFormat `json:"adaptiveFormats"`
	} `json:"streamingData"`
}

type ytSelectedStreamPlan struct {
	UserAgent string
	Muxed     *ytPlayerFormat
	Video     *ytPlayerFormat
	Audio     *ytPlayerFormat
	TotalSize int64
}

func parseYTContentLength(raw string) int64 {
	v, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil || v < 0 {
		return 0
	}
	return v
}

func extractYouTubeVisitorData(watchHTML string) string {
	if m := ytVisitorDataRe.FindStringSubmatch(watchHTML); len(m) == 2 {
		return strings.TrimSpace(m[1])
	}
	return ""
}

func extractFormatRawAndCipher(f *ytPlayerFormat) (rawURL, encSig, sigParam string) {
	if f == nil {
		return "", "", ""
	}
	if u := strings.TrimSpace(f.URL); u != "" {
		return u, "", ""
	}
	sc := strings.TrimSpace(f.SignatureCipher)
	if sc == "" {
		return "", "", ""
	}
	vals, err := url.ParseQuery(sc)
	if err != nil {
		return "", "", ""
	}
	rawURL = strings.TrimSpace(vals.Get("url"))
	encSig = strings.TrimSpace(vals.Get("s"))
	sigParam = strings.TrimSpace(vals.Get("sp"))
	if sigParam == "" {
		sigParam = "sig"
	}
	return rawURL, encSig, sigParam
}

// selectYouTubeNativeStreamPlan picks the best <=720p H.264 MP4 stream pair
// (or pre-muxed MP4 format when available) under the size limit.
func selectYouTubeNativeStreamPlan(sdFormats, sdAdaptive []ytPlayerFormat, ua string, maxTotalBytes int64) (*ytSelectedStreamPlan, bool) {
	if maxTotalBytes <= 0 {
		maxTotalBytes = ytMaxLocalMP4Bytes
	}
	// 1. Prefer pre-muxed H.264 MP4 <=720p (e.g. itag 22 or itag 18).
	var muxedCands []ytPlayerFormat
	for _, f := range sdFormats {
		u, _, _ := extractFormatRawAndCipher(&f)
		if u == "" {
			continue
		}
		lowMime := strings.ToLower(f.MimeType)
		if !strings.Contains(lowMime, "video/mp4") {
			continue
		}
		if f.Height > 720 && f.Height != 0 {
			continue
		}
		if sz := parseYTContentLength(f.ContentLength); sz > maxTotalBytes {
			continue
		}
		muxedCands = append(muxedCands, f)
	}
	if len(muxedCands) > 0 {
		sort.SliceStable(muxedCands, func(i, j int) bool {
			if muxedCands[i].Height != muxedCands[j].Height {
				return muxedCands[i].Height > muxedCands[j].Height
			}
			return muxedCands[i].Bitrate > muxedCands[j].Bitrate
		})
		chosen := muxedCands[0]
		return &ytSelectedStreamPlan{
			UserAgent: ua,
			Muxed:     &chosen,
			TotalSize: parseYTContentLength(chosen.ContentLength),
		}, false
	}

	// 2. Otherwise pair adaptive H.264 MP4 (<=720p) + AAC M4A audio.
	var videos []ytPlayerFormat
	var audios []ytPlayerFormat
	sawCiphered := false
	for _, f := range sdAdaptive {
		u, sig, _ := extractFormatRawAndCipher(&f)
		if u == "" {
			continue
		}
		if sig != "" {
			sawCiphered = true
		}
		lowMime := strings.ToLower(f.MimeType)
		if strings.Contains(lowMime, "video/mp4") && strings.Contains(lowMime, "avc1") {
			if f.Height <= 720 {
				videos = append(videos, f)
			}
		} else if strings.Contains(lowMime, "audio/mp4") && strings.Contains(lowMime, "mp4a") {
			audios = append(audios, f)
		}
	}
	if len(videos) == 0 {
		return nil, sawCiphered
	}
	sort.SliceStable(videos, func(i, j int) bool {
		if videos[i].Height != videos[j].Height {
			return videos[i].Height > videos[j].Height
		}
		return videos[i].Bitrate > videos[j].Bitrate
	})
	sort.SliceStable(audios, func(i, j int) bool {
		if (audios[i].Itag == 140) != (audios[j].Itag == 140) {
			return audios[i].Itag == 140
		}
		return audios[i].Bitrate > audios[j].Bitrate
	})

	var bestAudio *ytPlayerFormat
	var audioSize int64
	if len(audios) > 0 {
		a := audios[0]
		bestAudio = &a
		audioSize = parseYTContentLength(a.ContentLength)
	}
	for _, v := range videos {
		vs := parseYTContentLength(v.ContentLength)
		total := vs + audioSize
		if total > maxTotalBytes {
			continue
		}
		vc := v
		return &ytSelectedStreamPlan{
			UserAgent: ua,
			Video:     &vc,
			Audio:     bestAudio,
			TotalSize: total,
		}, sawCiphered
	}
	return nil, sawCiphered
}

func resolveYouTubePlanChallenges(ctx context.Context, plan *ytSelectedStreamPlan, playerKey string, sts int, playerJS string) error {
	if plan == nil {
		return nil
	}
	formats := []*ytPlayerFormat{plan.Muxed, plan.Video, plan.Audio}
	nSet := map[string]struct{}{}
	sigSet := map[string]struct{}{}
	var nList, sigList []string

	type parsedItem struct {
		fmt      *ytPlayerFormat
		u        *url.URL
		nRaw     string
		sigRaw   string
		sigParam string
	}
	var items []parsedItem
	for _, f := range formats {
		if f == nil {
			continue
		}
		rawURL, encSig, sigParam := extractFormatRawAndCipher(f)
		if rawURL == "" {
			continue
		}
		u, err := url.Parse(rawURL)
		if err != nil {
			return err
		}
		nRaw := strings.TrimSpace(u.Query().Get("n"))
		if nRaw != "" {
			if _, ok := nSet[nRaw]; !ok {
				nSet[nRaw] = struct{}{}
				nList = append(nList, nRaw)
			}
		}
		if encSig != "" {
			if _, ok := sigSet[encSig]; !ok {
				sigSet[encSig] = struct{}{}
				sigList = append(sigList, encSig)
			}
		}
		items = append(items, parsedItem{fmt: f, u: u, nRaw: nRaw, sigRaw: encSig, sigParam: sigParam})
	}
	if len(nList) == 0 && len(sigList) == 0 {
		return nil
	}

	var reqs []ytEJSChallengeReq
	if len(nList) > 0 {
		reqs = append(reqs, ytEJSChallengeReq{Type: "n", Challenges: nList})
	}
	if len(sigList) > 0 {
		reqs = append(reqs, ytEJSChallengeReq{Type: "sig", Challenges: sigList})
	}
	solved, err := solveYouTubeJSChallenges(ctx, playerKey, sts, playerJS, reqs)
	if err != nil {
		return err
	}
	for _, it := range items {
		q := it.u.Query()
		if it.nRaw != "" {
			if v := solved["n"][it.nRaw]; v != "" {
				q.Set("n", v)
			}
		}
		if it.sigRaw != "" {
			if v := solved["sig"][it.sigRaw]; v != "" {
				q.Set(it.sigParam, v)
			}
		}
		it.u.RawQuery = q.Encode()
		it.fmt.URL = it.u.String()
		it.fmt.SignatureCipher = ""
	}
	return nil
}

func fetchYouTubeTVPlayerConfigAndJS(ctx context.Context, hc *http.Client) (playerKey string, sts int, playerJS string, err error) {
	reqCtx, cancel := context.WithTimeout(ctx, 18*time.Second)
	defer cancel()
	reqTV, err := http.NewRequestWithContext(reqCtx, http.MethodGet, "https://www.youtube.com/tv", nil)
	if err != nil {
		return "", 0, "", err
	}
	reqTV.Header.Set("User-Agent", ytTVSamsungUA)
	respTV, err := hc.Do(reqTV)
	if err != nil {
		return "", 0, "", err
	}
	defer respTV.Body.Close()
	if respTV.StatusCode < 200 || respTV.StatusCode >= 300 {
		return "", 0, "", fmt.Errorf("tv config HTTP %d", respTV.StatusCode)
	}
	tvBytes, err := io.ReadAll(io.LimitReader(respTV.Body, 2*1024*1024))
	if err != nil {
		return "", 0, "", err
	}
	mJS := ytTVJSURLRe.FindSubmatch(tvBytes)
	if len(mJS) < 2 {
		return "", 0, "", fmt.Errorf("tv config missing jsUrl")
	}
	jsPath := string(mJS[1])
	// Force TCL ES6 player variant matching yt-dlp tv_samsung (yields direct H.264/MP4 formats).
	jsPath = strings.ReplaceAll(jsPath, "tv-player-ias.vflset/tv-player-ias.js", "player_es6_tcl.vflset/en_US/base.js")
	playerKey = jsPath

	// Check disk/memory cache first so repeat downloads avoid re-fetching ~3MB JS.
	if cachedSTS, cachedPre := loadYTDiskPlayerCache(playerKey); cachedSTS > 0 && cachedPre != "" {
		return playerKey, cachedSTS, "", nil
	}

	jsURL := jsPath
	if strings.HasPrefix(jsURL, "/") {
		jsURL = "https://www.youtube.com" + jsURL
	}
	jsReqCtx, jsCancel := context.WithTimeout(ctx, 25*time.Second)
	defer jsCancel()
	reqJS, err := http.NewRequestWithContext(jsReqCtx, http.MethodGet, jsURL, nil)
	if err != nil {
		return "", 0, "", err
	}
	reqJS.Header.Set("User-Agent", ytTVSamsungUA)
	respJS, err := hc.Do(reqJS)
	if err != nil {
		return "", 0, "", err
	}
	defer respJS.Body.Close()
	if respJS.StatusCode < 200 || respJS.StatusCode >= 300 {
		return "", 0, "", fmt.Errorf("player js HTTP %d", respJS.StatusCode)
	}
	jsBytes, err := io.ReadAll(io.LimitReader(respJS.Body, 8*1024*1024))
	if err != nil {
		return "", 0, "", err
	}
	playerJS = string(jsBytes)
	if mSTS := ytSTSRe.FindStringSubmatch(playerJS); len(mSTS) == 2 {
		sts, _ = strconv.Atoi(mSTS[1])
	}
	if sts <= 0 {
		return "", 0, "", fmt.Errorf("missing signatureTimestamp in %s", jsPath)
	}
	return playerKey, sts, playerJS, nil
}

func fetchYouTubeTVSamsungStreamPlan(ctx context.Context, hc *http.Client, watchURL, vid, visitorData string) (*ytSelectedStreamPlan, bool) {
	if visitorData == "" && watchURL != "" {
		visitorData = fetchYouTubeWatchVisitorData(ctx, hc, watchURL)
	}
	playerKey, sts, playerJS, err := fetchYouTubeTVPlayerConfigAndJS(ctx, hc)
	if err != nil || sts <= 0 {
		return nil, false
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
	reqCtx, cancel := context.WithTimeout(ctx, 16*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, "https://www.youtube.com/youtubei/v1/player?prettyPrint=false", strings.NewReader(string(rawBody)))
	if err != nil {
		return nil, false
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", ytTVSamsungUA)
	req.Header.Set("Origin", "https://www.youtube.com")
	req.Header.Set("Referer", "https://www.youtube.com/tv")
	req.Header.Set("X-YouTube-Client-Name", "7")
	req.Header.Set("X-YouTube-Client-Version", "5.20260707")
	if visitorData != "" {
		req.Header.Set("X-Goog-Visitor-Id", visitorData)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, false
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, false
	}
	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return nil, false
	}
	var pr ytPlayerResponse
	if err := json.Unmarshal(bodyBytes, &pr); err != nil {
		return nil, false
	}
	lowStatus := strings.ToUpper(strings.TrimSpace(pr.PlayabilityStatus.Status))
	lowReason := strings.ToLower(pr.PlayabilityStatus.Reason)
	loginGate := lowStatus == "LOGIN_REQUIRED" || strings.Contains(lowReason, "sign in") || strings.Contains(lowReason, "not a bot")

	plan, _ := selectYouTubeNativeStreamPlan(pr.StreamingData.Formats, pr.StreamingData.AdaptiveFormats, ytTVSamsungUA, ytMaxLocalMP4Bytes)
	if plan == nil {
		return nil, loginGate
	}
	if err := resolveYouTubePlanChallenges(ctx, plan, playerKey, sts, playerJS); err != nil {
		return nil, loginGate
	}
	return plan, false
}

func fetchYouTubeInnertubePlayer(ctx context.Context, hc *http.Client, spec ytInnertubeClientSpec, vid, visitorData string) (*ytPlayerResponse, error) {
	clientMap := map[string]any{
		"clientName":    spec.ClientName,
		"clientVersion": spec.ClientVersion,
		"hl":            "en",
		"gl":            "US",
	}
	if spec.DeviceMake != "" {
		clientMap["deviceMake"] = spec.DeviceMake
	}
	if spec.DeviceModel != "" {
		clientMap["deviceModel"] = spec.DeviceModel
	}
	if spec.OSName != "" {
		clientMap["osName"] = spec.OSName
	}
	if spec.OSVersion != "" {
		clientMap["osVersion"] = spec.OSVersion
	}
	if spec.AndroidSDKVersion > 0 {
		clientMap["androidSdkVersion"] = spec.AndroidSDKVersion
	}
	if visitorData != "" {
		clientMap["visitorData"] = visitorData
	}
	payload := map[string]any{
		"context":        map[string]any{"client": clientMap},
		"videoId":        vid,
		"contentCheckOk": true,
		"racyCheckOk":    true,
	}
	rawBody, _ := json.Marshal(payload)
	reqCtx, cancel := context.WithTimeout(ctx, 14*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, "https://www.youtube.com/youtubei/v1/player?prettyPrint=false", strings.NewReader(string(rawBody)))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", spec.UserAgent)
	if visitorData != "" {
		req.Header.Set("X-Goog-Visitor-Id", visitorData)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("innertube %s HTTP %d", spec.Name, resp.StatusCode)
	}
	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return nil, err
	}
	var parsed ytPlayerResponse
	if err := json.Unmarshal(bodyBytes, &parsed); err != nil {
		return nil, err
	}
	return &parsed, nil
}

func resolveYouTubeNativeStreamPlan(ctx context.Context, hc *http.Client, watchURL, vid, visitorData string) (*ytSelectedStreamPlan, bool) {
	if hc == nil || vid == "" {
		return nil, false
	}
	// 1. Primary path: TVHTML5 (tv_samsung) + embedded goja EJS solver (no ~2MB cap, no PO token).
	if plan, _ := fetchYouTubeTVSamsungStreamPlan(ctx, hc, watchURL, vid, visitorData); plan != nil {
		return plan, false
	}

	// 2. Fallback path: IOS / ANDROID direct Innertube streams (works well for short clips).
	visitors := []string{strings.TrimSpace(visitorData)}
	sawLoginGate := false
	tryOnce := func(vis string) *ytSelectedStreamPlan {
		for _, spec := range ytNativeFallbackClients {
			if ctx.Err() != nil {
				return nil
			}
			pr, err := fetchYouTubeInnertubePlayer(ctx, hc, spec, vid, vis)
			if err != nil || pr == nil {
				continue
			}
			lowStatus := strings.ToUpper(strings.TrimSpace(pr.PlayabilityStatus.Status))
			lowReason := strings.ToLower(pr.PlayabilityStatus.Reason)
			if lowStatus == "LOGIN_REQUIRED" || strings.Contains(lowReason, "sign in") || strings.Contains(lowReason, "not a bot") {
				sawLoginGate = true
			}
			if plan, _ := selectYouTubeNativeStreamPlan(pr.StreamingData.Formats, pr.StreamingData.AdaptiveFormats, spec.UserAgent, ytMaxLocalMP4Bytes); plan != nil {
				return plan
			}
		}
		return nil
	}

	if plan := tryOnce(visitors[0]); plan != nil {
		return plan, false
	}
	if visitors[0] == "" && watchURL != "" && ctx.Err() == nil {
		if vis := fetchYouTubeWatchVisitorData(ctx, hc, watchURL); vis != "" {
			if plan := tryOnce(vis); plan != nil {
				return plan, false
			}
		}
	}
	return nil, sawLoginGate
}

func fetchYouTubeWatchVisitorData(ctx context.Context, hc *http.Client, watchURL string) string {
	reqCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, watchURL, nil)
	if err != nil {
		return ""
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")
	resp, err := hc.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return ""
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
	if err != nil {
		return ""
	}
	return extractYouTubeVisitorData(string(raw))
}

func downloadYouTubeStreamChunked(ctx context.Context, hc *http.Client, rawURL, ua, dstPath string, expectedBytes int64, onBytes func(written int64)) error {
	if hc == nil || strings.TrimSpace(rawURL) == "" {
		return fmt.Errorf("empty stream url")
	}
	f, err := os.Create(dstPath)
	if err != nil {
		return err
	}
	defer func() {
		if f != nil {
			_ = f.Close()
		}
	}()

	downloadRange := func(start, end int64) (statusCode int, nWritten int64, err error) {
		reqCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, rawURL, nil)
		if err != nil {
			return 0, 0, err
		}
		if ua != "" {
			req.Header.Set("User-Agent", ua)
		}
		if end >= start && expectedBytes > 0 {
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, end))
		}
		resp, err := hc.Do(req)
		if err != nil {
			return 0, 0, err
		}
		defer resp.Body.Close()
		if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone {
			return resp.StatusCode, 0, fmt.Errorf("youtube cdn HTTP %d", resp.StatusCode)
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return resp.StatusCode, 0, fmt.Errorf("youtube cdn HTTP %d", resp.StatusCode)
		}
		limit := int64(ytMaxLocalMP4Bytes + 16*1024*1024)
		n, copyErr := io.Copy(f, io.LimitReader(resp.Body, limit))
		return resp.StatusCode, n, copyErr
	}

	if expectedBytes <= 0 {
		var lastErr error
		for attempt := 0; attempt < 2; attempt++ {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			_, _ = f.Seek(0, io.SeekStart)
			_ = f.Truncate(0)
			code, n, dErr := downloadRange(0, -1)
			if dErr == nil && n > 16*1024 {
				if onBytes != nil {
					onBytes(n)
				}
				return f.Close()
			}
			lastErr = dErr
			if code == http.StatusForbidden || code == http.StatusNotFound || code == http.StatusGone {
				break
			}
		}
		if lastErr == nil {
			lastErr = fmt.Errorf("downloaded stream too small")
		}
		return lastErr
	}

	if err := f.Truncate(expectedBytes); err != nil {
		return err
	}
	type chunkRange struct {
		start int64
		end   int64
	}
	var chunks []chunkRange
	for offset := int64(0); offset < expectedBytes; offset += ytDownloadChunkLen {
		end := offset + ytDownloadChunkLen - 1
		if end >= expectedBytes {
			end = expectedBytes - 1
		}
		chunks = append(chunks, chunkRange{start: offset, end: end})
	}

	dlCtx, dlCancel := context.WithCancel(ctx)
	defer dlCancel()

	chunkCh := make(chan chunkRange, len(chunks))
	for _, ch := range chunks {
		chunkCh <- ch
	}
	close(chunkCh)

	var doneBytes atomic.Int64
	var firstErr error
	var errOnce sync.Once
	setErr := func(e error) {
		errOnce.Do(func() {
			firstErr = e
			dlCancel()
		})
	}

	fetchChunkToBuf := func(start, end int64) (int, []byte, error) {
		reqCtx, cancel := context.WithTimeout(dlCtx, 25*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, rawURL, nil)
		if err != nil {
			return 0, nil, err
		}
		if ua != "" {
			req.Header.Set("User-Agent", ua)
		}
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, end))
		resp, err := hc.Do(req)
		if err != nil {
			return 0, nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return resp.StatusCode, nil, fmt.Errorf("youtube cdn HTTP %d", resp.StatusCode)
		}
		want := (end - start) + 1
		buf, err := io.ReadAll(io.LimitReader(resp.Body, want+1))
		if err != nil {
			return resp.StatusCode, nil, err
		}
		if int64(len(buf)) == 0 {
			return resp.StatusCode, nil, fmt.Errorf("empty chunk %d-%d", start, end)
		}
		return resp.StatusCode, buf, nil
	}

	workers := ytDownloadWorkers
	if len(chunks) < workers {
		workers = len(chunks)
	}
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for ch := range chunkCh {
				if dlCtx.Err() != nil {
					return
				}
				var lastErr error
				var done bool
				for attempt := 0; attempt < 3; attempt++ {
					if dlCtx.Err() != nil {
						return
					}
					code, buf, cErr := fetchChunkToBuf(ch.start, ch.end)
					if cErr == nil && int64(len(buf)) > 0 {
						if _, wErr := f.WriteAt(buf, ch.start); wErr != nil {
							setErr(wErr)
							return
						}
						cur := doneBytes.Add(int64(len(buf)))
						if onBytes != nil {
							onBytes(cur)
						}
						done = true
						break
					}
					lastErr = cErr
					if code == http.StatusForbidden || code == http.StatusNotFound || code == http.StatusGone {
						break
					}
				}
				if !done {
					if lastErr == nil {
						lastErr = fmt.Errorf("chunk %d-%d failed", ch.start, ch.end)
					}
					setErr(lastErr)
					return
				}
			}
		}()
	}
	wg.Wait()
	if firstErr != nil {
		return firstErr
	}
	err = f.Close()
	f = nil
	return err
}

func fragmentDecodeTimeSec(frag *mp4.Fragment, timescale uint32) float64 {
	if frag == nil || frag.Moof == nil || frag.Moof.Traf == nil || frag.Moof.Traf.Tfdt == nil || timescale == 0 {
		return 0
	}
	return float64(frag.Moof.Traf.Tfdt.BaseMediaDecodeTime()) / float64(timescale)
}

// muxFragmentedAVToMP4 combines a CMAF/fMP4 H.264 video stream and AAC M4A audio
// stream into a single playable fragmented MP4 without external ffmpeg/binaries.
func muxFragmentedAVToMP4(videoPath, audioPath, outPath string) error {
	vfReader, err := os.Open(videoPath)
	if err != nil {
		return err
	}
	defer vfReader.Close()
	vf, err := mp4.DecodeFile(vfReader)
	if err != nil {
		return fmt.Errorf("decode video fmp4: %w", err)
	}

	afReader, err := os.Open(audioPath)
	if err != nil {
		return err
	}
	defer afReader.Close()
	af, err := mp4.DecodeFile(afReader)
	if err != nil {
		return fmt.Errorf("decode audio fmp4: %w", err)
	}

	if !vf.IsFragmented() || vf.Init == nil || vf.Init.Moov == nil || vf.Init.Moov.Trak == nil || len(vf.Segments) == 0 {
		return fmt.Errorf("video stream is not fragmented MP4")
	}
	if !af.IsFragmented() || af.Init == nil || af.Init.Moov == nil || af.Init.Moov.Trak == nil || len(af.Segments) == 0 {
		return fmt.Errorf("audio stream is not fragmented MP4")
	}

	vMoov := vf.Init.Moov
	vTrak := vMoov.Trak
	vTrackID := uint32(1)
	if vTrak.Tkhd != nil && vTrak.Tkhd.TrackID > 0 {
		vTrackID = vTrak.Tkhd.TrackID
	}
	vScale := uint32(1)
	if vTrak.Mdia != nil && vTrak.Mdia.Mdhd != nil && vTrak.Mdia.Mdhd.Timescale > 0 {
		vScale = vTrak.Mdia.Mdhd.Timescale
	}

	aTrak := af.Init.Moov.Trak
	aTrackID := vTrackID + 1
	if aTrak.Tkhd != nil {
		aTrak.Tkhd.TrackID = aTrackID
	}
	aScale := uint32(1)
	if aTrak.Mdia != nil && aTrak.Mdia.Mdhd != nil && aTrak.Mdia.Mdhd.Timescale > 0 {
		aScale = aTrak.Mdia.Mdhd.Timescale
	}

	if vMoov.Mvhd != nil {
		vMoov.Mvhd.NextTrackID = aTrackID + 1
	}
	vMoov.AddChild(aTrak)

	if vMoov.Mvex == nil {
		vMoov.AddChild(mp4.NewMvexBox())
	}
	if af.Init.Moov.Mvex != nil {
		if len(af.Init.Moov.Mvex.Trexs) > 0 {
			for _, tx := range af.Init.Moov.Mvex.Trexs {
				tx.TrackID = aTrackID
				vMoov.Mvex.AddChild(tx)
			}
		} else if af.Init.Moov.Mvex.Trex != nil {
			af.Init.Moov.Mvex.Trex.TrackID = aTrackID
			vMoov.Mvex.AddChild(af.Init.Moov.Mvex.Trex)
		}
		if vMoov.Mvex.Mehd != nil && af.Init.Moov.Mvex.Mehd != nil && af.Init.Moov.Mvex.Mehd.FragmentDuration > vMoov.Mvex.Mehd.FragmentDuration {
			vMoov.Mvex.Mehd.FragmentDuration = af.Init.Moov.Mvex.Mehd.FragmentDuration
		}
	}

	type taggedFrag struct {
		frag    *mp4.Fragment
		timeSec float64
		isAudio bool
	}
	var allFrags []taggedFrag
	for _, seg := range vf.Segments {
		for _, frag := range seg.Fragments {
			if frag == nil || frag.Moof == nil || frag.Mdat == nil {
				continue
			}
			allFrags = append(allFrags, taggedFrag{
				frag:    frag,
				timeSec: fragmentDecodeTimeSec(frag, vScale),
				isAudio: false,
			})
		}
	}
	for _, seg := range af.Segments {
		for _, frag := range seg.Fragments {
			if frag == nil || frag.Moof == nil || frag.Mdat == nil {
				continue
			}
			for _, traf := range frag.Moof.Trafs {
				if traf.Tfhd != nil {
					traf.Tfhd.TrackID = aTrackID
				}
			}
			if frag.Moof.Traf != nil && frag.Moof.Traf.Tfhd != nil {
				frag.Moof.Traf.Tfhd.TrackID = aTrackID
			}
			allFrags = append(allFrags, taggedFrag{
				frag:    frag,
				timeSec: fragmentDecodeTimeSec(frag, aScale),
				isAudio: true,
			})
		}
	}
	if len(allFrags) == 0 {
		return fmt.Errorf("no media fragments to mux")
	}

	sort.SliceStable(allFrags, func(i, j int) bool {
		if allFrags[i].timeSec != allFrags[j].timeSec {
			return allFrags[i].timeSec < allFrags[j].timeSec
		}
		return !allFrags[i].isAudio && allFrags[j].isAudio
	})

	tmpOut := outPath + ".mux.tmp"
	wf, err := os.Create(tmpOut)
	if err != nil {
		return err
	}
	bw := bufio.NewWriterSize(wf, 256*1024)
	encErr := vf.Init.Encode(bw)
	for idx, item := range allFrags {
		if encErr != nil {
			break
		}
		if item.frag.Moof.Mfhd != nil {
			item.frag.Moof.Mfhd.SequenceNumber = uint32(idx + 1)
		}
		item.frag.SetTrunDataOffsets()
		seg := mp4.NewMediaSegmentWithoutStyp()
		seg.AddFragment(item.frag)
		if err := seg.Encode(bw); err != nil {
			encErr = err
			break
		}
	}
	if encErr == nil {
		encErr = bw.Flush()
	}
	closeErr := wf.Close()
	if encErr != nil {
		_ = os.Remove(tmpOut)
		return fmt.Errorf("encode muxed mp4: %w", encErr)
	}
	if closeErr != nil {
		_ = os.Remove(tmpOut)
		return closeErr
	}
	_ = os.Remove(outPath)
	if err := os.Rename(tmpOut, outPath); err != nil {
		_ = os.Remove(tmpOut)
		return err
	}
	return nil
}

// downloadYouTubeLocalMP4 resolves, downloads (Range-chunked), and muxes a
// <=720p playable MP4 purely inside Go into appdir.ViralMedia() without any
// external yt-dlp, Python, Node, ffmpeg, or browser dependencies (#574).
func downloadYouTubeLocalMP4(ctx context.Context, watchURL, vid, visitorData string, hc *http.Client, onProgress func(int, string, string)) (string, bool) {
	if strings.TrimSpace(vid) == "" || hc == nil {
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

	plan, needsLogin := resolveYouTubeNativeStreamPlan(ctx, hc, watchURL, vid, visitorData)
	if plan == nil {
		return "", needsLogin
	}

	cleanupTemps := func() {
		if matches, _ := filepath.Glob(filepath.Join(mediaDir, "yt_"+vid+".*.tmp")); len(matches) > 0 {
			for _, m := range matches {
				_ = os.Remove(m)
			}
		}
	}
	defer cleanupTemps()

	if plan.Muxed != nil {
		partPath := filepath.Join(mediaDir, "yt_"+vid+".single.tmp")
		if err := downloadYouTubeStreamChunked(ctx, hc, plan.Muxed.URL, plan.UserAgent, partPath, plan.TotalSize, func(written int64) {
			if onProgress != nil && plan.TotalSize > 0 {
				pct := 70 + int((written*18)/plan.TotalSize)
				if pct > 88 {
					pct = 88
				}
				onProgress(pct, "extracting", fmt.Sprintf("正在内置下载 MP4 视频（%d%%）…", (written*100)/plan.TotalSize))
			}
		}); err != nil {
			return "", false
		}
		_ = os.Remove(dstPath)
		if err := os.Rename(partPath, dstPath); err == nil {
			return dstPath, false
		}
		return "", false
	}

	if plan.Video == nil {
		return "", false
	}
	vSize := parseYTContentLength(plan.Video.ContentLength)
	aSize := int64(0)
	if plan.Audio != nil {
		aSize = parseYTContentLength(plan.Audio.ContentLength)
	}
	vPath := filepath.Join(mediaDir, "yt_"+vid+".video.tmp")
	if err := downloadYouTubeStreamChunked(ctx, hc, plan.Video.URL, plan.UserAgent, vPath, vSize, func(written int64) {
		if onProgress != nil && vSize > 0 {
			pct := 70 + int((written*12)/vSize)
			if pct > 82 {
				pct = 82
			}
			onProgress(pct, "extracting", fmt.Sprintf("正在内置缓存 %dp 视频流（%d%%）…", plan.Video.Height, (written*100)/vSize))
		}
	}); err != nil {
		return "", false
	}

	if plan.Audio == nil {
		_ = os.Remove(dstPath)
		if err := os.Rename(vPath, dstPath); err == nil {
			return dstPath, false
		}
		return "", false
	}

	aPath := filepath.Join(mediaDir, "yt_"+vid+".audio.tmp")
	if err := downloadYouTubeStreamChunked(ctx, hc, plan.Audio.URL, plan.UserAgent, aPath, aSize, func(written int64) {
		if onProgress != nil && aSize > 0 {
			pct := 82 + int((written*6)/aSize)
			if pct > 88 {
				pct = 88
			}
			onProgress(pct, "extracting", fmt.Sprintf("正在内置缓存音频轨（%d%%）…", (written*100)/aSize))
		}
	}); err != nil {
		_ = os.Remove(dstPath)
		if rErr := os.Rename(vPath, dstPath); rErr == nil {
			return dstPath, false
		}
		return "", false
	}

	if onProgress != nil {
		onProgress(89, "extracting", "正在内置封装音视频为标准 MP4…")
	}
	if err := muxFragmentedAVToMP4(vPath, aPath, dstPath); err != nil {
		if st, sErr := os.Stat(vPath); sErr == nil && st.Size() > 16*1024 {
			_ = os.Remove(dstPath)
			if rErr := os.Rename(vPath, dstPath); rErr == nil {
				return dstPath, false
			}
		}
		return "", false
	}
	return dstPath, false
}
