// Real Pixel-Accurate DOM Screenshot + Offscreen Same-Origin Iframe Capture
// & Hand-Drawn Vermilion Annotation Overlay Engine (#857).
// Captures 100% REAL screenshots of the actual Handraw UI (current page OR
// cross-page / multi-modal workflows) without disturbing the user's main view,
// and draws Handraw's signature sketchy vermilion highlight, curved arrow, and
// numbered step callout directly on top of the real screenshot.

const FONT_SANS = '"PingFang SC", "Microsoft YaHei UI", "Microsoft YaHei", "Noto Sans SC", system-ui, sans-serif';
const STEP_CIRCLED_NUMS = ["①", "②", "③", "④", "⑤", "⑥"];

const VIEW_LABELS = {
  home: "首页",
  create: "生图工作台",
  canvas: "画布工作流",
  article: "文章创作",
  works: "作品与历史",
  "asset-kits": "资产库",
  atlas: "画风与图型库",
  inspirations: "灵感广场",
  viral: "爆款雷达",
  plugins: "插件与扩展",
  settings: "软件设置",
};

const cssCache = new Map();
const imgDataUrlCache = new Map();

let captureFrameEl = null;
let captureFrameReadyPromise = null;
let captureQueue = Promise.resolve();

function waitMs(ms) {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

function nextFrame(win = window) {
  return new Promise((resolve) => {
    try {
      (win.requestAnimationFrame || requestAnimationFrame)(() => resolve());
    } catch {
      setTimeout(resolve, 16);
    }
  });
}

function utf8ToBase64(str) {
  const bytes = new TextEncoder().encode(str);
  const chunkSize = 0x8000;
  let binary = "";
  for (let i = 0; i < bytes.length; i += chunkSize) {
    binary += String.fromCharCode.apply(null, bytes.subarray(i, i + chunkSize));
  }
  return btoa(binary);
}

async function fetchCssCached(href) {
  if (!href) return "";
  if (cssCache.has(href)) return cssCache.get(href);
  try {
    const res = await fetch(href, { cache: "force-cache" });
    if (!res.ok) return "";
    let text = await res.text();
    // Strip @charset and safely escape CDATA terminator
    text = text.replace(/@charset\s+["'][^"']+["'];?/gi, "").replace(/\]\]>/g, "]]]]><![CDATA[>");
    cssCache.set(href, text);
    return text;
  } catch {
    return "";
  }
}

async function collectDocumentCssText(doc) {
  const parts = [];
  const links = Array.from(doc.querySelectorAll('link[rel="stylesheet"]'));
  for (const link of links) {
    const href = link.href || "";
    if (!href || href.includes("help-center.css") || href.includes("katex")) continue;
    const css = await fetchCssCached(href);
    if (css) parts.push(css);
  }
  const styles = Array.from(doc.querySelectorAll("head style"));
  for (const st of styles) {
    const txt = (st.textContent || "").replace(/\]\]>/g, "]]]]><![CDATA[>");
    if (txt) parts.push(txt);
  }
  parts.push(`
    html, body { margin: 0 !important; padding: 0 !important; overflow: hidden !important; }
    .hc-backdrop, .hc-resume-pill, .hm-coach-root, .hm-stepper-card, .agp-diag-lb-backdrop, .toast-region {
      display: none !important;
    }
  `);
  return parts.join("\n");
}

async function inlineImageToDataUrl(img) {
  const src = img.currentSrc || img.getAttribute("src") || "";
  if (!src) return "";
  if (src.startsWith("data:")) return src;
  if (imgDataUrlCache.has(src)) return imgDataUrlCache.get(src);

  // Preserve crisp SVG icons directly
  if (/\.svg(\?|$)/i.test(src)) {
    try {
      const res = await fetch(src, { cache: "force-cache" });
      if (res.ok) {
        const svgTxt = await res.text();
        const dataUrl = "data:image/svg+xml;base64," + utf8ToBase64(svgTxt);
        imgDataUrlCache.set(src, dataUrl);
        return dataUrl;
      }
    } catch {}
  }

  if (!img.complete || !img.naturalWidth || !img.naturalHeight) return "";
  try {
    const maxDim = 480;
    const scale = Math.min(1, maxDim / Math.max(img.naturalWidth, img.naturalHeight));
    const w = Math.max(1, Math.round(img.naturalWidth * scale));
    const h = Math.max(1, Math.round(img.naturalHeight * scale));
    const c = document.createElement("canvas");
    c.width = w;
    c.height = h;
    const ctx = c.getContext("2d");
    if (!ctx) return "";
    ctx.drawImage(img, 0, 0, w, h);
    const dataUrl = c.toDataURL(w * h > 36000 ? "image/jpeg" : "image/png", 0.82);
    if (imgDataUrlCache.size > 160) imgDataUrlCache.clear();
    imgDataUrlCache.set(src, dataUrl);
    return dataUrl;
  } catch {
    return "";
  }
}

/**
 * Rasterizes the real DOM of `doc` (main window OR offscreen capture iframe)
 * into a crisp Canvas bitmap using cached same-origin stylesheets + XHTML
 * SVG `<foreignObject>`.
 */
async function captureDocumentToCanvas(doc) {
  const win = doc.defaultView || window;
  const vw = Math.max(800, doc.documentElement.clientWidth || win.innerWidth || 1280);
  const vh = Math.max(520, doc.documentElement.clientHeight || win.innerHeight || 800);

  const allCss = await collectDocumentCssText(doc);
  const bodyClone = doc.body.cloneNode(true);

  // Sync live form control states
  const origFields = doc.body.querySelectorAll("input, textarea, select");
  const cloneFields = bodyClone.querySelectorAll("input, textarea, select");
  for (let i = 0; i < Math.min(origFields.length, cloneFields.length); i++) {
    const o = origFields[i];
    const c = cloneFields[i];
    const tag = o.tagName.toLowerCase();
    if (tag === "input") {
      const t = (o.type || "text").toLowerCase();
      if (t === "checkbox" || t === "radio") {
        if (o.checked) c.setAttribute("checked", "checked");
        else c.removeAttribute("checked");
      } else {
        c.setAttribute("value", o.value || "");
      }
    } else if (tag === "textarea") {
      c.textContent = o.value || "";
    } else if (tag === "select") {
      const opts = c.querySelectorAll("option");
      opts.forEach((opt, oi) => {
        if (oi === o.selectedIndex) opt.setAttribute("selected", "selected");
        else opt.removeAttribute("selected");
      });
    }
  }

  // Sync open native <dialog open> visual rects (since top-layer isn't automatic in foreignObject)
  const origDialogs = doc.body.querySelectorAll("dialog[open]");
  const cloneDialogs = bodyClone.querySelectorAll("dialog[open]");
  for (let i = 0; i < Math.min(origDialogs.length, cloneDialogs.length); i++) {
    const r = origDialogs[i].getBoundingClientRect();
    const cd = cloneDialogs[i];
    if (r.width > 10 && r.height > 10) {
      cd.style.display = "block";
      cd.style.position = "fixed";
      cd.style.left = `${Math.round(r.left)}px`;
      cd.style.top = `${Math.round(r.top)}px`;
      cd.style.width = `${Math.round(r.width)}px`;
      cd.style.height = `${Math.round(r.height)}px`;
      cd.style.margin = "0";
      cd.style.zIndex = "9999";
    }
  }

  // Inline visible <img> elements BEFORE replacing <canvas> with <img> so
  // origImgs and cloneImgs stay in strict 1-to-1 index lockstep.
  const origImgs = Array.from(doc.body.querySelectorAll("img"));
  const cloneImgs = Array.from(bodyClone.querySelectorAll("img"));
  const inlineJobs = [];
  for (let i = 0; i < Math.min(origImgs.length, cloneImgs.length); i++) {
    const oi = origImgs[i];
    const ci = cloneImgs[i];
    if (oi.closest(".hc-backdrop, .hm-coach-root, .hm-stepper-card, .hidden, [hidden]")) {
      ci.removeAttribute("src");
      continue;
    }
    const r = oi.getBoundingClientRect();
    if (r.width < 2 || r.height < 2 || r.bottom < -120 || r.top > vh + 120 || r.right < -120 || r.left > vw + 120) {
      ci.removeAttribute("src");
      continue;
    }
    inlineJobs.push(
      inlineImageToDataUrl(oi).then((dataUrl) => {
        if (dataUrl) ci.setAttribute("src", dataUrl);
        else ci.removeAttribute("src");
      })
    );
  }
  if (inlineJobs.length) {
    await Promise.all(inlineJobs);
  }

  // Replace live <canvas> elements with static <img> snapshots
  const origCanvases = doc.body.querySelectorAll("canvas");
  const cloneCanvases = bodyClone.querySelectorAll("canvas");
  for (let i = 0; i < Math.min(origCanvases.length, cloneCanvases.length); i++) {
    try {
      const oc = origCanvases[i];
      const cc = cloneCanvases[i];
      const r = oc.getBoundingClientRect();
      if (r.width < 2 || r.height < 2) continue;
      const dataUrl = oc.toDataURL("image/png");
      const repl = doc.createElement("img");
      repl.setAttribute("src", dataUrl);
      repl.className = cc.className;
      repl.style.width = `${Math.round(r.width)}px`;
      repl.style.height = `${Math.round(r.height)}px`;
      cc.replaceWith(repl);
    } catch {}
  }

  // Preserve scroll positions on key scrolled containers while preserving flex/grid layout
  const origAll = doc.body.querySelectorAll("*");
  const cloneAll = bodyClone.querySelectorAll("*");
  for (let i = 0; i < Math.min(origAll.length, cloneAll.length); i++) {
    const oe = origAll[i];
    if ((oe.scrollTop || 0) > 4 || (oe.scrollLeft || 0) > 4) {
      const ce = cloneAll[i];
      if (ce && ce.children && ce.children.length > 0 && !ce.closest(".hc-backdrop")) {
        const cs = win.getComputedStyle(oe);
        const shiftWrap = doc.createElement("div");
        shiftWrap.style.transform = `translate(${-Math.round(oe.scrollLeft)}px, ${-Math.round(oe.scrollTop)}px)`;
        shiftWrap.style.width = "100%";
        if (cs.display && (cs.display.includes("flex") || cs.display.includes("grid"))) {
          shiftWrap.style.display = cs.display;
          shiftWrap.style.flexDirection = cs.flexDirection;
          shiftWrap.style.gap = cs.gap;
          shiftWrap.style.alignItems = cs.alignItems;
          shiftWrap.style.justifyContent = cs.justifyContent;
          if (cs.display.includes("grid")) {
            shiftWrap.style.gridTemplateColumns = cs.gridTemplateColumns;
          }
        }
        while (ce.firstChild) shiftWrap.appendChild(ce.firstChild);
        ce.appendChild(shiftWrap);
        ce.style.overflow = "hidden";
      }
    }
  }

  // Hoist any inline <style> tags inside <body> into the CDATA stylesheet block
  // so CSS child combinators (`>`) are not XML-escaped into `&gt;` by XMLSerializer.
  const bodyCssParts = [];
  bodyClone.querySelectorAll("style").forEach((st) => {
    const txt = (st.textContent || "").replace(/\]\]>/g, "]]]]><![CDATA[>");
    if (txt) bodyCssParts.push(txt);
    st.remove();
  });

  // Remove help overlays, scripts, hidden dialogs/popovers from clone
  bodyClone
    .querySelectorAll("script, noscript, iframe, .hc-backdrop, .hc-resume-pill, .hm-coach-root, .hm-stepper-card, .agp-diag-lb-backdrop, .toast-region, dialog:not([open]), [popover]:not(:popover-open)")
    .forEach((n) => n.remove());

  bodyClone.setAttribute("style", `margin:0;padding:0;width:${vw}px;height:${vh}px;overflow:hidden;`);

  const scheme = (doc.documentElement.getAttribute("data-color-scheme") || "light").replace(/"/g, "");
  const htmlClass = (doc.documentElement.className || "").replace(/"/g, "");
  const mergedCss = bodyCssParts.length ? `${allCss}\n${bodyCssParts.join("\n")}` : allCss;
  const serializedBody = new XMLSerializer().serializeToString(bodyClone);

  const svgStr =
    `<svg xmlns="http://www.w3.org/2000/svg" width="${vw}" height="${vh}" viewBox="0 0 ${vw} ${vh}">` +
    `<foreignObject x="0" y="0" width="100%" height="100%">` +
    `<html xmlns="http://www.w3.org/1999/xhtml" lang="zh-CN" data-color-scheme="${scheme}" class="${htmlClass}">` +
    `<head><meta charset="utf-8" /><style><![CDATA[\n${mergedCss}\n]]></style></head>` +
    serializedBody +
    `</html></foreignObject></svg>`;

  const svgDataUrl = "data:image/svg+xml;base64," + utf8ToBase64(svgStr);

  const rasterImg = await new Promise((resolve, reject) => {
    const img = new Image();
    const timer = setTimeout(() => reject(new Error("real DOM screenshot timed out")), 5000);
    img.onload = () => { clearTimeout(timer); resolve(img); };
    img.onerror = (err) => { clearTimeout(timer); reject(err || new Error("SVG foreignObject load failed")); };
    img.src = svgDataUrl;
  });

  const dpr = 1.5;
  const outCanvas = document.createElement("canvas");
  outCanvas.width = Math.round(vw * dpr);
  outCanvas.height = Math.round(vh * dpr);
  const ctx = outCanvas.getContext("2d");
  if (!ctx) throw new Error("2D context unavailable");
  ctx.scale(dpr, dpr);
  ctx.fillStyle = scheme === "dark" ? "#161412" : "#F6F3EC";
  ctx.fillRect(0, 0, vw, vh);
  ctx.drawImage(rasterImg, 0, 0, vw, vh);

  return { canvas: outCanvas, vw, vh, dpr };
}

// --- Hand-Drawn Vermilion Annotation Drawing Primitives ---

function makeSeededRng(seedStr) {
  let h = 2166136261 >>> 0;
  const s = String(seedStr || "handraw");
  for (let i = 0; i < s.length; i++) {
    h ^= s.charCodeAt(i);
    h = Math.imul(h, 16777619) >>> 0;
  }
  return () => {
    h += 0x6D2B79F5;
    let t = Math.imul(h ^ (h >>> 15), 1 | h);
    t ^= t + Math.imul(t ^ (t >>> 7), 61 | t);
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

function jitter(rng, amp = 1.2) {
  return (rng() - 0.5) * 2 * amp;
}

function roundRectPath(ctx, x, y, w, h, r = 10) {
  const rr = Math.min(r, w / 2, h / 2);
  ctx.beginPath();
  ctx.moveTo(x + rr, y);
  ctx.arcTo(x + w, y, x + w, y + h, rr);
  ctx.arcTo(x + w, y + h, x, y + h, rr);
  ctx.arcTo(x, y + h, x, y, rr);
  ctx.arcTo(x, y, x + w, y, rr);
  ctx.closePath();
}

function drawClippedText(ctx, text, x, y, maxW, { font, color = "#231D18", align = "left" } = {}) {
  ctx.save();
  ctx.font = font || `13px ${FONT_SANS}`;
  ctx.fillStyle = color;
  ctx.textAlign = align;
  ctx.textBaseline = "middle";
  let str = String(text || "").trim();
  if (maxW > 12 && ctx.measureText(str).width > maxW) {
    while (str.length > 1 && ctx.measureText(str + "…").width > maxW) {
      str = str.slice(0, -1);
    }
    str += "…";
  }
  ctx.fillText(str, x, y);
  ctx.restore();
}

function drawVermilionSketchHighlight(ctx, rng, rect, kind = "round", stepIndex = 0) {
  const pad = 6;
  const hx = rect.x - pad;
  const hy = rect.y - pad;
  const hw = rect.w + pad * 2;
  const hh = rect.h + pad * 2;

  ctx.save();
  // Subtle halo so red ink pops cleanly on both light and dark UI
  roundRectPath(ctx, hx - 2, hy - 2, hw + 4, hh + 4, 12);
  ctx.strokeStyle = "rgba(255, 253, 248, 0.9)";
  ctx.lineWidth = 6;
  ctx.stroke();

  roundRectPath(ctx, hx, hy, hw, hh, 10);
  ctx.fillStyle = "rgba(200, 66, 43, 0.12)";
  ctx.fill();

  ctx.strokeStyle = "#C8422B";
  ctx.lineCap = "round";
  ctx.lineJoin = "round";

  if (kind === "ellipse") {
    const cx = hx + hw / 2;
    const cy = hy + hh / 2;
    const rx = hw / 2 + 6;
    const ry = hh / 2 + 5;
    for (let p = 0; p < 2; p++) {
      ctx.lineWidth = p === 0 ? 3.2 : 1.9;
      ctx.globalAlpha = p === 0 ? 0.98 : 0.76;
      ctx.beginPath();
      const steps = 42;
      const startAng = -0.25 + p * 0.2;
      const endAng = Math.PI * 2 + 0.2 + p * 0.16;
      for (let i = 0; i <= steps; i++) {
        const a = startAng + (endAng - startAng) * (i / steps);
        const px = cx + Math.cos(a) * (rx + jitter(rng, 1.4));
        const py = cy + Math.sin(a) * (ry + jitter(rng, 1.2));
        if (i === 0) ctx.moveTo(px, py);
        else ctx.lineTo(px, py);
      }
      ctx.stroke();
    }
  } else if (kind === "underline") {
    const uy = hy + hh + 2;
    for (let p = 0; p < 2; p++) {
      ctx.lineWidth = p === 0 ? 3.4 : 2.0;
      ctx.globalAlpha = p === 0 ? 0.98 : 0.76;
      ctx.beginPath();
      ctx.moveTo(hx, uy + p * 3 + jitter(rng, 0.9));
      ctx.quadraticCurveTo(hx + hw * 0.5, uy - 2 + p * 3 + jitter(rng, 1.2), hx + hw, uy + p * 2.5 + jitter(rng, 0.9));
      ctx.stroke();
    }
  } else {
    for (let p = 0; p < 2; p++) {
      ctx.lineWidth = p === 0 ? 3.2 : 1.8;
      ctx.globalAlpha = p === 0 ? 0.98 : 0.74;
      roundRectPath(
        ctx,
        hx + jitter(rng, 1.5),
        hy + jitter(rng, 1.4),
        hw + jitter(rng, 2.0),
        hh + jitter(rng, 1.6),
        10
      );
      ctx.stroke();
    }
  }

  // Circled step number badge on corner
  ctx.globalAlpha = 1;
  const bx = hx + hw + 2;
  const by = hy - 2;
  ctx.beginPath();
  ctx.arc(bx, by, 13, 0, Math.PI * 2);
  ctx.fillStyle = "#C8422B";
  ctx.fill();
  ctx.lineWidth = 2.2;
  ctx.strokeStyle = "#FFFDF8";
  ctx.stroke();
  drawClippedText(ctx, String(stepIndex + 1), bx, by + 0.5, 22, {
    font: `700 13px ${FONT_SANS}`,
    color: "#FFFFFF",
    align: "center",
  });
  ctx.restore();
}

function drawVermilionArrow(ctx, rng, fromX, fromY, toX, toY) {
  const dx = toX - fromX;
  const dy = toY - fromY;
  const dist = Math.hypot(dx, dy) || 1;
  const bend = Math.min(44, dist * 0.22) * (dx >= 0 ? -1 : 1);
  const cx = (fromX + toX) / 2 + (-dy / dist) * bend;
  const cy = (fromY + toY) / 2 + (dx / dist) * bend;

  ctx.save();
  // White halo behind arrow for legibility over real UI pixels
  ctx.strokeStyle = "rgba(255, 253, 248, 0.9)";
  ctx.lineWidth = 6;
  ctx.lineCap = "round";
  ctx.beginPath();
  ctx.moveTo(fromX, fromY);
  ctx.quadraticCurveTo(cx, cy, toX, toY);
  ctx.stroke();

  ctx.strokeStyle = "#C8422B";
  ctx.lineWidth = 3;
  ctx.beginPath();
  ctx.moveTo(fromX, fromY);
  ctx.quadraticCurveTo(cx, cy, toX, toY);
  ctx.stroke();

  const ang = Math.atan2(toY - cy, toX - cx);
  const headLen = 12;
  ctx.beginPath();
  ctx.moveTo(toX, toY);
  ctx.lineTo(toX - headLen * Math.cos(ang - 0.48) + jitter(rng, 0.5), toY - headLen * Math.sin(ang - 0.48) + jitter(rng, 0.5));
  ctx.moveTo(toX, toY);
  ctx.lineTo(toX - headLen * Math.cos(ang + 0.48) + jitter(rng, 0.5), toY - headLen * Math.sin(ang + 0.48) + jitter(rng, 0.5));
  ctx.stroke();
  ctx.restore();
}

function composeAnnotatedFrame(raw, crop, targetRect, step, { stepIndex, totalSteps }) {
  const footerH = 68;
  const outW = crop.w;
  const outH = crop.h + footerH;
  const dpr = 1.5;

  const canvas = document.createElement("canvas");
  canvas.width = Math.round(outW * dpr);
  canvas.height = Math.round(outH * dpr);
  const ctx = canvas.getContext("2d");
  if (!ctx) return "";
  ctx.scale(dpr, dpr);

  // 1. Draw the 100% REAL cropped screenshot pixels
  ctx.drawImage(
    raw.canvas,
    crop.x * raw.dpr,
    crop.y * raw.dpr,
    crop.w * raw.dpr,
    crop.h * raw.dpr,
    0,
    0,
    crop.w,
    crop.h
  );

  // Subtle divider above footer
  ctx.fillStyle = "#E0D6C6";
  ctx.fillRect(0, crop.h, outW, 1.5);

  // 2. Warm cotton-paper caption bar BELOW the real screenshot (never covers real UI)
  ctx.fillStyle = "#FAF5EC";
  ctx.fillRect(0, crop.h + 1.5, outW, footerH - 1.5);
  ctx.fillStyle = "#C8422B";
  ctx.fillRect(0, crop.h + 1.5, 5, footerH - 1.5);

  const badge = STEP_CIRCLED_NUMS[stepIndex] || `${stepIndex + 1}`;
  const viewName = VIEW_LABELS[String(step.targetView || "").trim()] || "";
  const heading = `${badge} ${String(step.title || step.label || "操作位置").trim()}`;

  drawClippedText(ctx, heading, 18, crop.h + 24, outW - 160, {
    font: `700 15px ${FONT_SANS}`,
    color: "#211C17",
  });
  drawClippedText(ctx, String(step.text || ""), 18, crop.h + 48, outW - 36, {
    font: `13px ${FONT_SANS}`,
    color: "#574E45",
  });

  // Top-right authenticity badge inside footer
  const tagTxt = viewName ? `实景 · ${viewName} (${stepIndex + 1}/${totalSteps})` : `实景截图 (${stepIndex + 1}/${totalSteps})`;
  ctx.save();
  ctx.font = `600 11.5px ${FONT_SANS}`;
  const tw = Math.min(180, ctx.measureText(tagTxt).width + 18);
  const tx = outW - tw - 12;
  const ty = crop.h + 12;
  roundRectPath(ctx, tx, ty, tw, 22, 11);
  ctx.fillStyle = "#FBECE7";
  ctx.fill();
  ctx.strokeStyle = "#DCA090";
  ctx.lineWidth = 1;
  ctx.stroke();
  drawClippedText(ctx, tagTxt, tx + tw / 2, ty + 11.5, tw - 10, {
    font: `600 11.5px ${FONT_SANS}`,
    color: "#B03923",
    align: "center",
  });
  ctx.restore();

  // 3. Draw vermilion hand-drawn highlight + curved arrow on the REAL target button
  if (targetRect) {
    const rng = makeSeededRng(`real:${stepIndex}:${step.title || ""}:${Math.round(targetRect.x)}`);
    const relRect = {
      x: targetRect.x - crop.x,
      y: targetRect.y - crop.y,
      w: targetRect.w,
      h: targetRect.h,
    };
    drawVermilionSketchHighlight(ctx, rng, relRect, step.highlightKind || "round", stepIndex);

    // Draw arrow from footer top edge pointing to target (if clearly above footer)
    const toX = Math.max(24, Math.min(outW - 24, relRect.x + relRect.w / 2));
    const toY = relRect.y + relRect.h + 10;
    const fromX = Math.max(60, Math.min(outW - 60, toX + (toX > outW * 0.5 ? -46 : 46)));
    const fromY = crop.h - 2;
    if (fromY - toY > 24 && fromY - toY < crop.h * 0.75) {
      drawVermilionArrow(ctx, rng, fromX, fromY, toX, toY);
    }
  }

  try {
    return canvas.toDataURL("image/png");
  } catch {
    return "";
  }
}

function buildAnnotatedScreenshots(raw, targetRect, step, meta) {
  const { vw, vh } = raw;
  // Smart-cropped card view so buttons & Chinese labels are large and sharp in chat
  let crop = { x: 0, y: 0, w: vw, h: vh };
  if (targetRect) {
    const cw = Math.min(vw, Math.max(760, Math.round(targetRect.w + 520)));
    const ch = Math.min(vh, Math.max(460, Math.round(targetRect.h + 340)));
    const cx = targetRect.x + targetRect.w / 2;
    const cy = targetRect.y + targetRect.h / 2;
    let x = Math.round(cx - cw / 2);
    let y = Math.round(cy - ch * 0.42);
    // Snap to top edge if target is near the topbar/toolbar so user sees familiar chrome
    if (y < 72) y = 0;
    if (x < 48) x = 0;
    x = Math.max(0, Math.min(vw - cw, x));
    y = Math.max(0, Math.min(vh - ch, y));
    crop = { x, y, w: cw, h: ch };
  }

  const cardDataUrl = composeAnnotatedFrame(raw, crop, targetRect, step, meta);
  const fullDataUrl = composeAnnotatedFrame(raw, { x: 0, y: 0, w: vw, h: vh }, targetRect, step, meta);
  return { cardDataUrl, fullDataUrl };
}

// --- Offscreen Same-Origin Capture Iframe Manager ---

const SAFE_CLICK_ALLOW = /小说|数据表|预览清单|模板|漫剧|设置|第三方接口|存储|角色工坊|新建画风|图鉴|改写|资产盘点|总览|阅读|详情|查看|审图墙/;
const SAFE_CLICK_DENY = /删除|清空|移除|生成|运行|导出|发布|支付|充值|确认|提交|覆盖|重置|退出|注销|发送|保存|签到|购买|安装|卸载/;

function isSafeAutoClickControl(node, stepHint = "") {
  if (!node) return false;
  const helpId = String(node.getAttribute?.("data-help-id") || "");
  if (["article.novel_mode", "canvas.params.sheet"].includes(helpId)) {
    return true;
  }
  const txt = String(node.textContent || node.getAttribute?.("title") || stepHint || "").trim();
  if (!txt) return false;
  if (SAFE_CLICK_DENY.test(txt)) return false;
  return SAFE_CLICK_ALLOW.test(txt);
}

async function ensureCaptureIframe(initialView = "home") {
  if (captureFrameEl && captureFrameEl.isConnected && captureFrameEl.contentWindow?.__handrawBooted) {
    return captureFrameEl;
  }
  if (captureFrameReadyPromise) {
    return captureFrameReadyPromise;
  }

  captureFrameReadyPromise = (async () => {
    if (captureFrameEl && captureFrameEl.isConnected) {
      captureFrameEl.remove();
    }
    const frame = document.createElement("iframe");
    frame.id = "handraw-help-capture-frame";
    frame.setAttribute("aria-hidden", "true");
    frame.tabIndex = -1;
    frame.style.cssText =
      "position:fixed;left:-14000px;top:0;width:1280px;height:800px;border:0;opacity:0.001;pointer-events:none;z-index:-1;";
    const url = `${window.location.origin}${window.location.pathname}?helpCapture=1&view=${encodeURIComponent(initialView || "home")}`;
    frame.src = url;
    document.body.appendChild(frame);
    captureFrameEl = frame;

    const deadline = Date.now() + 9000;
    while (Date.now() < deadline) {
      try {
        const w = frame.contentWindow;
        if (w && w.__handrawBooted && typeof w.__handrawGo === "function") {
          await waitMs(180);
          return frame;
        }
      } catch {}
      await waitMs(120);
    }
    throw new Error("offscreen capture iframe boot timeout");
  })();

  try {
    return await captureFrameReadyPromise;
  } finally {
    captureFrameReadyPromise = null;
  }
}

async function waitForTargetInDoc(doc, step, resolveInDoc, timeoutMs = 2400) {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    const found = resolveInDoc(doc, step);
    if (found) return found;
    await waitMs(120);
  }
  return resolveInDoc(doc, step);
}

function getTargetRectAfterScroll(elNode, doc) {
  if (!elNode) return null;
  try {
    const win = doc.defaultView || window;
    const vh = doc.documentElement.clientHeight || win.innerHeight || 800;
    const vw = doc.documentElement.clientWidth || win.innerWidth || 1280;
    let r = elNode.getBoundingClientRect();
    if (r.top < 20 || r.bottom > vh - 20 || r.left < 20 || r.right > vw - 20) {
      elNode.scrollIntoView({ behavior: "instant", block: "center", inline: "center" });
      r = elNode.getBoundingClientRect();
    }
    if (r.width >= 6 && r.height >= 6) {
      return { x: r.left, y: r.top, w: r.width, h: r.height };
    }
  } catch {}
  return null;
}

/**
 * Captures 100% REAL annotated screenshots for 1..N guide steps (current page
 * OR cross-page / multi-modal workflows) sequentially without touching the
 * user's active view (#857).
 */
export function captureRealGuideSteps(steps = [], {
  currentView = "",
  resolveInDoc,
  onStepCaptured = null,
} = {}) {
  const list = Array.isArray(steps) ? steps.filter(Boolean) : [];
  if (!list.length || typeof resolveInDoc !== "function") {
    return Promise.resolve([]);
  }

  const run = async () => {
    const results = new Array(list.length).fill(null);
    let iframeView = "";
    let prevIframeTargetEl = null;
    let prevIframeView = "";

    for (let idx = 0; idx < list.length; idx++) {
      const step = list[idx];
      const wantView = String(step.targetView || currentView || "").trim();
      const clickBefore = Array.isArray(step.clickBefore) ? step.clickBefore.filter(Boolean) : [];

      try {
        // Fast path: step is on the user's current live view and does not need pre-clicks
        if (wantView && wantView === currentView && clickBefore.length === 0) {
          const liveEl = resolveInDoc(document, step);
          if (liveEl) {
            const rect = getTargetRectAfterScroll(liveEl, document);
            await nextFrame(window);
            const raw = await captureDocumentToCanvas(document);
            const shots = buildAnnotatedScreenshots(raw, rect, step, { stepIndex: idx, totalSteps: list.length });
            const item = {
              step,
              index: idx,
              title: `${idx + 1}. ${String(step.title || step.label || "操作位置")}`,
              cardDataUrl: shots.cardDataUrl,
              fullDataUrl: shots.fullDataUrl,
              matched: Boolean(rect),
              source: "live",
            };
            results[idx] = item;
            if (typeof onStepCaptured === "function") onStepCaptured(idx, item);
            continue;
          }
        }

        // Cross-view or sub-mode path: capture from the isolated hidden offscreen iframe
        const frame = await ensureCaptureIframe(wantView || "home");
        const iWin = frame.contentWindow;
        const iDoc = frame.contentDocument;
        if (!iWin || !iDoc) throw new Error("capture iframe document unavailable");

        // Navigate iframe if needed
        const activeNav = iDoc.querySelector(".nav-item.active[data-view]");
        iframeView = String(activeNav?.getAttribute("data-view") || iframeView || "");
        if (wantView && iframeView !== wantView) {
          await iWin.__handrawGo(wantView);
          iframeView = wantView;
          prevIframeTargetEl = null;
          await waitMs(320);
        }

        // For Canvas steps, prepare the real workflow / modal / novel template inside
        // the hidden capture iframe so we never capture the blank onboarding screen (#857).
        let canvasPrepped = false;
        if (wantView === "canvas" && typeof iWin.__handrawCanvasHelpPrep === "function") {
          try {
            await iWin.__handrawCanvasHelpPrep(step);
            canvasPrepped = true;
            await waitMs(320);
          } catch {}
        }

        // Execute any explicit safe clickBefore triggers (e.g. open "📖 小说")
        if (!canvasPrepped) {
          for (const trigger of clickBefore) {
            const tStep = typeof trigger === "string"
              ? { targetId: trigger, targetText: trigger }
              : trigger;
            const btn = await waitForTargetInDoc(iDoc, tStep, resolveInDoc, 1800);
            if (btn && isSafeAutoClickControl(btn, String(trigger))) {
              btn.click();
              await waitMs(420);
            }
          }
        }

        let targetEl = await waitForTargetInDoc(iDoc, step, resolveInDoc, 1600);

        // If still not mounted and previous step was on the same view, try safely clicking
        // the previous step's button (e.g., Step 1 = 📖 小说 → Step 2 = 导入小说)
        if (!targetEl && prevIframeTargetEl && prevIframeView === wantView && isSafeAutoClickControl(prevIframeTargetEl)) {
          try {
            prevIframeTargetEl.click();
            await waitMs(480);
            targetEl = await waitForTargetInDoc(iDoc, step, resolveInDoc, 1800);
          } catch {}
        }

        const rect = targetEl ? getTargetRectAfterScroll(targetEl, iDoc) : null;
        await nextFrame(iWin);
        await waitMs(80);
        const raw = await captureDocumentToCanvas(iDoc);
        const shots = buildAnnotatedScreenshots(raw, rect, step, { stepIndex: idx, totalSteps: list.length });

        prevIframeTargetEl = targetEl;
        prevIframeView = wantView;

        const item = {
          step,
          index: idx,
          title: `${idx + 1}. ${String(step.title || step.label || "操作位置")}`,
          cardDataUrl: shots.cardDataUrl,
          fullDataUrl: shots.fullDataUrl,
          matched: Boolean(rect),
          source: "offscreen",
        };
        results[idx] = item;
        if (typeof onStepCaptured === "function") onStepCaptured(idx, item);
      } catch (err) {
        const failItem = {
          step,
          index: idx,
          title: `${idx + 1}. ${String(step.title || step.label || "操作位置")}`,
          cardDataUrl: "",
          fullDataUrl: "",
          matched: false,
          error: err?.message || "实景截图失败",
        };
        results[idx] = failItem;
        if (typeof onStepCaptured === "function") onStepCaptured(idx, failItem);
      }
    }
    return results;
  };

  const next = captureQueue.then(run, run);
  captureQueue = next.catch(() => {});
  return next;
}
