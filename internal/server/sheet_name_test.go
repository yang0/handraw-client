package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/draw"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/jobs"
	"github.com/yang0/handraw-client/internal/secrets"
	"github.com/yang0/handraw-client/internal/settings"
)

func TestCastingSheetNameScope(t *testing.T) {
	s, stop := setupTestServer(t, "")
	defer stop()
	for _, tc := range []struct {
		kind, desc, label string
		want              bool
	}{
		{"character", "蓝衣，四视图", "夜行装", true},
		{"character", "日常装", "常态", false},
		{"scene", "四视图", "庭院", false},
		{"prop", "四视图", "宝剑", false},
	} {
		req := novelAssetImageReq{Kind: tc.kind, Name: "任雁行", Description: tc.desc, LookLabel: tc.label, PreviewOnly: true}
		out, err := s.executeNovelAssetImage(context.Background(), req)
		if err != nil {
			t.Fatal(err)
		}
		theme := asString(out["theme"])
		if strings.Contains(theme, "标注角色名称") != tc.want || tc.want && !strings.Contains(theme, "任雁行") {
			t.Fatal(theme)
		}
	}
	if _, err := s.executeNovelAssetImage(context.Background(), novelAssetImageReq{Kind: "character", Description: "四视图", PreviewOnly: true}); err == nil {
		t.Fatal("missing name not rejected")
	}
	_, err := s.executeNovelAssetImage(context.Background(), novelAssetImageReq{Kind: "character", Name: "角色\U0010ffff", Description: "四视图"})
	if err == nil || !strings.Contains(err.Error(), "系统字体") {
		t.Fatalf("unsupported glyph should stop before generation: %v", err)
	}
}

// A provider that never draws text should still produce a named local file.
func TestCastingSheetNameInSavedImage(t *testing.T) {
	const name = "任雁行"
	if !jobs.CanLabelSheet(name) {
		t.Skip("no local CJK font")
	}
	src := image.NewRGBA(image.Rect(0, 0, 960, 540))
	draw.Draw(src, src.Bounds(), image.White, image.Point{}, draw.Src)
	for i := 0; i < 4; i++ {
		x := 120 + i*240
		draw.Draw(src, image.Rect(x-46, 32, x+46, 532), image.Black, image.Point{}, draw.Src)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, src); err != nil {
		t.Fatal(err)
	}
	response := base64.StdEncoding.EncodeToString(buf.Bytes())
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]string{{"b64_json": response}}})
	}))
	defer provider.Close()
	s, stop := setupTestServer(t, "")
	defer stop()
	_, err := settings.Update(func(st *settings.Settings) error {
		st.Providers = append(st.Providers, settings.Provider{ID: "sheet", Name: "sheet", Kind: "openai", Purpose: "image", BaseURL: provider.URL + "/v1", Enabled: true, Models: []settings.Model{{ID: "picture", Kind: "image"}}})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := secrets.Set("provider:sheet", "fixture"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	out, err := s.executeNovelAssetImage(ctx, novelAssetImageReq{Kind: "character", Name: name, Description: "青衣四视图", LookLabel: "日常装", Ratio: "16:9", ModelRef: "sheet:picture", Style: "FA-001"})
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(asString(out["path"]))
	if err != nil {
		t.Fatal(err)
	}
	result, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if result.Bounds() != src.Bounds() {
		t.Fatal("dimensions changed")
	}
	if _, ok := sheetHeadBounds(result); !ok {
		t.Fatal("name interfered with head extraction")
	}
	ink := 0
	for y := 505; y < 540; y++ {
		for x := 0; x < 960; x++ {
			r, _, _, _ := result.At(x, y).RGBA()
			if r < 0xc000 {
				if x < 437 || x > 523 {
					t.Fatal("footer did not clear or center")
				}
				ink++
			}
		}
	}
	if ink < 60 {
		t.Fatalf("missing name, only %d dark pixels", ink)
	}
	images, err := s.DB.Images(asString(out["runId"]))
	if err != nil || len(images) != 1 {
		t.Fatalf("images: %v", err)
	}
	var spec jobs.Spec
	if json.Unmarshal(images[0].Meta, &spec) != nil || spec.SheetName != name {
		t.Fatal("expected the role name only, without costume or age")
	}
}
