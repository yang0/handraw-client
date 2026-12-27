package server

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/yang0/handraw-client/extensions"
)

func TestCompareSemver_951(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"1.3.22", "1.3.23", -1},
		{"v1.0.27", "1.0.29", -1},
		{"1.3.23", "1.3.23", 0},
		{"1.3", "1.3.0", 0},
		{"1.4.0", "1.3.23", 1},
		{"1.3.23-beta.1", "1.3.23", 0},
	}
	for _, tc := range cases {
		if got := CompareSemver(tc.a, tc.b); got != tc.want {
			t.Errorf("CompareSemver(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestExtensionsVersionsEndpoint_951(t *testing.T) {
	srv, _ := setupTestServer(t, "https://example.invalid")
	h := srv.Handler()

	// 1. Disconnected / unknown versions -> not outdated, no mismatch.
	rr0 := doReq(t, h, srv.Token, http.MethodGet, "/api/extensions/versions", nil)
	if rr0.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rr0.Code, rr0.Body.String())
	}
	var res0 struct {
		OK          bool                   `json:"ok"`
		HasOutdated bool                   `json:"hasOutdated"`
		HasMismatch bool                   `json:"hasMismatch"`
		Extensions  []extensionVersionInfo `json:"extensions"`
	}
	if err := json.Unmarshal(rr0.Body.Bytes(), &res0); err != nil {
		t.Fatal(err)
	}
	if !res0.OK || res0.HasOutdated || res0.HasMismatch || len(res0.Extensions) != 2 {
		t.Fatalf("unexpected initial response: %+v", res0)
	}
	if res0.Extensions[0].BundledVersion != extensions.ClipperVersion() || res0.Extensions[1].BundledVersion != extensions.PublisherVersion() {
		t.Fatalf("bundled versions mismatch: %+v", res0.Extensions)
	}

	// 2. Older clipper & older publisher connected -> both flagged outdated.
	srv.viralRadar().NextWorkerTask("1.0.0")
	srv.Publisher.mu.Lock()
	srv.Publisher.extVersion = "0.9.0"
	srv.Publisher.mu.Unlock()

	rr1 := doReq(t, h, srv.Token, http.MethodGet, "/api/extensions/versions", nil)
	var res1 struct {
		HasOutdated bool                   `json:"hasOutdated"`
		HasMismatch bool                   `json:"hasMismatch"`
		Extensions  []extensionVersionInfo `json:"extensions"`
	}
	if err := json.Unmarshal(rr1.Body.Bytes(), &res1); err != nil {
		t.Fatal(err)
	}
	if !res1.HasOutdated || !res1.HasMismatch {
		t.Fatalf("expected outdated & mismatch, got %+v", res1)
	}
	if !res1.Extensions[0].Outdated || !res1.Extensions[1].Outdated {
		t.Fatalf("expected both extensions outdated, got %+v", res1.Extensions)
	}

	// 3. Matching versions -> cleared.
	srv.viralRadar().NextWorkerTask(extensions.ClipperVersion())
	srv.Publisher.mu.Lock()
	srv.Publisher.extVersion = extensions.PublisherVersion()
	srv.Publisher.mu.Unlock()

	rr2 := doReq(t, h, srv.Token, http.MethodGet, "/api/extensions/versions", nil)
	var res2 struct {
		HasOutdated bool                   `json:"hasOutdated"`
		HasMismatch bool                   `json:"hasMismatch"`
		Extensions  []extensionVersionInfo `json:"extensions"`
	}
	if err := json.Unmarshal(rr2.Body.Bytes(), &res2); err != nil {
		t.Fatal(err)
	}
	if res2.HasOutdated || res2.HasMismatch {
		t.Fatalf("expected cleared after reload to matching versions, got %+v", res2)
	}
	// 4. Newer dev version -> mismatch=true, outdated=false.
	srv.viralRadar().NextWorkerTask("99.0.0")
	rr3 := doReq(t, h, srv.Token, http.MethodGet, "/api/extensions/versions", nil)
	var res3 struct {
		HasOutdated bool                   `json:"hasOutdated"`
		HasMismatch bool                   `json:"hasMismatch"`
		Extensions  []extensionVersionInfo `json:"extensions"`
	}
	if err := json.Unmarshal(rr3.Body.Bytes(), &res3); err != nil {
		t.Fatal(err)
	}
	if res3.HasOutdated || !res3.HasMismatch {
		t.Fatalf("expected newer dev version mismatch=true outdated=false, got %+v", res3)
	}
}
