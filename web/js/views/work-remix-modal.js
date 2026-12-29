import { api, bindLocalImgFallback, bindRemoteImgRetry, clear, closeModal, copyText, el, inkFeedback, localImg, localRawImg, openURL, pulseAnchor, remoteThumb, showModal, toast, toWebp } from "../api.js";
import { categoryDefaultPrice, getAutoShareSnapshot } from "../autoshare.js";

function absSiteUrl(pathOrUrl, siteBase) {
  if (!pathOrUrl) return "";
  if (/^https?:\/\//i.test(pathOrUrl) || pathOrUrl.startsWith("data:")) return pathOrUrl;
  const base = (siteBase || "https://handraw-style.com").replace(/\/+$/, "");
  return `${base}/${String(pathOrUrl).replace(/^\/+/, "")}`;
}

function resolveSlotPrompt(basePrompt, slots, values) {
  let out = String(basePrompt || "");
  if (!Array.isArray(slots) || !slots.length) return out;
  const replacements = [];
  for (const s of slots) {
    const key = s?.key || "";
    const defVal = String(s?.defaultValue || "").trim();
    const curVal = String(values[key] ?? defVal).trim();
    if (key && out.includes(`{{${key}}}`)) {
      out = out.split(`{{${key}}}`).join(curVal || defVal);
      continue;
    }
    if (!curVal || curVal === defVal) continue;
    if (defVal && out.includes(defVal)) {
      out = out.split(defVal).join(curVal);
    } else {
      replacements.push(`${s.label || key}：${curVal}`);
    }
  }
  if (replacements.length) {
    out = `${out}\n\n【本次同款替换要求】${replacements.join("；")}`;
  }
  return out;
}

function galleryLabelOf(gid) {
  return ({
    "ruic-poses": "姿态图鉴",
    "ruic-costumes": "衣装图鉴",
    "ruic-faces": "人像图鉴",
  }[String(gid || "")] || String(gid || "开源图鉴"));
}

function renderLocalRefDisclosure(refSpecs) {
  if (!Array.isArray(refSpecs) || !refSpecs.length) return null;
  return el("div", { class: "col", style: { gap: "6px", padding: "10px 12px", borderRadius: "10px", border: "1px solid var(--line)", background: "var(--bg-elevated, var(--paper))" } },
    el("strong", { style: { fontSize: "12.5px" } }, `🖼 将随本次分享一并公开的参考图（共 ${refSpecs.length} 张）`),
    ...refSpecs.map((rf, i) => {
      const idx = Number(rf?.index || (i + 1));
      const isGal = rf?.source === "gallery";
      const label = isGal
        ? `${galleryLabelOf(rf.galleryId)} · ${rf.label || rf.itemId || ""}${rf.variant ? ` (${rf.variant})` : ""}`
        : (rf?.label || `参考图 ${idx}`);
      const badge = isGal ? "开源图鉴引用 · 不上传图片" : "压缩去 EXIF · 云端去重秒传";
      return el("div", { class: "row", style: { justifyContent: "space-between", gap: "8px", fontSize: "12px" } },
        el("span", { style: { overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" } }, `图 ${idx} · ${label}`),
        el("span", { class: "badge", style: { flexShrink: "0", fontSize: "11px" } }, badge)
      );
    }),
    el("span", { class: "muted", style: { fontSize: "11.5px" } }, "垫图生成的灵感公开时须一并公开所用参考图，以便买家解锁后一键做同款；若含隐私照片请勿发布。")
  );
}

async function encodeLocalRefSpecs(refSpecs) {
  const refEncoded = {};
  if (!Array.isArray(refSpecs) || !refSpecs.length) return refEncoded;
  for (const rf of refSpecs) {
    if (!rf || rf.source === "gallery" || rf.source === "catalog" || !rf.localPath) continue;
    try {
      const enc = await toWebp(localRawImg(rf.localPath), { maxEdge: 1024, quality: 0.82 });
      if (enc) refEncoded[rf.localPath] = enc;
    } catch {}
  }
  return refEncoded;
}

export function openShareInspirationModal(item, ctx, onDone) {
  if (!item?.id) return;
  if (item.runPublishedWorkId) {
    toast("该图片已作为社区作品发布，同一张图片不可重复上架到灵感库");
    if (item.runPublishedUrl) openURL(item.runPublishedUrl);
    return;
  }
  if (item.runIsSkill) {
    toast("该图片使用手绘 Skill 配方生成，请前往画廊发布为「社区作品」");
    return;
  }
  const isPublished = Boolean(item.publishedId);
  const savedDefaultInspPrice = categoryDefaultPrice(getAutoShareSnapshot().config, "inspiration");
  let priceVal = item.publishedPrice >= 1 && item.publishedPrice <= 20 ? item.publishedPrice : savedDefaultInspPrice;

  const titleIn = el("input", { class: "input", value: item.title || "", placeholder: "给这张灵感起个一眼看懂的中文标题" });
  const promptIn = el("textarea", {
    class: "input mono",
    rows: 5,
    placeholder: "可执行的完整提示词（建议先用 AI 一键整理去掉废话）",
  }, item.prompt || item.promptZh || item.rawText || "");
  const promptZhIn = isPublished ? el("textarea", {
    class: "input",
    rows: 3,
    placeholder: "中文理解版（选填）",
  }, item.promptZh || "") : null;
  const notesIn = el("input", {
    class: "input",
    value: item.notes || "",
    placeholder: "可选：使用心得、适配比例或避坑提示（社区用户可见）",
  });
  const tagsIn = el("input", {
    class: "input",
    value: Array.isArray(item.tags) ? item.tags.join("，") : "",
    placeholder: "标签，用逗号分隔，例如：手绘，小红书封面，治愈",
  });
  const sourceUrlIn = el("input", {
    class: "input",
    type: "url",
    value: item.sourceUrl || "",
    placeholder: "来源链接（选填，解锁后可见）",
  });

  const priceInput = el("input", {
    class: "input",
    type: "number",
    min: "1",
    max: "20",
    value: String(priceVal),
    style: { width: "84px" },
  });
  const creatorCutHint = el("span", { class: "muted" }, "");
  const presetBtns = [];
  const updateCutHint = (val) => {
    const p = Math.max(1, Math.min(20, Math.round(Number(val ?? priceInput.value) || 5)));
    priceVal = p;
    priceInput.value = String(p);
    const cut = Math.max(1, Math.floor((p * 80) / 100));
    creatorCutHint.textContent = `每被解锁 1 次，你自动获得 +${cut} 积分（80% 创作者分成）`;
    presetBtns.forEach(({ n, btn }) => {
      btn.classList.toggle("pill-accent", n === p);
    });
  };
  priceInput.addEventListener("input", () => updateCutHint(priceInput.value));

  const presetsRow = el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } });
  [2, 5, 8, 10, 15, 20].forEach((n) => {
    const btn = el("button", {
      type: "button",
      class: "pill-btn" + (n === priceVal ? " pill-accent" : ""),
      onClick: () => updateCutHint(n),
    }, n === 5 ? `${n} 积分（推荐）` : `${n} 积分`);
    presetBtns.push({ n, btn });
    presetsRow.appendChild(btn);
  });
  updateCutHint(priceVal);

  const pricingBox = el("div", { class: "card col", style: { gap: "8px", padding: "12px", background: "var(--accent-soft)", borderColor: "color-mix(in srgb, var(--accent) 32%, var(--line))" } },
    el("div", { class: "row", style: { justifyContent: "space-between", flexWrap: "wrap", gap: "6px" } },
      el("strong", null, isPublished ? "🔒 调整积分解锁定价（1~20 积分）" : "🔒 积分解锁定价（必填 1~20 积分 · 不支持免费）"),
      el("span", { class: "badge badge-accent" }, "作者享 80% 分成")
    ),
    presetsRow,
    el("div", { class: "row", style: { gap: "10px", flexWrap: "wrap" } },
      el("span", { style: { fontSize: "12.5px" } }, "自定义积分（1~20）："),
      priceInput,
      creatorCutHint
    ),
    el("span", { class: "muted", style: { fontSize: "11.5px" } }, "效果图免费展示，完整提示词与可替换变量需消耗积分后解锁。积分仅用于解锁收费提示词、付费画风与社区付费贴，不可兑换生图额度。")
  );

  const previewImgSrc = item.imagePath ? localImg(item.imagePath, 360) : (item.imageUrl ? remoteThumb(item.imageUrl, 360) : "");
  const conflictArea = el("div", { class: "col", style: { gap: "6px" } });
  const body = el("div", { class: "col", style: { gap: "12px" } },
    previewImgSrc ? el("div", { class: "row", style: { gap: "12px", alignItems: "center" } },
      (item.imagePath
        ? bindLocalImgFallback(el("img", { src: previewImgSrc, alt: "", style: { width: "76px", height: "76px", objectFit: "cover", borderRadius: "8px", border: "1px solid var(--line)" } }), { compact: true })
        : bindRemoteImgRetry(el("img", { src: previewImgSrc, alt: "", style: { width: "76px", height: "76px", objectFit: "cover", borderRadius: "8px", border: "1px solid var(--line)" } }))),
      el("div", { class: "col", style: { gap: "4px", flex: "1" } },
        el("strong", null, item.title || (isPublished ? "更新线上灵感" : "准备分享灵感")),
        el("span", { class: "muted" }, isPublished
          ? "修改后的标题、完整提示词、标签、心得与定价将同步更新到 handraw-style.com 线上灵感卡。"
          : "不限图片来源（支持纯提示词创作或从 X / 网页收集整理的优质提示词），系统按内容指纹保护首位分享者的解锁收益权并防止与社区作品重复。")
      )
    ) : null,
    conflictArea,
    renderLocalRefDisclosure(item.refSpecs),
    el("div", { class: "field" }, el("label", null, "灵感标题"), titleIn),
    el("div", { class: "field" }, el("label", null, "完整提示词"), promptIn),
    promptZhIn ? el("div", { class: "field" }, el("label", null, "中文理解版（选填）"), promptZhIn) : null,
    pricingBox,
    el("div", { class: "row", style: { gap: "10px" } },
      el("div", { class: "field", style: { flex: "1" } }, el("label", null, "标签"), tagsIn),
      el("div", { class: "field", style: { flex: "1" } }, el("label", null, "一句话心得（可选）"), notesIn)
    ),
    el("div", { class: "field" }, el("label", null, "来源链接（选填，解锁后展示给已解锁用户）"), sourceUrlIn)
  );

  const submitLabel = isPublished ? "☁ 保存并同步到网上" : "立即上架积分解锁";
  const submitBtn = el("button", {
    type: "button",
    class: "btn btn-primary",
    onClick: async () => {
      const promptTxt = promptIn.value.trim();
      if (!promptTxt) {
        toast("请填写完整提示词后再分享");
        promptIn.focus();
        return;
      }
      const price = Math.max(1, Math.min(20, Math.round(Number(priceInput.value) || 5)));
      const tags = tagsIn.value.split(/[,，、\s]+/).map((s) => s.replace(/^#/, "").trim()).filter(Boolean);
      const rawSource = sourceUrlIn.value.trim();
      const sourceUrl = /^https?:\/\//i.test(rawSource) ? rawSource : "";
      if (rawSource && !sourceUrl) {
        toast("来源链接须以 http:// 或 https:// 开头");
        sourceUrlIn.focus();
        return;
      }
      submitBtn.disabled = true;
      submitBtn.textContent = isPublished ? "正在同步到网上…" : "正在压缩 WebP 并上架…";
      clear(conflictArea);
      try {
        let encoded = "";
        let refEncoded = {};
        if (!isPublished) {
          if (item.imagePath) {
            encoded = await toWebp(localRawImg(item.imagePath), { maxEdge: 1024, quality: 0.85 });
          }
          refEncoded = await encodeLocalRefSpecs(item.refSpecs);
        }
        const payload = {
          title: titleIn.value.trim(),
          prompt: promptTxt,
          notes: notesIn.value.trim(),
          tags,
          sourceUrl,
          price,
          encoded,
          refEncoded,
        };
        if (promptZhIn) {
          payload.promptZh = promptZhIn.value.trim();
        }
        const res = await api("POST", `/api/inspirations/${encodeURIComponent(item.id)}/publish`, payload);
        ctx.refreshTopbar?.();
        onDone?.(res);

        if (res?.alreadyPublished && res?.cloudSynced === false) {
          submitBtn.disabled = false;
          submitBtn.textContent = submitLabel;
          toast(`已保存到本地，同步到网上失败：${res.cloudSyncError || "请检查网络或重试"}`);
          return;
        }

        const shareUrl = res.fullUrl || res.url || "";
        const cut = Math.max(1, Math.floor((price * 80) / 100));
        const receipt = el("div", { class: "col insp-receipt" },
          el("div", { class: "insp-receipt-badge" }, isPublished ? `☁ 已同步更新到线上 · ${price} 积分/次` : `🔒 已上架积分解锁 · ${price} 积分/次`),
          el("h3", { style: { margin: "4px 0 0" } }, titleIn.value.trim() || item.title),
          el("p", { class: "muted", style: { margin: 0 } }, isPublished
            ? "最新标题、完整提示词、标签与定价已同步到社区灵感广场！"
            : `效果图已公开展示，其他用户每消耗 ${price} 积分解锁一次，你将自动获得 +${cut} 积分创作者分成（80%）！`
          ),
          shareUrl ? el("div", { class: "insp-receipt-link mono" }, shareUrl) : null
        );
        showModal(isPublished ? "同步成功" : "分享战报", receipt, [
          shareUrl ? el("button", {
            type: "button",
            class: "btn",
            onClick: async () => toast((await copyText(shareUrl)) ? "已复制社区分享链接" : "复制失败"),
          }, "📋 复制链接") : null,
          shareUrl ? el("button", {
            type: "button",
            class: "btn",
            onClick: () => openURL(shareUrl),
          }, "↗ 在网站查看") : null,
          el("button", {
            type: "button",
            class: "btn btn-primary",
            onClick: () => {
              closeModal();
              ctx.go("inspirations", { tab: "plaza" });
            },
          }, "去社区灵感广场看看"),
        ].filter(Boolean));
      } catch (e) {
        submitBtn.disabled = false;
        submitBtn.textContent = submitLabel;
        const msg = e?.message || "发布失败";
        if (e?.conflictTarget) {
          const ct = e.conflictTarget;
          const cUrl = ct.fullUrl || ct.url || "";
          const cKind = ct.kind === "work" ? "社区作品" : "社区灵感";
          conflictArea.appendChild(el("div", { class: "card row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px", padding: "10px 12px", borderColor: "var(--accent)" } },
            el("span", { style: { fontSize: "12.5px" } }, `⚠ 该图已作为${cKind}《${ct.title || ct.id || ""}》上架，不可重复发布`),
            cUrl ? el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: () => openURL(cUrl) }, "↗ 查看已有内容") : null
          ));
        }
        if (/登录|login|401/i.test(msg)) {
          toast("请先在「设置 → 账号」登录手绘风账号后再分享赚积分");
        } else {
          toast(msg);
        }
      }
    },
  }, submitLabel);

  showModal(isPublished ? "更新线上灵感（同步到网上）" : "分享到社区赚积分", body, [
    el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
    submitBtn,
  ]);
}

function parseTagList(raw) {
  return String(raw || "")
    .split(/[,，、\s]+/)
    .map((s) => s.replace(/^#/, "").trim())
    .filter(Boolean);
}

function mergeTags(baseTags, extraTags) {
  const out = [];
  const seen = new Set();
  for (const t of [...(Array.isArray(baseTags) ? baseTags : []), ...(extraTags || [])]) {
    const clean = String(t || "").replace(/^#/, "").trim();
    if (!clean || seen.has(clean)) continue;
    seen.add(clean);
    out.push(clean);
  }
  return out;
}

export function openBatchShareInspirationsModal(items, ctx, opts = {}) {
  const initialList = (Array.isArray(items) ? items : []).filter((it) => it && it.id && !it.runPublishedWorkId && !it.runIsSkill);
  if (!initialList.length) {
    toast("所选条目不可重复分享到灵感库（可能已作为社区作品上架或属手绘配方作品）");
    return;
  }

  let queue = initialList.map((item) => ({
    item,
    status: "idle", // idle | queued | running | done | error | cancelled
    error: "",
    url: item.publishedUrl || "",
  }));

  let priceVal = 5;
  let running = false;
  let stopRequested = false;
  let authFailed = false;
  let hasRun = false;
  let closeNotified = false;

  const priceInput = el("input", {
    class: "input",
    type: "number",
    min: "1",
    max: "20",
    value: String(priceVal),
    style: { width: "84px" },
  });
  const creatorCutHint = el("span", { class: "muted" }, "");
  const presetBtns = [];
  const updateCutHint = (val) => {
    const p = Math.max(1, Math.min(20, Math.round(Number(val ?? priceInput.value) || 5)));
    priceVal = p;
    priceInput.value = String(p);
    const cut = Math.max(1, Math.floor((p * 80) / 100));
    creatorCutHint.textContent = `每张每被解锁 1 次，你自动获得 +${cut} 积分（80% 分成）`;
    presetBtns.forEach(({ n, btn }) => btn.classList.toggle("pill-accent", n === p));
  };
  priceInput.addEventListener("input", () => updateCutHint(priceInput.value));

  const presetsRow = el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } });
  [2, 5, 8, 10, 15, 20].forEach((n) => {
    const btn = el("button", {
      type: "button",
      class: "pill-btn" + (n === priceVal ? " pill-accent" : ""),
      onClick: () => {
        if (running) return;
        updateCutHint(n);
      },
    }, n === 5 ? `${n} 积分（推荐）` : `${n} 积分`);
    presetBtns.push({ n, btn });
    presetsRow.appendChild(btn);
  });
  updateCutHint(priceVal);

  const extraTagsIn = el("input", {
    class: "input",
    placeholder: "可选：用逗号分隔，会追加到每条原有标签中",
  });
  const fallbackNotesIn = el("input", {
    class: "input",
    placeholder: "可选：仅填充给未填写心得的条目",
  });

  const pricingBox = el("div", {
    class: "card col",
    style: {
      gap: "8px",
      padding: "12px",
      background: "var(--accent-soft)",
      borderColor: "color-mix(in srgb, var(--accent) 32%, var(--line))",
    },
  },
    el("div", { class: "row", style: { justifyContent: "space-between", flexWrap: "wrap", gap: "6px" } },
      el("strong", null, "🔒 统一积分解锁定价（必填 1~20 积分 · 不支持免费）"),
      el("span", { class: "badge badge-accent" }, "作者享 80% 分成")
    ),
    presetsRow,
    el("div", { class: "row", style: { gap: "10px", flexWrap: "wrap" } },
      el("span", { style: { fontSize: "12.5px" } }, "自定义积分（1~20）："),
      priceInput,
      creatorCutHint
    ),
    el("span", { class: "muted", style: { fontSize: "11.5px" } }, "批量上架保留每张图各自的标题、提示词与标签，效果图公开展示，完整提示词按上述统一定价解锁。")
  );

  const metaFieldsRow = el("div", { class: "row insp-batch-meta-row", style: { gap: "10px", flexWrap: "wrap" } },
    el("div", { class: "field", style: { flex: "1 1 220px" } }, el("label", null, "统一追加标签（可选）"), extraTagsIn),
    el("div", { class: "field", style: { flex: "1 1 220px" } }, el("label", null, "默认补充心得（可选）"), fallbackNotesIn)
  );

  const progressWrap = el("div", { class: "insp-batch-progress hidden" });
  const progressLabel = el("div", { class: "row", style: { justifyContent: "space-between", fontSize: "12.5px" } });
  const progressTitle = el("strong", null, "");
  const progressPct = el("span", { class: "muted mono" }, "");
  progressLabel.appendChild(progressTitle);
  progressLabel.appendChild(progressPct);
  const progressFill = el("div", { class: "insp-batch-progress-fill", style: { width: "0%" } });
  progressWrap.appendChild(progressLabel);
  progressWrap.appendChild(el("div", { class: "insp-batch-progress-track" }, progressFill));

  const summaryWrap = el("div", { class: "insp-batch-summary hidden" });
  const queueHeader = el("div", { class: "row", style: { justifyContent: "space-between", flexWrap: "wrap", gap: "8px", alignItems: "center" } });
  const queueListEl = el("div", { class: "insp-batch-list col" });
  const footerBox = el("div", { class: "row insp-batch-footer", style: { width: "100%", justifyContent: "flex-end", gap: "8px", flexWrap: "wrap" } });

  const setControlsDisabled = (disabled) => {
    priceInput.disabled = disabled;
    extraTagsIn.disabled = disabled;
    fallbackNotesIn.disabled = disabled;
    presetBtns.forEach(({ btn }) => { btn.disabled = disabled; });
  };

  const getStats = () => {
    let done = 0;
    let error = 0;
    let cancelled = 0;
    let pending = 0;
    for (const q of queue) {
      if (q.status === "done") done++;
      else if (q.status === "error") error++;
      else if (q.status === "cancelled") cancelled++;
      else pending++;
    }
    return { done, error, cancelled, pending, total: queue.length };
  };

  const notifyCloseOnce = () => {
    if (closeNotified) return;
    closeNotified = true;
    stopRequested = true;
    const succeededIds = queue.filter((q) => q.status === "done").map((q) => q.item.id);
    const failedIds = queue.filter((q) => q.status === "error" || q.status === "cancelled").map((q) => q.item.id);
    opts.onClose?.({
      succeededIds,
      failedIds,
      anySucceeded: succeededIds.length > 0,
      wasRunning: running,
    });
  };

  const renderQueue = () => {
    clear(queueHeader);
    const alreadyPubCount = queue.filter((q) => q.item.publishedId && q.status === "idle").length;
    const stats = getStats();
    const headerTitle = hasRun
      ? `分享清单 · 共 ${stats.total} 项（成功 ${stats.done}${stats.error ? ` · 失败 ${stats.error}` : ""}${stats.cancelled ? ` · 取消 ${stats.cancelled}` : ""}）`
      : `待分享清单 · 共 ${stats.total} 项`;
    queueHeader.appendChild(el("strong", { style: { fontSize: "13px" } }, headerTitle));
    if (!running && !hasRun && alreadyPubCount > 0) {
      queueHeader.appendChild(el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: () => {
          queue = queue.filter((q) => !q.item.publishedId);
          renderQueue();
          renderFooter();
        },
      }, `移除已分享项 (${alreadyPubCount})`));
    }

    clear(queueListEl);
    if (!queue.length) {
      queueListEl.appendChild(el("div", { class: "muted", style: { padding: "18px 8px", textAlign: "center" } }, "清单已清空，请关闭窗口重新选择要分享的灵感图片。"));
      return;
    }

    queue.forEach((entry) => {
      const it = entry.item;
      const thumbSrc = it.imagePath ? localImg(it.imagePath, 160) : (it.imageUrl ? remoteThumb(it.imageUrl, 160) : "");
      const excerpt = (it.promptZh || it.prompt || it.rawText || "").replace(/\s+/g, " ").trim().slice(0, 72);

      let statusNode = null;
      if (entry.status === "idle") {
        statusNode = el("span", { class: "badge" }, it.publishedId ? "已分享 · 将更新" : "待分享");
      } else if (entry.status === "queued") {
        statusNode = el("span", { class: "badge" }, "等待中");
      } else if (entry.status === "running") {
        statusNode = el("span", { class: "badge badge-accent insp-batch-status-running" },
          el("span", { class: "dot-pulse" }),
          "上传中…"
        );
      } else if (entry.status === "done") {
        statusNode = el("span", { class: "badge badge-ok" }, "✓ 已分享");
      } else if (entry.status === "error") {
        statusNode = el("span", { class: "badge insp-badge-err" }, "✕ 失败");
      } else if (entry.status === "cancelled") {
        statusNode = el("span", { class: "badge" }, "已取消");
      }

      const rowActions = el("div", { class: "row", style: { gap: "6px", flexShrink: "0", alignItems: "center" } },
        statusNode,
        entry.status === "done" && entry.url
          ? el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: () => openURL(entry.url),
            }, "查看 ↗")
          : null,
        !running && entry.status === "idle"
          ? el("button", {
              type: "button",
              class: "btn btn-sm insp-batch-remove-btn",
              title: "从本次批量分享中移除",
              "aria-label": `移除 ${it.title || "该条目"}`,
              onClick: () => {
                queue = queue.filter((q) => q.item.id !== it.id);
                renderQueue();
                renderFooter();
              },
            }, "✕")
          : null
      );

      const rowEl = el("div", {
        class: "insp-batch-row" + (entry.status === "running" ? " is-running" : "") + (entry.status === "done" ? " is-done" : "") + (entry.status === "error" ? " is-error" : ""),
        dataset: { id: it.id, status: entry.status },
      },
        thumbSrc
          ? (it.imagePath
            ? bindLocalImgFallback(el("img", { class: "insp-batch-thumb", src: thumbSrc, alt: it.title || "" }), { compact: true })
            : bindRemoteImgRetry(el("img", { class: "insp-batch-thumb", src: thumbSrc, alt: it.title || "" })))
          : el("div", { class: "insp-batch-thumb insp-batch-thumb-empty" }, "文"),
        el("div", { class: "col insp-batch-row-info" },
          el("div", { class: "insp-batch-row-title", title: it.title || "未命名灵感" }, it.title || "未命名灵感"),
          entry.error
            ? el("div", { class: "insp-batch-row-err" }, entry.error)
            : el("div", { class: "muted insp-batch-row-sub" }, excerpt || "无提示词预览")
        ),
        rowActions
      );
      entry._node = rowEl;
      queueListEl.appendChild(rowEl);
    });
  };

  const renderSummary = () => {
    clear(summaryWrap);
    if (!hasRun || running) {
      summaryWrap.classList.add("hidden");
      return;
    }
    const stats = getStats();
    const cut = Math.max(1, Math.floor((priceVal * 80) / 100));
    summaryWrap.classList.remove("hidden");
    summaryWrap.classList.toggle("is-ok", stats.error === 0 && stats.cancelled === 0 && stats.done > 0);
    summaryWrap.classList.toggle("is-warn", stats.error > 0 || stats.cancelled > 0);

    if (authFailed) {
      summaryWrap.appendChild(el("div", { class: "row", style: { justifyContent: "space-between", flexWrap: "wrap", gap: "8px", alignItems: "center" } },
        el("div", { class: "col", style: { gap: "2px" } },
          el("strong", null, "请先登录手绘风账号后再批量分享"),
          el("span", { class: "muted", style: { fontSize: "12px" } }, "已暂停剩余分享队列，登录后回到灵感库即可继续上架赚积分。")
        ),
        el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          onClick: () => {
            closeModal();
            ctx.go("settings", { anchor: "settings-account" });
          },
        }, "前往登录账号")
      ));
      return;
    }

    if (stats.error === 0 && stats.cancelled === 0 && stats.done > 0) {
      summaryWrap.appendChild(el("div", { class: "col", style: { gap: "3px" } },
        el("strong", null, `🎉 批量分享完成！已成功上架 ${stats.done} 张灵感（${priceVal} 积分解锁）`),
        el("span", { class: "muted", style: { fontSize: "12px" } }, `每张灵感每被解锁 1 次，你将自动获得 +${cut} 积分创作者分成（80%）。`)
      ));
      return;
    }

    const parts = [`成功 ${stats.done} 项`];
    if (stats.error > 0) parts.push(`失败 ${stats.error} 项`);
    if (stats.cancelled > 0) parts.push(`已取消 ${stats.cancelled} 项`);
    summaryWrap.appendChild(el("div", { class: "col", style: { gap: "3px" } },
      el("strong", null, `批量分享结束：${parts.join(" · ")}`),
      el("span", { class: "muted", style: { fontSize: "12px" } }, "已成功的灵感已经上架到社区；你可以点击下方「重试未完成项」继续处理未完成条目。")
    ));
  };

  const runBatch = async (onlyRetry = false) => {
    const targets = onlyRetry
      ? queue.filter((q) => q.status === "error" || q.status === "cancelled")
      : queue.filter((q) => q.status !== "done");
    if (!targets.length) return;

    const price = Math.max(1, Math.min(20, Math.round(Number(priceInput.value) || 5)));
    updateCutHint(price);
    const extraTags = parseTagList(extraTagsIn.value);
    const fallbackNote = fallbackNotesIn.value.trim();

    running = true;
    stopRequested = false;
    authFailed = false;
    hasRun = true;
    setControlsDisabled(true);
    opts.onStart?.();

    targets.forEach((q) => {
      q.status = "queued";
      q.error = "";
    });
    summaryWrap.classList.add("hidden");
    progressWrap.classList.remove("hidden");

    const updateProgress = (completedInRun) => {
      const pct = Math.round((completedInRun / targets.length) * 100);
      progressTitle.textContent = stopRequested
        ? `正在停止剩余任务… (${completedInRun} / ${targets.length})`
        : `正在批量分享到社区… (${completedInRun} / ${targets.length})`;
      progressPct.textContent = `${pct}%`;
      progressFill.style.width = `${pct}%`;
    };

    updateProgress(0);
    renderQueue();
    renderFooter();

    let processed = 0;
    const reducedMotion = window.matchMedia && window.matchMedia("(prefers-reduced-motion: reduce)").matches;

    for (let i = 0; i < targets.length; i++) {
      const entry = targets[i];
      if (stopRequested) {
        entry.status = "cancelled";
        entry.error = "已手动停止";
        continue;
      }

      entry.status = "running";
      entry.error = "";
      renderQueue();
      if (entry._node?.scrollIntoView) {
        try {
          entry._node.scrollIntoView({ block: "nearest", behavior: reducedMotion ? "auto" : "smooth" });
        } catch {}
      }

      const it = entry.item;
      const promptTxt = String(it.prompt || it.promptZh || it.rawText || "").trim();
      const titleTxt = String(it.title || "").trim() || promptTxt.replace(/\s+/g, " ").slice(0, 24) || "未命名灵感";
      const mergedTags = mergeTags(it.tags, extraTags);
      const notesTxt = String(it.notes || "").trim() || fallbackNote;

      try {
        const refEncoded = await encodeLocalRefSpecs(it.refSpecs);
        const res = await api("POST", `/api/inspirations/${encodeURIComponent(it.id)}/publish`, {
          title: titleTxt,
          prompt: promptTxt,
          notes: notesTxt,
          tags: mergedTags,
          price,
          refEncoded,
        });
        entry.status = "done";
        entry.url = res.fullUrl || res.url || "";
        if (res.item) {
          entry.item = res.item;
        }
      } catch (err) {
        const msg = err?.message || "发布失败";
        entry.status = "error";
        entry.error = msg;
        if (/登录|login|401/i.test(msg)) {
          authFailed = true;
          for (let j = i + 1; j < targets.length; j++) {
            targets[j].status = "cancelled";
            targets[j].error = "需先登录手绘风账号";
          }
          processed = targets.length;
          updateProgress(processed);
          break;
        }
      }

      processed++;
      updateProgress(processed);
      renderQueue();
    }

    running = false;
    setControlsDisabled(false);
    progressWrap.classList.add("hidden");
    renderQueue();
    renderSummary();
    renderFooter();

    const succeededIds = queue.filter((q) => q.status === "done").map((q) => q.item.id);
    const failedIds = queue.filter((q) => q.status === "error" || q.status === "cancelled").map((q) => q.item.id);
    if (succeededIds.length > 0) {
      ctx.refreshTopbar?.();
    }
    opts.onFinished?.({ succeededIds, failedIds, total: queue.length });
  };

  const renderFooter = () => {
    clear(footerBox);
    if (running) {
      footerBox.appendChild(el("button", {
        type: "button",
        class: "btn btn-danger",
        onClick: () => {
          stopRequested = true;
          toast("将在当前这张完成后停止剩余分享");
        },
      }, "停止剩余任务"));
      return;
    }

    const stats = getStats();
    if (!hasRun) {
      footerBox.appendChild(el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"));
      footerBox.appendChild(el("button", {
        type: "button",
        class: "btn btn-primary",
        disabled: queue.length === 0,
        onClick: () => runBatch(false),
      }, `立即批量上架 (${queue.length} 项)`));
      return;
    }

    const retryCount = stats.error + stats.cancelled;
    if (retryCount > 0 && !authFailed) {
      footerBox.appendChild(el("button", {
        type: "button",
        class: "btn btn-primary",
        onClick: () => runBatch(true),
      }, `🔄 重试未完成项 (${retryCount})`));
    }
    if (stats.done > 0) {
      footerBox.appendChild(el("button", {
        type: "button",
        class: retryCount > 0 ? "btn" : "btn btn-primary",
        onClick: () => {
          closeModal();
          ctx.go("inspirations", { tab: "plaza" });
        },
      }, "去社区灵感广场看看"));
    }
    footerBox.appendChild(el("button", {
      type: "button",
      class: "btn",
      onClick: closeModal,
    }, "完成并关闭"));
  };

  renderQueue();
  renderFooter();

  const body = el("div", { class: "col insp-batch-modal-body", style: { gap: "12px" } },
    pricingBox,
    metaFieldsRow,
    progressWrap,
    summaryWrap,
    queueHeader,
    queueListEl
  );

  showModal(`批量分享到社区 (${initialList.length} 项)`, body, [footerBox], {
    className: "modal-batch-share",
    onClose: notifyCloseOnce,
  });
}

// ---------------------------------------------------------------------------
// Adaptive Quick-Modal (Work & Inspiration Detail) — #975
// Multi-stage preheating (LRU detail cache + hi-res image decode), frame-0
// preview paint, GPU multi-image carousel, zero-jump locked geometry & FLIP.
// ---------------------------------------------------------------------------

const DETAIL_CACHE_MAX = 24;
const DETAIL_CACHE_TTL_MS = 90 * 1000;
const HIRES_PRELOAD_MAX = 80;

const workDetailCache = new Map(); // id -> { data, ts }
const inspDetailCache = new Map(); // id -> { data, ts }
const workDetailInFlight = new Map(); // id -> Promise
const inspDetailInFlight = new Map(); // id -> Promise
const preloadedHiResMap = new Map(); // hiUrl -> Promise<boolean>

let activeQuickModal = null;
let quickModalUid = 0;

function clampNum(v, min, max) {
  return Math.min(max, Math.max(min, v));
}

function prefersReducedMotion() {
  return Boolean(window.matchMedia && window.matchMedia("(prefers-reduced-motion: reduce)").matches);
}

function lruGet(cache, key) {
  const k = String(key || "").trim();
  if (!k) return null;
  const hit = cache.get(k);
  if (!hit) return null;
  if (Date.now() - hit.ts > DETAIL_CACHE_TTL_MS) {
    cache.delete(k);
    return null;
  }
  cache.delete(k);
  cache.set(k, hit);
  return hit.data;
}

function lruSet(cache, key, data) {
  const k = String(key || "").trim();
  if (!k || !data) return;
  if (cache.has(k)) cache.delete(k);
  cache.set(k, { data, ts: Date.now() });
  while (cache.size > DETAIL_CACHE_MAX) {
    const oldest = cache.keys().next().value;
    if (oldest === undefined) break;
    cache.delete(oldest);
  }
}

function toHiResUrl(rawUrl, siteBase = "") {
  const abs = absSiteUrl(rawUrl, siteBase);
  if (!abs) return "";
  const thumb = remoteThumb(abs, 1200, siteBase);
  return thumb || abs;
}

function preloadHiResImage(rawUrl, siteBase = "") {
  const hiUrl = toHiResUrl(rawUrl, siteBase);
  if (!hiUrl) return Promise.resolve(false);
  const existing = preloadedHiResMap.get(hiUrl);
  if (existing) {
    preloadedHiResMap.delete(hiUrl);
    preloadedHiResMap.set(hiUrl, existing);
    return existing;
  }
  const p = new Promise((resolve) => {
    const img = new Image();
    img.decoding = "async";
    let settled = false;
    const done = (ok) => {
      if (settled) return;
      settled = true;
      if (!ok && preloadedHiResMap.get(hiUrl) === p) {
        preloadedHiResMap.delete(hiUrl);
      }
      resolve(ok);
    };
    img.onload = () => {
      if (typeof img.decode === "function") {
        img.decode().then(() => done(true), () => done(true));
      } else {
        done(true);
      }
    };
    img.onerror = () => done(false);
    img.src = hiUrl;
    if (img.complete && img.naturalWidth > 0) {
      if (typeof img.decode === "function") {
        img.decode().then(() => done(true), () => done(true));
      } else {
        done(true);
      }
    }
  });
  preloadedHiResMap.set(hiUrl, p);
  while (preloadedHiResMap.size > HIRES_PRELOAD_MAX) {
    const oldest = preloadedHiResMap.keys().next().value;
    if (oldest === undefined) break;
    preloadedHiResMap.delete(oldest);
  }
  return p;
}

function extractMediaUrls(record, siteBase, fallbackAbsUrl = "") {
  const out = [];
  const seen = new Set();
  const pushUrl = (raw) => {
    const abs = absSiteUrl(raw, siteBase);
    if (!abs || seen.has(abs)) return;
    seen.add(abs);
    out.push(abs);
  };
  if (record && typeof record === "object") {
    if (Array.isArray(record.images)) {
      for (const entry of record.images) {
        if (typeof entry === "string") {
          pushUrl(entry);
        } else if (entry && typeof entry === "object") {
          pushUrl(entry.url || entry.imageUrl || entry.image_url || entry.fullUrl || entry.src || entry.thumbUrl || "");
        }
      }
    }
    pushUrl(record.imageUrl || record.image_url || "");
    pushUrl(record.thumbUrl || record.thumb_url || "");
  }
  if (!out.length && fallbackAbsUrl) {
    pushUrl(fallbackAbsUrl);
  }
  return out;
}

function fetchWorkDetail(workId, { silent = false, force = false } = {}) {
  const id = String(workId || "").trim();
  if (!id) return Promise.reject(new Error("缺少作品 ID"));
  if (!force) {
    const cached = lruGet(workDetailCache, id);
    if (cached) return Promise.resolve(cached);
    const inflight = workDetailInFlight.get(id);
    if (inflight) return inflight;
  }
  const reqOpts = silent ? { skipAuthGate: true, silentAuth: true, isPrefetch: true } : undefined;
  const p = api("GET", `/api/site/works/${encodeURIComponent(id)}`, undefined, reqOpts)
    .then((res) => {
      lruSet(workDetailCache, id, res);
      return res;
    })
    .finally(() => {
      if (workDetailInFlight.get(id) === p) workDetailInFlight.delete(id);
    });
  workDetailInFlight.set(id, p);
  return p;
}

function fetchInspirationDetail(inspId, { silent = false, force = false } = {}) {
  const id = String(inspId || "").trim();
  if (!id) return Promise.reject(new Error("缺少灵感 ID"));
  if (!force) {
    const cached = lruGet(inspDetailCache, id);
    if (cached) return Promise.resolve(cached);
    const inflight = inspDetailInFlight.get(id);
    if (inflight) return inflight;
  }
  const reqOpts = silent ? { skipAuthGate: true, silentAuth: true, isPrefetch: true } : undefined;
  const p = api("GET", `/api/site/inspirations/${encodeURIComponent(id)}`, undefined, reqOpts)
    .then((res) => {
      lruSet(inspDetailCache, id, res);
      return res;
    })
    .finally(() => {
      if (inspDetailInFlight.get(id) === p) inspDetailInFlight.delete(id);
    });
  inspDetailInFlight.set(id, p);
  return p;
}

export function invalidateWorkDetail(workId) {
  const id = String(workId || "").trim();
  if (id) workDetailCache.delete(id);
}

export function invalidateInspirationDetail(inspId) {
  const id = String(inspId || "").trim();
  if (id) inspDetailCache.delete(id);
}

export function preheatWorkDetail(workId, { image = "", siteBase = "" } = {}) {
  const id = String(workId || "").trim();
  if (!id) return;
  if (image) {
    void preloadHiResImage(image, siteBase);
  }
  void fetchWorkDetail(id, { silent: true })
    .then((res) => {
      const w = res?.work || res;
      const base = res?.siteBase || siteBase || "https://handraw-style.com";
      const urls = extractMediaUrls(w, base, image ? absSiteUrl(image, base) : "");
      if (urls[0]) void preloadHiResImage(urls[0], base);
      if (urls[1]) void preloadHiResImage(urls[1], base);
    })
    .catch(() => {});
}

export function preheatInspirationDetail(inspId, { image = "", siteBase = "" } = {}) {
  const id = String(inspId || "").trim();
  if (!id) return;
  if (image) {
    void preloadHiResImage(image, siteBase);
  }
  void fetchInspirationDetail(id, { silent: true })
    .then((res) => {
      const item = res?.inspiration || res?.item || res;
      const base = res?.siteBase || siteBase || "https://handraw-style.com";
      const urls = extractMediaUrls(item, base, image ? absSiteUrl(image, base) : "");
      if (urls[0]) void preloadHiResImage(urls[0], base);
    })
    .catch(() => {});
}

function findOriginImg(originEl) {
  if (!originEl || !(originEl instanceof Element)) return null;
  if (originEl.tagName === "IMG") return originEl;
  return originEl.querySelector("img");
}

function getVisibleOriginRect(originEl, originImg) {
  const target = (originImg && originImg.isConnected) ? originImg : (originEl && originEl.isConnected ? originEl : null);
  if (!target) return null;
  const r = target.getBoundingClientRect();
  const vw = window.innerWidth || document.documentElement.clientWidth || 1280;
  const vh = window.innerHeight || document.documentElement.clientHeight || 800;
  if (r.width < 16 || r.height < 16) return null;
  if (r.bottom <= 0 || r.top >= vh || r.right <= 0 || r.left >= vw) return null;
  return r;
}

function resolveInitialAspectRatio(opts, originImg, originRect) {
  let ar = 0;
  if (originImg && originImg.naturalWidth > 0 && originImg.naturalHeight > 0) {
    ar = originImg.naturalWidth / originImg.naturalHeight;
  } else if (Number(opts.aspectRatio) > 0 && Number.isFinite(Number(opts.aspectRatio))) {
    ar = Number(opts.aspectRatio);
  } else if (originRect && originRect.width > 0 && originRect.height > 0) {
    ar = originRect.width / originRect.height;
  } else {
    ar = 0.75;
  }
  return clampNum(ar, 0.45, 2.2);
}

function computeQuickModalMetrics(safeAr, vw, vh) {
  const width = Math.max(320, Number(vw) || window.innerWidth || 1280);
  const height = Math.max(420, Number(vh) || window.innerHeight || 800);
  if (width <= 820) {
    const totalW = Math.min(Math.round(width * 0.94), 560);
    const modalH = clampNum(Math.round(height * 0.9), 460, 860);
    return { isStacked: true, modalH, sideW: totalW, mediaW: totalW, totalW };
  }
  const modalH = clampNum(Math.round(height * 0.9), 540, 960);
  const sideW = clampNum(Math.round(width * 0.28), 370, 420);
  const maxMediaW = Math.max(360, Math.round(width * 0.94) - sideW);
  const mediaW = clampNum(Math.round(modalH * safeAr), 360, maxMediaW);
  const totalW = mediaW + sideW;
  return { isStacked: false, modalH, sideW, mediaW, totalW };
}

function buildSideSkeleton() {
  return el("div", { class: "hqm-skeleton", "aria-busy": "true", "aria-label": "正在加载详情" },
    el("div", { class: "hqm-skel-pills" },
      el("span", { class: "hqm-skel-pill" }),
      el("span", { class: "hqm-skel-pill is-wide" }),
      el("span", { class: "hqm-skel-pill" })
    ),
    el("div", { class: "hqm-skel-card" },
      el("span", { class: "hqm-skel-line is-w60" }),
      el("span", { class: "hqm-skel-line" }),
      el("span", { class: "hqm-skel-line is-w85" }),
      el("span", { class: "hqm-skel-line is-w45" })
    ),
    el("div", { class: "hqm-skel-card" },
      el("span", { class: "hqm-skel-line is-w45" }),
      el("span", { class: "hqm-skel-line" }),
      el("span", { class: "hqm-skel-line is-w70" })
    )
  );
}

function createQuickModalShell(opts = {}) {
  if (activeQuickModal) {
    activeQuickModal.close({ immediate: true });
  }

  const originEl = opts.originEl instanceof Element ? opts.originEl : null;
  const originImg = findOriginImg(originEl);
  const originRect = getVisibleOriginRect(originEl, originImg);
  const safeAr = resolveInitialAspectRatio(opts, originImg, originRect);
  const initialSiteBase = opts.siteBase || "https://handraw-style.com";
  const initialAbsUrl = opts.image ? absSiteUrl(opts.image, initialSiteBase) : "";
  const initialPreviewUrl = String(
    opts.previewImgUrl
    || originImg?.currentSrc
    || originImg?.getAttribute("src")
    || (initialAbsUrl ? remoteThumb(initialAbsUrl, 480, initialSiteBase) : "")
    || ""
  );

  const uid = ++quickModalUid;
  const titleId = `hqm-title-${uid}`;
  const prevFocus = document.activeElement instanceof HTMLElement ? document.activeElement : null;

  const titleEl = el("h3", { class: "hqm-title", id: titleId }, opts.title || "详情");
  const titleRowExtra = el("span", { class: "hqm-title-extra" });
  const subEl = el("div", { class: "hqm-sub muted" }, opts.subtitle || "");
  if (!opts.subtitle) subEl.hidden = true;

  const headActions = el("div", { class: "hqm-head-actions" });
  const webLinkSlot = el("span", { class: "hqm-web-slot" });
  const closeBtn = el("button", {
    type: "button",
    class: "hqm-close-btn",
    "aria-label": "关闭窗口",
    title: "关闭 (Esc)",
  }, "✕");
  headActions.append(webLinkSlot, closeBtn);

  const sideHead = el("header", { class: "hqm-side-head" },
    el("div", { class: "hqm-head-copy" },
      el("div", { class: "hqm-title-row" }, titleEl, titleRowExtra),
      subEl
    ),
    headActions
  );
  const sideBody = el("div", { class: "hqm-side-body" });
  const sideFoot = el("footer", { class: "hqm-side-foot" });
  sideFoot.hidden = true;

  const sideCol = el("aside", { class: "hqm-side-col" }, sideHead, sideBody, sideFoot);

  // Left media stage with permanent GPU track + multi-image carousel controls
  const trackEl = el("div", { class: "hqm-track" });
  const prevBtn = el("button", {
    type: "button",
    class: "hqm-nav-btn hqm-nav-prev",
    "aria-label": "上一张图片",
    title: "上一张 (←)",
    hidden: true,
  }, "‹");
  const nextBtn = el("button", {
    type: "button",
    class: "hqm-nav-btn hqm-nav-next",
    "aria-label": "下一张图片",
    title: "下一张 (→)",
    hidden: true,
  }, "›");
  const counterEl = el("div", { class: "hqm-counter", hidden: true }, "1 / 1");
  const dotsEl = el("div", { class: "hqm-dots", role: "tablist", "aria-label": "切换图片", hidden: true });
  const stageEl = el("div", { class: "hqm-stage" }, trackEl, prevBtn, nextBtn, counterEl, dotsEl);
  const mediaCol = el("div", { class: "hqm-media-col" }, stageEl);

  const shell = el("div", {
    class: "hqm-shell",
    role: "dialog",
    "aria-modal": "true",
    "aria-labelledby": titleId,
    tabindex: "-1",
  }, mediaCol, sideCol);

  const backdrop = el("div", { class: "hqm-backdrop modal-backdrop", role: "presentation" }, shell);

  // Lock desktop/stacked geometry BEFORE first paint.
  const applyGeometry = () => {
    const m = computeQuickModalMetrics(safeAr, window.innerWidth, window.innerHeight);
    shell.classList.toggle("is-stacked", m.isStacked);
    shell.style.setProperty("--hqm-h", `${m.modalH}px`);
    shell.style.setProperty("--hqm-side-w", `${m.sideW}px`);
    shell.style.setProperty("--hqm-media-w", `${m.mediaW}px`);
    shell.style.width = `${m.totalW}px`;
    shell.style.height = `${m.modalH}px`;
  };
  applyGeometry();

  // Slide state — Slide 0 is mounted at 0ms and NEVER rebuilt on API hydration.
  const slides = [];
  let currentIndex = 0;
  let closed = false;
  let closing = false;
  let resizeRaf = 0;
  let cancelExitTransition = null;

  const hydrateSlideHiRes = (slide, rawUrl, siteBase) => {
    if (!slide || !rawUrl) return;
    const hiUrl = toHiResUrl(rawUrl, siteBase);
    if (!hiUrl || slide.hiResUrl === hiUrl) return;
    slide.hiResUrl = hiUrl;

    if (!slide.hasPreview && !slide.previewImg.getAttribute("src")) {
      const quickThumb = remoteThumb(absSiteUrl(rawUrl, siteBase), 480, siteBase) || hiUrl;
      slide.previewImg.src = quickThumb;
      slide.previewImg.hidden = false;
      slide.hasPreview = true;
      slide.emptyEl.hidden = true;
    }

    const hiImg = slide.hiResImg;
    hiImg.classList.remove("is-loaded");
    hiImg.hidden = false;
    slide.emptyEl.hidden = true;

    const myHiUrl = hiUrl;
    const reveal = () => {
      if (closed || slide.hiResUrl !== myHiUrl) return;
      if (typeof hiImg.decode === "function") {
        hiImg.decode().then(() => {
          if (!closed && slide.hiResUrl === myHiUrl) hiImg.classList.add("is-loaded");
        }, () => {
          if (!closed && slide.hiResUrl === myHiUrl) hiImg.classList.add("is-loaded");
        });
      } else {
        hiImg.classList.add("is-loaded");
      }
    };

    hiImg.onload = reveal;
    hiImg.onerror = () => {
      if (closed || slide.hiResUrl !== myHiUrl) return;
      // Keep crisp preview visible if present; otherwise let retry handler recover.
      if (!slide.hasPreview) {
        bindRemoteImgRetry(hiImg, { retries: 2, placeholderText: "图片暂未加载" });
      }
    };
    hiImg.src = myHiUrl;
    if (hiImg.complete && hiImg.naturalWidth > 0) {
      reveal();
    }
    void preloadHiResImage(rawUrl, siteBase);
  };

  const createSlide = (index, { previewUrl = "", rawUrl = "", siteBase = initialSiteBase, alt = "" } = {}) => {
    const emptyEl = el("div", { class: "hqm-slide-empty muted" }, "暂无预览图");
    const previewImg = el("img", {
      class: "hqm-img-preview",
      alt,
      decoding: "async",
      draggable: "false",
    });
    const hiResImg = el("img", {
      class: "hqm-img-hires",
      alt,
      decoding: "async",
      draggable: "false",
    });
    hiResImg.hidden = true;

    let hasPreview = false;
    if (previewUrl) {
      previewImg.src = previewUrl;
      hasPreview = true;
      emptyEl.hidden = true;
    } else {
      previewImg.hidden = true;
    }

    const slideEl = el("div", { class: "hqm-slide", dataset: { index: String(index) } },
      emptyEl,
      previewImg,
      hiResImg
    );
    const slide = {
      index,
      el: slideEl,
      emptyEl,
      previewImg,
      hiResImg,
      hasPreview,
      rawUrl: rawUrl || "",
      siteBase,
      hiResUrl: "",
    };
    slides.push(slide);
    trackEl.appendChild(slideEl);
    if (rawUrl) {
      hydrateSlideHiRes(slide, rawUrl, siteBase);
    }
    return slide;
  };

  // Mount Slide 0 immediately at 0ms.
  createSlide(0, {
    previewUrl: initialPreviewUrl,
    rawUrl: initialAbsUrl,
    siteBase: initialSiteBase,
    alt: opts.title || "",
  });

  const preheatNeighbors = (idx) => {
    const targets = [idx + 1, idx - 1, idx + 2];
    for (const t of targets) {
      if (t >= 0 && t < slides.length) {
        const s = slides[t];
        if (s.rawUrl) {
          hydrateSlideHiRes(s, s.rawUrl, s.siteBase);
        }
      }
    }
  };

  const syncCarouselUI = () => {
    const total = slides.length;
    const multi = total > 1;
    prevBtn.hidden = !multi;
    nextBtn.hidden = !multi;
    counterEl.hidden = !multi;
    dotsEl.hidden = !multi;
    if (!multi) {
      trackEl.style.transform = "translate3d(0, 0, 0)";
      return;
    }
    prevBtn.disabled = currentIndex <= 0;
    nextBtn.disabled = currentIndex >= total - 1;
    counterEl.textContent = `${currentIndex + 1} / ${total}`;
    trackEl.style.transform = `translate3d(${-currentIndex * 100}%, 0, 0)`;
    const dotNodes = dotsEl.children;
    for (let i = 0; i < dotNodes.length; i++) {
      const active = i === currentIndex;
      dotNodes[i].classList.toggle("is-active", active);
      dotNodes[i].setAttribute("aria-selected", active ? "true" : "false");
    }
    preheatNeighbors(currentIndex);
  };

  const goToSlide = (nextIdx) => {
    if (!slides.length) return;
    const clamped = clampNum(nextIdx, 0, slides.length - 1);
    currentIndex = clamped;
    trackEl.classList.remove("is-dragging");
    syncCarouselUI();
  };

  prevBtn.addEventListener("click", (e) => {
    e.stopPropagation();
    goToSlide(currentIndex - 1);
  });
  nextBtn.addEventListener("click", (e) => {
    e.stopPropagation();
    goToSlide(currentIndex + 1);
  });

  // Horizontal pointer swipe on stage
  let dragState = null;
  stageEl.addEventListener("pointerdown", (e) => {
    if (slides.length <= 1) return;
    if (e.pointerType === "mouse" && e.button !== 0) return;
    if (e.target && e.target.closest(".hqm-nav-btn, .hqm-dots, .hqm-dot")) return;
    dragState = {
      pointerId: e.pointerId,
      startX: e.clientX,
      startY: e.clientY,
      lastX: e.clientX,
      startTime: Date.now(),
      dragging: false,
      lockedOut: false,
    };
  });

  stageEl.addEventListener("pointermove", (e) => {
    if (!dragState || e.pointerId !== dragState.pointerId || dragState.lockedOut) return;
    const dx = e.clientX - dragState.startX;
    const dy = e.clientY - dragState.startY;
    if (!dragState.dragging) {
      if (Math.abs(dy) > 10 && Math.abs(dy) > Math.abs(dx)) {
        dragState.lockedOut = true;
        return;
      }
      if (Math.abs(dx) < 8) return;
      dragState.dragging = true;
      trackEl.classList.add("is-dragging");
      try { stageEl.setPointerCapture(e.pointerId); } catch {}
    }
    dragState.lastX = e.clientX;
    const atEdge = (currentIndex === 0 && dx > 0) || (currentIndex === slides.length - 1 && dx < 0);
    const effDx = atEdge ? dx * 0.28 : dx;
    trackEl.style.transform = `translate3d(calc(${-currentIndex * 100}% + ${effDx.toFixed(1)}px), 0, 0)`;
  });

  const finishDrag = (e) => {
    if (!dragState || e.pointerId !== dragState.pointerId) return;
    const st = dragState;
    dragState = null;
    if (!st.dragging) return;
    try { stageEl.releasePointerCapture(e.pointerId); } catch {}
    const dx = st.lastX - st.startX;
    const dt = Math.max(1, Date.now() - st.startTime);
    const threshold = dt < 240 ? 28 : 48;
    if (dx <= -threshold && currentIndex < slides.length - 1) {
      goToSlide(currentIndex + 1);
    } else if (dx >= threshold && currentIndex > 0) {
      goToSlide(currentIndex - 1);
    } else {
      goToSlide(currentIndex);
    }
  };
  stageEl.addEventListener("pointerup", finishDrag);
  stageEl.addEventListener("pointercancel", finishDrag);

  const setMediaList = (absUrls, siteBase, alt = "") => {
    if (closed) return;
    const list = Array.isArray(absUrls) ? absUrls.filter(Boolean) : [];
    if (!list.length) {
      if (!slides[0].hasPreview && !slides[0].hiResUrl) {
        slides[0].emptyEl.hidden = false;
      }
      return;
    }
    // Never rebuild Slide 0 DOM — only hydrate/upgrade its hi-res URL if needed.
    const s0 = slides[0];
    if (alt) {
      s0.previewImg.alt = alt;
      s0.hiResImg.alt = alt;
    }
    s0.rawUrl = list[0];
    s0.siteBase = siteBase;
    hydrateSlideHiRes(s0, list[0], siteBase);

    // Append slides 1..N-1 once (only if not yet appended).
    if (slides.length === 1 && list.length > 1) {
      for (let i = 1; i < list.length; i++) {
        const s = createSlide(i, {
          previewUrl: "",
          rawUrl: "",
          siteBase,
          alt: `${alt || "作品"} (${i + 1})`,
        });
        s.rawUrl = list[i];
        s.siteBase = siteBase;
      }
      clear(dotsEl);
      for (let i = 0; i < slides.length; i++) {
        const dot = el("button", {
          type: "button",
          class: "hqm-dot" + (i === currentIndex ? " is-active" : ""),
          role: "tab",
          "aria-selected": i === currentIndex ? "true" : "false",
          "aria-label": `第 ${i + 1} 张`,
          onClick: (ev) => {
            ev.stopPropagation();
            goToSlide(i);
          },
        });
        dotsEl.appendChild(dot);
      }
    }
    syncCarouselUI();
  };

  // Scroll lock + scrollbar-width compensation on document.body
  const prevBodyOverflow = document.body.style.overflow;
  const prevBodyPaddingRight = document.body.style.paddingRight;
  const sbWidth = Math.max(0, window.innerWidth - document.documentElement.clientWidth);
  const computedPr = parseFloat(getComputedStyle(document.body).paddingRight) || 0;
  document.body.style.overflow = "hidden";
  if (sbWidth > 0) {
    document.body.style.paddingRight = `${computedPr + sbWidth}px`;
  }

  const restoreBodyScroll = () => {
    document.body.style.overflow = prevBodyOverflow;
    document.body.style.paddingRight = prevBodyPaddingRight;
  };

  const onResize = () => {
    if (closed || closing) return;
    if (resizeRaf) return;
    resizeRaf = requestAnimationFrame(() => {
      resizeRaf = 0;
      if (!closed && !closing) applyGeometry();
    });
  };

  const onKeyDown = (e) => {
    if (closed || closing) return;
    // HP-007: IME guard
    if (e.isComposing || e.keyCode === 229) return;
    // Yield to any top-layer native <dialog open> above this overlay (e.g. login/confirm)
    if (document.querySelector("dialog[open]")) return;

    if (e.key === "Escape") {
      e.preventDefault();
      e.stopPropagation();
      close();
      return;
    }
    if ((e.key === "ArrowLeft" || e.key === "ArrowRight") && slides.length > 1) {
      const ae = document.activeElement;
      const tag = ae ? ae.tagName : "";
      if (tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT" || ae?.isContentEditable) {
        return;
      }
      e.preventDefault();
      goToSlide(currentIndex + (e.key === "ArrowRight" ? 1 : -1));
    }
  };

  const onNavChange = () => {
    close({ immediate: true });
  };

  const cleanupDOM = ({ restoreFocus = true } = {}) => {
    if (closed) return;
    closed = true;
    if (resizeRaf) {
      cancelAnimationFrame(resizeRaf);
      resizeRaf = 0;
    }
    window.removeEventListener("resize", onResize);
    window.removeEventListener("keydown", onKeyDown, true);
    window.removeEventListener("hashchange", onNavChange);
    window.removeEventListener("popstate", onNavChange);
    restoreBodyScroll();
    backdrop.remove();
    if (activeQuickModal === controller) {
      activeQuickModal = null;
    }
    if (restoreFocus && prevFocus && prevFocus.isConnected && typeof prevFocus.focus === "function") {
      try { prevFocus.focus({ preventScroll: true }); } catch {}
    }
  };

  const close = ({ immediate = false } = {}) => {
    if (closed) return;
    if (closing) {
      if (immediate) {
        if (cancelExitTransition) {
          cancelExitTransition();
          cancelExitTransition = null;
        }
        cleanupDOM({ restoreFocus: false });
      }
      return;
    }
    closing = true;
    window.removeEventListener("resize", onResize);
    window.removeEventListener("keydown", onKeyDown, true);
    window.removeEventListener("hashchange", onNavChange);
    window.removeEventListener("popstate", onNavChange);

    if (immediate || prefersReducedMotion()) {
      cleanupDOM({ restoreFocus: !immediate });
      return;
    }

    const exitOriginRect = getVisibleOriginRect(originEl, originImg);
    const curRect = shell.getBoundingClientRect();
    backdrop.classList.remove("is-open");
    backdrop.style.pointerEvents = "none";

    if (exitOriginRect && curRect.width > 0 && curRect.height > 0) {
      const dx = (exitOriginRect.left + exitOriginRect.width / 2) - (curRect.left + curRect.width / 2);
      const dy = (exitOriginRect.top + exitOriginRect.height / 2) - (curRect.top + curRect.height / 2);
      const sx = clampNum(exitOriginRect.width / curRect.width, 0.12, 1);
      const sy = clampNum(exitOriginRect.height / curRect.height, 0.12, 1);
      shell.style.transition = "transform 240ms cubic-bezier(0.4, 0, 0.2, 1), opacity 190ms ease 50ms, border-radius 240ms ease";
      shell.style.transform = `translate3d(${dx.toFixed(1)}px, ${dy.toFixed(1)}px, 0) scale(${sx.toFixed(4)}, ${sy.toFixed(4)})`;
      shell.style.opacity = "0";
      shell.style.borderRadius = "14px";
    } else {
      shell.style.transition = "transform 220ms cubic-bezier(0.4, 0, 0.2, 1), opacity 200ms ease";
      shell.style.transform = "translate3d(0, 12px, 0) scale(0.96)";
      shell.style.opacity = "0";
    }

    let finished = false;
    const onEnd = (ev) => {
      if (ev.target === shell && ev.propertyName === "transform") {
        finishExit();
      }
    };
    const safetyTimer = setTimeout(() => finishExit(), 320);
    const detachExit = () => {
      finished = true;
      clearTimeout(safetyTimer);
      shell.removeEventListener("transitionend", onEnd);
      cancelExitTransition = null;
    };
    const finishExit = () => {
      if (finished) return;
      detachExit();
      cleanupDOM({ restoreFocus: true });
    };
    cancelExitTransition = detachExit;
    shell.addEventListener("transitionend", onEnd);
  };

  closeBtn.addEventListener("click", () => close());
  backdrop.addEventListener("pointerdown", (e) => {
    if (e.target === backdrop) {
      backdrop._downOnSelf = true;
    } else {
      backdrop._downOnSelf = false;
    }
  });
  backdrop.addEventListener("click", (e) => {
    if (e.target === backdrop && backdrop._downOnSelf) {
      close();
    }
    backdrop._downOnSelf = false;
  });

  // Mount into DOM & execute FLIP enter animation
  document.body.appendChild(backdrop);
  const reduced = prefersReducedMotion();
  if (reduced) {
    backdrop.classList.add("is-open");
    shell.style.transform = "none";
    shell.style.opacity = "1";
  } else {
    const finalRect = shell.getBoundingClientRect();
    shell.style.transition = "none";
    if (originRect && finalRect.width > 0 && finalRect.height > 0) {
      const dx = (originRect.left + originRect.width / 2) - (finalRect.left + finalRect.width / 2);
      const dy = (originRect.top + originRect.height / 2) - (finalRect.top + finalRect.height / 2);
      const sx = clampNum(originRect.width / finalRect.width, 0.12, 1);
      const sy = clampNum(originRect.height / finalRect.height, 0.12, 1);
      shell.style.transform = `translate3d(${dx.toFixed(1)}px, ${dy.toFixed(1)}px, 0) scale(${sx.toFixed(4)}, ${sy.toFixed(4)})`;
      shell.style.opacity = "1";
      shell.style.borderRadius = "14px";
    } else {
      shell.style.transform = "translate3d(0, 18px, 0) scale(0.96)";
      shell.style.opacity = "0";
    }
    void shell.offsetWidth;
    requestAnimationFrame(() => {
      if (closed || closing) return;
      backdrop.classList.add("is-open");
      shell.style.transition = "transform 300ms cubic-bezier(0.22, 1, 0.36, 1), border-radius 300ms cubic-bezier(0.22, 1, 0.36, 1), opacity 220ms ease";
      shell.style.transform = "translate3d(0, 0, 0) scale(1, 1)";
      shell.style.opacity = "1";
      shell.style.borderRadius = "";
    });
  }

  window.addEventListener("resize", onResize, { passive: true });
  window.addEventListener("keydown", onKeyDown, true);
  window.addEventListener("hashchange", onNavChange);
  window.addEventListener("popstate", onNavChange);

  try { shell.focus({ preventScroll: true }); } catch {}

  const setHeader = ({ title, subtitle, webHref, badgeNode } = {}) => {
    if (closed) return;
    if (title !== undefined) titleEl.textContent = title || "详情";
    clear(titleRowExtra);
    if (badgeNode) titleRowExtra.appendChild(badgeNode);
    if (subtitle !== undefined) {
      subEl.textContent = subtitle || "";
      subEl.hidden = !subtitle;
    }
    if (webHref !== undefined) {
      clear(webLinkSlot);
      if (webHref) {
        webLinkSlot.appendChild(el("button", {
          type: "button",
          class: "btn btn-sm hqm-web-btn",
          onClick: () => openURL(webHref),
        }, "网页 ↗"));
      }
    }
  };

  const setFooter = (nodes) => {
    if (closed) return;
    clear(sideFoot);
    const list = (Array.isArray(nodes) ? nodes : [nodes]).filter(Boolean);
    if (!list.length) {
      sideFoot.hidden = true;
      return;
    }
    sideFoot.hidden = false;
    list.forEach((n) => sideFoot.appendChild(n));
  };

  const controller = {
    isClosed: () => closed || closing,
    getSlideCount: () => slides.length,
    close,
    sideBody,
    sideFoot,
    setHeader,
    setFooter,
    setMediaList,
  };
  activeQuickModal = controller;
  return controller;
}

export function closeQuickRemixModal(opts = {}) {
  if (activeQuickModal) {
    activeQuickModal.close(opts);
  }
}

export async function openWorkRemixModal(workId, ctx, opts = {}) {
  const id = String(workId || "").trim();
  if (!id) return;

  const initialSiteBase = opts.siteBase || "https://handraw-style.com";
  const initialWebHref = opts.href || `${initialSiteBase.replace(/\/+$/, "")}/t/work-${encodeURIComponent(id)}`;
  const modal = createQuickModalShell({
    originEl: opts.originEl,
    previewImgUrl: opts.previewImgUrl,
    aspectRatio: opts.aspectRatio,
    image: opts.image || "",
    siteBase: initialSiteBase,
    title: opts.title || "作品详情与做同款",
    subtitle: opts.author ? `作者：${opts.author}` : "",
  });
  modal.setHeader({
    title: opts.title || "作品详情与做同款",
    subtitle: opts.author ? `作者：${opts.author}` : "",
    webHref: initialWebHref,
  });

  const navigateAway = (view, params) => {
    modal.close({ immediate: true });
    ctx.go(view, params);
  };

  const renderWorkDetail = (d, { preserveScroll = false } = {}) => {
    if (modal.isClosed()) return;
    const prevScroll = preserveScroll ? modal.sideBody.scrollTop : 0;
    const w = d.work || d;
    const siteBase = d.siteBase || opts.siteBase || "https://handraw-style.com";
    const fallbackAbs = opts.image ? absSiteUrl(opts.image, siteBase) : "";
    const mediaUrls = extractMediaUrls(w, siteBase, fallbackAbs);
    const imgUrl = mediaUrls[0] || fallbackAbs;
    const title = w.title || opts.title || "社区作品";
    const author = w.authorName || w.author || w.username || opts.author || "";
    const price = Math.max(1, Number(w.price ?? w.unlockCost ?? 2));
    const locked = Boolean(w.recipeLocked === true || w.unlocked === false);
    const promptTxt = w.prompt || w.originalRequest || w.original_request || w.subject || w.promptZh || w.prompt_zh || "";
    const stylesArr = Array.isArray(w.styles) ? w.styles : [];
    const styleId = stylesArr[0] || w.styleId || w.style_id || w.style || "";
    const style2Id = stylesArr[1] || w.style2Id || w.style2_id || w.style2 || "";
    const layoutId = w.layoutId || w.layout_id || w.layout || "";
    const colorId = w.color || (Array.isArray(w.colors) ? w.colors[0] : "") || "";
    const toneId = w.tone || (Array.isArray(w.tones) ? w.tones[0] : "") || "";
    const ratio = w.ratio || "3:4";
    const mode = w.mode || "graphic-text";
    const forkCount = Number(w.forkCount ?? w.fork_count ?? w.forks ?? 0);
    const unlockCount = Number(w.unlockCount ?? w.unlock_count ?? 0);
    const recipe = {
      styleIds: [styleId, style2Id].filter(Boolean),
      layoutId,
      colors: colorId ? [colorId] : [],
      tones: toneId ? [toneId] : [],
      ratio,
      mode,
    };
    const webHref = opts.href || `${siteBase.replace(/\/+$/, "")}/t/work-${encodeURIComponent(id)}`;

    modal.setHeader({
      title,
      subtitle: author ? `作者：${author}` : "",
      webHref,
    });
    if (!preserveScroll || mediaUrls.length > modal.getSlideCount()) {
      modal.setMediaList(mediaUrls, siteBase, title);
    }

    const pills = [
      !locked && styleId ? el("span", { class: "badge badge-accent" }, `画风 ${styleId}`) : null,
      !locked && style2Id ? el("span", { class: "badge badge-accent" }, `融合 ${style2Id}`) : null,
      !locked && layoutId ? el("span", { class: "badge" }, `图型 ${layoutId}`) : null,
      !locked && colorId ? el("span", { class: "badge" }, `色系 ${colorId}`) : null,
      !locked && toneId ? el("span", { class: "badge" }, `影调 ${toneId}`) : null,
      ratio ? el("span", { class: "badge" }, ratio) : null,
      locked
        ? el("span", { class: "badge badge-accent" }, `🔒 ${price} 积分解锁配方`)
        : el("span", { class: "badge badge-ok" }, `🔓 已解锁 (${price} 积分)`),
      unlockCount > 0 ? el("span", { class: "badge" }, `${unlockCount} 人已解锁`) : null,
      forkCount > 0 ? el("span", { class: "badge badge-ok" }, `✨ ${forkCount} 人做过同款`) : null,
    ].filter(Boolean);

    clear(modal.sideBody);
    const contentCol = el("div", { class: "hqm-content col" });
    if (pills.length) {
      contentCol.appendChild(el("div", { class: "row", style: { flexWrap: "wrap", gap: "6px" } }, ...pills));
    }
    if (w.notes) {
      contentCol.appendChild(el("p", { class: "muted hqm-notes" }, `作者说明：${w.notes}`));
    }

    if (locked) {
      const unlockHookArea = el("div", { class: "col", style: { gap: "8px" } });
      const cut = Math.max(1, Math.floor((price * 80) / 100));
      const unlockBtn = el("button", {
        type: "button",
        class: "btn btn-primary hqm-foot-primary",
        onClick: async () => {
          unlockBtn.disabled = true;
          unlockBtn.textContent = "正在解锁作品配方…";
          try {
            const uRes = await api("POST", `/api/site/works/${encodeURIComponent(id)}/unlock`, {});
            ctx.refreshTopbar?.();
            toast(`解锁成功！已消耗 ${price} 积分`);
            const refreshed = uRes.work
              ? { ...d, work: uRes.work }
              : await fetchWorkDetail(id, { force: true });
            lruSet(workDetailCache, id, refreshed);
            renderWorkDetail(refreshed, { preserveScroll: true });
            opts.onUnlocked?.(refreshed);
          } catch (err) {
            unlockBtn.disabled = false;
            unlockBtn.textContent = `🔓 消耗 ${price} 积分解锁配方与提示词并做同款`;
            const msg = err?.message || "解锁失败";
            clear(unlockHookArea);
            if (/积分不足|insufficient/i.test(msg)) {
              unlockHookArea.appendChild(el("div", { class: "insp-hook-banner col" },
                el("strong", null, "当前积分不足以解锁该作品配方"),
                el("span", { class: "muted" }, "去「作品中心」或「灵感库」分享你的创作与私藏提示词，每次被解锁自动赚取 80% 积分分成！"),
                el("button", {
                  type: "button",
                  class: "btn btn-sm btn-primary",
                  onClick: () => navigateAway("inspirations", { tab: "vault" }),
                }, "💡 去灵感库分享赚积分 →")
              ));
              try { unlockHookArea.scrollIntoView({ block: "nearest" }); } catch {}
            } else if (/登录|login|401/i.test(msg)) {
              unlockHookArea.appendChild(el("div", { class: "insp-hook-banner col" },
                el("strong", null, "请先登录手绘风账号"),
                el("button", {
                  type: "button",
                  class: "btn btn-sm btn-primary",
                  onClick: () => navigateAway("settings", { anchor: "settings-account" }),
                }, "去登录账号")
              ));
              try { unlockHookArea.scrollIntoView({ block: "nearest" }); } catch {}
            } else {
              toast(msg);
            }
          }
        },
      }, `🔓 消耗 ${price} 积分解锁配方与提示词并做同款`);

      contentCol.appendChild(el("div", { class: "insp-locked-box col" },
        el("div", { class: "row", style: { justifyContent: "space-between", gap: "8px" } },
          el("strong", null, "🔒 作品配方（画风/图型/参数）与原始提示词已锁定"),
          el("span", { class: "badge badge-accent" }, `${price} 积分`)
        ),
        el("div", { class: "insp-locked-preview" }, "解锁后可查看完整画风编号、图型、配色影调、原始创作提示词，并一键套用做同款…"),
        el("span", { class: "muted", style: { fontSize: "11.5px" } }, `作者将获得 80% 积分分成（+${cut} 积分）；积分仅用于解锁配方、提示词、付费画风与收费贴，不可兑换生图额度。`),
        unlockHookArea
      ));

      modal.sideBody.appendChild(contentCol);
      modal.setFooter([unlockBtn]);
    } else {
      const saveBtn = el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: async () => {
          saveBtn.disabled = true;
          try {
            await api("POST", "/api/inspirations", {
              title,
              imageUrl: imgUrl,
              prompt: promptTxt || title,
              source: "community",
              sourceUrl: webHref,
              sourceAuthor: author,
              workId: id,
              recipe,
              suggestedStyle: styleId,
              syncCollection: true,
            });
            saveBtn.textContent = "★ 已收进灵感库";
            inkFeedback("已收藏进灵感库", { anchor: saveBtn, icon: "heart", tone: "seal" });
          } catch (e) {
            saveBtn.disabled = false;
            toast(e?.message || "收藏失败");
          }
        },
      }, "★ 收进灵感库");

      if (promptTxt) {
        contentCol.appendChild(el("div", { class: "insp-prompt-box" },
          el("div", { class: "row", style: { justifyContent: "space-between", marginBottom: "6px" } },
            el("strong", { style: { fontSize: "12.5px" } }, "🔓 作品原始提示词与配方"),
            el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: async () => toast((await copyText(promptTxt)) ? "提示词已复制" : "复制失败"),
            }, "📋 复制提示词")
          ),
          el("div", { class: "insp-prompt-text" }, promptTxt)
        ));
      } else {
        contentCol.appendChild(el("p", { class: "muted" }, "该作品未附带公开原文，但你可以直接套用它的画风与图型配方做同款。"));
      }
      contentCol.appendChild(el("span", { class: "muted", style: { fontSize: "11.5px" } }, "做同款将为原作者带来 +2 积分激励"));
      modal.sideBody.appendChild(contentCol);

      const footPrimary = el("button", {
        type: "button",
        class: "btn btn-primary hqm-foot-primary",
        onClick: () => navigateAway("create", {
          directPrompt: false,
          forkOf: id,
          forkTitle: title,
          recipe,
          theme: promptTxt ? "" : title,
        }),
      }, "✨ 套用配方换主题做同款");

      const footSecRow = el("div", { class: "hqm-foot-row" });
      if (promptTxt) {
        footSecRow.appendChild(el("button", {
          type: "button",
          class: "btn btn-sm",
          style: { flex: "1" },
          onClick: () => navigateAway("create", {
            directPrompt: false,
            forkOf: id,
            forkTitle: title,
            recipe,
            theme: promptTxt,
          }),
        }, "📝 拿完整提示词微调"));
      }
      footSecRow.appendChild(saveBtn);

      modal.setFooter([footPrimary, footSecRow]);
    }

    if (preserveScroll) {
      modal.sideBody.scrollTop = prevScroll;
    }
  };

  const loadWork = async ({ force = false } = {}) => {
    const cached = !force ? lruGet(workDetailCache, id) : null;
    if (cached) {
      renderWorkDetail(cached);
      return;
    }
    clear(modal.sideBody);
    modal.sideBody.appendChild(buildSideSkeleton());
    modal.setFooter([]);
    try {
      const detail = await fetchWorkDetail(id, { force });
      if (modal.isClosed()) return;
      renderWorkDetail(detail);
    } catch (e) {
      if (modal.isClosed()) return;
      clear(modal.sideBody);
      const errActions = [
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => void loadWork({ force: true }),
        }, "重试"),
      ];
      if (initialWebHref) {
        errActions.push(el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          onClick: () => openURL(initialWebHref),
        }, "在网站打开 ↗"));
      }
      modal.sideBody.appendChild(el("div", { class: "hqm-error-card col" },
        el("p", { class: "muted", style: { margin: 0 } }, `暂时无法获取作品详情：${e?.message || "网络异常"}`),
        el("div", { class: "row", style: { gap: "8px", flexWrap: "wrap" } }, ...errActions)
      ));
    }
  };

  void loadWork();
}

export async function openInspirationRemixModal(inspId, ctx, opts = {}) {
  const id = String(inspId || "").trim();
  if (!id) return;

  const initialSiteBase = opts.siteBase || "https://handraw-style.com";
  const modal = createQuickModalShell({
    originEl: opts.originEl,
    previewImgUrl: opts.previewImgUrl,
    aspectRatio: opts.aspectRatio,
    image: opts.image || "",
    siteBase: initialSiteBase,
    title: opts.title || "社区灵感详情",
    subtitle: opts.author ? `分享者：${opts.author}` : "",
  });

  const navigateAway = (view, params) => {
    modal.close({ immediate: true });
    ctx.go(view, params);
  };

  // Persistent comment state across right-pane updates (e.g. unlock/hide) so comments never reload unnecessarily.
  let cachedComments = null;

  const renderDetail = (d, { preserveScroll = false } = {}) => {
    if (modal.isClosed()) return;
    const prevScroll = preserveScroll ? modal.sideBody.scrollTop : 0;
    const item = d.inspiration || d.item || d;
    const siteBase = d.siteBase || opts.siteBase || "https://handraw-style.com";
    const fallbackAbs = opts.image ? absSiteUrl(opts.image, siteBase) : "";
    const mediaUrls = extractMediaUrls(item, siteBase, fallbackAbs);
    const imgUrl = mediaUrls[0] || fallbackAbs;
    const title = item.title || opts.title || "社区灵感";
    const author = item.authorName || item.author || item.sourceAuthor || "匿名创作者";
    const price = Number(item.price || 0);
    const locked = Boolean(item.promptLocked);
    const promptTxt = item.prompt || "";
    const promptZh = item.promptZh || "";
    const slots = Array.isArray(item.slots) ? item.slots : [];
    const tags = Array.isArray(item.tags) ? item.tags : [];
    const suggestedStyle = item.suggestedStyle || item.recipe?.styleIds?.[0] || "";

    modal.setHeader({
      title,
      subtitle: `分享者：${author}`,
      badgeNode: item.isNsfw ? el("span", { class: "badge badge-nsfw" }, "18+") : null,
      webHref: "",
    });
    if (!preserveScroll || mediaUrls.length > modal.getSlideCount()) {
      modal.setMediaList(mediaUrls, siteBase, title);
    }

    let showZh = false;
    const slotValues = {};
    slots.forEach((s) => {
      if (s?.key) slotValues[s.key] = s.defaultValue || "";
    });

    const promptDisplay = el("div", { class: "insp-prompt-text" }, "");
    const updatePromptDisplay = () => {
      const base = (showZh && promptZh) ? promptZh : (promptTxt || promptZh);
      promptDisplay.textContent = resolveSlotPrompt(base, slots, slotValues);
    };

    const unlockHookArea = el("div", { class: "col", style: { gap: "8px" } });
    let promptSection = null;
    const footerNodes = [];

    if (locked) {
      const unlockBtn = el("button", {
        type: "button",
        class: "btn btn-primary hqm-foot-primary",
        onClick: async () => {
          unlockBtn.disabled = true;
          unlockBtn.textContent = "正在解锁…";
          try {
            const uRes = await api("POST", `/api/site/inspirations/${encodeURIComponent(id)}/unlock`, {});
            ctx.refreshTopbar?.();
            toast(`已消耗 ${price} 积分解锁完整提示词！`);
            const refreshed = uRes.inspiration
              ? { ...d, inspiration: uRes.inspiration }
              : await fetchInspirationDetail(id, { force: true });
            lruSet(inspDetailCache, id, refreshed);
            renderDetail(refreshed, { preserveScroll: true });
            opts.onUnlocked?.(refreshed);
          } catch (err) {
            unlockBtn.disabled = false;
            unlockBtn.textContent = `🔓 消耗 ${price} 积分解锁完整提示词并做同款`;
            const msg = err?.message || "解锁失败";
            clear(unlockHookArea);
            if (/积分不足|insufficient/i.test(msg)) {
              unlockHookArea.appendChild(el("div", { class: "insp-hook-banner col" },
                el("strong", null, "当前积分不足以解锁该提示词"),
                el("span", { class: "muted" }, "去「灵感库」分享你的私藏好图与提示词（设置 1~20 积分解锁），每次被解锁自动赚取 80% 积分分成！"),
                el("button", {
                  type: "button",
                  class: "btn btn-sm btn-primary",
                  onClick: () => navigateAway("inspirations", { tab: "vault" }),
                }, "💡 去灵感库分享 1 张图赚积分 →")
              ));
              try { unlockHookArea.scrollIntoView({ block: "nearest" }); } catch {}
            } else if (/登录|login|401/i.test(msg)) {
              unlockHookArea.appendChild(el("div", { class: "insp-hook-banner col" },
                el("strong", null, "请先登录手绘风账号"),
                el("button", {
                  type: "button",
                  class: "btn btn-sm btn-primary",
                  onClick: () => navigateAway("settings", { anchor: "settings-account" }),
                }, "去登录账号")
              ));
              try { unlockHookArea.scrollIntoView({ block: "nearest" }); } catch {}
            } else {
              toast(msg);
            }
          }
        },
      }, `🔓 消耗 ${price} 积分解锁完整提示词并做同款`);

      const refSummary = item.refSummary && typeof item.refSummary === "object" ? item.refSummary : { total: 0 };
      const refTotal = Number(refSummary.total || 0);
      const refLabels = Array.isArray(refSummary.labels) ? refSummary.labels : [];
      promptSection = el("div", { class: "insp-locked-box col" },
        el("div", { class: "row", style: { justifyContent: "space-between", gap: "8px" } },
          el("strong", null, `🔒 完整提示词${refTotal > 0 ? "、参考图" : ""}与可替换模板已锁定`),
          el("span", { class: "badge badge-accent" }, `${price} 积分`)
        ),
        refTotal > 0 ? el("div", { class: "muted", style: { fontSize: "12px", padding: "6px 8px", borderRadius: "8px", background: "var(--paper-soft, rgba(0,0,0,0.04))" } },
          `🖼 含 ${refTotal} 项配套参考图（${refLabels.join(" / ") || "参考图"}），解锁后可查看并一键还原做同款`
        ) : null,
        el("div", { class: "insp-locked-preview" }, item.promptPreview || "解锁后可查看完整双语提示词、替换变量槽位并一键做同款…"),
        el("span", { class: "muted", style: { fontSize: "11.5px" } }, "注：积分仅用于解锁社区提示词、付费画风与收费贴，不可兑换生图额度；作者将获得 80% 积分分成。"),
        unlockHookArea
      );

      footerNodes.push(unlockBtn);
    } else {
      updatePromptDisplay();
      const langToggle = promptZh && promptTxt && promptZh !== promptTxt
        ? el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => {
              showZh = !showZh;
              langToggle.textContent = showZh ? "切换原版" : "看中文理解版";
              updatePromptDisplay();
            },
          }, "看中文理解版")
        : null;

      const slotsBox = slots.length
        ? el("div", { class: "insp-slots-box col" },
            el("span", { class: "muted", style: { fontSize: "12px" } }, "✨ 快速换词做同款（改完即生效）："),
            el("div", { class: "insp-slots-grid" },
              ...slots.map((s) => {
                const inp = el("input", {
                  class: "input",
                  value: slotValues[s.key] || "",
                  placeholder: s.defaultValue || s.label,
                });
                inp.addEventListener("input", () => {
                  slotValues[s.key] = inp.value;
                  updatePromptDisplay();
                });
                return el("label", { class: "insp-slot-field" },
                  el("span", { class: "muted" }, s.label || s.key),
                  inp
                );
              })
            )
          )
        : null;

      const saveBtn = el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: async () => {
          saveBtn.disabled = true;
          try {
            await api("POST", "/api/inspirations", {
              title,
              imageUrl: imgUrl,
              prompt: promptTxt || promptZh,
              promptZh,
              slots,
              tags,
              notes: item.notes || "",
              source: "community",
              sourceAuthor: author,
              recipe: item.recipe || {},
              refSpecs: Array.isArray(item.refSpecs) ? item.refSpecs : [],
              suggestedStyle,
            });
            saveBtn.textContent = "★ 已收进灵感库";
            inkFeedback("已保存到灵感库", { anchor: saveBtn, icon: "heart", tone: "seal" });
          } catch (e) {
            saveBtn.disabled = false;
            toast(e?.message || "保存失败");
          }
        },
      }, "★ 收进我的灵感库");

      const unlockedRefSpecs = Array.isArray(item.refSpecs) ? item.refSpecs : [];
      const refSpecsSection = unlockedRefSpecs.length
        ? el("div", { class: "col", style: { gap: "6px", padding: "10px 12px", borderRadius: "10px", border: "1px solid var(--line)", background: "var(--bg-elevated, var(--paper))" } },
            el("strong", { style: { fontSize: "12.5px" } }, `🖼 配套参考图（共 ${unlockedRefSpecs.length} 项 · 点下方「做同款」自动还原）`),
            el("div", { style: { display: "grid", gridTemplateColumns: "repeat(auto-fill, minmax(110px, 1fr))", gap: "8px" } },
              ...unlockedRefSpecs.map((rf, i) => {
                const idx = Number(rf?.index || (i + 1));
                if (rf?.source === "gallery") {
                  return el("div", { style: { padding: "8px", borderRadius: "8px", border: "1px solid var(--line)", background: "var(--paper)", display: "flex", flexDirection: "column", gap: "3px" } },
                    el("span", { style: { fontSize: "11px", color: "var(--accent)", fontWeight: "600" } }, `图 ${idx} · ${galleryLabelOf(rf.galleryId)}`),
                    el("span", { style: { fontSize: "12px", wordBreak: "break-word" } }, rf.label || rf.itemId || ""),
                    el("span", { class: "muted mono", style: { fontSize: "10.5px" } }, `${rf.itemId || ""}${rf.variant ? ` · ${rf.variant}` : ""}`)
                  );
                }
                const refAbsUrl = absSiteUrl(rf?.url || "", siteBase);
                return el("div", { style: { borderRadius: "8px", overflow: "hidden", border: "1px solid var(--line)", background: "var(--paper)", display: "flex", flexDirection: "column" } },
                  refAbsUrl ? bindRemoteImgRetry(el("img", { src: remoteThumb(refAbsUrl, 240), alt: rf?.label || `参考图 ${idx}`, style: { width: "100%", aspectRatio: "1/1", objectFit: "cover", display: "block" }, loading: "lazy" })) : null,
                  el("div", { style: { padding: "5px 7px", fontSize: "11.5px", whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis" } }, `图 ${idx} · ${rf?.label || "参考垫图"}`)
                );
              })
            )
          )
        : null;

      const remixGoBtn = el("button", {
        type: "button",
        class: "btn btn-primary hqm-foot-primary",
        onClick: async () => {
          const finalPrompt = promptDisplay.textContent;
          const hasSkill = Boolean(suggestedStyle || item.recipe?.styleIds?.length || item.recipe?.layoutId);
          let remixRefs = [];
          let remixRefMeta = [];
          if (unlockedRefSpecs.length) {
            remixGoBtn.disabled = true;
            remixGoBtn.textContent = "正在准备参考图…";
            try {
              const mat = await api("POST", "/api/inspirations/materialize-refs", { refSpecs: unlockedRefSpecs });
              remixRefs = mat?.paths || [];
              remixRefMeta = mat?.refs || [];
              if (Array.isArray(mat?.warnings) && mat.warnings.length) {
                toast(mat.warnings.join("；"));
              }
            } catch (err) {
              toast(err?.message || "部分参考图准备失败，仍将带入提示词");
            } finally {
              remixGoBtn.disabled = false;
              remixGoBtn.textContent = "✨ 一键带入生图工作台做同款";
            }
          }
          navigateAway("create", {
            directPrompt: !hasSkill,
            forkOf: hasSkill ? (item.workId || "") : "",
            forkTitle: title,
            style: hasSkill ? (suggestedStyle || "") : "",
            recipe: hasSkill ? (item.recipe || (suggestedStyle ? { styleIds: [suggestedStyle] } : {})) : undefined,
            theme: finalPrompt,
            ...(remixRefs.length ? { refs: remixRefs, refMeta: remixRefMeta } : {}),
          });
        },
      }, "✨ 一键带入生图工作台做同款");

      promptSection = el("div", { class: "col", style: { gap: "10px" } },
        el("div", { class: "insp-prompt-box" },
          el("div", { class: "row", style: { justifyContent: "space-between", marginBottom: "6px", gap: "6px" } },
            el("strong", { style: { fontSize: "12.5px" } }, price > 0 ? "🔓 已解锁完整提示词" : "完整提示词"),
            el("div", { class: "row", style: { gap: "6px" } },
              langToggle,
              el("button", {
                type: "button",
                class: "btn btn-sm",
                onClick: async () => toast((await copyText(promptDisplay.textContent)) ? "提示词已复制" : "复制失败"),
              }, "📋 复制")
            )
          ),
          promptDisplay
        ),
        refSpecsSection,
        slotsBox
      );

      footerNodes.push(remixGoBtn);
      footerNodes._saveBtn = saveBtn;
    }

    // Comments block (commenting auto-syncs the inspiration into forum 'prompts' board #83 / web#502)
    const commentCountSpan = el("span", { class: "muted", style: { fontSize: "12px" } }, "");
    const forumLinkWrap = el("span", null);
    const commentListEl = el("div", { class: "insp-comment-list" }, el("span", { class: "muted", style: { fontSize: "12px" } }, "正在加载评论…"));
    const commentIn = el("textarea", {
      class: "input",
      rows: 2,
      maxlength: 3000,
      placeholder: "写下心得或提问（评论后该灵感将自动进入论坛「贴图与提示词」板块）",
      style: { flex: "1" },
    });

    const renderForumLink = (tid) => {
      clear(forumLinkWrap);
      if (tid) {
        const fUrl = `${siteBase.replace(/\/+$/, "")}/forum/?view=topic&id=${encodeURIComponent(tid)}`;
        forumLinkWrap.appendChild(el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => openURL(fUrl),
        }, "前往论坛讨论 ↗"));
      } else {
        forumLinkWrap.appendChild(el("span", { class: "muted", style: { fontSize: "11.5px" } }, "评论后自动进入论坛「贴图与提示词」板块"));
      }
    };
    renderForumLink(item.topicId || "");

    const drawComments = (items, total, tid) => {
      commentCountSpan.textContent = total > 0 ? `(${total})` : "";
      if (tid) renderForumLink(tid);
      clear(commentListEl);
      if (!items || !items.length) {
        commentListEl.appendChild(el("span", { class: "muted", style: { fontSize: "12px" } }, "暂无评论，抢沙发评论即可同步至论坛「贴图与提示词」板块～"));
        return;
      }
      items.forEach((c) => {
        commentListEl.appendChild(el("div", { class: "insp-comment-item" },
          el("div", { class: "row", style: { justifyContent: "space-between", fontSize: "11.5px", marginBottom: "3px" } },
            el("strong", null, c.name || c.user || "创作者"),
            el("span", { class: "muted" }, c.time || "刚刚")
          ),
          el("div", { style: { whiteSpace: "pre-wrap", wordBreak: "break-word" } }, c.text || "")
        ));
      });
    };

    const loadComments = async ({ force = false } = {}) => {
      if (!force && cachedComments) {
        drawComments(cachedComments.items, cachedComments.total, cachedComments.topicId || item.topicId || "");
        return;
      }
      try {
        const cRes = await api("GET", `/api/site/inspirations/${encodeURIComponent(id)}/comments?limit=30`);
        if (modal.isClosed()) return;
        cachedComments = {
          items: cRes.items || [],
          total: Number(cRes.total || 0),
          topicId: cRes.topicId || item.topicId || "",
        };
        if (cachedComments.topicId && !item.topicId) {
          item.topicId = cachedComments.topicId;
          lruSet(inspDetailCache, id, d);
        }
        drawComments(cachedComments.items, cachedComments.total, cachedComments.topicId);
      } catch {
        if (modal.isClosed()) return;
        clear(commentListEl);
        commentListEl.appendChild(el("span", { class: "muted", style: { fontSize: "12px" } }, "暂无法加载评论"));
      }
    };
    void loadComments();

    const submitComment = async () => {
      const txt = commentIn.value.trim();
      if (!txt) return toast("请输入评论内容");
      commentSubmitBtn.disabled = true;
      commentSubmitBtn.textContent = "发送中…";
      try {
        const postRes = await api("POST", `/api/site/inspirations/${encodeURIComponent(id)}/comments`, { text: txt });
        commentIn.value = "";
        if (postRes.topicId) {
          item.topicId = postRes.topicId;
        }
        if (typeof item.commentCount === "number") {
          item.commentCount += 1;
        }
        lruSet(inspDetailCache, id, d);
        inkFeedback("已发布评论", { anchor: commentSubmitBtn, tone: "seal" });
        await loadComments({ force: true });
      } catch (err) {
        const msg = err?.message || "发送失败";
        if (/登录|login|401/i.test(msg)) toast("请先在「设置 → 账号」登录手绘风账号后再评论");
        else toast(msg);
      } finally {
        commentSubmitBtn.disabled = false;
        commentSubmitBtn.textContent = "发表评论";
      }
    };

    const commentSubmitBtn = el("button", {
      type: "button",
      class: "btn btn-sm btn-primary",
      onClick: () => void submitComment(),
    }, "发表评论");

    commentIn.addEventListener("keydown", (e) => {
      // HP-007: IME guard
      if (e.isComposing || e.keyCode === 229) return;
      if ((e.ctrlKey || e.metaKey) && e.key === "Enter") {
        e.preventDefault();
        void submitComment();
      }
    });

    const commentsSection = el("div", { class: "insp-comments-box" },
      el("div", { class: "row", style: { justifyContent: "space-between", flexWrap: "wrap", gap: "6px" } },
        el("div", { class: "row", style: { gap: "6px" } }, el("strong", { style: { fontSize: "13px" } }, "💬 讨论与评论"), commentCountSpan),
        forumLinkWrap
      ),
      commentListEl,
      el("div", { class: "row", style: { gap: "8px", alignItems: "flex-end" } }, commentIn, commentSubmitBtn)
    );

    const isHidden = Boolean(item.hidden);
    const hiddenBanner = isHidden
      ? el("div", { class: "row hqm-hidden-banner" },
          el("span", { class: "muted", style: { fontSize: "12.5px" } }, "你已屏蔽此灵感，它不会出现在灵感广场中。"),
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: async (e) => {
              e.currentTarget.disabled = true;
              try {
                await api("POST", `/api/site/inspirations/${encodeURIComponent(id)}/unhide`, {});
                item.hidden = false;
                lruSet(inspDetailCache, id, d);
                pulseAnchor();
                renderDetail(d, { preserveScroll: true });
                opts.onHiddenChanged?.(id, false);
              } catch (err) {
                e.currentTarget.disabled = false;
                toast(err?.message || "取消屏蔽失败");
              }
            },
          }, "取消屏蔽")
        )
      : null;

    const metaBadges = [
      item.sourceChannel === "x" ? el("span", { class: "badge" }, "来自 X") : null,
      suggestedStyle ? el("span", { class: "badge badge-accent" }, `推荐画风 ${suggestedStyle}`) : null,
      price > 0
        ? el("span", { class: "badge badge-accent" }, `${price} 积分解锁 · ${item.unlockCount || 0} 人已解锁`)
        : el("span", { class: "badge badge-ok" }, `免费 · ${item.forkCount || 0} 人做同款`),
    ].filter(Boolean);

    clear(modal.sideBody);
    const contentCol = el("div", { class: "hqm-content col" });
    if (hiddenBanner) contentCol.appendChild(hiddenBanner);
    if (metaBadges.length) {
      contentCol.appendChild(el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } }, ...metaBadges));
    }
    if (tags.length) {
      contentCol.appendChild(el("div", { class: "row", style: { gap: "5px", flexWrap: "wrap" } },
        ...tags.map((t) => el("span", { class: "badge" }, `#${t}`))
      ));
    }
    if (item.notes) {
      contentCol.appendChild(el("p", { class: "muted hqm-notes" }, `作者心得：${item.notes}`));
    }
    if (!locked && /^https?:\/\//i.test(String(item.sourceUrl || "").trim())) {
      const cleanSrcUrl = String(item.sourceUrl).trim();
      contentCol.appendChild(el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } },
        el("span", { class: "muted", style: { fontSize: "12px" } }, "🔗 来源："),
        el("a", {
          href: cleanSrcUrl,
          target: "_blank",
          rel: "noopener noreferrer nofollow",
          referrerpolicy: "no-referrer",
          style: { fontSize: "12px", color: "var(--accent)", wordBreak: "break-all" },
          onClick: (e) => { e.preventDefault(); openURL(cleanSrcUrl); },
        }, cleanSrcUrl)
      ));
    }
    if (promptSection) contentCol.appendChild(promptSection);
    contentCol.appendChild(commentsSection);
    modal.sideBody.appendChild(contentCol);

    const hideActionBtn = el("button", {
      type: "button",
      class: "btn btn-sm",
      onClick: async () => {
        hideActionBtn.disabled = true;
        try {
          const nextHidden = !Boolean(item.hidden);
          await api("POST", `/api/site/inspirations/${encodeURIComponent(id)}/${nextHidden ? "hide" : "unhide"}`, {});
          item.hidden = nextHidden;
          lruSet(inspDetailCache, id, d);
          pulseAnchor(null, nextHidden ? "muted" : "ink");
          renderDetail(d, { preserveScroll: true });
          opts.onHiddenChanged?.(id, nextHidden);
        } catch (err) {
          hideActionBtn.disabled = false;
          toast(err?.message || "操作失败");
        }
      },
    }, isHidden ? "取消屏蔽" : "屏蔽此图");

    const footSecRow = el("div", { class: "hqm-foot-row" });
    if (footerNodes._saveBtn) footSecRow.appendChild(footerNodes._saveBtn);
    footSecRow.appendChild(hideActionBtn);

    modal.setFooter([...footerNodes, footSecRow]);

    if (preserveScroll) {
      modal.sideBody.scrollTop = prevScroll;
    }
  };

  const loadInsp = async ({ force = false } = {}) => {
    const cached = !force ? lruGet(inspDetailCache, id) : null;
    if (cached) {
      renderDetail(cached);
      return;
    }
    clear(modal.sideBody);
    modal.sideBody.appendChild(buildSideSkeleton());
    modal.setFooter([]);
    try {
      const detail = await fetchInspirationDetail(id, { force });
      if (modal.isClosed()) return;
      renderDetail(detail);
    } catch (e) {
      if (modal.isClosed()) return;
      clear(modal.sideBody);
      modal.sideBody.appendChild(el("div", { class: "hqm-error-card col" },
        el("p", { class: "muted", style: { margin: 0 } }, `加载失败：${e?.message || "网络异常"}`),
        el("div", { class: "row", style: { gap: "8px" } },
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => void loadInsp({ force: true }),
          }, "重试")
        )
      ));
    }
  };

  void loadInsp();
}
