import { api, bindRemoteImgRetry, clear, closeModal, confirmModal, copyText, el, inkFeedback, invalidateApiCache, openURL, pulseAnchor, showModal, toast } from "../api.js";
import { masonry } from "../masonry.js";
import { openLayoutEditorModal, openStyleEditorModal } from "./resource-editor.js";

const BATCH_SIZE = 36;
const WINDOW_MAX_ITEMS = 360;

function formatBytes(n) {
  const b = Number(n || 0);
  if (!Number.isFinite(b) || b <= 0) return "0 KB";
  if (b < 1024 * 1024) return `${Math.max(1, Math.round(b / 1024))} KB`;
  return `${(b / (1024 * 1024)).toFixed(1)} MB`;
}

function getScrollHost() {
  return document.getElementById("main") || document.scrollingElement || document.documentElement;
}

function scrollStageTop() {
  const main = document.getElementById("main");
  if (!main) return;
  const reduced = window.matchMedia?.("(prefers-reduced-motion: reduce)")?.matches;
  try {
    main.scrollTo({ top: 0, behavior: reduced ? "auto" : "smooth" });
  } catch {
    main.scrollTop = 0;
  }
}

function nextRandomSeed() {
  return (Date.now() % 1000000000) + Math.floor(Math.random() * 9973) + 1;
}

const packState = {
  packId: "all", // "all" | specific packId
  type: "", // "" | "case" | "template"
  category: "",
  model: "",
  tag: "",
  q: "",
  sort: "", // "" | "random"
  seed: nextRandomSeed(),
  onlyFavorited: false,
  includeSensitive: false,
  windowStart: 0, // segment start offset (0, 360, 720...) to keep DOM <= 360 cards
  showAllCats: false,
  showAllTags: false,
};

let activeTabCleanup = null;

function isEditableElement(node) {
  if (!node || typeof node !== "object") return false;
  const tag = String(node.tagName || "").toUpperCase();
  if (tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT") return true;
  if (node.isContentEditable) return true;
  if (typeof node.closest === "function" && node.closest('[contenteditable="true"], [contenteditable=""]')) {
    return true;
  }
  return false;
}

function applySlotsToPrompt(basePrompt, slots, values) {
  let out = String(basePrompt || "");
  if (!Array.isArray(slots) || !slots.length) return out;
  for (const s of slots) {
    const token = s?.token || s?.defaultValue || "";
    const defVal = String(s?.defaultValue || "").trim();
    const curVal = String(values[s.key] ?? "").trim();
    if (!token) continue;
    const replacement = curVal || (defVal && defVal !== token ? defVal : "");
    if (!replacement || replacement === token) continue;
    if (out.includes(token)) {
      out = out.split(token).join(replacement);
    }
  }
  return out;
}

function renderHighlightedPrompt(container, basePrompt, slots, values) {
  clear(container);
  const text = String(basePrompt || "");
  if (!text) {
    container.appendChild(el("span", { class: "muted" }, "该条目暂无正文提示词"));
    return;
  }
  if (!Array.isArray(slots) || !slots.length) {
    container.textContent = text;
    return;
  }
  const tokenMap = new Map();
  const escaped = [];
  for (const s of slots) {
    const tok = s?.token || s?.defaultValue || "";
    if (!tok || tokenMap.has(tok)) continue;
    tokenMap.set(tok, s);
    escaped.push(tok.replace(/[.*+?^${}()|[\]\\]/g, "\\$&"));
  }
  if (!escaped.length) {
    container.textContent = text;
    return;
  }
  const re = new RegExp(`(${escaped.join("|")})`, "g");
  const parts = text.split(re);
  parts.forEach((part) => {
    const s = tokenMap.get(part);
    if (!s) {
      container.appendChild(document.createTextNode(part));
      return;
    }
    const defVal = String(s.defaultValue || "").trim();
    const custom = String(values[s.key] ?? "").trim();
    const isFilled = Boolean(custom && custom !== part && custom !== defVal);
    const display = isFilled ? custom : (defVal && defVal !== part ? defVal : part);
    container.appendChild(el("mark", {
      class: "pp-slot-mark" + (isFilled ? " is-filled" : ""),
      title: `${s.label || s.key}`,
    }, display));
  });
}

function openImageLightbox(src, title) {
  if (!src) return;
  const body = el("div", { class: "pp-lightbox-wrap" },
    bindRemoteImgRetry(el("img", { src, alt: title || "", class: "pp-lightbox-img" }))
  );
  showModal(title || "原图预览", body, [
    el("button", { type: "button", class: "btn", onClick: closeModal }, "关闭"),
  ], { className: "modal-wide", stacked: true });
}

export async function openPromptPackDetailModal(packId, itemId, ctx, { onFavoriteChanged, onSavedToVault } = {}) {
  const host = el("div", { class: "col", style: { gap: "12px", minHeight: "220px", justifyContent: "center" } },
    el("p", { class: "muted", style: { textAlign: "center" } }, "正在加载提示词详情…")
  );
  showModal("提示词详情", host, [
    el("button", { type: "button", class: "btn", onClick: closeModal }, "关闭"),
  ], { className: "modal-wide" });

  let data;
  try {
    data = await api("GET", `/api/prompt-packs/${encodeURIComponent(packId)}/items/${encodeURIComponent(itemId)}`);
  } catch (e) {
    clear(host);
    host.appendChild(el("p", { class: "muted" }, `加载失败：${e?.message || e}`));
    return;
  }
  if (!host.isConnected) return;

  const item = data.item || {};
  const pack = data.pack || {};
  let favorited = Boolean(item.favorited);
  let langMode = "orig"; // orig | zh
  let promptZh = String(item.promptZh || "").trim();
  const slots = Array.isArray(item.slots) ? item.slots : [];
  const slotValues = {};
  slots.forEach((s) => { slotValues[s.key] = ""; });

  const isTemplate = item.type === "template";
  const imgUrl = item.imageUrl || "";
  const thumbUrl = item.thumbUrl || imgUrl;

  const promptPre = el("div", { class: "pp-prompt-pre" });

  const getCurrentBasePrompt = () => (langMode === "zh" && promptZh ? promptZh : (item.prompt || ""));
  const getFinalPrompt = () => applySlotsToPrompt(getCurrentBasePrompt(), slots, slotValues);

  const syncPromptView = () => {
    renderHighlightedPrompt(promptPre, getCurrentBasePrompt(), slots, slotValues);
  };
  syncPromptView();

  // Left media column
  const imgEl = imgUrl
    ? bindRemoteImgRetry(el("img", {
        src: imgUrl,
        alt: item.title || "",
        class: "pp-detail-img",
        onClick: () => openImageLightbox(imgUrl, item.title),
        onError: (ev) => {
          if (thumbUrl && thumbUrl !== imgUrl && !ev.currentTarget.dataset.triedThumbFallback) {
            ev.currentTarget.dataset.triedThumbFallback = "1";
            ev.currentTarget.src = thumbUrl;
          }
        },
      }))
    : null;

  const detailAttribution = String(pack.attribution || "").trim();
  const mediaCol = el("div", { class: "pp-detail-media col" },
    imgEl
      ? el("div", { class: "pp-detail-img-frame", title: "点击放大查看原图" },
          imgEl,
          el("span", { class: "pp-detail-zoom-hint" }, "点击放大")
        )
      : el("div", { class: "pp-detail-img-empty" }, isTemplate ? "✦ 结构化提示词模板" : "纯文本提示词"),
    el("div", { class: "pp-detail-attrib row" },
      el("span", { class: "muted" },
        [
          pack.name ? `库：${pack.name}` : "",
          item.author ? `作者：${item.author}` : "",
          pack.license ? `协议：${pack.license}` : "",
        ].filter(Boolean).join(" · ")
      ),
      el("div", { class: "row", style: { gap: "6px" } },
        item.sourceUrl ? el("button", { type: "button", class: "btn btn-sm", onClick: () => openURL(item.sourceUrl) }, "原帖 ↗") : null,
        item.githubUrl && item.githubUrl !== item.sourceUrl
          ? el("button", { type: "button", class: "btn btn-sm", onClick: () => openURL(item.githubUrl) }, "GitHub ↗")
          : null
      )
    ),
    detailAttribution
      ? el("p", {
          class: "muted",
          style: { margin: "0", fontSize: "11.5px", lineHeight: "1.45" },
        }, `署名说明：${detailAttribution}`)
      : null
  );

  // Favorite button
  const favBtn = el("button", {
    type: "button",
    class: "btn btn-sm" + (favorited ? " pp-btn-fav-active" : ""),
    onClick: async () => {
      if (favBtn.disabled) return;
      favBtn.disabled = true;
      const prev = favorited;
      favorited = !prev;
      favBtn.textContent = favorited ? "♥ 已收藏" : "♡ 收藏";
      favBtn.classList.toggle("pp-btn-fav-active", favorited);
      try {
        const res = await api("POST", `/api/prompt-packs/${encodeURIComponent(packId)}/items/${encodeURIComponent(itemId)}/favorite`, { favorited });
        favorited = Boolean(res?.favorited);
        favBtn.textContent = favorited ? "♥ 已收藏" : "♡ 收藏";
        favBtn.classList.toggle("pp-btn-fav-active", favorited);
        onFavoriteChanged?.(packId, itemId, favorited);
        if (favorited) inkFeedback("已收藏", { icon: "heart", tone: "seal" });
        else pulseAnchor(null, "muted");
      } catch (e) {
        favorited = prev;
        favBtn.textContent = favorited ? "♥ 已收藏" : "♡ 收藏";
        favBtn.classList.toggle("pp-btn-fav-active", favorited);
        toast(e?.message || "操作失败");
      } finally {
        favBtn.disabled = false;
      }
    },
  }, favorited ? "♥ 已收藏" : "♡ 收藏");

  // Translate / language switch
  const langToggleBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    onClick: async () => {
      if (langMode === "zh") {
        langMode = "orig";
        langToggleBtn.textContent = promptZh ? "切到中文" : "✨ AI 翻译";
        syncPromptView();
        return;
      }
      if (promptZh) {
        langMode = "zh";
        langToggleBtn.textContent = "查看原文";
        syncPromptView();
        return;
      }
      langToggleBtn.disabled = true;
      langToggleBtn.textContent = "翻译中…";
      try {
        const res = await api("POST", `/api/prompt-packs/${encodeURIComponent(packId)}/items/${encodeURIComponent(itemId)}/translate`, {});
        promptZh = String(res?.promptZh || "").trim();
        if (promptZh) {
          langMode = "zh";
          langToggleBtn.textContent = "查看原文";
          syncPromptView();
          toast(res?.cached ? "已载入本机翻译缓存" : "翻译完成并已缓存到本机");
        } else {
          langToggleBtn.textContent = "✨ AI 翻译";
        }
      } catch (e) {
        langToggleBtn.textContent = "✨ AI 翻译";
        toast(e?.message || "翻译失败，请先在设置中配置文本模型");
      } finally {
        langToggleBtn.disabled = false;
      }
    },
  }, promptZh ? "切到中文" : "✨ AI 翻译");

  // Interactive variable slots section
  let slotsBox = null;
  if (slots.length > 0) {
    const grid = el("div", { class: "pp-slots-grid" });
    slots.forEach((s) => {
      const inp = el("input", {
        type: "text",
        class: "input pp-slot-input",
        placeholder: (s.defaultValue && s.defaultValue !== s.token)
          ? `默认：${s.defaultValue}`
          : `替换 ${s.token || s.defaultValue || s.key}`,
        value: slotValues[s.key] || "",
      });
      inp.addEventListener("input", () => {
        slotValues[s.key] = inp.value;
        syncPromptView();
      });
      grid.appendChild(el("label", { class: "pp-slot-field" },
        el("span", { class: "pp-slot-label" },
          el("strong", null, s.label || s.key),
          el("code", { class: "pp-slot-token" }, s.token || s.key)
        ),
        inp
      ));
    });
    slotsBox = el("div", { class: "pp-slots-card col" },
      el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center" } },
        el("span", { class: "pp-slots-title" }, `✦ 智能变量填空（${slots.length} 处）`),
        el("button", {
          type: "button",
          class: "btn-link",
          style: { fontSize: "12px" },
          onClick: () => {
            slots.forEach((s) => { slotValues[s.key] = ""; });
            grid.querySelectorAll("input").forEach((elIn) => { elIn.value = ""; });
            syncPromptView();
          },
        }, "重置")
      ),
      grid
    );
  }

  // Structured template guidance card
  let tplMetaEl = null;
  if (isTemplate && item.meta) {
    const m = item.meta;
    tplMetaEl = el("div", { class: "pp-tpl-meta col" },
      m.useWhen ? el("div", { class: "pp-tpl-block" },
        el("span", { class: "pp-tpl-block-k" }, "适用场景"),
        el("p", { style: { margin: 0 } }, m.useWhen)
      ) : null,
      Array.isArray(m.guidance) && m.guidance.length ? el("div", { class: "pp-tpl-block" },
        el("span", { class: "pp-tpl-block-k" }, "核心写作要点"),
        el("ul", { class: "pp-tpl-list" }, ...m.guidance.map((g) => el("li", null, g)))
      ) : null,
      Array.isArray(m.pitfalls) && m.pitfalls.length ? el("div", { class: "pp-tpl-block is-warn" },
        el("span", { class: "pp-tpl-block-k" }, "避坑提醒"),
        el("ul", { class: "pp-tpl-list" }, ...m.pitfalls.map((p) => el("li", null, p)))
      ) : null
    );
  }

  // Save to personal vault button
  const saveVaultBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    onClick: async () => {
      if (saveVaultBtn.disabled) return;
      saveVaultBtn.disabled = true;
      const orig = saveVaultBtn.textContent;
      saveVaultBtn.textContent = "收录中…";
      try {
        await api("POST", `/api/prompt-packs/${encodeURIComponent(packId)}/items/${encodeURIComponent(itemId)}/save-to-vault`, {});
        invalidateApiCache(["/api/inspirations"]);
        inkFeedback("已收入灵感库", { icon: "heart", tone: "seal" });
        saveVaultBtn.textContent = "✓ 已收入私库";
        onSavedToVault?.();
      } catch (e) {
        saveVaultBtn.disabled = false;
        saveVaultBtn.textContent = orig;
        toast(e?.message || "收录失败");
      }
    },
  }, "☆ 收入我的灵感库");

  const infoCol = el("div", { class: "pp-detail-info col" },
    el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "flex-start", gap: "8px" } },
      el("div", { class: "col", style: { gap: "6px", minWidth: 0, flex: "1" } },
        el("h3", { style: { margin: 0, fontSize: "17px", lineHeight: "1.35" } }, item.title || "未命名提示词"),
        el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
          isTemplate ? el("span", { class: "badge badge-accent" }, "✦ 结构化模板") : null,
          item.categoryName ? el("span", { class: "badge" }, item.categoryName) : null,
          item.modelHint ? el("span", { class: "badge" }, item.modelHint) : null,
          ...(item.tags || []).slice(0, 4).map((t) => el("span", { class: "pp-tag-chip" }, t))
        )
      ),
      favBtn
    ),
    tplMetaEl,
    slotsBox,
    el("div", { class: "insp-prompt-box" },
      el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", marginBottom: "8px", gap: "6px", flexWrap: "wrap" } },
        el("strong", { style: { fontSize: "12.5px" } }, isTemplate ? "套用模板框架（可直接编辑变量）" : "完整提示词"),
        el("div", { class: "row", style: { gap: "6px" } },
          item.prompt ? langToggleBtn : null,
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: async () => toast((await copyText(getFinalPrompt())) ? "提示词已复制" : "复制失败"),
          }, "📋 复制")
        )
      ),
      promptPre
    ),
    el("div", { class: "pp-detail-cta col" },
      el("button", {
        type: "button",
        class: "btn btn-primary",
        onClick: () => {
          const finalPrompt = getFinalPrompt();
          closeModal();
          ctx.go("create", {
            directPrompt: true,
            forkTitle: item.title || "",
            theme: finalPrompt,
          });
        },
      }, isTemplate ? "✨ 带入生图工作台套用此模板" : "✨ 一键带入生图工作台做同款"),
      el("div", { class: "row", style: { gap: "8px", flexWrap: "wrap" } },
        saveVaultBtn,
        imgUrl ? el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => openStyleEditorModal({
            remoteImageUrl: imgUrl,
            prompt: getFinalPrompt(),
          }, null, { stacked: true }),
        }, "🎨 提取画风") : null,
        imgUrl ? el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => openLayoutEditorModal({
            remoteImageUrl: imgUrl,
            prompt: getFinalPrompt(),
          }, null, { stacked: true }),
        }, "📐 提取图型") : null
      )
    )
  );

  clear(host);
  host.style.minHeight = "";
  host.style.justifyContent = "";
  host.appendChild(el("div", { class: "pp-detail-layout" }, mediaCol, infoCol));
}

export async function openPromptPackMarketModal(ctx, { onChanged, onSelectPack } = {}) {
  const host = el("div", { class: "col", style: { gap: "12px" } },
    el("p", { class: "muted", style: { margin: 0 } }, "正在加载扩展库…")
  );
  showModal("提示词扩展市场", host, [
    el("button", { type: "button", class: "btn", onClick: closeModal }, "关闭"),
  ], { className: "modal-wide modal-prompt-market" });

  let data = null;
  let activeCat = "";
  let query = "";
  let busyId = "";
  let panelMode = ""; // "" | "manual" | "add-source"
  let mirror = "atomgit";

  const load = async (refresh = false) => {
    try {
      const qs = new URLSearchParams({ mirror });
      if (refresh) qs.set("refresh", "1");
      data = await api("GET", `/api/prompt-packs/market?${qs.toString()}`);
      if (data?.defaultMirror) mirror = data.defaultMirror === "github" ? "github" : "atomgit";
      paint();
    } catch (e) {
      clear(host);
      host.appendChild(el("p", { class: "muted" }, `加载提示词库市场失败：${e?.message || e}`));
    }
  };

  const paint = () => {
    if (!host.isConnected) return;
    clear(host);
    if (!data) {
      host.appendChild(el("p", { class: "muted" }, "正在加载…"));
      return;
    }

    const packs = data.packs || [];
    const cats = data.categories || [];
    const sources = data.sources || [];

    // Sources & quick actions row
    const srcChips = el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", alignItems: "center" } });
    sources.forEach((s) => {
      srcChips.appendChild(el("span", {
        class: "badge" + (s.official ? " badge-accent" : ""),
        title: s.error ? `${s.url}\n${s.error}` : (s.activeUrl || s.url),
      },
        s.name || s.id,
        s.fallback ? "（离线索引）" : (s.error ? "（连接失败）" : ` · ${s.count || 0}`),
        !s.official
          ? el("button", {
              type: "button",
              class: "gal-chip-x",
              "aria-label": `移除市场源 ${s.name}`,
              disabled: Boolean(busyId),
              onClick: async () => {
                busyId = "__rm__";
                paint();
                try {
                  data = await api("DELETE", `/api/prompt-packs/market/sources/${encodeURIComponent(s.id)}`);
                  pulseAnchor(null, "muted");
                } catch (e) { toast(e?.message || "移除失败"); }
                finally { busyId = ""; paint(); }
              },
            }, "×")
          : null
      ));
    });

    const mirrorSeg = el("div", { class: "pm-mirror-switch", role: "group", "aria-label": "镜像源" },
      el("button", {
        type: "button",
        class: "pm-seg-btn" + (mirror === "atomgit" ? " is-active" : ""),
        onClick: () => { if (mirror !== "atomgit") { mirror = "atomgit"; load(true); } },
      }, "AtomGit 国内"),
      el("button", {
        type: "button",
        class: "pm-seg-btn" + (mirror === "github" ? " is-active" : ""),
        onClick: () => { if (mirror !== "github") { mirror = "github"; load(true); } },
      }, "GitHub 原仓")
    );

    host.appendChild(el("div", { class: "row", style: { justifyContent: "space-between", flexWrap: "wrap", gap: "8px", alignItems: "center" } },
      srcChips,
      el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", alignItems: "center" } },
        mirrorSeg,
        el("button", {
          type: "button",
          class: "btn btn-sm" + (panelMode === "manual" ? " btn-primary" : ""),
          onClick: () => { panelMode = panelMode === "manual" ? "" : "manual"; paint(); },
        }, "＋ 链接直装"),
        el("button", {
          type: "button",
          class: "btn btn-sm" + (panelMode === "add-source" ? " btn-primary" : ""),
          onClick: () => { panelMode = panelMode === "add-source" ? "" : "add-source"; paint(); },
        }, "＋ 添加源"),
        el("button", { type: "button", class: "btn btn-sm", onClick: () => load(true) }, "↻ 刷新")
      )
    ));

    if (panelMode === "manual") {
      const urlIn = el("input", {
        class: "input",
        type: "text",
        placeholder: "粘贴 GitHub 仓库、JSON / ZIP 链接或本地目录",
        style: { flex: "1", minWidth: "240px" },
      });
      const idIn = el("input", {
        class: "input",
        type: "text",
        placeholder: "标识 ID（选填）",
        style: { maxWidth: "140px" },
      });
      host.appendChild(el("div", { class: "card row", style: { gap: "8px", flexWrap: "wrap", borderColor: "var(--accent)" } },
        urlIn,
        idIn,
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: async () => {
            try {
              const r = await api("POST", "/api/host/pick-directory", { title: "选择本地提示词库文件夹" });
              if (r?.path) urlIn.value = r.path;
            } catch (e) { toast(e?.message || "打开目录失败"); }
          },
        }, "选目录"),
        el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          disabled: Boolean(busyId),
          onClick: async () => {
            const u = urlIn.value.trim();
            if (!u) return toast("请输入仓库链接、JSON/ZIP 地址或本地路径");
            busyId = "__manual__";
            paint();
            try {
              const res = await api("POST", "/api/prompt-packs/market/install", { url: u, id: idIn.value.trim(), mirror });
              invalidateApiCache(["/api/prompt-packs", "/api/prompt-packs/market"]);
              const added = res?.installed;
              data = { ...data, packs: res?.packs || data.packs, sources: res?.sources || data.sources };
              panelMode = "";
              toast(`已安装「${added?.name || added?.id || "新库"}」（${added?.itemCount || 0} 条）`);
              onChanged?.();
              if (added?.id && onSelectPack) {
                closeModal();
                onSelectPack(added.id);
                return;
              }
            } catch (e) {
              toast(e?.message || "安装失败");
            } finally {
              busyId = "";
              if (host.isConnected) paint();
            }
          },
        }, busyId === "__manual__" ? "安装中…" : "安装")
      ));
    }

    if (panelMode === "add-source") {
      const srcUrlIn = el("input", { class: "input", type: "url", placeholder: "输入提示词库市场 index.json 链接（https://.../index.json）", style: { flex: "1", minWidth: "240px" } });
      const srcNameIn = el("input", { class: "input", type: "text", placeholder: "市场名称（选填）", style: { maxWidth: "180px" } });
      host.appendChild(el("div", { class: "card row", style: { gap: "8px", flexWrap: "wrap", borderColor: "var(--accent)" } },
        srcUrlIn,
        srcNameIn,
        el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          disabled: Boolean(busyId),
          onClick: async () => {
            const u = srcUrlIn.value.trim();
            if (!u) return toast("请填写 index.json 链接");
            busyId = "__add_src__";
            paint();
            try {
              data = await api("POST", "/api/prompt-packs/market/sources", { url: u, name: srcNameIn.value.trim() });
              invalidateApiCache(["/api/prompt-packs/market"]);
              panelMode = "";
              inkFeedback("已订阅市场源", { tone: "seal" });
            } catch (e) { toast(e?.message || "订阅失败"); }
            finally { busyId = ""; if (host.isConnected) paint(); }
          },
        }, "确认订阅")
      ));
    }

    // Search + category pills
    const searchIn = el("input", {
      type: "search",
      class: "input",
      placeholder: "搜索提示词库名称、作者或模型…",
      value: query,
      style: { maxWidth: "260px" },
    });
    searchIn.addEventListener("input", () => { query = searchIn.value; paint(); });

    const catRow = el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", alignItems: "center" } },
      el("button", { type: "button", class: "btn btn-sm" + (activeCat === "" ? " btn-primary" : ""), onClick: () => { activeCat = ""; paint(); } }, `全部 (${packs.length})`),
      el("button", { type: "button", class: "btn btn-sm" + (activeCat === "__installed__" ? " btn-primary" : ""), onClick: () => { activeCat = "__installed__"; paint(); } }, `已安装 (${packs.filter((p) => p.installed).length})`),
      ...cats.map((c) => el("button", {
        type: "button",
        class: "btn btn-sm" + (activeCat === c.id ? " btn-primary" : ""),
        onClick: () => { activeCat = c.id; paint(); },
      }, `${c.name} (${c.count})`))
    );
    host.appendChild(el("div", { class: "row", style: { justifyContent: "space-between", flexWrap: "wrap", gap: "8px", alignItems: "center" } }, catRow, searchIn));

    const q = query.trim().toLowerCase();
    const list = packs.filter((p) => {
      if (activeCat === "__installed__" && !p.installed) return false;
      if (activeCat && activeCat !== "__installed__" && !(p.categories || []).includes(activeCat)) return false;
      if (!q) return true;
      return `${p.id} ${p.name} ${p.nameEn || ""} ${p.description || ""} ${p.author || ""} ${(p.modelTags || []).join(" ")}`.toLowerCase().includes(q);
    });

    if (!list.length) {
      host.appendChild(el("div", { class: "card muted", style: { textAlign: "center", padding: "26px 14px" } },
        activeCat === "__installed__"
          ? "还没有安装任何提示词库。切换到「全部」即可一键安装，或点上方「GitHub / 链接直装」。"
          : "没有匹配的提示词库。"
      ));
      return;
    }

    const grid = el("div", { class: "pm-grid" });
    list.forEach((p) => {
      const isBusy = busyId === p.id;
      const primaryBtn = p.installed
        ? el("button", {
            type: "button",
            class: "pm-act done",
            onClick: () => {
              closeModal();
              onSelectPack?.(p.id);
            },
          }, "打开浏览")
        : el("button", {
            type: "button",
            class: "pm-act " + (isBusy ? "busy" : "get"),
            disabled: Boolean(busyId),
            onClick: async () => {
              busyId = p.id;
              paint();
              try {
                const res = await api("POST", "/api/prompt-packs/market/install", { id: p.id, mirror });
                invalidateApiCache(["/api/prompt-packs", "/api/prompt-packs/market"]);
                data = { ...data, packs: res?.packs || data.packs, sources: res?.sources || data.sources };
                toast(`✓ 已安装「${p.name}」（仅加载轻量清单，图片按需缓存）`);
                onChanged?.();
              } catch (e) {
                toast(e?.message || "安装失败");
              } finally {
                busyId = "";
                if (host.isConnected) paint();
              }
            },
          }, isBusy ? "安装中…" : "安装");

      const footerActions = p.installed
        ? el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
            p.cachedBytes > 0
              ? el("button", {
                  type: "button",
                  class: "btn btn-sm",
                  disabled: Boolean(busyId),
                  title: "仅清理本地缩略图缓存，保留清单与收藏",
                  onClick: async () => {
                    busyId = p.id;
                    paint();
                    try {
                      const r = await api("POST", `/api/prompt-packs/${encodeURIComponent(p.id)}/cache/clear`, {});
                      inkFeedback(`释放 ${formatBytes(r?.freedBytes)}`, { tone: "muted", icon: "none" });
                      await load(false);
                      onChanged?.();
                    } catch (e) { toast(e?.message || "清理失败"); }
                    finally { busyId = ""; if (host.isConnected) paint(); }
                  },
                }, `清缓存 (${formatBytes(p.cachedBytes)})`)
              : null,
            !p.customInstall
              ? el("button", {
                  type: "button",
                  class: "btn btn-sm",
                  disabled: Boolean(busyId),
                  onClick: async () => {
                    busyId = p.id;
                    paint();
                    try {
                      const res = await api("POST", "/api/prompt-packs/market/install", { id: p.id, mirror });
                      invalidateApiCache(["/api/prompt-packs", "/api/prompt-packs/market"]);
                      data = { ...data, packs: res?.packs || data.packs, sources: res?.sources || data.sources };
                      inkFeedback("已更新");
                      onChanged?.();
                    } catch (e) { toast(e?.message || "更新失败"); }
                    finally { busyId = ""; if (host.isConnected) paint(); }
                  },
                }, p.hasUpdate ? "升级" : "更新")
              : null,
            el("button", {
              type: "button",
              class: "btn btn-sm btn-danger",
              disabled: Boolean(busyId),
              onClick: async () => {
                const ok = await confirmModal({
                  title: "卸载扩展提示词库",
                  message: `确定卸载「${p.name}」并清理本地缓存（${formatBytes(p.cachedBytes)}）？`,
                  tone: "danger",
                  confirmText: "确认卸载",
                });
                if (!ok) return;
                busyId = p.id;
                paint();
                try {
                  const res = await api("POST", `/api/prompt-packs/market/${encodeURIComponent(p.id)}/uninstall`, { purgeCache: true });
                  invalidateApiCache(["/api/prompt-packs", "/api/prompt-packs/market"]);
                  data = { ...data, packs: res?.packs || data.packs, sources: res?.sources || data.sources };
                  pulseAnchor(null, "muted");
                  onChanged?.();
                } catch (e) { toast(e?.message || "卸载失败"); }
                finally { busyId = ""; if (host.isConnected) paint(); }
              },
            }, "卸载")
          )
        : (p.homepage
            ? el("a", {
                href: p.homepage,
                class: "muted",
                style: { fontSize: "11.5px" },
                onClick: (e) => { e.preventDefault(); openURL(p.homepage); },
              }, "上游仓库 ↗")
            : null);

      const attributionText = String(p.attribution || "").trim();
      grid.appendChild(el("article", { class: "pm-card" },
        el("div", { class: "pm-card-top" },
          el("div", { class: "pm-logo", style: { fontSize: "18px" } }, "📚"),
          el("div", { class: "pm-card-who" },
            el("div", { class: "pm-card-name" }, el("strong", null, p.name)),
            el("div", { class: "row", style: { gap: "5px", flexWrap: "wrap" } },
              p.badge ? el("span", { class: "pm-chip soft" }, p.badge) : null,
              p.license ? el("span", { class: "pm-chip soft", title: String(p.license) }, p.license) : null,
              p.author ? el("span", { class: "muted", style: { fontSize: "11.5px" } }, `by ${p.author}`) : null
            )
          ),
          primaryBtn
        ),
        el("p", { class: "pm-card-desc" }, p.description || "开源提示词库插件，按需加载缓存。"),
        attributionText
          ? el("p", {
              class: "muted",
              title: attributionText,
              style: {
                margin: "0",
                fontSize: "11px",
                lineHeight: "1.4",
                display: "-webkit-box",
                WebkitLineClamp: "2",
                WebkitBoxOrient: "vertical",
                overflow: "hidden",
              },
            }, `署名说明：${attributionText}`)
          : null,
        el("div", { class: "pm-card-foot" },
          el("span", { class: "muted", style: { fontSize: "11.5px" } },
            p.installed
              ? `已装 ${p.itemCount || 0} 条 · 缓存 ${p.cachedFiles || 0} 图 (${formatBytes(p.cachedBytes)})`
              : (p.modelTags?.length ? p.modelTags.slice(0, 3).join(" · ") : "仅本机缓存")
          ),
          footerActions
        )
      ));
    });
    host.appendChild(grid);
  };

  await load(false);
}

export async function renderPromptPacksTab(stage, ctx, { initialPack = "", onPacksMeta } = {}) {
  if (typeof activeTabCleanup === "function") {
    try { activeTabCleanup(); } catch {}
    activeTabCleanup = null;
  }

  if (initialPack) {
    packState.packId = initialPack;
    packState.windowStart = 0;
    packState.category = "";
    packState.model = "";
    packState.tag = "";
  }

  const topShell = el("div", { class: "pp-toolbar-shell col" });
  const contentWrap = el("div", { class: "col", style: { gap: "14px" } });
  stage.append(topShell, contentWrap);

  let packsMeta = [];
  let totalItemsAll = 0;
  let totalHiddenSensitiveAll = 0;
  let favCount = 0;
  let querySeq = 0;
  let lastToolbarState = { cats: [], caseTotal: 0, templateTotal: 0, models: [], topTags: [], total: 0, hiddenSensitiveCount: 0 };

  // Infinite scroll & memory-guard observers
  let sentinelObserver = null;
  let imgRecycleObserver = null;
  let feedGridEl = null;
  let feedFooterEl = null;
  let feedSentinelEl = null;
  let feedTotal = 0;
  let feedLoadedInWindow = 0;
  let feedLoadingMore = false;
  let feedLastError = "";

  // Floating progress & back-to-top pill
  const floatProgEl = el("span", { class: "pp-float-prog" }, "");
  const floatShuffleBtn = el("button", {
    type: "button",
    class: "pp-float-btn",
    title: "随机换一批提示词",
    "aria-label": "随机换一批",
    onClick: () => {
      packState.sort = "random";
      packState.seed = nextRandomSeed();
      packState.windowStart = 0;
      scrollStageTop();
      resetAndLoadItems();
    },
  }, "🎲");
  const floatTopBtn = el("button", {
    type: "button",
    class: "pp-float-btn is-top",
    title: "回到顶部",
    "aria-label": "回到顶部",
    onClick: scrollStageTop,
  }, "↑");
  const floatDock = el("div", { class: "pp-float-dock", "aria-hidden": "true" },
    floatProgEl,
    floatShuffleBtn,
    floatTopBtn
  );
  stage.appendChild(floatDock);

  const syncFloatDock = () => {
    const main = document.getElementById("main");
    const scrollTop = main ? main.scrollTop : window.scrollY;
    const scrolled = scrollTop > 420;
    const show = scrolled && packsMeta.length > 0 && feedTotal > 0;
    floatDock.classList.toggle("is-visible", show);
    floatDock.setAttribute("aria-hidden", String(!show));
    if (show) {
      const seenTo = Math.min(feedTotal, packState.windowStart + feedLoadedInWindow);
      floatProgEl.textContent = `${seenTo} / ${feedTotal}`;
    }
    if (topShell.isConnected && packsMeta.length > 0) {
      const mainTop = main ? main.getBoundingClientRect().top : 0;
      const pane = stage.closest(".view-pane");
      const headEl = pane ? pane.querySelector(":scope > .page-head") : null;
      const headH = headEl ? headEl.getBoundingClientRect().height : 58;
      const isStuck = scrollTop > 16 && topShell.getBoundingClientRect().top <= mainTop + headH + 4;
      topShell.classList.toggle("is-stuck", isStuck);
    } else {
      topShell.classList.remove("is-stuck");
    }
  };

  let scrollRaf = 0;
  let searchDebounce = null;
  let cleanedUp = false;
  let unmountObserver = null;
  const scrollTarget = document.getElementById("main") || window;
  const isMounted = () => Boolean(stage.isConnected && topShell.isConnected);

  const onMainScroll = () => {
    if (!isMounted()) {
      cleanup();
      return;
    }
    if (!scrollRaf) {
      scrollRaf = requestAnimationFrame(() => {
        scrollRaf = 0;
        if (!isMounted()) {
          cleanup();
          return;
        }
        syncFloatDock();
      });
    }
  };
  scrollTarget.addEventListener("scroll", onMainScroll, { passive: true });

  function disconnectObservers() {
    sentinelObserver?.disconnect();
    sentinelObserver = null;
    imgRecycleObserver?.disconnect();
    imgRecycleObserver = null;
  }

  const searchIn = el("input", {
    type: "search",
    class: "input pp-search-input",
    placeholder: "搜索标题、提示词、模型或标签… (按 / 聚焦)",
    value: packState.q,
    "aria-label": "搜索扩展提示词库",
  });
  searchIn.addEventListener("input", () => {
    clearTimeout(searchDebounce);
    searchDebounce = setTimeout(() => {
      packState.q = searchIn.value.trim();
      packState.windowStart = 0;
      resetAndLoadItems();
    }, 130);
  });

  const onKeydown = (e) => {
    if (!isMounted()) {
      cleanup();
      return;
    }
    if (e.defaultPrevented || e.isComposing || e.keyCode === 229) return;
    if (e.key !== "/" || e.ctrlKey || e.metaKey || e.altKey) return;
    if (document.querySelector("dialog[open], .modal-backdrop")) return;
    if (isEditableElement(e.target) || isEditableElement(document.activeElement)) return;
    if (!searchIn.isConnected || stage.closest?.(".hidden")) return;
    e.preventDefault();
    try {
      searchIn.focus({ preventScroll: true });
    } catch {
      searchIn.focus();
    }
    if (typeof searchIn.select === "function" && searchIn.value) {
      searchIn.select();
    }
  };
  document.addEventListener("keydown", onKeydown);

  function cleanup() {
    if (cleanedUp) return;
    cleanedUp = true;
    document.removeEventListener("keydown", onKeydown);
    scrollTarget.removeEventListener("scroll", onMainScroll);
    clearTimeout(searchDebounce);
    searchDebounce = null;
    if (scrollRaf) {
      cancelAnimationFrame(scrollRaf);
      scrollRaf = 0;
    }
    disconnectObservers();
    unmountObserver?.disconnect();
    unmountObserver = null;
    if (activeTabCleanup === cleanup) {
      activeTabCleanup = null;
    }
  }
  activeTabCleanup = cleanup;

  if (typeof MutationObserver !== "undefined") {
    unmountObserver = new MutationObserver(() => {
      if (!isMounted()) cleanup();
    });
    unmountObserver.observe(stage, { childList: true });
    const mainHost = document.getElementById("main");
    if (mainHost && mainHost !== stage) {
      unmountObserver.observe(mainHost, { childList: true });
    }
  }

  function ensureImgRecycleObserver() {
    if (imgRecycleObserver || typeof IntersectionObserver === "undefined") return imgRecycleObserver;
    const scrollRoot = document.getElementById("main") || null;
    imgRecycleObserver = new IntersectionObserver((entries) => {
      if (!stage.isConnected) {
        disconnectObservers();
        return;
      }
      for (const entry of entries) {
        const img = entry.target;
        const url = img.dataset.src || "";
        if (!url) continue;
        if (entry.isIntersecting) {
          if (img.getAttribute("src") !== url) {
            img.src = url;
          }
        } else if (img.dataset.sized === "1" && img.getAttribute("src")) {
          // Release offscreen decoded bitmap to keep WebView2 RAM flat even across 4,000+ items.
          img.removeAttribute("src");
        }
      }
    }, { root: scrollRoot, rootMargin: "1400px 0px 1400px 0px" });
    return imgRecycleObserver;
  }

  const openMarket = () => openPromptPackMarketModal(ctx, {
    onChanged: () => loadAll(),
    onSelectPack: (pid) => {
      packState.packId = pid || "all";
      packState.category = "";
      packState.model = "";
      packState.tag = "";
      packState.windowStart = 0;
      loadAll();
    },
  });

  async function renderEmptyNoPacks(forceRefresh = false) {
    clear(topShell);
    clear(contentWrap);

    let busyId = "";
    let showDirect = false;
    let marketData = null;

    const paintEmptyMarket = () => {
      if (!stage.isConnected) return;
      clear(topShell);
      clear(contentWrap);

      const bar = el("div", { class: "pp-toolbar-row1" },
        el("div", { class: "row", style: { gap: "8px", alignItems: "baseline", flexWrap: "wrap" } },
          el("strong", { style: { fontSize: "14px" } }, "可安装的提示词扩展库"),
          el("span", { class: "muted", style: { fontSize: "12px" } }, "按需安装 · 仅存本机")
        ),
        el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
          el("button", {
            type: "button",
            class: "btn btn-sm" + (showDirect ? " btn-primary" : ""),
            onClick: () => { showDirect = !showDirect; paintEmptyMarket(); },
          }, "＋ 链接直装"),
          el("button", {
            type: "button",
            class: "btn btn-sm",
            disabled: Boolean(busyId),
            onClick: () => renderEmptyNoPacks(true),
          }, "↻ 刷新")
        )
      );
      topShell.appendChild(bar);

      if (showDirect) {
        const urlIn = el("input", {
          type: "text",
          class: "input",
          placeholder: "粘贴 GitHub 仓库、JSON / ZIP 链接或本地目录",
          style: { flex: "1", minWidth: "240px" },
        });
        topShell.appendChild(el("div", { class: "card row", style: { gap: "8px", flexWrap: "wrap", borderColor: "var(--accent)", padding: "10px 12px" } },
          urlIn,
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: async () => {
              try {
                const r = await api("POST", "/api/host/pick-directory", { title: "选择本地提示词库文件夹" });
                if (r?.path) urlIn.value = r.path;
              } catch (e) { toast(e?.message || "打开目录失败"); }
            },
          }, "选目录"),
          el("button", {
            type: "button",
            class: "btn btn-sm btn-primary",
            disabled: Boolean(busyId),
            onClick: async () => {
              const u = urlIn.value.trim();
              if (!u) return toast("请输入仓库链接或本地路径");
              busyId = "__direct__";
              paintEmptyMarket();
              try {
                const res = await api("POST", "/api/prompt-packs/market/install", { url: u });
                invalidateApiCache(["/api/prompt-packs", "/api/prompt-packs/market"]);
                const added = res?.installed;
                toast(`已安装「${added?.name || added?.id || "新库"}」（${added?.itemCount || 0} 条）`);
                packState.packId = added?.id || "all";
                packState.windowStart = 0;
                await loadAll();
              } catch (e) {
                busyId = "";
                toast(e?.message || "安装失败");
                if (stage.isConnected) paintEmptyMarket();
              }
            },
          }, busyId === "__direct__" ? "安装中…" : "安装")
        ));
      }

      if (!marketData) {
        contentWrap.appendChild(el("p", { class: "muted", style: { padding: "12px 2px" } }, "正在加载扩展库列表…"));
        return;
      }

      const packs = marketData.packs || [];
      if (!packs.length) {
        contentWrap.appendChild(el("div", { class: "card row", style: { justifyContent: "space-between", padding: "18px 16px" } },
          el("span", { class: "muted" }, "暂未获取到扩展库列表，可直接粘贴 GitHub 仓库或本地目录安装。"),
          el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: () => { showDirect = true; paintEmptyMarket(); } }, "＋ 链接直装")
        ));
        return;
      }

      const grid = el("div", { class: "pm-grid" });
      packs.forEach((p) => {
        const isBusy = busyId === p.id;
        const attributionText = String(p.attribution || "").trim();
        grid.appendChild(el("article", { class: "pm-card" },
          el("div", { class: "pm-card-top" },
            el("div", { class: "pm-logo", style: { fontSize: "18px" } }, "📚"),
            el("div", { class: "pm-card-who" },
              el("div", { class: "pm-card-name" }, el("strong", null, p.name)),
              el("div", { class: "row", style: { gap: "5px", flexWrap: "wrap" } },
                p.badge ? el("span", { class: "pm-chip soft" }, p.badge) : null,
                p.license ? el("span", { class: "pm-chip soft", title: String(p.license) }, p.license) : null
              )
            ),
            el("button", {
              type: "button",
              class: "pm-act " + (isBusy ? "busy" : "get"),
              disabled: Boolean(busyId),
              onClick: async () => {
                busyId = p.id;
                paintEmptyMarket();
                try {
                  const res = await api("POST", "/api/prompt-packs/market/install", { id: p.id });
                  invalidateApiCache(["/api/prompt-packs", "/api/prompt-packs/market"]);
                  const added = res?.installed;
                  toast(`已安装「${p.name}」（${added?.itemCount || 0} 条）`);
                  packState.packId = added?.id || p.id;
                  packState.windowStart = 0;
                  await loadAll();
                } catch (e) {
                  busyId = "";
                  toast(e?.message || "安装失败");
                  if (stage.isConnected) paintEmptyMarket();
                }
              },
            }, isBusy ? "安装中…" : "安装")
          ),
          el("p", { class: "pm-card-desc" }, p.description || "开源提示词扩展库"),
          attributionText
            ? el("p", {
                class: "muted",
                title: attributionText,
                style: {
                  margin: "0",
                  fontSize: "11px",
                  lineHeight: "1.4",
                  display: "-webkit-box",
                  WebkitLineClamp: "2",
                  WebkitBoxOrient: "vertical",
                  overflow: "hidden",
                },
              }, `署名说明：${attributionText}`)
            : null,
          el("div", { class: "pm-card-foot" },
            el("span", { class: "muted", style: { fontSize: "11.5px" } },
              [p.author ? `作者 ${p.author}` : "", p.modelTags?.slice(0, 2).join(" / ") || ""].filter(Boolean).join(" · ")
            ),
            p.homepage
              ? el("a", {
                  href: p.homepage,
                  class: "muted",
                  style: { fontSize: "11.5px" },
                  onClick: (e) => { e.preventDefault(); openURL(p.homepage); },
                }, "仓库 ↗")
              : null
          )
        ));
      });
      contentWrap.appendChild(grid);
    };

    paintEmptyMarket();
    try {
      const qs = forceRefresh ? "?refresh=1" : "";
      marketData = await api("GET", `/api/prompt-packs/market${qs}`);
    } catch {
      marketData = { packs: [] };
    }
    if (stage.isConnected) paintEmptyMarket();
  }

  const packPills = el("div", { class: "pp-pack-pills", role: "tablist", "aria-label": "切换提示词库" });
  const hitCountEl = el("span", {
    class: "muted",
    "aria-live": "polite",
    style: { fontSize: "12px", fontVariantNumeric: "tabular-nums", whiteSpace: "nowrap" },
  }, "");
  const toolbarRow1 = el("div", { class: "pp-toolbar-row1" },
    packPills,
    el("div", { class: "pp-toolbar-right" },
      searchIn,
      hitCountEl,
      el("button", {
        type: "button",
        class: "btn btn-sm pp-market-btn",
        onClick: openMarket,
      }, "＋ 扩展库")
    )
  );
  const toolbarFilters = el("div", { class: "col", style: { gap: "6px" } });

  function hasActiveFilter() {
    return Boolean(
      packState.q ||
      packState.category ||
      packState.model ||
      packState.tag ||
      packState.type ||
      packState.onlyFavorited
    );
  }

  function syncHitCount(total) {
    const n = Math.max(0, Number(total || 0));
    hitCountEl.textContent = hasActiveFilter() ? `命中 ${n} 条` : `共 ${n} 条`;
  }

  function renderToolbar(cats = [], caseTotal = 0, templateTotal = 0, models = [], topTags = [], total = feedTotal, hiddenSensitiveCount = 0) {
    lastToolbarState = { cats, caseTotal, templateTotal, models, topTags, total, hiddenSensitiveCount };
    if (!packsMeta.length) {
      clear(topShell);
      return;
    }

    const scrollHost = getScrollHost();
    const prevScrollTop = scrollHost ? scrollHost.scrollTop : 0;

    if (toolbarRow1.parentElement !== topShell || toolbarFilters.parentElement !== topShell) {
      clear(topShell);
      topShell.append(toolbarRow1, toolbarFilters);
    }

    // Validate selected packId still exists
    if (packState.packId !== "all" && !packsMeta.some((p) => p.id === packState.packId)) {
      packState.packId = "all";
    }
    const curPack = packState.packId !== "all" ? packsMeta.find((p) => p.id === packState.packId) : null;

    // Row 1: Installed pack switcher pills + search + hit count + market trigger
    clear(packPills);
    const displayTotalAll = totalItemsAll + (packState.includeSensitive ? totalHiddenSensitiveAll : 0);
    if (packsMeta.length > 1) {
      packPills.appendChild(el("button", {
        type: "button",
        role: "tab",
        class: "pp-pack-pill" + (packState.packId === "all" ? " is-active" : ""),
        "aria-selected": String(packState.packId === "all"),
        onClick: () => {
          if (packState.packId === "all") return;
          packState.packId = "all";
          packState.category = "";
          packState.model = "";
          packState.tag = "";
          packState.windowStart = 0;
          resetAndLoadItems();
        },
      }, "全部已装", el("span", { class: "pp-pill-cnt" }, String(displayTotalAll))));
    }
    packsMeta.forEach((p) => {
      const isAct = packState.packId === p.id || (packsMeta.length === 1 && packState.packId === "all");
      const displayCount = Number(p.count || 0) + (packState.includeSensitive ? Number(p.hiddenSensitiveCount || 0) : 0);
      packPills.appendChild(el("button", {
        type: "button",
        role: "tab",
        class: "pp-pack-pill" + (isAct ? " is-active" : ""),
        "aria-selected": String(isAct),
        title: p.description || p.name,
        onClick: () => {
          packState.packId = p.id;
          packState.category = "";
          packState.model = "";
          packState.tag = "";
          packState.windowStart = 0;
          resetAndLoadItems();
        },
      }, p.name, el("span", { class: "pp-pill-cnt" }, String(displayCount))));
    });
    syncHitCount(total);

    // Row 2: Type / Favorite / Random / Category lightweight paper pills
    clear(toolbarFilters);
    const filterPills = el("div", { class: "pp-filter-pills" });
    const addFilter = (parent, label, active, onClick, extraCls = "") => {
      parent.appendChild(el("button", {
        type: "button",
        class: "pp-filter-chip" + (active ? " is-active" : "") + (extraCls ? " " + extraCls : ""),
        "aria-pressed": String(Boolean(active)),
        onClick,
      }, label));
    };

    const isAll = !packState.onlyFavorited && !packState.type && !packState.category && !packState.model && !packState.tag && packState.sort !== "random";
    addFilter(filterPills, "全部", isAll, () => {
      packState.onlyFavorited = false;
      packState.type = "";
      packState.category = "";
      packState.model = "";
      packState.tag = "";
      packState.sort = "";
      packState.windowStart = 0;
      resetAndLoadItems();
    });
    addFilter(filterPills, packState.sort === "random" ? "🎲 换一批" : "🎲 随机逛逛", packState.sort === "random", () => {
      packState.sort = "random";
      packState.seed = nextRandomSeed();
      packState.windowStart = 0;
      resetAndLoadItems();
    }, "is-rand");
    addFilter(filterPills, favCount > 0 ? `♥ 收藏 ${favCount}` : "♥ 收藏", packState.onlyFavorited, () => {
      packState.onlyFavorited = !packState.onlyFavorited;
      packState.windowStart = 0;
      resetAndLoadItems();
    }, "is-fav");
    if (templateTotal > 0) {
      addFilter(filterPills, `✦ 模板 ${templateTotal}`, packState.type === "template", () => {
        packState.type = packState.type === "template" ? "" : "template";
        packState.category = "";
        packState.windowStart = 0;
        resetAndLoadItems();
      }, "is-tpl");
    }

    if (cats.length > 0) {
      filterPills.appendChild(el("span", { class: "pp-filter-sep", "aria-hidden": "true" }));
      const maxVisible = packState.showAllCats ? cats.length : 8;
      cats.slice(0, maxVisible).forEach((c) => {
        addFilter(filterPills, `${c.name} ${c.count}`, packState.category === c.id, () => {
          packState.category = packState.category === c.id ? "" : c.id;
          packState.windowStart = 0;
          resetAndLoadItems();
        });
      });
      if (cats.length > 8) {
        addFilter(filterPills, packState.showAllCats ? "收起 ▴" : `更多 (${cats.length - 8}) ▾`, false, () => {
          packState.showAllCats = !packState.showAllCats;
          renderToolbar(
            lastToolbarState.cats,
            lastToolbarState.caseTotal,
            lastToolbarState.templateTotal,
            lastToolbarState.models,
            lastToolbarState.topTags,
            lastToolbarState.total,
            lastToolbarState.hiddenSensitiveCount
          );
        }, "is-more");
      }
    }

    const row2RightItems = [];
    if (hiddenSensitiveCount > 0 || packState.includeSensitive) {
      const toggleLabel = packState.includeSensitive
        ? "已显示敏感分类"
        : (hiddenSensitiveCount > 0 ? `显示敏感分类 (${hiddenSensitiveCount})` : "显示敏感分类");
      row2RightItems.push(el("button", {
        type: "button",
        class: "pp-filter-chip" + (packState.includeSensitive ? " is-active" : " is-more"),
        "aria-pressed": String(Boolean(packState.includeSensitive)),
        title: packState.includeSensitive ? "点击重新隐藏敏感分类" : "默认隐藏敏感分类，点击后显示",
        onClick: () => {
          packState.includeSensitive = !packState.includeSensitive;
          packState.windowStart = 0;
          resetAndLoadItems();
        },
      }, toggleLabel));
    }
    if (curPack && curPack.cachedBytes > 0) {
      row2RightItems.push(el("button", {
        type: "button",
        class: "pp-cache-pill",
        title: `本机已缓存 ${curPack.cachedFiles} 张缩略图（${formatBytes(curPack.cachedBytes)}），点击清理缓存`,
        onClick: async () => {
          try {
            const r = await api("POST", `/api/prompt-packs/${encodeURIComponent(curPack.id)}/cache/clear`, {});
            inkFeedback(`释放 ${formatBytes(r?.freedBytes)}`, { tone: "muted", icon: "none" });
            await loadAll();
          } catch (e) { toast(e?.message || "清理缓存失败"); }
        },
      }, `缓存 ${formatBytes(curPack.cachedBytes)} · 清理`));
    }

    const row2Children = [filterPills];
    if (row2RightItems.length > 0) {
      row2Children.push(el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", alignItems: "center" } }, ...row2RightItems));
    }
    toolbarFilters.appendChild(el("div", { class: "pp-toolbar-row2" }, ...row2Children));

    // Row 3 (conditional): Model & TopTags drill-down pills
    const modelList = Array.isArray(models) ? models.filter((m) => m && m.name) : [];
    const activeModelKey = packState.model.trim().toLowerCase();
    const displayModels = modelList.slice();
    if (activeModelKey && !displayModels.some((m) => String(m.name).toLowerCase() === activeModelKey)) {
      displayModels.unshift({ name: packState.model, count: 0 });
    }
    const modelNameSet = new Set(displayModels.map((m) => String(m.name).toLowerCase()));

    const rawTags = Array.isArray(topTags) ? topTags.filter((t) => t && t.name) : [];
    const activeTagKey = packState.tag.trim().toLowerCase();
    const displayTags = rawTags.filter((t) => {
      const tk = String(t.name).toLowerCase();
      return !modelNameSet.has(tk) || tk === activeTagKey;
    });
    if (activeTagKey && !displayTags.some((t) => String(t.name).toLowerCase() === activeTagKey)) {
      displayTags.unshift({ name: packState.tag, count: 0 });
    }

    if (displayModels.length > 0 || displayTags.length > 0) {
      const drillPills = el("div", { class: "pp-filter-pills" });
      if (displayModels.length > 0) {
        drillPills.appendChild(el("span", {
          class: "muted",
          style: { fontSize: "11.5px", whiteSpace: "nowrap" },
        }, "模型"));
        displayModels.forEach((m) => {
          const isAct = activeModelKey === String(m.name).toLowerCase();
          const label = m.count > 0 ? `${m.name} ${m.count}` : m.name;
          addFilter(drillPills, label, isAct, () => {
            packState.model = isAct ? "" : m.name;
            packState.windowStart = 0;
            resetAndLoadItems();
          });
        });
      }
      if (displayModels.length > 0 && displayTags.length > 0) {
        drillPills.appendChild(el("span", { class: "pp-filter-sep", "aria-hidden": "true" }));
      }
      if (displayTags.length > 0) {
        drillPills.appendChild(el("span", {
          class: "muted",
          style: { fontSize: "11.5px", whiteSpace: "nowrap" },
        }, "标签"));
        const activeTagIdx = activeTagKey
          ? displayTags.findIndex((t) => String(t.name).toLowerCase() === activeTagKey)
          : -1;
        const expandedTags = packState.showAllTags || activeTagIdx >= 10;
        const maxVisibleTags = expandedTags ? displayTags.length : 10;
        displayTags.slice(0, maxVisibleTags).forEach((t) => {
          const isAct = activeTagKey === String(t.name).toLowerCase();
          const label = t.count > 0 ? `${t.name} ${t.count}` : t.name;
          addFilter(drillPills, label, isAct, () => {
            packState.tag = isAct ? "" : t.name;
            packState.windowStart = 0;
            resetAndLoadItems();
          });
        });
        if (displayTags.length > 10 && activeTagIdx < 10) {
          addFilter(drillPills, packState.showAllTags ? "收起 ▴" : `更多 (${displayTags.length - 10}) ▾`, false, () => {
            packState.showAllTags = !packState.showAllTags;
            renderToolbar(
              lastToolbarState.cats,
              lastToolbarState.caseTotal,
              lastToolbarState.templateTotal,
              lastToolbarState.models,
              lastToolbarState.topTags,
              lastToolbarState.total,
              lastToolbarState.hiddenSensitiveCount
            );
          }, "is-more");
        }
      }
      toolbarFilters.appendChild(el("div", { class: "pp-toolbar-row2" }, drillPills));
    }

    if (scrollHost && scrollHost.scrollTop !== prevScrollTop) {
      scrollHost.scrollTop = prevScrollTop;
    }
  }

  function renderCaseCard(item, showPackTag) {
    let fav = Boolean(item.favorited);
    const favBtn = el("button", {
      type: "button",
      class: "pp-card-fav" + (fav ? " is-active" : ""),
      title: fav ? "取消收藏" : "收藏此条提示词",
      "aria-label": fav ? "取消收藏" : "收藏",
      onClick: async (e) => {
        e.stopPropagation();
        if (favBtn.disabled) return;
        favBtn.disabled = true;
        const prev = fav;
        fav = !prev;
        favBtn.textContent = fav ? "♥" : "♡";
        favBtn.classList.toggle("is-active", fav);
        try {
          const res = await api("POST", `/api/prompt-packs/${encodeURIComponent(item.packId)}/items/${encodeURIComponent(item.id)}/favorite`, { favorited: fav });
          fav = Boolean(res?.favorited);
          favCount = Math.max(0, favCount + (fav === prev ? 0 : (fav ? 1 : -1)));
          favBtn.textContent = fav ? "♥" : "♡";
          favBtn.classList.toggle("is-active", fav);
          if (packState.onlyFavorited && !fav) resetAndLoadItems();
        } catch (err) {
          fav = prev;
          favBtn.textContent = fav ? "♥" : "♡";
          favBtn.classList.toggle("is-active", fav);
          toast(err?.message || "收藏失败");
        } finally {
          favBtn.disabled = false;
        }
      },
    }, fav ? "♥" : "♡");

    const fetchAndUsePrompt = async (mode) => {
      let fullPrompt = String(item.prompt || "").trim();
      if (!fullPrompt) {
        try {
          const d = await api("GET", `/api/prompt-packs/${encodeURIComponent(item.packId)}/items/${encodeURIComponent(item.id)}`);
          fullPrompt = String(d?.item?.prompt || "").trim();
        } catch (e) {
          toast(e?.message || "获取完整提示词失败");
          return;
        }
      }
      if (!fullPrompt) {
        toast("该条目暂无提示词内容");
        return;
      }
      if (mode === "copy") {
        toast((await copyText(fullPrompt)) ? "提示词已复制" : "复制失败");
      } else {
        ctx.go("create", {
          directPrompt: true,
          forkTitle: item.title || "",
          theme: fullPrompt,
        });
      }
    };

    const hasKnownRatio = Boolean(item.width > 0 && item.height > 0);
    const aspectStyle = hasKnownRatio
      ? { aspectRatio: `${item.width} / ${item.height}` }
      : { aspectRatio: "4 / 5" };

    let imgEl = null;
    if (item.thumbUrl) {
      imgEl = bindRemoteImgRetry(el("img", {
        src: item.thumbUrl,
        alt: item.title || "",
        class: "pp-card-img",
        loading: "lazy",
        decoding: "async",
        dataset: { src: item.thumbUrl, sized: hasKnownRatio ? "1" : "0" },
        onLoad: (ev) => {
          const img = ev.currentTarget;
          if (!hasKnownRatio && img.naturalWidth > 0 && img.naturalHeight > 0) {
            media.style.aspectRatio = `${img.naturalWidth} / ${img.naturalHeight}`;
          }
          img.dataset.sized = "1";
        },
      }));
      const recObs = ensureImgRecycleObserver();
      if (recObs) recObs.observe(imgEl);
    }

    const media = el("div", { class: "pp-card-media", style: aspectStyle },
      imgEl || el("div", { class: "pp-card-text-cover" }, item.promptPreview || item.title),
      showPackTag ? el("span", { class: "pp-card-pack-tag" }, item.packName || item.packId) : null,
      favBtn,
      el("div", { class: "pp-card-hover-bar" },
        el("button", {
          type: "button",
          class: "pp-hover-btn is-primary",
          onClick: (e) => {
            e.stopPropagation();
            if (item.slotCount > 0) {
              openPromptPackDetailModal(item.packId, item.id, ctx, { onFavoriteChanged: () => { if (packState.onlyFavorited) resetAndLoadItems(); } });
            } else {
              fetchAndUsePrompt("remix");
            }
          },
        }, item.slotCount > 0 ? "✨ 填词做同款" : "✨ 做同款"),
        el("button", {
          type: "button",
          class: "pp-hover-btn",
          title: "复制完整提示词",
          onClick: (e) => {
            e.stopPropagation();
            fetchAndUsePrompt("copy");
          },
        }, "📋 复制")
      )
    );

    const subParts = [];
    if (item.categoryName) subParts.push(item.categoryName);
    if (item.slotCount > 0) subParts.push(`含 ${item.slotCount} 处变量`);
    if (item.type === "template") subParts.unshift("✦ 模板");

    return el("article", {
      class: "style-card pp-card",
      onClick: () => openPromptPackDetailModal(item.packId, item.id, ctx, {
        onFavoriteChanged: () => { if (packState.onlyFavorited) resetAndLoadItems(); },
      }),
    },
      media,
      el("div", { class: "pp-card-body" },
        el("div", { class: "pp-card-title", title: item.title }, item.title || "未命名灵感"),
        subParts.length ? el("div", { class: "pp-card-sub" }, subParts.join(" · ")) : null
      )
    );
  }

  function renderTemplateCard(item) {
    const m = item.meta || {};
    return el("article", {
      class: "card pp-tpl-card",
      onClick: () => openPromptPackDetailModal(item.packId, item.id, ctx, {
        onFavoriteChanged: () => { if (packState.onlyFavorited) resetAndLoadItems(); },
      }),
    },
      item.thumbUrl
        ? el("div", { class: "pp-tpl-cover" },
            bindRemoteImgRetry(el("img", { src: item.thumbUrl, alt: item.title || "", loading: "lazy", decoding: "async" })),
            el("span", { class: "pp-tpl-corner" }, "✦ 工业级模板")
          )
        : null,
      el("div", { class: "pp-tpl-body col" },
        el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "6px" } },
          el("strong", { class: "pp-tpl-title" }, item.title),
          item.categoryName ? el("span", { class: "pp-tag-chip" }, item.categoryName) : null
        ),
        m.description ? el("p", { class: "pp-tpl-desc" }, m.description) : null,
        m.useWhen ? el("div", { class: "pp-tpl-when" }, `适用：${m.useWhen}`) : null,
        Array.isArray(m.guidance) && m.guidance.length
          ? el("ul", { class: "pp-tpl-bullets" }, ...m.guidance.slice(0, 2).map((g) => el("li", null, g)))
          : null,
        el("div", { class: "pp-tpl-foot row" },
          el("span", { class: "muted", style: { fontSize: "11.5px" } }, item.packName || ""),
          el("button", {
            type: "button",
            class: "btn btn-sm btn-primary",
            onClick: (e) => {
              e.stopPropagation();
              openPromptPackDetailModal(item.packId, item.id, ctx, {
                onFavoriteChanged: () => { if (packState.onlyFavorited) resetAndLoadItems(); },
              });
            },
          }, "查看 / 套用 →")
        )
      )
    );
  }

  function buildQueryParams(offset, limit) {
    const qs = new URLSearchParams({
      pack: packState.packId || "all",
      limit: String(limit),
      offset: String(offset),
    });
    if (packState.type) qs.set("type", packState.type);
    if (packState.category) qs.set("category", packState.category);
    if (packState.model) qs.set("model", packState.model);
    if (packState.tag) qs.set("tag", packState.tag);
    if (packState.q) qs.set("q", packState.q);
    if (packState.sort === "random") {
      qs.set("sort", "random");
      qs.set("seed", String(packState.seed || 1));
    }
    if (packState.onlyFavorited) qs.set("favorited", "1");
    if (packState.includeSensitive) qs.set("includeSensitive", "1");
    return qs;
  }

  function renderFeedFooter() {
    if (!feedFooterEl) return;
    clear(feedFooterEl);

    const absoluteEnd = Math.min(feedTotal, packState.windowStart + feedLoadedInWindow);
    const hasMoreGlobal = absoluteEnd < feedTotal;
    const hitWindowCap = feedLoadedInWindow >= WINDOW_MAX_ITEMS && hasMoreGlobal;

    if (feedLoadingMore) {
      feedFooterEl.appendChild(el("div", { class: "pp-feed-status" },
        el("span", { class: "pp-feed-dots", "aria-hidden": "true" }, el("i"), el("i"), el("i")),
        el("span", null, "正在加载更多灵感…")
      ));
      return;
    }

    if (feedLastError) {
      feedFooterEl.appendChild(el("div", { class: "pp-feed-status" },
        el("span", { class: "muted" }, `加载失败：${feedLastError}`),
        el("button", { type: "button", class: "btn btn-sm", onClick: () => loadNextBatch() }, "重试")
      ));
      return;
    }

    if (hitWindowCap) {
      const nextFrom = absoluteEnd + 1;
      const nextTo = Math.min(feedTotal, absoluteEnd + WINDOW_MAX_ITEMS);
      feedFooterEl.appendChild(el("div", { class: "pp-feed-segment-bar" },
        packState.windowStart > 0
          ? el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: () => {
                packState.windowStart = Math.max(0, packState.windowStart - WINDOW_MAX_ITEMS);
                scrollStageTop();
                resetAndLoadItems();
              },
            }, `← 上一段`)
          : null,
        el("span", { class: "muted", style: { fontSize: "12px" } }, `为保持流畅低内存，本段已展示 ${feedLoadedInWindow} 条`),
        el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          onClick: () => {
            packState.windowStart = absoluteEnd;
            scrollStageTop();
            resetAndLoadItems();
          },
        }, `继续下一段（第 ${nextFrom}–${nextTo} 条）→`)
      ));
      return;
    }

    if (hasMoreGlobal) {
      feedFooterEl.appendChild(el("div", { class: "pp-feed-status" },
        el("span", { class: "muted" }, `已加载 ${absoluteEnd} / ${feedTotal} 条`),
        el("button", {
          type: "button",
          class: "btn-link",
          style: { fontSize: "12px" },
          onClick: () => loadNextBatch(),
        }, "加载更多")
      ));
      return;
    }

    feedFooterEl.appendChild(el("div", { class: "pp-feed-end" },
      packState.windowStart > 0
        ? el("button", {
            type: "button",
            class: "btn-link",
            style: { fontSize: "12px", marginRight: "10px" },
            onClick: () => {
              packState.windowStart = 0;
              scrollStageTop();
              resetAndLoadItems();
            },
          }, "回到开头")
        : null,
      el("span", null, `— 已浏览全部 ${feedTotal} 条 —`)
    ));
  }

  async function loadNextBatch() {
    if (feedLoadingMore || !feedGridEl || !stage.isConnected) return;
    const absoluteEnd = packState.windowStart + feedLoadedInWindow;
    if (absoluteEnd >= feedTotal || feedLoadedInWindow >= WINDOW_MAX_ITEMS) {
      renderFeedFooter();
      return;
    }

    const seq = querySeq;
    feedLoadingMore = true;
    feedLastError = "";
    renderFeedFooter();

    const remainingInWindow = WINDOW_MAX_ITEMS - feedLoadedInWindow;
    const limit = Math.min(BATCH_SIZE, remainingInWindow);
    const qs = buildQueryParams(absoluteEnd, limit);

    try {
      const res = await api("GET", `/api/prompt-packs/items?${qs.toString()}`);
      if (seq !== querySeq || !stage.isConnected) return;
      const items = res?.items || [];
      feedTotal = Number(res?.total ?? feedTotal);
      syncHitCount(feedTotal);
      const showPackTag = packState.packId === "all" && packsMeta.length > 1;
      const nodes = packState.type === "template"
        ? items.map((it) => renderTemplateCard(it))
        : items.map((it) => renderCaseCard(it, showPackTag));
      if (nodes.length > 0) {
        feedGridEl.append(...nodes);
        feedLoadedInWindow += nodes.length;
      } else {
        feedTotal = packState.windowStart + feedLoadedInWindow;
      }
    } catch (e) {
      if (seq !== querySeq || !stage.isConnected) return;
      feedLastError = e?.message || "网络异常";
    } finally {
      if (seq === querySeq && stage.isConnected) {
        feedLoadingMore = false;
        renderFeedFooter();
        syncFloatDock();
      }
    }
  }

  function bindSentinelObserver() {
    sentinelObserver?.disconnect();
    sentinelObserver = null;
    if (!feedSentinelEl || typeof IntersectionObserver === "undefined") return;
    const scrollRoot = document.getElementById("main") || null;
    sentinelObserver = new IntersectionObserver((entries) => {
      if (!stage.isConnected) {
        disconnectObservers();
        return;
      }
      if (entries.some((e) => e.isIntersecting)) {
        void loadNextBatch();
      }
    }, { root: scrollRoot, rootMargin: "0px 0px 720px 0px" });
    sentinelObserver.observe(feedSentinelEl);
  }

  async function resetAndLoadItems({ retryClearedStaleFilter = false } = {}) {
    if (!packsMeta.length) {
      disconnectObservers();
      syncFloatDock();
      await renderEmptyNoPacks(false);
      return;
    }
    const seq = ++querySeq;
    disconnectObservers();
    feedGridEl = null;
    feedFooterEl = null;
    feedSentinelEl = null;
    feedLoadedInWindow = 0;
    feedLoadingMore = false;
    feedLastError = "";

    const qs = buildQueryParams(packState.windowStart, BATCH_SIZE);

    let res;
    try {
      res = await api("GET", `/api/prompt-packs/items?${qs.toString()}`);
    } catch (e) {
      if (seq !== querySeq || !stage.isConnected) return;
      clear(contentWrap);
      contentWrap.appendChild(el("div", { class: "card row muted" },
        `加载提示词列表失败：${e?.message || e}`,
        el("button", { type: "button", class: "btn btn-sm", onClick: () => resetAndLoadItems() }, "重试")
      ));
      return;
    }
    if (seq !== querySeq || !stage.isConnected) return;

    const items = res?.items || [];
    const total = Number(res?.total || 0);
    const cats = res?.categories || [];
    const models = res?.models || [];
    const topTags = res?.topTags || [];
    const caseTotal = Number(res?.caseTotal || 0);
    const templateTotal = Number(res?.templateTotal || 0);
    const hiddenSensitiveCount = Number(res?.hiddenSensitiveCount || 0);
    feedTotal = total;

    if (!retryClearedStaleFilter && !packState.includeSensitive && total === 0) {
      let cleared = false;
      if (packState.category && !cats.some((c) => c.id === packState.category)) {
        packState.category = "";
        cleared = true;
      }
      if (!packState.q && packState.tag && !topTags.some((t) => String(t.name).toLowerCase() === packState.tag.toLowerCase())) {
        packState.tag = "";
        cleared = true;
      }
      if (cleared) {
        packState.windowStart = 0;
        return resetAndLoadItems({ retryClearedStaleFilter: true });
      }
    }

    if (!items.length && packState.windowStart > 0 && total > 0) {
      packState.windowStart = 0;
      return resetAndLoadItems({ retryClearedStaleFilter });
    }

    renderToolbar(cats, caseTotal, templateTotal, models, topTags, total, hiddenSensitiveCount);
    clear(contentWrap);

    if (!items.length) {
      syncFloatDock();
      const emptyActions = [
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => {
            packState.q = "";
            packState.category = "";
            packState.model = "";
            packState.tag = "";
            packState.type = "";
            packState.sort = "";
            packState.onlyFavorited = false;
            packState.windowStart = 0;
            searchIn.value = "";
            resetAndLoadItems();
          },
        }, "重置全部筛选"),
      ];
      if (!packState.includeSensitive && hiddenSensitiveCount > 0) {
        emptyActions.push(el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => {
            packState.includeSensitive = true;
            packState.windowStart = 0;
            resetAndLoadItems();
          },
        }, `显示敏感分类 (${hiddenSensitiveCount})`));
      }
      contentWrap.appendChild(el("div", { class: "card col insp-empty" },
        el("h3", { style: { margin: 0 } }, packState.onlyFavorited ? "还没有收藏的扩展提示词" : "没有找到匹配的提示词"),
        el("p", { class: "muted", style: { margin: "4px 0 8px" } },
          packState.onlyFavorited
            ? "点击任意提示词卡片右上角的 ♡ 即可快速收藏，方便随时找回。"
            : (!packState.includeSensitive && hiddenSensitiveCount > 0
                ? `试试换一个关键词或清除筛选；当前另有 ${hiddenSensitiveCount} 条敏感分类条目已默认隐藏。`
                : "试试换一个中英文关键词，或清除当前的分类、模型与标签筛选。")
        ),
        el("div", { class: "row", style: { gap: "8px", justifyContent: "center", flexWrap: "wrap" } }, ...emptyActions)
      ));
      return;
    }

    if (packState.windowStart > 0) {
      const segFrom = packState.windowStart + 1;
      const segTo = Math.min(total, packState.windowStart + WINDOW_MAX_ITEMS);
      contentWrap.appendChild(el("div", { class: "pp-segment-banner" },
        el("span", { class: "muted" }, `当前浏览：第 ${segFrom}–${segTo} 条（共 ${total} 条）`),
        el("div", { class: "row", style: { gap: "8px" } },
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => {
              packState.windowStart = Math.max(0, packState.windowStart - WINDOW_MAX_ITEMS);
              resetAndLoadItems();
            },
          }, "← 返回上一段"),
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => {
              packState.windowStart = 0;
              resetAndLoadItems();
            },
          }, "回到开头")
        )
      ));
    }

    const showPackTag = packState.packId === "all" && packsMeta.length > 1;
    if (packState.type === "template") {
      feedGridEl = el("div", { class: "pp-tpl-grid" }, ...items.map((it) => renderTemplateCard(it)));
    } else {
      feedGridEl = masonry({ class: "insp-grid pp-grid" }, items.map((it) => renderCaseCard(it, showPackTag)));
    }
    feedLoadedInWindow = items.length;
    feedSentinelEl = el("div", { class: "pp-feed-sentinel", "aria-hidden": "true" });
    feedFooterEl = el("div", { class: "pp-feed-footer" });

    contentWrap.append(feedGridEl, feedSentinelEl, feedFooterEl);
    renderFeedFooter();
    bindSentinelObserver();
    syncFloatDock();
  }

  async function loadAll() {
    try {
      const res = await api("GET", "/api/prompt-packs");
      if (!stage.isConnected) return;
      packsMeta = Array.isArray(res?.packs) ? res.packs : [];
      totalItemsAll = Number(res?.totalItems || 0);
      totalHiddenSensitiveAll = Number(res?.hiddenSensitiveCount || 0);
      favCount = Number(res?.favoriteCount || 0);
      onPacksMeta?.({ count: packsMeta.length, totalItems: totalItemsAll });
    } catch {
      packsMeta = [];
      totalHiddenSensitiveAll = 0;
    }
    if (!packsMeta.length) {
      await renderEmptyNoPacks(false);
      return;
    }
    await resetAndLoadItems();
  }

  await loadAll();
  return { openMarket, reload: loadAll, destroy: cleanup };
}
