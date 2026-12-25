package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/yang0/handraw-client/internal/jobs"
	"github.com/yang0/handraw-client/internal/site"
	"github.com/yang0/handraw-client/internal/store"
)

func extractImageMetaRefs(meta json.RawMessage) (remoteURL, requestID string) {
	if len(meta) == 0 {
		return "", ""
	}
	var m map[string]any
	if json.Unmarshal(meta, &m) != nil {
		return "", ""
	}
	for _, k := range []string{"remoteUrl", "imageUrl", "url"} {
		if v, ok := m[k].(string); ok && strings.TrimSpace(v) != "" {
			remoteURL = strings.TrimSpace(v)
			break
		}
	}
	if v, ok := m["requestId"].(string); ok {
		requestID = strings.TrimSpace(v)
	}
	return remoteURL, requestID
}

func mergeImageMetaRemoteURL(meta json.RawMessage, remoteURL string) json.RawMessage {
	remoteURL = strings.TrimSpace(remoteURL)
	if remoteURL == "" {
		return meta
	}
	m := map[string]any{}
	if len(meta) > 0 {
		_ = json.Unmarshal(meta, &m)
	}
	m["remoteUrl"] = remoteURL
	b, err := json.Marshal(m)
	if err != nil {
		return meta
	}
	return json.RawMessage(b)
}

func extractImageURLList(v any) []string {
	var out []string
	seen := map[string]bool{}
	add := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			return
		}
		seen[s] = true
		out = append(out, s)
	}
	switch arr := v.(type) {
	case []any:
		for _, item := range arr {
			switch it := item.(type) {
			case string:
				add(it)
			case map[string]any:
				for _, k := range []string{"originalUrl", "url", "imageUrl", "src", "path"} {
					if s, ok := it[k].(string); ok && strings.TrimSpace(s) != "" {
						add(s)
						break
					}
				}
			}
		}
	case []string:
		for _, s := range arr {
			add(s)
		}
	case string:
		add(arr)
	}
	return out
}

func isSameOriginOrRelativeSiteURL(siteBase, ref string) bool {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return false
	}
	if strings.HasPrefix(ref, "/") {
		return true
	}
	if strings.TrimSpace(siteBase) == "" {
		return false
	}
	pu, err := url.Parse(ref)
	if err != nil {
		return false
	}
	bu, err := url.Parse(strings.TrimRight(siteBase, "/"))
	if err != nil || bu == nil {
		return false
	}
	return strings.EqualFold(pu.Scheme, bu.Scheme) && strings.EqualFold(pu.Host, bu.Host)
}

func (s *Server) fetchWorkRefetchBytes(ctx context.Context, remoteURL string) ([]byte, error) {
	u := strings.TrimSpace(remoteURL)
	if u == "" {
		return nil, errors.New("空的远端图片地址")
	}
	var data []byte
	var ct string
	var err error
	if s.Site != nil && isSameOriginOrRelativeSiteURL(s.Site.Base(), u) {
		data, ct, err = s.Site.FetchOriginal(ctx, u)
	} else if strings.HasPrefix(strings.ToLower(u), "http://") || strings.HasPrefix(strings.ToLower(u), "https://") {
		data, err = fetchRemoteImageBytes(ctx, u, "")
	} else {
		return nil, fmt.Errorf("不支持的远端地址：%s", u)
	}
	if err != nil {
		return nil, err
	}
	if !isValidImageBytes(ct, data) {
		return nil, errors.New("远端返回内容不是有效图片")
	}
	return data, nil
}

func (s *Server) resolveRunFallbackRemoteURLs(ctx context.Context, run store.Run) []string {
	if s.Site == nil {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	appendURLs := func(urls []string) {
		for _, u := range urls {
			u = strings.TrimSpace(u)
			if u != "" && !seen[u] {
				seen[u] = true
				out = append(out, u)
			}
		}
	}

	siteGet := func(path string) (json.RawMessage, error) {
		if s.Site.LoggedIn() {
			raw, err := s.Site.Get(ctx, path)
			if err == nil {
				return raw, nil
			}
		}
		return s.Site.GetPublic(ctx, path)
	}

	// 1. Published work detail (GET /api/works/{wid})
	if wid := strings.TrimSpace(run.PublishedWorkID); wid != "" {
		if raw, err := siteGet("/api/works/" + url.PathEscape(wid)); err == nil && len(raw) > 0 {
			var parsed struct {
				Work map[string]any `json:"work"`
			}
			if json.Unmarshal(raw, &parsed) == nil && parsed.Work != nil {
				appendURLs(extractImageURLList(parsed.Work["images"]))
				appendURLs(extractImageURLList(parsed.Work["imageUrls"]))
				appendURLs(extractImageURLList(parsed.Work["coverUrl"]))
			}
		}
	}

	// 2. Published inspiration detail (GET /api/inspirations/{iid})
	if iid := strings.TrimSpace(run.PublishedInspirationID); iid != "" {
		if raw, err := siteGet("/api/inspirations/" + url.PathEscape(iid)); err == nil && len(raw) > 0 {
			var parsed map[string]any
			if json.Unmarshal(raw, &parsed) == nil {
				target := parsed
				if it, ok := parsed["item"].(map[string]any); ok {
					target = it
				}
				appendURLs(extractImageURLList(target["images"]))
				appendURLs(extractImageURLList(target["imageUrl"]))
				appendURLs(extractImageURLList(target["coverUrl"]))
			}
		}
	}

	// 3. Site generation task / history lookup by RemoteRunID
	if rid := strings.TrimSpace(run.RemoteRunID); rid != "" && s.Site.LoggedIn() {
		if res, err := s.Site.Task(ctx, rid, ""); err == nil && len(res.Images) > 0 {
			appendURLs(res.Images)
		}
		if len(out) == 0 {
			if raw, err := s.Site.Get(ctx, "/api/studio/history?limit=100"); err == nil && len(raw) > 0 {
				var parsed map[string]any
				if json.Unmarshal(raw, &parsed) == nil {
					for _, key := range []string{"history", "items", "generations", "runs"} {
						list, ok := parsed[key].([]any)
						if !ok {
							continue
						}
						for _, entryRaw := range list {
							entry, ok := entryRaw.(map[string]any)
							if !ok {
								continue
							}
							eid, _ := entry["id"].(string)
							ewid, _ := entry["workId"].(string)
							if strings.TrimSpace(eid) == rid || (run.PublishedWorkID != "" && strings.TrimSpace(ewid) == run.PublishedWorkID) {
								appendURLs(extractImageURLList(entry["images"]))
								appendURLs(extractImageURLList(entry["imageUrl"]))
								appendURLs(extractImageURLList(entry["coverUrl"]))
							}
						}
					}
				}
			}
		}
	}

	return out
}

func writeFileAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".refetch.tmp"
	if err := os.WriteFile(tmp, data, 0o644); err == nil {
		if rErr := os.Rename(tmp, path); rErr == nil {
			return nil
		}
		_ = os.Remove(tmp)
	}
	return os.WriteFile(path, data, 0o644)
}

// workRefetch re-downloads one or all images of a local work from cloud/remote
// sources, recreating missing or corrupted local files and thumbnails (#233).
func (s *Server) workRefetch(w http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	var body struct {
		ImageID string `json:"imageId"`
	}
	_ = decode(r, &body)
	return s.workRefetchCore(r.Context(), id, strings.TrimSpace(body.ImageID))
}

func (s *Server) workRefetchCore(ctx context.Context, id, targetImgID string) (any, error) {
	run, err := s.DB.GetRun(id)
	if err != nil {
		return nil, err
	}
	if len(run.Images) == 0 {
		return nil, bad("该作品下暂无可拉取的图片记录")
	}

	var targets []store.Image
	if targetImgID != "" {
		for _, im := range run.Images {
			if im.ID == targetImgID {
				targets = append(targets, im)
				break
			}
		}
		if len(targets) == 0 {
			return nil, bad("未找到指定的作品图片")
		}
	} else {
		targets = append(targets, run.Images...)
	}

	dir := strings.TrimSpace(run.Dir)
	if dir == "" || isTempOrUnhealthyRunDir(dir) {
		dir = jobs.RunDir(run.ID)
		_ = s.DB.UpdateRun(run.ID, map[string]any{"dir": dir})
		run.Dir = dir
	}

	var fallbackLoaded bool
	var fallbackURLs []string
	getFallbackURLs := func() []string {
		if !fallbackLoaded {
			fallbackLoaded = true
			fallbackURLs = s.resolveRunFallbackRemoteURLs(ctx, run)
		}
		return fallbackURLs
	}

	refetched := 0
	var warnings []string
	var sawAuthNeeded bool

	for _, im := range targets {
		cachedURL, reqID := extractImageMetaRefs(im.Meta)
		var candidates []string
		seen := map[string]bool{}
		addCand := func(u string) {
			u = strings.TrimSpace(u)
			if u != "" && !seen[u] {
				seen[u] = true
				candidates = append(candidates, u)
			}
		}
		addCand(cachedURL)

		// Probe live site task if this image has task/request references.
		if s.Site != nil && (im.RemoteTaskID != "" || reqID != "") {
			if s.Site.LoggedIn() {
				if res, tErr := s.Site.Task(ctx, im.RemoteTaskID, reqID); tErr == nil {
					if len(res.Images) > 0 {
						if im.Idx >= 0 && im.Idx < len(res.Images) {
							addCand(res.Images[im.Idx])
						}
						addCand(res.Images[0])
					}
					if res.WorkID != "" && run.PublishedWorkID == "" {
						workURL := firstStr(res.WorkURL, strings.TrimRight(s.Site.Base(), "/")+"/t/work-"+res.WorkID)
						_ = s.DB.UpdateRun(run.ID, map[string]any{
							"published_work_id": res.WorkID,
							"published_url":     workURL,
						})
						run.PublishedWorkID = res.WorkID
						run.PublishedURL = workURL
					}
				} else if site.IsAuthError(tErr) {
					sawAuthNeeded = true
				}
			} else if run.Source == "site" {
				sawAuthNeeded = true
			}
		}

		// Lazy run-level fallback (published work / inspiration / site history).
		if len(candidates) == 0 {
			fb := getFallbackURLs()
			if im.Idx >= 0 && im.Idx < len(fb) {
				addCand(fb[im.Idx])
			} else if len(run.Images) == 1 && len(fb) > 0 {
				addCand(fb[0])
			}
		}

		var data []byte
		var usedURL string
		var lastErr error
		for _, cand := range candidates {
			b, dErr := s.fetchWorkRefetchBytes(ctx, cand)
			if dErr == nil && len(b) > 0 {
				data = b
				usedURL = cand
				break
			}
			lastErr = dErr
			if site.IsAuthError(dErr) {
				sawAuthNeeded = true
			}
		}

		// If cached URL failed (e.g. expired), also try run-level fallback before giving up.
		if len(data) == 0 && len(candidates) > 0 {
			fb := getFallbackURLs()
			var extra []string
			if im.Idx >= 0 && im.Idx < len(fb) {
				extra = append(extra, fb[im.Idx])
			} else if len(run.Images) == 1 && len(fb) > 0 {
				extra = append(extra, fb[0])
			}
			for _, cand := range extra {
				if seen[cand] {
					continue
				}
				seen[cand] = true
				b, dErr := s.fetchWorkRefetchBytes(ctx, cand)
				if dErr == nil && len(b) > 0 {
					data = b
					usedURL = cand
					break
				}
				lastErr = dErr
				if site.IsAuthError(dErr) {
					sawAuthNeeded = true
				}
			}
		}

		if len(data) == 0 {
			if lastErr != nil {
				warnings = append(warnings, fmt.Sprintf("图 #%d 拉取失败：%s", im.Idx+1, lastErr.Error()))
			} else {
				warnings = append(warnings, fmt.Sprintf("图 #%d 未找到云端图片源", im.Idx+1))
			}
			continue
		}

		ext := sniffImageExt(data)
		targetPath := filepath.Join(dir, imgName(im.Idx, data))
		if old := strings.TrimSpace(im.Path); old != "" {
			cleanOld := filepath.Clean(old)
			cleanDir := filepath.Clean(dir)
			if rel, rErr := filepath.Rel(cleanDir, cleanOld); rErr == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
				if strings.EqualFold(filepath.Ext(cleanOld), ext) {
					targetPath = cleanOld
				}
			}
		}
		if err := writeFileAtomic(targetPath, data); err != nil {
			warnings = append(warnings, fmt.Sprintf("图 #%d 写入本地失败：%s", im.Idx+1, err.Error()))
			continue
		}
		if old := strings.TrimSpace(im.Path); old != "" && filepath.Clean(old) != filepath.Clean(targetPath) {
			if rel, rErr := filepath.Rel(filepath.Clean(dir), filepath.Clean(old)); rErr == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
				_ = os.Remove(old)
			}
		}

		wpx, hpx, sha, thumb := inspectAndThumb(dir, im.Idx, data)
		fields := map[string]any{
			"status": "done",
			"path":   targetPath,
			"thumb":  thumb,
			"width":  wpx,
			"height": hpx,
			"sha256": sha,
			"error":  "",
			"meta":   mergeImageMetaRemoteURL(im.Meta, usedURL),
		}
		if err := s.DB.UpdateImage(im.ID, fields); err != nil {
			warnings = append(warnings, fmt.Sprintf("图 #%d 更新记录失败：%s", im.Idx+1, err.Error()))
			continue
		}
		refetched++
	}

	if refetched == 0 {
		if sawAuthNeeded || (run.Source == "site" && (s.Site == nil || !s.Site.LoggedIn())) {
			return nil, bad("请先登录手绘风账号，再从云端重新拉取原图")
		}
		if run.Source != "site" && run.PublishedWorkID == "" && run.PublishedInspirationID == "" {
			return nil, bad("该作品由本地自定义接口生成且未发布到云端，没有可重新拉取的远端图片源")
		}
		if len(warnings) > 0 {
			return nil, bad("重新拉取失败：" + strings.Join(warnings, "；"))
		}
		return nil, bad("未找到可重新拉取的云端图片")
	}

	updated, err := s.DB.GetRun(run.ID)
	if err != nil {
		return nil, err
	}
	allDone := true
	anyDone := false
	for _, im := range updated.Images {
		if im.Status == "done" && im.Path != "" {
			anyDone = true
		} else {
			allDone = false
		}
	}
	nextStatus := updated.Status
	if allDone && anyDone {
		nextStatus = "done"
	} else if anyDone && updated.Status != "running" {
		nextStatus = "partial"
	}
	if nextStatus != updated.Status {
		_ = s.DB.UpdateRun(updated.ID, map[string]any{"status": nextStatus})
		updated.Status = nextStatus
	}
	_ = jobs.WriteRunJSON(s.DB, updated.ID)
	normalizeRunDisplayTitle(&updated)
	s.invalidateWorksHealthCache()
	s.Emit("work_updated", map[string]any{"runId": updated.ID, "refetched": refetched})

	return map[string]any{
		"ok":             true,
		"refetchedCount": refetched,
		"failedCount":    len(targets) - refetched,
		"totalCount":     len(targets),
		"warnings":       warnings,
		"run":            updated,
	}, nil
}
