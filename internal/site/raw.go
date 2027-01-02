package site

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/yang0/handraw-client/internal/netutil"
)

const maxRawResponseBytes = 64 << 20

// GetBytes performs an authenticated GET for raw non-JSON bytes (such as private
// image covers served via /api/library/assets/{uid}/image) without applying
// JSON validation checks (#1005).
func (c *Client) GetBytes(ctx context.Context, path string) ([]byte, error) {
	if !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") {
		return nil, fmt.Errorf("无效的站点相对路径：%q", path)
	}
	tok := c.token()
	if tok == "" {
		return nil, ErrNotLoggedIn
	}
	base := c.base()
	bu, bErr := url.Parse(base)
	if bErr != nil || bu == nil || bu.Scheme == "" || bu.Host == "" {
		return nil, fmt.Errorf("无效的站点地址：%q", base)
	}
	fullURL := base + path
	pu, pErr := url.Parse(fullURL)
	if pErr != nil {
		return nil, pErr
	}
	sameOrigin := func(target *url.URL) bool {
		return target != nil &&
			strings.EqualFold(target.Scheme, bu.Scheme) &&
			strings.EqualFold(target.Host, bu.Host)
	}
	if !sameOrigin(pu) {
		return nil, fmt.Errorf("拒绝跨站请求：%q", path)
	}

	var hc http.Client
	if c != nil && c.HTTP != nil {
		hc = *c.HTTP
	} else {
		hc = http.Client{Timeout: 60 * time.Second, Transport: netutil.SharedTransport()}
	}
	prevRedirect := hc.CheckRedirect
	hc.CheckRedirect = func(r *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("重定向次数过多")
		}
		if !sameOrigin(r.URL) || !needsToken(r.URL.Path) {
			r.Header.Del("Authorization")
		}
		if prevRedirect != nil {
			return prevRedirect(r, via)
		}
		return nil
	}

	var resp *http.Response
	var data []byte
	var err error
	for attempt := 0; attempt < 2; attempt++ {
		req, rErr := http.NewRequestWithContext(ctx, http.MethodGet, fullURL, nil)
		if rErr != nil {
			return nil, rErr
		}
		req.Header.Set("Accept", "*/*")
		req.Header.Set("User-Agent", "handraw-client/"+c.Version)
		req.Header.Set("X-Handraw-Client", "desktop/"+c.Version)
		if needsToken(pu.Path) {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		resp, err = hc.Do(req)
		if err != nil {
			if attempt == 0 && ctx.Err() == nil && netutil.IsTransientReset(err) {
				c.CloseIdleConnections()
				select {
				case <-ctx.Done():
					return nil, &NetworkError{
						Timeout: isTimeoutError(ctx.Err()),
						Message: fmt.Sprintf("无法连接网站：%v", ctx.Err()),
						Err:     ctx.Err(),
					}
				case <-time.After(250 * time.Millisecond):
				}
				continue
			}
			if friendly := netutil.FriendlyNetworkError(err); friendly != "" {
				return nil, &NetworkError{
					Timeout: isTimeoutError(err),
					Message: fmt.Sprintf("无法连接网站：%s（%v）", friendly, err),
					Err:     err,
				}
			}
			return nil, &NetworkError{
				Timeout: isTimeoutError(err),
				Message: fmt.Sprintf("无法连接网站：%v", err),
				Err:     err,
			}
		}

		data, err = io.ReadAll(io.LimitReader(resp.Body, maxRawResponseBytes+1))
		_ = resp.Body.Close()
		if err != nil {
			if attempt == 0 && ctx.Err() == nil {
				c.CloseIdleConnections()
				select {
				case <-ctx.Done():
					return nil, &NetworkError{
						Timeout: isTimeoutError(ctx.Err()),
						Message: fmt.Sprintf("无法连接网站：%v", ctx.Err()),
						Err:     ctx.Err(),
					}
				case <-time.After(250 * time.Millisecond):
				}
				continue
			}
			return nil, &NetworkError{
				Timeout: isTimeoutError(err),
				Message: fmt.Sprintf("读取云端响应中断：%v，请稍后重试", err),
				Err:     err,
			}
		}
		if len(data) > maxRawResponseBytes {
			return nil, &NetworkError{
				Message: "云端返回内容超过大小限制",
			}
		}
		break
	}

	if resp.StatusCode >= 400 {
		return nil, parseRawAPIError(resp, data)
	}
	if resp.StatusCode == http.StatusNoContent {
		return nil, nil
	}
	return data, nil
}

func parseRawAPIError(resp *http.Response, data []byte) *APIError {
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
