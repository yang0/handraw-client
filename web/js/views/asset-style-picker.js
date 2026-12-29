import { api, clear, el, toast } from "../api.js";
import { isResourceLockedItem, RESOURCES_UNLOCKED_EVENT, unlockSingleAssetWithGuide } from "../economy.js";
import { openResourceDialog, resourceId, resourceName, resourceThumbUrl } from "./studio-controls.js";

let sharedStylesCache = [];
let sharedStylesPromise = null;
const activeCoverButtons = new Set();

if (typeof window !== "undefined") {
  window.addEventListener(RESOURCES_UNLOCKED_EVENT, (ev) => {
    const codes = new Set((ev?.detail?.codes || []).map((c) => String(c || "").trim().toUpperCase()).filter(Boolean));
    if (codes.size && sharedStylesCache.length) {
      for (const st of sharedStylesCache) {
        const rid = String(resourceId(st) || "").trim().toUpperCase();
        const cc = String(st?.communityCode || "").trim().toUpperCase();
        if (codes.has(rid) || (cc && codes.has(cc))) {
          st.unlocked = true;
        }
      }
    }
    for (const entry of Array.from(activeCoverButtons)) {
      if (!entry.wrap?.isConnected) {
        activeCoverButtons.delete(entry);
        continue;
      }
      if (codes.size && Array.isArray(entry.getStyles())) {
        for (const st of entry.getStyles()) {
          const rid = String(resourceId(st) || "").trim().toUpperCase();
          const cc = String(st?.communityCode || "").trim().toUpperCase();
          if (codes.has(rid) || (cc && codes.has(cc))) {
            st.unlocked = true;
          }
        }
      }
      entry.render();
    }
  });
}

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
  const wrap = el("span", {
    class: `ak-style-cover-wrap${compact ? " is-compact" : ""}${block ? " is-block" : ""}`,
  });
  const btn = el("button", {
    type: "button",
    class: `ak-style-cover-btn${compact ? " is-compact" : ""}${block ? " is-block" : ""}`,
  });
  const unlockBtn = el("button", {
    type: "button",
    class: `ak-style-unlock-btn hidden${compact ? " is-compact" : ""}`,
    title: "点击解锁当前所选收费画风",
    onClick: (e) => {
      e.stopPropagation();
      const effective = cur || inherit || "";
      const st = findStyleObj(styles, effective);
      if (!st || !isResourceLockedItem(st)) return;
      unlockSingleAssetWithGuide(st, {
        stacked: true,
        styles,
        actionLabel: "使用该画风",
        onUnlocked: () => {
          st.unlocked = true;
          render();
        },
      });
    },
  }, "解锁");

  const render = () => {
    clear(btn);
    const effective = cur || inherit || "";
    const st = findStyleObj(styles, effective);
    const thumb = st?.image ? resourceThumbUrl(st) : "";
    const label = st ? resourceName(st) : (effective ? `未找到画风（${effective}）` : placeholder);
    const mode = inherit === null ? caption : (cur ? "单独设置" : "跟随默认");
    const locked = Boolean(st && isResourceLockedItem(st));
    const cost = locked ? Math.max(1, Math.round(Number(st.unlockCost || 5))) : 0;
    btn.classList.toggle("is-locked", locked);
    wrap.classList.toggle("is-locked", locked);
    unlockBtn.classList.toggle("hidden", !locked);
    btn.title = [mode, label, locked ? `未解锁（需 ${cost} 积分）` : "", "点击选择画风"].filter(Boolean).join(" · ");
    btn.setAttribute("aria-label", btn.title);
    btn.setAttribute("aria-haspopup", "dialog");
    if (thumb) {
      btn.appendChild(el("img", { class: "ak-style-cover-thumb", src: thumb, alt: label }));
    } else {
      btn.appendChild(el("span", { class: "ak-style-cover-thumb is-empty" }, "🎨"));
    }
    if (mode) btn.appendChild(el("span", { class: "ak-style-mode" }, mode));
    btn.appendChild(el("span", { class: "ak-style-cover-name" }, label));
    if (locked) {
      btn.appendChild(el("span", { class: "ak-style-lock-badge" }, `🔒 ${cost}积分`));
    }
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
      unlockBtn.disabled = true;
      try {
        if (await onChange?.(nextId) === false) return;
        cur = nextId;
        render();
      } catch (e) {
        toast(e.message || "画风保存失败，请重试", { type: "error" });
      } finally {
        btn.disabled = false;
        unlockBtn.disabled = false;
      }
    }, { allowClear, empty });
  });
  const setValue = (nextId) => { cur = String(nextId || "").trim(); render(); };
  const getValue = () => cur;
  wrap.setValue = setValue;
  wrap.getValue = getValue;
  wrap.click = () => btn.click();
  wrap.focus = (opts) => btn.focus(opts);
  btn.setValue = setValue;
  btn.getValue = getValue;
  Object.defineProperty(wrap, "disabled", {
    get: () => btn.disabled,
    set: (v) => {
      btn.disabled = Boolean(v);
      unlockBtn.disabled = Boolean(v);
    },
  });
  wrap.append(btn, unlockBtn);
  activeCoverButtons.add({ wrap, render, getStyles: () => styles });
  if (!styles.length) void loadAllStyles().then(list => { styles = list; render(); });
  render();
  return wrap;
}
