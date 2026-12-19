import { renderAtlas } from "./atlas.js";
import { el, prefetchApi, packImg, localImg, openDialogModal, closeDialogModal } from "../api.js";
import { warmResourceThumbs, loadResourceRanking, rankResourceItems, resourceId, resourceName } from "./studio-controls.js";

export async function warmStudioGallery() {
  const load = async kind => {
    const [res, mine, ranking] = await Promise.all([
      prefetchApi("/api/resources/" + kind + "s"),
      prefetchApi("/api/mine/" + kind + "s"),
      loadResourceRanking(kind),
    ]);
    const personal = mine?.items || [];
    const published = new Set(personal.map(v => v.published?.code?.toUpperCase()).filter(Boolean));
    const rest = (res?.items || []).filter(v => v.source !== "mine" && !published.has(resourceId(v).toUpperCase()));
    return [...personal.map(v => ({ ...v, source: "mine" })), ...rankResourceItems(rest, ranking)];
  };
  void prefetchApi("/api/resources/summary");
  const styles = load("style"), layouts = load("layout");
  for (const kind of ["colors", "tones"]) void prefetchApi("/api/resources/" + kind);
  const [a, b] = await Promise.all([styles, layouts]);
  const first = [];
  for (let i = 0; i < 24; i++) {
    if (a[i]) first.push(a[i]);
    if (b[i]) first.push(b[i]);
  }
  warmResourceThumbs(first, first.length, v => v.source === "mine" ? localImg(v.image) : packImg(v.image));
}

function inkPath(d) {
  const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  svg.setAttribute("viewBox", "0 0 24 24");
  svg.setAttribute("aria-hidden", "true");
  const path = document.createElementNS(svg.namespaceURI, "path");
  path.setAttribute("d", d);
  svg.append(path);
  return svg;
}

export function studioGalleryButton(ctx, catalog, snapshot) {
  const trigger = el("button", {
    type: "button", class: "sc-gallery-open", "aria-haspopup": "dialog",
    title: "全屏挑选画风、图型、主题色和影调",
    onClick: () => openStudioGallery(trigger, ctx, catalog, snapshot()),
  }, inkPath("M5 4L21 3L22 18L6 19ZM2 8L3 22L18 21M6 15L10 11L14 14L18 9L21 13M12 8a1.5 1.5 0 1 1-3 0a1.5 1.5 0 1 1 3 0"),
  el("strong", null, "全屏挑选"), el("span", null, "画风 · 图型"),
  inkPath("M3 9V3H9M15 3H21V9M21 15V21H15M9 21H3V15"));
  return trigger;
}

async function openStudioGallery(trigger, ctx, catalog, snapshot) {
  const tabs = { style: "styles", layout: "layouts", color: "colors", tone: "tones" };
  const labels = { style: snapshot.styleLabel, layout: "图型", color: "主题色", tone: "影调" };
  const changes = {};
  const data = new Map();
  const abort = new AbortController();
  const content = el("div", { class: "sc-gallery-content" });
  const tray = el("div", { class: "sc-gallery-tray", "aria-live": "polite" });
  const close = () => closeDialogModal(dialog);
  const apply = el("button", { type: "button", class: "btn btn-primary", disabled: true, onClick: () => {
    for (const [key, id] of Object.entries(changes)) {
      const list = catalog[tabs[key]];
      const entry = data.get(key + ":" + id);
      if (entry && !list.some(v => resourceId(v) === id)) list.push(entry);
    }
    snapshot.apply(changes);
    close();
  } }, "应用并返回");
  const dialog = el("dialog", { class: "sc-gallery-full", "aria-label": "全屏挑选画风与图型" },
    el("header", null, el("button", { type: "button", class: "btn btn-sm", onClick: close }, "← 返回生图"),
      el("strong", null, "风格画廊"), el("small", null, "Esc 取消")),
    content, el("footer", null, tray, apply));
  dialog.addEventListener("close", () => {
    abort.abort();
    dialog.remove();
    trigger.focus({ preventScroll: true });
  }, { once: true });

  function syncButton(btn) {
    const { key, id } = btn.dataset;
    const selected = (changes[key] || snapshot.values[key]) === id;
    btn.classList.toggle("btn-primary", selected);
    btn.setAttribute("aria-pressed", String(selected));
    btn.textContent = selected ? "✓ 已选" : "选用";
  }
  function refresh() {
    content.querySelectorAll(".sc-gallery-pick").forEach(syncButton);
    apply.disabled = !Object.keys(changes).length;
    tray.replaceChildren(...Object.keys(tabs).map(key => {
      const id = changes[key] || snapshot.values[key];
      const entry = data.get(key + ":" + id) || catalog[tabs[key]].find(v => resourceId(v) === id);
      const label = resourceName(entry) || id || "未指定";
      return el("button", { type: "button", title: labels[key] + " · " + label,
        class: changes[key] ? "is-changed" : "",
        onClick: () => content.querySelector(`.atlas-tabs [data-tab="${tabs[key]}"]`)?.click(),
      }, el("small", null, labels[key]), el("span", null, label));
    }));
  }
  function pick(key, id) {
    if (changes[key] === id || snapshot.values[key] === id) delete changes[key];
    else changes[key] = id;
    refresh();
  }
  const galleryCtx = {
    ...ctx,
    gallerySignal: abort.signal,
    pickResource(key, item) {
      const id = resourceId(item);
      data.set(key + ":" + id, item);
      const btn = el("button", { type: "button", class: "btn btn-sm sc-gallery-pick",
        dataset: { key, id }, onClick: () => pick(key, id) });
      syncButton(btn);
      return btn;
    },
    go(view, params = {}) {
      const key = Object.keys(tabs).find(k => params[k]);
      if (view === "create" && key) {
        if (changes[key] !== params[key]) pick(key, params[key]);
        return;
      }
      close();
      ctx.go(view, params);
    },
  };
  trigger.closest(".creation-page").append(dialog);
  openDialogModal(dialog);
  refresh();
  content.append(el("p", { class: "muted" }, "正在加载画廊…"));
  try {
    if (dialog.open) await renderAtlas(content, galleryCtx, { tab: snapshot.tab, q: "", group: "" });
  } catch (e) {
    content.textContent = e.message || "画廊暂时无法加载，请返回后重试";
  }
}
