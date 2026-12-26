import {
  api,
  el,
  inkFeedback,
  onEvent,
  openURL,
  showStackedModal,
  toast,
} from "../api.js";
import { createTextModelPicker } from "../skills-ui.js";

const PLATFORM_INFO = {
  douyin: { label: "抖音", short: "抖音", tone: "dy" },
  xiaohongshu: { label: "小红书", short: "小红书", tone: "xhs" },
  bilibili: { label: "B站", short: "B站", tone: "bili" },
  youtube: { label: "YouTube", short: "YouTube", tone: "yt" },
  wechat_article: { label: "公众号", short: "公众号", tone: "wx" },
  wechat_gallery: { label: "小绿书", short: "小绿书", tone: "wx" },
  wechat_channels: { label: "视频号", short: "视频号", tone: "wx" },
  x_article: { label: "X", short: "X", tone: "x" },
  x: { label: "X", short: "X", tone: "x" },
  rss: { label: "RSS", short: "RSS", tone: "rss" },
  web: { label: "网页", short: "网页", tone: "web" },
  archive: { label: "热榜", short: "热榜", tone: "rss" },
  other: { label: "其他", short: "其他", tone: "web" },
};

const PROGRESS_STEPS = [
  { key: "collect", step: 1, label: "拉取去重" },
  { key: "score", step: 2, label: "主编打分" },
  { key: "cluster", step: 3, label: "事件合并" },
  { key: "history", step: 4, label: "历史关联" },
  { key: "render", step: 5, label: "生成简报" },
];

const WINDOW_OPTIONS = [
  { value: 24, label: "24小时" },
  { value: 72, label: "3天" },
  { value: 168, label: "7天" },
];

const MAX_ITEM_OPTIONS = [
  { value: 6, label: "6 条精选" },
  { value: 10, label: "10 条标准" },
  { value: 15, label: "15 条全览" },
];

const PER_PLATFORM_OPTIONS = [
  { value: 2, label: "最多 2 条" },
  { value: 4, label: "最多 4 条" },
  { value: 6, label: "最多 6 条" },
  { value: 0, label: "不限制" },
];

const MIN_SCORE_OPTIONS = [
  { value: 6.0, label: "6.0 宽松" },
  { value: 6.5, label: "6.5 推荐" },
  { value: 7.5, label: "7.5 严选" },
];

const SOURCE_OPTIONS = [
  { id: "radar", label: "对标雷达", desc: "长期追踪的对标博主动态" },
  { id: "vault", label: "爆款库", desc: "你收藏沉淀的高分样本" },
  { id: "archive", label: "热榜快照", desc: "近期采集的各平台热点榜单" },
];

const FILTER_OPTIONS = [
  { id: "all", label: "全部" },
  { id: "high", label: "高分 8+" },
  { id: "multi", label: "多源共振" },
  { id: "history", label: "有历史关联" },
];

const HISTORY_KIND_LABEL = {
  viral: "爆款库",
  article: "文章库",
  briefing: "往期简报",
};

// Lightweight in-memory + localStorage snapshot so Home/Viral render instantaneously
// on frame 0 ("开箱即有") and silently refresh in the background (#947).
const BRIEFING_CACHE_KEY = "handraw_briefing_latest_v1";

function loadPersistedBriefingLatest() {
  try {
    const raw = JSON.parse(localStorage.getItem(BRIEFING_CACHE_KEY) || "null");
    if (raw && typeof raw === "object" && !Array.isArray(raw)) return raw;
  } catch {}
  return null;
}

function savePersistedBriefingLatest(res) {
  if (!res || typeof res !== "object") return;
  try {
    const slimRun = res.run && typeof res.run === "object"
      ? { ...res.run, markdown: "" }
      : null;
    localStorage.setItem(BRIEFING_CACHE_KEY, JSON.stringify({
      ok: true,
      run: slimRun,
      recentRuns: Array.isArray(res.recentRuns) ? res.recentRuns.slice(0, 14) : [],
      profiles: Array.isArray(res.profiles) ? res.profiles : [],
      editors: Array.isArray(res.editors) ? res.editors : [],
      settings: res.settings || {},
      runningJob: null,
      hasLocalSources: Boolean(res.hasLocalSources),
    }));
  } catch {}
}

function briefingLatestSignature(res) {
  const r = res?.run;
  const clusters = Array.isArray(r?.clusters) ? r.clusters : [];
  const fbSig = clusters.map((c) => `${c.id}:${c.feedback || ""}`).join(",");
  return [
    r?.id || "",
    r?.status || "",
    clusters.length,
    fbSig,
    res?.hasLocalSources ? 1 : 0,
    res?.runningJob?.runId || "",
    res?.runningJob?.stepIndex || 0,
    res?.settings?.profileId || "",
    res?.settings?.editorId || "",
    Array.isArray(res?.recentRuns) ? res.recentRuns.length : 0,
  ].join("|");
}

let _cachedLatest = loadPersistedBriefingLatest();
let _cachedAt = 0;

function getPlatformMeta(plat) {
  const key = String(plat || "").trim().toLowerCase();
  return PLATFORM_INFO[key] || { label: key || "内容源", short: key ? key.slice(0, 4) : "来源", tone: "web" };
}

function formatCompactCount(n) {
  const num = Number(n || 0);
  if (!Number.isFinite(num) || num <= 0) return "";
  if (num >= 10000) return `${(num / 10000).toFixed(num >= 100000 ? 0 : 1)}万`;
  if (num >= 1000) return `${(num / 1000).toFixed(1)}k`;
  return String(Math.round(num));
}

function formatRelativeTime(iso) {
  const raw = String(iso || "").trim();
  if (!raw) return "";
  const ts = Date.parse(raw);
  if (!Number.isFinite(ts)) return raw.slice(0, 10);
  const diffSec = Math.max(0, Math.floor((Date.now() - ts) / 1000));
  if (diffSec < 60) return "刚刚";
  if (diffSec < 3600) return `${Math.floor(diffSec / 60)}分钟前`;
  if (diffSec < 86400) return `${Math.floor(diffSec / 3600)}小时前`;
  const days = Math.floor(diffSec / 86400);
  if (days === 1) return "昨天";
  if (days < 7) return `${days}天前`;
  const d = new Date(ts);
  return `${d.getMonth() + 1}月${d.getDate()}日`;
}

function formatDatePill(dateKey) {
  const raw = String(dateKey || "").trim();
  if (!raw) return "今日";
  const now = new Date();
  const todayKey = `${now.getFullYear()}-${String(now.getMonth() + 1).padStart(2, "0")}-${String(now.getDate()).padStart(2, "0")}`;
  if (raw === todayKey) return "今天";
  const yest = new Date(now.getTime() - 86400000);
  const yestKey = `${yest.getFullYear()}-${String(yest.getMonth() + 1).padStart(2, "0")}-${String(yest.getDate()).padStart(2, "0")}`;
  if (raw === yestKey) return "昨天";
  const parts = raw.split("-");
  if (parts.length === 3) return `${Number(parts[1])}/${Number(parts[2])}`;
  return raw;
}

function getScoreTier(score) {
  const s = Number(score || 0);
  if (s >= 8.5) return { key: "must", label: "必看", text: s.toFixed(1) };
  if (s >= 7.5) return { key: "pick", label: "优选", text: s.toFixed(1) };
  if (s >= 6.5) return { key: "watch", label: "关注", text: s.toFixed(1) };
  return { key: "backup", label: "备选", text: s > 0 ? s.toFixed(1) : "-" };
}

function isImeKeyEvent(e) {
  return Boolean(e?.isComposing || e?.keyCode === 229);
}

function buildSeedPrompt(cluster) {
  const parts = [];
  if (cluster.title) parts.push(`选题线索：${cluster.title}`);
  if (cluster.summary) parts.push(`核心内容：${cluster.summary}`);
  if (cluster.angle) parts.push(`切入角度：${cluster.angle}`);
  if (cluster.reason) parts.push(`推荐理由：${cluster.reason}`);
  if (Array.isArray(cluster.tags) && cluster.tags.length) {
    parts.push(`相关标签：${cluster.tags.map((t) => `#${t}`).join(" ")}`);
  }
  const sources = Array.isArray(cluster.relatedSources) ? cluster.relatedSources.slice(0, 4) : [];
  if (sources.length) {
    parts.push("参考来源：\n" + sources.map((s) => `- ${s.title || ""}${s.author ? `（${s.author}）` : ""}`).join("\n"));
  }
  return parts.join("\n\n").trim();
}

function buildCanvasPayload(cluster) {
  const lines = [];
  if (cluster.summary) lines.push(cluster.summary);
  if (cluster.angle) lines.push(`切入角度：${cluster.angle}`);
  if (cluster.reason) lines.push(`核心亮点：${cluster.reason}`);
  const sources = Array.isArray(cluster.relatedSources) ? cluster.relatedSources.slice(0, 3) : [];
  if (sources.length) {
    lines.push("关联素材：\n" + sources.map((s) => `· ${s.title || ""}${s.summary ? `：${s.summary}` : ""}`).join("\n"));
  }
  const script = lines.join("\n\n").trim() || String(cluster.title || "每日简报选题").trim();
  return {
    title: String(cluster.title || "每日简报选题").trim(),
    script,
    hook: String(cluster.angle || cluster.summary || cluster.title || "").trim(),
    platform: String(cluster.primaryPlatform || "").trim(),
    sourceUrl: String(cluster.primaryUrl || "").trim(),
  };
}

function resolveStepIndex(job) {
  if (!job) return 1;
  const idx = Number(job.stepIndex || 0);
  if (idx >= 1 && idx <= PROGRESS_STEPS.length) return idx;
  const hit = PROGRESS_STEPS.find((s) => s.key === String(job.stage || ""));
  return hit ? hit.step : 1;
}

function createProgressView(job) {
  const stepIdx = resolveStepIndex(job);
  const pct = Math.max(6, Math.min(100, Number(job?.percent || Math.round((stepIdx / PROGRESS_STEPS.length) * 100))));
  const label = String(job?.label || "正在为你整理今日专属简报…").trim();
  const cachedHits = Number(job?.cachedHits || 0);
  const llmScored = Number(job?.llmScored || 0);

  const stageNodes = PROGRESS_STEPS.map((st) => {
    const stateCls = st.step < stepIdx ? "is-done" : (st.step === stepIdx ? "is-active" : "is-pending");
    return el("div", { class: `brf-step-node ${stateCls}`, "data-step": String(st.step) },
      el("span", { class: "brf-step-dot", "aria-hidden": "true" }, st.step < stepIdx ? "✓" : String(st.step)),
      el("span", { class: "brf-step-label" }, st.label)
    );
  });

  const statsBits = [];
  if (cachedHits > 0) statsBits.push(`复用已评 ${cachedHits} 条`);
  if (llmScored > 0) statsBits.push(`新评 ${llmScored} 条`);

  const statusTextEl = el("span", { class: "brf-progress-label" }, label);
  const statsTextEl = el("span", { class: "brf-progress-meta muted" }, statsBits.join(" · "));
  const pctTextEl = el("span", { class: "brf-progress-pct" }, `${pct}%`);
  const barFillEl = el("div", { class: "brf-progress-fill", style: { width: `${pct}%` } });
  const stepsWrap = el("div", { class: "brf-steps-rail" }, ...stageNodes);

  const root = el("div", { class: "brf-progress-card", role: "status", "aria-live": "polite" },
    el("div", { class: "brf-progress-top" },
      el("div", { class: "brf-progress-title-wrap" },
        el("span", { class: "brf-pen-spinner", "aria-hidden": "true" }),
        statusTextEl
      ),
      el("div", { class: "brf-progress-right" },
        statsTextEl,
        pctTextEl
      )
    ),
    el("div", { class: "brf-progress-track" }, barFillEl),
    stepsWrap
  );

  function update(nextJob) {
    const sIdx = resolveStepIndex(nextJob);
    const nextPct = Math.max(6, Math.min(100, Number(nextJob?.percent || Math.round((sIdx / PROGRESS_STEPS.length) * 100))));
    statusTextEl.textContent = String(nextJob?.label || "正在为你整理今日专属简报…").trim();
    pctTextEl.textContent = `${nextPct}%`;
    barFillEl.style.width = `${nextPct}%`;
    const cHits = Number(nextJob?.cachedHits || 0);
    const lScored = Number(nextJob?.llmScored || 0);
    const bits = [];
    if (cHits > 0) bits.push(`复用已评 ${cHits} 条`);
    if (lScored > 0) bits.push(`新评 ${lScored} 条`);
    statsTextEl.textContent = bits.join(" · ");
    stageNodes.forEach((node, i) => {
      const stepNum = i + 1;
      node.classList.toggle("is-done", stepNum < sIdx);
      node.classList.toggle("is-active", stepNum === sIdx);
      node.classList.toggle("is-pending", stepNum > sIdx);
      const dot = node.querySelector(".brf-step-dot");
      if (dot) dot.textContent = stepNum < sIdx ? "✓" : String(stepNum);
    });
  }

  return { el: root, update };
}

/**
 * Shared Settings Modal (NO <select>, visual profile/editor cards, pills, text model picker, auto schedule).
 */
export async function openBriefingSettingsModal({
  profiles = [],
  editors = [],
  settings = {},
  onSaved = null,
} = {}) {
  const [freshSettingsRes, modelsRes] = await Promise.all([
    api("GET", "/api/briefing/settings").catch(() => ({ settings })),
    api("GET", "/api/models").catch(() => ({})),
  ]);

  const srcSett = freshSettingsRes?.settings || settings || {};
  const draft = {
    profileId: String(srcSett.profileId || profiles[0]?.id || "creator_viral"),
    editorId: String(srcSett.editorId || ""),
    windowHours: Number(srcSett.windowHours || 24),
    maxItems: Number(srcSett.maxItems || 10),
    maxPerPlatform: Number(srcSett.maxPerPlatform ?? 4),
    minScore: Number(srcSett.minScore || 6.5),
    sources: Array.isArray(srcSett.sources) && srcSett.sources.length
      ? srcSett.sources.slice()
      : ["radar", "vault"],
    modelRef: String(srcSett.modelRef || ""),
    autoEnabled: Boolean(srcSett.autoEnabled),
    autoTime: String(srcSett.autoTime || "08:00"),
    maxNewScoreItems: Number(srcSett.maxNewScoreItems || 60),
  };

  // Visual profile & Topic Editor card list (HP-001: zero <select>)
  const profileCards = [];
  const editorCards = [];

  const syncProfileSelection = () => {
    profileCards.forEach(({ id, card }) => {
      const active = !draft.editorId && draft.profileId === id;
      card.classList.toggle("is-selected", active);
      card.setAttribute("aria-pressed", String(active));
    });
    editorCards.forEach(({ id, card }) => {
      const active = Boolean(draft.editorId) && draft.editorId === id;
      card.classList.toggle("is-selected", active);
      card.setAttribute("aria-pressed", String(active));
    });
  };

  const fallbackProfiles = profiles.length ? profiles : [
    { id: "creator_viral", name: "爆款图文与短视频猎手", badge: "内容创作", tagline: "聚焦高互动案例、爆款结构与可复刻切入点", focusTags: ["爆款结构", "高互动", "可复刻"] },
    { id: "ai_tech_radar", name: "AI 与效率工具雷达", badge: "前沿动态", tagline: "筛出新模型、实用工作流与高价值工具更新", focusTags: ["新工具", "工作流", "产品发布"] },
    { id: "deep_column", name: "深度观点与行业专栏", badge: "深度长文", tagline: "适合公众号与专栏作者的趋势洞察与争议话题", focusTags: ["行业趋势", "深度观点", "长文题材"] },
  ];

  const profileGrid = el("div", { class: "brf-profile-grid" },
    ...fallbackProfiles.map((p) => {
      const card = el("button", {
        type: "button",
        class: "brf-profile-card",
        "aria-pressed": "false",
        onClick: () => {
          draft.profileId = p.id;
          draft.editorId = "";
          syncProfileSelection();
        },
      },
        el("div", { class: "brf-profile-card-top" },
          el("span", { class: "brf-profile-badge" }, p.badge || "内置方案"),
          el("span", { class: "brf-profile-check", "aria-hidden": "true" }, "✓")
        ),
        el("div", { class: "brf-profile-name" }, p.name || p.id),
        p.tagline ? el("div", { class: "brf-profile-tagline" }, p.tagline) : null,
        Array.isArray(p.focusTags) && p.focusTags.length
          ? el("div", { class: "brf-profile-tags" }, ...p.focusTags.slice(0, 4).map((t) => el("span", { class: "brf-mini-tag" }, `#${t}`)))
          : null
      );
      profileCards.push({ id: p.id, card });
      return card;
    })
  );

  let editorsSection = null;
  if (Array.isArray(editors) && editors.length > 0) {
    const editorGrid = el("div", { class: "brf-editor-grid" },
      ...editors.map((ed) => {
        const card = el("button", {
          type: "button",
          class: "brf-profile-card is-editor",
          "aria-pressed": "false",
          onClick: () => {
            draft.editorId = ed.id;
            syncProfileSelection();
          },
        },
          el("div", { class: "brf-profile-card-top" },
            el("span", { class: "brf-profile-badge is-editor" }, ed.platform ? `${getPlatformMeta(ed.platform).short} 主编` : "专属主编"),
            el("span", { class: "brf-profile-check", "aria-hidden": "true" }, "✓")
          ),
          el("div", { class: "brf-profile-name" }, ed.name || "未命名主编"),
          el("div", { class: "brf-profile-tagline" }, [ed.niche, ed.version ? `v${ed.version}` : ""].filter(Boolean).join(" · ") || "按你的历史点赞与选题标准筛选")
        );
        editorCards.push({ id: ed.id, card });
        return card;
      })
    );
    editorsSection = el("div", { class: "brf-sett-group" },
      el("div", { class: "brf-sett-label" }, "或直接使用我的专属主编"),
      el("p", { class: "brf-sett-hint muted" }, "选用你在「选题决策」培养的专属主编，简报会按你的账号定位打分。"),
      editorGrid
    );
  }
  syncProfileSelection();

  function buildPillSelector(options, getVal, setVal) {
    const btns = [];
    const sync = () => {
      const cur = getVal();
      btns.forEach(({ value, btn }) => {
        const act = cur === value;
        btn.classList.toggle("is-active", act);
        btn.setAttribute("aria-pressed", String(act));
      });
    };
    const row = el("div", { class: "brf-pill-row" },
      ...options.map((opt) => {
        const btn = el("button", {
          type: "button",
          class: "brf-pill-btn",
          "aria-pressed": "false",
          onClick: () => {
            setVal(opt.value);
            sync();
          },
        }, opt.label);
        btns.push({ value: opt.value, btn });
        return btn;
      })
    );
    sync();
    return row;
  }

  // Source toggles (checkbox cards)
  const sourceWrap = el("div", { class: "brf-source-grid" },
    ...SOURCE_OPTIONS.map((opt) => {
      const isChecked = () => draft.sources.includes(opt.id);
      const cb = el("input", {
        type: "checkbox",
        checked: isChecked(),
        class: "brf-source-cb",
        onChange: () => {
          if (cb.checked) {
            if (!draft.sources.includes(opt.id)) draft.sources.push(opt.id);
          } else {
            if (draft.sources.length <= 1) {
              cb.checked = true;
              toast("请至少保留一个内容来源");
              return;
            }
            draft.sources = draft.sources.filter((x) => x !== opt.id);
          }
          card.classList.toggle("is-checked", cb.checked);
        },
      });
      const card = el("label", { class: "brf-source-card" + (isChecked() ? " is-checked" : "") },
        cb,
        el("div", { class: "brf-source-text" },
          el("strong", null, opt.label),
          el("span", { class: "muted" }, opt.desc)
        )
      );
      return card;
    })
  );

  // Text model picker (shared skills-ui picker, zero raw <select>)
  const modelPicker = createTextModelPicker(
    modelsRes,
    draft.modelRef,
    "briefing",
    (val) => { draft.modelRef = String(val || ""); },
    { allowEmpty: true, emptyLabel: "跟随默认文字模型" }
  );

  // Auto daily schedule toggle + time input (IME guarded)
  const timeInput = el("input", {
    type: "time",
    class: "input brf-time-input",
    value: /^\d{2}:\d{2}$/.test(draft.autoTime) ? draft.autoTime : "08:00",
    "aria-label": "每日自动生成时间",
    onInput: (e) => {
      if (e.isComposing) return;
      draft.autoTime = String(e.target.value || "08:00").trim();
    },
    onKeydown: (e) => {
      if (isImeKeyEvent(e)) return;
    },
  });
  const timeWrap = el("div", { class: "brf-auto-time-wrap", hidden: !draft.autoEnabled },
    el("span", { class: "muted" }, "每天生成时间："),
    timeInput
  );
  const autoSwitch = el("input", {
    type: "checkbox",
    class: "brf-switch-input",
    checked: draft.autoEnabled,
    onChange: () => {
      draft.autoEnabled = Boolean(autoSwitch.checked);
      timeWrap.hidden = !draft.autoEnabled;
      autoRow.classList.toggle("is-on", draft.autoEnabled);
    },
  });
  const autoRow = el("div", { class: "brf-auto-card" + (draft.autoEnabled ? " is-on" : "") },
    el("label", { class: "brf-auto-toggle-label" },
      autoSwitch,
      el("span", { class: "brf-switch-track", "aria-hidden": "true" }),
      el("div", { class: "brf-auto-copy" },
        el("strong", null, "每天定时自动生成早报"),
        el("span", { class: "muted" }, "软件打开时到点自动汇总昨日精选，默认关闭，随时可停")
      )
    ),
    timeWrap
  );

  const body = el("div", { class: "brf-sett-body" },
    el("div", { class: "brf-sett-group" },
      el("div", { class: "brf-sett-label" }, "简报关注方向"),
      el("p", { class: "brf-sett-hint muted" }, "选一个最贴近你日常创作的筛选风格，AI 会优先挑出匹配度最高的内容。"),
      profileGrid
    ),
    editorsSection,
    el("div", { class: "brf-sett-grid-2" },
      el("div", { class: "brf-sett-group" },
        el("div", { class: "brf-sett-label" }, "汇总时间范围"),
        buildPillSelector(WINDOW_OPTIONS, () => draft.windowHours, (v) => { draft.windowHours = v; })
      ),
      el("div", { class: "brf-sett-group" },
        el("div", { class: "brf-sett-label" }, "每期精选条数"),
        buildPillSelector(MAX_ITEM_OPTIONS, () => draft.maxItems, (v) => { draft.maxItems = v; })
      )
    ),
    el("div", { class: "brf-sett-grid-2" },
      el("div", { class: "brf-sett-group" },
        el("div", { class: "brf-sett-label" }, "单平台占比上限"),
        buildPillSelector(PER_PLATFORM_OPTIONS, () => draft.maxPerPlatform, (v) => { draft.maxPerPlatform = v; })
      ),
      el("div", { class: "brf-sett-group" },
        el("div", { class: "brf-sett-label" }, "入选门槛"),
        buildPillSelector(MIN_SCORE_OPTIONS, () => draft.minScore, (v) => { draft.minScore = v; })
      )
    ),
    el("div", { class: "brf-sett-group" },
      el("div", { class: "brf-sett-label" }, "参与汇总的本地来源"),
      sourceWrap
    ),
    el("div", { class: "brf-sett-group" },
      el("div", { class: "brf-sett-label" }, "评分与总结模型"),
      el("div", { class: "brf-model-row" }, modelPicker.el)
    ),
    el("div", { class: "brf-sett-group" }, autoRow)
  );

  let dlg = null;
  const cancelBtn = el("button", {
    type: "button",
    class: "btn",
    onClick: () => dlg?._closeSelf?.(),
  }, "取消");

  const saveBtn = el("button", {
    type: "button",
    class: "btn btn-primary",
    onClick: async () => {
      if (draft.autoEnabled && !/^\d{2}:\d{2}$/.test(draft.autoTime)) {
        toast("请输入有效的定时时间（例如 08:00）");
        return;
      }
      saveBtn.disabled = true;
      const orig = saveBtn.textContent;
      saveBtn.textContent = "保存中…";
      try {
        const res = await api("PUT", "/api/briefing/settings", draft);
        const saved = res?.settings || draft;
        if (_cachedLatest) {
          _cachedLatest = { ..._cachedLatest, settings: saved };
          savePersistedBriefingLatest(_cachedLatest);
        }
        inkFeedback("简报设置已保存", { anchor: saveBtn, icon: "check" });
        dlg?._closeSelf?.();
        if (typeof onSaved === "function") onSaved(saved);
      } catch (err) {
        toast(err?.message || "保存简报设置失败");
      } finally {
        if (saveBtn.isConnected) {
          saveBtn.disabled = false;
          saveBtn.textContent = orig;
        }
      }
    },
  }, "保存设置");

  dlg = showStackedModal("每日简报设置", body, [cancelBtn, saveBtn], { className: "modal-lg brf-settings-modal" });
  return dlg;
}

/**
 * Mounts the Personal Daily Creative Briefing view.
 * Supports:
 *   variant: "home" (2-column editorial Master-Detail briefing for Home dual tab)
 *   variant: "full" (full Viral Radar briefing workbench with multi-column magazine grid, history pills, filters, settings & fallback signals)
 */
export function mountBriefingView(host, ctx, opts = {}) {
  const variant = opts.variant === "home" ? "home" : "full";
  let collapsed = variant === "full" ? Boolean(opts.collapsed) : false;
  const fallbackSignals = Array.isArray(opts.fallbackSignals) ? opts.fallbackSignals : [];

  const state = {
    loading: !_cachedLatest,
    error: "",
    run: _cachedLatest?.run || null,
    recentRuns: Array.isArray(_cachedLatest?.recentRuns) ? _cachedLatest.recentRuns : [],
    profiles: Array.isArray(_cachedLatest?.profiles) ? _cachedLatest.profiles : [],
    editors: Array.isArray(_cachedLatest?.editors) ? _cachedLatest.editors : [],
    settings: _cachedLatest?.settings || {},
    settingsLoaded: Boolean(_cachedLatest?.settings),
    runningJob: _cachedLatest?.runningJob || null,
    hasLocalSources: Boolean(_cachedLatest?.hasLocalSources),
    activeRunId: String(opts.initialRunId || _cachedLatest?.run?.id || ""),
    filter: "all",
    homeActiveIdx: 0,
    generating: Boolean(_cachedLatest?.runningJob),
  };

  const root = el("div", { class: `brf-root is-${variant}` + (collapsed ? " is-collapsed" : "") });
  host.replaceChildren(root);

  let progressCtrl = null;
  let unsubSSE = null;
  let destroyed = false;
  let loadSeq = 0;

  function clampHomeActiveIdx(clusters, resetIfChanged = false) {
    if (resetIfChanged) {
      state.homeActiveIdx = 0;
      return;
    }
    const maxLen = Math.min(6, Array.isArray(clusters) ? clusters.length : 0);
    if (maxLen <= 0) {
      state.homeActiveIdx = 0;
    } else if (state.homeActiveIdx < 0 || state.homeActiveIdx >= maxLen) {
      state.homeActiveIdx = 0;
    }
  }

  function notifyMeta() {
    if (typeof opts.onMetaChange !== "function") return;
    const run = state.run;
    const activeEditor = state.editors.find((e) => e.id && e.id === (run?.editorId || state.settings?.editorId));
    const activeProfile = state.profiles.find((p) => p.id === (run?.profileId || state.settings?.profileId));
    opts.onMetaChange({
      hasRun: Boolean(run && Array.isArray(run.clusters) && run.clusters.length > 0),
      hasLocalSources: Boolean(state.hasLocalSources),
      running: Boolean(state.runningJob),
      dateKey: run?.dateKey || "",
      clusterCount: Array.isArray(run?.clusters) ? run.clusters.length : 0,
      profileLabel: activeEditor?.name || run?.editorName || run?.profileName || activeProfile?.name || "",
      run,
    });
  }

  async function loadLatest({ silent = false } = {}) {
    const seq = ++loadSeq;
    if (!silent && !state.run && !state.runningJob) {
      state.loading = true;
      state.error = "";
      render();
    }
    try {
      const res = await api("GET", "/api/briefing/latest");
      if (destroyed || !root.isConnected || seq !== loadSeq) return;
      const prevSig = briefingLatestSignature({
        run: state.run,
        hasLocalSources: state.hasLocalSources,
        runningJob: state.runningJob,
        settings: state.settings,
        recentRuns: state.recentRuns,
      });
      const hadRendered = Boolean(state.run || !state.loading);
      _cachedLatest = res;
      _cachedAt = Date.now();
      savePersistedBriefingLatest(res);
      state.loading = false;
      state.error = "";
      state.profiles = Array.isArray(res?.profiles) ? res.profiles : [];
      state.editors = Array.isArray(res?.editors) ? res.editors : [];
      state.settings = res?.settings || {};
      state.settingsLoaded = Boolean(res?.settings);
      state.recentRuns = Array.isArray(res?.recentRuns) ? res.recentRuns : [];
      state.runningJob = res?.runningJob || null;
      state.generating = Boolean(res?.runningJob);
      state.hasLocalSources = Boolean(res?.hasLocalSources);

      if (opts.initialRunId && opts.initialRunId !== res?.run?.id) {
        const targetId = opts.initialRunId;
        opts.initialRunId = "";
        await loadRunById(targetId);
        return;
      }

      const prevRunId = state.run?.id || "";
      state.run = res?.run || null;
      state.activeRunId = state.run?.id || "";
      const nextSig = briefingLatestSignature(res);
      clampHomeActiveIdx(state.run?.clusters, Boolean(state.activeRunId && state.activeRunId !== prevRunId));
      // Avoid unnecessary DOM replacement on silent SWR refresh when nothing changed (#947).
      if (!silent || !hadRendered || prevSig !== nextSig) {
        render();
      }
      notifyMeta();
      if (typeof opts.onLoaded === "function") {
        opts.onLoaded(res);
      }
    } catch (err) {
      if (destroyed || !root.isConnected || seq !== loadSeq) return;
      state.loading = false;
      state.generating = false;
      state.runningJob = null;
      state.error = err?.message || "加载每日简报失败";
      render();
      notifyMeta();
    }
  }

  async function loadRunById(runId) {
    const id = String(runId || "").trim();
    if (!id) return;
    const seq = ++loadSeq;
    try {
      const res = await api("GET", `/api/briefing/${encodeURIComponent(id)}`);
      if (destroyed || !root.isConnected || seq !== loadSeq) return;
      if (res?.run) {
        state.run = res.run;
        state.activeRunId = res.run.id;
        state.filter = "all";
        clampHomeActiveIdx(res.run.clusters, true);
        render();
        notifyMeta();
      }
    } catch (err) {
      if (!destroyed) toast(err?.message || "加载往期简报失败");
    }
  }

  async function triggerGenerate(btnEl = null, extra = {}) {
    if (state.generating) {
      toast("简报正在生成中，请稍候…");
      return;
    }
    state.generating = true;
    if (collapsed && variant === "full") {
      collapsed = false;
      root.classList.remove("is-collapsed");
      opts.onToggleCollapse?.(false);
    }
    const origLabel = btnEl ? btnEl.textContent : "";
    if (btnEl) {
      btnEl.disabled = true;
      btnEl.textContent = "生成中…";
    }
    try {
      const body = {};
      if (state.settingsLoaded && state.settings) {
        if (state.settings.profileId) body.profileId = state.settings.profileId;
        if (state.settings.editorId) body.editorId = state.settings.editorId;
        if (Number(state.settings.windowHours) > 0) body.windowHours = Number(state.settings.windowHours);
        if (Number(state.settings.maxItems) > 0) body.maxItems = Number(state.settings.maxItems);
        if (state.settings.maxPerPlatform !== undefined && state.settings.maxPerPlatform !== null) {
          body.maxPerPlatform = Number(state.settings.maxPerPlatform);
        }
        if (state.settings.minScore !== undefined && state.settings.minScore !== null) {
          body.minScore = Number(state.settings.minScore);
        }
        if (Array.isArray(state.settings.sources) && state.settings.sources.length) {
          body.sources = state.settings.sources;
        }
        if (state.settings.modelRef) body.modelRef = state.settings.modelRef;
      }
      Object.assign(body, extra);
      const res = await api("POST", "/api/briefing/generate", body);
      if (destroyed || !root.isConnected) return;
      state.runningJob = res?.runningJob || {
        runId: res?.runId || "",
        stage: "collect",
        stepIndex: 1,
        totalSteps: 5,
        label: "正在拉取本地素材并去重整理…",
        percent: 12,
      };
      render();
      notifyMeta();
    } catch (err) {
      const msg = String(err?.message || "");
      // 409 Conflict: generation already running — show running state gracefully
      if (err?.status === 409 || msg.includes("进行中") || msg.includes("running")) {
        toast("已有简报任务正在运行，正在同步进度…");
        void loadLatest({ silent: true });
      } else {
        state.generating = false;
        state.runningJob = null;
        toast(msg || "启动简报生成失败");
        render();
        notifyMeta();
      }
    } finally {
      if (btnEl && btnEl.isConnected && !state.generating) {
        btnEl.disabled = false;
        btnEl.textContent = origLabel || "✨ 立即生成";
      }
    }
  }

  async function exportBriefingToArticle(runId, clusterId = "", btnEl = null, { openAssistant = false } = {}) {
    if (!runId) return;
    const orig = btnEl ? btnEl.textContent : "";
    if (btnEl) {
      btnEl.disabled = true;
      btnEl.textContent = "导出中…";
    }
    try {
      const res = await api("POST", `/api/briefing/${encodeURIComponent(runId)}/export-article`, {
        clusterId: clusterId || "",
      });
      if (!res?.path) throw new Error("未返回文章路径");
      toast(clusterId ? "已生成选题草稿，正在打开文章工作台…" : "已将本期简报存入文章库");
      if (ctx?.go) {
        if (openAssistant) {
          ctx.go("article", {
            openVaultFile: res.path,
            openAiAssistant: true,
            aiNewSession: true,
            aiMode: "write",
          });
        } else {
          ctx.go("article", { openVaultFile: res.path });
        }
      }
    } catch (err) {
      toast(err?.message || "导出到文章库失败");
    } finally {
      if (btnEl && btnEl.isConnected) {
        btnEl.disabled = false;
        btnEl.textContent = orig;
      }
    }
  }

  async function openSettings() {
    await openBriefingSettingsModal({
      profiles: state.profiles,
      editors: state.editors,
      settings: state.settings,
      onSaved: (saved) => {
        state.settings = saved;
        render();
        notifyMeta();
      },
    });
  }

  function createFeedbackControls(cluster, run) {
    let currentVerdict = String(cluster.feedback || "").toLowerCase();
    let fbBusy = false;

    const upBtn = el("button", {
      type: "button",
      class: "brf-fb-btn" + (currentVerdict === "up" ? " is-up" : ""),
      title: "这类选题很有用，以后多推",
      "aria-label": "喜欢这类选题",
      "aria-pressed": String(currentVerdict === "up"),
      onClick: () => void submitFeedback("up"),
    }, "👍");

    const downBtn = el("button", {
      type: "button",
      class: "brf-fb-btn" + (currentVerdict === "down" ? " is-down" : ""),
      title: "这类不感兴趣，以后少推",
      "aria-label": "减少这类选题",
      "aria-pressed": String(currentVerdict === "down"),
      onClick: () => void submitFeedback("down"),
    }, "👎");

    async function submitFeedback(target) {
      if (fbBusy) return;
      const next = currentVerdict === target ? "clear" : target;
      const prev = currentVerdict;
      currentVerdict = next === "clear" ? "" : next;
      cluster.feedback = currentVerdict;
      const syncBtns = () => {
        upBtn.classList.toggle("is-up", currentVerdict === "up");
        upBtn.setAttribute("aria-pressed", String(currentVerdict === "up"));
        downBtn.classList.toggle("is-down", currentVerdict === "down");
        downBtn.setAttribute("aria-pressed", String(currentVerdict === "down"));
      };
      syncBtns();
      fbBusy = true;
      try {
        await api("POST", "/api/briefing/feedback", {
          itemKey: cluster.primaryItemKey || cluster.id || "",
          title: cluster.title || "",
          platform: cluster.primaryPlatform || "",
          verdict: next,
          tags: Array.isArray(cluster.tags) ? cluster.tags : [],
          reason: cluster.reason || "",
          editorId: run?.editorId || state.settings?.editorId || "",
          syncToEditor: Boolean(run?.editorId || state.settings?.editorId),
        });
        if (next === "up") inkFeedback("已记住偏好，以后优先推这类", { anchor: upBtn, icon: "heart" });
        else if (next === "down") inkFeedback("已标记降权，以后减少这类", { anchor: downBtn, icon: "check" });
      } catch (err) {
        currentVerdict = prev;
        cluster.feedback = prev;
        syncBtns();
        toast(err?.message || "保存反馈失败");
      } finally {
        fbBusy = false;
      }
    }

    return el("div", { class: "brf-fb-group" }, upBtn, downBtn);
  }

  function createActionButtons(cluster, run) {
    const btnTopicEditor = el("button", {
      type: "button",
      class: "brf-action-btn",
      title: "带着这条线索进入选题决策台深挖角度",
      onClick: () => {
        ctx?.go?.("viral", {
          tab: "editor",
          seedPrompt: buildSeedPrompt(cluster),
          editorId: run?.editorId || state.settings?.editorId || "",
        });
      },
    }, "🎯 选题决策");

    const btnWriteArticle = el("button", {
      type: "button",
      class: "brf-action-btn",
      title: "导出为选题大纲并在文章工作台直接开始写作",
      onClick: (e) => void exportBriefingToArticle(run?.id, cluster.id, e.currentTarget, { openAssistant: true }),
    }, "✍️ 写文章");

    const btnCanvas = el("button", {
      type: "button",
      class: "brf-action-btn",
      title: "送入自由画布策划图文卡片或配图分镜",
      onClick: () => {
        ctx?.go?.("canvas", { fromTranscript: buildCanvasPayload(cluster) });
      },
    }, "🎨 进画布");

    let btnSecondary = null;
    if (cluster.primarySourceKind === "radar" && cluster.primarySourceId) {
      btnSecondary = el("button", {
        type: "button",
        class: "brf-action-btn is-subtle",
        title: "深度抓取这条对标作品的完整正文与详情",
        onClick: async (e) => {
          const btn = e.currentTarget;
          const orig = btn.textContent;
          btn.disabled = true;
          btn.textContent = "抓取中…";
          try {
            const res = await api(
              "POST",
              `/api/viral/radar/posts/${encodeURIComponent(cluster.primarySourceId)}/deep-fetch`,
              { force: false }
            );
            if (res?.job?.status === "done") {
              toast(res.job.message || "已获取完整全文");
            } else {
              toast("已加入独立抓全文队列，完成后可在对标雷达查看");
            }
          } catch (err) {
            toast(err?.message || "抓取全文失败");
          } finally {
            if (btn.isConnected) {
              btn.disabled = false;
              btn.textContent = orig;
            }
          }
        },
      }, "🔍 抓全文");
    } else if (cluster.primaryUrl) {
      btnSecondary = el("a", {
        class: "brf-action-btn is-subtle",
        href: cluster.primaryUrl,
        title: "在浏览器中打开原文",
        onClick: (e) => {
          e.preventDefault();
          void openURL(cluster.primaryUrl).catch((err) => toast(err?.message || "打开原文失败"));
        },
      }, "↗ 原文");
    }

    return [btnTopicEditor, btnWriteArticle, btnCanvas, btnSecondary].filter(Boolean);
  }

  function buildRelatedSourcesList(relatedSources) {
    return el("div", { class: "brf-rel-list" },
      ...relatedSources.map((src) => {
        const sp = getPlatformMeta(src.platform);
        const linkNode = src.url
          ? el("a", {
              class: "brf-rel-title",
              href: src.url,
              onClick: (e) => {
                e.preventDefault();
                void openURL(src.url).catch((err) => toast(err?.message || "打开链接失败"));
              },
            }, src.title || src.url)
          : el("span", { class: "brf-rel-title" }, src.title || "相关线索");
        return el("div", { class: "brf-rel-item" },
          el("div", { class: "brf-rel-head" },
            el("span", { class: `vr-plat-badge is-${sp.tone} brf-plat-inline` }, sp.short),
            linkNode,
            src.author ? el("span", { class: "muted brf-rel-author" }, src.author) : null,
            Number(src.score || 0) > 0 ? el("span", { class: "brf-rel-score" }, Number(src.score).toFixed(1)) : null
          ),
          src.summary ? el("p", { class: "brf-rel-sum muted" }, src.summary) : null
        );
      })
    );
  }

  function buildHistoryLinksList(historyLinks) {
    return el("div", { class: "brf-hist-list" },
      ...historyLinks.map((hl) => {
        const kLabel = HISTORY_KIND_LABEL[hl.kind] || "相关记录";
        return el("button", {
          type: "button",
          class: "brf-hist-item",
          onClick: () => {
            if (hl.kind === "article" && hl.id) {
              ctx?.go?.("article", { openVaultFile: hl.id });
            } else if (hl.kind === "briefing" && hl.id) {
              if (variant === "full") {
                void loadRunById(hl.id);
              } else {
                ctx?.go?.("viral", { tab: "radar", expandBriefing: true, briefingRunId: hl.id });
              }
            } else {
              ctx?.go?.("viral", { tab: "vault", openVaultItemId: hl.id || "" });
            }
          },
        },
          el("span", { class: `brf-hist-kind is-${hl.kind || "other"}` }, kLabel),
          el("span", { class: "brf-hist-main" },
            el("strong", { class: "brf-hist-title" }, hl.title || "查看记录"),
            hl.snippet ? el("span", { class: "brf-hist-snip muted" }, hl.snippet) : null
          ),
          hl.date ? el("span", { class: "brf-hist-date muted" }, hl.date) : null,
          el("span", { class: "brf-hist-arrow", "aria-hidden": "true" }, "→")
        );
      })
    );
  }

  function buildHomeLeadContent(cluster, run) {
    const tier = getScoreTier(cluster.score);
    const pMeta = getPlatformMeta(cluster.primaryPlatform);
    const relTime = formatRelativeTime(cluster.publishedAt);
    const relatedSources = Array.isArray(cluster.relatedSources) ? cluster.relatedSources : [];
    const historyLinks = Array.isArray(cluster.historyLinks) ? cluster.historyLinks : [];

    const bylineText = [pMeta.short, cluster.primaryAuthor, relTime].filter(Boolean).join(" · ");
    const topRow = el("div", { class: "brf-home-lead-top" },
      el("div", { class: "brf-home-lead-meta" },
        el("span", { class: `brf-score-pill is-${tier.key}`, title: `综合推荐分 ${tier.text}` },
          el("span", { class: "brf-score-num" }, tier.text),
          el("span", { class: "brf-score-tier" }, tier.label)
        ),
        bylineText ? el("span", { class: "brf-home-lead-byline", title: bylineText }, bylineText) : null
      ),
      createFeedbackControls(cluster, run)
    );

    const headlineEl = cluster.primaryUrl
      ? el("a", {
          class: "brf-home-lead-title",
          href: cluster.primaryUrl,
          title: cluster.title || "",
          onClick: (e) => {
            e.preventDefault();
            void openURL(cluster.primaryUrl).catch((err) => toast(err?.message || "打开原文失败"));
          },
        }, cluster.title || "精选线索")
      : el("h3", { class: "brf-home-lead-title", title: cluster.title || "" }, cluster.title || "精选线索");

    // Compact inline disclosures (strictly targeted DOM toggle inside .brf-home-lead — HP-003 zero scroll jump)
    let disclosuresEl = null;
    if (relatedSources.length > 0 || historyLinks.length > 0) {
      let openKey = "";
      const triggers = [];
      const panels = {};

      const syncDisclosures = () => {
        triggers.forEach(({ key, btn, label }) => {
          const isOpen = openKey === key;
          btn.classList.toggle("is-open", isOpen);
          btn.setAttribute("aria-expanded", String(isOpen));
          btn.textContent = `${label} ${isOpen ? "▴" : "▾"}`;
        });
        Object.keys(panels).forEach((k) => {
          panels[k].hidden = openKey !== k;
        });
      };

      const toggleKey = (key) => {
        openKey = openKey === key ? "" : key;
        syncDisclosures();
      };

      const btnRow = el("div", { class: "brf-home-disclosure-bar" });
      const panelNodes = [];

      if (relatedSources.length > 0) {
        const label = `多源线索 (${relatedSources.length})`;
        const btn = el("button", {
          type: "button",
          class: "brf-home-disclosure-btn",
          "aria-expanded": "false",
          onClick: () => toggleKey("sources"),
        }, `${label} ▾`);
        triggers.push({ key: "sources", btn, label });
        btnRow.appendChild(btn);
        const p = el("div", { class: "brf-home-disclosure-panel", hidden: true }, buildRelatedSourcesList(relatedSources));
        panels.sources = p;
        panelNodes.push(p);
      }

      if (historyLinks.length > 0) {
        const label = `历史关联 (${historyLinks.length})`;
        const btn = el("button", {
          type: "button",
          class: "brf-home-disclosure-btn",
          "aria-expanded": "false",
          onClick: () => toggleKey("history"),
        }, `${label} ▾`);
        triggers.push({ key: "history", btn, label });
        btnRow.appendChild(btn);
        const p = el("div", { class: "brf-home-disclosure-panel", hidden: true }, buildHistoryLinksList(historyLinks));
        panels.history = p;
        panelNodes.push(p);
      }

      disclosuresEl = el("div", { class: "brf-home-disclosures" }, btnRow, ...panelNodes);
    }

    return el("div", { class: "brf-home-lead-inner" },
      topRow,
      headlineEl,
      cluster.summary ? el("p", { class: "brf-home-lead-summary" }, cluster.summary) : null,
      cluster.angle
        ? el("div", { class: "brf-angle-box" },
            el("span", { class: "brf-angle-label" }, "💡 可做角度"),
            el("span", { class: "brf-angle-text" }, cluster.angle)
          )
        : null,
      disclosuresEl,
      el("div", { class: "brf-home-lead-actions" }, ...createActionButtons(cluster, run))
    );
  }

  function renderHomeEditorial(clusters, run, profileLabel) {
    const HOME_LIMIT = 6;
    const homeClusters = clusters.slice(0, HOME_LIMIT);
    clampHomeActiveIdx(homeClusters, false);

    const leadPane = el("div", { class: "brf-home-lead" });
    const paintLead = (idx) => {
      const target = homeClusters[idx] || homeClusters[0];
      if (!target) return;
      leadPane.replaceChildren(buildHomeLeadContent(target, run));
    };

    const footMetaText = [
      profileLabel,
      run?.dateKey || "",
      clusters.length > homeClusters.length
        ? `展示前 ${homeClusters.length} / 共 ${clusters.length} 条`
        : `共 ${clusters.length} 条精选`,
    ].filter(Boolean).join(" · ");

    const indexFoot = el("div", { class: "brf-home-index-foot" },
      el("span", { class: "brf-home-index-meta muted", title: footMetaText }, footMetaText),
      el("button", {
        type: "button",
        class: "brf-home-more-link",
        onClick: () => ctx?.go?.("viral", { tab: "radar", expandBriefing: true }),
      }, `查看完整简报 (${clusters.length}) →`)
    );

    if (homeClusters.length <= 1) {
      paintLead(0);
      return el("div", { class: "brf-home-editorial is-single" }, leadPane, indexFoot);
    }

    const rowBtns = [];
    homeClusters.forEach((c, idx) => {
      const tier = getScoreTier(c.score);
      const pMeta = getPlatformMeta(c.primaryPlatform);
      const relTime = formatRelativeTime(c.publishedAt);
      const sourceCount = Number(c.sourceCount || 0);
      const historyCount = Array.isArray(c.historyLinks) ? c.historyLinks.length : 0;
      const isAct = idx === state.homeActiveIdx;
      const metaLine = [pMeta.short, c.primaryAuthor, relTime].filter(Boolean).join(" · ");
      const previewText = String(c.angle || c.summary || "").trim();

      const rowBtn = el("button", {
        type: "button",
        class: "brf-home-row" + (isAct ? " is-active" : ""),
        "aria-pressed": String(isAct),
        onClick: () => {
          if (state.homeActiveIdx === idx) return;
          state.homeActiveIdx = idx;
          rowBtns.forEach((btn, j) => {
            const active = j === idx;
            btn.classList.toggle("is-active", active);
            btn.setAttribute("aria-pressed", String(active));
          });
          paintLead(idx);
        },
      },
        el("span", { class: `brf-home-row-score is-${tier.key}` }, tier.text),
        el("span", { class: "brf-home-row-main" },
          el("span", { class: "brf-home-row-head" },
            el("span", { class: "brf-home-row-title", title: c.title || "" }, c.title || "精选线索"),
            sourceCount > 1 ? el("span", { class: "brf-micro-tag is-multi", title: `${sourceCount} 条多源线索` }, "多源") : null,
            historyCount > 0 ? el("span", { class: "brf-micro-tag is-hist", title: `${historyCount} 条历史关联` }, "历史") : null
          ),
          el("span", { class: "brf-home-row-sub" },
            metaLine ? el("span", { class: "brf-home-row-meta" }, metaLine) : null,
            metaLine && previewText ? el("span", { class: "brf-home-row-sep", "aria-hidden": "true" }, "·") : null,
            previewText ? el("span", { class: "brf-home-row-preview" }, previewText) : null
          )
        )
      );
      rowBtns.push(rowBtn);
    });

    paintLead(state.homeActiveIdx);

    const indexPane = el("div", { class: "brf-home-index" },
      el("div", { class: "brf-home-list" }, ...rowBtns),
      indexFoot
    );
    return el("div", { class: "brf-home-editorial" }, leadPane, indexPane);
  }

  function renderClusterCard(cluster, run, index) {
    const tier = getScoreTier(cluster.score);
    const pMeta = getPlatformMeta(cluster.primaryPlatform);
    const relTime = formatRelativeTime(cluster.publishedAt);
    const sourceCount = Number(cluster.sourceCount || 0);
    const relatedSources = Array.isArray(cluster.relatedSources) ? cluster.relatedSources : [];
    const historyLinks = Array.isArray(cluster.historyLinks) ? cluster.historyLinks : [];
    const tags = Array.isArray(cluster.tags) ? cluster.tags.filter(Boolean).slice(0, 5) : [];
    const metrics = cluster.metrics || {};

    // Expandable detail drawer (strictly local DOM toggle — HP-003 zero scroll jump)
    const hasDrawerContent = Boolean(
      (cluster.reason && cluster.reason.trim()) ||
      relatedSources.length > 0 ||
      historyLinks.length > 0
    );
    let drawerExpanded = false;
    let drawerEl = null;
    let detailToggleBtn = null;

    if (hasDrawerContent) {
      const reasonBlock = cluster.reason
        ? el("div", { class: "brf-drawer-sec" },
            el("div", { class: "brf-drawer-label" }, "入选理由"),
            el("p", { class: "brf-drawer-text" }, cluster.reason)
          )
        : null;

      const sourcesBlock = relatedSources.length > 0
        ? el("div", { class: "brf-drawer-sec" },
            el("div", { class: "brf-drawer-label" }, `多源线索（${relatedSources.length} 条）`),
            buildRelatedSourcesList(relatedSources)
          )
        : null;

      const historyBlock = historyLinks.length > 0
        ? el("div", { class: "brf-drawer-sec" },
            el("div", { class: "brf-drawer-label" }, `历史关联（${historyLinks.length} 条）`),
            buildHistoryLinksList(historyLinks)
          )
        : null;

      drawerEl = el("div", { class: "brf-card-drawer", hidden: true },
        reasonBlock,
        sourcesBlock,
        historyBlock
      );

      detailToggleBtn = el("button", {
        type: "button",
        class: "brf-detail-toggle",
        "aria-expanded": "false",
        onClick: () => {
          drawerExpanded = !drawerExpanded;
          drawerEl.hidden = !drawerExpanded;
          detailToggleBtn.setAttribute("aria-expanded", String(drawerExpanded));
          detailToggleBtn.classList.toggle("is-open", drawerExpanded);
          detailToggleBtn.textContent = drawerExpanded ? "收起详情 ▴" : "展开详情 ▾";
        },
      }, "展开详情 ▾");
    }

    // Metric chips (optional)
    const metricChips = [];
    if (Number(metrics.likes || 0) > 0) metricChips.push(el("span", { class: "brf-metric-chip" }, `❤ ${formatCompactCount(metrics.likes)}`));
    if (Number(metrics.comments || 0) > 0) metricChips.push(el("span", { class: "brf-metric-chip" }, `💬 ${formatCompactCount(metrics.comments)}`));
    if (Number(metrics.outlierRatio || 0) >= 1.8) metricChips.push(el("span", { class: "brf-metric-chip is-hot" }, `🔥 ${Number(metrics.outlierRatio).toFixed(1)}×`));
    if (Number(metrics.growth24h || 0) > 0) metricChips.push(el("span", { class: "brf-metric-chip is-rise" }, `📈 +${formatCompactCount(metrics.growth24h)}`));

    const metaRow = el("div", { class: "brf-card-top" },
      el("div", { class: "brf-card-meta" },
        el("span", { class: `brf-score-pill is-${tier.key}`, title: `综合推荐分 ${tier.text}` },
          el("span", { class: "brf-score-num" }, tier.text),
          el("span", { class: "brf-score-tier" }, tier.label)
        ),
        el("span", { class: `vr-plat-badge is-${pMeta.tone} brf-plat-inline` }, pMeta.short),
        cluster.primaryAuthor ? el("span", { class: "brf-card-author" }, cluster.primaryAuthor) : null,
        relTime ? el("span", { class: "brf-card-time muted" }, relTime) : null,
        sourceCount > 1 ? el("span", { class: "brf-resonance-badge", title: `共有 ${sourceCount} 条相关来源提到同一事件` }, `多源 ${sourceCount}`) : null,
        historyLinks.length > 0 ? el("span", { class: "brf-history-badge", title: `关联到 ${historyLinks.length} 条本地历史记录` }, `历史 ${historyLinks.length}`) : null
      )
    );

    const titleEl = cluster.primaryUrl
      ? el("a", {
          class: "brf-card-title",
          href: cluster.primaryUrl,
          title: cluster.title || "",
          onClick: (e) => {
            e.preventDefault();
            if (detailToggleBtn) {
              detailToggleBtn.click();
            } else {
              void openURL(cluster.primaryUrl).catch((err) => toast(err?.message || "打开原文失败"));
            }
          },
        }, `${index + 1}. ${cluster.title || "精选线索"}`)
      : el("h3", { class: "brf-card-title" }, `${index + 1}. ${cluster.title || "精选线索"}`);

    const tagsAndMetricsRow = (tags.length > 0 || metricChips.length > 0)
      ? el("div", { class: "brf-tags-row" },
          ...tags.map((t) => el("span", { class: "brf-tag-chip" }, `#${t}`)),
          ...metricChips
        )
      : null;

    return el("article", { class: `brf-card is-${variant}` },
      metaRow,
      titleEl,
      cluster.summary ? el("p", { class: "brf-card-summary" }, cluster.summary) : null,
      cluster.angle
        ? el("div", { class: "brf-angle-box" },
            el("span", { class: "brf-angle-label" }, "💡 可做角度"),
            el("span", { class: "brf-angle-text" }, cluster.angle)
          )
        : null,
      tagsAndMetricsRow,
      el("div", { class: "brf-card-actions" },
        el("div", { class: "brf-card-actions-left" },
          ...createActionButtons(cluster, run)
        ),
        el("div", { class: "brf-card-actions-right" },
          detailToggleBtn,
          createFeedbackControls(cluster, run)
        )
      ),
      drawerEl
    );
  }

  function renderFallbackStrip() {
    if (!fallbackSignals.length) return null;
    return el("div", { class: "brf-fallback-box" },
      el("div", { class: "brf-fallback-head" },
        el("span", { class: "brf-fallback-title" }, `当前实时异动信号（Top ${fallbackSignals.length}）`),
        el("div", { class: "brf-fallback-acts" },
          opts.onSendFilteredToEditor
            ? el("button", { type: "button", class: "btn btn-sm btn-accent-soft", onClick: opts.onSendFilteredToEditor }, "🎯 送入选题决策")
            : null,
          opts.onGoEditorAutoDecide
            ? el("button", { type: "button", class: "btn btn-sm", onClick: opts.onGoEditorAutoDecide }, "✨ 让主编拍板今日主推")
            : null
        )
      ),
      el("div", { class: "vr-briefing-list" },
        ...fallbackSignals.map((sig, idx) => {
          const pMeta = getPlatformMeta(sig.p?.platform);
          const pills = [];
          if (sig.growth > 0) pills.push(el("span", { class: "vr-growth-pill" }, `📈 +${formatCompactCount(sig.growth)}/24h`));
          if (sig.ratio >= 2) pills.push(el("span", { class: "vr-outlier-pill", style: { position: "static" } }, `🔥 ${sig.ratio}×`));
          if (sig.comments > 0) pills.push(el("span", { class: "vr-metric-chip" }, `💬 ${formatCompactCount(sig.comments)}`));
          return el("button", {
            type: "button",
            class: "vr-briefing-item",
            onClick: () => opts.onOpenPost?.(sig.p),
          },
            el("span", { class: "vr-briefing-rank" }, String(idx + 1)),
            el("span", { class: `vr-plat-badge is-${pMeta.tone} brf-plat-inline` }, pMeta.short),
            el("span", { class: "vr-briefing-item-title" }, sig.p?.title || sig.p?.summary || "未命名作品"),
            el("span", { class: "vr-briefing-item-tags" }, ...pills)
          );
        })
      )
    );
  }

  function filterClusters(clusters) {
    if (!Array.isArray(clusters)) return [];
    if (state.filter === "high") return clusters.filter((c) => Number(c.score || 0) >= 8.0);
    if (state.filter === "multi") return clusters.filter((c) => Number(c.sourceCount || 0) > 1);
    if (state.filter === "history") return clusters.filter((c) => Array.isArray(c.historyLinks) && c.historyLinks.length > 0);
    return clusters;
  }

  function createSwitchCommunityBtn() {
    if (variant !== "home" || typeof opts.onSwitchCommunity !== "function") return null;
    return el("button", {
      type: "button",
      class: "btn btn-sm",
      onClick: () => opts.onSwitchCommunity(),
    }, "先看社区风向标");
  }

  function wrapHomePad(node) {
    return variant === "home" ? el("div", { class: "brf-home-pad" }, node) : node;
  }

  function renderEmptyState() {
    const switchBtn = createSwitchCommunityBtn();
    if (state.error) {
      return wrapHomePad(el("div", { class: "brf-empty" },
        el("div", { class: "brf-empty-copy" },
          el("strong", null, "暂时无法读取每日简报"),
          el("p", { class: "muted" }, state.error)
        ),
        el("div", { class: "brf-empty-acts" },
          el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: () => void loadLatest() }, "重试加载"),
          switchBtn
        )
      ));
    }

    if (!state.hasLocalSources) {
      return wrapHomePad(el("div", { class: "brf-empty" },
        el("div", { class: "brf-empty-copy" },
          el("strong", null, "还没有可用于汇总的本地素材"),
          el("p", { class: "muted" }, "先去对标雷达添加几位关注的博主，或往爆款库收藏几篇内容，AI 就能每天为你筛出最值得跟进的选题。")
        ),
        el("div", { class: "brf-empty-acts" },
          el("button", {
            type: "button",
            class: "btn btn-sm btn-primary",
            onClick: () => ctx?.go?.("viral", { tab: "accounts" }),
          }, "➕ 去添加对标博主"),
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => void openSettings(),
          }, "⚙ 简报设置"),
          switchBtn
        )
      ));
    }

    const activeEditor = state.editors.find((e) => e.id && e.id === state.settings?.editorId);
    const activeProfile = state.profiles.find((p) => p.id === state.settings?.profileId);
    const dirLabel = activeEditor?.name || activeProfile?.name || "爆款图文与短视频猎手";

    return wrapHomePad(el("div", { class: "brf-empty-stack" },
      el("div", { class: "brf-empty is-ready" },
        el("div", { class: "brf-empty-copy" },
          el("strong", null, "已就绪，随时生成你的专属每日简报"),
          el("p", { class: "muted" }, `当前关注方向：「${dirLabel}」· 自动合并重复线索、标出推荐分数与可做角度。`)
        ),
        el("div", { class: "brf-empty-acts" },
          el("button", {
            type: "button",
            class: "btn btn-sm btn-primary",
            onClick: (e) => void triggerGenerate(e.currentTarget),
          }, "✨ 生成今日专属简报"),
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => void openSettings(),
          }, "⚙ 选择方向与设置"),
          switchBtn
        )
      ),
      variant === "full" ? renderFallbackStrip() : null
    ));
  }

  function renderHomeLoadingSkeleton() {
    const skelRows = [];
    for (let i = 0; i < 6; i++) {
      skelRows.push(el("div", { class: "home-briefing-skel-row" },
        el("span", { class: "home-briefing-skel-bar is-num" }),
        el("span", { class: "home-briefing-skel-bar is-row" })
      ));
    }
    return el("div", { class: "brf-home-editorial is-skeleton" },
      el("div", { class: "brf-home-lead is-skeleton" },
        el("span", { class: "home-briefing-skel-bar is-kicker" }),
        el("span", { class: "home-briefing-skel-bar is-lead-title" }),
        el("span", { class: "home-briefing-skel-bar" }),
        el("span", { class: "home-briefing-skel-bar" }),
        el("span", { class: "home-briefing-skel-bar is-short" })
      ),
      el("div", { class: "brf-home-index" }, ...skelRows)
    );
  }

  function render() {
    if (destroyed) return;
    progressCtrl = null;
    root.classList.toggle("is-collapsed", variant === "full" && collapsed);

    const run = state.run;
    const clusters = Array.isArray(run?.clusters) ? run.clusters : [];
    const isRunError = Boolean(run && (run.status === "error" || run.status === "failed"));
    const activeEditor = state.editors.find((e) => e.id && e.id === (run?.editorId || state.settings?.editorId));
    const activeProfile = state.profiles.find((p) => p.id === (run?.profileId || state.settings?.profileId));
    const profileLabel = activeEditor?.name || run?.editorName || run?.profileName || activeProfile?.name || "爆款图文与短视频猎手";

    // Build shared body section (progress / loading / error / clusters / empty)
    let bodyContent = null;
    if (state.loading && !run && !state.runningJob) {
      if (variant === "home") {
        bodyContent = renderHomeLoadingSkeleton();
      } else {
        bodyContent = el("div", { class: "brf-skel-wrap" },
          el("div", { class: "brf-skel-card" },
            el("span", { class: "brf-skel-line is-sm" }),
            el("span", { class: "brf-skel-line is-lg" }),
            el("span", { class: "brf-skel-line" })
          ),
          el("div", { class: "brf-skel-card" },
            el("span", { class: "brf-skel-line is-sm" }),
            el("span", { class: "brf-skel-line is-lg" }),
            el("span", { class: "brf-skel-line" })
          )
        );
      }
    } else if (state.runningJob) {
      progressCtrl = createProgressView(state.runningJob);
      if (variant === "home") {
        bodyContent = el("div", { class: "brf-home-running-stack" },
          el("div", { class: "brf-home-pad" + (clusters.length > 0 ? " has-preview" : "") },
            progressCtrl.el,
            clusters.length > 0
              ? el("div", { class: "brf-prev-hint muted" }, `下方暂显示上一期简报（${run?.dateKey || ""}），新版完成后自动刷新：`)
              : null
          ),
          clusters.length > 0 ? renderHomeEditorial(clusters, run, profileLabel) : null
        );
      } else {
        const previewList = filterClusters(clusters);
        bodyContent = el("div", { class: "brf-body-stack" },
          progressCtrl.el,
          clusters.length > 0
            ? el("div", { class: "brf-prev-hint muted" }, `下方暂显示上一期简报（${run?.dateKey || ""}），新版完成后自动刷新：`)
            : null,
          clusters.length > 0
            ? el("div", { class: "brf-cluster-list" },
                ...previewList.map((c, i) => renderClusterCard(c, run, i))
              )
            : null
        );
      }
    } else if (isRunError && clusters.length === 0) {
      bodyContent = wrapHomePad(el("div", { class: "brf-empty-stack" },
        el("div", { class: "brf-empty is-error" },
          el("div", { class: "brf-empty-copy" },
            el("strong", null, "上次简报生成未能完成"),
            el("p", { class: "muted" }, run.error || "模型响应或素材拉取遇到异常，请检查模型配置后重试。")
          ),
          el("div", { class: "brf-empty-acts" },
            el("button", {
              type: "button",
              class: "btn btn-sm btn-primary",
              onClick: (e) => void triggerGenerate(e.currentTarget),
            }, "↻ 重试生成"),
            el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: () => void openSettings(),
            }, "⚙ 检查设置"),
            createSwitchCommunityBtn()
          )
        ),
        variant === "full" ? renderFallbackStrip() : null
      ));
    } else if (!run || clusters.length === 0) {
      bodyContent = renderEmptyState();
    } else if (variant === "home") {
      bodyContent = renderHomeEditorial(clusters, run, profileLabel);
    } else {
      const listHost = el("div", { class: "brf-cluster-list" });
      const filterBtns = [];

      const syncFilterPills = () => {
        filterBtns.forEach(({ id, btn }) => {
          const act = state.filter === id;
          btn.classList.toggle("is-active", act);
          btn.setAttribute("aria-pressed", String(act));
        });
      };

      const paintList = () => {
        const list = filterClusters(clusters);
        if (!list.length) {
          listHost.replaceChildren(
            el("div", { class: "brf-filter-empty muted" },
              el("span", null, "当前筛选条件下没有匹配条目。"),
              el("button", {
                type: "button",
                class: "btn btn-sm",
                onClick: () => {
                  state.filter = "all";
                  syncFilterPills();
                  paintList();
                },
              }, "查看全部")
            )
          );
          return;
        }
        listHost.replaceChildren(...list.map((c, i) => renderClusterCard(c, run, i)));
      };

      const counts = {
        all: clusters.length,
        high: clusters.filter((c) => Number(c.score || 0) >= 8.0).length,
        multi: clusters.filter((c) => Number(c.sourceCount || 0) > 1).length,
        history: clusters.filter((c) => Array.isArray(c.historyLinks) && c.historyLinks.length > 0).length,
      };
      const filterBar = el("div", { class: "brf-filter-bar" },
        el("div", { class: "brf-pill-row" },
          ...FILTER_OPTIONS.map((f) => {
            const btn = el("button", {
              type: "button",
              class: "brf-filter-pill" + (state.filter === f.id ? " is-active" : ""),
              "aria-pressed": String(state.filter === f.id),
              onClick: () => {
                if (state.filter === f.id) return;
                state.filter = f.id;
                syncFilterPills();
                paintList();
              },
            }, `${f.label} (${counts[f.id] || 0})`);
            filterBtns.push({ id: f.id, btn });
            return btn;
          })
        ),
        run.stats
          ? el("span", { class: "brf-stats-line muted" },
              [
                run.stats.dedupedTotal ? `筛自 ${run.stats.dedupedTotal} 条素材` : "",
                run.stats.clusterCount ? `合并 ${run.stats.clusterCount} 个事件` : "",
                run.stats.historyLinked ? `历史关联 ${run.stats.historyLinked} 处` : "",
              ].filter(Boolean).join(" · ")
            )
          : null
      );

      paintList();
      bodyContent = el("div", { class: "brf-body-stack" }, filterBar, listHost);
    }

    if (variant === "home") {
      root.replaceChildren(bodyContent);
      return;
    }

    // Full variant (Viral Radar): Collapsible header + History date pills + Controls
    const historyRow = state.recentRuns.length > 1
      ? el("div", { class: "brf-history-pills", role: "tablist", "aria-label": "往期简报" },
          el("span", { class: "brf-history-label muted" }, "往期："),
          ...state.recentRuns.slice(0, 10).map((r) => {
            const isAct = r.id === state.activeRunId;
            return el("button", {
              type: "button",
              role: "tab",
              class: "brf-date-pill" + (isAct ? " is-active" : ""),
              "aria-selected": String(isAct),
              title: `${r.dateKey || ""} · ${r.profileName || r.editorName || ""}（${r.clusterCount || 0} 条）`,
              onClick: () => {
                if (r.id === state.activeRunId) return;
                void loadRunById(r.id);
              },
            }, formatDatePill(r.dateKey));
          })
        )
      : null;

    const bodyWrap = el("div", { class: "brf-full-body", hidden: collapsed }, historyRow, bodyContent);

    const caretEl = el("span", { class: "vr-briefing-caret" }, collapsed ? "展开 ▾" : "收起 ▴");
    const toggleBtn = el("button", {
      type: "button",
      class: "vr-briefing-toggle brf-full-toggle",
      "aria-expanded": String(!collapsed),
      onClick: () => {
        collapsed = !collapsed;
        bodyWrap.hidden = collapsed;
        root.classList.toggle("is-collapsed", collapsed);
        toggleBtn.setAttribute("aria-expanded", String(!collapsed));
        caretEl.textContent = collapsed ? "展开 ▾" : "收起 ▴";
        opts.onToggleCollapse?.(collapsed);
      },
    },
      el("span", { class: "vr-briefing-title" }, "☀️ 每日专属创作简报"),
      el("span", { class: "brf-profile-chip" }, profileLabel),
      isRunError && clusters.length === 0
        ? el("span", { class: "brf-status-err" }, "上次生成失败")
        : (run
            ? el("span", { class: "muted", style: { fontSize: "11.5px" } }, `${run.dateKey || ""} · ${clusters.length} 条精选`)
            : (fallbackSignals.length > 0
                ? el("span", { class: "muted", style: { fontSize: "11.5px" } }, `含 ${fallbackSignals.length} 条实时异动`)
                : null)),
      caretEl
    );

    const actionsRight = el("div", { class: "brf-head-actions" },
      el("button", {
        type: "button",
        class: "btn btn-sm btn-primary",
        disabled: state.generating,
        onClick: (e) => void triggerGenerate(e.currentTarget),
      }, state.generating ? "生成中…" : "✨ 立即生成"),
      run && clusters.length > 0
        ? el("button", {
            type: "button",
            class: "btn btn-sm",
            title: "将本期完整每日简报保存为文章并打开",
            onClick: (e) => void exportBriefingToArticle(run.id, "", e.currentTarget, { openAssistant: false }),
          }, "📝 存为文章")
        : null,
      el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: () => void openSettings(),
      }, "⚙ 简报设置")
    );

    const section = el("section", { class: "vr-briefing-strip brf-panel" },
      el("div", { class: "vr-briefing-head brf-panel-head" }, toggleBtn, actionsRight),
      bodyWrap
    );

    root.replaceChildren(section);
  }

  // Subscribe to SSE briefing progress/done/error events
  unsubSSE = onEvent((msg) => {
    if (destroyed || !root.isConnected) {
      cleanup();
      return;
    }
    if (msg?.type !== "briefing") return;
    const ev = msg.data || {};
    if (ev.type === "progress") {
      state.runningJob = ev;
      state.generating = true;
      if (progressCtrl) {
        progressCtrl.update(ev);
      } else {
        render();
      }
      notifyMeta();
    } else if (ev.type === "done") {
      state.runningJob = null;
      state.generating = false;
      toast("✨ 今日专属简报已生成");
      void loadLatest({ silent: true });
    } else if (ev.type === "error") {
      state.runningJob = null;
      state.generating = false;
      toast(ev.error ? `简报生成失败：${ev.error}` : "简报生成失败，请稍后重试");
      render();
      notifyMeta();
    }
  });

  function cleanup() {
    destroyed = true;
    if (unsubSSE) {
      unsubSSE();
      unsubSSE = null;
    }
  }

  // Initial paint (from persistent snapshot if warm, or skeleton) then silent background refresh
  render();
  notifyMeta();
  void loadLatest({ silent: Boolean(_cachedLatest) });

  return {
    el: root,
    refresh: () => void loadLatest({ silent: false }),
    generate: (btnEl) => void triggerGenerate(btnEl),
    openSettings: () => void openSettings(),
    setCollapsed: (next) => {
      if (variant !== "full") return;
      collapsed = Boolean(next);
      render();
    },
    destroy: cleanup,
  };
}
