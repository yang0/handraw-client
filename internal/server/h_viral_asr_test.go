package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/secrets"
	"github.com/yang0/handraw-client/internal/viral"
)

func TestViralTranscriptSettingsNativeAndBYOK(t *testing.T) {
	s, cancel := setupTestServer(t, "")
	defer cancel()
	h := s.Handler()

	// 1. Default ASR settings
	rr := doReq(t, h, s.Token, "GET", "/api/settings/asr", nil)
	if rr.Code != 200 {
		t.Fatalf("GET /api/settings/asr failed: %d %s", rr.Code, rr.Body.String())
	}
	var stResp map[string]any
	_ = json.Unmarshal(rr.Body.Bytes(), &stResp)
	if stResp["mode"] != "site" || stResp["model"] != "doubao-asr-2.0" {
		t.Fatalf("unexpected default ASR settings: %+v", stResp)
	}

	// 2. Native subtitle fast path (free)
	itSub, err := s.saveViralItem(viral.Item{
		Platform:    viral.PlatformYouTube,
		ContentType: viral.ContentVideo,
		Title:       "带原生字幕的视频",
		RawText:     "简介文字\n\n【视频字幕】\n大家好，今天分享三个非常实用的创作方法，让你的视频完播率翻倍。",
		Metrics:     viral.Metrics{DurationSec: 120},
	})
	if err != nil {
		t.Fatal(err)
	}
	qRR := doReq(t, h, s.Token, "POST", "/api/viral/"+itSub.ID+"/transcript/quote", map[string]any{})
	if qRR.Code != 200 {
		t.Fatalf("quote native subtitle failed: %d %s", qRR.Code, qRR.Body.String())
	}
	var qSub map[string]any
	_ = json.Unmarshal(qRR.Body.Bytes(), &qSub)
	if qSub["free"] != true || qSub["source"] != "native_subtitle" {
		t.Fatalf("expected free native_subtitle quote, got %+v", qSub)
	}

	exRR := doReq(t, h, s.Token, "POST", "/api/viral/"+itSub.ID+"/transcript/extract", map[string]any{})
	if exRR.Code != 200 {
		t.Fatalf("extract native subtitle failed: %d %s", exRR.Code, exRR.Body.String())
	}
	var exSub struct {
		Transcript *viral.Transcript `json:"transcript"`
	}
	_ = json.Unmarshal(exRR.Body.Bytes(), &exSub)
	if exSub.Transcript == nil || !strings.Contains(exSub.Transcript.RawText, "三个非常实用的创作方法") {
		t.Fatalf("unexpected native transcript: %+v", exSub.Transcript)
	}

	// 3. BYOK Custom OpenAI-compatible ASR end-to-end
	fakeASR := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/audio/transcriptions" {
			http.Error(w, "wrong path", 404)
			return
		}
		if r.Header.Get("Authorization") != "Bearer sk-test-custom-asr" {
			http.Error(w, "unauthorized", 401)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"text": "这是一条通过自定义接口识别出来的视频号口播稿。",
			"duration": 18.4,
			"segments": [
				{"start": 0.0, "end": 5.2, "text": "这是一条通过自定义接口识别出来的"},
				{"start": 5.2, "end": 18.4, "text": "视频号口播稿。"}
			]
		}`))
	}))
	defer fakeASR.Close()

	saveRR := doReq(t, h, s.Token, "PUT", "/api/settings/asr", map[string]any{
		"mode":    "custom",
		"baseUrl": fakeASR.URL + "/v1",
		"model":   "FunAudioLLM/SenseVoiceSmall",
		"apiKey":  "sk-test-custom-asr",
		"autoPay": true,
	})
	if saveRR.Code != 200 {
		t.Fatalf("PUT /api/settings/asr failed: %d %s", saveRR.Code, saveRR.Body.String())
	}
	if strings.Contains(saveRR.Body.String(), "sk-test-custom-asr") {
		t.Fatalf("ASR API key must never be echoed in response")
	}

	// Create a tiny valid WAV file as item.VideoPath
	wavPath := filepath.Join(t.TempDir(), "voice.wav")
	wavHeader := []byte("RIFF\x24\x00\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00\x80\x3e\x00\x00\x00\x7d\x00\x00\x02\x00\x10\x00data\x00\x00\x00\x00")
	if err := os.WriteFile(wavPath, wavHeader, 0o644); err != nil {
		t.Fatal(err)
	}
	itVid, err := s.saveViralItem(viral.Item{
		Platform:    viral.PlatformWechatChannels,
		ContentType: viral.ContentVideo,
		Title:       "视频号实测",
		VideoPath:   wavPath,
	})
	if err != nil {
		t.Fatal(err)
	}

	ex2RR := doReq(t, h, s.Token, "POST", "/api/viral/"+itVid.ID+"/transcript/extract", map[string]any{})
	if ex2RR.Code != 200 {
		t.Fatalf("BYOK extract failed: %d %s", ex2RR.Code, ex2RR.Body.String())
	}
	var ex2 struct {
		Transcript *viral.Transcript `json:"transcript"`
	}
	_ = json.Unmarshal(ex2RR.Body.Bytes(), &ex2)
	if ex2.Transcript == nil || ex2.Transcript.Source != "byok_asr" || len(ex2.Transcript.Segments) != 2 {
		t.Fatalf("unexpected BYOK transcript: %+v", ex2.Transcript)
	}
	if ex2.Transcript.Segments[1].StartMs != 5200 {
		t.Fatalf("unexpected segment startMs: %+v", ex2.Transcript.Segments[1])
	}
}

func TestViralTranscriptExportFormats(t *testing.T) {
	s, cancel := setupTestServer(t, "")
	defer cancel()
	h := s.Handler()

	it, err := s.saveViralItem(viral.Item{
		Platform:    viral.PlatformYouTube,
		ContentType: viral.ContentVideo,
		Title:       "AI Agent 实战拆解",
		AuthorName:  "Alice",
		SourceURL:   "https://www.youtube.com/watch?v=demo123",
		Transcript: &viral.Transcript{
			Source:  "cloud_asr",
			RawText: "大家好，今天聊聊 Agent 工作流。第二步非常关键。",
			Segments: []viral.TranscriptSegment{
				{
					StartMs: 0,
					EndMs:   4250,
					Text:    "大家好，今天聊聊 Agent 工作流。",
					Words: []viral.TranscriptWord{
						{StartMs: 0, EndMs: 280, Text: "大"},
						{StartMs: 280, EndMs: 560, Text: "家"},
						{StartMs: 560, EndMs: 880, Text: "好"},
					},
				},
				{StartMs: 4250, EndMs: 9100, Text: "第二步非常关键。"},
			},
			CleanScript: "大家好，今天直接讲重点：\n\n1. 先跑通工作流闭环。",
			Hook:        "80% 的人卡在了第一步。",
			KeyPoints:   []string{"明确输入边界", "先跑通闭环"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. TXT with timestamps (raw)
	rrTxt := doReq(t, h, s.Token, "POST", "/api/viral/"+it.ID+"/transcript/export", map[string]any{
		"format":            "txt",
		"variant":           "raw",
		"includeTimestamps": true,
		"reveal":            false,
	})
	if rrTxt.Code != 200 {
		t.Fatalf("export txt failed: %d %s", rrTxt.Code, rrTxt.Body.String())
	}
	var resTxt struct {
		OK       bool   `json:"ok"`
		Path     string `json:"path"`
		Filename string `json:"filename"`
		Content  string `json:"content"`
	}
	_ = json.Unmarshal(rrTxt.Body.Bytes(), &resTxt)
	if !resTxt.OK || !strings.HasSuffix(resTxt.Filename, ".txt") || !strings.Contains(resTxt.Content, "[00:00] 大家好") {
		t.Fatalf("unexpected txt export response: %+v", resTxt)
	}
	if data, err := os.ReadFile(resTxt.Path); err != nil || !strings.Contains(string(data), "[00:04] 第二步非常关键。") {
		t.Fatalf("exported txt file mismatch: err=%v data=%q", err, string(data))
	}

	// 2. Markdown (clean AI polish)
	rrMd := doReq(t, h, s.Token, "POST", "/api/viral/"+it.ID+"/transcript/export", map[string]any{
		"format":  "md",
		"variant": "clean",
		"reveal":  false,
	})
	if rrMd.Code != 200 {
		t.Fatalf("export md failed: %d %s", rrMd.Code, rrMd.Body.String())
	}
	var resMd struct {
		Filename string `json:"filename"`
		Content  string `json:"content"`
	}
	_ = json.Unmarshal(rrMd.Body.Bytes(), &resMd)
	if !strings.HasSuffix(resMd.Filename, ".md") || !strings.Contains(resMd.Content, "## 开场钩子") || !strings.Contains(resMd.Content, "- 明确输入边界") {
		t.Fatalf("unexpected md export: %+v", resMd)
	}

	// 3. SRT subtitles
	rrSrt := doReq(t, h, s.Token, "POST", "/api/viral/"+it.ID+"/transcript/export", map[string]any{
		"format": "srt",
		"reveal": false,
	})
	if rrSrt.Code != 200 {
		t.Fatalf("export srt failed: %d %s", rrSrt.Code, rrSrt.Body.String())
	}
	var resSrt struct {
		Filename string `json:"filename"`
		Content  string `json:"content"`
	}
	_ = json.Unmarshal(rrSrt.Body.Bytes(), &resSrt)
	if !strings.HasSuffix(resSrt.Filename, ".srt") || !strings.Contains(resSrt.Content, "00:00:00,000 --> 00:00:04,250") || !strings.Contains(resSrt.Content, "2\n00:00:04,250 --> 00:00:09,100") {
		t.Fatalf("unexpected srt export: %+v", resSrt)
	}

	// 4. Native subtitle fallback without Transcript struct, and SRT rejected cleanly when no segments exist
	itNative, err := s.saveViralItem(viral.Item{
		Platform:    viral.PlatformYouTube,
		ContentType: viral.ContentVideo,
		Title:       "仅含原生字幕",
		RawText:     "简介\n\n【视频字幕】\n这是直接从视频字幕段落读取的完整逐字稿内容。",
	})
	if err != nil {
		t.Fatal(err)
	}
	rrFallback := doReq(t, h, s.Token, "POST", "/api/viral/"+itNative.ID+"/transcript/export", map[string]any{
		"format":  "txt",
		"variant": "raw",
		"reveal":  false,
	})
	if rrFallback.Code != 200 || !strings.Contains(rrFallback.Body.String(), "完整逐字稿内容") {
		t.Fatalf("expected native subtitle export fallback, got %d %s", rrFallback.Code, rrFallback.Body.String())
	}
	rrNoSrt := doReq(t, h, s.Token, "POST", "/api/viral/"+itNative.ID+"/transcript/export", map[string]any{
		"format": "srt",
		"reveal": false,
	})
	if rrNoSrt.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for SRT without segments, got %d %s", rrNoSrt.Code, rrNoSrt.Body.String())
	}

	// 5. Pure verbatim raw TXT (no title/metadata/timestamp prefix) & raw JSON with segments
	rrPureRaw := doReq(t, h, s.Token, "POST", "/api/viral/"+it.ID+"/transcript/export", map[string]any{
		"format":            "txt",
		"variant":           "raw",
		"includeTimestamps": false,
		"rawOnly":           true,
		"reveal":            false,
	})
	if rrPureRaw.Code != 200 {
		t.Fatalf("pure raw txt failed: %d %s", rrPureRaw.Code, rrPureRaw.Body.String())
	}
	var resPureRaw struct {
		Content string `json:"content"`
	}
	_ = json.Unmarshal(rrPureRaw.Body.Bytes(), &resPureRaw)
	if resPureRaw.Content != "大家好，今天聊聊 Agent 工作流。第二步非常关键。\n" {
		t.Fatalf("expected exact Volcengine rawText without headers, got %q", resPureRaw.Content)
	}

	rrJSON := doReq(t, h, s.Token, "POST", "/api/viral/"+it.ID+"/transcript/export", map[string]any{
		"format": "json",
		"reveal": false,
	})
	if rrJSON.Code != 200 {
		t.Fatalf("export json failed: %d %s", rrJSON.Code, rrJSON.Body.String())
	}
	var resJSON struct {
		Filename string `json:"filename"`
		Content  string `json:"content"`
	}
	_ = json.Unmarshal(rrJSON.Body.Bytes(), &resJSON)
	if !strings.HasSuffix(resJSON.Filename, ".json") || !strings.Contains(resJSON.Content, `"rawText": "大家好，今天聊聊 Agent 工作流。第二步非常关键。"`) || !strings.Contains(resJSON.Content, `"startMs": 4250`) || !strings.Contains(resJSON.Content, `"words"`) {
		t.Fatalf("unexpected json export: %+v", resJSON)
	}

	// 6. Word-level timestamp TXT export
	rrWord := doReq(t, h, s.Token, "POST", "/api/viral/"+it.ID+"/transcript/export", map[string]any{
		"format":      "txt",
		"variant":     "raw",
		"granularity": "word",
		"reveal":      false,
	})
	if rrWord.Code != 200 {
		t.Fatalf("word-level txt export failed: %d %s", rrWord.Code, rrWord.Body.String())
	}
	var resWord struct {
		Filename string `json:"filename"`
		Content  string `json:"content"`
	}
	_ = json.Unmarshal(rrWord.Body.Bytes(), &resWord)
	if !strings.Contains(resWord.Content, "[00:00.000 --> 00:00.280] 大") || !strings.Contains(resWord.Content, "[00:00.560 --> 00:00.880] 好") {
		t.Fatalf("unexpected word-level txt export: %+v", resWord)
	}

	// Reject word-level export cleanly when only sentence-level timestamps exist
	itSentenceOnly, err := s.saveViralItem(viral.Item{
		Platform:    viral.PlatformYouTube,
		ContentType: viral.ContentVideo,
		Title:       "仅句级时间戳",
		Transcript: &viral.Transcript{
			Source:   "cloud_asr",
			RawText:  "仅句级文本。",
			Segments: []viral.TranscriptSegment{{StartMs: 0, EndMs: 1200, Text: "仅句级文本。"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	rrNoWord := doReq(t, h, s.Token, "POST", "/api/viral/"+itSentenceOnly.ID+"/transcript/export", map[string]any{
		"format":      "txt",
		"variant":     "raw",
		"granularity": "word",
		"reveal":      false,
	})
	if rrNoWord.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when words missing, got %d %s", rrNoWord.Code, rrNoWord.Body.String())
	}
}

func TestCloudASRRetryOn524PreservesIdempotencyKey(t *testing.T) {
	var attempts atomic.Int32
	var firstKey, secondKey string

	mockSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/audio/transcribe" {
			http.NotFound(w, r)
			return
		}
		n := attempts.Add(1)
		k := r.Header.Get("Idempotency-Key")
		if n == 1 {
			firstKey = k
			w.WriteHeader(524)
			_, _ = w.Write([]byte("error code: 524"))
			return
		}
		secondKey = k
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"ok": true,
			"requestId": "asr_retry_ok",
			"model": "doubao-asr-2.0",
			"audioSha256": "abc123",
			"durationMs": 12000,
			"durationSec": 12.0,
			"text": "超长视频重连后成功获取完整逐字稿。",
			"segments": [{"startMs": 0, "endMs": 4000, "text": "超长视频重连后成功获取完整逐字稿。"}],
			"billing": {"mode": "free_replay", "chargedMicros": 0}
		}`))
	}))
	defer mockSite.Close()

	origToken, origErr := secrets.Get(secrets.SiteToken)
	t.Cleanup(func() {
		if origErr == nil && origToken != "" {
			_ = secrets.Set(secrets.SiteToken, origToken)
		} else {
			_ = secrets.Delete(secrets.SiteToken)
		}
	})
	_ = secrets.Set(secrets.SiteToken, "hwt_test_token")

	s, cancel := setupTestServer(t, mockSite.URL)
	defer cancel()
	h := s.Handler()

	wavPath := filepath.Join(t.TempDir(), "long.wav")
	wavHeader := []byte("RIFF\x24\x00\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00\x80\x3e\x00\x00\x00\x7d\x00\x00\x02\x00\x10\x00data\x00\x00\x00\x00")
	if err := os.WriteFile(wavPath, wavHeader, 0o644); err != nil {
		t.Fatal(err)
	}
	it, err := s.saveViralItem(viral.Item{
		Platform:    viral.PlatformYouTube,
		ContentType: viral.ContentVideo,
		Title:       "长视频测试",
		VideoPath:   wavPath,
	})
	if err != nil {
		t.Fatal(err)
	}

	rr := doReq(t, h, s.Token, "POST", "/api/viral/"+it.ID+"/transcript/extract", map[string]any{
		"idempotencyKey": "fixed-idem-524",
	})
	if rr.Code != 200 {
		t.Fatalf("expected 524 retry to succeed, got %d %s", rr.Code, rr.Body.String())
	}
	if attempts.Load() != 2 {
		t.Fatalf("expected 2 attempts, got %d", attempts.Load())
	}
	if firstKey != "fixed-idem-524" || secondKey != "fixed-idem-524" {
		t.Fatalf("expected identical Idempotency-Key across retry, got %q and %q", firstKey, secondKey)
	}
	if !strings.Contains(rr.Body.String(), "超长视频重连后成功获取完整逐字稿") {
		t.Fatalf("unexpected body: %s", rr.Body.String())
	}

	// 4xx error must NOT retry
	var badAttempts atomic.Int32
	mock402 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/audio/transcribe" {
			http.NotFound(w, r)
			return
		}
		badAttempts.Add(1)
		w.WriteHeader(http.StatusPaymentRequired)
		_, _ = w.Write([]byte(`{"error":{"code":"insufficient_balance","message":"余额不足"}}`))
	}))
	defer mock402.Close()

	s2, cancel2 := setupTestServer(t, mock402.URL)
	defer cancel2()
	it2, err := s2.saveViralItem(viral.Item{
		Platform:    viral.PlatformYouTube,
		ContentType: viral.ContentVideo,
		Title:       "402不重试",
		VideoPath:   wavPath,
	})
	if err != nil {
		t.Fatal(err)
	}
	rr2 := doReq(t, s2.Handler(), s2.Token, "POST", "/api/viral/"+it2.ID+"/transcript/extract", map[string]any{})
	if rr2.Code != http.StatusPaymentRequired {
		t.Fatalf("expected 402, got %d %s", rr2.Code, rr2.Body.String())
	}
	if badAttempts.Load() != 1 {
		t.Fatalf("402 must not retry, got %d attempts", badAttempts.Load())
	}
}

func TestViralTranscriptAsyncJobAndStatus(t *testing.T) {
	var pollCount atomic.Int32
	inFlightObserved := make(chan struct{})
	var sawStatusDuringPoll atomic.Bool

	mockSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/audio/transcribe/jobs":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true,"jobId":"asr_async_job_1","status":"processing","stage":"transcribing","elapsedSec":0.1}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/audio/transcribe/jobs/asr_async_job_1":
			n := pollCount.Add(1)
			w.Header().Set("Content-Type", "application/json")
			if n == 1 {
				select {
				case <-inFlightObserved:
				default:
					close(inFlightObserved)
				}
				_, _ = w.Write([]byte(`{"ok":true,"jobId":"asr_async_job_1","status":"processing","stage":"transcribing","elapsedSec":1.6}`))
				return
			}
			_, _ = w.Write([]byte(`{
				"ok":true,
				"jobId":"asr_async_job_1",
				"status":"completed",
				"stage":"completed",
				"elapsedSec":3.2,
				"result":{
					"ok":true,
					"requestId":"asr_async_job_1",
					"model":"doubao-asr-2.0",
					"durationSec":9.5,
					"text":"异步转写链路成功避开网关超时。",
					"segments":[{"startMs":0,"endMs":9500,"text":"异步转写链路成功避开网关超时。"}],
					"billing":{"mode":"full","modeLabel":"原价直连","chargedMicros":2111}
				}
			}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockSite.Close()

	s, cancel := setupTestServer(t, mockSite.URL)
	defer cancel()
	origToken, origErr := secrets.Get(secrets.SiteToken)
	t.Cleanup(func() {
		if origErr == nil && origToken != "" {
			_ = secrets.Set(secrets.SiteToken, origToken)
		} else {
			_ = secrets.Delete(secrets.SiteToken)
		}
	})
	_ = secrets.Set(secrets.SiteToken, "hwt_test_async_token")
	h := s.Handler()

	wavPath := filepath.Join(t.TempDir(), "async.wav")
	wavHeader := []byte("RIFF\x24\x00\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00\x80\x3e\x00\x00\x00\x7d\x00\x00\x02\x00\x10\x00data\x00\x00\x00\x00")
	if err := os.WriteFile(wavPath, wavHeader, 0o644); err != nil {
		t.Fatal(err)
	}
	it, err := s.saveViralItem(viral.Item{
		Platform:    viral.PlatformWechatChannels,
		ContentType: viral.ContentVideo,
		Title:       "异步轮询实测",
		VideoPath:   wavPath,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Poll local transcript status while extract is waiting on the first remote poll
	go func() {
		select {
		case <-inFlightObserved:
		case <-time.After(4 * time.Second):
			return
		}
		stRR := doReq(t, h, s.Token, "GET", "/api/viral/"+it.ID+"/transcript/status", nil)
		if stRR.Code == 200 {
			var st map[string]any
			if json.Unmarshal(stRR.Body.Bytes(), &st) == nil {
				if st["active"] == true && st["stage"] == "transcribing" {
					if idx, ok := st["stepIndex"].(float64); ok && idx == 1 {
						sawStatusDuringPoll.Store(true)
					}
				}
			}
		}
	}()

	rr := doReq(t, h, s.Token, "POST", "/api/viral/"+it.ID+"/transcript/extract", map[string]any{})
	if rr.Code != 200 {
		t.Fatalf("async extract failed: %d %s", rr.Code, rr.Body.String())
	}
	if !sawStatusDuringPoll.Load() {
		t.Fatalf("expected GET /transcript/status to report active stepIndex=1 transcribing during poll")
	}
	if !strings.Contains(rr.Body.String(), "异步转写链路成功避开网关超时") {
		t.Fatalf("unexpected async extract body: %s", rr.Body.String())
	}
	if pollCount.Load() < 2 {
		t.Fatalf("expected >= 2 job status polls, got %d", pollCount.Load())
	}

	// After completion, status must report active=false & hasTranscript=true
	stDoneRR := doReq(t, h, s.Token, "GET", "/api/viral/"+it.ID+"/transcript/status", nil)
	if stDoneRR.Code != 200 {
		t.Fatalf("GET final status failed: %d %s", stDoneRR.Code, stDoneRR.Body.String())
	}
	var stDone map[string]any
	_ = json.Unmarshal(stDoneRR.Body.Bytes(), &stDone)
	if stDone["active"] != false || stDone["hasTranscript"] != true || stDone["stage"] != "completed" {
		t.Fatalf("unexpected final status: %+v", stDone)
	}
}

func TestViralASRSignedOutReturnsLoginRequired(t *testing.T) {
	origToken, origErr := secrets.Get(secrets.SiteToken)
	t.Cleanup(func() {
		if origErr == nil && origToken != "" {
			_ = secrets.Set(secrets.SiteToken, origToken)
		} else {
			_ = secrets.Delete(secrets.SiteToken)
		}
	})
	_ = secrets.Delete(secrets.SiteToken)

	s, cancel := setupTestServer(t, "http://127.0.0.1:1")
	defer cancel()
	h := s.Handler()

	wavPath := filepath.Join(t.TempDir(), "signedout.wav")
	wavHeader := []byte("RIFF\x24\x00\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00\x80\x3e\x00\x00\x00\x7d\x00\x00\x02\x00\x10\x00data\x00\x00\x00\x00")
	if err := os.WriteFile(wavPath, wavHeader, 0o644); err != nil {
		t.Fatal(err)
	}
	it, err := s.saveViralItem(viral.Item{
		Platform:    viral.PlatformWechatChannels,
		ContentType: viral.ContentVideo,
		Title:       "未登录音频转写",
		VideoPath:   wavPath,
	})
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name   string
		method string
		path   string
		body   any
	}{
		{"audio_history", http.MethodGet, "/api/viral/audio/history", nil},
		{"transcript_quote", http.MethodPost, "/api/viral/" + it.ID + "/transcript/quote", map[string]any{}},
		{"transcript_extract", http.MethodPost, "/api/viral/" + it.ID + "/transcript/extract", map[string]any{}},
	}
	for _, tc := range cases {
		rr := doReq(t, h, s.Token, tc.method, tc.path, tc.body)
		if rr.Code != http.StatusUnauthorized {
			t.Fatalf("%s expected HTTP 401, got %d: %s", tc.name, rr.Code, rr.Body.String())
		}
		var payload map[string]any
		if err := json.Unmarshal(rr.Body.Bytes(), &payload); err != nil {
			t.Fatalf("%s invalid json: %v (%s)", tc.name, err, rr.Body.String())
		}
		if payload["code"] != "login_required" {
			t.Fatalf("%s expected code=login_required, got %+v", tc.name, payload)
		}
	}
}
