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
	BasisKind           string `json:"basisKind,omitempty"` // explicit(原文明写换装) | semantic(视觉语义隐性换装 #384)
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
3. **视觉语义隐性换装推理 + 区分「独立造型（proposedLooks）」与「瞬时微状态（deltaNote）」（极重要！）**：
   - **绝不只看原文是否明写“换了衣服”！**小说文字常常省去换衣交代，但放到漫画/动画视觉画面上，若角色身份、场合、季节或人生阶段已经切换却还穿着旧衣服，观感会极其违和。
   - **主动捕捉两类换装**：
     1) basisKind="explicit"（原文明写换装）：原文明确提到换衣、发制服、披战甲、易容伪装等；
     2) basisKind="semantic"（视觉语义隐性换装）：原文未写换衣细节，但剧情发生了**身份/阶层跃迁**（如开篇山村砍柴粗布短褐 → 拜入宗门成为弟子/杂役应穿门派青衣或整洁学徒服；流民/农家 → 入府做工/入仕）、**重大场合切换**（居家日常 → 正式拜师大典/宗门大比/赴宴/夜探潜行/长途赶路）、或**时间年龄跨度**（数年后长大/冬夏换季），从视觉导演视角必须建议新建独立造型！
   - 反之，如果只是短时局部变化（淋雨湿发、袖口沾泥、脸上擦伤），**不要**新建造型，写进对应章节 directives 的 deltaNote 即可。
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
          "basisKind": "semantic|explicit",
          "triggerQuote": "原文依据或语义场景转折（如：拜入七玄门成为外门杂役，画面不应继续穿村里砍柴破褂）",
          "reason": "为何需要独立定妆（20字内）"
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
			basisKind := strings.ToLower(strings.TrimSpace(pl.BasisKind))
			if basisKind != "explicit" && basisKind != "semantic" {
				if strings.Contains(pl.Reason+pl.TriggerQuote, "语义") || strings.Contains(pl.Reason+pl.TriggerQuote, "未写") || strings.Contains(pl.Reason+pl.TriggerQuote, "身份") || strings.Contains(pl.Reason+pl.TriggerQuote, "场合") {
					basisKind = "semantic"
				} else {
					basisKind = "explicit"
				}
			}
			item.ProposedLooks = append(item.ProposedLooks, BatchPlanLookProposal{
				ID:                  newID,
				Label:               lbl,
				PeriodTag:           strings.TrimSpace(pl.PeriodTag),
				Appearance:          app,
				TriggerChapterIndex: trigIdx,
				BasisKind:           basisKind,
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

	// Write per-chapter LookAssignments, LookDirectives, Active*IDs, and EndState strictly for target schedules (#373, #386)
	rawBookContent := ""
	if strings.TrimSpace(req.BookID) != "" {
		if rawBook, err := loadNovelBookContent(req.BookID); err == nil {
			rawBookContent = rawBook
		}
	}
	appendUniqueID := func(list []string, seen map[string]bool, id string) []string {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			return list
		}
		seen[id] = true
		return append(list, id)
	}
	containsAnyToken := func(corpus string, primary string, aliases []string) bool {
		if corpus == "" {
			return false
		}
		if p := strings.TrimSpace(primary); len([]rune(p)) >= 2 && strings.Contains(corpus, p) {
			return true
		}
		for _, al := range aliases {
			if a := strings.TrimSpace(al); len([]rune(a)) >= 2 && strings.Contains(corpus, a) {
				return true
			}
		}
		return false
	}

	nowISO := time.Now().UTC().Format(time.RFC3339)
	appliedChapters := 0
	for _, cs := range req.ChapterSchedules {
		if cs.SegmentIndex < 0 {
			continue
		}
		lookAssign := map[string]string{}
		resolvedDirs := make([]ChapterLookDirective, 0, len(cs.Directives))
		activeCharSeen := map[string]bool{}
		activePropSeen := map[string]bool{}
		activeSceneSeen := map[string]bool{}
		var activeCharIDs, activePropIDs, activeSceneIDs []string

		for _, d := range cs.Directives {
			cName := firstStr(strings.TrimSpace(d.CharacterName), planCharNamesByID[strings.TrimSpace(d.CharacterID)])
			vc := matchVaultCharacter(&proj.Vault, d.CharacterID, cName, nil)
			if vc == nil {
				continue
			}
			activeCharIDs = appendUniqueID(activeCharIDs, activeCharSeen, vc.ID)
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

		// Index active characters, props, and scenes appearing in this chapter for instant chapter-strip filtering (#386)
		segText := ""
		if meta != nil && cs.SegmentIndex < len(meta.Segments) && rawBookContent != "" {
			segSlice := sliceNovelBySegments(*meta, rawBookContent, cs.SegmentIndex, cs.SegmentIndex)
			segText = strings.TrimSpace(asString(segSlice["text"]))
		}
		endCorpus := strings.TrimSpace(cs.EndState.Location + " " + cs.EndState.Summary + " " + strings.Join(cs.EndState.KeyProps, " "))
		fullChCorpus := segText + "\n" + endCorpus
		for _, vc := range proj.Vault.Characters {
			if containsAnyToken(fullChCorpus, vc.Name, vc.Aliases) {
				activeCharIDs = appendUniqueID(activeCharIDs, activeCharSeen, vc.ID)
			}
		}
		for _, vp := range proj.Vault.Props {
			if containsAnyToken(fullChCorpus, vp.Name, vp.Aliases) {
				activePropIDs = appendUniqueID(activePropIDs, activePropSeen, vp.ID)
			}
		}
		for _, vs := range proj.Vault.Scenes {
			if containsAnyToken(fullChCorpus, vs.Name, nil) {
				activeSceneIDs = appendUniqueID(activeSceneIDs, activeSceneSeen, vs.ID)
			}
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
			if len(activeCharIDs) > 0 {
				existing.ActiveCharacterIDs = activeCharIDs
			}
			if len(activePropIDs) > 0 {
				existing.ActivePropIDs = activePropIDs
			}
			if len(activeSceneIDs) > 0 {
				existing.ActiveSceneIDs = activeSceneIDs
			}
			if es != nil {
				existing.EndState = es
			}
			if existing.ChapterBible != nil {
				applyChapterLookScheduleToBible(existing.ChapterBible, existing)
			}
			existing.UpdatedAt = nowISO
		} else {
			proj.Chapters = append(proj.Chapters, NovelProjectChapter{
				ID:                 fmt.Sprintf("seg_%d", cs.SegmentIndex),
				Seq:                cs.SegmentIndex + 1,
				SegmentIndex:       &segIdxVal,
				Title:              chTitle,
				SliceLabel:         chTitle,
				Status:             "draft",
				ActiveCharacterIDs: activeCharIDs,
				ActivePropIDs:      activePropIDs,
				ActiveSceneIDs:     activeSceneIDs,
				LookAssignments:    lookAssign,
				LookDirectives:     resolvedDirs,
				EndState:           es,
				UpdatedAt:          nowISO,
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

// ---------- Interactive AI Wardrobe Advisor Chat Endpoint (#384) ----------

type BatchBibleAdviseLookOp struct {
	CharacterID         string `json:"characterId,omitempty"`
	CharacterName       string `json:"characterName"`
	LookID              string `json:"lookId,omitempty"`
	Label               string `json:"label"`
	PeriodTag           string `json:"periodTag,omitempty"`
	Appearance          string `json:"appearance"`
	TriggerChapterIndex int    `json:"triggerChapterIndex"`
	BasisKind           string `json:"basisKind,omitempty"` // explicit | semantic
	TriggerQuote        string `json:"triggerQuote,omitempty"`
	Reason              string `json:"reason,omitempty"`
}

type BatchBibleAdviseDirectiveOp struct {
	SegmentIndex   int    `json:"segmentIndex"`
	CharacterID    string `json:"characterId,omitempty"`
	CharacterName  string `json:"characterName"`
	LookID         string `json:"lookId,omitempty"`
	LookLabel      string `json:"lookLabel,omitempty"`
	SwitchToLookID string `json:"switchToLookId,omitempty"`
	SwitchTrigger  string `json:"switchTrigger,omitempty"`
	DeltaNote      string `json:"deltaNote,omitempty"`
	Reason         string `json:"reason,omitempty"`
}

type BatchBibleAdvisePatch struct {
	AddOrUpdateLooks []BatchBibleAdviseLookOp      `json:"addOrUpdateLooks,omitempty"`
	UpdateDirectives []BatchBibleAdviseDirectiveOp `json:"updateDirectives,omitempty"`
}

// POST /api/canvas/novel/bible/batch-advise
// Interactive AI Wardrobe Director chat inside the Cross-Chapter Bible Studio (#384).
// Evaluates both explicit text and visual-semantic outfit transitions (e.g. woodcutter village
// clothes -> martial/cultivation sect uniform) and optionally returns a structured patch users
// can apply to the Look cards in one click.
func (s *Server) canvasNovelBibleBatchAdvise(w http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	var req struct {
		BookID         string                  `json:"bookId"`
		ProjectID      string                  `json:"projectId"`
		SegmentIndices []int                   `json:"segmentIndices"`
		Plan           *BatchBiblePlanPayload  `json:"plan"`
		History        []providers.ChatMessage `json:"history"`
		UserPrompt     string                  `json:"userPrompt"`
		ModelRef       string                  `json:"modelRef"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	userAsk := strings.TrimSpace(req.UserPrompt)
	if userAsk == "" {
		return nil, bad("请输入希望 AI 造型顾问解答或调整的问题")
	}

	var contextBuf strings.Builder
	bookID := strings.TrimSpace(req.BookID)
	var segs []int
	if req.Plan != nil && len(req.Plan.SegmentIndices) > 0 {
		segs = append(segs, req.Plan.SegmentIndices...)
	} else {
		segs = append(segs, req.SegmentIndices...)
	}
	sort.Ints(segs)

	if bookID != "" {
		if meta, err := loadNovelBookMeta(bookID); err == nil {
			contextBuf.WriteString(fmt.Sprintf("【小说书名】《%s》\n", meta.Title))
			if content, cErr := loadNovelBookContent(bookID); cErr == nil && len(segs) > 0 {
				budget := 6000 / len(segs)
				if budget > 1600 {
					budget = 1600
				}
				if budget < 600 {
					budget = 600
				}
				contextBuf.WriteString("【目标章节剧情摘录】\n")
				for _, segIdx := range segs {
					if segIdx < 0 || segIdx >= len(meta.Segments) {
						continue
					}
					seg := meta.Segments[segIdx]
					sl := sliceNovelBySegments(meta, content, segIdx, segIdx)
					txt := sampleChapterForBatchBible(asString(sl["text"]), budget)
					contextBuf.WriteString(fmt.Sprintf("- [segmentIndex=%d] 第%d章《%s》：%s\n", segIdx, segIdx+1, firstStr(seg.Title, fmt.Sprintf("第%d章", segIdx+1)), txt))
				}
			}
		}
	}

	if req.Plan != nil {
		contextBuf.WriteString("\n【当前画布的跨章造型与调度方案】\n")
		if req.Plan.EraSpec != "" {
			contextBuf.WriteString("- 年代与服制基准：" + req.Plan.EraSpec + "\n")
		}
		for _, ch := range req.Plan.Characters {
			var lkParts []string
			for _, ex := range ch.ExistingLooks {
				lkParts = append(lkParts, fmt.Sprintf("%s:%s(已有)", ex.ID, ex.Label))
			}
			for _, pl := range ch.ProposedLooks {
				tag := "新增"
				if !pl.Approved {
					tag = "未勾选"
				}
				lkParts = append(lkParts, fmt.Sprintf("%s:%s(%s/%s)", pl.ID, pl.Label, tag, firstStr(pl.BasisKind, "explicit")))
			}
			contextBuf.WriteString(fmt.Sprintf("- 人物 [%s] %s（%s）｜造型：%s\n", ch.ID, ch.Name, firstStr(ch.RoleTag, "角色"), strings.Join(lkParts, ", ")))
		}
		for _, cs := range req.Plan.ChapterSchedules {
			var dParts []string
			for _, d := range cs.Directives {
				s := fmt.Sprintf("%s用%s(%s)", d.CharacterName, firstStr(d.LookID, "look_1"), d.LookLabel)
				if d.SwitchToLookID != "" {
					s += fmt.Sprintf("→中途切%s(%s)", d.SwitchToLookID, d.SwitchTrigger)
				}
				if d.DeltaNote != "" {
					s += fmt.Sprintf("[微状态:%s]", d.DeltaNote)
				}
				dParts = append(dParts, s)
			}
			contextBuf.WriteString(fmt.Sprintf("- 第%d章(segmentIndex=%d)调度：%s\n", cs.SegmentIndex+1, cs.SegmentIndex, firstStr(strings.Join(dParts, "；"), "暂无")))
		}
	} else if proj := s.findExistingNovelProjectForBook(req.ProjectID, bookID, ""); proj != nil {
		if roster := formatVaultRosterForAnalyze(&proj.Vault); roster != "" {
			contextBuf.WriteString("\n" + roster)
		}
	}

	sysPrompt := `你是顶级国漫/动画影视的「服化造型与视觉连续性总监（AI Wardrobe Advisor）」。
你的职责是通过简洁、专业、直击痛点的中文对话，协助创作者审校和设计跨章节角色造型。

核心审美与视觉语义铁律（极重要）：
1. **看视觉语义，不只看字面**：小说原文往往不会专门交代“某人换了衣服”，但落到漫画/动画画面上，一旦发生**身份跃迁**（如开篇山村砍柴粗布短褂 → 拜入宗门杂役/弟子穿青衣门服）、**场合切换**（居家日常 → 正式大典/比武/赴宴/潜行夜探/远行）、**季节或年龄跨度**，如果不换装在视觉上就会极度违和！请主动站在观众和美术导演视角识别这类「视觉语义隐性换装（basisKind="semantic"）」。
2. **克制精简，区分真换装与微状态**：只对跨多镜/跨章的显著变化建议建独立造型；临时淋雨、沾泥、擦伤等直接作为 deltaNote 建议，替用户省定妆图成本。
3. **可直接输出一键采纳补丁（patch）**：如果你的建议包含具体的新增/修改造型，或调整某章角色造型调度，请同时填在 JSON 的 patch 字段里（无具体改动时 patch 留空对象即可），方便用户一键点击应用到卡片。

严格只输出一个 JSON 对象，不要包含 Markdown 代码块：
{
  "reply": "给用户的清晰建议（分段分点，200字以内，说明为什么在视觉上需要这样安排）",
  "patch": {
    "addOrUpdateLooks": [
      {
        "characterId": "char_1",
        "characterName": "韩立",
        "lookId": "已有造型填原ID，新增填new_look_x或留空",
        "label": "造型简称如：七玄门青衣杂役",
        "periodTag": "适用阶段如：第3章入山后~第5章",
        "appearance": "完整静态服饰发型特征描述（保留同人五官骨相）",
        "triggerChapterIndex": 2,
        "basisKind": "semantic|explicit",
        "triggerQuote": "语义转折或原文依据（如：从山村砍柴进入七玄门成为杂役，视觉上应换为门派青衣）",
        "reason": "视觉导演理由（20字内）"
      }
    ],
    "updateDirectives": [
      {
        "segmentIndex": 2,
        "characterId": "char_1",
        "characterName": "韩立",
        "lookId": "look_1",
        "lookLabel": "村野粗布少年",
        "switchToLookId": "new_look_x",
        "switchTrigger": "拜入七玄门入山后切换青衣杂役服",
        "deltaNote": "",
        "reason": "身份从村野少年转为门派杂役"
      }
    ]
  }
}`

	msgs := make([]providers.ChatMessage, 0, len(req.History)+2)
	msgs = append(msgs, providers.ChatMessage{
		Role:    "user",
		Content: "以下是本次小说与当前跨章造型卡片的上下文，请作为我的专属服化造型顾问基于此回答：\n" + contextBuf.String(),
	})
	msgs = append(msgs, providers.ChatMessage{
		Role:    "assistant",
		Content: "明白，我已通读所选章节与当前造型卡片，请直接告诉我你想排查的视觉穿帮、想新增的造型，或让我主动给出视觉语义换装建议。",
	})
	// Keep last 8 turns of history to stay fast & focused
	histStart := 0
	if len(req.History) > 8 {
		histStart = len(req.History) - 8
	}
	for _, m := range req.History[histStart:] {
		role := strings.ToLower(strings.TrimSpace(m.Role))
		if (role == "user" || role == "assistant") && strings.TrimSpace(asString(m.Content)) != "" {
			msgs = append(msgs, providers.ChatMessage{Role: role, Content: strings.TrimSpace(asString(m.Content))})
		}
	}
	msgs = append(msgs, providers.ChatMessage{Role: "user", Content: userAsk})

	start := time.Now()
	llmCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	chatRes, err := s.executeHostChatWithJSONFallback(llmCtx, hostChatRequest{
		ModelRef:   strings.TrimSpace(req.ModelRef),
		Scene:      "canvas",
		Capability: "text",
		System:     sysPrompt,
		Messages:   msgs,
		JSONMode:   true,
	})
	if err != nil {
		if ctx.Err() == context.Canceled {
			return nil, bad("已取消 AI 造型顾问请求")
		}
		if llmCtx.Err() == context.DeadlineExceeded {
			return nil, bad("AI 造型顾问响应超时（超过 90 秒），请尝试切换更快的文本模型重试")
		}
		return nil, err
	}
	raw := strings.TrimSpace(asString(chatRes["text"]))
	cand := stripJSONCandidate(raw)

	var out struct {
		Reply string                 `json:"reply"`
		Patch *BatchBibleAdvisePatch `json:"patch"`
	}
	if uErr := json.Unmarshal([]byte(cand), &out); uErr != nil || strings.TrimSpace(out.Reply) == "" {
		// Graceful plain-text fallback so advisor NEVER fails even if a model replies in prose!
		out.Reply = firstStr(strings.TrimSpace(raw), "已完成分析，但未能解析为结构化补丁，请换个问法或再试一次。")
		out.Patch = nil
	}
	if out.Patch != nil && len(out.Patch.AddOrUpdateLooks) == 0 && len(out.Patch.UpdateDirectives) == 0 {
		out.Patch = nil
	}
	return map[string]any{
		"reply":     strings.TrimSpace(out.Reply),
		"patch":     out.Patch,
		"model":     chatRes["model"],
		"elapsedMs": time.Since(start).Milliseconds(),
	}, nil
}
