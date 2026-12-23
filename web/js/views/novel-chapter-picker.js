import { clear, closeModal, el, toast } from "../api.js";
import { showModal } from "../api.js";

/**
 * Shared multi-select novel chapter picker modal used by both Novel Asset Scan and Asset Kits (#682).
 */
export function openChapterFilterModal({
  title = "📖 按章节筛选资产（可多选）",
  subtitle = "",
  volumes = [],
  flatChapters = [],
  selectedKeys = [],
  currentChapterKey = "",
  onApply = null,
  scanLimit = 0,
  rangeStartKey = "",
} = {}) {
  const items = [];
  if (Array.isArray(volumes) && volumes.length > 0) {
    volumes.forEach((v) => {
      (v.chapters || []).forEach((ch) => {
        items.push({
          idx: items.length + 1,
          key: ch.key,
          title: ch.title || ch.key,
          volDir: v.dir || "",
          volTitle: v.title || "",
          hasAdaptation: Boolean(ch.hasAdaptation),
        });
      });
    });
  } else {
    (flatChapters || []).forEach((ch) => {
      items.push({
        idx: items.length + 1,
        key: ch.key,
        title: ch.title || ch.key,
        volDir: ch.volumeDir || "",
        volTitle: "",
        hasAdaptation: Boolean(ch.hasAdaptation),
      });
    });
  }

  if (!items.length) {
    toast("当前小说项目暂无章节目录", { type: "warn" });
    return;
  }

  const byKey = new Map(items.map(it => [it.key, it]));
  const selected = new Set(selectedKeys.filter(k => byKey.has(k)));
  let start = byKey.get(rangeStartKey);
  let onlySelected = false;
  const rangeHint = el("div", { class: "ns-pick-range" });
  const reviewBtn = el("button", { type: "button", class: "btn btn-sm nsrw-bm-qbtn", onClick: () => {
    onlySelected = !onlySelected;
    query = searchIn.value = "";
    filterVol = "";
    if (volSel) volSel.value = "";
    lastClickedFilteredIdx = -1;
    listEl.scrollTop = 0;
    renderList();
  } }, "只看已选");
  const curIdx = Math.max(0, items.findIndex((x) => x.key === currentChapterKey));
  let query = "";
  let filterVol = "";
  let renderLimit = Math.max(300, curIdx + 120, (byKey.get(selectedKeys[0])?.idx || 0) + 20);
  let lastClickedFilteredIdx = -1;
  let filtered = items.slice();

  const searchIn = el("input", {
    type: "search",
    class: "input nsrw-bm-search",
    placeholder: "搜索章节标题或序号…",
    "aria-label": "搜索章节",
  });
  const volSel = volumes.length > 1 ? el("select", { class: "select select-sm", "aria-label": "按分卷筛选" },
    el("option", { value: "" }, `全部分卷（${items.length}）`),
    ...volumes.map((v) => el("option", { value: v.dir || "" }, `${v.title}（${v.totalChapters || (v.chapters || []).length}）`))
  ) : null;

  const fromIn = el("input", { type: "number", class: "input nsrw-bm-num mono", min: "1", max: String(items.length), value: String(curIdx + 1), "aria-label": "起始序号" });
  const toIn = el("input", { type: "number", class: "input nsrw-bm-num mono", min: "1", max: String(items.length), value: String(Math.min(items.length, curIdx + 5)), "aria-label": "结束序号" });

  const listEl = el("div", { class: "nsrw-bm-list" });
  const summaryEl = el("span", { class: "nsrw-bm-summary" });

  const cancelBtn = el("button", { type: "button", class: "btn btn-sm", onClick: closeModal }, "取消");
  const clearAllBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    onClick: () => {
      closeModal();
      onApply?.([]);
    },
  }, "清除筛选（看全部）");
  const applyBtn = el("button", {
    type: "button",
    class: "btn btn-sm btn-primary",
    onClick: () => {
      const ordered = items.filter((it) => selected.has(it.key)).map((it) => it.key);
      closeModal();
      onApply?.(ordered);
    },
  }, "应用筛选");

  function updateSummary() {
    reviewBtn.textContent = onlySelected ? "返回全部" : `只看已选 (${selected.size})`;
    reviewBtn.setAttribute("aria-pressed", String(onlySelected));
    if (scanLimit) {
      applyBtn.disabled = !selected.size || selected.size > scanLimit;
      applyBtn.textContent = `确定盘点范围 (${selected.size})`;
      summaryEl.textContent = selected.size > scanLimit
        ? `单次最多 ${scanLimit} 章，已超出 ${selected.size - scanLimit} 章`
        : `已选 ${selected.size} / ${scanLimit} 章`;
      return;
    }
    if (selected.size === 0) {
      summaryEl.textContent = "未勾选章节（留空应用将浏览全部资产）";
      applyBtn.textContent = "浏览全部资产";
    } else {
      summaryEl.textContent = `已选 ${selected.size} 章`;
      applyBtn.textContent = `仅看这 ${selected.size} 章的资产`;
    }
  }

  function syncVisibleRowStates() {
    if (onlySelected) { renderList(); return; }
    listEl.querySelectorAll(".nsrw-bm-row").forEach((row) => {
      const k = row.dataset.key;
      const on = selected.has(k);
      row.classList.toggle("is-selected", on);
      const chk = row.querySelector('input[type="checkbox"]');
      if (chk) chk.checked = on;
    });
    updateSummary();
  }

  function renderList() {
    clear(rangeHint);
    if (start) rangeHint.append(
      el("span", null, `起点 · ${start.volTitle} ${start.title}，选择终点将包含中间所有章节`),
      el("button", { type: "button", class: "pc-link-btn", onClick: () => { start = null; renderList(); } }, "取消起点")
    );
    const q = query.trim().toLowerCase();
    filtered = items.filter((it) => {
      if (onlySelected && !selected.has(it.key)) return false;
      if (filterVol && it.volDir !== filterVol) return false;
      if (q && !it.title.toLowerCase().includes(q) && !String(it.idx).includes(q)) return false;
      return true;
    });
    const scroll = listEl.scrollTop;
    clear(listEl);
    if (!filtered.length) {
      listEl.appendChild(el("div", { class: "nsrw-bm-empty muted" }, "没有符合条件的章节"));
      updateSummary();
      return;
    }
    const slice = filtered.slice(0, renderLimit);
    const frag = document.createDocumentFragment();
    slice.forEach((it, fIdx) => {
      const on = selected.has(it.key);
      const chk = el("input", { type: "checkbox", checked: on, "aria-label": it.title });
      const rangeBtn = scanLimit ? el("button", {
        type: "button", class: "pc-link-btn ns-pick-end",
        onClick: e => {
          e.stopPropagation();
          if (start) {
            const lo = Math.min(start.idx, it.idx), hi = Math.max(start.idx, it.idx);
            const range = items.slice(lo - 1, hi);
            if (range.length > scanLimit) {
              toast(`这段共 ${range.length} 章，单次最多 ${scanLimit} 章，请选近一些的终点`, { type: "warn" });
              return;
            }
            range.forEach(ch => selected.add(ch.key));
            start = null;
          } else {
            start = it;
          }
          lastClickedFilteredIdx = -1;
          renderList();
        },
      }, start ? "选到这里" : "设为起点") : null;
      const row = el("div", {
        class: "nsrw-bm-row" + (on ? " is-selected" : "") + (it.key === currentChapterKey ? " is-current" : ""),
        dataset: { key: it.key },
        onClick: (e) => {
          const nextVal = e.target === chk ? chk.checked : !selected.has(it.key);
          if (e.shiftKey && lastClickedFilteredIdx >= 0 && lastClickedFilteredIdx < filtered.length) {
            const lo = Math.min(lastClickedFilteredIdx, fIdx);
            const hi = Math.max(lastClickedFilteredIdx, fIdx);
            for (let i = lo; i <= hi; i++) {
              if (nextVal) selected.add(filtered[i].key);
              else selected.delete(filtered[i].key);
            }
          } else {
            if (nextVal) selected.add(it.key);
            else selected.delete(it.key);
          }
          lastClickedFilteredIdx = fIdx;
          syncVisibleRowStates();
        },
      },
        chk,
        el("span", { class: "nsrw-bm-idx mono muted" }, String(it.idx).padStart(3, "0")),
        el("span", { class: "nsrw-bm-title", title: it.title }, it.title),
        it.key === currentChapterKey ? el("span", { class: "nsrw-bm-cur-tag" }, "当前") : null,
        volumes.length > 1 && it.volTitle ? el("span", { class: "nsrw-bm-vol muted" }, it.volTitle) : null,
        it.hasAdaptation
          ? el("span", { class: "anb-st is-prog" }, "已改写")
          : el("span", { class: "anb-st is-draft" }, "原作"),
        rangeBtn
      );
      frag.appendChild(row);
    });
    if (filtered.length > slice.length) {
      const rem = filtered.length - slice.length;
      frag.appendChild(el("div", { class: "nsrw-bm-more" },
        el("span", { class: "muted", style: { fontSize: "12px" } }, `还有 ${rem} 章未展开`),
        el("button", { type: "button", class: "btn btn-sm", onClick: () => { renderLimit += 400; renderList(); } }, `展开更多（+${Math.min(400, rem)} 章）`)
      ));
    }
    listEl.appendChild(frag);
    listEl.scrollTop = scroll;
    updateSummary();
  }

  searchIn.addEventListener("input", () => { query = searchIn.value; lastClickedFilteredIdx = -1; listEl.scrollTop = 0; renderList(); });
  volSel?.addEventListener("change", () => { filterVol = volSel.value; lastClickedFilteredIdx = -1; listEl.scrollTop = 0; renderList(); });

  const pickFirstN = (n) => {
    const start = currentChapterKey ? curIdx : 0;
    let added = 0;
    for (let i = start; i < items.length && added < n; i++) {
      selected.add(items[i].key);
      added++;
    }
    if (start + n > renderLimit) { renderLimit = Math.max(renderLimit, start + n + 20); renderList(); }
    else syncVisibleRowStates();
  };

  const quickRow = el("div", { class: "nsrw-bm-quick" },
    el("div", { class: "row", style: { gap: "5px", flexWrap: "wrap", alignItems: "center" } },
      currentChapterKey ? el("button", {
        type: "button",
        class: "btn btn-sm nsrw-bm-qbtn",
        onClick: () => { start = null; selected.clear(); selected.add(currentChapterKey); onlySelected = Boolean(scanLimit); query = searchIn.value = ""; filterVol = ""; if (volSel) volSel.value = ""; lastClickedFilteredIdx = -1; renderList(); },
      }, "仅当前章") : null,
      el("button", { type: "button", class: "btn btn-sm nsrw-bm-qbtn", onClick: () => { filtered.forEach((it) => selected.add(it.key)); syncVisibleRowStates(); } }, "全选当前"),
      el("button", { type: "button", class: "btn btn-sm nsrw-bm-qbtn", onClick: () => { start = null; selected.clear(); onlySelected = false; lastClickedFilteredIdx = -1; renderList(); } }, "清空"),
      el("button", { type: "button", class: "btn btn-sm nsrw-bm-qbtn", onClick: () => pickFirstN(5) }, currentChapterKey ? "+ 含当前共 5 章" : "选前 5 章"),
      el("button", { type: "button", class: "btn btn-sm nsrw-bm-qbtn", onClick: () => pickFirstN(10) }, currentChapterKey ? "+ 含当前共 10 章" : "选前 10 章")
    ),
    scanLimit ? reviewBtn : el("div", { class: "row", style: { gap: "4px", alignItems: "center", fontSize: "11.5px" } },
      el("span", { class: "muted" }, "序号"),
      fromIn,
      el("span", { class: "muted" }, "–"),
      toIn,
      el("button", {
        type: "button",
        class: "btn btn-sm nsrw-bm-qbtn",
        onClick: () => {
          const a = Math.max(1, parseInt(fromIn.value, 10) || 1);
          const b = Math.min(items.length, parseInt(toIn.value, 10) || a);
          const lo = Math.min(a, b);
          const hi = Math.max(a, b);
          for (let i = lo - 1; i < hi; i++) selected.add(items[i].key);
          if (hi > renderLimit) { renderLimit = Math.max(renderLimit, hi + 20); renderList(); }
          else syncVisibleRowStates();
        },
      }, "勾选区间")
    )
  );

  const body = el("div", { class: "nsrw-bm-body" + (scanLimit ? " ns-scan-picker" : "") },
    subtitle ? el("div", { class: "nsrw-bm-recipe" }, el("span", null, subtitle)) : null,
    el("div", { class: "nsrw-bm-toolbar" },
      el("div", { class: "nsrw-bm-filter-row" }, searchIn, volSel),
      quickRow, rangeHint
    ),
    listEl,
    el("div", { class: "nsrw-bm-footbar" },
      el("span", { class: "muted", style: { fontSize: "11.5px" } }, scanLimit ? "点击勾选，按住 Shift 连选。跨卷可先设起点，再搜索终点。" : "支持 Shift + 点击连选多章；不选则浏览全部资产"),
      summaryEl
    )
  );

  renderList();
  const footer = !scanLimit && Array.isArray(selectedKeys) && selectedKeys.length > 0
    ? [cancelBtn, clearAllBtn, applyBtn]
    : [cancelBtn, applyBtn];
  showModal(title, body, footer, { className: "nsrw-batch-modal" });
  requestAnimationFrame(() => {
    const curRow = listEl.querySelector(".nsrw-bm-row.is-selected") || listEl.querySelector(".nsrw-bm-row.is-current");
    if (curRow) curRow.scrollIntoView({ block: "center" });
    searchIn.focus({ preventScroll: true });
  });
}
