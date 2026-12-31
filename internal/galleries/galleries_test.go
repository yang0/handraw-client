package galleries

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yang0/handraw-client/internal/resources"
)

func TestRegistryBuiltinDeclarativeAndPluginGalleries(t *testing.T) {
	tmp := t.TempDir()

	// Create a declarative "hairstyles" gallery in <pack>/references/galleries/hairstyles.json
	galDir := filepath.Join(tmp, "references", "galleries")
	imgDir := filepath.Join(tmp, "images", "hairstyles")
	if err := os.MkdirAll(galDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(imgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	imgFile := filepath.Join(imgDir, "HS-001.png")
	if err := os.WriteFile(imgFile, []byte("\x89PNG\r\n\x1a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	hairJSON := `{
		"id": "hairstyles",
		"name": "发型",
		"nameEn": "Hairstyles",
		"promptRole": "subject-attribute",
		"items": [
			{
				"id": "HS-001",
				"name": "法式微卷短发",
				"category": "short",
				"categoryName": "短发",
				"traits": "齐下巴法式微卷短发，空气刘海",
				"image": "images/hairstyles/HS-001.png"
			}
		]
	}`
	if err := os.WriteFile(filepath.Join(galDir, "hairstyles.json"), []byte(hairJSON), 0o644); err != nil {
		t.Fatal(err)
	}

	pack := &resources.Pack{
		Dir:       tmp,
		ImageRoot: tmp,
		Styles: []resources.Style{
			{Number: "FA-001", NameZh: "水彩社论", GroupCode: "FA", GroupZh: "社论幽默", Traits: "暖调水彩"},
		},
	}

	reg := New()
	changed := 0
	reg.OnChange = func() { changed++ }

	// Plugin dynamically registers a "poses" gallery
	poseDir := filepath.Join(tmp, "plugin-pose")
	if err := os.MkdirAll(poseDir, 0o755); err != nil {
		t.Fatal(err)
	}
	poseImg := filepath.Join(poseDir, "ps01.png")
	if err := os.WriteFile(poseImg, []byte("\x89PNG\r\n\x1a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := reg.Register(Registration{
		ID:         "poses",
		Name:       "姿势",
		NameEn:     "Poses",
		Owner:      "dsh-plugin-pose-studio",
		PromptRole: "pose",
		ImageRoot:  poseDir,
		Items: []Item{
			{ID: "PS-001", Name: "侧身回眸", Category: "standing", CategoryName: "站姿", Traits: "侧身站立微微回眸", Image: "ps01.png"},
		},
	}); err != nil {
		t.Fatalf("Register poses failed: %v", err)
	}
	if changed != 1 {
		t.Fatalf("expected OnChange=1, got %d", changed)
	}

	// Cannot override core builtin kind
	if err := reg.Register(Registration{ID: "styles", Name: "evil"}); err == nil {
		t.Fatal("expected overriding builtin styles to fail")
	}

	list := reg.List(pack)
	found := map[string]Meta{}
	for _, m := range list {
		found[m.ID] = m
	}
	if _, ok := found["styles"]; !ok {
		t.Fatal("missing builtin styles gallery")
	}
	if hs, ok := found["hairstyles"]; !ok || hs.Count != 1 || hs.Name != "发型" {
		t.Fatalf("unexpected hairstyles meta: %+v", hs)
	}
	if ps, ok := found["poses"]; !ok || ps.Count != 1 || ps.Source != "plugin:dsh-plugin-pose-studio" {
		t.Fatalf("unexpected poses meta: %+v", ps)
	}

	// Search items across newly added hairstyles gallery
	items, total, ok := reg.Items(pack, "hairstyles", Query{Q: "微卷"})
	if !ok || total != 1 || len(items) != 1 || items[0].ID != "HS-001" {
		t.Fatalf("unexpected search result: ok=%v total=%d items=%+v", ok, total, items)
	}
	if items[0].ImageURL != "/api/galleries/hairstyles/items/HS-001/image" {
		t.Fatalf("unexpected ImageURL: %q", items[0].ImageURL)
	}
	if p, ok := reg.ResolveImage(pack, "hairstyles", "HS-001"); !ok || p != imgFile {
		t.Fatalf("ResolveImage hairstyles failed: ok=%v path=%q", ok, p)
	}
	if p, ok := reg.ResolveImage(pack, "poses", "PS-001"); !ok || p != poseImg {
		t.Fatalf("ResolveImage poses failed: ok=%v path=%q", ok, p)
	}

	// Unregister plugin owner cleanly removes poses gallery
	if n := reg.UnregisterByOwner("dsh-plugin-pose-studio"); n != 1 {
		t.Fatalf("expected 1 unregistered, got %d", n)
	}
	if _, _, ok := reg.Items(pack, "poses", Query{}); ok {
		t.Fatal("poses gallery should be gone after UnregisterByOwner")
	}
}

func TestGallerySensitiveFilteringAndAttribution(t *testing.T) {
	tmp := t.TempDir()
	galDir := filepath.Join(tmp, "user-galleries")
	if err := os.MkdirAll(galDir, 0o755); err != nil {
		t.Fatal(err)
	}
	galJSON := `{
		"format": 1,
		"id": "demo-safety",
		"name": "安全分级示例图库",
		"attribution": "Credit to Example Author (CC-BY-4.0)",
		"items": [
			{
				"id": "SAFE-1",
				"name": "日常站姿",
				"category": "daily",
				"categoryName": "日常",
				"remoteImage": "https://example.com/safe1.png"
			},
			{
				"id": "MIXED-1",
				"name": "多视角示例",
				"category": "multi",
				"categoryName": "多视角",
				"image": "img/v_front_s.png",
				"thumb": "thumb/v_front_s.png",
				"remoteImage": "https://example.com/v_front_s.png",
				"remoteThumb": "https://example.com/t_front_s.png",
				"variants": [
					{"key": "front", "label": "正面", "image": "img/v_front_s.png", "thumb": "thumb/v_front_s.png", "remoteImage": "https://example.com/v_front_s.png", "remoteThumb": "https://example.com/t_front_s.png", "sensitive": true},
					{"key": "side", "label": "侧面", "image": "img/v_side_ok.png", "thumb": "thumb/v_side_ok.png", "remoteImage": "https://example.com/v_side_ok.png", "remoteThumb": "https://example.com/t_side_ok.png"}
				]
			},
			{
				"id": "ALLVAR-S",
				"name": "全敏感视角",
				"category": "restricted",
				"categoryName": "限定",
				"variants": [
					{"key": "front", "label": "正面", "remoteImage": "https://example.com/all_s.png", "sensitive": true}
				]
			},
			{
				"id": "SENS-1",
				"name": "敏感条目",
				"category": "restricted",
				"categoryName": "限定",
				"sensitive": true,
				"remoteImage": "https://example.com/sens1.png"
			}
		]
	}`
	if err := os.WriteFile(filepath.Join(galDir, "demo-safety.json"), []byte(galJSON), 0o644); err != nil {
		t.Fatal(err)
	}

	reg := New()

	// Default List hides SENS-1 and ALLVAR-S (and the "restricted" category), keeps attribution.
	metas := reg.List(nil, galDir)
	if len(metas) != 1 {
		t.Fatalf("expected 1 gallery, got %d", len(metas))
	}
	m := metas[0]
	if m.Attribution != "Credit to Example Author (CC-BY-4.0)" {
		t.Fatalf("unexpected attribution: %q", m.Attribution)
	}
	if m.Count != 2 || m.HiddenSensitiveCount != 2 || m.HiddenSensitiveVariantCount != 1 {
		t.Fatalf("unexpected default meta counts: %+v", m)
	}
	if len(m.Categories) != 2 {
		t.Fatalf("expected restricted category hidden in default meta, got %+v", m.Categories)
	}

	// ListWithOptions(includeSensitive=true) restores full counts and categories.
	fullMetas := reg.ListWithOptions(nil, true, galDir)
	if len(fullMetas) != 1 || fullMetas[0].Count != 4 || fullMetas[0].HiddenSensitiveCount != 0 || len(fullMetas[0].Categories) != 3 {
		t.Fatalf("unexpected full meta: %+v", fullMetas)
	}

	// Default QueryItems excludes sensitive items & strips sensitive variants.
	res, ok := reg.QueryItems(nil, "demo-safety", Query{}, galDir)
	if !ok {
		t.Fatal("expected demo-safety gallery")
	}
	if res.Total != 2 || len(res.Items) != 2 || res.HiddenSensitiveCount != 2 || res.HiddenSensitiveVariantCount != 1 {
		t.Fatalf("unexpected default QueryItems: %+v", res)
	}
	if res.Attribution != "Credit to Example Author (CC-BY-4.0)" {
		t.Fatalf("expected attribution in QueryItems, got %q", res.Attribution)
	}
	if len(res.Items[1].Variants) != 1 || res.Items[1].Variants[0].Key != "side" {
		t.Fatalf("expected sensitive variant stripped on MIXED-1, got %+v", res.Items[1].Variants)
	}
	if res.Items[1].ImageURL != "/api/galleries/demo-safety/items/MIXED-1/image?variant=side" {
		t.Fatalf("expected MIXED-1 default ImageURL to prefer safe variant, got %q", res.Items[1].ImageURL)
	}
	mixed := res.Items[1]
	if mixed.Image != "img/v_side_ok.png" || mixed.Thumb != "thumb/v_side_ok.png" ||
		mixed.RemoteImage != "https://example.com/v_side_ok.png" || mixed.RemoteThumb != "https://example.com/t_side_ok.png" {
		t.Fatalf("expected top-level media fields rewritten to safe variant, got %+v", mixed)
	}

	// ResolveImageTarget with empty variant prefers the safe variant.
	target, ok := reg.ResolveImageTarget(nil, "demo-safety", "MIXED-1", "", false, galDir)
	if !ok || len(target.RemoteURLs) == 0 || target.RemoteURLs[0] != "https://example.com/v_side_ok.png" {
		t.Fatalf("expected default ResolveImageTarget to pick safe side variant, got %+v ok=%v", target, ok)
	}

	// Opt-in QueryItems with IncludeSensitive=true restores all 4 items and both variants of MIXED-1.
	fullRes, ok := reg.QueryItems(nil, "demo-safety", Query{IncludeSensitive: true}, galDir)
	if !ok || fullRes.Total != 4 || len(fullRes.Items) != 4 || fullRes.HiddenSensitiveCount != 0 || fullRes.HiddenSensitiveVariantCount != 0 {
		t.Fatalf("unexpected full QueryItems: %+v ok=%v", fullRes, ok)
	}
	if len(fullRes.Items[1].Variants) != 2 || !fullRes.Items[1].Variants[0].Sensitive {
		t.Fatalf("expected MIXED-1 sensitive variant preserved when opted in, got %+v", fullRes.Items[1].Variants)
	}

	// Dynamic merge preserves attribution and recomputes safe/full counts.
	if err := reg.Register(Registration{
		ID:          "demo-safety",
		Name:        "安全分级示例图库",
		Attribution: "Fallback Attribution",
		Items: []Item{
			{ID: "EXTRA-S", Name: "额外敏感项", Category: "restricted", Sensitive: true},
		},
	}); err != nil {
		t.Fatalf("Register merge failed: %v", err)
	}
	mergedMetas := reg.List(nil, galDir)
	if mergedMetas[0].Attribution != "Credit to Example Author (CC-BY-4.0)" || mergedMetas[0].Count != 2 || mergedMetas[0].HiddenSensitiveCount != 3 {
		t.Fatalf("unexpected merged default meta: %+v", mergedMetas[0])
	}
}
