package server

import (
	"context"
	"image"
	"image/color"
	"image/draw"
	"strings"
	"testing"
)

func TestCastingSheetViews(t *testing.T) {
	s, stop := setupTestServer(t, "")
	defer stop()
	for _, view := range []string{"三视图", "四视图"} {
		out, err := s.executeNovelAssetImage(context.Background(), novelAssetImageReq{Kind: "character", Name: "韩立", Description: "青衫，" + view, LockBaseRef: true, BaseRefPath: "base.png", PreviewOnly: true})
		if err != nil {
			t.Fatal(err)
		}
		theme := asString(out["theme"])
		if !strings.Contains(theme, view) || !strings.HasSuffix(theme, sheetRule) || whiteSheet(theme) != theme || !strings.Contains(theme, "不强制换装") || view == "四视图" && strings.Contains(theme, "三视图") {
			t.Fatal(theme)
		}
	}
	if isCastingSheet("SB-002", "参考角色三视图，韩立走进山谷") || !isCastingSheet("", "单人角色设定四视图") {
		t.Fatal("incorrect sheet classification")
	}
}
func TestCastingSheetHeadBounds(t *testing.T) {
	for _, n := range []int{1, 3, 4, 5} {
		im := image.NewRGBA(image.Rect(0, 0, 960, 540))
		draw.Draw(im, im.Bounds(), image.White, image.Point{}, draw.Src)
		for i := 0; i < n; i++ {
			x := (2*i + 1) * 480 / n
			draw.Draw(im, image.Rect(x-50, 40, x+50, 500), image.NewUniform(color.Black), image.Point{}, draw.Src)
		}
		r, ok := sheetHeadBounds(im)
		if ok != (n == 3 || n == 4) || ok && (!image.Pt(480/n, 80).In(r) || r.Max.Y > 170) {
			t.Fatalf("%d panels: %v %v", n, r, ok)
		}
	}
}
func TestLookExcerpt(t *testing.T) {
	body := "韩立进门。" + strings.Repeat("无", 500) + "韩立身穿青衫。"
	if !strings.Contains(lookExcerpt(body, []string{"韩立"}), "青衫") || lookExcerpt(body, []string{"李四"}) != "" {
		t.Fatal("wrong evidence")
	}
}
