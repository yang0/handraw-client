// Fullscreen / Docked AI Help Center with Preset Topics, Session History, and
// Live Hand-Drawn Real-UI Annotation (#855, #986).
import { clear, el, toast } from "./api.js";
import { createAgentPanel } from "./agent-panel.js";
import { dismissActiveCoachmark } from "./handraw-coachmark.js";
import { captureLiveUISnapshot } from "./ui-help-guide.js";

const SESSION_VIEWS_STORAGE_KEY = "handraw.help.sessionViews.v1";

const HELP_PRESET_GROUPS = [
  {
    group: "画布与批量出图",
    items: [
      {
        title: "自定义每张图片文件名",
        desc: "在批量数据表 ✨ AI 取名或微调，出图后也可就地改名",
        prompt: "请教我怎么在画布的批量数据表里为每张输出图片自定义文件名，并给我看实时标注图。",
      },
      {
        title: "用批量数据表一次出几十～几百张",
        desc: "粘贴 Excel/CSV 导入、变量模板与导出",
        prompt: "我想一次批量生成几十张图，怎么用画布的批量数据表和 Excel 导入？请直接标注入口给我看。",
      },
      {
        title: "为什么画布会画出重复图片？",
        desc: "zip 配对模式与每题重复设置避坑",
        prompt: "画布批量出图时如何避免画出重复图片？配对模式和每题重复该怎么设？",
      },
    ],
  },
  {
    group: "有声漫与角色一致",
    items: [
      {
        title: "怎么制作有声漫 / 小说漫剧视频？",
        desc: "导入小说拆章、剧本改写、锁脸与配音合成 MP4",
        prompt: "在「有声漫」栏目里怎么做小说漫剧视频？请告诉我完整步骤并直接在界面内部标出入口。",
      },
      {
        title: "多张图怎么保持角色长相一致？",
        desc: "资产库素模锁脸 + 一角一独立参考图",
        prompt: "做连载漫画或套图时，怎么让角色在多张图里保持长相和穿搭一致？请告诉我入口和步骤。",
      },
      {
        title: "文章一键配图与多平台发布",
        desc: "Markdown 写作、AI 配图与同步草稿",
        prompt: "怎么在文章栏目里给长文自动配图并同步到公众号或 X？请标出栏目内入口。",
      },
    ],
  },
  {
    group: "快速上手与设置",
    items: [
      {
        title: "配置自己的 API Key / 自定义模型",
        desc: "直连第三方模型与作品存储目录迁移",
        prompt: "怎么配置我自己的第三方 API Key 或修改作品存放目录？请在界面上指给我看。",
      },
      {
        title: "余额、免费额度与每日签到积分区别",
        desc: "每月 20 分签到上限与解锁规则说明",
        prompt: "账户余额、免费生图额度和社区积分有什么区别？每日签到为什么有时没加分？",
      },
      {
        title: "当前页面有什么好用功能？",
        desc: "让 AI 实时扫描你正在看的界面并讲解",
        prompt: "请先扫描我当前正在看的软件界面，用简洁几句话介绍这个页面的核心按钮怎么用，并挑最常用的 1~2 个按钮标给我看。",
      },
    ],
  },
];

const VIEW_QUICK_SUGGESTIONS = {
  create: [
    { label: "画风与图型怎么搭配最出片？", prompt: "请结合当前生图工作台界面，教我怎么挑选画风、图型并存为常用配方。" },
    { label: "成图后怎么局部改字或改细节？", prompt: "生图完成后如果某处文字写错或想换个小元素，怎么用局部改图精修？" },
    { label: "一次连出多页小红书套图怎么做？", prompt: "怎么在生图工作台一次规划并生成多页风格统一的套图？请标出按钮位置。" },
  ],
  comic: [
    { label: "整本小说转有声漫 5 步怎么走？", prompt: "请结合当前有声漫界面，介绍从导入小说拆章、改写剧本、角色定妆到配音合成视频的完整流程。" },
    { label: "怎么保证每章角色不串脸？", prompt: "在有声漫制作时，怎么为多位角色独立锁脸并在不同章节切换造型？" },
    { label: "多角色配音与 60fps 视频怎么调？", prompt: "有声漫的旁白与角色音色怎么试听和匹配，怎么导出高清竖屏 MP4？" },
  ],
  remix: [
    { label: "参考图复刻的 4 种模式有什么区别？", prompt: "请介绍灵感复刻里「仅换画风」「借版式骨架」「提取画风/角色」分别适合什么场景。" },
    { label: "怎么从短视频截帧复刻爆款版式？", prompt: "怎么导入视频截帧并复刻成我自己的主题套图？请在当前界面标给我看。" },
  ],
  canvas: [
    { label: "批量数据表怎么自定义输出文件名？", prompt: "请教我怎么在画布的批量数据表里为每张输出图片自定义文件名，并给我看实时标注图。" },
    { label: "多角色画布怎么连线才不串脸？", prompt: "在自由画布里有 2 个以上固定角色时，参考图节点和参数节点该怎么连？" },
    { label: "批量出图怎么避免重复画面？", prompt: "画布批量出图时 zip 配对模式和笛卡尔积有什么区别，怎么避免重复出图？" },
  ],
  "asset-kits": [
    { label: "怎么用 AI 一键建好整套角色与场景库？", prompt: "请教我在资产库里怎么用 AI 构建角色、道具、场景并批量生成三视图。" },
    { label: "同一角色不同年龄/穿搭造型怎么锁头？", prompt: "角色工作台里的基准素模和正式造型是什么关系，怎么派生新衣服且不换脸？" },
  ],
  article: [
    { label: "长文怎么自动规划点位并一键配图？", prompt: "在文章创作页面，怎么让 AI 自动分析段落、生成插图并排版到公众号预览？" },
    { label: "怎么一键同步草稿到公众号或 X？", prompt: "文章写好并配完图后，怎么同步到微信公众号草稿箱或多平台？请标出入口。" },
  ],
  viral: [
    { label: "怎么让主编帮我从热点里挑今日选题？", prompt: "请结合当前爆款雷达/选题决策页面，教我怎么筛选高潜素材并让主编拍板出题。" },
    { label: "拍板后的选题怎么一键送去生图或画布？", prompt: "选题拍板后怎么直接带入大纲去生图工作台或自由画布批量成片？" },
  ],
  distill: [
    { label: "怎么蒸馏一位专属选题主编或写手？", prompt: "请教我在蒸馏工坊里怎么喂入对标样本，训练我自己的主编口味或写手文风。" },
  ],
  works: [
    { label: "历史成图怎么局部改字或复盘表现？", prompt: "在本地作品库里怎么对已有图片做局部精修，以及标记爆款表现回流给主编？" },
  ],
  plugins: [
    { label: "怎么安装官方市场插件或导入 Skill？", prompt: "请结合当前插件与扩展页面，教我怎么安装插件、切换国内镜像或智能安装 Skill。" },
  ],
  settings: [
    { label: "怎么配置自带 API Key 或迁移存储目录？", prompt: "请在软件设置界面标出第三方 API Key 配置和本地作品目录迁移的位置。" },
  ],
};

function readSessionViewMap() {
  try {
    const raw = localStorage.getItem(SESSION_VIEWS_STORAGE_KEY);
    const parsed = raw ? JSON.parse(raw) : {};
    return parsed && typeof parsed === "object" ? parsed : {};
  } catch {
    return {};
  }
}

function writeSessionView(sessionId, view) {
  if (!sessionId || !view) return;
  try {
    const map = readSessionViewMap();
    map[sessionId] = view;
    const keys = Object.keys(map);
    if (keys.length > 60) {
      keys.slice(0, keys.length - 60).forEach((k) => delete map[k]);
    }
    localStorage.setItem(SESSION_VIEWS_STORAGE_KEY, JSON.stringify(map));
  } catch {}
}

function inferViewFromSessionMeta(sess) {
  if (!sess || typeof sess !== "object") return "";
  const direct = String(sess.refId || "").trim();
  if (direct) return direct;
  const saved = readSessionViewMap()[sess.id];
  if (saved) return String(saved).trim();
  const t = String(sess.title || "").toLowerCase();
  if (/画布|数据表|节点|zip|笛卡尔/.test(t)) return "canvas";
  if (/有声漫|小说|漫剧|拆章|配音/.test(t)) return "comic";
  if (/资产|素模|角色工作台|三视图/.test(t)) return "asset-kits";
  if (/复刻|截帧/.test(t)) return "remix";
  if (/文章|公众号|配图/.test(t)) return "article";
  if (/雷达|选题|主编/.test(t)) return "viral";
  if (/蒸馏|写手/.test(t)) return "distill";
  if (/插件|skill|镜像|mcp/.test(t)) return "plugins";
  if (/api\s*key|设置|目录|模型/.test(t)) return "settings";
  if (/作品库|历史/.test(t)) return "works";
  if (/生图|画风|图型|配方/.test(t)) return "create";
  return "";
}

function formatRelTime(iso) {
  if (!iso) return "";
  const ms = Date.parse(iso);
  if (!Number.isFinite(ms)) return "";
  const diffSec = Math.max(0, Math.floor((Date.now() - ms) / 1000));
  if (diffSec < 60) return "刚刚";
  if (diffSec < 3600) return `${Math.floor(diffSec / 60)} 分钟前`;
  if (diffSec < 86400) return `${Math.floor(diffSec / 3600)} 小时前`;
  const d = new Date(ms);
  return `${d.getMonth() + 1}/${d.getDate()}`;
}

let singleton = null;

function createHelpCenterController() {
  let isOpen = false;
  let displayMode = "fullscreen"; // fullscreen | docked
  let leftTab = "guides"; // guides | history
  let liveSnapshot = null;
  let sessions = [];
  let activeSessionId = "";
  let activeSessionView = "";
  let deferredSession = null; // { id, title } when last session belongs to a different view

  let backdropEl = null;
  let dialogEl = null;
  let modeBtn = null;
  let contextBadgeEl = null;
  let leftBodyEl = null;
  let tabGuidesBtn = null;
  let tabHistoryBtn = null;
  let viewCtxBarEl = null;
  let agentHostEl = null;
  let resumePillEl = null;

  const syncShellDockedClass = () => {
    document.getElementById("shell")?.classList.toggle("has-docked-help", Boolean(isOpen && displayMode === "docked"));
  };

  const refreshCapturedSnapshot = () => {
    liveSnapshot = captureLiveUISnapshot({ excludeRoot: backdropEl });
    updateContextBadge();
    renderViewContextBar();
    return liveSnapshot;
  };

  const updateContextBadge = () => {
    if (!contextBadgeEl) return;
    const vLabel = liveSnapshot?.viewLabel || "当前界面";
    const cnt = Array.isArray(liveSnapshot?.elements) ? liveSnapshot.elements.length : 0;
    contextBadgeEl.textContent = `实时感知：${vLabel} · ${cnt} 个可见控件`;
  };

  const removeResumePill = () => {
    if (resumePillEl && resumePillEl.isConnected) resumePillEl.remove();
    resumePillEl = null;
  };

  const showResumePill = () => {
    removeResumePill();
    resumePillEl = el("button", {
      type: "button",
      class: "hc-resume-pill",
      title: "回到刚才的使用帮助对话",
      onClick: () => {
        removeResumePill();
        dismissActiveCoachmark("close");
        open();
      },
    }, "📖 返回使用帮助");
    document.body.appendChild(resumePillEl);
  };

  const getContextualSuggestions = (view, viewLabel) => {
    const custom = VIEW_QUICK_SUGGESTIONS[view];
    const scanItem = {
      label: `扫描并讲解「${viewLabel}」常用按钮`,
      prompt: `请先扫描我当前所在的「${viewLabel}」界面，用简洁几句话介绍核心按钮怎么用，并挑最常用的 1~2 个按钮标给我看。`,
    };
    return Array.isArray(custom) && custom.length ? [scanItem, ...custom.slice(0, 2)] : [
      scanItem,
      { label: "多张图怎么保持角色一致？", prompt: "怎么让多张图里的角色长相和服装保持一致？" },
      { label: "去哪配置第三方 API Key？", prompt: "怎么配置第三方 API Key 或自定义模型？请指给我看。" },
    ];
  };

  const renderViewContextBar = () => {
    if (!viewCtxBarEl) return;
    clear(viewCtxBarEl);
    const curView = liveSnapshot?.view || "";
    const curViewLabel = liveSnapshot?.viewLabel || "当前页面";
    // Show contextual quick-start header when thread is fresh (no active session) or has a deferred cross-view session
    if (activeSessionId && !deferredSession) {
      viewCtxBarEl.classList.add("hidden");
      return;
    }
    viewCtxBarEl.classList.remove("hidden");
    const suggestions = getContextualSuggestions(curView, curViewLabel);
    const resumeTarget = deferredSession && deferredSession.id ? deferredSession : null;

    viewCtxBarEl.append(
      el("div", { class: "hc-view-ctx-top" },
        el("span", { class: "hc-view-ctx-title" }, `📍 当前界面：${curViewLabel} · 快捷上手`),
        resumeTarget
          ? el("button", {
              type: "button",
              class: "hc-resume-sess-btn",
              title: resumeTarget.title ? `继续上次对话：${resumeTarget.title}` : "恢复上一次帮助会话",
              onClick: async () => {
                const targetId = resumeTarget.id;
                deferredSession = null;
                await agentPanel.openSession(targetId);
                const hit = sessions.find((s) => s.id === targetId);
                activeSessionView = inferViewFromSessionMeta(hit) || curView;
                renderViewContextBar();
              },
            }, "🕘 继续上次对话")
          : null
      ),
      el("div", { class: "hc-view-ctx-chips" },
        ...suggestions.map((item) => el("button", {
          type: "button",
          class: "hc-view-ctx-chip",
          onClick: () => {
            deferredSession = null;
            activeSessionView = curView;
            void agentPanel.ask(item.prompt);
          },
        }, item.label))
      )
    );
  };

  const agentPanel = createAgentPanel({
    scope: "help",
    profile: "app_help",
    title: "手绘风使用向导",
    subtitle: "对话内实时绘制手绘标注图卡 · 支持可选跨页悬浮跟练",
    placeholder: "问我任何软件使用问题，如「有声漫怎么做」「几百张图怎么批量改名」…",
    emptyTitle: "你好，我是手绘风使用帮助向导",
    emptySub: "点上方当前界面快捷问题、左侧常见专题，或用大白话直接告诉我你想做什么。我会在对话里实时画出带标注的实景操作图，绝不强行跳转打断你。",
    quickPrompts: [
      { label: "介绍我当前页面的核心用法", prompt: "请扫描我当前所在的软件界面，介绍最常用的操作按钮并标给我看。" },
      { label: "有声漫 / 小说转视频怎么做？", prompt: "在「有声漫」栏目里怎么做小说漫剧视频？请告诉我完整步骤并标出入口。" },
      { label: "怎么自定义画布输出文件名？", prompt: "请教我怎么在画布里给每张输出的图自定义文件名，并在界面上标出位置。" },
      { label: "多张图怎么保持角色一致？", prompt: "怎么让多张图里的角色长相和服装保持一致？" },
    ],
    hideHeader: true,
    autoRestoreLastSession: false,
    allowToolModeToggle: false,
    allowModelPick: true,
    allowSkills: false,
    allowAttachments: true,
    getRefId: () => liveSnapshot?.view || "",
    getContext: () => ({
      uiSnapshot: displayMode === "docked"
        ? refreshCapturedSnapshot()
        : (liveSnapshot || refreshCapturedSnapshot()),
    }),
    shouldAutoShowUIGuide: () => false,
    onBeforeUIGuideRun: async ({ mode } = {}) => {
      if (isOpen && displayMode === "fullscreen") {
        // When launching the floating stepper, collapse without duplicate resume pill
        // because the stepper itself already provides a "📖 返回帮助" button.
        close({ keepForResume: mode !== "stepper" });
        await new Promise((r) => setTimeout(r, 150));
      }
    },
    onReturnToHelp: () => {
      removeResumePill();
      open();
    },
    onSessionsUpdated: ({ sessionId, sessions: list }) => {
      activeSessionId = sessionId || "";
      sessions = Array.isArray(list) ? list : [];
      if (activeSessionId) {
        deferredSession = null;
        const hit = sessions.find((s) => s.id === activeSessionId);
        const curView = liveSnapshot?.view || "";
        const bound = inferViewFromSessionMeta(hit) || activeSessionView || curView;
        if (bound) {
          activeSessionView = bound;
          writeSessionView(activeSessionId, bound);
        }
      } else {
        activeSessionView = "";
      }
      if (tabHistoryBtn) {
        tabHistoryBtn.textContent = sessions.length ? `🕘 历史会话 (${sessions.length})` : "🕘 历史会话";
      }
      if (leftTab === "history") renderLeftBody();
      renderViewContextBar();
    },
  });

  const renderLeftBody = () => {
    if (!leftBodyEl) return;
    clear(leftBodyEl);

    if (leftTab === "guides") {
      HELP_PRESET_GROUPS.forEach((grp) => {
        leftBodyEl.appendChild(el("div", { class: "hc-preset-group" },
          el("div", { class: "hc-preset-group-title" }, grp.group),
          ...grp.items.map((item) => el("button", {
            type: "button",
            class: "hc-preset-card",
            onClick: () => {
              deferredSession = null;
              activeSessionView = liveSnapshot?.view || "";
              void agentPanel.ask(item.prompt);
            },
          },
            el("strong", null, item.title),
            el("span", null, item.desc)
          ))
        ));
      });
      return;
    }

    // History tab
    const topAction = el("button", {
      type: "button",
      class: "btn btn-sm btn-primary hc-new-sess-btn",
      onClick: () => {
        deferredSession = null;
        agentPanel.newSession();
        renderViewContextBar();
        agentPanel.focus();
      },
    }, "＋ 新建帮助对话");
    leftBodyEl.appendChild(topAction);

    if (!sessions.length) {
      leftBodyEl.appendChild(el("div", { class: "hc-hist-empty muted" }, "暂无历史帮助会话，在右侧提问后会自动保存。"));
      return;
    }

    const listEl = el("div", { class: "hc-hist-list" });
    sessions.forEach((s) => {
      const isActive = s.id === activeSessionId;
      const row = el("div", {
        class: "hc-hist-row" + (isActive ? " is-active" : ""),
        onClick: () => {
          deferredSession = null;
          activeSessionView = inferViewFromSessionMeta(s) || liveSnapshot?.view || "";
          void agentPanel.openSession(s.id);
        },
      },
        el("div", { class: "hc-hist-meta" },
          el("strong", { title: s.title || "未命名对话" }, s.title || "未命名帮助对话"),
          el("span", { class: "muted" }, [formatRelTime(s.updatedAt), s.messageCount ? `${s.messageCount} 条` : ""].filter(Boolean).join(" · "))
        ),
        el("button", {
          type: "button",
          class: "hc-hist-del",
          title: "删除此历史会话",
          "aria-label": "删除此历史会话",
          onClick: async (e) => {
            e.stopPropagation();
            if (deferredSession?.id === s.id) deferredSession = null;
            const ok = await agentPanel.deleteSession(s.id);
            if (ok) toast("已删除历史会话");
            renderViewContextBar();
          },
        }, "✕")
      );
      listEl.appendChild(row);
    });
    leftBodyEl.appendChild(listEl);
  };

  const applyDisplayMode = () => {
    syncShellDockedClass();
    if (!backdropEl || !dialogEl) return;
    backdropEl.dataset.mode = displayMode;
    dialogEl.dataset.mode = displayMode;
    if (modeBtn) {
      modeBtn.textContent = displayMode === "fullscreen" ? "◨ 贴边对照" : "⤢ 全屏显示";
      modeBtn.title = displayMode === "fullscreen"
        ? "缩小到右侧贴边（自动退让主工作区，绝不遮挡右上角按钮），一边提问一边实时手绘标注"
        : "切换回全屏大窗口浏览";
    }
    if (displayMode === "docked" && isOpen) {
      // Refresh snapshot after workspace margin-right layout settles
      requestAnimationFrame(() => refreshCapturedSnapshot());
    }
  };

  const onKeyDown = (e) => {
    if (!isOpen) return;
    if (e.isComposing || e.keyCode === 229) return;
    if (e.key === "Escape") {
      e.preventDefault();
      close();
    }
  };

  const ensureDOM = () => {
    if (backdropEl) return;

    contextBadgeEl = el("span", { class: "hc-ctx-badge" });
    modeBtn = el("button", {
      type: "button",
      class: "btn btn-sm",
      onClick: () => {
        displayMode = displayMode === "fullscreen" ? "docked" : "fullscreen";
        applyDisplayMode();
      },
    }, "◨ 贴边对照");

    const newChatBtn = el("button", {
      type: "button",
      class: "btn btn-sm",
      title: "开始一段新的帮助对话",
      onClick: () => {
        deferredSession = null;
        agentPanel.newSession();
        renderViewContextBar();
        agentPanel.focus();
      },
    }, "＋ 新建对话");

    const closeBtn = el("button", {
      type: "button",
      class: "icon-btn hc-close-btn",
      title: "关闭使用帮助 (Esc)",
      "aria-label": "关闭使用帮助",
      onClick: () => close(),
    }, "✕");

    tabGuidesBtn = el("button", {
      type: "button",
      class: "hc-seg-btn is-active",
      onClick: () => {
        leftTab = "guides";
        tabGuidesBtn.classList.add("is-active");
        tabHistoryBtn.classList.remove("is-active");
        renderLeftBody();
      },
    }, "📚 常见问题");

    tabHistoryBtn = el("button", {
      type: "button",
      class: "hc-seg-btn",
      onClick: () => {
        leftTab = "history";
        tabHistoryBtn.classList.add("is-active");
        tabGuidesBtn.classList.remove("is-active");
        void agentPanel.loadSessionsList();
        renderLeftBody();
      },
    }, "🕘 历史会话");

    leftBodyEl = el("div", { class: "hc-left-body" });
    viewCtxBarEl = el("div", { class: "hc-view-ctx-bar hidden" });
    agentHostEl = el("div", { class: "hc-agent-host" });

    dialogEl = el("section", {
      class: "hc-dialog",
      role: "dialog",
      "aria-modal": "true",
      "aria-label": "手绘风使用帮助",
      dataset: { mode: displayMode },
    },
      el("header", { class: "hc-head" },
        el("div", { class: "hc-head-left" },
          el("span", { class: "hc-head-ico", "aria-hidden": "true" }, "📖"),
          el("div", { class: "hc-head-titles" },
            el("strong", null, "使用帮助 · AI 实时界面向导"),
            contextBadgeEl
          )
        ),
        el("div", { class: "hc-head-acts" }, newChatBtn, modeBtn, closeBtn)
      ),
      el("div", { class: "hc-body" },
        el("aside", { class: "hc-left" },
          el("div", { class: "hc-seg", role: "tablist" }, tabGuidesBtn, tabHistoryBtn),
          leftBodyEl
        ),
        el("div", { class: "hc-right" }, viewCtxBarEl, agentHostEl)
      )
    );

    backdropEl = el("div", {
      class: "hc-backdrop hidden",
      dataset: { mode: displayMode },
      onClick: (e) => {
        if (displayMode === "fullscreen" && e.target === backdropEl) {
          close();
        }
      },
    }, dialogEl);

    document.body.appendChild(backdropEl);
    agentPanel.mount(agentHostEl);
    renderLeftBody();
    applyDisplayMode();
  };

  function open({ initialPrompt = "" } = {}) {
    removeResumePill();
    // Capture live UI BEFORE the fullscreen help overlay covers it!
    const preOpenSnap = captureLiveUISnapshot({ excludeRoot: backdropEl });
    ensureDOM();
    liveSnapshot = preOpenSnap;
    const curView = liveSnapshot?.view || "";
    updateContextBadge();

    // If user switched to a different view since their last active help session,
    // surface the new view's contextual quick-start header first instead of a stale chat wall (#986).
    if (!initialPrompt && activeSessionId && activeSessionView && curView && activeSessionView !== curView) {
      const prevMeta = sessions.find((s) => s.id === activeSessionId);
      deferredSession = {
        id: activeSessionId,
        title: prevMeta?.title || "上次帮助对话",
      };
      agentPanel.newSession();
    }

    if (!isOpen) {
      isOpen = true;
      backdropEl.classList.remove("hidden");
      syncShellDockedClass();
      document.addEventListener("keydown", onKeyDown);
      void agentPanel.loadSessionsList().then((list) => {
        if (!isOpen || initialPrompt || activeSessionId) return;
        const latest = Array.isArray(list) && list.length > 0 ? list[0] : null;
        if (!latest?.id) {
          deferredSession = null;
          renderViewContextBar();
          return;
        }
        const latestView = inferViewFromSessionMeta(latest);
        if (curView && latestView && latestView === curView) {
          deferredSession = null;
          activeSessionView = latestView;
          void agentPanel.openSession(latest.id);
        } else {
          deferredSession = {
            id: latest.id,
            title: latest.title || "上次帮助对话",
          };
          renderViewContextBar();
        }
      });
    } else {
      syncShellDockedClass();
    }
    renderViewContextBar();

    requestAnimationFrame(() => {
      agentPanel.focus();
      if (initialPrompt) {
        deferredSession = null;
        activeSessionView = curView;
        void agentPanel.ask(initialPrompt);
      }
    });
  }

  function close({ keepForResume = false } = {}) {
    if (!isOpen || !backdropEl) {
      syncShellDockedClass();
      return;
    }
    isOpen = false;
    backdropEl.classList.add("hidden");
    syncShellDockedClass();
    document.removeEventListener("keydown", onKeyDown);
    if (keepForResume) showResumePill();
    else removeResumePill();
  }

  function toggle() {
    if (isOpen) close();
    else open();
  }

  return { open, close, toggle, isOpen: () => isOpen };
}

export function openHelpCenterModal(opts = {}) {
  if (!singleton) singleton = createHelpCenterController();
  singleton.open(opts);
  return singleton;
}

export function toggleHelpCenterModal() {
  if (!singleton) singleton = createHelpCenterController();
  singleton.toggle();
  return singleton;
}
