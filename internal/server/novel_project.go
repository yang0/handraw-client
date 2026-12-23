package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/yang0/handraw-client/internal/store"
)

const novelProjectDocKind = "novel_project"

type NovelProjectChapter struct {
	ID                   string                  `json:"id"`
	Seq                  int                     `json:"seq"`
	SegmentIndex         *int                    `json:"segmentIndex,omitempty"` // 0-based book segment index (#363)
	Title                string                  `json:"title"`
	SliceLabel           string                  `json:"sliceLabel,omitempty"`
	StartRune            int                     `json:"startRune,omitempty"`
	EndRune              int                     `json:"endRune,omitempty"`
	CanvasID             string                  `json:"canvasId,omitempty"`
	ArticleChapterPath   string                  `json:"articleChapterPath,omitempty"` // thin link to vault .md (#658)
	BatchID              string                  `json:"batchId,omitempty"`
	EpisodeCount         int                     `json:"episodeCount,omitempty"`
	DoneImages           int                     `json:"doneImages,omitempty"`
	Status               string                  `json:"status,omitempty"` // draft | analyzed | planned | running | done
	HandoffSummary       string                  `json:"handoffSummary,omitempty"`
	StoryCore            string                  `json:"storyCore,omitempty"`    // Node 2 storyCore snapshot (#363)
	PacingReason         string                  `json:"pacingReason,omitempty"` // Node 2 pacingReason snapshot (#363)
	Episodes             []BatchTopicItem        `json:"episodes,omitempty"`     // Node 2 episode outlines snapshot (#363)
	ChapterBible         *NovelBible             `json:"chapterBible,omitempty"` // Node 3 scoped chapter Bible snapshot (#363)
	ActiveCharacterIDs   []string                `json:"activeCharacterIds,omitempty"`
	ActivePropIDs        []string                `json:"activePropIds,omitempty"`
	ActiveSceneIDs       []string                `json:"activeSceneIds,omitempty"`
	LookAssignments      map[string]string       `json:"lookAssignments,omitempty"`      // charID/Name -> active lookID (#373)
	LookDirectives       []ChapterLookDirective  `json:"lookDirectives,omitempty"`       // per-chapter look switch & delta directives (#373)
	EndState             *ChapterContinuityState `json:"endState,omitempty"`             // end-of-chapter continuity anchor snapshot (#373)
	DecomposedAt         string                  `json:"decomposedAt,omitempty"`         // ISO8601 when chapter decomposition was persisted (#397)
	DecomposedTextSig    string                  `json:"decomposedTextSig,omitempty"`    // fingerprint of source text + POV + adaptStyle (#397)
	DecomposedCharacters []string                `json:"decomposedCharacters,omitempty"` // on-stage character names from decomposition (#397)
	DecomposedProps      []string                `json:"decomposedProps,omitempty"`      // on-stage key props from decomposition (#397)
	DecomposedScenes     []string                `json:"decomposedScenes,omitempty"`     // on-stage key scenes from decomposition (#397)
	UpdatedAt            string                  `json:"updatedAt,omitempty"`
}

func computeChapterDecomposeSig(text, narrativePOV, adaptStyle string) string {
	clean := strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	if clean == "" {
		return ""
	}
	h := sha256.New()
	_, _ = h.Write([]byte(NormalizeNovelPOV(narrativePOV)))
	_, _ = h.Write([]byte("|"))
	_, _ = h.Write([]byte(NormalizeNovelAdaptStyle(adaptStyle)))
	_, _ = h.Write([]byte("|"))
	_, _ = h.Write([]byte(clean))
	return hex.EncodeToString(h.Sum(nil))[:24]
}

// hasValidPersistedDecomposition reports whether ch already has persisted episode decomposition
// matching textSig (if provided), so Bible planning & autopilot can reuse it without re-decomposing (#397).
func hasValidPersistedDecomposition(ch *NovelProjectChapter, textSig string) bool {
	if ch == nil || len(ch.Episodes) == 0 {
		return false
	}
	if textSig != "" && strings.TrimSpace(ch.DecomposedTextSig) != "" && strings.TrimSpace(ch.DecomposedTextSig) != textSig {
		return false
	}
	return true
}

// isChapterAlreadyProduced reports whether ch has actual comic/video production work (not just draft or decomposition) (#398).
func isChapterAlreadyProduced(ch *NovelProjectChapter) bool {
	if ch == nil {
		return false
	}
	if strings.TrimSpace(ch.BatchID) != "" || ch.DoneImages > 0 {
		return true
	}
	st := strings.ToLower(strings.TrimSpace(ch.Status))
	return st == "done" || st == "running" || st == "planned"
}

// NovelProject is the top-level serialized novel container linking all chapters,
// canvases, book-source progress, cross-chapter handoff summaries, and the shared
// full-novel Asset Vault (#329, #330, #331).
type NovelProject struct {
	ID                string                `json:"id"`
	Title             string                `json:"title"`
	Genre             string                `json:"genre,omitempty"`
	EraSpec           string                `json:"eraSpec,omitempty"`
	WorldSummary      string                `json:"worldSummary,omitempty"`
	Style             string                `json:"style,omitempty"`
	NarrativePOV      string                `json:"narrativePov,omitempty"`
	AdaptStyle        string                `json:"adaptStyle,omitempty"`
	BookID            string                `json:"bookId,omitempty"`
	AssetKitID        string                `json:"assetKitId,omitempty"`      // sole persisted asset container (#649)
	ArticleVaultDir   string                `json:"articleVaultDir,omitempty"` // thin link to article vault (#658)
	ArticleBookDir    string                `json:"articleBookDir,omitempty"`  // thin link to book folder (#658)
	DeletedCharacters []string              `json:"deletedCharacters,omitempty"`
	DeletedProps      []string              `json:"deletedProps,omitempty"`
	DeletedScenes     []string              `json:"deletedScenes,omitempty"`
	Vault             NovelBible            `json:"vault"` // transient hydrated view from linked AssetKit; never persisted in novel_project doc (#649)
	Chapters          []NovelProjectChapter `json:"chapters"`
	CreatedAt         string                `json:"createdAt,omitempty"`
	UpdatedAt         string                `json:"updatedAt,omitempty"`
}

// novelProjectPersisted is the slim JSON shape stored inside the novel_project SQLite doc.
// Vault assets and tombstones are persisted solely in the linked AssetKit doc (#649).
type novelProjectPersisted struct {
	ID           string                `json:"id"`
	Title        string                `json:"title"`
	Genre        string                `json:"genre,omitempty"`
	EraSpec      string                `json:"eraSpec,omitempty"`
	WorldSummary string                `json:"worldSummary,omitempty"`
	Style        string                `json:"style,omitempty"`
	NarrativePOV string                `json:"narrativePov,omitempty"`
	AdaptStyle   string                `json:"adaptStyle,omitempty"`
	BookID       string                `json:"bookId,omitempty"`
	AssetKitID   string                `json:"assetKitId,omitempty"`
	Chapters     []NovelProjectChapter `json:"chapters"`
	CreatedAt    string                `json:"createdAt,omitempty"`
	UpdatedAt    string                `json:"updatedAt,omitempty"`
}

func marshalPersistedNovelProject(proj *NovelProject) ([]byte, error) {
	if proj == nil {
		return nil, bad("无效的小说项目数据")
	}
	return json.Marshal(novelProjectPersisted{
		ID:           proj.ID,
		Title:        proj.Title,
		Genre:        proj.Genre,
		EraSpec:      proj.EraSpec,
		WorldSummary: proj.WorldSummary,
		Style:        proj.Style,
		NarrativePOV: proj.NarrativePOV,
		AdaptStyle:   proj.AdaptStyle,
		BookID:       proj.BookID,
		AssetKitID:   proj.AssetKitID,
		Chapters:     proj.Chapters,
		CreatedAt:    proj.CreatedAt,
		UpdatedAt:    proj.UpdatedAt,
	})
}

func NormalizeNovelProject(in *NovelProject) *NovelProject {
	if in == nil {
		return nil
	}
	cp := *in
	cp.ID = strings.TrimSpace(cp.ID)
	cp.Title = firstStr(strings.TrimSpace(cp.Title), strings.TrimSpace(cp.Vault.Title), "未命名连载小说")
	cp.Genre = firstStr(strings.TrimSpace(cp.Genre), strings.TrimSpace(cp.Vault.Genre))
	cp.EraSpec = firstStr(strings.TrimSpace(cp.EraSpec), strings.TrimSpace(cp.Vault.EraSpec))
	cp.WorldSummary = firstStr(strings.TrimSpace(cp.WorldSummary), strings.TrimSpace(cp.Vault.WorldSummary))
	cp.Style = firstStr(strings.TrimSpace(cp.Style), strings.TrimSpace(cp.Vault.Style))
	cp.NarrativePOV = NormalizeNovelPOV(firstStr(cp.NarrativePOV, cp.Vault.NarrativePOV))
	cp.AdaptStyle = NormalizeNovelAdaptStyle(cp.AdaptStyle)
	cp.BookID = strings.TrimSpace(cp.BookID)
	cp.AssetKitID = strings.TrimSpace(cp.AssetKitID)
	cp.DeletedCharacters = cleanStringList(cp.DeletedCharacters, 120)
	cp.DeletedProps = cleanStringList(cp.DeletedProps, 120)
	cp.DeletedScenes = cleanStringList(cp.DeletedScenes, 120)

	normVault := NormalizeNovelVaultBible(&cp.Vault)
	if normVault == nil {
		normVault = &NovelBible{}
	}
	normVault.ProjectID = cp.ID
	normVault.Title = cp.Title
	normVault.Genre = cp.Genre
	normVault.EraSpec = cp.EraSpec
	normVault.WorldSummary = cp.WorldSummary
	normVault.Style = cp.Style
	normVault.NarrativePOV = cp.NarrativePOV
	cp.Vault = *normVault

	var chapters []NovelProjectChapter
	for i, ch := range cp.Chapters {
		seq := ch.Seq
		if seq <= 0 {
			seq = i + 1
		}
		cid := strings.TrimSpace(ch.ID)
		if cid == "" {
			cid = fmt.Sprintf("ch_%d", seq)
		}
		title := strings.TrimSpace(ch.Title)
		if title == "" {
			title = fmt.Sprintf("第 %d 章", seq)
		}
		status := strings.ToLower(strings.TrimSpace(ch.Status))
		switch status {
		case "analyzed", "planned", "running", "done":
		default:
			status = "draft"
		}
		var segCopy *int
		if ch.SegmentIndex != nil && *ch.SegmentIndex >= 0 {
			v := *ch.SegmentIndex
			segCopy = &v
		}
		var normChBible *NovelBible
		if ch.ChapterBible != nil {
			normChBible = NormalizeNovelBible(ch.ChapterBible)
		}
		epCnt := ch.EpisodeCount
		if epCnt <= 0 && len(ch.Episodes) > 0 {
			epCnt = len(ch.Episodes)
		}
		chapters = append(chapters, NovelProjectChapter{
			ID:                   cid,
			Seq:                  seq,
			SegmentIndex:         segCopy,
			Title:                title,
			SliceLabel:           strings.TrimSpace(ch.SliceLabel),
			StartRune:            ch.StartRune,
			EndRune:              ch.EndRune,
			CanvasID:             strings.TrimSpace(ch.CanvasID),
			BatchID:              strings.TrimSpace(ch.BatchID),
			EpisodeCount:         epCnt,
			DoneImages:           ch.DoneImages,
			Status:               status,
			HandoffSummary:       strings.TrimSpace(ch.HandoffSummary),
			StoryCore:            strings.TrimSpace(ch.StoryCore),
			PacingReason:         strings.TrimSpace(ch.PacingReason),
			Episodes:             append([]BatchTopicItem(nil), ch.Episodes...),
			ChapterBible:         normChBible,
			ActiveCharacterIDs:   cleanStringList(ch.ActiveCharacterIDs, 36),
			ActivePropIDs:        cleanStringList(ch.ActivePropIDs, 24),
			ActiveSceneIDs:       cleanStringList(ch.ActiveSceneIDs, 24),
			LookAssignments:      cloneStringMap(ch.LookAssignments),
			LookDirectives:       append([]ChapterLookDirective(nil), ch.LookDirectives...),
			EndState:             cloneChapterContinuityState(ch.EndState),
			DecomposedAt:         strings.TrimSpace(ch.DecomposedAt),
			DecomposedTextSig:    strings.TrimSpace(ch.DecomposedTextSig),
			DecomposedCharacters: cleanStringList(ch.DecomposedCharacters, 36),
			DecomposedProps:      cleanStringList(ch.DecomposedProps, 24),
			DecomposedScenes:     cleanStringList(ch.DecomposedScenes, 24),
			UpdatedAt:            ch.UpdatedAt,
		})
	}
	sort.SliceStable(chapters, func(i, j int) bool {
		return chapters[i].Seq < chapters[j].Seq
	})
	cp.Chapters = chapters
	return &cp
}

// mergeBibleIntoNovelVault merges an active chapter's NovelBible (including newly
// discovered characters, new period/outfit Looks, scene variants, and newly generated
// casting sheets) into the persistent full-novel Vault without losing any historical
// assets or locked reference images (#330, #331).
func mergeBibleIntoNovelVault(vault *NovelBible, incoming *NovelBible) *NovelBible {
	normV := NormalizeNovelVaultBible(vault)
	normI := NormalizeNovelVaultBible(incoming)
	if normV == nil {
		return normI
	}
	if normI == nil {
		return normV
	}
	merged := *normV
	if merged.Title == "" {
		merged.Title = normI.Title
	}
	if merged.Genre == "" {
		merged.Genre = normI.Genre
	}
	if normI.EraSpec != "" && merged.EraSpec == "" {
		merged.EraSpec = normI.EraSpec
	}
	if merged.WorldSummary == "" {
		merged.WorldSummary = normI.WorldSummary
	}
	if normI.Style != "" {
		merged.Style = normI.Style
	}
	if normI.NarrativePOV != "" {
		merged.NarrativePOV = normI.NarrativePOV
	}
	if normI.NarratorMode == "character" && normI.NarratorCharacterID != "" {
		merged.NarratorMode = "character"
		merged.NarratorCharacterID = normI.NarratorCharacterID
	} else if normI.NarratorMode == "custom" && (normI.NarratorVoicePrompt != "" || normI.NarratorVoiceID != "") {
		merged.NarratorMode = "custom"
		merged.NarratorCharacterID = ""
	}
	if normI.NarratorVoiceID != "" {
		merged.NarratorVoiceID = normI.NarratorVoiceID
	}
	if normI.NarratorVoicePrompt != "" {
		merged.NarratorVoicePrompt = normI.NarratorVoicePrompt
	}
	if normI.NarratorAuditionLine != "" {
		merged.NarratorAuditionLine = normI.NarratorAuditionLine
	}

	charIndex := map[string]int{}
	registerCharKeys := func(idx int, c NovelCharacter) {
		if c.ID != "" {
			charIndex["id:"+strings.ToLower(strings.TrimSpace(c.ID))] = idx
		}
		if c.Name != "" {
			charIndex["nm:"+strings.ToLower(strings.TrimSpace(c.Name))] = idx
		}
		for _, al := range c.Aliases {
			if strings.TrimSpace(al) != "" {
				charIndex["nm:"+strings.ToLower(strings.TrimSpace(al))] = idx
			}
		}
	}
	for i, ch := range merged.Characters {
		registerCharKeys(i, ch)
	}

	for _, inc := range normI.Characters {
		idx := -1
		// Match by exact Name FIRST, then Aliases, and ONLY fall back to ID when Name is empty or compatible (#358).
		// Never collide a brand-new Chapter N character numbered char_2 with Chapter 1's char_2!
		if inc.Name != "" {
			if hit, ok := charIndex["nm:"+strings.ToLower(strings.TrimSpace(inc.Name))]; ok {
				idx = hit
			}
		}
		if idx < 0 {
			for _, al := range inc.Aliases {
				if hit, ok := charIndex["nm:"+strings.ToLower(strings.TrimSpace(al))]; ok {
					idx = hit
					break
				}
			}
		}
		if idx < 0 && inc.ID != "" {
			if hit, ok := charIndex["id:"+strings.ToLower(strings.TrimSpace(inc.ID))]; ok {
				ex := merged.Characters[hit]
				if inc.Name == "" || strings.EqualFold(strings.TrimSpace(ex.Name), strings.TrimSpace(inc.Name)) {
					idx = hit
				}
			}
		}

		if idx >= 0 {
			ex := &merged.Characters[idx]
			if ex.RoleTag == "" && inc.RoleTag != "" {
				ex.RoleTag = inc.RoleTag
			}
			if ex.VoiceID == "" && inc.VoiceID != "" {
				ex.VoiceID = inc.VoiceID
			}
			if inc.VoicePrompt != "" {
				ex.VoicePrompt = inc.VoicePrompt
			}
			if inc.AuditionLine != "" {
				ex.AuditionLine = inc.AuditionLine
			}
			if ex.BaseFeatures == "" && inc.BaseFeatures != "" {
				ex.BaseFeatures = inc.BaseFeatures
			}
			if inc.Scope == "core" || (ex.Scope == "ephemeral" && inc.Scope == "arc") {
				ex.Scope = inc.Scope
			}
			ex.Aliases = cleanStringList(append(ex.Aliases, inc.Aliases...), 8)
			if inc.Name != "" && !strings.EqualFold(inc.Name, ex.Name) {
				ex.Aliases = cleanStringList(append(ex.Aliases, inc.Name), 8)
			}
			// Merge Looks: match by ID or Label; append genuinely new period/outfit Looks!
			for _, incLk := range inc.Looks {
				matchedLk := -1
				for lIdx, exLk := range ex.Looks {
					if strings.EqualFold(exLk.ID, incLk.ID) || strings.EqualFold(exLk.Label, incLk.Label) {
						matchedLk = lIdx
						break
					}
					// Avoid creating duplicate "默认常态" when incoming just echoed the base look without a distinct period label.
					if incLk.Label == "默认常态" && lIdx == 0 && len(inc.Looks) == 1 {
						matchedLk = 0
						break
					}
				}
				if matchedLk >= 0 {
					dst := &ex.Looks[matchedLk]
					if dst.Appearance == "" && incLk.Appearance != "" {
						dst.Appearance = incLk.Appearance
					}
					if dst.PeriodTag == "" && incLk.PeriodTag != "" {
						dst.PeriodTag = incLk.PeriodTag
					}
					if dst.Identity == "" && incLk.Identity != "" {
						dst.Identity = incLk.Identity
					}
					if dst.OutfitScene == "" && incLk.OutfitScene != "" {
						dst.OutfitScene = incLk.OutfitScene
					}
					if incLk.VoiceID != "" {
						dst.VoiceID = incLk.VoiceID
					}
					if incLk.VoicePrompt != "" {
						dst.VoicePrompt = incLk.VoicePrompt
					}
					if incLk.AuditionLine != "" {
						dst.AuditionLine = incLk.AuditionLine
					}
					if len(incLk.RefSpecs) > 0 {
						dst.RefSpecs = incLk.RefSpecs
					}
				} else if len(ex.Looks) < 12 && (incLk.Appearance != "" || len(incLk.RefSpecs) > 0) {
					newLook := incLk
					newLook.ID = fmt.Sprintf("look_%d", len(ex.Looks)+1)
					if newLook.Label == "" || newLook.Label == "默认常态" {
						newLook.Label = firstStr(newLook.PeriodTag, fmt.Sprintf("新造型%d", len(ex.Looks)+1))
					}
					newLook.LockBaseRef = true
					ex.Looks = append(ex.Looks, newLook)
					ex.ActiveLookID = newLook.ID
				}
			}
			if inc.ActiveLookID != "" {
				for _, lk := range ex.Looks {
					if strings.EqualFold(lk.ID, inc.ActiveLookID) || strings.EqualFold(lk.Label, inc.ActiveLookID) {
						ex.ActiveLookID = lk.ID
						break
					}
				}
			}
			registerCharKeys(idx, *ex)
			continue
		}

		if len(merged.Characters) < 120 {
			inc.ID = fmt.Sprintf("char_%d", len(merged.Characters)+1)
			registerCharKeys(len(merged.Characters), inc)
			merged.Characters = append(merged.Characters, inc)
		}
	}

	propByKey := map[string]int{}
	registerPropKeys := func(idx int, p NovelProp) {
		if nm := strings.ToLower(strings.TrimSpace(p.Name)); nm != "" {
			propByKey[nm] = idx
		}
		for _, al := range p.Aliases {
			if a := strings.ToLower(strings.TrimSpace(al)); a != "" {
				propByKey[a] = idx
			}
		}
	}
	for i, pr := range merged.Props {
		registerPropKeys(i, pr)
	}
	isPlaceholderPropName := func(s string) bool {
		s = strings.TrimSpace(s)
		return strings.Contains(s, "的") || strings.Contains(s, "神秘") || strings.Contains(s, "无名") || strings.Contains(s, "未知") || strings.HasPrefix(s, "旧") || strings.HasPrefix(s, "某")
	}
	for _, pr := range normI.Props {
		k := strings.ToLower(strings.TrimSpace(pr.Name))
		if k == "" {
			continue
		}
		matchedIdx := -1
		if idx, ok := propByKey[k]; ok {
			matchedIdx = idx
		} else {
			for _, al := range pr.Aliases {
				if idx, ok := propByKey[strings.ToLower(strings.TrimSpace(al))]; ok {
					matchedIdx = idx
					break
				}
			}
		}
		if matchedIdx >= 0 {
			ex := &merged.Props[matchedIdx]
			// True-name promotion (#382): e.g. Vault had "墨大夫的旧书" and incoming has Name="长生经", Aliases=["墨大夫的旧书"]
			if !strings.EqualFold(ex.Name, pr.Name) && isPlaceholderPropName(ex.Name) && !isPlaceholderPropName(pr.Name) {
				ex.Aliases = cleanStringList(append(append([]string{ex.Name}, ex.Aliases...), pr.Aliases...), 8)
				ex.Name = pr.Name
			} else if !strings.EqualFold(ex.Name, pr.Name) {
				ex.Aliases = cleanStringList(append(append(ex.Aliases, pr.Name), pr.Aliases...), 8)
			} else {
				ex.Aliases = cleanStringList(append(ex.Aliases, pr.Aliases...), 8)
			}
			if pr.Description != "" && (ex.Description == "" || len([]rune(pr.Description)) > len([]rune(ex.Description))) {
				ex.Description = pr.Description
			}
			if ex.Inscription == "" && pr.Inscription != "" {
				ex.Inscription = pr.Inscription
			}
			if ex.RevealedAtSegment == nil && pr.RevealedAtSegment != nil {
				v := *pr.RevealedAtSegment
				ex.RevealedAtSegment = &v
			}
			if pr.Scope == "core" || (ex.Scope == "ephemeral" && pr.Scope == "arc") {
				ex.Scope = pr.Scope
			}
			if len(pr.RefSpecs) > 0 {
				ex.RefSpecs = pr.RefSpecs
			}
			registerPropKeys(matchedIdx, *ex)
			continue
		}
		if len(merged.Props) < 80 {
			pr.ID = fmt.Sprintf("prop_%d", len(merged.Props)+1)
			registerPropKeys(len(merged.Props), pr)
			merged.Props = append(merged.Props, pr)
		}
	}

	sceneByName := map[string]int{}
	for i, sc := range merged.Scenes {
		sceneByName[strings.ToLower(strings.TrimSpace(sc.Name))] = i
	}
	for _, sc := range normI.Scenes {
		k := strings.ToLower(strings.TrimSpace(sc.Name))
		if k == "" {
			continue
		}
		if idx, ok := sceneByName[k]; ok {
			ex := &merged.Scenes[idx]
			if ex.Description == "" && sc.Description != "" {
				ex.Description = sc.Description
			}
			if sc.Scope == "core" || (ex.Scope == "ephemeral" && sc.Scope == "arc") {
				ex.Scope = sc.Scope
			}
			if len(sc.RefSpecs) > 0 {
				ex.RefSpecs = sc.RefSpecs
			}
			for _, incVar := range sc.Variants {
				foundV := -1
				for vIdx, exVar := range ex.Variants {
					if strings.EqualFold(exVar.ID, incVar.ID) || strings.EqualFold(exVar.Label, incVar.Label) {
						foundV = vIdx
						break
					}
				}
				if foundV >= 0 {
					if ex.Variants[foundV].Description == "" && incVar.Description != "" {
						ex.Variants[foundV].Description = incVar.Description
					}
					if len(incVar.RefSpecs) > 0 {
						ex.Variants[foundV].RefSpecs = incVar.RefSpecs
					}
				} else if len(ex.Variants) < 8 {
					incVar.ID = fmt.Sprintf("var_%d", len(ex.Variants)+1)
					ex.Variants = append(ex.Variants, incVar)
				}
			}
			continue
		}
		if len(merged.Scenes) < 100 {
			sc.ID = fmt.Sprintf("scene_%d", len(merged.Scenes)+1)
			sceneByName[k] = len(merged.Scenes)
			merged.Scenes = append(merged.Scenes, sc)
		}
	}

	return NormalizeNovelVaultBible(&merged)
}

// formatVaultRosterForAnalyze builds a super-compact roster index of the full Novel Vault
// so canvasNovelAnalyze can recall returning characters/props/scenes and detect new Looks
// without dumping 100 full descriptions into the LLM context (#330, #331).
func formatVaultRosterForAnalyze(vault *NovelBible) string {
	if vault == nil || (len(vault.Characters) == 0 && len(vault.Props) == 0 && len(vault.Scenes) == 0) {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("【全书资产总库名录（仅供精准召回本章实际出场的老资产；本章未出场的旧场景/过场配角绝不要塞进本章 bible！）】\n")
	if vault.EraSpec != "" {
		sb.WriteString("- 全书年代与器物服制基准：" + vault.EraSpec + "\n")
	}
	for _, ch := range vault.Characters {
		var lkNames []string
		for _, lk := range ch.Looks {
			lkNames = append(lkNames, lk.ID+":"+lk.Label)
		}
		aliasPart := ""
		if len(ch.Aliases) > 0 {
			aliasPart = "｜别名:" + strings.Join(ch.Aliases, "/")
		}
		sb.WriteString(fmt.Sprintf("- 已有角色 [%s] %s（%s%s｜级别:%s｜已有造型:%s）\n",
			ch.ID, ch.Name, firstStr(ch.RoleTag, "角色"), aliasPart, firstStr(ch.Scope, "arc"), strings.Join(lkNames, ", ")))
	}
	for _, pr := range vault.Props {
		aliasPart := ""
		if len(pr.Aliases) > 0 {
			aliasPart = "｜别名:" + strings.Join(pr.Aliases, "/")
		}
		sb.WriteString(fmt.Sprintf("- 已有道具 [%s] %s（级别:%s%s｜%s）\n",
			pr.ID, pr.Name, firstStr(pr.Scope, "arc"), aliasPart, firstNRunes(pr.Description, 28)))
	}
	for _, sc := range vault.Scenes {
		sb.WriteString(fmt.Sprintf("- 已有场景 [%s] %s（级别:%s｜%s）\n",
			sc.ID, sc.Name, firstStr(sc.Scope, "arc"), firstNRunes(sc.Description, 28)))
	}
	return sb.String()
}

// buildScopedActiveChapterBible constructs the lean, bloat-free Active Chapter Bible
// containing ONLY entities that actually appear in the current chapter, hydrated with
// their locked casting sheets and multi-period Looks from the Vault (#330, #331).
func buildScopedActiveChapterBible(vault *NovelBible, analyzed *NovelBible) *NovelBible {
	normA := NormalizeNovelBible(analyzed)
	normV := NormalizeNovelVaultBible(vault)
	if normV == nil {
		return normA
	}
	if normA == nil {
		return &NovelBible{
			ProjectID:    normV.ProjectID,
			Title:        normV.Title,
			Genre:        normV.Genre,
			EraSpec:      normV.EraSpec,
			WorldSummary: normV.WorldSummary,
			Style:        normV.Style,
			NarrativePOV: normV.NarrativePOV,
		}
	}

	// First merge newly discovered/updated entities into a working copy of Vault so IDs & Looks are unified.
	updatedVault := mergeBibleIntoNovelVault(normV, normA)

	findVaultChar := func(inc NovelCharacter) (NovelCharacter, bool) {
		incName := strings.TrimSpace(inc.Name)
		// 1. Exact Name match FIRST (#358)
		if incName != "" {
			for _, vc := range updatedVault.Characters {
				if strings.EqualFold(strings.TrimSpace(vc.Name), incName) {
					return vc, true
				}
			}
			// 2. Alias match SECOND
			for _, vc := range updatedVault.Characters {
				for _, al := range vc.Aliases {
					if strings.EqualFold(strings.TrimSpace(al), incName) {
						return vc, true
					}
				}
			}
		}
		for _, al := range inc.Aliases {
			cleanAl := strings.TrimSpace(al)
			if cleanAl == "" {
				continue
			}
			for _, vc := range updatedVault.Characters {
				if strings.EqualFold(strings.TrimSpace(vc.Name), cleanAl) {
					return vc, true
				}
			}
		}
		// 3. ID fallback ONLY when Name is empty or matches
		if inc.ID != "" {
			for _, vc := range updatedVault.Characters {
				if strings.EqualFold(vc.ID, inc.ID) && (incName == "" || strings.EqualFold(strings.TrimSpace(vc.Name), incName)) {
					return vc, true
				}
			}
		}
		return NovelCharacter{}, false
	}

	seenChar := map[string]bool{}
	var activeChars []NovelCharacter
	for _, inc := range normA.Characters {
		if vc, ok := findVaultChar(inc); ok && !seenChar[vc.ID] {
			seenChar[vc.ID] = true
			// Activate the look matching this chapter if AI specified a new/specific look.
			if len(inc.Looks) > 0 {
				targetLbl := inc.Looks[len(inc.Looks)-1].Label
				for _, lk := range vc.Looks {
					if strings.EqualFold(lk.ID, inc.ActiveLookID) || (targetLbl != "" && targetLbl != "默认常态" && strings.EqualFold(lk.Label, targetLbl)) {
						vc.ActiveLookID = lk.ID
						break
					}
				}
			}
			activeChars = append(activeChars, vc)
		}
	}
	// Safety fallback: if AI returned 0 characters, include core protagonist(s) from Vault.
	if len(activeChars) == 0 {
		for _, vc := range updatedVault.Characters {
			if vc.Scope == "core" {
				activeChars = append(activeChars, vc)
				if len(activeChars) >= 2 {
					break
				}
			}
		}
	}

	findVaultProp := func(inc NovelProp) (NovelProp, bool) {
		incName := strings.TrimSpace(inc.Name)
		// Match by Name / Aliases FIRST so new Chapter N props numbered prop_1 never collide with Chapter 1's prop_1 (#358, #382)!
		if incName != "" {
			for _, vp := range updatedVault.Props {
				if strings.EqualFold(strings.TrimSpace(vp.Name), incName) {
					return vp, true
				}
				for _, al := range vp.Aliases {
					if strings.EqualFold(strings.TrimSpace(al), incName) {
						return vp, true
					}
				}
			}
		}
		for _, incAl := range inc.Aliases {
			cleanAl := strings.TrimSpace(incAl)
			if cleanAl == "" {
				continue
			}
			for _, vp := range updatedVault.Props {
				if strings.EqualFold(strings.TrimSpace(vp.Name), cleanAl) {
					return vp, true
				}
			}
		}
		if inc.ID != "" {
			for _, vp := range updatedVault.Props {
				if strings.EqualFold(vp.ID, inc.ID) && (incName == "" || strings.EqualFold(strings.TrimSpace(vp.Name), incName)) {
					return vp, true
				}
			}
		}
		return NovelProp{}, false
	}

	seenProp := map[string]bool{}
	var activeProps []NovelProp
	for _, inc := range normA.Props {
		if vp, ok := findVaultProp(inc); ok && !seenProp[vp.ID] {
			seenProp[vp.ID] = true
			activeProps = append(activeProps, vp)
		}
	}

	findVaultScene := func(inc NovelScene) (NovelScene, bool) {
		incName := strings.TrimSpace(inc.Name)
		// Match by Name FIRST so new Chapter N scenes numbered scene_1 never collide with Chapter 1's scene_1 (#358)!
		if incName != "" {
			for _, vs := range updatedVault.Scenes {
				if strings.EqualFold(strings.TrimSpace(vs.Name), incName) {
					return vs, true
				}
			}
		}
		if inc.ID != "" {
			for _, vs := range updatedVault.Scenes {
				if strings.EqualFold(vs.ID, inc.ID) && (incName == "" || strings.EqualFold(strings.TrimSpace(vs.Name), incName)) {
					return vs, true
				}
			}
		}
		return NovelScene{}, false
	}

	seenScene := map[string]bool{}
	var activeScenes []NovelScene
	for _, inc := range normA.Scenes {
		if vs, ok := findVaultScene(inc); ok && !seenScene[vs.ID] {
			seenScene[vs.ID] = true
			activeScenes = append(activeScenes, vs)
		}
	}

	active := &NovelBible{
		ProjectID:            updatedVault.ProjectID,
		Title:                firstStr(updatedVault.Title, normA.Title),
		Genre:                firstStr(updatedVault.Genre, normA.Genre),
		EraSpec:              firstStr(updatedVault.EraSpec, normA.EraSpec),
		WorldSummary:         firstStr(updatedVault.WorldSummary, normA.WorldSummary),
		Style:                firstStr(updatedVault.Style, normA.Style),
		NarrativePOV:         firstStr(normA.NarrativePOV, updatedVault.NarrativePOV),
		NarratorMode:         updatedVault.NarratorMode,
		NarratorCharacterID:  updatedVault.NarratorCharacterID,
		NarratorVoiceID:      updatedVault.NarratorVoiceID,
		NarratorVoicePrompt:  updatedVault.NarratorVoicePrompt,
		NarratorAuditionLine: updatedVault.NarratorAuditionLine,
		Characters:           activeChars,
		Props:                activeProps,
		Scenes:               activeScenes,
	}
	return NormalizeNovelBible(active)
}

func splitChapterMatchTokens(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	out := []string{raw}
	seen := map[string]bool{strings.ToLower(raw): true}
	addTok := func(s string) {
		s = strings.TrimSpace(s)
		if len([]rune(s)) < 2 {
			return
		}
		lk := strings.ToLower(s)
		if !seen[lk] {
			seen[lk] = true
			out = append(out, s)
		}
	}
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		switch r {
		case '（', '）', '(', ')', '/', '／', '、', '·', '・', '-', '—', ' ', ',', '，', '：', ':':
			return true
		}
		return false
	})
	for _, p := range parts {
		addTok(p)
	}
	return out
}

func isProtagonistRoleTag(roleTag string) bool {
	rt := strings.TrimSpace(roleTag)
	if rt == "" {
		return false
	}
	// Exclude relational tags like "主角之父", "主角之母", "男主师兄", "女主闺蜜", "主角的妹妹"
	for _, rel := range []string{"之父", "之母", "之妹", "之弟", "之兄", "之姐", "之叔", "之师", "之友", "之徒", "的", "父", "母", "妹", "弟", "兄", "姐", "叔", "伯", "舅", "师父", "师兄", "师姐", "师弟", "师妹", "闺蜜", "反派", "配角", "路人"} {
		if strings.Contains(rt, rel) {
			return false
		}
	}
	return strings.Contains(rt, "男主") || strings.Contains(rt, "女主") || strings.Contains(rt, "主角") || strings.Contains(rt, "第一人称") || strings.Contains(rt, "“我”") || strings.Contains(rt, "\"我\"")
}

var genericSceneProp2Grams = map[string]bool{
	"里面": true, "外面": true, "地方": true, "这里": true, "那里": true, "房间": true, "屋子": true,
	"东西": true, "物品": true, "一个": true, "这个": true, "那个": true, "旁边": true, "中间": true,
	"周围": true, "上面": true, "下面": true, "前面": true, "后面": true, "左右": true, "此时": true,
	"当时": true, "一片": true, "一阵": true, "一道": true, "一把": true, "一张": true, "一只": true,
	"一根": true, "一块": true, "一条": true, "一间": true, "一处": true, "昏黄": true, "淡淡": true,
	"微微": true, "十分": true, "非常": true, "显得": true, "透出": true, "泛着": true, "落着": true,
	"散着": true, "带着": true, "有着": true, "没有": true, "不是": true, "可以": true, "已经": true,
	"正在": true, "开始": true, "突然": true, "慢慢": true, "轻轻": true, "紧紧": true, "深深": true,
	"远远": true, "静静": true, "隐隐": true, "大约": true, "几乎": true, "还有": true, "还是": true,
	"只是": true, "虽然": true, "但是": true, "因为": true, "所以": true, "如果": true, "或者": true,
	"然后": true, "接着": true, "随后": true, "之后": true, "之前": true, "时候": true, "声音": true,
	"目光": true, "脸色": true, "神色": true, "心中": true, "心里": true, "身上": true, "手里": true,
	"手中": true, "手上": true, "眼前": true, "脚下": true, "头顶": true, "身后": true, "身前": true,
	"四周": true, "四面": true, "两旁": true, "两侧": true, "角落": true, "墙角": true, "门口": true,
	"路口": true, "窗外": true, "屋内": true, "室内": true, "屋外": true, "室外": true, "天色": true,
	"光线": true, "日光": true, "阳光": true, "月光": true, "灯光": true, "空气": true, "尘土": true,
	"微风": true, "寒风": true, "微亮": true, "昏暗": true, "明亮": true, "宽敞": true, "狭小": true,
	"简陋": true, "破旧": true, "陈旧": true, "古朴": true, "粗糙": true, "细腻": true, "清晰": true,
}

func isCJKUnifiedRune(r rune) bool {
	return r >= 0x4E00 && r <= 0x9FFF
}

func extractConcrete2Grams(text string) []string {
	runes := []rune(strings.TrimSpace(text))
	seen := map[string]bool{}
	var out []string
	for i := 0; i+2 <= len(runes); i++ {
		if !isCJKUnifiedRune(runes[i]) || !isCJKUnifiedRune(runes[i+1]) {
			continue
		}
		w := string(runes[i : i+2])
		if genericSceneProp2Grams[w] || strings.HasSuffix(w, "家") || strings.HasPrefix(w, "一") || strings.HasPrefix(w, "的") || strings.HasSuffix(w, "的") || strings.HasPrefix(w, "着") || strings.HasSuffix(w, "着") || strings.HasPrefix(w, "了") || strings.HasSuffix(w, "了") {
			continue
		}
		if !seen[w] {
			seen[w] = true
			out = append(out, w)
		}
	}
	return out
}

func descriptionCorpusOverlapCount(desc, lowerCorpus string) int {
	if strings.TrimSpace(desc) == "" || strings.TrimSpace(lowerCorpus) == "" {
		return 0
	}
	hits := 0
	for _, w := range extractConcrete2Grams(desc) {
		if strings.Contains(lowerCorpus, strings.ToLower(w)) {
			hits++
		}
	}
	return hits
}

func assetAppearsInChapterCorpus(kind, name string, aliases []string, desc string, roleTag string, isBoundNarrator, isFirstPerson bool, corpus string) bool {
	if strings.TrimSpace(corpus) == "" {
		return true
	}
	lowerCorpus := strings.ToLower(corpus)
	checkTerm := func(term string) bool {
		for _, tok := range splitChapterMatchTokens(term) {
			if strings.Contains(lowerCorpus, strings.ToLower(tok)) {
				return true
			}
		}
		return false
	}
	if checkTerm(name) {
		return true
	}
	for _, al := range aliases {
		if checkTerm(al) {
			return true
		}
	}
	// Descriptive prop/scene names synthesized by AI (e.g. "韩家土屋卧室", "韩家前屋院子", "村口土路", "碎银包")
	// rarely appear verbatim in novel text; check 3-rune windows, non-generic 2-rune sub-terms,
	// and concrete environment/material overlap in description (#358, #403).
	if kind == "prop" || kind == "scene" {
		for _, tok := range splitChapterMatchTokens(name) {
			runes := []rune(strings.TrimSpace(tok))
			if len(runes) >= 4 {
				for i := 0; i+3 <= len(runes); i++ {
					win := string(runes[i : i+3])
					if strings.Contains(lowerCorpus, strings.ToLower(win)) {
						return true
					}
				}
			}
			for _, w2 := range extractConcrete2Grams(tok) {
				if strings.Contains(lowerCorpus, strings.ToLower(w2)) {
					return true
				}
			}
		}
		if descriptionCorpusOverlapCount(desc, lowerCorpus) >= 2 {
			return true
		}
	}
	if kind == "character" && (isFirstPerson || strings.Contains(corpus, "我")) {
		if isBoundNarrator {
			return true
		}
		if isProtagonistRoleTag(roleTag) {
			return true
		}
	}
	return false
}

// filterScopedBibleByChapterCorpus removes pre-existing Vault assets that were echoed
// by the LLM during analysis even though they do not appear anywhere in the current
// chapter's text or episodes (#357). Freshly discovered assets (not yet in preVault)
// are always preserved, and all Vault assets remain intact in NovelProject.Vault.
func filterScopedBibleByChapterCorpus(preVault *NovelBible, scoped *NovelBible, chapterCorpus string) *NovelBible {
	if scoped == nil || strings.TrimSpace(chapterCorpus) == "" {
		return scoped
	}
	preCharIDs := map[string]bool{}
	preCharNames := map[string]bool{}
	prePropIDs := map[string]bool{}
	prePropNames := map[string]bool{}
	preSceneIDs := map[string]bool{}
	preSceneNames := map[string]bool{}
	if preVault != nil {
		for _, c := range preVault.Characters {
			if id := strings.ToLower(strings.TrimSpace(c.ID)); id != "" {
				preCharIDs[id] = true
			}
			if nm := strings.ToLower(strings.TrimSpace(c.Name)); nm != "" {
				preCharNames[nm] = true
			}
		}
		for _, p := range preVault.Props {
			if id := strings.ToLower(strings.TrimSpace(p.ID)); id != "" {
				prePropIDs[id] = true
			}
			if nm := strings.ToLower(strings.TrimSpace(p.Name)); nm != "" {
				prePropNames[nm] = true
			}
			for _, al := range p.Aliases {
				if a := strings.ToLower(strings.TrimSpace(al)); a != "" {
					prePropNames[a] = true
				}
			}
		}
		for _, sc := range preVault.Scenes {
			if id := strings.ToLower(strings.TrimSpace(sc.ID)); id != "" {
				preSceneIDs[id] = true
			}
			if nm := strings.ToLower(strings.TrimSpace(sc.Name)); nm != "" {
				preSceneNames[nm] = true
			}
		}
	}

	isFirstPerson := NormalizeNovelPOV(scoped.NarrativePOV) == "first_person"
	narrID := strings.TrimSpace(scoped.NarratorCharacterID)

	var keptChars []NovelCharacter
	for _, ch := range scoped.Characters {
		inPre := preCharIDs[strings.ToLower(strings.TrimSpace(ch.ID))] || preCharNames[strings.ToLower(strings.TrimSpace(ch.Name))]
		isNarr := scoped.NarratorMode == "character" && narrID != "" && (strings.EqualFold(ch.ID, narrID) || strings.EqualFold(ch.Name, narrID))
		if !inPre || assetAppearsInChapterCorpus("character", ch.Name, ch.Aliases, "", ch.RoleTag, isNarr, isFirstPerson, chapterCorpus) {
			keptChars = append(keptChars, ch)
		}
	}
	if len(keptChars) == 0 && len(scoped.Characters) > 0 {
		for _, ch := range scoped.Characters {
			if ch.Scope == "core" {
				keptChars = append(keptChars, ch)
				if len(keptChars) >= 2 {
					break
				}
			}
		}
		if len(keptChars) == 0 {
			keptChars = append(keptChars, scoped.Characters[0])
		}
	}

	lowerCorpus := strings.ToLower(chapterCorpus)
	var keptProps []NovelProp
	for _, pr := range scoped.Props {
		inPre := prePropIDs[strings.ToLower(strings.TrimSpace(pr.ID))] || prePropNames[strings.ToLower(strings.TrimSpace(pr.Name))]
		if !inPre || assetAppearsInChapterCorpus("prop", pr.Name, pr.Aliases, pr.Description, "", false, false, chapterCorpus) {
			keptProps = append(keptProps, pr)
		}
	}

	var keptScenes []NovelScene
	for _, sc := range scoped.Scenes {
		inPre := preSceneIDs[strings.ToLower(strings.TrimSpace(sc.ID))] || preSceneNames[strings.ToLower(strings.TrimSpace(sc.Name))]
		if !inPre || assetAppearsInChapterCorpus("scene", sc.Name, nil, sc.Description, "", false, false, chapterCorpus) {
			keptScenes = append(keptScenes, sc)
		}
	}
	// Safety fallback (#403): if the LLM explicitly returned chapter scenes that matched preVault
	// but strict lexical rules dropped all of them, keep the top 1-2 best description-overlapping scenes.
	if len(keptScenes) == 0 && len(scoped.Scenes) > 0 {
		type scoredScene struct {
			sc    NovelScene
			score int
			idx   int
		}
		scored := make([]scoredScene, 0, len(scoped.Scenes))
		for i, sc := range scoped.Scenes {
			scored = append(scored, scoredScene{sc: sc, score: descriptionCorpusOverlapCount(sc.Description, lowerCorpus), idx: i})
		}
		sort.SliceStable(scored, func(i, j int) bool {
			if scored[i].score != scored[j].score {
				return scored[i].score > scored[j].score
			}
			return scored[i].idx < scored[j].idx
		})
		for _, item := range scored {
			if len(keptScenes) >= 2 {
				break
			}
			if item.score > 0 || len(keptScenes) == 0 {
				keptScenes = append(keptScenes, item.sc)
			}
		}
	}

	out := *scoped
	out.Characters = keptChars
	out.Props = keptProps
	out.Scenes = keptScenes
	return NormalizeNovelBible(&out)
}

func (s *Server) listNovelProjects() []*NovelProject {
	if s == nil || s.DB == nil {
		return nil
	}
	s.EnsureAssetKitsMigrated()
	docs, err := s.DB.ListDocs(novelProjectDocKind, false)
	if err != nil {
		return nil
	}
	out := make([]*NovelProject, 0, len(docs))
	for _, doc := range docs {
		var p NovelProject
		if json.Unmarshal(doc.Data, &p) != nil {
			continue
		}
		p.ID = doc.ID
		if p.CreatedAt == "" {
			p.CreatedAt = doc.CreatedAt
		}
		p.UpdatedAt = firstStr(p.UpdatedAt, doc.UpdatedAt)
		s.hydrateNovelProjectFromAssetKit(&p)
		if norm := NormalizeNovelProject(&p); norm != nil {
			out = append(out, norm)
		}
	}
	return out
}

func (s *Server) findNovelProjectByBookOrTitle(bookID, title string) *NovelProject {
	if s.DB == nil {
		return nil
	}
	cleanBID := strings.TrimSpace(bookID)
	cleanTitle := strings.Trim(strings.TrimSpace(title), "《》 ")
	if cleanTitle == "烬雪断簪录" {
		cleanTitle = ""
	}
	if cleanBID == "" && cleanTitle == "" {
		return nil
	}
	var titleMatch *NovelProject
	for _, norm := range s.listNovelProjects() {
		if cleanBID != "" && strings.EqualFold(strings.TrimSpace(norm.BookID), cleanBID) {
			return norm
		}
		if titleMatch == nil && cleanTitle != "" {
			pt := strings.Trim(strings.TrimSpace(norm.Title), "《》 ")
			if pt != "" && strings.EqualFold(pt, cleanTitle) {
				titleMatch = norm
			}
		}
	}
	return titleMatch
}

func (s *Server) loadNovelProject(id string) (*NovelProject, error) {
	id = strings.TrimSpace(id)
	if id == "" || s.DB == nil {
		return nil, store.ErrNotFound
	}
	s.EnsureAssetKitsMigrated()
	doc, err := s.DB.GetDoc(novelProjectDocKind, id)
	if err != nil {
		return nil, err
	}
	var proj NovelProject
	if err := json.Unmarshal(doc.Data, &proj); err != nil {
		return nil, err
	}
	proj.ID = doc.ID
	if proj.CreatedAt == "" {
		proj.CreatedAt = doc.CreatedAt
	}
	proj.UpdatedAt = doc.UpdatedAt
	s.hydrateNovelProjectFromAssetKit(&proj)
	return NormalizeNovelProject(&proj), nil
}

func (s *Server) saveNovelProjectDoc(proj *NovelProject) (*NovelProject, error) {
	norm := NormalizeNovelProject(proj)
	if norm == nil {
		return nil, bad("无效的小说项目数据")
	}
	if norm.ID == "" {
		norm.ID = "np_" + newShortID()
	}
	norm.Vault.ProjectID = norm.ID
	now := time.Now().UTC().Format(time.RFC3339)
	if norm.CreatedAt == "" {
		norm.CreatedAt = now
	}
	norm.UpdatedAt = now
	if err := s.syncNovelProjectToAssetKit(norm); err != nil {
		return nil, err
	}
	raw, err := marshalPersistedNovelProject(norm)
	if err != nil {
		return nil, err
	}
	doc := store.Doc{
		ID:    norm.ID,
		Kind:  novelProjectDocKind,
		Name:  norm.Title,
		Data:  raw,
		Dirty: false,
	}
	if err := s.DB.PutDoc(&doc); err != nil {
		return nil, err
	}
	return norm, nil
}

// ---------- NovelProject HTTP Handlers (#329, #330, #331) ----------

func (s *Server) canvasNovelProjectList(w http.ResponseWriter, r *http.Request) (any, error) {
	var items []map[string]any
	for _, norm := range s.listNovelProjects() {
		items = append(items, map[string]any{
			"id":             norm.ID,
			"assetKitId":     norm.AssetKitID,
			"title":          norm.Title,
			"genre":          norm.Genre,
			"eraSpec":        norm.EraSpec,
			"style":          norm.Style,
			"narrativePov":   norm.NarrativePOV,
			"adaptStyle":     norm.AdaptStyle,
			"bookId":         norm.BookID,
			"chapterCount":   len(norm.Chapters),
			"characterCount": len(norm.Vault.Characters),
			"propCount":      len(norm.Vault.Props),
			"sceneCount":     len(norm.Vault.Scenes),
			"chapters":       norm.Chapters,
			"updatedAt":      norm.UpdatedAt,
		})
	}
	if items == nil {
		items = []map[string]any{}
	}
	return map[string]any{"items": items}, nil
}

// backfillHistoricalVoicesIntoBible scans saved NovelBible, XHSBatch, and Canvas docs for the
// same book (by bookID or title) and fills any blank character/look/narrator voice settings so
// voices configured in earlier chapters (before Vault sync) are automatically recovered (#355).
func (s *Server) backfillHistoricalVoicesIntoBible(bookID, bookTitle string, target *NovelBible) bool {
	if s == nil || s.DB == nil || target == nil {
		return false
	}
	cleanBID := strings.TrimSpace(bookID)
	cleanTitle := strings.TrimSpace(firstStr(bookTitle, target.Title))
	if cleanBID == "" && cleanTitle == "" {
		return false
	}
	isSameTitle := func(t string) bool {
		ct := strings.Trim(strings.TrimSpace(t), "《》 ")
		wt := strings.Trim(cleanTitle, "《》 ")
		return ct != "" && wt != "" && ct != "烬雪断簪录" && strings.EqualFold(ct, wt)
	}

	var donorBibles []*NovelBible

	// 1. Saved NovelBible docs
	if docs, err := s.DB.ListDocs(novelBibleDocKind, false); err == nil {
		for _, d := range docs {
			var nb NovelBible
			if json.Unmarshal(d.Data, &nb) == nil && isSameTitle(nb.Title) {
				donorBibles = append(donorBibles, &nb)
			}
		}
	}
	// 2. XHSBatch docs (often updated during video render via resolveEffectiveNovelBible!)
	if docs, err := s.DB.ListDocs(xhsBatchDocKind, false); err == nil {
		for _, d := range docs {
			var b XHSBatchDoc
			if json.Unmarshal(d.Data, &b) == nil {
				sameBookID := cleanBID != "" && b.NovelAutopilot != nil && strings.TrimSpace(b.NovelAutopilot.BookID) == cleanBID
				sameTitle := (b.NovelBible != nil && isSameTitle(b.NovelBible.Title)) || isSameTitle(b.Title)
				if sameBookID || sameTitle {
					if b.NovelBible != nil {
						cp := *b.NovelBible
						cp.Style = firstStr(strings.TrimSpace(cp.Style), strings.TrimSpace(b.VisualConfig.Style1))
						donorBibles = append(donorBibles, &cp)
					} else if st := strings.TrimSpace(b.VisualConfig.Style1); st != "" {
						donorBibles = append(donorBibles, &NovelBible{Style: st})
					}
				}
			}
		}
	}
	// 3. Saved Canvas docs containing novel_bible / novel_book / novel_director nodes
	if docs, err := s.DB.ListDocs("canvas", false); err == nil {
		for _, d := range docs {
			var raw struct {
				Nodes []json.RawMessage `json:"nodes"`
			}
			if json.Unmarshal(d.Data, &raw) != nil {
				continue
			}
			matchedBook := false
			var foundBible *NovelBible
			canvasBookStyle := ""
			canvasBibleStyle := ""
			canvasDirStyle := ""
			for _, nRaw := range raw.Nodes {
				var hdr struct {
					Type       string `json:"type"`
					BookID     string `json:"bookId"`
					NovelTitle string `json:"novelTitle"`
					Style      string `json:"style"`
					Style1     string `json:"style1"`
				}
				if json.Unmarshal(nRaw, &hdr) != nil {
					continue
				}
				if (cleanBID != "" && hdr.BookID == cleanBID) || isSameTitle(hdr.NovelTitle) {
					matchedBook = true
				}
				if hdr.Type == "novel_book" && strings.TrimSpace(hdr.Style) != "" {
					canvasBookStyle = strings.TrimSpace(hdr.Style)
				}
				if hdr.Type == "novel_director" && strings.TrimSpace(hdr.Style1) != "" {
					canvasDirStyle = strings.TrimSpace(hdr.Style1)
				}
				if hdr.Type == "novel_bible" {
					var nbNode struct {
						NovelTitle           string           `json:"novelTitle"`
						Style                string           `json:"style"`
						NarratorMode         string           `json:"narratorMode"`
						NarratorCharacterID  string           `json:"narratorCharacterId"`
						NarratorVoiceID      string           `json:"narratorVoiceId"`
						NarratorVoicePrompt  string           `json:"narratorVoicePrompt"`
						NarratorAuditionLine string           `json:"narratorAuditionLine"`
						Characters           []NovelCharacter `json:"characters"`
					}
					if json.Unmarshal(nRaw, &nbNode) == nil {
						if strings.TrimSpace(nbNode.Style) != "" {
							canvasBibleStyle = strings.TrimSpace(nbNode.Style)
						}
						if len(nbNode.Characters) > 0 {
							foundBible = &NovelBible{
								Title:                nbNode.NovelTitle,
								Style:                strings.TrimSpace(nbNode.Style),
								NarratorMode:         nbNode.NarratorMode,
								NarratorCharacterID:  nbNode.NarratorCharacterID,
								NarratorVoiceID:      nbNode.NarratorVoiceID,
								NarratorVoicePrompt:  nbNode.NarratorVoicePrompt,
								NarratorAuditionLine: nbNode.NarratorAuditionLine,
								Characters:           nbNode.Characters,
							}
						}
					}
				}
			}
			canvasStyle := firstStr(canvasBibleStyle, canvasBookStyle, canvasDirStyle)
			if matchedBook {
				if foundBible != nil {
					if strings.TrimSpace(foundBible.Style) == "" && canvasStyle != "" {
						foundBible.Style = canvasStyle
					}
					donorBibles = append(donorBibles, foundBible)
				} else if canvasStyle != "" {
					donorBibles = append(donorBibles, &NovelBible{Style: canvasStyle})
				}
			}
		}
	}

	changed := false
	for _, donor := range donorBibles {
		if donor == nil {
			continue
		}
		if strings.TrimSpace(target.Style) == "" && strings.TrimSpace(donor.Style) != "" {
			target.Style = strings.TrimSpace(donor.Style)
			changed = true
		}
		if target.NarratorMode != "character" && donor.NarratorMode == "character" && strings.TrimSpace(donor.NarratorCharacterID) != "" {
			// Resolve donor character name so ID differences across canvases still bind accurately!
			boundName := ""
			for _, dc := range donor.Characters {
				if dc.ID == donor.NarratorCharacterID || strings.EqualFold(dc.Name, donor.NarratorCharacterID) {
					boundName = strings.TrimSpace(dc.Name)
					break
				}
			}
			matchedTargetID := ""
			for _, tc := range target.Characters {
				if (boundName != "" && strings.EqualFold(strings.TrimSpace(tc.Name), boundName)) || tc.ID == donor.NarratorCharacterID {
					matchedTargetID = tc.ID
					break
				}
			}
			if matchedTargetID != "" {
				target.NarratorMode = "character"
				target.NarratorCharacterID = matchedTargetID
				changed = true
			}
		}
		if target.NarratorVoicePrompt == "" && strings.TrimSpace(donor.NarratorVoicePrompt) != "" {
			target.NarratorVoicePrompt = strings.TrimSpace(donor.NarratorVoicePrompt)
			changed = true
		}
		if target.NarratorVoiceID == "" && strings.TrimSpace(donor.NarratorVoiceID) != "" {
			target.NarratorVoiceID = strings.TrimSpace(donor.NarratorVoiceID)
			changed = true
		}
		if target.NarratorAuditionLine == "" && strings.TrimSpace(donor.NarratorAuditionLine) != "" {
			target.NarratorAuditionLine = strings.TrimSpace(donor.NarratorAuditionLine)
			changed = true
		}

		for tIdx := range target.Characters {
			tc := &target.Characters[tIdx]
			tName := strings.TrimSpace(tc.Name)
			if tName == "" {
				continue
			}
			for _, dc := range donor.Characters {
				same := strings.EqualFold(strings.TrimSpace(dc.Name), tName)
				if !same {
					for _, al := range tc.Aliases {
						if strings.EqualFold(strings.TrimSpace(al), strings.TrimSpace(dc.Name)) {
							same = true
							break
						}
					}
				}
				if !same {
					continue
				}
				if tc.VoicePrompt == "" && strings.TrimSpace(dc.VoicePrompt) != "" {
					tc.VoicePrompt = strings.TrimSpace(dc.VoicePrompt)
					changed = true
				}
				if tc.VoiceID == "" && strings.TrimSpace(dc.VoiceID) != "" {
					tc.VoiceID = strings.TrimSpace(dc.VoiceID)
					changed = true
				}
				if tc.AuditionLine == "" && strings.TrimSpace(dc.AuditionLine) != "" {
					tc.AuditionLine = strings.TrimSpace(dc.AuditionLine)
					changed = true
				}
				for lIdx := range tc.Looks {
					tl := &tc.Looks[lIdx]
					for _, dl := range dc.Looks {
						if strings.EqualFold(tl.Label, dl.Label) || strings.EqualFold(tl.ID, dl.ID) {
							if tl.VoicePrompt == "" && strings.TrimSpace(dl.VoicePrompt) != "" {
								tl.VoicePrompt = strings.TrimSpace(dl.VoicePrompt)
								changed = true
							}
							if tl.VoiceID == "" && strings.TrimSpace(dl.VoiceID) != "" {
								tl.VoiceID = strings.TrimSpace(dl.VoiceID)
								changed = true
							}
							if tl.AuditionLine == "" && strings.TrimSpace(dl.AuditionLine) != "" {
								tl.AuditionLine = strings.TrimSpace(dl.AuditionLine)
								changed = true
							}
						}
					}
				}
			}
		}
	}
	return changed
}

func (s *Server) canvasNovelProjectGet(w http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	proj, err := s.loadNovelProject(id)
	if err != nil {
		return nil, notFound("未找到该小说连载项目")
	}
	backfilled := s.backfillHistoricalVoicesIntoBible(proj.BookID, proj.Title, &proj.Vault)
	if strings.TrimSpace(proj.Style) == "" && strings.TrimSpace(proj.Vault.Style) != "" {
		proj.Style = strings.TrimSpace(proj.Vault.Style)
		backfilled = true
	}
	if backfilled {
		if saved, sErr := s.saveNovelProjectDoc(proj); sErr == nil {
			proj = saved
		}
	}
	return map[string]any{"project": proj}, nil
}

func (s *Server) canvasNovelProjectSave(w http.ResponseWriter, r *http.Request) (any, error) {
	var in NovelProject
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	s.novelProjMu.Lock()
	defer s.novelProjMu.Unlock()
	if strings.TrimSpace(in.ID) != "" {
		if existing, err := s.loadNovelProject(in.ID); err == nil && existing != nil {
			in.CreatedAt = existing.CreatedAt
			if strings.TrimSpace(in.AssetKitID) == "" {
				in.AssetKitID = existing.AssetKitID
			}
			if len(in.Vault.Characters) == 0 && len(in.Vault.Props) == 0 && len(in.Vault.Scenes) == 0 {
				in.Vault = existing.Vault
			} else {
				mergedV := mergeBibleIntoNovelVault(&existing.Vault, &in.Vault)
				if mergedV != nil {
					in.Vault = *mergedV
				}
			}
			if len(in.Chapters) == 0 {
				in.Chapters = existing.Chapters
			}
		}
	}
	saved, err := s.saveNovelProjectDoc(&in)
	if err != nil {
		return nil, err
	}
	return map[string]any{"project": saved}, nil
}

func (s *Server) canvasNovelProjectSyncChapter(w http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	var req struct {
		Chapter      NovelProjectChapter `json:"chapter"`
		ChapterBible *NovelBible         `json:"chapterBible"`
		Style        string              `json:"style"`
		EraSpec      string              `json:"eraSpec"`
		WorldSummary string              `json:"worldSummary"`
		BookID       string              `json:"bookId"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	s.novelProjMu.Lock()
	defer s.novelProjMu.Unlock()
	proj, err := s.loadNovelProject(id)
	if err != nil {
		return nil, notFound("未找到该小说连载项目")
	}

	if strings.TrimSpace(req.Style) != "" {
		proj.Style = strings.TrimSpace(req.Style)
		proj.Vault.Style = proj.Style
	}
	if strings.TrimSpace(req.EraSpec) != "" {
		proj.EraSpec = strings.TrimSpace(req.EraSpec)
	}
	if strings.TrimSpace(req.WorldSummary) != "" {
		proj.WorldSummary = strings.TrimSpace(req.WorldSummary)
	}
	if strings.TrimSpace(req.BookID) != "" {
		proj.BookID = strings.TrimSpace(req.BookID)
	}

	if req.ChapterBible != nil {
		mergedV := mergeBibleIntoNovelVault(&proj.Vault, req.ChapterBible)
		if mergedV != nil {
			proj.Vault = *mergedV
		}
		if len(req.Chapter.ActiveCharacterIDs) == 0 {
			for _, c := range req.ChapterBible.Characters {
				req.Chapter.ActiveCharacterIDs = append(req.Chapter.ActiveCharacterIDs, c.ID)
			}
		}
		if len(req.Chapter.ActivePropIDs) == 0 {
			for _, p := range req.ChapterBible.Props {
				req.Chapter.ActivePropIDs = append(req.Chapter.ActivePropIDs, p.ID)
			}
		}
		if len(req.Chapter.ActiveSceneIDs) == 0 {
			for _, sc := range req.ChapterBible.Scenes {
				req.Chapter.ActiveSceneIDs = append(req.Chapter.ActiveSceneIDs, sc.ID)
			}
		}
	}

	ch := req.Chapter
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
	if req.ChapterBible != nil {
		scopedSnap := buildScopedActiveChapterBible(&proj.Vault, req.ChapterBible)
		ch.ChapterBible = scopedSnap
	}
	ch.UpdatedAt = time.Now().UTC().Format(time.RFC3339)

	replaced := false
	for i := range proj.Chapters {
		ex := &proj.Chapters[i]
		sameSeg := ch.SegmentIndex != nil && ex.SegmentIndex != nil && *ch.SegmentIndex == *ex.SegmentIndex
		sameIdentity := sameSeg ||
			(ch.SegmentIndex == nil && ex.SegmentIndex == nil && (ex.ID == ch.ID || ex.Seq == ch.Seq)) ||
			(ch.SegmentIndex != nil && ex.SegmentIndex == nil && ex.Seq == *ch.SegmentIndex+1) ||
			(ch.SegmentIndex == nil && ex.SegmentIndex != nil && ch.Seq == *ex.SegmentIndex+1)
		if sameIdentity {
			if ch.CanvasID == "" {
				ch.CanvasID = ex.CanvasID
			}
			if ch.BatchID == "" && len(ch.Episodes) > 0 {
				ch.BatchID = ex.BatchID
			}
			if ch.HandoffSummary == "" {
				ch.HandoffSummary = ex.HandoffSummary
			}
			if len(ch.Episodes) == 0 && len(ex.Episodes) > 0 {
				ch.Episodes = ex.Episodes
				if ch.StoryCore == "" {
					ch.StoryCore = ex.StoryCore
				}
				if ch.PacingReason == "" {
					ch.PacingReason = ex.PacingReason
				}
			}
			if ch.ChapterBible == nil && ex.ChapterBible != nil {
				ch.ChapterBible = ex.ChapterBible
			}
			if len(ch.LookAssignments) == 0 && len(ex.LookAssignments) > 0 {
				ch.LookAssignments = cloneStringMap(ex.LookAssignments)
			}
			if len(ch.LookDirectives) == 0 && len(ex.LookDirectives) > 0 {
				ch.LookDirectives = append([]ChapterLookDirective(nil), ex.LookDirectives...)
			}
			if ch.EndState == nil && ex.EndState != nil {
				ch.EndState = cloneChapterContinuityState(ex.EndState)
			}
			if ch.DecomposedAt == "" && ex.DecomposedAt != "" {
				ch.DecomposedAt = ex.DecomposedAt
			}
			if ch.DecomposedTextSig == "" && ex.DecomposedTextSig != "" {
				ch.DecomposedTextSig = ex.DecomposedTextSig
			}
			if len(ch.DecomposedCharacters) == 0 && len(ex.DecomposedCharacters) > 0 {
				ch.DecomposedCharacters = cleanStringList(ex.DecomposedCharacters, 36)
			}
			if len(ch.DecomposedProps) == 0 && len(ex.DecomposedProps) > 0 {
				ch.DecomposedProps = cleanStringList(ex.DecomposedProps, 24)
			}
			if len(ch.DecomposedScenes) == 0 && len(ex.DecomposedScenes) > 0 {
				ch.DecomposedScenes = cleanStringList(ex.DecomposedScenes, 24)
			}
			proj.Chapters[i] = ch
			replaced = true
			break
		}
	}
	if !replaced {
		proj.Chapters = append(proj.Chapters, ch)
	}
	sort.SliceStable(proj.Chapters, func(i, j int) bool {
		return proj.Chapters[i].Seq < proj.Chapters[j].Seq
	})

	saved, err := s.saveNovelProjectDoc(proj)
	if err != nil {
		return nil, err
	}
	var hydrated *NovelBible
	if req.ChapterBible != nil {
		hydrated = buildScopedActiveChapterBible(&saved.Vault, req.ChapterBible)
	}
	return map[string]any{
		"project":      saved,
		"chapterBible": hydrated,
	}, nil
}

func removeAssetFromNovelBible(b *NovelBible, kind, id, name string) (removedIDs []string, removedNames []string, removed bool) {
	if b == nil {
		return nil, nil, false
	}
	wantID := strings.ToLower(strings.TrimSpace(id))
	wantName := strings.ToLower(strings.TrimSpace(name))
	if wantID == "" && wantName == "" {
		return nil, nil, false
	}
	matches := func(itemID, itemName string) bool {
		if wantID != "" && strings.ToLower(strings.TrimSpace(itemID)) == wantID {
			return true
		}
		if wantName != "" && strings.ToLower(strings.TrimSpace(itemName)) == wantName {
			return true
		}
		return false
	}
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "character", "characters":
		kept := make([]NovelCharacter, 0, len(b.Characters))
		for _, c := range b.Characters {
			if matches(c.ID, c.Name) {
				removed = true
				if strings.TrimSpace(c.ID) != "" {
					removedIDs = append(removedIDs, strings.TrimSpace(c.ID))
				}
				if strings.TrimSpace(c.Name) != "" {
					removedNames = append(removedNames, strings.TrimSpace(c.Name))
				}
				for _, al := range c.Aliases {
					if a := strings.TrimSpace(al); a != "" {
						removedNames = append(removedNames, a)
					}
				}
				continue
			}
			kept = append(kept, c)
		}
		b.Characters = kept
		if removed && b.NarratorMode == "character" {
			nar := strings.ToLower(strings.TrimSpace(b.NarratorCharacterID))
			if nar != "" && (nar == wantID || nar == wantName || containsFold(removedIDs, nar) || containsFold(removedNames, nar)) {
				b.NarratorCharacterID = ""
				b.NarratorMode = "custom"
			}
		}
	case "prop", "props":
		kept := make([]NovelProp, 0, len(b.Props))
		for _, p := range b.Props {
			if matches(p.ID, p.Name) {
				removed = true
				if strings.TrimSpace(p.ID) != "" {
					removedIDs = append(removedIDs, strings.TrimSpace(p.ID))
				}
				if strings.TrimSpace(p.Name) != "" {
					removedNames = append(removedNames, strings.TrimSpace(p.Name))
				}
				for _, al := range p.Aliases {
					if a := strings.TrimSpace(al); a != "" {
						removedNames = append(removedNames, a)
					}
				}
				continue
			}
			kept = append(kept, p)
		}
		b.Props = kept
	case "scene", "scenes":
		kept := make([]NovelScene, 0, len(b.Scenes))
		for _, sc := range b.Scenes {
			if matches(sc.ID, sc.Name) {
				removed = true
				if strings.TrimSpace(sc.ID) != "" {
					removedIDs = append(removedIDs, strings.TrimSpace(sc.ID))
				}
				if strings.TrimSpace(sc.Name) != "" {
					removedNames = append(removedNames, strings.TrimSpace(sc.Name))
				}
				continue
			}
			kept = append(kept, sc)
		}
		b.Scenes = kept
	}
	return removedIDs, removedNames, removed
}

func containsFold(list []string, targetLower string) bool {
	for _, s := range list {
		if strings.ToLower(strings.TrimSpace(s)) == targetLower {
			return true
		}
	}
	return false
}

func filterOutFold(list []string, dropSet map[string]bool) []string {
	if len(list) == 0 || len(dropSet) == 0 {
		return list
	}
	out := make([]string, 0, len(list))
	for _, s := range list {
		if dropSet[strings.ToLower(strings.TrimSpace(s))] {
			continue
		}
		out = append(out, s)
	}
	return out
}

func unbindAssetRefInNovelBible(b *NovelBible, kind, id, name, lookID string) int {
	if b == nil {
		return 0
	}
	wantID := strings.ToLower(strings.TrimSpace(id))
	wantName := strings.ToLower(strings.TrimSpace(name))
	wantLook := strings.ToLower(strings.TrimSpace(lookID))
	matches := func(itemID, itemName string) bool {
		if wantID != "" && strings.ToLower(strings.TrimSpace(itemID)) == wantID {
			return true
		}
		if wantName != "" && strings.ToLower(strings.TrimSpace(itemName)) == wantName {
			return true
		}
		return false
	}
	cleared := 0
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "character", "characters":
		for i := range b.Characters {
			c := &b.Characters[i]
			if !matches(c.ID, c.Name) {
				continue
			}
			if len(c.Looks) > 0 {
				for j := range c.Looks {
					lk := &c.Looks[j]
					if wantLook == "" || wantLook == "*" || strings.ToLower(strings.TrimSpace(lk.ID)) == wantLook || strings.ToLower(strings.TrimSpace(c.ActiveLookID)) == strings.ToLower(strings.TrimSpace(lk.ID)) {
						if len(lk.RefSpecs) > 0 {
							lk.RefSpecs = nil
							cleared++
						}
					}
				}
			}
			if len(c.RefSpecs) > 0 && (wantLook == "" || wantLook == "*" || strings.ToLower(strings.TrimSpace(c.ActiveLookID)) == wantLook) {
				c.RefSpecs = nil
				if cleared == 0 {
					cleared++
				}
			}
		}
	case "prop", "props":
		for i := range b.Props {
			if matches(b.Props[i].ID, b.Props[i].Name) && len(b.Props[i].RefSpecs) > 0 {
				b.Props[i].RefSpecs = nil
				cleared++
			}
		}
	case "scene", "scenes":
		for i := range b.Scenes {
			sc := &b.Scenes[i]
			if !matches(sc.ID, sc.Name) {
				continue
			}
			if len(sc.RefSpecs) > 0 {
				sc.RefSpecs = nil
				cleared++
			}
			for j := range sc.Variants {
				if len(sc.Variants[j].RefSpecs) > 0 {
					sc.Variants[j].RefSpecs = nil
					cleared++
				}
			}
		}
	}
	return cleared
}

func clearAllRefsInNovelBible(b *NovelBible, onlyCharIDs, onlyPropIDs, onlySceneIDs map[string]bool) int {
	if b == nil {
		return 0
	}
	cleared := 0
	for i := range b.Characters {
		c := &b.Characters[i]
		if len(onlyCharIDs) > 0 && !onlyCharIDs[strings.ToLower(strings.TrimSpace(c.ID))] {
			continue
		}
		if len(c.RefSpecs) > 0 {
			c.RefSpecs = nil
			cleared++
		}
		for j := range c.Looks {
			if len(c.Looks[j].RefSpecs) > 0 {
				c.Looks[j].RefSpecs = nil
				cleared++
			}
		}
	}
	for i := range b.Props {
		p := &b.Props[i]
		if len(onlyPropIDs) > 0 && !onlyPropIDs[strings.ToLower(strings.TrimSpace(p.ID))] {
			continue
		}
		if len(p.RefSpecs) > 0 {
			p.RefSpecs = nil
			cleared++
		}
	}
	for i := range b.Scenes {
		sc := &b.Scenes[i]
		if len(onlySceneIDs) > 0 && !onlySceneIDs[strings.ToLower(strings.TrimSpace(sc.ID))] {
			continue
		}
		if len(sc.RefSpecs) > 0 {
			sc.RefSpecs = nil
			cleared++
		}
		for j := range sc.Variants {
			if len(sc.Variants[j].RefSpecs) > 0 {
				sc.Variants[j].RefSpecs = nil
				cleared++
			}
		}
	}
	return cleared
}

func isAssetDeletedInProject(proj *NovelProject, kind, name string, aliases []string) bool {
	if proj == nil {
		return false
	}
	var list []string
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "character", "characters":
		list = proj.DeletedCharacters
	case "prop", "props":
		list = proj.DeletedProps
	case "scene", "scenes":
		list = proj.DeletedScenes
	}
	if len(list) == 0 {
		return false
	}
	blocked := map[string]bool{}
	for _, x := range list {
		if k := strings.ToLower(strings.TrimSpace(x)); k != "" {
			blocked[k] = true
		}
	}
	if k := strings.ToLower(strings.TrimSpace(name)); k != "" && blocked[k] {
		return true
	}
	for _, al := range aliases {
		if k := strings.ToLower(strings.TrimSpace(al)); k != "" && blocked[k] {
			return true
		}
	}
	return false
}

// filterBibleExcludingDeleted drops any character/prop/scene whose name or alias
// was explicitly deleted by the user in this NovelProject so re-analyzing a chapter
// never resurrects deleted assets (#403).
func filterBibleExcludingDeleted(proj *NovelProject, b *NovelBible) *NovelBible {
	if proj == nil || b == nil {
		return b
	}
	if len(proj.DeletedCharacters) == 0 && len(proj.DeletedProps) == 0 && len(proj.DeletedScenes) == 0 {
		return b
	}
	cp := *b
	if len(proj.DeletedCharacters) > 0 && len(cp.Characters) > 0 {
		kept := make([]NovelCharacter, 0, len(cp.Characters))
		for _, c := range cp.Characters {
			if isAssetDeletedInProject(proj, "character", c.Name, c.Aliases) {
				continue
			}
			kept = append(kept, c)
		}
		cp.Characters = kept
	}
	if len(proj.DeletedProps) > 0 && len(cp.Props) > 0 {
		kept := make([]NovelProp, 0, len(cp.Props))
		for _, p := range cp.Props {
			if isAssetDeletedInProject(proj, "prop", p.Name, p.Aliases) {
				continue
			}
			kept = append(kept, p)
		}
		cp.Props = kept
	}
	if len(proj.DeletedScenes) > 0 && len(cp.Scenes) > 0 {
		kept := make([]NovelScene, 0, len(cp.Scenes))
		for _, sc := range cp.Scenes {
			if isAssetDeletedInProject(proj, "scene", sc.Name, nil) {
				continue
			}
			kept = append(kept, sc)
		}
		cp.Scenes = kept
	}
	return &cp
}

func unblockDeletedAssetNames(proj *NovelProject, b *NovelBible) {
	if proj == nil || b == nil {
		return
	}
	if len(proj.DeletedCharacters) > 0 && len(b.Characters) > 0 {
		drop := map[string]bool{}
		for _, c := range b.Characters {
			if k := strings.ToLower(strings.TrimSpace(c.Name)); k != "" {
				drop[k] = true
			}
			for _, al := range c.Aliases {
				if k := strings.ToLower(strings.TrimSpace(al)); k != "" {
					drop[k] = true
				}
			}
		}
		proj.DeletedCharacters = filterOutFold(proj.DeletedCharacters, drop)
	}
	if len(proj.DeletedProps) > 0 && len(b.Props) > 0 {
		drop := map[string]bool{}
		for _, p := range b.Props {
			if k := strings.ToLower(strings.TrimSpace(p.Name)); k != "" {
				drop[k] = true
			}
		}
		proj.DeletedProps = filterOutFold(proj.DeletedProps, drop)
	}
	if len(proj.DeletedScenes) > 0 && len(b.Scenes) > 0 {
		drop := map[string]bool{}
		for _, sc := range b.Scenes {
			if k := strings.ToLower(strings.TrimSpace(sc.Name)); k != "" {
				drop[k] = true
			}
		}
		proj.DeletedScenes = filterOutFold(proj.DeletedScenes, drop)
	}
}

// canvasNovelProjectDeleteAsset permanently removes a character/prop/scene from the
// NovelProject Vault & chapter records (or unbinds its turnaround RefSpecs) so deleted
// assets never resurrect on subsequent sync/hydrate/analyze (#402, #403).
func (s *Server) canvasNovelProjectDeleteAsset(w http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	var req struct {
		Kind          string `json:"kind"`
		ID            string `json:"id"`
		Name          string `json:"name"`
		Scope         string `json:"scope"` // "project" (default) | "chapter"
		SegmentIndex  *int   `json:"segmentIndex"`
		UnbindRefOnly bool   `json:"unbindRefOnly"`
		ClearDeleted  bool   `json:"clearDeleted"`
		ClearAll      bool   `json:"clearAll"`
		LookID        string `json:"lookId"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	s.novelProjMu.Lock()
	defer s.novelProjMu.Unlock()
	proj, err := s.loadNovelProject(id)
	if err != nil {
		return nil, notFound("未找到该小说连载项目")
	}
	if req.ClearAll {
		scope := strings.ToLower(strings.TrimSpace(req.Scope))
		if scope == "chapter" && req.SegmentIndex != nil {
			for i := range proj.Chapters {
				ch := &proj.Chapters[i]
				sameSeg := (ch.SegmentIndex != nil && *ch.SegmentIndex == *req.SegmentIndex) ||
					(ch.SegmentIndex == nil && ch.Seq == *req.SegmentIndex+1)
				if !sameSeg {
					continue
				}
				ch.ActiveCharacterIDs = nil
				ch.ActivePropIDs = nil
				ch.ActiveSceneIDs = nil
				ch.LookAssignments = nil
				ch.LookDirectives = nil
				if ch.ChapterBible != nil {
					ch.ChapterBible.Characters = nil
					ch.ChapterBible.Props = nil
					ch.ChapterBible.Scenes = nil
					ch.ChapterBible.LookDirectives = nil
				}
			}
		} else {
			proj.Vault.Characters = nil
			proj.Vault.Props = nil
			proj.Vault.Scenes = nil
			proj.Vault.LookDirectives = nil
			for i := range proj.Chapters {
				ch := &proj.Chapters[i]
				ch.ActiveCharacterIDs = nil
				ch.ActivePropIDs = nil
				ch.ActiveSceneIDs = nil
				ch.LookAssignments = nil
				ch.LookDirectives = nil
				if ch.ChapterBible != nil {
					ch.ChapterBible.Characters = nil
					ch.ChapterBible.Props = nil
					ch.ChapterBible.Scenes = nil
					ch.ChapterBible.LookDirectives = nil
				}
			}
		}
		saved, sErr := s.saveNovelProjectDoc(proj)
		if sErr != nil {
			return nil, sErr
		}
		return map[string]any{"ok": true, "clearedAll": true, "project": saved}, nil
	}
	if req.ClearDeleted {
		switch strings.ToLower(strings.TrimSpace(req.Kind)) {
		case "character", "characters":
			proj.DeletedCharacters = nil
		case "prop", "props":
			proj.DeletedProps = nil
		case "scene", "scenes":
			proj.DeletedScenes = nil
		default:
			proj.DeletedCharacters = nil
			proj.DeletedProps = nil
			proj.DeletedScenes = nil
		}
		saved, sErr := s.saveNovelProjectDoc(proj)
		if sErr != nil {
			return nil, sErr
		}
		return map[string]any{"ok": true, "project": saved}, nil
	}
	kind := strings.ToLower(strings.TrimSpace(req.Kind))
	if kind != "character" && kind != "characters" && kind != "prop" && kind != "props" && kind != "scene" && kind != "scenes" {
		return nil, bad("无效的资产类型（应为 character / prop / scene）")
	}
	if strings.TrimSpace(req.ID) == "" && strings.TrimSpace(req.Name) == "" {
		return nil, bad("缺少要删除的资产 ID 或名称")
	}

	if req.UnbindRefOnly {
		cleared := unbindAssetRefInNovelBible(&proj.Vault, kind, req.ID, req.Name, req.LookID)
		for i := range proj.Chapters {
			if proj.Chapters[i].ChapterBible != nil {
				cleared += unbindAssetRefInNovelBible(proj.Chapters[i].ChapterBible, kind, req.ID, req.Name, req.LookID)
			}
		}
		saved, sErr := s.saveNovelProjectDoc(proj)
		if sErr != nil {
			return nil, sErr
		}
		return map[string]any{"ok": true, "cleared": cleared, "project": saved}, nil
	}

	scope := strings.ToLower(strings.TrimSpace(req.Scope))
	if scope == "" {
		scope = "project"
	}
	dropSet := map[string]bool{}
	if v := strings.ToLower(strings.TrimSpace(req.ID)); v != "" {
		dropSet[v] = true
	}
	if v := strings.ToLower(strings.TrimSpace(req.Name)); v != "" {
		dropSet[v] = true
	}

	removed := false
	var tombstoneNames []string
	if nm := strings.TrimSpace(req.Name); nm != "" {
		tombstoneNames = append(tombstoneNames, nm)
	}
	if scope == "project" {
		rIDs, rNames, ok := removeAssetFromNovelBible(&proj.Vault, kind, req.ID, req.Name)
		if ok {
			removed = true
		}
		for _, x := range rIDs {
			dropSet[strings.ToLower(x)] = true
		}
		for _, x := range rNames {
			dropSet[strings.ToLower(x)] = true
			tombstoneNames = append(tombstoneNames, x)
		}
		switch kind {
		case "character", "characters":
			proj.DeletedCharacters = cleanStringList(append(proj.DeletedCharacters, tombstoneNames...), 120)
		case "prop", "props":
			proj.DeletedProps = cleanStringList(append(proj.DeletedProps, tombstoneNames...), 120)
		case "scene", "scenes":
			proj.DeletedScenes = cleanStringList(append(proj.DeletedScenes, tombstoneNames...), 120)
		}
	}

	for i := range proj.Chapters {
		ch := &proj.Chapters[i]
		if scope == "chapter" && req.SegmentIndex != nil {
			if ch.SegmentIndex == nil || *ch.SegmentIndex != *req.SegmentIndex {
				continue
			}
		}
		if ch.ChapterBible != nil {
			if _, _, ok := removeAssetFromNovelBible(ch.ChapterBible, kind, req.ID, req.Name); ok {
				removed = true
			}
		}
		switch kind {
		case "character", "characters":
			ch.ActiveCharacterIDs = filterOutFold(ch.ActiveCharacterIDs, dropSet)
			if scope == "project" {
				ch.DecomposedCharacters = filterOutFold(ch.DecomposedCharacters, dropSet)
			}
			if len(ch.LookAssignments) > 0 {
				for k := range ch.LookAssignments {
					if dropSet[strings.ToLower(strings.TrimSpace(k))] {
						delete(ch.LookAssignments, k)
					}
				}
			}
			if len(ch.LookDirectives) > 0 {
				keptDirs := make([]ChapterLookDirective, 0, len(ch.LookDirectives))
				for _, d := range ch.LookDirectives {
					if dropSet[strings.ToLower(strings.TrimSpace(d.CharacterID))] || dropSet[strings.ToLower(strings.TrimSpace(d.CharacterName))] {
						continue
					}
					keptDirs = append(keptDirs, d)
				}
				ch.LookDirectives = keptDirs
			}
		case "prop", "props":
			ch.ActivePropIDs = filterOutFold(ch.ActivePropIDs, dropSet)
			if scope == "project" {
				ch.DecomposedProps = filterOutFold(ch.DecomposedProps, dropSet)
			}
		case "scene", "scenes":
			ch.ActiveSceneIDs = filterOutFold(ch.ActiveSceneIDs, dropSet)
			if scope == "project" {
				ch.DecomposedScenes = filterOutFold(ch.DecomposedScenes, dropSet)
			}
		}
	}

	saved, sErr := s.saveNovelProjectDoc(proj)
	if sErr != nil {
		return nil, sErr
	}
	return map[string]any{"ok": true, "removed": removed, "project": saved}, nil
}

// canvasNovelProjectSwitchStyle unconditionally updates the project's canonical art style
// and optionally clears old-style turnaround RefSpecs so the user can redraw cleanly in
// the new style without old style/refs snapping back (#402).
func (s *Server) canvasNovelProjectSwitchStyle(w http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	proj, err := s.loadNovelProject(id)
	if err != nil {
		return nil, notFound("未找到该小说连载项目")
	}
	var req struct {
		Style        string `json:"style"`
		ClearRefs    bool   `json:"clearRefs"`
		Scope        string `json:"scope"` // "all" (default) | "chapter"
		SegmentIndex *int   `json:"segmentIndex"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	newStyle := strings.TrimSpace(req.Style)
	if newStyle == "" {
		return nil, bad("缺少目标画风编号")
	}

	proj.Style = newStyle
	proj.Vault.Style = newStyle
	for i := range proj.Chapters {
		if proj.Chapters[i].ChapterBible != nil {
			proj.Chapters[i].ChapterBible.Style = newStyle
		}
	}

	clearedCount := 0
	if req.ClearRefs {
		scope := strings.ToLower(strings.TrimSpace(req.Scope))
		if scope == "chapter" && req.SegmentIndex != nil {
			onlyChars := map[string]bool{}
			onlyProps := map[string]bool{}
			onlyScenes := map[string]bool{}
			for i := range proj.Chapters {
				ch := &proj.Chapters[i]
				if ch.SegmentIndex != nil && *ch.SegmentIndex == *req.SegmentIndex {
					for _, x := range ch.ActiveCharacterIDs {
						onlyChars[strings.ToLower(strings.TrimSpace(x))] = true
					}
					for _, x := range ch.ActivePropIDs {
						onlyProps[strings.ToLower(strings.TrimSpace(x))] = true
					}
					for _, x := range ch.ActiveSceneIDs {
						onlyScenes[strings.ToLower(strings.TrimSpace(x))] = true
					}
					if ch.ChapterBible != nil {
						clearedCount += clearAllRefsInNovelBible(ch.ChapterBible, nil, nil, nil)
					}
				}
			}
			if len(onlyChars) > 0 || len(onlyProps) > 0 || len(onlyScenes) > 0 {
				clearedCount += clearAllRefsInNovelBible(&proj.Vault, onlyChars, onlyProps, onlyScenes)
			}
		} else {
			clearedCount += clearAllRefsInNovelBible(&proj.Vault, nil, nil, nil)
			for i := range proj.Chapters {
				if proj.Chapters[i].ChapterBible != nil {
					clearedCount += clearAllRefsInNovelBible(proj.Chapters[i].ChapterBible, nil, nil, nil)
				}
			}
		}
	}

	saved, sErr := s.saveNovelProjectDoc(proj)
	if sErr != nil {
		return nil, sErr
	}
	return map[string]any{
		"ok":           true,
		"style":        saved.Style,
		"clearedCount": clearedCount,
		"project":      saved,
	}, nil
}

func (s *Server) canvasNovelProjectDelete(w http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		return nil, bad("缺少项目 ID")
	}
	if err := s.DB.DeleteDocHard(novelProjectDocKind, id); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true}, nil
}
