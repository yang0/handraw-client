package server

import (
	"fmt"
	"net/http"
	"strings"
)

// NovelRewriteSkill defines a built-in adaptation/rewrite skill exposed to Novel Studio (#666).
//
// Attribution & Open-Source Notice:
// The craft principles distilled below are concise, original adaptations inspired by the following
// permissive-licensed open-source repositories on GitHub:
//   - eternityspring/shuohao-skills (Apache-2.0) — common AI-renderable actions, motion cold opens, beat pacing
//   - zenstory-ai/drama-skills (MIT) — conflict four-beat locking, late-in/early-out, externalizing psychology, compression with carriers
//   - KKKKhazix/human-writing (MIT) — anti-AI-slop rules, fiction subtext, removing redundant emotion labels, sentence-length rhythm
type NovelRewriteSkill struct {
	ID            string `json:"id"`
	Icon          string `json:"icon"`
	Label         string `json:"label"`
	Desc          string `json:"desc"`
	Source        string `json:"source,omitempty"`
	License       string `json:"license,omitempty"`
	DefaultRunes  int    `json:"defaultRunes,omitempty"`
	DefaultFormat string `json:"defaultFormat,omitempty"` // script_md | script_triangle | motion_comic | prose
	Placeholder   string `json:"placeholder"`
	Prompt        string `json:"prompt"`
}

func resolveEffectiveRewriteFormat(recipeFormat string, skill NovelRewriteSkill) string {
	switch strings.ToLower(strings.TrimSpace(recipeFormat)) {
	case "script_md", "script_triangle", "motion_comic", "prose":
		return strings.ToLower(strings.TrimSpace(recipeFormat))
	}
	if skill.DefaultFormat != "" {
		return skill.DefaultFormat
	}
	return "prose"
}

func resolveMotionComicLimits(recipe NovelAdaptationRecipe) (narration, dialogue, monologue int) {
	clamp := func(v, def, minV, maxV int) int {
		if v <= 0 {
			return def
		}
		if v < minV {
			return minV
		}
		if v > maxV {
			return maxV
		}
		return v
	}
	narration = clamp(recipe.NarrationMaxRunes, 30, 10, 200)
	dialogue = clamp(recipe.DialogueMaxRunes, 14, 4, 80)
	monologue = clamp(recipe.MonologueMaxRunes, 12, 4, 80)
	return
}

func novelRewriteFormatInstructions(format string, recipe NovelAdaptationRecipe) string {
	switch format {
	case "script_md":
		return `【输出格式 · 标准 Markdown 短剧剧本（源自 drama-skills, MIT，严格遵守）】
必须按以下五类行输出，禁止写成普通小说散文段：
- 集标题：` + "`# 【本集标题】`" + `
- 场景标题（每换时空必起新场）：` + "`## 场1 内 · 地点 · 时间/天气`" + `（空间只写「内」「外」或「内外」），紧接一行 ` + "`人物：角色A、角色B`" + `
- 动作行：独立成段，只写观众看得见的可见动作（如 ` + "`林遥把登记回执拍回台面。`" + `）。严禁在动作行里夹带引号台词，也严禁在动作行首用「短语：」避免被误判成角色台词。
- 对白行：` + "`角色名（可选具体动作提示）：台词`" + `。说话人始终明确；括号里只写可表演的具体动作（如「压低声音」「推过文件夹」），不写「愤怒地」「悲伤地」等抽象情绪词；台词本身不加引号。
- 制作标签（仅在推进剧情或制作必需时使用，不强求全填）：
  - ` + "`[OS] 角色名：同一场景画外说话人的台词`" + `
  - ` + "`[VO] 角色名：内心独白或旁白叙述`" + `
  - ` + "`[SFX] 会改变注意或剧情的声音`" + `
  - ` + "`[画面文字] 显示位置：观众必须看清的准确文字`" + `
  - ` + "`[连续性] 后续容易漏掉的站位或道具状态`" + `
  - ` + "`[转场] 有叙事作用的转场`" + `
- 不要在故事剧本里写景别（特写/全景）、推拉摇移或焦段，镜头语言留给下游分镜阶段。

格式示例：
## 场1 内 · 社区服务台 · 傍晚
人物：林遥、办事员

林遥把手写回执拍回窗口台面，食指点住右上角。

林遥（压低声音）：看清楚，我是五点前交的材料。

[OS] 走廊里的同事：别吵了，系统后台刚吐出机打回执。

[画面文字] 机打回执首行：提交时间 16:52

[连续性] 林遥右手攥着机打回执；手写回执仍摊在台面上。`

	case "script_triangle":
		return `【输出格式 · 中文片场三角符号短剧剧本（严格遵守）】
必须按以下格式输出，禁止写成普通小说散文段，且不要与 [OS]/[VO] Markdown 标签混用：
- 场头：` + "`1-1 日 内 地点`" + `（格式：集-场 昼/夜/日/傍晚 内/外 地点），紧接一行 ` + "`人物：角色A、角色B`" + `
- ` + "`△ 环境描写或空镜画面`" + `（独立成行）
- ` + "`▲ 人物可见动作或反应`" + `（独立成行，不夹带台词引号）
- ` + "`角色名（可选具体动作提示）：台词`" + `（台词不加引号）
- ` + "`角色名OS：内心独白或心声`" + `（此格式下 OS 表示内心独白）
- 必要制作提示用方头括号：` + "`【音效】...`" + `、` + "`【字幕】...`" + `、` + "`【闪回】`" + `、` + "`【切至】`" + `

格式示例：
1-1 傍晚 内 社区服务台
人物：林遥、办事员
△ 夕阳斜照进空荡的服务大厅。
▲ 林遥把手写回执拍回窗口台面。
林遥（压低声音）：看清楚，我是五点前交的材料。
林遥OS：三年了，这笔账该算清了。
【音效】打印机吐纸声。`

	case "motion_comic":
		maxNar, maxDial, maxMono := resolveMotionComicLimits(recipe)
		return fmt.Sprintf(`【输出格式 · 动态漫分镜（逐拍 1 图 = 1 拍，严格遵守）】
按快节奏语音 + 图片轮播的节奏，将本章拆解为连续的「拍」（每拍对应 1 张独立画面）。严禁写成普通小说散文段，也不要混用 `+"`## 场1`"+` 或 `+"`△/▲`"+` 格式。第 1 拍直接进入故事动作与冲突，不要做封面页。

每拍必须严格按以下 Markdown 结构输出：
- 集标题（全文开头写一次）：`+"`# 【本集标题】`"+`
- 拍标题：`+"`### 第 01 拍 · 景别`"+`（编号两位起递增；景别从 特写 / 近景 / 中景 / 全景 / 俯拍 / 仰拍 中选一）
- `+"`- **画面**：`"+`**每拍必有**。40–90 字的完全自包含画面描述：写清角色准确姓名与简短外观/服装（严禁「她/他/两人/主角/对方/同上」等裸代词）、具体时间与地点、看得见的动作与神态、关键道具状态；只写常见易画动作，不写抽象心理结论。
- `+"`- **旁白**：`"+`**每拍必有**。严格 ≤ %d 字。主叙事口播句，短促口语、有推进感，不要附加任何「进不进画面/字幕位置」等制作说明。
- `+"`- **对话**：`"+`可选，无则整行省略。格式为 `+"`角色名：台词`"+`（台词不加引号），严格 ≤ %d 字（仅计台词本身）；每拍最多 1–2 句短交锋。
- `+"`- **独白**：`"+`可选，无则整行省略。格式为 `+"`角色名OS：内心独白`"+`，严格 ≤ %d 字（仅计独白本身），用于点睛吐槽或言行反差。
- `+"`- **VO**：`"+`可选，无则整行省略。格式为 `+"`说话人/来源：简短画外音`"+`（如电话声、广播声、门外喊声）。
- `+"`- **音效**：`"+`可选，无则整行省略。1–4 字简短拟声词或音效提示（如 `+"`啪！`"+`、`+"`咔嚓！`"+`、`+"`叮——`"+`）。

格式示例：
### 第 01 拍 · 近景
- **画面**：傍晚社区服务台内，林遥（黑长直低马尾、浅杏针织衫）把一张手写回执拍在台面上，食指用力点住右上角，眼神凌厉；窗口后的办事员（深蓝工装）微微后仰。
- **旁白**：卡着五点交的材料，对方却一口咬定我超时了。
- **对话**：林遥：看清楚，五点前交的！
- **独白**：林遥OS：还好我早留了底。
- **音效**：啪！

### 第 02 拍 · 特写
- **画面**：傍晚社区服务台窗口旁，一台白色热敏打印机正吐出机打回执，纸面清晰印着时间「16:52」；林遥（浅杏针织衫袖口）伸手准备去接。
- **旁白**：话音刚落，他身后的打印机却突然响了。
- **VO**：走廊同事：别吵了，后台回执出来了！
- **音效**：滋啦——`, maxNar, maxDial, maxMono)

	default: // prose
		return `【输出格式 · 纯净小说体】
干净分段输出改编后的正文，角色对话用中文引号「」或“”包裹，不要加“改写后：”前缀，也不要夹杂剧本场头编号。`
	}
}

const novelRewriteDeAIOverlay = `
【叠加规则 · 去 AI 味与活人感（源自 human-writing, MIT）】
1. 禁止翻案腔：严禁使用「不是A，而是B」「不在于A，而在于B」「你以为A，其实B」「表面上A，实际上B」「与其说A，不如说B」及其变体，想下判断直接说出。
2. 禁止 AI 腔调词与标点：成稿不用破折号「——」，冒号仅用于引出人物原话；禁「说白了」「值得注意的是」「先说结论」「赋能」「底层逻辑」；禁三项以上整齐排比；禁抽象名词配具体动词抒情（如「时间保管着细节」「焦虑显出形状」）。
3. 删重复情绪翻译：动作或原话已写出情绪就停住，不要在「他把门打开又关上」后面追一句「他犹豫了」；神态写看得见的脸和身体，少用「神情复杂」「脸色难看」等结论词。
4. 句子先交出主干、长短句有高低差：先说谁做了什么，一句话堆四个「的」就重写；删掉多余连词，不要每段都用一句短判断句收尾；结尾停在具体动作或后果上，绝不升华到时代与人生。`

var builtinNovelRewriteSkills = []NovelRewriteSkill{
	{
		ID:           "comic_drama",
		Icon:         "🎬",
		Label:        "AI 漫剧剧本",
		Desc:         "常见可见动作 + 运动冷开场 + 短台词 + 集尾卡点，专为 AI 出图/漫剧优化",
		Source:       "shuohao-skills / drama-skills",
		License:      "Apache-2.0 / MIT",
		DefaultRunes:  1800,
		DefaultFormat: "script_md",
		Placeholder:   "补充改写要求（可选），如：重点突出动作神态、强化双方对峙、每段不超过两句…",
		Prompt: `你正在执行「AI 漫剧剧本」改编 Skill（核心方法论提炼自 shuohao-skills 与 drama-skills）。请严格遵守以下创作纪律：

1. **常见动作是 AI 生成的生命线**：只写镜头容易画/演出来的常见具体动作（如坐下、站起、递东西、拍桌、按住、回头、抱紧、转身离开、夺过物件）。严禁写精密多物物理交互（如「伸篙一挡担子稳稳落舱」）、微小动作（如「睫毛颤」「收了半寸」）或抽象比喻画面（如「像被雾攥住的茧」）。戏剧张力靠常见动作的组合与时机，不靠文学辞藻。
2. **运动中冷开场（前 3 拍必有钩子）**：开篇拒绝静物特写死画面（如「旧皮箱抱在怀里」），改为带主体运动的具象画面（如「抱着旧皮箱在雾里狂奔」），静态细节留给后续落点。若有上一章结尾悬念，开场先接住再推进。
3. **台词短、动作密（治广播剧病）**：
   - 单句台词 ≤ 35 字，一口气说得完；长句拆成两句，中间插一拍动作或对手反应。
   - 谁的话像谁（身份、性情、处境不同，盖住名字也能认出）。
   - 每 2–3 句台词之间必须插一拍可见画面动作，严禁超过 4 句连续干聊。
   - 动作行里不许夹带引号台词或纯心理结论（「气氛很尴尬」写不得）。
4. **心声 [VO] 省着用**：画面已演明白的事不再用旁白重复解说；整章精炼 [VO] 控制在 2–4 条以内，专用于「表面平静、内心翻江倒海」的言行错位或一句话浓缩多年积怨。
5. **空间与道具连戏（治空间跳变）**：改完每一拍连读前后两拍，确保人物站位、谁堵着门/谁在场、关键道具此刻在谁手上始终连续；减少无意义的频繁换景，尽量在一个场景把戏拧紧。
6. **结尾必留悬念（治断头戏）**：最后一拍必须落在具体悬念上——一句没说完的话、一个突然的动作、一张曝光的物证或一声异响，绝不平收。`,
	},
	{
		ID:            "motion_comic",
		Icon:          "🎞️",
		Label:         "动态漫分镜",
		Desc:          "1 图 1 拍快节奏解说漫：自包含画面 + 每拍必有旁白 + 超短对话/独白/VO/音效",
		Source:        "Built-in（参考 shuohao-skills / drama-skills 动作纪律）",
		License:       "MIT",
		DefaultRunes:  2200,
		DefaultFormat: "motion_comic",
		Placeholder:   "补充改写要求（可选），如：旁白偏吐槽爽感、加快打脸切换节奏、每章拆 15 拍左右…",
		Prompt: `你正在执行「动态漫分镜（解说漫）」改写 Skill，面向快节奏语音 + 图片轮播的动态漫制作。请严格遵守以下创作纪律：

1. **一图一拍，旁白穿线**：每一拍对应 1 张独立画面（约 2–4 秒语速）。旁白是整集的叙事骨架，**每一拍都必须有旁白**，用短促、上头、有悬念感的口语把剧情往前推，前后两拍衔接丝滑，不要断层。
2. **第 1 拍直入冲突（禁封面页）**：不要写封面、人物介绍或空洞环境铺垫，第 1 拍直接切入带动作的危机、反差、羞辱或反常画面。
3. **画面完全自包含 + 常见易画动作**：每一拍的画面都会独立交给下游生图，因此每拍必须重新写出登场角色的准确姓名与简短外观/服装、具体时间与地点、可见动作/表情及关键道具，严禁使用「她/他/两人/同上」等裸代词；只写常见可画动作（拍桌、递出、回头、拉住、甩开、后退），禁写抽象情绪标签或复杂多物物理交互。
4. **对话、独白、VO 宁缺毋滥且严控字数**：
   - 不是每一拍都要塞满对话和独白；只在能制造交锋、反差、笑点或情绪爆点时加入，没有就省略该行。
   - 严守格式说明里指定的旁白、对话、内心独白字数上限，绝不写成大段长台词。
5. **景别轮换与道具连戏**：相邻两拍交替使用不同景别（如 中景 → 近景 → 特写 → 全景）避免轮播呆板；保持人物站位、服饰与关键道具在相邻拍之间连续一致。
6. **尾拍强卡点**：最后一拍停在反转揭晓前、一句没说完的话、突然出现的物证或异响上，绝不平收。`,
	},
	{
		ID:           "short_drama_adapt",
		Icon:         "🎭",
		Label:        "短剧冲突改编",
		Desc:         "冲突四步咬合 + 晚进早出 + 心理外化为改变处境的实打实行动",
		Source:       "zenstory-ai/drama-skills",
		License:      "MIT",
		DefaultRunes:  1800,
		DefaultFormat: "script_md",
		Placeholder:   "补充改写要求（可选），如：突出反派施压、把核心物证提前亮出、保留某个原著金句…",
		Prompt: `你正在执行「短剧冲突改编」Skill（核心方法论提炼自 drama-skills）。请严格遵守以下剧作原则：

1. **守住原著必保设定**：核心人物的立场与处事路数、核心关系、主线脉络与世界规则不得擅自篡改或无故黑化。
2. **压缩必留载体**：压缩背景铺垫或前史时，必须明确落成具体载体（一句短 [VO]、一个闪回画面、一件物证或一句交锋台词），不能一刀删空导致后文动机断桥。保包袱/反差完整优先于堆砌事件数量。
3. **冲突四步咬合（晚进早出）**：
   - 诉求当场可争（把「想要尊严」落成「逼对方当众认下假账」「赶在落锁前拿到钥匙」）。
   - 阻拦不止干巴巴说「不行」：用开条件、偷换题目、抽走资源、拉拢第三人或揪住证据卡脖子。
   - 变局逼出新动作：每场结束必须落定新事实、筹码易手或关系洗牌。
   - 晚进早出：砍掉寒暄、让茶与纯赶路，直接切入火药味已起的时刻，胜负或态度刚落定立刻切走。
4. **心理外化为改变处境的行动**：拒绝「倒水、看窗外、紧攥拳头」这类不改变处境的假动作。把原地停表式心理复盘改成当场抽走筹码的决断行动（如落锁、撤回转账、拍下回单、交还钥匙、退回外人一侧）。
5. **巧合只送麻烦，不白送退路**：关键转折靠人物抉择与代价推动，不靠天降外援或对手突然失智。`,
	},
	{
		ID:           "first_person_hook",
		Icon:         "🔥",
		Label:        "第一人称推文",
		Desc:         "强代入感第一人称 + 黄金 3 句钩子 + 短句快节奏 + 章尾强卡点",
		Source:       "drama-skills + 推文节奏法",
		License:      "MIT",
		DefaultRunes: 1600,
		Placeholder:  "补充改写要求（可选），如：口语更犀利、主角偏腹黑爽感、多用短段落…",
		Prompt: `你正在执行「第一人称爆款推文」改写 Skill：

1. **强代入第一人称**：全程紧贴主角视角（「我」），只写主角当下能看见、听见和算计的事，杜绝全知上帝视角剧透。
2. **开篇黄金 3 句**：前 3 句必须直接抛出危机、反差、羞辱或反常事实，绝不用环境描写或「我叫XX，今年二十岁」慢热开场。
3. **首章/前段四要素自然交代**：若本章含开篇前提，需在推进冲突的过程中顺带交代：主角是谁、从哪来（反差/隐藏身份）、凭什么能做到（底牌/依仗）、眼下为何非做不可。
4. **节奏紧凑、短段为主**：每段 1–3 句，适配手机竖屏与漫剧口播；保留高光打脸对白与原著语感锋芒，大刀砍掉重复铺垫。
5. **章尾强卡点**：在情绪最高点、反转揭晓前或新危机砸下的瞬间戛然而止。`,
	},
	{
		ID:           "human_fiction",
		Icon:         "🪶",
		Label:        "去 AI 味润色",
		Desc:         "消除翻案腔与机器感，让人物靠选择与对白自己把事做出来",
		Source:       "KKKKhazix/human-writing",
		License:      "MIT",
		DefaultRunes: 2200,
		Placeholder:  "补充改写要求（可选），如：偏克制冷峻文学风 / 偏烟火气生活流 / 尽量贴近原作篇幅…",
		Prompt: `你正在执行「去 AI 味虚构润色」Skill（核心方法论提炼自 human-writing, MIT）。请在保留原作剧情、人物与世界规则的前提下，把文字改得像一个有血有肉的作者亲手写的：

1. **性格藏在选择里**：不给人物贴「善良、聪明、冷漠、敏感」标签；写他在谁面前退让、碰到什么撒谎、如何权衡与反悔。
2. **每场戏结束改变一点东西**：离开场景时至少改变信息、关系、计划、风险、权力或情绪中的一项；删短纯寒暄与设定说明。
3. **对白在做事**：人物说话是在试探、遮掩、说服、拖延、靠近或保面子；可以答非所问、说一半；两人已知的背景绝不为读者重念一遍。
4. **细节跟着视角走，删重复翻译**：紧张的人先看出口，心虚的人记住对方沉默了多久。动作已写出情绪就停住，别追一句解释；但动作看不出来的内心权衡（算哪笔账、怕哪件事）仍要稳稳托住，不把人物写成木偶。
5. **设定等人物碰到再讲**：先让人看见规则/物件怎么被使用，再补名字与来历。
6. **场景与概述交替**：关键选择与不可撤回的动作慢下来写场景；赶路、重复劳动与时间流逝一笔概述带过。` + novelRewriteDeAIOverlay,
	},
	{
		ID:           "faithful_compact",
		Icon:         "✂️",
		Label:        "精简忠实",
		Desc:         "严守原著视角、文风与包袱，精准删水压缩篇幅",
		Source:       "drama-skills 压缩法",
		License:      "MIT",
		DefaultRunes: 1800,
		Placeholder:  "补充改写要求（可选），如：保留原著某段对话、重点压缩打斗/背景说明…",
		Prompt: `你正在执行「精简忠实版」改写 Skill：

1. **忠于原著**：严格保持原作叙事视角、人物关系、核心设定、因果顺序与文风语感，不擅自加戏、不魔改人设、不丢失前后呼应的笑点/伏笔包袱。
2. **精准去水**：删除重复交代、原地踏步的心理循环、冗余的过渡寒暄与无效环境堆砌；将多句同义描写合为一句精准表达。
3. **压缩留载体**：被压缩的关键背景或前因，必须用一句简短叙述、动作或对白保住其戏剧作用，确保后续章节衔接不断桥。`,
	},
	{
		ID:           "suspense_fast",
		Icon:         "⚡",
		Label:        "悬疑快节奏",
		Desc:         "放大信息差、倒计时压迫与反转张力",
		Source:       "Built-in",
		License:      "MIT",
		DefaultRunes: 1800,
		Placeholder:  "补充改写要求（可选），如：强化诡异氛围、提前埋下某个物证线索…",
		Prompt: `你正在执行「悬疑快节奏」改写 Skill：

1. **信息差驱动**：刻意保留关键谜底到最后揭晓，用异常细节、物证状态变化与人物反常反应制造压迫感。
2. **限时与阻力**：放大时间紧迫感与当场阻力（利用原作已有角色、规章或环境，不凭空编造精确秒数或天降外援）。
3. **短促切场与反转**：晚进早出，用简短冷静的句子加速推进；在真相貌似落定时抛出新疑点或反转收尾。`,
	},
	{
		ID:           "custom",
		Icon:         "✏️",
		Label:        "自定义",
		Desc:         "完全按你的指令自由改写",
		Source:       "Built-in",
		DefaultRunes: 1800,
		Placeholder:  "请输入你的改写要求，如：改成轻松吐槽风格，把反派写得更蠢萌，保留原著核心剧情…",
		Prompt:       "严格遵循下方用户自定义改写指令，同时确保剧情连贯、人物不改名、无错别字。",
	},
}

func getNovelRewriteSkill(id string) NovelRewriteSkill {
	norm := strings.ToLower(strings.TrimSpace(id))
	// Backward compatibility with previous default preset ID.
	if norm == "" || norm == "comic_script" {
		norm = "comic_drama"
	}
	for _, sk := range builtinNovelRewriteSkills {
		if sk.ID == norm {
			return sk
		}
	}
	return builtinNovelRewriteSkills[0]
}

func (s *Server) novelStudioListSkills(_ http.ResponseWriter, _ *http.Request) (any, error) {
	return map[string]any{
		"items": builtinNovelRewriteSkills,
	}, nil
}
