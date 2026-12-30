import {
  api,
  clear,
  closeModal,
  el,
  imgCacheKey,
  inkFeedback,
  localImg,
  onEvent,
  pulseAnchor,
  registerSaveShortcut,
  showModal,
  showStackedModal,
  toast,
} from "../api.js";
import { revealWorkPath } from "../lightbox.js";
import { createTextModelPicker } from "../skills-ui.js";
import {
  NOVEL_VIDEO_VOICES,
  QUICK_VOCAL_PRESETS,
  aiDesignNovelVoices,
  getEffectiveCharacterVoice,
  isCharacterVoiceConfigured,
} from "./canvas-novel-video.js";
import {
  buildComicNovelBible,
  resolveChapterBatchInfo,
  resolveSlideImageRecord,
} from "./comic-storyboard.js";
import { prepareComicAssets } from "./novel-comic.js";
import { readModelPref, writeModelPref } from "./studio-controls.js";

function appendSafe(parent, ...items) {
  for (const item of items) {
    if (item === null || item === undefined || item === false) continue;
    if (Array.isArray(item)) appendSafe(parent, ...item);
    else parent.append(item);
  }
  return parent;
}

export const COMIC_AUDIO_ENGINES = [
  {
    id: "auto",
    title: "🎭 自动优选（全景广播剧）",
    desc: "优先火山方舟 Seed-Audio-1.5 全景演播，含动作拟音与电影配乐",
  },
  {
    id: "seed_audio_1_5",
    title: "🎬 Seed-Audio-1.5（广播剧+拟音+配乐）",
    desc: "按自然语言声线描述塑造角色嗓音、环境拟音与情绪起伏",
  },
  {
    id: "seed_tts_2_0",
    title: "🎙️ Seed-TTS-2.0（角色音色库）",
    desc: "按固定角色音色库逐句精准合成并混音",
  },
];

export const COMIC_ATMOSPHERE_CHIPS = [
  ["auto", "✨ 自动匹配"],
  ["snow", "❄️ 寒夜飘雪"],
  ["rain", "🌧️ 疾风细雨"],
  ["embers", "🔥 炭火余烬"],
  ["candle", "🕯️ 孤烛暖影"],
  ["dust", "✨ 浮光微尘"],
  ["none", "🚫 无粒子"],
];

export const COMIC_BGM_CHIPS = [
  ["auto", "✨ AI 随剧情配乐"],
  ["palace_suspense", "🏮 古风悬疑"],
  ["epic_tension", "⚔️ 燃战对峙"],
  ["warm_melancholy", "🍂 质朴叙事"],
  ["mystery_night", "🌙 诡谲暗夜"],
  ["none", "🔇 无配乐"],
];

export const COMIC_EMOTION_TAGS = [
  ["hook", "悬念抓耳"],
  ["tension", "紧绷对峙"],
  ["cold", "克制冷峻"],
  ["climax", "高潮爆发"],
  ["cliffhanger", "留白断章"],
];

/**
 * Builds normalized `NovelVideoConfig` matching `NormalizeNovelVideoConfig` in `internal/server/novel_video_tts.go`.
 */
export function buildComicVideoConfig(raw = {}) {
  const engine = ["auto", "seed_audio_1_5", "seed_tts_2_0"].includes(raw.audioEngine)
    ? raw.audioEngine
    : "auto";
  const pres = ["webtoon_cinema", "page_spotlight"].includes(raw.presentationMode)
    ? raw.presentationMode
    : "webtoon_cinema";
  const fps = Number(raw.fps) === 30 ? 30 : 60;
  const sub = ["none", "cinema_safe", "minimal"].includes(raw.subtitleStyle)
    ? raw.subtitleStyle
    : "none";
  const atmos = ["auto", "snow", "rain", "embers", "candle", "dust", "none"].includes(raw.atmosphereMode)
    ? raw.atmosphereMode
    : "auto";
  const bgm = ["auto", "palace_suspense", "epic_tension", "warm_melancholy", "mystery_night", "none"].includes(raw.bgmMood)
    ? raw.bgmMood
    : "auto";
  const spd = Number(raw.narratorSpeed);
  return {
    audioEngine: engine,
    narratorVoiceId: String(raw.narratorVoiceId || "zh_male_dayi_uranus_bigtts").trim() || "zh_male_dayi_uranus_bigtts",
    narratorVoicePrompt: String(raw.narratorVoicePrompt || "").trim(),
    narratorAuditionLine: String(raw.narratorAuditionLine || "").trim(),
    narratorSpeed: Number.isFinite(spd) && spd >= 0.7 && spd <= 1.5 ? spd : 1.08,
    dialogueEnabled: raw.dialogueEnabled !== false,
    presentationMode: pres,
    spotlightMode: "auto",
    bgmMood: bgm,
    bgmPrompt: String(raw.bgmPrompt || "").trim(),
    bgmVolume: Number.isFinite(Number(raw.bgmVolume)) ? Math.max(0, Math.min(1, Number(raw.bgmVolume))) : 0.24,
    sfxEnabled: raw.sfxEnabled !== false,
    atmosphereMode: atmos,
    subtitleStyle: sub,
    scriptModelRef: String(raw.scriptModelRef || "").trim(),
    fps,
    width: 1080,
    height: 1920,
  };
}

let activeAuditionAudio = null;

function stopActiveAudition() {
  if (activeAuditionAudio) {
    try { activeAuditionAudio.pause(); } catch {}
    activeAuditionAudio = null;
  }
}

/**
 * Native Stage `⑤ 合成视频` mounted directly inside `#comic` (`web/js/views/comic-video.js`, #989).
 */
export function renderComicVideo(host, {
  projectDir = "",
  manifest = null,
  adaptation = "漫剧主线版",
  recipe = {},
  chapterData = null,
  flatChapters = [],
  assetKit = null,
  modRes = {},
  onGoTab = null,
  onSelectChapter = null,
  onTreeRefresh = null,
  onStatusChange = null,
} = {}) {
  clear(host);
  let disposed = false;

  const curFlat = chapterData
    ? (flatChapters.find((c) => c.key === chapterData.key) || null)
    : null;

  const st = {
    loadingInit: true,
    kit: assetKit || null,
    prepared: null,
    batchId: "",
    topicId: "",
    detail: null,
    batchItem: null,
    readySlides: [], // [{ slideIndex, slide, image }]
    envConfig: {
      volcConfigured: false,
      arkConfigured: false,
      ttsConfigured: false,
      ffmpegReady: true,
      voices: NOVEL_VIDEO_VOICES,
    },
    videoCfg: buildComicVideoConfig({
      scriptModelRef: readModelPref("canvas", "text") || modRes?.sceneModels?.canvas || modRes?.defaultTextModel || "",
    }),
    timeline: null,
    dirtyTimeline: false,
    savingTimeline: false,
    planningTimeline: false,
    designingVoices: false,
    renderingVideo: false,
    activeTask: null, // { taskId, stage, pct, stopping }
    videoStamp: Date.now(),
    taskPollTimer: null,
    voiceSaveTimer: null,
  };

  const root = el("div", { class: "cs-root-host", style: { overflow: "hidden" } });
  host.appendChild(root);

  let saveTimelineBtnEl = null;

  function stopTaskPoll() {
    if (st.taskPollTimer) {
      clearInterval(st.taskPollTimer);
      st.taskPollTimer = null;
    }
  }

  function clearVoiceSaveTimer() {
    if (st.voiceSaveTimer) {
      clearTimeout(st.voiceSaveTimer);
      st.voiceSaveTimer = null;
    }
  }

  function getVoicesCatalog() {
    const list = st.envConfig?.voices;
    return Array.isArray(list) && list.length ? list : NOVEL_VIDEO_VOICES;
  }

  function findVoiceMeta(voiceId) {
    const clean = String(voiceId || "").trim();
    const list = getVoicesCatalog();
    return list.find((v) => v.id === clean) || null;
  }

  function resolveCurrentVideoPath() {
    return String(
      st.timeline?.videoPath ||
        st.batchItem?.videoPath ||
        chapterData?.videoPath ||
        chapterData?.adaptationMeta?.videoPath ||
        curFlat?.videoPath ||
        ""
    ).trim();
  }

  function buildEffectiveBible() {
    const bible = buildComicNovelBible({
      manifest,
      chapterData,
      recipe,
      kit: st.kit,
      preparedAssets: st.prepared,
    });
    if (st.videoCfg.narratorVoiceId) {
      bible.narratorVoiceId = st.videoCfg.narratorVoiceId;
    }
    if (st.videoCfg.narratorVoicePrompt) {
      bible.narratorVoicePrompt = st.videoCfg.narratorVoicePrompt;
    }
    if (st.videoCfg.narratorAuditionLine) {
      bible.narratorAuditionLine = st.videoCfg.narratorAuditionLine;
    }
    return bible;
  }

  async function persistCastVoicesToKit() {
    clearVoiceSaveTimer();
    if (!st.kit?.id) return;
    try {
      const prepChars = st.prepared?.characters || [];
      const kitChars = Array.isArray(st.kit.characters) ? st.kit.characters : [];
      const mergedChars = kitChars.map((kc) => {
        const hit = prepChars.find((pc) => pc.id === kc.id);
        if (!hit) return kc;
        const nextLooks = Array.isArray(kc.looks)
          ? kc.looks.map((lk) => {
              const pLk = (hit.looks || []).find((x) => x.id === lk.id);
              if (!pLk) return lk;
              return {
                ...lk,
                voiceId: pLk.voiceId ?? lk.voiceId,
                voicePrompt: pLk.voicePrompt ?? lk.voicePrompt,
                auditionLine: pLk.auditionLine ?? lk.auditionLine,
              };
            })
          : kc.looks;
        return {
          ...kc,
          voiceId: hit.voiceId !== undefined ? hit.voiceId : (kc.voiceId || ""),
          voicePrompt: hit.voicePrompt !== undefined ? hit.voicePrompt : (kc.voicePrompt || ""),
          auditionLine: hit.auditionLine !== undefined ? hit.auditionLine : (kc.auditionLine || ""),
          looks: nextLooks,
        };
      });
      st.kit.characters = mergedChars;
      st.kit.narratorVoiceId = st.videoCfg.narratorVoiceId;
      st.kit.narratorVoicePrompt = st.videoCfg.narratorVoicePrompt;
      st.kit.narratorAuditionLine = st.videoCfg.narratorAuditionLine;

      await api("POST", "/api/asset-kits", {
        id: st.kit.id,
        narratorVoiceId: st.videoCfg.narratorVoiceId,
        narratorVoicePrompt: st.videoCfg.narratorVoicePrompt,
        narratorAuditionLine: st.videoCfg.narratorAuditionLine,
        characters: mergedChars,
      });

      if (st.batchId) {
        await api("PATCH", `/api/canvas/batch/${encodeURIComponent(st.batchId)}/items`, {
          novelBible: buildEffectiveBible(),
        }).catch(() => {});
      }
    } catch {
      // ignore transient kit save error
    }
  }

  function schedulePersistCastVoices() {
    clearVoiceSaveTimer();
    st.voiceSaveTimer = setTimeout(() => {
      if (!disposed) void persistCastVoicesToKit();
    }, 900);
  }

  function openVolcSecretModal({ onSaved = null } = {}) {
    const arkIn = el("input", {
      type: "password",
      class: "input mono",
      placeholder: "火山方舟 ARK_API_KEY（推荐 · 支持 Seed-Audio-1.5 广播剧+拟音+配乐）",
    });
    const ttsIn = el("input", {
      type: "password",
      class: "input mono",
      placeholder: "豆包语音 VOLC_API_KEY（可选 · 支持 Seed-TTS-2.0 角色音色库）",
    });
    let busy = false;
    let dlg = null;
    const closeSelf = () => { dlg?._closeSelf?.(); };
    const saveBtn = el("button", { type: "button", class: "btn btn-sm btn-primary" }, "保存密钥");
    const clearBtn = (st.envConfig.volcConfigured || st.envConfig.arkConfigured || st.envConfig.ttsConfigured)
      ? el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: async () => {
            if (busy) return;
            busy = true;
            try {
              await api("POST", "/api/canvas/novel/video/secret", { clear: true });
              const fresh = await api("GET", "/api/canvas/novel/video/config").catch(() => null);
              if (fresh) st.envConfig = { ...st.envConfig, ...fresh };
              closeSelf();
              toast("已清除火山语音密钥");
              if (!disposed) paint();
            } catch (e) {
              toast(e?.message || "清除失败", { type: "error" });
            } finally {
              busy = false;
            }
          },
        }, "清除已有密钥")
      : null;
    const cancelBtn = el("button", { type: "button", class: "btn btn-sm", onClick: () => { if (!busy) closeSelf(); } }, "取消");

    saveBtn.addEventListener("click", async () => {
      if (busy) return;
      const arkApiKey = arkIn.value.trim();
      const apiKey = ttsIn.value.trim();
      if (!arkApiKey && !apiKey) {
        toast("请至少填写一项 API Key", { type: "warn" });
        return;
      }
      busy = true;
      saveBtn.disabled = true;
      saveBtn.textContent = "保存中…";
      try {
        await api("POST", "/api/canvas/novel/video/secret", {
          arkApiKey,
          apiKey,
        });
        const fresh = await api("GET", "/api/canvas/novel/video/config").catch(() => null);
        if (fresh) st.envConfig = { ...st.envConfig, ...fresh };
        closeSelf();
        pulseAnchor();
        toast("✓ 火山语音密钥已保存");
        if (!disposed) paint();
        onSaved?.();
      } catch (e) {
        busy = false;
        saveBtn.disabled = false;
        saveBtn.textContent = "保存密钥";
        toast(e?.message || "保存密钥失败", { type: "error" });
      }
    });

    const footer = [clearBtn, cancelBtn, saveBtn].filter(Boolean);
    dlg = showStackedModal("🔑 配置火山引擎语音合成密钥", el("div", { class: "col", style: { gap: "12px", minWidth: "420px" } },
      el("span", { class: "muted", style: { fontSize: "12.5px", lineHeight: "1.55" } },
        "密钥安全存储在本机系统钥匙串中，绝不上传至第三方服务器。配置火山方舟 ARK_API_KEY 即可解锁多角色全景广播剧演播、动作拟音与电影配乐。"
      ),
      el("label", { class: "col", style: { gap: "4px" } },
        el("span", { style: { fontSize: "12px", fontWeight: "600" } },
          `火山方舟 API Key (ARK_API_KEY)${st.envConfig.arkConfigured ? " · ✓ 已配置" : ""}`
        ),
        arkIn
      ),
      el("label", { class: "col", style: { gap: "4px" } },
        el("span", { style: { fontSize: "12px", fontWeight: "600" } },
          `豆包语音 API Key (VOLC_API_KEY)${st.envConfig.ttsConfigured ? " · ✓ 已配置" : ""}`
        ),
        ttsIn
      )
    ), footer);
    setTimeout(() => arkIn.focus({ preventScroll: true }), 30);
  }

  async function runAudition({ voiceId, voicePrompt, role, characterId = "", characterName = "", sampleText = "", btnEl = null }) {
    if (!st.envConfig.volcConfigured && !st.envConfig.arkConfigured && !st.envConfig.ttsConfigured) {
      openVolcSecretModal({
        onSaved: () => {
          void runAudition({ voiceId, voicePrompt, role, characterId, characterName, sampleText, btnEl });
        },
      });
      return;
    }
    const origText = btnEl?.textContent || "▶ 试听";
    if (btnEl) {
      btnEl.disabled = true;
      btnEl.textContent = "⏳ 合成…";
    }
    try {
      const res = await api("POST", "/api/canvas/novel/video/audition", {
        ...(st.kit?.id && characterId ? { kitId: st.kit.id, characterId } : {}),
        voiceId: voiceId || "zh_male_dayi_uranus_bigtts",
        voicePrompt: String(voicePrompt || "").trim(),
        role: role || "narrator",
        characterName: String(characterName || "").trim(),
        audioEngine: st.videoCfg.audioEngine || "auto",
        text: String(sampleText || "").trim(),
        speed: st.videoCfg.narratorSpeed || 1.05,
      });
      if (res?.audioPath && typeof Audio !== "undefined") {
        stopActiveAudition();
        activeAuditionAudio = new Audio(`${localImg(res.audioPath)}&_t=${Date.now()}`);
        await activeAuditionAudio.play();
        pulseAnchor();
      }
    } catch (e) {
      toast(e?.message || "试听失败，请检查火山语音密钥", { type: "error" });
    } finally {
      if (btnEl && !disposed) {
        btnEl.disabled = false;
        btnEl.textContent = origText;
      }
    }
  }

  /**
   * Searchable Voice Picker Modal with gender/category filter chips (HP-001: zero <select> >8 options!).
   */
  function openVoicePickerModal({ title, currentVoiceId, voicePrompt = "", role = "character", characterName = "", onPick }) {
    const voices = getVoicesCatalog();
    let q = "";
    let filterCat = "all"; // all | narrator | male | female | character

    const searchIn = el("input", {
      type: "search",
      class: "input",
      placeholder: "搜索音色名称、风格特点或适用角色…",
      "aria-label": "搜索配音音色",
    });
    const filterRow = el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } });
    const listEl = el("div", { class: "cs-picker-list" });

    const matchesCategory = (v) => {
      if (filterCat === "all") return true;
      const cat = String(v.category || v.gender || "").toLowerCase();
      const id = String(v.id || "").toLowerCase();
      if (filterCat === "narrator") return cat === "narrator" || String(v.name || "").includes("旁白");
      if (filterCat === "male") return cat === "male" || id.includes("_male_");
      if (filterCat === "female") return cat === "female" || id.includes("_female_");
      return cat === "character";
    };

    const renderFilterChips = () => {
      clear(filterRow);
      for (const [cid, lbl] of [
        ["all", "全部音色"],
        ["narrator", "🎙️ 旁白讲述"],
        ["male", "♂ 男声"],
        ["female", "♀ 女声"],
        ["character", "🎭 特色角色"],
      ]) {
        filterRow.appendChild(el("button", {
          type: "button",
          class: "cvd-chip" + (filterCat === cid ? " is-active" : ""),
          onClick: () => {
            filterCat = cid;
            renderFilterChips();
            renderVoiceRows();
          },
        }, lbl));
      }
    };

    const renderVoiceRows = () => {
      clear(listEl);
      const kw = q.trim().toLowerCase();
      const matched = voices.filter((v) => {
        if (!matchesCategory(v)) return false;
        if (!kw) return true;
        return `${v.name || ""} ${v.desc || ""} ${v.id || ""}`.toLowerCase().includes(kw);
      });
      if (!matched.length) {
        listEl.appendChild(el("div", { class: "muted", style: { padding: "20px", textAlign: "center", fontSize: "12.5px" } }, "没有匹配的音色"));
        return;
      }
      for (const v of matched) {
        const isCur = v.id === currentVoiceId;
        const auditionBtn = el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: (e) => {
            e.stopPropagation();
            void runAudition({
              voiceId: v.id,
              voicePrompt,
              role,
              characterName,
              sampleText: v.sampleText || "",
              btnEl: auditionBtn,
            });
          },
        }, "▶ 试听");

        const row = el("div", {
          class: "cs-picker-item" + (isCur ? " is-active" : ""),
          role: "button",
          tabindex: "0",
          onClick: () => {
            closeModal();
            onPick?.(v);
          },
          onKeydown: (e) => {
            if (e.isComposing || e.keyCode === 229) return;
            if (e.key === "Enter" || e.key === " ") {
              e.preventDefault();
              closeModal();
              onPick?.(v);
            }
          },
        });
        appendSafe(row,
          el("div", { class: "col", style: { gap: "3px", minWidth: "0", flex: "1" } },
            el("div", { class: "row", style: { gap: "6px", alignItems: "center" } },
              el("strong", { style: { fontSize: "13px" } }, v.name || v.id),
              isCur ? el("span", { class: "badge badge-accent" }, "当前音色") : null
            ),
            v.desc ? el("span", { class: "muted", style: { fontSize: "11.5px" } }, v.desc) : null
          ),
          auditionBtn
        );
        listEl.appendChild(row);
      }
    };

    searchIn.addEventListener("input", () => {
      q = searchIn.value;
      renderVoiceRows();
    });
    searchIn.addEventListener("keydown", (e) => {
      if (e.isComposing || e.keyCode === 229) return;
      if (e.key === "Escape") e.stopPropagation();
    });

    renderFilterChips();
    renderVoiceRows();
    showModal(title || "🎙️ 选择配音音色", el("div", { class: "col", style: { gap: "10px", minWidth: "430px" } },
      searchIn,
      filterRow,
      listEl
    ), [
      el("button", { type: "button", class: "btn btn-sm", onClick: closeModal }, "关闭"),
    ]);
    setTimeout(() => searchIn.focus({ preventScroll: true }), 30);
  }

  async function designAllCastVoices() {
    if (st.designingVoices || st.renderingVideo) return;
    st.designingVoices = true;
    paint();
    try {
      const bible = buildEffectiveBible();
      const sampleText = String(chapterData?.adaptationText || chapterData?.original || "").slice(0, 1200);
      const res = await aiDesignNovelVoices({
        target: "all",
        bible,
        sampleText,
        modelRef: st.videoCfg.scriptModelRef || "",
        currentNarratorVoiceId: st.videoCfg.narratorVoiceId,
        currentNarratorVoicePrompt: st.videoCfg.narratorVoicePrompt,
      });
      if (disposed) return;

      if (res?.narrator) {
        if (res.narrator.voiceId) st.videoCfg.narratorVoiceId = res.narrator.voiceId;
        if (res.narrator.voicePrompt) st.videoCfg.narratorVoicePrompt = res.narrator.voicePrompt;
        if (res.narrator.auditionLine) st.videoCfg.narratorAuditionLine = res.narrator.auditionLine;
      }
      const charList = Array.isArray(res?.characters) ? res.characters : [];
      const prepChars = st.prepared?.characters || [];
      for (const designed of charList) {
        const hit = prepChars.find((c) => c.id === designed.id || c.name === designed.name);
        if (!hit) continue;
        if (designed.voiceId) hit.voiceId = designed.voiceId;
        if (designed.voicePrompt) hit.voicePrompt = designed.voicePrompt;
        if (designed.auditionLine) hit.auditionLine = designed.auditionLine;
        const activeLook = Array.isArray(hit.looks)
          ? (hit.looks.find((lk) => lk.id === hit.activeLookId) || hit.looks[0])
          : null;
        if (activeLook && (activeLook.voicePrompt || activeLook.voiceId)) {
          if (designed.voiceId) activeLook.voiceId = designed.voiceId;
          if (designed.voicePrompt) activeLook.voicePrompt = designed.voicePrompt;
          if (designed.auditionLine) activeLook.auditionLine = designed.auditionLine;
        }
      }
      await persistCastVoicesToKit();
      inkFeedback("✨ 已智能分配全员声线", { tone: "seal" });
    } catch (e) {
      if (!disposed) toast(e?.message || "AI 分配音色失败", { type: "error" });
    } finally {
      st.designingVoices = false;
      if (!disposed) paint();
    }
  }

  async function planScriptTimeline() {
    if (!st.batchId || !st.topicId || st.planningTimeline || st.renderingVideo) return;
    st.planningTimeline = true;
    paint();
    try {
      const res = await api("POST", "/api/canvas/novel/video/plan", {
        batchId: st.batchId,
        topicId: st.topicId,
        bible: buildEffectiveBible(),
        config: buildComicVideoConfig(st.videoCfg),
        modelRef: st.videoCfg.scriptModelRef || "",
      });
      if (disposed) return;
      if (res?.timeline) {
        st.timeline = res.timeline;
        st.dirtyTimeline = false;
        inkFeedback("✨ 已生成逐镜配音台本", { tone: "seal" });
      }
    } catch (e) {
      if (!disposed) toast(e?.message || "生成配音台本失败", { type: "error" });
    } finally {
      st.planningTimeline = false;
      if (!disposed) paint();
    }
  }

  function syncSaveTimelineBtnUI() {
    if (!saveTimelineBtnEl) return;
    saveTimelineBtnEl.disabled = !st.timeline || !st.dirtyTimeline || st.savingTimeline || st.renderingVideo;
    saveTimelineBtnEl.textContent = st.savingTimeline
      ? "⏳ 保存中…"
      : (st.dirtyTimeline ? "💾 保存台本 ●" : "💾 台本已保存");
  }

  async function saveScriptTimeline({ silent = false } = {}) {
    if (!st.batchId || !st.topicId || !st.timeline || st.savingTimeline) return true;
    st.savingTimeline = true;
    syncSaveTimelineBtnUI();
    try {
      st.timeline.config = buildComicVideoConfig(st.videoCfg);
      const res = await api("PUT", `/api/canvas/novel/video/${encodeURIComponent(st.batchId)}/${encodeURIComponent(st.topicId)}`, {
        timeline: st.timeline,
      });
      if (disposed) return false;
      if (res?.timeline) st.timeline = res.timeline;
      st.dirtyTimeline = false;
      if (!silent) inkFeedback("已保存配音台本", { tone: "seal" });
      syncSaveTimelineBtnUI();
      return true;
    } catch (e) {
      if (!disposed) toast(e?.message || "保存台本失败", { type: "error" });
      syncSaveTimelineBtnUI();
      return false;
    } finally {
      st.savingTimeline = false;
      syncSaveTimelineBtnUI();
    }
  }

  async function pollVideoTasksOnce() {
    if (disposed || !st.batchId) return;
    try {
      const res = await api("GET", `/api/canvas/novel/video/tasks?batchId=${encodeURIComponent(st.batchId)}`);
      if (disposed) return;
      const tasks = Array.isArray(res?.tasks) ? res.tasks : [];
      const curTask = tasks.find((t) => !st.topicId || t.topicId === st.topicId) || tasks[0] || null;
      const prevKey = JSON.stringify(st.activeTask || null);
      st.activeTask = curTask || (st.renderingVideo ? st.activeTask : null);
      if (!curTask && !st.renderingVideo) {
        stopTaskPoll();
      }
      if (JSON.stringify(st.activeTask || null) !== prevKey) {
        updateProgressBannerDOM();
      }
    } catch {
      if (!st.renderingVideo) stopTaskPoll();
    }
  }

  function startTaskPolling() {
    if (st.taskPollTimer || disposed || !st.batchId) return;
    st.taskPollTimer = setInterval(() => {
      void pollVideoTasksOnce();
    }, 1200);
  }

  async function stopVideoSynthesis() {
    if (!st.batchId || !st.activeTask?.taskId) return;
    try {
      await api("POST", "/api/canvas/novel/video/stop", {
        batchId: st.batchId,
        topicId: st.topicId || st.activeTask.topicId || "",
        taskId: st.activeTask.taskId,
      });
      toast("⏹ 正在停止视频合成…");
    } catch (e) {
      toast(e?.message || "停止合成失败", { type: "error" });
    }
  }

  async function syncCompletedVideoToChapter(videoPath) {
    if (!projectDir || !videoPath) return;
    if (chapterData) {
      chapterData.videoPath = videoPath;
      chapterData.status = "done";
      if (!chapterData.adaptationMeta) chapterData.adaptationMeta = {};
      chapterData.adaptationMeta.videoPath = videoPath;
      chapterData.adaptationMeta.status = "done";
      if (st.batchId) chapterData.adaptationMeta.batchId = st.batchId;
      if (st.topicId) chapterData.adaptationMeta.topicId = st.topicId;
    }
    if (curFlat) {
      curFlat.videoPath = videoPath;
      curFlat.status = "done";
      if (st.batchId) curFlat.batchId = st.batchId;
      if (st.topicId) curFlat.topicId = st.topicId;
    }
    onStatusChange?.();
    try {
      await api("POST", "/api/novel-studio/chapter/sync-status", {
        dir: projectDir,
        adaptation,
        adaptationPath: chapterData?.adaptationPath || curFlat?.adaptationPath || "",
        chapterKey: chapterData?.key || curFlat?.key || "",
        batchId: st.batchId,
        topicId: st.topicId,
        videoPath,
        doneImages: st.readySlides.length,
        status: "done",
      });
      onTreeRefresh?.();
    } catch {
      // ignore transient frontmatter write contention
    }
  }

  async function runVideoRender() {
    if (!st.batchId || !st.topicId || st.renderingVideo) return;
    if (!st.envConfig.volcConfigured && !st.envConfig.arkConfigured && !st.envConfig.ttsConfigured) {
      openVolcSecretModal({
        onSaved: () => { void runVideoRender(); },
      });
      return;
    }
    st.renderingVideo = true;
    st.activeTask = {
      taskId: "",
      batchId: st.batchId,
      topicId: st.topicId,
      pct: 5,
      stage: "🎬 正在提交多角色配音与视频合成任务…",
    };
    paint();
    startTaskPolling();
    try {
      await persistCastVoicesToKit();
      const cfg = buildComicVideoConfig(st.videoCfg);
      if (st.timeline && st.dirtyTimeline) {
        await saveScriptTimeline({ silent: true });
      }
      const res = await api("POST", "/api/canvas/novel/video/render", {
        batchId: st.batchId,
        topicId: st.topicId,
        bible: buildEffectiveBible(),
        config: cfg,
        ...(st.timeline ? { timeline: st.timeline } : {}),
        reveal: false,
      });
      if (disposed) return;
      if (res?.timeline) {
        st.timeline = res.timeline;
        st.dirtyTimeline = false;
      }
      const outPath = String(res?.videoPath || res?.timeline?.videoPath || "").trim();
      st.videoStamp = Date.now();
      if (outPath) {
        await syncCompletedVideoToChapter(outPath);
        toast("🎉 有声漫 MP4 合成完成！");
      }
    } catch (e) {
      if (!disposed) toast(e?.message || "合成有声漫视频失败", { type: "error" });
    } finally {
      st.renderingVideo = false;
      st.activeTask = null;
      stopTaskPoll();
      if (!disposed) paint();
    }
  }

  let progressHostEl = null;
  function updateProgressBannerDOM() {
    if (!progressHostEl) return;
    clear(progressHostEl);
    const task = st.activeTask;
    if (!task && !st.renderingVideo) {
      progressHostEl.hidden = true;
      return;
    }
    progressHostEl.hidden = false;
    const pct = Math.max(4, Math.min(99, Number(task?.pct || 8)));
    const stageText = String(task?.stage || "正在合成多角色配音与动态漫视频…");
    const box = el("div", { class: "cvd-progress-box" },
      el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px" } },
        el("strong", { style: { fontSize: "12px", color: "var(--accent, #ba3e27)" } }, stageText),
        el("span", { class: "mono", style: { fontSize: "11.5px", fontWeight: "700" } }, `${pct}%`)
      ),
      el("div", { class: "csb-progress-track", style: { width: "100%" } },
        el("div", { class: "csb-progress-fill", style: { width: `${pct}%` } })
      ),
      task?.taskId
        ? el("div", { class: "row", style: { justifyContent: "flex-end" } },
            el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: () => { void stopVideoSynthesis(); },
            }, "⏹ 停止合成")
          )
        : null
    );
    progressHostEl.appendChild(box);
  }

  function openSpeakerPickerModal(beat, onPicked) {
    const chars = st.prepared?.characters || st.kit?.characters || [];
    const listEl = el("div", { class: "cs-picker-list" });
    const options = [
      { role: "narrator", characterId: "", characterName: "旁白", sub: "全局叙事讲述旁白" },
      ...chars.map((c) => ({
        role: "character",
        characterId: c.id,
        characterName: c.name,
        sub: c.roleTag || c.appearance || "本章出场角色",
      })),
    ];
    for (const opt of options) {
      const isCur = opt.role === "narrator"
        ? beat.speakerRole !== "character"
        : (beat.speakerRole === "character" && (beat.characterId === opt.characterId || beat.characterName === opt.characterName));
      listEl.appendChild(el("button", {
        type: "button",
        class: "cs-picker-item" + (isCur ? " is-active" : ""),
        onClick: () => {
          beat.speakerRole = opt.role;
          beat.characterId = opt.characterId;
          beat.characterName = opt.role === "character" ? opt.characterName : "";
          closeModal();
          onPicked?.();
        },
      },
        el("div", { class: "col", style: { gap: "2px", flex: "1" } },
          el("strong", { style: { fontSize: "13px" } }, opt.role === "narrator" ? "🎙️ 旁白" : `👤 ${opt.characterName}`),
          el("span", { class: "muted", style: { fontSize: "11.5px" } }, String(opt.sub || "").slice(0, 60))
        ),
        isCur ? el("span", { class: "badge badge-accent" }, "当前") : null
      ));
    }
    showModal("选择本句说话人", listEl, [
      el("button", { type: "button", class: "btn btn-sm", onClick: closeModal }, "关闭"),
    ]);
  }

  function renderEngineSection() {
    const busy = st.renderingVideo;
    const engineGrid = el("div", { class: "cvd-engine-grid", role: "group", "aria-label": "配音合成引擎" });
    for (const eng of COMIC_AUDIO_ENGINES) {
      const isCur = st.videoCfg.audioEngine === eng.id;
      engineGrid.appendChild(el("button", {
        type: "button",
        class: "csb-strategy-btn" + (isCur ? " is-active" : ""),
        disabled: busy,
        onClick: () => {
          st.videoCfg.audioEngine = eng.id;
          paint();
        },
      },
        el("div", { class: "csb-strategy-title" },
          el("span", null, eng.title),
          isCur ? el("span", { style: { color: "var(--accent, #ba3e27)" } }, "●") : null
        ),
        el("div", { class: "csb-strategy-sub" }, eng.desc)
      ));
    }

    const volcReady = Boolean(st.envConfig.volcConfigured || st.envConfig.arkConfigured || st.envConfig.ttsConfigured);
    const statusRow = el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } });
    appendSafe(statusRow,
      volcReady
        ? el("button", {
            type: "button",
            class: "btn btn-sm",
            title: "点击更新或管理火山方舟 / 豆包语音 API Key",
            onClick: () => openVolcSecretModal(),
          }, "✓ 火山语音已就绪（管理密钥）")
        : el("button", {
            type: "button",
            class: "btn btn-sm btn-primary",
            onClick: () => openVolcSecretModal(),
          }, "🔑 配置火山语音密钥"),
      st.envConfig.ffmpegReady !== false
        ? el("span", { class: "badge badge-ok" }, "✓ FFmpeg 已就绪")
        : el("span", { class: "badge badge-warn" }, "⚠ 未检测到 FFmpeg（合成 MP4 需本机安装 FFmpeg）")
    );

    return el("section", { class: "cvd-section" },
      el("div", { class: "cvd-section-head" },
        el("strong", { style: { fontSize: "13.5px" } }, "1. 配音引擎与环境状态"),
        statusRow
      ),
      engineGrid
    );
  }

  function renderVoiceCard({ isNarrator = false, character = null }) {
    const busy = st.renderingVideo || st.designingVoices;
    const eff = isNarrator
      ? {
          voiceId: st.videoCfg.narratorVoiceId || "zh_male_dayi_uranus_bigtts",
          voicePrompt: st.videoCfg.narratorVoicePrompt || "",
          auditionLine: st.videoCfg.narratorAuditionLine || "",
        }
      : getEffectiveCharacterVoice(character);

    const vMeta = findVoiceMeta(eff.voiceId);
    const voiceBadgeLabel = vMeta ? vMeta.name : (eff.voiceId || "默认音色");
    const configured = isNarrator ? true : isCharacterVoiceConfigured(character);

    const looks = Array.isArray(character?.looks) ? character.looks : [];
    const activeLook = looks.find((lk) => lk.id === character?.activeLookId) || looks[0] || null;
    const refPath = !isNarrator
      ? (activeLook?.refSpecs?.[0]?.path || activeLook?.refSpecs?.[0]?.localPath || character?.refSpecs?.[0]?.path || character?.refSpecs?.[0]?.localPath || "")
      : "";

    const avatar = isNarrator
      ? el("span", { class: "csb-cast-avatar" }, "🎙")
      : (refPath
          ? el("img", { class: "csb-cast-avatar", src: localImg(refPath, 96), alt: character?.name || "" })
          : el("span", { class: "csb-cast-avatar" }, String(character?.name || "角").slice(0, 1)));

    const voicePickBtn = el("button", {
      type: "button",
      class: "cvd-voice-badge-btn",
      disabled: busy,
      title: "点击打开可搜索音色库（支持按性别/类别筛选与试听）",
      onClick: () => {
        openVoicePickerModal({
          title: isNarrator ? "🎙️ 选择旁白基础音色" : `🎙️ 选择「${character.name}」的配音音色`,
          currentVoiceId: eff.voiceId,
          voicePrompt: eff.voicePrompt,
          role: isNarrator ? "narrator" : "character",
          characterName: isNarrator ? "" : character.name,
          onPick: (picked) => {
            if (isNarrator) {
              st.videoCfg.narratorVoiceId = picked.id;
            } else {
              character.voiceId = picked.id;
              if (activeLook && activeLook.voiceId) activeLook.voiceId = picked.id;
            }
            void persistCastVoicesToKit();
            paint();
          },
        });
      },
    },
      el("span", null, `🔊 ${voiceBadgeLabel}`),
      el("span", { class: "muted", "aria-hidden": "true" }, "▾")
    );

    const promptIn = el("input", {
      type: "text",
      class: "input",
      style: { fontSize: "12px" },
      value: eff.voicePrompt || "",
      placeholder: isNarrator
        ? "自然语言声线描述（如：28岁沉稳青年男性说书人，低沉磁性、带悬念呼吸感）"
        : `描述「${character?.name || "角色"}」的年龄、音质与语气特征（供 Seed-Audio-1.5 塑造专属嗓音）`,
    });
    let composing = false;
    const applyPromptVal = (val) => {
      if (isNarrator) {
        st.videoCfg.narratorVoicePrompt = val;
      } else {
        character.voicePrompt = val;
        if (activeLook && activeLook.voicePrompt) activeLook.voicePrompt = val;
      }
      schedulePersistCastVoices();
    };
    promptIn.addEventListener("compositionstart", () => { composing = true; });
    promptIn.addEventListener("compositionend", () => {
      composing = false;
      applyPromptVal(promptIn.value);
    });
    promptIn.addEventListener("input", (e) => {
      if (e.isComposing || composing) return;
      applyPromptVal(promptIn.value);
    });

    const presetRow = el("div", { class: "cvd-preset-chips" });
    for (const p of QUICK_VOCAL_PRESETS) {
      presetRow.appendChild(el("button", {
        type: "button",
        class: "cvd-chip" + (eff.voicePrompt === p.prompt ? " is-active" : ""),
        disabled: busy,
        title: p.prompt,
        onClick: () => {
          promptIn.value = p.prompt;
          applyPromptVal(p.prompt);
          paint();
        },
      }, p.label));
    }

    const auditionBtn = el("button", {
      type: "button",
      class: "btn btn-sm",
      disabled: busy,
      onClick: () => {
        void runAudition({
          voiceId: eff.voiceId,
          voicePrompt: promptIn.value.trim(),
          role: isNarrator ? "narrator" : "character",
          characterId: isNarrator ? "" : character?.id,
          characterName: isNarrator ? "" : character?.name,
          sampleText: eff.auditionLine || vMeta?.sampleText || "",
          btnEl: auditionBtn,
        });
      },
    }, "▶ 试听");

    return el("div", { class: "cvd-voice-card" },
      el("div", { class: "cvd-voice-top" },
        el("div", { class: "row", style: { gap: "8px", alignItems: "center" } },
          avatar,
          el("strong", { style: { fontSize: "13px" } }, isNarrator ? "旁白 (Narrator)" : (character?.name || "角色")),
          !isNarrator && character?.roleTag ? el("span", { class: "badge" }, character.roleTag) : null,
          !isNarrator && !configured ? el("span", { class: "badge badge-warn" }, "待配音色") : null
        ),
        el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } },
          voicePickBtn,
          auditionBtn
        )
      ),
      promptIn,
      presetRow
    );
  }

  function renderVoiceCastingSection() {
    const chars = st.prepared?.characters || st.kit?.characters || [];
    const cards = [
      renderVoiceCard({ isNarrator: true }),
      ...chars.map((ch) => renderVoiceCard({ isNarrator: false, character: ch })),
    ];
    return el("section", { class: "cvd-section" },
      el("div", { class: "cvd-section-head" },
        el("div", { class: "row", style: { gap: "8px", alignItems: "center" } },
          el("strong", { style: { fontSize: "13.5px" } }, "2. 旁白与角色配音阵容"),
          el("span", { class: "muted", style: { fontSize: "12px" } }, "音色自动同步至关联资产库，全书各章共用")
        ),
        el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          disabled: st.designingVoices || st.renderingVideo,
          onClick: () => { void designAllCastVoices(); },
        }, st.designingVoices ? "⏳ AI 正在分配音色…" : "✨ AI 一键分配全员音色")
      ),
      ...cards
    );
  }

  function renderCameraAndAtmosphereSection() {
    const busy = st.renderingVideo;

    const presGroup = el("div", { class: "csb-param-group" });
    for (const [val, lbl] of [
      ["webtoon_cinema", "📜 条漫长卷滚动 · 2.5D 景深"],
      ["page_spotlight", "📖 整页漫书翻页"],
    ]) {
      presGroup.appendChild(el("button", {
        type: "button",
        class: "csb-pill-btn" + (st.videoCfg.presentationMode === val ? " is-active" : ""),
        disabled: busy,
        onClick: () => { st.videoCfg.presentationMode = val; paint(); },
      }, lbl));
    }

    const fpsGroup = el("div", { class: "csb-param-group" });
    for (const [val, lbl] of [[60, "60 FPS 丝滑"], [30, "30 FPS 轻量"]]) {
      fpsGroup.appendChild(el("button", {
        type: "button",
        class: "csb-pill-btn" + (Number(st.videoCfg.fps) === val ? " is-active" : ""),
        disabled: busy,
        onClick: () => { st.videoCfg.fps = val; paint(); },
      }, lbl));
    }

    const subOn = st.videoCfg.subtitleStyle !== "none";
    const subToggle = el("button", {
      type: "button",
      class: "cvd-chip" + (subOn ? " is-active" : ""),
      disabled: busy,
      title: "漫画画面已自带气泡文字时建议关闭烧录字幕，避免遮挡画面；需要底部角色名签字幕时可开启",
      onClick: () => {
        st.videoCfg.subtitleStyle = subOn ? "none" : "cinema_safe";
        paint();
      },
    }, subOn ? "✓ 烧录动态字幕（底部名签）" : "烧录动态字幕（关 · 保留原漫气泡）");

    const atmosRow = el("div", { class: "cvd-preset-chips" });
    for (const [id, lbl] of COMIC_ATMOSPHERE_CHIPS) {
      atmosRow.appendChild(el("button", {
        type: "button",
        class: "cvd-chip" + (st.videoCfg.atmosphereMode === id ? " is-active" : ""),
        disabled: busy,
        onClick: () => { st.videoCfg.atmosphereMode = id; paint(); },
      }, lbl));
    }

    const bgmRow = el("div", { class: "cvd-preset-chips" });
    for (const [id, lbl] of COMIC_BGM_CHIPS) {
      bgmRow.appendChild(el("button", {
        type: "button",
        class: "cvd-chip" + (st.videoCfg.bgmMood === id ? " is-active" : ""),
        disabled: busy,
        onClick: () => { st.videoCfg.bgmMood = id; paint(); },
      }, lbl));
    }

    const modelWrap = el("div", { class: "row", style: { gap: "6px", alignItems: "center" } },
      el("span", { class: "muted", style: { fontSize: "12px" } }, "台本模型")
    );
    try {
      const mp = createTextModelPicker(modRes, st.videoCfg.scriptModelRef, "canvas", (v) => {
        st.videoCfg.scriptModelRef = v;
        writeModelPref("canvas", "text", v);
      }, { allowEmpty: true });
      if (mp?.el) modelWrap.appendChild(mp.el);
    } catch {}

    return el("section", { class: "cvd-section" },
      el("div", { class: "cvd-section-head" },
        el("strong", { style: { fontSize: "13.5px" } }, "3. 画面运镜、字幕与氛围配乐"),
        modelWrap
      ),
      el("div", { class: "row", style: { gap: "10px", alignItems: "center", flexWrap: "wrap" } },
        presGroup,
        fpsGroup,
        subToggle
      ),
      el("div", { class: "col", style: { gap: "4px" } },
        el("span", { class: "muted", style: { fontSize: "11.5px", fontWeight: "600" } }, "环境粒子氛围"),
        atmosRow
      ),
      el("div", { class: "col", style: { gap: "4px" } },
        el("span", { class: "muted", style: { fontSize: "11.5px", fontWeight: "600" } }, "电影背景配乐"),
        bgmRow
      )
    );
  }

  function renderTimelineSection() {
    const busy = st.renderingVideo || st.planningTimeline;
    saveTimelineBtnEl = el("button", {
      type: "button",
      class: "btn btn-sm",
      disabled: !st.timeline || !st.dirtyTimeline || st.savingTimeline || busy,
      onClick: () => { void saveScriptTimeline({ silent: false }); },
    }, st.dirtyTimeline ? "💾 保存台本 ●" : "💾 保存台本");

    const head = el("div", { class: "cvd-section-head" },
      el("div", { class: "row", style: { gap: "8px", alignItems: "center" } },
        el("strong", { style: { fontSize: "13.5px" } }, "4. 逐镜配音台本与时间轴"),
        st.timeline?.totalDurationMs
          ? el("span", { class: "badge mono" }, `预计总长 ${(st.timeline.totalDurationMs / 1000).toFixed(1)}s`)
          : null
      ),
      el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
        el("button", {
          type: "button",
          class: "btn btn-sm" + (!st.timeline ? " btn-primary" : ""),
          disabled: busy,
          onClick: () => { void planScriptTimeline(); },
        }, st.planningTimeline ? "⏳ AI 编排台本中…" : "✨ AI 生成/刷新逐镜台本"),
        st.timeline ? saveTimelineBtnEl : null
      )
    );

    const sec = el("section", { class: "cvd-section" }, head);

    const shots = Array.isArray(st.timeline?.shots) ? st.timeline.shots : [];
    if (!shots.length) {
      sec.appendChild(el("div", { class: "muted", style: { padding: "14px 8px", fontSize: "12.5px", lineHeight: "1.6" } },
        "点击上方「✨ AI 生成/刷新逐镜台本」即可提前预览与精修每镜的旁白、角色对白、情绪标签与动作拟音；也可直接点击右侧「一键合成」，系统将自动完成台本对齐与配音合成。"
      ));
      return sec;
    }

    if (st.timeline?.scoreDirection) {
      sec.appendChild(el("div", { class: "csb-readiness-info" }, `🎵 配乐编排：${st.timeline.scoreDirection}`));
    }

    shots.forEach((shot, sIdx) => {
      const matchedReady = st.readySlides.find((r) => r.slideIndex === shot.slideIndex) || st.readySlides[sIdx];
      const imgPath = shot.imagePath || matchedReady?.image?.thumb || matchedReady?.image?.path || "";
      const thumbEl = imgPath
        ? el("img", { class: "cvd-shot-thumb", src: localImg(imgPath, 180), alt: `P${sIdx + 1}`, loading: "lazy" })
        : el("div", { class: "cvd-shot-thumb", style: { display: "flex", alignItems: "center", justifyContent: "center", fontWeight: "700" } }, `P${sIdx + 1}`);

      const foleyIn = el("input", {
        type: "text",
        class: "input",
        style: { fontSize: "11.5px", height: "28px" },
        value: shot.sceneFoley || "",
        placeholder: "本镜环境声与动作拟音（如：风雪呼啸声、木门吱呀推开）",
      });
      let foleyComp = false;
      foleyIn.addEventListener("compositionstart", () => { foleyComp = true; });
      foleyIn.addEventListener("compositionend", () => {
        foleyComp = false;
        shot.sceneFoley = foleyIn.value;
        st.dirtyTimeline = true;
        syncSaveTimelineBtnUI();
      });
      foleyIn.addEventListener("input", (e) => {
        shot.sceneFoley = foleyIn.value;
        if (e.isComposing || foleyComp) return;
        st.dirtyTimeline = true;
        syncSaveTimelineBtnUI();
      });

      const beatsCol = el("div", { class: "col", style: { gap: "6px" } });
      const beats = Array.isArray(shot.beats) ? shot.beats : (shot.beats = []);
      beats.forEach((bt, bIdx) => {
        const spkLabel = bt.speakerRole === "character" && bt.characterName
          ? `👤 ${bt.characterName}`
          : "🎙️ 旁白";
        const spkBtn = el("button", {
          type: "button",
          class: "cvd-chip is-active",
          disabled: busy,
          title: "点击切换本句说话角色",
          onClick: () => openSpeakerPickerModal(bt, () => {
            st.dirtyTimeline = true;
            paint();
          }),
        }, `${spkLabel} ▾`);

        const curEmoIdx = Math.max(0, COMIC_EMOTION_TAGS.findIndex(([k]) => k === bt.emotionTag));
        const [emoKey, emoLbl] = COMIC_EMOTION_TAGS[curEmoIdx] || COMIC_EMOTION_TAGS[0];
        const emoBtn = el("button", {
          type: "button",
          class: "cvd-chip",
          disabled: busy,
          title: "点击切换本句情绪语气",
          onClick: () => {
            const next = COMIC_EMOTION_TAGS[(curEmoIdx + 1) % COMIC_EMOTION_TAGS.length];
            bt.emotionTag = next[0];
            st.dirtyTimeline = true;
            paint();
          },
        }, emoLbl || emoKey);

        const lineTa = el("textarea", {
          class: "csb-textarea is-dialogue",
          style: { flex: "1 1 220px", minHeight: "42px", padding: "5px 8px", fontSize: "12px" },
          rows: "1",
          placeholder: "输入本句演播台词…",
        }, bt.text || "");
        let btComp = false;
        lineTa.addEventListener("compositionstart", () => { btComp = true; });
        lineTa.addEventListener("compositionend", () => {
          btComp = false;
          bt.text = lineTa.value;
          st.dirtyTimeline = true;
          syncSaveTimelineBtnUI();
        });
        lineTa.addEventListener("input", (e) => {
          bt.text = lineTa.value;
          if (e.isComposing || btComp) return;
          st.dirtyTimeline = true;
          syncSaveTimelineBtnUI();
        });

        const delBeatBtn = beats.length > 1
          ? el("button", {
              type: "button",
              class: "btn btn-sm",
              disabled: busy,
              title: "删除此句台词",
              onClick: () => {
                beats.splice(bIdx, 1);
                st.dirtyTimeline = true;
                paint();
              },
            }, "×")
          : null;

        const beatRow = el("div", { class: "cvd-beat-row" });
        appendSafe(beatRow, spkBtn, emoBtn, lineTa, delBeatBtn);
        beatsCol.appendChild(beatRow);
      });

      const addBeatBtn = el("button", {
        type: "button",
        class: "btn btn-sm",
        disabled: busy,
        onClick: () => {
          beats.push({
            id: `bt_${sIdx + 1}_${beats.length + 1}`,
            speakerRole: "narrator",
            characterId: "",
            characterName: "",
            voiceId: st.videoCfg.narratorVoiceId || "zh_male_dayi_uranus_bigtts",
            emotionTag: "tension",
            text: "",
            speed: st.videoCfg.narratorSpeed || 1.05,
            pauseAfterSec: 0.28,
          });
          st.dirtyTimeline = true;
          paint();
        },
      }, "＋ 新增一句台词");

      sec.appendChild(el("div", { class: "cvd-shot-card" },
        thumbEl,
        el("div", { class: "col", style: { gap: "6px", minWidth: "0" } },
          el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px", flexWrap: "wrap" } },
            el("div", { class: "row", style: { gap: "6px", alignItems: "center" } },
              el("span", { class: "csb-p-badge" }, `P${(shot.slideIndex ?? sIdx) + 1}`),
              shot.durationMs ? el("span", { class: "muted mono", style: { fontSize: "11.5px" } }, `约 ${(shot.durationMs / 1000).toFixed(1)}s`) : null
            ),
            addBeatBtn
          ),
          foleyIn,
          beatsCol
        )
      ));
    });

    return sec;
  }

  function renderCinemaStageColumn() {
    const videoPath = resolveCurrentVideoPath();
    const firstReady = st.readySlides[0]?.image || null;
    const posterPath = firstReady?.path || firstReady?.thumb || "";
    const chTitle = chapterData?.adaptationTitle || chapterData?.title || "本章有声漫";

    const stageFrame = el("div", { class: "cvd-stage-frame" });
    if (videoPath) {
      const videoEl = el("video", {
        controls: true,
        preload: "metadata",
        src: `${localImg(videoPath)}&_t=${encodeURIComponent(String(st.videoStamp))}`,
      });
      stageFrame.appendChild(videoEl);
    } else if (posterPath) {
      stageFrame.appendChild(el("img", {
        src: localImg(posterPath, 720, imgCacheKey(firstReady)),
        alt: chTitle,
      }));
      stageFrame.appendChild(el("div", { class: "cvd-stage-overlay" },
        el("strong", { style: { fontSize: "13px" } }, chTitle),
        el("span", { style: { fontSize: "11px", opacity: "0.86" } },
          `已就绪 ${st.readySlides.length} 张漫画分镜 · 9:16 竖屏高清成片`
        )
      ));
    }

    progressHostEl = el("div", { hidden: true });
    updateProgressBannerDOM();

    const fpsLabel = Number(st.videoCfg.fps) === 30 ? "30fps" : "60fps";
    const renderBtn = el("button", {
      type: "button",
      class: "btn btn-primary",
      style: { width: "100%", justifyContent: "center", height: "38px", fontSize: "13.5px", fontWeight: "700" },
      disabled: st.renderingVideo || st.planningTimeline,
      onClick: () => { void runVideoRender(); },
    }, st.renderingVideo ? "⏳ 正在合成有声漫 MP4…" : `🎬 一键合成 ${fpsLabel} 有声漫 MP4`);

    const metaBar = videoPath
      ? el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px", flexWrap: "wrap" } },
          el("span", { class: "badge badge-ok" },
            st.timeline?.totalDurationMs
              ? `✓ 已成片 · ${(st.timeline.totalDurationMs / 1000).toFixed(1)}s`
              : "✓ 已生成 MP4 成片"
          ),
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => revealWorkPath({ path: videoPath }),
          }, "📂 打开成片目录")
        )
      : el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "6px" } },
          el("span", { class: "muted", style: { fontSize: "11.5px" } }, `1080×1920 · ${fpsLabel} · H.264 MP4`),
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => onGoTab?.("storyboard"),
          }, "← 返回改分镜")
        );

    const card = el("div", { class: "cvd-cinema-card" });
    appendSafe(card,
      el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center" } },
        el("strong", { style: { fontSize: "13px" } }, "🎞 9:16 有声漫放映台"),
        el("span", { class: "badge" }, `${st.readySlides.length} 镜`)
      ),
      stageFrame,
      metaBar,
      progressHostEl,
      renderBtn
    );

    return el("aside", { class: "cvd-right-col" }, card);
  }

  function renderEmptyGuidedState() {
    const otherReady = flatChapters.filter((ch) =>
      ch.key !== chapterData?.key &&
      ((Number(ch.doneImages) || 0) > 0 || Boolean(ch.videoPath) || ch.status === "done")
    );

    const wrap = el("div", { class: "csb-shell" });
    const card = el("div", { class: "csb-guided-card", style: { maxWidth: "560px" } });
    appendSafe(card,
      el("div", { style: { fontSize: "38px" } }, "🎞️"),
      el("strong", { style: { fontSize: "16px" } }, chapterData ? "本章尚未生成漫画分镜图" : "请先选择已完成分镜出图的章节"),
      el("span", { class: "muted", style: { fontSize: "12.5px", lineHeight: "1.6" } },
        chapterData
          ? `《${chapterData.adaptationTitle || chapterData.title || "当前章"}》还没有已出图的漫画画面。请先前往「④ 分镜生图」生成至少 1 张分镜图，再进入多角色配音与视频合成。`
          : "从左侧目录选择一章并完成分镜出图后，即可在此配置多角色配音并一键合成 60fps 有声漫 MP4。"
      ),
      el("button", {
        type: "button",
        class: "btn btn-primary",
        onClick: () => onGoTab?.("storyboard"),
      }, "← 前往 ④ 分镜生图")
    );

    if (otherReady.length > 0) {
      const listBox = el("div", {
        class: "col",
        style: { width: "100%", gap: "6px", marginTop: "10px", paddingTop: "12px", borderTop: "1px solid var(--line, #e6dccd)", textAlign: "left" },
      },
        el("span", { class: "muted", style: { fontSize: "12px", fontWeight: "600" } }, "以下章节已完成出图，点击可直接跳转合成视频：")
      );
      for (const ch of otherReady.slice(0, 8)) {
        listBox.appendChild(el("button", {
          type: "button",
          class: "cs-picker-item",
          onClick: () => onSelectChapter?.(ch.key),
        },
          el("strong", { style: { fontSize: "12.5px", flex: "1", overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" } }, ch.title || ch.key),
          ch.videoPath
            ? el("span", { class: "badge badge-ok" }, "🎞 已成片")
            : el("span", { class: "badge badge-accent" }, `✓ 已出图 ${ch.doneImages || ""}`)
        ));
      }
      card.appendChild(listBox);
    }

    wrap.appendChild(card);
    return wrap;
  }

  function paint() {
    const prevLeftScroll = root.querySelector(".cvd-left-col")?.scrollTop || 0;
    clear(root);

    if (st.loadingInit) {
      root.appendChild(el("div", { class: "csb-shell" },
        el("div", { class: "csb-guided-card" },
          el("div", { style: { fontSize: "30px" } }, "⏳"),
          el("strong", null, "正在加载本章配音阵容与视频合成台…")
        )
      ));
      return;
    }

    if (!chapterData || !st.batchId || st.readySlides.length === 0) {
      root.appendChild(renderEmptyGuidedState());
      return;
    }

    const leftCol = el("div", { class: "cvd-left-col" },
      renderEngineSection(),
      renderVoiceCastingSection(),
      renderCameraAndAtmosphereSection(),
      renderTimelineSection()
    );
    const rightCol = renderCinemaStageColumn();

    root.appendChild(el("div", { class: "cvd-shell" }, leftCol, rightCol));
    if (prevLeftScroll > 0) {
      leftCol.scrollTop = prevLeftScroll;
    }
  }

  async function initLoad() {
    if (!chapterData) {
      st.loadingInit = false;
      paint();
      return;
    }
    try {
      const kitId = st.kit?.id || manifest?.assetKitId || "";
      const [kitRes, envRes, batchInfo] = await Promise.all([
        !st.kit && kitId
          ? api("GET", `/api/asset-kits/${encodeURIComponent(kitId)}`).catch(() => null)
          : Promise.resolve(null),
        api("GET", "/api/canvas/novel/video/config").catch(() => null),
        resolveChapterBatchInfo(chapterData, curFlat),
      ]);
      if (disposed) return;

      if (kitRes?.kit) st.kit = kitRes.kit;
      if (envRes) st.envConfig = { ...st.envConfig, ...envRes };

      if (st.kit) {
        if (st.kit.narratorVoiceId) st.videoCfg.narratorVoiceId = st.kit.narratorVoiceId;
        if (st.kit.narratorVoicePrompt) st.videoCfg.narratorVoicePrompt = st.kit.narratorVoicePrompt;
        if (st.kit.narratorAuditionLine) st.videoCfg.narratorAuditionLine = st.kit.narratorAuditionLine;
        if ((chapterData?.adaptationText || "").trim()) {
          st.prepared = await prepareComicAssets(chapterData, st.kit).catch(() => null);
        }
      }
      if (disposed) return;

      if (batchInfo.batchId) {
        st.batchId = batchInfo.batchId;
        st.topicId = batchInfo.topicId || "";
        const [bDetail, taskRes] = await Promise.all([
          api("GET", `/api/canvas/batch/${encodeURIComponent(st.batchId)}`).catch(() => null),
          api("GET", `/api/canvas/novel/video/tasks?batchId=${encodeURIComponent(st.batchId)}`).catch(() => null),
        ]);
        if (disposed) return;

        if (bDetail?.batch) {
          st.detail = bDetail;
          const items = Array.isArray(bDetail.batch.items) ? bDetail.batch.items : [];
          const target = (st.topicId && items.find((it) => it.id === st.topicId)) || items[0] || null;
          if (target) {
            st.batchItem = target;
            st.topicId = target.id;
            const slides = Array.isArray(target.planSlides) ? target.planSlides : [];
            const ready = [];
            slides.forEach((sl, sIdx) => {
              const im = resolveSlideImageRecord(target, sl, sIdx, bDetail.runs || {}, bDetail.images || {});
              if (im?.status === "done" && (im.path || im.thumb)) {
                ready.push({ slideIndex: sIdx, slide: sl, image: im });
              }
            });
            st.readySlides = ready;
          }
          if (bDetail.batch.videoConfig) {
            st.videoCfg = buildComicVideoConfig({
              ...st.videoCfg,
              ...bDetail.batch.videoConfig,
            });
          }
        }

        if (st.topicId) {
          const tlRes = await api(
            "GET",
            `/api/canvas/novel/video/${encodeURIComponent(st.batchId)}/${encodeURIComponent(st.topicId)}`
          ).catch(() => null);
          if (!disposed && tlRes?.timeline) {
            st.timeline = tlRes.timeline;
            if (tlRes.timeline.config) {
              st.videoCfg = buildComicVideoConfig({
                ...st.videoCfg,
                ...tlRes.timeline.config,
              });
            }
          }
        }

        const runningTasks = Array.isArray(taskRes?.tasks) ? taskRes.tasks : [];
        const hitTask = runningTasks.find((t) => !st.topicId || t.topicId === st.topicId) || runningTasks[0] || null;
        if (hitTask) {
          st.activeTask = hitTask;
          st.renderingVideo = true;
          startTaskPolling();
        }
      }
    } finally {
      if (!disposed) {
        st.loadingInit = false;
        paint();
      }
    }
  }

  const unsubProgress = typeof onEvent === "function"
    ? onEvent("novel_video_progress", (ev) => {
        if (disposed || !st.batchId || ev?.batchId !== st.batchId) return;
        if (st.topicId && ev?.topicId && ev.topicId !== st.topicId) return;
        if (ev?.done) {
          st.activeTask = null;
          updateProgressBannerDOM();
          return;
        }
        st.activeTask = {
          ...(st.activeTask || {}),
          taskId: ev.taskId || st.activeTask?.taskId || "",
          batchId: ev.batchId,
          topicId: ev.topicId || st.topicId,
          pct: typeof ev.pct === "number" ? ev.pct : (st.activeTask?.pct || 10),
          stage: ev.stage || st.activeTask?.stage || "",
        };
        updateProgressBannerDOM();
      })
    : null;

  const unregSave = registerSaveShortcut({
    id: "comic-video-timeline",
    element: root,
    priority: 22,
    when: () => !disposed && Boolean(st.timeline) && !document.querySelector("dialog[open]"),
    onSave: () => {
      if (!st.dirtyTimeline) {
        inkFeedback("配音台本已是最新");
        return;
      }
      return saveScriptTimeline({ silent: false });
    },
  });

  paint();
  void initLoad();

  const dispose = () => {
    disposed = true;
    unregSave();
    if (typeof unsubProgress === "function") {
      try { unsubProgress(); } catch {}
    }
    stopTaskPoll();
    stopActiveAudition();
    if (st.voiceSaveTimer) {
      clearVoiceSaveTimer();
      void persistCastVoicesToKit();
    }
  };
  dispose.setKit = async (nextKit) => {
    if (disposed) return;
    st.kit = nextKit || null;
    if (st.kit && (chapterData?.adaptationText || "").trim()) {
      st.prepared = await prepareComicAssets(chapterData, st.kit).catch(() => null);
    }
    if (!disposed && !st.loadingInit) {
      const activeTag = typeof document !== "undefined" ? document.activeElement?.tagName : "";
      if (activeTag !== "INPUT" && activeTag !== "TEXTAREA") {
        paint();
      }
    }
  };
  return dispose;
}
