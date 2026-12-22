import { api, clear, el, toast } from "../api.js";
import { openResourceDialog, resourceId, resourceName, resourceThumbUrl } from "./studio-controls.js";

let sharedStylesCache = [];
let sharedStylesPromise = null;

export async function loadAllStyles(force = false) {
  if (!force && sharedStylesCache.length > 0) return sharedStylesCache;
  if (!force && sharedStylesPromise) return sharedStylesPromise;
  sharedStylesPromise = Promise.all([
    api("GET", "/api/resources/styles").catch(() => ({ items: [] })),
    api("GET", "/api/mine/styles").catch(() => ({ items: [] })),
  ]).then(([pubRes, mineRes]) => {
    const map = new Map();
    for (const st of [...(mineRes?.items || []), ...(pubRes?.items || [])]) {
      const id = String(resourceId(st) || "").trim().toUpperCase();
      if (!id || map.has(id)) continue;
      map.set(id, st);
    }
    sharedStylesCache = Array.from(map.values());
    return sharedStylesCache;
  }).finally(() => {
    sharedStylesPromise = null;
  });
  return sharedStylesPromise;
}

export function findStyleObj(styles, id) {
  const key = String(id || "").trim().toUpperCase();
  if (!key || !Array.isArray(styles)) return null;
  return styles.find((st) => {
    const rid = String(resourceId(st) || "").trim().toUpperCase();
    const cc = String(st?.communityCode || "").trim().toUpperCase();
    return rid === key || (cc && cc === key);
  }) || null;
}

function openStylePickerDialog(styles, currentId, onSelect, { allowClear = true, empty = "不指定画风" } = {}) {
  openResourceDialog({
    title: "画风",
    items: Array.isArray(styles) ? styles : [],
    selected: String(currentId || "").trim(),
    onSelect: (pickedId) => {
      if (typeof onSelect === "function") onSelect(String(pickedId || "").trim());
    },
    kind: "style",
    createKind: "style",
    allowRandom: true,
    empty: allowClear ? empty : "",
  });
}

// Resolve the target on selection: an autosave may have replaced the draft
// while the resource dialog was open.
export function createLookStyleButton(styles, look, fallback, resolveLook, scheduleSave) {
  return createStyleCoverButton({
    styles,
    value: look.styleId || "",
    inherit: fallback || "",
    empty: "跟随默认画风",
    block: true,
    onChange: id => {
      const target = resolveLook();
      if (!target) return false;
      target.styleId = id;
      target.stylePinned = !!id;
      scheduleSave();
    },
  });
}

export function createStyleCoverButton({
  styles = [],
  value = "",
  placeholder = "选择画风",
  inherit = null,
  caption = "",
  compact = false,
  block = false,
  allowClear = true,
  empty = "不指定画风",
  onChange = null,
  onClick = null,
} = {}) {
  let cur = String(value || "").trim();
  const btn = el("button", {
    type: "button",
    class: `ak-style-cover-btn${compact ? " is-compact" : ""}${block ? " is-block" : ""}`,
  });
  const render = () => {
    clear(btn);
    const effective = cur || inherit || "";
    const st = findStyleObj(styles, effective);
    const thumb = st?.image ? resourceThumbUrl(st) : "";
    const label = st ? resourceName(st) : (effective ? `未找到画风（${effective}）` : placeholder);
    const mode = inherit === null ? caption : (cur ? "单独设置" : "跟随默认");
    btn.title = [mode, label, "点击选择画风"].filter(Boolean).join(" · ");
    btn.setAttribute("aria-label", btn.title);
    btn.setAttribute("aria-haspopup", "dialog");
    if (thumb) {
      btn.appendChild(el("img", { class: "ak-style-cover-thumb", src: thumb, alt: label }));
    } else {
      btn.appendChild(el("span", { class: "ak-style-cover-thumb is-empty" }, "🎨"));
    }
    if (mode) btn.appendChild(el("span", { class: "ak-style-mode" }, mode));
    btn.appendChild(el("span", { class: "ak-style-cover-name" }, label));
    btn.appendChild(el("span", { class: "ak-style-cover-caret" }, "▾"));
  };
  btn.addEventListener("click", async () => {
    if (typeof onClick === "function") {
      onClick(cur);
      return;
    }
    const list = styles.length ? styles : await loadAllStyles();
    styles = list;
    openStylePickerDialog(list, cur || inherit, async (nextId) => {
      btn.disabled = true;
      try {
        if (await onChange?.(nextId) === false) return;
        cur = nextId;
        render();
      } catch (e) {
        toast(e.message || "画风保存失败，请重试", { type: "error" });
      } finally {
        btn.disabled = false;
      }
    }, { allowClear, empty });
  });
  btn.setValue = (nextId) => { cur = String(nextId || "").trim(); render(); };
  btn.getValue = () => cur;
  if (!styles.length) void loadAllStyles().then(list => { styles = list; render(); });
  render();
  return btn;
}
