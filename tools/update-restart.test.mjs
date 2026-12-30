import test from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";

import {
  api,
  armUpdateRestartGuard,
  bindPageLifecycleEvents,
  connectEvents,
  disconnectEvents,
  onEvent,
  setToken,
} from "../web/js/api.js";

const ROOT = path.resolve(import.meta.dirname, "..");

function createFakeEventTarget() {
  const map = new Map();
  return {
    addEventListener(type, fn, opts) {
      if (!map.has(type)) map.set(type, []);
      map.get(type).push({ fn, once: Boolean(opts && opts.once) });
    },
    removeEventListener(type, fn) {
      const list = map.get(type);
      if (!list) return;
      map.set(type, list.filter((item) => item.fn !== fn));
    },
    dispatchEvent(type, extra = {}) {
      const list = (map.get(type) || []).slice();
      for (const item of list) {
        if (item.once) this.removeEventListener(type, item.fn);
        item.fn({ type, ...extra });
      }
    },
    listenerCount(type) {
      return (map.get(type) || []).length;
    },
  };
}

test("disconnectEvents closes EventSource, blocks onerror/pending reconnects, and connectEvents reconnects cleanly (#995)", async () => {
  const origEventSource = globalThis.EventSource;
  const origDocument = globalThis.document;
  const origWindow = globalThis.window;

  const created = [];
  class FakeEventSource {
    constructor(url) {
      this.url = url;
      this.readyState = 1;
      this.closed = false;
      this.onopen = null;
      this.onmessage = null;
      this.onerror = null;
      created.push(this);
    }
    close() {
      this.closed = true;
      this.readyState = 2;
    }
  }

  const fakeWin = createFakeEventTarget();
  globalThis.EventSource = FakeEventSource;
  globalThis.document = { readyState: "complete", cookie: "" };
  globalThis.window = fakeWin;
  setToken("tok-995");

  const received = [];
  const unsub = onEvent((msg) => received.push(msg));

  try {
    // 1. Initial connect opens EventSource and dispatches messages.
    connectEvents();
    assert.equal(created.length, 1);
    assert.match(created[0].url, /^\/api\/events\?t=tok-995$/);
    created[0].onopen();
    created[0].onmessage({ data: JSON.stringify({ type: "update", data: { ready: true } }) });
    assert.equal(received.length, 1);
    assert.equal(received[0].type, "update");

    // 2. disconnectEvents closes active EventSource and suppresses stale callbacks.
    const savedOnError = created[0].onerror;
    const savedOnMessage = created[0].onmessage;
    disconnectEvents();
    assert.equal(created[0].closed, true);
    assert.equal(created[0].onopen, null);
    assert.equal(created[0].onmessage, null);
    assert.equal(created[0].onerror, null);
    // Invoking previously captured handlers must NOT spawn a new EventSource or deliver messages.
    savedOnError();
    savedOnMessage({ data: JSON.stringify({ type: "update", data: { ready: false } }) });
    assert.equal(created.length, 1);
    assert.equal(received.length, 1);

    // 3. Reconnecting after disconnectEvents resets flag and emits sse_reconnected.
    connectEvents();
    assert.equal(created.length, 2);
    assert.equal(created[1].closed, false);
    created[1].onopen();
    assert.equal(received.at(-1).type, "sse_reconnected");

    // 4. Pending reconnect timer armed by CLOSED onerror is cancelled by disconnectEvents.
    const origSetTimeout = globalThis.setTimeout;
    const origClearTimeout = globalThis.clearTimeout;
    let scheduledFn = null;
    let scheduledId = 9001;
    let clearedId = null;
    globalThis.setTimeout = (fn) => {
      scheduledFn = fn;
      return scheduledId;
    };
    globalThis.clearTimeout = (id) => {
      clearedId = id;
    };
    try {
      created[1].readyState = 2;
      created[1].onerror();
      assert.equal(created[1].closed, true);
      assert.equal(typeof scheduledFn, "function");

      disconnectEvents();
      assert.equal(clearedId, scheduledId);
      // Even if the timer callback were somehow fired late, eventsDisconnected blocks reconnect.
      scheduledFn();
      assert.equal(created.length, 2);
    } finally {
      globalThis.setTimeout = origSetTimeout;
      globalThis.clearTimeout = origClearTimeout;
    }

    // 5. Pending window load listener is removed if disconnectEvents runs before load.
    globalThis.document = { readyState: "loading", cookie: "" };
    connectEvents();
    assert.equal(fakeWin.listenerCount("load"), 1);
    disconnectEvents();
    assert.equal(fakeWin.listenerCount("load"), 0);
    fakeWin.dispatchEvent("load");
    assert.equal(created.length, 2);
  } finally {
    disconnectEvents();
    unsub();
    globalThis.EventSource = origEventSource;
    globalThis.document = origDocument;
    globalThis.window = origWindow;
  }
});

test("api() with timeoutMs aborts hanging requests, clears timers in finally, and preserves opts.signal (#995)", async () => {
  const origFetch = globalThis.fetch;
  setToken("tok-api-995");

  try {
    // 1. Hanging fetch is aborted after timeoutMs with friendly error message.
    let observedSignal = null;
    globalThis.fetch = (_url, opts) => {
      observedSignal = opts.signal;
      return new Promise((_resolve, reject) => {
        opts.signal.addEventListener("abort", () => {
          const err = new Error("The operation was aborted.");
          err.name = "AbortError";
          reject(err);
        }, { once: true });
      });
    };

    await assert.rejects(
      () => api("POST", "/api/update/apply", undefined, { timeoutMs: 30 }),
      (err) => {
        assert.equal(err.message, "请求超时，请稍后重试");
        assert.equal(err.code, "request_timeout");
        assert.equal(err.isTimeout, true);
        return true;
      }
    );
    assert.ok(observedSignal && observedSignal.aborted, "expected AbortController signal to be aborted");

    // 2. Hanging resp.text() is also aborted after timeoutMs.
    globalThis.fetch = async (_url, opts) => ({
      ok: true,
      status: 200,
      text: () => new Promise((_resolve, reject) => {
        opts.signal.addEventListener("abort", () => {
          const err = new Error("Body read aborted");
          err.name = "AbortError";
          reject(err);
        }, { once: true });
      }),
    });

    await assert.rejects(
      () => api("POST", "/api/update/apply", undefined, { timeoutMs: 30 }),
      (err) => err.message === "请求超时，请稍后重试" && err.isTimeout === true
    );

    // 3. Fast success clears timeout timer in finally (no dangling timeout).
    const origSetTimeout = globalThis.setTimeout;
    const origClearTimeout = globalThis.clearTimeout;
    const cleared = [];
    const createdTimers = [];
    globalThis.setTimeout = (fn, ms, ...args) => {
      const id = origSetTimeout(fn, ms, ...args);
      createdTimers.push(id);
      return id;
    };
    globalThis.clearTimeout = (id) => {
      cleared.push(id);
      return origClearTimeout(id);
    };
    try {
      globalThis.fetch = async () => ({
        ok: true,
        status: 200,
        text: async () => JSON.stringify({ ok: true }),
      });
      const res = await api("POST", "/api/update/apply", undefined, { timeoutMs: 12000 });
      assert.deepEqual(res, { ok: true });
      assert.equal(createdTimers.length, 1);
      assert.ok(cleared.includes(createdTimers[0]), "expected timeout timer to be cleared in finally");
    } finally {
      globalThis.setTimeout = origSetTimeout;
      globalThis.clearTimeout = origClearTimeout;
    }

    // 4. External opts.signal abort is preserved and not misclassified as timeout.
    const extCtrl = new AbortController();
    globalThis.fetch = (_url, opts) => new Promise((_resolve, reject) => {
      if (opts.signal.aborted) {
        const err = new Error("Caller aborted");
        err.name = "AbortError";
        reject(err);
        return;
      }
      opts.signal.addEventListener("abort", () => {
        const err = new Error("Caller aborted");
        err.name = "AbortError";
        reject(err);
      }, { once: true });
    });
    setTimeout(() => extCtrl.abort(), 15);
    await assert.rejects(
      () => api("POST", "/api/update/apply", undefined, { timeoutMs: 5000, signal: extCtrl.signal }),
      (err) => err.name === "AbortError" && !err.isTimeout
    );

    // 5. Already-aborted external opts.signal fails immediately without timeout error.
    const alreadyAborted = new AbortController();
    alreadyAborted.abort();
    await assert.rejects(
      () => api("POST", "/api/update/apply", undefined, { timeoutMs: 5000, signal: alreadyAborted.signal }),
      (err) => err.name === "AbortError" && !err.isTimeout
    );
  } finally {
    globalThis.fetch = origFetch;
  }
});

test("armUpdateRestartGuard recovers on stall and cancels cleanly on pagehide/beforeunload (#995)", async () => {
  const origWindow = globalThis.window;
  const fakeWin = createFakeEventTarget();
  globalThis.window = fakeWin;

  try {
    // 1. Fires recovery callback when app fails to exit in time.
    let recovered = 0;
    armUpdateRestartGuard(() => { recovered++; }, 25);
    assert.equal(fakeWin.listenerCount("pagehide"), 1);
    assert.equal(fakeWin.listenerCount("beforeunload"), 1);
    await new Promise((r) => setTimeout(r, 60));
    assert.equal(recovered, 1);
    assert.equal(fakeWin.listenerCount("pagehide"), 0);
    assert.equal(fakeWin.listenerCount("beforeunload"), 0);

    // 2. Cancels cleanly when pagehide fires (normal exit).
    let recoveredOnPagehide = 0;
    armUpdateRestartGuard(() => { recoveredOnPagehide++; }, 30);
    fakeWin.dispatchEvent("pagehide");
    assert.equal(fakeWin.listenerCount("pagehide"), 0);
    assert.equal(fakeWin.listenerCount("beforeunload"), 0);
    await new Promise((r) => setTimeout(r, 60));
    assert.equal(recoveredOnPagehide, 0);

    // 3. Cancels cleanly when beforeunload fires (normal exit).
    let recoveredOnBeforeUnload = 0;
    armUpdateRestartGuard(() => { recoveredOnBeforeUnload++; }, 30);
    fakeWin.dispatchEvent("beforeunload");
    assert.equal(fakeWin.listenerCount("pagehide"), 0);
    assert.equal(fakeWin.listenerCount("beforeunload"), 0);
    await new Promise((r) => setTimeout(r, 60));
    assert.equal(recoveredOnBeforeUnload, 0);
  } finally {
    globalThis.window = origWindow;
  }
});

test("bindPageLifecycleEvents keeps SSE alive on beforeunload, disconnects on pagehide, and reconnects on BFCache pageshow (#995)", () => {
  const origEventSource = globalThis.EventSource;
  const origDocument = globalThis.document;
  const origWindow = globalThis.window;

  const created = [];
  class FakeEventSource {
    constructor(url) {
      this.url = url;
      this.readyState = 1;
      this.closed = false;
      this.onopen = null;
      this.onmessage = null;
      this.onerror = null;
      created.push(this);
    }
    close() {
      this.closed = true;
      this.readyState = 2;
    }
  }

  const fakeWin = createFakeEventTarget();
  globalThis.EventSource = FakeEventSource;
  globalThis.document = { readyState: "complete", cookie: "" };
  globalThis.window = fakeWin;
  setToken("tok-bfcache-995");

  const unbind = bindPageLifecycleEvents(fakeWin);
  try {
    connectEvents();
    assert.equal(created.length, 1);
    assert.equal(created[0].closed, false);

    // 1. beforeunload must NOT tear down SSE (in case unload is canceled).
    fakeWin.dispatchEvent("beforeunload");
    assert.equal(created[0].closed, false);

    // 2. pagehide cleanly disconnects SSE.
    fakeWin.dispatchEvent("pagehide");
    assert.equal(created[0].closed, true);

    // 3. pageshow with persisted=false does not spuriously spawn a new EventSource.
    fakeWin.dispatchEvent("pageshow", { persisted: false });
    assert.equal(created.length, 1);

    // 4. BFCache restore (pageshow with persisted=true) reconnects SSE cleanly.
    fakeWin.dispatchEvent("pageshow", { persisted: true });
    assert.equal(created.length, 2);
    assert.equal(created[1].closed, false);
  } finally {
    unbind();
    disconnectEvents();
    globalThis.EventSource = origEventSource;
    globalThis.document = origDocument;
    globalThis.window = origWindow;
  }
});

test("app.js and settings.js wire disconnectEvents, 12s apply timeout, direct restart retry, and 8s post-apply recovery (#995)", () => {
  const appSrc = fs.readFileSync(path.join(ROOT, "web/js/app.js"), "utf8");
  const settingsSrc = fs.readFileSync(path.join(ROOT, "web/js/views/settings.js"), "utf8");

  // app.js imports and wires disconnectEvents + timeoutMs + direct restart retry + recovery guard
  assert.match(appSrc, /import\s*\{[^}]*\bdisconnectEvents\b[^}]*\}\s*from\s*"\.\/api\.js"/);
  assert.match(appSrc, /import\s*\{[^}]*\barmUpdateRestartGuard\b[^}]*\}\s*from\s*"\.\/api\.js"/);
  assert.match(appSrc, /disconnectEvents\(\);\s*[\r\n]+\s*await api\("POST", "\/api\/update\/apply", undefined, \{ timeoutMs: 12000 \}\);/);
  assert.doesNotMatch(appSrc, /api\("POST",\s*"\/api\/update\/apply"\)/, "app.js must not call /api/update/apply without timeoutMs");
  assert.match(appSrc, /armUpdateRestartGuard\(\(\) => \{[\s\S]*?updatingNow = false;[\s\S]*?pendingRestartRetry = true;[\s\S]*?updateFeedbackHold = true;[\s\S]*?connectEvents\(\);[\s\S]*?重启未完成，点击重试[\s\S]*?自动重启耗时较长，请点右上角重试或手动重启软件[\s\S]*?\}, 8000\);/);
  assert.match(appSrc, /if \(shouldRetryRestartDirectly\) \{\s*[\r\n]+\s*await triggerApplyRestart\(\);\s*[\r\n]+\s*return;/);
  assert.match(appSrc, /if \(sseDisconnectedForApply\) \{\s*[\r\n]+\s*connectEvents\(\);/);
  assert.match(appSrc, /toast\(e\?\.message \|\| "重启升级失败，请稍后重试", \{ type: "error" \}\);/);

  // settings.js imports and wires disconnectEvents + timeoutMs + pendingRestartRetry + consistent copy + punctuation
  assert.match(settingsSrc, /import\s*\{[^}]*\bconnectEvents\b[^}]*\}\s*from\s*"\.\.\/api\.js"/);
  assert.match(settingsSrc, /import\s*\{[^}]*\bdisconnectEvents\b[^}]*\}\s*from\s*"\.\.\/api\.js"/);
  assert.match(settingsSrc, /import\s*\{[^}]*\barmUpdateRestartGuard\b[^}]*\}\s*from\s*"\.\.\/api\.js"/);
  assert.match(settingsSrc, /disconnectEvents\(\);[\s\S]{0,120}await api\("POST", "\/api\/update\/apply", undefined, \{ timeoutMs: 12000 \}\);/);
  assert.doesNotMatch(settingsSrc, /api\("POST",\s*"\/api\/update\/apply"\)/, "settings.js must not call /api/update/apply without timeoutMs");
  assert.match(settingsSrc, /armUpdateRestartGuard\(\(\) => \{[\s\S]*?pendingRestartRetry = true;[\s\S]*?connectEvents\(\);[\s\S]*?重启完成升级[\s\S]*?btn\.disabled = false;[\s\S]*?toast\([\s\S]*?\}, 8000\);/);
  assert.match(settingsSrc, /const isReady = \(Boolean\(curUpdState\.ready\) \|\| pendingRestartRetry\) && !isDownloading;/);
  assert.match(settingsSrc, /catch \(e\) \{[\s\S]{0,120}connectEvents\(\);/);
  assert.match(settingsSrc, /formattedUpdError = \/\[。！？\.!\?\]\$\/\.test\(activeUpdError\.trim\(\)\)/);
});
