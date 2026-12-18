import { api, clear, el, showModal, toast } from "../api.js";
import { createTextModelPicker } from "../skills-ui.js";
import { computeParagraphDiff } from "./article-diff.js";

const RECIPE_PRESETS = [
  ["comic_script", "沉浸漫剧剧本（画面+对白）"],
  ["first_person_hook", "第一人称爆款推文"],
  ["faithful_compact", "精简忠实版（去水40%）"],
  ["suspense_fast", "悬疑快节奏版"],
  ["custom", "自定义指令"],
];

/**
 * Adaptation & script rewrite studio with recipes, N:1 bundling, diff view, and batch AI rewrite (#662).
 */
export function renderNovelRewrite(host, {
  projectDir,
  adaptation,
  adaptations = [],
  recipe = {},
  volumes = [],
  flatChapters = [],
  chapterData = null,
  prevHandoff = "",
  modRes = {},
  onAdaptationSwitch = null,
  onTreeRefresh = null,
  onOpenChapter = null,
  onTurnComic = null,
} = {}) {
  clear(host);
  const st = {
    curRecipe: { preset: "comic_script", narrativePov: "third_limited", targetRunes: 1800, keepDialogues: true, stylePrompt: "", ...recipe },
    draft: chapterData?.adaptationText || "",
    handoff: chapterData?.adaptationMeta?.handoffSummary || "",
    title: chapterData?.adaptationTitle || chapterData?.title || "",
    dirty: false,
    saving: false,
    rewriting: false,
    showOriginal: true,
    showDiff: false,
    showRecipeBar: false,
    modelRef: modRes?.sceneModels?.article || modRes?.defaultTextModel || "",
    batchJob: null,
    pollTimer: null,
  };

  const root = el("div", { class: "nsrw-shell" });
  host.appendChild(root);

  function stopPoll() {
    if (st.pollTimer) { clearInterval(st.pollTimer); st.pollTimer = null; }
  }

  async function pollBatchStatus() {
    try {
      const res = await api("GET", `/api/novel-studio/rewrite/batch/status?dir=${encodeURIComponent(projectDir)}`);
      st.batchJob = res?.job || null;
      if (st.batchJob?.status === "running") {
        paint();
      } else {
        stopPoll();
        if (st.batchJob?.status === "done") {
          toast(`✓ 批量改写完成（成功 ${st.batchJob.completed} 章）`);
          onTreeRefresh?.();
        }
        paint();
      }
    } catch {
      stopPoll();
    }
  }

  void api("GET", `/api/novel-studio/rewrite/batch/status?dir=${encodeURIComponent(projectDir)}`).then((res) => {
    if (res?.job?.status === "running") {
      st.batchJob = res.job;
      st.pollTimer = setInterval(() => void pollBatchStatus(), 1800);
      paint();
    }
  }).catch(() => {});

  async function saveDraft(silent = false) {
    if (!chapterData || st.saving) return;
    st.saving = true;
    try {
      const res = await api("PUT", "/api/novel-studio/chapter/adaptation", {
        dir: projectDir,
        adaptation,
        adaptationPath: chapterData.adaptationPath || "",
        sourceKey: chapterData.key,
        sourceChapters: chapterData.sourceChapters?.length ? chapterData.sourceChapters : [chapterData.key],
        title: st.title,
        content: st.draft,
        handoffSummary: st.handoff,
      });
      if (res?.adaptationPath) chapterData.adaptationPath = res.adaptationPath;
      chapterData.adaptationText = st.draft;
      st.dirty = false;
      if (!silent) toast("✓ 改写稿已保存");
      onTreeRefresh?.();
    } catch (e) {
      toast(e?.message || "保存改写稿失败", { type: "error" });
    } finally {
      st.saving = false;
    }
  }

  async function saveRecipe() {
    try {
      await api("PUT", "/api/novel-studio/adaptations/recipe", {
        dir: projectDir,
        adaptation,
        recipe: st.curRecipe,
      });
      toast("✓ 改写配方已保存");
    } catch (e) {
      toast(e?.message || "保存配方失败", { type: "error" });
    }
  }

  async function runRewriteOne() {
    if (!chapterData || st.rewriting) return;
    st.rewriting = true;
    paint();
    try {
      await api("PUT", "/api/novel-studio/adaptations/recipe", { dir: projectDir, adaptation, recipe: st.curRecipe }).catch(() => {});
      const res = await api("POST", "/api/novel-studio/rewrite/one", {
        dir: projectDir,
        adaptation,
        sourceKey: chapterData.key,
        sourceChapters: chapterData.sourceChapters?.length ? chapterData.sourceChapters : [chapterData.key],
        title: st.title,
        prevHandoff,
        modelRef: st.modelRef,
      });
      st.draft = res.adaptationText || "";
      st.handoff = res.handoffSummary || "";
      chapterData.adaptationPath = res.adaptationPath || chapterData.adaptationPath;
      chapterData.adaptationText = st.draft;
      st.dirty = false;
      toast("✓ AI 改写完成并已保存");
      onTreeRefresh?.();
    } catch (e) {
      toast(e?.message || "AI 改写失败", { type: "error" });
    } finally {
      st.rewriting = false;
      paint();
    }
  }

  function openNewAdaptationModal() {
    const nameIn = el("input", { class: "input", placeholder: "如：第一人称爽文版 / 精简解说版" });
    const presetSel = el("select", { class: "select" },
      ...RECIPE_PRESETS.map(([id, lbl]) => el("option", { value: id }, lbl))
    );
    let close = () => {};
    const dlg = showModal("新建改编本", el("div", { class: "col", style: { gap: "10px" } },
      el("label", { class: "col", style: { gap: "4px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "改编本名称"), nameIn),
      el("label", { class: "col", style: { gap: "4px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "默认改写配方"), presetSel)
    ), [
      { label: "取消", onClick: () => close() },
      {
        label: "创建",
        primary: true,
        onClick: async () => {
          const name = nameIn.value.trim();
          if (!name) { toast("请输入名称", { type: "warn" }); return; }
          try {
            const res = await api("POST", "/api/novel-studio/adaptations/create", {
              dir: projectDir,
              name,
              recipe: { ...st.curRecipe, preset: presetSel.value, name },
            });
            close();
            toast(`✓ 已新建改编本「${res.name}」`);
            onAdaptationSwitch?.(res.name);
          } catch (e) {
            toast(e?.message || "创建失败", { type: "error" });
          }
        },
      },
    ]);
    close = dlg?._closeSelf || (() => dlg?.close?.());
  }

  function openBundleModal() {
    const selected = new Set();
    if (chapterData?.key) selected.add(chapterData.key);
    const titleIn = el("input", { class: "input", placeholder: "如：第 01 集 少年入宗" });
    const listBox = el("div", { style: { maxHeight: "340px", overflowY: "auto", display: "flex", flexDirection: "column", gap: "4px", border: "1px solid var(--line)", borderRadius: "8px", padding: "8px" } });
    flatChapters.slice(0, 300).forEach((ch, idx) => {
      const chk = el("input", { type: "checkbox", checked: selected.has(ch.key) });
      chk.addEventListener("change", () => { if (chk.checked) selected.add(ch.key); else selected.delete(ch.key); });
      listBox.appendChild(el("label", { class: "row", style: { gap: "8px", alignItems: "center", fontSize: "12.5px", cursor: "pointer", padding: "3px 4px" } },
        chk,
        el("span", { class: "mono muted", style: { fontSize: "11px" } }, String(idx + 1).padStart(3, "0")),
        el("span", null, ch.title)
      ));
    });
    let close = () => {};
    const dlg = showModal("＋ 新建合集改写（N:1 合并多章）", el("div", { class: "col", style: { gap: "10px" } },
      el("span", { class: "muted", style: { fontSize: "12px" } }, "勾选多章原作合并改写为 1 集漫剧剧本，阅读与对照时会自动拼接对应原作。"),
      titleIn,
      listBox
    ), [
      { label: "取消", onClick: () => close() },
      {
        label: "创建合集",
        primary: true,
        onClick: async () => {
          const ordered = flatChapters.filter((c) => selected.has(c.key)).map((c) => c.key);
          if (ordered.length < 2) { toast("请至少勾选 2 章", { type: "warn" }); return; }
          try {
            const res = await api("POST", "/api/novel-studio/adaptations/bundle", {
              dir: projectDir,
              adaptation,
              title: titleIn.value.trim(),
              sourceKeys: ordered,
            });
            close();
            toast(`✓ 已创建合集「${res.title}」`);
            onOpenChapter?.(ordered[0], { adaptationPath: res.adaptationPath });
          } catch (e) {
            toast(e?.message || "创建合集失败", { type: "error" });
          }
        },
      },
    ]);
    close = dlg?._closeSelf || (() => dlg?.close?.());
  }

  function openBatchRewriteModal() {
    let scope = "range";
    let volDir = volumes[0]?.dir || "";
    const curIdx = flatChapters.findIndex((c) => c.key === chapterData?.key);
    let fromNum = Math.max(1, curIdx + 1);
    let toNum = Math.min(flatChapters.length, fromNum + 4);
    let skipExisting = true;

    const volSel = el("select", { class: "select select-sm" },
      ...volumes.map((v) => el("option", { value: v.dir, selected: v.dir === volDir }, `${v.title}（${v.totalChapters} 章）`))
    );
    volSel.addEventListener("change", () => { volDir = volSel.value; });
    const fromIn = el("input", { class: "input", type: "number", min: "1", max: String(Math.max(1, flatChapters.length)), value: String(fromNum), style: { width: "80px" } });
    const toIn = el("input", { class: "input", type: "number", min: "1", max: String(Math.max(1, flatChapters.length)), value: String(toNum), style: { width: "80px" } });
    fromIn.addEventListener("input", () => { fromNum = Number(fromIn.value) || 1; });
    toIn.addEventListener("input", () => { toNum = Number(toIn.value) || fromNum; });
    const skipChk = el("input", { type: "checkbox", checked: true });
    skipChk.addEventListener("change", () => { skipExisting = skipChk.checked; });

    const scopeSel = el("select", { class: "select select-sm" },
      el("option", { value: "range", selected: true }, "按章节序号区间"),
      el("option", { value: "volume" }, "整卷 / 整篇")
    );
    scopeSel.addEventListener("change", () => { scope = scopeSel.value; });

    let close = () => {};
    const dlg = showModal("📚 批量滚动改写", el("div", { class: "col", style: { gap: "12px" } },
      el("span", { class: "muted", style: { fontSize: "12px" } }, "将使用当前改编本配方顺序改写，自动滚动传递上一章衔接摘要并每章落盘，中途可随时暂停。"),
      el("label", { class: "row", style: { gap: "8px", alignItems: "center" } }, el("span", { style: { minWidth: "60px", fontSize: "12.5px" } }, "范围"), scopeSel),
      el("div", { class: "row", style: { gap: "8px", alignItems: "center" } }, el("span", { style: { minWidth: "60px", fontSize: "12.5px" } }, "区间"), el("span", null, "第"), fromIn, el("span", null, "到第"), toIn, el("span", null, "章")),
      el("div", { class: "row", style: { gap: "8px", alignItems: "center" } }, el("span", { style: { minWidth: "60px", fontSize: "12.5px" } }, "分卷"), volSel),
      el("label", { class: "row", style: { gap: "6px", alignItems: "center", fontSize: "12.5px" } }, skipChk, el("span", null, "跳过已有改写稿的章节"))
    ), [
      { label: "取消", onClick: () => close() },
      {
        label: "开始批量改写",
        primary: true,
        onClick: async () => {
          let keys = [];
          if (scope === "volume") {
            const v = volumes.find((x) => x.dir === volDir);
            keys = (v?.chapters || []).map((c) => c.key);
          } else {
            const lo = Math.max(0, fromNum - 1);
            const hi = Math.min(flatChapters.length, toNum);
            keys = flatChapters.slice(lo, hi).map((c) => c.key);
          }
          if (!keys.length) { toast("范围为空", { type: "warn" }); return; }
          try {
            await api("PUT", "/api/novel-studio/adaptations/recipe", { dir: projectDir, adaptation, recipe: st.curRecipe }).catch(() => {});
            const res = await api("POST", "/api/novel-studio/rewrite/batch/start", {
              dir: projectDir,
              adaptation,
              chapterKeys: keys,
              skipExisting,
              modelRef: st.modelRef,
              initialHandoff: prevHandoff,
            });
            st.batchJob = res.job;
            stopPoll();
            st.pollTimer = setInterval(() => void pollBatchStatus(), 1800);
            close();
            paint();
          } catch (e) {
            toast(e?.message || "启动失败", { type: "error" });
          }
        },
      },
    ]);
    close = dlg?._closeSelf || (() => dlg?.close?.());
  }

  function paint() {
    clear(root);
    const adaptSel = el("select", { class: "select select-sm", "aria-label": "切换改编本" },
      ...adaptations.map((a) => el("option", { value: a, selected: a === adaptation }, `📝 ${a}`))
    );
    adaptSel.addEventListener("change", () => onAdaptationSwitch?.(adaptSel.value));

    const modelWrap = el("div", { class: "row", style: { alignItems: "center" } });
    try {
      const mp = createTextModelPicker(modRes, st.modelRef, "article", (v) => { st.modelRef = v; }, { allowEmpty: true });
      if (mp?.el) modelWrap.append(mp.el);
    } catch {}

    const topbar = el("div", { class: "nsrw-topbar" },
      el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } },
        adaptSel,
        el("button", { type: "button", class: "btn btn-sm", onClick: openNewAdaptationModal }, "＋ 新改编本"),
        el("button", { type: "button", class: "btn btn-sm", onClick: openBundleModal }, "＋ N:1 合集"),
        el("button", { type: "button", class: "btn btn-sm" + (st.showRecipeBar ? " btn-primary" : ""), onClick: () => { st.showRecipeBar = !st.showRecipeBar; paint(); } }, "⚙️ 改写配方"),
        modelWrap
      ),
      el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } },
        el("button", { type: "button", class: "btn btn-sm" + (st.showOriginal ? " is-active" : ""), onClick: () => { st.showOriginal = !st.showOriginal; paint(); } }, st.showOriginal ? "隐藏原作" : "显示原作"),
        el("button", { type: "button", class: "btn btn-sm" + (st.showDiff ? " btn-primary" : ""), onClick: () => { st.showDiff = !st.showDiff; paint(); } }, "🔍 对比改动"),
        el("button", { type: "button", class: "btn btn-sm", onClick: openBatchRewriteModal }, "📚 批量改写"),
        el("button", { type: "button", class: "btn btn-sm btn-primary", disabled: !chapterData || st.rewriting, onClick: () => void runRewriteOne() }, st.rewriting ? "⏳ AI 改写中…" : "✨ AI 改写本章"),
        el("button", { type: "button", class: "btn btn-sm", disabled: !chapterData || st.saving, onClick: () => void saveDraft(false) }, "💾 保存"),
        el("button", { type: "button", class: "btn btn-sm btn-primary", disabled: !chapterData, onClick: async () => { if (st.dirty) await saveDraft(true); onTurnComic?.(); } }, "🎨 转漫画")
      )
    );

    const recipeBar = st.showRecipeBar ? (() => {
      const pSel = el("select", { class: "select select-sm" },
        ...RECIPE_PRESETS.map(([id, lbl]) => el("option", { value: id, selected: st.curRecipe.preset === id }, lbl))
      );
      pSel.addEventListener("change", () => { st.curRecipe.preset = pSel.value; });
      const tIn = el("input", { class: "input", type: "number", min: "500", max: "8000", step: "100", value: String(st.curRecipe.targetRunes || 1800), style: { width: "90px", height: "30px" } });
      tIn.addEventListener("input", () => { st.curRecipe.targetRunes = Number(tIn.value) || 1800; });
      const spIn = el("input", { class: "input", style: { flex: "1", minWidth: "240px", height: "30px" }, placeholder: "自定义改写指令（如：去掉多余旁白、每段不超过两句话、增强反差感…）", value: st.curRecipe.stylePrompt || "" });
      spIn.addEventListener("input", () => { st.curRecipe.stylePrompt = spIn.value; });
      return el("div", { class: "nsrw-recipe-bar" },
        el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } },
          el("span", { class: "muted", style: { fontSize: "12px" } }, "配方"), pSel,
          el("span", { class: "muted", style: { fontSize: "12px" } }, "目标字数"), tIn,
          spIn,
          el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: () => void saveRecipe() }, "保存配方")
        )
      );
    })() : null;

    const batchBanner = st.batchJob?.status === "running" ? el("div", { class: "pc-art-link-banner", style: { margin: "8px 16px 0" } },
      el("span", null, `⏳ 批量改写进行中：${st.batchJob.completed}/${st.batchJob.total}（当前：${st.batchJob.currentLabel || ""}）`),
      el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: async () => {
          await api("POST", "/api/novel-studio/rewrite/batch/stop", { jobId: st.batchJob.id });
          toast("已请求停止批量改写（已完成章节已保存）");
          void pollBatchStatus();
        },
      }, "停止")
    ) : null;

    if (!chapterData) {
      root.append(topbar, recipeBar, batchBanner, el("div", { class: "ns-empty-stage" },
        el("div", { style: { fontSize: "34px" } }, "✍️"),
        el("strong", null, "请从左侧目录选择一章开始改写"),
        el("span", { class: "muted", style: { fontSize: "12.5px" } }, "原作保持只读，改写稿独立保存在「02-改写稿/」，支持多版本与 N:1 合集。")
      ));
      return;
    }

    const body = el("div", { class: "nsrw-body" + (st.showOriginal ? "" : " is-single") });
    if (st.showOriginal) {
      body.appendChild(el("div", { class: "nsrw-pane is-orig" },
        el("div", { class: "nsrw-pane-head" }, `原作参考 · ${chapterData.title}（${chapterData.originalRunes || 0} 字，只读）`),
        el("pre", { class: "nsrw-orig-pre" }, chapterData.original || "（空）")
      ));
    }

    const rightPane = el("div", { class: "nsrw-pane is-edit" });
    const titleIn = el("input", { class: "input", value: st.title, placeholder: "改写稿 / 本集标题", style: { flex: "1", height: "30px", fontWeight: "600" } });
    titleIn.addEventListener("input", () => { st.title = titleIn.value; st.dirty = true; });
    rightPane.appendChild(el("div", { class: "nsrw-pane-head" },
      el("span", null, "改写稿"),
      titleIn,
      el("span", { class: "muted mono", style: { fontSize: "11.5px" } }, `${Array.from(st.draft.trim()).length} 字`)
    ));

    if (st.showDiff) {
      const hunks = computeParagraphDiff(chapterData.original || "", st.draft || "");
      const diffBox = el("div", { class: "nsrw-diff-box" });
      hunks.forEach((hk) => {
        if (hk.kind === "same") {
          diffBox.appendChild(el("div", { class: "nsrw-diff-same" }, hk.newText || hk.oldText));
        } else if (hk.kind === "del") {
          diffBox.appendChild(el("div", { class: "nsrw-diff-del" }, `− ${hk.oldText}`));
        } else if (hk.kind === "add") {
          diffBox.appendChild(el("div", { class: "nsrw-diff-add" }, `+ ${hk.newText}`));
        } else {
          diffBox.appendChild(el("div", { class: "nsrw-diff-del" }, `− ${hk.oldText}`));
          diffBox.appendChild(el("div", { class: "nsrw-diff-add" }, `+ ${hk.newText}`));
        }
      });
      rightPane.appendChild(diffBox);
    } else {
      const ta = el("textarea", {
        class: "textarea nsrw-editor",
        placeholder: "点击右上角「✨ AI 改写本章」，或直接在这里编写漫剧改编稿…",
      }, st.draft);
      ta.addEventListener("input", () => { st.draft = ta.value; st.dirty = true; });
      rightPane.appendChild(ta);
    }

    const hsIn = el("input", {
      class: "input",
      style: { height: "28px", fontSize: "11.5px" },
      placeholder: "本章衔接摘要（供下一章改写与画布接力参考，AI 改写会自动生成）",
      value: st.handoff,
    });
    hsIn.addEventListener("input", () => { st.handoff = hsIn.value; st.dirty = true; });
    rightPane.appendChild(el("div", { class: "nsrw-handoff-row" },
      el("span", { class: "muted", style: { fontSize: "11px", whiteSpace: "nowrap" } }, "衔接摘要"),
      hsIn
    ));

    body.appendChild(rightPane);
    root.append(topbar, recipeBar, batchBanner, body);
  }

  paint();
  return () => stopPoll();
}
