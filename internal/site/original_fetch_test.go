package site

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestWithOriginalQuery(t *testing.T) {
	base := "https://handraw-style.com"
	cases := []struct {
		name string
		ref  string
		want string
	}{
		{"relative generated", "/generated/req_1.png", "/generated/req_1.png?original=1"},
		{"relative generated strips w", "/generated/req_1.png?w=1600", "/generated/req_1.png?original=1"},
		{"absolute same-origin generated", "https://handraw-style.com/generated/req_1.png?w=480", "https://handraw-style.com/generated/req_1.png?original=1"},
		{"absolute same-origin uploads", "https://handraw-style.com/uploads/u1.png", "https://handraw-style.com/uploads/u1.png?original=1"},
		{"preserves download=1", "/generated/req_1.png?download=1", "/generated/req_1.png?download=1"},
		{"preserves original=1", "/generated/req_1.png?original=1", "/generated/req_1.png?original=1"},
		{"skips static images", "/images/FA-002.webp", "/images/FA-002.webp"},
		{"skips external host", "https://cdn.example.com/generated/req_1.png", "https://cdn.example.com/generated/req_1.png"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := WithOriginalQuery(base, tc.ref); got != tc.want {
				t.Fatalf("WithOriginalQuery(%q, %q) = %q, want %q", base, tc.ref, got, tc.want)
			}
		})
	}
}

func TestFetchOriginalSendsOriginalParam(t *testing.T) {
	gotOriginal := ""
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotOriginal = r.URL.Query().Get("original")
		w.Header().Set("Content-Type", "image/png")
		if gotOriginal == "1" {
			_, _ = w.Write([]byte("PNG-4K-ORIGINAL"))
			return
		}
		_, _ = w.Write([]byte("WEBP-1600-DISPLAY"))
	}))
	defer ts.Close()

	c := NewWithBase(ts.URL, "0.6.18")
	data, _, err := c.FetchOriginal(context.Background(), "/generated/sample-4k.png")
	if err != nil {
		t.Fatalf("FetchOriginal failed: %v", err)
	}
	if gotOriginal != "1" || string(data) != "PNG-4K-ORIGINAL" {
		t.Fatalf("expected original=1 and 4K bytes, got original=%q data=%q", gotOriginal, string(data))
	}
}

func TestIsOriginalUpgradable(t *testing.T) {
	base := "https://handraw-style.com"
	if !IsOriginalUpgradable(base, "/generated/req_1.png") {
		t.Fatal("expected /generated/req_1.png to be upgradable")
	}
	if !IsOriginalUpgradable(base, "https://handraw-style.com/generated/req_1.png?w=960") {
		t.Fatal("expected same-origin /generated/ with w=960 to be upgradable")
	}
	if IsOriginalUpgradable(base, "/generated/req_1.png?original=1") {
		t.Fatal("expected ?original=1 URL not to be flagged as upgradable")
	}
	if IsOriginalUpgradable(base, "https://cdn.example.com/generated/req_1.png") {
		t.Fatal("expected cross-origin URL not to be upgradable")
	}
}
