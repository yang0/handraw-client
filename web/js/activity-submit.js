import { api, clear, closeModal, el, getCachedApi, inkFeedback, isAuthCanceledError, localImg, openURL, showModal, toast } from "./api.js";
import { notifyBalanceUpdated } from "./economy.js";

const DISMISS_STORAGE_KEY = "handraw_client_activity_dismissed_v1";
const DISMISS_LIMIT = 20;

let latestActivityCache = null;
let inFlightActivities = null;

function readDismissMap() {
  try {
    const raw = localStorage.getItem(DISMISS_STORAGE_KEY);
    if (!raw) return {};
    const parsed = JSON.parse(raw);
    if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) return {};
    const clean = {};
    for (const [k, v] of Object.entries(parsed)) {
      const id = String(k || "").trim();
      const ts = Number(v || 0);
      if (id && Number.isFinite(ts) && ts > 0) clean[id] = ts;
    }
    return clean;
  } catch {
    return {};
  }
}

export function isActivityDismissed(topicId) {
  const tid = String(topicId || "").trim();
  if (!tid) return false;
  return Boolean(readDismissMap()[tid]);
}

export function dismissActivity(topicId, nowMs = Date.now()) {
  const tid = String(topicId || "").trim();
  if (!tid) return;
  const map = readDismissMap();
  map[tid] = Number.isFinite(Number(nowMs)) && Number(nowMs) > 0 ? Number(nowMs) : Date.now();
  const entries = Object.entries(map)
    .sort((a, b) => Number(b[1]) - Number(a[1]))
    .slice(0, DISMISS_LIMIT);
  const pruned = {};
  for (const [k, v] of entries) pruned[k] = v;
  try {
    localStorage.setItem(DISMISS_STORAGE_KEY, JSON.stringify(pruned));
  } catch {}
}

export function normalizeActivityItem(raw) {
  if (!raw || typeof raw !== "object") return null;
  const id = String(raw.id || "").trim();
  const title = String(raw.title || raw.rawTitle || "").trim().replace(/^活动贴[：:]\s*/, "");
  if (!id || !title) return null;
  return {
    id,
    title,
    rawTitle: String(raw.rawTitle || title).trim(),
    summary: String(raw.summary || "").trim(),
    category: String(raw.category || "").trim(),
    categoryLabel: String(raw.categoryLabel || "").trim(),
    coverImage: String(raw.coverImage || "").trim(),
    url: String(raw.url || `/t/${encodeURIComponent(id)}`).trim(),
    href: String(raw.href || `https://forum.handraw-style.com/t/${encodeURIComponent(id)}`).trim(),
    replyCount: Math.max(0, Number(raw.replyCount || 0) || 0),
    markedAtMs: Math.max(0, Number(raw.markedAtMs || 0) || 0),
  };
}

export function getCachedActiveActivity() {
  if (latestActivityCache) return latestActivityCache;
  const cached = getCachedApi("/api/site/activities") || getCachedApi("/api/site/activities?swr=1");
  const norm = normalizeActivityItem(cached?.activeActivity || (Array.isArray(cached?.activeActivities) ? cached.activeActivities[0] : null));
  if (norm) latestActivityCache = norm;
  return norm;
}

export async function loadSiteActivities({ swr = true, refresh = false } = {}) {
  if (!refresh && inFlightActivities) return inFlightActivities;
  const q = refresh ? "?refresh=1" : (swr ? "?swr=1" : "");
  const p = api("GET", `/api/site/activities${q}`, null, { skipAuthGate: true })
    .then((res) => {
      const norm = normalizeActivityItem(res?.activeActivity || (Array.isArray(res?.activeActivities) ? res.activeActivities[0] : null));
      latestActivityCache = norm;
      return {
        ...res,
        activeActivity: norm,
        activeActivities: Array.isArray(res?.activeActivities)
          ? res.activeActivities.map(normalizeActivityItem).filter(Boolean)
          : (norm ? [norm] : []),
      };
    })
    .catch(() => ({
      offline: true,
      activeActivity: latestActivityCache,
      activeActivities: latestActivityCache ? [latestActivityCache] : [],
    }))
    .finally(() => {
      if (inFlightActivities === p) inFlightActivities = null;
    });
  inFlightActivities = p;
  return p;
}

export function clearCachedActiveActivity() {
  latestActivityCache = null;
}

export function formatActivityRewardHook(activity) {
  const act = normalizeActivityItem(activity);
  if (!act) return "";
  const combined = `${act.summary} ${act.title}`;
  const m = combined.match(/(?:直充|送|领)\s*(\d+)\s*张\s*1K/i) || combined.match(/(\d+)\s*张\s*1K/i);
  if (m) return `晒图领 ${m[1]} 张 1K`;
  if (act.summary) {
    const chars = Array.from(act.summary);
    return chars.length > 26 ? `${chars.slice(0, 26).join("")}…` : act.summary;
  }
  const tChars = Array.from(act.title);
  return tChars.length > 18 ? `${tChars.slice(0, 18).join("")}…` : act.title;
}

function openExternalSafe(url) {
  if (!url) return;
  void openURL(url).catch((e) => toast(e?.message || "打开链接失败"));
}

/**
 * Create a tasteful vermilion-tinted button ("🎁 投稿活动") that stays hidden when no
 * active forum activity exists and reveals itself seamlessly once cached/loaded (#939).
 */
export function createActivitySubmitTriggerButton(getPayload, opts = {}) {
  const label = opts.label || "🎁 投稿活动";
  const btn = el("button", {
    type: "button",
    class: opts.className || "btn btn-sm btn-activity-soft",
    hidden: true,
    onClick: () => {
      const act = getCachedActiveActivity();
      const payload = typeof getPayload === "function" ? (getPayload() || {}) : {};
      void openActivitySubmitModal({ activity: act, ...payload });
    },
  }, label);

  const applyActivity = (act) => {
    if (!act) {
      btn.hidden = true;
      return;
    }
    const hook = formatActivityRewardHook(act);
    btn.title = `${act.title}${hook ? `（${hook}）` : ""}`;
    if (opts.canShow && !opts.canShow()) {
      btn.hidden = true;
      return;
    }
    btn.hidden = false;
  };

  const cached = getCachedActiveActivity();
  if (cached) {
    applyActivity(cached);
  } else {
    void loadSiteActivities({ swr: true }).then((res) => {
      if (btn.isConnected) applyActivity(res?.activeActivity || null);
    });
  }
  btn._syncActivityVisibility = () => applyActivity(getCachedActiveActivity());
  return btn;
}

/**
 * Native 1-click activity submission modal (#939).
 * Uploads the selected local image directly to handraw-style.com and posts a reply to
 * the active activity thread (with optional opt-in sharedPrompt).
 */
export async function openActivitySubmitModal(opts = {}) {
  let activity = normalizeActivityItem(opts.activity) || getCachedActiveActivity();
  if (!activity) {
    const res = await loadSiteActivities({ swr: false });
    activity = res?.activeActivity || null;
  }
  if (!activity) {
    toast("当前暂无进行中的社区活动");
    return;
  }

  let selectedPath = String(opts.initialImagePath || "").trim();
  let selectedThumb = String(opts.initialThumb || selectedPath).trim();
  let selectedPrompt = String(opts.initialPrompt || "").trim();
  let selectedStyle = String(opts.initialStyle || "").trim();
  let selectedLayout = String(opts.initialLayout || "").trim();
  let selectedTitle = String(opts.initialTitle || "").trim();
  let pickerExpanded = !selectedPath;

  const root = el("div", { class: "activity-submit-modal col" });

  // 1. Editorial header strip inside modal
  const headCard = el("div", { class: "activity-submit-head" },
    el("div", { class: "activity-submit-head-main" },
      el("div", { class: "activity-submit-title-row" },
        el("span", { class: "activity-seal" }, "活动"),
        el("strong", { class: "activity-submit-title" }, activity.title)
      ),
      activity.summary ? el("p", { class: "activity-submit-summary" }, `🎁 ${activity.summary}`) : null
    ),
    el("button", {
      type: "button",
      class: "btn btn-sm",
      onClick: () => openExternalSafe(activity.href),
    }, "看活动原帖 ↗")
  );
  root.appendChild(headCard);

  // 2. Selected image preview + local recent works picker
  const previewWrap = el("div", { class: "activity-submit-preview-wrap" });
  const pickerWrap = el("div", { class: "activity-submit-picker-wrap", hidden: !pickerExpanded });
  const promptPreviewEl = el("div", { class: "activity-submit-prompt-preview", hidden: true });
  const promptCheck = el("input", { type: "checkbox", id: "act-sub-include-prompt" });
  const promptLabelText = el("span", null, "同时附带原提示词（展示在折叠卡片里，方便画友交流）");

  const syncPromptRow = () => {
    const hasPrompt = Boolean(selectedPrompt);
    promptCheck.disabled = !hasPrompt;
    if (!hasPrompt) {
      promptCheck.checked = false;
      promptLabelText.textContent = "同时附带原提示词（当前所选图片未记录提示词）";
      promptPreviewEl.hidden = true;
    } else {
      promptLabelText.textContent = "同时附带原提示词（以折叠卡片附在投稿下方，不占正文）";
      promptPreviewEl.hidden = !promptCheck.checked;
      if (promptCheck.checked) {
        const chars = Array.from(selectedPrompt);
        promptPreviewEl.textContent = chars.length > 180 ? `${chars.slice(0, 180).join("")}…` : selectedPrompt;
      }
    }
  };
  promptCheck.addEventListener("change", syncPromptRow);

  const renderPreview = () => {
    clear(previewWrap);
    if (!selectedPath) {
      previewWrap.appendChild(el("div", { class: "activity-submit-empty-img muted" }, "在下方挑一张你的本地作品图，即可一键投稿"));
      return;
    }
    const imgSrc = localImg(selectedThumb || selectedPath, 320);
    const metaParts = [selectedTitle || "已选作品"];
    if (selectedStyle) metaParts.push(`画风 ${selectedStyle}`);
    if (selectedLayout) metaParts.push(`图型 ${selectedLayout}`);
    previewWrap.appendChild(el("div", { class: "activity-submit-selected" },
      el("img", { class: "activity-submit-thumb", src: imgSrc, alt: selectedTitle || "已选投稿图" }),
      el("div", { class: "activity-submit-selected-info" },
        el("strong", null, selectedTitle || "已选本地作品图"),
        el("span", { class: "muted" }, metaParts.slice(1).join(" · ") || "将上传到活动帖评论区并自动参与活动"),
        el("div", { class: "row", style: { gap: "6px", marginTop: "6px" } },
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => {
              pickerExpanded = !pickerExpanded;
              pickerWrap.hidden = !pickerExpanded;
              if (pickerExpanded && !pickerWrap.dataset.loaded) void loadRecentLocalWorks();
            },
          }, pickerExpanded ? "收起作品列表" : "换一张本地作品"),
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => {
              selectedPath = "";
              selectedThumb = "";
              selectedPrompt = "";
              selectedStyle = "";
              selectedLayout = "";
              selectedTitle = "";
              pickerExpanded = true;
              pickerWrap.hidden = false;
              if (!pickerWrap.dataset.loaded) void loadRecentLocalWorks();
              renderPreview();
              syncPromptRow();
            },
          }, "取消选图")
        )
      )
    ));
  };

  async function loadRecentLocalWorks() {
    pickerWrap.dataset.loaded = "1";
    clear(pickerWrap);
    pickerWrap.appendChild(el("div", { class: "muted", style: { fontSize: "12px", padding: "6px 0" } }, "正在加载本机最近成图…"));
    try {
      const res = await api("GET", "/api/works?limit=18&hasImages=1", null, { skipAuthGate: true });
      const runs = Array.isArray(res?.items) ? res.items : [];
      const candidates = [];
      for (const run of runs) {
        const doneImgs = (run.images || []).filter((im) => im && im.status === "done" && im.path);
        for (const im of doneImgs.slice(0, 2)) {
          candidates.push({
            path: im.path,
            thumb: im.thumb || im.path,
            title: String(run.title || im.title || "未命名作品").trim(),
            prompt: String(im.prompt || im.theme || run.originalRequest || run.theme || run.prompt || "").trim(),
            style: String(im.style1 || run.style1 || (Array.isArray(run.styles) ? run.styles[0] : "") || "").trim(),
            layout: String(im.layout || run.layout || "").trim(),
          });
          if (candidates.length >= 16) break;
        }
        if (candidates.length >= 16) break;
      }
      clear(pickerWrap);
      if (!candidates.length) {
        pickerWrap.appendChild(el("div", { class: "muted", style: { fontSize: "12.5px", padding: "8px 0" } }, "本机还没有已生成的成品图，可以直接在下方写一句话留言，或先去「生图工作台」画一张。"));
        return;
      }
      pickerWrap.appendChild(el("div", { class: "activity-submit-picker-label muted" }, "点击任一张本机成图即可选中："));
      const grid = el("div", { class: "activity-submit-picker-grid" });
      for (const cand of candidates) {
        const cardBtn = el("button", {
          type: "button",
          class: "activity-picker-tile" + (selectedPath === cand.path ? " is-selected" : ""),
          title: cand.title,
          onClick: () => {
            selectedPath = cand.path;
            selectedThumb = cand.thumb;
            selectedPrompt = cand.prompt;
            selectedStyle = cand.style;
            selectedLayout = cand.layout;
            selectedTitle = cand.title;
            grid.querySelectorAll(".activity-picker-tile").forEach((n) => n.classList.remove("is-selected"));
            cardBtn.classList.add("is-selected");
            renderPreview();
            syncPromptRow();
          },
        },
          el("img", { src: localImg(cand.thumb, 240), alt: cand.title, loading: "lazy" }),
          el("span", { class: "activity-picker-tile-cap" }, cand.title)
        );
        grid.appendChild(cardBtn);
      }
      pickerWrap.appendChild(grid);
    } catch {
      clear(pickerWrap);
      pickerWrap.appendChild(el("div", { class: "muted", style: { fontSize: "12px" } }, "读取本机作品列表失败"));
    }
  }

  root.appendChild(previewWrap);
  root.appendChild(pickerWrap);

  // 3. Optional 1-line comment input + opt-in prompt toggle
  const commentInput = el("textarea", {
    class: "input activity-submit-textarea",
    rows: 2,
    maxlength: 2000,
    placeholder: "顺手写一句创作思路或所用模型（选填，选好图也可以直接投稿）…",
  });
  root.appendChild(el("div", { class: "col", style: { gap: "6px" } },
    el("label", { class: "activity-submit-field-label" }, "投稿附言（选填）"),
    commentInput,
    el("label", { class: "activity-submit-optin" }, promptCheck, promptLabelText),
    promptPreviewEl
  ));

  const statusBox = el("div", { class: "activity-submit-status", hidden: true });
  root.appendChild(statusBox);

  renderPreview();
  syncPromptRow();
  if (pickerExpanded) {
    void loadRecentLocalWorks();
  }

  const cancelBtn = el("button", { type: "button", class: "btn", onClick: closeModal }, "取消");
  const submitBtn = el("button", {
    type: "button",
    class: "btn btn-primary",
    onClick: async () => {
      const noteText = String(commentInput.value || "").trim();
      if (!selectedPath && noteText.length < 2) {
        toast("请先选择一张本地图片，或写至少 2 个字再投稿");
        return;
      }
      submitBtn.disabled = true;
      submitBtn.textContent = selectedPath ? "正在上传并投稿…" : "正在投稿…";
      statusBox.hidden = true;
      try {
        const res = await api("POST", `/api/site/activities/${encodeURIComponent(activity.id)}/submit`, {
          imagePath: selectedPath,
          text: noteText,
          includePrompt: Boolean(promptCheck.checked && selectedPrompt),
          sharedPrompt: promptCheck.checked ? selectedPrompt : "",
          mountedStyle: selectedStyle,
          mountedLayout: selectedLayout,
        });
        notifyBalanceUpdated({ source: "activity_submit" });
        const bonusNote = res?.rewardedFree1k > 0 ? ` · 已自动到账 +${res.rewardedFree1k} 张 1K` : "";
        inkFeedback(`投稿成功${bonusNote}`);
        clear(statusBox);
        statusBox.hidden = false;
        statusBox.className = "activity-submit-status is-ok";
        statusBox.appendChild(el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "10px", flexWrap: "wrap" } },
          el("span", null, `✓ 已成功投稿到活动贴！${bonusNote}`),
          el("button", {
            type: "button",
            class: "btn btn-sm btn-primary",
            onClick: () => openExternalSafe(res?.topicUrl || activity.href),
          }, "查看我的楼层 ↗")
        ));
        submitBtn.textContent = "✓ 已投稿";
        cancelBtn.textContent = "完成";
        if (typeof opts.onSubmitted === "function") opts.onSubmitted(res);
      } catch (err) {
        submitBtn.disabled = false;
        submitBtn.textContent = "🚀 一键投稿到活动贴";
        if (isAuthCanceledError(err)) return;
        clear(statusBox);
        statusBox.hidden = false;
        statusBox.className = "activity-submit-status is-err";
        statusBox.textContent = err?.message || "投稿失败，请稍后重试";
      }
    },
  }, "🚀 一键投稿到活动贴");

  showModal("🎁 一键投稿到社区活动", root, [cancelBtn, submitBtn]);
}

/**
 * Editorial warm-paper activity banner for Desktop Home view (#939).
 */
export function createHomeActivityBanner(activity, { onDismiss, onSubmitted } = {}) {
  const act = normalizeActivityItem(activity);
  if (!act || isActivityDismissed(act.id)) return null;

  const bar = el("section", {
    class: "home-activity-strip",
    role: "region",
    "aria-label": "社区进行中活动",
    "data-activity-topic-id": act.id,
  },
    el("div", { class: "home-activity-main" },
      el("div", { class: "home-activity-head" },
        el("span", { class: "activity-seal" }, "活动"),
        el("strong", { class: "home-activity-title", title: act.title }, act.title)
      ),
      act.summary ? el("p", { class: "home-activity-summary", title: act.summary }, `🎁 ${act.summary}`) : null
    ),
    el("div", { class: "home-activity-actions" },
      el("button", {
        type: "button",
        class: "home-activity-link",
        onClick: () => openExternalSafe(act.href),
      }, "查看活动 ↗"),
      el("button", {
        type: "button",
        class: "btn btn-sm btn-primary",
        onClick: () => void openActivitySubmitModal({ activity: act, onSubmitted }),
      }, "🎁 一键选图投稿"),
      el("button", {
        type: "button",
        class: "home-activity-close",
        title: "暂时关闭本次活动提示",
        "aria-label": "暂时关闭本次活动提示",
        onClick: () => {
          dismissActivity(act.id);
          bar.remove();
          onDismiss?.(act.id);
        },
      }, "×")
    )
  );
  return bar;
}
