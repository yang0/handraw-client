// Fullscreen / Docked AI Help Center with Preset Topics, Session History, and
// Live Hand-Drawn Real-UI Annotation (#855).
import { clear, el, toast } from "./api.js";
import { createAgentPanel } from "./agent-panel.js";
import { dismissActiveCoachmark } from "./handraw-coachmark.js";
import { captureLiveUISnapshot } from "./ui-help-guide.js";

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
        desc: "导入小说、剧本改写、锁脸与配音合成 MP4",
        prompt: "有声漫 / 小说漫剧视频怎么做？请告诉我两条路径并直接在界面内部标出入口。",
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

  let backdropEl = null;
  let dialogEl = null;
  let modeBtn = null;
  let contextBadgeEl = null;
  let leftBodyEl = null;
  let tabGuidesBtn = null;
  let tabHistoryBtn = null;
  let agentHostEl = null;
  let resumePillEl = null;

  const refreshCapturedSnapshot = () => {
    liveSnapshot = captureLiveUISnapshot({ excludeRoot: backdropEl });
    updateContextBadge();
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

  const agentPanel = createAgentPanel({
    scope: "help",
    profile: "app_help",
    title: "手绘风使用向导",
    subtitle: "对话内实时绘制手绘标注图卡 · 支持可选跨页悬浮跟练",
    placeholder: "问我任何软件使用问题，如「有声漫怎么做」「几百张图怎么批量改名」…",
    emptyTitle: "你好，我是手绘风使用帮助向导",
    emptySub: "点左侧常见问题，或用大白话直接告诉我你想做什么。我会在对话里直接实时画出带红框步骤的手绘标注图，绝不强行跳转打断你。",
    quickPrompts: [
      { label: "怎么自定义画布输出文件名？", prompt: "请教我怎么在画布里给每张输出的图自定义文件名，并在界面上标出位置。" },
      { label: "介绍我当前页面的核心用法", prompt: "请扫描我当前所在的软件界面，介绍最常用的操作按钮并标给我看。" },
      { label: "去哪配置第三方 API Key？", prompt: "怎么配置第三方 API Key 或自定义模型？请指给我看。" },
      { label: "多张图怎么保持角色一致？", prompt: "怎么让多张图里的角色长相和服装保持一致？" },
    ],
    hideHeader: true,
    autoRestoreLastSession: true,
    allowToolModeToggle: false,
    allowModelPick: true,
    allowSkills: false,
    allowAttachments: true,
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
      if (tabHistoryBtn) {
        tabHistoryBtn.textContent = sessions.length ? `🕘 历史会话 (${sessions.length})` : "🕘 历史会话";
      }
      if (leftTab === "history") renderLeftBody();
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
        agentPanel.newSession();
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
            const ok = await agentPanel.deleteSession(s.id);
            if (ok) toast("已删除历史会话");
          },
        }, "✕")
      );
      listEl.appendChild(row);
    });
    leftBodyEl.appendChild(listEl);
  };

  const applyDisplayMode = () => {
    if (!backdropEl || !dialogEl) return;
    backdropEl.dataset.mode = displayMode;
    dialogEl.dataset.mode = displayMode;
    if (modeBtn) {
      modeBtn.textContent = displayMode === "fullscreen" ? "◨ 贴边对照" : "⤢ 全屏显示";
      modeBtn.title = displayMode === "fullscreen"
        ? "缩小到右侧贴边，一边提问一边在左侧真界面实时手绘标注"
        : "切换回全屏大窗口浏览";
    }
    if (displayMode === "docked") {
      refreshCapturedSnapshot();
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
        agentPanel.newSession();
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
        el("div", { class: "hc-right" }, agentHostEl)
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
    updateContextBadge();

    if (!isOpen) {
      isOpen = true;
      backdropEl.classList.remove("hidden");
      document.addEventListener("keydown", onKeyDown);
      void agentPanel.loadSessionsList();
    }
    requestAnimationFrame(() => {
      agentPanel.focus();
      if (initialPrompt) {
        void agentPanel.ask(initialPrompt);
      }
    });
  }

  function close({ keepForResume = false } = {}) {
    if (!isOpen || !backdropEl) return;
    isOpen = false;
    backdropEl.classList.add("hidden");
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
