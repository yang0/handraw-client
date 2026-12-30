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
    get parentElement() {
      return this.parentNode && this.parentNode.nodeType === 1 ? this.parentNode : null;
    }
    get data() {
      return this._text;
    }
    set data(v) {
      this._text = String(v ?? "");
    }
    get previousElementSibling() {
      if (!this.parentNode) return null;
      const sibs = this.parentNode.children;
      for (let i = sibs.indexOf(this) - 1; i >= 0; i--) {
        if (sibs[i].nodeType === 1) return sibs[i];
      }
      return null;
    }
    get nextElementSibling() {
      if (!this.parentNode) return null;
      const sibs = this.parentNode.children;
      const idx = sibs.indexOf(this);
      if (idx < 0) return null;
      for (let i = idx + 1; i < sibs.length; i++) {
        if (sibs[i].nodeType === 1) return sibs[i];
      }
      return null;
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
    replaceWith(...items) {
      const parent = this.parentNode;
      if (!parent) return;
      const idx = parent.children.indexOf(this);
      if (idx < 0) return;
      const expanded = [];
      for (const it of items) {
        if (typeof it === "string") {
          const tn = new FakeNode("#TEXT");
          tn._text = it;
          tn.parentNode = parent;
          expanded.push(tn);
        } else if (it && it.nodeType === 11) {
          for (const ch of it.children.slice()) {
            ch.parentNode = parent;
            expanded.push(ch);
          }
          it.children = [];
        } else if (it instanceof FakeNode) {
          it.parentNode = parent;
          expanded.push(it);
        }
      }
      this.parentNode = null;
      parent.children.splice(idx, 1, ...expanded);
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
    matches(sel) {
      if (this.nodeType !== 1) return false;
      const parts = String(sel || "").split(",").map((s) => s.trim()).filter(Boolean);
      return parts.some((part) => {
        if (part.startsWith("#")) return this.id === part.slice(1);
        if (part.startsWith(".")) return this.classList.contains(part.slice(1));
        return this.tagName.toLowerCase() === part.toLowerCase();
      });
    }
    closest(sel) {
      let cur = this.nodeType === 1 ? this : this.parentElement;
      while (cur) {
        if (cur.matches(sel)) return cur;
        cur = cur.parentElement;
      }
      return null;
    }
    querySelector(sel) {
      return this.querySelectorAll(sel)[0] || null;
    }
    querySelectorAll(sel) {
      const out = [];
      const walk = (node) => {
        for (const ch of node.children) {
          if (ch.matches(sel)) out.push(ch);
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
    cookie: "",
    activeElement: null,
    createElement: (tag) => new FakeNode(tag),
    createTextNode: (txt) => {
      const n = new FakeNode("#TEXT");
      n._text = String(txt ?? "");
      return n;
    },
    createDocumentFragment: () => new FakeNode("#FRAGMENT"),
    createTreeWalker: (root, whatToShow) => {
      const collected = [];
      const walk = (node) => {
        for (const ch of node.children || []) {
          if (whatToShow === 4) {
            if (ch.nodeType === 3) collected.push(ch);
          } else {
            collected.push(ch);
          }
          walk(ch);
        }
      };
      walk(root);
      let idx = -1;
      return {
        get currentNode() {
          return idx >= 0 && idx < collected.length ? collected[idx] : root;
        },
        nextNode() {
          idx += 1;
          return idx < collected.length ? collected[idx] : null;
        },
      };
    },
    getElementById: (id) => head.querySelector(`#${id}`) || body.querySelector(`#${id}`),
    querySelector: (sel) => head.querySelector(sel) || body.querySelector(sel),
    querySelectorAll: (sel) => [...head.querySelectorAll(sel), ...body.querySelectorAll(sel)],
    addEventListener() {},
    removeEventListener() {},
  };

  globalThis.Node = FakeNode;
  globalThis.HTMLElement = FakeNode;
  globalThis.NodeFilter = { SHOW_ALL: 0xffffffff, SHOW_ELEMENT: 1, SHOW_TEXT: 4 };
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
const novelComicMod = await import("../web/js/views/novel-comic.js");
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
    pageCountMode: "custom",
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
  assert.equal(payload.items[0].imageCountAuto, false);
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

test("prepareComicAssets allows ephemeral (龙套) characters without images via text ref while blocking core/arc characters (#993)", async () => {
  const { prepareComicAssets, isEphemeralAssetScope } = novelComicMod;

  assert.equal(isEphemeralAssetScope("ephemeral"), true);
  assert.equal(isEphemeralAssetScope("龙套"), true);
  assert.equal(isEphemeralAssetScope("路人"), true);
  assert.equal(isEphemeralAssetScope("过场"), true);
  assert.equal(isEphemeralAssetScope("临时"), true);
  assert.equal(isEphemeralAssetScope("单章"), true);
  assert.equal(isEphemeralAssetScope("core"), false);
  assert.equal(isEphemeralAssetScope("arc"), false);
  assert.equal(isEphemeralAssetScope(""), false);

  const cd = {
    key: "001.md",
    title: "第一章 客栈夜话",
    adaptationText: "[画面] 客栈掌柜站在柜台后拨算盘，店小二端着热茶走过，黑衣门卫守在门口。\n客栈掌柜：客官楼上请。",
  };

  const kitEphemeralOnly = {
    id: "kit_eph",
    characters: [
      {
        id: "ch_boss",
        name: "客栈掌柜",
        scope: "ephemeral",
        chapterKeys: ["001.md"],
        baseFeatures: "瘦高八字胡中年掌柜",
        appearance: "穿深褐绸面长衫、腰系账房算盘的中年男子",
        wardrobe: "深褐绸面长衫",
        personality: "精明圆滑",
      },
      {
        id: "ch_waiter",
        name: "店小二",
        scope: "龙套",
        chapterKeys: ["001.md"],
        needsUpdate: true,
        appearance: "肩搭白毛巾的麻利青年",
        refSpecs: [{ path: "D:/stale/waiter.png" }],
      },
      {
        id: "ch_guard",
        name: "黑衣门卫",
        scope: "路人",
        chapterKeys: ["001.md"],
        appearance: "面无表情的魁梧门卫，身穿黑色劲装",
        looks: [
          {
            id: "lk_guard",
            label: "夜班劲装",
            appearance: "黑色窄袖劲装佩短刀",
            refSpecs: [{ path: "D:/broken/guard.png" }],
          },
        ],
      },
    ],
    props: [],
    scenes: [],
  };

  const prepOk = await prepareComicAssets(cd, kitEphemeralOnly, async (p) => p !== "D:/broken/guard.png");
  assert.deepEqual(prepOk.missing, [], "ephemeral characters without/stale/unreadable images must never block");
  assert.equal(prepOk.characters.length, 3);
  assert.equal(prepOk.characterFallbacks.length, 3);
  assert.deepEqual(
    prepOk.characterFallbacks.map((f) => [f.id, f.reason]).sort(),
    [
      ["ch_boss", "no_image"],
      ["ch_guard", "unreadable"],
      ["ch_waiter", "needs_update"],
    ]
  );

  const boss = prepOk.characters.find((c) => c.id === "ch_boss");
  assert.equal(boss.scope, "ephemeral");
  assert.equal(boss.baseFeatures, "瘦高八字胡中年掌柜");
  assert.equal(boss.wardrobe, "深褐绸面长衫");
  assert.deepEqual(boss.refSpecs, []);

  const guard = prepOk.characters.find((c) => c.id === "ch_guard");
  assert.deepEqual(guard.refSpecs, [], "unreadable ephemeral refSpecs must be cleared");
  assert.deepEqual(guard.looks[0].refSpecs, [], "unreadable ephemeral look refSpecs must be cleared");

  // Core / arc characters without images must STILL block
  const kitWithCoreMissing = {
    id: "kit_mixed",
    characters: [
      ...kitEphemeralOnly.characters,
      {
        id: "ch_hero",
        name: "林遥",
        scope: "core",
        chapterKeys: ["001.md"],
        appearance: "青衫少年剑客",
      },
    ],
    props: [],
    scenes: [],
  };
  const prepBlocked = await prepareComicAssets(
    { ...cd, adaptationText: cd.adaptationText + "\n[画面] 林遥推门而入。" },
    kitWithCoreMissing,
    async () => false
  );
  assert.ok(prepBlocked.missing.some((m) => m.includes("林遥")), "core character without image must still block");
  assert.ok(!prepBlocked.missing.some((m) => m.includes("客栈掌柜") || m.includes("店小二") || m.includes("黑衣门卫")), "ephemeral characters must stay out of missing");
});

test("buildComicBatchStartPayload defaults to auto pageCountMode and supports custom pageCountMode (#993)", () => {
  const { buildComicBatchStartPayload } = storyboardMod;

  const baseArgs = {
    manifest: { title: "长安夜行", defaultStyleId: "018" },
    chapterData: {
      title: "第一章 夜雨渡口",
      adaptationText: "[画面] 渡口船夫撑起油纸伞，在雨夜里点亮船头马灯。\n渡口船夫：今晚风急，早些登船。",
      adaptationFormat: "promo_script",
    },
    preparedAssets: {
      characters: [
        {
          id: "ch_boatman",
          name: "渡口船夫",
          scope: "ephemeral",
          roleTag: "龙套",
          baseFeatures: "黝黑干瘦的老船夫",
          appearance: "头戴破旧斗笠、身披蓑衣的六十岁船夫",
          wardrobe: "青灰蓑衣与斗笠",
          clothing: "青灰蓑衣",
          personality: "沉默寡言",
          refSpecs: [],
        },
      ],
      props: [],
      scenes: [],
      shotLookNotes: [],
    },
  };

  const autoPayload = buildComicBatchStartPayload(baseArgs);
  assert.equal(autoPayload.items[0].imageCountAuto, true);
  assert.equal(autoPayload.items[0].imageCount, 0);
  assert.ok(autoPayload.persona.defaultImageCount >= 1);
  assert.equal(autoPayload.novelBible.characters[0].imagePath, "");
  assert.equal(autoPayload.novelBible.characters[0].scope, "ephemeral");
  assert.equal(autoPayload.novelBible.characters[0].baseFeatures, "黝黑干瘦的老船夫");
  assert.equal(autoPayload.novelBible.characters[0].wardrobe, "青灰蓑衣与斗笠");
  assert.equal(autoPayload.novelBible.characters[0].clothing, "青灰蓑衣");
  assert.equal(autoPayload.novelBible.characters[0].personality, "沉默寡言");

  const customPayload = buildComicBatchStartPayload({
    ...baseArgs,
    pageCountMode: "custom",
    pageCount: 9,
  });
  assert.equal(customPayload.items[0].imageCountAuto, false);
  assert.equal(customPayload.items[0].imageCount, 9);
  assert.equal(customPayload.persona.defaultImageCount, 9);
});

test("renderComicStoryboard enables splitting for ephemeral-only cast and toggles auto vs custom pageCount (#993)", async () => {
  const prevFetch = globalThis.fetch;
  globalThis.fetch = async () => ({
    ok: true,
    status: 200,
    headers: { get: () => "application/json" },
    json: async () => ({ items: [] }),
    text: async () => JSON.stringify({ items: [] }),
  });

  const host = globalThis.document.createElement("div");
  let dispose = () => {};
  try {
    dispose = storyboardMod.renderComicStoryboard(host, {
      projectDir: "D:/novels/ephemeral-demo",
      manifest: { title: "市井奇谈", defaultStyleId: "018" },
      chapterData: {
        key: "001.md",
        title: "第一章 城门盘查",
        adaptationText: "[画面] 守城老兵拎着红灯笼站在雨中的城门洞下，仔细端详过路商贩。\n守城老兵：入夜关城，出示路引。",
        comicPages: 6,
      },
      flatChapters: [{ key: "001.md", title: "第一章 城门盘查" }],
      assetKit: {
        id: "kit_city",
        characters: [
          {
            id: "ch_soldier",
            name: "守城老兵",
            scope: "ephemeral",
            chapterKeys: ["001.md"],
            baseFeatures: "满脸风霜的五十岁老兵",
            appearance: "身穿褪色暗红号衣、腰挎长刀的守城老兵",
          },
        ],
        props: [],
        scenes: [],
      },
    });

    await new Promise((r) => setTimeout(r, 40));

    const splitBtn = host.querySelectorAll("button").find((b) => b.textContent.includes("✨ AI 拆解本章分镜"));
    assert.ok(splitBtn, "must render ✨ AI 拆解本章分镜 button");
    assert.equal(splitBtn.disabled, false, "ephemeral-only un-drawn cast must NOT disable storyboard splitting");

    const textRefBadge = host.querySelector(".csb-cast-look");
    assert.ok(textRefBadge && textRefBadge.textContent.includes("龙套·文字参考"), "un-drawn ephemeral cast chip must show 龙套·文字参考 tag");
    assert.equal(
      textRefBadge.getAttribute("title"),
      "龙套无需强制出图，将自动使用文字外貌参考参与分镜与生图",
      "龙套·文字参考 badge must carry explanatory tooltip"
    );
    const infoBar = host.querySelector(".csb-readiness-info");
    assert.ok(infoBar && infoBar.textContent.includes("龙套无需强制出图"), "must show non-blocking readiness info for ephemeral text reference");
    assert.ok(infoBar.textContent.includes("参与分镜与生图。"), "info strip must use clean copy 参与分镜与生图。");

    const autoBtn = host.querySelectorAll("button").find((b) => b.textContent.trim() === "✨ 自动");
    const customBtn = host.querySelectorAll("button").find((b) => b.textContent.trim() === "指定");
    assert.ok(autoBtn && autoBtn.classList.contains("is-active"), "✨ 自动 must be active by default");
    assert.equal(autoBtn.getAttribute("aria-pressed"), "true", "active toggle pill must set aria-pressed=true");
    assert.ok(customBtn && !customBtn.classList.contains("is-active"), "指定 must be inactive by default");
    assert.equal(customBtn.getAttribute("aria-pressed"), "false", "inactive toggle pill must set aria-pressed=false");
    const ratio34 = host.querySelectorAll("button").find((b) => b.textContent.trim() === "3:4 竖漫");
    const res1k = host.querySelectorAll("button").find((b) => b.textContent.trim() === "1K");
    assert.equal(ratio34?.getAttribute("aria-pressed"), "true");
    assert.equal(res1k?.getAttribute("aria-pressed"), "true");
    assert.equal(host.querySelector(".csb-stepper-val"), null, "stepper must be hidden in auto mode");
    assert.ok(host.querySelector(".csb-auto-page-hint")?.textContent.includes("约 6 页"), "auto mode must show compact hint");

    // Toggle to 指定 -> reveals − N 页 + stepper
    customBtn.click();
    const customBtnAfter = host.querySelectorAll("button").find((b) => b.textContent.trim() === "指定");
    assert.ok(customBtnAfter && customBtnAfter.classList.contains("is-active"), "指定 must become active after click");
    assert.equal(customBtnAfter.getAttribute("aria-pressed"), "true");
    const stepperVal = host.querySelector(".csb-stepper-val");
    assert.ok(stepperVal && stepperVal.textContent.includes("6 页"), "toggling 指定 must reveal − N 页 + stepper");
    const plusBtn = host.querySelectorAll("button").find((b) => b.textContent.trim() === "+");
    assert.ok(plusBtn, "must render + stepper button");
    plusBtn.click();
    assert.equal(host.querySelector(".csb-stepper-val")?.textContent.trim(), "7 页", "clicking + must increment page count");
  } finally {
    dispose();
    globalThis.fetch = prevFetch;
  }
});

test("resolveAdoptedPageCountState and renderComicStoryboard restore custom vs auto batches accurately (#993)", async () => {
  const { resolveAdoptedPageCountState } = storyboardMod;

  // (a) Omitted imageCountAuto on legacy/custom batch -> custom, 5
  assert.deepEqual(resolveAdoptedPageCountState({ imageCount: 5 }, 8), {
    pageCountMode: "custom",
    pageCount: 5,
  });
  // (b) Explicit imageCountAuto: false -> custom, 5
  assert.deepEqual(resolveAdoptedPageCountState({ imageCountAuto: false, imageCount: 5 }, 8), {
    pageCountMode: "custom",
    pageCount: 5,
  });
  // (c) Explicit imageCountAuto: true -> auto, 8
  assert.deepEqual(resolveAdoptedPageCountState({ imageCountAuto: true, imageCount: 8 }, 6), {
    pageCountMode: "auto",
    pageCount: 8,
  });

  // Live render restore when backend omits imageCountAuto on a custom 5-page batch
  const prevFetch = globalThis.fetch;
  globalThis.fetch = async (url) => {
    const u = String(url || "");
    const payload = u.includes("/api/canvas/batch/batch_custom_5")
      ? {
          batch: {
            id: "batch_custom_5",
            status: "paused",
            items: [
              {
                id: "draft_1",
                status: "plan_ready",
                imageCount: 5, // imageCountAuto intentionally omitted (Go omitempty / legacy)
                planSlides: Array.from({ length: 5 }, (_, i) => ({ index: i, theme: `第${i + 1}镜画面`, layout: "SB-006" })),
              },
            ],
          },
          runs: {},
          images: {},
        }
      : { items: [] };
    return {
      ok: true,
      status: 200,
      headers: { get: () => "application/json" },
      json: async () => payload,
      text: async () => JSON.stringify(payload),
    };
  };

  const host = globalThis.document.createElement("div");
  let dispose = () => {};
  try {
    dispose = storyboardMod.renderComicStoryboard(host, {
      projectDir: "D:/novels/restore-demo",
      manifest: { title: "测试书", defaultStyleId: "018" },
      chapterData: {
        key: "001.md",
        title: "第一章",
        batchId: "batch_custom_5",
        topicId: "draft_1",
        adaptationText: "[画面] 守城老兵站在城门下。",
      },
      flatChapters: [{ key: "001.md", title: "第一章", batchId: "batch_custom_5" }],
      assetKit: {
        id: "kit_r",
        characters: [{ id: "ch_s", name: "守城老兵", scope: "ephemeral", chapterKeys: ["001.md"], appearance: "号衣老兵" }],
      },
    });
    await new Promise((r) => setTimeout(r, 40));

    const customBtn = host.querySelectorAll("button").find((b) => b.textContent.trim() === "指定");
    const autoBtn = host.querySelectorAll("button").find((b) => b.textContent.trim() === "✨ 自动");
    assert.ok(customBtn?.classList.contains("is-active"), "custom batch with omitted imageCountAuto must restore 指定 active");
    assert.equal(autoBtn?.classList.contains("is-active"), false);
    assert.equal(host.querySelector(".csb-stepper-val")?.textContent.trim(), "5 页");
  } finally {
    dispose();
    globalThis.fetch = prevFetch;
  }
});

test("switching from a 20-page chapter to an unestimated prose chapter never leaks 20 into quote or stepper (#993)", async () => {
  const { estimateChapterAutoPages } = storyboardMod;

  const longProse = "沙虫兽在荒漠之下翻涌，黄沙漫天飞舞，韩立御剑悬停半空观察局势。".repeat(160); // ~4800 chars
  assert.deepEqual(estimateChapterAutoPages({ comicPages: 20, adaptationText: longProse }), {
    pages: 20,
    hasStructuredEstimate: true,
  });
  const proseEst = estimateChapterAutoPages({ comicPages: 0, adaptationText: longProse, adaptationFormat: "prose" });
  assert.equal(proseEst.hasStructuredEstimate, false);
  assert.ok(proseEst.pages >= 4 && proseEst.pages <= 12, `unestimated prose estimate must stay in 4..12, got ${proseEst.pages}`);
  assert.notEqual(proseEst.pages, 20);
  assert.deepEqual(estimateChapterAutoPages({ comicPages: 0, adaptationText: "" }), {
    pages: 8,
    hasStructuredEstimate: false,
  });

  const prevFetch = globalThis.fetch;
  globalThis.fetch = async () => ({
    ok: true,
    status: 200,
    headers: { get: () => "application/json" },
    json: async () => ({ items: [] }),
    text: async () => JSON.stringify({ items: [] }),
  });

  const host = globalThis.document.createElement("div");
  let dispose1 = () => {};
  let dispose2 = () => {};
  try {
    // Mount Chapter A with 20 structured pages
    dispose1 = storyboardMod.renderComicStoryboard(host, {
      projectDir: "D:/novels/switch-demo",
      manifest: { title: "灵界篇", defaultStyleId: "018" },
      chapterData: {
        key: "1268.md",
        title: "第一千二百六十八章",
        comicPages: 20,
        adaptationText: "[画面] 守门大汉站在城楼下。",
      },
      flatChapters: [
        { key: "1268.md", title: "第一千二百六十八章" },
        { key: "1270.md", title: "第一千二百七十章 沙虫兽" },
      ],
      assetKit: {
        id: "kit_lj",
        characters: [{ id: "ch_g", name: "守门大汉", scope: "ephemeral", chapterKeys: ["1268.md", "1270.md"], appearance: "高大汉子" }],
      },
    });
    await new Promise((r) => setTimeout(r, 30));
    assert.ok(host.querySelector(".csb-auto-page-hint")?.textContent.includes("约 20 页"));
    dispose1();

    // Switch to Chapter B (unestimated long prose, ~4800 chars)
    dispose2 = storyboardMod.renderComicStoryboard(host, {
      projectDir: "D:/novels/switch-demo",
      manifest: { title: "灵界篇", defaultStyleId: "018" },
      chapterData: {
        key: "1270.md",
        title: "第一千二百七十章 沙虫兽",
        comicPages: 0,
        adaptationFormat: "prose",
        adaptationText: "守门大汉惊呼：" + longProse,
      },
      flatChapters: [
        { key: "1268.md", title: "第一千二百六十八章" },
        { key: "1270.md", title: "第一千二百七十章 沙虫兽" },
      ],
      assetKit: {
        id: "kit_lj",
        characters: [{ id: "ch_g", name: "守门大汉", scope: "ephemeral", chapterKeys: ["1268.md", "1270.md"], appearance: "高大汉子" }],
      },
    });
    await new Promise((r) => setTimeout(r, 30));

    assert.equal(host.querySelector(".csb-auto-page-hint")?.textContent.trim(), "按剧本自适应");
    const quoteText = host.querySelector(".csb-quote-badge")?.textContent || "";
    assert.ok(quoteText.includes("按剧本自适应"), `quote badge must explain adaptive mode, got: ${quoteText}`);
    assert.ok(!quoteText.includes("20 张"), `quote badge must NOT leak stale 20, got: ${quoteText}`);

    const customBtn = host.querySelectorAll("button").find((b) => b.textContent.trim() === "指定");
    customBtn.click();
    const stepperText = host.querySelector(".csb-stepper-val")?.textContent.trim() || "";
    assert.equal(stepperText, `${proseEst.pages} 页`, "switching to 指定 must seed from prose estimate, never stale 20");
    assert.notEqual(stepperText, "20 页");
  } finally {
    dispose1();
    dispose2();
    globalThis.fetch = prevFetch;
  }
});

test("prepareComicAssets validates every look on multi-look ephemeral characters and clears stale/unreadable secondary looks (#993)", async () => {
  const { prepareComicAssets } = novelComicMod;

  const cd = {
    key: "002.md",
    title: "第二章 驿站换装",
    adaptationText: "[画面] 驿站伙计穿灰布短打招呼客人，随后夜雨降临，驿站伙计披上蓑衣提灯出门。",
  };
  const kit = {
    id: "kit_multi_eph",
    characters: [
      {
        id: "ch_innboy",
        name: "驿站伙计",
        scope: "ephemeral",
        chapterKeys: ["002.md"],
        looks: [
          {
            id: "lk_base",
            label: "素模基准",
            isBaseModel: true,
            chapterKeys: ["002.md"],
            refSpecs: [{ path: "D:/ok/base_model.png" }],
          },
          {
            id: "lk_day",
            label: "白日短打",
            chapterKeys: ["002.md"],
            appearance: "灰布短打的年轻伙计",
            refSpecs: [{ path: "D:/ok/innboy_day.png" }],
          },
          {
            id: "lk_rain_stale",
            label: "雨夜蓑衣",
            chapterKeys: ["002.md"],
            needsUpdate: true,
            appearance: "披着棕褐蓑衣的伙计",
            refSpecs: [{ path: "D:/stale/innboy_rain.png" }],
          },
          {
            id: "lk_night_broken",
            label: "提灯夜巡",
            chapterKeys: ["002.md"],
            appearance: "手持油灯的伙计",
            refSpecs: [{ path: "D:/broken/innboy_night.png" }],
          },
        ],
      },
    ],
    props: [],
    scenes: [],
  };

  const prep = await prepareComicAssets(cd, kit, async (p) => p !== "D:/broken/innboy_night.png");
  assert.deepEqual(prep.missing, [], "multi-look ephemeral character must never block");
  assert.equal(prep.characters.length, 1);
  const innboy = prep.characters[0];
  assert.ok(!innboy.looks.some((lk) => lk.id === "lk_base"), "base model look must be excluded");

  const dayLook = innboy.looks.find((lk) => lk.id === "lk_day");
  assert.deepEqual(dayLook?.refSpecs, [{ path: "D:/ok/innboy_day.png" }], "valid look #1 must retain refSpecs");

  const staleLook = innboy.looks.find((lk) => lk.id === "lk_rain_stale");
  if (staleLook) {
    assert.deepEqual(staleLook.refSpecs, [], "stale secondary look must have refSpecs cleared");
  }
  const brokenLook = innboy.looks.find((lk) => lk.id === "lk_night_broken");
  if (brokenLook) {
    assert.deepEqual(brokenLook.refSpecs, [], "unreadable secondary look must have refSpecs cleared");
  }

  // Also test when chapterLooks returns all 3 non-base looks directly (no mentions hit)
  const prepByChapterKey = await prepareComicAssets(
    { key: "002.md", title: "第二章", adaptationText: "[画面] 驿站院内大雨倾盆。" },
    kit,
    async (p) => p !== "D:/broken/innboy_night.png"
  );
  assert.deepEqual(prepByChapterKey.missing, []);
  const ch2 = prepByChapterKey.characters[0];
  assert.equal(ch2.looks.length, 3);
  assert.deepEqual(ch2.looks.find((l) => l.id === "lk_day").refSpecs, [{ path: "D:/ok/innboy_day.png" }]);
  assert.deepEqual(ch2.looks.find((l) => l.id === "lk_rain_stale").refSpecs, []);
  assert.deepEqual(ch2.looks.find((l) => l.id === "lk_night_broken").refSpecs, []);
});
