package providers

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/yang0/handraw-client/internal/settings"
)

func TestResolveMediaURL(t *testing.T) {
	cases := []struct {
		base string
		raw  string
		want string
	}{
		{"http://127.0.0.1:18615/v1", "/v1/media/abc.webp", "http://127.0.0.1:18615/v1/media/abc.webp"},
		{"http://127.0.0.1:18615/v1/", "media/abc.webp", "http://127.0.0.1:18615/v1/media/abc.webp"},
		{"http://127.0.0.1:18615/v1/images/generations", "/v1/media/abc.webp", "http://127.0.0.1:18615/v1/media/abc.webp"},
		{"http://127.0.0.1:18615/v1", "https://cdn.example.com/x.png", "https://cdn.example.com/x.png"},
	}
	for _, tc := range cases {
		if got := ResolveMediaURL(tc.base, tc.raw); got != tc.want {
			t.Fatalf("ResolveMediaURL(%q, %q) = %q, want %q", tc.base, tc.raw, got, tc.want)
		}
	}
}

func TestGenerateImageResolvesRelativeURLAndDataURI(t *testing.T) {
	wantBytes := []byte("fake-webp-bytes")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/images/generations":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"url":"/v1/media/test-311.webp"},{"url":"data:image/png;base64,` + base64.StdEncoding.EncodeToString(wantBytes) + `"}]}`))
		case "/v1/media/test-311.webp":
			w.Header().Set("Content-Type", "image/webp")
			_, _ = w.Write(wantBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	p := settings.Provider{ID: "localgw", BaseURL: srv.URL + "/v1"}
	imgs, err := GenerateImage(context.Background(), p, ImageRequest{Model: "demo", Prompt: "hello"})
	if err != nil {
		t.Fatalf("GenerateImage failed: %v", err)
	}
	if len(imgs) != 2 {
		t.Fatalf("expected 2 images, got %d", len(imgs))
	}
	if imgs[0].URL != srv.URL+"/v1/media/test-311.webp" {
		t.Fatalf("relative URL was not resolved: %q", imgs[0].URL)
	}
	gotBytes, err := Download(context.Background(), imgs[0].URL)
	if err != nil || string(gotBytes) != string(wantBytes) {
		t.Fatalf("Download resolved URL failed: err=%v bytes=%q", err, string(gotBytes))
	}
	if string(imgs[1].Data) != string(wantBytes) {
		t.Fatalf("data URI was not decoded: %q", string(imgs[1].Data))
	}
}
