import { api, bindLocalImgFallback, bindRemoteImgRetry, clear, closeModal, copyText, el, galleryImg, getCachedApi, inkFeedback, isAuthCanceledError, isLoggedIn, localImg, localRawImg, openAuthPromptModal, openURL, pulseAnchor, remoteThumb, setAuthState, showModal, toast, toWebp } from "../api.js";
import { categoryDefaultPrice, getAutoShareSnapshot } from "../autoshare.js";
import { formatYuanCents, notifyBalanceUpdated, openWallet, parseEconomy } from "../economy.js";

function renderInsufficientCreditsBanner({
  host,
  price,
  kindLabel,
  err,
  siteBase,
  onCashCover,
  onRetryUnlock,
  onEarnPoints,
  isClosed,
}) {
  clear(host);
  const data = err?.data && typeof err.data === "object" ? err.data : {};
  const extractPts = (raw) => (raw !== null && raw !== undefined && raw !== "" && Number.isFinite(Number(raw)) ? Math.trunc(Number(raw)) : null);
  const extractCash = (raw) => (raw !== null && raw !== undefined && raw !== "" && Number.isFinite(Number(raw)) ? Math.round(Number(raw)) : null);

  let points = extractPts(data.credits ?? data.balanceCredits);
  let cashBalanceCents = extractCash(data.cashBalanceCents);
  if (points === null || cashBalanceCents === null) {
    const cached = getCachedApi("/api/account/balance");
    if (cached) {
      const eco = parseEconomy(cached);
      if (points === null) points = eco.points;
      if (cashBalanceCents === null) cashBalanceCents = eco.cashBalanceCents;
    }
  }

  const paint = () => {
    if (isClosed?.() || !host.isConnected) return;
    clear(host);
    const shortfall = points !== null
      ? Math.max(0, price - points)
      : Math.max(1, Number(data.shortfallPoints || price));
    const shortfallCents = points !== null
      ? shortfall * 10
      : Number(data.shortfallCents || shortfall * 10);

    if (points !== null && shortfall === 0) {
      const unlockNowBtn = el("button", {
        type: "button",
        class: "btn btn-sm btn-primary",
        onClick: () => { void onRetryUnlock?.(); },
      }, `🔓 立即消耗 ${price} 积分解锁`);
      host.appendChild(el("div", { class: "insp-hook-banner col" },
        el("strong", null, `当前积分已充足（${points} 积分）`),
        el("span", { class: "muted" }, `解锁该${kindLabel}需 ${price} 积分，解锁后余 ${points - price} 积分。`),
        el("div", { class: "insp-hook-actions" }, unlockNowBtn)
      ));
      try { host.scrollIntoView({ block: "nearest" }); } catch {}
      return;
    }

    const canCashCover = cashBalanceCents !== null
      ? cashBalanceCents >= shortfallCents
      : Boolean(data.canCashCover);

    const summaryText = points !== null
      ? `当前 ${points} 积分，解锁该${kindLabel}需 ${price} 积分，还差 ${shortfall} 积分。`
      : `解锁该${kindLabel}需 ${price} 积分，当前积分不足。`;

    const rechargeBtn = el("button", {
      type: "button",
      class: canCashCover ? "btn btn-sm" : "btn btn-sm btn-primary",
      onClick: () => {
        openWallet("points", {
          stacked: true,
          siteBase,
          shortfallPoints: shortfall,
          targetPoints: price,
          hint: `解锁还差 ${shortfall} 积分，充值完成后将自动返回继续`,
          onPaid: () => {
            if (!isClosed?.()) void onRetryUnlock?.();
          },
        });
      },
    }, "💎 去充值积分");

    const cashCoverBtn = canCashCover
      ? el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          onClick: () => { void onCashCover?.(); },
        }, `💳 现金余额补足 ${formatYuanCents(shortfallCents)} 并解锁`)
      : null;

    const retryBtn = !canCashCover
      ? el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => { void onRetryUnlock?.(); },
        }, "🔄 我已充值，刷新并解锁")
      : null;

    const earnBtn = el("button", {
      type: "button",
      class: "btn btn-sm",
      onClick: () => onEarnPoints?.(),
    }, "💡 分享作品赚积分");

    host.appendChild(el("div", { class: "insp-hook-banner col" },
      el("strong", null, points !== null ? `积分不足（还差 ${shortfall} 积分）` : `当前积分不足以解锁该${kindLabel}`),
      el("span", { class: "muted" }, summaryText),
      canCashCover
        ? el("span", { class: "muted", style: { fontSize: "12px" } }, `当前现金余额 ${formatYuanCents(cashBalanceCents)}，可直接补足差额完成解锁。`)
        : null,
      el("div", { class: "insp-hook-actions" }, ...[cashCoverBtn, rechargeBtn, retryBtn, earnBtn].filter(Boolean))
    ));
    try { host.scrollIntoView({ block: "nearest" }); } catch {}
  };

  paint();
  void api("GET", "/api/account/balance?refresh=1", undefined, {
    skipAuthGate: true,
    silentAuth: true,
    noCache: true,
  }).then((balRes) => {
    if (isClosed?.()) return;
    const eco = parseEconomy(balRes);
    if (eco.points !== null) points = eco.points;
    if (eco.cashBalanceCents !== null) cashBalanceCents = eco.cashBalanceCents;
    paint();
  }).catch(() => {});
}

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

const QUICK_RECIPE_RESOURCE_PATHS = {
  styles: "/api/resources/styles",
  layouts: "/api/resources/layouts",
  colors: "/api/resources/colors",
  tones: "/api/resources/tones",
};

const QUICK_RECIPE_KIND_META = {
  style: { tileLabel: "画风", tipLabel: "画风", icon: "🎨", clickable: true },
  style2: { tileLabel: "融合", tipLabel: "融合画风", icon: "🎨", clickable: true },
  layout: { tileLabel: "图型", tipLabel: "图型", icon: "📐", clickable: true },
  color: { tileLabel: "色系", tipLabel: "色系", icon: "🌈", clickable: false },
  tone: { tileLabel: "影调", tipLabel: "影调", icon: "🎞", clickable: false },
};

let quickRecipeCatalog = null;
let quickRecipeCatalogInFlight = null;

function cleanRecipeCode(raw) {
  return String(raw ?? "").trim().replace(/^#+/, "").trim();
}

function normalizeRecipeEntry(raw) {
  if (raw == null) return null;
  if (typeof raw === "string" || typeof raw === "number") {
    const code = cleanRecipeCode(raw);
    if (!code) return null;
    return { code, inlineName: "", inlineImage: "", inlineHex: "" };
  }
  if (typeof raw === "object") {
    const code = cleanRecipeCode(
      raw.code
      ?? raw.id
      ?? raw.number
      ?? raw.styleId
      ?? raw.style_id
      ?? raw.layoutId
      ?? raw.layout_id
      ?? raw.nameZh
      ?? raw.name_zh
      ?? raw.name
      ?? ""
    );
    if (!code) return null;
    const inlineName = String(raw.nameZh ?? raw.name_zh ?? raw.name ?? "").trim();
    const inlineImage = String(raw.image ?? raw.imageUrl ?? raw.image_url ?? raw.thumbUrl ?? raw.remoteImageUrl ?? "").trim();
    const inlineHex = String(raw.hex ?? raw.color ?? "").trim();
    return { code, inlineName, inlineImage, inlineHex };
  }
  return null;
}

function buildQuickRecipeCatalogIndex({ styles = [], layouts = [], colors = [], tones = [], complete = false } = {}) {
  const idx = {
    styles: new Map(),
    layouts: new Map(),
    colors: new Map(),
    tones: new Map(),
    complete: Boolean(complete),
  };
  const putKey = (map, rawKey, val) => {
    const k = cleanRecipeCode(rawKey).toUpperCase();
    if (k && !map.has(k)) map.set(k, val);
  };
  for (const s of styles) {
    if (!s || typeof s !== "object") continue;
    putKey(idx.styles, s.number, s);
    putKey(idx.styles, s.id, s);
    putKey(idx.styles, s.communityCode, s);
  }
  for (const l of layouts) {
    if (!l || typeof l !== "object") continue;
    putKey(idx.layouts, l.id, l);
    putKey(idx.layouts, l.number, l);
    putKey(idx.layouts, l.communityCode, l);
  }
  for (const c of colors) {
    if (!c || typeof c !== "object") continue;
    putKey(idx.colors, c.id, c);
    putKey(idx.colors, c.name_zh, c);
    putKey(idx.colors, c.nameZh, c);
    putKey(idx.colors, c.name, c);
  }
  for (const t of tones) {
    if (!t || typeof t !== "object") continue;
    putKey(idx.tones, t.id, t);
    putKey(idx.tones, t.name_zh, t);
    putKey(idx.tones, t.nameZh, t);
    putKey(idx.tones, t.name, t);
  }
  return idx;
}

function getQuickRecipeCatalogSync() {
  if (quickRecipeCatalog?.complete) return quickRecipeCatalog;
  const stRes = getCachedApi(QUICK_RECIPE_RESOURCE_PATHS.styles);
  const layRes = getCachedApi(QUICK_RECIPE_RESOURCE_PATHS.layouts);
  const colRes = getCachedApi(QUICK_RECIPE_RESOURCE_PATHS.colors);
  const toneRes = getCachedApi(QUICK_RECIPE_RESOURCE_PATHS.tones);
  if (!stRes && !layRes && !colRes && !toneRes) {
    return quickRecipeCatalog;
  }
  const complete = Boolean(stRes && layRes && colRes && toneRes);
  const idx = buildQuickRecipeCatalogIndex({
    styles: Array.isArray(stRes?.items) ? stRes.items : [],
    layouts: Array.isArray(layRes?.items) ? layRes.items : [],
    colors: Array.isArray(colRes?.items) ? colRes.items : [],
    tones: Array.isArray(toneRes?.items) ? toneRes.items : [],
    complete,
  });
  if (complete || !quickRecipeCatalog) {
    quickRecipeCatalog = idx;
  }
  return idx;
}

function loadQuickRecipeCatalog() {
  const syncCat = getQuickRecipeCatalogSync();
  if (syncCat?.complete) return Promise.resolve(syncCat);
  if (quickRecipeCatalogInFlight) return quickRecipeCatalogInFlight;

  const silentOpts = { skipAuthGate: true, silentAuth: true, isPrefetch: true };
  const fetchOrCached = (path) => {
    const cached = getCachedApi(path);
    if (cached) return Promise.resolve(cached);
    return api("GET", path, undefined, silentOpts).catch(() => null);
  };

  quickRecipeCatalogInFlight = Promise.all([
    fetchOrCached(QUICK_RECIPE_RESOURCE_PATHS.styles),
    fetchOrCached(QUICK_RECIPE_RESOURCE_PATHS.layouts),
    fetchOrCached(QUICK_RECIPE_RESOURCE_PATHS.colors),
    fetchOrCached(QUICK_RECIPE_RESOURCE_PATHS.tones),
  ])
    .then(([stRes, layRes, colRes, toneRes]) => {
      const complete = Boolean(stRes && layRes && colRes && toneRes);
      const idx = buildQuickRecipeCatalogIndex({
        styles: Array.isArray(stRes?.items) ? stRes.items : [],
        layouts: Array.isArray(layRes?.items) ? layRes.items : [],
        colors: Array.isArray(colRes?.items) ? colRes.items : [],
        tones: Array.isArray(toneRes?.items) ? toneRes.items : [],
        complete,
      });
      if (complete || idx.styles.size || idx.layouts.size || idx.colors.size || idx.tones.size) {
        quickRecipeCatalog = idx;
      }
      return idx;
    })
    .finally(() => {
      quickRecipeCatalogInFlight = null;
    });
  return quickRecipeCatalogInFlight;
}

function findLinkedResource(linkedResources, code) {
  if (!linkedResources || typeof linkedResources !== "object" || !code) return null;
  if (linkedResources[code] && typeof linkedResources[code] === "object") return linkedResources[code];
  const upper = code.toUpperCase();
  if (linkedResources[upper] && typeof linkedResources[upper] === "object") return linkedResources[upper];
  const lower = code.toLowerCase();
  if (linkedResources[lower] && typeof linkedResources[lower] === "object") return linkedResources[lower];
  for (const [k, v] of Object.entries(linkedResources)) {
    if (v && typeof v === "object" && cleanRecipeCode(k).toUpperCase() === upper) {
      return v;
    }
  }
  return null;
}

function resolveParamThumbUrl(rawImage, siteBase) {
  const s = String(rawImage || "").trim();
  if (!s) return "";
  if (s.startsWith("data:")) return s;
  if (s.startsWith("/files/") || s.startsWith("/api/")) {
    return galleryImg(s, 180);
  }
  if (/^https?:\/\//i.test(s) || s.startsWith("/")) {
    const abs = absSiteUrl(s, siteBase);
    return remoteThumb(abs, 180, siteBase) || abs;
  }
  return galleryImg(s, 180);
}

function resolveRecipeParamMeta(kind, entry, linkedResources, catalog, siteBase) {
  const meta = QUICK_RECIPE_KIND_META[kind] || QUICK_RECIPE_KIND_META.style;
  const code = entry.code;
  const upper = code.toUpperCase();
  const linked = findLinkedResource(linkedResources, code);
  let cat = null;
  let name = "";
  let imgUrl = "";
  let hex = "";

  if (kind === "style" || kind === "style2") {
    cat = catalog?.styles?.get(upper) || null;
    const zhRef = /[\u4e00-\u9fff]/.test(cat?.reference || "") ? cat.reference : "";
    name = String(
      linked?.name
      || entry.inlineName
      || cat?.nameZh
      || cat?.name_zh
      || zhRef
      || cat?.generation_name
      || cat?.generationName
      || cat?.name
      || code
    ).trim();
    imgUrl = linked?.image
      ? resolveParamThumbUrl(linked.image, siteBase)
      : (entry.inlineImage
        ? resolveParamThumbUrl(entry.inlineImage, siteBase)
        : (cat?.image
          ? galleryImg(cat.image, 180)
          : (cat?.remoteImageUrl ? resolveParamThumbUrl(cat.remoteImageUrl, siteBase) : "")));
  } else if (kind === "layout") {
    cat = catalog?.layouts?.get(upper) || null;
    name = String(
      linked?.name
      || entry.inlineName
      || cat?.name
      || cat?.nameZh
      || cat?.name_zh
      || cat?.name_en
      || cat?.nameEn
      || code
    ).trim();
    imgUrl = linked?.image
      ? resolveParamThumbUrl(linked.image, siteBase)
      : (entry.inlineImage
        ? resolveParamThumbUrl(entry.inlineImage, siteBase)
        : (cat?.image
          ? galleryImg(cat.image, 180)
          : (cat?.remoteImageUrl ? resolveParamThumbUrl(cat.remoteImageUrl, siteBase) : "")));
  } else if (kind === "color") {
    cat = catalog?.colors?.get(upper) || null;
    name = String(
      linked?.name
      || entry.inlineName
      || cat?.name_zh
      || cat?.nameZh
      || cat?.name_en
      || cat?.nameEn
      || cat?.name
      || code
    ).trim();
    imgUrl = linked?.image
      ? resolveParamThumbUrl(linked.image, siteBase)
      : (entry.inlineImage
        ? resolveParamThumbUrl(entry.inlineImage, siteBase)
        : (cat?.image ? galleryImg(cat.image, 180) : ""));
    hex = String(linked?.hex || entry.inlineHex || cat?.hex || "").trim();
  } else if (kind === "tone") {
    cat = catalog?.tones?.get(upper) || null;
    name = String(
      linked?.name
      || entry.inlineName
      || cat?.name_zh
      || cat?.nameZh
      || cat?.name_en
      || cat?.nameEn
      || cat?.name
      || code
    ).trim();
    imgUrl = linked?.image
      ? resolveParamThumbUrl(linked.image, siteBase)
      : (entry.inlineImage
        ? resolveParamThumbUrl(entry.inlineImage, siteBase)
        : (cat?.image ? galleryImg(cat.image, 180) : ""));
  }

  const finalName = name || code;
  const showCode = Boolean(code && finalName.toUpperCase() !== upper);
  const ariaLabel = showCode
    ? `${meta.tipLabel}：${finalName} (${code})`
    : `${meta.tipLabel}：${finalName}`;
  const cleanBase = (siteBase || "https://handraw-style.com").replace(/\/+$/, "");
  const href = meta.clickable ? `${cleanBase}/t/${encodeURIComponent(code)}` : "";

  return {
    kind,
    code,
    name: finalName,
    imgUrl,
    hex,
    tileLabel: meta.tileLabel,
    tipLabel: meta.tipLabel,
    icon: meta.icon,
    clickable: meta.clickable,
    href,
    ariaLabel,
  };
}

function buildRecipeParamStrip({ params, linkedResources, siteBase, modal }) {
  if (!Array.isArray(params) || !params.length) return null;
  const syncCat = getQuickRecipeCatalogSync();
  const stripEl = el("div", { class: "hqm-param-strip", role: "group", "aria-label": "作品配方参数" });
  const tileStates = [];

  const applyTileVisual = (state, resolved) => {
    const { tileEl, kindEl } = state;
    tileEl.dataset.tipKind = resolved.tipLabel;
    tileEl.dataset.tipName = resolved.name;
    tileEl.dataset.tipCode = resolved.code;
    tileEl.setAttribute("aria-label", resolved.ariaLabel);

    const visualKey = resolved.imgUrl
      ? `img:${resolved.imgUrl}`
      : (resolved.hex ? `hex:${resolved.hex}` : `ico:${resolved.icon}`);
    if (state.visualKey !== visualKey) {
      state.visualKey = visualKey;
      if (state.mediaNode) {
        state.mediaNode.remove();
        state.mediaNode = null;
      }
      const mountFallback = () => {
        if (state.mediaNode) {
          state.mediaNode.remove();
          state.mediaNode = null;
        }
        const fb = resolved.hex
          ? el("span", { class: "hqm-param-swatch", style: { background: resolved.hex }, "aria-hidden": "true" })
          : el("span", { class: "hqm-param-fallback", "aria-hidden": "true" }, resolved.icon);
        state.mediaNode = fb;
        tileEl.insertBefore(fb, kindEl);
      };

      if (resolved.imgUrl) {
        const img = el("img", {
          class: "hqm-param-media",
          src: resolved.imgUrl,
          alt: "",
          decoding: "async",
          draggable: "false",
        });
        img.addEventListener("error", () => {
          if (state.mediaNode === img) {
            state.visualKey = resolved.hex ? `hex:${resolved.hex}` : `ico:${resolved.icon}`;
            mountFallback();
          }
        }, { once: true });
        state.mediaNode = img;
        tileEl.insertBefore(img, kindEl);
      } else {
        mountFallback();
      }
    }

    modal.refreshParamTip?.(tileEl);
  };

  for (const p of params) {
    const resolved = resolveRecipeParamMeta(p.kind, p.entry, linkedResources, syncCat, siteBase);
    const kindEl = el("span", { class: "hqm-param-kind", "aria-hidden": "true" }, resolved.tileLabel);
    const tileEl = el("button", {
      type: "button",
      class: "hqm-param-tile" + (resolved.clickable ? " is-link" : " is-static"),
      onClick: resolved.clickable ? () => openURL(resolved.href) : undefined,
    }, kindEl);
    const state = {
      kind: p.kind,
      entry: p.entry,
      tileEl,
      kindEl,
      mediaNode: null,
      visualKey: "",
    };
    applyTileVisual(state, resolved);
    modal.bindParamTileTooltip?.(tileEl);
    tileStates.push(state);
    stripEl.appendChild(tileEl);
  }

  if (!syncCat?.complete) {
    void loadQuickRecipeCatalog()
      .then((cat) => {
        if (modal.isClosed() || !stripEl.isConnected || !cat) return;
        for (const state of tileStates) {
          const updated = resolveRecipeParamMeta(state.kind, state.entry, linkedResources, cat, siteBase);
          applyTileVisual(state, updated);
        }
      })
      .catch(() => {});
  }

  return stripEl;
}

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

export function preheatWorkDetail(workId, { image = "", siteBase = "" } = {}) {
  const id = String(workId || "").trim();
  if (!id) return;
  void loadQuickRecipeCatalog().catch(() => {});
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
  void loadQuickRecipeCatalog().catch(() => {});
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
    const totalW = Math.min(Math.round(width - 16), 600);
    const modalH = Math.max(480, Math.round(height - 16));
    return { isStacked: true, modalH, sideW: totalW, mediaW: totalW, totalW };
  }
  const modalH = Math.max(540, Math.round(height - 20));
  const sideW = clampNum(Math.round(width * 0.29), 390, 460);
  const maxMediaW = Math.max(360, Math.round(width - 32) - sideW);
  const mediaW = clampNum(Math.round(modalH * safeAr), 360, maxMediaW);
  const totalW = mediaW + sideW;
  return { isStacked: false, modalH, sideW, mediaW, totalW };
}

function getAuthorInitial(name) {
  const clean = String(name || "").trim();
  if (!clean) return "画";
  const ch = Array.from(clean)[0] || "画";
  return /[a-z]/.test(ch) ? ch.toUpperCase() : ch;
}

function getCurrentUsername() {
  const acc = getCachedApi("/api/account");
  if (!acc || !acc.loggedIn) return "";
  return String(acc.user?.username || acc.user?.name || "").trim();
}

function isAuthRequiredError(err) {
  if (!err) return false;
  if (err.status === 401 || err.code === "login_required") return true;
  return /登录|login|401|未登录/i.test(String(err.message || ""));
}

async function ensureModalAuth() {
  if (isLoggedIn()) return true;
  return Boolean(await openAuthPromptModal({ mode: "welcome", allowByok: false }));
}

function formatModalTime(raw) {
  if (raw == null || raw === "") return "";
  if (typeof raw === "string") {
    const trimmed = raw.trim();
    if (!trimmed) return "";
    if (!/^\d+$/.test(trimmed) && !/^\d{4}-\d{2}-\d{2}/.test(trimmed) && Number.isNaN(Date.parse(trimmed))) {
      return trimmed;
    }
  }
  let ms = 0;
  if (typeof raw === "number" && Number.isFinite(raw)) {
    ms = raw < 1e12 ? raw * 1000 : raw;
  } else if (/^\d+$/.test(String(raw).trim())) {
    const n = Number(String(raw).trim());
    ms = n < 1e12 ? n * 1000 : n;
  } else {
    ms = Date.parse(String(raw));
  }
  if (!Number.isFinite(ms) || ms <= 0) return "";
  const now = Date.now();
  const diffSec = Math.floor((now - ms) / 1000);
  if (diffSec >= 0 && diffSec < 60) return "刚刚";
  if (diffSec >= 60 && diffSec < 3600) return `${Math.floor(diffSec / 60)} 分钟前`;
  if (diffSec >= 3600 && diffSec < 86400) return `${Math.floor(diffSec / 3600)} 小时前`;
  if (diffSec >= 86400 && diffSec < 7 * 86400) return `${Math.floor(diffSec / 86400)} 天前`;
  const d = new Date(ms);
  const nowDate = new Date(now);
  const mm = String(d.getMonth() + 1).padStart(2, "0");
  const dd = String(d.getDate()).padStart(2, "0");
  if (d.getFullYear() === nowDate.getFullYear()) return `${mm}-${dd}`;
  return `${d.getFullYear()}-${mm}-${dd}`;
}

function buildAvatarNode(name, avatarUrl, siteBase, size = "md") {
  const isSm = size === "sm";
  const initial = getAuthorInitial(name);
  const fallbackSpan = el("span", { class: "hqm-avatar-initial", "aria-hidden": "true" }, initial);
  const wrap = el("span", { class: "hqm-avatar" + (isSm ? " is-sm" : "") });
  const abs = avatarUrl ? absSiteUrl(avatarUrl, siteBase) : "";
  if (abs) {
    const thumb = remoteThumb(abs, isSm ? 64 : 96, siteBase) || abs;
    const img = el("img", {
      class: "hqm-avatar-img",
      src: thumb,
      alt: "",
      loading: "lazy",
      decoding: "async",
      draggable: "false",
    });
    img.addEventListener("error", () => {
      img.remove();
      wrap.classList.add("is-fallback");
      if (!fallbackSpan.isConnected) wrap.appendChild(fallbackSpan);
    }, { once: true });
    wrap.appendChild(img);
  } else {
    wrap.classList.add("is-fallback");
    wrap.appendChild(fallbackSpan);
  }
  return wrap;
}

function buildCommentRowNode(comment, siteBase) {
  const c = comment && typeof comment === "object" ? comment : {};
  const authorName = String(c.authorName || c.name || c.displayName || c.author || c.user || c.username || "创作者").trim() || "创作者";
  const avatarUrl = c.authorAvatar || c.avatar || c.avatarUrl || c.userAvatar || "";
  const timeText = formatModalTime(c.time || c.createdAtMs || c.created_at_ms || c.createdAt || c.created_at) || "刚刚";
  const bodyText = String(c.text || c.content || c.body || "").trim();
  return el("div", { class: "hqm-comment-row" },
    buildAvatarNode(authorName, avatarUrl, siteBase, "sm"),
    el("div", { class: "hqm-comment-body" },
      el("div", { class: "hqm-comment-meta" },
        el("span", { class: "hqm-comment-author" }, authorName),
        el("span", { class: "hqm-comment-time" }, timeText)
      ),
      el("div", { class: "hqm-comment-text" }, bodyText)
    )
  );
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

function createSocialFooter({
  kind,
  id,
  title,
  webHref,
  initialLiked = false,
  initialLikes = 0,
  initialCollected = false,
  initialFavorites = 0,
  onCommentSubmitted,
  onSocialMutated,
  isModalClosed,
}) {
  let liked = Boolean(initialLiked);
  let likes = Math.max(0, Number(initialLikes) || 0);
  let collected = Boolean(initialCollected);
  let favorites = Math.max(0, Number(initialFavorites) || 0);

  const commentInput = el("input", {
    type: "text",
    class: "hqm-comment-input",
    maxlength: "1000",
    placeholder: "说点什么，夸夸作者或交流技法…",
    "aria-label": "输入评论",
  });
  const sendBtn = el("button", {
    type: "button",
    class: "hqm-send-btn",
  }, "发送");

  let sending = false;
  const handleSend = async () => {
    if (sending) return;
    const txt = commentInput.value.trim();
    if (!txt) {
      toast("请输入评论内容");
      try { commentInput.focus({ preventScroll: true }); } catch {}
      return;
    }
    if (!isLoggedIn()) {
      const ok = await ensureModalAuth();
      if (!ok || isModalClosed()) return;
    }
    sending = true;
    sendBtn.disabled = true;
    sendBtn.textContent = "发送中";
    try {
      await onCommentSubmitted(txt);
      if (isModalClosed()) return;
      commentInput.value = "";
      inkFeedback("已发布评论", { anchor: sendBtn, tone: "seal" });
    } catch (err) {
      if (isModalClosed() || isAuthCanceledError(err)) return;
      if (isAuthRequiredError(err)) {
        setAuthState({ loggedIn: false });
        void openAuthPromptModal({ mode: "welcome", allowByok: false });
      } else {
        toast(err?.message || "发送失败");
      }
    } finally {
      sending = false;
      if (!isModalClosed()) {
        sendBtn.disabled = false;
        sendBtn.textContent = "发送";
      }
    }
  };

  sendBtn.addEventListener("click", () => void handleSend());
  commentInput.addEventListener("keydown", (e) => {
    // HP-007: IME guard
    if (e.isComposing || e.keyCode === 229) return;
    if (e.key === "Enter") {
      e.preventDefault();
      void handleSend();
    }
  });

  const likeIco = el("span", { class: "hqm-social-ico", "aria-hidden": "true" }, liked ? "♥" : "♡");
  const likeCntEl = el("span", { class: "hqm-social-cnt" }, String(likes));
  const likeBtn = el("button", {
    type: "button",
    class: "hqm-social-btn" + (liked ? " is-active is-liked" : ""),
    "aria-pressed": liked ? "true" : "false",
    title: liked ? "取消点赞" : "点赞",
  }, likeIco, likeCntEl);

  const syncLikeUI = () => {
    likeIco.textContent = liked ? "♥" : "♡";
    likeCntEl.textContent = String(likes);
    likeBtn.classList.toggle("is-active", liked);
    likeBtn.classList.toggle("is-liked", liked);
    likeBtn.setAttribute("aria-pressed", liked ? "true" : "false");
    likeBtn.title = liked ? "取消点赞" : "点赞";
  };

  likeBtn.addEventListener("click", async () => {
    if (likeBtn.disabled) return;
    if (!isLoggedIn()) {
      const ok = await ensureModalAuth();
      if (!ok || isModalClosed()) return;
    }
    const prevLiked = liked;
    const prevLikes = likes;
    const next = !prevLiked;
    liked = next;
    likes = Math.max(0, prevLikes + (next ? 1 : -1));
    syncLikeUI();
    likeBtn.disabled = true;
    try {
      const resp = await api("POST", "/api/site/interactions/like", {
        targetType: kind,
        id,
        targetId: id,
        action: next ? "set" : "unset",
      }, { skipAuthGate: true });
      if (isModalClosed()) return;
      if (resp && (resp.likes != null || resp.likeCount != null || resp.count != null)) {
        likes = Math.max(0, Number(resp.likes ?? resp.likeCount ?? resp.count) || 0);
      }
      if (resp && (resp.liked != null || resp.active != null)) {
        liked = Boolean(resp.liked ?? resp.active);
      }
      syncLikeUI();
      onSocialMutated?.({ liked, likes, collected, favorites });
      if (liked) {
        const rewardTxt = resp?.rewarded > 0 ? `已点赞 +${resp.rewarded}积分` : "已点赞";
        inkFeedback(rewardTxt, { anchor: likeBtn, icon: "heart", tone: "seal" });
      } else {
        pulseAnchor(likeBtn, "muted");
      }
    } catch (err) {
      liked = prevLiked;
      likes = prevLikes;
      syncLikeUI();
      if (isModalClosed() || isAuthCanceledError(err)) return;
      if (isAuthRequiredError(err)) {
        setAuthState({ loggedIn: false });
        void openAuthPromptModal({ mode: "welcome", allowByok: false });
      } else {
        toast(err?.message || "点赞失败");
      }
    } finally {
      if (!isModalClosed()) likeBtn.disabled = false;
    }
  });

  const collectIco = el("span", { class: "hqm-social-ico", "aria-hidden": "true" }, collected ? "★" : "☆");
  const collectCntEl = el("span", { class: "hqm-social-cnt" }, String(favorites));
  const collectBtn = el("button", {
    type: "button",
    class: "hqm-social-btn" + (collected ? " is-active is-collected" : ""),
    "aria-pressed": collected ? "true" : "false",
    title: collected ? "取消收藏" : "收藏到云端",
  }, collectIco, collectCntEl);

  const syncCollectUI = () => {
    collectIco.textContent = collected ? "★" : "☆";
    collectCntEl.textContent = String(favorites);
    collectBtn.classList.toggle("is-active", collected);
    collectBtn.classList.toggle("is-collected", collected);
    collectBtn.setAttribute("aria-pressed", collected ? "true" : "false");
    collectBtn.title = collected ? "取消收藏" : "收藏到云端";
  };

  collectBtn.addEventListener("click", async () => {
    if (collectBtn.disabled) return;
    if (!isLoggedIn()) {
      const ok = await ensureModalAuth();
      if (!ok || isModalClosed()) return;
    }
    const prevCol = collected;
    const prevFavs = favorites;
    const next = !prevCol;
    collected = next;
    favorites = Math.max(0, prevFavs + (next ? 1 : -1));
    syncCollectUI();
    collectBtn.disabled = true;
    try {
      const resp = await api("POST", "/api/site/collections/toggle", {
        bucket: kind === "work" ? "works" : "inspirations",
        id,
        title: title || id,
        action: next ? "set" : "unset",
      }, { skipAuthGate: true });
      if (isModalClosed()) return;
      if (resp && (resp.favorites != null || resp.favoriteCount != null || resp.count != null)) {
        favorites = Math.max(0, Number(resp.favorites ?? resp.favoriteCount ?? resp.count) || 0);
      }
      if (resp && (resp.collected != null || resp.favorited != null || resp.active != null)) {
        collected = Boolean(resp.collected ?? resp.favorited ?? resp.active);
      }
      syncCollectUI();
      onSocialMutated?.({ liked, likes, collected, favorites });
      if (collected) {
        inkFeedback("已收藏", { anchor: collectBtn, icon: "heart", tone: "seal" });
      } else {
        pulseAnchor(collectBtn, "muted");
      }
    } catch (err) {
      collected = prevCol;
      favorites = prevFavs;
      syncCollectUI();
      if (isModalClosed() || isAuthCanceledError(err)) return;
      if (isAuthRequiredError(err)) {
        setAuthState({ loggedIn: false });
        void openAuthPromptModal({ mode: "welcome", allowByok: false });
      } else {
        toast(err?.message || "收藏失败");
      }
    } finally {
      if (!isModalClosed()) collectBtn.disabled = false;
    }
  });

  const shareBtn = el("button", {
    type: "button",
    class: "hqm-social-btn",
    "aria-label": "复制分享链接",
    title: "复制链接",
    onClick: async () => {
      if (!webHref) {
        toast("暂无可复制的链接");
        return;
      }
      const ok = await copyText(webHref);
      if (ok) {
        pulseAnchor(shareBtn, "ink");
        toast(kind === "work" ? "已复制作品链接" : "已复制灵感链接");
      } else {
        toast("复制失败");
      }
    },
  }, el("span", { class: "hqm-social-ico", "aria-hidden": "true" }, "🔗"));

  return el("div", { class: "hqm-social-bar" },
    el("div", { class: "hqm-comment-compose" }, commentInput, sendBtn),
    el("div", { class: "hqm-social-actions" }, likeBtn, collectBtn, shareBtn)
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

  const authorWrap = el("div", { class: "hqm-author-wrap" });
  const followSlot = el("span", { class: "hqm-follow-slot", hidden: true });
  const webLinkSlot = el("span", { class: "hqm-web-slot", hidden: true });
  const closeBtn = el("button", {
    type: "button",
    class: "hqm-close-btn",
    "aria-label": "关闭窗口",
    title: "关闭 (Esc)",
  }, "✕");
  const headActions = el("div", { class: "hqm-head-actions" }, followSlot, webLinkSlot, closeBtn);

  const sideHead = el("header", { class: "hqm-side-head" }, authorWrap, headActions);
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

  const tipKindEl = el("span", { class: "hqm-param-tip-kind" }, "");
  const tipNameEl = el("span", { class: "hqm-param-tip-name" }, "");
  const tipCodeEl = el("span", { class: "hqm-param-tip-code mono", hidden: true }, "");
  const paramTipEl = el("div", {
    class: "hqm-param-tip",
    role: "tooltip",
    "aria-hidden": "true",
  },
    el("div", { class: "hqm-param-tip-main" }, tipKindEl, tipNameEl),
    tipCodeEl
  );

  const backdrop = el("div", { class: "hqm-backdrop modal-backdrop", role: "presentation" }, shell, paramTipEl);

  let activeTipTile = null;
  const hideParamTip = () => {
    activeTipTile = null;
    paramTipEl.classList.remove("is-visible");
    paramTipEl.setAttribute("aria-hidden", "true");
  };

  const showParamTip = (tileEl) => {
    if (closed || closing || !tileEl || !tileEl.isConnected) return;
    const tipKind = String(tileEl.dataset.tipKind || "").trim();
    const tipName = String(tileEl.dataset.tipName || "").trim();
    const tipCode = String(tileEl.dataset.tipCode || "").trim();
    if (!tipName && !tipCode) {
      hideParamTip();
      return;
    }
    const tr = tileEl.getBoundingClientRect();
    if (tr.width <= 0 || tr.height <= 0) {
      hideParamTip();
      return;
    }

    activeTipTile = tileEl;
    tipKindEl.textContent = tipKind ? `[${tipKind}]` : "";
    tipKindEl.hidden = !tipKind;
    tipNameEl.textContent = tipName || tipCode;
    const showCode = Boolean(tipCode && tipName && tipName.toUpperCase() !== tipCode.toUpperCase());
    tipCodeEl.textContent = showCode ? tipCode : "";
    tipCodeEl.hidden = !showCode;

    // Reset position to origin before measuring so prior right-edge placement never squishes text wrapping.
    paramTipEl.style.left = "0px";
    paramTipEl.style.top = "0px";

    const vw = window.innerWidth || document.documentElement.clientWidth || 1280;
    const vh = window.innerHeight || document.documentElement.clientHeight || 800;
    const pad = 10;
    const gap = 8;
    const tipW = paramTipEl.offsetWidth || 120;
    const tipH = paramTipEl.offsetHeight || 34;

    const tileCenterX = tr.left + tr.width / 2;
    const left = clampNum(tileCenterX - tipW / 2, pad, Math.max(pad, vw - tipW - pad));
    let top = tr.top - tipH - gap;
    let placeBelow = false;
    if (top < pad) {
      placeBelow = true;
      top = Math.min(Math.max(pad, vh - tipH - pad), tr.bottom + gap);
    }
    const arrowX = clampNum(tileCenterX - left, 14, Math.max(14, tipW - 14));

    paramTipEl.style.left = `${Math.round(left)}px`;
    paramTipEl.style.top = `${Math.round(top)}px`;
    paramTipEl.style.setProperty("--hqm-tip-arrow-x", `${Math.round(arrowX)}px`);
    paramTipEl.classList.toggle("is-below", placeBelow);
    paramTipEl.classList.add("is-visible");
    paramTipEl.setAttribute("aria-hidden", "false");
  };

  const bindParamTileTooltip = (tileEl) => {
    if (!tileEl) return;
    tileEl.addEventListener("pointerenter", () => showParamTip(tileEl));
    tileEl.addEventListener("pointerleave", () => {
      if (activeTipTile === tileEl) hideParamTip();
    });
    tileEl.addEventListener("focusin", () => showParamTip(tileEl));
    tileEl.addEventListener("focusout", () => {
      if (activeTipTile === tileEl) hideParamTip();
    });
  };

  const refreshParamTip = (tileEl) => {
    if (activeTipTile && activeTipTile === tileEl && tileEl.isConnected) {
      showParamTip(tileEl);
    }
  };

  sideBody.addEventListener("scroll", hideParamTip, { passive: true });

  // Lock desktop/stacked geometry BEFORE first paint.
  const applyGeometry = () => {
    const m = computeQuickModalMetrics(safeAr, window.innerWidth, window.innerHeight);
    shell.classList.toggle("is-stacked", m.isStacked);
    shell.style.setProperty("--hqm-side-w", `${m.sideW}px`);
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

  // Author header follow state & active mounted DOM refs (persisted across right-pane updates)
  let syncedFollowHandle = "";
  let currentFollowState = false;
  let currentFollowHidden = false;
  let resolvedCardAvatar = "";
  let activeFollowBtn = null;
  let activeAvatarNode = null;
  let activeAuthorDisplayName = "手绘创作者";
  let activeAuthorCleanBase = "https://handraw-style.com";
  let activeAuthorExplicitAvatar = "";

  const syncActiveFollowUI = () => {
    if (!activeFollowBtn || !activeFollowBtn.isConnected) return;
    activeFollowBtn.classList.toggle("is-following", currentFollowState);
    activeFollowBtn.setAttribute("aria-pressed", currentFollowState ? "true" : "false");
    activeFollowBtn.textContent = currentFollowState ? "已关注" : "+ 关注";
  };

  const renderAuthorHeader = ({
    authorName = "",
    authorUsername = "",
    authorAvatar = "",
    siteBase = initialSiteBase,
    webHref = "",
    initialFollowing = null,
  } = {}) => {
    if (closed) return;
    const cleanBase = (siteBase || "https://handraw-style.com").replace(/\/+$/, "");
    const displayName = String(authorName || authorUsername || "手绘创作者").trim() || "手绘创作者";
    const handle = String(authorUsername || "").trim();
    const validHandle = handle && handle !== "匿名创作者" ? handle : "";
    activeAuthorDisplayName = displayName;
    activeAuthorCleanBase = cleanBase;
    activeAuthorExplicitAvatar = authorAvatar || "";
    const effectiveAvatar = authorAvatar || resolvedCardAvatar || "";

    clear(authorWrap);
    const avatarNode = buildAvatarNode(displayName, effectiveAvatar, cleanBase, "md");
    activeAvatarNode = avatarNode;
    const profileHref = validHandle ? `${cleanBase}/?view=works&author=${encodeURIComponent(validHandle)}` : "";
    const nameNode = profileHref
      ? el("button", {
          type: "button",
          class: "hqm-author-name",
          title: `查看 ${displayName} 的创作者主页`,
          onClick: () => openURL(profileHref),
        }, displayName, el("span", { class: "hqm-author-ext", "aria-hidden": "true" }, "↗"))
      : el("span", { class: "hqm-author-name is-static" }, displayName);
    authorWrap.append(avatarNode, el("div", { class: "hqm-author-meta" }, nameNode));

    if (webHref !== undefined) {
      clear(webLinkSlot);
      if (webHref) {
        webLinkSlot.hidden = false;
        webLinkSlot.appendChild(el("button", {
          type: "button",
          class: "hqm-head-pill",
          title: "在官网打开",
          onClick: () => openURL(webHref),
        }, "网页 ↗"));
      } else {
        webLinkSlot.hidden = true;
      }
    }

    const curUser = getCurrentUsername();
    const isSelf = Boolean(validHandle && curUser && curUser.toLowerCase() === validHandle.toLowerCase());
    if (!validHandle || isSelf || currentFollowHidden) {
      activeFollowBtn = null;
      clear(followSlot);
      followSlot.hidden = true;
      return;
    }

    if (typeof initialFollowing === "boolean" && syncedFollowHandle !== validHandle) {
      currentFollowState = initialFollowing;
    }

    const followBtn = el("button", {
      type: "button",
      class: "hqm-follow-btn" + (currentFollowState ? " is-following" : ""),
      "aria-pressed": currentFollowState ? "true" : "false",
    }, currentFollowState ? "已关注" : "+ 关注");
    activeFollowBtn = followBtn;

    followBtn.addEventListener("click", async () => {
      if (followBtn.disabled) return;
      if (!isLoggedIn()) {
        const ok = await ensureModalAuth();
        if (!ok || closed) return;
      }
      const prev = currentFollowState;
      const next = !prev;
      currentFollowState = next;
      syncActiveFollowUI();
      followBtn.disabled = true;
      try {
        const res = await api("POST", `/api/site/users/${encodeURIComponent(validHandle)}/follow`, {
          action: next ? "follow" : "unfollow",
        }, { skipAuthGate: true });
        if (closed) return;
        const serverFollow = res?.following ?? res?.isFollowing ?? res?.followed;
        if (typeof serverFollow === "boolean") {
          currentFollowState = serverFollow;
        }
        syncActiveFollowUI();
        if (currentFollowState) {
          inkFeedback("已关注作者", { anchor: followBtn, tone: "seal" });
        } else {
          pulseAnchor(followBtn, "muted");
        }
      } catch (err) {
        currentFollowState = prev;
        syncActiveFollowUI();
        if (closed || isAuthCanceledError(err)) return;
        if (isAuthRequiredError(err)) {
          setAuthState({ loggedIn: false });
          void openAuthPromptModal({ mode: "welcome", allowByok: false });
        } else if (err?.status === 403 || /token_scope_denied|权限/i.test(String(err?.message || err?.code || ""))) {
          toast("请前往创作者网页主页完成关注");
          if (profileHref) openURL(profileHref);
        } else {
          toast(err?.message || "操作失败");
        }
      } finally {
        if (!closed) followBtn.disabled = false;
      }
    });

    clear(followSlot);
    followSlot.hidden = false;
    followSlot.appendChild(followBtn);

    if (syncedFollowHandle !== validHandle) {
      syncedFollowHandle = validHandle;
      void api("GET", `/api/site/users/${encodeURIComponent(validHandle)}/card`, undefined, {
        skipAuthGate: true,
        silentAuth: true,
        isPrefetch: true,
      })
        .then((cardRes) => {
          if (closed || syncedFollowHandle !== validHandle) return;
          const u = cardRes?.user || cardRes?.card || cardRes;
          if (!u || typeof u !== "object") return;
          if (u.isSelf || u.isMe || cardRes?.isSelf || cardRes?.isMe) {
            currentFollowHidden = true;
            activeFollowBtn = null;
            clear(followSlot);
            followSlot.hidden = true;
            return;
          }
          const serverFollow = u.following ?? u.isFollowing ?? u.followed ?? cardRes?.following ?? cardRes?.isFollowing ?? cardRes?.followed;
          if (typeof serverFollow === "boolean") {
            currentFollowState = serverFollow;
            syncActiveFollowUI();
          }
          const cardAv = u.avatar || u.avatarUrl || u.authorAvatar || cardRes?.avatar || cardRes?.avatarUrl || "";
          if (cardAv && !activeAuthorExplicitAvatar) {
            resolvedCardAvatar = cardAv;
            if (activeAvatarNode && activeAvatarNode.isConnected) {
              const nextAv = buildAvatarNode(activeAuthorDisplayName, cardAv, activeAuthorCleanBase, "md");
              activeAvatarNode.replaceWith(nextAv);
              activeAvatarNode = nextAv;
            }
          }
        })
        .catch(() => {});
    }
  };

  renderAuthorHeader({
    authorName: opts.author || "",
    authorUsername: opts.authorKey || "",
    authorAvatar: opts.authorAvatar || "",
    siteBase: initialSiteBase,
    webHref: opts.webHref || "",
  });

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

    let retried = false;
    hiImg.onload = reveal;
    hiImg.onerror = () => {
      if (closed || slide.hiResUrl !== myHiUrl) return;
      if (!retried) {
        retried = true;
        const sep = myHiUrl.includes("?") ? "&" : "?";
        hiImg.src = `${myHiUrl}${sep}_r=${Date.now()}`;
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
    const targets = [idx, idx + 1, idx - 1, idx + 2];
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

  // Scroll lock + scrollbar hiding & zero-shift width compensation on .main and document.body
  const mainEl = document.querySelector("main.main");
  const prevMainPaddingRight = mainEl ? mainEl.style.paddingRight : "";
  const mainSbWidth = mainEl ? Math.max(0, mainEl.offsetWidth - mainEl.clientWidth) : 0;
  const computedMainPr = mainEl ? (parseFloat(getComputedStyle(mainEl).paddingRight) || 0) : 0;

  const prevBodyOverflow = document.body.style.overflow;
  const prevBodyPaddingRight = document.body.style.paddingRight;
  const sbWidth = Math.max(0, window.innerWidth - document.documentElement.clientWidth);
  const computedPr = parseFloat(getComputedStyle(document.body).paddingRight) || 0;

  document.documentElement.classList.add("hqm-modal-open");
  document.body.style.overflow = "hidden";
  if (sbWidth > 0) {
    document.body.style.paddingRight = `${computedPr + sbWidth}px`;
  }
  if (mainEl && mainSbWidth > 0) {
    mainEl.style.paddingRight = `${computedMainPr + mainSbWidth}px`;
  }

  const restoreBodyScroll = () => {
    document.documentElement.classList.remove("hqm-modal-open");
    document.body.style.overflow = prevBodyOverflow;
    document.body.style.paddingRight = prevBodyPaddingRight;
    if (mainEl) {
      mainEl.style.paddingRight = prevMainPaddingRight;
    }
  };

  const onResize = () => {
    if (closed || closing) return;
    hideParamTip();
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
    hideParamTip();
    if (resizeRaf) {
      cancelAnimationFrame(resizeRaf);
      resizeRaf = 0;
    }
    window.removeEventListener("resize", onResize);
    window.removeEventListener("keydown", onKeyDown, true);
    window.removeEventListener("hashchange", onNavChange);
    window.removeEventListener("popstate", onNavChange);
    window.removeEventListener("handraw:view-change", onNavChange);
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
    hideParamTip();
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
    window.removeEventListener("handraw:view-change", onNavChange);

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
  window.addEventListener("handraw:view-change", onNavChange);

  try { shell.focus({ preventScroll: true }); } catch {}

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
    titleId,
    isClosed: () => closed || closing,
    getSlideCount: () => slides.length,
    close,
    sideBody,
    sideFoot,
    setAuthorHeader: renderAuthorHeader,
    setFooter,
    setMediaList,
    bindParamTileTooltip,
    hideParamTip,
    refreshParamTip,
  };
  activeQuickModal = controller;
  return controller;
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
    author: opts.author || "",
    authorKey: opts.authorKey || "",
    authorAvatar: opts.authorAvatar || "",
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
    const authorDisplayName = w.authorName || w.author_name || w.author || w.username || opts.author || "手绘创作者";
    const authorUsername = w.authorUsername || w.author_username || w.username || (typeof w.author === "string" ? w.author : "") || opts.authorKey || "";
    const authorAvatar = w.authorAvatar || w.author_avatar || w.avatar || w.avatarUrl || opts.authorAvatar || "";
    const price = Math.max(1, Number(w.price ?? w.unlockCost ?? 2));
    const locked = Boolean(w.recipeLocked === true || w.unlocked === false);
    const promptTxt = w.prompt || w.originalRequest || w.original_request || w.subject || w.promptZh || w.prompt_zh || "";
    const stylesArr = Array.isArray(w.styles) ? w.styles : [];
    const style1Entry = normalizeRecipeEntry(stylesArr[0] ?? w.styleId ?? w.style_id ?? w.style);
    const rawStyle2Entry = normalizeRecipeEntry(stylesArr[1] ?? w.style2Id ?? w.style2_id ?? w.style2);
    const style2Entry = rawStyle2Entry && rawStyle2Entry.code.toUpperCase() !== style1Entry?.code?.toUpperCase()
      ? rawStyle2Entry
      : null;
    const layoutEntry = normalizeRecipeEntry(w.layoutId ?? w.layout_id ?? w.layout);
    const colorEntry = normalizeRecipeEntry(w.color ?? (Array.isArray(w.colors) ? w.colors[0] : null) ?? w.colorId ?? w.color_id);
    const toneEntry = normalizeRecipeEntry(w.tone ?? (Array.isArray(w.tones) ? w.tones[0] : null) ?? w.toneId ?? w.tone_id);
    const styleId = style1Entry?.code || "";
    const style2Id = style2Entry?.code || "";
    const layoutId = layoutEntry?.code || "";
    const colorId = colorEntry?.code || "";
    const toneId = toneEntry?.code || "";
    const ratio = w.ratio || "3:4";
    const mode = w.mode || "graphic-text";
    const forkCount = Number(w.forkCount ?? w.fork_count ?? w.forks ?? 0);
    const unlockCount = Number(w.unlockCount ?? w.unlock_count ?? 0);
    const publishedTime = formatModalTime(w.publishedAtMs || w.published_at_ms || w.publishedAt || w.createdAtMs || w.createdAt || opts.publishedAtMs);
    const recipe = {
      styleIds: [styleId, style2Id].filter(Boolean),
      layoutId,
      colors: colorId ? [colorId] : [],
      tones: toneId ? [toneId] : [],
      ratio,
      mode,
    };
    const recipeParams = [
      style1Entry ? { kind: "style", entry: style1Entry } : null,
      style2Entry ? { kind: "style2", entry: style2Entry } : null,
      layoutEntry ? { kind: "layout", entry: layoutEntry } : null,
      colorEntry ? { kind: "color", entry: colorEntry } : null,
      toneEntry ? { kind: "tone", entry: toneEntry } : null,
    ].filter(Boolean);
    const webHref = opts.href || `${siteBase.replace(/\/+$/, "")}/t/work-${encodeURIComponent(id)}`;

    modal.setAuthorHeader({
      authorName: authorDisplayName,
      authorUsername,
      authorAvatar,
      siteBase,
      webHref,
      initialFollowing: typeof w.authorFollowing === "boolean" ? w.authorFollowing : null,
    });
    if (!preserveScroll || mediaUrls.length > modal.getSlideCount()) {
      modal.setMediaList(mediaUrls, siteBase, title);
    }

    const metaParts = [
      publishedTime,
      mediaUrls.length > 1 ? `共 ${mediaUrls.length} 张` : "",
      unlockCount > 0 ? `${unlockCount} 人已解锁` : "",
      forkCount > 0 ? `${forkCount} 人做过同款` : "",
    ].filter(Boolean);

    const pills = [
      ratio ? el("span", { class: "badge" }, ratio) : null,
      locked
        ? el("span", { class: "badge badge-accent" }, `🔒 ${price} 积分解锁配方`)
        : el("span", { class: "badge badge-ok" }, `🔓 已解锁`),
    ].filter(Boolean);

    modal.hideParamTip();
    clear(modal.sideBody);
    const contentCol = el("div", { class: "hqm-content col" });

    // Editorial title + meta
    const editorialHead = el("div", { class: "hqm-editorial-head" },
      el("div", { class: "hqm-editorial-title-row" },
        el("h2", { class: "hqm-editorial-title", id: modal.titleId }, title)
      ),
      metaParts.length ? el("div", { class: "hqm-meta-line" }, metaParts.join(" · ")) : null
    );
    contentCol.appendChild(editorialHead);

    if (w.notes) {
      contentCol.appendChild(el("p", { class: "hqm-notes" }, String(w.notes)));
    }
    if (!locked && recipeParams.length) {
      const paramStrip = buildRecipeParamStrip({
        params: recipeParams,
        linkedResources: w.linkedResources,
        siteBase,
        modal,
      });
      if (paramStrip) contentCol.appendChild(paramStrip);
    }
    if (pills.length) {
      contentCol.appendChild(el("div", { class: "hqm-pill-row" }, ...pills));
    }

    // Client-Exclusive Creation Bar + Prompt Card
    if (locked) {
      const unlockHookArea = el("div", { class: "col", style: { gap: "8px" } });
      const cut = Math.max(1, Math.floor((price * 80) / 100));
      const attemptWorkUnlock = async (allowCashCover = false) => {
        if (!isLoggedIn()) {
          const ok = await ensureModalAuth();
          if (!ok || modal.isClosed()) return;
        }
        unlockBtn.disabled = true;
        unlockBtn.textContent = allowCashCover ? "正在使用现金补足并解锁…" : "正在解锁作品配方…";
        try {
          const payload = allowCashCover ? { allowCashCover: true } : {};
          const uRes = await api("POST", `/api/site/works/${encodeURIComponent(id)}/unlock`, payload, { skipAuthGate: true });
          notifyBalanceUpdated({ source: "work_unlock", id });
          ctx.refreshTopbar?.();
          toast(allowCashCover ? "解锁成功！已补足差额并解锁作品配方" : `解锁成功！已消耗 ${price} 积分`);
          const refreshed = uRes.work
            ? { ...d, work: uRes.work }
            : await fetchWorkDetail(id, { force: true });
          lruSet(workDetailCache, id, refreshed);
          renderWorkDetail(refreshed, { preserveScroll: true });
          opts.onUnlocked?.(refreshed);
        } catch (err) {
          if (modal.isClosed()) return;
          unlockBtn.disabled = false;
          unlockBtn.textContent = `🔓 消耗 ${price} 积分解锁配方与提示词并做同款`;
          if (isAuthCanceledError(err)) return;
          const msg = err?.message || "解锁失败";
          if (err?.status === 402 || err?.code === "insufficient_credits" || /积分不足|insufficient/i.test(msg)) {
            renderInsufficientCreditsBanner({
              host: unlockHookArea,
              price,
              kindLabel: "作品配方",
              err,
              siteBase,
              onCashCover: () => attemptWorkUnlock(true),
              onRetryUnlock: () => attemptWorkUnlock(false),
              onEarnPoints: () => navigateAway("inspirations", { tab: "vault" }),
              isClosed: () => modal.isClosed(),
            });
          } else if (isAuthRequiredError(err)) {
            setAuthState({ loggedIn: false });
            void openAuthPromptModal({ mode: "welcome", allowByok: false });
          } else {
            toast(msg);
          }
        }
      };
      const unlockBtn = el("button", {
        type: "button",
        class: "btn btn-primary hqm-action-primary",
        onClick: () => { void attemptWorkUnlock(false); },
      }, `🔓 消耗 ${price} 积分解锁配方与提示词并做同款`);

      contentCol.appendChild(el("div", { class: "insp-locked-box col" },
        el("div", { class: "row", style: { justifyContent: "space-between", gap: "8px" } },
          el("strong", null, "🔒 作品配方与完整提示词已锁定"),
          el("span", { class: "badge badge-accent" }, `${price} 积分`)
        ),
        el("div", { class: "insp-locked-preview" }, "解锁后可查看完整画风编号、图型、配色影调、原始创作提示词，并一键套用做同款…"),
        unlockBtn,
        el("span", { class: "muted", style: { fontSize: "11.5px" } }, `作者将获得 80% 积分分成（+${cut} 积分）；积分仅用于解锁配方、提示词、付费画风与收费贴，不可兑换生图额度。`),
        unlockHookArea
      ));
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
              sourceAuthor: authorDisplayName,
              workId: id,
              recipe,
              suggestedStyle: styleId,
              syncCollection: true,
            });
            saveBtn.textContent = "★ 已收进本地灵感库";
            inkFeedback("已收藏进本地灵感库", { anchor: saveBtn, icon: "heart", tone: "seal" });
          } catch (e) {
            saveBtn.disabled = false;
            if (!isAuthCanceledError(e)) toast(e?.message || "收藏失败");
          }
        },
      }, "★ 收进本地灵感库");

      const primaryRemixBtn = el("button", {
        type: "button",
        class: "btn btn-primary hqm-action-primary",
        onClick: () => navigateAway("create", {
          directPrompt: false,
          forkOf: id,
          forkTitle: title,
          recipe,
          theme: promptTxt ? "" : title,
        }),
      }, "✨ 套用配方换主题做同款");

      const secRow = el("div", { class: "hqm-action-row" });
      if (promptTxt) {
        secRow.appendChild(el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => navigateAway("create", {
            directPrompt: false,
            forkOf: id,
            forkTitle: title,
            recipe,
            theme: promptTxt,
          }),
        }, "📝 拿完整提示词微调做同款"));
      }
      secRow.appendChild(saveBtn);

      contentCol.appendChild(el("div", { class: "hqm-creation-bar" },
        primaryRemixBtn,
        secRow,
        el("span", { class: "hqm-action-note" }, "做同款将为原作者带来 +2 积分激励")
      ));

      if (promptTxt) {
        contentCol.appendChild(el("div", { class: "insp-prompt-box hqm-prompt-card" },
          el("div", { class: "hqm-prompt-head" },
            el("strong", { class: "hqm-prompt-label" }, "✨ 创作提示词"),
            el("button", {
              type: "button",
              class: "hqm-head-pill",
              onClick: async (ev) => {
                const ok = await copyText(promptTxt);
                if (ok) {
                  pulseAnchor(ev.currentTarget, "ink");
                  toast("提示词已复制");
                } else {
                  toast("复制失败");
                }
              },
            }, "📋 复制提示词")
          ),
          el("div", { class: "insp-prompt-text" }, promptTxt)
        ));
      } else {
        contentCol.appendChild(el("p", { class: "muted", style: { margin: 0, fontSize: "12.5px" } }, "该作品未附带公开原文，但你可以直接套用它的画风与图型配方做同款。"));
      }
    }

    // Divider + Community Comments Section
    const commentsCountEl = el("span", { class: "hqm-comments-count" }, "");
    const commentListEl = el("div", { class: "insp-comment-list hqm-comment-list" });

    const drawWorkComments = (list, totalCount = null) => {
      const arr = Array.isArray(list) ? list : [];
      const count = totalCount != null ? Math.max(arr.length, Number(totalCount) || 0) : arr.length;
      commentsCountEl.textContent = count > 0 ? `(${count})` : "";
      clear(commentListEl);
      if (!arr.length) {
        commentListEl.appendChild(el("div", { class: "hqm-comments-empty" }, "还没有评论，夸夸作者或聊聊创作思路吧～"));
        return;
      }
      arr.forEach((c) => commentListEl.appendChild(buildCommentRowNode(c, siteBase)));
    };
    drawWorkComments(w.comments, w.commentCount ?? w.comment_count);

    const commentsSection = el("section", { class: "hqm-comments-section", "aria-label": "作品评论" },
      el("div", { class: "hqm-comments-head" },
        el("div", { class: "row", style: { gap: "6px", alignItems: "center" } },
          el("strong", { class: "hqm-comments-title" }, "💬 评论"),
          commentsCountEl
        )
      ),
      commentListEl
    );
    contentCol.appendChild(commentsSection);
    modal.sideBody.appendChild(contentCol);

    // Sticky Bottom Social Interaction Bar
    const socialBar = createSocialFooter({
      kind: "work",
      id,
      title,
      webHref,
      initialLiked: Boolean(w.liked),
      initialLikes: Number(w.likes ?? w.likeCount ?? w.like_count ?? opts.likes ?? 0),
      initialCollected: Boolean(w.collected ?? w.favorited),
      initialFavorites: Number(w.favorites ?? w.favoriteCount ?? w.favorite_count ?? w.collections ?? opts.favorites ?? 0),
      isModalClosed: () => modal.isClosed(),
      onSocialMutated: ({ liked, likes, collected, favorites }) => {
        w.liked = liked;
        w.likes = likes;
        w.likeCount = likes;
        w.collected = collected;
        w.favorited = collected;
        w.favorites = favorites;
        w.favoriteCount = favorites;
        lruSet(workDetailCache, id, d);
      },
      onCommentSubmitted: async (txt) => {
        const postRes = await api("POST", `/api/site/works/${encodeURIComponent(id)}/comments`, { text: txt }, { skipAuthGate: true });
        if (modal.isClosed()) return;
        if (Array.isArray(postRes?.comments)) {
          w.comments = postRes.comments;
          w.commentCount = Number(postRes.commentCount ?? postRes.comments.length);
          lruSet(workDetailCache, id, d);
          drawWorkComments(w.comments, w.commentCount);
        } else {
          const added = postRes?.comment && typeof postRes.comment === "object"
            ? postRes.comment
            : { name: getCurrentUsername() || "我", text: txt, time: "刚刚" };
          w.comments = [...(Array.isArray(w.comments) ? w.comments : []), added];
          w.commentCount = Math.max(w.comments.length, Number(w.commentCount ?? 0) + 1);
          lruSet(workDetailCache, id, d);
          drawWorkComments(w.comments, w.commentCount);
          void fetchWorkDetail(id, { force: true })
            .then((fresh) => {
              if (modal.isClosed()) return;
              const fw = fresh?.work || fresh;
              if (fw && Array.isArray(fw.comments)) {
                w.comments = fw.comments;
                w.commentCount = Number(fw.commentCount ?? fw.comments.length);
                lruSet(workDetailCache, id, fresh);
                drawWorkComments(w.comments, w.commentCount);
              }
            })
            .catch(() => {});
        }
        try {
          commentsSection.scrollIntoView({ block: "end", behavior: prefersReducedMotion() ? "auto" : "smooth" });
        } catch {}
      },
    });
    modal.setFooter([socialBar]);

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
    const loadingCol = el("div", { class: "hqm-content col" },
      el("div", { class: "hqm-editorial-head" },
        el("h2", { class: "hqm-editorial-title", id: modal.titleId }, opts.title || "作品详情与做同款")
      ),
      buildSideSkeleton()
    );
    modal.sideBody.appendChild(loadingCol);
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
      modal.sideBody.appendChild(el("div", { class: "hqm-content col" },
        el("div", { class: "hqm-editorial-head" },
          el("h2", { class: "hqm-editorial-title", id: modal.titleId }, opts.title || "作品详情")
        ),
        el("div", { class: "hqm-error-card col" },
          el("p", { class: "muted", style: { margin: 0 } }, `暂时无法获取作品详情：${e?.message || "网络异常"}`),
          el("div", { class: "row", style: { gap: "8px", flexWrap: "wrap" } }, ...errActions)
        )
      ));
    }
  };

  void loadWork();
}

export async function openInspirationRemixModal(inspId, ctx, opts = {}) {
  const id = String(inspId || "").trim();
  if (!id) return;

  const initialSiteBase = opts.siteBase || "https://handraw-style.com";
  const initialWebHref = opts.href || `${initialSiteBase.replace(/\/+$/, "")}/?view=inspirations&id=${encodeURIComponent(id)}`;
  const modal = createQuickModalShell({
    originEl: opts.originEl,
    previewImgUrl: opts.previewImgUrl,
    aspectRatio: opts.aspectRatio,
    image: opts.image || "",
    siteBase: initialSiteBase,
    title: opts.title || "社区灵感详情",
    author: opts.author || "",
    authorKey: opts.authorKey || "",
    authorAvatar: opts.authorAvatar || "",
    webHref: initialWebHref,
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
    const authorDisplayName = item.authorName || item.author_name || item.author || item.sourceAuthor || opts.author || "匿名创作者";
    const authorUsername = item.authorUsername || item.author_username || item.username || item.author || opts.authorKey || "";
    const authorAvatar = item.authorAvatar || item.author_avatar || item.avatar || item.avatarUrl || opts.authorAvatar || "";
    const price = Number(item.price || 0);
    const locked = Boolean(item.promptLocked);
    const promptTxt = item.prompt || "";
    const promptZh = item.promptZh || "";
    const slots = Array.isArray(item.slots) ? item.slots : [];
    const tags = Array.isArray(item.tags) ? item.tags : [];
    const inspRecipe = item.recipe && typeof item.recipe === "object" ? item.recipe : {};
    const inspStyleRawList = Array.isArray(inspRecipe.styleIds)
      ? inspRecipe.styleIds
      : (Array.isArray(inspRecipe.styles) ? inspRecipe.styles : []);
    const inspStylesNorm = [];
    for (const rawSt of [item.suggestedStyle, ...inspStyleRawList]) {
      const norm = normalizeRecipeEntry(rawSt);
      if (norm && !inspStylesNorm.some((x) => x.code.toUpperCase() === norm.code.toUpperCase())) {
        inspStylesNorm.push(norm);
      }
    }
    const inspStyle1Entry = inspStylesNorm[0] || null;
    const inspStyle2Entry = inspStylesNorm[1] || null;
    const inspLayoutEntry = normalizeRecipeEntry(inspRecipe.layoutId ?? inspRecipe.layout_id ?? inspRecipe.layout);
    const inspColorEntry = normalizeRecipeEntry((Array.isArray(inspRecipe.colors) ? inspRecipe.colors[0] : null) ?? inspRecipe.color ?? inspRecipe.colorId);
    const inspToneEntry = normalizeRecipeEntry((Array.isArray(inspRecipe.tones) ? inspRecipe.tones[0] : null) ?? inspRecipe.tone ?? inspRecipe.toneId);
    const suggestedStyle = inspStyle1Entry?.code || "";
    const inspRecipeParams = [
      inspStyle1Entry ? { kind: "style", entry: inspStyle1Entry } : null,
      inspStyle2Entry ? { kind: "style2", entry: inspStyle2Entry } : null,
      inspLayoutEntry ? { kind: "layout", entry: inspLayoutEntry } : null,
      inspColorEntry ? { kind: "color", entry: inspColorEntry } : null,
      inspToneEntry ? { kind: "tone", entry: inspToneEntry } : null,
    ].filter(Boolean);
    const unlockCount = Number(item.unlockCount ?? item.unlock_count ?? 0);
    const forkCount = Number(item.forkCount ?? item.fork_count ?? 0);
    const publishedTime = formatModalTime(item.publishedAtMs || item.published_at_ms || item.publishedAt || item.createdAtMs || item.createdAt || opts.publishedAtMs);
    const webHref = opts.href || `${siteBase.replace(/\/+$/, "")}/?view=inspirations&id=${encodeURIComponent(id)}`;

    modal.setAuthorHeader({
      authorName: authorDisplayName,
      authorUsername,
      authorAvatar,
      siteBase,
      webHref,
      initialFollowing: typeof item.authorFollowing === "boolean" ? item.authorFollowing : null,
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

    const isHidden = Boolean(item.hidden);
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
          pulseAnchor(hideActionBtn, nextHidden ? "muted" : "ink");
          renderDetail(d, { preserveScroll: true });
          opts.onHiddenChanged?.(id, nextHidden);
        } catch (err) {
          hideActionBtn.disabled = false;
          toast(err?.message || "操作失败");
        }
      },
    }, isHidden ? "取消屏蔽" : "屏蔽此图");

    const unlockHookArea = el("div", { class: "col", style: { gap: "8px" } });
    let creationAndPromptSection = null;

    if (locked) {
      const attemptInspUnlock = async (allowCashCover = false) => {
        if (!isLoggedIn()) {
          const ok = await ensureModalAuth();
          if (!ok || modal.isClosed()) return;
        }
        unlockBtn.disabled = true;
        unlockBtn.textContent = allowCashCover ? "正在使用现金补足并解锁…" : "正在解锁…";
        try {
          const payload = allowCashCover ? { allowCashCover: true } : {};
          const uRes = await api("POST", `/api/site/inspirations/${encodeURIComponent(id)}/unlock`, payload, { skipAuthGate: true });
          notifyBalanceUpdated({ source: "inspiration_unlock", id });
          ctx.refreshTopbar?.();
          toast(allowCashCover ? "解锁成功！已补足差额并解锁完整提示词" : `已消耗 ${price} 积分解锁完整提示词！`);
          const refreshed = uRes.inspiration
            ? { ...d, inspiration: uRes.inspiration }
            : await fetchInspirationDetail(id, { force: true });
          lruSet(inspDetailCache, id, refreshed);
          renderDetail(refreshed, { preserveScroll: true });
          opts.onUnlocked?.(refreshed);
        } catch (err) {
          if (modal.isClosed()) return;
          unlockBtn.disabled = false;
          unlockBtn.textContent = `🔓 消耗 ${price} 积分解锁完整提示词并做同款`;
          if (isAuthCanceledError(err)) return;
          const msg = err?.message || "解锁失败";
          if (err?.status === 402 || err?.code === "insufficient_credits" || /积分不足|insufficient/i.test(msg)) {
            renderInsufficientCreditsBanner({
              host: unlockHookArea,
              price,
              kindLabel: "灵感提示词",
              err,
              siteBase,
              onCashCover: () => attemptInspUnlock(true),
              onRetryUnlock: () => attemptInspUnlock(false),
              onEarnPoints: () => navigateAway("inspirations", { tab: "vault" }),
              isClosed: () => modal.isClosed(),
            });
          } else if (isAuthRequiredError(err)) {
            setAuthState({ loggedIn: false });
            void openAuthPromptModal({ mode: "welcome", allowByok: false });
          } else {
            toast(msg);
          }
        }
      };
      const unlockBtn = el("button", {
        type: "button",
        class: "btn btn-primary hqm-action-primary",
        onClick: () => { void attemptInspUnlock(false); },
      }, `🔓 消耗 ${price} 积分解锁完整提示词并做同款`);

      const refSummary = item.refSummary && typeof item.refSummary === "object" ? item.refSummary : { total: 0 };
      const refTotal = Number(refSummary.total || 0);
      const refLabels = Array.isArray(refSummary.labels) ? refSummary.labels : [];
      creationAndPromptSection = el("div", { class: "insp-locked-box col" },
        el("div", { class: "row", style: { justifyContent: "space-between", gap: "8px" } },
          el("strong", null, `🔒 完整提示词${refTotal > 0 ? "、参考图" : ""}与可替换模板已锁定`),
          el("span", { class: "badge badge-accent" }, `${price} 积分`)
        ),
        refTotal > 0 ? el("div", { class: "muted", style: { fontSize: "12px", padding: "6px 8px", borderRadius: "8px", background: "var(--surface-2)" } },
          `🖼 含 ${refTotal} 项配套参考图（${refLabels.join(" / ") || "参考图"}），解锁后可查看并一键还原做同款`
        ) : null,
        el("div", { class: "insp-locked-preview" }, item.promptPreview || "解锁后可查看完整双语提示词、替换变量槽位并一键做同款…"),
        unlockBtn,
        el("div", { class: "hqm-action-row" }, hideActionBtn),
        el("span", { class: "muted", style: { fontSize: "11.5px" } }, "注：积分仅用于解锁社区提示词、付费画风与收费贴，不可兑换生图额度；作者将获得 80% 积分分成。"),
        unlockHookArea
      );
    } else {
      updatePromptDisplay();
      const langToggle = promptZh && promptTxt && promptZh !== promptTxt
        ? el("button", {
            type: "button",
            class: "hqm-head-pill",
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
              sourceAuthor: authorDisplayName,
              recipe: item.recipe || {},
              refSpecs: Array.isArray(item.refSpecs) ? item.refSpecs : [],
              suggestedStyle,
            });
            saveBtn.textContent = "★ 已收进本地灵感库";
            inkFeedback("已保存到本地灵感库", { anchor: saveBtn, icon: "heart", tone: "seal" });
          } catch (e) {
            saveBtn.disabled = false;
            if (!isAuthCanceledError(e)) toast(e?.message || "保存失败");
          }
        },
      }, "★ 收进本地灵感库");

      const unlockedRefSpecs = Array.isArray(item.refSpecs) ? item.refSpecs : [];
      const refSpecsSection = unlockedRefSpecs.length
        ? el("div", { class: "col", style: { gap: "6px", padding: "10px 12px", borderRadius: "10px", border: "1px solid var(--line)", background: "var(--paper)" } },
            el("strong", { style: { fontSize: "12.5px" } }, `🖼 配套参考图（共 ${unlockedRefSpecs.length} 项 · 点「做同款」自动还原）`),
            el("div", { style: { display: "grid", gridTemplateColumns: "repeat(auto-fill, minmax(110px, 1fr))", gap: "8px" } },
              ...unlockedRefSpecs.map((rf, i) => {
                const idx = Number(rf?.index || (i + 1));
                if (rf?.source === "gallery") {
                  return el("div", { style: { padding: "8px", borderRadius: "8px", border: "1px solid var(--line)", background: "var(--surface)", display: "flex", flexDirection: "column", gap: "3px" } },
                    el("span", { style: { fontSize: "11px", color: "var(--accent)", fontWeight: "600" } }, `图 ${idx} · ${galleryLabelOf(rf.galleryId)}`),
                    el("span", { style: { fontSize: "12px", wordBreak: "break-word" } }, rf.label || rf.itemId || ""),
                    el("span", { class: "muted mono", style: { fontSize: "10.5px" } }, `${rf.itemId || ""}${rf.variant ? ` · ${rf.variant}` : ""}`)
                  );
                }
                const refAbsUrl = absSiteUrl(rf?.url || "", siteBase);
                return el("div", { style: { borderRadius: "8px", overflow: "hidden", border: "1px solid var(--line)", background: "var(--surface)", display: "flex", flexDirection: "column" } },
                  refAbsUrl ? bindRemoteImgRetry(el("img", { src: remoteThumb(refAbsUrl, 240), alt: rf?.label || `参考图 ${idx}`, style: { width: "100%", aspectRatio: "1/1", objectFit: "cover", display: "block" }, loading: "lazy" })) : null,
                  el("div", { style: { padding: "5px 7px", fontSize: "11.5px", whiteSpace: "nowrap", overflow: "hidden", textOverflow: "ellipsis" } }, `图 ${idx} · ${rf?.label || "参考垫图"}`)
                );
              })
            )
          )
        : null;

      const remixGoBtn = el("button", {
        type: "button",
        class: "btn btn-primary hqm-action-primary",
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
          if (modal.isClosed()) return;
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

      creationAndPromptSection = el("div", { class: "col", style: { gap: "11px" } },
        el("div", { class: "hqm-creation-bar" },
          remixGoBtn,
          el("div", { class: "hqm-action-row" }, saveBtn, hideActionBtn)
        ),
        slotsBox,
        refSpecsSection,
        el("div", { class: "insp-prompt-box hqm-prompt-card" },
          el("div", { class: "hqm-prompt-head" },
            el("strong", { class: "hqm-prompt-label" }, price > 0 ? "✨ 创作提示词（已解锁）" : "✨ 创作提示词"),
            el("div", { class: "row", style: { gap: "6px" } },
              langToggle,
              el("button", {
                type: "button",
                class: "hqm-head-pill",
                onClick: async (ev) => {
                  const ok = await copyText(promptDisplay.textContent);
                  if (ok) {
                    pulseAnchor(ev.currentTarget, "ink");
                    toast("提示词已复制");
                  } else {
                    toast("复制失败");
                  }
                },
              }, "📋 复制提示词")
            )
          ),
          promptDisplay
        )
      );
    }

    // Comments block (commenting auto-syncs the inspiration into forum 'prompts' board #83 / web#502)
    const commentCountSpan = el("span", { class: "hqm-comments-count" }, "");
    const forumLinkWrap = el("span", null);
    const commentListEl = el("div", { class: "insp-comment-list hqm-comment-list" },
      el("div", { class: "hqm-comments-empty" }, "正在加载评论…")
    );

    const renderForumLink = (tid) => {
      clear(forumLinkWrap);
      if (tid) {
        const fUrl = `${siteBase.replace(/\/+$/, "")}/forum/?view=topic&id=${encodeURIComponent(tid)}`;
        forumLinkWrap.appendChild(el("button", {
          type: "button",
          class: "hqm-head-pill",
          onClick: () => openURL(fUrl),
        }, "论坛讨论 ↗"));
      } else {
        forumLinkWrap.appendChild(el("span", { class: "muted", style: { fontSize: "11px" } }, "评论自动同步至论坛"));
      }
    };
    renderForumLink(item.topicId || "");

    const drawComments = (items, total, tid) => {
      commentCountSpan.textContent = total > 0 ? `(${total})` : "";
      if (tid) renderForumLink(tid);
      clear(commentListEl);
      if (!items || !items.length) {
        commentListEl.appendChild(el("div", { class: "hqm-comments-empty" }, "还没有评论，夸夸作者或聊聊创作思路吧～（评论后自动同步至论坛「贴图与提示词」板块）"));
        return;
      }
      items.forEach((c) => commentListEl.appendChild(buildCommentRowNode(c, siteBase)));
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
        commentListEl.appendChild(el("div", { class: "hqm-comments-empty" }, "暂无法加载评论"));
      }
    };
    void loadComments();

    const commentsSection = el("section", { class: "hqm-comments-section", "aria-label": "灵感评论" },
      el("div", { class: "hqm-comments-head" },
        el("div", { class: "row", style: { gap: "6px", alignItems: "center" } },
          el("strong", { class: "hqm-comments-title" }, "💬 评论"),
          commentCountSpan
        ),
        forumLinkWrap
      ),
      commentListEl
    );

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

    const metaParts = [
      publishedTime,
      mediaUrls.length > 1 ? `共 ${mediaUrls.length} 张` : "",
      price > 0 ? `${price} 积分解锁` : "免费灵感",
      unlockCount > 0 ? `${unlockCount} 人已解锁` : "",
      forkCount > 0 ? `${forkCount} 人做过同款` : "",
    ].filter(Boolean);

    const pills = [
      item.sourceChannel === "x" ? el("span", { class: "badge" }, "来自 X") : null,
      ...tags.map((t) => el("span", { class: "hqm-code-pill" }, `#${t}`)),
    ].filter(Boolean);

    modal.hideParamTip();
    clear(modal.sideBody);
    const contentCol = el("div", { class: "hqm-content col" });
    if (hiddenBanner) contentCol.appendChild(hiddenBanner);

    contentCol.appendChild(el("div", { class: "hqm-editorial-head" },
      el("div", { class: "hqm-editorial-title-row" },
        el("h2", { class: "hqm-editorial-title", id: modal.titleId }, title),
        item.isNsfw ? el("span", { class: "badge badge-nsfw" }, "18+") : null
      ),
      metaParts.length ? el("div", { class: "hqm-meta-line" }, metaParts.join(" · ")) : null
    ));

    if (item.notes) {
      contentCol.appendChild(el("p", { class: "hqm-notes" }, String(item.notes)));
    }
    if (!locked && inspRecipeParams.length) {
      const paramStrip = buildRecipeParamStrip({
        params: inspRecipeParams,
        linkedResources: item.linkedResources,
        siteBase,
        modal,
      });
      if (paramStrip) contentCol.appendChild(paramStrip);
    }
    if (pills.length) {
      contentCol.appendChild(el("div", { class: "hqm-pill-row" }, ...pills));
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
    if (creationAndPromptSection) contentCol.appendChild(creationAndPromptSection);
    contentCol.appendChild(commentsSection);
    modal.sideBody.appendChild(contentCol);

    // Sticky Bottom Social Interaction Bar
    const socialBar = createSocialFooter({
      kind: "inspiration",
      id,
      title,
      webHref,
      initialLiked: Boolean(item.liked),
      initialLikes: Number(item.likes ?? item.likeCount ?? item.like_count ?? opts.likes ?? 0),
      initialCollected: Boolean(item.collected ?? item.favorited),
      initialFavorites: Number(item.favorites ?? item.favoriteCount ?? item.favorite_count ?? opts.favorites ?? 0),
      isModalClosed: () => modal.isClosed(),
      onSocialMutated: ({ liked, likes, collected, favorites }) => {
        item.liked = liked;
        item.likes = likes;
        item.likeCount = likes;
        item.collected = collected;
        item.favorited = collected;
        item.favorites = favorites;
        item.favoriteCount = favorites;
        lruSet(inspDetailCache, id, d);
      },
      onCommentSubmitted: async (txt) => {
        const postRes = await api("POST", `/api/site/inspirations/${encodeURIComponent(id)}/comments`, { text: txt }, { skipAuthGate: true });
        if (postRes?.topicId) {
          item.topicId = postRes.topicId;
        }
        if (typeof item.commentCount === "number") {
          item.commentCount += 1;
        }
        lruSet(inspDetailCache, id, d);
        if (modal.isClosed()) return;
        await loadComments({ force: true });
        try {
          commentsSection.scrollIntoView({ block: "end", behavior: prefersReducedMotion() ? "auto" : "smooth" });
        } catch {}
      },
    });
    modal.setFooter([socialBar]);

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
    modal.sideBody.appendChild(el("div", { class: "hqm-content col" },
      el("div", { class: "hqm-editorial-head" },
        el("h2", { class: "hqm-editorial-title", id: modal.titleId }, opts.title || "社区灵感详情")
      ),
      buildSideSkeleton()
    ));
    modal.setFooter([]);
    try {
      const detail = await fetchInspirationDetail(id, { force });
      if (modal.isClosed()) return;
      renderDetail(detail);
    } catch (e) {
      if (modal.isClosed()) return;
      clear(modal.sideBody);
      modal.sideBody.appendChild(el("div", { class: "hqm-content col" },
        el("div", { class: "hqm-editorial-head" },
          el("h2", { class: "hqm-editorial-title", id: modal.titleId }, opts.title || "社区灵感详情")
        ),
        el("div", { class: "hqm-error-card col" },
          el("p", { class: "muted", style: { margin: 0 } }, `加载失败：${e?.message || "网络异常"}`),
          el("div", { class: "row", style: { gap: "8px" } },
            el("button", {
              type: "button",
              class: "btn btn-sm",
              onClick: () => void loadInsp({ force: true }),
            }, "重试")
          )
        )
      ));
    }
  };

  void loadInsp();
}
