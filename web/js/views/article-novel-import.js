import { api, clear, el, showModal, showStackedModal, toast } from "../api.js";
import { createTextModelPicker } from "../skills-ui.js";

/**
 * Smartly decode a .txt / .md File into a UTF-8 string in the browser,
 * auto-detecting UTF-8 BOM, UTF-16LE/BE BOM, strict UTF-8, and falling back to GB18030 (GBK/GB2312).
 */
export async function decodeTextFileSmart(file) {
  const buf = await file.arrayBuffer();
  const bytes = new Uint8Array(buf);
  if (bytes.length >= 3 && bytes[0] === 0xef && bytes[1] === 0xbb && bytes[2] === 0xbf) {
    return new TextDecoder("utf-8").decode(bytes.subarray(3));
  }
  if (bytes.length >= 2 && bytes[0] === 0xff && bytes[1] === 0xfe) {
    return new TextDecoder("utf-16le").decode(bytes.subarray(2));
  }
  if (bytes.length >= 2 && bytes[0] === 0xfe && bytes[1] === 0xff) {
    return new TextDecoder("utf-16be").decode(bytes.subarray(2));
  }
  try {
    return new TextDecoder("utf-8", { fatal: true }).decode(bytes);
  } catch {
    try {
      return new TextDecoder("gb18030").decode(bytes);
    } catch {
      return new TextDecoder("utf-8").decode(bytes);
    }
  }
}

function collectVaultDirs(tree, out = []) {
  for (const node of (Array.isArray(tree) ? tree : [])) {
    if (!node || node.kind !== "dir") continue;
    if (node.name?.startsWith(".") || node.name === "_source") continue;
    out.push(node.path);
    if (Array.isArray(node.children)) collectVaultDirs(node.children, out);
  }
  return out;
}

function formatRunes(n) {
  const v = Number(n) || 0;
  if (v >= 10000) return `${(v / 10000).toFixed(1)}万字`;
  return `${v} 字`;
}

function utf8ByteLength(str) {
  return new TextEncoder().encode(str).length;
}

/**
 * Open the universal novel import & adaptive chapter-split preview modal (#656).
 * Reusable from both Article workbench and Canvas novel_promo preset.
 */
export async function openNovelImportModal({
  stacked = false,
  defaultParentDir = "",
  vaultDirs = null,
  novelStudioMode = null, // { dir, volumes: [{ dir, title }] }
  onImported = null,
} = {}) {
  const [treeRes, kitsRes, modRes] = await Promise.all([
    vaultDirs ? Promise.resolve(null) : api("GET", "/api/article/vault/tree").catch(() => ({ tree: [] })),
    api("GET", "/api/asset-kits").catch(() => ({ items: [] })),
    api("GET", "/api/models").catch(() => ({})),
  ]);
  const dirOptions = Array.isArray(vaultDirs) ? vaultDirs : collectVaultDirs(treeRes?.tree || []);
  const kits = (kitsRes?.items || []).filter((k) => k && !k.isDefaultInbox);

  const st = {
    step: "pick", // pick | preview
    busy: false,
    busyText: "",
    pasteTitle: "",
    pasteText: "",
    previewId: "",
    title: "",
    fileName: "",
    strategy: "auto", // auto | regex | length | single
    customRegex: "",
    targetRunes: 3000,
    cleanNoise: true,
    aiDetect: true,
    modelRef: modRes?.sceneModels?.article || modRes?.defaultTextModel || "",
    split: null,
    willIndex: false,
    forceMaterialize: false,
    chapters: [], // editable client copy: { title, byteStart, byteEnd, runeCount, head, tail, skip }
    selectedIdx: 0,
    searchQ: "",
    fullPreviewText: "",
    fullPreviewKey: "",
    fullPreviewLoading: false,
    parentDir: defaultParentDir || "",
    targetVolumeDir: "",
    targetVolumeName: "",
    createAssetKit: true,
    assetKitId: "",
  };

  let closeSelf = () => {};
  const shell = el("div", { class: "ani-shell" });

  async function runPreviewFromFiles(fileList) {
    const files = Array.from(fileList || []).filter(Boolean);
    if (!files.length) return;
    st.busy = true;
    st.busyText = `正在解析 ${files.length} 个文件并自动识别章节…`;
    paint();
    try {
      const hasBinary = files.some((f) => /\.(docx|epub)$/i.test(f.name || ""));
      let res;
      if (hasBinary) {
        const fd = new FormData();
        files.forEach((f) => fd.append("files", f, f.name));
        fd.append("strategy", "auto");
        fd.append("aiDetect", String(st.aiDetect));
        fd.append("modelRef", st.modelRef);
        fd.append("cleanNoise", String(st.cleanNoise));
        fd.append("targetRunes", String(st.targetRunes));
        res = await api("POST", "/api/article/novel/preview-split", fd);
      } else {
        const decoded = [];
        for (const f of files) {
          decoded.push({ name: f.name, text: await decodeTextFileSmart(f) });
        }
        res = await api("POST", "/api/article/novel/preview-split", {
          files: decoded,
          strategy: "auto",
          aiDetect: st.aiDetect, modelRef: st.modelRef,
          cleanNoise: st.cleanNoise,
          targetRunes: st.targetRunes,
        });
      }
      applyPreviewResponse(res);
    } catch (e) {
      toast(e?.message || "解析小说失败", { type: "error" });
    } finally {
      st.busy = false;
      st.busyText = "";
      paint();
    }
  }

  async function runPreviewFromPaste() {
    const txt = (st.pasteText || "").trim();
    if (!txt) {
      toast("请先粘贴小说正文，或从上方选择文件", { type: "warn" });
      return;
    }
    st.busy = true;
    st.busyText = st.aiDetect ? "正在抽样识别章节格式并在本地拆章…" : "正在本地拆章…";
    paint();
    try {
      const res = await api("POST", "/api/article/novel/preview-split", {
        title: (st.pasteTitle || "").trim(),
        text: txt,
        strategy: "auto",
        aiDetect: st.aiDetect, modelRef: st.modelRef,
        cleanNoise: st.cleanNoise,
        targetRunes: st.targetRunes,
      });
      applyPreviewResponse(res);
    } catch (e) {
      toast(e?.message || "拆章预览失败", { type: "error" });
    } finally {
      st.busy = false;
      st.busyText = "";
      paint();
    }
  }

  async function rerunPreview() {
    if (!st.previewId) return;
    st.busy = true;
    st.busyText = "正在重新拆章…";
    paint();
    try {
      const res = await api("POST", "/api/article/novel/preview-split", {
        previewId: st.previewId,
        title: st.title,
        strategy: st.strategy,
        customRegex: st.customRegex,
        targetRunes: st.targetRunes,
        cleanNoise: st.cleanNoise,
      });
      applyPreviewResponse(res, { keepStrategy: true });
    } catch (e) {
      toast(e?.message || "重新拆章失败", { type: "error" });
    } finally {
      st.busy = false;
      st.busyText = "";
      paint();
    }
  }

  async function runAIDetect() {
    if (!st.previewId) return;
    st.busy = true;
    st.busyText = "✨ AI 正在采样分析章节格式（不上传整本）…";
    paint();
    try {
      const res = await api("POST", "/api/article/novel/ai-detect-split", {
        previewId: st.previewId,
        modelRef: st.modelRef,
        targetRunes: st.targetRunes,
        cleanNoise: st.cleanNoise,
      });
      if (res?.split?.customRegex) {
        st.strategy = "regex";
        st.customRegex = res.split.customRegex;
      }
      applyPreviewResponse({ ...res, title: st.title, fileName: st.fileName });
      if (res?.reason) toast(`✨ ${res.reason}`);
    } catch (e) {
      toast(e?.message || "AI 识别失败", { type: "error" });
    } finally {
      st.busy = false;
      st.busyText = "";
      paint();
    }
  }

  function applyPreviewResponse(res, { keepStrategy = false } = {}) {
    st.previewId = res.previewId || st.previewId;
    if (res.title) st.title = res.title;
    if (res.fileName !== undefined) st.fileName = res.fileName;
    st.split = res.split || null;
    st.willIndex = Boolean(res.willIndex);
    if (!keepStrategy && st.split) {
      if (st.split.strategy === "regex") st.strategy = "regex";
      else if (st.split.strategy === "length") st.strategy = "length";
      else if (st.split.strategy === "single") st.strategy = "single";
      else st.strategy = "auto";
      if (st.split.customRegex) st.customRegex = st.split.customRegex;
    }
    st.chapters = (st.split?.chapters || []).map((c) => ({
      title: c.title,
      volumeTitle: c.volumeTitle || "",
      byteStart: c.byteStart,
      byteEnd: c.byteEnd,
      runeCount: c.runeCount,
      head: c.head || "",
      tail: c.tail || "",
      skip: Boolean(c.suggestedSkip),
    }));
    st.selectedIdx = Math.max(0, st.chapters.findIndex((c) => !c.skip));
    if (st.selectedIdx < 0) st.selectedIdx = 0;
    st.fullPreviewText = "";
    st.fullPreviewKey = "";
    st.step = "preview";
  }

  async function loadFullChapterPreview(ch) {
    if (!ch || !st.previewId) return;
    const key = `${ch.byteStart}:${ch.byteEnd}`;
    if (st.fullPreviewKey === key) return;
    st.fullPreviewLoading = true;
    st.fullPreviewKey = key;
    st.fullPreviewText = "";
    paint();
    try {
      const res = await api("POST", "/api/article/novel/preview-chapter", {
        previewId: st.previewId,
        byteStart: ch.byteStart,
        byteEnd: ch.byteEnd,
      });
      st.fullPreviewText = res?.text || "";
    } catch (e) {
      toast(e?.message || "加载章节正文失败", { type: "error" });
      st.fullPreviewKey = "";
    } finally {
      st.fullPreviewLoading = false;
      paint();
    }
  }

  function mergeChapterUp(idx) {
    if (idx <= 0 || idx >= st.chapters.length) return;
    const prev = st.chapters[idx - 1];
    const cur = st.chapters[idx];
    prev.byteEnd = cur.byteEnd;
    prev.runeCount = (prev.runeCount || 0) + (cur.runeCount || 0);
    if (cur.tail) prev.tail = cur.tail;
    st.chapters.splice(idx, 1);
    st.selectedIdx = Math.max(0, idx - 1);
    st.fullPreviewKey = "";
    st.fullPreviewText = "";
    paint();
  }

  function splitChapterAtLine(idx, lineIdx, lines) {
    const ch = st.chapters[idx];
    if (!ch || lineIdx <= 0 || lineIdx >= lines.length) return;
    const leftText = lines.slice(0, lineIdx).join("\n") + "\n";
    const rightText = lines.slice(lineIdx).join("\n");
    const leftBytes = utf8ByteLength(leftText);
    const splitByte = ch.byteStart + leftBytes;
    if (splitByte <= ch.byteStart || splitByte >= ch.byteEnd) return;
    const firstRight = (lines[lineIdx] || "").trim().replace(/^#+\s*/, "").slice(0, 28) || `${ch.title}（续）`;
    const leftRunes = Array.from(leftText.trim()).length;
    const rightRunes = Array.from(rightText.trim()).length;
    const rightCh = {
      title: firstRight,
      byteStart: splitByte,
      byteEnd: ch.byteEnd,
      runeCount: rightRunes,
      head: rightText.trim().slice(0, 220),
      tail: ch.tail,
      skip: false,
    };
    ch.byteEnd = splitByte;
    ch.runeCount = leftRunes;
    ch.head = leftText.trim().slice(0, 220);
    ch.tail = "";
    st.chapters.splice(idx + 1, 0, rightCh);
    st.selectedIdx = idx + 1;
    st.fullPreviewKey = "";
    st.fullPreviewText = "";
    toast(`已拆分为新章「${firstRight}」`);
    paint();
  }

  async function commitImport() {
    const keptCnt = st.split?.truncated
      ? st.split.chapterCount
      : st.chapters.filter((c) => !c.skip).length;
    if (keptCnt === 0) {
      toast("请至少保留 1 章", { type: "warn" });
      return;
    }
    st.busy = true;
    st.busyText = novelStudioMode ? "正在写入有声漫工作台…" : "正在写入文章工作台…";
    paint();
    try {
      if (novelStudioMode && (novelStudioMode.dir || novelStudioMode.autoCreate)) {
        let targetDir = String(novelStudioMode.dir || "").trim();
        const bookTitle = (st.title || "").trim() || "未命名小说";
        if (!targetDir && novelStudioMode.autoCreate) {
          st.busyText = "正在创建有声漫项目并写入章节…";
          paint();
          const created = await api("POST", "/api/novel-studio/projects/create", {
            title: bookTitle,
            dir: "",
            createSubdir: true,
            createAssetKit: true,
          });
          targetDir = String(created?.dir || "").trim();
          if (!targetDir) throw new Error("自动创建有声漫项目失败");
        }
        const payload = {
          dir: targetDir,
          previewId: st.previewId,
          title: bookTitle,
          targetVolumeDir: st.targetVolumeDir || "",
          targetVolumeName: st.targetVolumeName || "",
          strategy: st.strategy,
          customRegex: st.customRegex,
          targetRunes: st.targetRunes,
          cleanNoise: st.cleanNoise,
          forceMaterialize: st.forceMaterialize,
        };
        if (!st.split?.truncated) {
          payload.chapters = st.chapters.map((c) => ({
            title: c.title,
            volumeTitle: c.volumeTitle || "",
            byteStart: c.byteStart,
            byteEnd: c.byteEnd,
            skip: Boolean(c.skip),
          }));
        }
        const res = await api("POST", "/api/novel-studio/import/commit", payload);
        closeSelf();
        onImported?.({ ...res, projectDir: targetDir });
        return;
      }
      const payload = {
        previewId: st.previewId,
        parentDir: st.parentDir,
        title: (st.title || "").trim() || "未命名小说",
        strategy: st.strategy,
        customRegex: st.customRegex,
        targetRunes: st.targetRunes,
        cleanNoise: st.cleanNoise,
        forceMaterialize: st.forceMaterialize,
        createAssetKit: st.createAssetKit && !st.assetKitId,
        assetKitId: st.assetKitId || "",
      };
      if (!st.split?.truncated) {
        payload.chapters = st.chapters.map((c) => ({
          title: c.title,
          byteStart: c.byteStart,
          byteEnd: c.byteEnd,
          skip: Boolean(c.skip),
        }));
      }
      const res = await api("POST", "/api/article/novel/commit-import", payload);
      toast(
        res.mode === "indexed"
          ? `✓ 已导入《${res.title}》（共 ${res.totalChapters} 章，已启用原书索引按需提取）`
          : `✓ 已导入《${res.title}》（共 ${res.materializedCount} 章）`
      );
      closeSelf();
      onImported?.(res);
    } catch (e) {
      toast(e?.message || "导入失败", { type: "error" });
    } finally {
      st.busy = false;
      st.busyText = "";
      paint();
    }
  }

  function renderPickStep() {
    const fileInput = el("input", {
      type: "file",
      accept: ".txt,.md,.markdown,.docx,.epub",
      multiple: true,
      class: "hidden",
    });
    fileInput.addEventListener("change", () => void runPreviewFromFiles(fileInput.files));

    const dropZone = el("div", {
      class: "ani-dropzone",
      onClick: () => fileInput.click(),
      onDragover: (e) => { e.preventDefault(); dropZone.classList.add("is-drag"); },
      onDragleave: () => dropZone.classList.remove("is-drag"),
      onDrop: (e) => {
        e.preventDefault();
        dropZone.classList.remove("is-drag");
        if (e.dataTransfer?.files?.length) void runPreviewFromFiles(e.dataTransfer.files);
      },
    },
      el("div", { class: "ani-drop-ico" }, "📖"),
      el("strong", { style: { fontSize: "15px" } }, "点击选择或拖入小说文件（支持多选）"),
      el("span", { class: "muted", style: { fontSize: "12.5px" } },
        "支持 .txt（自动识别 UTF-8 / GBK / GB18030 防乱码）、.md、.docx、.epub；自动过滤前置目录与广告"
      ),
      fileInput
    );

    const titleIn = el("input", {
      class: "input",
      placeholder: "书名 / 故事标题（可选，留空自动提取）",
      value: st.pasteTitle,
    });
    titleIn.addEventListener("input", () => { st.pasteTitle = titleIn.value; });

    const pasteTa = el("textarea", {
      class: "textarea ani-paste-ta",
      placeholder: "或者直接把小说正文 / 短篇故事粘贴到这里（哪怕完全没有章节标题也能自动按段落切分）…",
      rows: "9",
    }, st.pasteText);
    pasteTa.addEventListener("input", () => { st.pasteText = pasteTa.value; });

    shell.append(
      el("div", { class: "ani-pick-wrap" },
        el("label", { class: "row", style: { gap: "7px", fontSize: "13px" } },
          el("input", { type: "checkbox", checked: st.aiDetect, onChange: e => { st.aiDetect = e.target.checked; } }),
          "AI 抽样识别章节格式",
          el("span", { class: "muted" }, "仅抽取候选标题和少量开头片段，全文在本地拆章")
        ),
        dropZone,
        el("div", { class: "ani-divider" }, el("span", null, "或直接粘贴文本")),
        titleIn,
        pasteTa,
        el("div", { class: "row", style: { justifyContent: "flex-end", gap: "8px" } },
          el("button", { type: "button", class: "btn", onClick: () => closeSelf() }, "取消"),
          el("button", { type: "button", class: "btn btn-primary", onClick: () => void runPreviewFromPaste() }, "下一步：预览拆章 →")
        )
      )
    );
  }

  function renderPreviewStep() {
    const sp = st.split || {};
    const confMap = {
      high: { cls: "is-high", text: "高置信度" },
      medium: { cls: "is-med", text: "中置信度" },
      low: { cls: "is-low", text: "建议微调" },
    };
    const conf = confMap[sp.confidence] || confMap.medium;

    const titleIn = el("input", { class: "input ani-title-in", value: st.title, placeholder: "输入书名" });
    titleIn.addEventListener("input", () => { st.title = titleIn.value; });

    const badges = el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap", alignItems: "center" } },
      el("span", { class: `ani-conf-badge ${conf.cls}` }, `${conf.text} · ${sp.strategyLabel || ""}`),
      el("span", { class: "muted", style: { fontSize: "12px" } }, `共 ${sp.chapterCount || st.chapters.length} 章 · ${formatRunes(sp.totalRunes)}`),
      sp.skippedTocLines > 0 ? el("span", { class: "ani-info-chip" }, `已过滤前置目录 ${sp.skippedTocLines} 行`) : null,
      sp.skippedBoilerplate ? el("span", { class: "ani-info-chip" }, "已去除开头版权声明") : null
    );

    const head = el("div", { class: "ani-prev-head" },
      el("div", { class: "row", style: { gap: "10px", alignItems: "center", flexWrap: "wrap", flex: "1" } },
        el("button", { type: "button", class: "btn btn-sm", onClick: () => { st.step = "pick"; paint(); } }, "← 重选文件"),
        el("span", { class: "muted", style: { fontSize: "12px" } }, "书名"),
        titleIn,
        badges
      )
    );

    // Strategy bar
    const stratPills = [
      ["auto", "自动识别"],
      ["regex", "按正则"],
      ["length", "按字数"],
      ["single", "保留单篇"],
    ].map(([id, label]) => el("button", {
      type: "button",
      class: "btn btn-sm" + (st.strategy === id ? " btn-primary" : ""),
      onClick: () => {
        st.strategy = id;
        if (id !== "regex") void rerunPreview();
        else paint();
      },
    }, label));

    const cleanChk = el("input", { type: "checkbox", checked: st.cleanNoise });
    cleanChk.addEventListener("change", () => { st.cleanNoise = cleanChk.checked; void rerunPreview(); });

    const aiBtn = el("button", {
      type: "button",
      class: "btn btn-sm",
      title: "结合开头片段和更多候选标题重新识别，不发送整本",
      onClick: () => void runAIDetect(),
    }, "✨ AI 智能识别");

    const modelWrap = el("div", { class: "row", style: { gap: "4px", alignItems: "center" } });
    try {
      const mp = createTextModelPicker(modRes, st.modelRef, "article", (v) => { st.modelRef = v; }, { allowEmpty: true });
      if (mp?.el) modelWrap.append(mp.el);
    } catch {}

    const stratExtra = el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap", marginTop: "6px" } });
    if (st.strategy === "regex") {
      const reIn = el("input", {
        class: "input mono",
        style: { width: "300px", fontSize: "12px" },
        placeholder: "Go 正则，如 ^\\s*★.+★\\s*$",
        value: st.customRegex,
      });
      reIn.addEventListener("input", () => { st.customRegex = reIn.value; });
      reIn.addEventListener("keydown", (e) => { if (e.key === "Enter") void rerunPreview(); });
      stratExtra.append(
        el("span", { class: "muted", style: { fontSize: "12px" } }, "正则"),
        reIn,
        el("button", { type: "button", class: "btn btn-sm", onClick: () => void rerunPreview() }, "应用正则")
      );
    } else if (st.strategy === "length") {
      const slider = el("input", { type: "range", min: "800", max: "8000", step: "200", value: String(st.targetRunes) });
      const valLbl = el("span", { class: "mono", style: { fontSize: "12px", minWidth: "70px" } }, `约 ${st.targetRunes} 字`);
      slider.addEventListener("input", () => {
        st.targetRunes = Number(slider.value) || 3000;
        valLbl.textContent = `约 ${st.targetRunes} 字`;
      });
      slider.addEventListener("change", () => void rerunPreview());
      stratExtra.append(el("span", { class: "muted", style: { fontSize: "12px" } }, "每段目标字数"), slider, valLbl);
    }

    const stratBar = el("div", { class: "ani-strat-bar" },
      el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap", justifyContent: "space-between" } },
        el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } },
          ...stratPills,
          aiBtn,
          modelWrap
        ),
        el("label", { class: "row", style: { gap: "5px", alignItems: "center", fontSize: "12px", cursor: "pointer" } },
          cleanChk,
          el("span", null, "清洗广告/前置目录")
        )
      ),
      stratExtra.childNodes.length ? stratExtra : null
    );

    const warnBox = (sp.warnings?.length || sp.truncated)
      ? el("div", { class: "ani-warn" },
          ...(sp.warnings || []).map((w) => el("div", null, `⚠️ ${w}`)),
          sp.truncated ? el("div", null, `ℹ️ 全书共 ${sp.chapterCount} 章，预览仅展示前 ${st.chapters.length} 章；导入时将完整保留全部章节。`) : null
        )
      : null;

    // Two-column split body
    const qIn = el("input", {
      class: "input",
      style: { fontSize: "12px", height: "30px" },
      placeholder: "筛选章节标题…",
      value: st.searchQ,
    });
    qIn.addEventListener("input", () => { st.searchQ = qIn.value; renderListOnly(); });

    const listWrap = el("div", { class: "ani-ch-list" });
    const renderListOnly = () => {
      clear(listWrap);
      const q = st.searchQ.trim().toLowerCase();
      st.chapters.forEach((ch, idx) => {
        if (q && !(ch.title || "").toLowerCase().includes(q)) return;
        const chk = el("input", { type: "checkbox", checked: !ch.skip, title: "勾选保留，取消跳过" });
        chk.addEventListener("click", (e) => e.stopPropagation());
        chk.addEventListener("change", () => { ch.skip = !chk.checked; paint(); });

        const row = el("div", {
          class: `ani-ch-row${idx === st.selectedIdx ? " is-active" : ""}${ch.skip ? " is-skip" : ""}`,
          onClick: () => {
            st.selectedIdx = idx;
            st.fullPreviewKey = "";
            st.fullPreviewText = "";
            paint();
          },
        },
          chk,
          el("span", { class: "ani-ch-num mono" }, String(idx + 1).padStart(3, "0")),
          ch.volumeTitle ? el("span", { class: "ani-info-chip", style: { fontSize: "10px", maxWidth: "78px", overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }, title: ch.volumeTitle }, ch.volumeTitle) : null,
          el("span", { class: "ani-ch-title", title: ch.title }, ch.title),
          el("span", { class: "ani-ch-len muted mono" }, formatRunes(ch.runeCount)),
          (!sp.truncated && idx > 0) ? el("button", {
            type: "button",
            class: "pc-link-btn ani-merge-btn",
            title: "合并到上一章",
            onClick: (e) => { e.stopPropagation(); mergeChapterUp(idx); },
          }, "↑合并") : null
        );
        listWrap.appendChild(row);
      });
    };
    renderListOnly();

    const leftCol = el("div", { class: "ani-left" },
      el("div", { class: "ani-left-head" }, qIn),
      listWrap
    );

    // Right preview pane
    const curCh = st.chapters[st.selectedIdx];
    const rightCol = el("div", { class: "ani-right" });
    if (!curCh) {
      rightCol.appendChild(el("div", { class: "muted", style: { margin: "auto" } }, "请选择左侧章节预览"));
    } else {
      const chTitleIn = el("input", { class: "input", value: curCh.title, style: { flex: "1", fontWeight: "600" } });
      chTitleIn.addEventListener("input", () => { curCh.title = chTitleIn.value; renderListOnly(); });

      const fullBtn = !sp.truncated ? el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: () => void loadFullChapterPreview(curCh),
      }, st.fullPreviewKey === `${curCh.byteStart}:${curCh.byteEnd}` ? "已展开全文（点任意行拆分）" : "✂️ 展开全文并按行拆分") : null;

      rightCol.append(
        el("div", { class: "row", style: { gap: "8px", alignItems: "center", marginBottom: "10px" } },
          el("span", { class: "muted", style: { fontSize: "12px" } }, "章名"),
          chTitleIn,
          fullBtn
        )
      );

      if (st.fullPreviewLoading) {
        rightCol.appendChild(el("div", { class: "muted", style: { padding: "24px", textAlign: "center" } }, "正在加载本章正文…"));
      } else if (st.fullPreviewKey === `${curCh.byteStart}:${curCh.byteEnd}` && st.fullPreviewText) {
        const lines = st.fullPreviewText.split("\n");
        const lineBox = el("div", { class: "ani-line-box" });
        lines.forEach((ln, li) => {
          lineBox.appendChild(el("div", {
            class: "ani-line-item" + (li === 0 ? " is-first" : ""),
            title: li > 0 ? "点击此处将该行及之后拆分为新章" : "",
            onClick: () => { if (li > 0) splitChapterAtLine(st.selectedIdx, li, lines); },
          },
            el("span", { class: "ani-line-no mono muted" }, String(li + 1)),
            el("span", { class: "ani-line-txt" }, ln || " ")
          ));
        });
        rightCol.append(
          el("div", { class: "muted", style: { fontSize: "11.5px", marginBottom: "6px" } }, "提示：点击任意正文行，即可从该行起拆分为下一章。"),
          lineBox
        );
      } else {
        rightCol.append(
          el("div", { class: "ani-snippet-label muted" }, `开头预览（本章共 ${formatRunes(curCh.runeCount)}）`),
          el("pre", { class: "ani-snippet" }, curCh.head || "（空）"),
        );
        if (curCh.tail) rightCol.append(
          el("div", { class: "ani-snippet-label muted", style: { marginTop: "10px" } }, "结尾预览"),
          el("pre", { class: "ani-snippet" }, curCh.tail)
        );
      }
    }

    // Footer
    const dirSel = el("select", { class: "select select-sm", "aria-label": "目标目录" },
      el("option", { value: "", selected: !st.parentDir }, "文章库根目录（默认）"),
      ...dirOptions.map((d) => el("option", { value: d, selected: st.parentDir === d }, d))
    );
    dirSel.addEventListener("change", () => { st.parentDir = dirSel.value; });

    const kitSel = el("select", { class: "select select-sm", "aria-label": "关联资产库" },
      el("option", { value: "__new__", selected: st.createAssetKit && !st.assetKitId }, "✨ 自动创建同名资产库"),
      el("option", { value: "", selected: !st.createAssetKit && !st.assetKitId }, "暂不关联资产库"),
      ...kits.map((k) => el("option", { value: k.id, selected: st.assetKitId === k.id }, `📦 ${k.name}`))
    );
    kitSel.addEventListener("change", () => {
      if (kitSel.value === "__new__") { st.createAssetKit = true; st.assetKitId = ""; }
      else { st.createAssetKit = false; st.assetKitId = kitSel.value; }
    });

    const forceChk = el("input", { type: "checkbox", checked: st.forceMaterialize });
    forceChk.addEventListener("change", () => { st.forceMaterialize = forceChk.checked; });

    const keptCnt = sp.truncated ? sp.chapterCount : st.chapters.filter((c) => !c.skip).length;

    const volTargetSel = novelStudioMode ? el("select", { class: "select select-sm" },
      el("option", { value: "", selected: !st.targetVolumeDir && !st.targetVolumeName }, "自动按卷/篇归类（默认）"),
      ...(novelStudioMode.volumes || []).map((v) => el("option", { value: v.dir, selected: st.targetVolumeDir === v.dir }, `导入到已有卷：${v.title}`)),
      el("option", { value: "__new__" }, "新建自定义卷名…")
    ) : null;
    const newVolIn = novelStudioMode ? el("input", { class: "input hidden", style: { width: "140px", height: "28px", fontSize: "12px" }, placeholder: "如：灵界篇" }) : null;
    volTargetSel?.addEventListener("change", () => {
      if (volTargetSel.value === "__new__") {
        st.targetVolumeDir = "";
        newVolIn.classList.remove("hidden");
        newVolIn.focus();
      } else {
        st.targetVolumeDir = volTargetSel.value;
        st.targetVolumeName = "";
        newVolIn.classList.add("hidden");
      }
    });
    newVolIn?.addEventListener("input", () => { st.targetVolumeName = newVolIn.value.trim(); });

    const foot = el("div", { class: "ani-foot" },
      el("div", { class: "row", style: { gap: "10px", alignItems: "center", flexWrap: "wrap" } },
        novelStudioMode
          ? el("div", { class: "row", style: { gap: "6px", alignItems: "center", fontSize: "12px" } }, el("span", { class: "muted" }, "目标卷/篇"), volTargetSel, newVolIn)
          : el("div", { class: "row", style: { gap: "10px", alignItems: "center", flexWrap: "wrap" } },
              el("label", { class: "row", style: { gap: "4px", alignItems: "center", fontSize: "12px" } },
                el("span", { class: "muted" }, "存放位置"), dirSel
              ),
              el("label", { class: "row", style: { gap: "4px", alignItems: "center", fontSize: "12px" } },
                el("span", { class: "muted" }, "资产库"), kitSel
              )
            ),
        st.willIndex ? el("label", { class: "row", style: { gap: "4px", alignItems: "center", fontSize: "11.5px" }, title: "默认将原书存入 _source/ 并在书目控制台按需提取，避免一次生成大量 .md 文件" },
          forceChk,
          el("span", { class: "muted" }, "超长网文：强制全部展开为 .md")
        ) : null
      ),
      el("div", { class: "row", style: { gap: "8px" } },
        el("button", { type: "button", class: "btn", onClick: () => closeSelf() }, "取消"),
        el("button", {
          type: "button",
          class: "btn btn-primary",
          disabled: keptCnt === 0,
          onClick: () => void commitImport(),
        }, st.willIndex && !st.forceMaterialize
          ? `确认导入（索引 ${keptCnt} 章）`
          : (novelStudioMode ? `确认导入到有声漫（${keptCnt} 章）` : `确认导入到文章（${keptCnt} 章）`))
      )
    );

    shell.append(
      head,
      stratBar,
      ...(warnBox ? [warnBox] : []),
      el("div", { class: "ani-split-body" }, leftCol, rightCol),
      foot
    );
  }

  function paint() {
    clear(shell);
    if (st.busy) {
      shell.appendChild(el("div", { class: "ani-busy" },
        el("div", { style: { fontSize: "26px" } }, "📖"),
        el("div", { style: { fontSize: "14px", fontWeight: "600" } }, st.busyText || "处理中…")
      ));
      return;
    }
    if (st.step === "pick") renderPickStep();
    else renderPreviewStep();
  }

  paint();
  const opener = stacked ? showStackedModal : showModal;
  const dlg = opener("📖 导入小说与智能拆章", shell, [], {
    className: "modal-novel-import",
    flush: true,
    hideFooter: true,
  });
  closeSelf = dlg?._closeSelf || (() => dlg?.close?.());
  return dlg;
}
