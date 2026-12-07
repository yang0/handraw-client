package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/yang0/handraw-client/internal/providers"
)

func normalizeBatchAssetScope(raw, fallback string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "core", "arc", "ephemeral":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return fallback
	}
}

func cloneStringMap(m map[string]string) map[string]string {
	if len(m) == 0 {
		return nil
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		ck := strings.TrimSpace(k)
		cv := strings.TrimSpace(v)
		if ck != "" && cv != "" {
			out[ck] = cv
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func cloneChapterContinuityState(in *ChapterContinuityState) *ChapterContinuityState {
	if in == nil {
		return nil
	}
	cp := ChapterContinuityState{
		Location:       strings.TrimSpace(in.Location),
		TimeNote:       strings.TrimSpace(in.TimeNote),
		Summary:        strings.TrimSpace(in.Summary),
		CharacterLooks: cloneStringMap(in.CharacterLooks),
		CharacterState: cloneStringMap(in.CharacterState),
		KeyProps:       cleanStringList(in.KeyProps, 12),
	}
	if cp.Location == "" && cp.TimeNote == "" && cp.Summary == "" && len(cp.CharacterLooks) == 0 && len(cp.CharacterState) == 0 && len(cp.KeyProps) == 0 {
		return nil
	}
	return &cp
}

// findProjectChapterBySegment looks up a NovelProjectChapter by 0-based segment index (or 1-based seq fallback).
func findProjectChapterBySegment(proj *NovelProject, segIdx int) *NovelProjectChapter {
	if proj == nil || segIdx < 0 {
		return nil
	}
	for i := range proj.Chapters {
		ch := &proj.Chapters[i]
		if ch.SegmentIndex != nil && *ch.SegmentIndex == segIdx {
			return ch
		}
	}
	for i := range proj.Chapters {
		ch := &proj.Chapters[i]
		if ch.SegmentIndex == nil && ch.Seq == segIdx+1 {
			return ch
		}
	}
	return nil
}

func resolveLookInCharacter(ch *NovelCharacter, want string) *NovelCharacterLook {
	if ch == nil || len(ch.Looks) == 0 {
		return nil
	}
	w := strings.TrimSpace(want)
	if w == "" {
		return nil
	}
	for i := range ch.Looks {
		if strings.EqualFold(strings.TrimSpace(ch.Looks[i].ID), w) || strings.EqualFold(strings.TrimSpace(ch.Looks[i].Label), w) {
			return &ch.Looks[i]
		}
	}
	return nil
}

// applyChapterLookScheduleToBible enforces a chapter's approved LookAssignments & LookDirectives onto
// an active chapter NovelBible so downstream casting lock and storyboard planning honor the user's
// cross-chapter wardrobe schedule (#373).
func applyChapterLookScheduleToBible(bible *NovelBible, ch *NovelProjectChapter) {
	if bible == nil || ch == nil {
		return
	}
	if len(ch.LookAssignments) > 0 {
		for i := range bible.Characters {
			c := &bible.Characters[i]
			want := strings.TrimSpace(ch.LookAssignments[c.ID])
			if want == "" && strings.TrimSpace(c.Name) != "" {
				want = strings.TrimSpace(ch.LookAssignments[strings.TrimSpace(c.Name)])
			}
			if want == "" {
				for _, al := range c.Aliases {
					if v := strings.TrimSpace(ch.LookAssignments[strings.TrimSpace(al)]); v != "" {
						want = v
						break
					}
				}
			}
			if want == "" {
				continue
			}
			if lk := resolveLookInCharacter(c, want); lk != nil {
				c.ActiveLookID = lk.ID
				if strings.TrimSpace(lk.Appearance) != "" {
					c.Appearance = lk.Appearance
				}
				if len(lk.RefSpecs) > 0 {
					c.RefSpecs = append([]generateItemRef(nil), lk.RefSpecs...)
				}
			}
		}
	}
	if len(ch.LookDirectives) > 0 {
		directives := make([]ChapterLookDirective, 0, len(ch.LookDirectives))
		for _, d := range ch.LookDirectives {
			cp := d
			// Resolve canonical character ID & look IDs where available
			for i := range bible.Characters {
				c := &bible.Characters[i]
				if strings.EqualFold(c.ID, strings.TrimSpace(cp.CharacterID)) || strings.EqualFold(strings.TrimSpace(c.Name), strings.TrimSpace(cp.CharacterName)) {
					cp.CharacterID = c.ID
					if cp.CharacterName == "" {
						cp.CharacterName = c.Name
					}
					if lk := resolveLookInCharacter(c, firstStr(cp.LookID, cp.LookLabel)); lk != nil {
						cp.LookID = lk.ID
						cp.LookLabel = lk.Label
					}
					if cp.SwitchToLookID != "" {
						if slk := resolveLookInCharacter(c, cp.SwitchToLookID); slk != nil {
							cp.SwitchToLookID = slk.ID
						}
					}
					break
				}
			}
			directives = append(directives, cp)
		}
		bible.LookDirectives = directives
	}
}

// ---------- Cross-Chapter Bible & Multi-Look Wardrobe Scheduler DTOs (#373) ----------

type BatchPlanLookProposal struct {
	ID                  string `json:"id"`
	Label               string `json:"label"`
	PeriodTag           string `json:"periodTag,omitempty"`
	Appearance          string `json:"appearance"`
	TriggerChapterIndex int    `json:"triggerChapterIndex"`
	TriggerQuote        string `json:"triggerQuote,omitempty"`
	Reason              string `json:"reason,omitempty"`
	Approved            bool   `json:"approved"`
}

type BatchPlanCharacter struct {
	ID            string                  `json:"id"`
	Name          string                  `json:"name"`
	Aliases       []string                `json:"aliases,omitempty"`
	RoleTag       string                  `json:"roleTag,omitempty"`
	Scope         string                  `json:"scope,omitempty"`
	BaseFeatures  string                  `json:"baseFeatures,omitempty"`
	Appearance    string                  `json:"appearance,omitempty"`
	IsExisting    bool                    `json:"isExisting"`
	Approved      bool                    `json:"approved"`
	ExistingLooks []NovelCharacterLook    `json:"existingLooks,omitempty"`
	ProposedLooks []BatchPlanLookProposal `json:"proposedLooks,omitempty"`
}

type BatchPlanProp struct {
	ID                string   `json:"id"`
	MergeIntoID       string   `json:"mergeIntoId,omitempty"`
	Name              string   `json:"name"`
	ReplacedOldName   string   `json:"replacedOldName,omitempty"`
	Aliases           []string `json:"aliases,omitempty"`
	Inscription       string   `json:"inscription,omitempty"`
	RevealedAtSegment *int     `json:"revealedAtSegment,omitempty"`
	Scope             string   `json:"scope,omitempty"`
	Description       string   `json:"description"`
	IsExisting        bool     `json:"isExisting"`
	HasLockedRef      bool     `json:"hasLockedRef,omitempty"`
	RedrawRef         bool     `json:"redrawRef,omitempty"`
	Approved          bool     `json:"approved"`
}

type BatchPlanScene struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Scope       string `json:"scope,omitempty"`
	Description string `json:"description"`
	IsExisting  bool   `json:"isExisting"`
	Approved    bool   `json:"approved"`
}

type BatchPlanChapterSchedule struct {
	SegmentIndex int                    `json:"segmentIndex"`
	ChapterTitle string                 `json:"chapterTitle"`
	Directives   []ChapterLookDirective `json:"directives"`
	EndState     ChapterContinuityState `json:"endState"`
}

type BatchPlanContinuityWarning struct {
	SegmentIndex  int    `json:"segmentIndex"`
	ChapterTitle  string `json:"chapterTitle,omitempty"`
	Severity      string `json:"severity,omitempty"` // info | warn
	CharacterName string `json:"characterName,omitempty"`
	Issue         string `json:"issue"`
	Suggestion    string `json:"suggestion,omitempty"`
}

type BatchPlanAnchorInfo struct {
	SegmentIndex int                     `json:"segmentIndex"`
	ChapterTitle string                  `json:"chapterTitle"`
	HasSavedMeta bool                    `json:"hasSavedMeta"`
	EndState     *ChapterContinuityState `json:"endState,omitempty"`
	TailExcerpt  string                  `json:"tailExcerpt,omitempty"`
}

type BatchBiblePlanPayload struct {
	BookID             string                       `json:"bookId"`
	ProjectID          string                       `json:"projectId,omitempty"`
	Title              string                       `json:"title"`
	Genre              string                       `json:"genre,omitempty"`
	EraSpec            string                       `json:"eraSpec,omitempty"`
	WorldSummary       string                       `json:"worldSummary,omitempty"`
	Style              string                       `json:"style,omitempty"`
	SegmentIndices     []int                        `json:"segmentIndices"`
	Anchor             *BatchPlanAnchorInfo         `json:"anchor,omitempty"`
	Characters         []BatchPlanCharacter         `json:"characters"`
	Props              []BatchPlanProp              `json:"props"`
	Scenes             []BatchPlanScene             `json:"scenes"`
	ChapterSchedules   []BatchPlanChapterSchedule   `json:"chapterSchedules"`
	ContinuityWarnings []BatchPlanContinuityWarning `json:"continuityWarnings"`
	Summary            string                       `json:"summary,omitempty"`
}

func (s *Server) findExistingNovelProjectForBook(projectID, bookID, bookTitle string) *NovelProject {
	if pid := strings.TrimSpace(projectID); pid != "" {
		if p, err := s.loadNovelProject(pid); err == nil && p != nil {
			return p
		}
	}
	if s == nil || s.DB == nil {
		return nil
	}
	cleanBID := strings.TrimSpace(bookID)
	bookKey := normalizeBookMatchKey(bookTitle)
	docs, err := s.DB.ListDocs(novelProjectDocKind, false)
	if err != nil {
		return nil
	}
	for _, d := range docs {
		var p NovelProject
		if json.Unmarshal(d.Data, &p) != nil {
			continue
		}
		p.ID = d.ID
		norm := NormalizeNovelProject(&p)
		if norm == nil {
			continue
		}
		if (cleanBID != "" && norm.BookID == cleanBID) || (bookKey != "" && bookTitleMatchesCandidate(bookKey, norm.Title)) {
			return norm
		}
	}
	return nil
}

func lastNRunes(s string, max int) string {
	rs := []rune(strings.TrimSpace(s))
	if max <= 0 || len(rs) <= max {
		return string(rs)
	}
	return "……" + string(rs[len(rs)-max:])
}

func sampleChapterForBatchBible(text string, budget int) string {
	rs := []rune(strings.TrimSpace(text))
	if budget <= 0 || len(rs) <= budget {
		return string(rs)
	}
	head := budget * 45 / 100
	mid := budget * 25 / 100
	tail := budget - head - mid
	midStart := (len(rs) - mid) / 2
	return string(rs[:head]) + "\n……（中段略）……\n" + string(rs[midStart:midStart+mid]) + "\n……（后段略）……\n" + string(rs[len(rs)-tail:])
}

func matchVaultCharacter(vault *NovelBible, id, name string, aliases []string) *NovelCharacter {
	if vault == nil {
		return nil
	}
	cleanID := strings.TrimSpace(id)
	cleanName := strings.TrimSpace(name)
	for i := range vault.Characters {
		vc := &vault.Characters[i]
		if cleanID != "" && strings.EqualFold(vc.ID, cleanID) {
			return vc
		}
	}
	for i := range vault.Characters {
		vc := &vault.Characters[i]
		if cleanName != "" && strings.EqualFold(strings.TrimSpace(vc.Name), cleanName) {
			return vc
		}
		for _, al := range vc.Aliases {
			if cleanName != "" && strings.EqualFold(strings.TrimSpace(al), cleanName) {
				return vc
			}
		}
		for _, al := range aliases {
			if strings.EqualFold(strings.TrimSpace(vc.Name), strings.TrimSpace(al)) {
				return vc
			}
		}
	}
	return nil
}

func matchVaultProp(vault *NovelBible, id, name string, aliases []string) *NovelProp {
	if vault == nil {
		return nil
	}
	cleanID := strings.TrimSpace(id)
	cleanName := strings.TrimSpace(name)
	for i := range vault.Props {
		vp := &vault.Props[i]
		if cleanID != "" && strings.EqualFold(vp.ID, cleanID) {
			return vp
		}
	}
	for i := range vault.Props {
		vp := &vault.Props[i]
		if cleanName != "" && strings.EqualFold(strings.TrimSpace(vp.Name), cleanName) {
			return vp
		}
		for _, al := range vp.Aliases {
			if cleanName != "" && strings.EqualFold(strings.TrimSpace(al), cleanName) {
				return vp
			}
		}
		for _, al := range aliases {
			if strings.EqualFold(strings.TrimSpace(vp.Name), strings.TrimSpace(al)) {
				return vp
			}
			for _, exAl := range vp.Aliases {
				if strings.EqualFold(strings.TrimSpace(exAl), strings.TrimSpace(al)) {
					return vp
				}
			}
		}
	}
	return nil
}

func matchVaultScene(vault *NovelBible, id, name string) *NovelScene {
	if vault == nil {
		return nil
	}
	for i := range vault.Scenes {
		vs := &vault.Scenes[i]
		if (strings.TrimSpace(id) != "" && strings.EqualFold(vs.ID, strings.TrimSpace(id))) ||
			(strings.TrimSpace(name) != "" && strings.EqualFold(strings.TrimSpace(vs.Name), strings.TrimSpace(name))) {
			return vs
		}
	}
	return nil
}

// POST /api/canvas/novel/bible/batch-plan
// Scans a multi-chapter window (e.g., Chapters 1-3, then Chapters 4-6 with Chapter 3 as a
// READ-ONLY continuity anchor) to produce an editable cross-chapter Bible diff, AI Look
// recommendations, per-chapter Look Schedule, and continuity warnings (#373).
func (s *Server) canvasNovelBibleBatchPlan(w http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	var req struct {
		BookID             string `json:"bookId"`
		ProjectID          string `json:"projectId"`
		SegmentIndices     []int  `json:"segmentIndices"`
		AnchorSegmentIndex *int   `json:"anchorSegmentIndex"` // nil = auto (min-1 if >0); -1 = disable anchor
		ModelRef           string `json:"modelRef"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	bookID := strings.TrimSpace(req.BookID)
	if bookID == "" {
		return nil, bad("缺少 bookId，请先在节点 1 载入小说书源")
	}
	meta, err := loadNovelBookMeta(bookID)
	if err != nil {
		return nil, notFound("未找到小说书源")
	}
	content, err := loadNovelBookContent(bookID)
	if err != nil {
		return nil, bad("读取小说正文失败：" + err.Error())
	}

	seen := map[int]bool{}
	var segs []int
	for _, idx := range req.SegmentIndices {
		if idx >= 0 && idx < len(meta.Segments) && !seen[idx] {
			seen[idx] = true
			segs = append(segs, idx)
		}
	}
	sort.Ints(segs)
	if len(segs) == 0 {
		return nil, bad("请至少选择 1 个有效章节进行跨章圣经与造型规划")
	}
	if len(segs) > 10 {
		return nil, bad("单次跨章规划建议选择 1~10 章（最佳窗口 3~5 章），请缩小本次勾选范围")
	}

	// Determine Read-Only Continuity Anchor chapter (never overwritten by target window!)
	anchorIdx := -1
	if req.AnchorSegmentIndex != nil {
		if *req.AnchorSegmentIndex >= 0 && *req.AnchorSegmentIndex < len(meta.Segments) && !seen[*req.AnchorSegmentIndex] {
			anchorIdx = *req.AnchorSegmentIndex
		}
	} else if segs[0] > 0 {
		anchorIdx = segs[0] - 1
	}

	proj := s.findExistingNovelProjectForBook(req.ProjectID, bookID, meta.Title)
	var vault *NovelBible
	if proj != nil {
		s.backfillHistoricalVoicesIntoBible(bookID, meta.Title, &proj.Vault)
		vault = &proj.Vault
	}

	// Build Read-Only Anchor Context
	var anchorInfo *BatchPlanAnchorInfo
	var anchorTextForPrompt strings.Builder
	if anchorIdx >= 0 {
		aSeg := meta.Segments[anchorIdx]
		aSlice := sliceNovelBySegments(meta, content, anchorIdx, anchorIdx)
		aRaw := strings.TrimSpace(asString(aSlice["text"]))
		tail := lastNRunes(aRaw, 1200)
		anchorInfo = &BatchPlanAnchorInfo{
			SegmentIndex: anchorIdx,
			ChapterTitle: firstStr(aSeg.Title, fmt.Sprintf("第 %d 章", anchorIdx+1)),
			TailExcerpt:  lastNRunes(aRaw, 320),
		}
		anchorTextForPrompt.WriteString(fmt.Sprintf("【只读衔接锚点：第 %d 章《%s》（严禁修改此章已锁定的资产与造型，仅作衔接校对基准）】\n", anchorIdx+1, anchorInfo.ChapterTitle))
		if proj != nil {
			if aCh := findProjectChapterBySegment(proj, anchorIdx); aCh != nil {
				anchorInfo.HasSavedMeta = true
				if aCh.EndState != nil {
					anchorInfo.EndState = cloneChapterContinuityState(aCh.EndState)
					if aCh.EndState.Location != "" {
						anchorTextForPrompt.WriteString("- 章末地点：" + aCh.EndState.Location + "\n")
					}
					if aCh.EndState.TimeNote != "" {
						anchorTextForPrompt.WriteString("- 章末时间节点：" + aCh.EndState.TimeNote + "\n")
					}
					if aCh.EndState.Summary != "" {
						anchorTextForPrompt.WriteString("- 章末衔接概要：" + aCh.EndState.Summary + "\n")
					}
					if len(aCh.EndState.CharacterLooks) > 0 {
						var pairs []string
						for k, v := range aCh.EndState.CharacterLooks {
							pairs = append(pairs, k+"="+v)
						}
						sort.Strings(pairs)
						anchorTextForPrompt.WriteString("- 章末角色穿着造型：" + strings.Join(pairs, "；") + "\n")
					}
					if len(aCh.EndState.CharacterState) > 0 {
						var pairs []string
						for k, v := range aCh.EndState.CharacterState {
							pairs = append(pairs, k+"("+v+")")
						}
						sort.Strings(pairs)
						anchorTextForPrompt.WriteString("- 章末角色状态/伤势：" + strings.Join(pairs, "；") + "\n")
					}
					if len(aCh.EndState.KeyProps) > 0 {
						anchorTextForPrompt.WriteString("- 章末随身关键道具：" + strings.Join(aCh.EndState.KeyProps, "、") + "\n")
					}
				} else if aCh.ChapterBible != nil && len(aCh.ChapterBible.Characters) > 0 {
					var pairs []string
					for _, c := range aCh.ChapterBible.Characters {
						lk := c.ActiveLook()
						if lk != nil {
							pairs = append(pairs, fmt.Sprintf("%s=%s:%s", c.Name, lk.ID, lk.Label))
						}
					}
					if len(pairs) > 0 {
						anchorTextForPrompt.WriteString("- 前章圣经激活造型：" + strings.Join(pairs, "；") + "\n")
					}
				}
				if aCh.HandoffSummary != "" {
					anchorTextForPrompt.WriteString("- 前章剧情交接：" + firstNRunes(aCh.HandoffSummary, 400) + "\n")
				}
			}
		}
		if tail != "" {
			anchorTextForPrompt.WriteString("- 前章结尾原文摘录：\n" + tail + "\n")
		}
	}

	// Build target chapters text (lean budget ~12,000 runes total for fast, reliable LLM JSON turnaround #380)
	perChapterBudget := 12000 / len(segs)
	if perChapterBudget > 4200 {
		perChapterBudget = 4200
	}
	if perChapterBudget < 1400 {
		perChapterBudget = 1400
	}
	var chaptersBuf strings.Builder
	chapterTitleByIdx := map[int]string{}
	for _, segIdx := range segs {
		seg := meta.Segments[segIdx]
		title := firstStr(strings.TrimSpace(seg.Title), fmt.Sprintf("第 %d 章", segIdx+1))
		chapterTitleByIdx[segIdx] = title
		sl := sliceNovelBySegments(meta, content, segIdx, segIdx)
		txt := sampleChapterForBatchBible(asString(sl["text"]), perChapterBudget)
		chaptersBuf.WriteString(fmt.Sprintf("\n=== 目标章节 [segmentIndex=%d] 第 %d 章：%s ===\n%s\n", segIdx, segIdx+1, title, txt))
	}

	sysPrompt := `你是顶级长篇连载动画/漫剧总设定师兼场记服化总监（Script Supervisor & Character Wardrobe Director）。
你的任务是一次性通读多章小说原文，结合「全书已有资产总库」和可选的「前章只读衔接锚点」，产出**跨章联合设定圣经提案 + 角色多造型调度表 + 衔接校对告警**。

核心设计原则（极其重要）：
1. **读写分离、保护前章**：若有「只读衔接锚点」，只用它校对服装/地点/伤势的连续性，绝不要改写或重排锚点章，只规划目标章节列表（segmentIndices）。
2. **复用优先、真名晋升与后文探针（极重要，防跨章分裂与封皮错印标签）**：
   - 凡是「全书资产总库」里已存在的角色/道具/场景，**必须沿用其原 ID**，把别称收进 aliases，绝不重复建档。
   - **前文伏笔探针**：若本批章节出现指代性未命名物件/秘籍（如“墨大夫的旧书/神秘小瓶”），请核对下方「后文专名与伏笔真名探针索引」——若确认后文揭晓了真名（如第7章揭晓为《长生经》），请直接用真名做 name（如 "长生经"），把指代词放入 aliases（["墨大夫的旧书"]），填写 inscription（书册/器物表面真实题字如 "长生经"，若表面无字则留空 ""，绝不要把“墨大夫的旧书”当成题字！）及 revealedAtSegment（首次揭晓章的 0-based segmentIndex）。
   - **后文揭晓合并（mergeIntoId）**：若本批章节刚揭晓真名（如《长生经》），且它就是总库里某个旧指代道具（如 prop_1 "墨大夫的旧书"），请填 id="prop_1"、mergeIntoId="prop_1"、name="长生经"、aliases=["墨大夫的旧书"]，若旧道具图可能无真名题字或外观已解封变化则填 redrawRef=true！
3. **严格区分「需要新建独立造型（proposedLooks）」与「瞬时微状态（deltaNote）」**：
   - 仅当角色出现**跨多幕/跨章的显著服化或成长变化**（如年龄阶段变化、入宗门换制服、夜行潜行装、重伤战袍、易容伪装）时，才在 proposedLooks 里建议新建一套造型（附带触发章节 triggerChapterIndex、原文依据 triggerQuote 与静态视觉外貌/服饰描写 appearance）。
   - 如果只是短时状态（如淋雨湿发、袖口沾泥、脸上擦伤、临时披外袍），**不要**新建造型，而是写进对应章节 directives 的 deltaNote！
4. **分章造型调度表（chapterSchedules）**：为每一个目标章节给出所有登场核心/重要角色的造型安排：
   - lookId / lookLabel：本章默认沿用或启用的造型（可填总库已有 look_1，或填本次 proposedLooks 里的临时 ID 如 new_look_1）；若与前章紧接且原文未提换衣，必须默认延续前章造型！
   - switchToLookId + switchTrigger：如果本章**中途发生换装**，在此标出切换目标造型与原文触发点（例如“拜入七玄门领青衣后切换”）。
   - endState：记录本章结尾时的地点、时间节点、各角色穿着造型与伤势/关键随身道具，作为下一批章节（如 4~6 章）的只读衔接锚点！
5. **衔接校对告警（continuityWarnings）**：主动对比锚点章（或相邻目标章）结尾与下一章开头，若出现未交代的服装突变、地点跳切或伤势消失，给出告警与修正建议（无冲突可返回空数组）。

严格只输出一个 JSON 对象，不要包含 Markdown 代码块或任何额外解释：
{
  "summary": "一句简明概括本次跨章圣经与造型调度的核心结论（40字内）",
  "genre": "题材类型（已有可留空）",
  "eraSpec": "具象年代与器物服制基准（已有可留空）",
  "worldSummary": "整体视觉与色彩氛围基调（已有可留空）",
  "characters": [
    {
      "id": "已有填原ID如char_1，新角色填new_char_1",
      "name": "规范全名",
      "aliases": ["小名或别称"],
      "roleTag": "男主/女主/师父/反派/配角",
      "scope": "core|arc|ephemeral",
      "baseFeatures": "跨时期恒定五官骨相与辨识印记",
      "appearance": "默认常态静态外貌与服饰锚点",
      "proposedLooks": [
        {
          "id": "new_look_1",
          "label": "简短造型名如：七玄门青衣杂役",
          "periodTag": "适用阶段如：第2章入山后~第3章",
          "appearance": "该造型完整静态服饰发型特征描述（保留同人五官）",
          "triggerChapterIndex": 1,
          "triggerQuote": "原文中触发换装的关键短句（20字内）",
          "reason": "为何需要独立定妆（18字内）"
        }
      ]
    }
  ],
  "props": [
    {"id": "已有填原ID，新增填new_prop_1", "mergeIntoId": "若本批揭晓真名并合并总库旧指代道具填原prop_X否则留空", "name": "关键道具规范真名（切勿用指代标签印封皮）", "aliases": ["前文指代称呼如：墨大夫的旧书"], "inscription": "器物或书封表面真实题字（如长生经；无字填\"\"）", "revealedAtSegment": 6, "redrawRef": false, "scope": "core|arc", "description": "纯材质颜色造型纹样静态锚点（勿含指代标签文字）"}
  ],
  "scenes": [
    {"id": "已有填原ID，新增填new_scene_1", "name": "场景名", "scope": "core|arc", "description": "建筑陈设光影纯环境锚点"}
  ],
  "chapterSchedules": [
    {
      "segmentIndex": 0,
      "chapterTitle": "第1章标题",
      "directives": [
        {
          "characterId": "char_1",
          "characterName": "韩立",
          "lookId": "look_1",
          "lookLabel": "村野粗布少年",
          "switchToLookId": "",
          "switchTrigger": "",
          "deltaNote": "如有临时淋雨/沾泥/擦伤填此，否则留空",
          "reason": "使用该造型的原文依据（20字内）"
        }
      ],
      "endState": {
        "location": "章末所在地点",
        "timeNote": "章末时间如：次日黄昏",
        "summary": "章末状态简述（30字内）",
        "characterLooks": {"韩立": "look_1:村野粗布少年"},
        "characterState": {"韩立": "背柴微汗、无伤"},
        "keyProps": ["三叔引荐信"]
      }
    }
  ],
  "continuityWarnings": [
    {
      "segmentIndex": 3,
      "severity": "warn",
      "characterName": "韩立",
      "issue": "第3章末在山洞身着破损青衫，第4章开头未交代换装却描写锦袍",
      "suggestion": "建议确认是否为时间跳跃换装，或沿用破损青衫"
    }
  ]
}`

	var userMsg strings.Builder
	userMsg.WriteString(fmt.Sprintf("【小说书名】《%s》\n", meta.Title))
	var segLabels []string
	for _, idx := range segs {
		segLabels = append(segLabels, fmt.Sprintf("segmentIndex=%d(第%d章:%s)", idx, idx+1, chapterTitleByIdx[idx]))
	}
	userMsg.WriteString("【本次规划目标章节】" + strings.Join(segLabels, "，") + "\n")
	if vault != nil {
		if roster := formatVaultRosterForAnalyze(vault); roster != "" {
			userMsg.WriteString("\n" + roster)
		}
	}
	if anchorTextForPrompt.Len() > 0 {
		userMsg.WriteString("\n" + anchorTextForPrompt.String())
	}
	if probeCtx := BuildLookaheadProbeContext(meta, content, segs[len(segs)-1], 25); probeCtx != "" {
		userMsg.WriteString("\n" + probeCtx)
	}
	userMsg.WriteString("\n【本次目标章节原文】\n" + chaptersBuf.String())

	scanStart := time.Now()
	llmCtx, cancelLLM := context.WithTimeout(ctx, 110*time.Second)
	defer cancelLLM()
	chatRes, err := s.executeHostChatWithJSONFallback(llmCtx, hostChatRequest{
		ModelRef:   strings.TrimSpace(req.ModelRef),
		Scene:      "canvas",
		Capability: "text",
		System:     sysPrompt,
		Messages:   []providers.ChatMessage{{Role: "user", Content: userMsg.String()}},
		JSONMode:   true,
	})
	if err != nil {
		if ctx.Err() == context.Canceled {
			return nil, bad("已取消跨章圣经扫描")
		}
		if llmCtx.Err() == context.DeadlineExceeded {
			return nil, bad("AI 跨章扫描超时（超过 110 秒），建议减少单次章节数（如 2~3 章）或在左侧切换更快的文本模型后重试")
		}
		return nil, err
	}
	raw := strings.TrimSpace(asString(chatRes["text"]))
	cand := stripJSONCandidate(raw)

	var parsed struct {
		Summary            string                       `json:"summary"`
		Genre              string                       `json:"genre"`
		EraSpec            string                       `json:"eraSpec"`
		WorldSummary       string                       `json:"worldSummary"`
		Characters         []BatchPlanCharacter         `json:"characters"`
		Props              []BatchPlanProp              `json:"props"`
		Scenes             []BatchPlanScene             `json:"scenes"`
		ChapterSchedules   []BatchPlanChapterSchedule   `json:"chapterSchedules"`
		ContinuityWarnings []BatchPlanContinuityWarning `json:"continuityWarnings"`
	}
	if uErr := json.Unmarshal([]byte(cand), &parsed); uErr != nil {
		return nil, bad("AI 跨章圣经规划返回格式异常，请重试（" + firstNRunes(raw, 80) + "）")
	}

	// Ground & enrich every character/prop/scene against the real NovelProject.Vault
	plan := BatchBiblePlanPayload{
		BookID:         bookID,
		Title:          meta.Title,
		Genre:          firstStr(strings.TrimSpace(parsed.Genre), func() string { if proj != nil { return proj.Genre }; return "" }()),
		EraSpec:        firstStr(strings.TrimSpace(parsed.EraSpec), func() string { if proj != nil { return proj.EraSpec }; return "" }()),
		WorldSummary:   firstStr(strings.TrimSpace(parsed.WorldSummary), func() string { if proj != nil { return proj.WorldSummary }; return "" }()),
		SegmentIndices: segs,
		Anchor:         anchorInfo,
		Summary:        strings.TrimSpace(parsed.Summary),
	}
	if proj != nil {
		plan.ProjectID = proj.ID
		plan.Style = firstStr(proj.Style, proj.Vault.Style)
	}

	charIDAlias := map[string]string{} // LLM id / name -> canonical plan character ID
	lookIDAlias := map[string]string{} // charID::llmLookIDOrLabel -> canonical look ID
	nextCharSeq := 1
	if vault != nil {
		nextCharSeq = len(vault.Characters) + 1
	}
	for _, c := range parsed.Characters {
		name := strings.TrimSpace(c.Name)
		if name == "" {
			continue
		}
		origID := strings.TrimSpace(c.ID)
		matched := matchVaultCharacter(vault, origID, name, c.Aliases)
		item := BatchPlanCharacter{
			Name:         name,
			Aliases:      cleanStringList(c.Aliases, 8),
			RoleTag:      strings.TrimSpace(c.RoleTag),
			Scope:        normalizeBatchAssetScope(c.Scope, "arc"),
			BaseFeatures: strings.TrimSpace(c.BaseFeatures),
			Appearance:   strings.TrimSpace(c.Appearance),
			Approved:     true,
		}
		if matched != nil {
			item.IsExisting = true
			item.ID = matched.ID
			item.Name = firstStr(matched.Name, name)
			if item.RoleTag == "" {
				item.RoleTag = matched.RoleTag
			}
			if item.BaseFeatures == "" {
				item.BaseFeatures = matched.BaseFeatures
			}
			if item.Appearance == "" {
				item.Appearance = matched.Appearance
			}
			item.ExistingLooks = append([]NovelCharacterLook(nil), matched.Looks...)
			for _, exLk := range matched.Looks {
				lookIDAlias[item.ID+"::"+strings.ToLower(exLk.ID)] = exLk.ID
				lookIDAlias[item.ID+"::"+strings.ToLower(exLk.Label)] = exLk.ID
			}
		} else {
			item.ID = fmt.Sprintf("char_%d", nextCharSeq)
			nextCharSeq++
		}
		if origID != "" {
			charIDAlias[strings.ToLower(origID)] = item.ID
		}
		charIDAlias[strings.ToLower(name)] = item.ID
		charIDAlias[strings.ToLower(item.Name)] = item.ID
		for _, al := range item.Aliases {
			charIDAlias[strings.ToLower(al)] = item.ID
		}

		// Filter & normalize proposedLooks (skip duplicates that already exist in ExistingLooks)
		nextLookNum := len(item.ExistingLooks) + 1
		if nextLookNum < 2 && !item.IsExisting {
			// For brand-new characters, look_1 is their default appearance; proposed looks start at look_2 unless no default
			nextLookNum = 2
		}
		for _, pl := range c.ProposedLooks {
			lbl := strings.TrimSpace(pl.Label)
			app := strings.TrimSpace(pl.Appearance)
			if lbl == "" && app == "" {
				continue
			}
			if lbl == "" {
				lbl = fmt.Sprintf("造型%d", nextLookNum)
			}
			// If this label already exists in ExistingLooks, map alias to existing look and don't propose duplicate
			if dup := resolveLookInCharacter(&NovelCharacter{Looks: item.ExistingLooks}, lbl); dup != nil {
				if pl.ID != "" {
					lookIDAlias[item.ID+"::"+strings.ToLower(strings.TrimSpace(pl.ID))] = dup.ID
				}
				lookIDAlias[item.ID+"::"+strings.ToLower(lbl)] = dup.ID
				continue
			}
			newID := fmt.Sprintf("look_%d", nextLookNum)
			nextLookNum++
			if pl.ID != "" {
				lookIDAlias[item.ID+"::"+strings.ToLower(strings.TrimSpace(pl.ID))] = newID
			}
			lookIDAlias[item.ID+"::"+strings.ToLower(lbl)] = newID
			trigIdx := pl.TriggerChapterIndex
			if !seen[trigIdx] {
				trigIdx = segs[0]
			}
			item.ProposedLooks = append(item.ProposedLooks, BatchPlanLookProposal{
				ID:                  newID,
				Label:               lbl,
				PeriodTag:           strings.TrimSpace(pl.PeriodTag),
				Appearance:          app,
				TriggerChapterIndex: trigIdx,
				TriggerQuote:        strings.TrimSpace(pl.TriggerQuote),
				Reason:              strings.TrimSpace(pl.Reason),
				Approved:            true,
			})
		}
		plan.Characters = append(plan.Characters, item)
	}

	nextPropSeq := 1
	if vault != nil {
		nextPropSeq = len(vault.Props) + 1
	}
	for _, p := range parsed.Props {
		name := strings.Trim(strings.TrimSpace(p.Name), "《》 ")
		if name == "" {
			continue
		}
		lookupID := firstStr(strings.TrimSpace(p.MergeIntoID), strings.TrimSpace(p.ID))
		matched := matchVaultProp(vault, lookupID, name, p.Aliases)
		var revCopy *int
		if p.RevealedAtSegment != nil && *p.RevealedAtSegment >= 0 {
			v := *p.RevealedAtSegment
			revCopy = &v
		}
		item := BatchPlanProp{
			Name:              name,
			Aliases:           cleanStringList(p.Aliases, 8),
			Inscription:       strings.Trim(strings.TrimSpace(p.Inscription), "《》 "),
			RevealedAtSegment: revCopy,
			Scope:             normalizeBatchAssetScope(p.Scope, "arc"),
			Description:       strings.TrimSpace(p.Description),
			RedrawRef:         p.RedrawRef,
			Approved:          true,
		}
		if matched != nil {
			item.IsExisting = true
			item.ID = matched.ID
			item.HasLockedRef = len(matched.RefSpecs) > 0
			// True-name promotion: Vault had placeholder (e.g. "墨大夫的旧书") and now revealed as "长生经" (#382)!
			if !strings.EqualFold(strings.TrimSpace(matched.Name), name) &&
				(strings.TrimSpace(p.MergeIntoID) != "" || (isDescriptivePlaceholderPropName(matched.Name) && !isDescriptivePlaceholderPropName(name))) {
				item.MergeIntoID = matched.ID
				item.ReplacedOldName = matched.Name
				item.Name = name
				item.Aliases = cleanStringList(append(append([]string{matched.Name}, matched.Aliases...), item.Aliases...), 8)
				if item.HasLockedRef && !p.RedrawRef && item.Inscription != "" && matched.Inscription == "" {
					// Default-suggest redraw when old placeholder ref lacked the newly revealed inscription!
					item.RedrawRef = true
				}
			} else {
				item.Name = matched.Name
				item.Aliases = cleanStringList(append(matched.Aliases, item.Aliases...), 8)
			}
			if item.Description == "" {
				item.Description = matched.Description
			}
			if item.Inscription == "" {
				item.Inscription = matched.Inscription
			}
			if item.RevealedAtSegment == nil && matched.RevealedAtSegment != nil {
				v := *matched.RevealedAtSegment
				item.RevealedAtSegment = &v
			}
		} else {
			item.ID = fmt.Sprintf("prop_%d", nextPropSeq)
			nextPropSeq++
		}
		plan.Props = append(plan.Props, item)
	}

	nextSceneSeq := 1
	if vault != nil {
		nextSceneSeq = len(vault.Scenes) + 1
	}
	for _, sc := range parsed.Scenes {
		name := strings.TrimSpace(sc.Name)
		if name == "" {
			continue
		}
		matched := matchVaultScene(vault, sc.ID, name)
		item := BatchPlanScene{
			Name:        name,
			Scope:       normalizeBatchAssetScope(sc.Scope, "arc"),
			Description: strings.TrimSpace(sc.Description),
			Approved:    true,
		}
		if matched != nil {
			item.IsExisting = true
			item.ID = matched.ID
			item.Name = matched.Name
			if item.Description == "" {
				item.Description = matched.Description
			}
		} else {
			item.ID = fmt.Sprintf("scene_%d", nextSceneSeq)
			nextSceneSeq++
		}
		plan.Scenes = append(plan.Scenes, item)
	}

	// Normalize ChapterSchedules: strictly cover ONLY target segmentIndices (never anchor!)
	schedBySeg := map[int]BatchPlanChapterSchedule{}
	for _, cs := range parsed.ChapterSchedules {
		if !seen[cs.SegmentIndex] {
			continue
		}
		normDirs := make([]ChapterLookDirective, 0, len(cs.Directives))
		for _, d := range cs.Directives {
			cid := charIDAlias[strings.ToLower(strings.TrimSpace(d.CharacterID))]
			if cid == "" {
				cid = charIDAlias[strings.ToLower(strings.TrimSpace(d.CharacterName))]
			}
			if cid == "" {
				cid = strings.TrimSpace(d.CharacterID)
			}
			cName := strings.TrimSpace(d.CharacterName)
			if cName == "" && cid != "" {
				for _, pc := range plan.Characters {
					if pc.ID == cid {
						cName = pc.Name
						break
					}
				}
			}
			if cName == "" {
				continue
			}
			lkID := strings.TrimSpace(d.LookID)
			if mapped := lookIDAlias[cid+"::"+strings.ToLower(lkID)]; mapped != "" {
				lkID = mapped
			} else if mapped := lookIDAlias[cid+"::"+strings.ToLower(strings.TrimSpace(d.LookLabel))]; mapped != "" {
				lkID = mapped
			}
			if lkID == "" {
				lkID = "look_1"
			}
			swID := strings.TrimSpace(d.SwitchToLookID)
			if swID != "" {
				if mapped := lookIDAlias[cid+"::"+strings.ToLower(swID)]; mapped != "" {
					swID = mapped
				}
			}
			normDirs = append(normDirs, ChapterLookDirective{
				CharacterID:    cid,
				CharacterName:  cName,
				LookID:         lkID,
				LookLabel:      strings.TrimSpace(d.LookLabel),
				SwitchToLookID: swID,
				SwitchTrigger:  strings.TrimSpace(d.SwitchTrigger),
				DeltaNote:      strings.TrimSpace(d.DeltaNote),
				Reason:         strings.TrimSpace(d.Reason),
			})
		}
		es := cloneChapterContinuityState(&cs.EndState)
		var finalES ChapterContinuityState
		if es != nil {
			finalES = *es
		}
		schedBySeg[cs.SegmentIndex] = BatchPlanChapterSchedule{
			SegmentIndex: cs.SegmentIndex,
			ChapterTitle: firstStr(chapterTitleByIdx[cs.SegmentIndex], strings.TrimSpace(cs.ChapterTitle)),
			Directives:   normDirs,
			EndState:     finalES,
		}
	}
	for _, segIdx := range segs {
		if cs, ok := schedBySeg[segIdx]; ok {
			plan.ChapterSchedules = append(plan.ChapterSchedules, cs)
		} else {
			plan.ChapterSchedules = append(plan.ChapterSchedules, BatchPlanChapterSchedule{
				SegmentIndex: segIdx,
				ChapterTitle: chapterTitleByIdx[segIdx],
				Directives:   []ChapterLookDirective{},
			})
		}
	}

	for _, wItem := range parsed.ContinuityWarnings {
		if strings.TrimSpace(wItem.Issue) == "" {
			continue
		}
		sev := strings.ToLower(strings.TrimSpace(wItem.Severity))
		if sev != "info" {
			sev = "warn"
		}
		plan.ContinuityWarnings = append(plan.ContinuityWarnings, BatchPlanContinuityWarning{
			SegmentIndex:  wItem.SegmentIndex,
			ChapterTitle:  firstStr(chapterTitleByIdx[wItem.SegmentIndex], strings.TrimSpace(wItem.ChapterTitle)),
			Severity:      sev,
			CharacterName: strings.TrimSpace(wItem.CharacterName),
			Issue:         strings.TrimSpace(wItem.Issue),
			Suggestion:    strings.TrimSpace(wItem.Suggestion),
		})
	}
	if plan.Characters == nil {
		plan.Characters = []BatchPlanCharacter{}
	}
	if plan.Props == nil {
		plan.Props = []BatchPlanProp{}
	}
	if plan.Scenes == nil {
		plan.Scenes = []BatchPlanScene{}
	}
	if plan.ContinuityWarnings == nil {
		plan.ContinuityWarnings = []BatchPlanContinuityWarning{}
	}

	return map[string]any{
		"plan":      plan,
		"model":     chatRes["model"],
		"elapsedMs": time.Since(scanStart).Milliseconds(),
	}, nil
}

// POST /api/canvas/novel/bible/batch-apply
// Applies the user-approved cross-chapter Bible diff & Look Schedule into NovelProject.Vault
// and per-chapter NovelProjectChapter entries without mutating any read-only anchor chapters (#373).
func (s *Server) canvasNovelBibleBatchApply(w http.ResponseWriter, r *http.Request) (any, error) {
	var req BatchBiblePlanPayload
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	bookID := strings.TrimSpace(req.BookID)
	if bookID == "" && strings.TrimSpace(req.ProjectID) == "" {
		return nil, bad("缺少 bookId 或 projectId")
	}

	var meta *NovelBookMeta
	if bookID != "" {
		if m, err := loadNovelBookMeta(bookID); err == nil {
			mCopy := m
			meta = &mCopy
		}
	}
	bookTitle := firstStr(strings.TrimSpace(req.Title), func() string {
		if meta != nil {
			return meta.Title
		}
		return ""
	}(), "未命名连载小说")

	proj := s.findExistingNovelProjectForBook(req.ProjectID, bookID, bookTitle)
	if proj == nil {
		proj = &NovelProject{
			Title:        bookTitle,
			Genre:        strings.TrimSpace(req.Genre),
			EraSpec:      strings.TrimSpace(req.EraSpec),
			WorldSummary: strings.TrimSpace(req.WorldSummary),
			Style:        strings.TrimSpace(req.Style),
			BookID:       bookID,
			Vault: NovelBible{
				Title:        bookTitle,
				Genre:        strings.TrimSpace(req.Genre),
				EraSpec:      strings.TrimSpace(req.EraSpec),
				WorldSummary: strings.TrimSpace(req.WorldSummary),
				Style:        strings.TrimSpace(req.Style),
			},
		}
	} else {
		if proj.BookID == "" && bookID != "" {
			proj.BookID = bookID
		}
		if proj.Genre == "" && strings.TrimSpace(req.Genre) != "" {
			proj.Genre = strings.TrimSpace(req.Genre)
		}
		if proj.EraSpec == "" && strings.TrimSpace(req.EraSpec) != "" {
			proj.EraSpec = strings.TrimSpace(req.EraSpec)
		}
		if proj.WorldSummary == "" && strings.TrimSpace(req.WorldSummary) != "" {
			proj.WorldSummary = strings.TrimSpace(req.WorldSummary)
		}
		if proj.Style == "" && strings.TrimSpace(req.Style) != "" {
			proj.Style = strings.TrimSpace(req.Style)
		}
	}

	// Build incoming NovelBible containing ONLY user-approved assets & proposed Looks
	incoming := &NovelBible{
		ProjectID:    proj.ID,
		Title:        proj.Title,
		Genre:        proj.Genre,
		EraSpec:      proj.EraSpec,
		WorldSummary: proj.WorldSummary,
		Style:        proj.Style,
		NarrativePOV: proj.NarrativePOV,
	}
	addedLooks := 0
	addedAssets := 0
	// Track plan char/look IDs -> label so we can resolve canonical IDs after Vault merge
	planCharNamesByID := map[string]string{}
	planLookLabelByKey := map[string]string{}

	for _, c := range req.Characters {
		if !c.Approved || strings.TrimSpace(c.Name) == "" {
			continue
		}
		planCharNamesByID[strings.TrimSpace(c.ID)] = strings.TrimSpace(c.Name)
		nc := NovelCharacter{
			ID:           strings.TrimSpace(c.ID),
			Name:         strings.TrimSpace(c.Name),
			Aliases:      cleanStringList(c.Aliases, 8),
			RoleTag:      strings.TrimSpace(c.RoleTag),
			Scope:        normalizeBatchAssetScope(c.Scope, "arc"),
			BaseFeatures: strings.TrimSpace(c.BaseFeatures),
			Appearance:   strings.TrimSpace(c.Appearance),
		}
		if !c.IsExisting {
			addedAssets++
			if nc.Appearance != "" {
				nc.Looks = append(nc.Looks, NovelCharacterLook{
					ID:         "look_1",
					Label:      "默认常态",
					Appearance: nc.Appearance,
				})
				planLookLabelByKey[nc.Name+"::look_1"] = "默认常态"
			}
		}
		for _, ex := range c.ExistingLooks {
			planLookLabelByKey[nc.Name+"::"+strings.ToLower(strings.TrimSpace(ex.ID))] = ex.Label
		}
		for _, pl := range c.ProposedLooks {
			if !pl.Approved {
				continue
			}
			lbl := firstStr(strings.TrimSpace(pl.Label), strings.TrimSpace(pl.PeriodTag), "新造型")
			app := firstStr(strings.TrimSpace(pl.Appearance), nc.Appearance)
			if app == "" {
				continue
			}
			nc.Looks = append(nc.Looks, NovelCharacterLook{
				ID:          strings.TrimSpace(pl.ID),
				Label:       lbl,
				PeriodTag:   strings.TrimSpace(pl.PeriodTag),
				Appearance:  app,
				LockBaseRef: true,
			})
			planLookLabelByKey[nc.Name+"::"+strings.ToLower(strings.TrimSpace(pl.ID))] = lbl
			addedLooks++
		}
		incoming.Characters = append(incoming.Characters, nc)
	}
	redrawPropIDs := map[string]bool{}
	for _, p := range req.Props {
		if !p.Approved || strings.TrimSpace(p.Name) == "" {
			continue
		}
		if !p.IsExisting {
			addedAssets++
		}
		targetID := firstStr(strings.TrimSpace(p.MergeIntoID), strings.TrimSpace(p.ID))
		// If promoting an existing Vault prop's placeholder name in-place, pre-update Vault entry by ID so ID & RefSpecs align!
		if targetID != "" {
			for vi := range proj.Vault.Props {
				vp := &proj.Vault.Props[vi]
				if strings.EqualFold(vp.ID, targetID) {
					newCleanName := strings.Trim(strings.TrimSpace(p.Name), "《》 ")
					if newCleanName != "" && !strings.EqualFold(vp.Name, newCleanName) {
						vp.Aliases = cleanStringList(append(append([]string{vp.Name}, vp.Aliases...), p.Aliases...), 8)
						vp.Name = newCleanName
					}
					if p.RedrawRef {
						vp.RefSpecs = nil
						redrawPropIDs[strings.ToLower(vp.ID)] = true
					}
					break
				}
			}
		}
		var revCopy *int
		if p.RevealedAtSegment != nil && *p.RevealedAtSegment >= 0 {
			v := *p.RevealedAtSegment
			revCopy = &v
		}
		incoming.Props = append(incoming.Props, NovelProp{
			ID:                targetID,
			Name:              strings.Trim(strings.TrimSpace(p.Name), "《》 "),
			Aliases:           cleanStringList(p.Aliases, 8),
			Inscription:       strings.Trim(strings.TrimSpace(p.Inscription), "《》 "),
			RevealedAtSegment: revCopy,
			Scope:             normalizeBatchAssetScope(p.Scope, "arc"),
			Description:       strings.TrimSpace(p.Description),
		})
	}
	for _, sc := range req.Scenes {
		if !sc.Approved || strings.TrimSpace(sc.Name) == "" {
			continue
		}
		if !sc.IsExisting {
			addedAssets++
		}
		incoming.Scenes = append(incoming.Scenes, NovelScene{
			ID:          strings.TrimSpace(sc.ID),
			Name:        strings.TrimSpace(sc.Name),
			Scope:       normalizeBatchAssetScope(sc.Scope, "arc"),
			Description: strings.TrimSpace(sc.Description),
		})
	}

	if mv := mergeBibleIntoNovelVault(&proj.Vault, incoming); mv != nil {
		proj.Vault = *mv
	}
	if len(redrawPropIDs) > 0 {
		for vi := range proj.Vault.Props {
			if redrawPropIDs[strings.ToLower(proj.Vault.Props[vi].ID)] {
				proj.Vault.Props[vi].RefSpecs = nil
			}
		}
	}

	// Write per-chapter LookAssignments, LookDirectives, and EndState strictly for target schedules
	nowISO := time.Now().UTC().Format(time.RFC3339)
	appliedChapters := 0
	for _, cs := range req.ChapterSchedules {
		if cs.SegmentIndex < 0 {
			continue
		}
		lookAssign := map[string]string{}
		resolvedDirs := make([]ChapterLookDirective, 0, len(cs.Directives))
		for _, d := range cs.Directives {
			cName := firstStr(strings.TrimSpace(d.CharacterName), planCharNamesByID[strings.TrimSpace(d.CharacterID)])
			vc := matchVaultCharacter(&proj.Vault, d.CharacterID, cName, nil)
			if vc == nil {
				continue
			}
			wantLookKey := strings.ToLower(strings.TrimSpace(d.LookID))
			wantLabel := firstStr(strings.TrimSpace(d.LookLabel), planLookLabelByKey[vc.Name+"::"+wantLookKey])
			resolvedLk := resolveLookInCharacter(vc, wantLabel)
			if resolvedLk == nil {
				resolvedLk = resolveLookInCharacter(vc, d.LookID)
			}
			if resolvedLk == nil && len(vc.Looks) > 0 {
				resolvedLk = &vc.Looks[0]
			}
			lkID := ""
			lkLbl := wantLabel
			if resolvedLk != nil {
				lkID = resolvedLk.ID
				lkLbl = resolvedLk.Label
				lookAssign[vc.ID] = resolvedLk.ID
			}
			swID := ""
			if strings.TrimSpace(d.SwitchToLookID) != "" {
				swLbl := planLookLabelByKey[vc.Name+"::"+strings.ToLower(strings.TrimSpace(d.SwitchToLookID))]
				if swLk := resolveLookInCharacter(vc, firstStr(swLbl, d.SwitchToLookID)); swLk != nil {
					swID = swLk.ID
				}
			}
			resolvedDirs = append(resolvedDirs, ChapterLookDirective{
				CharacterID:    vc.ID,
				CharacterName:  vc.Name,
				LookID:         lkID,
				LookLabel:      lkLbl,
				SwitchToLookID: swID,
				SwitchTrigger:  strings.TrimSpace(d.SwitchTrigger),
				DeltaNote:      strings.TrimSpace(d.DeltaNote),
				Reason:         strings.TrimSpace(d.Reason),
			})
		}

		chTitle := strings.TrimSpace(cs.ChapterTitle)
		if chTitle == "" && meta != nil && cs.SegmentIndex < len(meta.Segments) {
			chTitle = firstStr(strings.TrimSpace(meta.Segments[cs.SegmentIndex].Title), fmt.Sprintf("第 %d 章", cs.SegmentIndex+1))
		}
		if chTitle == "" {
			chTitle = fmt.Sprintf("第 %d 章", cs.SegmentIndex+1)
		}
		segIdxVal := cs.SegmentIndex
		es := cloneChapterContinuityState(&cs.EndState)

		existing := findProjectChapterBySegment(proj, cs.SegmentIndex)
		if existing != nil {
			existing.LookAssignments = lookAssign
			existing.LookDirectives = resolvedDirs
			if es != nil {
				existing.EndState = es
			}
			if existing.ChapterBible != nil {
				applyChapterLookScheduleToBible(existing.ChapterBible, existing)
			}
			existing.UpdatedAt = nowISO
		} else {
			proj.Chapters = append(proj.Chapters, NovelProjectChapter{
				ID:              fmt.Sprintf("seg_%d", cs.SegmentIndex),
				Seq:             cs.SegmentIndex + 1,
				SegmentIndex:    &segIdxVal,
				Title:           chTitle,
				SliceLabel:      chTitle,
				Status:          "draft",
				LookAssignments: lookAssign,
				LookDirectives:  resolvedDirs,
				EndState:        es,
				UpdatedAt:       nowISO,
			})
		}
		appliedChapters++
	}

	sort.SliceStable(proj.Chapters, func(i, j int) bool {
		return proj.Chapters[i].Seq < proj.Chapters[j].Seq
	})
	saved, err := s.saveNovelProjectDoc(proj)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"project":         saved,
		"appliedChapters": appliedChapters,
		"addedLooks":      addedLooks,
		"addedAssets":     addedAssets,
	}, nil
}
