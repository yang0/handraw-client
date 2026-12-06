import { api, clear, closeModal, el, localImg, onEvent, showModal, toast } from "../api.js";
import { revealWorkPath } from "../lightbox.js";
import { createTextModelPicker } from "../skills-ui.js";

export const NOVEL_VIDEO_VOICES = [
  {
    id: "zh_male_dayi_saturn_bigtts",
    name: "大壹 2.0（默认旁白）",
    category: "narrator",
    desc: "沉稳冷峻、极具穿透力与悬念张力的王牌说书男声",
    sampleText: "大雪封宫的第三夜……所有人都以为，他是来赐死我的。",
  },
  {
    id: "zh_female_vv_uranus_bigtts",
    name: "云舟 2.0（清冷女旁白）",
    category: "narrator",
    desc: "清冷克制、电影独白感强的叙事女声，适合女主第一人称视角",
    sampleText: "三年前我亲手折断他的青玉簪——如今，他成了权倾朝野的掌印。",
  },
  {
    id: "zh_male_m191_uranus_bigtts",
    name: "冷峻权臣 · 墨辰",
    category: "male",
    desc: "低沉压迫感青年男声，适合冷面男主、摄政王、高冷剑修",
    sampleText: "娘娘可知……满朝文武，联名请斩你全族？！",
  },
  {
    id: "zh_male_qingshuang",
    name: "清爽少年 · 凌风",
    category: "male",
    desc: "干净利落的少年青年音，适合成长型男主、少年侠客",
    sampleText: "这一局还没到终盘——谁输谁赢，现在下定论太早了！",
  },
  {
    id: "zh_female_wanwanxiaohe_moon_bigtts",
    name: "清丽女主 · 清秋",
    category: "female",
    desc: "咬字细腻有韧劲的青年女声，适合清醒大女主、古风女角",
    sampleText: "这半截青玉断簪我留了三年……你若不信，便烧了它。",
  },
  {
    id: "zh_female_warm",
    name: "温柔治愈 · 晚吟",
    category: "female",
    desc: "温润细腻、情绪感染力强，适合白月光、虐心独白或温婉配角",
    sampleText: "风雪这么大……你手上的伤，怎么还在流血？",
  },
  {
    id: "zh_male_yuanboxiaoshu_moon_bigtts",
    name: "深沉枭雄 · 玄冥",
    category: "character",
    desc: "厚重威严中老年/反派低音，适合掌门、老怪、帝王或幕后反派",
    sampleText: "呵……区区蝼蚁，也敢在本座面前妄谈天命？！",
  },
  {
    id: "zh_female_shuangkuaisisi_moon_bigtts",
    name: "灵动少女 · 小昭",
    category: "female",
    desc: "清脆鲜活少女音，适合师妹、侍女、古灵精怪配角",
    sampleText: "不好啦！殿外朱雀长廊——有三千铁骑破门杀进来了！",
  },
];

const CAMERA_PRESET_OPTIONS = [
  ["guided_panels", "🎞️ 多格逐镜导览（Guided View）"],
  ["crash_push", "⚡ 开场急推聚焦（Hook）"],
  ["whip_dialogue", "↔️ 对峙正反打横摇"],
  ["parallax_drift", "🌊 2.5D 宽幅巡礼"],
  ["impact_hit", "💥 反转震屏闪白"],
  ["focus_rise", "⬆️ 仰摇递进揭示"],
  ["cliffhanger_pull", "🌑 断章缓拉暗角"],
];

const BGM_MOOD_OPTIONS = [
  ["palace_suspense", "🏮 古风悬疑（低音弦与空灵泛音）"],
  ["epic_tension", "⚔️ 燃战对峙（脉冲张力弦垫）"],
  ["warm_melancholy", "🍂 凄美叙事（温润泛音留白）"],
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
  ["cinema_safe", "🎬 漫剧安全区字幕 + 角色朱砂名签（推荐）"],
  ["minimal", "📝 极简纯净字幕（无顶部钩子标）"],
  ["none", "🚫 不烧录字幕（仅导出外部 .srt）"],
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

export function normalizeNovelVideoNode(n) {
  const narr = String(n?.narratorVoiceId || "zh_male_dayi_saturn_bigtts").trim() || "zh_male_dayi_saturn_bigtts";
  const spd = Number(n?.narratorSpeed);
  return {
    ...n,
    type: "novel_video",
    title: n?.title || "5. 漫剧视频合成",
    narratorVoiceId: narr,
    narratorSpeed: Number.isFinite(spd) && spd >= 0.7 && spd <= 1.4 ? spd : 1.03,
    dialogueEnabled: n?.dialogueEnabled !== false,
    bgmMood: BGM_MOOD_OPTIONS.some(([k]) => k === n?.bgmMood) ? n.bgmMood : "palace_suspense",
    bgmVolume: Number.isFinite(Number(n?.bgmVolume)) ? Math.max(0, Math.min(1, Number(n.bgmVolume))) : 0.24,
    sfxEnabled: n?.sfxEnabled !== false,
    atmosphereMode: ATMOSPHERE_OPTIONS.some(([k]) => k === n?.atmosphereMode) ? n.atmosphereMode : "auto",
    subtitleStyle: SUBTITLE_STYLE_OPTIONS.some(([k]) => k === n?.subtitleStyle) ? n.subtitleStyle : "cinema_safe",
    scriptModelRef: String(n?.scriptModelRef || ""),
    autoRenderOnBatch: n?.autoRenderOnBatch !== false,
    selectedTopicId: String(n?.selectedTopicId || ""),
  };
}

export function extractVideoConfigFromNode(vNode) {
  const clean = normalizeNovelVideoNode(vNode || {});
  return {
    narratorVoiceId: clean.narratorVoiceId,
    narratorSpeed: clean.narratorSpeed,
    dialogueEnabled: clean.dialogueEnabled !== false,
    bgmMood: clean.bgmMood || "palace_suspense",
    bgmVolume: clean.bgmVolume ?? 0.24,
    sfxEnabled: clean.sfxEnabled !== false,
    atmosphereMode: clean.atmosphereMode || "auto",
    subtitleStyle: clean.subtitleStyle || "cinema_safe",
    scriptModelRef: clean.scriptModelRef || "",
    fps: 30,
    width: 1080,
    height: 1920,
  };
}

export async function playVoiceAudition(voiceId, sampleText = "", btnEl = null) {
  const env = await ensureVideoEnvConfig();
  if (!env?.volcConfigured) {
    openVolcApiKeyModal({
      onSaved: () => {
        void playVoiceAudition(voiceId, sampleText, btnEl);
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
      voiceId: voiceId || "zh_male_dayi_saturn_bigtts",
      text: sampleText || "",
      speed: 1.02,
    });
    if (res?.audioPath) {
      if (sharedAuditionAudio) {
        try { sharedAuditionAudio.pause(); } catch {}
      }
      sharedAuditionAudio = new Audio(localImg(res.audioPath) + `&_t=${Date.now()}`);
      await sharedAuditionAudio.play();
      toast(`🔊 正在试听音色：${voiceId}`);
    }
  } catch (err) {
    toast(err?.message || "试听失败，请检查火山引擎 API Key 与音色权限");
  } finally {
    if (btnEl) {
      btnEl.disabled = false;
      btnEl.textContent = origLabel || "🔊 试听";
    }
  }
}

export function openVolcApiKeyModal({ onSaved = null } = {}) {
  const keyIn = el("input", {
    type: "password",
    class: "input mono",
    placeholder: "粘贴火山引擎豆包语音 Seed-TTS 2.0 的 X-Api-Key…",
    style: { width: "100%" },
  });
  const statusEl = el("div", { class: "muted", style: { fontSize: "12px", lineHeight: "1.55" } },
    "密钥将加密存储在系统凭据管理器（Windows 凭据库 / macOS 钥匙串），绝不明文写入配置文件。对应火山引擎 Seed-TTS 2.0 单向流接口（X-Api-Resource-Id: seed-tts-2.0）。"
  );
  const saveBtn = el("button", { type: "button", class: "btn btn-primary" }, "保存并验证");
  const testBtn = el("button", { type: "button", class: "btn" }, "🔊 试听大壹 2.0");
  const clearBtn = el("button", { type: "button", class: "btn" }, "清除已存密钥");

  void ensureVideoEnvConfig(true).then((env) => {
    if (env?.volcConfigured) {
      statusEl.textContent = `当前状态：✓ 已配置火山语音密钥（来源：${env.volcSource === "env" ? "环境变量 VOLC_API_KEY" : "系统安全凭据库"}）`;
      statusEl.style.color = "var(--accent)";
    }
  });

  saveBtn.addEventListener("click", async () => {
    const val = keyIn.value.trim();
    if (!val) {
      toast("请先输入火山引擎 API Key");
      return;
    }
    saveBtn.disabled = true;
    try {
      await api("POST", "/api/canvas/novel/video/secret", { apiKey: val });
      await ensureVideoEnvConfig(true);
      closeModal();
      toast("✓ 已保存火山引擎语音合成密钥");
      if (typeof onSaved === "function") onSaved();
    } catch (e) {
      toast(e?.message || "保存密钥失败");
    } finally {
      saveBtn.disabled = false;
    }
  });

  testBtn.addEventListener("click", async () => {
    const val = keyIn.value.trim();
    if (val) {
      try {
        await api("POST", "/api/canvas/novel/video/secret", { apiKey: val });
        await ensureVideoEnvConfig(true);
      } catch (e) {
        toast(e?.message || "保存密钥失败");
        return;
      }
    }
    await playVoiceAudition("zh_male_dayi_saturn_bigtts", "", testBtn);
  });

  clearBtn.addEventListener("click", async () => {
    try {
      await api("POST", "/api/canvas/novel/video/secret", { clear: true });
      await ensureVideoEnvConfig(true);
      toast("已清除系统凭据库中的火山引擎密钥");
      if (typeof onSaved === "function") onSaved();
      closeModal();
    } catch (e) {
      toast(e?.message || "清除失败");
    }
  });

  const body = el("div", { class: "col", style: { gap: "10px", minWidth: "min(460px, 86vw)" } },
    statusEl,
    el("label", { class: "pc-xhs-field" },
      el("span", null, "🔑 火山引擎 Seed-TTS 2.0 API Key (X-Api-Key)"),
      keyIn
    )
  );
  showModal("配置火山引擎语音合成 (Seed-TTS 2.0)", body, [
    clearBtn,
    testBtn,
    el("button", { type: "button", class: "btn", onClick: closeModal }, "关闭"),
    saveBtn,
  ]);
  requestAnimationFrame(() => keyIn.focus());
}

/**
 * Renders a compact character voice binding row inside Novel Bible character cards (#340):
 * locks a consistent Volcengine speaker ID across all chapters of the novel!
 */
export function buildCharacterVoicePickerRow(charItem, onChange) {
  const curVoice = String(charItem?.voiceId || "").trim();
  const isCustom = Boolean(curVoice && !NOVEL_VIDEO_VOICES.some((v) => v.id === curVoice));
  const sel = el("select", {
    class: "select select-sm",
    style: { flex: "1", minWidth: "150px", fontSize: "11.5px", padding: "3px 6px" },
    title: "为该角色绑定专属配音音色（多角色漫剧视频演播与跨章连载自动继承）",
  },
    el("option", { value: "", selected: !curVoice }, "🤖 按人设自动分配专属音色"),
    ...NOVEL_VIDEO_VOICES.map((v) => el("option", {
      value: v.id,
      selected: curVoice === v.id,
    }, `🎙️ ${v.name}`)),
    el("option", { value: "__custom__", selected: isCustom }, isCustom ? `自定义音色：${curVoice}` : "✏️ 输入自定义火山 Speaker ID…")
  );

  sel.addEventListener("change", () => {
    if (sel.value === "__custom__") {
      const entered = window.prompt("请输入火山引擎 Seed-TTS 2.0 音色 Speaker ID（如 zh_male_dayi_saturn_bigtts）：", curVoice || "");
      if (entered && entered.trim()) {
        charItem.voiceId = entered.trim();
      }
      if (typeof onChange === "function") onChange();
      return;
    }
    charItem.voiceId = sel.value;
    if (typeof onChange === "function") onChange();
  });

  const audBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    style: { padding: "2px 7px", fontSize: "11px", flexShrink: "0" },
    title: "试听该角色的绑定配音音色",
    onClick: (ev) => {
      ev.stopPropagation();
      const targetVoice = charItem.voiceId || (String(charItem.roleTag || "").includes("女") ? "zh_female_wanwanxiaohe_moon_bigtts" : "zh_male_m191_uranus_bigtts");
      const line = charItem.name
        ? `我是${charItem.name}……这一局，还没到终盘！`
        : "";
      void playVoiceAudition(targetVoice, line, audBtn);
    },
  }, "🔊 试听");

  return el("div", { class: "row", style: { gap: "6px", alignItems: "center", width: "100%" } },
    el("span", { class: "muted", style: { fontSize: "11px", flexShrink: "0" } }, "🎙️ 角色配音："),
    sel,
    audBtn
  );
}

// ==================== Deterministic 60fps Canvas Motion-Comic Preview Math ====================
function easeCamera(u, mode) {
  if (u <= 0) return 0;
  if (u >= 1) return 1;
  if (mode === "whipOut") {
    const inv = 1 - u;
    return 1 - inv * inv * inv * inv;
  }
  if (mode === "snapImpact") {
    const inv = 1 - u;
    return 1 - inv * inv * inv * inv * inv;
  }
  if (mode === "linear") return u;
  return u < 0.5 ? 4 * u * u * u : 1 - Math.pow(-2 * u + 2, 3) / 2;
}

function evalShotCameraJS(kfs, tNorm) {
  if (!Array.isArray(kfs) || !kfs.length) return { cx: 0.5, cy: 0.5, zoom: 1.08 };
  if (tNorm <= kfs[0].tNorm || kfs.length === 1) {
    return { cx: kfs[0].cx, cy: kfs[0].cy, zoom: Math.max(1, kfs[0].zoom || 1.05) };
  }
  const last = kfs[kfs.length - 1];
  if (tNorm >= last.tNorm) {
    return { cx: last.cx, cy: last.cy, zoom: Math.max(1, last.zoom || 1.05) };
  }
  for (let i = 0; i < kfs.length - 1; i++) {
    const a = kfs[i];
    const b = kfs[i + 1];
    if (tNorm >= a.tNorm && tNorm <= b.tNorm) {
      const span = Math.max(1e-5, b.tNorm - a.tNorm);
      const e = easeCamera((tNorm - a.tNorm) / span, b.easing || "easeInOutCubic");
      return {
        cx: a.cx + (b.cx - a.cx) * e,
        cy: a.cy + (b.cy - a.cy) * e,
        zoom: Math.max(1, (a.zoom || 1) + ((b.zoom || 1) - (a.zoom || 1)) * e),
      };
    }
  }
  return { cx: last.cx, cy: last.cy, zoom: Math.max(1, last.zoom || 1.05) };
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
    ctx2d.fillStyle = "rgba(248, 250, 255, 0.58)";
    for (let i = 0; i < 42; i++) {
      const sp = 52 + hash(i * 3 + 1) * 75;
      const px = sx0 + ((hash(i) * sw + Math.sin(t * 1.3 + i) * 14 + sw) % sw);
      const py = sy0 + ((hash(i * 7) * sh + t * sp) % sh);
      const r = 1.4 + hash(i * 5) * 2.2;
      ctx2d.beginPath();
      ctx2d.arc(px, py, r, 0, Math.PI * 2);
      ctx2d.fill();
    }
  } else if (mode === "rain") {
    ctx2d.strokeStyle = "rgba(210, 228, 248, 0.34)";
    ctx2d.lineWidth = 1.2;
    for (let i = 0; i < 52; i++) {
      const sp = 360 + hash(i * 3) * 210;
      const px = sx0 + ((hash(i) * sw - t * 65 + sw * 10) % sw);
      const py = sy0 + ((hash(i * 5) * sh + t * sp) % sh);
      const len = 13 + hash(i * 9) * 14;
      ctx2d.beginPath();
      ctx2d.moveTo(px, py);
      ctx2d.lineTo(px - len * 0.25, py + len);
      ctx2d.stroke();
    }
  } else if (mode === "embers") {
    for (let i = 0; i < 34; i++) {
      const sp = 42 + hash(i * 3) * 62;
      const px = sx0 + ((hash(i) * sw + Math.sin(t * 2.1 + i) * 14 + sw) % sw);
      const py = sy0 + sh - ((hash(i * 11) * sh + t * sp) % sh);
      const alpha = 0.35 + 0.3 * Math.sin(t * 6.5 + i);
      ctx2d.fillStyle = `rgba(255, ${Math.round(140 + hash(i * 2) * 80)}, 48, ${alpha.toFixed(2)})`;
      ctx2d.beginPath();
      ctx2d.arc(px, py, 1.3 + hash(i * 13) * 2.0, 0, Math.PI * 2);
      ctx2d.fill();
    }
  } else if (mode === "candle") {
    const flick = 0.06 + 0.03 * Math.sin(t * 5.2);
    const grad = ctx2d.createRadialGradient(sx0 + sw / 2, sy0 + sh / 2, 10, sx0 + sw / 2, sy0 + sh / 2, sw * 0.65);
    grad.addColorStop(0, `rgba(255, 202, 130, ${flick.toFixed(3)})`);
    grad.addColorStop(1, "rgba(0, 0, 0, 0)");
    ctx2d.fillStyle = grad;
    ctx2d.fillRect(sx0, sy0, sw, sh);
  } else {
    ctx2d.fillStyle = "rgba(250, 242, 224, 0.32)";
    for (let i = 0; i < 22; i++) {
      const px = sx0 + ((hash(i) * sw + t * 14) % sw);
      const py = sy0 + ((hash(i * 7) * sh + Math.sin(t * 0.9 + i) * 12 + sh) % sh);
      ctx2d.beginPath();
      ctx2d.arc(px, py, 1.2 + hash(i * 11) * 1.5, 0, Math.PI * 2);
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
}) {
  const busyByKey = new Map(); // `${batchId}:${topicId}` -> { pct, stage }
  let activeVideoStudio = null;

  void ensureVideoEnvConfig();

  onEvent((msg) => {
    if (msg?.kind !== "novel_video_progress") return;
    const d = msg.data || {};
    if (!d.batchId) return;
    const key = `${d.batchId}:${d.topicId || ""}`;
    busyByKey.set(key, { pct: Number(d.pct || 0), stage: String(d.stage || "") });
    if (activeVideoStudio && activeVideoStudio.batchId === d.batchId) {
      activeVideoStudio.onProgress(d);
    } else {
      renderWorkspace();
    }
  });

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
    busyByKey.set(key, { pct: 4, stage: "🎬 正在拆解多角色配音与分格运镜时间轴…" });
    renderWorkspace();
    try {
      const dirNode = findUpstreamDirectorNode(videoNode);
      const bibleNode = findUpstreamBibleNode(dirNode);
      const res = await api("POST", "/api/canvas/novel/video/render", {
        batchId,
        topicId,
        bible: buildBiblePayloadFromNode(bibleNode),
        config: extractVideoConfigFromNode(videoNode),
        reveal,
      });
      busyByKey.delete(key);
      if (batchId && xhsBatch?.refreshBatchDetail) {
        await xhsBatch.refreshBatchDetail(batchId, true);
      }
      renderWorkspace();
      toast(`🎞️ 漫剧成片已生成（${((res?.durationMs || 0) / 1000).toFixed(1)} 秒）`);
      return res;
    } catch (err) {
      busyByKey.delete(key);
      renderWorkspace();
      toast(err?.message || "漫剧视频合成失败");
      return null;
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
    const targets = items.filter((it) => it.status === "done" || it.status === "partial");
    if (!targets.length) {
      toast("暂无已完成配图的分集，请先在「4. 漫画推文导演台」生成配图");
      return;
    }
    let okCnt = 0;
    for (let i = 0; i < targets.length; i++) {
      const it = targets[i];
      toast(`🎞️ 正在合成第 ${i + 1}/${targets.length} 集：《${(it.topic || "").slice(0, 14)}》…`);
      const res = await renderOneEpisodeMP4(videoNode, batchId, it.id, { reveal: false });
      if (res?.videoPath) okCnt++;
    }
    toast(`✅ 批量视频合成完成（成功 ${okCnt}/${targets.length} 集）`);
  }

  // ==================== Full-Screen Motion-Comic Video Director Studio ====================
  async function openNovelVideoStudioModal(videoNode, focusTopicId = "") {
    const dirNode = findUpstreamDirectorNode(videoNode);
    const bibleNode = findUpstreamBibleNode(dirNode);
    const batchId = String(dirNode?.batchId || "");
    if (!batchId) {
      toast("请先在左侧「4. 漫画推文导演台」生成分镜与配图，再打开漫剧视频台");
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
    let busyStage = "";
    let busyPct = 0;
    let isPlaying = false;
    let playClockMs = 0;
    let lastRafTs = 0;
    let rafId = 0;
    let previewMode = "canvas"; // "canvas" (live 60fps editable timeline) | "mp4" (rendered final video)
    let closed = false;
    const imgCache = new Map(); // imagePath -> HTMLImageElement
    const masterAudioEl = new Audio();

    const overlay = el("div", {
      class: "xhs-studio-overlay",
      role: "dialog",
      "aria-modal": "true",
      "aria-label": "漫剧视频合成导演台",
    });
    const headerEl = el("header", { class: "xhs-studio-header" });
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

    const loadImgCached = (p) => {
      if (!p) return null;
      if (imgCache.has(p)) return imgCache.get(p);
      const im = new Image();
      im.src = localImg(p);
      im.onload = () => paintCanvasFrame();
      imgCache.set(p, im);
      return im;
    };

    const findCurrentCue = (tMs) => {
      const cues = timeline?.subtitles || [];
      for (const c of cues) {
        if (tMs >= c.startMs && tMs <= c.endMs) return c;
      }
      // Fallback before TTS: find active beat in shots
      for (const sh of timeline?.shots || []) {
        for (const bt of sh.beats || []) {
          if (tMs >= (bt.startMs || 0) && tMs <= (bt.endMs || 0)) {
            return {
              speakerRole: bt.speakerRole,
              characterName: bt.characterName,
              text: bt.text,
            };
          }
        }
      }
      return null;
    };

    const paintCanvasFrame = () => {
      const W = 540;
      const H = 960;
      ctx2d.fillStyle = "#141316";
      ctx2d.fillRect(0, 0, W, H);
      const shots = timeline?.shots || [];
      if (!shots.length) {
        ctx2d.fillStyle = "rgba(255,255,255,0.65)";
        ctx2d.font = "600 16px sans-serif";
        ctx2d.textAlign = "center";
        ctx2d.fillText("点击上方「✨ AI 规划分格运镜与多角色台词」开始", W / 2, H / 2);
        return;
      }

      const totalMs = Math.max(1000, Number(timeline.totalDurationMs || 10000));
      const tMs = Math.max(0, Math.min(totalMs, playClockMs));
      let activeIdx = shots.length - 1;
      for (let i = 0; i < shots.length; i++) {
        if (tMs < shots[i].endMs || i === shots.length - 1) {
          activeIdx = i;
          break;
        }
      }
      const sh = shots[activeIdx];
      const localMs = Math.max(0, tMs - (sh.startMs || 0));
      const durMs = Math.max(1, sh.durationMs || 2500);
      const tNorm = Math.min(1, localMs / durMs);
      const im = loadImgCached(sh.imagePath);

      if (im && im.complete && im.naturalWidth > 0) {
        // Blurred dark atmospheric backdrop
        ctx2d.save();
        ctx2d.globalAlpha = 0.32;
        ctx2d.filter = "blur(22px) brightness(0.45)";
        ctx2d.drawImage(im, -30, -30, W + 60, H + 60);
        ctx2d.restore();

        const srcW = im.naturalWidth;
        const srcH = im.naturalHeight;
        const srcAspect = srcW / Math.max(1, srcH);
        const cam = evalShotCameraJS(sh.cameraKeyframes, tNorm);

        let shakeX = 0;
        let shakeY = 0;
        if (sh.impactFlash && localMs < 320) {
          const u = localMs / 320;
          const amp = (1 - u) * (1 - u) * 7;
          shakeX = Math.sin(localMs * 0.11) * amp;
          shakeY = Math.cos(localMs * 0.15) * amp * 0.7;
        } else {
          shakeX = Math.sin((tMs / 1000) * 1.35 + activeIdx) * 1.1;
          shakeY = Math.cos((tMs / 1000) * 1.05 + activeIdx * 1.7) * 0.9;
        }

        let stageW = W - 32;
        let stageH = Math.round(stageW / Math.max(0.72, Math.min(1.35, srcAspect)));
        const maxStageH = Math.round(H * 0.71);
        if (srcAspect < 0.64) {
          stageW = W;
          stageH = H;
        } else if (stageH > maxStageH) {
          stageH = maxStageH;
          stageW = Math.round(stageH * srcAspect);
        }
        const stageX0 = Math.round((W - stageW) / 2 + shakeX);
        const stageY0 = srcAspect < 0.64 ? 0 : Math.round(Math.max(58, (H * 0.78 - stageH) / 2 + 18) + shakeY);

        const stageAspect = stageW / Math.max(1, stageH);
        let winW, winH;
        if (srcAspect > stageAspect) {
          winH = srcH / cam.zoom;
          winW = winH * stageAspect;
        } else {
          winW = srcW / cam.zoom;
          winH = winW / stageAspect;
        }
        const winX0 = Math.max(0, Math.min(srcW - winW, cam.cx * srcW - winW * 0.5));
        const winY0 = Math.max(0, Math.min(srcH - winH, cam.cy * srcH - winH * 0.5));

        if (stageW < W) {
          ctx2d.strokeStyle = "rgba(232, 220, 202, 0.36)";
          ctx2d.lineWidth = 2;
          ctx2d.strokeRect(stageX0 - 1, stageY0 - 1, stageW + 2, stageH + 2);
        }
        ctx2d.imageSmoothingEnabled = true;
        ctx2d.imageSmoothingQuality = "high";
        ctx2d.drawImage(im, winX0, winY0, winW, winH, stageX0, stageY0, stageW, stageH);

        drawPreviewAtmosphere(ctx2d, stageX0, stageY0, stageW, stageH, sh.atmosphere, tMs, activeIdx);

        if (sh.impactFlash && localMs < 110) {
          ctx2d.fillStyle = `rgba(252, 247, 238, ${((1 - localMs / 110) * 0.45).toFixed(2)})`;
          ctx2d.fillRect(0, 0, W, H);
        }
      }

      // Bottom safe-zone gradient & live subtitle preview
      if ((timeline.config?.subtitleStyle || "cinema_safe") !== "none") {
        const subGrad = ctx2d.createLinearGradient(0, H * 0.74, 0, H);
        subGrad.addColorStop(0, "rgba(12, 12, 16, 0)");
        subGrad.addColorStop(1, "rgba(10, 10, 14, 0.82)");
        ctx2d.fillStyle = subGrad;
        ctx2d.fillRect(0, H * 0.74, W, H * 0.26);

        if (tMs < 3500 && timeline.openingHookText && timeline.config?.subtitleStyle === "cinema_safe") {
          ctx2d.save();
          ctx2d.font = "700 19px 'Microsoft YaHei UI', 'PingFang SC', sans-serif";
          ctx2d.textAlign = "center";
          ctx2d.fillStyle = "#F4ECE1";
          ctx2d.shadowColor = "rgba(0,0,0,0.85)";
          ctx2d.shadowBlur = 8;
          ctx2d.fillText(timeline.openingHookText.slice(0, 22), W / 2, 42);
          ctx2d.restore();
        }

        const cue = findCurrentCue(tMs);
        if (cue && cue.text) {
          ctx2d.save();
          ctx2d.textAlign = "center";
          ctx2d.shadowColor = "rgba(0,0,0,0.92)";
          ctx2d.shadowBlur = 7;
          let yBase = H - 108;
          if (cue.speakerRole === "character" && cue.characterName) {
            ctx2d.font = "700 14px 'Microsoft YaHei UI', sans-serif";
            ctx2d.fillStyle = "#E05A46";
            ctx2d.fillText(`【${cue.characterName}】`, W / 2, yBase - 26);
          }
          ctx2d.font = "700 20px 'Microsoft YaHei UI', 'PingFang SC', sans-serif";
          ctx2d.fillStyle = cue.speakerRole === "character" ? "#FFFFFF" : "#F6EFE4";
          const line = String(cue.text).trim();
          if (line.length > 16) {
            const mid = Math.ceil(line.length / 2);
            ctx2d.fillText(line.slice(0, mid), W / 2, yBase - 4);
            ctx2d.fillText(line.slice(mid), W / 2, yBase + 24);
          } else {
            ctx2d.fillText(line, W / 2, yBase + 8);
          }
          ctx2d.restore();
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
      if (!forceReplan) {
        try {
          const got = await api("GET", `/api/canvas/novel/video/${encodeURIComponent(batchId)}/${encodeURIComponent(curTopicId)}`);
          if (got?.timeline?.shots?.length) {
            timeline = got.timeline;
            previewMode = timeline.videoPath ? "mp4" : "canvas";
            paintAll();
            return;
          }
        } catch {}
      }
      busyStage = "✨ 正在为本集规划分格导览运镜与多角色演播节拍…";
      busyPct = 20;
      paintAll();
      try {
        const res = await api("POST", "/api/canvas/novel/video/plan", {
          batchId,
          topicId: curTopicId,
          bible: buildBiblePayloadFromNode(bibleNode),
          config: extractVideoConfigFromNode(videoNode),
        });
        timeline = res?.timeline || null;
        previewMode = "canvas";
        toast("✨ 已生成分格导览运镜与多角色配音脚本，可立即点播放预览节奏！");
      } catch (e) {
        toast(e?.message || "规划漫剧脚本失败");
      } finally {
        busyStage = "";
        busyPct = 0;
        paintAll();
      }
    };

    const saveTimelineQuietly = async () => {
      if (!timeline) return;
      try {
        await api("PUT", `/api/canvas/novel/video/${encodeURIComponent(batchId)}/${encodeURIComponent(curTopicId)}`, {
          timeline,
        });
      } catch {}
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
      busyStage = "🎙️ 正在请求火山引擎 Seed-TTS 2.0 合成多角色演播与三轨混音…";
      busyPct = 15;
      paintHeader();
      try {
        timeline.config = extractVideoConfigFromNode(videoNode);
        const res = await api("POST", "/api/canvas/novel/video/tts", {
          batchId,
          topicId: curTopicId,
          beatId: onlyBeatId,
          timeline,
        });
        if (res?.timeline) {
          timeline = res.timeline;
          masterAudioEl.src = localImg(timeline.masterAudioPath) + `&_t=${Date.now()}`;
          previewMode = "canvas";
          toast("🎙️ 多角色配音与自动闪避 BGM 混音完成！点击左侧播放即可实时试看");
        }
      } catch (e) {
        toast(e?.message || "配音合成失败");
      } finally {
        busyStage = "";
        busyPct = 0;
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
      busyStage = "🎞️ 正在渲染亚像素分格运镜并压制 1080×1920 高清 MP4…";
      busyPct = 10;
      paintHeader();
      try {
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
          previewMode = "mp4";
          if (xhsBatch?.refreshBatchDetail) {
            await xhsBatch.refreshBatchDetail(batchId, true);
          }
          toast("✅ 1080×1920 漫剧成片 MP4 导出完成！");
        }
      } catch (e) {
        toast(e?.message || "渲染 MP4 失败");
      } finally {
        busyStage = "";
        busyPct = 0;
        paintAll();
      }
    };

    const closeStudio = () => {
      if (closed) return;
      closed = true;
      stopPlayback();
      activeVideoStudio = null;
      overlay.remove();
      renderWorkspace();
    };

    const paintHeader = () => {
      clear(headerEl);
      const epSel = el("select", { class: "select select-sm", style: { maxWidth: "280px", fontWeight: "600" } },
        ...readyItems.map((it, i) => el("option", { value: it.id, selected: it.id === curTopicId },
          `E${i + 1} · ${(it.topic || "未命名分集").slice(0, 20)}${it.videoPath ? " ✓已出片" : ""}`
        ))
      );
      epSel.addEventListener("change", () => {
        curTopicId = epSel.value;
        videoNode.selectedTopicId = curTopicId;
        recordEdit(false);
        void loadOrPlanEpisode(false);
      });

      headerEl.append(
        el("div", { class: "row", style: { gap: "10px", alignItems: "center", flexWrap: "wrap" } },
          el("strong", { style: { fontSize: "15px" } }, "🎞️ 漫剧视频导演台"),
          epSel,
          busyStage
            ? el("span", { class: "badge badge-accent" }, `${busyStage} ${busyPct ? `${busyPct}%` : ""}`)
            : (timeline?.totalDurationMs ? el("span", { class: "badge mono" }, `总长 ${(timeline.totalDurationMs / 1000).toFixed(1)}s · ${timeline.shots?.length || 0} 镜`) : null)
        ),
        el("div", { class: "row", style: { gap: "7px", alignItems: "center", flexWrap: "wrap" } },
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => openVolcApiKeyModal({ onSaved: () => paintHeader() }),
          }, "🔑 火山密钥"),
          el("button", {
            type: "button",
            class: "btn btn-sm",
            disabled: Boolean(busyStage),
            onClick: () => { void loadOrPlanEpisode(true); },
          }, "↻ 重新规划运镜与台词"),
          el("button", {
            type: "button",
            class: "btn btn-sm",
            disabled: Boolean(busyStage) || !timeline?.shots?.length,
            onClick: () => { void runSynthesizeTTS(""); },
          }, timeline?.masterAudioPath ? "🎙️ 重新合成全集配音" : "🎙️ 合成火山多角色配音"),
          el("button", {
            type: "button",
            class: "btn btn-sm btn-primary",
            disabled: Boolean(busyStage) || !timeline?.shots?.length,
            onClick: () => { void runExportMP4(); },
          }, "🎞️ 合成导出 1080P MP4"),
          timeline?.videoPath ? el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => revealWorkPath({ path: timeline.videoPath }),
          }, "📂 定位成片") : null,
          el("button", { type: "button", class: "btn btn-sm", onClick: closeStudio }, "关闭 ✕")
        )
      );
    };

    const paintStagePane = () => {
      clear(stagePane);
      const modeSwitch = timeline?.videoPath
        ? el("div", { class: "xhs-studio-layout-seg", style: { alignSelf: "center" } },
            el("button", {
              type: "button",
              class: "pc-xhs-gate-chip" + (previewMode === "canvas" ? " is-active" : ""),
              onClick: () => { previewMode = "canvas"; paintStagePane(); },
            }, "🎛️ 60fps 实时运镜预览"),
            el("button", {
              type: "button",
              class: "pc-xhs-gate-chip" + (previewMode === "mp4" ? " is-active" : ""),
              onClick: () => { stopPlayback(); previewMode = "mp4"; paintStagePane(); },
            }, "🎬 已压制 MP4 成片")
          )
        : null;

      if (previewMode === "mp4" && timeline?.videoPath) {
        const vid = el("video", {
          src: localImg(timeline.videoPath) + `&_t=${encodeURIComponent(timeline.updatedAt || Date.now())}`,
          controls: true,
          playsinline: true,
          class: "pc-nv-preview-video",
        });
        stagePane.append(
          modeSwitch,
          vid,
          el("div", { class: "muted mono", style: { fontSize: "11px", textAlign: "center", wordBreak: "break-all" } }, timeline.videoPath)
        );
        return;
      }

      const total = Math.max(1000, Number(timeline?.totalDurationMs || 10000));
      scrubInput = el("input", {
        type: "range",
        min: "0",
        max: String(total),
        step: "20",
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
      }, isPlaying ? "⏸ 暂停" : "▶ 实时预演");

      stagePane.append(
        modeSwitch,
        previewCanvas,
        el("div", { class: "row", style: { gap: "8px", alignItems: "center", width: "100%", maxWidth: "340px" } },
          playBtn,
          scrubInput,
          timeReadout
        ),
        el("span", { class: "muted", style: { fontSize: "11px", textAlign: "center" } },
          timeline?.masterAudioPath
            ? "✓ 已挂载多角色语音 + 自动闪避 BGM 三轨混音"
            : "💡 当前为静音运镜预演；点右上「🎙️ 合成火山多角色配音」即可听真实对白与配乐"
        )
      );
      paintCanvasFrame();
    };

    const rebuildKeyframesForPreset = (sh, preset) => {
      sh.cameraPreset = preset;
      sh.impactFlash = preset === "crash_push" || preset === "impact_hit";
      if (preset === "crash_push") {
        sh.cameraKeyframes = [
          { tNorm: 0, cx: 0.5, cy: 0.48, zoom: 1.02, easing: "whipOut" },
          { tNorm: 0.32, cx: 0.5, cy: 0.44, zoom: 1.24, easing: "whipOut" },
          { tNorm: 1, cx: 0.5, cy: 0.42, zoom: 1.31, easing: "easeInOutCubic" },
        ];
      } else if (preset === "whip_dialogue") {
        sh.cameraKeyframes = [
          { tNorm: 0, cx: 0.39, cy: 0.44, zoom: 1.28, easing: "easeInOutCubic" },
          { tNorm: 0.45, cx: 0.42, cy: 0.44, zoom: 1.31, easing: "easeInOutCubic" },
          { tNorm: 0.62, cx: 0.61, cy: 0.47, zoom: 1.30, easing: "whipOut" },
          { tNorm: 1, cx: 0.58, cy: 0.46, zoom: 1.24, easing: "easeInOutCubic" },
        ];
      } else if (preset === "impact_hit") {
        sh.cameraKeyframes = [
          { tNorm: 0, cx: 0.5, cy: 0.5, zoom: 1.05, easing: "snapImpact" },
          { tNorm: 0.18, cx: 0.5, cy: 0.43, zoom: 1.34, easing: "snapImpact" },
          { tNorm: 1, cx: 0.5, cy: 0.45, zoom: 1.26, easing: "easeInOutCubic" },
        ];
      } else if (preset === "cliffhanger_pull") {
        sh.cameraKeyframes = [
          { tNorm: 0, cx: 0.5, cy: 0.43, zoom: 1.32, easing: "easeInOutCubic" },
          { tNorm: 0.75, cx: 0.5, cy: 0.49, zoom: 1.06, easing: "easeInOutCubic" },
          { tNorm: 1, cx: 0.5, cy: 0.5, zoom: 1.01, easing: "easeInOutCubic" },
        ];
      } else if (preset === "focus_rise") {
        sh.cameraKeyframes = [
          { tNorm: 0, cx: 0.5, cy: 0.62, zoom: 1.28, easing: "easeInOutCubic" },
          { tNorm: 1, cx: 0.5, cy: 0.38, zoom: 1.22, easing: "easeInOutCubic" },
        ];
      } else if (preset === "guided_panels") {
        sh.cameraKeyframes = [
          { tNorm: 0, cx: 0.29, cy: 0.28, zoom: 1.72, easing: "whipOut" },
          { tNorm: 0.24, cx: 0.71, cy: 0.28, zoom: 1.72, easing: "whipOut" },
          { tNorm: 0.52, cx: 0.29, cy: 0.72, zoom: 1.72, easing: "whipOut" },
          { tNorm: 0.78, cx: 0.71, cy: 0.72, zoom: 1.76, easing: "whipOut" },
          { tNorm: 1, cx: 0.5, cy: 0.52, zoom: 1.04, easing: "easeInOutCubic" },
        ];
      } else {
        sh.cameraKeyframes = [
          { tNorm: 0, cx: 0.42, cy: 0.53, zoom: 1.18, easing: "easeInOutCubic" },
          { tNorm: 1, cx: 0.58, cy: 0.46, zoom: 1.23, easing: "easeInOutCubic" },
        ];
      }
    };

    const paintShotsPane = () => {
      clear(shotsPane);
      if (!timeline?.shots?.length) {
        shotsPane.appendChild(el("div", { class: "muted", style: { padding: "32px 16px", textAlign: "center" } }, "正在准备分格运镜与多角色配音时间轴…"));
        return;
      }

      const bibleChars = bibleNode?.characters || [];
      const hookBar = el("div", { class: "card row", style: { gap: "8px", alignItems: "center", padding: "9px 12px" } },
        el("span", { class: "muted", style: { fontSize: "12px", flexShrink: "0", fontWeight: "600" } }, "🪝 首屏 3 秒顶部标题钩子："),
        (() => {
          const inp = el("input", {
            class: "input",
            type: "text",
            value: timeline.openingHookText || "",
            placeholder: "开场前 3.5 秒展示在画框上方的抓人短标题（留空则不显示）…",
            style: { flex: "1", fontSize: "12.5px" },
          });
          inp.addEventListener("input", () => {
            timeline.openingHookText = inp.value;
            paintCanvasFrame();
          });
          inp.addEventListener("change", () => { void saveTimelineQuietly(); });
          return inp;
        })()
      );
      shotsPane.appendChild(hookBar);

      timeline.shots.forEach((sh, sIdx) => {
        const camSel = el("select", { class: "select select-sm", style: { width: "185px" } },
          ...CAMERA_PRESET_OPTIONS.map(([v, l]) => el("option", { value: v, selected: sh.cameraPreset === v }, l))
        );
        camSel.addEventListener("change", () => {
          rebuildKeyframesForPreset(sh, camSel.value);
          playClockMs = sh.startMs || 0;
          previewMode = "canvas";
          syncTimeReadout();
          paintCanvasFrame();
          void saveTimelineQuietly();
        });

        const atmosSel = el("select", { class: "select select-sm", style: { width: "130px" } },
          ...ATMOSPHERE_OPTIONS.filter(([k]) => k !== "auto").map(([v, l]) => el("option", { value: v, selected: sh.atmosphere === v }, l))
        );
        atmosSel.addEventListener("change", () => {
          sh.atmosphere = atmosSel.value;
          playClockMs = sh.startMs || 0;
          previewMode = "canvas";
          paintCanvasFrame();
          void saveTimelineQuietly();
        });

        const beatsCol = el("div", { class: "col", style: { gap: "8px", marginTop: "6px" } });
        (sh.beats || []).forEach((bt, bIdx) => {
          const speakerSel = el("select", { class: "select select-sm", style: { width: "136px", fontWeight: "600" } },
            el("option", { value: "narrator", selected: bt.speakerRole !== "character" }, "🎙️ 旁白说书"),
            ...bibleChars.map((ch) => el("option", {
              value: `char:${ch.id}`,
              selected: bt.speakerRole === "character" && (bt.characterId === ch.id || bt.characterName === ch.name),
            }, `🎭 ${ch.name || "角色"}`)),
            bt.speakerRole === "character" && bt.characterName && !bibleChars.some((c) => c.id === bt.characterId || c.name === bt.characterName)
              ? el("option", { value: `custom:${bt.characterName}`, selected: true }, `🎭 ${bt.characterName}`)
              : null
          );
          speakerSel.addEventListener("change", () => {
            const v = speakerSel.value;
            if (v === "narrator") {
              bt.speakerRole = "narrator";
              bt.characterId = "";
              bt.characterName = "";
              bt.voiceId = videoNode.narratorVoiceId || "zh_male_dayi_saturn_bigtts";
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

          const voiceSel = el("select", { class: "select select-sm", style: { flex: "1", minWidth: "150px" } },
            ...NOVEL_VIDEO_VOICES.map((v) => el("option", { value: v.id, selected: bt.voiceId === v.id }, v.name)),
            !NOVEL_VIDEO_VOICES.some((v) => v.id === bt.voiceId) && bt.voiceId
              ? el("option", { value: bt.voiceId, selected: true }, bt.voiceId)
              : null
          );
          voiceSel.addEventListener("change", () => {
            bt.voiceId = voiceSel.value;
            bt.audioPath = "";
            void saveTimelineQuietly();
          });

          const textTa = el("textarea", {
            class: "textarea",
            rows: "2",
            style: { minHeight: "52px", fontSize: "12.5px", lineHeight: "1.5" },
            placeholder: "输入本拍演播词（善用 …… 制造悬念停顿，—— 制造转折降调）…",
          });
          textTa.value = bt.text || "";
          textTa.addEventListener("input", () => {
            bt.text = textTa.value;
            bt.audioPath = "";
            paintCanvasFrame();
          });
          textTa.addEventListener("change", () => { void saveTimelineQuietly(); });

          const punctBar = el("div", { class: "row", style: { gap: "4px", alignItems: "center", flexWrap: "wrap" } },
            ...[["……", "悬念停顿"], ["——", "冷峻转折"], ["？！", "反差钩子"]].map(([sym, tip]) => el("button", {
              type: "button",
              class: "pc-xhs-mini-link",
              title: `在光标处插入韵律标点「${sym}」（${tip}）`,
              onClick: () => {
                const start = textTa.selectionStart ?? textTa.value.length;
                const end = textTa.selectionEnd ?? textTa.value.length;
                textTa.value = textTa.value.slice(0, start) + sym + textTa.value.slice(end);
                bt.text = textTa.value;
                bt.audioPath = "";
                textTa.focus();
                void saveTimelineQuietly();
              },
            }, `+ ${sym}`)),
            el("span", { class: "muted mono", style: { fontSize: "11px", marginLeft: "auto" } },
              `语速 ${(bt.speed || 1).toFixed(2)}x · 气口 ${(bt.pauseAfterSec || 0.4).toFixed(2)}s`
            ),
            el("button", {
              type: "button",
              class: "btn btn-sm",
              style: { padding: "1px 7px", fontSize: "11px" },
              title: "单独重新合成这一句并更新音轨",
              onClick: () => { void runSynthesizeTTS(bt.id); },
            }, bt.audioPath ? "↻ 重配此句" : "🔊 合成此句"),
            sh.beats.length > 1 ? el("button", {
              type: "button",
              class: "icon-btn",
              style: { width: "22px", height: "22px" },
              title: "删除此节拍",
              onClick: () => {
                sh.beats.splice(bIdx, 1);
                paintShotsPane();
                void saveTimelineQuietly();
              },
            }, "×") : null
          );

          beatsCol.appendChild(el("div", {
            class: "col",
            style: { gap: "5px", padding: "8px 10px", borderRadius: "8px", background: "var(--paper)", border: "1px solid var(--line)" },
          },
            el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } }, speakerSel, voiceSel),
            textTa,
            punctBar
          ));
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
              voiceId: videoNode.narratorVoiceId || "zh_male_dayi_saturn_bigtts",
              emotionTag: "tension",
              text: "",
              speed: 1.02,
              pauseAfterSec: 0.4,
            });
            paintShotsPane();
          },
        }, "＋ 在本镜追加一段角色对白 / 旁白节拍"));

        shotsPane.appendChild(el("article", { class: "card col", style: { gap: "8px", padding: "12px" } },
          el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px", flexWrap: "wrap" } },
            el("div", { class: "row", style: { gap: "8px", alignItems: "center" } },
              el("img", {
                src: localImg(sh.imagePath, 160),
                alt: "",
                style: { width: "44px", height: "58px", objectFit: "cover", borderRadius: "6px", cursor: "pointer", border: "1px solid var(--line)" },
                title: "点击跳到此镜头实时预览",
                onClick: () => {
                  previewMode = "canvas";
                  playClockMs = sh.startMs || 0;
                  paintStagePane();
                },
              }),
              el("div", { class: "col", style: { gap: "2px" } },
                el("div", { class: "row", style: { gap: "6px", alignItems: "center" } },
                  el("strong", null, `第 ${sIdx + 1} 镜`),
                  sh.layout ? el("span", { class: "badge mono" }, sh.layout) : null,
                  (sh.panelCount || 1) > 1 ? el("span", { class: "badge badge-accent" }, `${sh.panelCount} 格导览`) : null
                ),
                el("span", { class: "muted mono", style: { fontSize: "11px" } },
                  `${((sh.startMs || 0) / 1000).toFixed(1)}s → ${((sh.endMs || 0) / 1000).toFixed(1)}s（时长 ${((sh.durationMs || 0) / 1000).toFixed(1)}s）`
                )
              )
            ),
            el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } }, camSel, atmosSel)
          ),
          beatsCol
        ));
      });
    };

    const paintAll = () => {
      if (closed) return;
      paintHeader();
      paintStagePane();
      paintShotsPane();
    };

    activeVideoStudio = {
      batchId,
      onProgress: (d) => {
        busyPct = Number(d.pct || 0);
        busyStage = String(d.stage || "");
        paintHeader();
      },
      close: closeStudio,
    };

    paintAll();
    await loadOrPlanEpisode(false);
  }

  // ==================== Node 5: Motion-Comic Video Node Body ====================
  function renderNovelVideoNodeBody(node) {
    const wrap = el("div", { class: "col pc-xhs-node-body pc-novel-node-body", style: { gap: "8px" } });
    const dirNode = findUpstreamDirectorNode(node);
    const bibleNode = findUpstreamBibleNode(dirNode);
    const batchId = String(dirNode?.batchId || "");
    const live = batchId ? xhsBatch?.getBatchDetail?.(batchId) : null;
    if (batchId && !live && xhsBatch?.refreshBatchDetail) {
      xhsBatch.refreshBatchDetail(batchId, true).then((d) => { if (d) renderWorkspace(); });
    }
    const items = (live?.batch?.items || []).filter((it) => it.enabled !== false);
    const readyItems = items.filter((it) => it.status === "done" || it.status === "partial");
    const doneVideoItems = items.filter((it) => it.videoPath);

    const volcReady = Boolean(cachedVideoEnv?.volcConfigured);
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
        volcReady ? "🎙️ 火山 Seed-TTS 2.0 已就绪" : "🔑 待配置火山 Seed-TTS 2.0 密钥"
      ),
      el("button", {
        type: "button",
        class: "pc-link-btn",
        onClick: () => openVolcApiKeyModal({ onSaved: () => renderWorkspace() }),
      }, volcReady ? "设置/更换" : "填入密钥 →")
    );

    const narrSel = el("select", { class: "select select-sm", style: { flex: "1", minWidth: "0" } },
      ...NOVEL_VIDEO_VOICES.map((v) => el("option", { value: v.id, selected: (node.narratorVoiceId || "zh_male_dayi_saturn_bigtts") === v.id }, v.name))
    );
    narrSel.addEventListener("change", () => {
      node.narratorVoiceId = narrSel.value;
      recordEdit(false);
    });
    const narrAudBtn = el("button", {
      type: "button",
      class: "btn btn-sm",
      style: { padding: "3px 7px", flexShrink: "0" },
      title: "试听当前旁白音色",
      onClick: () => { void playVoiceAudition(node.narratorVoiceId, "", narrAudBtn); },
    }, "🔊");

    const lockedCharVoices = (bibleNode?.characters || []).filter((c) => c.voiceId).length;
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
      title: "开启后自动拆分角色对白并调用「3. 设定圣经」绑定的专属角色音色与旁白交错演播",
    },
      dlgChk,
      el("span", null, `🎭 多角色对白交错演播${lockedCharVoices ? `（已锁 ${lockedCharVoices} 角音色）` : "（按人设智能配音）"}`)
    );

    const bgmSel = el("select", { class: "select select-sm", style: { flex: "1" } },
      ...BGM_MOOD_OPTIONS.map(([v, l]) => el("option", { value: v, selected: (node.bgmMood || "palace_suspense") === v }, l))
    );
    bgmSel.addEventListener("change", () => {
      node.bgmMood = bgmSel.value;
      recordEdit(false);
    });

    const atmosSel = el("select", { class: "select select-sm", style: { flex: "1" } },
      ...ATMOSPHERE_OPTIONS.map(([v, l]) => el("option", { value: v, selected: (node.atmosphereMode || "auto") === v }, l))
    );
    atmosSel.addEventListener("change", () => {
      node.atmosphereMode = atmosSel.value;
      recordEdit(false);
    });

    const subSel = el("select", { class: "select select-sm" },
      ...SUBTITLE_STYLE_OPTIONS.map(([v, l]) => el("option", { value: v, selected: (node.subtitleStyle || "cinema_safe") === v }, l))
    );
    subSel.addEventListener("change", () => {
      node.subtitleStyle = subSel.value;
      recordEdit(false);
    });

    const scriptPicker = createTextModelPicker(
      {},
      node.scriptModelRef || dirNode?.copyModelRef || "",
      "canvas",
      (val) => {
        node.scriptModelRef = val;
        recordEdit(false);
      }
    );

    // Episode selector & live progress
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
        el("span", { class: "muted", style: { fontSize: "11.5px", flexShrink: "0" } }, `已就绪 (${doneVideoItems.length}/${readyItems.length} 集):`),
        epSel
      );
    } else {
      epRow = el("div", { class: "muted", style: { fontSize: "11.5px", padding: "4px 2px" } },
        dirNode ? "⏳ 等待上游「4. 漫画推文导演台」出图完成后即可一键合成 9:16 动态漫视频" : "🔗 请将左侧「4. 漫画推文导演台」连入本节点"
      );
    }

    let activeBusy = null;
    if (batchId) {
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
            el("span", { style: { color: "var(--accent)", fontWeight: "600" } }, activeBusy.stage || "合成中…"),
            el("span", { class: "mono muted" }, `${activeBusy.pct || 0}%`)
          ),
          el("div", { class: "pc-xhs-progress-track" },
            el("div", { class: "pc-xhs-progress-fill", style: { width: `${Math.min(100, Math.max(5, activeBusy.pct || 8))}%` } })
          )
        )
      : null;

    let videoThumbBox = null;
    if (selectedEp?.videoPath && !activeBusy) {
      videoThumbBox = el("div", { class: "col", style: { gap: "5px", padding: "7px", borderRadius: "8px", background: "var(--paper)", border: "1px solid var(--line)" } },
        el("video", {
          src: localImg(selectedEp.videoPath),
          controls: true,
          preload: "metadata",
          style: { width: "100%", maxHeight: "210px", borderRadius: "6px", background: "#121215" },
        }),
        el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", fontSize: "11px" } },
          el("span", { class: "muted mono" }, `✓ 1080×1920 MP4 · ${selectedEp.videoDurationSec || ""}s`),
          el("button", {
            type: "button",
            class: "pc-link-btn",
            onClick: () => revealWorkPath({ path: selectedEp.videoPath }),
          }, "📂 打开视频目录")
        )
      );
    }

    const actions = el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
      el("button", {
        type: "button",
        class: "btn btn-sm btn-primary",
        style: { flex: "1" },
        disabled: Boolean(activeBusy) || !readyItems.length,
        onClick: () => { void openNovelVideoStudioModal(node, selectedEp?.id || ""); },
      }, "🎬 打开漫剧视频台（预览/精修）"),
      selectedEp ? el("button", {
        type: "button",
        class: "btn btn-sm",
        disabled: Boolean(activeBusy),
        onClick: () => { void renderOneEpisodeMP4(node, batchId, selectedEp.id); },
      }, selectedEp.videoPath ? "↻ 重出本集 MP4" : "⚡ 合成当前集 MP4") : null,
      readyItems.length > 1 ? el("button", {
        type: "button",
        class: "btn btn-sm",
        disabled: Boolean(activeBusy),
        onClick: () => { void batchRenderAllReadyEpisodes(node, batchId, readyItems); },
      }, `🚀 批量合成 (${readyItems.length} 集)`) : null
    );

    wrap.append(
      keyBar,
      el("div", { class: "pc-xhs-field" },
        el("span", null, "🎙️ 旁白主讲音色（默认大壹 2.0）"),
        el("div", { class: "row", style: { gap: "5px", alignItems: "center" } }, narrSel, narrAudBtn)
      ),
      dlgRow,
      el("label", { class: "pc-xhs-field" },
        el("span", null, "🎵 情绪底乐（自动人声闪避 + 悬念气口涌起）"),
        bgmSel
      ),
      el("label", { class: "pc-xhs-field" },
        el("span", null, "✨ 手绘环境动态氛围层（防死图感）"),
        atmosSel
      ),
      el("label", { class: "pc-xhs-field" },
        el("span", null, "💬 竖屏漫剧字幕样式（不遮挡漫画气泡）"),
        subSel
      ),
      epRow,
      busyBox,
      videoThumbBox,
      actions
    );
    // Keep scriptPicker reference unused-safe while inheriting director copyModelRef cleanly
    void scriptPicker;
    return [wrap];
  }

  return {
    renderNovelVideoNodeBody,
    openNovelVideoStudioModal,
  };
}
