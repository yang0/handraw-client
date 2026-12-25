// Universal Codex / Claude / OpenCode-style reusable Agent Panel component (#849, #851)
// Embeddable in any view (Plugins Helper, Canvas Architect, Article, Global Drawer)
// Strictly macOS 12 WebKit 15 compatible.
import { api, clear, copyText, el, onEvent, randomId, toast } from "./api.js";
import { consumeMdTable } from "./md-table.js";
import { createTextModelPicker, openSharedSkillPickerModal } from "./skills-ui.js";
import { captureLiveUISnapshot, executeUIGuideSteps, renderUIGuideArtifactCard } from "./ui-help-guide.js";

const MAX_ATTACHMENTS = 6;
const MAX_IMAGE_BYTES = 6 * 1024 * 1024;
const MAX_TEXT_BYTES = 256 * 1024;
const ATTACH_ACCEPT = "image/*,.txt,.md,.markdown,.json,.yaml,.yml,.csv,.log,.js,.ts,.jsx,.tsx,.py,.go,.html,.css,.xml,.ini,.toml,.sh,.sql";

const ICONS = {
  spark: `<svg viewBox="0 0 16 16" width="15" height="15" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="M8 1.8 9.6 6.4 14.2 8 9.6 9.6 8 14.2 6.4 9.6 1.8 8 6.4 6.4Z"/></svg>`,
  history: `<svg viewBox="0 0 16 16" width="15" height="15" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="M2.6 8a5.4 5.4 0 1 0 1.4-3.6L2.2 6"/><path d="M2.2 2.8V6h3.2"/><path d="M8 5.2V8l2 1.2"/></svg>`,
  plus: `<svg viewBox="0 0 16 16" width="15" height="15" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round"><path d="M8 3.2v9.6M3.2 8h9.6"/></svg>`,
  close: `<svg viewBox="0 0 16 16" width="14" height="14" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round"><path d="M4 4l8 8M12 4l-8 8"/></svg>`,
  clip: `<svg viewBox="0 0 16 16" width="15" height="15" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="M11.8 7.4 6.9 12.3a3 3 0 0 1-4.2-4.2l5.6-5.6a2 2 0 0 1 2.8 2.8l-5.6 5.6a1 1 0 1 1-1.4-1.4l4.9-4.9"/></svg>`,
  skill: `<svg viewBox="0 0 16 16" width="14" height="14" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="M9.2 1.8 3.8 8.8h4.1l-1.1 5.4 5.4-7h-4.1l1.1-5.4Z"/></svg>`,
  send: `<svg viewBox="0 0 16 16" width="15" height="15" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><path d="M8 12.6V3.4"/><path d="M4 7.2 8 3.2l4 4"/></svg>`,
  stop: `<svg viewBox="0 0 16 16" width="12" height="12" fill="currentColor"><rect x="3" y="3" width="10" height="10" rx="2"/></svg>`,
  copy: `<svg viewBox="0 0 16 16" width="13" height="13" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><rect x="5.5" y="5.5" width="8" height="8" rx="1.6"/><path d="M3.8 10.5H3.5a1.5 1.5 0 0 1-1.5-1.5V3.5A1.5 1.5 0 0 1 3.5 2H9a1.5 1.5 0 0 1 1.5 1.5v.3"/></svg>`,
  lock: `<svg viewBox="0 0 16 16" width="13" height="13" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><rect x="3.2" y="7.2" width="9.6" height="6.8" rx="1.6"/><path d="M5.2 7.2V5a2.8 2.8 0 0 1 5.6 0v2.2"/></svg>`,
  edit: `<svg viewBox="0 0 16 16" width="13" height="13" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="M11.2 2.4 13.6 4.8 5.4 13H3v-2.4l8.2-8.2Z"/></svg>`,
  shield: `<svg viewBox="0 0 16 16" width="15" height="15" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="M8 1.8 13 3.8v3.8c0 3.2-2 5.4-5 6.6-3-1.2-5-3.4-5-6.6V3.8L8 1.8Z"/><path d="M8 5.6v3.2M8 11h.01"/></svg>`,
  arrowRight: `<svg viewBox="0 0 16 16" width="13" height="13" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><path d="M3.5 8h9M8.8 4.2 12.6 8l-3.8 3.8"/></svg>`,
};

function ico(name) {
  const s = el("span", { class: "agp-ico", "aria-hidden": "true" });
  s.innerHTML = ICONS[name] || "";
  return s;
}

function escapeHTML(str) {
  return String(str || "")
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;");
}

function formatBytes(n) {
  const v = Number(n) || 0;
  if (v < 1024) return `${v} B`;
  if (v < 1024 * 1024) return `${(v / 1024).toFixed(1)} KB`;
  return `${(v / (1024 * 1024)).toFixed(1)} MB`;
}

function formatTokenShort(n) {
  const v = Math.max(0, Math.round(Number(n) || 0));
  if (v >= 10000) return `${(v / 1000).toFixed(0)}k`;
  if (v >= 1000) return `${(v / 1000).toFixed(1)}k`;
  return String(v);
}

function fileExtBadge(name) {
  const m = String(name || "").match(/\.([a-zA-Z0-9]{1,5})$/);
  return m ? m[1].toUpperCase() : "TXT";
}

function renderSafeMarkdownHTML(raw) {
  const text = String(raw || "").replace(/\r\n/g, "\n");
  if (!text.trim()) return "";

  const parts = text.split(/```([a-zA-Z0-9_-]*)\n([\s\S]*?)```/g);
  const out = [];
  for (let i = 0; i < parts.length; i++) {
    if (i % 3 === 1) continue;
    if (i % 3 === 2) {
      const lang = String(parts[i - 1] || "").trim();
      const langTag = lang ? `<div class="agp-code-lang">${escapeHTML(lang)}</div>` : "";
      out.push(`<div class="agp-code-wrap">${langTag}<pre><code>${escapeHTML(parts[i])}</code></pre></div>`);
      continue;
    }
    const seg = parts[i];
    if (!seg.trim()) continue;
    const lines = seg.split("\n");
    let inUl = false;
    let inOl = false;
    const closeLists = () => {
      if (inUl) { out.push("</ul>"); inUl = false; }
      if (inOl) { out.push("</ol>"); inOl = false; }
    };
    const inlineFmt = (line) => {
      let s = escapeHTML(line);
      s = s.replace(/&lt;br\s*\/?&gt;/gi, "<br>");
      s = s.replace(/`([^`]+)`/g, "<code>$1</code>");
      s = s.replace(/\*\*([^*]+)\*\*/g, "<strong>$1</strong>");
      return s;
    };
    for (let li = 0; li < lines.length; li++) {
      const ln = lines[li].trim();
      if (!ln) {
        closeLists();
        continue;
      }
      const tbl = consumeMdTable(lines, li);
      if (tbl) {
        closeLists();
        const ths = tbl.headers.map((h, ci) => {
          const al = tbl.aligns[ci] ? ` style="text-align:${tbl.aligns[ci]}"` : "";
          return `<th${al}>${inlineFmt(h)}</th>`;
        }).join("");
        const trs = tbl.rows.map((row) => {
          const tds = row.map((cell, ci) => {
            const al = tbl.aligns[ci] ? ` style="text-align:${tbl.aligns[ci]}"` : "";
            return `<td${al}>${inlineFmt(cell)}</td>`;
          }).join("");
          return `<tr>${tds}</tr>`;
        }).join("");
        out.push(`<div class="agp-table-wrap"><table class="agp-table"><thead><tr>${ths}</tr></thead><tbody>${trs}</tbody></table></div>`);
        li = tbl.nextIndex - 1;
        continue;
      }
      if (/^[-*_]{3,}$/.test(ln)) {
        closeLists();
        out.push("<hr>");
      } else if (/^#{3,6}\s+/.test(ln)) {
        closeLists();
        out.push(`<h4>${inlineFmt(ln.replace(/^#{3,6}\s+/, ""))}</h4>`);
      } else if (/^##?\s+/.test(ln)) {
        closeLists();
        out.push(`<h3>${inlineFmt(ln.replace(/^##?\s+/, ""))}</h3>`);
      } else if (/^>\s+/.test(ln)) {
        closeLists();
        out.push(`<blockquote>${inlineFmt(ln.replace(/^>\s+/, ""))}</blockquote>`);
      } else if (/^[-*•]\s+/.test(ln)) {
        if (inOl) { out.push("</ol>"); inOl = false; }
        if (!inUl) { out.push("<ul>"); inUl = true; }
        out.push(`<li>${inlineFmt(ln.replace(/^[-*•]\s+/, ""))}</li>`);
      } else if (/^\d+[.)]\s+/.test(ln)) {
        if (inUl) { out.push("</ul>"); inUl = false; }
        if (!inOl) { out.push("<ol>"); inOl = true; }
        out.push(`<li>${inlineFmt(ln.replace(/^\d+[.)]\s+/, ""))}</li>`);
      } else {
        closeLists();
        out.push(`<p>${inlineFmt(ln)}</p>`);
      }
    }
    closeLists();
  }
  return out.join("");
}

function fmtToolLabel(step) {
  const t = String(step?.tool || "");
  if (t === "thinking") return step?.note || "思考中";
  const tgt = step?.target ? ` · ${String(step.target).slice(0, 38)}` : "";
  return `${t}${tgt}`;
}

function readFileAsAttachment(file) {
  return new Promise((resolve, reject) => {
    if (!file) return reject(new Error("无效文件"));
    const name = String(file.name || "attachment");
    const mime = String(file.type || "");
    const isImage = mime.startsWith("image/") || /\.(png|jpe?g|webp|gif|bmp)$/i.test(name);

    if (isImage) {
      if (file.size > MAX_IMAGE_BYTES) {
        return reject(new Error(`图片「${name}」超过 6MB，请压缩后再添加`));
      }
      const reader = new FileReader();
      reader.onload = () => resolve({
        id: `att_${randomId()}`,
        name,
        mimeType: mime || "image/png",
        kind: "image",
        size: file.size || 0,
        dataUrl: String(reader.result || ""),
      });
      reader.onerror = () => reject(new Error(`读取图片「${name}」失败`));
      reader.readAsDataURL(file);
      return;
    }

    if (file.size > MAX_TEXT_BYTES) {
      return reject(new Error(`文本文件「${name}」超过 256KB，请截取核心片段`));
    }
    const reader = new FileReader();
    reader.onload = () => {
      const txt = String(reader.result || "");
      if (txt.indexOf("\u0000") >= 0) {
        return reject(new Error(`暂不支持二进制文件「${name}」，请上传图片或文本/代码/日志文件`));
      }
      resolve({
        id: `att_${randomId()}`,
        name,
        mimeType: mime || "text/plain",
        kind: "text",
        size: file.size || txt.length,
        text: txt,
      });
    };
    reader.onerror = () => reject(new Error(`读取文件「${name}」失败`));
    reader.readAsText(file);
  });
}

export function createAgentPanel(opts = {}) {
  const scope = String(opts.scope || "general");
  const profile = String(opts.profile || scope || "general");
  const title = String(opts.title || "AI 助手").replace(/^[\u{1F300}-\u{1FAFF}\u2600-\u27BF\s]+/u, "").trim() || "AI 助手";
  const subtitle = String(opts.subtitle || "");
  const compactHeader = Boolean(opts.compactHeader);
  const placeholder = String(opts.placeholder || "输入问题或指令，支持粘贴/拖拽图片与文件…");
  const allowSkills = opts.allowSkills !== false;
  const allowAttachments = opts.allowAttachments !== false;
  const allowToolMode = Boolean(opts.allowToolMode);
  const scene = String(opts.scene || "");
  const storageModelKey = `handraw.agentPanel.${scope}.modelRef`;

  const loadLocal = (k, fb = "") => {
    try { return window.localStorage.getItem(k) || fb; } catch { return fb; }
  };
  const saveLocal = (k, v) => {
    try {
      if (v) window.localStorage.setItem(k, String(v));
      else window.localStorage.removeItem(k);
    } catch {}
  };

  const st = {
    sessionId: "",
    messages: [], // { role, text, attachments?, steps?, artifacts?, usage?, error? }
    pendingAttachments: [], // { id, name, mimeType, kind, size, dataUrl?, text? }
    sessions: [],
    historyOpen: false,
    historyFilter: "",
    busy: false,
    activeTraceId: "",
    liveSteps: [],
    liveDelta: "",
    pendingApproval: null,
    modelRef: loadLocal(storageModelKey, ""),
    skillIds: Array.isArray(opts.initialSkillIds) ? opts.initialSkillIds.slice() : [],
    skillNames: {}, // id -> displayName
    toolMode: String(opts.defaultToolMode || "workspace-write"),
    models: null,
  };

  let hostEl = null;
  let rootEl = null;
  let threadEl = null;
  let historyEl = null;
  let shelfEl = null;
  let composerCardEl = null;
  let dropMaskEl = null;
  let textareaEl = null;
  let fileInputEl = null;
  let sendBtnEl = null;
  let skillBtnEl = null;
  let historyToggleBtn = null;
  let unsubEvents = null;
  let abortCtrl = null;
  let composing = false;
  let dragDepth = 0;

  const scrollThreadBottom = () => {
    if (!threadEl) return;
    requestAnimationFrame(() => {
      if (threadEl) threadEl.scrollTop = threadEl.scrollHeight;
    });
  };

  const resizeTextarea = () => {
    if (!textareaEl) return;
    textareaEl.style.height = "auto";
    const nextH = Math.min(168, Math.max(44, textareaEl.scrollHeight));
    textareaEl.style.height = `${nextH}px`;
  };

  const ensureModels = async () => {
    if (st.models) return st.models;
    try { st.models = await api("GET", "/api/models"); } catch { st.models = {}; }
    return st.models;
  };

  const syncSkillBtn = () => {
    if (!skillBtnEl) return;
    clear(skillBtnEl);
    skillBtnEl.appendChild(ico("skill"));
    skillBtnEl.appendChild(el("span", null, st.skillIds.length ? `Skill · ${st.skillIds.length}` : "Skill"));
    skillBtnEl.classList.toggle("is-active", st.skillIds.length > 0);
  };

  const syncSendBtn = () => {
    if (!sendBtnEl) return;
    clear(sendBtnEl);
    if (st.busy) {
      sendBtnEl.appendChild(ico("stop"));
      sendBtnEl.className = "agp-send-btn is-stop";
      sendBtnEl.title = "停止生成";
      sendBtnEl.disabled = false;
    } else {
      const hasInput = Boolean((textareaEl?.value || "").trim() || st.pendingAttachments.length > 0);
      sendBtnEl.appendChild(ico("send"));
      sendBtnEl.className = "agp-send-btn" + (hasInput ? " is-ready" : "");
      sendBtnEl.title = "发送 (Enter)";
      sendBtnEl.disabled = !hasInput;
    }
  };

  const renderComposerShelf = () => {
    if (!shelfEl) return;
    clear(shelfEl);
    const hasAtts = st.pendingAttachments.length > 0;
    const hasSkills = st.skillIds.length > 0;
    shelfEl.hidden = !hasAtts && !hasSkills;
    if (shelfEl.hidden) return;

    if (hasAtts) {
      const attRow = el("div", { class: "agp-attach-strip" });
      st.pendingAttachments.forEach((att) => {
        if (att.kind === "image" && att.dataUrl) {
          attRow.appendChild(el("div", { class: "agp-attach-thumb", title: `${att.name} (${formatBytes(att.size)})` },
            el("img", { src: att.dataUrl, alt: att.name }),
            el("button", {
              type: "button",
              class: "agp-attach-x",
              "aria-label": `移除 ${att.name}`,
              onClick: () => {
                st.pendingAttachments = st.pendingAttachments.filter((x) => x.id !== att.id);
                renderComposerShelf();
                syncSendBtn();
              },
            }, "×")
          ));
        } else {
          attRow.appendChild(el("div", { class: "agp-attach-chip", title: `${att.name} (${formatBytes(att.size)})` },
            el("span", { class: "agp-attach-ext mono" }, fileExtBadge(att.name)),
            el("span", { class: "agp-attach-name" }, att.name),
            el("span", { class: "agp-attach-size" }, formatBytes(att.size)),
            el("button", {
              type: "button",
              class: "agp-chip-x",
              "aria-label": `移除 ${att.name}`,
              onClick: () => {
                st.pendingAttachments = st.pendingAttachments.filter((x) => x.id !== att.id);
                renderComposerShelf();
                syncSendBtn();
              },
            }, "×")
          ));
        }
      });
      shelfEl.appendChild(attRow);
    }

    if (hasSkills) {
      const skRow = el("div", { class: "agp-skill-strip" });
      st.skillIds.forEach((sid) => {
        const label = st.skillNames[sid] || sid;
        skRow.appendChild(el("span", { class: "agp-skill-chip", title: `已挂载 Skill：${label}` },
          ico("skill"),
          el("span", { class: "agp-skill-chip-txt" }, label),
          el("button", {
            type: "button",
            class: "agp-chip-x",
            "aria-label": `移除 Skill ${label}`,
            onClick: () => {
              st.skillIds = st.skillIds.filter((x) => x !== sid);
              syncSkillBtn();
              renderComposerShelf();
            },
          }, "×")
        ));
      });
      shelfEl.appendChild(skRow);
    }
  };

  const addFilesAsAttachments = async (fileList) => {
    if (!allowAttachments) return;
    const files = Array.from(fileList || []);
    if (!files.length) return;
    for (const f of files) {
      if (st.pendingAttachments.length >= MAX_ATTACHMENTS) {
        toast(`单次最多添加 ${MAX_ATTACHMENTS} 个附件`);
        break;
      }
      try {
        const att = await readFileAsAttachment(f);
        st.pendingAttachments.push(att);
      } catch (err) {
        toast(err?.message || "添加附件失败");
      }
    }
    renderComposerShelf();
    syncSendBtn();
    textareaEl?.focus();
  };

  const notifySessionsUpdated = () => {
    try {
      opts.onSessionsUpdated?.({
        sessionId: st.sessionId,
        sessions: st.sessions.slice(),
      });
    } catch {}
  };

  const loadSessionsList = async () => {
    try {
      const qs = new URLSearchParams({ scope, limit: "40" });
      const res = await api("GET", `/api/agent/sessions?${qs.toString()}`);
      st.sessions = Array.isArray(res?.items) ? res.items : [];
    } catch {
      st.sessions = [];
    }
    renderHistoryBar();
    notifySessionsUpdated();
    return st.sessions;
  };

  const deleteSessionById = async (sid) => {
    if (!sid || st.busy) return false;
    try {
      await api("DELETE", `/api/agent/sessions/${encodeURIComponent(sid)}`);
      if (st.sessionId === sid) newSession();
      await loadSessionsList();
      return true;
    } catch (e) {
      toast(e?.message || "删除会话失败");
      return false;
    }
  };

  const persistCurrentSession = async () => {
    if (!st.messages.length) return;
    const sid = st.sessionId || `ags_${randomId()}`;
    st.sessionId = sid;
    const refId = typeof opts.getRefId === "function" ? String(opts.getRefId() || "") : String(opts.refId || "");
    const firstUser = st.messages.find((m) => m.role === "user");
    const sessTitle = firstUser
      ? (String(firstUser.text || "").trim() || (firstUser.attachments?.[0]?.name ? `附件：${firstUser.attachments[0].name}` : "新对话")).slice(0, 30)
      : "新对话";
    try {
      await api("PUT", `/api/agent/sessions/${encodeURIComponent(sid)}`, {
        scope,
        profile,
        refId,
        title: sessTitle,
        toolMode: st.toolMode,
        messages: st.messages.map((m) => ({
          role: m.role,
          text: m.role === "user" ? m.text : undefined,
          reply: m.role === "assistant" ? m.text : undefined,
          attachments: Array.isArray(m.attachments) && m.attachments.length
            ? m.attachments.map((a) => ({ name: a.name, kind: a.kind, mimeType: a.mimeType, size: a.size }))
            : undefined,
          steps: m.steps,
          artifacts: m.artifacts,
          usage: m.usage,
        })),
      });
      void loadSessionsList();
    } catch {}
  };

  const openSession = async (sid) => {
    if (!sid || st.busy) return;
    try {
      const res = await api("GET", `/api/agent/sessions/${encodeURIComponent(sid)}`);
      const sess = res?.session;
      if (!sess) return;
      st.sessionId = sess.id;
      st.messages = (Array.isArray(sess.messages) ? sess.messages : []).map((m) => ({
        role: m.role === "user" ? "user" : "assistant",
        text: m.role === "user" ? (m.text || "") : (m.reply || m.text || ""),
        attachments: Array.isArray(m.attachments) ? m.attachments : [],
        steps: Array.isArray(m.steps) ? m.steps : [],
        artifacts: Array.isArray(m.artifacts) ? m.artifacts : [],
        usage: m.usage || null,
      }));
      st.historyOpen = false;
      historyToggleBtn?.classList.remove("is-active");
      renderHistoryBar();
      renderThread();
      notifySessionsUpdated();
    } catch (e) {
      toast(e?.message || "加载会话失败");
    }
  };

  const newSession = () => {
    if (st.busy) return;
    st.sessionId = "";
    st.messages = [];
    st.pendingAttachments = [];
    st.liveSteps = [];
    st.liveDelta = "";
    st.pendingApproval = null;
    st.historyOpen = false;
    historyToggleBtn?.classList.remove("is-active");
    renderHistoryBar();
    renderComposerShelf();
    renderThread();
    syncSendBtn();
    notifySessionsUpdated();
    textareaEl?.focus();
  };

  const handleApprovalDecision = async (decision) => {
    const apr = st.pendingApproval;
    if (!apr) return;
    st.pendingApproval = null;
    renderThread();
    try {
      await api("POST", "/api/agent/approval", {
        approvalId: apr.approvalId,
        decision,
      });
    } catch (e) {
      toast(e?.message || "审批提交失败");
    }
  };

  const renderStepsBox = (steps, { live = false } = {}) => {
    const list = Array.isArray(steps) ? steps.filter((x) => x && x.tool !== "thinking") : [];
    const lastThinking = live ? (steps || []).slice().reverse().find((x) => x && x.tool === "thinking") : null;
    if (!list.length && !lastThinking) return null;

    const statusDot = el("span", {
      class: "agp-steps-dot" + (live ? " is-live" : (list.some((x) => x.ok === false) ? " is-warn" : " is-done")),
      "aria-hidden": "true",
    });

    const summaryLabel = live
      ? (lastThinking ? `${lastThinking.note || "思考中"} · 已执行 ${list.length} 步` : `执行中 · ${list.length} 步工具`)
      : `已调用 ${list.length} 步工具`;

    const details = el("details", { class: "agp-steps" + (live ? " is-live" : ""), open: live },
      el("summary", null,
        statusDot,
        el("span", { class: "agp-steps-title" }, summaryLabel),
        el("span", { class: "agp-steps-chev", "aria-hidden": "true" }, "›")
      ),
      el("div", { class: "agp-steps-list" },
        ...list.map((s) =>
          el("div", { class: "agp-step-item" + (s.ok === false ? " is-err" : "") },
            el("span", { class: "agp-step-left" },
              el("span", { class: "agp-step-mark" }, s.phase === "tool_start" ? "◌" : (s.ok === false ? "✕" : "✓")),
              el("span", { class: "agp-step-name" }, fmtToolLabel(s))
            ),
            el("span", { class: "agp-step-meta mono" }, [s.note, s.elapsedMs ? `${s.elapsedMs}ms` : ""].filter(Boolean).join(" · "))
          )
        )
      )
    );
    return details;
  };

  const renderDefaultArtifactCard = (art) => {
    return el("div", { class: "agp-artifact-card" },
      el("strong", null, art.title || art.type),
      art.summary ? el("span", { class: "muted" }, art.summary) : null
    );
  };

  const renderHistoryBar = () => {
    if (!historyEl) return;
    historyEl.hidden = !st.historyOpen;
    if (!st.historyOpen) return;
    clear(historyEl);

    const head = el("div", { class: "agp-history-head" },
      el("span", { class: "agp-history-label" }, "历史对话"),
      el("input", {
        type: "search",
        class: "agp-history-search",
        placeholder: "搜索会话…",
        value: st.historyFilter,
        onInput: (e) => {
          st.historyFilter = e.target.value || "";
          renderHistoryRows();
        },
      })
    );
    const listWrap = el("div", { class: "agp-history-list" });
    historyEl.append(head, listWrap);

    const renderHistoryRows = () => {
      clear(listWrap);
      const q = st.historyFilter.trim().toLowerCase();
      const filtered = q
        ? st.sessions.filter((s) => String(s.title || "").toLowerCase().includes(q))
        : st.sessions;
      if (!filtered.length) {
        listWrap.appendChild(el("div", { class: "agp-history-empty" }, q ? "未找到匹配的对话" : "暂无历史对话记录"));
        return;
      }
      filtered.forEach((s) => {
        const delBtn = el("button", {
          type: "button",
          class: "agp-icon-btn agp-history-del",
          title: "删除此会话",
          onClick: async (e) => {
            e.stopPropagation();
            try {
              await api("DELETE", `/api/agent/sessions/${encodeURIComponent(s.id)}`);
              if (st.sessionId === s.id) newSession();
              await loadSessionsList();
            } catch (err) { toast(err?.message || "删除失败"); }
          },
        }, ico("close"));
        listWrap.appendChild(el("div", {
          class: "agp-history-row" + (st.sessionId === s.id ? " is-active" : ""),
          onClick: () => void openSession(s.id),
        },
          el("div", { class: "agp-history-row-main" },
            el("strong", null, s.title || "未命名对话"),
            el("span", null, `${s.messageCount || 0} 条消息`)
          ),
          delBtn
        ));
      });
    };
    renderHistoryRows();
  };

  const renderUserAttachmentBadges = (atts) => {
    const list = Array.isArray(atts) ? atts : [];
    if (!list.length) return null;
    return el("div", { class: "agp-msg-atts" },
      ...list.map((a) => {
        if (a.kind === "image" && a.dataUrl) {
          return el("div", { class: "agp-msg-att-img", title: a.name || "图片" },
            el("img", { src: a.dataUrl, alt: a.name || "图片" })
          );
        }
        return el("span", { class: "agp-msg-att-pill", title: a.name || "附件" },
          el("span", { class: "mono" }, a.kind === "image" ? "IMG" : fileExtBadge(a.name)),
          el("span", null, a.name || "附件")
        );
      })
    );
  };

  const renderThread = () => {
    if (!threadEl) return;
    clear(threadEl);

    if (!st.messages.length && !st.busy) {
      const quickPrompts = Array.isArray(opts.quickPrompts) ? opts.quickPrompts : [];
      threadEl.appendChild(el("div", { class: "agp-empty" },
        el("div", { class: "agp-empty-emblem", "aria-hidden": "true" }, ico("spark")),
        el("div", { class: "agp-empty-title" }, title),
        el("p", { class: "agp-empty-lead" }, subtitle || "可直接提问、拖入截图或日志文件排障，或挂载 Skill 协同工作。"),
        quickPrompts.length
          ? el("div", { class: "agp-quick-list" },
              ...quickPrompts.map((qp) => {
                const lbl = typeof qp === "string" ? qp : (qp.label || qp.prompt);
                const val = typeof qp === "string" ? qp : (qp.prompt || qp.label);
                return el("button", {
                  type: "button",
                  class: "agp-quick-btn",
                  onClick: () => void sendMessage(val),
                },
                  el("span", { class: "agp-quick-txt" }, lbl),
                  el("span", { class: "agp-quick-arr", "aria-hidden": "true" }, ico("arrowRight"))
                );
              })
            )
          : null
      ));
      return;
    }

    st.messages.forEach((m) => {
      if (m.role === "user") {
        threadEl.appendChild(el("div", { class: "agp-msg is-user" },
          renderUserAttachmentBadges(m.attachments),
          m.text ? el("div", { class: "agp-bubble" }, m.text) : null
        ));
        return;
      }

      const bubble = el("div", { class: "agp-bubble agp-md" });
      bubble.innerHTML = renderSafeMarkdownHTML(m.text || (m.error ? `⚠️ ${m.error}` : ""));

      const arts = Array.isArray(m.artifacts) ? m.artifacts : [];
      const artNodes = arts.map((art) => {
        if (art && (art.type === "ui_guide" || art.kind === "ui_guide")) {
          return renderUIGuideArtifactCard(art, {
            onBeforeShow: opts.onBeforeUIGuideRun || null,
            onReturnToHelp: opts.onReturnToHelp || null,
          });
        }
        if (typeof opts.renderArtifactCard === "function") {
          const custom = opts.renderArtifactCard(art, apiHelpers);
          if (custom) return custom;
        }
        return renderDefaultArtifactCard(art);
      }).filter(Boolean);

      const footMeta = [];
      if (m.usage?.totalTokens > 0) {
        footMeta.push(`${m.usage.hops || 1} 轮 · ${formatTokenShort(m.usage.totalTokens)} tok`);
      }

      threadEl.appendChild(el("div", { class: "agp-msg is-assistant" },
        renderStepsBox(m.steps, { live: false }),
        bubble,
        artNodes.length ? el("div", { class: "agp-artifacts" }, ...artNodes) : null,
        el("div", { class: "agp-msg-foot" },
          el("span", { class: "agp-msg-meta mono" }, footMeta.join(" · ")),
          m.text
            ? el("button", {
                type: "button",
                class: "agp-foot-btn",
                title: "复制回复",
                onClick: async () => toast((await copyText(m.text)) ? "已复制回复" : "复制失败"),
              }, ico("copy"), el("span", null, "复制"))
            : null
        )
      ));
    });

    if (st.busy) {
      const liveBubble = el("div", { class: "agp-bubble agp-md" });
      if (st.liveDelta.trim()) {
        liveBubble.innerHTML = renderSafeMarkdownHTML(st.liveDelta);
      } else {
        liveBubble.appendChild(el("div", { class: "agp-thinking-row" },
          el("span", { class: "agp-pulse-dots", "aria-hidden": "true" }, el("i"), el("i"), el("i")),
          el("span", null, "思考与工具调研中…")
        ));
      }

      const approvalNode = st.pendingApproval
        ? el("div", { class: "agp-approval-card" },
            el("div", { class: "agp-approval-head" },
              ico("shield"),
              el("strong", null, `需要确认操作 · ${st.pendingApproval.tool}`)
            ),
            el("div", { class: "agp-approval-summary" }, st.pendingApproval.summary || st.pendingApproval.target || ""),
            el("div", { class: "agp-approval-acts" },
              el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: () => void handleApprovalDecision("allow_once") }, "批准一次"),
              el("button", { type: "button", class: "btn btn-sm", onClick: () => void handleApprovalDecision("allow_session") }, "本会话放行同类"),
              el("button", { type: "button", class: "btn btn-sm btn-danger", onClick: () => void handleApprovalDecision("deny") }, "拒绝")
            )
          )
        : null;

      threadEl.appendChild(el("div", { class: "agp-msg is-assistant" },
        renderStepsBox(st.liveSteps, { live: true }),
        approvalNode,
        liveBubble
      ));
    }
    scrollThreadBottom();
  };

  const sendMessage = async (rawText, extraContext = null) => {
    const text = String(rawText ?? (textareaEl ? textareaEl.value : "")).trim();
    const atts = st.pendingAttachments.slice();
    if (!text && !atts.length) return;
    if (st.busy) return;

    if (textareaEl && rawText === undefined) {
      textareaEl.value = "";
      resizeTextarea();
    }
    st.pendingAttachments = [];
    renderComposerShelf();

    st.messages.push({
      role: "user",
      text: text || "请查看我附加的内容并给出解答或建议。",
      attachments: atts,
    });
    st.busy = true;
    st.activeTraceId = `agt_${randomId()}`;
    st.liveSteps = [];
    st.liveDelta = "";
    st.pendingApproval = null;
    syncSendBtn();
    renderThread();

    abortCtrl = new AbortController();
    const baseCtx = typeof opts.getContext === "function" ? (opts.getContext() || {}) : {};
    const mergedCtx = extraContext ? Object.assign({}, baseCtx, extraContext) : Object.assign({}, baseCtx);
    if (!mergedCtx.uiSnapshot) {
      try {
        mergedCtx.uiSnapshot = captureLiveUISnapshot({ excludeRoot: rootEl });
      } catch {}
    }
    const sessionKey = st.sessionId || `${scope}:${profile}:${randomId()}`;
    if (!st.sessionId) st.sessionId = sessionKey;

    try {
      const res = await api("POST", "/api/agent/run", {
        scope,
        profile,
        traceId: st.activeTraceId,
        sessionKey,
        toolMode: st.toolMode,
        requireApproval: true,
        modelRef: st.modelRef || "",
        skillIds: st.skillIds,
        messages: st.messages.map((m) => ({ role: m.role, content: m.text })),
        attachments: atts.map((a) => ({
          name: a.name,
          mimeType: a.mimeType,
          kind: a.kind,
          size: a.size,
          dataUrl: a.dataUrl || undefined,
          text: a.text || undefined,
        })),
        context: mergedCtx,
      }, { signal: abortCtrl.signal });

      const replyText = String(res?.reply || st.liveDelta || "").trim();
      const artifacts = Array.isArray(res?.artifacts) ? res.artifacts : [];
      const steps = Array.isArray(res?.steps) ? res.steps : st.liveSteps.slice();
      st.messages.push({
        role: "assistant",
        text: replyText || "（已完成处理）",
        steps,
        artifacts,
        usage: res?.usage || null,
      });
      if (artifacts.length && typeof opts.onArtifacts === "function") {
        opts.onArtifacts(artifacts, res);
      }
      const guideArt = artifacts.find((a) => a && (a.type === "ui_guide" || a.kind === "ui_guide") && a.data && a.data.autoShow !== false && Array.isArray(a.data.steps) && a.data.steps.length);
      const allowAutoGuide = typeof opts.shouldAutoShowUIGuide === "function"
        ? Boolean(opts.shouldAutoShowUIGuide(guideArt))
        : (opts.autoShowUIGuide !== false);
      if (guideArt && allowAutoGuide) {
        requestAnimationFrame(() => {
          void executeUIGuideSteps(guideArt.data.steps, { allowNavigate: false });
        });
      }
      await persistCurrentSession();
    } catch (e) {
      if (e?.name === "AbortError") {
        st.messages.push({
          role: "assistant",
          text: st.liveDelta.trim() || "已手动停止本次生成。",
          steps: st.liveSteps.slice(),
        });
      } else {
        st.messages.push({
          role: "assistant",
          text: "",
          error: e?.message || "请求失败",
          steps: st.liveSteps.slice(),
        });
      }
    } finally {
      st.busy = false;
      st.activeTraceId = "";
      st.liveDelta = "";
      st.liveSteps = [];
      st.pendingApproval = null;
      abortCtrl = null;
      syncSendBtn();
      renderThread();
    }
  };

  const apiHelpers = {
    ask: (promptText, extraCtx) => sendMessage(promptText, extraCtx),
    newSession,
    getMessages: () => st.messages.slice(),
  };

  const subscribeEvents = () => {
    if (unsubEvents) unsubEvents();
    unsubEvents = onEvent((msg) => {
      if (!st.busy || !st.activeTraceId || !msg?.data || msg.data.traceId !== st.activeTraceId) return;
      if (msg.type === "agent_step") {
        const d = msg.data;
        if (d.phase === "tool_done") {
          const idx = st.liveSteps.findIndex((x) => x.phase === "tool_start" && x.tool === d.tool && x.target === d.target);
          if (idx >= 0) st.liveSteps[idx] = d;
          else st.liveSteps.push(d);
        } else {
          st.liveSteps.push(d);
        }
        renderThread();
      } else if (msg.type === "agent_delta") {
        if (msg.data.reset) st.liveDelta = "";
        else st.liveDelta += String(msg.data.delta || "");
        renderThread();
      } else if (msg.type === "agent_approval") {
        st.pendingApproval = msg.data;
        renderThread();
      }
    });
  };

  const mount = async (container) => {
    hostEl = container;
    clear(hostEl);
    const modRes = await ensureModels();

    const modelPicker = createTextModelPicker(modRes, st.modelRef, scene, (v) => {
      st.modelRef = v || "";
      saveLocal(storageModelKey, st.modelRef);
    }, { allowEmpty: true, emptyLabel: "默认模型" });

    fileInputEl = allowAttachments
      ? el("input", {
          type: "file",
          multiple: true,
          accept: ATTACH_ACCEPT,
          hidden: true,
          onChange: (e) => {
            void addFilesAsAttachments(e.target.files);
            e.target.value = "";
          },
        })
      : null;

    const attachBtnEl = allowAttachments
      ? el("button", {
          type: "button",
          class: "agp-tool-icon-btn",
          title: "添加附件（支持图片、Markdown、日志、代码，也可直接粘贴或拖入）",
          "aria-label": "添加附件",
          onClick: () => fileInputEl?.click(),
        }, ico("clip"))
      : null;

    skillBtnEl = allowSkills
      ? el("button", {
          type: "button",
          class: "agp-tool-pill",
          title: "挂载已安装的 Agent Skills",
          onClick: () => {
            void openSharedSkillPickerModal({
              title: "挂载 Skill 到当前对话",
              selectedIds: st.skillIds,
              onChange: (ids, freshSkills) => {
                st.skillIds = Array.isArray(ids) ? ids : [];
                if (Array.isArray(freshSkills)) {
                  freshSkills.forEach((sk) => {
                    if (sk?.id) st.skillNames[sk.id] = sk.name || sk.id;
                  });
                }
                syncSkillBtn();
                renderComposerShelf();
              },
            });
          },
        })
      : null;
    syncSkillBtn();

    const toolModeBtn = allowToolMode
      ? el("button", {
          type: "button",
          class: "agp-tool-pill",
          title: "切换工具权限模式（只读 / 可写）",
          onClick: () => {
            st.toolMode = st.toolMode === "read-only" ? "workspace-write" : "read-only";
            paintToolMode();
          },
        })
      : null;
    const paintToolMode = () => {
      if (!toolModeBtn) return;
      clear(toolModeBtn);
      const ro = st.toolMode === "read-only";
      toolModeBtn.append(ico(ro ? "lock" : "edit"), el("span", null, ro ? "只读" : "可写"));
      toolModeBtn.classList.toggle("is-active", !ro);
    };
    paintToolMode();

    historyToggleBtn = el("button", {
      type: "button",
      class: "agp-icon-btn",
      title: "历史对话",
      "aria-label": "历史对话",
      onClick: async () => {
        st.historyOpen = !st.historyOpen;
        historyToggleBtn.classList.toggle("is-active", st.historyOpen);
        if (st.historyOpen) await loadSessionsList();
        else renderHistoryBar();
      },
    }, ico("history"));

    const newBtn = el("button", {
      type: "button",
      class: "agp-icon-btn",
      title: "新对话",
      "aria-label": "新对话",
      onClick: newSession,
    }, ico("plus"));

    const closeBtn = typeof opts.onClose === "function"
      ? el("button", {
          type: "button",
          class: "agp-icon-btn",
          title: "收起面板",
          "aria-label": "收起面板",
          onClick: opts.onClose,
        }, ico("close"))
      : null;

    const headEl = compactHeader
      ? el("div", { class: "agp-head is-compact" },
          el("div", { class: "agp-head-meta" },
            el("span", { class: "agp-head-dot", "aria-hidden": "true" }),
            el("span", { class: "agp-head-sub" }, subtitle || "多轮工具协同 · 支持附件与 Skill")
          ),
          el("div", { class: "agp-head-acts" }, historyToggleBtn, newBtn)
        )
      : el("div", { class: "agp-head" },
          el("div", { class: "agp-head-brand" },
            el("span", { class: "agp-head-emblem", "aria-hidden": "true" }, ico("spark")),
            el("div", { class: "agp-head-title" },
              el("strong", null, title),
              subtitle ? el("small", null, subtitle) : null
            )
          ),
          el("div", { class: "agp-head-acts" }, historyToggleBtn, newBtn, closeBtn)
        );

    historyEl = el("div", { class: "agp-history-bar", hidden: true });
    threadEl = el("div", { class: "agp-thread" });
    shelfEl = el("div", { class: "agp-composer-shelf", hidden: true });
    dropMaskEl = el("div", { class: "agp-drop-mask", hidden: true }, "松开添加图片或文件附件");

    textareaEl = el("textarea", {
      class: "agp-textarea",
      placeholder,
      rows: "2",
      onInput: () => {
        resizeTextarea();
        syncSendBtn();
      },
      onCompositionStart: () => { composing = true; },
      onCompositionEnd: () => { composing = false; syncSendBtn(); },
      onKeydown: (e) => {
        if (e.key === "Enter" && !e.shiftKey && !composing) {
          e.preventDefault();
          if (!st.busy) void sendMessage();
        }
      },
      onPaste: (e) => {
        if (!allowAttachments) return;
        const items = Array.from(e.clipboardData?.items || []);
        const files = [];
        items.forEach((it) => {
          if (it.kind === "file") {
            const f = it.getAsFile();
            if (f) files.push(f);
          }
        });
        if (files.length) {
          e.preventDefault();
          void addFilesAsAttachments(files);
        }
      },
    });

    sendBtnEl = el("button", {
      type: "button",
      class: "agp-send-btn",
      onClick: () => {
        if (st.busy) abortCtrl?.abort();
        else void sendMessage();
      },
    });

    const modelSlot = el("div", { class: "agp-model-slot" }, modelPicker.el);

    composerCardEl = el("div", { class: "agp-composer-card" },
      dropMaskEl,
      shelfEl,
      textareaEl,
      el("div", { class: "agp-composer-toolbar" },
        el("div", { class: "agp-toolbar-left" },
          fileInputEl,
          attachBtnEl,
          skillBtnEl,
          modelSlot,
          toolModeBtn
        ),
        el("div", { class: "agp-toolbar-right" }, sendBtnEl)
      )
    );

    const hasFileDrag = (ev) => {
      const types = Array.from(ev.dataTransfer?.types || []);
      return types.includes("Files");
    };

    rootEl = el("div", { class: "agp-root" + (opts.hideHeader ? " is-headless" : "") },
      opts.hideHeader ? null : headEl,
      opts.hideHeader ? null : historyEl,
      threadEl,
      el("div", { class: "agp-composer-dock" }, composerCardEl)
    );

    if (allowAttachments) {
      rootEl.addEventListener("dragenter", (ev) => {
        if (!hasFileDrag(ev)) return;
        ev.preventDefault();
        dragDepth++;
        composerCardEl?.classList.add("is-dragover");
        if (dropMaskEl) dropMaskEl.hidden = false;
      });
      rootEl.addEventListener("dragover", (ev) => {
        if (!hasFileDrag(ev)) return;
        ev.preventDefault();
        if (ev.dataTransfer) ev.dataTransfer.dropEffect = "copy";
      });
      rootEl.addEventListener("dragleave", (ev) => {
        if (!hasFileDrag(ev)) return;
        dragDepth = Math.max(0, dragDepth - 1);
        if (dragDepth === 0) {
          composerCardEl?.classList.remove("is-dragover");
          if (dropMaskEl) dropMaskEl.hidden = true;
        }
      });
      rootEl.addEventListener("drop", (ev) => {
        if (!hasFileDrag(ev)) return;
        ev.preventDefault();
        dragDepth = 0;
        composerCardEl?.classList.remove("is-dragover");
        if (dropMaskEl) dropMaskEl.hidden = true;
        const files = ev.dataTransfer?.files;
        if (files && files.length) void addFilesAsAttachments(files);
      });
    }

    hostEl.appendChild(rootEl);
    subscribeEvents();
    renderComposerShelf();
    renderThread();
    syncSendBtn();
    if (opts.autoRestoreLastSession && !st.messages.length && !st.sessionId) {
      void loadSessionsList().then((list) => {
        if (!st.messages.length && !st.sessionId && Array.isArray(list) && list.length > 0 && list[0]?.id) {
          void openSession(list[0].id);
        }
      });
    }
  };

  const unmount = () => {
    abortCtrl?.abort();
    if (unsubEvents) {
      unsubEvents();
      unsubEvents = null;
    }
    if (rootEl && rootEl.isConnected) rootEl.remove();
    rootEl = null;
    hostEl = null;
  };

  return {
    mount,
    unmount,
    ask: (promptText, extraCtx) => sendMessage(promptText, extraCtx),
    newSession,
    openSession,
    deleteSession: deleteSessionById,
    loadSessionsList,
    getSessionId: () => st.sessionId,
    getSessions: () => st.sessions.slice(),
    focus: () => textareaEl?.focus(),
  };
}
