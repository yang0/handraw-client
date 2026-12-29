import { api, clear, closeDialogModal, el, inkFeedback, openDialogModal, toast } from "./api.js";
import { maybeHandleGenerationPermissionError, preflightGeneratePermissions } from "./economy.js";
import { openLayoutEditorModal, openStyleEditorModal } from "./views/resource-editor.js";
import { openExtensionSubmitModal } from "./views/plugins-channels.js";

let cachedStyles = null;
let cachedLayouts = null;

window.addEventListener("handraw:custom-resource-saved", () => {
  cachedStyles = null;
  cachedLayouts = null;
});

async function ensureCatalog() {
  if (!cachedStyles) {
    const r = await api("GET", "/api/resources/styles").catch(() => ({ items: [] }));
    cachedStyles = r.items || [];
  }
  if (!cachedLayouts) {
    const r = await api("GET", "/api/resources/layouts").catch(() => ({ items: [] }));
    cachedLayouts = r.items || [];
  }
}

export function initPalette(ctx) {
  const dlg = document.getElementById("cmd-dialog");
  const input = document.getElementById("cmd-input");
  const results = document.getElementById("cmd-results");
  let selected = 0;
  let rows = [];

  const open = async () => {
    dlg.returnValue = "";
    openDialogModal(dlg);
    input.value = "";
    input.focus();
    await ensureCatalog();
    render("");
  };

  document.getElementById("btn-cmd")?.addEventListener("click", open);
  window.addEventListener("keydown", (e) => {
    if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "k") {
      e.preventDefault();
      if (dlg.open || dlg.hasAttribute("open")) closeDialogModal(dlg, "");
      else open();
    }
  });

  const baseActions = () => [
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
    { label: "去首页", hint: "视图", run: () => ctx.go("home") },
    { label: "打开生图工作台", hint: "生图", run: () => ctx.go("create") },
    { label: "✦ 打开灵感复刻", hint: "复刻 · 仅换画风/借风重做/提画风/提角色", run: () => ctx.go("remix", { fresh: true }) },
    { label: "管理生图配方", hint: "生图", run: () => ctx.go("create", { openRecipes: true }) },
    { label: "⚗️ 打开蒸馏工坊", hint: "蒸馏 · 主编/写手", run: () => ctx.go("distill") },
    { label: "📦 打开资产库", hint: "资产 · 角色/道具/场景", run: () => ctx.go("asset-kits") },
    { label: "🔥 打开爆款雷达", hint: "爆款 · 选题/对标", run: () => ctx.go("viral") },
    { label: "打开灵感库", hint: "灵感", run: () => ctx.go("inspirations") },
    { label: "打开文章到图文", hint: "创作", run: () => ctx.go("article") },
    { label: "打开自由画布", hint: "创作", run: () => ctx.go("canvas") },
    { label: "浏览风格画廊", hint: "画廊", run: () => ctx.go("atlas") },
    { label: "本地作品库", hint: "作品", run: () => ctx.go("works") },
    {
      label: "🧩 推荐或提交插件",
      hint: "插件 · 自研/推荐",
      run: () => openExtensionSubmitModal(ctx, { channel: "plugin", role: "recommend" }),
    },
    { label: "插件与官方市场", hint: "插件", run: () => ctx.go("plugins") },
    { label: "📖 打开使用帮助 (F1)", hint: "帮助 · AI 界面向导", run: () => window.__handrawOpenHelp?.() },
    { label: "⚙ 打开软件设置", hint: "设置 · 模型/存储", run: () => ctx.go("settings") },
    { label: "检查版本更新", hint: "操作", run: () => api("POST", "/api/update/check").then(() => inkFeedback("已检查更新")) },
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
  ];

  async function render(q) {
    q = (q || "").trim();
    rows = [];

    if (q.startsWith("/") && q.includes(" ")) {
      const sp = q.indexOf(" ");
      const rName = q.slice(1, sp).trim();
      const theme = q.slice(sp + 1).trim();
      rows.push({
        label: `用「${rName}」快速生成：${theme}`,
        hint: "回车立即生成",
        run: async () => {
          await ensureCatalog();
          const [recRes, settRes, modRes] = await Promise.all([
            api("GET", "/api/mine/recipes").catch(() => ({ items: [] })),
            api("GET", "/api/settings").catch(() => ({ settings: {} })),
            api("GET", "/api/models").catch(() => ({})),
          ]);
          const rec = (recRes.items || []).find((x) => x.name.includes(rName) || x.id === rName);
          const inputObj = rec ? { style: rec.styleIds?.[0] || "", style2: rec.styleIds?.[1] || "", layout: rec.layoutId || "", color: (rec.colors || []).join(","), ratio: rec.ratio || "3:4", mode: rec.mode || "graphic-text", theme } : { style: "FA-002", theme };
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
      if (!ql || a.label.toLowerCase().includes(ql) || a.hint.toLowerCase().includes(ql)) rows.push(a);
    }

    if (cachedStyles) {
      const hits = cachedStyles.filter((s) =>
        !ql || s.number.toLowerCase().includes(ql) || (s.generation_name || "").toLowerCase().includes(ql) || (s.reference || "").toLowerCase().includes(ql) || (s.traits || "").toLowerCase().includes(ql)
      ).slice(0, 8);
      for (const s of hits) {
        rows.push({
          label: `${s.number} · ${s.nameZh || s.generation_name}`,
          hint: "画风",
          run: () => ctx.go("atlas", { openStyle: s.number }),
        });
      }
    }

    if (cachedLayouts && ql) {
      const hits = cachedLayouts.filter((l) => l.id.toLowerCase().includes(ql) || (l.name || "").toLowerCase().includes(ql)).slice(0, 5);
      for (const l of hits) {
        rows.push({
          label: `${l.id} · ${l.name}`,
          hint: "图型",
          run: () => ctx.go("atlas", { tab: "layouts", q: l.id }),
        });
      }
    }

    selected = 0;
    drawRows();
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

  input.addEventListener("input", () => render(input.value));
  input.addEventListener("keydown", (e) => {
    if (e.isComposing || e.keyCode === 229) return;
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
