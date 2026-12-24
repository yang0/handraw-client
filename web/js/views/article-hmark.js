import { api, clear, closeModal, el, getToken, inkFeedback, showModal, showStackedModal, toast } from "../api.js";

function withAuthToken(rawUrl) {
  const url = String(rawUrl || "").trim();
  if (!url || url.startsWith("data:") || url.startsWith("blob:")) return url;
  if (/[?&]t=/.test(url)) return url;
  const tok = getToken();
  if (!tok) return url;
  return url + (url.includes("?") ? "&" : "?") + "t=" + encodeURIComponent(tok);
}

const RE_LIKELY_PATH = /^(?:["']?(?:[a-zA-Z]:[\\/]|\/(?:Users|home|tmp|var|mnt|Volumes|opt)\/)|file:\/\/\/)/;

export function looksLikeLocalProjectPath(raw) {
  const s = String(raw || "").trim();
  if (!s || s.includes("\n") || s.length > 360) return false;
  return RE_LIKELY_PATH.test(s);
}

export async function inspectHmarkProjectQuick(rawPath) {
  if (!looksLikeLocalProjectPath(rawPath)) return null;
  try {
    const res = await api("POST", "/api/article/vault/inspect-hmark", {
      projectPath: String(rawPath).trim(),
      renderMissing: false,
    });
    return res?.dir ? res : null;
  } catch {
    return null;
  }
}

function openHmarkPreviewLightbox(item, variant) {
  const src = variant === "raw" ? (item.rawPreviewUrl || item.previewUrl) : item.previewUrl;
  const bust = withAuthToken(`${src}${src.includes("?") ? "&" : "?"}_t=${Date.now()}`);
  const callouts = Array.isArray(item.calloutTexts) ? item.calloutTexts : [];
  const body = el("div", { class: "col", style: { gap: "10px" } },
    el("div", { class: "ic-hmark-zoom-frame" },
      el("img", { src: bust, alt: item.title || "预览" })
    ),
    callouts.length
      ? el("div", { class: "ic-hmark-zoom-callouts" },
          el("span", { class: "muted", style: { fontSize: "11.5px" } }, "画面标注文案："),
          ...callouts.map((c) => el("span", { class: "badge" }, c))
        )
      : null
  );
  const dlg = showStackedModal(
    `${String(item.index).padStart(2, "0")} · ${item.title || "画板预览"}`,
    body,
    [el("button", { type: "button", class: "btn", onClick: () => dlg._closeSelf() }, "关闭")],
    { className: "modal-hmark-zoom" }
  );
}

export function openHmarkImportModal({ initialPath = "", notePath = "", defaultMode = "insert", onImported } = {}) {
  let summary = null;
  let recentProjects = [];
  let activeRecentId = "";
  let orderedItems = [];
  const selectedIds = new Set();
  let variant = "rendered";
  let insertMode = defaultMode === "vault" ? "vault" : "insert";
  let includeCaptions = false;
  let loading = false;
  let loadError = "";
  let backgroundRendering = false;
  let importing = false;
  let dragItemId = "";
  let renderGen = 0;

  const pathInput = el("input", {
    type: "text",
    class: "input",
    value: String(initialPath || "").trim(),
    placeholder: "粘贴手绘图注项目路径（如 E:\\MarkProjects\\教程）或点击下方最近项目",
  });

  const loadBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    onClick: () => loadProject(pathInput.value, true),
  }, "读取");

  const browseBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    title: "选择本地手绘图注项目文件夹",
    onClick: async () => {
      try {
        const res = await api("POST", "/api/host/pick-directory", {
          title: "选择手绘图注（handraw-mark）项目文件夹",
          initialDir: pathInput.value.trim(),
        });
        if (res?.dir) {
          pathInput.value = res.dir;
          await loadProject(res.dir, true);
        }
      } catch (err) {
        toast(err?.message || "打开目录选择器失败");
      }
    },
  }, "浏览…");

  const pasteBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    title: "从剪贴板读取项目地址",
    onClick: async () => {
      let txt = "";
      try {
        txt = String((await navigator.clipboard?.readText?.()) || "").trim();
      } catch {}
      if (!txt) {
        try {
          const r = await api("GET", "/api/article/vault/hmark-recent");
          txt = String(r?.clipboardDir || "").trim();
        } catch {}
      }
      if (txt) {
        pathInput.value = txt;
        await loadProject(txt, true);
      } else {
        toast("未检测到剪贴板里的手绘图注地址，请按 Ctrl+V 粘贴");
        pathInput.focus();
      }
    },
  }, "粘贴");

  pathInput.addEventListener("keydown", (e) => {
    if (e.key === "Enter") {
      e.preventDefault();
      void loadProject(pathInput.value, true);
    }
  });
  let pathInputTimer = 0;
  pathInput.addEventListener("paste", () => {
    setTimeout(() => {
      if (looksLikeLocalProjectPath(pathInput.value)) {
        void loadProject(pathInput.value, true);
      }
    }, 15);
  });
  pathInput.addEventListener("input", () => {
    clearTimeout(pathInputTimer);
    if (!looksLikeLocalProjectPath(pathInput.value)) return;
    pathInputTimer = setTimeout(() => {
      const cur = pathInput.value.trim();
      if (cur && (!summary?.dir || summary.dir.toLowerCase() !== cur.toLowerCase())) {
        void loadProject(cur, true);
      }
    }, 260);
  });

  const recentBar = el("div", { class: "ic-hmark-recent-bar hidden" });
  const toolbarBar = el("div", { class: "ic-hmark-toolbar hidden" });
  const warningBanner = el("div", { class: "ic-hmark-warning hidden" });
  const notesStrip = el("div", { class: "ic-hmark-notes-strip hidden" });
  const gridHost = el("div", { class: "ic-hmark-grid-wrap" });

  const modeInsertBtn = el("button", {
    type: "button",
    class: "ic-hmark-seg-btn",
    onClick: () => { insertMode = "insert"; syncFooter(); },
  }, "按序插入正文");
  const modeVaultBtn = el("button", {
    type: "button",
    class: "ic-hmark-seg-btn",
    onClick: () => { insertMode = "vault"; syncFooter(); },
  }, "仅收进本文素材库");

  const captionChk = el("input", { type: "checkbox", checked: includeCaptions });
  captionChk.addEventListener("change", () => { includeCaptions = captionChk.checked; });
  const captionLabel = el("label", { class: "ic-hmark-caption-chk", title: "在导入图片下方同时写入画面中的标注气泡/便签文字，方便自己核对或直接让 AI 整理成文" },
    captionChk,
    el("span", null, "附带标注文字（方便 AI 整理）")
  );

  const cancelBtn = el("button", { type: "button", class: "btn", onClick: closeModal }, "取消");
  const submitBtn = el("button", {
    type: "button",
    class: "btn btn-primary",
    disabled: true,
    onClick: handleImportSubmit,
  }, "导入图片");

  const footerNode = el("div", { class: "ic-hmark-footer" },
    el("div", { class: "ic-hmark-footer-left" },
      notePath ? el("div", { class: "ic-hmark-seg" }, modeInsertBtn, modeVaultBtn) : null,
      captionLabel
    ),
    el("div", { class: "ic-hmark-footer-right" }, cancelBtn, submitBtn)
  );

  function syncFooter() {
    modeInsertBtn.classList.toggle("is-active", insertMode === "insert");
    modeVaultBtn.classList.toggle("is-active", insertMode === "vault");
    captionLabel.classList.toggle("hidden", insertMode !== "insert");
    const cnt = selectedIds.size;
    submitBtn.disabled = importing || loading || cnt === 0 || !summary?.dir;
    if (importing) {
      submitBtn.textContent = "正在导入…";
    } else if (cnt === 0) {
      submitBtn.textContent = "请选择图片";
    } else if (insertMode === "vault") {
      submitBtn.textContent = `收录 ${cnt} 张到素材库`;
    } else {
      submitBtn.textContent = `导入 ${cnt} 张图片到正文`;
    }
  }

  function renderRecentBar() {
    clear(recentBar);
    if (!recentProjects.length) {
      recentBar.classList.add("hidden");
      return;
    }
    recentBar.classList.remove("hidden");
    recentBar.appendChild(el("span", { class: "ic-hmark-recent-lbl" }, "最近项目："));
    recentProjects.slice(0, 5).forEach((rp) => {
      const isActive = summary?.dir
        ? summary.dir.toLowerCase() === String(rp.dir || "").toLowerCase()
        : (rp.id && rp.id === activeRecentId);
      const pill = el("button", {
        type: "button",
        class: "ic-hmark-recent-pill" + (isActive ? " is-active" : ""),
        title: rp.dir,
        onClick: () => {
          pathInput.value = rp.dir;
          void loadProject(rp.dir, true);
        },
      }, `${rp.name || "未命名"} · ${rp.itemCount || 0}张`);
      recentBar.appendChild(pill);
    });
  }

  function renderToolbar() {
    clear(toolbarBar);
    if (!summary) {
      toolbarBar.classList.add("hidden");
      return;
    }
    toolbarBar.classList.remove("hidden");
    const allSelected = orderedItems.length > 0 && selectedIds.size === orderedItems.length;
    const annotatedItems = orderedItems.filter((it) => it.hasEdits);

    const varRenderedBtn = el("button", {
      type: "button",
      class: "ic-hmark-seg-btn" + (variant === "rendered" ? " is-active" : ""),
      onClick: () => {
        variant = "rendered";
        renderToolbar();
        renderGrid();
      },
    }, "成品图（含标注）");
    const varRawBtn = el("button", {
      type: "button",
      class: "ic-hmark-seg-btn" + (variant === "raw" ? " is-active" : ""),
      onClick: () => {
        variant = "raw";
        renderToolbar();
        renderGrid();
      },
    }, "原始底图");

    const left = el("div", { class: "ic-hmark-toolbar-left" },
      el("strong", { class: "ic-hmark-proj-title" }, summary.name || "手绘图注项目"),
      el("span", { class: "badge" }, `已选 ${selectedIds.size}/${orderedItems.length}`),
      el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: () => {
          if (allSelected) selectedIds.clear();
          else orderedItems.forEach((it) => selectedIds.add(it.id));
          renderToolbar();
          renderGrid();
          syncFooter();
        },
      }, allSelected ? "全不选" : "全选"),
      annotatedItems.length > 0 && annotatedItems.length < orderedItems.length
        ? el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => {
              selectedIds.clear();
              annotatedItems.forEach((it) => selectedIds.add(it.id));
              renderToolbar();
              renderGrid();
              syncFooter();
            },
          }, `仅选已标注 (${annotatedItems.length})`)
        : null,
      backgroundRendering
        ? el("span", { class: "ic-hmark-rendering-pill" }, "⏳ 正在渲染最新标注预览…")
        : null
    );

    const right = el("div", { class: "ic-hmark-toolbar-right" },
      el("span", { class: "muted", style: { fontSize: "11.5px" } }, "图源"),
      el("div", { class: "ic-hmark-seg" }, varRenderedBtn, varRawBtn)
    );
    toolbarBar.append(left, right);
  }

  function renderNotesAndWarnings() {
    if (summary?.warning) {
      warningBanner.classList.remove("hidden");
      warningBanner.textContent = "⚠️ " + summary.warning;
    } else {
      warningBanner.classList.add("hidden");
      warningBanner.textContent = "";
    }

    clear(notesStrip);
    const notes = Array.isArray(summary?.notes) ? summary.notes.filter((n) => (n.title || n.text || "").trim()) : [];
    const tables = Array.isArray(summary?.tables) ? summary.tables : [];
    const totalCallouts = orderedItems.reduce((acc, it) => acc + (Array.isArray(it.calloutTexts) ? it.calloutTexts.length : 0), 0);
    if (!notes.length && !tables.length && totalCallouts === 0) {
      notesStrip.classList.add("hidden");
      return;
    }
    notesStrip.classList.remove("hidden");
    const bits = [];
    if (totalCallouts > 0) bits.push(`💬 ${totalCallouts} 条图内标注文字`);
    if (notes.length) bits.push(`📝 ${notes.length} 张便签`);
    if (tables.length) bits.push(`⊞ ${tables.length} 张表格`);

    const buildExtractedTextDump = () => {
      const lines = [`# ${summary?.name || "手绘图注"}（提取标注汇总）`];
      orderedItems.forEach((it, idx) => {
        const cs = Array.isArray(it.calloutTexts) ? it.calloutTexts : [];
        if (!cs.length) return;
        lines.push(`\n## ${String(idx + 1).padStart(2, "0")}. ${it.title || "画板"}`);
        cs.forEach((c) => lines.push(`- ${c}`));
      });
      if (notes.length) {
        lines.push("\n## 画布便签");
        notes.forEach((n) => {
          const t = String(n.title || "").trim();
          const b = String(n.text || "").trim().replace(/\s+/g, " ");
          lines.push(t ? `- **${t}**：${b}` : `- ${b}`);
        });
      }
      return lines.join("\n");
    };

    notesStrip.append(
      el("span", { class: "ic-hmark-notes-chip" }, `已识别文字：${bits.join(" · ")}`),
      el("button", {
        type: "button",
        class: "btn btn-sm",
        title: "将该项目所有画板标注文案与便签复制为 Markdown 清单，方便直接丢给 AI 整理",
        onClick: async () => {
          const dump = buildExtractedTextDump();
          try {
            await navigator.clipboard?.writeText?.(dump);
            inkFeedback("已复制全部标注", { icon: "copy" });
          } catch {
            toast("当前容器不支持直接写入剪贴板，可勾选下方「附带标注文字」直接导入正文");
          }
        },
      }, "📋 复制全部标注文字")
    );
  }

  function moveItem(fromIdx, toIdx) {
    if (fromIdx < 0 || toIdx < 0 || fromIdx >= orderedItems.length || toIdx >= orderedItems.length || fromIdx === toIdx) return;
    const [moved] = orderedItems.splice(fromIdx, 1);
    orderedItems.splice(toIdx, 0, moved);
    renderGrid();
  }

  function renderGrid() {
    clear(gridHost);
    if (loading) {
      gridHost.appendChild(el("div", { class: "ic-hmark-empty" }, "正在读取手绘图注项目…"));
      return;
    }
    if (loadError) {
      gridHost.appendChild(el("div", { class: "ic-hmark-empty", style: { color: "var(--err)" } }, `读取失败：${loadError}`));
      return;
    }
    if (!summary) {
      gridHost.appendChild(el("div", { class: "ic-hmark-empty" },
        "请在上方粘贴「手绘图注（handraw-mark）」项目地址，或点击最近项目一键载入。"
      ));
      return;
    }
    if (!orderedItems.length) {
      gridHost.appendChild(el("div", { class: "ic-hmark-empty" }, "该手绘图注项目中暂无图片画板。"));
      return;
    }

    const grid = el("div", { class: "ic-hmark-grid" });
    orderedItems.forEach((it, idx) => {
      const checked = selectedIds.has(it.id);
      const rawUrl = variant === "raw" ? (it.rawPreviewUrl || it.previewUrl) : it.previewUrl;
      const src = withAuthToken(rawUrl);
      const fallbackRawSrc = withAuthToken(it.rawPreviewUrl || "");
      const card = el("div", {
        class: "ic-hmark-card" + (checked ? " is-selected" : ""),
        draggable: "true",
        title: "点击选中/取消，拖拽可调整插入正文顺序",
      });

      card.addEventListener("dragstart", (e) => {
        dragItemId = it.id;
        card.classList.add("is-dragging");
        if (e.dataTransfer) {
          e.dataTransfer.effectAllowed = "move";
          e.dataTransfer.setData("text/plain", it.id);
        }
      });
      card.addEventListener("dragend", () => {
        dragItemId = "";
        card.classList.remove("is-dragging");
      });
      card.addEventListener("dragover", (e) => {
        if (!dragItemId || dragItemId === it.id) return;
        e.preventDefault();
        card.classList.add("is-dragover");
      });
      card.addEventListener("dragleave", () => {
        card.classList.remove("is-dragover");
      });
      card.addEventListener("drop", (e) => {
        e.preventDefault();
        card.classList.remove("is-dragover");
        if (!dragItemId || dragItemId === it.id) return;
        const fromIdx = orderedItems.findIndex((x) => x.id === dragItemId);
        const toIdx = orderedItems.findIndex((x) => x.id === it.id);
        moveItem(fromIdx, toIdx);
      });

      card.addEventListener("click", (e) => {
        if (e.target.closest("button")) return;
        if (selectedIds.has(it.id)) selectedIds.delete(it.id);
        else selectedIds.add(it.id);
        renderToolbar();
        renderGrid();
        syncFooter();
      });

      const badgeText = it.isGif
        ? "GIF"
        : (it.annotationCount > 0 ? `标注×${it.annotationCount}` : (it.hasEdits ? "已修饰" : "原图"));

      const imgEl = el("img", { src, alt: it.title || "" });
      imgEl.addEventListener("error", () => {
        if (variant === "rendered" && fallbackRawSrc && imgEl.dataset.fallbackTried !== "1") {
          imgEl.dataset.fallbackTried = "1";
          imgEl.src = fallbackRawSrc;
        }
      });
      const thumb = el("div", { class: "ic-hmark-thumb" },
        imgEl,
        el("span", { class: "ic-hmark-check" }, checked ? "✓" : ""),
        el("span", { class: "ic-hmark-num" }, String(idx + 1).padStart(2, "0")),
        el("button", {
          type: "button",
          class: "ic-hmark-zoom-btn",
          title: "放大预览并查看标注内容",
          onClick: (e) => {
            e.stopPropagation();
            openHmarkPreviewLightbox(it, variant);
          },
        }, "🔍")
      );

      const moveBtns = el("div", { class: "ic-hmark-order-btns" },
        idx > 0
          ? el("button", {
              type: "button",
              class: "ic-hmark-ord-btn",
              title: "前移一位",
              onClick: (e) => { e.stopPropagation(); moveItem(idx, idx - 1); },
            }, "←")
          : null,
        idx < orderedItems.length - 1
          ? el("button", {
              type: "button",
              class: "ic-hmark-ord-btn",
              title: "后移一位",
              onClick: (e) => { e.stopPropagation(); moveItem(idx, idx + 1); },
            }, "→")
          : null
      );

      const calloutList = Array.isArray(it.calloutTexts) ? it.calloutTexts : [];
      const meta = el("div", { class: "ic-hmark-card-meta" },
        el("div", { class: "ic-hmark-card-top" },
          el("span", { class: "ic-hmark-card-title", title: it.title }, it.title || `画板 ${idx + 1}`),
          moveBtns
        ),
        el("div", { class: "ic-hmark-card-sub" },
          el("span", { class: "ic-hmark-kind-pill" + (it.hasEdits || it.isGif ? " is-mark" : "") }, badgeText),
          it.sectionTitle ? el("span", { class: "ic-hmark-sec-pill" }, it.sectionTitle) : null
        ),
        calloutList.length
          ? el("div", { class: "ic-hmark-card-callouts", title: calloutList.join("\n") }, calloutList.join(" · "))
          : null
      );

      card.append(thumb, meta);
      grid.appendChild(card);
    });
    gridHost.appendChild(grid);
  }

  async function loadProject(rawPath, autoRenderMissing = true) {
    const clean = String(rawPath || "").trim();
    if (!clean) return;
    const myGen = ++renderGen;
    loading = true;
    loadError = "";
    backgroundRendering = false;
    renderToolbar();
    renderGrid();
    syncFooter();
    try {
      const quick = await api("POST", "/api/article/vault/inspect-hmark", {
        projectPath: clean,
        renderMissing: false,
      });
      if (myGen !== renderGen) return;
      summary = quick;
      orderedItems = Array.isArray(quick?.items) ? [...quick.items] : [];
      selectedIds.clear();
      orderedItems.forEach((it) => selectedIds.add(it.id));
      const hasExtractedCallouts = orderedItems.some((it) => Array.isArray(it.calloutTexts) && it.calloutTexts.length > 0);
      if (hasExtractedCallouts) {
        includeCaptions = true;
        captionChk.checked = true;
      }
      pathInput.value = quick.dir || clean;
      loading = false;

      const needsBgRender = autoRenderMissing && quick.hasMarkExe && orderedItems.some((it) => it.hasEdits && !it.isGif && !it.renderedAvailable);
      backgroundRendering = needsBgRender;
      renderRecentBar();
      renderToolbar();
      renderNotesAndWarnings();
      renderGrid();
      syncFooter();

      if (needsBgRender) {
        api("POST", "/api/article/vault/inspect-hmark", {
          projectPath: quick.dir || clean,
          renderMissing: true,
        }).then((fresh) => {
          if (myGen !== renderGen) return;
          backgroundRendering = false;
          if (fresh?.items) {
            const byId = new Map(fresh.items.map((x) => [x.id, x]));
            orderedItems = orderedItems.map((old) => {
              const upd = byId.get(old.id);
              if (!upd) return old;
              return {
                ...upd,
                previewUrl: `${upd.previewUrl}&_v=${Date.now()}`,
              };
            });
            summary = { ...fresh, items: orderedItems };
          }
          renderToolbar();
          renderNotesAndWarnings();
          renderGrid();
        }).catch(() => {
          if (myGen !== renderGen) return;
          backgroundRendering = false;
          renderToolbar();
        });
      }
    } catch (err) {
      if (myGen !== renderGen) return;
      loading = false;
      loadError = err?.message || "读取手绘图注项目失败";
      backgroundRendering = false;
      summary = null;
      orderedItems = [];
      selectedIds.clear();
      renderToolbar();
      renderGrid();
      syncFooter();
      toast(loadError);
    }
  }

  async function handleImportSubmit() {
    if (importing || !summary?.dir || selectedIds.size === 0) return;
    const chosenIds = orderedItems.filter((it) => selectedIds.has(it.id)).map((it) => it.id);
    if (!chosenIds.length) return;
    importing = true;
    syncFooter();
    try {
      const res = await api("POST", "/api/article/vault/import-hmark", {
        projectPath: summary.dir,
        notePath: notePath || "",
        itemIds: chosenIds,
        variant,
      });
      closeModal();
      await onImported?.({
        ...res,
        insertMode,
        includeCaptions,
      });
    } catch (err) {
      importing = false;
      syncFooter();
      toast(err?.message || "导入图片失败");
    }
  }

  const body = el("div", { class: "ic-hmark-modal-body" },
    el("div", { class: "ic-hmark-path-row" },
      pathInput,
      pasteBtn,
      loadBtn,
      browseBtn
    ),
    recentBar,
    toolbarBar,
    warningBanner,
    notesStrip,
    gridHost
  );

  showModal("📌 导入手绘图注的图片", body, [footerNode], { className: "modal-hmark-import" });
  renderRecentBar();
  renderGrid();
  syncFooter();

  // Fetch recent handraw-mark projects + check OS clipboard for a copied project path.
  api("GET", "/api/article/vault/hmark-recent").then((res) => {
    recentProjects = Array.isArray(res?.projects) ? res.projects : [];
    activeRecentId = String(res?.activeProjectId || "");
    renderRecentBar();
    const explicit = String(initialPath || "").trim();
    const clipDir = String(res?.clipboardDir || "").trim();
    if (explicit) {
      pathInput.value = explicit;
      void loadProject(explicit, true);
    } else if (clipDir) {
      pathInput.value = clipDir;
      void loadProject(clipDir, true);
      toast(`已自动读取剪贴板中的项目「${res.clipboardName || "手绘图注"}」`);
    } else if (recentProjects.length > 0 && !pathInput.value.trim()) {
      pathInput.value = recentProjects[0].dir;
      void loadProject(recentProjects[0].dir, true);
    }
  }).catch(() => {
    if (String(initialPath || "").trim()) {
      void loadProject(initialPath, true);
    }
  });
}
