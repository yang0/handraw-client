package viral

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

const (
	OfficialMarketID        = "official-viral-sources"
	OfficialMarketGitHubURL = "https://raw.githubusercontent.com/yang0/handraw-viral-sources/main/index.json"
	OfficialMarketRepoURL   = "https://github.com/yang0/handraw-viral-sources"
	presetsSeedMarkerFile   = ".presets-seeded-v1"
)

// DefaultOfficialMarket returns the built-in official Format 1 viral source market.
func DefaultOfficialMarket() MarketSource {
	return MarketSource{
		ID:      OfficialMarketID,
		Name:    "手绘风官方爆款信源库",
		URL:     OfficialMarketGitHubURL,
		Enabled: true,
	}
}

// BuiltinPresetManifests returns verified, zero-dependency, keyless preset sources
// mirrored from yang0/handraw-viral-sources so installation works cleanly even
// when raw.githubusercontent.com is unreachable without a proxy.
func BuiltinPresetManifests() map[string]SourceManifest {
	rawBase := "https://raw.githubusercontent.com/yang0/handraw-viral-sources/main/sources/"
	return map[string]SourceManifest{
		"bilibili-popular": {
			Schema:       SchemaSource,
			ID:           "bilibili-popular",
			Name:         "B站热门视频",
			Description:  "实时拉取 B 站热门视频，含高清封面、时长与播放/点赞/收藏/评论数据",
			Author:       "handraw",
			License:      "MIT",
			Homepage:     OfficialMarketRepoURL,
			Driver:       DriverHTTPJSON,
			Mode:         ModeFeed,
			Enabled:      true,
			CacheMinutes: 15,
			Config: json.RawMessage(`{
				"url": "https://api.bilibili.com/x/web-interface/popular?ps=30&pn=1",
				"method": "GET",
				"headers": {"Referer": "https://www.bilibili.com/"},
				"direct": true,
				"itemsPath": "data.list",
				"defaults": {"platform": "web", "contentType": "video", "tags": ["B站热门"]},
				"mapping": {
					"id": "bvid",
					"title": "title",
					"summary": "desc",
					"sourceUrl": "https://www.bilibili.com/video/{{bvid}}",
					"coverUrl": "pic",
					"authorName": "owner.name",
					"category": "tname",
					"publishedAt": "pubdate",
					"metrics.views": "stat.view",
					"metrics.likes": "stat.like",
					"metrics.collects": "stat.favorite",
					"metrics.comments": "stat.reply",
					"metrics.shares": "stat.share",
					"metrics.durationSec": "duration"
				}
			}`),
		},
		"douyin-hot": {
			Schema:       SchemaSource,
			ID:           "douyin-hot",
			Name:         "抖音实时热榜",
			Description:  "实时拉取抖音热点词、热度值与封面，一键直达抖音搜索",
			Author:       "handraw",
			License:      "MIT",
			Homepage:     OfficialMarketRepoURL,
			Driver:       DriverHTTPJSON,
			Mode:         ModeFeed,
			Enabled:      true,
			CacheMinutes: 15,
			Config: json.RawMessage(`{
				"url": "https://www.douyin.com/aweme/v1/web/hot/search/list/?device_platform=webapp&aid=6383&channel=channel_pc_web",
				"method": "GET",
				"headers": {"Referer": "https://www.douyin.com/"},
				"direct": true,
				"itemsPath": "data.word_list",
				"defaults": {"platform": "douyin", "contentType": "topic", "category": "抖音热榜", "tags": ["抖音热榜"]},
				"mapping": {
					"id": "sentence_id",
					"title": "word",
					"sourceUrl": "https://www.douyin.com/search/{{url:word}}",
					"coverUrl": "word_cover.url_list.0",
					"publishedAt": "event_time",
					"metrics.heat": "hot_value",
					"metrics.rank": "position"
				}
			}`),
		},
		"zhihu-hot": {
			Schema:       SchemaSource,
			ID:           "zhihu-hot",
			Name:         "知乎热榜",
			Description:  "实时拉取知乎高讨论问题、热度与回答数，适合挖掘情绪痛点与深度选题",
			Author:       "handraw",
			License:      "MIT",
			Homepage:     OfficialMarketRepoURL,
			Driver:       DriverHTTPJSON,
			Mode:         ModeFeed,
			Enabled:      true,
			CacheMinutes: 15,
			Config: json.RawMessage(`{
				"url": "https://api.zhihu.com/topstory/hot-lists/total?limit=30",
				"method": "GET",
				"direct": true,
				"itemsPath": "data",
				"defaults": {"platform": "web", "contentType": "topic", "category": "知乎热榜", "tags": ["知乎热榜"]},
				"mapping": {
					"id": "target.id",
					"title": "target.title",
					"summary": "target.excerpt",
					"sourceUrl": "https://www.zhihu.com/question/{{target.id}}",
					"coverUrl": "children.0.thumbnail",
					"publishedAt": "target.created",
					"metrics.heat": "detail_text",
					"metrics.comments": "target.answer_count",
					"metrics.collects": "target.follower_count"
				}
			}`),
		},
		"hn-search": {
			Schema:       SchemaSource,
			ID:           "hn-search",
			Name:         "Hacker News 话题深挖",
			Description:  "免 Key 按关键词检索海外科技与 AI 高赞讨论（实时搜索型扩展示范）",
			Author:       "handraw",
			License:      "MIT",
			Homepage:     OfficialMarketRepoURL,
			Driver:       DriverHTTPJSON,
			Mode:         ModeSearch,
			Enabled:      true,
			CacheMinutes: 10,
			Inputs: []InputField{
				{
					Key:         "query",
					Label:       "关键词",
					Type:        "text",
					Placeholder: "输入英文/技术词，如 AI Agent、Claude、Cursor、MCP",
					Default:     "AI Agent",
					Required:    true,
				},
			},
			Config: json.RawMessage(`{
				"url": "https://hn.algolia.com/api/v1/search?query={{input.query}}&tags=story&hitsPerPage=24",
				"method": "GET",
				"itemsPath": "hits",
				"defaults": {"platform": "web", "contentType": "article", "category": "Hacker News", "tags": ["海外科技", "HN"]},
				"mapping": {
					"id": "objectID",
					"title": "title",
					"sourceUrl": "url",
					"authorName": "author",
					"publishedAt": "created_at",
					"metrics.likes": "points",
					"metrics.comments": "num_comments"
				}
			}`),
		},
		"juejin-hot": {
			Schema:       SchemaSource,
			ID:           "juejin-hot",
			Name:         "掘金热门文章",
			Description:  "中文开发者与 AI 实战热门文章榜，含浏览、点赞与收藏数据",
			Author:       "handraw",
			License:      "MIT",
			Homepage:     OfficialMarketRepoURL,
			Driver:       DriverHTTPJSON,
			Mode:         ModeFeed,
			Enabled:      true,
			CacheMinutes: 20,
			Config: json.RawMessage(`{
				"url": "https://api.juejin.cn/content_api/v1/content/article_rank?category_id=1&type=hot",
				"method": "GET",
				"direct": true,
				"itemsPath": "data",
				"defaults": {"platform": "web", "contentType": "article", "category": "技术文章", "tags": ["掘金热门"]},
				"mapping": {
					"id": "content.content_id",
					"title": "content.title",
					"summary": "content.brief",
					"sourceUrl": "https://juejin.cn/post/{{content.content_id}}",
					"authorName": "author.name",
					"metrics.views": "content_counter.view",
					"metrics.likes": "content_counter.like",
					"metrics.collects": "content_counter.collect",
					"metrics.comments": "content_counter.comment_count",
					"metrics.heat": "content_counter.hot_rank"
				}
			}`),
		},
		"ai-official-rss": {
			Schema:       SchemaSource,
			ID:           "ai-official-rss",
			Name:         "海外一手 AI 官博 RSS",
			Description:  "聚合 Hugging Face、GitHub AI 与 Simon Willison 官方博客",
			Author:       "handraw",
			License:      "MIT",
			Homepage:     OfficialMarketRepoURL,
			Driver:       DriverRSS,
			Mode:         ModeFeed,
			Enabled:      true,
			CacheMinutes: 30,
			Config: json.RawMessage(`{
				"limit": 45,
				"feeds": [
					{"name": "Hugging Face Blog", "url": "https://huggingface.co/blog/feed.xml", "category": "AI官方", "tags": ["HuggingFace"]},
					{"name": "Simon Willison", "url": "https://simonwillison.net/atom/everything/", "category": "AI开发者", "tags": ["独立观察"]},
					{"name": "GitHub Blog · AI", "url": "https://github.blog/ai-and-ml/feed/", "category": "AI官方", "tags": ["GitHub"]}
				]
			}`),
		},
		"viral-hooks-pack": {
			Schema:       SchemaSource,
			ID:           "viral-hooks-pack",
			Name:         "爆款标题与结构公式示范包",
			Description:  "12 套高频跨平台爆款选题与标题结构模板（静态 Pack 扩展示范）",
			Author:       "handraw",
			License:      "MIT",
			Homepage:     OfficialMarketRepoURL,
			Driver:       DriverPack,
			Mode:         ModeCatalog,
			Enabled:      true,
			Config: json.RawMessage(`{
				"dataFile": "items.json",
				"remoteUrl": "` + rawBase + `viral-hooks-pack/items.json",
				"defaults": {"platform": "web", "contentType": "topic", "category": "标题公式"}
			}`),
		},
	}
}

// BuiltinOfficialCatalog returns MarketEntry metadata for the 7 official sources
// as an instant offline fallback when GitHub Raw is unreachable.
func BuiltinOfficialCatalog() []MarketEntry {
	order := []string{
		"bilibili-popular",
		"douyin-hot",
		"zhihu-hot",
		"hn-search",
		"juejin-hot",
		"ai-official-rss",
		"viral-hooks-pack",
	}
	presets := BuiltinPresetManifests()
	out := make([]MarketEntry, 0, len(order))
	for _, id := range order {
		m, ok := presets[id]
		if !ok {
			continue
		}
		out = append(out, MarketEntry{
			ID:          m.ID,
			Version:     "1.0.0",
			Name:        m.Name,
			Description: m.Description,
			Author:      m.Author,
			License:     m.License,
			Homepage:    m.Homepage,
			Driver:      m.Driver,
			Mode:        m.Mode,
			Source: MarketEntrySource{
				Type: "manifest",
				URL:  "https://raw.githubusercontent.com/yang0/handraw-viral-sources/main/sources/" + m.ID + "/manifest.json",
			},
		})
	}
	return out
}

// BuiltinViralHooksItems returns the 12 curated cross-platform viral hook templates
// embedded for offline installation of the viral-hooks-pack demo source.
func BuiltinViralHooksItems() []byte {
	return []byte(`[
  {"id":"hook-01","platform":"xiaohongshu","contentType":"note","title":"反常识踩坑体：别再 [主流错误做法] 了！我实测 [N天/N个] 才发现真正管用的是这 3 步","summary":"结构：封面大字反差结论 → 第2页展示踩坑对比图 → 第3-5页给出可抄作业的3步清单 → 尾页引导评论领取模板。适用小红书干货与工具测评。","category":"小红书图文","tags":["反常识","高收藏","对比图"]},
  {"id":"hook-02","platform":"wechat_article","contentType":"article","title":"深度复盘体：花 [具体成本/时间] 拆解了 [N个头部案例]，我总结出一套普通人也能复用的 [方法名]","summary":"结构：先亮真实数据与样本量建立信任 → 拆解3个核心规律（每条配真实案例）→ 给出可落地的自检清单。适合公众号长文与知识博主。","category":"公众号长文","tags":["深度复盘","样本背书","高转发"]},
  {"id":"hook-03","platform":"x_article","contentType":"article","title":"一手实测清单体：刚把 [新发布工具/模型] 用满 48 小时，这 7 个真实变化比发布会更重要","summary":"结构：开门见山给结论（哪些是真突破、哪些是噱头）→ 每条配真实录屏/对比图 → 结尾给不同人群的迁移建议。极易在 X 获得高书签率。","category":"X 长文","tags":["一手实测","高书签","AI工具"]},
  {"id":"hook-04","platform":"wechat_gallery","contentType":"gallery","title":"极简金句卡片体：普通人靠 [某能力] 拉开差距，本质就看这 6 张图","summary":"结构：统一暖纸手绘/极简排版卡片，每页 1 句核心观点 + 1 张图解示意，适合公众号贴图（小绿书）与小红书信息图。","category":"公众号贴图","tags":["信息图","小绿书","手绘卡片"]},
  {"id":"hook-05","platform":"youtube","contentType":"video","title":"极端对比挑战体：I Tested [方案A] vs [方案B] for 30 Days — Here Is What Actually Happened","summary":"结构：前15秒抛出悬念结果画面 → 清晰定义评判维度 → 分阶段记录转折点 → 结尾给出一张决策矩阵图。","category":"YouTube 视频","tags":["实测对比","高完播","视觉钩子"]},
  {"id":"hook-06","platform":"douyin","contentType":"video","title":"前3秒情绪反转体：为什么同样是 [常见动作]，有人月入 [X] 有人却白忙活？","summary":"结构：前3秒抛利益反差 → 15秒讲透底层误区 → 30秒给一个立刻能试的小技巧 → 结尾留讨论问题拉高评论率。","category":"抖音短视频","tags":["前3秒钩子","强反差","口播脚本"]},
  {"id":"hook-07","platform":"wechat_channels","contentType":"video","title":"圈层共鸣转发体：过了 30 岁才明白，真正决定 [职场/副业/家庭] 上限的不是努力，而是这 1 件事","summary":"结构：精准点出目标人群的隐秘焦虑 → 用生活化故事代替说教 → 给出温暖且可执行的破局视角，触发微信熟人转发。","category":"微信视频号","tags":["熟人转发","情绪共鸣","口播"]},
  {"id":"hook-08","platform":"xiaohongshu","contentType":"note","title":"保姆级工作流图解：1 张图讲清楚我如何用 [工具组合] 把 [耗时任务] 压缩到 10 分钟","summary":"结构：封面放前后耗时对比（3小时 → 10分钟）+ 清晰流程图 → 内页按步骤逐屏截图与标注 → 尾页放参数汇总。","category":"小红书图文","tags":["工作流","效率提速","流程图"]},
  {"id":"hook-09","platform":"wechat_article","contentType":"article","title":"趋势预判体：当所有人都在卷 [旧赛道] 时，这 3 个不起眼的细分机会正在悄悄爆发","summary":"结构：用真实数据证伪红海焦虑 → 逐一拆解3个正在起势的新信号与小团队案例 → 给出入场门槛与避坑指南。","category":"公众号长文","tags":["趋势洞察","商业分析","高在看"]},
  {"id":"hook-10","platform":"xiaohongshu","contentType":"note","title":"清单合集体：私藏了 1 年的 [N个免费/开源神器]，每一个都能替你省下几百块订阅费","summary":"结构：按使用场景分组（写作/生图/整理/效率），每个工具只讲“解决什么痛点 + 一张实拍效果图”。","category":"小红书图文","tags":["资源合集","高收藏比","工具推荐"]},
  {"id":"hook-11","platform":"x_article","contentType":"article","title":"开源项目拆解体：我读完了 [热门开源项目] 的全部源码，这 4 个架构设计比功能本身更值得抄","summary":"结构：提炼核心架构图 → 讲清为什么这样设计 → 总结可复用到个人项目的实战清单。","category":"X 长文","tags":["架构拆解","硬核干货","开源"]},
  {"id":"hook-12","platform":"wechat_article","contentType":"article","title":"事前验尸/避坑复盘体：做了 [某项目] 半年踩完所有坑，如果重来一次我绝不做的 5 件事","summary":"结构：真诚复盘失败教训 → 每条坑给“当时怎么想的 vs 真实后果 vs 正确解法”三段式。","category":"公众号长文","tags":["真诚复盘","避坑清单","高完读"]}
]`)
}

// EnsureDefaultSources seeds 4 keyless, zero-dependency starter sources once
// on first launch so "信源发现" works immediately out of the box.
func (r *Registry) EnsureDefaultSources(dir string) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	marker := filepath.Join(dir, presetsSeedMarkerFile)
	if _, err := os.Stat(marker); err == nil {
		return
	}
	presets := BuiltinPresetManifests()
	starters := []string{"bilibili-popular", "douyin-hot", "zhihu-hot", "hn-search"}
	for _, id := range starters {
		if _, err := r.Load(dir, id); err == nil {
			continue
		}
		if m, ok := presets[id]; ok {
			m.InstalledAt = time.Now().UTC().Format(time.RFC3339)
			_ = r.Save(dir, &m)
		}
	}
	_ = os.WriteFile(marker, []byte("ok\n"), 0o600)
}

// InstallBuiltinPreset installs a built-in official preset offline (used as
// fallback when remote GitHub download fails or for instant install).
func (r *Registry) InstallBuiltinPreset(dir, id string) (*SourceManifest, bool, error) {
	presets := BuiltinPresetManifests()
	m, ok := presets[id]
	if !ok {
		return nil, false, nil
	}
	m.InstalledAt = time.Now().UTC().Format(time.RFC3339)
	if err := r.Save(dir, &m); err != nil {
		return nil, true, err
	}
	if id == "viral-hooks-pack" {
		_ = os.WriteFile(filepath.Join(dir, id, "items.json"), BuiltinViralHooksItems(), 0o600)
	}
	return &m, true, nil
}
