import { api, bindRemoteImgRetry, el, localImg, toast } from "../api.js";
import { openMediaLightbox } from "../lightbox.js";
import {
  ASSET_LIBRARY_SECTIONS,
  OFFICIAL_GALLERY_CHOICES,
  OFFICIAL_GALLERY_KINDS,
  matchesOfficialChoice,
} from "./asset-library-sections.js";

function inkIcon(kind) {
  const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  const paths = {
    star: "M12 2Q13 10 22 12Q13 13 12 22Q10 13 2 12Q10 10 12 2ZM19 2V7M16.5 4.5H21.5",
    folder: "M2 7V5Q2 3 4 3H9L12 6H20Q22 6 22 8L21 19Q21 21 19 21L4 20Q2 20 2 18Z M3 10L21 9",
    photos: "M5 4L21 3L22 18L6 19Z M2 7L3 22L18 21 M6 15L10 11L14 14L18 9L21 13 M12 8a1.4 1.4 0 1 1-2.8 0a1.4 1.4 0 1 1 2.8 0",
    add: "M5 12.5L19 11.6 M11.6 5L12.4 19",
  };
  svg.setAttribute("viewBox", "0 0 24 24");
  svg.setAttribute("aria-hidden", "true");
  const path = document.createElementNS(svg.namespaceURI, "path");
  path.setAttribute("d", paths[kind]);
  svg.append(path);
  return svg;
}

export function assetGalleries(ctx, repaint, initialId, onAllMine = null) {
  let active = false, disposed = false, lastId = "", selected = "", entries = [];
  let controller, serial = 0, official = false;
  const page = el("section", { class: "ak-gallery-page" });
  const list = el("div", { class: "ak-gallery-list" });

  function drawList() {
    list.replaceChildren(...entries.map(g => el("button", {
      type: "button", class: "ak-gallery-row" + (selected === g.id ? " is-current" : ""),
      onClick: () => open(g.id),
    }, el("span", null, g.name || g.id), el("small", null, String(g.count || 0)))));
  }

  async function open(requested = "") {
    if (disposed) return;
    const seq = ++serial;
    active = true;
    official = requested === "__official__";
    selected = "";
    controller?.abort();
    controller = new AbortController();
    const { signal } = controller;
    page.replaceChildren(el("p", { class: "muted" }, official ? "正在打开官方图库…" : "正在打开扩展图库…"));
    page.scrollTop = 0;
    if (page.isConnected) page.closest(".ak-shell").querySelector(".ak-rail").replaceWith(gallery.rail());
    else repaint();
    try {
      if (official) {
        await drawOfficialGallery(page, ctx, signal);
        return;
      }
      const lib = await import("./atlas.js");
      const refresh = async () => {
        const next = await lib.installedGalleries();
        if (seq !== serial) return;
        entries = next;
        drawList();
      };
      await refresh().catch(() => { if (seq === serial) entries = []; });
      if (seq !== serial) return;
      const meta = requested === "__market__" ? null :
        entries.find(g => g.id === (requested || lastId)) || (requested ? null : entries[0]);
      const stage = el("div", { class: "ak-gallery-stage" });
      const search = el("input", { class: "input", type: "search", placeholder: "搜索这套图库…", "aria-label": "搜索这套图库" });
      page.replaceChildren(el("header", { class: "ak-gallery-head" },
        el("div", null, el("h2", null, meta ? meta.name || meta.id : "安装扩展图库"),
          el("p", null, meta ? `共 ${meta.count || 0} 项 · 选择图片查看详情` : "按需安装，随时取用。图库索引和图片仅缓存在本机。")),
        meta ? search : el("div", { class: "ak-gallery-art" }, inkIcon("photos"))), stage);
      if (meta) {
        selected = lastId = meta.id;
        drawList();
        await lib.drawExtensionGallery(stage, meta, ctx, search, signal);
      } else {
        await lib.renderGalleryMarket(stage, () => refresh().catch(() => toast("图库列表刷新失败")), id => open(id));
      }
    } catch (e) {
      if (seq === serial) page.replaceChildren(el("p", null, e.message || "加载失败"),
        el("button", { class: "btn", onClick: () => open(requested) }, "重新加载"));
    }
  }

  function leave() {
    active = false;
    serial++;
    controller?.abort();
    repaint();
  }

  const gallery = {
    page,
    get active() { return active; },
    start() { if (initialId) void open(initialId); },
    dispose() { disposed = true; serial++; controller?.abort(); },
    rail(mine) {
      const heading = (name, icon, current, click, action) => el("div", { class: "ak-library-heading" + (current ? " is-current" : "") },
        el("button", { type: "button", "aria-expanded": String(current), onClick: click }, inkIcon(icon), name), action);
      const nodes = [];
      for (const sec of ASSET_LIBRARY_SECTIONS) {
        if (sec.id === "mine") {
          nodes.push(
            heading(sec.label, sec.icon, !active, () => { if (active) leave(); }, !active && onAllMine
              ? el("button", { type: "button", class: "ak-all-assets-btn", title: `全部${sec.label}`, "aria-label": `全部${sec.label}`, onClick: e => { e.stopPropagation(); onAllMine(); } }, inkIcon("photos"))
              : null)
          );
          if (!active && mine) nodes.push(mine);
        } else if (sec.id === "official") {
          nodes.push(heading(sec.label, sec.icon, active && official, () => open("__official__")));
        } else if (sec.id === "extensions") {
          nodes.push(
            heading(sec.label, sec.icon, active && !official, () => open(), el("button", {
              class: "ak-install", type: "button", title: `安装${sec.label}`, "aria-label": `安装${sec.label}`,
              onClick: () => open("__market__"),
            }, inkIcon("add")))
          );
          if (active && !official) nodes.push(list);
        }
      }
      return el("aside", { class: "ak-rail ak-library" }, ...nodes);
    },
  };
  return gallery;
}

async function drawOfficialGallery(page, ctx, signal) {
  const result = await api("GET", "/api/resources/assets?official=1");
  if (signal.aborted) return;
  const items = result.items || [];
  const kinds = OFFICIAL_GALLERY_KINDS;
  const search = el("input", { class: "input", type: "search", placeholder: "搜索品牌、素材或编号…", "aria-label": "搜索官方图库", onInput: paint });
  const grid = el("div", { class: "ak-official-grid" });
  const filters = el("div", { class: "row" });
  let active = "";
  const choices = OFFICIAL_GALLERY_CHOICES;
  const matches = matchesOfficialChoice;
  function paint() {
    const query = search.value.trim().toLowerCase();
    const shown = items.filter(a => matches(a, active) &&
      [a.name, a.id, a.brand, a.name_en, ...(a.tags || [])].join(" ").toLowerCase().includes(query));
    filters.replaceChildren(...choices.filter(([k]) => !k || items.some(a => matches(a, k))).map(([k, label]) =>
      el("button", { type: "button", class: "pill-btn" + (active === k ? " pill-accent" : ""),
        onClick: () => { active = k; paint(); } }, label)));
    grid.replaceChildren(...shown.map((a, index) => {
      const title = a.name || a.id;
      const use = el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: async () => {
        use.disabled = true;
        use.textContent = "准备原图…";
        try {
          const res = await api("GET", "/api/resources/assets?official=1&id=" + encodeURIComponent(a.id));
          if (signal.aborted || !use.isConnected) return;
          if (!res.path) throw new Error("原图暂不可用");
          ctx.go("create", { refs: [res.path], refMeta: [{ index: 1, source: "official", localPath: res.path, label: title }] });
        } catch (err) { if (!signal.aborted) toast(err.message || "原图加载失败"); }
        finally { use.disabled = false; use.textContent = "带图创作"; }
      } }, "带图创作");
      return el("article", { class: "card ak-official-card" },
        el("button", { type: "button", class: "ak-official-preview", title: "放大查看", "aria-label": "预览" + title,
          onClick: () => openMediaLightbox({ items: shown.map(v => ({ path: v.image, title: v.name || v.id })), index, title }) },
          bindRemoteImgRetry(el("img", { src: localImg(a.image, 960), alt: title, loading: "lazy", decoding: "async" }))),
        el("div", { class: "ak-official-info" },
          el("div", { class: "row" }, el("span", { class: "badge badge-accent" }, a.brand ? "品牌合作 · " + a.brand : "官方精选"),
            el("small", { class: "muted" }, (kinds[a.kind] || "素材") + " · " + a.id)),
          el("strong", null, title),
          a.brief ? el("p", null, "创作要求 · " + a.brief) : null,
          a.brand || a.usage ? el("p", { class: "muted" }, "使用范围 · " + (a.usage || "请向合作方确认授权范围")) : null,
          use));
    }));
    if (!shown.length) grid.append(el("p", { class: "muted" }, query ? "没有找到匹配的素材" : "暂无官方素材"));
  }
  page.replaceChildren(el("header", { class: "ak-gallery-head" },
    el("div", null, el("h2", null, "官方图库"), el("p", null, "选择参考图，带到生图工作台继续创作。")), search), filters, grid);
  paint();
}
