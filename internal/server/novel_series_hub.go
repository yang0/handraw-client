package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/yang0/handraw-client/internal/appdir"
	"github.com/yang0/handraw-client/internal/settings"
)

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
	proj, err := s.loadNovelProject(projectID)
	if err != nil || proj == nil {
		return
	}
	seq := segIdx + 1
	if seq <= 0 {
		seq = len(proj.Chapters) + 1
	}
	now := time.Now().UTC().Format(time.RFC3339)
	cleanShort := strings.TrimSpace(shortTitle)
	found := -1
	for i, ch := range proj.Chapters {
		if (segIdx >= 0 && ch.Seq == seq) ||
			(cleanShort != "" && strings.EqualFold(strings.TrimSpace(ch.Title), cleanShort)) ||
			(startRune > 0 && ch.StartRune == startRune) {
			found = i
			break
		}
	}
	if found >= 0 {
		dst := &proj.Chapters[found]
		if cleanShort != "" {
			dst.Title = cleanShort
		}
		if sliceLabel != "" {
			dst.SliceLabel = sliceLabel
		}
		if canvasID != "" && dst.CanvasID == "" {
			dst.CanvasID = canvasID
		}
		if batchID != "" {
			dst.BatchID = batchID
		}
		if epCount > 0 {
			dst.EpisodeCount = epCount
		}
		if startRune > 0 {
			dst.StartRune = startRune
		}
		if endRune > 0 {
			dst.EndRune = endRune
		}
		if dst.Status != "done" && status != "" {
			dst.Status = status
		}
		dst.UpdatedAt = now
	} else {
		proj.Chapters = append(proj.Chapters, NovelProjectChapter{
			ID:           fmt.Sprintf("ch_%d", seq),
			Seq:          seq,
			Title:        firstStr(cleanShort, fmt.Sprintf("第 %d 章", seq)),
			SliceLabel:   sliceLabel,
			StartRune:    startRune,
			EndRune:      endRune,
			CanvasID:     canvasID,
			BatchID:      batchID,
			EpisodeCount: epCount,
			Status:       firstStr(status, "analyzed"),
			UpdatedAt:    now,
		})
	}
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
// for a serialized novel into a single Theater / Series Hub response (#361).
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
		// Match exact book title or "《书名》·第X章" prefix
		if strings.EqualFold(ct, cleanTitle) {
			return true
		}
		base := strings.Trim(strings.TrimSpace(strings.Split(ct, "·")[0]), "《》 ")
		return base != "" && strings.EqualFold(base, cleanTitle)
	}

	// 1. Collect matching canvas docs (chapter -> canvasId mapping)
	canvasTitleMap := map[string]string{} // canvasId -> name
	segToCanvasID := map[int]string{}
	if s.DB != nil {
		if cDocs, err := s.DB.ListDocs("canvas", false); err == nil {
			for _, cd := range cDocs {
				var raw struct {
					Nodes []struct {
						Type              string `json:"type"`
						BookID            string `json:"bookId"`
						ProjectID         string `json:"projectId"`
						NovelTitle        string `json:"novelTitle"`
						ChapterSeq        int    `json:"chapterSeq"`
						SliceSegmentStart *int   `json:"sliceSegmentStart"`
					} `json:"nodes"`
				}
				if json.Unmarshal(cd.Data, &raw) != nil {
					continue
				}
				matched := isSameNovel(cd.Name)
				segIdx := -1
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
				}
				if matched {
					canvasTitleMap[cd.ID] = cd.Name
					if segIdx >= 0 && segToCanvasID[segIdx] == "" {
						segToCanvasID[segIdx] = cd.ID
					}
				}
			}
		}
	}

	// 2. Load video timelines map (batchId::topicId -> NovelVideoTimeline) for accurate video paths/durations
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

	// Helper to map an episode's sourceLabel to a book segment index (0-based)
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

	// 3. Collect all matching XHSBatch docs (novel_promo)
	var episodes []seriesOverviewEpisode
	var activeAutopilot map[string]any
	segAdapted := map[int]bool{}
	segHasVideo := map[int]bool{}
	segEpCount := map[int]int{}
	adaptedChapterLabels := map[string]bool{}

	if s.DB != nil {
		if bDocs, err := s.DB.ListDocs(xhsBatchDocKind, false); err == nil {
			// Sort oldest->newest by CreatedAt so episodes follow chronological creation order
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
				if isRunning || strings.HasPrefix(b.Status, "paused") || (b.NovelAutopilot != nil && b.NovelAutopilot.UseSegmentQueue && !b.NovelAutopilot.BookExhausted) {
					remCh := 0
					doneCh := 0
					if b.NovelAutopilot != nil {
						remCh = len(b.NovelAutopilot.SegmentQueue)
						doneCh = len(b.NovelAutopilot.CompletedSegments)
					}
					activeAutopilot = map[string]any{
						"batchId":           b.ID,
						"status":            effBatchStatus,
						"running":           isRunning,
						"autopilotStage":    b.AutopilotStage,
						"pauseReason":       b.PauseReason,
						"remainingChapters": remCh,
						"completedChapters": doneCh,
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
			if ch.CanvasID != "" && ch.Seq > 0 && segToCanvasID[ch.Seq-1] == "" {
				segToCanvasID[ch.Seq-1] = ch.CanvasID
			}
			if ch.Title != "" {
				adaptedChapterLabels[strings.ToLower(strings.TrimSpace(strings.Split(ch.Title, "（")[0]))] = true
			}
			if idx := matchSegmentIdx(firstStr(ch.SliceLabel, ch.Title)); idx >= 0 {
				segAdapted[idx] = true
			}
		}
	}

	// Sort episodes cleanly by SegmentIndex (when known) then chronological order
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
			segItems = append(segItems, map[string]any{
				"index":        i,
				"title":        sg.Title,
				"runeCount":    sg.RuneCount,
				"adapted":      segAdapted[i],
				"hasVideo":     segHasVideo[i],
				"episodeCount": segEpCount[i],
				"canvasId":     segToCanvasID[i],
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
			"chapters":       proj.Chapters,
		}
	}

	return map[string]any{
		"title":           firstStr(cleanTitle, "小说漫剧"),
		"bookId":          bookID,
		"projectId":       func() string { if proj != nil { return proj.ID }; return "" }(),
		"book":            bookOut,
		"project":         projOut,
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

// canvasNovelAutopilotStart launches an unattended multi-chapter AI full-autopilot pipeline (#362):
// slices each selected chapter in order -> AI analyzes episodes & Bible -> optionally generates
// anchor casting sheets for new core characters -> auto-assigns distinct voices for unvoiced characters ->
// plans & renders all comic slides -> synthesizes multi-role TTS + AI BGM/SFX + 60fps MP4 videos.
func (s *Server) canvasNovelAutopilotStart(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		BookID            string            `json:"bookId"`
		ProjectID         string            `json:"projectId"`
		CanvasID          string            `json:"canvasId"`
		DirectorNodeID    string            `json:"directorNodeId"`
		BatchID           string            `json:"batchId"`
		SegmentIndices    []int             `json:"segmentIndices"`
		SegmentStart      *int              `json:"segmentStart"`
		SegmentEnd        *int              `json:"segmentEnd"`
		Style             string            `json:"style"`
		FormatStrategy    string            `json:"formatStrategy"`
		Layout            string            `json:"layout"`
		Ratio             string            `json:"ratio"`
		NarrativePOV      string            `json:"narrativePov"`
		AdaptStyle        string            `json:"adaptStyle"`
		Direction         string            `json:"direction"`
		AnalyzeModelRef   string            `json:"analyzeModelRef"`
		ImageModelRef     string            `json:"imageModelRef"`
		Resolution        string            `json:"resolution"`
		AutoCharacterRefs *bool             `json:"autoCharacterRefs"`
		AutoDesignVoices  *bool             `json:"autoDesignVoices"`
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

	// Build clean deduplicated sorted chapter queue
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

	// Ensure NovelProject exists & backfill all historical voices/locked refs (#355, #362)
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

	autoCharRefs := true
	if req.AutoCharacterRefs != nil {
		autoCharRefs = *req.AutoCharacterRefs
	}
	autoVoices := true
	if req.AutoDesignVoices != nil {
		autoVoices = *req.AutoDesignVoices
	}

	imgModel := strings.TrimSpace(req.ImageModelRef)
	if imgModel == "" {
		imgModel = strings.TrimSpace(settings.Get().DefaultModel)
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

	narTrue := true
	bubTrue := true
	vCfg := NormalizeNovelVideoConfig(NovelVideoConfig{})
	if req.VideoConfig != nil {
		vCfg = NormalizeNovelVideoConfig(*req.VideoConfig)
	}

	batchID := strings.TrimSpace(req.BatchID)
	if batchID == "" {
		batchID = "xb_" + newShortID()
	}
	vaultCopy := proj.Vault
	batchDoc := XHSBatchDoc{
		ID:              batchID,
		Title:           fmt.Sprintf("《%s》多章全自动漫剧 (%d章)", meta.Title, len(queue)),
		WorkflowKind:    WorkflowKindNovelPromo,
		FormatStrategy:  firstStr(strings.TrimSpace(req.FormatStrategy), "hybrid_promo"),
		NovelBible:      &vaultCopy,
		CanvasID:        strings.TrimSpace(req.CanvasID),
		NodeID:          firstStr(strings.TrimSpace(req.DirectorNodeID), "novel_dir1"),
		GateMode:        GateAuto,
		StyleStrategy:   StyleStrategySingle,
		OnError:         OnErrorSkip,
		AutoRenderVideo: true,
		VideoConfig:     &vCfg,
		VisualConfig: BatchVisualConfig{
			ModelRef:       imgModel,
			Resolution:     resMode,
			Style1:         chosenStyle,
			Layout:         firstStr(strings.TrimSpace(req.Layout), "SB-002"),
			Ratio:          firstStr(strings.TrimSpace(req.Ratio), "3:4"),
			ComicNarration: &narTrue,
			ComicBubble:    &bubTrue,
			IPRefMode:      "auto",
		},
		CopyConfig: BatchCopyConfig{
			Platform: "xiaohongshu",
			Tone:     "沉稳悬疑说书感",
			ModelRef: textModel,
		},
		NovelAutopilot: &NovelAutopilotConfig{
			Enabled:               true,
			BookID:                bookID,
			ProjectID:             proj.ID,
			UseSegmentQueue:       true,
			SegmentQueue:          queue,
			CompletedSegments:     nil,
			SplitMode:             "episodes",
			EpisodeCountAuto:      true,
			ImageCountAuto:        true,
			NarrativePOV:          pov,
			AdaptStyle:            adapt,
			Direction:             strings.TrimSpace(req.Direction),
			AnalyzeModelRef:       textModel,
			AutoCoreCharacterRefs: autoCharRefs,
			AutoDesignVoices:      autoVoices,
			AssetImageModelRef:    imgModel,
			AssetResolution:       resMode,
			BookExhausted:         false,
		},
		Items: nil,
	}

	started, startErr := s.xhsBatch().Start(batchDoc)
	if startErr != nil {
		return nil, startErr
	}

	// Bind batchId & projectId onto the canvas doc immediately if canvasId was supplied
	if cid := strings.TrimSpace(req.CanvasID); cid != "" && s.DB != nil {
		if cDoc, gErr := s.DB.GetDoc("canvas", cid); gErr == nil && !cDoc.Deleted {
			var gMap map[string]any
			if json.Unmarshal(cDoc.Data, &gMap) == nil {
				if rawNodes, ok := gMap["nodes"].([]any); ok {
					for _, rn := range rawNodes {
						nm, ok := rn.(map[string]any)
						if !ok {
							continue
						}
						switch asString(nm["type"]) {
						case "novel_book", "novel_source", "novel_bible":
							nm["projectId"] = proj.ID
							if chosenStyle != "" && asString(nm["type"]) == "novel_bible" {
								nm["style"] = chosenStyle
							}
						case "novel_director":
							nm["batchId"] = started.ID
							nm["autoRenderVideo"] = true
							nm["gateMode"] = GateAuto
							if chosenStyle != "" {
								nm["style1"] = chosenStyle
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
			}
		}
	}

	return map[string]any{
		"batch":         s.xhsBatch().summaryView(started),
		"batchId":       started.ID,
		"projectId":     proj.ID,
		"totalChapters": len(queue),
		"segments":      queue,
	}, nil
}
