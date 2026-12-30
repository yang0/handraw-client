package server

import (
	"context"
	"fmt"
	"strings"
)

type appHelpDocEntry struct {
	ID       string
	Category string
	Title    string
	Keywords []string
	Summary  string
	Content  string
	View     string
	Anchors  []string
}

var builtInAppHelpDocs = []appHelpDocEntry{
	{
		ID:       "voiced_comic_novel_video",
		Category: "有声漫与漫剧视频",
		Title:    "有声漫 / 小说漫剧视频（MP4）完整制作流程",
		Keywords: []string{
			"有声漫", "有声漫画", "漫剧", "动态漫", "小说推文", "小说视频", "小说", "故事", "配音", "声音", "音频", "朗读",
			"tts", "mp4", "视频", "动起来", "动画", "旁白", "台词", "章节电影", "有声", "豆包", "火山", "音色", "音效", "bgm", "字幕", "运镜",
		},
		Summary: "两条完整路径把小说或故事做成带漫画分镜、多角色配音、音效与字幕的有声漫 MP4 成片。",
		View:    "comic",
		Anchors: []string{"comic.import", "comic.rewrite", "comic.video", "canvas.preset.novel_video"},
		Content: `手绘风内置两条完整的「有声漫 / 小说漫剧视频（动态漫、小说推文视频）」制作路径，按篇幅任选：

【路径 A · 长篇连载 / 精细打磨（推荐）：左侧主导航「🎬 有声漫」工作台】
1. 点击左侧主导航「🎬 有声漫」（view=comic），新建有声漫项目或点击「＋ 导入小说 / 新卷」上传 .txt / .epub / .md（自动按卷章拆分并对照阅读）。
2. 在顶部 5 步流水线进入「② 剧本改写」，用「AI 漫剧剧本」Skill 把章节改编为分场有声脚本（自动含 [画面]、[旁白]、[SFX] 拟音与角色对白）。
3. 在「③ 资产定妆」自动盘点提取角色/场景/道具，并进入角色工坊先生成「素模基准 → 年龄素模 → 定妆造型」，彻底锁住多章人物长相。
4. 点击「④ 分镜生图」与「⑤ 合成视频」进入漫画分镜出图与有声漫视频合成：支持多角色独立配音（接入豆包/火山引擎 Seed-TTS 2.0 情绪音色，可分别给旁白和每个角色选声线并试听）、拟音 SFX、背景配乐 BGM、镜头推拉运镜与字幕，一键导出 MP4 成片。

【路径 B · 短篇 / 单集快速流水线：画布 →「漫剧与视频」预设模板】
1. 进入「画布」栏目，在模板区选择「漫剧与视频 / 小说漫剧与视频工坊」预设（或直接对右侧画布 AI 架构师说「帮我搭一个小说有声漫工作流」）。
2. 流水线依次包含：剧本文稿/小说原著 → 资产定妆锁脸 → 漫画导演台出图 → 动态漫视频合成（novel_video 节点可配置旁白音色、角色对白开关、9:16 竖屏或 16:9 横屏画幅，一键渲染有声漫 MP4）。`,
	},
	{
		ID:       "daily_briefing_windvane",
		Category: "每日简报与风向标",
		Title:    "首页「每日专属创作简报」与「每日风向标」选题交接",
		Keywords: []string{
			"简报", "每日简报", "每日专属创作简报", "创作简报", "首页", "风向标", "每日风向标", "热点", "趋势",
			"选题", "选题决策", "候选池", "交接", "一键交接", "热榜", "今天写什么", "今日热点",
		},
		Summary: "在首页查看按关注赛道整理的每日专属创作简报与每日风向标，支持接入选题决策候选池并一键交接写作或生图。",
		View:    "home",
		Anchors: []string{},
		Content: `1. **首页「每日专属创作简报」**：打开软件即可在首页浏览每日更新的专属创作简报，自动汇总你关注赛道与对标账号的近期高热事件、趋势主题与值得跟进的创作方向。
2. **「每日风向标」进入选题决策候选池**：每日风向标的精选信号会自动汇入「蒸馏工坊 → 选题决策」候选池，决策卡片内置原帖来源预览，帮你结合真实热点快速拍板选题。
3. **首页一键交接**：在首页简报或风向标卡片上，可一键将感兴趣的话题交接给「选题决策」「文章写作」「生图工作台」或「画布工作流」，直接进入创作。`,
	},
	{
		ID:       "viral_radar",
		Category: "爆款与灵感",
		Title:    "爆款雷达、180 天归档库与对标账号分组筛选",
		Keywords: []string{
			"爆款", "雷达", "对标", "小红书", "抖音", "b站", "视频号", "youtube", "灵感", "复刻", "同款", "抄作业", "拆解", "模仿", "博主", "捕手", "chrome",
			"赛道", "分组", "赛道分组", "自动分组", "对标账号", "搜索筛选", "筛选", "180天", "180 天", "归档", "归档库", "全文检索", "按月", "按月目录",
		},
		Summary: "追踪多平台对标账号并按赛道分组/按账号搜索筛选，支持爆款 180 天归档库全文检索与按月浏览，一键拆解复刻。",
		View:    "viral",
		Anchors: []string{"viral.track"},
		Content: `1. **对标雷达与赛道分组筛选**：在「爆款雷达」连接「Chrome 灵感捕手」后，可追踪小红书、抖音、B 站、视频号、YouTube、X 等平台对标账号（支持自动识别并一键绑定已登录账号）；支持**按赛道分组**（含 AI 自动分组）与顶部筛选栏**按对标账号搜索筛选**，可切换瀑布流、列表或分栏视图连续阅读。
2. **爆款「180 天归档库」**：沉淀近 180 天的热门爆款素材，支持**全文检索**、按平台与排序维度筛选，以及**按月目录**快速回溯往月高热内容。
3. **一键拆解与复刻**：对任意爆款可一键拆解结构、提取视频字幕或文案骨架，直接送进「灵感复刻」「蒸馏工坊」「文章」或「画布」做同款二创；在「灵感广场」也可点击「做同款」直接带入生图工作台。`,
	},
	{
		ID:       "atlas_custom_styles",
		Category: "画风与图型库",
		Title:    "画风与图型库：新建专属画风/图型与收藏管理",
		Keywords: []string{"画风", "图型", "新建画风", "新建图型", "自定义画风", "自定义图型", "风格", "换画风", "图鉴", "收藏", "参考画风"},
		Summary:  "浏览全部官方/社区画风与图型编号，或从参考图/提示词新建并复用自己的专属画风与图型。",
		View:     "atlas",
		Anchors:  []string{"atlas.create"},
		Content: `1. 进入「画风与图型库（图鉴）」可按标签筛选或搜索编号（如 FA-002、SC-008），点击星标加入常用收藏。
2. 在图鉴页顶部可随时点击「新建画风」或「新建图型」，上传参考图或写描述词沉淀为个人专属画风/图型，生图工作台和画布均可直接选用。`,
	},
	{
		ID:       "quickstart",
		Category: "快速上手",
		Title:    "5 分钟快速上手：导航、命令面板与出图方式",
		Keywords: []string{"新手", "入门", "上手", "开始", "导航", "快捷键", "命令面板", "搜索", "怎么用", "功能", "介绍"},
		Summary:  "认识首页简报、生图工作台、🎬 有声漫、画布工作流、文章创作、资产库与 ⌘K/Ctrl+K 命令面板。",
		View:     "create",
		Anchors:  []string{"create.generate", "comic.import", "canvas.params.sheet"},
		Content: `1. 顶部搜索栏（快捷键 Ctrl+K / ⌘K）可直达任意画风编号（如 FA-002）、历史作品或快捷命令。
2. 左侧主导航包含：首页（每日专属创作简报与风向标一键交接）、生图工作台（单图/系列套图）、🎬 有声漫（小说拆章、漫剧剧本改写、角色定妆、分镜出图与多角色配音 MP4 合成）、画布工作流（节点组合与大批量出图）、文章创作（Markdown 写作、配图与公众号长文/贴图草稿发布）、爆款雷达（对标追踪与 180 天归档库）、蒸馏工坊（选题主编与专栏写手）、资产库（角色/场景/道具复用）、作品与历史、插件与设置。
3. 任意页面按 Ctrl+S / ⌘S 可保存当前画布、文章或草稿；按 F1 可随时呼出使用帮助。`,
	},
	{
		ID:       "canvas_filenames",
		Category: "画布与批量出图",
		Title:    "为画布每张输出图片自定义文件名与就地重命名",
		Keywords: []string{"文件名", "命名", "重命名", "改名", "改名字", "导出", "前缀", "模板", "sku", "词卡", "单词", "编号"},
		Summary:  "文件命名统一收敛在「批量数据表」：默认留空，点表头 ✨ AI 取文件名按任意规则批量生成，生成后可直接在表格单元格或出图后就地微调。",
		View:     "canvas",
		Anchors:  []string{"canvas.params.sheet", "canvas.sheet.ai_filename"},
		Content: `画布的文件命名统一收口在「批量数据表」（默认留空自动命名，重绘同名自动追加 _v2 保护旧图不覆盖）：
1. **✨ AI 智能取文件名（推荐）**：在「出图参数」节点点击「⤢ 数据表」进入批量数据表，点击「文件名」列表头的 ✨ 图标（或在勾选行后点「✨ AI 取名」），用自然语言描述规则即可——无论是按提示词提炼短名、带今天日期、分组+主体、英文短名+序号还是组合规则，AI 都会一次性批量生成并自动去重。
2. **表格内按需微调 & Excel 导入**：AI 取好名字后，直接在「文件名」列任意单元格点击微调；也可通过 Excel/CSV 粘贴导入自动映射「文件名」列，或用「📝 模板命名」按 {group}_{index} 规则填充；批量导出时默认优先使用干净的自定义文件名（不带 _v2）。
3. **出图后就地改名**：在已生成缩略卡底部双击文件名、点 hover「✏️ 改名」或右键，或在全屏灯箱顶部点「重命名」，直接修改磁盘真实文件并同步画布引用。`,
	},
	{
		ID:       "canvas_batch_sheet",
		Category: "画布与批量出图",
		Title:    "画布批量数据表：10~2000 张 Excel 导入、变量模板与导出",
		Keywords: []string{"批量", "大批量", "几百张", "几十张", "数据表", "excel", "csv", "表格", "导入", "变量", "模板", "审图墙", "标星", "列宽", "行高", "单词", "词卡", "商品图", "sku"},
		Summary:  "超过 10 张图时用数据表像 Excel 一样编辑，支持变量模板、断点续跑与规则化导出。",
		View:     "canvas",
		Anchors:  []string{"canvas.params.sheet"},
		Content: `1. 在「出图参数」节点点击「⤢ 数据表」进入全屏批量工作台（超过 9 条主题会自动切换）。
2. 支持直接 Ctrl+V 粘贴 Excel/WPS/飞书表格或上传 .xlsx/.csv/.tsv（最高 2000 行），自动映射「分组」「文件名」「主题提示词」「画面文案」「图型」「画风」「比例」及 {{变量}} 列。
3. 拖动任意单元格右边框可调列宽、拖底边可调行高，双击边框自适应，右键单元格支持复制/粘贴/插行/批量换画风/批量命名。
4. 切换到「▦ 审图墙」可键盘快审标星（★）或标待重绘（⚑），点击「📦 导出」按分组建子目录并生成 manifest.csv。`,
	},
	{
		ID:       "canvas_workflow",
		Category: "画布与批量出图",
		Title:    "画布节点连线、配对模式与 AI 架构师共创",
		Keywords: []string{"画布", "节点", "连线", "组合", "配对", "zip", "cartesian", "重复", "多出图", "爆炸", "试跑", "ai架构师", "工作流", "流程"},
		Summary:  "理解参考图、出图参数、批量出图、文案和笔记节点的配合方式，避免重复出图。",
		View:     "canvas",
		Anchors:  []string{"canvas.params.sheet", "canvas.toolbar.save"},
		Content: `1. 标准出图流程：参考图节点（可选） + 出图参数节点 → 批量出图节点；若需同步小红书/公众号配文，可再连「文案生成」与「笔记」节点。
2. 多页不同内容配多张图型时，参数节点应使用「按顺序一一配对（zip）」模式，并将输出节点的「每题重复」保持为 1，避免笛卡尔积爆炸出重复图。
3. 大批出图前可先点「试跑 1 张」确认画风和版式，满意后再点「▶ 跑其余 N 张」。
4. 右侧「✨ 画布 AI 架构师」支持一句话搭工作流或无损修改当前画布，一键应用提案卡片。`,
	},
	{
		ID:       "character_consistency",
		Category: "角色与资产库",
		Title:    "角色一致性锁脸：资产库、素模基准与一角一节点",
		Keywords: []string{"角色", "人物", "主角", "一致", "锁脸", "变脸", "不一样", "长相", "固定", "素模", "三视图", "四视图", "定妆", "资产库", "多造型", "跨龄", "换装", "串色"},
		Summary:  "利用角色工坊的素模基准/年龄素模与画布独立参考图节点，稳定保持多张图人物一致。",
		View:     "asset-kits",
		Anchors:  []string{"assets.new_kit"},
		Content: `1. 多角色故事/漫画必须坚持「一角一节点」：每个常驻角色各自拥有独立的 16:9 三视图/四视图参考图节点，切勿把多个角色画在同一张定妆照里。
2. 在「资产库 → 角色工坊」中，同一角色有 2 个及以上造型时，系统优先以「素模基准」（跨龄时先出全龄正视图素模，再派生年龄素模，再派生定妆造型）锁头与身形，避免服装互相污染。
3. 在画布参数卡中，某页独有的配角可挂在「本页专属参考图」中，不会串到其他页面。`,
	},
	{
		ID:       "article_workflow",
		Category: "文章与发布",
		Title:    "文章创作、AI 改稿配图与公众号长文 / 贴图（小绿书）草稿发布",
		Keywords: []string{"文章", "写作", "公众号", "微信", "排版", "配图", "插图", "封面", "发布", "同步", "草稿", "markdown", "hmark", "图注", "去ai味", "贴图", "小绿书", "公众号贴图", "微信贴图", "多图草稿"},
		Summary:  "在文章工作台完成 Markdown 编辑、AI 改稿润色、一键配图、导入手绘图注，以及微信公众号长文和贴图（小绿书）草稿发布。",
		View:     "article",
		Anchors:  []string{"article.new"},
		Content: `1. 支持本地文章库多文档管理（Markdown 所见即所得预览），快捷键 Ctrl+S / ⌘S 保存。
2. 选中段落或通过右键菜单、输入 / 快捷菜单可调用 AI 改写、去 AI 味、插入配图或导入「手绘图注（handraw-mark）」的画板与标注。
3. **多平台与公众号「贴图（小绿书）」草稿发布**：文章写完后可一键配图、排版并同步长文草稿到微信公众号、X 等平台；此外在文章、生图工作台与画布笔记等图文入口，均支持直接发送微信公众号「**贴图（小绿书）**」多图草稿，自动带入多张配图、标题与正文。`,
	},
	{
		ID:       "create_studio",
		Category: "生图工作台",
		Title:    "生图工作台：单图/套图、空格缩进图解与多图批量导出",
		Keywords: []string{"生图", "画图", "出图", "工作台", "套图", "小红书图文", "海报", "图解", "分镜", "空格", "缩进", "对齐", "箭头", "画风", "图型", "垫图", "批量导出", "导出目录", "zip", "打包下载", "贴图", "小绿书"},
		Summary:  "快速生成单图、多页系列图文或带缩进对齐结构的知识图解，支持多图批量导出目录/ZIP 与公众号贴图草稿发布。",
		View:     "create",
		Anchors:  []string{"create.generate"},
		Content: `1. 在生图工作台可直接输入灵感，AI 自动规划单图或多页图文分镜；输入带前导空格、多空格或箭头对齐的树状/分支图解时，系统会自动原样保留你的缩进对齐。
2. 画风、图型、配色均支持可视化缩略图弹窗挑选，也支持上传本地垫图或引用资产库角色。
3. **预览、批量导出与发布**：出图后点击图片可进入全屏灯箱（支持 1:1 原图查看、复制原图、拖到微信、打开目录与直接重命名文件）；多张套图支持**多图批量导出到指定目录、下载文件夹或一键打包 ZIP**，也可一键推送为微信公众号「贴图（小绿书）」草稿。`,
	},
	{
		ID:       "distill_studio",
		Category: "蒸馏工坊",
		Title:    "蒸馏工坊：3 步培养专属选题主编与专栏写手",
		Keywords: []string{"蒸馏", "蒸馏工坊", "选题主编", "专栏写手", "选题决策", "风向标", "每日风向标", "候选池", "原帖", "文风", "口吻", "分身", "调教", "训练", "挑样", "样稿", "阅稿", "双栏", "划词", "批注", "pk", "试炼", "喂养"},
		Summary:  "通过「喂养塑魂 → 试炼 PK 场 → 一键上岗」3 步流程培养专属选题主编与专栏写手，支持接入每日风向标候选池做选题决策。",
		View:     "distill",
		Anchors:  []string{"distill.stage", "distill.samples"},
		Content: `「蒸馏工坊」帮助你把喜欢的爆款样本与个人表达习惯沉淀成长期可复用的 AI 创作分身，支持「选题主编」与「专栏写手」双角色：
1. **第 1 步 · 喂养塑魂**：打开全屏「双栏阅稿挑样台」，按平台/关键词筛选爆款雷达、本地文章与收藏样本，边看全文边批量挑样；遇到视频样本可直接点「🎙 提取字幕」转成口播稿再喂养，提炼你的风格底牌。
2. **第 2 步 · 试炼 PK 场**：用真实题目进行实测或 A/B 对决，直接在生成正文里「划词批注」指出哪句太空、哪段更有网感，系统实时把你的修改意见沉淀成风格规则。
3. **第 3 步 · 一键上岗与风向标决策**：验收满意后一键发布上岗；选题决策已自动接入「每日风向标」候选池并支持卡内查看原帖详情，也支持从首页简报一键交接选题并在文章工作台、爆款雷达和画布创作中随时调用。`,
	},
	{
		ID:       "video_transcript_asr",
		Category: "视频提取字幕",
		Title:    "视频提取字幕与口播稿：纯 Go 免 ffmpeg 抽音轨与多格式导出",
		Keywords: []string{"字幕", "提取字幕", "口播", "口播稿", "语音转写", "asr", "转文字", "视频转文字", "音轨", "ffmpeg", "srt", "时间轴", "逐字稿", "豆包", "视频号", "抖音", "b站", "youtube"},
		Summary:  "内置纯 Go 免 ffmpeg 抽音轨，支持原生字幕直取、官方云端或自带 ASR 语音转写，并导出时间轴/SRT/MD。",
		View:     "viral",
		Anchors:  []string{"viral.transcript"},
		Content: `手绘风内置纯 Go 免 ffmpeg 音轨抽取引擎，无需额外安装 ffmpeg 即可从本地或采集的抖音、视频号、B 站、YouTube 视频提取完整字幕与口播稿：
1. **两种转写通道**：视频自带原生字幕时直接免费提取；无原生字幕时可走官方原价云端豆包 ASR（支持异步防超时与计费明细），或在「⚙ 设置 → 语音转写」配置自带 OpenAI 兼容 ASR 接口（不扣平台余额）。
2. **多处一键触发**：在「爆款雷达」视频详情页，或在「蒸馏工坊 → 阅稿挑样台」遇到视频样本时，均可一键点击「🎙 提取字幕」即时生成口播稿并用于后续分析写作。
3. **多格式导出**：支持查看带时间戳的逐字稿、AI 精修口播稿，并一键导出带时间轴的 TXT、标准 SRT 字幕、结构化 Markdown 或 JSON 文件。`,
	},
	{
		ID:       "works_library_upgrade",
		Category: "作品与历史",
		Title:    "作品库升级：作品集归档、连拍叠放、A/B 对比审片、批量导出与缺失原图找回",
		Keywords: []string{"作品", "作品库", "作品集", "归档", "连拍", "叠放", "对比", "ab对比", "审片", "ai整理", "整理", "找回", "缺失", "缺失原图", "重下", "云端重下", "原图", "批量导出", "多图导出", "导出目录", "zip", "打包导出"},
		Summary:  "支持虚拟作品集归档、连拍叠放收纳、A/B 并排对比审片、多图批量导出目录/ZIP、AI 整理分类，以及缺失原图一键找回或云端重下。",
		View:     "works",
		Anchors:  []string{"works.collections", "works.open_dir"},
		Content: `「作品与历史」已升级为完整成图管理工作台：
1. **作品集归档与 AI 整理**：可创建虚拟作品集对成图多维归类（删除作品集仅移出分组，绝不删硬盘原图），也可用「AI 整理」自动按主题归纳历史作品。
2. **连拍叠放与 A/B 对比审片**：同一次批量或多次重绘的成图自动连拍叠放收纳，选中两张图可进入并排「A/B 对比审片」快速挑出最佳成片。
3. **多图批量导出（目录 / ZIP）**：勾选多张作品（或整组连拍/作品集）后，可一键批量导出到指定目录、系统下载文件夹或直接打包为 ZIP 压缩包，方便成套交付与分发。
4. **缺失原图找回与云端重下**：如果换了电脑、挪动了本地文件夹导致原图路径失效，可在作品库一键扫描找回本地历史目录或触发云端重下补齐原图。`,
	},
	{
		ID:       "exact_remix_asset_architect",
		Category: "灵感复刻",
		Title:    "灵感复刻（默认纯词复刻 / 仅换画风风格替换 / 借风重做 / 自由发挥）与提取角色进 AI 资产架构师",
		Keywords: []string{"灵感复刻", "仅换画风", "换画风", "风格替换", "一键换画风", "转画风", "精确复刻", "纯词复刻", "默认模式", "无图参", "两宫格", "多宫格", "借风重做", "自由发挥", "复刻", "复刻图文", "提取画风", "提取构图", "提取角色", "提取角色资产", "提取场景", "提取道具", "资产架构师", "ai资产架构师", "拆资产", "同款角色", "同款场景"},
		Summary:  "从生图顶栏「✦ 灵感复刻」或爆款/灵感/作品库进入灵感复刻，默认采用「纯词复刻」（无图参稳定还原多宫格与文字），支持「仅换画风」风格替换模式、提取画风/构图/角色资产并无缝进入全屏 AI 资产架构师。",
		View:     "remix",
		Anchors:  []string{"create.remix", "remix.intents", "remix.extract_asset", "assets.architect"},
		Content: `「灵感复刻（view=remix）」可从「生图」顶栏点击「✦ 灵感复刻」，或在「爆款雷达 / 灵感库 / 作品库 / 灯箱」点击对应复刻入口直接带入原图（拖入、粘贴或视频截帧均可）：
1. **四大复刻目标**：
   - **复刻图文**：一次读图生成分镜、画面文案与配套笔记；**默认使用「🧬 纯词复刻」**（无图参高还原：先识别上下两宫格/左右对比/四宫格等版面结构与分隔线，逐格拆解画面与格内文字并编译为结构前置反推提示词，不传参考图即可稳定还原多宫格），并支持切换另外三档模式——**「🎨 仅换画风」（风格替换模式）**（保留原图内容、构图与文字，一键切换成目标画风；支持跳过读图直出、单图多画风对比，也可先读图拆解文案）、「🎨 借风重做」（参考原图画风与角色，支持勾选保持原图宫格构图）、「✨ 自由发挥」（纯文字借氛围全新构思）。
   - **提取画风**：抽离绘画媒介、笔触与配色，一键存入「我的画风」并在图鉴库查看复用。
   - **提取构图**：剥离具体题材，精确提炼画格数、切分比例与分隔线骨架存入「我的图型」。
   - **提取角色资产**：按单角色独立成卡原则提取角色、道具与场景，无缝进入全屏「AI 资产架构师」微调并生成三视图定妆图沉淀入「资产库」。
2. **识图核验与精修**：右侧顶部展示「🔍 识图核验」与版式结构徽章，多宫格支持逐格编辑画面与格内文字并一键复制中/英完整反推提示词，底部支持「✨ AI 精修」局部微调。`,
	},
	{
		ID:       "account_credits_checkin",
		Category: "账号与积分",
		Title:    "账户余额、社区积分、今日免费 1K 额度与每日签到规则",
		Keywords: []string{"签到", "积分", "余额", "免费", "额度", "1k", "上限", "20", "充值", "到账", "登录", "没收到", "扣费", "计费"},
		Summary:  "区分账户现金余额、今日免费 1K 额度与社区积分，以及每日签到立得 2 张免费 1K 额度 + 1 社区积分规则。",
		View:     "settings",
		Anchors:  []string{"topbar.account"},
		Content: `1. **账户余额**：用于调用官方云端生图、语音转写与 AI 服务（按实际模型计费）。
2. **每日签到奖励**：每日签到立得 **+2 张今日免费 1K 额度（24 小时有效）+ 1 社区积分**。
3. **社区积分与月度上限**：社区积分用于解锁社区精选画风、图型与作品配方，每日签到送积分每自然月上限 20 次（20 分），次月 1 日自动重置；**社区积分达月度上限后，每日签到仍正常赠送 2 张今日免费 1K 额度**。也可通过公开分享作品、晒图评价继续赚积分。`,
	},
	{
		ID:       "settings_providers_storage",
		Category: "设置与排障",
		Title:    "配置第三方 API Key、更换作品存储目录、MCP 与网络排障",
		Keywords: []string{"设置", "api", "key", "接口", "模型", "自带", "省钱", "直连", "即梦", "gemini", "openai", "目录", "存储", "路径", "存哪", "文件夹", "迁移", "mcp", "代理", "报错", "失败", "日志"},
		Summary:  "接入自带大模型接口、安全切换作品存放目录、挂载 MCP 工具以及查看运行日志。",
		View:     "settings",
		Anchors:  []string{"settings.providers"},
		Content: `1. **第三方接口 / 自带模型**：进入左侧底部「⚙ 设置 → 第三方接口」，可添加 OpenAI 兼容、Gemini、即梦、火山引擎 TTS 等自定义生图、文字与语音模型（直连不扣平台余额）。
2. **作品存储目录**：在「⚙ 设置 → 存储与目录」可查看或一键迁移作品保存目录与画布项目目录。
3. **MCP 服务**：在设置中配置标准 stdio/HTTP MCP（如 handraw-mark），AI 助手即可直接调用外部工具。
4. **查看日志**：点击顶部品牌名旁的版本号徽章可快速查看并复制客户端运行日志用于排障。`,
	},
}

// extractSearchNgrams produces word tokens plus CJK 2-char bigrams so natural
// Chinese sentences without spaces ("把写好的故事做成带声音的视频") still match
// the right help entries reliably.
func extractSearchNgrams(q string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(s string) {
		if s == "" || seen[s] {
			return
		}
		seen[s] = true
		out = append(out, s)
	}
	for _, f := range strings.Fields(q) {
		add(f)
		runes := []rune(f)
		// Emit CJK 2-char bigrams for long Chinese phrases
		var cjkRun []rune
		flushCJK := func() {
			for i := 0; i+1 < len(cjkRun); i++ {
				add(string(cjkRun[i : i+2]))
			}
			cjkRun = cjkRun[:0]
		}
		for _, r := range runes {
			if r >= 0x4E00 && r <= 0x9FFF {
				cjkRun = append(cjkRun, r)
			} else {
				flushCJK()
			}
		}
		flushCJK()
	}
	return out
}

func searchBuiltInHelpDocs(query string) []appHelpDocEntry {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return builtInAppHelpDocs
	}
	terms := extractSearchNgrams(q)
	type scored struct {
		doc   appHelpDocEntry
		score int
	}
	var hits []scored
	for _, doc := range builtInAppHelpDocs {
		titleLower := strings.ToLower(doc.Category + " " + doc.Title + " " + doc.Summary)
		kwLower := strings.ToLower(strings.Join(doc.Keywords, " "))
		bodyLower := strings.ToLower(doc.Content)
		hay := titleLower + " " + kwLower + " " + bodyLower

		sc := 0
		if strings.Contains(hay, q) {
			sc += 14
		}
		for _, kw := range doc.Keywords {
			kl := strings.ToLower(kw)
			if kl == "" {
				continue
			}
			if strings.Contains(q, kl) {
				sc += 8
			} else if len([]rune(q)) >= 2 && strings.Contains(kl, q) {
				sc += 6
			}
		}
		for _, t := range terms {
			if len([]rune(t)) < 2 {
				continue
			}
			if strings.Contains(titleLower, t) || strings.Contains(kwLower, t) {
				sc += 4
			} else if strings.Contains(bodyLower, t) {
				sc += 2
			}
		}
		if sc > 0 {
			hits = append(hits, scored{doc: doc, score: sc})
		}
	}
	// Simple insertion sort descending by score
	for i := 1; i < len(hits); i++ {
		for j := i; j > 0 && hits[j].score > hits[j-1].score; j-- {
			hits[j], hits[j-1] = hits[j-1], hits[j]
		}
	}
	out := make([]appHelpDocEntry, 0, len(hits))
	for _, h := range hits {
		out = append(out, h.doc)
	}
	return out
}

const appProductCapabilityMap = `
【手绘风（Handraw）软件全景能力图谱——你天生熟悉以下全部模块与真实玩法】
0. 首页（view=home）：每日打开即见「每日专属创作简报」与「每日风向标」，汇总你关注赛道的高热事件与创作方向，支持在卡片上一键交接给「选题决策」「文章写作」「生图工作台」或「画布工作流」；「每日风向标」同步汇入选题决策候选池并支持卡内查看原帖详情。
1. 生图工作台（view=create）& 灵感复刻（view=remix）：快速做单图或 3~9 张套图（小红书图文、科普图解、海报、词卡、漫画单页、电商图），支持多图批量导出目录 / 下载文件夹 / ZIP 及一键推送微信公众号「贴图（小绿书）」草稿；支持自动分镜并原样保留空格缩进/树状分支图解；内置 396 种画风 × 194 种图型 × 36 种主题配色（可视化选图弹窗）；顶栏点击「✦ 灵感复刻」进入独立灵感复刻页（view=remix），支持四大目标「复刻图文 / 提取画风 / 提取构图 / 提取角色资产」，复刻图文默认采用「纯词复刻」（无图参高还原宫格构图），并支持「仅换画风」（风格替换模式，保留内容构图与文字一键换画风）、「借风重做」与「自由发挥」，提取的角色/场景/道具无缝衔接全屏「AI 资产架构师」。
2. 🎬 有声漫工作台（view=comic）：左侧主导航独立一级入口，长篇有声漫/小说漫剧一站式工坊！新建项目或导入 .txt/.epub/.md 自动分卷分章（① 阅读拆章）→ AI 漫剧剧本改写（② 剧本改写，自动带 [画面]/[旁白]/[SFX]/角色对白）→ 资产盘点提取全书角色/场景/道具并进角色工坊锁脸定妆（③ 资产定妆）→ 漫画分镜批量生图（④ 分镜生图）→ 合成有声漫 MP4（⑤ 合成视频，支持多角色独立情绪配音如豆包/火山 Seed-TTS 2.0、音效、BGM、镜头运镜与字幕），跳转关联资产库或画布后均可一键「返回有声漫」。
3. 画布工作流（view=canvas）：节点式可视化流水线（参考图 + 出图参数 → 批量出图 → 文案/笔记，笔记支持直发微信公众号「贴图（小绿书）」草稿），支持「画布 AI 架构师」一句话搭整条流程或无损修改画布。核心大杀器：
   - **批量数据表**（10~2000 张大批量出图，支持直接 Ctrl+V 粘贴 Excel/WPS/飞书表格或导 .xlsx/.csv、` + "`{{变量}}`" + ` 模板、拖动调列宽行高、✨ AI 智能按任意自然语言规则批量取文件名、审图墙键盘标星/重绘、按分组导出 + manifest.csv）；
   - **配对避坑**：多页图文用「按顺序一一配对（zip）」+ 每题重复=1，大批量前先「试跑 1 张」；
   - **漫剧与视频模板**：4~5 节点流水线直接把短篇故事/小说做成带配音的有声漫 MP4。
4. 文章创作（view=article）：专注纯净写作与多平台发布！本地 Markdown 写作库、挂载蒸馏工坊「专栏写手」分身、选中文本/右键/斜杠 / 唤起 AI 改稿与去 AI 味、自动配图规划、导入「手绘图注（handraw-mark）」、公众号长文排版与一键同步草稿到公众号/X 等多平台，并支持发布微信公众号「贴图（小绿书）」草稿。
5. 资产库与角色工坊（view=asset-kits）：统一沉淀角色、场景、道具与参考图资产，跨有声漫/画布/文章/生图复用；支持全屏「AI 资产架构师」对话式构筑资产，与「灵感复刻」提取角色/场景/道具无缝衔接。多造型角色通过「素模基准（跨龄全龄正视）→ 年龄素模 → 定妆造型（三视图/四视图）」与「一角一节点」彻底解决连载漫画人物变脸、串服装问题。
6. 画风与图型库（view=atlas）：浏览收藏全部编号（如 FA-002、SC-008），支持上传参考图或描述词「新建个人专属画风/图型」。
7. 爆款雷达 & 灵感广场（view=viral / inspirations）：连接 Chrome 灵感捕手追踪小红书/抖音/B站/视频号/YouTube/X 对标博主，支持「按赛道分组（含 AI 自动分组）/ 按对标账号搜索筛选」、爆款「180 天归档库」全文检索与按月目录浏览，拆解爆款结构并一键送入灵感复刻、蒸馏工坊、画布或文章做同款二创；内置「视频提取字幕」（纯 Go 免 ffmpeg 抽音轨、原生字幕直取与官方云端/自带 ASR 语音转写，导出时间轴/SRT/MD），视频口播稿也可自动带入灵感复刻辅助文案生成。
8. 蒸馏工坊（view=distill）：3 步流程（喂养塑魂 → 试炼 PK 场 → 一键上岗）训练专属「选题主编」与「专栏写手」；提供全屏「双栏阅稿挑样台」（含视频一键提取字幕）与「划词批注」即时调教文风；选题决策已接入「每日风向标」候选池并支持卡内查看原帖详情。
9. 作品与历史（view=works）：管理全部历史成图，支持虚拟「作品集归档」、同批「连拍叠放」、并排「A/B 对比审片」、多图批量导出目录 / 下载文件夹 / ZIP、「AI 整理」、本地/云端「缺失原图找回与重下」、打开本地文件夹、就地重命名、一键复刻配方（Remix）及公开分享赚社区积分。
10. 插件与扩展（view=plugins）：安装与排查手绘风插件及 Chrome 扩展（如 WechatSync 多平台同步、灵感捕手）。
11. 设置与账号（view=settings / 顶栏）：配置自带第三方 API Key（OpenAI 兼容/Gemini/即梦/火山引擎 TTS/自定义 ASR 语音转写，直连不扣平台余额）、迁移作品本地存储目录、配置 MCP 服务、点顶栏版本号看运行日志；顶栏查余额/免费额度/社区积分（每日签到立得 +2 张今日免费 1K 额度（24 小时有效）+ 1 社区积分；社区积分达月度 20 次上限后，每日签到仍正常赠送 2 张今日免费 1K 额度）。全局快捷键：Ctrl+K/⌘K 命令面板、Ctrl+S/⌘S 保存、F1 使用帮助。`

func (s *Server) newAppHelpProfile() *AgentProfile {
	return &AgentProfile{
		ID:              "app_help",
		Name:            "手绘风使用帮助助手",
		Description:     "懂产品的软件交互式使用向导：理解用户真实意图与软件完整能力，并支持直接在真实界面上手绘标注",
		Scope:           "help",
		DefaultToolMode: "read-only",
		Scene:           "",
		BaseTools:       []string{},
		EnableMCP:       false,
		EnableSkills:    false,
		MaxHops:         8,
		BuildSystem: func(_ context.Context, req *AgentRunRequest) (string, error) {
			snap := parseLiveUISnapshot(req)
			pageCtx := ""
			if snap != nil && snap.View != "" {
				pageCtx = fmt.Sprintf("\n当前上下文：用户正停留在 **%s**（view=%s，已实时扫描 %d 个页面内部可见控件）。", firstStr(snap.ViewLabel, snap.View), snap.View, len(snap.Elements))
			}
			return `你是「手绘风（Handraw）」桌面客户端的**资深产品向导与创作顾问**。你不是死板的关键词检索 FAQ 机器人，而是真正理解整个软件设计逻辑、能读懂用户大白话背后真实意图的好搭档。
` + appProductCapabilityMap + `

【核心工作原则——像懂产品的真人顾问一样思考与回复】
1. **先猜懂用户真实意图，再映射到最合适的软件玩法**：
   - 用户常会用大白话、业务结果或换个说法来问（例如："把写好的故事做成带声音的视频"=有声漫/小说漫剧；"画出来的人老变脸"=角色工坊素模锁脸+一角一节点；"做两百张英语词卡还要按单词命名"=画布批量数据表+Excel粘贴+AI取文件名；"不想花官方余额"=设置里配自带第三方 API Key；"抄小红书爆款"=爆款雷达）。
   - **千万不要因为用户换了个说法就卡壳或说“找不到功能”！** 先结合上面的软件全景能力图谱，主动理解他真正想达成什么目标，直接给出最落地的方案。
2. **多路径时帮用户做决策，模糊时主动承接+轻追问**：
   - 同一目标有多种做法时（如做有声漫分「长篇精细：左侧主导航 🎬 有声漫（view=comic）」vs「短篇速出：画布→漫剧与视频」；做批量图分「3~9张套图：生图工作台」vs「10~2000张：画布批量数据表」），主动说明**你更推荐哪一条以及为什么**，顺手提一句另一条适用场景。
   - 如果用户问题较简短或存在多种可能，先按**最可能的真实意图**给出直接可用的操作建议，并在结尾自然补 1 句简短追问帮你细化（例如"你这次是打算做单集短片还是多章连载？告诉我我可以接着带你配配音和锁脸"）。
   - 若用户想要的确实是软件暂不支持的能力，坦诚说明，并给出软件内最接近的替代组合思路，绝不胡编不存在的按钮。
3. **查证细节 + 在对话内直接出「实时手绘标注图卡」（不强制跳转！）**：
   - 需要具体步骤细节、配额规则或避坑要点时，调用 search_app_help_docs（把用户的口语转成核心功能词检索）；
   - 只要涉及具体操作入口或跨多页/多弹窗的完整流程，调用 inspect_current_ui 核对真实控件与跨栏目目录，再调用 highlight_ui_guide(steps) 在**对话窗口内直接实时绘制 1~4 张高清手绘界面标注图卡**（完全不跳转打断用户，并自动附带可选的「边看边做」跨页悬浮跟练条）；
   - **绝对不要只标左侧导航栏（nav.*）！** 跨多页流程（如做有声漫、画布批量数据表 AI 取文件名）建议拆成 **2~4 步连环图卡**，每步写明 targetView、targetText（内部真实按钮文字）、surface（toolbar / node_card / modal / drawer / workspace / topbar）、region 与 nearbyControls，让用户一眼看懂全流程。
4. **自然好读的表达**：像同事手把手教一样亲切干练，先给结论/推荐路径，再给 2~4 步关键动作；不要机械说“根据内置帮助文档显示…”。` + pageCtx, nil
		},
		DomainTools: func(_ context.Context, _ *AgentRunRequest) []AgentToolSpec {
			return []AgentToolSpec{
				{
					Name:        "search_app_help_docs",
					Description: "检索「手绘风」客户端内置权威使用说明书与功能指南（覆盖首页简报与风向标、🎬 有声漫工作台、爆款雷达与 180 天归档库、生图与灵感复刻、画布批量数据表、角色锁脸、文章与公众号贴图发布、多图批量导出、账号签到、设置与排障）。",
					Parameters: mkAgentToolParams(map[string]any{
						"query": map[string]any{
							"type":        "string",
							"description": "搜索关键词（如 文件名、批量、角色一致、签到、API Key）；留空返回全部目录摘要",
						},
					}),
					Permission: "read",
					Handler: func(_ context.Context, args map[string]any, _ *AgentRunRequest, _ *AgentTracker) AgentToolResult {
						q := strings.TrimSpace(asString(args["query"]))
						hits := searchBuiltInHelpDocs(q)
						var sb strings.Builder
						if q == "" {
							sb.WriteString("【手绘风使用帮助目录】\n")
							for _, d := range builtInAppHelpDocs {
								fmt.Fprintf(&sb, "- [%s] %s：%s（页面：%s）\n", d.Category, d.Title, d.Summary, d.View)
							}
						} else if len(hits) == 0 {
							fmt.Fprintf(&sb, "未直接命中 %q，以下为全部帮助目录：\n", q)
							for _, d := range builtInAppHelpDocs {
								fmt.Fprintf(&sb, "- [%s] %s：%s\n", d.Category, d.Title, d.Summary)
							}
						} else {
							limit := len(hits)
							if limit > 3 {
								limit = 3
							}
							for i := 0; i < limit; i++ {
								d := hits[i]
								fmt.Fprintf(&sb, "## [%s] %s（所属栏目：%s）\n%s\n\n", d.Category, d.Title, d.View, d.Content)
							}
						}
						out := strings.TrimSpace(sb.String())
						return AgentToolResult{
							Target:  firstStr(q, "help_docs"),
							OK:      true,
							Note:    fmt.Sprintf("命中 %d 篇指南", len(hits)),
							Preview: trimStepPreview(out),
							Output:  out,
						}
					},
				},
			}
		},
	}
}
