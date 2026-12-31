package server

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yang0/handraw-client/internal/appdir"
	"github.com/yang0/handraw-client/internal/galleries"
)

func buildTestGalleryZip(t *testing.T, id, itemID string, imgBytes []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	manifest, _ := json.Marshal(map[string]any{
		"id":          id,
		"name":        "离线贴纸包",
		"description": "ZIP 本地离线图库测试",
		"items": []map[string]any{
			{"id": itemID, "name": "手绘小茶杯", "category": "props", "image": "images/cup.png"},
		},
	})
	f1, _ := zw.Create("pkg/gallery.json")
	_, _ = f1.Write(manifest)
	f2, _ := zw.Create("pkg/images/cup.png")
	_, _ = f2.Write(imgBytes)
	_ = zw.Close()
	return buf.Bytes()
}

func TestGalleryMarketSourcesJSONZipAndDirectInstall(t *testing.T) {
	galleries.ClearMarketCache()
	t.Cleanup(galleries.ClearMarketCache)

	pngBytes := tinyPNG(t)
	zipBytes := buildTestGalleryZip(t, "zip-stickers", "ST-01", pngBytes)

	var srvURL string
	mockMarket := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/index.json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"format": 1,
				"title": {"zh": "社区示例图库市场"},
				"galleries": [
					{
						"id": "demo-hairs",
						"version": "1.2.0",
						"name": "社区发型图鉴",
						"badge": "1 款示例",
						"description": "声明式 JSON 图库插件测试",
						"author": "tester",
						"license": "MIT",
						"categories": ["portrait"],
						"source": {"type": "json", "url": "` + srvURL + `/packs/hairs.json"}
					},
					{
						"id": "zip-stickers",
						"version": "0.9.0",
						"name": "离线贴纸包",
						"categories": ["scene"],
						"source": {"type": "zip", "url": "` + srvURL + `/packs/stickers.zip"}
					}
				]
			}`))
		case "/packs/hairs.json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"id": "demo-hairs",
				"name": "社区发型图鉴",
				"items": [
					{"id": "H-01", "name": "蓬松丸子头", "category": "updo", "remoteImage": "img/h01.png"}
				]
			}`))
		case "/packs/img/h01.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes)
		case "/packs/stickers.zip":
			w.Header().Set("Content-Type", "application/zip")
			_, _ = w.Write(zipBytes)
		case "/packs/evil-builtin.json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id": "styles", "name": "覆盖内置", "items": []}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockMarket.Close()
	srvURL = mockMarket.URL

	srv, _ := setupTestServer(t, "")
	h := srv.Handler()

	// 1. Official market source cannot be deleted.
	if rr := doReq(t, h, srv.Token, "DELETE", "/api/galleries/market/sources/handraw-galleries-official", nil); rr.Code != 400 {
		t.Fatalf("expected 400 deleting official gallery market source, got %d %s", rr.Code, rr.Body.String())
	}

	// 2. Add custom Format 1 gallery market source.
	rrAdd := doReq(t, h, srv.Token, "POST", "/api/galleries/market/sources", map[string]any{
		"url": mockMarket.URL + "/index.json",
	})
	if rrAdd.Code != 200 {
		t.Fatalf("POST /api/galleries/market/sources failed: %d %s", rrAdd.Code, rrAdd.Body.String())
	}
	var addOut struct {
		OK bool   `json:"ok"`
		ID string `json:"id"`
	}
	_ = json.Unmarshal(rrAdd.Body.Bytes(), &addOut)
	if !addOut.OK || addOut.ID == "" {
		t.Fatalf("unexpected add source response: %s", rrAdd.Body.String())
	}
	if !strings.Contains(rrAdd.Body.String(), `"demo-hairs"`) || !strings.Contains(rrAdd.Body.String(), `"zip-stickers"`) {
		t.Fatalf("expected custom market packs in response: %s", rrAdd.Body.String())
	}

	// 3. Install declarative JSON gallery plugin from market and fetch on-demand cached image.
	rrInstJSON := doReq(t, h, srv.Token, "POST", "/api/galleries/market/install", map[string]any{
		"id": "demo-hairs",
	})
	if rrInstJSON.Code != 200 {
		t.Fatalf("install demo-hairs failed: %d %s", rrInstJSON.Code, rrInstJSON.Body.String())
	}
	rrImgJSON := doReq(t, h, srv.Token, "GET", "/api/galleries/demo-hairs/items/H-01/image", nil)
	if rrImgJSON.Code != 200 || rrImgJSON.Body.Len() != len(pngBytes) {
		t.Fatalf("GET demo-hairs image failed: %d len=%d", rrImgJSON.Code, rrImgJSON.Body.Len())
	}

	// 4. Install ZIP offline gallery plugin from market and verify local unpacked image works.
	rrInstZip := doReq(t, h, srv.Token, "POST", "/api/galleries/market/install", map[string]any{
		"id": "zip-stickers",
	})
	if rrInstZip.Code != 200 {
		t.Fatalf("install zip-stickers failed: %d %s", rrInstZip.Code, rrInstZip.Body.String())
	}
	rrImgZip := doReq(t, h, srv.Token, "GET", "/api/galleries/zip-stickers/items/ST-01/image", nil)
	if rrImgZip.Code != 200 || rrImgZip.Body.Len() != len(pngBytes) {
		t.Fatalf("GET zip-stickers offline image failed: %d len=%d", rrImgZip.Code, rrImgZip.Body.Len())
	}

	// 5. Direct URL install rejects overwriting core built-in gallery ("styles").
	if rrEvil := doReq(t, h, srv.Token, "POST", "/api/galleries/market/install", map[string]any{
		"url": mockMarket.URL + "/packs/evil-builtin.json",
	}); rrEvil.Code != 400 {
		t.Fatalf("expected 400 attempting to overwrite built-in gallery via direct URL, got %d", rrEvil.Code)
	}

	// 6. Direct URL install succeeds for a standalone custom gallery.
	rrDirect := doReq(t, h, srv.Token, "POST", "/api/galleries/market/install", map[string]any{
		"url": mockMarket.URL + "/packs/hairs.json",
		"id":  "direct-hairs",
	})
	if rrDirect.Code != 200 || !strings.Contains(rrDirect.Body.String(), `"direct-hairs"`) {
		t.Fatalf("direct URL install failed: %d %s", rrDirect.Code, rrDirect.Body.String())
	}

	// 7. Uninstall ZIP & JSON plugins cleans up manifests, unpacked dir, and image cache.
	if rrUn1 := doReq(t, h, srv.Token, "POST", "/api/galleries/market/zip-stickers/uninstall", map[string]any{"purgeCache": true}); rrUn1.Code != 200 {
		t.Fatalf("uninstall zip-stickers failed: %d %s", rrUn1.Code, rrUn1.Body.String())
	}
	if _, err := os.Stat(filepath.Join(appdir.Galleries(), "zip-stickers")); !os.IsNotExist(err) {
		t.Fatalf("expected unpacked zip-stickers folder to be removed")
	}
	if rrUn2 := doReq(t, h, srv.Token, "POST", "/api/galleries/market/demo-hairs/uninstall", map[string]any{"purgeCache": true}); rrUn2.Code != 200 {
		t.Fatalf("uninstall demo-hairs failed: %d %s", rrUn2.Code, rrUn2.Body.String())
	}
	if _, err := os.Stat(filepath.Join(appdir.Galleries(), "cache", "demo-hairs")); !os.IsNotExist(err) {
		t.Fatalf("expected demo-hairs image cache dir to be purged")
	}

	// 8. Remove custom market source cleanly.
	if rrDelSrc := doReq(t, h, srv.Token, "DELETE", "/api/galleries/market/sources/"+addOut.ID, nil); rrDelSrc.Code != 200 {
		t.Fatalf("DELETE custom gallery market source failed: %d %s", rrDelSrc.Code, rrDelSrc.Body.String())
	}
}

func TestGalleryFormat1ImageMirrorsFailoverAndVariants(t *testing.T) {
	srv, _ := setupTestServer(t, "")
	h := srv.Handler()
	galleries.ClearMarketCache()
	t.Cleanup(galleries.ClearMarketCache)

	pngBytes := tinyPNG(t)

	var atomGitHits, githubHits int
	mockHost := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/atomgit/poses.json":
			// Simulate AtomGit returning 451 / error on manifest so installer falls back to GitHub.
			w.WriteHeader(http.StatusUnavailableForLegalReasons)
			_, _ = w.Write([]byte("blocked"))
		case "/github/poses.json":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"format":       1,
				"id":           "std-poses",
				"version":      "1.2.0",
				"name":         "标准多视角姿势",
				"author":       "Tester",
				"license":      "MIT",
				"multiVariant": true,
				"imageMirrors": map[string]string{
					"atomgit": "http://" + r.Host + "/atomgit-img/",
					"github":  "http://" + r.Host + "/github-img/",
				},
				"items": []map[string]any{
					{
						"id":          "P01",
						"name":        "回眸站姿",
						"category":    "standing",
						"remoteThumb": "thumbs/p01_front.png",
						"remoteImage": "full/p01_front.png",
						"variants": []map[string]any{
							{"key": "front", "label": "正面", "remoteThumb": "thumbs/p01_front.png", "remoteImage": "full/p01_front.png"},
							{"key": "side", "label": "侧面", "remoteThumb": "thumbs/p01_side.png", "remoteImage": "full/p01_side.png"},
						},
					},
				},
			})
		case "/atomgit-img/full/p01_side.png":
			atomGitHits++
			// Primary AtomGit image mirror fails; generic imageMirrors must fail over to GitHub!
			w.WriteHeader(http.StatusBadGateway)
		case "/github-img/full/p01_side.png":
			githubHits++
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes)
		case "/index.json":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"format": 1,
				"title":  map[string]string{"zh": "镜像容错测试市场"},
				"galleries": []map[string]any{
					{
						"id":           "std-poses",
						"version":      "1.2.0",
						"name":         "标准多视角姿势",
						"author":       "Tester",
						"license":      "MIT",
						"categories":   []string{"pose"},
						"multiVariant": true,
						"source": map[string]any{
							"type": "json",
							"url":  "http://" + r.Host + "/github/poses.json",
							"mirrors": map[string]string{
								"atomgit": "http://" + r.Host + "/atomgit/poses.json",
								"github":  "http://" + r.Host + "/github/poses.json",
							},
						},
					},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockHost.Close()

	// Subscribe test market & install with preferred mirror="atomgit" (which fails over to github for poses.json).
	if rr := doReq(t, h, srv.Token, "POST", "/api/galleries/market/sources", map[string]any{
		"url": mockHost.URL + "/index.json",
	}); rr.Code != 200 {
		t.Fatalf("add market source failed: %d %s", rr.Code, rr.Body.String())
	}
	if rr := doReq(t, h, srv.Token, "POST", "/api/galleries/market/install", map[string]any{
		"id":     "std-poses",
		"mirror": "atomgit",
	}); rr.Code != 200 {
		t.Fatalf("install std-poses failed: %d %s", rr.Code, rr.Body.String())
	}

	// Fetch variant="side" full image: must try atomgit-img first and fail over automatically to github-img.
	rrImg := doReq(t, h, srv.Token, "GET", "/api/galleries/std-poses/items/P01/image?variant=side", nil)
	if rrImg.Code != 200 || rrImg.Body.Len() != len(pngBytes) {
		t.Fatalf("expected multi-mirror failover image 200 len=%d, got %d len=%d", len(pngBytes), rrImg.Code, rrImg.Body.Len())
	}
	if atomGitHits == 0 || githubHits == 0 {
		t.Fatalf("expected failover sequence atomgit->github, got atomGitHits=%d githubHits=%d", atomGitHits, githubHits)
	}
}

func TestGalleryManualInstallLocalDirZipAndJSON(t *testing.T) {
	galleries.ClearMarketCache()
	t.Cleanup(galleries.ClearMarketCache)

	pngBytes := tinyPNG(t)
	srv, _ := setupTestServer(t, "")
	h := srv.Handler()

	// 1. Local directory with gallery.json + local image asset.
	localDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(localDir, "images"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(localDir, "images", "tea.png"), pngBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	manifestBytes, _ := json.Marshal(map[string]any{
		"id":          "local-tea",
		"name":        "本地茶具图库",
		"description": "本地目录手动安装测试",
		"items": []map[string]any{
			{"id": "T-01", "name": "青瓷茶盏", "category": "props", "image": "images/tea.png"},
		},
	})
	if err := os.WriteFile(filepath.Join(localDir, "gallery.json"), manifestBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	rrDir := doReq(t, h, srv.Token, "POST", "/api/galleries/market/install", map[string]any{
		"source": localDir,
	})
	if rrDir.Code != 200 || !strings.Contains(rrDir.Body.String(), `"local-tea"`) || !strings.Contains(rrDir.Body.String(), `"手动安装"`) {
		t.Fatalf("manual local dir install failed: %d %s", rrDir.Code, rrDir.Body.String())
	}
	rrImgDir := doReq(t, h, srv.Token, "GET", "/api/galleries/local-tea/items/T-01/image", nil)
	if rrImgDir.Code != 200 || rrImgDir.Body.Len() != len(pngBytes) {
		t.Fatalf("GET local-tea image failed: %d len=%d", rrImgDir.Code, rrImgDir.Body.Len())
	}

	// 2. Local .zip file via `source`.
	zipPath := filepath.Join(t.TempDir(), "stickers.zip")
	if err := os.WriteFile(zipPath, buildTestGalleryZip(t, "local-zip-pack", "LZ-01", pngBytes), 0o644); err != nil {
		t.Fatal(err)
	}
	rrZip := doReq(t, h, srv.Token, "POST", "/api/galleries/market/install", map[string]any{
		"source": zipPath,
	})
	if rrZip.Code != 200 || !strings.Contains(rrZip.Body.String(), `"local-zip-pack"`) {
		t.Fatalf("manual local zip install failed: %d %s", rrZip.Code, rrZip.Body.String())
	}
	rrImgZip := doReq(t, h, srv.Token, "GET", "/api/galleries/local-zip-pack/items/LZ-01/image", nil)
	if rrImgZip.Code != 200 || rrImgZip.Body.Len() != len(pngBytes) {
		t.Fatalf("GET local-zip-pack image failed: %d len=%d", rrImgZip.Code, rrImgZip.Body.Len())
	}

	// 3. Local gallery.json path (auto-resolves sibling images in parent folder) with custom id override.
	rrJSON := doReq(t, h, srv.Token, "POST", "/api/galleries/market/install", map[string]any{
		"source": filepath.Join(localDir, "gallery.json"),
		"id":     "local-tea-copy",
	})
	if rrJSON.Code != 200 || !strings.Contains(rrJSON.Body.String(), `"local-tea-copy"`) {
		t.Fatalf("manual local json install failed: %d %s", rrJSON.Code, rrJSON.Body.String())
	}
	rrImgCopy := doReq(t, h, srv.Token, "GET", "/api/galleries/local-tea-copy/items/T-01/image", nil)
	if rrImgCopy.Code != 200 || rrImgCopy.Body.Len() != len(pngBytes) {
		t.Fatalf("GET local-tea-copy image failed: %d len=%d", rrImgCopy.Code, rrImgCopy.Body.Len())
	}
}

func TestWorkbenchPluginManualInstallWithEnable(t *testing.T) {
	srv, _ := setupTestServer(t, "")
	h := srv.Handler()

	plugDir := t.TempDir()
	manifest := `{"name":"manual-demo","version":"1.0.0","description":"test","handraw":{"id":"manual-demo","name":"手动安装测试插件","entry":"index.html"}}`
	if err := os.WriteFile(filepath.Join(plugDir, "package.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(plugDir, "index.html"), []byte("<h1>hello</h1>"), 0o644); err != nil {
		t.Fatal(err)
	}

	rr := doReq(t, h, srv.Token, "POST", "/api/plugins/install", map[string]any{
		"source": plugDir,
		"enable": true,
	})
	if rr.Code != 200 {
		t.Fatalf("POST /api/plugins/install with enable=true failed: %d %s", rr.Code, rr.Body.String())
	}
	var out struct {
		Plugin struct {
			ID      string `json:"id"`
			Enabled bool   `json:"enabled"`
		} `json:"plugin"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Plugin.ID != "manual-demo" || !out.Plugin.Enabled {
		t.Fatalf("expected manual-demo installed and enabled, got %+v", out.Plugin)
	}
}

func TestGallerySensitiveFilterAndAttributionHTTP(t *testing.T) {
	galleries.ClearMarketCache()
	t.Cleanup(galleries.ClearMarketCache)

	srv, _ := setupTestServer(t, "")
	h := srv.Handler()

	var srvURL string
	mockMarket := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/index.json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"format": 1,
				"title": {"zh": "敏感筛选测试市场"},
				"galleries": [
					{
						"id": "sens-gallery",
						"version": "1.0.0",
						"name": "分级测试图库",
						"author": "Tester",
						"attribution": "Source credit: Tester (CC-BY-4.0)",
						"license": "CC-BY-4.0",
						"categories": ["pose"],
						"source": {"type": "json", "url": "` + srvURL + `/sens.json"}
					}
				]
			}`))
		case "/sens.json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"format": 1,
				"id": "sens-gallery",
				"name": "分级测试图库",
				"items": [
					{"id": "ok-1", "name": "日常站姿", "category": "daily", "remoteImage": "https://example.com/ok1.png"},
					{"id": "ok-var", "name": "混合视角", "category": "daily", "remoteImage": "https://example.com/v1.png", "variants": [
						{"key": "front", "label": "正面", "remoteImage": "https://example.com/v1.png", "sensitive": true},
						{"key": "side", "label": "侧面", "remoteImage": "https://example.com/v2.png"}
					]},
					{"id": "sens-1", "name": "敏感姿态", "category": "restricted", "sensitive": true, "remoteImage": "https://example.com/s1.png"}
				]
			}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockMarket.Close()
	srvURL = mockMarket.URL

	// 1. Add market source and install pack; attribution from index flows into manifest.
	if rr := doReq(t, h, srv.Token, "POST", "/api/galleries/market/sources", map[string]any{
		"url": mockMarket.URL + "/index.json",
	}); rr.Code != 200 {
		t.Fatalf("add market source failed: %d %s", rr.Code, rr.Body.String())
	}
	if rr := doReq(t, h, srv.Token, "POST", "/api/galleries/market/install", map[string]any{
		"id": "sens-gallery",
	}); rr.Code != 200 {
		t.Fatalf("install sens-gallery failed: %d %s", rr.Code, rr.Body.String())
	}

	// 2. Default GET /api/galleries hides sensitive item & category and surfaces attribution.
	rrList := doReq(t, h, srv.Token, "GET", "/api/galleries", nil)
	if rrList.Code != 200 {
		t.Fatalf("GET /api/galleries failed: %d %s", rrList.Code, rrList.Body.String())
	}
	var listResp struct {
		Galleries []galleries.Meta `json:"galleries"`
	}
	if err := json.Unmarshal(rrList.Body.Bytes(), &listResp); err != nil {
		t.Fatal(err)
	}
	var found *galleries.Meta
	for i := range listResp.Galleries {
		if listResp.Galleries[i].ID == "sens-gallery" {
			found = &listResp.Galleries[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("sens-gallery missing in /api/galleries")
	}
	if found.Count != 2 || found.HiddenSensitiveCount != 1 || found.HiddenSensitiveVariantCount != 1 {
		t.Fatalf("unexpected default gallery meta: %+v", *found)
	}
	if found.Attribution != "Source credit: Tester (CC-BY-4.0)" {
		t.Fatalf("expected attribution propagated from market index, got %q", found.Attribution)
	}
	if len(found.Categories) != 1 || found.Categories[0].ID != "daily" {
		t.Fatalf("expected restricted category excluded by default, got %+v", found.Categories)
	}

	// 3. Default GET /api/galleries/sens-gallery/items excludes sensitive items & variants.
	rrSafe := doReq(t, h, srv.Token, "GET", "/api/galleries/sens-gallery/items", nil)
	if rrSafe.Code != 200 {
		t.Fatalf("GET items failed: %d %s", rrSafe.Code, rrSafe.Body.String())
	}
	var safeResp struct {
		Items                       []galleries.Item `json:"items"`
		Total                       int              `json:"total"`
		HiddenSensitiveCount        int              `json:"hiddenSensitiveCount"`
		HiddenSensitiveVariantCount int              `json:"hiddenSensitiveVariantCount"`
		Attribution                 string           `json:"attribution"`
	}
	if err := json.Unmarshal(rrSafe.Body.Bytes(), &safeResp); err != nil {
		t.Fatal(err)
	}
	if safeResp.Total != 2 || len(safeResp.Items) != 2 || safeResp.HiddenSensitiveCount != 1 || safeResp.HiddenSensitiveVariantCount != 1 {
		t.Fatalf("unexpected safe items response: %+v", safeResp)
	}
	if safeResp.Attribution != "Source credit: Tester (CC-BY-4.0)" {
		t.Fatalf("expected attribution on /items, got %q", safeResp.Attribution)
	}
	if len(safeResp.Items[1].Variants) != 1 || safeResp.Items[1].Variants[0].Key != "side" {
		t.Fatalf("expected sensitive variant stripped, got %+v", safeResp.Items[1].Variants)
	}

	// 4. Opt-in via includeSensitive=true and include_sensitive=1 restores all items & variants.
	for _, qs := range []string{"includeSensitive=true", "includeSensitive=1", "include_sensitive=1"} {
		rrOpt := doReq(t, h, srv.Token, "GET", "/api/galleries/sens-gallery/items?"+qs, nil)
		if rrOpt.Code != 200 {
			t.Fatalf("GET items %s failed: %d %s", qs, rrOpt.Code, rrOpt.Body.String())
		}
		var optResp struct {
			Items                []galleries.Item `json:"items"`
			Total                int              `json:"total"`
			HiddenSensitiveCount int              `json:"hiddenSensitiveCount"`
		}
		if err := json.Unmarshal(rrOpt.Body.Bytes(), &optResp); err != nil {
			t.Fatal(err)
		}
		if optResp.Total != 3 || len(optResp.Items) != 3 || optResp.HiddenSensitiveCount != 0 {
			t.Fatalf("%s: expected 3 items and hiddenSensitiveCount=0, got %+v", qs, optResp)
		}
		if len(optResp.Items[1].Variants) != 2 {
			t.Fatalf("%s: expected 2 variants restored, got %+v", qs, optResp.Items[1].Variants)
		}
	}

	// 5. GET /api/galleries?include_sensitive=1 restores full gallery count & categories.
	rrListFull := doReq(t, h, srv.Token, "GET", "/api/galleries?include_sensitive=1", nil)
	if rrListFull.Code != 200 {
		t.Fatalf("GET /api/galleries?include_sensitive=1 failed: %d %s", rrListFull.Code, rrListFull.Body.String())
	}
	var listFullResp struct {
		Galleries []galleries.Meta `json:"galleries"`
	}
	if err := json.Unmarshal(rrListFull.Body.Bytes(), &listFullResp); err != nil {
		t.Fatal(err)
	}
	for _, m := range listFullResp.Galleries {
		if m.ID == "sens-gallery" {
			if m.Count != 3 || m.HiddenSensitiveCount != 0 || len(m.Categories) != 2 {
				t.Fatalf("unexpected full gallery meta: %+v", m)
			}
		}
	}

	// 6. Single-item GET honors includeSensitive (404 sensitive, sanitize mixed, restore on opt-in).
	if rrHide := doReq(t, h, srv.Token, "GET", "/api/galleries/sens-gallery/items/sens-1", nil); rrHide.Code != 404 {
		t.Fatalf("expected 404 for sensitive item without includeSensitive, got %d %s", rrHide.Code, rrHide.Body.String())
	}
	if rrShow := doReq(t, h, srv.Token, "GET", "/api/galleries/sens-gallery/items/sens-1?includeSensitive=1", nil); rrShow.Code != 200 {
		t.Fatalf("expected 200 for sensitive item with includeSensitive=1, got %d %s", rrShow.Code, rrShow.Body.String())
	}
	rrMixSafe := doReq(t, h, srv.Token, "GET", "/api/galleries/sens-gallery/items/ok-var", nil)
	if rrMixSafe.Code != 200 {
		t.Fatalf("expected 200 for mixed item, got %d %s", rrMixSafe.Code, rrMixSafe.Body.String())
	}
	var mixSafeResp struct {
		Item galleries.Item `json:"item"`
	}
	if err := json.Unmarshal(rrMixSafe.Body.Bytes(), &mixSafeResp); err != nil {
		t.Fatal(err)
	}
	if len(mixSafeResp.Item.Variants) != 1 || mixSafeResp.Item.RemoteImage != "https://example.com/v2.png" {
		t.Fatalf("expected mixed single-item GET sanitized to safe side variant, got %+v", mixSafeResp.Item)
	}

	// 7. Non-sensitive gallery explicitly returns hiddenSensitiveCount: 0.
	rrAssets := doReq(t, h, srv.Token, "GET", "/api/galleries/assets/items", nil)
	if rrAssets.Code != 200 || !strings.Contains(rrAssets.Body.String(), `"hiddenSensitiveCount":0`) {
		t.Fatalf("expected non-sensitive gallery to return hiddenSensitiveCount:0, got %d %s", rrAssets.Code, rrAssets.Body.String())
	}
}
