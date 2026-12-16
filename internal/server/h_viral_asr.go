package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/yang0/handraw-client/internal/appdir"
	"github.com/yang0/handraw-client/internal/netutil"
	"github.com/yang0/handraw-client/internal/secrets"
	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/viral"
)

var nativeSubtitleHeaderRe = regexp.MustCompile(`(?m)^【视频字幕】\s*\n?`)

func extractNativeSubtitleFromRawText(rawText string) string {
	s := strings.TrimSpace(rawText)
	if s == "" {
		return ""
	}
	loc := nativeSubtitleHeaderRe.FindStringIndex(s)
	if loc == nil {
		return ""
	}
	sub := strings.TrimSpace(s[loc[1]:])
	if len([]rune(sub)) < 12 {
		return ""
	}
	return sub
}

func asrAudioCacheDir() string {
	return filepath.Join(appdir.Cache(), "asr-audio")
}

// ---------- ASR Settings (Site official relay + optional BYOK OpenAI-compatible ASR) ----------

func (s *Server) settingsGetASR(_ http.ResponseWriter, _ *http.Request) (any, error) {
	st := settings.Get()
	cfg := st.ASR
	if strings.TrimSpace(cfg.Mode) == "" {
		cfg.Mode = "site"
	}
	if strings.TrimSpace(cfg.Model) == "" && cfg.Mode == "site" {
		cfg.Model = "doubao-asr-2.0"
	}
	keyVal, _ := secrets.Get(secrets.CustomASRKey)
	return map[string]any{
		"ok":           true,
		"mode":         cfg.Mode,
		"baseUrl":      cfg.BaseURL,
		"model":        cfg.Model,
		"autoPay":      cfg.AutoPay,
		"hasCustomKey": strings.TrimSpace(keyVal) != "",
	}, nil
}

func (s *Server) settingsSaveASR(_ http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		Mode           *string `json:"mode"`
		BaseURL        *string `json:"baseUrl"`
		Model          *string `json:"model"`
		AutoPay        *bool   `json:"autoPay"`
		APIKey         *string `json:"apiKey"`
		ClearCustomKey bool    `json:"clearCustomKey"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if _, err := settings.Update(func(st *settings.Settings) error {
		if req.Mode != nil {
			m := strings.ToLower(strings.TrimSpace(*req.Mode))
			if m != "custom" {
				m = "site"
			}
			st.ASR.Mode = m
		}
		if req.BaseURL != nil {
			st.ASR.BaseURL = strings.TrimRight(strings.TrimSpace(*req.BaseURL), "/")
		}
		if req.Model != nil {
			st.ASR.Model = strings.TrimSpace(*req.Model)
		}
		if req.AutoPay != nil {
			st.ASR.AutoPay = *req.AutoPay
		}
		return nil
	}); err != nil {
		return nil, err
	}
	if req.ClearCustomKey {
		_ = secrets.Delete(secrets.CustomASRKey)
	} else if req.APIKey != nil && strings.TrimSpace(*req.APIKey) != "" {
		if err := secrets.Set(secrets.CustomASRKey, strings.TrimSpace(*req.APIKey)); err != nil {
			return nil, fmt.Errorf("保存自定义语音密钥失败：%w", err)
		}
	}
	return s.settingsGetASR(nil, r)
}

// ---------- Unified Audio Billing History ----------

func (s *Server) viralAudioHistory(_ http.ResponseWriter, req *http.Request) (any, error) {
	if s.Site == nil || !s.Site.LoggedIn() {
		return nil, &apiError{Status: http.StatusUnauthorized, Msg: "请先登录手绘风账号后查看语音转写计费明细"}
	}
	path := "/api/v1/audio/history"
	if qs := req.URL.RawQuery; qs != "" {
		path += "?" + qs
	}
	raw, err := s.Site.Get(req.Context(), path)
	if err != nil {
		return nil, wrapSiteErr(err)
	}
	var out any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// ---------- Transcript Quote / Extract / Polish ----------

func (s *Server) viralTranscriptQuote(_ http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	doc, err := s.DB.GetDoc(viralDocKind, id)
	if err != nil {
		return nil, notFound("爆款条目不存在")
	}
	it, ok := decodeViralItem(doc)
	if !ok {
		return nil, bad("爆款数据损坏")
	}
	var req struct {
		ForceASR bool   `json:"forceAsr"`
		Model    string `json:"model"`
	}
	_ = decode(r, &req)

	// 1) Already has local transcript
	if !req.ForceASR && it.Transcript != nil && strings.TrimSpace(it.Transcript.RawText) != "" {
		return map[string]any{
			"ok":          true,
			"free":        true,
			"source":      firstStr(it.Transcript.Source, "local"),
			"reason":      "already_extracted",
			"durationSec": it.Transcript.DurationSec,
			"transcript":  it.Transcript,
		}, nil
	}

	// 2) Native subtitle embedded in rawText (YouTube / Bilibili) -> instant free!
	if !req.ForceASR {
		if sub := extractNativeSubtitleFromRawText(it.RawText); sub != "" {
			return map[string]any{
				"ok":          true,
				"free":        true,
				"source":      "native_subtitle",
				"reason":      "native_subtitle",
				"durationSec": it.Metrics.DurationSec,
			}, nil
		}
	}

	// 3) Need local video file for pure-Go audio extraction
	videoPath := strings.TrimSpace(it.VideoPath)
	if videoPath == "" {
		return map[string]any{
			"ok":             true,
			"needsVideo":     true,
			"hasVideoUrl":    strings.TrimSpace(it.VideoURL) != "" || strings.TrimSpace(it.SourceURL) != "",
			"platform":       it.Platform,
			"estimatedYuan":  0,
			"sufficientBalance": true,
		}, nil
	}
	if _, err := os.Stat(videoPath); err != nil {
		return map[string]any{
			"ok":             true,
			"needsVideo":     true,
			"platform":       it.Platform,
			"estimatedYuan":  0,
			"sufficientBalance": true,
		}, nil
	}

	audio, err := viral.PrepareAudioForASR(videoPath, asrAudioCacheDir(), it.Metrics.DurationSec)
	if err != nil {
		return nil, bad("音轨提取失败：" + err.Error())
	}

	asrCfg := settings.Get().ASR
	mode := strings.ToLower(strings.TrimSpace(asrCfg.Mode))
	if mode == "custom" {
		keyVal, _ := secrets.Get(secrets.CustomASRKey)
		return map[string]any{
			"ok":                true,
			"mode":              "custom",
			"free":              true,
			"autoPay":           true,
			"model":             firstStr(asrCfg.Model, "whisper-1"),
			"baseUrl":           asrCfg.BaseURL,
			"hasCustomKey":      strings.TrimSpace(keyVal) != "",
			"durationSec":       math.Round(audio.DurationSec*10) / 10,
			"audioBytes":        audio.SizeBytes,
			"sourceBytes":       audio.SourceBytes,
			"audioFormat":       audio.Format,
			"extracted":         audio.Extracted,
			"audioSha256":       audio.SHA256,
			"sufficientBalance": true,
		}, nil
	}

	// Official site Volcengine ASR relay
	if s.Site == nil || !s.Site.LoggedIn() {
		return nil, &apiError{Status: http.StatusUnauthorized, Msg: "请先登录手绘风账号后使用官方原价语音转写（或在「设置 → 语音转写」配置自定义 ASR 接口）"}
	}
	model := firstStr(strings.TrimSpace(req.Model), strings.TrimSpace(asrCfg.Model), "doubao-asr-2.0")
	var quoteResp map[string]any
	if err := s.Site.Do(r.Context(), http.MethodPost, "/api/v1/audio/quote", map[string]any{
		"model":       model,
		"durationSec": audio.DurationSec,
		"audioSha256": audio.SHA256,
	}, &quoteResp); err != nil {
		return nil, wrapSiteErr(err)
	}
	quoteResp["mode"] = "site"
	quoteResp["autoPay"] = asrCfg.AutoPay
	quoteResp["audioBytes"] = audio.SizeBytes
	quoteResp["sourceBytes"] = audio.SourceBytes
	quoteResp["audioFormat"] = audio.Format
	quoteResp["extracted"] = audio.Extracted
	quoteResp["audioSha256"] = audio.SHA256
	if quoteResp["durationSec"] == nil || quoteResp["durationSec"] == float64(0) {
		quoteResp["durationSec"] = math.Round(audio.DurationSec*10) / 10
	}
	return quoteResp, nil
}

func (s *Server) viralTranscriptExtract(_ http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	doc, err := s.DB.GetDoc(viralDocKind, id)
	if err != nil {
		return nil, notFound("爆款条目不存在")
	}
	it, ok := decodeViralItem(doc)
	if !ok {
		return nil, bad("爆款数据损坏")
	}
	var req struct {
		ForceASR       bool   `json:"forceAsr"`
		Model          string `json:"model"`
		Language       string `json:"language"`
		EnableAutoPay  bool   `json:"enableAutoPay"`
		IdempotencyKey string `json:"idempotencyKey"`
	}
	_ = decode(r, &req)

	if req.EnableAutoPay {
		_, _ = settings.Update(func(st *settings.Settings) error {
			st.ASR.AutoPay = true
			return nil
		})
	}

	// 1) Native subtitle fast path (free)
	if !req.ForceASR {
		if sub := extractNativeSubtitleFromRawText(it.RawText); sub != "" {
			tr := &viral.Transcript{
				Source:      "native_subtitle",
				Model:       "native_subtitle",
				DurationSec: it.Metrics.DurationSec,
				RawText:     sub,
				UpdatedAt:   time.Now().UTC().Format(time.RFC3339),
			}
			it.Transcript = tr
			saved, err := s.saveViralItem(it)
			if err != nil {
				return nil, err
			}
			return map[string]any{
				"ok":         true,
				"item":       saved,
				"transcript": saved.Transcript,
				"billing": map[string]any{
					"mode":          "native_subtitle",
					"modeLabel":     "原生字幕（免费）",
					"chargedMicros": 0,
					"chargedYuan":   0,
				},
			}, nil
		}
	}

	// 2) Pure-Go MP4 -> AAC extraction
	videoPath := strings.TrimSpace(it.VideoPath)
	if videoPath == "" {
		return nil, bad("请先将视频下载到本地后，再提取口播稿")
	}
	if _, err := os.Stat(videoPath); err != nil {
		return nil, bad("本地视频文件不存在，请先重新下载视频")
	}
	audio, err := viral.PrepareAudioForASR(videoPath, asrAudioCacheDir(), it.Metrics.DurationSec)
	if err != nil {
		return nil, bad("纯 Go 音轨提取失败：" + err.Error())
	}

	asrCfg := settings.Get().ASR
	mode := strings.ToLower(strings.TrimSpace(asrCfg.Mode))
	nowISO := time.Now().UTC().Format(time.RFC3339)

	// 3A) BYOK Custom OpenAI-compatible ASR
	if mode == "custom" {
		baseURL := strings.TrimRight(strings.TrimSpace(asrCfg.BaseURL), "/")
		if baseURL == "" {
			return nil, bad("已启用自定义语音转写，请先在「设置 → 语音转写」填写 Base URL")
		}
		apiKey, _ := secrets.Get(secrets.CustomASRKey)
		model := firstStr(strings.TrimSpace(req.Model), strings.TrimSpace(asrCfg.Model), "whisper-1")
		text, segs, durSec, err := callCustomOpenAIASR(r.Context(), baseURL, apiKey, model, req.Language, audio.Path)
		if err != nil {
			return nil, bad("自定义语音转写失败：" + err.Error())
		}
		if durSec <= 0 {
			durSec = int(math.Round(audio.DurationSec))
		}
		tr := &viral.Transcript{
			Source:      "byok_asr",
			Model:       model,
			DurationSec: durSec,
			AudioSHA256: audio.SHA256,
			RawText:     strings.TrimSpace(text),
			Segments:    segs,
			UpdatedAt:   nowISO,
		}
		it.Transcript = tr
		if it.Metrics.DurationSec <= 0 && durSec > 0 {
			it.Metrics.DurationSec = durSec
		}
		saved, err := s.saveViralItem(it)
		if err != nil {
			return nil, err
		}
		s.trackViralFeature("viral_transcript_extract", map[string]any{"platform": saved.Platform, "source": "byok_asr"})
		return map[string]any{
			"ok":         true,
			"item":       saved,
			"transcript": saved.Transcript,
			"audioMeta":  audio,
			"billing": map[string]any{
				"mode":          "byok",
				"modeLabel":     "自定义接口（不扣站内余额）",
				"chargedMicros": 0,
				"chargedYuan":   0,
			},
		}, nil
	}

	// 3B) Official handraw-web Volcengine Doubao ASR relay
	if s.Site == nil || !s.Site.LoggedIn() {
		return nil, &apiError{Status: http.StatusUnauthorized, Msg: "请先登录手绘风账号后提取口播稿"}
	}
	model := firstStr(strings.TrimSpace(req.Model), strings.TrimSpace(asrCfg.Model), "doubao-asr-2.0")
	idem := strings.TrimSpace(req.IdempotencyKey)
	if idem == "" {
		idem = "asr_" + uuid.NewString()
	}

	var resp struct {
		OK          bool                      `json:"ok"`
		RequestID   string                    `json:"requestId"`
		Model       string                    `json:"model"`
		AudioSHA256 string                    `json:"audioSha256"`
		DurationMs  int                       `json:"durationMs"`
		DurationSec float64                   `json:"durationSec"`
		Text        string                    `json:"text"`
		Segments    []viral.TranscriptSegment `json:"segments"`
		Billing     map[string]any            `json:"billing"`
	}
	if err := s.Site.PostMultipartFile(
		r.Context(),
		"/api/v1/audio/transcribe",
		map[string]string{
			"model":          model,
			"language":       strings.TrimSpace(req.Language),
			"idempotencyKey": idem,
		},
		"file",
		audio.Path,
		map[string]string{"Idempotency-Key": idem},
		&resp,
	); err != nil {
		return nil, wrapSiteErr(err)
	}

	durSec := int(math.Round(resp.DurationSec))
	if durSec <= 0 {
		durSec = int(math.Round(audio.DurationSec))
	}
	tr := &viral.Transcript{
		Source:      "cloud_asr",
		Model:       firstStr(resp.Model, model),
		DurationSec: durSec,
		AudioSHA256: firstStr(resp.AudioSHA256, audio.SHA256),
		RawText:     strings.TrimSpace(resp.Text),
		Segments:    resp.Segments,
		UpdatedAt:   nowISO,
	}
	it.Transcript = tr
	if it.Metrics.DurationSec <= 0 && durSec > 0 {
		it.Metrics.DurationSec = durSec
	}
	saved, err := s.saveViralItem(it)
	if err != nil {
		return nil, err
	}
	s.trackViralFeature("viral_transcript_extract", map[string]any{"platform": saved.Platform, "source": "cloud_asr", "model": tr.Model})
	return map[string]any{
		"ok":         true,
		"item":       saved,
		"transcript": saved.Transcript,
		"audioMeta":  audio,
		"billing":    resp.Billing,
	}, nil
}

func (s *Server) viralTranscriptPolish(_ http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	doc, err := s.DB.GetDoc(viralDocKind, id)
	if err != nil {
		return nil, notFound("爆款条目不存在")
	}
	it, ok := decodeViralItem(doc)
	if !ok {
		return nil, bad("爆款数据损坏")
	}
	var req struct {
		ModelRef string `json:"modelRef"`
	}
	_ = decode(r, &req)

	rawScript := ""
	if it.Transcript != nil {
		rawScript = strings.TrimSpace(it.Transcript.RawText)
	}
	if rawScript == "" {
		rawScript = extractNativeSubtitleFromRawText(it.RawText)
	}
	if rawScript == "" {
		return nil, bad("请先提取口播稿后再进行 AI 整理")
	}

	promptText := fmt.Sprintf(`你是一位专业的短视频口播编辑与爆款叙事整理师。请将以下视频原声逐字稿整理成干净、高可读、适合二次创作的书面口播稿，并严格输出一个 JSON 对象（不要输出 Markdown 代码块）：
{
  "hook": "提炼这条视频前 3-5 秒最抓人的开场钩子（一句话）",
  "keyPoints": ["提炼 3-5 条核心论点/叙事转折/金句，每条简洁有力"],
  "cleanScript": "整理后的完整口播稿正文：去除“嗯、啊、那个、就是说”等口癖与重复卡顿，按叙事节奏合理分段（用换行分隔），100%% 保留原始事实、数据、案例与观点，不要编造或删减关键信息。"
}

视频标题：%s
视频作者：%s
原声逐字稿：
%s`,
		firstStr(it.Title, "未命名视频"),
		firstStr(it.AuthorName, "未知作者"),
		firstNRunes(rawScript, 12000),
	)

	rawOut, _, err := s.runRemixLLM(r.Context(), "text", req.ModelRef, promptText, nil, nil, 3000, "viral_transcript_polish")
	if err != nil {
		return nil, bad("AI 整理口播稿失败：" + err.Error())
	}

	var parsed struct {
		Hook        string   `json:"hook"`
		KeyPoints   []string `json:"keyPoints"`
		CleanScript string   `json:"cleanScript"`
	}
	if err := unmarshalLooseJSON(rawOut, &parsed); err != nil {
		// Fallback gracefully if model returned plain text
		clean := strings.TrimSpace(rawOut)
		if clean == "" {
			return nil, bad("AI 返回整理结果为空，请重试")
		}
		parsed.CleanScript = clean
	}
	if strings.TrimSpace(parsed.CleanScript) == "" {
		return nil, bad("AI 整理稿正文为空，请重试")
	}

	if it.Transcript == nil {
		it.Transcript = &viral.Transcript{
			Source:      "native_subtitle",
			Model:       "native_subtitle",
			DurationSec: it.Metrics.DurationSec,
			RawText:     rawScript,
		}
	}
	it.Transcript.Hook = strings.TrimSpace(parsed.Hook)
	it.Transcript.KeyPoints = parsed.KeyPoints
	it.Transcript.CleanScript = strings.TrimSpace(parsed.CleanScript)
	it.Transcript.UpdatedAt = time.Now().UTC().Format(time.RFC3339)

	saved, err := s.saveViralItem(it)
	if err != nil {
		return nil, err
	}
	s.trackViralFeature("viral_transcript_polish", map[string]any{"platform": saved.Platform})
	return map[string]any{
		"ok":         true,
		"item":       saved,
		"transcript": saved.Transcript,
	}, nil
}

func callCustomOpenAIASR(
	ctx context.Context,
	baseURL, apiKey, model, language, audioPath string,
) (string, []viral.TranscriptSegment, int, error) {
	f, err := os.Open(audioPath)
	if err != nil {
		return "", nil, 0, err
	}
	defer f.Close()

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("model", model)
	_ = mw.WriteField("response_format", "verbose_json")
	if strings.TrimSpace(language) != "" {
		_ = mw.WriteField("language", strings.TrimSpace(language))
	}
	part, err := mw.CreateFormFile("file", filepath.Base(audioPath))
	if err != nil {
		return "", nil, 0, err
	}
	if _, err := io.Copy(part, f); err != nil {
		return "", nil, 0, err
	}
	if err := mw.Close(); err != nil {
		return "", nil, 0, err
	}

	endpoint := strings.TrimRight(baseURL, "/")
	if !strings.HasSuffix(endpoint, "/audio/transcriptions") {
		endpoint += "/audio/transcriptions"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(buf.Bytes()))
	if err != nil {
		return "", nil, 0, err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if strings.TrimSpace(apiKey) != "" {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(apiKey))
	}

	cli := &http.Client{Timeout: 4 * time.Minute, Transport: netutil.NewTransport()}
	resp, err := cli.Do(req)
	if err != nil {
		return "", nil, 0, err
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return "", nil, 0, err
	}
	if resp.StatusCode >= 400 {
		msg := strings.TrimSpace(string(data))
		if len(msg) > 220 {
			msg = msg[:220]
		}
		return "", nil, 0, fmt.Errorf("HTTP %d: %s", resp.StatusCode, msg)
	}

	var parsed struct {
		Text     string  `json:"text"`
		Duration float64 `json:"duration"`
		Segments []struct {
			Start   float64 `json:"start"`
			End     float64 `json:"end"`
			StartMs int     `json:"startMs"`
			EndMs   int     `json:"endMs"`
			Text    string  `json:"text"`
		} `json:"segments"`
	}
	if err := json.Unmarshal(data, &parsed); err != nil {
		return strings.TrimSpace(string(data)), nil, 0, nil
	}
	segs := make([]viral.TranscriptSegment, 0, len(parsed.Segments))
	for _, s := range parsed.Segments {
		txt := strings.TrimSpace(s.Text)
		if txt == "" {
			continue
		}
		stMs := s.StartMs
		edMs := s.EndMs
		if stMs == 0 && s.Start > 0 {
			stMs = int(math.Round(s.Start * 1000))
		}
		if edMs == 0 && s.End > 0 {
			edMs = int(math.Round(s.End * 1000))
		}
		segs = append(segs, viral.TranscriptSegment{
			StartMs: stMs,
			EndMs:   edMs,
			Text:    txt,
		})
	}
	return strings.TrimSpace(parsed.Text), segs, int(math.Round(parsed.Duration)), nil
}
