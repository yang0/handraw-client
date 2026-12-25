// 微信公众号贴图（小绿书 / createType=8）编辑器填充与存草稿脚本 (#927)
// 绝不点击发表/群发按钮（#js_send / .mass_send），仅自动上传图片、填充标题与正文并点击「保存为草稿」（#js_submit button）。

(function () {
  if (window.__handrawWxNewspicComposerLoaded) return;
  window.__handrawWxNewspicComposerLoaded = true;

  const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

  const SEL_EMPTY_UPLOAD_INPUT =
    '#js_content_top .image-selector .image-selector__add .js_upload_btn_container input[type="file"]';
  const SEL_BOTTOM_UPLOAD_INPUT =
    '#js_content_top .image-selector .image-selector__bottom-add .js_upload_btn_container input[type="file"]';
  const SEL_TITLE_EDITOR = "#js_title_main .title-editor-overlay .ProseMirror";
  const SEL_BODY_EDITOR = "#guide_words_main .share-text__input.js_pmEditorArea .ProseMirror";
  const SEL_SUBMIT_DRAFT_BTN = "#js_submit button";

  let saveObserver = null;
  let observedSuccessToast = "";
  let observedErrorToast = "";

  function isVisible(el) {
    if (!el) return false;
    const rect = el.getBoundingClientRect();
    const style = window.getComputedStyle(el);
    return (
      rect.width > 0 &&
      rect.height > 0 &&
      style.visibility !== "hidden" &&
      style.display !== "none" &&
      style.opacity !== "0"
    );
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

  async function waitForSelector(fn, timeoutMs = 20000, intervalMs = 250) {
    const deadline = Date.now() + timeoutMs;
    while (Date.now() < deadline) {
      const found = fn();
      if (found) return found;
      await sleep(intervalMs);
    }
    return null;
  }

  // CRITICAL: NEVER use unscoped input[type="file"] (hits hidden #js_editor_insertimage).
  function findScopedImageFileInput() {
    const emptyWrap = document.querySelector("#js_content_top .image-selector .image-selector__add");
    const emptyInput = document.querySelector(SEL_EMPTY_UPLOAD_INPUT);
    if (emptyInput && (!emptyWrap || isVisible(emptyWrap))) {
      return emptyInput;
    }
    const bottomInput = document.querySelector(SEL_BOTTOM_UPLOAD_INPUT);
    if (bottomInput) return bottomInput;
    return emptyInput || null;
  }

  function countUploadedPreviews() {
    const root = document.querySelector("#js_content_top .image-selector");
    if (!root) return 0;
    const listItems = Array.from(root.querySelectorAll(".image-selector__bottom-list-item")).filter(
      (el) =>
        !el.classList.contains("image-selector__bottom-add") &&
        !el.querySelector(".image-selector__bottom-add")
    );
    const previewImgs = Array.from(root.querySelectorAll(".image-selector__preview img")).filter((img) =>
      Boolean(img.getAttribute("src"))
    );
    return Math.max(listItems.length, previewImgs.length);
  }

  function isUploadOrCropBusy() {
    const root = document.querySelector("#js_content_top .image-selector");
    if (root) {
      const itemLoadings = Array.from(
        root.querySelectorAll(".image-selector__bottom-list-item .weui-desktop-loading")
      );
      if (itemLoadings.some((el) => isVisible(el))) return true;
    }
    const coverLoadings = Array.from(document.querySelectorAll(".js_cover_loading"));
    for (const el of coverLoadings) {
      const style = window.getComputedStyle(el);
      if (style.visibility !== "hidden" && style.display !== "none") {
        return true;
      }
    }
    return false;
  }

  function selectAllInElement(el) {
    el.focus();
    const sel = window.getSelection();
    if (sel) {
      const range = document.createRange();
      range.selectNodeContents(el);
      sel.removeAllRanges();
      sel.addRange(range);
    }
    try {
      document.execCommand("selectAll", false);
    } catch {}
  }

  function normalizeTextForCompare(s) {
    return String(s || "")
      .replace(/\u200b/g, "")
      .replace(/\r\n?/g, "\n")
      .trim();
  }

  function fillProseMirrorTitle(editor, title) {
    const safeTitle = Array.from(String(title || "").replace(/[\r\n\t]+/g, " ").trim())
      .slice(0, 20)
      .join("");
    selectAllInElement(editor);
    let ok = false;
    try {
      if (safeTitle) {
        ok = document.execCommand("insertText", false, safeTitle);
      } else {
        ok = document.execCommand("delete", false);
      }
    } catch {
      ok = false;
    }

    if (!ok || normalizeTextForCompare(editor.textContent) !== safeTitle) {
      editor.focus();
      editor.innerHTML = "";
      const p = document.createElement("p");
      if (safeTitle) p.textContent = safeTitle;
      else p.appendChild(document.createElement("br"));
      editor.appendChild(p);
      editor.dispatchEvent(
        new InputEvent("input", {
          bubbles: true,
          inputType: "insertText",
          data: safeTitle,
        })
      );
      editor.dispatchEvent(new Event("change", { bubbles: true }));
    }
    return safeTitle;
  }

  async function fillProseMirrorBody(editor, text) {
    const raw = String(text || "").replace(/\r\n?/g, "\n");
    const trimmed = raw.trim();
    const normalized = trimmed
      ? /#[^\s#]+$/.test(trimmed) || /[ \t]+$/.test(raw)
        ? `${trimmed} `
        : trimmed
      : "";

    selectAllInElement(editor);
    try {
      document.execCommand("delete", false);
    } catch {}
    if (normalizeTextForCompare(editor.textContent).length > 0) {
      editor.textContent = "";
      editor.dispatchEvent(new InputEvent("input", { bubbles: true, inputType: "deleteContentBackward" }));
    }

    if (!normalized) return;

    // Live WeChat newspic ProseMirror body schema uses hardbreak (<br>) without a paragraph node.
    // A synthetic text/plain paste preserves <br> line breaks and triggers native #话题 wx_topic_link parsing (#927).
    try {
      editor.focus();
      const dt = new DataTransfer();
      dt.setData("text/plain", normalized);
      const pasteEvent = new ClipboardEvent("paste", {
        clipboardData: dt,
        bubbles: true,
        cancelable: true,
      });
      editor.dispatchEvent(pasteEvent);
    } catch {}

    await sleep(180);
    if (normalizeTextForCompare(editor.textContent).length > 0) {
      return;
    }

    // Fallback if synthetic ClipboardEvent paste was ignored: insert line-by-line with <br> hardbreaks.
    const lines = normalized.split("\n");
    let execOk = true;
    try {
      editor.focus();
      for (let i = 0; i < lines.length; i++) {
        if (i > 0) {
          const brOk =
            document.execCommand("insertLineBreak", false) ||
            document.execCommand("insertText", false, "\n");
          if (!brOk) {
            execOk = false;
            break;
          }
        }
        if (lines[i]) {
          const insOk = document.execCommand("insertText", false, lines[i]);
          if (!insOk) {
            execOk = false;
            break;
          }
        }
      }
    } catch {
      execOk = false;
    }

    if (!execOk || normalizeTextForCompare(editor.textContent).length === 0) {
      editor.focus();
      editor.innerHTML = "";
      for (let i = 0; i < lines.length; i++) {
        if (i > 0) editor.appendChild(document.createElement("br"));
        if (lines[i]) editor.appendChild(document.createTextNode(lines[i]));
      }
      editor.dispatchEvent(new InputEvent("input", { bubbles: true, inputType: "insertText" }));
      editor.dispatchEvent(new Event("change", { bubbles: true }));
    }
  }

  function extractUrlAppMsgId() {
    const m = String(location.href || "").match(/[?&]appmsgid=(\d+)/i);
    return m && m[1] && m[1] !== "0" ? m[1] : "";
  }

  function scanToastsInDom() {
    const candidates = document.querySelectorAll(
      ".weui-desktop-tips, .weui-desktop-toast, .js_tips, .tips_box, [role='status'], [role='alert']"
    );
    let success = "";
    let error = "";
    for (const el of candidates) {
      if (!isVisible(el)) continue;
      const txt = String(el.textContent || "").replace(/\s+/g, " ").trim();
      if (!txt) continue;
      if (/保存成功|已保存/.test(txt)) {
        success = txt;
      } else if (
        el.classList.contains("weui-desktop-tips_warn") ||
        el.classList.contains("error") ||
        /保存失败|请添加图片|不能为空|系统繁忙|系统错误|登录已过期|登录超时/.test(txt)
      ) {
        error = txt;
      }
    }
    if (success && !observedSuccessToast) observedSuccessToast = success;
    if (error && !observedErrorToast) observedErrorToast = error;
    return { success: observedSuccessToast, error: observedErrorToast };
  }

  function startSaveToastObserver() {
    observedSuccessToast = "";
    observedErrorToast = "";
    if (saveObserver) {
      try {
        saveObserver.disconnect();
      } catch {}
      saveObserver = null;
    }
    saveObserver = new MutationObserver(() => {
      scanToastsInDom();
    });
    if (document.body) {
      saveObserver.observe(document.body, {
        childList: true,
        subtree: true,
        characterData: true,
        attributes: true,
        attributeFilter: ["class", "style"],
      });
    }
  }

  function stopSaveToastObserver() {
    if (saveObserver) {
      try {
        saveObserver.disconnect();
      } catch {}
      saveObserver = null;
    }
  }

  // Strictly locate the DRAFT-ONLY save button (#js_submit button).
  // NEVER click #js_send, .mass_send, or any publish/群发 button!
  function findSaveDraftButton() {
    const btn = document.querySelector(SEL_SUBMIT_DRAFT_BTN);
    if (!btn || !isVisible(btn)) return null;
    if (btn.closest("#js_send, .mass_send")) return null;
    const text = String(btn.textContent || "").replace(/\s+/g, "").trim();
    if (/群发|发表|发布/.test(text) && !/草稿/.test(text)) return null;
    if (!text.includes("保存为草稿") && !text.includes("保存草稿")) return null;
    return btn;
  }

  async function fillNewspic(payload) {
    if (/login/i.test(location.href) || !/\/cgi-bin\/appmsg/i.test(location.href)) {
      throw new Error("微信公众号未登录或未进入贴图编辑页，请扫码登录后重试");
    }

    const files = (Array.isArray(payload.files) ? payload.files : []).slice(0, 20);
    if (files.length === 0) {
      throw new Error("公众号贴图（小绿书）至少需要 1 张图片");
    }

    // 1. Find scoped image file input and inject via DataTransfer.
    const fileInput = await waitForSelector(findScopedImageFileInput, 20000, 250);
    if (!fileInput) {
      throw new Error("未找到微信公众号贴图上传控件，请确认页面已加载贴图（小绿书）编辑器");
    }

    const dt = new DataTransfer();
    for (const f of files) {
      dt.items.add(dataUrlToFile(f.dataUrl, f.filename, f.mime));
    }
    fileInput.files = dt.files;
    fileInput.dispatchEvent(new Event("change", { bubbles: true }));
    fileInput.dispatchEvent(new Event("input", { bubbles: true }));

    // 2. Wait for all image uploads + cover auto-crop (crop_multi) to complete (up to 90s).
    const expectedCount = files.length;
    const uploadDeadline = Date.now() + 90000;
    let uploadedCount = 0;
    let settledOnce = false;
    while (Date.now() < uploadDeadline) {
      uploadedCount = countUploadedPreviews();
      const busy = isUploadOrCropBusy();
      if (uploadedCount >= expectedCount && !busy) {
        if (settledOnce) break;
        settledOnce = true;
        await sleep(600);
        continue;
      }
      settledOnce = false;
      await sleep(400);
    }

    uploadedCount = countUploadedPreviews();
    if (uploadedCount < expectedCount) {
      throw new Error(
        `微信公众号贴图上传超时（已上传 ${uploadedCount}/${expectedCount} 张），请检查图片格式或网络状态`
      );
    }
    if (isUploadOrCropBusy()) {
      throw new Error("微信公众号贴图封面自动裁剪超时（90s），请在打开的标签页手动核对后保存草稿");
    }

    // 3. Fill visible ProseMirror title editor (optional, max 20 chars).
    const title = String(payload.title || "");
    const titleEditor = await waitForSelector(() => {
      const el = document.querySelector(SEL_TITLE_EDITOR);
      return el && isVisible(el) ? el : null;
    }, 10000, 250);
    if (titleEditor) {
      fillProseMirrorTitle(titleEditor, title);
      await sleep(250);
    } else if (title.trim()) {
      throw new Error("未找到微信公众号贴图标题输入框（ProseMirror）");
    }

    // 4. Fill ProseMirror body/description editor (max 1000 chars, up to 10 #话题).
    const content = String(payload.content || "");
    const bodyEditor = await waitForSelector(() => {
      const el = document.querySelector(SEL_BODY_EDITOR);
      return el && isVisible(el) ? el : null;
    }, 10000, 250);
    if (!bodyEditor) {
      throw new Error("未找到微信公众号贴图正文输入框（ProseMirror）");
    }
    await fillProseMirrorBody(bodyEditor, content);
    await sleep(400);

    return { ok: true, uploadedCount };
  }

  async function clickSaveDraft() {
    const saveBtn = await waitForSelector(findSaveDraftButton, 10000, 250);
    if (!saveBtn) {
      throw new Error("未找到微信公众号「保存为草稿」按钮（#js_submit button）");
    }
    if (saveBtn.disabled || saveBtn.getAttribute("aria-disabled") === "true") {
      throw new Error("微信公众号「保存为草稿」按钮当前不可点击，请检查图片或正文状态");
    }
    startSaveToastObserver();
    saveBtn.click();
    return { ok: true, clicked: true };
  }

  chrome.runtime.onMessage.addListener((msg, _sender, sendResponse) => {
    if (msg?.type === "WX_NEWSPIC_FILL") {
      fillNewspic(msg.payload || {})
        .then((res) => sendResponse(res))
        .catch((err) => sendResponse({ ok: false, error: err?.message || String(err) }));
      return true;
    }
    if (msg?.type === "WX_NEWSPIC_CLICK_SAVE") {
      clickSaveDraft()
        .then((res) => sendResponse(res))
        .catch((err) => sendResponse({ ok: false, error: err?.message || String(err) }));
      return true;
    }
    if (msg?.type === "WX_NEWSPIC_POLL_SAVE") {
      const { success, error } = scanToastsInDom();
      sendResponse({
        ok: true,
        toastText: success || "",
        errorToast: error || "",
        appMsgId: extractUrlAppMsgId(),
      });
      return false;
    }
    if (msg?.type === "WX_NEWSPIC_STOP_OBSERVER") {
      stopSaveToastObserver();
      sendResponse({ ok: true });
      return false;
    }
  });
})();
