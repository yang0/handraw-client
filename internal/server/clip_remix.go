package server

import (
	"bytes"
	"image/jpeg"
	"net/http"
	"strings"

	"github.com/yang0/handraw-client/internal/jobs"
)

// Local-only import. Never fetch a URL, organize with AI or enqueue auto-share.
func (s *Server) clipRemix(w http.ResponseWriter, r *http.Request) (any, error) {
	var b struct {
		Images             []string
		Title, Text, Theme string
		Strength           int
		Suite, CollectOnly bool
	}
	if err := decode(r, &b); err != nil {
		return nil, err
	}
	if len(b.Images) < 1 || len(b.Images) > 6 || b.Strength < 20 || b.Strength > 95 {
		return nil, bad("请选 1–6 张图片，相似度 20–95")
	}
	id := jobs.NewID("insp")
	var paths []string
	committed := false
	defer func() {
		if !committed {
			for _, p := range paths {
				cleanupInspirationLocalImage(p)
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
		p, _, err := saveInspirationImageBytes(jobs.NewID("ref"), raw)
		if err != nil {
			return nil, err
		}
		paths = append(paths, p)
	}
	title := firstNRunes(firstStr(strings.TrimSpace(b.Title), "小红书笔记"), 100)
	text := firstNRunes(b.Text, 3000)
	_, err := s.saveInspiration(id, inspirationData{Title: title, ImagePath: paths[0], RemixImages: paths, RawText: text, Prompt: firstStr(text, title), Source: "xiaohongshu"})
	if err != nil {
		return nil, err
	}
	committed = true
	s.Emit("inspirations", map[string]any{"updated": true, "id": id})
	if !b.CollectOnly {
		s.Emit("xhs_remix", map[string]any{"refs": paths, "strength": b.Strength, "theme": firstNRunes(b.Theme, 800), "title": title, "text": text, "suite": b.Suite && len(paths) > 1})
		s.Host.ShowMain()
	}
	return map[string]any{"id": id, "count": len(paths)}, nil
}
