package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
