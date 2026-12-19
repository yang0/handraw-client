import { el, localImg } from "../api.js";
import { openMediaLightbox } from "../lightbox.js";
import { chapterLook, includedInChapter } from "./asset-looks.js";

function indexAssets(kit, keys) {
  const names = new Map();
  for (const [items, label, color] of [
    [kit.characters, "角色", "#bd5135"],
    [kit.props, "道具", "#a17028"],
    [kit.scenes, "场景", "#377a70"],
  ]) {
    for (const item of items || []) {
      if (!item.name || (keys.length && !keys.some(k => includedInChapter(item, k)))) continue;
      const linked = keys.some(k => item.chapterKeys?.includes(k));
      const view = item.looks?.length ? chapterLook(item, keys)
        : item.variants?.find(v => v.id === item.activeVariantId) || item.variants?.[0] || item;
      const entry = { item, label, color, view };
      for (const raw of [item.name, ...(item.aliases || [])]) {
        const name = raw?.trim();
        if (!name || name === "null" || (name !== item.name && Array.from(name).length < 2)) continue;
        const rank = (name === item.name ? 2 : 0) + Number(linked);
        const prev = names.get(name);
        if (!prev || rank > prev.rank) names.set(name, { rank, entry });
        else if (prev.rank === rank && prev.entry !== entry) prev.entry = null;
      }
    }
  }
  return names;
}

export function markReaderAssets(scroll, kit, chapter) {
  const keys = [chapter.key, ...(chapter.sourceChapters || [])].filter(Boolean);
  const names = indexAssets(kit, keys);
  const terms = [...names.keys()].filter(n => names.get(n).entry).sort((a, b) => b.length - a.length);
  if (!terms.length) return;
  const pattern = new RegExp(terms.map(n => n.replace(/[.*+?^$}{()|[\]\\]/g, "\\$&")).join("|"), "g");
  const originals = [];
  const seen = new Set();
  for (const prose of scroll.querySelectorAll(".nsr-prose")) {
    const walker = document.createTreeWalker(prose, NodeFilter.SHOW_TEXT);
    const nodes = [];
    while (walker.nextNode()) nodes.push(walker.currentNode);
    for (const node of nodes) {
      const text = node.data;
      let offset = 0;
      const frag = document.createDocumentFragment();
      for (const match of text.matchAll(pattern)) {
        const name = match[0];
        const { item, color } = names.get(name).entry;
        const mark = el("span", { class: "nsr-mention", tabindex: seen.has(item) ? "-1" : "0" }, name);
        seen.add(item);
        mark.style.setProperty("--mark-color", color);
        mark.style.setProperty("--mark-bg", color + "20");
        frag.append(text.slice(offset, match.index), mark);
        offset = match.index + name.length;
      }
      if (!offset) continue;
      frag.append(text.slice(offset));
      const holder = el("span");
      holder.append(frag);
      originals.push([holder, node]);
      node.replaceWith(holder);
    }
  }

  let timer, card;
  function hide() {
    clearTimeout(timer);
    card?.remove();
    card = null;
  }
  function show(mark) {
    const { item, label, color, view } = names.get(mark.textContent).entry;
    const ref = view.refSpecs?.[0] || (view === item.looks?.[0] || item.variants ? item.refSpecs?.[0] : null);
    const path = ref?.path || ref?.localPath;
    const box = el("aside", { class: "nsr-asset-preview", role: "tooltip" },
      el("div", { class: "nsr-preview-head" },
        el("small", { style: { background: color } }, label),
        el("strong", null, item.name),
        el("span", null, [view.label || item.roleTag, view.needsUpdate ? "待更新" : ""].filter(Boolean).join(" · "))
      )
    );
    function place() {
      if (card !== box) return;
      const r = mark.getBoundingClientRect();
      const { offsetWidth: w, offsetHeight: h } = box;
      box.style.left = Math.max(12, Math.min(innerWidth - w - 12, r.left + (r.width - w) / 2)) + "px";
      box.style.top = Math.max(12, r.bottom + h + 24 <= innerHeight ? r.bottom + 10 : r.top - h - 10) + "px";
    }
    function describe() {
      box.append(el("p", null, view.appearance || view.description || item.appearance || item.description || item.baseFeatures || "暂无文字设定"));
      place();
    }
    card = box;
    document.body.append(box);
    if (path) {
      const img = el("img", { alt: item.name });
      img.onload = place;
      img.onerror = () => { img.remove(); describe(); };
      img.className = "nsr-preview-image";
      img.title = "点击放大查看";
      img.tabIndex = 0;
      const open = (event) => {
        event.preventDefault();
        event.stopPropagation();
        openMediaLightbox({ items: [{ path, title: item.name || "资产预览" }], title: item.name || "资产预览" });
      };
      img.addEventListener("click", open);
      img.addEventListener("keydown", event => { if (event.key === "Enter" || event.key === " ") open(event); });
      box.append(img);
      img.src = localImg(path, 720);
      place();
    } else describe();
  }
  const controller = new AbortController();
  const { signal } = controller;
  for (const event of ["pointerover", "focusin", "click"]) {
    scroll.addEventListener(event, e => {
      const mark = e.target.closest(".nsr-mention");
      hide();
      if (mark) timer = setTimeout(() => show(mark), event === "pointerover" ? 120 : 0);
    }, { signal });
  }
  for (const event of ["pointerout", "focusout", "scroll"]) scroll.addEventListener(event, hide, { signal, capture: true });
  window.addEventListener("resize", hide, { signal });
  window.addEventListener("keydown", e => { if (e.key === "Escape") hide(); }, { signal });
  return () => {
    controller.abort();
    hide();
    for (const [holder, node] of originals) holder.replaceWith(node);
  };
}
