import { api, canSoftRefreshView, clear, closeModal, confirmModal, el, getCachedApi, inkFeedback, onEvent, openURL, pulseAnchor, showModal, showStackedModal, toast } from "../api.js";
import { createTextModelPicker, formatSkillSourceLabel, groupSkillsForDisplay, openHarnessSkillImportModal } from "../skills-ui.js";

export function mirrorTag(m) {
  if (m === "atomgit" || m === "gitee") return "AtomGit";
  if (m === "github") return "GitHub";
  return "";
}

export function pricingBadge(pricing) {
  const model = pricing?.model || "free";
  if (!pricing || model === "free") return null;
  if (model === "pro") return el("span", { class: "pm-chip pm-price-pro" }, "Pro 会员");
  if (model === "credits" && pricing.credits > 0) {
    return el("span", { class: "pm-chip pm-price-paid" }, `${pricing.credits} 积分`);
  }
  if (model === "paid" && pricing.priceCents > 0) {
    return el("span", { class: "pm-chip pm-price-paid" }, `¥${(pricing.priceCents / 100).toFixed(2)}`);
  }
  return null;
}

function formatBytes(n) {
  const b = Number(n || 0);
  if (b <= 0) return "0 KB";
  if (b < 1024 * 1024) return `${Math.max(1, Math.round(b / 1024))} KB`;
  return `${(b / (1024 * 1024)).toFixed(1)} MB`;
}

function formatDateShort(raw) {
  if (!raw) return "";
  try {
    const d = new Date(raw);
    if (Number.isNaN(d.getTime())) return String(raw);
    return d.toLocaleDateString();
  } catch {
    return "";
  }
}

export function renderSourceChips(sources, busy, onRemove) {
  const wrap = el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", alignItems: "center" } });
  (sources || []).forEach((s) => {
    const mTag = mirrorTag(s.activeMirror);
    wrap.appendChild(el("span", {
      class: "badge" + (s.official ? " badge-accent" : ""),
      title: s.error
        ? `${s.url}\n加载失败：${s.error}${s.fallback ? "（已使用内置回退索引）" : ""}`
        : (s.activeUrl || s.url),
      style: { display: "inline-flex", alignItems: "center", gap: "5px", padding: "3px 9px" },
    },
      s.name || s.id,
      s.fallback ? "（离线索引）" : (s.error ? "（连接失败）" : `${mTag ? " · " + mTag : ""} · ${s.count || 0}`),
      !s.official && onRemove
        ? el("button", {
            type: "button",
            class: "gal-chip-x",
            "aria-label": `移除市场源 ${s.name || s.id}`,
            disabled: Boolean(busy),
            onClick: () => onRemove(s),
          }, "×")
        : null
    ));
  });
  return wrap;
}

// =========================================================================
// Shared: Extension Market Inclusion Submission Modal (integrated with handraw-web #523)
// =========================================================================

const CHANNEL_OPTIONS = [
  {
    value: "plugin",
    ico: "🧩",
    label: "工作台插件",
    desc: "扩展手绘风功能与新视图",
    repoPlaceholder: "https://github.com/owner/repo 或 npm:@scope/pkg",
  },
  {
    value: "gallery",
    ico: "🖼",
    label: "图库插件",
    desc: "参考图、姿势、道具素材包",
    repoPlaceholder: "https://github.com/owner/gallery-repo 或 index.json / .zip 地址",
  },
  {
    value: "prompt-pack",
    ico: "📚",
    label: "提示词库",
    desc: "开源提示词案例库与结构化模板包",
    repoPlaceholder: "https://github.com/owner/awesome-prompts 或 prompt-pack.json 地址",
  },
  {
    value: "skill",
    ico: "✨",
    label: "AI Skills",
    desc: "SKILL.md 写作或生图工作流",
    repoPlaceholder: "https://github.com/owner/skill-repo 或 SKILL.md 仓库地址",
  },
];

const ROLE_OPTIONS = [
  {
    value: "recommend",
    ico: "🌟",
    title: "发现好物，顺手推荐",
    desc: "看到别人做的好用插件或 Skill，推荐收录",
  },
  {
    value: "author",
    ico: "🛠",
    title: "我自己开发的",
    desc: "原创插件申请上架官方市场，展示给更多创作者",
  },
];

const SUBMISSION_STATUS_MAP = {
  pending: { label: "审核中", cls: "badge badge-warn" },
  approved: { label: "已收录", cls: "badge badge-ok" },
  rejected: { label: "未通过", cls: "badge badge-err" },
};

function inferAuthorFromRepoUrl(raw) {
  const s = String(raw || "").trim();
  if (!s) return "";
  const gh = s.match(/^https?:\/\/(?:www\.)?(?:github\.com|atomgit\.com|gitee\.com)\/([A-Za-z0-9_.-]+)\/[A-Za-z0-9_.-]+/i);
  if (gh) return gh[1];
  const shortRepo = s.match(/^([A-Za-z0-9_.-]+)\/[A-Za-z0-9_.-]+$/);
  if (shortRepo) return shortRepo[1];
  return "";
}

function buildSubmissionNotes(role, rawNote) {
  const tag = role === "author" ? "[作者自荐]" : "[好物推荐]";
  const clean = String(rawNote || "").trim();
  return clean ? `${tag} ${clean}` : tag;
}

export function openExtensionSubmitModal(ctx, { channel = "plugin", prefill = null, role = "" } = {}) {
  let mode = "form"; // "form" | "mine"
  // 2-step flow (#157, #189): "url" (paste repo URL) -> "confirm" (AI parsed basic info, confirm & submit)
  let step = (prefill?.repoUrl && prefill?.name) ? "confirm" : "url";
  let submitRole = (role === "author" || role === "recommend")
    ? role
    : ((prefill?.repoUrl && prefill?.name) ? "author" : "recommend");
  let selectedChannel = CHANNEL_OPTIONS.some((c) => c.value === channel) ? channel : "plugin";
  let inspecting = false;
  let submitting = false;
  let mineData = null;
  let mineLoading = false;
  let parsedMeta = {
    parsedBy: prefill?.name ? "prefill" : "",
    detectedFiles: [],
    slug: prefill?.slug || "",
    homepageUrl: prefill?.homepageUrl || "",
    authorName: prefill?.authorName || "",
    version: prefill?.version || "",
    tags: Array.isArray(prefill?.tags) ? prefill.tags : [],
  };

  const currentMeta = () => CHANNEL_OPTIONS.find((c) => c.value === selectedChannel) || CHANNEL_OPTIONS[0];
  const formId = "ext-submit-form";

  const repoIn = el("input", {
    id: "ext-sub-repo",
    name: "repoUrl",
    class: "input mono ext-sub-repo-input",
    type: "text",
    value: prefill?.repoUrl || "",
    placeholder: currentMeta().repoPlaceholder,
    autocorrect: "off",
    autocapitalize: "none",
    spellcheck: "false",
    enterkeyhint: "next",
    "aria-describedby": "ext-sub-repo-help",
  });
  const nameIn = el("input", {
    id: "ext-sub-name",
    name: "name",
    class: "input",
    type: "text",
    value: prefill?.name || "",
    placeholder: "例如：公众号一键排版助手",
    required: true,
    minlength: "2",
    maxlength: "80",
    enterkeyhint: "next",
  });
  const descIn = el("textarea", {
    id: "ext-sub-desc",
    name: "description",
    class: "textarea",
    rows: "2",
    required: true,
    minlength: "4",
    maxlength: "600",
    placeholder: "一句话说清它能做什么、最打动你的亮点是什么",
  });
  descIn.value = prefill?.description || "";

  const noteIn = el("textarea", {
    id: "ext-sub-notes",
    name: "notes",
    class: "textarea",
    rows: "2",
    maxlength: "800",
    placeholder: "",
  });
  noteIn.value = prefill?.notes || "";

  const syncPlaceholders = () => {
    repoIn.placeholder = currentMeta().repoPlaceholder;
    noteIn.placeholder = submitRole === "author"
      ? "选填：适用场景、配置提示或作者联系方式，方便审核与后续对接"
      : "选填：为什么推荐它？比如「写长文时特别顺手」「开箱即用」，帮助审核更快了解亮点";
  };
  syncPlaceholders();

  const errBox = el("div", {
    id: "ext-sub-error",
    class: "ext-sub-error",
    role: "alert",
    "aria-live": "polite",
    hidden: true,
  });
  const bodyHost = el("div", { class: "col ext-sub-body" });
  const tabHost = el("div", { class: "row ext-sub-headbar" });
  const actionBtn = el("button", { type: "submit", form: formId, class: "btn btn-primary" }, "✨ AI 自动识别");

  const clearFieldInvalids = () => {
    repoIn.removeAttribute("aria-invalid");
    nameIn.removeAttribute("aria-invalid");
    descIn.removeAttribute("aria-invalid");
  };

  const setErr = (msg, { showLoginLink = false, field = null } = {}) => {
    clear(errBox);
    clearFieldInvalids();
    if (!msg) {
      errBox.hidden = true;
      return;
    }
    if (field) field.setAttribute("aria-invalid", "true");
    errBox.append(el("span", { class: "ext-sub-error-ico", "aria-hidden": "true" }, "!"), el("span", null, msg));
    if (showLoginLink) {
      errBox.append(" ", el("a", {
        href: "#settings",
        class: "ext-sub-login-link",
        onClick: (ev) => { ev.preventDefault(); closeModal(); ctx.go("settings", { anchor: "settings-account" }); },
      }, "前往登录 →"));
    }
    errBox.hidden = false;
  };

  [repoIn, nameIn, descIn].forEach((inp) => {
    inp.addEventListener("input", () => {
      if (inp.getAttribute("aria-invalid") === "true") {
        inp.removeAttribute("aria-invalid");
      }
      if (!errBox.hidden) setErr("");
    });
  });

  const loadMine = async () => {
    mineLoading = true;
    paintBody();
    try {
      mineData = await api("GET", "/api/extensions/submissions/mine?limit=50");
    } catch (e) {
      mineData = { loggedIn: false, items: [], error: e.message };
    } finally {
      mineLoading = false;
      if (bodyHost.isConnected) {
        paintTabs();
        paintBody();
      }
    }
  };

  const syncActionBtn = () => {
    if (mode !== "form") {
      actionBtn.hidden = true;
      actionBtn.style.display = "none";
      return;
    }
    actionBtn.hidden = false;
    actionBtn.style.display = "";
    if (step === "url") {
      actionBtn.disabled = inspecting;
      actionBtn.textContent = inspecting ? "⏳ AI 正在识别仓库…" : "✨ AI 自动识别";
    } else {
      actionBtn.disabled = submitting || inspecting;
      actionBtn.textContent = submitting
        ? "提交中…"
        : (submitRole === "author" ? "确认提交上架" : "确认推荐收录");
    }
  };

  const runInspect = async () => {
    if (inspecting) return;
    setErr("");
    const rawUrl = repoIn.value.trim();
    if (!rawUrl) {
      setErr("请先粘贴仓库地址（支持 GitHub / AtomGit 链接、owner/repo 或 npm 包名）", { field: repoIn });
      repoIn.focus();
      return;
    }
    inspecting = true;
    syncActionBtn();
    paintBody();
    try {
      const res = await api("POST", "/api/extensions/submissions/inspect", {
        repoUrl: rawUrl,
        channel: selectedChannel,
      });
      const info = res?.info || {};
      if (info.channel && CHANNEL_OPTIONS.some((c) => c.value === info.channel)) {
        selectedChannel = info.channel;
      }
      if (info.repoUrl) repoIn.value = info.repoUrl;
      nameIn.value = info.name || nameIn.value || "";
      descIn.value = info.description || descIn.value || "";
      parsedMeta = {
        parsedBy: res?.parsedBy || "manifest",
        detectedFiles: Array.isArray(res?.detectedFiles) ? res.detectedFiles : [],
        slug: info.slug || "",
        homepageUrl: info.homepageUrl || info.repoUrl || "",
        authorName: info.authorName || inferAuthorFromRepoUrl(info.repoUrl || rawUrl),
        version: info.version || "",
        tags: Array.isArray(info.tags) ? info.tags : [],
      };
      syncPlaceholders();
      step = "confirm";
      toast(parsedMeta.parsedBy === "ai" ? "AI 已自动整理仓库信息，核对无误即可提交" : "已读取仓库基础信息，核对后即可提交");
      requestAnimationFrame(() => nameIn.focus());
    } catch (e) {
      setErr(e?.message || "仓库解析失败，可检查链接或点击下方「直接手动填写」", { field: repoIn });
    } finally {
      inspecting = false;
      syncActionBtn();
      if (bodyHost.isConnected) paintBody();
    }
  };

  const runSubmit = async () => {
    if (submitting) return;
    setErr("");
    const name = nameIn.value.trim();
    const repoUrl = repoIn.value.trim();
    const description = descIn.value.trim();
    if (!repoUrl) {
      setErr("请填写仓库或资源地址", { field: repoIn });
      repoIn.focus();
      return;
    }
    if (name.length < 2) {
      setErr("请填写插件名称（至少 2 个字符）", { field: nameIn });
      nameIn.focus();
      return;
    }
    if (description.length < 4) {
      setErr("请填写一句话亮点或用途（至少 4 个字符）", { field: descIn });
      descIn.focus();
      return;
    }
    submitting = true;
    syncActionBtn();
    try {
      const inferredAuthor = parsedMeta.authorName || (submitRole === "recommend" ? inferAuthorFromRepoUrl(repoUrl) : "");
      await api("POST", "/api/extensions/submissions", {
        channel: selectedChannel,
        name,
        slug: parsedMeta.slug || prefill?.slug || "",
        repoUrl,
        homepageUrl: parsedMeta.homepageUrl || repoUrl,
        description,
        authorName: inferredAuthor,
        version: parsedMeta.version || "",
        tags: parsedMeta.tags || [],
        notes: buildSubmissionNotes(submitRole, noteIn.value),
      });
      toast(submitRole === "author"
        ? "提交成功！审核通过后将上架官方市场 🎉"
        : "感谢推荐！已加入收录队列，审核通过后将分享给更多用户 🎉");
      mode = "mine";
      mineData = null;
      paintTabs();
      await loadMine();
    } catch (e) {
      const msg = e?.message || "提交失败，请稍后重试";
      setErr(msg, { showLoginLink: e?.status === 401 || msg.includes("登录") });
    } finally {
      submitting = false;
      if (actionBtn.isConnected) syncActionBtn();
    }
  };

  const handlePasteRepo = async () => {
    try {
      if (!navigator.clipboard?.readText) {
        toast("请直接按 Ctrl/⌘+V 粘贴链接");
        repoIn.focus();
        return;
      }
      const txt = (await navigator.clipboard.readText() || "").trim();
      if (!txt) {
        toast("剪贴板里还没有链接");
        repoIn.focus();
        return;
      }
      repoIn.value = txt;
      setErr("");
      repoIn.focus();
    } catch {
      toast("请按 Ctrl/⌘+V 粘贴仓库链接");
      repoIn.focus();
    }
  };

  repoIn.addEventListener("keydown", (e) => {
    if (e.key === "Enter" && !e.isComposing && mode === "form" && step === "url") {
      e.preventDefault();
      runInspect();
    }
  });

  const buildRoleFieldset = () => {
    return el("fieldset", { class: "ext-sub-fieldset" },
      el("legend", { class: "ext-sub-legend" }, "你是推荐好物，还是提交自研作品？"),
      el("div", { class: "ext-sub-role-grid" },
        ...ROLE_OPTIONS.map((opt) => {
          const rid = `ext-sub-role-${opt.value}`;
          const radio = el("input", {
            type: "radio",
            id: rid,
            name: "submitRole",
            value: opt.value,
            class: "visually-hidden",
            checked: submitRole === opt.value,
            onChange: () => {
              if (!radio.checked) return;
              submitRole = opt.value;
              syncPlaceholders();
              syncActionBtn();
              paintBody();
            },
          });
          return el("label", {
            for: rid,
            class: "ext-sub-role-card" + (submitRole === opt.value ? " is-selected" : ""),
          },
            radio,
            el("span", { class: "ext-sub-role-ico", "aria-hidden": "true" }, opt.ico),
            el("span", { class: "ext-sub-role-copy" },
              el("strong", null, opt.title),
              el("small", null, opt.desc)
            )
          );
        })
      )
    );
  };

  const buildChannelFieldset = (compact = false) => {
    return el("fieldset", { class: "ext-sub-fieldset" },
      el("legend", { class: "ext-sub-legend" }, compact ? "所属插件类目" : "选择插件类目（AI 识别时也会自动校正）"),
      el("div", { class: "ext-sub-ch-grid" + (compact ? " is-compact" : "") },
        ...CHANNEL_OPTIONS.map((opt) => {
          const cid = `ext-sub-ch-${compact ? "c-" : ""}${opt.value}`;
          const radio = el("input", {
            type: "radio",
            id: cid,
            name: "channel",
            value: opt.value,
            class: "visually-hidden",
            checked: selectedChannel === opt.value,
            onChange: () => {
              if (!radio.checked) return;
              selectedChannel = opt.value;
              syncPlaceholders();
              paintBody();
            },
          });
          return el("label", {
            for: cid,
            class: "ext-sub-ch-card" + (selectedChannel === opt.value ? " is-selected" : ""),
          },
            radio,
            el("span", { class: "ext-sub-ch-ico", "aria-hidden": "true" }, opt.ico),
            el("span", { class: "ext-sub-ch-copy" },
              el("strong", null, opt.label),
              !compact ? el("small", null, opt.desc) : null
            )
          );
        })
      )
    );
  };

  const buildStepProgress = () => {
    return el("nav", { class: "ext-sub-steps", "aria-label": "提交步骤" },
      el("ol", { class: "ext-sub-step-list" },
        el("li", {
          class: "ext-sub-step" + (step === "url" ? " is-active" : " is-done"),
          "aria-current": step === "url" ? "step" : null,
        },
          el("span", { class: "ext-sub-step-num", "aria-hidden": "true" }, step === "url" ? "1" : "✓"),
          el("span", null, "贴链接识别")
        ),
        el("li", { class: "ext-sub-step-sep", "aria-hidden": "true" }),
        el("li", {
          class: "ext-sub-step" + (step === "confirm" ? " is-active" : ""),
          "aria-current": step === "confirm" ? "step" : null,
        },
          el("span", { class: "ext-sub-step-num", "aria-hidden": "true" }, "2"),
          el("span", null, "核对并提交")
        )
      )
    );
  };

  const paintTabs = () => {
    clear(tabHost);
    tabHost.appendChild(el("div", { class: "pm-seg-group", role: "tablist", "aria-label": "插件提交与记录切换" },
      el("button", {
        type: "button",
        role: "tab",
        "aria-selected": String(mode === "form"),
        class: "pm-seg-btn" + (mode === "form" ? " is-active" : ""),
        onClick: () => { mode = "form"; paintTabs(); paintBody(); },
      }, "推荐 / 提交"),
      el("button", {
        type: "button",
        role: "tab",
        "aria-selected": String(mode === "mine"),
        class: "pm-seg-btn" + (mode === "mine" ? " is-active" : ""),
        onClick: () => {
          mode = "mine";
          paintTabs();
          if (!mineData) loadMine();
          else paintBody();
        },
      }, `我的记录${mineData?.items?.length ? ` (${mineData.items.length})` : ""}`)
    ));
    if (mode === "form") {
      tabHost.appendChild(buildStepProgress());
    } else {
      tabHost.appendChild(el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: loadMine,
      }, "↻ 刷新"));
    }
    syncActionBtn();
  };

  const paintBody = () => {
    clear(bodyHost);
    if (mode === "form") {
      const form = el("form", {
        id: formId,
        class: "col ext-sub-form",
        novalidate: true,
        onSubmit: (ev) => {
          ev.preventDefault();
          if (step === "url") runInspect();
          else runSubmit();
        },
      });

      if (step === "url") {
        form.append(
          el("div", { class: "ext-sub-hero" },
            el("div", { class: "ext-sub-hero-copy" },
              el("strong", null, "好用的扩展，让更多人一起用上"),
              el("p", null, "不管是你自己开发的，还是看到别人做得超顺手的宝藏插件，贴个链接就能推荐——AI 自动帮你填表，审核通过后上架官方市场。")
            )
          ),
          buildRoleFieldset(),
          buildChannelFieldset(false),
          el("div", { class: "field ext-sub-field" },
            el("div", { class: "ext-sub-label-row" },
              el("label", { for: "ext-sub-repo" }, "仓库或资源链接 ", el("span", { class: "ext-sub-req", "aria-hidden": "true" }, "*")),
              el("button", {
                type: "button",
                class: "ext-sub-paste-btn",
                onClick: handlePasteRepo,
              }, "📋 从剪贴板粘贴")
            ),
            repoIn,
            el("span", { id: "ext-sub-repo-help", class: "ext-sub-help" },
              "支持 GitHub / AtomGit 链接、owner/repo、npm:@scope/pkg、SKILL.md 或 index.json 地址"
            )
          ),
          inspecting
            ? el("div", { class: "ext-sub-loading", role: "status", "aria-live": "polite" },
                el("span", { class: "ext-sub-spinner", "aria-hidden": "true" }),
                el("span", null, "AI 正在读取仓库清单与 README，自动提取名称、类目与亮点简介…")
              )
            : el("div", { class: "ext-sub-skip-row" },
                el("button", {
                  type: "button",
                  class: "ext-sub-link-btn",
                  onClick: () => {
                    setErr("");
                    step = "confirm";
                    parsedMeta.parsedBy = "manual";
                    if (submitRole === "recommend" && !parsedMeta.authorName) {
                      parsedMeta.authorName = inferAuthorFromRepoUrl(repoIn.value);
                    }
                    paintTabs();
                    paintBody();
                    requestAnimationFrame(() => (repoIn.value.trim() ? nameIn : repoIn).focus());
                  },
                }, "不想等解析？直接手动填写基础信息 →")
              ),
          errBox
        );
        bodyHost.appendChild(form);
        return;
      }

      // Step 2: Compact Confirmation Card + optional recommendation reason
      const statusText = parsedMeta.parsedBy === "ai"
        ? `✨ AI 已自动识别${parsedMeta.detectedFiles.length ? `（${parsedMeta.detectedFiles.slice(0, 3).join("、")}）` : ""}`
        : parsedMeta.parsedBy === "manifest"
        ? `✓ 已提取仓库清单${parsedMeta.detectedFiles.length ? `（${parsedMeta.detectedFiles.slice(0, 3).join("、")}）` : ""}`
        : parsedMeta.parsedBy === "prefill"
        ? "已带入当前扩展信息，核对后即可提交"
        : "填写以下几项基础信息即可提交";

      const metaBits = [
        submitRole === "author" ? "🛠 作者自荐" : "🌟 好物推荐",
        parsedMeta.authorName ? `作者：${parsedMeta.authorName}` : "",
        parsedMeta.version ? `v${parsedMeta.version.replace(/^v/i, "")}` : "",
      ].filter(Boolean);

      const summaryCard = el("div", { class: "ext-sub-summary" },
        el("div", { class: "ext-sub-summary-top" },
          el("span", { class: "badge badge-accent" }, statusText),
          el("div", { class: "row", style: { gap: "6px" } },
            el("button", {
              type: "button",
              class: "btn btn-sm",
              disabled: inspecting,
              onClick: runInspect,
            }, inspecting ? "识别中…" : "↻ 重新识别"),
            el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: () => {
                setErr("");
                step = "url";
                paintTabs();
                paintBody();
                requestAnimationFrame(() => repoIn.focus());
              },
            }, "← 换个链接")
          )
        ),
        el("div", { class: "mono ext-sub-summary-url" }, repoIn.value.trim() || "（尚未填写仓库链接）"),
        el("div", { class: "ext-sub-summary-meta" },
          ...metaBits.map((b) => el("span", { class: "ext-sub-meta-chip" }, b)),
          ...(parsedMeta.tags || []).slice(0, 4).map((t) => el("span", { class: "ext-sub-meta-chip is-tag" }, `#${t}`))
        )
      );

      form.append(...[
        summaryCard,
        !repoIn.value.trim()
          ? el("div", { class: "field ext-sub-field" },
              el("label", { for: "ext-sub-repo" }, "仓库或资源链接 ", el("span", { class: "ext-sub-req", "aria-hidden": "true" }, "*")),
              repoIn
            )
          : null,
        buildChannelFieldset(true),
        el("div", { class: "field ext-sub-field" },
          el("label", { for: "ext-sub-name" }, "插件名称 ", el("span", { class: "ext-sub-req", "aria-hidden": "true" }, "*")),
          nameIn
        ),
        el("div", { class: "field ext-sub-field" },
          el("label", { for: "ext-sub-desc" }, "一句话亮点 / 用途 ", el("span", { class: "ext-sub-req", "aria-hidden": "true" }, "*")),
          descIn
        ),
        el("div", { class: "field ext-sub-field" },
          el("label", { for: "ext-sub-notes" }, submitRole === "author" ? "补充说明 / 联系方式（选填）" : "推荐理由（选填）"),
          noteIn
        ),
        errBox,
      ].filter(Boolean));
      bodyHost.appendChild(form);
      return;
    }

    if (mineLoading) {
      bodyHost.appendChild(el("div", { class: "ext-sub-empty muted", role: "status" }, "正在加载你的推荐与提交记录…"));
      return;
    }
    if (mineData && mineData.loggedIn === false) {
      bodyHost.appendChild(el("div", { class: "ext-sub-empty col" },
        el("strong", null, "登录后同步你的推荐记录"),
        el("span", { class: "muted" }, "登录手绘风账号即可提交插件收录，并实时查看审核进度。"),
        el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          onClick: () => { closeModal(); ctx.go("settings", { anchor: "settings-account" }); },
        }, "前往登录")
      ));
      return;
    }
    const items = Array.isArray(mineData?.items) ? mineData.items : [];
    if (!items.length) {
      bodyHost.appendChild(el("div", { class: "ext-sub-empty col" },
        el("strong", null, "还没有推荐或提交过插件"),
        el("span", { class: "muted" }, "发现好用的工作台插件、图库、Skill 或写作插件？点左上角切回「推荐 / 提交」，贴个链接 30 秒就能分享给大家。"),
        el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          onClick: () => { mode = "form"; step = "url"; paintTabs(); paintBody(); requestAnimationFrame(() => repoIn.focus()); },
        }, "🧩 立即推荐一个")
      ));
      return;
    }
    const listWrap = el("div", { class: "col ext-sub-mine-list" });
    items.forEach((it) => {
      const sb = SUBMISSION_STATUS_MAP[it.status] || { label: it.status || "审核中", cls: "badge" };
      listWrap.appendChild(el("div", { class: "ext-sub-mine-card" },
        el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "6px", flexWrap: "wrap" } },
          el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } },
            el("strong", null, it.name),
            el("span", { class: "badge" }, it.channelLabel || it.channel),
            el("span", { class: sb.cls }, sb.label)
          ),
          el("span", { class: "muted", style: { fontSize: "11.5px" } }, formatDateShort(it.createdAt))
        ),
        el("div", { class: "mono muted", style: { fontSize: "11.5px", wordBreak: "break-all" } }, it.repoUrl),
        it.adminNote
          ? el("div", { class: "ext-sub-admin-note" }, `审核反馈：${it.adminNote}`)
          : null
      ));
    });
    bodyHost.appendChild(listWrap);
  };

  paintTabs();
  paintBody();

  showModal("推荐 / 提交好用的插件", el("div", { class: "col", style: { gap: "12px" } }, tabHost, bodyHost), [
    el("button", { type: "button", class: "btn", onClick: closeModal }, "关闭"),
    actionBtn,
  ], { className: "modal-ext-submit" });
  if (step === "url") requestAnimationFrame(() => repoIn.focus());
}

// =========================================================================
// 1. Galleries Channel (图库插件：页内独立管理 市场 / 已安装)
// =========================================================================

export function renderGalleriesMarketTab(stage, ctx, helpers) {
  const { getMirror, makeSkeletonGrid, refreshHub } = helpers;
  let subMode = "market"; // "market" | "installed"
  let data = null;
  let activeCat = "";
  let query = "";
  let busyId = "";
  let panelMode = ""; // "" | "add-source"

  const openManualInstallGalleryModal = () => {
    const srcIn = el("input", {
      class: "input",
      style: { flex: "1", minWidth: "240px" },
      autocorrect: "off",
      autocapitalize: "none",
      spellcheck: "false",
      placeholder: "本地图库目录 / .json / .zip 路径，或 https://... 链接",
    });
    const idIn = el("input", {
      class: "input mono",
      type: "text",
      placeholder: "自定义图库 ID（可选，留空自动读取清单 ID）",
    });
    const submitBtn = el("button", {
      type: "button",
      class: "btn btn-primary",
      onClick: async () => {
        const src = srcIn.value.trim();
        if (!src) return toast("请输入图库路径或链接");
        submitBtn.disabled = true;
        submitBtn.textContent = "安装中…";
        try {
          data = await api("POST", "/api/galleries/market/install", {
            source: src,
            url: src,
            id: idIn.value.trim(),
            mirror: getMirror(),
          });
          closeModal();
          const added = (data?.installed || [])[0];
          toast(`已安装图库插件「${added?.name || added?.id || "扩展图库"}」`);
          refreshHub?.();
          if (stage.isConnected) paint();
        } catch (e) {
          toast(e.message || "安装失败");
        } finally {
          if (submitBtn.isConnected) {
            submitBtn.disabled = false;
            submitBtn.textContent = "立即安装";
          }
        }
      },
    }, "立即安装");
    showModal("手动安装图库插件", el("div", { class: "col", style: { gap: "10px" } },
      el("div", { class: "row", style: { gap: "6px" } },
        srcIn,
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: async () => {
            try {
              const r = await api("POST", "/api/host/pick-directory", { title: "选择本地图库目录" });
              if (r?.path) srcIn.value = r.path;
            } catch (e) { toast(e.message); }
          },
        }, "选择目录")
      ),
      idIn,
      el("span", { class: "muted", style: { fontSize: "12px", lineHeight: "1.5" } },
        "支持本地图库文件夹（含 gallery.json）、本地 .json / .zip 文件或 https:// 直链安装；索引与图片仅缓存在本机。")
    ), [
      el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
      submitBtn,
    ]);
  };

  const topHost = el("div", { class: "col", style: { gap: "10px" } });
  const gridHost = el("div", { class: "col", style: { gap: "10px" } });

  const searchIn = el("input", {
    type: "search",
    class: "input pm-search-input",
    placeholder: "搜索图库插件…",
    "aria-label": "搜索图库插件",
  });
  searchIn.addEventListener("input", () => { query = searchIn.value; paint(); });

  stage.append(topHost, gridHost);

  const load = async (refresh = false, { silent = false } = {}) => {
    const m = getMirror();
    const url = `/api/galleries/market?mirror=${encodeURIComponent(m)}${refresh ? "&refresh=1" : ""}`;
    if (!silent && (refresh || !getCachedApi(url))) {
      data = null;
      paint();
    }
    try {
      data = await api("GET", url);
    } catch (e) {
      if (!silent) data = { sources: [], categories: [], packs: [], error: e.message };
    }
    if (stage.isConnected) paint();
  };
  let unsubGalMarketSWR = null;
  unsubGalMarketSWR = onEvent((msg) => {
    if (!stage.isConnected) {
      unsubGalMarketSWR?.();
      return;
    }
    if (msg?.type === "gallery_market_updated" && canSoftRefreshView()) {
      void load(false, { silent: true });
    }
  });

  const paint = () => {
    clear(topHost);
    clear(gridHost);
    if (!data) {
      gridHost.appendChild(makeSkeletonGrid(6));
      return;
    }

    const packs = data.packs || [];
    const installedPacks = packs.filter((p) => p.installed);
    const cats = data.categories || [];
    const srcChips = renderSourceChips(data.sources, busyId, async (s) => {
      busyId = "__rm__";
      paint();
      try {
        data = await api("DELETE", `/api/galleries/market/sources/${encodeURIComponent(s.id)}`);
        pulseAnchor(null, "muted");
      } catch (e) { toast(e.message || "移除失败"); }
      finally { busyId = ""; if (stage.isConnected) paint(); }
    });

    const subToggle = el("div", { class: "pm-seg-group", role: "tablist" },
      el("button", { type: "button", class: "pm-seg-btn" + (subMode === "market" ? " is-active" : ""), onClick: () => { subMode = "market"; paint(); } }, `市场 (${packs.length})`),
      el("button", { type: "button", class: "pm-seg-btn" + (subMode === "installed" ? " is-active" : ""), onClick: () => { subMode = "installed"; paint(); } }, `已安装 (${installedPacks.length})`)
    );

    const catBar = el("div", { class: "row", style: { flexWrap: "wrap", gap: "6px", alignItems: "center" } }, subToggle);
    if (subMode === "market") {
      catBar.appendChild(el("button", { type: "button", class: "btn btn-sm" + (activeCat === "" ? " btn-primary" : ""), onClick: () => { activeCat = ""; paint(); } }, "全部分类"));
      cats.forEach((c) => {
        catBar.appendChild(el("button", {
          type: "button",
          class: "btn btn-sm" + (activeCat === c.id ? " btn-primary" : ""),
          onClick: () => { activeCat = c.id; paint(); },
        }, `${c.name} (${c.count})`));
      });
    }

    topHost.appendChild(el("div", { class: "card col", style: { gap: "10px" } },
      el("div", { class: "row", style: { justifyContent: "space-between", flexWrap: "wrap", gap: "8px", alignItems: "center" } },
        srcChips,
        el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
          el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: () => openExtensionSubmitModal(ctx, { channel: "gallery" }) }, "＋ 申请收录"),
          el("button", { type: "button", class: "btn btn-sm" + (panelMode === "add-source" ? " btn-primary" : ""), onClick: () => { panelMode = panelMode === "add-source" ? "" : "add-source"; paint(); } }, "+ 添加源"),
          el("button", { type: "button", class: "btn btn-sm", onClick: openManualInstallGalleryModal }, "＋ 手动安装"),
          el("button", { type: "button", class: "btn btn-sm", onClick: () => load(true) }, "↻ 刷新")
        )
      ),
      el("div", { class: "pm-filter-bar" }, catBar, searchIn)
    ));

    if (panelMode === "add-source") {
      const urlIn = el("input", { class: "input", type: "url", placeholder: "https://.../index.json（Format 1 图库市场）", style: { flex: "1", minWidth: "240px" } });
      const nameIn = el("input", { class: "input", type: "text", placeholder: "市场名称（可选）", style: { maxWidth: "200px" } });
      topHost.appendChild(el("div", { class: "card row", style: { gap: "8px", flexWrap: "wrap", borderColor: "var(--accent)" } },
        urlIn, nameIn,
        el("button", {
          type: "button", class: "btn btn-sm btn-primary", disabled: Boolean(busyId),
          onClick: async () => {
            if (!urlIn.value.trim()) return toast("请填写 index.json 地址");
            busyId = "__add__"; paint();
            try {
              data = await api("POST", "/api/galleries/market/sources", { url: urlIn.value.trim(), name: nameIn.value.trim() });
              panelMode = ""; inkFeedback("已订阅市场源", { tone: "seal" });
            } catch (e) { toast(e.message || "添加失败"); }
            finally { busyId = ""; if (stage.isConnected) paint(); }
          },
        }, "确认订阅")
      ));
    }

    const q = query.trim().toLowerCase();

    if (subMode === "installed") {
      const list = installedPacks.filter((p) =>
        !q || `${p.id} ${p.name} ${p.nameEn || ""} ${p.description || ""} ${p.author || ""}`.toLowerCase().includes(q)
      );
      if (!list.length) {
        gridHost.appendChild(el("div", { class: "card col", style: { alignItems: "center", gap: "10px", padding: "28px 16px" } },
          el("span", { class: "muted" }, "暂无已安装的图库插件"),
          el("div", { class: "row", style: { gap: "8px" } },
            el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: () => { subMode = "market"; paint(); } }, "浏览图库市场"),
            el("button", { type: "button", class: "btn btn-sm", onClick: openManualInstallGalleryModal }, "＋ 手动安装")
          )
        ));
        return;
      }
      const listEl = el("div", { class: "pm-installed-list" });
      list.forEach((p) => {
        const isBusy = busyId === p.id;
        listEl.appendChild(el("div", { class: "pm-inst-row" },
          el("div", { class: "row", style: { gap: "11px", minWidth: 0, flex: "1", alignItems: "center" } },
            el("div", { class: "pm-logo", style: { fontSize: "18px" } }, p.multiVariant ? "🧍" : "🖼️"),
            el("div", { class: "col", style: { gap: "3px", minWidth: 0, flex: "1" } },
              el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
                el("strong", { style: { fontSize: "13.5px" } }, p.name),
                p.installedVersion || p.version ? el("span", { class: "pm-ver mono" }, `v${p.installedVersion || p.version}`) : null,
                el("span", { class: "pm-chip soft" }, `${p.itemCount || 0} 条 · ${formatBytes(p.cachedBytes)}`)
              ),
              el("span", { class: "muted", style: { fontSize: "12px" } }, p.description || p.id)
            )
          ),
          el("div", { class: "row", style: { gap: "6px", flexShrink: 0 } },
            el("button", { type: "button", class: "btn btn-sm", onClick: () => ctx.go("asset-kits", { galleryId: p.id }) }, "打开图库"),
            !p.customInstall
              ? el("button", {
                  type: "button", class: "btn btn-sm", disabled: Boolean(busyId),
                  onClick: async () => {
                    busyId = p.id; paint();
                    try {
                      data = await api("POST", "/api/galleries/market/install", { id: p.id, mirror: getMirror() });
                      inkFeedback("已更新");
                    } catch (e) { toast(e.message || "更新失败"); }
                    finally { busyId = ""; if (stage.isConnected) paint(); }
                  },
                }, isBusy ? "更新中…" : "更新")
              : null,
            p.customInstall
              ? el("button", {
                  type: "button", class: "btn btn-sm",
                  onClick: () => openExtensionSubmitModal(ctx, {
                    channel: "gallery",
                    prefill: { name: p.name, slug: p.id, repoUrl: p.sourceUrl || p.homepage || "", description: p.description || "", authorName: p.author || "", version: p.version || "" },
                  }),
                }, "申请收录")
              : null,
            el("button", {
              type: "button", class: "btn btn-sm btn-danger", disabled: Boolean(busyId),
              onClick: async () => {
                const ok = await confirmModal({
                  title: "卸载图库插件",
                  message: `确定卸载「${p.name}」并清理本地缓存（${formatBytes(p.cachedBytes)}）？`,
                  tone: "danger",
                  confirmText: "确认卸载",
                });
                if (!ok) return;
                busyId = p.id; paint();
                try {
                  data = await api("POST", `/api/galleries/market/${encodeURIComponent(p.id)}/uninstall`, { purgeCache: true });
                  pulseAnchor(null, "muted"); refreshHub?.();
                } catch (e) { toast(e.message || "卸载失败"); }
                finally { busyId = ""; if (stage.isConnected) paint(); }
              },
            }, "卸载")
          )
        ));
      });
      gridHost.appendChild(listEl);
      return;
    }

    const list = packs.filter((p) => {
      if (activeCat && !(p.categories || []).includes(activeCat)) return false;
      if (!q) return true;
      return `${p.id} ${p.name} ${p.nameEn || ""} ${p.description || ""} ${p.author || ""}`.toLowerCase().includes(q);
    });

    if (!list.length) {
      gridHost.appendChild(el("div", { class: "card muted", style: { textAlign: "center", padding: "28px 16px" } }, "暂无匹配的图库插件。"));
      return;
    }

    const grid = el("div", { class: "pm-grid" });
    list.forEach((p) => {
      const isBusy = busyId === p.id;
      const actBtn = p.installed
        ? el("button", {
            type: "button", class: "pm-act done",
            onClick: () => ctx.go("asset-kits", { galleryId: p.id }),
          }, "打开图库")
        : el("button", {
            type: "button", class: "pm-act " + (isBusy ? "busy" : "get"), disabled: Boolean(busyId),
            onClick: async () => {
              busyId = p.id; paint();
              try {
                data = await api("POST", "/api/galleries/market/install", { id: p.id, mirror: getMirror() });
                inkFeedback("已安装", { tone: "seal" });
                refreshHub?.();
              } catch (e) { toast(e.message || "安装失败"); }
              finally { busyId = ""; if (stage.isConnected) paint(); }
            },
          }, isBusy ? "安装中" : "安装");

      const footerBtns = p.installed
        ? el("div", { class: "row", style: { gap: "6px" } },
            !p.customInstall
              ? el("button", {
                  type: "button", class: "btn btn-sm", disabled: Boolean(busyId),
                  onClick: async () => {
                    busyId = p.id; paint();
                    try {
                      data = await api("POST", "/api/galleries/market/install", { id: p.id, mirror: getMirror() });
                      inkFeedback("已更新");
                    } catch (e) { toast(e.message || "更新失败"); }
                    finally { busyId = ""; if (stage.isConnected) paint(); }
                  },
                }, "更新")
              : null,
            el("button", {
              type: "button", class: "btn btn-sm btn-danger", disabled: Boolean(busyId),
              onClick: async () => {
                const ok = await confirmModal({
                  title: "卸载图库插件",
                  message: `确定卸载「${p.name}」并清理本地缓存（${formatBytes(p.cachedBytes)}）？`,
                  tone: "danger",
                  confirmText: "确认卸载",
                });
                if (!ok) return;
                busyId = p.id; paint();
                try {
                  data = await api("POST", `/api/galleries/market/${encodeURIComponent(p.id)}/uninstall`, { purgeCache: true });
                  pulseAnchor(null, "muted"); refreshHub?.();
                } catch (e) { toast(e.message || "卸载失败"); }
                finally { busyId = ""; if (stage.isConnected) paint(); }
              },
            }, "卸载")
          )
        : (p.homepage
            ? el("a", { href: p.homepage, class: "muted", style: { fontSize: "11.5px" }, onClick: (e) => { e.preventDefault(); openURL(p.homepage); } }, "主页 ↗")
            : null);

      grid.appendChild(el("article", { class: "pm-card" },
        el("div", { class: "pm-card-top" },
          el("div", { class: "pm-logo", style: { fontSize: "18px" } }, p.multiVariant ? "🧍" : "🖼️"),
          el("div", { class: "pm-card-who" },
            el("div", { class: "pm-card-name" }, el("strong", null, p.name)),
            el("div", { class: "pm-card-by" },
              p.badge ? el("span", { class: "pm-verified-tag" }, p.badge) : null,
              el("span", { class: "pm-author-text" }, `${p.author || p.id}${p.license ? " · " + p.license : ""}`)
            )
          ),
          actBtn
        ),
        el("p", { class: "pm-card-desc", title: p.description || "" }, p.description || p.id),
        el("div", { class: "pm-card-meta", style: { justifyContent: "space-between" } },
          el("div", { class: "row", style: { gap: "5px", flexWrap: "wrap" } },
            p.version ? el("span", { class: "pm-ver mono" }, `v${p.version}`) : null,
            el("span", { class: "pm-chip soft" }, p.sourceType === "zip" ? "离线 ZIP" : "标准 JSON"),
            p.installed ? el("span", { class: "pm-chip" }, `${p.itemCount || 0} 条 · ${formatBytes(p.cachedBytes)}`) : null
          ),
          footerBtns
        )
      ));
    });
    gridHost.appendChild(grid);
  };

  load(false);
}

// =========================================================================
// 2. Skills Channel (Skills：页内独立管理 市场 / 已安装)
// =========================================================================

export function renderSkillsHubTab(stage, root, ctx, initialInstalledSkills, helpers) {
  const { getMirror, makeSkeletonGrid, refreshHub } = helpers;
  let subMode = "market"; // "market" | "installed"
  let marketData = null;
  let installedSkills = Array.isArray(initialInstalledSkills) ? initialInstalledSkills : [];
  let activeCat = "";
  let query = "";
  let busyId = "";
  const expandedSuites = new Set(); // suiteId -> expanded inline drawer in Installed view
  const suiteSubQueries = new Map(); // suiteId -> mini search query inside suite drawer
  let cachedModels = null;

  const ensureModels = async () => {
    if (cachedModels) return cachedModels;
    try { cachedModels = await api("GET", "/api/models"); } catch { cachedModels = {}; }
    return cachedModels;
  };

  const topHost = el("div", { class: "col", style: { gap: "10px" } });
  const bodyHost = el("div", { class: "col", style: { gap: "10px" } });

  const searchIn = el("input", {
    type: "search",
    class: "input pm-search-input",
    placeholder: "搜索 Skill…",
    "aria-label": "搜索 Skill",
  });
  searchIn.addEventListener("input", () => { query = searchIn.value; paint(); });

  stage.append(topHost, bodyHost);

  const loadMarket = async (refresh = false, { silent = false } = {}) => {
    const m = getMirror();
    const url = `/api/skills/market?mirror=${encodeURIComponent(m)}${refresh ? "&refresh=1" : ""}`;
    if (!silent && (refresh || !getCachedApi(url))) {
      marketData = null;
      paint();
    }
    try {
      const [mkt, inst] = await Promise.all([
        api("GET", url),
        api("GET", "/api/skills").catch(() => ({ items: installedSkills })),
      ]);
      marketData = mkt;
      if (Array.isArray(inst?.items)) installedSkills = inst.items;
    } catch (e) {
      if (!silent) marketData = { sources: [], categories: [], skills: [], error: e.message };
    }
    if (stage.isConnected) paint();
  };
  let unsubSkillMarketSWR = null;
  unsubSkillMarketSWR = onEvent((msg) => {
    if (!stage.isConnected) {
      unsubSkillMarketSWR?.();
      return;
    }
    if (msg?.type === "skill_market_updated" && canSoftRefreshView()) {
      void loadMarket(false, { silent: true });
    }
  });

  const openAddSkillSourceModal = () => {
    const urlIn = el("input", { class: "input", type: "url", placeholder: "https://.../index.json（Format 1 Skill 市场）" });
    const nameIn = el("input", { class: "input", type: "text", placeholder: "市场名称（可选）" });
    showModal("添加 Skill 市场源", el("div", { class: "col", style: { gap: "8px" } }, urlIn, nameIn), [
      el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
      el("button", {
        type: "button", class: "btn btn-primary",
        onClick: async () => {
          if (!urlIn.value.trim()) return toast("请填写市场源地址");
          try {
            marketData = await api("POST", "/api/skills/market/sources", { url: urlIn.value.trim(), name: nameIn.value.trim() });
            closeModal(); inkFeedback("已订阅市场源", { tone: "seal" }); paint();
          } catch (e) { toast(e.message || "添加失败"); }
        },
      }, "添加"),
    ]);
  };

  const openSmartInstallSkillModal = async () => {
    const modRes = await ensureModels();
    let stageMode = "input"; // input | preview
    let selectedFile = null;
    let sourceText = "";
    let useAI = true;
    let textModelRef = "";
    let analyzing = false;
    let committing = false;
    let plan = null;
    let flattenMode = false;

    const modalBody = el("div", { class: "col", style: { gap: "12px" } });
    const modalFoot = el("div", { class: "row", style: { justifyContent: "flex-end", gap: "8px", width: "100%" } });

    const openPreviewEditItemModal = (it) => {
      const ed = el("textarea", { class: "textarea mono", rows: "14", style: { fontSize: "12px", lineHeight: "1.55" } });
      ed.value = it.content || "";
      let stDlg = null;
      stDlg = showStackedModal(`预览与微调 · ${it.name || it.id}`, el("div", { class: "col", style: { gap: "8px" } },
        el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
          el("span", { class: "badge badge-accent mono" }, `/${it.id}`),
          it.originKind === "ai-converted" ? el("span", { class: "badge" }, "✨ AI 从仓库文档提炼") : null,
          it.relDir ? el("span", { class: "muted mono", style: { fontSize: "11.5px" } }, it.relDir) : null
        ),
        ed
      ), [
        el("button", { type: "button", class: "btn", onClick: () => stDlg?._closeSelf?.() }, "取消"),
        el("button", {
          type: "button",
          class: "btn btn-primary",
          onClick: () => {
            it.content = ed.value;
            stDlg?._closeSelf?.();
            toast("已更新安装前预览内容");
          },
        }, "保存修改"),
      ]);
    };

    const runAnalyze = async () => {
      if (analyzing) return;
      if (!selectedFile && !sourceText.trim()) {
        return toast("请粘贴仓库链接/命令，或选择本地目录 / .zip 文件");
      }
      analyzing = true;
      renderModal();
      try {
        let res;
        if (selectedFile) {
          const fd = new FormData();
          fd.append("file", selectedFile);
          fd.append("modelRef", textModelRef);
          fd.append("useAi", useAI ? "1" : "0");
          res = await api("POST", "/api/skills/smart-analyze", fd);
        } else {
          res = await api("POST", "/api/skills/smart-analyze", {
            source: sourceText.trim(),
            modelRef: textModelRef,
            useAi: useAI,
          });
        }
        if (res?.mode === "installed_single") {
          closeModal();
          if (Array.isArray(res.items)) installedSkills = res.items;
          inkFeedback(`已安装 Skill「${res.skill?.name || res.skill?.id}」`, { tone: "seal" });
          subMode = "installed";
          await loadMarket(false);
          refreshHub?.();
          return;
        }
        plan = res;
        flattenMode = false;
        stageMode = "preview";
      } catch (e) {
        toast(e?.message || "扫描识别失败");
      } finally {
        analyzing = false;
        if (modalBody.isConnected) renderModal();
      }
    };

    const runCommit = async () => {
      if (committing || !plan) return;
      const items = Array.isArray(plan.items) ? plan.items : [];
      const chosenCnt = items.filter((x) => x.selected).length;
      if (!chosenCnt) return toast("请至少勾选 1 个 Skill");
      committing = true;
      renderModal();
      try {
        const res = await api("POST", "/api/skills/smart-commit", {
          planId: plan.planId || "",
          flatten: flattenMode,
          items,
        });
        const okN = (res?.installed || []).length;
        const failN = (res?.failed || []).length;
        if (Array.isArray(res?.items)) installedSkills = res.items;
        closeModal();
        if (failN > 0) {
          toast(`已安装 ${okN} 个 Skill（${failN} 个失败）`);
        } else {
          inkFeedback(flattenMode ? `已安装 ${okN} 个 Skill` : `已智能安装并归组 ${okN} 个 Skill`, { tone: "seal" });
        }
        subMode = "installed";
        await loadMarket(false);
        refreshHub?.();
      } catch (e) {
        toast(e?.message || "安装失败");
      } finally {
        committing = false;
        if (modalBody.isConnected) renderModal();
      }
    };

    const renderModal = () => {
      clear(modalBody);
      clear(modalFoot);

      if (stageMode === "input") {
        const srcIn = el("input", {
          class: "input",
          style: { flex: "1" },
          value: sourceText,
          placeholder: "粘贴 GitHub/AtomGit 仓库链接、owner/repo、npx skills add … 或本地路径",
          disabled: analyzing,
          onInput: () => { sourceText = srcIn.value; selectedFile = null; },
          onKeydown: (e) => { if (e.key === "Enter") { e.preventDefault(); void runAnalyze(); } },
        });
        const fileIn = el("input", {
          type: "file",
          accept: ".zip,.md",
          hidden: true,
          onChange: () => {
            const f = fileIn.files?.[0];
            if (f) {
              selectedFile = f;
              sourceText = f.name;
              renderModal();
            }
          },
        });
        const aiChk = el("input", {
          type: "checkbox",
          checked: useAI,
          disabled: analyzing,
          onChange: () => { useAI = aiChk.checked; },
        });
        const modelPicker = createTextModelPicker(modRes, textModelRef, "text", (v) => { textModelRef = v || ""; }, { allowEmpty: true, emptyLabel: "跟随默认文字模型" });

        modalBody.append(
          el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
            srcIn,
            fileIn,
            el("button", {
              type: "button",
              class: "btn btn-sm",
              disabled: analyzing,
              onClick: async () => {
                try {
                  const r = await api("POST", "/api/host/pick-directory", {});
                  if (r?.path) { sourceText = r.path; selectedFile = null; renderModal(); }
                } catch (e) { toast(e.message); }
              },
            }, "📁 选目录"),
            el("button", {
              type: "button",
              class: "btn btn-sm",
              disabled: analyzing,
              onClick: () => fileIn.click(),
            }, "📦 选压缩包/.md")
          ),
          el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px", flexWrap: "wrap" } },
            el("label", { class: "row", style: { gap: "6px", fontSize: "12.5px", cursor: "pointer" } },
              aiChk,
              "AI 辅助整理多 Skill 套件与提炼非规范仓库"
            ),
            modelPicker.el
          ),
          el("div", { class: "sk-smart-hint muted" },
            "• 单个规范 SKILL.md 链接/目录会直接 1 秒安装完成；",
            el("br"),
            "• 多 Skill 单仓（如 skills/*、.agents/skills/*）会自动扫描全树并折叠归组；",
            el("br"),
            "• 没有 SKILL.md 的普通提示词/文档仓库会自动由 AI 提炼为规范 Skill 并供你预览确认。"
          )
        );

        modalFoot.append(
          el("button", { type: "button", class: "btn", disabled: analyzing, onClick: closeModal }, "取消"),
          el("button", {
            type: "button",
            class: "btn btn-primary",
            disabled: analyzing,
            onClick: runAnalyze,
          }, analyzing ? "正在全树扫描与识别…" : "✨ 识别并安装")
        );
        return;
      }

      const items = Array.isArray(plan?.items) ? plan.items : [];
      const selectedCnt = items.filter((x) => x.selected).length;
      const suites = Array.isArray(plan?.suites) ? plan.suites : [];

      const banner = el("div", { class: "sk-smart-banner" + (plan?.aiConverted ? " is-ai" : "") },
        el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", alignItems: "center" } },
          el("strong", null, plan?.aiConverted ? `✨ 非规范仓库 · AI 已提炼出 ${items.length} 个 Skill` : `📦 共扫描到 ${items.length} 个 Skill`),
          suites.length ? el("span", { class: "badge badge-accent" }, `${suites.length} 个套件`) : null,
          plan?.aiUsed ? el("span", { class: "badge badge-ok" }, "AI 已归类") : el("span", { class: "badge" }, "规则识别")
        ),
        plan?.aiNote ? el("div", { class: "muted", style: { fontSize: "12px" } }, plan.aiNote) : null
      );

      const modeRow = items.length > 1
        ? el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px", flexWrap: "wrap" } },
            el("div", { class: "pm-seg-group" },
              el("button", {
                type: "button",
                class: "pm-seg-btn" + (!flattenMode ? " is-active" : ""),
                onClick: () => { flattenMode = false; renderModal(); },
              }, "📦 套件折叠收纳（推荐）"),
              el("button", {
                type: "button",
                class: "pm-seg-btn" + (flattenMode ? " is-active" : ""),
                onClick: () => { flattenMode = true; renderModal(); },
              }, "全部独立平铺")
            ),
            el("div", { class: "row", style: { gap: "6px" } },
              el("button", { type: "button", class: "btn btn-sm", onClick: () => { items.forEach((x) => { x.selected = true; }); renderModal(); } }, "全选"),
              el("button", { type: "button", class: "btn btn-sm", onClick: () => { items.forEach((x) => { x.selected = false; }); renderModal(); } }, "全不选")
            )
          )
        : null;

      const listBox = el("div", { class: "sk-smart-preview-list" });
      items.forEach((it) => {
        const isSub = !flattenMode && it.role === "sub";
        const isEntry = !flattenMode && it.role === "entry";
        const chk = el("input", {
          type: "checkbox",
          checked: Boolean(it.selected),
          disabled: committing,
          onChange: () => { it.selected = chk.checked; renderModal(); },
        });
        listBox.appendChild(el("div", { class: "sk-smart-preview-row" + (isSub ? " is-sub" : "") + (isEntry ? " is-entry" : "") },
          chk,
          el("div", { class: "col", style: { gap: "2px", flex: "1", minWidth: "0" } },
            el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", alignItems: "center" } },
              isEntry ? el("span", { class: "badge badge-accent" }, "🎯 总入口") : null,
              isSub ? el("span", { class: "badge" }, `子技能 · ${it.suiteName || it.suiteId || "套件"}`) : null,
              el("strong", { style: { fontSize: "13px" } }, it.name || it.id),
              el("span", { class: "muted mono", style: { fontSize: "11px" } }, `/${it.id}`)
            ),
            el("span", { class: "muted", style: { fontSize: "12px", lineHeight: "1.4" } }, it.description || it.relDir || "暂无简介")
          ),
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => openPreviewEditItemModal(it),
          }, plan?.aiConverted ? "预览/微调" : "预览")
        ));
      });

      modalBody.append(banner, modeRow, listBox);
      modalFoot.append(
        el("button", {
          type: "button",
          class: "btn",
          style: { marginRight: "auto" },
          disabled: committing,
          onClick: () => { stageMode = "input"; renderModal(); },
        }, "← 换个来源"),
        el("button", { type: "button", class: "btn", disabled: committing, onClick: closeModal }, "取消"),
        el("button", {
          type: "button",
          class: "btn btn-primary",
          disabled: committing || selectedCnt === 0,
          onClick: runCommit,
        }, committing ? "正在落盘安装…" : `一键安装 (${selectedCnt} 个)`)
      );
    };

    renderModal();
    showModal("✨ 智能安装 Skill", modalBody, [modalFoot], { wide: true });
  };

  const openOrganizeSkillsModal = async () => {
    const modRes = await ensureModels();
    let loading = true;
    let applying = false;
    let textModelRef = "";
    let preview = null;
    const enabledGroupIds = new Set();

    const bodyEl = el("div", { class: "col", style: { gap: "10px" } });
    const footEl = el("div", { class: "row", style: { justifyContent: "space-between", gap: "8px", width: "100%", flexWrap: "wrap" } });

    const fetchPreview = async () => {
      loading = true;
      renderOrg();
      try {
        preview = await api("POST", "/api/skills/organize/preview", { modelRef: textModelRef, useAi: true });
        enabledGroupIds.clear();
        (preview?.groups || []).forEach((g) => enabledGroupIds.add(g.suiteId));
      } catch (e) {
        preview = { groups: [], aiNote: e?.message || "分析失败" };
      } finally {
        loading = false;
        if (bodyEl.isConnected) renderOrg();
      }
    };

    const applyGroups = async (resetAll = false) => {
      if (applying) return;
      applying = true;
      renderOrg();
      try {
        const chosenGroups = resetAll
          ? []
          : (preview?.groups || []).filter((g) => enabledGroupIds.has(g.suiteId));
        const res = await api("POST", "/api/skills/organize/apply", { resetAll, groups: chosenGroups });
        if (Array.isArray(res?.items)) installedSkills = res.items;
        closeModal();
        toast(resetAll ? "已还原为全部平铺展示" : `✓ 已整理归组 ${chosenGroups.length} 个 Skill 套件（原 SKILL.md 正文未改动）`);
        subMode = "installed";
        paint();
        refreshHub?.();
      } catch (e) {
        toast(e?.message || "应用整理失败");
      } finally {
        applying = false;
        if (bodyEl.isConnected) renderOrg();
      }
    };

    const renderOrg = () => {
      clear(bodyEl);
      clear(footEl);
      const mp = createTextModelPicker(modRes, textModelRef, "text", (v) => { textModelRef = v || ""; }, { allowEmpty: true, emptyLabel: "跟随默认文字模型" });

      bodyEl.appendChild(el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px", flexWrap: "wrap" } },
        el("span", { class: "muted", style: { fontSize: "12.5px" } }, "只更新分组折叠标签，不修改任何 SKILL.md 原文，随时可还原平铺。"),
        el("div", { class: "row", style: { gap: "6px", alignItems: "center" } },
          mp.el,
          el("button", { type: "button", class: "btn btn-sm", disabled: loading || applying, onClick: fetchPreview }, "↻ 重新分析")
        )
      ));

      if (loading) {
        bodyEl.appendChild(el("div", { class: "sk-discover-empty muted" }, "正在分析已安装 Skill 之间的入口与子技能关系…"));
      } else {
        const groups = preview?.groups || [];
        if (preview?.aiNote) {
          bodyEl.appendChild(el("div", { class: "sk-smart-banner" }, preview.aiNote));
        }
        if (!groups.length) {
          bodyEl.appendChild(el("div", { class: "sk-discover-empty muted" }, "当前已安装的 Skill 彼此独立，暂无需要折叠合并的套件。"));
        } else {
          const list = el("div", { class: "sk-smart-preview-list" });
          groups.forEach((g) => {
            const checked = enabledGroupIds.has(g.suiteId);
            const chk = el("input", {
              type: "checkbox",
              checked,
              disabled: applying,
              onChange: () => {
                if (chk.checked) enabledGroupIds.add(g.suiteId);
                else enabledGroupIds.delete(g.suiteId);
                renderOrg();
              },
            });
            const cnt = (g.subIds || []).length + (g.entryId ? 1 : 0);
            list.appendChild(el("label", { class: "sk-smart-preview-row is-entry", style: { cursor: "pointer" } },
              chk,
              el("div", { class: "col", style: { gap: "3px", flex: "1", minWidth: "0" } },
                el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", alignItems: "center" } },
                  el("strong", null, g.suiteKind === "router" ? `🎯 ${g.suiteName}` : `📦 ${g.suiteName}`),
                  el("span", { class: "badge badge-accent" }, g.suiteKind === "router" ? `1 主入口 + ${(g.subIds || []).length} 子技能` : `${cnt} 个平行技能`)
                ),
                g.reason ? el("span", { class: "muted", style: { fontSize: "12px" } }, g.reason) : null,
                el("span", { class: "muted mono", style: { fontSize: "11px" } },
                  [g.entryId ? `入口: /${g.entryId}` : "", (g.subIds || []).length ? `子项: ${(g.subIds || []).slice(0, 6).join(", ")}${(g.subIds || []).length > 6 ? "…" : ""}` : ""].filter(Boolean).join(" · ")
                )
              )
            ));
          });
          bodyEl.appendChild(list);
        }
      }

      const hasAnyGrouped = installedSkills.some((sk) => sk.suiteId);
      footEl.append(
        hasAnyGrouped
          ? el("button", { type: "button", class: "btn", disabled: loading || applying, onClick: () => applyGroups(true) }, "还原全部平铺")
          : el("span"),
        el("div", { class: "row", style: { gap: "8px" } },
          el("button", { type: "button", class: "btn", disabled: applying, onClick: closeModal }, "取消"),
          el("button", {
            type: "button",
            class: "btn btn-primary",
            disabled: loading || applying || enabledGroupIds.size === 0,
            onClick: () => applyGroups(false),
          }, applying ? "正在应用…" : `应用整理 (${enabledGroupIds.size} 个套件)`)
        )
      );
    };

    renderOrg();
    showModal("✨ AI 一键整理已安装 Skill", bodyEl, [footEl], { wide: true });
    void fetchPreview();
  };

  const openSkillDetailModal = (sk) => {
    const editor = el("textarea", { class: "textarea mono", rows: "14", style: { fontSize: "12px", lineHeight: "1.55" } });
    editor.value = sk.content || "";
    showModal(`Skill 详情 · ${sk.name || sk.id}`, el("div", { class: "col", style: { gap: "10px" } },
      el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
        el("span", { class: "badge badge-accent" }, `/${sk.id}`),
        el("span", { class: "badge" }, formatSkillSourceLabel(sk)),
        sk.version ? el("span", { class: "badge" }, `v${sk.version}`) : null
      ),
      editor
    ), [
      el("button", { type: "button", class: "btn", onClick: closeModal }, "关闭"),
      el("button", {
        type: "button", class: "btn btn-primary",
        onClick: async () => {
          try {
            await api("PATCH", `/api/skills/${encodeURIComponent(sk.id)}`, { content: editor.value });
            closeModal(); inkFeedback("已保存 Skill", { tone: "seal" }); await loadMarket(false);
          } catch (e) { toast(e.message); }
        },
      }, "保存修改"),
    ]);
  };

  const paint = () => {
    clear(topHost);
    clear(bodyHost);

    const subToggle = el("div", { class: "pm-seg-group", role: "tablist" },
      el("button", { type: "button", class: "pm-seg-btn" + (subMode === "market" ? " is-active" : ""), onClick: () => { subMode = "market"; paint(); } }, `市场 (${(marketData?.skills || []).length})`),
      el("button", { type: "button", class: "pm-seg-btn" + (subMode === "installed" ? " is-active" : ""), onClick: () => { subMode = "installed"; paint(); } }, `已安装 (${installedSkills.length})`)
    );

    const srcChips = marketData
      ? renderSourceChips(marketData.sources, busyId, async (s) => {
          busyId = "__rm__"; paint();
          try {
            marketData = await api("DELETE", `/api/skills/market/sources/${encodeURIComponent(s.id)}`);
            pulseAnchor(null, "muted");
          } catch (e) { toast(e.message || "移除失败"); }
          finally { busyId = ""; if (stage.isConnected) paint(); }
        })
      : el("div", { class: "row" });

    const catBar = el("div", { class: "row", style: { flexWrap: "wrap", gap: "6px", alignItems: "center" } }, subToggle);
    if (subMode === "market" && marketData) {
      catBar.appendChild(el("button", { type: "button", class: "btn btn-sm" + (activeCat === "" ? " btn-primary" : ""), onClick: () => { activeCat = ""; paint(); } }, "全部分类"));
      (marketData.categories || []).forEach((c) => {
        catBar.appendChild(el("button", {
          type: "button",
          class: "btn btn-sm" + (activeCat === c.id ? " btn-primary" : ""),
          onClick: () => { activeCat = c.id; paint(); },
        }, `${c.name} (${c.count})`));
      });
    }

    topHost.appendChild(el("div", { class: "card col", style: { gap: "10px" } },
      el("div", { class: "row", style: { justifyContent: "space-between", flexWrap: "wrap", gap: "8px", alignItems: "center" } },
        srcChips,
        el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
          el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: openSmartInstallSkillModal }, "✨ 智能安装"),
          installedSkills.filter((sk) => !sk.builtin).length >= 2
            ? el("button", { type: "button", class: "btn btn-sm", onClick: openOrganizeSkillsModal }, "🗂 AI 整理")
            : null,
          el("button", { type: "button", class: "btn btn-sm", onClick: () => openHarnessSkillImportModal({ onImported: () => { loadMarket(false); refreshHub?.(); } }) }, "📥 本机导入"),
          el("button", { type: "button", class: "btn btn-sm", onClick: openAddSkillSourceModal }, "+ 添加源"),
          el("button", { type: "button", class: "btn btn-sm", onClick: () => openExtensionSubmitModal(ctx, { channel: "skill" }) }, "＋ 申请收录"),
          el("button", { type: "button", class: "btn btn-sm", onClick: () => loadMarket(true) }, "↻ 刷新")
        )
      ),
      el("div", { class: "pm-filter-bar" }, catBar, searchIn)
    ));

    const q = query.trim().toLowerCase();

    if (subMode === "market") {
      if (!marketData) {
        bodyHost.appendChild(makeSkeletonGrid(6));
        return;
      }
      const list = (marketData.skills || []).filter((sk) => {
        if (activeCat && !(sk.categories || []).includes(activeCat)) return false;
        if (!q) return true;
        return `${sk.id} ${sk.name} ${sk.nameEn || ""} ${sk.description || ""} ${(sk.tags || []).join(" ")}`.toLowerCase().includes(q);
      });
      if (!list.length) {
        bodyHost.appendChild(el("div", { class: "card muted", style: { textAlign: "center", padding: "28px 16px" } }, "暂无匹配的 Skill。"));
        return;
      }
      const grid = el("div", { class: "pm-grid" });
      list.forEach((sk) => {
        const isBusy = busyId === sk.id;
        const instObj = installedSkills.find((x) => x.id === sk.id);
        const actBtn = sk.installed && !sk.hasUpdate
          ? el("button", {
              type: "button", class: "pm-act done",
              onClick: () => { if (instObj) openSkillDetailModal(instObj); else { subMode = "installed"; paint(); } },
            }, "已安装")
          : el("button", {
              type: "button", class: "pm-act " + (isBusy ? "busy" : (sk.hasUpdate ? "pm-up" : "get")),
              disabled: Boolean(busyId),
              onClick: async () => {
                busyId = sk.id; paint();
                try {
                  const res = await api("POST", "/api/skills/market/install", { id: sk.id, mirror: getMirror() });
                  marketData = res;
                  const refreshed = await api("GET", "/api/skills").catch(() => null);
                  if (Array.isArray(refreshed?.items)) installedSkills = refreshed.items;
                  toast(`已安装 Skill「${sk.name}」`);
                  refreshHub?.();
                } catch (e) { toast(e.message || "安装失败"); }
                finally { busyId = ""; if (stage.isConnected) paint(); }
              },
            }, isBusy ? "安装中" : (sk.hasUpdate ? "更新" : "安装"));

        grid.appendChild(el("article", { class: "pm-card" },
          el("div", { class: "pm-card-top" },
            el("div", { class: "pm-logo", style: { fontSize: "18px" } }, "⚡"),
            el("div", { class: "pm-card-who" },
              el("div", { class: "pm-card-name" }, el("strong", null, sk.name)),
              el("div", { class: "pm-card-by" },
                el("span", { class: "mono" }, `/${sk.id}`),
                sk.badge ? el("span", { class: "pm-verified-tag" }, sk.badge) : null
              )
            ),
            actBtn
          ),
          el("p", { class: "pm-card-desc", title: sk.description || "" }, sk.description || sk.id),
          el("div", { class: "pm-card-meta" },
            sk.version ? el("span", { class: "pm-ver mono" }, `v${sk.version}`) : null,
            sk.license ? el("span", { class: "pm-chip soft" }, sk.license) : null,
            pricingBadge(sk.pricing),
            ...(sk.tags || []).slice(0, 2).map((t) => el("span", { class: "pm-chip" }, t))
          )
        ));
      });
      bodyHost.appendChild(grid);
      return;
    }

    // Installed Skills view
    // Installed Skills view (collapsible suite hierarchy + on-demand sub-skills drawer #847)
    const matchesInstalled = (sk) =>
      !q || `${sk.name || ""} ${sk.id || ""} ${sk.description || ""} ${sk.source || ""} ${sk.suiteName || ""}`.toLowerCase().includes(q);

    const grouped = groupSkillsForDisplay(installedSkills);
    const visibleUnits = grouped.filter((unit) => {
      if (!q) return true;
      if (unit.kind === "standalone") return matchesInstalled(unit.skill);
      if (unit.kind === "suite_router") {
        return matchesInstalled(unit.entry) || unit.suiteName.toLowerCase().includes(q) || unit.children.some(matchesInstalled);
      }
      if (unit.kind === "suite_collection") {
        return unit.suiteName.toLowerCase().includes(q) || unit.children.some(matchesInstalled);
      }
      return false;
    });

    if (!visibleUnits.length) {
      bodyHost.appendChild(el("div", { class: "card col", style: { alignItems: "center", gap: "10px", padding: "28px 16px" } },
        el("span", { class: "muted" }, q ? "没有匹配的已安装 Skill" : "暂无已安装的 Skill"),
        !q
          ? el("div", { class: "row", style: { gap: "8px" } },
              el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: openSmartInstallSkillModal }, "✨ 智能安装 Skill"),
              el("button", { type: "button", class: "btn btn-sm", onClick: () => { subMode = "market"; paint(); } }, "浏览 Skill 市场")
            )
          : null
      ));
      return;
    }

    const renderSubDrawer = (suiteId, suiteName, children) => {
      const subQ = (suiteSubQueries.get(suiteId) || "").trim().toLowerCase();
      const filteredSubs = children.filter((ch) => {
        if (q && !matchesInstalled(ch) && !suiteName.toLowerCase().includes(q)) return false;
        if (subQ && !`${ch.name || ""} ${ch.id || ""} ${ch.description || ""}`.toLowerCase().includes(subQ)) return false;
        return true;
      });
      const miniSearch = children.length > 6
        ? el("input", {
            type: "search",
            class: "input",
            style: { maxWidth: "220px", padding: "4px 8px", fontSize: "12px" },
            placeholder: `在 ${children.length} 个子技能中筛选…`,
            value: suiteSubQueries.get(suiteId) || "",
            onInput: (e) => { suiteSubQueries.set(suiteId, e.currentTarget.value); paint(); },
          })
        : null;

      return el("div", { class: "sk-suite-drawer" },
        el("div", { class: "sk-suite-drawer-head" },
          el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } },
            el("strong", { style: { fontSize: "13px" } }, `${suiteName} · 子技能 (${filteredSubs.length}/${children.length})`),
            miniSearch
          ),
          el("div", { class: "row", style: { gap: "6px" } },
            el("button", {
              type: "button",
              class: "btn btn-sm btn-danger",
              onClick: async () => {
                const ok = await confirmModal({
                  title: "删除整个 Skill 套件",
                  message: `确定卸载「${suiteName}」及其全部子技能吗？`,
                  tone: "danger",
                  confirmText: "整套删除",
                });
                if (!ok) return;
                try {
                  const res = await api("DELETE", `/api/skills/suites/${encodeURIComponent(suiteId)}`);
                  if (Array.isArray(res?.items)) installedSkills = res.items;
                  expandedSuites.delete(suiteId);
                  pulseAnchor(null, "muted");
                  toast(`已删除套件「${suiteName}」`);
                  paint();
                  refreshHub?.();
                } catch (e) { toast(e.message || "删除失败"); }
              },
            }, "整套删除"),
            el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: () => { expandedSuites.delete(suiteId); paint(); },
            }, "收起 ▴")
          )
        ),
        el("div", { class: "sk-suite-sublist" },
          ...filteredSubs.map((ch) => {
            const subChk = el("input", {
              type: "checkbox",
              checked: ch.enabled !== false,
              title: "单独启用或停用此子技能",
              onChange: async () => {
                try {
                  await api("PATCH", `/api/skills/${encodeURIComponent(ch.id)}`, { enabled: subChk.checked });
                  ch.enabled = subChk.checked;
                  pulseAnchor();
                } catch (e) { subChk.checked = !subChk.checked; toast(e.message); }
              },
            });
            return el("div", { class: "sk-suite-subrow" },
              subChk,
              el("div", { class: "col", style: { gap: "2px", flex: "1", minWidth: "0" } },
                el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", alignItems: "center" } },
                  el("strong", { style: { fontSize: "12.5px" } }, ch.name || ch.id),
                  el("span", { class: "muted mono", style: { fontSize: "11px" } }, `/${ch.id}`),
                  ch.pinnedTop ? el("span", { class: "pm-chip soft" }, "📌 外层显示") : null
                ),
                el("span", { class: "muted", style: { fontSize: "11.5px", lineHeight: "1.4" } }, ch.description || "暂无简介")
              ),
              el("div", { class: "row", style: { gap: "5px", flexShrink: 0 } },
                el("button", {
                  type: "button",
                  class: "btn btn-sm",
                  title: ch.pinnedTop ? "取消外层显示，仅在套件内展示" : "置顶到外层列表方便直接查看与选用",
                  onClick: async () => {
                    const nextPin = !ch.pinnedTop;
                    try {
                      await api("PATCH", `/api/skills/${encodeURIComponent(ch.id)}`, { pinnedTop: nextPin });
                      ch.pinnedTop = nextPin;
                      toast(nextPin ? `已将「${ch.name}」置顶到外层` : "已收回套件内折叠");
                      paint();
                    } catch (e) { toast(e.message); }
                  },
                }, ch.pinnedTop ? "收回" : "📌 置顶"),
                el("button", { type: "button", class: "btn btn-sm", onClick: () => openSkillDetailModal(ch) }, "查看"),
                el("button", {
                  type: "button",
                  class: "btn btn-sm btn-danger",
                  onClick: async () => {
                    try {
                      await api("DELETE", `/api/skills/${encodeURIComponent(ch.id)}`);
                      pulseAnchor(null, "muted");
                      await loadMarket(false);
                      refreshHub?.();
                    } catch (e) { toast(e.message); }
                  },
                }, "删除")
              )
            );
          })
        )
      );
    };

    const grid = el("div", { class: "pm-grid" });
    visibleUnits.forEach((unit) => {
      if (unit.kind === "standalone") {
        const sk = unit.skill;
        const srcLabel = formatSkillSourceLabel(sk);
        const chkId = `hub-skill-en-${sk.id}`;
        const chk = el("input", { id: chkId, type: "checkbox", checked: sk.enabled !== false });
        chk.addEventListener("change", async () => {
          try {
            await api("PATCH", `/api/skills/${encodeURIComponent(sk.id)}`, { enabled: chk.checked });
            sk.enabled = chk.checked;
            pulseAnchor();
          } catch (e) { chk.checked = !chk.checked; toast(e.message); }
        });

        grid.appendChild(el("article", { class: "pm-card" },
          el("div", { class: "pm-card-top" },
            el("div", { class: "pm-logo", style: { fontSize: "18px" } }, "⚡"),
            el("div", { class: "pm-card-who" },
              el("div", { class: "pm-card-name" }, el("strong", null, sk.name || sk.id)),
              el("div", { class: "pm-card-by" },
                el("span", { class: "mono" }, `/${sk.id}`),
                unit.pinnedFromSuite ? el("span", { class: "pm-chip soft" }, `📌 ${unit.pinnedFromSuite}`) : null,
                srcLabel ? el("span", { class: "pm-chip soft" }, srcLabel) : null
              )
            ),
            el("label", { for: chkId, class: "pm-toggle-inline" }, chk, "启用")
          ),
          el("p", { class: "pm-card-desc" }, sk.description || "暂无简介"),
          el("div", { class: "pm-card-meta", style: { justifyContent: "space-between" } },
            el("div", { class: "row", style: { gap: "6px" } },
              sk.version ? el("span", { class: "pm-ver mono" }, `v${sk.version}`) : null
            ),
            el("div", { class: "row", style: { gap: "6px" } },
              unit.pinnedFromSuite
                ? el("button", {
                    type: "button", class: "btn btn-sm",
                    onClick: async () => {
                      await api("PATCH", `/api/skills/${encodeURIComponent(sk.id)}`, { pinnedTop: false });
                      sk.pinnedTop = false;
                      toast("已收回套件内折叠");
                      paint();
                    },
                  }, "收回套件")
                : null,
              el("button", { type: "button", class: "btn btn-sm", onClick: () => openSkillDetailModal(sk) }, "查看"),
              !sk.builtin && !unit.pinnedFromSuite
                ? el("button", {
                    type: "button", class: "btn btn-sm",
                    onClick: () => openExtensionSubmitModal(ctx, {
                      channel: "skill",
                      prefill: {
                        name: sk.name || sk.id,
                        slug: sk.id,
                        repoUrl: /^https?:\/\//i.test(sk.source || "") ? sk.source : "",
                        description: sk.description || "",
                        version: sk.version || "",
                      },
                    }),
                  }, "申请收录")
                : null,
              !sk.builtin
                ? el("button", {
                    type: "button", class: "btn btn-sm btn-danger",
                    onClick: async () => {
                      try {
                        await api("DELETE", `/api/skills/${encodeURIComponent(sk.id)}`);
                        pulseAnchor(null, "muted");
                        await loadMarket(false); refreshHub?.();
                      } catch (e) { toast(e.message); }
                    },
                  }, "删除")
                : null
            )
          )
        ));
        return;
      }

      if (unit.kind === "suite_router" || unit.kind === "suite_collection") {
        const isRouter = unit.kind === "suite_router";
        const entry = isRouter ? unit.entry : null;
        const allMembers = isRouter ? [entry, ...unit.children] : unit.children;
        const allEnabled = allMembers.some((m) => m.enabled !== false);
        const childMatchedSearch = Boolean(q && unit.children.some(matchesInstalled));
        const isExpanded = expandedSuites.has(unit.suiteId) || childMatchedSearch;

        const chkId = `hub-suite-en-${unit.suiteId}`;
        const chk = el("input", { id: chkId, type: "checkbox", checked: allEnabled });
        chk.addEventListener("change", async () => {
          try {
            const res = await api("PATCH", `/api/skills/suites/${encodeURIComponent(unit.suiteId)}`, { enabled: chk.checked });
            if (Array.isArray(res?.items)) installedSkills = res.items;
            pulseAnchor();
            paint();
          } catch (e) { chk.checked = !chk.checked; toast(e.message); }
        });

        grid.appendChild(el("article", { class: "pm-card sk-suite-card" + (isExpanded ? " is-expanded" : "") },
          el("div", { class: "pm-card-top" },
            el("div", { class: "pm-logo", style: { fontSize: "18px" } }, isRouter ? "🎯" : "📦"),
            el("div", { class: "pm-card-who" },
              el("div", { class: "pm-card-name" }, el("strong", null, isRouter ? (entry.name || unit.suiteName) : unit.suiteName)),
              el("div", { class: "pm-card-by" },
                isRouter ? el("span", { class: "mono" }, `/${entry.id}`) : null,
                el("span", { class: "pm-chip soft" }, isRouter ? "总入口套件" : "技能工具集")
              )
            ),
            el("label", { for: chkId, class: "pm-toggle-inline", title: "联动整套启停（展开后仍可单独调整子技能）" }, chk, "整套启用")
          ),
          el("p", { class: "pm-card-desc" },
            isRouter
              ? (entry.description || `总入口技能，下含 ${unit.children.length} 个可按需展开的子技能`)
              : `包含 ${unit.children.length} 个平行技能：${unit.children.slice(0, 4).map((c) => c.name || c.id).join("、")}${unit.children.length > 4 ? "…" : ""}`
          ),
          el("div", { class: "pm-card-meta", style: { justifyContent: "space-between" } },
            el("button", {
              type: "button",
              class: "sk-suite-badge" + (isExpanded ? " is-open" : ""),
              onClick: () => {
                if (expandedSuites.has(unit.suiteId)) expandedSuites.delete(unit.suiteId);
                else expandedSuites.add(unit.suiteId);
                paint();
              },
            }, isExpanded ? `收起 ${unit.children.length} 个子技能 ▴` : `包含 ${unit.children.length} 个子技能 ▾`),
            el("div", { class: "row", style: { gap: "6px" } },
              isRouter ? el("button", { type: "button", class: "btn btn-sm", onClick: () => openSkillDetailModal(entry) }, "查看入口") : null
            )
          )
        ));

        if (isExpanded) {
          grid.appendChild(renderSubDrawer(unit.suiteId, unit.suiteName, unit.children));
        }
      }
    });
    bodyHost.appendChild(grid);
  };

  loadMarket(false);
}

// =========================================================================
// Channel 4: Extension Prompt Packs Market & Installed Management (#480)
// =========================================================================

export function renderPromptPacksMarketTab(stage, ctx, { getMirror, refreshHub, makeSkeletonGrid }) {
  let data = null;
  let subMode = "market"; // market | installed
  let activeCat = "";
  let query = "";
  let busyId = "";
  let panelMode = ""; // "" | "add-source"

  const openManualInstallPromptPackModal = () => {
    const srcIn = el("input", {
      class: "input",
      type: "text",
      placeholder: "GitHub 仓库（如 https://github.com/freestylefly/awesome-gpt-image-2）、JSON/ZIP 链接或本地目录",
      style: { flex: "1" },
    });
    const idIn = el("input", { class: "input", type: "text", placeholder: "自定义标识 ID（可选）" });
    const submitBtn = el("button", {
      type: "button",
      class: "btn btn-primary",
      onClick: async () => {
        const src = srcIn.value.trim();
        if (!src) return toast("请输入 GitHub 仓库链接、JSON/ZIP 链接或本地路径");
        submitBtn.disabled = true;
        submitBtn.textContent = "解析安装中…";
        try {
          const res = await api("POST", "/api/prompt-packs/market/install", {
            url: src,
            id: idIn.value.trim(),
            mirror: getMirror(),
          });
          const added = res?.installed;
          data = { ...(data || {}), packs: res?.packs || data?.packs || [], sources: res?.sources || data?.sources || [] };
          closeModal();
          toast(`✓ 已安装提示词库「${added?.name || added?.id || "新提示词库"}」（${added?.itemCount || 0} 条）`);
          if (stage.isConnected) paint();
        } catch (e) {
          toast(e?.message || "安装失败");
          submitBtn.disabled = false;
          submitBtn.textContent = "立即安装";
        }
      },
    }, "立即安装");

    showModal("手动安装扩展提示词库", el("div", { class: "col", style: { gap: "10px" } },
      el("div", { class: "row", style: { gap: "6px" } },
        srcIn,
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: async () => {
            try {
              const r = await api("POST", "/api/host/pick-directory", { title: "选择本地提示词库文件夹" });
              if (r?.path) srcIn.value = r.path;
            } catch (e) { toast(e.message); }
          },
        }, "选择目录")
      ),
      idIn,
      el("span", { class: "muted", style: { fontSize: "12px", lineHeight: "1.5" } },
        "支持 GitHub 仓库自动适配（如 awesome-gpt-image-2）、Format 1 JSON/ZIP 链接或本地目录；清单与图片仅缓存在本机。"
      )
    ), [
      el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
      submitBtn,
    ]);
  };

  const topHost = el("div", { class: "col", style: { gap: "10px" } });
  const gridHost = el("div", { class: "col", style: { gap: "10px" } });
  const searchIn = el("input", {
    type: "search",
    class: "input pm-search-input",
    placeholder: "搜索提示词库…",
    "aria-label": "搜索提示词库",
  });
  searchIn.addEventListener("input", () => { query = searchIn.value; paint(); });
  stage.append(topHost, gridHost);

  const load = async (refresh = false) => {
    const m = getMirror();
    const url = `/api/prompt-packs/market?mirror=${encodeURIComponent(m)}${refresh ? "&refresh=1" : ""}`;
    if (refresh || !getCachedApi(url)) {
      data = null;
      paint();
    }
    try {
      data = await api("GET", url);
    } catch (e) {
      data = { sources: [], categories: [], packs: [], error: e.message };
    }
    if (stage.isConnected) paint();
  };

  const paint = () => {
    clear(topHost);
    clear(gridHost);
    if (!data) {
      gridHost.appendChild(makeSkeletonGrid(4));
      return;
    }

    const packs = data.packs || [];
    const installedPacks = packs.filter((p) => p.installed);
    const cats = data.categories || [];
    const srcChips = renderSourceChips(data.sources, busyId, async (s) => {
      busyId = "__rm__";
      paint();
      try {
        data = await api("DELETE", `/api/prompt-packs/market/sources/${encodeURIComponent(s.id)}`);
        pulseAnchor(null, "muted");
      } catch (e) { toast(e.message || "移除失败"); }
      finally { busyId = ""; if (stage.isConnected) paint(); }
    });

    const subToggle = el("div", { class: "pm-seg-group", role: "tablist" },
      el("button", { type: "button", class: "pm-seg-btn" + (subMode === "market" ? " is-active" : ""), onClick: () => { subMode = "market"; paint(); } }, `市场 (${packs.length})`),
      el("button", { type: "button", class: "pm-seg-btn" + (subMode === "installed" ? " is-active" : ""), onClick: () => { subMode = "installed"; paint(); } }, `已安装 (${installedPacks.length})`)
    );

    const catBar = el("div", { class: "row", style: { flexWrap: "wrap", gap: "6px", alignItems: "center" } }, subToggle);
    if (subMode === "market") {
      catBar.appendChild(el("button", { type: "button", class: "btn btn-sm" + (activeCat === "" ? " btn-primary" : ""), onClick: () => { activeCat = ""; paint(); } }, "全部分类"));
      cats.forEach((c) => {
        catBar.appendChild(el("button", {
          type: "button",
          class: "btn btn-sm" + (activeCat === c.id ? " btn-primary" : ""),
          onClick: () => { activeCat = c.id; paint(); },
        }, `${c.name} (${c.count})`));
      });
    }

    topHost.appendChild(el("div", { class: "card col", style: { gap: "10px" } },
      el("div", { class: "row", style: { justifyContent: "space-between", flexWrap: "wrap", gap: "8px", alignItems: "center" } },
        srcChips,
        el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
          el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: () => openExtensionSubmitModal(ctx, { channel: "prompt-pack" }) }, "＋ 申请收录"),
          el("button", { type: "button", class: "btn btn-sm" + (panelMode === "add-source" ? " btn-primary" : ""), onClick: () => { panelMode = panelMode === "add-source" ? "" : "add-source"; paint(); } }, "+ 添加源"),
          el("button", { type: "button", class: "btn btn-sm", onClick: openManualInstallPromptPackModal }, "＋ 手动安装"),
          el("button", { type: "button", class: "btn btn-sm", onClick: () => load(true) }, "↻ 刷新")
        )
      ),
      el("div", { class: "pm-filter-bar" }, catBar, searchIn)
    ));

    if (panelMode === "add-source") {
      const urlIn = el("input", { class: "input", type: "url", placeholder: "https://.../index.json（Format 1 提示词库市场）", style: { flex: "1", minWidth: "240px" } });
      const nameIn = el("input", { class: "input", type: "text", placeholder: "市场名称（可选）", style: { maxWidth: "200px" } });
      topHost.appendChild(el("div", { class: "card row", style: { gap: "8px", flexWrap: "wrap", borderColor: "var(--accent)" } },
        urlIn, nameIn,
        el("button", {
          type: "button", class: "btn btn-sm btn-primary", disabled: Boolean(busyId),
          onClick: async () => {
            if (!urlIn.value.trim()) return toast("请填写 index.json 地址");
            busyId = "__add__"; paint();
            try {
              data = await api("POST", "/api/prompt-packs/market/sources", { url: urlIn.value.trim(), name: nameIn.value.trim() });
              panelMode = ""; inkFeedback("已订阅市场源", { tone: "seal" });
            } catch (e) { toast(e.message || "添加失败"); }
            finally { busyId = ""; if (stage.isConnected) paint(); }
          },
        }, "确认订阅")
      ));
    }

    const q = query.trim().toLowerCase();
    const list = (subMode === "installed" ? installedPacks : packs).filter((p) => {
      if (subMode === "market" && activeCat && !(p.categories || []).includes(activeCat)) return false;
      if (!q) return true;
      return `${p.id} ${p.name} ${p.nameEn || ""} ${p.description || ""} ${p.author || ""}`.toLowerCase().includes(q);
    });

    if (!list.length) {
      gridHost.appendChild(el("div", { class: "card col", style: { alignItems: "center", gap: "10px", padding: "28px 16px" } },
        el("span", { class: "muted" }, subMode === "installed" ? "暂无已安装的扩展提示词库" : "暂无匹配的提示词库。"),
        el("div", { class: "row", style: { gap: "8px" } },
          subMode === "installed"
            ? el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: () => { subMode = "market"; paint(); } }, "浏览提示词库市场")
            : null,
          el("button", { type: "button", class: "btn btn-sm", onClick: openManualInstallPromptPackModal }, "＋ GitHub / 链接直装")
        )
      ));
      return;
    }

    const grid = el("div", { class: "pm-grid" });
    list.forEach((p) => {
      const isBusy = busyId === p.id;
      const actBtn = p.installed
        ? el("button", {
            type: "button", class: "pm-act done",
            onClick: () => ctx.go("inspirations", { tab: "packs", pack: p.id }),
          }, "去灵感库")
        : el("button", {
            type: "button", class: "pm-act " + (isBusy ? "busy" : "get"), disabled: Boolean(busyId),
            onClick: async () => {
              busyId = p.id; paint();
              try {
                const res = await api("POST", "/api/prompt-packs/market/install", { id: p.id, mirror: getMirror() });
                data = { ...data, packs: res?.packs || data.packs, sources: res?.sources || data.sources };
                inkFeedback("已安装", { tone: "seal" });
                refreshHub?.();
              } catch (e) { toast(e.message || "安装失败"); }
              finally { busyId = ""; if (stage.isConnected) paint(); }
            },
          }, isBusy ? "安装中" : "安装");

      const footerBtns = p.installed
        ? el("div", { class: "row", style: { gap: "6px" } },
            p.cachedBytes > 0
              ? el("button", {
                  type: "button", class: "btn btn-sm", disabled: Boolean(busyId),
                  onClick: async () => {
                    busyId = p.id; paint();
                    try {
                      const r = await api("POST", `/api/prompt-packs/${encodeURIComponent(p.id)}/cache/clear`, {});
                      inkFeedback(`释放 ${formatBytes(r?.freedBytes)}`, { tone: "muted", icon: "none" });
                      await load(false);
                    } catch (e) { toast(e.message || "清理失败"); }
                    finally { busyId = ""; if (stage.isConnected) paint(); }
                  },
                }, `清缓存`)
              : null,
            !p.customInstall
              ? el("button", {
                  type: "button", class: "btn btn-sm", disabled: Boolean(busyId),
                  onClick: async () => {
                    busyId = p.id; paint();
                    try {
                      const res = await api("POST", "/api/prompt-packs/market/install", { id: p.id, mirror: getMirror() });
                      data = { ...data, packs: res?.packs || data.packs, sources: res?.sources || data.sources };
                      inkFeedback("已更新");
                    } catch (e) { toast(e.message || "更新失败"); }
                    finally { busyId = ""; if (stage.isConnected) paint(); }
                  },
                }, "更新")
              : null,
            el("button", {
              type: "button", class: "btn btn-sm btn-danger", disabled: Boolean(busyId),
              onClick: async () => {
                const ok = await confirmModal({
                  title: "卸载图库插件",
                  message: `确定卸载「${p.name}」并清理本地缓存（${formatBytes(p.cachedBytes)}）？`,
                  tone: "danger",
                  confirmText: "确认卸载",
                });
                if (!ok) return;
                busyId = p.id; paint();
                try {
                  const res = await api("POST", `/api/prompt-packs/market/${encodeURIComponent(p.id)}/uninstall`, { purgeCache: true });
                  data = { ...data, packs: res?.packs || data.packs, sources: res?.sources || data.sources };
                  pulseAnchor(null, "muted");
                  refreshHub?.();
                } catch (e) { toast(e.message || "卸载失败"); }
                finally { busyId = ""; if (stage.isConnected) paint(); }
              },
            }, "卸载")
          )
        : (p.homepage
            ? el("a", { href: p.homepage, class: "muted", style: { fontSize: "11.5px" }, onClick: (e) => { e.preventDefault(); openURL(p.homepage); } }, "主页 ↗")
            : null);

      grid.appendChild(el("article", { class: "pm-card" },
        el("div", { class: "pm-card-top" },
          el("div", { class: "pm-logo", style: { fontSize: "18px" } }, "📚"),
          el("div", { class: "pm-card-who" },
            el("div", { class: "pm-card-name" }, el("strong", null, p.name)),
            el("div", { class: "row", style: { gap: "5px", flexWrap: "wrap" } },
              p.badge ? el("span", { class: "pm-chip soft" }, p.badge) : null,
              p.license ? el("span", { class: "pm-chip soft" }, p.license) : null
            )
          ),
          actBtn
        ),
        el("p", { class: "pm-card-desc" }, p.description || "开源提示词库插件"),
        el("div", { class: "pm-card-foot" },
          el("span", { class: "muted", style: { fontSize: "11.5px" } },
            p.installed
              ? `${p.itemCount || 0} 条 · 缓存 ${formatBytes(p.cachedBytes)}`
              : (p.author ? `作者 ${p.author}` : "仅本机缓存")
          ),
          footerBtns
        )
      ));
    });
    gridHost.appendChild(grid);
  };

  load(false);
}

