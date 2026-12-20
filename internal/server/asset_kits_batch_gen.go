package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/site"
)

type assetKitBatchGenTarget struct {
	LookID string `json:"lookId,omitempty"`
	Kind   string `json:"kind"` // character | prop | scene
	ItemID string `json:"itemId"`
}

type assetKitBatchGenReq struct {
	Items             []assetKitBatchGenTarget `json:"items"`
	StyleID           string                   `json:"styleId"`
	ModelRef          string                   `json:"modelRef"`
	Resolution        string                   `json:"resolution"`        // 1k | 2k
	Concurrency       int                      `json:"concurrency"`       // default 3, clamp [1, 15]
	SkipExisting      *bool                    `json:"skipExisting"`      // default true
	IncludeExtraLooks bool                     `json:"includeExtraLooks"` // default false
}

// Submissions for a running kit share the same concurrency limit and cancellation.
// All mutable fields except the semaphore are guarded by assetKitBatchGenMu.
type assetKitBatchRun struct {
	ctx         context.Context
	started     time.Time
	sem         chan struct{}
	submissions int
	active      map[string]int
	looks       map[string]int
	labels      map[string]string
}

type assetKitBatchGenJob struct {
	run            *assetKitBatchRun
	PendingKeys    map[string]bool    `json:"pendingKeys,omitempty"` // queued or running, by exact target
	ID             string             `json:"id"`
	KitID          string             `json:"kitId"`
	Status         string             `json:"status"` // running | done | stopped | error
	Total          int                `json:"total"`
	Completed      int                `json:"completed"`
	Failed         int                `json:"failed"`
	Skipped        int                `json:"skipped"`
	Active         int                `json:"active,omitempty"`
	ActiveKeys     []string           `json:"activeKeys,omitempty"`     // ["character:id", "prop:id", ...]
	ActiveLookKeys []string           `json:"activeLookKeys,omitempty"` // ["character:id:lookId", ...]
	FailedKeys     map[string]string  `json:"failedKeys,omitempty"`
	Concurrency    int                `json:"concurrency,omitempty"`
	CurrentLabel   string             `json:"currentLabel,omitempty"`
	LastError      string             `json:"lastError,omitempty"`
	DurationMs     int64              `json:"durationMs,omitempty"`
	StartedAt      string             `json:"startedAt"`
	UpdatedAt      string             `json:"updatedAt"`
	cancel         context.CancelFunc `json:"-"`
}

func cloneAssetKitBatchGenJob(j *assetKitBatchGenJob) assetKitBatchGenJob {
	cp := *j
	cp.run = nil
	cp.PendingKeys = make(map[string]bool, len(j.PendingKeys))
	for k := range j.PendingKeys {
		cp.PendingKeys[k] = true
	}
	if len(j.ActiveKeys) > 0 {
		cp.ActiveKeys = append([]string(nil), j.ActiveKeys...)
	}
	if len(j.ActiveLookKeys) > 0 {
		cp.ActiveLookKeys = append([]string(nil), j.ActiveLookKeys...)
	}
	if j.FailedKeys != nil {
		cp.FailedKeys = make(map[string]string, len(j.FailedKeys))
		for k, v := range j.FailedKeys {
			cp.FailedKeys[k] = v
		}
	}
	return cp
}

func normalizeLookDeriveMode(mode string, lockBaseRef bool) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "lock_face":
		return "lock_face"
	case "lock_outfit":
		return "lock_outfit"
	case "age_shift":
		return "age_shift"
	case "state_variant":
		return "state_variant"
	case "independent":
		return "independent"
	}
	if lockBaseRef {
		return "lock_face"
	}
	return "independent"
}

func inferLookDeriveMode(label, periodTag, appearance string) string {
	txt := strings.TrimSpace(label) + " " + strings.TrimSpace(periodTag)
	if strings.TrimSpace(txt) == "" {
		txt = strings.TrimSpace(appearance)
	}
	for _, kw := range []string{"易容", "化形", "变身", "本体", "魔化", "妖化", "兽形", "分身", "换脸"} {
		if strings.Contains(txt, kw) {
			return "independent"
		}
	}
	for _, kw := range []string{"面具", "蒙面", "面纱", "覆面", "头盔", "遮面", "斗笠遮"} {
		if strings.Contains(txt, kw) {
			return "lock_outfit"
		}
	}
	for _, kw := range []string{"战损", "受伤", "重伤", "血污", "破损", "淋雨", "爆发", "黑化", "燃血", "觉醒", "入魔", "中毒", "狼狈"} {
		if strings.Contains(txt, kw) {
			return "state_variant"
		}
	}
	for _, kw := range []string{"少年", "幼年", "童年", "孩童", "青年", "中年", "老年", "晚年", "苍老", "白发", "暮年", "年后", "成年", "十岁", "十二岁"} {
		if strings.Contains(txt, kw) {
			return "age_shift"
		}
	}
	return "lock_face"
}

// orderLooksTopologically groups character look indices into dependency waves so every parent look
// (sourceLookId, defaulting to looks[0]) finishes before its derived looks run, while independent
// or sibling looks in the same wave can execute concurrently. Cycles fall back cleanly to order.
func orderLooksTopologically(looks []NovelCharacterLook) [][]int {
	n := len(looks)
	if n == 0 {
		return nil
	}
	idxByID := make(map[string]int, n)
	for i, lk := range looks {
		idxByID[lk.ID] = i
	}
	parentOf := make([]int, n)
	for i := range looks {
		parentOf[i] = -1
		if i == 0 && strings.TrimSpace(looks[i].SourceLookID) == "" {
			continue
		}
		dm := normalizeLookDeriveMode(looks[i].DeriveMode, looks[i].LockBaseRef)
		if dm == "independent" {
			continue
		}
		srcID := strings.TrimSpace(looks[i].SourceLookID)
		if srcID == "" && i > 0 {
			srcID = looks[0].ID
		}
		if pIdx, ok := idxByID[srcID]; ok && pIdx != i {
			parentOf[i] = pIdx
		}
	}

	placed := make([]bool, n)
	var waves [][]int
	for {
		var wave []int
		for i := 0; i < n; i++ {
			if placed[i] {
				continue
			}
			if parentOf[i] < 0 || placed[parentOf[i]] {
				wave = append(wave, i)
			}
		}
		if len(wave) == 0 {
			break
		}
		for _, i := range wave {
			placed[i] = true
		}
		waves = append(waves, wave)
	}
	// Cycle guard: emit any remaining looks in original order.
	var rem []int
	for i := 0; i < n; i++ {
		if !placed[i] {
			rem = append(rem, i)
		}
	}
	if len(rem) > 0 {
		waves = append(waves, rem)
	}
	return waves
}

var (
	assetKitBatchGenMu   sync.Mutex
	assetKitBatchGenJobs = map[string]*assetKitBatchGenJob{} // kitID -> latest job
)

type assetKitBatchStep struct {
	revision     int
	variantID    string
	kind         string // character | prop | scene
	itemID       string
	name         string
	roleTag      string
	baseFeatures string
	lookID       string
	lookLabel    string
	periodTag    string
	deriveMode   string
	sourceLookID string
	lockBaseRef  bool
	baseRefPath  string // pre-existing parent look path if any
	inscription  string
	description  string
	lookContrast string // sibling look labels and appearance summaries for contrast
	styleID      string
	layout       string
	ratio        string
	isPrimary    bool
}

// assetKitBatchUnit represents one entity; a character with multiple looks holds topological
// dependency waves so parent looks finish before derived looks, while sibling looks run in parallel.
type assetKitBatchUnit struct {
	kind             string
	itemID           string
	name             string
	initialLookPaths map[string]string
	steps            []assetKitBatchStep   // flat view for callers/tests
	stepWaves        [][]assetKitBatchStep // ordered dependency waves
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
	selectedLooks := map[string]map[string]bool{}
	for _, t := range req.Items {
		k := normalizeAssetKind(t.Kind)
		id := strings.TrimSpace(t.ItemID)
		if k != "" && id != "" {
			wanted[k+":"+id] = true
			if k == "character" && t.LookID != "" {
				if selectedLooks[id] == nil {
					selectedLooks[id] = map[string]bool{}
				}
				selectedLooks[id][t.LookID] = true
			}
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
		initPaths := map[string]string{}
		for i, lk := range looks {
			p := refSpecsFirstPath(lk.RefSpecs)
			if p == "" && i == primIdx && len(ch.Looks) == 0 {
				p = refSpecsFirstPath(ch.RefSpecs)
			}
			if p != "" {
				initPaths[lk.ID] = p
			}
		}

		var idxWaves [][]int
		if req.IncludeExtraLooks || len(selectedLooks[ch.ID]) > 0 {
			idxWaves = orderLooksTopologically(looks)
		} else {
			idxWaves = [][]int{{primIdx}}
		}

		var stepWaves [][]assetKitBatchStep
		var flatSteps []assetKitBatchStep
		for _, idxs := range idxWaves {
			var waveSteps []assetKitBatchStep
			for _, idx := range idxs {
				lk := looks[idx]
				if selected := selectedLooks[ch.ID]; len(selected) > 0 && !selected[lk.ID] {
					continue
				}
				existingPath := initPaths[lk.ID]
				if skipExisting && !lk.NeedsUpdate && existingPath != "" {
					skipped++
					continue
				}
				dm := "independent"
				srcID := ""
				if idx > 0 || strings.TrimSpace(lk.SourceLookID) != "" {
					dm = normalizeLookDeriveMode(lk.DeriveMode, lk.LockBaseRef)
					if dm != "independent" {
						srcID = strings.TrimSpace(lk.SourceLookID)
						if srcID == "" && idx > 0 {
							srcID = looks[0].ID
						}
						if srcID == lk.ID {
							srcID = ""
							dm = "independent"
						}
					}
				}
				desc := firstStr(strings.TrimSpace(lk.Appearance), strings.TrimSpace(ch.Appearance), ch.Name)
				contrastParts := make([]string, 0, len(looks)-1)
				for _, sibling := range looks {
					if sibling.ID == lk.ID { continue }
					text := firstStr(strings.TrimSpace(sibling.Appearance), strings.TrimSpace(ch.Appearance), sibling.Label)
					contrastParts = append(contrastParts, firstStr(sibling.Label, sibling.ID)+"："+firstNRunes(text, 100))
				}
				effStyle := firstStr(strings.TrimSpace(req.StyleID), strings.TrimSpace(lk.StyleID), defaultStyle)
				st := assetKitBatchStep{
					kind:         "character",
					itemID:       ch.ID,
					name:         ch.Name,
					roleTag:      ch.RoleTag,
					baseFeatures: ch.BaseFeatures,
					lookID:       lk.ID, revision: lk.Revision,
					lookLabel:    lk.Label,
					periodTag:    lk.PeriodTag,
					deriveMode:   dm,
					sourceLookID: srcID,
					lockBaseRef:  dm != "independent" && srcID != "",
					baseRefPath:  initPaths[srcID],
					description:  desc,
					lookContrast: strings.Join(contrastParts, "；"),
					styleID:      effStyle,
					layout:       "IP-002",
					ratio:        "16:9",
					isPrimary:    idx == 0 || idx == primIdx,
				}
				waveSteps = append(waveSteps, st)
				flatSteps = append(flatSteps, st)
			}
			if len(waveSteps) > 0 {
				stepWaves = append(stepWaves, waveSteps)
			}
		}
		if len(flatSteps) > 0 {
			units = append(units, assetKitBatchUnit{
				kind:             "character",
				itemID:           ch.ID,
				name:             ch.Name,
				initialLookPaths: initPaths,
				steps:            flatSteps,
				stepWaves:        stepWaves,
			})
			totalImgs += len(flatSteps)
		}
	}

	for _, pr := range kit.Props {
		if !filterAll && !wanted["prop:"+pr.ID] {
			continue
		}
		if skipExisting && !pr.NeedsUpdate && refSpecsFirstPath(pr.RefSpecs) != "" {
			skipped++
			continue
		}
		effStyle := firstStr(strings.TrimSpace(req.StyleID), strings.TrimSpace(pr.StyleID), defaultStyle)
		step := assetKitBatchStep{
			kind:        "prop",
			itemID:      pr.ID,
			name:        pr.Name,
			inscription: pr.Inscription, revision: pr.Revision,
			description: firstStr(strings.TrimSpace(pr.Description), pr.Name),
			styleID:     effStyle,
			ratio:       "1:1",
		}
		units = append(units, assetKitBatchUnit{
			kind:      "prop",
			itemID:    pr.ID,
			name:      pr.Name,
			steps:     []assetKitBatchStep{step},
			stepWaves: [][]assetKitBatchStep{{step}},
		})
		totalImgs++
	}

	for _, sc := range kit.Scenes {
		if !filterAll && !wanted["scene:"+sc.ID] {
			continue
		}
		exPath := refSpecsFirstPath(sc.RefSpecs)
		if exPath == "" && len(sc.Variants) > 0 {
			exPath = refSpecsFirstPath(sc.Variants[sceneVariantIndex(sc)].RefSpecs)
		}
		if skipExisting && !sc.NeedsUpdate && exPath != "" {
			skipped++
			continue
		}
		varStyle := ""
		if len(sc.Variants) > 0 {
			varStyle = sc.Variants[sceneVariantIndex(sc)].StyleID
		}
		effStyle := firstStr(strings.TrimSpace(req.StyleID), strings.TrimSpace(varStyle), defaultStyle)
		step := assetKitBatchStep{
			kind:   "scene",
			itemID: sc.ID,
			name:   sc.Name, revision: sc.Revision, variantID: sc.ActiveVariantID,
			description: firstStr(strings.TrimSpace(sc.Description), sc.Name),
			styleID:     effStyle,
			ratio:       "16:9",
		}
		units = append(units, assetKitBatchUnit{
			kind:      "scene",
			itemID:    sc.ID,
			name:      sc.Name,
			steps:     []assetKitBatchStep{step},
			stepWaves: [][]assetKitBatchStep{{step}},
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

func sceneVariantIndex(sc NovelScene) int {
	for i, v := range sc.Variants {
		if v.ID == sc.ActiveVariantID {
			return i
		}
	}
	return 0
}

func batchReview(k *AssetKit, step assetKitBatchStep) (*AssetReview, string) {
	switch step.kind {
	case "character":
		for i := range k.Characters {
			c := &k.Characters[i]
			if c.ID != step.itemID {
				continue
			}
			for j := range c.Looks {
				l := &c.Looks[j]
				if l.ID == step.lookID {
					return &l.AssetReview, refSpecsFirstPath(l.RefSpecs)
				}
			}
		}
	case "prop":
		for i := range k.Props {
			p := &k.Props[i]
			if p.ID == step.itemID {
				return &p.AssetReview, refSpecsFirstPath(p.RefSpecs)
			}
		}
	case "scene":
		for i := range k.Scenes {
			sc := &k.Scenes[i]
			if sc.ID == step.itemID && sc.ActiveVariantID == step.variantID {
				return &sc.AssetReview, refSpecsFirstPath(sc.RefSpecs)
			}
		}
	}
	return nil, ""
}

func confirmBatchAssets(k *AssetKit, units []assetKitBatchUnit) {
	for _, u := range units {
		for _, st := range u.steps {
			if review, _ := batchReview(k, st); review != nil {
				review.Pending = false
			}
		}
		if u.kind == "character" {
			for i := range k.Characters {
				if k.Characters[i].ID == u.itemID {
					k.Characters[i].Pending = false
				}
			}
		}
	}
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
	review, prev := batchReview(kit, st)
	if review == nil {
		return staged, fmt.Errorf("资产或造型已更改，结果保留在生成记录中")
	}
	if review.Revision != st.revision {
		review.PreviousImages = appendUniqueStrings(review.PreviousImages, staged)
		if _, err := s.saveAssetKitDocUnlocked(kit); err != nil {
			return staged, err
		}
		return staged, fmt.Errorf("生成期间设定已更改，旧结果已保留，未覆盖当前图片")
	}
	if prev != "" && prev != staged {
		review.PreviousImages = appendUniqueStrings(review.PreviousImages, prev)
	}
	review.NeedsUpdate = false
	review.Revision++
	review.ImageVersion = review.Revision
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
				kit.Scenes[i].Variants[sceneVariantIndex(kit.Scenes[i])].RefSpecs = spec
				if kit.Scenes[i].Variants[sceneVariantIndex(kit.Scenes[i])].StyleID == "" && st.styleID != "" {
					kit.Scenes[i].Variants[sceneVariantIndex(kit.Scenes[i])].StyleID = st.styleID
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

	s.assetKitMu.Lock()
	defer s.assetKitMu.Unlock()
	kit, err := s.loadAssetKitDocUnlocked(kitID)
	if err != nil || kit == nil {
		return nil, notFound("未找到指定的资产库")
	}

	units, totalImgs, skipped := planAssetKitBatchGen(kit, req)
	if totalImgs == 0 {
		return nil, bad("所选条目均已有图片（如需重绘请取消勾选「跳过已有图片」）")
	}

	// assetKitMu serializes submissions and result writes. Do not hold the
	// global job mutex across disk I/O.
	keys := make([]string, 0, totalImgs)
	for _, unit := range units {
		for _, step := range unit.steps {
			key := step.kind + ":" + step.itemID
			if step.kind == "character" && step.lookID != "" {
				key += ":" + step.lookID
			}
			keys = append(keys, key)
		}
	}
	assetKitBatchGenMu.Lock()
	if cur := assetKitBatchGenJobs[kitID]; cur != nil && cur.Status == "running" {
		for _, key := range keys {
			if cur.PendingKeys[key] {
				assetKitBatchGenMu.Unlock()
				return nil, bad("选中的资产或造型已在生图队列中，请勿重复提交")
			}
		}
	}
	assetKitBatchGenMu.Unlock()

	confirmBatchAssets(kit, units)
	if _, err := s.saveAssetKitDocUnlocked(kit); err != nil {
		return nil, err
	}
	concurrency := req.Concurrency
	if concurrency <= 0 {
		concurrency = 3
	}
	if concurrency > settings.MaxImageConcurrency {
		concurrency = settings.MaxImageConcurrency
	}
	resMode := strings.ToLower(strings.TrimSpace(req.Resolution))
	if resMode != "2k" && resMode != "4k" {
		resMode = "1k"
	}
	eraSpec := strings.TrimSpace(kit.EraSpec)
	worldSummary := strings.TrimSpace(kit.Summary)
	modelRef := strings.TrimSpace(req.ModelRef)

	assetKitBatchGenMu.Lock()
	job := assetKitBatchGenJobs[kitID]
	now := time.Now()
	if job == nil || job.Status != "running" || job.run.ctx.Err() != nil {
		runCtx, cancel := context.WithCancel(context.Background())
		job = &assetKitBatchGenJob{
			ID: "akg_" + newShortID(), KitID: kitID, Status: "running",
			Concurrency: concurrency, StartedAt: now.UTC().Format(time.RFC3339),
			FailedKeys: map[string]string{}, PendingKeys: map[string]bool{}, cancel: cancel,
			run: &assetKitBatchRun{ctx: runCtx, started: now, sem: make(chan struct{}, concurrency),
				active: map[string]int{}, looks: map[string]int{}, labels: map[string]string{}},
		}
		assetKitBatchGenJobs[kitID] = job
	}
	job.Total += totalImgs
	job.Skipped += skipped
	job.UpdatedAt = now.UTC().Format(time.RFC3339)
	for _, key := range keys {
		job.PendingKeys[key] = true
		delete(job.FailedKeys, key)
	}
	job.run.submissions++
	initialJob := cloneAssetKitBatchGenJob(job)
	assetKitBatchGenMu.Unlock()

	go func() {
		ctx, sem := job.run.ctx, job.run.sem
		var wg sync.WaitGroup
		waitTrue := true
		activeSet, activeLookSet := job.run.active, job.run.looks
		syncActiveLocked := func() {
			if job.Status != "running" {
				return
			}
			keys := make([]string, 0, len(activeSet))
			for k, cnt := range activeSet {
				if cnt > 0 {
					keys = append(keys, k)
				}
			}
			job.ActiveKeys = keys
			lKeys := make([]string, 0, len(activeLookSet))
			for k, cnt := range activeLookSet {
				if cnt > 0 {
					lKeys = append(lKeys, k)
				}
			}
			job.ActiveLookKeys = lKeys
			job.CurrentLabel = ""
			if job.Active > 1 {
				job.CurrentLabel = fmt.Sprintf("正在绘制 %d 张", job.Active)
			} else {
				for _, label := range job.run.labels {
					job.CurrentLabel = label
					break
				}
			}
		}

		for _, u := range units {
			if ctx.Err() != nil {
				break
			}
			wg.Add(1)
			go func(unit assetKitBatchUnit) {
				defer wg.Done()
				unitKey := unit.kind + ":" + unit.itemID
				var lookMu sync.Mutex
				lookPaths := map[string]string{}
				for k, v := range unit.initialLookPaths {
					lookPaths[k] = v
				}
				waves := unit.stepWaves
				if len(waves) == 0 && len(unit.steps) > 0 {
					for _, st := range unit.steps {
						waves = append(waves, []assetKitBatchStep{st})
					}
				}

				runStep := func(step assetKitBatchStep) {
					select {
					case sem <- struct{}{}:
						defer func() { <-sem }()
					case <-ctx.Done():
						return
					}
					if ctx.Err() != nil {
						return
					}
					lbl := unit.name
					if step.lookLabel != "" && step.lookLabel != "默认常态" {
						lbl = unit.name + " · " + step.lookLabel
					}
					lookKey := ""
					if step.kind == "character" && step.lookID != "" {
						lookKey = unitKey + ":" + step.lookID
					}

					assetKitBatchGenMu.Lock()
					if ctx.Err() != nil {
						assetKitBatchGenMu.Unlock()
						return
					}
					job.Active++
					activeSet[unitKey]++
					if lookKey != "" {
						activeLookSet[lookKey]++
					}
					targetKey := firstStr(lookKey, unitKey)
					job.run.labels[targetKey] = lbl
					syncActiveLocked()
					job.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
					assetKitBatchGenMu.Unlock()

					effBaseRef := ""
					if step.deriveMode != "independent" && step.sourceLookID != "" {
						lookMu.Lock()
						effBaseRef = firstStr(lookPaths[step.sourceLookID], step.baseRefPath)
						lookMu.Unlock()
					}
					res, gErr := s.executeNovelAssetImage(ctx, novelAssetImageReq{
						Kind:         step.kind,
						ID:           step.itemID,
						Name:         step.name,
						RoleTag:      step.roleTag,
						BaseFeatures: step.baseFeatures,
						LookID:       step.lookID,
						LookLabel:    step.lookLabel,
						PeriodTag:    step.periodTag,
						BaseRefPath:  effBaseRef,
						LockBaseRef:  step.deriveMode != "independent" && effBaseRef != "",
						DeriveMode:   step.deriveMode,
						EraSpec:      eraSpec,
						Inscription:  step.inscription,
						Description:  step.description,
						LookContrast: step.lookContrast,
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
					if gErr == nil && ctx.Err() != nil {
						gErr = ctx.Err()
					}
					if gErr == nil {
						stagedPath, pErr := s.persistBatchGenImageToKit(kitID, step, imgPath)
						if pErr != nil {
							gErr = pErr
						} else if step.lookID != "" && stagedPath != "" {
							lookMu.Lock()
							lookPaths[step.lookID] = stagedPath
							lookMu.Unlock()
						}
					}

					fatal := isAssetBatchGenFatalErr(gErr)
					assetKitBatchGenMu.Lock()
					delete(job.PendingKeys, targetKey)
					delete(job.run.labels, targetKey)
					if job.Active > 0 {
						job.Active--
					}
					if activeSet[unitKey] > 0 {
						activeSet[unitKey]--
					}
					if lookKey != "" && activeLookSet[lookKey] > 0 {
						activeLookSet[lookKey]--
					}
					syncActiveLocked()
					if gErr != nil {
						if ctx.Err() == nil || fatal {
							job.Failed++
							job.LastError = gErr.Error()
							job.FailedKeys[firstStr(lookKey, unitKey)] = gErr.Error()
						}
					} else {
						job.Completed++
						delete(job.FailedKeys, firstStr(lookKey, unitKey))
					}
					job.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
					if fatal {
						job.cancel()
					}
					assetKitBatchGenMu.Unlock()
				}

				// Run waves in dependency order; sibling looks inside the same wave fan out concurrently
				// while acquiring the shared per-step semaphore (deadlock-free).
				for _, wave := range waves {
					if ctx.Err() != nil {
						return
					}
					if len(wave) == 1 {
						runStep(wave[0])
						continue
					}
					var waveWG sync.WaitGroup
					for _, st := range wave {
						if ctx.Err() != nil {
							break
						}
						waveWG.Add(1)
						go func(sStep assetKitBatchStep) {
							defer waveWG.Done()
							runStep(sStep)
						}(st)
					}
					waveWG.Wait()
				}
			}(u)
		}
		wg.Wait()

		assetKitBatchGenMu.Lock()
		job.run.submissions--
		if job.run.submissions > 0 {
			assetKitBatchGenMu.Unlock()
			return
		}
		defer job.cancel()
		job.PendingKeys = nil
		job.Active = 0
		job.ActiveKeys = nil
		job.ActiveLookKeys = nil
		job.DurationMs = time.Since(job.run.started).Milliseconds()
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

	return map[string]any{"ok": true, "job": initialJob, "kit": kit}, nil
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
	if j, ok := assetKitBatchGenJobs[kitID]; ok && j.Status == "running" && j.cancel != nil {
		j.cancel()
		j.Status = "stopped"
		j.PendingKeys = nil
		j.Active = 0
		j.CurrentLabel = ""
		j.ActiveKeys = nil
		j.ActiveLookKeys = nil
		j.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		return map[string]any{"ok": true}, nil
	}
	return map[string]any{"ok": false}, nil
}
