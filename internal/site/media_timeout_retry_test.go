package site

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

type countingIdleTransport struct {
	base       *http.Transport
	closeCount atomic.Int32
}

func (c *countingIdleTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return c.base.RoundTrip(req)
}

func (c *countingIdleTransport) CloseIdleConnections() {
	c.closeCount.Add(1)
	c.base.CloseIdleConnections()
}

func TestFetchEvictsStalledConnAndRetriesOnceOnHeaderTimeout(t *testing.T) {
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := attempts.Add(1)
		if n == 1 {
			// Stall past ResponseHeaderTimeout on attempt 1.
			select {
			case <-r.Context().Done():
				return
			case <-time.After(450 * time.Millisecond):
			}
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("\x89PNG\r\n\x1a\nok"))
	}))
	defer srv.Close()

	baseTr := srv.Client().Transport.(*http.Transport).Clone()
	baseTr.ResponseHeaderTimeout = 120 * time.Millisecond
	tracked := &countingIdleTransport{base: baseTr}

	c := NewWithBase(srv.URL, "test")
	c.MediaHTTP = &http.Client{Timeout: 5 * time.Second, Transport: tracked}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	data, ct, err := c.Fetch(ctx, "/images/sample.png")
	if err != nil {
		t.Fatalf("expected Fetch to recover on fresh-connection retry after header timeout, got err=%v", err)
	}
	if ct != "image/png" || string(data) != "\x89PNG\r\n\x1a\nok" {
		t.Fatalf("unexpected payload: ct=%q len=%d", ct, len(data))
	}
	if got := attempts.Load(); got != 2 {
		t.Fatalf("expected exactly 2 attempts (1 timeout + 1 fresh retry), got %d", got)
	}
	if got := tracked.closeCount.Load(); got < 1 {
		t.Fatalf("expected CloseIdleConnections to be called on timeout eviction, got %d", got)
	}
}

func TestFetchTimeoutRetryIsBoundedToOnce(t *testing.T) {
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		select {
		case <-r.Context().Done():
			return
		case <-time.After(450 * time.Millisecond):
		}
	}))
	defer srv.Close()

	baseTr := srv.Client().Transport.(*http.Transport).Clone()
	baseTr.ResponseHeaderTimeout = 100 * time.Millisecond
	tracked := &countingIdleTransport{base: baseTr}

	c := NewWithBase(srv.URL, "test")
	c.MediaHTTP = &http.Client{Timeout: 5 * time.Second, Transport: tracked}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	_, _, err := c.Fetch(ctx, "/images/always-slow.png")
	if err == nil {
		t.Fatal("expected timeout error when both attempts stall")
	}
	if got := attempts.Load(); got != 2 {
		t.Fatalf("expected bounded timeout retries (2 total attempts), got %d", got)
	}
	if got := tracked.closeCount.Load(); got < 2 {
		t.Fatalf("expected CloseIdleConnections called on each timeout, got %d", got)
	}
}

func TestFetchDoesNotRetryWhenCallerContextCanceled(t *testing.T) {
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		select {
		case <-r.Context().Done():
			return
		case <-time.After(500 * time.Millisecond):
		}
	}))
	defer srv.Close()

	baseTr := srv.Client().Transport.(*http.Transport).Clone()
	baseTr.ResponseHeaderTimeout = 2 * time.Second
	tracked := &countingIdleTransport{base: baseTr}

	c := NewWithBase(srv.URL, "test")
	c.MediaHTTP = &http.Client{Timeout: 5 * time.Second, Transport: tracked}

	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer cancel()

	_, _, err := c.Fetch(ctx, "/images/cancel.png")
	if err == nil {
		t.Fatal("expected error when caller context expires")
	}
	if got := attempts.Load(); got != 1 {
		t.Fatalf("expected 1 attempt without retry when caller ctx expired, got %d", got)
	}
}
