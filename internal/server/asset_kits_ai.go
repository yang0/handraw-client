package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/yang0/handraw-client/internal/providers"
)

type assetArchitectCharacter struct {
	TempID       string `json:"tempId"`
	Name         string `json:"name"`
	RoleTag      string `json:"roleTag,omitempty"`
	Appearance   string `json:"appearance"`
	BaseFeatures string `json:"baseFeatures,omitempty"`
	PortraitView string `json:"portraitView,omitempty"` // three_view | four_view | full_body | headshot
	Scope        string `json:"scope,omitempty"`        // core | arc
	TargetCharID string `json:"targetCharId,omitempty"` // non-empty when deriving a new look for an existing character
	LookLabel    string `json:"lookLabel,omitempty"`
	StyleID      string `json:"styleId,omitempty"`
	RefImage     string `json:"refImage,omitempty"`
	Selected     *bool  `json:"selected,omitempty"`
}

type assetArchitectProp struct {
	TempID      string `json:"tempId"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Inscription string `json:"inscription,omitempty"`
	Ratio       string `json:"ratio,omitempty"` // 1:1 | 16:9
	RefImage    string `json:"refImage,omitempty"`
	Selected    *bool  `json:"selected,omitempty"`
}

type assetArchitectScene struct {
	TempID      string `json:"tempId"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Ratio       string `json:"ratio,omitempty"` // 16:9 | 3:4
	RefImage    string `json:"refImage,omitempty"`
	Selected    *bool  `json:"selected,omitempty"`
}

type assetArchitectPrompt struct {
	TempID   string `json:"tempId"`
	Category string `json:"category"` // world | style_note | negative | storyboard | copy
	Title    string `json:"title"`
	Content  string `json:"content"`
	Selected *bool  `json:"selected,omitempty"`
}

type assetArchitectDraft struct {
	Mode            string                    `json:"mode"` // new_kit | append
	KitName         string                    `json:"kitName,omitempty"`
	Summary         string                    `json:"summary,omitempty"`
	EraSpec         string                    `json:"eraSpec,omitempty"`
	Genre           string                    `json:"genre,omitempty"`
	DefaultStyleID  string                    `json:"defaultStyleId,omitempty"`
	SuggestedStyles []string                  `json:"suggestedStyles,omitempty"`
	Persona         *PersonaProfile           `json:"persona,omitempty"`
	Characters      []assetArchitectCharacter `json:"characters"`
	Props           []assetArchitectProp      `json:"props"`
	Scenes          []assetArchitectScene     `json:"scenes"`
	Prompts         []assetArchitectPrompt    `json:"prompts"`
}

type assetArchitectParsed struct {
	Status       string               `json:"status"` // ready | clarify
	Reply        string               `json:"reply"`
	QuickOptions []string             `json:"quickOptions"`
	Draft        *assetArchitectDraft `json:"draft,omitempty"`
}

func normalizeAssetPortraitView(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "four_view", "4view", "四视图":
		return "four_view"
	case "full_body", "fullbody", "全身":
		return "full_body"
	case "headshot", "avatar", "头像":
		return "headshot"
	default:
		return "three_view"
	}
}

func sanitizeAssetArchitectDraft(in *assetArchitectDraft, existingKit *AssetKit) *assetArchitectDraft {
	if in == nil {
		return nil
	}
	out := *in
	if existingKit != nil {
		out.Mode = "append"
		if strings.TrimSpace(out.KitName) == "" {
			out.KitName = existingKit.Name
		}
		if strings.TrimSpace(out.DefaultStyleID) == "" {
			out.DefaultStyleID = existingKit.DefaultStyleID
		}
		if strings.TrimSpace(out.EraSpec) == "" {
			out.EraSpec = existingKit.EraSpec
		}
	} else {
		out.Mode = "new_kit"
		out.KitName = firstStr(strings.TrimSpace(out.KitName), "未命名 IP 资产库")
	}
	out.Summary = strings.TrimSpace(out.Summary)
	out.EraSpec = strings.TrimSpace(out.EraSpec)
	out.Genre = strings.TrimSpace(out.Genre)
	out.DefaultStyleID = strings.TrimSpace(out.DefaultStyleID)

	// Enforce single-character-per-card invariant by auto-splitting multi-character blobs (#654).
	chars := make([]assetArchitectCharacter, 0, len(out.Characters)+2)
	for _, ch := range out.Characters {
		ch.Name = strings.TrimSpace(ch.Name)
		ch.Appearance = strings.TrimSpace(ch.Appearance)
		ch.RoleTag = strings.TrimSpace(ch.RoleTag)
		ch.BaseFeatures = strings.TrimSpace(ch.BaseFeatures)
		ch.TargetCharID = strings.TrimSpace(ch.TargetCharID)
		ch.LookLabel = strings.TrimSpace(ch.LookLabel)
		ch.StyleID = strings.TrimSpace(ch.StyleID)
		ch.RefImage = strings.TrimSpace(ch.RefImage)
		if ch.Name == "" && ch.Appearance == "" {
			continue
		}
		if ch.Selected == nil {
			ch.Selected = boolPtr(true)
		}
		ch.PortraitView = normalizeAssetPortraitView(ch.PortraitView)
		if ch.Scope == "" {
			ch.Scope = "core"
		}
		if ch.TargetCharID == "" {
			if split := parseMultiCharacterCastingNote(ch.Appearance); len(split) >= 2 {
				for idx, part := range split {
					pName := firstStr(strings.TrimSpace(part.Name), fmt.Sprintf("角色%d", len(chars)+1))
					pDesc := firstStr(strings.TrimSpace(part.Desc), ch.Appearance)
					chars = append(chars, assetArchitectCharacter{
						TempID:       fmt.Sprintf("dc_%d_%d", len(chars)+1, idx+1),
						Name:         pName,
						RoleTag:      firstStr(ch.RoleTag, "主角"),
						Appearance:   pDesc,
						PortraitView: "three_view",
						Scope:        "core",
						StyleID:      ch.StyleID,
						RefImage:     ch.RefImage,
						Selected:     boolPtr(*ch.Selected),
					})
				}
				continue
			}
		}
		if ch.Name == "" {
			ch.Name = fmt.Sprintf("角色%d", len(chars)+1)
		}
		if ch.TempID == "" {
			ch.TempID = fmt.Sprintf("dc_%d", len(chars)+1)
		}
		chars = append(chars, ch)
		if len(chars) >= 8 {
			break
		}
	}
	out.Characters = chars

	props := make([]assetArchitectProp, 0, len(out.Props))
	for _, pr := range out.Props {
		pr.Name = strings.TrimSpace(pr.Name)
		pr.Description = strings.TrimSpace(pr.Description)
		pr.Inscription = strings.TrimSpace(pr.Inscription)
		pr.RefImage = strings.TrimSpace(pr.RefImage)
		if pr.Name == "" && pr.Description == "" {
			continue
		}
		if pr.Name == "" {
			pr.Name = fmt.Sprintf("道具%d", len(props)+1)
		}
		if pr.TempID == "" {
			pr.TempID = fmt.Sprintf("dp_%d", len(props)+1)
		}
		if pr.Ratio != "16:9" {
			pr.Ratio = "1:1"
		}
		if pr.Selected == nil {
			pr.Selected = boolPtr(true)
		}
		props = append(props, pr)
		if len(props) >= 8 {
			break
		}
	}
	out.Props = props

	scenes := make([]assetArchitectScene, 0, len(out.Scenes))
	for _, sc := range out.Scenes {
		sc.Name = strings.TrimSpace(sc.Name)
		sc.Description = strings.TrimSpace(sc.Description)
		sc.RefImage = strings.TrimSpace(sc.RefImage)
		if sc.Name == "" && sc.Description == "" {
			continue
		}
		if sc.Name == "" {
			sc.Name = fmt.Sprintf("场景%d", len(scenes)+1)
		}
		if sc.TempID == "" {
			sc.TempID = fmt.Sprintf("ds_%d", len(scenes)+1)
		}
		if sc.Ratio != "3:4" {
			sc.Ratio = "16:9"
		}
		if sc.Selected == nil {
			sc.Selected = boolPtr(true)
		}
		scenes = append(scenes, sc)
		if len(scenes) >= 6 {
			break
		}
	}
	out.Scenes = scenes

	// AI Asset Architect focuses strictly on visual assets (characters/props/scenes);
	// always drop text-only prompt snippets & persona blocks (#859).
	out.Prompts = nil
	out.Persona = nil
	return &out
}

func preserveAssetDraftRefImages(next, prev *assetArchitectDraft) {
	if next == nil || prev == nil {
		return
	}
	normKey := func(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

	charByID, charByName := map[string]string{}, map[string]string{}
	for _, c := range prev.Characters {
		if ref := strings.TrimSpace(c.RefImage); ref != "" {
			if id := strings.TrimSpace(c.TempID); id != "" {
				charByID[id] = ref
			}
			if nm := normKey(c.Name); nm != "" {
				charByName[nm] = ref
			}
		}
	}
	for i := range next.Characters {
		if strings.TrimSpace(next.Characters[i].RefImage) != "" {
			continue
		}
		if ref := charByID[strings.TrimSpace(next.Characters[i].TempID)]; ref != "" {
			next.Characters[i].RefImage = ref
		} else if ref := charByName[normKey(next.Characters[i].Name)]; ref != "" {
			next.Characters[i].RefImage = ref
		}
	}

	propByID, propByName := map[string]string{}, map[string]string{}
	for _, p := range prev.Props {
		if ref := strings.TrimSpace(p.RefImage); ref != "" {
			if id := strings.TrimSpace(p.TempID); id != "" {
				propByID[id] = ref
			}
			if nm := normKey(p.Name); nm != "" {
				propByName[nm] = ref
			}
		}
	}
	for i := range next.Props {
		if strings.TrimSpace(next.Props[i].RefImage) != "" {
			continue
		}
		if ref := propByID[strings.TrimSpace(next.Props[i].TempID)]; ref != "" {
			next.Props[i].RefImage = ref
		} else if ref := propByName[normKey(next.Props[i].Name)]; ref != "" {
			next.Props[i].RefImage = ref
		}
	}

	sceneByID, sceneByName := map[string]string{}, map[string]string{}
	for _, sc := range prev.Scenes {
		if ref := strings.TrimSpace(sc.RefImage); ref != "" {
			if id := strings.TrimSpace(sc.TempID); id != "" {
				sceneByID[id] = ref
			}
			if nm := normKey(sc.Name); nm != "" {
				sceneByName[nm] = ref
			}
		}
	}
	for i := range next.Scenes {
		if strings.TrimSpace(next.Scenes[i].RefImage) != "" {
			continue
		}
		if ref := sceneByID[strings.TrimSpace(next.Scenes[i].TempID)]; ref != "" {
			next.Scenes[i].RefImage = ref
		} else if ref := sceneByName[normKey(next.Scenes[i].Name)]; ref != "" {
			next.Scenes[i].RefImage = ref
		}
	}
}

func resolveImagesToDataURLs(images []string, limit int) []string {
	if limit <= 0 {
		limit = 4
	}
	var out []string
	for _, raw := range images {
		if len(out) >= limit {
			break
		}
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		if strings.HasPrefix(s, "data:image/") {
			out = append(out, s)
			continue
		}
		local := normalizeLocalRef(s)
		if local == "" {
			local = s
		}
		b, err := os.ReadFile(local)
		if err != nil || len(b) == 0 || len(b) > 15<<20 {
			continue
		}
		mime := "image/png"
		switch strings.ToLower(filepath.Ext(local)) {
		case ".jpg", ".jpeg":
			mime = "image/jpeg"
		case ".webp":
			mime = "image/webp"
		}
		out = append(out, "data:"+mime+";base64,"+base64.StdEncoding.EncodeToString(b))
	}
	return out
}

func (s *Server) describeImagesForAsset(ctx context.Context, images []string, visionModel, kind, hint string) (string, error) {
	dataURLs := resolveImagesToDataURLs(images, 4)
	if len(dataURLs) == 0 {
		return "", bad("请先选择、粘贴或上传有效的参考图片")
	}
	focus := "画面中的核心角色（年龄感、性别、发型发色、脸型五官、服饰款式与配色、配饰、神态气质）、关键道具与环境场景"
	switch normalizeAssetKind(kind) {
	case "character":
		focus = "这位角色的年龄感、性别、发型发色、脸型五官、标志性配饰、上下装款式与配色、鞋履与整体气质（仅描述静态外貌穿搭，不要编造动作或背景故事）"
	case "prop":
		focus = "这个道具的器型轮廓、材质质感、主副配色、表面纹样/题字（若无字请注明无字）与细节特征"
	case "scene":
		focus = "这个场景的建筑结构、空间布局、主要陈设物件、光影色调与时代氛围（仅描述无人空镜环境）"
	}
	var parts []any
	prompt := fmt.Sprintf("请用一段具体、凝练、自包含的中文（60~120字）客观描述以下参考图中的%s。不要输出 Markdown 或多余前缀。", focus)
	if strings.TrimSpace(hint) != "" {
		prompt += "\n用户补充要求：" + strings.TrimSpace(hint)
	}
	parts = append(parts, map[string]any{"type": "text", "text": prompt})
	for _, du := range dataURLs {
		parts = append(parts, map[string]any{
			"type":      "image_url",
			"image_url": map[string]any{"url": du},
		})
	}
	res, err := s.executeHostChatWithJSONFallback(ctx, hostChatRequest{
		ModelRef:   strings.TrimSpace(visionModel),
		Scene:      "canvas",
		Capability: "vision",
		System:     "你是专业视觉美术设定师，擅长将参考图提取为可直接用于生图定妆的精准中文外观锚点。",
		Messages:   []providers.ChatMessage{{Role: "user", Content: parts}},
		JSONMode:   false,
		MaxTokens:  1024,
	})
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(asString(res["text"])), nil
}

func buildAssetArchitectSystemPrompt(existingKit *AssetKit, currentDraft *assetArchitectDraft) string {
	var b strings.Builder
	b.WriteString(`你是「手绘风」的 AI 资产制作人兼美术总监，帮助创作者用一句话对话和鼠标点选快速构建完整的 IP 视觉资产库（仅包含可出图的角色、道具与场景）。

【输出要求】
请严格只输出一个合法 JSON 对象（不要输出 Markdown 代码块或任何额外说明），格式如下：
{
  "status": "ready" 或 "clarify",
  "reply": "温暖精炼的一段回复（30~80字），告诉用户你拟好了什么视觉资产，并引导点击右侧画风封面或下方快捷按钮微调",
  "quickOptions": ["可直接点击的微调/追问选项1（4~12字）", "选项2", "选项3", "选项4"],
  "draft": {
    "mode": "new_kit" 或 "append",
    "kitName": "资产库名称（4~14字）",
    "summary": "一句话简介（12~36字）",
    "eraSpec": "时代/服制/视觉基调（如：现代都市温暖日常、架空明制古风）",
    "genre": "题材（如：情侣日常、咖啡干货、古风漫剧）",
    "suggestedStyles": ["画风风格关键词1", "关键词2"],
    "characters": [
      {
        "tempId": "dc_1",
        "name": "具体角色姓名（勿用主角/女生等代称，除非用户未指定且合理）",
        "roleTag": "女主/男主/主角/配角/反派/宠物",
        "appearance": "45~85字自包含静态外貌与穿搭描述：年龄感、发型发色、五官特征、上下装款式与主配色、标志配饰。严禁出现第二个人物！",
        "baseFeatures": "15~30字跨造型恒定骨相五官与标志印记",
        "portraitView": "three_view",
        "scope": "core",
        "targetCharId": "若是在给已有角色派生新造型，填该已有角色 ID，否则省略",
        "lookLabel": "派生新造型时的造型名（如：冬季大衣），否则省略"
      }
    ],
    "props": [
      { "tempId": "dp_1", "name": "道具名", "description": "30~60字材质、颜色、造型纹样", "inscription": "表面真实题字（无字留空）", "ratio": "1:1" }
    ],
    "scenes": [
      { "tempId": "ds_1", "name": "场景名", "description": "40~70字空间结构、陈设、光影色调（纯无人空镜，严禁出现人物）", "ratio": "16:9" }
    ]
  }
}

【核心原则（必须遵守）】
1. **默认直接给蓝图（status = "ready"）**：只要用户给出了哪怕一个宽泛题材（如「小红书情侣号」「咖啡博主」「橘猫表情包」），立刻给出完整可点选的默认蓝图，并在 quickOptions 里提供 3~4 个一键微调方向（如「换更复古的画风」「女生改长发」「再加一只橘猫」「补充 1 个核心场景」）。仅在用户完全没说主题（如「你好」「帮我建个库」）时才用 status = "clarify"。
2. **一角一卡铁律（最高优先级）**：若涉及多个角色（情侣、夫妻、闺蜜、人+宠物等），**每位角色必须是 characters 数组里独立的一条对象**，严禁把 2 个人混写在同一条 appearance 里！默认 portraitView 填 "three_view"。
3. **只做视觉资产，不生成纯文字资产**：专注角色、道具、场景三类可出图资产；**不要**生成任何纯文字资产（如画风基调、表情包文案、文案模板、提示词片段或博主口吻）。若用户只是要「加 1 个角色」或「派生 1 套新造型」，只放需要的条目，不要顺手塞一堆无关道具。
4. **增量修改保真**：若下方提供了【当前右侧蓝图】，请在它的基础上按用户最新要求做局部增删改，保留用户已勾选/改好的其他条目与 tempId。
`)
	if existingKit != nil {
		b.WriteString("\n【当前目标资产库（模式应为 append，增量追加）】\n")
		b.WriteString(fmt.Sprintf("- 库名：%s\n- 默认画风：%s\n- 时代基调：%s\n- 简介：%s\n", existingKit.Name, existingKit.DefaultStyleID, existingKit.EraSpec, existingKit.Summary))
		if len(existingKit.Characters) > 0 {
			b.WriteString("- 已有角色（派生造型时可填 targetCharId，切勿重复创建同名角色）：")
			parts := make([]string, 0, len(existingKit.Characters))
			for _, c := range existingKit.Characters {
				parts = append(parts, fmt.Sprintf("%s(id=%s, %s)", c.Name, c.ID, c.RoleTag))
			}
			b.WriteString(strings.Join(parts, "、") + "\n")
		}
	}
	if currentDraft != nil {
		if raw, err := json.Marshal(currentDraft); err == nil {
			b.WriteString("\n【当前右侧蓝图（请在此基础上增量修订）】\n")
			b.WriteString(string(raw) + "\n")
		}
	}
	return b.String()
}

func parseAssetArchitectJSON(raw string) (assetArchitectParsed, error) {
	cand := strings.TrimSpace(extractJSON(raw))
	if cand == "" {
		cand = strings.TrimSpace(stripJSONCandidate(raw))
	}
	if cand == "" {
		return assetArchitectParsed{}, fmt.Errorf("未检测到 JSON")
	}
	var parsed assetArchitectParsed
	if err := json.Unmarshal([]byte(cand), &parsed); err != nil {
		return assetArchitectParsed{}, fmt.Errorf("AI 返回的资产设定 JSON 不完整，请重试")
	}
	parsed.Status = strings.ToLower(strings.TrimSpace(parsed.Status))
	if parsed.Status != "clarify" {
		parsed.Status = "ready"
	}
	parsed.Reply = strings.TrimSpace(parsed.Reply)
	if parsed.Status == "ready" && parsed.Draft == nil && parsed.Reply == "" {
		return assetArchitectParsed{}, fmt.Errorf("返回内容为空")
	}
	return parsed, nil
}

func (s *Server) buildAssetStyleRecommendations(ctx context.Context, draft *assetArchitectDraft, existingKit *AssetKit, userText string) []canvasStyleRecommendation {
	title, content, extra := "", userText, ""
	var suggested []string
	if draft != nil {
		title = draft.KitName
		content = strings.Join([]string{draft.Genre, draft.EraSpec, draft.Summary, userText}, " ")
		extra = draft.EraSpec
		suggested = append(suggested, draft.SuggestedStyles...)
		if draft.DefaultStyleID != "" {
			suggested = append([]string{draft.DefaultStyleID}, suggested...)
		}
	}
	if existingKit != nil && existingKit.DefaultStyleID != "" {
		suggested = append([]string{existingKit.DefaultStyleID}, suggested...)
	}
	recs := s.recommendArticleStyles(ctx, title, content, extra, suggested, 4)
	if existingKit != nil && strings.TrimSpace(existingKit.DefaultStyleID) != "" {
		want := strings.ToUpper(strings.TrimSpace(existingKit.DefaultStyleID))
		has := false
		for _, r := range recs {
			if strings.ToUpper(strings.TrimSpace(r.ID)) == want {
				has = true
				break
			}
		}
		if !has {
			recs = append([]canvasStyleRecommendation{{ID: existingKit.DefaultStyleID, Reason: "当前库默认画风"}}, recs...)
		}
	}
	if len(recs) > 4 {
		recs = recs[:4]
	}
	return recs
}

func (s *Server) assetKitArchitect(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		Messages     []providers.ChatMessage `json:"messages"`
		Images       []string                `json:"images,omitempty"`
		TargetKitID  string                  `json:"targetKitId,omitempty"`
		CurrentDraft *assetArchitectDraft    `json:"currentDraft,omitempty"`
		ModelRef     string                  `json:"modelRef,omitempty"`
		VisionModel  string                  `json:"visionModel,omitempty"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}

	var cleanMsgs []providers.ChatMessage
	var userTexts []string
	for _, m := range req.Messages {
		role := strings.ToLower(strings.TrimSpace(m.Role))
		if role != "user" && role != "assistant" {
			continue
		}
		txt := strings.TrimSpace(asString(m.Content))
		if txt == "" {
			continue
		}
		cleanMsgs = append(cleanMsgs, providers.ChatMessage{Role: role, Content: txt})
		if role == "user" {
			userTexts = append(userTexts, txt)
		}
	}
	if len(userTexts) == 0 && len(req.Images) == 0 {
		return nil, bad("请先说一句你的想法，或粘贴一张参考图")
	}
	if len(userTexts) == 0 {
		cleanMsgs = append(cleanMsgs, providers.ChatMessage{Role: "user", Content: "请根据我提供的参考图提取并构建资产卡片"})
		userTexts = append(userTexts, "请根据参考图构建资产")
	}
	if len(cleanMsgs) > 12 {
		cleanMsgs = cleanMsgs[len(cleanMsgs)-12:]
	}

	var existingKit *AssetKit
	if kid := strings.TrimSpace(req.TargetKitID); kid != "" && kid != defaultAssetKitID {
		s.EnsureAssetKitsMigrated()
		s.assetKitMu.Lock()
		if k, err := s.loadAssetKitDocUnlocked(kid); err == nil {
			existingKit = k
		}
		s.assetKitMu.Unlock()
	}

	latestUser := userTexts[len(userTexts)-1]
	if len(req.Images) > 0 {
		if vDesc, vErr := s.describeImagesForAsset(r.Context(), req.Images, req.VisionModel, "", latestUser); vErr == nil && vDesc != "" {
			last := &cleanMsgs[len(cleanMsgs)-1]
			last.Content = asString(last.Content) + "\n\n【附带参考图的视觉解析】\n" + vDesc
		}
	}

	sysPrompt := buildAssetArchitectSystemPrompt(existingKit, req.CurrentDraft)
	chatRes, err := s.executeHostChatWithJSONFallback(r.Context(), hostChatRequest{
		ModelRef:   strings.TrimSpace(req.ModelRef),
		Scene:      "canvas",
		Capability: "text",
		System:     sysPrompt,
		Messages:   cleanMsgs,
		JSONMode:   true,
		MaxTokens:  8192,
	})

	var parsed assetArchitectParsed
	var pErr error
	if err == nil {
		parsed, pErr = parseAssetArchitectJSON(asString(chatRes["text"]))
		if pErr != nil && r.Context().Err() == nil {
			retryRes, rErr := s.executeHostChatWithJSONFallback(r.Context(), hostChatRequest{
				ModelRef:   strings.TrimSpace(req.ModelRef),
				Scene:      "canvas",
				Capability: "text",
				System:     sysPrompt + "\n\n【格式纠偏】上一次输出无法解析为合法 JSON。请直接输出精炼完整的 JSON 对象，不要 Markdown 代码块，字符串内对话用中文「」。",
				Messages:   cleanMsgs,
				JSONMode:   false,
				MaxTokens:  8192,
			})
			if rErr == nil {
				parsed, pErr = parseAssetArchitectJSON(asString(retryRes["text"]))
			}
		}
	} else {
		pErr = err
	}

	combinedUser := strings.Join(userTexts, "；")
	if pErr != nil {
		// Graceful degraded fallback so user is never trapped.
		fallback := req.CurrentDraft
		if fallback == nil {
			fallback = &assetArchitectDraft{
				KitName: firstNRunes(latestUser, 14),
				Summary: firstNRunes(latestUser, 40),
				Characters: []assetArchitectCharacter{{
					TempID:       "dc_1",
					Name:         "主角",
					RoleTag:      "主角",
					Appearance:   firstNRunes(latestUser, 80),
					PortraitView: "three_view",
					Scope:        "core",
					Selected:     boolPtr(true),
				}},
			}
		}
		fallback = sanitizeAssetArchitectDraft(fallback, existingKit)
		preserveAssetDraftRefImages(fallback, req.CurrentDraft)
		recs := s.buildAssetStyleRecommendations(r.Context(), fallback, existingKit, combinedUser)
		if fallback.DefaultStyleID == "" && len(recs) > 0 {
			fallback.DefaultStyleID = recs[0].ID
		}
		return map[string]any{
			"status":            "ready",
			"reply":             "AI 暂时未能完整解析细节，已为你准备好一份可编辑的起步草案。你可以直接点右侧卡片编辑或稍后再发一句重试。",
			"quickOptions":      []string{"帮我补全外貌细节", "再加 1 个配角", "补充 1 个核心场景"},
			"draft":             fallback,
			"recommendedStyles": recs,
			"degraded":          true,
		}, nil
	}

	var recs []canvasStyleRecommendation
	if parsed.Draft != nil {
		parsed.Draft = sanitizeAssetArchitectDraft(parsed.Draft, existingKit)
		preserveAssetDraftRefImages(parsed.Draft, req.CurrentDraft)
		recs = s.buildAssetStyleRecommendations(r.Context(), parsed.Draft, existingKit, combinedUser)
		if parsed.Draft.DefaultStyleID == "" && len(recs) > 0 {
			parsed.Draft.DefaultStyleID = recs[0].ID
		}
	}
	if parsed.Reply == "" {
		if parsed.Status == "clarify" {
			parsed.Reply = "可以告诉我你想做什么题材或角色吗？点下方卡片也可以直接开始。"
		} else {
			parsed.Reply = "已为你拟好资产蓝图，请在右侧点选画风封面并勾选需要的卡片，或点下方按钮继续微调。"
		}
	}
	if len(parsed.QuickOptions) == 0 && parsed.Status == "ready" {
		parsed.QuickOptions = []string{"换更温暖的画风", "再加 1 个角色", "补充 1 个核心场景", "补充 1 件关键道具"}
	}
	return map[string]any{
		"status":            parsed.Status,
		"reply":             parsed.Reply,
		"quickOptions":      parsed.QuickOptions,
		"draft":             parsed.Draft,
		"recommendedStyles": recs,
		"degraded":          false,
	}, nil
}

func buildCleanCharacterDigest(ch *NovelCharacter) map[string]any {
	if ch == nil {
		return nil
	}
	looks := make([]map[string]any, 0, len(ch.Looks))
	for _, lk := range ch.Looks {
		looks = append(looks, map[string]any{
			"id":           lk.ID,
			"label":        lk.Label,
			"age":          lk.Age,
			"baseAge":      lk.BaseAge,
			"isBaseModel":  lk.IsBaseModel,
			"baseRole":     lk.BaseRole,
			"identity":     lk.Identity,
			"outfitScene":  lk.OutfitScene,
			"periodTag":    lk.PeriodTag,
			"deriveMode":   lk.DeriveMode,
			"sourceLookId": lk.SourceLookID,
			"appearance":   lk.Appearance,
			"hasImage":     refSpecsFirstPath(lk.RefSpecs) != "",
			"chapterKeys":  cleanStringList(lk.ChapterKeys, 6),
		})
	}
	return map[string]any{
		"id":           ch.ID,
		"name":         ch.Name,
		"aliases":      ch.Aliases,
		"roleTag":      ch.RoleTag,
		"baseFeatures": ch.BaseFeatures,
		"activeLookId": ch.ActiveLookID,
		"looks":        looks,
	}
}

func (s *Server) collectCharacterAssistExcerpts(kit *AssetKit, ch *NovelCharacter, targetLookID string) (string, int) {
	if kit == nil || ch == nil {
		return "", 0
	}
	linkedDir := strings.TrimSpace(kit.LinkedNovelStudioDir)
	if linkedDir == "" {
		return "", 0
	}
	projAbs, err := s.activeNovelProjectDir(linkedDir)
	if err != nil {
		return "", 0
	}
	m, _ := loadNovelStudioManifest(projAbs)
	activeAdapt := novelStudioDefaultAdaptation
	if m != nil {
		activeAdapt = firstStr(strings.TrimSpace(m.ActiveAdaptation), novelStudioDefaultAdaptation)
	}
	var seedKeys []string
	for _, lk := range ch.Looks {
		if lk.ID == targetLookID && len(lk.ChapterKeys) > 0 {
			seedKeys = append(seedKeys, lk.ChapterKeys...)
			break
		}
	}
	if len(seedKeys) == 0 {
		seedKeys = append(seedKeys, ch.ChapterKeys...)
	}
	if len(seedKeys) > 3 {
		seedKeys = seedKeys[:3]
	}
	if len(seedKeys) == 0 {
		return "", 0
	}
	names := filterSearchNames(ch.Name, ch.Aliases)
	evs, _, _, _, _, _ := collectRescanChapterEvidences(projAbs, activeAdapt, "adaptation_first", "linked", names, seedKeys)
	if len(evs) == 0 {
		return "", 0
	}
	var buf strings.Builder
	used := 0
	count := 0
	for _, ev := range evs {
		if count >= 2 || used >= 1800 {
			break
		}
		ex := extractCharVisualExcerpts(ev.content, names, 3, 900)
		if len(ex) == 0 {
			continue
		}
		snippet := strings.Join(ex, "\n")
		if used+len([]rune(snippet)) > 1800 {
			snippet = firstNRunes(snippet, max(200, 1800-used))
		}
		fmt.Fprintf(&buf, "[%s]\n%s\n\n", ev.title, snippet)
		used += len([]rune(snippet))
		count++
	}
	return strings.TrimSpace(buf.String()), count
}

func sanitizeChatRefineOutput(out map[string]any, ch *NovelCharacter, targetLookID string) ([]map[string]any, []map[string]any) {
	allowedChar := map[string]bool{"baseFeatures": true, "appearance": true, "roleTag": true, "wardrobe": true}
	allowedLook := map[string]bool{
		"label": true, "periodTag": true, "age": true, "baseAge": true,
		"identity": true, "outfitScene": true, "appearance": true,
		"deriveMode": true, "sourceLookId": true, "lockBaseRef": true, "styleId": true,
	}
	validDerive := map[string]bool{"lock_face": true, "lock_outfit": true, "age_shift": true, "state_variant": true, "independent": true}
	lookByID := map[string]string{}
	lookByLabel := map[string]string{}
	if ch != nil {
		for _, lk := range ch.Looks {
			lookByID[lk.ID] = lk.ID
			if nk := normEntityKey(lk.Label); nk != "" {
				lookByLabel[nk] = lk.ID
			}
		}
	}

	var cleanChanges []map[string]any
	if rawChanges, ok := out["changes"].([]any); ok {
		for _, item := range rawChanges {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			scope := strings.ToLower(strings.TrimSpace(asString(m["scope"])))
			field := strings.TrimSpace(asString(m["field"]))
			if scope == "character" && !allowedChar[field] {
				continue
			}
			if scope == "look" && !allowedLook[field] {
				continue
			}
			if scope != "character" && scope != "look" {
				continue
			}
			val := m["value"]
			if field == "deriveMode" {
				dm := strings.ToLower(strings.TrimSpace(asString(val)))
				if !validDerive[dm] {
					continue
				}
				val = dm
			}
			entry := map[string]any{
				"scope":  scope,
				"field":  field,
				"value":  val,
				"reason": strings.TrimSpace(asString(m["reason"])),
			}
			if scope == "look" {
				rawLID := strings.TrimSpace(asString(m["lookId"]))
				resolvedID := lookByID[rawLID]
				if resolvedID == "" && rawLID != "" {
					resolvedID = lookByLabel[normEntityKey(rawLID)]
				}
				if resolvedID == "" {
					resolvedID = lookByID[strings.TrimSpace(targetLookID)]
				}
				if resolvedID == "" {
					continue
				}
				entry["lookId"] = resolvedID
			}
			cleanChanges = append(cleanChanges, entry)
		}
	}

	var cleanNewLooks []map[string]any
	if rawNew, ok := out["newLooks"].([]any); ok {
		for _, item := range rawNew {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			app := strings.TrimSpace(asString(m["appearance"]))
			if app == "" {
				continue
			}
			dm := strings.ToLower(strings.TrimSpace(asString(m["deriveMode"])))
			if !validDerive[dm] {
				dm = "lock_face"
			}
			lockRef := true
			if rawLock, has := m["lockBaseRef"]; has {
				if b, isBool := rawLock.(bool); isBool {
					lockRef = b
				}
			}
			if dm == "independent" {
				lockRef = false
			}
			age := strings.TrimSpace(asString(m["age"]))
			baseAge := firstStr(strings.TrimSpace(asString(m["baseAge"])), age)
			cleanNewLooks = append(cleanNewLooks, map[string]any{
				"label":        firstStr(strings.TrimSpace(asString(m["label"])), "AI 补充造型"),
				"periodTag":    strings.TrimSpace(asString(m["periodTag"])),
				"age":          age,
				"baseAge":      baseAge,
				"identity":     strings.TrimSpace(asString(m["identity"])),
				"outfitScene":  strings.TrimSpace(asString(m["outfitScene"])),
				"appearance":   app,
				"deriveMode":   dm,
				"sourceLookId": strings.TrimSpace(asString(m["sourceLookId"])),
				"lockBaseRef":  lockRef,
			})
		}
	}
	return cleanChanges, cleanNewLooks
}

func (s *Server) assetKitAIAssist(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		Action          string                  `json:"action"` // polish | derive_look | extract_image | chat_refine
		KitID           string                  `json:"kitId,omitempty"`
		Mode            string                  `json:"mode,omitempty"` // advise | edit (default edit)
		Kind            string                  `json:"kind"`           // character | prop | scene
		Name            string                  `json:"name"`
		Description     string                  `json:"description"`
		Hint            string                  `json:"hint"`
		EraSpec         string                  `json:"eraSpec"`
		WorldSummary    string                  `json:"worldSummary,omitempty"`
		BaseFeatures    string                  `json:"baseFeatures"`
		StyleID         string                  `json:"styleId"`
		SkillIDs        []string                `json:"skillIds,omitempty"`
		UseNovelContext *bool                   `json:"useNovelContext,omitempty"`
		Images          []string                `json:"images,omitempty"`
		ModelRef        string                  `json:"modelRef,omitempty"`
		VisionModel     string                  `json:"visionModel,omitempty"`
		Messages        []providers.ChatMessage `json:"messages,omitempty"`
		Character       *NovelCharacter         `json:"character,omitempty"`
		TargetLookID    string                  `json:"targetLookId,omitempty"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	action := strings.ToLower(strings.TrimSpace(req.Action))
	kind := firstStr(normalizeAssetKind(req.Kind), "character")

	switch action {
	case "chat_refine":
		if req.Character == nil || strings.TrimSpace(req.Character.Name) == "" {
			return nil, bad("缺少要辅助设计的角色")
		}
		chatMode := strings.ToLower(strings.TrimSpace(req.Mode))
		if chatMode != "advise" {
			chatMode = "edit"
		}
		var history []providers.ChatMessage
		for _, m := range req.Messages {
			role := strings.ToLower(strings.TrimSpace(m.Role))
			if role != "user" && role != "assistant" {
				continue
			}
			content := strings.TrimSpace(asString(m.Content))
			if content != "" {
				history = append(history, providers.ChatMessage{Role: role, Content: content})
			}
		}
		if len(history) > 16 {
			history = history[len(history)-16:]
		}
		if len(history) == 0 && strings.TrimSpace(req.Hint) != "" {
			history = append(history, providers.ChatMessage{Role: "user", Content: strings.TrimSpace(req.Hint)})
		}
		if len(history) == 0 {
			return nil, bad("请先说出想修正或补充的内容")
		}

		eraSpec := strings.TrimSpace(req.EraSpec)
		worldSummary := strings.TrimSpace(req.WorldSummary)
		var loadedKit *AssetKit
		if kitID := strings.TrimSpace(req.KitID); kitID != "" {
			s.assetKitMu.Lock()
			if kit, kErr := s.loadAssetKitDocUnlocked(kitID); kErr == nil && kit != nil {
				loadedKit = kit
				eraSpec = firstStr(eraSpec, strings.TrimSpace(kit.EraSpec))
				worldSummary = firstStr(worldSummary, strings.TrimSpace(kit.Summary))
			}
			s.assetKitMu.Unlock()
		}
		useNovel := req.UseNovelContext == nil || *req.UseNovelContext
		novelExcerpts := ""
		excerptCount := 0
		if useNovel && loadedKit != nil {
			novelExcerpts, excerptCount = s.collectCharacterAssistExcerpts(loadedKit, req.Character, req.TargetLookID)
		}

		skillSuffix, usedSkills := s.buildSkillSystemSuffix(req.SkillIDs)
		digestJSON, _ := json.Marshal(buildCleanCharacterDigest(req.Character))
		var ctxBuf strings.Builder
		fmt.Fprintf(&ctxBuf, "【时代与服制基准】%s\n", firstStr(eraSpec, "未指定时代"))
		fmt.Fprintf(&ctxBuf, "【世界观与视觉氛围】%s\n", firstStr(worldSummary, "未指定世界观"))
		fmt.Fprintf(&ctxBuf, "【当前目标造型 ID】%s\n", firstStr(strings.TrimSpace(req.TargetLookID), "未指定"))
		fmt.Fprintf(&ctxBuf, "【角色精简档案 JSON】\n%s\n", string(digestJSON))
		if novelExcerpts != "" {
			fmt.Fprintf(&ctxBuf, "\n【关联章节原文摘录（供核对身份、年龄、服饰与场景氛围）】\n%s\n", novelExcerpts)
		}

		// Multi-turn messages: prepend context as first user turn, then replay real user/assistant turns.
		msgs := make([]providers.ChatMessage, 0, len(history)+1)
		msgs = append(msgs, providers.ChatMessage{
			Role:    "user",
			Content: "以下是当前角色的完整上下文，请结合我们接下来的多轮对话进行分析与设计（不要复述整段 JSON）：\n\n" + ctxBuf.String(),
		})
		msgs = append(msgs, history...)

		if chatMode == "advise" {
			sys := `你是资深漫剧角色美术总监，正在与创作者进行**多轮讨论与诊断**。
请直接用清晰、有结构、接地气的中文 Markdown 回答（可以使用要点列表和加粗，不要输出 JSON，也不要强行给出字段补丁）。
分析原则：
1. 结合角色身份（roleTag）、时代世界观与关联章节原文，直指问题根源（如：素色≠粗布平民、清瘦苍白≠病弱书生、同龄多造型过于相近、年龄感漂移、三级素模关系混乱等）；
2. 给出 2–4 条具体可执行的美术改进建议（明确落到面料精粗、剪裁廓形、功能结构件、鞋履与神态气场）；
3. 尊重三级素模规则：全龄基准素模（baseRole="master"）仅作全龄正视图合排（严禁三/四视图），年龄素模（baseRole="age"）仅作单龄四视图（正面/左侧/背面/右侧），严禁素模带妆容/饰品/外袍/武器。` + skillSuffix
			res, err := s.executeHostChatWithJSONFallback(r.Context(), hostChatRequest{
				ModelRef:   strings.TrimSpace(req.ModelRef),
				Scene:      "canvas",
				Capability: "text",
				System:     sys,
				SkillIDs:   req.SkillIDs,
				Messages:   msgs,
				JSONMode:   false,
				MaxTokens:  2048,
			})
			if err != nil {
				return nil, err
			}
			return map[string]any{
				"ok":           true,
				"mode":         "advise",
				"reply":        strings.TrimSpace(asString(res["text"])),
				"changes":      []map[string]any{},
				"newLooks":     []map[string]any{},
				"usedSkills":   usedSkills,
				"excerptCount": excerptCount,
			}, nil
		}

		sys := `你是资产库角色造型的对话式美术总监。请结合前文多轮对话、世界观与原文摘录，提出**局部精准、立即可执行**的修改方案。
核心准则（适用于所有题材）：
1. 若用户只对某套造型不满意，只修改该 lookId；补充遗漏年龄段或新造型时放入 newLooks。
2. 色调与阶层分开：原文或用户要求「素色/朴素/简装」时保持低饱和素色与克制纹饰，但**面料精粗、剪裁挺度、功能结构件、鞋履与体态眼神必须匹配角色身份与阶层**（素色 ≠ 粗布平民，清瘦苍白 ≠ 病弱书生），严禁套用「哑光粗布 + 素色布带 + 素面布履 + 气质清冷沉静」千篇一律模板。
3. 遵守三级素模规则：全龄基准素模（baseRole="master"）仅作全龄正视图合排（严禁三/四视图），年龄素模（baseRole="age"）仅作单龄四视图（正面/左侧/背面/右侧），**严禁在素模描述中要求妆容/饰品/外袍/武器，也严禁在全龄基准素模中要求三/四视图/侧面/背面**。
4. appearance 必须是自包含的静态外观描述（70–130 字，严禁代词、瞬时动作剧情、背景环境或第二个人物）。
5. changes 必须是字段级变更：
   - scope="character" 时 field 仅限：baseFeatures / appearance / roleTag / wardrobe；
   - scope="look" 时 field 仅限：label / periodTag / age / baseAge / identity / outfitScene / appearance / deriveMode / sourceLookId / lockBaseRef / styleId，且必须带准确的 lookId（从角色精简档案 JSON 中原样复制）；
   - deriveMode 仅限：lock_face / lock_outfit / age_shift / state_variant / independent；
   - 每条 change 带简短中文 reason 说明改动目的。
6. 只输出严格 JSON（不要 Markdown 代码块）：{"reply":"简短中文说明（2-4句讲清改了什么、为什么这么改）","changes":[...],"newLooks":[...]}` + skillSuffix
		res, err := s.executeHostChatWithJSONFallback(r.Context(), hostChatRequest{
			ModelRef:   strings.TrimSpace(req.ModelRef),
			Scene:      "canvas",
			Capability: "text",
			System:     sys,
			SkillIDs:   req.SkillIDs,
			Messages:   msgs,
			JSONMode:   true,
			MaxTokens:  3072,
		})
		if err != nil {
			return nil, err
		}
		candidate := strings.TrimSpace(extractJSON(asString(res["text"])))
		var out map[string]any
		if candidate == "" || json.Unmarshal([]byte(candidate), &out) != nil {
			// Graceful fallback: return the raw prose reply so multi-turn conversation never crashes silently.
			rawReply := strings.TrimSpace(asString(res["text"]))
			if rawReply == "" {
				return nil, fmt.Errorf("AI 未返回有效内容，请重试")
			}
			return map[string]any{
				"ok":           true,
				"mode":         "advise",
				"reply":        rawReply,
				"changes":      []map[string]any{},
				"newLooks":     []map[string]any{},
				"usedSkills":   usedSkills,
				"excerptCount": excerptCount,
			}, nil
		}
		cleanChanges, cleanNewLooks := sanitizeChatRefineOutput(out, req.Character, req.TargetLookID)
		reply := strings.TrimSpace(asString(out["reply"]))
		if reply == "" {
			if len(cleanChanges)+len(cleanNewLooks) > 0 {
				reply = fmt.Sprintf("已整理 %d 处字段修改与 %d 套新造型建议，请核对下方差异后采纳。", len(cleanChanges), len(cleanNewLooks))
			} else {
				reply = "当前对话未产生明确字段改动。可以告诉我具体想改哪套造型的哪个细节，或切换到「讨论诊断」模式先聊方案。"
			}
		}
		return map[string]any{
			"ok":           true,
			"mode":         "edit",
			"reply":        reply,
			"changes":      cleanChanges,
			"newLooks":     cleanNewLooks,
			"usedSkills":   usedSkills,
			"excerptCount": excerptCount,
		}, nil

	case "extract_image":
		desc, err := s.describeImagesForAsset(r.Context(), req.Images, req.VisionModel, kind, req.Hint)
		if err != nil {
			return nil, err
		}
		return map[string]any{"ok": true, "description": desc}, nil

	case "polish":
		if strings.TrimSpace(req.Name) == "" && strings.TrimSpace(req.Description) == "" {
			return nil, bad("请先填写名称或简短描述")
		}
		sys := "你是专业漫剧/插画美术设定师。请把用户的简短描述润色扩写为 50~85 字的自包含中文静态外观锚点（便于生图模型保持一致性）。严禁出现代词、动作剧情或第二个人物。只输出纯文本结果，不要 Markdown 或引号。"
		user := fmt.Sprintf("类型：%s\n名称：%s\n时代基调：%s\n当前描述：%s\n补充要求：%s", kind, req.Name, req.EraSpec, req.Description, req.Hint)
		res, err := s.executeHostChatWithJSONFallback(r.Context(), hostChatRequest{
			ModelRef:   strings.TrimSpace(req.ModelRef),
			Scene:      "canvas",
			Capability: "text",
			System:     sys,
			Messages:   []providers.ChatMessage{{Role: "user", Content: user}},
			JSONMode:   false,
			MaxTokens:  512,
		})
		if err != nil {
			return nil, err
		}
		return map[string]any{"ok": true, "description": strings.TrimSpace(asString(res["text"]))}, nil

	case "derive_look":
		if strings.TrimSpace(req.Hint) == "" {
			return nil, bad("请输入想要派生的新造型方向（如：冬季大衣、Q版表情包）")
		}
		sys := "你是专业角色造型设计师。请根据角色恒定特征与用户的换装/新造型提示，输出严格 JSON：{\"label\":\"简短造型名（2~8字）\",\"description\":\"50~85字自包含外貌与新穿搭描述（保留恒定五官骨相，仅改变用户明确要求的特征，未要求换装时沿用原衣原色）\",\"suggestedStyles\":[\"若需换画风如Q版填关键词，否则空数组\"]}。不要 Markdown 代码块。"
		user := fmt.Sprintf("角色名：%s\n恒定骨相：%s\n原外貌：%s\n时代基调：%s\n新造型提示：%s", req.Name, req.BaseFeatures, req.Description, req.EraSpec, req.Hint)
		res, err := s.executeHostChatWithJSONFallback(r.Context(), hostChatRequest{
			ModelRef:   strings.TrimSpace(req.ModelRef),
			Scene:      "canvas",
			Capability: "text",
			System:     sys,
			Messages:   []providers.ChatMessage{{Role: "user", Content: user}},
			JSONMode:   true,
			MaxTokens:  512,
		})
		if err != nil {
			return nil, err
		}
		cand := strings.TrimSpace(extractJSON(asString(res["text"])))
		var out struct {
			Label           string   `json:"label"`
			Description     string   `json:"description"`
			SuggestedStyles []string `json:"suggestedStyles"`
		}
		if cand == "" || json.Unmarshal([]byte(cand), &out) != nil || strings.TrimSpace(out.Description) == "" {
			out.Label = firstNRunes(req.Hint, 8)
			out.Description = strings.TrimSpace(firstStr(asString(res["text"]), req.Description+"；"+req.Hint))
		}
		var recs []canvasStyleRecommendation
		if len(out.SuggestedStyles) > 0 {
			recs = s.recommendArticleStyles(r.Context(), out.Label, req.Hint+" "+out.Description, req.EraSpec, out.SuggestedStyles, 3)
		}
		return map[string]any{
			"ok":                true,
			"label":             firstStr(strings.TrimSpace(out.Label), firstNRunes(req.Hint, 8)),
			"description":       strings.TrimSpace(out.Description),
			"recommendedStyles": recs,
		}, nil

	default:
		return nil, bad("不支持的 AI 辅助操作：" + action)
	}
}
