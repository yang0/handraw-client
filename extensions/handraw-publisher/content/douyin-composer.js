// 抖音创作者中心（creator.douyin.com）图文填充脚本 (#963)
// 绝不点击「发布」主按钮，绝不触碰任何 nocaptcha / captcha iframe。
// 完成上传与填文后保留 /post/image 编辑页打开，供用户在页面核对话题与封面后手动处理。

(function () {
  if (window.__handrawDouyinComposerLoaded) return;
  window.__handrawDouyinComposerLoaded = true;

  const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

  function isLoginUrl(url) {
    return /\/login(?:$|[/?#])|passport\.|\/signin(?:$|[/?#])/i.test(String(url || ""));
  }

  function isOnImageEditorPath() {
    const p = location.pathname || "";
    return p.includes("/post/image") || p.includes("/publish-media/image-text");
  }

  function isVisible(el) {
    if (!el) return false;
    const rect = el.getBoundingClientRect();
    const style = window.getComputedStyle(el);
    return rect.width > 0 && rect.height > 0 && style.visibility !== "hidden" && style.display !== "none";
  }

  function dataUrlToFile(dataUrl, filename, mime) {
    const parts = String(dataUrl).split(",");
    const header = parts[0] || "";
    const b64 = parts[1] || "";
    const detectedMime = (header.match(/data:([^;]+);/) || [])[1] || mime || "image/png";
    const bin = atob(b64);
    const arr = new Uint8Array(bin.length);
    for (let i = 0; i < bin.length; i++) arr[i] = bin.charCodeAt(i);
    return new File([arr], filename || "image.png", { type: detectedMime });
  }

  async function waitForCondition(fn, timeoutMs = 25000, intervalMs = 300) {
    const deadline = Date.now() + timeoutMs;
    while (Date.now() < deadline) {
      const val = fn();
      if (val) return val;
      await sleep(intervalMs);
    }
    return null;
  }

  async function ensureImageTabSelected() {
    const tabs = Array.from(document.querySelectorAll('[class*="tab-item-"], [role="tab"]'));
    const imgTab = tabs.find((el) => {
      if (!isVisible(el)) return false;
      const txt = (el.textContent || "").replace(/\s+/g, "").trim();
      return txt === "发布图文";
    });
    if (!imgTab) return;
    const cls = String(imgTab.className || "");
    const alreadyActive = /active-/i.test(cls) || imgTab.getAttribute("aria-selected") === "true";
    if (!alreadyActive) {
      imgTab.click();
      await sleep(500);
    }
  }

  function findImageFileInput() {
    // Strictly select the multi-image input; never fall back to the video input.
    const exact = document.querySelector('input[type="file"][multiple][accept*="image/"]');
    if (exact) return exact;
    const inputs = Array.from(document.querySelectorAll('input[type="file"]'));
    return inputs.find((el) => {
      const accept = String(el.accept || "").toLowerCase();
      return el.multiple === true && accept.includes("image") && !accept.includes("video");
    }) || null;
  }

  function findTitleInput() {
    const primary = Array.from(document.querySelectorAll('input[placeholder*="添加作品标题"]'));
    const hit = primary.find((el) => isVisible(el));
    if (hit) return hit;
    const fallback = Array.from(document.querySelectorAll('input[placeholder*="作品标题"]'));
    return fallback.find((el) => isVisible(el)) || null;
  }

  function findBodyEditor() {
    const slate = Array.from(document.querySelectorAll('[data-slate-editor="true"]'));
    const slateHit = slate.find((el) => isVisible(el));
    if (slateHit) return slateHit;
    const fallback = Array.from(
      document.querySelectorAll('[data-zone-container] [contenteditable="true"], .editor-kit-container [contenteditable="true"], [contenteditable="true"]')
    );
    return fallback.find((el) => isVisible(el)) || null;
  }

  function setNativeInputValue(input, value) {
    input.focus();
    const proto = Object.getOwnPropertyDescriptor(window.HTMLInputElement.prototype, "value");
    if (proto && proto.set) {
      proto.set.call(input, value);
    } else {
      input.value = value;
    }
    input.dispatchEvent(new Event("input", { bubbles: true }));
    input.dispatchEvent(new Event("change", { bubbles: true }));
    input.dispatchEvent(new Event("blur", { bubbles: false }));
  }

  async function fillSlateEditor(editor, text) {
    const content = String(text || "");
    if (!content) return;

    editor.focus();
    await sleep(150);

    try {
      const sel = window.getSelection();
      if (sel) {
        const range = document.createRange();
        range.selectNodeContents(editor);
        range.collapse(false);
        sel.removeAllRanges();
        sel.addRange(range);
      }
    } catch {}

    // Prefer execCommand("insertText") so Slate internal model stays in sync.
    try {
      document.execCommand("insertText", false, content);
    } catch {}
    await sleep(250);

    // Fallback to synthetic paste event if execCommand produced no text.
    if ((editor.textContent || "").trim().length === 0) {
      try {
        editor.focus();
        const dt = new DataTransfer();
        dt.setData("text/plain", content);
        const pasteEv = new ClipboardEvent("paste", {
          bubbles: true,
          cancelable: true,
          clipboardData: dt,
        });
        editor.dispatchEvent(pasteEv);
      } catch {}
      await sleep(300);
    }
  }

  async function fillDouyinComposer(payload) {
    if (isLoginUrl(location.href)) {
      return {
        ok: false,
        loginRequired: true,
        error: "抖音创作者中心未登录，请前往 https://creator.douyin.com/ 登录后重试",
      };
    }

    const files = Array.isArray(payload.files) ? payload.files : [];
    if (files.length === 0) {
      throw new Error("未收到可上传的抖音图文图片");
    }

    // Stage 1: ensure 「发布图文」 tab and inject images into multi-image file input.
    if (!isOnImageEditorPath()) {
      await ensureImageTabSelected();
      const fileInput = await waitForCondition(findImageFileInput, 15000, 300);
      if (!fileInput) {
        if (isLoginUrl(location.href)) {
          return {
            ok: false,
            loginRequired: true,
            error: "抖音创作者中心未登录，请前往 https://creator.douyin.com/ 登录后重试",
          };
        }
        throw new Error("未找到抖音图文多图上传控件，请确认页面已加载「发布图文」");
      }

      const dt = new DataTransfer();
      for (const f of files) {
        dt.items.add(dataUrlToFile(f.dataUrl, f.filename, f.mime));
      }
      fileInput.files = dt.files;
      fileInput.dispatchEvent(new Event("change", { bubbles: true }));
      fileInput.dispatchEvent(new Event("input", { bubbles: true }));
    }

    // Stage 2: wait for navigation to /post/image or editor mount (~25s).
    const stage2 = await waitForCondition(() => {
      if (isLoginUrl(location.href)) return { loginRequired: true };
      const titleInput = findTitleInput();
      const bodyEditor = findBodyEditor();
      if (titleInput && bodyEditor) return { titleInput, bodyEditor };
      if (isOnImageEditorPath()) return { navigated: true };
      return null;
    }, 25000, 300);

    if (!stage2) {
      throw new Error("上传图片后未跳转到抖音图文编辑页（/post/image），请检查页面提示");
    }
    if (stage2.loginRequired) {
      return {
        ok: false,
        loginRequired: true,
        error: "抖音创作者中心未登录，请前往 https://creator.douyin.com/ 登录后重试",
      };
    }

    let titleInput = stage2.titleInput || null;
    let bodyEditor = stage2.bodyEditor || null;
    if (!titleInput || !bodyEditor) {
      const mounted = await waitForCondition(() => {
        const t = findTitleInput();
        const b = findBodyEditor();
        return t && b ? { t, b } : null;
      }, 15000, 300);
      if (!mounted) {
        throw new Error("已进入抖音图文编辑页，但未检测到标题或正文输入框");
      }
      titleInput = mounted.t;
      bodyEditor = mounted.b;
    }

    await sleep(600);

    // Stage 3: fill Semi-UI title input (<=20 chars enforced by adapter).
    if (payload.title) {
      setNativeInputValue(titleInput, payload.title);
      await sleep(200);
    }

    // Stage 4: fill Slate body & hashtags via insertText / paste (never innerHTML).
    if (payload.content) {
      await fillSlateEditor(bodyEditor, payload.content);
    }

    // Allow Douyin's own publish_cache:{uid}:image persistence to settle.
    // NEVER click 「发布」 and NEVER touch any nocaptcha/captcha iframe.
    await sleep(600);

    return {
      ok: true,
      savedToDraft: false,
      url: location.href,
    };
  }

  chrome.runtime.onMessage.addListener((msg, _sender, sendResponse) => {
    if (msg?.type === "DOUYIN_FILL_AND_SAVE_DRAFT") {
      fillDouyinComposer(msg.payload || {})
        .then((res) => sendResponse(res))
        .catch((err) => sendResponse({ ok: false, error: err?.message || String(err) }));
      return true;
    }
  });
})();
