import { api, clear, closeModal, el, inkFeedback, showModal, toast, viralCoverImg } from "../api.js";

const SYNC_PLATFORMS = [
  { id: "xiaohongshu", label: "小红书「我的收藏」", desc: "复用 Chrome 登录态读取收藏笔记，自动去重入库" },
  { id: "x_article", label: "X / Twitter Bookmarks", desc: "一键导入长期吃灰的推特书签与长文线程" },
  { id: "bilibili", label: "B站个人收藏夹", desc: "保留你原有的多个收藏夹分类，后续可提口播稿" },
  { id: "douyin", label: "抖音「我的收藏」", desc: "拉取网页版已收藏视频，防止原帖删除失效" },
];

export function openBookmarkSyncModal({ workerOnline = false, onOpenClipperSetup, onDone } = {}) {
  let maxItems = 60;
  let pollTimer = 0;
  let jobs = [];

  const body = el("div", { class: "col", style: { gap: "12px" } });
  const maxSel = el("select", {
    class: "input",
    style: { width: "124px", height: "32px", padding: "0 8px", fontSize: "12.5px", lineHeight: "32px" },
    onChange: (e) => { maxItems = Number(e.target.value || 60); },
  },
    el("option", { value: "30" }, "最多 30 条"),
    el("option", { value: "60", selected: true }, "最多 60 条"),
    el("option", { value: "100" }, "最多 100 条")
  );
  const jobsHost = el("div", { class: "col", style: { gap: "6px" } });

  function renderJobs() {
    clear(jobsHost);
    if (!jobs.length) return;
    jobsHost.append(
      el("div", { class: "muted", style: { fontSize: "12px", fontWeight: "700", marginTop: "4px" } }, "最近同步任务"),
      ...jobs.slice(0, 4).map((j) => {
        const meta = SYNC_PLATFORMS.find((p) => p.id === j.platform);
        const cls = j.status === "done" ? "is-ok" : (j.status === "needs_login" || j.status === "error" ? "is-err" : "is-live");
        return el("div", { class: `va-job-row ${cls}` },
          el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px" } },
            el("strong", { style: { fontSize: "12.5px" } }, meta?.label || j.platform),
            el("span", { style: { fontSize: "11.5px" } }, j.status === "done" ? `新增 ${j.added} · 已存 ${j.merged}` : `${j.percent || 10}%`)
          ),
          el("div", { class: "muted", style: { fontSize: "11.5px" } }, j.stageLabel || j.error || "")
        );
      })
    );
  }

  async function pollJobs() {
    try {
      const res = await api("GET", "/api/viral/bookmarks/sync/jobs");
      jobs = Array.isArray(res?.jobs) ? res.jobs : [];
      renderJobs();
      if (jobs.some((j) => j.status === "done")) {
        onDone?.();
      }
      if (!jobs.some((j) => j.status === "queued" || j.status === "running")) {
        window.clearInterval(pollTimer);
        pollTimer = 0;
      }
    } catch {}
  }

  if (!workerOnline) {
    body.append(
      el("div", { class: "va-repair-banner" },
        el("span", { style: { fontSize: "12.5px" } }, "🧩 未检测到 Chrome「手绘风灵感捕手」在线。请先安装/刷新扩展并保持 Chrome 打开对应平台登录态。"),
        onOpenClipperSetup
          ? el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: () => { closeModal(); onOpenClipperSetup(); } }, "去配置捕手")
          : null
      )
    );
  }

  body.append(
    el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center" } },
      el("span", { class: "muted", style: { fontSize: "12.5px" } }, "增量同步，自动按链接去重，已入库条目不会被覆盖。"),
      maxSel
    ),
    el("div", { class: "va-sync-grid" },
      ...SYNC_PLATFORMS.map((p) =>
        el("div", { class: "va-sync-card" },
          el("strong", { style: { fontSize: "13px" } }, p.label),
          el("span", { class: "muted", style: { fontSize: "11.5px", lineHeight: "1.5" } }, p.desc),
          el("button", {
            type: "button",
            class: "btn btn-sm btn-primary",
            style: { marginTop: "auto", alignSelf: "flex-start" },
            onClick: async (e) => {
              const btn = e.currentTarget;
              btn.disabled = true;
              try {
                await api("POST", "/api/viral/bookmarks/sync/start", { platform: p.id, maxItems });
                inkFeedback(`已入队：${p.label}`, { tone: "seal" });
                await pollJobs();
                if (!pollTimer) pollTimer = window.setInterval(pollJobs, 2000);
              } catch (err) {
                toast(err?.message || "启动同步失败");
              } finally {
                btn.disabled = false;
              }
            },
          }, "📥 立即同步")
        )
      )
    ),
    jobsHost
  );

  void pollJobs();
  pollTimer = window.setInterval(pollJobs, 2500);
  showModal("📥 同步平台吃灰收藏夹", body, [
    el("button", { type: "button", class: "btn", onClick: () => closeModal() }, "关闭"),
  ], {
    onClose: () => {
      if (pollTimer) {
        window.clearInterval(pollTimer);
        pollTimer = 0;
      }
    },
  });
}

export async function openVaultAIOrganizeModal({ scope = "unorganized", onApplied } = {}) {
  const body = el("div", { class: "col", style: { gap: "10px" } },
    el("div", { class: "muted", style: { fontSize: "13px" } }, "AI 正在批量阅读你的收藏标题与摘要，聚类专题文件夹并提炼每条的可复用价值…")
  );
  const applyBtn = el("button", { type: "button", class: "btn btn-primary", disabled: true }, "确认归档全部");
  showModal("✨ AI 一键整理吃灰收藏", body, [
    el("button", { type: "button", class: "btn", onClick: () => closeModal() }, "取消"),
    applyBtn,
  ]);

  try {
    const res = await api("POST", "/api/viral/ai-organize", { scope, apply: false });
    const clusters = Array.isArray(res?.clusters) ? res.clusters : [];
    const patches = Array.isArray(res?.patches) ? res.patches : [];
    clear(body);
    if (!patches.length) {
      body.append(el("div", { class: "muted" }, "暂无可整理的收藏建议。"));
      return;
    }
    const enabledIds = new Set(patches.map((p) => p.id));
    body.append(
      el("div", { class: "muted", style: { fontSize: "12.5px" } },
        `AI 已将 ${res.scanned || patches.length} 条收藏归类为 ${clusters.length} 个专题合集（Dry Run 预览，点确认才写入）：`
      ),
      ...clusters.map((cl) => {
        const rows = patches.filter((p) => p.folder === cl.name);
        return el("div", { class: "va-ai-grp-card" },
          el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px" } },
            el("strong", { style: { fontSize: "13px" } }, `📁 ${cl.name} (${rows.length})`),
            cl.summary ? el("span", { class: "muted", style: { fontSize: "11.5px" } }, cl.summary) : null
          ),
          el("div", { class: "col", style: { gap: "4px", marginTop: "6px" } },
            ...rows.map((p) => el("label", { class: "row", style: { gap: "6px", alignItems: "flex-start", fontSize: "12px", cursor: "pointer" } },
              el("input", {
                type: "checkbox",
                checked: true,
                style: { marginTop: "2px" },
                onChange: (e) => {
                  if (e.target.checked) enabledIds.add(p.id);
                  else enabledIds.delete(p.id);
                  applyBtn.textContent = `确认归档 (${enabledIds.size} 条)`;
                },
              }),
              el("div", { class: "col", style: { gap: "1px", minWidth: 0 } },
                el("div", null,
                  p.structureTag ? el("span", { class: "va-mini-tag", style: { marginRight: "5px" } }, p.structureTag) : null,
                  el("span", { style: { fontWeight: "600" } }, p.title || p.id)
                ),
                p.reuseSummary ? el("span", { class: "muted", style: { fontSize: "11.5px" } }, `→ ${p.reuseSummary}`) : null
              )
            ))
          )
        );
      })
    );
    applyBtn.disabled = false;
    applyBtn.textContent = `确认归档 (${enabledIds.size} 条)`;
    applyBtn.onclick = async () => {
      const selected = patches.filter((p) => enabledIds.has(p.id));
      if (!selected.length) return toast("请至少勾选 1 条");
      applyBtn.disabled = true;
      applyBtn.textContent = "归档中…";
      try {
        const ap = await api("POST", "/api/viral/ai-organize", { apply: true, patches: selected });
        closeModal();
        inkFeedback(`已整理归档 ${ap?.applied || 0} 条收藏`, { tone: "seal" });
        await onApplied?.();
      } catch (err) {
        toast(err?.message || "写入失败");
        applyBtn.disabled = false;
      }
    };
  } catch (err) {
    clear(body);
    body.append(el("div", { class: "vr-cloud-err" }, err?.message || "AI 整理失败"));
  }
}

export function openVaultSynthesizeModal({ items = [], onSendToEditor, onGoArticle, onGoCreate, onReused } = {}) {
  if (!items.length) return toast("请先选择至少 1 条收藏");
  let target = "topic";
  const goalInp = el("input", {
    type: "text",
    class: "input",
    placeholder: "可选：补充你的受众或想切入的角度（如：面向刚入行的自由设计师）",
    style: { width: "100%" },
  });
  const resultHost = el("div", { class: "col", style: { gap: "8px" } });
  const runBtn = el("button", { type: "button", class: "btn btn-primary" }, "✨ AI 融合生成新方案");

  const mkTargetBtn = (id, label) => el("button", {
    type: "button",
    class: "btn btn-sm" + (target === id ? " btn-primary" : ""),
    onClick: (e) => {
      target = id;
      for (const b of e.currentTarget.parentElement.querySelectorAll("button")) {
        b.classList.toggle("btn-primary", b.dataset.tid === id);
      }
    },
    dataset: { tid: id },
  }, label);

  const body = el("div", { class: "col", style: { gap: "10px" } },
    el("div", { class: "muted", style: { fontSize: "12.5px" } },
      `已选中 ${items.length} 条收藏素材，AI 将提炼互补观点与热评痛点，禁止照抄，生成全新原创方案：`
    ),
    el("div", { class: "row", style: { gap: "5px", flexWrap: "wrap" } },
      ...items.slice(0, 6).map((it) => el("span", { class: "va-mini-tag" }, (it.title || "未命名").slice(0, 18))),
      items.length > 6 ? el("span", { class: "muted", style: { fontSize: "11.5px" } }, `等 ${items.length} 条`) : null
    ),
    el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
      mkTargetBtn("topic", "🎯 融合出原创选题"),
      mkTargetBtn("article", "📝 生成长文大纲草稿"),
      mkTargetBtn("xhs_series", "🎨 小红书套图规划")
    ),
    goalInp,
    resultHost
  );

  runBtn.onclick = async () => {
    runBtn.disabled = true;
    runBtn.textContent = "融合中…";
    clear(resultHost);
    resultHost.append(el("div", { class: "muted", style: { fontSize: "12.5px" } }, "正在跨素材提炼共性痛点与新切角…"));
    try {
      const res = await api("POST", "/api/viral/synthesize", {
        itemIds: items.map((x) => x.id),
        target,
        goal: goalInp.value.trim(),
      });
      clear(resultHost);
      const refTag = `synth:${res.title || "融合方案"}`;
      const markAllReused = async () => {
        for (const it of items) {
          try {
            await api("PATCH", `/api/viral/${encodeURIComponent(it.id)}`, { appendUsedInRef: refTag });
            it.digestStatus = "reused";
          } catch {}
        }
        onReused?.();
      };
      resultHost.append(
        el("div", { class: "va-synth-result" },
          el("strong", { style: { fontSize: "14px" } }, res.title || "融合新方案"),
          res.subtitle ? el("div", { class: "muted", style: { fontSize: "12.5px" } }, res.subtitle) : null,
          res.hook ? el("div", { style: { fontSize: "12.5px", lineHeight: "1.6" } }, el("strong", null, "开头钩子："), res.hook) : null,
          res.synthesisNote ? el("div", { class: "muted", style: { fontSize: "12px", lineHeight: "1.55" } }, `💡 ${res.synthesisNote}`) : null,
          Array.isArray(res.outline) && res.outline.length
            ? el("ol", { style: { margin: "4px 0 0 18px", padding: 0, fontSize: "12.5px", lineHeight: "1.6" } }, ...res.outline.map((o) => el("li", null, String(o))))
            : null,
          res.visualPlan ? el("div", { class: "muted", style: { fontSize: "12px" } }, `🎨 视觉建议：${res.visualPlan}`) : null,
          el("div", { class: "row", style: { gap: "8px", flexWrap: "wrap", marginTop: "8px" } },
            el("button", {
              type: "button",
              class: "btn btn-sm btn-primary",
              onClick: async () => {
                await markAllReused();
                closeModal();
                onSendToEditor?.(`基于 ${items.length} 条旧藏融合的选题：《${res.title}》\n钩子：${res.hook || ""}\n骨架：${(res.outline || []).join(" / ")}`);
              },
            }, "🎯 送选题主编深化"),
            el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: async () => {
                await markAllReused();
                closeModal();
                onGoArticle?.(res.draftMarkdown || `# ${res.title}\n\n${res.hook || ""}\n`);
              },
            }, "📝 去文章开写"),
            el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: async () => {
                await markAllReused();
                closeModal();
                onGoCreate?.(`${res.title || ""} ${res.visualPlan || ""}`.trim());
              },
            }, "🎨 去生图做套图")
          )
        )
      );
      inkFeedback("融合方案已生成", { tone: "seal" });
    } catch (err) {
      clear(resultHost);
      resultHost.append(el("div", { class: "vr-cloud-err" }, err?.message || "融合失败"));
    } finally {
      runBtn.disabled = false;
      runBtn.textContent = "↻ 重新融合";
    }
  };

  showModal(`🧪 多条融合二创 (${items.length} 条素材)`, body, [
    el("button", { type: "button", class: "btn", onClick: () => closeModal() }, "关闭"),
    runBtn,
  ]);
}

export function renderVaultResurfaceStrip({ data, collapsed, onToggle, onOpenItem, onSendToEditor, onMarkStatus }) {
  const items = Array.isArray(data?.items) ? data.items : [];
  const stats = data?.stats || {};
  const total = Number(stats.total || 0);
  const digested = Number(stats.digested || 0);
  if (!total || !items.length) return null;
  const pct = total > 0 ? Math.min(100, Math.round((digested / total) * 100)) : 0;

  return el("section", { class: "vr-resurface-strip" + (collapsed ? " is-collapsed" : "") },
    el("div", { class: "vr-briefing-head" },
      el("button", { type: "button", class: "vr-briefing-toggle", onClick: onToggle },
        el("span", { class: "vr-briefing-title" }, "🎲 今日旧藏唤醒"),
        el("span", { class: "muted", style: { fontSize: "11.5px" } }, `已盘活 ${digested} / ${total} 条 (${pct}%) · 沉睡待用 ${stats.sleeping ?? Math.max(0, total - digested)} 条`),
        el("span", { class: "vr-briefing-caret" }, collapsed ? "展开 ▾" : "收起 ▴")
      ),
      el("div", { class: "vr-digest-meter", title: `收藏夹消化进度 ${pct}%` },
        el("div", { class: "vr-digest-fill", style: { width: `${pct}%` } })
      )
    ),
    collapsed
      ? null
      : el("div", { class: "vr-resurface-grid" },
          ...items.map((it) => {
            const thumb = it.coverUrl ? viralCoverImg(it.coverUrl, 520) : "";
            return el("div", { class: "vr-resurface-card", onClick: () => onOpenItem?.(it) },
              thumb
                ? el("img", { class: "vr-resurface-thumb", src: thumb, alt: "", "data-local-fallback": "1", onError: (e) => { e.currentTarget.style.display = "none"; } })
                : null,
              el("div", { class: "col", style: { gap: "4px", minWidth: 0, flex: "1" } },
                el("div", { class: "vr-resurface-title" }, it.title || "未命名收藏"),
                it.reuseSummary ? el("span", { class: "muted", style: { fontSize: "11px" } }, it.reuseSummary) : null,
                el("div", { class: "row", style: { gap: "5px", flexWrap: "wrap", marginTop: "2px" } },
                  el("button", {
                    type: "button",
                    class: "btn-link",
                    style: { fontSize: "11.5px", color: "#c84b31", fontWeight: "700" },
                    onClick: (e) => { e.stopPropagation(); onSendToEditor?.(it); },
                  }, "✨ 送主编二创"),
                  el("button", {
                    type: "button",
                    class: "btn-link",
                    style: { fontSize: "11.5px" },
                    onClick: (e) => { e.stopPropagation(); onMarkStatus?.(it, "evergreen"); },
                  }, "📌 常青"),
                  el("button", {
                    type: "button",
                    class: "btn-link",
                    style: { fontSize: "11.5px", color: "#7a6f64" },
                    onClick: (e) => { e.stopPropagation(); onMarkStatus?.(it, "archived"); },
                  }, "归档")
                )
              )
            );
          })
        )
  );
}
