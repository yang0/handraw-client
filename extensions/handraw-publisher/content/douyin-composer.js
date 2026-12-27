// 抖音创作者中心（creator.douyin.com）图文填充脚本 (#963)
// 绝不点击「发布」主按钮，绝不触碰任何 nocaptcha / captcha iframe。
// 完成上传与填文后保留 /post/image 编辑页打开，供用户在页面核对话题与封面后手动处理。

(function () {
  if (window.__handrawDouyinComposerLoaded) return;
  window.__handrawDouyinComposerLoaded = true;

  const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
  const DOUYIN_MAX_IMAGES = 35;
  const DOUYIN_MAX_FILE_BYTES = 50 * 1024 * 1024;
  const SESSION_STALE_MS = 3 * 60 * 1000;
  const LOGIN_ERROR_MSG = "抖音创作者中心未登录，请前往 https://creator.douyin.com/ 登录后重试";

  let activeSessionId = null;
  let inFlight = false;
  let lastActivityAt = 0;
  let maxFilesLimit = DOUYIN_MAX_IMAGES;
  let maxFileBytesLimit = DOUYIN_MAX_FILE_BYTES;
  let stagedFiles = [];
  let pendingChunks = null; // { fileId, filename, mime, totalChunks, nextChunk, byteLength, parts }

  function clearStaging() {
    stagedFiles = [];
    pendingChunks = null;
  }

  function releaseSession() {
    clearStaging();
    activeSessionId = null;
    inFlight = false;
    lastActivityAt = 0;
    maxFilesLimit = DOUYIN_MAX_IMAGES;
    maxFileBytesLimit = DOUYIN_MAX_FILE_BYTES;
  }

  function isExplicitLoginUrl(url) {
    return /\/login(?:$|[/?#])|passport\.|\/signin(?:$|[/?#])/i.test(String(url || ""));
  }

  function isRootCreatorUrl(url) {
    try {
      const u = new URL(String(url || ""));
      return u.hostname === "creator.douyin.com" && (u.pathname === "" || u.pathname === "/");
    } catch {
      return false;
    }
  }

  function hasLoginPrompt() {
    const loginNodes = document.querySelectorAll(
      '[class*="login-container"], [class*="login-panel"], [class*="qrcode"], [class*="scan-login"]'
    );
    for (const el of loginNodes) {
      if (isVisible(el)) return true;
    }
    const btns = Array.from(document.querySelectorAll("button, a, [role='button'], [role='tab'], h1, h2, h3"));
    return btns.some((el) => {
      if (!isVisible(el)) return false;
      const txt = (el.textContent || "").replace(/\s+/g, "").trim();
      return /^(?:扫码登录|验证码登录|手机号登录|密码登录|立即登录|我是创作者)$/.test(txt);
    });
  }

  function hasComposerUi() {
    return Boolean(findImageFileInput() || findTitleInput() || findBodyEditor());
  }

  function isLoginUrl(url) {
    const target = String(url || location.href || "");
    if (isExplicitLoginUrl(target)) return true;
    if (isRootCreatorUrl(target) && (hasLoginPrompt() || !hasComposerUi())) {
      return true;
    }
    return false;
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

  function base64ToBytes(b64) {
    const bin = atob(String(b64 || ""));
    const arr = new Uint8Array(bin.length);
    for (let i = 0; i < bin.length; i++) arr[i] = bin.charCodeAt(i);
    return arr;
  }

  function normalizeTextForCompare(s) {
    return String(s || "")
      .replace(/\u200b/g, "")
      .replace(/\r\n?/g, "\n")
      .trim();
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

  function isImageOnlyFileInput(el) {
    if (!el || el.type !== "file") return false;
    const accept = String(el.accept || "").toLowerCase();
    return accept.includes("image") && !accept.includes("video");
  }

  function findImageFileInput() {
    // Strictly select image inputs; never fall back to video inputs.
    const inputs = Array.from(document.querySelectorAll('input[type="file"]'));
    const multiExact = inputs.find((el) => {
      const accept = String(el.accept || "").toLowerCase();
      return el.multiple === true && accept.includes("image/") && !accept.includes("video");
    });
    if (multiExact) return multiExact;
    const multiAny = inputs.find((el) => el.multiple === true && isImageOnlyFileInput(el));
    if (multiAny) return multiAny;
    // On /post/image editor page, allow an "add more image" input that may omit multiple.
    if (isOnImageEditorPath()) {
      return inputs.find((el) => isImageOnlyFileInput(el)) || null;
    }
    return null;
  }

  function isExcludedPreviewImg(img) {
    if (!img) return true;
    if (img.closest('[class*="avatar"], [class*="logo"], [class*="icon"], [class*="banner"], [class*="qrcode"], header, nav')) {
      return true;
    }
    const src = String(img.currentSrc || img.getAttribute("src") || "").trim();
    if (!src) return true;
    const rect = img.getBoundingClientRect();
    if (rect.width > 0 && rect.height > 0 && (rect.width < 36 || rect.height < 36)) {
      return true;
    }
    return false;
  }

  function countUploadedImages() {
    const matched = new Set();
    const selectors = [
      '.semi-upload-list-item img',
      '[class*="image-item"] img',
      '[class*="image-card"] img',
      '[class*="preview-item"] img',
      '[class*="upload-item"] img',
      '[class*="pic-item"] img',
      '[class*="img-item"] img',
      '[class*="image-list"] img',
      '[class*="img-list"] img',
      '[class*="thumb"] img',
    ];
    for (const sel of selectors) {
      const imgs = document.querySelectorAll(sel);
      for (const img of imgs) {
        if (!isExcludedPreviewImg(img)) matched.add(img);
      }
    }
    return matched.size;
  }

  function isUploadBusy() {
    const spinnerSelectors = [
      '.semi-upload-list-item .semi-spin-spinning',
      '.semi-upload-list-item .semi-progress',
      '[class*="image-item"] .semi-spin-spinning',
      '[class*="image-card"] .semi-spin-spinning',
      '[class*="preview-item"] .semi-spin-spinning',
      '[class*="upload-item"] .semi-spin-spinning',
      '[class*="uploading"]',
      '[class*="upload-loading"]',
      '[class*="image-list"] [role="progressbar"]',
      '[class*="upload"] [role="progressbar"]',
    ];
    for (const sel of spinnerSelectors) {
      const nodes = document.querySelectorAll(sel);
      for (const el of nodes) {
        if (isVisible(el)) return true;
      }
    }
    const itemContainers = document.querySelectorAll(
      '.semi-upload-list-item, [class*="image-item"], [class*="image-card"], [class*="upload-item"], [class*="preview-item"]'
    );
    for (const el of itemContainers) {
      if (!isVisible(el)) continue;
      const txt = (el.textContent || "").replace(/\s+/g, "").trim();
      if (/上传中|处理中|\b\d{1,3}%/.test(txt)) return true;
    }
    return false;
  }

  function findUploadErrorToast() {
    const nodes = document.querySelectorAll(
      '.semi-toast-content, .semi-notification-notice, [role="alert"], [class*="upload-error"], [class*="error-tip"]'
    );
    for (const el of nodes) {
      if (!isVisible(el)) continue;
      const txt = (el.textContent || "").replace(/\s+/g, " ").trim();
      if (!txt) continue;
      if (/上传失败|格式不支持|暂不支持|超出大小|超过50|最多上传|图片损坏/.test(txt)) {
        return txt.slice(0, 120);
      }
    }
    return "";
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
    input.dispatchEvent(new Event("focusout", { bubbles: true }));
  }

  function selectAllAndClear(editor) {
    editor.focus();
    try {
      const sel = window.getSelection();
      if (sel) {
        const range = document.createRange();
        range.selectNodeContents(editor);
        sel.removeAllRanges();
        sel.addRange(range);
      }
      document.execCommand("selectAll", false);
      document.execCommand("delete", false);
    } catch {}
  }

  function editorContainsExpected(editor, expected) {
    const actual = normalizeTextForCompare(editor.textContent);
    const targetLines = normalizeTextForCompare(expected)
      .split("\n")
      .map((l) => l.trim())
      .filter(Boolean);
    if (targetLines.length === 0) return true;
    return actual.includes(targetLines[0]);
  }

  async function fillSlateEditor(editor, text) {
    const content = String(text || "").replace(/\r\n?/g, "\n");
    // Always clear existing content first (e.g. Douyin's restored publish_cache:{uid}:image).
    selectAllAndClear(editor);
    await sleep(120);
    if (!content.trim()) {
      editor.dispatchEvent(new Event("focusout", { bubbles: true }));
      return;
    }

    // Prefer synthetic text/plain paste so Slate preserves multi-line paragraphs natively.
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
    await sleep(250);

    // Fallback: insert line-by-line with insertLineBreak so newlines never collapse.
    if (!editorContainsExpected(editor, content)) {
      selectAllAndClear(editor);
      await sleep(100);
      const lines = content.split("\n");
      try {
        editor.focus();
        for (let i = 0; i < lines.length; i++) {
          if (i > 0) {
            const brOk = document.execCommand("insertLineBreak", false);
            if (!brOk) {
              document.execCommand("insertText", false, "\n");
            }
          }
          if (lines[i]) {
            document.execCommand("insertText", false, lines[i]);
          }
        }
      } catch {}
      await sleep(250);
    }

    editor.dispatchEvent(new Event("focusout", { bubbles: true }));
  }

  function handleUploadBegin(msg) {
    if (isLoginUrl(location.href)) {
      return {
        ok: false,
        loginRequired: true,
        error: LOGIN_ERROR_MSG,
      };
    }
    if (inFlight && Date.now() - lastActivityAt < SESSION_STALE_MS) {
      return {
        ok: false,
        busy: true,
        error: "当前抖音编辑页正在处理另一条图文任务，请稍候重试",
      };
    }
    clearStaging();
    activeSessionId = String(msg.sessionId || `dy_${Date.now()}`);
    inFlight = true;
    lastActivityAt = Date.now();
    maxFilesLimit = Math.max(1, Math.min(DOUYIN_MAX_IMAGES, Number(msg.maxFiles) || DOUYIN_MAX_IMAGES));
    maxFileBytesLimit = Math.max(1, Math.min(DOUYIN_MAX_FILE_BYTES, Number(msg.maxFileBytes) || DOUYIN_MAX_FILE_BYTES));
    return { ok: true, sessionId: activeSessionId };
  }

  function handleUploadFile(msg) {
    if (!inFlight || !activeSessionId) {
      return { ok: false, error: "抖音图文上传会话未初始化或已结束" };
    }
    if (msg.sessionId && msg.sessionId !== activeSessionId) {
      return { ok: false, error: "抖音图文上传会话不匹配，请重试" };
    }
    lastActivityAt = Date.now();

    if (stagedFiles.length >= maxFilesLimit) {
      return { ok: false, error: `抖音图文最多支持 ${maxFilesLimit} 张图片` };
    }

    const declaredSize = Number(msg.size || 0);
    if (declaredSize > maxFileBytesLimit) {
      return { ok: false, error: `图片「${msg.filename || "未命名"}」超过 50MB 上限，已拒绝上传` };
    }

    const fileId = String(msg.fileId || `${msg.filename || "image"}_${stagedFiles.length}`);
    const filename = String(msg.filename || `image_${stagedFiles.length}.png`);
    const mime = String(msg.mime || "image/png");
    const chunkIndex = Number(msg.chunkIndex || 0);
    const totalChunks = Math.max(1, Number(msg.totalChunks || 1));

    // Decode immediately to Uint8Array and release base64 string reference.
    const bytes = base64ToBytes(msg.data || "");

    if (totalChunks === 1) {
      if (bytes.byteLength > maxFileBytesLimit) {
        return { ok: false, error: `图片「${filename}」超过 50MB 上限，已拒绝上传` };
      }
      stagedFiles.push(new File([bytes], filename, { type: mime }));
      return { ok: true, stagedCount: stagedFiles.length, fileComplete: true };
    }

    if (chunkIndex === 0) {
      pendingChunks = {
        fileId,
        filename,
        mime,
        totalChunks,
        nextChunk: 0,
        byteLength: 0,
        parts: [],
      };
    }

    if (!pendingChunks || pendingChunks.fileId !== fileId || pendingChunks.nextChunk !== chunkIndex) {
      pendingChunks = null;
      return { ok: false, error: `图片「${filename}」分片顺序异常，请重试` };
    }

    pendingChunks.byteLength += bytes.byteLength;
    if (pendingChunks.byteLength > maxFileBytesLimit) {
      pendingChunks = null;
      return { ok: false, error: `图片「${filename}」超过 50MB 上限，已拒绝上传` };
    }

    pendingChunks.parts.push(bytes);
    pendingChunks.nextChunk = chunkIndex + 1;

    if (chunkIndex === totalChunks - 1 || msg.done === true) {
      const doneFile = new File(pendingChunks.parts, pendingChunks.filename, { type: pendingChunks.mime });
      pendingChunks = null;
      stagedFiles.push(doneFile);
      return { ok: true, stagedCount: stagedFiles.length, fileComplete: true };
    }

    return { ok: true, stagedCount: stagedFiles.length, fileComplete: false };
  }

  async function fillDouyinComposer(payload) {
    if (payload.sessionId && activeSessionId && payload.sessionId !== activeSessionId) {
      throw new Error("抖音图文上传会话不匹配，请重试");
    }
    if (pendingChunks) {
      throw new Error("存在未完成分片传输的图片，请重新发送");
    }

    const files = stagedFiles.slice();
    if (files.length === 0) {
      throw new Error("未收到可上传的抖音图文图片");
    }

    if (isLoginUrl(location.href)) {
      return {
        ok: false,
        loginRequired: true,
        error: LOGIN_ERROR_MSG,
      };
    }

    const expectedCount = Number(payload.expectedCount || files.length);
    const alreadyOnEditor = isOnImageEditorPath();
    const preExistingCount = alreadyOnEditor ? countUploadedImages() : 0;

    // Stage 1: inject images via DataTransfer. Never silently skip when already on /post/image.
    if (!alreadyOnEditor) {
      await ensureImageTabSelected();
    }
    const fileInput = await waitForCondition(findImageFileInput, alreadyOnEditor ? 5000 : 15000, 300);
    if (!fileInput) {
      if (isLoginUrl(location.href)) {
        return {
          ok: false,
          loginRequired: true,
          error: LOGIN_ERROR_MSG,
        };
      }
      if (alreadyOnEditor) {
        throw new Error(
          "当前已处于抖音图文编辑页（/post/image），但未找到可继续添加图片的上传控件，请返回「发布图文」上传页或刷新后重试"
        );
      }
      throw new Error("未找到抖音图文多图上传控件，请确认页面已加载「发布图文」");
    }

    const dt = new DataTransfer();
    for (const f of files) {
      dt.items.add(f);
    }
    fileInput.files = dt.files;
    fileInput.dispatchEvent(new Event("change", { bubbles: true }));
    fileInput.dispatchEvent(new Event("input", { bubbles: true }));
    // Release staged File objects once injected into the input's FileList.
    clearStaging();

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
        error: LOGIN_ERROR_MSG,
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

    // Stage 2b: wait for uploaded previews & spinners to settle (mirroring xhs/wx-newspic composers).
    const uploadTimeoutMs = Math.min(120000, Math.max(45000, expectedCount * 5000));
    const uploadDeadline = Date.now() + uploadTimeoutMs;
    const unverifiedDeadline = Date.now() + 3000;
    let settledOnce = false;
    let observedCount = countUploadedImages();
    while (Date.now() < uploadDeadline) {
      const uploadErr = findUploadErrorToast();
      if (uploadErr) {
        return {
          ok: false,
          uploadedCount: Math.max(0, countUploadedImages() - preExistingCount),
          expectedCount,
          error: `抖音图片上传提示失败：${uploadErr}`,
        };
      }
      observedCount = countUploadedImages();
      const addedCount = Math.max(0, observedCount - preExistingCount);
      const busy = isUploadBusy();
      if (addedCount >= expectedCount && !busy) {
        if (settledOnce) break;
        settledOnce = true;
        await sleep(600);
        continue;
      }
      if (observedCount === 0 && !busy && Date.now() >= unverifiedDeadline) {
        // Editor mounted (so at least 1 image succeeded), but preview selector didn't match Douyin DOM.
        break;
      }
      settledOnce = false;
      await sleep(450);
    }

    observedCount = countUploadedImages();
    const addedCount = Math.max(0, observedCount - preExistingCount);
    const stillBusy = isUploadBusy();
    if (stillBusy) {
      return {
        ok: false,
        uploadedCount: addedCount,
        expectedCount,
        error: `抖音图文图片仍在上传中（等待超时，已检测到 ${addedCount}/${expectedCount} 张），请在打开的页面等待完成后核对`,
      };
    }
    const uploadUnverified = observedCount === 0 && !stillBusy;
    if (!uploadUnverified && addedCount < expectedCount) {
      return {
        ok: false,
        uploadedCount: addedCount,
        expectedCount,
        error: `抖音图文图片上传未全部完成（已检测到 ${addedCount}/${expectedCount} 张），请在打开的页面检查失败图片后重试`,
      };
    }

    await sleep(400);

    // Stage 3: fill Semi-UI title input (<=20 chars enforced by adapter).
    if (payload.title) {
      setNativeInputValue(titleInput, payload.title);
      await sleep(200);
    }

    // Stage 4: fill Slate body & hashtags via clear + paste / line-by-line insertText (never innerHTML).
    // Adapter already budgets tags inside payload.content; only fall back to payload.tags if content is empty.
    const bodyText = payload.content
      ? String(payload.content)
      : (Array.isArray(payload.tags) ? payload.tags.join(" ") : "");
    if (bodyText) {
      await fillSlateEditor(bodyEditor, bodyText);
    }

    // Allow Douyin's own publish_cache:{uid}:image persistence to settle.
    // NEVER click 「发布」 and NEVER touch any nocaptcha/captcha iframe.
    await sleep(600);

    return {
      ok: true,
      savedToDraft: false,
      state: "editor_ready",
      uploadedCount: uploadUnverified ? null : addedCount,
      expectedCount,
      uploadUnverified,
      url: location.href,
    };
  }

  chrome.runtime.onMessage.addListener((msg, _sender, sendResponse) => {
    if (msg?.type === "DOUYIN_UPLOAD_BEGIN") {
      try {
        sendResponse(handleUploadBegin(msg));
      } catch (err) {
        sendResponse({ ok: false, error: err?.message || String(err) });
      }
      return false;
    }
    if (msg?.type === "DOUYIN_UPLOAD_FILE") {
      try {
        sendResponse(handleUploadFile(msg));
      } catch (err) {
        sendResponse({ ok: false, error: err?.message || String(err) });
      }
      return false;
    }
    if (msg?.type === "DOUYIN_UPLOAD_ABORT") {
      if (!msg.sessionId || msg.sessionId === activeSessionId) {
        releaseSession();
      }
      sendResponse({ ok: true });
      return false;
    }
    if (msg?.type === "DOUYIN_FILL_AND_SAVE_DRAFT") {
      fillDouyinComposer(msg.payload || {})
        .then((res) => sendResponse(res))
        .catch((err) => sendResponse({ ok: false, error: err?.message || String(err) }))
        .finally(() => {
          releaseSession();
        });
      return true;
    }
  });
})();
