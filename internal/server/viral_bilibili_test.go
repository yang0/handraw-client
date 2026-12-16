package server

import (
	"context"
	"net/http"
	"testing"

	"github.com/yang0/handraw-client/internal/viral"
)

func TestExtractBilibiliBVID(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"https://www.bilibili.com/video/BV1GJ411x7h7/?spm_id_from=333.337", "BV1GJ411x7h7"},
		{"https://m.bilibili.com/video/BV1pTyAz3EHY", "BV1pTyAz3EHY"},
		{"https://www.youtube.com/watch?v=dQw4w9WgXcQ", ""},
		{"", ""},
	}
	for _, tc := range cases {
		got := viral.ExtractBilibiliBVID(context.Background(), nil, tc.in)
		if got != tc.want {
			t.Errorf("ExtractBilibiliBVID(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestViralBilibiliCacheMP4Validation(t *testing.T) {
	s, cancel := setupTestServer(t, "")
	defer cancel()
	h := s.Handler()
	rr := doReq(t, h, s.Token, http.MethodPost, "/api/viral/bilibili/cache-mp4", map[string]any{})
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for empty request, got %d: %s", rr.Code, rr.Body.String())
	}
	rr2 := doReq(t, h, s.Token, http.MethodPost, "/api/viral/bilibili/cache-mp4", map[string]any{
		"sourceUrl": "https://example.com/not-bilibili",
	})
	if rr2.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for non-bilibili URL, got %d: %s", rr2.Code, rr2.Body.String())
	}
}
