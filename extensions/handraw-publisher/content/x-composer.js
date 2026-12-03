// X (Twitter) 推文编辑框注入与存草稿脚本 (#279)
// 绝不点击公开发布按钮（tweetButton），仅填充图文并保存至 X 草稿箱。

(function () {
  if (window.__handrawXComposerLoaded) return;
  window.__handrawXComposerLoaded = true;

  const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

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

  async function waitFor(fn, timeoutMs = 20000, stepMs = 300) {
    const deadline = Date.now() + timeoutMs;
    while (Date.now() < deadline) {
      const hit = fn();
      if (hit) return hit;
      await sleep(stepMs);
    }
    return null;
  }

  async function fillAndSavePostDraft(payload) {
    const editor = await waitFor(() => document.querySelector('[data-testid="tweetTextarea_0"]'), 20000);
    if (!editor) {
      throw new Error("未找到 X 发帖输入框，请确认当前账号已登录");
    }

    // 1. Insert text via Clipboard/execCommand so Draft.js internal state stays synced.
    editor.focus();
    await sleep(150);
    const text = String(payload.text || "");
    if (text) {
      const ok = document.execCommand("insertText", false, text);
      if (!ok) {
        const dt = new DataTransfer();
        dt.setData("text/plain", text);
        editor.dispatchEvent(new ClipboardEvent("paste", { clipboardData: dt, bubbles: true, cancelable: true }));
      }
      await sleep(300);
    }

    // 2. Upload up to 4 images via DataTransfer onto X's dedicated fileInput.
    const files = (payload.files || []).slice(0, 4);
    if (files.length > 0) {
      const fileInput = await waitFor(() => document.querySelector('[data-testid="fileInput"]'), 10000);
      if (!fileInput) {
        throw new Error("未找到 X 图片上传输入框");
      }
      const dt = new DataTransfer();
      for (const f of files) {
        dt.items.add(dataUrlToFile(f.dataUrl, f.filename, f.mime));
      }
      fileInput.files = dt.files;
      fileInput.dispatchEvent(new Event("change", { bubbles: true }));

      // Wait for X attachment previews to appear.
      const deadline = Date.now() + 30000;
      while (Date.now() < deadline) {
        const attached = document.querySelectorAll('[data-testid="attachments"] img, [data-testid="tweetPhoto"]').length;
        if (attached >= files.length) break;
        await sleep(500);
      }
      await sleep(800);
    }

    // 3. Save to Drafts: click compose close button -> click confirmation "Save" (confirmationSheetConfirm).
    // NEVER click [data-testid="tweetButton"]!
    let savedToDraft = false;
    if (payload.saveDraft !== false) {
      const closeBtn = document.querySelector('[data-testid="app-bar-close"]');
      if (closeBtn) {
        closeBtn.click();
        const saveConfirm = await waitFor(
          () => document.querySelector('[data-testid="confirmationSheetConfirm"]'),
          5000,
          200
        );
        if (saveConfirm) {
          saveConfirm.click();
          await sleep(1000);
          savedToDraft = true;
        }
      }
    }

    return { ok: true, savedToDraft };
  }

  chrome.runtime.onMessage.addListener((msg, _sender, sendResponse) => {
    if (msg?.type === "X_POST_FILL_AND_SAVE_DRAFT") {
      fillAndSavePostDraft(msg.payload || {})
        .then((res) => sendResponse(res))
        .catch((err) => sendResponse({ ok: false, error: err?.message || String(err) }));
      return true;
    }
  });
})();
