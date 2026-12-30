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

  class FakeClassList {
    constructor(owner) {
      this.owner = owner;
    }
    _set() {
      return new Set(String(this.owner.className || "").split(/\s+/).filter(Boolean));
    }
    _write(set) {
      this.owner.className = [...set].join(" ");
    }
    add(...tokens) {
      const s = this._set();
      tokens.filter(Boolean).forEach((t) => s.add(t));
      this._write(s);
    }
    remove(...tokens) {
      const s = this._set();
      tokens.forEach((t) => s.delete(t));
      this._write(s);
    }
    toggle(token, force) {
      const s = this._set();
      const on = force !== undefined ? Boolean(force) : !s.has(token);
      if (on) s.add(token);
      else s.delete(token);
      this._write(s);
      return on;
    }
    contains(token) {
      return this._set().has(token);
    }
  }

  class FakeNode {
    constructor(tagName) {
      this.tagName = String(tagName || "DIV").toUpperCase();
      this.nodeType = this.tagName === "#TEXT" ? 3 : (this.tagName === "#FRAGMENT" ? 11 : 1);
      this.children = [];
      this.parentNode = null;
      this.attributes = new Map();
      this.dataset = {};
      this.style = { setProperty() {} };
      this.listeners = new Map();
      this.className = "";
      this.id = "";
      this.hidden = false;
      this.disabled = false;
      this.value = "";
      this._text = "";
      this.scrollTop = 0;
      this.isConnected = true;
      this.classList = new FakeClassList(this);
    }
    get firstChild() {
      return this.children[0] || null;
    }
    get lastElementChild() {
      for (let i = this.children.length - 1; i >= 0; i--) {
        if (this.children[i].nodeType === 1) return this.children[i];
      }
      return null;
    }
    get textContent() {
      if (this.nodeType === 3) return this._text;
      return this._text + this.children.map((c) => c.textContent).join("");
    }
    set textContent(v) {
      this.children = [];
      this._text = String(v ?? "");
    }
    appendChild(child) {
      if (!child) return child;
      if (child.nodeType === 11) {
        child.children.slice().forEach((c) => this.appendChild(c));
        child.children = [];
        return child;
      }
      child.parentNode = this;
      this.children.push(child);
      return child;
    }
    removeChild(child) {
      const idx = this.children.indexOf(child);
      if (idx >= 0) {
        this.children.splice(idx, 1);
        child.parentNode = null;
      }
      return child;
    }
    remove() {
      this.parentNode?.removeChild(this);
    }
    insertBefore(newNode, refNode) {
      const idx = this.children.indexOf(refNode);
      if (idx < 0) return this.appendChild(newNode);
      newNode.parentNode = this;
      this.children.splice(idx, 0, newNode);
      return newNode;
    }
    append(...items) {
      for (const it of items) {
        if (typeof it === "string") {
          const tn = new FakeNode("#TEXT");
          tn._text = it;
          this.appendChild(tn);
        } else if (it instanceof FakeNode) {
          this.appendChild(it);
        }
      }
    }
    replaceChildren(...items) {
      this.children = [];
      this._text = "";
      this.append(...items);
    }
    setAttribute(k, v) {
      const val = String(v);
      this.attributes.set(k, val);
      if (k === "id") this.id = val;
      if (k === "class") this.className = val;
    }
    getAttribute(k) {
      return this.attributes.get(k) ?? null;
    }
    hasAttribute(k) {
      return this.attributes.has(k);
    }
    addEventListener(type, fn) {
      if (!this.listeners.has(type)) this.listeners.set(type, []);
      this.listeners.get(type).push(fn);
    }
    removeEventListener(type, fn) {
      const arr = this.listeners.get(type);
      if (!arr) return;
      const idx = arr.indexOf(fn);
      if (idx >= 0) arr.splice(idx, 1);
    }
    click() {
      const fns = this.listeners.get("click") || [];
      fns.forEach((fn) => fn({ stopPropagation() {}, preventDefault() {}, currentTarget: this, target: this }));
      if (typeof this.onclick === "function") {
        this.onclick({ stopPropagation() {}, preventDefault() {}, currentTarget: this, target: this });
      }
    }
    focus() {}
    contains(target) {
      if (target === this) return true;
      return this.children.some((c) => typeof c.contains === "function" && c.contains(target));
    }
    closest() {
      return null;
    }
    querySelector(sel) {
      return this.querySelectorAll(sel)[0] || null;
    }
    querySelectorAll(sel) {
      const out = [];
      const match = (node) => {
        if (node.nodeType !== 1) return false;
        if (sel.startsWith("#")) return node.id === sel.slice(1);
        if (sel.startsWith(".")) return node.classList.contains(sel.slice(1));
        return node.tagName.toLowerCase() === sel.toLowerCase();
      };
      const walk = (node) => {
        for (const ch of node.children) {
          if (match(ch)) out.push(ch);
          walk(ch);
        }
      };
      walk(this);
      return out;
    }
  }

  const head = new FakeNode("HEAD");
  const body = new FakeNode("BODY");
  const doc = {
    head,
    body,
    activeElement: null,
    createElement: (tag) => new FakeNode(tag),
    createTextNode: (txt) => {
      const n = new FakeNode("#TEXT");
      n._text = String(txt ?? "");
      return n;
    },
    createDocumentFragment: () => new FakeNode("#FRAGMENT"),
    getElementById: (id) => head.querySelector(`#${id}`) || body.querySelector(`#${id}`),
    querySelector: (sel) => head.querySelector(sel) || body.querySelector(sel),
    querySelectorAll: (sel) => [...head.querySelectorAll(sel), ...body.querySelectorAll(sel)],
    addEventListener() {},
    removeEventListener() {},
  };

  globalThis.Node = FakeNode;
  globalThis.HTMLElement = FakeNode;
  globalThis.localStorage = makeStorage();
  globalThis.sessionStorage = makeStorage();
  globalThis.CSS = { escape: (s) => String(s) };
  globalThis.location = new URL("http://127.0.0.1:17888/");
  globalThis.document = doc;
  globalThis.window = {
    document: doc,
    location: globalThis.location,
    localStorage: globalThis.localStorage,
    sessionStorage: globalThis.sessionStorage,
    addEventListener() {},
    removeEventListener() {},
    dispatchEvent() {},
    matchMedia: () => ({ matches: false, addEventListener() {}, removeEventListener() {} }),
    requestAnimationFrame: (cb) => setTimeout(cb, 0),
  };
  if (!globalThis.navigator) {
    Object.defineProperty(globalThis, "navigator", {
      value: { platform: "Win32", userAgent: "NodeTest" },
      configurable: true,
    });
  }
}

installMinimalDomShim();

const comicStudioMod = await import("../web/js/views/comic-studio.js");
const storyboardMod = await import("../web/js/views/comic-storyboard.js");
const videoMod = await import("../web/js/views/comic-video.js");
const novelStudioMod = await import("../web/js/views/novel-studio.js");
const novelReaderMod = await import("../web/js/views/novel-reader.js");
const novelRewriteMod = await import("../web/js/views/novel-rewrite.js");

test("dead comic-continuation.js is deleted and all 6 native #comic modules load cleanly (#989)", () => {
  assert.equal(
    fs.existsSync(path.join(ROOT, "web/js/views/comic-continuation.js")),
    false,
    "comic-continuation.js must be deleted so zero dead files remain"
  );
  assert.equal(typeof comicStudioMod.renderComic, "function");
  assert.equal(typeof comicStudioMod.ensureComicStudioStyles, "function");
  assert.equal(typeof storyboardMod.renderComicStoryboard, "function");
  assert.equal(typeof videoMod.renderComicVideo, "function");
  assert.equal(typeof novelStudioMod.renderNovelStudio, "function");
  assert.equal(typeof novelReaderMod.renderNovelReader, "function");
  assert.equal(typeof novelRewriteMod.renderNovelRewrite, "function");
});

test("#comic owned modules have zero canvas navigation, zero legacy canvas button labels, and WebKit-safe styles (#989)", () => {
  const ownedFiles = [
    "web/js/views/comic-studio.js",
    "web/js/views/comic-storyboard.js",
    "web/js/views/comic-video.js",
    "web/js/views/novel-studio.js",
    "web/js/views/novel-reader.js",
    "web/js/views/novel-rewrite.js",
  ];
  const forbiddenCanvasRe = /继续画布|已建画布|新建画布|分镜画布|ctx\.go\("canvas"|ctx\?\.go\?\.\("canvas"|comic-continuation|chooseComicContinuation/;
  const forbiddenMetaphorRe = /宣纸|暖纸|墨色|朱红|朱砂|印鉴/;

  for (const rel of ownedFiles) {
    const src = fs.readFileSync(path.join(ROOT, rel), "utf8");
    assert.doesNotMatch(src, forbiddenCanvasRe, `${rel} must be 100% decoupled from #canvas`);
    assert.doesNotMatch(src, forbiddenMetaphorRe, `${rel} must not contain HP-011 implicit metaphor copy`);
  }

  comicStudioMod.ensureComicStudioStyles();
  const styleNode = globalThis.document.getElementById("comic-studio-styles");
  assert.ok(styleNode, "ensureComicStudioStyles() must mount #comic-studio-styles");
  assert.match(styleNode.textContent, /\.csb-shell/);
  assert.match(styleNode.textContent, /\.cvd-shell/);
  assert.match(styleNode.textContent, /@media \(prefers-reduced-motion: reduce\)/);
});

test("getChapterStageBadge classifies all 5 audio-comic chapter lifecycle stages in priority order", () => {
  const { getChapterStageBadge } = storyboardMod;

  assert.equal(getChapterStageBadge({ title: "第一章" }).label, "未改写");
  assert.equal(getChapterStageBadge({ hasAdaptation: true }).label, "已改写");
  assert.equal(getChapterStageBadge({ hasAdaptation: true, batchId: "xhsb_1" }).label, "已拆镜");
  assert.equal(getChapterStageBadge({ hasAdaptation: true, canvasId: "legacy_cv_1" }).label, "已拆镜");
  assert.equal(getChapterStageBadge({ hasAdaptation: true, batchId: "xhsb_1", doneImages: 6 }).label, "✓ 已出图 6");
  assert.equal(
    getChapterStageBadge({ hasAdaptation: true, batchId: "xhsb_1", doneImages: 6, videoPath: "D:/works/ep1.mp4" }).label,
    "🎞 已成片"
  );
});

test("resolveChapterBatchInfo resolves native chapter metadata and falls back to legacy canvas novel_director node", async () => {
  const { resolveChapterBatchInfo } = storyboardMod;

  let fetchCalls = 0;
  const direct = await resolveChapterBatchInfo(
    { batchId: "xhsb_native", topicId: "tp_1", videoPath: "/out/ep1.mp4", doneImages: 8, status: "done" },
    null,
    async () => {
      fetchCalls++;
      return {};
    }
  );
  assert.equal(fetchCalls, 0);
  assert.equal(direct.batchId, "xhsb_native");
  assert.equal(direct.topicId, "tp_1");
  assert.equal(direct.videoPath, "/out/ep1.mp4");
  assert.equal(direct.doneImages, 8);

  const migrated = await resolveChapterBatchInfo(
    { adaptationMeta: { canvasId: "cv_legacy_42" } },
    { doneImages: 5, status: "done" },
    async (method, url) => {
      fetchCalls++;
      assert.equal(method, "GET");
      assert.equal(url, "/api/docs/canvas/cv_legacy_42");
      return {
        doc: {
          data: JSON.stringify({
            nodes: [
              { id: "n1", type: "novel_source" },
              { id: "n3", type: "novel_director", batchId: "xhsb_from_legacy_canvas" },
              { id: "n4", type: "novel_video", selectedTopicId: "draft_1" },
            ],
          }),
        },
      };
    }
  );
  assert.equal(fetchCalls, 1);
  assert.equal(migrated.batchId, "xhsb_from_legacy_canvas");
  assert.equal(migrated.topicId, "draft_1");
  assert.equal(migrated.doneImages, 5);
});

test("buildComicBatchStartPayload preserves independent per-character casting entries and blocks SC-001 cover layout", () => {
  const { buildComicBatchStartPayload } = storyboardMod;

  const payload = buildComicBatchStartPayload({
    manifest: { title: "凡人修仙传", genre: "仙侠", eraSpec: "古代修真界", defaultStyleId: "018" },
    chapterData: {
      title: "第一章 山边小村",
      adaptationTitle: "第01集 七玄门记名",
      adaptationText: "[画面] 十岁粗布短褂的韩立背着柴捆站在山道口，三叔韩胖子拍着他的肩膀。\n[旁白] 这一去，便是仙凡两隔。",
      adaptationFormat: "promo_script",
      recipeNarrativePov: "first_person",
    },
    kit: {
      id: "kit_fanren",
      narratorMode: "custom",
      narratorVoiceId: "zh_male_dayi_uranus_bigtts",
      narratorVoicePrompt: "沉稳说书男中音",
    },
    preparedAssets: {
      characters: [
        {
          id: "char_hanli",
          name: "韩立",
          aliases: ["二愣子"],
          roleTag: "男主",
          activeLookId: "look_child",
          voiceId: "zh_male_shaonianzixin_uranus_bigtts",
          voicePrompt: "十岁清亮农家男童音",
          looks: [
            {
              id: "look_child",
              label: "十岁山村·粗布短褂",
              age: "10岁",
              appearance: "皮肤微黑的十岁山村男孩，穿洗旧灰褐粗布短褂与草鞋",
              refSpecs: [{ path: "D:/kits/hanli_turnaround.png", role: "角色长相" }],
            },
          ],
        },
        {
          id: "char_sanshu",
          name: "三叔",
          aliases: ["韩胖子"],
          roleTag: "配角",
          activeLookId: "look_1",
          voiceId: "zh_male_liufei_uranus_bigtts",
          looks: [
            {
              id: "look_1",
              label: "酒楼管事·圆领绸衫",
              age: "40岁",
              appearance: "富态圆脸八字胡中年男人，穿深青圆领绸衫",
              refSpecs: [{ path: "D:/kits/sanshu_turnaround.png", role: "角色长相" }],
            },
          ],
        },
      ],
      props: [{ id: "prop_bottle", name: "掌天瓶", description: "巴掌大墨绿小瓶，布满浅绿叶纹", refSpecs: [{ path: "D:/kits/bottle.png" }] }],
      scenes: [{ id: "sc_village", name: "青牛镇山道", description: "黄土碎石山道与远处青瓦土墙" }],
      shotLookNotes: ["开篇默认：韩立(char_hanli) → 十岁山村·粗布短褂(look_child) [参考]"],
    },
    formatStrategy: "single_layout",
    lockedLayout: "SC-001", // must be sanitized to SB-006 per No-Cover-Page invariant
    pageCount: 8,
    ratio: "9:16",
    resolution: "2K",
    imgModelRef: "site:gpt-image-2.6",
    textModelRef: "site:deepseek-v3",
    gateMode: "plan_first",
  });

  assert.equal(payload.workflowKind, "novel_promo");
  assert.equal(payload.canvasId, "");
  assert.equal(payload.gateMode, "plan_first");
  assert.equal(payload.visualConfig.style1, "018");
  assert.equal(payload.visualConfig.ratio, "9:16");
  assert.equal(payload.visualConfig.resolution, "2k");
  assert.equal(payload.visualConfig.layout, "SB-006");
  assert.equal(payload.visualConfig.comicGraphicText, true);
  assert.equal(payload.visualConfig.comicNarration, true);
  assert.equal(payload.visualConfig.comicBubble, true);

  // Multi-character casting invariant: independent entries, independent turnaround sheets
  assert.equal(payload.novelBible.characters.length, 2);
  assert.equal(payload.novelBible.characters[0].id, "char_hanli");
  assert.equal(payload.novelBible.characters[0].imagePath, "D:/kits/hanli_turnaround.png");
  assert.equal(payload.novelBible.characters[1].id, "char_sanshu");
  assert.equal(payload.novelBible.characters[1].imagePath, "D:/kits/sanshu_turnaround.png");
  assert.equal(payload.items.length, 1);
  assert.equal(payload.items[0].imageCount, 8);
});

test("dialogue & SFX round-trip helpers and video config builder preserve speaker bindings and defaults", () => {
  const { formatSlideDialogueText, applySlideDialogueText, resolveSlideImageRecord } = storyboardMod;
  const { buildComicVideoConfig } = videoMod;

  const chars = [
    { id: "char_hanli", name: "韩立", aliases: ["二愣子"] },
    { id: "char_mo", name: "墨大夫", aliases: ["墨居仁"] },
  ];
  const slide = {};
  applySlideDialogueText(
    slide,
    "二愣子：墨老，这口诀不对！\n墨大夫：你果然早就察觉了。\n旁白：药园石屋内的空气瞬间凝固。\n[音效] 铮！ / 咔嚓！",
    chars
  );

  assert.equal(slide.onScreenDialogues.length, 3);
  assert.equal(slide.onScreenDialogues[0].characterId, "char_hanli");
  assert.equal(slide.onScreenDialogues[0].characterName, "韩立");
  assert.equal(slide.onScreenDialogues[1].characterId, "char_mo");
  assert.equal(slide.onScreenDialogues[2].characterId, undefined);
  assert.equal(slide.onScreenDialogues[2].characterName, "旁白");
  assert.deepEqual(slide.onScreenSfx, ["铮！", "咔嚓！"]);

  const formatted = formatSlideDialogueText(slide);
  assert.match(formatted, /韩立：墨老，这口诀不对！/);
  assert.match(formatted, /\[音效\] 铮！ \/ 咔嚓！/);

  const resolvedImg = resolveSlideImageRecord(
    { runId: "run_1" },
    { imageId: "img_2", imageRunId: "run_2" },
    0,
    { run_2: { images: [{ id: "img_2", status: "done", path: "D:/works/p1.png" }] } },
    {}
  );
  assert.equal(resolvedImg?.path, "D:/works/p1.png");

  const vCfg = buildComicVideoConfig({ fps: 30, presentationMode: "page_spotlight", atmosphereMode: "snow" });
  assert.equal(vCfg.fps, 30);
  assert.equal(vCfg.presentationMode, "page_spotlight");
  assert.equal(vCfg.atmosphereMode, "snow");
  assert.equal(vCfg.width, 1080);
  assert.equal(vCfg.height, 1920);
});

test("mergeWorkingItemIntoBatchItems preserves non-done sibling episodes on legacy multi-episode batches & buildSlidePackExportPayload preserves native ratios (#989)", () => {
  const { mergeWorkingItemIntoBatchItems, buildSlidePackExportPayload } = storyboardMod;

  const existingItems = [
    { id: "ep_1", index: 0, status: "pending", topic: "第一集", planSlides: [{ index: 0, theme: "旧1" }] },
    { id: "ep_2", index: 1, status: "plan_ready", topic: "第二集", planSlides: [{ index: 0, theme: "旧2" }] },
    { id: "ep_3", index: 2, status: "partial", topic: "第三集", planSlides: [{ index: 0, theme: "旧3" }] },
    { id: "ep_4", index: 3, status: "failed", topic: "第四集", planSlides: [{ index: 0, theme: "旧4" }] },
  ];
  const editedWorkingItem = {
    id: "ep_2",
    index: 1,
    status: "plan_ready",
    topic: "第二集",
    planSlides: [{ index: 0, theme: "审改后的第二集画面描述" }],
  };

  const merged = mergeWorkingItemIntoBatchItems(existingItems, editedWorkingItem);
  assert.equal(merged.length, 4, "all 4 sibling episodes must be preserved in exact order");
  assert.deepEqual(merged.map((x) => x.id), ["ep_1", "ep_2", "ep_3", "ep_4"]);
  assert.equal(merged[0].status, "pending");
  assert.equal(merged[1].planSlides[0].theme, "审改后的第二集画面描述");
  assert.equal(merged[2].status, "partial");
  assert.equal(merged[3].status, "failed");

  const exportPayload = buildSlidePackExportPayload({
    slides: [
      { index: 0, imageId: "im_p1" },
      { index: 1, imageId: "im_p2_pending" },
      { index: 2, imageId: "im_p3" },
    ],
    workingItem: { id: "ep_2" },
    imagesMap: {
      im_p1: { id: "im_p1", status: "done", path: "D:/works/p1_9x16.png" },
      im_p2_pending: { id: "im_p2_pending", status: "running", path: "" },
      im_p3: { id: "im_p3", status: "done", path: "D:/works/p3_9x16.png" },
    },
    chapterTitle: "第二章 夜闯药园",
  });
  assert.equal(exportPayload.mode, "downloads");
  assert.equal(exportPayload.subfolder, "第二章 夜闯药园_漫画分镜");
  assert.equal(exportPayload.reveal, true);
  assert.deepEqual(exportPayload.items, [
    { imageId: "im_p1", path: "D:/works/p1_9x16.png", title: "P01" },
    { imageId: "im_p3", path: "D:/works/p3_9x16.png", title: "P03" },
  ]);
});

test("Stage 4 & Stage 5 guided states navigate in-place via onGoTab and onSelectChapter without canvas", async () => {
  const host4 = globalThis.document.createElement("div");
  let navigatedTab = "";
  const dispose4 = storyboardMod.renderComicStoryboard(host4, {
    projectDir: "D:/novels/demo",
    chapterData: { key: "001.md", title: "第一章", adaptationText: "" },
    flatChapters: [{ key: "001.md", title: "第一章" }],
    onGoTab: (tab) => { navigatedTab = tab; },
  });
  await new Promise((r) => setTimeout(r, 20));
  const rewriteBtn = host4.querySelectorAll("button").find((b) => b.textContent.includes("前往 ② 剧本改写"));
  assert.ok(rewriteBtn, "empty rewrite state in Stage 4 must render CTA to Stage 2");
  rewriteBtn.click();
  assert.equal(navigatedTab, "rewrite");
  dispose4();

  const host5 = globalThis.document.createElement("div");
  let selectedChapter = "";
  const dispose5 = videoMod.renderComicVideo(host5, {
    projectDir: "D:/novels/demo",
    chapterData: { key: "001.md", title: "第一章", adaptationText: "剧本" },
    flatChapters: [
      { key: "001.md", title: "第一章", doneImages: 0 },
      { key: "002.md", title: "第二章 已出图章节", doneImages: 7, status: "done" },
    ],
    onGoTab: (tab) => { navigatedTab = tab; },
    onSelectChapter: (k) => { selectedChapter = k; },
  });
  await new Promise((r) => setTimeout(r, 20));
  const sbBtn = host5.querySelectorAll("button").find((b) => b.textContent.includes("前往 ④ 分镜生图"));
  assert.ok(sbBtn, "empty storyboard state in Stage 5 must render CTA to Stage 4");
  sbBtn.click();
  assert.equal(navigatedTab, "storyboard");

  const jumpBtn = host5.querySelectorAll("button").find((b) => b.textContent.includes("第二章 已出图章节"));
  assert.ok(jumpBtn, "Stage 5 empty state must offer 1-click jump to other ready chapters");
  jumpBtn.click();
  assert.equal(selectedChapter, "002.md");
  dispose5();
});
