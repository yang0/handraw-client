import test from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";

const ROOT = path.resolve(import.meta.dirname, "..");

test("activity-submit module and 4 desktop touchpoints are cleanly wired (#939)", () => {
  const activitySrc = fs.readFileSync(path.join(ROOT, "web/js/activity-submit.js"), "utf8");
  const authGateSrc = fs.readFileSync(path.join(ROOT, "web/js/auth-gate.js"), "utf8");
  const apiSrc = fs.readFileSync(path.join(ROOT, "web/js/api.js"), "utf8");
  const appSrc = fs.readFileSync(path.join(ROOT, "web/js/app.js"), "utf8");
  const homeSrc = fs.readFileSync(path.join(ROOT, "web/js/views/home.js"), "utf8");
  const createSrc = fs.readFileSync(path.join(ROOT, "web/js/views/create.js"), "utf8");
  const worksSrc = fs.readFileSync(path.join(ROOT, "web/js/views/works.js"), "utf8");
  const cssSrc = fs.readFileSync(path.join(ROOT, "web/css/app.css"), "utf8");

  assert.match(activitySrc, /handraw_client_activity_dismissed_v1/);
  assert.match(activitySrc, /\/api\/site\/activities\/\$\{encodeURIComponent\(activity\.id\)\}\/submit/);
  assert.match(activitySrc, /同时附带原提示词/);
  assert.match(activitySrc, /🚀 一键投稿到活动贴/);
  assert.match(activitySrc, /notifyBalanceUpdated/);

  assert.match(authGateSrc, /\\\/api\\\/site\\\/activities\\\/\[\^\/\]\+\\\/submit/);
  assert.match(apiSrc, /\/api\/site\/activities/);

  assert.match(appSrc, /\/api\/site\/activities\?swr=1/);
  assert.match(appSrc, /economy-activity-cta/);
  assert.match(appSrc, /activities_updated/);

  assert.match(homeSrc, /createHomeActivityBanner/);
  assert.match(homeSrc, /home-activity-host/);

  assert.match(createSrc, /createActivitySubmitTriggerButton/);
  assert.match(worksSrc, /createActivitySubmitTriggerButton/);
  assert.match(worksSrc, /_syncActivityVisibility/);

  // WebKit 15 solid fallback + reduced motion guard
  assert.match(cssSrc, /\.home-activity-strip/);
  assert.match(cssSrc, /\.economy-activity-cta/);
  assert.match(cssSrc, /\.activity-submit-modal/);
  assert.match(cssSrc, /@media \(prefers-reduced-motion: reduce\)[\s\S]*\.home-activity-strip/);
});
