package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/yang0/handraw-client/internal/site"
)

type assetKitBatchGenTarget struct {
	Kind   string `json:"kind"` // character | prop | scene
	ItemID string `json:"itemId"`
}

type assetKitBatchGenReq struct {
	Items             []assetKitBatchGenTarget `json:"items"`
	StyleID           string                   `json:"styleId"`
	ModelRef          string                   `json:"modelRef"`
	Resolution        string                   `json:"resolution"`        // 1k | 2k
	Concurrency       int                      `json:"concurrency"`       // default 3, clamp [1, 4]
	SkipExisting      *bool                    `json:"skipExisting"`      // default true
	IncludeExtraLooks bool                     `json:"includeExtraLooks"` // default false
}

type assetKitBatchGenJob struct {
	ID           string             `json:"id"`
	KitID        string             `json:"kitId"`
	Status       string             `json:"status"` // running | done | stopped | error
	Total        int                `json:"total"`
	Completed    int                `json:"completed"`
	Failed       int                `json:"failed"`
	Skipped      int                `json:"skipped"`
	Active       int                `json:"active,omitempty"`
	ActiveKeys   []string           `json:"activeKeys,omitempty"` // ["character:id", "prop:id", ...]
	FailedKeys   map[string]string  `json:"failedKeys,omitempty"`
	Concurrency  int                `json:"concurrency,omitempty"`
	CurrentLabel string             `json:"currentLabel,omitempty"`
	LastError    string             `json:"lastError,omitempty"`
	DurationMs   int64              `json:"durationMs,omitempty"`
	StartedAt    string             `json:"startedAt"`
	UpdatedAt    string             `json:"updatedAt"`
	cancel       context.CancelFunc `json:"-"`
}

func cloneAssetKitBatchGenJob(j *assetKitBatchGenJob) assetKitBatchGenJob {
	cp := *j
	if len(j.ActiveKeys) > 0 {
		cp.ActiveKeys = append([]string(nil), j.ActiveKeys...)
	}
	if len(j.FailedKeys) > 0 {
		cp.FailedKeys = make(map[string]string, len(j.FailedKeys))
		for k, v := range j.FailedKeys {
			cp.FailedKeys[k] = v
		}
	}
	return cp
}

var (
	assetKitBatchGenMu   sync.Mutex
	assetKitBatchGenJobs = map[string]*assetKitBatchGenJob{} // kitID -> latest job
)

type assetKitBatchStep struct {
	kind         string // character | prop | scene
	itemID       string
	name         string
	roleTag      string
	baseFeatures string
	lookID       string
	lookLabel    string
	lockBaseRef  bool
	baseRefPath  string // pre-existing look 0 path if any
	inscription  string
	description  string
	styleID      string
	layout       string
	ratio        string
	isPrimary    bool
}

// assetKitBatchUnit represents one entity; a character with multiple looks holds ordered steps
// so look 0 runs before look 1..N for face-locking while distinct entities run in parallel.
type assetKitBatchUnit struct {
	kind   string
	itemID string
	name   string
	steps  []assetKitBatchStep
}

func refSpecsFirstPath(specs []generateItemRef) string {
	for _, rs := range specs {
		if p := firstStr(strings.TrimSpace(rs.Path), strings.TrimSpace(rs.LocalPath)); p != "" {
			return p
		}
	}
	return ""
}

func planAssetKitBatchGen(kit *AssetKit, req assetKitBatchGenReq) ([]assetKitBatchUnit, int, int) {
	if kit == nil {
		return nil, 0, 0
	}
	skipExisting := true
	if req.SkipExisting != nil {
		skipExisting = *req.SkipExisting
	}
	defaultStyle := firstStr(strings.TrimSpace(req.StyleID), strings.TrimSpace(kit.DefaultStyleID))

	// Build requested filter map; empty Items means all characters + props + scenes in kit.
	filterAll := len(req.Items) == 0
	wanted := map[string]bool{}
	for _, t := range req.Items {
		k := normalizeAssetKind(t.Kind)
		id := strings.TrimSpace(t.ItemID)
		if k != "" && id != "" {
			wanted[k+":"+id] = true
		}
	}

	var units []assetKitBatchUnit
	totalImgs := 0
	skipped := 0

	for _, ch := range kit.Characters {
		if !filterAll && !wanted["character:"+ch.ID] {
			continue
		}
		looks := ch.Looks
		if len(looks) == 0 {
			looks = []NovelCharacterLook{{
				ID:         "look_base",
				Label:      "默认常态",
				Appearance: ch.Appearance,
				StyleID:    defaultStyle,
				RefSpecs:   ch.RefSpecs,
			}}
		}
		// Pick primary look index (ActiveLook or index 0).
		primIdx := 0
		if ch.ActiveLookID != "" {
			for i, lk := range looks {
				if lk.ID == ch.ActiveLookID {
					primIdx = i
					break
				}
			}
		}
		basePath := refSpecsFirstPath(looks[0].RefSpecs)
		if basePath == "" {
			basePath = refSpecsFirstPath(ch.RefSpecs)
		}

		var order []int
		if req.IncludeExtraLooks {
			// Always generate look 0 first so subsequent looks can face-lock onto it.
			for i := range looks {
				order = append(order, i)
			}
		} else {
			order = []int{primIdx}
		}

		var steps []assetKitBatchStep
		for _, idx := range order {
			lk := looks[idx]
			existingPath := refSpecsFirstPath(lk.RefSpecs)
			if existingPath == "" && idx == primIdx && len(ch.Looks) == 0 {
				existingPath = refSpecsFirstPath(ch.RefSpecs)
			}
			if skipExisting && existingPath != "" {
				skipped++
				continue
			}
			desc := firstStr(strings.TrimSpace(lk.Appearance), strings.TrimSpace(ch.Appearance), ch.Name)
			effStyle := firstStr(strings.TrimSpace(req.StyleID), strings.TrimSpace(lk.StyleID), defaultStyle)
			steps = append(steps, assetKitBatchStep{
				kind:         "character",
				itemID:       ch.ID,
				name:         ch.Name,
				roleTag:      ch.RoleTag,
				baseFeatures: ch.BaseFeatures,
				lookID:       lk.ID,
				lookLabel:    lk.Label,
				lockBaseRef:  idx > 0 && lk.LockBaseRef,
				baseRefPath:  basePath,
				description:  desc,
				styleID:      effStyle,
				layout:       "IP-002",
				ratio:        "16:9",
				isPrimary:    idx == 0 || idx == primIdx,
			})
		}
		if len(steps) > 0 {
			units = append(units, assetKitBatchUnit{kind: "character", itemID: ch.ID, name: ch.Name, steps: steps})
			totalImgs += len(steps)
		}
	}

	for _, pr := range kit.Props {
		if !filterAll && !wanted["prop:"+pr.ID] {
			continue
		}
		if skipExisting && refSpecsFirstPath(pr.RefSpecs) != "" {
			skipped++
			continue
		}
		effStyle := firstStr(strings.TrimSpace(req.StyleID), strings.TrimSpace(pr.StyleID), defaultStyle)
		units = append(units, assetKitBatchUnit{
			kind:   "prop",
			itemID: pr.ID,
			name:   pr.Name,
			steps: []assetKitBatchStep{{
				kind:        "prop",
				itemID:      pr.ID,
				name:        pr.Name,
				inscription: pr.Inscription,
				description: firstStr(strings.TrimSpace(pr.Description), pr.Name),
				styleID:     effStyle,
				ratio:       "1:1",
			}},
		})
		totalImgs++
	}

	for _, sc := range kit.Scenes {
		if !filterAll && !wanted["scene:"+sc.ID] {
			continue
		}
		exPath := refSpecsFirstPath(sc.RefSpecs)
		if exPath == "" && len(sc.Variants) > 0 {
			exPath = refSpecsFirstPath(sc.Variants[0].RefSpecs)
		}
		if skipExisting && exPath != "" {
			skipped++
			continue
		}
		varStyle := ""
		if len(sc.Variants) > 0 {
			varStyle = sc.Variants[0].StyleID
		}
		effStyle := firstStr(strings.TrimSpace(req.StyleID), strings.TrimSpace(varStyle), defaultStyle)
		units = append(units, assetKitBatchUnit{
			kind:   "scene",
			itemID: sc.ID,
			name:   sc.Name,
			steps: []assetKitBatchStep{{
				kind:        "scene",
				itemID:      sc.ID,
				name:        sc.Name,
				description: firstStr(strings.TrimSpace(sc.Description), sc.Name),
				styleID:     effStyle,
				ratio:       "16:9",
			}},
		})
		totalImgs++
	}

	return units, totalImgs, skipped
}

func isAssetBatchGenFatalErr(err error) bool {
	if err == nil {
		return false
	}
	var ae *apiError
	if errors.As(err, &ae) {
		if ae.Status == http.StatusPaymentRequired || ae.Status == http.StatusUnauthorized ||
			ae.Code == "insufficient_cash" || ae.Code == "site_model_required" {
			return true
		}
	}
	var se *site.APIError
	if errors.As(err, &se) {
		if se.Status == http.StatusPaymentRequired || se.Status == http.StatusUnauthorized {
			return true
		}
	}
	low := strings.ToLower(err.Error())
	for _, kw := range []string{"余额不足", "insufficient", "未登录", "登录已过期", "not logged in"} {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

func (s *Server) persistBatchGenImageToKit(kitID string, st assetKitBatchStep, imgPath string) (string, error) {
	s.assetKitMu.Lock()
	defer s.assetKitMu.Unlock()
	kit, err := s.loadAssetKitDocUnlocked(kitID)
	if err != nil || kit == nil {
		return "", fmt.Errorf("未找到资产库")
	}
	prefix := st.itemID
	if st.kind == "character" && st.lookID != "" {
		prefix = st.itemID + "_" + st.lookID
	}
	staged := imgPath
	if sp, sErr := stageAssetKitImage(kit.ID, prefix, imgPath); sErr == nil && sp != "" {
		staged = sp
	}
	switch st.kind {
	case "character":
		for i := range kit.Characters {
			if kit.Characters[i].ID != st.itemID {
				continue
			}
			ch := &kit.Characters[i]
			spec := []generateItemRef{{Path: staged, Role: "角色长相", Label: ch.Name, Note: st.description}}
			if len(ch.Looks) == 0 {
				ch.Looks = []NovelCharacterLook{{
					ID:         firstStr(st.lookID, "look_base"),
					Label:      firstStr(st.lookLabel, "默认常态"),
					Appearance: firstStr(ch.Appearance, st.description),
					StyleID:    st.styleID,
					RefSpecs:   spec,
				}}
				ch.ActiveLookID = ch.Looks[0].ID
				ch.RefSpecs = spec
			} else {
				matched := false
				for j := range ch.Looks {
					if ch.Looks[j].ID == st.lookID {
						ch.Looks[j].RefSpecs = spec
						if ch.Looks[j].StyleID == "" && st.styleID != "" {
							ch.Looks[j].StyleID = st.styleID
						}
						matched = true
						break
					}
				}
				if !matched {
					ch.Looks[0].RefSpecs = spec
				}
				if st.isPrimary || refSpecsFirstPath(ch.RefSpecs) == "" {
					ch.RefSpecs = spec
				}
			}
			break
		}
	case "prop":
		for i := range kit.Props {
			if kit.Props[i].ID != st.itemID {
				continue
			}
			kit.Props[i].RefSpecs = []generateItemRef{{Path: staged, Role: "服装道具", Label: kit.Props[i].Name, Note: kit.Props[i].Description}}
			if kit.Props[i].StyleID == "" && st.styleID != "" {
				kit.Props[i].StyleID = st.styleID
			}
			break
		}
	case "scene":
		for i := range kit.Scenes {
			if kit.Scenes[i].ID != st.itemID {
				continue
			}
			spec := []generateItemRef{{Path: staged, Role: "场景氛围", Label: kit.Scenes[i].Name, Note: kit.Scenes[i].Description}}
			kit.Scenes[i].RefSpecs = spec
			if len(kit.Scenes[i].Variants) > 0 {
				kit.Scenes[i].Variants[0].RefSpecs = spec
				if kit.Scenes[i].Variants[0].StyleID == "" && st.styleID != "" {
					kit.Scenes[i].Variants[0].StyleID = st.styleID
				}
			}
			break
		}
	}
	if _, err := s.saveAssetKitDocUnlocked(kit); err != nil {
		return staged, err
	}
	return staged, nil
}

func (s *Server) assetKitBatchGenStart(_ http.ResponseWriter, r *http.Request) (any, error) {
	s.EnsureAssetKitsMigrated()
	kitID := strings.TrimSpace(r.PathValue("id"))
	var req assetKitBatchGenReq
	if err := decode(r, &req); err != nil {
		return nil, err
	}

	assetKitBatchGenMu.Lock()
	if cur, ok := assetKitBatchGenJobs[kitID]; ok && cur.Status == "running" {
		assetKitBatchGenMu.Unlock()
		return nil, bad("该资产库已有批量生图任务正在运行，请等待完成或先终止")
	}
	assetKitBatchGenMu.Unlock()

	s.assetKitMu.Lock()
	kit, err := s.loadAssetKitDocUnlocked(kitID)
	s.assetKitMu.Unlock()
	if err != nil || kit == nil {
		return nil, notFound("未找到指定的资产库")
	}

	units, totalImgs, skipped := planAssetKitBatchGen(kit, req)
	if totalImgs == 0 {
		return nil, bad("所选条目均已有图片（如需重绘请取消勾选「跳过已有图片」）")
	}

	concurrency := req.Concurrency
	if concurrency <= 0 {
		concurrency = 3
	}
	if concurrency > 4 {
		concurrency = 4
	}
	resMode := strings.ToLower(strings.TrimSpace(req.Resolution))
	if resMode != "2k" && resMode != "4k" {
		resMode = "1k"
	}
	eraSpec := strings.TrimSpace(kit.EraSpec)
	worldSummary := strings.TrimSpace(kit.Summary)
	modelRef := strings.TrimSpace(req.ModelRef)

	ctx, cancel := context.WithCancel(context.Background())
	started := time.Now()
	now := started.UTC().Format(time.RFC3339)
	job := &assetKitBatchGenJob{
		ID:          "akg_" + newShortID(),
		KitID:       kitID,
		Status:      "running",
		Total:       totalImgs,
		Skipped:     skipped,
		Concurrency: concurrency,
		FailedKeys:  map[string]string{},
		StartedAt:   now,
		UpdatedAt:   now,
		cancel:      cancel,
	}
	assetKitBatchGenMu.Lock()
	assetKitBatchGenJobs[kitID] = job
	assetKitBatchGenMu.Unlock()

	go func() {
		defer cancel()
		sem := make(chan struct{}, concurrency)
		var wg sync.WaitGroup
		waitTrue := true
		activeSet := map[string]int{}
		syncActiveLocked := func() {
			keys := make([]string, 0, len(activeSet))
			for k, cnt := range activeSet {
				if cnt > 0 {
					keys = append(keys, k)
				}
			}
			job.ActiveKeys = keys
		}

		for _, u := range units {
			if ctx.Err() != nil {
				break
			}
			wg.Add(1)
			go func(unit assetKitBatchUnit) {
				defer wg.Done()
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-ctx.Done():
					return
				}
				baseRefPath := ""
				unitKey := unit.kind + ":" + unit.itemID
				for _, step := range unit.steps {
					if ctx.Err() != nil {
						return
					}
					lbl := unit.name
					if step.lookLabel != "" && step.lookLabel != "默认常态" {
						lbl = unit.name + " · " + step.lookLabel
					}
					assetKitBatchGenMu.Lock()
					job.Active++
					activeSet[unitKey]++
					syncActiveLocked()
					if job.Active > 1 {
						job.CurrentLabel = fmt.Sprintf("并发 %d 张（含 %s）", job.Active, lbl)
					} else {
						job.CurrentLabel = lbl
					}
					job.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
					assetKitBatchGenMu.Unlock()

					effBaseRef := ""
					if step.lockBaseRef {
						effBaseRef = firstStr(baseRefPath, step.baseRefPath)
					}
					res, gErr := s.executeNovelAssetImage(ctx, novelAssetImageReq{
						Kind:         step.kind,
						ID:           step.itemID,
						Name:         step.name,
						RoleTag:      step.roleTag,
						BaseFeatures: step.baseFeatures,
						LookID:       step.lookID,
						LookLabel:    step.lookLabel,
						BaseRefPath:  effBaseRef,
						LockBaseRef:  effBaseRef != "",
						EraSpec:      eraSpec,
						Inscription:  step.inscription,
						Description:  step.description,
						WorldSummary: worldSummary,
						Style:        step.styleID,
						Layout:       step.layout,
						Ratio:        step.ratio,
						ModelRef:     modelRef,
						Resolution:   resMode,
						Wait:         &waitTrue,
					})

					imgPath := ""
					if gErr == nil && res != nil {
						imgPath = strings.TrimSpace(asString(res["path"]))
						if imgPath == "" {
							if im, ok := res["image"].(map[string]any); ok {
								imgPath = strings.TrimSpace(asString(im["path"]))
							}
						}
						if imgPath == "" {
							gErr = fmt.Errorf("未返回图片路径")
						}
					}
					if gErr == nil {
						stagedPath, pErr := s.persistBatchGenImageToKit(kitID, step, imgPath)
						if pErr != nil {
							gErr = pErr
						} else if step.isPrimary && stagedPath != "" {
							baseRefPath = stagedPath
						}
					}

					fatal := isAssetBatchGenFatalErr(gErr)
					assetKitBatchGenMu.Lock()
					job.Active--
					if activeSet[unitKey] > 0 {
						activeSet[unitKey]--
					}
					syncActiveLocked()
					if gErr != nil {
						if ctx.Err() == nil || fatal {
							job.Failed++
							job.LastError = gErr.Error()
							job.FailedKeys[unitKey] = gErr.Error()
						}
					} else {
						job.Completed++
						delete(job.FailedKeys, unitKey)
					}
					job.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
					assetKitBatchGenMu.Unlock()

					if fatal {
						cancel()
						return
					}
				}
			}(u)
		}
		wg.Wait()

		assetKitBatchGenMu.Lock()
		job.Active = 0
		job.ActiveKeys = nil
		job.DurationMs = time.Since(started).Milliseconds()
		if job.Status == "running" {
			if ctx.Err() != nil && job.LastError == "" {
				job.Status = "stopped"
			} else if job.Failed > 0 && job.Completed == 0 {
				job.Status = "error"
			} else if ctx.Err() != nil {
				job.Status = "stopped"
			} else {
				job.Status = "done"
			}
		}
		job.CurrentLabel = ""
		job.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		assetKitBatchGenMu.Unlock()
	}()

	return map[string]any{"ok": true, "job": cloneAssetKitBatchGenJob(job)}, nil
}

func (s *Server) assetKitBatchGenStatus(_ http.ResponseWriter, r *http.Request) (any, error) {
	kitID := strings.TrimSpace(r.PathValue("id"))
	assetKitBatchGenMu.Lock()
	defer assetKitBatchGenMu.Unlock()
	if j, ok := assetKitBatchGenJobs[kitID]; ok {
		return map[string]any{"job": cloneAssetKitBatchGenJob(j)}, nil
	}
	return map[string]any{"job": nil}, nil
}

func (s *Server) assetKitBatchGenStop(_ http.ResponseWriter, r *http.Request) (any, error) {
	kitID := strings.TrimSpace(r.PathValue("id"))
	assetKitBatchGenMu.Lock()
	defer assetKitBatchGenMu.Unlock()
	if j, ok := assetKitBatchGenJobs[kitID]; ok && j.cancel != nil {
		j.cancel()
		j.Status = "stopped"
		j.Active = 0
		j.ActiveKeys = nil
		j.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		return map[string]any{"ok": true}, nil
	}
	return map[string]any{"ok": false}, nil
}
