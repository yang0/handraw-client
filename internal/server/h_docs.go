package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/yang0/handraw-client/internal/jobs"
	"github.com/yang0/handraw-client/internal/providers"
	"github.com/yang0/handraw-client/internal/store"
)

type workflowTemplate struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Desc  string `json:"desc"`
	Tier  string `json:"tier,omitempty"`
	Nodes []any  `json:"nodes"`
	Edges []any  `json:"edges"`
}

func builtinTemplates() []workflowTemplate {
	return []workflowTemplate{
		{
			ID:   "tpl_novel_promo_studio",
			Name: "小说推文工坊（小说导入 → 本章拆解 → 角色与场景设定 → 漫剧导演台 → 视频合成）",
			Desc: "5 节点小说漫剧流水线：管理 .txt/.md 书源 → 拆解本章分集大纲 → 角色与场景定妆锁音色 → 沉浸漫剧分镜出图 → 火山多角色 TTS + 分格导览 9:16 视频合成",
			Tier: "core",
			Nodes: []any{
				map[string]any{
					"id": "novel_book1", "type": "novel_book", "title": "1. 小说导入与管理", "x": 28, "y": 52,
					"novelTitle":       "烬雪断簪录",
					"eraSpec":          "架空明制深冬皇城，朱墙白雪、飞鱼服与木簪粗袄分明",
					"sliceWindowRunes": 12000,
					"chapterSeq":       1,
				},
				map[string]any{
					"id": "novel_src1", "type": "novel_source", "title": "2. 本章原文与分集", "x": 412, "y": 52,
					"novelTitle":        "烬雪断簪录",
					"splitMode":         "single",
					"episodeCount":      3,
					"defaultImageCount": 7,
					"narrativePov":      "first_person",
					"adaptStyle":        "viral_hook",
					"novelText":         "大雪封宫的第三夜，新任掌印谢危楼带锦衣卫撞开了冷宫偏殿的残门。\n所有人都以为他是来赐死我这个废后沈清秋的。毕竟三年前，是我亲手折断了他的青玉簪，将他逐出京城。\n他披着玄黑飞鱼大氅踏雪而来，靴尖停在我冻僵的指尖前，居高临下地丢下一封盖着暗红麒麟火漆印的密诏。\n「娘娘可知，满朝文武联名请斩你全族？」他嗓音冷得像冰渣，左眼下的泪痣却在孤烛下微微发颤。\n我没有抬头求饶，只是从袖中摸出那半截保存了整整三年的青玉断簪，轻轻搁在火盆边缘。\n谢危楼瞳孔骤缩，竟徒手伸进炭火将断簪攥进掌心，鲜血顺着青玉凤首滴落：「沈清秋，你敢烧它试试！」\n就在这时，殿外风雪朱雀长廊突然响起急促的铜锣声——本该死在边关的先太子，竟带着三千铁骑破门而入……",
					"episodes": []any{
						map[string]any{
							"id":            "tp_novel_demo_1",
							"topic":         "被废冷宫第三年，昔日被我折簪逐走的死对头成了权倾朝野的摄政掌印",
							"angle":         "青玉断簪徒手夺炭火的反差名场面 + 殿外先太子破门惊变",
							"sourceExcerpt": "大雪夜掌印谢危楼闯入冷宫偏殿，向废后沈清秋丢下请斩密诏。沈清秋拿出三年前的半截青玉断簪欲投火盆，谢危楼失态徒手入炭火夺回断簪滴血，殿外朱雀长廊忽传先太子带铁骑破门的铜锣声。",
							"cliffhanger":   "殿门被风雪撞开，本该死在边关的人踏入火光之中，谢危楼猛地将沈清秋护在身后……",
							"imageCount":    7,
							"enabled":       true,
							"status":        "pending",
						},
					},
				},
				map[string]any{
					"id": "novel_bible1", "type": "novel_bible", "title": "3. 角色与场景设定", "x": 800, "y": 52,
					"presetId":     "preset_novel_palace",
					"novelTitle":   "烬雪断簪录",
					"genre":        "古风悬疑言情",
					"eraSpec":      "架空明制深冬皇城，朱墙白雪、飞鱼服与木簪粗袄分明",
					"worldSummary": "架空王朝冬夜皇城，朱墙白雪与冷冽宫灯交织，清冷克制的东方水墨手绘电影感",
					"narrativePov": "first_person",
					"characters": []any{
						map[string]any{"id": "char_1", "name": "沈清秋", "roleTag": "女主", "voiceId": "zh_female_wanwanxiaohe_moon_bigtts", "appearance": "20岁清冷古风女子，乌黑长发松挽木簪配碎发，冷白皮丹凤眼，眼尾淡红，身穿素白交领广袖旧袄配青灰披风", "refSpecs": []any{}},
						map[string]any{"id": "char_2", "name": "谢危楼", "roleTag": "男主", "voiceId": "zh_male_m191_uranus_bigtts", "appearance": "24岁冷峻权臣青年，墨发高束银冠，眉骨锋利狭长黑眸，左眼下有一颗小泪痣，身穿玄黑织金飞鱼大氅", "refSpecs": []any{}},
					},
					"props": []any{
						map[string]any{"id": "prop_1", "name": "青玉断簪", "description": "断成两截的温润青玉发簪，簪首精雕展翅凤鸟纹，断口锋利泛着淡淡冷青微光", "refSpecs": []any{}},
						map[string]any{"id": "prop_2", "name": "密诏火漆信", "description": "泛黄宣纸折叠的加急密函，封口盖着暗红麒麟火漆印，边角微焦", "refSpecs": []any{}},
					},
					"scenes": []any{
						map[string]any{"id": "scene_1", "name": "冷宫偏殿·雪夜", "description": "破败古风宫殿偏殿室内，雕花残破木窗外鹅毛大雪纷飞，木案上一盏孤烛摇曳，冷蓝雪光与暖黄烛火冷暖对撞", "refSpecs": []any{}},
						map[string]any{"id": "scene_2", "name": "朱雀长廊·风雪", "description": "皇城深宫朱红柱长廊，廊下悬挂白纱宫灯随寒风倾斜，青石阶积满厚雪与一串深脚印", "refSpecs": []any{}},
					},
				},
				map[string]any{
					"id": "novel_dir1", "type": "novel_director", "title": "4. 漫画推文导演台", "x": 1196, "y": 52,
					"gateMode":       "plan_first",
					"formatStrategy": "hybrid_promo",
					"styleStrategy":  "single",
					"style1":         "",
					"layout":         "SB-002",
					"ratio":          "3:4",
					"onError":        "pause",
					"resolution":     "1k",
					"platform":       "xiaohongshu",
					"tone":           "悬念沉浸",
				},
				map[string]any{
					"id": "novel_video1", "type": "novel_video", "title": "5. 漫剧视频合成", "x": 1592, "y": 52,
					"narratorVoiceId": "zh_male_dayi_saturn_bigtts",
					"dialogueEnabled": true,
					"bgmMood":         "auto",
					"sfxEnabled":      true,
					"atmosphereMode":  "auto",
					"subtitleStyle":   "none",
				},
			},
			Edges: []any{
				map[string]any{"id": "e_np0", "from": "novel_book1", "to": "novel_src1"},
				map[string]any{"id": "e_np1", "from": "novel_src1", "to": "novel_bible1"},
				map[string]any{"id": "e_np2", "from": "novel_src1", "to": "novel_dir1"},
				map[string]any{"id": "e_np3", "from": "novel_bible1", "to": "novel_dir1"},
				map[string]any{"id": "e_np4", "from": "novel_dir1", "to": "novel_video1"},
			},
		},
		{
			ID:   "tpl_xhs_batch_factory",
			Name: "批量内容工厂（身份 → 角色定妆 → 选题 → 轮询图文）",
			Desc: "4 节点批量锁脸流水线：设定博主身份 → IP 角色定妆锁脸保持跨篇人物一致 → AI 批量出选题(.txt) → 统一画风/风格池逐篇出图+配文+组装独立笔记",
			Tier: "core",
			Nodes: []any{
				map[string]any{
					"id": "persona1", "type": "persona", "title": "1. 博主身份", "x": 40, "y": 56,
					"presetId":      "preset_fashion",
					"name":          "穿搭博主 · 显瘦通勤与胶囊衣橱",
					"niche":         "穿搭博主（普通身材修饰、一衣多穿、季节通勤胶囊衣橱）",
					"audience":      "22-35 岁职场女性、梨形/小个子身材、追求高质感与省心搭配的通勤族",
					"tone":          "干货种草",
					"pillars":       "身材扬长避短公式、平价高质感单品对比、早八 5 分钟出门搭配、季节叠穿法则",
					"taboos":        "不制造身材焦虑，不空喊大牌，强调版型/颜色/比例等可复刻细节",
					"ipDescription": "26岁知性温柔通勤女生，齐肩深棕微卷发、淡妆鹅蛋脸，常穿米白针织打底配燕麦色长风衣或西装外套，简约珍珠耳钉",
					"ipRefMode":     "auto",
				},
				map[string]any{
					"id": "ref_ip", "type": "reference", "title": "2. IP 角色定妆（人物一致）", "x": 40, "y": 460,
					"sourceMode":    "generate",
					"portraitRatio": "16:9",
					"portraitView":  "three_view",
					"portraitCount": 1,
					"refMode":       "bundle",
					"refs":          []any{},
					"defaultRole":   "角色长相",
					"defaultNote":   "26岁知性温柔通勤女生，齐肩深棕微卷发、淡妆鹅蛋脸，身穿米白针织打底配燕麦色长风衣，跨篇保持五官、发型与出镜形象一致",
				},
				map[string]any{
					"id": "topics1", "type": "topics", "title": "3. 批量选题清单", "x": 420, "y": 56,
					"defaultImageCount": 6,
					"generateCount":     6,
					"direction":         "",
					"items": []any{
						map[string]any{"id": "tp_demo_1", "topic": "梨形身材秋冬大衣避坑指南：3招显瘦10斤", "angle": "用前后对比与版型细节一眼看懂", "imageCount": 6, "enabled": true, "status": "pending"},
						map[string]any{"id": "tp_demo_2", "topic": "158小个子通勤羽绒服不臃肿叠穿公式", "angle": "腰线比例与配色层次拆解", "imageCount": 5, "enabled": true, "status": "pending"},
						map[string]any{"id": "tp_demo_3", "topic": "早八5分钟出门的极简黑白灰胶囊衣橱", "angle": "5件基础单品搭出一周不重样", "imageCount": 6, "enabled": true, "status": "pending"},
					},
				},
				map[string]any{
					"id": "batch1", "type": "batch_runner", "title": "4. 轮询出图 + 文案工厂", "x": 820, "y": 56,
					"gateMode":      "canary",
					"styleStrategy": "single",
					"style1":        "",
					"layout":        "SC-008",
					"ratio":         "3:4",
					"ipRefMode":     "auto",
					"stylePool":     []string{"FA-002", "FA-013"},
					"onError":       "pause",
					"resolution":    "1k",
					"platform":      "xiaohongshu",
					"tone":          "干货种草",
				},
			},
			Edges: []any{
				map[string]any{"id": "e_b1", "from": "persona1", "to": "topics1"},
				map[string]any{"id": "e_b2", "from": "persona1", "to": "batch1"},
				map[string]any{"id": "e_b3", "from": "topics1", "to": "batch1"},
				map[string]any{"id": "e_b4", "from": "ref_ip", "to": "batch1"},
			},
		},
		{
			ID:   "tpl_single_poster",
			Name: "单张精绘 / 封面海报",
			Desc: "2 节点极简出图：快速生成 1 张公众号封面、活动海报或单张插画，按需再加参考图或角色定妆",
			Tier: "core",
			Nodes: []any{
				map[string]any{
					"id": "params", "type": "parameters", "title": "第1步 · 画面参数", "mode": "cartesian", "x": 36, "y": 52,
					"fieldOrder": []string{"prompt", "style1", "layout", "ratio", "mode"},
					"fields": map[string]any{
						"prompt": []string{"主题：秋日独立书店午后，温暖阳光洒在木桌与手冲咖啡上\n文案：给忙碌周末留一杯慢慢手冲的时间"},
						"style1": []string{"FA-002"},
						"layout": []string{"SC-001"},
						"ratio":  []string{"16:9"},
						"mode":   []string{"graphic-text"},
					},
				},
				map[string]any{"id": "output", "type": "output", "title": "第2步 · 输出成图", "mode": "cartesian", "repeat": 1, "resolution": "1k", "x": 500, "y": 52},
			},
			Edges: []any{
				map[string]any{"id": "e1", "from": "params", "to": "output"},
			},
		},
		{
			ID:   "tpl_xhs_full",
			Name: "单篇图文笔记（配图 + 文案同步出）",
			Desc: "角色独立三视图定妆 × 6 页差异化图型分镜，同步输出 3:4 配图、爆款标题与分段正文",
			Tier: "core",
			Nodes: []any{
				map[string]any{
					"id": "ref_char", "type": "reference", "title": "第1步 · 主角角色定妆", "x": 36, "y": 36,
					"sourceMode":    "generate",
					"portraitRatio": "16:9",
					"portraitView":  "three_view",
					"portraitCount": 1,
					"refMode":       "bundle",
					"refs":          []any{},
					"defaultRole":   "角色长相",
					"defaultNote":   "25岁清爽文艺咖啡师女生，高马尾微卷碎发、自然微笑，身穿浅卡其亚麻围裙配白T恤，6页干货分镜保持同一出镜人物",
				},
				map[string]any{
					"id": "params", "type": "parameters", "title": "第2步 · 6页分镜参数", "mode": "zip", "x": 36, "y": 460,
					"fieldOrder": []string{"prompt", "style1", "layout", "ratio", "mode"},
					"fields": map[string]any{
						"prompt": []string{
							"主题：主角微笑手冲咖啡，分享新手手冲咖啡 5 大翻车避坑指南\n文案：新手手冲咖啡 5 大翻车避坑指南",
							"主题：主角对比深烘与浅中烘咖啡豆，说明浅中烘更不容易苦涩\n文案：1. 别买深烘油豆，浅中烘更清爽",
							"主题：主角展示手摇磨豆机与粉径，对比白砂糖颗粒粗细\n文案：2. 磨豆粗细对照：白砂糖颗粒最稳",
							"主题：主角手持温控壶测水温，强调 90~92℃ 控制\n文案：3. 90~92℃ 水温，开水直冲必发苦",
							"主题：主角演示画圈注水与三段式注水节奏，闷蒸 30 秒看鼓包\n文案：4. 三段式注水，闷蒸 30 秒看鼓包",
							"主题：主角端起清澈手冲咖啡，总结懒人万能 1:15 比例\n文案：5. 懒人万能比例 1:15，一杯清甜不翻车",
						},
						"style1": []string{"FA-002"},
						"layout": []string{"SC-001", "IG-007", "SC-010", "IG-003", "SC-020", "SC-007"},
						"ratio":  []string{"3:4"},
						"mode":   []string{"graphic-text"},
					},
				},
				map[string]any{"id": "output", "type": "output", "title": "第3步 · 批量出套图", "mode": "cartesian", "repeat": 1, "resolution": "1k", "x": 500, "y": 36},
				map[string]any{"id": "copy1", "type": "copy", "title": "小红书文案", "platform": "xiaohongshu", "tone": "干货种草", "requirement": "结合 6 页分镜写出新手秒懂的避坑正文，结尾加一句互动提问", "x": 500, "y": 380},
				map[string]any{"id": "post1", "type": "post", "title": "小红书笔记", "platform": "xiaohongshu", "x": 920, "y": 200},
			},
			Edges: []any{
				map[string]any{"id": "e0_out", "from": "ref_char", "to": "output"},
				map[string]any{"id": "e0_copy", "from": "ref_char", "to": "copy1"},
				map[string]any{"id": "e1", "from": "params", "to": "output"},
				map[string]any{"id": "e2", "from": "params", "to": "copy1"},
				map[string]any{"id": "e3", "from": "output", "to": "post1"},
				map[string]any{"id": "e4", "from": "copy1", "to": "post1"},
			},
		},
		{
			ID:   "tpl_char_scenes",
			Name: "固定角色多场景连载",
			Desc: "独立 16:9 角色三视图定妆 × 4 个连载场景，批量保持 IP 角色一致性（多人可再添加角色定妆节点）",
			Tier: "core",
			Nodes: []any{
				map[string]any{
					"id": "ref_char", "type": "reference", "title": "第1步 · 主角角色定妆", "x": 36, "y": 36,
					"sourceMode":    "generate",
					"portraitRatio": "16:9",
					"portraitView":  "three_view",
					"portraitCount": 1,
					"refMode":       "bundle",
					"refs":          []any{},
					"defaultRole":   "角色长相",
					"defaultNote":   "温柔治愈系短发女生，棕色齐耳短发配米色贝雷帽，身穿焦糖色针织开衫与格子围巾，保持主角五官、发型与核心服饰特征一致",
				},
				map[string]any{
					"id": "params", "type": "parameters", "title": "第2步 · 连载场景参数", "mode": "cartesian", "x": 36, "y": 460,
					"fieldOrder": []string{"prompt", "style1", "layout", "ratio"},
					"fields": map[string]any{
						"prompt": []string{
							"主角清晨在街角咖啡馆窗边手冲咖啡，阳光洒在木桌上",
							"主角午后在公园长椅上看书，微风吹起围巾",
							"主角傍晚骑着复古自行车穿过梧桐树影",
							"主角夜晚在暖黄台灯下画手账，窗外下着小雨",
						},
						"style1": []string{"FA-013"},
						"layout": []string{""},
						"ratio":  []string{"3:4"},
					},
				},
				map[string]any{"id": "output", "type": "output", "title": "第3步 · 批量出套图", "mode": "cartesian", "repeat": 1, "resolution": "1k", "x": 492, "y": 170},
			},
			Edges: []any{
				map[string]any{"id": "e1", "from": "ref_char", "to": "output"},
				map[string]any{"id": "e2", "from": "params", "to": "output"},
			},
		},
		{
			ID:   "tpl_multi_ref_fusion",
			Name: "多图元素融合创作（进阶）",
			Desc: "参考图 A（角色定妆锁脸）+ 参考图 B（构图姿势/服装）自动按图序合并注入，实现多参考图精准融合与人物一致",
			Tier: "advanced",
			Nodes: []any{
				map[string]any{
					"id": "ref_a", "type": "reference", "title": "参考图 A · 主角定妆", "x": 36, "y": 36,
					"sourceMode":    "generate",
					"portraitRatio": "16:9",
					"portraitView":  "three_view",
					"portraitCount": 1,
					"refMode":       "bundle",
					"refs":          []any{},
					"defaultRole":   "角色长相",
					"defaultNote":   "22岁元气文艺女生，深栗色微卷中长发、清澈杏眼，保留人物脸型、神态与发型一致",
				},
				map[string]any{
					"id": "ref_b", "type": "reference", "title": "参考图 B · 姿势/穿搭", "refMode": "variants", "x": 36, "y": 460,
					"refs": []any{}, "defaultRole": "构图姿势", "defaultNote": "参考动作姿态与画面机位，不照搬背景",
				},
				map[string]any{
					"id": "params", "type": "parameters", "mode": "cartesian", "x": 36, "y": 720,
					"fieldOrder": []string{"prompt", "style1", "ratio"},
					"fields": map[string]any{
						"prompt": []string{"主角站在秋日复古书店门前的日常插画，自然温暖光影"},
						"style1": []string{"FA-013"},
						"ratio":  []string{"3:4"},
					},
				},
				map[string]any{"id": "comb", "type": "combine", "mode": "cartesian", "x": 460, "y": 260},
				map[string]any{"id": "output", "type": "output", "mode": "cartesian", "repeat": 1, "resolution": "1k", "x": 800, "y": 260},
			},
			Edges: []any{
				map[string]any{"id": "e1", "from": "ref_a", "to": "comb"},
				map[string]any{"id": "e2", "from": "ref_b", "to": "comb"},
				map[string]any{"id": "e3", "from": "params", "to": "comb"},
				map[string]any{"id": "e4", "from": "comb", "to": "output"},
			},
		},
		{
			ID:   "tpl_style_matrix",
			Name: "多画风横评对比矩阵（同一角色锁脸）",
			Desc: "1 个主角定妆参考图 × 2 个场景 × 3 种画风笛卡尔积横评，保持人物一致的同时快速筛选最佳风格",
			Tier: "core",
			Nodes: []any{
				map[string]any{
					"id": "ref_char", "type": "reference", "title": "第1步 · 主角角色定妆", "x": 36, "y": 36,
					"sourceMode":    "generate",
					"portraitRatio": "16:9",
					"portraitView":  "three_view",
					"portraitCount": 1,
					"refMode":       "bundle",
					"refs":          []any{},
					"defaultRole":   "角色长相",
					"defaultNote":   "温柔元气短发女孩，齐耳棕色短发、清澈杏眼，身穿姜黄色针织毛衣配浅蓝牛仔裤，在不同画风对比下保持同一主角特征",
				},
				map[string]any{
					"id": "params", "type": "parameters", "title": "第2步 · 场景 × 画风矩阵", "mode": "cartesian", "x": 36, "y": 460,
					"fieldOrder": []string{"prompt", "style1", "ratio"},
					"fields": map[string]any{
						"prompt": []string{
							"主角抱着橘猫坐在雨夜街角亮着暖灯的小书店窗边看书",
							"主角周末在公园草地上和橘猫一起晒太阳打盹",
						},
						"style1": []string{"FA-013", "FB-001", "FE-001"},
						"ratio":  []string{"3:4"},
					},
				},
				map[string]any{"id": "output", "type": "output", "title": "第3步 · 多画风横评输出", "mode": "cartesian", "repeat": 1, "resolution": "1k", "x": 492, "y": 170},
			},
			Edges: []any{
				map[string]any{"id": "e0", "from": "ref_char", "to": "output"},
				map[string]any{"id": "e1", "from": "params", "to": "output"},
			},
		},
		{
			ID:   "tpl_sticker_pack",
			Name: "角色表情包一套（1:1）",
			Desc: "先锁定 1 位角色的三视图形象，再批量生成 8 个统一画风的 1:1 日常表情包",
			Tier: "core",
			Nodes: []any{
				map[string]any{
					"id": "ref_char", "type": "reference", "title": "第1步 · 主角角色定妆", "x": 36, "y": 36,
					"sourceMode":    "generate",
					"portraitRatio": "16:9",
					"portraitView":  "three_view",
					"portraitCount": 1,
					"refMode":       "bundle",
					"refs":          []any{},
					"defaultRole":   "角色长相",
					"defaultNote":   "软萌 Q 版圆脸胖橘猫，戴着绿色小工牌与迷你黑框眼镜，圆溜溜大眼睛，呆萌治愈",
				},
				map[string]any{
					"id": "params", "type": "parameters", "title": "第2步 · 8 个表情词", "mode": "zip", "x": 36, "y": 460,
					"fieldOrder": []string{"prompt", "style1", "ratio", "mode"},
					"fields": map[string]any{
						"prompt": []string{
							"主题：主角表情包「开心比心」，纯净浅色背景\n文案：开心比心",
							"主题：主角表情包「加油打气」，纯净浅色背景\n文案：加油打气",
							"主题：主角表情包「谢谢老板」，纯净浅色背景\n文案：谢谢老板",
							"主题：主角表情包「收到没问题」，纯净浅色背景\n文案：收到",
							"主题：主角表情包「害羞捂脸」，纯净浅色背景\n文案：害羞",
							"主题：主角表情包「委屈巴巴」，纯净浅色背景\n文案：委屈",
							"主题：主角表情包「无语扶额」，纯净浅色背景\n文案：无语",
							"主题：主角表情包「摸鱼喝茶」，纯净浅色背景\n文案：摸鱼",
						},
						"style1": []string{"FA-013"},
						"ratio":  []string{"1:1"},
						"mode":   []string{"pure-image"},
					},
				},
				map[string]any{"id": "output", "type": "output", "title": "第3步 · 批量出表情包", "mode": "cartesian", "repeat": 1, "resolution": "1k", "x": 492, "y": 170},
			},
			Edges: []any{
				map[string]any{"id": "e0", "from": "ref_char", "to": "output"},
				map[string]any{"id": "e1", "from": "params", "to": "output"},
			},
		},
		{
			ID:   "tpl_wallpaper_suite",
			Name: "壁纸五件套（1K 试样定稿 → 同图延展五端尺寸 → 多设备样机打包）",
			Desc: "6 节点同图多端壁纸流水线：1K 试样挑出 1 张定稿图（或直接上传原图）→ 严格保持同一张壁纸画面不换主题，仅按 PC 16:9 / 笔记本 3:2 / 平板 4:3 / 手机 9:16 / 手表 4:5 无缝外扩延展 → 0 成本多设备样机首图与精准像素打包",
			Tier: "core",
			Nodes: []any{
				map[string]any{
					"id": "params_draft", "type": "parameters", "title": "1. 壁纸主题与画风", "mode": "cartesian", "x": 36, "y": 52,
					"fieldOrder": []string{"prompt", "style1", "ratio", "mode"},
					"fields": map[string]any{
						"prompt": []string{"秋日午后独立书房窗边，阳光透过半透明纱帘洒在原木书桌与打盹的橘猫身上，窗外是微风轻拂的银杏金叶，纯净无文字的高质感桌面壁纸"},
						"style1": []string{"FA-002"},
						"ratio":  []string{"16:9"},
						"mode":   []string{"pure-image"},
					},
				},
				map[string]any{
					"id": "out_draft", "type": "output", "title": "2. 1K 试样出图", "mode": "cartesian", "repeat": 2, "resolution": "1k", "x": 496, "y": 52,
				},
				map[string]any{
					"id": "ref_master", "type": "reference", "title": "3. 定稿锁定（点选试样或拖入原图）", "x": 876, "y": 52,
					"sourceMode":  "upload",
					"refMode":     "bundle",
					"refs":        []any{},
					"defaultRole": "垫图重绘",
					"defaultNote": "【严禁换主题！严格保持同一张壁纸画面】完整保留参考定稿图的同一场景、同一主体、同一构图元素、笔触与光影细节；绝不更换主题或重画新物件，仅按目标屏幕比例对边缘背景做自然无缝外扩延展（outpainting）与安全区微调，禁止变形拉伸，严禁出现设备边框、文字或水印",
				},
				map[string]any{
					"id": "params_suite", "type": "parameters", "title": "4. 五端同图尺寸适配模板", "mode": "zip", "x": 876, "y": 560,
					"fieldOrder": []string{"prompt", "style1", "ratio", "mode", "fileName"},
					"fields": map[string]any{
						"prompt": []string{
							"严格保持参考定稿图的同一张壁纸画面、同一核心主体与场景细节（严禁更换主题或重画新场景），仅按「台式宽屏（16:9）」比例做左右边缘自然无缝外扩延展，画面舒展平衡，纯画面无设备边框与文字",
							"严格保持参考定稿图的同一张壁纸画面、同一核心主体与场景细节（严禁更换主题或重画新场景），仅按「笔记本（3:2）」比例做边缘无缝延展，底部略留清爽 Dock 呼吸空间，纯画面无设备边框与文字",
							"严格保持参考定稿图的同一张壁纸画面、同一核心主体与场景细节（严禁更换主题或重画新场景），仅按「平板 Pad（4:3）」比例做上下边缘自然延展，核心主体居中偏下，纯画面无设备边框与文字",
							"严格保持参考定稿图的同一张壁纸画面、同一核心主体与场景细节（严禁更换主题或重画新场景），仅按「手机（9:16）」竖屏比例向上下自然无缝延展背景，顶部 22% 留出干净背景给锁屏时钟，主体位于中下部，纯画面无设备边框与文字",
							"严格保持参考定稿图的同一张壁纸画面、同一核心主体与场景细节（严禁更换主题或重画新场景），仅按「手表（4:5）」比例取景重构并聚焦核心视觉主体，边缘干净低干扰，纯画面无设备边框与文字",
						},
						"style1":   []string{"FA-002"},
						"ratio":    []string{"16:9", "3:2", "4:3", "9:16", "4:5"},
						"mode":     []string{"pure-image"},
						"fileName": []string{"01_PC_Desktop_16x9", "02_Laptop_3x2", "03_Pad_4x3", "04_Phone_9x16", "05_Watch_4x5"},
					},
				},
				map[string]any{
					"id": "out_suite", "type": "output", "title": "5. 五端同图高清批量出图", "mode": "cartesian", "repeat": 1, "resolution": "2k", "x": 1336, "y": 180,
				},
				map[string]any{
					"id": "mockup1", "type": "device_mockup", "title": "6. 多设备样机首图与像素打包", "packPreset": "classic", "resolutionTier": "2k", "aspect": "4:3", "backdrop": "auto", "x": 1716, "y": 180,
				},
			},
			Edges: []any{
				map[string]any{"id": "e_ws1", "from": "params_draft", "to": "out_draft"},
				map[string]any{"id": "e_ws2", "from": "out_draft", "to": "ref_master"},
				map[string]any{"id": "e_ws3", "from": "ref_master", "to": "out_suite"},
				map[string]any{"id": "e_ws4", "from": "params_suite", "to": "out_suite"},
				map[string]any{"id": "e_ws5", "from": "out_suite", "to": "mockup1"},
				map[string]any{"id": "e_ws6", "from": "ref_master", "to": "mockup1"},
			},
		},
		{
			ID:   "tpl_image_fission",
			Name: "图片裂变（1 张源图 → 自定方向裂变多张同主题新图）",
			Desc: "4 节点图片裂变流水线：上传 1 张源图（或接上游出图）→ 用 AI 裂变规划器指定四季/视角/新场景/光影或自定义裂变方向 → 批量生成多张同风格同主题的新画面，可自由衔接壁纸五件套或小红书笔记",
			Tier: "core",
			Nodes: []any{
				map[string]any{
					"id": "ref_source", "type": "reference", "title": "1. 源图输入（上传或接上游出图）", "x": 36, "y": 56,
					"sourceMode":  "upload",
					"refMode":     "bundle",
					"refs":        []any{},
					"defaultRole": "画风参考",
					"defaultNote": "保留源图的画风、笔触、主色调与核心视觉基因，按裂变指令创作同主题但不同画面内容的新衍生图",
				},
				map[string]any{
					"id": "fission_plan", "type": "custom_node", "title": "2. 裂变方向规划器", "icon": "🧬",
					"description": "按你指定的裂变方向与保持度，将 1 张源图拆解为多条同主题但画面各异的衍生分镜",
					"runtime":     "ai_text",
					"outputKind":  "parameters",
					"x":           456, "y": 56,
					"fields": []map[string]any{
						{"key": "direction", "label": "裂变方向", "kind": "select", "options": []string{"四季/时辰变换", "景别/视角变换", "同系新场景延展", "光影/情绪变体", "电商多场景卖点", "自定义方向"}, "value": "四季/时辰变换"},
						{"key": "customRule", "label": "自定义裂变指令（可选）", "kind": "textarea", "placeholder": "例如：把这只橘猫裂变成春夏秋冬四个季节的不同画面，或周一到周五的日常", "value": ""},
						{"key": "count", "label": "裂变张数", "kind": "number", "value": 4},
						{"key": "preserveLevel", "label": "原图元素保持度", "kind": "select", "options": []string{"仅借画风与主色", "保持主角换新场景", "保持构图换光影季节"}, "value": "保持主角换新场景"},
					},
					"promptTemplate": "请根据用户选择的裂变方向（{{direction}}）、自定义裂变指令（{{customRule}}）以及原图元素保持度（{{preserveLevel}}），基于源图或上游主题（{{input}}），生成 {{count}} 条彼此画面内容明确不同、但保持同一画风与主题基因的衍生生图提示词。每条 45~85 字，具体描述新时间/新地点/新视角/新光影与可见细节，绝不重复。",
				},
				map[string]any{
					"id": "params_fission", "type": "parameters", "title": "3. 裂变分镜参数", "mode": "zip", "x": 876, "y": 56,
					"fieldOrder": []string{"prompt", "style1", "ratio", "mode"},
					"fields": map[string]any{
						"prompt": []string{
							"沿用源图画风、主色调与核心主题基因，裂变变体 1（春日清晨柔光）：细雨初霁的清新晨雾与嫩绿枝叶衬托主体，舒展构图，纯净无文字",
							"沿用源图画风、主色调与核心主题基因，裂变变体 2（盛夏午后晴空）：通透阳光与斑驳树影增强画面活力，丰富环境细节，纯净无文字",
							"沿用源图画风、主色调与核心主题基因，裂变变体 3（金秋黄昏暖阳）：落日长影与温暖枫叶色调营造治愈故事感，纯净无文字",
							"沿用源图画风、主色调与核心主题基因，裂变变体 4（冬夜静谧微光）：轻雪与温暖室内灯火交织出静谧氛围，纯净无文字",
						},
						"style1": []string{"FA-002"},
						"ratio":  []string{"16:9"},
						"mode":   []string{"pure-image"},
					},
				},
				map[string]any{
					"id": "out_fission", "type": "output", "title": "4. 批量裂变出图", "mode": "cartesian", "repeat": 1, "resolution": "2k", "x": 1316, "y": 56,
				},
			},
			Edges: []any{
				map[string]any{"id": "e_fs1", "from": "ref_source", "to": "fission_plan"},
				map[string]any{"id": "e_fs2", "from": "fission_plan", "to": "params_fission"},
				map[string]any{"id": "e_fs3", "from": "params_fission", "to": "out_fission"},
				map[string]any{"id": "e_fs4", "from": "ref_source", "to": "out_fission"},
			},
		},
	}
}

func (s *Server) docList(w http.ResponseWriter, r *http.Request) (any, error) {
	kind := r.PathValue("kind")
	if kind == "canvas" && !strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("scope")), "all") {
		activeDir, isDefault, _, fallbackFrom := s.resolveActiveCanvasProject()
		docs, err := s.listScopedCanvasDocs(activeDir, isDefault)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"items":        docs,
			"projectDir":   activeDir,
			"isDefault":    isDefault,
			"fallbackFrom": fallbackFrom,
		}, nil
	}
	docs, err := s.DB.ListDocs(kind, false)
	if err != nil {
		return nil, err
	}
	if kind == "template" {
		return map[string]any{"items": docs, "builtin": builtinTemplates()}, nil
	}
	return map[string]any{"items": docs}, nil
}

func (s *Server) docGet(w http.ResponseWriter, r *http.Request) (any, error) {
	kind, id := r.PathValue("kind"), r.PathValue("id")
	if kind == "template" {
		for _, t := range builtinTemplates() {
			if t.ID == id {
				b, _ := json.Marshal(t)
				return map[string]any{"doc": store.Doc{Kind: "template", ID: t.ID, Name: t.Name, Data: b}}, nil
			}
		}
	}
	doc, err := s.DB.GetDoc(kind, id)
	if err != nil {
		return nil, err
	}
	return map[string]any{"doc": doc}, nil
}

func (s *Server) docPut(w http.ResponseWriter, r *http.Request) (any, error) {
	kind, id := r.PathValue("kind"), r.PathValue("id")
	if id == "" || id == "new" {
		id = jobs.NewID(kind)
	}
	var body struct {
		Name string          `json:"name"`
		Data json.RawMessage `json:"data"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	doc := store.Doc{Kind: kind, ID: id, Name: body.Name, Data: body.Data, Dirty: true}
	var oldDocPtr *store.Doc
	if old, err := s.DB.GetDoc(kind, id); err == nil {
		doc.CreatedAt = old.CreatedAt
		doc.RemoteID = old.RemoteID
		doc.RemoteRev = old.RemoteRev
		oldCopy := old
		oldDocPtr = &oldCopy
	}
	var canvasProjDir, canvasOutRel string
	if kind == "canvas" {
		canvasProjDir, _, canvasOutRel = s.prepareCanvasDocForSave(&doc, oldDocPtr)
	}
	if err := s.DB.PutDoc(&doc); err != nil {
		return nil, err
	}
	if kind == "canvas" && canvasProjDir != "" && canvasOutRel != "" {
		_ = writeCanvasDiskManifest(canvasProjDir, doc, canvasOutRel)
	}
	return map[string]any{"doc": doc}, nil
}

func (s *Server) docDelete(w http.ResponseWriter, r *http.Request) (any, error) {
	kind, id := r.PathValue("kind"), r.PathValue("id")
	if doc, err := s.DB.GetDoc(kind, id); err == nil {
		if kind == "canvas" {
			s.removeCanvasDiskManifest(doc)
		}
		if doc.RemoteID != "" {
			doc.Deleted = true
			doc.Dirty = true
			_ = s.DB.PutDoc(&doc)
		} else {
			_ = s.DB.DeleteDocHard(kind, id)
		}
	} else {
		_ = s.DB.DeleteDocHard(kind, id)
	}
	return okv, nil
}

func (s *Server) canvasSync(w http.ResponseWriter, r *http.Request) (any, error) {
	if !s.Site.LoggedIn() {
		return nil, bad("请先登录账号再同步画布")
	}
	var body struct {
		ID string `json:"id"`
	}
	_ = decode(r, &body)

	// Push local dirty canvases first, then pull remote summary/details.
	docs, _ := s.DB.ListDocs("canvas", false)
	var conflicts []map[string]any
	pushed := 0
	for _, d := range docs {
		if body.ID != "" && d.ID != body.ID {
			continue
		}
		if !d.Dirty && d.RemoteID != "" {
			continue
		}
		payload := map[string]any{
			"id":       d.RemoteID,
			"title":    firstStr(d.Name, "未命名画布"),
			"graph":    d.Data,
			"revision": d.RemoteRev,
		}
		endpoint := "/api/studio/canvases"
		if d.RemoteID != "" {
			endpoint += "/" + url.PathEscape(d.RemoteID)
		}
		raw, err := s.Site.Send(r.Context(), "POST", endpoint, payload)
		if err != nil {
			if strings.Contains(err.Error(), "409") {
				conflicts = append(conflicts, map[string]any{"id": d.ID, "name": d.Name, "error": err.Error()})
				continue
			}
			return map[string]any{"ok": false, "pushed": pushed, "error": err.Error(), "conflicts": conflicts}, nil
		}
		var resp struct {
			Canvas struct {
				ID       string `json:"id"`
				Revision int    `json:"revision"`
			} `json:"canvas"`
			ID       string `json:"id"`
			Revision int    `json:"revision"`
		}
		if json.Unmarshal(raw, &resp) == nil {
			rid := firstStr(resp.Canvas.ID, resp.ID, d.ID)
			rev := resp.Canvas.Revision
			if rev == 0 {
				rev = resp.Revision
			}
			d.RemoteID = rid
			d.RemoteRev = rev
			d.Dirty = false
			_ = s.DB.PutDoc(&d)
			pushed++
		}
	}
	remoteRaw, err := s.Site.Get(r.Context(), "/api/studio/canvases")
	if err != nil {
		return map[string]any{"ok": true, "pushed": pushed, "conflicts": conflicts, "pullError": err.Error()}, nil
	}
	return map[string]any{"ok": true, "pushed": pushed, "conflicts": conflicts, "remote": remoteRaw}, nil
}

type canvasAutoTitleRequest struct {
	Kind            string   `json:"kind"` // novel_promo | xhs_batch | combo
	CurrentName     string   `json:"currentName"`
	NovelTitle      string   `json:"novelTitle"`
	SliceLabel      string   `json:"sliceLabel"`
	Genre           string   `json:"genre"`
	WorldSummary    string   `json:"worldSummary"`
	Characters      []string `json:"characters"`
	PersonaName     string   `json:"personaName"`
	PersonaNiche    string   `json:"personaNiche"`
	Topics          []string `json:"topics"`
	Themes          []string `json:"themes"`
	CopyRequirement string   `json:"copyRequirement"`
	ExistingNames   []string `json:"existingNames"`
	ModelRef        string   `json:"modelRef"`
}

func sanitizeCanvasShortTitle(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if idx := strings.IndexAny(s, "\r\n"); idx >= 0 {
		s = strings.TrimSpace(s[:idx])
	}
	for _, pfx := range []string{"缩略名：", "缩略名:", "画布名称：", "画布名称:", "名称：", "名称:", "标题：", "标题:"} {
		s = strings.TrimSpace(strings.TrimPrefix(s, pfx))
	}
	s = strings.NewReplacer("《", "", "》", "", "「", "", "」", "", "『", "", "』", "").Replace(s)
	s = strings.Trim(s, " \t\"'`【】[]（）()。.!！?？,;，；:")
	s = strings.Join(strings.Fields(s), " ")
	runes := []rune(s)
	if len(runes) > 18 {
		s = strings.TrimRight(string(runes[:18]), "·-—_，、：: ")
	}
	return strings.TrimSpace(s)
}

// canvasAutoTitle generates a content-anchored concise Chinese title (e.g.
// "凡人修仙传·七玄门得瓶", "柯基喂养避坑6篇") via the configured text LLM.
// If the AI is unreachable or fails, it falls back cleanly to keeping the
// canvas's existing/old name (source: "old_name") (#316, #319).
func (s *Server) canvasAutoTitle(w http.ResponseWriter, r *http.Request) (any, error) {
	var req canvasAutoTitleRequest
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	oldName := firstStr(strings.TrimSpace(req.CurrentName), "未命名画布")

	var summary strings.Builder
	if req.Kind != "" {
		summary.WriteString("工作流类型：" + req.Kind + "\n")
	}
	if s := sanitizeCanvasShortTitle(req.NovelTitle); s != "" {
		summary.WriteString("小说书名：" + firstNRunes(s, 36) + "\n")
	}
	if s := strings.TrimSpace(req.SliceLabel); s != "" {
		summary.WriteString("当前选段范围：" + firstNRunes(s, 48) + "\n")
	}
	if s := strings.TrimSpace(req.Genre); s != "" {
		summary.WriteString("题材：" + firstNRunes(s, 24) + "\n")
	}
	if s := strings.TrimSpace(req.WorldSummary); s != "" {
		summary.WriteString("世界观：" + firstNRunes(s, 80) + "\n")
	}
	if len(req.Characters) > 0 {
		limit := min(len(req.Characters), 5)
		summary.WriteString("核心角色：" + strings.Join(req.Characters[:limit], "、") + "\n")
	}
	if s := strings.TrimSpace(firstStr(req.PersonaNiche, req.PersonaName)); s != "" {
		summary.WriteString("博主定位：" + firstNRunes(s, 60) + "\n")
	}
	if len(req.Topics) > 0 {
		limit := min(len(req.Topics), 5)
		trimmed := make([]string, 0, limit)
		for _, tp := range req.Topics[:limit] {
			if t := firstNRunes(strings.TrimSpace(tp), 40); t != "" {
				trimmed = append(trimmed, t)
			}
		}
		if len(trimmed) > 0 {
			summary.WriteString("选题/分集：" + strings.Join(trimmed, "；") + "\n")
		}
	}
	if len(req.Themes) > 0 {
		limit := min(len(req.Themes), 5)
		trimmed := make([]string, 0, limit)
		for _, th := range req.Themes[:limit] {
			if t := firstNRunes(strings.TrimSpace(th), 48); t != "" {
				trimmed = append(trimmed, t)
			}
		}
		if len(trimmed) > 0 {
			summary.WriteString("画面主题：" + strings.Join(trimmed, "；") + "\n")
		}
	}
	if s := strings.TrimSpace(req.CopyRequirement); s != "" {
		summary.WriteString("文案需求：" + firstNRunes(s, 60) + "\n")
	}
	if len(req.ExistingNames) > 0 {
		limit := min(len(req.ExistingNames), 12)
		var uniq []string
		for _, en := range req.ExistingNames[:limit] {
			if clean := strings.TrimSpace(en); clean != "" {
				uniq = append(uniq, clean)
			}
		}
		if len(uniq) > 0 {
			summary.WriteString("已有其他画布名称（请避免重名，突出本次内容差异）：" + strings.Join(uniq, "、") + "\n")
		}
	}

	if strings.TrimSpace(summary.String()) == "" {
		return map[string]any{"title": oldName, "source": "old_name", "usedFallback": true}, nil
	}

	sysPrompt := `你是创作工作台的画布命名助手。请根据画布实际执行的内容，起一个高辨识度、方便在历史列表中一眼区分的中文短名称。
硬性要求：
1. 必须紧扣实际内容命名，长度控制在 6~15 个汉字以内：
   - 若为小说推文，优先保留完整核心书名 + 本段核心情节/看点（例如：凡人修仙传·韩立出山、凡人修仙传·掌天瓶催熟、烬雪断簪录·雪夜密诏）。
   - 若为小红书批量/组合出图，提炼具体赛道 + 核心主题（例如：柯基喂养避坑指南、手冲咖啡新手对比、职场效率工具合集）。
2. 绝对不要与「已有其他画布名称」重名；若书名或赛道相同，用本次具体剧情/选题加以区分。
3. 禁止使用书名号、引号、括号、句号或换行；不要出现「画布」「工作流」「未命名」「批量内容工厂」等模板泛词。
严格只输出一个 JSON 对象：{"title":"画布短名"}`

	aiCtx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()

	chatRes, err := s.executeHostChatWithJSONFallback(aiCtx, hostChatRequest{
		ModelRef:   strings.TrimSpace(req.ModelRef),
		Scene:      "canvas",
		Capability: "text",
		System:     sysPrompt,
		Messages:   []providers.ChatMessage{{Role: "user", Content: fmt.Sprintf("请为以下已执行画布起一个区分度高的短名：\n%s", summary.String())}},
		JSONMode:   true,
	})
	if err != nil {
		return map[string]any{"title": oldName, "source": "old_name", "usedFallback": true}, nil
	}

	raw := strings.TrimSpace(asString(chatRes["text"]))
	var parsed struct {
		Title string `json:"title"`
		Name  string `json:"name"`
	}
	title := ""
	if cand := stripJSONCandidate(raw); cand != "" && json.Unmarshal([]byte(cand), &parsed) == nil {
		title = sanitizeCanvasShortTitle(firstStr(parsed.Title, parsed.Name))
	}
	if title == "" {
		title = sanitizeCanvasShortTitle(raw)
	}
	if len([]rune(title)) < 2 {
		return map[string]any{"title": oldName, "source": "old_name", "usedFallback": true}, nil
	}
	return map[string]any{
		"title":  title,
		"source": "ai",
		"model":  chatRes["model"],
	}, nil
}
