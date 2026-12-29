import { SAVE_SHORTCUT_HINT, api, clear, closeModal, copyText, el, getToken, inkFeedback, pulseAnchor, registerSaveShortcut, showModal, toast } from "../api.js";
import { createTextModelPicker, openSharedSkillPickerModal } from "../skills-ui.js";
import { computeParagraphDiff } from "./article-diff.js";
import { detectDraftFormat, draftLengthLabel, extractVoiceoverScript, formatMeta, isScriptLikeText, spokenLength } from "./novel-voiceover.js";

const FALLBACK_SKILLS = [
  { id: "comic_drama", icon: "🎬", label: "AI 漫剧剧本", desc: "常见可见动作 + 运动冷开场 + 短台词 + 集尾卡点，专为 AI 出图/漫剧优化", source: "shuohao-skills / drama-skills", license: "Apache-2.0 / MIT", defaultRunes: 1800, defaultFormat: "script_md", placeholder: "补充改写要求（可选），如：重点突出动作神态、强化双方对峙、每段不超过两句…", prompt: "" },
  { id: "short_drama_adapt", icon: "🎭", label: "短剧冲突改编", desc: "冲突四步咬合 + 晚进早出 + 心理外化为改变处境的实打实行动", source: "zenstory-ai/drama-skills", license: "MIT", defaultRunes: 1800, defaultFormat: "script_md", placeholder: "补充改写要求（可选），如：突出反派施压、把核心物证提前亮出…", prompt: "" },
  { id: "first_person_hook", icon: "🔥", label: "第一人称推文", desc: "只听旁白和对白就能跟上故事，平均约 25 个口播字换一幅画面。", source: "drama-skills + 推文节奏法", license: "MIT", defaultRunes: 1800, defaultFormat: "promo_script", placeholder: "补充改写要求（可选），如：口语更犀利、主角偏腹黑爽感、多用短句反转、保留某个原著金句…", prompt: "" },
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
let _cachedSkills = null;
const _notifiedBatchJobs = new Set();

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
  const normPreset = (recipe?.preset === "comic_script" || !recipe?.preset)
    ? "comic_drama"
    : (recipe.preset === "motion_comic" ? "first_person_hook" : recipe.preset);
  const initFormat = (recipe?.formatManual && recipe?.format !== "motion_comic") ? (recipe.format || "") : "";
  const st = {
    skills: _cachedSkills ? _cachedSkills.slice() : FALLBACK_SKILLS.slice(),
    curRecipe: {
      narrativePov: normPreset === "first_person_hook" ? "first_person" : "",
      keepDialogues: true, deAI: false, stylePrompt: "", ...recipe,
      preset: normPreset, skillIds: normPreset === "custom" && Array.isArray(recipe.skillIds) ? recipe.skillIds : [],
      format: initFormat, formatManual: Boolean(recipe?.formatManual && initFormat),
    },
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
    batchConcurrency: 4,
    batchJob: null,
    lastBatchCompleted: 0,
    pollTimer: null,
    recipeSaveTimer: null,
  };

  const rec = st.curRecipe;
  rec.targetMode = rec.targetMode || (rec.targetRunes && rec.targetRunes !== 1800 ? "fixed" : "half");
  const halfLength = Math.max(1, Math.ceil((chapterData?.originalRunes || Array.from((chapterData?.original || "").trim()).length) / 2));
  const skillNames = new Map();
  const selectedNames = () => rec.skillIds.map(id => skillNames.get(id) || id).join("、");
  const recipeLabel = p => p.id === "custom" ? (selectedNames() || p.label) : p.icon + " " + p.label;
  function choosePreset(id, skillIds = []) {
    if (rec.preset !== id) {
      rec.preset = id;
      rec.format = "";
      rec.formatManual = false;
      rec.narrativePov = id === "first_person_hook" ? "first_person" : "";
    }
    rec.skillIds = skillIds;
    scheduleRecipeSave();
    paint();
  }
  function pickSkills() {
    void openSharedSkillPickerModal({
      title: "选择改写 Skill",
      selectedIds: rec.skillIds,
      onChange(ids, skills) {
        if (disposed) return;
        skills.forEach(sk => skillNames.set(sk.id, sk.name));
        choosePreset("custom", ids);
      },
    });
  }

  const root = el("div", { class: "nsrw-shell" });
  host.appendChild(root);

  let disposed = false;
  if (rec.skillIds.length) {
    void api("GET", "/api/skills").then(res => {
      if (disposed) return;
      for (const sk of res.items || []) skillNames.set(sk.id, sk.name);
      paint();
    }).catch(() => {});
  }
  let pollingInFlight = false;
  let rewriteAbort = null;
  let rewriteTimer = null;

  const streamMetaEl = el("span", { class: "mono muted", style: { fontSize: "11.5px", fontVariantNumeric: "tabular-nums" } });
  const streamTaEl = el("textarea", {
    class: "nsrw-editor",
    readOnly: true,
    placeholder: "正在等待模型首字响应（支持流式的模型将实时出字；官方聚合引擎生成完毕后整段呈现）…",
  });

  // Persistent batch progress banner updated in-place to avoid full-tree re-renders & jitter (#672).
  const batchTitleEl = el("span", { class: "nsrw-batch-title" });
  const batchCountEl = el("span", { class: "nsrw-batch-count mono" });
  const batchFailEl = el("span", { class: "nsrw-batch-fail", hidden: true });
  const batchFillEl = el("div", { class: "nsrw-batch-fill" });
  const batchStopBtn = el("button", {
    type: "button",
    class: "btn btn-sm nsrw-batch-stop",
    onClick: async () => {
      const jid = st.batchJob?.id;
      if (!jid) return;
      batchStopBtn.disabled = true;
      try {
        await api("POST", "/api/novel-studio/rewrite/batch/stop", { jobId: jid });
        pulseAnchor(null, "muted");
        void pollBatchStatus();
      } finally {
        if (!disposed) batchStopBtn.disabled = false;
      }
    },
  }, "停止");
  const batchLabelEl = el("span", { class: "nsrw-batch-label" }, "批量改写中");
  const batchBanner = el("div", { class: "nsrw-batch-strip", hidden: true },
    el("span", { class: "nsrw-batch-dot", "aria-hidden": "true" }),
    el("div", { class: "nsrw-batch-strip-main" },
      el("div", { class: "nsrw-batch-strip-top" },
        batchLabelEl,
        batchTitleEl,
        batchFailEl,
        batchCountEl
      ),
      el("div", { class: "nsrw-batch-bar" }, batchFillEl)
    ),
    batchStopBtn
  );

  function syncBatchBanner() {
    const job = st.batchJob;
    if (!job || job.status !== "running") {
      batchBanner.hidden = true;
      return;
    }
    const completed = job.completed || 0;
    const failed = job.failed || 0;
    const done = completed + failed;
    const tot = Math.max(1, job.total || 1);
    const pct = Math.min(100, Math.round((done / tot) * 100));
    const conc = job.concurrency || 1;
    batchLabelEl.textContent = conc > 1 ? `批量改写中 · ${conc} 路并发` : "批量改写中";
    batchTitleEl.textContent = job.currentLabel || "准备中…";
    batchTitleEl.title = job.currentLabel || "";
    batchCountEl.textContent = `${completed} / ${job.total || 0} · ${pct}%`;
    if (failed > 0) {
      batchFailEl.hidden = false;
      batchFailEl.textContent = `失败 ${failed}`;
    } else {
      batchFailEl.hidden = true;
    }
    batchFillEl.classList.toggle("is-indeterminate", done === 0);
    batchFillEl.style.width = done === 0 ? "32%" : `${pct}%`;
    batchBanner.hidden = false;
  }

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
    if (recipe && typeof recipe === "object") Object.assign(recipe, st.curRecipe);
    if (st.recipeSaveTimer) clearTimeout(st.recipeSaveTimer);
    st.recipeSaveTimer = setTimeout(saveRecipe, 500);
  }

  function saveRecipe() {
    st.recipeSaveTimer = null;
    void api("PUT", "/api/novel-studio/adaptations/recipe", {
      dir: projectDir,
      adaptation,
      recipe: st.curRecipe,
    }).catch(() => toast("改写配方保存失败，请重试", { type: "error" }));
  }

  function notifyBatchTerminalOnce(job) {
    if (!job?.id) return;
    if (_notifiedBatchJobs.has(job.id)) return;
    _notifiedBatchJobs.add(job.id);
    if (job.status === "done") {
      const failNote = job.failed > 0 ? `，失败 ${job.failed} 章${job.lastError ? `（${job.lastError}）` : ""}` : "";
      let durNote = "";
      if (job.durationMs > 0) {
        const s = Math.max(1, Math.round(job.durationMs / 1000));
        durNote = s >= 60 ? `，耗时 ${Math.floor(s / 60)} 分 ${s % 60} 秒` : `，耗时 ${s} 秒`;
      }
      toast(`✓ 批量改写完成（成功 ${job.completed || 0} 章${durNote}${failNote}）`, job.failed > 0 ? { type: "warn" } : undefined);
    } else if (job.status === "error") {
      toast(`批量改写失败（${job.lastError || "请检查模型配置"}）`, { type: "error" });
    } else if (job.status === "stopped") {
      toast(`批量改写已停止（已完成 ${job.completed || 0} 章）`);
    }
  }

  async function pollBatchStatus() {
    if (disposed || pollingInFlight) return;
    pollingInFlight = true;
    try {
      const res = await api("GET", `/api/novel-studio/rewrite/batch/status?dir=${encodeURIComponent(projectDir)}`);
      if (disposed) return;
      const job = res?.job || null;
      st.batchJob = job;
      if (job?.status === "running") {
        if ((job.completed || 0) > st.lastBatchCompleted) {
          st.lastBatchCompleted = job.completed || 0;
          onTreeRefresh?.();
        }
        syncBatchBanner();
      } else {
        stopPoll();
        if (job && (job.status === "done" || job.status === "error" || job.status === "stopped")) {
          const wasNotified = _notifiedBatchJobs.has(job.id);
          notifyBatchTerminalOnce(job);
          if (!wasNotified) onTreeRefresh?.();
        }
        st.lastBatchCompleted = 0;
        syncBatchBanner();
      }
    } catch {
      stopPoll();
    } finally {
      pollingInFlight = false;
    }
  }

  if (!_cachedSkills) {
    void api("GET", "/api/novel-studio/skills").then((res) => {
      if (Array.isArray(res?.items) && res.items.length) {
        _cachedSkills = res.items;
        if (!disposed) {
          st.skills = _cachedSkills.slice();
          paint();
        }
      }
    }).catch(() => {});
  }

  void api("GET", `/api/novel-studio/rewrite/batch/status?dir=${encodeURIComponent(projectDir)}`).then((res) => {
    if (disposed) return;
    if (res?.job?.status === "running") {
      st.batchJob = res.job;
      st.lastBatchCompleted = res.job.completed || 0;
      stopPoll();
      st.pollTimer = setInterval(() => void pollBatchStatus(), 1800);
      syncBatchBanner();
    }
  }).catch(() => {});

  function effectiveRecipeFormat() {
    const curPreset = st.skills.find((p) => p.id === st.curRecipe.preset) || st.skills[0];
    const rawFmt = (st.curRecipe.formatManual && st.curRecipe.format !== "motion_comic") ? st.curRecipe.format : "";
    return rawFmt || curPreset?.defaultFormat || "prose";
  }

  function currentDraftFormat(text = st.draft) {
    const explicitHint = chapterData?.adaptationFormat || (String(text || "").trim() ? "" : effectiveRecipeFormat());
    return detectDraftFormat(text, explicitHint);
  }

  async function saveDraft(silent = false) {
    if (!chapterData || st.saving) return;
    st.saving = true;
    const { draft, title, handoff } = st;
    const saveFmt = currentDraftFormat(draft);
    const savePov = st.curRecipe.narrativePov || (saveFmt === "promo_script" ? "first_person" : "");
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
        format: saveFmt,
        narrativePov: savePov,
      });
      if (res?.adaptationPath) chapterData.adaptationPath = res.adaptationPath;
      chapterData.adaptationText = draft;
      chapterData.adaptationTitle = title;
      chapterData.adaptationFormat = saveFmt;
      st.dirty = draft !== st.draft || title !== st.title || handoff !== st.handoff;
      if (st.dirty) toast("保存期间文稿有变化，请再次保存");
      else if (!silent) inkFeedback("已保存改写稿", { tone: "seal" });
      onTreeRefresh?.();
      st.saving = false;
      if (!disposed) paint();
      return !st.dirty;
    } catch (e) {
      toast(e?.message || "保存改写稿失败", { type: "error" });
    } finally {
      st.saving = false;
    }
  }

  function draftCount(text) {
    return draftLengthLabel(text, currentDraftFormat(text));
  }

  function stripStreamHandoff(raw) {
    const idx = raw.indexOf("---HANDOFF---");
    if (idx >= 0) return raw.slice(0, idx).trimEnd();
    // Hide partial trailing marker like "\n---HAND" while streaming.
    const marker = "---HANDOFF---";
    for (let k = Math.min(marker.length - 1, raw.length); k >= 3; k--) {
      if (raw.endsWith(marker.slice(0, k))) return raw.slice(0, raw.length - k).trimEnd();
    }
    return raw;
  }

  function stopRewriteOne() {
    if (rewriteAbort) {
      rewriteAbort.abort();
      rewriteAbort = null;
    }
  }

  async function runRewriteOne() {
    if (!chapterData || st.rewriting) return;
    if (rec.preset === "custom" && !rec.skillIds.length && !(st.curRecipe.stylePrompt || "").trim()) {
      toast("请选择 Skill 或填写改写要求", { type: "warn" });
      return;
    }
    stopRewriteOne();
    const ac = new AbortController();
    rewriteAbort = ac;
    st.rewriting = true;
    streamTaEl.value = "";
    const startedAt = performance.now();
    let accRaw = "";
    const updateMeta = () => {
      const sec = ((performance.now() - startedAt) / 1000).toFixed(1);
      const visible = stripStreamHandoff(accRaw).trim();
      streamMetaEl.textContent = visible ? `已用 ${sec}s · 已生成 ${draftCount(visible)}` : `已用 ${sec}s · 等待首字…`;
    };
    updateMeta();
    if (rewriteTimer) clearInterval(rewriteTimer);
    rewriteTimer = setInterval(updateMeta, 200);
    paint();
    try {
      if (st.recipeSaveTimer) { clearTimeout(st.recipeSaveTimer); st.recipeSaveTimer = null; }
      if (recipe && typeof recipe === "object") Object.assign(recipe, st.curRecipe);
      const resp = await fetch("/api/novel-studio/rewrite/one/stream", {
        method: "POST",
        headers: {
          "Content-Type": "application/json",
          "X-Handraw-Token": getToken(),
        },
        body: JSON.stringify({
          dir: projectDir,
          adaptation,
          adaptationPath: chapterData.adaptationPath || "",
          sourceKey: chapterData.key,
          sourceChapters: chapterData.sourceChapters?.length ? chapterData.sourceChapters : [chapterData.key],
          title: st.title,
          prevHandoff,
          modelRef: st.modelRef,
          recipe: st.curRecipe,
        }),
        signal: ac.signal,
      });
      if (!resp.ok || !resp.body) {
        let msg = `AI 改写失败 (${resp.status})`;
        try {
          const j = await resp.json();
          if (j?.error) msg = j.error;
        } catch {}
        throw new Error(msg);
      }

      const reader = resp.body.getReader();
      const decoder = new TextDecoder("utf-8");
      let buf = "";
      let curEvt = "message";
      let donePayload = null;
      while (true) {
        const { value, done } = await reader.read();
        if (done) break;
        buf += decoder.decode(value, { stream: true });
        let nl;
        while ((nl = buf.indexOf("\n")) >= 0) {
          const line = buf.slice(0, nl).replace(/\r$/, "");
          buf = buf.slice(nl + 1);
          if (line.startsWith("event:")) {
            curEvt = line.slice(6).trim();
          } else if (line.startsWith("data:")) {
            const rawData = line.slice(5).trim();
            if (!rawData) continue;
            let parsed = null;
            try { parsed = JSON.parse(rawData); } catch {}
            if (curEvt === "delta" && parsed?.d) {
              accRaw += parsed.d;
              const vis = stripStreamHandoff(accRaw);
              const nearBottom = streamTaEl.scrollHeight - streamTaEl.scrollTop - streamTaEl.clientHeight < 64;
              streamTaEl.value = vis;
              if (nearBottom) streamTaEl.scrollTop = streamTaEl.scrollHeight;
              updateMeta();
            } else if (curEvt === "error") {
              throw new Error(parsed?.error || "AI 改写失败");
            } else if (curEvt === "done") {
              donePayload = parsed;
            }
          } else if (line === "") {
            curEvt = "message";
          }
        }
      }
      if (!donePayload) throw new Error("连接提前结束，未收到完成结果");
      if (disposed) return;
      st.draft = donePayload.adaptationText || "";
      st.handoff = donePayload.handoffSummary || "";
      chapterData.adaptationPath = donePayload.adaptationPath || chapterData.adaptationPath;
      chapterData.adaptationText = st.draft;
      chapterData.adaptationFormat = donePayload.adaptationFormat || effectiveRecipeFormat();
      st.dirty = false;
      const durSec = ((donePayload.durationMs || (performance.now() - startedAt)) / 1000).toFixed(1);

      toast(`✓ AI 改写完成并已保存（${durSec} 秒，${draftCount(st.draft)}）`);
      onTreeRefresh?.();
    } catch (e) {
      if (e?.name === "AbortError") {
        if (!disposed) toast("已停止单章改写");
      } else if (!disposed) {
        toast(e?.message || "AI 改写失败", { type: "error" });
      }
    } finally {
      if (rewriteAbort === ac) rewriteAbort = null;
      if (rewriteTimer) { clearInterval(rewriteTimer); rewriteTimer = null; }
      st.rewriting = false;
      if (!disposed) paint();
    }
  }

  function openNewAdaptationModal() {
    const nameIn = el("input", { class: "input", placeholder: "如：第一人称爽文版 / 精简解说版" });
    const presetSel = el("select", { class: "select" },
      ...st.skills.map((p) => el("option", { value: p.id }, `${p.icon} ${p.label} — ${p.desc}`))
    );
    showModal("新建改编本", el("div", { class: "col", style: { gap: "10px" } },
      el("label", { class: "col", style: { gap: "4px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "改编本名称"), nameIn),
      el("label", { class: "col", style: { gap: "4px" } }, el("span", { class: "muted", style: { fontSize: "12px" } }, "默认改写配方"), presetSel)
    ), [
      el("button", { type: "button", class: "btn btn-sm", onClick: closeModal }, "取消"),
      el("button", {
        type: "button",
        class: "btn btn-sm btn-primary",
        onClick: async () => {
          const name = nameIn.value.trim();
          if (!name) { toast("请输入名称", { type: "warn" }); return; }
          try {
            const chosenSkill = st.skills.find((p) => p.id === presetSel.value);
            const res = await api("POST", "/api/novel-studio/adaptations/create", {
              dir: projectDir,
              name,
              recipe: { ...st.curRecipe, skillIds: presetSel.value === "custom" ? rec.skillIds : [], preset: presetSel.value, format: "", formatManual: false, narrativePov: chosenSkill?.id === "first_person_hook" ? "first_person" : "", name },
            });
            closeModal();
            pulseAnchor();
            onAdaptationSwitch?.(res.name);
          } catch (e) {
            toast(e?.message || "创建失败", { type: "error" });
          }
        },
      }, "创建"),
    ]);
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
    showModal("＋ 新建合集改写（N:1 合并多章）", el("div", { class: "col", style: { gap: "10px" } },
      el("span", { class: "muted", style: { fontSize: "12px" } }, "勾选多章原作合并改写为 1 集漫剧剧本，阅读与对照时会自动拼接对应原作。"),
      titleIn,
      listBox
    ), [
      el("button", { type: "button", class: "btn btn-sm", onClick: closeModal }, "取消"),
      el("button", {
        type: "button",
        class: "btn btn-sm btn-primary",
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
            closeModal();
            pulseAnchor();
            onOpenChapter?.(ordered[0], { adaptationPath: res.adaptationPath });
          } catch (e) {
            toast(e?.message || "创建合集失败", { type: "error" });
          }
        },
      }, "创建合集"),
    ]);
  }

  function openBatchRewriteModal() {
    if (!flatChapters.length) { toast("当前小说还没有章节", { type: "warn" }); return; }
    if (st.batchJob?.status === "running") {
      toast("当前已有批量改写任务正在运行，请等待完成或先点击停止", { type: "warn" });
      return;
    }
    if (rec.preset === "custom" && !rec.skillIds.length && !(st.curRecipe.stylePrompt || "").trim()) {
      toast("请选择 Skill 或填写改写要求", { type: "warn" });
      return;
    }

    const items = [];
    const volByKey = new Map();
    volumes.forEach((v) => {
      (v.chapters || []).forEach((c) => volByKey.set(c.key, { dir: v.dir || "", title: v.title || "" }));
    });
    flatChapters.forEach((ch, i) => {
      const vm = volByKey.get(ch.key) || { dir: "", title: "" };
      items.push({
        key: ch.key,
        title: ch.title || `第 ${i + 1} 章`,
        idx: i + 1,
        volDir: vm.dir,
        volTitle: vm.title,
        hasAdaptation: Boolean(ch.hasAdaptation),
        isDone: ch.status === "done",
        handoffSummary: ch.handoffSummary || "",
      });
    });

    const curIdx = Math.max(0, items.findIndex((x) => x.key === chapterData?.key));
    const selected = new Set();
    if (chapterData?.key && items.some((x) => x.key === chapterData.key)) {
      selected.add(chapterData.key);
    }

    let query = "";
    let filterVol = "";
    let filterStatus = "all"; // all | todo | done
    let skipExisting = true;
    let renderLimit = Math.max(300, curIdx + 120);
    let lastClickedFilteredIdx = -1;
    let filtered = items.slice();
    let submitting = false;

    const totalTodo = items.filter((x) => !x.hasAdaptation).length;
    const totalDone = items.length - totalTodo;

    const curPreset = st.skills.find((p) => p.id === st.curRecipe.preset) || st.skills[0];
    const fmtNames = { promo_script: "推文剧本", script_md: "剧本(MD)", script_triangle: "片场(△▲)", prose: "小说体" };
    const rawFmt = (st.curRecipe.formatManual && st.curRecipe.format !== "motion_comic") ? st.curRecipe.format : "";
    const effFmt = rawFmt || curPreset.defaultFormat || "prose";
    const isDeAI = curPreset.id === "human_fiction" || Boolean(st.curRecipe.deAI);

    const searchIn = el("input", {
      type: "search",
      class: "input nsrw-bm-search",
      placeholder: "搜索章节标题或序号…",
      "aria-label": "搜索章节",
    });
    const volSel = volumes.length > 1 ? el("select", { class: "select select-sm", "aria-label": "按分卷筛选" },
      el("option", { value: "" }, `全部分卷（${items.length}）`),
      ...volumes.map((v) => el("option", { value: v.dir || "" }, `${v.title}（${v.totalChapters || (v.chapters || []).length}）`))
    ) : null;

    const statusBtns = [
      { id: "all", label: `全部 ${items.length}` },
      { id: "todo", label: `未改写 ${totalTodo}` },
      { id: "done", label: `已改写 ${totalDone}` },
    ].map((s) => el("button", {
      type: "button",
      class: "nsrw-bm-seg-btn" + (filterStatus === s.id ? " is-active" : ""),
      dataset: { status: s.id },
      onClick: () => {
        filterStatus = s.id;
        lastClickedFilteredIdx = -1;
        statusBtns.forEach((b) => b.classList.toggle("is-active", b.dataset.status === filterStatus));
        renderList();
      },
    }, s.label));

    const fromIn = el("input", { type: "number", class: "input nsrw-bm-num mono", min: "1", max: String(items.length), value: String(curIdx + 1), "aria-label": "起始序号" });
    const toIn = el("input", { type: "number", class: "input nsrw-bm-num mono", min: "1", max: String(items.length), value: String(Math.min(items.length, curIdx + 5)), "aria-label": "结束序号" });

    const listEl = el("div", { class: "nsrw-bm-list" });
    const summaryEl = el("span", { class: "nsrw-bm-summary" });
    const skipChk = el("input", { type: "checkbox", checked: true });

    const cancelBtn = el("button", { type: "button", class: "btn btn-sm", onClick: closeModal }, "取消");
    const startBtn = el("button", { type: "button", class: "btn btn-sm btn-primary" }, "开始批量改写");

    function updateSummary() {
      let eff = 0;
      let skipped = 0;
      for (const it of items) {
        if (!selected.has(it.key)) continue;
        if (skipExisting && it.hasAdaptation) skipped++;
        else eff++;
      }
      if (selected.size === 0) {
        summaryEl.textContent = "请至少勾选 1 章";
      } else if (skipped > 0) {
        summaryEl.textContent = `已选 ${selected.size} 章 · 将改写 ${eff} 章（跳过 ${skipped} 章已改写）`;
      } else {
        summaryEl.textContent = `已选 ${selected.size} 章 · 将改写 ${eff} 章`;
      }
      startBtn.disabled = submitting || eff === 0;
      startBtn.textContent = submitting ? "⏳ 启动中…" : (eff > 0 ? `开始批量改写（${eff} 章）` : "开始批量改写");
    }

    function syncVisibleRowStates() {
      listEl.querySelectorAll(".nsrw-bm-row").forEach((row) => {
        const k = row.dataset.key;
        const on = selected.has(k);
        row.classList.toggle("is-selected", on);
        const chk = row.querySelector('input[type="checkbox"]');
        if (chk) chk.checked = on;
      });
      updateSummary();
    }

    function renderList() {
      const q = query.trim().toLowerCase();
      filtered = items.filter((it) => {
        if (filterVol && it.volDir !== filterVol) return false;
        if (filterStatus === "todo" && it.hasAdaptation) return false;
        if (filterStatus === "done" && !it.hasAdaptation) return false;
        if (q && !it.title.toLowerCase().includes(q) && !String(it.idx).includes(q)) return false;
        return true;
      });
      clear(listEl);
      if (!filtered.length) {
        listEl.appendChild(el("div", { class: "nsrw-bm-empty muted" }, "没有符合筛选条件的章节"));
        updateSummary();
        return;
      }
      const slice = filtered.slice(0, renderLimit);
      const frag = document.createDocumentFragment();
      slice.forEach((it, fIdx) => {
        const isOn = selected.has(it.key);
        const isCur = it.key === chapterData?.key;
        const chk = el("input", { type: "checkbox", checked: isOn, tabindex: "-1" });
        const stBadge = it.isDone
          ? el("span", { class: "anb-st is-done" }, "已完成")
          : (it.hasAdaptation ? el("span", { class: "anb-st is-prog" }, "已改写") : el("span", { class: "anb-st is-draft" }, "未改写"));
        const row = el("div", {
          class: "nsrw-bm-row" + (isOn ? " is-selected" : "") + (isCur ? " is-current" : ""),
          dataset: { key: it.key },
          onClick: (e) => {
            if (e.target === chk) e.stopPropagation();
            const targetState = !selected.has(it.key);
            if (e.shiftKey && lastClickedFilteredIdx >= 0 && lastClickedFilteredIdx < filtered.length) {
              const lo = Math.min(lastClickedFilteredIdx, fIdx);
              const hi = Math.max(lastClickedFilteredIdx, fIdx);
              for (let j = lo; j <= hi; j++) {
                if (targetState) selected.add(filtered[j].key);
                else selected.delete(filtered[j].key);
              }
            } else {
              if (targetState) selected.add(it.key);
              else selected.delete(it.key);
            }
            lastClickedFilteredIdx = fIdx;
            syncVisibleRowStates();
          },
        },
          chk,
          el("span", { class: "mono muted nsrw-bm-idx" }, String(it.idx).padStart(3, "0")),
          el("span", { class: "nsrw-bm-title", title: it.title }, it.title),
          isCur ? el("span", { class: "nsrw-bm-cur-tag" }, "当前") : null,
          (volumes.length > 1 && !filterVol && it.volTitle) ? el("span", { class: "muted nsrw-bm-vol" }, it.volTitle) : null,
          stBadge
        );
        frag.appendChild(row);
      });
      listEl.appendChild(frag);
      if (filtered.length > renderLimit) {
        const rest = filtered.length - renderLimit;
        listEl.appendChild(el("div", { class: "nsrw-bm-more" },
          el("button", { type: "button", class: "btn btn-sm", onClick: () => { renderLimit += 300; renderList(); } }, `显示更多（剩余 ${rest} 章）`),
          el("button", { type: "button", class: "pc-link-btn", style: { fontSize: "12px" }, onClick: () => { renderLimit = filtered.length; renderList(); } }, "显示全部")
        ));
      }
      updateSummary();
    }

    function pickNextN(n) {
      let picked = 0;
      for (let i = curIdx; i < items.length && picked < n; i++) {
        if (skipExisting && items[i].hasAdaptation) continue;
        selected.add(items[i].key);
        picked++;
      }
      if (curIdx + n > renderLimit) {
        renderLimit = Math.max(renderLimit, curIdx + n + 40);
        renderList();
      } else {
        syncVisibleRowStates();
      }
      if (picked === 0) toast("当前章之后没有未改写的章节", { type: "warn" });
    }

    searchIn.addEventListener("input", () => { query = searchIn.value; lastClickedFilteredIdx = -1; renderList(); });
    if (volSel) volSel.addEventListener("change", () => { filterVol = volSel.value; lastClickedFilteredIdx = -1; renderList(); });
    skipChk.addEventListener("change", () => { skipExisting = skipChk.checked; updateSummary(); });

    const quickRow = el("div", { class: "nsrw-bm-quick" },
      el("div", { class: "row", style: { gap: "5px", flexWrap: "wrap", alignItems: "center" } },
        el("button", { type: "button", class: "btn btn-sm nsrw-bm-qbtn", onClick: () => { filtered.forEach((it) => selected.add(it.key)); syncVisibleRowStates(); } }, "全选当前"),
        el("button", { type: "button", class: "btn btn-sm nsrw-bm-qbtn", onClick: () => { selected.clear(); syncVisibleRowStates(); } }, "清空"),
        el("button", { type: "button", class: "btn btn-sm nsrw-bm-qbtn", onClick: () => pickNextN(5) }, "+ 接下来 5 章"),
        el("button", { type: "button", class: "btn btn-sm nsrw-bm-qbtn", onClick: () => pickNextN(10) }, "+ 接下来 10 章")
      ),
      el("div", { class: "row", style: { gap: "4px", alignItems: "center", fontSize: "11.5px" } },
        el("span", { class: "muted" }, "序号"),
        fromIn,
        el("span", { class: "muted" }, "–"),
        toIn,
        el("button", {
          type: "button",
          class: "btn btn-sm nsrw-bm-qbtn",
          onClick: () => {
            const a = Math.max(1, parseInt(fromIn.value, 10) || 1);
            const b = Math.min(items.length, parseInt(toIn.value, 10) || a);
            const lo = Math.min(a, b);
            const hi = Math.max(a, b);
            for (let i = lo - 1; i < hi; i++) selected.add(items[i].key);
            if (hi > renderLimit) { renderLimit = Math.max(renderLimit, hi + 20); renderList(); }
            else syncVisibleRowStates();
          },
        }, "勾选区间")
      )
    );

    startBtn.addEventListener("click", async () => {
      if (submitting) return;
      const ordered = items.filter((it) => selected.has(it.key)).map((it) => it.key);
      if (!ordered.length) { toast("请至少勾选 1 章", { type: "warn" }); return; }
      const firstIdx = items.findIndex((it) => it.key === ordered[0]);
      const initHandoff = firstIdx === curIdx ? prevHandoff : (firstIdx > 0 ? (items[firstIdx - 1].handoffSummary || "") : "");
      submitting = true;
      updateSummary();
      try {
        if (st.recipeSaveTimer) { clearTimeout(st.recipeSaveTimer); st.recipeSaveTimer = null; }
        if (recipe && typeof recipe === "object") Object.assign(recipe, st.curRecipe);
        const res = await api("POST", "/api/novel-studio/rewrite/batch/start", {
          dir: projectDir,
          adaptation,
          chapterKeys: ordered,
          skipExisting,
          concurrency: st.batchConcurrency,
          modelRef: st.modelRef,
          initialHandoff: initHandoff,
          recipe: st.curRecipe,
        });
        st.batchJob = res.job;
        if (res.job?.id) _notifiedBatchJobs.delete(res.job.id);
        st.lastBatchCompleted = 0;
        stopPoll();
        st.pollTimer = setInterval(() => void pollBatchStatus(), 1800);
        closeModal();
        toast(`✓ 已开始批量改写 ${res.job?.total || ordered.length} 章`);
        syncBatchBanner();
      } catch (e) {
        submitting = false;
        updateSummary();
        toast(e?.message || "启动失败", { type: "error" });
      }
    });

    const body = el("div", { class: "nsrw-bm-body" },
      el("div", { class: "nsrw-bm-recipe" },
        el("span", null, "将沿用当前配方："),
        el("strong", null, recipeLabel(curPreset)),
        el("span", { class: "nsrw-bm-pill" }, fmtNames[effFmt] || effFmt),
        el("span", { class: "nsrw-bm-pill mono" }, (effFmt === "promo_script" ? "口播目标 " : "") + (rec.targetMode === "half" ? "每章原稿的 50%" : `约 ${rec.targetRunes} 字/章`)),
        isDeAI ? el("span", { class: "nsrw-bm-pill" }, "去AI味") : null,
        el("span", { class: "muted", style: { marginLeft: "auto", fontSize: "11.5px" } }, `改编本：${adaptation}`)
      ),
      el("div", { class: "nsrw-bm-toolbar" },
        el("div", { class: "nsrw-bm-filter-row" },
          searchIn,
          volSel,
          el("div", { class: "nsrw-bm-seg" }, ...statusBtns)
        ),
        quickRow
      ),
      listEl,
      el("div", { class: "nsrw-bm-footbar" },
        el("div", { class: "row", style: { gap: "12px", alignItems: "center", flexWrap: "wrap" } },
          el("label", { class: "row", style: { gap: "6px", alignItems: "center", fontSize: "12px", cursor: "pointer" } }, skipChk, el("span", null, "跳过已有改写稿的章节")),
          (() => {
            const concSel = el("select", { class: "select select-sm", style: { height: "26px", fontSize: "11.5px" } },
              el("option", { value: "4", selected: st.batchConcurrency === 4 }, "4 路并发（推荐）"),
              el("option", { value: "2", selected: st.batchConcurrency === 2 }, "2 路并发（省限流）"),
              el("option", { value: "6", selected: st.batchConcurrency === 6 }, "6 路并发（极速）"),
              el("option", { value: "1", selected: st.batchConcurrency === 1 }, "1 路串行（严格接力）")
            );
            concSel.addEventListener("change", () => { st.batchConcurrency = Number(concSel.value) || 4; });
            return el("label", {
              class: "row",
              style: { gap: "5px", alignItems: "center", fontSize: "12px" },
              title: "并发模式自动用上一章大纲梗概与原作结尾衔接，提速约 3–4 倍；选 1 路串行则严格等待上一章改写完成后接力",
            }, el("span", { class: "muted" }, "并发"), concSel);
          })()
        ),
        el("div", { class: "row", style: { gap: "10px", alignItems: "center", flexWrap: "wrap" } },
          el("span", { class: "muted", style: { fontSize: "11px" } }, "支持 Shift + 点击连选"),
          summaryEl
        )
      )
    );

    renderList();
    showModal("📚 选择章节批量改写", body, [cancelBtn, startBtn], { className: "nsrw-batch-modal" });
    requestAnimationFrame(() => {
      const curRow = listEl.querySelector(".nsrw-bm-row.is-current");
      if (curRow) curRow.scrollIntoView({ block: "center" });
    });
  }

  function openSkillRulesModal(skill) {
    if (!skill) return;
    showModal(`${skill.icon} ${skill.label} · 规则说明`, el("div", { class: "col", style: { gap: "10px", maxWidth: "680px" } },
      el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } },
        el("span", { class: "muted", style: { fontSize: "12.5px" } }, skill.desc),
        skill.source ? el("span", { class: "ani-info-chip" }, `来源：${skill.source}${skill.license ? ` (${skill.license})` : ""}`) : null
      ),
      el("pre", { class: "ani-snippet", style: { maxHeight: "52vh", overflowY: "auto", fontSize: "12.5px" } }, skill.prompt || "（正在加载规则…）")
    ), [
      el("button", { type: "button", class: "btn btn-sm", onClick: closeModal }, "关闭"),
      ...(skill.prompt && skill.id !== "custom" ? [el("button", {
        type: "button",
        class: "btn btn-sm btn-primary",
        onClick: () => {
          rec.stylePrompt = skill.prompt;
          closeModal();
          choosePreset("custom");
          inkFeedback("已复制规则", { icon: "copy" });
        },
      }, "复制到输入框微调")] : []),
    ]);
  }

  function appendQuickChip(text) {
    const cur = (st.curRecipe.stylePrompt || "").trim();
    if (cur.includes(text)) return;
    st.curRecipe.stylePrompt = cur ? `${cur}；${text}` : text;
    scheduleRecipeSave();
    paint();
  }

  function paint() {
    const prevOrigScroll = root.querySelector(".nsrw-orig-scroll")?.scrollTop || 0;
    const prevEditorScroll = root.querySelector(".nsrw-editor")?.scrollTop || 0;
    const prevDiffScroll = root.querySelector(".nsrw-diff-box")?.scrollTop || 0;
    const prevHostScroll = host.scrollTop || 0;
    clear(root);
    const curPreset = st.skills.find((p) => p.id === st.curRecipe.preset) || st.skills[0];
    const hasDraft = Boolean((st.draft || "").trim());
    const effFormat = effectiveRecipeFormat();
    const effFmtMeta = formatMeta(effFormat);
    const draftFmt = hasDraft ? currentDraftFormat(st.draft) : effFormat;
    const draftFmtMeta = formatMeta(draftFmt);

    if (!chapterData) {
      root.appendChild(el("div", { class: "ns-empty-stage" },
        el("div", { style: { fontSize: "34px" } }, "✍️"),
        el("strong", null, "请从左侧目录选择一章开始改写"),
        el("span", { class: "muted", style: { fontSize: "12.5px" } }, "原作保持只读，改写稿独立保存在「02-改写稿/」，支持多改编本与 N:1 合集。")
      ));
      return;
    }

    syncBatchBanner();
    const grid = el("div", { class: "nsrw-split" + (st.showLeft ? "" : " is-right-only") });
    let fmtBadgeEl = null;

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
          el("span", { class: "nsrw-preset-tag" }, recipeLabel(curPreset)),
          el("span", { class: "muted", style: { fontSize: "12px", flex: "1", overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" } },
            rec.stylePrompt || curPreset.desc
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
            class: "nsrw-preset-pill" + (rec.preset === p.id && !rec.skillIds.length ? " is-active" : ""),
            title: p.desc,
            onClick: () => choosePreset(p.id),
          }, p.icon + " " + p.label)),
          el("button", {
            type: "button",
            class: "nsrw-preset-pill" + (rec.skillIds.length ? " is-active" : ""),
            title: "搜索、导入或多选改写 Skill",
            onClick: pickSkills,
          }, "选择 Skill")
        );

        const promptTa = el("textarea", {
          class: "nsrw-prompt-box",
          rows: "3",
          placeholder: rec.skillIds.length ? "补充改写要求（可选）" : curPreset.placeholder,
        }, st.curRecipe.stylePrompt || "");
        promptTa.addEventListener("input", () => {
          st.curRecipe.stylePrompt = promptTa.value;
          scheduleRecipeSave();
        });
        promptTa.addEventListener("keydown", (e) => {
          if (e.isComposing || e.keyCode === 229) return;
          if ((e.ctrlKey || e.metaKey) && e.key === "Enter") {
            e.preventDefault();
            void runRewriteOne();
          }
        });

        const fmtHintEl = el("div", { class: "nsrw-format-hint muted", "aria-live": "polite", title: effFmtMeta.hint }, effFmtMeta.hint);
        const lenUnitEl = el("span", { class: "muted", title: effFormat === "promo_script" ? "仅计算旁白和对白正文，不计标点、角色名标签、场景、画面或音效" : "" }, effFormat === "promo_script" ? "口播字" : "字");
        const fmtSel = el("select", { class: "select select-sm nsrw-len-sel", title: effFmtMeta.hint, "aria-label": "输出格式" },
          el("option", { value: "promo_script", selected: effFormat === "promo_script", title: formatMeta("promo_script").hint }, "推文剧本"),
          el("option", { value: "script_md", selected: effFormat === "script_md", title: formatMeta("script_md").hint }, "剧本(MD)"),
          el("option", { value: "script_triangle", selected: effFormat === "script_triangle", title: formatMeta("script_triangle").hint }, "片场(△▲)"),
          el("option", { value: "prose", selected: effFormat === "prose", title: formatMeta("prose").hint }, "小说体")
        );
        fmtSel.addEventListener("change", () => {
          const defFmt = curPreset.defaultFormat || "prose";
          st.curRecipe.formatManual = fmtSel.value !== defFmt;
          st.curRecipe.format = st.curRecipe.formatManual ? fmtSel.value : "";
          const nextFmt = effectiveRecipeFormat();
          const nextMeta = formatMeta(nextFmt);
          fmtSel.title = nextMeta.hint;
          fmtHintEl.textContent = nextMeta.hint;
          fmtHintEl.title = nextMeta.hint;
          lenUnitEl.textContent = nextFmt === "promo_script" ? "口播字" : "字";
          lenUnitEl.title = nextFmt === "promo_script" ? "仅计算旁白和对白正文，不计标点、角色名标签、场景、画面或音效" : "";
          if (!Boolean((st.draft || "").trim()) && fmtBadgeEl) {
            fmtBadgeEl.textContent = nextMeta.label;
            fmtBadgeEl.title = nextMeta.hint;
          }
          scheduleRecipeSave();
        });

        const lenListId = "nsrw-len-datalist";
        const lenList = el("datalist", { id: lenListId },
          ...TARGET_RUNE_OPTIONS.map((n) => el("option", { value: String(n) }))
        );
        const lenIn = el("input", {
          type: "number",
          class: "nsrw-len-input mono",
          min: "200",
          max: "30000",
          step: "1",
          list: lenListId,
          value: String(rec.targetMode === "half" ? halfLength : rec.targetRunes),
          readOnly: rec.targetMode === "half",
          title: rec.targetMode === "half" ? "自动按每章原稿字数的一半计算" : "输入目标字数（200–30000）",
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
        const lenMode = el("select", {
          "aria-label": "改写字数模式",
          style: { background: "transparent", border: "none", color: "inherit", font: "inherit" },
          onChange: e => {
            rec.targetMode = e.target.value;
            if (rec.targetMode === "fixed") rec.targetRunes = rec.targetRunes || Math.min(30000, Math.max(200, halfLength));
            scheduleRecipeSave();
            paint();
          },
        }, el("option", { value: "half", selected: rec.targetMode === "half" }, "原稿 50%"),
           el("option", { value: "fixed", selected: rec.targetMode === "fixed" }, "固定字数"));
        const lenWrap = el("div", { class: "nsrw-len-wrap" },
          lenMode,
          lenIn,
          lenUnitEl,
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
            el("span", { class: "muted", style: { overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" } }, rec.skillIds.length ? "已加载改写规则，可在下方补充要求" : curPreset.desc),
            curPreset.id !== "custom" ? el("button", {
              type: "button",
              class: "pc-link-btn",
              style: { fontSize: "11px", whiteSpace: "nowrap" },
              onClick: () => openSkillRulesModal(curPreset),
            }, "查看规则") : null
          ),
          rec.preset === "custom" && rec.skillIds.length ? el("div", { class: "nsrw-preset-row" },
            ...rec.skillIds.map(id => el("button", {
              type: "button", class: "nsrw-preset-pill is-active", title: "移除 " + id,
              onClick: () => {
                rec.skillIds = rec.skillIds.filter(v => v !== id);
                scheduleRecipeSave();
                paint();
              },
            }, (skillNames.get(id) || id) + " ×"))
          ) : null,
          el("div", { class: "nsrw-composer-card" },
            promptTa,
            el("div", { class: "nsrw-chips-row" },
              ...QUICK_CHIPS.map((txt) => el("button", {
                type: "button",
                class: "nsrw-chip" + ((st.curRecipe.stylePrompt || "").includes(txt) ? " is-used" : ""),
                onClick: () => appendQuickChip(txt),
              }, `+ ${txt}`))
            ),
            el("div", { class: "nsrw-composer-foot", style: { flexWrap: "wrap" } },
              el("div", { class: "row", style: { gap: "6px", alignItems: "center", minWidth: "0", flexWrap: "wrap" } },
                fmtSel,
                lenWrap,
                deAILbl,
                modelWrap
              ),
              el("div", { class: "row nsrw-rewrite-actions", style: { gap: "6px", flexShrink: "0", marginLeft: "auto" } },
                el("button", {
                  type: "button",
                  class: "btn btn-sm nsrw-batch-btn",
                  style: { height: "28px" },
                  title: "勾选多章或整卷，按当前配方批量改写",
                  onClick: openBatchRewriteModal,
                }, "📚 批量改写"),
                st.rewriting
                  ? el("button", {
                    type: "button",
                    class: "btn btn-sm btn-danger",
                    onClick: () => stopRewriteOne(),
                  }, "⏹ 停止改写")
                  : el("button", {
                    type: "button",
                    class: "btn btn-sm btn-primary",
                    title: "Ctrl+Enter 快速改写",
                    onClick: () => void runRewriteOne(),
                  }, hasDraft ? "↻ 重新改写" : "✨ AI 改写")
              )
            ),
            fmtHintEl
          )
        );
      }

      grid.appendChild(el("section", { class: "nsrw-left-col" }, leftHead, origScroll, batchBanner, composer));
    }

    // === RIGHT COLUMN: Full-height Adaptation Output ===
    const titleIn = el("input", { class: "nsrw-title-flat", value: st.title, placeholder: "输入改写稿 / 本集标题" });
    titleIn.addEventListener("input", () => { st.title = titleIn.value; st.dirty = true; });
    const countSpan = el("span", { class: "muted mono", style: { fontSize: "11.5px", whiteSpace: "nowrap" } }, draftCount(st.draft));

    const viewSwitch = el("div", { class: "nsrw-view-seg" },
      el("button", { type: "button", class: !st.showDiff ? "is-active" : "", onClick: () => { st.showDiff = false; paint(); } }, "编辑"),
      el("button", { type: "button", class: st.showDiff ? "is-active" : "", onClick: () => { st.showDiff = true; paint(); } }, "对比")
    );

    const saveBtn = el("button", {
      type: "button",
      class: "btn btn-sm",
      title: `保存改写稿（${SAVE_SHORTCUT_HINT}）`,
      disabled: st.saving || (!st.dirty && hasDraft),
      onClick: () => void saveDraft(false),
    }, st.saving ? "保存中…" : (st.dirty ? "保存*" : (hasDraft ? "已保存" : "保存")));

    let curDraftFmt = draftFmt;
    const fmtBadge = el("span", { class: "nsrw-fmt-badge", title: draftFmtMeta.hint }, draftFmtMeta.label);
    fmtBadgeEl = fmtBadge;
    const copyBtn = el("button", {
      type: "button",
      class: "btn btn-sm",
      title: draftFmtMeta.copyTitle,
      hidden: !(hasDraft && isScriptLikeText(st.draft)),
      onClick: async () => {
        const vo = extractVoiceoverScript(st.draft);
        if (!vo) { toast("没有可复制的口播内容", { type: "warn" }); return; }
        await copyText(vo);
        inkFeedback(`已复制${curDraftFmt === "promo_script" ? "口播稿" : "台词稿"}（${spokenLength(vo)} 字）`, { icon: "copy" });
      },
    }, draftFmtMeta.copyLabel);

    const rightHead = el("div", { class: "nsrw-col-head is-right" },
      el("div", { class: "nsrw-right-head-top" },
        !st.showLeft ? el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => { st.showLeft = true; paint(); },
        }, "▸ 原作与改写") : null,
        titleIn,
        fmtBadge
      ),
      el("div", { class: "nsrw-right-head-bar" },
        countSpan,
        el("div", { class: "nsrw-right-head-actions" },
          viewSwitch,
          copyBtn,
          saveBtn,
          el("button", {
            type: "button",
            class: "btn btn-sm btn-primary",
            "data-make-comic": "1",
            disabled: st.rewriting || st.saving,
            title: "保存改写稿并检查本章图片，进入画布后先审分镜",
            onClick: async () => {
              if (!st.draft.trim()) return toast("请先完成本章改写稿", { type: "warn" });
              if (st.saving || st.rewriting || st.batchJob?.status === "running") return toast("请等待改写和保存完成");
              if (st.dirty && !await saveDraft(true)) return;
              if (!disposed) await onTurnComic?.(() => !disposed && !st.dirty && !st.rewriting);
            },
          }, chapterData.adaptationMeta?.canvasId ? "继续画布" : "制作分镜")
        )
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
      rightContent = el("div", { class: "col", style: { flex: "1", minHeight: "0", gap: "0" } },
        el("div", {
          class: "row",
          style: {
            justifyContent: "space-between",
            alignItems: "center",
            gap: "8px",
            padding: "8px 14px",
            borderBottom: "1px solid var(--border)",
            background: "rgba(184, 59, 36, 0.045)",
            fontSize: "12px",
          },
        },
          el("div", { class: "row", style: { gap: "7px", alignItems: "center" } },
            el("span", { class: "nsrw-batch-dot", "aria-hidden": "true" }),
            el("strong", null, `正在按「${recipeLabel(curPreset)}」改写本章`)
          ),
          el("div", { class: "row", style: { gap: "10px", alignItems: "center" } },
            streamMetaEl,
            el("button", {
              type: "button",
              class: "btn btn-sm btn-danger",
              style: { height: "22px", padding: "0 8px", fontSize: "11px" },
              onClick: () => stopRewriteOne(),
            }, "⏹ 停止")
          )
        ),
        streamTaEl
      );
    } else {
      const ta = el("textarea", {
        class: "nsrw-editor",
        placeholder: `在左下角选好配方并点击「✨ AI 改写」，或直接在此处编写「${adaptation}」改写稿…`,
      }, st.draft);
      ta.addEventListener("input", () => {
        st.draft = ta.value;
        st.dirty = true;
        const liveHasDraft = Boolean(st.draft.trim());
        curDraftFmt = liveHasDraft ? currentDraftFormat(st.draft) : effectiveRecipeFormat();
        const liveMeta = formatMeta(curDraftFmt);
        fmtBadge.textContent = liveMeta.label;
        fmtBadge.title = liveMeta.hint;
        countSpan.textContent = draftLengthLabel(st.draft, curDraftFmt);
        copyBtn.hidden = !(liveHasDraft && isScriptLikeText(st.draft));
        copyBtn.textContent = liveMeta.copyLabel;
        copyBtn.title = liveMeta.copyTitle;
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
    if (prevOrigScroll > 0) {
      const origEl = root.querySelector(".nsrw-orig-scroll");
      if (origEl) origEl.scrollTop = prevOrigScroll;
    }
    if (prevEditorScroll > 0) {
      const edEl = root.querySelector(".nsrw-editor");
      if (edEl) edEl.scrollTop = prevEditorScroll;
    }
    if (prevDiffScroll > 0) {
      const dfEl = root.querySelector(".nsrw-diff-box");
      if (dfEl) dfEl.scrollTop = prevDiffScroll;
    }
    if (prevHostScroll > 0) host.scrollTop = prevHostScroll;
  }

  const unregRewriteSave = registerSaveShortcut({
    id: "novel-rewrite",
    element: root,
    priority: 20,
    when: () => !disposed && Boolean(chapterData) && !document.querySelector("dialog[open]"),
    onSave: () => {
      if (st.saving) return;
      if (!st.dirty && Boolean((chapterData?.adaptationText || "").trim())) {
        inkFeedback("已是最新");
        return;
      }
      return saveDraft(false);
    },
  });

  paint();
  return () => {
    disposed = true;
    unregRewriteSave();
    stopPoll();
    stopRewriteOne();
    if (rewriteTimer) clearInterval(rewriteTimer);
    if (st.recipeSaveTimer) { clearTimeout(st.recipeSaveTimer); saveRecipe(); }
    document.removeEventListener("click", onDocClick);
  };
}
