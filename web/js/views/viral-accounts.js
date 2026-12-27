import { api, clear, closeModal, confirmModal, el, inkFeedback, openURL, showModal, toast, viralCoverImg } from "../api.js";

const LEARN_TAG_OPTIONS = ["学封面", "学钩子", "学选题", "学变现", "学分镜"];

const PLATFORM_LABELS = {
  xiaohongshu: { label: "小红书", tone: "xhs" },
  douyin: { label: "抖音", tone: "dy" },
  wechat_article: { label: "公众号", tone: "wx" },
  wechat_channels: { label: "视频号", tone: "sph" },
  x_article: { label: "X / Twitter", tone: "x" },
  bilibili: { label: "B站", tone: "bili" },
  youtube: { label: "YouTube", tone: "yt" },
  rss: { label: "RSS", tone: "rss" },
};

function platMeta(id) {
  return PLATFORM_LABELS[id] || { label: id || "其他", tone: "other" };
}

function fmtShortNum(n) {
  const v = Number(n || 0);
  if (!Number.isFinite(v) || v <= 0) return "0";
  if (v >= 10000) return `${(v / 10000).toFixed(v >= 100000 ? 0 : 1)}万`;
  return String(Math.round(v));
}

function fmtFollowersOrDash(n) {
  const v = Number(n || 0);
  if (!Number.isFinite(v) || v <= 0) return "—";
  return fmtShortNum(v);
}

function formatDistinctHandle(handle, displayName) {
  const raw = String(handle || "").trim().replace(/^@+/, "").trim();
  if (!raw) return "";
  const normName = String(displayName || "").trim().replace(/^@+/, "").trim().toLowerCase();
  if (normName && raw.toLowerCase() === normName) return "";
  return `@${raw}`;
}

function formatAutoBindFeedback({ created = 0, updated = 0, boundCount = 0, platformLabel = "" } = {}) {
  if (platformLabel) {
    return `已绑定 ${platformLabel} 主号`;
  }
  const total = boundCount > 0 ? boundCount : (created + updated);
  if (created > 0 && total > 0) {
    return `已绑定 ${total} 个主号（新增 ${created}）`;
  }
  if (updated > 0) {
    return `已更新 ${updated} 个主号信息`;
  }
  return "已全部绑定为主号";
}

function makeOptionalAvatar(url, altText, className, width = 120) {
  const src = viralCoverImg(url, width);
  if (!src) return null;
  return el("img", {
    class: className,
    src,
    alt: altText || "",
    loading: "lazy",
    "data-local-fallback": "1",
    onError: (e) => {
      e.currentTarget.remove();
    },
  });
}

function fmtAgo(iso) {
  const ms = Date.parse(iso || "");
  if (!Number.isFinite(ms)) return "尚未抓取";
  const min = Math.max(0, Math.round((Date.now() - ms) / 60000));
  if (min < 2) return "刚刚";
  if (min < 60) return `${min} 分钟前`;
  const h = Math.round(min / 60);
  if (h < 24) return `${h} 小时前`;
  const d = Math.round(h / 24);
  if (d < 30) return `${d} 天前`;
  return String(iso).slice(0, 10);
}

let activeLearnPopoverCloser = null;

function openLearnTagPopover(anchorBtn, acc, onToggleTag) {
  if (activeLearnPopoverCloser) {
    const prev = activeLearnPopoverCloser;
    activeLearnPopoverCloser = null;
    prev();
  }
  const curTags = new Set(Array.isArray(acc.learnTags) ? acc.learnTags : []);
  const pop = el("div", {
    class: "va-learn-popover",
    role: "dialog",
    "aria-label": "标记学习维度",
  });

  const paintOptions = () => {
    clear(pop);
    pop.append(
      el("div", { class: "va-learn-popover-title" }, "选择要借鉴的维度"),
      ...LEARN_TAG_OPTIONS.map((tag) => {
        const active = curTags.has(tag);
        return el("button", {
          type: "button",
          class: "va-learn-opt" + (active ? " is-active" : ""),
          onClick: (ev) => {
            ev.stopPropagation();
            if (curTags.has(tag)) curTags.delete(tag);
            else curTags.add(tag);
            paintOptions();
            onToggleTag(Array.from(curTags));
          },
        },
          el("span", null, tag),
          el("span", { "aria-hidden": "true" }, active ? "✓" : "")
        );
      })
    );
  };

  const closePop = () => {
    if (pop.parentNode) pop.parentNode.removeChild(pop);
    document.removeEventListener("pointerdown", onDocPointer, true);
    document.removeEventListener("keydown", onDocKey, true);
    window.removeEventListener("scroll", onScrollOrResize, true);
    window.removeEventListener("resize", onScrollOrResize);
    if (activeLearnPopoverCloser === closePop) activeLearnPopoverCloser = null;
  };
  const onDocPointer = (ev) => {
    if (!anchorBtn.isConnected) { closePop(); return; }
    if (!pop.contains(ev.target) && !anchorBtn.contains(ev.target)) closePop();
  };
  const onDocKey = (ev) => {
    if (ev.key === "Escape") closePop();
  };
  const onScrollOrResize = () => closePop();

  paintOptions();
  document.body.appendChild(pop);
  const rect = anchorBtn.getBoundingClientRect();
  const vw = window.innerWidth || document.documentElement.clientWidth || 1080;
  const vh = window.innerHeight || document.documentElement.clientHeight || 760;
  const pw = pop.offsetWidth || 172;
  const ph = pop.offsetHeight || 196;
  const left = Math.max(8, Math.min(vw - pw - 8, rect.left));
  const top = (rect.bottom + ph + 8 > vh && rect.top - ph - 6 > 8)
    ? rect.top - ph - 6
    : rect.bottom + 6;
  pop.style.left = `${Math.round(left)}px`;
  pop.style.top = `${Math.round(top)}px`;

  activeLearnPopoverCloser = closePop;
  document.addEventListener("pointerdown", onDocPointer, true);
  document.addEventListener("keydown", onDocKey, true);
  window.addEventListener("scroll", onScrollOrResize, true);
  window.addEventListener("resize", onScrollOrResize);
}

let radarAIGroupingInFlight = false;

/**
 * Shared Radar AI Auto-Group preview & apply modal (#864, #926).
 * Reusable from both the Radar filter bar and the Benchmark Accounts workbench.
 */
export async function openRadarAIGroupModal({ summary = null, accounts = null, onApplied = null } = {}) {
  if (radarAIGroupingInFlight) return;
  radarAIGroupingInFlight = true;
  try {
    let resolvedSummary = summary;
    let resolvedAccounts = Array.isArray(accounts) ? accounts : null;
    if (!resolvedSummary || !resolvedAccounts) {
      try {
        const dash = await api("GET", "/api/viral/accounts/dashboard");
        if (!resolvedAccounts) {
          resolvedAccounts = Array.isArray(dash?.accounts) ? dash.accounts : [];
        }
        if (!resolvedSummary) {
          resolvedSummary = dash?.summary || {
            total: resolvedAccounts.length,
            ungrouped: resolvedAccounts.filter((a) => String(a.group || "").trim() === "").length,
          };
        }
      } catch (err) {
        toast(err?.message || "加载对标号列表失败");
        return;
      }
    }
    const total = Number(resolvedSummary?.total || 0);
    const ungrouped = Number(resolvedSummary?.ungrouped || 0);
    if (total === 0) {
      toast("还没有添加对标号，先添加一个对标号再分组");
      return;
    }

    const onlyUngrouped = ungrouped > 0;
    const body = el("div", { class: "col", style: { gap: "10px" } },
      el("div", { class: "muted", style: { fontSize: "13px" } },
        onlyUngrouped
          ? `正在分析 ${ungrouped} 个未分组对标号的近期作品标题，生成赛道分组建议…`
          : `正在分析全部 ${total} 个对标号的近期作品标题，重新梳理赛道分组…`
      )
    );
    const applyBtn = el("button", { type: "button", class: "btn btn-primary", disabled: true }, "确认应用分组");
    showModal("✨ AI 一键自动分组预览", body, [
      el("button", { type: "button", class: "btn", onClick: () => closeModal() }, "取消"),
      applyBtn,
    ]);

    try {
      const res = await api("POST", "/api/viral/radar/accounts/ai-group", {
        onlyUngrouped,
        apply: false,
      });
      const groups = Array.isArray(res?.groups) ? res.groups : [];
      clear(body);
      if (!groups.length) {
        body.append(el("div", { class: "muted" }, "AI 未生成有效分组建议，请先确认对标号已抓到内容或手动分组。"));
        return;
      }
      const accById = new Map((resolvedAccounts || []).map((a) => [a.id, a]));
      const draftAssignments = groups.map((g) => ({
        group: g.group,
        accountIds: [...(g.accountIds || [])],
        reason: g.reason || "",
        enabled: true,
      }));
      body.append(
        el("p", { class: "muted", style: { margin: 0, fontSize: "12.5px" } },
          `已生成 ${draftAssignments.length} 个赛道分组建议，确认无误后点击「确认应用分组」一键落盘（可先改组名或取消勾选）：`
        ),
        ...draftAssignments.map((grp) => {
          const nameInp = el("input", {
            type: "text",
            class: "input",
            value: grp.group,
            style: { width: "160px", height: "30px", fontSize: "12.5px", fontWeight: "700" },
            onInput: (e) => { grp.group = e.target.value; },
          });
          const chk = el("input", {
            type: "checkbox",
            checked: true,
            onChange: (e) => { grp.enabled = Boolean(e.target.checked); },
          });
          return el("div", { class: "va-ai-grp-card" },
            el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } },
              chk,
              nameInp,
              el("span", { class: "muted", style: { fontSize: "11.5px" } }, `${grp.accountIds.length} 个账号`),
              grp.reason ? el("span", { class: "muted", style: { fontSize: "11.5px" } }, `· ${grp.reason}`) : null
            ),
            el("div", { class: "row", style: { gap: "5px", flexWrap: "wrap", marginTop: "6px" } },
              ...grp.accountIds.map((id) => {
                const a = accById.get(id);
                return el("span", { class: "va-mini-tag" }, a ? `${platMeta(a.platform).label} · ${a.name || a.platformUserId}` : id);
              })
            )
          );
        })
      );
      applyBtn.disabled = false;
      applyBtn.onclick = async () => {
        const active = draftAssignments.filter((g) => g.enabled && String(g.group || "").trim());
        if (!active.length) return toast("请至少保留一个分组");
        applyBtn.disabled = true;
        applyBtn.textContent = "应用中…";
        try {
          const ap = await api("POST", "/api/viral/radar/accounts/ai-group", {
            apply: true,
            assignments: active.map((g) => ({ group: g.group.trim(), accountIds: g.accountIds })),
          });
          closeModal();
          inkFeedback(`已完成 ${ap?.applied || 0} 个对标号自动分组`, { tone: "seal" });
          if (typeof onApplied === "function") await onApplied(ap);
        } catch (err) {
          toast(err?.message || "应用分组失败");
          applyBtn.disabled = false;
          applyBtn.textContent = "确认应用分组";
        }
      };
    } catch (err) {
      clear(body);
      body.append(el("div", { class: "vr-cloud-err" }, err?.message || "AI 自动分组失败"));
    }
  } finally {
    radarAIGroupingInFlight = false;
  }
}

/**
 * Independent Account Management Workbench (#864, #917):
 * - Sub-tab 1: 📡 对标号工作台 (persistent IME-safe search, group tree, AI auto-group dry-run, platform-level login repair, batch actions, collapsed learnTags, notes)
 * - Sub-tab 2: 👤 我的创作账号 & 平台连接 (7-platform connection matrix + self-accounts binding)
 */
export function createViralAccountsController({
  onOpenAddModal,
  onInspectAccountPosts,
  onTriggerSync,
  onDataChanged,
  onCountChange,
} = {}) {
  const st = {
    subTab: "benchmark", // benchmark | self
    loading: false,
    loaded: false,
    error: "",
    accounts: [],
    groups: [],
    platforms: [],
    detectedSelfAccounts: [],
    summary: { total: 0, ungrouped: 0, issueCount: 0, selfCount: 0, clipperOnline: false, publisherOnline: false },
    groupFilter: "all", // all | ungrouped | <groupName>
    search: "",
    selectedIds: new Set(),
    checkingAuth: false,
    autoDetecting: false,
    bindingPlatform: "",
  };

  let mountHost = null;

  // Persistent DOM shell refs to keep search input mounted & IME-safe without losing focus (#917)
  let shellWrap = null;
  let subTabsEl = null;
  let contentSlotEl = null;
  let benchRootEl = null;
  let repairSlotEl = null;
  let sideSlotEl = null;
  let searchInpEl = null;
  let selectAllBtnEl = null;
  let batchSlotEl = null;
  let cardsSlotEl = null;
  let isComposing = false;

  function captureScroll() {
    const mainEl = mountHost?.closest("main") || document.getElementById("main");
    return mainEl ? { el: mainEl, top: mainEl.scrollTop } : null;
  }

  function restoreScroll(snap) {
    if (!snap || !snap.el || !snap.el.isConnected) return;
    snap.el.scrollTop = snap.top;
  }

  async function loadDashboard(hostEl) {
    mountHost = hostEl || mountHost;
    if (!st.loaded) st.loading = true;
    st.error = "";
    render();
    try {
      const res = await api("GET", "/api/viral/accounts/dashboard");
      st.accounts = Array.isArray(res?.accounts) ? res.accounts : [];
      st.groups = Array.isArray(res?.groups) ? res.groups : [];
      st.platforms = Array.isArray(res?.platforms) ? res.platforms : [];
      st.detectedSelfAccounts = Array.isArray(res?.detectedSelfAccounts) ? res.detectedSelfAccounts : [];
      st.summary = res?.summary || st.summary;
      st.loaded = true;
      st.loading = false;
      const alive = new Set(st.accounts.map((a) => a.id));
      for (const id of Array.from(st.selectedIds)) {
        if (!alive.has(id)) st.selectedIds.delete(id);
      }
      if (typeof onCountChange === "function") {
        onCountChange(Number(st.summary.issueCount || 0), Number(st.summary.total || 0));
      }
      render();
    } catch (err) {
      st.loading = false;
      st.error = err?.message || "加载账号管理面板失败";
      render();
    }
  }

  async function patchAccount(acc, patch, msg = "已保存") {
    try {
      const res = await api("PATCH", `/api/viral/radar/accounts/${encodeURIComponent(acc.id)}`, patch);
      if (res?.account) Object.assign(acc, res.account);
      inkFeedback(msg, { tone: "seal" });
      await loadDashboard();
      if (typeof onDataChanged === "function") void onDataChanged();
    } catch (err) {
      toast(err?.message || "更新失败");
    }
  }

  async function runBatch(action, extra = {}) {
    const ids = Array.from(st.selectedIds);
    if (!ids.length) return toast("请先勾选至少 1 个对标号");
    if (action === "delete") {
      const ok = await confirmModal(`确定删除选中的 ${ids.length} 个对标号及其雷达动态吗？（已收入爆款库的内容不受影响）`, {
        okText: "确认删除",
        danger: true,
      });
      if (!ok) return;
    }
    try {
      await api("POST", "/api/viral/radar/accounts/batch", { ids, action, ...extra });
      if (action === "delete") st.selectedIds.clear();
      const label = {
        set_group: "已批量更新分组",
        set_enabled: extra.enabled ? "已批量恢复巡检" : "已批量暂停巡检",
        delete: "已批量删除对标号",
        sync: "已发起批量巡检",
      }[action] || "批量操作完成";
      inkFeedback(label, { tone: "seal" });
      await loadDashboard();
      if (typeof onDataChanged === "function") void onDataChanged();
    } catch (err) {
      toast(err?.message || "批量操作失败");
    }
  }

  function filteredAccounts() {
    const q = st.search.trim().toLowerCase();
    return st.accounts.filter((a) => {
      if (st.groupFilter === "ungrouped" && String(a.group || "").trim() !== "") return false;
      if (st.groupFilter !== "all" && st.groupFilter !== "ungrouped" && a.group !== st.groupFilter) return false;
      if (q) {
        const hay = `${a.name || ""} ${a.platformUserId || ""} ${a.group || ""} ${a.notes || ""} ${(a.learnTags || []).join(" ")}`.toLowerCase();
        if (!hay.includes(q)) return false;
      }
      return true;
    });
  }

  function ensureShell() {
    if (!mountHost || !mountHost.isConnected) return false;
    if (shellWrap && shellWrap.parentElement === mountHost) return true;
    clear(mountHost);
    subTabsEl = el("div", { class: "va-subtabs" });
    contentSlotEl = el("div", { class: "col", style: { gap: "10px" } });
    shellWrap = el("div", { class: "va-wrap" }, subTabsEl, contentSlotEl);
    mountHost.append(shellWrap);
    benchRootEl = null;
    return true;
  }

  function ensureBenchmarkShell() {
    if (benchRootEl && benchRootEl.parentElement === contentSlotEl) return;
    clear(contentSlotEl);
    repairSlotEl = el("div", { class: "col", style: { gap: "8px" } });
    sideSlotEl = el("aside", { class: "va-side" });

    searchInpEl = el("input", {
      type: "search",
      class: "input",
      placeholder: "搜博主名、分组、备注或学习维度…",
      value: st.search,
      style: { flex: "1 1 220px", maxWidth: "340px", height: "32px", fontSize: "12.5px" },
    });
    searchInpEl.addEventListener("compositionstart", () => { isComposing = true; });
    searchInpEl.addEventListener("compositionend", () => {
      isComposing = false;
      st.search = searchInpEl.value;
      updateBenchmarkListOnly();
    });
    searchInpEl.addEventListener("input", (e) => {
      if (e.isComposing || isComposing) return;
      st.search = searchInpEl.value;
      updateBenchmarkListOnly();
    });
    searchInpEl.addEventListener("keydown", (e) => {
      if (e.isComposing || isComposing || e.keyCode === 229) return;
      if (e.key === "Escape" && searchInpEl.value) {
        e.preventDefault();
        searchInpEl.value = "";
        st.search = "";
        updateBenchmarkListOnly();
      }
    });

    selectAllBtnEl = el("button", {
      type: "button",
      class: "btn btn-sm",
      onClick: () => {
        const visible = filteredAccounts();
        if (visible.length && visible.every((a) => st.selectedIds.has(a.id))) {
          for (const a of visible) st.selectedIds.delete(a.id);
        } else {
          for (const a of visible) st.selectedIds.add(a.id);
        }
        updateBenchmarkListOnly();
      },
    }, "全选当前");

    const toolbar = el("div", { class: "va-toolbar" },
      searchInpEl,
      el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
        selectAllBtnEl,
        el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          onClick: () => onOpenAddModal?.(),
        }, "＋ 添加对标号")
      )
    );

    batchSlotEl = el("div", { class: "col" });
    cardsSlotEl = el("div", { class: "va-cards" });
    const main = el("div", { class: "va-main" }, toolbar, batchSlotEl, cardsSlotEl);
    benchRootEl = el("div", { class: "col", style: { gap: "10px" } },
      repairSlotEl,
      el("div", { class: "va-layout" }, sideSlotEl, main)
    );
    contentSlotEl.append(benchRootEl);
  }

  function updateBenchmarkListOnly() {
    if (!benchRootEl || !benchRootEl.isConnected) return;
    const scrollSnap = captureScroll();
    const visible = filteredAccounts();

    if (selectAllBtnEl) {
      selectAllBtnEl.textContent = (visible.length && visible.every((a) => st.selectedIds.has(a.id)))
        ? "取消全选"
        : "全选当前";
    }

    clear(batchSlotEl);
    if (st.selectedIds.size > 0) {
      const grpInp = el("input", {
        type: "text",
        class: "input",
        placeholder: "输入目标分组名…",
        style: { width: "140px", height: "28px", fontSize: "12px" },
      });
      batchSlotEl.append(
        el("div", { class: "va-batch-bar" },
          el("strong", { style: { fontSize: "12.5px" } }, `已选 ${st.selectedIds.size} 个`),
          grpInp,
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => void runBatch("set_group", { group: grpInp.value.trim() }),
          }, "批量归组"),
          el("button", { type: "button", class: "btn btn-sm", onClick: () => void runBatch("set_enabled", { enabled: false }) }, "批量暂停"),
          el("button", { type: "button", class: "btn btn-sm", onClick: () => void runBatch("set_enabled", { enabled: true }) }, "批量恢复"),
          el("button", { type: "button", class: "btn btn-sm", onClick: () => void runBatch("sync") }, "↻ 批量巡检"),
          el("button", { type: "button", class: "btn btn-sm", style: { color: "#a9321f" }, onClick: () => void runBatch("delete") }, "批量删除")
        )
      );
    }

    clear(cardsSlotEl);
    if (!visible.length) {
      cardsSlotEl.append(el("div", { class: "vr-rank-empty muted" }, "当前筛选下暂无对标账号"));
      restoreScroll(scrollSnap);
      return;
    }

    for (const a of visible) {
      const pm = platMeta(a.platform);
      const isRisk = a.status === "risk_control";
      const isNeedsLogin = a.status === "needs_login";
      const isTransient = a.status === "transient";
      const isHardErr = a.status === "error";
      const isErr = isRisk || isNeedsLogin || isHardErr;
      const isIssue = isErr || isTransient;
      const checked = st.selectedIds.has(a.id);
      const statusText = isRisk
        ? "🛡 触发验证/限流"
        : (isNeedsLogin
          ? "🔑 未登录/游客态"
          : (isTransient
            ? "⏳ 暂未就绪/待重试"
            : (isHardErr
              ? "⚠ 异常"
              : (a.enabled ? "运行中" : "已暂停"))));
      const statusCls = isErr ? "is-err" : ((isTransient || !a.enabled) ? "is-paused" : "is-ok");

      const ava = a.avatarUrl
        ? el("img", {
            class: "va-ava",
            src: viralCoverImg(a.avatarUrl, 520),
            alt: a.name || "",
            loading: "lazy",
            "data-local-fallback": "1",
            onError: (e) => e.currentTarget.replaceWith(el("span", { class: "va-ava-fb" }, String(a.name || "号").slice(0, 1))),
          })
        : el("span", { class: "va-ava-fb" }, String(a.name || "号").slice(0, 1));

      const activeTags = (Array.isArray(a.learnTags) ? a.learnTags : []).filter((t) => LEARN_TAG_OPTIONS.includes(t));
      const addTagBtn = el("button", {
        type: "button",
        class: "va-learn-add-btn",
        title: "标记或调整要向该对标号学习的维度",
        onClick: (ev) => {
          ev.stopPropagation();
          openLearnTagPopover(ev.currentTarget, a, (nextTags) => {
            a.learnTags = nextTags;
            void patchAccount(a, { learnTags: nextTags }, "已更新学习维度");
          });
        },
      }, activeTags.length > 0 ? "＋ 调整维度" : "＋ 标记学习维度");

      const noteBtn = el("button", {
        type: "button",
        class: "btn-link",
        style: { fontSize: "11.5px" },
        onClick: () => {
          const ni = el("textarea", {
            class: "input",
            rows: 3,
            value: a.notes || "",
            placeholder: "记下这个号值得借鉴的套路、标题公式或变现方式…",
            style: { width: "100%" },
          });
          showModal(`编辑备注 · ${a.name || a.platformUserId}`, el("div", { class: "col", style: { gap: "8px" } }, ni), [
            el("button", { type: "button", class: "btn", onClick: () => closeModal() }, "取消"),
            el("button", {
              type: "button",
              class: "btn btn-primary",
              onClick: async () => {
                closeModal();
                await patchAccount(a, { notes: ni.value }, "备注已保存");
              },
            }, "保存备注"),
          ]);
        },
      }, a.notes ? `📝 ${a.notes.slice(0, 26)}${a.notes.length > 26 ? "…" : ""}` : "＋ 添加对标备注");

      cardsSlotEl.append(
        el("article", { class: "va-card" + (isErr ? " is-err" : "") + (checked ? " is-selected" : "") },
          el("div", { class: "va-card-head" },
            el("div", { class: "row", style: { gap: "8px", alignItems: "center", minWidth: 0 } },
              el("input", {
                type: "checkbox",
                checked,
                "aria-label": `选择 ${a.name || a.id}`,
                onChange: (e) => {
                  if (e.target.checked) st.selectedIds.add(a.id);
                  else st.selectedIds.delete(a.id);
                  updateBenchmarkListOnly();
                },
              }),
              ava,
              el("div", { class: "col", style: { gap: "2px", minWidth: 0 } },
                el("div", { class: "row", style: { gap: "5px", alignItems: "center", flexWrap: "wrap" } },
                  el("strong", { class: "va-name" }, a.name || a.platformUserId || "未命名账号"),
                  el("span", { class: `vr-plat-badge is-${pm.tone}`, style: { position: "static" } }, pm.label),
                  a.isSelf ? el("span", { class: "va-self-pill" }, "我的主号") : null,
                  el("span", { class: `va-status-pill ${statusCls}` }, statusText),
                  a.group ? el("span", { class: "va-mini-tag" }, a.group) : el("span", { class: "va-mini-tag is-dim" }, "未分组")
                ),
                el("span", { class: "muted", style: { fontSize: "11.5px" } },
                  `${a.engine === "cloud" ? "☁ 云端按需" : (a.engine === "direct" ? "⚡ 本地直连" : "🧩 捕手巡检")} · 最近更新 ${fmtAgo(a.latestPostAt || a.lastCheckedAt)}`
                )
              )
            ),
            el("div", { class: "row", style: { gap: "5px", flexWrap: "wrap", flexShrink: 0 } },
              el("button", { type: "button", class: "btn btn-sm", onClick: () => onInspectAccountPosts?.(a.id) }, "看作品"),
              el("button", { type: "button", class: "btn btn-sm", onClick: () => onTriggerSync?.(a.id, a.platform) }, "↻ 巡检"),
              el("button", {
                type: "button",
                class: "btn btn-sm" + (a.isSelf ? " is-active" : ""),
                title: "设为「我的主号」后，已发作品表现会自动回流给选题主编当真实反馈",
                onClick: () => void patchAccount(a, { isSelf: !a.isSelf }, a.isSelf ? "已取消主号标记" : "已设为我的主号"),
              }, a.isSelf ? "★ 主号" : "☆ 主号")
            )
          ),
          el("div", { class: "va-metrics-grid" },
            el("div", { class: "va-metric" }, el("span", { class: "muted" }, "粉丝"), el("strong", null, fmtFollowersOrDash(a.followers))),
            el("div", { class: "va-metric" }, el("span", { class: "muted" }, "作品"), el("strong", null, String(a.postCount || 0))),
            el("div", { class: "va-metric" }, el("span", { class: "muted" }, "互动中位数"), el("strong", null, fmtShortNum(a.baselineEngagement))),
            el("div", { class: "va-metric" },
              el("span", { class: "muted" }, "爆款率 (≥2×)"),
              el("strong", { style: { color: a.outlierRate >= 15 ? "#c84b31" : "inherit" } }, `${Number(a.outlierRate || 0).toFixed(1)}% (${a.outlierCount || 0})`)
            )
          ),
          el("div", { class: "va-learn-row" },
            activeTags.length > 0
              ? el("span", { class: "muted", style: { fontSize: "11.5px", flexShrink: 0 } }, "学什么：")
              : null,
            ...activeTags.map((tag) => el("button", {
              type: "button",
              class: "va-learn-chip is-active",
              title: `点击移除「${tag}」`,
              onClick: () => {
                const next = activeTags.filter((t) => t !== tag);
                void patchAccount(a, { learnTags: next }, "已更新学习维度");
              },
            }, `${tag} ×`)),
            addTagBtn
          ),
          isIssue && a.lastError
            ? el("div", { style: { fontSize: "11.5px", color: isErr ? "#9e3820" : "var(--ink-muted)", lineHeight: "1.4" } }, String(a.lastError))
            : null,
          el("div", { class: "va-note-row" }, noteBtn)
        )
      );
    }
    restoreScroll(scrollSnap);
  }

  function renderBenchmarkPane() {
    ensureBenchmarkShell();

    // Sync search input only when user isn't actively typing/composing
    if (searchInpEl && !isComposing && document.activeElement !== searchInpEl && searchInpEl.value !== st.search) {
      searchInpEl.value = st.search;
    }

    // 1. Platform-grouped honest repair banners (risk_control / needs_login / transient / error kept separate)
    clear(repairSlotEl);
    const repairNodes = [];
    for (const p of st.platforms) {
      const riskCnt = Number(p.riskControlCount || 0);
      const loginCnt = Number(p.needsLoginCount || 0);
      const transCnt = Number(p.transientCount || 0);
      const errCnt = Number(p.errorCount || 0);
      const isRiskPaused = Boolean(p.pausedUntil) && (!p.pauseKind || p.pauseKind === "risk_control");

      if (riskCnt > 0 || isRiskPaused) {
        const title = riskCnt > 0
          ? `🛡 ${p.label} · ${riskCnt} 个账号触发验证/限流`
          : `🛡 ${p.label}触发验证/限流，已暂停后台巡检`;
        repairNodes.push(el("div", { class: "va-repair-banner" },
          el("div", { class: "col", style: { gap: "2px", minWidth: 0 } },
            el("strong", { style: { fontSize: "13px", color: "#9e3820" } }, title),
            el("span", { class: "muted", style: { fontSize: "12px" } },
              String(p.pauseReason || "").trim() || `请在 Chrome 正常浏览 ${p.label} 过一次安全验证后再点击「恢复巡检」（并非未登录）。`
            )
          ),
          el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", flexShrink: 0 } },
            p.loginUrl
              ? el("button", { type: "button", class: "btn btn-sm", onClick: () => openURL(p.loginUrl) }, `打开 ${p.label} ↗`)
              : null,
            el("button", {
              type: "button",
              class: "btn btn-sm btn-primary",
              onClick: async () => {
                try {
                  await api("POST", "/api/viral/radar/guard/resume", { platform: p.id });
                  inkFeedback(`已恢复 ${p.label} 巡检`, { tone: "seal" });
                  await loadDashboard();
                  if (typeof onDataChanged === "function") void onDataChanged();
                } catch (err) {
                  toast(err?.message || "恢复失败");
                }
              },
            }, "✓ 我已过验证，恢复巡检")
          )
        ));
      }

      if (loginCnt > 0) {
        const loginIds = Array.isArray(p.needsLoginOnlyIds) && p.needsLoginOnlyIds.length
          ? p.needsLoginOnlyIds
          : (p.needsLoginIds || []);
        repairNodes.push(el("div", { class: "va-repair-banner" },
          el("div", { class: "col", style: { gap: "2px", minWidth: 0 } },
            el("strong", { style: { fontSize: "13px", color: "#9e3820" } },
              `🔑 ${p.label} · ${loginCnt} 个账号未登录/游客态`
            ),
            el("span", { class: "muted", style: { fontSize: "12px" } },
              `请在 Chrome 打开 ${p.label} 确认登录；登录后后台会自动检测并恢复，也可点右侧手动复检。`
            )
          ),
          el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", flexShrink: 0 } },
            p.loginUrl
              ? el("button", { type: "button", class: "btn btn-sm", onClick: () => openURL(p.loginUrl) }, `打开 ${p.label} ↗`)
              : null,
            el("button", {
              type: "button",
              class: "btn btn-sm btn-primary",
              onClick: async () => {
                try {
                  await api("POST", "/api/viral/radar/accounts/batch", {
                    ids: loginIds,
                    action: "sync",
                    resumeGuard: false,
                  });
                  inkFeedback(`已复检 ${p.label} ${loginCnt} 个账号`, { tone: "seal" });
                  await loadDashboard();
                  if (typeof onDataChanged === "function") void onDataChanged();
                } catch (err) {
                  toast(err?.message || "复检失败");
                }
              },
            }, `✓ 我已登录，复检 ${loginCnt} 个号`)
          )
        ));
      }

      if (transCnt > 0) {
        repairNodes.push(el("div", { class: "va-repair-banner" },
          el("div", { class: "col", style: { gap: "2px", minWidth: 0 } },
            el("strong", { style: { fontSize: "13px", color: "var(--ink)" } },
              `⏳ ${p.label} · ${transCnt} 个账号暂未就绪/待重试`
            ),
            el("span", { class: "muted", style: { fontSize: "12px" } },
              "页面超时、404 或未完成加载（并非未登录），后台会按退避节奏自动重试。"
            )
          ),
          el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", flexShrink: 0 } },
            el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: async () => {
                try {
                  await api("POST", "/api/viral/radar/accounts/batch", {
                    ids: p.transientIds || [],
                    action: "sync",
                    resumeGuard: false,
                  });
                  inkFeedback(`已重试 ${p.label} ${transCnt} 个账号`, { tone: "seal" });
                  await loadDashboard();
                  if (typeof onDataChanged === "function") void onDataChanged();
                } catch (err) {
                  toast(err?.message || "重试失败");
                }
              },
            }, `↻ 立即重试 (${transCnt})`)
          )
        ));
      }

      if (errCnt > 0) {
        repairNodes.push(el("div", { class: "va-repair-banner" },
          el("div", { class: "col", style: { gap: "2px", minWidth: 0 } },
            el("strong", { style: { fontSize: "13px", color: "#9e3820" } },
              `⚠ ${p.label} · ${errCnt} 个账号巡检异常`
            ),
            el("span", { class: "muted", style: { fontSize: "12px" } },
              "上次巡检返回错误，可打开平台检查主页链接或稍后重试。"
            )
          ),
          el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", flexShrink: 0 } },
            p.loginUrl
              ? el("button", { type: "button", class: "btn btn-sm", onClick: () => openURL(p.loginUrl) }, `打开 ${p.label} ↗`)
              : null,
            el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: async () => {
                try {
                  await api("POST", "/api/viral/radar/accounts/batch", {
                    ids: p.errorIds || p.needsLoginIds || [],
                    action: "sync",
                    resumeGuard: false,
                  });
                  inkFeedback(`已重试 ${p.label} ${errCnt} 个账号`, { tone: "seal" });
                  await loadDashboard();
                  if (typeof onDataChanged === "function") void onDataChanged();
                } catch (err) {
                  toast(err?.message || "重试失败");
                }
              },
            }, `↻ 重试 ${errCnt} 个号`)
          )
        ));
      }
    }
    if (repairNodes.length > 0) {
      repairSlotEl.append(el("div", { class: "va-repair-stack" }, ...repairNodes));
    }

    // 2. Left group tree
    clear(sideSlotEl);
    sideSlotEl.append(
      el("div", { class: "va-side-title" }, "赛道分组"),
      el("button", {
        type: "button",
        class: "va-grp-btn" + (st.groupFilter === "all" ? " is-active" : ""),
        onClick: () => { st.groupFilter = "all"; renderBenchmarkPane(); },
      }, el("span", null, "全部对标号"), el("span", { class: "va-grp-cnt" }, String(st.summary.total))),
      el("button", {
        type: "button",
        class: "va-grp-btn" + (st.groupFilter === "ungrouped" ? " is-active" : ""),
        onClick: () => { st.groupFilter = "ungrouped"; renderBenchmarkPane(); },
      }, el("span", null, "未分组"), el("span", { class: "va-grp-cnt" + (st.summary.ungrouped > 0 ? " is-warn" : "") }, String(st.summary.ungrouped))),
      ...st.groups.map((g) => el("button", {
        type: "button",
        class: "va-grp-btn" + (st.groupFilter === g.name ? " is-active" : ""),
        onClick: () => { st.groupFilter = g.name; renderBenchmarkPane(); },
      }, el("span", null, g.name), el("span", { class: "va-grp-cnt" }, String(g.count)))),
      el("div", { class: "va-side-foot" },
        el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          style: { width: "100%" },
          onClick: () => void openRadarAIGroupModal({
            summary: st.summary,
            accounts: st.accounts,
            onApplied: async () => {
              await loadDashboard();
              if (typeof onDataChanged === "function") void onDataChanged();
            },
          }),
        }, "✨ AI 一键自动分组")
      )
    );

    // 3. Right cards & batch bar
    updateBenchmarkListOnly();
  }

  async function runAutoDetectAll() {
    if (st.autoDetecting || st.bindingPlatform) return;
    st.autoDetecting = true;
    render();
    try {
      const res = await api("POST", "/api/viral/accounts/auto-detect", {
        refresh: true,
        autoBind: true,
      });
      await loadDashboard();
      if (typeof onDataChanged === "function") void onDataChanged();
      const detected = Array.isArray(res?.detected) ? res.detected : [];
      const created = Number(res?.createdCount || 0);
      const updated = Number(res?.updatedCount || 0);
      const alreadyBound = Number(res?.alreadyBoundCount || 0);
      const boundCount = Number(res?.boundCount || (created + updated + alreadyBound));
      if ((created + updated) > 0) {
        inkFeedback(formatAutoBindFeedback({ created, updated, boundCount }), { tone: "seal" });
      } else if (alreadyBound > 0) {
        inkFeedback("已登录账号均已绑定", { tone: "seal" });
      } else if (!res?.publisherOnline) {
        toast("多平台发布器未连接，请先在 Chrome 启用发布器插件，或点击「手动添加」");
      } else if (detected.length === 0) {
        toast("暂未检测到已登录的创作账号，请先在浏览器登录公众号 / 小红书 / 抖音 / X 后重试");
      } else {
        toast(res.message || "暂未检测到可自动绑定的账号，可点击「手动添加」");
      }
    } catch (err) {
      toast(err?.message || "自动识别账号失败");
    } finally {
      st.autoDetecting = false;
      render();
    }
  }

  async function bindDetectedPlatform(platformId, platformLabel = "") {
    const busyKey = platformId || "__all__";
    if (st.autoDetecting || st.bindingPlatform) return;
    st.bindingPlatform = busyKey;
    render();
    try {
      const payload = platformId
        ? { refresh: false, autoBind: true, platform: platformId }
        : { refresh: false, autoBind: true };
      const res = await api("POST", "/api/viral/accounts/auto-detect", payload);
      await loadDashboard();
      if (typeof onDataChanged === "function") void onDataChanged();
      const created = Number(res?.createdCount || 0);
      const updated = Number(res?.updatedCount || 0);
      const alreadyBound = Number(res?.alreadyBoundCount || 0);
      const boundCount = Number(res?.boundCount || (created + updated + alreadyBound));
      if ((created + updated) > 0) {
        inkFeedback(formatAutoBindFeedback({ created, updated, boundCount, platformLabel }), { tone: "seal" });
      } else if (alreadyBound > 0) {
        inkFeedback(platformLabel ? `${platformLabel}已绑定为主号` : "已登录账号均已绑定", { tone: "seal" });
      } else if (!res?.publisherOnline) {
        toast("多平台发布器未连接，请先在 Chrome 启用发布器插件，或点击「手动添加」");
      } else {
        toast(res.message || "暂未检测到可绑定的登录账号，请刷新登录态后重试");
      }
    } catch (err) {
      toast(err?.message || "绑定主号失败");
    } finally {
      st.bindingPlatform = "";
      render();
    }
  }

  function renderSelfPane() {
    const scrollSnap = captureScroll();
    benchRootEl = null;
    clear(contentSlotEl);

    const isBusy = st.autoDetecting || st.bindingPlatform !== "";

    const checkBtn = el("button", {
      type: "button",
      class: "btn btn-sm",
      disabled: st.checkingAuth,
      onClick: async () => {
        st.checkingAuth = true;
        render();
        try {
          await api("POST", "/api/publisher/check-auth", {});
          await loadDashboard();
          inkFeedback("已刷新平台登录态", { tone: "seal" });
        } catch (err) {
          toast(err?.message || "检测登录态失败");
        } finally {
          st.checkingAuth = false;
          render();
        }
      },
    }, st.checkingAuth ? "检测中…" : "↻ 立即检测登录态");

    const head = el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", flexWrap: "wrap", gap: "8px", marginBottom: "10px" } },
      el("div", { class: "col", style: { gap: "2px" } },
        el("strong", { style: { fontSize: "14px" } }, "7 大平台连接与登录态矩阵"),
        el("span", { class: "muted", style: { fontSize: "12px" } },
          `Chrome 灵感捕手：${st.summary.clipperOnline ? "● 在线" : "○ 未连接"} · 多平台发布器：${st.summary.publisherOnline ? "● 在线" : "○ 未连接"}`
        )
      ),
      checkBtn
    );

    const grid = el("div", { class: "va-plat-grid" },
      ...st.platforms.map((p) => {
        const pm = platMeta(p.id);
        const pubStatus = p.publisherKey
          ? (p.publisherLinked ? "发布未登录" : "发布器离线")
          : "仅采集";
        const riskCnt = Number(p.riskControlCount || 0);
        const loginCnt = Number(p.needsLoginCount || 0);
        const transCnt = Number(p.transientCount || 0);
        const errCnt = Number(p.errorCount || 0);
        const issueCnt = riskCnt + loginCnt + transCnt + errCnt;
        const issueParts = [];
        if (riskCnt > 0) issueParts.push(`🛡 ${riskCnt} 验证/限流`);
        if (loginCnt > 0) issueParts.push(`🔑 ${loginCnt} 未登录`);
        if (transCnt > 0) issueParts.push(`⏳ ${transCnt} 待重试`);
        if (errCnt > 0) issueParts.push(`⚠ ${errCnt} 异常`);
        const displayUser = String(p.publisherUser || "").trim() || "已登录";
        const handleText = formatDistinctHandle(p.publisherHandle, displayUser);
        const isThisBinding = st.bindingPlatform === p.id;
        const openTargetUrl = p.publisherProfileUrl || p.loginUrl || "";
        const openLoggedLabel = p.publisherProfileUrl ? "进入主页 ↗" : "打开后台 ↗";

        return el("div", { class: "va-plat-card" + (issueCnt > 0 ? " is-warn" : "") },
          el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center" } },
            el("span", { class: `vr-plat-badge is-${pm.tone}`, style: { position: "static" } }, p.label),
            el("span", { class: "muted", style: { fontSize: "11.5px" } },
              p.engine === "cloud" ? "☁ 云端接口" : (p.engine === "direct" ? "⚡ 客户端直连" : (p.clipperOnline ? "● 捕手在线" : "○ 待捕手连接"))
            )
          ),
          el("div", { class: "va-plat-stats" },
            el("span", null, `对标号 ${p.accountCount || 0}`),
            issueCnt > 0
              ? el("span", { class: "va-plat-state-err" }, issueParts.join(" · "))
              : el("span", { class: "va-plat-state-ok" }, "✓ 正常")
          ),
          p.publisherLogged
            ? el("div", { class: "va-plat-identity" },
                makeOptionalAvatar(p.publisherAvatar, displayUser, "va-plat-ava", 120),
                el("div", { class: "va-plat-user-meta" },
                  el("strong", { class: "va-plat-user", title: displayUser }, displayUser),
                  handleText ? el("span", { class: "va-plat-handle", title: handleText }, handleText) : null
                )
              )
            : el("div", { class: "muted", style: { fontSize: "11.5px" } }, pubStatus),
          p.publisherLogged
            ? el("div", { class: "va-plat-actions" },
                p.detectedBound
                  ? el("span", { class: "va-bound-pill" }, "✓ 已绑定为主号")
                  : el("button", {
                      type: "button",
                      class: "btn btn-sm va-bind-btn",
                      disabled: isBusy,
                      onClick: () => void bindDetectedPlatform(p.id, p.label),
                    }, isThisBinding ? "绑定中…" : "＋ 绑定为主号"),
                openTargetUrl
                  ? el("button", {
                      type: "button",
                      class: "va-plat-open-link",
                      onClick: () => openURL(openTargetUrl),
                    }, openLoggedLabel)
                  : null
              )
            : (p.loginUrl
                ? el("button", { type: "button", class: "btn btn-sm", style: { marginTop: "6px" }, onClick: () => openURL(p.loginUrl) }, "打开网页版登录 ↗")
                : null)
        );
      })
    );

    const unboundDetected = (Array.isArray(st.detectedSelfAccounts) ? st.detectedSelfAccounts : [])
      .filter((d) => d && d.bindable && !d.bound);

    const detectedBanner = unboundDetected.length > 0
      ? el("div", { class: "va-detected-banner" },
          el("div", { class: "va-detected-banner-main" },
            el("div", { class: "va-detected-banner-title" },
              `✨ 已从多平台发布器识别到 ${unboundDetected.length} 个已登录账号：`
            ),
            el("div", { class: "va-detected-chips" },
              ...unboundDetected.map((d) => {
                const pm = platMeta(d.platform);
                const chipName = String(d.username || "").trim() || formatDistinctHandle(d.handle, "") || "已登录账号";
                const chipHandle = formatDistinctHandle(d.handle, chipName);
                return el("span", { class: "va-detected-chip" },
                  makeOptionalAvatar(d.avatar, chipName, "va-detected-ava", 120),
                  el("span", { class: "va-detected-plat" }, d.label || pm.label),
                  el("strong", { class: "va-detected-name", title: chipName }, chipName),
                  chipHandle ? el("span", { class: "va-detected-handle", title: chipHandle }, chipHandle) : null
                );
              })
            )
          ),
          el("button", {
            type: "button",
            class: "btn btn-sm btn-primary",
            disabled: isBusy,
            onClick: () => void bindDetectedPlatform("", ""),
          }, st.bindingPlatform === "__all__" ? "绑定中…" : "一键全部绑定为主号")
        )
      : null;

    const selfAccounts = st.accounts.filter((a) => a.isSelf);
    const selfSection = el("div", { class: "va-self-section" },
      el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px", flexWrap: "wrap" } },
        el("div", { class: "col", style: { gap: "2px" } },
          el("strong", { style: { fontSize: "14px" } }, "我的创作主号（自动回流选题主编）"),
          el("span", { class: "muted", style: { fontSize: "12px" } }, "可自动识别多平台发布器中已登录的创作账号并一键绑定，已发作品的真实赞藏与爆款率会自动作为选题主编的实战正反例参考。")
        ),
        el("div", { class: "va-self-actions" },
          el("button", {
            type: "button",
            class: "btn btn-sm btn-primary",
            disabled: isBusy,
            onClick: () => void runAutoDetectAll(),
          }, st.autoDetecting ? "识别中…" : "✨ 自动识别我的账号"),
          el("button", {
            type: "button",
            class: "btn btn-sm",
            title: "手动添加抖音、视频号、B站、YouTube 等其他平台主页链接",
            onClick: () => onOpenAddModal?.(),
          }, "＋ 手动添加")
        )
      ),
      detectedBanner,
      selfAccounts.length
        ? el("div", { class: "va-cards", style: { marginTop: "10px" } },
            ...selfAccounts.map((a) => {
              const pm = platMeta(a.platform);
              const fanText = Number(a.followers || 0) > 0 ? `${fmtShortNum(a.followers)} 粉` : "粉丝 —";
              const displayName = a.name || a.platformUserId || "未命名账号";
              const handleText = formatDistinctHandle(a.handle, displayName);
              return el("div", { class: "va-card" },
                el("div", { class: "va-self-card-row" },
                  el("div", { class: "va-self-card-meta" },
                    makeOptionalAvatar(a.avatarUrl, displayName, "va-self-ava", 120),
                    el("div", { class: "va-self-card-body" },
                      el("div", { class: "va-self-card-top" },
                        el("span", { class: `vr-plat-badge is-${pm.tone}`, style: { position: "static", flexShrink: "0" } }, pm.label),
                        el("strong", { class: "va-self-name", title: displayName }, displayName)
                      ),
                      el("div", { class: "va-self-card-sub" },
                        handleText ? el("span", { class: "va-self-handle", title: handleText }, handleText) : null,
                        el("span", { class: "va-self-stats" }, `${fanText} · ${a.postCount || 0} 条`)
                      )
                    )
                  ),
                  el("button", { type: "button", class: "btn btn-sm va-self-unbind-btn", onClick: () => void patchAccount(a, { isSelf: false }, "已取消主号标记") }, "解除绑定")
                )
              );
            })
          )
        : el("div", { class: "vr-rank-empty muted", style: { marginTop: "10px" } },
            unboundDetected.length > 0
              ? "点击上方「一键全部绑定为主号」，即可立即同步已登录的创作账号；也可点击「＋ 手动添加」绑定其他平台。"
              : "尚未绑定主号。点击右上角「✨ 自动识别我的账号」一键识别已登录的公众号 / 小红书 / X（及检测抖音登录态），或点击「＋ 手动添加」绑定抖音 / 视频号 / B站 / YouTube。"
          )
    );

    contentSlotEl.append(head, grid, selfSection);
    restoreScroll(scrollSnap);
  }

  function render() {
    if (!ensureShell()) return;

    clear(subTabsEl);
    subTabsEl.append(
      el("button", {
        type: "button",
        class: "va-subtab" + (st.subTab === "benchmark" ? " is-active" : ""),
        onClick: () => {
          if (st.subTab === "benchmark") return;
          st.subTab = "benchmark";
          render();
        },
      }, `📡 对标号工作台 (${st.summary.total})`),
      el("button", {
        type: "button",
        class: "va-subtab" + (st.subTab === "self" ? " is-active" : ""),
        onClick: () => {
          if (st.subTab === "self") return;
          st.subTab = "self";
          render();
        },
      }, `👤 我的创作账号 & 平台连接${st.summary.selfCount > 0 ? ` (${st.summary.selfCount})` : ""}`)
    );

    if (st.loading && !st.loaded) {
      benchRootEl = null;
      clear(contentSlotEl);
      contentSlotEl.append(el("div", { class: "vr-rank-empty muted" }, "正在加载账号管理面板…"));
    } else if (st.error) {
      benchRootEl = null;
      clear(contentSlotEl);
      contentSlotEl.append(el("div", { class: "vr-cloud-err" }, st.error));
    } else if (st.subTab === "benchmark") {
      renderBenchmarkPane();
    } else {
      renderSelfPane();
    }
  }

  return {
    mount(hostEl) {
      mountHost = hostEl;
      void loadDashboard(hostEl);
    },
    refresh() {
      if (mountHost) void loadDashboard(mountHost);
    },
    getIssueCount: () => Number(st.summary.issueCount || 0),
  };
}
