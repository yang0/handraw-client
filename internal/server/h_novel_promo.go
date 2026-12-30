package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	xdraw "golang.org/x/image/draw"

	"github.com/yang0/handraw-client/internal/providers"
	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/store"
)

// reNovelStoryChapterHeading matches actual story chapter/section headings while excluding
// volume/arc wrappers (卷/部/篇) so a single chapter preceded by a volume title is not
// miscounted as 2 chapters (#320).
var reNovelStoryChapterHeading = regexp.MustCompile(`(?im)^\s*(?:第[一二三四五六七八九十百千万零〇0-9]+[章节回集幕](?:\s|$|[：:、.·\-—《「【（(])|Chapter\s+\d+(?:\s|$|[：:.\-—])|【第[一二三四五六七八九十百千万零〇0-9]+[章节回集幕].*?】).*$`)

type novelEpisodeGuidance struct {
	ChapterCount      int
	ChapterHeadings   []string
	HasTrailingStub   bool
	TrailingStubRunes int
	MinEpisodes       int
	MaxEpisodes       int
	PreferredHint     int
	SplitAdvice       string
}

// analyzeNovelEpisodeStructure inspects chapter boundaries and text length to recommend
// coherence-first episode bounds without chopping a single chapter or arc in half (#320).
func analyzeNovelEpisodeStructure(rawText string, runeLen int) novelEpisodeGuidance {
	cleaned := strings.ReplaceAll(strings.ReplaceAll(rawText, "\r\n", "\n"), "\r", "\n")
	rawLocs := reNovelStoryChapterHeading.FindAllStringIndex(cleaned, 24)

	type headingSpan struct {
		title     string
		byteStart int
	}
	var spans []headingSpan
	for _, loc := range rawLocs {
		line := strings.TrimSpace(cleaned[loc[0]:loc[1]])
		// Guard against normal prose lines accidentally starting with "第一章..."
		if line == "" || len([]rune(line)) > 48 {
			continue
		}
		spans = append(spans, headingSpan{title: line, byteStart: loc[0]})
	}

	g := novelEpisodeGuidance{}
	// If a multi-chapter slice ends with a tiny trailing chapter stub (< 700 runes, e.g. from
	// fixed-window slicing of a full book), do not inflate chapter count for that stub.
	if len(spans) >= 2 {
		lastBody := strings.TrimSpace(cleaned[spans[len(spans)-1].byteStart:])
		lastRunes := len([]rune(lastBody))
		if lastRunes < 700 {
			g.HasTrailingStub = true
			g.TrailingStubRunes = lastRunes
			spans = spans[:len(spans)-1]
		}
	}

	g.ChapterCount = len(spans)
	for i, sp := range spans {
		if i >= 10 {
			break
		}
		g.ChapterHeadings = append(g.ChapterHeadings, sp.title)
	}

	switch {
	case g.ChapterCount == 1:
		if runeLen <= 7500 {
			g.MinEpisodes, g.MaxEpisodes, g.PreferredHint = 1, 2, 1
			g.SplitAdvice = "原文仅包含 1 个完整章节，强烈建议合并为 1 集完整叙事（可通过增加本集配图张数至 7~10 张承载画面细节）；除非本章内部明显包含两个各自完整起承转合的独立大事件，否则绝不要把单章硬腰斩成两段导致阅读断裂。"
		} else {
			g.MinEpisodes, g.MaxEpisodes, g.PreferredHint = 1, 3, 2
			g.SplitAdvice = "原文为超长单章，请优先按自然场景转场与完整冲突弧光拆为 1~2 集，绝不在同一场戏或对话中途硬截断。"
		}
	case g.ChapterCount >= 2:
		avgPerCh := runeLen / g.ChapterCount
		minEp := g.ChapterCount / 2
		if minEp < 1 {
			minEp = 1
		}
		if minEp > 6 {
			minEp = 6
		}
		maxEp := g.ChapterCount
		if avgPerCh > 6500 {
			maxEp = g.ChapterCount + 1
		}
		if maxEp > 10 {
			maxEp = 10
		}
		if minEp > maxEp {
			minEp = maxEp
		}
		pref := (runeLen + 2250) / 4500
		if pref < minEp {
			pref = minEp
		}
		if pref > maxEp {
			pref = maxEp
		}
		g.MinEpisodes, g.MaxEpisodes, g.PreferredHint = minEp, maxEp, pref
		g.SplitAdvice = fmt.Sprintf("原文检测到 %d 个完整章节。请严格以完整章节边界或完整剧情弧光为单位分集（相邻短章若共属同一事件可合并为 1 集，绝不把单一章节从中间硬腰斩成两段导致阅读不连贯）。", g.ChapterCount)
	default:
		switch {
		case runeLen <= 5500:
			g.MinEpisodes, g.MaxEpisodes, g.PreferredHint = 1, 2, 1
		case runeLen <= 10500:
			g.MinEpisodes, g.MaxEpisodes, g.PreferredHint = 1, 3, 2
		case runeLen <= 18000:
			g.MinEpisodes, g.MaxEpisodes, g.PreferredHint = 2, 4, 3
		default:
			g.MinEpisodes, g.MaxEpisodes, g.PreferredHint = 3, 6, 4
		}
		g.SplitAdvice = "原文未标注明显章节标题，请按完整事件弧光与时空转场切分：单一完整事件强烈建议保持 1 集（宁可 1 集饱满连贯，绝不硬拆凑数）；多事件仅在阶段性冲突收束、新悬念刚起处自然换集。"
	}
	if g.HasTrailingStub {
		g.SplitAdvice += fmt.Sprintf("（注意：文本末尾仅有约 %d 字的下一章残段，请直接忽略该未展开残尾留待下一批处理，勿单独强凑一集。）", g.TrailingStubRunes)
	}
	return g
}

var chineseCompoundSurnames = map[string]bool{
	"欧阳": true, "司马": true, "诸葛": true, "上官": true, "慕容": true,
	"独孤": true, "东方": true, "西门": true, "南宫": true, "北冥": true,
	"皇甫": true, "令狐": true, "长孙": true, "宇文": true, "端木": true,
	"百里": true, "公孙": true, "轩辕": true, "夏侯": true, "尉迟": true,
	"太史": true, "申屠": true, "闻人": true, "澹台": true, "司徒": true,
	"司空": true, "钟离": true, "鲜于": true, "公冶": true, "宗政": true,
	"濮阳": true, "淳于": true, "单于": true, "公羊": true, "赫连": true,
	"拓跋": true,
}

var nonSurnamePrefixes = map[rune]bool{
	'老': true, '小': true, '大': true, '阿': true, '第': true,
	'师': true, '前': true, '废': true, '新': true, '圣': true,
	'神': true, '魔': true, '仙': true, '妖': true, '鬼': true,
	'黑': true, '白': true, '红': true, '青': true, '紫': true,
}

func isHanRune(r rune) bool {
	return r >= 0x4e00 && r <= 0x9fff
}

// extractChineseSurname heuristically extracts a 1- or 2-character Chinese surname from a
// character's full name without hardcoding any specific novel or person (#320).
func extractChineseSurname(name string) string {
	s := strings.TrimSpace(name)
	s = strings.Trim(s, "《》「」『』\"'（）()")
	runes := []rune(s)
	if len(runes) < 2 {
		return ""
	}
	if len(runes) >= 3 {
		two := string(runes[:2])
		if chineseCompoundSurnames[two] {
			return two
		}
	}
	if !isHanRune(runes[0]) || !isHanRune(runes[1]) || nonSurnamePrefixes[runes[0]] {
		return ""
	}
	return string(runes[:1])
}

func isRelativeRoleTag(roleTag string) bool {
	rt := strings.TrimSpace(roleTag)
	if rt == "" {
		return false
	}
	for _, kw := range []string{
		"之父", "之母", "之兄", "之姐", "之妹", "之弟", "之叔", "之伯", "之姑", "之爷", "之奶",
		"父母", "父亲", "母亲", "亲父", "亲母", "生父", "生母", "养父", "养母",
		"兄长", "大哥", "二哥", "姐姐", "妹妹", "弟弟", "叔父", "伯父", "三叔", "大伯",
		"祖父", "祖母", "爷爷", "奶奶", "家人", "双亲",
	} {
		if strings.Contains(rt, kw) {
			return true
		}
	}
	return false
}

// detectNovelPOVProtagonist finds the first-person POV anchor character from NovelBible.
func detectNovelPOVProtagonist(bible *NovelBible) string {
	if bible == nil {
		return ""
	}
	isExcluded := func(rt string) bool {
		if isRelativeRoleTag(rt) {
			return true
		}
		for _, kw := range []string{"师父", "师尊", "师傅", "反派", "配角", "宿敌", "好友", "挚友", "妻子", "丈夫", "下属", "仆人"} {
			if strings.Contains(rt, kw) {
				return true
			}
		}
		return false
	}
	// Pass 1: explicit POV / primary protagonist marker.
	for _, ch := range bible.Characters {
		rt := strings.TrimSpace(ch.RoleTag)
		if isExcluded(rt) {
			continue
		}
		if strings.Contains(rt, "第一人称") || strings.Contains(rt, "叙述者") || strings.Contains(rt, "主角") || strings.Contains(rt, "主人公") {
			return strings.TrimSpace(ch.Name)
		}
	}
	// Pass 2: male/female lead tag.
	for _, ch := range bible.Characters {
		rt := strings.TrimSpace(ch.RoleTag)
		if isExcluded(rt) {
			continue
		}
		if strings.Contains(rt, "男主") || strings.Contains(rt, "女主") {
			return strings.TrimSpace(ch.Name)
		}
	}
	return ""
}

// detectNovelProtagonistRelatives identifies asset-table labels that represent the
// protagonist's own family members (e.g. "<protagonistSurname>父/母/兄/叔" or relative
// roleTags) so first-person prompts remind the LLM not to echo third-person labels (#320).
func detectNovelProtagonistRelatives(bible *NovelBible, protagonist string) []string {
	if bible == nil {
		return nil
	}
	surname := extractChineseSurname(protagonist)
	kinshipSuffixes := []string{
		"父", "母", "爹", "娘", "爸", "妈", "兄", "哥", "姐", "妹", "弟",
		"叔", "伯", "姑", "姨", "舅", "爷", "奶", "公", "婆",
		"老爹", "老娘", "家老爹", "家老娘", "老爷", "夫人",
		"大哥", "二哥", "三哥", "小妹", "大姐", "三叔", "大伯", "二叔",
	}
	seen := map[string]bool{}
	var out []string
	for _, ch := range bible.Characters {
		name := strings.TrimSpace(ch.Name)
		if name == "" || name == protagonist || seen[name] {
			continue
		}
		matched := false
		if isRelativeRoleTag(ch.RoleTag) {
			matched = true
		} else if surname != "" && strings.HasPrefix(name, surname) {
			suffix := strings.TrimPrefix(name, surname)
			for _, ks := range kinshipSuffixes {
				if suffix == ks {
					matched = true
					break
				}
			}
		}
		if matched {
			seen[name] = true
			out = append(out, name)
		}
	}
	return out
}

func novelPOVLabel(pov string) string {
	switch NormalizeNovelPOV(pov) {
	case "third_person":
		return "第三人称高张力电影感叙事"
	case "dialogue":
		return "名场面对话冲突驱动 + 短句旁白"
	default:
		return "第一人称沉浸代入视角（「我」）"
	}
}

// novelPOVPromptGuide returns generalizable, genre-agnostic narrative perspective &
// kinship/deixis rewriting rules shared across analyze, storyboard, and copy stages (#320).
func novelPOVPromptGuide(pov string, bible *NovelBible, stage string) string {
	norm := NormalizeNovelPOV(pov)
	switch norm {
	case "third_person":
		return "叙事视角规范（第三人称电影感）：统一使用客观第三人称称呼各角色，镜头感强、动作与神态描写克制利落，不突然切入「我」的旁白。"
	case "dialogue":
		return "叙事视角规范（名场面对话驱动）：以人物交锋台词为核心，配以精炼短句旁白交代神态与局势，台词称呼贴合角色身份与时代背景。"
	default:
		var sb strings.Builder
		sb.WriteString("第一人称（「我」）沉浸改写与称谓铁律（极重要）：\n")
		sb.WriteString("- 锁定视角主体：先锚定原著的核心视角主角为「我」。所有旁白、心理独白、悬念标题与画面文案均须站在「我」的亲历视角展开，旁白中不得再用主角的第三人称姓名称呼自己（仅在初次自我介绍或他人对话直呼主角名时保留原名）。\n")
		sb.WriteString("- 亲属与家族称谓自然转化（严禁第三人称「姓+亲属」机械残留）：原著第三人称常以「主角同姓+亲属/辈分」指代主角家人（如「某父/某母/某爹/某娘/某兄/某姐/某妹/某叔/某伯/某家老爹」等）。改为第一人称「我」后，凡属「我」自己的父母、兄妹、叔伯等直系/本家亲属，**绝不可再冠以主角自己的姓氏**，必须改回「我」口中自然且贴合时代语境的称呼——古风/仙侠/历史题材用「父亲/母亲」「爹/娘」「大哥/小妹」「三叔/大伯」「家里/我家」等，现代/都市题材用「我爸/我妈」「爸/妈」「我哥/我姐」「我家」等。\n")
		sb.WriteString("- 区分本家与外姓：对**非主角家族**的外姓人物（如外姓长辈、师门同门、对手家族等），保留原著正常称呼（如「某师兄」「某老爷」「某大夫」或直呼姓名），不要误改。\n")
		sb.WriteString("- 领属指代同步切换：将「主角的师父/主角一家/主角的房间」等第三人称抽离说法自然改为「我师父/师父」「我们一家/我家」「我房里」。\n")
		if protagonist := detectNovelPOVProtagonist(bible); protagonist != "" {
			sb.WriteString(fmt.Sprintf("- 本作视角锚点：当前第一人称「我」即主角「%s」", protagonist))
			if relatives := detectNovelProtagonistRelatives(bible, protagonist); len(relatives) > 0 {
				sb.WriteString(fmt.Sprintf("；设定资产表中的亲属识人标签（%s）仅供绑定角色外貌 ID，写入第一人称文案/旁白/台词时必须改用「我」的自然亲属称呼，切勿原样照抄", strings.Join(relatives, "、")))
			}
			sb.WriteString("。\n")
		} else if stage == "storyboard" || stage == "copy" {
			sb.WriteString("- 设定圣经资产表中的角色名（含「某父/某母」或主角本名）仅用于绑定视觉 ID 与画师识人；写入第一人称分镜文案、旁白气泡与推文正文时，严禁照搬「主角同姓+亲属」标签或用第三人称姓名称呼「我」自己。\n")
		}
		sb.WriteString("- 输出前通读自检：一旦发现同一句中「我」与「主角同姓+父/母/爹/娘/兄/弟/姐/妹/叔/伯」并存，或旁白以第三人称视角称呼「我」本人，必须立即改顺。")
		return sb.String()
	}
}

// sampleNovelTextForAnalysis keeps long novels within a safe LLM token window while
// preserving authentic plot details across either a single highlight excerpt or N episodes.
func sampleNovelTextForAnalysis(raw string, splitMode string, episodeCount int) string {
	cleaned := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(raw, "\r\n", "\n"), "\r", "\n"))
	runes := []rune(cleaned)
	if len(runes) == 0 {
		return ""
	}
	if splitMode != "episodes" {
		const singleCap = 12000
		if len(runes) <= singleCap {
			return cleaned
		}
		head := string(runes[:8000])
		tail := string(runes[len(runes)-4000:])
		return head + "\n\n……【中段略】……\n\n" + tail
	}

	const multiCap = 18000
	if len(runes) <= multiCap {
		return cleaned
	}
	if episodeCount < 2 {
		episodeCount = 3
	}
	if episodeCount > 15 {
		episodeCount = 15
	}
	perChunk := multiCap / episodeCount
	if perChunk < 900 {
		perChunk = 900
	}
	step := len(runes) / episodeCount
	var sb strings.Builder
	for i := 0; i < episodeCount; i++ {
		start := i * step
		end := start + perChunk
		if end > len(runes) {
			end = len(runes)
		}
		if start >= end {
			break
		}
		sb.WriteString(fmt.Sprintf("【原著分段采样 %d/%d】\n", i+1, episodeCount))
		sb.WriteString(strings.TrimSpace(string(runes[start:end])))
		sb.WriteString("\n\n")
	}
	return strings.TrimSpace(sb.String())
}

func builtinNovelBibles() []NovelBible {
	return []NovelBible{
		{
			ID:           "preset_novel_palace",
			Title:        "烬雪断簪录",
			Genre:        "古风悬疑言情",
			WorldSummary: "架空王朝冬夜皇城，朱墙白雪与冷冽宫灯交织，清冷克制的东方水墨手绘电影感",
			NarrativePOV: "first_person",
			Builtin:      true,
			Characters: []NovelCharacter{
				{
					ID:         "char_1",
					Name:       "沈清秋",
					RoleTag:    "女主",
					Appearance: "20岁清冷古风女子，乌黑长发松挽木簪配碎发，冷白皮丹凤眼，眼尾淡红，身穿素白交领广袖旧袄配青灰披风",
				},
				{
					ID:         "char_2",
					Name:       "谢危楼",
					RoleTag:    "男主",
					Appearance: "24岁冷峻权臣青年，墨发高束银冠，眉骨锋利狭长黑眸，左眼下有一颗小泪痣，身穿玄黑织金飞鱼大氅",
				},
			},
			Props: []NovelProp{
				{
					ID:          "prop_1",
					Name:        "青玉断簪",
					Description: "断成两截的温润青玉发簪，簪首精雕展翅凤鸟纹，断口锋利泛着淡淡冷青微光",
				},
				{
					ID:          "prop_2",
					Name:        "密诏火漆信",
					Description: "泛黄宣纸折叠的加急密函，封口盖着暗红麒麟火漆印，边角微焦",
				},
			},
			Scenes: []NovelScene{
				{
					ID:          "scene_1",
					Name:        "冷宫偏殿·雪夜",
					Description: "破败古风宫殿偏殿室内，雕花残破木窗外鹅毛大雪纷飞，木案上一盏孤烛摇曳，冷蓝雪光与暖黄烛火冷暖对撞",
				},
				{
					ID:          "scene_2",
					Name:        "朱雀长廊·风雪",
					Description: "皇城深宫朱红柱长廊，廊下悬挂白纱宫灯随寒风倾斜，青石阶积满厚雪与一串深脚印",
				},
			},
		},
	}
}

// ---------- Saved Novel Bibles CRUD ----------

func (s *Server) canvasNovelBibleList(w http.ResponseWriter, r *http.Request) (any, error) {
	items := builtinNovelBibles()
	if s.DB != nil {
		s.EnsureAssetKitsMigrated()
		s.assetKitMu.Lock()
		kits := s.listAssetKitsUnlocked()
		s.assetKitMu.Unlock()
		links := s.linkedNovelProjectsByKitID()
		for _, k := range kits {
			if k.IsDefaultInbox && len(k.Characters) == 0 && len(k.Props) == 0 && len(k.Scenes) == 0 {
				continue
			}
			pid := ""
			if lk, ok := links[k.ID]; ok {
				pid = lk.id
			}
			nb := k.ToNovelBible(pid)
			if norm := NormalizeNovelBible(&nb); norm != nil {
				norm.ID = k.ID
				norm.Builtin = false
				items = append(items, *norm)
			}
		}
	}
	return map[string]any{"items": items}, nil
}

func (s *Server) canvasNovelBibleSave(w http.ResponseWriter, r *http.Request) (any, error) {
	var in NovelBible
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	norm := NormalizeNovelBible(&in)
	if norm == nil || (norm.Title == "" && len(norm.Characters) == 0) {
		return nil, bad("请先填写小说标题或至少添加 1 位角色设定")
	}
	if norm.Title == "" {
		norm.Title = "未命名小说设定集"
	}
	norm.Builtin = false
	s.EnsureAssetKitsMigrated()
	s.assetKitMu.Lock()
	defer s.assetKitMu.Unlock()
	rawID := strings.TrimSpace(norm.ID)
	var kit *AssetKit
	if rawID != "" && !strings.HasPrefix(rawID, "preset_") && rawID != "__custom__" {
		if existing, err := s.loadAssetKitDocUnlocked(rawID); err == nil && existing != nil {
			kit = existing
		}
	}
	if kit == nil {
		if rawID == "" || strings.HasPrefix(rawID, "preset_") || rawID == "__custom__" {
			rawID = "kit_" + newShortID()
		}
		kit = &AssetKit{ID: rawID, Name: norm.Title}
	}
	kit.ApplyNovelBible(norm)
	saved, err := s.saveAssetKitDocUnlocked(kit)
	if err != nil {
		return nil, err
	}
	out := saved.ToNovelBible(norm.ProjectID)
	out.ID = saved.ID
	out.Builtin = false
	return map[string]any{"bible": &out, "kit": saved}, nil
}

func (s *Server) canvasNovelBibleDelete(w http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" || strings.HasPrefix(id, "preset_") {
		return nil, bad("内置示例设定集不可删除")
	}
	if id == defaultAssetKitID {
		return nil, bad("默认资料库不可删除")
	}
	s.EnsureAssetKitsMigrated()
	if err := s.DB.DeleteDocHard(assetKitDocKind, id); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true}, nil
}

// ---------- Novel Analysis (World Bible + Episode Outlines) ----------

func mergeIncrementalNovelBible(existing, incoming *NovelBible) *NovelBible {
	normInc := NormalizeNovelBible(incoming)
	normEx := NormalizeNovelBible(existing)
	if normEx == nil {
		return normInc
	}
	if normInc == nil {
		return normEx
	}
	merged := *normEx
	if merged.Title == "" {
		merged.Title = normInc.Title
	}
	if merged.Genre == "" {
		merged.Genre = normInc.Genre
	}
	if merged.WorldSummary == "" {
		merged.WorldSummary = normInc.WorldSummary
	}
	if merged.Style == "" {
		merged.Style = normInc.Style
	}
	merged.NarrativePOV = normInc.NarrativePOV

	charByName := map[string]int{}
	for i, ch := range merged.Characters {
		charByName[strings.ToLower(strings.TrimSpace(ch.Name))] = i
	}
	for _, ch := range normInc.Characters {
		k := strings.ToLower(strings.TrimSpace(ch.Name))
		if k == "" {
			continue
		}
		if idx, ok := charByName[k]; ok {
			if merged.Characters[idx].Appearance == "" {
				merged.Characters[idx].Appearance = ch.Appearance
			}
			if merged.Characters[idx].RoleTag == "" {
				merged.Characters[idx].RoleTag = ch.RoleTag
			}
			if merged.Characters[idx].VoiceID == "" && ch.VoiceID != "" {
				merged.Characters[idx].VoiceID = ch.VoiceID
			}
			if merged.Characters[idx].VoicePrompt == "" && ch.VoicePrompt != "" {
				merged.Characters[idx].VoicePrompt = ch.VoicePrompt
			}
			if merged.Characters[idx].AuditionLine == "" && ch.AuditionLine != "" {
				merged.Characters[idx].AuditionLine = ch.AuditionLine
			}
			for lIdx := range merged.Characters[idx].Looks {
				dst := &merged.Characters[idx].Looks[lIdx]
				for _, incLk := range ch.Looks {
					if strings.EqualFold(dst.ID, incLk.ID) || strings.EqualFold(dst.Label, incLk.Label) {
						if dst.VoicePrompt == "" && incLk.VoicePrompt != "" {
							dst.VoicePrompt = incLk.VoicePrompt
						}
						if dst.VoiceID == "" && incLk.VoiceID != "" {
							dst.VoiceID = incLk.VoiceID
						}
						if dst.AuditionLine == "" && incLk.AuditionLine != "" {
							dst.AuditionLine = incLk.AuditionLine
						}
					}
				}
			}
			if ch.Wardrobe != "" && merged.Characters[idx].Wardrobe == "" {
				merged.Characters[idx].Wardrobe = ch.Wardrobe
			}
			continue
		}
		if len(merged.Characters) < 36 {
			ch.ID = fmt.Sprintf("char_%d", len(merged.Characters)+1)
			charByName[k] = len(merged.Characters)
			merged.Characters = append(merged.Characters, ch)
		}
	}

	propByName := map[string]int{}
	for i, pr := range merged.Props {
		propByName[strings.ToLower(strings.TrimSpace(pr.Name))] = i
	}
	for _, pr := range normInc.Props {
		k := strings.ToLower(strings.TrimSpace(pr.Name))
		if k == "" {
			continue
		}
		if idx, ok := propByName[k]; ok {
			if merged.Props[idx].Description == "" {
				merged.Props[idx].Description = pr.Description
			}
			continue
		}
		if len(merged.Props) < 24 {
			pr.ID = fmt.Sprintf("prop_%d", len(merged.Props)+1)
			propByName[k] = len(merged.Props)
			merged.Props = append(merged.Props, pr)
		}
	}

	sceneByName := map[string]int{}
	for i, sc := range merged.Scenes {
		sceneByName[strings.ToLower(strings.TrimSpace(sc.Name))] = i
	}
	for _, sc := range normInc.Scenes {
		k := strings.ToLower(strings.TrimSpace(sc.Name))
		if k == "" {
			continue
		}
		if idx, ok := sceneByName[k]; ok {
			if merged.Scenes[idx].Description == "" {
				merged.Scenes[idx].Description = sc.Description
			}
			continue
		}
		if len(merged.Scenes) < 24 {
			sc.ID = fmt.Sprintf("scene_%d", len(merged.Scenes)+1)
			sceneByName[k] = len(merged.Scenes)
			merged.Scenes = append(merged.Scenes, sc)
		}
	}
	return NormalizeNovelBible(&merged)
}

func novelAdaptStyleLabel(style string) string {
	switch NormalizeNovelAdaptStyle(style) {
	case "faithful_immersive":
		return "忠实原著沉浸流（顺叙保韵味、反常细节与人物语感留人）"
	default:
		return "爆款强钩子推文（强信息差、高张力开场钩与先喂肉再留钩）"
	}
}

// novelAdaptStyleGuide provides genre-agnostic dramatic craft rules distilled from
// top-performing short-drama / motion-comic pipelines without any book hardcoding (#323).
func novelAdaptStyleGuide(style string) string {
	switch NormalizeNovelAdaptStyle(style) {
	case "faithful_immersive":
		return `改编节奏风格「忠实原著沉浸流」：
- 尊重原著叙事顺序与题材韵味（适合慢热仙侠、群像权谋、温情生活流、悬疑铺陈），绝不为了凑冲突硬塞狗血吵架或强行魔改人物立场。
- 开场钩子（openingHook）优先用「反常静景细节 / 命运转折前的细微异样 / 极具人物辨识度的原著锋芒短句或点睛独白」抓住好奇心，不搞千篇一律的“前3秒掀桌打脸”。
- 依然必须遵循“看得见的动作 + 因果咬合”：把冗长背景说明转化为具体场景动作、实物细节与人物微表情，完整保留原著语感、人物说话锋芒与前后呼应的伏笔包袱。`
	default:
		return `改编节奏风格「爆款强钩子推文」：
- 以高完读率与强代入感为核心：开场直接切在“危机已烧到眉毛、信息差刚露冰山一角、或单看动作与物证就能瞬间勾起好奇”的那一拍；若原著开篇铺垫偏慢，允许提炼本段最具冲击力的一幕作「冷开钩子」切入，再自然补齐前因因果（绝不断桥、绝不编造原著没有的假剧情）。
- 开场钩子（openingHook）从六种具象路数中择最贴合本段剧情的一种落地：**行动钩**（正在干一件一失手就完蛋的险事）、**恶果钩**（前一步决定立刻反噬）、**穿帮钩**（嘴上说辞与露出物证正面撞车）、**变脸钩**（熟人突翻脸或强弱瞬间易位）、**逼宫钩**（当场二选一退无可退）、**漏底钩**（观众先瞥见颠覆认知的细节而对手浑然不知）。
- 全程抓紧「信息差」（谁知道真相、谁在误判、观众先看到了什么暗线），让每集既有看得见的阶段兑现（payoff），又有让人忍不住追下一集的具象悬念（cliffhanger）。`
	}
}

type novelAnalyzeParams struct {
	ProjectID         string      `json:"projectId"` // serialized NovelProject container (#329)
	EraSpec           string      `json:"eraSpec"`   // concrete historical/material era anchor (#330)
	Title             string      `json:"title"`
	Text              string      `json:"text"`
	BookID            string      `json:"bookId"`
	SegmentIndex      *int        `json:"segmentIndex,omitempty"` // 0-based book segment index to apply chapter Look schedule (#373)
	StartRune         int         `json:"startRune"`
	WindowRunes       int         `json:"windowRunes"`
	ExistingBible     *NovelBible `json:"existingBible"`
	IncrementalBible  bool        `json:"incrementalBible"`
	SplitMode         string      `json:"splitMode"`         // single | episodes
	EpisodeCount      int         `json:"episodeCount"`      // 1..15 (0 = AI recommended)
	EpisodeCountAuto  bool        `json:"episodeCountAuto"`  // true = AI recommends episode count (#318)
	DefaultImageCount int         `json:"defaultImageCount"` // 4..12 (0 = AI recommended)
	ImageCountAuto    bool        `json:"imageCountAuto"`    // true = AI recommends per-episode image count (#318)
	NarrativePOV      string      `json:"narrativePov"`      // first_person | third_person | dialogue
	AdaptStyle        string      `json:"adaptStyle"`        // viral_hook | faithful_immersive (#323)
	PreviousContext   string      `json:"previousContext"`   // ending handoff summary from prior chapter (#328)
	Direction         string      `json:"direction"`
	ModelRef          string      `json:"modelRef"`
}

func (s *Server) canvasNovelAnalyze(w http.ResponseWriter, r *http.Request) (any, error) {
	var req novelAnalyzeParams
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	return s.executeNovelAnalyze(r.Context(), req)
}

func (s *Server) executeNovelAnalyze(ctx context.Context, req novelAnalyzeParams) (map[string]any, error) {

	var proj *NovelProject
	if pid := strings.TrimSpace(req.ProjectID); pid != "" {
		if loaded, pErr := s.loadNovelProject(pid); pErr == nil && loaded != nil {
			proj = loaded
		}
	}
	if proj == nil && (strings.TrimSpace(req.BookID) != "" || strings.TrimSpace(req.Title) != "") {
		proj = s.findNovelProjectByBookOrTitle(req.BookID, req.Title)
	}
	if proj != nil {
		if strings.TrimSpace(req.Title) == "" && proj.Title != "" {
			req.Title = proj.Title
		}
		if strings.TrimSpace(req.EraSpec) == "" && proj.EraSpec != "" {
			req.EraSpec = proj.EraSpec
		}
		if strings.TrimSpace(req.BookID) == "" && strings.TrimSpace(req.Text) == "" && proj.BookID != "" {
			req.BookID = proj.BookID
		}
		if strings.TrimSpace(req.PreviousContext) == "" && len(proj.Chapters) > 0 {
			for idx := len(proj.Chapters) - 1; idx >= 0; idx-- {
				if hs := strings.TrimSpace(proj.Chapters[idx].HandoffSummary); hs != "" {
					req.PreviousContext = hs
					break
				}
			}
		}
	}
	rawText := strings.TrimSpace(req.Text)
	if rawText == "" && strings.TrimSpace(req.BookID) != "" {
		meta, mErr := loadNovelBookMeta(req.BookID)
		if mErr != nil {
			return nil, mErr
		}
		content, cErr := loadNovelBookContent(req.BookID)
		if cErr != nil {
			return nil, cErr
		}
		if req.Title == "" {
			req.Title = meta.Title
		}
		sliced := sliceNovelByRuneWindow(meta, content, req.StartRune, req.WindowRunes)
		rawText = strings.TrimSpace(asString(sliced["text"]))
	}
	runeLen := len([]rune(rawText))
	if runeLen < 20 {
		return nil, bad("请先粘贴至少 20 字的小说原文或导入 .txt / .md 文件")
	}
	splitMode := strings.ToLower(strings.TrimSpace(req.SplitMode))
	if splitMode != "episodes" {
		splitMode = "single"
	}

	epAuto := splitMode == "episodes" && (req.EpisodeCountAuto || req.EpisodeCount <= 0)
	imgAuto := req.ImageCountAuto || req.DefaultImageCount <= 0

	epCount := req.EpisodeCount
	guidance := analyzeNovelEpisodeStructure(rawText, runeLen)
	minRecEp, maxRecEp := guidance.MinEpisodes, guidance.MaxEpisodes
	if splitMode == "single" {
		epCount = 1
	} else if epAuto {
		epCount = guidance.PreferredHint
	} else {
		if epCount < 2 {
			epCount = 2
		}
		if epCount > 15 {
			epCount = 15
		}
	}
	defImages := clampNovelImageCount(req.DefaultImageCount, 8)
	pov := NormalizeNovelPOV(req.NarrativePOV)
	adaptStyle := NormalizeNovelAdaptStyle(req.AdaptStyle)
	sampled := sampleNovelTextForAnalysis(rawText, splitMode, epCount)

	povBibleRef := req.ExistingBible
	if proj != nil && len(proj.Vault.Characters) > 0 {
		povBibleRef = &proj.Vault
	}
	povRule := novelPOVLabel(pov)
	povGuide := novelPOVPromptGuide(pov, povBibleRef, "analyze")
	adaptLabel := novelAdaptStyleLabel(adaptStyle)
	adaptGuide := novelAdaptStyleGuide(adaptStyle)

	epTaskDesc := fmt.Sprintf("严格拆解 %d 集高吸引力漫画推文大纲（episodes）", epCount)
	epModeHint := fmt.Sprintf("固定 %d 集", epCount)
	if splitMode == "single" {
		epTaskDesc = "浓缩为 1 篇高能爆款漫画推文大纲（episodes，严格 1 集）"
		epModeHint = "单篇 1 集"
	} else if epAuto {
		epTaskDesc = fmt.Sprintf("由你根据原文完整章节结构、事件弧光与自然转场，AI 自主推荐并拆解最连贯的集数（参考范围 %d~%d 集，优先倾向 %d 集；%s），并在 pacingReason 中用一句话说明分集与张数安排理由", minRecEp, maxRecEp, guidance.PreferredHint, guidance.SplitAdvice)
		epModeHint = fmt.Sprintf("AI 智能推荐集数（参考范围 %d~%d 集，倾向 %d 集）", minRecEp, maxRecEp, guidance.PreferredHint)
	}

	imgRuleDesc := fmt.Sprintf("建议配图张数（严格围绕 %d 张设定）", defImages)
	imgModeHint := fmt.Sprintf("每集约 %d 张图", defImages)
	if imgAuto {
		imgRuleDesc = "由你按本集戏份与「前 3 页 ≤3秒快切留人 + 中后段每页 4~5 秒稳步推进」的短视频完播节奏自主推荐配图张数（7~13 张之间弹性分配：单一完整章节合并为 1 集或动作/对手戏密集集给 9~13 张，短篇悬念铺垫集给 7~9 张，确保单页不塞过多台词导致卡画面）"
		imgModeHint = "AI 按快切留存节奏智能推荐张数（7~13 张）"
	}

	sysPrompt := fmt.Sprintf(`你是顶级小说漫画推文总编剧、分镜总导演与世界观美术设定师，精通把长短篇小说改编成**有信息差、有因果咬合、有具象画面动作、先兑现再留钩**的高完读率漫画推文。
请从用户提供的小说文本中按顺序完成三项核心任务：

【任务一：先定「故事核与信息差（storyCore）」】
动笔拆集前，先用一句话写透本段原文最有吸引力的戏剧内核：`+"`谁为了什么具体目标，在什么现实阻碍/信息差下被迫做出什么抉择，为什么读者会在意`"+`（45~90字，拒绝空泛大词）。

【任务二：提取「一致性设定圣经（bible）」——只列本章实际登场资产】
1. **只提取本段原文实际登场且有戏份的人物/道具/场景（防跨章膨胀与防背景路人铁律）**：
   - 提取本章在已拆解分集（`+"`episodes`"+`）中真正有台词、有动作交互或直接推动情节冲突的核心人物（characters，2~6人）、本章推动剧情的关键道具（props，0~4件）、本章实际发生戏份的场景（scenes，1~4处）。
   - **严禁把未参与对话/动作冲突的纯背景提及人物塞进 characters**：例如仅在开头一笔带过、全程熟睡打呼噜的亲属（如旁床熟睡的兄弟）、未开口的路人村民或回忆里闪过的名字，绝对不要列入 `+"`bible.characters`"+`！
   - 若下方提供了「全书资产总库名录」，当老角色/老道具/常驻主场景在本章再次出场（包括以小名、绰号、称谓出场）时，**必须直接复用总库中的标准 id 与 name**，并把小名/绰号填入 `+"`aliases`"+` 数组；**全书总库中本章完全没出场的旧场景（如前章村口/旧屋）或一次性路人，绝对不要塞进本章 bible**！
2. **具象年代基准 + 资产常驻级别（scope） + 多时期角色造型（looks）**：
   - `+"`eraSpec`"+`：写出具体的历史/架空朝代参照与器物服制建筑材质基准（25~50字，如「架空五代北宋乡野与江湖门派：粗麻交领短褐、夯土茅草农舍、青砖飞檐酒楼」，**严禁只写“古装/古代/现代/架空”空泛词**；若总库已有 eraSpec 则直接沿用）。
   - 为每个人物、道具、场景标注 `+"`scope`"+`：`+"`\"core\"`"+`（贯穿全书的核心主角/本命关键物/常驻主据点）、`+"`\"arc\"`"+`（跨数章阶段性重要配角/阶段场景）、`+"`\"ephemeral\"`"+`（仅单章/单幕过场人物或一次性过渡场景，后续章节自动归档）。
   - 人物拆分为「跨时期恒定骨相 `+"`baseFeatures`"+`（脸型眉眼、肤色、标志性特征与神韵，18~38字）」+「本章当前时期外貌与常服 `+"`appearance`"+`（当前年龄体态、发型发饰与本章标志性服饰款式配色，30~65字）」+ `+"`looks`"+` 造型列表（`+"`[{\"id\":\"look_1\",\"label\":\"十岁山村粗布装\",\"periodTag\":\"十岁山村期\",\"appearance\":\"...\"}]`"+`）。若总库老角色在本章跨入**新年龄时期、新门派身份、或整章换了全新服饰造型**，请在 `+"`looks`"+` 中给出新造型（写明具象 `+"`label`"+` 与 `+"`periodTag`"+`），**严禁写入单镜头临时动作或受伤流血**！
   - 人物的 roleTag 请准确标注其在故事中的身份与相对主角的关系（例如：男主/女主/主角之父/主角之母/师父/反派/配角），方便下游精准把握视角与称谓。
   - **叙事道具黄金判据**：一件物件该不该进 props，只问两句——① *它是独立展示且反复出现、丢了或坏了剧情会塌的关键物吗？*（会塌才是关键道具：信物/契约/法宝/证物；普通茶碗/桌椅/一次性过场杂物归场景描述管，勿塞进 props）；② *它是不是人物穿戴在身上的服饰或造型配件？*（衣袍/铠甲/发冠/玉簪/腰带/鞋靴/普通随身佩饰属于角色造型一部分，归角色 `+"`appearance`/`looks`"+` 管，**严禁单独拆进 props**）。description 只写材质、颜色、器型、尺寸与纹样（20~50字），**严禁写人物动作**。
   - 场景的 description 只能写时代建筑结构、室内外标志性陈设、主色调与光影天气氛围（25~60字），**严禁写入任何人物**。
3. ID 命名固定规范：新增人物用 char_1, char_2...（召回老人物保留原 ID）；道具用 prop_1, prop_2...；场景用 scene_1, scene_2...。

【任务三：%s】
1. **分集完整度与阅读连贯性铁律（极重要）**：
   - **宁缺毋滥、一集一个完整故事单元**：每一集必须包含完整的「开场钩子 → 因果冲突推进 → 看得见的阶段兑现 → 由结果长出的新悬念」。若原文只是单个完整章节或一段单一连续事件，**宁可保持 1 集并用更多配图张数承载细节，绝不为了凑集数把同一场戏、同一章剧情拦腰硬拆成两段导致阅读割裂**！
   - **只按自然结构边界切分**：多集切分点只能落在完整章节结尾、明显时空转换、或阶段性冲突尘埃落定且新悬念刚起之处，严禁切在对话中途或同一事件半截。
   - **相邻集无缝承接**：若拆为多集，第 2 集起的 sourceExcerpt 开头必须用一句话自然承接上一集结尾状态，确保连读流畅不跳戏。
   - **忽略切片残尾**：若输入文本末尾仅剩下一章开头几百字未展开的残段，勿为其强凑一集，直接留待下一批处理。
2. **%s**
3. **%s**
   （以上视角与称谓铁律严格适用于每集的 topic、openingHook、angle、sourceExcerpt、payoff、cliffhanger 与 suspense！）
4. **编剧级细纲与钩子写作铁律（消灭干瘪摘要与 AI 套话）**：
   - **「所以 / 但是」因果咬合**：sourceExcerpt 必须按「因为 A（起因/信息差）→ 所以出招 B → 但是撞上阻力/反扑 C → 所以付代价/换招式 D」推进，绝不能写成「主角做了A，然后发生了B，然后去了C」的平铺流水账！
   - **写看得见的那一下动作，禁止抽象总结**：不要写「众人从偏帮转为信服」「他展现了惊人实力」「气氛剑拔弩张」，要写具体可拍的动作、实物证物变化、人物表情反差与保留原著锋芒的 1~2 句原味短台词。
   - **先喂肉再留钩**：切走前必须先在 payoff 写清本集砸实的阶段结果（救下谁/赢回哪口气/拿到什么筹码/关系或处境挪了哪一步），再在 cliffhanger 写出从这个结果顺势长出的**具象新险境或致命疑问**（断了谁财路/露了谁马脚/藏着什么反常物证/逼近什么死线）。
   - **反模板黑名单（严禁出现）**：禁止「眼神一冷」「死死攥紧拳头」「嘴角勾起一抹冷笑」「更大的危机才刚开始」「真正的考验才刚刚开始」「命运的齿轮开始转动」「风暴正在酝酿」等万能空话，也禁止靠“故意把半句话吞回去硬切”冒充钩子！
5. 每集字段规范：
   - topic：强点击欲推文主标题（14~28字，具体情境 + 反差/悬念，绝不写成平淡目录名）
   - openingHook：首屏开场钩子（25~55字，具体写清第 1 屏先抛出的反常画面、逼人处境、物证冲突或点睛独白，让读者 3 秒停手）
   - angle：核心信息差与情绪冲突抓手（15~35字，点明谁知情/谁误判/看点在哪）
   - sourceExcerpt：因果咬合、画面感强的连贯情节细纲与 1~2 句原著锋芒短台词（180~340字，写清具体动作、筹码易手与处境变化，供下游分镜导演直接落镜）
   - payoff：本集看得见的阶段兑现（20~45字，交代本集给了观众什么扎实情绪或局势结果）
   - cliffhanger：集尾短钩（20~45字，由本集结果自然长出的具体新疑问、新威胁或反常细节，严禁万能空话，也严禁为了拉悬念而编造与原文已明确交代事实相矛盾的说法）
   - suspense：长线未解伏笔（可选，15~35字，留待后文回收的暗线或隐藏规则）
   - imageCount：%s

严格只输出一个合法 JSON 对象，不要包含 Markdown 代码块或任何解释：
{
  "storyCore": "一句话写透本段故事核与核心信息差（45~90字）",
  "pacingReason": "简述为何拆为该集数及每集张数安排（45字内）",
  "bible": {
    "title": "书名或推文代号",
    "genre": "题材类型（如古风仙侠/现代言情/规则怪谈/悬疑推理）",
    "eraSpec": "具象年代与服制建筑物质基准（如架空北宋乡野与江湖门派：粗麻短褐与夯土青瓦，勿写空泛古装）",
    "worldSummary": "美术基调与整体色彩光影氛围（40字内）",
    "characters": [{"id":"char_1","name":"姓名","aliases":["小名或别称"],"roleTag":"男主/女主/主角之父/主角之母/师父/反派/配角","scope":"core","baseFeatures":"跨时期恒定脸型眉眼与气质特征","appearance":"本章当前年龄体态发型与常服静态锚点","looks":[{"id":"look_1","label":"时期或造型名","periodTag":"阶段标签","appearance":"本章当前年龄体态发型与常服静态锚点"}]}],
    "props": [{"id":"prop_1","name":"关键叙事道具名","scope":"core","description":"材质颜色造型纹样静态视觉锚点"}],
    "scenes": [{"id":"scene_1","name":"场景名","scope":"arc","description":"建筑陈设与光影天气纯环境视觉锚点"}]
  },
  "episodes": [
    {
      "topic": "具体情境+反差悬念的爆款标题",
      "openingHook": "首屏3秒具象开场钩子（反常画面/逼人困境/物证冲突/点睛独白）",
      "angle": "核心信息差与情绪看点",
      "sourceExcerpt": "因果咬合的连贯情节细纲：具体可见动作+筹码变化+1~2句原著锋芒台词（遵循所选视角与称谓规范）",
      "payoff": "本集砸实的具体阶段结果（先喂肉）",
      "cliffhanger": "从结果长出的具体新险境或反常疑问（绝无万能空话）",
      "suspense": "留给后文的长线伏笔（可选）",
      "imageCount": %d
    }
  ]
}`, epTaskDesc, adaptGuide, povGuide, imgRuleDesc, defImages)

	var userMsg strings.Builder
	if strings.TrimSpace(req.Title) != "" {
		userMsg.WriteString("【小说标题】" + strings.TrimSpace(req.Title) + "\n")
	}
	userMsg.WriteString(fmt.Sprintf("【拆解模式】%s（%s，%s，原文约 %d 字，视角：%s，节奏风格：%s）\n", splitMode, epModeHint, imgModeHint, runeLen, povRule, adaptLabel))
	if guidance.ChapterCount > 0 {
		userMsg.WriteString(fmt.Sprintf("【检测到完整章节】共 %d 章：%s\n", guidance.ChapterCount, strings.Join(guidance.ChapterHeadings, " ｜ ")))
	}
	if dir := strings.TrimSpace(req.Direction); dir != "" {
		userMsg.WriteString("【改编重点/偏好提示】" + dir + "\n")
	}
	if prevCtx := strings.TrimSpace(req.PreviousContext); prevCtx != "" {
		userMsg.WriteString("\n【前情承接（上一章/上一集结尾状态与悬念；本段首集开头请自然顺接，勿把前章已登场的角色重新当作陌生人做冗长背景科普）】\n" + firstNRunes(prevCtx, 600) + "\n")
	}
	if proj != nil {
		if roster := formatVaultRosterForAnalyze(&proj.Vault); roster != "" {
			userMsg.WriteString("\n" + roster)
		}
	} else if req.IncrementalBible && req.ExistingBible != nil && (len(req.ExistingBible.Characters) > 0 || len(req.ExistingBible.Props) > 0 || len(req.ExistingBible.Scenes) > 0) {
		userMsg.WriteString("\n【前序分批已锁定的设定资产（如本段再次登场请保持同名一致，并重点补充本段新登场的人物/道具/场景）】\n")
		for _, ch := range req.ExistingBible.Characters {
			userMsg.WriteString(fmt.Sprintf("- 已有角色：%s（%s）\n", ch.Name, ch.Appearance))
		}
		for _, pr := range req.ExistingBible.Props {
			userMsg.WriteString(fmt.Sprintf("- 已有道具：%s（%s）\n", pr.Name, pr.Description))
		}
		for _, sc := range req.ExistingBible.Scenes {
			userMsg.WriteString(fmt.Sprintf("- 已有场景：%s（%s）\n", sc.Name, sc.Description))
		}
	}
	if strings.TrimSpace(req.BookID) != "" {
		if bMeta, bErr := loadNovelBookMeta(req.BookID); bErr == nil {
			probeAfter := 0
			if req.SegmentIndex != nil && *req.SegmentIndex >= 0 {
				probeAfter = *req.SegmentIndex
			}
			if probeCtx := BuildLookaheadProbeContextCached(bMeta, probeAfter, 25); probeCtx != "" {
				userMsg.WriteString("\n" + probeCtx)
			}
		}
	}
	userMsg.WriteString("\n【小说原文内容】\n" + sampled)

	chatRes, err := s.executeHostChatWithJSONFallback(ctx, hostChatRequest{
		ModelRef:   strings.TrimSpace(req.ModelRef),
		Scene:      "canvas",
		Capability: "text",
		System:     sysPrompt,
		Messages:   []providers.ChatMessage{{Role: "user", Content: userMsg.String()}},
		JSONMode:   true,
		MaxTokens:  8192,
	})
	if err != nil {
		return nil, err
	}
	raw := strings.TrimSpace(asString(chatRes["text"]))
	parsed, uErr := parseNovelAnalyzeResponse(raw)
	if uErr != nil && ctx.Err() == nil {
		// Retry once without response_format=json_object (some relays truncate or corrupt JSON
		// when response_format is forced) and with strict concise JSON instructions (#396, #401).
		retryRes, retryErr := s.executeHostChatWithJSONFallback(ctx, hostChatRequest{
			ModelRef:   strings.TrimSpace(req.ModelRef),
			Scene:      "canvas",
			Capability: "text",
			System:     sysPrompt + "\n\n【格式纠偏】上一次输出未能解析为完整合法 JSON（可能被截断或存在引号/格式错误）。请直接输出一个精炼且完整的合法 JSON 对象（必须包含 bible 与 episodes，每项描述言简意赅控制在 40~80 字以内以防超长截断），字符串内对话请用中文「」不要使用未转义双引号，revealedAtSegment 必须填整数或省略，不要输出 Markdown 代码块或任何额外解释！",
			Messages:   []providers.ChatMessage{{Role: "user", Content: userMsg.String()}},
			JSONMode:   false,
			MaxTokens:  8192,
		})
		if retryErr == nil {
			retryRaw := strings.TrimSpace(asString(retryRes["text"]))
			if retryParsed, rParseErr := parseNovelAnalyzeResponse(retryRaw); rParseErr == nil {
				parsed = retryParsed
				uErr = nil
				chatRes = retryRes
			} else {
				raw = retryRaw
				uErr = rParseErr
				chatRes = retryRes
			}
		}
	}
	if uErr != nil {
		return nil, bad("AI 解析小说设定返回格式异常，请重试（" + uErr.Error() + "｜" + formatJSONDiagnosticSnippet(raw, asString(chatRes["finishReason"])) + "）")
	}

	if strings.TrimSpace(parsed.Bible.Title) == "" {
		parsed.Bible.Title = firstStr(strings.TrimSpace(req.Title), "小说推文企划")
	}
	if strings.TrimSpace(parsed.Bible.EraSpec) == "" && strings.TrimSpace(req.EraSpec) != "" {
		parsed.Bible.EraSpec = strings.TrimSpace(req.EraSpec)
	}
	parsed.Bible.NarrativePOV = pov
	normBible := NormalizeNovelBible(&parsed.Bible)

	// Guard against weak models returning episodes without any extracted characters (#650).
	if len(parsed.Episodes) > 0 && (normBible == nil || len(normBible.Characters) == 0) &&
		len([]rune(rawText)) >= 80 && (proj == nil || len(proj.Vault.Characters) == 0) && ctx.Err() == nil {
		charRetrySys := "你是专业漫剧分镜选角师。请仅输出一个合法 JSON 对象，格式为 {\"characters\":[{\"name\":\"角色名\",\"roleTag\":\"主角/女主/男主/配角/反派\",\"scope\":\"core\",\"appearance\":\"30~60字具体外貌、发型与服饰穿搭描述\"}]}。至少提取 1 位核心登场角色，不要输出 Markdown 代码块或任何额外解释。"
		charRetryUser := "请从以下小说原文中提取登场角色（至少 1 位）：\n\n" + firstNRunes(rawText, 3000)
		if cRes, cErr := s.executeHostChatWithJSONFallback(ctx, hostChatRequest{
			ModelRef:   strings.TrimSpace(req.ModelRef),
			Scene:      "canvas",
			Capability: "text",
			System:     charRetrySys,
			Messages:   []providers.ChatMessage{{Role: "user", Content: charRetryUser}},
			JSONMode:   true,
			MaxTokens:  2048,
		}); cErr == nil {
			cRaw := strings.TrimSpace(extractJSON(asString(cRes["text"])))
			if cRaw == "" {
				cRaw = strings.TrimSpace(stripJSONCandidate(asString(cRes["text"])))
			}
			var cParsed struct {
				Characters []NovelCharacter `json:"characters"`
				Bible      *struct {
					Characters []NovelCharacter `json:"characters"`
				} `json:"bible"`
			}
			if cRaw != "" && json.Unmarshal([]byte(cRaw), &cParsed) == nil {
				extracted := cParsed.Characters
				if len(extracted) == 0 && cParsed.Bible != nil {
					extracted = cParsed.Bible.Characters
				}
				if len(extracted) > 0 {
					parsed.Bible.Characters = extracted
					normBible = NormalizeNovelBible(&parsed.Bible)
				}
			}
		}
	}

	var chapterCorpusBuf strings.Builder
	var episodesCorpusBuf strings.Builder
	chapterCorpusBuf.WriteString(rawText)
	for _, ep := range parsed.Episodes {
		chapterCorpusBuf.WriteString("\n")
		chapterCorpusBuf.WriteString(ep.Topic)
		chapterCorpusBuf.WriteString(" ")
		chapterCorpusBuf.WriteString(ep.OpeningHook)
		chapterCorpusBuf.WriteString(" ")
		chapterCorpusBuf.WriteString(ep.Angle)
		chapterCorpusBuf.WriteString(" ")
		chapterCorpusBuf.WriteString(ep.SourceExcerpt)
		chapterCorpusBuf.WriteString(" ")
		chapterCorpusBuf.WriteString(ep.Payoff)
		chapterCorpusBuf.WriteString(" ")
		chapterCorpusBuf.WriteString(ep.Cliffhanger)
		chapterCorpusBuf.WriteString(" ")
		chapterCorpusBuf.WriteString(ep.Suspense)

		episodesCorpusBuf.WriteString("\n")
		episodesCorpusBuf.WriteString(ep.Topic)
		episodesCorpusBuf.WriteString(" ")
		episodesCorpusBuf.WriteString(ep.OpeningHook)
		episodesCorpusBuf.WriteString(" ")
		episodesCorpusBuf.WriteString(ep.Angle)
		episodesCorpusBuf.WriteString(" ")
		episodesCorpusBuf.WriteString(ep.SourceExcerpt)
		episodesCorpusBuf.WriteString(" ")
		episodesCorpusBuf.WriteString(ep.Payoff)
		episodesCorpusBuf.WriteString(" ")
		episodesCorpusBuf.WriteString(ep.Cliffhanger)
		episodesCorpusBuf.WriteString(" ")
		episodesCorpusBuf.WriteString(ep.Suspense)
	}
	chapterCorpus := chapterCorpusBuf.String()
	episodesCorpus := episodesCorpusBuf.String()

	// Drop newly extracted background-only ephemeral characters (e.g. a sleeping sibling mentioned once
	// in narration) who never appear in any generated episode outline (#403).
	var preVaultRef *NovelBible
	if proj != nil {
		preVaultRef = &proj.Vault
	}
	normBible = pruneUnfeaturedEphemeralCharacters(normBible, preVaultRef, episodesCorpus)
	// Respect user-deleted asset tombstones so re-analyzing a chapter never resurrects deleted items (#403).
	if proj != nil {
		normBible = filterBibleExcludingDeleted(proj, normBible)
	}

	var savedProj *NovelProject
	if proj != nil {
		// Merge any local Node 3 existingBible edits (e.g. newly set voices/looks) AND historical canvas/batch voices first (#355)!
		if req.ExistingBible != nil {
			// Respect user's explicitly switched style on Node 3 instead of snapping back to stale proj.Style (#402).
			if userStyle := strings.TrimSpace(req.ExistingBible.Style); userStyle != "" {
				proj.Style = userStyle
				proj.Vault.Style = userStyle
			}
			if preV := mergeBibleIntoNovelVault(&proj.Vault, req.ExistingBible); preV != nil {
				proj.Vault = *preV
			}
		}
		s.backfillHistoricalVoicesIntoBible(firstStr(req.BookID, proj.BookID), firstStr(req.Title, proj.Title), &proj.Vault)
		if strings.TrimSpace(proj.Style) == "" && strings.TrimSpace(proj.Vault.Style) != "" {
			proj.Style = strings.TrimSpace(proj.Vault.Style)
		}
		establishedStyle := firstStr(strings.TrimSpace(proj.Style), strings.TrimSpace(proj.Vault.Style))
		preVaultSnapshot := proj.Vault

		normBible.ProjectID = proj.ID
		if normBible.Style == "" && establishedStyle != "" {
			normBible.Style = establishedStyle
		}
		mergedVault := mergeBibleIntoNovelVault(&proj.Vault, normBible)
		activeScoped := buildScopedActiveChapterBible(&proj.Vault, normBible)
		activeScoped = filterScopedBibleByChapterCorpus(&preVaultSnapshot, activeScoped, chapterCorpus)
		if mergedVault != nil {
			proj.Vault = *mergedVault
		}
		if proj.Style == "" && establishedStyle != "" {
			proj.Style = establishedStyle
		}
		if proj.Genre == "" && normBible.Genre != "" {
			proj.Genre = normBible.Genre
		}
		if proj.EraSpec == "" && normBible.EraSpec != "" {
			proj.EraSpec = normBible.EraSpec
		}
		if proj.WorldSummary == "" && normBible.WorldSummary != "" {
			proj.WorldSummary = normBible.WorldSummary
		}
		proj.NarrativePOV = pov
		proj.AdaptStyle = adaptStyle
		if sp, sErr := s.saveNovelProjectDoc(proj); sErr == nil {
			savedProj = sp
		} else {
			savedProj = proj
		}
		normBible = activeScoped
		normBible.ProjectID = proj.ID
		if normBible.Style == "" && establishedStyle != "" {
			normBible.Style = establishedStyle
		}
		if req.SegmentIndex != nil && *req.SegmentIndex >= 0 {
			if plannedCh := findProjectChapterBySegment(savedProj, *req.SegmentIndex); plannedCh != nil {
				applyChapterLookScheduleToBible(normBible, plannedCh)
			}
		}
	} else if req.IncrementalBible && req.ExistingBible != nil {
		normBible = mergeIncrementalNovelBible(req.ExistingBible, normBible)
		s.backfillHistoricalVoicesIntoBible(req.BookID, firstStr(req.Title, normBible.Title), normBible)
	} else {
		s.backfillHistoricalVoicesIntoBible(req.BookID, firstStr(req.Title, normBible.Title), normBible)
	}

	var episodes []BatchTopicItem
	imgSum := 0
	for i, ep := range parsed.Episodes {
		tp := firstStr(strings.TrimSpace(ep.Topic), strings.TrimSpace(ep.Title))
		if tp == "" {
			continue
		}
		excerpt := strings.TrimSpace(ep.SourceExcerpt)
		if excerpt == "" && epCount == 1 {
			excerpt = firstNRunes(rawText, 600)
		}
		cnt := clampNovelImageCount(ep.ImageCount, defImages)
		if !imgAuto && ep.ImageCount <= 0 {
			cnt = defImages
		}
		imgSum += cnt
		episodes = append(episodes, BatchTopicItem{
			ID:            "tp_" + newShortID(),
			Index:         len(episodes),
			Topic:         tp,
			Angle:         strings.TrimSpace(ep.Angle),
			OpeningHook:   strings.TrimSpace(ep.OpeningHook),
			SourceExcerpt: excerpt,
			Payoff:        strings.TrimSpace(ep.Payoff),
			Cliffhanger:   strings.TrimSpace(ep.Cliffhanger),
			Suspense:      strings.TrimSpace(ep.Suspense),
			ImageCount:    cnt,
			Enabled:       true,
			Status:        "pending",
		})
		if i >= 14 {
			break
		}
	}
	if len(episodes) == 0 {
		imgSum = defImages
		episodes = append(episodes, BatchTopicItem{
			ID:            "tp_" + newShortID(),
			Index:         0,
			Topic:         normBible.Title + "：开篇高能名场面",
			SourceExcerpt: firstNRunes(rawText, 600),
			ImageCount:    defImages,
			Enabled:       true,
			Status:        "pending",
		})
	}
	avgImgs := clampNovelImageCount((imgSum+len(episodes)/2)/len(episodes), defImages)
	pacingReason := strings.TrimSpace(parsed.PacingReason)
	if pacingReason == "" && (epAuto || imgAuto) {
		pacingReason = fmt.Sprintf("AI 结合原文约 %d 字的剧情节点，推荐拆为 %d 集、平均每集 %d 张图", runeLen, len(episodes), avgImgs)
	}

	// Persist chapter decomposition snapshot to NovelProject.Chapters so subsequent Bible planning,
	// chapter switching, and autopilot can reuse it without re-decomposing (#397).
	if req.SegmentIndex != nil && *req.SegmentIndex >= 0 {
		if savedProj == nil && strings.TrimSpace(req.BookID) != "" {
			if ensured := s.ensureNovelProjectForBook(req.ProjectID, req.BookID, firstStr(req.Title, normBible.Title), pov, adaptStyle); ensured != nil {
				if mv := mergeBibleIntoNovelVault(&ensured.Vault, normBible); mv != nil {
					ensured.Vault = *mv
				}
				if sp, sErr := s.saveNovelProjectDoc(ensured); sErr == nil && sp != nil {
					savedProj = sp
				} else {
					savedProj = ensured
				}
			}
		}
		if savedProj != nil {
			segCopy := *req.SegmentIndex
			chTitle := ""
			if strings.TrimSpace(req.BookID) != "" {
				if bMeta, mErr := loadNovelBookMeta(req.BookID); mErr == nil && segCopy < len(bMeta.Segments) {
					chTitle = strings.TrimSpace(bMeta.Segments[segCopy].Title)
				}
			}
			if chTitle == "" {
				chTitle = fmt.Sprintf("第 %d 章", segCopy+1)
			}
			var castChars, castProps, castScenes []string
			if normBible != nil {
				for _, c := range normBible.Characters {
					if strings.TrimSpace(c.Name) != "" {
						castChars = append(castChars, strings.TrimSpace(c.Name))
					}
				}
				for _, pr := range normBible.Props {
					if strings.TrimSpace(pr.Name) != "" {
						castProps = append(castProps, strings.TrimSpace(pr.Name))
					}
				}
				for _, sc := range normBible.Scenes {
					if strings.TrimSpace(sc.Name) != "" {
						castScenes = append(castScenes, strings.TrimSpace(sc.Name))
					}
				}
			}
			s.upsertProjectChapterSnapshot(savedProj.ID, NovelProjectChapter{
				Seq:                  segCopy + 1,
				SegmentIndex:         &segCopy,
				Title:                chTitle,
				SliceLabel:           chTitle,
				EpisodeCount:         len(episodes),
				Status:               "analyzed",
				HandoffSummary:       buildBatchPreviousContext(episodes),
				StoryCore:            strings.TrimSpace(parsed.StoryCore),
				PacingReason:         pacingReason,
				Episodes:             episodes,
				ChapterBible:         normBible,
				DecomposedAt:         time.Now().UTC().Format(time.RFC3339),
				DecomposedTextSig:    computeChapterDecomposeSig(rawText, pov, adaptStyle),
				DecomposedCharacters: cleanStringList(castChars, 36),
				DecomposedProps:      cleanStringList(castProps, 24),
				DecomposedScenes:     cleanStringList(castScenes, 24),
			})
			if reloaded, rErr := s.loadNovelProject(savedProj.ID); rErr == nil && reloaded != nil {
				savedProj = reloaded
			}
		}
	}

	recs := s.recommendArticleStyles(
		ctx,
		normBible.Title,
		firstNRunes(rawText, 800),
		normBible.Genre+" "+normBible.WorldSummary,
		nil,
		4,
	)
	recommendedStyle := ""
	if savedProj != nil && strings.TrimSpace(savedProj.Style) != "" {
		recommendedStyle = strings.TrimSpace(savedProj.Style)
	} else if normBible != nil && strings.TrimSpace(normBible.Style) != "" {
		recommendedStyle = strings.TrimSpace(normBible.Style)
	} else if len(recs) > 0 {
		recommendedStyle = recs[0].ID
	}

	resPayload := map[string]any{
		"bible":                   normBible,
		"episodes":                episodes,
		"storyCore":               strings.TrimSpace(parsed.StoryCore),
		"adaptStyle":              adaptStyle,
		"recommendedEpisodeCount": len(episodes),
		"recommendedImageCount":   avgImgs,
		"pacingReason":            pacingReason,
		"recommendedStyle":        recommendedStyle,
		"recommendedStyles":       recs,
		"model":                   chatRes["model"],
	}
	if savedProj != nil {
		resPayload["project"] = savedProj
		resPayload["vault"] = savedProj.Vault
	}
	if normBible == nil || len(normBible.Characters) == 0 {
		resPayload["warnings"] = []string{"未能从原文识别出登场角色，请检查原文后重试拆解或手动添加角色"}
	}
	return resPayload, nil
}

// ---------- Anchor Asset Sheet Generation (Character / Prop / Empty-Stage Scene) ----------

type novelAssetImageReq struct {
	Kind         string `json:"kind"` // character | prop | scene
	ID           string `json:"id"`
	Name         string `json:"name"`
	RoleTag      string `json:"roleTag"`
	BaseFeatures string `json:"baseFeatures"` // invariant facial/identity anchor (#331)
	LookID       string `json:"lookId"`       // character look ID (#331)
	LookLabel    string `json:"lookLabel"`
	PeriodTag    string `json:"periodTag"` // e.g. "十四岁七玄门青衫" (#331)
	Age          string `json:"age"`
	BaseAge      string `json:"baseAge"`
	Identity     string `json:"identity"`    // 该造型对应的身份/职业语境
	OutfitScene  string `json:"outfitScene"` // 该造型的着装场景
	BaseRefPath  string `json:"baseRefPath"` // primary/parent look sheet path for derivation (#331, #681)
	LockBaseRef  bool   `json:"lockBaseRef"`
	IsBaseModel  bool   `json:"isBaseModel"` // 素模锁头基准造型 (#732)
	BaseRole     string `json:"baseRole"`    // "" | "master"（全龄基准正视图）| "age"（单龄素模四视图）(#747, #758)
	DeriveMode   string `json:"deriveMode"`  // lock_face | lock_outfit | age_shift | state_variant | independent (#681)
	EraSpec      string `json:"eraSpec"`     // concrete historical/material era anchor (#330)
	Inscription  string `json:"inscription"` // optional authentic lettering on prop surface (#382)
	Description  string `json:"description"`
	LookContrast string `json:"lookContrast"` // sibling looks to keep current outfit visually distinct
	WorldSummary string `json:"worldSummary"`
	Style        string `json:"style"`
	Layout       string `json:"layout"`
	Ratio        string `json:"ratio"`
	ModelRef     string `json:"modelRef"`
	Resolution   string `json:"resolution"`
	Wait         *bool  `json:"wait"`
	PreviewOnly  bool   `json:"previewOnly"`
}

func (s *Server) canvasNovelAssetImage(w http.ResponseWriter, r *http.Request) (any, error) {
	var req novelAssetImageReq
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	return s.executeNovelAssetImage(r.Context(), req)
}

func (s *Server) executeNovelAssetImage(ctx context.Context, req novelAssetImageReq) (map[string]any, error) {
	kind := strings.ToLower(strings.TrimSpace(req.Kind))
	name := strings.TrimSpace(req.Name)
	desc := strings.TrimSpace(req.Description)
	if name == "" && desc == "" {
		return nil, bad("请先填写资产名称或外观特征描述")
	}

	var (
		theme    string
		layout   string
		ratio    string
		mode     string
		refRole  string
		title    string
		itemRefs []generateItemRef
	)
	worldHint := ""
	var worldParts []string
	if es := strings.TrimSpace(req.EraSpec); es != "" {
		worldParts = append(worldParts, firstNRunes(es, 70))
	}
	if ws := strings.TrimSpace(req.WorldSummary); ws != "" && ws != strings.TrimSpace(req.EraSpec) {
		worldParts = append(worldParts, firstNRunes(ws, 80))
	}
	if len(worldParts) > 0 {
		worldHint = "世界观与年代服制基调：" + strings.Join(worldParts, "；") + "。"
	}

	switch kind {
	case "prop":
		refRole = "服装道具"
		layout = strings.TrimSpace(req.Layout)
		ratio = firstStr(strings.TrimSpace(req.Ratio), "1:1")
		mode = "pure-visual"
		if layout != "" {
			mode = "graphic-text"
		}
		title = "道具定妆 · " + firstStr(name, "关键信物")
		theme = buildPropAssetSheetTheme(name, worldHint, desc, req.Inscription)
	case "scene":
		refRole = "场景氛围"
		layout = strings.TrimSpace(req.Layout)
		ratio = firstStr(strings.TrimSpace(req.Ratio), "3:4")
		mode = "pure-visual"
		if layout != "" {
			mode = "graphic-text"
		}
		title = "场景空镜 · " + firstStr(name, "核心场景")
		theme = fmt.Sprintf("小说核心场景无人空镜环境设定图：「%s」。%s空间结构、陈设与光影色调：%s。硬性约束：纯环境空镜基准图，画面中严禁出现任何人物、角色背影剪影或动物，仅完整呈现空间建筑、陈设道具与光影氛围。",
			firstStr(name, "核心场景"), worldHint, desc)
	default:
		kind = "character"
		refRole = "角色长相"
		layout = firstStr(strings.TrimSpace(req.Layout), "IP-002")
		if p, pErr := s.packWithOnlineOfficial(ctx, false); pErr == nil && p != nil && len(p.Layouts) > 0 {
			foundLay := false
			for _, ly := range p.Layouts {
				if strings.EqualFold(strings.TrimSpace(ly.ID), layout) {
					foundLay = true
					break
				}
			}
			if !foundLay {
				layout = ""
			}
		}
		ratio = firstStr(strings.TrimSpace(req.Ratio), "4:3")
		mode = "graphic-text"
		if layout == "" {
			mode = "pure-visual"
			ratio = firstStr(strings.TrimSpace(req.Ratio), "3:4")
		}
		roleNote := ""
		if strings.TrimSpace(req.RoleTag) != "" {
			roleNote = "（" + strings.TrimSpace(req.RoleTag) + "）"
		}
		lookLbl := strings.TrimSpace(req.LookLabel)
		periodTag := strings.TrimSpace(req.PeriodTag)
		lookSuffix := ""
		if lookLbl != "" && lookLbl != "默认常态" {
			lookSuffix = " · " + lookLbl
		}
		occasionNote := ""
		if periodTag != "" {
			occasionNote += "原文时期标签：" + firstNRunes(periodTag, 80) + "。"
		}
		if identity := strings.TrimSpace(req.Identity); identity != "" {
			occasionNote += "角色身份：" + firstNRunes(identity, 80) + "。"
		}
		if scene := strings.TrimSpace(req.OutfitScene); scene != "" {
			occasionNote += "着装场景：" + firstNRunes(scene, 100) + "。"
		}
		baseFeatNote := ""
		if bf := strings.TrimSpace(req.BaseFeatures); bf != "" && bf != desc {
			baseFeatNote = "跨时期恒定面部骨相与神韵：" + firstNRunes(bf, 60) + "。"
		}
		effDeriveMode := normalizeLookDeriveMode(req.DeriveMode, req.LockBaseRef)
		isBaseModelLook := req.IsBaseModel || isBaseModelLabel(req.LookLabel)
		baseRole := strings.ToLower(strings.TrimSpace(req.BaseRole))
		if isBaseModelLook && baseRole != "master" && baseRole != "age" {
			lbl := strings.TrimSpace(req.LookLabel)
			if lbl == "基准素模" || lbl == "素模基准" || strings.Contains(req.Age, "、") || strings.Contains(req.BaseAge, "、") {
				baseRole = "master"
			} else {
				baseRole = "age"
			}
		}
		if isBaseModelLook {
			// Keep preview and generation consistent even for older clients sending a blank layout.
			if baseRole == "age" {
				layout = "IP-002"
				mode = "graphic-text"
			} else {
				layout = ""
				mode = "pure-visual"
			}
			ratio = firstStr(strings.TrimSpace(req.Ratio), "16:9")
			if baseRole == "master" || strings.TrimSpace(req.BaseRefPath) == "" {
				effDeriveMode = "independent"
			} else {
				effDeriveMode = "age_shift"
			}
		}
		lockFaceNote := ""
		if isBaseModelLook && baseRole == "age" && strings.TrimSpace(req.BaseRefPath) != "" {
			// Age base model pulls reference directly from the FULL multi-age master front-view sheet.
			// NEVER pass master through sheetHeadReference (which would crop only the leftmost age!).
			refPath := strings.TrimSpace(req.BaseRefPath)
			targetAge := firstStr(strings.TrimSpace(req.Age), strings.TrimSpace(req.BaseAge), "目标年龄")
			itemRefs = []generateItemRef{{
				Path:  refPath,
				Role:  "角色长相",
				Label: firstStr(name, "主角") + "（全龄基准素模正视图）",
				Note:  fmt.Sprintf("参考图中从左到右横向排列了同一角色各年龄段的正视图；请仅锁定【%s】对应的同一人物身份辨识特征（瞳色、发色、眉眼走势、痣/疤痕等印记），并严格按【%s】年龄段还原漫画比例：头身比与头肩比、眼睛相对大小与三庭位置、下颌锐度及该年龄段的发型成熟度。单独绘制该年龄段的全身四视图（正面、左侧、背面、右侧），严禁画出其他年龄段", targetAge, targetAge),
			}}
			lockFaceNote = fmt.Sprintf("严格参考全龄基准素模正视图中「%s」对应的同一人物面貌与年龄阶段特征，准确还原该年龄段的头身比、头肩比、眼占比、三庭比例与发型轮廓，单独生成该年龄段的全身四视图（正面、左侧、背面、右侧）。", targetAge)
		} else if !isBaseModelLook && effDeriveMode != "independent" && strings.TrimSpace(req.BaseRefPath) != "" {
			refPath := strings.TrimSpace(req.BaseRefPath)
			switch effDeriveMode {
			case "lock_outfit":
				itemRefs = []generateItemRef{{
					Path:  refPath,
					Role:  "服装道具",
					Label: firstStr(name, "主角") + "（服饰母版）",
					Note:  "严格保持参考图中同一角色的体型比例与全身服饰版型、面料、配色一致，仅按本次造型描述更换或遮盖头部/面具/蒙面/头饰细节",
				}}
				lockFaceNote = "必须与参考母版保持相同的体型与全身服饰细节，仅按当前造型描述变更面具、蒙面或头饰部分。"
			case "age_shift":
				if !req.PreviewOnly {
					refPath = s.sheetHeadReference(refPath)
				}
				itemRefs = []generateItemRef{{
					Path:  refPath,
					Role:  "角色长相",
					Label: firstStr(name, "主角") + "（跨龄骨相母版）",
					Note:  "同一角色跨年龄段演变：仅保留参考图中的核心身份辨识特征（瞳色、发色、眉眼基本走势、痣/疤痕/胎记等印记），必须按漫画跨龄设计自然调整头肩比/头身比、眼睛相对大小与眼位、中下庭长度、下颌线锐度、肤质与符合新年龄阶段的发型，服饰完全以当前造型描述为准",
				}}
				lockFaceNote = "作为同一角色在不同年龄段的演变造型，保留核心骨相与辨识印记，同时自然呈现目标年龄段的容貌、体态与新服饰变化。"
			case "state_variant":
				itemRefs = []generateItemRef{{
					Path:  refPath,
					Role:  "角色长相",
					Label: firstStr(name, "主角") + "（原状态母版）",
					Note:  "严格保持参考图中同一角色的面部五官与同一套服饰版型一致，仅在此基础上叠加本次描述的战损破损、血污尘土、淋雨湿发或灵气光效等局部状态变化",
				}}
				lockFaceNote = "严格沿用参考母版的同一张脸与同一套服饰基础，仅叠加本次描述的局部状态变化（如战损、污渍、湿发或灵气光效）。"
			default: // lock_face
				if !req.PreviewOnly {
					refPath = s.sheetHeadReference(refPath)
				}
				itemRefs = []generateItemRef{{
					Path:  refPath,
					Role:  "角色长相",
					Label: firstStr(name, "主角") + "（锁头基准）",
					Note:  "只锁定参考图中的同一角色身份、面部骨相、五官比例与年龄感，服饰不作为本次造型依据。发型、头饰与服装必须以当前造型描述为准。当前描述若明确写出服装、颜色、材质或配饰，必须按当前描述绘制，不得把参考母版的衣服复制到本造型，也不得用相近颜色替代",
				}}
				lockFaceNote = "参考锁头基准图保持同一张脸与身份，参考图只用于锁定面部，不能继承参考图服装。当前造型描述中明确写出的服装、颜色、材质、发型、头饰和配饰必须画出并贯穿各视角。原著没有实质差异时不强制换装，可以沿用同衣同色，有明确差异时严禁复制服装。"
			}
		}
		title = "角色定妆 · " + firstStr(name, "主角") + lookSuffix
		views := "三视图（正面、侧面、背面）"
		fourView := strings.Contains(desc, "四视图")
		if isBaseModelLook {
			fourView = baseRole == "age"
		}
		if fourView {
			if name == "" || name == "未命名角色" {
				return nil, bad("请先填写角色名称，四视图会在底部标注姓名")
			}
			views = "四视图（正面、左侧、背面、右侧）"
		}
		if isBaseModelLook {
			const comicAgingRule = "漫画跨年龄段造型硬性要求（严禁同一张脸等比缩放或复制同一发型）：1）头身比与头肩比：幼童/童年约4–5.5头身（头偏大、肩宽约等于或略窄于头宽、颈短、四肢未抽条）；少年/少女约6–6.5头身（肩宽初展约为1.3–1.6倍头宽、颈线初现、身形修长单薄）；青年/壮年约7–7.5头身（头相对小巧、肩宽明显大于头宽、颈肩与骨骼线条清晰成型）；中老年骨相更沉稳立体（颧骨/眉弓/下颌折角更明显，视体质略显厚重或微驼）。2）眼睛大小与三庭比例：年龄越小眼裂越圆越大、虹膜占比大、眼位偏中线以下、脸颊圆润、鼻到下巴（下庭）偏短；年龄越大眼裂相对收敛变窄、眼占比变小、眼位相对上移、中下庭逐步拉长、鼻梁更挺直、下颌线更清晰利落。3）发型与发际线必须随年龄演进：保持发色、发质与核心辨识特征一致，但各年龄段的发型轮廓、刘海/碎发松紧、发际线利落度与束发方式必须明显区分（如幼年蓬松童发/短刘海 → 少年少女清爽半束或过渡碎发 → 青年壮年利落规整的成熟造型 → 中老年简洁稳重或鬓角微霜）。"
			if baseRole == "master" {
				agesText := firstStr(strings.TrimSpace(req.Age), strings.TrimSpace(req.BaseAge), "各年龄段")
				theme = fmt.Sprintf("角色全龄基准素模正视图合排卡：「%s」%s。%s%s必须涵盖的全部年龄段（从左到右按年龄从小到大等距横向排列）：%s。人物核心身份特征与辨识印记：%s。硬性版式要求：整幅 16:9 横图仅画**各年龄段的单人正面站立视图**，**严禁三视图、严禁侧面、严禁背面、严禁转身**；所有人必须是同一角色在不同年龄段的连续成长。%s跨龄一致性边界：必须保持一脉相承的瞳色、发色、眉眼基本走势与痣/疤痕/胎记等辨识印记；但头肩比、眼睛大小、脸部三庭比例、下颌线与发型必须清晰渐进区分，绝不能画成同一身高、同一头肩比、同一双大眼或同一发型复制粘贴。服装硬性要求：全员统一穿着最少量的纯白色素面圆领短袖T恤与浅灰色素面平角短裤，端庄遮盖、赤脚不穿鞋袜，严禁妆容、眼影、口红、珠宝、花纹、文字、刺绣、外袍、披风、盔甲、武器、血迹、伤口、污渍或战损。%s",
					firstStr(name, "主角"), roleNote, worldHint, baseFeatNote, agesText, desc, comicAgingRule, "背景纯白，无分割线，无多余人物。")
			} else {
				targetAge := firstStr(req.Age, req.BaseAge, "未指定")
				theme = fmt.Sprintf("角色年龄素模锁头"+views+"基准卡：「%s」%s。%s%s目标年龄：%s。人物面部、发型与体型特征：%s。%s硬性版式要求：整幅 16:9 横图仅画同一角色在该年龄段的**全身等高水平排列四视图（最左侧为正面、其次左侧面、背面、右侧面）**，面部五官、头身比、发型前后轮廓与体型比例在四个视角间高度一致，不表现其他年龄，不表现动作，不出现第二人物。年龄比例硬性要求：请严格按【%s】对应的漫画年龄段呈现头身比与头肩比（幼小头大肩窄、少年过渡、成年头小肩宽）、眼睛相对大小与三庭比例（幼小眼大偏圆下庭短、成年眼收敛中下庭长下颌清晰）以及符合该年龄段的发型成熟度与发际线；切勿套用其他年龄段的比例或照搬不符年龄的大眼/童发/成人发型。服装硬性要求：固定穿着最少量的纯白色素面圆领短袖T恤与浅灰色素面平角短裤，端庄遮盖、赤脚不穿鞋袜，严禁妆容、眼影、口红、腮红、珠宝、花纹、文字、刺绣、外袍、披风、盔甲、武器、血迹、伤口、污渍、战损或任何瞬时状态。本卡只锁定该年龄的常态面部、发型、发际线、肤色、头肩与身高体型比例。",
					firstStr(name, "主角"), roleNote, worldHint, baseFeatNote, targetAge, desc, lockFaceNote, targetAge)
			}
		} else {
			theme = fmt.Sprintf("角色形象"+views+"定妆基准卡：「%s」%s%s。%s%s%s当前造型外貌与常服设定：%s。%s造型差异规则：本卡只表现当前造型，当前造型描述优先级高于参考图服装；明确写出的服装差异必须在所有视角保持一致。硬性要求：同一角色全身等高水平排列，正面在最左侧，面部五官、发型与服饰细节前后高度一致，严禁出现其他无关人物。",
				firstStr(name, "主角"), roleNote, lookSuffix, worldHint, occasionNote, baseFeatNote, desc, lockFaceNote)
		}
		if fourView {
			theme += fmt.Sprintf("\n【四视图署名】请在整张图底部正中用清晰的深色印刷体标注角色名称「%s」。只写一次姓名原文，不加引号、前缀、视角标签或其他文字。底部留足白边，姓名与人物分开，完整展示头顶到脚底。", name)
		}
		theme = whiteSheet(theme)
	}
	if kind != "character" && len(itemRefs) == 0 && req.LockBaseRef && strings.TrimSpace(req.BaseRefPath) != "" {
		itemRefs = []generateItemRef{{
			Path:  strings.TrimSpace(req.BaseRefPath),
			Role:  refRole,
			Label: firstStr(name, "参考图"),
			Note:  "参考该图片的主体造型、材质与视觉特征进行绘制，同时严格遵循本次文字描述",
		}}
	}

	styleCode := strings.TrimSpace(req.Style)
	if req.PreviewOnly {
		return map[string]any{
			"ok":                        true,
			"kind":                      kind,
			"id":                        req.ID,
			"lookId":                    strings.TrimSpace(req.LookID),
			"lookLabel":                 strings.TrimSpace(req.LookLabel),
			"deriveMode":                normalizeLookDeriveMode(req.DeriveMode, req.LockBaseRef),
			"lockBaseRef":               len(itemRefs) > 0,
			"baseRefPath":               strings.TrimSpace(req.BaseRefPath),
			"name":                      name,
			"refRole":                   refRole,
			"title":                     title,
			"theme":                     theme,
			"style":                     styleCode,
			"layout":                    layout,
			"ratio":                     ratio,
			"mode":                      mode,
			"suppressGraphicTextSuffix": true,
		}, nil
	}

	genRes, err := s.executeGenerate(ctx, generateRequest{
		Mode:            "canvas",
		Title:           firstNRunes(title, 36),
		OriginalRequest: theme,
		ModelRef:        strings.TrimSpace(req.ModelRef),
		Resolution:      firstStr(strings.TrimSpace(req.Resolution), "1k"),
		Confirmed:       true,
		OutputRelDir:    filepath.ToSlash(filepath.Join("工作流", "小说设定圣经")),
		Items: []generateItem{
			{
				Theme:                     theme,
				Style:                     styleCode,
				Layout:                    layout,
				Ratio:                     ratio,
				Mode:                      mode,
				RefSpecs:                  itemRefs,
				SuppressGraphicTextSuffix: true,
			},
		},
	})
	if err != nil {
		return nil, err
	}
	runObj, _ := genRes["run"].(*store.Run)
	if runObj == nil || runObj.ID == "" {
		return nil, bad("定妆图任务创建失败")
	}

	shouldWait := true
	if req.Wait != nil {
		shouldWait = *req.Wait
	}
	if !shouldWait {
		firstImgID := ""
		firstImgStatus := "queued"
		if len(runObj.Images) > 0 {
			firstImgID = runObj.Images[0].ID
			if runObj.Images[0].Status != "" {
				firstImgStatus = runObj.Images[0].Status
			}
		} else if imgs, _ := s.DB.Images(runObj.ID); len(imgs) > 0 {
			firstImgID = imgs[0].ID
			if imgs[0].Status != "" {
				firstImgStatus = imgs[0].Status
			}
		}
		return map[string]any{
			"ok":          true,
			"runId":       runObj.ID,
			"imageId":     firstImgID,
			"status":      firstImgStatus,
			"kind":        kind,
			"id":          req.ID,
			"lookId":      strings.TrimSpace(req.LookID),
			"lookLabel":   strings.TrimSpace(req.LookLabel),
			"lockBaseRef": len(itemRefs) > 0,
			"name":        name,
			"refRole":     refRole,
			"title":       title,
			"theme":       theme,
			"style":       styleCode,
			"layout":      layout,
			"ratio":       ratio,
			"mode":        mode,
			"modelRef":    runObj.Model,
		}, nil
	}

	waitCtx, cancel := context.WithTimeout(ctx, 240*time.Second)
	defer cancel()
	pollDur := 250 * time.Millisecond
	if s.XHSBatch != nil && s.XHSBatch.pollInterval > 0 && s.XHSBatch.pollInterval < pollDur {
		pollDur = s.XHSBatch.pollInterval
	}
	ticker := time.NewTicker(pollDur)
	defer ticker.Stop()

	for {
		imgs, _ := s.DB.Images(runObj.ID)
		if len(imgs) > 0 {
			im := imgs[0]
			if im.Status == "done" && strings.TrimSpace(im.Path) != "" {
				refLabel := name
				if lookLbl := strings.TrimSpace(req.LookLabel); lookLbl != "" && lookLbl != "默认常态" {
					refLabel = name + "（" + lookLbl + "）"
				}
				refSpec := generateItemRef{
					Path:  im.Path,
					Role:  refRole,
					Label: refLabel,
					Note:  desc,
				}
				return map[string]any{
					"ok":        true,
					"kind":      kind,
					"id":        req.ID,
					"lookId":    strings.TrimSpace(req.LookID),
					"lookLabel": strings.TrimSpace(req.LookLabel),
					"runId":     runObj.ID,
					"imageId":   im.ID,
					"path":      im.Path,
					"refSpec":   refSpec,
				}, nil
			}
			if im.Status == "failed" || im.Status == "canceled" {
				return nil, bad(firstStr(strings.TrimSpace(im.Error), "定妆图生成失败"))
			}
		}
		select {
		case <-waitCtx.Done():
			return nil, errors.New("等待定妆图生成超时，可在历史记录中查看进度")
		case <-ticker.C:
		}
	}
}

// canvasNovelAssetStatus performs a lightweight local SQLite lookup of in-flight
// or completed Novel Bible asset runs (#314) without triggering 200-run scans or
// remote publish reconciliation.
func (s *Server) canvasNovelAssetStatus(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		RunIDs []string `json:"runIds"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	runs := map[string]store.Run{}
	if s.DB == nil {
		return map[string]any{"runs": runs}, nil
	}
	seen := map[string]bool{}
	for _, rawID := range req.RunIDs {
		rid := strings.TrimSpace(rawID)
		if rid == "" || seen[rid] {
			continue
		}
		seen[rid] = true
		if len(seen) > 64 {
			break
		}
		if run, err := s.DB.GetRun(rid); err == nil && run.ID != "" {
			runs[rid] = run
		}
	}
	return map[string]any{"runs": runs}, nil
}

// ---------- Hybrid-Format Novel Promo Storyboard Slide Planner ----------

func (r *XHSBatchRunner) validLayoutMap(ctx context.Context) map[string]bool {
	valid := map[string]bool{}
	if r.s == nil {
		return valid
	}
	if p, err := r.s.packWithOnlineOfficial(ctx, false); err == nil && p != nil {
		for _, ly := range p.Layouts {
			code := strings.ToUpper(strings.TrimSpace(ly.ID))
			if code != "" {
				valid[code] = true
			}
		}
	}
	return valid
}

var (
	reNovelSlideMetaPrefix = regexp.MustCompile(`^(?:IP人物关系卡|人物关系卡|线索对比信息图|设定解密信息图|信息对比卡|四格起承转合|中央大格爆发|大格\+小格|对角切割|Z字阅读四格|Z字阅读|情绪暴击卡|名台词文字卡|留白收尾卡|小说推文悬念封面|顶部大格开场|底部大格收尾)[：:]\s*`)
	reNovelPanelNumMarker  = regexp.MustCompile(`(^|[；;\n])\s*[一二三四五六][、.．]\s*`)
)

func isExplainerNovelLayout(code string) bool {
	u := strings.ToUpper(strings.TrimSpace(code))
	return strings.HasPrefix(u, "IG-") || u == "IP-008"
}

// sanitizeNovelSlideTheme strips layout-type meta prefixes (e.g. "线索对比信息图：", "四格起承转合：")
// and bare panel list numbers ("一、", "二、", "四、") so image models never stamp script metadata
// onto rendered comic narration boxes or headings (#327).
func sanitizeNovelSlideTheme(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	s = reNovelSlideMetaPrefix.ReplaceAllString(s, "")
	s = reNovelPanelNumMarker.ReplaceAllString(s, "$1")
	return strings.TrimSpace(s)
}

func resolveSafeNovelLayout(rawLayout, visualKind, formatStrategy, configuredLayout string, idx, total int, validLayouts map[string]bool) string {
	isValid := func(c string) bool {
		u := strings.ToUpper(strings.TrimSpace(c))
		if u == "" {
			return false
		}
		if len(validLayouts) == 0 {
			return true
		}
		return validLayouts[u]
	}

	normStrategy := NormalizeFormatStrategy(formatStrategy)
	if normStrategy == FormatStrategySingleLayout && isValid(configuredLayout) {
		return strings.ToUpper(strings.TrimSpace(configuredLayout))
	}
	// In default immersive hybrid_promo, reject knowledge-explainer layouts (IP-008 / IG-*)
	// even if an LLM accidentally emits them, keeping 100% story immersion (#327).
	if isValid(rawLayout) && !(normStrategy == FormatStrategyHybridPromo && isExplainerNovelLayout(rawLayout)) {
		return strings.ToUpper(strings.TrimSpace(rawLayout))
	}
	cand := defaultLayoutForNovelVisualKind(visualKind, formatStrategy, configuredLayout, idx, total)
	if isValid(cand) {
		return cand
	}
	if isValid(configuredLayout) && !(normStrategy == FormatStrategyHybridPromo && isExplainerNovelLayout(configuredLayout)) {
		return strings.ToUpper(strings.TrimSpace(configuredLayout))
	}
	fallbacks := []string{"SB-002", "SC-005", "SC-008", "SC-001"}
	if idx == 0 || strings.EqualFold(strings.TrimSpace(visualKind), "cover") {
		fallbacks = []string{"SC-001", "SC-008", "SB-002"}
	} else if total >= 3 && idx == total-1 {
		fallbacks = []string{"SC-014", "SB-005", "SB-002", "SC-001"}
	}
	if normStrategy == FormatStrategyInfographicDecode {
		fallbacks = append(fallbacks, "IG-002")
	}
	for _, fallback := range fallbacks {
		if isValid(fallback) {
			return fallback
		}
	}
	return ""
}

func canonicalizeAssetIDs(raw []string, validIDs map[string]string, max int) []string {
	if len(raw) == 0 || len(validIDs) == 0 {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, token := range raw {
		k := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(token, "@")))
		if k == "" {
			continue
		}
		if canon, ok := validIDs[k]; ok && !seen[canon] {
			seen[canon] = true
			out = append(out, canon)
			if max > 0 && len(out) >= max {
				break
			}
		}
	}
	return out
}

const novelScriptVisualStagingPlanNote = "本稿各页以「【画面】...」开头的行是仅供选角（characterIds）、选场景（sceneId）、选道具（propIds）、选造型（characterLooks）与选图型（layout）参考的非印字画面调度提示（不可当作图上配字）；其后的旁白、内心独白、对白、画外音与音效字已由程序按原文逐字保留，严禁增删、改写或另编配字。"

func (r *XHSBatchRunner) planNovelPromoSlides(ctx context.Context, b *XHSBatchDoc, idx int) ([]BatchSlidePlan, string, string, error) {
	return r.planNovelPromoSlidesWithDirection(ctx, b, idx, "")
}

func (r *XHSBatchRunner) planNovelPromoSlidesWithDirection(ctx context.Context, b *XHSBatchDoc, idx int, direction string) ([]BatchSlidePlan, string, string, error) {
	it := b.Items[idx]
	explicitStrategyCount := 0
	if b.StoryboardStrategy != nil && b.StoryboardStrategy.TargetImageCount > 0 {
		explicitStrategyCount = b.StoryboardStrategy.TargetImageCount
	}
	isAutoCount := explicitStrategyCount == 0 && (it.ImageCountAuto || it.ImageCount <= 0)
	defCount := clampNovelImageCount(b.Persona.DefaultImageCount, 8)
	sc := scanNovelScript(it.SourceExcerpt)
	var count int
	if explicitStrategyCount > 0 {
		count = clampNovelImageCount(explicitStrategyCount, defCount)
	} else if sc.comicPages() > 0 && sc.Format() != ScriptFormatProse {
		if isAutoCount {
			count = clampNovelImageCount(sc.comicPages(), 8)
		} else {
			count = clampNovelImageCount(it.ImageCount, 8)
		}
	} else {
		count = clampNovelImageCount(it.ImageCount, defCount)
	}
	script := parseNovelScript(it.SourceExcerpt, count)
	autoProse := isAutoCount && len(script.pages) == 0
	var minAuto, maxAuto int
	if autoProse {
		excerptRunes := utf8.RuneCountInString(strings.TrimSpace(it.SourceExcerpt))
		est := clampNovelImageCount(excerptRunes/240, 6)
		if excerptRunes < 200 {
			minAuto = 1
		} else {
			minAuto = maxInt(3, est-2)
		}
		maxAuto = minInt(20, maxInt(est+4, 12))
		if minAuto > maxAuto {
			minAuto = maxAuto
		}
	}
	strategy := NormalizeFormatStrategy(b.FormatStrategy)
	fixedStyle, styleReason, aiCands := r.resolveDeterministicStyle(ctx, b, idx)
	validLayouts := r.validLayoutMap(ctx)
	bible := NormalizeNovelBible(b.NovelBible)

	charLookup := map[string]string{}
	propLookup := map[string]string{}
	sceneLookup := map[string]string{}
	if bible != nil {
		for _, ch := range bible.Characters {
			charLookup[strings.ToLower(ch.ID)] = ch.ID
			if ch.Name != "" {
				charLookup[strings.ToLower(ch.Name)] = ch.ID
			}
			for _, al := range ch.Aliases {
				if strings.TrimSpace(al) != "" {
					charLookup[strings.ToLower(strings.TrimSpace(al))] = ch.ID
				}
			}
		}
		for _, pr := range bible.Props {
			propLookup[strings.ToLower(pr.ID)] = pr.ID
			if pr.Name != "" {
				propLookup[strings.ToLower(pr.Name)] = pr.ID
			}
		}
		for _, sc := range bible.Scenes {
			sceneLookup[strings.ToLower(sc.ID)] = sc.ID
			if sc.Name != "" {
				sceneLookup[strings.ToLower(sc.Name)] = sc.ID
			}
		}
	}

	var strategyGuide string
	switch strategy {
	case FormatStrategyComicStoryboard:
		strategyGuide = `图型编排策略为「纯漫剧分镜流」：
- 第 1 页（visualKind=comic_panel）：**严禁出封面主题图或大标题海报页！**直接进入故事第 1 幕真实剧情画面与动作，选用 SB-006 / SB-003 / SC-025 / SB-007 开篇；
- 中间页（visualKind=comic_panel）从 SB-002（四格起承转合）、SB-003（大格+小格）、SB-006（中央大格爆发）、SB-007（对角切割）、SB-008（Z字阅读）、SC-025（漫画型社媒卡）中按戏剧张力轮换，theme 中写清每格的动作推进与简短人物台词/旁白；
- 最后一页（visualKind=cliffhanger）选用 SB-005（底部大格收尾），停在反转悬念最高潮处。`
	case FormatStrategySocialStoryCards:
		strategyGuide = `图型编排策略为「金句社媒故事卡流」：
- 第 1 页（visualKind=cover）选用 SC-001 或 SC-008，突出强悬念钩子大标题；
- 中间页以 visualKind=quote_card 为主（选用 SC-003 上下双格图文卡、SC-005 气泡文字思考IP卡、SC-007 引号关键词文字卡、SC-008 图上文下留白卡、SC-024 图下文上留白卡，关键冲突页可穿插 1 页 SC-025 漫画社媒卡），突出高共鸣原文摘录/内心独白与人物情境；
- 最后一页（visualKind=cliffhanger）选用 SC-014（留白驱动主视觉信息卡），留白断章引发追更。`
	case FormatStrategyInfographicDecode:
		strategyGuide = `图型编排策略为「设定解密信息图混排流」（适合悬疑推理/无限流/世界观拆解）：
- 第 1 页（visualKind=cover）选用 SC-001 或 IG-005，抛出核心谜面/规则钩子；
- 中间页交替使用 visualKind=clue_infographic（IG-002 中心主图标注、IG-004 双列证词/势力对比、IG-008 多路径推理步骤、IG-009 时间轴节点复盘、IP-008 角色关系卡）与 visualKind=comic_panel（SB-002 / SB-006 关键案发/冲突现场分镜）；注意：信息图大标题必须写**具体剧情化标题**（如「一包碎银的背面」），严禁把「线索对比」「人物关系卡」这类版式术语印作大标题！
- 最后一页（visualKind=cliffhanger）选用 SC-014 或 SB-005 抛出细思极恐的未解伏笔。`
	case FormatStrategySingleLayout:
		locked := firstStr(strings.TrimSpace(b.VisualConfig.Layout), "SB-002")
		strategyGuide = fmt.Sprintf(`图型编排策略为「锁定单一图型」：所有页的 layout 统一填 "%s"，严禁在第 1 页做封面海报图，直接从第 1 幕真实剧情开讲 → 冲突递进 → 结尾断章悬念规划每页剧情文案。`, locked)
	case FormatStrategyCustom:
		strategyGuide = customLayoutGuide(b.CustomLayoutStrategy, r.layoutNameMap(), validLayouts)
	default: // hybrid_promo
		strategyGuide = `图型编排策略为「沉浸漫剧混排（漫画分镜 + 情绪故事卡，全程叙事沉浸不跳戏）」：
- 第 1 页（role=cover, visualKind=comic_panel）：**严禁出独立的大标题封面海报图！**第 1 页直接进入故事第 1 幕真实剧情画面，优先选用 SB-006 / SC-025 / SB-003 / SC-005 / SC-008，用第一个具体动作或冲突瞬间直接开讲；
- 中段核心剧情页（约占 60%~70%）：重人物对手戏、动作推进与场景转换用 visualKind=comic_panel（从 SB-002 四格起承转合、SB-003 大格+小格、SB-006 中央大格爆发、SB-007 对角切割、SB-008 Z字阅读、SC-025 漫画型社媒卡中按节奏轮换）；
- 中段情绪喘息/独白页（约占 20%~30%）：重内心独白、情感冲击或名台词留白用 visualKind=quote_card（从 SC-005 气泡文字思考IP卡、SC-007 引号关键词文字卡、SC-003 上下双格图文卡、SC-008/SC-024 留白图文卡中优选）；
- 最后一页（role=summary, visualKind=cliffhanger）：选用 SB-005（底部大格收尾）或 SC-014（留白主视觉悬念卡），顺着剧情高点自然断章留悬念（如「未完待续…」），严禁直接写完大结局！
- **全程沉浸铁律**：本模式**严禁插入 IP-008 人物关系图、IG-* 信息图/线索对比表/知识讲解卡**，禁止出现箭头图解、双栏对照清单或 PPT 讲解口吻，让读者从第 1 页到最后一页完全沉浸在故事画面与情绪流里！`
	}

	pov := "first_person"
	if bible != nil {
		pov = NormalizeNovelPOV(bible.NarrativePOV)
	}
	comicNarrOn, comicBubOn := resolveSlideComicFlags(b, BatchSlidePlan{})
	var comicTextPolicy string
	switch {
	case script.IsStructured():
		comicTextPolicy = novelScriptPlanGuide
		if script.HasVisualStaging() {
			comicTextPolicy += "\n" + novelScriptVisualStagingPlanNote
		}
	case !comicNarrOn && comicBubOn:
		comicTextPolicy = `**图型文字分工与声画同步铁律（极重要，专为有声视频观感设计）**：
   - **社媒卡图型（SC-*：封面/quote_card/cliffhanger）**：正常设计醒目主标题、金句独白或留白短文案，大字呈现效果好；
   - **漫画分镜图型（SB-*：comic_panel）**：**严禁出现讲解类旁白文字框、长段解说陈述或大段心里独白说明**（视频播放时漫画格内小字看不清且与配音冲突，叙事讲解全部交给配音音轨完成）！漫画分镜画面中**仅允许**出现三类高冲击短文字：① 简短角色对白气泡（每句 ≤ 14 字，如「站住！」、「这瓶子不简单……」）；② 漫画音效拟声词（如 轰！、铛！、咔嚓！、咚！、刷！）；③ 1~4 字大号重点冲击词（如 筑基！、暗算！）；
   - **声画强对齐登记（必填）**：凡是某页画面中安排出现的**每一句角色对白**，必须同步列入该页 JSON 的 "onScreenDialogues": [{"characterId":"char_1","characterName":"韩立","line":"对白原文"}]；凡是画面中出现的**每一个音效拟声词**，必须同步列入 "onScreenSfx": ["铛！（铁剑出鞘鸣响）"]；大号重点词列入 "onScreenKeywords": ["暗算！"]。后续视频合成将据此确保画面里出现的每一句对白与每一个音效都有对应配音或真实音效！`
	case !comicNarrOn && !comicBubOn:
		comicTextPolicy = `**图型文字分工铁律**：
   - **社媒卡图型（SC-*：封面/quote_card/cliffhanger）**：正常设计醒目主标题、金句或悬念短文案；
   - **漫画分镜图型（SB-*：comic_panel）**：当前已关闭漫画分镜讲解文字与对白气泡，请只描写纯粹的画面动作、神态与环境冲突，**不要在漫画分镜中安排任何旁白或对白文字**（如画面有关键动作拟音可记录在 "onScreenSfx" 供视频配音效）。`
	default:
		comicTextPolicy = `**漫画图文与声画对齐登记**：每页应结合剧情自然呈现简洁旁白框与 ` + "`1~3`" + ` 句生动凝练的角色对白气泡（避免无字空画或把对白压没）；凡是在画面中安排出现的角色对白气泡，同步填入 "onScreenDialogues": [{"characterId":"char_1","characterName":"韩立","line":"对白原文"}]；凡是画面中出现的音效拟声词（如轰！/铛！/咔嚓！），同步填入 "onScreenSfx": ["铛！（金属碰撞声）"]，确保视频合成时自动配齐对应角色配音与音效。`
	}

	var sys strings.Builder
	sys.WriteString("你是顶级小说漫画推文分镜导演。请结合「设定圣经」与「本集原著情节」，规划一套人物/道具/场景前后严格连贯的高完读率推文分镜。\n")
	if autoProse {
		sys.WriteString(fmt.Sprintf("硬性要求：\n1. 请根据本集剧情节奏、冲突密度与台词量，在 %d~%d 页（最多 20 页）范围内自主决定最合适的分镜页数（不要为了凑页数注水，也不要把太多场戏硬塞进同一页）。\n", minAuto, maxAuto))
	} else {
		sys.WriteString(fmt.Sprintf("硬性要求：\n1. 必须严格规划 %d 页分镜。\n", count))
	}
	if len(script.pages) > 0 {
		if strategy == FormatStrategyCustom && b.CustomLayoutStrategy != nil {
			strategyGuide = customLayoutGuide(b.CustomLayoutStrategy, r.layoutNameMap(), validLayouts)
		} else {
			strategyGuide = scriptLayoutGuide(strategy, b.VisualConfig.Layout)
		}
	}
	sys.WriteString("2. " + strategyGuide + "\n")
	if len(script.pages) > 0 {
		sys.WriteString("3. 第 1 页直接进入第一幕，严禁封面海报。严格遵循标记页码、剧情顺序和全部发言轮次，不按视频秒数裁剪。每个画格按原文长度预留足够空间。\n")
	} else {
		sys.WriteString("3. **流畅叙事节奏与严格顺叙时间线铁律（极其重要，防闪切/防时间线错乱 · 兼顾声画同步 #387 #393）**：\n" +
			"   - **严格顺叙与因果连贯**：**做漫画严禁出封面主题图或大标题总括海报，第 1 页直接进入故事第 1 幕真实剧情画面**（用第一个具体动作或冲突瞬间抛出钩子）；**从第 1 页到最后一页，必须严格按单一顺叙时间线（起因 → 经过 → 发展 → 转折 → 兑现/悬念）逐页推进！**严禁第 2、3 页先演后面的结果，第 4 页又倒叙跳回前面的起因造成前后逻辑错乱；每页画面动作都要自然承接上一页的结果。\n" +
			"   - **前 3 页（第 1~3 页 · 流畅抓人开场区）**：每页聚焦「**一个清晰有信息量的剧情瞬间**」，优先选用清晰故事漫画构图（如 SB-006、SB-007、SB-003、SC-025、SC-005 等，严禁使用 SC-001 封面海报），避免在前 3 页塞入过密的多轮长段独白。前 3 页每页按剧情需要安排 `1~3` 句生动凝练的角色对白气泡（每句尽量 ≤ 18 字）并搭配简明旁白框（按开关），同时保证画面里包含足够看清前因后果的视觉情境，做到图文并茂、一眼入戏。\n" +
			"   - **第 4 页起至尾页（中后段稳步推进区）**：每页承载 `1~2` 个紧凑因果动作，每页按剧情自然安排 `1~3` 句精炼对白气泡（并搭配简明旁白框与关键音效拟声词）；若原著有一段超长多轮对话或连续过招，请**拆到相邻两页顺叙推进**，不要把五六句长台词全堆在同一张图里。同时注意：凡已画进画面的对白气泡，下游必须 100% 完整配音（音画同步最高优先级）。\n")
	}
	sys.WriteString("4. **按镜精准挂载在场资产与专属造型（极其重要，决定跨画面一致性）**：每页必须从下方「设定圣经资产表」中挑选**本页画面实际登场**的 characterIds（数组，**至少1个ID，按本页实际在场人数填写，严禁完全无人空镜**）、propIds（数组，0~2个ID）与 sceneId（字符串，0~1个ID）。本页未出场的无关角色不要滥填，以免串场；但如果原稿本页偏环境描写、氛围过渡或纯旁白，请优先挂载当前视角主角、说话人或紧邻上一页的在场角色，确保每张图至少有 1 位角色在场（远景或背影亦可）。若某登场角色拥有多套可选造型（looks）且本页剧情切换到特定造型（如潜行装/入门青衫/战损态），可额外填写 \"characterLooks\":{\"char_1\":\"look_2\"} 指定本页造型（不填则自动沿用本章默认激活造型）。**同场造型连贯原则**：同一场景（相同 sceneId）内，角色应保持造型连续，仅在剧情明确换装、战损/淋雨等状态变化或用户显式指定时才切换 characterLooks，严禁因零碎台词或回忆提及在同一场内反复来回变装；场景若有状态变体可填 \"sceneVariantId\":\"var_2\"。\n")
	if len(script.pages) > 0 {
		sys.WriteString("5. " + comicTextPolicy + "\n")
	} else {
		sys.WriteString("5. **分镜文案净度与沉浸铁律（极重要）**：\n   - 每页 theme 直接写清画面情境、**看得见的具体动作与物证变化**（不要写摄影机位参数或画风术语，画风由底层统一注入）；\n   - " + comicTextPolicy + "\n   - 第 1 页务必落地「开场钩子」，中段扎实兑现「本集阶段结果」，尾页紧扣「结尾断章钩子」且绝不捏造与原著已明说事实相矛盾的假悬念；\n   - **严禁版式名与序号泄漏**：绝对不要在 theme 开头写「四格起承转合：」「情绪暴击卡：」「线索对比信息图：」「IP人物关系卡：」「留白收尾卡：」等卡片类型名；多格漫画严禁使用「一、」「二、」「三、」「四、」或「1. 2. 3. 4.」编号开头（改用「左上格/右上格/左下格/右下格」或自然剧情衔接），防止编号和版式名被直接印进画面文字框！\n   - **严禁单页台词重复**：同一页内同一句人物台词只写一次，不要在动作描述后又另起一句重复抄写同一句台词，避免画面出现两个一模一样的对话气泡；严禁「眼神一冷/死死攥拳/更大危机才刚开始」等空话套词。\n")
		sys.WriteString("6. " + novelPOVPromptGuide(pov, bible, "storyboard") + "\n")
	}
	if len(aiCands) > 0 {
		sys.WriteString("7. 请从下方「可选画风候选列表」中挑选 1 个最契合本小说世界观的 style 编号（整集所有页共用同一画风），并附 15 字内 styleReason。\n")
	}
	if len(script.pages) > 0 {
		sys.WriteString(`严格只输出 JSON，按原稿页码依次返回分镜，省略所有配字字段。
{"style":"画风编号","styleReason":"选择理由","slides":[{"role":"body","layout":"所选图型编号","title":"幕名","characterIds":["char_1"],"characterLooks":{},"propIds":[],"sceneId":""}]}`)
	} else {
		sys.WriteString(`严格只输出一个 JSON 对象，不要包含 Markdown 代码块或额外说明：
{"style":"画风编号(如有候选)","styleReason":"选择理由","slides":[{"role":"cover","visualKind":"comic_panel","layout":"SB-006","title":"第1幕开场","theme":"清晨薄雾里，韩立背着半人高柴捆走在村口泥路上，突然听到前方灌木丛传来铁剑出鞘的脆响，他猛地停住脚步警觉回头。","characterIds":["char_1"],"propIds":["prop_1"],"sceneId":"scene_1","onScreenDialogues":[{"characterId":"char_1","characterName":"韩立","line":"站住！"}],"onScreenSfx":["铛！（铁剑出鞘清脆鸣响）"],"onScreenKeywords":["暗算！"]}]}`)
	}

	var user strings.Builder
	if bible != nil {
		if bible.Title != "" {
			user.WriteString("【小说标题】《" + bible.Title + "》\n")
		}
		if bible.Genre != "" {
			user.WriteString("【题材类型】" + bible.Genre + "\n")
		}
		if bible.EraSpec != "" {
			user.WriteString("【年代与服制建筑基准】" + bible.EraSpec + "\n")
		}
		if bible.WorldSummary != "" {
			user.WriteString("【世界观基调】" + bible.WorldSummary + "\n")
		}
		user.WriteString(fmt.Sprintf("【叙事视角】%s（%s）\n", novelPOVLabel(pov), pov))
		user.WriteString("\n【设定圣经资产表（characterIds / propIds / sceneId 只能引用以下 ID）】\n")
		for _, ch := range bible.Characters {
			activeLk := resolveCharacterLookForSlide(ch, BatchSlidePlan{}, nil)
			lookHint := ""
			if len(ch.Looks) > 1 {
				var opts []string
				for _, lk := range ch.Looks {
					opts = append(opts, lk.ID+"("+lk.Label+")")
				}
				lookHint = fmt.Sprintf("｜可选造型：%s（本章默认 %s）", strings.Join(opts, ", "), activeLk.ID)
			}
			user.WriteString(fmt.Sprintf("- 人物 %s：%s（%s）｜外貌：%s%s\n", ch.ID, ch.Name, firstStr(ch.RoleTag, "角色"), firstStr(activeLk.Appearance, ch.Appearance), lookHint))
		}
		for _, pr := range bible.Props {
			aliasHint := ""
			if len(pr.Aliases) > 0 {
				aliasHint = "｜前文/别称：" + strings.Join(pr.Aliases, "、")
			}
			spoilerGuard := ""
			if pr.RevealedAtSegment != nil && len(pr.Aliases) > 0 {
				spoilerGuard = fmt.Sprintf("（注意：若本集剧情尚未揭晓真名「%s」，台词与卡片文字请只用别称「%s」，但画面道具锚点依然绑定 %s）", pr.Name, pr.Aliases[0], pr.ID)
			}
			user.WriteString(fmt.Sprintf("- 道具 %s：%s%s｜特征：%s%s\n", pr.ID, pr.Name, aliasHint, pr.Description, spoilerGuard))
		}
		for _, sc := range bible.Scenes {
			varHint := ""
			if len(sc.Variants) > 0 {
				var vOpts []string
				for _, v := range sc.Variants {
					vOpts = append(vOpts, v.ID+"("+v.Label+")")
				}
				varHint = "｜状态变体：" + strings.Join(vOpts, ", ")
			}
			user.WriteString(fmt.Sprintf("- 场景 %s：%s｜环境：%s%s\n", sc.ID, sc.Name, sc.Description, varHint))
		}
		if len(bible.ShotLookNotes) > 0 {
			user.WriteString("\n【改写稿的造型关联】将以下记录按场次和正文对应到分镜，角色出场时在 characterLooks 中填写角色 ID 到造型 ID 的映射。用户指定优先于自动参考，具体位置的指定优先于本场默认；同场没有换装依据时保持造型一致。不要将定位信息作为画面文字。\n")
			for _, note := range bible.ShotLookNotes {
				user.WriteString("- " + note + "\n")
			}
		}
		if len(bible.LookDirectives) > 0 {
			user.WriteString("\n【本章经审核的造型与换装调度指令（必须严格遵照执行，不得无故改穿默认造型）】\n")
			for _, d := range bible.LookDirectives {
				line := fmt.Sprintf("- 角色 %s（%s）：本章起用造型 %s(%s)", firstStr(d.CharacterID, d.CharacterName), d.CharacterName, firstStr(d.LookID, "look_1"), firstStr(d.LookLabel, "指定造型"))
				if d.SwitchToLookID != "" || d.SwitchTrigger != "" {
					line += fmt.Sprintf("；中途换装 → 切换到 %s（触发点：%s），切换后的所有分镜请在 characterLooks 中显式写入 \"%s\":\"%s\"", firstStr(d.SwitchToLookID, "目标造型"), firstStr(d.SwitchTrigger, "剧情换装处"), d.CharacterID, d.SwitchToLookID)
				}
				if d.DeltaNote != "" {
					line += "；临时微状态（无需换定妆，融入画面细节）：" + d.DeltaNote
				}
				if d.Reason != "" {
					line += "（依据：" + d.Reason + "）"
				}
				user.WriteString(line + "\n")
			}
		}
		user.WriteString("\n")
	}
	user.WriteString("【本集推文标题】" + it.Topic + "\n")
	if len(script.pages) > 0 {
		user.WriteString("【改写稿逐页原文】\n" + script.planningText() + "\n")
	} else {
		if priorCtx := resolvePriorEpisodeContinuity(r.s, b, idx, bible); priorCtx != "" {
			user.WriteString("【前章/上集剧情承接（开篇请顺势衔接，切勿突兀跳戏或重复已演过的情节）】\n" + priorCtx + "\n")
		}
		if it.OpeningHook != "" {
			user.WriteString("【首屏开场钩子（第 1 页务必落地）】" + it.OpeningHook + "\n")
		}
		if it.Angle != "" {
			user.WriteString("【核心信息差/冲突抓手】" + it.Angle + "\n")
		}
		if it.SourceExcerpt != "" {
			user.WriteString("【本集因果细纲与关键台词】\n" + it.SourceExcerpt + "\n")
		}
		if it.Payoff != "" {
			user.WriteString("【本集阶段兑现（中后段务必砸实）】" + it.Payoff + "\n")
		}
		if it.Cliffhanger != "" {
			user.WriteString("【结尾断章钩子（最后一页落点）】" + it.Cliffhanger + "\n")
		}
		if it.Suspense != "" {
			user.WriteString("【长线伏笔暗线】" + it.Suspense + "\n")
		}
	}
	if autoProse {
		user.WriteString(fmt.Sprintf("【目标配图张数】自动（建议 %d~%d 张，由你按剧情节奏决定最终页数，画幅比例 %s）\n", minAuto, maxAuto, firstStr(b.VisualConfig.Ratio, "3:4")))
	} else {
		user.WriteString(fmt.Sprintf("【目标配图张数】%d 张（画幅比例 %s）\n", count, firstStr(b.VisualConfig.Ratio, "3:4")))
	}
	if len(aiCands) > 0 {
		user.WriteString("\n【可选画风候选列表（只能从中选 1 个编号）】\n")
		for _, st := range aiCands {
			user.WriteString(fmt.Sprintf("- %s：%s\n", st.Number, firstStr(canvasStyleDisplayName(st), st.Number)))
		}
	}

	if stratBlock := buildStoryboardStrategyPromptBlock(b.StoryboardStrategy); stratBlock != "" {
		user.WriteString(stratBlock)
	}
	if direction != "" {
		fmt.Fprintf(&user, "\n本次分镜调整要求（保留原稿配字、页数和角色设定）：%s\n", direction)
	}
	planSys := sys.String()
	if _, used := r.s.buildSkillSystemSuffix(b.PlanSkillIDs); len(used) > 0 {
		planSys += skillStoryboardGuardrailNote
	}
	chatRes, err := r.s.executeHostChatWithJSONFallback(ctx, hostChatRequest{
		ModelRef:   strings.TrimSpace(b.CopyConfig.ModelRef),
		Scene:      "canvas",
		Capability: "text",
		System:     planSys,
		SkillIDs:   b.PlanSkillIDs,
		Messages:   []providers.ChatMessage{{Role: "user", Content: user.String()}},
		JSONMode:   true,
	})
	if err != nil {
		return nil, "", "", err
	}
	parseRawToSlides := func(rawText string) (string, string, []BatchSlidePlan) {
		parsedStyle, parsedReason, parsedSlides := parseNovelPromoSlidesResponse(rawText)
		slideCap := count
		totalHint := count
		if autoProse {
			slideCap = maxAuto
			totalHint = minInt(len(parsedSlides), maxAuto)
			if totalHint < 1 {
				totalHint = 1
			}
		}
		var out []BatchSlidePlan
		for _, sl := range parsedSlides {
			idxNow := len(out)
			theme := sanitizeNovelSlideTheme(slideUnifiedTheme(sl))
			if len(script.pages) > 0 {
				if !hasPlanFields(sl) {
					return parsedStyle, parsedReason, nil
				}
				theme = script.pageTopic(idxNow)
			} else {
				theme = firstStr(theme, strings.TrimSpace(sl.Title))
				if theme == "" || isGenericPlaceholderSlideTheme(theme) {
					continue
				}
			}
			role := strings.TrimSpace(sl.Role)
			if role == "" {
				if idxNow == 0 {
					role = "cover"
				} else if totalHint >= 3 && idxNow == totalHint-1 {
					role = "summary"
				} else {
					role = "body"
				}
			}
			vk := strings.ToLower(strings.TrimSpace(sl.VisualKind))
			if strategy == FormatStrategyHybridPromo && (vk == "world_map" || vk == "clue_infographic") {
				vk = "comic_panel"
			}
			if len(script.pages) > 0 && idxNow == 0 {
				role, vk = "body", "comic_panel"
				if strings.EqualFold(sl.Layout, "SC-001") {
					sl.Layout = "SB-006"
				}
			}
			rawLayout := resolveSafeNovelLayout(sl.Layout, vk, strategy, b.VisualConfig.Layout, idxNow, totalHint, validLayouts)
			if vk == "" {
				switch {
				case idxNow == 0 || role == "cover":
					vk = "cover"
				case totalHint >= 3 && idxNow == totalHint-1:
					vk = "cliffhanger"
				case strings.HasPrefix(rawLayout, "IP-"):
					vk = "world_map"
				case strings.HasPrefix(rawLayout, "IG-"):
					vk = "clue_infographic"
				case strings.HasPrefix(rawLayout, "SC-") && rawLayout != "SC-025":
					vk = "quote_card"
				default:
					vk = "comic_panel"
				}
			}

			var rawCharTokens []string
			charLooks := map[string]string{}
			for _, tok := range sl.CharacterIDs {
				cleanTok := strings.TrimSpace(strings.TrimPrefix(tok, "@"))
				if parts := strings.SplitN(cleanTok, ":", 2); len(parts) == 2 {
					rawCharTokens = append(rawCharTokens, parts[0])
					if canonC := charLookup[strings.ToLower(strings.TrimSpace(parts[0]))]; canonC != "" && strings.TrimSpace(parts[1]) != "" {
						charLooks[canonC] = strings.TrimSpace(parts[1])
					}
				} else {
					rawCharTokens = append(rawCharTokens, cleanTok)
				}
			}
			for rawCK, rawLV := range sl.CharacterLooks {
				if canonC := charLookup[strings.ToLower(strings.TrimSpace(strings.TrimPrefix(rawCK, "@")))]; canonC != "" && strings.TrimSpace(rawLV) != "" {
					charLooks[canonC] = strings.TrimSpace(rawLV)
				}
			}
			if len(charLooks) == 0 {
				charLooks = nil
			}
			cIDs := canonicalizeAssetIDs(rawCharTokens, charLookup, 0)
			pIDs := canonicalizeAssetIDs(sl.PropIDs, propLookup, 2)
			sID := ""
			sVarID := strings.TrimSpace(sl.SceneVariantID)
			rawSceneTok := strings.TrimSpace(sl.SceneID)
			if parts := strings.SplitN(rawSceneTok, ":", 2); len(parts) == 2 {
				rawSceneTok = parts[0]
				if sVarID == "" {
					sVarID = strings.TrimSpace(parts[1])
				}
			}
			if oneScene := canonicalizeAssetIDs([]string{rawSceneTok}, sceneLookup, 1); len(oneScene) > 0 {
				sID = oneScene[0]
			}

			var cleanDlgs []SlideOnScreenDialogue
			for _, dl := range sl.OnScreenDialogues {
				line := strings.TrimSpace(dl.Line)
				if line == "" {
					continue
				}
				cid := strings.TrimSpace(dl.CharacterID)
				if cid != "" {
					if canon := charLookup[strings.ToLower(strings.TrimPrefix(cid, "@"))]; canon != "" {
						cid = canon
					}
				}
				cname := strings.TrimSpace(dl.CharacterName)
				if cid == "" && cname != "" {
					if canon := charLookup[strings.ToLower(cname)]; canon != "" {
						cid = canon
					}
				}
				cleanDlgs = append(cleanDlgs, SlideOnScreenDialogue{
					CharacterID:   cid,
					CharacterName: cname,
					Line:          line,
				})
			}
			var cleanSFX []string
			for _, sfx := range sl.OnScreenSFX {
				if t := strings.TrimSpace(sfx); t != "" {
					cleanSFX = append(cleanSFX, t)
				}
			}
			var cleanKWs []string
			for _, kw := range sl.OnScreenKeywords {
				if t := strings.TrimSpace(kw); t != "" {
					cleanKWs = append(cleanKWs, t)
				}
			}

			useRef := boolPtr(true)
			if sl.UseRef != nil {
				useRef = sl.UseRef
			}
			out = append(out, BatchSlidePlan{
				Index:             idxNow,
				Role:              role,
				VisualKind:        vk,
				Title:             firstStr(strings.TrimSpace(sl.Title), fmt.Sprintf("第 %d 幕", idxNow+1)),
				Theme:             theme,
				Layout:            rawLayout,
				CharacterIDs:      cIDs,
				CharacterLooks:    charLooks,
				PropIDs:           pIDs,
				SceneID:           sID,
				SceneVariantID:    sVarID,
				OnScreenDialogues: cleanDlgs,
				OnScreenSFX:       cleanSFX,
				OnScreenKeywords:  cleanKWs,
				UseRef:            useRef,
				RefReason:         strings.TrimSpace(sl.RefReason),
			})
			if len(out) >= slideCap {
				break
			}
		}
		return parsedStyle, parsedReason, out
	}

	raw := strings.TrimSpace(asString(chatRes["text"]))
	parsedStyle, parsedReason, slides := parseRawToSlides(raw)

	minAcceptable := 1
	if autoProse {
		if minAuto >= 2 {
			minAcceptable = 2
		}
	} else if count >= 3 {
		minAcceptable = maxInt(2, (count+1)/2)
	}
	// Retry incomplete JSON once. Visual interpretation belongs to the image model.
	if len(script.pages) > 0 {
		minAcceptable = count
	}
	repair := ""
	if len(slides) < minAcceptable {
		repair = "【格式纠偏】请重新输出完整合法的 JSON 对象，包含 style 和 slides 数组，不要使用 Markdown 代码块。"
		if len(script.pages) == 0 {
			repair += "每页 theme 简洁具象（60~140字），所有引号内部请用中文「」避免破坏 JSON 转义！"
		}
	}
	if repair != "" {
		retryChat, retryErr := r.s.executeHostChatWithJSONFallback(ctx, hostChatRequest{
			ModelRef:   strings.TrimSpace(b.CopyConfig.ModelRef),
			Scene:      "canvas",
			Capability: "text",
			System:     planSys + "\n\n" + repair,
			SkillIDs:   b.PlanSkillIDs,
			Messages:   []providers.ChatMessage{{Role: "user", Content: user.String()}},
			JSONMode:   true,
		})
		if retryErr == nil {
			rStyle, rReason, rSlides := parseRawToSlides(strings.TrimSpace(asString(retryChat["text"])))
			if len(rSlides) > len(slides) {
				parsedStyle, parsedReason, slides = rStyle, rReason, rSlides
			}
		}
	}

	if len(script.pages) > 0 {
		if len(slides) != count {
			return nil, "", "", bad(fmt.Sprintf("需要 %d 镜，文字模型返回了 %d 镜。请重试或更换文字模型。", count, len(slides)))
		}
		for i := range slides {
			script.bindSlide(&slides[i], i, charLookup)
		}
		if strategy == FormatStrategyCustom && b.CustomLayoutStrategy != nil {
			applyCustomLayoutsToSlides(slides, b.CustomLayoutStrategy, validLayouts)
		} else if err := newScriptLayouts(strategy, b.VisualConfig.Layout, validLayouts).apply(slides); err != nil {
			return nil, "", "", err
		}
	}

	// Never silently flood an entire episode with generic placeholder text ("围绕「...」推进第 X 幕核心冲突情节")
	// and waste image/video generation credits (#393)!
	if len(slides) == 0 || (!autoProse && count >= 3 && len(slides) < 2) || (autoProse && minAcceptable >= 2 && len(slides) < 2) {
		targetLabel := count
		if autoProse {
			targetLabel = minAuto
		}
		return nil, "", "", bad(fmt.Sprintf("文字模型只返回了 %d/%d 镜有效脚本，请重试或更换文字模型。", len(slides), targetLabel))
	}

	// Ensure every comic storyboard slide has at least one character (#829).
	if bible != nil && len(bible.Characters) > 0 {
		for i := range slides {
			text := slideUnifiedTheme(slides[i]) + " " + slides[i].Title
			if len(script.pages) > 0 && i < len(script.pages) {
				text = script.pageTopic(i) + " " + text
			}
			ensureNovelSlideHasCharacter(&slides[i], bible, slides, i, charLookup, text)
		}
		// Smooth isolated A -> B -> A mid-scene look flickers while preserving genuine transitions (#831).
		stabilizeIntraSceneLooks(slides, bible)
	}

	// If LLM produced almost all slides (e.g. missing only the final cliffhanger card) and we have a real
	// cliffhanger line, append that single real cliffhanger card rather than inventing generic filler.
	if !autoProse && len(slides) < count && count >= 3 && strings.TrimSpace(it.Cliffhanger) != "" {
		last := slides[len(slides)-1]
		if !strings.EqualFold(last.VisualKind, "cliffhanger") && !strings.EqualFold(last.Role, "summary") {
			var defaultCharIDs []string
			var defaultSceneID string
			if bible != nil {
				if len(bible.Characters) > 0 {
					defaultCharIDs = []string{bible.Characters[0].ID}
				}
				if len(bible.Scenes) > 0 {
					defaultSceneID = bible.Scenes[0].ID
				}
			}
			i := len(slides)
			slides = append(slides, BatchSlidePlan{
				Index:        i,
				Role:         "summary",
				VisualKind:   "cliffhanger",
				Title:        "断章悬念",
				Theme:        strings.TrimSpace(it.Cliffhanger),
				Layout:       resolveSafeNovelLayout("", "cliffhanger", strategy, b.VisualConfig.Layout, i, i+1, validLayouts),
				CharacterIDs: defaultCharIDs,
				SceneID:      defaultSceneID,
				UseRef:       boolPtr(true),
			})
		}
	}
	if len(script.pages) == 0 && strategy == FormatStrategyCustom && b.CustomLayoutStrategy != nil {
		applyCustomLayoutsToSlides(slides, b.CustomLayoutStrategy, validLayouts)
	}

	resolvedStyle := fixedStyle
	resolvedReason := styleReason
	if resolvedStyle == "" && len(aiCands) > 0 {
		aiPick := strings.TrimSpace(parsedStyle)
		for _, st := range aiCands {
			if strings.EqualFold(st.Number, aiPick) {
				resolvedStyle = st.Number
				if strings.TrimSpace(parsedReason) != "" {
					resolvedReason = strings.TrimSpace(parsedReason)
				}
				break
			}
		}
		if resolvedStyle == "" {
			resolvedStyle = aiCands[r.enabledOrdinal(b, idx)%len(aiCands)].Number
		}
	}
	if resolvedStyle == "" {
		resolvedStyle = firstStr(b.VisualConfig.Style1, b.Persona.DefaultStyle, "FA-002")
	}
	return slides, resolvedStyle, resolvedReason, nil
}

func isGenericPlaceholderSlideTheme(theme string) bool {
	t := strings.TrimSpace(theme)
	if t == "" {
		return true
	}
	return strings.HasPrefix(t, "围绕「") && strings.Contains(t, "推进第") && strings.Contains(t, "核心冲突情节")
}

func resolvePriorEpisodeContinuity(s *Server, b *XHSBatchDoc, idx int, bible *NovelBible) string {
	if b != nil && idx > 0 && idx <= len(b.Items) {
		prev := b.Items[idx-1]
		var parts []string
		if strings.TrimSpace(prev.Topic) != "" {
			parts = append(parts, "上一集标题："+strings.TrimSpace(prev.Topic))
		}
		if strings.TrimSpace(prev.Payoff) != "" {
			parts = append(parts, "上一集已演结果："+strings.TrimSpace(prev.Payoff))
		}
		if strings.TrimSpace(prev.Cliffhanger) != "" {
			parts = append(parts, "上一集结尾悬念："+strings.TrimSpace(prev.Cliffhanger))
		}
		if len(parts) > 0 {
			return strings.Join(parts, "\n")
		}
	}
	if s == nil || bible == nil || strings.TrimSpace(bible.ProjectID) == "" {
		return ""
	}
	proj, err := s.loadNovelProject(bible.ProjectID)
	if err != nil || proj == nil || len(proj.Chapters) == 0 {
		return ""
	}
	curBatchID := ""
	curCanvasID := ""
	if b != nil {
		curBatchID = strings.TrimSpace(b.ID)
		curCanvasID = strings.TrimSpace(b.CanvasID)
	}
	curIdx := len(proj.Chapters)
	for i, ch := range proj.Chapters {
		if (curBatchID != "" && ch.BatchID == curBatchID) || (curCanvasID != "" && ch.CanvasID == curCanvasID) {
			curIdx = i
			break
		}
	}
	for i := curIdx - 1; i >= 0; i-- {
		if hs := strings.TrimSpace(proj.Chapters[i].HandoffSummary); hs != "" {
			return hs
		}
	}
	return ""
}

func hasPlanFields(sl BatchSlidePlan) bool {
	return firstStr(sl.Layout, sl.Title, sl.Theme, sl.Text) != ""
}

// parseNovelPromoSlidesResponse parses LLM storyboard JSON defensively per slide so a minor
// schema quirk on one optional field (e.g. characterLooks=[] or onScreenSfx="铛！") never
// discards the entire episode's slides (#393).
func parseNovelPromoSlidesResponse(raw string) (string, string, []BatchSlidePlan) {
	cand := strings.TrimSpace(extractJSON(raw))
	if cand == "" {
		cand = strings.TrimSpace(stripJSONCandidate(raw))
	}
	if cand == "" {
		return "", "", nil
	}

	var direct struct {
		Style       string           `json:"style"`
		StyleReason string           `json:"styleReason"`
		Slides      []BatchSlidePlan `json:"slides"`
	}
	if json.Unmarshal([]byte(cand), &direct) == nil && len(direct.Slides) > 0 {
		return direct.Style, direct.StyleReason, direct.Slides
	}

	var styleOut, reasonOut string
	var rawSlides []json.RawMessage

	var topObj map[string]json.RawMessage
	if json.Unmarshal([]byte(cand), &topObj) == nil && len(topObj) > 0 {
		_ = json.Unmarshal(topObj["style"], &styleOut)
		_ = json.Unmarshal(topObj["styleReason"], &reasonOut)
		for _, k := range []string{"slides", "pages", "storyboard"} {
			if v, ok := topObj[k]; ok && json.Unmarshal(v, &rawSlides) == nil && len(rawSlides) > 0 {
				break
			}
		}
		if len(rawSlides) == 0 {
			if dataRaw, ok := topObj["data"]; ok {
				var inner map[string]json.RawMessage
				if json.Unmarshal(dataRaw, &inner) == nil {
					if styleOut == "" {
						_ = json.Unmarshal(inner["style"], &styleOut)
					}
					if reasonOut == "" {
						_ = json.Unmarshal(inner["styleReason"], &reasonOut)
					}
					for _, k := range []string{"slides", "pages", "storyboard"} {
						if v, ok := inner[k]; ok && json.Unmarshal(v, &rawSlides) == nil && len(rawSlides) > 0 {
							break
						}
					}
				}
			}
		}
	} else {
		_ = json.Unmarshal([]byte(cand), &rawSlides)
	}

	// Recover complete slide objects even if the trailing JSON response was truncated mid-array.
	if len(rawSlides) == 0 {
		rawSlides = recoverSlideObjectsFromTruncatedJSON(cand)
	}

	out := make([]BatchSlidePlan, 0, len(rawSlides))
	for _, rEl := range rawSlides {
		var sl BatchSlidePlan
		if json.Unmarshal(rEl, &sl) == nil && hasPlanFields(sl) {
			out = append(out, sl)
			continue
		}
		var m map[string]any
		if json.Unmarshal(rEl, &m) != nil || len(m) == 0 {
			continue
		}
		sl = decodeFlexibleSlideMap(m)
		if hasPlanFields(sl) {
			out = append(out, sl)
		}
	}
	return styleOut, reasonOut, out
}

func decodeFlexibleSlideMap(m map[string]any) BatchSlidePlan {
	toStrSlice := func(v any) []string {
		switch x := v.(type) {
		case string:
			if s := strings.TrimSpace(x); s != "" {
				return []string{s}
			}
		case []any:
			var arr []string
			for _, it := range x {
				if s := strings.TrimSpace(asString(it)); s != "" {
					arr = append(arr, s)
				}
			}
			return arr
		}
		return nil
	}
	sl := BatchSlidePlan{
		Role:             strings.TrimSpace(asString(m["role"])),
		VisualKind:       strings.TrimSpace(asString(m["visualKind"])),
		Title:            strings.TrimSpace(asString(m["title"])),
		Theme:            strings.TrimSpace(asString(m["theme"])),
		Text:             strings.TrimSpace(asString(m["text"])),
		Layout:           strings.TrimSpace(asString(m["layout"])),
		CharacterIDs:     toStrSlice(m["characterIds"]),
		PropIDs:          toStrSlice(m["propIds"]),
		SceneID:          strings.TrimSpace(asString(m["sceneId"])),
		SceneVariantID:   strings.TrimSpace(asString(m["sceneVariantId"])),
		OnScreenSFX:      toStrSlice(m["onScreenSfx"]),
		OnScreenKeywords: toStrSlice(m["onScreenKeywords"]),
		RefReason:        strings.TrimSpace(asString(m["refReason"])),
	}
	if lm, ok := m["characterLooks"].(map[string]any); ok && len(lm) > 0 {
		sl.CharacterLooks = make(map[string]string, len(lm))
		for k, v := range lm {
			if vs := strings.TrimSpace(asString(v)); vs != "" {
				sl.CharacterLooks[strings.TrimSpace(k)] = vs
			}
		}
	}
	if bVal, ok := m["useRef"].(bool); ok {
		sl.UseRef = boolPtr(bVal)
	}
	if rawDlgs, ok := m["onScreenDialogues"].([]any); ok {
		for _, item := range rawDlgs {
			switch dv := item.(type) {
			case map[string]any:
				line := strings.TrimSpace(firstStr(asString(dv["line"]), asString(dv["text"]), asString(dv["content"])))
				if line != "" {
					sl.OnScreenDialogues = append(sl.OnScreenDialogues, SlideOnScreenDialogue{
						CharacterID:   strings.TrimSpace(asString(dv["characterId"])),
						CharacterName: strings.TrimSpace(asString(dv["characterName"])),
						Line:          line,
					})
				}
			case string:
				if line := strings.TrimSpace(dv); line != "" {
					sl.OnScreenDialogues = append(sl.OnScreenDialogues, SlideOnScreenDialogue{Line: line})
				}
			}
		}
	}
	return sl
}

func recoverSlideObjectsFromTruncatedJSON(s string) []json.RawMessage {
	idx := strings.Index(s, `"slides"`)
	if idx < 0 {
		idx = strings.Index(s, `"pages"`)
	}
	if idx < 0 {
		return nil
	}
	arrStart := strings.IndexByte(s[idx:], '[')
	if arrStart < 0 {
		return nil
	}
	rest := s[idx+arrStart+1:]
	var out []json.RawMessage
	depth := 0
	inStr := false
	escaped := false
	objStart := -1
	for i := 0; i < len(rest); i++ {
		c := rest[i]
		if inStr {
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == '"' {
				inStr = false
			}
			continue
		}
		switch c {
		case '"':
			inStr = true
		case '{':
			if depth == 0 {
				objStart = i
			}
			depth++
		case '}':
			if depth > 0 {
				depth--
				if depth == 0 && objStart >= 0 {
					chunk := strings.TrimSpace(rest[objStart : i+1])
					if json.Valid([]byte(chunk)) {
						out = append(out, json.RawMessage(chunk))
					}
					objStart = -1
				}
			}
		case ']':
			if depth == 0 {
				return out
			}
		}
	}
	return out
}

// planSingleNovelPromoSlide re-plans ONLY slideIdx within an episode while seeing
// the full neighboring P1..Pn storyboard flow, Active Chapter Bible, POV rules,
// and optional user director instruction (#333).
func (r *XHSBatchRunner) planSingleNovelPromoSlide(ctx context.Context, b *XHSBatchDoc, idx, slideIdx int, opts PlanSingleSlideOptions) (BatchSlidePlan, error) {
	it := b.Items[idx]
	total := len(it.PlanSlides)
	oldSlide := it.PlanSlides[slideIdx]
	script := parseNovelScript(it.SourceExcerpt, total)
	strategy := NormalizeFormatStrategy(b.FormatStrategy)
	validLayouts := r.validLayoutMap(ctx)
	bible := NormalizeNovelBible(b.NovelBible)

	charLookup := map[string]string{}
	propLookup := map[string]string{}
	sceneLookup := map[string]string{}
	if bible != nil {
		for _, ch := range bible.Characters {
			charLookup[strings.ToLower(ch.ID)] = ch.ID
			if ch.Name != "" {
				charLookup[strings.ToLower(ch.Name)] = ch.ID
			}
			for _, al := range ch.Aliases {
				if strings.TrimSpace(al) != "" {
					charLookup[strings.ToLower(strings.TrimSpace(al))] = ch.ID
				}
			}
		}
		for _, pr := range bible.Props {
			propLookup[strings.ToLower(pr.ID)] = pr.ID
			if pr.Name != "" {
				propLookup[strings.ToLower(pr.Name)] = pr.ID
			}
		}
		for _, sc := range bible.Scenes {
			sceneLookup[strings.ToLower(sc.ID)] = sc.ID
			if sc.Name != "" {
				sceneLookup[strings.ToLower(sc.Name)] = sc.ID
			}
		}
	}

	targetRole := strings.TrimSpace(oldSlide.Role)
	if targetRole == "" {
		if slideIdx == 0 {
			targetRole = "cover"
		} else if total >= 3 && slideIdx == total-1 {
			targetRole = "summary"
		} else {
			targetRole = "body"
		}
	}

	if len(script.pages) > 0 && slideIdx == 0 {
		targetRole = "body"
	}
	var slotGuide string
	switch {
	case slideIdx == 0 || targetRole == "cover":
		if strategy == FormatStrategyComicStoryboard || strategy == FormatStrategyHybridPromo {
			slotGuide = "本页是第 1 幕开场（严禁出封面海报或大标题总括图！）：直接进入故事第 1 幕真实剧情画面与动作，优先选用 SB-006 / SC-025 / SB-003 / SC-005 / SC-008。"
		} else {
			slotGuide = "本页是第 1 页开篇（role=cover, visualKind=cover）：选用 SC-001 / SC-008 / SB-004，写出极具反差悬念的开场故事画面。"
		}
	case total >= 3 && (slideIdx == total-1 || targetRole == "summary"):
		slotGuide = "本页是最后一页结尾断章卡（role=summary, visualKind=cliffhanger）：选用 SB-005 或 SC-014，顺着高潮瞬间戛然而止留钩子，严禁写完大结局或硬造与原著矛盾的假悬念。"
	case strategy == FormatStrategyInfographicDecode:
		slotGuide = "本页是中段剧情/解密页：可在 comic_panel（SB-002/SB-003/SB-006/SB-007/SB-008/SC-025）与 clue_infographic（IG-002/IG-004/IG-008/IG-009/IP-008，大标题必须剧情化）中择优。"
	case strategy == FormatStrategySocialStoryCards:
		slotGuide = "本页是中段情绪故事卡：优先 quote_card（SC-003/SC-005/SC-007/SC-008/SC-024）或关键冲突页 comic_panel（SC-025）。"
	case strategy == FormatStrategySingleLayout:
		locked := firstStr(strings.TrimSpace(b.VisualConfig.Layout), oldSlide.Layout, "SB-002")
		slotGuide = fmt.Sprintf("本篇锁定单一图型，layout 请填 %q。", locked)
	case strategy == FormatStrategyCustom && b.CustomLayoutStrategy != nil:
		slotGuide = customLayoutSlotGuide(b.CustomLayoutStrategy, slideIdx, total, r.layoutNameMap(), validLayouts)
	default: // hybrid_promo / comic_storyboard
		slotGuide = "本页是中段沉浸叙事页：对手戏与动作推进优先用 visualKind=comic_panel（SB-002 四格、SB-003 大小格、SB-006 中央大格爆发、SB-007 对角切割、SB-008 Z字阅读、SC-025 漫画社媒卡）；内心独白或名台词留白可用 visualKind=quote_card（SC-005/SC-007/SC-003/SC-008/SC-024）。**严禁使用 IP-008 人物关系图或 IG-* 知识讲解/线索表版式，全程保持故事沉浸感不跳戏！**"
	}
	if opts.KeepLayout && strings.TrimSpace(oldSlide.Layout) != "" {
		slotGuide += fmt.Sprintf("（注意：用户已锁定本镜图型版式为 %q，layout 必须保持 %q，请按该版式的分格/图文节奏组织本镜内容。）", oldSlide.Layout, oldSlide.Layout)
	}

	pov := "first_person"
	if bible != nil {
		pov = NormalizeNovelPOV(bible.NarrativePOV)
	}

	var sys strings.Builder
	sys.WriteString("你是顶级小说漫画推文分镜导演。当前本集分镜其余各页均已定稿锁定，请你**只针对指定的单独一镜**进行重新规划。\n")
	sys.WriteString(fmt.Sprintf("硬性要求：\n1. 目标槽位为第 %d/%d 镜（P%d，role=%s）。只需输出这一镜的新方案，严禁输出整集列表。\n", slideIdx+1, total, slideIdx+1, targetRole))
	if len(script.pages) > 0 {
		sys.WriteString("2. 按本页原文选择图型和资产。相邻页只供辨认人物和时间先后。\n")
	} else {
		sys.WriteString("2. **前后镜无缝桥接铁律**：必须紧承紧邻上一镜（如有）的动作、空间位置与情绪往下推进，并自然过渡到紧邻下一镜（如有）；**严禁重复上一镜已演过的动作/台词，严禁抢演下一镜才发生的反转或高潮**。\n")
	}
	pacingHint := "本镜位于中后段叙事区（目标单镜时长约 4~5 秒）：承载 1~2 个紧凑动作，气泡对白 ≤ 2 句（总字数 ≤ 18 字），避免单页堆砌过多对话导致切镜拖沓。"
	if slideIdx < 3 {
		pacingHint = "本镜位于黄金前 3 页快切留人区（目标单镜时长 ≤ 3 秒）：只拍单一高冲击瞬间或反常特写，优先单幅/双格（如 SB-006/SB-007/SC-025/SC-008），严禁塞入四格长流程，气泡对白最多 0~1 句极短词（≤ 10 字）！"
	}
	if len(script.pages) > 0 {
		if strategy == FormatStrategyCustom && b.CustomLayoutStrategy != nil {
			slotGuide = customLayoutSlotGuide(b.CustomLayoutStrategy, slideIdx, total, r.layoutNameMap(), validLayouts)
		} else {
			slotGuide = scriptLayoutGuide(strategy, b.VisualConfig.Layout)
		}
		if opts.KeepLayout && oldSlide.Layout != "" {
			slotGuide = scriptLayoutGuide(FormatStrategySingleLayout, oldSlide.Layout)
		}
		slotGuide += "第 1 页直接进入剧情，禁止封面海报。"
		pacingHint = "根据本页字数和发言轮次选择图型。"
	}
	sys.WriteString("3. " + slotGuide + " " + pacingHint + "\n")
	sys.WriteString("4. **精准挂载本镜实际在场资产与造型**：从「设定圣经资产表」中挑选本镜登场的 characterIds（**至少1个，按本镜实际在场人数填写，严禁完全无人空镜**；若原稿本镜偏环境描写或过渡旁白，优先挂载当前视角主角、说话人或紧邻分镜在场角色）、propIds（0~2个）与 sceneId（0~1个）；若角色有多套造型（looks）且本镜处于特定造型可填 characterLooks，场景有变体可填 sceneVariantId。\n")
	if script.IsStructured() {
		guide := novelScriptPlanGuide
		if script.HasVisualStaging() {
			guide += "\n" + novelScriptVisualStagingPlanNote
		}
		sys.WriteString("5. " + guide + "\n只输出 JSON。\n")
		sys.WriteString(`{"slide":{"role":"` + targetRole + `","layout":"所选图型编号","title":"简短幕名","characterIds":["char_1"],"characterLooks":{},"propIds":[],"sceneId":""}}`)
	} else {
		sys.WriteString("5. **分镜净度与沉浸铁律**：theme 直接写清具体动作细节、物证/神态变化与精炼短台词/旁白；严禁在开头写版式名（如「四格起承转合：」「情绪暴击卡：」），多格漫画严禁用「一、二、三、四」或「1. 2. 3. 4.」编号（改用「左上格/右上格/左下格/右下格」或自然衔接）；同一句台词绝不在同页写两次；严禁「眼神一冷/死死攥拳」等套话。\n")
		sys.WriteString("6. " + novelPOVPromptGuide(pov, bible, "storyboard") + "\n")
		if opts.Instruction != "" {
			sys.WriteString("7. **最高优先级**：必须严格执行下方【用户导演重规划要求】对本镜镜头、动作、情绪或台词的修改指令！\n")
		} else {
			sys.WriteString("7. 用户未填写具体指令，请在承担本幕叙事职责的前提下，彻底跳出【当前旧版分镜】的平淡或出戏切法，重新设计更具戏剧张力与电影感的画面动作和台词。\n")
		}
		sys.WriteString(`严格只输出一个 JSON 对象，不要包含 Markdown 代码块或任何额外解释：
{"slide":{"role":"` + targetRole + `","visualKind":"comic_panel","layout":"SB-006","title":"简短幕名","theme":"具体情境动作与台词内容","characterIds":["char_1"],"characterLooks":{},"propIds":[],"sceneId":"scene_1"}}`)
	}

	var user strings.Builder
	if bible != nil {
		if bible.Title != "" {
			user.WriteString("【小说标题】《" + bible.Title + "》\n")
		}
		if bible.Genre != "" {
			user.WriteString("【题材类型】" + bible.Genre + "\n")
		}
		if bible.EraSpec != "" {
			user.WriteString("【年代与服制建筑基准】" + bible.EraSpec + "\n")
		}
		if bible.WorldSummary != "" {
			user.WriteString("【世界观基调】" + bible.WorldSummary + "\n")
		}
		user.WriteString(fmt.Sprintf("【叙事视角】%s（%s）\n", novelPOVLabel(pov), pov))
		user.WriteString("\n【设定圣经资产表（仅可引用以下 ID）】\n")
		for _, ch := range bible.Characters {
			activeLk := resolveCharacterLookForSlide(ch, BatchSlidePlan{}, nil)
			lookHint := ""
			if len(ch.Looks) > 1 {
				var lOpts []string
				for _, lk := range ch.Looks {
					lOpts = append(lOpts, lk.ID+"("+lk.Label+")")
				}
				lookHint = fmt.Sprintf("｜可选造型：%s（默认 %s）", strings.Join(lOpts, ", "), activeLk.ID)
			}
			user.WriteString(fmt.Sprintf("- 人物 %s：%s（%s）｜外貌：%s%s\n", ch.ID, ch.Name, firstStr(ch.RoleTag, "角色"), firstStr(activeLk.Appearance, ch.Appearance), lookHint))
		}
		for _, pr := range bible.Props {
			aliasHint := ""
			if len(pr.Aliases) > 0 {
				aliasHint = "｜前文/别称：" + strings.Join(pr.Aliases, "、")
			}
			spoilerGuard := ""
			if pr.RevealedAtSegment != nil && len(pr.Aliases) > 0 {
				spoilerGuard = fmt.Sprintf("（注意：若本集剧情尚未揭晓真名「%s」，台词与卡片文字请只用别称「%s」，但画面道具锚点依然绑定 %s）", pr.Name, pr.Aliases[0], pr.ID)
			}
			user.WriteString(fmt.Sprintf("- 道具 %s：%s%s｜特征：%s%s\n", pr.ID, pr.Name, aliasHint, pr.Description, spoilerGuard))
		}
		for _, sc := range bible.Scenes {
			varHint := ""
			if len(sc.Variants) > 0 {
				var vOpts []string
				for _, v := range sc.Variants {
					vOpts = append(vOpts, v.ID+"("+v.Label+")")
				}
				varHint = "｜状态变体：" + strings.Join(vOpts, ", ")
			}
			user.WriteString(fmt.Sprintf("- 场景 %s：%s｜环境：%s%s\n", sc.ID, sc.Name, sc.Description, varHint))
		}
		if len(bible.ShotLookNotes) > 0 {
			user.WriteString("\n【改写稿的造型关联】将以下记录按场次和正文对应到分镜，角色出场时在 characterLooks 中填写角色 ID 到造型 ID 的映射。用户指定优先于自动参考，具体位置的指定优先于本场默认；同场没有换装依据时保持造型一致。不要将定位信息作为画面文字。\n")
			for _, note := range bible.ShotLookNotes {
				user.WriteString("- " + note + "\n")
			}
		}
		if len(bible.LookDirectives) > 0 {
			user.WriteString("\n【本章经审核的造型与换装调度指令（必须严格遵照执行，不得无故改穿默认造型）】\n")
			for _, d := range bible.LookDirectives {
				line := fmt.Sprintf("- 角色 %s（%s）：本章起用造型 %s(%s)", firstStr(d.CharacterID, d.CharacterName), d.CharacterName, firstStr(d.LookID, "look_1"), firstStr(d.LookLabel, "指定造型"))
				if d.SwitchToLookID != "" || d.SwitchTrigger != "" {
					line += fmt.Sprintf("；中途换装 → 切换到 %s（触发点：%s），切换后的所有分镜请在 characterLooks 中显式写入 \"%s\":\"%s\"", firstStr(d.SwitchToLookID, "目标造型"), firstStr(d.SwitchTrigger, "剧情换装处"), d.CharacterID, d.SwitchToLookID)
				}
				if d.DeltaNote != "" {
					line += "；临时微状态（无需换定妆，融入画面细节）：" + d.DeltaNote
				}
				if d.Reason != "" {
					line += "（依据：" + d.Reason + "）"
				}
				user.WriteString(line + "\n")
			}
		}
		user.WriteString("\n")
	}
	user.WriteString("【本集推文标题】" + it.Topic + "\n")
	if len(script.pages) > 0 {
		user.WriteString("【改写稿逐页原文】\n" + script.planningText() + "\n")
	} else {
		if priorCtx := resolvePriorEpisodeContinuity(r.s, b, idx, bible); priorCtx != "" {
			user.WriteString("【前章/上集剧情承接（开篇请顺势衔接，切勿突兀跳戏或重复已演过的情节）】\n" + priorCtx + "\n")
		}
		if it.OpeningHook != "" {
			user.WriteString("【首屏开场钩子】" + it.OpeningHook + "\n")
		}
		if it.SourceExcerpt != "" {
			user.WriteString("【本集因果细纲与关键台词】\n" + it.SourceExcerpt + "\n")
		}
		if it.Payoff != "" {
			user.WriteString("【本集阶段兑现】" + it.Payoff + "\n")
		}
		if it.Cliffhanger != "" {
			user.WriteString("【结尾断章钩子】" + it.Cliffhanger + "\n")
		}
	}
	user.WriteString("\n【本集分镜脉络（其余页已锁定）】\n")
	for i, s := range it.PlanSlides {
		tag := fmt.Sprintf("P%d", i+1)
		if len(script.pages) > 0 {
			fmt.Fprintf(&user, "- %s [%s / %s]\n", tag, firstStr(s.Role, "body"), firstStr(s.Layout, "auto"))
			continue
		} else {
			switch {
			case i == slideIdx-1:
				tag += "（紧邻上一镜 · 必须自然承接）"
			case i == slideIdx:
				tag = fmt.Sprintf("👉 P%d（当前待重规划目标镜 · 旧版待替换）", i+1)
			case i == slideIdx+1:
				tag += "（紧邻下一镜 · 必须自然铺垫且勿抢演）"
			}
		}
		user.WriteString(fmt.Sprintf("- %s [%s / %s] %s：%s\n",
			tag, firstStr(s.Role, "body"), firstStr(s.Layout, "auto"), firstStr(s.Title, "分镜"), firstNRunes(slideUnifiedTheme(s), 200)))
	}
	if opts.Instruction != "" {
		user.WriteString("\n【用户导演重规划要求（最高优先级，必须严格落实）】\n" + opts.Instruction + "\n")
	}

	planSys := sys.String()
	if _, used := r.s.buildSkillSystemSuffix(b.PlanSkillIDs); len(used) > 0 {
		planSys += skillStoryboardGuardrailNote
	}
	var sl BatchSlidePlan
	chatRes, err := r.s.executeHostChatWithJSONFallback(ctx, hostChatRequest{
		ModelRef:   strings.TrimSpace(b.CopyConfig.ModelRef),
		Scene:      "canvas",
		Capability: "text",
		System:     planSys,
		SkillIDs:   b.PlanSkillIDs,
		Messages:   []providers.ChatMessage{{Role: "user", Content: user.String()}},
		JSONMode:   true,
	})
	if err != nil {
		return BatchSlidePlan{}, err
	}
	raw := strings.TrimSpace(asString(chatRes["text"]))
	cand := stripJSONCandidate(raw)
	var wrapper struct {
		Slide  *BatchSlidePlan  `json:"slide"`
		Slides []BatchSlidePlan `json:"slides"`
	}
	if json.Unmarshal([]byte(cand), &wrapper) == nil && wrapper.Slide != nil {
		sl = *wrapper.Slide
	} else if len(wrapper.Slides) > 0 {
		sl = wrapper.Slides[0]
	} else {
		_ = json.Unmarshal([]byte(cand), &sl)
	}
	theme := firstStr(sanitizeNovelSlideTheme(slideUnifiedTheme(sl)), strings.TrimSpace(sl.Title))
	if len(script.pages) > 0 && hasPlanFields(sl) {
		theme = script.pageTopic(slideIdx)
	}
	if theme == "" {
		return BatchSlidePlan{}, bad("文字模型未返回有效的单镜脚本，请重试")
	}

	role := firstStr(strings.TrimSpace(sl.Role), targetRole)
	vk := strings.ToLower(strings.TrimSpace(sl.VisualKind))
	if strategy == FormatStrategyHybridPromo && (vk == "world_map" || vk == "clue_infographic") {
		vk = "comic_panel"
	}
	if len(script.pages) > 0 && slideIdx == 0 {
		role, vk = "body", "comic_panel"
		if strings.EqualFold(sl.Layout, "SC-001") {
			sl.Layout = "SB-006"
		}
	}
	rawLayout := resolveSafeNovelLayout(sl.Layout, vk, strategy, b.VisualConfig.Layout, slideIdx, total, validLayouts)
	if opts.KeepLayout && strings.TrimSpace(oldSlide.Layout) != "" {
		rawLayout = strings.TrimSpace(oldSlide.Layout)
	}
	if vk == "" {
		switch {
		case slideIdx == 0 || role == "cover":
			vk = "cover"
		case total >= 3 && slideIdx == total-1:
			vk = "cliffhanger"
		case strings.HasPrefix(rawLayout, "IP-"):
			vk = "world_map"
		case strings.HasPrefix(rawLayout, "IG-"):
			vk = "clue_infographic"
		case strings.HasPrefix(rawLayout, "SC-") && rawLayout != "SC-025":
			vk = "quote_card"
		default:
			vk = "comic_panel"
		}
	}

	var rawCharTokens []string
	charLooks := map[string]string{}
	for _, tok := range sl.CharacterIDs {
		cleanTok := strings.TrimSpace(strings.TrimPrefix(tok, "@"))
		if parts := strings.SplitN(cleanTok, ":", 2); len(parts) == 2 {
			rawCharTokens = append(rawCharTokens, parts[0])
			if canonC := charLookup[strings.ToLower(strings.TrimSpace(parts[0]))]; canonC != "" && strings.TrimSpace(parts[1]) != "" {
				charLooks[canonC] = strings.TrimSpace(parts[1])
			}
		} else {
			rawCharTokens = append(rawCharTokens, cleanTok)
		}
	}
	for rawCK, rawLV := range sl.CharacterLooks {
		if canonC := charLookup[strings.ToLower(strings.TrimSpace(strings.TrimPrefix(rawCK, "@")))]; canonC != "" && strings.TrimSpace(rawLV) != "" {
			charLooks[canonC] = strings.TrimSpace(rawLV)
		}
	}
	if len(charLooks) == 0 {
		charLooks = nil
	}
	cIDs := canonicalizeAssetIDs(rawCharTokens, charLookup, 0)
	pIDs := canonicalizeAssetIDs(sl.PropIDs, propLookup, 2)
	sID := ""
	sVarID := strings.TrimSpace(sl.SceneVariantID)
	rawSceneTok := strings.TrimSpace(sl.SceneID)
	if parts := strings.SplitN(rawSceneTok, ":", 2); len(parts) == 2 {
		rawSceneTok = parts[0]
		if sVarID == "" {
			sVarID = strings.TrimSpace(parts[1])
		}
	}
	if oneScene := canonicalizeAssetIDs([]string{rawSceneTok}, sceneLookup, 1); len(oneScene) > 0 {
		sID = oneScene[0]
	}

	useRef := boolPtr(true)
	if sl.UseRef != nil {
		useRef = sl.UseRef
	} else if oldSlide.UseRef != nil {
		useRef = oldSlide.UseRef
	}

	result := BatchSlidePlan{
		ComicNarration:    oldSlide.ComicNarration,
		ComicBubble:       oldSlide.ComicBubble,
		OnScreenDialogues: sl.OnScreenDialogues,
		OnScreenSFX:       sl.OnScreenSFX,
		OnScreenKeywords:  sl.OnScreenKeywords,
		Index:             slideIdx,
		Role:              role,
		VisualKind:        vk,
		Title:             firstStr(strings.TrimSpace(sl.Title), oldSlide.Title, fmt.Sprintf("第 %d 幕", slideIdx+1)),
		Theme:             theme,
		Layout:            rawLayout,
		CharacterIDs:      cIDs,
		CharacterLooks:    charLooks,
		PropIDs:           pIDs,
		SceneID:           sID,
		SceneVariantID:    sVarID,
		UseRef:            useRef,
		RefReason:         firstStr(strings.TrimSpace(sl.RefReason), oldSlide.RefReason),
	}
	script.bindSlide(&result, slideIdx, charLookup)
	if bible != nil && len(bible.Characters) > 0 {
		text := slideUnifiedTheme(result) + " " + result.Title
		if len(script.pages) > 0 && slideIdx < len(script.pages) {
			text = script.pageTopic(slideIdx) + " " + text
		}
		ensureNovelSlideHasCharacter(&result, bible, it.PlanSlides, slideIdx, charLookup, text)
	}
	if len(script.pages) > 0 {
		if opts.KeepLayout && strings.TrimSpace(oldSlide.Layout) != "" {
			setScriptLayout(&result, oldSlide.Layout)
		} else if strategy == FormatStrategyCustom && b.CustomLayoutStrategy != nil {
			prev := ""
			if slideIdx > 0 && slideIdx-1 < len(it.PlanSlides) {
				prev = it.PlanSlides[slideIdx-1].Layout
			}
			chosen := b.CustomLayoutStrategy.ResolveForSlide(result.Layout, slideIdx, total, prev, validLayouts)
			if chosen != "" {
				setScriptLayout(&result, chosen)
				if slideIdx == 0 && chosen == "SC-001" {
					result.Role = "cover"
					result.VisualKind = "cover"
				}
			}
		} else {
			one := []BatchSlidePlan{result}
			if err := newScriptLayouts(strategy, b.VisualConfig.Layout, validLayouts).apply(one); err != nil {
				return BatchSlidePlan{}, err
			}
			result = one[0]
		}
	} else if strategy == FormatStrategyCustom && b.CustomLayoutStrategy != nil && !(opts.KeepLayout && strings.TrimSpace(oldSlide.Layout) != "") {
		prev := ""
		if slideIdx > 0 && slideIdx-1 < len(it.PlanSlides) {
			prev = it.PlanSlides[slideIdx-1].Layout
		}
		chosen := b.CustomLayoutStrategy.ResolveForSlide(result.Layout, slideIdx, total, prev, validLayouts)
		if chosen != "" {
			setScriptLayout(&result, chosen)
			if slideIdx == 0 && chosen == "SC-001" {
				result.Role = "cover"
				result.VisualKind = "cover"
			}
		}
	}
	return result, nil
}

// ---------- Vertical Webtoon Long-Strip Stitching Export ----------

func stitchVerticalLongStrip(imgPaths []string, targetWidth int, gap int, outFormat string) ([][]byte, string, error) {
	if len(imgPaths) == 0 {
		return nil, "", errors.New("没有可拼接的分镜图片")
	}
	if targetWidth < 480 {
		targetWidth = 1280
	}
	if targetWidth > 2400 {
		targetWidth = 2400
	}
	if gap < 0 {
		gap = 0
	}
	if gap > 120 {
		gap = 120
	}
	pad := gap

	type decodedPanel struct {
		img    image.Image
		scaled image.Rectangle
	}
	var panels []decodedPanel
	for _, p := range imgPaths {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		src, _, err := image.Decode(bytes.NewReader(raw))
		if err != nil {
			continue
		}
		b := src.Bounds()
		if b.Dx() <= 0 || b.Dy() <= 0 {
			continue
		}
		innerW := targetWidth - pad*2
		if innerW < 320 {
			innerW = targetWidth
			pad = 0
		}
		scaledH := int(float64(b.Dy()) * float64(innerW) / float64(b.Dx()))
		if scaledH < 1 {
			scaledH = 1
		}
		panels = append(panels, decodedPanel{
			img:    src,
			scaled: image.Rect(0, 0, innerW, scaledH),
		})
	}
	if len(panels) == 0 {
		return nil, "", errors.New("无法读取有效的分镜图片文件")
	}

	// Split into segments only if total height exceeds 28,000 px so JPEG/PNG decoders remain universally compatible.
	const maxCanvasHeight = 28000
	var groups [][]decodedPanel
	var curGroup []decodedPanel
	curH := pad
	for _, pn := range panels {
		needed := pn.scaled.Dy() + gap
		if len(curGroup) > 0 && curH+needed+pad > maxCanvasHeight {
			groups = append(groups, curGroup)
			curGroup = nil
			curH = pad
		}
		curGroup = append(curGroup, pn)
		curH += needed
	}
	if len(curGroup) > 0 {
		groups = append(groups, curGroup)
	}

	ext := ".jpg"
	if strings.EqualFold(strings.TrimSpace(outFormat), "png") {
		ext = ".png"
	}
	paperBg := color.RGBA{R: 250, G: 247, B: 242, A: 255} // #FAF7F2 warm paper

	var outputs [][]byte
	for _, grp := range groups {
		totalH := pad * 2
		for i, pn := range grp {
			totalH += pn.scaled.Dy()
			if i < len(grp)-1 {
				totalH += gap
			}
		}
		canvasImg := image.NewRGBA(image.Rect(0, 0, targetWidth, totalH))
		draw.Draw(canvasImg, canvasImg.Bounds(), &image.Uniform{C: paperBg}, image.Point{}, draw.Src)

		y := pad
		for _, pn := range grp {
			dstRect := image.Rect(pad, y, pad+pn.scaled.Dx(), y+pn.scaled.Dy())
			xdraw.CatmullRom.Scale(canvasImg, dstRect, pn.img, pn.img.Bounds(), draw.Over, nil)
			y += pn.scaled.Dy() + gap
		}

		var buf bytes.Buffer
		if ext == ".png" {
			if err := png.Encode(&buf, canvasImg); err != nil {
				return nil, "", err
			}
		} else {
			if err := jpeg.Encode(&buf, canvasImg, &jpeg.Options{Quality: 92}); err != nil {
				return nil, "", err
			}
		}
		outputs = append(outputs, buf.Bytes())
	}
	return outputs, ext, nil
}

func (s *Server) canvasBatchExportLongstrip(w http.ResponseWriter, r *http.Request) (any, error) {
	runner := s.xhsBatch()
	b, err := runner.loadDoc(r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	var body struct {
		TopicID string `json:"topicId"`
		Dest    string `json:"dest"`
		Width   int    `json:"width"`
		Gap     int    `json:"gap"`
		Format  string `json:"format"` // jpg (default) | png
		Reveal  bool   `json:"reveal"`
	}
	_ = decode(r, &body)

	targetWidth := body.Width
	if targetWidth <= 0 {
		targetWidth = 1280
	}
	gap := 24
	if body.Gap >= 0 && body.Gap <= 120 && body.Gap != 0 {
		gap = body.Gap
	}

	base := strings.TrimSpace(body.Dest)
	if base == "" {
		base = filepath.Join(settings.Get().WorksDir, "exports")
	}
	novelTitle := ""
	if b.NovelBible != nil {
		novelTitle = b.NovelBible.Title
	}
	batchFolder := sanitizeName(firstNRunes(firstStr(b.Title, novelTitle, b.Persona.Name, "小说漫画推文"), 24))
	if batchFolder == "" {
		batchFolder = "小说漫画推文"
	}
	rootDir := filepath.Join(base, batchFolder+"_"+strings.TrimPrefix(b.ID, "xhsb_"))
	if err := os.MkdirAll(rootDir, 0o755); err != nil {
		return nil, err
	}

	if b.NovelBible != nil {
		if nbBytes, mErr := json.MarshalIndent(b.NovelBible, "", "  "); mErr == nil {
			_ = os.WriteFile(filepath.Join(rootDir, "设定圣经.json"), nbBytes, 0o644)
		}
	}

	wantTopic := strings.TrimSpace(body.TopicID)
	var writtenFiles []string
	exportedEpisodes := 0

	for idx, it := range b.Items {
		if wantTopic != "" && it.ID != wantTopic {
			continue
		}
		resolved := runner.resolveTopicSlideImages(it)
		var paths []string
		for _, im := range resolved {
			if im != nil && im.Status == "done" && strings.TrimSpace(im.Path) != "" {
				paths = append(paths, im.Path)
			}
		}
		if len(paths) == 0 {
			continue
		}
		segments, ext, sErr := stitchVerticalLongStrip(paths, targetWidth, gap, body.Format)
		if sErr != nil {
			continue
		}
		subName := sanitizeName(firstNRunes(firstStr(it.Topic, fmt.Sprintf("第%02d集", idx+1)), 22))
		if subName == "" {
			subName = fmt.Sprintf("第%02d集", idx+1)
		}
		subDir := filepath.Join(rootDir, fmt.Sprintf("%02d_%s", idx+1, subName))
		if err := os.MkdirAll(subDir, 0o755); err != nil {
			return nil, err
		}
		for segIdx, data := range segments {
			fileName := fmt.Sprintf("条漫长图_%s%s", subName, ext)
			if len(segments) > 1 {
				fileName = fmt.Sprintf("条漫长图_%s_P%d%s", subName, segIdx+1, ext)
			}
			outPath := filepath.Join(subDir, fileName)
			if err := os.WriteFile(outPath, data, 0o644); err != nil {
				return nil, err
			}
			writtenFiles = append(writtenFiles, outPath)
		}
		if it.CopyResult != nil {
			var copyBuf strings.Builder
			if it.CopyResult.ActiveTitle != "" {
				copyBuf.WriteString(it.CopyResult.ActiveTitle + "\n\n")
			}
			if it.CopyResult.Content != "" {
				copyBuf.WriteString(it.CopyResult.Content + "\n")
			}
			if len(it.CopyResult.Tags) > 0 {
				copyBuf.WriteString("\n#" + strings.Join(it.CopyResult.Tags, " #") + "\n")
			}
			_ = os.WriteFile(filepath.Join(subDir, "推文文案.txt"), []byte(copyBuf.String()), 0o644)
		}
		exportedEpisodes++
	}

	if len(writtenFiles) == 0 {
		return nil, bad("当前没有已完成出图的分镜可供导出条漫长图")
	}
	if body.Reveal && s.Host != nil {
		_ = s.Host.OpenPath(rootDir)
	}
	return map[string]any{
		"ok":    true,
		"dir":   rootDir,
		"count": exportedEpisodes,
		"files": writtenFiles,
	}, nil
}

type novelAnalyzeEpisodeParsed struct {
	Topic         string `json:"topic"`
	Title         string `json:"title"`
	Angle         string `json:"angle"`
	OpeningHook   string `json:"openingHook"`
	SourceExcerpt string `json:"sourceExcerpt"`
	Payoff        string `json:"payoff"`
	Cliffhanger   string `json:"cliffhanger"`
	Suspense      string `json:"suspense"`
	ImageCount    int    `json:"imageCount"`
}

type novelAnalyzeParsed struct {
	StoryCore    string                      `json:"storyCore"`
	PacingReason string                      `json:"pacingReason"`
	Bible        NovelBible                  `json:"bible"`
	Episodes     []novelAnalyzeEpisodeParsed `json:"episodes"`
}

// parseNovelAnalyzeResponse parses LLM output from /api/canvas/novel/analyze defensively so
// minor LLM type drifts (e.g. revealedAtSegment="" or "12", aliases as single string,
// imageCount as string, or trailing commentary after '}') never crash chapter analysis (#396).
// pruneUnfeaturedEphemeralCharacters removes ephemeral background characters newly
// extracted during analysis when neither their name nor aliases appear anywhere in
// the generated episode outlines (e.g. a sleeping relative mentioned once in narration) (#403).
func pruneUnfeaturedEphemeralCharacters(bible *NovelBible, preVault *NovelBible, episodesCorpus string) *NovelBible {
	if bible == nil || len(bible.Characters) == 0 || strings.TrimSpace(episodesCorpus) == "" {
		return bible
	}
	establishedNonEphemeral := map[string]bool{}
	if preVault != nil {
		for _, vc := range preVault.Characters {
			if NormalizeNovelAssetScope(vc.Scope, "arc") == "ephemeral" {
				continue
			}
			if k := strings.ToLower(strings.TrimSpace(vc.Name)); k != "" {
				establishedNonEphemeral[k] = true
			}
			for _, al := range vc.Aliases {
				if k := strings.ToLower(strings.TrimSpace(al)); k != "" {
					establishedNonEphemeral[k] = true
				}
			}
		}
	}
	lowerEp := strings.ToLower(episodesCorpus)
	kept := make([]NovelCharacter, 0, len(bible.Characters))
	for _, ch := range bible.Characters {
		if NormalizeNovelAssetScope(ch.Scope, "arc") != "ephemeral" {
			kept = append(kept, ch)
			continue
		}
		if establishedNonEphemeral[strings.ToLower(strings.TrimSpace(ch.Name))] {
			kept = append(kept, ch)
			continue
		}
		featured := false
		if nm := strings.ToLower(strings.TrimSpace(ch.Name)); nm != "" && strings.Contains(lowerEp, nm) {
			featured = true
		}
		if !featured {
			for _, al := range ch.Aliases {
				if a := strings.ToLower(strings.TrimSpace(al)); a != "" && strings.Contains(lowerEp, a) {
					featured = true
					break
				}
			}
		}
		if featured {
			kept = append(kept, ch)
		}
	}
	if len(kept) == 0 {
		return bible
	}
	cp := *bible
	cp.Characters = kept
	return &cp
}

func parseNovelAnalyzeResponse(raw string) (novelAnalyzeParsed, error) {
	cand := strings.TrimSpace(extractJSON(raw))
	if cand == "" {
		cand = strings.TrimSpace(stripJSONCandidate(raw))
	}
	if cand == "" {
		return novelAnalyzeParsed{}, errors.New("未检测到 JSON 对象")
	}

	var direct novelAnalyzeParsed
	if err := json.Unmarshal([]byte(cand), &direct); err == nil {
		if len(direct.Episodes) > 0 || len(direct.Bible.Characters) > 0 || len(direct.Bible.Props) > 0 || len(direct.Bible.Scenes) > 0 {
			return direct, nil
		}
	}

	var top map[string]any
	if err := json.Unmarshal([]byte(cand), &top); err != nil {
		return novelAnalyzeParsed{}, errors.New("AI 返回的拆集 JSON 数据不完整（可能输出被截断），请重试")
	}
	if inner, ok := top["data"].(map[string]any); ok && len(inner) > 0 {
		top = inner
	} else if inner, ok := top["result"].(map[string]any); ok && len(inner) > 0 {
		top = inner
	}
	// Reject severely truncated stubs that only emitted storyCore without bible or episodes (#401).
	_, hasBible := top["bible"].(map[string]any)
	rawEpsCheck, _ := top["episodes"].([]any)
	if !hasBible && len(rawEpsCheck) == 0 {
		return novelAnalyzeParsed{}, errors.New("返回 JSON 缺少 bible 与 episodes（可能输出被截断）")
	}

	toStrSlice := func(v any) []string {
		switch x := v.(type) {
		case string:
			if s := strings.TrimSpace(x); s != "" {
				return []string{s}
			}
		case []any:
			var out []string
			for _, it := range x {
				if s := strings.TrimSpace(asString(it)); s != "" {
					out = append(out, s)
				}
			}
			return out
		}
		return nil
	}
	toFlexibleInt := func(v any) (int, bool) {
		switch x := v.(type) {
		case float64:
			return int(x), true
		case int:
			return x, true
		case string:
			s := strings.TrimSpace(x)
			if s == "" || strings.EqualFold(s, "null") || strings.EqualFold(s, "none") {
				return 0, false
			}
			if n, err := strconv.Atoi(s); err == nil {
				return n, true
			}
			// Extract first integer token (e.g. "第12章" or "8张")
			var digits strings.Builder
			for _, r := range s {
				if r >= '0' && r <= '9' {
					digits.WriteRune(r)
				} else if digits.Len() > 0 {
					break
				}
			}
			if digits.Len() > 0 {
				if n, err := strconv.Atoi(digits.String()); err == nil {
					return n, true
				}
			}
		}
		return 0, false
	}

	out := novelAnalyzeParsed{
		StoryCore:    strings.TrimSpace(asString(top["storyCore"])),
		PacingReason: strings.TrimSpace(asString(top["pacingReason"])),
	}

	if bm, ok := top["bible"].(map[string]any); ok {
		out.Bible = NovelBible{
			ID:           strings.TrimSpace(asString(bm["id"])),
			Title:        strings.TrimSpace(asString(bm["title"])),
			Genre:        strings.TrimSpace(asString(bm["genre"])),
			EraSpec:      strings.TrimSpace(asString(bm["eraSpec"])),
			WorldSummary: strings.TrimSpace(asString(bm["worldSummary"])),
			Style:        strings.TrimSpace(asString(bm["style"])),
			NarrativePOV: strings.TrimSpace(asString(bm["narrativePov"])),
		}
		if rawChars, ok := bm["characters"].([]any); ok {
			for _, rc := range rawChars {
				cm, ok := rc.(map[string]any)
				if !ok {
					continue
				}
				ch := NovelCharacter{
					ID:           strings.TrimSpace(asString(cm["id"])),
					Name:         strings.TrimSpace(asString(cm["name"])),
					Aliases:      toStrSlice(cm["aliases"]),
					RoleTag:      strings.TrimSpace(asString(cm["roleTag"])),
					Scope:        strings.TrimSpace(asString(cm["scope"])),
					VoiceID:      strings.TrimSpace(asString(cm["voiceId"])),
					VoicePrompt:  strings.TrimSpace(asString(cm["voicePrompt"])),
					AuditionLine: strings.TrimSpace(asString(cm["auditionLine"])),
					BaseFeatures: strings.TrimSpace(asString(cm["baseFeatures"])),
					ActiveLookID: strings.TrimSpace(asString(cm["activeLookId"])),
					Appearance:   strings.TrimSpace(asString(cm["appearance"])),
					Wardrobe:     strings.TrimSpace(asString(cm["wardrobe"])),
				}
				if rawLooks, ok := cm["looks"].([]any); ok {
					for _, rl := range rawLooks {
						if lm, ok := rl.(map[string]any); ok {
							ch.Looks = append(ch.Looks, NovelCharacterLook{
								ID:           strings.TrimSpace(asString(lm["id"])),
								Label:        strings.TrimSpace(asString(lm["label"])),
								PeriodTag:    strings.TrimSpace(asString(lm["periodTag"])),
								Appearance:   strings.TrimSpace(asString(lm["appearance"])),
								VoiceID:      strings.TrimSpace(asString(lm["voiceId"])),
								VoicePrompt:  strings.TrimSpace(asString(lm["voicePrompt"])),
								AuditionLine: strings.TrimSpace(asString(lm["auditionLine"])),
							})
						}
					}
				}
				if ch.Name != "" || ch.Appearance != "" {
					out.Bible.Characters = append(out.Bible.Characters, ch)
				}
			}
		}
		if rawProps, ok := bm["props"].([]any); ok {
			for _, rp := range rawProps {
				pm, ok := rp.(map[string]any)
				if !ok {
					continue
				}
				pr := NovelProp{
					ID:          strings.TrimSpace(asString(pm["id"])),
					Name:        strings.TrimSpace(asString(pm["name"])),
					Aliases:     toStrSlice(pm["aliases"]),
					Inscription: strings.TrimSpace(asString(pm["inscription"])),
					Scope:       strings.TrimSpace(asString(pm["scope"])),
					Description: strings.TrimSpace(asString(pm["description"])),
				}
				if n, ok := toFlexibleInt(pm["revealedAtSegment"]); ok && n >= 0 {
					v := n
					pr.RevealedAtSegment = &v
				}
				if pr.Name != "" || pr.Description != "" {
					out.Bible.Props = append(out.Bible.Props, pr)
				}
			}
		}
		if rawScenes, ok := bm["scenes"].([]any); ok {
			for _, rs := range rawScenes {
				sm, ok := rs.(map[string]any)
				if !ok {
					continue
				}
				sc := NovelScene{
					ID:              strings.TrimSpace(asString(sm["id"])),
					Name:            strings.TrimSpace(asString(sm["name"])),
					Scope:           strings.TrimSpace(asString(sm["scope"])),
					ActiveVariantID: strings.TrimSpace(asString(sm["activeVariantId"])),
					Description:     strings.TrimSpace(asString(sm["description"])),
				}
				if rawVars, ok := sm["variants"].([]any); ok {
					for _, rv := range rawVars {
						if vm, ok := rv.(map[string]any); ok {
							sc.Variants = append(sc.Variants, NovelSceneVariant{
								ID:          strings.TrimSpace(asString(vm["id"])),
								Label:       strings.TrimSpace(asString(vm["label"])),
								Description: strings.TrimSpace(asString(vm["description"])),
							})
						}
					}
				}
				if sc.Name != "" || sc.Description != "" {
					out.Bible.Scenes = append(out.Bible.Scenes, sc)
				}
			}
		}
	}

	if rawEps, ok := top["episodes"].([]any); ok {
		for _, re := range rawEps {
			em, ok := re.(map[string]any)
			if !ok {
				continue
			}
			ep := novelAnalyzeEpisodeParsed{
				Topic:         strings.TrimSpace(asString(em["topic"])),
				Title:         strings.TrimSpace(asString(em["title"])),
				Angle:         strings.TrimSpace(asString(em["angle"])),
				OpeningHook:   strings.TrimSpace(asString(em["openingHook"])),
				SourceExcerpt: strings.TrimSpace(asString(em["sourceExcerpt"])),
				Payoff:        strings.TrimSpace(asString(em["payoff"])),
				Cliffhanger:   strings.TrimSpace(asString(em["cliffhanger"])),
				Suspense:      strings.TrimSpace(asString(em["suspense"])),
			}
			if n, ok := toFlexibleInt(em["imageCount"]); ok {
				ep.ImageCount = n
			}
			if ep.Topic != "" || ep.Title != "" || ep.SourceExcerpt != "" {
				out.Episodes = append(out.Episodes, ep)
			}
		}
	}

	if len(out.Episodes) == 0 && len(out.Bible.Characters) == 0 && len(out.Bible.Props) == 0 && len(out.Bible.Scenes) == 0 && out.StoryCore == "" {
		return novelAnalyzeParsed{}, errors.New("JSON 缺少 bible 与 episodes 字段")
	}
	return out, nil
}
