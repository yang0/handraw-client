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

// wechatChannelsDownloadOptsHook allows unit tests to inject local mock parser endpoints (#603).
var wechatChannelsDownloadOptsHook func() *viral.WechatChannelsDownloadOptions

func effectiveWechatChannelsDownloadOpts(forceRefresh bool, maxRounds int) viral.WechatChannelsDownloadOptions {
	opts := viral.WechatChannelsDownloadOptions{
		MaxRounds:    maxRounds,
		ForceRefresh: forceRefresh,
	}
	if wechatChannelsDownloadOptsHook != nil {
		if ov := wechatChannelsDownloadOptsHook(); ov != nil {
			opts = *ov
			if forceRefresh {
				opts.ForceRefresh = true
			}
		}
	}
	return opts
}

// viralWechatChannelsCacheMP4 resolves and downloads a playable unencrypted MP4
// for a public WeChat Channels share link (https://weixin.qq.com/sph/...) directly
// to local disk via pure-Go free parsers (ynvan -> mtotech), attaching it to the
// target Vault item and/or Radar post (#603).
func (s *Server) viralWechatChannelsCacheMP4(_ http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		SourceURL string `json:"sourceUrl"`
		ItemID    string `json:"itemId"`
		PostID    string `json:"postId"`
		Force     bool   `json:"force"`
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
	if sourceURL == "" && postID != "" {
		if radar := s.viralRadar(); radar != nil {
			if post, err := radar.GetPost(postID); err == nil {
				sourceURL = strings.TrimSpace(post.SourceURL)
			}
		}
	}
	if sourceURL == "" {
		return nil, bad("请提供微信视频号分享链接（https://weixin.qq.com/sph/...）")
	}
	shareURL, shortID := viral.NormalizeWechatChannelsSphURL(sourceURL)
	if shareURL == "" || shortID == "" {
		return nil, bad("未能识别微信视频号分享链接，请粘贴 https://weixin.qq.com/sph/... 链接")
	}

	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	tr := netutil.NewTransport()
	tr.Proxy = nil
	hc := &http.Client{Timeout: 90 * time.Second, Transport: tr}

	dir := appdir.ViralMedia()
	opts := effectiveWechatChannelsDownloadOpts(req.Force, 2)
	dst, totalBytes, meta, err := viral.DownloadWechatChannelsMP4ToLocal(ctx, hc, shareURL, dir, opts)
	if err != nil {
		return nil, &apiError{
			Status: http.StatusBadGateway,
			Code:   "sph_free_parse_failed",
			Msg:    err.Error(),
		}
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
				if it.Metrics.DurationSec <= 0 && meta.DurationSec > 0 {
					it.Metrics.DurationSec = meta.DurationSec
				}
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
		"action":      "video_cached",
		"platform":    viral.PlatformWechatChannels,
		"id":          itemID,
		"postId":      postID,
		"shortId":     shortID,
		"service":     meta.Service,
		"sourceUrl":   shareURL,
		"videoPath":   dst,
		"size":        totalBytes,
		"durationSec": meta.DurationSec,
	})

	return map[string]any{
		"ok":          true,
		"shortId":     shortID,
		"service":     meta.Service,
		"videoPath":   dst,
		"size":        totalBytes,
		"durationSec": meta.DurationSec,
		"item":        updatedItem,
	}, nil
}
