package server

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/yang0/handraw-client/internal/appdir"
	"github.com/yang0/handraw-client/internal/promptpacks"
	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/store"
)

func TestPromptPacksHTTPWorkflow(t *testing.T) {
	tmp := t.TempDir()
	appdir.SetRoot(tmp)
	defer appdir.SetRoot("")
	settings.Reset()
	promptpacks.ResetImageBreakers()

	var imgBuf bytes.Buffer
	im := image.NewRGBA(image.Rect(0, 0, 640, 800))
	for y := 0; y < 800; y++ {
		for x := 0; x < 640; x++ {
			im.Set(x, y, color.RGBA{R: 180, G: 120, B: 90, A: 255})
		}
	}
	_ = jpeg.Encode(&imgBuf, im, &jpeg.Options{Quality: 80})

	var remote *httptest.Server
	remote = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/pack.json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"format": 1,
				"kind": "prompt-pack",
				"id": "sample-pack",
				"version": "1.0.0",
				"name": "示例提示词库",
				"author": "tester",
				"imageBaseUrl": "` + remote.URL + `",
				"items": [
					{
						"id": "c1",
						"type": "case",
						"title": "暖纸水彩海报",
						"category": "poster",
						"categoryName": "海报排版",
						"tags": ["海报", "水彩"],
						"prompt": "Hand-drawn poster featuring [SUBJECT] in [COLORS] palette.",
						"image": "img/c1.jpg"
					}
				]
			}`))
		case "/img/c1.jpg":
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write(imgBuf.Bytes())
		default:
			http.NotFound(w, r)
		}
	}))
	defer remote.Close()

	db, err := store.Open(appdir.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	s := New("test")
	s.DB = db
	mux := s.Handler()

	doReq := func(method, target string, payload any) *httptest.ResponseRecorder {
		var body bytes.Buffer
		if payload != nil {
			_ = json.NewEncoder(&body).Encode(payload)
		}
		req := httptest.NewRequest(method, target, &body)
		req.Host = "127.0.0.1"
		req.Header.Set("X-Handraw-Token", s.Token)
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, req)
		return rr
	}

	// 1. Install pack from URL
	rr := doReq(http.MethodPost, "/api/prompt-packs/market/install", map[string]any{
		"url": remote.URL + "/pack.json",
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("install failed: %d %s", rr.Code, rr.Body.String())
	}

	// 2. Query paginated items
	rr = doReq(http.MethodGet, "/api/prompt-packs/items?pack=sample-pack&q=水彩", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("query items failed: %d %s", rr.Code, rr.Body.String())
	}
	var qResp promptpacks.QueryResult
	if err := json.Unmarshal(rr.Body.Bytes(), &qResp); err != nil || qResp.Total != 1 {
		t.Fatalf("unexpected query resp: %s", rr.Body.String())
	}
	if qResp.Items[0].SlotCount != 2 {
		t.Fatalf("expected 2 auto slots, got %d", qResp.Items[0].SlotCount)
	}

	// 3. Toggle favorite
	rr = doReq(http.MethodPost, "/api/prompt-packs/sample-pack/items/c1/favorite", map[string]any{})
	if rr.Code != http.StatusOK {
		t.Fatalf("favorite failed: %d %s", rr.Code, rr.Body.String())
	}

	// 4. Fetch thumbnail image (caches locally)
	rr = doReq(http.MethodGet, "/api/prompt-packs/sample-pack/items/c1/image?size=thumb", nil)
	if rr.Code != http.StatusOK || rr.Body.Len() == 0 {
		t.Fatalf("thumb image failed: %d len=%d", rr.Code, rr.Body.Len())
	}

	// 5. Save to personal inspiration vault
	rr = doReq(http.MethodPost, "/api/prompt-packs/sample-pack/items/c1/save-to-vault", map[string]any{"folder": "海报排版"})
	if rr.Code != http.StatusOK {
		t.Fatalf("save-to-vault failed: %d %s", rr.Code, rr.Body.String())
	}
	docs, err := db.ListDocs("inspiration", false)
	if err != nil || len(docs) != 1 {
		t.Fatalf("expected 1 saved inspiration doc, got %d err=%v", len(docs), err)
	}

	// 6. Clear cache & uninstall
	rr = doReq(http.MethodPost, "/api/prompt-packs/sample-pack/cache/clear", map[string]any{})
	if rr.Code != http.StatusOK {
		t.Fatalf("clear cache failed: %d %s", rr.Code, rr.Body.String())
	}
	rr = doReq(http.MethodPost, "/api/prompt-packs/market/sample-pack/uninstall", map[string]any{"purgeCache": true})
	if rr.Code != http.StatusOK {
		t.Fatalf("uninstall failed: %d %s", rr.Code, rr.Body.String())
	}
}

func TestPromptPacksQueryModelAndFacetsHTTP(t *testing.T) {
	tmp := t.TempDir()
	appdir.SetRoot(tmp)
	defer appdir.SetRoot("")
	settings.Reset()
	promptpacks.ResetImageBreakers()

	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"format": 1,
			"kind": "prompt-pack",
			"id": "facet-http-pack",
			"version": "1.0.0",
			"name": "多模型图词库",
			"items": [
				{
					"id": "m1",
					"type": "case",
					"title": "圣诞拍立得拼贴",
					"category": "edit",
					"categoryName": "修图编辑",
					"modelHint": "ChatGPT",
					"tags": ["OpenNana", "9宫格"],
					"prompt": "Polaroid collage"
				},
				{
					"id": "m2",
					"type": "case",
					"title": "咖啡品牌主视觉",
					"category": "product",
					"categoryName": "产品电商",
					"modelHint": "Nano Banana Pro",
					"tags": ["OpenNana", "电商海报"],
					"prompt": "Coffee hero visual"
				},
				{
					"id": "m3",
					"type": "case",
					"title": "水墨江南夜景",
					"category": "illustration",
					"categoryName": "插画艺术",
					"modelHint": "SeeDream",
					"tags": ["国风"],
					"prompt": "Ink painting night town"
				}
			]
		}`))
	}))
	defer remote.Close()

	db, err := store.Open(appdir.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	s := New("test")
	s.DB = db
	mux := s.Handler()

	doReq := func(method, target string, payload any) *httptest.ResponseRecorder {
		var body bytes.Buffer
		if payload != nil {
			_ = json.NewEncoder(&body).Encode(payload)
		}
		req := httptest.NewRequest(method, target, &body)
		req.Host = "127.0.0.1"
		req.Header.Set("X-Handraw-Token", s.Token)
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, req)
		return rr
	}

	rr := doReq(http.MethodPost, "/api/prompt-packs/market/install", map[string]any{
		"url": remote.URL + "/facet-http-pack.json",
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("install failed: %d %s", rr.Code, rr.Body.String())
	}

	// 1. Model query param passthrough (case-insensitive)
	rr = doReq(http.MethodGet, "/api/prompt-packs/items?pack=facet-http-pack&model=nano+banana+pro", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("model query failed: %d %s", rr.Code, rr.Body.String())
	}
	var qResp promptpacks.QueryResult
	if err := json.Unmarshal(rr.Body.Bytes(), &qResp); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if qResp.Total != 1 || len(qResp.Items) != 1 || qResp.Items[0].ID != "m2" {
		t.Fatalf("expected only m2 for model=nano banana pro, got %+v", qResp)
	}
	if len(qResp.Models) != 3 {
		t.Fatalf("expected 3 models in facet response, got %+v", qResp.Models)
	}
	if len(qResp.TopTags) != 2 {
		t.Fatalf("expected 2 scoped topTags under Nano Banana Pro, got %+v", qResp.TopTags)
	}

	// 2. Keyword query hitting ModelHint
	rr = doReq(http.MethodGet, "/api/prompt-packs/items?pack=facet-http-pack&q=seedream", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("keyword model search failed: %d %s", rr.Code, rr.Body.String())
	}
	qResp = promptpacks.QueryResult{}
	if err := json.Unmarshal(rr.Body.Bytes(), &qResp); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if qResp.Total != 1 || qResp.Items[0].ID != "m3" {
		t.Fatalf("expected m3 for q=seedream, got %+v", qResp)
	}

	// 3. Combined model + tag drill-down
	rr = doReq(http.MethodGet, "/api/prompt-packs/items?pack=facet-http-pack&model=chatgpt&tag=opennana", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("combined model+tag query failed: %d %s", rr.Code, rr.Body.String())
	}
	qResp = promptpacks.QueryResult{}
	if err := json.Unmarshal(rr.Body.Bytes(), &qResp); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if qResp.Total != 1 || qResp.Items[0].ID != "m1" {
		t.Fatalf("expected m1 for model=chatgpt&tag=opennana, got %+v", qResp)
	}
}

func TestPromptPacksSensitiveFilterHTTP(t *testing.T) {
	tmp := t.TempDir()
	appdir.SetRoot(tmp)
	defer appdir.SetRoot("")
	settings.Reset()
	promptpacks.ResetImageBreakers()

	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"format": 1,
			"kind": "prompt-pack",
			"id": "pg-sfw-test",
			"version": "1.0.0",
			"name": "测试提示词档案",
			"categories": [
				{"id": "product", "name": "产品电商"},
				{"id": "sexy", "name": "性感写真"}
			],
			"items": [
				{
					"id": "safe-1",
					"type": "case",
					"title": "夏日气泡水海报",
					"category": "product",
					"categoryName": "产品电商",
					"modelHint": "ChatGPT",
					"tags": ["饮品", "海报"],
					"prompt": "Summer soda poster"
				},
				{
					"id": "sens-1",
					"type": "case",
					"title": "海边胶片人像",
					"category": "sexy",
					"categoryName": "性感写真",
					"modelHint": "AdultModelX",
					"tags": ["敏感专属标签"],
					"prompt": "Seaside film portrait"
				}
			]
		}`))
	}))
	defer remote.Close()

	db, err := store.Open(appdir.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	s := New("test")
	s.DB = db
	mux := s.Handler()

	doReq := func(method, target string, payload any) *httptest.ResponseRecorder {
		var body bytes.Buffer
		if payload != nil {
			_ = json.NewEncoder(&body).Encode(payload)
		}
		req := httptest.NewRequest(method, target, &body)
		req.Host = "127.0.0.1"
		req.Header.Set("X-Handraw-Token", s.Token)
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, req)
		return rr
	}

	rr := doReq(http.MethodPost, "/api/prompt-packs/market/install", map[string]any{
		"url": remote.URL + "/pg-sfw-test.json",
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("install failed: %d %s", rr.Code, rr.Body.String())
	}

	// 1. Default GET /api/prompt-packs hides sensitive count/category and reports hiddenSensitiveCount.
	rr = doReq(http.MethodGet, "/api/prompt-packs", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("list packs failed: %d %s", rr.Code, rr.Body.String())
	}
	var listResp struct {
		Packs                []promptpacks.PackMeta `json:"packs"`
		TotalItems           int                    `json:"totalItems"`
		HiddenSensitiveCount int                    `json:"hiddenSensitiveCount"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("unmarshal list resp failed: %v", err)
	}
	if listResp.TotalItems != 1 || listResp.HiddenSensitiveCount != 1 || len(listResp.Packs) != 1 || listResp.Packs[0].Count != 1 || len(listResp.Packs[0].Categories) != 1 {
		t.Fatalf("expected default list packs total=1 hidden=1 safe categories=1, got %+v", listResp)
	}

	// 2. Default GET /api/prompt-packs/items hides sensitive item & facets.
	rr = doReq(http.MethodGet, "/api/prompt-packs/items?pack=pg-sfw-test", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("default items query failed: %d %s", rr.Code, rr.Body.String())
	}
	var qSafe promptpacks.QueryResult
	if err := json.Unmarshal(rr.Body.Bytes(), &qSafe); err != nil {
		t.Fatalf("unmarshal safe query failed: %v", err)
	}
	if qSafe.Total != 1 || len(qSafe.Items) != 1 || qSafe.Items[0].ID != "safe-1" || qSafe.HiddenSensitiveCount != 1 {
		t.Fatalf("expected 1 safe item & hiddenSensitiveCount=1, got %+v", qSafe)
	}
	if len(qSafe.Categories) != 1 || qSafe.Categories[0].ID != "product" {
		t.Fatalf("expected only product category by default, got %+v", qSafe.Categories)
	}
	if len(qSafe.Models) != 1 || qSafe.Models[0].Name != "ChatGPT" {
		t.Fatalf("expected only safe model facet by default, got %+v", qSafe.Models)
	}

	// 3. Opt-in with includeSensitive=1 and includeSensitive=true restores sensitive items & facets.
	for _, flag := range []string{"1", "true"} {
		rr = doReq(http.MethodGet, "/api/prompt-packs/items?pack=pg-sfw-test&includeSensitive="+flag, nil)
		if rr.Code != http.StatusOK {
			t.Fatalf("includeSensitive=%s query failed: %d %s", flag, rr.Code, rr.Body.String())
		}
		var qFull promptpacks.QueryResult
		if err := json.Unmarshal(rr.Body.Bytes(), &qFull); err != nil {
			t.Fatalf("unmarshal opt-in query failed: %v", err)
		}
		if qFull.Total != 2 || len(qFull.Items) != 2 || qFull.HiddenSensitiveCount != 0 {
			t.Fatalf("includeSensitive=%s: expected total=2 hidden=0, got %+v", flag, qFull)
		}
		if len(qFull.Categories) != 2 || len(qFull.Models) != 2 {
			t.Fatalf("includeSensitive=%s: expected 2 categories & 2 models, got cats=%+v models=%+v", flag, qFull.Categories, qFull.Models)
		}
	}

	// 4. GET /api/prompt-packs?includeSensitive=1 includes sensitive items in pack totals.
	rr = doReq(http.MethodGet, "/api/prompt-packs?includeSensitive=1", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("list packs includeSensitive=1 failed: %d %s", rr.Code, rr.Body.String())
	}
	listResp = struct {
		Packs                []promptpacks.PackMeta `json:"packs"`
		TotalItems           int                    `json:"totalItems"`
		HiddenSensitiveCount int                    `json:"hiddenSensitiveCount"`
	}{}
	if err := json.Unmarshal(rr.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("unmarshal opt-in list resp failed: %v", err)
	}
	if listResp.TotalItems != 2 || listResp.HiddenSensitiveCount != 0 || len(listResp.Packs[0].Categories) != 2 {
		t.Fatalf("expected opt-in list packs total=2 hidden=0 categories=2, got %+v", listResp)
	}
}
