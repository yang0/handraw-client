import test from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";

import {
  ALARM_WX_KEEPALIVE,
  clampIntervalMinutes,
  localCalendarDate,
  shouldAttemptDailyRenew,
  parseSwitchAcctListResp,
  computeEstimatedExpireAt,
  hasActiveWeixinEditorTab,
  runWeixinKeepAlive,
  updateWeixinKeepAliveConfig,
} from "../extensions/handraw-publisher/background/adapters/weixin-keepalive.js";
import {
  WEIXIN_HEADER_RULES,
  getCachedWeixinMeta,
} from "../extensions/handraw-publisher/background/adapters/weixin.js";

const ROOT = path.resolve(import.meta.dirname, "..");

test("localCalendarDate formats YYYY-MM-DD in local time", () => {
  const d = new Date(2026, 3, 5, 23, 59, 59); // Apr 5, 2026 local
  assert.equal(localCalendarDate(d.getTime()), "2026-04-05");

  const d2 = new Date(2026, 11, 26, 0, 1, 0); // Dec 26, 2026 local
  assert.equal(localCalendarDate(d2.getTime()), "2026-12-26");
});

test("clampIntervalMinutes enforces 5..60 range with 15 default", () => {
  assert.equal(clampIntervalMinutes(undefined), 15);
  assert.equal(clampIntervalMinutes("bad"), 15);
  assert.equal(clampIntervalMinutes(1), 5);
  assert.equal(clampIntervalMinutes(15), 15);
  assert.equal(clampIntervalMinutes(120), 60);
});

test("shouldAttemptDailyRenew honors enabled, autoRenew, switchPermit, calendar date, and forceRenew", () => {
  const now = new Date(2026, 11, 26, 14, 0, 0).getTime();
  const today = localCalendarDate(now);
  const yesterday = "2026-12-25";

  assert.equal(
    shouldAttemptDailyRenew({ enabled: false, autoRenew: true, switchPermit: null, lastRenewedDate: "" }, now, false),
    false
  );
  assert.equal(
    shouldAttemptDailyRenew({ enabled: true, autoRenew: false, switchPermit: null, lastRenewedDate: "" }, now, false),
    false
  );
  assert.equal(
    shouldAttemptDailyRenew({ enabled: true, autoRenew: false, switchPermit: null, lastRenewedDate: "" }, now, true),
    true
  );
  assert.equal(
    shouldAttemptDailyRenew({ enabled: true, autoRenew: true, switchPermit: false, lastRenewedDate: "" }, now, false),
    false
  );
  assert.equal(
    shouldAttemptDailyRenew({ enabled: true, autoRenew: true, switchPermit: false, lastRenewedDate: "" }, now, true),
    true
  );
  assert.equal(
    shouldAttemptDailyRenew({ enabled: true, autoRenew: true, switchPermit: true, lastRenewedDate: today }, now, false),
    false
  );
  assert.equal(
    shouldAttemptDailyRenew({ enabled: true, autoRenew: true, switchPermit: true, lastRenewedDate: today }, now, true),
    true
  );
  assert.equal(
    shouldAttemptDailyRenew({ enabled: true, autoRenew: true, switchPermit: null, lastRenewedDate: yesterday }, now, false),
    true
  );
  assert.equal(
    shouldAttemptDailyRenew({ enabled: true, autoRenew: true, switchPermit: null, lastRenewedDate: "" }, now, false),
    true
  );
});

test("parseSwitchAcctListResp distinguishes permit true/false, ret=200040 unauthorized, and errors", () => {
  const permitted = parseSwitchAcctListResp({
    base_resp: { ret: 0, err_msg: "ok" },
    scan_login_ctx: { account_switch_permit: 1 },
  });
  assert.deepEqual(permitted, { ok: true, unauthorized: false, switchPermit: true, errMsg: "ok" });

  const denied = parseSwitchAcctListResp({
    base_resp: { ret: 0, err_msg: "ok" },
    scan_login_ctx: { account_switch_permit: 0 },
  });
  assert.deepEqual(denied, { ok: true, unauthorized: false, switchPermit: false, errMsg: "ok" });

  const unauth = parseSwitchAcctListResp({
    base_resp: { ret: 200040, err_msg: "invalid csrf token" },
  });
  assert.deepEqual(unauth, { ok: false, unauthorized: true, switchPermit: false, errMsg: "invalid csrf token" });

  const otherErr = parseSwitchAcctListResp({
    base_resp: { ret: -1, err_msg: "system error" },
  });
  assert.deepEqual(otherErr, { ok: false, unauthorized: false, switchPermit: false, errMsg: "system error" });

  const invalid = parseSwitchAcctListResp(null);
  assert.equal(invalid.ok, false);
  assert.equal(invalid.unauthorized, false);
  assert.equal(invalid.switchPermit, false);
});

test("computeEstimatedExpireAt prefers real future cookie expiry, then lastRenewedMs + 72h, else empty", () => {
  const nowMs = Date.UTC(2026, 11, 26, 12, 0, 0);
  const futureSec = Math.floor(nowMs / 1000) + 48 * 3600;
  const renewedMs = nowMs - 3600 * 1000;

  assert.equal(
    computeEstimatedExpireAt(futureSec, renewedMs, nowMs),
    new Date(futureSec * 1000).toISOString()
  );

  // Past/missing cookie expiry falls back to lastRenewedMs + 72h.
  const pastSec = Math.floor(nowMs / 1000) - 60;
  assert.equal(
    computeEstimatedExpireAt(pastSec, renewedMs, nowMs),
    new Date(renewedMs + 72 * 3600 * 1000).toISOString()
  );
  assert.equal(
    computeEstimatedExpireAt(0, renewedMs, nowMs),
    new Date(renewedMs + 72 * 3600 * 1000).toISOString()
  );

  // Neither available -> empty string.
  assert.equal(computeEstimatedExpireAt(0, 0, nowMs), "");
  assert.equal(computeEstimatedExpireAt(undefined, "", nowMs), "");
});

test("hasActiveWeixinEditorTab detects draft editor, masssendpage, and active cgi-bin tabs without blocking idle home tabs", () => {
  assert.equal(hasActiveWeixinEditorTab([]), false);
  assert.equal(
    hasActiveWeixinEditorTab([
      { url: "https://mp.weixin.qq.com/", active: true },
      { url: "https://mp.weixin.qq.com/cgi-bin/home?t=home/index&token=123456", active: false },
    ]),
    false
  );
  assert.equal(
    hasActiveWeixinEditorTab([
      { url: "https://mp.weixin.qq.com/cgi-bin/appmsg?t=media/appmsg_edit_v2&action=edit&token=123456", active: false },
    ]),
    true
  );
  assert.equal(
    hasActiveWeixinEditorTab([
      { url: "https://mp.weixin.qq.com/cgi-bin/masssendpage?t=mass/send&token=123456", active: false },
    ]),
    true
  );
  assert.equal(
    hasActiveWeixinEditorTab([
      { url: "https://mp.weixin.qq.com/cgi-bin/home?t=home/index&token=123456", active: true },
    ]),
    true
  );
  assert.equal(
    hasActiveWeixinEditorTab([
      { url: "https://example.com/cgi-bin/appmsg", active: true },
    ]),
    false
  );
});

test("weixin adapter exports header rules and cached meta helper", () => {
  assert.ok(Array.isArray(WEIXIN_HEADER_RULES) && WEIXIN_HEADER_RULES.length > 0);
  assert.equal(WEIXIN_HEADER_RULES[0].urlFilter, "*://mp.weixin.qq.com/cgi-bin/*");
  assert.equal(getCachedWeixinMeta(), null);
  assert.equal(ALARM_WX_KEEPALIVE, "handraw-publisher-wx-keepalive");
});

test("manifest.json has valid semver aligned with server bundled prompt without extra permissions", () => {
  const manifestPath = path.join(ROOT, "extensions/handraw-publisher/manifest.json");
  const manifest = JSON.parse(fs.readFileSync(manifestPath, "utf8"));
  assert.match(String(manifest.version || ""), /^\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?$/);
  const pubGo = fs.readFileSync(path.join(ROOT, "internal/server/h_publisher.go"), "utf8");
  const serverVerMatch = pubGo.match(/手绘风多平台发布助手[^"]*?v(\d+\.\d+\.\d+)/);
  assert.ok(serverVerMatch, "expected bundled publisher version reference in internal/server/h_publisher.go");
  assert.equal(serverVerMatch[1], manifest.version);
  assert.equal(manifest.manifest_version, 3);
  for (const perm of ["storage", "cookies", "tabs", "alarms", "declarativeNetRequest"]) {
    assert.ok(manifest.permissions.includes(perm), `missing permission ${perm}`);
  }
  assert.ok(manifest.host_permissions.includes("https://mp.weixin.qq.com/*"));
});

function installMockChrome({ tabs = [], cookieExpSec = 0 } = {}) {
  const store = new Map();
  const alarms = new Map();
  const mockChrome = {
    runtime: { id: "test-ext-id" },
    storage: {
      local: {
        async get(keys) {
          const out = {};
          const list = Array.isArray(keys) ? keys : [keys];
          for (const k of list) {
            if (store.has(k)) out[k] = store.get(k);
          }
          return out;
        },
        async set(obj) {
          for (const [k, v] of Object.entries(obj || {})) {
            store.set(k, structuredClone(v));
          }
        },
      },
    },
    alarms: {
      async get(name) { return alarms.get(name) || null; },
      async create(name, info) { alarms.set(name, { name, ...info }); },
      async clear(name) { alarms.delete(name); },
    },
    cookies: {
      async get({ name }) {
        if (name === "slave_sid" && cookieExpSec > 0) {
          return { name, value: "sid_test", expirationDate: cookieExpSec };
        }
        return null;
      },
    },
    tabs: {
      async query() { return tabs; },
    },
    declarativeNetRequest: {
      async updateDynamicRules() {},
    },
  };
  return { mockChrome, store, alarms };
}

test("runWeixinKeepAlive handles deferred_open_tab, L2 renew, active skip, and disabled cleanly", async () => {
  const origChrome = globalThis.chrome;
  const origFetch = globalThis.fetch;
  const futureExpSec = Math.floor(Date.now() / 1000) + 72 * 3600;
  let openTabs = [
    { url: "https://mp.weixin.qq.com/cgi-bin/appmsg?t=media/appmsg_edit_v2&action=edit&token=12345678", active: false },
  ];
  let switchCalls = 0;

  const { mockChrome, alarms } = installMockChrome({ tabs: openTabs, cookieExpSec: futureExpSec });
  mockChrome.tabs.query = async () => openTabs;
  globalThis.chrome = mockChrome;
  globalThis.fetch = async (url) => {
    const u = String(url);
    if (u === "https://mp.weixin.qq.com/") {
      return {
        url: "https://mp.weixin.qq.com/cgi-bin/home?t=home/index&token=12345678&lang=zh_CN",
        text: async () => `window.wx = { nick_name: "手绘风测试号", user_name: "gh_test123", ticket: "tk_1" };`,
      };
    }
    if (u.includes("switchacct?action=get_acct_list")) {
      return {
        json: async () => ({
          base_resp: { ret: 0, err_msg: "ok" },
          scan_login_ctx: { account_switch_permit: true },
        }),
      };
    }
    if (u.includes("switchacct?action=switch")) {
      switchCalls++;
      return {
        json: async () => ({ base_resp: { ret: 0, err_msg: "ok" } }),
      };
    }
    throw new Error(`unexpected fetch: ${u}`);
  };

  try {
    // 1. Open editor tab -> defers L2 renewal safely while completing L1 heartbeat.
    const deferred = await runWeixinKeepAlive({ trigger: "alarm", forceRenew: false });
    assert.equal(deferred.state.status, "deferred_open_tab");
    assert.equal(deferred.state.accountName, "手绘风测试号");
    assert.equal(deferred.state.userName, "gh_test123");
    assert.equal(switchCalls, 0);

    // 2. Editor tab closed -> executes L2 daily self-switch renewal.
    openTabs = [];
    const renewed = await runWeixinKeepAlive({ trigger: "alarm", forceRenew: false });
    assert.equal(renewed.state.status, "renewed");
    assert.equal(renewed.state.switchPermit, true);
    assert.equal(renewed.state.lastRenewedDate, localCalendarDate(Date.now()));
    assert.equal(switchCalls, 1);
    assert.ok(renewed.state.estimatedExpireAt);

    // 3. Subsequent alarm same day -> stays active without repeating switchacct.
    const active = await runWeixinKeepAlive({ trigger: "alarm", forceRenew: false });
    assert.equal(active.state.status, "active");
    assert.equal(switchCalls, 1);

    // 4. Disabling clears alarm and sets status=disabled.
    const disabled = await updateWeixinKeepAliveConfig({ enabled: false });
    assert.equal(disabled.status, "disabled");
    assert.equal(alarms.has(ALARM_WX_KEEPALIVE), false);
  } finally {
    globalThis.chrome = origChrome;
    globalThis.fetch = origFetch;
  }
});
