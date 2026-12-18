import { api, clear, el, showModal, toast } from "../api.js";
import { createTextModelPicker } from "../skills-ui.js";
import { computeParagraphDiff } from "./article-diff.js";

const FALLBACK_SKILLS = [
  { id: "comic_drama", icon: "🎬", label: "AI 漫剧剧本", desc: "常见可见动作 + 运动冷开场 + 短台词 + 集尾卡点，专为 AI 出图/漫剧优化", source: "shuohao-skills / drama-skills", license: "Apache-2.0 / MIT", defaultRunes: 1800, defaultFormat: "script_md", placeholder: "补充改写要求（可选），如：重点突出动作神态、强化双方对峙、每段不超过两句…", prompt: "" },
  { id: "motion_comic", icon: "🎞️", label: "动态漫分镜", desc: "1 图 1 拍快节奏解说漫：自包含画面 + 每拍必有旁白 + 超短对话/独白/VO/音效", source: "Built-in（参考 shuohao-skills / drama-skills 动作纪律）", license: "MIT", defaultRunes: 2200, defaultFormat: "motion_comic", placeholder: "补充改写要求（可选），如：旁白偏吐槽爽感、加快打脸切换节奏、每章拆 15 拍左右…", prompt: "" },
  { id: "short_drama_adapt", icon: "🎭", label: "短剧冲突改编", desc: "冲突四步咬合 + 晚进早出 + 心理外化为改变处境的实打实行动", source: "zenstory-ai/drama-skills", license: "MIT", defaultRunes: 1800, defaultFormat: "script_md", placeholder: "补充改写要求（可选），如：突出反派施压、把核心物证提前亮出…", prompt: "" },
  { id: "first_person_hook", icon: "🔥", label: "第一人称推文", desc: "强代入感第一人称 + 黄金 3 句钩子 + 短句快节奏 + 章尾强卡点", source: "drama-skills + 推文节奏法", license: "MIT", defaultRunes: 1600, placeholder: "补充改写要求（可选），如：口语更犀利、主角偏腹黑爽感…", prompt: "" },
  { id: "human_fiction", icon: "🪶", label: "去 AI 味润色", desc: "消除翻案腔与机器感，让人物靠选择与对白自己把事做出来", source: "KKKKhazix/human-writing", license: "MIT", defaultRunes: 2200, placeholder: "补充改写要求（可选），如：偏克制冷峻文学风 / 偏烟火气生活流…", prompt: "" },
  { id: "faithful_compact", icon: "✂️", label: "精简忠实", desc: "严守原著视角、文风与包袱，精准删水压缩篇幅", source: "drama-skills 压缩法", license: "MIT", defaultRunes: 1800, placeholder: "补充改写要求（可选），如：保留原著某段对话、重点压缩背景说明…", prompt: "" },
  { id: "suspense_fast", icon: "⚡", label: "悬疑快节奏", desc: "放大信息差、倒计时压迫与反转张力", source: "Built-in", license: "MIT", defaultRunes: 1800, placeholder: "补充改写要求（可选），如：强化诡异氛围、提前埋下某个物证线索…", prompt: "" },
  { id: "custom", icon: "✏️", label: "自定义", desc: "完全按你的指令自由改写", source: "Built-in", license: "MIT", defaultRunes: 1800, placeholder: "请输入你的改写要求，如：改成轻松吐槽风格，把反派写得更蠢萌…", prompt: "" },
];

const QUICK_CHIPS = [
  "加强结尾卡点",
  "更短更紧凑",
  "突出画面动作",
  "保留高光对白",
];

const TARGET_RUNE_OPTIONS = [800, 1200, 1800, 2500, 3500, 5000, 8000];

/**
 * Two-column Rewrite Studio (#662, #665):
 * - Left column (44%): Top scrollable Original (read-only) + Bottom pinned AI Rewrite Composer.
 * - Right column (56%): Full-height clean Adaptation paper (edit / diff) + handoff strip.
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
  const normPreset = (recipe?.preset === "comic_script" || !recipe?.preset) ? "comic_drama" : recipe.preset;
  const st = {
    skills: FALLBACK_SKILLS.slice(),
    curRecipe: { preset: normPreset, format: "", narrativePov: "third_limited", targetRunes: 1800, narrationMaxRunes: 30, dialogueMaxRunes: 14, monologueMaxRunes: 12, keepDialogues: true, deAI: false, stylePrompt: "", ...recipe, preset: normPreset },
    draft: chapterData?.adaptationText || "",
    handoff: chapterData?.adaptationMeta?.handoffSummary || "",
    title: chapterData?.adaptationTitle || chapterData?.title || "",
    dirty: false,
    saving: false,
    rewriting: false,
    showLeft: true,
    showDiff: false,
    composerCollapsed: false,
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

  void api("GET", "/api/novel-studio/skills").then((res) => {
    if (Array.isArray(res?.items) && res.items.length) {
      st.skills = res.items;
      paint();
    }
  }).catch(() => {});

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
      toast("已选「自定义」配方，请先在左下角输入框填写改写要求", { type: "warn" });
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
      ...st.skills.map((p) => el("option", { value: p.id }, `${p.icon} ${p.label} — ${p.desc}`))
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
            const chosenSkill = st.skills.find((p) => p.id === presetSel.value);
            const res = await api("POST", "/api/novel-studio/adaptations/create", {
              dir: projectDir,
              name,
              recipe: { ...st.curRecipe, preset: presetSel.value, format: chosenSkill?.defaultFormat || "prose", name },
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

    const curPreset = st.skills.find((p) => p.id === st.curRecipe.preset) || st.skills[0];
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

  function openSkillRulesModal(skill) {
    if (!skill) return;
    let close = () => {};
    const dlg = showModal(`${skill.icon} ${skill.label} · 规则说明`, el("div", { class: "col", style: { gap: "10px", maxWidth: "680px" } },
      el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } },
        el("span", { class: "muted", style: { fontSize: "12.5px" } }, skill.desc),
        skill.source ? el("span", { class: "ani-info-chip" }, `来源：${skill.source}${skill.license ? ` (${skill.license})` : ""}`) : null
      ),
      el("pre", { class: "ani-snippet", style: { maxHeight: "52vh", overflowY: "auto", fontSize: "12.5px" } }, skill.prompt || "（正在加载规则…）")
    ), [
      { label: "关闭", onClick: () => close() },
      ...(skill.prompt && skill.id !== "custom" ? [{
        label: "复制到自定义指令微调",
        onClick: () => {
          st.curRecipe.preset = "custom";
          st.curRecipe.stylePrompt = skill.prompt;
          scheduleRecipeSave();
          close();
          toast("已切换到「自定义」并复制规则，可自由修改");
          paint();
        },
      }] : []),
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
    const curPreset = st.skills.find((p) => p.id === st.curRecipe.preset) || st.skills[0];
    const hasDraft = Boolean((st.draft || "").trim());

    if (!chapterData) {
      root.appendChild(el("div", { class: "ns-empty-stage" },
        el("div", { style: { fontSize: "34px" } }, "✍️"),
        el("strong", null, "请从左侧目录选择一章开始改写"),
        el("span", { class: "muted", style: { fontSize: "12.5px" } }, "原作保持只读，改写稿独立保存在「02-改写稿/」，支持多改编本与 N:1 合集。")
      ));
      return;
    }

    const batchBanner = st.batchJob?.status === "running" ? el("div", { class: "nsrw-batch-strip" },
      el("span", null, `⏳ 批量改写：${st.batchJob.completed}/${st.batchJob.total}（${st.batchJob.currentLabel || ""}）`),
      el("button", {
        type: "button",
        class: "btn btn-sm",
        style: { height: "22px", fontSize: "11px" },
        onClick: async () => {
          await api("POST", "/api/novel-studio/rewrite/batch/stop", { jobId: st.batchJob.id });
          toast("已请求停止（已完成章节已保存）");
          void pollBatchStatus();
        },
      }, "停止")
    ) : null;

    const grid = el("div", { class: "nsrw-split" + (st.showLeft ? "" : " is-right-only") });

    // === LEFT COLUMN: Top Original (flex: 1) + Bottom Pinned Rewrite Composer ===
    if (st.showLeft) {
      const adaptSel = el("select", { class: "select select-sm nsrw-adapt-sel", "aria-label": "切换改编本" },
        ...adaptations.map((a) => el("option", { value: a, selected: a === adaptation }, `📝 ${a}`))
      );
      adaptSel.addEventListener("change", () => onAdaptationSwitch?.(adaptSel.value));

      const moreWrap = el("div", { class: "nsrw-more-wrap" },
        el("button", {
          type: "button",
          class: "btn btn-sm",
          title: "新建改编本 / 合集 / 批量改写",
          onClick: (e) => { e.stopPropagation(); st.moreMenuOpen = !st.moreMenuOpen; paint(); },
        }, "···"),
        st.moreMenuOpen ? el("div", { class: "nsrw-more-menu", onClick: (e) => e.stopPropagation() },
          el("button", { type: "button", class: "nsrw-menu-item", onClick: () => { st.moreMenuOpen = false; openNewAdaptationModal(); } }, "📝 新建改编本（如第一人称版）"),
          el("button", { type: "button", class: "nsrw-menu-item", onClick: () => { st.moreMenuOpen = false; openBundleModal(); } }, "📦 新建 N:1 合集（多章合 1 集）"),
          el("button", { type: "button", class: "nsrw-menu-item", onClick: () => { st.moreMenuOpen = false; openBatchRewriteModal(); } }, "📚 批量改写多章 / 整卷")
        ) : null
      );

      const leftHead = el("div", { class: "nsrw-col-head" },
        el("div", { class: "row", style: { gap: "6px", alignItems: "center", minWidth: "0", flex: "1" } },
          el("span", { class: "nsrw-col-tag" }, "原作"),
          el("span", { class: "muted", style: { fontSize: "12px", overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }, title: chapterData.title },
            `${chapterData.title} · ${chapterData.originalRunes || 0} 字`
          )
        ),
        el("div", { class: "row", style: { gap: "4px", alignItems: "center" } },
          adaptSel,
          moreWrap,
          el("button", {
            type: "button",
            class: "pc-link-btn",
            style: { fontSize: "12px", padding: "0 2px" },
            title: "收起左栏，专注编辑改写稿",
            onClick: () => { st.showLeft = false; paint(); },
          }, "◂")
        )
      );

      const origScroll = el("div", { class: "nsrw-orig-scroll" },
        el("pre", { class: "nsrw-orig-pre" }, chapterData.original || "（空）")
      );

      // Bottom pinned composer
      let composer;
      if (st.composerCollapsed) {
        composer = el("div", { class: "nsrw-composer-mini", onClick: () => { st.composerCollapsed = false; paint(); } },
          el("span", { class: "nsrw-preset-tag" }, `${curPreset.icon} ${curPreset.label}`),
          el("span", { class: "muted", style: { fontSize: "12px", flex: "1", overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" } },
            st.curRecipe.stylePrompt || curPreset.desc
          ),
          el("button", {
            type: "button",
            class: "btn btn-sm btn-primary",
            disabled: st.rewriting,
            onClick: (e) => { e.stopPropagation(); void runRewriteOne(); },
          }, st.rewriting ? "⏳…" : (hasDraft ? "↻ 重写" : "✨ 改写")),
          el("span", { class: "muted", style: { fontSize: "11px" } }, "▴")
        );
      } else {
        const presetPills = el("div", { class: "nsrw-preset-row" },
          ...st.skills.map((p) => el("button", {
            type: "button",
            class: "nsrw-preset-pill" + (st.curRecipe.preset === p.id ? " is-active" : ""),
            title: `${p.desc}${p.source ? `（源自 ${p.source}）` : ""}`,
            onClick: () => {
              st.curRecipe.preset = p.id;
              st.curRecipe.format = p.defaultFormat || "prose";
              scheduleRecipeSave();
              paint();
            },
          }, el("span", null, p.icon), el("span", null, p.label)))
        );

        const promptTa = el("textarea", {
          class: "nsrw-prompt-box",
          rows: "3",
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

        const effFormat = st.curRecipe.format || curPreset.defaultFormat || "prose";
        const fmtSel = el("select", { class: "select select-sm nsrw-len-sel", title: "输出格式：动态漫分镜 / 标准 Markdown 短剧剧本 / 片场三角符号 / 纯小说体", "aria-label": "输出格式" },
          el("option", { value: "motion_comic", selected: effFormat === "motion_comic" }, "动态漫分镜"),
          el("option", { value: "script_md", selected: effFormat === "script_md" }, "剧本(MD)"),
          el("option", { value: "script_triangle", selected: effFormat === "script_triangle" }, "片场(△▲)"),
          el("option", { value: "prose", selected: effFormat === "prose" }, "小说体")
        );
        fmtSel.addEventListener("change", () => {
          st.curRecipe.format = fmtSel.value;
          scheduleRecipeSave();
          paint();
        });

        const makeMcLimit = (label, key, def, min, max, hint) => {
          const curVal = Number(st.curRecipe[key]) > 0 ? Number(st.curRecipe[key]) : def;
          const inp = el("input", {
            type: "number",
            class: "nsrw-mc-input mono",
            min: String(min),
            max: String(max),
            step: "1",
            value: String(curVal),
            title: hint,
            "aria-label": `${label}字数上限`,
          });
          inp.addEventListener("change", () => {
            let v = parseInt(inp.value, 10);
            if (!Number.isFinite(v) || v < min) v = min;
            if (v > max) v = max;
            inp.value = String(v);
            st.curRecipe[key] = v;
            scheduleRecipeSave();
          });
          return el("label", { class: "nsrw-mc-limit-item", title: hint },
            el("span", { class: "muted" }, `${label}≤`),
            inp,
            el("span", { class: "muted" }, "字")
          );
        };
        const mcLimitsRow = effFormat === "motion_comic" ? el("div", { class: "nsrw-mc-limits" },
          makeMcLimit("旁白", "narrationMaxRunes", 30, 10, 200, "每拍旁白字数上限（默认 30，10–200）"),
          makeMcLimit("对话", "dialogueMaxRunes", 14, 4, 80, "每拍单句对话字数上限（默认 14，4–80）"),
          makeMcLimit("独白", "monologueMaxRunes", 12, 4, 80, "每拍内心独白字数上限（默认 12，4–80）"),
          el("span", { class: "muted nsrw-mc-hint" }, "每拍必有旁白")
        ) : null;

        const lenListId = "nsrw-len-datalist";
        const lenList = el("datalist", { id: lenListId },
          ...TARGET_RUNE_OPTIONS.map((n) => el("option", { value: String(n) }))
        );
        const lenIn = el("input", {
          type: "number",
          class: "nsrw-len-input mono",
          min: "200",
          max: "30000",
          step: "100",
          list: lenListId,
          value: String(st.curRecipe.targetRunes || 1800),
          title: "输入任意目标字数（200–30000），或点下拉选常用字数",
          "aria-label": "目标字数",
        });
        lenIn.addEventListener("change", () => {
          let v = parseInt(lenIn.value, 10);
          if (!Number.isFinite(v) || v < 200) v = 200;
          if (v > 30000) v = 30000;
          lenIn.value = String(v);
          st.curRecipe.targetRunes = v;
          scheduleRecipeSave();
        });
        const lenWrap = el("label", { class: "nsrw-len-wrap", title: "自定义改写目标字数（200–30000）" },
          el("span", { class: "muted" }, "约"),
          lenIn,
          el("span", { class: "muted" }, "字"),
          lenList
        );

        const isDeAIBuiltin = curPreset.id === "human_fiction";
        const deAIChk = el("input", {
          type: "checkbox",
          checked: isDeAIBuiltin || Boolean(st.curRecipe.deAI),
          disabled: isDeAIBuiltin,
        });
        deAIChk.addEventListener("change", () => {
          st.curRecipe.deAI = deAIChk.checked;
          scheduleRecipeSave();
        });
        const deAILbl = el("label", {
          class: "nsrw-deai-toggle" + ((isDeAIBuiltin || st.curRecipe.deAI) ? " is-on" : ""),
          title: "叠加 human-writing (MIT) 去 AI 味规则：禁翻案腔、破折号、排比与多余情绪翻译",
        }, deAIChk, el("span", null, "去AI味"));

        const modelWrap = el("div", { class: "nsrw-model-mini" });
        try {
          const mp = createTextModelPicker(modRes, st.modelRef, "article", (v) => { st.modelRef = v; }, { allowEmpty: true });
          if (mp?.el) modelWrap.append(mp.el);
        } catch {}

        composer = el("div", { class: "nsrw-composer" },
          el("div", { class: "nsrw-composer-top" },
            presetPills,
            el("button", {
              type: "button",
              class: "pc-link-btn",
              style: { fontSize: "11px", whiteSpace: "nowrap" },
              title: "收起改写指令台",
              onClick: () => { st.composerCollapsed = true; paint(); },
            }, "▾")
          ),
          el("div", { class: "nsrw-composer-desc row", style: { justifyContent: "space-between", alignItems: "center", gap: "6px" } },
            el("span", { class: "muted", style: { overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" } }, curPreset.desc),
            curPreset.id !== "custom" ? el("button", {
              type: "button",
              class: "pc-link-btn",
              style: { fontSize: "11px", whiteSpace: "nowrap" },
              onClick: () => openSkillRulesModal(curPreset),
            }, "查看规则") : null
          ),
          el("div", { class: "nsrw-composer-card" },
            promptTa,
            el("div", { class: "nsrw-chips-row" },
              ...QUICK_CHIPS.map((txt) => el("button", {
                type: "button",
                class: "nsrw-chip" + ((st.curRecipe.stylePrompt || "").includes(txt) ? " is-used" : ""),
                onClick: () => appendQuickChip(txt),
              }, `+ ${txt}`))
            ),
            mcLimitsRow,
            el("div", { class: "nsrw-composer-foot" },
              el("div", { class: "row", style: { gap: "6px", alignItems: "center", minWidth: "0", flexWrap: "wrap" } },
                fmtSel,
                lenWrap,
                deAILbl,
                modelWrap,
                el("button", {
                  type: "button",
                  class: "pc-link-btn",
                  style: { fontSize: "11.5px", whiteSpace: "nowrap" },
                  title: "按当前配方批量改写多章或整卷",
                  onClick: openBatchRewriteModal,
                }, "批量改写")
              ),
              el("button", {
                type: "button",
                class: "btn btn-sm btn-primary",
                disabled: st.rewriting,
                title: "Ctrl+Enter 快速改写",
                onClick: () => void runRewriteOne(),
              }, st.rewriting ? "⏳ 改写中…" : (hasDraft ? "↻ 重新改写" : "✨ AI 改写"))
            )
          )
        );
      }

      grid.appendChild(el("section", { class: "nsrw-left-col" }, leftHead, origScroll, batchBanner, composer));
    }

    // === RIGHT COLUMN: Full-height Adaptation Output ===
    const titleIn = el("input", { class: "nsrw-title-flat", value: st.title, placeholder: "输入改写稿 / 本集标题" });
    titleIn.addEventListener("input", () => { st.title = titleIn.value; st.dirty = true; });
    const countSpan = el("span", { class: "muted mono", style: { fontSize: "11.5px", whiteSpace: "nowrap" } }, `${Array.from(st.draft.trim()).length} 字`);

    const viewSwitch = el("div", { class: "nsrw-view-seg" },
      el("button", { type: "button", class: !st.showDiff ? "is-active" : "", onClick: () => { st.showDiff = false; paint(); } }, "编辑"),
      el("button", { type: "button", class: st.showDiff ? "is-active" : "", onClick: () => { st.showDiff = true; paint(); } }, "对比")
    );

    const saveBtn = el("button", {
      type: "button",
      class: "btn btn-sm",
      disabled: st.saving || (!st.dirty && hasDraft),
      onClick: () => void saveDraft(false),
    }, st.saving ? "保存中…" : (st.dirty ? "保存*" : (hasDraft ? "已保存" : "保存")));

    const rightHead = el("div", { class: "nsrw-col-head is-right" },
      !st.showLeft ? el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: () => { st.showLeft = true; paint(); },
      }, "▸ 原作与改写") : null,
      titleIn,
      el("div", { class: "row", style: { gap: "8px", alignItems: "center" } },
        countSpan,
        viewSwitch,
        saveBtn,
        el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          onClick: async () => { if (st.dirty) await saveDraft(true); onTurnComic?.(); },
        }, "🎨 转漫画 →")
      )
    );

    let rightContent;
    if (st.showDiff) {
      const hunks = computeParagraphDiff(chapterData.original || "", st.draft || "");
      const diffBox = el("div", { class: "nsrw-diff-box" });
      if (!hunks.length) {
        diffBox.appendChild(el("div", { class: "muted", style: { padding: "48px", textAlign: "center" } }, "暂无可对比的内容"));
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
      rightContent = diffBox;
    } else if (st.rewriting) {
      rightContent = el("div", { class: "ns-empty-stage" },
        el("div", { style: { fontSize: "28px" } }, "✨"),
        el("strong", null, `正在按「${curPreset.icon} ${curPreset.label}」改写本章…`),
        el("span", { class: "muted", style: { fontSize: "12px" } }, "已自动带入上一章衔接摘要与关联资产库核心角色表")
      );
    } else {
      const ta = el("textarea", {
        class: "nsrw-editor",
        placeholder: `在左下角选好配方并点击「✨ AI 改写」，或直接在此处编写「${adaptation}」改写稿…`,
      }, st.draft);
      ta.addEventListener("input", () => {
        st.draft = ta.value;
        st.dirty = true;
        countSpan.textContent = `${Array.from(st.draft.trim()).length} 字`;
        saveBtn.disabled = false;
        saveBtn.textContent = "保存*";
      });
      rightContent = ta;
    }

    const hsIn = el("input", {
      class: "nsrw-handoff-in",
      placeholder: "本章衔接摘要（供下一章改写与画布接力参考，AI 改写会自动生成）",
      value: st.handoff,
    });
    hsIn.addEventListener("input", () => { st.handoff = hsIn.value; st.dirty = true; });
    const handoffBar = el("div", { class: "nsrw-handoff-row" },
      el("span", { class: "muted", style: { fontSize: "11px", whiteSpace: "nowrap" } }, "衔接摘要"),
      hsIn
    );

    grid.appendChild(el("section", { class: "nsrw-right-col" }, rightHead, !st.showLeft ? batchBanner : null, rightContent, handoffBar));
    root.appendChild(grid);
  }

  paint();
  return () => {
    stopPoll();
    if (st.recipeSaveTimer) clearTimeout(st.recipeSaveTimer);
    document.removeEventListener("click", onDocClick);
  };
}
