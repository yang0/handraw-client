import test from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";

const ROOT = path.resolve(import.meta.dirname, "..");

function installMinimalDomShim() {
  if (globalThis.document && globalThis.window) return;

  const makeStorage = () => {
    const map = new Map();
    return {
      getItem: (k) => (map.has(String(k)) ? map.get(String(k)) : null),
      setItem: (k, v) => { map.set(String(k), String(v)); },
      removeItem: (k) => { map.delete(String(k)); },
      clear: () => { map.clear(); },
    };
  };

  class FakeNode {
    constructor(tagName) {
      this.tagName = String(tagName || "DIV").toUpperCase();
      this.children = [];
      this.attributes = new Map();
      this.dataset = {};
      this.style = { setProperty() {}, removeProperty() {} };
      this.className = "";
      this.isConnected = true;
    }
    setAttribute(k, v) { this.attributes.set(k, String(v)); }
    getAttribute(k) { return this.attributes.get(k) ?? null; }
    appendChild(child) { this.children.push(child); return child; }
    append(...nodes) { this.children.push(...nodes); }
    addEventListener() {}
    removeEventListener() {}
    querySelector() { return null; }
    querySelectorAll() { return []; }
  }

  const head = new FakeNode("HEAD");
  const body = new FakeNode("BODY");
  globalThis.document = {
    head,
    body,
    cookie: "",
    documentElement: new FakeNode("HTML"),
    createElement: (tag) => new FakeNode(tag),
    createTextNode: (t) => ({ nodeType: 3, textContent: String(t) }),
    createDocumentFragment: () => new FakeNode("#FRAGMENT"),
    getElementById: () => null,
    querySelector: () => null,
    querySelectorAll: () => [],
    addEventListener() {},
    removeEventListener() {},
  };
  globalThis.window = {
    addEventListener() {},
    removeEventListener() {},
    dispatchEvent() {},
    location: { origin: "http://localhost:17890", hash: "#wallpaper" },
    matchMedia: () => ({ matches: false }),
    localStorage: makeStorage(),
    sessionStorage: makeStorage(),
  };
  globalThis.localStorage = globalThis.window.localStorage;
  globalThis.sessionStorage = globalThis.window.sessionStorage;
  globalThis.location = globalThis.window.location;
  globalThis.HTMLElement = FakeNode;
  globalThis.CustomEvent = class CustomEvent {
    constructor(type, init = {}) {
      this.type = type;
      this.detail = init.detail;
    }
  };
}

installMinimalDomShim();

const {
  WALLPAPER_PACK_PRESETS,
  buildWallpaperTargetPixels,
  buildWallpaperBatchGeneratePayload,
  buildWallpaperMockupPayload,
  buildWallpaperExportPayload,
  buildWallpaperTemplateDoc,
  applyWallpaperTemplateDoc,
  formatWallpaperQuoteLabel,
  renderWallpaperSuite,
} = await import("../web/js/views/wallpaper-suite.js");

test("WALLPAPER_PACK_PRESETS defines classic, creator, and ultrawide 5-slot presets", () => {
  assert.equal(typeof renderWallpaperSuite, "function");
  assert.equal(WALLPAPER_PACK_PRESETS.length, 3);
  assert.deepEqual(
    WALLPAPER_PACK_PRESETS.map((p) => p.id),
    ["classic", "creator", "ultrawide"]
  );
  for (const preset of WALLPAPER_PACK_PRESETS) {
    assert.equal(preset.slots.length, 5, `${preset.id} should have 5 default device slots`);
    for (const s of preset.slots) {
      assert.ok(s.id && s.label && s.ratio && s.device);
      assert.equal(s.enabled, true);
    }
  }
  const classicRatios = WALLPAPER_PACK_PRESETS[0].slots.map((s) => s.ratio);
  assert.deepEqual(classicRatios, ["16:9", "3:2", "4:3", "9:16", "4:5"]);
  const ultrawideRatios = WALLPAPER_PACK_PRESETS[2].slots.map((s) => s.ratio);
  assert.deepEqual(ultrawideRatios, ["16:9", "21:9", "4:3", "9:16", "1:1"]);
});

test("buildWallpaperTargetPixels resolves exact device pixels across 1k, 2k, and 4k tiers", () => {
  // Desktop 16:9
  assert.deepEqual(buildWallpaperTargetPixels({ device: "pc", ratio: "16:9" }, "4k"), {
    width: 3840,
    height: 2160,
    label: "3840×2160",
  });
  assert.deepEqual(buildWallpaperTargetPixels({ device: "pc", ratio: "16:9" }, "2k"), {
    width: 2560,
    height: 1440,
    label: "2560×1440",
  });
  assert.deepEqual(buildWallpaperTargetPixels({ device: "pc", ratio: "16:9" }, "1k"), {
    width: 1920,
    height: 1080,
    label: "1920×1080",
  });

  // Laptop 3:2
  assert.deepEqual(buildWallpaperTargetPixels({ device: "laptop", ratio: "3:2" }, "4k"), {
    width: 2880,
    height: 1800,
    label: "2880×1800",
  });
  assert.deepEqual(buildWallpaperTargetPixels({ device: "laptop", ratio: "3:2" }, "2k"), {
    width: 2560,
    height: 1600,
    label: "2560×1600",
  });
  assert.deepEqual(buildWallpaperTargetPixels({ device: "laptop", ratio: "3:2" }, "1k"), {
    width: 1920,
    height: 1200,
    label: "1920×1200",
  });

  // Pad 4:3
  assert.deepEqual(buildWallpaperTargetPixels({ device: "pad", ratio: "4:3" }, "4k"), {
    width: 2732,
    height: 2048,
    label: "2732×2048",
  });
  assert.deepEqual(buildWallpaperTargetPixels({ device: "pad", ratio: "4:3" }, "2k"), {
    width: 2048,
    height: 1536,
    label: "2048×1536",
  });
  assert.deepEqual(buildWallpaperTargetPixels({ device: "pad", ratio: "4:3" }, "1k"), {
    width: 1600,
    height: 1200,
    label: "1600×1200",
  });

  // Phone 9:16
  assert.deepEqual(buildWallpaperTargetPixels({ device: "phone", ratio: "9:16" }, "4k"), {
    width: 1290,
    height: 2796,
    label: "1290×2796",
  });
  assert.deepEqual(buildWallpaperTargetPixels({ device: "phone", ratio: "9:16" }, "2k"), {
    width: 1170,
    height: 2532,
    label: "1170×2532",
  });
  assert.deepEqual(buildWallpaperTargetPixels({ device: "phone", ratio: "9:16" }, "1k"), {
    width: 1080,
    height: 1920,
    label: "1080×1920",
  });

  // Watch 4:5 and Watch 1:1
  assert.deepEqual(buildWallpaperTargetPixels({ device: "watch", ratio: "4:5" }, "4k"), {
    width: 1024,
    height: 1280,
    label: "1024×1280",
  });
  assert.deepEqual(buildWallpaperTargetPixels({ device: "watch", ratio: "4:5" }, "2k"), {
    width: 820,
    height: 1004,
    label: "820×1004",
  });
  assert.deepEqual(buildWallpaperTargetPixels({ device: "watch", ratio: "4:5" }, "1k"), {
    width: 410,
    height: 502,
    label: "410×502",
  });
  assert.deepEqual(buildWallpaperTargetPixels({ device: "watch", ratio: "1:1" }, "4k"), {
    width: 1024,
    height: 1024,
    label: "1024×1024",
  });

  // Ultrawide 21:9
  assert.deepEqual(buildWallpaperTargetPixels({ device: "pc", ratio: "21:9" }, "4k"), {
    width: 3440,
    height: 1440,
    label: "3440×1440",
  });
  assert.deepEqual(buildWallpaperTargetPixels({ device: "pc", ratio: "21:9" }, "1k"), {
    width: 2560,
    height: 1080,
    label: "2560×1080",
  });

  // Custom aspect fallback
  const custom = buildWallpaperTargetPixels({ device: "custom", ratio: "5:4" }, "2k");
  assert.equal(custom.width, 2048);
  assert.equal(custom.height, 1638);
});

test("buildWallpaperBatchGeneratePayload enforces pure-image mode, high-fidelity master ref, and skips disabled slots", () => {
  const slots = WALLPAPER_PACK_PRESETS[0].slots.map((s) => ({ ...s }));
  slots[2].enabled = false; // disable Pad

  const payload = buildWallpaperBatchGeneratePayload({
    suiteName: "秋日橘猫书房",
    theme: "秋日窗边打盹的橘猫书房",
    style: "FA-002",
    modelRef: "site:gpt-image-2.6",
    resolution: "4k",
    masterImagePath: "/tmp/master_cat.png",
    slots,
  });

  assert.equal(payload.mode, "series");
  assert.equal(payload.resolution, "4k");
  assert.equal(payload.suppressGraphicTextSuffix, true);
  assert.equal(payload.items.length, 4);

  for (const it of payload.items) {
    assert.equal(it.mode, "pure-image");
    assert.equal(it.layout, "");
    assert.equal(it.suppressGraphicTextSuffix, true);
    assert.equal(it.style, "FA-002");
    assert.deepEqual(it.refs, ["/tmp/master_cat.png"]);
    assert.equal(it.refSpecs.length, 1);
    assert.equal(it.refSpecs[0].role, "画风质感");
    assert.equal(it.refSpecs[0].fidelity, "high");
    assert.ok(it.theme.includes("秋日窗边打盹的橘猫书房"));
    assert.ok(it.theme.includes("严禁出现任何文字"));
  }

  // Phone slot includes lock-screen clock zone directive
  const phoneItem = payload.items.find((it) => it.ratio === "9:16");
  assert.ok(phoneItem);
  assert.ok(phoneItem.theme.includes("锁屏时钟区"));

  // Single-device redraw switches top-level mode to "single"
  const singlePayload = buildWallpaperBatchGeneratePayload({
    suiteName: "秋日橘猫书房",
    theme: "秋日窗边打盹的橘猫书房",
    style: "FA-002",
    modelRef: "site:gpt-image-2.6",
    resolution: "2k",
    masterImagePath: "/tmp/master_cat.png",
    slots: [slots[4]],
  });
  assert.equal(singlePayload.mode, "single");
  assert.equal(singlePayload.items.length, 1);
  assert.equal(singlePayload.items[0].ratio, "4:5");
});

test("buildWallpaperMockupPayload normalizes aspect, backdrop, and device frames for backend contract", () => {
  const req = buildWallpaperMockupPayload({
    docId: "ws_123",
    suiteName: "极简雪山晨雾",
    mockupAspect: "3:4",
    mockupBackdrop: "dark",
    masterImagePath: "/tmp/master.png",
    slots: [
      { id: "pc", device: "pc", label: "台式宽屏", ratio: "16:9", enabled: true, imagePath: "/tmp/pc.png" },
      { id: "disabled_pad", device: "pad", label: "平板", ratio: "4:3", enabled: false, imagePath: "/tmp/pad.png" },
      { id: "empty_phone", device: "phone", label: "手机", ratio: "9:16", enabled: true, imagePath: "" },
      { id: "custom_tall", device: "unknown_kind", label: "竖屏副屏", ratio: "9:16", enabled: true, imagePath: "/tmp/tall.png" },
    ],
  });

  assert.equal(req.suiteId, "ws_123");
  assert.equal(req.title, "极简雪山晨雾");
  assert.equal(req.aspect, "3:4");
  assert.equal(req.backdrop, "dark");
  assert.equal(req.masterImagePath, "/tmp/master.png");
  assert.equal(req.slots.length, 2);
  assert.equal(req.slots[0].device, "pc");
  assert.equal(req.slots[1].device, "phone"); // inferred from 9:16 ratio
});

test("buildWallpaperExportPayload maps exact target pixels and mockup paths cleanly", () => {
  const req = buildWallpaperExportPayload(
    {
      suiteName: "夏日云海列车",
      finalResolution: "4k",
      exactResize: true,
      includeMockup: true,
      mockupPath: "/tmp/mockup.png",
      aiMockupPath: "/tmp/ai_mockup.png",
      slots: [
        { id: "pc", device: "pc", label: "台式宽屏", ratio: "16:9", enabled: true, imagePath: "/tmp/pc.png" },
        { id: "watch", device: "watch", label: "手表", ratio: "4:5", enabled: true, imagePath: "/tmp/watch.png" },
        { id: "pending", device: "phone", label: "手机", ratio: "9:16", enabled: true, imagePath: "" },
      ],
    },
    { mode: "pick_dir" }
  );

  assert.equal(req.suiteName, "夏日云海列车");
  assert.equal(req.mode, "pick_dir");
  assert.equal(req.exactResize, true);
  assert.equal(req.includeMockup, true);
  assert.equal(req.mockupPath, "/tmp/mockup.png");
  assert.equal(req.aiMockupPath, "/tmp/ai_mockup.png");
  assert.equal(req.reveal, true);
  assert.equal(req.items.length, 2);
  assert.deepEqual(req.items[0], {
    id: "pc",
    label: "台式宽屏",
    imagePath: "/tmp/pc.png",
    remoteUrl: "",
    targetWidth: 3840,
    targetHeight: 2160,
  });
  assert.deepEqual(req.items[1], {
    id: "watch",
    label: "手表",
    imagePath: "/tmp/watch.png",
    remoteUrl: "",
    targetWidth: 1024,
    targetHeight: 1280,
  });
});

test("buildWallpaperTemplateDoc and applyWallpaperTemplateDoc round-trip cleanly while preserving master & theme", () => {
  const sourceState = {
    suiteName: "赛博雨夜",
    theme: "雨夜赛博霓虹街角咖啡店",
    style: "FE-061",
    packPresetId: "creator",
    sampleRatio: "3:4",
    sampleCount: 4,
    sampleResolution: "2k",
    finalResolution: "4k",
    mockupAspect: "3:4",
    mockupBackdrop: "dark",
    exactResize: false,
    includeMockup: true,
    slots: WALLPAPER_PACK_PRESETS[1].slots.map((s) => ({ ...s })),
  };

  const tplDoc = buildWallpaperTemplateDoc(sourceState, "小红书博主 4K 模板");
  assert.equal(tplDoc.name, "小红书博主 4K 模板");
  assert.equal(tplDoc.data.style, "FE-061");
  assert.equal(tplDoc.data.finalResolution, "4k");
  assert.equal(tplDoc.data.slots.length, 5);
  assert.equal(tplDoc.data.exactResize, false);

  // Apply template (serialized as JSON string like SQLite store.Doc) onto a fresh working state
  const targetState = {
    suiteName: "新主题套装",
    theme: "春日樱花古镇青石板清晨",
    masterImagePath: "/tmp/sakura_master.png",
    samples: [{ imageId: "img_1", status: "done", path: "/tmp/sakura_master.png" }],
    style: "",
    finalResolution: "1k",
    slots: [
      { id: "pc", device: "pc", label: "台式宽屏", ratio: "16:9", enabled: true, status: "done", imagePath: "/tmp/existing_pc.png" },
    ],
  };

  const applied = applyWallpaperTemplateDoc(targetState, {
    id: "tpl_001",
    name: tplDoc.name,
    data: JSON.stringify(tplDoc.data),
  });

  // Template properties applied
  assert.equal(applied.style, "FE-061");
  assert.equal(applied.finalResolution, "4k");
  assert.equal(applied.mockupAspect, "3:4");
  assert.equal(applied.mockupBackdrop, "dark");
  assert.equal(applied.exactResize, false);
  assert.equal(applied.activeTemplateId, "tpl_001");
  assert.equal(applied.activeTemplateName, "小红书博主 4K 模板");
  assert.equal(applied.slots.length, 5);

  // Current work context preserved
  assert.equal(applied.theme, "春日樱花古镇青石板清晨");
  assert.equal(applied.masterImagePath, "/tmp/sakura_master.png");
  assert.equal(applied.samples.length, 1);
  assert.equal(applied.slots[0].imagePath, "/tmp/existing_pc.png");
  assert.equal(applied.slots[0].status, "done");
});

test("Route registration, canvas/home entrypoints, and pitfall guardrails (HP-001/HP-009/HP-011) pass", () => {
  const appSrc = fs.readFileSync(path.join(ROOT, "web/js/app.js"), "utf8");
  const presetsSrc = fs.readFileSync(path.join(ROOT, "web/js/views/canvas-presets.js"), "utf8");
  const archSrc = fs.readFileSync(path.join(ROOT, "web/js/views/canvas-architect.js"), "utf8");
  const homeSrc = fs.readFileSync(path.join(ROOT, "web/js/views/home.js"), "utf8");
  const wpJs = fs.readFileSync(path.join(ROOT, "web/js/views/wallpaper-suite.js"), "utf8");
  const wpCss = fs.readFileSync(path.join(ROOT, "web/css/wallpaper-suite.css"), "utf8");

  // Hidden route in app.js (registered in VIEWS + VIEW_STYLESHEETS, NOT in CORE_NAV)
  assert.match(appSrc, /wallpaper:\s*\["\/css\/wallpaper-suite\.css"\]/);
  assert.match(appSrc, /wallpaper:\s*lazyView\(\(\)\s*=>\s*import\("\.\/views\/wallpaper-suite\.js"\),\s*"renderWallpaperSuite"\)/);
  const coreNavMatch = appSrc.match(/const CORE_NAV = \[[\s\S]*?\];/);
  assert.ok(coreNavMatch);
  assert.equal(coreNavMatch[0].includes('"wallpaper"'), false, "wallpaper route must remain hidden from CORE_NAV");

  // Canvas preset & architect routing
  assert.match(presetsSrc, /id:\s*"wallpaper_suite"/);
  assert.match(presetsSrc, /route:\s*"wallpaper"/);
  assert.match(archSrc, /preset\?\.id === "wallpaper_suite"/);

  // Home quick strip card
  assert.match(homeSrc, /view:\s*"wallpaper"[\s\S]*?title:\s*"壁纸五件套"/);

  // Pitfalls: zero <select>, zero color-mix(), zero HP-011 banned metaphors, IME guards & reduced motion present
  assert.equal(/\bel\(\s*["']select["']/.test(wpJs), false, "wallpaper-suite.js must not use <select>");
  assert.equal(wpCss.includes("color-mix("), false, "wallpaper-suite.css must avoid color-mix() for WebKit 15 safety");
  const bannedRe = /宣纸|暖纸|墨色|朱红|朱砂|印鉴/;
  assert.equal(bannedRe.test(wpJs), false, "wallpaper-suite.js must not contain HP-011 banned metaphors");
  assert.equal(bannedRe.test(wpCss), false, "wallpaper-suite.css must not contain HP-011 banned metaphors");
  assert.ok(wpJs.includes("isComposing"), "wallpaper-suite.js must guard Chinese IME composition on keydown");
  assert.ok(wpCss.includes("prefers-reduced-motion: reduce"), "wallpaper-suite.css must honor prefers-reduced-motion");
});

test("formatWallpaperQuoteLabel computes exact N-image totals even when site quote prices 1 unit (#994 Gate 4)", () => {
  // 5x 2K paid when site returns count:1 unit quote (4 cents/img -> ¥0.20)
  const q5 = formatWallpaperQuoteLabel(
    { source: "site", totalCents: 4, freeCount: 0, raw: { count: 1, totalCents: 4, freeCount: 0 } },
    { count: 5, resolution: "2k", economy: { quotaTiers: [{ resolution: "1K", remaining: 10 }] } }
  );
  assert.equal(q5.text, "预计 ¥0.20（5 张）");
  assert.equal(q5.isFree, false);

  // Toggling 5 -> 4 slots updates total cleanly to ¥0.16
  const q4 = formatWallpaperQuoteLabel(
    { source: "site", totalCents: 4, freeCount: 0, raw: { count: 1, totalCents: 4, freeCount: 0 } },
    { count: 4, resolution: "2k", economy: { quotaTiers: [{ resolution: "1K", remaining: 10 }] } }
  );
  assert.equal(q4.text, "预计 ¥0.16（4 张）");

  // 1K with enough free quota (10 remaining) for 4 samples -> full free deduction
  const qFree = formatWallpaperQuoteLabel(
    { source: "site", totalCents: 0, freeCount: 1, raw: { count: 1, totalCents: 0, freeCount: 1 } },
    { count: 4, resolution: "1k", economy: { quotaTiers: [{ resolution: "1K", remaining: 10 }] } }
  );
  assert.equal(qFree.text, "免额抵扣 4 张");
  assert.equal(qFree.isFree, true);

  // 1K with partial free quota (2 remaining for 5 slots, unit price 4 cents) -> mixed free + paid
  const qMixed = formatWallpaperQuoteLabel(
    { source: "site", totalCents: 0, freeCount: 1, raw: { count: 1, freeCount: 1, unitCents: 4 } },
    { count: 5, resolution: "1k", economy: { quotaTiers: [{ resolution: "1K", remaining: 2 }] } }
  );
  assert.equal(qMixed.text, "免额 2 张 + 预计 ¥0.12");
  assert.equal(qMixed.isFree, false);

  // When backend already returns multi-count quote (count: 5), never double-multiply
  const qNativeMulti = formatWallpaperQuoteLabel(
    { source: "site", totalCents: 20, freeCount: 0, raw: { count: 5, totalCents: 20, freeCount: 0 } },
    { count: 5, resolution: "2k" }
  );
  assert.equal(qNativeMulti.text, "预计 ¥0.20（5 张）");

  // Provider (BYOK) quote uses server-multiplied total directly
  const qProv = formatWallpaperQuoteLabel({ source: "provider", totalCents: 15 }, { count: 5, resolution: "2k" });
  assert.equal(qProv.text, "自有接口 · 预计 ¥0.15");
});

test("Gate 4 regressions: preflight polarity, confirmModal object API, scroll/autosave/SSE hygiene, and CSS cleanup (#994)", () => {
  const wpJs = fs.readFileSync(path.join(ROOT, "web/js/views/wallpaper-suite.js"), "utf8");
  const wpCss = fs.readFileSync(path.join(ROOT, "web/css/wallpaper-suite.css"), "utf8");
  const archSrc = fs.readFileSync(path.join(ROOT, "web/js/views/canvas-architect.js"), "utf8");

  // P0-1: preflightGeneratePermissions returns true when blocked
  assert.match(wpJs, /const blocked = preflightGeneratePermissions\(/);
  assert.match(wpJs, /if \(blocked\) return null;/);

  // P0-2: every confirmModal call passes an options object (never positional 3-string signature)
  const confirmCalls = [...wpJs.matchAll(/confirmModal\s*\(([^)]*)/g)];
  assert.ok(confirmCalls.length >= 3, "expected 3 confirmModal call sites");
  for (const m of confirmCalls) {
    assert.ok(m[1].trim().startsWith("{"), `confirmModal must use object signature, saw: ${m[0]}`);
  }

  // P1-2: canvas-architect preserves onboardingActive when canvas has 0 nodes
  assert.match(archSrc, /if \(state\.graph\?\.nodes\?\.length > 0\)\s*\{\s*state\.onboardingActive = false;/);

  // P1-1 / P1-3 / P1-4 / P2 checks
  assert.ok(wpJs.includes("savedScrollTop"), "renderStep1/renderStep2 must preserve scrollTop");
  assert.ok(wpJs.includes("suiteEpoch") && wpJs.includes("pendingSave"), "autosave must guard suite switches and trailing flush");
  assert.ok(wpJs.includes("?fast=1"), "SSE sync must call /api/works/{id}?fast=1");
  assert.ok(wpJs.includes('msg.data?.type === "balance"'), "SSE must handle balance updates wrapped in job events");
  assert.ok(wpJs.includes("masterSampleImageId"), "Stage-2 lossless upgrade must sync locked masterImagePath");
  assert.ok(wpJs.includes("prevImagePath"), "single-device redraw must preserve prior wallpaper on failure");
  assert.equal(wpJs.includes(')}&v='), false, "Hero img src must pass version via localImg 3rd arg instead of raw &v=");
  assert.equal(wpCss.includes(".wp-hero-foot"), false, "unused .wp-hero-foot CSS rule must be removed");
  assert.match(wpCss, /\.wp-hero-stage\s*\{[\s\S]*?max-height:\s*420px;/);
});
