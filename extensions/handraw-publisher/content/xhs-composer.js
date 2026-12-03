// 小红书创作中心（creator.xiaohongshu.com）图文填充与存草稿脚本 (#279)
// 绝不点击公开发布按钮，仅自动上传图片、填充标题与正文并点击「暂存离开」存入草稿箱。

(function () {
  if (window.__handrawXhsComposerLoaded) return;
  window.__handrawXhsComposerLoaded = true;

  const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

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

  async function waitForSelector(fn, timeoutMs = 20000, intervalMs = 300) {
    const deadline = Date.now() + timeoutMs;
    while (Date.now() < deadline) {
      const found = fn();
      if (found) return found;
      await sleep(intervalMs);
    }
    return null;
  }

  function setNativeInputValue(input, value) {
    const proto = Object.getOwnPropertyDescriptor(window.HTMLInputElement.prototype, "value");
    if (proto && proto.set) {
      proto.set.call(input, value);
    } else {
      input.value = value;
    }
    input.dispatchEvent(new Event("input", { bubbles: true }));
    input.dispatchEvent(new Event("change", { bubbles: true }));
  }

  function setContentEditableText(editor, text) {
    editor.focus();
    const lines = String(text || "").split("\n");
    editor.innerHTML = "";
    for (const ln of lines) {
      const p = document.createElement("p");
      if (ln) p.textContent = ln;
      else p.appendChild(document.createElement("br"));
      editor.appendChild(p);
    }
    editor.dispatchEvent(new InputEvent("input", { bubbles: true, inputType: "insertText" }));
    editor.dispatchEvent(new Event("change", { bubbles: true }));
  }

  async function ensureImageTabSelected() {
    // If creator page defaulted to video tab, click 「上传图文」 tab.
    const tabs = Array.from(document.querySelectorAll(".creator-tab, [role='tab'], .tab-item, span, div"));
    const imgTab = tabs.find((el) => isVisible(el) && el.textContent.trim() === "上传图文");
    if (imgTab) {
      imgTab.click();
      await sleep(500);
    }
  }

  async function fillAndSaveDraft(payload) {
    if (/login/i.test(location.href)) {
      throw new Error("小红书创作中心未登录，请扫码登录后重试");
    }

    await ensureImageTabSelected();

    // 1. Find image file input & inject DataTransfer FileList.
    const fileInput = await waitForSelector(() => {
      const inputs = Array.from(document.querySelectorAll('input[type="file"]'));
      return inputs.find((i) => /image|png|jpg|jpeg|webp/i.test(i.accept || "")) || inputs[0] || null;
    }, 15000);
    if (!fileInput) {
      throw new Error("未找到小红书图片上传控件，请确认页面已加载「上传图文」");
    }

    const dt = new DataTransfer();
    for (const f of payload.files || []) {
      dt.items.add(dataUrlToFile(f.dataUrl, f.filename, f.mime));
    }
    fileInput.files = dt.files;
    fileInput.dispatchEvent(new Event("change", { bubbles: true }));
    fileInput.dispatchEvent(new Event("input", { bubbles: true }));

    // 2. Wait for uploaded preview images & title input to appear.
    const expectedCount = (payload.files || []).length;
    const titleInput = await waitForSelector(() => {
      const cands = Array.from(document.querySelectorAll('input[placeholder*="标题"], input[placeholder*="填写标题"], .titleInput input, input[type="text"]'));
      return cands.find((el) => isVisible(el)) || null;
    }, 30000);
    if (!titleInput) {
      throw new Error("图片上传后未出现标题输入框，请检查当前小红书页面状态");
    }

    // Wait until uploaded thumbnails reach expectedCount (up to 60s for multi-image sets).
    const uploadDeadline = Date.now() + 60000;
    while (Date.now() < uploadDeadline) {
      const thumbs = document.querySelectorAll("img.preivew-image, img.preview-image, .img-container img, .upload-item img");
      if (thumbs.length >= expectedCount) break;
      await sleep(500);
    }
    await sleep(600);

    // 3. Fill title & contenteditable body.
    titleInput.focus();
    setNativeInputValue(titleInput, payload.title || "");
    await sleep(200);

    const editor = await waitForSelector(() => {
      const cands = Array.from(document.querySelectorAll('#post-textarea, .ql-editor, .tiptap.ProseMirror, div[contenteditable="true"]'));
      return cands.find((el) => isVisible(el)) || null;
    }, 10000);
    if (!editor) {
      throw new Error("未找到小红书正文输入框");
    }
    setContentEditableText(editor, payload.content || "");
    await sleep(800);

    // 4. Save to Draft Box via 「暂存离开」 (NEVER click 「发布」).
    let savedToDraft = false;
    if (payload.saveDraft !== false) {
      const buttons = Array.from(document.querySelectorAll("button, [role='button'], .d-button"));
      const draftBtn = buttons.find((btn) => {
        if (!isVisible(btn)) return false;
        const txt = btn.textContent.replace(/\s+/g, "").trim();
        return txt === "暂存离开" || txt === "存草稿" || txt === "保存草稿";
      });
      if (draftBtn) {
        draftBtn.click();
        await sleep(1500);
        // Handle optional confirmation dialog ("确定" / "确认暂存")
        const confirmBtns = Array.from(document.querySelectorAll("button, .d-button"));
        const okBtn = confirmBtns.find((b) => {
          if (!isVisible(b)) return false;
          const t = b.textContent.replace(/\s+/g, "").trim();
          return t === "确认" || t === "确定" || t === "暂存";
        });
        if (okBtn) {
          okBtn.click();
          await sleep(1200);
        }
        savedToDraft = true;
      }
    }

    return { ok: true, savedToDraft };
  }

  chrome.runtime.onMessage.addListener((msg, _sender, sendResponse) => {
    if (msg?.type === "XHS_FILL_AND_SAVE_DRAFT") {
      fillAndSaveDraft(msg.payload || {})
        .then((res) => sendResponse(res))
        .catch((err) => sendResponse({ ok: false, error: err?.message || String(err) }));
      return true;
    }
  });
})();
