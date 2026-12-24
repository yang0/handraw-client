// Universal Codex / DSH-style reusable Agent Panel component (#849)
// Embeddable in any view (Plugins Helper, Canvas Architect, Article, Global Drawer)
// Strictly macOS 12 WebKit 15 compatible.
import { api, clear, copyText, el, onEvent, randomId, toast } from "./api.js";
import { createTextModelPicker, openSharedSkillPickerModal } from "./skills-ui.js";

function escapeHTML(str) {
  return String(str || "")
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;");
}

function renderSafeMarkdownHTML(raw) {
  const text = String(raw || "").replace(/\r\n/g, "\n");
  if (!text.trim()) return "";

  // Split out fenced code blocks first
  const parts = text.split(/```([a-zA-Z0-9_-]*)\n([\s\S]*?)```/g);
  const out = [];
  for (let i = 0; i < parts.length; i++) {
    if (i % 3 === 1) continue; // language token handled with code block
    if (i % 3 === 2) {
      out.push(`<pre><code>${escapeHTML(parts[i])}</code></pre>`);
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
      s = s.replace(/`([^`]+)`/g, "<code>$1</code>");
      s = s.replace(/\*\*([^*]+)\*\*/g, "<strong>$1</strong>");
      return s;
    };
    for (const rawLine of lines) {
      const ln = rawLine.trim();
      if (!ln) {
        closeLists();
        continue;
      }
      if (/^###\s+/.test(ln)) {
        closeLists();
        out.push(`<h4>${inlineFmt(ln.replace(/^###\s+/, ""))}</h4>`);
      } else if (/^##?\s+/.test(ln)) {
        closeLists();
        out.push(`<h3>${inlineFmt(ln.replace(/^##?\s+/, ""))}</h3>`);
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
  const tgt = step?.target ? ` · ${String(step.target).slice(0, 36)}` : "";
  return `${t}${tgt}`;
}

export function createAgentPanel(opts = {}) {
  const scope = String(opts.scope || "general");
  const profile = String(opts.profile || scope || "general");
  const title = String(opts.title || "🤖 AI 助手");
  const subtitle = String(opts.subtitle || "");
  const placeholder = String(opts.placeholder || "输入你的问题或指令，Enter 发送，Shift+Enter 换行…");
  const allowSkills = opts.allowSkills !== false;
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
    messages: [], // { role, text, steps?, artifacts?, usage?, error? }
    sessions: [],
    historyOpen: false,
    busy: false,
    activeTraceId: "",
    liveSteps: [],
    liveDelta: "",
    pendingApproval: null, // { approvalId, tool, target, summary, command, diff }
    modelRef: loadLocal(storageModelKey, ""),
    skillIds: Array.isArray(opts.initialSkillIds) ? opts.initialSkillIds.slice() : [],
    toolMode: String(opts.defaultToolMode || "workspace-write"),
    models: null,
  };

  let hostEl = null;
  let rootEl = null;
  let threadEl = null;
  let historyEl = null;
  let textareaEl = null;
  let sendBtnEl = null;
  let skillBtnEl = null;
  let unsubEvents = null;
  let abortCtrl = null;
  let composing = false;

  const scrollThreadBottom = () => {
    if (!threadEl) return;
    requestAnimationFrame(() => {
      if (threadEl) threadEl.scrollTop = threadEl.scrollHeight;
    });
  };

  const ensureModels = async () => {
    if (st.models) return st.models;
    try { st.models = await api("GET", "/api/models"); } catch { st.models = {}; }
    return st.models;
  };

  const loadSessionsList = async () => {
    try {
      const qs = new URLSearchParams({ scope, limit: "30" });
      const res = await api("GET", `/api/agent/sessions?${qs.toString()}`);
      st.sessions = Array.isArray(res?.items) ? res.items : [];
    } catch {
      st.sessions = [];
    }
    renderHistoryBar();
  };

  const persistCurrentSession = async () => {
    if (!st.messages.length) return;
    const sid = st.sessionId || `ags_${randomId()}`;
    st.sessionId = sid;
    const refId = typeof opts.getRefId === "function" ? String(opts.getRefId() || "") : String(opts.refId || "");
    const firstUser = st.messages.find((m) => m.role === "user");
    const sessTitle = firstUser ? String(firstUser.text || "").trim().slice(0, 28) : "新对话";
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
          steps: m.steps,
          artifacts: m.artifacts,
          usage: m.usage,
        })),
      });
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
        steps: Array.isArray(m.steps) ? m.steps : [],
        artifacts: Array.isArray(m.artifacts) ? m.artifacts : [],
        usage: m.usage || null,
      }));
      st.historyOpen = false;
      renderHistoryBar();
      renderThread();
    } catch (e) {
      toast(e?.message || "加载会话失败");
    }
  };

  const newSession = () => {
    if (st.busy) return;
    st.sessionId = "";
    st.messages = [];
    st.liveSteps = [];
    st.liveDelta = "";
    st.pendingApproval = null;
    st.historyOpen = false;
    renderHistoryBar();
    renderThread();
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

    const summaryText = live
      ? (lastThinking ? `⏳ ${lastThinking.note || "推理中"} · 已执行 ${list.length} 步工具` : `⚡ 已执行 ${list.length} 步工具…`)
      : `⚡ 已调用 ${list.length} 步工具（展开查看）`;

    const details = el("details", { class: "agp-steps", open: live },
      el("summary", null, summaryText),
      el("div", { class: "agp-steps-list" },
        ...list.map((s) =>
          el("div", { class: "agp-step-item" + (s.ok === false ? " is-err" : "") },
            el("span", null, (s.phase === "tool_start" ? "⏳ " : (s.ok === false ? "✕ " : "✓ ")) + fmtToolLabel(s)),
            el("span", { class: "mono" }, [s.note, s.elapsedMs ? `${s.elapsedMs}ms` : ""].filter(Boolean).join(" · "))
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
    if (!st.sessions.length) {
      historyEl.appendChild(el("span", { class: "muted", style: { fontSize: "12px" } }, "暂无历史对话记录"));
      return;
    }
    st.sessions.forEach((s) => {
      const delBtn = el("button", {
        type: "button",
        class: "btn btn-sm",
        style: { padding: "1px 6px", fontSize: "11px" },
        title: "删除此会话",
        onClick: async (e) => {
          e.stopPropagation();
          try {
            await api("DELETE", `/api/agent/sessions/${encodeURIComponent(s.id)}`);
            if (st.sessionId === s.id) newSession();
            await loadSessionsList();
          } catch (err) { toast(err?.message || "删除失败"); }
        },
      }, "✕");
      historyEl.appendChild(el("div", {
        class: "agp-history-row" + (st.sessionId === s.id ? " is-active" : ""),
        onClick: () => void openSession(s.id),
      },
        el("div", { class: "col", style: { gap: "1px", minWidth: "0", flex: "1" } },
          el("strong", { style: { overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" } }, s.title || "未命名对话"),
          el("span", { class: "muted", style: { fontSize: "11px" } }, `${s.messageCount || 0} 条消息`)
        ),
        delBtn
      ));
    });
  };

  const renderThread = () => {
    if (!threadEl) return;
    clear(threadEl);

    if (!st.messages.length && !st.busy) {
      const quickPrompts = Array.isArray(opts.quickPrompts) ? opts.quickPrompts : [];
      threadEl.appendChild(el("div", { class: "agp-empty" },
        el("p", { class: "agp-empty-lead" }, subtitle || "可直接提问、调用本机诊断工具或挂载已安装 Skill 协作。"),
        quickPrompts.length
          ? el("div", { class: "agp-quick-list" },
              ...quickPrompts.map((qp) => {
                const lbl = typeof qp === "string" ? qp : (qp.label || qp.prompt);
                const val = typeof qp === "string" ? qp : (qp.prompt || qp.label);
                return el("button", {
                  type: "button",
                  class: "agp-quick-btn",
                  onClick: () => void sendMessage(val),
                }, lbl);
              })
            )
          : null
      ));
      return;
    }

    st.messages.forEach((m) => {
      if (m.role === "user") {
        threadEl.appendChild(el("div", { class: "agp-msg is-user" },
          el("div", { class: "agp-bubble" }, m.text)
        ));
        return;
      }

      const bubble = el("div", { class: "agp-bubble agp-md" });
      bubble.innerHTML = renderSafeMarkdownHTML(m.text || (m.error ? `⚠️ ${m.error}` : ""));

      const arts = Array.isArray(m.artifacts) ? m.artifacts : [];
      const artNodes = arts.map((art) => {
        if (typeof opts.renderArtifactCard === "function") {
          const custom = opts.renderArtifactCard(art, apiHelpers);
          if (custom) return custom;
        }
        return renderDefaultArtifactCard(art);
      }).filter(Boolean);

      const footMeta = [];
      if (m.usage?.totalTokens > 0) {
        footMeta.push(`${m.usage.hops || 1} 轮 · ${m.usage.totalTokens} tokens`);
      }

      threadEl.appendChild(el("div", { class: "agp-msg is-assistant" },
        renderStepsBox(m.steps, { live: false }),
        bubble,
        artNodes.length ? el("div", { class: "agp-artifacts" }, ...artNodes) : null,
        el("div", { class: "agp-msg-foot" },
          el("span", null, footMeta.join(" · ")),
          m.text
            ? el("button", {
                type: "button",
                class: "btn btn-sm",
                style: { padding: "1px 7px", fontSize: "11px" },
                onClick: async () => toast((await copyText(m.text)) ? "已复制回复" : "复制失败"),
              }, "复制")
            : null
        )
      ));
    });

    if (st.busy) {
      const liveBubble = el("div", { class: "agp-bubble agp-md" });
      if (st.liveDelta.trim()) {
        liveBubble.innerHTML = renderSafeMarkdownHTML(st.liveDelta);
      } else {
        liveBubble.textContent = "思考与工具调研中…";
      }

      const approvalNode = st.pendingApproval
        ? el("div", { class: "agp-approval-card" },
            el("strong", null, `🔐 需要确认操作：${st.pendingApproval.tool}`),
            el("span", null, st.pendingApproval.summary || st.pendingApproval.target || ""),
            el("div", { class: "agp-approval-acts" },
              el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: () => void handleApprovalDecision("allow_once") }, "✓ 批准一次"),
              el("button", { type: "button", class: "btn btn-sm", onClick: () => void handleApprovalDecision("allow_session") }, "本会话放行同类"),
              el("button", { type: "button", class: "btn btn-sm btn-danger", onClick: () => void handleApprovalDecision("deny") }, "✕ 拒绝")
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

  const syncSendBtn = () => {
    if (!sendBtnEl) return;
    if (st.busy) {
      sendBtnEl.textContent = "■ 停止";
      sendBtnEl.className = "btn btn-sm btn-danger";
    } else {
      sendBtnEl.textContent = "发送";
      sendBtnEl.className = "btn btn-sm btn-primary";
    }
  };

  const sendMessage = async (rawText, extraContext = null) => {
    const text = String(rawText ?? (textareaEl ? textareaEl.value : "")).trim();
    if (!text) return;
    if (st.busy) return;

    if (textareaEl && rawText === undefined) textareaEl.value = "";
    st.messages.push({ role: "user", text });
    st.busy = true;
    st.activeTraceId = `agt_${randomId()}`;
    st.liveSteps = [];
    st.liveDelta = "";
    st.pendingApproval = null;
    syncSendBtn();
    renderThread();

    abortCtrl = new AbortController();
    const baseCtx = typeof opts.getContext === "function" ? (opts.getContext() || {}) : {};
    const mergedCtx = extraContext ? Object.assign({}, baseCtx, extraContext) : baseCtx;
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
    }, { allowEmpty: true, emptyLabel: "默认文字模型" });

    skillBtnEl = allowSkills
      ? el("button", {
          type: "button",
          class: "btn btn-sm" + (st.skillIds.length ? " pill-accent" : ""),
          title: "挂载已安装的 Agent Skills 增强对话能力",
          onClick: () => {
            void openSharedSkillPickerModal({
              title: "挂载 Skill 到当前对话",
              selectedIds: st.skillIds,
              onChange: (ids) => {
                st.skillIds = Array.isArray(ids) ? ids : [];
                if (skillBtnEl) {
                  skillBtnEl.textContent = st.skillIds.length ? `🧩 Skill (${st.skillIds.length})` : "🧩 Skill";
                  skillBtnEl.classList.toggle("pill-accent", st.skillIds.length > 0);
                }
              },
            });
          },
        }, st.skillIds.length ? `🧩 Skill (${st.skillIds.length})` : "🧩 Skill")
      : null;

    const toolModeBtn = allowToolMode
      ? el("button", {
          type: "button",
          class: "btn btn-sm",
          title: "切换工具权限模式（只读 / 可写）",
          onClick: () => {
            st.toolMode = st.toolMode === "read-only" ? "workspace-write" : "read-only";
            toolModeBtn.textContent = st.toolMode === "read-only" ? "🔒 只读" : "✏️ 可写";
          },
        }, st.toolMode === "read-only" ? "🔒 只读" : "✏️ 可写")
      : null;

    historyEl = el("div", { class: "agp-history-bar", hidden: true });
    threadEl = el("div", { class: "agp-thread" });

    textareaEl = el("textarea", {
      class: "textarea agp-textarea",
      placeholder,
      rows: "2",
      onCompositionStart: () => { composing = true; },
      onCompositionEnd: () => { composing = false; },
      onKeydown: (e) => {
        if (e.key === "Enter" && !e.shiftKey && !composing) {
          e.preventDefault();
          if (!st.busy) void sendMessage();
        }
      },
    });

    sendBtnEl = el("button", {
      type: "button",
      class: "btn btn-sm btn-primary",
      onClick: () => {
        if (st.busy) {
          abortCtrl?.abort();
        } else {
          void sendMessage();
        }
      },
    }, "发送");

    rootEl = el("div", { class: "agp-root" },
      el("div", { class: "agp-head" },
        el("div", { class: "agp-head-title" },
          el("strong", null, title),
          subtitle ? el("small", null, subtitle) : null
        ),
        el("div", { class: "agp-head-acts" },
          el("button", {
            type: "button",
            class: "btn btn-sm",
            title: "切换历史对话",
            onClick: async () => {
              st.historyOpen = !st.historyOpen;
              if (st.historyOpen) await loadSessionsList();
              else renderHistoryBar();
            },
          }, "🕘 历史"),
          el("button", { type: "button", class: "btn btn-sm", title: "开始新对话", onClick: newSession }, "＋ 新对话"),
          typeof opts.onClose === "function"
            ? el("button", { type: "button", class: "btn btn-sm", title: "收起面板", onClick: opts.onClose }, "✕")
            : null
        )
      ),
      el("div", { class: "agp-subbar" },
        modelPicker.el,
        el("div", { class: "row", style: { gap: "6px", alignItems: "center" } }, toolModeBtn, skillBtnEl)
      ),
      historyEl,
      threadEl,
      el("div", { class: "agp-composer" },
        textareaEl,
        el("div", { class: "agp-composer-foot" },
          el("span", { class: "muted", style: { fontSize: "11px" } }, "Enter 发送 · Shift+Enter 换行"),
          sendBtnEl
        )
      )
    );

    hostEl.appendChild(rootEl);
    subscribeEvents();
    renderThread();
    syncSendBtn();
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
    focus: () => textareaEl?.focus(),
  };
}
