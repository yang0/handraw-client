// Missing Works Recovery Workbench (#877):
// Gives creators a clean, universal self-service workflow when local image files
// are moved, deleted, or sit on an unavailable folder/drive:
// 1. Grouped overview by missing root folder
// 2. Lightroom-style "Locate Missing Folder" (relocate)
// 3. Live-progress batch cloud refetch for site-generated works
// 4. Undoable cleanup to trash while preserving access to prompts/recipes
import { api, clear, closeModal, confirmModal, el, inkFeedback, showModal, toast } from "../api.js";
import { cleanWorkTitleForStack } from "./works-stack.js";

function modeLabelShort(mode) {
  return {
    quick: "快门",
    single: "单图",
    series: "系列",
    article: "文章配图",
    canvas: "画布",
    poster: "海报",
    edit: "局部改图",
  }[mode] || mode || "作品";
}

function shortDate(iso) {
  const s = String(iso || "").trim();
  if (!s) return "";
  return s.slice(0, 10);
}

function openRelocateFolderModal({ oldRoot = "", onDone = null } = {}) {
  const pathIn = el("input", {
    class: "input mono",
    placeholder: "选择或输入原图现在所在的文件夹路径，如 E:\\手绘风作品",
    style: { flex: "1" },
  });
  const pickBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    onClick: async () => {
      pickBtn.disabled = true;
      try {
        const res = await api("POST", "/api/host/pick-directory", { title: "选择原图所在的新目录" });
        if (res?.path) pathIn.value = res.path;
      } catch (e) {
        toast(e?.message || "无法打开系统目录选择器，请手动粘贴路径", { type: "warn" });
      } finally {
        pickBtn.disabled = false;
      }
    },
  }, "📁 浏览目录…");

  const statusEl = el("div", { class: "muted", style: { fontSize: "12px" } },
    "将按相对子路径与文件名自动匹配并更新数据库记录，不会移动或修改你的硬盘文件。"
  );

  const body = el("div", { class: "col", style: { gap: "10px" } },
    oldRoot ? el("div", { class: "wk-missing-oldroot" },
      el("span", { class: "muted", style: { fontSize: "11.5px" } }, "原缺失根目录："),
      el("code", { class: "mono", style: { fontSize: "11.5px", wordBreak: "break-all" } }, oldRoot)
    ) : null,
    el("div", { class: "row", style: { gap: "6px", alignItems: "center" } }, pathIn, pickBtn),
    statusEl
  );

  const submitBtn = el("button", {
    type: "button",
    class: "btn btn-sm btn-primary",
    onClick: async () => {
      const newDir = pathIn.value.trim();
      if (!newDir) {
        toast("请先选择或输入新的目录路径", { type: "warn" });
        pathIn.focus();
        return;
      }
      submitBtn.disabled = true;
      submitBtn.textContent = "匹配中…";
      try {
        const res = await api("POST", "/api/works/missing/relocate", { oldRoot, newDir });
        const healed = Number(res?.healedRuns || 0);
        const imgs = Number(res?.healedImages || 0);
        if (healed > 0) {
          closeModal();
          inkFeedback(`已成功重连 ${healed} 组（${imgs} 张）作品`, { icon: "check", tone: "seal" });
          await onDone?.();
        } else {
          statusEl.textContent = "未在该目录中匹配到对应的原图文件，请确认选择了正确的上级目录。";
          statusEl.style.color = "var(--accent-text-strong, #8f2e1a)";
        }
      } catch (e) {
        toast(e?.message || "重新定位失败", { type: "error" });
      } finally {
        submitBtn.disabled = false;
        submitBtn.textContent = "开始重连";
      }
    },
  }, "开始重连");

  showModal("📁 重新定位原图目录", body, [
    el("button", { type: "button", class: "btn btn-sm", onClick: closeModal }, "取消"),
    submitBtn,
  ], { className: "modal-wk-compact" });
  setTimeout(() => pathIn.focus(), 40);
}

export async function renderMissingWorksWorkbench({
  host,
  onMutated = null,
  onOpenRun = null,
  onBackToAll = null,
} = {}) {
  if (!host) return;
  clear(host);
  host.appendChild(el("div", { class: "card muted", style: { padding: "24px", textAlign: "center" } }, "正在检查本地原图完整性…"));

  let data;
  try {
    data = await api("GET", "/api/works/missing?refresh=1");
  } catch (e) {
    clear(host);
    host.appendChild(el("div", { class: "card muted", style: { padding: "24px", textAlign: "center" } },
      e?.message || "检查失联原图失败"
    ));
    return;
  }
  if (!host.isConnected) return;

  let items = Array.isArray(data?.items) ? data.items : [];
  let roots = Array.isArray(data?.roots) ? data.roots : [];
  let batchRunning = false;
  let batchCancel = false;

  const progressHost = el("div", { class: "wk-missing-progress", hidden: true });
  const listHost = el("div", { class: "wk-missing-list" });
  const rootsHost = el("div", { class: "wk-missing-roots" });
  const actionsHost = el("div", { class: "wk-missing-actions" });
  const summaryMetaEl = el("span", { class: "muted", style: { fontSize: "12.5px" } }, "");

  const reloadWorkbench = async () => {
    await onMutated?.();
    if (!host.isConnected) return;
    await renderMissingWorksWorkbench({ host, onMutated, onOpenRun, onBackToAll });
  };

  const runBatchRefetch = async (targetItems) => {
    if (batchRunning || !targetItems.length) return;
    batchRunning = true;
    batchCancel = false;
    let recovered = 0;
    let failed = 0;
    const total = targetItems.length;

    const stopBtn = el("button", {
      type: "button",
      class: "btn btn-sm",
      onClick: () => {
        batchCancel = true;
        stopBtn.disabled = true;
        stopBtn.textContent = "正在停止…";
      },
    }, "停止");
    const progText = el("span", { style: { fontSize: "12.5px", fontWeight: "600" } }, "");
    clear(progressHost);
    progressHost.append(progText, stopBtn);
    progressHost.hidden = false;

    for (let i = 0; i < targetItems.length; i++) {
      if (batchCancel || !host.isConnected) break;
      const it = targetItems[i];
      progText.textContent = `☁ 正在从云端找回 (${i + 1}/${total}) · 已恢复 ${recovered} 组 · 未找到 ${failed} 组…`;
      try {
        const res = await api("POST", `/api/works/${encodeURIComponent(it.run.id)}/refetch`, {});
        if (Number(res?.refetchedCount || 0) > 0) {
          recovered++;
          items = items.filter((x) => x.run.id !== it.run.id);
          renderList();
        } else {
          failed++;
        }
      } catch {
        failed++;
      }
    }

    batchRunning = false;
    progressHost.hidden = true;
    if (recovered > 0) {
      toast(`✓ 已从云端找回 ${recovered} 组作品${failed > 0 ? `，另有 ${failed} 组云端已过期或不可用` : ""}`);
      await reloadWorkbench();
    } else if (!batchCancel) {
      toast("云端未找到可拉回的原图（可能云端临时文件已过期或尚未登录账号）", { type: "warn" });
      renderSummary();
    }
  };

  const deleteRunIDs = async (ids, label) => {
    if (!ids.length) return;
    const ok = await confirmModal(
      "清理失联作品记录",
      `确定将这 ${ids.length} 组「${label}」记录移至回收站吗？\n\n这只会清理失联记录（可随时在回收站撤销还原），不会影响其他正常作品。`,
      `移入回收站 (${ids.length})`
    );
    if (!ok) return;
    try {
      const deletedIds = [...ids];
      await api("POST", "/api/works/batch-delete", { ids: deletedIds });
      toast(`已清理 ${deletedIds.length} 组失联记录到回收站`, {
        duration: 5500,
        actionLabel: "撤销恢复",
        onAction: async () => {
          try {
            await api("POST", "/api/works/restore", { ids: deletedIds });
            toast(`✓ 已恢复 ${deletedIds.length} 组记录`);
            await reloadWorkbench();
          } catch (re) { toast(re?.message || "恢复失败"); }
        },
      });
      await reloadWorkbench();
    } catch (e) {
      toast(e?.message || "清理失败", { type: "error" });
    }
  };

  const renderSummary = () => {
    const recItems = items.filter((x) => x.canRefetch);
    const unrecItems = items.filter((x) => !x.canRefetch);
    summaryMetaEl.textContent = `共 ${items.length} 组原图失联 · ${recItems.length} 组可尝试云端找回 · ${unrecItems.length} 组仅本地记录`;

    clear(actionsHost);
    if (recItems.length > 0) {
      actionsHost.appendChild(el("button", {
        type: "button",
        class: "btn btn-sm btn-primary",
        disabled: batchRunning,
        onClick: () => void runBatchRefetch(recItems),
      }, `☁ 批量从云端找回 (${recItems.length} 组)`));
    }
    actionsHost.appendChild(el("button", {
      type: "button",
      class: "btn btn-sm",
      onClick: () => openRelocateFolderModal({
        oldRoot: roots.length === 1 ? roots[0].root : "",
        onDone: reloadWorkbench,
      }),
    }, "📁 重新定位目录"));
    if (unrecItems.length > 0) {
      actionsHost.appendChild(el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: () => void deleteRunIDs(unrecItems.map((x) => x.run.id), "仅本地且原图已丢失"),
      }, `🧹 清理仅本地失效 (${unrecItems.length})`));
    }
    if (items.length > 0) {
      actionsHost.appendChild(el("button", {
        type: "button",
        class: "btn btn-sm btn-danger",
        onClick: () => void deleteRunIDs(items.map((x) => x.run.id), "原图失联"),
      }, `🗑 全部移入回收站 (${items.length})`));
    }
  };

  const renderRoots = () => {
    clear(rootsHost);
    if (!roots.length) {
      rootsHost.hidden = true;
      return;
    }
    rootsHost.hidden = false;
    rootsHost.appendChild(el("div", { class: "wk-missing-sec-label" }, "按原目录汇总（若你只是移动或重命名了文件夹，点「重新定位」即可整批恢复）"));
    roots.forEach((rg) => {
      rootsHost.appendChild(el("div", { class: "wk-missing-root-row" },
        el("div", { class: "wk-missing-root-info" },
          el("code", { class: "mono wk-missing-root-path", title: rg.root }, rg.root),
          el("span", { class: "muted", style: { fontSize: "11.5px" } },
            `${rg.count} 组作品` + (rg.recoverable > 0 ? ` · ${rg.recoverable} 组可尝试云端找回` : " · 仅本地记录")
          )
        ),
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => openRelocateFolderModal({ oldRoot: rg.root, onDone: reloadWorkbench }),
        }, "📁 重新定位此目录")
      ));
    });
  };

  const renderList = () => {
    clear(listHost);
    if (!items.length) {
      listHost.appendChild(el("div", { class: "card col", style: { padding: "28px", alignItems: "center", gap: "10px", textAlign: "center" } },
        el("strong", null, "✓ 所有本地作品原图完好无缺"),
        el("span", { class: "muted", style: { fontSize: "12.5px" } }, "已没有缺失原图的记录。"),
        onBackToAll ? el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: onBackToAll }, "返回全部作品") : null
      ));
      return;
    }
    items.forEach((it) => {
      const run = it.run;
      const title = cleanWorkTitleForStack(run.title) || "未命名作品";
      const refetchOneBtn = it.canRefetch ? el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: async () => {
          refetchOneBtn.disabled = true;
          refetchOneBtn.textContent = "拉取中…";
          try {
            const res = await api("POST", `/api/works/${encodeURIComponent(run.id)}/refetch`, {});
            if (Number(res?.refetchedCount || 0) > 0) {
              inkFeedback("已从云端找回原图", { icon: "check", tone: "seal" });
              await reloadWorkbench();
            } else {
              toast("云端未找到该原图", { type: "warn" });
              refetchOneBtn.disabled = false;
              refetchOneBtn.textContent = "☁ 找回";
            }
          } catch (e) {
            toast(e?.message || "云端拉取失败", { type: "warn" });
            refetchOneBtn.disabled = false;
            refetchOneBtn.textContent = "☁ 找回";
          }
        },
      }, "☁ 找回") : null;

      listHost.appendChild(el("div", { class: "wk-missing-row" },
        el("div", { class: "wk-missing-row-main" },
          el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } },
            el("span", { class: "badge" }, modeLabelShort(run.mode)),
            el("strong", { class: "wk-missing-row-title" }, title),
            it.canRefetch
              ? el("span", { class: "badge badge-ok" }, "☁ 可尝试云端找回")
              : el("span", { class: "badge" }, "仅本地"),
            el("span", { class: "muted", style: { fontSize: "11.5px" } }, `${shortDate(run.createdAt)} · ${it.missingImageCount} 张`)
          ),
          el("div", { class: "muted mono wk-missing-row-path", title: it.samplePath }, it.samplePath)
        ),
        el("div", { class: "wk-missing-row-acts" },
          onOpenRun ? el("button", {
            type: "button",
            class: "btn btn-sm",
            title: "查看残留的配方与提示词（仍可一键同配方再画）",
            onClick: () => onOpenRun(run.id),
          }, "📋 看配方") : null,
          refetchOneBtn,
          el("button", {
            type: "button",
            class: "btn btn-sm",
            title: "移入回收站",
            onClick: async () => {
              try {
                await api("DELETE", `/api/works/${encodeURIComponent(run.id)}`);
                items = items.filter((x) => x.run.id !== run.id);
                inkFeedback("已移入回收站", { tone: "muted" });
                renderSummary();
                renderList();
                void onMutated?.();
              } catch (e) { toast(e?.message || "移除失败"); }
            },
          }, "🗑")
        )
      ));
    });
  };

  clear(host);
  const wb = el("div", { class: "wk-missing-wb" },
    el("div", { class: "wk-missing-head" },
      el("div", { class: "col", style: { gap: "4px" } },
        el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } },
          el("strong", { style: { fontSize: "15px" } }, "⚠ 缺失本地原图的作品"),
          summaryMetaEl
        ),
        el("span", { class: "muted", style: { fontSize: "12px" } },
          "这些作品的硬盘原图已移动、删除或位于失效目录，主画廊已自动隔离它们以保持画面整洁；配方与提示词仍完整保留，你可重新定位目录、从云端找回或一键清理。"
        )
      ),
      actionsHost
    ),
    progressHost,
    rootsHost,
    listHost
  );
  host.appendChild(wb);
  renderSummary();
  renderRoots();
  renderList();
}
