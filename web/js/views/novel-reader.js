import { markReaderAssets } from "./reader-assets.js";
import { api, clear, copyText, el, inkFeedback, toast } from "../api.js";

import { detectDraftFormat, draftLengthLabel, extractVoiceoverScript, formatMeta, isScriptLikeText, spokenLength } from "./novel-voiceover.js";

export function renderProseParagraphs(text, emptyHint = "暂无内容") {
  const wrap = el("div", { class: "nsr-prose" });
  const raw = String(text || "").replace(/\r\n/g, "\n").trim();
  if (!raw) {
    wrap.appendChild(el("div", { class: "nsr-empty muted" }, emptyHint));
    return wrap;
  }
  const lines = raw.split("\n");
  const isScript = isScriptLikeText(raw);
  if (isScript) wrap.classList.add("is-script");
  let shotIdx = 0;
  let inCastBlock = false;
  for (const [line, ln] of lines.entries()) {
    const tr = ln.trim();
    if (!tr) {
      inCastBlock = false;
      continue;
    }
    if (/^---+$/.test(tr)) {
      inCastBlock = false;
      wrap.appendChild(el("hr", { class: "nsr-hr" }));
    } else if (/^#{1,3}\s+/.test(tr)) {
      inCastBlock = false;
      wrap.appendChild(el("h3", { class: isScript ? "nsr-scene-head" : "nsr-h" }, tr.replace(/^#{1,3}\s+/, "")));
    } else if (isScript && /^\d+-\d+\s+\S+\s+(?:内|外|内外)(?:\s|$)/.test(tr)) {
      inCastBlock = false;
      wrap.appendChild(el("h3", { class: "nsr-scene-head" }, tr));
    } else if (isScript && /^人物[：:]/.test(tr)) {
      const rest = tr.replace(/^人物[：:]\s*/, "");
      inCastBlock = rest === "";
      wrap.appendChild(el("div", { class: "nsr-cast-line" }, tr));
    } else if (isScript && /^(?:\[场景\]|场景)[：:\s]/.test(tr)) {
      inCastBlock = false;
      wrap.appendChild(el("div", { class: "nsr-scene-desc" },
        el("span", { class: "nsr-scene-desc-tag" }, "场景"),
        el("span", null, tr.replace(/^(?:\[场景\]|场景)[：:\s]*/, ""))
      ));
    } else if (isScript && /^\[画面\][：:\s]*/.test(tr)) {
      inCastBlock = false;
      shotIdx += 1;
      const num = String(shotIdx).padStart(2, "0");
      wrap.appendChild(el("div", { class: "nsr-shot-line" },
        el("span", { class: "nsr-shot-tag mono" }, `画面 ${num}`),
        el("span", null, tr.replace(/^\[画面\][：:\s]*/, ""))
      ));
    } else if (isScript && /^\[旁白\][：:\s]*/.test(tr)) {
      inCastBlock = false;
      wrap.appendChild(el("div", { class: "nsr-tag-line is-narration" },
        el("span", { class: "nsr-tag-pill is-narration" }, "旁白"),
        el("span", null, tr.replace(/^\[旁白\][：:\s]*/, ""))
      ));
    } else if (isScript && /^\[(OS|VO|SFX|画面文字|连续性|转场)\]/i.test(tr)) {
      inCastBlock = false;
      const m = tr.match(/^\[([^\]]+)\][：:\s]*(.*)$/);
      const key = m[1].toUpperCase();
      const cls = key === "VO" ? "is-vo" : (key === "OS" ? "is-os" : (key === "SFX" ? "is-sfx" : ""));
      wrap.appendChild(el("div", { class: `nsr-tag-line ${cls}`.trim() },
        el("span", { class: `nsr-tag-pill ${cls}`.trim() }, `[${m[1]}]`),
        el("span", null, m[2])
      ));
    } else if (isScript && /^△\s*/.test(tr)) {
      inCastBlock = false;
      wrap.appendChild(el("div", { class: "nsr-scene-desc" },
        el("span", { class: "nsr-scene-desc-tag" }, "△ 环境"),
        el("span", null, tr.replace(/^△\s*/, ""))
      ));
    } else if (isScript && /^▲\s*/.test(tr)) {
      inCastBlock = false;
      wrap.appendChild(el("div", { class: "nsr-action-line is-triangle-action" },
        el("span", { class: "nsr-tri-mark", "aria-hidden": "true" }, "▲"),
        el("span", null, tr.replace(/^▲\s*/, ""))
      ));
    } else if (isScript && /^【(音效|字幕|闪回|切至)】/.test(tr)) {
      inCastBlock = false;
      const tm = tr.match(/^【([^】]+)】[：:\s]*(.*)$/);
      const tag = tm[1];
      const cls = tag === "音效" ? "is-sfx" : "";
      wrap.appendChild(el("div", { class: `nsr-tag-line ${cls}`.trim() },
        el("span", { class: `nsr-tag-pill ${cls}`.trim() }, `【${tag}】`),
        el("span", null, tm[2])
      ));
    } else if (isScript && inCastBlock && !/^[^\s：:「“（(，。！？；、]{1,16}\s*[：:]/.test(tr)) {
      wrap.appendChild(el("div", { class: "nsr-cast-line is-cast-entry" }, tr));
    } else if (isScript) {
      inCastBlock = false;
      const triOS = tr.match(/^([^\s：:「“（(，。！？；、]{1,16})\s*OS[：:]\s*(.+)$/);
      if (triOS) {
        wrap.appendChild(el("div", { class: "nsr-tag-line is-vo" },
          el("span", { class: "nsr-tag-pill is-vo" }, `${triOS[1]} · OS`),
          el("span", null, triOS[2])
        ));
      } else {
        const dm = tr.match(/^([^\s：:「“（(，。！？；、]{1,16}(?:（[^）]{0,24}）)?)[：:]\s*(.+)$/);
        if (dm) {
          wrap.appendChild(el("div", { class: "nsr-dial-line" },
            el("span", { class: "nsr-speaker" }, `${dm[1]}：`),
            el("span", null, dm[2])
          ));
        } else {
          wrap.appendChild(el("div", { class: "nsr-action-line" }, tr));
        }
      }
    } else {
      wrap.appendChild(el("p", null, tr));
    }
    // Anchor reader edits to manuscript lines, not generated shot numbers.
    wrap.lastElementChild.dataset.sourceLine = String(line + 1);
  }
  return wrap;
}

/**
 * Immersive reader supporting Original (read-only by default), Adaptation, and Side-by-Side modes (#661).
 */
export function renderNovelReader(host, {
  projectDir,
  assetKit = null,
  chapterData, // response from GET /api/novel-studio/chapter/read
  chapterIndex = 0,
  totalChapters = 0,
  mode = "original", // original | adaptation | split
  prefs = { fontSize: 17, lineHeight: "1.9", width: "medium", theme: "paper" },
  onModeChange = null,
  onPrefsChange = null,
  onPrev = null,
  onNext = null,
  onGoRewrite = null,
  onTurnComic = null,
  onOriginalSaved = null,
  onImportNovel = null,
} = {}) {
  clear(host);
  if (!chapterData) {
    const isNoChapters = totalChapters <= 0;
    host.appendChild(el("div", { class: "ns-empty-stage" },
      el("div", { class: "ns-empty-import-card" },
        el("div", { style: { fontSize: "40px", lineHeight: "1" } }, "📖"),
        el("h3", { style: { margin: 0, fontSize: "18px" } }, isNoChapters ? "还没有导入小说" : "请从左侧目录选择一章开始阅读"),
        el("p", { class: "muted", style: { margin: 0, fontSize: "13px", lineHeight: "1.65", maxWidth: "460px", textAlign: "center" } },
          isNoChapters
            ? "点击下方按钮导入本地小说文件（TXT / Markdown / DOCX / EPUB）或直接粘贴原文，自动智能分卷拆章。"
            : "支持原作、改写稿与左右对照三种模式；超长网文可直接流式阅读，无需提前解压文件。"
        ),
        isNoChapters && typeof onImportNovel === "function"
          ? el("button", { type: "button", class: "btn btn-primary ns-import-hero-btn", onClick: () => onImportNovel() }, "📖 导入小说")
          : null
      )
    ));
    return () => {};
  }

  let curMode = mode || "original";
  let curPrefs = { fontSize: 17, lineHeight: "1.9", width: "medium", theme: "paper", ...prefs };
  let editingOriginal = false;
  let origDraft = chapterData.original || "";
  let savingOrig = false;
  let prefsOpen = false;

  const root = el("div", { class: `nsr-shell theme-${curPrefs.theme || "paper"}` });
  host.appendChild(root);

  const onKeydown = (e) => {
    if (e.isComposing || e.keyCode === 229) return;
    if (editingOriginal) return;
    if (e.altKey && e.key === "ArrowLeft") { e.preventDefault(); onPrev?.(); }
    else if (e.altKey && e.key === "ArrowRight") { e.preventDefault(); onNext?.(); }
  };
  window.addEventListener("keydown", onKeydown);

  async function saveOriginalEdit() {
    if (savingOrig) return;
    savingOrig = true;
    paint();
    try {
      const res = await api("PUT", "/api/novel-studio/chapter/original", {
        dir: projectDir,
        key: chapterData.key,
        title: chapterData.title,
        content: origDraft,
      });
      chapterData.original = origDraft;
      chapterData.materialized = true;
      if (res?.key) chapterData.key = res.key;
      editingOriginal = false;
      inkFeedback("已保存修订", { tone: "seal" });
      onOriginalSaved?.(res);
    } catch (e) {
      toast(e?.message || "保存原作失败", { type: "error" });
    } finally {
      savingOrig = false;
      paint();
    }
  }

  function updatePrefs(patch) {
    curPrefs = { ...curPrefs, ...patch };
    root.className = `nsr-shell theme-${curPrefs.theme || "paper"}`;
    onPrefsChange?.(curPrefs);
    paint();
  }

  let unmark;
  let enabled = localStorage.getItem("handraw.reader.markAssets") !== "off";
  function annotate() {
    unmark?.();
    const scroll = root.querySelector(".nsr-scroll");
    const toggle = root.querySelector(".nsr-mark-toggle");
    toggle.hidden = !assetKit || editingOriginal;
    toggle.setAttribute("aria-pressed", String(enabled));
    unmark = enabled && assetKit && !editingOriginal ? markReaderAssets(scroll, assetKit, chapterData, projectDir, curMode) : null;
  }

  function paint() {
    unmark?.();
    unmark = null;
    clear(root);
    const hasAdapt = Boolean((chapterData.adaptationText || "").trim());
    const pct = totalChapters > 0 ? Math.round(((chapterIndex + 1) / totalChapters) * 100) : 0;

    const modeTabs = [
      ["original", "原作"],
      ["adaptation", hasAdapt ? "改写稿" : "改写稿（空）"],
      ["split", "左右对照"],
    ].map(([id, label]) => el("button", {
      type: "button",
      class: "btn btn-sm" + (curMode === id ? " btn-primary" : ""),
      onClick: () => { curMode = id; editingOriginal = false; onModeChange?.(id); paint(); },
    }, label));

    const prefsBtn = el("button", {
      type: "button",
      class: "btn btn-sm",
      title: "调整字号、行距、版心与背景色",
      onClick: () => { prefsOpen = !prefsOpen; paint(); },
    }, "Aa 排版");

    const topbar = el("div", { class: "nsr-topbar" },
      el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } },
        ...modeTabs,
        el("span", { class: "muted", style: { fontSize: "12px", marginLeft: "6px" } },
          totalChapters > 0 ? `第 ${chapterIndex + 1} / ${totalChapters} 章 (${pct}%)` : ""
        ),
        !chapterData.materialized ? el("span", { class: "ani-info-chip", title: "从原书索引直接流式读取，未在硬盘生成独立 .md" }, "免提取直读") : null,
        (chapterData.sourceChapters?.length || 0) > 1 ? el("span", { class: "ani-info-chip" }, `合集（${chapterData.sourceChapters.length} 章）`) : null
      ),
      el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } },
        el("button", {
          type: "button", class: "btn btn-sm nsr-mark-toggle", title: "标出正文中的资产，悬停查看设定",
          onClick: () => {
            enabled = !enabled;
            localStorage.setItem("handraw.reader.markAssets", enabled ? "on" : "off");
            annotate();
          },
        }, "资产标注"),
        prefsBtn,
        curMode !== "adaptation" && (chapterData.sourceChapters?.length || 0) <= 1 ? (
          editingOriginal
            ? el("div", { class: "row", style: { gap: "4px" } },
                el("button", { type: "button", class: "btn btn-sm", onClick: () => { editingOriginal = false; origDraft = chapterData.original || ""; paint(); } }, "取消"),
                el("button", { type: "button", class: "btn btn-sm btn-primary", disabled: savingOrig, onClick: () => void saveOriginalEdit() }, savingOrig ? "保存中…" : "💾 保存原作")
              )
            : el("button", { type: "button", class: "btn btn-sm", title: "原作默认只读，解锁后可修改错别字", onClick: () => { editingOriginal = true; origDraft = chapterData.original || ""; paint(); } }, "🔓 编辑原作")
        ) : null,
        curMode !== "original" && isScriptLikeText(chapterData.adaptationText) ? (() => {
          const fm = formatMeta(detectDraftFormat(chapterData.adaptationText, chapterData.adaptationFormat));
          return el("button", {
            type: "button",
            class: "btn btn-sm",
            title: fm.copyTitle,
            onClick: async () => {
              const vo = extractVoiceoverScript(chapterData.adaptationText);
              if (!vo) { toast("没有可复制的口播内容", { type: "warn" }); return; }
              await copyText(vo);
              inkFeedback(`已复制${fm.id === "promo_script" ? "口播稿" : "台词稿"}（${spokenLength(vo)} 字）`, { icon: "copy" });
            },
          }, fm.copyLabel);
        })() : null,
        el("button", { type: "button", class: "btn btn-sm", onClick: () => onGoRewrite?.() }, "✍️ 改写本章"),
        el("button", { type: "button", class: "btn btn-sm btn-primary", "data-make-comic": "1", onClick: () => onTurnComic?.() }, "🎬 分镜生图")
      )
    );

    const prefsBar = prefsOpen ? el("div", { class: "nsr-prefs-bar" },
      el("div", { class: "row", style: { gap: "6px", alignItems: "center" } },
        el("span", { class: "muted", style: { fontSize: "12px" } }, "字号"),
        el("button", { type: "button", class: "btn btn-sm", onClick: () => updatePrefs({ fontSize: Math.max(14, (curPrefs.fontSize || 17) - 1) }) }, "A-"),
        el("span", { class: "mono", style: { fontSize: "12px", minWidth: "34px", textAlign: "center" } }, `${curPrefs.fontSize}px`),
        el("button", { type: "button", class: "btn btn-sm", onClick: () => updatePrefs({ fontSize: Math.min(24, (curPrefs.fontSize || 17) + 1) }) }, "A+")
      ),
      el("div", { class: "row", style: { gap: "4px", alignItems: "center" } },
        el("span", { class: "muted", style: { fontSize: "12px" } }, "行距"),
        ...["1.65", "1.9", "2.15"].map((lh) => el("button", {
          type: "button",
          class: "btn btn-sm" + (String(curPrefs.lineHeight) === lh ? " btn-primary" : ""),
          onClick: () => updatePrefs({ lineHeight: lh }),
        }, lh))
      ),
      el("div", { class: "row", style: { gap: "4px", alignItems: "center" } },
        el("span", { class: "muted", style: { fontSize: "12px" } }, "版心"),
        ...[["narrow", "窄"], ["medium", "中"], ["wide", "宽"]].map(([w, lbl]) => el("button", {
          type: "button",
          class: "btn btn-sm" + (curPrefs.width === w ? " btn-primary" : ""),
          onClick: () => updatePrefs({ width: w }),
        }, lbl))
      ),
      el("div", { class: "row", style: { gap: "4px", alignItems: "center" } },
        el("span", { class: "muted", style: { fontSize: "12px" } }, "纸色"),
        ...[["paper", "米白"], ["green", "护眼"], ["dark", "夜读"]].map(([th, lbl]) => el("button", {
          type: "button",
          class: "btn btn-sm" + (curPrefs.theme === th ? " btn-primary" : ""),
          onClick: () => updatePrefs({ theme: th }),
        }, lbl))
      )
    ) : null;

    const widthPx = curPrefs.width === "narrow" ? "620px" : (curPrefs.width === "wide" ? "920px" : "760px");
    const proseStyle = {
      fontSize: `${curPrefs.fontSize || 17}px`,
      lineHeight: String(curPrefs.lineHeight || "1.9"),
    };

    const adaptFmt = detectDraftFormat(chapterData.adaptationText, chapterData.adaptationFormat);
    const adaptFmtMeta = formatMeta(adaptFmt);
    const scroll = el("div", { class: "nsr-scroll" });
    if (curMode === "split") {
      const splitGrid = el("div", { class: "nsr-split-grid" },
        el("section", { class: "nsr-col" },
          el("div", { class: "nsr-col-head" }, `原作 · ${chapterData.originalRunes || 0} 字（只读）`),
          el("div", { style: proseStyle }, renderProseParagraphs(chapterData.original))
        ),
        el("section", { class: "nsr-col" },
          el("div", { class: "nsr-col-head" },
            el("span", null, `改写稿（${chapterData.adaptation || ""}）· ${adaptFmtMeta.label} · ${draftLengthLabel(chapterData.adaptationText, adaptFmt)}`),
            !hasAdapt ? el("button", { type: "button", class: "pc-link-btn", onClick: () => onGoRewrite?.() }, "✨ 立即改写 →") : null
          ),
          el("div", { style: proseStyle }, renderProseParagraphs(chapterData.adaptationText, "本章尚未改写，点击「改写本章」即可生成或手动编写。"))
        )
      );
      scroll.appendChild(splitGrid);
    } else {
      const page = el("article", { class: "nsr-page", style: { maxWidth: widthPx } });
      page.appendChild(el("header", { class: "nsr-page-head" },
        el("h1", { class: "nsr-title" }, curMode === "adaptation" ? (chapterData.adaptationTitle || chapterData.title) : chapterData.title),
        el("div", { class: "muted", style: { fontSize: "12px" } },
          curMode === "adaptation"
            ? `改编本：${chapterData.adaptation || ""} · ${adaptFmtMeta.label} · ${draftLengthLabel(chapterData.adaptationText, adaptFmt)}`
            : `原作（只读）· ${chapterData.originalRunes || 0} 字`
        )
      ));
      if (curMode === "original" && editingOriginal) {
        const ta = el("textarea", {
          class: "textarea nsr-orig-editor",
          style: proseStyle,
          rows: "22",
        }, origDraft);
        ta.addEventListener("input", () => { origDraft = ta.value; });
        page.appendChild(ta);
      } else if (curMode === "adaptation" && !hasAdapt) {
        page.appendChild(el("div", { class: "nsr-empty-cta" },
          el("p", { class: "muted" }, "本章在当前改编本下还没有改写稿。"),
          el("button", { type: "button", class: "btn btn-primary", onClick: () => onGoRewrite?.() }, "✍️ 去改写本章")
        ));
      } else {
        const text = curMode === "adaptation" ? chapterData.adaptationText : chapterData.original;
        page.appendChild(el("div", { style: proseStyle }, renderProseParagraphs(text)));
      }
      page.appendChild(el("footer", { class: "nsr-pager" },
        el("button", { type: "button", class: "btn", disabled: !onPrev || chapterIndex <= 0, onClick: () => onPrev?.() }, "← 上一章 (Alt+←)"),
        el("span", { class: "muted", style: { fontSize: "12px" } }, `${chapterIndex + 1} / ${Math.max(1, totalChapters)}`),
        el("button", { type: "button", class: "btn", disabled: !onNext || chapterIndex >= totalChapters - 1, onClick: () => onNext?.() }, "下一章 (Alt+→) →")
      ));
      scroll.appendChild(page);
    }

    root.append(topbar, ...(prefsBar ? [prefsBar] : []), scroll);
    annotate();
  }

  paint();
  const dispose = () => {
    unmark?.();
    window.removeEventListener("keydown", onKeydown);
  };
  dispose.setKit = kit => { assetKit = kit; annotate(); };
  return dispose;
}
