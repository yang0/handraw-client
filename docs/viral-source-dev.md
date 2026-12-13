# 爆款信源扩展开发指南（Viral Source Protocol v1）

手绘风桌面端的 **「🔥 爆款」** 栏目采用完全开放的本地信源扩展架构。无需改动一行客户端核心代码，你只需在 `<应用数据目录>/viral-sources/<你的信源ID>/manifest.json` 放置一份声明文件（或打包为 ZIP 导入 / 托管到 GitHub 或 Gitee 的 Format 1 市场索引），即可把任意热榜、行业热点站、静态爆款包、30 天多平台深挖脚本或外部采集工具接入「爆款」工作台。

---

## 1. 统一条目契约（`handraw.viral.item.v1`）

无论使用哪种驱动，最终都会标准化为以下结构，客户端自动提供展示、去重、搜索、一键收入本地爆款库、AI 爆款基因拆解与转入「文章 / 生图 / 灵感复刻」：

```json
{
  "canonicalKey": "yt:dQw4w9WgXcQ",
  "platform": "xiaohongshu | wechat_article | wechat_gallery | x_article | douyin | wechat_channels | youtube | rss | web | other",
  "contentType": "note | article | gallery | video | topic | account",
  "title": "标题（必填）",
  "summary": "简介 / 爆点摘要",
  "sourceUrl": "https://...",
  "authorName": "作者或博主名",
  "authorHandle": "@handle",
  "coverUrl": "https://...",
  "publishedAt": "2026-12-12T08:00:00Z",
  "category": "AI工具",
  "tags": ["标题公式", "高互动"],
  "metrics": {
    "views": 120000,
    "likes": 8500,
    "collects": 4200,
    "comments": 310,
    "shares": 1600,
    "heat": 980000,
    "rank": 1,
    "durationSec": 185,
    "imageCount": 6
  }
}
```

---

## 2. 五种通用驱动（Drivers）

### 2.1 `rss`：RSS 2.0 / Atom 1.0 / JSON Feed（零代码）
适合订阅行业热点站、官方博客、Substack、YouTube 频道 RSS 等。

```json
{
  "schema": "handraw.viral.source.v1",
  "id": "my-ai-feeds",
  "name": "我的海外 AI 官博",
  "description": "跟踪一手官方博客与精选行业 RSS",
  "driver": "rss",
  "mode": "feed",
  "enabled": true,
  "cacheMinutes": 30,
  "config": {
    "direct": false,
    "limit": 60,
    "feeds": [
      { "name": "OpenAI", "url": "https://openai.com/news/rss.xml", "category": "AI官方" },
      { "name": "Simon Willison", "url": "https://simonwillison.net/atom/everything/", "category": "开发者" }
    ]
  }
}
```

---

### 2.2 `http-json`：声明式 HTTP JSON 映射（零代码）
适合公开热榜接口或自建行业热点站的 JSON API。支持点路径（`a.b.0.c`）、模板插值（`{{word}}`、`{{url:word}}`、`{{input.query}}`、`{{secret.API_KEY}}`）、`direct: true`（国内源直连不走代理）与中文万/亿数字自动解析。

```json
{
  "schema": "handraw.viral.source.v1",
  "id": "demo-hot-board",
  "name": "自定义平台热榜",
  "driver": "http-json",
  "mode": "feed",
  "enabled": true,
  "cacheMinutes": 15,
  "config": {
    "url": "https://example.com/api/hot",
    "method": "GET",
    "headers": { "Referer": "https://example.com/" },
    "direct": true,
    "itemsPath": "data.list",
    "briefPath": "data.brief",
    "defaults": { "platform": "web", "contentType": "topic", "category": "热榜" },
    "mapping": {
      "id": "id",
      "title": "【热榜】{{word}}",
      "summary": "desc",
      "sourceUrl": "https://example.com/search?q={{url:word}}",
      "coverUrl": "cover.0",
      "authorName": "author.name",
      "metrics.heat": "hot_value",
      "metrics.likes": "stat.like"
    }
  }
}
```

---

### 2.3 `pack`：静态爆款 / 对标数据包（零依赖）
适合托管自己的爆款标题库、对标账号库或行业选题库（支持本地 JSON 或 Gitee/GitHub 双镜像同步，也支持用 `mapping` 适配非标准 JSON 数组）。

```json
{
  "schema": "handraw.viral.source.v1",
  "id": "my-bench-pack",
  "name": "我的赛道对标库",
  "driver": "pack",
  "mode": "catalog",
  "enabled": true,
  "config": {
    "dataFile": "items.json",
    "remoteUrl": "https://raw.githubusercontent.com/<you>/<repo>/main/items.json",
    "mirrors": {
      "gitee": "https://gitee.com/<you>/<repo>/raw/main/items.json"
    },
    "defaults": { "platform": "wechat_article", "contentType": "article" }
  }
}
```

---

### 2.4 `command`：本地脚本 / CLI / 深度调研适配器（适配 `last30days` 等项目）
适合需要运行 Python / Node / Go 脚本、耗时较长（30~180 秒）、多参数搜索且同时产出「综合研报 + 高互动来源列表」的扩展。

```json
{
  "schema": "handraw.viral.source.v1",
  "id": "my-30d-research",
  "name": "30天话题深挖",
  "description": "按关键词检索近30天全网高互动讨论并生成中文简报",
  "driver": "command",
  "mode": "search",
  "enabled": true,
  "timeoutSeconds": 180,
  "requires": { "binary": "python3", "minVersion": "3.12" },
  "inputs": [
    { "key": "query", "label": "研究话题", "type": "text", "placeholder": "例如：AI Agent 变现", "required": true },
    { "key": "days", "label": "时间范围(天)", "type": "select", "options": ["7", "14", "30"], "default": "30" },
    { "key": "sources", "label": "平台", "type": "multiselect", "options": ["reddit", "x", "youtube", "juejin", "v2ex"], "default": ["reddit", "youtube", "juejin"] }
  ],
  "settings": [
    { "key": "X_BEARER_TOKEN", "title": "可选 X Token", "type": "secret", "required": false }
  ],
  "postProcess": {
    "generateBrief": true,
    "promptHint": "按中文自媒体视角总结核心共识、争议观点、高频金句与3个爆款切入角度"
  },
  "config": {
    "command": ["python3", "adapter.py", "--query", "{{input.query}}", "--days", "{{input.days}}", "--sources", "{{input.sources}}"],
    "cwd": "."
  }
}
```

#### 脚本输入/输出规范
- **stdout**：打印标准 JSON（`handraw.viral.feed.v1`）：
  ```json
  {
    "schema": "handraw.viral.feed.v1",
    "brief": "## 可选：Markdown 综合研报（留空且开启 postProcess.generateBrief 时，由手绘风内置大模型自动生成）",
    "items": [
      { "title": "高赞讨论标题", "platform": "youtube", "sourceUrl": "https://...", "metrics": { "views": 120000, "likes": 4500 } }
    ]
  }
  ```
- **stderr**：按行输出实时进度（普通文本或 JSON `{"type":"progress","percent":45,"message":"正在检索 YouTube..."}`），客户端将实时渲染进度状态。
- **密钥与安全**：
  - `type: "secret"` 配置由客户端存入系统凭据库（Windows 凭据管理器 / macOS 钥匙串），仅在运行时通过进程环境变量注入，绝不写入 `manifest.json` 或日志。
  - 参数严格通过 `exec.Command` 参数数组传递（不经过 Shell），防止命令注入。
  - 首次启用或修改 `command` 数组后，必须在 UI 中由用户显式点击「核对并授权启用」方可运行。

---

### 2.5 `push`：外部推送接入点（Webhook / 脚本 / Agent Skill / MCP）
任何本机脚本或外部工作流均可直接向手绘风本地服务推送爆款数据：

```bash
curl -X POST http://127.0.0.1:18520/api/viral/sources/my-webhook/push \
  -H "Content-Type: application/json" \
  -H "X-Handraw-Clip-Token: <设置页中的灵感捕手配对Token>" \
  -d '{
    "saveToVault": true,
    "items": [
      {
        "platform": "wechat_channels",
        "contentType": "video",
        "title": "某爆款视频号案例",
        "authorName": "博主名",
        "metrics": { "likes": 12500, "shares": 4300 }
      }
    ]
  }'
```

---

## 3. Format 1 远程扩展市场索引（`index.json`）

可将你自己适配的多个信源托管在 GitHub / Gitee 仓库中，生成一份 `index.json` 供「扩展信源 → 订阅扩展市场索引」一键安装：

```json
{
  "format": 1,
  "kind": "viral-sources",
  "title": { "zh": "我的爆款信源集合" },
  "sources": [
    {
      "id": "my-ai-feeds",
      "version": "1.0.0",
      "name": "我的海外 AI 官博",
      "description": "一手官方 AI RSS 订阅",
      "driver": "rss",
      "mode": "feed",
      "source": {
        "type": "manifest",
        "url": "https://raw.githubusercontent.com/<you>/<repo>/main/sources/my-ai-feeds/manifest.json",
        "mirrors": {
          "gitee": "https://gitee.com/<you>/<repo>/raw/main/sources/my-ai-feeds/manifest.json"
        }
      }
    }
  ]
}
```
