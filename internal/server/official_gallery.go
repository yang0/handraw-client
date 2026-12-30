package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"image"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/yang0/handraw-client/internal/appdir"
	"github.com/yang0/handraw-client/internal/resources"
)

type officialAsset struct {
	resources.Asset
	Category string `json:"cat"`
	Custom   bool   `json:"is_custom"`
	Brand    string `json:"brand,omitempty"`
	Brief    string `json:"brief,omitempty"`
	Usage    string `json:"usage,omitempty"`
}

const officialCatalogKey = "official_gallery_v1"

func officialGalleryDir() string { return filepath.Join(appdir.Cache(), "official-gallery") }

func officialItems(items []officialAsset) []officialAsset {
	out := []officialAsset{}
	seen := map[string]bool{}
	for _, a := range items {
		u, err := url.Parse(a.Image)
		if err != nil || u.IsAbs() || u.Host != "" || !strings.HasPrefix(u.Path, "/images/") ||
			path.Clean(u.Path) != u.Path || strings.Contains(u.Path, "\\") || u.RawPath != "" || u.Fragment != "" ||
			!allowedPackImageExt(u.Path) || !isResizableImageExt(u.Path) || a.Custom || a.ID == "" || seen[a.ID] {
			continue
		}
		switch a.Category {
		case "characters":
			a.Kind = "character"
		case "props":
			a.Kind = "prop"
		case "scenes":
			a.Kind = "scene"
		default:
			continue
		}
		for _, tag := range a.Tags {
			k, v, ok := strings.Cut(tag, "：")
			if !ok {
				continue
			}
			switch k {
			case "合作品牌":
				a.Brand = firstStr(a.Brand, v)
			case "创作要求":
				a.Brief = firstStr(a.Brief, v)
			case "使用范围":
				a.Usage = firstStr(a.Usage, v)
			}
		}
		seen[a.ID] = true
		out = append(out, a)
	}
	return out
}

// Readers use the last successful site snapshot even during a slow background refresh.
func (s *Server) cachedOfficialItems() ([]officialAsset, bool) {
	if s.Site == nil {
		return nil, false
	}
	entry, ok := s.getSWRCacheEntry(officialCatalogKey, s.Site.Base(), "")
	var items []officialAsset
	if !ok || json.Unmarshal(entry.Payload, &items) != nil {
		return nil, false
	}
	return officialItems(items), true
}

func (s *Server) officialCatalog(ctx context.Context, background bool) ([]officialAsset, error) {
	if s.Site == nil {
		return nil, bad("官网暂时不可用")
	}
	if !background {
		if items, ok := s.cachedOfficialItems(); ok {
			return items, nil
		}
	}
	s.officialCatalogMu.Lock()
	defer s.officialCatalogMu.Unlock()
	opt := swrOptions{Key: officialCatalogKey, SiteBase: s.Site.Base(), FreshTTL: 30 * time.Minute, AllowSWR: !background,
		Fetch: func(ctx context.Context) (json.RawMessage, error) {
			var data struct {
				Assets []officialAsset `json:"assets"`
			}
			ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			if err := s.Site.Public(ctx, http.MethodGet, "/data/benchmark-assets.json", nil, &data); err != nil {
				return nil, err
			}
			if data.Assets == nil {
				return nil, bad("官方图库目录无效")
			}
			return json.Marshal(officialItems(data.Assets))
		}}
	res, err := s.serveSQLiteSWR(ctx, opt)
	if err != nil {
		return nil, err
	}
	var items []officialAsset
	if len(res.Payload) == 0 {
		return nil, bad("官方图库目录数据为空，请稍后刷新重试")
	}
	if err := json.Unmarshal(res.Payload, &items); err != nil {
		return nil, fmt.Errorf("官方图库目录解析失败，请稍后刷新重试")
	}
	return items, nil
}

func (s *Server) officialFile(a officialAsset) string {
	return filepath.Join(officialGalleryDir(), fmt.Sprintf("%x%s", sha256.Sum256([]byte(s.Site.Base()+a.Image)), path.Ext(strings.SplitN(a.Image, "?", 2)[0])))
}

func (s *Server) officialOriginal(ctx context.Context, a officialAsset) (string, error) {
	s.officialImageMu.Lock()
	defer s.officialImageMu.Unlock()
	dst := s.officialFile(a)
	info, err := os.Stat(dst)
	cached := err == nil && info.Size() > 0
	if cached && time.Since(info.ModTime()) < remoteImgTTL {
		return dst, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	raw, _, err := s.Site.Fetch(ctx, a.Image)
	if err != nil {
		if cached {
			return dst, nil
		}
		return "", err
	}
	if len(raw) > maxRemoteImgBytes {
		return "", bad("官方素材过大")
	}
	if _, _, err := image.DecodeConfig(bytes.NewReader(raw)); err != nil {
		return "", bad("官方素材图片格式无效")
	}
	writeCachedRemoteImage(dst, raw)
	if st, err := os.Stat(dst); err != nil || st.Size() == 0 {
		return "", bad("官方素材缓存失败")
	}
	return dst, nil
}

func (s *Server) warmOfficialGallery(ctx context.Context) {
	for {
		items, err := s.officialCatalog(ctx, true)
		if err == nil {
			failures := 0
			for _, a := range items {
				if ctx.Err() != nil {
					return
				}
				if _, err := s.officialOriginal(ctx, a); err != nil {
					failures++
					if failures >= 3 {
						break
					}
				} else {
					failures = 0
				}
			}
		}
		delay := 30 * time.Minute
		if err != nil {
			delay = 2 * time.Minute
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}

func cachedOfficialFile(file string) bool {
	st, err := os.Stat(file)
	return err == nil && st.Mode().IsRegular() && st.Size() > 0
}

func (s *Server) officialGallery(r *http.Request) (any, error) {
	items, err := s.officialCatalog(r.Context(), false)
	if err != nil {
		return nil, err
	}
	id := r.URL.Query().Get("id")
	for i, a := range items {
		if id != "" {
			if a.ID == id {
				if file := s.officialFile(a); cachedOfficialFile(file) {
					return map[string]string{"path": file}, nil
				}
				file, err := s.officialOriginal(r.Context(), a)
				if err != nil {
					return nil, err
				}
				return map[string]string{"path": file}, nil
			}
			continue
		}
		file := s.officialFile(a)
		if cachedOfficialFile(file) {
			items[i].Image = file
		} else {
			items[i].Image = strings.TrimPrefix(a.Image, "/")
		}
	}
	if id != "" {
		return nil, notFound("该官方素材已下架")
	}
	return map[string]any{"items": items}, nil
}
