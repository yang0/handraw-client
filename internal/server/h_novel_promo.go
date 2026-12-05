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
	"strings"
	"time"

	xdraw "golang.org/x/image/draw"

	"github.com/yang0/handraw-client/internal/providers"
	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/store"
)

var reNovelChapterHeading = regexp.MustCompile(`(?m)^\s*(?:第[一二三四五六七八九十百千万零〇0-9]+[章节回集卷幕]|Chapter\s+\d+|【第.+?】).*$`)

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
		if docs, err := s.DB.ListDocs(novelBibleDocKind, false); err == nil {
			for _, doc := range docs {
				var nb NovelBible
				if json.Unmarshal(doc.Data, &nb) != nil {
					continue
				}
				norm := NormalizeNovelBible(&nb)
				if norm == nil {
					continue
				}
				norm.ID = doc.ID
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
	rawID := strings.TrimSpace(norm.ID)
	if rawID == "" || strings.HasPrefix(rawID, "preset_") || rawID == "__custom__" {
		norm.ID = "nb_" + newShortID()
	} else {
		norm.ID = rawID
	}
	raw, err := json.Marshal(norm)
	if err != nil {
		return nil, err
	}
	doc := store.Doc{
		ID:    norm.ID,
		Kind:  novelBibleDocKind,
		Name:  norm.Title,
		Data:  raw,
		Dirty: false,
	}
	if err := s.DB.PutDoc(&doc); err != nil {
		return nil, err
	}
	return map[string]any{"bible": norm}, nil
}

func (s *Server) canvasNovelBibleDelete(w http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" || strings.HasPrefix(id, "preset_") {
		return nil, bad("内置示例设定集不可删除")
	}
	if err := s.DB.DeleteDocHard(novelBibleDocKind, id); err != nil {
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
			if ch.Wardrobe != "" && merged.Characters[idx].Wardrobe == "" {
				merged.Characters[idx].Wardrobe = ch.Wardrobe
			}
			continue
		}
		if len(merged.Characters) < 12 {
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
		if len(merged.Props) < 12 {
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
		if len(merged.Scenes) < 12 {
			sc.ID = fmt.Sprintf("scene_%d", len(merged.Scenes)+1)
			sceneByName[k] = len(merged.Scenes)
			merged.Scenes = append(merged.Scenes, sc)
		}
	}
	return &merged
}

func (s *Server) canvasNovelAnalyze(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		Title             string      `json:"title"`
		Text              string      `json:"text"`
		BookID            string      `json:"bookId"`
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
		Direction         string      `json:"direction"`
		ModelRef          string      `json:"modelRef"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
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
	minRecEp, maxRecEp := 2, 4
	if splitMode == "single" {
		epCount = 1
	} else if epAuto {
		matches := reNovelChapterHeading.FindAllString(rawText, 16)
		switch {
		case runeLen < 2500:
			minRecEp, maxRecEp, epCount = 1, 2, 2
		case runeLen < 6500:
			minRecEp, maxRecEp, epCount = 2, 4, 3
		case runeLen < 14000:
			minRecEp, maxRecEp, epCount = 3, 6, 4
		default:
			minRecEp, maxRecEp, epCount = 4, 8, 6
		}
		if len(matches) >= 2 && len(matches) <= 10 {
			epCount = len(matches)
			if epCount < minRecEp {
				minRecEp = epCount
			}
			if epCount > maxRecEp {
				maxRecEp = epCount
			}
		}
	} else {
		if epCount < 2 {
			epCount = 2
		}
		if epCount > 15 {
			epCount = 15
		}
	}
	defImages := clampBatchImageCount(req.DefaultImageCount, 7)
	pov := NormalizeNovelPOV(req.NarrativePOV)
	sampled := sampleNovelTextForAnalysis(rawText, splitMode, epCount)

	povRule := "第一人称沉浸代入视角（「我」）"
	if pov == "third_person" {
		povRule = "第三人称高张力电影感叙事"
	} else if pov == "dialogue" {
		povRule = "名场面对话冲突驱动 + 短句旁白"
	}

	epTaskDesc := fmt.Sprintf("严格拆解 %d 集爆款漫画推文大纲（episodes）", epCount)
	epModeHint := fmt.Sprintf("固定 %d 集", epCount)
	if splitMode == "single" {
		epTaskDesc = "浓缩为 1 篇高能爆款漫画推文大纲（episodes，严格 1 集）"
		epModeHint = "单篇 1 集"
	} else if epAuto {
		epTaskDesc = fmt.Sprintf("由你根据原文情节密度、反转节点与自然断章位置，AI 自主推荐并拆解最合适的集数（建议 %d~%d 集，绝不硬凑水字数也绝不生硬腰斩高潮），并在 pacingReason 中用一句话简述分集与张数理由", minRecEp, maxRecEp)
		epModeHint = fmt.Sprintf("AI 智能推荐集数（参考范围 %d~%d 集）", minRecEp, maxRecEp)
	}

	imgRuleDesc := fmt.Sprintf("建议配图张数（严格围绕 %d 张设定）", defImages)
	imgModeHint := fmt.Sprintf("每集约 %d 张图", defImages)
	if imgAuto {
		imgRuleDesc = "由你按本集戏份与画面切换密度自主推荐配图张数（5~10 张之间弹性分配：动作/反转密集的高潮集可给 8~10 张，铺垫悬念集给 5~7 张）"
		imgModeHint = "AI 按每集戏份智能推荐张数（5~10 张）"
	}

	sysPrompt := fmt.Sprintf(`你是顶级小说漫画推文总导演与世界观美术设定师，精通把长短篇小说改编成高完读率、强悬念钩子、跨画面角色/道具/场景严格一致的漫画推文。
请从用户提供的小说文本中完成两项核心任务：

【任务一：提取「一致性设定圣经（bible）」】
1. 提取贯穿剧情的核心出场人物（characters，2~6人）、关键信物/道具（props，1~4件）、核心常驻场景（scenes，1~4处）。
2. **极其重要——纯静态视觉锚点原则**：
   - 人物的 appearance 只能写跨分镜恒定不变的外貌与常服特征（年龄感、脸型五官、发型发色、标志性服饰款式与配色、配饰特征，30~70字），**严禁写入单镜头临时动作、受伤流血或剧情事件**！
   - 道具的 description 只能写材质、颜色、具体器型、尺寸与表面纹样细节（20~50字），**严禁出现人物动作**。
   - 场景的 description 只能写时代建筑结构、室内外标志性陈设、主色调与光影天气氛围（25~60字），**严禁写入任何人物**。
3. ID 命名固定规范：人物用 char_1, char_2...；道具用 prop_1, prop_2...；场景用 scene_1, scene_2...。

【任务二：%s】
1. 推文叙事铁律（%s）：绝不平铺直叙写流水账！每集必须具备：
   - topic：极具点击欲的推文悬念钩子主标题（14~28字，突出身份反差/极端处境/反常举动）
   - angle：本集核心爽点或情绪冲突切入点（15~35字）
   - sourceExcerpt：从原文提炼出的本集关键情节脉络与核心台词细纲（120~280字，保留原著名场面台词与细节供下游分镜导演使用）
   - cliffhanger：本集最后一页的断章卡点悬念（15~35字，卡在反转揭晓前一秒，严禁剧透大结局）
   - imageCount：%s

严格只输出一个合法 JSON 对象，不要包含 Markdown 代码块或任何解释：
{
  "pacingReason": "简述为何拆为该集数及每集张数安排（35字内）",
  "bible": {
    "title": "书名或推文代号",
    "genre": "题材类型（如古风仙侠/现代言情/规则怪谈/悬疑推理）",
    "worldSummary": "时代背景、美术基调与整体色彩光影氛围（40字内）",
    "characters": [{"id":"char_1","name":"姓名","roleTag":"女主/男主/反派/配角","appearance":"五官发型与常服静态视觉锚点"}],
    "props": [{"id":"prop_1","name":"道具名","description":"材质颜色造型纹样静态视觉锚点"}],
    "scenes": [{"id":"scene_1","name":"场景名","description":"建筑陈设与光影天气纯环境视觉锚点"}]
  },
  "episodes": [
    {
      "topic": "爆款悬念标题",
      "angle": "核心冲突钩子",
      "sourceExcerpt": "本集原著核心情节与关键对白细纲",
      "cliffhanger": "结尾断章悬念点",
      "imageCount": %d
    }
  ]
}`, epTaskDesc, povRule, imgRuleDesc, defImages)

	var userMsg strings.Builder
	if strings.TrimSpace(req.Title) != "" {
		userMsg.WriteString("【小说标题】" + strings.TrimSpace(req.Title) + "\n")
	}
	userMsg.WriteString(fmt.Sprintf("【拆解模式】%s（%s，%s，原文约 %d 字，视角：%s）\n", splitMode, epModeHint, imgModeHint, runeLen, povRule))
	if dir := strings.TrimSpace(req.Direction); dir != "" {
		userMsg.WriteString("【改编重点/偏好提示】" + dir + "\n")
	}
	if req.IncrementalBible && req.ExistingBible != nil && (len(req.ExistingBible.Characters) > 0 || len(req.ExistingBible.Props) > 0 || len(req.ExistingBible.Scenes) > 0) {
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
	userMsg.WriteString("\n【小说原文内容】\n" + sampled)

	chatRes, err := s.executeHostChatWithJSONFallback(r.Context(), hostChatRequest{
		ModelRef:   strings.TrimSpace(req.ModelRef),
		Scene:      "canvas",
		Capability: "text",
		System:     sysPrompt,
		Messages:   []providers.ChatMessage{{Role: "user", Content: userMsg.String()}},
		JSONMode:   true,
	})
	if err != nil {
		return nil, err
	}
	raw := strings.TrimSpace(asString(chatRes["text"]))
	var parsed struct {
		PacingReason string     `json:"pacingReason"`
		Bible        NovelBible `json:"bible"`
		Episodes     []struct {
			Topic         string `json:"topic"`
			Title         string `json:"title"`
			Angle         string `json:"angle"`
			SourceExcerpt string `json:"sourceExcerpt"`
			Cliffhanger   string `json:"cliffhanger"`
			ImageCount    int    `json:"imageCount"`
		} `json:"episodes"`
	}
	cand := stripJSONCandidate(raw)
	if uErr := json.Unmarshal([]byte(cand), &parsed); uErr != nil {
		return nil, bad("AI 解析小说设定返回格式异常，请重试（" + firstNRunes(raw, 80) + "）")
	}

	if strings.TrimSpace(parsed.Bible.Title) == "" {
		parsed.Bible.Title = firstStr(strings.TrimSpace(req.Title), "小说推文企划")
	}
	parsed.Bible.NarrativePOV = pov
	normBible := NormalizeNovelBible(&parsed.Bible)
	if req.IncrementalBible && req.ExistingBible != nil {
		normBible = mergeIncrementalNovelBible(req.ExistingBible, normBible)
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
		cnt := clampBatchImageCount(ep.ImageCount, defImages)
		if !imgAuto && ep.ImageCount <= 0 {
			cnt = defImages
		}
		imgSum += cnt
		episodes = append(episodes, BatchTopicItem{
			ID:            "tp_" + newShortID(),
			Index:         len(episodes),
			Topic:         tp,
			Angle:         strings.TrimSpace(ep.Angle),
			SourceExcerpt: excerpt,
			Cliffhanger:   strings.TrimSpace(ep.Cliffhanger),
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
	avgImgs := clampBatchImageCount((imgSum+len(episodes)/2)/len(episodes), defImages)
	pacingReason := strings.TrimSpace(parsed.PacingReason)
	if pacingReason == "" && (epAuto || imgAuto) {
		pacingReason = fmt.Sprintf("AI 结合原文约 %d 字的剧情节点，推荐拆为 %d 集、平均每集 %d 张图", runeLen, len(episodes), avgImgs)
	}

	recs := s.recommendArticleStyles(
		r.Context(),
		normBible.Title,
		firstNRunes(rawText, 800),
		normBible.Genre+" "+normBible.WorldSummary,
		nil,
		4,
	)
	recommendedStyle := ""
	if len(recs) > 0 {
		recommendedStyle = recs[0].ID
	}

	return map[string]any{
		"bible":                   normBible,
		"episodes":                episodes,
		"recommendedEpisodeCount": len(episodes),
		"recommendedImageCount":   avgImgs,
		"pacingReason":            pacingReason,
		"recommendedStyle":        recommendedStyle,
		"recommendedStyles":       recs,
		"model":                   chatRes["model"],
	}, nil
}

// ---------- Anchor Asset Sheet Generation (Character / Prop / Empty-Stage Scene) ----------

func (s *Server) canvasNovelAssetImage(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		Kind         string `json:"kind"` // character | prop | scene
		ID           string `json:"id"`
		Name         string `json:"name"`
		RoleTag      string `json:"roleTag"`
		Description  string `json:"description"`
		WorldSummary string `json:"worldSummary"`
		Style        string `json:"style"`
		Layout       string `json:"layout"`
		Ratio        string `json:"ratio"`
		ModelRef     string `json:"modelRef"`
		Resolution   string `json:"resolution"`
		Wait         *bool  `json:"wait"`
		PreviewOnly  bool   `json:"previewOnly"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	kind := strings.ToLower(strings.TrimSpace(req.Kind))
	name := strings.TrimSpace(req.Name)
	desc := strings.TrimSpace(req.Description)
	if name == "" && desc == "" {
		return nil, bad("请先填写资产名称或外观特征描述")
	}

	var (
		theme   string
		layout  string
		ratio   string
		mode    string
		refRole string
		title   string
	)
	worldHint := ""
	if ws := strings.TrimSpace(req.WorldSummary); ws != "" {
		worldHint = "世界观与年代基调：" + firstNRunes(ws, 80) + "。"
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
		theme = fmt.Sprintf("小说关键道具独立美术设定图：「%s」。%s外观材质与造型细节：%s。硬性要求：干净浅色纯背景居中展示该单一道具的清晰结构与材质细节，画面中严禁出现任何人物、手部或多余杂物。",
			firstStr(name, "关键道具"), worldHint, desc)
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
		if p, pErr := s.packWithOnlineOfficial(r.Context(), false); pErr == nil && p != nil && len(p.Layouts) > 0 {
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
		title = "角色定妆 · " + firstStr(name, "主角")
		theme = fmt.Sprintf("角色形象三视图定妆基准卡：「%s」%s。%s外貌五官、发型与标志性常服设定：%s。硬性要求：同一角色的正面、侧面与全身标准定妆设定图，干净浅色背景，面部五官、发型与服饰细节前后高度一致，严禁出现其他无关人物。",
			firstStr(name, "主角"), roleNote, worldHint, desc)
	}

	styleCode := strings.TrimSpace(req.Style)
	if req.PreviewOnly {
		return map[string]any{
			"ok":      true,
			"kind":    kind,
			"id":      req.ID,
			"name":    name,
			"refRole": refRole,
			"title":   title,
			"theme":   theme,
			"style":   styleCode,
			"layout":  layout,
			"ratio":   ratio,
			"mode":    mode,
		}, nil
	}

	genRes, err := s.executeGenerate(r.Context(), generateRequest{
		Mode:            "canvas",
		Title:           firstNRunes(title, 36),
		OriginalRequest: theme,
		ModelRef:        strings.TrimSpace(req.ModelRef),
		Resolution:      firstStr(strings.TrimSpace(req.Resolution), "1k"),
		Confirmed:       true,
		OutputRelDir:    filepath.ToSlash(filepath.Join("工作流", "小说设定圣经")),
		Items: []generateItem{
			{
				Theme:  theme,
				Style:  styleCode,
				Layout: layout,
				Ratio:  ratio,
				Mode:   mode,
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
			"ok":       true,
			"runId":    runObj.ID,
			"imageId":  firstImgID,
			"status":   firstImgStatus,
			"kind":     kind,
			"id":       req.ID,
			"name":     name,
			"refRole":  refRole,
			"title":    title,
			"theme":    theme,
			"style":    styleCode,
			"layout":   layout,
			"ratio":    ratio,
			"mode":     mode,
			"modelRef": runObj.Model,
		}, nil
	}

	waitCtx, cancel := context.WithTimeout(r.Context(), 150*time.Second)
	defer cancel()
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()

	for {
		imgs, _ := s.DB.Images(runObj.ID)
		if len(imgs) > 0 {
			im := imgs[0]
			if im.Status == "done" && strings.TrimSpace(im.Path) != "" {
				refSpec := generateItemRef{
					Path:  im.Path,
					Role:  refRole,
					Label: name,
					Note:  desc,
				}
				return map[string]any{
					"ok":      true,
					"kind":    kind,
					"id":      req.ID,
					"runId":   runObj.ID,
					"imageId": im.ID,
					"path":    im.Path,
					"refSpec": refSpec,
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

	if NormalizeFormatStrategy(formatStrategy) == FormatStrategySingleLayout && isValid(configuredLayout) {
		return strings.ToUpper(strings.TrimSpace(configuredLayout))
	}
	if isValid(rawLayout) {
		return strings.ToUpper(strings.TrimSpace(rawLayout))
	}
	cand := defaultLayoutForNovelVisualKind(visualKind, formatStrategy, configuredLayout, idx, total)
	if isValid(cand) {
		return cand
	}
	if isValid(configuredLayout) {
		return strings.ToUpper(strings.TrimSpace(configuredLayout))
	}
	for _, fallback := range []string{"SC-001", "SB-002", "SC-008", "IG-002"} {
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

func (r *XHSBatchRunner) planNovelPromoSlides(ctx context.Context, b *XHSBatchDoc, idx int) ([]BatchSlidePlan, string, string, error) {
	it := b.Items[idx]
	count := clampBatchImageCount(it.ImageCount, clampBatchImageCount(b.Persona.DefaultImageCount, 7))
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
- 第 1 页（visualKind=cover）选用 SB-004（顶部大格开场）或 SC-001，给出极具悬念张力的封面大标题与开场冲突画面内容；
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
- 中间页交替使用 visualKind=clue_infographic（IG-002 中心主图标注、IG-004 双列证词/势力对比、IG-008 多路径推理步骤、IG-009 时间轴节点复盘、IP-008 角色关系卡）与 visualKind=comic_panel（SB-002 / SB-006 关键案发/冲突现场分镜）；
- 最后一页（visualKind=cliffhanger）选用 SC-014 或 SB-005 抛出细思极恐的未解伏笔。`
	case FormatStrategySingleLayout:
		locked := firstStr(strings.TrimSpace(b.VisualConfig.Layout), "SB-002")
		strategyGuide = fmt.Sprintf(`图型编排策略为「锁定单一图型」：所有页的 layout 统一填 "%s"，按封面钩子 → 冲突递进 → 结尾断章悬念规划每页剧情文案。`, locked)
	default: // hybrid_promo
		strategyGuide = `图型编排策略为「混合爆款推文（漫画分镜 + 社媒卡 + 信息图智能混排）」：
- 第 1 页（role=cover, visualKind=cover）：选用 SC-001 或 SC-008 或 SB-004，写出抓人眼球的爆款推文封面主标题与开场极端处境；
- 第 2 页（张数>=5且有多角色/关键设定时，推荐 visualKind=world_map）：选用 IP-008（IP角色关系卡）或 IG-002（中心主图标注信息图），一图帮读者 3 秒理清核心人物关系/身份反差或关键信物设定；
- 中段核心剧情页：重对手戏与动作冲突页用 visualKind=comic_panel（从 SB-002 四格起承转合、SB-003 大格+小格、SB-006 中央大格爆发、SB-008 Z字阅读、SC-025 漫画型社媒卡中优选）；重情绪暴击、心理独白或名台词页用 visualKind=quote_card（从 SC-005 气泡文字思考IP卡、SC-003 上下双格图文卡、SC-007 引号关键词文字卡中优选）；若有线索反转或规则对比可用 visualKind=clue_infographic（IG-004 / IG-009）；
- 最后一页（role=summary, visualKind=cliffhanger）：选用 SB-005（底部大格收尾）或 SC-014（留白主视觉卡），必须卡在反转揭晓前一秒留悬念（如「未完待续…」），严禁直接写完大结局！`
	}

	var sys strings.Builder
	sys.WriteString("你是顶级小说漫画推文分镜导演。请结合「设定圣经」与「本集原著情节」，规划一套人物/道具/场景前后严格连贯的高完读率推文分镜。\n")
	sys.WriteString(fmt.Sprintf("硬性要求：\n1. 必须严格规划 %d 页分镜。\n", count))
	sys.WriteString("2. " + strategyGuide + "\n")
	sys.WriteString("3. **按镜精准挂载在场资产（极其重要，决定跨画面一致性）**：每页必须从下方「设定圣经资产表」中只挑选**本页画面实际登场**的 characterIds（数组，0~3个ID）、propIds（数组，0~2个ID）与 sceneId（字符串，0~1个ID）。本页未出场的角色绝不要填入 characterIds，以免串场！即使是角色关系信息图（IP-008/IG-002），也要填入相关角色的 characterIds 以锁定头像面容一致。\n")
	sys.WriteString("4. 每页 theme 写出清晰有张力的本页剧情情境、人物对手戏动作与图上对白/旁白短句（不要写生硬的摄影机位参数或画风术语，画风由底层统一注入；图上展示中文精炼有冲击力，避免超长段落堆砌）。\n")
	if len(aiCands) > 0 {
		sys.WriteString("5. 请从下方「可选画风候选列表」中挑选 1 个最契合本小说世界观的 style 编号（整集所有页共用同一画风），并附 15 字内 styleReason。\n")
	}
	sys.WriteString(`严格只输出一个 JSON 对象，不要包含 Markdown 代码块或额外说明：
{"style":"画风编号(如有候选)","styleReason":"选择理由","slides":[{"role":"cover","visualKind":"cover","layout":"SC-001","title":"悬念封面","theme":"小说推文悬念封面：主标题与开场冲突情境","characterIds":["char_1"],"propIds":["prop_1"],"sceneId":"scene_1"}]}`)

	var user strings.Builder
	if bible != nil {
		if bible.Title != "" {
			user.WriteString("【小说标题】《" + bible.Title + "》\n")
		}
		if bible.Genre != "" {
			user.WriteString("【题材类型】" + bible.Genre + "\n")
		}
		if bible.WorldSummary != "" {
			user.WriteString("【世界观基调】" + bible.WorldSummary + "\n")
		}
		user.WriteString(fmt.Sprintf("【叙事视角】%s\n", NormalizeNovelPOV(bible.NarrativePOV)))
		user.WriteString("\n【设定圣经资产表（characterIds / propIds / sceneId 只能引用以下 ID）】\n")
		for _, ch := range bible.Characters {
			user.WriteString(fmt.Sprintf("- 人物 %s：%s（%s）｜外貌：%s\n", ch.ID, ch.Name, firstStr(ch.RoleTag, "角色"), ch.Appearance))
		}
		for _, pr := range bible.Props {
			user.WriteString(fmt.Sprintf("- 道具 %s：%s｜特征：%s\n", pr.ID, pr.Name, pr.Description))
		}
		for _, sc := range bible.Scenes {
			user.WriteString(fmt.Sprintf("- 场景 %s：%s｜环境：%s\n", sc.ID, sc.Name, sc.Description))
		}
		user.WriteString("\n")
	}
	user.WriteString("【本集推文标题】" + it.Topic + "\n")
	if it.Angle != "" {
		user.WriteString("【冲突切入点】" + it.Angle + "\n")
	}
	if it.SourceExcerpt != "" {
		user.WriteString("【本集原著情节与台词细纲】\n" + it.SourceExcerpt + "\n")
	}
	if it.Cliffhanger != "" {
		user.WriteString("【结尾断章卡点】" + it.Cliffhanger + "\n")
	}
	user.WriteString(fmt.Sprintf("【目标配图张数】%d 张（画幅比例 %s）\n", count, firstStr(b.VisualConfig.Ratio, "3:4")))
	if len(aiCands) > 0 {
		user.WriteString("\n【可选画风候选列表（只能从中选 1 个编号）】\n")
		for _, st := range aiCands {
			user.WriteString(fmt.Sprintf("- %s：%s\n", st.Number, firstStr(canvasStyleDisplayName(st), st.Number)))
		}
	}

	chatRes, err := r.s.executeHostChatWithJSONFallback(ctx, hostChatRequest{
		ModelRef:   strings.TrimSpace(b.CopyConfig.ModelRef),
		Scene:      "canvas",
		Capability: "text",
		System:     sys.String(),
		Messages:   []providers.ChatMessage{{Role: "user", Content: user.String()}},
		JSONMode:   true,
	})
	if err != nil {
		return nil, "", "", err
	}
	raw := strings.TrimSpace(asString(chatRes["text"]))
	var parsed struct {
		Style       string           `json:"style"`
		StyleReason string           `json:"styleReason"`
		Slides      []BatchSlidePlan `json:"slides"`
	}
	_ = json.Unmarshal([]byte(stripJSONCandidate(raw)), &parsed)

	var slides []BatchSlidePlan
	for _, sl := range parsed.Slides {
		theme := slideUnifiedTheme(sl)
		if theme == "" {
			theme = strings.TrimSpace(sl.Title)
		}
		if theme == "" {
			continue
		}
		idxNow := len(slides)
		role := strings.TrimSpace(sl.Role)
		if role == "" {
			if idxNow == 0 {
				role = "cover"
			} else if count >= 3 && idxNow == count-1 {
				role = "summary"
			} else {
				role = "body"
			}
		}
		vk := strings.ToLower(strings.TrimSpace(sl.VisualKind))
		rawLayout := resolveSafeNovelLayout(sl.Layout, vk, strategy, b.VisualConfig.Layout, idxNow, count, validLayouts)
		if vk == "" {
			switch {
			case idxNow == 0 || role == "cover":
				vk = "cover"
			case count >= 3 && idxNow == count-1:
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

		cIDs := canonicalizeAssetIDs(sl.CharacterIDs, charLookup, 3)
		pIDs := canonicalizeAssetIDs(sl.PropIDs, propLookup, 2)
		sID := ""
		if oneScene := canonicalizeAssetIDs([]string{sl.SceneID}, sceneLookup, 1); len(oneScene) > 0 {
			sID = oneScene[0]
		}

		useRef := boolPtr(true)
		if sl.UseRef != nil {
			useRef = sl.UseRef
		}
		slides = append(slides, BatchSlidePlan{
			Index:        idxNow,
			Role:         role,
			VisualKind:   vk,
			Title:        firstStr(strings.TrimSpace(sl.Title), fmt.Sprintf("第 %d 幕", idxNow+1)),
			Theme:        theme,
			Layout:       rawLayout,
			CharacterIDs: cIDs,
			PropIDs:      pIDs,
			SceneID:      sID,
			UseRef:       useRef,
			RefReason:    strings.TrimSpace(sl.RefReason),
		})
		if len(slides) >= count {
			break
		}
	}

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
	for len(slides) < count {
		i := len(slides)
		role := "body"
		vk := "comic_panel"
		title := fmt.Sprintf("第 %d 幕", i+1)
		theme := fmt.Sprintf("围绕「%s」推进第 %d 幕核心冲突情节", it.Topic, i)
		if i == 0 {
			role = "cover"
			vk = "cover"
			title = "悬念封面"
			theme = "小说推文悬念封面：" + it.Topic
		} else if count >= 3 && i == count-1 {
			role = "summary"
			vk = "cliffhanger"
			title = "断章悬念"
			theme = firstStr(it.Cliffhanger, fmt.Sprintf("「%s」高潮反转悬念定格，未完待续", it.Topic))
		}
		slides = append(slides, BatchSlidePlan{
			Index:        i,
			Role:         role,
			VisualKind:   vk,
			Title:        title,
			Theme:        theme,
			Layout:       resolveSafeNovelLayout("", vk, strategy, b.VisualConfig.Layout, i, count, validLayouts),
			CharacterIDs: defaultCharIDs,
			SceneID:      defaultSceneID,
			UseRef:       boolPtr(true),
		})
	}

	resolvedStyle := fixedStyle
	resolvedReason := styleReason
	if resolvedStyle == "" && len(aiCands) > 0 {
		aiPick := strings.TrimSpace(parsed.Style)
		for _, st := range aiCands {
			if strings.EqualFold(st.Number, aiPick) {
				resolvedStyle = st.Number
				if strings.TrimSpace(parsed.StyleReason) != "" {
					resolvedReason = strings.TrimSpace(parsed.StyleReason)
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
