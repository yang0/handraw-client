package server

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/secrets"
	"github.com/yang0/handraw-client/web"
)

// TestWebESModulesParseCleanly ensures every embedded JS file in web/ parses
// cleanly as an ES module (--input-type=module --check) so a syntax regression
// in any view can never ship as a blank screen (#391).
func TestWebESModulesParseCleanly(t *testing.T) {
	appBytes, err := fs.ReadFile(web.FS, "js/app.js")
	if err != nil {
		t.Fatalf("read js/app.js: %v", err)
	}
	appSrc := string(appBytes)
	if !strings.Contains(appSrc, `import("./views/canvas.js")`) || !strings.Contains(appSrc, `import("./views/home.js")`) {
		t.Errorf("js/app.js must lazy-import view modules via dynamic import() so a broken view cannot block shell boot")
	}
	if !strings.Contains(appSrc, `refreshTopbar({ local: true })`) {
		t.Errorf("js/app.js must paint cold-start topbar from local SQLite snapshot (?local=1) without blocking on remote network")
	}

	nodePath, lookErr := exec.LookPath("node")
	if lookErr != nil {
		t.Skip("node not installed; skipping ES-module AST check")
	}

	var checked int
	for _, root := range []string{"js", "vendor"} {
		walkErr := fs.WalkDir(web.FS, root, func(path string, d fs.DirEntry, wErr error) error {
			if wErr != nil || d.IsDir() || !strings.HasSuffix(path, ".js") {
				return wErr
			}
			raw, rErr := fs.ReadFile(web.FS, path)
			if rErr != nil {
				return rErr
			}
			cmd := exec.Command(nodePath, "--input-type=module", "--check")
			cmd.Stdin = bytes.NewReader(raw)
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			if runErr := cmd.Run(); runErr != nil {
				t.Errorf("ES module syntax error in web/%s: %v\n%s", path, runErr, strings.TrimSpace(stderr.String()))
			}
			checked++
			return nil
		})
		if walkErr != nil {
			t.Fatalf("walk web/%s: %v", root, walkErr)
		}
	}
	if checked == 0 {
		t.Fatal("expected at least one JS file to be validated")
	}
}

// TestColdStartLocalSnapshotZeroRemoteWaitWhenSiteHangs verifies ?local=1 on
// /api/account and /api/account/balance serves persisted SQLite KV immediately
// on a cold Server even when the remote website hangs indefinitely (#391).
func TestColdStartLocalSnapshotZeroRemoteWaitWhenSiteHangs(t *testing.T) {
	unblockSite := make(chan struct{})
	defer close(unblockSite)

	var upstreamHits atomic.Int32
	hangingSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamHits.Add(1)
		select {
		case <-unblockSite:
		case <-r.Context().Done():
		}
		w.WriteHeader(http.StatusGatewayTimeout)
	}))
	defer hangingSite.Close()

	srv, _ := setupTestServer(t, hangingSite.URL)
	if err := secrets.Set(secrets.SiteToken, "hwt_offline_cold_boot"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = secrets.Delete(secrets.SiteToken) })

	// Seed persisted SQLite caches from a prior online session while keeping srv.cache empty.
	if err := srv.DB.SetKV("account_user", map[string]any{
		"username":    "offline_artist",
		"displayName": "离线画师",
	}); err != nil {
		t.Fatal(err)
	}
	if err := srv.DB.SetKV("balance_cache", json.RawMessage(`{"ok":true,"points":520,"cash":{"balanceCents":880}}`)); err != nil {
		t.Fatal(err)
	}

	h := srv.Handler()
	start := time.Now()

	rrAcc := doReq(t, h, srv.Token, http.MethodGet, "/api/account?local=1", nil)
	if rrAcc.Code != http.StatusOK {
		t.Fatalf("GET /api/account?local=1 HTTP %d: %s", rrAcc.Code, rrAcc.Body.String())
	}
	var accOut struct {
		LoggedIn   bool           `json:"loggedIn"`
		LocalCache bool           `json:"localCache"`
		User       map[string]any `json:"user"`
	}
	if err := json.Unmarshal(rrAcc.Body.Bytes(), &accOut); err != nil {
		t.Fatal(err)
	}
	if !accOut.LoggedIn || !accOut.LocalCache || accOut.User["displayName"] != "离线画师" {
		t.Fatalf("unexpected local account snapshot: %+v", accOut)
	}

	rrBal := doReq(t, h, srv.Token, http.MethodGet, "/api/account/balance?local=1", nil)
	if rrBal.Code != http.StatusOK {
		t.Fatalf("GET /api/account/balance?local=1 HTTP %d: %s", rrBal.Code, rrBal.Body.String())
	}
	var balOut struct {
		LoggedIn   bool           `json:"loggedIn"`
		LocalCache bool           `json:"localCache"`
		Economy    map[string]any `json:"economy"`
	}
	if err := json.Unmarshal(rrBal.Body.Bytes(), &balOut); err != nil {
		t.Fatal(err)
	}
	if !balOut.LoggedIn || !balOut.LocalCache || balOut.Economy["points"] != float64(520) {
		t.Fatalf("unexpected local balance snapshot: %+v", balOut)
	}

	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("cold-start ?local=1 took %v; expected instant SQLite read without remote wait", elapsed)
	}
	if hits := upstreamHits.Load(); hits != 0 {
		t.Fatalf("cold-start ?local=1 made %d upstream site requests; expected 0", hits)
	}
}

// TestCanvasCrossWorkflowBatchAndRunIsolation guards against cross-canvas
// novel_promo batch progress or foreign runs bleeding into an XHS graphic-text
// canvas (#392).
func TestCanvasCrossWorkflowBatchAndRunIsolation(t *testing.T) {
	canvasRaw, err := fs.ReadFile(web.FS, "js/views/canvas.js")
	if err != nil {
		t.Fatalf("read js/views/canvas.js: %v", err)
	}
	canvasSrc := string(canvasRaw)
	if !strings.Contains(canvasSrc, "isRunOwnedByCurrentCanvas") || !strings.Contains(canvasSrc, "resetCanvasRuntimeScope") {
		t.Errorf("canvas.js must scope recentRuns/activeRun to the active canvas and reset runtime scope on new workflows")
	}
	if !strings.Contains(canvasSrc, `if (hasBatchRunner) tabs.push({ id: "batch", label: "批跑进度" });`) || !strings.Contains(canvasSrc, `if (state.activePanel === "batch") state.activePanel = "";`) {
		t.Errorf("canvas.js must hide batch progress tab and clear activePanel=batch whenever the active canvas has no batch_runner or novel_director node")
	}

	archRaw, err := fs.ReadFile(web.FS, "js/views/canvas-architect.js")
	if err != nil {
		t.Fatalf("read js/views/canvas-architect.js: %v", err)
	}
	archSrc := string(archRaw)
	if !strings.Contains(archSrc, `state.activeBatchId = batchOwner?.batchId || "";`) {
		t.Errorf("canvas-architect.js must clear state.activeBatchId when materializing a graph without a bound batch node")
	}

	batchRaw, err := fs.ReadFile(web.FS, "js/views/canvas-xhs-batch.js")
	if err != nil {
		t.Fatalf("read js/views/canvas-xhs-batch.js: %v", err)
	}
	batchSrc := string(batchRaw)
	if !strings.Contains(batchSrc, "currentCanvasBatchFlavor") || !strings.Contains(batchSrc, "bFlavor !== flavor") {
		t.Errorf("canvas-xhs-batch.js must filter recoverable batch banners by active canvas workflow flavor")
	}
	if strings.Contains(batchSrc, `if (!runnerNode && state.activeBatchId !== data.batch.id) return;`) {
		t.Errorf("canvas-xhs-batch.js handleBatchSSE must require a bound runnerNode on the active canvas graph")
	}
}

// TestNovelAnalyzeResilientJSONParsingAndRetry verifies /api/canvas/novel/analyze
// tolerates LLM field-type quirks (string/empty revealedAtSegment, string aliases,
// string imageCount, trailing commentary after '}') and retries once on malformed JSON (#396).
func TestNovelAnalyzeResilientJSONParsingAndRetry(t *testing.T) {
	// 1. stripJSONCandidate must trim trailing commentary even when raw starts with '{'
	withTrail := `{"storyCore":"风雪相依","episodes":[{"topic":"寒夜破庙","imageCount":8}]}` + "\n\n注：已按要求保留原著人物关系。"
	stripped := stripJSONCandidate(withTrail)
	if !strings.HasSuffix(stripped, "}") {
		t.Fatalf("stripJSONCandidate failed to trim trailing text: %q", stripped)
	}

	// 2. parseNovelAnalyzeResponse handles empty/string revealedAtSegment, string aliases, string imageCount
	quirkyRaw := `{
		"storyCore": "大雪封山，重伤少女与失忆青衫男子被迫在残庙相依。",
		"bible": {
			"title": "凡人修仙传 仙界篇",
			"genre": "古风仙侠",
			"characters": [
				{"id":"char_1","name":"狐女","aliases":"柳乐儿","roleTag":"女主","appearance":"鹅黄梅花罗衣"}
			],
			"props": [
				{"id":"prop_1","name":"神秘绿瓶","aliases":"绿瓶","revealedAtSegment":"","description":"细颈墨绿小瓶"},
				{"id":"prop_2","name":"长生经","aliases":"墨大夫的旧书","revealedAtSegment":"第7章","inscription":"长生经","description":"线装旧书"}
			]
		},
		"episodes": [
			{"topic":"鹅毛大雪里相依为命","openingHook":"寒风呼号，两人躲进破庙。","sourceExcerpt":"因果完整细纲","imageCount":"9张"}
		]
	}

	以上为本段拆解结果。`
	parsed, err := parseNovelAnalyzeResponse(quirkyRaw)
	if err != nil {
		t.Fatalf("expected parseNovelAnalyzeResponse to tolerate quirky LLM JSON, got err=%v", err)
	}
	if len(parsed.Bible.Characters) != 1 || len(parsed.Bible.Characters[0].Aliases) != 1 || parsed.Bible.Characters[0].Aliases[0] != "柳乐儿" {
		t.Fatalf("expected string aliases coerced to slice, got %+v", parsed.Bible.Characters)
	}
	if len(parsed.Bible.Props) != 2 || parsed.Bible.Props[0].RevealedAtSegment != nil || parsed.Bible.Props[1].RevealedAtSegment == nil || *parsed.Bible.Props[1].RevealedAtSegment != 7 {
		t.Fatalf("expected revealedAtSegment '' -> nil and '第7章' -> 7, got %+v", parsed.Bible.Props)
	}
	if len(parsed.Episodes) != 1 || parsed.Episodes[0].ImageCount != 9 {
		t.Fatalf("expected string imageCount '9张' coerced to 9, got %+v", parsed.Episodes)
	}

	// 3. Global error toast contract in web/js/api.js & web/css/app.css (#396)
	apiRaw, err := fs.ReadFile(web.FS, "js/api.js")
	if err != nil {
		t.Fatalf("read js/api.js: %v", err)
	}
	apiSrc := string(apiRaw)
	if !strings.Contains(apiSrc, "isErrorToastMessage") || !strings.Contains(apiSrc, "toast-copy-btn") || !strings.Contains(apiSrc, "toast-close-btn") {
		t.Errorf("web/js/api.js must provide unified persistent copyable error toasts")
	}
	cssRaw, err := fs.ReadFile(web.FS, "css/app.css")
	if err != nil {
		t.Fatalf("read css/app.css: %v", err)
	}
	if !strings.Contains(string(cssRaw), ".toast-error-msg") {
		t.Errorf("web/css/app.css must style .toast-error-msg with selectable/scrollable text")
	}
}

// TestNovelNodeRenderersRuntimeNoReferenceError executes all 5 novel canvas node
// renderers in Node with a lightweight DOM stub across empty, bound-book single-chapter
// (with active dNode.batchId), and multi-chapter states so undeclared identifier bugs
// such as `dNode is not defined` (#399) fail CI immediately.
func TestNovelNodeRenderersRuntimeNoReferenceError(t *testing.T) {
	nodePath, lookErr := exec.LookPath("node")
	if lookErr != nil {
		t.Skip("node not installed; skipping runtime novel node render check")
	}
	absModPath, err := filepath.Abs(filepath.Join("..", "..", "web", "js", "views", "canvas-novel-promo.js"))
	if err != nil {
		t.Fatalf("resolve canvas-novel-promo.js: %v", err)
	}
	modURL := "file:///" + filepath.ToSlash(absModPath)

	script := `
const noop = () => {};
class FakeNode {
  constructor() { this.nodeType = 1; }
}
class FakeText extends FakeNode {
  constructor(txt) { super(); this.nodeType = 3; this.textContent = String(txt); }
}
class FakeEl extends FakeNode {
  constructor(tag) {
    super();
    this.tagName = String(tag || "div").toUpperCase();
    this.children = [];
    this.style = {};
    this.dataset = {};
    this.attributes = {};
    this.className = "";
    this.textContent = "";
    this.innerHTML = "";
    this.value = "";
    this.checked = false;
    this.hidden = false;
    this.disabled = false;
    this.classList = {
      _s: new Set(),
      add(...xs) { xs.forEach((x) => this._s.add(x)); },
      remove(...xs) { xs.forEach((x) => this._s.delete(x)); },
      toggle(x, f) { if (f === undefined) { this._s.has(x) ? this._s.delete(x) : this._s.add(x); } else if (f) this._s.add(x); else this._s.delete(x); },
      contains(x) { return this._s.has(x); },
    };
  }
  get firstChild() { return this.children[0] || null; }
  get options() { return this.children; }
  appendChild(c) { if (c != null) this.children.push(c); return c; }
  append(...cs) { cs.forEach((c) => this.appendChild(c)); }
  removeChild(c) { const i = this.children.indexOf(c); if (i >= 0) this.children.splice(i, 1); return c; }
  replaceChildren(...cs) { this.children = []; this.append(...cs); }
  remove() {}
  setAttribute(k, v) { this.attributes[k] = String(v); if (k === "class") this.className = String(v); }
  getAttribute(k) { return this.attributes[k] ?? null; }
  addEventListener() {}
  removeEventListener() {}
  querySelector() { return null; }
  querySelectorAll() { return []; }
  focus() {}
  click() {}
  select() {}
  getBoundingClientRect() { return { left: 0, top: 0, width: 320, height: 120 }; }
}
globalThis.Node = FakeNode;
globalThis.HTMLElement = FakeEl;
globalThis.Element = FakeEl;
const store = new Map();
globalThis.localStorage = {
  getItem: (k) => (store.has(k) ? store.get(k) : null),
  setItem: (k, v) => store.set(k, String(v)),
  removeItem: (k) => store.delete(k),
};
globalThis.sessionStorage = globalThis.localStorage;
globalThis.document = {
  cookie: "",
  createElement: (tag) => new FakeEl(tag),
  createTextNode: (txt) => new FakeText(txt),
  createDocumentFragment: () => new FakeEl("fragment"),
  getElementById: () => null,
  querySelector: () => null,
  querySelectorAll: () => [],
  body: new FakeEl("body"),
  head: new FakeEl("head"),
  documentElement: new FakeEl("html"),
  addEventListener: noop,
  removeEventListener: noop,
};
globalThis.window = {
  location: { href: "http://127.0.0.1:0/", origin: "http://127.0.0.1:0", pathname: "/", search: "", hash: "#canvas" },
  addEventListener: noop,
  removeEventListener: noop,
  dispatchEvent: noop,
  matchMedia: () => ({ matches: false, addEventListener: noop, removeEventListener: noop }),
  requestAnimationFrame: (fn) => setTimeout(fn, 0),
  cancelAnimationFrame: noop,
  localStorage: globalThis.localStorage,
  sessionStorage: globalThis.sessionStorage,
  document: globalThis.document,
};
globalThis.location = globalThis.window.location;
if (!globalThis.navigator) {
  globalThis.navigator = { clipboard: { writeText: async () => {} }, userAgent: "node-test" };
}
globalThis.fetch = async (url) => {
  const u = String(url || "");
  let body = {};
  if (u.includes("/books/") && !u.includes("/slice")) {
    body = {
      book: {
        id: "book_1",
        title: "凡人修仙传",
        totalRunes: 120000,
        segmentCount: 3,
        structureKind: "chapter",
        segments: [
          { index: 0, title: "第一章 山边小村", startRune: 0, endRune: 4000, runeCount: 4000 },
          { index: 1, title: "第二章 七玄门", startRune: 4000, endRune: 8200, runeCount: 4200 },
          { index: 2, title: "第三章 墨大夫", startRune: 8200, endRune: 12500, runeCount: 4300 },
        ],
      },
    };
  } else if (u.includes("/api/canvas/novel/books")) {
    body = { books: [] };
  } else if (u.includes("/api/canvas/novel/projects/proj_1")) {
    body = {
      project: {
        id: "proj_1",
        title: "凡人修仙传",
        style: "USR-S42A5E3423F",
        bookId: "book_1",
        vault: {
          title: "凡人修仙传",
          style: "USR-S42A5E3423F",
          characters: [{ id: "char_1", name: "韩立", roleTag: "主角", appearance: "皮肤微黑少年" }],
        },
        chapters: [
          {
            id: "seg_1",
            seq: 2,
            segmentIndex: 1,
            storyCore: "三叔一句每月一两银子送韩立走出山村",
            episodes: [{ id: "ep_saved_1", topic: "十岁那年三叔一句每月一两银子，把我送出了山村", imageCount: 8, enabled: true }],
            chapterBible: {
              style: "USR-S42A5E3423F",
              characters: [{ id: "char_1", name: "韩立", roleTag: "主角", appearance: "皮肤微黑少年" }],
            },
          },
        ],
      },
    };
  } else if (u.includes("/api/canvas/novel/projects")) {
    body = { projects: [] };
  } else if (u.includes("/api/canvas/novel/series-overview")) {
    body = { ok: true, book: { id: "book_1", segments: [] }, project: null, episodes: [] };
  }
  return {
    ok: true,
    status: 200,
    headers: { get: () => "application/json" },
    text: async () => JSON.stringify(body),
    json: async () => body,
  };
};

const mod = await import(process.env.NOVEL_PROMO_MOD_URL);
const makeState = (runMode, withBookAndBatch) => {
  const bookNode = {
    id: "nb_1",
    type: "novel_book",
    x: 0, y: 0, w: 360,
    novelTitle: withBookAndBatch ? "凡人修仙传" : "",
    eraSpec: withBookAndBatch ? "架空古风山村与江湖门派" : "",
    bookId: withBookAndBatch ? "book_1" : "",
    bookTotalRunes: withBookAndBatch ? 120000 : 0,
    bookSegmentCount: withBookAndBatch ? 3 : 0,
    bookStructureKind: "chapter",
    sliceStartRune: 0,
    sliceEndRune: withBookAndBatch ? 4000 : 0,
    sliceLabel: withBookAndBatch ? "第一章 山边小村（第 1 章）" : "",
    runMode,
    selectedSegments: runMode === "multi" ? [0, 1] : [],
    projectId: withBookAndBatch ? "proj_1" : "",
  };
  const sourceNode = {
    id: "ns_1",
    type: "novel_source",
    x: 420, y: 0, w: 360,
    novelTitle: bookNode.novelTitle,
    bookId: bookNode.bookId,
    projectId: bookNode.projectId,
    text: withBookAndBatch ? "韩立走在山间小路上，风雪扑面。" : "",
    episodes: withBookAndBatch ? [{ index: 0, topic: "山村风雪", openingHook: "少年离村", imageCount: 8, enabled: true }] : [],
  };
  const bibleNode = {
    id: "nbib_1",
    type: "novel_bible",
    x: 840, y: 0, w: 360,
    novelTitle: bookNode.novelTitle,
    bookId: bookNode.bookId,
    projectId: bookNode.projectId,
    style: "ST-001",
    characters: withBookAndBatch ? [{ id: "char_1", name: "韩立", roleTag: "主角", appearance: "皮肤微黑少年" }] : [],
    props: withBookAndBatch ? [{ id: "prop_1", name: "神秘绿瓶", description: "墨绿细颈小瓶" }] : [],
    scenes: withBookAndBatch ? [{ id: "scene_1", name: "七玄门石阶", description: "青石台阶" }] : [],
  };
  const dirNode = {
    id: "nd_1",
    type: "novel_director",
    x: 1260, y: 0, w: 360,
    style1: "ST-001",
    layout: "SB-002",
    ratio: "3:4",
    batchId: withBookAndBatch ? "xb_hist_001" : "",
  };
  const vidNode = {
    id: "nv_1",
    type: "novel_video",
    x: 1680, y: 0, w: 360,
    audioEngine: "auto",
  };
  return {
    docId: "cv_test_1",
    activeBatchId: dirNode.batchId,
    modelRef: "site:default",
    graph: {
      nodes: [bookNode, sourceNode, bibleNode, dirNode, vidNode],
      edges: [
        { from: "nb_1", to: "ns_1" },
        { from: "ns_1", to: "nbib_1" },
        { from: "nbib_1", to: "nd_1" },
        { from: "nd_1", to: "nv_1" },
      ],
    },
  };
};

for (const [label, runMode, populated] of [
  ["empty-single", "single", false],
  ["bound-book-single-with-batch", "single", true],
  ["bound-book-multi-with-batch", "multi", true],
]) {
  const state = makeState(runMode, populated);
  const ctrl = mod.createNovelPromoController({
    state,
    data: { styles: [{ code: "ST-001", name: "国风手绘" }], layouts: [{ code: "SB-002", name: "四格漫剧" }], models: [] },
    xhsBatch: {
      getBatchDetail: () => ({ id: "xb_hist_001", status: "done", items: [{ id: "it_1", topic: "山村风雪", status: "done", doneImages: 8, imageCount: 8, slides: [] }] }),
      refreshBatchDetail: async () => null,
      renderStyleChip: () => new FakeEl("button"),
      resolveTopicImages: () => [],
      openReviewStudio: noop,
      closeReviewStudio: noop,
      openAutopilotModal: noop,
      startOrSyncBatch: noop,
      pauseBatch: noop,
      resumeBatch: noop,
      startBatch: async () => {},
    },
    renderWorkspace: noop,
    recordEdit: noop,
    saveCanvas: async () => {},
    openCanvasById: async () => true,
    loadTextModels: async () => ({ models: [], defaultModel: "" }),
    getTextModelRef: () => "",
    setTextModelRef: noop,
  });
  const collectText = (node) => {
    if (!node) return "";
    if (typeof node === "string") return node;
    if (Array.isArray(node)) return node.map(collectText).join(" ");
    let out = String(node.textContent || "");
    if (Array.isArray(node.children)) {
      for (const ch of node.children) out += " " + collectText(ch);
    }
    return out;
  };
  const [bk, ns, bib, dir, vid] = state.graph.nodes;
  const runPass = (passTag) => {
    for (const [name, fn] of [
      ["renderNovelBookNodeBody", () => ctrl.renderNovelBookNodeBody(bk)],
      ["renderNovelSourceNodeBody", () => ctrl.renderNovelSourceNodeBody(ns)],
      ["renderNovelBibleNodeBody", () => ctrl.renderNovelBibleNodeBody(bib)],
      ["renderNovelDirectorNodeBody", () => ctrl.renderNovelDirectorNodeBody(dir)],
      ["renderNovelVideoNodeBody", () => ctrl.renderNovelVideoNodeBody(vid)],
      ["getNodeExecutionState", () => state.graph.nodes.map((n) => ctrl.getNodeExecutionState(n))],
      ["getEdgeFlowBadge", () => state.graph.edges.map((e) => ctrl.getEdgeFlowBadge(e))],
    ]) {
      try {
        const out = fn();
        if (!out) throw new Error(name + " returned empty");
        if (label === "bound-book-single-with-batch" && passTag === "hydrated" && name === "renderNovelBookNodeBody") {
          const renderedText = collectText(out);
          if (!renderedText.includes("重新制作")) {
            throw new Error("expected hydrated bound-book single-chapter node with active dNode.batchId to render '🔄 重新制作' button, got: " + renderedText.slice(0, 300));
          }
        }
      } catch (e) {
        console.error("FAILED [" + label + "/" + passTag + "] " + name + ":", e?.stack || e);
        process.exit(1);
      }
    }
  };
  runPass("initial");
  await new Promise((r) => setTimeout(r, 30));
  runPass("hydrated");
}

// Regression test (#404): reopening or mounting a chapter after restart when style is already set
// must STILL fetch project detail and restore persisted chapter decomposition into sNode.episodes!
{
  const state = makeState("single", true);
  const [bk, ns, bib] = state.graph.nodes;
  bk.style = "USR-S42A5E3423F";
  bk.sliceSegmentStart = 1;
  bk.sliceSegmentEnd = 1;
  ns.sliceSegmentStart = 1;
  ns.sliceSegmentEnd = 1;
  ns.episodes = [];
  bib.characters = [];
  bib.props = [];
  bib.scenes = [];
  const ctrl = mod.createNovelPromoController({
    state,
    data: { styles: [{ code: "USR-S42A5E3423F", name: "自定义画风" }], layouts: [{ code: "SB-002", name: "四格漫剧" }], models: [] },
    xhsBatch: {
      getBatchDetail: () => null,
      refreshBatchDetail: async () => null,
      renderStyleChip: () => new FakeEl("button"),
      resolveTopicImages: () => [],
      openReviewStudio: noop,
      closeReviewStudio: noop,
      openAutopilotModal: noop,
      startOrSyncBatch: noop,
      pauseBatch: noop,
      resumeBatch: noop,
      startBatch: async () => {},
    },
    renderWorkspace: noop,
    recordEdit: noop,
    saveCanvas: async () => {},
    openCanvasById: async () => true,
    loadTextModels: async () => ({ models: [], defaultModel: "" }),
    getTextModelRef: () => "",
    setTextModelRef: noop,
  });
  ctrl.syncBookPipelineDownstream();
  await new Promise((r) => setTimeout(r, 40));
  if (!Array.isArray(ns.episodes) || ns.episodes.length !== 1 || !String(ns.episodes[0].topic || "").includes("三叔")) {
    console.error("FAILED [#404] expected syncBookPipelineDownstream to restore persisted chapter episodes after restart, got:", ns.episodes);
    process.exit(1);
  }
}
console.log("ALL_NOVEL_NODE_RENDERERS_OK");
`

	cmd := exec.Command(nodePath, "--input-type=module")
	cmd.Env = append(cmd.Environ(), "NOVEL_PROMO_MOD_URL="+modURL)
	cmd.Stdin = strings.NewReader(script)
	out, runErr := cmd.CombinedOutput()
	if runErr != nil || !strings.Contains(string(out), "ALL_NOVEL_NODE_RENDERERS_OK") {
		t.Fatalf("novel node renderers runtime check failed: %v\noutput:\n%s", runErr, string(out))
	}
}

// TestNovelProjectDeleteAssetAndSwitchStyle verifies permanent asset deletion,
// single-asset ref unbinding, and unconditional style switching + old ref clearing (#402).
func TestNovelProjectDeleteAssetAndSwitchStyle(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:0")
	h := srv.Handler()

	seg0 := 0
	createBody := map[string]any{
		"title":  "凡人修仙传测试",
		"style":  "FA-002",
		"bookId": "book_test_402",
		"vault": map[string]any{
			"title":               "凡人修仙传测试",
			"style":               "FA-002",
			"narratorMode":        "character",
			"narratorCharacterId": "char_drop",
			"characters": []map[string]any{
				{
					"id":           "char_keep",
					"name":         "韩立",
					"roleTag":      "主角",
					"appearance":   "皮肤微黑少年",
					"activeLookId": "look_1",
					"refSpecs":     []map[string]any{{"path": "old_hanli.png", "role": "角色长相"}},
					"looks": []map[string]any{
						{"id": "look_1", "label": "默认常态", "appearance": "粗布短打", "refSpecs": []map[string]any{{"path": "old_hanli.png"}}},
						{"id": "look_2", "label": "七玄门弟子", "appearance": "青袍弟子服", "refSpecs": []map[string]any{{"path": "old_hanli_2.png"}}},
					},
				},
				{
					"id":         "char_drop",
					"name":       "路人甲",
					"roleTag":    "配角",
					"appearance": "灰衣老农",
					"refSpecs":   []map[string]any{{"path": "old_drop.png"}},
				},
			},
			"props": []map[string]any{
				{"id": "prop_1", "name": "神秘绿瓶", "description": "墨绿小瓶", "refSpecs": []map[string]any{{"path": "old_bottle.png"}}},
			},
			"scenes": []map[string]any{
				{
					"id":          "scene_1",
					"name":        "七玄门石阶",
					"description": "青石山道",
					"refSpecs":    []map[string]any{{"path": "old_scene.png"}},
					"variants":    []map[string]any{{"id": "var_1", "label": "雪夜", "refSpecs": []map[string]any{{"path": "old_scene_snow.png"}}}},
				},
			},
		},
		"chapters": []map[string]any{
			{
				"id":                   "seg_0",
				"seq":                  1,
				"segmentIndex":         seg0,
				"activeCharacterIds":   []string{"char_keep", "char_drop"},
				"decomposedCharacters": []string{"韩立", "路人甲"},
				"lookAssignments":      map[string]string{"char_drop": "look_1", "char_keep": "look_1"},
				"lookDirectives":       []map[string]any{{"characterId": "char_drop", "characterName": "路人甲", "outfit": "灰衣"}},
				"chapterBible": map[string]any{
					"style": "FA-002",
					"characters": []map[string]any{
						{"id": "char_keep", "name": "韩立", "refSpecs": []map[string]any{{"path": "old_hanli.png"}}},
						{"id": "char_drop", "name": "路人甲", "refSpecs": []map[string]any{{"path": "old_drop.png"}}},
					},
				},
			},
		},
	}

	rrCreate := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/projects", createBody)
	if rrCreate.Code != http.StatusOK {
		t.Fatalf("create project HTTP %d: %s", rrCreate.Code, rrCreate.Body.String())
	}
	var created struct {
		Project NovelProject `json:"project"`
	}
	if err := json.Unmarshal(rrCreate.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	pid := created.Project.ID

	// 1. Delete "char_drop" permanently from project
	rrDel := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/projects/"+pid+"/delete-asset", map[string]any{
		"kind":  "character",
		"id":    "char_drop",
		"name":  "路人甲",
		"scope": "project",
	})
	if rrDel.Code != http.StatusOK {
		t.Fatalf("delete-asset HTTP %d: %s", rrDel.Code, rrDel.Body.String())
	}
	var delOut struct {
		OK      bool         `json:"ok"`
		Removed bool         `json:"removed"`
		Project NovelProject `json:"project"`
	}
	if err := json.Unmarshal(rrDel.Body.Bytes(), &delOut); err != nil {
		t.Fatal(err)
	}
	if !delOut.OK || !delOut.Removed {
		t.Fatalf("expected removed=true, got %+v", delOut)
	}
	if len(delOut.Project.Vault.Characters) != 1 || delOut.Project.Vault.Characters[0].Name != "韩立" {
		t.Fatalf("deleted character must be gone from Vault, got %+v", delOut.Project.Vault.Characters)
	}
	if delOut.Project.Vault.NarratorCharacterID != "" || delOut.Project.Vault.NarratorMode != "custom" {
		t.Fatalf("expected narrator binding cleared when bound character deleted, got mode=%q id=%q", delOut.Project.Vault.NarratorMode, delOut.Project.Vault.NarratorCharacterID)
	}
	if len(delOut.Project.Chapters) != 1 || len(delOut.Project.Chapters[0].ActiveCharacterIDs) != 1 {
		t.Fatalf("expected chapter activeCharacterIds pruned, got %+v", delOut.Project.Chapters)
	}
	if len(delOut.Project.Chapters[0].LookDirectives) != 0 {
		t.Fatalf("expected chapter lookDirectives pruned, got %+v", delOut.Project.Chapters[0].LookDirectives)
	}

	// 2. Sync chapter again without the deleted character -> must NOT resurrect!
	rrSync := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/projects/"+pid+"/sync-chapter", map[string]any{
		"style": "FA-002",
		"chapter": map[string]any{
			"id":                 "seg_0",
			"seq":                1,
			"segmentIndex":       seg0,
			"activeCharacterIds": []string{"char_keep"},
		},
		"chapterBible": map[string]any{
			"style": "FA-002",
			"characters": []map[string]any{
				{"id": "char_keep", "name": "韩立", "appearance": "皮肤微黑少年"},
			},
		},
	})
	if rrSync.Code != http.StatusOK {
		t.Fatalf("sync-chapter HTTP %d: %s", rrSync.Code, rrSync.Body.String())
	}
	var syncOut struct {
		Project NovelProject `json:"project"`
	}
	if err := json.Unmarshal(rrSync.Body.Bytes(), &syncOut); err != nil {
		t.Fatal(err)
	}
	if len(syncOut.Project.Vault.Characters) != 1 {
		t.Fatalf("deleted character resurrected after sync-chapter: %+v", syncOut.Project.Vault.Characters)
	}

	// 3. Switch art style to AN-008 with clearRefs=true -> must overwrite old FA-002 and wipe all old RefSpecs
	rrSwitch := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/projects/"+pid+"/switch-style", map[string]any{
		"style":     "AN-008",
		"clearRefs": true,
		"scope":     "all",
	})
	if rrSwitch.Code != http.StatusOK {
		t.Fatalf("switch-style HTTP %d: %s", rrSwitch.Code, rrSwitch.Body.String())
	}
	var swOut struct {
		OK           bool         `json:"ok"`
		Style        string       `json:"style"`
		ClearedCount int          `json:"clearedCount"`
		Project      NovelProject `json:"project"`
	}
	if err := json.Unmarshal(rrSwitch.Body.Bytes(), &swOut); err != nil {
		t.Fatal(err)
	}
	if !swOut.OK || swOut.Style != "AN-008" || swOut.Project.Style != "AN-008" || swOut.Project.Vault.Style != "AN-008" {
		t.Fatalf("expected style unconditionally switched to AN-008, got %+v", swOut)
	}
	if swOut.ClearedCount < 4 {
		t.Fatalf("expected old-style refSpecs cleared across chars/looks/props/scenes, got clearedCount=%d", swOut.ClearedCount)
	}
	if len(swOut.Project.Vault.Characters[0].RefSpecs) != 0 {
		t.Fatalf("expected character RefSpecs cleared, got %+v", swOut.Project.Vault.Characters[0].RefSpecs)
	}
	for _, lk := range swOut.Project.Vault.Characters[0].Looks {
		if len(lk.RefSpecs) != 0 {
			t.Fatalf("expected look %q RefSpecs cleared, got %+v", lk.ID, lk.RefSpecs)
		}
	}
	if len(swOut.Project.Vault.Props[0].RefSpecs) != 0 || len(swOut.Project.Vault.Scenes[0].RefSpecs) != 0 {
		t.Fatalf("expected prop/scene RefSpecs cleared")
	}
	if len(swOut.Project.Chapters[0].ChapterBible.Characters[0].RefSpecs) != 0 || swOut.Project.Chapters[0].ChapterBible.Style != "AN-008" {
		t.Fatalf("expected chapterBible style updated and RefSpecs cleared, got %+v", swOut.Project.Chapters[0].ChapterBible)
	}

	// 4. batch-apply with another new style CG-012 must overwrite AN-008 (never locked to old style)
	rrApply := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/bible/batch-apply", map[string]any{
		"projectId": pid,
		"bookId":    "book_test_402",
		"style":     "CG-012",
	})
	if rrApply.Code != http.StatusOK {
		t.Fatalf("batch-apply HTTP %d: %s", rrApply.Code, rrApply.Body.String())
	}
	reloaded, err := srv.loadNovelProject(pid)
	if err != nil {
		t.Fatalf("reload project: %v", err)
	}
	if reloaded.Style != "CG-012" || reloaded.Vault.Style != "CG-012" {
		t.Fatalf("expected batch-apply to honor updated style CG-012, got proj=%q vault=%q", reloaded.Style, reloaded.Vault.Style)
	}
}

// TestNovelAnalyzeTombstonesCameoAndSceneRetention verifies (#403):
// 1. Deleted assets are stored in project tombstones so re-analyzing never resurrects them (until cleared);
// 2. Unfeatured ephemeral background cameos (e.g. sleeping sibling 韩铸) are pruned when absent from episodes;
// 3. Chapter 1 real scenes/props (韩家土屋卧室, 韩家前屋院子, 碎银包) are retained while outer-chapter Vault
//    assets (炼骨崖, 神手谷, 花岗岩练功石室, 神秘小绿瓶) remain strictly filtered out.
func TestNovelAnalyzeTombstonesCameoAndSceneRetention(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:0")
	h := srv.Handler()

	// 1. Delete character -> tombstone recorded -> filterBibleExcludingDeleted blocks resurrection -> clearDeleted unblocks
	rrCreate := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/projects", map[string]any{
		"title":  "凡人修仙传第一章回归测试",
		"style":  "FA-002",
		"bookId": "book_test_403",
		"vault": map[string]any{
			"title": "凡人修仙传第一章回归测试",
			"characters": []map[string]any{
				{"id": "char_1", "name": "韩立", "aliases": []string{"二愣子"}, "scope": "core"},
				{"id": "char_2", "name": "韩父", "aliases": []string{"爹"}, "scope": "arc"},
			},
		},
	})
	if rrCreate.Code != http.StatusOK {
		t.Fatalf("create project HTTP %d: %s", rrCreate.Code, rrCreate.Body.String())
	}
	var created struct {
		Project NovelProject `json:"project"`
	}
	if err := json.Unmarshal(rrCreate.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	pid := created.Project.ID

	rrDel := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/projects/"+pid+"/delete-asset", map[string]any{
		"kind":  "character",
		"id":    "char_2",
		"name":  "韩父",
		"scope": "project",
	})
	if rrDel.Code != http.StatusOK {
		t.Fatalf("delete-asset HTTP %d: %s", rrDel.Code, rrDel.Body.String())
	}
	projAfterDel, err := srv.loadNovelProject(pid)
	if err != nil {
		t.Fatal(err)
	}
	if len(projAfterDel.Vault.Characters) != 1 || projAfterDel.Vault.Characters[0].Name != "韩立" {
		t.Fatalf("expected deleted character 韩父 removed from project vault, got %+v", projAfterDel.Vault.Characters)
	}
	// #709 removed persistent deleted-asset blocklists (tombstones) so direct deletion
	// never leaves stale alias filters that mis-merge or block future scans.
	if len(projAfterDel.DeletedCharacters) != 0 {
		t.Fatalf("expected no persisted DeletedCharacters blocklist after #709, got %+v", projAfterDel.DeletedCharacters)
	}

	reExtracted := &NovelBible{
		Characters: []NovelCharacter{
			{ID: "char_1", Name: "韩立", Scope: "core"},
			{ID: "char_new_hf", Name: "韩父", Aliases: []string{"爹"}, Scope: "arc"},
		},
	}
	inMemTombstone := *projAfterDel
	inMemTombstone.DeletedCharacters = []string{"韩父", "爹"}
	filteredDel := filterBibleExcludingDeleted(&inMemTombstone, reExtracted)
	if len(filteredDel.Characters) != 1 || filteredDel.Characters[0].Name != "韩立" {
		t.Fatalf("expected in-memory filterBibleExcludingDeleted to exclude 韩父, got %+v", filteredDel.Characters)
	}

	// Clear deleted endpoint remains backwards-compatible HTTP 200 no-op
	rrClr := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/projects/"+pid+"/delete-asset", map[string]any{
		"clearDeleted": true,
	})
	if rrClr.Code != http.StatusOK {
		t.Fatalf("clearDeleted HTTP %d: %s", rrClr.Code, rrClr.Body.String())
	}
	projCleared, err := srv.loadNovelProject(pid)
	if err != nil {
		t.Fatal(err)
	}
	if len(projCleared.DeletedCharacters) != 0 {
		t.Fatalf("expected DeletedCharacters empty, got %+v", projCleared.DeletedCharacters)
	}

	// 2. Unfeatured ephemeral cameo (韩铸) pruned when absent from episodesCorpus
	cameoBible := &NovelBible{
		Characters: []NovelCharacter{
			{ID: "char_1", Name: "韩立", Aliases: []string{"二愣子"}, Scope: "core"},
			{ID: "char_2", Name: "三叔", Scope: "core"},
			{ID: "char_12", Name: "韩铸", Aliases: []string{"二哥"}, Scope: "ephemeral"},
		},
	}
	epCorpus := "十岁那年三叔一句每月一两银子，把韩立送出了山村。娘在前屋埋怨，三叔笑着承诺进七玄门。"
	pruned := pruneUnfeaturedEphemeralCharacters(cameoBible, nil, epCorpus)
	if len(pruned.Characters) != 2 {
		t.Fatalf("expected unfeatured ephemeral character 韩铸 pruned, got %+v", pruned.Characters)
	}
	for _, c := range pruned.Characters {
		if c.Name == "韩铸" {
			t.Fatalf("韩铸 should have been pruned from chapter characters")
		}
	}

	// 3. Chapter 1 real scenes & props retained from preVault while outer-chapter scenes/props stay blocked
	ch1Corpus := "第一章 山边小村\n二愣子睁大着双眼，直直望着茅草和烂泥糊成的黑屋顶，身上盖着的旧棉被已呈深黄色。一堵黄泥糊成的土墙裂开细长口子。前屋传来三叔爽朗的笑声，从怀里摸出一小包碎银，说进了七玄门每月有一两银子。"
	preVault := &NovelBible{
		Props: []NovelProp{
			{ID: "prop_1", Name: "碎银包", Description: "粗白布缝的小布包，露出三四块不规整的碎银"},
			{ID: "prop_7", Name: "神秘小绿瓶", Description: "拳头大小细长颈圆瓶，金属质地，浮着墨绿叶状花纹"},
		},
		Scenes: []NovelScene{
			{ID: "scene_1", Name: "韩家土屋卧室", Description: "黄泥糊墙的茅草屋，墙角土墙裂开细长口子，旧木床堆着深黄发霉的旧棉被"},
			{ID: "scene_2", Name: "韩家前屋院子", Description: "黄泥矮院墙围着土院，前屋摆着旧木凳和矮桌"},
			{ID: "scene_6", Name: "炼骨崖", Description: "竹林斜坡向上，三十余丈垂直风化岩壁，十几条打结麻绳垂落"},
			{ID: "scene_7", Name: "神手谷", Description: "四面青翠山壁围成的小谷，左侧药圃成畦药香弥漫"},
			{ID: "scene_12", Name: "花岗岩练功石室", Description: "花岗岩山壁掏空的方室，一块整青石作门，室内一方旧蒲团"},
		},
	}
	scopedAll := &NovelBible{
		Characters: []NovelCharacter{{ID: "char_1", Name: "韩立", Aliases: []string{"二愣子"}, Scope: "core"}},
		Props:      preVault.Props,
		Scenes:     preVault.Scenes,
	}
	filtered := filterScopedBibleByChapterCorpus(preVault, scopedAll, ch1Corpus)
	gotProps := map[string]bool{}
	for _, p := range filtered.Props {
		gotProps[p.Name] = true
	}
	if !gotProps["碎银包"] || gotProps["神秘小绿瓶"] {
		t.Fatalf("unexpected Chapter 1 props retention: %+v", filtered.Props)
	}
	gotScenes := map[string]bool{}
	for _, sc := range filtered.Scenes {
		gotScenes[sc.Name] = true
	}
	if !gotScenes["韩家土屋卧室"] || !gotScenes["韩家前屋院子"] {
		t.Fatalf("expected Chapter 1 real scenes retained, got %+v", filtered.Scenes)
	}
	if gotScenes["炼骨崖"] || gotScenes["神手谷"] || gotScenes["花岗岩练功石室"] {
		t.Fatalf("expected outer-chapter scenes blocked from Chapter 1, got %+v", filtered.Scenes)
	}
}
