package site

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/yang0/handraw-client/internal/secrets"
)

type errReadCloser struct {
	data []byte
	err  error
	read bool
}

func (e *errReadCloser) Read(p []byte) (int, error) {
	if !e.read {
		e.read = true
		n := copy(p, e.data)
		return n, nil
	}
	return 0, e.err
}

func (e *errReadCloser) Close() error { return nil }

func TestGetBytesRawBinaryAuthRetryAndRedirect(t *testing.T) {
	t.Setenv("HANDRAW_SECRETS", "memory")
	_ = secrets.Set(secrets.SiteToken, "hwt_raw_test_token")
	t.Cleanup(func() { _ = secrets.Delete(secrets.SiteToken) })

	// 1. Returns raw binary PNG bytes without JSON validation and sends auth/UA headers.
	pngBytes := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0x00, 0x01, 0x02}
	var gotAuth, gotUA, gotClient, gotAccept string
	var externalAuth string

	extSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		externalAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngBytes)
	}))
	defer extSrv.Close()

	siteSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/library/assets/u1/image":
			gotAuth = r.Header.Get("Authorization")
			gotUA = r.Header.Get("User-Agent")
			gotClient = r.Header.Get("X-Handraw-Client")
			gotAccept = r.Header.Get("Accept")
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes)
		case "/api/library/assets/u2/redirect":
			http.Redirect(w, r, extSrv.URL+"/signed.png", http.StatusFound)
		case "/api/library/assets/u3/missing":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"code":"not_found","message":"资源不存在"}`))
		case "/images/public.png":
			if r.Header.Get("Authorization") != "" {
				t.Errorf("expected no Authorization header on /images/, got %q", r.Header.Get("Authorization"))
			}
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer siteSrv.Close()

	c := NewWithBase(siteSrv.URL, "1.2.3-test")

	data, err := c.GetBytes(context.Background(), "/api/library/assets/u1/image")
	if err != nil {
		t.Fatalf("GetBytes PNG failed: %v", err)
	}
	if !bytes.Equal(data, pngBytes) {
		t.Fatalf("GetBytes returned %x, want %x", data, pngBytes)
	}
	if gotAuth != "Bearer hwt_raw_test_token" {
		t.Fatalf("unexpected Authorization header: %q", gotAuth)
	}
	if gotUA != "handraw-client/1.2.3-test" || gotClient != "desktop/1.2.3-test" || gotAccept != "*/*" {
		t.Fatalf("unexpected headers: UA=%q X-Handraw-Client=%q Accept=%q", gotUA, gotClient, gotAccept)
	}

	// 2. Strips Authorization on cross-origin redirects.
	redirData, err := c.GetBytes(context.Background(), "/api/library/assets/u2/redirect")
	if err != nil || !bytes.Equal(redirData, pngBytes) {
		t.Fatalf("redirect GetBytes failed: len=%d err=%v", len(redirData), err)
	}
	if externalAuth != "" {
		t.Fatalf("Authorization leaked across redirect: %q", externalAuth)
	}

	// 3. Does not send Authorization on /images/ paths.
	pubData, err := c.GetBytes(context.Background(), "/images/public.png")
	if err != nil || !bytes.Equal(pubData, pngBytes) {
		t.Fatalf("public /images/ GetBytes failed: len=%d err=%v", len(pubData), err)
	}

	// 4. Rejects non-relative / protocol-relative paths.
	for _, badPath := range []string{"", "api/x", "//evil.example/a.png", "https://evil.example/a.png"} {
		if _, err := c.GetBytes(context.Background(), badPath); err == nil {
			t.Fatalf("expected error for invalid path %q", badPath)
		}
	}

	// 5. Surfaces APIError on HTTP >= 400.
	_, err = c.GetBytes(context.Background(), "/api/library/assets/u3/missing")
	var ae *APIError
	if !errors.As(err, &ae) || ae.Status != http.StatusNotFound || ae.Code != "not_found" || ae.Message != "资源不存在" {
		t.Fatalf("unexpected APIError: %#v (err=%v)", ae, err)
	}

	// 6. Retries once on transient reset and once on body read error.
	origHTTP := c.HTTP
	resetErr := errors.New("connection reset by peer")
	var attempts atomic.Int32
	c.HTTP = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			n := attempts.Add(1)
			if n == 1 {
				return nil, resetErr
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"image/webp"}},
				Body:       io.NopCloser(bytes.NewReader(pngBytes)),
			}, nil
		}),
	}
	data, err = c.GetBytes(context.Background(), "/api/library/assets/u1/image")
	if err != nil || !bytes.Equal(data, pngBytes) || attempts.Load() != 2 {
		t.Fatalf("transient reset retry failed: attempts=%d len=%d err=%v", attempts.Load(), len(data), err)
	}

	var readAttempts atomic.Int32
	c.HTTP = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			n := readAttempts.Add(1)
			if n == 1 {
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       &errReadCloser{data: pngBytes[:4], err: io.ErrUnexpectedEOF},
				}, nil
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(bytes.NewReader(pngBytes)),
			}, nil
		}),
	}
	data, err = c.GetBytes(context.Background(), "/api/library/assets/u1/image")
	if err != nil || !bytes.Equal(data, pngBytes) || readAttempts.Load() != 2 {
		t.Fatalf("body read retry failed: attempts=%d len=%d err=%v", readAttempts.Load(), len(data), err)
	}

	// 7. Honors context cancellation.
	c.HTTP = origHTTP
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.GetBytes(ctx, "/api/library/assets/u1/image"); err == nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context canceled error, got %v", err)
	}
}
