package jobs

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/secrets"
	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/site"
	"github.com/yang0/handraw-client/internal/store"
)

func TestRunSiteSendsRefSpecsAndTieredInputFidelity(t *testing.T) {
	const tinyPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="
	pngBytes, _ := base64.StdEncoding.DecodeString(tinyPNG)

	cases := []struct {
		name          string
		inputFidelity string
		refSpec       SiteRefSpec
		wantFidelity  string
		wantRole      string
		wantLabel     string
		wantSource    string
	}{
		{
			name:          "high_fidelity_character_ref",
			inputFidelity: "high",
			refSpec: SiteRefSpec{
				Role:     "角色长相",
				Note:     "齐肩黑发穿米白风衣",
				Label:    "林晚",
				Source:   "asset",
				Fidelity: "high",
			},
			wantFidelity: "high",
			wantRole:     "角色长相",
			wantLabel:    "林晚",
			wantSource:   "asset",
		},
		{
			name:          "low_fidelity_cover_anchor",
			inputFidelity: "low",
			refSpec: SiteRefSpec{
				Role:     "首图版式与画风锚点",
				Note:     "仅继承配色与版式节奏",
				Label:    "P1 首图样片",
				Source:   "cover_anchor",
				Fidelity: "low",
			},
			wantFidelity: "low",
			wantRole:     "首图版式与画风锚点",
			wantLabel:    "P1 首图样片",
			wantSource:   "cover_anchor",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var capturedBody map[string]any
			var siteSrv *httptest.Server
			siteSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/studio/uploads":
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"ok":true,"url":"/uploads/ref_` + tc.name + `.png"}`))
				case "/api/studio/generate":
					_ = json.NewDecoder(r.Body).Decode(&capturedBody)
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"id":"task_` + tc.name + `","status":"succeeded","images":["` + siteSrv.URL + `/img/out.png"]}`))
				case "/img/out.png":
					w.Header().Set("Content-Type", "image/png")
					_, _ = w.Write(pngBytes)
				default:
					w.WriteHeader(404)
				}
			}))
			defer siteSrv.Close()

			t.Setenv("HANDRAW_SECRETS", "memory")
			t.Setenv("HANDRAW_HOME", t.TempDir())
			t.Cleanup(func() { _ = secrets.Delete(secrets.SiteToken) })
			_ = secrets.Set(secrets.SiteToken, "hwt_test_fidelity_"+tc.name)

			worksDir := filepath.Join(t.TempDir(), "works")
			_, _ = settings.Update(func(st *settings.Settings) error {
				st.SiteBase = siteSrv.URL
				st.WorksDir = worksDir
				return nil
			})

			refPath := filepath.Join(t.TempDir(), tc.name+".png")
			if err := os.WriteFile(refPath, pngBytes, 0o644); err != nil {
				t.Fatalf("write ref file: %v", err)
			}

			db, err := store.Open(filepath.Join(t.TempDir(), "jobs_fid.sqlite"))
			if err != nil {
				t.Fatalf("open db: %v", err)
			}
			defer db.Close()

			rs := tc.refSpec
			rs.LocalPath = refPath
			spec := Spec{
				ModelRef:      "site:gpt-image-2.6",
				Prompt:        "测试分级参考图保真度",
				Ratio:         "3:4",
				Resolution:    "1k",
				Quality:       "standard",
				Refs:          []string{refPath},
				RefSpecs:      []SiteRefSpec{rs},
				InputFidelity: tc.inputFidelity,
				RequestID:     "req_fid_" + tc.name,
				QuoteID:       "quote_fid_" + tc.name,
				QuoteIndex:    0,
				SiteBody: map[string]any{
					"model":  "gpt-image-2.6",
					"prompt": "测试分级参考图保真度",
				},
			}
			meta, _ := json.Marshal(spec)
			run := &store.Run{
				ID:     "run_" + tc.name,
				Mode:   "single",
				Title:  tc.name,
				Model:  "site:gpt-image-2.6",
				Source: "site",
				Status: "queued",
				Dir:    filepath.Join(worksDir, "run_"+tc.name),
			}
			im := store.Image{
				ID:     "img_" + tc.name,
				Idx:    0,
				Status: "queued",
				Theme:  tc.name,
				Prompt: spec.Prompt,
				Meta:   meta,
			}
			if err := db.InsertRun(run, []store.Image{im}); err != nil {
				t.Fatalf("insert run: %v", err)
			}

			doneCh := make(chan Event, 4)
			mgr := New(db, site.New(siteSrv.URL), func(ev Event) {
				if ev.Type == "image" && (ev.Status == "done" || ev.Status == "failed") {
					doneCh <- ev
				}
			})
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			mgr.Start(ctx, 1)
			mgr.Enqueue(im.ID)

			select {
			case ev := <-doneCh:
				if ev.Status != "done" {
					t.Fatalf("expected job done, got status=%s err=%s", ev.Status, ev.Error)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("timed out waiting for fidelity job")
			}

			gotFid, _ := capturedBody["inputFidelity"].(string)
			if gotFid != tc.wantFidelity {
				t.Fatalf("expected inputFidelity=%q, got %q (body=%#v)", tc.wantFidelity, gotFid, capturedBody)
			}
			refImgs, ok := capturedBody["refImages"].([]any)
			if !ok || len(refImgs) != 1 {
				t.Fatalf("expected 1 refImage, got %#v", capturedBody["refImages"])
			}
			wantURL := "/uploads/ref_" + tc.name + ".png"
			if refImgs[0] != wantURL {
				t.Fatalf("expected refImages[0]=%q, got %#v", wantURL, refImgs[0])
			}
			refSpecs, ok := capturedBody["refSpecs"].([]any)
			if !ok || len(refSpecs) != 1 {
				t.Fatalf("expected 1 refSpec, got %#v", capturedBody["refSpecs"])
			}
			entry, _ := refSpecs[0].(map[string]any)
			if entry["url"] != wantURL {
				t.Fatalf("expected refSpecs[0].url=%q aligned to refImages, got %#v", wantURL, entry["url"])
			}
			if entry["role"] != tc.wantRole || entry["label"] != tc.wantLabel || entry["source"] != tc.wantSource || entry["fidelity"] != tc.wantFidelity {
				t.Fatalf("unexpected refSpecs[0] fields: %#v", entry)
			}
		})
	}
}
