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

/**
 * Independent Account Management Workbench (#864):
 * - Sub-tab 1: 📡 对标号工作台 (group tree, AI auto-group dry-run, platform-level login repair, batch actions, learnTags, notes)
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
    summary: { total: 0, ungrouped: 0, issueCount: 0, selfCount: 0, clipperOnline: false, publisherOnline: false },
    groupFilter: "all", // all | ungrouped | <groupName>
    search: "",
    selectedIds: new Set(),
    checkingAuth: false,
    aiGrouping: false,
  };

  let mountHost = null;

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

  async function openAIGroupModal() {
    if (st.aiGrouping) return;
    st.aiGrouping = true;
    const onlyUngrouped = st.summary.ungrouped > 0;
    const body = el("div", { class: "col", style: { gap: "10px" } },
      el("div", { class: "muted", style: { fontSize: "13px" } },
        onlyUngrouped
          ? `正在分析 ${st.summary.ungrouped} 个未分组对标号的近期作品标题，生成赛道分组建议…`
          : `正在分析全部 ${st.summary.total} 个对标号的近期作品标题，重新梳理赛道分组…`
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
        st.aiGrouping = false;
        return;
      }
      const accById = new Map(st.accounts.map((a) => [a.id, a]));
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
          await loadDashboard();
          if (typeof onDataChanged === "function") void onDataChanged();
        } catch (err) {
          toast(err?.message || "应用分组失败");
          applyBtn.disabled = false;
          applyBtn.textContent = "确认应用分组";
        }
      };
    } catch (err) {
      clear(body);
      body.append(el("div", { class: "vr-cloud-err" }, err?.message || "AI 自动分组失败"));
    } finally {
      st.aiGrouping = false;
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

  function renderBenchmarkPane(container) {
    // 1. Platform-grouped login repair banners
    const issuePlatforms = st.platforms.filter((p) => (p.needsLoginCount + p.errorCount) > 0);
    if (issuePlatforms.length > 0) {
      const repairWrap = el("div", { class: "va-repair-stack" },
        ...issuePlatforms.map((p) => {
          const totalErr = p.needsLoginCount + p.errorCount;
          return el("div", { class: "va-repair-banner" },
            el("div", { class: "col", style: { gap: "2px", minWidth: 0 } },
              el("strong", { style: { fontSize: "13px", color: "#9e3820" } },
                `⚠ ${p.label} · ${totalErr} 个账号需要登录或巡检异常`
              ),
              el("span", { class: "muted", style: { fontSize: "12px" } },
                p.pausedUntil
                  ? `已自动风控熔断保护，点击右侧去 Chrome 登录完成后一键解除并复检全部 ${totalErr} 个账号`
                  : `在 Chrome 完成一次登录后，一键复检该平台全部 ${totalErr} 个异常账号（无需逐个重跑）`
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
                      ids: p.needsLoginIds || [],
                      action: "sync",
                      resumeGuard: true,
                    });
                    inkFeedback(`已复检 ${p.label} ${totalErr} 个账号`, { tone: "seal" });
                    await loadDashboard();
                    if (typeof onDataChanged === "function") void onDataChanged();
                  } catch (err) {
                    toast(err?.message || "复检失败");
                  }
                },
              }, `✓ 我已登录，一键复检全部 ${totalErr} 个号`)
            )
          );
        })
      );
      container.append(repairWrap);
    }

    const visible = filteredAccounts();

    // 2. Left group tree + right account cards
    const side = el("aside", { class: "va-side" },
      el("div", { class: "va-side-title" }, "赛道分组"),
      el("button", {
        type: "button",
        class: "va-grp-btn" + (st.groupFilter === "all" ? " is-active" : ""),
        onClick: () => { st.groupFilter = "all"; render(); },
      }, el("span", null, "全部对标号"), el("span", { class: "va-grp-cnt" }, String(st.summary.total))),
      el("button", {
        type: "button",
        class: "va-grp-btn" + (st.groupFilter === "ungrouped" ? " is-active" : ""),
        onClick: () => { st.groupFilter = "ungrouped"; render(); },
      }, el("span", null, "未分组"), el("span", { class: "va-grp-cnt" + (st.summary.ungrouped > 0 ? " is-warn" : "") }, String(st.summary.ungrouped))),
      ...st.groups.map((g) => el("button", {
        type: "button",
        class: "va-grp-btn" + (st.groupFilter === g.name ? " is-active" : ""),
        onClick: () => { st.groupFilter = g.name; render(); },
      }, el("span", null, g.name), el("span", { class: "va-grp-cnt" }, String(g.count)))),
      el("div", { class: "va-side-foot" },
        el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          style: { width: "100%" },
          onClick: () => void openAIGroupModal(),
        }, "✨ AI 一键自动分组")
      )
    );

    const searchInp = el("input", {
      type: "search",
      class: "input",
      placeholder: "搜博主名、分组、备注或学习维度…",
      value: st.search,
      style: { flex: "1 1 220px", maxWidth: "340px", height: "32px", fontSize: "12.5px" },
      onInput: (e) => { st.search = e.target.value; render(); },
    });

    const toolbar = el("div", { class: "va-toolbar" },
      searchInp,
      el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => {
            if (visible.length && visible.every((a) => st.selectedIds.has(a.id))) {
              for (const a of visible) st.selectedIds.delete(a.id);
            } else {
              for (const a of visible) st.selectedIds.add(a.id);
            }
            render();
          },
        }, visible.length && visible.every((a) => st.selectedIds.has(a.id)) ? "取消全选" : "全选当前"),
        el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          onClick: () => onOpenAddModal?.(),
        }, "＋ 添加对标号")
      )
    );

    let batchBar = null;
    if (st.selectedIds.size > 0) {
      const grpInp = el("input", {
        type: "text",
        class: "input",
        placeholder: "输入目标分组名…",
        style: { width: "140px", height: "28px", fontSize: "12px" },
      });
      batchBar = el("div", { class: "va-batch-bar" },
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
      );
    }

    const cardsWrap = el("div", { class: "va-cards" });
    if (!visible.length) {
      cardsWrap.append(el("div", { class: "vr-rank-empty muted" }, "当前筛选下暂无对标账号"));
    } else {
      for (const a of visible) {
        const pm = platMeta(a.platform);
        const isErr = a.status === "needs_login" || a.status === "error";
        const checked = st.selectedIds.has(a.id);
        const statusText = a.status === "needs_login"
          ? "需登录"
          : (a.status === "error"
            ? "异常"
            : (a.enabled ? "运行中" : "已暂停"));
        const statusCls = isErr ? "is-err" : (a.enabled ? "is-ok" : "is-paused");

        const ava = a.avatarUrl
          ? el("img", {
              class: "va-ava",
              src: viralCoverImg(a.avatarUrl),
              alt: a.name || "",
              loading: "lazy",
              "data-local-fallback": "1",
              onError: (e) => e.currentTarget.replaceWith(el("span", { class: "va-ava-fb" }, String(a.name || "号").slice(0, 1))),
            })
          : el("span", { class: "va-ava-fb" }, String(a.name || "号").slice(0, 1));

        const curTags = new Set(Array.isArray(a.learnTags) ? a.learnTags : []);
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

        cardsWrap.append(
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
                    render();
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
              el("div", { class: "va-metric" }, el("span", { class: "muted" }, "粉丝"), el("strong", null, fmtShortNum(a.followers))),
              el("div", { class: "va-metric" }, el("span", { class: "muted" }, "作品"), el("strong", null, String(a.postCount || 0))),
              el("div", { class: "va-metric" }, el("span", { class: "muted" }, "互动中位数"), el("strong", null, fmtShortNum(a.baselineEngagement))),
              el("div", { class: "va-metric" },
                el("span", { class: "muted" }, "爆款率 (≥2×)"),
                el("strong", { style: { color: a.outlierRate >= 15 ? "#c84b31" : "inherit" } }, `${Number(a.outlierRate || 0).toFixed(1)}% (${a.outlierCount || 0})`)
              )
            ),
            el("div", { class: "va-learn-row" },
              el("span", { class: "muted", style: { fontSize: "11.5px", flexShrink: 0 } }, "学什么："),
              ...LEARN_TAG_OPTIONS.map((tag) => el("button", {
                type: "button",
                class: "va-learn-chip" + (curTags.has(tag) ? " is-active" : ""),
                onClick: () => {
                  const next = new Set(curTags);
                  if (next.has(tag)) next.delete(tag);
                  else next.add(tag);
                  void patchAccount(a, { learnTags: Array.from(next) }, "已更新学习维度");
                },
              }, tag))
            ),
            el("div", { class: "va-note-row" }, noteBtn)
          )
        );
      }
    }

    const main = el("div", { class: "va-main" }, toolbar, batchBar, cardsWrap);
    container.append(el("div", { class: "va-layout" }, side, main));
  }

  function renderSelfPane(container) {
    const checkBtn = el("button", {
      type: "button",
      class: "btn btn-sm btn-primary",
      disabled: st.checkingAuth,
      onClick: async () => {
        st.checkingAuth = true;
        render();
        try {
          await api("POST", "/api/publisher/check-auth", {});
          inkFeedback("已刷新平台登录态", { tone: "seal" });
          await loadDashboard();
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
          ? (p.publisherLogged ? `发布已登录${p.publisherUser ? ` (${p.publisherUser})` : ""}` : (p.publisherLinked ? "发布未登录" : "发布器离线"))
          : "仅采集";
        const issueCnt = (p.needsLoginCount || 0) + (p.errorCount || 0);
        return el("div", { class: "va-plat-card" + (issueCnt > 0 ? " is-warn" : "") },
          el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center" } },
            el("span", { class: `vr-plat-badge is-${pm.tone}`, style: { position: "static" } }, p.label),
            el("span", { class: "muted", style: { fontSize: "11.5px" } },
              p.engine === "cloud" ? "☁ 云端接口" : (p.engine === "direct" ? "⚡ 客户端直连" : (p.clipperOnline ? "● 捕手在线" : "○ 待捕手连接"))
            )
          ),
          el("div", { class: "va-plat-stats" },
            el("span", null, `对标号 ${p.accountCount || 0}`),
            issueCnt > 0 ? el("span", { style: { color: "#a9321f", fontWeight: "700" } }, `${issueCnt} 需处理`) : el("span", { style: { color: "#1f653e" } }, "正常")
          ),
          el("div", { class: "muted", style: { fontSize: "11.5px" } }, pubStatus),
          p.loginUrl
            ? el("button", { type: "button", class: "btn btn-sm", style: { marginTop: "6px" }, onClick: () => openURL(p.loginUrl) }, "打开网页版登录 ↗")
            : null
        );
      })
    );

    const selfAccounts = st.accounts.filter((a) => a.isSelf);
    const selfSection = el("div", { class: "va-self-section" },
      el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px", flexWrap: "wrap" } },
        el("div", { class: "col", style: { gap: "2px" } },
          el("strong", { style: { fontSize: "14px" } }, "我的创作主号（自动回流选题主编）"),
          el("span", { class: "muted", style: { fontSize: "12px" } }, "把你自己的账号标记为「我的主号」，已发作品的真实赞藏与爆款率会自动作为选题主编的实战正反例参考。")
        ),
        el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: () => onOpenAddModal?.() }, "＋ 添加 / 绑定我的主号")
      ),
      selfAccounts.length
        ? el("div", { class: "va-cards", style: { marginTop: "10px" } },
            ...selfAccounts.map((a) => el("div", { class: "va-card" },
              el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center" } },
                el("div", { class: "row", style: { gap: "8px", alignItems: "center" } },
                  el("span", { class: `vr-plat-badge is-${platMeta(a.platform).tone}`, style: { position: "static" } }, platMeta(a.platform).label),
                  el("strong", null, a.name || a.platformUserId),
                  el("span", { class: "muted", style: { fontSize: "12px" } }, `${fmtShortNum(a.followers)} 粉 · ${a.postCount || 0} 条`)
                ),
                el("button", { type: "button", class: "btn btn-sm", onClick: () => void patchAccount(a, { isSelf: false }, "已取消主号标记") }, "解除绑定")
              )
            ))
          )
        : el("div", { class: "vr-rank-empty muted", style: { marginTop: "10px" } },
            "尚未绑定主号。可在「对标号工作台」点击任意账号右侧「☆ 主号」，或点击上方添加你的主页链接。"
          )
    );

    container.append(head, grid, selfSection);
  }

  function render() {
    if (!mountHost || !mountHost.isConnected) return;
    clear(mountHost);

    const subTabs = el("div", { class: "va-subtabs" },
      el("button", {
        type: "button",
        class: "va-subtab" + (st.subTab === "benchmark" ? " is-active" : ""),
        onClick: () => { st.subTab = "benchmark"; render(); },
      }, `📡 对标号工作台 (${st.summary.total})`),
      el("button", {
        type: "button",
        class: "va-subtab" + (st.subTab === "self" ? " is-active" : ""),
        onClick: () => { st.subTab = "self"; render(); },
      }, `👤 我的创作账号 & 平台连接${st.summary.selfCount > 0 ? ` (${st.summary.selfCount})` : ""}`)
    );

    const wrap = el("div", { class: "va-wrap" }, subTabs);
    if (st.loading && !st.loaded) {
      wrap.append(el("div", { class: "vr-rank-empty muted" }, "正在加载账号管理面板…"));
    } else if (st.error) {
      wrap.append(el("div", { class: "vr-cloud-err" }, st.error));
    } else if (st.subTab === "benchmark") {
      renderBenchmarkPane(wrap);
    } else {
      renderSelfPane(wrap);
    }
    mountHost.append(wrap);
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
