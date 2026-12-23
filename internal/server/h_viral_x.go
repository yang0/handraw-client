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

// xVideoDownloadOptsHook allows unit tests to inject local mock FxTwitter/VxTwitter servers (#842).
var xVideoDownloadOptsHook func() *viral.XVideoOptions

func effectiveXVideoDownloadOpts(forceRefresh bool) viral.XVideoOptions {
	opts := viral.XVideoOptions{
		ForceRefresh: forceRefresh,
	}
	if xVideoDownloadOptsHook != nil {
		if ov := xVideoDownloadOptsHook(); ov != nil {
			opts = *ov
			if forceRefresh {
				opts.ForceRefresh = true
			}
		}
	}
	return opts
}

// viralXCacheMP4 resolves the highest-bitrate MP4 for an X/Twitter video tweet via
// pure-Go multi-source fallback (FxTwitter -> VxTwitter -> d.fxtwitter.com redirect)
// and downloads it locally for offline playback, frame capture, ASR, and sharing (#842).
func (s *Server) viralXCacheMP4(_ http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		SourceURL string `json:"sourceUrl"`
		VideoURL  string `json:"videoUrl"`
		ItemID    string `json:"itemId"`
		PostID    string `json:"postId"`
		Force     bool   `json:"force"`
	}
	if err := decode(r, &req); err != nil {
		return nil, bad("请求格式错误")
	}
	sourceURL := strings.TrimSpace(req.SourceURL)
	videoURL := strings.TrimSpace(req.VideoURL)
	itemID := strings.TrimSpace(req.ItemID)
	postID := strings.TrimSpace(req.PostID)

	if itemID != "" && s.DB != nil {
		if doc, err := s.DB.GetDoc(viralDocKind, itemID); err == nil {
			if it, ok := decodeViralItem(doc); ok {
				if sourceURL == "" {
					sourceURL = strings.TrimSpace(it.SourceURL)
				}
				if videoURL == "" {
					videoURL = strings.TrimSpace(it.VideoURL)
				}
			}
		}
	}
	if postID != "" {
		if radar := s.viralRadar(); radar != nil {
			if post, err := radar.GetPost(postID); err == nil && post != nil {
				if sourceURL == "" {
					sourceURL = strings.TrimSpace(post.SourceURL)
				}
				if videoURL == "" && strings.HasPrefix(strings.ToLower(strings.TrimSpace(post.VideoURL)), "http") {
					videoURL = strings.TrimSpace(post.VideoURL)
				}
			}
		}
	}
	if sourceURL == "" && videoURL == "" {
		return nil, bad("请提供 X/Twitter 推文链接")
	}

	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()
	// Honor system/configured proxy because X / FxTwitter / video.twimg.com typically require proxy in CN.
	hc := netutil.NewClient(2 * time.Minute)

	dir := appdir.ViralMedia()
	opts := effectiveXVideoDownloadOpts(req.Force)
	dst, totalBytes, meta, err := viral.DownloadXVideoMP4ToLocal(ctx, hc, sourceURL, videoURL, dir, opts)
	if err != nil {
		return nil, bad("下载 X 视频失败（请确认网络代理已连通）：" + err.Error())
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
				if meta.VideoURL != "" && strings.HasPrefix(strings.ToLower(meta.VideoURL), "http") {
					it.VideoURL = meta.VideoURL
				}
				it.ContentType = viral.ContentVideo
				if it.Metrics.DurationSec <= 0 && meta.DurationSec > 0 {
					it.Metrics.DurationSec = meta.DurationSec
				}
				if it.CoverURL == "" && meta.ThumbnailURL != "" {
					it.CoverURL = meta.ThumbnailURL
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
		"platform":    viral.PlatformXArticle,
		"id":          itemID,
		"postId":      postID,
		"statusId":    meta.StatusID,
		"service":     meta.Service,
		"sourceUrl":   firstStr(meta.CanonicalURL, sourceURL),
		"videoUrl":    meta.VideoURL,
		"videoPath":   dst,
		"size":        totalBytes,
		"durationSec": meta.DurationSec,
	})

	return map[string]any{
		"ok":          true,
		"statusId":    meta.StatusID,
		"service":     meta.Service,
		"videoUrl":    meta.VideoURL,
		"videoPath":   dst,
		"size":        totalBytes,
		"durationSec": meta.DurationSec,
		"item":        updatedItem,
	}, nil
}
