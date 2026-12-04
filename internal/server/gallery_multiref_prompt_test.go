package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yang0/handraw-client/internal/appdir"
	"github.com/yang0/handraw-client/internal/resources"
)

func TestGalleryMultiRefPromptBindingAndPoseSanitization(t *testing.T) {
	// Verify builtin FB-028 style traits are clean of character/pet/studio leaks (#303).
	builtinPack, err := resources.Load(filepath.Join("..", "resources", "builtin"))
	if err != nil {
		t.Fatalf("resources.Load builtin failed: %v", err)
	}
	fb28, ok := builtinPack.Style("FB-028")
	if !ok {
		t.Fatalf("expected FB-028 in builtin pack")
	}
	if strings.Contains(fb28.Traits, "大叔") || strings.Contains(fb28.Traits, "宠物鸭子") || strings.Contains(fb28.Traits, "画室") {
		t.Fatalf("builtin FB-028 traits still contain subject leak: %q", fb28.Traits)
	}

	srv, _ := setupTestServer(t, "")
	h := srv.Handler()
	// Register FB-028 with legacy dirty traits on the test pack to verify runtime sanitization too.
	resources.SetCurrent(resources.Current().WithCustom([]resources.Style{{
		Number:         "FB-028",
		GenerationName: "Loose Ink & Gouache Storybook Studio",
		Reference:      "OscarAI",
		Traits:         "松散墨水线条与水粉手绘插画风、率性写意的笔触排线、大头蓬松卷发与胡须大叔与宠物鸭子、温馨充满故事感的欧式生活日常画室。",
	}}, nil))

	galDir := appdir.Galleries()
	imgDir := filepath.Join(galDir, "images")
	if err := os.MkdirAll(imgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, fn := range []string{"spr-0008.png", "f009cb.png", "p-wall-01.png"} {
		if err := os.WriteFile(filepath.Join(imgDir, fn), tinyPNG(t), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	writeDecl := func(id, name string, item map[string]any) {
		doc := map[string]any{
			"id":               id,
			"name":             name,
			"supportsRefImage": true,
			"items":            []map[string]any{item},
		}
		raw, _ := json.Marshal(doc)
		if err := os.WriteFile(filepath.Join(galDir, id+".json"), raw, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	writeDecl("ruic-costumes", "衣装图鉴", map[string]any{
		"id":       "SPR-0008",
		"name":     "配饰 · SPR-0008",
		"promptZh": "参考服装穿搭：配饰（春，green, ribbon, shirt, dress, beige, tights, sandals, mini, bag, gold）",
		"image":    "images/spr-0008.png",
	})
	writeDecl("ruic-faces", "人像图鉴", map[string]any{
		"id":       "f009cb",
		"name":     "脸部 · 短发 · f009cb",
		"promptZh": "参考人物面部与发型气质（脸部 · 短发）",
		"image":    "images/f009cb.png",
	})
	writeDecl("ruic-poses", "姿态图鉴", map[string]any{
		"id":       "P-WALL-01",
		"name":     "手扶墙顶胯（站立后入待位）",
		"promptZh": "参考人物姿态：手扶墙顶胯（站立后入待位）（全身单人・性感系，站姿）",
		"image":    "images/p-wall-01.png",
		"variants": []map[string]any{{"key": "front", "label": "正面", "image": "images/p-wall-01.png"}},
	})

	// 1. POST /api/prompt with placeholder theme "生图" + FB-028 + 3 gallery refs.
	rr := doReq(t, h, srv.Token, http.MethodPost, "/api/prompt", map[string]any{
		"style": "FB-028",
		"color": "湖蓝",
		"theme": "生图",
		"mode":  "pure-image",
		"ratio": "3:4",
		"galleryRefs": []map[string]any{
			{"kind": "ruic-costumes", "id": "SPR-0008"},
			{"kind": "ruic-faces", "id": "f009cb"},
			{"kind": "ruic-poses", "id": "P-WALL-01", "variant": "front"},
		},
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("POST /api/prompt failed: %d %s", rr.Code, rr.Body.String())
	}
	var out struct {
		Primary string `json:"primary"`
		Result  struct {
			Primary string `json:"primary"`
		} `json:"result"`
		Prompt struct {
			Primary string `json:"primary"`
		} `json:"prompt"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	p := firstStr(out.Primary, out.Result.Primary, out.Prompt.Primary, rr.Body.String())

	// Must NOT contain blanket anti-pose isolation, placeholder theme, unsafe pose words,
	// hardcoded anti-female bias guard, or FB-028 uncle/duck leak.
	for _, forbidden := range []string{
		"所附图片仅用于参考画风",
		"不要使用、复制或延续参考图中的任何主体",
		"严禁擅自加入女性、礼帽、长裙",
		"主题：生图。",
		"后入待位",
		"性感系",
		"正面视角",
		"胡须大叔",
		"宠物鸭子",
	} {
		if strings.Contains(p, forbidden) {
			t.Fatalf("compiled multi-ref prompt must not contain %q, got:\n%s", forbidden, p)
		}
	}

	// Must contain indexed per-image directives and pose anchor override.
	for _, want := range []string{
		"【参考图使用说明",
		"参考图 1（服装穿搭）",
		"参考图 2（人物面部）",
		"参考图 3（人物姿态）",
		"核心构图与动作锚点",
		"完全覆盖衣装参考图与人像参考图的默认正面站姿",
		"手扶墙顶胯",
	} {
		if !strings.Contains(p, want) {
			t.Fatalf("compiled multi-ref prompt missing %q, got:\n%s", want, p)
		}
	}

	// 2. Also verify ref-picker.js path: gallery items arrive in RefMeta (source=="gallery")
	// rather than GalleryRefs, with placeholder theme "出图".
	refMetas := []RunRefMeta{
		{Index: 1, Source: "gallery", GalleryID: "ruic-costumes", ItemID: "SPR-0008", Label: "配饰 · SPR-0008", LocalPath: filepath.Join(imgDir, "spr-0008.png")},
		{Index: 2, Source: "gallery", GalleryID: "ruic-faces", ItemID: "f009cb", Label: "脸部 · 短发 · f009cb", LocalPath: filepath.Join(imgDir, "f009cb.png")},
		{Index: 3, Source: "gallery", GalleryID: "ruic-poses", ItemID: "P-WALL-01", Variant: "front", Label: "手扶墙顶胯（站立后入待位）", LocalPath: filepath.Join(imgDir, "p-wall-01.png")},
	}
	var gctx resolvedGalleryContext
	srv.enrichGalleryRefMetas(nil, refMetas, &gctx)
	synth := synthesizeThemeFromGalleryRefs("出图", gctx)
	if synth == "出图" || !strings.Contains(synth, "手扶墙顶胯") {
		t.Fatalf("expected ref-picker gallery metas to synthesize concrete theme from '出图', got: %q", synth)
	}
	_, dir, _ := resolveItemRefsAndDirective(
		[]string{refMetas[0].LocalPath, refMetas[1].LocalPath, refMetas[2].LocalPath},
		refMetas,
		generateItem{},
		"",
	)
	for _, want := range []string{"参考图 1（服装穿搭）", "参考图 2（人物面部）", "参考图 3（人物姿态）", "核心构图与动作锚点"} {
		if !strings.Contains(dir, want) {
			t.Fatalf("ref-picker directive missing %q, got:\n%s", want, dir)
		}
	}
}
