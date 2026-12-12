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
	"testing"

	"github.com/yang0/handraw-client/internal/settings"
)

func TestClipRemix(t *testing.T) {
	s, _ := setupTestServer(t, "")
	h := s.Handler()
	var buf bytes.Buffer
	jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 16, 16)), nil)
	src := "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
	send := func(token string, images []string) *httptest.ResponseRecorder {
		data, _ := json.Marshal(map[string]any{"images": images, "strength": 65, "title": "test", "text": "note", "suite": true})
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
	for _, imgs := range [][]string{nil, {src, "https://example.org/img"}, {src, src, src, src, src, src, src}} {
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
	item, err := s.readInspiration(res.ID)
	if err != nil || len(item.RemixImages) != 2 || item.ImagePath != item.RemixImages[0] || item.SourceURL != "" || item.RawText != "note" {
		t.Fatalf("%+v %v", item, err)
	}
	for _, p := range item.RemixImages {
		if _, err := os.Stat(p); err != nil {
			t.Fatal(err)
		}
	}
}
