import { api, clear, el, showModal, toast } from "../api.js";
import { createTextModelPicker } from "../skills-ui.js";
import { computeParagraphDiff } from "./article-diff.js";

const RECIPE_PRESETS = [
  {
    id: "comic_script",
    icon: "🎬",
    label: "漫剧剧本",
    desc: "强画面动作 + 精炼对白，直接配分镜",
    placeholder: "补充改写要求（可选），如：重点突出动作神态、去掉多余心理旁白、每段不超过两句…",
  },
  {
    id: "first_person_hook",
    icon: "🔥",
    label: "第一人称推文",
    desc: "强代入感 + 开篇 3 秒钩子 + 卡点",
    placeholder: "补充改写要求（可选），如：开头直接从冲突切入、口语化更强、结尾留悬念…",
  },
  {
    id: "faithful_compact",
    icon: "✂️",
    label: "精简忠实",
    desc: "忠于原著视角与文风，去水约 40%",
    placeholder: "补充改写要求（可选），如：保留核心金句、只删重复铺垫与冗长环境描写…",
  },
  {
    id: "suspense_fast",
    icon: "⚡",
    label: "悬疑快节奏",
    desc: "放大冲突、反差与伏笔反转",
    placeholder: "补充改写要求（可选），如：突出反派压迫感、加快转场节奏、制造两次小反转…",
  },
  {
    id: "custom",
    icon: "✏️",
    label: "自定义",
    desc: "完全按你的指令自由改写",
    placeholder: "请输入你的改写要求，如：改成轻松吐槽风格，把反派写得更蠢萌，保留原著核心剧情…",
  },
];

const QUICK_CHIPS = [
  "加强结尾卡点",
  "更短更紧凑",
  "突出画面动作细节",
  "保留高光对白",
  "去掉冗余心理描写",
];

const TARGET_RUNE_OPTIONS = [1200, 1800, 2500, 3500];

/**
 * Adaptation & script rewrite studio with visible recipe presets, inline prompt command bar,
 * clean toolbar hierarchy, N:1 bundling, diff view, and batch AI rewrite (#662, #665).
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
    cmdCollapsed: false,
    moreMenuOpen: false,
    modelRef: modRes?.sceneModels?.article || modRes?.defaultTextModel || "",
    batchJob: null,
    pollTimer: null,
    recipeSaveTimer: null,
  };

  const root = el("div", { class: "nsrw-shell" });
  host.appendChild(root);

  const onDocClick = () => {
    if (st.moreMenuOpen) {
      st.moreMenuOpen = false;
      paint();
    }
  };
  document.addEventListener("click", onDocClick);

  function stopPoll() {
    if (st.pollTimer) { clearInterval(st.pollTimer); st.pollTimer = null; }
  }

  function scheduleRecipeSave() {
    if (st.recipeSaveTimer) clearTimeout(st.recipeSaveTimer);
    st.recipeSaveTimer = setTimeout(() => {
      st.recipeSaveTimer = null;
      void api("PUT", "/api/novel-studio/adaptations/recipe", {
        dir: projectDir,
        adaptation,
        recipe: st.curRecipe,
      }).catch(() => {});
    }, 500);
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
      paint();
    } catch (e) {
      toast(e?.message || "保存改写稿失败", { type: "error" });
    } finally {
      st.saving = false;
    }
  }

  async function runRewriteOne() {
    if (!chapterData || st.rewriting) return;
    if (st.curRecipe.preset === "custom" && !(st.curRecipe.stylePrompt || "").trim()) {
      toast("已选「自定义」配方，请先在输入框填写你的改写要求", { type: "warn" });
      return;
    }
    st.rewriting = true;
    paint();
    try {
      if (st.recipeSaveTimer) { clearTimeout(st.recipeSaveTimer); st.recipeSaveTimer = null; }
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
      ...RECIPE_PRESETS.map((p) => el("option", { value: p.id }, `${p.icon} ${p.label} — ${p.desc}`))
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
    const rangeRow = el("div", { class: "row", style: { gap: "8px", alignItems: "center" } }, el("span", { style: { minWidth: "56px", fontSize: "12.5px" } }, "区间"), el("span", null, "第"), fromIn, el("span", null, "到第"), toIn, el("span", null, "章"));
    const volRow = el("div", { class: "row hidden", style: { gap: "8px", alignItems: "center" } }, el("span", { style: { minWidth: "56px", fontSize: "12.5px" } }, "分卷"), volSel);
    scopeSel.addEventListener("change", () => {
      scope = scopeSel.value;
      rangeRow.classList.toggle("hidden", scope !== "range");
      volRow.classList.toggle("hidden", scope !== "volume");
    });

    const curPreset = RECIPE_PRESETS.find((p) => p.id === st.curRecipe.preset) || RECIPE_PRESETS[0];
    let close = () => {};
    const dlg = showModal("📚 批量滚动改写", el("div", { class: "col", style: { gap: "12px" } },
      el("div", { class: "pc-art-link-banner" },
        el("span", null, `将沿用当前配方：${curPreset.icon} ${curPreset.label}（约 ${st.curRecipe.targetRunes || 1800} 字/章），自动传递前情提要并逐章落盘。`)
      ),
      el("label", { class: "row", style: { gap: "8px", alignItems: "center" } }, el("span", { style: { minWidth: "56px", fontSize: "12.5px" } }, "范围"), scopeSel),
      rangeRow,
      volRow,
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

  function appendQuickChip(text) {
    const cur = (st.curRecipe.stylePrompt || "").trim();
    if (cur.includes(text)) return;
    st.curRecipe.stylePrompt = cur ? `${cur}；${text}` : text;
    scheduleRecipeSave();
    paint();
  }

  function paint() {
    clear(root);
    const curPreset = RECIPE_PRESETS.find((p) => p.id === st.curRecipe.preset) || RECIPE_PRESETS[0];
    const hasDraft = Boolean((st.draft || "").trim());

    // 1. Calm, focused topbar (Adaptation version on left; Save + Turn Comic on right; low-frequency items in "···" menu)
    const adaptSel = el("select", { class: "select select-sm nsrw-adapt-sel", "aria-label": "切换改编本" },
      ...adaptations.map((a) => el("option", { value: a, selected: a === adaptation }, `📝 ${a}`))
    );
    adaptSel.addEventListener("change", () => onAdaptationSwitch?.(adaptSel.value));

    const moreWrap = el("div", { class: "nsrw-more-wrap" },
      el("button", {
        type: "button",
        class: "btn btn-sm",
        title: "更多改编操作",
        onClick: (e) => { e.stopPropagation(); st.moreMenuOpen = !st.moreMenuOpen; paint(); },
      }, "＋ 管理 ▾"),
      st.moreMenuOpen ? el("div", { class: "nsrw-more-menu", onClick: (e) => e.stopPropagation() },
        el("button", { type: "button", class: "nsrw-menu-item", onClick: () => { st.moreMenuOpen = false; openNewAdaptationModal(); } }, "📝 新建改编本（如第一人称版）"),
        el("button", { type: "button", class: "nsrw-menu-item", onClick: () => { st.moreMenuOpen = false; openBundleModal(); } }, "📦 新建 N:1 合集（多章合 1 集）"),
        el("button", { type: "button", class: "nsrw-menu-item", onClick: () => { st.moreMenuOpen = false; openBatchRewriteModal(); } }, "📚 批量改写多章 / 整卷")
      ) : null
    );

    const modelWrap = el("div", { class: "row", style: { alignItems: "center" } });
    try {
      const mp = createTextModelPicker(modRes, st.modelRef, "article", (v) => { st.modelRef = v; }, { allowEmpty: true });
      if (mp?.el) modelWrap.append(mp.el);
    } catch {}

    const saveStatus = el("button", {
      type: "button",
      class: "btn btn-sm",
      disabled: !chapterData || st.saving || (!st.dirty && hasDraft),
      onClick: () => void saveDraft(false),
    }, st.saving ? "保存中…" : (st.dirty ? "💾 保存*" : (hasDraft ? "✓ 已保存" : "💾 保存")));

    const topbar = el("div", { class: "nsrw-topbar" },
      el("div", { class: "row", style: { gap: "8px", alignItems: "center" } },
        adaptSel,
        moreWrap,
        modelWrap
      ),
      el("div", { class: "row", style: { gap: "8px", alignItems: "center" } },
        saveStatus,
        el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          disabled: !chapterData,
          onClick: async () => { if (st.dirty) await saveDraft(true); onTurnComic?.(); },
        }, "🎨 转漫画 →")
      )
    );

    // 2. Always-visible, elegant AI Rewrite Command Card (presets + prompt input + primary CTA together!)
    const cmdCard = st.cmdCollapsed
      ? el("div", { class: "nsrw-cmd-mini", onClick: () => { st.cmdCollapsed = false; paint(); } },
          el("div", { class: "row", style: { gap: "8px", alignItems: "center", minWidth: "0" } },
            el("span", { class: "nsrw-preset-tag" }, `${curPreset.icon} ${curPreset.label}`),
            el("span", { class: "muted", style: { fontSize: "12px" } }, `约 ${st.curRecipe.targetRunes || 1800} 字`),
            st.curRecipe.stylePrompt ? el("span", { class: "muted nsrw-cmd-preview" }, `· ${st.curRecipe.stylePrompt}`) : null
          ),
          el("div", { class: "row", style: { gap: "6px" } },
            el("button", {
              type: "button",
              class: "btn btn-sm btn-primary",
              disabled: !chapterData || st.rewriting,
              onClick: (e) => { e.stopPropagation(); void runRewriteOne(); },
            }, st.rewriting ? "⏳ 改写中…" : (hasDraft ? "↻ 重新改写" : "✨ AI 改写")),
            el("button", { type: "button", class: "pc-link-btn", style: { fontSize: "12px" } }, "展开配方与要求 ▾")
          )
        )
      : (() => {
          const presetRow = el("div", { class: "nsrw-preset-row" },
            ...RECIPE_PRESETS.map((p) => el("button", {
              type: "button",
              class: "nsrw-preset-pill" + (st.curRecipe.preset === p.id ? " is-active" : ""),
              title: p.desc,
              onClick: () => {
                st.curRecipe.preset = p.id;
                scheduleRecipeSave();
                paint();
              },
            },
              el("span", null, p.icon),
              el("span", { class: "nsrw-preset-lbl" }, p.label)
            ))
          );

          const lenSel = el("select", { class: "select select-sm nsrw-len-sel", title: "改写目标字数", "aria-label": "目标字数" },
            ...TARGET_RUNE_OPTIONS.map((n) => el("option", { value: String(n), selected: (st.curRecipe.targetRunes || 1800) === n }, `约 ${n} 字`)),
            ...(!TARGET_RUNE_OPTIONS.includes(st.curRecipe.targetRunes || 1800) ? [el("option", { value: String(st.curRecipe.targetRunes), selected: true }, `约 ${st.curRecipe.targetRunes} 字`)] : [])
          );
          lenSel.addEventListener("change", () => {
            st.curRecipe.targetRunes = Number(lenSel.value) || 1800;
            scheduleRecipeSave();
          });

          const promptTa = el("textarea", {
            class: "textarea nsrw-prompt-input",
            rows: "2",
            placeholder: curPreset.placeholder,
          }, st.curRecipe.stylePrompt || "");
          promptTa.addEventListener("input", () => {
            st.curRecipe.stylePrompt = promptTa.value;
            scheduleRecipeSave();
          });
          promptTa.addEventListener("keydown", (e) => {
            if ((e.ctrlKey || e.metaKey) && e.key === "Enter") {
              e.preventDefault();
              void runRewriteOne();
            }
          });

          return el("div", { class: "nsrw-cmd-card" },
            el("div", { class: "nsrw-cmd-head" },
              el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap", flex: "1" } },
                el("span", { class: "nsrw-cmd-label" }, "改写配方"),
                presetRow,
                el("span", { class: "muted", style: { fontSize: "11.5px" } }, curPreset.desc)
              ),
              el("div", { class: "row", style: { gap: "8px", alignItems: "center" } },
                lenSel,
                el("button", {
                  type: "button",
                  class: "pc-link-btn",
                  style: { fontSize: "11.5px" },
                  onClick: () => { st.cmdCollapsed = true; paint(); },
                }, "收起 ▴")
              )
            ),
            el("div", { class: "nsrw-cmd-input-row" },
              promptTa,
              el("div", { class: "nsrw-cmd-cta-col" },
                el("button", {
                  type: "button",
                  class: "btn btn-primary nsrw-run-btn",
                  disabled: !chapterData || st.rewriting,
                  title: "快捷键 Ctrl+Enter",
                  onClick: () => void runRewriteOne(),
                }, st.rewriting ? "⏳ 改写中…" : (hasDraft ? "↻ 重新改写" : "✨ AI 改写本章")),
                el("button", {
                  type: "button",
                  class: "btn btn-sm",
                  disabled: flatChapters.length === 0,
                  onClick: openBatchRewriteModal,
                }, "📚 批量改写")
              )
            ),
            el("div", { class: "nsrw-chips-row" },
              el("span", { class: "muted", style: { fontSize: "11px" } }, "快捷要求："),
              ...QUICK_CHIPS.map((txt) => el("button", {
                type: "button",
                class: "nsrw-chip" + ((st.curRecipe.stylePrompt || "").includes(txt) ? " is-used" : ""),
                onClick: () => appendQuickChip(txt),
              }, `+ ${txt}`)),
              el("span", { class: "muted", style: { fontSize: "11px", marginLeft: "auto" } }, "Ctrl+Enter 快速改写 · 修改自动保存")
            )
          );
        })();

    const batchBanner = st.batchJob?.status === "running" ? el("div", { class: "pc-art-link-banner", style: { margin: "0 16px 8px" } },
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
      root.append(topbar, cmdCard, batchBanner, el("div", { class: "ns-empty-stage" },
        el("div", { style: { fontSize: "34px" } }, "✍️"),
        el("strong", null, "请从左侧目录选择一章开始改写"),
        el("span", { class: "muted", style: { fontSize: "12.5px" } }, "原作保持只读，改写稿独立保存在「02-改写稿/」，支持多改编本与 N:1 合集。")
      ));
      return;
    }

    // 3. Clean dual-pane editor (Original | Adaptation)
    const body = el("div", { class: "nsrw-body" + (st.showOriginal ? "" : " is-single") });
    if (st.showOriginal) {
      body.appendChild(el("div", { class: "nsrw-pane is-orig" },
        el("div", { class: "nsrw-pane-head" },
          el("span", { style: { flex: "1", overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" } },
            `原作 · ${chapterData.title}（${chapterData.originalRunes || 0} 字 · 只读）`
          ),
          el("button", {
            type: "button",
            class: "pc-link-btn",
            style: { fontSize: "11.5px" },
            onClick: () => { st.showOriginal = false; paint(); },
          }, "收起 ◂")
        ),
        el("pre", { class: "nsrw-orig-pre" }, chapterData.original || "（空）")
      ));
    }

    const rightPane = el("div", { class: "nsrw-pane is-edit" });
    const titleIn = el("input", { class: "nsrw-title-flat", value: st.title, placeholder: "输入改写稿 / 本集标题" });
    titleIn.addEventListener("input", () => { st.title = titleIn.value; st.dirty = true; });
    const countSpan = el("span", { class: "muted mono", style: { fontSize: "11.5px", whiteSpace: "nowrap" } }, `${Array.from(st.draft.trim()).length} 字`);

    const viewSwitch = el("div", { class: "nsrw-view-seg" },
      el("button", { type: "button", class: !st.showDiff ? "is-active" : "", onClick: () => { st.showDiff = false; paint(); } }, "编辑"),
      el("button", { type: "button", class: st.showDiff ? "is-active" : "", onClick: () => { st.showDiff = true; paint(); } }, "🔍 对比")
    );

    rightPane.appendChild(el("div", { class: "nsrw-pane-head" },
      !st.showOriginal ? el("button", {
        type: "button",
        class: "pc-link-btn",
        style: { fontSize: "11.5px", whiteSpace: "nowrap" },
        onClick: () => { st.showOriginal = true; paint(); },
      }, "▸ 原作") : null,
      titleIn,
      countSpan,
      viewSwitch
    ));

    if (st.showDiff) {
      const hunks = computeParagraphDiff(chapterData.original || "", st.draft || "");
      const diffBox = el("div", { class: "nsrw-diff-box" });
      if (!hunks.length) {
        diffBox.appendChild(el("div", { class: "muted", style: { padding: "40px", textAlign: "center" } }, "暂无可对比的内容"));
      } else {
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
      }
      rightPane.appendChild(diffBox);
    } else if (st.rewriting) {
      rightPane.appendChild(el("div", { class: "ns-empty-stage" },
        el("div", { style: { fontSize: "28px" } }, "✨"),
        el("strong", null, `正在按「${curPreset.icon} ${curPreset.label}」改写本章…`),
        el("span", { class: "muted", style: { fontSize: "12px" } }, "已自动带入上一章衔接摘要与关联资产库核心角色表")
      ));
    } else {
      const ta = el("textarea", {
        class: "textarea nsrw-editor",
        placeholder: `当前配方「${curPreset.icon} ${curPreset.label}」：在上方补充要求后点「✨ AI 改写本章」，或直接在这里手动编写改写稿…`,
      }, st.draft);
      ta.addEventListener("input", () => {
        st.draft = ta.value;
        st.dirty = true;
        countSpan.textContent = `${Array.from(st.draft.trim()).length} 字`;
        saveStatus.disabled = false;
        saveStatus.textContent = "💾 保存*";
      });
      rightPane.appendChild(ta);
    }

    const hsIn = el("input", {
      class: "nsrw-handoff-in",
      placeholder: "本章衔接摘要（供下一章改写与画布接力参考，AI 改写会自动生成）",
      value: st.handoff,
    });
    hsIn.addEventListener("input", () => { st.handoff = hsIn.value; st.dirty = true; });
    rightPane.appendChild(el("div", { class: "nsrw-handoff-row" },
      el("span", { class: "muted", style: { fontSize: "11px", whiteSpace: "nowrap" } }, "衔接摘要"),
      hsIn
    ));

    body.appendChild(rightPane);
    root.append(topbar, cmdCard, batchBanner, body);
  }

  paint();
  return () => {
    stopPoll();
    if (st.recipeSaveTimer) clearTimeout(st.recipeSaveTimer);
    document.removeEventListener("click", onDocClick);
  };
}
