package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/yang0/handraw-client/internal/appdir"
	"github.com/yang0/handraw-client/internal/settings"
)

type novelAutopilotSession struct {
	ID                string    `json:"id"`
	BookID            string    `json:"bookId"`
	ProjectID         string    `json:"projectId"`
	CanvasID          string    `json:"canvasId,omitempty"`
	BookTitle         string    `json:"bookTitle"`
	Status            string    `json:"status"` // running | stopping_after_current | paused | completed | failed
	Phase             string    `json:"phase"`  // analyzing | casting | generating | completed | paused | failed
	Stage             string         `json:"stage"`
	Error             string         `json:"error,omitempty"`
	ErrorCode         string         `json:"errorCode,omitempty"`
	ErrorExtra        map[string]any `json:"errorExtra,omitempty"`
	Queue             []int          `json:"queue"`
	CurrentSegment    int       `json:"currentSegment"`
	CurrentChapterLbl string    `json:"currentChapterLabel,omitempty"`
	CurrentBatchID    string    `json:"currentBatchId,omitempty"`
	CastingDone       int       `json:"castingDone,omitempty"`
	CastingTotal      int       `json:"castingTotal,omitempty"`
	CompletedSegments []int     `json:"completedSegments"`
	StopAfterCurrent  bool      `json:"stopAfterCurrent,omitempty"`
	UpdatedAt         string    `json:"updatedAt"`
	cancel            context.CancelFunc
}

var (
	novelAutopilotMu       sync.Mutex
	novelAutopilotSessions = map[string]*novelAutopilotSession{} // keyed by projectId
)

func snapshotAutopilotSessionLocked(sess *novelAutopilotSession) map[string]any {
	if sess == nil {
		return nil
	}
	qCopy := append([]int(nil), sess.Queue...)
	cCopy := append([]int(nil), sess.CompletedSegments...)
	return map[string]any{
		"id":                  sess.ID,
		"bookId":              sess.BookID,
		"projectId":           sess.ProjectID,
		"canvasId":            sess.CanvasID,
		"bookTitle":           sess.BookTitle,
		"status":              sess.Status,
		"running":             sess.Status == "running" || sess.Status == "stopping_after_current",
		"phase":               sess.Phase,
		"autopilotStage":      sess.Stage,
		"stage":               sess.Stage,
		"pauseReason":         sess.Error,
		"lastError":           sess.Error,
		"pauseErrorCode":      sess.ErrorCode,
		"pauseErrorExtra":     cloneExtraMap(sess.ErrorExtra),
		"lastErrorCode":       sess.ErrorCode,
		"lastErrorExtra":      cloneExtraMap(sess.ErrorExtra),
		"queue":               qCopy,
		"currentSegment":      sess.CurrentSegment,
		"currentChapterLabel": sess.CurrentChapterLbl,
		"batchId":             sess.CurrentBatchID,
		"castingDone":         sess.CastingDone,
		"castingTotal":        sess.CastingTotal,
		"completedSegments":   cCopy,
		"completedChapters":   len(cCopy),
		"remainingChapters":   maxInt(0, len(qCopy)-len(cCopy)),
		"stopAfterCurrent":    sess.StopAfterCurrent,
		"updatedAt":           sess.UpdatedAt,
	}
}

func getActiveAutopilotSnapshot(projectID, bookID string) map[string]any {
	novelAutopilotMu.Lock()
	defer novelAutopilotMu.Unlock()
	if pid := strings.TrimSpace(projectID); pid != "" {
		if s := novelAutopilotSessions[pid]; s != nil {
			return snapshotAutopilotSessionLocked(s)
		}
	}
	if bid := strings.TrimSpace(bookID); bid != "" {
		for _, s := range novelAutopilotSessions {
			if s != nil && s.BookID == bid {
				return snapshotAutopilotSessionLocked(s)
			}
		}
	}
	return nil
}

func hasValidAssetRef(specs []generateItemRef) bool {
	for _, sp := range specs {
		if strings.TrimSpace(firstStr(sp.Path, sp.LocalPath)) != "" {
			return true
		}
	}
	return false
}

// ensureBibleMissingAssetsLockedParallel generates casting reference sheets in parallel
// (up to maxConcurrency workers) for EVERY unlocked on-stage character (including core,
// arc, and chapter-listed characters + active period looks), key prop, and scene in chapterBible (#368).
// Already-locked assets (from prior chapters or Vault) are skipped automatically.
// When skipEphemeral is false (default for per-chapter canvas autopilot), every asset listed
// in the chapter Bible is locked so no visible character in Node 3 is ever left ungenerated.
func (s *Server) ensureBibleMissingAssetsLockedParallel(
	ctx context.Context,
	bible *NovelBible,
	modelRef, resolution string,
	maxConcurrency int,
	skipEphemeral bool,
	onProgress func(done, total int, label string, snap *NovelBible),
) (int, error) {
	if bible == nil {
		return 0, nil
	}
	type assetTask struct {
		kind         string // character | prop | scene
		idx          int
		priority     int
		id           string
		name         string
		roleTag      string
		baseFeatures string
		lookID       string
		lookLabel    string
		baseRefPath  string
		lockBaseRef  bool
		inscription  string
		desc         string
	}

	var tasks []assetTask
	for idx := range bible.Characters {
		ch := &bible.Characters[idx]
		if skipEphemeral && strings.EqualFold(strings.TrimSpace(ch.Scope), "ephemeral") {
			continue
		}
		name := strings.TrimSpace(ch.Name)
		activeLk := resolveCharacterLookForSlide(*ch, BatchSlidePlan{}, nil)
		neededLooks := []NovelCharacterLook{}
		seenLook := map[string]bool{}
		hasActiveRef := hasValidAssetRef(activeLk.RefSpecs) || (len(ch.Looks) <= 1 && hasValidAssetRef(ch.RefSpecs))
		if !hasActiveRef {
			neededLooks = append(neededLooks, activeLk)
			seenLook[strings.ToLower(activeLk.ID)] = true
		}
		// Also lock any mid-chapter switch-target Look scheduled in LookDirectives (#373)!
		for _, dir := range bible.LookDirectives {
			if strings.TrimSpace(dir.SwitchToLookID) == "" {
				continue
			}
			if !strings.EqualFold(strings.TrimSpace(dir.CharacterID), ch.ID) && !strings.EqualFold(strings.TrimSpace(dir.CharacterName), name) {
				continue
			}
			if swLk := resolveLookInCharacter(ch, dir.SwitchToLookID); swLk != nil && !seenLook[strings.ToLower(swLk.ID)] && !hasValidAssetRef(swLk.RefSpecs) {
				neededLooks = append(neededLooks, *swLk)
				seenLook[strings.ToLower(swLk.ID)] = true
			}
		}
		if len(neededLooks) == 0 {
			continue
		}
		baseRefPath := ""
		for _, lk := range ch.Looks {
			if len(lk.RefSpecs) > 0 && strings.TrimSpace(lk.RefSpecs[0].Path) != "" {
				baseRefPath = strings.TrimSpace(lk.RefSpecs[0].Path)
				break
			}
		}
		if baseRefPath == "" && len(ch.RefSpecs) > 0 && strings.TrimSpace(ch.RefSpecs[0].Path) != "" {
			baseRefPath = strings.TrimSpace(ch.RefSpecs[0].Path)
		}
		prio := 2
		if strings.EqualFold(strings.TrimSpace(ch.Scope), "core") {
			prio = 1
		}
		for _, targetLk := range neededLooks {
			desc := strings.TrimSpace(firstStr(targetLk.Appearance, ch.Appearance, ch.BaseFeatures))
			if name == "" && desc == "" {
				continue
			}
			tasks = append(tasks, assetTask{
				kind:         "character",
				idx:          idx,
				priority:     prio,
				id:           ch.ID,
				name:         firstStr(name, "角色"),
				roleTag:      ch.RoleTag,
				baseFeatures: ch.BaseFeatures,
				lookID:       targetLk.ID,
				lookLabel:    targetLk.Label,
				baseRefPath:  baseRefPath,
				lockBaseRef:  baseRefPath != "",
				desc:         desc,
			})
		}
	}
	for idx := range bible.Props {
		pr := &bible.Props[idx]
		if hasValidAssetRef(pr.RefSpecs) || (skipEphemeral && strings.EqualFold(strings.TrimSpace(pr.Scope), "ephemeral")) {
			continue
		}
		name := strings.TrimSpace(pr.Name)
		desc := strings.TrimSpace(pr.Description)
		if name == "" && desc == "" {
			continue
		}
		tasks = append(tasks, assetTask{
			kind:        "prop",
			idx:         idx,
			priority:    3,
			id:          pr.ID,
			name:        firstStr(name, "道具"),
			inscription: strings.TrimSpace(pr.Inscription),
			desc:        desc,
		})
	}
	for idx := range bible.Scenes {
		sc := &bible.Scenes[idx]
		if hasValidAssetRef(sc.RefSpecs) || (skipEphemeral && strings.EqualFold(strings.TrimSpace(sc.Scope), "ephemeral")) {
			continue
		}
		name := strings.TrimSpace(sc.Name)
		desc := strings.TrimSpace(sc.Description)
		if name == "" && desc == "" {
			continue
		}
		tasks = append(tasks, assetTask{
			kind:     "scene",
			idx:      idx,
			priority: 4,
			id:       sc.ID,
			name:     firstStr(name, "场景"),
			desc:     desc,
		})
	}

	total := len(tasks)
	if total == 0 {
		return 0, nil
	}
	sort.SliceStable(tasks, func(i, j int) bool {
		return tasks[i].priority < tasks[j].priority
	})

	if maxConcurrency <= 0 {
		maxConcurrency = 3
	}
	if maxConcurrency > total {
		maxConcurrency = total
	}

	cloneBible := func() *NovelBible {
		raw, err := json.Marshal(bible)
		if err != nil {
			return bible
		}
		var cp NovelBible
		if json.Unmarshal(raw, &cp) != nil {
			return bible
		}
		return &cp
	}

	var mu sync.Mutex
	if onProgress != nil {
		var sampleNames []string
		for i := 0; i < min(3, len(tasks)); i++ {
			sampleNames = append(sampleNames, tasks[i].name)
		}
		onProgress(0, total, fmt.Sprintf("正在并行补齐 %d 项缺失定妆（%s 等）…", total, strings.Join(sampleNames, "、")), cloneBible())
	}

	taskCh := make(chan assetTask, total)
	for _, tk := range tasks {
		taskCh <- tk
	}
	close(taskCh)

	var (
		doneCnt   int
		genCnt    int
		firstErr  error
		wg        sync.WaitGroup
	)
	castCtx, castCancel := context.WithCancel(ctx)
	defer castCancel()
	waitTrue := true
	styleVal := strings.TrimSpace(bible.Style)
	eraVal := strings.TrimSpace(bible.EraSpec)
	worldVal := strings.TrimSpace(bible.WorldSummary)

	for w := 0; w < maxConcurrency; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for tk := range taskCh {
				if castCtx.Err() != nil {
					return
				}
				assetReq := novelAssetImageReq{
					Kind:         tk.kind,
					ID:           tk.id,
					Name:         tk.name,
					RoleTag:      tk.roleTag,
					BaseFeatures: tk.baseFeatures,
					LookID:       tk.lookID,
					LookLabel:    tk.lookLabel,
					BaseRefPath:  tk.baseRefPath,
					LockBaseRef:  tk.lockBaseRef,
					EraSpec:      eraVal,
					Inscription:  tk.inscription,
					Description:  tk.desc,
					WorldSummary: worldVal,
					Style:        styleVal,
					ModelRef:     modelRef,
					Resolution:   resolution,
					Wait:         &waitTrue,
				}
				sheetRes, sErr := s.executeNovelAssetImage(castCtx, assetReq)
				// Automatic single retry on transient provider failure / rate-limit so a chapter asset is never silently skipped (#368).
				if sErr != nil && castCtx.Err() == nil && !isCircuitBreakerError(sErr) {
					select {
					case <-castCtx.Done():
					case <-time.After(1500 * time.Millisecond):
						sheetRes, sErr = s.executeNovelAssetImage(castCtx, assetReq)
					}
				}
				mu.Lock()
				doneCnt++
				lbl := ""
				if sErr != nil {
					if firstErr == nil {
						firstErr = sErr
					}
					if isCircuitBreakerError(sErr) {
						castCancel()
						lbl = fmt.Sprintf("「%s」定妆触发中断：%s", tk.name, sErr.Error())
					} else {
						lbl = fmt.Sprintf("「%s」定妆未成功，继续其余项 (%d/%d)", tk.name, doneCnt, total)
					}
				} else if refSpec, ok := sheetRes["refSpec"].(generateItemRef); ok && strings.TrimSpace(refSpec.Path) != "" {
					switch tk.kind {
					case "character":
						ch := &bible.Characters[tk.idx]
						if len(ch.Looks) > 0 {
							matchedLk := false
							for li := range ch.Looks {
								if tk.lookID != "" && ch.Looks[li].ID == tk.lookID {
									ch.Looks[li].RefSpecs = []generateItemRef{refSpec}
									matchedLk = true
									break
								}
							}
							if !matchedLk {
								ch.Looks[0].RefSpecs = []generateItemRef{refSpec}
							}
							if ch.ActiveLookID == "" || ch.ActiveLookID == tk.lookID || !matchedLk {
								ch.RefSpecs = []generateItemRef{refSpec}
							}
						} else {
							ch.RefSpecs = []generateItemRef{refSpec}
						}
					case "prop":
						bible.Props[tk.idx].RefSpecs = []generateItemRef{refSpec}
					case "scene":
						bible.Scenes[tk.idx].RefSpecs = []generateItemRef{refSpec}
					}
					genCnt++
					lbl = fmt.Sprintf("已锁定「%s」定妆 (%d/%d)", tk.name, doneCnt, total)
				} else {
					lbl = fmt.Sprintf("完成「%s」处理 (%d/%d)", tk.name, doneCnt, total)
				}
				var snap *NovelBible
				if onProgress != nil {
					snap = cloneBible()
				}
				curDone := doneCnt
				mu.Unlock()
				if onProgress != nil {
					onProgress(curDone, total, lbl, snap)
				}
			}
		}()
	}
	wg.Wait()
	return genCnt, firstErr
}

// ensureNovelBibleVoicesConfigured guarantees that every character in bible has a distinct,
// age/gender-accurate voiceId & voicePrompt without overwriting any voice already set by the user (#362).
func ensureNovelBibleVoicesConfigured(bible *NovelBible) bool {
	if bible == nil {
		return false
	}
	changed := false

	// 1. Ensure narrator mode/voice is configured
	if NormalizeNovelPOV(bible.NarrativePOV) == "first_person" &&
		bible.NarratorMode != "character" &&
		strings.TrimSpace(bible.NarratorVoicePrompt) == "" &&
		strings.TrimSpace(bible.NarratorVoiceID) == "" {
		for _, ch := range bible.Characters {
			if isProtagonistRoleTag(ch.RoleTag) {
				bible.NarratorMode = "character"
				bible.NarratorCharacterID = ch.ID
				changed = true
				break
			}
		}
	}
	if bible.NarratorMode != "character" {
		if strings.TrimSpace(bible.NarratorVoiceID) == "" {
			wantFemale := strings.Contains(bible.Genre, "言情") || strings.Contains(bible.Genre, "宫斗") || strings.Contains(bible.Genre, "大女主")
			if wantFemale {
				bible.NarratorVoiceID = "zh_female_vv_uranus_bigtts"
				if strings.TrimSpace(bible.NarratorVoicePrompt) == "" {
					bible.NarratorVoicePrompt = fmt.Sprintf("二十五岁青年女性讲述者，清冷细腻女声，富有%s叙事张力", firstStr(bible.Genre, "古风"))
				}
			} else {
				bible.NarratorVoiceID = DefaultVolcNarratorVoice
				if strings.TrimSpace(bible.NarratorVoicePrompt) == "" {
					bible.NarratorVoicePrompt = fmt.Sprintf("二十八岁沉稳男性讲述者，吐字干净克制，带%s故事氛围感", firstStr(bible.Genre, "叙事"))
				}
			}
			changed = true
		}
	}

	// 2. Seed assigned map with voices already chosen so new characters avoid speaker collisions
	baseNarrVoice := firstStr(strings.TrimSpace(bible.NarratorVoiceID), DefaultVolcNarratorVoice)
	assigned := map[string]string{}
	for _, ch := range bible.Characters {
		if vid := ch.EffectiveVoiceID(); vid != "" {
			key := firstStr(ch.ID, ch.Name)
			assigned[key] = vid
		}
	}

	// 3. Fill only unconfigured characters
	for i := range bible.Characters {
		ch := &bible.Characters[i]
		if strings.TrimSpace(ch.Name) == "" {
			continue
		}
		if ch.EffectiveVoicePrompt() != "" || ch.EffectiveVoiceID() != "" {
			continue
		}
		ch.VoiceID = resolveCharacterVoice(*ch, baseNarrVoice, assigned)
		ch.VoicePrompt = describeCharacterVocalProfile(*ch)
		if strings.TrimSpace(ch.AuditionLine) == "" {
			ch.AuditionLine = fmt.Sprintf("我是%s，这件事既然到了我手里，就不会半途而废。", ch.Name)
		}
		changed = true
	}
	return changed
}

func (s *Server) recordAutopilotChapterInProject(projectID, canvasID, batchID string, segIdx int, shortTitle, sliceLabel string, startRune, endRune, epCount int, status string) {
	s.upsertProjectChapterSnapshot(projectID, NovelProjectChapter{
		Seq:          maxInt(1, segIdx+1),
		SegmentIndex: func() *int {
			if segIdx >= 0 {
				v := segIdx
				return &v
			}
			return nil
		}(),
		Title:        shortTitle,
		SliceLabel:   sliceLabel,
		StartRune:    startRune,
		EndRune:      endRune,
		CanvasID:     canvasID,
		BatchID:      batchID,
		EpisodeCount: epCount,
		Status:       status,
	})
}

func (s *Server) upsertProjectChapterSnapshot(projectID string, ch NovelProjectChapter) {
	proj, err := s.loadNovelProject(projectID)
	if err != nil || proj == nil {
		return
	}
	if ch.SegmentIndex != nil && *ch.SegmentIndex >= 0 && ch.Seq <= 0 {
		ch.Seq = *ch.SegmentIndex + 1
	}
	if ch.Seq <= 0 {
		ch.Seq = len(proj.Chapters) + 1
	}
	if strings.TrimSpace(ch.ID) == "" {
		if ch.SegmentIndex != nil && *ch.SegmentIndex >= 0 {
			ch.ID = fmt.Sprintf("seg_%d", *ch.SegmentIndex)
		} else {
			ch.ID = fmt.Sprintf("ch_%d", ch.Seq)
		}
	}
	now := time.Now().UTC().Format(time.RFC3339)
	ch.UpdatedAt = now
	if ch.ChapterBible != nil {
		if mv := mergeBibleIntoNovelVault(&proj.Vault, ch.ChapterBible); mv != nil {
			proj.Vault = *mv
		}
		ch.ChapterBible = buildScopedActiveChapterBible(&proj.Vault, ch.ChapterBible)
	}

	found := -1
	for i, ex := range proj.Chapters {
		sameSeg := ch.SegmentIndex != nil && ex.SegmentIndex != nil && *ch.SegmentIndex == *ex.SegmentIndex
		sameSeq := ch.SegmentIndex == nil && ex.SegmentIndex == nil && ex.Seq == ch.Seq
		compatSegSeq := (ch.SegmentIndex != nil && ex.SegmentIndex == nil && ex.Seq == *ch.SegmentIndex+1)
		if sameSeg || sameSeq || compatSegSeq {
			found = i
			break
		}
	}
	if found >= 0 {
		dst := &proj.Chapters[found]
		if ch.SegmentIndex != nil {
			dst.SegmentIndex = ch.SegmentIndex
		}
		if strings.TrimSpace(ch.Title) != "" {
			dst.Title = strings.TrimSpace(ch.Title)
		}
		if ch.SliceLabel != "" {
			dst.SliceLabel = ch.SliceLabel
		}
		if ch.CanvasID != "" && dst.CanvasID == "" {
			dst.CanvasID = ch.CanvasID
		}
		if ch.BatchID != "" {
			dst.BatchID = ch.BatchID
		}
		if ch.EpisodeCount > 0 {
			dst.EpisodeCount = ch.EpisodeCount
		}
		if ch.StartRune > 0 {
			dst.StartRune = ch.StartRune
		}
		if ch.EndRune > 0 {
			dst.EndRune = ch.EndRune
		}
		if ch.StoryCore != "" {
			dst.StoryCore = ch.StoryCore
		}
		if ch.PacingReason != "" {
			dst.PacingReason = ch.PacingReason
		}
		if ch.HandoffSummary != "" {
			dst.HandoffSummary = ch.HandoffSummary
		}
		if len(ch.Episodes) > 0 {
			dst.Episodes = ch.Episodes
		}
		if ch.DecomposedAt != "" {
			dst.DecomposedAt = ch.DecomposedAt
		}
		if ch.DecomposedTextSig != "" {
			dst.DecomposedTextSig = ch.DecomposedTextSig
		}
		if len(ch.DecomposedCharacters) > 0 {
			dst.DecomposedCharacters = cleanStringList(ch.DecomposedCharacters, 36)
		}
		if len(ch.DecomposedProps) > 0 {
			dst.DecomposedProps = cleanStringList(ch.DecomposedProps, 24)
		}
		if len(ch.DecomposedScenes) > 0 {
			dst.DecomposedScenes = cleanStringList(ch.DecomposedScenes, 24)
		}
		if ch.ChapterBible != nil {
			dst.ChapterBible = ch.ChapterBible
		}
		if ch.Status != "" && (dst.Status != "done" || ch.Status == "done" || ch.Status == "running") {
			dst.Status = ch.Status
		}
		dst.UpdatedAt = now
	} else {
		if strings.TrimSpace(ch.Title) == "" {
			ch.Title = fmt.Sprintf("第 %d 章", ch.Seq)
		}
		proj.Chapters = append(proj.Chapters, ch)
	}
	sort.SliceStable(proj.Chapters, func(i, j int) bool {
		return proj.Chapters[i].Seq < proj.Chapters[j].Seq
	})
	_, _ = s.saveNovelProjectDoc(proj)
}

func (s *Server) markProjectChapterStatusByLabel(projectID, chapterLabel, status string) {
	proj, err := s.loadNovelProject(projectID)
	if err != nil || proj == nil {
		return
	}
	cleanLbl := strings.TrimSpace(strings.Split(chapterLabel, "（")[0])
	if cleanLbl == "" {
		return
	}
	modified := false
	for i := range proj.Chapters {
		chTitle := strings.TrimSpace(strings.Split(proj.Chapters[i].Title, "（")[0])
		slTitle := strings.TrimSpace(strings.Split(proj.Chapters[i].SliceLabel, "（")[0])
		if strings.EqualFold(chTitle, cleanLbl) || strings.EqualFold(slTitle, cleanLbl) ||
			(chTitle != "" && strings.Contains(cleanLbl, chTitle)) ||
			(cleanLbl != "" && strings.Contains(chTitle, cleanLbl)) {
			proj.Chapters[i].Status = status
			proj.Chapters[i].UpdatedAt = time.Now().UTC().Format(time.RFC3339)
			modified = true
		}
	}
	if modified {
		_, _ = s.saveNovelProjectDoc(proj)
	}
}

type seriesOverviewEpisode struct {
	BatchID          string  `json:"batchId"`
	TopicID          string  `json:"topicId"`
	BatchStatus      string  `json:"batchStatus"`
	CanvasID         string  `json:"canvasId,omitempty"`
	CanvasName       string  `json:"canvasName,omitempty"`
	ChapterLabel     string  `json:"chapterLabel,omitempty"`
	SegmentIndex     int     `json:"segmentIndex"`
	EpisodeIndex     int     `json:"episodeIndex"`
	Topic            string  `json:"topic"`
	OpeningHook      string  `json:"openingHook,omitempty"`
	Status           string  `json:"status"`
	SlideCount       int     `json:"slideCount"`
	DoneSlideCount   int     `json:"doneSlideCount"`
	CoverPath        string  `json:"coverPath,omitempty"`
	VideoStatus      string  `json:"videoStatus,omitempty"`
	VideoPath        string  `json:"videoPath,omitempty"`
	SubtitlePath     string  `json:"subtitlePath,omitempty"`
	VideoDurationSec float64 `json:"videoDurationSec,omitempty"`
	VideoError       string  `json:"videoError,omitempty"`
	UpdatedAt        string  `json:"updatedAt,omitempty"`
}

// canvasNovelSeriesOverview aggregates adaptation progress, chapters, episodes, and rendered MP4s
// for a serialized novel into a single Theater / Series Hub response (#361, #363, #364).
func (s *Server) canvasNovelSeriesOverview(w http.ResponseWriter, r *http.Request) (any, error) {
	q := r.URL.Query()
	bookID := strings.TrimSpace(q.Get("bookId"))
	projectID := strings.TrimSpace(q.Get("projectId"))
	title := strings.TrimSpace(q.Get("title"))

	var proj *NovelProject
	if projectID != "" {
		proj, _ = s.loadNovelProject(projectID)
	}
	if proj == nil && (bookID != "" || title != "") {
		proj = s.findNovelProjectByBookOrTitle(bookID, title)
	}
	if proj != nil {
		if bookID == "" && proj.BookID != "" {
			bookID = proj.BookID
		}
		if title == "" && proj.Title != "" {
			title = proj.Title
		}
	}

	var bookMeta *NovelBookMeta
	if bookID != "" {
		if m, err := loadNovelBookMeta(bookID); err == nil {
			bookMeta = &m
			if title == "" {
				title = m.Title
			}
		}
	} else if title != "" {
		cleanWant := strings.Trim(strings.TrimSpace(title), "《》 ")
		if entries, err := os.ReadDir(novelBooksRootDir()); err == nil {
			for _, e := range entries {
				if !e.IsDir() {
					continue
				}
				if m, mErr := loadNovelBookMeta(e.Name()); mErr == nil {
					bt := strings.Trim(strings.TrimSpace(m.Title), "《》 ")
					if bt != "" && strings.EqualFold(bt, cleanWant) {
						bookMeta = &m
						bookID = m.ID
						break
					}
				}
			}
		}
	}

	cleanTitle := strings.Trim(strings.TrimSpace(title), "《》 ")
	if cleanTitle == "烬雪断簪录" {
		cleanTitle = ""
	}
	isSameNovel := func(candidate string) bool {
		ct := strings.Trim(strings.TrimSpace(candidate), "《》 ")
		if ct == "" || cleanTitle == "" {
			return false
		}
		if strings.EqualFold(ct, cleanTitle) {
			return true
		}
		base := strings.Trim(strings.TrimSpace(strings.Split(ct, "·")[0]), "《》 ")
		return base != "" && strings.EqualFold(base, cleanTitle)
	}

	// 1. Collect matching canvas docs (including duplicate canvases for the same chapter! #366)
	canvasTitleMap := map[string]string{}
	segToCanvasID := map[int]string{}
	var matchingCanvases []map[string]any
	if s.DB != nil {
		if cDocs, err := s.DB.ListDocs("canvas", false); err == nil {
			sort.Slice(cDocs, func(i, j int) bool {
				return cDocs[i].UpdatedAt > cDocs[j].UpdatedAt
			})
			for _, cd := range cDocs {
				var raw struct {
					Nodes []struct {
						Type              string `json:"type"`
						BookID            string `json:"bookId"`
						ProjectID         string `json:"projectId"`
						NovelTitle        string `json:"novelTitle"`
						SliceLabel        string `json:"sliceLabel"`
						BatchID           string `json:"batchId"`
						ChapterSeq        int    `json:"chapterSeq"`
						SliceSegmentStart *int   `json:"sliceSegmentStart"`
					} `json:"nodes"`
				}
				if json.Unmarshal(cd.Data, &raw) != nil {
					continue
				}
				matched := isSameNovel(cd.Name)
				segIdx := -1
				chLbl := ""
				cBatchID := ""
				for _, n := range raw.Nodes {
					if (bookID != "" && strings.TrimSpace(n.BookID) == bookID) ||
						(proj != nil && strings.TrimSpace(n.ProjectID) == proj.ID) ||
						isSameNovel(n.NovelTitle) {
						matched = true
					}
					if n.SliceSegmentStart != nil && *n.SliceSegmentStart >= 0 {
						segIdx = *n.SliceSegmentStart
					} else if segIdx < 0 && n.ChapterSeq > 0 && (n.Type == "novel_book" || n.Type == "novel_source") {
						segIdx = n.ChapterSeq - 1
					}
					if chLbl == "" && strings.TrimSpace(n.SliceLabel) != "" {
						chLbl = strings.TrimSpace(strings.Split(n.SliceLabel, "（")[0])
					}
					if cBatchID == "" && strings.TrimSpace(n.BatchID) != "" {
						cBatchID = strings.TrimSpace(n.BatchID)
					}
				}
				if matched {
					canvasTitleMap[cd.ID] = cd.Name
					if segIdx >= 0 && segToCanvasID[segIdx] == "" {
						segToCanvasID[segIdx] = cd.ID
					}
					matchingCanvases = append(matchingCanvases, map[string]any{
						"id":           cd.ID,
						"name":         cd.Name,
						"segmentIndex": segIdx,
						"chapterLabel": chLbl,
						"batchId":      cBatchID,
						"updatedAt":    cd.UpdatedAt,
					})
				}
			}
		}
	}

	// 2. Load video timelines map
	timelineMap := map[string]NovelVideoTimeline{}
	if s.DB != nil {
		if vDocs, err := s.DB.ListDocs(novelVideoDocKind, false); err == nil {
			for _, vd := range vDocs {
				var tl NovelVideoTimeline
				if json.Unmarshal(vd.Data, &tl) == nil && tl.BatchID != "" && tl.TopicID != "" {
					timelineMap[tl.BatchID+"::"+tl.TopicID] = tl
				}
			}
		}
	}

	matchSegmentIdx := func(lbl string) int {
		if bookMeta == nil || len(bookMeta.Segments) == 0 {
			return -1
		}
		clean := strings.TrimSpace(strings.Split(strings.Split(lbl, "（")[0], "~")[0])
		if clean == "" {
			return -1
		}
		for i, sg := range bookMeta.Segments {
			st := strings.TrimSpace(sg.Title)
			if st != "" && (strings.EqualFold(st, clean) || strings.Contains(clean, st) || strings.Contains(st, clean)) {
				return i
			}
		}
		return -1
	}

	// 3. Collect all matching XHSBatch docs
	var episodes []seriesOverviewEpisode
	activeAutopilot := getActiveAutopilotSnapshot(func() string {
		if proj != nil {
			return proj.ID
		}
		return projectID
	}(), bookID)
	segAdapted := map[int]bool{}
	segProduced := map[int]bool{}
	segDecomposed := map[int]bool{}
	segDecomposedEpCount := map[int]int{}
	segHasVideo := map[int]bool{}
	segEpCount := map[int]int{}
	segBatchID := map[int]string{}
	adaptedChapterLabels := map[string]bool{}

	if s.DB != nil {
		if bDocs, err := s.DB.ListDocs(xhsBatchDocKind, false); err == nil {
			sort.Slice(bDocs, func(i, j int) bool {
				return bDocs[i].CreatedAt < bDocs[j].CreatedAt
			})
			for _, bd := range bDocs {
				var b XHSBatchDoc
				if json.Unmarshal(bd.Data, &b) != nil {
					continue
				}
				if NormalizeWorkflowKind(b.WorkflowKind) != WorkflowKindNovelPromo {
					continue
				}
				bMatched := false
				if b.CanvasID != "" && canvasTitleMap[b.CanvasID] != "" {
					bMatched = true
				}
				if b.NovelAutopilot != nil {
					if (bookID != "" && strings.TrimSpace(b.NovelAutopilot.BookID) == bookID) ||
						(proj != nil && strings.TrimSpace(b.NovelAutopilot.ProjectID) == proj.ID) {
						bMatched = true
					}
				}
				if b.NovelBible != nil {
					if (proj != nil && strings.TrimSpace(b.NovelBible.ProjectID) == proj.ID) || isSameNovel(b.NovelBible.Title) {
						bMatched = true
					}
				}
				if isSameNovel(b.Title) {
					bMatched = true
				}
				if !bMatched {
					continue
				}

				isRunning := s.xhsBatch().isRunning(b.ID)
				effBatchStatus := b.Status
				if isRunning {
					effBatchStatus = "running"
				}
				if activeAutopilot == nil && (isRunning || strings.HasPrefix(b.Status, "paused")) && b.NovelAutopilot != nil && b.NovelAutopilot.Enabled {
					activeAutopilot = map[string]any{
						"batchId":           b.ID,
						"status":            effBatchStatus,
						"running":           isRunning,
						"autopilotStage":    b.AutopilotStage,
						"pauseReason":       b.PauseReason,
						"remainingChapters": len(b.NovelAutopilot.SegmentQueue),
						"completedChapters": len(b.NovelAutopilot.CompletedSegments),
					}
				}

				for idx, it := range b.Items {
					if !it.Enabled && it.Status == "skipped" {
						continue
					}
					if strings.TrimSpace(it.Topic) == "" && len(it.PlanSlides) == 0 && it.VideoPath == "" {
						continue
					}
					chLbl := strings.TrimSpace(it.SourceLabel)
					if chLbl == "" && b.CanvasID != "" && canvasTitleMap[b.CanvasID] != "" {
						parts := strings.Split(canvasTitleMap[b.CanvasID], "·")
						if len(parts) > 1 {
							chLbl = strings.TrimSpace(parts[len(parts)-1])
						}
					}
					segIdx := matchSegmentIdx(chLbl)
					if segIdx >= 0 {
						segAdapted[segIdx] = true
						segEpCount[segIdx]++
						segBatchID[segIdx] = b.ID
					}
					if chLbl != "" {
						adaptedChapterLabels[strings.ToLower(strings.TrimSpace(strings.Split(chLbl, "（")[0]))] = true
					}

					doneSlides := 0
					coverPath := ""
					for _, sl := range it.PlanSlides {
						if imgID := strings.TrimSpace(sl.ImageID); imgID != "" {
							doneSlides++
							if coverPath == "" && s.DB != nil {
								if im, gErr := s.DB.GetImage(imgID); gErr == nil && strings.TrimSpace(im.Path) != "" {
									coverPath = im.Path
								}
							}
						}
					}

					vStatus := strings.TrimSpace(it.VideoStatus)
					vPath := strings.TrimSpace(it.VideoPath)
					subPath := strings.TrimSpace(it.SubtitlePath)
					vDur := it.VideoDurationSec
					vErr := strings.TrimSpace(it.VideoError)
					updAt := firstStr(b.UpdatedAt, bd.UpdatedAt)

					if tl, ok := timelineMap[b.ID+"::"+it.ID]; ok {
						if coverPath == "" && len(tl.Shots) > 0 && strings.TrimSpace(tl.Shots[0].ImagePath) != "" {
							coverPath = tl.Shots[0].ImagePath
						}
						if tl.VideoPath != "" {
							vPath = tl.VideoPath
						}
						if tl.SubtitlePath != "" {
							subPath = tl.SubtitlePath
						}
						if tl.TotalDurationMs > 0 && vDur <= 0 {
							vDur = float64(tl.TotalDurationMs) / 1000.0
						}
						if tl.Status != "" && vStatus == "" {
							vStatus = tl.Status
						}
						if tl.UpdatedAt != "" {
							updAt = tl.UpdatedAt
						}
					}
					if vPath != "" {
						if st, stErr := os.Stat(vPath); stErr == nil && st.Size() > 0 {
							vStatus = "done"
							if segIdx >= 0 {
								segHasVideo[segIdx] = true
							}
						} else {
							vPath = ""
							if vStatus == "done" {
								vStatus = ""
							}
						}
					}

					episodes = append(episodes, seriesOverviewEpisode{
						BatchID:          b.ID,
						TopicID:          it.ID,
						BatchStatus:      effBatchStatus,
						CanvasID:         b.CanvasID,
						CanvasName:       canvasTitleMap[b.CanvasID],
						ChapterLabel:     chLbl,
						SegmentIndex:     segIdx,
						EpisodeIndex:     idx + 1,
						Topic:            firstStr(it.Topic, fmt.Sprintf("第 %d 集", idx+1)),
						OpeningHook:      it.OpeningHook,
						Status:           it.Status,
						SlideCount:       maxInt(len(it.PlanSlides), it.ImageCount),
						DoneSlideCount:   doneSlides,
						CoverPath:        coverPath,
						VideoStatus:      vStatus,
						VideoPath:        vPath,
						SubtitlePath:     subPath,
						VideoDurationSec: vDur,
						VideoError:       vErr,
						UpdatedAt:        updAt,
					})
				}
			}
		}
	}

	if proj != nil {
		for _, ch := range proj.Chapters {
			cSeg := -1
			if ch.SegmentIndex != nil && *ch.SegmentIndex >= 0 {
				cSeg = *ch.SegmentIndex
			} else if idx := matchSegmentIdx(firstStr(ch.SliceLabel, ch.Title)); idx >= 0 {
				cSeg = idx
			}
			if cSeg >= 0 {
				if len(ch.Episodes) > 0 {
					segDecomposed[cSeg] = true
					if len(ch.Episodes) > segDecomposedEpCount[cSeg] {
						segDecomposedEpCount[cSeg] = len(ch.Episodes)
					}
				}
				if isChapterAlreadyProduced(&ch) {
					segProduced[cSeg] = true
					segAdapted[cSeg] = true
				}
				if ch.BatchID != "" && segBatchID[cSeg] == "" {
					segBatchID[cSeg] = ch.BatchID
				}
				if ch.CanvasID != "" && segToCanvasID[cSeg] == "" {
					segToCanvasID[cSeg] = ch.CanvasID
				}
			}
			if ch.Title != "" && isChapterAlreadyProduced(&ch) {
				adaptedChapterLabels[strings.ToLower(strings.TrimSpace(strings.Split(ch.Title, "（")[0]))] = true
			}
		}
	}
	for segIdx, ok := range segAdapted {
		if ok {
			segProduced[segIdx] = true
		}
	}

	sort.SliceStable(episodes, func(i, j int) bool {
		si, sj := episodes[i].SegmentIndex, episodes[j].SegmentIndex
		if si >= 0 && sj >= 0 && si != sj {
			return si < sj
		}
		return false
	})

	doneImageEps := 0
	renderedVideos := 0
	renderingVideos := 0
	for _, ep := range episodes {
		if ep.Status == "done" || ep.DoneSlideCount > 0 {
			doneImageEps++
		}
		if ep.VideoPath != "" && ep.VideoStatus == "done" {
			renderedVideos++
		} else if ep.VideoStatus == "planning" || ep.VideoStatus == "tts" || ep.VideoStatus == "rendering" {
			renderingVideos++
		}
	}

	adaptedCount := len(segAdapted)
	if len(adaptedChapterLabels) > adaptedCount {
		adaptedCount = len(adaptedChapterLabels)
	}
	if proj != nil && len(proj.Chapters) > adaptedCount {
		adaptedCount = len(proj.Chapters)
	}
	if adaptedCount == 0 && len(episodes) > 0 {
		adaptedCount = 1
	}

	worksRoot := strings.TrimSpace(settings.Get().WorksDir)
	if worksRoot == "" {
		worksRoot = filepath.Join(appdir.Root(), "works")
	}
	folderSlug := sanitizeName(firstNRunes(firstStr(cleanTitle, "小说漫剧视频"), 22))
	if folderSlug == "" {
		folderSlug = "小说漫剧视频"
	}
	videoDir := filepath.Join(worksRoot, "videos", folderSlug)

	var bookOut map[string]any
	totalBookSegs := 0
	if bookMeta != nil {
		totalBookSegs = len(bookMeta.Segments)
		segItems := make([]map[string]any, 0, len(bookMeta.Segments))
		for i, sg := range bookMeta.Segments {
			isProd := segProduced[i] || segHasVideo[i]
			isDecomp := segDecomposed[i] || isProd
			segItems = append(segItems, map[string]any{
				"index":                  i,
				"title":                  sg.Title,
				"runeCount":              sg.RuneCount,
				"decomposed":             isDecomp,
				"decomposedEpisodeCount": segDecomposedEpCount[i],
				"produced":               isProd,
				"adapted":                isProd,
				"hasVideo":               segHasVideo[i],
				"episodeCount":           maxInt(segEpCount[i], segDecomposedEpCount[i]),
				"batchId":                segBatchID[i],
				"canvasId":               segToCanvasID[i],
			})
		}
		bookOut = map[string]any{
			"id":            bookMeta.ID,
			"title":         bookMeta.Title,
			"totalRunes":    bookMeta.TotalRunes,
			"totalSegments": totalBookSegs,
			"structureKind": bookMeta.StructureKind,
			"segments":      segItems,
		}
	}

	var projOut map[string]any
	if proj != nil {
		projOut = map[string]any{
			"id":             proj.ID,
			"title":          proj.Title,
			"style":          proj.Style,
			"eraSpec":        proj.EraSpec,
			"chapterCount":   len(proj.Chapters),
			"characterCount": len(proj.Vault.Characters),
			"propCount":      len(proj.Vault.Props),
			"sceneCount":     len(proj.Vault.Scenes),
			"vault":          proj.Vault,
			"chapters":       proj.Chapters,
		}
	}

	if matchingCanvases == nil {
		matchingCanvases = []map[string]any{}
	}
	return map[string]any{
		"title":           firstStr(cleanTitle, "小说漫剧"),
		"bookId":          bookID,
		"projectId":       func() string { if proj != nil { return proj.ID }; return "" }(),
		"book":            bookOut,
		"project":         projOut,
		"canvases":        matchingCanvases,
		"episodes":        episodes,
		"activeAutopilot": activeAutopilot,
		"stats": map[string]any{
			"totalBookChapters":   totalBookSegs,
			"adaptedChapterCount": adaptedCount,
			"totalEpisodes":       len(episodes),
			"doneImageEpisodes":   doneImageEps,
			"renderedVideoCount":  renderedVideos,
			"renderingVideoCount": renderingVideos,
			"videoOutputDir":      videoDir,
		},
	}, nil
}

func (s *Server) canvasNovelAutopilotStatus(w http.ResponseWriter, r *http.Request) (any, error) {
	q := r.URL.Query()
	snap := getActiveAutopilotSnapshot(q.Get("projectId"), q.Get("bookId"))
	return map[string]any{"session": snap}, nil
}

func (s *Server) canvasNovelAutopilotStop(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		ProjectID string `json:"projectId"`
		BookID    string `json:"bookId"`
		Mode      string `json:"mode"` // "pause_takeover" (default) | "stop_after_current"
	}
	_ = decode(r, &req)

	novelAutopilotMu.Lock()
	var sess *novelAutopilotSession
	if pid := strings.TrimSpace(req.ProjectID); pid != "" {
		sess = novelAutopilotSessions[pid]
	}
	if sess == nil && strings.TrimSpace(req.BookID) != "" {
		for _, cand := range novelAutopilotSessions {
			if cand != nil && cand.BookID == strings.TrimSpace(req.BookID) {
				sess = cand
				break
			}
		}
	}
	if sess == nil {
		novelAutopilotMu.Unlock()
		return map[string]any{"ok": true, "session": nil}, nil
	}

	activeBatchID := sess.CurrentBatchID
	if req.Mode == "stop_after_current" {
		sess.StopAfterCurrent = true
		sess.Status = "stopping_after_current"
		sess.Stage = "⏹ 本章视频完成后将自动停止后续章节"
		sess.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		snap := snapshotAutopilotSessionLocked(sess)
		novelAutopilotMu.Unlock()
		s.Emit("novel_autopilot_event", snap)
		return map[string]any{"ok": true, "session": snap}, nil
	}

	sess.Status = "paused"
	sess.Phase = "paused"
	sess.Stage = "⏸ 已暂停多章自动连跑，当前章已留在画布各节点供人工调优"
	sess.Error = "用户手动暂停并接管当前章节"
	sess.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	if sess.cancel != nil {
		sess.cancel()
	}
	snap := snapshotAutopilotSessionLocked(sess)
	novelAutopilotMu.Unlock()

	if activeBatchID != "" && s.xhsBatch().isRunning(activeBatchID) {
		_, _ = s.xhsBatch().Pause(activeBatchID, "已暂停自动连跑，可直接在画布微调当前章")
	}
	s.Emit("novel_autopilot_event", snap)
	return map[string]any{"ok": true, "session": snap}, nil
}

type autopilotLaunchParams struct {
	BookID            string
	ProjectID         string
	CanvasID          string
	DirectorNodeID    string
	Style                string
	FormatStrategy       string
	CustomLayoutStrategy *CustomLayoutStrategy
	Layout               string
	Ratio             string
	ComicGraphicText  bool
	ComicNarration    bool
	ComicBubble       bool
	NarrativePOV      string
	AdaptStyle        string
	Direction         string
	AnalyzeModelRef   string
	ImageModelRef     string
	Resolution        string
	AutoCharacterRefs bool
	AutoDesignVoices  bool
	AutoRenderVideo   bool
	ForceRemake       bool
	VideoConfig       NovelVideoConfig
	Queue             []int
}

type producedChapterRef struct {
	SegmentIndex int    `json:"segmentIndex"`
	Title        string `json:"title,omitempty"`
	CanvasID     string `json:"canvasId,omitempty"`
	BatchID      string `json:"batchId,omitempty"`
}

// collectProducedChaptersForBook identifies chapters that already have completed/active production
// and resolves their historical canvasId so default runs skip duplicates and offer history loading (#398).
func (s *Server) collectProducedChaptersForBook(proj *NovelProject, bookID string, meta NovelBookMeta) map[int]producedChapterRef {
	out := map[int]producedChapterRef{}
	segCanvas := map[int]string{}

	if s.DB != nil {
		if cDocs, err := s.DB.ListDocs("canvas", false); err == nil {
			sort.Slice(cDocs, func(i, j int) bool {
				return cDocs[i].UpdatedAt > cDocs[j].UpdatedAt
			})
			for _, cd := range cDocs {
				var raw struct {
					Nodes []struct {
						Type              string `json:"type"`
						BookID            string `json:"bookId"`
						ProjectID         string `json:"projectId"`
						BatchID           string `json:"batchId"`
						ChapterSeq        int    `json:"chapterSeq"`
						SliceSegmentStart *int   `json:"sliceSegmentStart"`
					} `json:"nodes"`
				}
				if json.Unmarshal(cd.Data, &raw) != nil {
					continue
				}
				matched := false
				segIdx := -1
				batchID := ""
				for _, n := range raw.Nodes {
					if (bookID != "" && strings.TrimSpace(n.BookID) == bookID) ||
						(proj != nil && strings.TrimSpace(n.ProjectID) == proj.ID) {
						matched = true
					}
					if n.SliceSegmentStart != nil && *n.SliceSegmentStart >= 0 {
						segIdx = *n.SliceSegmentStart
					} else if segIdx < 0 && n.ChapterSeq > 0 && (n.Type == "novel_book" || n.Type == "novel_source") {
						segIdx = n.ChapterSeq - 1
					}
					if batchID == "" && strings.TrimSpace(n.BatchID) != "" {
						batchID = strings.TrimSpace(n.BatchID)
					}
				}
				if matched && segIdx >= 0 && segCanvas[segIdx] == "" {
					segCanvas[segIdx] = cd.ID
				}
				if matched && segIdx >= 0 && batchID != "" {
					if _, exists := out[segIdx]; !exists {
						t := fmt.Sprintf("第 %d 章", segIdx+1)
						if segIdx < len(meta.Segments) && strings.TrimSpace(meta.Segments[segIdx].Title) != "" {
							t = strings.TrimSpace(meta.Segments[segIdx].Title)
						}
						out[segIdx] = producedChapterRef{
							SegmentIndex: segIdx,
							Title:        t,
							CanvasID:     cd.ID,
							BatchID:      batchID,
						}
					}
				}
			}
		}
	}

	if proj != nil {
		for _, ch := range proj.Chapters {
			segIdx := -1
			if ch.SegmentIndex != nil && *ch.SegmentIndex >= 0 {
				segIdx = *ch.SegmentIndex
			} else if ch.Seq > 0 && ch.Seq <= len(meta.Segments) {
				segIdx = ch.Seq - 1
			}
			if segIdx < 0 {
				continue
			}
			if !isChapterAlreadyProduced(&ch) {
				continue
			}
			cid := firstStr(strings.TrimSpace(ch.CanvasID), segCanvas[segIdx])
			title := firstStr(strings.TrimSpace(ch.Title), func() string {
				if segIdx < len(meta.Segments) {
					return strings.TrimSpace(meta.Segments[segIdx].Title)
				}
				return fmt.Sprintf("第 %d 章", segIdx+1)
			}())
			if cur, exists := out[segIdx]; !exists || (cur.CanvasID == "" && cid != "") {
				out[segIdx] = producedChapterRef{
					SegmentIndex: segIdx,
					Title:        title,
					CanvasID:     cid,
					BatchID:      firstStr(strings.TrimSpace(ch.BatchID), cur.BatchID),
				}
			}
		}
	}
	return out
}

func (s *Server) updateCanvasForChapterSnapshot(canvasID, projectID, style string, segIdx int, slice map[string]any, storyCore, pacingReason string, eps []BatchTopicItem, chapterBible *NovelBible, batchID string) {
	cid := strings.TrimSpace(canvasID)
	if cid == "" || s.DB == nil {
		return
	}
	cDoc, err := s.DB.GetDoc("canvas", cid)
	if err != nil || cDoc.Deleted {
		return
	}
	var gMap map[string]any
	if json.Unmarshal(cDoc.Data, &gMap) != nil {
		return
	}
	rawNodes, ok := gMap["nodes"].([]any)
	if !ok {
		return
	}
	for _, rn := range rawNodes {
		nm, ok := rn.(map[string]any)
		if !ok {
			continue
		}
		switch asString(nm["type"]) {
		case "novel_book":
			nm["projectId"] = projectID
			nm["chapterSeq"] = segIdx + 1
			nm["chapterId"] = fmt.Sprintf("seg_%d", segIdx)
			if slice != nil {
				nm["sliceMode"] = "segments"
				nm["sliceSegmentStart"] = segIdx
				nm["sliceSegmentEnd"] = segIdx
				if sr, ok := slice["startRune"].(int); ok {
					nm["sliceStartRune"] = sr
				}
				if er, ok := slice["endRune"].(int); ok {
					nm["sliceEndRune"] = er
				}
				if lbl := asString(slice["label"]); lbl != "" {
					nm["sliceLabel"] = lbl
				}
			}
		case "novel_source":
			nm["projectId"] = projectID
			nm["chapterSeq"] = segIdx + 1
			nm["chapterId"] = fmt.Sprintf("seg_%d", segIdx)
			if slice != nil {
				nm["sliceMode"] = "segments"
				nm["sliceSegmentStart"] = segIdx
				nm["sliceSegmentEnd"] = segIdx
				if sr, ok := slice["startRune"].(int); ok {
					nm["sliceStartRune"] = sr
				}
				if er, ok := slice["endRune"].(int); ok {
					nm["sliceEndRune"] = er
				}
				if lbl := asString(slice["label"]); lbl != "" {
					nm["sliceLabel"] = lbl
				}
				if txt := asString(slice["text"]); txt != "" {
					nm["novelText"] = txt
				}
			}
			if storyCore != "" {
				nm["aiStoryCore"] = storyCore
			}
			if pacingReason != "" {
				nm["aiPacingReason"] = pacingReason
			}
			if eps != nil {
				nm["episodes"] = eps
			}
		case "novel_bible":
			nm["projectId"] = projectID
			if style != "" {
				nm["style"] = style
			}
			if chapterBible != nil {
				nm["genre"] = chapterBible.Genre
				nm["eraSpec"] = chapterBible.EraSpec
				nm["worldSummary"] = chapterBible.WorldSummary
				nm["narratorMode"] = chapterBible.NarratorMode
				nm["narratorCharacterId"] = chapterBible.NarratorCharacterID
				nm["narratorVoiceId"] = chapterBible.NarratorVoiceID
				nm["narratorVoicePrompt"] = chapterBible.NarratorVoicePrompt
				nm["characters"] = chapterBible.Characters
				nm["props"] = chapterBible.Props
				nm["scenes"] = chapterBible.Scenes
			}
		case "novel_director":
			nm["batchId"] = batchID
			nm["autoRenderVideo"] = true
			nm["gateMode"] = GateAuto
			if style != "" {
				nm["style1"] = style
			}
		case "novel_video":
			nm["autoRenderOnBatch"] = true
		}
	}
	if updatedRaw, mErr := json.Marshal(gMap); mErr == nil {
		cDoc.Data = updatedRaw
		_ = s.DB.PutDoc(&cDoc)
	}
}

func (s *Server) runPerChapterAutopilotCoordinator(ctx context.Context, sess *novelAutopilotSession, p autopilotLaunchParams) {
	emitProgress := func(phase, stage string, extra map[string]any) {
		novelAutopilotMu.Lock()
		if phase != "" {
			sess.Phase = phase
		}
		if stage != "" {
			sess.Stage = stage
		}
		sess.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		snap := snapshotAutopilotSessionLocked(sess)
		novelAutopilotMu.Unlock()
		for k, v := range extra {
			snap[k] = v
		}
		s.Emit("novel_autopilot_event", snap)
	}

	failSessionErr := func(errMsg string, cause error) {
		errCode, errExtra := extractStructuredError(cause, s.siteBaseURL())
		novelAutopilotMu.Lock()
		if sess.Status == "paused" {
			novelAutopilotMu.Unlock()
			return
		}
		sess.Status = "failed"
		sess.Phase = "failed"
		sess.Error = errMsg
		sess.ErrorCode = errCode
		sess.ErrorExtra = errExtra
		sess.Stage = "⚠️ 多章连跑中断：" + errMsg
		sess.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		snap := snapshotAutopilotSessionLocked(sess)
		novelAutopilotMu.Unlock()
		s.Emit("novel_autopilot_event", snap)
	}
	failSession := func(errMsg string) {
		failSessionErr(errMsg, nil)
	}

	meta, err := loadNovelBookMeta(p.BookID)
	if err != nil {
		failSession(err.Error())
		return
	}
	content, err := loadNovelBookContent(p.BookID)
	if err != nil {
		failSession(err.Error())
		return
	}

	prevHandoff := ""
	if projInit, _ := s.loadNovelProject(p.ProjectID); projInit != nil {
		for idx := len(projInit.Chapters) - 1; idx >= 0; idx-- {
			if hs := strings.TrimSpace(projInit.Chapters[idx].HandoffSummary); hs != "" {
				prevHandoff = hs
				break
			}
		}
	}

	for stepIdx, segIdx := range p.Queue {
		if ctx.Err() != nil {
			return
		}
		sliced := sliceNovelBySegments(meta, content, segIdx, segIdx)
		sliceText := strings.TrimSpace(asString(sliced["text"]))
		sliceLabel := strings.TrimSpace(asString(sliced["label"]))
		shortChapterLbl := strings.TrimSpace(strings.Split(sliceLabel, "（")[0])
		if shortChapterLbl == "" {
			shortChapterLbl = fmt.Sprintf("第 %d 章", segIdx+1)
		}
		startRune, _ := sliced["startRune"].(int)
		endRune, _ := sliced["endRune"].(int)

		novelAutopilotMu.Lock()
		sess.CurrentSegment = segIdx
		sess.CurrentChapterLbl = shortChapterLbl
		sess.CurrentBatchID = ""
		novelAutopilotMu.Unlock()

		// Step 1: Node 1 + Node 2 — Slice & AI Analyze
		emitProgress("analyzing", fmt.Sprintf("📖 [%d/%d] 正在拆解「%s」剧情分集与登场角色…", stepIdx+1, len(p.Queue), shortChapterLbl), map[string]any{
			"slice": map[string]any{
				"sliceMode":    "segments",
				"segmentStart": segIdx,
				"segmentEnd":   segIdx,
				"startRune":    startRune,
				"endRune":      endRune,
				"label":        sliceLabel,
				"text":         sliceText,
			},
			"episodes": []any{},
			"batchId":  "",
		})

		projCur, _ := s.loadNovelProject(p.ProjectID)
		var existingVault *NovelBible
		if projCur != nil {
			vc := projCur.Vault
			existingVault = &vc
		}

		// Reuse persisted chapter decomposition + Bible when available and not forced to remake (#397).
		var chapterBible *NovelBible
		var storyCore string
		var pacingReason string
		var episodes []BatchTopicItem
		reusedPersisted := false
		if !p.ForceRemake && projCur != nil {
			if plannedCh := findProjectChapterBySegment(projCur, segIdx); hasValidPersistedDecomposition(plannedCh, computeChapterDecomposeSig(sliceText, p.NarrativePOV, p.AdaptStyle)) {
				hasScopedBible := plannedCh.ChapterBible != nil && (len(plannedCh.ChapterBible.Characters) > 0 || len(plannedCh.ChapterBible.Scenes) > 0)
				hasPlannedCast := len(plannedCh.LookDirectives) > 0 || len(plannedCh.ActiveCharacterIDs) > 0
				if hasScopedBible || (hasPlannedCast && len(projCur.Vault.Characters) > 0) {
					reusedPersisted = true
					storyCore = plannedCh.StoryCore
					pacingReason = plannedCh.PacingReason
					for i, ep := range plannedCh.Episodes {
						cp := ep
						if strings.TrimSpace(cp.ID) == "" {
							cp.ID = "tp_" + newShortID()
						}
						cp.Index = i
						cp.SourceLabel = firstStr(cp.SourceLabel, shortChapterLbl)
						cp.Enabled = true
						cp.Status = "pending"
						episodes = append(episodes, cp)
					}
					if hasScopedBible {
						chapterBible = NormalizeNovelBible(plannedCh.ChapterBible)
					} else {
						chapterBible = buildScopedActiveChapterBible(&projCur.Vault, &NovelBible{
							ProjectID:    p.ProjectID,
							Title:        meta.Title,
							Genre:        projCur.Genre,
							EraSpec:      projCur.EraSpec,
							WorldSummary: projCur.WorldSummary,
							Style:        firstStr(p.Style, projCur.Style),
							NarrativePOV: p.NarrativePOV,
						})
						if len(plannedCh.ActiveCharacterIDs) > 0 {
							actSet := map[string]bool{}
							for _, id := range plannedCh.ActiveCharacterIDs {
								actSet[strings.ToLower(strings.TrimSpace(id))] = true
							}
							var picked []NovelCharacter
							for _, vc := range projCur.Vault.Characters {
								if actSet[strings.ToLower(strings.TrimSpace(vc.ID))] || actSet[strings.ToLower(strings.TrimSpace(vc.Name))] {
									picked = append(picked, vc)
								}
							}
							if len(picked) > 0 {
								chapterBible.Characters = picked
							}
						}
					}
					applyChapterLookScheduleToBible(chapterBible, plannedCh)
				}
			}
		}

		if !reusedPersisted {
			segIdxPtr := segIdx
			anRes, anErr := s.executeNovelAnalyze(ctx, novelAnalyzeParams{
				ProjectID:        p.ProjectID,
				Title:            meta.Title,
				Text:             sliceText,
				BookID:           p.BookID,
				SegmentIndex:     &segIdxPtr,
				ExistingBible:    existingVault,
				IncrementalBible: true,
				SplitMode:        "episodes",
				EpisodeCountAuto: true,
				ImageCountAuto:   true,
				NarrativePOV:     p.NarrativePOV,
				AdaptStyle:       p.AdaptStyle,
				PreviousContext:  prevHandoff,
				Direction:        p.Direction,
				ModelRef:         p.AnalyzeModelRef,
			})
			if anErr != nil {
				if ctx.Err() != nil {
					return
				}
				failSession(fmt.Sprintf("%s 拆解失败：%v", shortChapterLbl, anErr))
				return
			}

			if nb, ok := anRes["bible"].(*NovelBible); ok && nb != nil {
				chapterBible = NormalizeNovelBible(nb)
			}
			if chapterBible == nil {
				chapterBible = &NovelBible{ProjectID: p.ProjectID, Title: meta.Title, Style: p.Style, NarrativePOV: p.NarrativePOV}
			}
			if p.Style != "" && chapterBible.Style == "" {
				chapterBible.Style = p.Style
			}
			if projCur != nil {
				if plannedCh := findProjectChapterBySegment(projCur, segIdx); plannedCh != nil {
					applyChapterLookScheduleToBible(chapterBible, plannedCh)
				}
			}
			storyCore = asString(anRes["storyCore"])
			pacingReason = asString(anRes["pacingReason"])
			rawEps, _ := anRes["episodes"].([]BatchTopicItem)
			episodes = make([]BatchTopicItem, 0, len(rawEps))
			for i, ep := range rawEps {
				if strings.TrimSpace(ep.ID) == "" {
					ep.ID = "tp_" + newShortID()
				}
				ep.Index = i
				ep.SourceLabel = shortChapterLbl
				ep.Enabled = true
				ep.Status = "pending"
				episodes = append(episodes, ep)
			}
		}
		if chapterBible == nil {
			chapterBible = &NovelBible{ProjectID: p.ProjectID, Title: meta.Title, Style: p.Style, NarrativePOV: p.NarrativePOV}
		}
		if p.Style != "" && chapterBible.Style == "" {
			chapterBible.Style = p.Style
		}
		if len(episodes) == 0 {
			failSession(fmt.Sprintf("%s 未能生成有效分集大纲", shortChapterLbl))
			return
		}

		// Step 2: Node 3 — Auto Parallel Casting for ALL Missing Chapter Assets (Characters/Props/Scenes) + Voice Casting (#368)
		emitProgress("casting", fmt.Sprintf("🎭 [%d/%d] 已生成「%s」%d 集大纲，进入角色与场景设定补齐定妆与配声…", stepIdx+1, len(p.Queue), shortChapterLbl, len(episodes)), map[string]any{
			"storyCore":    storyCore,
			"pacingReason": pacingReason,
			"episodes":     episodes,
			"bible":        chapterBible,
		})

		if p.AutoCharacterRefs {
			_, castErr := s.ensureBibleMissingAssetsLockedParallel(
				ctx,
				chapterBible,
				p.ImageModelRef,
				p.Resolution,
				3,
				false, // lock ALL characters/props/scenes listed in this chapter's Bible (#368)
				func(done, total int, label string, snap *NovelBible) {
					novelAutopilotMu.Lock()
					sess.CastingDone = done
					sess.CastingTotal = total
					novelAutopilotMu.Unlock()
					emitProgress("casting", fmt.Sprintf("🎨 [%d/%d] %s", stepIdx+1, len(p.Queue), label), map[string]any{
						"bible":        snap,
						"castingDone":  done,
						"castingTotal": total,
					})
				},
			)
			novelAutopilotMu.Lock()
			sess.CastingDone = 0
			sess.CastingTotal = 0
			novelAutopilotMu.Unlock()
			if castErr != nil {
				if ctx.Err() != nil {
					return
				}
				if isCircuitBreakerError(castErr) {
					failSessionErr(fmt.Sprintf("%s 定妆生成中断：%s", shortChapterLbl, castErr.Error()), castErr)
					return
				}
			}
		}

		if p.AutoDesignVoices {
			if ensureNovelBibleVoicesConfigured(chapterBible) {
				emitProgress("casting", fmt.Sprintf("🎙️ [%d/%d] 已为「%s」出场角色匹配专属声线", stepIdx+1, len(p.Queue), shortChapterLbl), map[string]any{
					"bible": chapterBible,
				})
			}
		}

		// Sync enriched chapterBible into Project Vault
		if projLatest, _ := s.loadNovelProject(p.ProjectID); projLatest != nil {
			if mv := mergeBibleIntoNovelVault(&projLatest.Vault, chapterBible); mv != nil {
				projLatest.Vault = *mv
				_, _ = s.saveNovelProjectDoc(projLatest)
			}
		}

		// Step 3: Node 4 + Node 5 — Create Dedicated Per-Chapter Batch & Synthesize MP4s!
		vCfg := p.VideoConfig
		chBatchID := "xb_" + newShortID()
		bibleForBatch := *chapterBible
		comicNarrVal := p.ComicNarration
		comicBubVal := p.ComicBubble
		chBatch := XHSBatchDoc{
			ID:              chBatchID,
			Title:           fmt.Sprintf("《%s》·%s", meta.Title, shortChapterLbl),
			WorkflowKind:         WorkflowKindNovelPromo,
			FormatStrategy:       firstStr(p.FormatStrategy, "hybrid_promo"),
			CustomLayoutStrategy: p.CustomLayoutStrategy.Clone(),
			NovelBible:           &bibleForBatch,
			CanvasID:        p.CanvasID,
			NodeID:          firstStr(p.DirectorNodeID, "novel_dir1"),
			GateMode:        GateAuto,
			StyleStrategy:   StyleStrategySingle,
			OnError:         OnErrorSkip,
			AutoRenderVideo: p.AutoRenderVideo,
			VideoConfig:     &vCfg,
			VisualConfig: BatchVisualConfig{
				ModelRef:         p.ImageModelRef,
				Resolution:       p.Resolution,
				Style1:           firstStr(chapterBible.Style, p.Style),
				Layout:           firstStr(p.Layout, "SB-002"),
				Ratio:            firstStr(p.Ratio, "3:4"),
				ComicGraphicText: p.ComicGraphicText,
				ComicNarration:   &comicNarrVal,
				ComicBubble:      &comicBubVal,
				IPRefMode:        "auto",
			},
			CopyConfig: BatchCopyConfig{
				Platform: "xiaohongshu",
				Tone:     "沉稳悬疑说书感",
				ModelRef: p.AnalyzeModelRef,
			},
			NovelAutopilot: &NovelAutopilotConfig{
				Enabled:          false, // Coordinator drives chapter transitions cleanly one batch per chapter!
				BookID:           p.BookID,
				ProjectID:        p.ProjectID,
				AutoDesignVoices: p.AutoDesignVoices,
				BookExhausted:    true,
			},
			Items: episodes,
		}

		started, startErr := s.xhsBatch().Start(chBatch)
		if startErr != nil {
			failSessionErr(fmt.Sprintf("启动 %s 分镜出图失败：%v", shortChapterLbl, startErr), startErr)
			return
		}

		novelAutopilotMu.Lock()
		sess.CurrentBatchID = started.ID
		novelAutopilotMu.Unlock()

		segCopy := segIdx
		handoff := buildBatchPreviousContext(episodes)
		s.upsertProjectChapterSnapshot(p.ProjectID, NovelProjectChapter{
			Seq:            segIdx + 1,
			SegmentIndex:   &segCopy,
			Title:          shortChapterLbl,
			SliceLabel:     sliceLabel,
			StartRune:      startRune,
			EndRune:        endRune,
			CanvasID:       p.CanvasID,
			BatchID:        started.ID,
			EpisodeCount:   len(episodes),
			Status:         "running",
			HandoffSummary: handoff,
			StoryCore:      storyCore,
			PacingReason:   pacingReason,
			Episodes:       started.Items,
			ChapterBible:   chapterBible,
		})
		s.updateCanvasForChapterSnapshot(p.CanvasID, p.ProjectID, firstStr(chapterBible.Style, p.Style), segIdx, sliced, storyCore, pacingReason, started.Items, chapterBible, started.ID)

		emitProgress("generating", func() string {
			if p.AutoRenderVideo {
				return fmt.Sprintf("🎬 [%d/%d] 正在绘制「%s」漫剧分镜并自动压制 60fps 视频…", stepIdx+1, len(p.Queue), shortChapterLbl)
			}
			return fmt.Sprintf("🎬 [%d/%d] 正在绘制「%s」漫剧分镜（未接入视频节点，仅出漫剧图）…", stepIdx+1, len(p.Queue), shortChapterLbl)
		}(), map[string]any{
			"bible":   chapterBible,
			"batchId": started.ID,
		})

		// Wait until this chapter's XHSBatchRunner (including synchronous autoSynthesizeEpisodeVideo) finishes,
		// smoothly transitioning phase from "generating" (Node 4) -> "rendering_video" (Node 5) for ComfyUI node glow (#365)!
		ticker := time.NewTicker(400 * time.Millisecond)
		inVideoSynthPhase := false
		for {
			select {
			case <-ctx.Done():
				ticker.Stop()
				return
			case <-ticker.C:
			}
			if liveDoc, lErr := s.xhsBatch().loadDoc(started.ID); lErr == nil && liveDoc != nil {
				stText := strings.TrimSpace(liveDoc.AutopilotStage)
				wantVideoPhase := strings.Contains(stText, "合成") || strings.Contains(stText, "成片") || strings.Contains(stText, "配音")
				if wantVideoPhase && !inVideoSynthPhase {
					inVideoSynthPhase = true
					emitProgress("rendering_video", fmt.Sprintf("🎞️ [%d/%d] 正在为「%s」合成多角色配音与 60fps 视频…", stepIdx+1, len(p.Queue), shortChapterLbl), map[string]any{
						"batchId": started.ID,
					})
				} else if !wantVideoPhase && inVideoSynthPhase {
					inVideoSynthPhase = false
				}
			}
			if !s.xhsBatch().isRunning(started.ID) {
				break
			}
		}
		ticker.Stop()

		finishedDoc, lErr := s.xhsBatch().loadDoc(started.ID)
		if lErr != nil {
			failSession(fmt.Sprintf("读取 %s 执行结果失败：%v", shortChapterLbl, lErr))
			return
		}
		if finishedDoc.Status != "completed" {
			novelAutopilotMu.Lock()
			sess.Status = "paused"
			sess.Phase = "paused"
			sess.Error = firstStr(finishedDoc.PauseReason, "章节任务已暂停")
			sess.ErrorCode = firstStr(finishedDoc.PauseErrorCode, finishedDoc.LastErrorCode)
			if len(finishedDoc.PauseErrorExtra) > 0 {
				sess.ErrorExtra = cloneExtraMap(finishedDoc.PauseErrorExtra)
			} else {
				sess.ErrorExtra = cloneExtraMap(finishedDoc.LastErrorExtra)
			}
			sess.Stage = fmt.Sprintf("⏸ 「%s」已暂停：%s", shortChapterLbl, sess.Error)
			sess.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
			snap := snapshotAutopilotSessionLocked(sess)
			novelAutopilotMu.Unlock()
			s.Emit("novel_autopilot_event", snap)
			return
		}

		prevHandoff = buildBatchPreviousContext(finishedDoc.Items)
		s.upsertProjectChapterSnapshot(p.ProjectID, NovelProjectChapter{
			Seq:            segIdx + 1,
			SegmentIndex:   &segCopy,
			Title:          shortChapterLbl,
			SliceLabel:     sliceLabel,
			StartRune:      startRune,
			EndRune:        endRune,
			CanvasID:       p.CanvasID,
			BatchID:        started.ID,
			EpisodeCount:   len(finishedDoc.Items),
			Status:         "done",
			HandoffSummary: prevHandoff,
			StoryCore:      storyCore,
			PacingReason:   pacingReason,
			Episodes:       finishedDoc.Items,
			ChapterBible:   chapterBible,
		})

		novelAutopilotMu.Lock()
		sess.CompletedSegments = append(sess.CompletedSegments, segIdx)
		shouldStopAfter := sess.StopAfterCurrent
		novelAutopilotMu.Unlock()

		doneLabel := "漫剧与 MP4 成片已就绪"
		if !p.AutoRenderVideo {
			doneLabel = "漫剧分镜已就绪"
		}
		emitProgress("chapter_done", fmt.Sprintf("✓ [%d/%d] 「%s」%s", stepIdx+1, len(p.Queue), shortChapterLbl, doneLabel), map[string]any{
			"batchId":  started.ID,
			"episodes": finishedDoc.Items,
			"bible":    chapterBible,
		})

		if shouldStopAfter && stepIdx+1 < len(p.Queue) {
			novelAutopilotMu.Lock()
			sess.Status = "completed"
			sess.Phase = "completed"
			sess.Stage = fmt.Sprintf("✅ 已完成「%s」并按指令停止后续章节（本轮完成 %d 章）", shortChapterLbl, len(sess.CompletedSegments))
			sess.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
			snap := snapshotAutopilotSessionLocked(sess)
			novelAutopilotMu.Unlock()
			s.Emit("novel_autopilot_event", snap)
			return
		}
	}

	novelAutopilotMu.Lock()
	sess.Status = "completed"
	sess.Phase = "completed"
	sess.Stage = fmt.Sprintf("✅ 已全自动完成 %d 章漫剧与视频合成！点击章节标签可查看各章节点结果，或打开剧集检阅台连播验收", len(sess.CompletedSegments))
	sess.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	snap := snapshotAutopilotSessionLocked(sess)
	novelAutopilotMu.Unlock()
	s.Emit("novel_autopilot_event", snap)
}

// canvasNovelAutopilotStart launches the node-native per-chapter AI autopilot coordinator (#362, #364).
func (s *Server) canvasNovelAutopilotStart(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		BookID            string            `json:"bookId"`
		ProjectID         string            `json:"projectId"`
		CanvasID          string            `json:"canvasId"`
		DirectorNodeID    string            `json:"directorNodeId"`
		SegmentIndices    []int             `json:"segmentIndices"`
		SegmentStart      *int              `json:"segmentStart"`
		SegmentEnd        *int              `json:"segmentEnd"`
		Style                string                `json:"style"`
		FormatStrategy       string                `json:"formatStrategy"`
		CustomLayoutStrategy *CustomLayoutStrategy `json:"customLayoutStrategy"`
		Layout               string                `json:"layout"`
		Ratio             string            `json:"ratio"`
		ComicGraphicText  *bool             `json:"comicGraphicText"`
		ComicNarration    *bool             `json:"comicNarration"`
		ComicBubble       *bool             `json:"comicBubble"`
		NarrativePOV      string            `json:"narrativePov"`
		AdaptStyle        string            `json:"adaptStyle"`
		Direction         string            `json:"direction"`
		AnalyzeModelRef   string            `json:"analyzeModelRef"`
		ImageModelRef     string            `json:"imageModelRef"`
		Resolution        string            `json:"resolution"`
		AutoCharacterRefs *bool             `json:"autoCharacterRefs"`
		AutoDesignVoices  *bool             `json:"autoDesignVoices"`
		AutoRenderVideo   *bool             `json:"autoRenderVideo"`
		ForceRemake       bool              `json:"forceRemake"`
		VideoConfig       *NovelVideoConfig `json:"videoConfig"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	bookID := strings.TrimSpace(req.BookID)
	if bookID == "" {
		return nil, bad("请先选择一本已导入的小说书源")
	}
	meta, err := loadNovelBookMeta(bookID)
	if err != nil {
		return nil, err
	}
	totalSegs := maxInt(1, len(meta.Segments))

	var rawSegs []int
	if len(req.SegmentIndices) > 0 {
		rawSegs = append(rawSegs, req.SegmentIndices...)
	} else if req.SegmentStart != nil {
		s0 := *req.SegmentStart
		s1 := s0
		if req.SegmentEnd != nil && *req.SegmentEnd >= s0 {
			s1 = *req.SegmentEnd
		}
		for idx := s0; idx <= s1; idx++ {
			rawSegs = append(rawSegs, idx)
		}
	} else {
		rawSegs = []int{0}
	}

	seen := map[int]bool{}
	var queue []int
	for _, idx := range rawSegs {
		if idx < 0 || idx >= totalSegs || seen[idx] {
			continue
		}
		seen[idx] = true
		queue = append(queue, idx)
		if len(queue) >= 30 {
			break
		}
	}
	sort.Ints(queue)
	if len(queue) == 0 {
		return nil, bad("请至少选择 1 个有效章节")
	}

	var proj *NovelProject
	if pid := strings.TrimSpace(req.ProjectID); pid != "" {
		proj, _ = s.loadNovelProject(pid)
	}
	if proj == nil {
		proj = s.findNovelProjectByBookOrTitle(bookID, meta.Title)
	}
	if proj == nil {
		proj = &NovelProject{
			Title:        meta.Title,
			BookID:       bookID,
			NarrativePOV: NormalizeNovelPOV(req.NarrativePOV),
			AdaptStyle:   NormalizeNovelAdaptStyle(req.AdaptStyle),
			Vault: NovelBible{
				Title:        meta.Title,
				NarrativePOV: NormalizeNovelPOV(req.NarrativePOV),
			},
		}
	}
	if proj.BookID == "" {
		proj.BookID = bookID
	}
	s.backfillHistoricalVoicesIntoBible(bookID, meta.Title, &proj.Vault)

	chosenStyle := strings.TrimSpace(firstStr(req.Style, proj.Style, proj.Vault.Style))
	if chosenStyle != "" {
		proj.Style = chosenStyle
		proj.Vault.Style = chosenStyle
	}
	pov := NormalizeNovelPOV(firstStr(req.NarrativePOV, proj.NarrativePOV, "first_person"))
	adapt := NormalizeNovelAdaptStyle(firstStr(req.AdaptStyle, proj.AdaptStyle, "viral_hook"))
	proj.NarrativePOV = pov
	proj.AdaptStyle = adapt
	proj.Vault.NarrativePOV = pov

	savedProj, sErr := s.saveNovelProjectDoc(proj)
	if sErr == nil && savedProj != nil {
		proj = savedProj
	}

	// Duplicate-production guard (#398): by default skip already-produced chapters and return
	// their historical canvasId if all requested chapters are already produced (unless forceRemake=true).
	skippedProduced := []int{}
	existingChapters := []producedChapterRef{}
	firstExistingCanvasID := ""
	if !req.ForceRemake {
		producedMap := s.collectProducedChaptersForBook(proj, bookID, meta)
		filteredQueue := make([]int, 0, len(queue))
		for _, segIdx := range queue {
			if ref, already := producedMap[segIdx]; already {
				skippedProduced = append(skippedProduced, segIdx)
				existingChapters = append(existingChapters, ref)
				if firstExistingCanvasID == "" && ref.CanvasID != "" {
					firstExistingCanvasID = ref.CanvasID
				}
			} else {
				filteredQueue = append(filteredQueue, segIdx)
			}
		}
		if len(filteredQueue) == 0 {
			return map[string]any{
				"started":                 false,
				"alreadyProduced":         true,
				"projectId":               proj.ID,
				"existingCanvasId":        firstExistingCanvasID,
				"skippedProducedSegments": skippedProduced,
				"existingChapters":        existingChapters,
				"message":                 "所选章节均已制作过，默认为您加载历史画布（如需重新制作，请勾选「允许重新制作已完成章节」）",
			}, nil
		}
		queue = filteredQueue
	}

	imgModel := strings.TrimSpace(req.ImageModelRef)
	if imgModel == "" {
		imgModel = strings.TrimSpace(settings.Get().DefaultModel)
	}
	if imgModel == "" {
		return nil, bad("请先选择生图模型")
	}
	var preflightStyles, preflightLayouts []string
	if chosenStyle != "" {
		preflightStyles = append(preflightStyles, chosenStyle)
	}
	if ly := strings.TrimSpace(req.Layout); ly != "" {
		preflightLayouts = append(preflightLayouts, ly)
	}
	preflightLayouts = append(preflightLayouts, collectCustomLayoutStrategyLayouts(NormalizeCustomLayoutStrategy(req.CustomLayoutStrategy))...)
	if lockErr := s.preflightLockedResources(r.Context(), preflightStyles, preflightLayouts); lockErr != nil {
		return nil, lockErr
	}
	textModel := strings.TrimSpace(req.AnalyzeModelRef)
	if textModel == "" {
		st := settings.Get()
		textModel = firstStr(strings.TrimSpace(st.SceneModels["canvas"]), strings.TrimSpace(st.DefaultTextModel))
	}
	resMode := strings.TrimSpace(req.Resolution)
	if resMode != "2k" && resMode != "4k" {
		resMode = "1k"
	}
	autoCharRefs := true
	if req.AutoCharacterRefs != nil {
		autoCharRefs = *req.AutoCharacterRefs
	}
	autoVoices := true
	if req.AutoDesignVoices != nil {
		autoVoices = *req.AutoDesignVoices
	}
	vCfg := NormalizeNovelVideoConfig(NovelVideoConfig{})
	if req.VideoConfig != nil {
		vCfg = NormalizeNovelVideoConfig(*req.VideoConfig)
	}

	novelAutopilotMu.Lock()
	if prev := novelAutopilotSessions[proj.ID]; prev != nil && (prev.Status == "running" || prev.Status == "stopping_after_current") {
		novelAutopilotMu.Unlock()
		return nil, bad("本书已有正在运行的多章自动连跑任务，请先暂停或停止后再重新发起")
	}
	runCtx, cancel := context.WithCancel(context.Background())
	sess := &novelAutopilotSession{
		ID:                "nas_" + newShortID(),
		BookID:            bookID,
		ProjectID:         proj.ID,
		CanvasID:          strings.TrimSpace(req.CanvasID),
		BookTitle:         meta.Title,
		Status:            "running",
		Phase:             "analyzing",
		Stage:             fmt.Sprintf("🚀 正在启动多章自动连跑（共 %d 章）…", len(queue)),
		Queue:             queue,
		CurrentSegment:    queue[0],
		CompletedSegments: nil,
		UpdatedAt:         time.Now().UTC().Format(time.RFC3339),
		cancel:            cancel,
	}
	novelAutopilotSessions[proj.ID] = sess
	snap := snapshotAutopilotSessionLocked(sess)
	novelAutopilotMu.Unlock()

	comicGraphicText := true
	if req.ComicGraphicText != nil {
		comicGraphicText = *req.ComicGraphicText
	}
	comicNarr := true
	if req.ComicNarration != nil {
		comicNarr = *req.ComicNarration
	}
	comicBub := true
	if req.ComicBubble != nil {
		comicBub = *req.ComicBubble
	}

	autoRenderVid := true
	if req.AutoRenderVideo != nil {
		autoRenderVid = *req.AutoRenderVideo
	}

	params := autopilotLaunchParams{
		BookID:            bookID,
		ProjectID:         proj.ID,
		CanvasID:          strings.TrimSpace(req.CanvasID),
		DirectorNodeID:    strings.TrimSpace(req.DirectorNodeID),
		Style:                chosenStyle,
		FormatStrategy:       strings.TrimSpace(req.FormatStrategy),
		CustomLayoutStrategy: NormalizeCustomLayoutStrategy(req.CustomLayoutStrategy),
		Layout:               strings.TrimSpace(req.Layout),
		Ratio:             strings.TrimSpace(req.Ratio),
		ComicGraphicText:  comicGraphicText,
		ComicNarration:    comicNarr,
		ComicBubble:       comicBub,
		NarrativePOV:      pov,
		AdaptStyle:        adapt,
		Direction:         strings.TrimSpace(req.Direction),
		AnalyzeModelRef:   textModel,
		ImageModelRef:     imgModel,
		Resolution:        resMode,
		AutoCharacterRefs: autoCharRefs,
		AutoDesignVoices:  autoVoices,
		AutoRenderVideo:   autoRenderVid,
		ForceRemake:       req.ForceRemake,
		VideoConfig:       vCfg,
		Queue:             queue,
	}
	go s.runPerChapterAutopilotCoordinator(runCtx, sess, params)

	return map[string]any{
		"started":                 true,
		"session":                 snap,
		"projectId":               proj.ID,
		"totalChapters":           len(queue),
		"segments":                queue,
		"skippedProducedSegments": skippedProduced,
		"existingChapters":        existingChapters,
	}, nil
}

func (s *Server) deleteDocSafe(kind, id string) {
	id = strings.TrimSpace(id)
	if s.DB == nil || id == "" {
		return
	}
	if doc, err := s.DB.GetDoc(kind, id); err == nil && doc.RemoteID != "" {
		doc.Deleted = true
		doc.Dirty = true
		_ = s.DB.PutDoc(&doc)
	} else {
		_ = s.DB.DeleteDocHard(kind, id)
	}
}

// canvasNovelSeriesDelete deletes duplicate/unwanted episodes, batches, chapter ledger entries,
// and/or duplicate chapter canvases (#366).
func (s *Server) canvasNovelSeriesDelete(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		Scope        string `json:"scope"` // "episode" | "chapter" | "canvas"
		BookID       string `json:"bookId"`
		ProjectID    string `json:"projectId"`
		ChapterID    string `json:"chapterId"`
		SegmentIndex *int   `json:"segmentIndex"`
		BatchID      string `json:"batchId"`
		TopicID      string `json:"topicId"`
		CanvasID     string `json:"canvasId"`
		DeleteCanvas bool   `json:"deleteCanvas"`
		DeleteBatch  *bool  `json:"deleteBatch"`
		DeleteFiles  *bool  `json:"deleteFiles"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if req.SegmentIndex != nil && *req.SegmentIndex < 0 {
		req.SegmentIndex = nil
	}
	delBatch := true
	if req.DeleteBatch != nil {
		delBatch = *req.DeleteBatch
	}
	delFiles := true
	if req.DeleteFiles != nil {
		delFiles = *req.DeleteFiles
	}

	removeTimelineAndVideoFiles := func(bID, tID, fallbackVideoPath, fallbackSubPath string) {
		bID = strings.TrimSpace(bID)
		tID = strings.TrimSpace(tID)
		if bID != "" && tID != "" && s.DB != nil {
			tlDocID := novelVideoTimelineDocID(bID, tID)
			if vd, gErr := s.DB.GetDoc(novelVideoDocKind, tlDocID); gErr == nil {
				var tl NovelVideoTimeline
				if json.Unmarshal(vd.Data, &tl) == nil && delFiles {
					if tl.VideoPath != "" {
						_ = os.Remove(tl.VideoPath)
					}
					if tl.SubtitlePath != "" {
						_ = os.Remove(tl.SubtitlePath)
					}
				}
				_ = s.DB.DeleteDocHard(novelVideoDocKind, tlDocID)
			}
		}
		if delFiles {
			if strings.TrimSpace(fallbackVideoPath) != "" {
				_ = os.Remove(strings.TrimSpace(fallbackVideoPath))
			}
			if strings.TrimSpace(fallbackSubPath) != "" {
				_ = os.Remove(strings.TrimSpace(fallbackSubPath))
			}
		}
	}

	batchEmptied := map[string]bool{}
	bID := strings.TrimSpace(req.BatchID)
	tID := strings.TrimSpace(req.TopicID)

	// 1. Delete single episode or whole batch
	if bID != "" && (req.Scope != "canvas" || delBatch) {
		if s.xhsBatch().isRunning(bID) {
			_, _ = s.xhsBatch().Cancel(bID)
		}
		runner := s.xhsBatch()
		runner.mu.Lock()
		if bDoc, lErr := runner.loadDoc(bID); lErr == nil && bDoc != nil {
			if req.Scope == "episode" && tID != "" {
				var kept []BatchTopicItem
				for _, it := range bDoc.Items {
					if it.ID == tID {
						removeTimelineAndVideoFiles(bID, it.ID, it.VideoPath, it.SubtitlePath)
						continue
					}
					it.Index = len(kept)
					kept = append(kept, it)
				}
				if len(kept) == 0 {
					batchEmptied[bID] = true
				} else {
					bDoc.Items = kept
					_ = runner.saveDocLocked(bDoc)
				}
			} else {
				for _, it := range bDoc.Items {
					removeTimelineAndVideoFiles(bID, it.ID, it.VideoPath, it.SubtitlePath)
				}
				batchEmptied[bID] = true
			}
		}
		runner.mu.Unlock()
		if batchEmptied[bID] {
			s.deleteDocSafe(xhsBatchDocKind, bID)
		}
	}

	// 2. Clean up NovelProject.Chapters entry if chapter scope or emptied batch/deleted canvas
	pid := strings.TrimSpace(req.ProjectID)
	if pid == "" && strings.TrimSpace(req.BookID) != "" {
		if found := s.findNovelProjectByBookOrTitle(req.BookID, ""); found != nil {
			pid = found.ID
		}
	}
	if pid != "" {
		if proj, pErr := s.loadNovelProject(pid); pErr == nil && proj != nil {
			var keptCh []NovelProjectChapter
			changed := false
			for _, ch := range proj.Chapters {
				matchChapterScope := req.Scope == "chapter" && (
					(strings.TrimSpace(req.ChapterID) != "" && ch.ID == strings.TrimSpace(req.ChapterID)) ||
					(req.SegmentIndex != nil && ch.SegmentIndex != nil && *ch.SegmentIndex == *req.SegmentIndex))
				matchEmptiedBatch := ch.BatchID != "" && batchEmptied[ch.BatchID]
				matchCanvasScope := (req.Scope == "canvas" || req.DeleteCanvas) && strings.TrimSpace(req.CanvasID) != "" && ch.CanvasID == strings.TrimSpace(req.CanvasID) && (ch.BatchID == "" || batchEmptied[ch.BatchID])
				if matchChapterScope || matchEmptiedBatch || matchCanvasScope {
					if matchChapterScope && ch.BatchID != "" && !batchEmptied[ch.BatchID] {
						// Also delete the chapter's owned batch & videos when deleting the whole chapter!
						runner := s.xhsBatch()
						runner.mu.Lock()
						if ob, e := runner.loadDoc(ch.BatchID); e == nil && ob != nil {
							for _, it := range ob.Items {
								removeTimelineAndVideoFiles(ch.BatchID, it.ID, it.VideoPath, it.SubtitlePath)
							}
						}
						runner.mu.Unlock()
						s.deleteDocSafe(xhsBatchDocKind, ch.BatchID)
					}
					changed = true
					continue
				}
				keptCh = append(keptCh, ch)
			}
			if changed {
				proj.Chapters = keptCh
				_, _ = s.saveNovelProjectDoc(proj)
			}
		}
	}

	// 3. Delete duplicate canvas doc if requested
	if (req.Scope == "canvas" || req.DeleteCanvas) && strings.TrimSpace(req.CanvasID) != "" {
		cid := strings.TrimSpace(req.CanvasID)
		// If scope == "canvas" and bID was empty, also check if this canvas owned a dedicated batchId and clean it up
		if req.Scope == "canvas" && delBatch && bID == "" && s.DB != nil {
			if cd, cErr := s.DB.GetDoc("canvas", cid); cErr == nil {
				var g struct {
					Nodes []struct {
						BatchID string `json:"batchId"`
					} `json:"nodes"`
				}
				if json.Unmarshal(cd.Data, &g) == nil {
					for _, n := range g.Nodes {
						if nbID := strings.TrimSpace(n.BatchID); nbID != "" {
							runner := s.xhsBatch()
							runner.mu.Lock()
							if ob, e := runner.loadDoc(nbID); e == nil && ob != nil && ob.CanvasID == cid {
								for _, it := range ob.Items {
									removeTimelineAndVideoFiles(nbID, it.ID, it.VideoPath, it.SubtitlePath)
								}
								batchEmptied[nbID] = true
							}
							runner.mu.Unlock()
							if batchEmptied[nbID] {
								s.deleteDocSafe(xhsBatchDocKind, nbID)
							}
						}
					}
				}
			}
		}
		s.deleteDocSafe("canvas", cid)
	}

	return map[string]any{"ok": true}, nil
}

// canvasNovelSeriesRename updates chapter titles (across NovelBook segments, NovelProject ledger,
// XHSBatch episode sourceLabels, and Canvas nodes) and/or episode titles & canvas names (#366).
func (s *Server) canvasNovelSeriesRename(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		BookID          string `json:"bookId"`
		ProjectID       string `json:"projectId"`
		ChapterID       string `json:"chapterId"`
		SegmentIndex    *int   `json:"segmentIndex"`
		OldChapterLabel string `json:"oldChapterLabel"`
		NewChapterTitle string `json:"newChapterTitle"`
		ChapterTitle    string `json:"chapterTitle"`
		BatchID         string `json:"batchId"`
		TopicID         string `json:"topicId"`
		NewEpisodeTitle string `json:"newEpisodeTitle"`
		EpisodeTitle    string `json:"episodeTitle"`
		CanvasID        string `json:"canvasId"`
		NewCanvasName   string `json:"newCanvasName"`
		CanvasName      string `json:"canvasName"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if req.SegmentIndex != nil && *req.SegmentIndex < 0 {
		req.SegmentIndex = nil
	}

	newCh := strings.TrimSpace(firstStr(req.NewChapterTitle, req.ChapterTitle))
	oldCh := strings.TrimSpace(strings.Split(req.OldChapterLabel, "（")[0])
	newEp := strings.TrimSpace(firstStr(req.NewEpisodeTitle, req.EpisodeTitle))
	newCv := strings.TrimSpace(firstStr(req.NewCanvasName, req.CanvasName))
	if newCh == "" && newEp == "" && newCv == "" {
		return nil, bad("请输入新的名称")
	}

	// 1. Update NovelBookMeta segment title on disk
	if newCh != "" && strings.TrimSpace(req.BookID) != "" && req.SegmentIndex != nil {
		bid := strings.TrimSpace(req.BookID)
		dir := novelBookDir(bid)
		if dir != "" {
			if meta, mErr := loadNovelBookMeta(bid); mErr == nil {
				idx := *req.SegmentIndex
				if idx >= 0 && idx < len(meta.Segments) {
					if oldCh == "" {
						oldCh = strings.TrimSpace(meta.Segments[idx].Title)
					}
					meta.Segments[idx].Title = newCh
					if mb, jErr := json.Marshal(meta); jErr == nil {
						_ = os.WriteFile(filepath.Join(dir, "meta.json"), mb, 0o644)
					}
				}
			}
		}
	}

	replaceLabelPrefix := func(lbl string) string {
		raw := strings.TrimSpace(lbl)
		if raw == "" {
			return newCh
		}
		if idx := strings.Index(raw, "（"); idx > 0 {
			return newCh + raw[idx:]
		}
		return newCh
	}

	// 2. Update NovelProject.Chapters
	pid := strings.TrimSpace(req.ProjectID)
	if pid == "" && strings.TrimSpace(req.BookID) != "" {
		if found := s.findNovelProjectByBookOrTitle(req.BookID, ""); found != nil {
			pid = found.ID
		}
	}
	if newCh != "" && pid != "" {
		if proj, pErr := s.loadNovelProject(pid); pErr == nil && proj != nil {
			modified := false
			for i := range proj.Chapters {
				ch := &proj.Chapters[i]
				matched := (strings.TrimSpace(req.ChapterID) != "" && ch.ID == strings.TrimSpace(req.ChapterID)) ||
					(req.SegmentIndex != nil && ch.SegmentIndex != nil && *ch.SegmentIndex == *req.SegmentIndex) ||
					(oldCh != "" && strings.EqualFold(strings.TrimSpace(strings.Split(ch.Title, "（")[0]), oldCh))
				if matched {
					ch.Title = newCh
					if ch.SliceLabel != "" {
						ch.SliceLabel = replaceLabelPrefix(ch.SliceLabel)
					}
					for ei := range ch.Episodes {
						ch.Episodes[ei].SourceLabel = newCh
					}
					modified = true
				}
			}
			if modified {
				_, _ = s.saveNovelProjectDoc(proj)
			}
		}
	}

	// 3. Update XHSBatchDoc (episode title and/or chapter sourceLabel)
	if s.DB != nil && (newCh != "" || newEp != "") {
		if bDocs, err := s.DB.ListDocs(xhsBatchDocKind, false); err == nil {
			runner := s.xhsBatch()
			for _, bd := range bDocs {
				if newCh == "" && bd.ID != strings.TrimSpace(req.BatchID) {
					continue
				}
				runner.mu.Lock()
				bDoc, lErr := runner.loadDoc(bd.ID)
				if lErr == nil && bDoc != nil {
					changed := false
					for i := range bDoc.Items {
						it := &bDoc.Items[i]
						if newEp != "" && bd.ID == strings.TrimSpace(req.BatchID) && it.ID == strings.TrimSpace(req.TopicID) {
							it.Topic = newEp
							changed = true
						}
						if newCh != "" {
							curSrc := strings.TrimSpace(strings.Split(it.SourceLabel, "（")[0])
							if (oldCh != "" && strings.EqualFold(curSrc, oldCh)) ||
								(bd.ID == strings.TrimSpace(req.BatchID) && strings.TrimSpace(req.TopicID) != "" && it.ID == strings.TrimSpace(req.TopicID)) {
								it.SourceLabel = newCh
								changed = true
							}
						}
					}
					if changed {
						_ = runner.saveDocLocked(bDoc)
					}
				}
				runner.mu.Unlock()
			}
		}
	}

	// 4. Update matching Canvas docs (canvas name and/or sliceLabel on nodes)
	if s.DB != nil && (newCv != "" || newCh != "") {
		if cDocs, err := s.DB.ListDocs("canvas", false); err == nil {
			for _, cd := range cDocs {
				isTargetCanvas := strings.TrimSpace(req.CanvasID) != "" && cd.ID == strings.TrimSpace(req.CanvasID)
				if newCh == "" && !isTargetCanvas {
					continue
				}
				var gMap map[string]any
				if json.Unmarshal(cd.Data, &gMap) != nil {
					continue
				}
				docModified := false
				if newCv != "" && isTargetCanvas {
					cd.Name = newCv
					docModified = true
				}
				if newCh != "" {
					if rawNodes, ok := gMap["nodes"].([]any); ok {
						matchedBook := isTargetCanvas
						for _, rn := range rawNodes {
							nm, ok := rn.(map[string]any)
							if !ok {
								continue
							}
							if (strings.TrimSpace(req.BookID) != "" && asString(nm["bookId"]) == strings.TrimSpace(req.BookID)) ||
								(pid != "" && asString(nm["projectId"]) == pid) {
								matchedBook = true
							}
						}
						if matchedBook {
							for _, rn := range rawNodes {
								nm, ok := rn.(map[string]any)
								if !ok {
									continue
								}
								segVal, hasSeg := nm["sliceSegmentStart"].(float64)
								curLbl := strings.TrimSpace(strings.Split(asString(nm["sliceLabel"]), "（")[0])
								if (req.SegmentIndex != nil && hasSeg && int(segVal) == *req.SegmentIndex) ||
									(oldCh != "" && curLbl != "" && strings.EqualFold(curLbl, oldCh)) {
									nm["sliceLabel"] = replaceLabelPrefix(asString(nm["sliceLabel"]))
									docModified = true
								}
							}
							if oldCh != "" && strings.Contains(cd.Name, oldCh) {
								cd.Name = strings.Replace(cd.Name, oldCh, newCh, 1)
								docModified = true
							}
						}
					}
				}
				if docModified {
					if updatedRaw, mErr := json.Marshal(gMap); mErr == nil {
						cd.Data = updatedRaw
						_ = s.DB.PutDoc(&cd)
					}
				}
			}
		}
	}

	return map[string]any{"ok": true, "newChapterTitle": newCh, "newEpisodeTitle": newEp}, nil
}
