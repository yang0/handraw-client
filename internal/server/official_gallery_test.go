package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
)

func TestOfficialGalleryStartupAndReuse(t *testing.T) {
	var catalog, images atomic.Int32
	raw := tinyPNG(t)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/data/benchmark-assets.json":
			catalog.Add(1)
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"assets":[
   {"id":"cat","cat":"characters","image":"/images/cat.png","tags":["合作品牌：样例","创作要求：保留领结","使用范围：仅展示"]},
   {"id":"custom","cat":"characters","image":"/images/private.png","is_custom":true},
   {"id":"unsafe","cat":"props","image":"https://example.com/images/not.png"},
   {"id":"outside","cat":"props","image":"/images/../other.png"}]}`))
		case "/images/cat.png":
			images.Add(1)
			w.Header().Set("Content-Type", "image/png")
			w.Write(raw)
		default:
			http.NotFound(w, r)
		}
	}))
	defer site.Close()
	s, stop := setupTestServer(t, site.URL)
	defer stop()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	items, err := s.officialCatalog(ctx, true)
	if err != nil || len(items) != 1 || items[0].Brand != "样例" || items[0].Usage != "仅展示" || items[0].Brief != "保留领结" {
		t.Fatalf("%v %v", items, err)
	}
	file, err := s.officialOriginal(ctx, items[0])
	if err != nil {
		t.Fatal(err)
	}
	site.Close()
	rr := doReq(t, s.Handler(), s.Token, "GET", "/api/resources/assets?official=1&id=cat", nil)
	var got struct{ Path string }
	if json.Unmarshal(rr.Body.Bytes(), &got) != nil || got.Path != file || images.Load() != 1 || catalog.Load() != 1 {
		t.Fatal(rr.Body.String())
	}
	if b, err := os.ReadFile(file); err != nil || string(b) != string(raw) {
		t.Fatal("original cache mismatch")
	}
}
