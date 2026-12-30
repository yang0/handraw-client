package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

type siteGroupQRPayload struct {
	OK          bool   `json:"ok"`
	Title       string `json:"title"`
	Subtitle    string `json:"subtitle"`
	Note        string `json:"note,omitempty"`
	GroupLabel  string `json:"groupLabel,omitempty"`
	GroupImage  string `json:"groupImage,omitempty"`
	XLabel      string `json:"xLabel,omitempty"`
	XURL        string `json:"xUrl,omitempty"`
	UpdatedAt   string `json:"updatedAt,omitempty"`
	ForumURL    string `json:"forumUrl"`
	DownloadURL string `json:"downloadUrl"`
	SiteBase    string `json:"siteBase"`
	Error       string `json:"error,omitempty"`
}

var (
	groupQRCacheMu    sync.Mutex
	groupQRCacheBase  string
	groupQRCacheVal   siteGroupQRPayload
	groupQRCacheUntil time.Time
)

func resolveSiteAbsoluteURL(base, raw string) string {
	clean := strings.TrimSpace(raw)
	if clean == "" {
		return ""
	}
	low := strings.ToLower(clean)
	if strings.HasPrefix(low, "http://") || strings.HasPrefix(low, "https://") || strings.HasPrefix(low, "data:") {
		return clean
	}
	b := strings.TrimRight(strings.TrimSpace(base), "/")
	if b == "" {
		b = "https://handraw-style.com"
	}
	if strings.HasPrefix(clean, "/") {
		return b + clean
	}
	return b + "/" + clean
}

// siteGroupQR fetches the public WeChat support group QR metadata from the
// configured website (/api/community/group-qr) and enriches it with forum and
// download URLs so error banners and toasts can guide users to get help (#541).
func (s *Server) siteGroupQR(_ http.ResponseWriter, r *http.Request) (any, error) {
	base := "https://handraw-style.com"
	if s.Site != nil && strings.TrimSpace(s.Site.Base()) != "" {
		base = strings.TrimRight(strings.TrimSpace(s.Site.Base()), "/")
	}
	refresh := r.URL.Query().Get("refresh") == "1" || strings.EqualFold(r.URL.Query().Get("refresh"), "true")

	if !refresh {
		groupQRCacheMu.Lock()
		if groupQRCacheBase == base && groupQRCacheVal.OK && time.Now().Before(groupQRCacheUntil) {
			cached := groupQRCacheVal
			groupQRCacheMu.Unlock()
			return cached, nil
		}
		groupQRCacheMu.Unlock()
	}

	fallback := siteGroupQRPayload{
		OK:          false,
		Title:       "加入手绘风微信交流群",
		Subtitle:    "微信扫码加群联系群主排查问题，或前往官网论坛留言反馈。",
		Note:        "如遇二维码加载失败或群满，可前往官网论坛发帖留言，或通过 X 账号联系群主。",
		GroupLabel:  "扫码加入交流群",
		XLabel:      "X @yang02010",
		XURL:        "https://x.com/yang02010",
		ForumURL:    base + "/forum/",
		DownloadURL: base + "/download",
		SiteBase:    base,
	}

	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/community/group-qr", nil)
	if err != nil {
		fallback.Error = err.Error()
		return fallback, nil
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "handraw-client")

	client := &http.Client{Timeout: 8 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		fallback.Error = err.Error()
		return fallback, nil
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if err != nil {
		fallback.Error = err.Error()
		return fallback, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		fallback.Error = "官网暂不可用（HTTP " + http.StatusText(resp.StatusCode) + "）"
		return fallback, nil
	}

	var remote struct {
		OK         bool   `json:"ok"`
		Title      string `json:"title"`
		Subtitle   string `json:"subtitle"`
		Note       string `json:"note"`
		GroupLabel string `json:"groupLabel"`
		GroupImage string `json:"groupImage"`
		ImageURL   string `json:"imageUrl"`
		QRURL      string `json:"qrUrl"`
		XLabel     string `json:"xLabel"`
		XURL       string `json:"xUrl"`
		UpdatedAt  string `json:"updatedAt"`
	}
	if len(strings.TrimSpace(string(body))) == 0 || json.Unmarshal(body, &remote) != nil {
		fallback.Error = "官网社群信息暂不可用，请稍后重试"
		return fallback, nil
	}

	imgRaw := strings.TrimSpace(remote.GroupImage)
	if imgRaw == "" {
		imgRaw = strings.TrimSpace(remote.ImageURL)
	}
	if imgRaw == "" {
		imgRaw = strings.TrimSpace(remote.QRURL)
	}

	out := fallback
	out.OK = remote.OK || imgRaw != ""
	if strings.TrimSpace(remote.Title) != "" {
		out.Title = strings.TrimSpace(remote.Title)
	}
	if strings.TrimSpace(remote.Subtitle) != "" {
		out.Subtitle = strings.TrimSpace(remote.Subtitle)
	}
	if strings.TrimSpace(remote.Note) != "" {
		out.Note = strings.TrimSpace(remote.Note)
	}
	if strings.TrimSpace(remote.GroupLabel) != "" {
		out.GroupLabel = strings.TrimSpace(remote.GroupLabel)
	}
	out.GroupImage = resolveSiteAbsoluteURL(base, imgRaw)
	if strings.TrimSpace(remote.XLabel) != "" {
		out.XLabel = strings.TrimSpace(remote.XLabel)
	}
	if strings.TrimSpace(remote.XURL) != "" {
		out.XURL = strings.TrimSpace(remote.XURL)
	}
	out.UpdatedAt = strings.TrimSpace(remote.UpdatedAt)

	if out.OK && out.GroupImage != "" {
		groupQRCacheMu.Lock()
		groupQRCacheBase = base
		groupQRCacheVal = out
		groupQRCacheUntil = time.Now().Add(10 * time.Minute)
		groupQRCacheMu.Unlock()
	}
	return out, nil
}
