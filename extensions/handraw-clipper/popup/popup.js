const statusPill = document.getElementById("status-pill");
const inClientUrl = document.getElementById("in-client-url");
const inClipToken = document.getElementById("in-clip-token");
const inAutoOrg = document.getElementById("in-auto-org");
const inSiteBase = document.getElementById("in-site-base");
const inSiteToken = document.getElementById("in-site-token");
const btnSave = document.getElementById("btn-save");
const btnClipNow = document.getElementById("btn-clip-now");
const msgEl = document.getElementById("msg");
const recentCountEl = document.getElementById("recent-count");
const recentListEl = document.getElementById("recent-list");

function setMsg(text, kind = "") {
  msgEl.textContent = text || "";
  msgEl.className = "msg" + (kind ? ` is-${kind}` : "");
}

function renderStatus(local, hasCloud) {
  if (local?.ok) {
    statusPill.textContent = "🟢 本机已连接";
    statusPill.className = "pill is-ok";
    return;
  }
  if (hasCloud) {
    statusPill.textContent = "☁ 云端暂存模式";
    statusPill.className = "pill is-warn";
    return;
  }
  statusPill.textContent = "🔴 未配对";
  statusPill.className = "pill is-err";
}

function renderRecent(list) {
  const items = Array.isArray(list) ? list : [];
  recentCountEl.textContent = `${items.length} 条`;
  recentListEl.replaceChildren();
  if (!items.length) {
    const p = document.createElement("p");
    p.className = "muted";
    p.textContent = "还没有收集记录。在 X 推文点「📌 收进手绘风」、在 ChatGPT 点右下角「📌 批量抓取灵感」或在任意图片上右键即可开始。";
    recentListEl.appendChild(p);
    return;
  }
  const labels = { local: "已进本机", cloud: "云端暂存", failed: "失败" };
  for (const it of items) {
    const row = document.createElement("div");
    row.className = "recent-item";
    const title = document.createElement("span");
    title.className = "recent-title";
    title.textContent = it.title || "未命名灵感";
    title.title = it.error || it.sourceUrl || it.title || "";
    const tag = document.createElement("span");
    tag.className = `recent-tag ${it.channel || ""}`;
    tag.textContent = labels[it.channel] || it.channel || "";
    row.append(title, tag);
    recentListEl.appendChild(row);
  }
}

function normalizeClientInput(raw) {
  const s = String(raw || "").trim();
  if (!s) return "http://127.0.0.1:18520";
  if (/^\d+$/.test(s)) return `http://127.0.0.1:${s}`;
  // Strip trailing /api/inspirations/clip if user pasted full endpoint
  return s.replace(/\/api\/inspirations\/clip\/?$/i, "").replace(/\/+$/, "");
}

function isChatGPTUrl(url) {
  return /^https:\/\/(?:chatgpt\.com|chat\.openai\.com)\//i.test(String(url || ""));
}

async function init() {
  try {
    const [st, tabs] = await Promise.all([
      chrome.runtime.sendMessage({ type: "getState" }),
      chrome.tabs.query({ active: true, currentWindow: true }).catch(() => []),
    ]);
    const activeTab = tabs?.[0] || null;
    if (/^https:\/\/([\w-]+\.)*xiaohongshu\.com\//i.test(activeTab?.url)) {
      btnClipNow.disabled = true;
      btnClipNow.textContent = "请在笔记页点击「灵感复刻」";
    }
    if (isChatGPTUrl(activeTab?.url)) {
      btnClipNow.textContent = "📌 批量抓取 ChatGPT";
    } else if (/^https:\/\/mp\.weixin\.qq\.com\/s/i.test(activeTab?.url || "")) {
      btnClipNow.textContent = "📌 无损采集公众号文章";
    } else if (/^https:\/\/(?:www\.|zhuanlan\.)?zhihu\.com\//i.test(activeTab?.url || "")) {
      btnClipNow.textContent = "📌 采集知乎正文";
    }
    if (st?.config) {
      inClientUrl.value = st.config.clientUrl || "";
      inClipToken.value = st.config.clipToken || "";
      inAutoOrg.checked = st.config.autoOrganize !== false;
      inSiteBase.value = st.config.siteBase || "https://handraw-style.com";
      inSiteToken.value = st.config.siteToken || "";
    }
    renderStatus(st?.local, Boolean(st?.config?.siteToken));
    renderRecent(st?.recentClips || []);
    if (!st?.local?.ok && st?.local?.error && st?.config?.clipToken) {
      setMsg(st.local.error, "err");
    }
  } catch (err) {
    setMsg(`初始化失败：${err?.message || err}`, "err");
  }
}

btnSave.addEventListener("click", async () => {
  btnSave.disabled = true;
  setMsg("正在测试本机客户端连接…");
  try {
    const config = {
      clientUrl: normalizeClientInput(inClientUrl.value),
      clipToken: inClipToken.value.trim(),
      autoOrganize: inAutoOrg.checked,
      siteBase: inSiteBase.value.trim() || "https://handraw-style.com",
      siteToken: inSiteToken.value.trim(),
    };
    inClientUrl.value = config.clientUrl;
    const res = await chrome.runtime.sendMessage({ type: "saveConfig", config });
    renderStatus(res?.local, Boolean(config.siteToken));
    if (res?.local?.ok) {
      setMsg(`连接成功！手绘风客户端 ${res.local.version || ""}`, "ok");
    } else if (config.siteToken) {
      setMsg(`本机未开启（${res?.local?.error || "离线"}），已启用云端暂存模式`, "");
    } else {
      setMsg(res?.local?.error || "连接失败，请确认客户端正在运行且 Token 正确", "err");
    }
  } catch (err) {
    setMsg(`保存失败：${err?.message || err}`, "err");
  } finally {
    btnSave.disabled = false;
  }
});

btnClipNow.addEventListener("click", async () => {
  btnClipNow.disabled = true;
  setMsg("正在采集当前标签页内容…");
  try {
    const [tab] = await chrome.tabs.query({ active: true, currentWindow: true });
    if (!tab?.id) {
      setMsg("无法读取当前标签页", "err");
      return;
    }

    if (/^https:\/\/([\w-]+\.)*xiaohongshu\.com\//i.test(tab.url)) {
      setMsg("请在笔记页面点击「灵感复刻」");
      return;
    }

    // On ChatGPT tabs, open the in-page batch Prompt + Image Group picker (#221).
    if (isChatGPTUrl(tab.url)) {
      let opened = false;
      try {
        const resp = await chrome.tabs.sendMessage(tab.id, { type: "openChatGPTBatchPicker" });
        opened = Boolean(resp?.ok);
      } catch {
        // Tab may have been open before extension reload; inject content script on demand.
        try {
          await chrome.scripting.insertCSS({ target: { tabId: tab.id }, files: ["content/chatgpt-clipper.css"] }).catch(() => {});
          await chrome.scripting.executeScript({ target: { tabId: tab.id }, files: ["content/chatgpt-clipper.js"] });
          const resp = await chrome.tabs.sendMessage(tab.id, { type: "openChatGPTBatchPicker" });
          opened = Boolean(resp?.ok);
        } catch {}
      }
      if (opened) {
        window.close();
        return;
      }
      setMsg("未能唤起 ChatGPT 批量面板，请刷新 ChatGPT 页面后重试", "err");
      return;
    }

    let extracted = { title: tab.title || "", rawText: "", imageUrl: "", sourceUrl: tab.url || "" };
    try {
      const results = await chrome.scripting.executeScript({
        target: { tabId: tab.id },
        func: () => {
          const sel = window.getSelection()?.toString()?.trim() || "";
          const ogImg = document.querySelector('meta[property="og:image"]')?.content || "";
          const ogTitle = document.querySelector('meta[property="og:title"]')?.content || "";
          // Readability-style main content cleanup (strips nav/aside/comments/ads) (#509).
          const mainRoot =
            document.querySelector("#js_content") ||
            document.querySelector(".Post-RichTextContainer .RichText") ||
            document.querySelector(".AnswerItem .RichText") ||
            document.querySelector("article") ||
            document.querySelector("main") ||
            document.querySelector('[role="main"]') ||
            document.querySelector(".markdown-body, .article-content, .post-content") ||
            document.body;
          let cleanBody = sel;
          if (!cleanBody && mainRoot) {
            const clone = mainRoot.cloneNode(true);
            clone.querySelectorAll("script,style,noscript,nav,aside,header,footer,iframe,form,.comment,.comments,.Comments-container,.sidebar,.recommend,.Recommendations-Main,.advertisement,.ad").forEach((n) => n.remove());
            const lines = (clone.innerText || "")
              .replace(/\u00a0/g, " ")
              .split(/\r?\n/)
              .map((l) => l.replace(/[ \t]+/g, " ").trim())
              .filter(Boolean);
            const dedup = [];
            for (const l of lines) {
              if (dedup[dedup.length - 1] !== l) dedup.push(l);
            }
            cleanBody = dedup.join("\n\n").slice(0, 12000);
          }
          const metaDesc = document.querySelector('meta[name="description"]')?.content || "";
          const firstLargeImg = Array.from((mainRoot || document).querySelectorAll("img"))
            .map((im) => ({
              src: im.getAttribute("data-src") || im.getAttribute("data-original") || im.currentSrc || im.src || "",
              w: im.naturalWidth || im.clientWidth || 0,
              h: im.naturalHeight || im.clientHeight || 0,
            }))
            .find((im) => im.w >= 200 && im.h >= 160 && /^https?:/i.test(im.src))?.src || "";
          return {
            title: (ogTitle || document.title || "").trim(),
            rawText: cleanBody || metaDesc,
            imageUrl: firstLargeImg || ogImg,
            sourceUrl: location.href,
          };
        },
      });
      if (results?.[0]?.result) extracted = results[0].result;
    } catch {}

    const res = await chrome.runtime.sendMessage({
      type: "clip",
      payload: {
        ...extracted,
        prompt: extracted.rawText,
        sourceChannel: /x\.com|twitter\.com/i.test(extracted.sourceUrl) ? "x" : "chrome",
      },
      showToast: true,
    });
    if (res?.ok) {
      setMsg(res.channel === "cloud" ? "☁ 已存入云端暂存箱" : "✓ 已收进本机手绘风灵感库！", "ok");
      await init();
    } else {
      setMsg(`采集失败：${res?.error || "请先配对本机客户端"}`, "err");
    }
  } catch (err) {
    setMsg(`采集失败：${err?.message || err}`, "err");
  } finally {
    btnClipNow.disabled = false;
  }
});

void init();
