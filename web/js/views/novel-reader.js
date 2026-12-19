import { markReaderAssets } from "./reader-assets.js";
import { api, clear, copyText, el, toast } from "../api.js";

const RE_SCRIPT_LIKE = /(?:^|\n)(?:##\s*(?:场|EP)\d|\d+-\d+\s+(?:日|夜|昼|傍晚|清晨)\s+(?:内|外)|[△▲]\s*|\[(?:场景|画面|旁白)\])/m;

export function isScriptLikeText(text) {
  return RE_SCRIPT_LIKE.test(String(text || "").replace(/\r\n/g, "\n"));
}

/**
 * Extracts only the lines meant to be spoken aloud (narration, VO, OS, dialogue),
 * stripping scene headers, cast lines, [场景], [SFX], and parenthetical action cues.
 */
export function extractVoiceoverScript(text) {
  const raw = String(text || "").replace(/\r\n/g, "\n").trim();
  if (!raw) return "";
  if (!RE_SCRIPT_LIKE.test(raw)) return raw;
  const out = [];
  for (const ln of raw.split("\n")) {
    const tr = ln.trim();
    if (!tr) continue;
    if (/^(?:#{1,3}\s+|---+$|人物[：:]|[△▲【])/.test(tr)) continue;
    if (/^\d+-\d+\s+\S+\s+(?:内|外|内外)/.test(tr)) continue;
    if (/^\[(场景|画面|SFX|画面文字|连续性|转场)\]/i.test(tr)) continue;
    const nar = tr.match(/^\[旁白\][：:\s]*(.+)$/);
    if (nar) { out.push(`旁白：${nar[1].trim()}`); continue; }
    const vo = tr.match(/^\[VO\][：:\s]*(.+)$/i);
    if (vo) { out.push(`VO：${vo[1].trim()}`); continue; }
    const os = tr.match(/^\[OS\][：:\s]*(.+)$/i);
    if (os) {
      const inner = os[1].trim().replace(/^([^\s：:（(]{1,10})\s*（[^）]{0,20}）\s*[：:]/, "$1：");
      out.push(inner);
      continue;
    }
    const dial = tr.match(/^([^\s：:「“（(，。！？；、]{1,8})(?:（[^）]{0,20}）)?(?:\s*OS)?[：:]\s*(.+)$/);
    if (dial) { out.push(`${dial[1]}：${dial[2].trim()}`); continue; }
    out.push(tr);
  }
  return out.join("\n");
}

function renderProseParagraphs(text, emptyHint = "暂无内容") {
  const wrap = el("div", { class: "nsr-prose" });
  const raw = String(text || "").replace(/\r\n/g, "\n").trim();
  if (!raw) {
    wrap.appendChild(el("div", { class: "nsr-empty muted" }, emptyHint));
    return wrap;
  }
  const lines = raw.split("\n");
  const isScript = RE_SCRIPT_LIKE.test(raw);
  if (isScript) wrap.classList.add("is-script");
  let shotIdx = 0;
  for (const ln of lines) {
    const tr = ln.trim();
    if (!tr) continue;
    if (/^---+$/.test(tr)) {
      wrap.appendChild(el("hr", { class: "nsr-hr" }));
    } else if (/^#{1,3}\s+/.test(tr)) {
      wrap.appendChild(el("h3", { class: isScript ? "nsr-scene-head" : "nsr-h" }, tr.replace(/^#{1,3}\s+/, "")));
    } else if (isScript && /^\d+-\d+\s+\S+\s+(?:内|外|内外)/.test(tr)) {
      wrap.appendChild(el("h3", { class: "nsr-scene-head" }, tr));
    } else if (isScript && /^人物[：:]/.test(tr)) {
      wrap.appendChild(el("div", { class: "nsr-cast-line" }, tr));
    } else if (isScript && /^\[场景\][：:\s]*/.test(tr)) {
      wrap.appendChild(el("div", { class: "nsr-scene-desc" },
        el("span", { class: "nsr-scene-desc-tag" }, "场景"),
        el("span", null, tr.replace(/^\[场景\][：:\s]*/, ""))
      ));
    } else if (isScript && /^\[画面\][：:\s]*/.test(tr)) {
      shotIdx += 1;
      const num = String(shotIdx).padStart(2, "0");
      wrap.appendChild(el("div", { class: "nsr-shot-line" },
        el("span", { class: "nsr-shot-tag mono" }, `画面 ${num}`),
        el("span", null, tr.replace(/^\[画面\][：:\s]*/, ""))
      ));
    } else if (isScript && /^\[旁白\][：:\s]*/.test(tr)) {
      wrap.appendChild(el("div", { class: "nsr-tag-line is-narration" },
        el("span", { class: "nsr-tag-pill is-narration" }, "旁白"),
        el("span", null, tr.replace(/^\[旁白\][：:\s]*/, ""))
      ));
    } else if (isScript && /^\[(OS|VO|SFX|画面文字|连续性|转场)\]/i.test(tr)) {
      const m = tr.match(/^\[([^\]]+)\][：:\s]*(.*)$/);
      const key = m[1].toUpperCase();
      const cls = key === "VO" ? "is-vo" : (key === "OS" ? "is-os" : (key === "SFX" ? "is-sfx" : ""));
      wrap.appendChild(el("div", { class: `nsr-tag-line ${cls}`.trim() },
        el("span", { class: `nsr-tag-pill ${cls}`.trim() }, `[${m[1]}]`),
        el("span", null, m[2])
      ));
    } else if (isScript && /^[△▲【]/.test(tr)) {
      wrap.appendChild(el("div", { class: "nsr-action-line" }, tr));
    } else if (isScript) {
      const dm = tr.match(/^([^\s：:「“（(，。！？；、]{1,8}(?:（[^）]{0,20}）)?(?:\s*OS)?)[：:]\s*(.+)$/);
      if (dm) {
        wrap.appendChild(el("div", { class: "nsr-dial-line" },
          el("span", { class: "nsr-speaker" }, `${dm[1]}：`),
          el("span", null, dm[2])
        ));
      } else {
        wrap.appendChild(el("div", { class: "nsr-action-line" }, tr));
      }
    } else {
      wrap.appendChild(el("p", null, tr));
    }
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
} = {}) {
  clear(host);
  if (!chapterData) {
    host.appendChild(el("div", { class: "ns-empty-stage" },
      el("div", { style: { fontSize: "34px" } }, "📖"),
      el("strong", null, "请从左侧目录选择一章开始阅读"),
      el("span", { class: "muted", style: { fontSize: "12.5px" } }, "支持原作、改写稿与左右对照三种模式；超长网文可直接流式阅读，无需提前解压文件。")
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
      toast("✓ 原作修订已保存");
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
    unmark = enabled && assetKit && !editingOriginal ? markReaderAssets(scroll, assetKit, chapterData) : null;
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
        curMode !== "original" && isScriptLikeText(chapterData.adaptationText) ? el("button", {
          type: "button",
          class: "btn btn-sm",
          title: "自动剥离场头、人物、[场景]、[SFX] 与动作括号，复制纯配音口播稿",
          onClick: async () => {
            const vo = extractVoiceoverScript(chapterData.adaptationText);
            if (!vo) { toast("没有可复制的口播内容", { type: "warn" }); return; }
            await copyText(vo);
            toast(`✓ 已复制纯口播稿（约 ${Array.from(vo.replace(/\s+/g, "")).length} 字）`);
          },
        }, "📋 复制口播稿") : null,
        el("button", { type: "button", class: "btn btn-sm", onClick: () => onGoRewrite?.() }, "✍️ 改写本章"),
        el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: () => onTurnComic?.() }, "🎨 转漫画")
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
        ...[["paper", "暖纸"], ["green", "护眼"], ["dark", "夜读"]].map(([th, lbl]) => el("button", {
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

    const scroll = el("div", { class: "nsr-scroll" });
    if (curMode === "split") {
      const splitGrid = el("div", { class: "nsr-split-grid" },
        el("section", { class: "nsr-col" },
          el("div", { class: "nsr-col-head" }, `原作 · ${chapterData.originalRunes || 0} 字（只读）`),
          el("div", { style: proseStyle }, renderProseParagraphs(chapterData.original))
        ),
        el("section", { class: "nsr-col" },
          el("div", { class: "nsr-col-head" },
            el("span", null, `改写稿（${chapterData.adaptation || ""}）· ${chapterData.adaptationRunes || 0} 字`),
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
            ? `改编本：${chapterData.adaptation || ""} · ${chapterData.adaptationRunes || 0} 字`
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
