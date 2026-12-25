package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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
	"github.com/yang0/handraw-client/internal/site"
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
		return nil, &apiError{Status: http.StatusUnauthorized, Code: "login_required", Msg: "请先登录手绘风账号后查看语音转写计费明细"}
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

func (s *Server) ensureLocalVideoForTranscript(ctx context.Context, it *viral.Item) (string, string) {
	vp := strings.TrimSpace(it.VideoPath)
	if vp != "" {
		if _, err := os.Stat(vp); err == nil {
			return vp, ""
		}
	}
	vURL := strings.TrimSpace(it.VideoURL)
	if vURL == "" {
		return "", ""
	}
	if _, ok := isSafePublicCoverURL(vURL); !ok {
		return "", ""
	}
	dlCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	dst, _, err := downloadRemoteVideoToViral(dlCtx, vURL)
	if err != nil {
		return "", err.Error()
	}
	it.VideoPath = dst
	if saved, sErr := s.saveViralItem(*it); sErr == nil {
		*it = saved
	}
	return dst, ""
}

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
	videoPath, dlErr := s.ensureLocalVideoForTranscript(r.Context(), &it)
	if videoPath == "" {
		return map[string]any{
			"ok":                true,
			"needsVideo":        true,
			"hasVideoUrl":       strings.TrimSpace(it.VideoURL) != "" || strings.TrimSpace(it.SourceURL) != "",
			"platform":          it.Platform,
			"downloadError":     dlErr,
			"estimatedYuan":     0,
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
			"item":              it,
		}, nil
	}

	// Official site Volcengine ASR relay
	if s.Site == nil || !s.Site.LoggedIn() {
		return nil, &apiError{Status: http.StatusUnauthorized, Code: "login_required", Msg: "请先登录手绘风账号后使用官方原价语音转写（或在「设置 → 语音转写」配置自定义 ASR 接口）"}
	}
	model := firstStr(strings.TrimSpace(req.Model), strings.TrimSpace(asrCfg.Model), "doubao-asr-2.0")
	var quoteResp map[string]any
	if err := s.Site.Do(r.Context(), http.MethodPost, "/api/v1/audio/quote", map[string]any{
		"model":        model,
		"durationSec":  audio.DurationSec,
		"audioSha256":  audio.SHA256,
		"requireWords": true,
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
	if it.VideoPath != "" {
		quoteResp["item"] = it
	}
	if quoteResp["durationSec"] == nil || quoteResp["durationSec"] == float64(0) {
		quoteResp["durationSec"] = math.Round(audio.DurationSec*10) / 10
	}
	return quoteResp, nil
}

type viralTranscriptJobState struct {
	ItemID     string    `json:"itemId"`
	Active     bool      `json:"active"`
	Stage      string    `json:"stage"`
	StepIndex  int       `json:"stepIndex"`
	Percent    int       `json:"percent"`
	Label      string    `json:"label"`
	Detail     string    `json:"detail"`
	ElapsedSec float64   `json:"elapsedSec"`
	Error      string    `json:"error,omitempty"`
	StartedAt  time.Time `json:"-"`
	UpdatedAt  time.Time `json:"-"`
}

func (s *Server) setViralTranscriptState(id string, mutator func(*viralTranscriptJobState)) {
	s.viralTranscriptMu.Lock()
	defer s.viralTranscriptMu.Unlock()
	if s.viralTranscripts == nil {
		s.viralTranscripts = make(map[string]*viralTranscriptJobState)
	}
	st := s.viralTranscripts[id]
	if st == nil {
		st = &viralTranscriptJobState{ItemID: id, StartedAt: time.Now()}
		s.viralTranscripts[id] = st
	}
	mutator(st)
	now := time.Now()
	st.UpdatedAt = now
	if st.StartedAt.IsZero() {
		st.StartedAt = now
	}
}

func (s *Server) getViralTranscriptState(id string) *viralTranscriptJobState {
	s.viralTranscriptMu.Lock()
	defer s.viralTranscriptMu.Unlock()
	if s.viralTranscripts == nil {
		return nil
	}
	st := s.viralTranscripts[id]
	if st == nil {
		return nil
	}
	cp := *st
	if cp.Active && !cp.StartedAt.IsZero() {
		elapsed := time.Since(cp.StartedAt).Seconds()
		if elapsed > cp.ElapsedSec {
			cp.ElapsedSec = math.Round(elapsed*10) / 10
		}
	}
	return &cp
}

func (s *Server) viralTranscriptStatus(_ http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	doc, err := s.DB.GetDoc(viralDocKind, id)
	if err != nil {
		return nil, notFound("爆款条目不存在")
	}
	it, ok := decodeViralItem(doc)
	if !ok {
		return nil, bad("爆款数据损坏")
	}
	hasTr := (it.Transcript != nil && strings.TrimSpace(it.Transcript.RawText) != "") || extractNativeSubtitleFromRawText(it.RawText) != ""
	st := s.getViralTranscriptState(id)
	if st == nil {
		return map[string]any{
			"ok":            true,
			"itemId":        id,
			"active":        false,
			"stage":         "idle",
			"hasTranscript": hasTr,
		}, nil
	}
	return map[string]any{
		"ok":            true,
		"itemId":        id,
		"active":        st.Active,
		"stage":         st.Stage,
		"stepIndex":     st.StepIndex,
		"percent":       st.Percent,
		"label":         st.Label,
		"detail":        st.Detail,
		"elapsedSec":    st.ElapsedSec,
		"error":         st.Error,
		"hasTranscript": hasTr,
	}, nil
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
	s.setViralTranscriptState(id, func(st *viralTranscriptJobState) {
		st.Active = true
		st.Stage = "extracting_audio"
		st.StepIndex = 0
		st.Percent = 18
		st.Label = "正在提取视频声音…"
		st.Detail = "正在从本地视频抽取并压缩音频轨，请稍候…"
		st.Error = ""
		st.ElapsedSec = 0
		st.StartedAt = time.Now()
	})
	extractSucceeded := false
	defer func() {
		if !extractSucceeded {
			s.setViralTranscriptState(id, func(st *viralTranscriptJobState) {
				st.Active = false
				if st.Stage != "completed" {
					st.Stage = "failed"
				}
			})
		}
	}()

	videoPath, dlErr := s.ensureLocalVideoForTranscript(r.Context(), &it)
	if videoPath == "" {
		if dlErr != "" {
			return nil, bad("自动缓存视频失败：" + dlErr + "，请先手动下载视频到本地后再提取口播稿")
		}
		return nil, bad("请先将视频下载到本地后，再提取口播稿")
	}
	audio, err := viral.PrepareAudioForASR(videoPath, asrAudioCacheDir(), it.Metrics.DurationSec)
	if err != nil {
		return nil, bad("纯 Go 音轨提取失败：" + err.Error())
	}

	tr, billing, err := s.runASRForPreparedAudio(r.Context(), audio, viralTranscriptRunOpts{
		Model:          req.Model,
		Language:       req.Language,
		IdempotencyKey: req.IdempotencyKey,
		TrackStateID:   id,
	})
	if err != nil {
		return nil, err
	}

	it.Transcript = tr
	if it.Metrics.DurationSec <= 0 && tr.DurationSec > 0 {
		it.Metrics.DurationSec = tr.DurationSec
	}
	s.setViralTranscriptState(id, func(st *viralTranscriptJobState) {
		st.StepIndex = 2
		st.Stage = "saving"
		st.Percent = 95
		st.Label = "正在保存到本机爆款库…"
		st.Detail = "语音转写已完成，正在写入逐字稿与时间轴到本机爆款库…"
	})
	saved, err := s.saveViralItem(it)
	if err != nil {
		return nil, err
	}
	s.setViralTranscriptState(id, func(st *viralTranscriptJobState) {
		st.Active = false
		st.StepIndex = 3
		st.Stage = "completed"
		st.Percent = 100
		st.Label = "口播稿提取完成"
	})
	extractSucceeded = true
	trackProps := map[string]any{"platform": saved.Platform, "source": tr.Source}
	if tr.Model != "" {
		trackProps["model"] = tr.Model
	}
	s.trackViralFeature("viral_transcript_extract", trackProps)
	return map[string]any{
		"ok":         true,
		"item":       saved,
		"transcript": saved.Transcript,
		"audioMeta":  audio,
		"billing":    billing,
	}, nil
}

type viralTranscriptRunOpts struct {
	Model          string
	Language       string
	IdempotencyKey string
	TrackStateID   string
}

// runASRForPreparedAudio runs the configured ASR engine (BYOK custom OpenAI-compatible ASR
// or official handraw-web Volcengine Doubao ASR relay) on a prepared local audio file (#606, #909).
func (s *Server) runASRForPreparedAudio(
	ctx context.Context,
	audio viral.ExtractedAudio,
	opts viralTranscriptRunOpts,
) (*viral.Transcript, map[string]any, error) {
	asrCfg := settings.Get().ASR
	mode := strings.ToLower(strings.TrimSpace(asrCfg.Mode))
	nowISO := time.Now().UTC().Format(time.RFC3339)
	trackID := strings.TrimSpace(opts.TrackStateID)

	// BYOK Custom OpenAI-compatible ASR
	if mode == "custom" {
		baseURL := strings.TrimRight(strings.TrimSpace(asrCfg.BaseURL), "/")
		if baseURL == "" {
			return nil, nil, bad("已启用自定义语音转写，请先在「设置 → 语音转写」填写 Base URL")
		}
		apiKey, _ := secrets.Get(secrets.CustomASRKey)
		model := firstStr(strings.TrimSpace(opts.Model), strings.TrimSpace(asrCfg.Model), "whisper-1")
		if trackID != "" {
			s.setViralTranscriptState(trackID, func(st *viralTranscriptJobState) {
				st.StepIndex = 1
				st.Stage = "transcribing"
				st.Percent = 52
				st.Label = "正在智能语音转文字…"
				st.Detail = "正在调用自定义语音识别接口转写中…"
			})
		}
		text, segs, durSec, err := callCustomOpenAIASR(ctx, baseURL, apiKey, model, opts.Language, audio.Path)
		if err != nil {
			return nil, nil, bad("自定义语音转写失败：" + err.Error())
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
		billing := map[string]any{
			"mode":          "byok",
			"modeLabel":     "自定义接口（不扣站内余额）",
			"chargedMicros": 0,
			"chargedYuan":   0,
		}
		return tr, billing, nil
	}

	// Official handraw-web Volcengine Doubao ASR relay (async job polling prevents Cloudflare 524)
	if s.Site == nil || !s.Site.LoggedIn() {
		return nil, nil, &apiError{Status: http.StatusUnauthorized, Code: "login_required", Msg: "请先登录手绘风账号后提取口播稿（或在「设置 → 语音转写」配置自定义 ASR 接口）"}
	}
	model := firstStr(strings.TrimSpace(opts.Model), strings.TrimSpace(asrCfg.Model), "doubao-asr-2.0")
	idem := strings.TrimSpace(opts.IdempotencyKey)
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
	var siteErr error
	for attempt := 0; attempt < 2; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, nil, wrapSiteErr(ctx.Err())
			case <-time.After(500 * time.Millisecond):
			}
		}
		siteErr = s.Site.TranscribeAudioAsync(
			ctx,
			map[string]string{
				"model":          model,
				"language":       strings.TrimSpace(opts.Language),
				"idempotencyKey": idem,
				"requireWords":   "1",
			},
			"file",
			audio.Path,
			map[string]string{"Idempotency-Key": idem},
			&resp,
			func(p site.ASRProgress) {
				if trackID == "" {
					return
				}
				s.setViralTranscriptState(trackID, func(st *viralTranscriptJobState) {
					switch p.Stage {
					case "submitting":
						st.StepIndex = 1
						st.Stage = "submitting"
						st.Percent = 35
						st.Label = "正在上传音频至云端识别…"
						st.Detail = "音轨已提取，正在提交到语音识别队列…"
					case "transcribing":
						st.StepIndex = 1
						st.Stage = "transcribing"
						pct := 42 + int(math.Min(44, math.Max(0, p.ElapsedSec)*0.45))
						if pct > 86 {
							pct = 86
						}
						st.Percent = pct
						st.ElapsedSec = math.Round(p.ElapsedSec*10) / 10
						st.Label = "正在智能语音转文字…"
						secInt := int(math.Round(p.ElapsedSec))
						if secInt > 0 {
							st.Detail = fmt.Sprintf("云端语音转文字处理中（已耗时 %d 秒），完成后临时音频会立即销毁，口播稿将保存至本机爆款库。", secInt)
						} else {
							st.Detail = "已提取视频声音并提交云端识别，完成后临时音频会立即销毁，口播稿将永久保存在本机爆款库。"
						}
					}
				})
			},
		)
		if siteErr == nil || !shouldRetryCloudASRTimeout(ctx, siteErr) {
			break
		}
	}
	if siteErr != nil {
		if trackID != "" {
			s.setViralTranscriptState(trackID, func(st *viralTranscriptJobState) {
				st.Error = siteErr.Error()
			})
		}
		return nil, nil, wrapSiteErr(siteErr)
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
	return tr, resp.Billing, nil
}

func shouldRetryCloudASRTimeout(ctx context.Context, err error) bool {
	if err == nil || ctx.Err() != nil {
		return false
	}
	var ae *site.APIError
	if errors.As(err, &ae) {
		return ae.Status == 524 || ae.Status == http.StatusGatewayTimeout
	}
	var ne *site.NetworkError
	if errors.As(err, &ne) {
		return ne.Timeout
	}
	return false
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
		ModelRef string   `json:"modelRef"`
		SkillIDs []string `json:"skillIds,omitempty"`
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

	rawOut, _, err := s.runRemixLLMWithSkills(r.Context(), "text", req.ModelRef, "", promptText, nil, nil, 3000, "viral_transcript_polish", req.SkillIDs)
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

func formatTranscriptMMSS(ms int) string {
	if ms < 0 {
		ms = 0
	}
	totalSec := ms / 1000
	h := totalSec / 3600
	m := (totalSec % 3600) / 60
	s := totalSec % 60
	if h > 0 {
		return fmt.Sprintf("%02d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%02d:%02d", m, s)
}

func formatTranscriptMillis(ms int) string {
	if ms < 0 {
		ms = 0
	}
	h := ms / 3600000
	rem := ms % 3600000
	m := rem / 60000
	rem %= 60000
	s := rem / 1000
	msec := rem % 1000
	if h > 0 {
		return fmt.Sprintf("%02d:%02d:%02d.%03d", h, m, s, msec)
	}
	return fmt.Sprintf("%02d:%02d.%03d", m, s, msec)
}

func formatTranscriptSRTTime(ms int) string {
	if ms < 0 {
		ms = 0
	}
	h := ms / 3600000
	rem := ms % 3600000
	m := rem / 60000
	rem %= 60000
	s := rem / 1000
	msec := rem % 1000
	return fmt.Sprintf("%02d:%02d:%02d,%03d", h, m, s, msec)
}

func buildTranscriptExportContent(it viral.Item, format, variant, granularity string, includeTimestamps, rawOnly bool) (content, ext, suffix, resolvedVariant string, err error) {
	tr := it.Transcript
	nativeSub := extractNativeSubtitleFromRawText(it.RawText)
	rawText := ""
	cleanScript := ""
	hook := ""
	var keyPoints []string
	var segs []viral.TranscriptSegment
	if tr != nil {
		rawText = strings.TrimSpace(tr.RawText)
		cleanScript = strings.TrimSpace(tr.CleanScript)
		hook = strings.TrimSpace(tr.Hook)
		keyPoints = tr.KeyPoints
		segs = tr.Segments
	}
	if rawText == "" {
		rawText = nativeSub
	}
	if rawText == "" && cleanScript == "" {
		return "", "", "", "", bad("该视频还没有可用的逐字稿或口播稿，请先提取口播稿")
	}

	switch format {
	case "", "txt":
		format = "txt"
		ext = "txt"
	case "md", "markdown":
		format = "md"
		ext = "md"
	case "srt":
		format = "srt"
		ext = "srt"
	case "json":
		format = "json"
		ext = "json"
	default:
		return "", "", "", "", bad("不支持的导出格式（仅支持 txt / md / srt / json）")
	}

	if format == "json" {
		if rawText == "" && len(segs) == 0 {
			return "", "", "", "", bad("当前条目暂无原始语音识别数据")
		}
		payload := map[string]any{
			"source":      "",
			"model":       "",
			"durationSec": it.Metrics.DurationSec,
			"rawText":     rawText,
			"segments":    segs,
		}
		if tr != nil {
			payload["source"] = tr.Source
			payload["model"] = tr.Model
			if tr.DurationSec > 0 {
				payload["durationSec"] = tr.DurationSec
			}
			if tr.AudioSHA256 != "" {
				payload["audioSha256"] = tr.AudioSHA256
			}
			if tr.UpdatedAt != "" {
				payload["updatedAt"] = tr.UpdatedAt
			}
		} else {
			payload["source"] = "native_subtitle"
		}
		b, mErr := json.MarshalIndent(payload, "", "  ")
		if mErr != nil {
			return "", "", "", "", mErr
		}
		return string(b) + "\n", "json", "原始逐字稿", "raw", nil
	}

	if format == "srt" {
		if len(segs) == 0 {
			return "", "", "", "", bad("当前逐字稿暂无时间轴分段，无法导出 SRT 字幕；请选择 TXT / Markdown 格式")
		}
		var sb strings.Builder
		idx := 0
		for i, seg := range segs {
			txt := strings.TrimSpace(seg.Text)
			if txt == "" {
				continue
			}
			idx++
			stMs := seg.StartMs
			if stMs < 0 {
				stMs = 0
			}
			edMs := seg.EndMs
			if edMs <= stMs {
				if i+1 < len(segs) && segs[i+1].StartMs > stMs {
					edMs = segs[i+1].StartMs
				} else {
					edMs = stMs + 2500
				}
			}
			sb.WriteString(fmt.Sprintf("%d\n%s --> %s\n%s\n\n",
				idx,
				formatTranscriptSRTTime(stMs),
				formatTranscriptSRTTime(edMs),
				txt,
			))
		}
		if idx == 0 {
			return "", "", "", "", bad("当前逐字稿暂无有效字幕句段，无法导出 SRT 字幕")
		}
		return sb.String(), "srt", "字幕", "raw", nil
	}

	switch variant {
	case "", "auto":
		if cleanScript != "" {
			resolvedVariant = "clean"
		} else {
			resolvedVariant = "raw"
		}
	case "raw":
		if rawText == "" {
			resolvedVariant = "clean"
		} else {
			resolvedVariant = "raw"
		}
	case "clean":
		if cleanScript == "" {
			return "", "", "", "", bad("还没有生成 AI 整理稿，请先点击「AI 整理」或选择导出原声逐字稿")
		}
		resolvedVariant = "clean"
	default:
		return "", "", "", "", bad("不支持的口播稿版本")
	}

	title := strings.TrimSpace(firstStr(it.Title, "视频口播稿"))
	var metaParts []string
	if author := strings.TrimSpace(it.AuthorName); author != "" {
		metaParts = append(metaParts, "@"+strings.TrimPrefix(author, "@"))
	}
	if plat := strings.TrimSpace(it.Platform); plat != "" {
		metaParts = append(metaParts, plat)
	}
	if srcURL := strings.TrimSpace(it.SourceURL); srcURL != "" {
		metaParts = append(metaParts, srcURL)
	}

	if resolvedVariant == "clean" {
		suffix = "AI整理口播稿"
		var sb strings.Builder
		if format == "md" {
			sb.WriteString("# " + title + "\n\n")
			if len(metaParts) > 0 {
				sb.WriteString("> 来源：" + strings.Join(metaParts, " · ") + "\n\n")
			}
			if hook != "" {
				sb.WriteString("## 开场钩子\n\n" + hook + "\n\n")
			}
			if len(keyPoints) > 0 {
				sb.WriteString("## 核心要点\n\n")
				for _, kp := range keyPoints {
					if t := strings.TrimSpace(kp); t != "" {
						sb.WriteString("- " + t + "\n")
					}
				}
				sb.WriteString("\n")
			}
			sb.WriteString("## AI 整理口播稿\n\n" + cleanScript + "\n")
		} else {
			sb.WriteString(title + "\n")
			if len(metaParts) > 0 {
				sb.WriteString(strings.Join(metaParts, " · ") + "\n")
			}
			sb.WriteString("\n")
			if hook != "" {
				sb.WriteString("【开场钩子】\n" + hook + "\n\n")
			}
			if len(keyPoints) > 0 {
				sb.WriteString("【核心要点】\n")
				for i, kp := range keyPoints {
					if t := strings.TrimSpace(kp); t != "" {
						sb.WriteString(fmt.Sprintf("%d. %s\n", i+1, t))
					}
				}
				sb.WriteString("\n")
			}
			sb.WriteString("【AI 整理口播稿】\n" + cleanScript + "\n")
		}
		return sb.String(), ext, suffix, resolvedVariant, nil
	}

	suffix = "原声逐字稿"
	// Word-by-word timestamped verbatim export from Volcengine utterances[].words[] (#618).
	if format == "txt" && granularity == "word" {
		var wlines []string
		for _, seg := range segs {
			for _, w := range seg.Words {
				wt := strings.TrimSpace(w.Text)
				if wt == "" {
					continue
				}
				st := w.StartMs
				if st < 0 {
					st = 0
				}
				ed := w.EndMs
				if ed < st {
					ed = st
				}
				wlines = append(wlines, fmt.Sprintf("[%s --> %s] %s", formatTranscriptMillis(st), formatTranscriptMillis(ed), wt))
			}
		}
		if len(wlines) == 0 {
			return "", "", "", "", bad("当前逐字稿仅含分句时间轴，暂无逐字级时间戳；可先点击「重提」使用新版识别，或下载分句时间轴 / 纯文本")
		}
		return strings.Join(wlines, "\n") + "\n", ext, "逐字时间戳", resolvedVariant, nil
	}
	// Pure verbatim Volcengine/ASR text without added title, metadata, or timestamps.
	if format == "txt" && (rawOnly || !includeTimestamps) {
		textOut := rawText
		if textOut == "" && len(segs) > 0 {
			lines := make([]string, 0, len(segs))
			for _, seg := range segs {
				if t := strings.TrimSpace(seg.Text); t != "" {
					lines = append(lines, t)
				}
			}
			textOut = strings.Join(lines, "\n")
		}
		return textOut + "\n", ext, "原始逐字稿", resolvedVariant, nil
	}

	var bodyLines []string
	if includeTimestamps && len(segs) > 0 {
		for _, seg := range segs {
			txt := strings.TrimSpace(seg.Text)
			if txt == "" {
				continue
			}
			ts := formatTranscriptMMSS(seg.StartMs)
			if format == "md" {
				bodyLines = append(bodyLines, fmt.Sprintf("- **%s** %s", ts, txt))
			} else {
				bodyLines = append(bodyLines, fmt.Sprintf("[%s] %s", ts, txt))
			}
		}
	}
	var rawBody string
	if len(bodyLines) > 0 {
		rawBody = strings.Join(bodyLines, "\n")
	} else {
		rawBody = rawText
	}

	var sb strings.Builder
	if format == "md" {
		sb.WriteString("# " + title + "\n\n")
		if len(metaParts) > 0 {
			sb.WriteString("> 来源：" + strings.Join(metaParts, " · ") + "\n\n")
		}
		sb.WriteString("## 原声逐字稿\n\n" + rawBody + "\n")
	} else {
		sb.WriteString(title + "\n")
		if len(metaParts) > 0 {
			sb.WriteString(strings.Join(metaParts, " · ") + "\n")
		}
		sb.WriteString("\n" + rawBody + "\n")
	}
	return sb.String(), ext, suffix, resolvedVariant, nil
}

func (s *Server) viralTranscriptExport(_ http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		return nil, bad("缺少爆款条目 ID")
	}
	doc, err := s.DB.GetDoc(viralDocKind, id)
	if err != nil {
		return nil, notFound("爆款条目不存在")
	}
	it, ok := decodeViralItem(doc)
	if !ok {
		return nil, bad("爆款数据损坏")
	}
	var req struct {
		Format            string `json:"format"`
		Variant           string `json:"variant"`
		Granularity       string `json:"granularity"`
		IncludeTimestamps *bool  `json:"includeTimestamps"`
		RawOnly           bool   `json:"rawOnly"`
		Reveal            *bool  `json:"reveal"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}

	includeTS := true
	if req.IncludeTimestamps != nil {
		includeTS = *req.IncludeTimestamps
	}
	reveal := true
	if req.Reveal != nil {
		reveal = *req.Reveal
	}

	content, ext, suffix, resolvedVariant, err := buildTranscriptExportContent(
		it,
		strings.ToLower(strings.TrimSpace(req.Format)),
		strings.ToLower(strings.TrimSpace(req.Variant)),
		strings.ToLower(strings.TrimSpace(req.Granularity)),
		includeTS,
		req.RawOnly,
	)
	if err != nil {
		return nil, err
	}

	outDir := filepath.Join(settings.Get().WorksDir, "transcripts")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return nil, err
	}
	baseTitle := sanitizeName(firstNRunes(firstStr(it.Title, "视频口播稿"), 36))
	if baseTitle == "" || baseTitle == "untitled" {
		baseTitle = "视频口播稿"
	}
	filename := fmt.Sprintf("%s_%s.%s", baseTitle, suffix, ext)
	target := filepath.Join(outDir, filename)
	if err := os.WriteFile(target, []byte(content), 0o644); err != nil {
		return nil, err
	}
	revealed := false
	if reveal && s.Host != nil {
		if err := s.Host.OpenPath(target); err == nil {
			revealed = true
		}
	}
	s.trackViralFeature("viral_transcript_export", map[string]any{
		"platform": it.Platform,
		"format":   ext,
		"variant":  resolvedVariant,
	})
	return map[string]any{
		"ok":       true,
		"path":     target,
		"dir":      outDir,
		"filename": filename,
		"format":   ext,
		"variant":  resolvedVariant,
		"content":  content,
		"revealed": revealed,
	}, nil
}
