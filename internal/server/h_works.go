package server

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/yang0/handraw-client/internal/appdir"
	"github.com/yang0/handraw-client/internal/jobs"
	"github.com/yang0/handraw-client/internal/profile"
	"github.com/yang0/handraw-client/internal/resources"
	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/site"
	"github.com/yang0/handraw-client/internal/store"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

func parseWorksRunQuery(r *http.Request, defaultLimit int) store.RunQuery {
	q := r.URL.Query()
	return store.RunQuery{
		Search:       q.Get("q"),
		Mode:         q.Get("mode"),
		Starred:      q.Get("starred") == "1",
		Published:    q.Get("published"),
		GroupID:      q.Get("groupId"),
		Status:       q.Get("status"),
		HasImages:    q.Get("hasImages") == "1",
		CollectionID: q.Get("collectionId"),
		Tag:          q.Get("tag"),
		Style:        q.Get("style"),
		Model:        q.Get("model"),
		Outcome:      q.Get("outcome"),
		Days:         qint(r, "days", 0),
		Month:        q.Get("month"),
		Sort:         q.Get("sort"),
		Limit:        qint(r, "limit", defaultLimit),
		Offset:       qint(r, "offset", 0),
	}
}

const worksHealthColdSyncThreshold = 120

// getWorksFileHealthSmart keeps large cold DBs non-blocking (SWR) while
// scanning small cold DBs synchronously so initial gallery loads and tests
// immediately filter out missing runs (#949).
func (s *Server) getWorksFileHealthSmart() *worksHealthSnapshot {
	if s == nil || s.DB == nil {
		return &worksHealthSnapshot{MissingIDs: map[string]bool{}}
	}
	worksHealthMu.Lock()
	snap, ok := worksHealthStore[s.DB]
	worksHealthMu.Unlock()
	if ok && snap != nil {
		return s.getWorksFileHealthSWR()
	}
	if _, total, err := s.DB.ListRunIDs(store.RunQuery{HasImages: true, Limit: 1}); err == nil && total <= worksHealthColdSyncThreshold {
		return s.getWorksFileHealth()
	}
	return s.getWorksFileHealthSWR()
}

func (s *Server) works(w http.ResponseWriter, r *http.Request) (any, error) {
	q := parseWorksRunQuery(r, 48)
	missingMode := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("missing")))
	if q.HasImages && missingMode != "include" {
		if missingMode != "only" && q.Offset == 0 && q.Limit > 0 && q.Limit <= 12 {
			// Fast non-blocking path for Home recent-works strip (#947): uses SWR health cache
			// and overfetches a small page instead of scanning all matching runs out of a large SQLite DB.
			snap := s.getWorksFileHealthSmart()
			overfetch := q.Limit * 3
			if overfetch < 24 {
				overfetch = 24
			}
			fq := q
			fq.Limit = overfetch
			batch, rawTotal, err := s.DB.ListRuns(fq)
			if err != nil {
				return nil, err
			}
			filtered := make([]store.Run, 0, q.Limit)
			for i := range batch {
				if snap.MissingIDs[batch[i].ID] {
					continue
				}
				normalizeRunDisplayTitle(&batch[i])
				prioritizeExistingRunImages(&batch[i])
				filtered = append(filtered, batch[i])
				if len(filtered) >= q.Limit {
					break
				}
			}
			if len(filtered) >= q.Limit || rawTotal <= len(batch) {
				adjTotal := rawTotal - len(snap.MissingIDs)
				if adjTotal < len(filtered) {
					adjTotal = len(filtered)
				}
				return map[string]any{"items": filtered, "total": adjTotal}, nil
			}
		}
		var snap *worksHealthSnapshot
		if missingMode == "only" {
			snap = s.getWorksFileHealth()
		} else {
			snap = s.getWorksFileHealthSmart()
		}
		if missingMode == "only" || len(snap.MissingIDs) > 0 {
			all, err := listAllMatchingRuns(s.DB, q)
			if err != nil {
				return nil, err
			}
			filtered := make([]store.Run, 0, len(all))
			for i := range all {
				isMiss := snap.MissingIDs[all[i].ID]
				if missingMode == "only" {
					if !isMiss {
						continue
					}
				} else if isMiss {
					continue
				}
				normalizeRunDisplayTitle(&all[i])
				if missingMode != "only" {
					prioritizeExistingRunImages(&all[i])
				}
				filtered = append(filtered, all[i])
			}
			total := len(filtered)
			start := q.Offset
			if start < 0 {
				start = 0
			}
			if start > total {
				start = total
			}
			end := total
			if q.Limit > 0 && start+q.Limit < end {
				end = start + q.Limit
			}
			page := filtered[start:end]
			if page == nil {
				page = []store.Run{}
			}
			return map[string]any{"items": page, "total": total}, nil
		}
	}
	list, total, err := s.DB.ListRuns(q)
	if err != nil {
		return nil, err
	}
	for i := range list {
		normalizeRunDisplayTitle(&list[i])
		if q.HasImages && missingMode != "include" {
			prioritizeExistingRunImages(&list[i])
		}
	}
	return map[string]any{"items": list, "total": total}, nil
}

func (s *Server) worksIDs(w http.ResponseWriter, r *http.Request) (any, error) {
	q := parseWorksRunQuery(r, 5000)
	missingMode := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("missing")))
	ids, total, err := s.DB.ListRunIDs(q)
	if err != nil {
		return nil, err
	}
	if q.HasImages && missingMode != "include" {
		var snap *worksHealthSnapshot
		if missingMode == "only" {
			snap = s.getWorksFileHealth()
		} else {
			snap = s.getWorksFileHealthSmart()
		}
		if missingMode == "only" || len(snap.MissingIDs) > 0 {
			out := make([]string, 0, len(ids))
			for _, id := range ids {
				isMiss := snap.MissingIDs[id]
				if missingMode == "only" {
					if isMiss {
						out = append(out, id)
					}
				} else if !isMiss {
					out = append(out, id)
				}
			}
			return map[string]any{"ids": out, "total": len(out)}, nil
		}
	}
	if ids == nil {
		ids = []string{}
	}
	return map[string]any{"ids": ids, "total": total}, nil
}

func (s *Server) work(w http.ResponseWriter, r *http.Request) (any, error) {
	id := r.PathValue("id")
	run, err := s.DB.GetRun(id)
	if err != nil {
		return nil, err
	}
	normalizeRunDisplayTitle(&run)
	// Walk parent chain upward and collect direct/descendant edits for version timeline.
	versions := []store.Run{}
	seen := map[string]bool{}
	cur := run
	for cur.ParentID != "" && !seen[cur.ParentID] {
		seen[cur.ParentID] = true
		p, err := s.DB.GetRun(cur.ParentID)
		if err != nil {
			break
		}
		versions = append([]store.Run{p}, versions...)
		cur = p
	}
	versions = append(versions, run)
	children, _ := s.DB.ListRunsByParent(run.ID)
	for _, cand := range children {
		if cand.ParentID == run.ID && !seen[cand.ID] {
			seen[cand.ID] = true
			versions = append(versions, cand)
		}
	}
	for i := range versions {
		normalizeRunDisplayTitle(&versions[i])
	}
	// Run remote site-publish reconciliation asynchronously when ?fast=1 (#875) so
	// flipping works in the UI returns in milliseconds without blocking on network RTT.
	// Bare GET /api/works/{id} and POST /publish keep synchronous reconciliation for
	// strict publish-dedup compatibility.
	if r.URL.Query().Get("fast") == "1" {
		if run.PublishedWorkID == "" && run.Source == "site" && s.Site != nil && s.Site.LoggedIn() {
			inflightKey := "reconcile_inflight:" + run.ID
			if _, busy := s.getMarketCache(inflightKey, 15*time.Second); !busy {
				s.setMarketCache(inflightKey, json.RawMessage("true"))
				runCopy := run
				go func() {
					bgCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
					defer cancel()
					s.reconcileSitePublishedWork(bgCtx, &runCopy)
				}()
			}
		}
	} else {
		s.reconcileSitePublishedWork(r.Context(), &run)
	}
	resolved := s.resolveRunRecipe(run, versions)
	isDirect := isDirectPromptRun(run, resolved)
	return map[string]any{"run": run, "versions": versions, "resolvedRecipe": resolved, "isDirectPrompt": isDirect}, nil
}

// collectRunSiteRefs returns task/request/generation IDs linking a local run
// back to website studio_generations rows (#86).
func collectRunSiteRefs(run store.Run) []string {
	seen := map[string]bool{}
	var out []string
	add := func(v string) {
		v = strings.TrimSpace(v)
		if v != "" && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	add(run.RemoteRunID)
	for _, im := range run.Images {
		add(im.RemoteTaskID)
		if len(im.Meta) > 0 {
			var spec jobs.Spec
			if json.Unmarshal(im.Meta, &spec) == nil {
				add(spec.RequestID)
			}
		}
	}
	return out
}

// reconcileSitePublishedWork checks whether a site-generated run already has an
// auto-published work on the website and backfills local published_work_id (#86).
// Skips failed/unsubmitted images that have no RemoteTaskID and negative-caches
// terminal misses so repeated views never spam GET /api/studio/tasks 404s (#192).
func (s *Server) reconcileSitePublishedWork(ctx context.Context, run *store.Run) {
	if run == nil || run.PublishedWorkID != "" || run.Source != "site" || s.Site == nil || !s.Site.LoggedIn() {
		return
	}
	missKey := "reconcile_miss:" + run.ID
	if _, ok := s.getMarketCache(missKey, 10*time.Minute); ok {
		return
	}
	type probe struct{ taskID, reqID string }
	var probes []probe
	seen := map[string]bool{}
	addProbe := func(tid, rid string) {
		tid, rid = strings.TrimSpace(tid), strings.TrimSpace(rid)
		if tid == "" && rid == "" {
			return
		}
		k := tid + "|" + rid
		if seen[k] {
			return
		}
		seen[k] = true
		probes = append(probes, probe{tid, rid})
	}
	for _, im := range run.Images {
		// Only images that completed or actually received a remote task ID can
		// have an auto-published work on the site. Failed/queued images without a
		// RemoteTaskID (e.g. synchronous 400 insufficient_cash) never created one.
		if im.RemoteTaskID == "" && im.Status != "done" {
			continue
		}
		var spec jobs.Spec
		if len(im.Meta) > 0 {
			_ = json.Unmarshal(im.Meta, &spec)
		}
		addProbe(im.RemoteTaskID, spec.RequestID)
	}
	if run.RemoteRunID != "" {
		addProbe(run.RemoteRunID, "")
	}
	if len(probes) == 0 {
		return
	}
	qctx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()
	for _, pr := range probes {
		res, err := s.Site.Task(qctx, pr.taskID, pr.reqID)
		if err != nil {
			continue
		}
		if res.WorkID != "" {
			workURL := firstStr(res.WorkURL, strings.TrimRight(s.Site.Base(), "/")+"/t/work-"+res.WorkID)
			fields := map[string]any{
				"published_work_id": res.WorkID,
				"published_url":     workURL,
			}
			if res.GenID != "" && run.RemoteRunID == "" {
				fields["remote_run_id"] = res.GenID
				run.RemoteRunID = res.GenID
			}
			_ = s.DB.UpdateRun(run.ID, fields)
			_ = jobs.WriteRunJSON(s.DB, run.ID)
			run.PublishedWorkID = res.WorkID
			run.PublishedURL = workURL
			s.Emit("work_published", map[string]any{"runId": run.ID, "workId": res.WorkID, "url": workURL, "auto": true})
			return
		}
	}
	if run.Status == "done" || run.Status == "partial" || run.Status == "failed" {
		s.setMarketCache(missKey, json.RawMessage(`1`))
	}
}

func parseJSONObjectRaw(raw json.RawMessage) (map[string]any, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, false
	}
	var m map[string]any
	if err := json.Unmarshal(trimmed, &m); err != nil || m == nil {
		return nil, false
	}
	return m, true
}

func (s *Server) workPatch(w http.ResponseWriter, r *http.Request) (any, error) {
	id := r.PathValue("id")
	var body struct {
		Title     *string         `json:"title"`
		Starred   *bool           `json:"starred"`
		Meta      json.RawMessage `json:"meta"`
		TopicMeta json.RawMessage `json:"topicMeta"`
		Outcome   json.RawMessage `json:"outcome"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	fields := map[string]any{}
	if body.Title != nil {
		fields["title"] = *body.Title
	}
	if body.Starred != nil {
		fields["starred"] = *body.Starred
	}

	outTrim := bytes.TrimSpace(body.Outcome)
	hasOutcome := len(outTrim) > 0 && !bytes.Equal(outTrim, []byte("null"))
	var parsedOutcome *WorkOutcome
	outcomeHasEditorKey := false
	if hasOutcome {
		var oc WorkOutcome
		if err := json.Unmarshal(outTrim, &oc); err != nil {
			return nil, bad("无效的实战表现数据格式")
		}
		parsedOutcome = &oc
		if rawOcMap, ok := parseJSONObjectRaw(outTrim); ok {
			_, outcomeHasEditorKey = rawOcMap["topicEditorId"]
		}
	}

	topTMTrim := bytes.TrimSpace(body.TopicMeta)
	hasTopTM := len(topTMTrim) > 0
	topTMIsNull := bytes.Equal(topTMTrim, []byte("null"))
	topTMMap, topTMIsObj := parseJSONObjectRaw(topTMTrim)

	extra, hasExtraObj := parseJSONObjectRaw(body.Meta)
	var extraTMVal any
	hasExtraTM := false
	if hasExtraObj {
		extraTMVal, hasExtraTM = extra["topicMeta"]
	}

	if parsedOutcome != nil || hasTopTM || hasExtraTM {
		var rating string
		if parsedOutcome != nil {
			rating = strings.ToLower(strings.TrimSpace(parsedOutcome.Rating))
			if rating != "" && rating != "hot" && rating != "normal" && rating != "cold" {
				return nil, bad("实战表现标记仅支持 hot / normal / cold")
			}
		}
		run, err := s.DB.GetRun(id)
		if err != nil {
			return nil, err
		}
		metaMap := map[string]any{}
		if len(run.Meta) > 0 {
			_ = json.Unmarshal(run.Meta, &metaMap)
		}
		if hasExtraObj {
			for k, v := range extra {
				if k == "topicMeta" {
					continue
				}
				metaMap[k] = v
			}
		}

		existingTM := map[string]any{}
		if tm, ok := metaMap["topicMeta"].(map[string]any); ok && tm != nil {
			for k, v := range tm {
				existingTM[k] = v
			}
		}
		prevEditorID := strings.TrimSpace(asString(existingTM["editorId"]))

		explicitUnlink := false
		incomingTMEditorID := ""
		incomingTMEditorName := ""
		hasIncomingTMEditorName := false

		applyIncomingTMMap := func(m map[string]any) {
			for k, v := range m {
				if k == "editorId" || k == "editorName" {
					continue
				}
				existingTM[k] = v
			}
			edID := strings.TrimSpace(asString(m["editorId"]))
			if edID != "" {
				incomingTMEditorID = edID
				if rawName, ok := m["editorName"]; ok {
					incomingTMEditorName = strings.TrimSpace(asString(rawName))
					hasIncomingTMEditorName = true
				}
			}
		}

		if hasExtraTM {
			if extraTMVal == nil {
				explicitUnlink = true
			} else if em, ok := extraTMVal.(map[string]any); ok {
				applyIncomingTMMap(em)
				if strings.TrimSpace(asString(em["editorId"])) == "" {
					explicitUnlink = true
				}
			}
		}
		if hasTopTM {
			if topTMIsNull {
				explicitUnlink = true
				incomingTMEditorID = ""
				hasIncomingTMEditorName = false
			} else if topTMIsObj {
				applyIncomingTMMap(topTMMap)
				if strings.TrimSpace(asString(topTMMap["editorId"])) == "" {
					explicitUnlink = true
					incomingTMEditorID = ""
					hasIncomingTMEditorName = false
				} else {
					explicitUnlink = false
				}
			}
		}

		ocEditorID := ""
		if parsedOutcome != nil {
			ocEditorID = strings.TrimSpace(parsedOutcome.TopicEditorID)
			if ocEditorID == "" && outcomeHasEditorKey && incomingTMEditorID == "" {
				explicitUnlink = true
			}
		}

		linkedEditorID := firstStr(ocEditorID, incomingTMEditorID)
		if linkedEditorID != "" {
			explicitUnlink = false
			existingTM["editorId"] = linkedEditorID
			if hasIncomingTMEditorName {
				if incomingTMEditorName != "" {
					existingTM["editorName"] = incomingTMEditorName
				} else {
					delete(existingTM, "editorName")
				}
			} else if prevEditorID != "" && prevEditorID != linkedEditorID {
				delete(existingTM, "editorName")
			}
			metaMap["topicMeta"] = existingTM
		} else if explicitUnlink {
			delete(existingTM, "editorId")
			delete(existingTM, "editorName")
			if len(existingTM) == 0 {
				delete(metaMap, "topicMeta")
			} else {
				metaMap["topicMeta"] = existingTM
			}
		} else if len(existingTM) > 0 {
			metaMap["topicMeta"] = existingTM
		} else {
			delete(metaMap, "topicMeta")
		}

		if parsedOutcome != nil {
			if rating == "" {
				delete(metaMap, "outcome")
			} else {
				oc := *parsedOutcome
				oc.Rating = rating
				oc.Platform = strings.TrimSpace(oc.Platform)
				oc.Note = strings.TrimSpace(oc.Note)
				oc.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
				if explicitUnlink {
					oc.TopicEditorID = ""
				} else if linkedEditorID != "" {
					oc.TopicEditorID = linkedEditorID
				} else if oc.TopicEditorID == "" {
					if tm, ok := metaMap["topicMeta"].(map[string]any); ok {
						oc.TopicEditorID = strings.TrimSpace(asString(tm["editorId"]))
					}
				}
				if oc.PatternName == "" {
					if tm, ok := metaMap["topicMeta"].(map[string]any); ok {
						oc.PatternName = strings.TrimSpace(asString(tm["patternName"]))
					}
				}
				metaMap["outcome"] = oc
				if oc.TopicEditorID != "" {
					s.bumpTopicEditorFeedback(oc.TopicEditorID)
				}
			}
		}

		if merged, mErr := json.Marshal(metaMap); mErr == nil {
			fields["meta"] = json.RawMessage(merged)
		}
	} else if len(body.Meta) > 0 {
		fields["meta"] = body.Meta
	}
	if err := s.DB.UpdateRun(id, fields); err != nil {
		return nil, err
	}
	_ = jobs.WriteRunJSON(s.DB, id)
	return s.work(w, r)
}

func (s *Server) deleteRunByID(id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return bad("缺少作品 ID")
	}
	run, err := s.DB.GetRun(id)
	if err != nil {
		return err
	}
	if err := s.DB.SoftDeleteRun(id); err != nil {
		return err
	}
	s.RemoveAutoShareByTarget(id)
	if run.Dir != "" {
		trash := filepath.Join(settings.Get().WorksDir, ".trash", run.ID)
		_ = os.MkdirAll(filepath.Dir(trash), 0o755)
		remaining, _ := s.DB.CountActiveRunsInDir(run.Dir)
		if jobs.IsSharedRunMeta(run.Meta) || remaining > 0 {
			// Shared workflow or daily studio folder (#263): only move files belonging
			// to this specific run into .trash so sibling runs remain untouched.
			_ = os.MkdirAll(trash, 0o755)
			cleanDir := filepath.Clean(run.Dir)
			moveIfInside := func(p string) {
				p = strings.TrimSpace(p)
				if p == "" {
					return
				}
				cleanP := filepath.Clean(p)
				rel, rErr := filepath.Rel(cleanDir, cleanP)
				if rErr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
					return
				}
				dst := filepath.Join(trash, filepath.Base(cleanP))
				if _, stErr := os.Stat(dst); stErr == nil {
					dst = filepath.Join(trash, "t_"+filepath.Base(cleanP))
				}
				_ = os.Rename(cleanP, dst)
			}
			for _, im := range run.Images {
				moveIfInside(im.Path)
				moveIfInside(im.Thumb)
			}
			moveIfInside(jobs.RunJSONPath(run))
		} else {
			_ = os.Rename(run.Dir, trash)
		}
	}
	s.Emit("run", map[string]any{"runId": id, "status": "deleted"})
	return nil
}

func (s *Server) workDelete(w http.ResponseWriter, r *http.Request) (any, error) {
	if err := s.deleteRunByID(r.PathValue("id")); err != nil {
		return nil, err
	}
	return okv, nil
}

func (s *Server) worksBatchDelete(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		IDs []string `json:"ids"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	if len(body.IDs) == 0 {
		return nil, bad("请先选择要删除的作品记录")
	}
	seen := map[string]bool{}
	deleted := 0
	var failed []string
	for _, raw := range body.IDs {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		if err := s.deleteRunByID(id); err != nil {
			failed = append(failed, id)
			continue
		}
		deleted++
	}
	return map[string]any{
		"ok":      true,
		"deleted": deleted,
		"failed":  failed,
	}, nil
}

func (s *Server) restoreRunByID(id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return bad("缺少作品 ID")
	}
	run, err := s.DB.GetRunAny(id)
	if err != nil {
		return err
	}
	if run.Dir != "" {
		trash := filepath.Join(settings.Get().WorksDir, ".trash", run.ID)
		if info, stErr := os.Stat(trash); stErr == nil && info.IsDir() {
			if _, dirErr := os.Stat(run.Dir); os.IsNotExist(dirErr) {
				_ = os.MkdirAll(filepath.Dir(run.Dir), 0o755)
				_ = os.Rename(trash, run.Dir)
			} else {
				restoreOne := func(dst string, candidates ...string) {
					dst = strings.TrimSpace(dst)
					if dst == "" {
						return
					}
					for _, src := range candidates {
						if src == "" {
							continue
						}
						if _, sErr := os.Stat(src); sErr == nil {
							_ = os.MkdirAll(filepath.Dir(dst), 0o755)
							_ = os.Rename(src, dst)
							return
						}
					}
				}
				for _, im := range run.Images {
					if im.Path != "" {
						restoreOne(im.Path, filepath.Join(trash, filepath.Base(im.Path)))
					}
					if im.Thumb != "" {
						base := filepath.Base(im.Thumb)
						restoreOne(im.Thumb, filepath.Join(trash, "t_"+base), filepath.Join(trash, base))
					}
				}
				if rj := jobs.RunJSONPath(run); rj != "" {
					restoreOne(rj, filepath.Join(trash, filepath.Base(rj)))
				}
				_ = os.Remove(trash)
			}
		}
	}
	if err := s.DB.RestoreRun(id); err != nil {
		return err
	}
	s.Emit("run", map[string]any{"runId": id, "status": "restored"})
	return nil
}

func (s *Server) worksRestore(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		IDs []string `json:"ids"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	if len(body.IDs) == 0 {
		return nil, bad("请先指定要恢复的作品 ID")
	}
	seen := map[string]bool{}
	restored := 0
	var failed []string
	for _, raw := range body.IDs {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		if err := s.restoreRunByID(id); err != nil {
			failed = append(failed, id)
			continue
		}
		restored++
	}
	return map[string]any{
		"ok":       true,
		"restored": restored,
		"failed":   failed,
	}, nil
}

func (s *Server) workOpenTrash(w http.ResponseWriter, r *http.Request) (any, error) {
	trashRoot := filepath.Join(filepath.Clean(settings.Get().WorksDir), ".trash")
	if err := os.MkdirAll(trashRoot, 0o755); err != nil {
		return nil, err
	}
	if s.Host == nil {
		return map[string]any{"ok": true, "path": trashRoot, "opened": false}, nil
	}
	if err := s.Host.OpenPath(trashRoot); err != nil {
		if strings.Contains(err.Error(), "no desktop host") {
			return map[string]any{"ok": true, "path": trashRoot, "opened": false}, nil
		}
		return nil, err
	}
	return map[string]any{"ok": true, "path": trashRoot, "opened": true}, nil
}

func resolveTrashPreviewPath(trashDir, origPath string, prefixes ...string) string {
	orig := strings.TrimSpace(origPath)
	if orig == "" {
		return ""
	}
	if _, err := os.Stat(orig); err == nil {
		return orig
	}
	base := filepath.Base(orig)
	for _, pfx := range prefixes {
		cand := filepath.Join(trashDir, pfx+base)
		if _, err := os.Stat(cand); err == nil {
			return cand
		}
	}
	return orig
}

func (s *Server) worksTrashList(w http.ResponseWriter, r *http.Request) (any, error) {
	runs, total, err := s.DB.ListDeletedRuns(qint(r, "limit", 200))
	if err != nil {
		return nil, err
	}
	trashRoot := filepath.Join(filepath.Clean(settings.Get().WorksDir), ".trash")
	for i := range runs {
		normalizeRunDisplayTitle(&runs[i])
		runTrashDir := filepath.Join(trashRoot, runs[i].ID)
		// Rewrite preview paths ONLY on the response DTO so DB keeps original paths for restore.
		for j := range runs[i].Images {
			im := &runs[i].Images[j]
			if im.Path != "" {
				im.Path = resolveTrashPreviewPath(runTrashDir, im.Path, "")
			}
			if im.Thumb != "" {
				im.Thumb = resolveTrashPreviewPath(runTrashDir, im.Thumb, "t_", "")
			}
		}
	}
	return map[string]any{"items": runs, "total": total}, nil
}

func (s *Server) worksTrashPurge(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		IDs []string `json:"ids"`
		All bool     `json:"all"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	var doomed []store.Run
	var err error
	if body.All {
		doomed, err = s.DB.PurgeAllDeletedRuns()
	} else {
		if len(body.IDs) == 0 {
			return nil, bad("请先选择要永久删除的作品")
		}
		doomed, err = s.DB.PurgeDeletedRuns(body.IDs)
	}
	if err != nil {
		return nil, err
	}
	trashRoot := filepath.Join(filepath.Clean(settings.Get().WorksDir), ".trash")
	for _, run := range doomed {
		if run.ID == "" || strings.Contains(run.ID, "..") || strings.ContainsAny(run.ID, `/\`) {
			continue
		}
		_ = os.RemoveAll(filepath.Join(trashRoot, run.ID))
	}
	s.Emit("work_updated", map[string]any{"trashPurged": len(doomed)})
	return map[string]any{"ok": true, "purged": len(doomed)}, nil
}

func (s *Server) workImageSetCover(w http.ResponseWriter, r *http.Request) (any, error) {
	runID := strings.TrimSpace(r.PathValue("id"))
	imageID := strings.TrimSpace(r.PathValue("imageId"))
	if err := s.DB.SetRunCoverImage(runID, imageID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
		return nil, bad(err.Error())
	}
	_ = jobs.WriteRunJSON(s.DB, runID)
	run, err := s.DB.GetRun(runID)
	if err != nil {
		return nil, err
	}
	normalizeRunDisplayTitle(&run)
	s.Emit("work_updated", map[string]any{"runId": runID, "coverImageId": imageID})
	return map[string]any{"ok": true, "run": run}, nil
}

func (s *Server) workImageDelete(w http.ResponseWriter, r *http.Request) (any, error) {
	runID := strings.TrimSpace(r.PathValue("id"))
	imageID := strings.TrimSpace(r.PathValue("imageId"))
	deleted, err := s.DB.DeleteRunImage(runID, imageID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
		return nil, bad(err.Error())
	}
	trashDir := filepath.Join(filepath.Clean(settings.Get().WorksDir), ".trash", runID)
	moveOne := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" {
			return
		}
		if _, stErr := os.Stat(p); stErr != nil {
			return
		}
		_ = os.MkdirAll(trashDir, 0o755)
		dst := filepath.Join(trashDir, filepath.Base(p))
		if _, stErr := os.Stat(dst); stErr == nil {
			dst = filepath.Join(trashDir, imageID+"_"+filepath.Base(p))
		}
		_ = os.Rename(p, dst)
	}
	moveOne(deleted.Path)
	moveOne(deleted.Thumb)
	_ = jobs.WriteRunJSON(s.DB, runID)
	run, err := s.DB.GetRun(runID)
	if err != nil {
		return nil, err
	}
	normalizeRunDisplayTitle(&run)
	s.Emit("work_updated", map[string]any{"runId": runID, "deletedImageId": imageID})
	return map[string]any{"ok": true, "run": run}, nil
}

type workPublishOptions struct {
	Title    string   `json:"title"`
	Notes    string   `json:"notes"`
	Price              int      `json:"price"`
	AcknowledgeSimilar bool     `json:"acknowledgeSimilar,omitempty"`
	ImageIDs           []string `json:"imageIds"`
	// WebP data URLs encoded by the UI (long edge <= 1024), keyed by image id.
	Encoded map[string]string `json:"encoded"`
	// Optional WebP data URLs for local reference images, keyed by localPath.
	RefEncoded map[string]string `json:"refEncoded"`
}

func (s *Server) workPublish(w http.ResponseWriter, r *http.Request) (any, error) {
	id := r.PathValue("id")
	var body workPublishOptions
	_ = decode(r, &body)
	return s.publishWorkInternal(r.Context(), id, body)
}

func (s *Server) publishWorkInternal(ctx context.Context, id string, body workPublishOptions) (map[string]any, error) {
	if s.Site == nil || !s.Site.LoggedIn() {
		return nil, site.ErrNotLoggedIn
	}
	run, err := s.DB.GetRun(id)
	if err != nil {
		return nil, err
	}
	s.reconcileSitePublishedWork(ctx, &run)
	if run.PublishedWorkID != "" {
		return map[string]any{
			"ok":               true,
			"workId":           run.PublishedWorkID,
			"url":              run.PublishedURL,
			"deduped":          true,
			"alreadyPublished": true,
		}, nil
	}
	if run.PublishedInspirationID != "" {
		return nil, bad("该图片已发布至社区灵感广场，同一张图片不可重复发布为社区作品")
	}
	if isDirectPromptRun(run, s.resolveRunRecipe(run, nil)) {
		return nil, bad("该图片为提示词直出（未调用手绘 Skill，无画风配方），请发布至社区「灵感库」")
	}
	publishPromptBase, promptOK, promptReason := runPublishableWorkPrompt(run)
	if !promptOK {
		return nil, bad("该作品缺少可公开提示词（" + promptReason + "），请补充提示词后再发布")
	}
	body.Title = strings.TrimSpace(body.Title)
	body.Notes = strings.TrimSpace(body.Notes)
	if len([]rune(body.Title)) > 60 {
		return nil, bad("作品标题最多 60 字")
	}
	if len([]rune(body.Notes)) > 2000 {
		return nil, bad("创作说明最多 2000 字")
	}
	if body.Price < 1 {
		return nil, bad("作品配方与提示词不支持免费查看，请选择 1 / 2 / 3 / 5 / 10 / 20 积分")
	}
	switch body.Price {
	case 1, 2, 3, 5, 10, 20:
	default:
		return nil, bad("作品解锁积分须为允许档位（1 / 2 / 3 / 5 / 10 / 20）")
	}

	want := map[string]bool{}
	for _, iid := range body.ImageIDs {
		want[iid] = true
	}
	var selected []store.Image
	for _, im := range run.Images {
		if im.Status != "done" || im.Path == "" {
			continue
		}
		if len(want) > 0 && !want[im.ID] {
			continue
		}
		selected = append(selected, im)
	}
	if len(selected) == 0 {
		return nil, bad("没有可发布的已完成图片")
	}
	if len(selected) > 12 {
		selected = selected[:12]
	}

	var imagesPayload []map[string]any
	for _, im := range selected {
		dataURL, name, err := shareImage(im, body.Encoded[im.ID])
		if err != nil {
			return nil, err
		}
		raw, _ := base64.StdEncoding.DecodeString(dataURL[strings.Index(dataURL, ",")+1:])
		sum := sha256.Sum256(raw)
		imagesPayload = append(imagesPayload, map[string]any{
			"name":    name,
			"sha256":  hex.EncodeToString(sum[:]),
			"dataUrl": dataURL,
		})
	}

	extUUID := uuid.NewSHA1(uuid.NameSpaceURL, []byte("handraw-run:"+run.ID)).String()
	normalizeRunDisplayTitle(&run)
	title := []rune(firstStr(body.Title, run.Title))
	if len(title) > 60 {
		title = title[:60]
	}
	payload := map[string]any{
		"externalRunId":   extUUID,
		"sourceRunId":     extUUID,
		"requestId":       "skill-history-" + extUUID,
		"originClient":    "skill",
		"visibility":      "public",
		"status":          "success",
		"originalRequest": buildPublishRequestText(run, publishPromptBase, ""),
		"images":          imagesPayload,
		"title":           string(title),
		"price":           body.Price,
		"recipe":          s.publishRecipe(run),
	}
	if runRefs := extractRunRefMeta(run); len(runRefs) > 0 {
		refSpecs, rErr := s.preparePublishRefSpecs(ctx, runRefs, body.RefEncoded)
		if rErr != nil {
			return nil, bad(rErr.Error())
		}
		if len(refSpecs) > 0 {
			payload["refSpecs"] = refSpecs
		}
	}
	if body.Notes != "" {
		payload["notes"] = body.Notes
	}
	if body.AcknowledgeSimilar {
		payload["acknowledgeSimilar"] = true
	}
	if run.RemoteRunID != "" {
		payload["remoteRunId"] = run.RemoteRunID
	}
	if refs := collectRunSiteRefs(run); len(refs) > 0 {
		payload["sourceTaskIds"] = refs
	}
	rawResp, err := s.Site.Send(ctx, "POST", "/api/v1/me/generations", payload)
	if err != nil {
		return nil, err
	}
	var res struct {
		WorkID   string   `json:"workId"`
		WorkIds  []string `json:"workIds"`
		CoverURL string   `json:"coverUrl"`
		URL      string   `json:"url"`
	}
	_ = json.Unmarshal(rawResp, &res)
	wid := res.WorkID
	if wid == "" && len(res.WorkIds) > 0 {
		wid = res.WorkIds[0]
	}
	workURL := res.URL
	if workURL == "" {
		workURL = s.Site.Base() + "/t/work-" + wid
	}
	fields := map[string]any{"published_work_id": wid, "published_url": workURL}
	if body.Title != "" {
		fields["title"] = body.Title
	}
	_ = s.DB.UpdateRun(run.ID, fields)
	_ = jobs.WriteRunJSON(s.DB, run.ID)
	s.Emit("work_published", map[string]any{"runId": run.ID, "workId": wid, "url": workURL, "price": body.Price})
	return map[string]any{"ok": true, "workId": wid, "url": workURL, "price": body.Price}, nil
}

// shareMaxEdge caps uploaded showcase images to longest edge <= 1024px (WebP preferred, #91).
const shareMaxEdge = 1024

// shareImage returns the data URL uploaded for one image. The UI encodes WebP
// (Go has no WebP encoder); when that is missing or invalid, a WebP original
// within the size limit is sent as is, otherwise the original is downscaled
// and sent as JPEG, which the site also accepts.
func shareImage(im store.Image, encoded string) (string, string, error) {
	base := strings.TrimSuffix(filepath.Base(im.Path), filepath.Ext(im.Path))
	const prefix = "data:image/webp;base64,"
	fits := func(raw []byte) bool {
		if len(raw) < 12 || string(raw[0:4]) != "RIFF" || string(raw[8:12]) != "WEBP" || len(raw) > 12<<20 {
			return false
		}
		cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
		return err == nil && cfg.Width <= shareMaxEdge && cfg.Height <= shareMaxEdge
	}
	if strings.HasPrefix(encoded, prefix) {
		if raw, err := base64.StdEncoding.DecodeString(encoded[len(prefix):]); err == nil && fits(raw) {
			return encoded, base + ".webp", nil
		}
	}
	raw, err := os.ReadFile(im.Path)
	if err != nil {
		return "", "", fmt.Errorf("读取图片失败：%w", err)
	}
	if fits(raw) {
		return prefix + base64.StdEncoding.EncodeToString(raw), base + ".webp", nil
	}
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return "", "", fmt.Errorf("无法解码图片 %s：%w", filepath.Base(im.Path), err)
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w > shareMaxEdge || h > shareMaxEdge {
		if w >= h {
			h, w = h*shareMaxEdge/w, shareMaxEdge
		} else {
			w, h = w*shareMaxEdge/h, shareMaxEdge
		}
	}
	dst := image.NewRGBA(image.Rect(0, 0, max(w, 1), max(h, 1)))
	draw.Draw(dst, dst.Bounds(), &image.Uniform{color.White}, image.Point{}, draw.Src)
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, b, draw.Over, nil)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: 88}); err != nil {
		return "", "", err
	}
	return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(buf.Bytes()), base + ".jpg", nil
}

// publishRecipe is the structured recipe sent with a shared work. Official
// codes are public; the user's own resources are referenced only by their
// website id, so their definitions never leave the machine through this path.
func (s *Server) publishRecipe(run store.Run) map[string]any {
	var rec struct {
		StyleIDs []string `json:"styleIds"`
		Style    string   `json:"style"`
		Style2   string   `json:"style2"`
		LayoutID string   `json:"layoutId"`
		Layout   string   `json:"layout"`
		Ratio    string   `json:"ratio"`
		Color    string   `json:"color"`
		Tone     string   `json:"tone"`
		Colors   []string `json:"colors"`
		Tones    []string `json:"tones"`
	}
	_ = json.Unmarshal(run.Recipe, &rec)
	out := map[string]any{}
	var styles, personal []string
	seen := map[string]bool{}
	addPersonal := func(kind, id string) {
		d, err := s.DB.GetDoc(kind, id)
		if err == nil && d.RemoteID != "" && !seen["r:"+d.RemoteID] && len(personal) < 4 {
			seen["r:"+d.RemoteID] = true
			personal = append(personal, d.RemoteID)
		}
	}
	for _, id := range append(rec.StyleIDs, rec.Style, rec.Style2) {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		switch {
		case strings.HasPrefix(id, "mine:"):
			addPersonal("style", id)
		case !strings.HasPrefix(id, "MY-") && len(styles) < 2:
			styles = append(styles, id)
		}
	}
	if len(styles) > 0 {
		out["styles"] = styles
	}
	if lay := strings.TrimSpace(firstStr(rec.LayoutID, rec.Layout)); lay != "" {
		switch {
		case strings.HasPrefix(lay, "mine:"):
			addPersonal("layout", lay)
		case !strings.HasPrefix(lay, "MY-"):
			out["layout"] = lay
		}
	}
	if rec.Ratio != "" {
		out["ratio"] = rec.Ratio
	}
	nonEmpty := func(vals []string) []string {
		var outv []string
		for _, v := range vals {
			if v = strings.TrimSpace(v); v != "" {
				outv = append(outv, v)
			}
		}
		return outv
	}
	if c := nonEmpty(append(rec.Colors, rec.Color)); len(c) > 0 {
		out["colors"] = c
	}
	if t := nonEmpty(append(rec.Tones, rec.Tone)); len(t) > 0 {
		out["tones"] = t
	}
	if len(personal) > 0 {
		out["personalResources"] = personal
	}
	return out
}

// buildPublishRequestText follows AGENTS.md sharing rules: keep valid original prompt,
// append only official 【画风：... 】【图型：... 】 tags (never leaking MY-* custom defs).
func buildPublishRequestText(run store.Run, promptOverride, notes string) string {
	base := strings.TrimSpace(firstStr(promptOverride, run.OriginalRequest, run.Title))
	if notes = strings.TrimSpace(notes); notes != "" {
		if base != "" {
			base += "\n" + notes
		} else {
			base = notes
		}
	}
	var rec struct {
		StyleIDs []string `json:"styleIds"`
		Style    string   `json:"style"`
		Style2   string   `json:"style2"`
		LayoutID string   `json:"layoutId"`
		Layout   string   `json:"layout"`
	}
	_ = json.Unmarshal(run.Recipe, &rec)
	var styles []string
	for _, id := range append(rec.StyleIDs, rec.Style, rec.Style2) {
		id = strings.TrimSpace(id)
		if id != "" && !strings.HasPrefix(id, "MY-") && !strings.HasPrefix(id, "mine:") {
			found := false
			for _, ex := range styles {
				if ex == id {
					found = true
				}
			}
			if !found {
				styles = append(styles, id)
			}
		}
	}
	if len(styles) > 0 {
		base += " 【画风：" + strings.Join(styles, "、") + " 】"
	}
	lay := strings.TrimSpace(firstStr(rec.LayoutID, rec.Layout))
	if lay != "" && !strings.HasPrefix(lay, "MY-") && !strings.HasPrefix(lay, "mine:") {
		base += "【图型：" + lay + " 】"
	}
	return base
}

func (s *Server) workExport(w http.ResponseWriter, r *http.Request) (any, error) {
	id := r.PathValue("id")
	run, err := s.DB.GetRun(id)
	if err != nil {
		return nil, err
	}
	var body struct {
		Format string `json:"format"` // zip | xiaohongshu | png | jpg | webp
		Dest   string `json:"dest"`
		Reveal bool   `json:"reveal"`
	}
	_ = decode(r, &body)
	if body.Format == "" {
		body.Format = "zip"
	}
	exportDir := filepath.Join(settings.Get().WorksDir, "exports")
	_ = os.MkdirAll(exportDir, 0o755)
	if body.Dest != "" {
		exportDir = body.Dest
	}

	var done []store.Image
	for _, im := range run.Images {
		if im.Status == "done" && im.Path != "" {
			done = append(done, im)
		}
	}
	if len(done) == 0 {
		return nil, bad("没有可导出的已完成图片")
	}

	if body.Format == "zip" || body.Format == "xiaohongshu" {
		outName := run.ID + "_" + body.Format + ".zip"
		outPath := filepath.Join(exportDir, outName)
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		for i, im := range done {
			raw, err := os.ReadFile(im.Path)
			if err != nil {
				continue
			}
			if body.Format == "xiaohongshu" {
				if xhs, err := fitRatio34JPEG(raw); err == nil {
					f, _ := zw.Create(fmt.Sprintf("%02d.jpg", i+1))
					_, _ = f.Write(xhs)
					continue
				}
			}
			f, _ := zw.Create(fmt.Sprintf("%02d%s", i+1, filepath.Ext(im.Path)))
			_, _ = f.Write(raw)
		}
		if body.Format == "zip" {
			metaPath := jobs.RunJSONPath(run)
			b, err := os.ReadFile(metaPath)
			if err != nil && metaPath != filepath.Join(run.Dir, "run.json") {
				b, err = os.ReadFile(filepath.Join(run.Dir, "run.json"))
			}
			if err == nil {
				f, _ := zw.Create("run.json")
				_, _ = f.Write(b)
			}
		}
		zw.Close()
		if err := os.WriteFile(outPath, buf.Bytes(), 0o644); err != nil {
			return nil, err
		}
		if body.Reveal && s.Host != nil {
			_ = s.Host.OpenPath(outPath)
		}
		return map[string]any{
			"ok":       true,
			"path":     outPath,
			"dir":      exportDir,
			"fileName": filepath.Base(outPath),
		}, nil
	}

	raw, err := os.ReadFile(done[0].Path)
	if err != nil {
		return nil, err
	}
	outPath := filepath.Join(exportDir, run.ID+"."+body.Format)
	if converted, err := convertImageFormat(raw, body.Format); err == nil {
		raw = converted
	}
	if err := os.WriteFile(outPath, raw, 0o644); err != nil {
		return nil, err
	}
	if body.Reveal && s.Host != nil {
		_ = s.Host.OpenPath(outPath)
	}
	return map[string]any{
		"ok":       true,
		"path":     outPath,
		"dir":      exportDir,
		"fileName": filepath.Base(outPath),
	}, nil
}

func fitRatio34JPEG(raw []byte) ([]byte, error) {
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	const w, h = 1242, 1656 // 3:4 standard XiaoHongShu canvas
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	bg := color.RGBA{247, 243, 236, 255}
	draw.Draw(dst, dst.Bounds(), &image.Uniform{bg}, image.Point{}, draw.Src)
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	scale := float64(w) / float64(sw)
	if float64(h)/float64(sh) < scale {
		scale = float64(h) / float64(sh)
	}
	nw, nh := int(float64(sw)*scale), int(float64(sh)*scale)
	ox, oy := (w-nw)/2, (h-nh)/2
	draw.CatmullRom.Scale(dst, image.Rect(ox, oy, ox+nw, oy+nh), src, b, draw.Over, nil)
	var out bytes.Buffer
	err = jpeg.Encode(&out, dst, &jpeg.Options{Quality: 92})
	return out.Bytes(), err
}

func convertImageFormat(raw []byte, format string) ([]byte, error) {
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	switch format {
	case "jpg", "jpeg":
		err = jpeg.Encode(&out, src, &jpeg.Options{Quality: 92})
	case "png":
		err = png.Encode(&out, src)
	default:
		return raw, nil
	}
	return out.Bytes(), err
}

func pathWithinRoot(root, clean string) (string, bool) {
	if strings.TrimSpace(root) == "" {
		return "", false
	}
	rClean := filepath.Clean(root)
	if abs, err := filepath.Abs(rClean); err == nil {
		rClean = abs
	}
	cClean := filepath.Clean(clean)
	if abs, err := filepath.Abs(cClean); err == nil {
		cClean = abs
	}
	rel, err := filepath.Rel(rClean, cClean)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return "", false
	}
	return rel, true
}

func (s *Server) revealAllowedRoots() []string {
	st := settings.Get()
	roots := make([]string, 0, 16)
	seen := make(map[string]struct{}, 16)
	add := func(raw string) {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return
		}
		clean := filepath.Clean(trimmed)
		if abs, err := filepath.Abs(clean); err == nil {
			clean = abs
		}
		key := strings.ToLower(clean)
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		roots = append(roots, clean)
	}
	add(st.WorksDir)
	for _, ld := range st.LegacyWorksDirs {
		add(ld)
	}
	if canvasRoot, hasCustom := canvasProjectRoot(st); hasCustom {
		add(canvasRoot)
	}
	for _, pd := range st.CanvasProjectDirs {
		add(pd)
	}
	add(st.NovelProjectDir)
	for _, nd := range st.NovelProjectDirs {
		add(nd)
	}
	add(st.ArticleVaultDir)
	for _, ad := range st.ArticleVaultDirs {
		add(ad)
	}
	add(appdir.AssetKits())
	add(appdir.Library())
	add(appdir.Galleries())
	add(appdir.ViralMedia())
	add(appdir.ViralSources())
	add(appdir.Resources())
	add(appdir.Cache())
	if tk := profile.TukuDir(); tk != "" {
		add(tk)
	}
	if s != nil && s.PackDir != "" {
		add(s.PackDir)
	}
	if cur := resources.Current(); cur != nil && cur.ImageRoot != "" {
		add(cur.ImageRoot)
	}
	return roots
}

func (s *Server) matchAllowedRevealPath(p string) (matchedRoot string, matchedRel string, clean string, isDotDir bool) {
	trimmed := strings.TrimSpace(p)
	if trimmed == "" {
		return "", "", "", false
	}
	clean = filepath.Clean(trimmed)
	if abs, err := filepath.Abs(clean); err == nil {
		clean = abs
	}
	for _, root := range s.revealAllowedRoots() {
		if rel, ok := pathWithinRoot(root, clean); ok {
			for _, seg := range strings.Split(filepath.ToSlash(rel), "/") {
				if strings.HasPrefix(seg, ".") && seg != "." {
					return root, rel, clean, true
				}
			}
			return root, rel, clean, false
		}
	}
	return "", "", clean, false
}

func (s *Server) workReveal(w http.ResponseWriter, r *http.Request) (any, error) {
	run, err := s.DB.GetRun(r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	var body struct {
		Path string `json:"path"`
	}
	_ = decode(r, &body)
	target := run.Dir
	if matchedRoot, _, clean, isDotDir := s.matchAllowedRevealPath(body.Path); matchedRoot != "" && !isDotDir {
		if _, stErr := os.Stat(clean); stErr == nil {
			target = clean
		}
	}
	return map[string]any{"ok": true, "path": target}, s.Host.OpenPath(target)
}

// workRevealDir opens a workflow, asset kit, canvas project, or studio directory (#263, #461, #694).
// Rejects any path escaping allowed roots or targeting internal dot directories.
func (s *Server) workRevealDir(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		RelDir string `json:"relDir"`
		Path   string `json:"path"`
		Scope  string `json:"scope"`
		Create bool   `json:"create"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	st := settings.Get()
	worksRoot := filepath.Clean(st.WorksDir)
	canvasRoot, _ := canvasProjectRoot(st)
	isCanvasScope := strings.EqualFold(strings.TrimSpace(body.Scope), "canvas")

	activeRoot := worksRoot
	if isCanvasScope {
		activeRoot = canvasRoot
	}

	var target string
	if rel := strings.TrimSpace(body.RelDir); rel != "" {
		cleanRel, ok := sanitizeRelDirPath(rel)
		if !ok {
			return nil, bad("目录路径不合法")
		}
		if isCanvasScope {
			cleanRel = stripWorkflowLead(cleanRel)
			if cleanRel == "" {
				target = canvasRoot
			} else {
				target = filepath.Join(canvasRoot, cleanRel)
			}
		} else {
			target = filepath.Join(worksRoot, cleanRel)
		}
	} else if p := strings.TrimSpace(body.Path); p != "" {
		matchedRoot, _, clean, isDotDir := s.matchAllowedRevealPath(p)
		if matchedRoot == "" {
			return nil, bad("只允许打开手绘风存储目录或项目目录内的文件夹")
		}
		if isDotDir {
			return nil, bad("不允许打开内部隐藏目录")
		}
		activeRoot = matchedRoot
		target = clean
	} else {
		target = activeRoot
	}
	if _, stErr := os.Stat(target); stErr != nil {
		if body.Create {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return nil, err
			}
		} else {
			// Fall back to parent or activeRoot if the specific folder hasn't been created yet.
			parent := filepath.Dir(target)
			if _, pErr := os.Stat(parent); pErr == nil {
				if _, ok := pathWithinRoot(activeRoot, parent); ok {
					target = parent
				} else {
					target = activeRoot
				}
			} else {
				target = activeRoot
			}
		}
	}
	if s.Host == nil {
		return map[string]any{"ok": true, "path": target}, nil
	}
	return map[string]any{"ok": true, "path": target}, s.Host.OpenPath(target)
}

func (s *Server) imageRetry(w http.ResponseWriter, r *http.Request) (any, error) {
	var opts jobs.RetryOptions
	if r.Body != nil && r.ContentLength != 0 {
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&opts); err != nil && !errors.Is(err, io.EOF) {
			return nil, bad("重试参数格式错误")
		}
	}
	id := r.PathValue("id")
	if newModel := strings.TrimSpace(opts.ModelRef); strings.HasPrefix(newModel, "site:") {
		if im, err := s.DB.GetImage(id); err == nil {
			var prevSpec jobs.Spec
			_ = json.Unmarshal(im.Meta, &prevSpec)
			modelID := strings.TrimPrefix(newModel, "site:")
			specID, effRes, effQual := s.resolveSiteSpec(r.Context(), modelID, prevSpec.Resolution, prevSpec.Quality)
			opts.SiteSpecID = specID
			if effRes != "" {
				opts.Resolution = effRes
			}
			if effQual != "" {
				opts.Quality = effQual
			}
		}
	}
	if err := s.Jobs.RetryWithOptions(id, opts); err != nil {
		return nil, bad(err.Error())
	}
	im, _ := s.DB.GetImage(id)
	return map[string]any{"ok": true, "image": im}, nil
}

func (s *Server) imageCancel(w http.ResponseWriter, r *http.Request) (any, error) {
	if err := s.Jobs.Cancel(r.PathValue("id")); err != nil {
		return nil, bad(err.Error())
	}
	return okv, nil
}

func (s *Server) imageCopy(w http.ResponseWriter, r *http.Request) (any, error) {
	im, err := s.DB.GetImage(r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	if im.Path == "" {
		return nil, bad("图片尚未生成完成")
	}
	return okv, s.Host.CopyImage(im.Path)
}

func (s *Server) queue(w http.ResponseWriter, r *http.Request) (any, error) {
	active, err := s.DB.ActiveImages()
	if err != nil {
		return nil, err
	}
	return map[string]any{"active": active, "count": len(active)}, nil
}

// ---------- shared image helpers ----------

func sniffImageExt(b []byte) string {
	switch {
	case bytes.HasPrefix(b, []byte{0x89, 'P', 'N', 'G'}):
		return ".png"
	case bytes.HasPrefix(b, []byte{0xFF, 0xD8}):
		return ".jpg"
	case len(b) > 12 && string(b[0:4]) == "RIFF" && string(b[8:12]) == "WEBP":
		return ".webp"
	case bytes.HasPrefix(b, []byte("GIF8")):
		return ".gif"
	case len(b) >= 12 && string(b[4:8]) == "ftyp":
		brand := string(b[8:12])
		if brand == "avif" || brand == "avis" {
			return ".avif"
		}
		if brand == "heic" || brand == "heix" || brand == "mif1" {
			return ".heic"
		}
	}
	return ".png"
}

func imgName(idx int, b []byte) string {
	return fmt.Sprintf("%02d%s", idx+1, sniffImageExt(b))
}

func inspectBytes(b []byte) (int, int, string, []byte) {
	sum := sha256.Sum256(b)
	w, h := 0, 0
	if cfg, _, err := image.DecodeConfig(bytes.NewReader(b)); err == nil {
		w, h = cfg.Width, cfg.Height
	}
	var thumb []byte
	if src, _, err := image.Decode(bytes.NewReader(b)); err == nil {
		bd := src.Bounds()
		sw, sh := bd.Dx(), bd.Dy()
		const max = 480
		if sw > max || sh > max {
			if sw >= sh {
				sh = sh * max / sw
				sw = max
			} else {
				sw = sw * max / sh
				sh = max
			}
		}
		dst := image.NewRGBA(image.Rect(0, 0, sw, sh))
		draw.CatmullRom.Scale(dst, dst.Bounds(), src, bd, draw.Over, nil)
		var out bytes.Buffer
		if jpeg.Encode(&out, dst, &jpeg.Options{Quality: 82}) == nil {
			thumb = out.Bytes()
		}
	}
	return w, h, hex.EncodeToString(sum[:]), thumb
}

func inspectAndThumb(dir string, idx int, b []byte) (int, int, string, string) {
	w, h, sha, thumb := inspectBytes(b)
	tp := ""
	if len(thumb) > 0 {
		p := filepath.Join(dir, ".thumbs", fmt.Sprintf("%02d.jpg", idx+1))
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if os.WriteFile(p, thumb, 0o644) == nil {
			tp = p
		}
	}
	return w, h, sha, tp
}
