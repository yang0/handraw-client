import { api, clear, closeDialogModal, el, inkFeedback, openDialogModal, toast } from "./api.js";
import { maybeHandleGenerationPermissionError, preflightGeneratePermissions } from "./economy.js";
import { openLayoutEditorModal, openStyleEditorModal } from "./views/resource-editor.js";
import { openExtensionSubmitModal } from "./views/plugins-channels.js";
import { resourceCategory, resourceDisplayCode, resourceId, resourceName } from "./views/studio-controls.js";

let cachedStyles = null;
let cachedLayouts = null;
let cachedRecipes = null;

window.addEventListener("handraw:custom-resource-saved", () => {
  cachedStyles = null;
  cachedLayouts = null;
  cachedRecipes = null;
});

function mergeUniqueResources(primary = [], mine = []) {
  const out = [];
  const seen = new Set();
  for (const it of [...mine, ...primary]) {
    if (!it || typeof it !== "object") continue;
    const id = String(resourceId(it) || "").trim().toUpperCase();
    if (id && seen.has(id)) continue;
    if (id) seen.add(id);
    out.push(it);
  }
  return out;
}

async function ensureCatalog({ refreshRecipes = false } = {}) {
  const tasks = [];
  if (!cachedStyles) {
    tasks.push(
      Promise.all([
        api("GET", "/api/resources/styles").catch(() => ({ items: [] })),
        api("GET", "/api/mine/styles").catch(() => ({ items: [] })),
      ]).then(([pub, mine]) => {
        const mineItems = (mine?.items || []).map((v) => ({ ...v, source: v.source || "mine" }));
        cachedStyles = mergeUniqueResources(pub?.items || [], mineItems);
      })
    );
  }
  if (!cachedLayouts) {
    tasks.push(
      Promise.all([
        api("GET", "/api/resources/layouts").catch(() => ({ items: [] })),
        api("GET", "/api/mine/layouts").catch(() => ({ items: [] })),
      ]).then(([pub, mine]) => {
        const mineItems = (mine?.items || []).map((v) => ({ ...v, source: v.source || "mine" }));
        cachedLayouts = mergeUniqueResources(pub?.items || [], mineItems);
      })
    );
  }
  if (!cachedRecipes || refreshRecipes) {
    tasks.push(
      api("GET", "/api/mine/recipes")
        .then((res) => { cachedRecipes = Array.isArray(res?.items) ? res.items : []; })
        .catch(() => { cachedRecipes = cachedRecipes || []; })
    );
  }
  if (tasks.length) await Promise.all(tasks);
}

function buildResourceHaystack(item) {
  if (!item || typeof item !== "object") return "";
  return [
    item.number,
    item.id,
    item.communityCode,
    item.published?.code,
    item.nameZh,
    item.name_zh,
    item.name,
    item.generation_name,
    item.name_en,
    item.category,
    item.category_zh,
    item.group,
    item.groupZh,
    resourceCategory(item),
    item.reference,
    item.traits,
  ]
    .filter(Boolean)
    .join(" ")
    .toLowerCase();
}

export function initPalette(ctx) {
  const dlg = document.getElementById("cmd-dialog");
  const input = document.getElementById("cmd-input");
  const results = document.getElementById("cmd-results");
  if (!dlg || !input || !results) return;

  let selected = 0;
  let rows = [];
  let searchSeq = 0;
  let worksTimer = null;
  let worksAbort = null;
  let composing = false;

  const cancelPendingWorksSearch = () => {
    if (worksTimer) {
      clearTimeout(worksTimer);
      worksTimer = null;
    }
    if (worksAbort) {
      try { worksAbort.abort(); } catch {}
      worksAbort = null;
    }
  };

  const open = async () => {
    cancelPendingWorksSearch();
    searchSeq++;
    dlg.returnValue = "";
    openDialogModal(dlg);
    input.value = "";
    input.focus({ preventScroll: true });
    render("");
    await ensureCatalog({ refreshRecipes: true });
    if (dlg.open || dlg.hasAttribute("open")) {
      render(input.value);
    }
  };

  dlg.addEventListener("close", cancelPendingWorksSearch);
  document.getElementById("btn-cmd")?.addEventListener("click", open);
  window.addEventListener("keydown", (e) => {
    if (e.isComposing || e.keyCode === 229) return;
    if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "k") {
      e.preventDefault();
      if (dlg.open || dlg.hasAttribute("open")) closeDialogModal(dlg, "");
      else open();
    }
  });

  const baseActions = () => [
    // Default top 6 high-frequency creator destinations
    { label: "✨ 生图工作台", hint: "生图 · 单图/组图/精修", keywords: "create 打开生图工作台", run: () => ctx.go("create") },
    { label: "🎬 有声漫工作台", hint: "有声漫 · 小说拆章/改写/定妆/配音成片", keywords: "comic novel 小说漫剧 有声漫", run: () => ctx.go("comic") },
    { label: "✦ 灵感复刻", hint: "复刻 · 换画风/借版式/提角色", keywords: "remix 打开灵感复刻", run: () => ctx.go("remix", { fresh: true }) },
    { label: "🧩 自由画布", hint: "画布 · 节点流水线/批量出图", keywords: "canvas 打开自由画布", run: () => ctx.go("canvas") },
    { label: "📦 资产库", hint: "资产 · 角色/道具/场景锁脸", keywords: "asset-kits 打开资产库", run: () => ctx.go("asset-kits") },
    { label: "📖 使用帮助 (F1)", hint: "帮助 · AI 界面向导", keywords: "help f1 打开使用帮助", run: () => window.__handrawOpenHelp?.() },
    // Secondary views & creation utilities
    { label: "📰 文章工作台", hint: "创作 · Markdown/配图/公众号排版", keywords: "article 打开文章到图文", run: () => ctx.go("article") },
    { label: "🔥 爆款雷达", hint: "爆款 · 选题决策/对标", keywords: "viral 打开爆款雷达 选题", run: () => ctx.go("viral") },
    { label: "⚗️ 蒸馏工坊", hint: "蒸馏 · 主编/写手", keywords: "distill 打开蒸馏工坊", run: () => ctx.go("distill") },
    { label: "本地作品库", hint: "作品", keywords: "works 历史成图", run: () => ctx.go("works") },
    { label: "浏览风格画廊", hint: "画廊", keywords: "atlas 画风图型库", run: () => ctx.go("atlas") },
    { label: "打开灵感库", hint: "灵感", keywords: "inspirations", run: () => ctx.go("inspirations") },
    { label: "管理生图配方", hint: "生图 · 配方", keywords: "recipes", run: () => ctx.go("create", { openRecipes: true }) },
    {
      label: "＋ 新建我的画风",
      hint: "新建 · 画风",
      run: () => openStyleEditorModal({}, () => {
        cachedStyles = null;
        if (location.hash === "#atlas") ctx.go("atlas", { tab: "styles", group: "__mine" });
      }),
    },
    {
      label: "＋ 新建我的图型",
      hint: "新建 · 图型",
      run: () => openLayoutEditorModal({}, () => {
        cachedLayouts = null;
        if (location.hash === "#atlas") ctx.go("atlas", { tab: "layouts", group: "mine" });
      }),
    },
    { label: "管理我的画风", hint: "画廊 · 我的", run: () => ctx.go("atlas", { tab: "styles", group: "__mine" }) },
    { label: "管理我的图型", hint: "画廊 · 我的", run: () => ctx.go("atlas", { tab: "layouts", group: "mine" }) },
    { label: "插件与官方市场", hint: "插件", keywords: "plugins skills", run: () => ctx.go("plugins") },
    {
      label: "🧩 推荐或提交插件",
      hint: "插件 · 自研/推荐",
      run: () => openExtensionSubmitModal(ctx, { channel: "plugin", role: "recommend" }),
    },
    { label: "⚙ 打开软件设置", hint: "设置 · 模型/存储", keywords: "settings", run: () => ctx.go("settings") },
    { label: "去首页", hint: "视图", keywords: "home", run: () => ctx.go("home") },
    {
      label: "复制最后一张图",
      hint: "操作",
      run: async () => {
        const w = await api("GET", "/api/works?limit=1");
        const im = w.items?.[0]?.images?.[0];
        if (!im) return toast("暂无已生成的图片");
        await api("POST", `/api/images/${encodeURIComponent(im.id)}/copy`);
        inkFeedback("已复制图片", { icon: "copy" });
      },
    },
    { label: "检查版本更新", hint: "操作", run: () => api("POST", "/api/update/check").then(() => inkFeedback("已检查更新")) },
  ];

  function buildSyncRows(q) {
    const out = [];
    if (q.startsWith("/") && q.includes(" ")) {
      const sp = q.indexOf(" ");
      const rName = q.slice(1, sp).trim();
      const theme = q.slice(sp + 1).trim();
      out.push({
        label: `用「${rName}」快速生成：${theme}`,
        hint: "回车立即生成",
        run: async () => {
          await ensureCatalog();
          const [recRes, settRes, modRes] = await Promise.all([
            cachedRecipes ? Promise.resolve({ items: cachedRecipes }) : api("GET", "/api/mine/recipes").catch(() => ({ items: [] })),
            api("GET", "/api/settings").catch(() => ({ settings: {} })),
            api("GET", "/api/models").catch(() => ({})),
          ]);
          const rec = (recRes.items || []).find((x) => String(x?.name || "").includes(rName) || x?.id === rName);
          const inputObj = rec
            ? { style: rec.styleIds?.[0] || "", style2: rec.styleIds?.[1] || "", layout: rec.layoutId || "", color: (rec.colors || []).join(","), ratio: rec.ratio || "3:4", mode: rec.mode || "graphic-text", theme }
            : { style: "FA-002", theme };
          const effModelRef = settRes?.settings?.defaultModel || modRes?.defaultModel || "site:gpt-image-2.6";
          const runQuickGen = async () => {
            if (preflightGeneratePermissions({
              model: effModelRef,
              modelRef: effModelRef,
              items: [inputObj],
              styles: cachedStyles || [],
              layouts: cachedLayouts || [],
              actionLabel: "解锁并快速生成",
              onUnlocked: () => { void runQuickGen(); },
            })) {
              return;
            }
            try {
              await api("POST", "/api/generate", { mode: "quick", title: theme, modelRef: effModelRef, input: inputObj });
              toast("已加入后台生成队列");
              ctx.go("works");
            } catch (e) {
              if (maybeHandleGenerationPermissionError(e, {
                styles: cachedStyles || [],
                layouts: cachedLayouts || [],
                resolution: "1k",
                actionLabel: "解锁并重新生成",
                onRetry: () => { void runQuickGen(); },
              })) {
                return;
              }
              toast(e?.message || "快速生成失败", { type: "error" });
            }
          };
          await runQuickGen();
        },
      });
    }

    const ql = q.toLowerCase();
    for (const a of baseActions()) {
      const hay = `${a.label} ${a.hint} ${a.keywords || ""}`.toLowerCase();
      if (!ql || hay.includes(ql)) out.push(a);
    }

    if (cachedRecipes && ql) {
      const recHits = cachedRecipes.filter((r) => {
        const hay = [
          r?.name,
          r?.id,
          ...(Array.isArray(r?.styleIds) ? r.styleIds : []),
          r?.layoutId,
          r?.ratio,
        ].filter(Boolean).join(" ").toLowerCase();
        return hay.includes(ql);
      }).slice(0, 5);
      for (const rec of recHits) {
        const spec = [...(rec.styleIds || []), rec.layoutId].filter(Boolean).join(" + ");
        out.push({
          label: `配方 · ${rec.name || "未命名配方"}${spec ? ` (${spec})` : ""}`,
          hint: "我的配方",
          run: () => ctx.go("create", { recipe: rec }),
        });
      }
    }

    if (cachedStyles && ql) {
      const hits = cachedStyles.filter((s) => buildResourceHaystack(s).includes(ql)).slice(0, 8);
      for (const s of hits) {
        const code = resourceDisplayCode(s);
        const name = resourceName(s) || s.nameZh || s.name_zh || s.name || s.generation_name || code;
        const targetId = s.number || s.id;
        out.push({
          label: code && code !== name ? `${code} · ${name}` : name,
          hint: resourceCategory(s) ? `画风 · ${resourceCategory(s)}` : "画风",
          run: () => ctx.go("atlas", { tab: "styles", openStyle: targetId }),
        });
      }
    }

    if (cachedLayouts && ql) {
      const hits = cachedLayouts.filter((l) => buildResourceHaystack(l).includes(ql)).slice(0, 6);
      for (const l of hits) {
        const code = resourceDisplayCode(l);
        const name = resourceName(l) || l.nameZh || l.name_zh || l.name || code;
        const targetId = l.id || l.number;
        out.push({
          label: code && code !== name ? `${code} · ${name}` : name,
          hint: resourceCategory(l) ? `图型 · ${resourceCategory(l)}` : "图型",
          run: () => ctx.go("atlas", { tab: "layouts", q: targetId }),
        });
      }
    }

    return out;
  }

  function render(rawQ) {
    const q = (rawQ || "").trim();
    cancelPendingWorksSearch();
    const mySeq = ++searchSeq;
    const syncRows = buildSyncRows(q);
    rows = syncRows;
    selected = 0;
    drawRows();

    if (!q || q.startsWith("/")) return;

    worksTimer = setTimeout(async () => {
      worksTimer = null;
      if (mySeq !== searchSeq || !(dlg.open || dlg.hasAttribute("open"))) return;
      const ctrl = new AbortController();
      worksAbort = ctrl;
      try {
        const res = await api("GET", `/api/works?q=${encodeURIComponent(q)}&limit=6`, null, { signal: ctrl.signal });
        if (mySeq !== searchSeq || ctrl.signal.aborted) return;
        const items = Array.isArray(res?.items) ? res.items : [];
        if (!items.length) return;
        const workRows = items.map((w) => {
          const title = String(w?.title || w?.prompt || w?.input?.theme || "未命名作品").trim().slice(0, 46);
          const imgCnt = Array.isArray(w?.images) ? w.images.length : 0;
          return {
            label: `🖼 ${title}`,
            hint: imgCnt > 1 ? `本地作品 · ${imgCnt} 图` : "本地作品",
            run: () => ctx.go("works", w?.id ? { openRun: w.id } : {}),
          };
        });
        const prevSelectedRow = rows[selected];
        rows = [...syncRows, ...workRows];
        const keptIdx = prevSelectedRow ? rows.indexOf(prevSelectedRow) : 0;
        selected = keptIdx >= 0 ? keptIdx : 0;
        drawRows();
      } catch {
        // Ignore aborted or transient search errors
      } finally {
        if (worksAbort === ctrl) worksAbort = null;
      }
    }, 150);
  }

  function drawRows() {
    clear(results);
    if (rows.length === 0) {
      results.appendChild(el("div", { class: "muted", style: { padding: "12px" } }, "没有匹配项"));
      return;
    }
    rows.forEach((row, idx) => {
      const btn = el(
        "button",
        {
          type: "button",
          class: "cmd-row" + (idx === selected ? " selected" : ""),
          onClick: () => {
            closeDialogModal(dlg, "");
            row.run();
          },
        },
        el("span", null, row.label),
        el("span", { class: "badge" }, row.hint)
      );
      results.appendChild(btn);
    });
  }

  input.addEventListener("compositionstart", () => { composing = true; });
  input.addEventListener("compositionend", () => {
    composing = false;
    render(input.value);
  });
  input.addEventListener("input", (e) => {
    if (composing || e.isComposing) return;
    render(input.value);
  });
  input.addEventListener("keydown", (e) => {
    if (composing || e.isComposing || e.keyCode === 229) return;
    if (e.key === "ArrowDown") {
      e.preventDefault();
      selected = Math.min(rows.length - 1, selected + 1);
      drawRows();
    } else if (e.key === "ArrowUp") {
      e.preventDefault();
      selected = Math.max(0, selected - 1);
      drawRows();
    } else if (e.key === "Enter" && rows[selected]) {
      e.preventDefault();
      const fn = rows[selected].run;
      closeDialogModal(dlg, "");
      fn();
    }
  });
}
