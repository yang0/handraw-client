package server

import (
	"context"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/yang0/handraw-client/internal/appdir"
	"github.com/yang0/handraw-client/internal/netutil"
	"github.com/yang0/handraw-client/internal/viral"
)

// viralBilibiliCacheMP4 downloads a playable muxed HTML5 MP4 for a Bilibili video
// directly to local disk (pure Go, zero external dependencies) and attaches it to
// the target Vault item and/or Radar post (#585).
func (s *Server) viralBilibiliCacheMP4(_ http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		SourceURL string `json:"sourceUrl"`
		ItemID    string `json:"itemId"`
		PostID    string `json:"postId"`
	}
	if err := decode(r, &req); err != nil {
		return nil, bad("请求格式错误")
	}
	sourceURL := strings.TrimSpace(req.SourceURL)
	itemID := strings.TrimSpace(req.ItemID)
	postID := strings.TrimSpace(req.PostID)

	if sourceURL == "" && itemID != "" && s.DB != nil {
		if doc, err := s.DB.GetDoc(viralDocKind, itemID); err == nil {
			if it, ok := decodeViralItem(doc); ok {
				sourceURL = strings.TrimSpace(it.SourceURL)
			}
		}
	}
	if sourceURL == "" {
		return nil, bad("请提供 B 站视频链接")
	}

	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()
	tr := netutil.NewTransport()
	tr.Proxy = nil
	hc := &http.Client{Timeout: 2 * time.Minute, Transport: tr}
	bvid := viral.ExtractBilibiliBVID(ctx, hc, sourceURL)
	if bvid == "" {
		return nil, bad("未能识别 B 站视频 BV 号")
	}

	dir := appdir.ViralMedia()
	dst, totalBytes, err := viral.DownloadBilibiliMP4ToLocal(ctx, hc, bvid, 0, dir, nil)
	if err != nil {
		return nil, bad("缓存 B 站本地视频失败：" + err.Error())
	}

	if postID != "" {
		if radar := s.viralRadar(); radar != nil {
			_, _ = radar.SetPostLocalVideoPath(postID, dst)
		}
	}

	var updatedItem *viral.Item
	if itemID != "" && s.DB != nil {
		if doc, gErr := s.DB.GetDoc(viralDocKind, itemID); gErr == nil {
			if it, ok := decodeViralItem(doc); ok {
				oldVideo := strings.TrimSpace(it.VideoPath)
				it.VideoPath = dst
				it.ContentType = viral.ContentVideo
				if saved, sErr := s.saveViralItem(it); sErr == nil {
					updatedItem = &saved
					if oldVideo != "" && oldVideo != dst && isSubPathOf(dir, oldVideo) {
						_ = os.Remove(oldVideo)
					}
				}
			}
		}
	}

	s.Emit("viral", map[string]any{
		"action":    "video_cached",
		"id":        itemID,
		"postId":    postID,
		"bvid":      bvid,
		"sourceUrl": sourceURL,
		"videoPath": dst,
		"size":      totalBytes,
	})

	return map[string]any{
		"ok":        true,
		"bvid":      bvid,
		"videoPath": dst,
		"size":      totalBytes,
		"item":      updatedItem,
	}, nil
}
