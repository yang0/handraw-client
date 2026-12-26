package server

import (
	"bytes"
	"image/jpeg"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/yang0/handraw-client/internal/appdir"
	"github.com/yang0/handraw-client/internal/jobs"
	"github.com/yang0/handraw-client/internal/viral"
)

type pendingRemix struct {
	sync.Mutex
	note map[string]any
}

func (s *Server) takeRemix(w http.ResponseWriter, r *http.Request) (any, error) {
	s.remix.Lock()
	defer s.remix.Unlock()
	note := s.remix.note
	s.remix.note = nil
	return map[string]any{"note": note}, nil
}

// Local-only import. Never fetch a URL, organize with AI or enqueue auto-share.
func (s *Server) clipRemix(w http.ResponseWriter, r *http.Request) (any, error) {
	var b struct {
		Images             []string
		Title, Text, Theme string
		SourceURL          string             `json:"sourceUrl"`
		AuthorName         string             `json:"authorName"`
		AuthorHandle       string             `json:"authorHandle"`
		NoteID             string             `json:"noteId"`
		Platform           string             `json:"platform"`
		ContentType        string             `json:"contentType"`
		ProductMeta        *viral.ProductMeta `json:"productMeta,omitempty"`
		VideoURL           string             `json:"videoUrl"`
		VideoPath          string             `json:"videoPath"`
		DurationSec        int                `json:"durationSec"`
		ViralID            string             `json:"viralId"`
		Likes              any                `json:"likes"`
		Collects           any                `json:"collects"`
		Comments           any                `json:"comments"`
		Shares             any                `json:"shares"`
		Views              any                `json:"views"`
		Strength           int
		Blocked, Truncated bool
		Total              int
	}
	if err := decode(r, &b); err != nil {
		return nil, err
	}
	if b.Strength == 0 {
		b.Strength = 65
	}
	videoURL := strings.TrimSpace(b.VideoURL)
	if videoURL != "" && !strings.HasPrefix(videoURL, "http://") && !strings.HasPrefix(videoURL, "https://") {
		videoURL = ""
	}
	var videoPath string
	if vp := strings.TrimSpace(b.VideoPath); vp != "" {
		clean := filepath.Clean(vp)
		if isSubPathOf(appdir.ViralMedia(), clean) {
			if st, err := os.Stat(clean); err == nil && !st.IsDir() && st.Size() > 0 {
				videoPath = clean
			}
		}
	}
	viralID := strings.TrimSpace(b.ViralID)
	if videoPath == "" && viralID != "" && s.DB != nil {
		if doc, err := s.DB.GetDoc(viralDocKind, viralID); err == nil {
			if it, ok := decodeViralItem(doc); ok {
				if vp := strings.TrimSpace(it.VideoPath); vp != "" {
					clean := filepath.Clean(vp)
					if isSubPathOf(appdir.ViralMedia(), clean) {
						if st, err := os.Stat(clean); err == nil && !st.IsDir() && st.Size() > 0 {
							videoPath = clean
						}
					}
				}
				if videoURL == "" {
					videoURL = strings.TrimSpace(it.VideoURL)
				}
			}
		}
	}
	if len(b.Images) > 36 || (len(b.Images) == 0 && strings.TrimSpace(b.Title+b.Text) == "" && videoPath == "" && videoURL == "") || b.Strength < 20 || b.Strength > 95 {
		return nil, bad("需要笔记内容、配图或视频，最多 36 张，相似度 20–95")
	}
	dir := filepath.Join(appdir.Cache(), "note-remix")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		if entry.Type().IsRegular() && strings.HasPrefix(entry.Name(), "ref") && strings.HasSuffix(entry.Name(), ".jpg") {
			if info, err := entry.Info(); err == nil && time.Since(info.ModTime()) > 7*24*time.Hour {
				_ = os.Remove(filepath.Join(dir, entry.Name()))
			}
		}
	}
	var paths []string
	committed := false
	defer func() {
		if !committed {
			for _, p := range paths {
				_ = os.Remove(p)
			}
		}
	}()
	seen := map[string]bool{}
	for _, src := range b.Images {
		if seen[src] {
			continue
		}
		seen[src] = true
		if len(src) > 5<<20 || !strings.HasPrefix(src, "data:image/jpeg;base64,") {
			return nil, bad("需要 JPEG 参考图")
		}
		raw, err := decodeDataURL(src)
		if err != nil {
			return nil, bad("无法读取参考图")
		}
		cfg, err := jpeg.DecodeConfig(bytes.NewReader(raw))
		if err != nil || cfg.Width > 2048 || cfg.Height > 2048 {
			return nil, bad("参考图无效或过大")
		}
		if _, err = jpeg.Decode(bytes.NewReader(raw)); err != nil {
			return nil, bad("参考图不完整")
		}
		p := filepath.Join(dir, jobs.NewID("ref")+".jpg")
		err = os.WriteFile(p, raw, 0600)
		if err != nil {
			_ = os.Remove(p)
			return nil, err
		}
		paths = append(paths, p)
	}
	pm := viral.SanitizeProductMeta(b.ProductMeta)
	pmPlatform := ""
	pmTitle := ""
	if pm != nil {
		pmPlatform = pm.Platform
		pmTitle = pm.Title
	}
	platform := firstStr(strings.TrimSpace(b.Platform), pmPlatform, "xiaohongshu")
	defaultTitle := "小红书笔记"
	switch strings.ToLower(platform) {
	case "amazon", "taobao", "tmall":
		defaultTitle = "商品复刻"
	}
	title := firstNRunes(firstStr(strings.TrimSpace(b.Title), pmTitle, defaultTitle), 100)
	text := firstNRunes(b.Text, 3000)
	metrics := viral.Metrics{
		Likes:        parseAnyMetricCount(b.Likes),
		Collects:     parseAnyMetricCount(b.Collects),
		Comments:     parseAnyMetricCount(b.Comments),
		Shares:       parseAnyMetricCount(b.Shares),
		Views:        parseAnyMetricCount(b.Views),
		DurationSec:  b.DurationSec,
		ImageCount:   max(b.Total, len(paths)),
		MetricSource: "clipper",
	}
	contentType := strings.TrimSpace(b.ContentType)
	if contentType == "" && (videoPath != "" || videoURL != "") {
		contentType = "video"
	}
	committed = true
	note := map[string]any{
		"refs":         paths,
		"strength":     b.Strength,
		"title":        title,
		"text":         text,
		"sourceUrl":    viral.CanonicalizeURL(b.SourceURL),
		"authorName":   strings.TrimSpace(b.AuthorName),
		"authorHandle": strings.TrimSpace(b.AuthorHandle),
		"noteId":       strings.TrimSpace(b.NoteID),
		"platform":     platform,
		"contentType":  contentType,
		"videoPath":    videoPath,
		"videoUrl":     videoURL,
		"viralId":      viralID,
		"metrics":      metrics,
		"blocked":      b.Blocked,
		"total":        max(b.Total, len(paths)),
		"truncated":    b.Truncated,
	}
	if pm != nil {
		note["productMeta"] = pm
	}
	s.remix.Lock()
	s.remix.note = note
	s.remix.Unlock()
	s.Host.ShowMain()
	s.Emit("xhs_remix", map[string]bool{"ready": true})
	return map[string]any{
		"count":    len(paths),
		"hasVideo": videoPath != "" || videoURL != "",
	}, nil
}
