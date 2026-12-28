package server

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/yang0/handraw-client/internal/store"
)

type scriptMediaOptions struct {
	Narrator       string  `json:"narrator"` // auto, custom, character:<id>, voice:<speaker>
	NarratorPrompt string  `json:"narratorPrompt,omitempty"`
	Speed          float64 `json:"speed"`
	ImageSignature string  `json:"imageSignature,omitempty"`
}

type scriptCastMember struct {
	AuditionPath string `json:"auditionPath,omitempty"`
	AuditionText string `json:"auditionText,omitempty"`
	auditionID   string
	ID           string `json:"id"`
	Name         string `json:"name"`
	Voice        string `json:"voice"`
	Sample       string `json:"sample,omitempty"`
	Prompt       string `json:"prompt,omitempty"`
	Actor        string `json:"actor,omitempty"`
}

// A description without a speaker ID is a custom Ark voice. Older projects
// can carry both a speaker ID and notes about it; keep their explicit ID.
func customScriptVoices(bible *NovelBible) map[string]scriptCastMember {
	voices := map[string]scriptCastMember{}
	if bible == nil {
		return voices
	}
	for _, ch := range bible.Characters {
		if prompt := ch.EffectiveVoicePrompt(); prompt != "" && ch.EffectiveVoiceID() == "" && ch.ID != "" {
			voices[ch.ID] = scriptCastMember{Actor: ch.Name, Prompt: prompt}
		}
	}
	// Empty key represents the narrator, including unassigned dialogue.
	if bible.NarratorMode == "character" {
		bound, _, _, _, _ := resolveEffectiveNarratorAndCast(NovelVideoConfig{}, bible)
		if bound != nil {
			voices[""] = voices[bound.ID]
		}
	} else if bible.NarratorVoiceID == "" && strings.TrimSpace(bible.NarratorVoicePrompt) != "" {
		voices[""] = scriptCastMember{Prompt: strings.TrimSpace(bible.NarratorVoicePrompt)}
	}
	return voices
}

// Only borrow voice fields. Never replace the chapter's chosen looks, refs or script.
func scriptCast(bible *NovelBible, kit *AssetKit) *NovelBible {
	out := &NovelBible{}
	if bible != nil {
		*out = *bible
		out.Characters = append([]NovelCharacter(nil), bible.Characters...)
	}
	for i := range out.Characters {
		ch := &out.Characters[i]
		ch.Looks = append([]NovelCharacterLook(nil), ch.Looks...)
		if kit != nil {
			for _, c := range kit.Characters {
				if ch.ID == "" || ch.ID != c.ID {
					continue
				}
				ch.VoiceID, ch.VoicePrompt, ch.AuditionLine = c.VoiceID, c.VoicePrompt, c.AuditionLine
				for j := range ch.Looks {
					for _, l := range c.Looks {
						if l.ID != "" && ch.Looks[j].ID == l.ID {
							ch.Looks[j].VoiceID, ch.Looks[j].VoicePrompt, ch.Looks[j].AuditionLine = l.VoiceID, l.VoicePrompt, l.AuditionLine
							break
						}
					}
				}
				break
			}
		}
		// A look-specific description and a shared Speaker ID are different
		// engines. Select the entire look binding before resolving narration.
		if l := ch.ActiveLook(); l != nil && (l.VoiceID != "" || l.VoicePrompt != "") {
			ch.VoiceID, ch.VoicePrompt = l.VoiceID, l.VoicePrompt
		}
	}
	return out
}

func scriptTimeline(b *XHSBatchDoc, it BatchTopicItem, bible *NovelBible, opt scriptMediaOptions) (*NovelVideoTimeline, []scriptCastMember, int, error) {
	count := len(it.PlanSlides)
	if count == 0 {
		return nil, nil, 0, bad("请先规划本章分镜，配音时可以暂不出图")
	}
	if bible == nil {
		bible = &NovelBible{}
	}
	script := parseNovelScript(it.SourceExcerpt, count)
	byName := map[string]string{}
	byLowerName := map[string]string{}
	byID := map[string]NovelCharacter{}
	assigned := map[string]string{}
	for _, ch := range bible.Characters {
		byID[ch.ID] = ch
		for _, alias := range ch.Aliases {
			if a := strings.TrimSpace(alias); a != "" {
				byName[a] = ch.ID
				byLowerName[strings.ToLower(a)] = ch.ID
			}
		}
		if id := ch.EffectiveVoiceID(); id != "" {
			assigned[ch.ID] = id
		}
	}
	for _, ch := range bible.Characters {
		if nm := strings.TrimSpace(ch.Name); nm != "" {
			byName[nm] = ch.ID
			byLowerName[strings.ToLower(nm)] = ch.ID
		}
	}
	resolveSpeakerID := func(id, name string) string {
		if cid := strings.TrimSpace(id); cid != "" {
			if _, ok := byID[cid]; ok {
				return cid
			}
		}
		nm := strings.TrimSpace(name)
		if nm == "" {
			return ""
		}
		if cid := byName[nm]; cid != "" {
			return cid
		}
		return byLowerName[strings.ToLower(nm)]
	}
	narr := opt.Narrator
	if narr == "" {
		narr = "auto"
		opt.Narrator = narr
	}
	if opt.Speed == 0 {
		opt.Speed = 1.05
	}
	if opt.Speed < 0.8 || opt.Speed > 1.4 {
		return nil, nil, 0, bad("请重新选择语速")
	}
	opt.NarratorPrompt = strings.TrimSpace(opt.NarratorPrompt)
	if len([]rune(opt.NarratorPrompt)) > 500 {
		return nil, nil, 0, bad("旁白声音描述最多 500 字")
	}
	if narr == "custom" {
		if opt.NarratorPrompt == "" {
			return nil, nil, 0, bad("请先填写旁白声音描述")
		}
		bible.NarratorMode, bible.NarratorCharacterID = "custom", ""
		bible.NarratorVoiceID, bible.NarratorVoicePrompt = "", opt.NarratorPrompt
	} else if narr == "auto" {
		if bible.NarratorMode != "character" && bible.NarratorVoiceID == "" && bible.NarratorVoicePrompt == "" {
			for _, line := range strings.Split(it.SourceExcerpt, "\n") {
				trimmed := strings.TrimSpace(line)
				if m := scriptLead.FindStringSubmatch(trimmed); m != nil {
					if cid := resolveSpeakerID("", m[1]); cid != "" {
						bible.NarratorMode, bible.NarratorCharacterID = "character", cid
						break
					}
				}
				if strings.HasPrefix(trimmed, "人物：") || strings.HasPrefix(trimmed, "人物:") {
					rest := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(trimmed, "人物："), "人物:"))
					if l := detectScriptLeadFromCastLine(rest); l != "" {
						if cid := resolveSpeakerID("", l); cid != "" {
							bible.NarratorMode, bible.NarratorCharacterID = "character", cid
							break
						}
					}
				}
			}
		}
	} else if id, ok := strings.CutPrefix(narr, "character:"); ok {
		if _, found := byID[id]; !found {
			return nil, nil, 0, bad("旁白角色已变更，请重新选择")
		}
		bible.NarratorMode, bible.NarratorCharacterID = "character", id
	} else if id, ok := strings.CutPrefix(narr, "voice:"); ok && id != "" {
		bible.NarratorMode, bible.NarratorVoiceID, bible.NarratorVoicePrompt = "custom", id, ""
	} else {
		return nil, nil, 0, bad("请选择旁白音色")
	}
	// Direct script-media synthesis should sound like the normal comic-video flow.
	// Keep an explicit batch configuration, while new/legacy batches without one
	// get the audible BGM, SFX and atmosphere defaults.
	cfgInput := NovelVideoConfig{
		AudioEngine:      "seed_tts_2_0",
		DialogueEnabled:  true,
		SFXEnabled:       true,
		NarratorSpeed:    opt.Speed,
		BGMMood:          "auto",
		AtmosphereMode:   "auto",
		PresentationMode: "page_spotlight",
		FPS:              30,
	}
	if b != nil && b.VideoConfig != nil {
		cfgInput = *b.VideoConfig
	}
	cfgInput.DialogueEnabled = true
	cfgInput.NarratorSpeed = opt.Speed
	cfg := NormalizeNovelVideoConfig(cfgInput)
	bound, _, narrID, _, _ := resolveEffectiveNarratorAndCast(cfg, bible)
	cast := []scriptCastMember{{Name: "旁白", Voice: seedTTSSpeaker(narrID)}}
	custom := customScriptVoices(bible)
	slots := map[string]int{}
	for i := range bible.Characters {
		ch := &bible.Characters[i]
		if ch.EffectiveVoiceID() == "" && custom[ch.ID].Prompt == "" {
			ch.VoiceID = resolveCharacterVoice(*ch, narrID, assigned)
		}
		if bound != nil && ch.ID == bound.ID {
			cast[0].Name = "旁白 · " + ch.Name
			cast[0].auditionID = ch.ID
			cast[0].Voice = seedTTSSpeaker(ch.EffectiveVoiceID())
		}
		slots[ch.ID] = len(cast)
		cast = append(cast, scriptCastMember{auditionID: ch.ID, ID: ch.ID, Name: ch.Name, Voice: seedTTSSpeaker(ch.EffectiveVoiceID())})
	}
	for i := range cast {
		c := &cast[i]
		if v := custom[c.ID]; v.Prompt != "" {
			c.Voice, c.Prompt, c.Actor = "", v.Prompt, v.Actor
		}
	}
	tl := &NovelVideoTimeline{BatchID: b.ID, TopicID: it.ID, Title: it.Topic, Config: cfg, ScriptMedia: &opt}
	n := 0
	if script.IsStructured() {
		for i, cues := range script.pages {
			sl := it.PlanSlides[i]
			sh := NovelVideoShot{
				Index:         i,
				SlideIndex:    i,
				Role:          sl.Role,
				VisualKind:    sl.VisualKind,
				Layout:        firstStr(sl.Layout, b.VisualConfig.Layout),
				Atmosphere:    inferShotAtmosphere(cfg.AtmosphereMode, slideUnifiedTheme(sl), i),
				SpotlightMode: cfg.SpotlightMode,
			}
			for _, cue := range cues {
				if cue.kind == "音效字" {
					if sfx := strings.TrimSpace(cue.text); sfx != "" {
						sh.OnScreenSFX = append(sh.OnScreenSFX, sfx)
					}
					continue
				}
				if cue.kind != "旁白框" && cue.kind != "心声" && cue.kind != "对白气泡" && cue.kind != "画外音" {
					continue
				}
				text := strings.TrimSpace(cue.text)
				if text == "" {
					continue
				}
				bt := NovelAudioBeat{ID: fmt.Sprintf("script_%d_%d", i, len(sh.Beats)), Text: text, SpeakerRole: "narrator", Speed: opt.Speed, PauseAfterSec: 0.28}
				slot := 0
				if (cue.kind == "对白气泡" || cue.kind == "画外音" || cue.kind == "心声") && cue.speaker != "" {
					if id := resolveSpeakerID("", cue.speaker); id != "" {
						bt.SpeakerRole, bt.CharacterID, bt.CharacterName = "character", id, byID[id].Name
						slot = slots[id]
					} else {
						// Uncast speech/inner-monologue uses the narrator without reading out its speaker label.
						bt.CharacterName = cue.speaker
					}
				}
				if cast[slot].Sample == "" {
					cast[slot].Sample = firstNRunes(text, 60)
				}
				sh.Beats = append(sh.Beats, bt)
				n++
			}
			tl.Shots = append(tl.Shots, sh)
		}
		if n == 0 {
			return nil, nil, 0, bad("未找到旁白或对白，请用带有口播标记的改写稿重新规划分镜")
		}
	} else {
		// Prose chapters have no structured script markers. Deterministically derive
		// per-slide beats from PlanSlides (OnScreenDialogues + slide Theme) so
		// inspect/configure stay zero-LLM-cost and signature-consistent with audio/video.
		for i, sl := range it.PlanSlides {
			sh := NovelVideoShot{
				Index:         i,
				SlideIndex:    i,
				Role:          sl.Role,
				VisualKind:    sl.VisualKind,
				Layout:        firstStr(sl.Layout, b.VisualConfig.Layout),
				Atmosphere:    inferShotAtmosphere(cfg.AtmosphereMode, slideUnifiedTheme(sl), i),
				SpotlightMode: cfg.SpotlightMode,
				OnScreenSFX:   append([]string(nil), sl.OnScreenSFX...),
			}
			beats := buildProseScriptSlideBeats(sl, i, count, it, bible, byID, resolveSpeakerID, opt.Speed)
			for _, bt := range beats {
				text := strings.TrimSpace(bt.Text)
				if text == "" {
					continue
				}
				bt.Text = text
				bt.ID = fmt.Sprintf("script_%d_%d", i, len(sh.Beats))
				bt.Speed = opt.Speed
				slot := 0
				if bt.SpeakerRole == "character" {
					if cid := resolveSpeakerID(bt.CharacterID, bt.CharacterName); cid != "" {
						bt.CharacterID = cid
						bt.CharacterName = byID[cid].Name
						slot = slots[cid]
					} else {
						bt.SpeakerRole = "narrator"
						bt.CharacterID = ""
					}
				}
				if cast[slot].Sample == "" {
					cast[slot].Sample = firstNRunes(text, 60)
				}
				sh.Beats = append(sh.Beats, bt)
				n++
			}
			tl.Shots = append(tl.Shots, sh)
		}
		if n == 0 {
			return nil, nil, 0, bad("请先规划本章分镜，配音时可以暂不出图")
		}
	}
	applyBibleVoicesToTimeline(tl, bible)
	return tl, cast, n, nil
}

// buildProseScriptSlideBeats deterministically derives spoken beats for a prose
// chapter slide from its planned Theme and OnScreenDialogues without map-order
// non-determinism or LLM calls.
func buildProseScriptSlideBeats(
	sl BatchSlidePlan,
	idx, total int,
	it BatchTopicItem,
	bible *NovelBible,
	byID map[string]NovelCharacter,
	resolveSpeakerID func(id, name string) string,
	speed float64,
) []NovelAudioBeat {
	raw := stripMetaPromptsFromSlideTheme(firstStr(slideUnifiedTheme(sl), sl.Title))
	if raw == "" && len(sl.OnScreenDialogues) == 0 {
		if idx == 0 && strings.TrimSpace(it.OpeningHook) != "" {
			raw = strings.TrimSpace(it.OpeningHook)
		} else if idx == total-1 && strings.TrimSpace(it.Cliffhanger) != "" {
			raw = strings.TrimSpace(it.Cliffhanger)
		}
	}
	var beats []NovelAudioBeat
	if raw != "" {
		lines := strings.FieldsFunc(raw, func(r rune) bool { return r == '\n' || r == '｜' || r == '|' })
		storyLine := ""
		for _, ln := range lines {
			t := strings.TrimSpace(ln)
			if t == "" || strings.HasPrefix(t, "构图") || strings.HasPrefix(t, "光影") || strings.HasPrefix(t, "景别") {
				continue
			}
			storyLine = t
			break
		}
		if storyLine == "" {
			storyLine = firstNRunes(raw, 42)
		}
		isFastHook := idx < 3 && (total <= 3 || idx < total-1)
		pause := 0.30
		if isFastHook {
			pause = 0.24
		} else if idx == total-1 {
			pause = 0.55
		}
		matchedQuote := false
		if m := reQuotedDialogue.FindStringSubmatchIndex(storyLine); len(m) == 4 {
			before := strings.TrimSpace(storyLine[:m[0]])
			quote := strings.TrimSpace(storyLine[m[2]:m[3]])
			// Deterministically pick the character mentioned closest to the quote.
			var speaker *NovelCharacter
			bestPos := -1
			if bible != nil {
				for ci := range bible.Characters {
					ch := bible.Characters[ci]
					candidates := append([]string{ch.Name}, ch.Aliases...)
					for _, cand := range candidates {
						cand = strings.TrimSpace(cand)
						if cand == "" {
							continue
						}
						if pos := strings.LastIndex(before, cand); pos > bestPos {
							bestPos = pos
							cp := ch
							speaker = &cp
						}
					}
				}
			}
			if speaker == nil && len(sl.CharacterIDs) > 0 {
				if ch, ok := byID[sl.CharacterIDs[0]]; ok {
					speaker = &ch
				}
			}
			if speaker != nil && quote != "" {
				matchedQuote = true
				cleanBefore := strings.TrimRight(before, "：:，, ")
				if utf8.RuneCountInString(cleanBefore) >= 4 {
					maxR := 16
					if isFastHook {
						maxR = 14
					}
					beats = append(beats, NovelAudioBeat{
						SpeakerRole:   "narrator",
						Text:          compactClauseRunes(cleanBefore, 8, maxR),
						Speed:         speed,
						PauseAfterSec: 0.22,
					})
				}
				beats = append(beats, NovelAudioBeat{
					SpeakerRole:   "character",
					CharacterID:   speaker.ID,
					CharacterName: speaker.Name,
					Text:          quote,
					Speed:         speed,
					PauseAfterSec: pause,
				})
			}
		}
		if !matchedQuote && storyLine != "" {
			minR, maxR := 18, 28
			if isFastHook {
				minR, maxR = 12, 19
			}
			beats = append(beats, NovelAudioBeat{
				SpeakerRole:   "narrator",
				Text:          compactClauseRunes(storyLine, minR, maxR),
				Speed:         speed,
				PauseAfterSec: pause,
			})
		}
	}
	for _, dlg := range sl.OnScreenDialogues {
		line := strings.TrimSpace(dlg.Line)
		normLine := normalizeComparableSpeech(line)
		if normLine == "" {
			continue
		}
		cid := resolveSpeakerID(dlg.CharacterID, dlg.CharacterName)
		cname := strings.TrimSpace(dlg.CharacterName)
		if cid != "" {
			cname = byID[cid].Name
		}
		matchedIdx := -1
		for bi := range beats {
			nb := normalizeComparableSpeech(beats[bi].Text)
			if nb != "" && (strings.Contains(nb, normLine) || (utf8.RuneCountInString(nb) >= 4 && strings.Contains(normLine, nb))) {
				matchedIdx = bi
				break
			}
		}
		if matchedIdx >= 0 {
			if beats[matchedIdx].SpeakerRole != "character" && (cid != "" || cname != "") {
				nb := normalizeComparableSpeech(beats[matchedIdx].Text)
				if utf8.RuneCountInString(nb) <= utf8.RuneCountInString(normLine)+6 {
					beats[matchedIdx].SpeakerRole = "character"
					beats[matchedIdx].CharacterID = cid
					beats[matchedIdx].CharacterName = cname
				}
			}
			continue
		}
		role := "narrator"
		if cid != "" {
			role = "character"
		}
		beats = append(beats, NovelAudioBeat{
			SpeakerRole:   role,
			CharacterID:   cid,
			CharacterName: cname,
			Text:          line,
			Speed:         speed,
			PauseAfterSec: 0.28,
		})
	}
	return beats
}

var scriptMediaRunning sync.Map

func (s *Server) canvasScriptMedia(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		BatchID, TopicID, KitID, Action, Signature string
		MediaKey                                   string
		Rate                                       float64
		Options                                    *scriptMediaOptions
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	checkOnly := req.Action == "inspect" || req.Action == "configure"
	if !checkOnly && req.Action != "audio" && req.Action != "video" && req.Action != "retime" {
		return nil, bad("请选择合成音频或视频")
	}
	if !checkOnly {
		ctx, finish, err := s.beginVideoTask(r.Context(), req.BatchID, req.TopicID, "正在准备音视频")
		if err != nil {
			return nil, err
		}
		defer finish()
		r = r.WithContext(ctx)
	}
	key := novelVideoTimelineDocID(req.BatchID, req.TopicID)
	if req.Action != "inspect" {
		if _, busy := scriptMediaRunning.LoadOrStore(key, true); busy {
			return nil, bad("本章正在合成，请稍候")
		}
		defer scriptMediaRunning.Delete(key)
	}
	runner := s.xhsBatch()
	b, err := runner.loadDoc(req.BatchID)
	if err != nil || b.WorkflowKind != WorkflowKindNovelPromo {
		return nil, bad("未找到漫画分镜，请返回导演台重新打开")
	}
	idx := -1
	for i, it := range b.Items {
		if it.ID == req.TopicID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return nil, bad("未找到本集分镜")
	}
	it := b.Items[idx]
	var kit *AssetKit
	if req.KitID != "" {
		s.assetKitMu.Lock()
		kit, err = s.loadAssetKitDocUnlocked(req.KitID)
		s.assetKitMu.Unlock()
		if err != nil && err != store.ErrNotFound {
			return nil, err
		}
	}
	bible := scriptCast(b.NovelBible, kit)
	old, _ := s.loadNovelVideoTimeline(b.ID, it.ID)
	var opt scriptMediaOptions
	settingsKey := "comic_narrator:" + key
	if req.Options != nil {
		opt = *req.Options
	} else if s.DB.GetKV(settingsKey, &opt) != nil && old != nil && old.ScriptMedia != nil {
		opt = *old.ScriptMedia
	}
	// A removed character should not prevent opening the selector to pick another.
	if id, bound := strings.CutPrefix(opt.Narrator, "character:"); bound && req.Action == "inspect" && req.Options == nil {
		opt.Narrator = "auto"
		for _, ch := range bible.Characters {
			if ch.ID == id {
				opt.Narrator = "character:" + id
				break
			}
		}
	}
	opt.ImageSignature = ""
	tl, cast, n, err := scriptTimeline(b, it, bible, opt)
	if err != nil {
		return nil, err
	}
	// Reattach a previously designed score/Foley plan when the underlying script
	// is unchanged. This keeps inspect, retime and retry actions on one signature
	// without copying sound direction onto a changed manuscript.
	baseSig := computeTimelineAudioSignature(tl, bible)
	if old != nil && old.ScriptMedia != nil && len(old.Shots) == len(tl.Shots) {
		oldBase := *old
		oldBase.ScoreDirection = ""
		oldBase.Shots = append([]NovelVideoShot(nil), old.Shots...)
		for i := range oldBase.Shots {
			oldBase.Shots[i].SceneFoley = ""
		}
		if computeTimelineAudioSignature(&oldBase, bible) == baseSig {
			tl.ScoreDirection = old.ScoreDirection
			for i := range tl.Shots {
				tl.Shots[i].SceneFoley = old.Shots[i].SceneFoley
			}
		}
	}
	// Validate the user's inspection snapshot before adding fresh audio direction.
	// The design step changes the signature by design, so it runs after this check.
	sig := computeTimelineAudioSignature(tl, bible)
	if !checkOnly && req.Signature != sig {
		return nil, bad("台词或音色已变更，请重新打开核对后合成")
	}
	if req.Action == "configure" {
		if err := s.DB.SetKV(settingsKey, tl.ScriptMedia); err != nil {
			return nil, err
		}
	}
	ready := s.collectReadySlidesForVideo(b, it)
	images := map[int]string{}
	hash := sha256.New()
	for _, sw := range ready {
		if sw.SlideIndex >= len(tl.Shots) {
			continue
		}
		info, e := os.Stat(sw.ImagePath)
		if e != nil {
			continue
		}
		images[sw.SlideIndex] = sw.ImagePath
		fmt.Fprintf(hash, "%d|%s|%d|%d\n", sw.SlideIndex, sw.ImagePath, info.Size(), info.ModTime().UnixNano())
	}
	imageSig := fmt.Sprintf("%x", hash.Sum(nil))
	if req.Action == "video" && len(images) != len(tl.Shots) {
		return nil, bad("还有分镜未出图，请先补齐图片")
	}
	// The compact "配音与成片" entry point used to skip the audio director.
	// Design the score arc and per-shot Foley immediately before synthesis, while
	// keeping inspect/configure free of model calls and billable work.
	if req.Action == "audio" || req.Action == "video" {
		s.enrichTimelineAudioDirection(r.Context(), tl, bible, false)
		if r.Context().Err() != nil {
			return nil, bad("合成已停止")
		}
		sig = computeTimelineAudioSignature(tl, bible)
	}
	validFile := func(path string) bool {
		st, e := os.Stat(path)
		return e == nil && st.Mode().IsRegular() && st.Size() > 256
	}
	if old != nil && old.ScriptMedia != nil && old.AudioSignature == sig && len(old.Shots) == len(tl.Shots) && validFile(old.MasterAudioPath) {
		tl.MasterAudioPath, tl.AudioSignature, tl.TotalDurationMs, tl.Subtitles = old.MasterAudioPath, sig, old.TotalDurationMs, old.Subtitles
		tl.Status = "tts_ready"
		for i := range tl.Shots {
			sh, prev := &tl.Shots[i], old.Shots[i]
			sh.StartMs, sh.EndMs, sh.DurationMs, sh.Beats = prev.StartMs, prev.EndMs, prev.DurationMs, prev.Beats
		}
		if old.ScriptMedia.ImageSignature == imageSig && validFile(old.VideoPath) {
			tl.VideoPath = old.VideoPath
			tl.ScriptMedia.ImageSignature = imageSig
		}
	}
	if req.Action == "video" {
		if len(images) != len(tl.Shots) {
			return nil, bad("还有分镜未出图，请先补齐图片")
		}
		prev := ""
		for i := range tl.Shots {
			sh := &tl.Shots[i]
			sh.ImagePath = images[i]
			img, e := loadSlideRGBA(sh.ImagePath)
			if e != nil {
				return nil, bad(fmt.Sprintf("第 %d 页图片无法读取，请检查后再合成", i+1))
			}
			sh.CameraPreset, sh.PanelCount, sh.ImpactFlash, sh.ReadingBands = buildShotCameraChoreography(img, sh.Layout, sh.Role, sh.VisualKind, it.PlanSlides[i].Theme, tl.Config.PresentationMode, i, len(tl.Shots), prev)
			prev = sh.CameraPreset
		}
	}
	if req.Action == "retime" {
		if req.MediaKey == "" || req.MediaKey != comicMediaKey(tl) {
			return nil, bad("原配音或视频已变化，请重新打开配音与视频后再试")
		}
		last := s.lastRateExport(key, req.MediaKey)
		if last == nil || last.Rate != req.Rate {
			defer s.Emit("novel_video_progress", map[string]any{"batchId": b.ID, "topicId": it.ID, "done": true})
			out, e := exportComicRate(r.Context(), tl, episodeMediaBase(b, idx), req.Rate, func(pct int) {
				s.Emit("novel_video_progress", map[string]any{"batchId": b.ID, "topicId": it.ID, "pct": pct, "stage": fmt.Sprintf("正在同步调速 · %d%%", pct)})
			})
			if e != nil {
				return nil, e
			}
			if err := s.DB.SetKV("comic_rate:"+key, out); err != nil {
				return nil, err
			}
		}
	} else if !checkOnly {
		if err := ensureFFmpeg(r.Context()); err != nil {
			return nil, bad("请安装 FFmpeg 并重启客户端后再合成")
		}
		defer s.Emit("novel_video_progress", map[string]any{"batchId": b.ID, "topicId": it.ID, "done": true})
		if tl.MasterAudioPath == "" {
			// Separate mixes keep a failed retry from replacing a working soundtrack.
			tl.ID = key + "_" + sig
			if err = s.synthesizeTimelineAudioAndSubtitles(r.Context(), tl, bible, ""); err != nil {
				return nil, bad(err.Error())
			}
			output := episodeMediaBase(b, idx) + "_" + newShortID() + ".mp3"
			if err = os.MkdirAll(filepath.Dir(output), 0o755); err != nil {
				return nil, bad("无法创建配音目录，请检查作品保存位置和写入权限")
			}
			if _, err = copyFileAtomic(tl.MasterAudioPath, output, 0o644); err != nil {
				return nil, bad("无法保存 MP3，请检查作品目录权限和磁盘空间")
			}
			tl.MasterAudioPath = output
			if err = s.saveNovelVideoTimeline(tl); err != nil {
				return nil, err
			}
		}
		if req.Action == "video" {
			tl.ScriptMedia.ImageSignature = imageSig
			tl.ID = key
			if _, err = s.renderEpisodeTimeline(r.Context(), b, idx, tl); err != nil {
				return nil, bad(err.Error())
			}
		}
	}
	// Preview clips are only for manual playback. They never enter the
	// timeline or its signature: every beat speaks the current manuscript.
	if kit != nil {
		byID := map[string]NovelCharacter{}
		for _, ch := range kit.Characters {
			byID[ch.ID] = ch
		}
		previews := map[string]map[string]any{}
		for i := range cast {
			id := cast[i].auditionID
			ch, ok := byID[id]
			if id == "" || !ok || cast[i].Sample == "" {
				continue
			}
			if _, loaded := previews[id]; !loaded {
				previews[id], _ = s.readCharacterAudition(kit.ID, ch)
			}
			cast[i].AuditionPath = asString(previews[id]["audioPath"])
			cast[i].AuditionText = asString(previews[id]["text"])
		}
	}
	// A changed script, cast or image invalidates reuse, not playback.
	// Keep the last output separate from the current generation inputs.
	var previousAudio, previousVideo string
	if checkOnly {
		if old != nil && old.ScriptMedia != nil {
			if tl.MasterAudioPath == "" && validFile(old.MasterAudioPath) {
				previousAudio = old.MasterAudioPath
			}
			if tl.VideoPath == "" && validFile(old.VideoPath) {
				previousVideo = old.VideoPath
			}
		}
		if tl.VideoPath == "" && previousVideo == "" && validFile(it.VideoPath) {
			previousVideo = it.VideoPath
		}
	}
	mediaKey := comicMediaKey(tl)
	return map[string]any{
		"mediaKey": mediaKey, "rateExport": s.lastRateExport(key, mediaKey),
		"lines": n, "cast": cast, "options": tl.ScriptMedia, "signature": sig,
		"pages": len(tl.Shots), "ready": len(images), "linked": kit != nil,
		"audio": tl.MasterAudioPath, "video": tl.VideoPath, "durationMs": tl.TotalDurationMs,
		"previousAudio": previousAudio, "previousVideo": previousVideo,
	}, nil
}
