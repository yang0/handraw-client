import { api, clear, closeModal, confirmModal, el, inkFeedback, localImg, onEvent, promptModal, pulseAnchor, showModal, toast } from "../api.js";
import { revealWorkPath } from "../lightbox.js";

function appendSafe(parent, ...items) {
  for (const it of items) {
    if (it === null || it === undefined || it === false) continue;
    parent.append(it);
  }
  return parent;
}

const expandedAdvNodeIds = new Set();

// Progressive-disclosure drawer for node cards (#354): keeps cards clean & newcomer-friendly
// upfront while preserving 100% of expert controls 1 click away without full-canvas re-renders.
export function buildNodeAdvancedDrawer(nodeId, titleLabel, summaryText, onToggle, ...children) {
  const key = String(nodeId || "");
  let isOpen = key ? expandedAdvNodeIds.has(key) : false;
  const chevEl = el("span", { class: "pc-node-adv-chev", "aria-hidden": "true" }, isOpen ? "▴" : "▾");
  const sumEl = el("span", { class: "pc-node-adv-summary", title: summaryText || "" }, summaryText || "");
  const bodyEl = el("div", { class: "pc-node-adv-body", hidden: !isOpen });
  appendSafe(bodyEl, ...children);

  const wrapEl = el("div", { class: "pc-node-adv-drawer" + (isOpen ? " is-open" : "") });
  const toggleBtn = el("button", {
    type: "button",
    class: "pc-node-adv-toggle",
    "aria-expanded": isOpen ? "true" : "false",
    onClick: (ev) => {
      ev.stopPropagation();
      isOpen = !isOpen;
      if (key) {
        if (isOpen) expandedAdvNodeIds.add(key);
        else expandedAdvNodeIds.delete(key);
      }
      bodyEl.hidden = !isOpen;
      chevEl.textContent = isOpen ? "▴" : "▾";
      toggleBtn.setAttribute("aria-expanded", isOpen ? "true" : "false");
      wrapEl.classList.toggle("is-open", isOpen);
      if (typeof onToggle === "function") {
        requestAnimationFrame(() => onToggle(isOpen));
      }
    },
  },
    el("span", { class: "pc-node-adv-label" }, titleLabel || "⚙️ 高级定制"),
    sumEl,
    chevEl
  );
  wrapEl.append(toggleBtn, bodyEl);
  return wrapEl;
}

export const QUICK_VOCAL_PRESETS = [
  { label: "沉稳说书男", prompt: "28岁青年男性说书人，低沉磁性男中音，吐字干净沉稳、富有影视叙事张力" },
  { label: "10岁清亮男童", prompt: "十岁质朴农家男童音，尚未变声的清亮稚嫩小男孩嗓音，音调偏高干净、透着倔强与懂事" },
  { label: "清亮少年", prompt: "15岁清朗少年男声，音调明亮干净、带着山村少年的隐忍认真与倔强" },
  { label: "圆滑中年", prompt: "40岁富态中年掌柜，声音洪亮微带笑意，语调热络圆滑、暗藏精明" },
  { label: "沧桑老父", prompt: "45岁沧桑中年父亲，嗓音低沉粗粝、寡言沉重，饱经风霜" },
  { label: "清冷女主", prompt: "24岁清冷青年女声，吐字细腻有韧劲，克制冷静、富有电影独白代入感" },
  { label: "阴鸷老怪", prompt: "55岁深沉老者，嗓音低沉沙哑、威严老练，冷笑间透着城府压迫感" },
];

export function getActiveCharacterLook(ch) {
  const looks = Array.isArray(ch?.looks) ? ch.looks : [];
  if (!looks.length) return null;
  const want = String(ch?.activeLookId || "").trim();
  if (want) {
    const hit = looks.find((lk) => lk.id === want || lk.label === want);
    if (hit) return hit;
  }
  return looks[0];
}

export function getEffectiveCharacterVoice(ch) {
  const activeLook = getActiveCharacterLook(ch);
  const lkPrompt = String(activeLook?.voicePrompt || "").trim();
  const lkVoiceId = String(activeLook?.voiceId || "").trim();
  const lkLine = String(activeLook?.auditionLine || "").trim();
  if (lkPrompt || lkVoiceId) {
    return {
      voicePrompt: lkPrompt,
      voiceId: lkVoiceId || String(ch?.voiceId || "").trim(),
      auditionLine: lkLine || String(ch?.auditionLine || "").trim(),
      isLookOverride: true,
      activeLook,
    };
  }
  return {
    voicePrompt: String(ch?.voicePrompt || "").trim(),
    voiceId: String(ch?.voiceId || "").trim(),
    auditionLine: String(ch?.auditionLine || "").trim(),
    isLookOverride: false,
    activeLook,
  };
}

export function isCharacterVoiceConfigured(ch) {
  const eff = getEffectiveCharacterVoice(ch);
  return Boolean(eff.voicePrompt || eff.voiceId);
}

export const NOVEL_VIDEO_VOICES = [
  {
    id: "zh_male_dayi_uranus_bigtts",
    name: "大壹 2.0（默认旁白）",
    category: "narrator",
    desc: "沉稳冷峻、极具穿透力与悬念张力的王牌说书男声",
    sampleText: "大雪封宫的第三夜……所有人都以为，他是来赐死我的。",
  },
  {
    id: "zh_female_vv_uranus_bigtts",
    name: "Vivi · 女旁白",
    category: "narrator",
    desc: "清冷克制、电影独白感强的叙事女声，适合女主第一人称视角",
    sampleText: "三年前我亲手折断他的青玉簪——如今，他成了权倾朝野的掌印。",
  },
  {
    id: "zh_male_m191_uranus_bigtts",
    name: "云舟 · 青年男声",
    category: "male",
    desc: "低沉压迫感青年男声，适合冷面男主、摄政王、高冷剑修",
    sampleText: "娘娘可知……满朝文武，联名请斩你全族？！",
  },
  {
    id: "zh_male_shaonianzixin_uranus_bigtts",
    name: "少年梓辛 · 少年音",
    category: "male",
    desc: "干净利落的少年青年音，适合成长型男主、少年侠客",
    sampleText: "这一局还没到终盘——谁输谁赢，现在下定论太早了！",
  },
  {
    id: "zh_female_xiaohe_uranus_bigtts",
    name: "小何 · 青年女声",
    category: "female",
    desc: "咬字细腻有韧劲的青年女声，适合清醒大女主、古风女角",
    sampleText: "这半截青玉断簪我留了三年……你若不信，便烧了它。",
  },
  {
    id: "zh_female_kefunvsheng_uranus_bigtts",
    name: "暖阳 · 温柔女声",
    category: "female",
    desc: "温润细腻、情绪感染力强，适合白月光、虐心独白或温婉配角",
    sampleText: "风雪这么大……你手上的伤，怎么还在流血？",
  },
  {
    id: "zh_male_liufei_uranus_bigtts",
    name: "刘飞 · 男声",
    category: "character",
    desc: "厚重威严中老年/反派低音，适合掌门、老怪、帝王或幕后反派",
    sampleText: "呵……区区蝼蚁，也敢在本座面前妄谈天命？！",
  },
  {
    id: "zh_female_shuangkuaisisi_uranus_bigtts",
    name: "爽快思思 · 女声",
    category: "female",
    desc: "清脆鲜活少女音，适合师妹、侍女、古灵精怪配角",
    sampleText: "不好啦！殿外朱雀长廊——有三千铁骑破门杀进来了！",
  },
];

const AUDIO_ENGINE_OPTIONS = [
  ["auto", "🎭 智能优选（优先火山方舟 Seed-Audio-1.5 全景广播剧 + 动作拟音）"],
  ["seed_audio_1_5", "🎬 火山方舟 Seed-Audio-1.5（全景多角色 + 真实拟音 + 配乐）"],
  ["seed_tts_2_0", "🎙️ 豆包语音 Seed-TTS-2.0（指定角色音色库逐句拼接）"],
];

const PRESENTATION_MODE_OPTIONS = [
  ["webtoon_cinema", "长卷滚动 · 2.5D 景深"],
  ["page_spotlight", "整页展示 · 漫书翻页"],
];

const TRANSITION_PRESET_OPTIONS = [
  ["scroll_glide", "📜 条漫丝滑长卷上推"],
  ["page_curl", "📖 漫书立体阴影翻页"],
  ["comic_slash", "⚔️ 漫画斜切刀光转场"],
  ["ink_dissolve", "🖋️ 水墨晕染叠化"],
  ["flash_cut", "⚡ 高潮重音胶片闪切"],
];

const BGM_MOOD_OPTIONS = [
  ["auto", "AI 随剧情配乐"],
  ["palace_suspense", "🏮 古风悬疑（古琴低音弦与空灵泛音）"],
  ["epic_tension", "⚔️ 燃战对峙（脉冲张力弦垫）"],
  ["warm_melancholy", "🍂 质朴叙事（竹笛温润泛音留白）"],
  ["mystery_night", "🌙 诡谲暗夜（深潜悬念低频）"],
  ["none", "🔇 不叠加背景配乐"],
];

const ATMOSPHERE_OPTIONS = [
  ["auto", "✨ 按场景自动（雪/雨/火星/烛火/微尘）"],
  ["snow", "❄️ 寒夜飘雪"],
  ["rain", "🌧️ 疾风细雨"],
  ["embers", "🔥 炭火余烬"],
  ["candle", "🕯️ 孤烛暖影"],
  ["dust", "✨ 浮光微尘"],
  ["none", "🚫 无粒子叠加"],
];

const SUBTITLE_STYLE_OPTIONS = [
  ["none", "🚫 不烧录字幕（推荐 · 完整展示原漫旁白与气泡）"],
  ["cinema_safe", "🎬 底部安全区字幕 + 角色朱砂名签"],
  ["minimal", "📝 极简纯净字幕"],
];

let sharedAuditionAudio = null;
let cachedVideoEnv = null;
let envFetchPromise = null;

async function ensureVideoEnvConfig(force = false) {
  if (cachedVideoEnv && !force) return cachedVideoEnv;
  if (envFetchPromise && !force) return envFetchPromise;
  envFetchPromise = api("GET", "/api/canvas/novel/video/config")
    .then((res) => {
      cachedVideoEnv = res || { volcConfigured: false, voices: NOVEL_VIDEO_VOICES };
      return cachedVideoEnv;
    })
    .catch(() => ({ volcConfigured: false, voices: NOVEL_VIDEO_VOICES }))
    .finally(() => {
      envFetchPromise = null;
    });
  return envFetchPromise;
}

function canonicalTransitionJS(preset, presentationMode = "webtoon_cinema", shotIdx = 0) {
  const p = String(preset || "").trim().toLowerCase();
  if (["scroll_glide", "page_curl", "comic_slash", "ink_dissolve", "flash_cut"].includes(p)) {
    if (presentationMode === "page_spotlight" && p === "scroll_glide") {
      return shotIdx % 2 === 1 ? "page_curl" : "ink_dissolve";
    }
    return p;
  }
  if (p === "impact_hit" || p === "crash_push") return shotIdx === 0 ? "ink_dissolve" : "comic_slash";
  if (shotIdx === 0) return "ink_dissolve";
  if (shotIdx === 1) return "page_curl";
  return presentationMode === "page_spotlight" ? (shotIdx % 2 === 1 ? "page_curl" : "ink_dissolve") : "scroll_glide";
}

export function normalizeNovelVideoNode(n) {
  let narr = String(n?.narratorVoiceId || "zh_male_dayi_uranus_bigtts").trim() || "zh_male_dayi_uranus_bigtts";
  if (narr === "zh_male_dayi_saturn_bigt") narr = "zh_male_dayi_uranus_bigtts";
  const spd = Number(n?.narratorSpeed);
  return {
    ...n,
    type: "novel_video",
    title: n?.title === "4. 配音与成片" ? "4. 漫剧视频合成" : (n?.title || "5. 漫剧视频合成"),
    audioEngine: AUDIO_ENGINE_OPTIONS.some(([k]) => k === n?.audioEngine) ? n.audioEngine : "auto",
    presentationMode: PRESENTATION_MODE_OPTIONS.some(([k]) => k === n?.presentationMode) ? n.presentationMode : "webtoon_cinema",
    narratorVoiceId: narr,
    narratorVoicePrompt: String(n?.narratorVoicePrompt || ""),
    narratorAuditionLine: String(n?.narratorAuditionLine || ""),
    narratorSpeed: Number.isFinite(spd) && spd >= 0.7 && spd <= 1.4 ? spd : 1.08,
    dialogueEnabled: n?.dialogueEnabled !== false,
    bgmMood: BGM_MOOD_OPTIONS.some(([k]) => k === n?.bgmMood) ? n.bgmMood : "auto",
    bgmPrompt: String(n?.bgmPrompt || ""),
    bgmVolume: Number.isFinite(Number(n?.bgmVolume)) ? Math.max(0, Math.min(1, Number(n.bgmVolume))) : 0.24,
    sfxEnabled: n?.sfxEnabled !== false,
    atmosphereMode: ATMOSPHERE_OPTIONS.some(([k]) => k === n?.atmosphereMode) ? n.atmosphereMode : "auto",
    subtitleStyle: SUBTITLE_STYLE_OPTIONS.some(([k]) => k === n?.subtitleStyle) ? n.subtitleStyle : "none",
    scriptModelRef: String(n?.scriptModelRef || ""),
    autoRenderOnBatch: n?.autoRenderOnBatch !== false,
    selectedTopicId: String(n?.selectedTopicId || ""),
  };
}

export function extractVideoConfigFromNode(vNode) {
  const clean = normalizeNovelVideoNode(vNode || {});
  return {
    audioEngine: clean.audioEngine || "auto",
    presentationMode: clean.presentationMode || "webtoon_cinema",
    spotlightMode: "auto",
    narratorVoiceId: clean.narratorVoiceId,
    narratorVoicePrompt: clean.narratorVoicePrompt || "",
    narratorAuditionLine: clean.narratorAuditionLine || "",
    narratorSpeed: clean.narratorSpeed,
    dialogueEnabled: clean.dialogueEnabled !== false,
    bgmMood: clean.bgmMood || "auto",
    bgmPrompt: clean.bgmPrompt || "",
    bgmVolume: clean.bgmVolume ?? 0.24,
    sfxEnabled: clean.sfxEnabled !== false,
    atmosphereMode: clean.atmosphereMode || "auto",
    subtitleStyle: clean.subtitleStyle || "none",
    scriptModelRef: clean.scriptModelRef || "",
    fps: 60,
    width: 1080,
    height: 1920,
  };
}

export async function aiDesignNovelVoices({
  target = "all",
  characterId = "",
  bible = null,
  sampleText = "",
  modelRef = "",
  currentNarratorVoiceId = "",
  currentNarratorVoicePrompt = "",
} = {}) {
  return await api("POST", "/api/canvas/novel/video/design-voices", {
    target,
    characterId,
    bible,
    sampleText: String(sampleText || "").slice(0, 1200),
    modelRef,
    currentNarratorVoiceId,
    currentNarratorVoicePrompt,
  });
}

export async function playVoiceAudition(voiceId, sampleText = "", btnEl = null, opts = {}) {
  const env = await ensureVideoEnvConfig();
  if (!env?.volcConfigured && !env?.arkConfigured && !env?.ttsConfigured) {
    openVolcApiKeyModal({
      onSaved: () => {
        void playVoiceAudition(voiceId, sampleText, btnEl, opts);
      },
    });
    return;
  }
  const origLabel = btnEl ? btnEl.textContent : "";
  if (btnEl) {
    btnEl.disabled = true;
    btnEl.textContent = "⏳…";
  }
  try {
    const res = await api("POST", "/api/canvas/novel/video/audition", {
      voiceId: voiceId || "zh_male_dayi_uranus_bigtts",
      voicePrompt: String(opts?.voicePrompt || "").trim(),
      role: String(opts?.role || "narrator"),
      characterName: String(opts?.characterName || "").trim(),
      audioEngine: String(opts?.audioEngine || "auto"),
      text: sampleText || "",
      speed: Number(opts?.speed || 1.05),
    });
    if (res?.audioPath) {
      if (sharedAuditionAudio) {
        try { sharedAuditionAudio.pause(); } catch {}
      }
      sharedAuditionAudio = new Audio(localImg(res.audioPath) + `&_t=${Date.now()}`);
      await sharedAuditionAudio.play();
      const engTag = res.engine === "seed_audio_1_5" ? "Seed-Audio-1.5 专属声线" : "Seed-TTS-2.0";
      pulseAnchor();
    }
  } catch (err) {
    toast(err?.message || "试听失败，请检查火山方舟或豆包语音 API Key");
  } finally {
    if (btnEl) {
      btnEl.disabled = false;
      btnEl.textContent = origLabel || "🔊 试听";
    }
  }
}

const VOLC_ARK_APIKEY_URL = "https://console.volcengine.com/ark/region:ark+cn-beijing/apiKey";
const VOLC_ARK_DOCS_URL = "https://docs.volcengine.com/docs/ark/seed-audio-1-5?lang=zh";
const VOLC_SPEECH_CONSOLE_URL = "https://console.volcengine.com/speech";
const VOLC_SPEECH_DOCS_URL = "https://www.volcengine.com/docs/6561";

function openExternalURL(url) {
  if (!url) return;
  api("POST", "/api/open", { url }).catch(() => window.open(url, "_blank", "noopener"));
}

function makeExternalGuideLink(label, url, title = "") {
  return el("a", {
    href: url,
    target: "_blank",
    rel: "noopener noreferrer",
    class: "pc-link-btn",
    style: { fontSize: "11.5px", textDecoration: "none", whiteSpace: "nowrap" },
    title: title || url,
    onClick: (ev) => {
      ev.preventDefault();
      openExternalURL(url);
    },
  }, label);
}

export function openVolcApiKeyModal({ onSaved = null } = {}) {
  const arkIn = el("input", {
    type: "password",
    class: "input mono",
    placeholder: "粘贴火山方舟 ARK_API_KEY（驱动 Doubao-Seed-Audio-1.5 全景广播剧+拟音+配乐）…",
    style: { width: "100%" },
  });
  const ttsIn = el("input", {
    type: "password",
    class: "input mono",
    placeholder: "可选：粘贴豆包语音 Seed-TTS 2.0 的 X-Api-Key（指定单音色试听/备用）…",
    style: { width: "100%" },
  });
  const statusEl = el("div", { class: "muted", style: { fontSize: "12px", lineHeight: "1.55" } },
    "密钥加密存储在系统安全凭据库中，绝不明文落盘。优先推荐使用火山方舟 ARK_API_KEY 调用 Doubao-Seed-Audio-1.5 一次性合成「多角色表演 + 场景动作拟音 + 电影配乐 + 字级时间轴」。"
  );
  const guideBox = el("div", {
    class: "col",
    style: {
      gap: "4px",
      padding: "9px 11px",
      borderRadius: "8px",
      background: "var(--paper)",
      border: "1px solid var(--line)",
      fontSize: "11.5px",
      lineHeight: "1.55",
    },
  },
    el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px", flexWrap: "wrap" } },
      el("strong", { style: { fontSize: "12px" } }, "📖 3 步快速开通火山方舟 API Key（推荐）"),
      el("div", { class: "row", style: { gap: "10px", alignItems: "center" } },
        makeExternalGuideLink("↗ 注册/获取 API Key", VOLC_ARK_APIKEY_URL, "打开火山方舟控制台 API Key 管理页"),
        makeExternalGuideLink("📚 Seed-Audio-1.5 开通文档", VOLC_ARK_DOCS_URL, "查看 Seed-Audio-1.5 官方开通与接入文档")
      )
    ),
    el("div", { class: "muted" }, "1. 点右上「注册/获取 API Key」登录火山方舟控制台（首次使用先完成实名认证）；"),
    el("div", { class: "muted" }, "2. 在左侧「开通管理 / 模型广场」开通音频大模型 Doubao-Seed-Audio-1.5（全景广播剧 + 拟音 + 配乐）；"),
    el("div", { class: "muted" }, "3. 在左侧「API Key 管理」点击「创建 API Key」，复制密钥粘贴到下方输入框并保存即可。"),
    el("div", { style: { color: "var(--accent)", fontWeight: "600" } }, "费用提示：配音合成约 1 元/分钟，试听和正式合成都可能产生费用。")
  );
  const saveBtn = el("button", { type: "button", class: "btn btn-primary" }, "保存配置");
  const testBtn = el("button", { type: "button", class: "btn" }, "🔊 试听大壹 2.0");
  const clearBtn = el("button", { type: "button", class: "btn" }, "清除已存密钥");

  void ensureVideoEnvConfig(true).then((env) => {
    const parts = [];
    if (env?.arkConfigured) parts.push(`✓ 火山方舟 Seed-Audio-1.5 已就绪 (${env.arkSource})`);
    if (env?.ttsConfigured) parts.push(`✓ 豆包语音 Seed-TTS-2.0 已就绪 (${env.ttsSource})`);
    if (parts.length) {
      statusEl.textContent = parts.join(" ｜ ");
      statusEl.style.color = "var(--accent)";
    }
  });

  saveBtn.addEventListener("click", async () => {
    const arkVal = arkIn.value.trim();
    const ttsVal = ttsIn.value.trim();
    if (!arkVal && !ttsVal) {
      toast("请填入火山方舟 API Key 或豆包语音 API Key");
      return;
    }
    saveBtn.disabled = true;
    try {
      await api("POST", "/api/canvas/novel/video/secret", {
        arkApiKey: arkVal,
        apiKey: ttsVal,
      });
      await ensureVideoEnvConfig(true);
      closeModal();
      inkFeedback("已保存密钥", { tone: "seal" });
      if (typeof onSaved === "function") onSaved();
    } catch (e) {
      toast(e?.message || "保存密钥失败");
    } finally {
      saveBtn.disabled = false;
    }
  });

  testBtn.addEventListener("click", async () => {
    const ttsVal = ttsIn.value.trim();
    const arkVal = arkIn.value.trim();
    if (ttsVal || arkVal) {
      try {
        await api("POST", "/api/canvas/novel/video/secret", { arkApiKey: arkVal, apiKey: ttsVal });
        await ensureVideoEnvConfig(true);
      } catch (e) {
        toast(e?.message || "保存密钥失败");
        return;
      }
    }
    await playVoiceAudition("zh_male_dayi_uranus_bigtts", "", testBtn);
  });

  clearBtn.addEventListener("click", async () => {
    try {
      await api("POST", "/api/canvas/novel/video/secret", { clear: true });
      await ensureVideoEnvConfig(true);
      inkFeedback("已清除密钥", { tone: "muted", icon: "none" });
      if (typeof onSaved === "function") onSaved();
      closeModal();
    } catch (e) {
      toast(e?.message || "清除失败");
    }
  });

  const body = el("div", { class: "col", style: { gap: "10px", minWidth: "min(520px, 90vw)" } },
    statusEl,
    guideBox,
    el("div", { class: "pc-xhs-field" },
      el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px", flexWrap: "wrap" } },
        el("span", null, "🎬 火山方舟 API Key (ARK_API_KEY · 推荐)"),
        makeExternalGuideLink("↗ 前往火山方舟创建 Key", VOLC_ARK_APIKEY_URL, "打开火山方舟 API Key 管理页面")
      ),
      arkIn
    ),
    el("div", { class: "pc-xhs-field" },
      el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px", flexWrap: "wrap" } },
        el("span", null, "🎙️ 豆包语音 Seed-TTS 2.0 API Key (VOLC_API_KEY · 可选)"),
        el("div", { class: "row", style: { gap: "8px", alignItems: "center" } },
          makeExternalGuideLink("↗ 豆包语音控制台", VOLC_SPEECH_CONSOLE_URL, "打开火山引擎豆包语音控制台"),
          makeExternalGuideLink("📖 语音接入文档", VOLC_SPEECH_DOCS_URL, "查看豆包语音合成官方文档")
        )
      ),
      ttsIn
    )
  );
  showModal("配置火山引擎音频与广播剧合成", body, [
    clearBtn,
    testBtn,
    el("button", { type: "button", class: "btn", onClick: closeModal }, "关闭"),
    saveBtn,
  ]);
  requestAnimationFrame(() => arkIn.focus());
}

export function buildCharacterVoicePickerRow(charItem, onChange, ctxOpts = {}) {
  const looks = Array.isArray(charItem?.looks) ? charItem.looks : [];
  const activeLook = getActiveCharacterLook(charItem);
  const showLookSwitch = Boolean(
    activeLook && (
      looks.length > 1
      || (activeLook.label && activeLook.label !== "默认常态")
      || String(activeLook.voicePrompt || "").trim()
      || String(activeLook.voiceId || "").trim()
    )
  );
  let useLookOverride = Boolean(
    activeLook && (
      String(activeLook.voicePrompt || "").trim()
      || String(activeLook.voiceId || "").trim()
      || activeLook._useDedicatedVoice
    )
  );

  const getTargetStore = () => (useLookOverride && activeLook ? activeLook : charItem);
  const curVoice = () => String(getTargetStore()?.voiceId || "").trim();

  const statusPill = el("span", {
    class: "badge",
    style: { fontSize: "10.5px", padding: "1px 6px" },
  });

  const sel = el("select", {
    class: "select select-sm",
    style: { flex: "1", minWidth: "135px", fontSize: "11px", padding: "2px 6px" },
    title: "仅当切换至豆包 Seed-TTS-2.0 备用引擎时使用；默认 Seed-Audio-1.5 直接按上方自然语言描述塑造无限种声线",
  });

  const promptIn = el("input", {
    type: "text",
    class: "input",
    style: { width: "100%", fontSize: "11.5px", padding: "5px 8px" },
  });

  const lookModeBar = showLookSwitch ? el("div", {
    class: "row",
    style: {
      justifyContent: "space-between",
      alignItems: "center",
      gap: "6px",
      padding: "3px 7px",
      borderRadius: "6px",
      background: "color-mix(in srgb, var(--accent) 6%, var(--surface, #fff))",
      border: "1px dashed color-mix(in srgb, var(--accent) 26%, var(--line))",
      fontSize: "11px",
    },
  }) : null;

  let aiBtn = null;

  const refreshControls = () => {
    const store = getTargetStore();
    const ok = isCharacterVoiceConfigured(charItem);
    statusPill.className = ok ? "badge badge-ok" : "badge";
    statusPill.textContent = ok
      ? (useLookOverride ? "✓ 本造型独立声线" : "✓ 主声线已设")
      : "○ 待配声线";

    promptIn.value = store?.voicePrompt || "";
    promptIn.placeholder = useLookOverride && activeLook
      ? `专属于「${activeLook.label}」时期的声线描述（如：16岁沉稳清朗少年男声，褪去稚气）…`
      : "角色通用主声线描述（所有未单独配声的造型默认共用此声音）…";

    const v = curVoice();
    const isCustom = Boolean(v && !NOVEL_VIDEO_VOICES.some((x) => x.id === v));
    clear(sel);
    sel.append(
      el("option", { value: "", selected: !v }, "🤖 自动映射（Seed-Audio-1.5 优先按上方描述塑造）"),
      ...NOVEL_VIDEO_VOICES.map((vp) => el("option", { value: vp.id, selected: v === vp.id }, `🎙️ ${vp.name}`)),
      el("option", { value: "__custom__", selected: isCustom }, isCustom ? `自定义音色：${v}` : "✏️ 输入自定义火山 Speaker ID…")
    );

    if (aiBtn) {
      const storeHasVoice = Boolean(String(store?.voicePrompt || "").trim() || String(store?.voiceId || "").trim());
      aiBtn.textContent = storeHasVoice ? "↻ AI 重设" : "✨ AI 设计";
    }

    if (lookModeBar && activeLook) {
      clear(lookModeBar);
      if (useLookOverride) {
        lookModeBar.append(
          el("span", { style: { color: "var(--accent)", fontWeight: "600" } },
            `🎭 当前造型「${activeLook.label}」：使用专属独立声线`
          ),
          el("button", {
            type: "button",
            class: "pc-link-btn",
            style: { fontSize: "11px" },
            title: "清除本造型的独立声线，改回与其他造型共用角色主声线",
            onClick: (ev) => {
              ev.stopPropagation();
              activeLook.voicePrompt = "";
              activeLook.voiceId = "";
              activeLook.auditionLine = "";
              activeLook._useDedicatedVoice = false;
              useLookOverride = false;
              refreshControls();
              if (typeof onChange === "function") onChange();
            },
          }, "↩ 改回共用主声线")
        );
      } else {
        const mainSet = Boolean(String(charItem?.voicePrompt || "").trim() || String(charItem?.voiceId || "").trim());
        lookModeBar.append(
          el("span", { class: "muted" },
            `🔗 当前造型「${activeLook.label}」：默认共用角色主声线${mainSet ? " ✓" : ""}`
          ),
          el("button", {
            type: "button",
            class: "pc-link-btn",
            style: { fontSize: "11px" },
            title: "适合跨年龄段成长（如十岁男童→十六岁少年→青年修士）或变身伪装，为此造型单独设定声音",
            onClick: (ev) => {
              ev.stopPropagation();
              activeLook._useDedicatedVoice = true;
              useLookOverride = true;
              refreshControls();
              promptIn.focus();
            },
          }, "🎭 为此造型单独配声")
        );
      }
    }
  };

  sel.addEventListener("change", async () => {
    const store = getTargetStore();
    if (sel.value === "__custom__") {
      const entered = await promptModal({
        title: "自定义语音音色",
        message: "请输入火山引擎 Seed-TTS 2.0 音色 Speaker ID：",
        placeholder: "如 zh_male_dayi_uranus_bigtts",
        defaultValue: curVoice() || "",
        confirmText: "应用音色",
      });
      if (entered && entered.trim()) {
        store.voiceId = entered.trim();
      }
      refreshControls();
      if (typeof onChange === "function") onChange();
      return;
    }
    store.voiceId = sel.value;
    refreshControls();
    if (typeof onChange === "function") onChange();
  });

  promptIn.addEventListener("input", () => {
    const store = getTargetStore();
    store.voicePrompt = promptIn.value;
    const ok = isCharacterVoiceConfigured(charItem);
    statusPill.className = ok ? "badge badge-ok" : "badge";
    statusPill.textContent = ok ? (useLookOverride ? "✓ 本造型独立声线" : "✓ 主声线已设") : "○ 待配声线";
  });
  promptIn.addEventListener("change", () => {
    const store = getTargetStore();
    store.voicePrompt = promptIn.value.trim();
    refreshControls();
    if (typeof onChange === "function") onChange();
  });

  aiBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    style: { padding: "2px 8px", fontSize: "11px", flexShrink: "0", color: "var(--accent)" },
    title: "由 AI 导演根据该人物（或当前激活时期造型）的年龄、身份与性格设计专属声线描述",
    onClick: async (ev) => {
      ev.stopPropagation();
      aiBtn.disabled = true;
      aiBtn.textContent = "⏳ 设计中…";
      try {
        const rawBible = typeof ctxOpts?.getBible === "function"
          ? ctxOpts.getBible()
          : (ctxOpts?.bible || { characters: [charItem] });
        // When designing a dedicated look voice, pass that look's period/appearance so AI tailors age & timbre accurately!
        const biblePayload = JSON.parse(JSON.stringify(rawBible));
        if (useLookOverride && activeLook && Array.isArray(biblePayload.characters)) {
          const targetCh = biblePayload.characters.find((c) => c.id === charItem.id || c.name === charItem.name);
          if (targetCh) {
            targetCh.appearance = [activeLook.label, activeLook.periodTag, activeLook.appearance].filter(Boolean).join(" · ");
          }
        }
        const sampleText = typeof ctxOpts?.getSampleText === "function" ? ctxOpts.getSampleText() : (ctxOpts?.sampleText || "");
        const res = await aiDesignNovelVoices({
          target: "character",
          characterId: charItem.id || "",
          bible: biblePayload,
          sampleText,
        });
        const hit = (res?.characters || []).find((c) => c.id === charItem.id || c.name === charItem.name) || res?.characters?.[0];
        if (hit) {
          const store = getTargetStore();
          if (hit.voiceId) store.voiceId = hit.voiceId;
          if (hit.voicePrompt) store.voicePrompt = hit.voicePrompt;
          if (hit.auditionLine) store.auditionLine = hit.auditionLine;
          refreshControls();
          if (typeof onChange === "function") onChange();
          toast(useLookOverride && activeLook
            ? `✨ 已为「${charItem.name} · ${activeLook.label}」设计专属声线`
            : `✨ 已为「${charItem.name || "角色"}」设计主声线：${hit.reason || hit.voicePrompt.slice(0, 22)}`);
        }
      } catch (e) {
        toast(e?.message || "AI 设计角色声线失败");
      } finally {
        aiBtn.disabled = false;
        refreshControls();
      }
    },
  }, "✨ AI 设计");

  const audBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    style: { padding: "2px 7px", fontSize: "11px", flexShrink: "0" },
    title: "实时干声试听当前生效声线（火山方舟 Seed-Audio-1.5 直出）",
    onClick: (ev) => {
      ev.stopPropagation();
      const eff = getEffectiveCharacterVoice(charItem);
      const targetVoice = eff.voiceId || (String(charItem.roleTag || "").includes("女") ? "zh_female_xiaohe_uranus_bigtts" : "zh_male_m191_uranus_bigtts");
      const line = eff.auditionLine
        || (charItem.name ? `我是${charItem.name}，这件事既然交给我，就绝不会半途而废。` : "这一局，才刚刚开始。");
      void playVoiceAudition(targetVoice, line, audBtn, {
        voicePrompt: eff.voicePrompt || "",
        role: "character",
        characterName: charItem.name || "角色",
      });
    },
  }, "🔊 试听");

  const presetChipsRow = el("div", { class: "row", style: { gap: "4px", flexWrap: "wrap", alignItems: "center" } },
    el("span", { class: "muted", style: { fontSize: "10.5px" } }, "快捷质感："),
    ...QUICK_VOCAL_PRESETS.map((pr) => el("button", {
      type: "button",
      class: "pc-xhs-mini-link",
      style: { fontSize: "10.5px", padding: "1px 6px" },
      title: pr.prompt,
      onClick: (ev) => {
        ev.stopPropagation();
        const store = getTargetStore();
        store.voicePrompt = pr.prompt;
        refreshControls();
        if (typeof onChange === "function") onChange();
      },
    }, pr.label))
  );

  refreshControls();

  return el("div", {
    class: "col",
    style: { gap: "5px", width: "100%", padding: "7px 9px", borderRadius: "8px", background: "var(--paper)", border: "1px solid var(--line)" },
  },
    el("div", { class: "row", style: { gap: "6px", alignItems: "center", justifyContent: "space-between", flexWrap: "wrap" } },
      el("div", { class: "row", style: { gap: "5px", alignItems: "center" } },
        el("span", { style: { fontSize: "11.5px", fontWeight: "600" } }, "🎭 声线人设（自然语言不限音色）"),
        statusPill
      ),
      el("div", { class: "row", style: { gap: "4px", alignItems: "center" } }, aiBtn, audBtn)
    ),
    lookModeBar,
    promptIn,
    presetChipsRow,
    el("div", { class: "row", style: { gap: "5px", alignItems: "center", width: "100%" } },
      el("span", { class: "muted", style: { fontSize: "10.5px", flexShrink: "0" } }, "备用单音色库(TTS2.0)："),
      sel
    )
  );
}

// Reusable Narrator Voice Casting widget embedded in Node 3 (设定圣经) & synced with Node 5 (#349).
// Supports either independent custom narrator voice OR binding directly to a character's voice (e.g. 第一人称韩立)!
export function buildBibleNarratorVoiceBox(bibleNode, onChange, { compact = false, getSampleText = null, syncVideoNode = null } = {}) {
  if (!bibleNode) return null;
  const chars = Array.isArray(bibleNode.characters) ? bibleNode.characters : [];
  const mode = bibleNode.narratorMode === "character" ? "character" : "custom";
  const boundChar = mode === "character"
    ? (chars.find((c) => c.id === bibleNode.narratorCharacterId || (c.name && c.name === bibleNode.narratorCharacterId)) || null)
    : null;
  const hasNarrVoice = mode === "character"
    ? Boolean(boundChar && isCharacterVoiceConfigured(boundChar))
    : Boolean(String(bibleNode.narratorVoicePrompt || "").trim() || String(bibleNode.narratorVoiceId || "").trim());

  const mirrorToVideo = () => {
    if (typeof syncVideoNode === "function") syncVideoNode();
  };

  const sourceSel = el("select", {
    class: "select select-sm",
    style: { flex: "1", minWidth: "145px", fontSize: "11.5px" },
    title: "旁白既可以独立设计声线，也可以直接复用主角等角色的声线（第一人称小说强推选主角）",
  },
    el("option", { value: "custom", selected: mode !== "character" }, "🎙️ 独立设定旁白声线"),
    ...chars.filter((c) => c.name).map((c) => el("option", {
      value: `char:${c.id}`,
      selected: mode === "character" && (bibleNode.narratorCharacterId === c.id || bibleNode.narratorCharacterId === c.name),
    }, `👤 直接使用「${c.name}」的声音${c.roleTag ? ` (${c.roleTag})` : ""}${isCharacterVoiceConfigured(c) ? " ✓" : ""}`))
  );

  sourceSel.addEventListener("change", () => {
    const v = sourceSel.value;
    if (v.startsWith("char:")) {
      bibleNode.narratorMode = "character";
      bibleNode.narratorCharacterId = v.slice(5);
    } else {
      bibleNode.narratorMode = "custom";
      bibleNode.narratorCharacterId = "";
    }
    mirrorToVideo();
    if (typeof onChange === "function") onChange(true);
  });

  const audBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    style: { padding: "2px 7px", fontSize: "11px", flexShrink: "0" },
    title: "实时试听当前旁白声线",
    onClick: () => {
      const sampleText = typeof getSampleText === "function" ? getSampleText() : "";
      const fallbackExcerpt = String(sampleText || "").split(/[。\n！？]/).find((x) => x.trim().length >= 8) || "";
      if (bibleNode.narratorMode === "character" && boundChar) {
        const eff = getEffectiveCharacterVoice(boundChar);
        const line = eff.auditionLine
          || (fallbackExcerpt ? `${fallbackExcerpt.trim().slice(0, 34)}。` : `我是${boundChar.name}，那一天发生的事，改变了我的一生。`);
        void playVoiceAudition(eff.voiceId || "zh_male_dayi_uranus_bigtts", line, audBtn, {
          voicePrompt: eff.voicePrompt || "",
          role: "character",
          characterName: boundChar.name,
        });
        return;
      }
      const line = String(bibleNode.narratorAuditionLine || "").trim()
        || (fallbackExcerpt ? `${fallbackExcerpt.trim().slice(0, 34)}。` : "那一天风雪漫天，谁也没想到故事才刚刚开始。");
      void playVoiceAudition(bibleNode.narratorVoiceId || "zh_male_dayi_uranus_bigtts", line, audBtn, {
        voicePrompt: bibleNode.narratorVoicePrompt || "",
        role: "narrator",
      });
    },
  }, "🔊 试听");

  const aiBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    style: { padding: "2px 7px", fontSize: "11px", flexShrink: "0", color: "var(--accent)" },
    title: boundChar ? `让 AI 为兼任旁白的角色「${boundChar.name}」设计声线` : "让 AI 导演根据小说题材与视角设计独立旁白声线",
    onClick: async () => {
      const orig = aiBtn.textContent;
      aiBtn.disabled = true;
      aiBtn.textContent = "⏳…";
      try {
        const sampleText = typeof getSampleText === "function" ? getSampleText() : "";
        const biblePayload = {
          title: bibleNode.novelTitle || "",
          genre: bibleNode.genre || "",
          eraSpec: bibleNode.eraSpec || "",
          worldSummary: bibleNode.worldSummary || "",
          narrativePov: bibleNode.narrativePov || "first_person",
          characters: bibleNode.characters || [],
        };
        if (bibleNode.narratorMode === "character" && boundChar) {
          const res = await aiDesignNovelVoices({
            target: "character",
            characterId: boundChar.id,
            bible: biblePayload,
            sampleText,
          });
          const hit = (res?.characters || []).find((c) => c.id === boundChar.id || c.name === boundChar.name) || res?.characters?.[0];
          if (hit) {
            const effBefore = getEffectiveCharacterVoice(boundChar);
            const writeStore = effBefore.isLookOverride && effBefore.activeLook ? effBefore.activeLook : boundChar;
            if (hit.voiceId) writeStore.voiceId = hit.voiceId;
            if (hit.voicePrompt) writeStore.voicePrompt = hit.voicePrompt;
            if (hit.auditionLine) writeStore.auditionLine = hit.auditionLine;
            mirrorToVideo();
            if (typeof onChange === "function") onChange(true);
            toast(`✨ 已为兼任旁白的「${boundChar.name}」设计声线`);
          }
        } else {
          const res = await aiDesignNovelVoices({
            target: "narrator",
            bible: biblePayload,
            sampleText,
            currentNarratorVoiceId: bibleNode.narratorVoiceId || "",
            currentNarratorVoicePrompt: bibleNode.narratorVoicePrompt || "",
          });
          if (res?.narrator) {
            if (res.narrator.voiceId) bibleNode.narratorVoiceId = res.narrator.voiceId;
            if (res.narrator.voicePrompt) bibleNode.narratorVoicePrompt = res.narrator.voicePrompt;
            if (res.narrator.auditionLine) bibleNode.narratorAuditionLine = res.narrator.auditionLine;
            mirrorToVideo();
            if (typeof onChange === "function") onChange(true);
            toast(`✨ 已设计独立旁白声线：${res.narrator.reason || res.narrator.voicePrompt.slice(0, 20)}`);
          }
        }
      } catch (e) {
        toast(e?.message || "AI 设计旁白声线失败");
      } finally {
        aiBtn.disabled = false;
        aiBtn.textContent = orig;
      }
    },
  }, "✨ AI设计");

  const statusPill = el("span", {
    class: hasNarrVoice ? "badge badge-ok" : "badge",
    style: { fontSize: "10px", padding: "1px 5px", flexShrink: "0" },
  }, mode === "character"
    ? (boundChar ? (hasNarrVoice ? `✓ 用「${boundChar.name}」声线` : `○ 「${boundChar.name}」待配声`) : "○ 请选角色")
    : (hasNarrVoice ? "✓ 旁白已设" : "○ 待设旁白"));

  let detailEl = null;
  if (mode === "character") {
    if (boundChar) {
      const effBound = getEffectiveCharacterVoice(boundChar);
      const writeStore = effBound.isLookOverride && effBound.activeLook ? effBound.activeLook : boundChar;
      const charPromptIn = el("input", {
        type: "text",
        class: "input",
        value: effBound.voicePrompt || "",
        placeholder: `直接填写「${boundChar.name}」${effBound.isLookOverride && effBound.activeLook ? `（造型：${effBound.activeLook.label}）` : ""}的声线描述…`,
        style: { width: "100%", fontSize: "11.5px", padding: "4px 8px" },
      });
      charPromptIn.addEventListener("input", () => {
        writeStore.voicePrompt = charPromptIn.value;
        mirrorToVideo();
      });
      charPromptIn.addEventListener("change", () => {
        writeStore.voicePrompt = charPromptIn.value.trim();
        mirrorToVideo();
        if (typeof onChange === "function") onChange(false);
      });
      const lookNote = effBound.isLookOverride && effBound.activeLook
        ? el("div", { class: "muted", style: { fontSize: "10.5px", color: "var(--accent)" } },
            `🎭 当前正使用「${boundChar.name} · ${effBound.activeLook.label}」造型专属声线`
          )
        : null;
      const warnHint = !effBound.voicePrompt
        ? el("div", { style: { fontSize: "10.5px", color: "var(--accent)", lineHeight: "1.35" } },
            `⚠️ 「${boundChar.name}」尚未填写专属声线描述，点右上「✨ AI设计」或选下方快捷质感，可防止漂移成成年男声。`
          )
        : null;
      const charChips = el("div", { class: "row", style: { gap: "4px", flexWrap: "wrap", alignItems: "center" } },
        el("span", { class: "muted", style: { fontSize: "10.5px" } }, "快捷质感："),
        ...QUICK_VOCAL_PRESETS.slice(1, 6).map((pr) => el("button", {
          type: "button",
          class: "pc-xhs-mini-link",
          style: { fontSize: "10.5px", padding: "1px 6px" },
          onClick: () => {
            writeStore.voicePrompt = pr.prompt;
            charPromptIn.value = pr.prompt;
            mirrorToVideo();
            if (typeof onChange === "function") onChange(true);
          },
        }, pr.label))
      );
      detailEl = el("div", { class: "col", style: { gap: "4px" } }, lookNote, charPromptIn, warnHint, charChips);
    } else {
      detailEl = el("div", { class: "muted", style: { fontSize: "11px", lineHeight: "1.4" } },
        "请在上方下拉框选择要兼任旁白的角色（如第一人称主角）。"
      );
    }
  } else {
    const promptIn = el("input", {
      type: "text",
      class: "input",
      value: bibleNode.narratorVoicePrompt || "",
      placeholder: "自由描述旁白声线（不限音色！如：28岁低沉磁性说书男，沉稳克制带悬念感）…",
      style: { width: "100%", fontSize: "11.5px", padding: "4px 8px" },
    });
    promptIn.addEventListener("input", () => {
      bibleNode.narratorVoicePrompt = promptIn.value;
      mirrorToVideo();
    });
    promptIn.addEventListener("change", () => {
      bibleNode.narratorVoicePrompt = promptIn.value.trim();
      mirrorToVideo();
      if (typeof onChange === "function") onChange(false);
    });
    const chips = !compact
      ? el("div", { class: "row", style: { gap: "4px", flexWrap: "wrap", alignItems: "center" } },
          el("span", { class: "muted", style: { fontSize: "10.5px" } }, "快捷质感："),
          ...QUICK_VOCAL_PRESETS.slice(0, 5).map((pr) => el("button", {
            type: "button",
            class: "pc-xhs-mini-link",
            style: { fontSize: "10.5px", padding: "1px 6px" },
            onClick: () => {
              bibleNode.narratorVoicePrompt = pr.prompt;
              promptIn.value = pr.prompt;
              mirrorToVideo();
              if (typeof onChange === "function") onChange(true);
            },
          }, pr.label))
        )
      : null;
    detailEl = el("div", { class: "col", style: { gap: "4px" } }, promptIn, chips);
  }

  return el("div", {
    class: "col",
    style: {
      gap: "5px",
      padding: compact ? "6px 8px" : "8px 10px",
      borderRadius: "8px",
      background: "var(--paper)",
      border: "1px solid color-mix(in srgb, var(--accent) 22%, var(--line))",
    },
  },
    el("div", { class: "row", style: { gap: "5px", alignItems: "center", justifyContent: "space-between", flexWrap: "wrap" } },
      el("div", { class: "row", style: { gap: "5px", alignItems: "center" } },
        el("span", { style: { fontSize: "11.5px", fontWeight: "700" } }, "🎙️ 旁白声线"),
        statusPill
      ),
      el("div", { class: "row", style: { gap: "4px", alignItems: "center" } }, aiBtn, audBtn)
    ),
    sourceSel,
    detailEl
  );
}

// ==================== 60fps Webtoon Scroll & Dual-Shot Cinema Preview Math ====================
function easeInOutCubicJS(u) {
  if (u <= 0) return 0;
  if (u >= 1) return 1;
  return u < 0.5 ? 4 * u * u * u : 1 - Math.pow(-2 * u + 2, 3) * 0.5;
}

function easeInOutQuintJS(u) {
  if (u <= 0) return 0;
  if (u >= 1) return 1;
  return u * u * u * (u * (u * 6 - 15) + 10);
}

function shotTransDurMsJS(durMs) {
  const d = Math.max(600, Number(durMs || 2500));
  return Math.min(600, Math.max(340, d * 0.2));
}

function drawPreviewAtmosphere(ctx2d, sx0, sy0, sw, sh, mode, tMs, seed) {
  if (!mode || mode === "none") return;
  const t = tMs / 1000;
  const hash = (i) => {
    let h = Math.imul(i, 747796405) + Math.imul(seed + 1, 2891336453) + 1013904223;
    h = Math.imul((h >>> ((h >>> 28) + 4)) ^ h, 277803737);
    return ((h ^ (h >>> 22)) >>> 0) / 4294967295;
  };
  ctx2d.save();
  ctx2d.beginPath();
  ctx2d.rect(sx0, sy0, sw, sh);
  ctx2d.clip();

  if (mode === "snow") {
    ctx2d.fillStyle = "rgba(248, 250, 255, 0.50)";
    for (let i = 0; i < 38; i++) {
      const sp = 48 + hash(i * 3 + 1) * 68;
      const px = sx0 + ((hash(i) * sw + Math.sin(t * 1.2 + i) * 13 + sw) % sw);
      const py = sy0 + ((hash(i * 7) * sh + t * sp) % sh);
      const r = 1.2 + hash(i * 5) * 2.0;
      ctx2d.beginPath();
      ctx2d.arc(px, py, r, 0, Math.PI * 2);
      ctx2d.fill();
    }
  } else if (mode === "rain") {
    ctx2d.strokeStyle = "rgba(210, 228, 248, 0.30)";
    ctx2d.lineWidth = 1.1;
    for (let i = 0; i < 46; i++) {
      const sp = 340 + hash(i * 3) * 190;
      const px = sx0 + ((hash(i) * sw - t * 58 + sw * 10) % sw);
      const py = sy0 + ((hash(i * 5) * sh + t * sp) % sh);
      const len = 12 + hash(i * 9) * 12;
      ctx2d.beginPath();
      ctx2d.moveTo(px, py);
      ctx2d.lineTo(px - len * 0.25, py + len);
      ctx2d.stroke();
    }
  } else if (mode === "embers") {
    for (let i = 0; i < 30; i++) {
      const sp = 38 + hash(i * 3) * 56;
      const px = sx0 + ((hash(i) * sw + Math.sin(t * 1.9 + i) * 13 + sw) % sw);
      const py = sy0 + sh - ((hash(i * 11) * sh + t * sp) % sh);
      const alpha = 0.32 + 0.28 * Math.sin(t * 5.8 + i);
      ctx2d.fillStyle = `rgba(255, ${Math.round(140 + hash(i * 2) * 80)}, 48, ${alpha.toFixed(2)})`;
      ctx2d.beginPath();
      ctx2d.arc(px, py, 1.2 + hash(i * 13) * 1.8, 0, Math.PI * 2);
      ctx2d.fill();
    }
  } else if (mode === "candle") {
    const flick = 0.045 + 0.02 * Math.sin(t * 4.6);
    const grad = ctx2d.createRadialGradient(sx0 + sw / 2, sy0 + sh / 2, 10, sx0 + sw / 2, sy0 + sh / 2, sw * 0.62);
    grad.addColorStop(0, `rgba(255, 202, 130, ${flick.toFixed(3)})`);
    grad.addColorStop(1, "rgba(0, 0, 0, 0)");
    ctx2d.fillStyle = grad;
    ctx2d.fillRect(sx0, sy0, sw, sh);
  } else {
    ctx2d.fillStyle = "rgba(250, 242, 224, 0.26)";
    for (let i = 0; i < 18; i++) {
      const px = sx0 + ((hash(i) * sw + t * 11) % sw);
      const py = sy0 + ((hash(i * 7) * sh + Math.sin(t * 0.85 + i) * 11 + sh) % sh);
      ctx2d.beginPath();
      ctx2d.arc(px, py, 1.1 + hash(i * 11) * 1.4, 0, Math.PI * 2);
      ctx2d.fill();
    }
  }
  ctx2d.restore();
}

export function createNovelVideoController({
  state,
  recordEdit,
  renderWorkspace,
  xhsBatch,
  autoSaveExecutedCanvas = null,
  drawEdges = null,
  onVoiceChanged = null,
  onOpenSeriesTheater = null,
}) {
  const busyByKey = new Map();
  const renderStampByKey = new Map();
  let activeVideoStudio = null;
  let voiceSaveTimer = null;

  const persistCanvasQuietly = (immediate = false) => {
    if (typeof autoSaveExecutedCanvas !== "function") return;
    if (voiceSaveTimer) {
      clearTimeout(voiceSaveTimer);
      voiceSaveTimer = null;
    }
    if (immediate) {
      void autoSaveExecutedCanvas({ reason: "voice_cast", triggerAIName: false });
      return;
    }
    voiceSaveTimer = setTimeout(() => {
      voiceSaveTimer = null;
      void autoSaveExecutedCanvas({ reason: "voice_cast", triggerAIName: false });
      if (typeof onVoiceChanged === "function") onVoiceChanged();
    }, 600);
  };

  let disposed = false;
  if (!cachedVideoEnv) {
    void ensureVideoEnvConfig().then(() => {
      if (!disposed && state.graph?.nodes?.some((node) => node.type === "novel_video")) renderWorkspace();
    });
  }

  // SSE is a notification, never the source of truth. Reconcile on entry and
  // during work so a dropped terminal event cannot strand an episode.
  const watched = new Map();
  const pending = new Set();
  const notice = (task) => task.stopping ? "正在停止…" :
    (String(task.stage || "").includes("音频总导演") ? "正在编排配乐与音效" : task.stage || "正在合成");

  async function reconcile(batchId) {
    const watch = watched.get(batchId);
    if (!watch || disposed) return;
    if (watch.loading) { watch.again = true; return; }
    watch.loading = true;
    clearTimeout(watch.timer);
    watch.timer = null;
    try {
      const { tasks } = await api("GET", `/api/canvas/novel/video/tasks?batchId=${encodeURIComponent(batchId)}`, null, { noCache: true });
      if (disposed || !Array.isArray(tasks)) return;
      watch.retries = 0;
      const keys = new Set();
      let changed = false;
      let ended = false;
      for (const task of tasks) {
        const key = `${batchId}:${task.topicId}`;
        keys.add(key);
        const old = busyByKey.get(key);
        if (old?.taskId !== task.taskId || old?.pct !== task.pct || old?.stage !== task.stage || old?.stopping !== task.stopping) {
          busyByKey.set(key, task);
          changed = true;
        }
      }
      for (const [key, task] of busyByKey) {
        if (task.batchId !== batchId || keys.has(key) || (!task.taskId && pending.has(key))) continue;
        busyByKey.delete(key);
        renderStampByKey.set(key, Date.now());
        changed = ended = true;
      }
      if (changed) {
        if (activeVideoStudio?.batchId === batchId) activeVideoStudio.onProgress();
        renderWorkspace();
      }
      if (ended && xhsBatch?.refreshBatchDetail) {
        await xhsBatch.refreshBatchDetail(batchId, true);
        if (!disposed) renderWorkspace();
      }
    } catch {
      watch.again = ++watch.retries <= 2;
    } finally {
      watch.loading = false;
      const delay = watch.again && !watch.retries ? 180 : 2000;
      if (!disposed && (watch.again || getBatchVideoBusyState(batchId) || activeVideoStudio?.isWorking(batchId))) {
        watch.timer = setTimeout(() => reconcile(batchId), delay);
      }
      watch.again = false;
    }
  }

  function watchBatch(batchId) {
    if (!batchId || watched.has(batchId)) return;
    watched.set(batchId, { retries: 0 });
    void reconcile(batchId);
  }

  const unsubscribe = onEvent((msg) => {
    if ((msg?.type || msg?.kind) !== "novel_video_progress") return;
    const d = msg.data || {};
    const watch = watched.get(d.batchId);
    if (!watch) return;
    if (d.done || !busyByKey.get(`${d.batchId}:${d.topicId}`)?.taskId) void reconcile(d.batchId);
  });

  const stopControl = (task) => el("button", {
    type: "button", class: "btn btn-sm nv-stop", disabled: !!task.stopping,
    onClick: async (event) => {
      const btn = event.currentTarget;
      btn.disabled = true;
      try {
        if (!task.taskId) await reconcile(task.batchId);
        const target = task.taskId ? task : busyByKey.get(`${task.batchId}:${task.topicId}`);
        if (!target?.taskId) { toast("任务正在接入，请稍后再试"); return; }
        const { batchId, topicId, taskId } = target;
        await api("POST", "/api/canvas/novel/video/stop", { batchId, topicId, taskId });
        await reconcile(batchId);
      } catch (e) { toast(e?.message || "停止失败，请重试"); }
      finally { if (btn.isConnected) btn.disabled = false; }
    },
  }, task.stopping ? "停止中…" : "停止");

  function findUpstreamDirectorNode(videoNode) {
    const edges = state.graph?.edges || [];
    const nodes = state.graph?.nodes || [];
    for (const e of edges) {
      if (e.to === videoNode.id) {
        const src = nodes.find((n) => n.id === e.from);
        if (src?.type === "novel_director") return src;
      }
    }
    return nodes.find((n) => n.type === "novel_director") || null;
  }

  function findUpstreamBibleNode(dirNode) {
    const nodes = state.graph?.nodes || [];
    if (!dirNode) return nodes.find((n) => n.type === "novel_bible") || null;
    const edges = state.graph?.edges || [];
    for (const e of edges) {
      if (e.to === dirNode.id) {
        const src = nodes.find((n) => n.id === e.from);
        if (src?.type === "novel_bible") return src;
      }
    }
    return nodes.find((n) => n.type === "novel_bible") || null;
  }

  function buildBiblePayloadFromNode(bNode) {
    if (!bNode) return null;
    return {
      title: bNode.novelTitle || "",
      genre: bNode.genre || "",
      eraSpec: bNode.eraSpec || "",
      worldSummary: bNode.worldSummary || "",
      style: bNode.style || "",
      narrativePov: bNode.narrativePov || "first_person",
      narratorMode: bNode.narratorMode || "custom",
      narratorCharacterId: bNode.narratorCharacterId || "",
      narratorVoiceId: bNode.narratorVoiceId || "",
      narratorVoicePrompt: bNode.narratorVoicePrompt || "",
      narratorAuditionLine: bNode.narratorAuditionLine || "",
      characters: Array.isArray(bNode.characters) ? bNode.characters : [],
      props: Array.isArray(bNode.props) ? bNode.props : [],
      scenes: Array.isArray(bNode.scenes) ? bNode.scenes : [],
    };
  }

  async function renderOneEpisodeMP4(videoNode, batchId, topicId, { reveal = false } = {}) {
    const env = await ensureVideoEnvConfig();
    if (!env?.volcConfigured) {
      openVolcApiKeyModal({
        onSaved: () => {
          void renderOneEpisodeMP4(videoNode, batchId, topicId, { reveal });
        },
      });
      return null;
    }
    const key = `${batchId}:${topicId}`;
    if (pending.has(key) || busyByKey.has(key)) return null;
    watchBatch(batchId);
    pending.add(key);
    busyByKey.set(key, { batchId, topicId, pct: 1, stage: "正在准备合成" });
    void reconcile(batchId);
    renderWorkspace();
    try {
      persistCanvasQuietly(true);
      const dirNode = findUpstreamDirectorNode(videoNode);
      const bibleNode = findUpstreamBibleNode(dirNode);
      const res = await api("POST", "/api/canvas/novel/video/render", {
        batchId,
        topicId,
        bible: buildBiblePayloadFromNode(bibleNode),
        config: extractVideoConfigFromNode(videoNode),
        reveal,
      });
      renderStampByKey.set(key, String(Date.now()));
      if (batchId && xhsBatch?.refreshBatchDetail) {
        await xhsBatch.refreshBatchDetail(batchId, true);
      }
      renderWorkspace();
      toast(`🎞️ 60fps 有声漫成片已生成（${((res?.durationMs || 0) / 1000).toFixed(1)} 秒）`);
      return res;
    } catch (err) {
      const stopped = /已停止|context canceled/i.test(err?.message || "") || busyByKey.get(key)?.stopping;
      toast(stopped ? "已停止合成" : err?.message || "漫剧视频合成失败");
      return stopped ? { stopped: true } : null;
    } finally {
      pending.delete(key);
      if (!busyByKey.get(key)?.taskId) busyByKey.delete(key);
      void reconcile(batchId);
      if (!disposed) renderWorkspace();
    }
  }

  async function batchRenderAllReadyEpisodes(videoNode, batchId, items) {
    const env = await ensureVideoEnvConfig();
    if (!env?.volcConfigured) {
      openVolcApiKeyModal({
        onSaved: () => {
          void batchRenderAllReadyEpisodes(videoNode, batchId, items);
        },
      });
      return;
    }
    const targets = items.filter((it) => it.status === "done" || it.status === "partial" || it.planSlides?.some((slide) => slide.imageId));
    if (!targets.length) {
      toast("暂无已完成配图的分集，请先在「分镜审稿与出图」节点生成配图");
      return;
    }
    let okCnt = 0;
    for (let i = 0; i < targets.length; i++) {
      const it = targets[i];
      toast(`🎞️ 正在合成第 ${i + 1}/${targets.length} 集：《${(it.topic || "").slice(0, 14)}》…`);
      const res = await renderOneEpisodeMP4(videoNode, batchId, it.id, { reveal: false });
      if (res?.stopped || disposed) return;
      if (res?.videoPath) okCnt++;
    }
    toast(`✅ 批量视频合成完成（成功 ${okCnt}/${targets.length} 集）`);
  }

  // ==================== Full-Screen 60fps Audio-Webtoon Video Director Studio ====================
  async function openNovelVideoStudioModal(videoNode, focusTopicId = "") {
    const dirNode = findUpstreamDirectorNode(videoNode);
    const bibleNode = findUpstreamBibleNode(dirNode);
    const batchId = String(dirNode?.batchId || "");
    if (!batchId) {
      toast("请先在左侧「分镜审稿与出图」节点生成分镜与配图，再打开漫剧视频台");
      return;
    }
    let detail = xhsBatch?.getBatchDetail?.(batchId) || null;
    if (!detail && xhsBatch?.refreshBatchDetail) {
      detail = await xhsBatch.refreshBatchDetail(batchId, true);
    }
    const items = (detail?.batch?.items || []).filter((it) => it.enabled !== false);
    const readyItems = items.filter((it) => it.status === "done" || it.status === "partial" || (it.planSlides || []).some((s) => s.imageId));
    if (!readyItems.length) {
      toast("当前批次还没有已完成出图的分集，请先完成至少 1 集配图生成");
      return;
    }

    let curTopicId = focusTopicId && readyItems.some((x) => x.id === focusTopicId)
      ? focusTopicId
      : (videoNode.selectedTopicId && readyItems.some((x) => x.id === videoNode.selectedTopicId) ? videoNode.selectedTopicId : readyItems[0].id);
    videoNode.selectedTopicId = curTopicId;

    let timeline = null;
    let shotIndex = 0;
    let tab = "shot";
    let stripOffset = 0;
    let saveQueue = Promise.resolve();
    let saveState = "";
    let revision = 0;
    let audioEdited = false;
    let loading = false;
    const currentTask = () => busyByKey.get(`${batchId}:${curTopicId}`);
    watchBatch(batchId);
    let busyStage = "";
    let busyPct = 0;
    let isPlaying = false;
    let playClockMs = 0;
    let lastRafTs = 0;
    let rafId = 0;
    let previewMode = "canvas";
    let closed = false;
    const imgCache = new Map();
    const masterAudioEl = new Audio();

    const overlay = el("div", {
      class: "xhs-studio-overlay nv-studio",
      role: "dialog",
      "aria-modal": "true",
      "aria-label": "视频导演台",
    });
    const headerEl = el("header", { class: "nv-header" });
    const stagePane = el("div", { class: "pc-nv-studio-stage" });
    const shotsPane = el("div", { class: "pc-nv-studio-shots" });
    const bodyEl = el("div", { class: "pc-nv-studio-body" }, stagePane, shotsPane);
    overlay.append(headerEl, bodyEl);
    document.body.appendChild(overlay);

    const previewCanvas = el("canvas", {
      width: "540",
      height: "960",
      class: "pc-nv-preview-canvas",
    });
    const ctx2d = previewCanvas.getContext("2d");
    const offscreenA = document.createElement("canvas");
    offscreenA.width = 540;
    offscreenA.height = 960;
    const ctxA = offscreenA.getContext("2d");
    const offscreenB = document.createElement("canvas");
    offscreenB.width = 540;
    offscreenB.height = 960;
    const ctxB = offscreenB.getContext("2d");

    const loadImgCached = (p) => {
      if (!p) return null;
      if (imgCache.has(p)) return imgCache.get(p);
      const im = new Image();
      im.src = localImg(p);
      im.onload = () => paintCanvasFrame();
      imgCache.set(p, im);
      return im;
    };

    const computeStagePoseJS = (m, W, H, presMode, hasSubs, readU) => {
      const u = Math.max(0, Math.min(1, readU));
      const su = 0.3 * u + 0.7 * easeInOutCubicJS(u);
      const isCover = m.idx === 0 || m.sh.role === "cover";
      let zoom = 0.944 + 0.048 * su;
      if (m.cardW >= W * 0.995) zoom = 1.0;
      else if (presMode === "page_spotlight") zoom = 0.958 + 0.028 * su;
      else if (isCover) zoom = 0.938 + 0.054 * su;

      const drawW = m.cardW * zoom;
      const drawH = m.cardH * zoom;
      const drawX0 = (W - drawW) * 0.5;
      const stageH = hasSubs ? H * 0.78 : H;
      const stageTop = hasSubs ? 8 : 0;

      if (drawH > stageH * 0.88) {
        const topStart = stageTop + Math.min(24, stageH * 0.03);
        const topEnd = stageTop + stageH - drawH - Math.min(24, stageH * 0.03);
        const drawTopY = topEnd < topStart ? topStart + (topEnd - topStart) * su : stageTop + (stageH - drawH) * 0.5;
        return { drawX0, drawTopY, drawW, drawH };
      }
      const centerTop = stageTop + (stageH - drawH) * 0.5;
      let glideAmp = Math.min(H * 0.037, (stageH - drawH) * 0.30);
      if (presMode === "page_spotlight") glideAmp = Math.min(H * 0.012, (stageH - drawH) * 0.12);
      else if (isCover) glideAmp = Math.min(H * 0.014, (stageH - drawH) * 0.14);
      const drawTopY = centerTop + glideAmp * (1 - 2 * su);
      return { drawX0, drawTopY, drawW, drawH };
    };

    const buildPreparedRibbonMetrics = (W, H, shots, presMode, hasSubs) => {
      const padX = Math.max(4, Math.round(W * 0.011));
      return shots.map((sh, idx) => {
        const im = loadImgCached(sh.imagePath);
        const ready = Boolean(im && im.complete && im.naturalWidth > 0);
        const aspect = ready ? im.naturalWidth / Math.max(1, im.naturalHeight) : 0.75;
        let cardW = W - 2 * padX;
        let cardH = Math.round(cardW / aspect);
        if (aspect <= 0.61 && !hasSubs) {
          cardW = W;
          cardH = Math.round(W / aspect);
        } else if (presMode === "page_spotlight" || hasSubs) {
          const maxH = hasSubs ? Math.round(H * 0.75) : H - 2 * padX;
          if (cardH > maxH) {
            cardH = maxH;
            cardW = Math.round(cardH * aspect);
          }
        }
        return {
          sh,
          idx,
          im: ready ? im : null,
          transition: canonicalTransitionJS(sh.cameraPreset, presMode, idx),
          cardW,
          cardH,
        };
      });
    };

    const drawStagePageOnCtx = (targetCtx, W, H, m, readU, tMs, presMode, hasSubs) => {
      targetCtx.fillStyle = "#171413";
      targetCtx.fillRect(0, 0, W, H);
      if (!m) return;

      if (m.im) {
        const shift = (0.5 - readU) * H * 0.055;
        targetCtx.save();
        targetCtx.globalAlpha = 0.42;
        targetCtx.filter = "blur(24px) brightness(0.46) sepia(0.14)";
        targetCtx.drawImage(m.im, -36, -50 + shift, W + 72, H + 100);
        targetCtx.restore();

        const pose = computeStagePoseJS(m, W, H, presMode, hasSubs, readU);
        targetCtx.save();
        targetCtx.shadowColor = "rgba(0,0,0,0.56)";
        targetCtx.shadowBlur = 18;
        targetCtx.shadowOffsetY = 5;
        targetCtx.imageSmoothingEnabled = true;
        targetCtx.imageSmoothingQuality = "high";
        targetCtx.drawImage(m.im, pose.drawX0, pose.drawTopY, pose.drawW, pose.drawH);
        targetCtx.restore();

        // Guided warm reading spotlight overlay on story pages
        const isCover = m.idx === 0 || m.sh.role === "cover";
        const spotMode = m.sh.spotlightMode || timeline?.config?.spotlightMode || "auto";
        if (!isCover && spotMode !== "off") {
          const bandY = pose.drawTopY + pose.drawH * (0.24 + 0.52 * readU);
          const grad = targetCtx.createLinearGradient(0, pose.drawTopY, 0, pose.drawTopY + pose.drawH);
          const topStop = Math.max(0, Math.min(1, (bandY - pose.drawH * 0.24 - pose.drawTopY) / pose.drawH));
          const botStop = Math.max(0, Math.min(1, (bandY + pose.drawH * 0.24 - pose.drawTopY) / pose.drawH));
          grad.addColorStop(0, "rgba(24, 18, 12, 0.14)");
          grad.addColorStop(topStop, "rgba(255, 248, 232, 0.0)");
          grad.addColorStop(botStop, "rgba(255, 248, 232, 0.0)");
          grad.addColorStop(1, "rgba(24, 18, 12, 0.21)");
          targetCtx.fillStyle = grad;
          targetCtx.fillRect(pose.drawX0, pose.drawTopY, pose.drawW, pose.drawH);
        }
      }

      drawPreviewAtmosphere(targetCtx, 0, 0, W, H, m.sh.atmosphere, tMs, m.idx);
    };

    const paintCanvasFrame = () => {
      const W = 540;
      const H = 960;
      const shots = timeline?.shots || [];
      if (!shots.length) {
        ctx2d.fillStyle = "#171413";
        ctx2d.fillRect(0, 0, W, H);
        ctx2d.fillStyle = "rgba(255,255,255,0.68)";
        ctx2d.font = "600 15px sans-serif";
        ctx2d.textAlign = "center";
        ctx2d.fillText("正在生成 60fps 有声条漫演播与台本…", W / 2, H / 2);
        return;
      }

      const presMode = timeline.config?.presentationMode || videoNode.presentationMode || "webtoon_cinema";
      const subStyle = timeline.config?.subtitleStyle || videoNode.subtitleStyle || "none";
      const hasSubs = subStyle !== "none";
      const metrics = buildPreparedRibbonMetrics(W, H, shots, presMode, hasSubs);

      const totalMs = Math.max(1000, Number(timeline.totalDurationMs || 10000));
      const tMs = Math.max(0, Math.min(totalMs, playClockMs));

      let activeIdx = metrics.length - 1;
      for (let i = 0; i < metrics.length; i++) {
        if (tMs < (metrics[i].sh.endMs || 0) || i === metrics.length - 1) {
          activeIdx = i;
          break;
        }
      }
      const cur = metrics[activeIdx];
      const shotStart = Number(cur.sh.startMs || 0);
      const shotDur = Math.max(1, Number(cur.sh.durationMs || 2500));
      const localMs = Math.max(0, Math.min(shotDur, tMs - shotStart));
      const transMs = shotTransDurMsJS(shotDur);
      const hasNext = activeIdx + 1 < metrics.length;
      const readSpan = hasNext ? Math.max(100, shotDur - transMs) : shotDur;
      const readU = Math.min(1, localMs / readSpan);
      const inTransition = hasNext && localMs >= shotDur - transMs;
      const transU = inTransition ? Math.max(0, Math.min(1, (localMs - (shotDur - transMs)) / transMs)) : 0;
      const nextTrans = inTransition ? metrics[activeIdx + 1].transition : "";

      if (!inTransition) {
        drawStagePageOnCtx(ctx2d, W, H, cur, readU, tMs, presMode, hasSubs);
      } else {
        const nxt = metrics[activeIdx + 1];
        if (nextTrans === "scroll_glide" && presMode !== "page_spotlight") {
          const ge = easeInOutQuintJS(transU);
          ctx2d.fillStyle = "#171413";
          ctx2d.fillRect(0, 0, W, H);
          const bgIm = ge >= 0.5 ? (nxt.im || cur.im) : (cur.im || nxt.im);
          if (bgIm) {
            ctx2d.save();
            ctx2d.globalAlpha = 0.42;
            ctx2d.filter = "blur(24px) brightness(0.46) sepia(0.14)";
            ctx2d.drawImage(bgIm, -36, -50 + (0.5 - ge) * H * 0.08, W + 72, H + 100);
            ctx2d.restore();
          }
          const curPose = computeStagePoseJS(cur, W, H, presMode, hasSubs, 1.0);
          const nxtPose = computeStagePoseJS(nxt, W, H, presMode, hasSubs, 0.0);
          const scrollDist = Math.max(curPose.drawTopY + curPose.drawH + 16, H + 16 - nxtPose.drawTopY);
          const curTopY = curPose.drawTopY - scrollDist * ge;
          const nxtTopY = nxtPose.drawTopY + scrollDist * (1 - ge);

          ctx2d.save();
          ctx2d.shadowColor = "rgba(0,0,0,0.54)";
          ctx2d.shadowBlur = 16;
          ctx2d.shadowOffsetY = 4;
          if (cur.im) ctx2d.drawImage(cur.im, curPose.drawX0, curTopY, curPose.drawW, curPose.drawH);
          if (nxt.im) ctx2d.drawImage(nxt.im, nxtPose.drawX0, nxtTopY, nxtPose.drawW, nxtPose.drawH);
          ctx2d.restore();

          const seamY = (curTopY + curPose.drawH + nxtTopY) * 0.5;
          if (seamY > 2 && seamY < H - 2) {
            ctx2d.strokeStyle = "rgba(234, 210, 180, 0.30)";
            ctx2d.lineWidth = 1;
            ctx2d.beginPath();
            ctx2d.moveTo(W * 0.32, seamY);
            ctx2d.lineTo(W * 0.68, seamY);
            ctx2d.stroke();
          }
          drawPreviewAtmosphere(ctx2d, 0, 0, W, H, (ge >= 0.5 ? nxt : cur).sh.atmosphere, tMs, activeIdx);
        } else {
          drawStagePageOnCtx(ctxA, W, H, cur, 1.0, tMs, presMode, hasSubs);
          drawStagePageOnCtx(ctxB, W, H, nxt, 0.0, nxt.sh.startMs || tMs, presMode, hasSubs);

          if (nextTrans === "page_curl") {
            const p = easeInOutQuintJS(transU);
            ctx2d.drawImage(offscreenA, 0, 0);
            ctx2d.save();
            ctx2d.beginPath();
            const cut = (W + H * 0.82) * (1 - p);
            ctx2d.moveTo(W, Math.max(0, (cut - W) / 0.82));
            ctx2d.lineTo(Math.max(0, cut - H * 0.82), H);
            ctx2d.lineTo(W, H);
            ctx2d.closePath();
            ctx2d.clip();
            ctx2d.drawImage(offscreenB, 0, 0);
            ctx2d.restore();
          } else if (nextTrans === "comic_slash") {
            const p = easeInOutQuintJS(transU);
            const slashX = p * (W + H * 0.34 + 30) - 15;
            const shiftA = Math.round(p * 13);
            const shiftB = Math.round((1 - p) * 13);
            ctx2d.drawImage(offscreenA, -shiftA, -Math.round(shiftA / 3));
            ctx2d.save();
            ctx2d.beginPath();
            ctx2d.moveTo(0, 0);
            ctx2d.lineTo(slashX, 0);
            ctx2d.lineTo(slashX - H * 0.34, H);
            ctx2d.lineTo(0, H);
            ctx2d.closePath();
            ctx2d.clip();
            ctx2d.drawImage(offscreenB, shiftB, Math.round(shiftB / 3));
            ctx2d.restore();
            ctx2d.strokeStyle = "#161418";
            ctx2d.lineWidth = 4;
            ctx2d.beginPath();
            ctx2d.moveTo(slashX, 0);
            ctx2d.lineTo(slashX - H * 0.34, H);
            ctx2d.stroke();
          } else if (nextTrans === "flash_cut") {
            if (transU < 0.36) {
              ctx2d.drawImage(offscreenA, 0, 0);
              ctx2d.fillStyle = `rgba(252,246,235,${(easeInOutCubicJS(transU / 0.36) * 0.56).toFixed(2)})`;
              ctx2d.fillRect(0, 0, W, H);
            } else {
              ctx2d.drawImage(offscreenB, 0, 0);
              ctx2d.fillStyle = `rgba(252,246,235,${((1 - easeInOutCubicJS((transU - 0.36) / 0.64)) * 0.56).toFixed(2)})`;
              ctx2d.fillRect(0, 0, W, H);
            }
          } else {
            ctx2d.drawImage(offscreenA, 0, 0);
            ctx2d.save();
            ctx2d.globalAlpha = easeInOutCubicJS(transU);
            ctx2d.drawImage(offscreenB, 0, 0);
            ctx2d.restore();
          }
        }
      }
    };

    let scrubInput = null;
    let timeReadout = null;
    const syncTimeReadout = () => {
      const total = Math.max(1, Number(timeline?.totalDurationMs || 0));
      if (scrubInput) {
        scrubInput.max = String(total);
        scrubInput.value = String(Math.min(total, Math.round(playClockMs)));
      }
      if (timeReadout) {
        timeReadout.textContent = `${(playClockMs / 1000).toFixed(1)}s / ${(total / 1000).toFixed(1)}s`;
      }
    };

    const stopPlayback = () => {
      isPlaying = false;
      cancelAnimationFrame(rafId);
      stagePane.querySelector("video")?.pause();
      try { masterAudioEl.pause(); } catch {}
    };

    const tickLoop = (ts) => {
      if (!isPlaying || closed) return;
      if (!lastRafTs) lastRafTs = ts;
      const dt = Math.min(80, ts - lastRafTs);
      lastRafTs = ts;
      const total = Math.max(1000, Number(timeline?.totalDurationMs || 10000));

      if (timeline?.masterAudioPath && !masterAudioEl.paused && Number.isFinite(masterAudioEl.currentTime)) {
        playClockMs = masterAudioEl.currentTime * 1000;
      } else {
        playClockMs += dt;
      }
      if (playClockMs >= total) {
        playClockMs = 0;
        stopPlayback();
        paintStagePane();
      }
      syncTimeReadout();
      paintCanvasFrame();
      if (isPlaying) rafId = requestAnimationFrame(tickLoop);
    };

    const togglePlay = async () => {
      if (isPlaying) {
        stopPlayback();
        paintStagePane();
        return;
      }
      if (!timeline?.shots?.length) return;
      const total = Math.max(1000, Number(timeline.totalDurationMs || 10000));
      if (playClockMs >= total - 80) playClockMs = 0;
      if (timeline.masterAudioPath) {
        const targetSrc = localImg(timeline.masterAudioPath);
        if (!masterAudioEl.src.includes(encodeURIComponent(timeline.masterAudioPath))) {
          masterAudioEl.src = targetSrc + `&_t=${Date.now()}`;
        }
        masterAudioEl.currentTime = playClockMs / 1000;
        try { await masterAudioEl.play(); } catch {}
      }
      isPlaying = true;
      lastRafTs = 0;
      paintStagePane();
      rafId = requestAnimationFrame(tickLoop);
    };

    const loadOrPlanEpisode = async (forceReplan = false) => {
      stopPlayback();
      playClockMs = 0;
      shotIndex = stripOffset = 0;
      if (!forceReplan) {
        loading = true;
        timeline = null;
        paintAll();
        try {
          const got = await api("GET", `/api/canvas/novel/video/${encodeURIComponent(batchId)}/${encodeURIComponent(curTopicId)}`, null, { noCache: true });
          if (closed) return;
          loading = false;
          if (got?.timeline?.shots?.length) {
            timeline = got.timeline;
            previewMode = timeline.videoPath ? "mp4" : "canvas";
            paintAll();
            return;
          }
        } catch (e) {
          loading = false;
          toast(e?.message || "读取时间轴失败，请重试");
          paintAll();
          return;
        }
      }
      busyStage = "正在对齐分镜与台词";
      busyPct = 1;
      paintAll();
      void reconcile(batchId);
      try {
        const res = await api("POST", "/api/canvas/novel/video/plan", {
          batchId,
          topicId: curTopicId,
          bible: buildBiblePayloadFromNode(bibleNode),
          config: extractVideoConfigFromNode(videoNode),
        });
        timeline = res?.timeline || null;
        previewMode = "canvas";
        audioEdited = false;
      } catch (e) {
        toast(e?.message || "规划漫剧脚本失败");
      } finally {
        busyStage = "";
        busyPct = 0;
        void reconcile(batchId);
        paintAll();
      }
    };

    const saveLabel = () => {
      const label = headerEl.querySelector(".nv-save");
      if (!label) return;
      label.textContent = saveState;
      label.classList.toggle("is-error", saveState === "保存失败，点击重试");
      label.disabled = !label.classList.contains("is-error");
    };
    const saveTimelineQuietly = (audioChange = true) => {
      if (!timeline) return;
      if (audioChange) {
        audioEdited = true;
        const hint = stagePane.querySelector(".nv-hint");
        if (hint) hint.textContent = "声音有改动，重新合成后生效";
      }
      const version = ++revision;
      const path = `/api/canvas/novel/video/${encodeURIComponent(batchId)}/${encodeURIComponent(curTopicId)}`;
      const snapshot = JSON.parse(JSON.stringify(timeline));
      saveState = "保存中…";
      saveLabel();
      saveQueue = saveQueue.then(async () => {
        if (version !== revision) return;
        try {
          await api("PUT", path, { timeline: snapshot });
          if (version === revision) saveState = "已保存";
        } catch {
          if (version === revision) saveState = "保存失败，点击重试";
        }
        saveLabel();
      });
      return saveQueue;
    };
    const flushEdits = async () => {
      if (shotsPane.contains(document.activeElement)) document.activeElement.blur();
      while (saveState === "保存中…") await saveQueue;
      if (saveState.startsWith("保存失败")) {
        toast("修改尚未保存，请点击顶部重试");
        return false;
      }
      return true;
    };
    const afterSave = async (action) => {
      if (loading || busyStage || currentTask() || shotsPane.inert) return;
      try {
        const ready = flushEdits();
        shotsPane.inert = true;
        if (await ready && !closed && !busyStage && !currentTask()) await action();
      } finally {
        if (!closed && !busyStage && !currentTask()) shotsPane.inert = false;
      }
    };

    const runDirectAudio = async () => {
      stopPlayback();
      busyStage = "正在编排配乐与音效";
      busyPct = 20;
      paintHeader();
      void reconcile(batchId);
      try {
        if (timeline) timeline.config = extractVideoConfigFromNode(videoNode);
        const res = await api("POST", "/api/canvas/novel/video/direct-audio", {
          batchId,
          topicId: curTopicId,
          bible: buildBiblePayloadFromNode(bibleNode),
          config: extractVideoConfigFromNode(videoNode),
          timeline,
          force: true,
        });
        if (res?.timeline) {
          timeline = res.timeline;
          audioEdited = true;
          inkFeedback("配乐音效已更新");
        }
      } catch (e) {
        toast(e?.message || "AI 导演音效与配乐失败");
      } finally {
        busyStage = "";
        busyPct = 0;
        void reconcile(batchId);
        paintAll();
      }
    };

    const runSynthesizeTTS = async (onlyBeatId = "") => {
      const env = await ensureVideoEnvConfig();
      if (!env?.volcConfigured) {
        openVolcApiKeyModal({
          onSaved: () => {
            void runSynthesizeTTS(onlyBeatId);
          },
        });
        return;
      }
      stopPlayback();
      busyStage = "正在合成配音";
      busyPct = 15;
      paintHeader();
      void reconcile(batchId);
      try {
        persistCanvasQuietly(true);
        timeline.config = extractVideoConfigFromNode(videoNode);
        const res = await api("POST", "/api/canvas/novel/video/tts", {
          batchId,
          topicId: curTopicId,
          beatId: onlyBeatId,
          bible: buildBiblePayloadFromNode(bibleNode),
          config: extractVideoConfigFromNode(videoNode),
          timeline,
        });
        if (res?.timeline) {
          timeline = res.timeline;
          masterAudioEl.src = localImg(timeline.masterAudioPath) + `&_t=${Date.now()}`;
          previewMode = "canvas";
          audioEdited = false;
          toast("配音已合成，可以播放预览");
        }
      } catch (e) {
        toast(e?.message || "配音合成失败");
      } finally {
        busyStage = "";
        busyPct = 0;
        void reconcile(batchId);
        paintAll();
      }
    };

    const runExportMP4 = async () => {
      const env = await ensureVideoEnvConfig();
      if (!env?.volcConfigured) {
        openVolcApiKeyModal({
          onSaved: () => {
            void runExportMP4();
          },
        });
        return;
      }
      stopPlayback();
      busyStage = "正在合成视频";
      busyPct = 10;
      paintHeader();
      void reconcile(batchId);
      try {
        persistCanvasQuietly(true);
        if (timeline) timeline.config = extractVideoConfigFromNode(videoNode);
        const res = await api("POST", "/api/canvas/novel/video/render", {
          batchId,
          topicId: curTopicId,
          bible: buildBiblePayloadFromNode(bibleNode),
          config: extractVideoConfigFromNode(videoNode),
          timeline,
        });
        if (res?.timeline) {
          timeline = res.timeline;
          renderStampByKey.set(`${batchId}:${curTopicId}`, String(Date.now()));
          previewMode = "mp4";
          if (xhsBatch?.refreshBatchDetail) {
            await xhsBatch.refreshBatchDetail(batchId, true);
          }
          audioEdited = false;
          toast("视频已合成");
        }
      } catch (e) {
        toast(e?.message || "渲染 MP4 失败");
      } finally {
        busyStage = "";
        busyPct = 0;
        void reconcile(batchId);
        paintAll();
      }
    };

    const closeStudio = async () => {
      if (closed) return;
      if (!(await flushEdits()) && !(await confirmModal({
        title: "还有未保存的修改", message: "可以返回导演台重试保存。直接退出会丢失未保存的修改。",
        confirmText: "放弃修改并退出", cancelText: "返回编辑", tone: "warn",
      }))) return;
      closed = true;
      stopPlayback();
      activeVideoStudio = null;
      overlay.remove();
      renderWorkspace();
    };

    const paintHeader = () => {
      if (closed) return;
      clear(headerEl);
      const task = currentTask();
      const working = !!(busyStage || task);
      const locked = working || loading;
      shotsPane.inert = locked;
      const epSel = el("select", { class: "select select-sm", "aria-label": "选择分集", disabled: locked },
        ...readyItems.map((it, i) => el("option", { value: it.id, selected: it.id === curTopicId },
          `E${i + 1} · ${(it.topic || "未命名分集").slice(0, 24)}`))
      );
      epSel.addEventListener("change", async () => {
        const next = epSel.value;
        epSel.disabled = true;
        shotsPane.inert = true;
        if (!(await flushEdits())) { paintHeader(); return; }
        curTopicId = videoNode.selectedTopicId = next;
        saveState = "";
        audioEdited = false;
        recordEdit(false);
        void loadOrPlanEpisode();
      });
      const disabled = locked || !timeline?.shots?.length;
      appendSafe(headerEl,
        el("div", { class: "nv-title" }, el("strong", null, "视频导演台"), epSel,
          el("button", { class: "nv-save", onClick: () => saveTimelineQuietly(false) })),
        working ? el("div", { class: "nv-tools nv-working", role: "status" },
          el("span", {}, task ? notice(task) : busyStage),
          el("strong", {}, `${task?.pct || busyPct}%`),
          stopControl(task || { batchId, topicId: curTopicId }))
        : el("div", { class: "nv-tools" },
          el("button", { class: "btn", disabled, onClick: () => afterSave(() => runSynthesizeTTS()) }, "合成配音"),
          el("button", { class: "btn btn-primary", disabled, onClick: () => afterSave(runExportMP4) }, "合成视频")),
        el("button", { class: "icon-btn nv-close", title: "关闭导演台", "aria-label": "关闭导演台", onClick: closeStudio }, "×")
      );
      saveLabel();
    };

    const paintStagePane = () => {
      stagePane.querySelector("video")?.pause();
      clear(stagePane);
      const modeSwitch = timeline?.videoPath
        ? el("div", { class: "xhs-studio-layout-seg", style: { alignSelf: "center" } },
            el("button", {
              type: "button",
              class: "pc-xhs-gate-chip" + (previewMode === "canvas" ? " is-active" : ""),
              onClick: () => { stopPlayback(); previewMode = "canvas"; paintStagePane(); },
            }, "实时预览"),
            el("button", {
              type: "button",
              class: "pc-xhs-gate-chip" + (previewMode === "mp4" ? " is-active" : ""),
              onClick: () => { stopPlayback(); previewMode = "mp4"; paintStagePane(); },
            }, "上次成片")
          )
        : null;

      if (previewMode === "mp4" && timeline?.videoPath) {
        const vid = el("video", {
          src: localImg(timeline.videoPath) + `&_t=${encodeURIComponent(timeline.updatedAt || Date.now())}`,
          controls: true,
          playsinline: true,
          class: "pc-nv-preview-video",
        });
        appendSafe(stagePane,
          modeSwitch,
          vid,
          el("button", { class: "pc-link-btn", onClick: () => revealWorkPath({ path: timeline.videoPath }) }, "打开成片目录 ↗")
        );
        return;
      }

      const total = Math.max(1000, Number(timeline?.totalDurationMs || 10000));
      scrubInput = el("input", {
        type: "range", "aria-label": "预览进度",
        min: "0",
        max: String(total),
        step: "16",
        value: String(Math.round(playClockMs)),
        style: { flex: "1", accentColor: "var(--accent)" },
      });
      scrubInput.addEventListener("input", () => {
        playClockMs = Number(scrubInput.value || 0);
        if (timeline?.masterAudioPath && !masterAudioEl.paused) {
          masterAudioEl.currentTime = playClockMs / 1000;
        }
        syncTimeReadout();
        paintCanvasFrame();
      });
      timeReadout = el("span", { class: "mono muted", style: { fontSize: "11.5px", minWidth: "92px", textAlign: "right" } });
      syncTimeReadout();

      const playBtn = el("button", {
        type: "button",
        class: "btn btn-sm btn-primary",
        onClick: () => { void togglePlay(); },
        disabled: !timeline?.shots?.length,
      }, isPlaying ? "暂停" : "▶ 播放");

      appendSafe(stagePane,
        modeSwitch,
        previewCanvas,
        el("div", { class: "row", style: { gap: "8px", alignItems: "center", width: "100%", maxWidth: "340px" } },
          playBtn,
          scrubInput,
          timeReadout
        ),
        el("span", { class: "nv-hint" }, audioEdited ? "声音有改动，重新合成后生效"
          : timeline?.masterAudioPath ? "当前预览含配音" : "静音预览 · 合成配音后可试听")
      );
      paintCanvasFrame();
    };

    const paintShotsPane = () => {
      clear(shotsPane);
      if (!timeline?.shots?.length) {
        shotsPane.appendChild(loading || busyStage
          ? el("div", { class: "muted" }, "正在准备时间轴…")
          : el("button", { class: "btn", onClick: () => loadOrPlanEpisode() }, "重新加载时间轴"));
        return;
      }

      const shots = timeline.shots;
      shotIndex = Math.min(shotIndex, shots.length - 1);
      const jumpTo = (ms) => {
        stopPlayback();
        previewMode = "canvas";
        playClockMs = Math.max(0, ms || 0);
        paintStagePane();
      };
      const selectShot = (index) => {
        shotIndex = index;
        jumpTo(shots[index].startMs);
        paintShotsPane();
      };
      const switchTab = (which) => {
        tab = which;
        shotsPane.scrollTop = 0;
        paintShotsPane();
      };
      const tabButton = (key, name) => el("button", {
        class: tab === key ? "is-active" : "", "aria-pressed": String(tab === key), onClick: () => switchTab(key),
      }, name);
      shotsPane.appendChild(el("div", { class: "nv-tabs" },
        tabButton("shot", "逐镜编辑"), tabButton("all", "全片设置"),
        el("span", {}, `${shots.length} 镜 · ${(timeline.totalDurationMs / 1000 || 0).toFixed(1)} 秒`)));
      const bibleChars = bibleNode?.characters || [];
      const presMode = timeline.config?.presentationMode || videoNode.presentationMode || "webtoon_cinema";

      if (tab === "all") {
        const modeBar = el("div", { class: "nv-panel nv-settings" },
          el("div", { class: "row", style: { gap: "10px", alignItems: "center", flexWrap: "wrap" } },
            el("span", { class: "muted", style: { fontSize: "12px", fontWeight: "600" } }, "画面模式"),
            (() => {
              const sel = el("select", { class: "select select-sm", style: { flex: "1", minWidth: "220px" } },
                ...PRESENTATION_MODE_OPTIONS.map(([v, l]) => el("option", { value: v, selected: presMode === v }, l))
              );
              sel.addEventListener("change", () => {
                videoNode.presentationMode = sel.value;
                if (timeline.config) timeline.config.presentationMode = sel.value;
                recordEdit(false);
                jumpTo(playClockMs);
                void saveTimelineQuietly(false);
              });
              return sel;
            })()
          ),
          (() => {
            const sNode = (state.graph?.nodes || []).find((n) => n.type === "novel_source");
            const scoreIn = el("input", {
              type: "text",
              class: "input",
              value: timeline.scoreDirection || "",
              placeholder: "例如，古琴开场，冲突时加入低音弦乐，结尾渐弱…",
              style: { flex: "1", minWidth: "220px", fontSize: "12px" },
            });
            scoreIn.addEventListener("change", () => {
              timeline.config = extractVideoConfigFromNode(videoNode);
              timeline.scoreDirection = scoreIn.value.trim();
              void saveTimelineQuietly();
            });
            const scoreRow = el("div", { class: "col", style: { gap: "4px" } },
              el("div", { class: "row", style: { gap: "6px", alignItems: "center", justifyContent: "space-between", flexWrap: "wrap" } },
                el("span", { class: "muted", style: { fontSize: "12px", fontWeight: "600" } }, "全片配乐"),
                el("button", {
                  type: "button",
                  class: "btn btn-sm",
                  style: { color: "var(--accent)", fontSize: "11px", padding: "2px 8px" },
                  disabled: Boolean(busyStage),
                  onClick: async () => {
                    if (await confirmModal({
                      title: "重新编排配乐与音效？", message: "AI 将替换全片配乐和各镜头的音效描述，台词保持不变。",
                      confirmText: "重新编排",
                    })) await afterSave(runDirectAudio);
                  },
                }, "✦ AI 编排配乐与音效")
              ),
              scoreIn
            );

            if (bibleNode) {
              const studioNarrBox = buildBibleNarratorVoiceBox(bibleNode, (rerender) => {
                if (bibleNode.narratorMode !== "character") {
                  if (bibleNode.narratorVoiceId) videoNode.narratorVoiceId = bibleNode.narratorVoiceId;
                  if (bibleNode.narratorVoicePrompt) videoNode.narratorVoicePrompt = bibleNode.narratorVoicePrompt;
                  if (bibleNode.narratorAuditionLine) videoNode.narratorAuditionLine = bibleNode.narratorAuditionLine;
                  if (timeline.config) {
                    timeline.config.narratorVoiceId = videoNode.narratorVoiceId;
                    timeline.config.narratorVoicePrompt = videoNode.narratorVoicePrompt;
                    timeline.config.narratorAuditionLine = videoNode.narratorAuditionLine;
                  }
                }
                recordEdit(false);
                void saveTimelineQuietly();
                if (rerender) paintShotsPane();
              }, {
                compact: false,
                getSampleText: () => sNode?.novelText || timeline?.shots?.[0]?.beats?.[0]?.text || "",
              });
              return el("div", { class: "col", style: { gap: "8px" } }, studioNarrBox, scoreRow);
            }

            const narrSel = el("select", { class: "select select-sm", style: { width: "185px" } },
              ...NOVEL_VIDEO_VOICES.map((v) => el("option", { value: v.id, selected: (videoNode.narratorVoiceId || "zh_male_dayi_uranus_bigtts") === v.id }, `🎙️ ${v.name}`))
            );
            narrSel.addEventListener("change", () => {
              videoNode.narratorVoiceId = narrSel.value;
              if (timeline.config) timeline.config.narratorVoiceId = narrSel.value;
              recordEdit(false);
              void saveTimelineQuietly();
            });
            const narrPromptIn = el("input", {
              type: "text",
              class: "input",
              value: videoNode.narratorVoicePrompt || "",
              placeholder: "旁白声线描述（如：28岁低沉磁性男说书人，吐字沉稳克制、富有山村烟火气与悬念感）…",
              style: { flex: "1", minWidth: "220px", fontSize: "12px" },
            });
            narrPromptIn.addEventListener("change", () => {
              videoNode.narratorVoicePrompt = narrPromptIn.value.trim();
              if (timeline.config) timeline.config.narratorVoicePrompt = videoNode.narratorVoicePrompt;
              recordEdit(false);
              void saveTimelineQuietly();
            });
            const audNarrBtn = el("button", {
              type: "button",
              class: "btn btn-sm",
              title: "实时试听当前旁白声线（优先 Seed-Audio-1.5 专属声线，兼容 Seed-TTS-2.0）",
              onClick: () => {
                const firstLine = videoNode.narratorAuditionLine || timeline?.shots?.[0]?.beats?.[0]?.text || "";
                void playVoiceAudition(videoNode.narratorVoiceId || "zh_male_dayi_uranus_bigtts", firstLine, audNarrBtn, {
                  voicePrompt: videoNode.narratorVoicePrompt || "",
                  role: "narrator",
                  audioEngine: videoNode.audioEngine || "auto",
                  speed: videoNode.narratorSpeed || 1.08,
                });
              },
            }, "🔊 试听旁白");
            return el("div", { class: "col", style: { gap: "8px" } },
              el("div", { class: "col", style: { gap: "6px" } },
                el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } },
                  el("span", { class: "muted", style: { fontSize: "12px", fontWeight: "600" } }, "🎙️ 旁白声线："),
                  narrSel,
                  audNarrBtn
                ),
                narrPromptIn
              ),
              scoreRow
            );
          })()
        );
        shotsPane.append(modeBar, el("div", { class: "nv-reset" },
          el("span", {}, "用最新分镜重建时间轴，替换手动修改"),
          el("button", { class: "btn btn-sm", onClick: async () => {
            if (await confirmModal({ title: "重建时间轴？", message: "将按分镜重新生成台词、转场和音效。当前编辑会被替换，已导出的成片保留。", confirmText: "重建时间轴", tone: "warn" })) {
              await afterSave(() => loadOrPlanEpisode(true));
            }
          } }, "重建时间轴")));
        return;
      }

      const strip = el("div", { class: "nv-strip", "aria-label": "选择镜头" },
        ...shots.map((shot, index) => el("button", {
          class: index === shotIndex ? "is-active" : "", "aria-pressed": String(index === shotIndex),
          "aria-label": `第 ${index + 1} 镜`, onClick: () => selectShot(index),
        }, el("img", { src: localImg(shot.imagePath, 160), loading: "lazy", alt: "" }),
        el("span", {}, String(index + 1).padStart(2, "0")))));
      shotsPane.appendChild(strip);
      strip.scrollLeft = stripOffset;
      strip.addEventListener("scroll", () => { stripOffset = strip.scrollLeft; });
      const active = strip.children[shotIndex];
      if (active.offsetLeft < strip.scrollLeft || active.offsetLeft + active.offsetWidth > strip.scrollLeft + strip.clientWidth) {
        strip.scrollLeft = active.offsetLeft - (strip.clientWidth - active.offsetWidth) / 2;
      }
      const sh = shots[shotIndex];
      const sIdx = shotIndex;
      {
        const curTrans = canonicalTransitionJS(sh.cameraPreset, presMode, sIdx);
        const transSel = el("select", { class: "select select-sm", style: { width: "176px" }, title: "进入本页漫画时的转场方式" },
          ...TRANSITION_PRESET_OPTIONS.map(([v, l]) => el("option", { value: v, selected: curTrans === v }, l))
        );
        transSel.addEventListener("change", () => {
          sh.cameraPreset = transSel.value;
          jumpTo((sh.startMs || 0) - 360);
          void saveTimelineQuietly(false);
        });

        const atmosSel = el("select", { class: "select select-sm", style: { width: "126px" } },
          ...ATMOSPHERE_OPTIONS.filter(([k]) => k !== "auto").map(([v, l]) => el("option", { value: v, selected: sh.atmosphere === v }, l))
        );
        atmosSel.addEventListener("change", () => {
          sh.atmosphere = atmosSel.value;
          jumpTo(sh.startMs);
          void saveTimelineQuietly();
        });

        const foleyIn = el("input", {
          type: "text",
          class: "input",
          value: sh.sceneFoley || "",
          placeholder: "例如，雨打屋檐，木门轻响…",
          style: { fontSize: "12px" },
        });
        foleyIn.addEventListener("change", () => {
          sh.sceneFoley = foleyIn.value.trim();
          void saveTimelineQuietly();
        });

        const beatsCol = el("div", { class: "col", style: { gap: "8px", marginTop: "4px" } });
        (sh.beats || []).forEach((bt, bIdx) => {
          const speakerSel = el("select", { class: "select select-sm", style: { width: "136px", fontWeight: "600" } },
            el("option", { value: "narrator", selected: bt.speakerRole !== "character" }, "旁白"),
            ...bibleChars.map((ch) => el("option", {
              value: `char:${ch.id}`,
              selected: bt.speakerRole === "character" && (bt.characterId === ch.id || bt.characterName === ch.name),
            }, `${ch.name || "角色"}`)),
            bt.speakerRole === "character" && bt.characterName && !bibleChars.some((c) => c.id === bt.characterId || c.name === bt.characterName)
              ? el("option", { value: `custom:${bt.characterName}`, selected: true }, `${bt.characterName}`)
              : null
          );
          speakerSel.addEventListener("change", () => {
            const v = speakerSel.value;
            if (v === "narrator") {
              bt.speakerRole = "narrator";
              bt.characterId = "";
              bt.characterName = "";
              bt.voiceId = videoNode.narratorVoiceId || "zh_male_dayi_uranus_bigtts";
            } else if (v.startsWith("char:")) {
              const cid = v.slice(5);
              const ch = bibleChars.find((c) => c.id === cid);
              bt.speakerRole = "character";
              bt.characterId = cid;
              bt.characterName = ch?.name || "角色";
              if (ch?.voiceId) bt.voiceId = ch.voiceId;
            }
            bt.audioPath = "";
            paintShotsPane();
            void saveTimelineQuietly();
          });

          const textTa = el("textarea", {
            class: "textarea",
            rows: "2",
            style: { minHeight: "48px", fontSize: "12.5px", lineHeight: "1.5" },
            placeholder: "输入旁白或对白…", "aria-label": "台词",
          });
          textTa.value = bt.text || "";
          textTa.addEventListener("input", () => {
            bt.text = textTa.value;
            bt.audioPath = "";
          });
          textTa.addEventListener("change", () => { void saveTimelineQuietly(); });

          const tone = el("select", { class: "select select-sm", "aria-label": "演绎语气" },
            ...[["tension", "叙事"], ["hook", "引入"], ["cold", "冷静"], ["climax", "激昂"], ["cliffhanger", "悬念"]]
              .map(([value, label]) => el("option", { value, selected: bt.emotionTag === value }, label)));
          tone.onchange = () => {
            bt.emotionTag = tone.value;
            bt.audioPath = "";
            void saveTimelineQuietly();
          };
          const move = (step) => {
            const dest = bIdx + step;
            [sh.beats[dest], sh.beats[bIdx]] = [bt, sh.beats[dest]];
            paintShotsPane();
            void saveTimelineQuietly();
          };
          const tool = (label, icon, action, disabled = false) => el("button", {
            type: "button", title: label, "aria-label": label, disabled, onClick: action,
          }, icon);
          speakerSel.setAttribute("aria-label", "说话人");
          beatsCol.appendChild(el("div", { class: "nv-line" },
            el("div", { class: "nv-line-row" }, speakerSel, tone,
              el("div", { class: "nv-line-tools" },
                tool("上移台词", "↑", () => move(-1), !bIdx),
                tool("下移台词", "↓", () => move(1), bIdx === sh.beats.length - 1),
                tool("删除台词", "×", () => {
                  sh.beats.splice(bIdx, 1);
                  paintShotsPane();
                  void saveTimelineQuietly();
                }, sh.beats.length === 1))),
            textTa));
        });

        beatsCol.appendChild(el("button", {
          type: "button",
          class: "pc-link-btn",
          style: { alignSelf: "flex-start" },
          onClick: () => {
            sh.beats = sh.beats || [];
            sh.beats.push({
              id: `bt_${sIdx + 1}_${Date.now().toString(36).slice(-4)}`,
              speakerRole: "narrator",
              voiceId: videoNode.narratorVoiceId || "zh_male_dayi_uranus_bigtts",
              emotionTag: "tension",
              text: "",
              speed: 1.02,
              pauseAfterSec: 0.4,
            });
            paintShotsPane();
            void saveTimelineQuietly();
            const inputs = shotsPane.querySelectorAll(".nv-line textarea");
            inputs[inputs.length - 1]?.focus();
          },
        }, "＋ 添加台词"));

        const field = (label, input) => el("label", { class: "nv-field" }, el("span", {}, label), input);
        shotsPane.appendChild(el("article", { class: "nv-panel" },
          el("div", { class: "nv-shot-head" },
            el("strong", {}, `第 ${sIdx + 1} 镜`),
            el("span", {}, `${((sh.startMs || 0) / 1000).toFixed(1)} – ${((sh.endMs || 0) / 1000).toFixed(1)} 秒`),
            el("div", { class: "nv-step" },
              el("button", { disabled: !sIdx, onClick: () => selectShot(sIdx - 1), "aria-label": "上一镜" }, "‹"),
              el("button", { disabled: sIdx === shots.length - 1, onClick: () => selectShot(sIdx + 1), "aria-label": "下一镜" }, "›"))),
          el("div", { class: "nv-pair" }, field("转场", transSel), field("氛围", atmosSel)),
          field("环境与动作音效", foleyIn),
          el("section", { class: "nv-lines" }, el("strong", {}, "旁白与对白"), beatsCol)
        ));
      }
    };

    const paintAll = () => {
      if (closed) return;
      paintHeader();
      paintStagePane();
      paintShotsPane();
    };

    activeVideoStudio = {
      batchId,
      isWorking: (id) => batchId === id && !!busyStage,
      onProgress: paintHeader,
      close: closeStudio,
    };

    paintAll();
    await loadOrPlanEpisode(false);
  }

  // ==================== Node 5: Motion-Comic Video Node Body ====================
  function renderNovelVideoNodeBody(node) {
    const cleanNode = normalizeNovelVideoNode(node);
    Object.assign(node, cleanNode);

    const wrap = el("div", { class: "col pc-xhs-node-body pc-novel-node-body", style: { gap: "8px" } });
    const dirNode = findUpstreamDirectorNode(node);
    const bibleNode = findUpstreamBibleNode(dirNode);
    const batchId = String(dirNode?.batchId || "");
    watchBatch(batchId);
    const live = batchId ? xhsBatch?.getBatchDetail?.(batchId) : null;
    if (batchId && !live && xhsBatch?.refreshBatchDetail) {
      xhsBatch.refreshBatchDetail(batchId, true).then((d) => { if (d) renderWorkspace(); });
    }
    const items = (live?.batch?.items || []).filter((it) => it.enabled !== false);
    const readyItems = items.filter((it) => it.status === "done" || it.status === "partial" || it.planSlides?.some((slide) => slide.imageId));
    const doneVideoItems = items.filter((it) => it.videoPath);

    const volcReady = Boolean(cachedVideoEnv?.volcConfigured);
    const arkReady = Boolean(cachedVideoEnv?.arkConfigured);
    const keyBar = el("div", {
      class: "row",
      style: {
        justifyContent: "space-between",
        alignItems: "center",
        gap: "6px",
        padding: "6px 9px",
        borderRadius: "8px",
        background: volcReady ? "rgba(46, 125, 91, 0.07)" : "rgba(181, 83, 47, 0.08)",
        border: `1px solid ${volcReady ? "rgba(46, 125, 91, 0.25)" : "rgba(181, 83, 47, 0.28)"}`,
        fontSize: "11.5px",
      },
    },
      el("span", { style: { fontWeight: "600", color: volcReady ? "#25694b" : "var(--accent)" } },
        arkReady
          ? "●  Seed-Audio-1.5 已就绪"
          : (volcReady ? "🎙️ 火山 Seed-TTS 2.0 已就绪" : "🔑 待配置火山方舟 / 豆包语音密钥")
      ),
      el("button", {
        type: "button",
        class: "pc-link-btn",
        onClick: () => openVolcApiKeyModal({ onSaved: () => renderWorkspace() }),
      }, volcReady ? "设置" : "填入密钥 →")
    );

    const engineSel = el("select", { class: "select select-sm" },
      ...AUDIO_ENGINE_OPTIONS.map(([v, l]) => el("option", { value: v, selected: (node.audioEngine || "auto") === v }, l))
    );
    engineSel.addEventListener("change", () => {
      node.audioEngine = engineSel.value;
      recordEdit(false);
    });

    const presSel = el("select", { class: "select select-sm" },
      ...PRESENTATION_MODE_OPTIONS.map(([v, l]) => el("option", { value: v, selected: (node.presentationMode || "webtoon_cinema") === v }, l))
    );
    presSel.addEventListener("change", () => {
      node.presentationMode = presSel.value;
      recordEdit(false);
    });

    const bgmSel = el("select", { class: "select select-sm", style: { flex: "1" } },
      ...BGM_MOOD_OPTIONS.map(([v, l]) => el("option", { value: v, selected: (node.bgmMood || "auto") === v }, l))
    );
    bgmSel.addEventListener("change", () => {
      node.bgmMood = bgmSel.value;
      recordEdit(true);
    });

    const bgmPromptIn = (node.bgmMood || "auto") !== "none"
      ? (() => {
          const inp = el("input", {
            type: "text",
            class: "input",
            value: node.bgmPrompt || "",
            placeholder: (node.bgmMood || "auto") === "auto"
              ? "选填：留空由 AI 按每集剧情自由配器；也可手写如「苍凉洞箫+古琴+低音大提琴」"
              : "选填：补充乐器或情绪细节（如「加二胡独奏与克制低音鼓点」）",
            style: { width: "100%", fontSize: "11px", padding: "4px 8px", marginTop: "4px" },
          });
          inp.addEventListener("input", () => {
            node.bgmPrompt = inp.value;
          });
          inp.addEventListener("change", () => {
            node.bgmPrompt = inp.value.trim();
            recordEdit(false);
          });
          return inp;
        })()
      : null;

    const atmosSel = el("select", { class: "select select-sm", style: { flex: "1" } },
      ...ATMOSPHERE_OPTIONS.map(([v, l]) => el("option", { value: v, selected: (node.atmosphereMode || "auto") === v }, l))
    );
    atmosSel.addEventListener("change", () => {
      node.atmosphereMode = atmosSel.value;
      recordEdit(false);
    });

    const subSel = el("select", { class: "select select-sm" },
      ...SUBTITLE_STYLE_OPTIONS.map(([v, l]) => el("option", { value: v, selected: (node.subtitleStyle || "none") === v }, l))
    );
    subSel.addEventListener("change", () => {
      node.subtitleStyle = subSel.value;
      recordEdit(false);
    });

    const narrVoiceSel = el("select", { class: "select select-sm", style: { flex: "1", minWidth: "120px" } },
      ...NOVEL_VIDEO_VOICES.map((v) => el("option", { value: v.id, selected: (node.narratorVoiceId || "zh_male_dayi_uranus_bigtts") === v.id }, `🎙️ ${v.name}`))
    );
    narrVoiceSel.addEventListener("change", () => {
      node.narratorVoiceId = narrVoiceSel.value;
      recordEdit(false);
    });

    const narrPromptIn = el("input", {
      type: "text",
      class: "input",
      value: node.narratorVoicePrompt || "",
      placeholder: "AI 设计或手写旁白声线描述（如：28岁低沉磁性男说书人，沉稳克制带悬念）…",
      style: { width: "100%", fontSize: "11.5px", padding: "4px 8px" },
    });
    narrPromptIn.addEventListener("input", () => {
      node.narratorVoicePrompt = narrPromptIn.value;
    });
    narrPromptIn.addEventListener("change", () => {
      node.narratorVoicePrompt = narrPromptIn.value.trim();
      recordEdit(false);
    });

    const aiNarrNodeBtn = el("button", {
      type: "button",
      class: "btn btn-sm",
      style: { padding: "2px 7px", fontSize: "11px", color: "var(--accent)", flexShrink: "0" },
      title: "根据当前小说题材、年代与视角，由 AI 自动设计最契合的旁白声线与试听词",
      onClick: async () => {
        const orig = aiNarrNodeBtn.textContent;
        aiNarrNodeBtn.disabled = true;
        aiNarrNodeBtn.textContent = "⏳…";
        try {
          const sNode = (state.graph?.nodes || []).find((n) => n.type === "novel_source");
          const res = await aiDesignNovelVoices({
            target: "narrator",
            bible: buildBiblePayloadFromNode(bibleNode),
            sampleText: sNode?.novelText || "",
            currentNarratorVoiceId: node.narratorVoiceId || "",
            currentNarratorVoicePrompt: node.narratorVoicePrompt || "",
          });
          if (res?.narrator) {
            if (res.narrator.voiceId) {
              node.narratorVoiceId = res.narrator.voiceId;
              narrVoiceSel.value = res.narrator.voiceId;
            }
            if (res.narrator.voicePrompt) {
              node.narratorVoicePrompt = res.narrator.voicePrompt;
              narrPromptIn.value = res.narrator.voicePrompt;
            }
            if (res.narrator.auditionLine) {
              node.narratorAuditionLine = res.narrator.auditionLine;
            }
            recordEdit(false);
            toast(`✨ 已设计旁白声线：${res.narrator.reason || res.narrator.voicePrompt.slice(0, 22)}`);
          }
        } catch (e) {
          toast(e?.message || "AI 设计旁白声线失败");
        } finally {
          aiNarrNodeBtn.disabled = false;
          aiNarrNodeBtn.textContent = orig;
        }
      },
    }, "✨ AI设计");

    const audNarrNodeBtn = el("button", {
      type: "button",
      class: "btn btn-sm",
      style: { padding: "2px 7px", fontSize: "11px", flexShrink: "0" },
      title: "实时试听当前旁白声线",
      onClick: () => {
        const sNode = (state.graph?.nodes || []).find((n) => n.type === "novel_source");
        const fallbackExcerpt = String(sNode?.novelText || "").split(/[。\n！？]/).find((x) => x.trim().length >= 8) || "";
        const sampleLine = node.narratorAuditionLine || (fallbackExcerpt ? `${fallbackExcerpt.trim().slice(0, 34)}。` : "");
        void playVoiceAudition(node.narratorVoiceId || "zh_male_dayi_uranus_bigtts", sampleLine, audNarrNodeBtn, {
          voicePrompt: node.narratorVoicePrompt || "",
          role: "narrator",
          audioEngine: node.audioEngine || "auto",
          speed: node.narratorSpeed || 1.08,
        });
      },
    }, "🔊 试听");

    const sNodeForNarr = (state.graph?.nodes || []).find((n) => n.type === "novel_source");
    const narrVoiceBox = bibleNode
      ? buildBibleNarratorVoiceBox(bibleNode, (rerender) => {
          if (bibleNode.narratorMode !== "character") {
            if (bibleNode.narratorVoiceId) node.narratorVoiceId = bibleNode.narratorVoiceId;
            if (bibleNode.narratorVoicePrompt) node.narratorVoicePrompt = bibleNode.narratorVoicePrompt;
            if (bibleNode.narratorAuditionLine) node.narratorAuditionLine = bibleNode.narratorAuditionLine;
          }
          recordEdit(Boolean(rerender));
          persistCanvasQuietly(false);
        }, {
          compact: true,
          getSampleText: () => sNodeForNarr?.novelText || "",
        })
      : el("div", {
          class: "col",
          style: { gap: "5px", padding: "7px 8px", borderRadius: "8px", background: "var(--paper)", border: "1px solid var(--line)" },
        },
          el("div", { class: "row", style: { gap: "5px", alignItems: "center" } },
            el("span", { class: "muted", style: { fontSize: "11px", fontWeight: "600", flexShrink: "0" } }, "🎙️ 旁白："),
            narrVoiceSel,
            aiNarrNodeBtn,
            audNarrNodeBtn
          ),
          narrPromptIn
        );

    const lockedChars = (bibleNode?.characters || []).length;
    const dlgChk = el("input", {
      type: "checkbox",
      checked: node.dialogueEnabled !== false,
      onChange: () => {
        node.dialogueEnabled = dlgChk.checked;
        recordEdit(false);
      },
    });
    const dlgRow = el("label", {
      class: "row",
      style: { gap: "6px", alignItems: "center", fontSize: "11.5px", cursor: "pointer" },
    },
      dlgChk,
      el("span", null, `🎭 多角色对白 + 场景拟音交错演播${lockedChars ? `（已联动圣经 ${lockedChars} 名角色）` : ""}`)
    );

    let selectedEp = readyItems.find((x) => x.id === node.selectedTopicId) || readyItems[0] || null;
    if (selectedEp) node.selectedTopicId = selectedEp.id;

    let epRow = null;
    if (readyItems.length > 0) {
      const epSel = el("select", { class: "select select-sm", style: { flex: "1", minWidth: "0" } },
        ...readyItems.map((it, idx) => el("option", { value: it.id, selected: selectedEp?.id === it.id },
          `E${idx + 1} · ${(it.topic || "分集").slice(0, 15)}${it.videoPath ? ` ✓(${it.videoDurationSec || ""}s)` : ""}`
        ))
      );
      epSel.addEventListener("change", () => {
        node.selectedTopicId = epSel.value;
        recordEdit(true);
      });
      epRow = el("div", { class: "row", style: { gap: "6px", alignItems: "center" } },
        el("span", { class: "muted", style: { fontSize: "11.5px", flexShrink: "0" } }, `成片 ${doneVideoItems.length} / ${readyItems.length}`),
        epSel
      );
    } else {
      epRow = el("div", { class: "muted", style: { fontSize: "11.5px", padding: "4px 2px" } },
        dirNode ? "在「分镜审稿与出图」完成配图后，即可合成视频。" : "请连接「分镜审稿与出图」节点。"
      );
    }

    let activeBusy = selectedEp && busyByKey.get(`${batchId}:${selectedEp.id}`);
    if (!activeBusy && batchId) {
      for (const [k, v] of busyByKey.entries()) {
        if (k.startsWith(batchId + ":")) {
          activeBusy = v;
          break;
        }
      }
    }
    const busyBox = activeBusy
      ? el("div", { class: "col", style: { gap: "4px", padding: "7px 9px", borderRadius: "8px", background: "var(--paper)", border: "1px solid var(--line)" } },
          el("div", { class: "row", style: { justifyContent: "space-between", fontSize: "11.5px" } },
            el("span", { class: "nv-stage-label", title: notice(activeBusy) }, notice(activeBusy)),
            el("span", { class: "mono muted" }, `${activeBusy.pct || 0}%`),
            stopControl(activeBusy)
          ),
          el("div", { class: "pc-xhs-progress-track" },
            el("div", { class: "pc-xhs-progress-fill", style: { width: `${Math.min(100, Math.max(5, activeBusy.pct || 8))}%` } })
          )
        )
      : null;

    let videoThumbBox = null;
    if (selectedEp?.videoPath && !activeBusy) {
      const stamp = renderStampByKey.get(`${batchId}:${selectedEp.id}`) || live?.batch?.updatedAt || selectedEp.videoDurationSec || "";
      const videoSrc = localImg(selectedEp.videoPath) + (stamp ? `&_t=${encodeURIComponent(String(stamp))}` : "");
      videoThumbBox = el("div", { class: "col", style: { gap: "5px", padding: "7px", borderRadius: "8px", background: "var(--paper)", border: "1px solid var(--line)" } },
        el("video", {
          src: videoSrc,
          controls: true,
          preload: "metadata",
          style: { width: "100%", maxHeight: "210px", borderRadius: "6px", background: "#121215" },
        }),
        el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", fontSize: "11px" } },
          el("span", { class: "muted mono" }, `✓ 1080×1920 @ 60fps · ${selectedEp.videoDurationSec || ""}s`),
          el("button", {
            type: "button",
            class: "pc-link-btn",
            onClick: () => revealWorkPath({ path: selectedEp.videoPath }),
          }, "📂 打开视频目录")
        )
      );
    }

    const actions = el("div", { class: "nv-actions" },
      el("button", {
        type: "button", class: "btn btn-primary",
        disabled: !!activeBusy || !selectedEp,
        title: selectedEp?.videoPath ? "重新合成本集，保留上次成片" : "自动合成配音并导出本集 MP4",
        onClick: () => { void renderOneEpisodeMP4(node, batchId, selectedEp.id); },
      }, "合成视频"),
      el("button", {
        type: "button", class: "btn",
        disabled: !!activeBusy || !selectedEp,
        onClick: () => { void openNovelVideoStudioModal(node, selectedEp.id); },
      }, "打开视频导演台")
    );
    const extras = el("div", { class: "nv-extras" },
      readyItems.length > 1 ? el("button", {
        type: "button", class: "pc-link-btn", disabled: !!activeBusy,
        onClick: () => { void batchRenderAllReadyEpisodes(node, batchId, readyItems); },
      }, `批量合成 · ${readyItems.length} 集`) : null,
      typeof onOpenSeriesTheater === "function" ? el("button", {
        type: "button", class: "pc-link-btn",
        onClick: () => { void onOpenSeriesTheater({ initialBatchId: batchId, initialTopicId: selectedEp?.id || "" }); },
      }, "全书成片检阅") : null
    );

    const engShort = (node.audioEngine || "auto") === "seed_tts_2_0" ? "TTS2.0" : "Seed-Audio";
    const presShort = (node.presentationMode || "webtoon_cinema") === "page_spotlight" ? "整页稳态" : "60fps长卷";
    const subShort = (node.subtitleStyle || "none") === "none" ? "原漫无字幕" : "烧录字幕";
    const advVideoDrawer = buildNodeAdvancedDrawer(
      node.id,
      "音画参数",
      `${engShort} · ${presShort} · ${subShort}`,
      () => { if (typeof drawEdges === "function") drawEdges(); },
      el("label", { class: "pc-xhs-field" },
        el("span", null, "🎭 有声演播引擎"),
        engineSel
      ),
      el("label", { class: "pc-xhs-field" },
        el("span", null, "📜 60fps 画面演播与转场方式（不裁切原漫文字）"),
        presSel
      ),
      dlgRow,
      el("label", { class: "pc-xhs-field" },
        el("span", null, "✨ 2.5D 前景动态氛围"),
        atmosSel
      ),
      el("label", { class: "pc-xhs-field" },
        el("span", null, "💬 字幕模式（原图自带气泡文字默认不烧录）"),
        subSel
      )
    );

    appendSafe(wrap,
      keyBar,
      narrVoiceBox,
      el("label", { class: "pc-xhs-field" },
        el("span", null, "配乐基调"),
        bgmSel,
        bgmPromptIn
      ),
      epRow,
      busyBox,
      actions,
      extras,
      videoThumbBox,
      advVideoDrawer
    );
    return [wrap];
  }

  function getBatchVideoBusyState(batchId) {
    if (!batchId) return null;
    for (const [k, v] of busyByKey.entries()) {
      if (k.startsWith(batchId + ":")) {
        return { busy: true, key: k, pct: Number(v.pct || 0), stage: notice(v), stopping: !!v.stopping };
      }
    }
    return null;
  }

  return {
    renderNovelVideoNodeBody,
    openNovelVideoStudioModal,
    getBatchVideoBusyState,
    dispose: () => {
      disposed = true;
      unsubscribe();
      for (const watch of watched.values()) clearTimeout(watch.timer);
      watched.clear();
    },
  };
}
