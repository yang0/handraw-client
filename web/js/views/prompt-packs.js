import { api, clear, closeModal, copyText, el, invalidateApiCache, openURL, showModal, toast } from "../api.js";
import { masonry } from "../masonry.js";
import { openLayoutEditorModal, openStyleEditorModal } from "./resource-editor.js";

const PAGE_SIZE_OPTIONS = [24, 48, 96];
const PAGE_SIZE_STORAGE_KEY = "handraw_pp_page_size";

function loadPageSize() {
  try {
    const n = Number(localStorage.getItem(PAGE_SIZE_STORAGE_KEY) || 0);
    if (PAGE_SIZE_OPTIONS.includes(n)) return n;
  } catch {}
  return 24;
}

function savePageSize(n) {
  try {
    localStorage.setItem(PAGE_SIZE_STORAGE_KEY, String(n));
  } catch {}
}

function formatBytes(n) {
  const b = Number(n || 0);
  if (!Number.isFinite(b) || b <= 0) return "0 KB";
  if (b < 1024 * 1024) return `${Math.max(1, Math.round(b / 1024))} KB`;
  return `${(b / (1024 * 1024)).toFixed(1)} MB`;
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

function computePageNumbers(current, totalPages) {
  if (totalPages <= 7) return Array.from({ length: totalPages }, (_, i) => i + 1);
  const pages = [1];
  const left = Math.max(2, current - 1);
  const right = Math.min(totalPages - 1, current + 1);
  if (left > 2) pages.push("…");
  for (let p = left; p <= right; p++) pages.push(p);
  if (right < totalPages - 1) pages.push("…");
  pages.push(totalPages);
  return pages;
}

function buildPaginationBar({ page, pageSize, total, onPageChange, onPageSizeChange }) {
  const totalCount = Math.max(0, Number(total || 0));
  if (totalCount === 0) return null;
  const size = PAGE_SIZE_OPTIONS.includes(Number(pageSize)) ? Number(pageSize) : 24;
  const totalPages = Math.max(1, Math.ceil(totalCount / size));
  const cur = Math.min(Math.max(1, Number(page || 1)), totalPages);

  const goPage = (next) => {
    const target = Math.min(Math.max(1, Number(next || 1)), totalPages);
    if (target === cur) return;
    onPageChange(target);
    scrollStageTop();
  };

  const navBtns = [];
  navBtns.push(el("button", {
    type: "button",
    class: "insp-pager-btn insp-pager-nav-btn",
    disabled: cur <= 1,
    onClick: () => goPage(cur - 1),
  }, "‹ 上一页"));

  computePageNumbers(cur, totalPages).forEach((p) => {
    if (p === "…") {
      navBtns.push(el("span", { class: "insp-pager-ellipsis", "aria-hidden": "true" }, "…"));
      return;
    }
    const isCur = p === cur;
    navBtns.push(el("button", {
      type: "button",
      class: "insp-pager-btn" + (isCur ? " is-active" : ""),
      "aria-current": isCur ? "page" : undefined,
      onClick: () => goPage(p),
    }, String(p)));
  });

  navBtns.push(el("button", {
    type: "button",
    class: "insp-pager-btn insp-pager-nav-btn",
    disabled: cur >= totalPages,
    onClick: () => goPage(cur + 1),
  }, "下一页 ›"));

  const sizeSel = el("select", {
    class: "select insp-pager-size",
    "aria-label": "每页显示条数",
    onChange: () => {
      const nextSize = Number(sizeSel.value);
      if (PAGE_SIZE_OPTIONS.includes(nextSize) && nextSize !== size) {
        savePageSize(nextSize);
        onPageSizeChange(nextSize);
        scrollStageTop();
      }
    },
  }, ...PAGE_SIZE_OPTIONS.map((n) => el("option", { value: String(n), selected: n === size }, `${n} 条/页`)));

  return el("nav", { class: "card insp-pager", "aria-label": "提示词库分页" },
    el("div", { class: "insp-pager-summary" }, `共 ${totalCount} 条 · 第 ${cur} / ${totalPages} 页`),
    totalPages > 1 ? el("div", { class: "insp-pager-pages" }, ...navBtns) : null,
    el("div", { class: "insp-pager-controls" }, sizeSel)
  );
}

const packState = {
  packId: "all", // "all" | specific packId
  type: "", // "" | "case" | "template"
  category: "",
  q: "",
  onlyFavorited: false,
  page: 1,
  pageSize: loadPageSize(),
  showAllCats: false,
};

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
    el("img", { src, alt: title || "", class: "pp-lightbox-img" })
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
    ? el("img", {
        src: imgUrl,
        alt: item.title || "",
        class: "pp-detail-img",
        onClick: () => openImageLightbox(imgUrl, item.title),
        onError: (ev) => {
          if (thumbUrl && ev.currentTarget.src !== thumbUrl) {
            ev.currentTarget.src = thumbUrl;
          }
        },
      })
    : null;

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
    )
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
        toast(favorited ? "♥ 已加入提示词收藏" : "已取消收藏");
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
        toast("✓ 已收入「我的灵感库」（含配图与变量）");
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
  ], { className: "modal-wide" });

  let data = null;
  let activeCat = "";
  let query = "";
  let busyId = "";
  let panelMode = ""; // "" | "manual" | "add-source"
  let mirror = "gitee";

  const load = async (refresh = false) => {
    try {
      const qs = new URLSearchParams({ mirror });
      if (refresh) qs.set("refresh", "1");
      data = await api("GET", `/api/prompt-packs/market?${qs.toString()}`);
      if (data?.defaultMirror) mirror = data.defaultMirror;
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
                  toast(`已移除市场源「${s.name}」`);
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
        class: "pm-seg-btn" + (mirror === "gitee" ? " is-active" : ""),
        onClick: () => { if (mirror !== "gitee") { mirror = "gitee"; load(true); } },
      }, "Gitee 国内"),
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
              const r = await api("POST", "/api/fs/pick-dir", { title: "选择本地提示词库文件夹" });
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
              toast("已订阅新的提示词库市场源");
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
                      toast(`已清理 ${r?.removedFiles || 0} 张缓存图（释放 ${formatBytes(r?.freedBytes)}）`);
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
                      toast(`已更新「${p.name}」`);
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
                if (!window.confirm(`确定卸载「${p.name}」并清理本地缓存（${formatBytes(p.cachedBytes)}）？`)) return;
                busyId = p.id;
                paint();
                try {
                  const res = await api("POST", `/api/prompt-packs/market/${encodeURIComponent(p.id)}/uninstall`, { purgeCache: true });
                  invalidateApiCache(["/api/prompt-packs", "/api/prompt-packs/market"]);
                  data = { ...data, packs: res?.packs || data.packs, sources: res?.sources || data.sources };
                  toast(`已卸载「${p.name}」`);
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

      grid.appendChild(el("article", { class: "pm-card" },
        el("div", { class: "pm-card-top" },
          el("div", { class: "pm-logo", style: { fontSize: "18px" } }, "📚"),
          el("div", { class: "pm-card-who" },
            el("div", { class: "pm-card-name" }, el("strong", null, p.name)),
            el("div", { class: "row", style: { gap: "5px", flexWrap: "wrap" } },
              p.badge ? el("span", { class: "pm-chip soft" }, p.badge) : null,
              p.license ? el("span", { class: "pm-chip soft" }, p.license) : null,
              p.author ? el("span", { class: "muted", style: { fontSize: "11.5px" } }, `by ${p.author}`) : null
            )
          ),
          primaryBtn
        ),
        el("p", { class: "pm-card-desc" }, p.description || "开源提示词库插件，按需加载缓存。"),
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
  if (initialPack) {
    packState.packId = initialPack;
    packState.page = 1;
    packState.category = "";
  }

  const topShell = el("div", { class: "pp-toolbar-shell col" });
  const contentWrap = el("div", { class: "col", style: { gap: "14px" } });
  stage.append(topShell, contentWrap);

  let packsMeta = [];
  let totalItemsAll = 0;
  let favCount = 0;
  let querySeq = 0;

  const openMarket = () => openPromptPackMarketModal(ctx, {
    onChanged: () => loadAll(),
    onSelectPack: (pid) => {
      packState.packId = pid || "all";
      packState.category = "";
      packState.page = 1;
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
                const r = await api("POST", "/api/fs/pick-dir", { title: "选择本地提示词库文件夹" });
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
                packState.page = 1;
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
        grid.appendChild(el("article", { class: "pm-card" },
          el("div", { class: "pm-card-top" },
            el("div", { class: "pm-logo", style: { fontSize: "18px" } }, "📚"),
            el("div", { class: "pm-card-who" },
              el("div", { class: "pm-card-name" }, el("strong", null, p.name)),
              el("div", { class: "row", style: { gap: "5px", flexWrap: "wrap" } },
                p.badge ? el("span", { class: "pm-chip soft" }, p.badge) : null,
                p.license ? el("span", { class: "pm-chip soft" }, p.license) : null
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
                  packState.page = 1;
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

  const searchIn = el("input", {
    type: "search",
    class: "input pp-search-input",
    placeholder: "搜索标题、中英提示词、标签或作者…",
    value: packState.q,
    "aria-label": "搜索扩展提示词库",
  });
  let searchDebounce = null;
  searchIn.addEventListener("input", () => {
    clearTimeout(searchDebounce);
    searchDebounce = setTimeout(() => {
      packState.q = searchIn.value.trim();
      packState.page = 1;
      loadItems();
    }, 130);
  });

  function renderToolbar(cats = [], caseTotal = 0, templateTotal = 0) {
    clear(topShell);
    if (!packsMeta.length) return;

    // Validate selected packId still exists
    if (packState.packId !== "all" && !packsMeta.some((p) => p.id === packState.packId)) {
      packState.packId = "all";
    }
    const curPack = packState.packId !== "all" ? packsMeta.find((p) => p.id === packState.packId) : null;

    // Row 1: Installed pack switcher pills + search + market trigger
    const packPills = el("div", { class: "pp-pack-pills", role: "tablist", "aria-label": "切换提示词库" });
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
          packState.page = 1;
          loadItems();
        },
      }, "全部已装", el("span", { class: "pp-pill-cnt" }, String(totalItemsAll))));
    }
    packsMeta.forEach((p) => {
      const isAct = packState.packId === p.id || (packsMeta.length === 1 && packState.packId === "all");
      packPills.appendChild(el("button", {
        type: "button",
        role: "tab",
        class: "pp-pack-pill" + (isAct ? " is-active" : ""),
        "aria-selected": String(isAct),
        title: p.description || p.name,
        onClick: () => {
          packState.packId = p.id;
          packState.category = "";
          packState.page = 1;
          loadItems();
        },
      }, p.name, el("span", { class: "pp-pill-cnt" }, String(p.count || 0))));
    });

    const row1 = el("div", { class: "pp-toolbar-row1" },
      packPills,
      el("div", { class: "pp-toolbar-right" },
        searchIn,
        el("button", {
          type: "button",
          class: "btn btn-sm pp-market-btn",
          onClick: openMarket,
        }, "＋ 扩展库")
      )
    );

    // Row 2: Type / Favorite / Category lightweight paper pills
    const filterPills = el("div", { class: "pp-filter-pills" });
    const addFilter = (label, active, onClick, extraCls = "") => {
      filterPills.appendChild(el("button", {
        type: "button",
        class: "pp-filter-chip" + (active ? " is-active" : "") + (extraCls ? " " + extraCls : ""),
        onClick,
      }, label));
    };

    const isAll = !packState.onlyFavorited && !packState.type && !packState.category;
    addFilter("全部", isAll, () => {
      packState.onlyFavorited = false;
      packState.type = "";
      packState.category = "";
      packState.page = 1;
      loadItems();
    });
    addFilter(favCount > 0 ? `♥ 收藏 ${favCount}` : "♥ 收藏", packState.onlyFavorited, () => {
      packState.onlyFavorited = !packState.onlyFavorited;
      packState.page = 1;
      loadItems();
    }, "is-fav");
    if (templateTotal > 0) {
      addFilter(`✦ 模板 ${templateTotal}`, packState.type === "template", () => {
        packState.type = packState.type === "template" ? "" : "template";
        packState.category = "";
        packState.page = 1;
        loadItems();
      }, "is-tpl");
    }

    if (cats.length > 0) {
      filterPills.appendChild(el("span", { class: "pp-filter-sep", "aria-hidden": "true" }));
      const maxVisible = packState.showAllCats ? cats.length : 8;
      cats.slice(0, maxVisible).forEach((c) => {
        addFilter(`${c.name} ${c.count}`, packState.category === c.id, () => {
          packState.category = packState.category === c.id ? "" : c.id;
          packState.page = 1;
          loadItems();
        });
      });
      if (cats.length > 8) {
        addFilter(packState.showAllCats ? "收起 ▴" : `更多 (${cats.length - 8}) ▾`, false, () => {
          packState.showAllCats = !packState.showAllCats;
          renderToolbar(cats, caseTotal, templateTotal);
        }, "is-more");
      }
    }

    let cacheBadge = null;
    if (curPack && curPack.cachedBytes > 0) {
      cacheBadge = el("button", {
        type: "button",
        class: "pp-cache-pill",
        title: `本机已缓存 ${curPack.cachedFiles} 张缩略图（${formatBytes(curPack.cachedBytes)}），点击清理缓存`,
        onClick: async () => {
          try {
            const r = await api("POST", `/api/prompt-packs/${encodeURIComponent(curPack.id)}/cache/clear`, {});
            toast(`已清理 ${r?.removedFiles || 0} 张缓存图（释放 ${formatBytes(r?.freedBytes)}）`);
            await loadAll();
          } catch (e) { toast(e?.message || "清理缓存失败"); }
        },
      }, `缓存 ${formatBytes(curPack.cachedBytes)} · 清理`);
    }

    topShell.append(
      row1,
      el("div", { class: "pp-toolbar-row2" }, filterPills, cacheBadge)
    );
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
          if (packState.onlyFavorited && !fav) loadItems();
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

    const aspectStyle = (item.width > 0 && item.height > 0)
      ? { aspectRatio: `${item.width} / ${item.height}` }
      : { aspectRatio: "4 / 5" };

    const media = el("div", { class: "pp-card-media", style: aspectStyle },
      item.thumbUrl
        ? el("img", {
            src: item.thumbUrl,
            alt: item.title || "",
            class: "pp-card-img",
            loading: "lazy",
            decoding: "async",
            onLoad: (ev) => {
              const img = ev.currentTarget;
              if (!item.width && img.naturalWidth > 0 && img.naturalHeight > 0) {
                media.style.aspectRatio = `${img.naturalWidth} / ${img.naturalHeight}`;
              }
            },
          })
        : el("div", { class: "pp-card-text-cover" }, item.promptPreview || item.title),
      showPackTag ? el("span", { class: "pp-card-pack-tag" }, item.packName || item.packId) : null,
      favBtn,
      el("div", { class: "pp-card-hover-bar" },
        el("button", {
          type: "button",
          class: "pp-hover-btn is-primary",
          onClick: (e) => {
            e.stopPropagation();
            if (item.slotCount > 0) {
              openPromptPackDetailModal(item.packId, item.id, ctx, { onFavoriteChanged: () => loadItems() });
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
        onFavoriteChanged: () => loadItems(),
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
        onFavoriteChanged: () => loadItems(),
      }),
    },
      item.thumbUrl
        ? el("div", { class: "pp-tpl-cover" },
            el("img", { src: item.thumbUrl, alt: item.title || "", loading: "lazy", decoding: "async" }),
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
              openPromptPackDetailModal(item.packId, item.id, ctx, { onFavoriteChanged: () => loadItems() });
            },
          }, "查看 / 套用 →")
        )
      )
    );
  }

  async function loadItems() {
    if (!packsMeta.length) {
      await renderEmptyNoPacks(false);
      return;
    }
    const seq = ++querySeq;
    const limit = packState.pageSize || 24;
    const offset = Math.max(0, (packState.page - 1) * limit);
    const qs = new URLSearchParams({
      pack: packState.packId || "all",
      limit: String(limit),
      offset: String(offset),
    });
    if (packState.type) qs.set("type", packState.type);
    if (packState.category) qs.set("category", packState.category);
    if (packState.q) qs.set("q", packState.q);
    if (packState.onlyFavorited) qs.set("favorited", "1");

    let res;
    try {
      res = await api("GET", `/api/prompt-packs/items?${qs.toString()}`);
    } catch (e) {
      if (seq !== querySeq || !stage.isConnected) return;
      clear(contentWrap);
      contentWrap.appendChild(el("div", { class: "card row muted" },
        `加载提示词列表失败：${e?.message || e}`,
        el("button", { type: "button", class: "btn btn-sm", onClick: loadItems }, "重试")
      ));
      return;
    }
    if (seq !== querySeq || !stage.isConnected) return;

    const items = res?.items || [];
    const total = Number(res?.total || 0);
    const cats = res?.categories || [];
    const caseTotal = Number(res?.caseTotal || 0);
    const templateTotal = Number(res?.templateTotal || 0);

    renderToolbar(cats, caseTotal, templateTotal);
    clear(contentWrap);

    if (!items.length && packState.page > 1 && total > 0) {
      packState.page = Math.max(1, Math.ceil(total / limit));
      return loadItems();
    }

    if (!items.length) {
      contentWrap.appendChild(el("div", { class: "card col insp-empty" },
        el("h3", { style: { margin: 0 } }, packState.onlyFavorited ? "还没有收藏的扩展提示词" : "没有找到匹配的提示词"),
        el("p", { class: "muted", style: { margin: "4px 0 8px" } },
          packState.onlyFavorited
            ? "点击任意提示词卡片右上角的 ♡ 即可快速收藏，方便随时找回。"
            : "试试换一个中英文关键词，或清除当前分类筛选。"
        ),
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => {
            packState.q = "";
            packState.category = "";
            packState.type = "";
            packState.onlyFavorited = false;
            packState.page = 1;
            searchIn.value = "";
            loadItems();
          },
        }, "重置全部筛选")
      ));
      return;
    }

    const showPackTag = packState.packId === "all" && packsMeta.length > 1;
    if (packState.type === "template") {
      const tplGrid = el("div", { class: "pp-tpl-grid" }, ...items.map((it) => renderTemplateCard(it)));
      contentWrap.appendChild(tplGrid);
    } else {
      const cards = items.map((it) => renderCaseCard(it, showPackTag));
      contentWrap.appendChild(masonry({ class: "insp-grid pp-grid" }, cards));
    }

    const pager = buildPaginationBar({
      page: packState.page,
      pageSize: limit,
      total,
      onPageChange: (next) => { packState.page = next; loadItems(); },
      onPageSizeChange: (nextSize) => { packState.pageSize = nextSize; packState.page = 1; loadItems(); },
    });
    if (pager) contentWrap.appendChild(pager);
  }

  async function loadAll() {
    try {
      const res = await api("GET", "/api/prompt-packs");
      if (!stage.isConnected) return;
      packsMeta = Array.isArray(res?.packs) ? res.packs : [];
      totalItemsAll = Number(res?.totalItems || 0);
      favCount = Number(res?.favoriteCount || 0);
      onPacksMeta?.({ count: packsMeta.length, totalItems: totalItemsAll });
    } catch {
      packsMeta = [];
    }
    if (!packsMeta.length) {
      await renderEmptyNoPacks(false);
      return;
    }
    await loadItems();
  }

  await loadAll();
  return { openMarket, reload: loadAll };
}
