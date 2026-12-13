(() => {
  // Handraw WeChat Official Account article clipper (mp.weixin.qq.com/s/*) (#509).
  // Extracts title, official account name, clean Markdown body, and hotlink-safe hero image
  // inside Chrome's authenticated session on an explicit user click.
  if (window.__handrawWeixinClipperMounted) return;
  window.__handrawWeixinClipperMounted = true;

  function cleanText(s) {
    return String(s || "").replace(/\u00a0/g, " ").replace(/[ \t]+/g, " ").trim();
  }

  function pickImgUrl(img) {
    if (!img) return "";
    return String(img.getAttribute("data-src") || img.currentSrc || img.src || "").trim();
  }

  function isMeaningfulImage(img) {
    const src = pickImgUrl(img);
    if (!src || /^data:image\/(gif|svg)/i.test(src)) return false;
    const w = img.naturalWidth || Number(img.getAttribute("data-w") || 0) || img.clientWidth || 0;
    const h = img.naturalHeight || img.clientHeight || 0;
    if (w > 0 && h > 0 && Math.min(w, h) < 80) return false;
    if (/mmbiz\.qpic\.cn\/.*\/640\?wx_fmt=gif/i.test(src) && w > 0 && h > 0 && h < 60) return false;
    return /^https?:\/\//i.test(src);
  }

  function captureImgViaCanvas(img) {
    try {
      if (!img || !img.complete || !img.naturalWidth || !img.naturalHeight) return "";
      const maxEdge = 1440;
      const scale = Math.min(1, maxEdge / Math.max(img.naturalWidth, img.naturalHeight));
      const canvas = document.createElement("canvas");
      canvas.width = Math.max(1, Math.round(img.naturalWidth * scale));
      canvas.height = Math.max(1, Math.round(img.naturalHeight * scale));
      const ctx = canvas.getContext("2d");
      if (!ctx) return "";
      ctx.drawImage(img, 0, 0, canvas.width, canvas.height);
      const dataUrl = canvas.toDataURL("image/jpeg", 0.88);
      canvas.width = 0;
      canvas.height = 0;
      return dataUrl.startsWith("data:image/") ? dataUrl : "";
    } catch {
      return "";
    }
  }

  function domToMarkdown(root) {
    if (!root) return "";
    const blocks = [];
    const seen = new Set();

    const walk = (node) => {
      if (!node || node.nodeType !== 1) return;
      const tag = node.tagName.toLowerCase();
      if (["script", "style", "noscript", "svg", "iframe", "mp-miniprogram", "mp-common-mpaudio"].includes(tag)) return;
      const cs = window.getComputedStyle ? window.getComputedStyle(node) : null;
      if (cs && (cs.display === "none" || cs.visibility === "hidden")) return;

      if (tag === "pre") {
        const code = (node.innerText || "").trim();
        if (code) blocks.push("```\n" + code + "\n```");
        return;
      }
      if (/^h[1-4]$/.test(tag)) {
        const txt = cleanText(node.innerText);
        if (txt) blocks.push("#".repeat(Number(tag[1])) + " " + txt);
        return;
      }
      if (tag === "blockquote") {
        const txt = cleanText(node.innerText);
        if (txt) blocks.push("> " + txt.replace(/\n+/g, "\n> "));
        return;
      }
      if (tag === "li") {
        const txt = cleanText(node.innerText);
        if (txt) blocks.push("- " + txt);
        return;
      }
      if (tag === "img") {
        const src = pickImgUrl(node);
        if (src && !seen.has(src) && isMeaningfulImage(node)) {
          seen.add(src);
          const alt = cleanText(node.alt || "");
          blocks.push(`![${alt || "插图"}](${src})`);
        }
        return;
      }
      if (tag === "p" || tag === "section" || tag === "div") {
        const hasBlockChild = Array.from(node.children).some((ch) =>
          ["P", "SECTION", "DIV", "H1", "H2", "H3", "H4", "BLOCKQUOTE", "PRE", "UL", "OL", "TABLE", "IMG"].includes(ch.tagName)
        );
        if (!hasBlockChild) {
          const txt = cleanText(node.innerText);
          if (txt && txt.length > 0) blocks.push(txt);
          return;
        }
      }
      for (const ch of Array.from(node.childNodes)) {
        if (ch.nodeType === 3) {
          const txt = cleanText(ch.textContent);
          if (txt && txt.length >= 2) blocks.push(txt);
        } else if (ch.nodeType === 1) {
          walk(ch);
        }
      }
    };

    walk(root);
    // Deduplicate adjacent identical lines and clamp length cleanly.
    const deduped = [];
    for (const b of blocks) {
      if (!b || deduped[deduped.length - 1] === b) continue;
      deduped.push(b);
    }
    return deduped.join("\n\n").slice(0, 16000);
  }

  function extractWeixinArticle() {
    const title = cleanText(
      document.querySelector("#activity-name")?.innerText ||
      document.querySelector('meta[property="og:title"]')?.content ||
      document.title
    );
    const author = cleanText(
      document.querySelector("#js_name")?.innerText ||
      document.querySelector('meta[name="author"]')?.content ||
      ""
    );
    const publishTime = cleanText(document.querySelector("#publish_time")?.innerText || "");
    const contentRoot = document.querySelector("#js_content") || document.querySelector(".rich_media_content") || document.body;
    const bodyMd = domToMarkdown(contentRoot);

    const imgs = Array.from(contentRoot.querySelectorAll("img")).filter(isMeaningfulImage);
    const ogImg = String(document.querySelector('meta[property="og:image"]')?.content || "").trim();
    const heroImgEl = imgs[0] || null;
    const heroUrl = (heroImgEl ? pickImgUrl(heroImgEl) : "") || ogImg;
    const heroDataUrl = heroImgEl ? captureImgViaCanvas(heroImgEl) : "";

    const headerLines = [];
    if (title) headerLines.push(`# ${title}`);
    const metaParts = [author ? `公众号：${author}` : "", publishTime ? `发布时间：${publishTime}` : ""].filter(Boolean);
    if (metaParts.length) headerLines.push(`> ${metaParts.join(" · ")}`);

    const fullMd = [...headerLines, bodyMd].filter(Boolean).join("\n\n");
    return {
      title: title || "微信公众号文章",
      sourceAuthor: author,
      rawText: fullMd,
      prompt: fullMd,
      imageUrl: heroUrl,
      imageDataUrl: heroDataUrl,
      sourceUrl: location.href,
      sourceChannel: "weixin",
      tags: ["公众号", ...(author ? [author] : [])],
    };
  }

  const host = document.createElement("div");
  host.style.cssText = "position:fixed;right:22px;bottom:84px;z-index:2147483646;";
  const shadow = host.attachShadow({ mode: "closed" });

  const btn = document.createElement("button");
  btn.type = "button";
  btn.textContent = "📌 收进手绘风";
  btn.title = "无损采集本篇公众号文章标题、正文与配图到本机手绘风灵感库";
  btn.style.cssText = [
    "cursor:pointer",
    "background:#a73521",
    "color:#fffaf2",
    "border:1px solid rgba(255,255,255,0.35)",
    "border-radius:999px",
    "padding:10px 16px",
    "font:600 13.5px/1.2 'PingFang SC','Microsoft YaHei',system-ui,sans-serif",
    "box-shadow:0 6px 20px rgba(67,32,13,0.28)",
    "transition:transform .12s ease,opacity .12s ease",
  ].join(";");
  btn.addEventListener("mouseenter", () => { btn.style.transform = "translateY(-1px)"; });
  btn.addEventListener("mouseleave", () => { btn.style.transform = "none"; });

  let busy = false;
  btn.addEventListener("click", async (ev) => {
    if (!ev.isTrusted || busy) return;
    busy = true;
    const prev = btn.textContent;
    btn.textContent = "⏳ 正在无损采集…";
    btn.style.opacity = "0.86";
    try {
      const payload = extractWeixinArticle();
      const res = await chrome.runtime.sendMessage({
        type: "clip",
        payload,
        showToast: true,
      });
      if (res?.ok) {
        btn.textContent = "✓ 已收进灵感库";
        setTimeout(() => { btn.textContent = prev; }, 2200);
      } else {
        btn.textContent = "✕ 采集失败";
        setTimeout(() => { btn.textContent = prev; }, 2500);
      }
    } catch {
      btn.textContent = "✕ 连接异常";
      setTimeout(() => { btn.textContent = prev; }, 2500);
    } finally {
      busy = false;
      btn.style.opacity = "1";
    }
  });

  shadow.appendChild(btn);
  document.documentElement.appendChild(host);
})();
