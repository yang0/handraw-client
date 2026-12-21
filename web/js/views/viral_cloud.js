import { api, clear, closeModal, confirmModal, el, openURL, randomId, showModal, showStackedModal, toast, viralCoverImg } from "../api.js";
import { markExternalWalletOpened } from "../economy.js";

function openWalletRecharge(openWalletFn) {
  if (typeof openWalletFn === "function") {
    openWalletFn("https://handraw-style.com/?view=wallet");
    return;
  }
  markExternalWalletOpened();
  openURL("https://www.handraw-style.com/?view=wallet");
}

const CLOUD_PLATFORM_LABELS = {
  wechat_article: "公众号",
  wechat_channels: "视频号",
  xiaohongshu: "小红书",
  douyin: "抖音",
  weibo: "微博",
  bilibili: "B站",
  zhihu: "知乎",
  toutiao: "头条",
  baidu: "百度",
  kuaishou: "快手",
  multi: "全网热点",
};

export function fmtYuanCents(cents) {
  return `¥${(Number(cents || 0) / 100).toFixed(2)}`;
}

/**
 * Open unified native desktop billing history modal for Viral Data Relay (#540 / #867),
 * linked directly to the Web Wallet's unified `/?view=wallet&tab=viral-usage` view.
 */
export function openCloudBillingHistoryModal({ siteBase = "https://handraw-style.com", initialCategory = "all" } = {}) {
  let page = 1;
  let statusFilter = "all";
  let categoryFilter = initialCategory || "all";
  let dateFilter = "";
  let loading = true;
  let error = "";
  let data = null;

  const fmtLocalDay = (d) => {
    const pad = (n) => String(n).padStart(2, "0");
    return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
  };
  const todayObj = new Date();
  const minDateObj = new Date(todayObj.getTime() - 180 * 86400 * 1000);
  const maxDateStr = fmtLocalDay(todayObj);
  const minDateStr = fmtLocalDay(minDateObj);

  const openSnapshotReplayModal = (rowMeta) => {
    const wrap = el("div", { class: "col", style: { gap: "10px", maxHeight: "68vh", overflowY: "auto" } },
      el("div", { class: "muted", style: { fontSize: "12.5px", padding: "18px 0", textAlign: "center" } }, "正在免费读取服务端归档的历史快照…")
    );
    let snapDlg = null;
    let snapData = null;
    const copyBtn = el("button", {
      type: "button",
      class: "btn btn-sm",
      disabled: true,
      onClick: async () => {
        if (!snapData) return;
        try {
          await navigator.clipboard.writeText(JSON.stringify(snapData.items || [], null, 2));
          toast("✓ 已复制历史快照 JSON");
        } catch {
          toast("复制失败，请手动选中复制");
        }
      },
    }, "复制 JSON");
    const footBar = el("div", { class: "row", style: { justifyContent: "space-between", width: "100%", gap: "8px" } },
      copyBtn,
      el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: () => snapDlg?._closeSelf?.() }, "关闭")
    );
    const bodyWrap = el("div", { class: "col", style: { gap: "10px" } }, wrap, footBar);
    snapDlg = showStackedModal(`🕘 历史快照 · ${rowMeta.label || rowMeta.action}`, bodyWrap, [], {
      hideFooter: true,
      className: "modal-cloud-billing",
    });
    api("GET", `/api/viral/cloud/history/${encodeURIComponent(rowMeta.id)}/snapshot`)
      .then((res) => {
        snapData = res;
        copyBtn.disabled = false;
        clear(wrap);
        const list = Array.isArray(res?.items) ? res.items : [];
        wrap.append(
          el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", alignItems: "center" } },
            el("span", { class: "vr-cloud-pill is-free" }, "✓ 历史免费回放 · ¥0.00（未调用红狐）"),
            el("span", { class: "vr-cloud-pill" }, `共 ${res?.itemCount ?? list.length} 条`),
            res?.fetchedAt ? el("span", { class: "muted", style: { fontSize: "11.5px" } }, `抓取于 ${fmtTimeShort(res.fetchedAt)}`) : null
          ),
          res?.paramsSummary ? el("div", { class: "muted", style: { fontSize: "12px" } }, `查询参数：${res.paramsSummary}`) : null
        );
        if (!list.length) {
          wrap.append(el("div", { class: "muted", style: { fontSize: "12.5px", padding: "12px 0" } }, "该次历史快照返回为空列表。"));
          return;
        }
        const rowsEl = el("div", { class: "vr-cloud-acc-list", style: { gap: "6px" } });
        list.slice(0, 100).forEach((entry, idx) => {
          const title = String(entry?.title || entry?.name || entry?.nickname || entry?.keyword || entry?.content || `条目 ${idx + 1}`).slice(0, 120);
          const author = String(entry?.authorName || entry?.author || entry?.accountName || entry?.nickname || "").trim();
          const link = String(entry?.url || entry?.link || entry?.articleUrl || entry?.noteUrl || entry?.shareUrl || "").trim();
          const metrics = [
            entry?.readNum ? `阅读 ${entry.readNum}` : "",
            entry?.viewNum || entry?.views ? `播放 ${entry.viewNum || entry.views}` : "",
            entry?.likeNum || entry?.likes ? `赞 ${entry.likeNum || entry.likes}` : "",
            entry?.collectNum || entry?.collects ? `藏 ${entry.collectNum || entry.collects}` : "",
            entry?.commentNum || entry?.comments ? `评 ${entry.commentNum || entry.comments}` : "",
            entry?.shareNum || entry?.shares ? `转 ${entry.shareNum || entry.shares}` : "",
          ].filter(Boolean).join(" · ");
          rowsEl.append(
            el("div", { class: "vr-cloud-acc-row", style: { alignItems: "flex-start", padding: "8px 10px", gap: "8px" } },
              el("div", { class: "col", style: { gap: "3px", minWidth: 0, flex: 1 } },
                el("strong", { style: { fontSize: "12.5px", lineHeight: "1.4" } }, `${idx + 1}. ${title}`),
                (author || metrics)
                  ? el("span", { class: "muted", style: { fontSize: "11.5px" } }, [author, metrics].filter(Boolean).join(" · "))
                  : null
              ),
              /^https?:\/\//i.test(link)
                ? el("button", { type: "button", class: "btn btn-sm", onClick: () => openURL(link) }, "打开 ↗")
                : null
            )
          );
        });
        wrap.append(rowsEl);
        if (list.length > 100) {
          wrap.append(el("div", { class: "muted", style: { fontSize: "11.5px", textAlign: "center" } }, `仅预览前 100 条，共 ${list.length} 条（可点下方「复制 JSON」获取全部）`));
        }
      })
      .catch((err) => {
        clear(wrap);
        wrap.append(el("div", { class: "vr-cloud-err" }, err?.message || "读取历史快照失败"));
      });
  };

  const cleanBase = String(siteBase || "https://handraw-style.com").replace(/\/+$/, "");
  const webBillingUrl = `${cleanBase}/?view=wallet&tab=viral-usage`;

  const fmtMicrosYuan = (micros) => {
    const v = Number(micros || 0) / 1_000_000;
    if (v <= 0) return "¥0.00";
    const s = v.toFixed(4).replace(/0+$/, "");
    const [i, f = ""] = s.split(".");
    return `¥${i}.${f.padEnd(2, "0")}`;
  };

  let stackedDlg = null;
  const closeBillingModal = () => {
    if (stackedDlg) stackedDlg._closeSelf?.();
    else closeModal();
  };

  const shell = el("div", { class: "vr-billing-shell" });
  const foot = el("div", { class: "vr-add-foot row vr-billing-foot", style: { justifyContent: "space-between", width: "100%" } },
    el("button", { type: "button", class: "btn btn-sm", onClick: () => openURL(webBillingUrl) }, "在网页端查看完整账单与 AI 明细 ↗"),
    el("button", { type: "button", class: "btn btn-sm", onClick: () => closeBillingModal() }, "关闭")
  );

  async function load() {
    loading = true;
    error = "";
    paint();
    try {
      if (categoryFilter === "audio") {
        const sp = new URLSearchParams({
          page: String(page),
          pageSize: "30",
          status: statusFilter,
        });
        data = await api("GET", `/api/viral/audio/history?${sp.toString()}`);
      } else {
        const sp = new URLSearchParams({
          page: String(page),
          pageSize: "30",
          status: statusFilter,
          category: categoryFilter,
        });
        if (dateFilter) sp.set("date", dateFilter);
        data = await api("GET", `/api/viral/cloud/history?${sp.toString()}`);
      }
    } catch (err) {
      data = null;
      error = err?.message || (categoryFilter === "audio" ? "读取语音转写计费明细失败" : "读取爆款数据计费明细失败");
    } finally {
      loading = false;
      paint();
    }
  }

  function paint() {
    clear(shell);
    const isAudio = categoryFilter === "audio";
    const s = data?.summary;
    if (s) {
      if (isAudio) {
        shell.append(
          el("div", { class: "row", style: { gap: "8px", flexWrap: "wrap", flexShrink: 0 } },
            el("span", { class: "vr-cloud-pill" }, `累计转写 ${s.totalCalls || 0} 次`),
            el("span", { class: "vr-cloud-pill" }, `总时长 ${Math.round(s.totalDurationSec || 0)} 秒`),
            el("span", { class: "vr-cloud-pill is-cache" }, `⚡ 缓存半价 ${s.cacheHitCalls || 0} 次`),
            el("span", { class: "vr-cloud-pill is-free" }, `✓ 免费复看 ${s.freeReplayCalls || 0} 次`),
            el("span", { class: "vr-cloud-pill" }, `实付 ${fmtMicrosYuan(s.totalChargedMicros)}`)
          )
        );
      } else {
        shell.append(
          el("div", { class: "row", style: { gap: "8px", flexWrap: "wrap", flexShrink: 0 } },
            el("span", { class: "vr-cloud-pill" }, `累计查询 ${s.totalCalls} 次`),
            el("span", { class: "vr-cloud-pill is-cache" }, `⚡ 缓存半价 ${s.cacheHitCalls} 次`),
            el("span", { class: "vr-cloud-pill is-free" }, `✓ 免费复看 ${s.freeReplayCalls} 次`),
            el("span", { class: "vr-cloud-pill" }, `实付 ${fmtYuanCents(s.totalChargedCents)}`),
            s.savedCents > 0 ? el("span", { class: "vr-cloud-pill is-free" }, `累计省 ${fmtYuanCents(s.savedCents)}`) : null
          )
        );
      }
    }

    const stTabs = [
      ["all", "全部"],
      ["billed", "已扣费"],
      ["refunded", "已退回"],
    ];
    const catTabs = [
      ["all", "全部分类"],
      ["rank", "热门榜单"],
      ["monitor", "公众号/视频号"],
      ["audio", "🎙 语音转写"],
    ];

    shell.append(
      el("div", { class: "row", style: { justifyContent: "space-between", gap: "8px", flexWrap: "wrap", alignItems: "center", flexShrink: 0 } },
        el("div", { class: "vr-seg-tabs" },
          ...stTabs.map(([k, lbl]) => el("button", {
            type: "button",
            class: "vr-seg-tab" + (statusFilter === k ? " is-active" : ""),
            onClick: () => { if (statusFilter !== k) { statusFilter = k; page = 1; void load(); } },
          }, lbl))
        ),
        el("div", { class: "row", style: { gap: "4px", flexWrap: "wrap" } },
          ...catTabs.map(([k, lbl]) => el("button", {
            type: "button",
            class: "vr-sample-chip" + (categoryFilter === k ? " is-active" : ""),
            onClick: () => { if (categoryFilter !== k) { categoryFilter = k; page = 1; void load(); } },
          }, lbl))
        )
      )
    );

    if (!isAudio) {
      const availDates = Array.isArray(data?.availableDates) ? data.availableDates : [];
      const dateIn = el("input", {
        type: "date",
        class: "input input-sm",
        value: dateFilter,
        min: minDateStr,
        max: maxDateStr,
        "aria-label": "按天筛选历史记录（近180天）",
        style: { width: "138px", padding: "3px 6px", fontSize: "12px" },
        onChange: (e) => {
          dateFilter = String(e.currentTarget.value || "").trim();
          page = 1;
          void load();
        },
      });
      shell.append(
        el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", alignItems: "center", flexShrink: 0 } },
          el("span", { class: "muted", style: { fontSize: "11.5px" } }, "按天查（近180天）："),
          dateIn,
          dateFilter
            ? el("button", { type: "button", class: "vr-sample-chip", onClick: () => { dateFilter = ""; page = 1; void load(); } }, "清除日期")
            : null,
          ...availDates.slice(0, 6).map((d) => el("button", {
            type: "button",
            class: "vr-sample-chip" + (dateFilter === d ? " is-active" : ""),
            onClick: () => { dateFilter = d; page = 1; void load(); },
          }, d.slice(5)))
        )
      );
    }

    if (error) {
      shell.append(el("div", { class: "vr-billing-state" }, el("div", { class: "vr-cloud-err" }, error)));
      return;
    }
    if (loading) {
      shell.append(el("div", { class: "vr-billing-state muted" }, "正在读取计费明细…"));
      return;
    }

    const items = Array.isArray(data?.items) ? data.items : [];
    if (!items.length) {
      shell.append(el("div", { class: "vr-billing-state muted" }, "暂无符合条件的爆款数据查询与计费记录"));
      return;
    }

    const listEl = el("div", { class: "vr-cloud-acc-list vr-billing-list" });
    for (const it of items) {
      const cls = it.billingMode === "free_replay"
        ? "is-free"
        : (it.billingMode === "cache_hit" ? "is-cache" : "is-miss");
      const isZero = isAudio ? Number(it.chargedMicros || 0) === 0 : Number(it.chargedCents || 0) === 0;
      const amtText = it.billingMode === "refunded"
        ? "¥0.00（已退回）"
        : (isZero ? "¥0.00（免费）" : (isAudio ? `-${fmtMicrosYuan(it.chargedMicros)}` : `-${fmtYuanCents(it.chargedCents)}`));
      const titleText = isAudio
        ? `${it.modelName || it.model || "豆包语音转文字"} · ${Math.max(1, Math.round(it.durationSec || 0))} 秒`
        : (it.label || it.action);
      const subText = isAudio
        ? [it.model, it.audioFormat ? it.audioFormat.toUpperCase() : "", fmtTimeShort(it.createdAt)].filter(Boolean).join(" · ")
        : [it.paramsSummary, fmtTimeShort(it.createdAt)].filter(Boolean).join(" · ");
      listEl.append(
        el("div", { class: "vr-cloud-acc-row", style: { alignItems: "flex-start", padding: "9px 12px" } },
          el("div", { class: "col", style: { gap: "3px", minWidth: 0, flex: 1 } },
            el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } },
              el("strong", { style: { fontSize: "13px" } }, titleText),
              el("span", { class: `vr-cloud-pill ${cls}`, style: { fontSize: "10.5px", padding: "1px 7px" } }, it.modeLabel || it.status)
            ),
            el("span", { class: "muted", style: { fontSize: "11.5px" } }, subText)
          ),
          el("div", { class: "col", style: { alignItems: "flex-end", gap: "4px", flexShrink: 0 } },
            el("strong", {
              style: {
                fontSize: "13px",
                whiteSpace: "nowrap",
                color: isZero ? "#176037" : "var(--ink)",
              },
            }, amtText),
            (!isAudio && it.hasSnapshot)
              ? el("button", {
                  type: "button",
                  class: "btn btn-sm",
                  style: { fontSize: "11px", padding: "2px 8px" },
                  title: "免费回放本次历史快照（¥0，不调红狐）",
                  onClick: () => openSnapshotReplayModal(it),
                }, it.itemCount > 0 ? `免费回看 (${it.itemCount})` : "免费回看")
              : null
          )
        )
      );
    }
    shell.append(listEl);

    if (data && data.totalPages > 1) {
      shell.append(
        el("div", { class: "row", style: { justifyContent: "center", alignItems: "center", gap: "10px", flexShrink: 0 } },
          el("button", { type: "button", class: "btn btn-sm", disabled: page <= 1, onClick: () => { page = Math.max(1, page - 1); void load(); } }, "上一页"),
          el("span", { class: "muted", style: { fontSize: "12px" } }, `第 ${data.page} / ${data.totalPages} 页（共 ${data.total} 条）`),
          el("button", { type: "button", class: "btn btn-sm", disabled: page >= data.totalPages, onClick: () => { page = Math.min(data.totalPages, page + 1); void load(); } }, "下一页")
        )
      );
    }
  }

  const hasOpenModal = Boolean(document.querySelector("#app-dialog[open], dialog.modal[open]"));
  const billingWrap = el("div", { class: "vr-billing-wrap" }, shell, foot);
  const billingOpts = {
    hideFooter: true,
    className: "modal-cloud-billing",
  };
  if (hasOpenModal) {
    stackedDlg = showStackedModal("🧾 爆款数据计费明细", billingWrap, [], billingOpts);
  } else {
    showModal("🧾 爆款数据计费明细", billingWrap, [], billingOpts);
  }
  void load();
}

/**
 * On-demand cloud detail fetch (wechat.work_detail / channels.work_detail) with transparent pre-flight quote.
 */
export async function triggerCloudPostDetailWithConfirm(target, { onUpdated, onStageChange, isVideoDownload = false, isVaultItem = false } = {}) {
  if (!target?.id) return;
  const reqKey = isVaultItem ? { itemId: target.id } : { postId: target.id };
  const emitStage = (s) => {
    try { onStageChange?.(s); } catch {}
  };
  if (isVideoDownload) {
    emitStage({ stage: "quoting", step: 0, pct: 18, label: "正在核对费用与已有记录…" });
  }
  let qRes;
  try {
    qRes = await api("POST", "/api/viral/cloud/post-detail", { ...reqKey, quoteOnly: true });
  } catch (err) {
    emitStage({ stage: "idle" });
    toast(err?.message || "获取云端详情报价失败");
    return;
  }
  const q = qRes?.items?.[0];
  const bal = Number(qRes?.balanceCents || 0);
  if (!qRes?.enabled || !q?.enabled) {
    emitStage({ stage: "idle" });
    toast("云端详情服务暂未开启");
    return;
  }
  if (!q.entitled) {
    if (bal < Number(q.priceCents || 0)) {
      emitStage({ stage: "idle" });
      toast(`现金余额不足（需 ${fmtYuanCents(q.priceCents)}，当前 ${fmtYuanCents(bal)}），请先充值`);
      return;
    }
    emitStage({ stage: "idle" });
    const modeLabel = q.cacheHit ? "24h 共享缓存半价" : "实时拉取原价";
    const ok = await confirmModal({
      title: isVideoDownload ? "云端解析无水印视频" : "云端获取作品详情",
      message: isVideoDownload
        ? "提取该视频号的高清无水印原视频，保存后可在电脑离线播放并手动截帧做同款。"
        : "获取该作品的完整详情与最新互动数据。",
      tone: "billing",
      rows: [
        { label: "本次费用", value: `${fmtYuanCents(q.priceCents)}（${modeLabel}）`, accent: true },
        { label: "当前余额", value: fmtYuanCents(bal) },
        { label: "费用保障", value: "24 小时内重复查看免费 · 失败自动全额退回" },
      ],
      confirmText: `确认支付 ${fmtYuanCents(q.priceCents)}`,
    });
    if (!ok) {
      return;
    }
  }
  let stageTimer1 = null;
  let stageTimer2 = null;
  if (isVideoDownload) {
    emitStage({ stage: "parsing", step: 1, pct: 46, label: "正在连接解析通道，提取高清无水印视频流…" });
    stageTimer1 = setTimeout(() => {
      emitStage({ stage: "parsing", step: 1, pct: 68, label: "正在去除平台水印并准备高清视频…" });
    }, 1700);
    stageTimer2 = setTimeout(() => {
      emitStage({ stage: "parsing", step: 1, pct: 86, label: "即将就绪，正在保存到电脑并载入播放器…" });
    }, 3600);
  }
  try {
    const res = await api("POST", "/api/viral/cloud/post-detail", reqKey);
    clearTimeout(stageTimer1);
    clearTimeout(stageTimer2);
    const updatedObj = res?.item || res?.post;
    if (isVideoDownload && (updatedObj?.videoUrl || updatedObj?.videoPath)) {
      emitStage({
        stage: "done",
        step: 2,
        pct: 100,
        label: res?.videoCaching ? "提取完成！正在载入播放器并保存到电脑…" : "提取完成！正在载入高清播放器…",
        videoCaching: Boolean(res?.videoCaching),
      });
      await new Promise((r) => setTimeout(r, 380));
    }
    if (updatedObj) {
      Object.assign(target, updatedObj);
      if (onUpdated) onUpdated(updatedObj, res);
    }
    const charged = Number(res?.billing?.chargedCents || 0);
    if (isVideoDownload && (updatedObj?.videoUrl || updatedObj?.videoPath)) {
      const cacheNote = res?.videoCaching ? "，正在后台保存到本机（永久离线可看）" : (updatedObj?.videoPath ? "（本机已缓存）" : "");
      toast(charged > 0 ? `✓ 已提取无水印视频（扣费 ${fmtYuanCents(charged)}）${cacheNote}` : `✓ 已免费打开无水印视频${cacheNote}`);
    } else {
      toast(charged > 0 ? `✓ 已获取云端详情（扣费 ${fmtYuanCents(charged)}）` : "✓ 已免费打开视频详情");
    }
  } catch (err) {
    clearTimeout(stageTimer1);
    clearTimeout(stageTimer2);
    emitStage({ stage: "idle" });
    toast(err?.message || "获取云端详情失败");
  }
}

function fmtShortNum(n) {
  const v = Number(n || 0);
  if (!v) return "";
  if (v >= 100000000) return `${(v / 100000000).toFixed(1)}亿`;
  if (v >= 10000) return `${(v / 10000).toFixed(1)}万`;
  return String(v);
}

function fmtCooldown(sec) {
  const s = Number(sec || 0);
  if (s <= 0) return "";
  const m = Math.ceil(s / 60);
  if (m >= 60) return `${Math.floor(m / 60)}h ${m % 60}m`;
  return `${m} 分钟`;
}

function fmtTimeShort(iso) {
  if (!iso) return "";
  try {
    const d = new Date(iso);
    if (Number.isNaN(d.getTime())) return String(iso).slice(0, 16).replace("T", " ");
    return d.toLocaleString("zh-CN", { month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit" });
  } catch {
    return String(iso).slice(0, 16);
  }
}

function fmtRelativeAgo(iso) {
  if (!iso) return "";
  const ms = Date.parse(iso);
  if (!Number.isFinite(ms)) return "";
  const diffSec = Math.max(0, Math.floor((Date.now() - ms) / 1000));
  if (diffSec < 60) return "刚刚";
  const mins = Math.floor(diffSec / 60);
  if (mins < 60) return `${mins} 分钟前`;
  const hrs = Math.floor(mins / 60);
  if (hrs < 24) return `${hrs} 小时前`;
  const days = Math.floor(hrs / 24);
  return `${days} 天前`;
}

function safeExternalHttpURL(raw) {
  const s = String(raw || "").trim();
  if (!s) return "";
  try {
    const u = new URL(s);
    if (u.protocol === "http:" || u.protocol === "https:") return u.href;
  } catch {}
  return "";
}

export function resolveExternalPostLink(item) {
  const safeUrl = safeExternalHttpURL(item?.sourceUrl);
  const plat = String(item?.platform || "").toLowerCase();
  const isXhs = plat === "xiaohongshu" || (safeUrl && /xiaohongshu\.com/i.test(safeUrl));
  if (isXhs) {
    const hasToken = Boolean(safeUrl && /[?&]xsec_token=[^&]+/i.test(safeUrl));
    if (!hasToken) {
      const title = String(item?.title || "").replace(/\s+/g, " ").trim().slice(0, 36);
      const author = String(item?.authorName || "").replace(/\s+/g, " ").trim().slice(0, 20);
      const q = [title, author].filter(Boolean).join(" ").trim();
      if (q) {
        return {
          url: `https://www.xiaohongshu.com/search_result?keyword=${encodeURIComponent(q)}&source=web_search_result_notes`,
          label: "搜原贴 ↗",
          title: "小红书官方限制直接跳转原帖，点击前往小红书站内按标题与作者搜索直达",
          isSearchFallback: true,
        };
      }
    }
  }
  if (!safeUrl) return null;
  return { url: safeUrl, label: "原文 ↗", title: safeUrl, isSearchFallback: false };
}

function computeLowFanSignal(item) {
  const m = item?.metrics || {};
  const followers = Number(m.followers || 0);
  const likes = Number(m.likes || 0);
  const collects = Number(m.collects || 0);
  if (!Number.isFinite(followers) || followers <= 0) {
    return { hasFollowers: false, followers: 0, likes, collects, ratio: 0, isAmateur: false, isLowFan: false, badge: "" };
  }
  const ratio = likes / followers;
  const isAmateur = followers <= 3000 && (likes >= 100 || collects >= 80 || ratio >= 0.35);
  const isLowFan = followers <= 10000 && (likes >= 200 || collects >= 150 || ratio >= 0.25);
  let badge = "";
  if (isAmateur) {
    badge = ratio >= 0.2 ? `🌱 素人黑马 · ${ratio.toFixed(1)}x` : "🌱 素人黑马";
  } else if (isLowFan) {
    badge = ratio >= 0.2 ? `🔥 低粉爆款 · ${ratio.toFixed(1)}x` : "🔥 低粉爆款";
  } else if (followers <= 50000 && ratio >= 0.5) {
    badge = `⚡ 高赞粉比 ${ratio.toFixed(1)}x`;
  }
  return { hasFollowers: true, followers, likes, collects, ratio, isAmateur, isLowFan, badge };
}

function renderCloudCardsGrid(wrap, items, {
  savedKeys,
  keyPrefix = "cloud",
  emptyText = "暂无匹配内容",
  showRankSeal = true,
  onSavedToVault,
  onTrackedAccount,
  onOpenRankItem,
  onSearchTopic,
} = {}) {
  if (!Array.isArray(items) || !items.length) {
    wrap.append(el("div", { class: "vr-rank-empty muted" }, emptyText));
    return;
  }

  function buildCloudSaveBtn(it, saveKey) {
    const isSaved = savedKeys?.has(saveKey);
    const saveBtn = el("button", {
      type: "button",
      class: "btn btn-sm" + (isSaved ? "" : " btn-ghost"),
      disabled: isSaved,
      onClick: async () => {
        saveBtn.disabled = true;
        saveBtn.textContent = "收藏中…";
        try {
          const res = await api("POST", "/api/viral/cloud/save-item", it);
          savedKeys?.add(saveKey);
          saveBtn.textContent = "✓ 已收藏";
          toast(`✓ 已收藏到「我的爆款库」：${it.title}`);
          if (onSavedToVault) await onSavedToVault(res?.item);
        } catch (err) {
          saveBtn.disabled = false;
          saveBtn.textContent = "★ 收藏";
          toast(err?.message || "收藏失败");
        }
      },
    }, isSaved ? "✓ 已收藏" : "★ 收藏");
    return saveBtn;
  }

  function buildCloudTrackBtn(it) {
    const canTrackAuthor = Boolean(
      it.authorName && (it.platform === "wechat_article" || it.platform === "wechat_channels")
    );
    if (!canTrackAuthor) return null;
    const trackBtn = el("button", {
      type: "button",
      class: "btn btn-sm btn-ghost",
      title: "加入对标雷达（云端按需追踪）",
      onClick: async () => {
        trackBtn.disabled = true;
        try {
          await api("POST", "/api/viral/cloud/accounts", {
            platform: it.platform,
            name: it.authorName,
            account: it.authorId || "",
            avatarUrl: it.authorAvatar || "",
            group: it.category || "",
          });
          trackBtn.textContent = "✓ 已追踪";
          toast(`已加入对标雷达：${it.authorName}`);
          if (onTrackedAccount) await onTrackedAccount();
        } catch (err) {
          trackBtn.disabled = false;
          toast(err?.message || "追踪失败");
        }
      },
    }, "＋ 追踪");
    return trackBtn;
  }

  const coverCount = items.filter((x) => Boolean(x?.coverUrl)).length;
  const accountCount = items.filter((x) => x?.kind === "account_rank" || x?.kind === "account").length;
  const topicCount = items.filter((x) => x?.contentType === "topic").length;
  const isAccountBoard = accountCount >= Math.ceil(items.length * 0.6);
  const isTopicBoard = !isAccountBoard && coverCount === 0 && (topicCount > 0 || items.every((x) => !x?.coverUrl && !x?.authorAvatar));

  if (isTopicBoard) {
    const maxHeat = Math.max(1, ...items.map((x) => Number(x?.metrics?.views || 0)));
    const boardEl = el("div", { class: "vr-hotspot-board" });
    for (let i = 0; i < items.length; i++) {
      const it = items[i];
      const rankNo = it.rank || (i + 1);
      const m = it.metrics || {};
      const views = Number(m.views || 0);
      const heatPct = views > 0 ? Math.max(8, Math.min(100, Math.round((views / maxHeat) * 100))) : 0;
      const rankTier = rankNo === 1 ? " is-gold" : (rankNo === 2 ? " is-silver" : (rankNo === 3 ? " is-bronze" : ""));
      const saveKey = it.id || `${keyPrefix}:${i}`;
      const extLink = resolveExternalPostLink(it);
      const handleOpenTopic = () => {
        if (extLink?.url) openURL(extLink.url);
        else if (onOpenRankItem) void onOpenRankItem(it);
      };

      boardEl.append(
        el("article", { class: "vr-hotspot-row" + (showRankSeal && rankNo <= 3 ? " is-top3" : "") },
          el("div", { class: "vr-hotspot-head" },
            el("div", { class: "vr-hotspot-head-l" },
              showRankSeal ? el("span", { class: `vr-rank-seal is-inline${rankTier}` }, `#${rankNo}`) : null,
              it.platform ? el("span", { class: "vr-hotspot-plat" }, CLOUD_PLATFORM_LABELS[it.platform] || it.platform) : null,
              it.category ? el("span", { class: "vr-hotspot-cat" }, `#${it.category}`) : null,
              showRankSeal && rankNo <= 3 ? el("span", { class: "vr-hotspot-hotbadge" }, rankNo === 1 ? "榜首爆点" : "高热") : null
            ),
            it.publishedAt ? el("span", { class: "vr-hotspot-time" }, String(it.publishedAt).slice(5, 16)) : null
          ),
          el("button", {
            type: "button",
            class: "vr-hotspot-title",
            title: extLink?.url ? `打开外部来源：${it.title}` : (it.title || ""),
            onClick: handleOpenTopic,
          }, it.title || `#${rankNo}`),
          heatPct > 0
            ? el("div", { class: "vr-hotspot-heat", title: `平台热度指数 ${fmtShortNum(views)}` },
                el("div", { class: "vr-hotspot-heat-track" },
                  el("div", { class: "vr-hotspot-heat-fill", style: { width: `${heatPct}%` } })
                ),
                el("span", { class: "vr-hotspot-heat-val" }, `热度 ${fmtShortNum(views)}`)
              )
            : null,
          it.summary ? el("p", { class: "vr-hotspot-summary" }, it.summary) : null,
          el("div", { class: "vr-hotspot-acts" },
            onSearchTopic
              ? el("button", {
                  type: "button",
                  class: "btn btn-sm vr-hotspot-btn-search",
                  title: "携带该热点词跳转到「关键词选题」，直接检索小红书/抖音低粉爆款",
                  onClick: () => onSearchTopic(it),
                }, "🔍 搜同款")
              : null,
            buildCloudSaveBtn(it, saveKey),
            extLink
              ? el("button", {
                  type: "button",
                  class: "btn btn-sm btn-ghost",
                  title: extLink.title,
                  onClick: () => openURL(extLink.url),
                }, extLink.label)
              : null
          )
        )
      );
    }
    wrap.append(boardEl);
    return;
  }

  if (isAccountBoard) {
    const accGrid = el("div", { class: "vr-account-board" });
    for (let i = 0; i < items.length; i++) {
      const it = items[i];
      const rankNo = it.rank || (i + 1);
      const m = it.metrics || {};
      const rankTier = rankNo === 1 ? " is-gold" : (rankNo === 2 ? " is-silver" : (rankNo === 3 ? " is-bronze" : ""));
      const saveKey = it.id || `${keyPrefix}:${i}`;
      const avatarSrc = it.authorAvatar || it.coverUrl || "";
      const initialChar = (it.authorName || it.title || "号").slice(0, 1);

      const avatarNode = avatarSrc
        ? el("img", {
            class: "vr-account-avatar",
            src: viralCoverImg(avatarSrc),
            alt: it.authorName || it.title || "",
            loading: "lazy",
            onError: (e) => {
              e.currentTarget.replaceWith(el("span", { class: "vr-account-avatar-fallback" }, initialChar));
            },
          })
        : el("span", { class: "vr-account-avatar-fallback" }, initialChar);

      const metricChips = [
        m.views ? el("span", { class: "vr-rank-metric" }, `总阅读 ${fmtShortNum(m.views)}`) : null,
        m.likes ? el("span", { class: "vr-rank-metric" }, `👍 ${fmtShortNum(m.likes)}`) : null,
        m.collects ? el("span", { class: "vr-rank-metric" }, `在看 ${fmtShortNum(m.collects)}`) : null,
        m.shares ? el("span", { class: "vr-rank-metric" }, `转发 ${fmtShortNum(m.shares)}`) : null,
        m.growthPct ? el("span", { class: "vr-rank-metric is-lowfan" }, m.growthPct) : null,
      ].filter(Boolean);

      accGrid.append(
        el("article", { class: "vr-account-card" + (showRankSeal && rankNo <= 3 ? " is-top3" : "") },
          el("div", { class: "vr-account-head" },
            avatarNode,
            el("div", { class: "vr-account-ident" },
              el("div", { class: "vr-account-name-row" },
                showRankSeal ? el("span", { class: `vr-rank-seal is-inline${rankTier}` }, `#${rankNo}`) : null,
                el("strong", { class: "vr-account-name" }, it.authorName || it.title || `#${rankNo}`)
              ),
              el("div", { class: "vr-account-sub" },
                it.platform ? el("span", { class: "vr-hotspot-plat" }, CLOUD_PLATFORM_LABELS[it.platform] || it.platform) : null,
                it.category ? el("span", { class: "vr-hotspot-cat" }, `#${it.category}`) : null
              )
            )
          ),
          it.summary ? el("p", { class: "vr-hotspot-summary" }, it.summary) : null,
          metricChips.length ? el("div", { class: "vr-rank-card-metrics" }, ...metricChips) : null,
          el("div", { class: "vr-hotspot-acts" },
            buildCloudTrackBtn(it),
            buildCloudSaveBtn(it, saveKey),
            onSearchTopic
              ? el("button", {
                  type: "button",
                  class: "btn btn-sm btn-ghost",
                  onClick: () => onSearchTopic({ ...it, title: it.authorName || it.title }),
                }, "🔍 搜同款")
              : null
          )
        )
      );
    }
    wrap.append(accGrid);
    return;
  }

  const gridEl = el("div", { class: "vr-rank-grid" });
  const cardEls = [];
  for (let i = 0; i < items.length; i++) {
    const it = items[i];
    const rankNo = it.rank || (i + 1);
    const m = it.metrics || {};
    const lf = computeLowFanSignal(it);
    const saveKey = it.id || `${keyPrefix}:${i}`;
    const extLink = resolveExternalPostLink(it);
    const rankTier = rankNo === 1 ? " is-gold" : (rankNo === 2 ? " is-silver" : (rankNo === 3 ? " is-bronze" : ""));

    const saveBtn = buildCloudSaveBtn(it, saveKey);
    const trackBtn = buildCloudTrackBtn(it);

    const handleOpenDetail = () => {
      if (onOpenRankItem) {
        void onOpenRankItem(it);
      } else if (extLink?.url) {
        openURL(extLink.url);
      }
    };

    const fallbackCover = it.authorAvatar
      ? el("div", { class: "vr-rank-card-avatarcover" },
          el("img", { class: "vr-account-avatar is-lg", src: viralCoverImg(it.authorAvatar), alt: "" }),
          it.authorName ? el("span", { class: "vr-rank-card-avatarcover-name" }, `@${it.authorName}`) : null
        )
      : el("div", { class: "vr-rank-card-textcover" },
          el("span", { class: "vr-rank-card-textcover-q" }, (it.title || `#${rankNo}`).slice(0, 68))
        );
    const isXhsNoToken = String(it.platform || "").toLowerCase() === "xiaohongshu"
      && !/[?&]xsec_token=[^&]+/i.test(String(it.sourceUrl || ""));
    const cardHoverHint = isXhsNoToken
      ? "点击查看封面大图与做同款图文（或站内搜原贴后用灵感捕手剪藏）"
      : (it.platform === "wechat_article"
          ? "点击查看详情、免费抓全文与导入文章改写"
          : (it.contentType === "video" ? "点击查看视频详情与截帧做同款" : "点击查看详情与做同款"));
    const mediaBox = el("div", {
      class: "vr-rank-card-media" + (it.coverUrl ? "" : " is-textcover"),
      onClick: handleOpenDetail,
      style: { cursor: "pointer" },
      title: cardHoverHint,
    },
      showRankSeal ? el("span", { class: `vr-rank-seal${rankTier}` }, `#${rankNo}`) : null,
      el("div", { class: "vr-rank-card-tags" },
        lf.badge ? el("span", { class: "vr-rank-tag is-lowfan", title: `作者 ${fmtShortNum(lf.followers)} 粉，点赞 ${fmtShortNum(lf.likes)}` }, lf.badge) : null,
        it.contentType === "video" ? el("span", { class: "vr-rank-tag" }, "▶ 视频") : null,
        it.platform ? el("span", { class: "vr-rank-tag" }, CLOUD_PLATFORM_LABELS[it.platform] || it.platform) : null,
        m.growthPct ? el("span", { class: "vr-rank-tag is-surge" }, `飙升 ${m.growthPct}`) : null
      ),
      it.coverUrl
        ? el("img", {
            class: "vr-rank-card-img",
            src: viralCoverImg(it.coverUrl),
            alt: "",
            loading: "lazy",
            onError: (e) => {
              mediaBox.classList.add("is-textcover");
              e.currentTarget.replaceWith(fallbackCover);
            },
          })
        : fallbackCover
    );

    const metricChips = [
      m.views ? el("span", { class: "vr-rank-metric" }, `阅读/热度 ${fmtShortNum(m.views)}`) : null,
      m.likes ? el("span", { class: "vr-rank-metric" }, `👍 ${fmtShortNum(m.likes)}`) : null,
      m.collects ? el("span", { class: "vr-rank-metric" }, `★ ${fmtShortNum(m.collects)}`) : null,
      m.comments ? el("span", { class: "vr-rank-metric" }, `💬 ${fmtShortNum(m.comments)}`) : null,
      lf.hasFollowers ? el("span", { class: "vr-rank-metric" + (lf.isLowFan ? " is-lowfan" : "") }, `👤 ${fmtShortNum(lf.followers)}粉`) : null,
    ].filter(Boolean);

    cardEls.push(
      el("article", { class: "vr-rank-card" + (showRankSeal && rankNo <= 3 ? " is-top3" : "") + (lf.isLowFan ? " is-lowfan-hit" : "") },
        mediaBox,
        el("div", { class: "vr-rank-card-body col" },
          el("strong", {
            class: "vr-rank-card-title",
            title: it.title || "",
            onClick: handleOpenDetail,
            style: { cursor: "pointer" },
          }, it.title || `#${rankNo}`),
          it.summary ? el("p", { class: "vr-rank-card-summary", onClick: handleOpenDetail, style: { cursor: "pointer" } }, it.summary) : null,
          metricChips.length ? el("div", { class: "vr-rank-card-metrics" }, ...metricChips) : null,
          el("div", { class: "vr-rank-card-foot" },
            el("div", { class: "vr-rank-card-author" },
              it.authorName ? el("span", { title: it.authorName }, `@${it.authorName}`) : el("span", null, it.category ? `#${it.category}` : "爆款内容"),
              it.publishedAt ? el("span", { class: "vr-rank-card-time" }, String(it.publishedAt).slice(5, 16)) : null
            ),
            el("div", { class: "vr-rank-card-acts" },
              saveBtn,
              trackBtn,
              extLink
                ? el("button", { type: "button", class: "btn btn-sm btn-ghost", title: extLink.title, onClick: () => openURL(extLink.url) }, extLink.label)
                : null
            )
          )
        )
      )
    );
  }
  let lastColCount = 0;
  const layoutRankCols = () => {
    const w = gridEl.clientWidth || wrap.clientWidth || window.innerWidth || 1080;
    const colCount = Math.max(1, Math.min(6, Math.floor((w + 14) / 280)));
    if (colCount === lastColCount && gridEl.childElementCount === colCount) return;
    lastColCount = colCount;
    clear(gridEl);
    const cols = Array.from({ length: colCount }, () => el("div", { class: "vr-rank-col" }));
    cardEls.forEach((card, idx) => cols[idx % colCount].append(card));
    gridEl.append(...cols);
  };
  wrap.append(gridEl);
  layoutRankCols();
  if (typeof ResizeObserver === "function") {
    let roRaf = 0;
    const ro = new ResizeObserver(() => {
      if (!gridEl.isConnected) {
        ro.disconnect();
        return;
      }
      if (roRaf) return;
      roRaf = requestAnimationFrame(() => {
        roRaf = 0;
        if (gridEl.isConnected) layoutRankCols();
      });
    });
    ro.observe(gridEl);
  }
}

function makeIdemKey(prefix = "cli") {
  return `${prefix}-${randomId()}`;
}

function cloudPlatformLabel(plat) {
  switch (plat) {
    case "wechat_channels": return "视频号";
    case "xiaohongshu": return "小红书";
    case "douyin": return "抖音";
    default: return "公众号";
  }
}

const VIRAL_AUTO_UNLOCK_KEY = "hw_viral_auto_unlock";

function readViralAutoUnlock() {
  try {
    return window.localStorage.getItem(VIRAL_AUTO_UNLOCK_KEY) === "1";
  } catch {
    return false;
  }
}

function writeViralAutoUnlock(on) {
  try {
    if (on) window.localStorage.setItem(VIRAL_AUTO_UNLOCK_KEY, "1");
    else window.localStorage.removeItem(VIRAL_AUTO_UNLOCK_KEY);
  } catch {
    // ignore
  }
}

function cloudLibraryBadge(acc) {
  const tier = acc?.cloudParams?.libraryTier || (acc?.platform === "xiaohongshu" || acc?.platform === "douyin" ? "premium" : "broad");
  return tier === "premium" ? "精选库·次日更新" : "全量库·次日更新";
}

/**
 * Open a transparent pre-flight quote confirmation modal before syncing cloud accounts.
 * Supports optional user-controlled auto-unlock pay-as-you-go mode (#877).
 */
export async function openCloudSyncConfirmModal(cloudAccounts, { onSynced, openWallet } = {}) {
  if (!Array.isArray(cloudAccounts) || !cloudAccounts.length) return;
  const selectedIds = new Set(cloudAccounts.map((a) => a.id));
  let forceRefresh = false;
  let quoteResp = null;
  let quoteErr = "";
  let loadingQuote = true;
  let syncing = false;
  let autoUnlock = readViralAutoUnlock();

  const shell = el("div", { class: "vr-cloud-confirm col", style: { gap: "12px" } });
  const foot = el("div", { class: "vr-add-foot row" });

  async function refreshQuote() {
    const ids = cloudAccounts.filter((a) => selectedIds.has(a.id)).map((a) => a.id);
    if (!ids.length) {
      quoteResp = { enabled: true, balanceCents: quoteResp?.balanceCents ?? 0, totalCents: 0, sufficient: true, items: [] };
      quoteErr = "";
      loadingQuote = false;
      paint();
      return;
    }
    loadingQuote = true;
    quoteErr = "";
    paint();
    try {
      quoteResp = await api("POST", "/api/viral/cloud/quote", {
        accountIds: ids,
        forceRefresh,
      });
    } catch (err) {
      quoteResp = null;
      quoteErr = err?.message || "获取云端报价失败";
    } finally {
      loadingQuote = false;
      paint();
    }
  }

  function paint() {
    clear(shell);
    clear(foot);

    if (quoteErr) {
      const needLogin = /登录|401/.test(quoteErr);
      shell.append(
        el("div", { class: "vr-cloud-err" }, quoteErr),
        needLogin
          ? el("div", { class: "muted", style: { fontSize: "12.5px" } }, "请先点击左下角账号区域登录手绘风账号后再使用云端同步。")
          : null
      );
      foot.append(el("button", { type: "button", class: "btn", onClick: () => closeModal() }, "关闭"));
      return;
    }

    const activeAccounts = cloudAccounts.filter((a) => selectedIds.has(a.id));
    const items = Array.isArray(quoteResp?.items) ? quoteResp.items : [];
    const quoteByAccId = new Map();
    activeAccounts.forEach((acc, idx) => {
      if (items[idx]) quoteByAccId.set(acc.id, items[idx]);
    });

    const totalCents = Number(quoteResp?.totalCents || 0);
    const balanceCents = Number(quoteResp?.balanceCents || 0);
    const sufficient = Boolean(quoteResp?.sufficient ?? (balanceCents >= totalCents));
    const enabled = quoteResp ? Boolean(quoteResp.enabled) : true;

    let freeCnt = 0;
    let cacheCnt = 0;
    let missCnt = 0;
    for (const it of items) {
      if (it.entitled) freeCnt++;
      else if (it.cacheHit) cacheCnt++;
      else missCnt++;
    }

    if (!loadingQuote && quoteResp && !enabled) {
      shell.append(el("div", { class: "vr-cloud-err" }, "云端爆款数据服务暂未开启，请稍后再试。"));
      foot.append(el("button", { type: "button", class: "btn", onClick: () => closeModal() }, "关闭"));
      return;
    }

    shell.append(
      el("div", { class: "vr-cloud-quote-summary" },
        el("div", { class: "vr-cloud-quote-row" },
          el("span", null, `已选云端对标号（${activeAccounts.length} / ${cloudAccounts.length} 个）`),
          el("strong", { style: { fontSize: "16px", color: loadingQuote ? "var(--ink-muted)" : (totalCents === 0 ? "#176037" : "var(--accent)") } },
            loadingQuote ? "核价中…" : (totalCents === 0 ? "¥0.00（免费复看）" : fmtYuanCents(totalCents))
          )
        ),
        !loadingQuote && activeAccounts.length > 0
          ? el("div", { class: "vr-cloud-quote-pills" },
              freeCnt > 0 ? el("span", { class: "vr-cloud-pill is-free" }, `✓ 24h已解锁免费 ×${freeCnt}`) : null,
              cacheCnt > 0 ? el("span", { class: "vr-cloud-pill is-cache" }, `⚡ 24h缓存5折 ×${cacheCnt}`) : null,
              missCnt > 0 ? el("span", { class: "vr-cloud-pill is-miss" }, `☁ 红狐官网同价拉取 ×${missCnt}`) : null
            )
          : null,
        el("label", { class: "row", style: { gap: "6px", alignItems: "center", fontSize: "12px", cursor: "pointer", marginTop: "2px" } },
          el("input", {
            type: "checkbox",
            checked: autoUnlock,
            disabled: syncing,
            onChange: (e) => {
              autoUnlock = Boolean(e.currentTarget.checked);
              writeViralAutoUnlock(autoUnlock);
            },
          }),
          el("span", null, "下次自动解锁扣费，不再每次提示（可在热门榜单顶部随时关闭）")
        ),
        el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px", flexWrap: "wrap", marginTop: "2px" } },
          el("span", { class: "muted", style: { fontSize: "12px" } },
            quoteResp
              ? `现金余额 ${fmtYuanCents(balanceCents)} · 网页端与桌面端记录互通，24 小时内重复查看免费，失败全额退回`
              : "正在核对 24 小时内记录与费用…"
          ),
          el("label", { class: "row", style: { gap: "5px", alignItems: "center", fontSize: "12px", cursor: "pointer" } },
            el("input", {
              type: "checkbox",
              checked: forceRefresh,
              disabled: loadingQuote || syncing,
              onChange: (e) => {
                forceRefresh = Boolean(e.currentTarget.checked);
                void refreshQuote();
              },
            }),
            el("span", null, "强制刷新最新（按原价）")
          )
        )
      ),
      el("div", { class: "vr-cloud-acc-list" },
        ...cloudAccounts.map((acc) => {
          const checked = selectedIds.has(acc.id);
          const q = quoteByAccId.get(acc.id);
          const tagText = !checked
            ? "未选中"
            : (loadingQuote || !q
                ? "核价中…"
                : (q.passCovered
                    ? "包内免费"
                    : (q.entitled
                        ? "24h免费复看"
                        : (q.cacheHit ? `超额半价 ${fmtYuanCents(q.priceCents)}` : `超额原价 ${fmtYuanCents(q.priceCents)}`))));
          const tagCls = !checked ? "" : ((q?.passCovered || q?.entitled) ? "is-free" : (q?.cacheHit ? "is-cache" : "is-miss"));
          return el("label", { class: "vr-cloud-acc-row", style: { cursor: cloudAccounts.length > 1 ? "pointer" : "default", opacity: checked ? 1 : 0.55 } },
            el("div", { class: "row", style: { gap: "8px", alignItems: "center", minWidth: 0, flex: 1 } },
              cloudAccounts.length > 1
                ? el("input", {
                    type: "checkbox",
                    checked,
                    disabled: syncing,
                    onChange: (e) => {
                      if (e.currentTarget.checked) selectedIds.add(acc.id);
                      else selectedIds.delete(acc.id);
                      void refreshQuote();
                    },
                  })
                : null,
              el("span", { class: "vr-cloud-acc-name" }, `${cloudPlatformLabel(acc.platform)} · ${acc.name}`),
              el("span", { class: "vr-cloud-pill", style: { fontSize: "10.5px", padding: "1px 6px" } }, cloudLibraryBadge(acc))
            ),
            el("span", { class: `vr-cloud-pill ${tagCls}` }, tagText)
          );
        })
      )
    );

    if (!loadingQuote && quoteResp && activeAccounts.length > 0 && !sufficient) {
      shell.append(
        el("div", { class: "vr-cloud-err" }, `现金余额不足（本次需 ${fmtYuanCents(totalCents)}，当前可用 ${fmtYuanCents(balanceCents)}），请先充值或减少勾选账号。`)
      );
      foot.append(
        el("button", { type: "button", class: "btn", onClick: () => closeModal() }, "取消"),
        el("button", {
          type: "button",
          class: "btn btn-primary",
          onClick: () => {
            closeModal();
            openWalletRecharge(openWallet);
          },
        }, "去充值 ↗")
      );
      return;
    }

    const runBtn = el("button", {
      type: "button",
      class: "btn btn-primary",
      disabled: loadingQuote || syncing || !activeAccounts.length || !quoteResp,
      onClick: async () => {
        if (!activeAccounts.length || syncing) return;
        syncing = true;
        runBtn.disabled = true;
        runBtn.textContent = "正在同步云端数据…";
        try {
          const res = await api("POST", "/api/viral/cloud/sync", {
            accountIds: activeAccounts.map((a) => a.id),
            forceRefresh,
          });
          const synced = Number(res?.synced || 0);
          const failed = Number(res?.failed || 0);
          const charged = Number(res?.totalChargedCents || 0);
          const added = (res?.results || []).reduce((sum, r) => sum + Number(r.added || 0), 0);
          closeModal();
          const parts = [`已同步 ${synced} 个云端账号`];
          if (added > 0) parts.push(`新增 ${added} 条动态`);
          if (charged > 0) parts.push(`扣费 ${fmtYuanCents(charged)}`);
          else parts.push("本次免费复看");
          if (failed > 0) parts.push(`${failed} 个失败（未扣费）`);
          const failures = (res?.results || []).filter((r) => !r?.ok && r?.error).slice(0, 3);
          if (failures.length) parts.push(`原因：${failures.map((r) => `${r.name || "账号"}：${r.error}`).join("；")}`);
          toast(parts.join(" · "));
          if (onSynced) await onSynced(res);
        } catch (err) {
          syncing = false;
          toast(err?.message || "云端同步失败");
          paint();
        }
      },
    }, loadingQuote
      ? "核对报价中…"
      : (!activeAccounts.length
          ? "请至少勾选 1 个账号"
          : (totalCents === 0 ? "免费同步最新内容" : `确认云端同步 (${fmtYuanCents(totalCents)})`)));

    foot.append(
      el("button", { type: "button", class: "btn", disabled: syncing, onClick: () => closeModal() }, "取消"),
      runBtn
    );
  }

  paint();
  showModal("☁ 云端对标同步确认", el("div", { class: "col", style: { gap: "12px" } }, shell, foot), [], {
    hideFooter: true,
    className: "modal-works-dir-migrate",
  });
  void refreshQuote();
}

/**
 * Renders the "☁ 搜索公众号 / 视频号" pane inside the "添加对标号" modal.
 */
export function renderCloudAccountSearchPane(container, footContainer, { groupInput, initialPlatform, onAccountAdded, openBillingHistory } = {}) {
  clear(container);
  clear(footContainer);

  const SEARCH_PROFILES = [
    { id: "wechat_premium", platform: "wechat_article", libraryTier: "premium", action: "wechat.search_users_premium", label: "公众号 · 精选库", badge: "精选库·次日更新", ph: "输入公众号名称或微信号（如：少数派、量子位）" },
    { id: "wechat_broad", platform: "wechat_article", libraryTier: "broad", action: "wechat.search_users", label: "公众号 · 全量库", badge: "全量库·次日更新", ph: "输入任意长尾公众号名称或微信号" },
    { id: "xhs_premium", platform: "xiaohongshu", libraryTier: "premium", action: "xhs.search_users", label: "小红书 · 精选库", badge: "精选库·次日更新", ph: "输入小红书博主昵称或小红书号" },
    { id: "douyin_premium", platform: "douyin", libraryTier: "premium", action: "douyin.search_users", label: "抖音 · 精选库", badge: "精选库·次日更新", ph: "输入抖音达人昵称或抖音号" },
    { id: "douyin_broad", platform: "douyin", libraryTier: "broad", action: "douyin.search_users_broad", label: "抖音 · 全量库", badge: "全量库·次日更新", ph: "输入任意抖音博主昵称（大盘全量库）" },
    { id: "channels_broad", platform: "wechat_channels", libraryTier: "broad", action: "channels.search_users", label: "视频号 · 全量库", badge: "全量库·次日更新", ph: "输入视频号博主名称关键词" },
  ];
  let profile = SEARCH_PROFILES.find((p) => p.platform === initialPlatform) || SEARCH_PROFILES[0];
  let lastQuote = null;
  let lastResults = [];
  let searching = false;
  const passBannerEl = el("div", { class: "vr-cloud-radar-strip", style: { margin: 0, padding: "10px 12px" } },
    el("div", { class: "col", style: { gap: "4px", minWidth: 0, flex: 1 } },
      el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } },
        el("span", { class: "vr-cloud-pill is-cache" }, "24h 共享缓存 5 折 ¥0.02 起 · 红狐官网同价 ¥0.04 起"),
        el("span", { class: "vr-cloud-pill is-free" }, "24 小时内免费复看 · 失败全额退费")
      ),
      el("span", { class: "muted", style: { fontSize: "12px" } },
        "纯按次透明计费、绝不加价；加入追踪后仅在手动点击「立即巡检」时触发同步，绝不后台偷扣。"
      )
    ),
    el("button", {
      type: "button",
      class: "btn btn-sm",
      style: { flexShrink: 0 },
      onClick: () => (openBillingHistory || openCloudBillingHistoryModal)(),
    }, "🧾 计费明细")
  );

  const kwInput = el("input", {
    type: "search",
    class: "input",
    placeholder: profile.ph,
    style: { flex: "1" },
  });
  const quoteLine = el("div", { class: "vr-cloud-search-quote muted" }, "输入关键词后自动核对 24h 缓存与报价（缓存 5 折 ¥0.02，红狐官网同价 ¥0.04）");
  const resultWrap = el("div", { class: "vr-cloud-search-results" });
  const errLine = el("div", { class: "vr-add-error" });

  const searchBtn = el("button", {
    type: "button",
    class: "btn btn-primary btn-sm",
    onClick: () => void runSearch(),
  }, "搜索");

  function currentAction() {
    return profile.action;
  }

  let quoteTimer = null;
  async function refreshQuote() {
    const kw = kwInput.value.trim();
    if (!kw) {
      lastQuote = null;
      quoteLine.textContent = "输入关键词后自动核对 24h 缓存与报价（缓存 5 折 ¥0.02，红狐官网同价 ¥0.04）";
      searchBtn.textContent = "搜索";
      return;
    }
    quoteLine.textContent = "正在核对 24h 缓存报价…";
    try {
      const res = await api("POST", "/api/viral/cloud/quote", {
        action: currentAction(),
        params: { keyword: kw, page: 1 },
      });
      const q = res?.items?.[0] || null;
      lastQuote = q;
      if (!res?.enabled || !q?.enabled) {
        quoteLine.textContent = "云端搜索服务暂未开启";
        searchBtn.textContent = "搜索";
        return;
      }
      const bal = fmtYuanCents(res?.balanceCents || 0);
      if (q.status === "empty_cache_free") {
        quoteLine.textContent = `⚡ 近期查无该账号（7 天免费缓存，本次 ¥0.00，建议换简称或贴视频号分享链接） · 余额 ${bal}`;
        searchBtn.textContent = "免费复查";
      } else if (q.passCovered) {
        quoteLine.textContent = `✓ 使用 30 天畅看包搜号额度，本次 ¥0.00（${profile.badge}）`;
        searchBtn.textContent = "包内免费搜索";
      } else if (q.entitled) {
        quoteLine.textContent = `✓ 当前关键词 24h 内已解锁，本次免费搜索 · 余额 ${bal}`;
        searchBtn.textContent = "免费搜索";
      } else if (q.cacheHit) {
        quoteLine.textContent = `⚡ 命中 24h 共享缓存 · 半价 ${fmtYuanCents(q.priceCents)} · 余额 ${bal}`;
        searchBtn.textContent = `${fmtYuanCents(q.priceCents)} 搜索`;
      } else {
        quoteLine.textContent = `☁ 实时搜索 · 原价 ${fmtYuanCents(q.priceCents)} · 余额 ${bal}`;
        searchBtn.textContent = `${fmtYuanCents(q.priceCents)} 搜索`;
      }
    } catch (err) {
      lastQuote = null;
      quoteLine.textContent = err?.message || "需登录手绘风账号后才可使用云端搜索";
      searchBtn.textContent = "搜索";
    }
  }

  kwInput.addEventListener("input", () => {
    clearTimeout(quoteTimer);
    quoteTimer = setTimeout(() => void refreshQuote(), 380);
  });
  kwInput.addEventListener("keydown", (e) => {
    if (e.key === "Enter") {
      e.preventDefault();
      void runSearch();
    }
  });

  function paintResults() {
    clear(resultWrap);
    if (!lastResults.length) return;
    for (const acc of lastResults) {
      const m = acc.metrics || {};
      const addBtn = el("button", {
        type: "button",
        class: "btn btn-primary btn-sm",
        onClick: async () => {
          addBtn.disabled = true;
          addBtn.textContent = "加入中…";
          try {
            const res = await api("POST", "/api/viral/cloud/accounts", {
              platform: acc.platform || profile.platform,
              libraryTier: profile.libraryTier,
              name: acc.name || acc.title || acc.authorName || "",
              account: acc.account || acc.id || "",
              wxId: acc.wxId || "",
              bizInfo: acc.bizInfo || "",
              userId: acc.userId || acc.id || "",
              secUid: acc.secUid || "",
              avatarUrl: acc.avatarUrl || acc.authorAvatar || "",
              bio: acc.bio || acc.summary || "",
              followers: Number(m.followers || 0),
              group: groupInput ? groupInput.value.trim() : "",
              bindPassSlot: false,
            });
            addBtn.textContent = res?.created ? "✓ 已加入" : "✓ 已更新";
            toast(`已加入云端对标：${acc.name || acc.title || ""}（${profile.badge} · 点击「↻ 立即巡检」按次同步）`);
            if (onAccountAdded) await onAccountAdded(res?.account);
          } catch (err) {
            addBtn.disabled = false;
            addBtn.textContent = "＋ 追踪";
            toast(err?.message || "加入失败");
          }
        },
      }, "＋ 追踪");

      const isChannels = (acc.platform || profile.platform) === "wechat_channels";
      const rawId = String(acc.account || acc.userId || acc.id || "").trim();
      const showId = !isChannels && Boolean(rawId) && !/^v2_[0-9a-f]{16,}/i.test(rawId) && !/@finder$/i.test(rawId);
      const metaLineText = [
        showId ? `ID: ${rawId}` : "",
        m.followers ? `${fmtShortNum(m.followers)} 粉` : "",
        m.works ? `${m.works} 作品` : "",
        acc.verifyInfo || "",
      ].filter(Boolean).join(" · ");
      const bioText = String(acc.bio || acc.summary || "").trim();

      resultWrap.append(
        el("div", { class: "vr-cloud-search-card" },
          (acc.avatarUrl || acc.authorAvatar)
            ? el("img", { class: "vr-creator-ava", style: { width: "36px", height: "36px" }, src: viralCoverImg(acc.avatarUrl || acc.authorAvatar), alt: "" })
            : el("span", { class: "vr-plat-badge is-wx", style: { position: "static" } }, cloudPlatformLabel(profile.platform)),
          el("div", { class: "col", style: { gap: "3px", minWidth: 0, flex: "1" } },
            el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } },
              el("strong", { style: { fontSize: "13.5px" } }, acc.name || acc.title || (!isChannels ? acc.account : "") || "未命名账号"),
              el("span", { class: "vr-cloud-pill", style: { fontSize: "10.5px", padding: "1px 6px" } }, profile.badge)
            ),
            metaLineText
              ? el("span", { class: "muted", style: { fontSize: "11.5px" } }, metaLineText)
              : null,
            bioText
              ? el("span", { class: "muted vr-cloud-search-bio" }, bioText)
              : (!metaLineText ? el("span", { class: "muted", style: { fontSize: "11.5px" } }, "暂无简介") : null)
          ),
          addBtn
        )
      );
    }
  }

  let lastSearchRetryKey = "";
  let lastSearchRetrySig = "";
  async function runSearch() {
    const kw = kwInput.value.trim();
    if (!kw || searching) return;
    const act = currentAction();
    const sig = `${act}::${kw}`;
    if (!lastSearchRetryKey || lastSearchRetrySig !== sig) {
      lastSearchRetryKey = makeIdemKey("search");
      lastSearchRetrySig = sig;
    }
    searching = true;
    clear(errLine);
    searchBtn.disabled = true;
    searchBtn.textContent = "搜索中…";
    try {
      const res = await api("POST", "/api/viral/cloud/query", {
        action: act,
        params: { keyword: kw, page: 1 },
        idempotencyKey: lastSearchRetryKey,
      });
      // Rotate key after a successful response so future fresh searches get a new key.
      lastSearchRetryKey = "";
      lastSearchRetrySig = "";
      lastResults = Array.isArray(res?.items) ? res.items : [];
      if (!lastResults.length) {
        errLine.textContent = res?.emptyMessage || "未找到匹配账号，可以换个简称再试。";
      } else {
        const charged = Number(res?.billing?.chargedCents || 0);
        toast(charged > 0 ? `找到 ${lastResults.length} 个账号（已扣费 ${fmtYuanCents(charged)}）` : `找到 ${lastResults.length} 个账号（已解锁免费）`);
      }
      paintResults();
      void refreshQuote();
    } catch (err) {
      clear(errLine);
      const rawMsg = String(err?.message || "云端搜索失败");
      const friendlyMsg = /origin web server|cloudflare/i.test(rawMsg)
        ? "云端数据服务暂时波动，本次未扣费，请点击右侧重试"
        : rawMsg;
      errLine.append(
        el("span", null, friendlyMsg),
        " ",
        el("button", {
          type: "button",
          class: "btn-link",
          style: { fontSize: "12px", marginLeft: "6px" },
          onClick: () => void runSearch(),
        }, "↻ 立即重试（不重复扣费）")
      );
    } finally {
      searching = false;
      searchBtn.disabled = false;
      if (!lastQuote) searchBtn.textContent = "搜索";
    }
  }

  const platBar = el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } });
  function paintPlatBar() {
    clear(platBar);
    for (const p of SEARCH_PROFILES) {
      platBar.append(el("button", {
        type: "button",
        class: "pp-pack-pill" + (profile.id === p.id ? " is-active" : ""),
        onClick: () => {
          if (profile.id === p.id) return;
          profile = p;
          kwInput.placeholder = p.ph;
          lastResults = [];
          errLine.textContent = "";
          paintPlatBar();
          paintResults();
          void refreshQuote();
        },
      }, p.label));
    }
  }
  paintPlatBar();

  container.append(
    passBannerEl,
    platBar,
    el("div", { class: "row", style: { gap: "8px", alignItems: "center" } }, kwInput, searchBtn),
    quoteLine,
    groupInput ? el("div", { class: "col", style: { gap: "4px" } }, groupInput) : null,
    errLine,
    resultWrap
  );

  footContainer.append(
    el("button", { type: "button", class: "btn", onClick: () => closeModal() }, "完成关闭")
  );
  setTimeout(() => kwInput.focus(), 40);
}

/**
 * Renders TAB 2: 🏆 热门榜单 inside the desktop client Viral view.
 */
const HOT_RANKS_STATE_KEY = "handraw_viral_hot_ranks_state";
const HOT_RANKS_CATALOG_KEY = "handraw_viral_hot_ranks_catalog_v1";
const sharedRankMemCache = new Map();
const sharedCachedKeySet = new Set();
let sharedHotRankSelection = null;
let sharedHotRankCatalog = loadSavedHotRankCatalog();
let sharedHotRankCatalogSynced = false;

function loadSavedHotRankCatalog() {
  try {
    const raw = window.localStorage.getItem(HOT_RANKS_CATALOG_KEY);
    if (raw) {
      const parsed = JSON.parse(raw);
      if (parsed && typeof parsed === "object" && Array.isArray(parsed.ranks) && parsed.ranks.length > 0) {
        return parsed;
      }
    }
  } catch {}
  return null;
}

function saveHotRankCatalog(cat) {
  if (!cat || typeof cat !== "object" || !Array.isArray(cat.ranks) || !cat.ranks.length) return;
  try {
    window.localStorage.setItem(HOT_RANKS_CATALOG_KEY, JSON.stringify(cat));
  } catch {}
}

function loadSavedHotRankState() {
  if (sharedHotRankSelection) return { ...sharedHotRankSelection };
  try {
    const raw = window.localStorage.getItem(HOT_RANKS_STATE_KEY) || window.sessionStorage.getItem(HOT_RANKS_STATE_KEY);
    if (raw) {
      const parsed = JSON.parse(raw);
      if (parsed && typeof parsed === "object") {
        sharedHotRankSelection = parsed;
        return { ...parsed };
      }
    }
  } catch {}
  return {};
}

function saveHotRankState(rs) {
  if (!rs?.action) return;
  const snap = {
    action: String(rs.action || ""),
    category: String(rs.category || ""),
    platformId: rs.platformId ?? 2,
    date: String(rs.date || ""),
  };
  sharedHotRankSelection = snap;
  try {
    window.localStorage.setItem(HOT_RANKS_STATE_KEY, JSON.stringify(snap));
  } catch {}
}

export function createHotRanksController({ onSavedToVault, onTrackedAccount, onOpenRankItem, openWallet, onSearchTopic } = {}) {
  const localMemCache = sharedRankMemCache;
  const cachedKeySet = sharedCachedKeySet;
  const restored = loadSavedHotRankState();
  let selectionSeq = 0;

  const rankState = {
    catalog: sharedHotRankCatalog,
    catalogLoaded: Boolean(sharedHotRankCatalog),
    catalogError: "",
    action: restored.action || "",
    category: restored.category || "",
    platformId: restored.platformId ?? 2,
    date: restored.date || "",
    quote: null,
    balanceCents: null,
    quoteLoading: false,
    quoteError: "",
    result: null,
    localCache: null, // { hit, fresh, fetchedAt, expiresAt }
    querying: false,
    error: "",
    notice: "",
    autoLoadedKey: "",
    savedKeys: new Set(),
  };

  function currentRankMeta() {
    return (rankState.catalog?.ranks || []).find((r) => r.action === rankState.action) || null;
  }

  function currentScope() {
    const meta = currentRankMeta();
    if (!meta) return "";
    if (Array.isArray(meta.categories) && meta.categories.length && rankState.category) {
      return String(rankState.category);
    }
    if (Array.isArray(meta.platforms) && meta.platforms.length) {
      return String(rankState.platformId ?? "");
    }
    return "";
  }

  function buildRankCacheKey(action, scope, date) {
    return `${String(action || "").trim()}|${String(scope || "").trim()}|${String(date || "").trim()}`;
  }

  function isLocalCacheFresh(expiresAt) {
    if (!expiresAt) return false;
    const ms = Date.parse(expiresAt);
    return Number.isFinite(ms) && Date.now() < ms;
  }

  function estimateLocalTTLMs(action, rankDate) {
    const today = rankState.catalog?.todayDate || "";
    if (rankDate && today && rankDate < today) return 30 * 24 * 3600 * 1000;
    const low = String(action || "").toLowerCase();
    if (low.includes("surge") || low.includes("hot_search") || low.includes("realtime")) {
      return 30 * 60 * 1000;
    }
    return 12 * 3600 * 1000;
  }

  async function refreshLocalCacheIndex() {
    try {
      const res = await api("GET", "/api/viral/cloud/rank-cache?list=1");
      cachedKeySet.clear();
      for (const it of (res?.items || [])) {
        if (it?.cacheKey) cachedKeySet.add(it.cacheKey);
      }
    } catch {}
  }

  async function activateCurrentSelection(hostEl) {
    if (!rankState.action) return;
    saveHotRankState(rankState);
    const seq = ++selectionSeq;
    const scope = currentScope();
    const key = buildRankCacheKey(rankState.action, scope, rankState.date);

    // L1: instant in-memory cache hit (0ms)
    const mem = localMemCache.get(key);
    if (mem?.result) {
      rankState.result = mem.result;
      rankState.localCache = {
        hit: true,
        fresh: isLocalCacheFresh(mem.expiresAt),
        fetchedAt: mem.fetchedAt,
        expiresAt: mem.expiresAt,
      };
      rankState.quote = null;
      rankState.quoteLoading = false;
      rankState.quoteError = "";
      rankState.error = "";
      rankState.notice = "";
      render(hostEl);
      return;
    }

    // L2: local SQLite cache lookup (<2ms, survives app restarts & offline)
    try {
      const res = await api("GET", `/api/viral/cloud/rank-cache?key=${encodeURIComponent(key)}`);
      if (seq !== selectionSeq) return;
      if (res?.hit && res?.result) {
        const entry = {
          result: res.result,
          fetchedAt: res.fetchedAt || "",
          expiresAt: res.expiresAt || "",
        };
        localMemCache.set(key, entry);
        cachedKeySet.add(key);
        rankState.result = entry.result;
        rankState.localCache = {
          hit: true,
          fresh: Boolean(res.fresh) && isLocalCacheFresh(entry.expiresAt),
          fetchedAt: entry.fetchedAt,
          expiresAt: entry.expiresAt,
        };
        rankState.quote = null;
        rankState.quoteLoading = false;
        rankState.quoteError = "";
        rankState.error = "";
        rankState.notice = "";
        render(hostEl);
        return;
      }
    } catch {}

    if (seq !== selectionSeq) return;
    rankState.localCache = null;
    void fetchQuote(hostEl);
  }

  function currentParams() {
    const meta = currentRankMeta();
    if (!meta) return {};
    const p = {};
    if (rankState.date) p.date = rankState.date;
    if (Array.isArray(meta.categories) && meta.categories.length && rankState.category) {
      p.category = rankState.category;
    }
    if (Array.isArray(meta.platforms) && meta.platforms.length) {
      p.platform = rankState.platformId;
    }
    return p;
  }

  function normalizeSelectionWithCatalog(res) {
    const ranks = Array.isArray(res?.ranks) ? res.ranks : [];
    const savedRank = rankState.action ? ranks.find((r) => r.action === rankState.action) : null;
    if (savedRank) {
      if (Array.isArray(savedRank.categories) && savedRank.categories.length) {
        if (!rankState.category || !savedRank.categories.includes(rankState.category)) {
          rankState.category = savedRank.defaultCategory || savedRank.categories[0] || "";
        }
      }
      if (Array.isArray(savedRank.platforms) && savedRank.platforms.length) {
        if (!savedRank.platforms.some((p) => p.id === rankState.platformId)) {
          rankState.platformId = savedRank.defaultPlatform || savedRank.platforms[0]?.id || 2;
        }
      }
      if (!rankState.date) {
        rankState.date = savedRank.action === "rank.wechat_dark_horse"
          ? (res?.defaultMondayDate || res?.defaultRankDate || "")
          : (savedRank.action === "rank.hotspot"
              ? (res?.todayDate || res?.defaultRankDate || "")
              : (res?.defaultRankDate || ""));
      }
    } else {
      const first = ranks.find((r) => r.enabled) || ranks[0];
      if (first) applyRankDefaults(first, res);
    }
  }

  async function refreshCatalogInBackground(hostEl) {
    if (sharedHotRankCatalogSynced) return;
    sharedHotRankCatalogSynced = true;
    try {
      const fresh = await api("GET", "/api/viral/cloud/catalog");
      if (!fresh || !Array.isArray(fresh.ranks) || !fresh.ranks.length) {
        sharedHotRankCatalogSynced = false;
        return;
      }
      const prevSig = JSON.stringify(rankState.catalog || null);
      const nextSig = JSON.stringify(fresh);
      sharedHotRankCatalog = fresh;
      saveHotRankCatalog(fresh);
      rankState.catalog = fresh;
      if (prevSig !== nextSig && hostEl?.isConnected) {
        render(hostEl);
      }
    } catch {
      sharedHotRankCatalogSynced = false;
    }
  }

  let activeHostEl = null;

  function isCurrentlyInsufficient() {
    const q = rankState.quote;
    return Boolean(q && !q.entitled && rankState.balanceCents !== null && rankState.balanceCents < q.priceCents);
  }

  async function loadCatalog(hostEl, force = false) {
    activeHostEl = hostEl;
    if (rankState.catalogLoaded && rankState.catalog && !force) {
      normalizeSelectionWithCatalog(rankState.catalog);
      render(hostEl);
      const tasks = [];
      if (cachedKeySet.size === 0) {
        tasks.push(
          refreshLocalCacheIndex().then(() => {
            if (cachedKeySet.size > 0 && hostEl?.isConnected) render(hostEl);
          })
        );
      }
      if (rankState.action && !rankState.result && !rankState.quoteLoading) {
        if (!rankState.quote) {
          tasks.push(activateCurrentSelection(hostEl));
        } else if (isCurrentlyInsufficient()) {
          tasks.push(fetchQuote(hostEl));
        }
      }
      void refreshCatalogInBackground(hostEl);
      if (tasks.length) await Promise.all(tasks);
      return;
    }
    rankState.catalogError = "";
    render(hostEl);
    try {
      const [res] = await Promise.all([
        api("GET", "/api/viral/cloud/catalog"),
        refreshLocalCacheIndex(),
      ]);
      sharedHotRankCatalog = res;
      sharedHotRankCatalogSynced = true;
      saveHotRankCatalog(res);
      rankState.catalog = res;
      rankState.catalogLoaded = true;
      normalizeSelectionWithCatalog(res);
      render(hostEl);
      if (rankState.action) await activateCurrentSelection(hostEl);
    } catch (err) {
      rankState.catalogLoaded = true;
      rankState.catalogError = err?.message || "读取热门榜单目录失败";
      render(hostEl);
    }
  }

  function applyRankDefaults(rank, cat) {
    rankState.action = rank.action;
    rankState.category = rank.defaultCategory || rank.categories?.[0] || "";
    rankState.platformId = rank.defaultPlatform || rank.platforms?.[0]?.id || 2;
    rankState.date = rank.action === "rank.wechat_dark_horse"
      ? (cat?.defaultMondayDate || cat?.defaultRankDate || "")
      : (rank.action === "rank.hotspot"
          ? (cat?.todayDate || cat?.defaultRankDate || "")
          : (cat?.defaultRankDate || ""));
    rankState.result = null;
    rankState.localCache = null;
    rankState.quote = null;
    rankState.error = "";
    rankState.notice = "";
    rankState.autoLoadedKey = "";
    saveHotRankState(rankState);
  }

  async function fetchQuote(hostEl, { allowAutoLoad = true } = {}) {
    if (!rankState.action) return;
    rankState.quoteLoading = true;
    rankState.quoteError = "";
    render(hostEl);
    try {
      const res = await api("POST", "/api/viral/cloud/quote", {
        action: rankState.action,
        params: currentParams(),
      });
      const q = res?.items?.[0] || null;
      rankState.quote = q;
      rankState.balanceCents = typeof res?.balanceCents === "number" ? res.balanceCents : null;
      rankState.quoteLoading = false;
      render(hostEl);
      // Auto-load when already entitled (¥0) OR user explicitly enabled auto-unlock and balance is sufficient (#877)
      if (!allowAutoLoad) return;
      const autoOn = readViralAutoUnlock();
      const canAutoCharge = Boolean(autoOn && q && q.enabled && rankState.balanceCents !== null && rankState.balanceCents >= q.priceCents);
      if (q && q.enabled && (q.entitled || canAutoCharge)) {
        const loadKey = `${q.cacheKey}:${q.snapshotId || "live"}:${q.entitled ? "ent" : "auto"}`;
        if (rankState.autoLoadedKey !== loadKey) {
          rankState.autoLoadedKey = loadKey;
          void runQuery(hostEl, false, Boolean(q.entitled));
        }
      }
    } catch (err) {
      rankState.quoteLoading = false;
      rankState.quote = null;
      rankState.quoteError = err?.message || "获取报价失败";
      render(hostEl);
    }
  }

  async function runQuery(hostEl, forceRefresh = false, silentNotice = false) {
    if (!rankState.action || rankState.querying) return;
    rankState.querying = true;
    rankState.error = "";
    if (!silentNotice) rankState.notice = "";
    render(hostEl);
    try {
      const res = await api("POST", "/api/viral/cloud/query", {
        action: rankState.action,
        params: currentParams(),
        forceRefresh,
        idempotencyKey: makeIdemKey("rank"),
      });
      rankState.result = res;
      const nowIso = new Date().toISOString();
      const expIso = new Date(Date.now() + estimateLocalTTLMs(rankState.action, rankState.date)).toISOString();
      const cacheKey = buildRankCacheKey(rankState.action, currentScope(), rankState.date);
      localMemCache.set(cacheKey, { result: res, fetchedAt: nowIso, expiresAt: expIso });
      cachedKeySet.add(cacheKey);
      rankState.localCache = { hit: true, fresh: true, fetchedAt: nowIso, expiresAt: expIso };
      if (typeof res?.billing?.balanceCents === "number") {
        rankState.balanceCents = res.billing.balanceCents;
      }
      const charged = Number(res?.billing?.chargedCents || 0);
      if (!silentNotice) {
        if (charged === 0) rankState.notice = "当前快照已解锁，本次免费复看（已存入本地缓存）。";
        else if (res?.billing?.cacheHit) rankState.notice = `命中 24h 共享缓存，已半价扣费 ${fmtYuanCents(charged)}（已存入本地缓存）。`;
        else rankState.notice = `已实时拉取最新榜单并扣费 ${fmtYuanCents(charged)}（已存入本地缓存，下次秒开）。`;
      }
      rankState.querying = false;
      render(hostEl);
      // Update quote silently without triggering a redundant auto-load
      void fetchQuote(hostEl, { allowAutoLoad: false });
    } catch (err) {
      rankState.querying = false;
      rankState.error = err?.message || "榜单拉取失败";
      render(hostEl);
    }
  }

  function render(hostEl) {
    if (!hostEl || !hostEl.isConnected) return;
    clear(hostEl);

    if (!rankState.catalogLoaded) {
      hostEl.append(el("div", { class: "vr-rank-empty muted" }, "正在读取全网爆款榜单目录…"));
      return;
    }
    if (rankState.catalogError) {
      hostEl.append(
        el("div", { class: "vr-cloud-err" }, rankState.catalogError),
        el("button", { type: "button", class: "btn btn-sm", style: { marginTop: "8px" }, onClick: () => void loadCatalog(hostEl, true) }, "重试")
      );
      return;
    }

    const ranks = rankState.catalog?.ranks || [];
    if (!ranks.length) {
      hostEl.append(el("div", { class: "vr-rank-empty muted" }, "暂无可用热门榜单"));
      return;
    }

    const meta = currentRankMeta();
    const q = rankState.quote;
    const serviceReady = Boolean(rankState.catalog?.enabled && meta?.enabled);
    const needLogin = /登录|401/.test(rankState.quoteError);
    const insufficient = Boolean(q && !q.entitled && rankState.balanceCents !== null && rankState.balanceCents < q.priceCents);

    // 1. Top Rank Switcher + Date Picker
    const dateInput = el("input", {
      type: "date",
      class: "input vr-rank-date",
      value: rankState.date,
      max: rankState.catalog?.todayDate || "",
      onChange: (e) => {
        rankState.date = e.currentTarget.value;
        rankState.result = null;
        rankState.localCache = null;
        rankState.autoLoadedKey = "";
        void activateCurrentSelection(hostEl);
      },
    });

    const autoOn = readViralAutoUnlock();
    const topBar = el("div", { class: "vr-rank-toolbar" },
      el("div", { class: "pp-pack-pills", role: "tablist", "aria-label": "热门榜单选择" },
        ...ranks.map((r) => el("button", {
          type: "button",
          role: "tab",
          class: "pp-pack-pill" + (r.action === rankState.action ? " is-active" : ""),
          onClick: () => {
            if (r.action === rankState.action) return;
            applyRankDefaults(r, rankState.catalog);
            const mainEl = hostEl.closest("main") || document.getElementById("main");
            if (mainEl) mainEl.scrollTop = 0;
            void activateCurrentSelection(hostEl);
          },
        }, r.label))
      ),
      el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } },
        el("button", {
          type: "button",
          class: "vr-auto-pill" + (autoOn ? " is-on" : ""),
          "aria-pressed": String(autoOn),
          title: autoOn
            ? "点击关闭自动扣费，恢复每次手动确认"
            : "点击开启后，切换榜单/分类/日期将直接按次自动解锁扣费，不再每次提示",
          onClick: () => {
            const next = !readViralAutoUnlock();
            writeViralAutoUnlock(next);
            toast(next ? "已开启自动解锁扣费，切换榜单将自动拉取" : "已关闭自动解锁扣费，恢复每次手动确认");
            render(hostEl);
            if (next && q && !q.entitled) void fetchQuote(hostEl);
          },
        }, autoOn ? "⚡ 自动解锁扣费：已开启（点此关闭）" : "🔒 自动解锁扣费：已关闭"),
        el("label", { class: "vr-rank-date-wrap" }, el("span", { class: "muted" }, "日期"), dateInput)
      )
    );

    // 2. Category / Platform sub-chips
    let subBar = null;
    if (meta && ((meta.categories && meta.categories.length) || (meta.platforms && meta.platforms.length))) {
      subBar = el("div", { class: "vr-rank-subchips" },
        ...(meta.categories || []).map((cat) => {
          const isCached = cachedKeySet.has(buildRankCacheKey(rankState.action, cat, rankState.date));
          return el("button", {
            type: "button",
            class: "vr-sample-chip" + (cat === rankState.category ? " is-active" : "") + (isCached ? " is-cached" : ""),
            title: isCached ? "本地已缓存，点击免费秒开" : "",
            onClick: () => {
              if (cat === rankState.category) return;
              rankState.category = cat;
              rankState.result = null;
              rankState.localCache = null;
              rankState.autoLoadedKey = "";
              const mainEl = hostEl.closest("main") || document.getElementById("main");
              if (mainEl) mainEl.scrollTop = 0;
              void activateCurrentSelection(hostEl);
            },
          }, cat);
        }),
        ...(meta.platforms || []).map((pl) => {
          const isCached = cachedKeySet.has(buildRankCacheKey(rankState.action, pl.id, rankState.date));
          return el("button", {
            type: "button",
            class: "vr-sample-chip" + (pl.id === rankState.platformId ? " is-active" : "") + (isCached ? " is-cached" : ""),
            title: isCached ? "本地已缓存，点击免费秒开" : "",
            onClick: () => {
              if (pl.id === rankState.platformId) return;
              rankState.platformId = pl.id;
              rankState.result = null;
              rankState.localCache = null;
              rankState.autoLoadedKey = "";
              const mainEl = hostEl.closest("main") || document.getElementById("main");
              if (mainEl) mainEl.scrollTop = 0;
              void activateCurrentSelection(hostEl);
            },
          }, pl.label);
        })
      );
    }

    // 3. Status pill & primary action button builder
    const lc = rankState.localCache;
    let statusPill = null;
    if (!serviceReady) {
      statusPill = el("span", { class: "vr-cloud-pill" }, "服务暂未开启");
    } else if (needLogin && !rankState.result) {
      statusPill = el("span", { class: "vr-cloud-pill is-cache" },
        `24h 共享缓存半价 ${fmtYuanCents(meta?.cachePriceCents ?? 2)} · 红狐官网同价 ${fmtYuanCents(meta?.basePriceCents ?? 4)}`
      );
    } else if (rankState.quoteLoading) {
      statusPill = el("span", { class: "vr-cloud-pill" }, "核对云端报价中…");
    } else if (lc?.hit && !q) {
      const ago = fmtRelativeAgo(lc.fetchedAt);
      statusPill = lc.fresh
        ? el("span", { class: "vr-cloud-pill is-free" }, `✓ 本地缓存${ago ? ` · ${ago}` : ""}`)
        : el("span", { class: "vr-cloud-pill is-cache" }, `⏱ 本地缓存已过期${ago ? ` · ${ago}` : ""}`);
    } else if (q?.entitled) {
      statusPill = el("span", { class: "vr-cloud-pill is-free" }, "✓ 已解锁 · 24h 内免费查看");
    } else if (q?.cacheHit) {
      statusPill = el("span", { class: "vr-cloud-pill is-cache" }, `⚡ 24h 共享缓存半价 ${fmtYuanCents(q.priceCents)}`);
    } else if (q) {
      statusPill = el("span", { class: "vr-cloud-pill is-miss" }, `☁ 实时原价 ${fmtYuanCents(q.priceCents)}`);
    }

    function buildPrimaryBtn(large = false) {
      const sz = large ? "" : " btn-sm";
      if (!serviceReady) {
        return el("span", { class: "muted", style: { fontSize: "12.5px" } }, "等待服务端开启");
      }
      if (needLogin) {
        return el("span", { class: "muted", style: { fontSize: "12.5px" } }, "请先在左下角登录手绘风账号");
      }
      if (insufficient) {
        return el("button", {
          type: "button",
          class: `btn btn-primary${sz}`,
          onClick: () => openWalletRecharge(openWallet),
        }, "余额不足 · 去充值 ↗");
      }
      if (lc?.hit && rankState.result && !q) {
        return el("button", {
          type: "button",
          class: "btn btn-sm",
          disabled: rankState.quoteLoading || rankState.querying,
          title: "先免费查看云端是否有更新与价格，不会直接扣费",
          onClick: () => void fetchQuote(hostEl, { allowAutoLoad: false }),
        }, rankState.quoteLoading ? "核对中…" : (lc.fresh ? "↻ 检查更新" : "↻ 获取最新"));
      }
      if (q?.entitled && rankState.result) {
        return el("button", {
          type: "button",
          class: "btn btn-sm",
          disabled: rankState.querying || !q.canRefresh,
          onClick: async () => {
            if (!q.canRefresh) return toast(`冷却中，约 ${fmtCooldown(q.refreshCooldownLeftSec)} 后可刷新`);
            const ok = await confirmModal({
              title: "强制刷新最新榜单",
              message: "强制刷新将跳过已有记录重新获取最新榜单，需按原价计费。",
              tone: "billing",
              rows: [
                { label: "本次费用", value: `${fmtYuanCents(q.basePriceCents)}（实时拉取原价）`, accent: true },
                { label: "费用保障", value: "失败 100% 自动退回" },
              ],
              confirmText: `确认支付 ${fmtYuanCents(q.basePriceCents)}`,
            });
            if (!ok) return;
            void runQuery(hostEl, true, false);
          },
        }, rankState.querying
          ? "刷新中…"
          : (q.canRefresh ? `↻ 刷新最新 (${fmtYuanCents(q.basePriceCents)})` : `↻ ${fmtCooldown(q.refreshCooldownLeftSec)} 后可刷新`));
      }
      return el("button", {
        type: "button",
        class: `btn btn-primary${sz}`,
        disabled: rankState.querying || rankState.quoteLoading || !q,
        onClick: () => void runQuery(hostEl, false, false),
      }, rankState.querying
        ? "拉取中…"
        : (q?.entitled ? "免费查看榜单" : (q ? `${fmtYuanCents(q.priceCents)} 解锁榜单` : "解锁榜单")));
    }

    // Only show top info bar when unlocked; when locked, everything lives cleanly in the centered gate card!
    const unlockedBar = rankState.result
      ? el("div", { class: "vr-rank-quotebar" },
          el("div", { class: "col", style: { gap: "3px", minWidth: 0 } },
            el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } },
              el("strong", { style: { fontSize: "14.5px" } }, meta?.label || "热门榜单"),
              statusPill,
              el("span", { class: "muted", style: { fontSize: "12px" } }, `共 ${(rankState.result.items || []).length} 条`)
            ),
            el("span", { class: "muted", style: { fontSize: "12px" } },
              [
                meta?.updateHint || "",
                "网页端与桌面端记录互通 · 24 小时内重复查看免费",
                rankState.balanceCents !== null ? `现金余额 ${fmtYuanCents(rankState.balanceCents)}` : "",
                rankState.result?.fetchedAt ? `更新于 ${fmtTimeShort(rankState.result.fetchedAt)}` : "",
              ].filter(Boolean).join(" · ")
            )
          ),
          el("div", { class: "row", style: { gap: "8px", flexShrink: 0 } }, buildPrimaryBtn(false))
        )
      : null;

    const stickyNav = el("div", { class: "vr-sticky-subnav vr-sticky-subnav-rank" },
      topBar,
      subBar
    );

    const wrap = el("div", { class: "vr-rank-view col", style: { gap: "12px" } },
      stickyNav,
      unlockedBar,
      rankState.notice ? el("div", { class: "vr-cloud-ok" }, rankState.notice) : null,
      rankState.error ? el("div", { class: "vr-cloud-err" }, rankState.error) : null
    );

    // 4. Result Cards Grid OR Centered Unlock Gate
    if (rankState.result) {
      const items = Array.isArray(rankState.result.items) ? rankState.result.items : [];
      renderCloudCardsGrid(wrap, items, {
        savedKeys: rankState.savedKeys,
        keyPrefix: rankState.action,
        emptyText: "该日期 / 分类下暂无上榜数据，可尝试切换日期或分类。",
        showRankSeal: true,
        onSavedToVault,
        onTrackedAccount,
        onOpenRankItem,
        onSearchTopic,
      });
    } else {
      const catSuffix = (meta?.categories?.length && rankState.category) ? ` · ${rankState.category}` : "";
      wrap.append(
        el("div", { class: "vr-rank-gate" },
          statusPill,
          el("strong", { class: "vr-rank-gate-title" },
            needLogin
              ? "登录手绘风账号后即可解锁全网热门榜单"
              : `${meta?.label || "热门榜单"}${catSuffix}`
          ),
          el("p", { class: "vr-rank-gate-desc muted" },
            [
              meta?.updateHint || "每日 19:05 自动更新热门榜单",
              "网页端与桌面端记录互通，24 小时内重复查看免费",
              rankState.balanceCents !== null ? `当前现金余额 ${fmtYuanCents(rankState.balanceCents)}` : "",
            ].filter(Boolean).join(" · ")
          ),
          el("div", { class: "vr-rank-gate-actions" },
            buildPrimaryBtn(true),
            !needLogin && serviceReady
              ? el("label", { class: "vr-rank-auto-check" },
                  el("input", {
                    type: "checkbox",
                    checked: autoOn,
                    onChange: (e) => {
                      const next = Boolean(e.currentTarget.checked);
                      writeViralAutoUnlock(next);
                      toast(next ? "已开启自动解锁扣费，可随时在上方关闭" : "已关闭自动解锁扣费，恢复每次手动确认");
                      render(hostEl);
                      if (next && q && !q.entitled) void fetchQuote(hostEl);
                    },
                  }),
                  el("span", null, "下次直接自动解锁扣费，不再每次提示")
                )
              : null
          )
        )
      );
    }

    hostEl.append(wrap);
  }

  return {
    mount(hostEl) {
      activeHostEl = hostEl;
      void loadCatalog(hostEl, false);
    },
    refresh(hostEl) {
      activeHostEl = hostEl;
      void loadCatalog(hostEl, true);
    },
    onBalanceRefresh({ force = false } = {}) {
      if (!activeHostEl || !activeHostEl.isConnected) return;
      if (!rankState.action || rankState.quoteLoading) return;
      if (force || isCurrentlyInsufficient()) {
        void fetchQuote(activeHostEl, { allowAutoLoad: true });
      }
    },
  };
}

/**
 * Renders TAB: 🔍 关键词选题 inside the desktop client Viral view (#594).
 * Combines multi-platform keyword search, local SQLite + server 24h dual cache,
 * pinned topic chips, and zero-cost client-side low-follower viral filtering.
 */
const TOPIC_SEARCH_STATE_KEY = "hw_viral_topic_search_state_v1";
const TOPIC_SEARCH_PINS_KEY = "hw_viral_topic_pins_v1";
const sharedTopicMemCache = new Map();
let sharedTopicSelection = null;

const TOPIC_SEARCH_PROFILES = [
  {
    id: "xhs_insight",
    action: "xhs.viral_insight",
    label: "小红书 · 爆款洞察",
    shortLabel: "小红书洞察",
    badge: "含粉丝数 · 可筛低粉爆款",
    supportsFollowers: true,
    sorts: [],
    defaultSort: "",
    supportsExact: false,
    supportsPages: true,
    ph: "输入选题关键词（如：亚马逊广告、AI 提示词、独立开发）",
  },
  {
    id: "xhs_works",
    action: "xhs.search_works",
    label: "小红书 · 全文搜",
    shortLabel: "小红书",
    badge: "支持排序与精准匹配",
    supportsFollowers: false,
    sorts: [
      { value: "_4", label: "最热优先" },
      { value: "_0", label: "综合相关" },
      { value: "_2", label: "最新发布" },
    ],
    defaultSort: "_4",
    supportsExact: true,
    supportsPages: true,
    ph: "输入小红书笔记关键词（如：亚马逊广告）",
  },
  {
    id: "douyin_works",
    action: "douyin.search_works",
    label: "抖音 · 爆款视频",
    shortLabel: "抖音",
    badge: "含粉丝数 · 可筛低粉爆款",
    supportsFollowers: true,
    sorts: [
      { value: "_4", label: "最热优先" },
      { value: "_0", label: "综合相关" },
      { value: "_2", label: "最新发布" },
    ],
    defaultSort: "_4",
    supportsExact: false,
    supportsPages: true,
    ph: "输入抖音视频关键词（如：亚马逊广告）",
  },
  {
    id: "wechat_works",
    action: "wechat.search_works",
    label: "公众号 · 爆文",
    shortLabel: "公众号",
    badge: "阅读/在看排序 · 精准匹配",
    supportsFollowers: false,
    sorts: [
      { value: "_4", label: "阅读最热" },
      { value: "_0", label: "综合相关" },
      { value: "_2", label: "最新发布" },
    ],
    defaultSort: "_4",
    supportsExact: true,
    supportsPages: true,
    ph: "输入公众号文章关键词（如：亚马逊广告）",
  },
  {
    id: "channels_works",
    action: "channels.search_works",
    label: "视频号 · 作品",
    shortLabel: "视频号",
    badge: "最热/最新排序 · 精准匹配",
    supportsFollowers: false,
    sorts: [
      { value: "最热", label: "最热优先" },
      { value: "最新", label: "最新发布" },
    ],
    defaultSort: "最热",
    supportsExact: true,
    supportsPages: true,
    ph: "输入视频号作品关键词（如：亚马逊广告）",
  },
];

function loadSavedTopicState() {
  if (sharedTopicSelection) return { ...sharedTopicSelection };
  try {
    const raw = window.localStorage.getItem(TOPIC_SEARCH_STATE_KEY);
    if (raw) {
      const parsed = JSON.parse(raw);
      if (parsed && typeof parsed === "object") {
        sharedTopicSelection = parsed;
        return { ...parsed };
      }
    }
  } catch {}
  return {};
}

function saveTopicState(st) {
  const snap = {
    profileId: String(st.profileId || "xhs_insight"),
    keyword: String(st.keyword || "").trim(),
    sort: String(st.sort || ""),
    exactMatch: Boolean(st.exactMatch),
    page: Math.max(1, Math.min(5, Number(st.page || 1))),
    lowFanFilter: String(st.lowFanFilter || "all"),
    clientSort: String(st.clientSort || "default"),
  };
  sharedTopicSelection = snap;
  try {
    window.localStorage.setItem(TOPIC_SEARCH_STATE_KEY, JSON.stringify(snap));
  } catch {}
}

function loadTopicPins() {
  try {
    const raw = window.localStorage.getItem(TOPIC_SEARCH_PINS_KEY);
    const list = raw ? JSON.parse(raw) : [];
    if (!Array.isArray(list)) return [];
    return list.filter((x) => x && typeof x.keyword === "string" && x.keyword.trim()).slice(0, 24);
  } catch {
    return [];
  }
}

function saveTopicPins(pins) {
  try {
    window.localStorage.setItem(TOPIC_SEARCH_PINS_KEY, JSON.stringify((pins || []).slice(0, 24)));
  } catch {}
}

function parseTopicScopeMeta(scopeMeta) {
  const out = { sort: "", exactMatch: false, page: 1 };
  for (const part of String(scopeMeta || "").split(";")) {
    const [k, v] = part.split("=");
    if (k === "sort") out.sort = v || "";
    else if (k === "exact") out.exactMatch = v === "1";
    else if (k === "p") out.page = Math.max(1, Math.min(5, Number(v || 1) || 1));
  }
  return out;
}

export function createTopicSearchController({ onSavedToVault, onTrackedAccount, onOpenRankItem, openWallet, onSearchTopic } = {}) {
  const saved = loadSavedTopicState();
  const initialProfile = TOPIC_SEARCH_PROFILES.find((p) => p.id === saved.profileId) || TOPIC_SEARCH_PROFILES[0];

  const st = {
    profileId: initialProfile.id,
    keyword: saved.keyword || "",
    sort: saved.sort || initialProfile.defaultSort || "",
    exactMatch: Boolean(saved.exactMatch),
    page: Math.max(1, Math.min(5, Number(saved.page || 1))),
    lowFanFilter: saved.lowFanFilter || "all", // all | lowfan | amateur
    clientSort: saved.clientSort || "default", // default | ratio | likes
    pins: loadTopicPins(),
    cachedHistory: [],
    quote: null,
    balanceCents: null,
    quoteLoading: false,
    quoteError: "",
    querying: false,
    result: null,
    localCache: null,
    error: "",
    notice: "",
    savedKeys: new Set(),
  };

  let selectionSeq = 0;
  let quoteTimer = null;

  function currentProfile() {
    return TOPIC_SEARCH_PROFILES.find((p) => p.id === st.profileId) || TOPIC_SEARCH_PROFILES[0];
  }

  function buildTopicParams() {
    const prof = currentProfile();
    const kw = String(st.keyword || "").trim();
    const p = { keyword: kw };
    if (prof.action === "xhs.viral_insight") {
      p.page = st.page;
      p.pageSize = 20;
    } else if (prof.action === "channels.search_works") {
      p.sort = prof.sorts.some((s) => s.value === st.sort) ? st.sort : prof.defaultSort;
      p.page = st.page;
      p.exactMatch = Boolean(st.exactMatch);
    } else {
      const sortVal = prof.sorts.some((s) => s.value === st.sort) ? st.sort : prof.defaultSort;
      if (sortVal) p.sortType = sortVal;
      p.offset = (st.page - 1) * 20;
      if (prof.supportsExact) p.exactMatch = Boolean(st.exactMatch);
    }
    return p;
  }

  function memKeyFor(prof = currentProfile(), params = buildTopicParams()) {
    return JSON.stringify([prof.action, (params.keyword || "").toLowerCase(), params.sortType || params.sort || "", Boolean(params.exactMatch), params.page || 1, params.offset || 0]);
  }

  async function refreshHistoryIndex(hostEl) {
    try {
      const res = await api("GET", "/api/viral/cloud/topic-cache?list=1");
      st.cachedHistory = Array.isArray(res?.items) ? res.items.slice(0, 12) : [];
      if (hostEl?.isConnected) render(hostEl);
    } catch {}
  }

  async function activateTopicSelection(hostEl, { skipQuote = false } = {}) {
    saveTopicState(st);
    const prof = currentProfile();
    const kw = String(st.keyword || "").trim();
    const seq = ++selectionSeq;
    if (!kw) {
      st.result = null;
      st.localCache = null;
      st.quote = null;
      st.quoteError = "";
      st.error = "";
      render(hostEl);
      return;
    }

    const params = buildTopicParams();
    const mKey = memKeyFor(prof, params);
    const mem = sharedTopicMemCache.get(mKey);
    if (mem?.result) {
      st.result = mem.result;
      st.localCache = { hit: true, fresh: Date.now() < Date.parse(mem.expiresAt || ""), fetchedAt: mem.fetchedAt, expiresAt: mem.expiresAt };
      st.quote = null;
      st.quoteError = "";
      st.error = "";
      render(hostEl);
      return;
    }

    try {
      const sp = new URLSearchParams({ action: prof.action, keyword: kw, page: String(st.page) });
      if (params.sortType) sp.set("sortType", params.sortType);
      if (params.sort) sp.set("sort", params.sort);
      if (params.offset) sp.set("offset", String(params.offset));
      if (params.pageSize) sp.set("pageSize", String(params.pageSize));
      if (params.exactMatch) sp.set("exactMatch", "1");
      const res = await api("GET", `/api/viral/cloud/topic-cache?${sp.toString()}`);
      if (seq !== selectionSeq) return;
      if (res?.hit && res?.result) {
        const entry = { result: res.result, fetchedAt: res.fetchedAt || "", expiresAt: res.expiresAt || "" };
        sharedTopicMemCache.set(mKey, entry);
        st.result = entry.result;
        st.localCache = { hit: true, fresh: Boolean(res.fresh), fetchedAt: entry.fetchedAt, expiresAt: entry.expiresAt };
        st.quote = null;
        st.quoteError = "";
        st.error = "";
        render(hostEl);
        return;
      }
    } catch {}

    if (seq !== selectionSeq) return;
    st.localCache = null;
    st.result = null;
    if (!skipQuote) void fetchQuote(hostEl);
    else render(hostEl);
  }

  async function fetchQuote(hostEl) {
    const kw = String(st.keyword || "").trim();
    if (!kw) return;
    const prof = currentProfile();
    const seq = selectionSeq;
    st.quoteLoading = true;
    st.quoteError = "";
    try {
      const res = await api("POST", "/api/viral/cloud/quote", {
        action: prof.action,
        params: buildTopicParams(),
      });
      if (seq !== selectionSeq) return;
      st.quote = res?.items?.[0] || null;
      st.balanceCents = typeof res?.balanceCents === "number" ? res.balanceCents : null;
      st.quoteLoading = false;
      render(hostEl, { quoteOnly: true });
    } catch (err) {
      if (seq !== selectionSeq) return;
      st.quoteLoading = false;
      st.quote = null;
      st.quoteError = err?.message || "获取报价失败";
      render(hostEl, { quoteOnly: true });
    }
  }

  let lastRetryKey = "";
  let lastRetrySig = "";
  async function runTopicSearch(hostEl, forceRefresh = false) {
    const kw = String(st.keyword || "").trim();
    if (!kw) {
      toast("请先输入想检索的爆款选题关键词");
      return;
    }
    if (st.querying) return;
    const prof = currentProfile();
    const params = buildTopicParams();
    const sig = `${memKeyFor(prof, params)}::${forceRefresh ? "refresh" : "normal"}`;
    if (!lastRetryKey || lastRetrySig !== sig) {
      lastRetryKey = makeIdemKey("topic");
      lastRetrySig = sig;
    }
    st.querying = true;
    st.error = "";
    st.notice = "";
    render(hostEl);
    try {
      const res = await api("POST", "/api/viral/cloud/query", {
        action: prof.action,
        params,
        forceRefresh,
        idempotencyKey: lastRetryKey,
      });
      lastRetryKey = "";
      lastRetrySig = "";
      st.result = res;
      const nowIso = new Date().toISOString();
      const expIso = new Date(Date.now() + 24 * 3600 * 1000).toISOString();
      sharedTopicMemCache.set(memKeyFor(prof, params), { result: res, fetchedAt: nowIso, expiresAt: expIso });
      st.localCache = { hit: true, fresh: true, fetchedAt: nowIso, expiresAt: expIso };
      if (typeof res?.billing?.balanceCents === "number") st.balanceCents = res.billing.balanceCents;
      const charged = Number(res?.billing?.chargedCents || 0);
      const cnt = Array.isArray(res?.items) ? res.items.length : 0;
      if (charged === 0) {
        st.notice = `已加载「${kw}」（24h 已解锁免费 · 共 ${cnt} 条，已存入本地缓存）`;
      } else if (res?.billing?.cacheHit) {
        st.notice = `命中 24h 共享缓存半价 ${fmtYuanCents(charged)} · 共 ${cnt} 条（已存入本地缓存）`;
      } else {
        st.notice = `已实时抓取「${kw}」并扣费 ${fmtYuanCents(charged)} · 共 ${cnt} 条（已存入本地缓存）`;
      }
      st.querying = false;
      render(hostEl);
      void refreshHistoryIndex(hostEl);
      void fetchQuote(hostEl);
    } catch (err) {
      st.querying = false;
      st.error = err?.message || "关键词选题抓取失败";
      render(hostEl);
    }
  }

  function isPinnedCurrent() {
    const prof = currentProfile();
    const kw = String(st.keyword || "").trim().toLowerCase();
    return Boolean(kw && st.pins.some((p) => p.profileId === prof.id && p.keyword.toLowerCase() === kw));
  }

  function togglePinCurrent(hostEl) {
    const prof = currentProfile();
    const kw = String(st.keyword || "").trim();
    if (!kw) return toast("输入关键词后即可收藏常用选题词");
    const exists = st.pins.findIndex((p) => p.profileId === prof.id && p.keyword.toLowerCase() === kw.toLowerCase());
    if (exists >= 0) {
      st.pins.splice(exists, 1);
      toast(`已取消收藏关键词「${kw}」`);
    } else {
      st.pins.unshift({ profileId: prof.id, action: prof.action, keyword: kw });
      st.pins = st.pins.slice(0, 24);
      toast(`已收藏关键词「${kw}」，下次点击可先读本地缓存`);
    }
    saveTopicPins(st.pins);
    render(hostEl);
  }

  function filterAndSortItems(rawItems) {
    const list = Array.isArray(rawItems) ? rawItems : [];
    const filtered = list.filter((it) => {
      if (st.lowFanFilter === "all") return true;
      const lf = computeLowFanSignal(it);
      if (!lf.hasFollowers) return false;
      if (st.lowFanFilter === "amateur") return lf.followers <= 3000 && (lf.likes >= 80 || lf.collects >= 60);
      return lf.followers <= 10000 && (lf.likes >= 100 || lf.collects >= 80 || lf.ratio >= 0.2);
    });
    if (st.clientSort === "ratio") {
      return [...filtered].sort((a, b) => computeLowFanSignal(b).ratio - computeLowFanSignal(a).ratio);
    }
    if (st.clientSort === "likes") {
      return [...filtered].sort((a, b) => Number(b?.metrics?.likes || 0) - Number(a?.metrics?.likes || 0));
    }
    return filtered;
  }

  let activeHost = null;
  let isComposing = false;
  let shellWrap = null;
  let platBarEl = null;
  let kwInputEl = null;
  let controlsSlotEl = null;
  let metaRowEl = null;
  let chipRowSlotEl = null;
  let bodySlotEl = null;

  function ensureShell(hostEl) {
    activeHost = hostEl;
    if (shellWrap && shellWrap.parentElement === hostEl) return;
    clear(hostEl);
    platBarEl = el("div", { class: "pp-pack-pills", role: "tablist", "aria-label": "选择关键词选题平台" });
    kwInputEl = el("input", {
      type: "search",
      class: "input vr-topic-kw-input",
      value: st.keyword,
      placeholder: currentProfile().ph,
    });
    const scheduleInputActivate = (delayMs = 340) => {
      clearTimeout(quoteTimer);
      quoteTimer = setTimeout(() => {
        if (activeHost && activeHost.isConnected && !isComposing) {
          void activateTopicSelection(activeHost);
        }
      }, delayMs);
    };
    kwInputEl.addEventListener("compositionstart", () => {
      isComposing = true;
      clearTimeout(quoteTimer);
    });
    kwInputEl.addEventListener("compositionend", () => {
      isComposing = false;
      st.keyword = kwInputEl.value;
      saveTopicState(st);
      scheduleInputActivate(280);
    });
    kwInputEl.addEventListener("input", (e) => {
      if (e.isComposing || isComposing) return;
      st.keyword = kwInputEl.value;
      saveTopicState(st);
      scheduleInputActivate(340);
    });
    kwInputEl.addEventListener("keydown", (e) => {
      if (e.key === "Enter") {
        if (e.isComposing || isComposing || e.keyCode === 229) return;
        e.preventDefault();
        clearTimeout(quoteTimer);
        st.keyword = kwInputEl.value;
        saveTopicState(st);
        if (activeHost) void runTopicSearch(activeHost, false);
      }
    });

    controlsSlotEl = el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } });
    metaRowEl = el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px", flexWrap: "wrap" } });
    chipRowSlotEl = el("div", { class: "vr-topic-chips" });
    bodySlotEl = el("div", { class: "col", style: { gap: "12px" } });

    const searchHeader = el("div", { class: "vr-sticky-subnav vr-sticky-subnav-rank col", style: { gap: "10px" } },
      platBarEl,
      el("div", { class: "vr-topic-searchrow" }, kwInputEl, controlsSlotEl),
      metaRowEl,
      chipRowSlotEl
    );

    shellWrap = el("div", { class: "vr-rank-view col", style: { gap: "12px" } },
      searchHeader,
      bodySlotEl
    );
    hostEl.append(shellWrap);
  }

  function setKeywordProgrammatically(kw) {
    st.keyword = String(kw || "");
    if (kwInputEl && !isComposing) {
      kwInputEl.value = st.keyword;
    }
  }

  function render(hostEl, { quoteOnly = false } = {}) {
    if (!hostEl || !hostEl.isConnected) return;
    ensureShell(hostEl);

    const prof = currentProfile();
    const q = st.quote;
    const lc = st.localCache;
    const needLogin = /登录|401/.test(st.quoteError);
    const insufficient = Boolean(q && !q.entitled && st.balanceCents !== null && st.balanceCents < q.priceCents);
    const hasKw = Boolean(String(st.keyword || "").trim());

    if (kwInputEl.placeholder !== prof.ph) kwInputEl.placeholder = prof.ph;
    if (!isComposing && document.activeElement !== kwInputEl && kwInputEl.value !== st.keyword) {
      kwInputEl.value = st.keyword;
    }

    clear(platBarEl);
    platBarEl.append(
      ...TOPIC_SEARCH_PROFILES.map((p) => el("button", {
        type: "button",
        role: "tab",
        class: "pp-pack-pill" + (p.id === st.profileId ? " is-active" : ""),
        onClick: () => {
          if (p.id === st.profileId) return;
          st.profileId = p.id;
          st.sort = p.defaultSort || "";
          if (!p.supportsExact) st.exactMatch = false;
          st.page = 1;
          st.notice = "";
          void activateTopicSelection(hostEl);
        },
      }, p.label))
    );

    const sortSelect = prof.sorts.length
      ? el("select", {
          class: "input vr-topic-sort",
          onChange: (e) => {
            st.sort = e.currentTarget.value;
            st.page = 1;
            void activateTopicSelection(hostEl);
          },
        }, ...prof.sorts.map((s) => el("option", { value: s.value, selected: s.value === st.sort }, s.label)))
      : null;

    const exactToggle = prof.supportsExact
      ? el("label", { class: "vr-topic-check" },
          el("input", {
            type: "checkbox",
            checked: st.exactMatch,
            onChange: (e) => {
              st.exactMatch = Boolean(e.currentTarget.checked);
              st.page = 1;
              void activateTopicSelection(hostEl);
            },
          }),
          el("span", null, "精准匹配")
        )
      : null;

    function buildActionBtn() {
      if (needLogin) {
        return el("span", { class: "muted", style: { fontSize: "12px" } }, "请先登录手绘风账号");
      }
      if (insufficient) {
        return el("button", {
          type: "button",
          class: "btn btn-primary btn-sm",
          onClick: () => openWalletRecharge(openWallet),
        }, "余额不足 · 充值 ↗");
      }
      if (lc?.hit && st.result && !q) {
        return el("button", {
          type: "button",
          class: "btn btn-sm",
          disabled: st.quoteLoading || st.querying,
          onClick: () => void fetchQuote(hostEl),
        }, st.quoteLoading ? "核对中…" : (lc.fresh ? "↻ 检查更新" : "↻ 获取最新"));
      }
      if (q?.entitled && st.result) {
        return el("button", {
          type: "button",
          class: "btn btn-sm",
          disabled: st.querying || !q.canRefresh,
          onClick: async () => {
            if (!q.canRefresh) return toast(`冷却中，约 ${fmtCooldown(q.refreshCooldownLeftSec)} 后可刷新`);
            const ok = await confirmModal({
              title: "强制刷新关键词选题",
              message: `强制刷新「${st.keyword.trim()}」将跳过缓存实时拉取最新作品，按原价计费。`,
              tone: "billing",
              rows: [
                { label: "本次费用", value: `${fmtYuanCents(q.basePriceCents)}（实时原价）`, accent: true },
                { label: "费用保障", value: "失败 100% 自动退回" },
              ],
              confirmText: `确认支付 ${fmtYuanCents(q.basePriceCents)}`,
            });
            if (ok) void runTopicSearch(hostEl, true);
          },
        }, st.querying ? "刷新中…" : (q.canRefresh ? `↻ 刷新最新 (${fmtYuanCents(q.basePriceCents)})` : `↻ ${fmtCooldown(q.refreshCooldownLeftSec)}后可刷`));
      }
      let btnText = "抓取爆款选题";
      if (st.querying) btnText = "抓取中…";
      else if (q?.entitled) btnText = "免费查看结果";
      else if (q) btnText = `${fmtYuanCents(q.priceCents)} 抓取选题`;
      return el("button", {
        type: "button",
        class: "btn btn-primary btn-sm",
        disabled: !hasKw || st.querying || st.quoteLoading,
        onClick: () => void runTopicSearch(hostEl, false),
      }, btnText);
    }

    const pinBtn = el("button", {
      type: "button",
      class: "btn btn-sm" + (isPinnedCurrent() ? " btn-primary" : ""),
      title: "收藏常用关键词，一键直达本地缓存",
      onClick: () => togglePinCurrent(hostEl),
    }, isPinnedCurrent() ? "★ 已收藏词" : "☆ 收藏词");

    clear(controlsSlotEl);
    controlsSlotEl.append(...[sortSelect, exactToggle, pinBtn, buildActionBtn()].filter(Boolean));

    function buildStatusPill() {
      if (st.quoteLoading) {
        return el("span", { class: "vr-cloud-pill" }, "核对 24h 缓存与报价中…");
      }
      if (lc?.hit && !q) {
        const ago = fmtRelativeAgo(lc.fetchedAt);
        return lc.fresh
          ? el("span", { class: "vr-cloud-pill is-free" }, `✓ 本地缓存秒开${ago ? ` · ${ago}` : ""}`)
          : el("span", { class: "vr-cloud-pill is-cache" }, `⏱ 本地缓存已过期${ago ? ` · ${ago}` : ""}`);
      }
      if (q?.entitled) {
        return el("span", { class: "vr-cloud-pill is-free" }, "✓ 24h 内已解锁 · 本次免费");
      }
      if (q?.cacheHit) {
        return el("span", { class: "vr-cloud-pill is-cache" }, `⚡ 命中 24h 共享缓存 · 半价 ${fmtYuanCents(q.priceCents)}`);
      }
      if (q) {
        return el("span", { class: "vr-cloud-pill is-miss" }, `☁ 实时搜索 · 原价 ${fmtYuanCents(q.priceCents)}`);
      }
      return el("span", { class: "vr-cloud-pill is-cache" }, prof.badge);
    }

    clear(metaRowEl);
    metaRowEl.append(...[
      el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } },
        buildStatusPill(),
        st.balanceCents !== null ? el("span", { class: "muted", style: { fontSize: "12px" } }, `现金余额 ${fmtYuanCents(st.balanceCents)}`) : null
      ),
      prof.supportsPages
        ? el("div", { class: "row", style: { gap: "6px", alignItems: "center" } },
            el("button", {
              type: "button",
              class: "btn btn-sm btn-ghost",
              disabled: st.page <= 1 || st.querying,
              onClick: () => { st.page = Math.max(1, st.page - 1); void activateTopicSelection(hostEl); },
            }, "上一页"),
            el("span", { class: "muted", style: { fontSize: "12px" } }, `第 ${st.page} 页`),
            el("button", {
              type: "button",
              class: "btn btn-sm btn-ghost",
              disabled: st.page >= 5 || st.querying,
              onClick: () => { st.page = Math.min(5, st.page + 1); void activateTopicSelection(hostEl); },
            }, "下一页")
          )
        : null,
    ].filter(Boolean));

    const pinnedOrCached = [];
    const seenChipKey = new Set();
    for (const p of st.pins) {
      const profMatch = TOPIC_SEARCH_PROFILES.find((x) => x.id === p.profileId);
      if (!profMatch) continue;
      const key = `${profMatch.action}::${p.keyword.toLowerCase()}`;
      seenChipKey.add(key);
      const cachedHit = st.cachedHistory.some((h) => h.action === profMatch.action && String(h.scope || "").toLowerCase() === p.keyword.toLowerCase() && h.fresh);
      pinnedOrCached.push({ profile: profMatch, keyword: p.keyword, pinned: true, cached: cachedHit, sort: "", exactMatch: false, page: 1 });
    }
    for (const h of st.cachedHistory) {
      const profMatch = TOPIC_SEARCH_PROFILES.find((x) => x.action === h.action);
      if (!profMatch || !h.scope) continue;
      const key = `${profMatch.action}::${String(h.scope).toLowerCase()}`;
      if (seenChipKey.has(key)) continue;
      seenChipKey.add(key);
      const parsedMeta = parseTopicScopeMeta(h.rankDate);
      pinnedOrCached.push({
        profile: profMatch,
        keyword: h.scope,
        pinned: false,
        cached: Boolean(h.fresh),
        sort: parsedMeta.sort,
        exactMatch: parsedMeta.exactMatch,
        page: parsedMeta.page,
      });
    }

    clear(chipRowSlotEl);
    chipRowSlotEl.style.display = pinnedOrCached.length ? "" : "none";
    if (pinnedOrCached.length) {
      chipRowSlotEl.append(
        el("span", { class: "muted", style: { fontSize: "11.5px", flexShrink: 0 } }, "常用 / 已缓存："),
        ...pinnedOrCached.slice(0, 12).map((chip) => {
          const active = chip.profile.id === st.profileId && chip.keyword.toLowerCase() === String(st.keyword || "").trim().toLowerCase();
          return el("button", {
            type: "button",
            class: "vr-sample-chip" + (active ? " is-active" : "") + (chip.cached ? " is-cached" : ""),
            title: chip.cached ? "点击 0 元秒开本地缓存" : `切换到 ${chip.profile.shortLabel}「${chip.keyword}」`,
            onClick: () => {
              st.profileId = chip.profile.id;
              setKeywordProgrammatically(chip.keyword);
              if (chip.sort && chip.profile.sorts.some((s) => s.value === chip.sort)) st.sort = chip.sort;
              else st.sort = chip.profile.defaultSort || "";
              st.exactMatch = Boolean(chip.exactMatch);
              st.page = chip.page || 1;
              void activateTopicSelection(hostEl);
            },
          }, `${chip.pinned ? "★ " : ""}${chip.profile.shortLabel} · ${chip.keyword}`);
        })
      );
    }

    if (quoteOnly && bodySlotEl.childElementCount > 0 && (st.result || (Boolean(bodySlotEl.querySelector(".vr-rank-gate-actions")) === hasKw))) {
      const gateTitle = bodySlotEl.querySelector(".vr-rank-gate-title");
      const gateActs = bodySlotEl.querySelector(".vr-rank-gate-actions");
      if (gateTitle) {
        gateTitle.textContent = hasKw ? `${prof.label} ·「${st.keyword.trim()}」` : "按平台 + 关键词直击全网爆款选题";
      }
      if (gateActs && hasKw) {
        clear(gateActs);
        gateActs.append(buildActionBtn());
      }
      return;
    }

    clear(bodySlotEl);
    if (st.notice) bodySlotEl.append(el("div", { class: "vr-cloud-ok" }, st.notice));
    if (st.error) bodySlotEl.append(el("div", { class: "vr-cloud-err" }, st.error));

    if (st.result) {
      const allItems = Array.isArray(st.result.items) ? st.result.items : [];
      const hasAnyFollowers = prof.supportsFollowers || allItems.some((it) => Number(it?.metrics?.followers || 0) > 0);
      const lowFanCount = allItems.filter((it) => {
        const lf = computeLowFanSignal(it);
        return lf.hasFollowers && lf.followers <= 10000 && (lf.likes >= 100 || lf.collects >= 80 || lf.ratio >= 0.2);
      }).length;
      const amateurCount = allItems.filter((it) => {
        const lf = computeLowFanSignal(it);
        return lf.hasFollowers && lf.followers <= 3000 && (lf.likes >= 80 || lf.collects >= 60);
      }).length;

      const filterBar = el("div", { class: "vr-topic-filterbar" },
        el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", alignItems: "center" } },
          el("button", {
            type: "button",
            class: "vr-sample-chip" + (st.lowFanFilter === "all" ? " is-active" : ""),
            onClick: () => { st.lowFanFilter = "all"; saveTopicState(st); render(hostEl); },
          }, `全部作品 (${allItems.length})`),
          hasAnyFollowers
            ? el("button", {
                type: "button",
                class: "vr-sample-chip" + (st.lowFanFilter === "lowfan" ? " is-active" : ""),
                title: "纯本地筛选，不额外扣费：粉丝 ≤ 1万 且高互动",
                onClick: () => { st.lowFanFilter = "lowfan"; saveTopicState(st); render(hostEl); },
              }, `🔥 低粉爆款 ≤1万粉 (${lowFanCount})`)
            : null,
          hasAnyFollowers
            ? el("button", {
                type: "button",
                class: "vr-sample-chip" + (st.lowFanFilter === "amateur" ? " is-active" : ""),
                title: "纯本地筛选，不额外扣费：粉丝 ≤ 3000 且高互动",
                onClick: () => { st.lowFanFilter = "amateur"; saveTopicState(st); render(hostEl); },
              }, `🌱 素人黑马 ≤3000粉 (${amateurCount})`)
            : null,
          !hasAnyFollowers
            ? el("span", { class: "muted", style: { fontSize: "11.5px" } }, "提示：当前平台数据源不含粉丝数；切至「小红书 · 爆款洞察」或「抖音」可筛选低粉爆款")
            : null
        ),
        el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexShrink: 0 } },
          el("span", { class: "muted", style: { fontSize: "11.5px" } }, "本地重排："),
          ...[
            ["default", "默认"],
            ...(hasAnyFollowers ? [["ratio", "赞粉比最高"]] : []),
            ["likes", "点赞最高"],
          ].map(([k, lbl]) => el("button", {
            type: "button",
            class: "vr-sample-chip" + (st.clientSort === k ? " is-active" : ""),
            onClick: () => { st.clientSort = k; saveTopicState(st); render(hostEl); },
          }, lbl))
        )
      );
      bodySlotEl.append(filterBar);

      const visibleItems = filterAndSortItems(allItems);
      renderCloudCardsGrid(bodySlotEl, visibleItems, {
        savedKeys: st.savedKeys,
        keyPrefix: `${prof.action}:${st.keyword}`,
        emptyText: st.lowFanFilter === "all"
          ? "未找到匹配的爆款选题，可以换个关键词或关闭精准匹配重试。"
          : "当前结果页中没有符合该低粉阈值的作品，可点「全部作品」或翻到下一页继续筛选。",
        showRankSeal: st.clientSort === "default",
        onSavedToVault,
        onTrackedAccount,
        onOpenRankItem,
        onSearchTopic,
      });
    } else {
      bodySlotEl.append(
        el("div", { class: "vr-rank-gate" },
          el("strong", { class: "vr-rank-gate-title" },
            hasKw ? `${prof.label} ·「${st.keyword.trim()}」` : "按平台 + 关键词直击全网爆款选题"
          ),
          el("p", { class: "vr-rank-gate-desc muted" },
            "输入如「亚马逊广告」，一键找到全网高赞笔记/视频/文章；24 小时内重复查看免费秒开（¥0），「小红书 · 爆款洞察」与「抖音」支持自动标出低粉黑马并免费筛选。"
          ),
          hasKw
            ? el("div", { class: "vr-rank-gate-actions" }, buildActionBtn())
            : el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", justifyContent: "center" } },
                ...["亚马逊广告", "AI 提示词", "小红书起号", "独立开发"].map((sample) => el("button", {
                  type: "button",
                  class: "vr-sample-chip",
                  onClick: () => {
                    setKeywordProgrammatically(sample);
                    st.page = 1;
                    void activateTopicSelection(hostEl);
                  },
                }, sample))
              )
        )
      );
    }
  }

  let activeHostEl = null;

  function isCurrentlyInsufficient() {
    const q = st.quote;
    return Boolean(q && !q.entitled && st.balanceCents !== null && st.balanceCents < q.priceCents);
  }

  return {
    mount(hostEl) {
      activeHostEl = hostEl;
      render(hostEl);
      void refreshHistoryIndex(hostEl);
      if (String(st.keyword || "").trim()) {
        if (!st.result) {
          void activateTopicSelection(hostEl);
        } else if (isCurrentlyInsufficient() && !st.quoteLoading) {
          void fetchQuote(hostEl);
        }
      }
    },
    refresh(hostEl) {
      activeHostEl = hostEl;
      void refreshHistoryIndex(hostEl);
      if (String(st.keyword || "").trim()) {
        void fetchQuote(hostEl);
      }
    },
    onBalanceRefresh({ force = false } = {}) {
      if (!activeHostEl || !activeHostEl.isConnected) return;
      if (!String(st.keyword || "").trim() || st.quoteLoading) return;
      if (force || isCurrentlyInsufficient()) {
        void fetchQuote(activeHostEl);
      }
    },
    openWithKeyword(hostEl, keyword, { preferredPlatform } = {}) {
      const kw = String(keyword || "").trim();
      if (!kw) return;
      const platMap = {
        douyin: "douyin_works",
        wechat_article: "wechat_works",
        wechat_channels: "channels_works",
      };
      const targetId = platMap[preferredPlatform] || "xhs_insight";
      const targetProf = TOPIC_SEARCH_PROFILES.find((p) => p.id === targetId) || TOPIC_SEARCH_PROFILES[0];
      st.profileId = targetProf.id;
      st.sort = targetProf.defaultSort || "";
      st.exactMatch = false;
      st.page = 1;
      st.lowFanFilter = "all";
      st.result = null;
      st.localCache = null;
      st.quote = null;
      st.error = "";
      st.notice = "";
      setKeywordProgrammatically(kw);
      saveTopicState(st);
      if (hostEl && hostEl.isConnected) {
        activeHostEl = hostEl;
        void activateTopicSelection(hostEl);
      }
    },
  };
}
