package server

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"
)

type assetKitBatchDesignItemReq struct {
	Kind   string `json:"kind"` // character | prop | scene
	ItemID string `json:"itemId"`
	LookID string `json:"lookId,omitempty"`
}

type assetKitBatchDesignReq struct {
	Items    []assetKitBatchDesignItemReq `json:"items"`
	ModelRef string                       `json:"modelRef,omitempty"`
}

type assetKitBatchDesignJob struct {
	KitID        string            `json:"kitId"`
	Status       string            `json:"status"` // running | done | stopped | error
	Total        int               `json:"total"`
	Completed    int               `json:"completed"`
	Failed       int               `json:"failed"`
	Concurrency  int               `json:"concurrency"`
	Active       int               `json:"active"`
	ActiveKeys   []string          `json:"activeKeys,omitempty"`
	PendingKeys  map[string]bool   `json:"pendingKeys,omitempty"`
	FailedKeys   map[string]string `json:"failedKeys,omitempty"`
	CurrentLabel string            `json:"currentLabel,omitempty"`
	LastError    string            `json:"lastError,omitempty"`
	StartedAt    string            `json:"startedAt,omitempty"`
	UpdatedAt    string            `json:"updatedAt,omitempty"`
	DurationMs   int64             `json:"durationMs,omitempty"`
	cancel       context.CancelFunc
}

var (
	assetKitBatchDesignMu   sync.Mutex
	assetKitBatchDesignJobs = map[string]*assetKitBatchDesignJob{}
)

func cloneAssetKitBatchDesignJob(j *assetKitBatchDesignJob) *assetKitBatchDesignJob {
	if j == nil {
		return nil
	}
	cp := *j
	cp.cancel = nil
	cp.ActiveKeys = append([]string(nil), j.ActiveKeys...)
	if len(j.PendingKeys) > 0 {
		cp.PendingKeys = make(map[string]bool, len(j.PendingKeys))
		for k, v := range j.PendingKeys {
			cp.PendingKeys[k] = v
		}
	}
	if len(j.FailedKeys) > 0 {
		cp.FailedKeys = make(map[string]string, len(j.FailedKeys))
		for k, v := range j.FailedKeys {
			cp.FailedKeys[k] = v
		}
	}
	return &cp
}

func (s *Server) assetKitBatchDesignStart(_ http.ResponseWriter, r *http.Request) (any, error) {
	s.EnsureAssetKitsMigrated()
	kitID := strings.TrimSpace(r.PathValue("id"))
	var req assetKitBatchDesignReq
	if err := decode(r, &req); err != nil {
		return nil, err
	}

	s.assetKitMu.Lock()
	kit, err := s.loadAssetKitDocUnlocked(kitID)
	if err != nil || kit == nil {
		s.assetKitMu.Unlock()
		return nil, notFound("未找到指定的资产库")
	}

	bookTitle := kit.Name
	eraSpec := kit.EraSpec
	worldSetting := kit.Summary

	charMap := make(map[string]NovelCharacter, len(kit.Characters))
	for _, c := range kit.Characters {
		charMap[c.ID] = c
	}
	propMap := make(map[string]NovelProp, len(kit.Props))
	for _, p := range kit.Props {
		propMap[p.ID] = p
	}
	sceneMap := make(map[string]NovelScene, len(kit.Scenes))
	for _, sc := range kit.Scenes {
		sceneMap[sc.ID] = sc
	}
	s.assetKitMu.Unlock()

	linkedDir := s.voiceNovelDir(kit.ID)
	if linkedDir != "" {
		if projAbs, pErr := s.activeNovelProjectDir(linkedDir); pErr == nil {
			if m, _ := loadNovelStudioManifest(projAbs); m != nil {
				bookTitle = firstStr(m.Title, bookTitle)
				eraSpec = firstStr(m.EraSpec, eraSpec)
				worldSetting = firstStr(m.WorldSetting, worldSetting)
			}
		}
	}

	seen := make(map[string]bool, len(req.Items))
	var charInputs []designCharInput
	var propInputs []designSimpleInput
	var sceneInputs []designSimpleInput
	keyToLabel := make(map[string]string, len(req.Items))
	idToCardKey := make(map[string]string, len(req.Items))
	pendingKeys := make(map[string]bool, len(req.Items))

	for _, it := range req.Items {
		kind := strings.ToLower(strings.TrimSpace(it.Kind))
		itemID := strings.TrimSpace(it.ItemID)
		if itemID == "" {
			continue
		}
		cardKey := kind + ":" + itemID
		if seen[cardKey] {
			continue
		}
		seen[cardKey] = true

		switch kind {
		case "character":
			c, ok := charMap[itemID]
			if !ok {
				continue
			}
			var looks []scanExtractLookClue
			for _, lk := range c.Looks {
				looks = append(looks, scanExtractLookClue{
					Label:       lk.Label,
					PeriodTag:   lk.PeriodTag,
					Identity:    lk.Identity,
					OutfitScene: lk.OutfitScene,
					Clues:       lk.Appearance,
				})
			}
			charInputs = append(charInputs, designCharInput{
				ID:         c.ID,
				Name:       c.Name,
				EntityKind: "character",
				RoleTag:    c.RoleTag,
				Aliases:    c.Aliases,
				Clues:      c.Appearance,
				Looks:      looks,
			})
			keyToLabel[cardKey] = c.Name
			idToCardKey[c.ID] = cardKey
			pendingKeys[cardKey] = true
		case "prop":
			p, ok := propMap[itemID]
			if !ok {
				continue
			}
			propInputs = append(propInputs, designSimpleInput{
				ID:    p.ID,
				Name:  p.Name,
				Clues: p.Description,
			})
			keyToLabel[cardKey] = p.Name
			idToCardKey[p.ID] = cardKey
			pendingKeys[cardKey] = true
		case "scene":
			sc, ok := sceneMap[itemID]
			if !ok {
				continue
			}
			sceneInputs = append(sceneInputs, designSimpleInput{
				ID:    sc.ID,
				Name:  sc.Name,
				Clues: sc.Description,
			})
			keyToLabel[cardKey] = sc.Name
			idToCardKey[sc.ID] = cardKey
			pendingKeys[cardKey] = true
		}
	}

	total := len(charInputs) + len(propInputs) + len(sceneInputs)
	if total == 0 {
		return nil, bad("请先选择需要补全设计的角色、道具或场景")
	}

	assetKitBatchDesignMu.Lock()
	if cur := assetKitBatchDesignJobs[kitID]; cur != nil && cur.Status == "running" {
		assetKitBatchDesignMu.Unlock()
		return nil, bad("当前资产库正在批量补全设计中，请等待完成或先终止")
	}
	ctx, cancel := context.WithCancel(context.Background())
	now := time.Now().UTC().Format(time.RFC3339)
	job := &assetKitBatchDesignJob{
		KitID:       kitID,
		Status:      "running",
		Total:       total,
		Concurrency: scanConcurrency,
		PendingKeys: pendingKeys,
		FailedKeys:  map[string]string{},
		StartedAt:   now,
		UpdatedAt:   now,
		cancel:      cancel,
	}
	assetKitBatchDesignJobs[kitID] = job
	initialJob := cloneAssetKitBatchDesignJob(job)
	assetKitBatchDesignMu.Unlock()

	type batchTask struct {
		chars  []designCharInput
		props  []designSimpleInput
		scenes []designSimpleInput
		keys   []string
	}
	var tasks []batchTask
	for i := 0; i < len(charInputs); i += scanDesignCharBatchSize {
		end := i + scanDesignCharBatchSize
		if end > len(charInputs) {
			end = len(charInputs)
		}
		var ks []string
		for _, c := range charInputs[i:end] {
			ks = append(ks, idToCardKey[c.ID])
		}
		tasks = append(tasks, batchTask{chars: charInputs[i:end], keys: ks})
	}
	for i := 0; i < len(propInputs) || i < len(sceneInputs); i += scanDesignSimpleBatchSz {
		var pb, sb []designSimpleInput
		var ks []string
		if i < len(propInputs) {
			end := i + scanDesignSimpleBatchSz
			if end > len(propInputs) {
				end = len(propInputs)
			}
			pb = propInputs[i:end]
			for _, p := range pb {
				ks = append(ks, idToCardKey[p.ID])
			}
		}
		if i < len(sceneInputs) {
			end := i + scanDesignSimpleBatchSz
			if end > len(sceneInputs) {
				end = len(sceneInputs)
			}
			sb = sceneInputs[i:end]
			for _, sc := range sb {
				ks = append(ks, idToCardKey[sc.ID])
			}
		}
		tasks = append(tasks, batchTask{props: pb, scenes: sb, keys: ks})
	}

	modelRef := strings.TrimSpace(req.ModelRef)
	startedAt := time.Now()

	go func() {
		defer cancel()
		if linkedDir != "" && len(charInputs) > 0 {
			v := newVoiceEvidence(kit.Characters)
			var missing []NovelCharacter
			for _, in := range charInputs {
				if c := charMap[in.ID]; needsCharacterVoice(c) && !isCreatureRoleTag(c.RoleTag) {
					missing = append(missing, c)
				}
			}
			v.readProject(linkedDir, missing, false)
			for i, in := range charInputs {
				if c := charMap[in.ID]; needsCharacterVoice(c) && !isCreatureRoleTag(c.RoleTag) {
					charInputs[i].DialogueSamples = v.samples[in.ID]
				}
			}
		}
		activeSet := make(map[string]bool)
		var wg sync.WaitGroup
		sem := make(chan struct{}, scanConcurrency)

		setBatchActive := func(keys []string, on bool) {
			assetKitBatchDesignMu.Lock()
			for _, k := range keys {
				if on {
					activeSet[k] = true
				} else {
					delete(activeSet, k)
					delete(job.PendingKeys, k)
				}
			}
			job.Active = len(activeSet)
			job.ActiveKeys = job.ActiveKeys[:0]
			for k := range activeSet {
				job.ActiveKeys = append(job.ActiveKeys, k)
			}
			if len(job.ActiveKeys) > 0 {
				job.CurrentLabel = keyToLabel[job.ActiveKeys[0]]
			} else {
				job.CurrentLabel = ""
			}
			job.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
			assetKitBatchDesignMu.Unlock()
		}

		var designChars func(cs []designCharInput, depth int) ([]*designBatchOutput, error)
		designChars = func(cs []designCharInput, depth int) ([]*designBatchOutput, error) {
			if len(cs) == 0 || ctx.Err() != nil {
				return nil, ctx.Err()
			}
			out, err := s.synthesizeAssetCharBatch(ctx, modelRef, bookTitle, eraSpec, worldSetting, "", cs)
			if err == nil && out != nil && len(out.allCharacters()) >= len(cs) {
				return []*designBatchOutput{out}, nil
			}
			if len(cs) == 1 || depth >= 3 {
				if out != nil {
					return []*designBatchOutput{out}, err
				}
				return nil, err
			}
			mid := len(cs) / 2
			r1, e1 := designChars(cs[:mid], depth+1)
			r2, e2 := designChars(cs[mid:], depth+1)
			merged := append(r1, r2...)
			if e1 != nil && len(merged) == 0 {
				return merged, e1
			}
			return merged, e2
		}

		var designSimple func(ps, ss []designSimpleInput, depth int) ([]*designBatchOutput, error)
		designSimple = func(ps, ss []designSimpleInput, depth int) ([]*designBatchOutput, error) {
			if len(ps)+len(ss) == 0 || ctx.Err() != nil {
				return nil, ctx.Err()
			}
			out, err := s.synthesizeAssetSimpleBatch(ctx, modelRef, bookTitle, eraSpec, worldSetting, "", ps, ss)
			if err == nil && out != nil && len(out.Props) >= len(ps) && len(out.Scenes) >= len(ss) {
				return []*designBatchOutput{out}, nil
			}
			if len(ps)+len(ss) == 1 || depth >= 3 {
				if out != nil {
					return []*designBatchOutput{out}, err
				}
				return nil, err
			}
			var all []*designBatchOutput
			var lastErr error
			if len(ps) > 1 {
				mid := len(ps) / 2
				r1, e1 := designSimple(ps[:mid], nil, depth+1)
				r2, e2 := designSimple(ps[mid:], nil, depth+1)
				all = append(append(all, r1...), r2...)
				if e1 != nil {
					lastErr = e1
				} else if e2 != nil {
					lastErr = e2
				}
			} else if len(ps) == 1 {
				r, e := designSimple(ps, nil, depth+1)
				all = append(all, r...)
				if e != nil {
					lastErr = e
				}
			}
			if len(ss) > 1 {
				mid := len(ss) / 2
				r1, e1 := designSimple(nil, ss[:mid], depth+1)
				r2, e2 := designSimple(nil, ss[mid:], depth+1)
				all = append(append(all, r1...), r2...)
				if e1 != nil {
					lastErr = e1
				} else if e2 != nil {
					lastErr = e2
				}
			} else if len(ss) == 1 {
				r, e := designSimple(nil, ss, depth+1)
				all = append(all, r...)
				if e != nil {
					lastErr = e
				}
			}
			return all, lastErr
		}

		for _, tk := range tasks {
			if ctx.Err() != nil {
				break
			}
			wg.Add(1)
			go func(t batchTask) {
				defer wg.Done()
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-ctx.Done():
					return
				}
				setBatchActive(t.keys, true)
				var outs []*designBatchOutput
				var dErr error
				if len(t.chars) > 0 {
					outs, dErr = designChars(t.chars, 0)
				} else {
					outs, dErr = designSimple(t.props, t.scenes, 0)
				}

				charOutByID := make(map[string]designCharOut)
				propOutByID := make(map[string]designSimpleOut)
				sceneOutByID := make(map[string]designSimpleOut)
				for _, out := range outs {
					if out == nil {
						continue
					}
					for _, c := range out.allCharacters() {
						if strings.TrimSpace(c.ID) != "" {
							charOutByID[strings.TrimSpace(c.ID)] = c
						}
					}
					for _, p := range out.Props {
						if strings.TrimSpace(p.ID) != "" {
							propOutByID[strings.TrimSpace(p.ID)] = p
						}
					}
					for _, sc := range out.Scenes {
						if strings.TrimSpace(sc.ID) != "" {
							sceneOutByID[strings.TrimSpace(sc.ID)] = sc
						}
					}
				}

				updatedCount := 0
				batchFailed := make(map[string]string)
				if ctx.Err() == nil && (len(charOutByID)+len(propOutByID)+len(sceneOutByID)) > 0 {
					nowTS := time.Now().UTC().Format(time.RFC3339)
					s.assetKitMu.Lock()
					fresh, lErr := s.loadAssetKitDocUnlocked(kitID)
					if lErr == nil && fresh != nil {
						for ci := range fresh.Characters {
							c := &fresh.Characters[ci]
							outC, ok := charOutByID[c.ID]
							if !ok {
								continue
							}
							changed := fillCharacterVoice(c, outC.VoicePrompt)
							if bf := strings.TrimSpace(outC.BaseFeatures); bf != "" {
								c.BaseFeatures = bf
								changed = true
							}
							if ap := strings.TrimSpace(outC.Appearance); ap != "" {
								c.Appearance = ap
								changed = true
							}
							if len(outC.Looks) > 0 && len(c.Looks) > 0 {
								lookOut := make(map[string]string, len(outC.Looks))
								for _, ol := range outC.Looks {
									if strings.TrimSpace(ol.Appearance) != "" {
										lookOut[strings.TrimSpace(ol.Label)] = strings.TrimSpace(ol.Appearance)
									}
								}
								for li := range c.Looks {
									if ap := lookOut[strings.TrimSpace(c.Looks[li].Label)]; ap != "" {
										c.Looks[li].Appearance = ap
										changed = true
									}
								}
								if strings.TrimSpace(outC.Appearance) == "" && strings.TrimSpace(c.Looks[0].Appearance) != "" {
									c.Appearance = c.Looks[0].Appearance
								}
							}
							if changed {
								updatedCount++
							}
						}
						for pi := range fresh.Props {
							p := &fresh.Props[pi]
							outP, ok := propOutByID[p.ID]
							if !ok {
								continue
							}
							if d := strings.TrimSpace(outP.Description); d != "" {
								p.Description = d
								updatedCount++
							}
						}
						for si := range fresh.Scenes {
							sc := &fresh.Scenes[si]
							outS, ok := sceneOutByID[sc.ID]
							if !ok {
								continue
							}
							if d := strings.TrimSpace(outS.Description); d != "" {
								sc.Description = d
								updatedCount++
							}
						}
						if updatedCount > 0 {
							fresh.UpdatedAt = nowTS
							_, _ = s.saveAssetKitDocUnlocked(fresh)
						}
					}
					s.assetKitMu.Unlock()
				}

				for _, c := range t.chars {
					outC, ok := charOutByID[c.ID]
					if !ok || strings.TrimSpace(outC.Appearance) == "" {
						batchFailed[idToCardKey[c.ID]] = errMsgOrDefault(dErr, "模型未返回有效角色设计")
					}
				}
				for _, p := range t.props {
					outP, ok := propOutByID[p.ID]
					if !ok || strings.TrimSpace(outP.Description) == "" {
						batchFailed[idToCardKey[p.ID]] = errMsgOrDefault(dErr, "模型未返回有效道具设计")
					}
				}
				for _, sc := range t.scenes {
					outS, ok := sceneOutByID[sc.ID]
					if !ok || strings.TrimSpace(outS.Description) == "" {
						batchFailed[idToCardKey[sc.ID]] = errMsgOrDefault(dErr, "模型未返回有效场景设计")
					}
				}

				setBatchActive(t.keys, false)
				assetKitBatchDesignMu.Lock()
				for _, k := range t.keys {
					if msg, badItem := batchFailed[k]; badItem {
						job.Failed++
						job.FailedKeys[k] = msg
						job.LastError = msg
					} else {
						job.Completed++
					}
				}
				job.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
				assetKitBatchDesignMu.Unlock()
			}(tk)
		}

		wg.Wait()
		assetKitBatchDesignMu.Lock()
		job.DurationMs = time.Since(startedAt).Milliseconds()
		job.Active = 0
		job.ActiveKeys = nil
		job.PendingKeys = nil
		job.CurrentLabel = ""
		if ctx.Err() != nil {
			job.Status = "stopped"
		} else if job.Completed == 0 && job.Failed > 0 {
			job.Status = "error"
		} else {
			job.Status = "done"
		}
		job.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		assetKitBatchDesignMu.Unlock()
	}()

	return map[string]any{"ok": true, "job": initialJob}, nil
}

func errMsgOrDefault(err error, fallback string) string {
	if err != nil && strings.TrimSpace(err.Error()) != "" {
		return strings.TrimSpace(err.Error())
	}
	return fallback
}

func (s *Server) assetKitBatchDesignStatus(_ http.ResponseWriter, r *http.Request) (any, error) {
	kitID := strings.TrimSpace(r.PathValue("id"))
	assetKitBatchDesignMu.Lock()
	defer assetKitBatchDesignMu.Unlock()
	if j, ok := assetKitBatchDesignJobs[kitID]; ok {
		return map[string]any{"job": cloneAssetKitBatchDesignJob(j)}, nil
	}
	return map[string]any{"job": nil}, nil
}

func (s *Server) assetKitBatchDesignStop(_ http.ResponseWriter, r *http.Request) (any, error) {
	kitID := strings.TrimSpace(r.PathValue("id"))
	assetKitBatchDesignMu.Lock()
	defer assetKitBatchDesignMu.Unlock()
	if j, ok := assetKitBatchDesignJobs[kitID]; ok && j.Status == "running" && j.cancel != nil {
		j.cancel()
		j.Status = "stopped"
		j.PendingKeys = nil
		j.Active = 0
		j.CurrentLabel = ""
		j.ActiveKeys = nil
		j.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		return map[string]any{"ok": true}, nil
	}
	return map[string]any{"ok": false}, nil
}
