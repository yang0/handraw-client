package server

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

type uiGuideCrossViewEntry struct {
	View           string   `json:"view"`
	ViewLabel      string   `json:"viewLabel"`
	TargetID       string   `json:"targetId"`
	TargetText     string   `json:"targetText,omitempty"`
	ClickBefore    []string `json:"clickBefore,omitempty"`
	Surface        string   `json:"surface,omitempty"`
	Region         string   `json:"region,omitempty"`
	NearbyControls []string `json:"nearbyControls,omitempty"`
	Label          string   `json:"label"`
	Description    string   `json:"description"`
}

var validUIGuideViews = map[string]bool{
	"home":         true,
	"create":       true,
	"comic":        true,
	"remix":        true,
	"canvas":       true,
	"article":      true,
	"works":        true,
	"asset-kits":   true,
	"atlas":        true,
	"inspirations": true,
	"viral":        true,
	"distill":      true,
	"plugins":      true,
	"settings":     true,
}

var validUIGuideSurfaces = map[string]bool{
	"workspace": true,
	"toolbar":   true,
	"node_card": true,
	"modal":     true,
	"drawer":    true,
	"topbar":    true,
}

// Static cross-view help directory targeting REAL INNER-WORKSPACE controls
// with authentic surface/region/nearbyControls metadata so inline hand-drawn
// UI diagram cards and the optional cross-page floating stepper both match
// the real Handraw interface (#855, #857).
var staticCrossViewHelpEntries = []uiGuideCrossViewEntry{
	{
		View: "comic", ViewLabel: "有声漫", TargetID: "comic.import", TargetText: "导入小说 / 新卷|新建有声漫项目|阅读拆章|导入与拆章",
		Surface:        "workspace", Region: "🎬 有声漫 · 项目书架与导入拆章",
		NearbyControls: []string{"＋ 导入小说 / 新卷", "① 阅读拆章", "② 剧本改写", "③ 资产定妆"},
		Label:          "🎬 有声漫·导入小说与分卷拆章",
		Description:    "进入左侧主导航「🎬 有声漫」，新建项目或导入 .txt / .epub / .md 小说原著，自动拆分为卷与章",
	},
	{
		View: "comic", ViewLabel: "有声漫", TargetID: "comic.rewrite", TargetText: "剧本改写|改写",
		Surface:        "toolbar", Region: "🎬 有声漫 · 5 步流水线顶栏",
		NearbyControls: []string{"① 阅读拆章", "② 剧本改写", "③ 资产定妆", "④ 分镜生图", "⑤ 合成视频"},
		Label:          "🎬 有声漫·剧本改写",
		Description:    "在有声漫工作台用 AI 漫剧剧本把章节改编为带画面/旁白/SFX/对白的分场脚本",
	},
	{
		View: "comic", ViewLabel: "有声漫", TargetID: "comic.assets", TargetText: "资产定妆|角色与资产定妆|资产盘点|通盘资产盘点",
		Surface:        "toolbar", Region: "🎬 有声漫 · 角色与资产定妆",
		NearbyControls: []string{"② 剧本改写", "③ 资产定妆", "④ 分镜生图", "📦 资产库"},
		Label:          "🎬 有声漫·角色盘点与定妆锁脸",
		Description:    "通盘盘点全书出场角色、场景与道具，进入角色工坊生成素模基准与三视图定妆",
	},
	{
		View: "comic", ViewLabel: "有声漫", TargetID: "comic.storyboard", TargetText: "④ 分镜生图|分镜生图|AI 规划本章分镜|批量生成全部分镜",
		Surface:        "toolbar", Region: "🎬 有声漫 · ④ 分镜生图导演台",
		NearbyControls: []string{"③ 资产定妆", "④ 分镜生图", "⑤ 合成视频", "总览"},
		Label:          "🎬 有声漫·内联分镜导演台与批量生图",
		Description:    "在有声漫工作台内直接规划章节分镜、自动挂载出场角色/场景/道具定妆并批量生成漫画分镜图",
	},
	{
		View: "comic", ViewLabel: "有声漫", TargetID: "comic.video", TargetText: "⑤ 合成视频|合成视频|一键合成 60fps 有声漫 MP4|配音合成",
		Surface:        "toolbar", Region: "🎬 有声漫 · ⑤ 合成视频演播室",
		NearbyControls: []string{"③ 资产定妆", "④ 分镜生图", "⑤ 合成视频", "总览"},
		Label:          "🎬 有声漫·多角色配音与合成 MP4 成片",
		Description:    "在有声漫工作台内直接配置旁白与多角色情绪配音、音效、BGM 与逐镜台本，一键合成 60fps 有声漫 MP4",
	},
	{
		View: "article", ViewLabel: "文章创作", TargetID: "article.new", TargetText: "新建文章|新建",
		Surface: "toolbar", Region: "文章工作台顶栏",
		NearbyControls: []string{"+ 新建文章", "AI 一键配图", "公众号排版", "同步发布"},
		Label:          "新建文章",
		Description:    "新建 Markdown 文章，进行 AI 改稿、插图规划、一键配图与多平台发布",
	},
	{
		View: "canvas", ViewLabel: "画布工作流", TargetID: "canvas.presets", TargetText: "单张海报|小红书图文|角色锁脸系列|表情包|多画风对比|电商套图|批量内容工厂",
		Surface: "workspace", Region: "🧩 画布 · 2D 节点工作流模板台",
		NearbyControls: []string{"单张海报", "小红书套图", "角色锁脸系列", "表情包矩阵", "多画风对比", "电商套图", "批量内容工厂"},
		Label:          "🧩 画布·2D 节点工作流模板",
		Description:    "用于 2D 节点连线工作流、海报、小红书图文套图、角色锁脸系列、表情包矩阵、多画风横评对比、电商套图与批量内容工厂",
	},
	{
		View: "canvas", ViewLabel: "画布工作流", TargetID: "canvas.params.sheet", TargetText: "打开批量数据表|打开数据表|数据表",
		Surface: "node_card", Region: "画布节点「出图参数」",
		NearbyControls: []string{"画风", "图型", "⤢ 数据表", "预览清单", "配对模式 zip"},
		Label:          "批量数据表",
		Description:    "打开 Excel 式大批量数据表（支持 10~2000 行粘贴导入、AI 智能取文件名、变量模板与规则导出）",
	},
	{
		View: "canvas", ViewLabel: "画布工作流", TargetID: "canvas.sheet.ai_filename", TargetText: "AI 取文件名|AI 取名|文件名",
		ClickBefore:    []string{"canvas.params.sheet"},
		Surface:        "modal", Region: "批量数据表弹窗 · 列标题栏",
		NearbyControls: []string{"分组", "文件名 ✨", "主题提示词", "画面文案", "画风", "📦 导出"},
		Label:          "批量数据表·AI 取文件名",
		Description:    "点击「文件名」列表头 ✨ 图标，按提示词/日期/分组等任意自然语言规则批量生成文件名并支持单元格微调",
	},
	{
		View: "canvas", ViewLabel: "画布工作流", TargetID: "canvas.toolbar.save", TargetText: "保存",
		Surface: "toolbar", Region: "画布顶部工具栏",
		NearbyControls: []string{"保存 (Ctrl+S)", "画布模板", "画布 AI 架构师", "运行全部"},
		Label:          "保存画布",
		Description:    "保存当前画布（支持 Ctrl+S / ⌘S）",
	},
	{
		View: "create", ViewLabel: "生图工作台", TargetID: "create.generate", TargetText: "生成图片|开始生成|生成",
		Surface: "workspace", Region: "生图工作台 · 创作输入区",
		NearbyControls: []string{"选择画风", "选择图型", "垫图/角色参考", "✨ 开始生成"},
		Label:          "生图工作台·生成按钮",
		Description:    "快速单图、套图、社媒配图生成与参考图垫图",
	},
	{
		View: "create", ViewLabel: "生图工作台", TargetID: "create.remix", TargetText: "✦ 灵感复刻|灵感复刻|以图复刻",
		Surface: "toolbar", Region: "生图工作台顶栏 · 灵感复刻入口",
		NearbyControls: []string{"✦ 灵感复刻", "单图/套图", "参考图垫图", "✨ 开始生成"},
		Label:          "进入灵感复刻",
		Description:    "点击顶栏「✦ 灵感复刻」打开灵感复刻工作台，支持复刻图文、提取画风、提取构图与提取角色资产",
	},
	{
		View: "remix", ViewLabel: "灵感复刻", TargetID: "remix.intents", TargetText: "复刻图文|提取画风|提取构图|提取角色资产|仅换画风|纯词复刻|借风重做|自由发挥",
		Surface: "workspace", Region: "灵感复刻 · 左侧复刻目标与保真度面板",
		NearbyControls: []string{"复刻图文", "提取画风", "提取构图", "提取角色资产", "仅换画风", "纯词复刻", "借风重做", "自由发挥"},
		Label:          "灵感复刻·四大目标与四档模式",
		Description:    "选择复刻图文、提取画风、提取构图或提取角色资产，并在仅换画风（保留内容构图与文字，一键切换画风）/ 纯词复刻（无图参还原宫格）/ 借风重做 / 自由发挥间切换",
	},
	{
		View: "remix", ViewLabel: "灵感复刻", TargetID: "remix.extract_asset", TargetText: "提取角色资产|AI 资产架构师|复刻图文|提取画风|提取构图",
		Surface: "workspace", Region: "灵感复刻 · 提取角色资产与全屏 AI 资产架构师",
		NearbyControls: []string{"提取角色资产", "复刻图文", "提取画风", "提取构图", "仅换画风", "纯词复刻", "借风重做", "自由发挥"},
		Label:          "灵感复刻·提取角色资产进架构师",
		Description:    "在灵感复刻选择「提取角色资产」从参考图拆解角色/道具/场景，并无缝衔接全屏 AI 资产架构师定妆入库",
	},
	{
		View: "asset-kits", ViewLabel: "资产库", TargetID: "assets.new_kit", TargetText: "新建资产集|新建角色|角色工坊|新建",
		Surface: "workspace", Region: "资产库 · 角色工坊与资产集",
		NearbyControls: []string{"+ 新建资产集", "素模基准", "年龄素模", "定妆三视图", "造型对比"},
		Label:          "资产库·角色工坊与新建资产集",
		Description:    "管理角色定妆照、素模锁脸三视图、场景、道具与参考图资产，支持角色工坊多造型对比",
	},
	{
		View: "atlas", ViewLabel: "画风与图型库", TargetID: "atlas.create", TargetText: "新建画风|新建图型|新增画风|导入画风",
		Surface: "toolbar", Region: "画风与图型库顶栏",
		NearbyControls: []string{"画风库 (396)", "图型库 (194)", "+ 新建画风", "+ 新建图型", "我的收藏"},
		Label:          "画风与图型库",
		Description:    "浏览 396 种内置画风与图型，或导入自定义参考画风",
	},
	{
		View: "asset-kits", ViewLabel: "资产库", TargetID: "assets.architect", TargetText: "AI 资产架构师|资产架构师|全屏架构师",
		Surface: "workspace", Region: "资产库 · 全屏 AI 资产架构师",
		NearbyControls: []string{"AI 资产架构师", "+ 新建资产集", "素模基准", "定妆三视图"},
		Label:          "全屏 AI 资产架构师",
		Description:    "对话式规划并生成角色、场景、道具标准设定图；支持从「灵感复刻」提取资产后无缝衔接进入",
	},
	{
		View: "distill", ViewLabel: "蒸馏工坊", TargetID: "distill.stage", TargetText: "喂养塑魂|试炼 PK 场|一键上岗|选题主编|专栏写手",
		Surface: "toolbar", Region: "蒸馏工坊 · 3 步养成进度栏",
		NearbyControls: []string{"选题主编", "专栏写手", "① 喂养塑魂", "② 试炼 PK 场", "③ 一键上岗", "划词批注"},
		Label:          "蒸馏工坊·3 步养成与划词批注",
		Description:    "按「喂养塑魂 → 试炼 PK 场 → 一键上岗」3 步调教专属选题主编/专栏写手，支持在试炼输出中划词批注提炼规则",
	},
	{
		View: "distill", ViewLabel: "蒸馏工坊", TargetID: "distill.samples", TargetText: "挑样|阅稿挑样台|样稿|提取字幕",
		Surface: "modal", Region: "蒸馏工坊 · 双栏阅稿挑样台",
		NearbyControls: []string{"双栏阅稿挑样台", "筛选来源", "🎙 提取字幕", "加入样本篮"},
		Label:          "双栏阅稿挑样台",
		Description:    "左侧检索卡片、右侧全文阅读与批量挑样，视频样本可一键提取字幕后直接喂养塑魂",
	},
	{
		View: "viral", ViewLabel: "爆款雷达", TargetID: "viral.track", TargetText: "添加博主|灵感捕手|抓取|分析",
		Surface: "toolbar", Region: "爆款雷达顶栏",
		NearbyControls: []string{"连接 Chrome 灵感捕手", "+ 添加对标博主", "拆解爆款", "灵感复刻"},
		Label:          "爆款雷达",
		Description:    "追踪对标账号爆款笔记、拆解结构并一键复用成画布或文章",
	},
	{
		View: "viral", ViewLabel: "爆款雷达", TargetID: "viral.transcript", TargetText: "提取字幕|🎙 提取字幕|导出字幕|口播稿",
		Surface: "drawer", Region: "爆款雷达 · 视频字幕与口播稿面板",
		NearbyControls: []string{"🎙 提取字幕", "时间轴逐字稿", "AI 精修口播稿", "导出 SRT / MD / TXT"},
		Label:          "视频提取字幕与导出",
		Description:    "纯 Go 免 ffmpeg 抽取音轨，支持官方云端或自带 ASR 语音转写，一键导出时间轴、SRT 与 Markdown",
	},
	{
		View: "works", ViewLabel: "作品与历史", TargetID: "works.open_dir", TargetText: "打开目录|全部作品|重命名|筛选",
		Surface: "toolbar", Region: "作品与历史顶栏",
		NearbyControls: []string{"全部作品", "打开本地目录", "复刻配方", "就地重命名", "分享赚积分"},
		Label:          "作品与历史",
		Description:    "浏览所有历史生图作品、打开本地目录、复刻配方、原地重命名或发到社区",
	},
	{
		View: "works", ViewLabel: "作品与历史", TargetID: "works.collections", TargetText: "作品集|连拍叠放|对比|A/B|AI 整理|找回原图|云端重下",
		Surface: "toolbar", Region: "作品库 · 归档审片与原图修复栏",
		NearbyControls: []string{"📁 作品集归档", "连拍叠放", "A/B 对比审片", "✨ AI 整理", "找回缺失原图 / 云端重下"},
		Label:          "作品库·作品集/审片/找回原图",
		Description:    "支持虚拟作品集归档、连拍叠放收纳、A/B 并排对比审片、AI 整理，以及缺失原图一键找回或云端重下",
	},
	{
		View: "plugins", ViewLabel: "插件与扩展", TargetID: "plugins.check", TargetText: "检查更新|安装|插件",
		Surface: "workspace", Region: "插件与扩展管理页",
		NearbyControls: []string{"已安装插件", "Chrome 扩展", "检查更新", "状态排查"},
		Label:          "插件与扩展",
		Description:    "安装、更新与排查手绘风插件或浏览器扩展",
	},
	{
		View: "settings", ViewLabel: "软件设置", TargetID: "settings.providers", TargetText: "第三方接口|API|模型|存储目录",
		Surface: "workspace", Region: "软件设置 · 第三方接口与存储目录",
		NearbyControls: []string{"第三方接口 / API Key", "存储与目录", "MCP 服务", "网络代理"},
		Label:          "软件设置·接口与模型",
		Description:    "配置第三方 API Key / 自定义模型、作品存储目录、MCP 服务与网络代理",
	},
	{
		View: "settings", ViewLabel: "软件设置", TargetID: "topbar.account", TargetText: "签到|账号|积分",
		Surface: "topbar", Region: "软件右上角账号与签到卡片",
		NearbyControls: []string{"账户余额", "今日免费 1K 额度", "社区积分", "每日签到 (+2免费1K+1积分)"},
		Label:          "账号与每日签到",
		Description:    "查看账户余额、今日免费 1K 额度与社区积分；每日签到立得 +2 张今日免费 1K 额度（24 小时有效）+ 1 社区积分（积分达月上限后仍送免费额度）",
	},
}

type liveUIRect struct {
	X int `json:"x"`
	Y int `json:"y"`
	W int `json:"w"`
	H int `json:"h"`
}

type liveUIElement struct {
	ID       string      `json:"id"`
	Kind     string      `json:"kind"`
	Label    string      `json:"label"`
	Region   string      `json:"region"`
	Hint     string      `json:"hint"`
	Disabled bool        `json:"disabled"`
	Rect     *liveUIRect `json:"rect,omitempty"`
	Siblings []string    `json:"siblings,omitempty"`
}

type liveUISnapshot struct {
	View       string          `json:"view"`
	ViewLabel  string          `json:"viewLabel"`
	ModalTitle string          `json:"modalTitle"`
	Elements   []liveUIElement `json:"elements"`
}

func parseLiveUISnapshot(req *AgentRunRequest) *liveUISnapshot {
	if req == nil || req.Context == nil {
		return nil
	}
	raw, ok := req.Context["uiSnapshot"]
	if !ok || raw == nil {
		return nil
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return nil
	}
	var snap liveUISnapshot
	if json.Unmarshal(b, &snap) != nil {
		return nil
	}
	return &snap
}

func uiGuideSystemInstruction() string {
	return `

【软件交互式帮助与对话内实时手绘标注图卡能力（#854/#855/#857）】
你同时承担「软件交互式使用帮助」职责，具备两个只读工具：
- inspect_current_ui(query?)：即时读取用户当前页面主工作区内的真实可见按钮、输入框、标签页与所属区域（包含最新界面和未预先登记的控件），以及跨栏目内部控件目录；
- highlight_ui_guide(steps, title?)：在**对话回复窗口内直接实时绘制 1~4 张高清手绘风界面标注图卡**（不强制跳转打断用户当前页面！支持跨多页面、多弹窗完整展示 ①→②→③→④ 步骤；用户看完图后还可自选开启「边看边做」跨页悬浮跟练条）。
严格触发与标注原则：
1. **仅在用户询问软件怎么用、某个功能/按钮在哪、如何设置/操作时**，调用 inspect_current_ui 核对真实界面与跨页入口，再调用 highlight_ui_guide 生成对话内手绘标注图卡；
2. 用户进行正常创作、写文、画图构思、闲聊等**非操作指引**场景时，**不要调用**标注工具；
3. **严禁只标注左侧导航栏图标（nav.*）！** 必须标注目标栏目**页面内部**的具体按钮、输入框或弹窗操作区：
   - 涉及跨多页或多弹窗的流程（如「有声漫制作」或「批量数据表 AI 取文件名」），请按先后顺序拆成 **2~4 步**，每步填清 targetView、targetText（内部按钮真实文案）、surface（toolbar / node_card / modal / drawer / workspace / topbar）、region（所在区域名）及 nearbyControls（同区域相邻的 2~4 个真实按钮文案），前端会在对话窗口里直接画出清晰连贯的手绘标注连环图；
   - 目标在当前页面时，优先选用 inspect_current_ui 返回的真实 targetId（如 u12、canvas.params.sheet、canvas.sheet.ai_filename）；
4. 每步便签说明简洁清晰（15~50 字），直接说清楚点这里做什么。`
}

func (s *Server) buildUIGuideAgentTools() []AgentToolSpec {
	return []AgentToolSpec{
		{
			Name:        "inspect_current_ui",
			Description: "即时扫描并查看用户当前屏幕上所有可见按钮、输入框、选项及其所属区域（含未预先登记的控件），以及软件跨栏目功能目录。回答软件怎么用或按钮在哪之前应先调用此工具。",
			Parameters: mkAgentToolParams(map[string]any{
				"query": map[string]any{
					"type":        "string",
					"description": "可选关键词过滤（如 文件名、导出、设置、参考图）；留空返回当前屏幕全部可见控件",
				},
			}),
			Permission: "read",
			Handler: func(_ context.Context, args map[string]any, req *AgentRunRequest, _ *AgentTracker) AgentToolResult {
				query := strings.ToLower(strings.TrimSpace(asString(args["query"])))
				snap := parseLiveUISnapshot(req)

				var sb strings.Builder
				matchCount := 0
				if snap != nil {
					fmt.Fprintf(&sb, "当前页面：%s (%s)", firstStr(snap.ViewLabel, snap.View, "未知"), snap.View)
					if snap.ModalTitle != "" {
						fmt.Fprintf(&sb, " · 当前打开弹窗：%s", snap.ModalTitle)
					}
					sb.WriteString("\n\n【当前屏幕实时可见控件】\n")

					matched := make([]liveUIElement, 0, len(snap.Elements))
					if query != "" {
						for _, el := range snap.Elements {
							hay := strings.ToLower(el.ID + " " + el.Label + " " + el.Hint + " " + el.Region + " " + el.Kind)
							if strings.Contains(hay, query) {
								matched = append(matched, el)
							}
						}
					}
					showing := matched
					if len(showing) == 0 {
						showing = snap.Elements
						if query != "" && len(snap.Elements) > 0 {
							fmt.Fprintf(&sb, "（未精确匹配关键词 %q，以下列出当前屏幕全部 %d 个可见控件供参考）\n", query, len(snap.Elements))
						}
					}
					for _, el := range showing {
						matchCount++
						line := fmt.Sprintf("- [%s] (%s) %q", el.ID, el.Kind, el.Label)
						if el.Region != "" {
							line += fmt.Sprintf(" · 位于：%s", el.Region)
						}
						if el.Hint != "" {
							line += fmt.Sprintf(" · 说明：%s", el.Hint)
						}
						if el.Disabled {
							line += " [当前禁用]"
						}
						sb.WriteString(line + "\n")
					}
					if len(snap.Elements) == 0 {
						sb.WriteString("（当前屏幕未采集到可交互控件）\n")
					}
				} else {
					sb.WriteString("（当前请求未附带实时界面快照，以下提供全局功能目录）\n")
				}

				sb.WriteString("\n【跨栏目页面内部控件目录（跳转后自动标注该栏目内部按钮，不要只标左侧导航栏）】\n")
				for _, entry := range staticCrossViewHelpEntries {
					if query != "" {
						hay := strings.ToLower(entry.View + " " + entry.ViewLabel + " " + entry.TargetID + " " + entry.TargetText + " " + entry.Label + " " + entry.Description)
						if !strings.Contains(hay, query) && matchCount > 0 {
							continue
						}
					}
					fmt.Fprintf(&sb, "- [%s] view=%s（%s）targetText=%q · %s：%s\n", entry.TargetID, entry.View, entry.ViewLabel, entry.TargetText, entry.Label, entry.Description)
				}

				out := strings.TrimSpace(sb.String())
				return AgentToolResult{
					Target:  firstStr(query, "current_ui"),
					OK:      true,
					Note:    fmt.Sprintf("已扫描 %d 个界面控件", matchCount),
					Preview: trimStepPreview(out),
					Output:  out,
				}
			},
		},
		{
			Name:        "highlight_ui_guide",
			Description: "在对话回复窗口内实时绘制 1~4 张手绘风界面标注图卡（支持跨多个页面与弹窗，绝不强行跳转打断用户，并提供可选跨页悬浮跟练条）。仅在用户询问软件操作方法时调用。",
			Parameters: mkAgentToolParams(map[string]any{
				"title": map[string]any{
					"type":        "string",
					"description": "指引图卡组标题（如：制作有声漫 MP4 完整步骤 / 批量数据表 AI 取文件名）",
				},
				"autoShow": map[string]any{
					"type":        "boolean",
					"description": "默认 false（仅在对话内展示手绘标注图卡，不打断/不跳转当前界面）",
				},
				"steps": map[string]any{
					"type":        "array",
					"description": "1~4 个按顺序排列的操作步骤（跨多页/多弹窗流程建议给 2~4 步连环图卡）",
					"items": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"targetId": map[string]any{
								"type":        "string",
								"description": "来自 inspect_current_ui 的页面内部控件 ID（如 u12、comic.import、canvas.params.sheet）；跨页按文案定位时可留空",
							},
							"targetView": map[string]any{
								"type":        "string",
								"description": "目标所在栏目 view（如 home / create / comic / remix / canvas / article / distill / works / asset-kits / atlas / inspirations / viral / plugins / settings）",
							},
							"targetText": map[string]any{
								"type":        "string",
								"description": "目标栏目页面内部按钮/输入框的真实文案关键词（支持 | 分隔备选词，如 \"导入小说 / 新卷|剧本改写\" 或 \"文件名 ✨|AI 取名\"）",
							},
							"surface": map[string]any{
								"type":        "string",
								"enum":        []string{"workspace", "toolbar", "node_card", "modal", "drawer", "topbar"},
								"description": "该控件所在的界面形态：toolbar（顶部工具栏/流水线栏）、node_card（画布节点卡片）、modal（弹窗/数据表）、drawer（侧滑抽屉）、topbar（全局顶栏）、workspace（页面主体区，默认）",
							},
							"region": map[string]any{
								"type":        "string",
								"description": "控件所属局部区域标题（如：🎬 有声漫顶部流水线栏、画布节点「出图参数」、批量数据表弹窗）",
							},
							"nearbyControls": map[string]any{
								"type":        "array",
								"description": "可选：同一区域相邻的 2~5 个真实按钮/标签名称，让实时绘制的手绘界面图更直观还原真实布局",
								"items": map[string]any{
									"type": "string",
								},
							},
							"title": map[string]any{
								"type":        "string",
								"description": "步骤短标题（4~14 字）",
							},
							"text": map[string]any{
								"type":        "string",
								"description": "步骤简明说明（12~55 字，告诉用户点这里能做什么）",
							},
							"highlightKind": map[string]any{
								"type":        "string",
								"enum":        []string{"round", "ellipse", "underline"},
								"description": "手绘高亮样式：round（手绘方框，默认）、ellipse（手绘圆圈，适合小按钮）、underline（手绘下划线）",
							},
						},
						"required": []string{"title", "text"},
					},
				},
			}, "steps"),
			Permission: "read",
			Handler: func(_ context.Context, args map[string]any, req *AgentRunRequest, _ *AgentTracker) AgentToolResult {
				rawSteps, ok := args["steps"].([]any)
				if !ok || len(rawSteps) == 0 {
					return AgentToolResult{
						Target: "ui_guide",
						OK:     false,
						Note:   "缺少 steps",
						Output: "highlight_ui_guide 需要至少 1 个有效步骤，请先调用 inspect_current_ui 获取真实控件信息。",
					}
				}
				snap := parseLiveUISnapshot(req)
				liveByID := map[string]liveUIElement{}
				if snap != nil {
					for _, el := range snap.Elements {
						liveByID[el.ID] = el
					}
				}
				staticByID := map[string]uiGuideCrossViewEntry{}
				for _, entry := range staticCrossViewHelpEntries {
					staticByID[entry.TargetID] = entry
				}

				validSteps := make([]map[string]any, 0, len(rawSteps))
				var unknownIDs []string
				for _, item := range rawSteps {
					if len(validSteps) >= 4 {
						break
					}
					sm, ok := item.(map[string]any)
					if !ok {
						continue
					}
					tid := strings.TrimSpace(asString(sm["targetId"]))
					stepTitle := strings.TrimSpace(asString(sm["title"]))
					stepText := strings.TrimSpace(asString(sm["text"]))
					if stepTitle == "" && stepText == "" {
						continue
					}
					hk := strings.TrimSpace(asString(sm["highlightKind"]))
					if hk != "round" && hk != "ellipse" && hk != "underline" {
						hk = "round"
					}
					targetView := strings.TrimSpace(asString(sm["targetView"]))
					targetText := strings.TrimSpace(asString(sm["targetText"]))
					surface := strings.TrimSpace(asString(sm["surface"]))
					if !validUIGuideSurfaces[surface] {
						surface = ""
					}
					region := strings.TrimSpace(asString(sm["region"]))
					var nearby []string
					if rawNearby, ok := sm["nearbyControls"].([]any); ok {
						for _, n := range rawNearby {
							s := strings.TrimSpace(asString(n))
							if s != "" && len(nearby) < 6 {
								nearby = append(nearby, s)
							}
						}
					}

					// Reject bare sidebar-only nav.* targets when no inner targetText is provided.
					if strings.HasPrefix(tid, "nav.") && targetText == "" {
						unknownIDs = append(unknownIDs, tid+"(请标注栏目内部控件，不要仅标注侧边栏)")
						continue
					}

					stepObj := map[string]any{
						"targetId":      tid,
						"title":         firstStr(stepTitle, "操作位置"),
						"text":          stepText,
						"highlightKind": hk,
					}
					if liveEl, found := liveByID[tid]; tid != "" && found {
						stepObj["label"] = liveEl.Label
						stepObj["kind"] = liveEl.Kind
						if region == "" {
							region = liveEl.Region
						}
						if targetView == "" && snap != nil && snap.View != "" {
							targetView = snap.View
						}
						if targetText == "" && liveEl.Label != "" {
							targetText = liveEl.Label
						}
						if liveEl.Rect != nil && liveEl.Rect.W > 0 && liveEl.Rect.H > 0 {
							stepObj["rect"] = liveEl.Rect
						}
						if len(nearby) == 0 && len(liveEl.Siblings) > 0 {
							nearby = liveEl.Siblings
						}
						if surface == "" {
							switch {
							case strings.Contains(region, "画布节点"):
								surface = "node_card"
							case strings.Contains(region, "弹窗"):
								surface = "modal"
							case strings.Contains(region, "右侧面板"):
								surface = "drawer"
							case strings.Contains(region, "顶部工具栏"):
								surface = "toolbar"
							}
						}
					} else if stEntry, found := staticByID[tid]; tid != "" && found {
						stepObj["label"] = stEntry.Label
						if targetView == "" {
							targetView = stEntry.View
						}
						if targetText == "" && stEntry.TargetText != "" {
							targetText = stEntry.TargetText
						}
						if len(stEntry.ClickBefore) > 0 {
							stepObj["clickBefore"] = stEntry.ClickBefore
						}
						if surface == "" && stEntry.Surface != "" {
							surface = stEntry.Surface
						}
						if region == "" && stEntry.Region != "" {
							region = stEntry.Region
						}
						if len(nearby) == 0 && len(stEntry.NearbyControls) > 0 {
							nearby = stEntry.NearbyControls
						}
					} else if validUIGuideViews[targetView] && targetText != "" {
						if tid == "" {
							stepObj["targetId"] = "live:" + targetView
						}
						stepObj["label"] = firstStr(stepTitle, strings.Split(targetText, "|")[0])
					} else {
						unknownIDs = append(unknownIDs, firstStr(tid, "(empty)"))
						continue
					}
					if targetView != "" {
						stepObj["targetView"] = targetView
					}
					if targetText != "" {
						stepObj["targetText"] = targetText
					}
					if surface != "" {
						stepObj["surface"] = surface
					}
					if region != "" {
						stepObj["region"] = region
					}
					if len(nearby) > 0 {
						stepObj["nearbyControls"] = nearby
					}
					validSteps = append(validSteps, stepObj)
				}

				if len(validSteps) == 0 {
					return AgentToolResult{
						Target: "ui_guide",
						OK:     false,
						Note:   "未找到有效界面目标",
						Output: fmt.Sprintf("targetId %v 不在当前屏幕可见控件或全局目录中，请先调用 inspect_current_ui 获取真实 ID，或指定 targetView + targetText。", unknownIDs),
					}
				}

				// Default autoShow=false so inline annotated diagram cards render in chat
				// without forcibly jumping or disrupting the user's current view (#857).
				autoShow := false
				if v, exists := args["autoShow"]; exists {
					if b, ok := v.(bool); ok {
						autoShow = b
					}
				}
				guideTitle := firstStr(strings.TrimSpace(asString(args["title"])), asString(validSteps[0]["title"]), "界面手绘指引图")
				art := AgentArtifact{
					Type:    "ui_guide",
					Title:   guideTitle,
					Summary: fmt.Sprintf("已在对话内实时生成 %d 张手绘界面标注图（点击可放大，或开启「边看边做」跨页跟练）", len(validSteps)),
					Data: map[string]any{
						"autoShow": autoShow,
						"steps":    validSteps,
					},
				}
				return AgentToolResult{
					Target:    guideTitle,
					OK:        true,
					Note:      fmt.Sprintf("已绘 %d 张标注图", len(validSteps)),
					Output:    fmt.Sprintf("已在对话窗口内实时生成 %d 张手绘界面标注图卡「%s」（不跳转打断当前页面，并附带可选跨页跟练条）；回复中用简洁自然的文字串联要点即可。", len(validSteps), guideTitle),
					Artifacts: []AgentArtifact{art},
				}
			},
		},
	}
}
