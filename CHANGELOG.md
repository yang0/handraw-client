# Changelog

All notable changes to `handraw-client` are documented in this file.

## v0.6.39 (2026-12-05)

### Features
- **Article AI Typesetting, Custom Skills, Live Theme Skinning & WeChat Layout Picker (#308)**: adds `POST /api/article/typeset` (`design` / `html` / `markdown` / `extract_skill` modes), moves the AI Typesetting Assistant into the right-hand collapsible/resizable drawer matching edit mode, supports custom local typesetting Skills and persistent prompt history, enables live theme skinning and color/typography tuning on AI-generated HTML via semantic tokens (`{{ACCENT}}`, `{{BG}}`, etc.), adds 1-click `💾 保存此风格（下次复用）` style distillation, preserves scroll position when tweaking bottom controls, and adds a WeChat layout/theme picker with live preview inside the publish modal.
- **Unified Default Image Model Migration to `site:gpt-image-2.6` (#309)**: upgrades the default image model to `site:gpt-image-2.6` across Create, Series, Article, Canvas, Chat, and Quick Shot, with a one-time automatic migration for legacy empty or `site:gpt-image-2.5` settings, session drafts, and chat histories while preserving custom BYOK providers and future manual switches.
- **Canvas XHS Batch Storyboard Studio & Editor Upgrades (#304, #306, #307)**: unifies the storyboard theme with a cover marker and full-screen review studio, adds a pause/non-stop storyboard review toggle and spacious long-copy editor, and randomizes the initial free art style on fresh canvases.
- **Remember Desktop Main Window Bounds (#301)**: saves and restores the main window's last size, position, and maximized state across restarts.
- **Multi-Platform Publisher Improvements (#296, #297, #298, #299, #300, #302)**: defaults Community/WeChat/X with remembered selection, loads live Handraw forum boards, runs X Articles cover/inline image uploads in a real `x.com/compose/articles` tab with PNG compression and duplicate-marker / leftover-dialog cleanup, fixes WeChat auth false positives and 10+ image ordering, hides raw Markdown image syntax in live preview, and arbitrates extension version/profile over WebSocket hello.

### Performance & Fixes
- **Faster Desktop Site Image Generation (#305)**: introduces two-stage fast preview + background full-res `?original=1` sync, SHA-256 cached `/api/studio/uploads` reference deduplication, and stale-while-revalidate `StudioConfig` / site spec caching.
- **Multi-Ref Gallery Role Binding & Prompt Fidelity (#303)**: binds multi-reference gallery roles by index, neutralizes pose cues and style bias guards, enriches ref-picker gallery `RefMeta`, cleans `FB-028` subject leakage traits, and records full resolved `PromptZh`.

## v0.6.38 (2026-12-04)

### Fixes
- **Content-Matched Auto Style Recommendation in Create View (#295)**: replaces hardcoded `FA-002` fallback and locked-style replacement in `POST /api/studio/chat-plan` with full-catalog content-matched style selection (combining Chinese bigram overlap, cross-group affinity rules, gender/fashion bias filtering for non-fashion topics, and deterministic diversity); upgrades `buildChatPlanMessages` to supply up to 48 cross-group (`FA..FZ`) styles with concise traits instead of only the first 40 `FA-*` styles; and stops `create.js` from auto-locking AI-recommended styles onto the left panel (adding a 1-click `✨ 推荐：<画风> · 锁定` pill instead so subsequent new topics continue getting fresh recommendations).

## v0.6.37 (2026-12-04)

### Features
- **Live Plugin Market Install Progress, Gitee Mirror Fallback, Stall Guard & Cancel (#293)**: hardens Git plugin installs against credential prompts and silent 10-minute hangs (`http.lowSpeedLimit=1024`, `http.lowSpeedTime=25`, `credential.helper=`, `GCM_INTERACTIVE=never`), adds a 35-second idle stall guard for HTTP archives, prefers domestic `gitee.com/yang02010/<repo>.git` mirrors for official `yang0` repos with instant fallback to GitHub, adds `GET /api/plugins/market/installs` and `POST /api/plugins/market/install/cancel` with live SSE `plugin_install` progress, and renders real-time stage/percent/elapsed bars and `✕ 取消` buttons on market cards and detail modals.
- **Approximate Repository & Package Size Before Install (#294)**: supports optional `sizeBytes` in DSH Format 1 `index.json` and non-blocking 6-hour cached probing of GitHub repo size and npm tarball/unpacked size (streamed via SSE `plugin_market_sizes`), displaying compact size badges on market cards (highlighting `>= 50 MB` repos) and detailed estimates in plugin detail modals.
- **Automatic Desktop Shortcut on First Run & Updates (#292)**: creates/refreshes the desktop shortcut cleanly on first launch and after in-app updates.

### Fixes
- **Article Auto-Save on Debounce, File/Tab Switch & App Navigation (#291)**: ensures article edits auto-save reliably on debounced typing and before switching files, tabs, or navigating away.

## v0.6.36 (2026-12-03)

### Features
- **Unselected-by-default Article Art Style with Automatic Content-Based Recommendation (#290)**: leaves `style` unselected (`✨ 自动推荐 · 按文章内容匹配`) on new/unconfigured articles instead of pre-selecting the first free style (`FB-027`); injects the available catalog into `POST /api/article/plan`, adds `POST /api/article/recommend-styles`, filters out locked styles and gender/fashion-biased styles for non-fashion articles, and automatically picks and applies the best content-matched style when planning or generating without a manually chosen style.
- **Delete Local & Site Generation History Across Works, Create, and Canvas (#287)**: adds quick 2-click card delete and multi-select `☑ 批量删除` (`POST /api/works/batch-delete`) in `作品中心 → 本地作品库`, delete buttons in `创作页 → 最近创作` and `画布 → 出图历史与结果`, SSE `run` deletion broadcasts, and single/clear-all delete controls in `作品中心 → 网站生图历史` (`DELETE /api/site/history/{id}` / `DELETE /api/site/history`, paired with `handraw-web#744`).

### Fixes
- **Sanitize Style Gender/Clothing Subject Leakage & Forbid Traditional Chinese in Simplified Chinese Articles (#289)**: strips concrete gender/garment-silhouette phrases (such as `FB-027`'s `典雅复古的礼帽长裙剪影` and female portrait clauses) from style traits during `prompt.Resolve` while preserving pure visual language, appends a targeted subject-fidelity guard for gender/fashion-biased styles, and explicitly forbids Traditional/variant Chinese characters in Simplified Chinese article covers and inline illustrations (preserving Traditional Chinese for Traditional Chinese articles).

### Performance & Release
- **Faster Client-Side Image Generation Pipeline (#288)**: switches `makeThumb` and `encodeSiteRefDataURL` from `CatmullRom` to `BiLinear` (~5–6× faster scaling), replaces fixed 3s site task polling with adaptive fast polling (`1.0s → 1.25s → 1.5s → 2.0s → 2.5s`), and pre-warms `/api/studio/config` asynchronously for signed-in users.
- **Optional Windows Authenticode Signing Hook (#286)**: adds optional Windows Authenticode signing hook and signing guide to the release workflow.

## v0.6.35 (2026-12-03)

### Features
- **Multi-platform Draft Publisher & Embedded Browser Extension (#279, #283, #284, #285)**: adds the built-in `handraw-publisher` Chrome/Edge MV3 extension (`extensions/handraw-publisher/`), local WebSocket broker (`/api/publisher/*`), 1-click direct Handraw Community publishing via native `.hw-intext-media` HTML (no extension required), draft-only sync for WeChat Official Account / X Articles / X Posts (Article view) and Xiaohongshu / X Posts (Notes & Canvas Batch views), an interactive 3-step live-reactive extension install guide inside the publish modal, and clean 1-click publish without redundant copy editing boxes.
- **Redesigned Article Image Insertion & Editorial Cover Banner (#280, #281, #282)**: adds `POST /api/article/vault/import-image` to copy picked/local/pasted/dropped images into Obsidian-compatible `./assets/<slug>/` and insert standard Markdown `![alt](assets/<slug>/<file>.ext)` directly at the editor cursor with `Ctrl+Z` undo, `Ctrl+V` paste, drag-and-drop, inline hover actions (`大图 / 换图 / 说明 / 删除`), AI slot `📝 嵌入正文`, double-click quick insert + toolbar `📁 本地图片` in the reference picker, editorial Cover Banner styling, and SQLite `article_meta` auto-persistence (`PUT /api/article/vault/meta`) so covers survive restarts.
- **Article AI Illustration Scope Selector & Chinese Cover Prompts (#278)**: adds 3-mode `✨ AI 规划配图 ▾` (`封面 + 插图` / `仅配封面` / `仅配插图`) and enforces Chinese cover titles and Simplified Chinese visible text in cover planning prompts.

### Fixes
- **Vault Tree Large Media Folder Truncation (#277)**: splits note (`.md`/`.canvas`, cap 20,000) and asset (cap 20,000) scan budgets with `vaultMaxDepth=12` so media-heavy vaults never truncate Markdown files in subdirectories.
- **Respect `AutoSyncResources` after Device Login**: prevents background resource sync goroutines from racing with Windows temp directory cleanup in CI release builds.

## v0.6.34 (2026-12-03)

### Performance
- **Reduce redundant client background & UI requests (#276)**: adds short-lived in-memory caching for `/api/auth/me` (5m background sync TTL, 60s `?cached=1` UI TTL) and `/api/economy` (30s `?cached=1` UI TTL) with mutation-aware cache invalidation, removes duplicate `/api/auth/me` calls inside `RunSync`, adds adaptive background sync backoff (30m ±20% jitter while active, 2h when idle > 15m), and scopes topbar refreshes so high-frequency `job`/`run` SSE progress events no longer storm `/api/account` or `/api/account/balance`.

## v0.6.33 (2026-12-03)

### Fixes
- **Refresh failed-image IP references & prompt specs on batch resume/retry (#275)**: detects IP reference / appearance description / IP mode changes in `PATCH /api/canvas/batch/{id}/items`, discards zero-completed failed runs cleanly, refreshes failed/canceled images' persisted `jobs.Spec` (`Refs`, `Prompt`, `SiteBody`, model/ratio/resolution) before `Jobs.Retry` on `partial` runs (preserving already-completed slides without re-billing), and syncs canvas config before single-topic retry actions in the batch drawer.

## v0.6.32 (2026-12-03)

### Features
- **Fixed Persona IP Reference Images & Per-Slide Smart Ref Planning (#273)**: adds optional fixed IP character reference images (1–3 images + appearance description) inside the Canvas Persona node (persisted with saved custom personas and merged with optional external Reference nodes), 4 IP appearance modes (`auto` / `cover_summary` / `all` / `none`), per-slide `useRef` + `refReason` LLM slide planning, strict per-slide ref delivery during image generation (never leaking character refs onto pure checklist/comparison slides), and 1-click per-slide `🪪 带 IP` / `📄 纯画面` overrides in the slide editor.
- **Hierarchical L0/L1/L2 Batch Progress & Post Collection Drawer (#274)**: refactors the right-hand Canvas batch drawer into a sticky L0 control header, compact L1 master directory (status filters, focus-safe keyword search, active/issue spotlight jump bar, single-cover rows, and 15-item pagination for large batches), and focused L2 single-topic detail view (prev/next review navigation, 3-column image grid with `P# · IP` corner tags, copy preview, slide editor, and automatic Topic #1 focus on canary pause).

### Fixes
- **Full Canvas Topics List & Accurate Recoverable Banner (#272)**: removes the 5-item truncation in the Canvas Topics node (scrollable full list with `#1..#N` indices, `已选 X/N 篇 · Y 图` counts, and bulk `全选 / 全不选` controls), and stops `GET /api/canvas/batches?recoverable=1` and the top banner from alerting on actively running or currently open batches.

## v0.6.31 (2026-12-03)

### Features
- **Unified workflow/studio folders & shared zoomable lightbox (#263)**: saves canvas workflows into `WorksDir/工作流/<画布名>_<短ID>/` and studio generations into `WorksDir/生图工作台/<YYYY-MM-DD>/`, adds safe shared-directory deletion, `POST /api/works/reveal-dir` / open-folder buttons across views, and a shared zoomable/keyboard-navigable image lightbox (`web/js/lightbox.js`).
- **Canvas wire-drop compatible node quick-connect menu (#267)**: dragging a wire from an output or input port onto empty canvas opens a context-aware menu listing compatible downstream/upstream nodes (e.g. pulling from Parameters offers Output, Copy, etc.) and auto-wires on selection.
- **Studio theme color toggle (#268)**: adds a theme color toggle in Studio controls so users can skip Skill color recommendations on demand.
- **Canvas Persona custom blank mode, niche-based naming & delete (#269, #271)**: adds `✨ 其他（自定义空白身份）` to clear the Persona form for custom input, automatically detaches built-in presets on edit, defaults saved persona/canvas/batch titles to `博主身份定位`, and adds a confirmation-guarded `🗑` delete button for saved `[我的]` personas.

### Fixes
- **Legacy resource pack upgrade & online style/layout resolution (#264, #270)**: prevents `InstallBundled` from downgrading newer builtin packs back to legacy date-stamped packs, self-heals hybrid builtin packs on startup so styles like `FC-033` / `FI-035` load reliably, and resolves online-added / online-updated official styles & layouts during generation.
- **Dismissable & cancelable canvas batch recovery banner (#266)**: fixes `.pc-xhs-recover-banner[hidden]` visibility, persists dismissal, and adds an explicit `结束任务` cancel action.
- **Client-side pre-flight permission guards & log fixes (#262)**: adds pre-flight permission checks before generation and resolves recent client log errors.

## v0.6.30 (2026-12-02)

### Features
- **Xiaohongshu Batch Content Factory on Canvas (#259)**: added 1-click `📕 批量小红书` 3-column canvas workflow (`1. 博主身份` → `2. 批量选题清单` → `3. 轮询出图 + 文案工厂`) with reusable persona presets, AI batch topic generation, `.txt` import/export (one topic + image count per line), unified single/pool/AI-auto style strategy with compressed thumbnail previews, model-aware & unlock-aware style filtering, HITL review gates (`canary` / `plan_first` / `auto`), persistent Go runner with pause/resume/partial retry/crash recovery, and 1-click batch export.
- **Desktop deep links (#260)**: added support for `handraw://article` and `handraw://canvas` deep-link routes.

### Packaging & Release
- **Windows release anti-false-positive hardening & `.zip` archives (#261)**: dynamically embeds per-tag Windows `VERSIONINFO` metadata via `go-winres`, retains standard Go symbols (removes `-s -w` stripping), and ships `handraw-windows-{amd64,arm64}.zip` alongside the `.exe` updater binaries so browser downloads avoid bare unsigned `.exe` Safe Browsing blocks.

## v0.6.29 (2026-12-01)

### Features
- **Canvas AI Assistant art-style recommendations (#258)**: passes the merged available style/layout catalog to `POST /api/canvas/assistant`, returns 3 curated usable `recommendedStyles` with concise Chinese reasons (avoiding unrequested locked styles and repairing invalid codes across all routes + offline local fallback), pre-fills the top match into `fields.style1`, and renders a 1-click **✨ AI 推荐画风** strip inside `parameters` / `style1` nodes (both free-wire and guided views) and in the AI Assistant drawer with `+ 对比` multi-style comparison support.

### Performance
- **Zero-blank tab switching & stronger local/remote image caching (#257)**:
  - Replaced eager `clear(main)` on tab switch with double-buffered staging panes (`.view-pane.is-staging`) and a delayed 2px top progress bar (`>120ms`), plus a 45s client-side read-only GET cache with in-flight deduplication and automatic mutation/SSE invalidation.
  - Omitted per-launch random `&t=<token>` on same-origin cookie-authenticated media URLs so WebView2 keeps its HTTP disk cache warm across restarts.
  - Extended remote static image disk cache TTL to 30 days (avatars 24h) with stale-while-revalidate (`X-Handraw-Cache: stale`) and `Cache-Control: private, max-age=604800, immutable`; added fast direct-serve for small local previews, switched downscaling from `CatmullRom` to `BiLinear`, reduced Works grid thumbnails to `w=480`, and added stale-while-revalidate for persisted community catalog KV snapshots.

## v0.6.28 (2026-12-01)

### Fixes
- **Compressed-only image previews without originals or raw pixel dimensions (#256)**: clamped remote thumbnail widths (`allowedRemoteThumbWidths` / `galleryImg` / `remoteThumb`) to `<= 960`px WebP so gallery detail modals (`atlas.js`, `ref-picker.js`) never bypass edge-cached derivatives to load full-resolution originals; added disk-cached `<= 960`px JPEG preview resizing (`?w=`) on `/files/local` and `/files/vault-asset` while keeping local original files on disk intact for directory reveal/export/publish; removed `原图` / `查看原图` labels and raw pixel-dimension displays from preview modals and stages (`works.js`, `create.js`, `chat.js`, `article-asset-viewer.js`).
- **Smoother topbar & WebView2 updates (#255)**: stopped topbar flicker, login/economy hide-show jitter, and stale WebView2 JS cache during updates.
- **Fresh blank canvas on relaunch (#254)**: starts a fresh blank canvas on relaunch while preserving active canvas state across tab switches.

## v0.6.27 (2026-12-01)

### Improvements
- **Faster automatic update checks (#253)**: shortened the startup first-check delay from `30s–180s` to `3s–8s`, shortened the persistent restart check cooldown from `6h` to `5m` (aligned with the 5-minute CDN cache on `latest.json`), and shortened background polling from `6–8h` to `30–40m` while preserving `ETag/304` conditional requests and download spread-window smoothing.

## v0.6.26 (2026-12-01)

### Fixes
- **Canvas AI 6-image series no longer explodes into 36 duplicate images (#251)**: updated the canvas assistant prompt schema and added multi-image series normalization so equal-length parallel fields (e.g. 6 prompts + 6 texts/layouts) and equal-length upstream parameter nodes switch from `cartesian` to `zip`, constant repeated arrays collapse to 1 item, accidental `output.repeat > 1` resets to `1`, and duplicate edges are removed (explicit matrix comparison requests remain `cartesian`). Added frontend edge deduplication, planned-count toast, and a pre-run duplicate/large-batch confirmation dialog with one-click deduplication.
- **Canvas refreshes series title when AI designs a new workflow in the same canvas (#252)**: tracks user-edited vs auto-assigned canvas titles with prompt signatures so running AI Assistant again in the same canvas always updates the canvas and generated series title to match the new workflow (while preserving manually edited titles).

## v0.6.25 (2026-12-01)

### Features
- **Daily check-in (#250)**: the balance popover shows 每日签到 · 本月 n/20 with a 今日签到 +1 button (+1 community point per day, up to 20 a month, as on the website). The website decides the reward and enforces once-a-day, the monthly cap and per-network limits (handraw-web#664). The client sends one request at a time and never retries.

### Fixes
- **Topbar no longer jitters while an update downloads (#249)**: the updater reported progress on every downloaded chunk (about 1000 events per download), and each one refreshed the whole topbar. It now reports only when the percentage changes, progress repaints only the update button, and the button keeps a fixed width. The topbar and settings page show the same progress.

## v0.6.24 (2026-12-01)

### Fixes
- **Free batches above the website's free concurrency cap no longer fail (#248)**: a free batch of more than 5 images (e.g. the 6-image XHS note template) was sent as one quote and rejected outright with `free_concurrency_limited`. The first group now shares one quote, and the remaining images are quoted when they run and queue behind the in-flight free images. The cap comes from the website quote (`freeMaxConcurrent`, fallback 5). `quota_changed` now re-quotes the image instead of failing.
- Chat planning lets the AI decide between verbatim and multi-image segmentation (#243). Removed the forced Simplified Chinese typography directive (#244). Created items use the edited subject for the title (#245). Theme planning is independent of style (#246).

### Features
- Logo design layouts LG-001..LG-018 (pure-image mode) (#241). Gallery thumbnails use edge-cached `?w=480` images (#242). Per-user stable arrangement of the website's daily ranking plan (#247).

## v0.6.23 (2026-11-29)

### Fixes
- **Windows 10 Title Bar Visibility, Work-Area Clamping & Frame Style Guard (#240)**:
  - Computed initial `Width`/`Height` and `MinWidth`/`MinHeight` dynamically from the primary screen `WorkArea` (`computeMainWindowLayout`), preventing high-DPI (e.g. 1920×1080 @ 150% = 1280×720 DIP) and compact displays (e.g. 1366×768) from centering the 840px window with a negative Y coordinate that pushed the native title bar and minimize/maximize/close controls off the top of the screen.
  - Added `clampMainToScreen()` on `ShowMain()` (and guarded `UnMinimise()` with `IsMinimised()`) to keep non-maximized windows cleanly inside the active monitor `WorkArea` with `Y >= workArea.Y`.
  - Added `ensureMainWindowChrome()` on Windows to inspect `GWL_STYLE` and ensure `WS_CAPTION | WS_THICKFRAME | WS_SYSMENU | WS_MINIMIZEBOX | WS_MAXIMIZEBOX` remain enabled without `WS_POPUP`.

## v0.6.22 (2026-11-29)

### Features & Fixes
- **AI Inspiration Auto-Classification & Seamless Collection (#238)**:
  - Added automatic category classification during prompt analysis and 1-click collection: inspirations from Discovery (`★ 收藏`), Works detail (`💡 暂存到本地灵感库`), Chat (`收藏`), and Remix detail automatically land in appropriate categories without disruptive popup modals.
  - Enhanced server-side AI organization (`organizeInspirationItem`) and added `autoAssignInspirationFolder` with keyword matching + lightweight AI fallback (`client_inspiration_classify`) so inspirations automatically map to existing categories or clean 2-5 character Chinese categories rather than cluttering "未分组".
  - Updated Inspiration Vault creation modal to default to "✨ AI 自动分类（默认）" while keeping manual folder selection and inline creation options.
- **Workbench Plugin Manual Installation (#237)**:
  - Added manual install entry points for workbench plugins and unified gallery "链接直装" actions to "手动安装".
- **DSH Plugin Compatibility & Runtime Shims (#239)**:
  - Added DSH 0.2.x client shims and detected full-DSH runtime dependencies in large bundles, safely disabling unsupported DSH plugins in lists and navigation.

## v0.6.21 (2026-11-29)

### Fixes & Features
- **Automatic Website Style/Layout Sync, Legacy Pack Upgrade & Manual Update Button (#236)**:
  - Fixed `resources.EnsureBuiltin` to upgrade legacy pre-v2 date-stamped `manifest.json` resource packs (such as `2026.11.17.1`) to `v2.0.0` while preserving cached `images/` and non-legacy signed packs.
  - Added startup (5s) and periodic (10m) background sync of website official/community styles & layouts and personal cloud resources, emitting `resources_changed` SSE events when updates arrive.
  - Extended `communityCatalog` to merge newly added free official styles/layouts from `https://handraw-style.com/data/catalog.json` (such as `FG-026`) alongside `/api/v1/community/resources` (`officialItems` & `hiddenIds`) without downgrading protected exclusive/community items or overwriting richer local definitions, and normalized layout categories (`social-card` → `social_card`).
  - Added a `🔄 更新画风图型` manual sync button in the Atlas (`画风图型`) header wired to `POST /api/update/resources` (also syncing personal cloud resources) and auto-refreshing the Atlas view.

## v0.6.20 (2026-11-29)

### Features
- **Works Detail Page Cloud Image Re-Fetch (`POST /api/works/{id}/refetch`) (#233)**:
  - Added a `🔄 重新拉取` action button in the Works detail dock plus an automatic recovery card (`🔄 重新拉取当前图片`) whenever a local image fails to load due to accidental deletion or file corruption.
  - Resolves original remote URLs across cached `image.meta.remoteUrl`, live `/api/studio/tasks`, published works/inspirations, and website generation history, downloads full-resolution originals via `Site.FetchOriginal` (`?original=1`), atomically restores files & regenerated `.thumbs` thumbnails, and cache-busts the UI immediately.
- **Studio AI Dynamic Inspiration Themes & Tone Dice (#235)**:
  - Added `POST /api/create/inspiration-themes` wired to unified text AI routing (`studioPlan` / `client_chat` / Harness / custom OpenAI providers with randomized offline fallback) so clicking `🎲 摇灵感` on the Studio page generates 3 brand-new AI themes (`单图`, `多图`, `海报`) excluding previously displayed ones alongside random styles, layouts, colors, and tones (`GET /api/resources/random`).
- **One-Click Confirm-to-Unlock Paid Styles/Layouts in Canvas & Studio (#231)**:
  - Intercepted locked exclusive/community asset errors with a one-click confirmation modal displaying point cost & balance, automatically unlocking assets and seamlessly resuming image generation.
- **Inspiration Vault & Community Plaza Enhancements (#223, #224, #226)**:
  - Added warm-paper pagination across Inspiration Vault & Community Plaza (#224), in-card like/favorite actions (#226), automatic sync for edited published inspirations, and a one-click `同步已发布` header action (#223).
- **Prompt Fidelity & Text Directives (#230, #234)**:
  - Preserved user input themes verbatim in Studio planning when no explicit design/plan/series request is given, and prepended `图片必须有文字。` to graphic-text prompt suffixes (#230, #234).

### Fixes
- **Canvas AI Assistant Single-Image Integrity (#232)**:
  - Updated `canvasAssistant` system rules and added server-side normalization (`normalizeCanvasAssistantResponse`) so single-image requests and style/composition clauses stay intact inside 1 prompt entry rather than splitting into 3 output themes.
- **ChatGPT & X (Twitter) Chrome Clipper Accuracy (#221, #222, #225, #227, #228, #229)**:
  - Deduplicated ChatGPT DOM + conversation mapping image groups via UUID-normalized `file_<hex>` matching and active-branch traversal (#225), preserved checkmarks with clear green batch import summaries (#227), removed unwanted `助手提示词` / hidden prompt rewriting (#228), expanded truncated X author self-replies (#222), filtered stranger `@` chatter while extracting clean X prompts (#229), and preserved explicit caller `prompt` payloads cleanly in `POST /api/inspirations/clip` (#220, #229).
- **Auto-Share Historical Scan Race & Test Reliability (#220)**:
  - Guarded `enqueueAutoShareWithDelay` against re-enqueuing `Historical` items that were already marked `UserSkipped` / `m.userSkipped` concurrently during background wave drains.

## v0.6.19 (2026-11-28)

### Features
- **Opt-In Auto-Publish, Default Pricing & Transparent Queue (#220)**:
  - Added 4 independent per-section **「自动发布」** switches right in their own headers (`作品`、`灵感库`、`我的画风`、`我的图型`): turning ON prompts for default unlock points (80% creator split) with a live preview of eligible historical items, while turning OFF is a 1-click toggle.
  - Built a SQLite-backed `AutoShare` scheduler with a fixed 30-second grace countdown (`立即发` / `跳过` / `全部跳过`), automatic privacy guardrail skipping works with uploaded reference images or edit mode, and automatic staggered historical scanning when a section is newly enabled.
  - Added a persistent topbar Auto-Publish pill with a crisp custom SVG icon and live SSE activity popover (thumbnails, countdowns, direct links, skip reasons, retry, hover-to-delete single entries, auto-cleanup when local items are deleted, and automatic stale-404 resource resync), plus creation-point 「仅本次私有」 micro-pills and an inline countdown ribbon.
  - Added a one-time first-run onboarding dialog encouraging creators to share works/styles to earn points for unlocking community styles and prompts; removed the redundant manual private-sync button in Atlas in favor of silent background backup sync.
- **ChatGPT Batch Prompt & Image Group Clipper (#221)**:
  - Extended the bundled Chrome/Edge Inspiration Clipper extension to capture ChatGPT generated image groups along with their original prompts via DOM + session API enrichment, sending them straight into the local Inspiration Vault (`收入灵感库`).

## v0.6.18 (2026-11-28)

### Fixes
- **4K / 2K Original Image Download & Spec Resolution (#218)**:
  - Appended `?original=1` (and stripped any `w=` thumbnail query) when fetching generated/uploaded images from `handraw-style.com` in both `jobs.Manager.runSite` and Website History「下载到本地」(`siteHistoryDownload`), fixing 4K/2K downloads being downscaled to 1600px WebP.
  - Updated `resolveSiteSpec` to prefer fresh 5-minute cached specs with exact resolution matching and refresh `/api/economy/public-models` before falling back when a requested resolution (`2k`/`4k`) is absent from cache.
  - Wired BYOK image providers (`runProvider`) to honor `2k`/`4k` resolution tiers via `SizeForRatioAndResolution` and resolution-aware size selection.
- **Production Log Audit & Domestic Update Reliability (#218)**:
  - Fixed `POST /api/update/resources` returning HTTP 500 when standalone manifest mirrors are unavailable: added 8s per-mirror timeout and ensured online catalog & built-in Skill sync still succeed cleanly.
  - Raised `GET /files/remote` proxy timeout to 15s, propagated upstream 4xx (e.g. `404`/`403`/`429`) instead of masking them as `502`, and fixed site domain attribution for relative `/uploads/...` proxy errors.
  - Reordered `updater` asset download fallback so domestic mirrors (Gitee CDN and `handraw-style.com/static/client`) are always attempted before GitHub.
  - Suppressed expected dev/preview `"未内置更新公钥"` noise in `updater_download` telemetry.

### Features
- **Default Image Model (`gpt-image-2.6`) (#219)**:
  - Set `site:gpt-image-2.6` as the default image generation model across Studio, Chat, Article, Canvas, Series, and QuickShot when no custom default model is configured in Settings.

## v0.6.17 (2026-11-28)

### Copyright Cleanup & Web-Integrated Catalog
- **Purged 151 Replaced Copyrighted Styles from Bundled Resource Pack (#212)**:
  - Removed all 151 copyrighted style codes replaced by closed-source exclusive styles on `handraw-web` from `internal/resources/builtin/references/styles.json` (372 → 221 free styles), pruned 103 stale entries from `model_capabilities.json` and 8 removed artists from `attribution.json`, and bumped the bundled reference pack to `v2.0.0` so existing installations upgrade cleanly on next launch.
  - Replaced `FA-013` UI example placeholders in the command palette, Atlas search, and recipe editor with free style `FA-002`.
- **Online Exclusive Style Overrides & Deduplication (#211, #212)**:
  - Prioritized online `exclusive` and `community` style overrides across Atlas, style detail, similar styles, random style dice, chat catalog/search, chat-plan, style analysis/distillation, inspiration organization, and recipe resolution — avoiding paid styles as default recommendations and deduplicating group counts.
  - Persisted online `communityCatalog` snapshots (including sanitized public fallbacks) to SQLite KV so exclusive overrides and `siteModelOnly` / `promptHidden` protection gates survive offline restarts.
- **Server-Side Composition for Protected Exclusive Styles (#212)**:
  - Fixed `promptFromSkill` handling when a protected `exclusive` / `community` style or layout is paired with bundled layouts, colors, or a second style: skips local `prompt.Build()` and omits `promptFromSkill: true` so `handraw-web` performs full Skill + black-box prompt composition server-side.
  - Differentiated `官网独占` vs `社区受保护` notices in `/api/prompt` and generation lock/model error messages.

### Client + Web Unified Skill & Resource Sync
- **Decoupled Built-in Client Skill & Resource Sync from Open-Source `yang0/handraw-style` (#212)**:
  - Pointed built-in Skill update mirrors to `https://handraw-style.com/static/client/handraw-skill/{SKILL.md,version.json}` (`source: builtin:handraw-client`), rewrote the bundled `handraw-skill` (`v2.0.0`) for the integrated client + web product, and removed auto-loading of local open-source `../handraw-style` / `~/.handraw-style/client-resources` directories.
  - Wired Settings → Check Updates / Update Resources to proactively invalidate and refresh the live website exclusive/community catalog.

## v0.6.16 (2026-11-28)

### Fixes
- **macOS 12 Monterey (WebKit / Safari 15) Compatibility (#209)**:
  - Removed all 9 regex negative lookbehinds (`(?<!...)`) in `web/js/views/article-typeset.js` and `web/js/views/article-live.js` that caused a module parse-time `SyntaxError` on Safari < 16.4 (leaving the window blank and unclickable).
  - Added synchronous `html.no-popover` / `html.no-dialog` feature detection, CSS hiding rules, and a complete `installPopoverFallback()` click/outside/Escape handler so `+ 新建` and balance popovers stay closed on boot and toggle reliably on macOS 12–13 (Safari < 17).
  - Replaced all CSS `light-dark(...)` declarations in `web/css/app.css` with standard light/dark custom properties (`@media (prefers-color-scheme: dark)` + `data-color-scheme`) so warm-paper surfaces, borders, and vermilion accents render properly on macOS 12–14.4 (Safari < 17.5).
  - Added safe `<dialog>` (`openDialogModal`/`closeDialogModal`) and ES2022 (`cloneData`, `hasOwn`, `randomId`) fallbacks for Safari 15.0–15.3 plus a permanent Go test guard (`TestWebAssetsCompatibleWithMacOS12WebKit15`).
- **Community Style Unlock Cache & Chat-Plan Preservation (#207)**:
  - Refreshed stale community unlock cache on generation and preserved selected community styles in chat-plan.

### Studio UX & Parity with Web
- **More Settings & Clear-Form Polish (#204)**:
  - Split 「目标受众」 and 「业务场景」 into separate inline rows, auto-expanded 「更多设置」 when non-default advanced values are set, restored the always-visible **「清空表单」** button, and stopped Skill planning from auto-filling user-only fields (`tones`, `moods`, `whitespace`, `audience`, `businessScene`).
- **Cleaner Composer & Per-Resolution Quota Hint (#205)**:
  - Removed quota/pricing badge and `可免额` suffixes from the right-hand composer, renamed the left resolution control to **「分辨率」**, and added the Web-aligned inline small-text hint (`免费剩 N 张` / `余额不足，去充值` / `验证邮箱领免费额度，去验证` / hidden when sufficient).
- **Streamlined Controls & Composer Engine Switch (#206, #208)**:
  - Removed the redundant 「质量」 selector from the left panel, moved the **「🎨 手绘 Skill / ⚡ 图片直出」** pill switch into the right composer top toolbar (without an obscuring toast), and left generation mode unselected by default with toggle-off support.

## v0.6.15 (2026-11-28)

### Features
- **Auto-Discover DeepSeek Harness Desktop CLI & `dsh` Headless Driver (#203)**:
  - Automatically discovered the bundled `resources/runtime/cli/bin/dsh(.cmd)` inside DeepSeek Harness Desktop installations on Windows (default locations + Windows Uninstall registry lookup for custom install directories) and macOS/Linux (`.app` bundle & `$DSH_HOME/bin`).
  - Added dedicated `dsh` headless driver support (`dsh --profile headless --approval-policy never [--add-dir ...] -` with stdin prompt passing) so DeepSeek Harness works out of the box in Chat and Studio planning.

## v0.6.14 (2026-11-28)

### Features & UX
- **Inspiration Vault Multi-Item Batch Collection & AI Auto-Titling (#201)**:
  - Removed the manual title input box (and redundant per-item source URL input) from the **「收集新灵感」** modal so AI automatically generates clean Chinese titles on save.
  - Upgraded the modal into a compact multi-item horizontal card queue supporting **「＋ 再加一条」**, **「🖼 批量选图」**, multi-image drag-and-drop auto-splitting, and continuous keyboard-only `Ctrl+V` image pasting (fills the active card if empty or auto-appends a new card and focuses its prompt box).
  - Added 2-way concurrent batch submission with per-card live status, shared folder & AI-organize options, and partial-failure preservation so failed items can be retried without duplicating succeeded ones.
- **Studio & Asset Deep Links (#199)**:
  - Added `handraw://studio` and `handraw://asset` deep-link routing support.

### Fixes & Reliability
- **Custom Style Prompt Preservation & Accurate `rawUserPrompt` (#200)**:
  - Set `promptFromSkill: true` on website generation payloads whenever the client has already composed the Skill prompt locally (including local custom styles `MY-S-*` and layouts `MY-L-*`), preventing server-side re-composition from dropping custom style traits.
  - Forwarded the user's concise original input (`originalRequest` → `rawUserPrompt`) separately from AI-expanded scene prompts so local history and Admin logs keep raw user input and Skill-resolved prompts cleanly separated.
- **Production Log Audit Fixes & Telemetry Noise Reduction (#202)**:
  - Auto-stripped accidental endpoint suffixes (`/chat/completions`, `/images/generations`, `/images/edits`, `/models`) from third-party provider `BaseURL`s and returned `400 provider_unreachable` instead of `500` when testing unreachable custom endpoints.
  - Preserved public catalog-relative paths for `/files/pack/...` `media_broken` diagnostics while filtering out detached DOM image errors caused by rapid view switches.
  - Suppressed `api_network: Failed to fetch` error floods during window unload, restart, or OS sleep, and filtered third-party content safety/policy 400 rejections out of `job_tech_fail`.
  - Added short backoff retries (`200ms`/`500ms`/`1s`) around Windows updater binary rename to tolerate transient antivirus or handle locks.

## v0.6.13 (2026-11-27)

### Fixes
- **Consistent Update Status Across Topbar & Settings (#196)**:
  - Cleared `Ready`, `AutoApplyOnQuit`, and `StagedVersion` at the start of `Updater.Download()` so `downloading` and `ready` are strictly mutually exclusive when downloading a newer release while a previous update was already staged.
  - Subscribed the Settings update card (`web/js/views/settings.js`) to live `update` SSE events, made download/apply buttons mutually exclusive, and rendered ready banners/buttons with `stagedVersion || latest` consistently across both topbar and Settings.

### UX & Onboarding
- **Streamlined First-Run Consent Modal (#197)**:
  - Redesigned the first-run consent dialog (`web/js/consent.js`, `web/css/app.css`) with a compact 3-column promise strip, unified option list card, and single-row footer so it fits cleanly on desktop without scrollbars.
  - Pre-checked preferences by default in the first-run modal while keeping the Go backend's pre-consent hard gate intact until the user clicks **「同意并开始使用」**.
- **Built-in Auto-Update & Clearer Preference Copy (#198)**:
  - Made automatic check and silent background update a fixed built-in capability after consent (`cmd/handraw/main.go`), removing the auto-update toggle/selector from the first-run modal and Settings UI.
  - Refined telemetry and launch-at-login copy in both the consent modal and Settings to clarify product improvement without personal privacy data and explain that clipping prompts from X requires the client running in the background tray.

## v0.6.12 (2026-11-26)

### Fixes
- **Updater Double-Apply Fix, Pack Thumbnail Throttling & Task Reconcile Cleanup (#192)**:
  - Serialized `Updater.Apply()` and marked the binary as applied immediately on success so graceful shutdown (`ApplyIfReady`) never attempts a second rename during "重启升级", eliminating spurious Windows `Access is denied` errors; added `.old.<pid>` fallback when `.old` is locked and cleaned up `.old*` backups in `CleanupOld()`.
  - Bounded `/files/pack/images/` lazy thumbnail fetches with a 4-way concurrency cap, per-path singleflight deduplication, and `429`/`503` backoff retries so single-file users browsing the Atlas no longer trigger upstream media rate limits.
  - Updated `reconcileSitePublishedWork` to skip failed/unsubmitted images without a `RemoteTaskID` and negative-cache terminal 404 misses, eliminating repeated `/api/studio/tasks` 404 storms after synchronous generation failures.
  - Redacted non-`Users` Windows drive directory paths (`<WIN_PATH>\...`) and normalized full local paths in error fingerprints so identical failures across install folders aggregate under one fingerprint.
- **X (Twitter) Inspiration Image Clipping & Third-Party Media Rendering (#193)**:
  - Upgraded embedded `handraw-clipper` to `v1.0.5` with `pbs.twimg.com` host permission so Chrome fetches clipped images directly as `imageDataUrl` (≤ 8 MiB) using the browser's own proxy/session.
  - Hardened `fetchRemoteImageBytes` with `netutil.DoWithRetry`, `Accept`/`Referer` headers, and `.avif`/`.heic` extension sniffing; returned `imageWarning` on download failure and added `POST /api/inspirations/{id}/refetch-image` with a one-click **「重新拉取本地图」** action in the detail modal.
  - Updated `remoteThumb()` to proxy only site-hosted/relative media via `/files/remote` and render third-party URLs directly (`referrerpolicy="no-referrer"`), eliminating 100% 403 broken images on X inspirations.
- **Inspiration Vault Batch Delete & Clear Selection Label (#195)**:
  - Renamed the ambiguous batch-mode **「清空」** button to **「取消全选」** and added a real **「🗑 批量删除」** action backed by `POST /api/inspirations/batch-delete` with an in-app `showModal` confirmation dialog and safe local cache cleanup (`library/inspirations/` only).

### Diagnostics & Observability
- **Full-Pipeline Error Capture v2 (#194)**:
  - Added `severity` (`critical` / `error` / `warn`) and host-only `domain` fields with independent per-tier hourly rate limits so warning bursts never starve crash or panic reports.
  - Added capture-phase frontend resource error reporting (`media_broken` / `asset_load_fail`), `api_network` & unexpected `api_protocol_4xx` tracking, `observeMedia` proxy monitoring for `/files/*` and gallery image routes, and silent-degradation hooks for inspiration image fetches, clipper failures, technical generation job failures, background update downloads, and launch-at-login errors.

## v0.6.11 (2026-11-26)

### Privacy & Trust
- **First-Run Privacy & Usage Consent Modal, Strict Opt-in Defaults & Telemetry Inspector (#191)**:
  - Changed default preferences to strict opt-in (`telemetryDisabled: true`, `launchAtLogin: false`) and enforced a pre-consent hard gate on startup: zero telemetry/crash requests, zero system autostart registry/LaunchAgents writes, and zero background auto-update downloads until the user explicitly accepts.
  - Added a first-run native `<dialog>` privacy & usage notice modal explaining local-first storage, open-source auditability, and generation visibility controls, with explicit per-option checkboxes, **「暂不同意并退出」** (`POST /api/app/quit`), and **「同意并开始使用」**.
  - Split **「隐私、数据与协议」** into a dedicated Settings section with a live **telemetry transparency inspector** (`GET /api/telemetry/inspect`) displaying the allowed event whitelist, redacted sensitive keywords, consent version/timestamp, and the actual recent JSON batches sent during the session, plus a button to reopen the consent dialog anytime.

## v0.6.10 (2026-11-26)

### Fixes & UX
- **Default 1K Resolution & Clear 2K/4K Insufficient-Balance Guidance (#190)**:
  - Changed the default image resolution across Studio, Article, Series, Canvas, Quick Shot, and built-in canvas templates from `2k` to `1k` so users with 1K free quota generate for free out of the box.
  - Added clear `insufficient_cash` guidance on both pre-quote (`POST /api/generate` HTTP 402) and async job failures explaining when a paid `2K`/`4K` resolution caused insufficient cash (noting AI bonus credit does not apply to image generation and showing remaining 1K free quota), plus a one-click **「切回 1K 免费生成」** dialog action.

## v0.6.9 (2026-11-26)

### Features & UX
- **Topbar Recommend/Submit Plugin Entry & Polished Two-Step Modal (#189)**:
  - Added a warm-paper `🧩 推荐插件` pill button right next to `＋ 新建` in the global topbar (and a `🧩 推荐或提交插件` action in the `⌘K` command palette) so both plugin authors and community members who discover great plugins can submit effortlessly from anywhere.
  - Upgraded the shared submission modal into a low-friction two-step warm-paper workflow with role radio cards (`发现好物，顺手推荐` vs `我自己开发的`), 4-channel category cards (工作台插件 / 图库插件 / AI Skills / 写作插件), one-click clipboard paste, AI repo auto-inspection, step progress indicator, optional recommendation notes (`[好物推荐]` / `[作者自荐]`), automatic repo-author attribution, and an improved `我的记录` status view.

### Fixes
- **Creator Earnings Field Alignment in Inspiration Vault (#188)**:
  - Aligned creator-earnings field mapping in `web/js/views/inspirations.js` with the `handraw-web` API response shape.

## v0.6.8 (2026-11-26)

### Diagnostics & Reliability
- **Privacy-Safe Client Error & Crash Reporting (#186)**:
  - Captured frontend JS runtime/promise/API `>= 500` errors, local Go server panics & `>= 500` responses, quit-update apply failures, and previous-session Go process crashes (`debug.SetCrashOutput` → `<appdir>/crash-last.log`).
  - Added local path/username, credential/token (`Bearer`/`hwc_`/`sk-`/`ghp_`/JWT), URL query, email, and phone redaction, 10-minute fingerprint deduplication with suppressed count rollups, and a 20/hour sliding rate limit; strictly honors the Settings telemetry opt-out toggle.

### Fixes
- **Public `/api/boot` Fallback & Optional Endpoint Negative Cache (#187)**:
  - Switched community catalog fallback `/api/boot?surface=catalog` to unauthenticated `Site.Public` requests so desktop `hwt_` tokens no longer trigger `403 token_scope_denied`.
  - Added per-session negative caching for optional dedicated endpoints (`/api/studio/canvas-assistant`, `/api/studio/analyze-style`) on `403`/`404` so callers fall back immediately to `/api/ai/chat` without redundant round-trips.
  - Isolated site keyring tests to `HANDRAW_SECRETS=memory` for headless Linux CI and developer keyring safety.

## v0.6.7 (2026-11-26)

### Features & UX
- **Seamless Auto-Update & Low-Load Distribution (#182)**:
  - Enabled default background silent download, ed25519/SHA-256 verification, and automatic **Apply-on-Quit** replacement (with a topbar `已就绪 · 重启升级` pill, one-time toast per version, and 3-mode selector in Settings: `auto` / `notify` / `off`).
  - Separated metadata checks (Cloudflare-cached `handraw-style.com/static/client/latest.json` with `ETag` / `304 Not Modified`, 6-hour persistent cooldown, startup & loop jitter, and deterministic `rolloutPercent` / `spreadHours` smoothing) from binary downloads (`asset.mirrors` preferring Gitee Releases CDN → GitHub → official fallback).
  - Deferred automatic downloads while image generation jobs are active, added exponential failure backoff (`30m → 2h → 6h`, max 3 auto retries per version), and guarded against quit-apply failure loops.
- **Launch at Login (#183)**:
  - Added cross-platform user-scope launch-at-login (Windows `HKCU\...\Run`, macOS `LaunchAgents` plist, Linux XDG autostart), enabled by default with an opt-out toggle in Settings.
  - Added `--autostart` silent boot into the system tray when `minimizeToTray` is enabled, plus temporary/dev executable protection.
- **Embedded Pre-Paired Inspiration Clipper Extension (#185)**:
  - Embedded `extensions/handraw-clipper` (v1.0.4) directly into single-binary builds and auto-extracted it to `<appdir>/extensions/handraw-clipper/` with pre-paired `defaults.json` (`0600`), eliminating manual token copy-pasting.
  - Added `POST /api/settings/clipper/prepare` and one-click folder open buttons in Settings & Inspiration Vault; token rotation automatically refreshes `defaults.json`.

### Fixes
- **Meaningful Batch Work Titles (#184)**:
  - Derived clear titles for series and canvas batch works instead of generic placeholders.

## v0.6.6 (2026-11-26)

### Network & Connectivity Fixes
- **System Proxy, IPv4-First Dialing & Transient Reset Retry (#181)**:
  - Added `internal/netutil` desktop HTTP transport installed as `http.DefaultTransport` on startup: automatically reads OS system proxy settings (Windows Internet Settings registry & macOS `scutil --proxy`) in addition to `HTTP_PROXY`/`HTTPS_PROXY`/`NO_PROXY`, supports standard & macOS shorthand CIDRs in bypass rules, and always bypasses loopback addresses.
  - Preferred IPv4 (`tcp4`) before falling back to IPv6 (`tcp6`), preventing TLS handshake resets on dual-stack ISPs with broken Cloudflare IPv6 routes that previously broke website login, lazy thumbnail loading, and community feeds.
  - Added automatic single-retry on transient pre-response TCP/TLS resets (`wsarecv` / `connection reset` / `EOF`) with actionable Chinese network diagnostics across `internal/site` (including `Fetch`) and `internal/updater`.
  - Updated `url_extract` and Obsidian plugin `ProxyHTTPRequest` SSRF-protected transports to work seamlessly when an OS system proxy is active while still blocking direct/redirect SSRF to private or disallowed local addresses and preferring IPv4 for direct dials.

## v0.6.5 (2026-11-26)

### Features & Fixes
- **Embedded Resource Pack & Settings Stability (#178)**:
  - Embedded the official `handraw-style` v1.9.13 reference snapshot (styles, layouts, colors, tones, model capabilities, aliases, and layout prompts) directly into the client binary so single-file installs work out of the box without hitting `503 资源包未加载`.
  - Added on-demand lazy fetching and local disk caching for preview thumbnails under `/files/pack/images/...`.
  - Cached `/api/models` responses (5-minute TTL) with a 4-second upstream timeout and immediate loading state in `#settings`, preventing blank or hung settings pages when upstream is slow or offline.

### Security & Hardening
- **Network, Storage & Telemetry Hardening (#179)**:
  - Added DNS-pinned `DialContext` SSRF protection to `url_extract` to block private/loopback/link-local resolutions and DNS rebinding.
  - Escaped SQLite `file:` URI paths (`sqliteFileDSN`) so data directories containing `?`, `#`, or `%` cannot corrupt DSN parameters.
  - Hardened `site.Fetch` to require matching `Scheme` + `Host` before sending `Authorization: Bearer` headers and strip auth headers on cross-origin redirects.
  - Upgraded telemetry property filtering to case-insensitive sensitive substring matching (`token`, `secret`, `prompt`, `password`, etc.) and added `go vet` checks to CI.

### Architecture, Docs & Tests
- **Unified Market Sources, Shared Safe Zip Installer & Core Tests (#180)**:
  - Consolidated the 4 duplicated market source configurations (plugins, skills, galleries, Obsidian) onto a shared `MarketSource` type and unified all 4 zip installers onto `internal/ziputil` (symlink rejection, zip-slip protection, entry count and total size caps).
  - Tightened `internal/providers` in-memory response caps to 64 MiB and added streaming `DownloadToFile` helper.
  - Prevented unsupported `linux` (`nogui`) builds from advertising nonexistent release assets in the updater.
  - Expanded `README.md` with installation instructions, OS signing caveats, and attribution notice, and added unit test coverage for `internal/settings` and `internal/secrets`.

## v0.6.4 (2026-11-26)

### Security & Reliability
- **Updater (#176)**:
  - Resource pack integrity check now computes actual streaming SHA-256 hashes rather than checking file size alone, allowing same-size corrupted files to self-heal.
  - Resource pack signature verification is now strictly fail-closed (refuses updates when `PublicKey` is empty), matching binary updates.
  - Binary downloads now stream directly to a temporary file while hashing and enforce strict download/metadata/unzip size & entry limits to prevent OOM and zip bombs.
  - macOS bundle extraction validates symlink targets and parent path segments to prevent symlink-based directory traversal.
  - SemVer comparison (`Newer`) now handles prerelease precedence (`1.0.0 > 1.0.0-rc.1 > 1.0.0-beta.2 > 1.0.0-beta.1`).
- **Core, Store, Telemetry & Docs (#177)**:
  - Fixed potential goroutine leak in `internal/jobs` overflow enqueue path by honoring shutdown context cancellation and tracking overflow enqueues in `Wait()`.
  - Eliminated N+1 queries in `store.ListRuns` and `store.ActiveImages`, checked all `rows.Scan` / `rows.Err()` errors, escaped `%`/`_`/`\` wildcards in short `LIKE` searches, and added unit tests (`internal/store/store_test.go`).
  - Fixed UTF-8 multi-byte string truncation in `internal/telemetry` (rune-aware slicing) and removed token exposure from URL/argv in `tools/mirror-gitee.py`.
  - Documented opt-out anonymous telemetry clearly in `README.md` and `docs/product.md`, and added `LICENSE` (MIT License with Attribution Requirement) & `CHANGELOG.md`.

## v0.6.3 (2026-11-26)
- Synced Home Discover feed with Web (`#175`): added Inspiration Vault cards with in-app remix modal, deduplicated inspiration forum topics, adopted server-side `resourceRanking` order, and aligned 20-card mixed cadence.

## v0.6.2 (2026-11-26)
- Added privacy-friendly anonymous desktop usage telemetry with one-click opt-out toggle in Settings (`#174`).

## v0.6.1 (2026-11-26)
- Switched default software & resource update feed priority to Gitee Releases, with automatic fallback to `handraw-style.com/static/client/latest.json` and GitHub Releases (`#173`).
- Added automated GitHub → Gitee repository & release mirroring (`#172`).

## v0.6.0 (2026-11-26)
- Platform-aware update availability checks (`#167`) and local HTTP guard against DNS rebinding (`#171`).
- Waterfall style/layout pickers with shared server ranking, private/public resource consistency, and community deduplication.

## v0.5.0 (2026-11-20)
- Signed automated release pipeline for Windows (amd64/arm64) and macOS (arm64/amd64) with ed25519 `SHA256SUMS.sig` verification (`#43`).
