// Package site talks to handraw-style.com with a device token. The token is
// read from the OS keyring on every call and never leaves this package.
package site

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yang0/handraw-client/internal/netutil"
	"github.com/yang0/handraw-client/internal/secrets"
	"github.com/yang0/handraw-client/internal/settings"
)

// ClientName is shown on the website's device approval page.
func ClientName(version string) string {
	osName := map[string]string{"windows": "Windows", "darwin": "macOS", "linux": "Linux"}[runtime.GOOS]
	if osName == "" {
		osName = runtime.GOOS
	}
	return "手绘风工作台 " + version + " · " + osName
}

// Scopes the client asks for. "studio" is the desktop scope (handraw-web W1).
// Scopes requested at device login. /api/economy and /api/me/level are
// readable by any device token, so no extra scope is needed for balances.
var Scopes = []string{"publish", "library", "studio"}

type optionalEndpointCache struct {
	mu     sync.Mutex
	status map[string]int
}

func (oc *optionalEndpointCache) get(key string) (int, bool) {
	if oc == nil {
		return 0, false
	}
	oc.mu.Lock()
	defer oc.mu.Unlock()
	st, ok := oc.status[key]
	return st, ok
}

func (oc *optionalEndpointCache) remember(key string, status int) {
	if oc == nil {
		return
	}
	oc.mu.Lock()
	defer oc.mu.Unlock()
	if oc.status == nil {
		oc.status = map[string]int{}
	}
	oc.status[key] = status
}

type Client struct {
	HTTP      *http.Client
	MediaHTTP *http.Client
	Version   string
	base      func() string
	optCache  *optionalEndpointCache
}

func New(version string) *Client {
	return &Client{
		HTTP:      netutil.NewClient(60 * time.Second),
		MediaHTTP: &http.Client{Timeout: 5 * time.Minute, Transport: netutil.NewMediaTransport()},
		Version:   version,
		base:      func() string { return strings.TrimRight(settings.Get().SiteBase, "/") },
		optCache:  &optionalEndpointCache{status: map[string]int{}},
	}
}

func (c *Client) transport() http.RoundTripper {
	if c != nil && c.HTTP != nil && c.HTTP.Transport != nil {
		return c.HTTP.Transport
	}
	return netutil.SharedTransport()
}

// mediaTransport returns a dedicated HTTP transport for image downloads so
// gallery/home thumbnail bursts never head-of-line block JSON API calls on a
// shared HTTP/2 connection (#321).
func (c *Client) mediaTransport() http.RoundTripper {
	if c != nil && c.HTTP != nil && c.HTTP.Transport != nil && c.HTTP.Transport != netutil.SharedTransport() {
		return c.HTTP.Transport
	}
	if c != nil && c.MediaHTTP != nil && c.MediaHTTP.Transport != nil {
		return c.MediaHTTP.Transport
	}
	return c.transport()
}

// NewWithBase is for tests.
func NewWithBase(base, version string) *Client {
	c := New(version)
	c.base = func() string { return strings.TrimRight(base, "/") }
	return c
}

func (c *Client) Base() string { return c.base() }

// APIError carries the site's error code and message.
type APIError struct {
	Status     int    `json:"status"`
	Code       string `json:"code"`
	Message    string `json:"message"`
	RetryAfter int    `json:"retryAfter,omitempty"`
	Raw        []byte `json:"-"`
}

func parseRetryAfterSeconds(raw string) int {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0
	}
	if n, err := strconv.Atoi(s); err == nil {
		if n < 0 {
			return 0
		}
		return n
	}
	if t, err := http.ParseTime(s); err == nil {
		sec := int(time.Until(t).Seconds())
		if sec > 0 {
			return sec
		}
	}
	return 0
}

func (e *APIError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return fmt.Sprintf("网站返回 %d %s", e.Status, e.Code)
}

// NetworkError represents a transport-level timeout or connectivity failure
// talking to the website so local handlers can return 504/502 instead of 500 (#414).
type NetworkError struct {
	Timeout bool
	Message string
	Err     error
}

func (e *NetworkError) Error() string { return e.Message }
func (e *NetworkError) Unwrap() error { return e.Err }

func isTimeoutError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

var ErrNotLoggedIn = &APIError{Status: 401, Code: "login_required", Message: "请先登录手绘风账号"}

func IsAuthError(err error) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.Status == 401
}

func (c *Client) token() string {
	t, _ := secrets.Get(secrets.SiteToken)
	return t
}

func (c *Client) LoggedIn() bool { return c.token() != "" }

// TokenFingerprint returns a short non-reversible hash of the current site token
// (or "anon" when logged out) so per-user caches never bleed across account switches (#207).
func (c *Client) TokenFingerprint() string {
	tok := strings.TrimSpace(c.token())
	if tok == "" {
		return "anon"
	}
	sum := sha256.Sum256([]byte(tok))
	return hex.EncodeToString(sum[:8])
}

// Do performs a JSON request. body may be nil. out may be nil.
func (c *Client) Do(ctx context.Context, method, path string, body, out any) error {
	return c.do(ctx, method, path, body, out, true)
}

// Public performs a request without the token.
func (c *Client) Public(ctx context.Context, method, path string, body, out any) error {
	return c.do(ctx, method, path, body, out, false)
}

func (c *Client) do(ctx context.Context, method, path string, body, out any, auth bool) error {
	var bodyBytes []byte
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		bodyBytes = b
	}
	var tok string
	if auth {
		tok = c.token()
		if tok == "" {
			return ErrNotLoggedIn
		}
	}

	var resp *http.Response
	var data []byte
	var err error
	isIdempotent := method == http.MethodGet || method == http.MethodHead
	for attempt := 0; attempt < 2; attempt++ {
		var rd io.Reader
		if bodyBytes != nil {
			rd = bytes.NewReader(bodyBytes)
		}
		req, rErr := http.NewRequestWithContext(ctx, method, c.base()+path, rd)
		if rErr != nil {
			return rErr
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", "handraw-client/"+c.Version)
		req.Header.Set("X-Handraw-Client", "desktop/"+c.Version)
		if bodyBytes != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if auth {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		resp, err = c.HTTP.Do(req)
		if err != nil {
			if attempt == 0 && ctx.Err() == nil && netutil.IsTransientReset(err) {
				if tr, ok := c.transport().(*http.Transport); ok {
					tr.CloseIdleConnections()
				}
				select {
				case <-ctx.Done():
					return &NetworkError{
						Timeout: isTimeoutError(ctx.Err()),
						Message: fmt.Sprintf("无法连接网站：%v", ctx.Err()),
						Err:     ctx.Err(),
					}
				case <-time.After(250 * time.Millisecond):
				}
				continue
			}
			if friendly := netutil.FriendlyNetworkError(err); friendly != "" {
				return &NetworkError{
					Timeout: isTimeoutError(err),
					Message: fmt.Sprintf("无法连接网站：%s（%v）", friendly, err),
					Err:     err,
				}
			}
			return &NetworkError{
				Timeout: isTimeoutError(err),
				Message: fmt.Sprintf("无法连接网站：%v", err),
				Err:     err,
			}
		}

		data, err = io.ReadAll(io.LimitReader(resp.Body, 64<<20))
		resp.Body.Close()
		if err != nil {
			if attempt == 0 && isIdempotent && ctx.Err() == nil {
				c.CloseIdleConnections()
				select {
				case <-ctx.Done():
					return &NetworkError{
						Timeout: isTimeoutError(ctx.Err()),
						Message: fmt.Sprintf("无法连接网站：%v", ctx.Err()),
						Err:     ctx.Err(),
					}
				case <-time.After(250 * time.Millisecond):
				}
				continue
			}
			return &NetworkError{
				Timeout: isTimeoutError(err),
				Message: fmt.Sprintf("读取云端响应中断：%v，请稍后重试", err),
				Err:     err,
			}
		}

		// Guard against empty or mid-stream truncated 2xx JSON responses (especially
		// when callers pass *json.RawMessage and later run json.Unmarshal, #992).
		if resp.StatusCode < 400 && out != nil && resp.StatusCode != http.StatusNoContent {
			trimmed := bytes.TrimSpace(data)
			_, isRaw := out.(*json.RawMessage)
			if (isRaw && (len(trimmed) == 0 || !json.Valid(trimmed))) || (!isRaw && len(trimmed) > 0 && !json.Valid(trimmed)) {
				if attempt == 0 && isIdempotent && ctx.Err() == nil {
					c.CloseIdleConnections()
					select {
					case <-ctx.Done():
						return &NetworkError{
							Timeout: isTimeoutError(ctx.Err()),
							Message: fmt.Sprintf("无法连接网站：%v", ctx.Err()),
							Err:     ctx.Err(),
						}
					case <-time.After(250 * time.Millisecond):
					}
					continue
				}
				return &NetworkError{
					Message: "云端服务返回数据不完整，请稍后重试",
				}
			}
		}
		break
	}
	if resp.StatusCode >= 400 {
		ae := &APIError{Status: resp.StatusCode}
		var e struct {
			Error     any    `json:"error"`
			Code      string `json:"code"`
			ErrorCode string `json:"errorCode"`
			Message   string `json:"message"`
			Detail    any    `json:"detail"`
		}
		if json.Unmarshal(data, &e) == nil {
			ae.Code = firstNonEmpty(e.Code, e.ErrorCode)
			switch v := e.Error.(type) {
			case string:
				if ae.Code == "" && isDeterministicRejectionCode(v) {
					ae.Code = strings.TrimSpace(v)
				} else {
					ae.Message = v
				}
			case map[string]any:
				if m, ok := v["message"].(string); ok {
					ae.Message = m
				}
				if cd, ok := v["code"].(string); ok && ae.Code == "" {
					ae.Code = cd
				}
			}
			var detailStr string
			switch dv := e.Detail.(type) {
			case string:
				detailStr = dv
			case map[string]any:
				if cd, ok := dv["code"].(string); ok && ae.Code == "" {
					ae.Code = cd
				}
				if cd, ok := dv["errorCode"].(string); ok && ae.Code == "" {
					ae.Code = cd
				}
				if errStr, ok := dv["error"].(string); ok {
					if ae.Code == "" && isDeterministicRejectionCode(errStr) {
						ae.Code = strings.TrimSpace(errStr)
					} else if detailStr == "" {
						detailStr = errStr
					}
				}
				if m, ok := dv["message"].(string); ok && m != "" {
					detailStr = m
				}
			}
			if ae.Message == "" {
				ae.Message = firstNonEmpty(e.Message, detailStr)
			}
		}
		ae.Raw = append([]byte(nil), data...)
		if resp.StatusCode == http.StatusTooManyRequests {
			if ra := parseRetryAfterSeconds(resp.Header.Get("Retry-After")); ra > 0 {
				ae.RetryAfter = ra
			}
			if ae.Code == "" {
				ae.Code = "rate_limited"
			}
			if ae.Message == "" {
				ae.Message = "请求过于频繁，请稍后再试"
			}
		}
		if cfCode, cfMsg := friendlyCloudflareError(resp.StatusCode, ae.Message, data); cfMsg != "" {
			if ae.Code == "" {
				ae.Code = cfCode
			}
			ae.Message = cfMsg
		}
		if ae.Message == "" {
			ae.Message = fmt.Sprintf("网站返回 %d", resp.StatusCode)
		}
		return ae
	}
	if out != nil && len(data) > 0 {
		if raw, ok := out.(*json.RawMessage); ok {
			*raw = append((*raw)[:0], data...)
			return nil
		}
		if err := json.Unmarshal(data, out); err != nil {
			return fmt.Errorf("网站返回无法解析：%w", err)
		}
	}
	return nil
}

func friendlyCloudflareError(status int, msg string, body []byte) (string, string) {
	combined := strings.ToLower(msg + "\n" + string(body[:min(len(body), 4096)]))
	isTimeoutText := strings.Contains(combined, "origin web server did not respond to cloudflare") ||
		strings.Contains(combined, "error 524") ||
		strings.Contains(combined, "a timeout occurred")
	if status == 524 || isTimeoutText {
		return "upstream_timeout", "上游数据源响应超时（Cloudflare 524）：接口当前负载较高、处理时间过长，本次未扣费，请稍后重试（相同关键词重试不会重复扣费）"
	}
	isInvalidOriginText := strings.Contains(combined, "origin web server returned an invalid or incomplete response to cloudflare") ||
		strings.Contains(combined, "web server returned an unknown error") ||
		strings.Contains(combined, "error 520")
	if status == 520 || isInvalidOriginText {
		return "upstream_unavailable", "云端数据服务暂时波动（Cloudflare 502/520）：上游连接意外中断，本次未扣费，请稍后重试"
	}
	if status == 522 || (strings.Contains(combined, "connection timed out") && strings.Contains(combined, "cloudflare")) {
		return "upstream_timeout", "连接官网上游节点超时（Cloudflare 522），本次未扣费，请稍后重试"
	}
	if status >= 520 && status <= 526 {
		return "upstream_unavailable", fmt.Sprintf("官网网关暂时异常（Cloudflare %d），本次未扣费，请稍后重试", status)
	}
	if status == http.StatusBadGateway || status == http.StatusServiceUnavailable || status == http.StatusGatewayTimeout {
		isRawGatewayNoise := strings.Contains(combined, "cloudflare") ||
			strings.Contains(combined, "<html") ||
			strings.Contains(combined, "<!doctype") ||
			strings.Contains(combined, "bad gateway") ||
			strings.Contains(combined, "service unavailable") ||
			strings.Contains(combined, "gateway timeout") ||
			strings.TrimSpace(msg) == ""
		if isRawGatewayNoise {
			return "upstream_unavailable", fmt.Sprintf("云端数据服务暂时繁忙（HTTP %d），本次未扣费，请稍后重试", status)
		}
	}
	return "", ""
}

// CloseIdleConnections drops pooled keep-alive sockets before an idempotent retry.
func (c *Client) CloseIdleConnections() {
	if c == nil {
		return
	}
	if tr, ok := c.transport().(*http.Transport); ok {
		tr.CloseIdleConnections()
	}
}

func isDeterministicRejectionCode(code string) bool {
	switch strings.ToLower(strings.TrimSpace(code)) {
	case "content_policy",
		"content_policy_rejected",
		"request_rejected",
		"asset_locked",
		"resource_locked",
		"insufficient_credits",
		"insufficient_cash",
		"insufficient_ai_bonus",
		"quote_expired",
		"quote_required",
		"quota_changed",
		"token_scope_denied",
		"login_required",
		"invalid_request",
		"messages_too_large",
		"too_many_messages",
		"too_many_images",
		"empty_messages",
		"invalid_messages",
		"invalid_role",
		"invalid_content_part_type",
		"invalid_tools",
		"too_many_tools",
		"tools_too_large",
		"invalid_image_url",
		"upstream_bad_params",
		"upstream_empty_result",
		"upstream_wechat_unavailable",
		"upstream_insufficient_points",
		"upstream_auth_failed",
		"upstream_not_configured",
		// handraw-web already performs server-side transient upstream retries (#1082)
		// before emitting structured JSON 502 code="upstream_error". Raw gateway/CF
		// 502/52x errors map to "upstream_unavailable" / "upstream_timeout" above (#973).
		"upstream_error":
		return true
	}
	return false
}

// IsDeterministicAPIError reports whether err is a known deterministic API
// rejection (e.g. content_policy or request_rejected returned with HTTP 502)
// that must never be retried as a transient gateway outage.
func IsDeterministicAPIError(err error) bool {
	if err == nil {
		return false
	}
	var ae *APIError
	return errors.As(err, &ae) && isDeterministicRejectionCode(ae.Code)
}

// IsTransientGatewayError reports whether err is a transient network or gateway
// failure (502/503/504/520-526) safe to retry when an Idempotency-Key is supplied.
func IsTransientGatewayError(err error) bool {
	if err == nil {
		return false
	}
	if IsDeterministicAPIError(err) {
		return false
	}
	var ne *NetworkError
	if errors.As(err, &ne) {
		return true
	}
	var ae *APIError
	if errors.As(err, &ae) {
		if ae.Code == "upstream_timeout" || ae.Code == "upstream_unavailable" {
			return true
		}
		switch ae.Status {
		case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout,
			520, 521, 522, 523, 524, 525, 526:
			return true
		}
	}
	return false
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

// Fetch downloads a site resource (an image URL or /generated path) with the token.
// needsToken reports whether a site path is private media or an API call.
func needsToken(p string) bool {
	for _, prefix := range []string{"/images/", "/assets/", "/data/"} {
		if strings.HasPrefix(p, prefix) {
			return false
		}
	}
	return true
}

// WithOriginalQuery ensures same-origin /generated/ and /uploads/ media URLs
// explicitly request the lossless full-resolution original (`original=1`) rather
// than handraw-web's 1600px display WebP derivative (#218).
func WithOriginalQuery(base, ref string) string {
	raw := strings.TrimSpace(ref)
	if raw == "" {
		return raw
	}
	isRel := strings.HasPrefix(raw, "/")
	uStr := raw
	if isRel {
		uStr = strings.TrimRight(base, "/") + raw
	}
	pu, err := url.Parse(uStr)
	if err != nil {
		return raw
	}
	bu, err := url.Parse(strings.TrimRight(base, "/"))
	if err != nil || bu == nil {
		return raw
	}
	sameOrigin := strings.EqualFold(pu.Scheme, bu.Scheme) && strings.EqualFold(pu.Host, bu.Host)
	if !sameOrigin {
		return raw
	}
	if !strings.HasPrefix(pu.Path, "/generated/") && !strings.HasPrefix(pu.Path, "/uploads/") {
		return raw
	}
	q := pu.Query()
	q.Del("w")
	if q.Get("original") == "" && q.Get("download") == "" {
		q.Set("original", "1")
	}
	pu.RawQuery = q.Encode()
	if isRel {
		if pu.RawQuery != "" {
			return pu.Path + "?" + pu.RawQuery
		}
		return pu.Path
	}
	return pu.String()
}

// IsOriginalUpgradable reports whether ref is a same-origin /generated/ or
// /uploads/ media URL that serves a lightweight WebP display variant by default
// and can be upgraded to the lossless full-resolution original via ?original=1 (#305).
func IsOriginalUpgradable(base, ref string) bool {
	raw := strings.TrimSpace(ref)
	if raw == "" {
		return false
	}
	return WithOriginalQuery(base, raw) != raw
}

// FetchOriginal downloads a site image with `?original=1` appended on same-origin
// /generated/ and /uploads/ paths so 2K/4K outputs are never downscaled to display WebP (#218).
func (c *Client) FetchOriginal(ctx context.Context, ref string) ([]byte, string, error) {
	return c.Fetch(ctx, WithOriginalQuery(c.base(), ref))
}

func (c *Client) Fetch(ctx context.Context, ref string) ([]byte, string, error) {
	u := ref
	if strings.HasPrefix(ref, "/") {
		u = c.base() + ref
	}
	pu, err := url.Parse(u)
	if err != nil {
		return nil, "", err
	}
	// Only send the token to the exact same scheme + host as siteBase, and only
	// where it is needed: prevents plaintext http:// downgrade leaks (#179).
	bu, _ := url.Parse(c.base())
	sameOrigin := func(target *url.URL) bool {
		return bu != nil && target != nil &&
			strings.EqualFold(target.Scheme, bu.Scheme) &&
			strings.EqualFold(target.Host, bu.Host)
	}
	mt := c.mediaTransport()
	fetchTimeout := 5 * time.Minute
	if c != nil && c.MediaHTTP != nil && c.MediaHTTP.Timeout > 0 {
		fetchTimeout = c.MediaHTTP.Timeout
	}
	hc := &http.Client{
		Timeout:   fetchTimeout,
		Transport: mt,
		CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("重定向次数过多")
			}
			if !sameOrigin(r.URL) || !needsToken(r.URL.Path) {
				r.Header.Del("Authorization")
			}
			return nil
		},
	}
	closeIdleMediaConns := func() {
		if ic, ok := mt.(interface{ CloseIdleConnections() }); ok && ic != nil {
			ic.CloseIdleConnections()
		}
	}
	var resp *http.Response
	retryDelays := []time.Duration{350 * time.Millisecond, 1000 * time.Millisecond}
	timeoutRetried := false
	for attempt := 0; attempt <= len(retryDelays); attempt++ {
		req, rErr := http.NewRequestWithContext(ctx, "GET", u, nil)
		if rErr != nil {
			return nil, "", rErr
		}
		req.Header.Set("User-Agent", "handraw-client/"+c.Version)
		req.Header.Set("Accept", "image/webp,image/png,image/jpeg,image/gif,image/*;q=0.8,*/*;q=0.5")
		if sameOrigin(pu) && needsToken(pu.Path) {
			if tok := c.token(); tok != "" {
				req.Header.Set("Authorization", "Bearer "+tok)
			}
		}
		resp, err = hc.Do(req)
		if err != nil {
			if ctx.Err() == nil && isTimeoutError(err) {
				// Evict stalled/zombie TCP sockets on timeout and retry ONCE on a fresh
				// connection so transient Cloudflare/ISP stalls recover cleanly (#906).
				closeIdleMediaConns()
				if !timeoutRetried && attempt < len(retryDelays) {
					timeoutRetried = true
					select {
					case <-ctx.Done():
						return nil, "", ctx.Err()
					case <-time.After(200 * time.Millisecond):
					}
					continue
				}
				return nil, "", err
			}
			if attempt < len(retryDelays) && ctx.Err() == nil && netutil.IsTransientReset(err) {
				closeIdleMediaConns()
				select {
				case <-ctx.Done():
					return nil, "", ctx.Err()
				case <-time.After(retryDelays[attempt]):
				}
				continue
			}
			return nil, "", err
		}
		// Retry transient gateway/reload errors (502/503/504) during deploys or CDN hiccups (#262).
		if (resp.StatusCode == http.StatusBadGateway || resp.StatusCode == http.StatusServiceUnavailable || resp.StatusCode == http.StatusGatewayTimeout) && attempt < len(retryDelays) && ctx.Err() == nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
			select {
			case <-ctx.Done():
				return nil, "", ctx.Err()
			case <-time.After(retryDelays[attempt]):
			}
			continue
		}
		if resp.StatusCode >= 400 {
			retryAfter := parseRetryAfterSeconds(resp.Header.Get("Retry-After"))
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
			return nil, "", &APIError{
				Status:     resp.StatusCode,
				RetryAfter: retryAfter,
				Message:    fmt.Sprintf("下载图片失败：%d", resp.StatusCode),
			}
		}
		b, readErr := io.ReadAll(io.LimitReader(resp.Body, 80<<20))
		ct := resp.Header.Get("Content-Type")
		_ = resp.Body.Close()
		if readErr != nil {
			if ctx.Err() == nil && isTimeoutError(readErr) {
				closeIdleMediaConns()
				if !timeoutRetried && attempt < len(retryDelays) {
					timeoutRetried = true
					select {
					case <-ctx.Done():
						return nil, "", ctx.Err()
					case <-time.After(200 * time.Millisecond):
					}
					continue
				}
				return nil, "", readErr
			}
			// Retry mid-body TCP/TLS/HTTP2 stream resets on a fresh connection (#952).
			if attempt < len(retryDelays) && ctx.Err() == nil && netutil.IsTransientReset(readErr) {
				closeIdleMediaConns()
				select {
				case <-ctx.Done():
					return nil, "", ctx.Err()
				case <-time.After(retryDelays[attempt]):
				}
				continue
			}
			return nil, "", readErr
		}
		return b, ct, nil
	}
	return nil, "", err
}

// ---------- device authorization ----------

type DeviceStart struct {
	DeviceCode      string `json:"deviceCode"`
	UserCode        string `json:"userCode"`
	VerificationURL string `json:"verificationUrl"`
	ExpiresIn       int    `json:"expiresIn"`
	Interval        int    `json:"interval"`
}

func (c *Client) StartDevice(ctx context.Context) (DeviceStart, error) {
	var out DeviceStart
	err := c.Public(ctx, "POST", "/api/auth/device", map[string]any{
		"clientName": ClientName(c.Version),
		"scopes":     Scopes,
		"platform":   runtime.GOOS + "/" + runtime.GOARCH,
		"client":     "desktop",
	}, &out)
	if err != nil {
		var ae *APIError
		// A site that doesn't know "studio" yet: fall back to the Skill scopes.
		if errors.As(err, &ae) && ae.Code == "invalid_scope" {
			err = c.Public(ctx, "POST", "/api/auth/device", map[string]any{
				"clientName": ClientName(c.Version),
				"scopes":     []string{"publish", "library"},
			}, &out)
		}
	}
	if err == nil && strings.HasPrefix(out.VerificationURL, "/") {
		out.VerificationURL = c.base() + out.VerificationURL
	}
	return out, err
}

type User struct {
	ID          any    `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"displayName"`
	AvatarURL   string `json:"avatarUrl"`
	Role        string `json:"role"`
}

type TokenResult struct {
	Token  string   `json:"token"`
	Scopes []string `json:"scopes"`
	User   User     `json:"user"`
}

// PollDevice exchanges the device code once. Pending returns ("", nil, code).
func (c *Client) PollDevice(ctx context.Context, deviceCode string) (*TokenResult, string, error) {
	var out TokenResult
	err := c.Public(ctx, "POST", "/api/auth/device/token", map[string]any{"deviceCode": deviceCode}, &out)
	if err != nil {
		var ae *APIError
		if errors.As(err, &ae) && ae.Status == 400 {
			switch ae.Code {
			case "authorization_pending", "slow_down":
				return nil, ae.Code, nil
			case "access_denied":
				return nil, ae.Code, errors.New("已在网页上拒绝授权")
			case "expired_token":
				return nil, ae.Code, errors.New("授权码已过期，请重新登录")
			}
		}
		return nil, "", err
	}
	return &out, "ok", nil
}

func (c *Client) Me(ctx context.Context) (map[string]any, error) {
	var out map[string]any
	err := c.Do(ctx, "GET", "/api/auth/me", nil, &out)
	return out, err
}

// ---------- economy ----------

func (c *Client) Economy(ctx context.Context) (json.RawMessage, error) {
	var out json.RawMessage
	err := c.Do(ctx, "GET", "/api/economy", nil, &out)
	return out, err
}

// Level is the signed-in user's creator level (handraw-web #376/#377).
func (c *Client) Level(ctx context.Context) (json.RawMessage, error) {
	var out json.RawMessage
	err := c.Do(ctx, "GET", "/api/me/level", nil, &out)
	return out, err
}

func (c *Client) PublicModels(ctx context.Context) (json.RawMessage, error) {
	var out json.RawMessage
	err := c.Public(ctx, "GET", "/api/economy/public-models", nil, &out)
	return out, err
}

// StudioConfig is the subset of /api/studio/config used to align desktop
// concurrency with the site's per-user inflight limit (#154).
type StudioConfig struct {
	MaxInflightPerUser int `json:"maxInflightPerUser"`
}

func (c *Client) StudioConfig(ctx context.Context) (StudioConfig, error) {
	var out StudioConfig
	err := c.Public(ctx, "GET", "/api/studio/config", nil, &out)
	return out, err
}

// Quote prices a list of items: [{model, resolution, quality, count}…].
func (c *Client) Quote(ctx context.Context, items []map[string]any) (json.RawMessage, error) {
	var out json.RawMessage
	err := c.Do(ctx, "POST", "/api/studio/quote", map[string]any{"items": items}, &out)
	return out, err
}

// ---------- generation ----------

// GenerateResult is the subset of /api/studio/generate the client uses.
type GenerateResult struct {
	OK                 bool     `json:"ok"`
	GenID              string   `json:"genId"`
	RequestID          string   `json:"requestId"`
	TaskID             string   `json:"taskId"`
	Status             string   `json:"status"`
	Images             []string `json:"images"`
	Error              string   `json:"error"`
	FinalPrompt        string   `json:"finalPrompt"`
	CostType           string   `json:"costType"`
	AmountCents        int      `json:"amountCents"`
	FreeQuotaRemaining int      `json:"freeQuotaRemaining"`
	Idempotent         bool     `json:"idempotent"`
	WorkID             string   `json:"workId"`
	WorkURL            string   `json:"workUrl"`
	WorkPrice          int      `json:"workPrice"`
}

// Generate submits one image. body follows the site's studio contract; the
// client always sends requestId (idempotency) and creationSource.
func (c *Client) Generate(ctx context.Context, body map[string]any) (GenerateResult, error) {
	var out GenerateResult
	c2 := *c
	c2.HTTP = &http.Client{Timeout: 6 * time.Minute, Transport: c.transport()}
	err := c2.Do(ctx, "POST", "/api/studio/generate", body, &out)
	return out, err
}

// Task looks a generation up by task id or request id (resume after restart).
func (c *Client) Task(ctx context.Context, taskID, requestID string) (GenerateResult, error) {
	q := url.Values{}
	if taskID != "" {
		q.Set("id", taskID)
	}
	if requestID != "" {
		q.Set("requestId", requestID)
	}
	var out GenerateResult
	err := c.Do(ctx, "GET", "/api/studio/tasks?"+q.Encode(), nil, &out)
	return out, err
}

// UploadRef uploads a reference image data URL to /api/studio/uploads with
// cat="import" (internal ref pool: does not pollute the user's asset library
// and is deduplicated server-side by SHA-256) and returns the hosted /uploads/...
// URL so subsequent generations avoid re-uploading large base64 payloads (#305).
func (c *Client) UploadRef(ctx context.Context, dataURL, name string) (string, error) {
	const endpoint = "/api/studio/uploads"
	cacheKey := c.Base() + "|" + endpoint
	if st, ok := c.optCache.get(cacheKey); ok {
		return "", &APIError{Status: st, Code: "endpoint_unavailable", Message: "网站暂未开放参考图上传端点"}
	}
	if strings.TrimSpace(name) == "" {
		name = "参考图"
	}
	var out struct {
		URL   string `json:"url"`
		Image string `json:"image"`
		Path  string `json:"path"`
	}
	c2 := *c
	c2.HTTP = &http.Client{Timeout: 65 * time.Second, Transport: c.transport()}
	err := c2.Do(ctx, "POST", endpoint, map[string]any{
		"dataUrl": dataURL,
		"nameZh":  name,
		"cat":     "import",
	}, &out)
	if err != nil {
		var ae *APIError
		if errors.As(err, &ae) && (ae.Status == 403 || ae.Status == 404) {
			c.optCache.remember(cacheKey, ae.Status)
		}
		return "", err
	}
	hosted := strings.TrimSpace(firstNonEmpty(out.URL, out.Image, out.Path))
	if hosted == "" {
		return "", errors.New("网站未返回参考图 URL")
	}
	return hosted, nil
}

// ---------- planning (free on the site) ----------

func (c *Client) ArticlePlan(ctx context.Context, body map[string]any) (json.RawMessage, error) {
	const endpoint = "/api/studio/article-plan"
	cacheKey := c.Base() + "|" + endpoint
	if st, ok := c.optCache.get(cacheKey); ok {
		return nil, &APIError{Status: st, Code: "endpoint_unavailable", Message: "网站暂未开放该专用端点"}
	}
	var out json.RawMessage
	c2 := *c
	c2.HTTP = &http.Client{Timeout: 4 * time.Minute, Transport: c.transport()}
	err := c2.Do(ctx, "POST", endpoint, body, &out)
	var ae *APIError
	if errors.As(err, &ae) && (ae.Status == 403 || ae.Status == 404) {
		c.optCache.remember(cacheKey, ae.Status)
	}
	return out, err
}

func (c *Client) BatchPlan(ctx context.Context, body map[string]any) (json.RawMessage, error) {
	const endpoint = "/api/studio/batch-plan"
	cacheKey := c.Base() + "|" + endpoint
	if st, ok := c.optCache.get(cacheKey); ok {
		return nil, &APIError{Status: st, Code: "endpoint_unavailable", Message: "网站暂未开放该专用端点"}
	}
	var out json.RawMessage
	c2 := *c
	c2.HTTP = &http.Client{Timeout: 4 * time.Minute, Transport: c.transport()}
	err := c2.Do(ctx, "POST", endpoint, body, &out)
	var ae *APIError
	if errors.As(err, &ae) && (ae.Status == 403 || ae.Status == 404) {
		c.optCache.remember(cacheKey, ae.Status)
	}
	return out, err
}

func (c *Client) ChatPlan(ctx context.Context, body map[string]any) (json.RawMessage, error) {
	var out json.RawMessage
	c2 := *c
	c2.HTTP = &http.Client{Timeout: 4 * time.Minute, Transport: c.transport()}
	err := c2.Do(ctx, "POST", "/api/studio/chat-plan", body, &out)
	return out, err
}

// AnalyzeStyle (W8): reference images -> visual-language traits + nearest styles.
func (c *Client) AnalyzeStyle(ctx context.Context, images []string, purpose string, model ...string) (json.RawMessage, error) {
	const endpoint = "/api/studio/analyze-style"
	cacheKey := c.Base() + "|" + endpoint
	if st, ok := c.optCache.get(cacheKey); ok {
		return nil, &APIError{Status: st, Code: "endpoint_unavailable", Message: "网站暂未开放该专用端点"}
	}
	var out json.RawMessage
	c2 := *c
	c2.HTTP = &http.Client{Timeout: 3 * time.Minute, Transport: c.transport()}
	body := map[string]any{"images": images, "purpose": purpose}
	if len(model) > 0 && strings.TrimSpace(model[0]) != "" {
		body["model"] = strings.TrimSpace(model[0])
	}
	err := c2.Do(ctx, "POST", endpoint, body, &out)
	var ae *APIError
	if errors.As(err, &ae) && (ae.Status == 403 || ae.Status == 404) {
		c.optCache.remember(cacheKey, ae.Status)
	}
	return out, err
}

// CanvasAssistant (W10): one sentence -> {nodes, edges}.
func (c *Client) CanvasAssistant(ctx context.Context, body map[string]any) (json.RawMessage, error) {
	const endpoint = "/api/studio/canvas-assistant"
	cacheKey := c.Base() + "|" + endpoint
	if st, ok := c.optCache.get(cacheKey); ok {
		return nil, &APIError{Status: st, Code: "endpoint_unavailable", Message: "网站暂未开放该专用端点"}
	}
	var out json.RawMessage
	c2 := *c
	c2.HTTP = &http.Client{Timeout: 3 * time.Minute, Transport: c.transport()}
	err := c2.Do(ctx, "POST", endpoint, body, &out)
	var ae *APIError
	if errors.As(err, &ae) && (ae.Status == 403 || ae.Status == 404) {
		c.optCache.remember(cacheKey, ae.Status)
	}
	return out, err
}

// ---------- unified model-agnostic text/vision AI gateway ----------

type AIChatToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type AIChatRequest struct {
	Capability   string   `json:"capability,omitempty"` // "text" | "vision" | "auto"
	Model        string   `json:"model,omitempty"`      // optional explicit public site model ID (e.g. "gemini-helium"); omitted for auto-routing
	System       string   `json:"system,omitempty"`
	Messages     any      `json:"messages"`
	Tools        any      `json:"tools,omitempty"`
	ToolChoice   any      `json:"toolChoice,omitempty"`
	JSONMode     bool     `json:"jsonMode,omitempty"`
	Temperature  *float64 `json:"temperature,omitempty"`
	MaxTokens    int      `json:"maxTokens,omitempty"`
	FeatureScope string   `json:"featureScope,omitempty"`
}

type AIChatResult struct {
	OK           bool             `json:"ok"`
	Capability   string           `json:"capability"`
	Model        string           `json:"model,omitempty"`
	Service      string           `json:"service"`
	Content      string           `json:"content"`
	Text         string           `json:"text"`
	ToolCalls    []AIChatToolCall `json:"toolCalls"`
	FinishReason string           `json:"finishReason"`
	Usage        map[string]any   `json:"usage,omitempty"`
	Billing      map[string]any   `json:"billing,omitempty"`
}

// AIChat invokes the website's unified text/vision AI gateway (/api/ai/chat).
// When req.Model is empty, the website auto-routes by capability without model pinning.
func (c *Client) AIChat(ctx context.Context, req AIChatRequest) (AIChatResult, error) {
	var out AIChatResult
	c2 := *c
	c2.HTTP = &http.Client{Timeout: 3 * time.Minute, Transport: c.transport()}
	err := c2.Do(ctx, "POST", "/api/ai/chat", req, &out)
	return out, err
}

// ---------- passthrough reads ----------

// Get is a generic authenticated GET returning raw JSON.
func (c *Client) Get(ctx context.Context, path string) (json.RawMessage, error) {
	var out json.RawMessage
	err := c.Do(ctx, "GET", path, nil, &out)
	return out, err
}

// GetPublic is a generic unauthenticated GET returning raw JSON.
func (c *Client) GetPublic(ctx context.Context, path string) (json.RawMessage, error) {
	var out json.RawMessage
	err := c.Public(ctx, "GET", path, nil, &out)
	return out, err
}

func (c *Client) Send(ctx context.Context, method, path string, body any) (json.RawMessage, error) {
	var out json.RawMessage
	err := c.Do(ctx, method, path, body, &out)
	return out, err
}
