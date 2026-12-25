package netutil

import (
	"testing"
	"time"
)

func TestNewMediaTransportSettings(t *testing.T) {
	tr := NewMediaTransport()
	if tr == nil {
		t.Fatal("NewMediaTransport returned nil")
	}
	if tr.ForceAttemptHTTP2 {
		t.Fatalf("expected ForceAttemptHTTP2=false to avoid HTTP/2 HOL stalls, got true")
	}
	if tr.TLSNextProto == nil || len(tr.TLSNextProto) != 0 {
		t.Fatalf("expected non-nil empty TLSNextProto map to enforce HTTP/1.1, got %v", tr.TLSNextProto)
	}
	if tr.ResponseHeaderTimeout != 15*time.Second {
		t.Fatalf("expected ResponseHeaderTimeout=15s, got %v", tr.ResponseHeaderTimeout)
	}
	if tr.MaxConnsPerHost < 8 {
		t.Fatalf("expected MaxConnsPerHost>=8, got %d", tr.MaxConnsPerHost)
	}
	if tr.MaxIdleConnsPerHost < 8 {
		t.Fatalf("expected MaxIdleConnsPerHost>=8, got %d", tr.MaxIdleConnsPerHost)
	}
	if tr.IdleConnTimeout != 60*time.Second {
		t.Fatalf("expected IdleConnTimeout=60s, got %v", tr.IdleConnTimeout)
	}
	if tr.TLSHandshakeTimeout != 12*time.Second {
		t.Fatalf("expected TLSHandshakeTimeout=12s, got %v", tr.TLSHandshakeTimeout)
	}
}
