// X (Twitter) 推文编辑框注入、草稿保存与受控实发脚本 (#279, #912)
// 默认保持 draft-only；仅在显式收到 X_POST_SUBMIT 且 publishMode === "publish" 时才允许点击发布按钮。

(function () {
  if (window.__handrawXComposerLoaded) return;
  window.__handrawXComposerLoaded = true;

  const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
  let latestHookEvent = null;

  window.addEventListener("message", (ev) => {
    if (ev.source !== window) return;
    const data = ev.data;
    if (!data || data.source !== "handraw-x-hook") return;
    if (data.kind === "create_tweet_result" || data.kind === "create_tweet_error") {
      latestHookEvent = data;
    }
  });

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

  function getEditorText(editor) {
    if (!editor) return "";
    return String(editor.innerText || editor.textContent || "").replace(/\u200b/g, "").trim();
  }

  function extractStatusInfoFromHref(href) {
    const s = String(href || "").trim();
    if (!s) return null;
    const m = s.match(/(?:https?:\/\/(?:www\.|mobile\.)?(?:x|twitter)\.com)?\/([^/?#]+)\/status\/(\d{5,25})(?:[/?#]|$)/i);
    if (!m) return null;
    const handle = m[1];
    const tweetId = m[2];
    const url = handle.toLowerCase() === "i"
      ? `https://x.com/i/status/${tweetId}`
      : `https://x.com/${handle}/status/${tweetId}`;
    return { tweetId, handle, url };
  }

  function collectExistingStatusIds() {
    const ids = new Set();
    const links = document.querySelectorAll('a[href*="/status/"]');
    for (const a of links) {
      const info = extractStatusInfoFromHref(a.getAttribute("href"));
      if (info?.tweetId) ids.add(info.tweetId);
    }
    return ids;
  }

  function findFocalTweetArticle(replyToTweetId) {
    const articles = [...document.querySelectorAll('article[data-testid="tweet"]')];
    if (articles.length === 0) return null;
    if (replyToTweetId) {
      // Prefer the article whose own timestamp/analytics link matches replyToTweetId (not a nested quote card).
      for (const art of articles) {
        const analyticsLink = art.querySelector(`a[href*="/status/${replyToTweetId}/analytics"]`);
        if (analyticsLink) return art;
        const timeLinks = [...art.querySelectorAll(`a[href*="/status/${replyToTweetId}"]`)];
        const directTimeLink = timeLinks.find((a) => {
          const href = a.getAttribute("href") || "";
          if (!new RegExp(`/status/${replyToTweetId}(?:$|[/?#])`).test(href)) return false;
          // Exclude links inside nested quote tweet cards (role="link" container inside article).
          const quoteContainer = a.closest('[role="link"]');
          if (quoteContainer && art.contains(quoteContainer) && quoteContainer !== a) return false;
          return true;
        });
        if (directTimeLink) return art;
      }
    }
    if (articles.length === 1) return articles[0];
    return null;
  }

  function findFocalReplyButton(article) {
    if (!article) return null;
    const btns = [...article.querySelectorAll('[data-testid="reply"]')];
    if (btns.length === 0) return null;
    // Pick the action-bar reply button not inside a nested quote card.
    const direct = btns.filter((b) => {
      const q = b.closest('[role="link"]');
      return !q || !article.contains(q);
    });
    return direct[direct.length - 1] || btns[btns.length - 1];
  }

  function getActiveComposerScope(preferDialog) {
    if (preferDialog) {
      const dialogs = [...document.querySelectorAll('[role="dialog"]')];
      for (let i = dialogs.length - 1; i >= 0; i--) {
        if (dialogs[i].querySelector('[data-testid="tweetTextarea_0"]')) {
          return { scope: dialogs[i], usingDialog: true };
        }
      }
    }
    const existingDialog = [...document.querySelectorAll('[role="dialog"]')].find((d) =>
      d.querySelector('[data-testid="tweetTextarea_0"]')
    );
    if (existingDialog) {
      return { scope: existingDialog, usingDialog: true };
    }
    return { scope: document, usingDialog: false };
  }

  function isButtonEnabled(btn) {
    if (!btn) return false;
    if (btn.disabled) return false;
    if (btn.getAttribute("aria-disabled") === "true") return false;
    return true;
  }

  function findSubmitButton(scope, usingDialog) {
    if (usingDialog && scope && scope !== document) {
      return scope.querySelector('[data-testid="tweetButton"]') || scope.querySelector('[data-testid="tweetButtonInline"]');
    }
    return (
      scope.querySelector('[data-testid="tweetButtonInline"]') ||
      scope.querySelector('[data-testid="tweetButton"]') ||
      document.querySelector('[data-testid="tweetButton"]') ||
      document.querySelector('[data-testid="tweetButtonInline"]')
    );
  }

  async function ensureComposerReady(payload) {
    const isReply = Boolean(payload.isReply);
    const replyToTweetId = String(payload.replyToTweetId || "").trim();

    if (!isReply) {
      const editor = await waitFor(() => document.querySelector('[data-testid="tweetTextarea_0"]'), 20000);
      if (!editor) {
        throw new Error("未找到 X 发帖输入框，请确认当前账号已登录");
      }
      const { scope, usingDialog } = getActiveComposerScope(true);
      return { editor: scope.querySelector('[data-testid="tweetTextarea_0"]') || editor, scope, usingDialog };
    }

    // Reply flow on https://x.com/.../status/<replyToTweetId>:
    // Wait for tweet detail page to hydrate.
    await waitFor(
      () =>
        document.querySelector('article[data-testid="tweet"]') ||
        document.querySelector('[data-testid="tweetTextarea_0"]'),
      20000
    );

    // Check if reply modal is already open (e.g. retry after focus switch).
    const existingModalEditor = [...document.querySelectorAll('[role="dialog"] [data-testid="tweetTextarea_0"]')].at(-1);
    if (existingModalEditor) {
      return {
        editor: existingModalEditor,
        scope: existingModalEditor.closest('[role="dialog"]') || document,
        usingDialog: true,
      };
    }

    // Prefer opening the focal tweet's modal reply dialog so editor, fileInput, submit, and close/save-draft are cleanly isolated.
    const focalArt = await waitFor(() => findFocalTweetArticle(replyToTweetId), 8000, 300);
    const replyBtn = findFocalReplyButton(focalArt);
    if (replyBtn) {
      replyBtn.click();
      const modalEditor = await waitFor(
        () => [...document.querySelectorAll('[role="dialog"] [data-testid="tweetTextarea_0"]')].at(-1),
        5000,
        250
      );
      if (modalEditor) {
        return {
          editor: modalEditor,
          scope: modalEditor.closest('[role="dialog"]') || document,
          usingDialog: true,
        };
      }
    }

    // Fallback: inline reply composer directly below the focal tweet.
    const inlineEditor = await waitFor(() => document.querySelector('[data-testid="tweetTextarea_0"]'), 12000, 300);
    if (!inlineEditor) {
      throw new Error("未找到 X 回复输入框，请确认目标推文存在且当前账号有回复权限");
    }
    inlineEditor.click();
    await sleep(300);
    return { editor: inlineEditor, scope: document, usingDialog: false };
  }

  async function preparePost(payload) {
    const { editor, scope, usingDialog } = await ensureComposerReady(payload);
    const text = String(payload.text || "");
    const backgroundTab = Boolean(payload.backgroundTab);

    // 1. Insert text via execCommand / ClipboardEvent if not already present (idempotent across focus retries).
    if (text) {
      const existing = getEditorText(editor);
      if (!existing || existing !== text.trim()) {
        editor.click();
        editor.focus();
        await sleep(150);
        let ok = false;
        try {
          ok = document.execCommand("insertText", false, text);
        } catch {}
        await sleep(200);
        if (!ok || getEditorText(editor).length === 0) {
          const dt = new DataTransfer();
          dt.setData("text/plain", text);
          editor.dispatchEvent(new ClipboardEvent("paste", { clipboardData: dt, bubbles: true, cancelable: true }));
          await sleep(300);
        }
        if (getEditorText(editor).length === 0) {
          if (backgroundTab && !document.hasFocus()) {
            return { ok: false, needsFocus: true, error: "后台标签页未获得焦点，需要短暂激活写入文案" };
          }
          throw new Error("文案未能写入 X 发帖输入框，请检查当前标签页状态");
        }
      }
    }

    // 2. Upload up to 4 images via DataTransfer onto X's dedicated fileInput inside scope.
    const files = (payload.files || []).slice(0, 4);
    if (files.length > 0) {
      const countAttached = () =>
        scope.querySelectorAll('[data-testid="attachments"] img, [data-testid="tweetPhoto"]').length;

      if (countAttached() < files.length) {
        const fileInput = await waitFor(
          () => scope.querySelector('[data-testid="fileInput"]') || document.querySelector('[data-testid="fileInput"]'),
          10000
        );
        if (!fileInput) {
          throw new Error("未找到 X 图片上传输入框");
        }
        const dt = new DataTransfer();
        for (const f of files) {
          dt.items.add(dataUrlToFile(f.dataUrl, f.filename, f.mime));
        }
        fileInput.files = dt.files;
        fileInput.dispatchEvent(new Event("change", { bubbles: true }));

        const deadline = Date.now() + 35000;
        while (Date.now() < deadline) {
          const attached = countAttached();
          const uploading = scope.querySelector('[data-testid="attachments"] [role="progressbar"]');
          if (attached >= files.length && !uploading) break;
          await sleep(500);
        }
        if (countAttached() < files.length) {
          throw new Error(`X 图片上传超时（期望 ${files.length} 张，实际检测到 ${countAttached()} 张）`);
        }
        await sleep(800);
      }
    }

    // 3. When live publish is requested, wait briefly for submit button to become enabled (e.g. media finalize).
    if (payload.publishMode === "publish") {
      const readyBtn = await waitFor(() => {
        const btn = findSubmitButton(scope, usingDialog);
        return isButtonEnabled(btn) ? btn : null;
      }, 15000, 300);
      if (!readyBtn) {
        throw new Error("X 发布按钮未就绪（可能正文字数超限或图片仍在上传）");
      }
    }

    return { ok: true, usingDialog };
  }

  async function saveDraftOnly(payload) {
    // NEVER click tweetButton / tweetButtonInline in draft mode!
    const { scope } = getActiveComposerScope(Boolean(payload.usingDialog));
    let savedToDraft = false;
    if (payload.saveDraft !== false) {
      const closeBtn =
        scope.querySelector('[data-testid="app-bar-close"]') ||
        document.querySelector('[data-testid="app-bar-close"]');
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

  function findToastStatusLink(replyToTweetId) {
    const toast = document.querySelector('[data-testid="toast"]');
    if (!toast) return null;
    const links = toast.querySelectorAll('a[href*="/status/"]');
    for (const a of links) {
      const info = extractStatusInfoFromHref(a.getAttribute("href"));
      if (info?.tweetId && info.tweetId !== replyToTweetId) {
        return { ...info, capturedVia: "toast" };
      }
    }
    return null;
  }

  function findNewlyRenderedStatusLink(preExistingIds, replyToTweetId, usingDialog) {
    // Only consider DOM thread fallback once the reply composer has closed or cleared.
    if (usingDialog) {
      const openDialogEditor = document.querySelector('[role="dialog"] [data-testid="tweetTextarea_0"]');
      if (openDialogEditor) return null;
    } else {
      const inlineEditor = document.querySelector('[data-testid="tweetTextarea_0"]');
      if (inlineEditor && getEditorText(inlineEditor).length > 0) return null;
    }
    let parentBig = null;
    try {
      if (replyToTweetId && /^\d+$/.test(replyToTweetId)) parentBig = BigInt(replyToTweetId);
    } catch {}

    const articles = document.querySelectorAll('article[data-testid="tweet"] a[href*="/status/"]');
    for (const a of articles) {
      const info = extractStatusInfoFromHref(a.getAttribute("href"));
      if (!info?.tweetId || info.tweetId === replyToTweetId || preExistingIds.has(info.tweetId)) continue;
      if (parentBig !== null) {
        try {
          if (BigInt(info.tweetId) <= parentBig) continue;
        } catch {}
      }
      return { ...info, capturedVia: "dom" };
    }
    return null;
  }

  async function submitTweet(payload) {
    // Hard safety guard: never submit unless explicitly publishMode === "publish".
    if (payload?.publishMode !== "publish") {
      throw new Error("拒绝发布：仅在 publishMode === \"publish\" 时允许点击发布按钮");
    }

    const replyToTweetId = String(payload.replyToTweetId || "").trim();
    const runSeq = payload.runSeq || 0;
    const confirmTimeoutMs = Math.max(8000, Number(payload.confirmTimeoutMs) || 25000);
    const { scope, usingDialog } = getActiveComposerScope(Boolean(payload.usingDialog));

    const submitBtn = findSubmitButton(scope, usingDialog);
    if (!submitBtn || !isButtonEnabled(submitBtn)) {
      return {
        ok: false,
        submittedClicked: false,
        error: "发布按钮不可用（可能字数超限、图片未上传完成或编辑框已关闭）",
      };
    }

    const preExistingIds = collectExistingStatusIds();
    if (latestHookEvent && latestHookEvent.seq !== runSeq) {
      latestHookEvent = null;
    }

    // Click submit ONCE and immediately arm uncertain-state guard.
    submitBtn.click();
    const submittedClicked = true;

    const deadline = Date.now() + confirmTimeoutMs;
    while (Date.now() < deadline) {
      // Layer 1: GraphQL CreateTweet response via MAIN-world hook.
      if (latestHookEvent && (!runSeq || latestHookEvent.seq === runSeq)) {
        if (latestHookEvent.kind === "create_tweet_result" && latestHookEvent.tweetId) {
          return {
            ok: true,
            submittedClicked,
            tweetId: String(latestHookEvent.tweetId),
            url: latestHookEvent.url || `https://x.com/i/status/${latestHookEvent.tweetId}`,
            capturedVia: "network",
          };
        }
        if (latestHookEvent.kind === "create_tweet_error") {
          return {
            ok: false,
            submittedClicked: false, // Definite API rejection: tweet was NOT created.
            uncertain: false,
            error: `X 发布接口返回错误：${latestHookEvent.error || "未知错误"}`,
          };
        }
      }

      // Layer 2: Toast "Your post was sent" View link.
      const toastInfo = findToastStatusLink(replyToTweetId);
      if (toastInfo?.tweetId) {
        return {
          ok: true,
          submittedClicked,
          tweetId: toastInfo.tweetId,
          url: toastInfo.url,
          capturedVia: "toast",
        };
      }

      // Layer 3: Newly rendered status link in thread (especially for replies).
      if (payload.isReply) {
        const domInfo = findNewlyRenderedStatusLink(preExistingIds, replyToTweetId, usingDialog);
        if (domInfo?.tweetId) {
          return {
            ok: true,
            submittedClicked,
            tweetId: domInfo.tweetId,
            url: domInfo.url,
            capturedVia: "dom",
          };
        }
      }

      await sleep(300);
    }

    return {
      ok: false,
      submittedClicked,
      uncertain: true,
      error: "已点击发布按钮但确认超时，推文可能已发出；为防止重复发推已标记为 uncertain，请勿自动重试并人工核对 X 主页",
    };
  }

  // Legacy one-shot draft handler kept for 100% backward compatibility.
  async function fillAndSavePostDraft(payload) {
    const prep = await preparePost({ ...payload, publishMode: "draft" });
    if (!prep?.ok) return prep;
    return await saveDraftOnly({ ...payload, usingDialog: prep.usingDialog });
  }

  chrome.runtime.onMessage.addListener((msg, _sender, sendResponse) => {
    if (msg?.type === "X_POST_PREPARE") {
      preparePost(msg.payload || {})
        .then((res) => sendResponse(res))
        .catch((err) => sendResponse({ ok: false, error: err?.message || String(err) }));
      return true;
    }
    if (msg?.type === "X_POST_SAVE_DRAFT") {
      saveDraftOnly(msg.payload || {})
        .then((res) => sendResponse(res))
        .catch((err) => sendResponse({ ok: false, error: err?.message || String(err) }));
      return true;
    }
    if (msg?.type === "X_POST_SUBMIT") {
      submitTweet(msg.payload || {})
        .then((res) => sendResponse(res))
        .catch((err) => sendResponse({ ok: false, error: err?.message || String(err) }));
      return true;
    }
    if (msg?.type === "X_POST_FILL_AND_SAVE_DRAFT") {
      fillAndSavePostDraft(msg.payload || {})
        .then((res) => sendResponse(res))
        .catch((err) => sendResponse({ ok: false, error: err?.message || String(err) }));
      return true;
    }
  });
})();
