import { api, el, clear, toast, showModal, showStackedModal, closeModal, onEvent, copyText } from "../api.js";
import { getAllTypesetThemes, loadTypesetConfig, saveTypesetConfig } from "./article-typeset.js";

const PLATFORM_DEFS = [
  {
    id: "handraw_web",
    name: "手绘风社区",
    icon: "🎨",
    badge: "官方 API 直发 · 免插件",
    needsExtension: false,
    authKey: "handraw_web",
  },
  {
    id: "weixin",
    name: "微信公众号",
    icon: "💬",
    badge: "存入草稿箱",
    needsExtension: true,
    authKey: "weixin",
    loginUrl: "https://mp.weixin.qq.com/",
  },
  {
    id: "xiaohongshu",
    name: "小红书图文",
    icon: "📕",
    badge: "存入草稿箱",
    needsExtension: true,
    authKey: "xiaohongshu",
    loginUrl: "https://creator.xiaohongshu.com/login",
  },
  {
    id: "x_article",
    name: "X Articles 长文",
    icon: "✍️",
    badge: "存入草稿箱",
    needsExtension: true,
    authKey: "x",
    loginUrl: "https://x.com/compose/articles",
  },
  {
    id: "x_post",
    name: "X 图文推文",
    icon: "🐦",
    badge: "存入草稿箱 · ≤4图",
    needsExtension: true,
    authKey: "x",
    loginUrl: "https://x.com/compose/post",
  },
];

const DEFAULT_HANDRAW_BOARDS = [
  { id: "showcase", label: "杂七杂八" },
  { id: "prompts", label: "贴图与提示词" },
  { id: "windvane", label: "风向标" },
  { id: "experience", label: "官方指南" },
];

const PUBLISH_BOARD_STORAGE_KEY = "handraw_publish_board_v1";
const PUBLISH_WX_AUTHOR_STORAGE_KEY = "handraw_publish_weixin_author_v1";
const PUBLISH_WX_LAYOUT_STORAGE_KEY = "handraw_publish_weixin_layout_v1";

function loadSavedWeixinAuthor() {
  try { return String(window.localStorage?.getItem(PUBLISH_WX_AUTHOR_STORAGE_KEY) || "").trim(); } catch { return ""; }
}
function saveWeixinAuthor(val) {
  try { window.localStorage?.setItem(PUBLISH_WX_AUTHOR_STORAGE_KEY, String(val || "").trim()); } catch {}
}
function loadSavedWeixinLayout() {
  try { return String(window.localStorage?.getItem(PUBLISH_WX_LAYOUT_STORAGE_KEY) || "").trim(); } catch { return ""; }
}
function saveWeixinLayout(val) {
  try { window.localStorage?.setItem(PUBLISH_WX_LAYOUT_STORAGE_KEY, String(val || "").trim()); } catch {}
}

function publishTargetsStorageKey(source) {
  const bucket = source === "post" || source === "canvas_xhs" ? "post" : (source || "article");
  return `handraw_publish_targets_v1:${bucket}`;
}

function loadSavedPublishTargets(source, visibleIds, fallbackTargets) {
  try {
    const raw = window.localStorage?.getItem(publishTargetsStorageKey(source));
    if (raw) {
      const parsed = JSON.parse(raw);
      if (Array.isArray(parsed)) {
        const valid = parsed.filter((id) => typeof id === "string" && visibleIds.has(id));
        if (valid.length > 0) return valid;
      }
    }
  } catch {}
  return (fallbackTargets || []).filter((id) => visibleIds.has(id));
}

function savePublishTargets(source, selectedSet) {
  try {
    window.localStorage?.setItem(
      publishTargetsStorageKey(source),
      JSON.stringify(Array.from(selectedSet))
    );
  } catch {}
}

function loadSavedHandrawBoard(fallbackId) {
  try {
    const saved = window.localStorage?.getItem(PUBLISH_BOARD_STORAGE_KEY);
    if (saved && saved.trim()) return saved.trim();
  } catch {}
  return fallbackId;
}

function saveHandrawBoard(boardId) {
  try {
    if (boardId) window.localStorage?.setItem(PUBLISH_BOARD_STORAGE_KEY, String(boardId));
  } catch {}
}

function openExternalURL(url) {
  if (!url) return;
  api("POST", "/api/open", { url }).catch(() => window.open(url, "_blank", "noopener"));
}

function createPublisherGuidePanel({ getInfo, onInfoUpdate, onCollapse = null, showHeader = true }) {
  const dirCode = el("code", { class: "mono pub-guide-path" }, "extensions/handraw-publisher");
  const copyDirBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    onClick: async () => {
      const dir = getInfo()?.publisherExtensionDir || "";
      if (!dir) return toast("暂未获取到扩展目录路径");
      toast((await copyText(dir)) ? "已复制扩展目录路径" : "复制失败");
    },
  }, "📋 复制路径");

  const openDirBtn = el("button", {
    type: "button",
    class: "btn btn-sm btn-primary",
    onClick: async () => {
      openDirBtn.disabled = true;
      try {
        const r = await api("POST", "/api/settings/publisher/prepare", { openFolder: true });
        if (r) {
          onInfoUpdate?.({
            publisherExtensionDir: r.publisherExtensionDir || getInfo()?.publisherExtensionDir,
            publisherExtensionExists: r.publisherExtensionExists !== false,
            publishToken: r.publishToken || getInfo()?.publishToken,
            publishEndpoint: r.publishEndpoint || getInfo()?.publishEndpoint,
          });
          sync();
        }
        if (r?.publisherExtensionDir) await copyText(r.publisherExtensionDir);
        toast(r?.opened
          ? "已打开扩展目录并复制路径：直接拖进浏览器扩展页即可（免填 Token）"
          : "扩展已释放并自动配对，已复制目录路径");
      } catch (e) {
        toast(e?.message || "准备扩展目录失败");
      } finally {
        openDirBtn.disabled = false;
      }
    },
  }, "📂 一键准备并打开扩展目录");

  const epCode = el("code", { class: "mono muted pub-guide-path" }, "http://127.0.0.1:18520");
  const tokenCode = el("code", { class: "mono muted pub-guide-path" }, "自动读取中…");

  const sync = () => {
    const cur = getInfo() || {};
    const dir = cur.publisherExtensionDir || "extensions/handraw-publisher";
    dirCode.textContent = dir;
    copyDirBtn.disabled = !cur.publisherExtensionDir;
    epCode.textContent = cur.publishEndpoint || "http://127.0.0.1:18520";
    tokenCode.textContent = cur.publishToken || "尚未生成（点上方准备按钮自动生成）";
  };

  const makeCopyUrlBtn = (label, url) => el("button", {
    type: "button",
    class: "btn btn-sm",
    onClick: async () => toast((await copyText(url)) ? `已复制 ${url}，粘贴到浏览器地址栏回车即可` : "复制失败"),
  }, label);

  const stepsEl = el("ol", { class: "pub-guide-steps" },
    el("li", { class: "pub-guide-step" },
      el("span", { class: "pub-guide-num", "aria-hidden": "true" }, "1"),
      el("div", { class: "pub-guide-step-body" },
        el("div", { class: "pub-guide-step-title" }, "打开内置扩展文件夹（已自动写入配对 Token，无需手动填写）"),
        el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", marginTop: "6px" } },
          openDirBtn,
          copyDirBtn
        ),
        dirCode
      )
    ),
    el("li", { class: "pub-guide-step" },
      el("span", { class: "pub-guide-num", "aria-hidden": "true" }, "2"),
      el("div", { class: "pub-guide-step-body" },
        el("div", { class: "pub-guide-step-title" },
          "在 Chrome / Edge 地址栏打开扩展管理页，开启右上角 ",
          el("strong", null, "「开发者模式」")
        ),
        el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", marginTop: "6px" } },
          makeCopyUrlBtn("📋 复制 chrome://extensions", "chrome://extensions"),
          makeCopyUrlBtn("📋 复制 edge://extensions", "edge://extensions")
        )
      )
    ),
    el("li", { class: "pub-guide-step" },
      el("span", { class: "pub-guide-num", "aria-hidden": "true" }, "3"),
      el("div", { class: "pub-guide-step-body" },
        el("div", { class: "pub-guide-step-title" },
          "把打开的 ", el("code", { class: "mono" }, "handraw-publisher"), " 文件夹直接拖进扩展页（或点 ",
          el("strong", null, "「加载已解压的扩展程序」"), " 选择该目录）"
        ),
        el("div", { class: "muted", style: { fontSize: "11.5px", marginTop: "3px", lineHeight: "1.5" } },
          "装好后会自动连上客户端并实时变绿（无需重启客户端）。同步前请在浏览器保持公众号 / X / 小红书网页版处于登录状态。"
        )
      )
    )
  );

  const advDetails = el("details", { class: "pub-guide-adv" },
    el("summary", null, "高级：查看或重置本地桥接与配对 Token"),
    el("div", { class: "col", style: { gap: "8px", marginTop: "8px" } },
      el("div", { class: "row", style: { justifyContent: "space-between", flexWrap: "wrap", gap: "6px" } },
        el("span", { class: "muted", style: { fontSize: "11.5px" } }, "本地桥接地址（已自动预填）"),
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: async () => toast((await copyText(epCode.textContent)) ? "已复制本地桥接地址" : "复制失败"),
        }, "复制地址")
      ),
      epCode,
      el("div", { class: "row", style: { justifyContent: "space-between", flexWrap: "wrap", gap: "6px", marginTop: "2px" } },
        el("span", { class: "muted", style: { fontSize: "11.5px" } }, "本机配对 Token（重置后在扩展页点 ↻ 刷新即可同步）"),
        el("div", { class: "row", style: { gap: "6px" } },
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: async () => {
              const tok = getInfo()?.publishToken || "";
              if (!tok) return toast("暂无配对 Token");
              toast((await copyText(tok)) ? "已复制配对 Token" : "复制失败");
            },
          }, "📋 复制 Token"),
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: async () => {
              try {
                const r = await api("POST", "/api/settings/publish-token/rotate", {});
                if (r?.publishToken) {
                  onInfoUpdate?.({ publishToken: r.publishToken });
                  sync();
                  toast("已重置配对 Token 并写入扩展配置，请在浏览器扩展页点一下 ↻ 刷新");
                }
              } catch (e) { toast(e?.message || "重置 Token 失败"); }
            },
          }, "重置 Token")
        )
      ),
      tokenCode,
      el("div", { class: "muted", style: { fontSize: "11.5px", lineHeight: "1.5" } },
        "排障提示：如果已加载插件但未自动连上，请点击「重检连接」，或在浏览器扩展页点击「手绘风多平台发布助手」卡片右下角的刷新图标 ↻。"
      )
    )
  );

  const card = el("div", { class: "pub-guide-card" },
    showHeader ? el("div", { class: "pub-guide-head" },
      el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", alignItems: "center" } },
        el("strong", null, "🧩 3 步安装「手绘风多平台发布助手」扩展"),
        el("span", { class: "pub-plat-badge" }, "内置免填 Token · 仅存草稿箱")
      ),
      typeof onCollapse === "function"
        ? el("button", { type: "button", class: "btn btn-sm", onClick: onCollapse }, "收起")
        : null
    ) : null,
    stepsEl,
    advDetails
  );

  sync();
  return { el: card, sync };
}

export function openPublisherSetupModal(info = {}, { stacked = false } = {}) {
  let stateInfo = { ...(info || {}) };
  let unsub = null;

  const connPill = el("span", { class: "pub-conn-pill is-off" }, "🟡 正在检测扩展连接状态…");
  const syncStatusPill = () => {
    const on = Boolean(stateInfo.connected);
    connPill.className = "pub-conn-pill " + (on ? "is-on" : "is-off");
    connPill.textContent = on
      ? `🟢 发布助手已连接${stateInfo.extensionVersion ? ` (v${stateInfo.extensionVersion})` : ""}，可以直接同步草稿`
      : "🟡 等待浏览器扩展连接（装好后将自动变绿，无需重启客户端）";
  };

  const guide = createPublisherGuidePanel({
    getInfo: () => stateInfo,
    onInfoUpdate: (patch) => {
      stateInfo = { ...stateInfo, ...patch };
      syncStatusPill();
    },
    showHeader: false,
  });

  const refreshStatus = async (notify = false) => {
    try {
      const r = await api("GET", "/api/publisher/status");
      if (r) {
        stateInfo = { ...stateInfo, ...r };
        syncStatusPill();
        guide.sync();
        if (notify) toast(stateInfo.connected ? "已检测到浏览器发布助手连接" : "暂未检测到扩展连接，请确认已在浏览器扩展页加载");
      }
    } catch {
      if (notify) toast("检测连接失败");
    }
  };

  const statusRow = el("div", { class: "pub-status-bar" },
    connPill,
    el("button", {
      type: "button",
      class: "btn btn-sm",
      onClick: () => refreshStatus(true),
    }, "🔄 检测连接")
  );

  const body = el("div", { class: "col", style: { gap: "10px", maxWidth: "580px" } },
    el("p", { class: "muted", style: { margin: 0, lineHeight: "1.6", fontSize: "12.5px" } },
      "内置的「手绘风多平台发布助手」用于将文章与配图一键写入微信公众号、X（长文/推文）和小红书草稿箱；手绘风社区直接走官方 API，无需插件。"
    ),
    statusRow,
    guide.el
  );

  let closeSelf = () => closeModal();
  const cleanup = () => {
    if (typeof unsub === "function") {
      unsub();
      unsub = null;
    }
  };

  unsub = onEvent((msg) => {
    if (!body.isConnected) {
      cleanup();
      return;
    }
    if (msg?.type === "publisher" && (msg.data?.event === "connected" || msg.data?.event === "disconnected")) {
      refreshStatus(false);
    }
  });

  const openFn = stacked ? showStackedModal : showModal;
  const dlg = openFn("安装手绘风多平台发布助手", body, [
    el("button", { type: "button", class: "btn btn-primary", onClick: () => { cleanup(); closeSelf(); } }, "知道了"),
  ], {
    onClose: cleanup,
  });
  if (stacked && dlg?._closeSelf) closeSelf = dlg._closeSelf;

  syncStatusPill();
  refreshStatus(false);
}

function defaultXhsTitle(raw) {
  return Array.from(String(raw || "").trim().replace(/\s+/g, " ")).slice(0, 20).join("");
}

function defaultPlainBody(markdown, plainText) {
  const src = String(plainText || markdown || "").trim();
  return src
    .replace(/!\[[^\]]*\]\([^)]+\)/g, "")
    .replace(/^#{1,6}\s+/gm, "")
    .replace(/\n{3,}/g, "\n\n")
    .trim();
}

export async function openPublishModal(opts = {}) {
  const media = Array.isArray(opts.media) ? opts.media.filter((m) => m && m.path) : [];
  const initTitle = String(opts.title || "").trim() || "未命名作品";
  const initSummary = String(opts.summary || "").trim();
  const initMarkdown = String(opts.markdown || "");
  const initWechatHtml = String(opts.wechatHtml || "");
  const initPlain = defaultPlainBody(initMarkdown, opts.plainText);
  const initTags = Array.isArray(opts.tags) ? opts.tags.filter(Boolean) : [];

  const visibleDefs = Array.isArray(opts.allowedTargets) && opts.allowedTargets.length
    ? PLATFORM_DEFS.filter((d) => opts.allowedTargets.includes(d.id))
    : (opts.source === "article"
        ? PLATFORM_DEFS.filter((d) => ["handraw_web", "weixin", "x_article", "x_post"].includes(d.id))
        : (opts.source === "post" || opts.source === "canvas_xhs"
            ? PLATFORM_DEFS.filter((d) => ["xiaohongshu", "x_post", "handraw_web"].includes(d.id))
            : PLATFORM_DEFS));
  const visibleIds = new Set(visibleDefs.map((d) => d.id));

  const fallbackTargets = Array.isArray(opts.defaultTargets) && opts.defaultTargets.length
    ? opts.defaultTargets
    : (opts.source === "canvas_xhs" || opts.source === "post"
        ? ["xiaohongshu"]
        : ["handraw_web", "weixin", "x_article"]);
  const selected = new Set(loadSavedPublishTargets(opts.source, visibleIds, fallbackTargets));

  let statusData = { connected: false, platforms: {} };
  let statusLoaded = false;
  let guideExpanded = false;
  let activeJob = null;
  let running = false;
  let unsubEvents = null;
  let jobPollTimer = null;
  const bufferedJobStates = new Map();

  // Handraw community publish metadata (content editing stays in the Note / Article editor, #284; live boards #297)
  let handrawBoards = DEFAULT_HANDRAW_BOARDS.slice();
  let handrawBoard = loadSavedHandrawBoard(handrawBoards[0].id);
  if (!handrawBoards.some((b) => b.id === handrawBoard)) {
    handrawBoard = handrawBoards[0].id;
  }
  let handrawPrice = 0;

  // WeChat MP typesetting choice (#308): combines optional AI HTML structure with any theme skin
  const wxTypeset = opts.wechatTypeset || null;
  const wxThemes = getAllTypesetThemes();
  const wxAiMeta = wxTypeset?.aiHtmlMeta || null;
  let weixinAuthor = loadSavedWeixinAuthor();
  let weixinPreviewOpen = false;
  let weixinUseAiHtml = Boolean(wxAiMeta && (wxTypeset?.preferAiHtml || wxAiMeta.activeInStage));
  let weixinLayoutChoice = (() => {
    if (wxTypeset?.defaultThemeId && wxThemes.some((t) => t.id === wxTypeset.defaultThemeId)) {
      return wxTypeset.defaultThemeId;
    }
    const saved = loadSavedWeixinLayout();
    if (saved === "__raw__" && !weixinUseAiHtml) return "__raw__";
    if (saved && wxThemes.some((t) => t.id === saved)) return saved;
    const tsCfg = loadTypesetConfig();
    if (tsCfg.themeId && wxThemes.some((t) => t.id === tsCfg.themeId)) return tsCfg.themeId;
    return wxThemes[0]?.id || "editorial_paper";
  })();

  const resolveWeixinLayoutSpec = () => {
    if (weixinLayoutChoice === "__raw__" && !weixinUseAiHtml) {
      return { mode: "raw", themeId: "" };
    }
    const themeId = weixinLayoutChoice && weixinLayoutChoice !== "__raw__"
      ? weixinLayoutChoice
      : (wxThemes[0]?.id || "editorial_paper");
    if (weixinUseAiHtml && wxAiMeta) {
      return { mode: "ai_html", themeId };
    }
    return { mode: "theme", themeId };
  };

  const statusBar = el("div", { class: "pub-status-bar" });
  const dupWarnLine = el("div", {
    class: "muted hidden",
    style: { fontSize: "11.5px", lineHeight: "1.45", padding: "0 2px", color: "var(--warn, #9a6700)" },
  });
  const guideHost = el("div", { class: "pub-guide-host hidden" });
  const platformGrid = el("div", { class: "pub-plat-grid" });
  const tuningBox = el("div", { class: "pub-tuning-box" });
  const progressBox = el("div", { class: "pub-progress-box hidden" });
  const submitBtn = el("button", { type: "button", class: "btn btn-primary" }, "🚀 开始发布 / 存草稿");

  const inlineGuide = createPublisherGuidePanel({
    getInfo: () => statusData,
    onInfoUpdate: (patch) => {
      statusData = { ...statusData, ...patch };
    },
    onCollapse: () => {
      guideExpanded = false;
      renderGuideHost();
      renderStatusBar();
    },
    showHeader: true,
  });
  guideHost.appendChild(inlineGuide.el);

  const renderGuideHost = (highlight = false) => {
    const show = !statusData.connected && guideExpanded;
    guideHost.classList.toggle("hidden", !show);
    if (show) {
      inlineGuide.sync();
      if (highlight) {
        guideHost.classList.remove("is-highlight");
        void guideHost.offsetWidth;
        guideHost.classList.add("is-highlight");
        try { guideHost.scrollIntoView({ behavior: "smooth", block: "nearest" }); } catch {}
      }
    }
  };

  const revealInstallGuide = () => {
    if (statusData.connected) {
      openPublisherSetupModal(statusData, { stacked: true });
      return;
    }
    guideExpanded = true;
    renderStatusBar();
    renderGuideHost(true);
  };

  const renderStatusBar = () => {
    clear(statusBar);
    const connected = Boolean(statusData.connected);
    const pill = el("span", { class: "pub-conn-pill " + (connected ? "is-on" : "is-off") },
      !statusLoaded
        ? "⏳ 正在检测浏览器发布助手连接状态…"
        : (connected
            ? `🟢 发布助手已连接${statusData.extensionVersion ? ` (v${statusData.extensionVersion})` : ""}`
            : "🟡 浏览器发布助手未连接（手绘风社区仍可直接 API 发布）")
    );
    const rightBtns = el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
      connected
        ? el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: async () => {
              try {
                toast("正在检测各平台登录状态…");
                statusData = await api("POST", "/api/publisher/check-auth", {});
                renderStatusBar();
                renderPlatforms();
              } catch (e) { toast(e?.message || "检测失败"); }
            },
          }, "刷新登录态")
        : null,
      connected
        ? el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => openPublisherSetupModal(statusData, { stacked: true }),
          }, "安装 / 排障")
        : null,
      !connected ? el("button", {
        type: "button",
        class: "btn btn-sm" + (guideExpanded ? "" : " btn-primary"),
        onClick: () => {
          guideExpanded = !guideExpanded;
          renderStatusBar();
          renderGuideHost(guideExpanded);
        },
      }, guideExpanded ? "收起安装引导" : "📖 安装引导") : null,
      !connected ? el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: async () => {
          statusData = await api("GET", "/api/publisher/status").catch(() => statusData);
          statusLoaded = true;
          if (statusData.connected) guideExpanded = false;
          renderStatusBar();
          renderGuideHost();
          renderPlatforms();
          toast(statusData.connected ? "已连上浏览器发布助手" : "暂未检测到扩展连接，请按引导拖入加载");
        },
      }, "🔄 重检连接") : null
    );
    statusBar.append(pill, rightBtns);
    const dw = String(statusData.duplicateWarning || "").trim();
    if (dw) {
      dupWarnLine.textContent = `ℹ️ ${dw}`;
      dupWarnLine.classList.remove("hidden");
    } else {
      dupWarnLine.textContent = "";
      dupWarnLine.classList.add("hidden");
    }
  };

  const renderTuning = () => {
    clear(tuningBox);
    const blocks = [];
    if (selected.has("handraw_web")) {
      const boardSel = el("select", {
        class: "input",
        onChange: (e) => {
          handrawBoard = e.target.value;
          saveHandrawBoard(handrawBoard);
        },
      }, ...handrawBoards.map((b) => el("option", {
        value: b.id,
        selected: handrawBoard === b.id,
        title: b.desc || "",
      }, b.visibility === "private" ? `${b.label}（私密）` : b.label)));
      const priceIn = el("input", {
        class: "input",
        type: "number",
        min: "0",
        max: "100",
        value: String(handrawPrice),
        style: { width: "90px" },
        onInput: (e) => { handrawPrice = Math.max(0, Math.min(100, Number(e.target.value) || 0)); },
      });
      blocks.push(el("div", { class: "pub-tune-card" },
        el("div", { class: "pub-tune-title" }, "🎨 手绘风社区设置（官方 API 直发）"),
        el("div", { class: "row", style: { gap: "10px", flexWrap: "wrap", alignItems: "center" } },
          el("label", { class: "row", style: { gap: "6px", fontSize: "12px" } }, "板块", boardSel),
          el("label", { class: "row", style: { gap: "6px", fontSize: "12px" } }, "积分定价（0=免费）", priceIn)
        )
      ));
    }

    const wantRichLayout = selected.has("weixin") || selected.has("handraw_web");
    if (wantRichLayout && (opts.source === "article" || typeof opts.buildWechatHtml === "function")) {
      const bothRich = selected.has("weixin") && selected.has("handraw_web");
      const layoutCardTitle = bothRich
        ? "🎨 公众号 & 手绘风论坛排版样式"
        : (selected.has("weixin") ? "💬 微信公众号排版设置" : "🎨 手绘风论坛排版样式（兼容公众号 HTML）");
      const curSpec = resolveWeixinLayoutSpec();
      const curThemeObj = wxThemes.find((t) => t.id === curSpec.themeId) || null;
      const swatchDot = el("span", {
        class: "pub-wx-swatch-dot",
        style: {
          background: curSpec.mode === "raw" ? "#07c160" : (curThemeObj?.accent || "#c84b31"),
        },
      });
      const aiModeRow = wxAiMeta ? el("div", { class: "ic-ts-seg", style: { marginTop: "6px" } },
        el("button", {
          type: "button",
          class: "ic-ts-seg-btn" + (weixinUseAiHtml ? " is-active" : ""),
          onClick: () => {
            weixinUseAiHtml = true;
            if (weixinLayoutChoice === "__raw__") {
              weixinLayoutChoice = wxThemes[0]?.id || "editorial_paper";
            }
            renderTuning();
          },
        }, `✨ AI 版式（${wxAiMeta.themeName || "AI 定制"}）× 下方皮肤`),
        el("button", {
          type: "button",
          class: "ic-ts-seg-btn" + (!weixinUseAiHtml ? " is-active" : ""),
          onClick: () => {
            weixinUseAiHtml = false;
            renderTuning();
          },
        }, "📄 标准主题排版")
      ) : null;

      const layoutSel = el("select", {
        class: "input",
        style: { minWidth: "210px", flex: "1 1 210px" },
        "aria-label": "选择文章排版主题皮肤",
        onChange: (e) => {
          weixinLayoutChoice = e.target.value;
          saveWeixinLayout(weixinLayoutChoice);
          if (weixinLayoutChoice !== "__raw__") {
            saveTypesetConfig({ themeId: weixinLayoutChoice, accentOverride: "" });
            opts.onThemeChange?.(weixinLayoutChoice);
          } else {
            weixinUseAiHtml = false;
          }
          renderTuning();
        },
      });
      wxThemes.forEach((t) => {
        const prefix = t.isCustom ? "★ " : "";
        layoutSel.appendChild(el("option", {
          value: t.id,
          selected: curSpec.themeId === t.id,
        }, `${prefix}${t.name}${t.desc ? ` · ${t.desc}` : ""}`));
      });
      if (!weixinUseAiHtml) {
        layoutSel.appendChild(el("option", {
          value: "__raw__",
          selected: curSpec.mode === "raw",
        }, selected.has("weixin") ? "原生简洁模式（无额外装饰）" : "简洁原生排版（不使用额外样式皮肤）"));
      }

      const authorIn = selected.has("weixin") ? el("input", {
        class: "input",
        type: "text",
        placeholder: "作者（选填）",
        value: weixinAuthor,
        style: { width: "120px" },
        onInput: (e) => {
          weixinAuthor = e.target.value;
          saveWeixinAuthor(weixinAuthor);
        },
      }) : null;

      const previewHost = el("div", { class: "pub-wx-preview" + (weixinPreviewOpen ? "" : " hidden") });
      if (weixinPreviewOpen && typeof opts.buildWechatPreviewHtml === "function") {
        const previewHtml = opts.buildWechatPreviewHtml(curSpec);
        const mount = el("div", { class: "pub-wx-preview-sheet" });
        mount.innerHTML = previewHtml || "<p style='padding:16px;color:#888;'>暂无正文可预览</p>";
        previewHost.appendChild(mount);
      }

      blocks.push(el("div", { class: "pub-tune-card" },
        el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px", flexWrap: "wrap" } },
          el("div", { class: "pub-tune-title", style: { margin: "0" } }, layoutCardTitle),
          el("div", { class: "row", style: { gap: "6px" } },
            typeof opts.buildWechatPreviewHtml === "function" ? el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: () => {
                weixinPreviewOpen = !weixinPreviewOpen;
                renderTuning();
              },
            }, weixinPreviewOpen ? "收起预览" : "👁 预览排版") : null,
            typeof opts.onOpenTypeset === "function" ? el("button", {
              type: "button",
              class: "btn btn-sm",
              title: "进入排版台自定义排版 Skill 或使用 AI 辅助排版",
              onClick: () => {
                closeModal();
                opts.onOpenTypeset();
              },
            }, "🎨 排版台 / AI 排版") : null
          )
        ),
        aiModeRow,
        el("div", { class: "row", style: { gap: "8px", flexWrap: "wrap", alignItems: "center", marginTop: "6px" } },
          el("label", { class: "row", style: { gap: "6px", fontSize: "12px", flex: "1 1 240px", alignItems: "center" } },
            swatchDot,
            weixinUseAiHtml ? "叠加皮肤" : "排版主题",
            layoutSel
          ),
          authorIn ? el("label", { class: "row", style: { gap: "6px", fontSize: "12px", alignItems: "center" } }, "作者", authorIn) : null
        ),
        previewHost
      ));
    }

    if (blocks.length) {
      tuningBox.classList.remove("hidden");
      tuningBox.append(...blocks);
    } else {
      tuningBox.classList.add("hidden");
    }
  };

  const renderPlatforms = () => {
    clear(platformGrid);
    const plats = statusData.platforms || {};
    const connected = Boolean(statusData.connected);

    for (const def of visibleDefs) {
      const auth = plats[def.authKey] || {};
      const disabled = def.needsExtension && !connected;
      if (disabled && selected.has(def.id)) {
        // Keep selection visual clear, only block submit if user doesn't connect.
      }
      const isChecked = selected.has(def.id);
      const chk = el("input", {
        type: "checkbox",
        checked: isChecked,
        disabled: running,
        onChange: () => {
          if (chk.checked) selected.add(def.id);
          else selected.delete(def.id);
          savePublishTargets(opts.source, selected);
          renderPlatforms();
          renderTuning();
          syncSubmitBtn();
        },
      });

      let authEl;
      if (!def.needsExtension) {
        authEl = auth.isAuthenticated
          ? el("span", { class: "pub-auth-ok" }, `✓ ${auth.username || "客户端已登录"}`)
          : el("span", { class: "pub-auth-warn" }, "需先登录手绘风账号");
      } else if (!connected) {
        authEl = el("button", {
          type: "button",
          class: "btn-link-inline",
          onClick: (e) => {
            e.preventDefault();
            e.stopPropagation();
            revealInstallGuide();
          },
        }, "需安装发布助手 · 查看 3 步引导 ↑");
      } else if (auth.isAuthenticated) {
        authEl = el("span", { class: "pub-auth-ok" }, `✓ ${auth.username || "已登录"}`);
      } else {
        authEl = el("button", {
          type: "button",
          class: "btn-link-inline",
          onClick: (e) => {
            e.preventDefault();
            e.stopPropagation();
            openExternalURL(auth.loginUrl || def.loginUrl);
          },
        }, "未登录 · 去登录 ↗");
      }

      const card = el("label", {
        class: "pub-plat-card" + (isChecked ? " is-selected" : "") + (disabled ? " is-dim" : ""),
      },
        chk,
        el("div", { class: "pub-plat-body" },
          el("div", { class: "pub-plat-top" },
            el("span", { class: "pub-plat-name" }, `${def.icon} ${def.name}`),
            el("span", { class: "pub-plat-badge" }, def.badge)
          ),
          el("div", { class: "pub-plat-sub" }, authEl)
        )
      );
      platformGrid.appendChild(card);
    }
    syncSubmitBtn();
  };

  const syncSubmitBtn = () => {
    const targets = Array.from(selected);
    submitBtn.disabled = running || targets.length === 0;
    submitBtn.textContent = running
      ? "⏳ 正在同步…"
      : (targets.length ? `🚀 同步到 ${targets.length} 个平台` : "请至少勾选 1 个平台");
  };

  const renderProgress = () => {
    if (!activeJob) {
      progressBox.classList.add("hidden");
      return;
    }
    progressBox.classList.remove("hidden");
    clear(progressBox);
    progressBox.appendChild(el("div", { class: "pub-tune-title", style: { marginBottom: "6px" } }, "同步进度与结果"));

    for (const pid of activeJob.targets || []) {
      const def = PLATFORM_DEFS.find((d) => d.id === pid) || { icon: "📤", name: pid };
      const r = (activeJob.results || {})[pid] || { status: "pending", message: "等待中…" };
      const url = r.draftUrl || r.postUrl || "";
      const stIcon = r.status === "done" ? "✅" : (r.status === "error" ? "❌" : "⏳");

      const row = el("div", { class: "pub-prog-row is-" + (r.status || "pending") },
        el("div", { class: "pub-prog-main" },
          el("span", { class: "pub-prog-name" }, `${stIcon} ${def.icon} ${def.name}`),
          el("span", { class: "pub-prog-msg" }, r.error || r.message || (r.status === "done" ? "已完成" : "处理中…"))
        ),
        el("div", { class: "row", style: { gap: "6px", flexShrink: "0" } },
          url ? el("button", {
            type: "button",
            class: "btn btn-sm btn-primary",
            onClick: () => openExternalURL(url),
          }, r.draftOnly ? "打开草稿箱 ↗" : "查看帖子 ↗") : null,
          r.status === "error" ? el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => runPublish([pid]),
          }, "重试") : null
        )
      );
      progressBox.appendChild(row);
    }
  };

  const stopJobPoll = () => {
    if (jobPollTimer) {
      clearInterval(jobPollTimer);
      jobPollTimer = null;
    }
  };

  const applyJobState = (nextJob) => {
    if (!nextJob) return;
    activeJob = nextJob;
    renderProgress();
    if (activeJob.status !== "running") {
      running = false;
      stopJobPoll();
      syncSubmitBtn();
    }
  };

  const startJobPoll = (jobId) => {
    stopJobPoll();
    if (!jobId) return;
    jobPollTimer = setInterval(() => {
      if (!body.isConnected || !running || !activeJob || activeJob.jobId !== jobId) {
        stopJobPoll();
        return;
      }
      api("GET", `/api/publisher/jobs/${encodeURIComponent(jobId)}`).then((r) => {
        if (!body.isConnected || !activeJob || activeJob.jobId !== jobId) return;
        if (r?.job) applyJobState(r.job);
      }).catch(() => {});
    }, 2000);
  };

  const runPublish = async (overrideTargets = null) => {
    const targets = overrideTargets || Array.from(selected);
    if (!targets.length) {
      toast("请至少勾选一个目标平台");
      return;
    }
    if (!overrideTargets) {
      savePublishTargets(opts.source, selected);
    }
    const needsExt = targets.some((t) => t !== "handraw_web");
    if (needsExt && !statusData.connected) {
      revealInstallGuide();
      toast("请先按上方 3 步安装引导加载「手绘风多平台发布助手」浏览器插件");
      return;
    }
    if (targets.includes("xiaohongshu") && media.length === 0) {
      toast("小红书图文至少需要 1 张已生成图片");
      return;
    }
    running = true;
    stopJobPoll();
    syncSubmitBtn();
    try {
      const cleanTags = initTags.map((t) => String(t).replace(/^[#＃]+/, "").trim()).filter(Boolean);
      const xhsTitle = defaultXhsTitle(initTitle);
      const xhsBody = Array.from(initPlain).slice(0, 960).join("");
      const xPostText = [initTitle, Array.from(initPlain).slice(0, 200).join("")].filter(Boolean).join("\n\n");
      const finalWechatHtml = typeof opts.buildWechatHtml === "function"
        ? String(opts.buildWechatHtml(resolveWeixinLayoutSpec()) || "")
        : initWechatHtml;
      const res = await api("POST", "/api/publisher/jobs", {
        source: opts.source || "article",
        title: initTitle,
        summary: initSummary,
        markdown: initMarkdown,
        wechatHtml: finalWechatHtml,
        plainText: initPlain,
        tags: cleanTags,
        targets,
        media: media.map((m, idx) => ({
          path: m.path,
          role: m.role || (idx === 0 ? "cover" : "inline"),
          filename: m.filename || "",
          placeholder: m.placeholder || `local://${idx}`,
        })),
        overrides: {
          handraw_web: { category: handrawBoard, price: handrawPrice },
          weixin: {
            author: weixinAuthor.trim(),
            layout: weixinLayoutChoice,
          },
          xiaohongshu: { title: xhsTitle, content: xhsBody, tags: cleanTags },
          x_post: { text: xPostText },
        },
      });
      const initialJob = res.job;
      const buffered = initialJob?.jobId ? bufferedJobStates.get(initialJob.jobId) : null;
      if (initialJob?.jobId) bufferedJobStates.delete(initialJob.jobId);
      applyJobState(buffered || initialJob);
      if (activeJob && activeJob.status === "running") {
        startJobPoll(activeJob.jobId);
      }
    } catch (e) {
      running = false;
      stopJobPoll();
      syncSubmitBtn();
      toast(e?.message || "发起发布任务失败");
    }
  };

  const needsArticleCoverConfirm = () => {
    if ((opts.source || "article") !== "article") return false;
    if (typeof opts.hasCover === "boolean") return !opts.hasCover;
    return media.length === 0 || !media.some((m) => m.role === "cover");
  };

  const confirmMissingCoverAndPublish = (overrideTargets = null) => {
    if (!needsArticleCoverConfirm()) {
      void runPublish(overrideTargets);
      return;
    }
    const noMediaAtAll = media.length === 0;
    const msgText = noMediaAtAll
      ? "当前文章还没有配封面（也暂无任何配图），发布到公众号、X 或社区时将缺少封面展示。是否确定继续发布？"
      : "当前文章还没有专门配封面（将临时使用正文首图作为默认封面）。是否确定继续发布？";
    let confirmDlg = null;
    const confirmBody = el("div", { class: "col", style: { gap: "8px" } },
      el("p", { style: { margin: 0, fontSize: "13px", lineHeight: "1.6" } }, msgText)
    );
    confirmDlg = showStackedModal("⚠️ 文章还没有配封面", confirmBody, [
      el("button", {
        type: "button",
        class: "btn",
        onClick: () => {
          confirmDlg?.close?.();
          if (typeof opts.onAddCover === "function") {
            closeModal();
            opts.onAddCover();
          }
        },
      }, typeof opts.onAddCover === "function" ? "去配封面" : "返回修改"),
      el("button", {
        type: "button",
        class: "btn btn-primary",
        onClick: () => {
          confirmDlg?.close?.();
          void runPublish(overrideTargets);
        },
      }, "确定发布"),
    ]);
  };

  submitBtn.addEventListener("click", () => confirmMissingCoverAndPublish(null));

  const plainLen = Array.from(initPlain).length;
  const plainSnippet = plainLen > 0
    ? (plainLen > 72 ? `${Array.from(initPlain).slice(0, 72).join("")}…` : initPlain)
    : "";
  const summaryParts = [
    plainLen > 0 ? `已带入正文 ${plainLen} 字` : "无正文",
    initTags.length > 0 ? `${initTags.length} 个话题` : "",
    `${media.length} 张配图`,
    "外部平台仅写入草稿箱，绝不自动群发",
  ].filter(Boolean);

  const missingCoverNotice = needsArticleCoverConfirm()
    ? el("div", {
        class: "badge",
        style: {
          alignSelf: "flex-start",
          marginTop: "2px",
          background: "color-mix(in srgb, #d97706 12%, var(--surface))",
          borderColor: "color-mix(in srgb, #d97706 35%, var(--line))",
          color: "#9a5404",
          fontSize: "11.5px",
        },
      }, media.length === 0 ? "⚠️ 文章还没有配封面" : "⚠️ 尚未设置专门封面（将使用正文首图）")
    : null;

  const body = el("div", { class: "col pub-modal-body", style: { gap: "10px" } },
    el("div", { class: "pub-summary-line" },
      el("strong", null, initTitle),
      plainSnippet ? el("div", { class: "pub-summary-preview muted" }, plainSnippet) : null,
      el("span", { class: "muted", style: { fontSize: "11.5px" } }, summaryParts.join(" · ")),
      missingCoverNotice
    ),
    statusBar,
    dupWarnLine,
    guideHost,
    platformGrid,
    tuningBox,
    progressBox
  );

  const cleanup = () => {
    stopJobPoll();
    if (typeof unsubEvents === "function") {
      unsubEvents();
      unsubEvents = null;
    }
  };

  unsubEvents = onEvent((msg) => {
    if (!body.isConnected) {
      cleanup();
      return;
    }
    if (msg?.type !== "publisher") return;
    const ev = msg.data || {};
    if (ev.event === "connected" || ev.event === "disconnected" || ev.event === "auth_updated") {
      const wasConnected = Boolean(statusData.connected);
      api("GET", "/api/publisher/status").then((s) => {
        statusData = s || statusData;
        statusLoaded = true;
        if (statusData.connected) {
          guideExpanded = false;
          if (!wasConnected && ev.event === "connected") {
            toast("🎉 浏览器发布助手已连接，正在检测平台登录状态…");
            api("POST", "/api/publisher/check-auth", {}).then((fresh) => {
              if (!body.isConnected) return;
              statusData = fresh || statusData;
              renderStatusBar();
              renderGuideHost();
              renderPlatforms();
            }).catch(() => {});
          }
        }
        renderStatusBar();
        renderGuideHost();
        renderPlatforms();
      }).catch(() => {});
    } else if (ev.event === "job_progress" && ev.jobId && ev.job) {
      if (activeJob && ev.jobId === activeJob.jobId) {
        applyJobState(ev.job);
      } else {
        bufferedJobStates.set(ev.jobId, ev.job);
      }
    }
  });

  const modalTitle = opts.source === "article"
    ? "🚀 发布文章（公众号 · X · 手绘风）"
    : (opts.source === "post" || opts.source === "canvas_xhs"
        ? "🚀 发布笔记（小红书草稿箱 · X · 手绘风）"
        : "🚀 发布与多平台草稿同步");
  showModal(modalTitle, body, [
    el("button", { type: "button", class: "btn", onClick: () => { cleanup(); closeModal(); } }, "关闭"),
    submitBtn,
  ], {
    onClose: cleanup,
  });

  renderStatusBar();
  renderGuideHost();
  renderPlatforms();
  renderTuning();

  // Fetch live Handraw forum boards asynchronously (#297).
  api("GET", "/api/publisher/handraw-boards").then((res) => {
    if (!body.isConnected) return;
    const list = Array.isArray(res?.items) ? res.items.filter((x) => x && x.id) : [];
    if (list.length > 0) {
      handrawBoards = list;
      const savedBoard = loadSavedHandrawBoard("");
      if (savedBoard && handrawBoards.some((b) => b.id === savedBoard)) {
        handrawBoard = savedBoard;
      } else if (!handrawBoards.some((b) => b.id === handrawBoard)) {
        handrawBoard = handrawBoards[0].id;
      }
      renderTuning();
    }
  }).catch(() => {});

  // Fetch live broker status asynchronously.
  try {
    statusData = await api("GET", "/api/publisher/status");
    statusLoaded = true;
    guideExpanded = !statusData.connected;
    renderStatusBar();
    renderGuideHost();
    renderPlatforms();
    if (statusData.connected) {
      api("POST", "/api/publisher/check-auth", {}).then((fresh) => {
        if (!body.isConnected) return;
        statusData = fresh || statusData;
        renderStatusBar();
        renderGuideHost();
        renderPlatforms();
      }).catch(() => {});
    }
  } catch {
    statusLoaded = true;
    guideExpanded = true;
    renderStatusBar();
    renderGuideHost();
  }
}
