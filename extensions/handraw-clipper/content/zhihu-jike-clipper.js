(() => {
  // Handraw Zhihu (answers & zhuanlan articles) and Jike (web.okjike.com) clipper (#509).
  if (window.__handrawZhihuJikeClipperMounted) return;
  window.__handrawZhihuJikeClipperMounted = true;

  const isZhihu = /(?:^|\.)zhihu\.com$/i.test(location.hostname);
  const isJike = /(?:^|\.)okjike\.com$/i.test(location.hostname);
  if (!isZhihu && !isJike) return;

  function clean(s) {
    return String(s || "").replace(/\u00a0/g, " ").replace(/[ \t]+/g, " ").trim();
  }

  function extractRichText(root) {
    if (!root) return "";
    const out = [];
    for (const el of Array.from(root.querySelectorAll("h1,h2,h3,h4,p,blockquote,li,pre"))) {
      if (el.closest(".CommentItemV2,.Comments-container,.Recommendations-Main")) continue;
      const tag = el.tagName.toLowerCase();
      const txt = clean(el.innerText);
      if (!txt) continue;
      if (tag === "pre") out.push("```\n" + txt + "\n```");
      else if (/^h[1-4]$/.test(tag)) out.push("#".repeat(Number(tag[1])) + " " + txt);
      else if (tag === "blockquote") out.push("> " + txt);
      else if (tag === "li") out.push("- " + txt);
      else out.push(txt);
    }
    if (!out.length) return clean(root.innerText).slice(0, 12000);
    return out.join("\n\n").slice(0, 12000);
  }

  function pickFirstLargeImage(root) {
    const scope = root || document;
    for (const img of Array.from(scope.querySelectorAll("img"))) {
      const src = String(img.getAttribute("data-original") || img.getAttribute("data-actualsrc") || img.currentSrc || img.src || "").trim();
      if (!/^https?:\/\//i.test(src)) continue;
      const w = img.naturalWidth || img.clientWidth || 0;
      const h = img.naturalHeight || img.clientHeight || 0;
      if (w >= 180 && h >= 120) return src;
    }
    return String(document.querySelector('meta[property="og:image"]')?.content || "").trim();
  }

  function extractPayload() {
    if (isZhihu) {
      const title = clean(
        document.querySelector(".Post-Title")?.innerText ||
        document.querySelector(".QuestionHeader-title")?.innerText ||
        document.title.replace(/\s*-\s*知乎\s*$/, "")
      );
      const author = clean(
        document.querySelector(".Post-Author .AuthorInfo-name")?.innerText ||
        document.querySelector(".AnswerItem .AuthorInfo-name")?.innerText ||
        ""
      );
      const bodyEl =
        document.querySelector(".Post-RichTextContainer .RichText") ||
        document.querySelector(".AnswerItem .RichText") ||
        document.querySelector("article") ||
        document.body;
      const bodyMd = extractRichText(bodyEl);
      const imgUrl = pickFirstLargeImage(bodyEl);
      const full = [title ? `# ${title}` : "", author ? `> 知乎作者：${author}` : "", bodyMd].filter(Boolean).join("\n\n");
      return {
        title: title || "知乎灵感",
        sourceAuthor: author,
        rawText: full,
        prompt: full,
        imageUrl: imgUrl,
        sourceUrl: location.href,
        sourceChannel: "zhihu",
        tags: ["知乎", ...(author ? [author] : [])],
      };
    }

    // Jike (web.okjike.com)
    const main = document.querySelector("article") || document.querySelector("main") || document.body;
    const rawBody = clean(main.innerText || "").slice(0, 6000);
    const title = rawBody.split("\n")[0]?.slice(0, 48) || clean(document.title) || "即刻动态";
    const imgUrl = pickFirstLargeImage(main);
    return {
      title,
      sourceAuthor: "",
      rawText: rawBody,
      prompt: rawBody,
      imageUrl: imgUrl,
      sourceUrl: location.href,
      sourceChannel: "jike",
      tags: ["即刻"],
    };
  }

  const host = document.createElement("div");
  host.style.cssText = "position:fixed;right:22px;bottom:84px;z-index:2147483646;";
  const shadow = host.attachShadow({ mode: "closed" });

  const btn = document.createElement("button");
  btn.type = "button";
  btn.textContent = "📌 收进手绘风";
  btn.title = isZhihu ? "提取本篇知乎正文与配图到手绘风灵感库" : "提取即刻动态与配图到手绘风灵感库";
  btn.style.cssText = [
    "cursor:pointer",
    "background:#a73521",
    "color:#fffaf2",
    "border:1px solid rgba(255,255,255,0.35)",
    "border-radius:999px",
    "padding:9px 15px",
    "font:600 13px/1.2 'PingFang SC','Microsoft YaHei',system-ui,sans-serif",
    "box-shadow:0 6px 18px rgba(67,32,13,0.24)",
  ].join(";");

  let busy = false;
  btn.addEventListener("click", async (ev) => {
    if (!ev.isTrusted || busy) return;
    busy = true;
    const prev = btn.textContent;
    btn.textContent = "⏳ 正在采集…";
    try {
      const res = await chrome.runtime.sendMessage({
        type: "clip",
        payload: extractPayload(),
        showToast: true,
      });
      btn.textContent = res?.ok ? "✓ 已收进灵感库" : "✕ 采集失败";
      setTimeout(() => { btn.textContent = prev; }, 2200);
    } catch {
      btn.textContent = "✕ 连接异常";
      setTimeout(() => { btn.textContent = prev; }, 2200);
    } finally {
      busy = false;
    }
  });

  shadow.appendChild(btn);
  document.documentElement.appendChild(host);
})();
