package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yang0/handraw-client/internal/jobs"
	"github.com/yang0/handraw-client/internal/store"
)

func TestImageRetryOptionsPromptModelAndRedraw(t *testing.T) {
	webSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/api/economy/public-models"):
			_, _ = w.Write([]byte(`{"specifications":[{"id":"spec-gemini-1k","model":"gemini-3-pro-image-preview","resolution":"1k","quality":"standard","enabled":true,"verified":true}]}`))
		default:
			_, _ = w.Write([]byte(`{"ok":true}`))
		}
	}))
	defer webSrv.Close()

	srv, _ := setupTestServer(t, webSrv.URL)
	runID := "run_retry_opts_597"

	spec1 := jobs.Spec{
		ModelRef:   "site:gpt-image-2.6",
		Prompt:     "原始触发审核的提示词",
		Ratio:      "3:4",
		Resolution: "1k",
		Quality:    "standard",
		RemoteURL:  "https://example.com/old.png",
		SiteBody: map[string]any{
			"model":  "gpt-image-2.6",
			"specId": "spec-old-gpt",
			"prompt": "原始触发审核的提示词",
			"theme":  "水乡早茶",
		},
	}
	meta1, _ := json.Marshal(spec1)

	spec2 := jobs.Spec{
		ModelRef:  "site:gpt-image-2.6",
		Prompt:    "纯下载失败恢复测试",
		RemoteURL: "https://example.com/already-generated.png",
	}
	meta2, _ := json.Marshal(spec2)

	spec3 := jobs.Spec{
		ModelRef:  "site:gpt-image-2.6",
		Prompt:    "已完成的图",
		RemoteURL: "https://example.com/done.png",
	}
	meta3, _ := json.Marshal(spec3)

	run := store.Run{
		ID:     runID,
		Title:  "画布单图重试测试",
		Mode:   "canvas",
		Status: "failed",
	}
	if err := srv.DB.InsertRun(&run, []store.Image{
		{
			ID:     "im_fail_edit",
			RunID:  runID,
			Idx:    0,
			Theme:  "水乡早茶",
			Prompt: "原始触发审核的提示词",
			Status: "failed",
			Error:  "safety_policy: 提示词违反 GPT 规则",
			Meta:   meta1,
		},
		{
			ID:     "im_fail_dl",
			RunID:  runID,
			Idx:    1,
			Prompt: "纯下载失败恢复测试",
			Status: "failed",
			Error:  "download timeout",
			Meta:   meta2,
		},
		{
			ID:     "im_done",
			RunID:  runID,
			Idx:    2,
			Prompt: "已完成的图",
			Status: "done",
			Meta:   meta3,
		},
	}); err != nil {
		t.Fatalf("InsertRun: %v", err)
	}

	// 1. Failed image with edited prompt + switched site model -> updates prompt, sets promptFromSkill=true,
	//    updates model & specId, clears old RemoteURL.
	rec1 := doReq(t, srv.Handler(), srv.Token, http.MethodPost, "/api/images/im_fail_edit/retry", map[string]any{
		"prompt":   "温和手绘水乡早茶插画，青砖白墙，暖阳慢生活",
		"modelRef": "site:gemini-3-pro-image-preview",
	})
	if rec1.Code != http.StatusOK {
		t.Fatalf("expected 200 for edited retry, got %d %s", rec1.Code, rec1.Body.String())
	}
	got1, err := srv.DB.GetImage("im_fail_edit")
	if err != nil {
		t.Fatalf("GetImage im_fail_edit: %v", err)
	}
	if got1.Status != "queued" || got1.Error != "" {
		t.Fatalf("expected queued & cleared error, got status=%q err=%q", got1.Status, got1.Error)
	}
	if got1.Prompt != "温和手绘水乡早茶插画，青砖白墙，暖阳慢生活" {
		t.Fatalf("expected updated prompt, got %q", got1.Prompt)
	}
	var after1 jobs.Spec
	if err := json.Unmarshal(got1.Meta, &after1); err != nil {
		t.Fatalf("unmarshal meta1: %v", err)
	}
	if after1.ModelRef != "site:gemini-3-pro-image-preview" {
		t.Fatalf("expected switched modelRef, got %q", after1.ModelRef)
	}
	if after1.RemoteURL != "" {
		t.Fatalf("expected RemoteURL cleared when prompt/model changed, got %q", after1.RemoteURL)
	}
	if pfs, _ := after1.SiteBody["promptFromSkill"].(bool); !pfs {
		t.Fatalf("expected SiteBody.promptFromSkill=true on prompt edit, got %#v", after1.SiteBody)
	}
	if after1.SiteBody["model"] != "gemini-3-pro-image-preview" {
		t.Fatalf("expected SiteBody.model switched, got %#v", after1.SiteBody["model"])
	}
	if after1.SiteBody["specId"] != "spec-gemini-1k" {
		t.Fatalf("expected SiteBody.specId refreshed to spec-gemini-1k, got %#v", after1.SiteBody["specId"])
	}

	// 2. Plain empty-body retry keeps RemoteURL intact for download-only recovery (#311).
	rec2 := doReq(t, srv.Handler(), srv.Token, http.MethodPost, "/api/images/im_fail_dl/retry", nil)
	if rec2.Code != http.StatusOK {
		t.Fatalf("expected 200 for plain empty retry, got %d %s", rec2.Code, rec2.Body.String())
	}
	got2, _ := srv.DB.GetImage("im_fail_dl")
	var after2 jobs.Spec
	_ = json.Unmarshal(got2.Meta, &after2)
	if after2.RemoteURL != "https://example.com/already-generated.png" {
		t.Fatalf("expected plain retry to keep RemoteURL for idempotent download recovery, got %q", after2.RemoteURL)
	}

	// 3. Done image rejects retry without allowRedraw, accepts with allowRedraw=true.
	rec3Reject := doReq(t, srv.Handler(), srv.Token, http.MethodPost, "/api/images/im_done/retry", map[string]any{
		"prompt": "微调后的提示词",
	})
	if rec3Reject.Code == http.StatusOK {
		t.Fatalf("expected done image without allowRedraw to be rejected")
	}
	rec3Ok := doReq(t, srv.Handler(), srv.Token, http.MethodPost, "/api/images/im_done/retry", map[string]any{
		"prompt":      "微调后的提示词",
		"allowRedraw": true,
	})
	if rec3Ok.Code != http.StatusOK {
		t.Fatalf("expected allowRedraw=true on done image to succeed, got %d %s", rec3Ok.Code, rec3Ok.Body.String())
	}
	got3, _ := srv.DB.GetImage("im_done")
	var after3 jobs.Spec
	_ = json.Unmarshal(got3.Meta, &after3)
	if got3.Status != "queued" || after3.RemoteURL != "" || got3.Prompt != "微调后的提示词" {
		t.Fatalf("unexpected redraw state: status=%q remoteURL=%q prompt=%q", got3.Status, after3.RemoteURL, got3.Prompt)
	}
}
