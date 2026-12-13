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

// BuiltinPresetManifests returns 21 live-verified, real, keyless first-party
// preset sources mirrored from yang0/handraw-viral-sources.
func BuiltinPresetManifests() map[string]SourceManifest {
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
			Description:  "实时拉取知乎高讨论问题、热度与回答数，挖掘深度选题与情绪痛点",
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
		"weibo-hot": {
			Schema:       SchemaSource,
			ID:           "weibo-hot",
			Name:         "微博热搜",
			Description:  "实时拉取微博热搜榜、实时热度与新/热标识，一键直达话题页",
			Author:       "handraw",
			License:      "MIT",
			Homepage:     OfficialMarketRepoURL,
			Driver:       DriverHTTPJSON,
			Mode:         ModeFeed,
			Enabled:      true,
			CacheMinutes: 10,
			Config: json.RawMessage(`{
				"url": "https://weibo.com/ajax/side/hotSearch",
				"method": "GET",
				"headers": {"Referer": "https://weibo.com/"},
				"direct": true,
				"itemsPath": "data.realtime",
				"defaults": {"platform": "web", "contentType": "topic", "category": "微博热搜", "tags": ["微博热搜"]},
				"mapping": {
					"id": "word",
					"title": "word",
					"summary": "note",
					"sourceUrl": "https://s.weibo.com/weibo?q=%23{{url:word}}%23",
					"metrics.heat": "num",
					"metrics.rank": "realpos"
				}
			}`),
		},
		"baidu-hot": {
			Schema:       SchemaSource,
			ID:           "baidu-hot",
			Name:         "百度实时热搜",
			Description:  "全网大众实时焦点榜单，快速捕捉社会与民生热点事件",
			Author:       "handraw",
			License:      "MIT",
			Homepage:     OfficialMarketRepoURL,
			Driver:       DriverHTTPJSON,
			Mode:         ModeFeed,
			Enabled:      true,
			CacheMinutes: 15,
			Config: json.RawMessage(`{
				"url": "https://top.baidu.com/api/board?platform=wise&tab=realtime",
				"method": "GET",
				"direct": true,
				"itemsPath": "data.cards.0.content.0.content",
				"defaults": {"platform": "web", "contentType": "topic", "category": "百度热搜", "tags": ["百度热搜"]},
				"mapping": {
					"id": "word",
					"title": "word",
					"summary": "desc",
					"sourceUrl": "url",
					"coverUrl": "img",
					"metrics.heat": "hotScore",
					"metrics.rank": "index"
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
		"cn-tech-rss": {
			Schema:       SchemaSource,
			ID:           "cn-tech-rss",
			Name:         "中文科技与商业 RSS",
			Description:  "聚合量子位、少数派、IT之家、爱范儿与阮一峰博客，一手中文科技与效率选题",
			Author:       "handraw",
			License:      "MIT",
			Homepage:     OfficialMarketRepoURL,
			Driver:       DriverRSS,
			Mode:         ModeFeed,
			Enabled:      true,
			CacheMinutes: 20,
			Config: json.RawMessage(`{
				"direct": true,
				"limit": 60,
				"feeds": [
					{"name": "量子位", "url": "https://www.qbitai.com/feed", "category": "AI 前沿", "tags": ["量子位"]},
					{"name": "少数派", "url": "https://sspai.com/feed", "category": "效率工具", "tags": ["少数派"]},
					{"name": "IT之家", "url": "https://www.ithome.com/rss/", "category": "科技快讯", "tags": ["IT之家"]},
					{"name": "爱范儿", "url": "https://www.ifanr.com/feed", "category": "数码商业", "tags": ["爱范儿"]},
					{"name": "阮一峰博客", "url": "https://www.ruanyifeng.com/blog/atom.xml", "category": "科技周刊", "tags": ["阮一峰"]}
				]
			}`),
		},
		"hn-search": {
			Schema:       SchemaSource,
			ID:           "hn-search",
			Name:         "Hacker News 话题深挖",
			Description:  "免 Key 按关键词实时检索海外科技与 AI 高赞讨论（带分数与评论数）",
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
		"github-trending": {
			Schema:       SchemaSource,
			ID:           "github-trending",
			Name:         "GitHub 每日趋势榜",
			Description:  "GitHub 官方每日 Trending 开源项目榜单，实时追踪全球爆火 AI 与开源仓库",
			Author:       "handraw",
			License:      "MIT",
			Homepage:     OfficialMarketRepoURL,
			Driver:       DriverRSS,
			Mode:         ModeFeed,
			Enabled:      true,
			CacheMinutes: 30,
			Config: json.RawMessage(`{
				"limit": 30,
				"feeds": [
					{"name": "GitHub Trending", "url": "https://mshibanami.github.io/GitHubTrendingRSS/daily/all.xml", "category": "GitHub 趋势", "tags": ["GitHub", "Trending"]}
				]
			}`),
		},
		"devto-top": {
			Schema:       SchemaSource,
			ID:           "devto-top",
			Name:         "DEV.to 本周热门文章",
			Description:  "过去 7 天海外高互动技术与 AI 实战文章，含封面、点赞与评论数",
			Author:       "handraw",
			License:      "MIT",
			Homepage:     OfficialMarketRepoURL,
			Driver:       DriverHTTPJSON,
			Mode:         ModeFeed,
			Enabled:      true,
			CacheMinutes: 30,
			Config: json.RawMessage(`{
				"url": "https://dev.to/api/articles?top=7&per_page=25",
				"method": "GET",
				"itemsPath": "",
				"defaults": {"platform": "web", "contentType": "article", "category": "海外技术", "tags": ["DEV.to"]},
				"mapping": {
					"id": "id",
					"title": "title",
					"summary": "description",
					"sourceUrl": "url",
					"coverUrl": "social_image",
					"authorName": "user.name",
					"publishedAt": "published_at",
					"metrics.likes": "public_reactions_count",
					"metrics.comments": "comments_count"
				}
			}`),
		},
		"ai-official-rss": {
			Schema:       SchemaSource,
			ID:           "ai-official-rss",
			Name:         "海外一手 AI 官博 RSS",
			Description:  "直连 OpenAI、Google DeepMind、Hugging Face、GitHub AI 与 Simon Willison 官方源",
			Author:       "handraw",
			License:      "MIT",
			Homepage:     OfficialMarketRepoURL,
			Driver:       DriverRSS,
			Mode:         ModeFeed,
			Enabled:      true,
			CacheMinutes: 30,
			Config: json.RawMessage(`{
				"limit": 60,
				"feeds": [
					{"name": "OpenAI News", "url": "https://openai.com/news/rss.xml", "category": "OpenAI", "tags": ["OpenAI"]},
					{"name": "Google DeepMind", "url": "https://deepmind.google/blog/rss.xml", "category": "DeepMind", "tags": ["DeepMind"]},
					{"name": "Hugging Face", "url": "https://huggingface.co/blog/feed.xml", "category": "HuggingFace", "tags": ["开源模型"]},
					{"name": "Simon Willison", "url": "https://simonwillison.net/atom/everything/", "category": "独立观察", "tags": ["AI开发者"]},
					{"name": "GitHub AI", "url": "https://github.blog/ai-and-ml/feed/", "category": "GitHub", "tags": ["GitHub"]}
				]
			}`),
		},
		"ai-media-rss": {
			Schema:       SchemaSource,
			ID:           "ai-media-rss",
			Name:         "海外 AI 媒体与新品榜",
			Description:  "聚合 The Verge AI、TechCrunch AI 与 Product Hunt 每日爆款新产品",
			Author:       "handraw",
			License:      "MIT",
			Homepage:     OfficialMarketRepoURL,
			Driver:       DriverRSS,
			Mode:         ModeFeed,
			Enabled:      true,
			CacheMinutes: 30,
			Config: json.RawMessage(`{
				"limit": 50,
				"feeds": [
					{"name": "Product Hunt", "url": "https://www.producthunt.com/feed", "category": "新品榜", "tags": ["ProductHunt"]},
					{"name": "The Verge AI", "url": "https://www.theverge.com/rss/ai-artificial-intelligence/index.xml", "category": "海外媒体", "tags": ["TheVerge"]},
					{"name": "TechCrunch AI", "url": "https://techcrunch.com/category/artificial-intelligence/feed/", "category": "海外媒体", "tags": ["TechCrunch"]}
				]
			}`),
		},
		"huxiu-hot": {
			Schema:       SchemaSource,
			ID:           "huxiu-hot",
			Name:         "虎嗅热榜",
			Description:  "商业、科技与消费深度热文榜，含封面、作者、摘要与收藏评论数（经 uapis 热榜聚合）",
			Author:       "handraw",
			License:      "MIT",
			Homepage:     OfficialMarketRepoURL,
			Driver:       DriverHTTPJSON,
			Mode:         ModeFeed,
			Enabled:      true,
			CacheMinutes: 20,
			Config: json.RawMessage(`{
				"url": "https://uapis.cn/api/v1/misc/hotboard?type=huxiu",
				"method": "GET",
				"direct": true,
				"itemsPath": "list",
				"defaults": {"platform": "web", "contentType": "article", "category": "商业深度", "tags": ["虎嗅热榜"]},
				"mapping": {
					"id": "extra.id",
					"title": "title",
					"summary": "extra.summary",
					"sourceUrl": "url",
					"coverUrl": "extra.cover",
					"authorName": "extra.author",
					"metrics.rank": "index",
					"metrics.collects": "extra.favorite_num",
					"metrics.comments": "extra.comment_num"
				}
			}`),
		},
		"toutiao-hot": {
			Schema:       SchemaSource,
			ID:           "toutiao-hot",
			Name:         "今日头条热榜",
			Description:  "全网大众实时焦点与社会民生热点榜，含实时热度值（经 uapis 热榜聚合）",
			Author:       "handraw",
			License:      "MIT",
			Homepage:     OfficialMarketRepoURL,
			Driver:       DriverHTTPJSON,
			Mode:         ModeFeed,
			Enabled:      true,
			CacheMinutes: 15,
			Config: json.RawMessage(`{
				"url": "https://uapis.cn/api/v1/misc/hotboard?type=toutiao",
				"method": "GET",
				"direct": true,
				"itemsPath": "list",
				"defaults": {"platform": "web", "contentType": "topic", "category": "今日头条", "tags": ["今日头条"]},
				"mapping": {
					"id": "url",
					"title": "title",
					"sourceUrl": "url",
					"metrics.rank": "index",
					"metrics.heat": "extra.info.0"
				}
			}`),
		},
		"thepaper-hot": {
			Schema:       SchemaSource,
			ID:           "thepaper-hot",
			Name:         "澎湃新闻热榜",
			Description:  "时政、财经与社会深度热点新闻榜（经 uapis 热榜聚合）",
			Author:       "handraw",
			License:      "MIT",
			Homepage:     OfficialMarketRepoURL,
			Driver:       DriverHTTPJSON,
			Mode:         ModeFeed,
			Enabled:      true,
			CacheMinutes: 20,
			Config: json.RawMessage(`{
				"url": "https://uapis.cn/api/v1/misc/hotboard?type=thepaper",
				"method": "GET",
				"direct": true,
				"itemsPath": "list",
				"defaults": {"platform": "web", "contentType": "article", "category": "深度新闻", "tags": ["澎湃新闻"]},
				"mapping": {
					"id": "extra.cont_id",
					"title": "title",
					"sourceUrl": "url",
					"coverUrl": "extra.pic",
					"metrics.rank": "index"
				}
			}`),
		},
		"36kr-hot": {
			Schema:       SchemaSource,
			ID:           "36kr-hot",
			Name:         "36氪热门快讯",
			Description:  "实时创投、商业与 AI 行业热门快讯榜（经 uapis 热榜聚合）",
			Author:       "handraw",
			License:      "MIT",
			Homepage:     OfficialMarketRepoURL,
			Driver:       DriverHTTPJSON,
			Mode:         ModeFeed,
			Enabled:      true,
			CacheMinutes: 20,
			Config: json.RawMessage(`{
				"url": "https://uapis.cn/api/v1/misc/hotboard?type=36kr",
				"method": "GET",
				"direct": true,
				"itemsPath": "list",
				"defaults": {"platform": "web", "contentType": "article", "category": "商业快讯", "tags": ["36氪"]},
				"mapping": {
					"id": "url",
					"title": "title",
					"sourceUrl": "url",
					"metrics.rank": "index"
				}
			}`),
		},
		"v2ex-hot": {
			Schema:       SchemaSource,
			ID:           "v2ex-hot",
			Name:         "V2EX 热门讨论",
			Description:  "中文开发者与极客社区实时热议话题榜（经 uapis 热榜聚合）",
			Author:       "handraw",
			License:      "MIT",
			Homepage:     OfficialMarketRepoURL,
			Driver:       DriverHTTPJSON,
			Mode:         ModeFeed,
			Enabled:      true,
			CacheMinutes: 20,
			Config: json.RawMessage(`{
				"url": "https://uapis.cn/api/v1/misc/hotboard?type=v2ex",
				"method": "GET",
				"direct": true,
				"itemsPath": "list",
				"defaults": {"platform": "web", "contentType": "topic", "category": "开发者社区", "tags": ["V2EX"]},
				"mapping": {
					"id": "extra.id",
					"title": "title",
					"sourceUrl": "url",
					"authorName": "extra.author",
					"metrics.rank": "index"
				}
			}`),
		},
		"hellogithub-hot": {
			Schema:       SchemaSource,
			ID:           "hellogithub-hot",
			Name:         "HelloGitHub 中文开源榜",
			Description:  "纯中文精选开源项目热榜，自带中文简介与星标热度，免翻译直看宝藏工具（经 uapis 热榜聚合）",
			Author:       "handraw",
			License:      "MIT",
			Homepage:     OfficialMarketRepoURL,
			Driver:       DriverHTTPJSON,
			Mode:         ModeFeed,
			Enabled:      true,
			CacheMinutes: 30,
			Config: json.RawMessage(`{
				"url": "https://uapis.cn/api/v1/misc/hotboard?type=hellogithub",
				"method": "GET",
				"direct": true,
				"itemsPath": "list",
				"defaults": {"platform": "web", "contentType": "article", "category": "中文开源", "tags": ["HelloGitHub", "开源"]},
				"mapping": {
					"id": "extra.full_name",
					"title": "{{title}}（{{extra.full_name}}）",
					"summary": "extra.summary",
					"sourceUrl": "url",
					"authorName": "extra.author",
					"metrics.rank": "index",
					"metrics.heat": "hot_value"
				}
			}`),
		},
		"weread-hot": {
			Schema:       SchemaSource,
			ID:           "weread-hot",
			Name:         "微信读书飙升榜",
			Description:  "微信读书热门飙升好书榜，含书封、作者与在读人数，适合书单与知识干货选题（经 uapis 热榜聚合）",
			Author:       "handraw",
			License:      "MIT",
			Homepage:     OfficialMarketRepoURL,
			Driver:       DriverHTTPJSON,
			Mode:         ModeFeed,
			Enabled:      true,
			CacheMinutes: 30,
			Config: json.RawMessage(`{
				"url": "https://uapis.cn/api/v1/misc/hotboard?type=weread",
				"method": "GET",
				"direct": true,
				"itemsPath": "list",
				"defaults": {"platform": "web", "contentType": "topic", "category": "读书书单", "tags": ["微信读书"]},
				"mapping": {
					"id": "title",
					"title": "title",
					"summary": "{{hot_value}}",
					"sourceUrl": "https://weread.qq.com/web/search/books?keyword={{url:title}}",
					"coverUrl": "extra.cover",
					"authorName": "extra.author",
					"metrics.rank": "index",
					"metrics.views": "extra.reading_count"
				}
			}`),
		},
		"douban-movie-hot": {
			Schema:       SchemaSource,
			ID:           "douban-movie-hot",
			Name:         "豆瓣电影热榜",
			Description:  "热门口碑影视与院线新片榜，含电影海报、豆瓣评分与演职员简介（经 uapis 热榜聚合）",
			Author:       "handraw",
			License:      "MIT",
			Homepage:     OfficialMarketRepoURL,
			Driver:       DriverHTTPJSON,
			Mode:         ModeFeed,
			Enabled:      true,
			CacheMinutes: 30,
			Config: json.RawMessage(`{
				"url": "https://uapis.cn/api/v1/misc/hotboard?type=douban-movie",
				"method": "GET",
				"direct": true,
				"itemsPath": "list",
				"defaults": {"platform": "web", "contentType": "topic", "category": "影视口碑", "tags": ["豆瓣电影"]},
				"mapping": {
					"id": "url",
					"title": "{{title}}（豆瓣 {{hot_value}}）",
					"summary": "extra.info",
					"sourceUrl": "url",
					"coverUrl": "extra.poster",
					"metrics.rank": "index"
				}
			}`),
		},
		"hupu-hot": {
			Schema:       SchemaSource,
			ID:           "hupu-hot",
			Name:         "虎扑步行街热榜",
			Description:  "体育、数码与生活高热度话题讨论榜，含实时热度值（经 uapis 热榜聚合）",
			Author:       "handraw",
			License:      "MIT",
			Homepage:     OfficialMarketRepoURL,
			Driver:       DriverHTTPJSON,
			Mode:         ModeFeed,
			Enabled:      true,
			CacheMinutes: 20,
			Config: json.RawMessage(`{
				"url": "https://uapis.cn/api/v1/misc/hotboard?type=hupu",
				"method": "GET",
				"direct": true,
				"itemsPath": "list",
				"defaults": {"platform": "web", "contentType": "topic", "category": "社区热议", "tags": ["虎扑"]},
				"mapping": {
					"id": "title",
					"title": "title",
					"sourceUrl": "url",
					"metrics.rank": "index",
					"metrics.heat": "hot_value"
				}
			}`),
		},
	}
}

// BuiltinOfficialCatalog returns MarketEntry metadata for all 21 verified real sources
// as an instant offline fallback when GitHub Raw is unreachable.
func BuiltinOfficialCatalog() []MarketEntry {
	order := []string{
		"bilibili-popular",
		"douyin-hot",
		"zhihu-hot",
		"weibo-hot",
		"baidu-hot",
		"toutiao-hot",
		"juejin-hot",
		"huxiu-hot",
		"36kr-hot",
		"thepaper-hot",
		"v2ex-hot",
		"hellogithub-hot",
		"weread-hot",
		"douban-movie-hot",
		"hupu-hot",
		"cn-tech-rss",
		"hn-search",
		"github-trending",
		"devto-top",
		"ai-official-rss",
		"ai-media-rss",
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

// EnsureDefaultSources seeds 5 real, keyless starter sources once on first
// launch so "信源扩展库" is immediately rich and useful out of the box.
func (r *Registry) EnsureDefaultSources(dir string) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	marker := filepath.Join(dir, presetsSeedMarkerFile)
	if _, err := os.Stat(marker); err == nil {
		return
	}
	presets := BuiltinPresetManifests()
	starters := []string{"bilibili-popular", "douyin-hot", "zhihu-hot", "cn-tech-rss", "hn-search"}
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
// fallback when remote GitHub download fails).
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
	return &m, true, nil
}
