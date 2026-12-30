package site

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestClientRetriesTransientResetOnStartDeviceAndFetch(t *testing.T) {
	resetErr := errors.New(`read tcp [2408:8240::1]:11594->[2606:4700:3036::6815:f66]:443: wsarecv: An existing connection was forcibly closed by the remote host.`)

	var deviceAttempts atomic.Int32
	c := NewWithBase("https://handraw-style.example", "0.6.4")
	c.HTTP = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			n := deviceAttempts.Add(1)
			if n == 1 {
				return nil, resetErr
			}
			// Verify request body was properly rewound on retry.
			b, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(b), "clientName") {
				t.Fatalf("expected rewound JSON body on retry, got %q", string(b))
			}
			return &http.Response{
				StatusCode: 200,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(bytes.NewBufferString(`{"deviceCode":"dc_1","userCode":"ABCD-1234","verificationUrl":"/auth/device","interval":3,"expiresIn":300}`)),
			}, nil
		}),
	}

	ds, err := c.StartDevice(context.Background())
	if err != nil {
		t.Fatalf("expected StartDevice to succeed on retry, got err=%v", err)
	}
	if deviceAttempts.Load() != 2 || ds.UserCode != "ABCD-1234" {
		t.Fatalf("unexpected retry state: attempts=%d ds=%+v", deviceAttempts.Load(), ds)
	}

	// Fetch should also retry once on transient reset.
	var fetchAttempts atomic.Int32
	c.HTTP = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if fetchAttempts.Add(1) == 1 {
				return nil, resetErr
			}
			return &http.Response{
				StatusCode: 200,
				Header:     http.Header{"Content-Type": []string{"image/webp"}},
				Body:       io.NopCloser(bytes.NewBufferString("RIFF1234WEBP")),
			}, nil
		}),
	}
	data, ct, err := c.Fetch(context.Background(), "/images/individual/FA/FA-001.webp")
	if err != nil || string(data) != "RIFF1234WEBP" || ct != "image/webp" || fetchAttempts.Load() != 2 {
		t.Fatalf("expected Fetch retry success, got data=%q ct=%q err=%v attempts=%d", string(data), ct, err, fetchAttempts.Load())
	}

	// Persistent resets should surface a friendly Chinese diagnosis.
	c.HTTP = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return nil, resetErr
		}),
	}
	_, err = c.StartDevice(context.Background())
	if err == nil || !strings.Contains(err.Error(), "系统代理") {
		t.Fatalf("expected friendly Chinese network guidance on persistent reset, got %v", err)
	}
}

func TestFetchRetriesTransient502(t *testing.T) {
	var attempts atomic.Int32
	c := NewWithBase("https://handraw-style.example", "0.6.30")
	c.HTTP = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if attempts.Add(1) == 1 {
				return &http.Response{
					StatusCode: http.StatusBadGateway,
					Header:     http.Header{"Content-Type": []string{"text/html"}},
					Body:       io.NopCloser(bytes.NewBufferString("<html>502 Bad Gateway</html>")),
				}, nil
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"image/png"}},
				Body:       io.NopCloser(bytes.NewBufferString("PNGDATA")),
			}, nil
		}),
	}
	data, ct, err := c.Fetch(context.Background(), "/generated/ok.png")
	if err != nil || string(data) != "PNGDATA" || ct != "image/png" || attempts.Load() != 2 {
		t.Fatalf("expected Fetch to recover from transient 502 on retry, got data=%q ct=%q err=%v attempts=%d", string(data), ct, err, attempts.Load())
	}
}

func TestDoNonJSON429UsesFriendlyRateLimitedMessage(t *testing.T) {
	c := NewWithBase("https://handraw-style.example", "0.6.40")
	c.HTTP = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if strings.Contains(r.URL.Path, "json") {
				return &http.Response{
					StatusCode: http.StatusTooManyRequests,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(bytes.NewBufferString(`{"ok":false,"code":"sync_cooldown","error":"同步过于频繁，请 30 秒后再试"}`)),
				}, nil
			}
			return &http.Response{
				StatusCode: http.StatusTooManyRequests,
				Header:     http.Header{"Content-Type": []string{"text/html"}},
				Body:       io.NopCloser(bytes.NewBufferString("<html><title>429 Too Many Requests</title></html>")),
			}, nil
		}),
	}

	err := c.Public(context.Background(), http.MethodGet, "/api/boot?surface=studio", nil, nil)
	var ae *APIError
	if !errors.As(err, &ae) {
		t.Fatalf("expected *APIError, got %T: %v", err, err)
	}
	if ae.Status != http.StatusTooManyRequests || ae.Code != "rate_limited" || ae.Message != "请求过于频繁，请稍后再试" {
		t.Fatalf("unexpected non-JSON 429 APIError: %+v", ae)
	}

	err2 := c.Public(context.Background(), http.MethodGet, "/api/json-429", nil, nil)
	var ae2 *APIError
	if !errors.As(err2, &ae2) {
		t.Fatalf("expected *APIError, got %T: %v", err2, err2)
	}
	if ae2.Code != "sync_cooldown" || ae2.Message != "同步过于频繁，请 30 秒后再试" {
		t.Fatalf("JSON 429 message/code must be preserved, got %+v", ae2)
	}
}

func TestDo429ParsesRetryAfterHeader(t *testing.T) {
	c := NewWithBase("https://handraw-style.example", "0.6.67")
	c.HTTP = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusTooManyRequests,
				Header: http.Header{
					"Content-Type": []string{"application/json"},
					"Retry-After":  []string{"42"},
				},
				Body: io.NopCloser(bytes.NewBufferString(`{"ok":false,"code":"content_policy_cooldown","error":"你冷静点！近期触发上游内容安全过滤次数过多，请 42 秒后修改提示词再试"}`)),
			}, nil
		}),
	}

	err := c.Public(context.Background(), http.MethodPost, "/api/studio/generate", map[string]any{"prompt": "x"}, nil)
	var ae *APIError
	if !errors.As(err, &ae) {
		t.Fatalf("expected *APIError, got %T: %v", err, err)
	}
	if ae.Code != "content_policy_cooldown" || ae.RetryAfter != 42 {
		t.Fatalf("expected content_policy_cooldown with RetryAfter=42, got %+v", ae)
	}
}

func TestClientRawMessageEmptyAndTruncatedJSON(t *testing.T) {
	// 1. Idempotent GET receiving an empty 200 body on attempt 1 retries once and succeeds (#992).
	var getAttempts int
	c := NewWithBase("https://handraw-style.example", "0.7.7")
	c.HTTP = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			getAttempts++
			body := ""
			if getAttempts >= 2 {
				body = `{"ok":true,"items":[1,2]}`
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(bytes.NewBufferString(body)),
			}, nil
		}),
	}
	raw, err := c.GetPublic(context.Background(), "/api/v1/viral-data/balance")
	if err != nil {
		t.Fatalf("expected GET retry on empty 200 to succeed, got err=%v", err)
	}
	if getAttempts != 2 || !strings.Contains(string(raw), `"ok":true`) {
		t.Fatalf("expected 2 GET attempts and valid JSON, attempts=%d raw=%s", getAttempts, string(raw))
	}

	// 2. Non-idempotent POST receiving truncated 200 JSON into *json.RawMessage (e.g. ChatPlan)
	// fails immediately with a friendly NetworkError rather than leaking raw "unexpected end of JSON input".
	var postAttempts int
	cPost := NewWithBase("https://handraw-style.example", "0.7.7")
	cPost.HTTP = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			postAttempts++
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(bytes.NewBufferString(`{"ok":true,"items":[`)),
			}, nil
		}),
	}
	var rawPost json.RawMessage
	errPost := cPost.Public(context.Background(), http.MethodPost, "/api/studio/chat-plan", map[string]any{"prompt": "hi"}, &rawPost)
	if errPost == nil {
		t.Fatal("expected error for truncated 200 JSON into *json.RawMessage")
	}
	if postAttempts != 1 {
		t.Fatalf("POST must not auto-retry non-idempotent request, got %d attempts", postAttempts)
	}
	if strings.Contains(errPost.Error(), "unexpected end of JSON input") || !strings.Contains(errPost.Error(), "数据不完整") {
		t.Fatalf("expected friendly Chinese incomplete-data error, got: %v", errPost)
	}
}
