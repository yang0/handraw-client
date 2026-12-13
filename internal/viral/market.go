package viral

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// MarketSource is one subscribed Format 1 Viral Source Market index URL.
type MarketSource struct {
	ID      string            `json:"id"`
	Name    string            `json:"name"`
	URL     string            `json:"url"`
	Mirrors map[string]string `json:"mirrors,omitempty"`
	Enabled bool              `json:"enabled"`
}

// MarketLocalized mirrors the localized title schema used by galleries & promptpacks.
type MarketLocalized struct {
	Zh string `json:"zh,omitempty"`
	En string `json:"en,omitempty"`
}

func (l MarketLocalized) Label() string {
	return firstNonEmpty(l.Zh, l.En)
}

// MarketEntrySource tells the client how to fetch a source manifest or zip bundle.
type MarketEntrySource struct {
	Type        string            `json:"type"` // manifest | zip
	URL         string            `json:"url"`
	Mirrors     map[string]string `json:"mirrors,omitempty"`
	UpstreamURL string            `json:"upstreamUrl,omitempty"`
}

// MarketEntry describes one installable viral source inside a Format 1 market index.
type MarketEntry struct {
	ID          string            `json:"id"`
	Version     string            `json:"version,omitempty"`
	Name        string            `json:"name"`
	Description string            `json:"description,omitempty"`
	Author      string            `json:"author,omitempty"`
	License     string            `json:"license,omitempty"`
	Homepage    string            `json:"homepage,omitempty"`
	Driver      string            `json:"driver"`
	Mode        string            `json:"mode,omitempty"`
	Tags        []string          `json:"tags,omitempty"`
	Source      MarketEntrySource `json:"source"`
}

// MarketIndex is Format 1 of the Handraw Viral Source Market index.json.
type MarketIndex struct {
	Format      int               `json:"format"`
	Kind        string            `json:"kind,omitempty"`
	Title       MarketLocalized   `json:"title,omitempty"`
	Description MarketLocalized   `json:"description,omitempty"`
	Sources     []MarketEntry     `json:"sources"`
	Mirrors     map[string]string `json:"mirrors,omitempty"`
}

// FetchMarketIndex downloads and parses a Format 1 viral source market index.
func FetchMarketIndex(ctx context.Context, hc *http.Client, src MarketSource) (MarketIndex, error) {
	if hc == nil {
		hc, _ = defaultHTTPClients(15 * time.Second)
	}
	var urls []string
	if u := strings.TrimSpace(src.Mirrors["gitee"]); u != "" {
		urls = append(urls, u)
	}
	for k, u := range src.Mirrors {
		if k != "gitee" && strings.TrimSpace(u) != "" {
			urls = append(urls, strings.TrimSpace(u))
		}
	}
	if u := strings.TrimSpace(src.URL); u != "" {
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
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		resp.Body.Close()
		if readErr != nil {
			lastErr = readErr
			continue
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			lastErr = fmt.Errorf("HTTP %d", resp.StatusCode)
			continue
		}
		var idx MarketIndex
		if err := json.Unmarshal(body, &idx); err != nil {
			lastErr = fmt.Errorf("解析市场索引失败：%w", err)
			continue
		}
		return idx, nil
	}
	if lastErr == nil {
		return MarketIndex{}, fmt.Errorf("市场源地址为空")
	}
	return MarketIndex{}, lastErr
}

// InstallFromMarket downloads and installs a single MarketEntry into rootDir.
func (r *Registry) InstallFromMarket(ctx context.Context, hc *http.Client, rootDir string, entry MarketEntry) (*SourceManifest, error) {
	if hc == nil {
		hc, _ = defaultHTTPClients(30 * time.Second)
	}
	var urls []string
	if u := strings.TrimSpace(entry.Source.Mirrors["gitee"]); u != "" {
		urls = append(urls, u)
	}
	for k, u := range entry.Source.Mirrors {
		if k != "gitee" && strings.TrimSpace(u) != "" {
			urls = append(urls, strings.TrimSpace(u))
		}
	}
	if u := strings.TrimSpace(entry.Source.URL); u != "" {
		urls = append(urls, u)
	}
	var body []byte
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
		b, readErr := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
		resp.Body.Close()
		if readErr != nil {
			lastErr = readErr
			continue
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			lastErr = fmt.Errorf("HTTP %d", resp.StatusCode)
			continue
		}
		body = b
		lastErr = nil
		break
	}
	if lastErr != nil || len(body) == 0 {
		if lastErr == nil {
			lastErr = fmt.Errorf("未配置安装地址")
		}
		return nil, fmt.Errorf("下载信源扩展失败：%w", lastErr)
	}

	if strings.EqualFold(entry.Source.Type, "zip") || (len(body) >= 4 && body[0] == 'P' && body[1] == 'K') {
		return r.ImportFromZip(rootDir, body)
	}
	var m SourceManifest
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, fmt.Errorf("解析远程 manifest.json 失败：%w", err)
	}
	if m.ID == "" {
		m.ID = entry.ID
	}
	// Remote command sources must always require explicit user trust approval.
	m.TrustedHash = ""
	if m.Driver != DriverCommand {
		m.Enabled = true
	}
	if err := r.Save(rootDir, &m); err != nil {
		return nil, err
	}
	return &m, nil
}
