package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yang0/handraw-client/internal/settings"
)

func TestCanvasArchitectFillAndTwoStageRouter(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")

	var mode atomic.Int32
	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/chat/completions") {
			http.NotFound(w, r)
			return
		}
		var reply string
		switch mode.Load() {
		case 1:
			// Weak LLM returns: 1 extra character, 1 fewer page, 1 invalid layout code, and a "封面：" prefix.
			reply = `{
				"title": "新婚第七天的称呼",
				"characters": [
					{"name": "新娘", "appearance": "26岁短发温柔女生，穿奶油白针织开衫"},
					{"name": "新郎", "appearance": "27岁细框眼镜男生，穿驼色宽松卫衣"},
					{"name": "多余路人", "appearance": "应当被裁掉"}
				],
				"pages": [
					{"topic": "封面：清晨早餐桌上的微妙停顿", "copy": "结婚第7天还是叫名字", "layout": "INVALID-999"},
					{"topic": "出门前递围巾差点喊出口", "copy": "话到嘴边又咽回去", "layout": "IG-007"}
				],
				"copyRequirement": "温暖治愈口吻，结尾问大家婚后多久改口"
			}`
		case 2:
			// Truncated/invalid JSON from a weak model -> graceful degraded fallback.
			reply = `{"title": "残缺JSON`
		case 3:
			// Stage-1 intent router response for two-stage test.
			reply = `{"presetId":"role_series","topic":"结婚第7天","characterCount":2,"pageCount":4,"portraitView":"four_view","ratio":"3:4","includeCopy":true,"platform":"xiaohongshu","styleCount":3}`
			mode.Store(1)
		default:
			reply = `{}`
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": reply}}},
		})
	}))
	t.Cleanup(mockLLM.Close)

	if _, err := settings.Update(func(st *settings.Settings) error {
		st.Providers = append(st.Providers, settings.Provider{
			ID:      "mockfill",
			Name:    "MockFill",
			Kind:    "openai",
			Purpose: "text",
			BaseURL: mockLLM.URL + "/v1",
			Enabled: true,
			Models:  []settings.Model{{ID: "weak-txt", Label: "Weak Txt", Kind: "text"}},
		})
		return nil
	}); err != nil {
		t.Fatalf("settings update: %v", err)
	}
	h := srv.Handler()

	// 1. Slot-fill normalizes character count (3->2), pads missing pages (2->4), strips "封面：", replaces invalid layout.
	mode.Store(1)
	rr1 := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/architect/fill", map[string]any{
		"presetId":       "role_series",
		"topic":          "结婚第7天",
		"characterCount": 2,
		"pageCount":      4,
		"ratio":          "3:4",
		"platform":       "xiaohongshu",
		"modelRef":       "mockfill:weak-txt",
	})
	if rr1.Code != http.StatusOK {
		t.Fatalf("fill status=%d body=%s", rr1.Code, rr1.Body.String())
	}
	var out1 struct {
		OK       bool                 `json:"ok"`
		Degraded bool                 `json:"degraded"`
		Fill     canvasSlotFillResult `json:"fill"`
	}
	if err := json.Unmarshal(rr1.Body.Bytes(), &out1); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !out1.OK || out1.Degraded {
		t.Fatalf("expected ok non-degraded, got %+v", out1)
	}
	if len(out1.Fill.Characters) != 2 || out1.Fill.Characters[0].Name != "新娘" || out1.Fill.Characters[1].Name != "新郎" {
		t.Fatalf("expected 2 trimmed characters, got %+v", out1.Fill.Characters)
	}
	if len(out1.Fill.Pages) != 4 {
		t.Fatalf("expected 4 padded pages, got %d", len(out1.Fill.Pages))
	}
	if strings.HasPrefix(out1.Fill.Pages[0].Topic, "封面：") {
		t.Fatalf("expected 封面： prefix stripped, got %q", out1.Fill.Pages[0].Topic)
	}
	if out1.Fill.Pages[0].Layout == "INVALID-999" || out1.Fill.Pages[0].Layout == "" {
		t.Fatalf("expected invalid layout replaced with safe fallback, got %q", out1.Fill.Pages[0].Layout)
	}
	if out1.Fill.Pages[1].Layout != "IG-007" {
		t.Fatalf("expected valid layout preserved, got %q", out1.Fill.Pages[1].Layout)
	}

	// 2. Truncated JSON degrades gracefully with exact-length editable fallback.
	mode.Store(2)
	rr2 := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/architect/fill", map[string]any{
		"presetId":       "sticker_pack",
		"topic":          "打工人橘猫",
		"characterCount": 1,
		"pageCount":      6,
		"modelRef":       "mockfill:weak-txt",
	})
	if rr2.Code != http.StatusOK {
		t.Fatalf("degraded fill status=%d body=%s", rr2.Code, rr2.Body.String())
	}
	var out2 struct {
		OK       bool                 `json:"ok"`
		Degraded bool                 `json:"degraded"`
		Fill     canvasSlotFillResult `json:"fill"`
	}
	_ = json.Unmarshal(rr2.Body.Bytes(), &out2)
	if !out2.OK || !out2.Degraded || len(out2.Fill.Characters) != 1 || len(out2.Fill.Pages) != 6 {
		t.Fatalf("unexpected degraded fallback: %+v", out2)
	}

	// 3. Two-stage router on /api/canvas/architect when usePresetRouter=true.
	mode.Store(3)
	rr3 := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/architect", map[string]any{
		"modelRef":        "mockfill:weak-txt",
		"usePresetRouter": true,
		"messages":        []map[string]any{{"role": "user", "content": "画一套情侣结婚第7天4页四视图小红书"}},
	})
	if rr3.Code != http.StatusOK {
		t.Fatalf("router status=%d body=%s", rr3.Code, rr3.Body.String())
	}
	var out3 map[string]any
	_ = json.Unmarshal(rr3.Body.Bytes(), &out3)
	rp, _ := out3["routedPreset"].(map[string]any)
	if out3["source"] != "preset_router" || rp == nil || rp["presetId"] != "role_series" {
		t.Fatalf("expected routedPreset role_series, got %+v", out3)
	}
}
