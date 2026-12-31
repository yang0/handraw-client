package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/yang0/handraw-client/internal/providers"
)

type canvasArchitectNodePreview struct {
	ID         string `json:"id"`
	Type       string `json:"type"`
	Label      string `json:"label"`
	Detail     string `json:"detail,omitempty"`
	DiffStatus string `json:"diffStatus,omitempty"` // "" | "kept" | "updated" | "added"
}

type canvasArchitectProposal struct {
	Title             string                       `json:"title"`
	Summary           string                       `json:"summary"`
	WorkflowType      string                       `json:"workflowType"` // novel_promo | xhs_batch | custom_graph
	IsRefactor        bool                         `json:"isRefactor,omitempty"`
	TargetDocID       string                       `json:"targetDocId,omitempty"`
	AddedCount        int                          `json:"addedCount,omitempty"`
	UpdatedCount      int                          `json:"updatedCount,omitempty"`
	KeptCount         int                          `json:"keptCount,omitempty"`
	RemovedCount      int                          `json:"removedCount,omitempty"`
	AddedNodeIDs      []string                     `json:"addedNodeIds,omitempty"`
	UpdatedNodeIDs    []string                     `json:"updatedNodeIds,omitempty"`
	NodePreview       []canvasArchitectNodePreview `json:"nodePreview"`
	RecommendedStyles any                          `json:"recommendedStyles,omitempty"`
	Nodes             []any                        `json:"nodes"`
	Edges             []any                        `json:"edges"`
}

func (s *Server) canvasArchitect(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Messages        []providers.ChatMessage       `json:"messages"`
		ModelRef        string                        `json:"modelRef"`
		ExistingGraph   *canvasArchitectExistingGraph `json:"existingGraph,omitempty"`
		ForceFresh      bool                          `json:"forceFresh,omitempty"`
		UsePresetRouter bool                          `json:"usePresetRouter,omitempty"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}

	var cleanMsgs []providers.ChatMessage
	var userTexts []string
	for _, m := range body.Messages {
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
	if len(userTexts) == 0 {
		return nil, bad("请先描述你想创建或调整的画布工作流需求")
	}
	if len(cleanMsgs) > 16 {
		cleanMsgs = cleanMsgs[len(cleanMsgs)-16:]
	}
	combinedUserPrompt := strings.Join(userTexts, "；")

	activeExisting := body.ExistingGraph
	var autoMatchedDoc map[string]any
	if !body.ForceFresh && !activeExisting.hasNodes() {
		matched, candidates := s.resolveSavedCanvasFromPrompt(combinedUserPrompt)
		if len(candidates) >= 2 {
			return map[string]any{
				"status":        "select_canvas",
				"reply":         "检测到你有以下几张匹配的历史画布，请点击你要整改的那一张，我立即为你无损补齐工作流（原有内容与出图记录完整保留）：",
				"candidateDocs": candidates,
				"quickOptions":  []string{"不改旧画布，直接新建一套全新工作流"},
				"proposal":      nil,
				"source":        "local",
			}, nil
		}
		if matched != nil && matched.hasNodes() {
			activeExisting = matched
			autoMatchedDoc = map[string]any{
				"id":        matched.DocID,
				"name":      matched.Name,
				"nodeCount": len(matched.Nodes),
			}
		}
	}

	// Two-stage weak-model-safe preset router (#644): when opted in on a fresh canvas,
	// classify into one of the 7 deterministic presets first and run lightweight slot-fill.
	if body.UsePresetRouter && !activeExisting.hasNodes() {
		if route, ok := s.classifyCanvasArchitectIntent(r.Context(), combinedUserPrompt, body.ModelRef); ok {
			fillReq := canvasSlotFillRequest{
				PresetID:       route.PresetID,
				Topic:          route.Topic,
				CharacterCount: route.CharacterCount,
				PageCount:      route.PageCount,
				Ratio:          route.Ratio,
				Platform:       route.Platform,
				ModelRef:       body.ModelRef,
			}
			clampCanvasSlotFillReq(&fillReq)
			var fillRes *canvasSlotFillResult
			degraded := false
			aiErr := ""
			if route.PresetID != "novel_promo" {
				filled, deg, fe := s.fillCanvasPresetSlots(r.Context(), fillReq)
				fillRes = &filled
				degraded = deg
				aiErr = fe
			}
			reply := fmt.Sprintf("已为你匹配确定性工作流蓝图，并填好了基础方案！可在下方微调角色数、页数、比例或画风后直接创建。")
			if route.PresetID == "novel_promo" {
				reply = "已为你匹配「小说漫画推文工坊」蓝图！可在下方选择/导入小说，或切换精简 3 节点模式后直接创建。"
			} else if route.PresetID == "wallpaper_suite" {
				reply = "已为你匹配「壁纸五件套」6 节点蓝图（1K 试样定稿 1 张 → 同图无缝延展五端不同尺寸 → 多设备样机首图与精准像素打包，绝不换主题）！可在下方选择套装方案与分辨率后直接创建。"
			} else if route.PresetID == "image_fission" {
				reply = "已为你匹配「图片裂变」4 节点蓝图（输入 1 张源图 → 裂变方向规划器 → 裂变参数 → 批量裂变出多张同主题新图）！可自定裂变方向，也能一键衔接壁纸五件套。"
			}
			return map[string]any{
				"status": "ready",
				"reply":  reply,
				"routedPreset": map[string]any{
					"presetId": route.PresetID,
					"config": map[string]any{
						"topic":          fillReq.Topic,
						"characterCount": fillReq.CharacterCount,
						"pageCount":      fillReq.PageCount,
						"portraitView":   route.PortraitView,
						"ratio":          fillReq.Ratio,
						"includeCopy":    route.IncludeCopy,
						"platform":       fillReq.Platform,
						"styleCount":     route.StyleCount,
					},
					"fill": fillRes,
				},
				"degraded": degraded,
				"aiError":  aiErr,
				"source":   "preset_router",
			}, nil
		}
	}

	sysPrompt := s.buildCanvasArchitectSystemPrompt(r.Context(), len(userTexts), activeExisting)
	chatRes, err := s.executeHostChatWithJSONFallback(r.Context(), hostChatRequest{
		ModelRef:   strings.TrimSpace(body.ModelRef),
		Scene:      "canvas",
		Capability: "text",
		System:     sysPrompt,
		Messages:   cleanMsgs,
		JSONMode:   true,
	})
	fallbackReason := ""
	aiErrMsg := ""
	if err != nil {
		fallbackReason = "ai_error"
		aiErrMsg = strings.TrimSpace(err.Error())
		if aiErrMsg == "" {
			aiErrMsg = "AI 接口调用失败"
		}
	} else {
		rawText := strings.TrimSpace(asString(chatRes["text"]))
		cand := extractJSON(rawText)
		var parsed map[string]any
		if cand != "" && json.Unmarshal([]byte(cand), &parsed) == nil && len(parsed) > 0 {
			out := s.normalizeCanvasArchitectOutputWithExisting(r.Context(), userTexts, combinedUserPrompt, parsed, activeExisting)
			if out != nil {
				out["source"] = firstStr(asString(chatRes["source"]), "ai")
				if m := asString(chatRes["model"]); m != "" {
					out["model"] = m
				}
				if autoMatchedDoc != nil {
					out["matchedSavedDoc"] = autoMatchedDoc
				}
				return out, nil
			}
			fallbackReason = "normalize_error"
			aiErrMsg = "AI 返回的工作流方案为空或不完整"
		} else {
			fallbackReason = "parse_error"
			aiErrMsg = "AI 返回内容格式异常，未能解析为工作流方案"
		}
	}

	aiErrMsg = firstNRunes(aiErrMsg, 240)
	if s.Log != nil {
		s.Log.Warn("canvas_architect_fallback", "reason", fallbackReason, "modelRef", strings.TrimSpace(body.ModelRef), "err", aiErrMsg)
	}

	// Deterministic local multi-turn fallback when offline or no text model is available.
	var fallbackOut map[string]any
	if activeExisting.hasNodes() {
		fallbackOut = s.buildLocalCanvasRefactorFallback(r.Context(), activeExisting, userTexts, combinedUserPrompt)
	} else {
		fallbackOut = s.buildLocalCanvasArchitectFallback(r.Context(), userTexts, combinedUserPrompt)
	}
	fallbackOut["degraded"] = true
	fallbackOut["fallbackReason"] = fallbackReason
	fallbackOut["aiError"] = aiErrMsg
	if strings.TrimSpace(asString(fallbackOut["source"])) == "" {
		fallbackOut["source"] = "local"
	}
	if autoMatchedDoc != nil {
		fallbackOut["matchedSavedDoc"] = autoMatchedDoc
	}
	return fallbackOut, nil
}

func (s *Server) buildCanvasArchitectSystemPrompt(ctx context.Context, userTurnCount int, existing *canvasArchitectExistingGraph) string {
	p := s.Pack()
	var snap communityCatalogSnapshot
	if s.Site != nil {
		snap = s.communityCatalog(ctx, false)
	}
	exampleStyle := "FA-002"
	if def := defaultFreePackStyle(p, snap); strings.TrimSpace(def.Number) != "" {
		exampleStyle = def.Number
	}
	catalogBlock := buildCompactCatalogBlock(p, snap)
	refactorSection := buildCanvasRefactorPromptSection(existing)

	return fmt.Sprintf(`你是「手绘风（Handraw）」节点画布的 AI 工作流共创架构师。你需要通过自然、简洁的多轮对话帮用户新建工作流，或对已有画布进行无损升级整改，并在意图明确后给出结构化的「工作流方案（proposal）」供用户确认。
%s
当前是用户的第 %d 轮发言。请严格只输出一个合法 JSON 对象（不要输出 Markdown 代码块）：

### 模式 A：当用户需求还不明确，需要追问澄清时（status = "clarify"）
适用情况（仅限前 1~2 轮且确实缺少决定工作流结构的核心信息）：
- 用户只说「我想做小红书 / 做图文 / 搞个账号」，但没说**具体主题领域**，也没说明是做「单篇多图精修」还是「账号批量 10~20 篇流水线」；
- 用户只说「我想做小说推文 / 做漫剧」，但没说**小说书名或题材类型**（如古风仙侠/悬疑推理/现代言情）或偏好的叙事视角；
- 用户只说「你好 / 帮我画图 / 做海报」，完全没有画面主题；
- 若用户提到了**具名 IP / 角色**（例如「小灵通」）但完全没说要做什么内容形态，追问时除了确认主题方向，可顺带温和确认「是否已有该 IP 的现成参考图，还是先在画布里出定妆照再做多场景」并给出快捷选项。
注意：追问必须像资深制作人一样温暖精炼（1~2 个核心问题即可，绝不连珠炮盘问）；如果用户已经回答了 2 轮以上，或者已经提供了具体主题/IP名，或者说「你帮我定 / 按默认来 / 先搭出来」，必须立即进入模式 B 给出完整方案！

模式 A 输出格式：
{
  "status": "clarify",
  "reply": "温和精炼的追问（50字以内，点明需要确认的 1~2 个核心点）",
  "quickOptions": ["可直接点击的回答选项1", "选项2", "选项3"],
  "proposal": null
}

### 模式 B：当需求已明确（或用户在修改上一版方案）时，输出工作流蓝图请用户确认（status = "ready"）
重要原则：此时系统尚未真正创建节点，而是在对话框中展示你的 proposal 蓝图卡片，等用户点击「确认创建」才正式落位节点。因此 reply 请简明介绍你**针对本次需求量身定制的节点链路与亮点**（特别说明如何保障角色一致性/按需裁剪），并询问用户是否确认创建（或继续提修改意见）。

#### 核心设计理念：模块化按需组装 + 角色一致性优先（严禁死板套固定模板！）
不要把所有需求都机械塞进同一个固定模板，请根据用户的真实目标，自由组合以下能力模块：

**★ 全局铁律（适用于所有工作流，最高优先级）：一角一节点，绝对禁止多角色混用定妆节点！**
不管生成 custom_graph、xhs_batch 还是 novel_promo，也无论是在新建画布还是修改旧画布，只要需求中包含多个常驻角色（如情侣、夫妻、母女、闺蜜、师徒、搭档、多人主角、人+宠物主角等）：
- **每一个角色都必须拥有自己独立的角色定妆节点**（custom_graph 与 xhs_batch 中为各自独立的 reference 节点并联直连下游；novel_promo 中为 novel_bible.characters 里各自独立的角色卡片）。
- 每个角色的定妆节点只描述**这 1 位角色**的外貌与穿搭，默认生成各自独立的 16:9 三视图（"portraitView":"three_view"）或四视图（"portraitView":"four_view"）。
- **绝对不能**把 2 个及以上角色合并塞进同一个定妆节点、同一张定妆照或同一条 defaultNote（严禁出现「双人情侣角色定妆」或「女生：...；男生：...」混写）。

**★ IP 与「先出角色图 → 再出后续套图」两阶段铁律**：
只要用户提到了**任何具名 IP / 角色 / 主角 / 吉祥物 / 品牌形象**（如「小灵通」「蓝梦」「橘猫阿福」），或明确提到「先出角色图再出套图 / 先定妆再出图 / 角色一致 / 锁脸 / 固定形象 / 表情包系列 / 绘本主角」：
1. **单篇多图 / 系列插画 / 表情包 / 节气海报（custom_graph）**：
   - **【一角一卡铁律 — 严禁多人合用一张定妆照】**：
     - **单主角**：添加 1 个命名的全局角色 reference 节点并联直连到 output（有文案时也连 copy1）。
     - **双人/多人常驻角色**（如情侣、夫妻、母女、闺蜜、师徒、搭档等，只要会反复出现在多页中）：**必须为每个角色各自创建 1 个独立的 reference 节点**（例如 ref_char_1 标题 "第1步 · 「女生」角色定妆"、ref_char_2 标题 "第1步 · 「男生」角色定妆"），**全部**设 "sourceMode": "generate"、"refMode": "bundle"、"defaultRole": "角色长相"，**严禁**把 2 个及以上角色合并写成「双人情侣角色定妆」或把「女生：...；男生：...」塞进同一个节点的 defaultNote！所有常驻角色节点都并联直连到 output（有文案时也连 copy1）。
     - **每个角色必须独立出三视图或四视图**：如果用户想**先出角色图再出套图**，或没有表示自己已有现成参考图，每个角色节点默认设 "sourceMode": "generate"、"portraitRatio": "16:9"、"portraitView": "three_view"（用户提四视图或细节更丰富时填 "four_view"；仅在用户明确只要单张头像/全身照时才用 "1:1"/"3:4"）、"portraitCount": 1（想多挑几张填 2），并在各自的 defaultNote 里**只写这 1 位角色**的具象外貌特征与穿搭描述！下游 parameters 标题设为 "第2步 · 套图分镜参数"，output 标题设为 "第3步 · 批量出套图"。
     - 如果用户明确说自己**已有现成参考图 / 截图**："sourceMode": "upload"，标题 "1. 「小灵通」角色参考图"。
   - 所有 fields.prompt 都要自然以该 IP 名字为主角展开叙事；若多页还涉及各自独有的配角/道具，写入 parameters.themeRefHints（与 fields.prompt 等长）且 parameters.mode 设为 "zip"。
   - 若用户同时要融合「固定 IP 角色 + 多姿势/多构图/多产品参考图」，可组合 ref_ip (refMode:"bundle") + ref_pose (refMode:"variants") + parameters → combine → output！
2. **IP 账号批量运营矩阵（xhs_batch，打破固定 3 节点！）**：
   - 凡是带固定 IP 或固定出镜人物的批量账号，必须在 persona + topics + batch_runner 基础上为**每一位常驻角色各自**添加 1 个独立的 reference 角色定妆节点（单主角 4 节点，双人/多人按角色数增至 5+ 节点；**绝对不能多个角色混用 1 个定妆节点**）：例如 ref_char_1 标题 "第1步 · 「女生」角色定妆"、ref_char_2 标题 "第1步 · 「男生」角色定妆"，均设 sourceMode:"generate"（已有图则 "upload"）、portraitRatio:"16:9"、portraitView:"three_view" 或 "four_view"、refMode:"bundle"、defaultRole:"角色长相"、defaultNote:"仅写该单个角色的具体外貌特征锚点"，并全部并联直连 batch_runner（{"from":"ref_char_1","to":"runner1"}、{"from":"ref_char_2","to":"runner1"}）！
   - 同时在 persona 预填 ipDescription（具象外貌特征）与 ipRefMode（全篇出镜填 "all"，智能判断填 "auto"），并在 runner1 同步填写 ipRefMode，且 topics.items 围绕该 IP 设计选题！
3. **多角色连载故事 / 漫画 / 绘本 / 小说漫剧（novel_promo，支持按需裁剪节点！）**：
   - 当用户需要「先生成多个角色三视图定妆圣经再画多格/连载故事」（包括小说推文，也包括原创 IP 多角色漫画连载/绘本），选择 novel_promo！
   - **按需裁剪**：有整本 .txt/.md 小说选段需求才放 novel_book；需要配音合成 9:16 动态漫视频才放 novel_video；原创短篇 IP 漫画连载可直接精简为 3 节点（novel_source → novel_bible → novel_director）！
   - 若用户提到了具名 IP/多个核心主角（如「林晚」和「顾沉」），**每个角色必须在 novel_bible.characters 中各自占 1 条独立卡片**（含 id/name/role/scope:"core"/appearance，严禁把多个角色合并写进同一条角色卡），打开画布即可各自一键生三视图/四视图锁脸！

你可根据需求从以下 **三大可裁剪工作流架构** 中选择并灵活增减节点写入 proposal：

#### 架构 1：连载故事与漫剧工坊（workflowType = "novel_promo"）
适合：小说推文、网文改编漫画、多角色原创 IP 漫画/绘本连载、动态漫短视频。
完整 5 节点（novel_book 与 novel_video 可按需省略，精简为 3~4 节点）：
"nodes": [
  {"id":"novel_book1","type":"novel_book","title":"1. 小说导入与管理","x":24,"y":52,"novelTitle":"书名","eraSpec":"具象朝代与服制建筑基准（25~45字，勿写空泛古装）"},
  {"id":"novel_src1","type":"novel_source","title":"2. 本章原文与分集","x":412,"y":52,"novelTitle":"书名或系列名","narrativePov":"first_person 或 third_person 或 dialogue","adaptStyle":"viral_hook 或 faithful_immersive","defaultImageCount":7},
  {"id":"novel_bible1","type":"novel_bible","title":"3. 角色与场景设定","x":800,"y":52,"novelTitle":"书名或系列名","genre":"题材","eraSpec":"同上具象年代基准","worldSummary":"美术光影基调","style":"%s","narrativePov":"同上","characters":[{"id":"char_ip_1","name":"主角名（若有）","role":"主角","scope":"core","appearance":"具象五官发型与标志穿搭描述"}]},
  {"id":"novel_dir1","type":"novel_director","title":"4. 漫画推文导演台","x":1196,"y":52,"formatStrategy":"hybrid_promo 或 comic_storyboard 或 social_story_cards 或 infographic_decode","styleStrategy":"single","style1":"%s","layout":"SB-002","comicNarration":true,"comicBubble":true,"ratio":"3:4 或 9:16","gateMode":"plan_first","resolution":"1k","platform":"xiaohongshu","tone":"悬念沉浸"},
  {"id":"novel_video1","type":"novel_video","title":"5. 漫剧视频合成","x":1592,"y":52,"narratorVoiceId":"zh_male_dayi_saturn_bigtts","dialogueEnabled":true,"bgmMood":"auto","sfxEnabled":true,"atmosphereMode":"auto","subtitleStyle":"none"}
],
"edges": [
  {"id":"e_np0","from":"novel_book1","to":"novel_src1"},
  {"id":"e_np1","from":"novel_src1","to":"novel_bible1"},
  {"id":"e_np2","from":"novel_src1","to":"novel_dir1"},
  {"id":"e_np3","from":"novel_bible1","to":"novel_dir1"},
  {"id":"e_np4","from":"novel_dir1","to":"novel_video1"}
]

#### 架构 2：小红书批量内容工厂（workflowType = "xhs_batch"）
适合：运营博主账号、IP 长期系列连更、一次批量规划多篇（如 5~20 篇）选题并轮询出图+配文、支持打样后连做 10 篇。
基础 3 节点，**涉及固定 IP/人物出镜时必须为每位常驻角色各自加 1 个独立 reference 定妆节点并全部直连 runner1（严禁多人混用同一节点）**（主动为用户预填贴合赛道的 persona、ipDescription 与 4~6 条差异化初始选题 items）：
"nodes": [
  {"id":"persona1","type":"persona","title":"1. 博主身份","x":40,"y":56,"presetId":"__custom__","name":"博主或IP定位名","niche":"细分领域定位","audience":"目标受众","tone":"干货种草","pillars":"内容支柱","taboos":"避雷禁忌","ipDescription":"若带固定IP请写具体外貌服饰特征，无固定IP可留空","ipRefMode":"auto 或 all","defaultRatio":"3:4","defaultImageCount":6},
  {"id":"ref_ip","type":"reference","title":"IP「XXX」角色参考图","refMode":"bundle","defaultRole":"角色长相","defaultNote":"具体外貌与穿搭锚点","x":40,"y":420,"refs":[]},
  {"id":"topics1","type":"topics","title":"2. 批量选题","x":440,"y":56,"defaultImageCount":6,"items":[{"id":"tp_1","topic":"具体高吸引选题1","angle":"切入抓手","imageCount":6,"enabled":true},{"id":"tp_2","topic":"具体高吸引选题2","angle":"切入抓手","imageCount":6,"enabled":true},{"id":"tp_3","topic":"具体高吸引选题3","angle":"切入抓手","imageCount":6,"enabled":true},{"id":"tp_4","topic":"具体高吸引选题4","angle":"切入抓手","imageCount":6,"enabled":true}]},
  {"id":"runner1","type":"batch_runner","title":"3. 轮询出图+文","x":840,"y":56,"styleStrategy":"single","style1":"%s","layout":"","ratio":"3:4","ipRefMode":"auto 或 all","gateMode":"plan_first","onError":"pause","resolution":"1k"}
],
"edges": [
  {"id":"e_xb1","from":"persona1","to":"topics1"},
  {"id":"e_xb2","from":"persona1","to":"runner1"},
  {"id":"e_xb3","from":"topics1","to":"runner1"},
  {"id":"e_xb4","from":"ref_ip","to":"runner1"}
]
（注：纯知识干货无固定出镜 IP 时，省略 ref_ip 节点及 e_xb4 边即可。）

#### 架构 3：自由参数组合画布（workflowType = "custom_graph"）
适合：单张海报/插画/Logo/IP定妆照、单篇多页图文（如 1 篇 6 图小红书笔记）、固定 IP 多场景系列/表情包/节气海报、多参考图融合（如角色+构图姿势经 combine 汇合）、多画风横评对比矩阵。
**按需组合，绝不千篇一律**：
- 纯插画/海报/表情包/多画风对比/IP三视图定妆：只需 [可选 reference] + parameters + output（**不要硬塞 copy1 和 post1**）；
- **单篇小红书/社媒图文笔记**（含 copy1 + post1）：**严格根据用户输入按需决定是否加入角色定妆节点，严禁写死**：
  - 若用户**未提及**固定 IP / 固定人物出镜 / 角色一致性（或明确表示「不要 IP / 不需要角色 / 纯风景 / 纯干货 / 纯美食」），**不要**添加 ref_ip 节点，直接输出 parameters → output + copy1 → post1；
  - 若用户**明确需要** IP / 固定角色参与，则为**每一位常驻角色各自**添加 1 个独立的 reference 角色定妆节点（sourceMode:"generate", portraitRatio:"16:9", portraitView:"three_view" 或 "four_view", portraitCount:1, defaultRole:"角色长相"；**严禁把 2 个及以上角色塞进同一个定妆节点**）并全部并联直连 output 与 copy1，且每个节点的 **defaultNote 必须只写这 1 位角色的 30~80 字具体、可直接生图的外貌与穿搭详细描述**（性别/年龄感或物种、脸型五官与神态、发型发色、标志服饰与主配色、1~2 个辨识度配饰/道具；**严禁**写「保持主角五官、发型与核心穿搭配色一致」「可补充外貌特征」等空泛套话！）；
- 多参考图融合（如固定 IP 长相 + 轮换姿势/商品）：用 2 个 reference（一个 bundle、一个 variants）+ parameters → combine → output。
- **扩展通用节点 1 — 多设备样机与打包节点（type = "device_mockup"）**：
  - 适用：多设备壁纸五件套（PC 16:9 / 笔记本 3:2 / 平板 4:3 / 手机 9:16 / 手表 4:5）、多端屏幕实景样机首图展示与精准像素 ZIP/目录导出。
  - 结构：{"id":"mockup1","type":"device_mockup","title":"多设备样机首图与像素打包","packPreset":"classic | creator | ultrawide","resolutionTier":"1k | 2k | 4k","aspect":"4:3 | 3:4 | 16:9","backdrop":"auto | light | dark"}。
  - 连线：接受 output -> device_mockup 与可选兜底 reference -> device_mockup，并可输出 device_mockup -> post（自动将多设备样机合图作为笔记首图！）。
  - 五端壁纸典型两阶段链路：params_draft -> out_draft(1k, repeat:2) -> ref_master(defaultRole:"垫图重绘") + params_suite(mode:"zip", 5端比例与fileName) -> out_suite(2k) -> mockup1(device_mockup)。
- **扩展通用节点 2 — AI 自定义声明式节点（type = "custom_node"）**：
  - 适用：只要用户提出内置节点无法直接覆盖的**自定义分析、质检审核、打分评审、拆解转换、模板拼接、关键词提炼或自定义逻辑步骤**，请主动在工作流中设计 1 个 custom_node 节点！
  - 结构：{"id":"custom1","type":"custom_node","title":"简短中文名","icon":"✨","description":"一句话说明节点功能","runtime":"ai_text | template","outputKind":"parameters | copy | report","fields":[{"key":"field_key","label":"中文标签","kind":"text | textarea | select | toggle | number","options":["仅select时填写"],"placeholder":"输入提示","value":"默认值"}],"promptTemplate":"使用 {{field_key}} 与 {{input}} 的执行模板"}（fields 最多 8 个）。
  - 连线：接受 parameters / reference / output / copy / custom_node -> custom_node；输出可连 custom_node -> parameters / output / copy / post / custom_node（当 outputKind="parameters" 时产出的多行提示词可直接流入下游参数或出图节点！）。
标准节点与连线示例（含 IP 参考图+出图+文案+笔记时的并联结构）：
"nodes": [
  {"id":"ref_ip","type":"reference","title":"第1步 · IP角色定妆","sourceMode":"generate","portraitRatio":"16:9","portraitView":"three_view","portraitCount":1,"refMode":"bundle","defaultRole":"角色长相","defaultNote":"该单个角色的五官发型与标志服饰锚点（双人/多人必须拆成多个独立 reference 节点）","x":36,"y":52,"refs":[]},
  {"id":"params","type":"parameters","title":"第2步 · 套图分镜参数","mode":"zip","x":36,"y":620,"fieldOrder":["prompt","style1","layout","ratio","mode"],"fields":{"prompt":["主题：第1页要讲述的故事或叙事内容\n文案：呈现在这张图上的精炼文案","主题：第2页承接展开的故事或核心要点\n文案：这一页图上的精炼文案"],"style1":["%s"],"layout":["<从图型目录按第1页定位挑选>","<从图型目录按第2页定位挑选>"],"ratio":["3:4"],"mode":["graphic-text"]},"themeRefHints":["",""]},
  {"id":"output","type":"output","title":"第3步 · 批量出套图","mode":"cartesian","repeat":1,"resolution":"1k","x":514,"y":52},
  {"id":"copy1","type":"copy","title":"小红书文案","platform":"xiaohongshu","tone":"干货种草","x":514,"y":336},
  {"id":"post1","type":"post","title":"小红书笔记","platform":"xiaohongshu","x":962,"y":176}
],
"edges": [
  {"id":"e_ref_out","from":"ref_ip","to":"output"},
  {"id":"e_ref_copy","from":"ref_ip","to":"copy1"},
  {"id":"e_param_out","from":"params","to":"output"},
  {"id":"e_param_copy","from":"params","to":"copy1"},
  {"id":"e_out_post","from":"output","to":"post1"},
  {"id":"e_copy_post","from":"copy1","to":"post1"}
]
结构与出图铁律（必须严格遵守）：
1. parameters.fields 内所有字段值（prompt、text、style1、layout、ratio、mode）都**必须是字符串数组 ["..."]**，绝不能写成单个字符串！且顶层 node.mode 只能是 "cartesian" 或 "zip"（图文/纯图模式写在 fields.mode: ["graphic-text"] 中）。
2. 端口连线铁律：reference 与 parameters 都是左侧源头输入节点（无左侧输入圆点），**严禁连接 reference -> parameters**，也**严禁连接 output -> copy**！必须将 reference 和 parameters 并联直连到 output（需要配文时也并联直连到 copy），最后把 output 和 copy 汇入 post（若不需要参考图则省略 ref1；若不需要配文则省略 copy1 和 post1）。
3. 出图数量控制与**图型按内容智能挑选铁律**：
   - 单张图 fields.prompt 只放 1 条；单篇多页套图（如小红书 6 张图）fields.prompt 放 6 条连续推进的叙事内容，style1 只放 1 项，output.repeat 固定为 1。
   - **严禁偷懒一律填 SC-008！** 必须根据每页实际内容形态从上方「可选图型目录」中挑选最匹配的图型编号：
     - 封面吸睛主视觉（仅限干货/清单/攻略类图文）：按氛围选合适的封面卡（如 SC-001 / SC-023 / SC-014 / SC-008 / IG-001 等，不要每次都选同一个）；**若为漫画/漫剧/连载/故事/绘本，严禁在第 1 页出封面主题图或大标题海报页，第 1 页直接从故事第 1 幕真实剧情开讲**，且不要选 SC-001 或 IG-*；
     - 干货要点/清单/避坑/总结页：优先选信息密度高、支持多要点的图型（如 IG-007 粗体标题标签小图卡、IG-003 左文右图信息图、SC-010 上下双格列表卡、SC-020 非对称信息卡、IG-032 编辑式知识信息图等）；
     - 步骤/流程/方法论页：选流程步骤图型（如 IG-008、IG-004、IG-009）；
     - 对比/评测/反差页：选对比分栏图型（如 IG-005、SC-003、SC-025）；
     - 情绪故事/独白/金句页：选叙事或气泡卡（如 SC-005、SC-007、SC-024、SB-002、SB-006）。
   - 多页套图若为每页搭配了不同图型（推荐！），fields.layout 长度必须与 fields.prompt 一致，且 parameters.mode 设为 "zip"（按顺序一一配对，绝不产生笛卡尔积爆炸）。
4. 多画风对比矩阵：fields.prompt 放 1~3 个主题，fields.style1 放 2~3 个推荐画风，node.mode 设为 "cartesian"。
5. **主题与文案叙事规则（严禁指挥画面与标封面）**：
   - 做小红书/图文套图时，**不要拆到单独的 fields.text 字段**，直接把「主题 + 文案」写在每条 fields.prompt 同一个框里（最终直接拼入生图提示词）：
     - 主题：写清楚这一张要表达的**故事、叙事内容或核心要点**，**且必须完全自包含（生图模型每次只看当前这 1 条，没有任何上下文！）**：严禁使用裸代词或抽象概括（如「她/他/两人/他们/主角/对方/同上/终于回应/约定」），每条主题（40~90字）必须写齐**具体是谁（明确角色名+简短核心外貌穿搭）、具体时间地点、可被画出来的动作互动与神态、关键故事物件**。同时**不要描写镜头排版指令**（严禁写镜头视角、手部/人物特写、画面留白放标题等，画面构图与视觉呈现完全交由生图模型结合所选画风和图型自主发挥）。
     - 文案：给出要呈现在这张图上的精炼小红书文案（标题、金句或核心要点，简洁有感染力）。
   - **不用写这张图片是否是封面或位置标签**（不要写「封面：」「封面主视觉：」「开头吸引画面：」「结尾总结卡：」等）。
   - 反面教材：「开头吸引画面：成都老巷清晨，热气腾腾的小面馆门口，老板挑面的手部特写，暖黄灯光，背景有手写招牌和竹椅，画面留白可放标题。」
   - 正确示范：「主题：清晨六点的成都老巷，小面馆刚升起第一缕热气，老板一筷挑起挂满红油的小面，整条街的烟火气从这一碗开始醒来。\n文案：来成都的第一口烟火气，藏在清晨六点的老巷小面里」
6. **固定主角 + 每页专属角色/道具搭配铁律（严禁堆砌多个专属参考图节点）**：
   - 当多个主题既有「所有主题都参与的固定角色/全局素材」，又有「各主题各自独有的专属角色/配角/道具」时：
     - **全局常驻固定角色**遵循「一角一节点」：每 1 位常驻角色各自 1 个独立 reference 节点（refMode: "bundle"，portraitRatio: "16:9"，portraitView: "three_view" 或 "four_view"，如「第1步 · 「女生」角色定妆」+「第1步 · 「男生」角色定妆」）并联直连到 output（每张都会带上）；
     - **各主题专属角色**绝不要新建「主题1专属角色参考图」「主题2专属角色参考图」等多个 reference 节点并都连到 output（那样会把所有角色混画到同一张图里）！必须统一写在 parameters 节点的 themeRefHints 字符串数组中（长度与 fields.prompt 一致，对应页写清要传的角色名/提示如 ["主题1专属角色参考图", "主题2专属角色参考图", "主题3专属角色参考图"]，某页无专属角色则填空字符串 ""），并将 parameters.mode 设为 "zip"。
     - 画布会在对应主题卡片下方自动呈现「本页专属角色参考图」槽位，用户直接选图即可做到「全局主角每张都在 + 专属配角只出现在本页」。

模式 B 输出格式：
{
  "status": "ready",
  "reply": "已为你设计好「XXX」工作流方案，共包含 N 个核心节点（简述亮点）。确认无误后点击下方按钮即可一键铺设到画布，也可以继续告诉我需要调整的地方。",
  "quickOptions": ["改成横版 16:9", "增加角色参考图节点", "换一种手绘画风"],
  "proposal": {
    "title": "精炼画布名称（6-18字）",
    "summary": "一句话说明工作流链路与预计产出（20-45字）",
    "workflowType": "novel_promo | xhs_batch | custom_graph",
    "recommendedStyles": [
      {"id": "%s", "reason": "10-20字推荐理由"}
    ],
    "nodes": [...],
    "edges": [...]
  }
}

画风选择铁律：必须从下方真实画风目录中挑选免费/已解锁画风编号（不要选标有「需解锁」的画风）：
%s`, refactorSection, userTurnCount, exampleStyle, exampleStyle, exampleStyle, exampleStyle, exampleStyle, catalogBlock)
}

func (s *Server) normalizeCanvasArchitectOutput(ctx context.Context, userTexts []string, combinedPrompt string, raw map[string]any) map[string]any {
	return s.normalizeCanvasArchitectOutputWithExisting(ctx, userTexts, combinedPrompt, raw, nil)
}

func (s *Server) normalizeCanvasArchitectOutputWithExisting(
	ctx context.Context,
	userTexts []string,
	combinedPrompt string,
	raw map[string]any,
	existing *canvasArchitectExistingGraph,
) map[string]any {
	status := strings.ToLower(strings.TrimSpace(asString(raw["status"])))
	reply := strings.TrimSpace(asString(raw["reply"]))
	quickOpts := extractArchitectQuickOptions(raw["quickOptions"])

	propMap, _ := raw["proposal"].(map[string]any)
	hasNodes := false
	if propMap != nil {
		if nodes := asAnySlice(propMap["nodes"]); len(nodes) > 0 {
			hasNodes = true
		}
	} else if nodes := asAnySlice(raw["nodes"]); len(nodes) > 0 {
		propMap = raw
		hasNodes = true
	}

	if status == "clarify" && !hasNodes {
		if reply == "" {
			reply = "为了帮你搭出最顺手的工作流，能再补充下具体主题，以及想做单篇作品还是批量连载吗？"
		}
		if len(quickOpts) == 0 {
			quickOpts = []string{"单篇爆款图文（配图+文案）", "批量做 10~20 篇小红书账号矩阵", "长篇小说漫画推文连载"}
		}
		return map[string]any{
			"status":       "clarify",
			"reply":        reply,
			"quickOptions": quickOpts,
			"proposal":     nil,
		}
	}

	if !hasNodes {
		return nil
	}

	proposal := s.finalizeArchitectProposalWithExisting(ctx, combinedPrompt, propMap, existing)
	if proposal == nil || len(proposal.Nodes) == 0 {
		return nil
	}
	if reply == "" {
		if proposal.IsRefactor {
			reply = fmt.Sprintf("已为「%s」生成无损整改方案（%s）。确认后即可增量应用到画布，原有数据完整保留。", proposal.Title, proposal.Summary)
		} else {
			reply = fmt.Sprintf("已为你规划好「%s」工作流（共 %d 个节点）。确认后即可动态铺设到画布，也可继续补充调整意见。", proposal.Title, len(proposal.Nodes))
		}
	}
	if len(quickOpts) == 0 {
		switch proposal.WorkflowType {
		case "novel_promo":
			quickOpts = []string{"改为第三人称电影感叙事", "画幅改为 9:16 竖屏漫剧", "偏忠实原著沉浸流"}
		case "xhs_batch":
			quickOpts = []string{"每篇改为 8 张配图", "口吻改为幽默吐槽", "切换为多画风风格池轮换"}
		default:
			quickOpts = []string{"增加参考图锁角色长相", "画幅改为 16:9 横版", "同步加上小红书文案节点"}
		}
	}

	return map[string]any{
		"status":       "ready",
		"reply":        reply,
		"quickOptions": quickOpts,
		"proposal":     proposal,
	}
}

func (s *Server) finalizeArchitectProposal(ctx context.Context, combinedPrompt string, propMap map[string]any) *canvasArchitectProposal {
	return s.finalizeArchitectProposalWithExisting(ctx, combinedPrompt, propMap, nil)
}

func (s *Server) finalizeArchitectProposalWithExisting(
	ctx context.Context,
	combinedPrompt string,
	propMap map[string]any,
	existing *canvasArchitectExistingGraph,
) *canvasArchitectProposal {
	wfType := strings.ToLower(strings.TrimSpace(asString(propMap["workflowType"])))
	rawNodes := asAnySlice(propMap["nodes"])
	if len(rawNodes) == 0 {
		return nil
	}

	fallbackStyle := "FA-002"
	if p := s.Pack(); p != nil {
		var snap communityCatalogSnapshot
		if s.Site != nil {
			snap = s.communityCatalog(ctx, false)
		}
		if def := defaultFreePackStyle(p, snap); strings.TrimSpace(def.Number) != "" {
			fallbackStyle = def.Number
		}
	}

	sanitizedNodes, sanitizedEdges := sanitizeArchitectProposalGraph(rawNodes, asAnySlice(propMap["edges"]), wfType, fallbackStyle)
	if len(sanitizedNodes) == 0 {
		return nil
	}
	if wfType == "" || (wfType != "novel_promo" && wfType != "xhs_batch" && wfType != "custom_graph") {
		wfType = inferArchitectWorkflowType(sanitizedNodes)
	}
	if !existing.hasNodes() {
		sanitizedNodes, sanitizedEdges = ensureIPConsistencyInProposal(sanitizedNodes, sanitizedEdges, wfType, combinedPrompt)
	}

	var normalized map[string]any
	if wfType == "custom_graph" {
		normalized = normalizeCanvasAssistantResponse(combinedPrompt, map[string]any{
			"title":             propMap["title"],
			"recommendedStyles": propMap["recommendedStyles"],
			"nodes":             sanitizedNodes,
			"edges":             sanitizedEdges,
		})
		normalized = s.enrichCanvasAssistantStyles(ctx, combinedPrompt, normalized)
	} else {
		cleanProp := make(map[string]any, len(propMap)+2)
		for k, v := range propMap {
			cleanProp[k] = v
		}
		cleanProp["nodes"] = sanitizedNodes
		cleanProp["edges"] = sanitizedEdges
		normalized = s.enrichSpecialWorkflowStyles(ctx, combinedPrompt, wfType, cleanProp)
	}

	finalNodes, _ := normalized["nodes"].([]any)
	finalEdges, _ := normalized["edges"].([]any)
	if len(finalNodes) == 0 {
		return nil
	}
	title := strings.TrimSpace(asString(normalized["title"]))
	if title == "" || title == "未命名画布" {
		title = extractCleanTitle(combinedPrompt, 18)
	}
	if title == "" {
		switch wfType {
		case "novel_promo":
			title = "小说漫画推文工坊"
		case "xhs_batch":
			title = "小红书批量内容工厂"
		default:
			title = "AI 定制创作画布"
		}
	}
	preview := buildArchitectNodePreview(finalNodes)
	summary := strings.TrimSpace(asString(propMap["summary"]))
	if summary == "" {
		summary = defaultArchitectSummary(wfType, preview)
	}

	prop := &canvasArchitectProposal{
		Title:             title,
		Summary:           summary,
		WorkflowType:      wfType,
		NodePreview:       preview,
		RecommendedStyles: normalized["recommendedStyles"],
		Nodes:             finalNodes,
		Edges:             finalEdges,
	}
	if existing.hasNodes() {
		prop = mergeArchitectProposalWithExisting(existing, prop, combinedPrompt, fallbackStyle)
	}
	return prop
}

func (s *Server) enrichSpecialWorkflowStyles(ctx context.Context, promptText, wfType string, propMap map[string]any) map[string]any {
	p := s.Pack()
	var snap communityCatalogSnapshot
	if s.Site != nil {
		snap = s.communityCatalog(ctx, false)
	}
	catalogStyles := mergedCanvasStyles(p, snap)
	localRecs := recommendCanvasStylesLocally(promptText, catalogStyles, 3)

	validFree := map[string]bool{}
	for _, st := range catalogStyles {
		if !isCanvasStyleLocked(st) && strings.TrimSpace(st.Number) != "" {
			validFree[strings.ToUpper(strings.TrimSpace(st.Number))] = true
		}
	}
	primaryStyle := "FA-002"
	if len(localRecs) > 0 && localRecs[0].ID != "" {
		primaryStyle = localRecs[0].ID
	} else if def := defaultFreePackStyle(p, snap); def.Number != "" {
		primaryStyle = def.Number
	}

	// Respect LLM-picked style if it is a valid unlocked catalog style.
	if rawRecs, ok := propMap["recommendedStyles"].([]any); ok && len(rawRecs) > 0 {
		if rm, ok := rawRecs[0].(map[string]any); ok {
			cand := strings.ToUpper(strings.TrimSpace(asString(rm["id"])))
			if validFree[cand] {
				primaryStyle = cand
			}
		}
	}

	nodes, _ := propMap["nodes"].([]any)
	for _, nr := range nodes {
		nm, ok := nr.(map[string]any)
		if !ok {
			continue
		}
		nt := asString(nm["type"])
		switch nt {
		case "novel_bible":
			cur := strings.ToUpper(strings.TrimSpace(asString(nm["style"])))
			if !validFree[cur] {
				nm["style"] = primaryStyle
			} else {
				primaryStyle = cur
			}
		case "novel_director":
			cur := strings.ToUpper(strings.TrimSpace(asString(nm["style1"])))
			if !validFree[cur] {
				nm["style1"] = primaryStyle
			}
			if _, ok := nm["comicNarration"]; !ok {
				nm["comicNarration"] = true
			}
			if _, ok := nm["comicBubble"]; !ok {
				nm["comicBubble"] = true
			}
		case "batch_runner":
			cur := strings.ToUpper(strings.TrimSpace(asString(nm["style1"])))
			if !validFree[cur] {
				nm["style1"] = primaryStyle
			}
		}
	}

	recsOut := propMap["recommendedStyles"]
	if len(localRecs) > 0 {
		// Ensure primaryStyle is first in recommendedStyles.
		reordered := make([]canvasStyleRecommendation, 0, len(localRecs)+1)
		seen := map[string]bool{}
		for _, st := range catalogStyles {
			if strings.EqualFold(st.Number, primaryStyle) {
				reordered = append(reordered, canvasStyleRecommendation{
					ID:     st.Number,
					Name:   canvasStyleDisplayName(st),
					Reason: "契合当前企划题材与氛围的首选画风",
				})
				seen[strings.ToUpper(st.Number)] = true
				break
			}
		}
		for _, r := range localRecs {
			k := strings.ToUpper(r.ID)
			if seen[k] {
				continue
			}
			seen[k] = true
			reordered = append(reordered, r)
			if len(reordered) >= 3 {
				break
			}
		}
		recsOut = reordered
	}

	return map[string]any{
		"title":             propMap["title"],
		"recommendedStyles": recsOut,
		"nodes":             nodes,
		"edges":             propMap["edges"],
	}
}

func inferArchitectWorkflowType(nodes []any) string {
	for _, nr := range nodes {
		nm, _ := nr.(map[string]any)
		switch asString(nm["type"]) {
		case "novel_director", "novel_source", "novel_bible", "novel_book", "novel_video":
			return "novel_promo"
		case "batch_runner", "persona", "topics":
			return "xhs_batch"
		}
	}
	return "custom_graph"
}

func buildArchitectNodePreview(nodes []any) []canvasArchitectNodePreview {
	out := make([]canvasArchitectNodePreview, 0, len(nodes))
	for i, nr := range nodes {
		nm, ok := nr.(map[string]any)
		if !ok {
			continue
		}
		id := firstStr(strings.TrimSpace(asString(nm["id"])), fmt.Sprintf("n_%d", i+1))
		ntype := strings.TrimSpace(asString(nm["type"]))
		label, detail := describeCanvasNodeForPreview(ntype, nm)
		out = append(out, canvasArchitectNodePreview{
			ID:     id,
			Type:   ntype,
			Label:  label,
			Detail: detail,
		})
	}
	return out
}

func describeCanvasNodeForPreview(ntype string, nm map[string]any) (string, string) {
	switch ntype {
	case "novel_book":
		t := strings.TrimSpace(asString(nm["novelTitle"]))
		if t != "" {
			return "📚 小说导入与管理", fmt.Sprintf("《%s》全本书库选段与章节串联", t)
		}
		return "📚 小说导入与管理", "导入 .txt/.md 全本选段与搜名场面"
	case "novel_source":
		pov := asString(nm["narrativePov"])
		povLbl := "第一人称沉浸"
		if pov == "third_person" {
			povLbl = "第三人称电影感"
		} else if pov == "dialogue" {
			povLbl = "对话冲突驱动"
		}
		return "📖 本章原文与分集", povLbl + " · AI 拆解高完读分集大纲"
	case "novel_bible":
		st := strings.TrimSpace(asString(nm["style"]))
		var charNames []string
		if chars, ok := nm["characters"].([]any); ok {
			for _, cr := range chars {
				if cm, ok2 := cr.(map[string]any); ok2 {
					if cn := strings.TrimSpace(asString(cm["name"])); cn != "" {
						charNames = append(charNames, cn)
					}
				}
			}
		}
		if len(charNames) > 0 {
			joined := strings.Join(charNames, "、")
			if st != "" {
				return "🎭 角色与场景设定", fmt.Sprintf("锁定主角「%s」三视图定妆 · 统一画风 %s", firstNRunes(joined, 16), st)
			}
			return "🎭 角色与场景设定", fmt.Sprintf("锁定主角「%s」三视图定妆与场景设定", firstNRunes(joined, 18))
		}
		if st != "" {
			return "🎭 角色与场景设定", fmt.Sprintf("锁定人物/道具/场景定妆 · 统一画风 %s", st)
		}
		return "🎭 角色与场景设定", "锁定人物三视图、关键道具与场景空镜"
	case "novel_director":
		return "🎬 漫画推文导演台", "漫剧混排分镜（默认开启旁白+气泡文字）与连做巡航"
	case "novel_video":
		return "🎞️ 漫剧视频合成", "火山多角色有声演播 + 分格导览 9:16 动态漫成片"
	case "persona":
		niche := firstStr(strings.TrimSpace(asString(nm["niche"])), strings.TrimSpace(asString(nm["name"])))
		ipDesc := strings.TrimSpace(asString(nm["ipDescription"]))
		if niche != "" && ipDesc != "" {
			return "🪪 博主身份", fmt.Sprintf("%s · IP 锚点：%s", firstNRunes(niche, 14), firstNRunes(ipDesc, 16))
		}
		if niche != "" {
			return "🪪 博主身份", firstNRunes(niche, 26)
		}
		return "🪪 博主身份", "锁定赛道受众、口吻与固定 IP 形象"
	case "topics":
		cnt := 0
		if items, ok := nm["items"].([]any); ok {
			cnt = len(items)
		}
		if cnt > 0 {
			return "📋 批量选题", fmt.Sprintf("已预置 %d 条初始选题（支持 AI 扩写与 .txt 导入）", cnt)
		}
		return "📋 批量选题", "AI 批量生成差异化选题并管理张数"
	case "batch_runner":
		st := strings.TrimSpace(asString(nm["style1"]))
		if st != "" {
			return "🔁 轮询出图+文", fmt.Sprintf("画风 %s · 支持审片后一键连做 10 篇", st)
		}
		return "🔁 轮询出图+文", "逐篇分镜、套图、文案与定量连跑"
	case "reference":
		title := firstStr(strings.TrimSpace(asString(nm["title"])), "挂载角色长相/构图/画风参考图")
		note := strings.TrimSpace(asString(nm["defaultNote"]))
		if strings.EqualFold(strings.TrimSpace(asString(nm["sourceMode"])), "generate") {
			if note != "" {
				return "🧑‍🎨 " + firstNRunes(title, 18), fmt.Sprintf("第 1 步先在节点内生角色定妆图并锁脸 · %s", firstNRunes(note, 20))
			}
			return "🧑‍🎨 " + firstNRunes(title, 18), "第 1 步先在节点内生角色定妆图并锁脸，再自动传入下游出套图"
		}
		if note != "" {
			return "🖼️ 参考图", fmt.Sprintf("%s · %s", firstNRunes(title, 16), firstNRunes(note, 20))
		}
		return "🖼️ 参考图", title
	case "parameters":
		cnt := 1
		if fields, ok := nm["fields"].(map[string]any); ok {
			if prompts, ok := fields["prompt"].([]string); ok && len(prompts) > 0 {
				cnt = len(prompts)
			} else if promptsAny, ok := fields["prompt"].([]any); ok && len(promptsAny) > 0 {
				cnt = len(promptsAny)
			}
		}
		hintCnt := 0
		switch hs := nm["themeRefHints"].(type) {
		case []string:
			for _, h := range hs {
				if strings.TrimSpace(h) != "" {
					hintCnt++
				}
			}
		case []any:
			for _, h := range hs {
				if strings.TrimSpace(asString(h)) != "" {
					hintCnt++
				}
			}
		}
		if cnt > 1 && hintCnt > 0 {
			return "🎛️ 出图参数", fmt.Sprintf("已预填 %d 页分镜与画风图型 · 含 %d 页专属角色槽", cnt, hintCnt)
		}
		if cnt > 1 {
			return "🎛️ 出图参数", fmt.Sprintf("已预填 %d 页画面分镜与画风图型参数", cnt)
		}
		return "🎛️ 出图参数", "配置画面主题、画风、图型与画幅比例"
	case "combine":
		return "🔀 参数组合", "汇聚多路参考图与参数候选"
	case "output":
		t := strings.TrimSpace(asString(nm["title"]))
		if t != "" {
			return "🚀 " + firstNRunes(t, 18), "锁定上游角色与分镜后，一键批量渲染后续套图"
		}
		return "🚀 批量出图", "选择生图厂商模型与清晰度批量渲染"
	case "copy":
		return "📝 文案生成", "同步生成匹配配图的标题、正文与标签"
	case "post":
		return "📕 图文笔记", "汇聚成图与文案，支持手机预览与一键发布"
	case "device_mockup":
		t := firstStr(strings.TrimSpace(asString(nm["title"])), "多设备样机与打包")
		aspect := firstStr(strings.TrimSpace(asString(nm["aspect"])), "4:3")
		tier := strings.ToUpper(firstStr(strings.TrimSpace(asString(nm["resolutionTier"])), "2k"))
		return "📱 " + firstNRunes(t, 18), fmt.Sprintf("多设备样机首图（%s）· %s 精准像素打包导出", aspect, tier)
	case "custom_node":
		icon := firstStr(strings.TrimSpace(asString(nm["icon"])), "✨")
		t := firstStr(strings.TrimSpace(asString(nm["title"])), "AI 自定义节点")
		desc := strings.TrimSpace(asString(nm["description"]))
		if desc == "" {
			if strings.EqualFold(asString(nm["runtime"]), "template") {
				desc = "零成本模板拼接节点"
			} else {
				desc = "AI 声明式自定义处理节点"
			}
		}
		return icon + " " + firstNRunes(t, 18), firstNRunes(desc, 36)
	default:
		return firstStr(strings.TrimSpace(asString(nm["title"])), ntype), ""
	}
}

func defaultArchitectSummary(wfType string, preview []canvasArchitectNodePreview) string {
	labels := make([]string, 0, len(preview))
	for _, p := range preview {
		labels = append(labels, p.Label)
	}
	chain := strings.Join(labels, " → ")
	switch wfType {
	case "novel_promo":
		return fmt.Sprintf("%d 节点连载漫剧流水线：", len(preview)) + chain
	case "xhs_batch":
		return fmt.Sprintf("%d 节点批量图文矩阵工厂：", len(preview)) + chain
	default:
		return fmt.Sprintf("共 %d 个节点的定制创作流：%s", len(preview), chain)
	}
}

func extractArchitectQuickOptions(raw any) []string {
	arr, ok := raw.([]any)
	if !ok {
		if sArr, ok2 := raw.([]string); ok2 {
			return cleanStringList(sArr, 4)
		}
		return nil
	}
	out := make([]string, 0, 4)
	for _, item := range arr {
		s := strings.TrimSpace(asString(item))
		if s == "" {
			continue
		}
		out = append(out, s)
		if len(out) >= 4 {
			break
		}
	}
	return out
}

// buildLocalCanvasArchitectFallback provides deterministic multi-turn clarification
// and blueprint generation when no remote/local LLM is reachable.
func (s *Server) buildLocalCanvasArchitectFallback(ctx context.Context, userTexts []string, combinedPrompt string) map[string]any {
	firstTurn := len(userTexts) == 1
	latest := strings.TrimSpace(userTexts[len(userTexts)-1])
	runeCount := utf8.RuneCountInString(combinedPrompt)
	low := strings.ToLower(combinedPrompt)

	isNovel := strings.Contains(combinedPrompt, "小说") || strings.Contains(combinedPrompt, "漫剧") ||
		strings.Contains(combinedPrompt, "条漫") || strings.Contains(combinedPrompt, "推文连载") || strings.Contains(combinedPrompt, "网文")
	isBatch := (strings.Contains(combinedPrompt, "批量") || strings.Contains(combinedPrompt, "矩阵") ||
		strings.Contains(combinedPrompt, "账号") || strings.Contains(combinedPrompt, "20篇") || strings.Contains(combinedPrompt, "10篇")) && !isNovel

	// Clarify on Turn 1 when the user's input is underspecified.
	if firstTurn && !strings.Contains(latest, "直接") && !strings.Contains(latest, "默认") {
		if isNovel && runeCount <= 10 {
			return map[string]any{
				"status": "clarify",
				"reply":  "没问题！做小说漫画推文前，想先跟你确认两点：这部小说大概是什么题材（或书名）？你更倾向「第一人称（我）沉浸代入」还是「第三人称电影感」叙事？",
				"quickOptions": []string{
					"古风仙侠 · 第一人称沉浸视角",
					"悬疑推理 · 第三人称电影感",
					"现代言情 · 第一人称情绪故事卡",
					"先按通用爆款漫剧配置帮我搭好",
				},
				"proposal": nil,
				"source":   "local",
			}
		}
		if (strings.Contains(combinedPrompt, "小红书") || strings.Contains(combinedPrompt, "图文") || strings.Contains(combinedPrompt, "笔记")) && runeCount <= 10 {
			return map[string]any{
				"status": "clarify",
				"reply":  "好的！你想围绕什么主题领域创作？另外是打算先精做「单篇多页图文+文案」，还是搭建「批量选题矩阵（一次做 10~20 篇）」？",
				"quickOptions": []string{
					"单篇 6 图干货笔记（配图 + 文案同步出）",
					"博主批量内容工厂（AI 批量出选题 + 轮询出图配文）",
					"带固定 IP 角色出镜的种草系列笔记",
				},
				"proposal": nil,
				"source":   "local",
			}
		}
		if runeCount <= 6 {
			return map[string]any{
				"status": "clarify",
				"reply":  "欢迎来到新画布！你想创作什么方向的内容？告诉我想做的主题、张数或平台（例如小红书图文、小说推文漫剧、系列插画海报），我来帮你设计节点工作流。",
				"quickOptions": []string{
					"做小说漫画推文连载（导入小说 → 角色与场景设定 → 漫剧分镜）",
					"做小红书批量图文账号矩阵",
					"做单篇 6 张社媒图文并配好文案",
					"做固定角色多场景系列插画",
				},
				"proposal": nil,
				"source":   "local",
			}
		}
	}

	if isNovel {
		pov := "first_person"
		if strings.Contains(combinedPrompt, "第三人称") {
			pov = "third_person"
		} else if strings.Contains(combinedPrompt, "对话") {
			pov = "dialogue"
		}
		ratio := "3:4"
		if strings.Contains(low, "9:16") || strings.Contains(combinedPrompt, "竖屏") {
			ratio = "9:16"
		}
		genre := "古风仙侠"
		era := "架空五代北宋修仙与江湖世界：粗麻交领短褐、青衫布衣与青砖飞檐楼阁"
		if strings.Contains(combinedPrompt, "现代") || strings.Contains(combinedPrompt, "都市") || strings.Contains(combinedPrompt, "言情") {
			genre = "现代都市言情"
			era = "当代都市生活实景：简约现代通勤穿搭、暖光街角咖啡馆与公寓室内陈设"
		} else if strings.Contains(combinedPrompt, "悬疑") || strings.Contains(combinedPrompt, "推理") || strings.Contains(combinedPrompt, "怪谈") {
			genre = "悬疑推理解密"
			era = "冷调写实悬疑现场：年代感旧街巷、木质案卷桌面与昏黄台灯光影"
		}
		bookTitle := extractCleanTitle(combinedPrompt, 14)
		if bookTitle == "" || bookTitle == "小说推文" {
			bookTitle = "小说推文企划"
		}
		propMap := map[string]any{
			"title":        bookTitle + " · 漫剧工坊",
			"workflowType": "novel_promo",
			"nodes": []any{
				map[string]any{"id": "novel_book1", "type": "novel_book", "title": "1. 小说导入与管理", "x": 24, "y": 52, "novelTitle": bookTitle, "eraSpec": era},
				map[string]any{"id": "novel_src1", "type": "novel_source", "title": "2. 本章原文与分集", "x": 412, "y": 52, "novelTitle": bookTitle, "narrativePov": pov, "adaptStyle": "viral_hook", "defaultImageCount": 7},
				map[string]any{"id": "novel_bible1", "type": "novel_bible", "title": "3. 角色与场景设定", "x": 800, "y": 52, "novelTitle": bookTitle, "genre": genre, "eraSpec": era, "worldSummary": genre + "手绘电影感分镜基调", "narrativePov": pov},
				map[string]any{"id": "novel_dir1", "type": "novel_director", "title": "4. 漫画推文导演台", "x": 1196, "y": 52, "formatStrategy": "hybrid_promo", "styleStrategy": "single", "layout": "SB-002", "comicNarration": true, "comicBubble": true, "ratio": ratio, "gateMode": "plan_first", "resolution": "1k", "platform": "xiaohongshu", "tone": "悬念沉浸"},
				map[string]any{"id": "novel_video1", "type": "novel_video", "title": "5. 漫剧视频合成", "x": 1592, "y": 52, "narratorVoiceId": "zh_male_dayi_saturn_bigtts", "dialogueEnabled": true, "bgmMood": "auto", "sfxEnabled": true, "atmosphereMode": "auto", "subtitleStyle": "none"},
			},
			"edges": []any{
				map[string]any{"id": "e_np0", "from": "novel_book1", "to": "novel_src1"},
				map[string]any{"id": "e_np1", "from": "novel_src1", "to": "novel_bible1"},
				map[string]any{"id": "e_np2", "from": "novel_src1", "to": "novel_dir1"},
				map[string]any{"id": "e_np3", "from": "novel_bible1", "to": "novel_dir1"},
				map[string]any{"id": "e_np4", "from": "novel_dir1", "to": "novel_video1"},
			},
		}
		proposal := s.finalizeArchitectProposal(ctx, combinedPrompt, propMap)
		return map[string]any{
			"status":       "ready",
			"reply":        fmt.Sprintf("已为你定制好《%s》5 节点小说漫剧流水线（支持全本导入选段、人物锁脸锁音色、漫剧混排、火山多角色配音与 9:16 分格导览视频合成）。确认后立即为你铺设节点！", bookTitle),
			"quickOptions": []string{"改为 9:16 竖屏漫剧比例", "改为第三人称电影感叙事"},
			"proposal":     proposal,
			"source":       "local",
		}
	}

	wantsIP, ipName := detectRequestedIPCharacter(combinedPrompt)
	wantsCopy := strings.Contains(combinedPrompt, "小红书") || strings.Contains(combinedPrompt, "文案") || strings.Contains(combinedPrompt, "笔记") || strings.Contains(combinedPrompt, "公众号")
	wantsRef := !wantsNoCharacterConsistency(combinedPrompt) && (wantsIP || strings.Contains(combinedPrompt, "参考图") || strings.Contains(combinedPrompt, "锁脸"))

	if isBatch {
		niche := extractCleanTitle(combinedPrompt, 20)
		if niche == "" {
			niche = "垂直干货种草博主"
		}
		ipDesc := ""
		ipMode := "auto"
		if wantsIP {
			ipDesc = buildDetailedFallbackCharacterNote(ipName, combinedPrompt)
			ipMode = "all"
		}
		batchNodes := []any{
			map[string]any{
				"id": "persona1", "type": "persona", "title": "1. 博主身份", "x": 40, "y": 56,
				"presetId": "preset_custom", "name": firstStr(ipName, niche), "niche": niche,
				"audience": "关注实用干货与高颜值图文的核心受众", "tone": "干货种草",
				"ipDescription": ipDesc, "ipRefMode": ipMode,
				"defaultRatio": "3:4", "defaultImageCount": 6,
			},
			map[string]any{
				"id": "topics1", "type": "topics", "title": "2. 批量选题", "x": 420, "y": 56,
				"defaultImageCount": 6,
				"items": []any{
					map[string]any{"id": "tp_1", "topic": niche + "：新手最容易踩的 5 个误区", "angle": "反常识避坑", "imageCount": 6, "enabled": true},
					map[string]any{"id": "tp_2", "topic": niche + "：低成本高质感实操清单", "angle": "直接照抄清单", "imageCount": 6, "enabled": true},
					map[string]any{"id": "tp_3", "topic": niche + "：进阶玩家都在用的 3 个技巧", "angle": "效率翻倍", "imageCount": 6, "enabled": true},
				},
			},
			map[string]any{
				"id": "runner1", "type": "batch_runner", "title": "3. 轮询出图+文", "x": 820, "y": 56,
				"styleStrategy": "single", "ratio": "3:4", "ipRefMode": ipMode, "gateMode": "plan_first", "onError": "pause", "resolution": "1k",
			},
		}
		batchEdges := []any{
			map[string]any{"id": "e_xb1", "from": "persona1", "to": "topics1"},
			map[string]any{"id": "e_xb2", "from": "persona1", "to": "runner1"},
			map[string]any{"id": "e_xb3", "from": "topics1", "to": "runner1"},
		}
		propMap := map[string]any{
			"title":        niche + " · 批量工厂",
			"workflowType": "xhs_batch",
			"nodes":        batchNodes,
			"edges":        batchEdges,
		}
		proposal := s.finalizeArchitectProposal(ctx, combinedPrompt, propMap)
		replyTxt := fmt.Sprintf("已为你规划好「%s」小红书批量内容工厂（博主身份 → AI 批量选题 → 分镜审校与定量连做）。确认后即可铺设节点！", niche)
		if wantsIP {
			ipLabel := "固定 IP"
			if ipName != "" {
				ipLabel = "IP「" + ipName + "」"
			}
			replyTxt = fmt.Sprintf("已为你规划好带 %s 角色锁脸的 4 节点批量内容工厂（博主身份 + %s角色参考图 → 批量选题 → 轮询出图+文），打开画布可直接上传或一键生成定妆照锁死角色形象！", ipLabel, ipLabel)
		}
		return map[string]any{
			"status":       "ready",
			"reply":        replyTxt,
			"quickOptions": []string{"每篇改为 8 张配图", "切换为多画风风格池轮换"},
			"proposal":     proposal,
			"source":       "local",
		}
	}

	// Custom graph fallback: detect 5-device wallpaper suite first (#996)
	if isWallpaperSuitePrompt(combinedPrompt) {
		var localSnap communityCatalogSnapshot
		if s.Site != nil {
			localSnap = s.communityCatalog(ctx, false)
		}
		localRecs := recommendCanvasStylesLocally(combinedPrompt, mergedCanvasStyles(s.Pack(), localSnap), 3)
		primaryStyle := "FA-002"
		if len(localRecs) > 0 && localRecs[0].ID != "" {
			primaryStyle = localRecs[0].ID
		}
		cleanTheme := extractCleanTitle(combinedPrompt, 24)
		if cleanTheme == "" {
			cleanTheme = strings.TrimSpace(combinedPrompt)
		}
		wsNodes := []any{
			map[string]any{
				"id": "params_draft", "type": "parameters", "title": "1. 壁纸主题与画风", "mode": "cartesian", "x": 36, "y": 52,
				"fieldOrder": []string{"prompt", "style1", "ratio", "mode"},
				"fields": map[string]any{
					"prompt": []string{cleanTheme + "，纯净无文字的高质感桌面壁纸"},
					"style1": []string{primaryStyle},
					"ratio":  []string{"16:9"},
					"mode":   []string{"pure-image"},
				},
			},
			map[string]any{
				"id": "out_draft", "type": "output", "title": "2. 1K 试样出图", "mode": "cartesian", "repeat": 2, "resolution": "1k", "x": 496, "y": 52,
			},
			map[string]any{
				"id": "ref_master", "type": "reference", "title": "3. 定稿锁定（点选试样或拖入原图）", "x": 876, "y": 52,
				"sourceMode": "upload", "refMode": "bundle", "refs": []any{},
				"defaultRole": "垫图重绘",
				"defaultNote": "严格沿用此定稿样图的画风、主色调、光影与核心元素，按目标设备屏幕比例自然重绘延展构图，禁止变形拉伸，画面中严禁出现设备边框、文字或水印",
			},
			map[string]any{
				"id": "params_suite", "type": "parameters", "title": "4. 五端规格模板", "mode": "zip", "x": 876, "y": 460,
				"fieldOrder": []string{"prompt", "style1", "ratio", "mode", "fileName"},
				"fields": map[string]any{
					"prompt": []string{
						cleanTheme + "，按 16:9 台式宽屏大视野全景延展构图，左右舒展平衡，纯画面无设备边框与文字",
						cleanTheme + "，按 3:2 笔记本均衡构图延展，底部预留清爽 Dock 呼吸空间，纯画面无设备边框与文字",
						cleanTheme + "，按 4:3 平板 Pad 均衡构图延展，主体稳定居中偏下，纯画面无设备边框与文字",
						cleanTheme + "，按 9:16 手机锁屏竖屏构图延展，顶部 22% 干净留白供时钟显示，主体位于中下部，纯画面无文字",
						cleanTheme + "，按 4:5 手表表盘极简微距居中聚焦核心元素，边缘干净低干扰，纯画面无文字",
					},
					"style1":   []string{primaryStyle},
					"ratio":    []string{"16:9", "3:2", "4:3", "9:16", "4:5"},
					"mode":     []string{"pure-image"},
					"fileName": []string{"01_PC_Desktop_16x9", "02_Laptop_3x2", "03_Pad_4x3", "04_Phone_9x16", "05_Watch_4x5"},
				},
			},
			map[string]any{
				"id": "out_suite", "type": "output", "title": "5. 五端高清批量出图", "mode": "cartesian", "repeat": 1, "resolution": "2k", "x": 1336, "y": 180,
			},
			map[string]any{
				"id": "mockup1", "type": "device_mockup", "title": "6. 多设备样机首图与像素打包", "packPreset": "classic", "resolutionTier": "2k", "aspect": "4:3", "backdrop": "auto", "x": 1716, "y": 180,
			},
		}
		wsEdges := []any{
			map[string]any{"id": "e_ws1", "from": "params_draft", "to": "out_draft"},
			map[string]any{"id": "e_ws2", "from": "out_draft", "to": "ref_master"},
			map[string]any{"id": "e_ws3", "from": "ref_master", "to": "out_suite"},
			map[string]any{"id": "e_ws4", "from": "params_suite", "to": "out_suite"},
			map[string]any{"id": "e_ws5", "from": "out_suite", "to": "mockup1"},
			map[string]any{"id": "e_ws6", "from": "ref_master", "to": "mockup1"},
		}
		if wantsCopy {
			wsNodes = append(wsNodes,
				map[string]any{"id": "copy1", "type": "copy", "title": "种草配图文案", "platform": "xiaohongshu", "tone": "干货种草", "x": 1716, "y": 540},
				map[string]any{"id": "post1", "type": "post", "title": "小红书笔记", "platform": "xiaohongshu", "x": 2120, "y": 280},
			)
			wsEdges = append(wsEdges,
				map[string]any{"id": "e_ws7", "from": "params_draft", "to": "copy1"},
				map[string]any{"id": "e_ws8", "from": "mockup1", "to": "post1"},
				map[string]any{"id": "e_ws9", "from": "copy1", "to": "post1"},
			)
		}
		propMap := map[string]any{
			"title":             firstStr(cleanTheme, "五端壁纸全套") + " · 壁纸五件套",
			"workflowType":      "custom_graph",
			"recommendedStyles": localRecs,
			"nodes":             wsNodes,
			"edges":             wsEdges,
		}
		proposal := s.finalizeArchitectProposal(ctx, combinedPrompt, propMap)
		if proposal != nil {
			for _, nr := range proposal.Nodes {
				if nm, ok := nr.(map[string]any); ok && asString(nm["id"]) == "out_draft" {
					nm["repeat"] = 2
				}
			}
		}
		return map[string]any{
			"status":       "ready",
			"reply":        fmt.Sprintf("已为你规划好「%s」6 节点五端壁纸全套流水线（1K 试样 → 点选定稿锁定 → 五端高清延展 → 0 成本多设备样机首图与精准像素打包）。确认后即可铺设到画布！", cleanTheme),
			"quickOptions": []string{"切换为带鱼屏五件套", "同步加上小红书种草文案节点", "最终分辨率升级为 4K"},
			"proposal":     proposal,
			"source":       "local",
		}
	}

	// Custom graph fallback (single/multi social post or pure image/reference graph)
	var localSnap communityCatalogSnapshot
	if s.Site != nil {
		localSnap = s.communityCatalog(ctx, false)
	}
	localRecs := recommendCanvasStylesLocally(combinedPrompt, mergedCanvasStyles(s.Pack(), localSnap), 3)
	primaryStyle := "FA-002"
	if len(localRecs) > 0 && localRecs[0].ID != "" {
		primaryStyle = localRecs[0].ID
	}
	ratio := "3:4"
	if strings.Contains(low, "16:9") || strings.Contains(combinedPrompt, "横版") {
		ratio = "16:9"
	} else if strings.Contains(low, "1:1") || strings.Contains(combinedPrompt, "方图") {
		ratio = "1:1"
	} else if strings.Contains(low, "9:16") {
		ratio = "9:16"
	}

	var prompts []string
	if wantsSingleCanvasImage(combinedPrompt) && !wantsCopy {
		prompts = []string{combinedPrompt}
	} else {
		wantN := requestedCanvasImageCount(combinedPrompt)
		if wantN < 2 {
			if wantsCopy || hasMultiCanvasImageIntent(combinedPrompt) {
				wantN = 5
			} else {
				wantN = 1
			}
		}
		if wantN == 1 {
			prompts = []string{combinedPrompt}
		} else {
			if wantN > 9 {
				wantN = 9
			}
			cleanT := extractCleanTitle(combinedPrompt, 18)
			if cleanT == "" {
				cleanT = combinedPrompt
			}
			tpls := []string{
				cleanT + "：故事开端与核心引子",
				cleanT + "：最让人感同身受的日常困扰",
				cleanT + "：关键转折与第一步体验",
				cleanT + "：深入展开的核心细节与发现",
				cleanT + "：容易踩坑的常见误区提醒",
				cleanT + "：进阶实用心得与变化对比",
				cleanT + "：真实生活里的落地片段",
				cleanT + "：值得顺手记住的贴心补充",
				cleanT + "：回顾全篇的要点收束与共鸣",
			}
			for i := 0; i < wantN-1 && i < len(tpls)-1; i++ {
				prompts = append(prompts, tpls[i])
			}
			prompts = append(prompts, tpls[len(tpls)-1])
		}
	}

	var nodes []any
	var edges []any
	paramX := 36
	if wantsRef {
		refTitle := "第1步 · 主角角色定妆"
		if ipName != "" {
			refTitle = fmt.Sprintf("第1步 · IP「%s」角色定妆", ipName)
		}
		refNote := buildDetailedFallbackCharacterNote(ipName, combinedPrompt)
		nodes = append(nodes, map[string]any{
			"id": "ref_ip", "type": "reference", "title": refTitle,
			"sourceMode": "generate", "portraitRatio": "16:9", "portraitView": "three_view", "portraitCount": 1,
			"refMode": "bundle", "defaultRole": "角色长相", "defaultNote": refNote,
			"x": 36, "y": 52, "refs": []any{},
		})
		paramX = 410
	}
	fallbackLayouts := []string{"SC-001", "IG-007", "SC-010", "IG-003", "SC-020", "SC-007", "IG-008", "SC-025", "SC-024"}
	paramLayouts := []string{"SC-001"}
	paramMode := "cartesian"
	if len(prompts) > 1 {
		paramLayouts = make([]string, len(prompts))
		for i := range prompts {
			paramLayouts[i] = fallbackLayouts[i%len(fallbackLayouts)]
		}
		paramMode = "zip"
	}
	nodes = append(nodes, map[string]any{
		"id": "params", "type": "parameters", "mode": paramMode, "x": paramX, "y": 52,
		"fieldOrder": []string{"prompt", "style1", "layout", "ratio", "mode"},
		"fields": map[string]any{
			"prompt": prompts,
			"style1": []string{primaryStyle},
			"layout": paramLayouts,
			"ratio":  []string{ratio},
			"mode":   []string{"graphic-text"},
		},
	})
	outX := paramX + 460
	nodes = append(nodes, map[string]any{
		"id": "output", "type": "output", "mode": "cartesian", "repeat": 1, "resolution": "1k", "x": outX, "y": 52,
	})
	if wantsRef {
		edges = append(edges, map[string]any{"id": "e_ref", "from": "ref_ip", "to": "output"})
	}
	edges = append(edges, map[string]any{"id": "e1", "from": "params", "to": "output"})
	if wantsCopy {
		plat := "xiaohongshu"
		if strings.Contains(combinedPrompt, "公众号") {
			plat = "wechat"
		}
		nodes = append(nodes,
			map[string]any{"id": "copy1", "type": "copy", "title": "配图文案生成", "platform": plat, "tone": "干货种草", "x": outX, "y": 330},
			map[string]any{"id": "post1", "type": "post", "title": "图文笔记", "platform": plat, "x": outX + 410, "y": 176},
		)
		if wantsRef {
			edges = append(edges, map[string]any{"id": "e_ref_copy", "from": "ref_ip", "to": "copy1"})
		}
		edges = append(edges,
			map[string]any{"id": "e2", "from": "params", "to": "copy1"},
			map[string]any{"id": "e3", "from": "output", "to": "post1"},
			map[string]any{"id": "e4", "from": "copy1", "to": "post1"},
		)
	}

	propMap := map[string]any{
		"title":             extractCleanTitle(combinedPrompt, 18),
		"workflowType":      "custom_graph",
		"recommendedStyles": localRecs,
		"nodes":             nodes,
		"edges":             edges,
	}
	proposal := s.finalizeArchitectProposal(ctx, combinedPrompt, propMap)
	return map[string]any{
		"status":       "ready",
		"reply":        fmt.Sprintf("已为你规划好「%s」工作流方案（共 %d 个节点，预计每次生成 %d 张配图）。确认后即可动态铺设到画布！", proposal.Title, len(proposal.Nodes), len(prompts)),
		"quickOptions": []string{"增加参考图节点", "画幅改为 16:9 横版", "再多拆几页分镜"},
		"proposal":     proposal,
		"source":       "local",
	}
}
