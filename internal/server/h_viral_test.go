package server

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/viral"
)

func TestIsSafePublicCoverURLDNSTimeoutFailsClosed_949(t *testing.T) {
	orig := viralCoverLookupIPAddr
	t.Cleanup(func() { viralCoverLookupIPAddr = orig })

	// 1. Blocking lookup respects the 2s context deadline and fails closed.
	viralCoverLookupIPAddr = func(ctx context.Context, host string) ([]net.IPAddr, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	start := time.Now()
	if u, ok := isSafePublicCoverURL("https://slow.example.com/cover.jpg"); ok || u != nil {
		t.Fatalf("expected DNS timeout to fail closed, got u=%v ok=%v", u, ok)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("expected DNS timeout to abort promptly (~2s), took %v", elapsed)
	}

	// 2. net.Error timeout fails closed immediately.
	viralCoverLookupIPAddr = func(ctx context.Context, host string) ([]net.IPAddr, error) {
		return nil, &net.DNSError{Err: "i/o timeout", Name: host, IsTimeout: true}
	}
	if _, ok := isSafePublicCoverURL("https://timeout.example.com/cover.jpg"); ok {
		t.Fatalf("expected net.DNSError timeout to fail closed")
	}

	// 3. Private IP fails closed; public IP passes.
	viralCoverLookupIPAddr = func(ctx context.Context, host string) ([]net.IPAddr, error) {
		if host == "private.example.com" {
			return []net.IPAddr{{IP: net.ParseIP("10.0.0.5")}}, nil
		}
		return []net.IPAddr{{IP: net.ParseIP("93.184.216.34")}}, nil
	}
	if _, ok := isSafePublicCoverURL("https://private.example.com/cover.jpg"); ok {
		t.Fatalf("expected private IP to be rejected")
	}
	if u, ok := isSafePublicCoverURL("https://public.example.com/cover.jpg"); !ok || u == nil {
		t.Fatalf("expected public IP to pass, got u=%v ok=%v", u, ok)
	}
}

func TestViralCacheIgnoresNonDocWrites_949(t *testing.T) {
	s, cancel := setupTestServer(t, "")
	defer cancel()

	if _, err := s.saveViralItem(viral.Item{
		ID:       "v_949_1",
		Platform: viral.PlatformXiaohongshu,
		Title:    "缓存测试",
	}); err != nil {
		t.Fatalf("saveViralItem: %v", err)
	}

	got1 := s.loadAllViralItems()
	if len(got1) != 1 {
		t.Fatalf("expected 1 viral item, got %d", len(got1))
	}
	s.viralCacheMu.RLock()
	validBefore := s.viralCacheValid
	genBefore := s.viralCacheGen
	s.viralCacheMu.RUnlock()
	if !validBefore || genBefore == 0 {
		t.Fatalf("expected cache valid with nonzero gen")
	}

	// Writing to kv table bumps WAL mtime but not DocsVersion; cache must remain intact.
	if err := s.DB.SetKV("unrelated_key_949", map[string]any{"x": 1}); err != nil {
		t.Fatalf("SetKV: %v", err)
	}
	got2 := s.loadAllViralItems()
	if len(got2) != 1 {
		t.Fatalf("expected 1 viral item after kv write, got %d", len(got2))
	}
	s.viralCacheMu.RLock()
	validAfter := s.viralCacheValid
	genAfter := s.viralCacheGen
	s.viralCacheMu.RUnlock()
	if !validAfter || genAfter != genBefore {
		t.Fatalf("expected cache untouched after non-docs write: valid=%v genBefore=%d genAfter=%d", validAfter, genBefore, genAfter)
	}
}
