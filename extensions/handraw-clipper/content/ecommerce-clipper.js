(function () {
  "use strict";

  const MAX_IMAGES = 36;
  const MAX_JPEG_WIDTH = 1280;
  const MAX_JPEG_HEIGHT = 2048;
  const MAX_DATA_URL_BYTES = 4.6 * 1024 * 1024;
  const AMAZON_HOST_RE = /^(?:www\.)?amazon\.(com|co\.jp|co\.uk|de|fr|it|es|ca|com\.au|com\.mx|com\.br|nl|se|pl|sg|in)$/i;
  const TAOBAO_HOST_RE = /^(?:[\w-]+\.)*(?:taobao\.com|tmall\.com|tmall\.hk)$/i;

  const AMAZON_CURRENCY_BY_TLD = {
    "com": "USD",
    "co.jp": "JPY",
    "co.uk": "GBP",
    "de": "EUR",
    "fr": "EUR",
    "it": "EUR",
    "es": "EUR",
    "ca": "CAD",
    "com.au": "AUD",
    "com.mx": "MXN",
    "com.br": "BRL",
    "nl": "EUR",
    "se": "SEK",
    "pl": "PLN",
    "sg": "SGD",
    "in": "INR",
  };

  function cleanText(raw, maxLen) {
    const s = String(raw || "").replace(/\s+/g, " ").trim();
    if (!maxLen || s.length <= maxLen) return s;
    return s.slice(0, maxLen).trim();
  }

  function detectPlatform(urlStr) {
    try {
      const u = new URL(String(urlStr || ""));
      const host = u.hostname.toLowerCase();
      if (AMAZON_HOST_RE.test(host)) {
        if (/\/dp\/[A-Z0-9]{10}(?:[/?#]|$)/i.test(u.pathname) || /\/gp\/product\/[A-Z0-9]{10}(?:[/?#]|$)/i.test(u.pathname)) {
          return "amazon";
        }
        return "";
      }
      if (TAOBAO_HOST_RE.test(host)) {
        if (/\/item\.htm/i.test(u.pathname) || /^\d+$/.test(u.searchParams.get("id") || "")) {
          return host.includes("tmall") ? "tmall" : "taobao";
        }
      }
      return "";
    } catch {
      return "";
    }
  }

  function getAmazonCurrencyFromHost(host) {
    const m = String(host || "").toLowerCase().match(AMAZON_HOST_RE);
    return m ? (AMAZON_CURRENCY_BY_TLD[m[1]] || "") : "";
  }

  function parsePriceAndCurrency(rawText, fallbackCurrency) {
    const s = cleanText(rawText, 80);
    if (!s) return { price: "", currency: fallbackCurrency || "" };
    const symbolMap = [
      ["CA$", "CAD"],
      ["A$", "AUD"],
      ["MX$", "MXN"],
      ["R$", "BRL"],
      ["S$", "SGD"],
      ["JP¥", "JPY"],
      ["US$", "USD"],
      ["￥", fallbackCurrency === "JPY" ? "JPY" : "CNY"],
      ["¥", fallbackCurrency === "JPY" ? "JPY" : "CNY"],
      ["€", "EUR"],
      ["£", "GBP"],
      ["₹", "INR"],
      ["$", fallbackCurrency || "USD"],
      ["zł", "PLN"],
      ["kr", "SEK"],
    ];
    let currency = fallbackCurrency || "";
    for (const [sym, code] of symbolMap) {
      if (s.includes(sym)) {
        currency = code;
        break;
      }
    }
    const numMatch = s.match(/([0-9][0-9.,\s]*[0-9]|[0-9])/);
    const price = numMatch ? numMatch[1].replace(/\s+/g, "") : s;
    return { price, currency };
  }

  // Filter obvious placeholder/UI sprites on Amazon and normalize high-res URLs.
  // Reference: omkarcloud/amazon-scraper (MIT) & maxurl (Apache-2.0).
  function normalizeAmazonImageUrl(raw) {
    let s = String(raw || "").trim();
    if (!s || /^data:|^blob:/i.test(s)) return "";
    if (s.startsWith("//")) s = "https:" + s;
    if (s.startsWith("http://")) s = "https://" + s.slice(7);
    if (!/^https:\/\//i.test(s)) return "";
    const low = s.toLowerCase();
    if (
      low.includes("grey-pixel") ||
      low.includes("transparent-pixel") ||
      low.includes("sprite") ||
      low.includes("/sash/") ||
      low.includes("blank.gif") ||
      low.includes("loading") ||
      low.includes("play-icon") ||
      low.includes("video-play") ||
      /\.svg(?:\?|$)/i.test(low)
    ) {
      return "";
    }
    // Strip A+ multi-underscore transform markers first, then standard ._..._ markers.
    s = s.replace(/\._+[^/]*?_+(?=\.(?:jpe?g|png|webp|gif|avif)(?:\?|$))/i, "");
    s = s.replace(/\._[^./]+_(?=\.[a-z]+(?:\?|$))/i, "");
    s = s.replace(/#.*$/, "");
    return s;
  }

  // Normalize Taobao / Tmall / Alicdn thumbnail URLs to original high-res URLs.
  // Reference: omkarcloud/taobao-scraper (MIT) & henglyrepo/Taobao-Image-Downloader (MIT).
  function normalizeTaobaoImageUrl(raw) {
    let s = String(raw || "").trim();
    if (!s || /^data:|^blob:/i.test(s)) return "";
    if (s.startsWith("//")) s = "https:" + s;
    if (s.startsWith("http://")) s = "https://" + s.slice(7);
    if (!/^https:\/\//i.test(s)) return "";
    s = s.replace(/#.*$/, "");
    // Drop x-oss-process resizing queries when present on alicdn.
    let query = "";
    const qIdx = s.indexOf("?");
    if (qIdx >= 0) {
      const base = s.slice(0, qIdx);
      const q = s.slice(qIdx + 1);
      if (!/x-oss-process=/i.test(q) && q) {
        query = "?" + q;
      }
      s = base;
    }
    const low = s.toLowerCase();
    if (
      low.includes("spaceball.gif") ||
      low.includes("blank.gif") ||
      low.includes("/s.gif") ||
      low.includes("grey-pixel") ||
      low.includes("transparent") ||
      low.includes("favicon") ||
      low.includes("icon_") ||
      /\.svg$/i.test(low)
    ) {
      return "";
    }
    // Keep original extension when CDN appends _WxH / _qXX / _.webp / .jpg_...
    s = s.replace(/(\.(?:jpe?g|png|webp|gif))_.*$/i, "$1");
    s = s.replace(/_(\d+x\d+)?(q\d+)?\.jpg_\.webp$/i, ".jpg");
    s = s.replace(/_\.webp$/i, "");
    s = s.replace(/_\d+x\d+q\d+\.(jpe?g|png)$/i, ".$1");
    s = s.replace(/_\d+x\d+\.(jpe?g|png)$/i, ".$1");
    s = s.replace(/_q\d+\.(jpe?g|png)$/i, ".$1");
    s = s.replace(/\.jpg_.*$/i, ".jpg");
    return s + query;
  }

  function unescapeJsString(str) {
    return String(str || "").replace(/\\(u[0-9a-fA-F]{4}|x[0-9a-fA-F]{2}|["'\\/bfnrt])/g, (_, esc) => {
      if (esc === "n") return "\n";
      if (esc === "r") return "\r";
      if (esc === "t") return "\t";
      if (esc === "b") return "\b";
      if (esc === "f") return "\f";
      if (esc.startsWith("u")) return String.fromCharCode(parseInt(esc.slice(1), 16));
      if (esc.startsWith("x")) return String.fromCharCode(parseInt(esc.slice(1), 16));
      return esc;
    });
  }

  // Safely read a quoted JS string literal starting at startIdx without eval.
  function readQuotedLiteral(text, startIdx) {
    const quote = text[startIdx];
    if (quote !== "'" && quote !== '"') return null;
    let i = startIdx + 1;
    let out = "";
    while (i < text.length) {
      const ch = text[i];
      if (ch === "\\" && i + 1 < text.length) {
        out += ch + text[i + 1];
        i += 2;
        continue;
      }
      if (ch === quote) {
        return { value: unescapeJsString(out), end: i + 1 };
      }
      out += ch;
      i++;
    }
    return null;
  }

  // Balanced-brace / balanced-bracket scanner that respects JS strings and escapes.
  function extractBalanced(text, startIdx, openCh, closeCh) {
    if (!text || text[startIdx] !== openCh) return "";
    let depth = 0;
    let inQuote = "";
    for (let i = startIdx; i < text.length; i++) {
      const ch = text[i];
      if (inQuote) {
        if (ch === "\\") {
          i++;
          continue;
        }
        if (ch === inQuote) inQuote = "";
        continue;
      }
      if (ch === "'" || ch === '"') {
        inQuote = ch;
        continue;
      }
      if (ch === openCh) depth++;
      else if (ch === closeCh) {
        depth--;
        if (depth === 0) {
          return text.slice(startIdx, i + 1);
        }
      }
    }
    return "";
  }

  function pickBestFromMainMap(obj) {
    if (!obj || typeof obj !== "object") return "";
    let bestUrl = "";
    let bestArea = -1;
    for (const [k, dims] of Object.entries(obj)) {
      let area = 0;
      if (Array.isArray(dims) && dims.length >= 2) {
        area = (Number(dims[0]) || 0) * (Number(dims[1]) || 0);
      }
      if (area > bestArea) {
        bestArea = area;
        bestUrl = k;
      }
    }
    return bestUrl;
  }

  function extractUrlsFromColorImagesObject(rawBlock) {
    const out = [];
    const seen = new Set();
    const push = (raw) => {
      const norm = normalizeAmazonImageUrl(raw);
      if (norm && !seen.has(norm)) {
        seen.add(norm);
        out.push(norm);
      }
    };

    // Fast path: valid strict JSON.
    try {
      const parsed = JSON.parse(rawBlock);
      const list = Array.isArray(parsed)
        ? parsed
        : (Array.isArray(parsed?.initial) ? parsed.initial : []);
      for (const item of list) {
        if (!item || typeof item !== "object") continue;
        const chosen = item.hiRes || item.large || pickBestFromMainMap(item.main) || item.thumb;
        if (chosen) push(chosen);
      }
      if (out.length > 0) return out;
    } catch {}

    // Safe fallback for single-quoted JS object literals (no eval).
    const initialMatch = rawBlock.match(/['"]?initial['"]?\s*:\s*\[/);
    const searchScope = initialMatch
      ? extractBalanced(rawBlock, initialMatch.index + initialMatch[0].length - 1, "[", "]") || rawBlock
      : rawBlock;

    let pos = 0;
    while (pos < searchScope.length) {
      const objStart = searchScope.indexOf("{", pos);
      if (objStart < 0) break;
      const objStr = extractBalanced(searchScope, objStart, "{", "}");
      if (!objStr) break;
      pos = objStart + objStr.length;

      const hiResMatch = objStr.match(/['"]hiRes['"]\s*:\s*(['"])((?:\\.|(?!\1).)+)\1/);
      const largeMatch = objStr.match(/['"]large['"]\s*:\s*(['"])((?:\\.|(?!\1).)+)\1/);
      let mainBest = "";
      const mainKey = objStr.match(/['"]main['"]\s*:\s*\{/);
      if (mainKey) {
        const mainStr = extractBalanced(objStr, mainKey.index + mainKey[0].length - 1, "{", "}");
        if (mainStr) {
          let bestArea = -1;
          const entryRe = /(['"])(https?:\/\/(?:\\.|(?!\1).)+)\1\s*:\s*\[\s*(\d+)\s*,\s*(\d+)\s*\]/g;
          let em;
          while ((em = entryRe.exec(mainStr)) !== null) {
            const area = (Number(em[3]) || 0) * (Number(em[4]) || 0);
            if (area > bestArea) {
              bestArea = area;
              mainBest = unescapeJsString(em[2]);
            }
          }
        }
      }
      const chosen = (hiResMatch ? unescapeJsString(hiResMatch[2]) : "")
        || (largeMatch ? unescapeJsString(largeMatch[2]) : "")
        || mainBest;
      if (chosen) push(chosen);
    }
    return out;
  }

  // Extract Amazon high-res gallery URLs from <script> tags containing ImageBlockATF / colorImages.
  function extractAmazonColorImages(scriptTexts) {
    const out = [];
    const seen = new Set();
    const push = (u) => {
      if (u && !seen.has(u)) {
        seen.add(u);
        out.push(u);
      }
    };
    for (const rawScript of scriptTexts || []) {
      const txt = String(rawScript || "");
      if (!txt.includes("ImageBlockATF") && !txt.includes("colorImages")) continue;

      const keyRe = /['"]?colorImages['"]?\s*:\s*/g;
      let m;
      while ((m = keyRe.exec(txt)) !== null) {
        let idx = m.index + m[0].length;
        while (idx < txt.length && /\s/.test(txt[idx])) idx++;
        const slice = txt.slice(idx, idx + 32);
        const parseCall = slice.match(/^(?:A\.\$|jQuery|JSON)\.(?:parseJSON|parse)\s*\(\s*/);
        let rawBlock = "";
        if (parseCall) {
          const strStart = idx + parseCall[0].length;
          const lit = readQuotedLiteral(txt, strStart);
          if (lit) rawBlock = lit.value;
        } else if (txt[idx] === "{") {
          rawBlock = extractBalanced(txt, idx, "{", "}");
        } else if (txt[idx] === "[") {
          rawBlock = extractBalanced(txt, idx, "[", "]");
        }
        if (rawBlock) {
          for (const u of extractUrlsFromColorImagesObject(rawBlock)) {
            push(u);
          }
        }
      }

      // Also check A.$.parseJSON('...colorImages...') where colorImages is inside the JSON string.
      const parseRe = /(?:A\.\$|jQuery)\.parseJSON\s*\(\s*(['"])/g;
      let pm;
      while ((pm = parseRe.exec(txt)) !== null) {
        const strStart = pm.index + pm[0].length - 1;
        const lit = readQuotedLiteral(txt, strStart);
        if (!lit || !lit.value.includes("colorImages")) continue;
        try {
          const parsed = JSON.parse(lit.value);
          const initial = parsed?.colorImages?.initial;
          if (Array.isArray(initial)) {
            for (const item of initial) {
              const chosen = item?.hiRes || item?.large || pickBestFromMainMap(item?.main);
              const norm = normalizeAmazonImageUrl(chosen);
              if (norm) push(norm);
            }
          }
        } catch {}
      }
    }
    return out;
  }

  function extractLargestDynamicImageKey(attrValue) {
    if (!attrValue) return "";
    try {
      const obj = JSON.parse(attrValue);
      return pickBestFromMainMap(obj);
    } catch {
      return "";
    }
  }

  function computeScaledSize(width, height) {
    const w = Math.max(1, Number(width) || 1);
    const h = Math.max(1, Number(height) || 1);
    const scale = Math.min(1, MAX_JPEG_WIDTH / w, MAX_JPEG_HEIGHT / h);
    return {
      width: Math.max(1, Math.min(MAX_JPEG_WIDTH, Math.round(w * scale))),
      height: Math.max(1, Math.min(MAX_JPEG_HEIGHT, Math.round(h * scale))),
    };
  }

  function dedupeList(urls) {
    const out = [];
    const seen = new Set();
    for (const u of urls || []) {
      if (u && !seen.has(u)) {
        seen.add(u);
        out.push(u);
      }
    }
    return out;
  }

  function parseAmazonProduct(doc, loc) {
    const href = loc?.href || "";
    const pathname = loc?.pathname || "";
    const host = loc?.hostname || "";
    const asinMatch = pathname.match(/\/dp\/([A-Z0-9]{10})/i)
      || pathname.match(/\/gp\/product\/([A-Z0-9]{10})/i);
    const asinInput = doc.querySelector("#ASIN");
    const asin = (asinMatch?.[1] || asinInput?.value || asinInput?.getAttribute?.("value") || "").toUpperCase();

    const title = cleanText(doc.querySelector("#productTitle")?.textContent, 300) || cleanText(doc.title, 300);
    let brand = cleanText(doc.querySelector("#bylineInfo")?.textContent, 120);
    brand = brand
      .replace(/^(?:Visit the|Brand:\s*|ブランド:\s*|品牌[：:]\s*)/i, "")
      .replace(/\s+(?:Store|ストア)$/i, "")
      .trim();

    const ratingRaw = doc.querySelector("#acrPopover .a-icon-alt")?.textContent
      || doc.querySelector("#acrPopover")?.getAttribute("title")
      || "";
    const ratingMatch = ratingRaw.match(/(\d+(?:[.,]\d+)?)/);
    const rating = ratingMatch ? ratingMatch[1].replace(",", ".") : cleanText(ratingRaw, 24);
    const reviewCount = cleanText(doc.querySelector("#acrCustomerReviewText")?.textContent, 48);

    const priceEl = doc.querySelector(
      "#corePrice_feature_div .a-price .a-offscreen, #corePriceDisplay_desktop_feature_div .a-price .a-offscreen, .priceToPay .a-offscreen, .priceToPay, #priceblock_ourprice, #priceblock_dealprice"
    );
    const { price, currency } = parsePriceAndCurrency(
      priceEl?.textContent || "",
      getAmazonCurrencyFromHost(host)
    );

    // Bullets: standard #feature-bullets + softlines #productFactsDesktopExpander
    const bullets = [];
    const seenBullets = new Set();
    const pushBullet = (raw) => {
      const t = cleanText(raw, 400);
      if (!t || t.length < 3) return;
      if (/^make sure this fits/i.test(t) || /^this fits your/i.test(t)) return;
      const key = t.toLowerCase();
      if (!seenBullets.has(key) && bullets.length < 16) {
        seenBullets.add(key);
        bullets.push(t);
      }
    };
    for (const el of doc.querySelectorAll("#feature-bullets li span.a-list-item")) {
      pushBullet(el.textContent);
    }
    for (const el of doc.querySelectorAll("#productFactsDesktopExpander li")) {
      pushBullet(el.textContent);
    }

    // Specs: detail tables, detail bullets, and softlines product-facts-detail
    const specs = [];
    const seenSpecKeys = new Set();
    const addSpec = (k, v) => {
      const key = cleanText(k, 80).replace(/[\u200e\u200f:：]+$/g, "").trim();
      const val = cleanText(v, 220).replace(/^[\u200e\u200f:：\s]+/g, "").trim();
      if (!key || !val || key === val) return;
      const normKey = key.toLowerCase();
      if (specs.length < 30 && !seenSpecKeys.has(normKey)) {
        seenSpecKeys.add(normKey);
        specs.push(`${key}: ${val}`);
      }
    };
    for (const tr of doc.querySelectorAll("#productDetails_detailBullets_sections1 tr, #productDetails_techSpec_section_1 tr")) {
      const th = tr.querySelector("th")?.textContent;
      const td = tr.querySelector("td")?.textContent;
      if (th && td) addSpec(th, td);
    }
    for (const li of doc.querySelectorAll("#detailBullets_feature_div li span.a-list-item")) {
      const bold = li.querySelector("span.a-text-bold")?.textContent || "";
      const full = li.textContent || "";
      if (bold && full.includes(bold)) {
        addSpec(bold, full.replace(bold, ""));
      }
    }
    for (const row of doc.querySelectorAll("#productFactsDesktopExpander .product-facts-detail")) {
      const cols = row.querySelectorAll(".a-col-left, .a-col-right");
      if (cols.length >= 2) {
        addSpec(cols[0].textContent, cols[1].textContent);
      } else {
        const parts = cleanText(row.textContent, 260).split(/[:：]/);
        if (parts.length >= 2) addSpec(parts[0], parts.slice(1).join(": "));
      }
    }

    // Main gallery high-res from scripts (balanced-brace parser, no eval)
    const scriptTexts = Array.from(doc.querySelectorAll("script")).map((s) => s.textContent || "");
    const mainImages = [];
    const seenAll = new Set();
    const pushMain = (raw) => {
      const u = normalizeAmazonImageUrl(raw);
      if (u && !seenAll.has(u)) {
        seenAll.add(u);
        mainImages.push(u);
      }
    };
    for (const u of extractAmazonColorImages(scriptTexts)) {
      pushMain(u);
    }
    // Fallback to #landingImage
    const landing = doc.querySelector("#landingImage");
    if (landing) {
      pushMain(landing.getAttribute("data-old-hires"));
      pushMain(extractLargestDynamicImageKey(landing.getAttribute("data-a-dynamic-image")));
      pushMain(landing.getAttribute("src"));
    }
    if (mainImages.length === 0) {
      for (const img of doc.querySelectorAll("#altImages li.imageThumbnail img, #imageBlock img")) {
        pushMain(img.getAttribute("data-old-hires") || img.getAttribute("src"));
      }
    }

    // Variants (names + swatch/variant images)
    const variants = [];
    const skuImages = [];
    const seenVar = new Set();
    for (const li of doc.querySelectorAll("#inline-twister-row-color_name li, #variation_color_name li")) {
      const img = li.querySelector("img");
      const rawName = li.getAttribute("title")
        || li.getAttribute("aria-label")
        || img?.getAttribute("alt")
        || li.textContent
        || "";
      const name = cleanText(rawName.replace(/^(?:Click to select|Select)\s+/i, ""), 80);
      if (name && !seenVar.has(name.toLowerCase()) && variants.length < 30) {
        seenVar.add(name.toLowerCase());
        variants.push(name);
      }
      if (img) {
        const u = normalizeAmazonImageUrl(img.getAttribute("data-old-hires") || img.getAttribute("src"));
        if (u && !seenAll.has(u)) {
          seenAll.add(u);
          skuImages.push(u);
        }
      }
    }

    // A+ detail images (skip hidden carousel clones with tiny visible area)
    const detailImages = [];
    for (const img of doc.querySelectorAll("#aplus img, #aplus_feature_div img")) {
      const carouselCard = img.closest(".a-carousel-card");
      if (carouselCard && carouselCard.getAttribute("aria-hidden") === "true") continue;
      if (typeof img.getBoundingClientRect === "function") {
        const rect = img.getBoundingClientRect();
        if (rect.width > 0 && rect.height > 0 && rect.width * rect.height < 4000) continue;
      }
      if (img.naturalWidth > 0 && img.naturalHeight > 0 && Math.min(img.naturalWidth, img.naturalHeight) < 80) {
        continue;
      }
      const raw = img.getAttribute("data-src") || img.getAttribute("data-a-hires") || img.getAttribute("src") || "";
      const u = normalizeAmazonImageUrl(raw);
      if (u && !seenAll.has(u)) {
        seenAll.add(u);
        detailImages.push(u);
      }
    }

    const productMeta = {
      platform: "amazon",
      itemId: asin,
      asin,
      title,
      brand,
      shopName: brand,
      price,
      currency,
      rating,
      reviewCount,
      bullets,
      specs,
      variants,
      mainImages,
      skuImages,
      detailImages,
      mainCount: mainImages.length,
      skuCount: skuImages.length,
      detailCount: detailImages.length,
    };

    return {
      platform: "amazon",
      sourceUrl: href,
      productMeta,
      groups: { main: mainImages, sku: skuImages, detail: detailImages },
      anomalyHint: "",
    };
  }

  function extractIceAppContextFromScripts(scriptTexts) {
    for (const raw of scriptTexts || []) {
      const txt = String(raw || "");
      const idx = txt.indexOf("__ICE_APP_CONTEXT__");
      if (idx < 0) continue;
      const eqIdx = txt.indexOf("=", idx);
      if (eqIdx < 0) continue;
      let start = eqIdx + 1;
      while (start < txt.length && /\s/.test(txt[start])) start++;
      if (txt[start] !== "{") continue;
      const jsonStr = extractBalanced(txt, start, "{", "}");
      if (!jsonStr) continue;
      try {
        const obj = JSON.parse(jsonStr);
        if (obj && typeof obj === "object") return obj;
      } catch {}
    }
    return null;
  }

  function readFirstMatchingText(doc, selectors, maxLen) {
    for (const sel of selectors) {
      const el = doc.querySelector(sel);
      const t = cleanText(el?.textContent, maxLen);
      if (t) return t;
    }
    return "";
  }

  function parseTaobaoProduct(doc, loc) {
    const href = loc?.href || "";
    const host = (loc?.hostname || "").toLowerCase();
    const platform = host.includes("tmall") ? "tmall" : "taobao";
    let itemId = "";
    try {
      const id = new URL(href).searchParams.get("id") || "";
      if (/^\d+$/.test(id)) itemId = id;
    } catch {}

    const scriptTexts = Array.from(doc.querySelectorAll("script")).map((s) => s.textContent || "");
    const ice = extractIceAppContextFromScripts(scriptTexts);
    const iceRes = ice?.loaderData?.home?.data?.res || ice?.loaderData?.item?.data?.res || ice?.data || null;

    let title = cleanText(iceRes?.item?.title, 300)
      || readFirstMatchingText(doc, [
        '[class*="mainTitle--"]',
        '[class*="ItemTitle--"]',
        '[class*="itemTitle--"]',
        "h1",
      ], 300)
      || cleanText(doc.title, 300);

    const shopName = cleanText(iceRes?.seller?.shopName, 120)
      || readFirstMatchingText(doc, [
        '[class*="shopName--"]',
        '[class*="ShopName--"]',
        ".tb-shop-name",
        ".slogo-shopname",
      ], 120);

    const icePrice = iceRes?.componentsVO?.priceVO?.price?.priceText
      || iceRes?.componentsVO?.priceVO?.price?.priceMoney
      || "";
    const domPrice = readFirstMatchingText(doc, [
      '[class*="highlightPrice--"]',
      '[class*="Price--"] [class*="text--"]',
      '[class*="price--"] [class*="text--"]',
      '[class*="Price--"]',
      '[class*="price--"]',
      ".tb-rmb-num",
      ".tm-price",
    ], 80);
    const { price, currency } = parsePriceAndCurrency(String(icePrice || domPrice || ""), "CNY");

    const specs = [];
    const seenSpecKeys = new Set();
    let brand = "";
    const addSpec = (k, v) => {
      const key = cleanText(k, 80).replace(/[:：]+$/g, "").trim();
      const val = cleanText(v, 220).replace(/^[:：\s]+/g, "").trim();
      if (!key || !val) return;
      if (!brand && /^(?:品牌|Brand)$/i.test(key)) brand = val;
      const normKey = key.toLowerCase();
      if (specs.length < 30 && !seenSpecKeys.has(normKey)) {
        seenSpecKeys.add(normKey);
        specs.push(`${key}: ${val}`);
      }
    };

    const iceProps = iceRes?.componentsVO?.extensionInfoVO?.infos
      || iceRes?.item?.props
      || [];
    if (Array.isArray(iceProps)) {
      for (const p of iceProps) {
        if (p && typeof p === "object") {
          const k = p.title || p.name || p.key || "";
          const v = Array.isArray(p.text) ? p.text.join(" / ") : (p.text || p.value || "");
          if (k && v) addSpec(k, v);
        }
      }
    }
    for (const el of doc.querySelectorAll('[class*="attrs--"] [class*="attr--"], [class*="infoItem--"], .attributes-list li, #attributes li')) {
      const raw = cleanText(el.textContent, 240);
      if (!raw) continue;
      const idx = raw.search(/[:：]/);
      if (idx > 0) addSpec(raw.slice(0, idx), raw.slice(idx + 1));
    }

    const mainImages = [];
    const skuImages = [];
    const detailImages = [];
    const variants = [];
    const seenAll = new Set();
    const seenVar = new Set();

    const pushTo = (arr, raw) => {
      const u = normalizeTaobaoImageUrl(raw);
      if (u && !seenAll.has(u)) {
        seenAll.add(u);
        arr.push(u);
      }
    };

    const iceImages = iceRes?.item?.images;
    if (Array.isArray(iceImages)) {
      for (const u of iceImages) pushTo(mainImages, u);
    }

    for (const img of doc.querySelectorAll('#mainPicImageEl, [class*="mainPic--"] img, [class*="mainPic--"], [class*="thumbnailPic--"] img, [class*="thumbnailPic--"]')) {
      if (img.tagName !== "IMG") continue;
      const raw = img.getAttribute("data-src") || img.getAttribute("data-original") || img.getAttribute("src") || "";
      pushTo(mainImages, raw);
    }

    // SKU variants from ICE JSON + DOM
    const skuProps = iceRes?.skuBase?.props;
    if (Array.isArray(skuProps)) {
      for (const prop of skuProps) {
        const vals = Array.isArray(prop?.values) ? prop.values : [];
        for (const v of vals) {
          const name = cleanText(v?.name, 80);
          if (name && !seenVar.has(name.toLowerCase()) && variants.length < 30) {
            seenVar.add(name.toLowerCase());
            variants.push(name);
          }
          if (v?.image) pushTo(skuImages, v.image);
        }
      }
    }
    for (const img of doc.querySelectorAll('[class*="valueItemImg--"] img, [class*="valueItemImg--"], [class*="skuItem--"] img')) {
      if (img.tagName === "IMG") {
        const raw = img.getAttribute("data-src") || img.getAttribute("src") || "";
        pushTo(skuImages, raw);
      }
      const label = cleanText(img.getAttribute("alt") || img.closest('[class*="valueItem--"], [class*="skuItem--"]')?.textContent, 80);
      if (label && !seenVar.has(label.toLowerCase()) && variants.length < 30) {
        seenVar.add(label.toLowerCase());
        variants.push(label);
      }
    }

    // Isolated detail containers ONLY (never mix recommendation carousels)
    let hasLazyPlaceholder = false;
    const detailRoots = doc.querySelectorAll("#imageTextInfo-content, .desc-root, .descV8-container, #description");
    for (const root of detailRoots) {
      for (const img of root.querySelectorAll("img")) {
        const ksLazy = img.getAttribute("data-ks-lazyload");
        const rawSrc = img.getAttribute("src") || "";
        if (ksLazy && (/spaceball\.gif/i.test(rawSrc) || !rawSrc)) {
          hasLazyPlaceholder = true;
        }
        const raw = ksLazy
          || img.getAttribute("data-src")
          || img.getAttribute("data-original")
          || img.getAttribute("data-lazy")
          || rawSrc;
        if (img.naturalWidth > 0 && img.naturalHeight > 0 && Math.max(img.naturalWidth, img.naturalHeight) < 100) {
          continue;
        }
        pushTo(detailImages, raw);
      }
    }

    const bullets = specs.slice(0, 8);

    const anomalyHint = (detailRoots.length === 0 || detailImages.length <= 1 || hasLazyPlaceholder)
      ? "检测到页面未加载完详情图，可手动向下滚动后再打开"
      : "";

    const productMeta = {
      platform,
      itemId,
      asin: "",
      title,
      brand,
      shopName,
      price,
      currency,
      rating: "",
      reviewCount: "",
      bullets,
      specs,
      variants,
      mainImages,
      skuImages,
      detailImages,
      mainCount: mainImages.length,
      skuCount: skuImages.length,
      detailCount: detailImages.length,
    };

    return {
      platform,
      sourceUrl: href,
      productMeta,
      groups: { main: mainImages, sku: skuImages, detail: detailImages },
      anomalyHint,
    };
  }

  function formatSummaryText(meta, editedTitle) {
    const lines = [];
    const t = cleanText(editedTitle || meta.title, 300);
    if (t) lines.push(t);
    const infoParts = [];
    if (meta.brand) infoParts.push(`品牌: ${meta.brand}`);
    if (meta.shopName && meta.shopName !== meta.brand) infoParts.push(`店铺: ${meta.shopName}`);
    if (meta.price) infoParts.push(`价格: ${meta.currency ? meta.currency + " " : ""}${meta.price}`);
    if (meta.rating) infoParts.push(`评分: ${meta.rating}${meta.reviewCount ? ` (${meta.reviewCount})` : ""}`);
    if (meta.asin) infoParts.push(`ASIN: ${meta.asin}`);
    else if (meta.itemId) infoParts.push(`商品ID: ${meta.itemId}`);
    if (infoParts.length) lines.push(infoParts.join(" | "));
    if (Array.isArray(meta.variants) && meta.variants.length) {
      lines.push(`变体: ${meta.variants.slice(0, 12).join(" / ")}`);
    }
    if (Array.isArray(meta.bullets) && meta.bullets.length) {
      lines.push("", ...meta.bullets.map((b) => `- ${b}`));
    }
    const specList = Array.isArray(meta.specs) ? meta.specs.filter(Boolean) : [];
    if (specList.length) {
      lines.push("", ...specList.slice(0, 16));
    }
    return lines.join("\n").slice(0, 3000);
  }

  // Export pure helpers when loaded inside Node for unit verification.
  const exported = {
    detectPlatform,
    normalizeAmazonImageUrl,
    normalizeTaobaoImageUrl,
    extractAmazonColorImages,
    extractBalanced,
    computeScaledSize,
    parsePriceAndCurrency,
  };
  if (typeof module !== "undefined" && module.exports) {
    module.exports = exported;
  }

  // Only mount passive UI in a real browser content-script context.
  if (typeof window === "undefined" || typeof document === "undefined") {
    return;
  }
  if (window.__handrawEcomClipperLoaded) return;

  const initialPlatform = detectPlatform(location.href);
  if (!initialPlatform) return;
  window.__handrawEcomClipperLoaded = true;

  function encodeBitmapToJpegDataUrl(source, width, height) {
    const scaled = computeScaledSize(width, height);
    const canvas = document.createElement("canvas");
    canvas.width = scaled.width;
    canvas.height = scaled.height;
    try {
      const ctx = canvas.getContext("2d");
      ctx.fillStyle = "#FFFFFF";
      ctx.fillRect(0, 0, scaled.width, scaled.height);
      ctx.drawImage(source, 0, 0, scaled.width, scaled.height);
      for (const q of [0.88, 0.72, 0.55]) {
        const dataUrl = canvas.toDataURL("image/jpeg", q);
        if (dataUrl.startsWith("data:image/jpeg;") && dataUrl.length <= MAX_DATA_URL_BYTES) {
          return dataUrl;
        }
      }
      return "";
    } finally {
      canvas.width = 0;
      canvas.height = 0;
    }
  }

  function loadImageElement(url, anonymous) {
    return new Promise((resolve, reject) => {
      const img = new Image();
      if (anonymous) img.crossOrigin = "anonymous";
      img.referrerPolicy = "no-referrer";
      const timer = setTimeout(() => {
        img.src = "";
        reject(new Error("timeout"));
      }, 10000);
      img.onload = () => {
        clearTimeout(timer);
        if (img.naturalWidth > 0 && img.naturalHeight > 0) resolve(img);
        else reject(new Error("empty"));
      };
      img.onerror = () => {
        clearTimeout(timer);
        reject(new Error("load_error"));
      };
      img.src = url;
    });
  }

  async function fetchAndEncodeImage(url) {
    // 1. Direct CORS-clean canvas draw (fast path)
    try {
      const img = await loadImageElement(url, true);
      const dataUrl = encodeBitmapToJpegDataUrl(img, img.naturalWidth, img.naturalHeight);
      if (dataUrl) return dataUrl;
    } catch {}

    // 2. Fallback via background service worker fetchEcomImage (avoids canvas taint)
    try {
      const res = await chrome.runtime.sendMessage({ type: "fetchEcomImage", url });
      if (!res?.ok || !res.dataUrl) return "";
      const blob = await (await fetch(res.dataUrl)).blob();
      if (typeof createImageBitmap === "function") {
        const bitmap = await createImageBitmap(blob);
        try {
          return encodeBitmapToJpegDataUrl(bitmap, bitmap.width, bitmap.height);
        } finally {
          bitmap.close?.();
        }
      }
      const img = await loadImageElement(res.dataUrl, false);
      return encodeBitmapToJpegDataUrl(img, img.naturalWidth, img.naturalHeight);
    } catch {
      return "";
    }
  }

  async function encodeImagesInBatches(urls, onProgress) {
    const results = new Array(urls.length).fill("");
    let done = 0;
    const concurrency = 4;
    let cursor = 0;
    const worker = async () => {
      while (cursor < urls.length) {
        const idx = cursor++;
        results[idx] = await fetchAndEncodeImage(urls[idx]);
        done++;
        if (onProgress) onProgress(done, urls.length);
      }
    };
    const runners = [];
    for (let i = 0; i < Math.min(concurrency, urls.length); i++) {
      runners.push(worker());
    }
    await Promise.all(runners);
    return results.filter(Boolean);
  }

  function parseCurrentPage() {
    const p = detectPlatform(location.href) || initialPlatform;
    return p === "amazon"
      ? parseAmazonProduct(document, location)
      : parseTaobaoProduct(document, location);
  }

  // Passive floating pill button + closed Shadow DOM picker drawer
  const host = document.createElement("div");
  host.style.cssText = "position:fixed;right:24px;bottom:24px;z-index:2147483646;";
  const shadow = host.attachShadow({ mode: "closed" });

  const style = document.createElement("style");
  style.textContent = `
    :host { all: initial; font-family: "PingFang SC", "Microsoft YaHei", system-ui, -apple-system, sans-serif; }
    .hd-pill {
      display: inline-flex;
      align-items: center;
      gap: 6px;
      cursor: pointer;
      border-radius: 24px;
      border: 1px solid rgba(255, 255, 255, 0.38);
      background: #a73521;
      color: #fffaf2;
      padding: 11px 18px;
      font: 600 14px/1.2 "PingFang SC", "Microsoft YaHei", system-ui, sans-serif;
      box-shadow: 0 6px 20px rgba(67, 32, 13, 0.28);
      transition: transform 0.14s ease, background 0.14s ease;
    }
    .hd-pill:hover { background: #8f2a18; transform: translateY(-1px); }
    .hd-pill:active { transform: translateY(0); }

    .hd-backdrop {
      position: fixed;
      inset: 0;
      background: rgba(24, 20, 17, 0.32);
      z-index: 2147483646;
      display: flex;
      justify-content: flex-end;
    }
    .hd-drawer {
      width: min(460px, 94vw);
      height: 100vh;
      background: #fbf8f3;
      color: #231e1a;
      display: flex;
      flex-direction: column;
      border-left: 1px solid #e3dbd0;
      box-shadow: -8px 0 32px rgba(28, 20, 14, 0.18);
      font-size: 13px;
      line-height: 1.45;
    }
    .hd-head {
      display: flex;
      align-items: center;
      justify-content: space-between;
      gap: 10px;
      padding: 14px 16px;
      border-bottom: 1px solid #e6dfd5;
      background: #f5efe6;
    }
    .hd-head-left { display: flex; align-items: center; gap: 8px; min-width: 0; }
    .hd-badge {
      display: inline-flex;
      align-items: center;
      padding: 2px 8px;
      border-radius: 6px;
      font-size: 11px;
      font-weight: 700;
      letter-spacing: 0.02em;
      color: #fffaf2;
      background: #2d2621;
      flex-shrink: 0;
    }
    .hd-badge.amazon { background: #c77405; }
    .hd-badge.taobao { background: #d64e12; }
    .hd-badge.tmall { background: #b81d24; }
    .hd-id { font-size: 12px; color: #6c6258; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
    .hd-close {
      cursor: pointer;
      border: 1px solid #ddd4c7;
      background: #fffdf9;
      color: #3a322c;
      border-radius: 8px;
      width: 28px;
      height: 28px;
      font-size: 16px;
      line-height: 1;
      display: inline-flex;
      align-items: center;
      justify-content: center;
      flex-shrink: 0;
    }
    .hd-close:hover { background: #f0e8dc; }

    .hd-body {
      flex: 1;
      overflow-y: auto;
      padding: 14px 16px;
      display: flex;
      flex-direction: column;
      gap: 14px;
    }
    .hd-field label {
      display: block;
      font-size: 11px;
      font-weight: 600;
      color: #6b6156;
      margin-bottom: 4px;
    }
    .hd-input, .hd-textarea {
      width: 100%;
      box-sizing: border-box;
      border: 1px solid #dcd3c6;
      border-radius: 8px;
      background: #fffdf9;
      color: #231e1a;
      padding: 8px 10px;
      font: 400 13px/1.45 "PingFang SC", "Microsoft YaHei", system-ui, sans-serif;
      outline: none;
    }
    .hd-input:focus, .hd-textarea:focus { border-color: #a73521; }
    .hd-meta-strip {
      display: flex;
      flex-wrap: wrap;
      gap: 6px;
    }
    .hd-chip {
      padding: 3px 8px;
      border-radius: 6px;
      background: #f1ebe2;
      color: #463d35;
      font-size: 12px;
      border: 1px solid #e4dbcf;
    }
    .hd-chip.price { color: #a73521; font-weight: 700; background: #faf0ec; border-color: #ecd1c8; }

    .hd-warn {
      display: flex;
      align-items: center;
      justify-content: space-between;
      gap: 8px;
      padding: 9px 11px;
      border-radius: 8px;
      background: #fdf4e3;
      border: 1px solid #e7cf9e;
      color: #6e4e13;
      font-size: 12px;
    }
    .hd-link-btn {
      cursor: pointer;
      border: 1px solid #d9bf8b;
      background: #fffaf0;
      color: #6e4e13;
      border-radius: 6px;
      padding: 3px 8px;
      font-size: 11px;
      font-weight: 600;
      white-space: nowrap;
      flex-shrink: 0;
    }
    .hd-link-btn:hover { background: #f8ebd0; }

    .hd-details {
      border: 1px solid #e6dfd5;
      border-radius: 8px;
      background: #f7f2ea;
      padding: 8px 10px;
    }
    .hd-details summary {
      cursor: pointer;
      font-size: 12px;
      font-weight: 600;
      color: #473e36;
      user-select: none;
    }
    .hd-bullets {
      margin: 8px 0 0;
      padding-left: 18px;
      font-size: 12px;
      color: #3d352e;
    }
    .hd-bullets li { margin-bottom: 4px; }

    .hd-group { display: flex; flex-direction: column; gap: 8px; }
    .hd-group-head {
      display: flex;
      align-items: center;
      justify-content: space-between;
      gap: 8px;
    }
    .hd-group-title { font-size: 12px; font-weight: 700; color: #2f2822; }
    .hd-group-actions { display: flex; gap: 6px; }
    .hd-mini-btn {
      cursor: pointer;
      border: 1px solid #ddd4c7;
      background: #fffdf9;
      color: #4b4239;
      border-radius: 6px;
      padding: 2px 7px;
      font-size: 11px;
    }
    .hd-mini-btn:hover { background: #f0e8dc; }

    .hd-grid {
      display: grid;
      grid-template-columns: repeat(4, 1fr);
      gap: 8px;
    }
    .hd-tile {
      position: relative;
      aspect-ratio: 1 / 1;
      border-radius: 8px;
      overflow: hidden;
      border: 2px solid #e3dbd0;
      background: #efe9e0;
      cursor: pointer;
      padding: 0;
      display: block;
    }
    .hd-tile.selected { border-color: #a73521; box-shadow: 0 0 0 1px rgba(167, 53, 33, 0.25); }
    .hd-tile img { width: 100%; height: 100%; object-fit: cover; display: block; }
    .hd-tile-check {
      position: absolute;
      top: 4px;
      right: 4px;
      width: 18px;
      height: 18px;
      border-radius: 50%;
      background: rgba(35, 30, 26, 0.55);
      color: #fff;
      font-size: 11px;
      font-weight: 700;
      display: flex;
      align-items: center;
      justify-content: center;
      border: 1px solid rgba(255, 255, 255, 0.75);
    }
    .hd-tile.selected .hd-tile-check { background: #a73521; }
    .hd-empty { font-size: 12px; color: #84796e; padding: 6px 0; }

    .hd-foot {
      padding: 12px 16px;
      border-top: 1px solid #e6dfd5;
      background: #f5efe6;
      display: flex;
      flex-direction: column;
      gap: 8px;
    }
    .hd-status { font-size: 12px; color: #5b5248; min-height: 16px; }
    .hd-status.err { color: #b8332a; font-weight: 600; }
    .hd-status.ok { color: #286e49; font-weight: 600; }
    .hd-foot-row { display: flex; align-items: center; justify-content: space-between; gap: 10px; }
    .hd-count { font-size: 12px; color: #4f463d; font-weight: 600; }
    .hd-submit {
      cursor: pointer;
      border: none;
      border-radius: 8px;
      background: #a73521;
      color: #fffaf2;
      padding: 9px 18px;
      font: 600 13px/1.2 "PingFang SC", "Microsoft YaHei", system-ui, sans-serif;
    }
    .hd-submit:hover:not(:disabled) { background: #8f2a18; }
    .hd-submit:disabled { opacity: 0.55; cursor: not-allowed; }
    .hd-launch {
      cursor: pointer;
      border: 1px solid #a73521;
      background: #fffdf9;
      color: #a73521;
      border-radius: 8px;
      padding: 7px 12px;
      font-size: 12px;
      font-weight: 600;
    }
  `;

  const pill = document.createElement("button");
  pill.type = "button";
  pill.className = "hd-pill";
  pill.textContent = "✦ 复刻商品";
  pill.title = "打开商品素材选择器，手动勾选图片并发送到本机手绘风灵感复刻";

  shadow.append(style, pill);
  document.documentElement.append(host);

  let backdrop = null;

  function closeDrawer() {
    if (backdrop) {
      backdrop.remove();
      backdrop = null;
    }
  }

  function openDrawer() {
    closeDrawer();
    let parsed = parseCurrentPage();
    let selected = new Set();
    let busy = false;

    const resetDefaultSelection = () => {
      selected = new Set();
      const order = [...parsed.groups.main, ...parsed.groups.sku, ...parsed.groups.detail];
      for (const u of order) {
        if (selected.size >= MAX_IMAGES) break;
        selected.add(u);
      }
    };
    resetDefaultSelection();

    backdrop = document.createElement("div");
    backdrop.className = "hd-backdrop";
    backdrop.addEventListener("click", (e) => {
      if (e.target === backdrop && !busy) closeDrawer();
    });

    const drawer = document.createElement("div");
    drawer.className = "hd-drawer";
    drawer.setAttribute("role", "dialog");
    drawer.setAttribute("aria-label", "商品复刻素材选择");

    const head = document.createElement("div");
    head.className = "hd-head";
    const headLeft = document.createElement("div");
    headLeft.className = "hd-head-left";
    const badge = document.createElement("span");
    badge.className = "hd-badge " + parsed.platform;
    badge.textContent = parsed.platform === "amazon" ? "Amazon" : (parsed.platform === "tmall" ? "天猫" : "淘宝");
    const idSpan = document.createElement("span");
    idSpan.className = "hd-id";
    idSpan.textContent = parsed.productMeta.asin
      ? `ASIN ${parsed.productMeta.asin}`
      : (parsed.productMeta.itemId ? `ID ${parsed.productMeta.itemId}` : "");
    headLeft.append(badge, idSpan);
    const closeBtn = document.createElement("button");
    closeBtn.type = "button";
    closeBtn.className = "hd-close";
    closeBtn.textContent = "×";
    closeBtn.setAttribute("aria-label", "关闭");
    closeBtn.addEventListener("click", () => { if (!busy) closeDrawer(); });
    head.append(headLeft, closeBtn);

    const body = document.createElement("div");
    body.className = "hd-body";

    const foot = document.createElement("div");
    foot.className = "hd-foot";
    const statusEl = document.createElement("div");
    statusEl.className = "hd-status";
    const footRow = document.createElement("div");
    footRow.className = "hd-foot-row";
    const countEl = document.createElement("span");
    countEl.className = "hd-count";
    const actionsWrap = document.createElement("div");
    actionsWrap.style.cssText = "display:flex;gap:8px;align-items:center;";
    const submitBtn = document.createElement("button");
    submitBtn.type = "button";
    submitBtn.className = "hd-submit";
    submitBtn.textContent = "发送到灵感复刻";
    actionsWrap.append(submitBtn);
    footRow.append(countEl, actionsWrap);
    foot.append(statusEl, footRow);

    let titleInput = null;
    let launchBtn = null;

    const setStatus = (msg, kind) => {
      statusEl.textContent = msg || "";
      statusEl.className = "hd-status" + (kind ? " " + kind : "");
    };

    const updateCount = () => {
      const totalAvail = parsed.groups.main.length + parsed.groups.sku.length + parsed.groups.detail.length;
      const cap = Math.min(MAX_IMAGES, totalAvail);
      countEl.textContent = totalAvail > MAX_IMAGES
        ? `已选 ${selected.size} / ${MAX_IMAGES} 张（共 ${totalAvail} 张）`
        : `已选 ${selected.size} / ${cap} 张`;
      submitBtn.disabled = busy || (selected.size === 0 && !cleanText(titleInput?.value, 100));
    };

    const renderBody = () => {
      body.replaceChildren();
      const meta = parsed.productMeta;

      const titleField = document.createElement("div");
      titleField.className = "hd-field";
      const titleLabel = document.createElement("label");
      titleLabel.textContent = "商品标题";
      titleInput = document.createElement("input");
      titleInput.type = "text";
      titleInput.className = "hd-input";
      titleInput.value = meta.title || "";
      titleInput.placeholder = "可手动调整商品标题";
      titleInput.addEventListener("input", updateCount);
      titleInput.addEventListener("keydown", (e) => {
        if (e.isComposing || e.keyCode === 229) return;
        if (e.key === "Escape" && !busy) closeDrawer();
      });
      titleField.append(titleLabel, titleInput);
      body.append(titleField);

      const metaStrip = document.createElement("div");
      metaStrip.className = "hd-meta-strip";
      const addChip = (text, cls) => {
        if (!text) return;
        const c = document.createElement("span");
        c.className = "hd-chip" + (cls ? " " + cls : "");
        c.textContent = text;
        metaStrip.append(c);
      };
      if (meta.price) addChip(`${meta.currency ? meta.currency + " " : ""}${meta.price}`, "price");
      if (meta.brand) addChip(`品牌: ${meta.brand}`);
      if (meta.shopName && meta.shopName !== meta.brand) addChip(`店铺: ${meta.shopName}`);
      if (meta.rating) addChip(`评分 ${meta.rating}${meta.reviewCount ? ` · ${meta.reviewCount}` : ""}`);
      if (meta.variants.length) addChip(`变体 ${meta.variants.length} 项`);
      if (metaStrip.childNodes.length > 0) body.append(metaStrip);

      if (parsed.anomalyHint) {
        const warn = document.createElement("div");
        warn.className = "hd-warn";
        const warnText = document.createElement("span");
        warnText.textContent = parsed.anomalyHint;
        const rescanBtn = document.createElement("button");
        rescanBtn.type = "button";
        rescanBtn.className = "hd-link-btn";
        rescanBtn.textContent = "重新读取";
        rescanBtn.addEventListener("click", () => {
          if (busy) return;
          parsed = parseCurrentPage();
          resetDefaultSelection();
          renderBody();
          updateCount();
          setStatus("已重新读取当前页面。", "");
        });
        warn.append(warnText, rescanBtn);
        body.append(warn);
      }

      const specList = Array.isArray(meta.specs) ? meta.specs.filter(Boolean) : [];
      if (meta.bullets.length > 0 || specList.length > 0) {
        const det = document.createElement("details");
        det.className = "hd-details";
        const sum = document.createElement("summary");
        sum.textContent = `卖点与参数（卖点 ${meta.bullets.length} · 参数 ${specList.length}）`;
        det.append(sum);
        if (meta.bullets.length > 0) {
          const ul = document.createElement("ul");
          ul.className = "hd-bullets";
          for (const b of meta.bullets.slice(0, 10)) {
            const li = document.createElement("li");
            li.textContent = b;
            ul.append(li);
          }
          det.append(ul);
        }
        if (specList.length > 0) {
          const specUl = document.createElement("ul");
          specUl.className = "hd-bullets";
          for (const line of specList.slice(0, 12)) {
            const li = document.createElement("li");
            li.textContent = line;
            specUl.append(li);
          }
          det.append(specUl);
        }
        body.append(det);
      }

      const groupDefs = [
        { key: "main", title: "主图 (Main)", urls: parsed.groups.main },
        { key: "sku", title: "SKU 变体图", urls: parsed.groups.sku },
        { key: "detail", title: parsed.platform === "amazon" ? "A+ 详情图 (Detail/A+)" : "详情图 (Detail)", urls: parsed.groups.detail },
      ];

      for (const g of groupDefs) {
        const sec = document.createElement("div");
        sec.className = "hd-group";
        const gHead = document.createElement("div");
        gHead.className = "hd-group-head";
        const gTitle = document.createElement("span");
        gTitle.className = "hd-group-title";
        gTitle.textContent = `${g.title} · ${g.urls.length} 张`;
        const gActions = document.createElement("div");
        gActions.className = "hd-group-actions";
        const allBtn = document.createElement("button");
        allBtn.type = "button";
        allBtn.className = "hd-mini-btn";
        allBtn.textContent = "全选";
        const noneBtn = document.createElement("button");
        noneBtn.type = "button";
        noneBtn.className = "hd-mini-btn";
        noneBtn.textContent = "清空";
        gActions.append(allBtn, noneBtn);
        gHead.append(gTitle, gActions);
        sec.append(gHead);

        if (g.urls.length === 0) {
          const empty = document.createElement("div");
          empty.className = "hd-empty";
          empty.textContent = "当前页面未检测到该分类图片";
          sec.append(empty);
          body.append(sec);
          continue;
        }

        const grid = document.createElement("div");
        grid.className = "hd-grid";
        const tileByUrl = new Map();

        const syncTile = (url) => {
          const tile = tileByUrl.get(url);
          if (!tile) return;
          const on = selected.has(url);
          tile.classList.toggle("selected", on);
          const chk = tile.querySelector(".hd-tile-check");
          if (chk) chk.textContent = on ? "✓" : "";
        };

        allBtn.addEventListener("click", () => {
          for (const u of g.urls) {
            if (selected.size >= MAX_IMAGES && !selected.has(u)) {
              setStatus(`最多可选择 ${MAX_IMAGES} 张图片`, "err");
              break;
            }
            selected.add(u);
            syncTile(u);
          }
          updateCount();
        });
        noneBtn.addEventListener("click", () => {
          for (const u of g.urls) {
            selected.delete(u);
            syncTile(u);
          }
          updateCount();
        });

        for (const u of g.urls) {
          const tile = document.createElement("button");
          tile.type = "button";
          tile.className = "hd-tile" + (selected.has(u) ? " selected" : "");
          tile.title = u;
          const img = document.createElement("img");
          img.src = u;
          img.loading = "lazy";
          img.referrerPolicy = "no-referrer";
          img.alt = "";
          const chk = document.createElement("span");
          chk.className = "hd-tile-check";
          chk.textContent = selected.has(u) ? "✓" : "";
          tile.append(img, chk);
          tile.addEventListener("click", () => {
            if (busy) return;
            if (selected.has(u)) {
              selected.delete(u);
            } else {
              if (selected.size >= MAX_IMAGES) {
                setStatus(`最多可选择 ${MAX_IMAGES} 张图片`, "err");
                return;
              }
              selected.add(u);
              setStatus("", "");
            }
            syncTile(u);
            updateCount();
          });
          tileByUrl.set(u, tile);
          grid.append(tile);
        }
        sec.append(grid);
        body.append(sec);
      }
    };

    submitBtn.addEventListener("click", async (e) => {
      if (!e.isTrusted || busy) return;
      const orderedSelected = dedupeList([
        ...parsed.groups.main,
        ...parsed.groups.sku,
        ...parsed.groups.detail,
      ]).filter((u) => selected.has(u)).slice(0, MAX_IMAGES);

      const editedTitle = cleanText(titleInput?.value, 100) || cleanText(parsed.productMeta.title, 100);
      if (orderedSelected.length === 0 && !editedTitle) {
        setStatus("请至少选择一张图片或填写商品标题", "err");
        return;
      }

      busy = true;
      submitBtn.disabled = true;
      if (launchBtn) {
        launchBtn.remove();
        launchBtn = null;
      }
      submitBtn.textContent = "处理中…";
      setStatus(orderedSelected.length > 0 ? `正在下载并压缩图片 0 / ${orderedSelected.length}…` : "正在发送…", "");

      try {
        const dataUrls = orderedSelected.length > 0
          ? await encodeImagesInBatches(orderedSelected, (done, total) => {
              setStatus(`正在下载并压缩图片 ${done} / ${total}…`, "");
            })
          : [];

        if (orderedSelected.length > 0 && dataUrls.length === 0) {
          setStatus("所选图片均无法读取，请检查网络或刷新页面后重试", "err");
          return;
        }

        const mainImages = dedupeList(parsed.groups.main).slice(0, MAX_IMAGES);
        const skuImages = dedupeList(parsed.groups.sku).slice(0, MAX_IMAGES);
        const detailImages = dedupeList(parsed.groups.detail).slice(0, MAX_IMAGES);
        const totalAll = parsed.groups.main.length + parsed.groups.sku.length + parsed.groups.detail.length;
        const productMeta = {
          ...parsed.productMeta,
          title: cleanText(titleInput?.value, 300) || parsed.productMeta.title,
          mainImages,
          skuImages,
          detailImages,
          mainCount: parsed.groups.main.length,
          skuCount: parsed.groups.sku.length,
          detailCount: parsed.groups.detail.length,
        };
        const payload = {
          images: dataUrls,
          title: editedTitle,
          text: formatSummaryText(productMeta, editedTitle),
          sourceUrl: location.href,
          platform: parsed.platform,
          contentType: "image",
          total: totalAll,
          truncated: totalAll > dataUrls.length,
          productMeta,
        };

        setStatus("正在发送到本机手绘风客户端…", "");
        const res = await chrome.runtime.sendMessage({ type: "sendRemix", payload });
        if (res?.ok) {
          setStatus(`✓ 已发送 ${dataUrls.length} 张图片到灵感复刻`, "ok");
          setTimeout(() => { if (!busy) closeDrawer(); }, 1100);
        } else if (res?.offline) {
          setStatus("未检测到运行中的手绘风客户端，请先打开客户端后重试", "err");
          launchBtn = document.createElement("button");
          launchBtn.type = "button";
          launchBtn.className = "hd-launch";
          launchBtn.textContent = "打开客户端";
          launchBtn.addEventListener("click", () => { location.href = "handraw://studio"; });
          actionsWrap.prepend(launchBtn);
        } else {
          setStatus(res?.error || "发送失败，请检查客户端配对状态", "err");
        }
      } catch (err) {
        setStatus("发送失败：" + (err?.message || "未知错误"), "err");
      } finally {
        busy = false;
        submitBtn.textContent = "发送到灵感复刻";
        updateCount();
      }
    });

    drawer.append(head, body, foot);
    backdrop.append(drawer);
    shadow.append(backdrop);
    renderBody();
    updateCount();
  }

  pill.addEventListener("click", (e) => {
    if (!e.isTrusted) return;
    if (backdrop) closeDrawer();
    else openDrawer();
  });
})();
