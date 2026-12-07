package jobs

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/secrets"
	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/site"
	"github.com/yang0/handraw-client/internal/store"
)

func TestProviderSequentialMaxConcurrencyCap(t *testing.T) {
	im := image.NewRGBA(image.Rect(0, 0, 8, 8))
	im.Set(1, 1, color.RGBA{R: 100, G: 150, B: 200, A: 255})
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, im); err != nil {
		t.Fatal(err)
	}
	tinyB64 := base64.StdEncoding.EncodeToString(pngBuf.Bytes())

	var inFlight, maxInFlight atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cur := inFlight.Add(1)
		for {
			prev := maxInFlight.Load()
			if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
				break
			}
		}
		time.Sleep(35 * time.Millisecond)
		inFlight.Add(-1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{{"b64_json": tinyB64}},
		})
	}))
	defer srv.Close()

	t.Setenv("HANDRAW_SECRETS", "memory")
	t.Setenv("HANDRAW_HOME", t.TempDir())
	settings.Reset()
	t.Cleanup(func() {
		_ = secrets.Delete(secrets.ProviderKey("seqprov"))
		settings.Reset()
	})
	_ = secrets.Set(secrets.ProviderKey("seqprov"), "sk-seq")
	worksDir := filepath.Join(t.TempDir(), "works")
	_, err := settings.Update(func(st *settings.Settings) error {
		st.WorksDir = worksDir
		st.Providers = append(st.Providers, settings.Provider{
			ID:             "seqprov",
			Name:           "SequentialRelay",
			Kind:           "openai",
			Purpose:        "image",
			BaseURL:        srv.URL + "/v1",
			MaxConcurrency: 1, // Strict 1-by-1 anti-429 mode (#390)
			Enabled:        true,
			Models:         []settings.Model{{ID: "img-1", Label: "Img 1", Kind: "image"}},
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	db, err := store.Open(filepath.Join(t.TempDir(), "jobs_seq390.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	doneCh := make(chan string, 8)
	jm := New(db, site.New("test"), func(ev Event) {
		if ev.Type == "image" && (ev.Status == "done" || ev.Status == "failed") {
			doneCh <- ev.Status
		}
	})
	jm.Start(ctx, 5) // 5 global workers, but provider cap is 1

	const total = 4
	imgs := make([]store.Image, 0, total)
	for i := 0; i < total; i++ {
		meta, _ := json.Marshal(Spec{
			ModelRef: "seqprov:img-1",
			Prompt:   fmt.Sprintf("slide %d", i+1),
			Ratio:    "3:4",
		})
		imgs = append(imgs, store.Image{
			ID:     fmt.Sprintf("seq_im_%d", i+1),
			RunID:  "run_seq390",
			Idx:    i,
			Prompt: fmt.Sprintf("slide %d", i+1),
			Status: "queued",
			Meta:   meta,
		})
	}
	if err := db.InsertRun(&store.Run{
		ID: "run_seq390", Mode: "series", Title: "顺序防限流测试", Model: "seqprov:img-1", Source: "provider", Status: "queued", Dir: filepath.Join(worksDir, "run_seq390"),
	}, imgs); err != nil {
		t.Fatal(err)
	}
	for _, im := range imgs {
		jm.Enqueue(im.ID)
	}

	deadline := time.After(8 * time.Second)
	for i := 0; i < total; i++ {
		select {
		case st := <-doneCh:
			if st != "done" {
				t.Fatalf("image %d finished with status %q, want done", i+1, st)
			}
		case <-deadline:
			t.Fatalf("timed out waiting for sequential images (completed=%d/%d)", i, total)
		}
	}
	if got := maxInFlight.Load(); got != 1 {
		t.Fatalf("expected MaxConcurrency=1 to strictly cap provider peak concurrency at 1, got %d", got)
	}
}
