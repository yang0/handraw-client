import { el, clear } from "../api.js";

// Static pen strokes only. All story content is appended as text nodes.
const motifs = {
  角色: "M5 28Q6 21 12 20L16 25 21 20Q27 21 28 28M11 12Q10 19 16 19T22 10L17 6Q15 10 9 11Q9 4 16 4T24 13M14 4Q12 0 18 1L20 4M8 7L26 3",
  道具: "M4 26L12 18M8 14L18 24M11 16L24 3 29 2 28 8 16 20M14 18L24 8M8 24Q2 22 3 30L8 28",
  场景: "M2 25L12 7 20 20 25 13 31 25M8 15L12 12 15 15M1 26Q12 24 29 27M10 30L22 29M23 4a3 3 0 1 0 .1 0",
};

function drawing(kind) {
  const icon = el("span", { class: "scan-ink", "aria-hidden": "true" });
  icon.innerHTML = `<svg viewBox="0 0 32 32" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><path pathLength="1" d="${motifs[kind]}"/></svg>`;
  return icon;
}

export function createScanNotebook() {
  const book = el("div", { class: "scan-sketchbook", "aria-hidden": "true" });
  book.innerHTML = `<svg viewBox="0 -4 150 104" fill="none" stroke="#563f30" stroke-linejoin="round" stroke-linecap="round" stroke-width="1.8">
    <path fill="#cf704d" d="M7 40L53 29 65 34 117 31 127 79 77 88Q70 94 61 89L9 91Z"/>
    <path fill="#efdbb6" d="M9 38L62 30 116 29 124 75 71 86 12 87Z"/>
    <path fill="#fffdf3" d="M65 36Q48 24 11 33L16 81Q46 74 69 85Q86 72 122 71L113 24Q84 23 65 36Z"/>
    <path d="M65 36L69 84M20 43Q40 37 55 43M21 50Q38 45 57 50M23 57Q35 53 44 56M26 69Q44 65 57 70M76 40Q91 34 106 34M78 49Q92 43 107 43" stroke-width="1.25"/>
    <path d="M32 78L33 96 39 91 44 95 43 78" fill="#b34528" stroke-width="1"/>
    <path class="scan-scribble" pathLength="1" stroke="#bf4727" d="M79 61Q99 55 109 57L93 60 111 61"/>
    <g class="scan-pen"><path fill="#efb855" d="M80 61L83 49 110 5Q116 1 120 10L91 55Z"/><path fill="#fff6d9" d="M80 61L83 49 91 55Z"/><path d="M83 57L81 60M88 49L111 12M106 11L115 17M110 6L119 12"/></g>
    <path d="M38 10L39 16 45 17 40 19 39 25 36 20 31 19 36 16Z" fill="#efbf54" stroke="#ab6929"/>
    <path d="M54 21L57 15M61 25L68 21M23 25L20 21" stroke="#b54d31"/>
  </svg>`;
  const caption = el("div", { class: "scan-caption" });
  const row = el("div", { class: "scan-slip-row" });
  const root = el("div", { class: "scan-journal" }, book, el("div", { class: "scan-pages" }, caption, row));
  let last = "", offset = 0, updated = 0;
  function update(job) {
    const design = job.phase === "design";
    caption.textContent = job.status === "done" ? "本次盘点 · 资产摘录" : design ? (job.currentLabel || "整理造型与设定") : (job.currentLabel || "正在翻阅章节…");
    const items = job.sketches || [];
    const signature = job.id + job.status + JSON.stringify(items);
    if (signature !== last) offset = 0;
    else if (items.length <= 1 || performance.now() - updated < 3500 || matchMedia("(prefers-reduced-motion: reduce)").matches) return;
    else offset = (offset + 1) % items.length;
    last = signature;
    updated = performance.now();
    clear(row);
    if (!items.length) {
      row.append(el("div", { class: "scan-wait" }, "等待首批线索", el("i")));
      return;
    }
    const ordered = [];
    for (const item of items) if (!ordered.some(x => x.kind === item.kind)) ordered.push(item);
    ordered.push(...items.filter(x => !ordered.includes(x)));
    for (let i = 0; i < Math.min(3, items.length); i++) {
      const item = ordered[(offset + i) % items.length];
      const stamp = item.done ? "已补全" : item.cached ? "缓存" : "";
      row.append(el("div", {
        class: "scan-slip", dataset: { kind: item.kind },
        title: [item.chapter, item.name, item.detail].filter(Boolean).join("\n"),
      },
        el("div", { class: "scan-name" }, drawing(item.kind), el("small", null, item.kind),
          el("b", null, item.name), stamp ? el("em", null, stamp) : null),
        el("div", { class: "scan-note" }, item.detail || item.chapter || item.name)
      ));
    }
  }
  return { root, update };
}
