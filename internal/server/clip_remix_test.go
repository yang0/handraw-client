package server

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/yang0/handraw-client/internal/appdir"
	"github.com/yang0/handraw-client/internal/settings"
)

func TestClipRemix(t *testing.T) {
	s, _ := setupTestServer(t, "")
	h := s.Handler()
	var buf bytes.Buffer
	jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 16, 16)), nil)
	src := "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
	send := func(token string, images []string) *httptest.ResponseRecorder {
		data, _ := json.Marshal(map[string]any{"images": images, "title": "test", "text": "note"})
		r := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18520/api/inspirations/clip/remix", bytes.NewReader(data))
		r.Header.Set("Origin", "chrome-extension://abcdefghijklmnopabcdefghijklmnop")
		r.Header.Set("X-Handraw-Clip-Token", token)
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, r)
		return rr
	}
	token := settings.EnsureClipToken()
	if send("wrong", []string{src}).Code != 403 {
		t.Fatal("missing auth")
	}
	for _, imgs := range [][]string{{src, "https://example.org/img"}, make([]string, 37)} {
		if rr := send(token, imgs); rr.Code != 400 {
			t.Fatalf("bad input: %d %s", rr.Code, rr.Body.String())
		}
	}
	buf.Reset()
	jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 24, 16)), nil)
	rr := send(token, []string{src, src, "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())})
	var res struct {
		ID    string
		Count int
	}
	if rr.Code != 200 || json.Unmarshal(rr.Body.Bytes(), &res) != nil || res.Count != 2 {
		t.Fatalf("%d %s", rr.Code, rr.Body.String())
	}
	docs, err := s.DB.ListDocs("inspiration", false)
	if err != nil || len(docs) != 0 {
		t.Fatal("unexpected collection", err)
	}
	take := func() []byte {
		return doReq(t, h, s.Token, http.MethodPost, "/api/remix/take", map[string]any{}).Body.Bytes()
	}
	var result struct {
		Note struct {
			Refs []string
			Text string
		}
	}
	if json.Unmarshal(take(), &result) != nil || len(result.Note.Refs) != 2 || result.Note.Text != "note" {
		t.Fatal("missing note")
	}
	for _, p := range result.Note.Refs {
		if _, err := os.Stat(p); err != nil {
			t.Fatal(err)
		}
	}
	if !bytes.Contains(take(), []byte(`"note":null`)) {
		t.Fatal("duplicate handoff")
	}
	var many []string
	for i := 0; i < 10; i++ {
		buf.Reset()
		if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 30+i, 16)), nil); err != nil {
			t.Fatal(err)
		}
		many = append(many, "data:image/jpeg;base64,"+base64.StdEncoding.EncodeToString(buf.Bytes()))
	}
	if rr := send(token, many); rr.Code != 200 {
		t.Fatal(rr.Body.String())
	}
	if json.Unmarshal(take(), &result) != nil || len(result.Note.Refs) != 10 {
		t.Fatal("lost carousel images")
	}
	if send(token, nil).Code != 200 {
		t.Fatal("text-only fallback")
	}
}

func TestClipRemixForwardsLocalVideoAndVideoURL(t *testing.T) {
	s, cancel := setupTestServer(t, "")
	defer cancel()
	h := s.Handler()
	token := settings.EnsureClipToken()

	mediaDir := appdir.ViralMedia()
	if err := os.MkdirAll(mediaDir, 0o755); err != nil {
		t.Fatal(err)
	}
	localMP4 := filepath.Join(mediaDir, "xhs_clip_remix_test.mp4")
	if err := os.WriteFile(localMP4, []byte("fake-mp4-video-stream"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(localMP4) })

	payload, _ := json.Marshal(map[string]any{
		"title":       "小红书视频笔记",
		"text":        "视频正文",
		"platform":    "xiaohongshu",
		"contentType": "video",
		"videoPath":   localMP4,
		"videoUrl":    "https://sns-video-bd.xhscdn.com/demo.mp4",
		"durationSec": 42,
	})
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18520/api/inspirations/clip/remix", bytes.NewReader(payload))
	req.Header.Set("Origin", "chrome-extension://abcdefghijklmnopabcdefghijklmnop")
	req.Header.Set("X-Handraw-Clip-Token", token)
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != 200 {
		t.Fatalf("clipRemix video failed: %d %s", rr.Code, rr.Body.String())
	}

	takeRR := doReq(t, h, s.Token, http.MethodPost, "/api/remix/take", nil)
	var taken struct {
		Note struct {
			Platform    string `json:"platform"`
			ContentType string `json:"contentType"`
			VideoPath   string `json:"videoPath"`
			VideoURL    string `json:"videoUrl"`
			Metrics     struct {
				DurationSec int `json:"durationSec"`
			} `json:"metrics"`
		} `json:"note"`
	}
	if err := json.Unmarshal(takeRR.Body.Bytes(), &taken); err != nil {
		t.Fatalf("decode take: %v", err)
	}
	if taken.Note.ContentType != "video" || taken.Note.VideoPath != localMP4 || taken.Note.VideoURL != "https://sns-video-bd.xhscdn.com/demo.mp4" || taken.Note.Metrics.DurationSec != 42 {
		t.Fatalf("unexpected video remix note: %+v", taken.Note)
	}
}
