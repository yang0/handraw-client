package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/yang0/handraw-client/internal/providers"
)

type novelArtBibleReq struct {
	Dir      string `json:"dir"`
	ModelRef string `json:"modelRef,omitempty"`
	Hint     string `json:"hint,omitempty"`
}

var (
	artBibleLocksMu sync.Mutex
	artBibleLocks   = map[string]*sync.Mutex{}
)

func getArtBibleProjectLock(projAbs string) *sync.Mutex {
	key := strings.ToLower(strings.TrimSpace(projAbs))
	artBibleLocksMu.Lock()
	defer artBibleLocksMu.Unlock()
	mu, ok := artBibleLocks[key]
	if !ok {
		mu = &sync.Mutex{}
		artBibleLocks[key] = mu
	}
	return mu
}

// ensureNovelArtBible silently generates a unified Art Bible once per project when eraSpec or
// worldSetting is still empty. Protected by a per-project lock so concurrent rewrite/scan workers
// execute it at most once and never overwrite user edits (#736).
func (s *Server) ensureNovelArtBible(ctx context.Context, projAbs, modelRef string) *NovelStudioManifest {
	if strings.TrimSpace(projAbs) == "" {
		return nil
	}
	m, _ := loadNovelStudioManifest(projAbs)
	if m == nil {
		return nil
	}
	if strings.TrimSpace(m.EraSpec) != "" && strings.TrimSpace(m.WorldSetting) != "" {
		return m
	}
	mu := getArtBibleProjectLock(projAbs)
	mu.Lock()
	defer mu.Unlock()
	// Re-check after acquiring lock in case another goroutine just populated it.
	m, _ = loadNovelStudioManifest(projAbs)
	if m == nil || (strings.TrimSpace(m.EraSpec) != "" && strings.TrimSpace(m.WorldSetting) != "") {
		return m
	}
	updated, _, err := s.generateNovelArtBible(ctx, projAbs, modelRef, "")
	if err != nil || updated == nil {
		return m
	}
	return updated
}

func (s *Server) generateNovelArtBible(ctx context.Context, projAbs, modelRef, hint string) (*NovelStudioManifest, int, error) {
	m, err := loadNovelStudioManifest(projAbs)
	if err != nil || m == nil {
		return nil, 0, notFound("未找到小说项目配置")
	}

	vols, _, _ := buildNovelStudioTree(projAbs, m.ActiveAdaptation)
	var flat []NovelStudioChapterNode
	for _, v := range vols {
		flat = append(flat, v.Chapters...)
	}
	var picked []NovelStudioChapterNode
	pickedSet := map[string]bool{}
	addIdx := func(idx int) {
		if idx < 0 || idx >= len(flat) || pickedSet[flat[idx].Key] {
			return
		}
		pickedSet[flat[idx].Key] = true
		picked = append(picked, flat[idx])
	}
	for i := 0; i < 3 && i < len(flat); i++ {
		addIdx(i)
	}
	if len(flat) > 5 {
		addIdx(len(flat) / 3)
		addIdx((len(flat) * 2) / 3)
	} else {
		for i := 3; i < len(flat); i++ {
			addIdx(i)
		}
	}

	var sampleBuf strings.Builder
	for _, ch := range picked {
		t, body, _, _, _, rErr := readOriginalChapterText(projAbs, ch.Key)
		if rErr != nil || strings.TrimSpace(body) == "" {
			continue
		}
		fmt.Fprintf(&sampleBuf, "=== %s ===\n%s\n\n", firstStr(t, ch.Title, ch.Key), firstNRunes(strings.TrimSpace(body), 1600))
	}

	sys := `你是资深漫剧与动画项目的【总美术总监（Art Director）】。请根据作品名、已有设定与代表性章节样本，为整本书制定一套克制、高级、可落地的【全书美术圣经】。
输出要求：
1. genre：精准题材标签（如「古代宫廷权谋」「东方修仙」「现代都市」等，4–10 字）。
2. eraSpec：45–90 字的具象时代与服制/建筑/器物材质基准，必须明确古今边界与时代禁区（如禁现代拉链/电子产品）。
3. worldSetting：120–220 字的全书统一美术圣经，必须包含四要素：
   - 【主辅色板比例】（明确主色/辅色/点缀色，例如 60/30/10 或素雅冷调 85% 统一色系）；
   - 【核心材质库】（如哑光生丝、粗麻、风化青砖、玄铁、旧木等对比）；
   - 【阶层/阵营繁简规范】（谁素雅、谁厚重、谁精致，避免全书角色千篇一律）；
   - 【视觉禁忌清单】（如严格尊重原作「素色/破败/朴素」基调，严禁滥用大红暗金珠串等违和元素）。
只输出严格 JSON（不要 Markdown 代码块）：
{"genre":"...","eraSpec":"...","worldSetting":"..."}`

	var userBuf strings.Builder
	fmt.Fprintf(&userBuf, "【作品名】《%s》\n", firstStr(m.Title, "未命名作品"))
	if strings.TrimSpace(m.Genre) != "" {
		fmt.Fprintf(&userBuf, "【当前题材】%s\n", strings.TrimSpace(m.Genre))
	}
	if strings.TrimSpace(m.EraSpec) != "" {
		fmt.Fprintf(&userBuf, "【已有时代基准（可优化）】%s\n", strings.TrimSpace(m.EraSpec))
	}
	if strings.TrimSpace(m.WorldSetting) != "" {
		fmt.Fprintf(&userBuf, "【已有世界观（可升级为美术圣经）】%s\n", strings.TrimSpace(m.WorldSetting))
	}
	if strings.TrimSpace(hint) != "" {
		fmt.Fprintf(&userBuf, "【用户美术偏好（高优先级）】%s\n", strings.TrimSpace(hint))
	}
	if sampleBuf.Len() > 0 {
		fmt.Fprintf(&userBuf, "\n【代表性章节样本（共 %d 章）】\n%s", len(picked), sampleBuf.String())
	}

	callCtx, cancel := context.WithTimeout(ctx, 80*time.Second)
	defer cancel()
	res, err := s.executeHostChatWithJSONFallback(callCtx, hostChatRequest{
		ModelRef:   strings.TrimSpace(modelRef),
		Scene:      "canvas",
		Capability: "text",
		System:     sys,
		Messages:   []providers.ChatMessage{{Role: "user", Content: userBuf.String()}},
		JSONMode:   true,
		MaxTokens:  1600,
	})
	if err != nil {
		return nil, 0, err
	}
	var out struct {
		Genre        string `json:"genre"`
		EraSpec      string `json:"eraSpec"`
		WorldSetting string `json:"worldSetting"`
	}
	if uErr := json.Unmarshal([]byte(extractJSONObject(asString(res["text"]))), &out); uErr != nil {
		return nil, 0, fmt.Errorf("美术圣经解析失败，请重试")
	}
	genre := firstStr(strings.TrimSpace(out.Genre), m.Genre)
	eraSpec := firstStr(strings.TrimSpace(out.EraSpec), m.EraSpec)
	worldSetting := firstStr(strings.TrimSpace(out.WorldSetting), m.WorldSetting)
	if eraSpec == "" && worldSetting == "" {
		return nil, 0, fmt.Errorf("模型未返回有效美术圣经，请重试")
	}

	m.Genre = genre
	m.EraSpec = eraSpec
	m.WorldSetting = worldSetting
	if err := saveNovelStudioManifest(projAbs, m); err != nil {
		return nil, 0, err
	}

	// Keep linked AssetKit immediately synchronized so rewrite, design & rescan share one bible.
	if kitID := strings.TrimSpace(m.AssetKitID); kitID != "" {
		s.EnsureAssetKitsMigrated()
		s.assetKitMu.Lock()
		if kit, kErr := s.loadAssetKitDocUnlocked(kitID); kErr == nil && kit != nil {
			kit.Genre = genre
			kit.EraSpec = eraSpec
			kit.Summary = worldSetting
			kit.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
			_, _ = s.saveAssetKitDocUnlocked(kit)
		}
		s.assetKitMu.Unlock()
	}
	return m, len(picked), nil
}

// novelStudioGenerateArtBible exposes optional manual refresh of the Art Bible (#736).
func (s *Server) novelStudioGenerateArtBible(_ http.ResponseWriter, r *http.Request) (any, error) {
	var req novelArtBibleReq
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	projAbs, err := s.activeNovelProjectDir(req.Dir)
	if err != nil {
		return nil, err
	}
	m, sampled, err := s.generateNovelArtBible(r.Context(), projAbs, req.ModelRef, req.Hint)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"ok":           true,
		"genre":        m.Genre,
		"eraSpec":      m.EraSpec,
		"worldSetting": m.WorldSetting,
		"sampledCount": sampled,
	}, nil
}

type scriptVisualLine struct {
	LineIdx int    `json:"idx"`
	Kind    string `json:"kind"` // 人物 | 场景 | 画面
	Prefix  string `json:"-"`
	Text    string `json:"text"`
}

func extractScriptVisualLines(body string) ([]string, []scriptVisualLine) {
	lines := strings.Split(body, "\n")
	format := detectNovelScriptFormat(body)
	if format == ScriptFormatProse {
		return lines, nil
	}
	var items []scriptVisualLine
	inCastBlock := false
	for i, ln := range lines {
		trimmed := strings.TrimSpace(ln)
		if trimmed == "---HANDOFF---" {
			break
		}
		if trimmed == "" || strings.HasPrefix(trimmed, "## ") || strings.HasPrefix(trimmed, "# ") || strings.HasPrefix(trimmed, "[") || strings.HasPrefix(trimmed, "【") || strings.HasPrefix(trimmed, "△") || strings.HasPrefix(trimmed, "▲") || scriptTriangleScene.MatchString(trimmed) {
			inCastBlock = false
		}
		if trimmed == "人物：" || trimmed == "人物:" {
			inCastBlock = true
			continue
		}
		if strings.HasPrefix(trimmed, "人物：") || strings.HasPrefix(trimmed, "人物:") {
			inCastBlock = false
			continue
		}
		if strings.HasPrefix(trimmed, "场景：") {
			inCastBlock = false
			rest := strings.TrimSpace(strings.TrimPrefix(trimmed, "场景："))
			if rest != "" {
				items = append(items, scriptVisualLine{LineIdx: i, Kind: "场景", Prefix: "场景：", Text: rest})
			}
			continue
		}
		if strings.HasPrefix(trimmed, "[场景]") {
			inCastBlock = false
			rest := strings.TrimSpace(strings.TrimPrefix(trimmed, "[场景]"))
			if rest != "" {
				items = append(items, scriptVisualLine{LineIdx: i, Kind: "场景", Prefix: "[场景]", Text: rest})
			}
			continue
		}
		if strings.HasPrefix(trimmed, "[画面]") {
			inCastBlock = false
			rest := strings.TrimSpace(strings.TrimPrefix(trimmed, "[画面]"))
			if rest != "" {
				items = append(items, scriptVisualLine{LineIdx: i, Kind: "画面", Prefix: "[画面]", Text: rest})
			}
			continue
		}
		if format == ScriptFormatTriangle {
			if strings.HasPrefix(trimmed, "△") {
				rest := strings.TrimSpace(strings.TrimPrefix(trimmed, "△"))
				if rest != "" {
					items = append(items, scriptVisualLine{LineIdx: i, Kind: "场景", Prefix: "△", Text: rest})
				}
				continue
			}
			if strings.HasPrefix(trimmed, "▲") {
				rest := strings.TrimSpace(strings.TrimPrefix(trimmed, "▲"))
				if rest != "" {
					items = append(items, scriptVisualLine{LineIdx: i, Kind: "画面", Prefix: "▲", Text: rest})
				}
				continue
			}
		}
		if inCastBlock && trimmed != "" {
			items = append(items, scriptVisualLine{LineIdx: i, Kind: "人物", Prefix: "", Text: trimmed})
			continue
		}
		if format == ScriptFormatMD && trimmed != "" {
			if strings.HasPrefix(trimmed, "#") || scriptMDTag.MatchString(trimmed) || scriptCue.MatchString(trimmed) {
				continue
			}
			if _, _, _, ok := parseScriptSpeakerPrefix(trimmed, 0); ok {
				continue
			}
			items = append(items, scriptVisualLine{LineIdx: i, Kind: "画面", Prefix: "", Text: trimmed})
		}
	}
	return lines, items
}

func applyScriptVisualUpdates(lines []string, orig []scriptVisualLine, updates map[int]string) string {
	for _, it := range orig {
		next := strings.TrimSpace(updates[it.LineIdx])
		if next == "" {
			continue
		}
		if it.Prefix != "" {
			next = strings.TrimSpace(strings.TrimPrefix(next, it.Prefix))
		}
		next = strings.ReplaceAll(next, "\n", " ")
		if next == "" {
			continue
		}
		if it.Prefix == "" {
			lines[it.LineIdx] = next
		} else if strings.HasSuffix(it.Prefix, "：") {
			lines[it.LineIdx] = it.Prefix + next
		} else {
			lines[it.LineIdx] = it.Prefix + " " + next
		}
	}
	return strings.Join(lines, "\n")
}

// polishScriptVisualsWithArtDirector runs a silent, automatic Art Director pass directly during
// chapter rewriting, upgrading ONLY the per-scene `人物：` casting lines, `场景：` / `[场景]`,
// and `[画面]` lines while leaving [旁白], [SFX], [VO], scene headings, and all dialogue untouched (#736).
// Returns (updatedBody, updatedLineCount).
func (s *Server) polishScriptVisualsWithArtDirector(ctx context.Context, modelRef string, manifest *NovelStudioManifest, kitChars []NovelCharacter, origText, bodyOut string) (string, int) {
	lines, items := extractScriptVisualLines(bodyOut)
	if len(items) == 0 {
		return bodyOut, 0
	}
	if len(items) > 60 {
		items = items[:60]
	}

	payloadBytes, err := json.Marshal(items)
	if err != nil {
		return bodyOut, 0
	}
	sys := `你是电影级漫剧与动画的【总美术指导（Art Director）】。请在不改动剧情因果、人物关系与场次顺序的前提下，对改写稿中的每一条「人物」「场景」「画面」做**肉眼可见的概念美术级升级**。

必须遵守的结构分工（极其重要）：
1. **kind="人物"（本场人物造型唯一定义处）**：
   - 保持每行格式：角色名（具体造型描述）；若原括号里标注了「我」，保留在开头，如 安妤（我；具体造型描述）。
   - **把所有角色造型辨识度都拉满（拒绝扁平模板词！）**：写清「年龄体态 + 面部五官与发饰 + 服饰剪裁廓形 + 面料肌理 + 主辅点缀色比例 + 唯一记忆点」（55–95 字）。
   - **绝对忠实原文色调与繁简**：原文写「素色/朴素/粗布/旧衣/简装」，严禁升档为金纹、朱红撞色、凤冠珠串或华贵锦缎！高级感来自剪裁、材质对比与色阶层次。
   - **修正逻辑穿帮**：如「已卸甲换上常服」则不要自相矛盾写常服带旧血痕；发带与头盔不要冲突。
2. **kind="场景"（本场环境与光影底座）**：
   - **不要重复写任何人物的服装或造型描述！**（本场造型已在上方 人物： 块统一定义，一个场景里造型不会变。）
   - 写清环境格局、主光源方向与冷暖色温、空气/材质质感与关键固定陈设/初始站位（65–115 字）。
3. **kind="画面"（本场切镜动作）**：
   - **不要重复写任何人物的服装或造型描述！**（除非剧情恰好发生拿取/掉落/染血等即时道具或状态变化，否则绝不重复抄衣服颜色与发饰。）
   - **严禁写景别与镜头术语**（禁止出现 远景 / 全景 / 中景 / 近景 / 特写 / 俯拍 / 仰拍 / 广角 / 长焦 / 推镜头 / 拉镜头 等词）。
   - 用**动作主语全名**（禁用他/她/对方）写清可见动作过程、表情神态、站位互动与光影/物件变化（45–80 字）。
4. 严格原样保留每条的 idx，一条都不能漏。
只输出严格 JSON（不要 Markdown 代码块）：
{"items":[{"idx":0,"text":"升级后的纯文本（场景/画面不要重复带前缀，人物保留 角色名（...） 格式）"}]}`

	var userBuf strings.Builder
	if manifest != nil {
		if strings.TrimSpace(manifest.EraSpec) != "" {
			fmt.Fprintf(&userBuf, "【时代与服制基准】%s\n", strings.TrimSpace(manifest.EraSpec))
		}
		if strings.TrimSpace(manifest.WorldSetting) != "" {
			fmt.Fprintf(&userBuf, "【全书美术圣经】%s\n", strings.TrimSpace(manifest.WorldSetting))
		}
	}
	if roster := buildCastRosterPromptForText(kitChars, origText); roster != "" {
		userBuf.WriteString("\n" + roster + "\n")
	}
	if strings.TrimSpace(origText) != "" {
		fmt.Fprintf(&userBuf, "\n【原作参考（核对服饰色调、年龄与关键物件忠实度）】\n%s\n", firstNRunes(strings.TrimSpace(origText), 2000))
	}
	fmt.Fprintf(&userBuf, "\n【待美术指导升级的 [场景] / [画面] 列表（共 %d 条）】\n%s", len(items), string(payloadBytes))

	callCtx, cancel := context.WithTimeout(ctx, 85*time.Second)
	defer cancel()
	// Use the same "article" scene as the rewrite so the user's selected/configured model always works.
	res, err := s.executeHostChatWithJSONFallback(callCtx, hostChatRequest{
		ModelRef:   strings.TrimSpace(modelRef),
		Scene:      "article",
		Capability: "text",
		System:     sys,
		Messages:   []providers.ChatMessage{{Role: "user", Content: userBuf.String()}},
		JSONMode:   true,
		MaxTokens:  6144,
	})
	if err != nil || res == nil {
		slog.Warn("art_director_polish_failed", "err", err, "lines", len(items))
		return bodyOut, 0
	}
	raw := asString(res["text"])
	var parsed struct {
		Items []struct {
			Idx  int    `json:"idx"`
			Text string `json:"text"`
		} `json:"items"`
	}
	if uErr := json.Unmarshal([]byte(extractJSONObject(raw)), &parsed); uErr != nil || len(parsed.Items) == 0 {
		slog.Warn("art_director_polish_parse_failed", "err", uErr, "sample", firstNRunes(strings.TrimSpace(raw), 160))
		return bodyOut, 0
	}
	updates := make(map[int]string, len(parsed.Items))
	for _, u := range parsed.Items {
		if strings.TrimSpace(u.Text) != "" {
			updates[u.Idx] = u.Text
		}
	}
	if len(updates) == 0 {
		return bodyOut, 0
	}
	return applyScriptVisualUpdates(lines, items, updates), len(updates)
}
