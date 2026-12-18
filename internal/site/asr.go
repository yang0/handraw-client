package site

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/yang0/handraw-client/internal/netutil"
)

// PostMultipartFile uploads a local file + text fields as multipart/form-data to
// an authenticated handraw-web endpoint using the long-timeout MediaHTTP client (#606).
func (c *Client) PostMultipartFile(
	ctx context.Context,
	path string,
	fields map[string]string,
	fileField string,
	filePath string,
	extraHeaders map[string]string,
	out any,
) error {
	tok := c.token()
	if tok == "" {
		return ErrNotLoggedIn
	}
	f, err := os.Open(filePath)
	if err != nil {
		return fmt.Errorf("打开音频文件失败：%w", err)
	}
	defer f.Close()

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range fields {
		if strings.TrimSpace(v) == "" {
			continue
		}
		if err := mw.WriteField(k, v); err != nil {
			return err
		}
	}
	part, err := mw.CreateFormFile(fileField, filepath.Base(filePath))
	if err != nil {
		return err
	}
	if _, err := io.Copy(part, f); err != nil {
		return err
	}
	if err := mw.Close(); err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base()+path, bytes.NewReader(buf.Bytes()))
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("User-Agent", "handraw-client/"+c.Version)
	req.Header.Set("X-Handraw-Client", "desktop/"+c.Version)
	req.Header.Set("Authorization", "Bearer "+tok)
	for k, v := range extraHeaders {
		if strings.TrimSpace(v) != "" {
			req.Header.Set(k, v)
		}
	}

	cli := c.MediaHTTP
	if cli == nil {
		cli = c.HTTP
	}
	resp, err := cli.Do(req)
	if err != nil {
		if friendly := netutil.FriendlyNetworkError(err); friendly != "" {
			return &NetworkError{
				Timeout: isTimeoutError(err),
				Message: friendly,
				Err:     err,
			}
		}
		return &NetworkError{
			Timeout: isTimeoutError(err),
			Message: fmt.Sprintf("无法连接网站：%v", err),
			Err:     err,
		}
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 400 {
		ae := &APIError{Status: resp.StatusCode, Raw: append([]byte(nil), data...)}
		var e struct {
			Error   any    `json:"error"`
			Code    string `json:"code"`
			Message string `json:"message"`
			Detail  string `json:"detail"`
		}
		if json.Unmarshal(data, &e) == nil {
			ae.Code = e.Code
			switch v := e.Error.(type) {
			case string:
				ae.Message = v
			case map[string]any:
				if m, ok := v["message"].(string); ok {
					ae.Message = m
				}
				if cd, ok := v["code"].(string); ok && ae.Code == "" {
					ae.Code = cd
				}
			}
			if ae.Message == "" {
				ae.Message = firstNonEmpty(e.Message, e.Detail)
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

// ASRProgress reports real stage updates during async transcription polling (#623).
type ASRProgress struct {
	Stage      string
	ElapsedSec float64
}

type asyncASRJobResponse struct {
	OK         bool            `json:"ok"`
	JobID      string          `json:"jobId"`
	Status     string          `json:"status"`
	Stage      string          `json:"stage"`
	ElapsedSec float64         `json:"elapsedSec"`
	ErrorCode  string          `json:"errorCode"`
	HTTPStatus int             `json:"httpStatus"`
	Error      string          `json:"error"`
	Result     json.RawMessage `json:"result"`
}

var (
	asrBasePollInterval    = 1500 * time.Millisecond
	asrMinRateLimitBackoff = 3 * time.Second
	asrMaxRateLimitBackoff = 10 * time.Second
)

// TranscribeAudioAsync prefers the async job endpoints (`/api/v1/audio/transcribe/jobs`)
// so long-running Volcengine jobs never hit Cloudflare's 100s synchronous 524 limit,
// falling back cleanly to the legacy synchronous `/api/v1/audio/transcribe` endpoint on 404/405.
func (c *Client) TranscribeAudioAsync(
	ctx context.Context,
	fields map[string]string,
	fileField string,
	filePath string,
	extraHeaders map[string]string,
	out any,
	onProgress func(ASRProgress),
) error {
	emit := func(stage string, elapsed float64) {
		if onProgress != nil {
			onProgress(ASRProgress{Stage: stage, ElapsedSec: elapsed})
		}
	}
	emit("submitting", 0)

	var subResp asyncASRJobResponse
	err := c.PostMultipartFile(ctx, "/api/v1/audio/transcribe/jobs", fields, fileField, filePath, extraHeaders, &subResp)
	if err != nil {
		if ae, ok := err.(*APIError); ok && (ae.Status == http.StatusNotFound || ae.Status == http.StatusMethodNotAllowed) {
			emit("transcribing", 0)
			if err2 := c.PostMultipartFile(ctx, "/api/v1/audio/transcribe", fields, fileField, filePath, extraHeaders, out); err2 != nil {
				return err2
			}
			emit("completed", 0)
			return nil
		}
		return err
	}

	applyResult := func(raw json.RawMessage, elapsed float64) error {
		if out != nil && len(raw) > 0 {
			if rawOut, ok := out.(*json.RawMessage); ok {
				*rawOut = append((*rawOut)[:0], raw...)
			} else if uErr := json.Unmarshal(raw, out); uErr != nil {
				return fmt.Errorf("网站返回无法解析：%w", uErr)
			}
		}
		emit("completed", elapsed)
		return nil
	}

	if subResp.Status == "completed" && len(subResp.Result) > 0 {
		return applyResult(subResp.Result, subResp.ElapsedSec)
	}
	if subResp.Status == "failed" {
		st := subResp.HTTPStatus
		if st == 0 {
			st = http.StatusBadGateway
		}
		return &APIError{
			Status:  st,
			Code:    subResp.ErrorCode,
			Message: firstNonEmpty(subResp.Error, "语音识别处理失败，已退还预扣余额"),
		}
	}
	if strings.TrimSpace(subResp.JobID) == "" {
		return fmt.Errorf("网站未返回有效的语音转写任务 ID")
	}

	emit("transcribing", subResp.ElapsedSec)
	started := time.Now()
	pollURL := "/api/v1/audio/transcribe/jobs/" + url.PathEscape(strings.TrimSpace(subResp.JobID))
	consecutiveErrs := 0
	basePollInterval := asrBasePollInterval
	minRateLimitBackoff := asrMinRateLimitBackoff
	maxRateLimitBackoff := asrMaxRateLimitBackoff
	const maxPollDuration = 5 * time.Minute
	pollInterval := basePollInterval

	for {
		if time.Since(started) > maxPollDuration {
			return &APIError{
				Status:  http.StatusGatewayTimeout,
				Code:    "asr_poll_timeout",
				Message: "语音识别等待超时，请稍后重试（相同音频可继续或自动退费）",
			}
		}
		select {
		case <-ctx.Done():
			return &NetworkError{
				Timeout: isTimeoutError(ctx.Err()),
				Message: "已取消口播稿提取",
				Err:     ctx.Err(),
			}
		case <-time.After(pollInterval):
		}

		var stResp asyncASRJobResponse
		pErr := c.Do(ctx, http.MethodGet, pollURL, nil, &stResp)
		if pErr != nil {
			if ae, ok := pErr.(*APIError); ok {
				if ae.Status == http.StatusUnauthorized || ae.Status == http.StatusForbidden || ae.Status == http.StatusNotFound {
					return pErr
				}
				if ae.Status == http.StatusTooManyRequests {
					// Back off gently without aborting the in-flight job on transient 429 (#670).
					next := pollInterval * 2
					if next < minRateLimitBackoff {
						next = minRateLimitBackoff
					}
					if next > maxRateLimitBackoff {
						next = maxRateLimitBackoff
					}
					pollInterval = next
					emit("transcribing", time.Since(started).Seconds())
					continue
				}
			}
			consecutiveErrs++
			if consecutiveErrs >= 5 {
				return pErr
			}
			emit("transcribing", time.Since(started).Seconds())
			continue
		}
		consecutiveErrs = 0
		pollInterval = basePollInterval

		elapsed := stResp.ElapsedSec
		if elapsed <= 0 {
			elapsed = time.Since(started).Seconds()
		}
		switch stResp.Status {
		case "completed":
			return applyResult(stResp.Result, elapsed)
		case "failed":
			st := stResp.HTTPStatus
			if st == 0 {
				st = http.StatusBadGateway
			}
			return &APIError{
				Status:  st,
				Code:    stResp.ErrorCode,
				Message: firstNonEmpty(stResp.Error, "语音识别处理失败，已退还预扣余额"),
			}
		default:
			emit("transcribing", elapsed)
		}
	}
}
