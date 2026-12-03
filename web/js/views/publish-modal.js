import { api, el, clear, toast, showModal, closeModal, onEvent, copyText } from "../api.js";

const PLATFORM_DEFS = [
  {
    id: "handraw_web",
    name: "手绘风社区",
    icon: "🎨",
    badge: "官方 API 直发 · 免插件",
    needsExtension: false,
    authKey: "handraw_web",
  },
  {
    id: "weixin",
    name: "微信公众号",
    icon: "💬",
    badge: "存入草稿箱",
    needsExtension: true,
    authKey: "weixin",
    loginUrl: "https://mp.weixin.qq.com/",
  },
  {
    id: "xiaohongshu",
    name: "小红书图文",
    icon: "📕",
    badge: "存入草稿箱",
    needsExtension: true,
    authKey: "xiaohongshu",
    loginUrl: "https://creator.xiaohongshu.com/login",
  },
  {
    id: "x_article",
    name: "X Articles 长文",
    icon: "✍️",
    badge: "存入草稿箱",
    needsExtension: true,
    authKey: "x",
    loginUrl: "https://x.com/compose/articles",
  },
  {
    id: "x_post",
    name: "X 图文推文",
    icon: "🐦",
    badge: "存入草稿箱 · ≤4图",
    needsExtension: true,
    authKey: "x",
    loginUrl: "https://x.com/compose/post",
  },
];

const HANDRAW_BOARDS = [
  ["guides", "教程攻略"],
  ["prompts", "提示词与配方"],
  ["showcase", "作品分享"],
  ["tools", "好用的工具"],
];

function openExternalURL(url) {
  if (!url) return;
  api("POST", "/api/open", { url }).catch(() => window.open(url, "_blank", "noopener"));
}

export function openPublisherSetupModal(info = {}) {
  const dirText = info.publisherExtensionDir || "extensions/handraw-publisher";
  const body = el("div", { class: "col", style: { gap: "10px", maxWidth: "520px" } },
    el("p", { style: { margin: 0, lineHeight: "1.6", fontSize: "13px" } },
      "「手绘风多平台发布助手」已内置在客户端中并自动生成预配对文件（defaults.json），只需 3 步加载到 Chrome / Edge，即可一键写入微信公众号、小红书、X 草稿箱："
    ),
    el("ol", { style: { margin: "0 0 0 18px", padding: 0, fontSize: "12.5px", lineHeight: "1.75" } },
      el("li", null, "点击下方「一键准备并打开扩展目录」（自动写入最新配对 Token）。"),
      el("li", null, "在 Chrome / Edge 打开 ", el("code", { class: "mono" }, "chrome://extensions"), "，开启右上角「开发者模式」。"),
      el("li", null, "点击「加载已解压的扩展程序」，选择打开的 ", el("code", { class: "mono" }, "handraw-publisher"), " 目录即可自动连上客户端。")
    ),
    el("div", { class: "card", style: { padding: "8px 10px", background: "var(--paper)" } },
      el("div", { class: "muted", style: { fontSize: "11px" } }, "扩展目录路径"),
      el("code", { class: "mono", style: { fontSize: "11.5px", wordBreak: "break-all" } }, dirText)
    )
  );
  showModal("安装手绘风多平台发布助手", body, [
    el("button", { type: "button", class: "btn", onClick: closeModal }, "关闭"),
    el("button", {
      type: "button",
      class: "btn btn-primary",
      onClick: async () => {
        try {
          const r = await api("POST", "/api/settings/publisher/prepare", { openFolder: true });
          if (r?.publisherExtensionDir) await copyText(r.publisherExtensionDir);
          toast(r?.opened ? "已打开扩展目录并复制路径" : "已准备扩展目录并复制路径");
        } catch (e) { toast(e?.message || "准备扩展失败"); }
      },
    }, "📂 一键准备并打开扩展目录"),
  ]);
}

function defaultXhsTitle(raw) {
  return Array.from(String(raw || "").trim().replace(/\s+/g, " ")).slice(0, 20).join("");
}

function defaultPlainBody(markdown, plainText) {
  const src = String(plainText || markdown || "").trim();
  return src
    .replace(/!\[[^\]]*\]\([^)]+\)/g, "")
    .replace(/^#{1,6}\s+/gm, "")
    .replace(/\n{3,}/g, "\n\n")
    .trim();
}

export async function openPublishModal(opts = {}) {
  const media = Array.isArray(opts.media) ? opts.media.filter((m) => m && m.path) : [];
  const initTitle = String(opts.title || "").trim() || "未命名作品";
  const initSummary = String(opts.summary || "").trim();
  const initMarkdown = String(opts.markdown || "");
  const initWechatHtml = String(opts.wechatHtml || "");
  const initPlain = defaultPlainBody(initMarkdown, opts.plainText);
  const initTags = Array.isArray(opts.tags) ? opts.tags.filter(Boolean) : [];

  const visibleDefs = Array.isArray(opts.allowedTargets) && opts.allowedTargets.length
    ? PLATFORM_DEFS.filter((d) => opts.allowedTargets.includes(d.id))
    : (opts.source === "article"
        ? PLATFORM_DEFS.filter((d) => ["handraw_web", "weixin", "x_article", "x_post"].includes(d.id))
        : (opts.source === "post" || opts.source === "canvas_xhs"
            ? PLATFORM_DEFS.filter((d) => ["xiaohongshu", "x_post", "handraw_web"].includes(d.id))
            : PLATFORM_DEFS));
  const visibleIds = new Set(visibleDefs.map((d) => d.id));

  const selected = new Set(
    (Array.isArray(opts.defaultTargets) && opts.defaultTargets.length
      ? opts.defaultTargets
      : (opts.source === "canvas_xhs" || opts.source === "post" ? ["xiaohongshu"] : ["handraw_web"])
    ).filter((id) => visibleIds.has(id))
  );

  let statusData = { connected: false, platforms: {} };
  let activeJob = null;
  let running = false;
  let unsubEvents = null;

  // Per-platform editable overrides
  let handrawBoard = "guides";
  let handrawPrice = 0;
  let xhsTitle = defaultXhsTitle(initTitle);
  let xhsBody = Array.from(initPlain).slice(0, 960).join("");
  let xhsTagsText = initTags.map((t) => String(t).replace(/^#+/, "")).join(" ");
  let xPostText = [initTitle, Array.from(initPlain).slice(0, 200).join("")].filter(Boolean).join("\n\n");

  const statusBar = el("div", { class: "pub-status-bar" });
  const platformGrid = el("div", { class: "pub-plat-grid" });
  const tuningBox = el("div", { class: "pub-tuning-box" });
  const progressBox = el("div", { class: "pub-progress-box hidden" });
  const submitBtn = el("button", { type: "button", class: "btn btn-primary" }, "🚀 开始发布 / 存草稿");

  const renderStatusBar = () => {
    clear(statusBar);
    const connected = Boolean(statusData.connected);
    const pill = el("span", { class: "pub-conn-pill " + (connected ? "is-on" : "is-off") },
      connected ? `🟢 发布助手已连接${statusData.extensionVersion ? ` (v${statusData.extensionVersion})` : ""}` : "🟡 浏览器发布助手未连接（手绘风社区仍可直接 API 发布）"
    );
    const rightBtns = el("div", { class: "row", style: { gap: "6px" } },
      connected
        ? el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: async () => {
              try {
                toast("正在检测各平台登录状态…");
                statusData = await api("POST", "/api/publisher/check-auth", {});
                renderStatusBar();
                renderPlatforms();
              } catch (e) { toast(e?.message || "检测失败"); }
            },
          }, "刷新登录态")
        : el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: async () => {
              try {
                const r = await api("POST", "/api/settings/publisher/prepare", { openFolder: true });
                if (r?.publisherExtensionDir) await copyText(r.publisherExtensionDir);
                toast(r?.opened ? "已打开插件目录：在浏览器扩展页加载即可自动连接" : "已准备插件目录并复制路径");
              } catch (e) { toast(e?.message || "准备扩展失败"); }
            },
          }, "📂 安装/打开插件目录"),
      !connected ? el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: async () => {
          statusData = await api("GET", "/api/publisher/status").catch(() => statusData);
          renderStatusBar();
          renderPlatforms();
        },
      }, "重检连接") : null
    );
    statusBar.append(pill, rightBtns);
  };

  const renderTuning = () => {
    clear(tuningBox);
    const blocks = [];
    if (selected.has("handraw_web")) {
      const boardSel = el("select", {
        class: "input",
        onChange: (e) => { handrawBoard = e.target.value; },
      }, ...HANDRAW_BOARDS.map(([v, label]) => el("option", { value: v, selected: handrawBoard === v }, label)));
      const priceIn = el("input", {
        class: "input",
        type: "number",
        min: "0",
        max: "100",
        value: String(handrawPrice),
        style: { width: "90px" },
        onInput: (e) => { handrawPrice = Math.max(0, Math.min(100, Number(e.target.value) || 0)); },
      });
      blocks.push(el("div", { class: "pub-tune-card" },
        el("div", { class: "pub-tune-title" }, "🎨 手绘风社区设置（官方 API 直发）"),
        el("div", { class: "row", style: { gap: "10px", flexWrap: "wrap", alignItems: "center" } },
          el("label", { class: "row", style: { gap: "6px", fontSize: "12px" } }, "板块", boardSel),
          el("label", { class: "row", style: { gap: "6px", fontSize: "12px" } }, "积分定价（0=免费）", priceIn)
        )
      ));
    }
    if (selected.has("xiaohongshu")) {
      const titleCnt = el("span", { class: "muted mono", style: { fontSize: "11px" } }, `${Array.from(xhsTitle).length}/20`);
      const titleIn = el("input", {
        class: "input",
        value: xhsTitle,
        maxlength: "20",
        placeholder: "小红书标题（≤20 字）",
        onInput: (e) => {
          xhsTitle = e.target.value;
          titleCnt.textContent = `${Array.from(xhsTitle).length}/20`;
        },
      });
      const bodyIn = el("textarea", {
        class: "input",
        rows: 3,
        value: xhsBody,
        placeholder: "小红书正文（≤1000 字）",
        onInput: (e) => { xhsBody = e.target.value; },
      });
      const tagsIn = el("input", {
        class: "input",
        value: xhsTagsText,
        placeholder: "话题标签（空格分隔，如 AI绘画 手绘风）",
        onInput: (e) => { xhsTagsText = e.target.value; },
      });
      blocks.push(el("div", { class: "pub-tune-card" },
        el("div", { class: "row", style: { justifyContent: "space-between" } },
          el("span", { class: "pub-tune-title" }, `📕 小红书草稿设置（将上传 ${Math.min(media.length, 18)} 张图）`),
          titleCnt
        ),
        titleIn,
        bodyIn,
        tagsIn
      ));
    }
    if (selected.has("x_post")) {
      const xIn = el("textarea", {
        class: "input",
        rows: 3,
        value: xPostText,
        placeholder: "X 推文文案（将携带前 4 张图存入 X 草稿箱）",
        onInput: (e) => { xPostText = e.target.value; },
      });
      blocks.push(el("div", { class: "pub-tune-card" },
        el("div", { class: "pub-tune-title" }, `🐦 X 推文草稿设置（附带 ${Math.min(media.length, 4)} 张图）`),
        xIn
      ));
    }
    if (blocks.length) {
      tuningBox.classList.remove("hidden");
      tuningBox.append(...blocks);
    } else {
      tuningBox.classList.add("hidden");
    }
  };

  const renderPlatforms = () => {
    clear(platformGrid);
    const plats = statusData.platforms || {};
    const connected = Boolean(statusData.connected);

    for (const def of visibleDefs) {
      const auth = plats[def.authKey] || {};
      const disabled = def.needsExtension && !connected;
      if (disabled && selected.has(def.id)) {
        // Keep selection visual clear, only block submit if user doesn't connect.
      }
      const isChecked = selected.has(def.id);
      const chk = el("input", {
        type: "checkbox",
        checked: isChecked,
        disabled: running,
        onChange: () => {
          if (chk.checked) selected.add(def.id);
          else selected.delete(def.id);
          renderPlatforms();
          renderTuning();
          syncSubmitBtn();
        },
      });

      let authEl;
      if (!def.needsExtension) {
        authEl = auth.isAuthenticated
          ? el("span", { class: "pub-auth-ok" }, `✓ ${auth.username || "客户端已登录"}`)
          : el("span", { class: "pub-auth-warn" }, "需先登录手绘风账号");
      } else if (!connected) {
        authEl = el("span", { class: "muted", style: { fontSize: "11px" } }, "需连接发布助手插件");
      } else if (auth.isAuthenticated) {
        authEl = el("span", { class: "pub-auth-ok" }, `✓ ${auth.username || "已登录"}`);
      } else {
        authEl = el("button", {
          type: "button",
          class: "btn-link-inline",
          onClick: (e) => {
            e.preventDefault();
            e.stopPropagation();
            openExternalURL(auth.loginUrl || def.loginUrl);
          },
        }, "未登录 · 去登录 ↗");
      }

      const card = el("label", {
        class: "pub-plat-card" + (isChecked ? " is-selected" : "") + (disabled ? " is-dim" : ""),
      },
        chk,
        el("div", { class: "pub-plat-body" },
          el("div", { class: "pub-plat-top" },
            el("span", { class: "pub-plat-name" }, `${def.icon} ${def.name}`),
            el("span", { class: "pub-plat-badge" }, def.badge)
          ),
          el("div", { class: "pub-plat-sub" }, authEl)
        )
      );
      platformGrid.appendChild(card);
    }
    syncSubmitBtn();
  };

  const syncSubmitBtn = () => {
    const targets = Array.from(selected);
    submitBtn.disabled = running || targets.length === 0;
    submitBtn.textContent = running
      ? "⏳ 正在同步…"
      : (targets.length ? `🚀 同步到 ${targets.length} 个平台` : "请至少勾选 1 个平台");
  };

  const renderProgress = () => {
    if (!activeJob) {
      progressBox.classList.add("hidden");
      return;
    }
    progressBox.classList.remove("hidden");
    clear(progressBox);
    progressBox.appendChild(el("div", { class: "pub-tune-title", style: { marginBottom: "6px" } }, "同步进度与结果"));

    for (const pid of activeJob.targets || []) {
      const def = PLATFORM_DEFS.find((d) => d.id === pid) || { icon: "📤", name: pid };
      const r = (activeJob.results || {})[pid] || { status: "pending", message: "等待中…" };
      const url = r.draftUrl || r.postUrl || "";
      const stIcon = r.status === "done" ? "✅" : (r.status === "error" ? "❌" : "⏳");

      const row = el("div", { class: "pub-prog-row is-" + (r.status || "pending") },
        el("div", { class: "pub-prog-main" },
          el("span", { class: "pub-prog-name" }, `${stIcon} ${def.icon} ${def.name}`),
          el("span", { class: "pub-prog-msg" }, r.error || r.message || (r.status === "done" ? "已完成" : "处理中…"))
        ),
        el("div", { class: "row", style: { gap: "6px", flexShrink: "0" } },
          url ? el("button", {
            type: "button",
            class: "btn btn-sm btn-primary",
            onClick: () => openExternalURL(url),
          }, r.draftOnly ? "打开草稿箱 ↗" : "查看帖子 ↗") : null,
          r.status === "error" ? el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => runPublish([pid]),
          }, "重试") : null
        )
      );
      progressBox.appendChild(row);
    }
  };

  const runPublish = async (overrideTargets = null) => {
    const targets = overrideTargets || Array.from(selected);
    if (!targets.length) {
      toast("请至少勾选一个目标平台");
      return;
    }
    const needsExt = targets.some((t) => t !== "handraw_web");
    if (needsExt && !statusData.connected) {
      toast("所选外部平台需要先连接「手绘风多平台发布助手」浏览器插件");
      return;
    }
    if (targets.includes("xiaohongshu") && media.length === 0) {
      toast("小红书图文至少需要 1 张已生成图片");
      return;
    }
    running = true;
    syncSubmitBtn();
    try {
      const parsedTags = xhsTagsText.split(/[\s,，#]+/).map((s) => s.trim()).filter(Boolean);
      const res = await api("POST", "/api/publisher/jobs", {
        source: opts.source || "article",
        title: initTitle,
        summary: initSummary,
        markdown: initMarkdown,
        wechatHtml: initWechatHtml,
        plainText: initPlain,
        tags: parsedTags.length ? parsedTags : initTags,
        targets,
        media: media.map((m, idx) => ({
          path: m.path,
          role: m.role || (idx === 0 ? "cover" : "inline"),
          filename: m.filename || "",
          placeholder: m.placeholder || `local://${idx}`,
        })),
        overrides: {
          handraw_web: { category: handrawBoard, price: handrawPrice },
          xiaohongshu: { title: xhsTitle, content: xhsBody, tags: parsedTags },
          x_post: { text: xPostText },
        },
      });
      activeJob = res.job;
      renderProgress();
      if (activeJob && activeJob.status !== "running") {
        running = false;
        syncSubmitBtn();
      }
    } catch (e) {
      running = false;
      syncSubmitBtn();
      toast(e?.message || "发起发布任务失败");
    }
  };

  submitBtn.addEventListener("click", () => runPublish(null));

  const body = el("div", { class: "col pub-modal-body", style: { gap: "10px" } },
    el("div", { class: "pub-summary-line" },
      el("strong", null, initTitle),
      el("span", { class: "muted", style: { fontSize: "12px" } }, `共 ${media.length} 张配图 · 外部平台默认写入草稿箱，绝不自动群发`)
    ),
    statusBar,
    platformGrid,
    tuningBox,
    progressBox
  );

  const cleanup = () => {
    if (typeof unsubEvents === "function") {
      unsubEvents();
      unsubEvents = null;
    }
  };

  unsubEvents = onEvent((msg) => {
    if (!body.isConnected) {
      cleanup();
      return;
    }
    if (msg?.type !== "publisher") return;
    const ev = msg.data || {};
    if (ev.event === "connected" || ev.event === "disconnected" || ev.event === "auth_updated") {
      api("GET", "/api/publisher/status").then((s) => {
        statusData = s || statusData;
        renderStatusBar();
        renderPlatforms();
      }).catch(() => {});
    } else if (ev.event === "job_progress" && activeJob && ev.jobId === activeJob.jobId && ev.job) {
      activeJob = ev.job;
      renderProgress();
      if (activeJob.status !== "running") {
        running = false;
        syncSubmitBtn();
      }
    }
  });

  const modalTitle = opts.source === "article"
    ? "🚀 发布文章（公众号 · X · 手绘风）"
    : (opts.source === "post" || opts.source === "canvas_xhs"
        ? "🚀 发布笔记（小红书草稿箱 · X · 手绘风）"
        : "🚀 发布与多平台草稿同步");
  showModal(modalTitle, body, [
    el("button", { type: "button", class: "btn", onClick: () => { cleanup(); closeModal(); } }, "关闭"),
    submitBtn,
  ]);

  renderStatusBar();
  renderPlatforms();
  renderTuning();

  // Fetch live broker status asynchronously.
  try {
    statusData = await api("GET", "/api/publisher/status");
    renderStatusBar();
    renderPlatforms();
    if (statusData.connected) {
      api("POST", "/api/publisher/check-auth", {}).then((fresh) => {
        if (!body.isConnected) return;
        statusData = fresh || statusData;
        renderStatusBar();
        renderPlatforms();
      }).catch(() => {});
    }
  } catch {}
}
