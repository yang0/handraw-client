package viral

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// PackConfig defines the schema for driver="pack" (static local or mirrored JSON datasets).
type PackConfig struct {
	DataFile  string            `json:"dataFile,omitempty"` // default: items.json
	RemoteURL string            `json:"remoteUrl,omitempty"`
	Mirrors   map[string]string `json:"mirrors,omitempty"`
	ItemsPath string            `json:"itemsPath,omitempty"`
	BriefPath string            `json:"briefPath,omitempty"`
	Defaults  struct {
		Platform    string   `json:"platform,omitempty"`
		ContentType string   `json:"contentType,omitempty"`
		Category    string   `json:"category,omitempty"`
		Tags        []string `json:"tags,omitempty"`
	} `json:"defaults,omitempty"`
	Mapping map[string]string `json:"mapping,omitempty"`
}

func runPackDriver(ctx context.Context, m *SourceManifest, opts RunOptions) (FeedResult, error) {
	var cfg PackConfig
	if err := json.Unmarshal(m.Config, &cfg); err != nil {
		return FeedResult{}, fmt.Errorf("解析 pack 配置失败：%w", err)
	}
	dataFile := strings.TrimSpace(cfg.DataFile)
	if dataFile == "" {
		dataFile = "items.json"
	}
	cleanRel := filepath.Clean(dataFile)
	if filepath.IsAbs(cleanRel) || strings.HasPrefix(cleanRel, "..") {
		return FeedResult{}, fmt.Errorf("非法的 pack 数据文件路径：%q", dataFile)
	}
	localPath := filepath.Join(m.Dir, cleanRel)

	needDownload := opts.ForceFresh
	if !needDownload {
		if _, err := os.Stat(localPath); os.IsNotExist(err) {
			needDownload = true
		}
	}
	if needDownload && (strings.TrimSpace(cfg.RemoteURL) != "" || len(cfg.Mirrors) > 0) {
		if err := downloadPackData(ctx, opts.HTTPClient, cfg, localPath); err != nil {
			if _, statErr := os.Stat(localPath); statErr != nil {
				return FeedResult{}, fmt.Errorf("下载静态数据包失败：%w", err)
			}
		}
	}
	raw, err := os.ReadFile(localPath)
	if err != nil {
		return FeedResult{}, fmt.Errorf("读取数据包文件 %s 失败：%w", dataFile, err)
	}
	mappedCfg := HTTPJSONConfig{
		ItemsPath: cfg.ItemsPath,
		BriefPath: cfg.BriefPath,
		Defaults:  cfg.Defaults,
		Mapping:   cfg.Mapping,
	}
	res, err := MapJSONBytes(raw, mappedCfg, opts)
	if err != nil {
		return FeedResult{}, err
	}
	for i := range res.Items {
		if res.Items[i].Metrics.MetricSource == "" || res.Items[i].Metrics.MetricSource == "api" {
			res.Items[i].Metrics.MetricSource = "pack"
		}
	}
	return res, nil
}

func downloadPackData(ctx context.Context, hc *http.Client, cfg PackConfig, dst string) error {
	var urls []string
	if u := strings.TrimSpace(cfg.Mirrors["gitee"]); u != "" {
		urls = append(urls, u)
	}
	for k, u := range cfg.Mirrors {
		if k == "gitee" {
			continue
		}
		if s := strings.TrimSpace(u); s != "" {
			urls = append(urls, s)
		}
	}
	if u := strings.TrimSpace(cfg.RemoteURL); u != "" {
		urls = append(urls, u)
	}
	var lastErr error
	for _, u := range urls {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			lastErr = err
			continue
		}
		req.Header.Set("User-Agent", "HandrawClient/1.0")
		resp, err := hc.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 24<<20))
		resp.Body.Close()
		if readErr != nil {
			lastErr = readErr
			continue
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			lastErr = fmt.Errorf("HTTP %d (%s)", resp.StatusCode, u)
			continue
		}
		if !json.Valid(body) {
			lastErr = fmt.Errorf("远程返回不是有效 JSON (%s)", u)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		return os.WriteFile(dst, body, 0o600)
	}
	if lastErr == nil {
		return fmt.Errorf("未配置远程数据包地址")
	}
	return lastErr
}
