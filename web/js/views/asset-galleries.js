import { el, toast } from "../api.js";

function inkIcon(kind) {
  const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  const paths = {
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

export function assetGalleries(ctx, repaint, initialId) {
  let active = false, disposed = false, lastId = "", selected = "", entries = [];
  let controller, serial = 0;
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
    selected = "";
    controller?.abort();
    controller = new AbortController();
    const { signal } = controller;
    page.replaceChildren(el("p", { class: "muted" }, "正在打开扩展图库…"));
    page.scrollTop = 0;
    repaint();
    try {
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

  return {
    page,
    get active() { return active; },
    start() { if (initialId) void open(initialId); },
    dispose() { disposed = true; serial++; controller?.abort(); },
    rail(mine) {
      const heading = (name, icon, current, click, action) => el("div", { class: "ak-library-heading" + (current ? " is-current" : "") },
        el("button", { type: "button", "aria-expanded": String(current), onClick: click }, inkIcon(icon), name), action);
      return el("aside", { class: "ak-rail ak-library" },
        heading("我的资产库", "folder", !active, () => { if (active) leave(); }),
        active ? null : mine,
        heading("扩展图库", "photos", active, () => open(), el("button", {
          class: "ak-install", type: "button", title: "安装扩展图库", "aria-label": "安装扩展图库",
          onClick: () => open("__market__"),
        }, inkIcon("add"))),
        active ? list : null);
    },
  };
}
