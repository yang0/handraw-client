package site

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"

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
