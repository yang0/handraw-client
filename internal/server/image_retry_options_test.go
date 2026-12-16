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

	// 1. Failed locally-composed image (promptFromSkill=true) with edited prompt + switched site model ->
	//    updates prompt, keeps promptFromSkill=true, updates model & specId, clears old RemoteURL.
	spec1 := jobs.Spec{
		ModelRef:   "site:gpt-image-2.6",
		Prompt:     "原始触发审核的完整拼接提示词",
		Ratio:      "3:4",
		Resolution: "1k",
		Quality:    "standard",
		RemoteURL:  "https://example.com/old.png",
		SiteBody: map[string]any{
			"model":           "gpt-image-2.6",
			"specId":          "spec-old-gpt",
			"prompt":          "原始触发审核的完整拼接提示词",
			"theme":           "水乡早茶",
			"promptFromSkill": true,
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

	// 4. Cloud-composed protected style/layout image (promptFromSkill unset, style1+layout set):
	//    editing theme keeps promptFromSkill unset so handraw-web still composes style1+layout,
	//    updates both SiteBody.theme & im.Theme, and blocks switching to a non-site provider.
	spec4 := jobs.Spec{
		ModelRef:  "site:gpt-image-2.6",
		Prompt:    "清晨六点的北京胡同早点铺",
		RemoteURL: "https://example.com/protected.png",
		SiteBody: map[string]any{
			"model":  "gpt-image-2.6",
			"style1": "EX-012",
			"layout": "SC-008",
			"theme":  "清晨六点的北京胡同早点铺",
			"prompt": "清晨六点的北京胡同早点铺",
		},
	}
	meta4, _ := json.Marshal(spec4)
	run4 := store.Run{ID: "run_retry_cloud_597", Title: "云端拼装单图重绘", Mode: "canvas", Status: "done"}
	if err := srv.DB.InsertRun(&run4, []store.Image{{
		ID:     "im_cloud_prot",
		RunID:  run4.ID,
		Idx:    0,
		Theme:  "清晨六点的北京胡同早点铺",
		Prompt: "清晨六点的北京胡同早点铺",
		Status: "done",
		Meta:   meta4,
	}}); err != nil {
		t.Fatalf("InsertRun cloud: %v", err)
	}
	rec4BadProv := doReq(t, srv.Handler(), srv.Token, http.MethodPost, "/api/images/im_cloud_prot/retry", map[string]any{
		"prompt":      "改后的胡同早点主题",
		"modelRef":    "custom_prov:dall-e-3",
		"allowRedraw": true,
	})
	if rec4BadProv.Code == http.StatusOK {
		t.Fatalf("expected non-site model override on cloud-composed protected image to be rejected")
	}
	rec4Ok := doReq(t, srv.Handler(), srv.Token, http.MethodPost, "/api/images/im_cloud_prot/retry", map[string]any{
		"prompt":      "改后的胡同早点主题，热气腾腾的豆汁焦圈",
		"allowRedraw": true,
	})
	if rec4Ok.Code != http.StatusOK {
		t.Fatalf("expected cloud-composed redraw 200, got %d %s", rec4Ok.Code, rec4Ok.Body.String())
	}
	got4, _ := srv.DB.GetImage("im_cloud_prot")
	var after4 jobs.Spec
	_ = json.Unmarshal(got4.Meta, &after4)
	if got4.Theme != "改后的胡同早点主题，热气腾腾的豆汁焦圈" || got4.Prompt != "改后的胡同早点主题，热气腾腾的豆汁焦圈" {
		t.Fatalf("expected updated theme & prompt, got theme=%q prompt=%q", got4.Theme, got4.Prompt)
	}
	if pfs, _ := after4.SiteBody["promptFromSkill"].(bool); pfs {
		t.Fatalf("cloud-composed retry must NOT set promptFromSkill=true (would drop style1/layout), got %#v", after4.SiteBody)
	}
	if after4.SiteBody["style1"] != "EX-012" || after4.SiteBody["layout"] != "SC-008" || after4.SiteBody["theme"] != "改后的胡同早点主题，热气腾腾的豆汁焦圈" {
		t.Fatalf("cloud-composed SiteBody drifted: %#v", after4.SiteBody)
	}
	if after4.RemoteURL != "" {
		t.Fatalf("expected RemoteURL cleared on redraw, got %q", after4.RemoteURL)
	}
}
