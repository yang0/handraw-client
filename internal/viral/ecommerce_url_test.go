package viral

import (
	"fmt"
	"strings"
	"testing"
)

func TestDetectEcommercePlatform(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{"https://www.amazon.com/dp/B09V3KXJPB?tag=abc", "amazon"},
		{"https://www.amazon.co.jp/gp/product/B09V3KXJPB", "amazon"},
		{"https://www.amazon.co.uk/-/zh/dp/B09V3KXJPB", "amazon"},
		{"https://www.amazon.de/dp/B09V3KXJPB", "amazon"},
		{"https://m.media-amazon.com/images/I/619fvcDP+rL._AC_SL1500_.jpg", "amazon"},
		{"https://images-na.ssl-images-amazon.com/images/I/abc.jpg", "amazon"},
		{"https://amzn.to/3abcXYZ", "amazon"},
		{"https://item.taobao.com/item.htm?id=712345678901", "taobao"},
		{"//img.alicdn.com/imgextra/i1/123/O1CN01abc.jpg", "taobao"},
		{"https://gw.alicdn.com/bao/uploaded/i4/O1CN01xyz.jpg_.webp", "taobao"},
		{"https://img.tbcdn.cn/tfs/foo.jpg", "taobao"},
		{"https://gd1.taobaocdn.com/imgextra/foo.jpg", "taobao"},
		{"https://detail.tmall.com/item.htm?id=712345678901", "tmall"},
		{"https://detail.tmall.hk/item.htm?id=712345678901", "tmall"},
		{"https://www.xiaohongshu.com/explore/66ab1234567890abcdef1234", ""},
		{"https://notamazon.com/dp/B09V3KXJPB", ""},
		{"https://amazon.evil.com/dp/B09V3KXJPB", ""},
		{"", ""},
	}
	for _, tc := range cases {
		if got := DetectEcommercePlatform(tc.raw); got != tc.want {
			t.Errorf("DetectEcommercePlatform(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}

func TestNormalizeAmazonImageURL(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{
			raw:  "https://m.media-amazon.com/images/I/619fvcDP+rL._AC_SL1500_.jpg",
			want: "https://m.media-amazon.com/images/I/619fvcDP+rL.jpg",
		},
		{
			raw:  "https://m.media-amazon.com/images/S/aplus-media-library-service-media/12345.__CR0,0,970,600_PT0_SX970_V1___.jpg",
			want: "https://m.media-amazon.com/images/S/aplus-media-library-service-media/12345.jpg",
		},
		{
			raw:  "https://m.media-amazon.com/images/I/619fvcDP+rL._AC_SX300_SY300_QL70_FMwebp_.jpg?token=keep",
			want: "https://m.media-amazon.com/images/I/619fvcDP+rL.jpg?token=keep",
		},
		{
			raw:  "https://m.media-amazon.com/images/I/619fvcDP+rL._SR38,50_._AC_SL1500_.jpg",
			want: "https://m.media-amazon.com/images/I/619fvcDP+rL.jpg",
		},
		{
			raw:  "https://m.media-amazon.com/images/I/619fvcDP+rL.jpg",
			want: "https://m.media-amazon.com/images/I/619fvcDP+rL.jpg",
		},
		{
			raw:  "https://m.media-amazon.com/images/I/619fvcDP+rL._AC_UL480_.png",
			want: "https://m.media-amazon.com/images/I/619fvcDP+rL.png",
		},
	}
	for _, tc := range cases {
		if got := NormalizeAmazonImageURL(tc.raw); got != tc.want {
			t.Errorf("NormalizeAmazonImageURL(%q)\n got: %q\nwant: %q", tc.raw, got, tc.want)
		}
	}
}

func TestNormalizeTaobaoImageURL(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{
			raw:  "https://img.alicdn.com/imgextra/i1/1234/O1CN01item_pic.jpg_q50.jpg_.webp",
			want: "https://img.alicdn.com/imgextra/i1/1234/O1CN01item_pic.jpg",
		},
		{
			raw:  "https://gw.alicdn.com/bao/uploaded/i4/O1CN01xyz.jpg_.webp",
			want: "https://gw.alicdn.com/bao/uploaded/i4/O1CN01xyz.jpg",
		},
		{
			raw:  "//img.alicdn.com/imgextra/i2/999/O1CN01hero.jpg_400x400q90.jpg_.webp",
			want: "https://img.alicdn.com/imgextra/i2/999/O1CN01hero.jpg",
		},
		{
			raw:  "//img.alicdn.com/imgextra/i2/999/O1CN01clean.jpg",
			want: "https://img.alicdn.com/imgextra/i2/999/O1CN01clean.jpg",
		},
		{
			raw:  "https://img.alicdn.com/imgextra/i2/999/O1CN01shot.png_.webp",
			want: "https://img.alicdn.com/imgextra/i2/999/O1CN01shot.png",
		},
		{
			raw:  "https://img.alicdn.com/imgextra/i2/999/O1CN01shot_400x400q90.jpg",
			want: "https://img.alicdn.com/imgextra/i2/999/O1CN01shot.jpg",
		},
		{
			raw:  "https://img.alicdn.com/imgextra/i2/999/O1CN01shot_800x800.png",
			want: "https://img.alicdn.com/imgextra/i2/999/O1CN01shot.png",
		},
		{
			raw:  "https://img.alicdn.com/imgextra/i2/999/O1CN01shot_q75.jpg",
			want: "https://img.alicdn.com/imgextra/i2/999/O1CN01shot.jpg",
		},
		{
			raw:  "https://img.alicdn.com/imgextra/i2/999/O1CN01shot_400x400q90.jpg_.webp",
			want: "https://img.alicdn.com/imgextra/i2/999/O1CN01shot.jpg",
		},
		{
			raw:  "https://img.alicdn.com/imgextra/i2/999/O1CN01shot.jpg_sum.jpg",
			want: "https://img.alicdn.com/imgextra/i2/999/O1CN01shot.jpg",
		},
	}
	for _, tc := range cases {
		if got := NormalizeTaobaoImageURL(tc.raw); got != tc.want {
			t.Errorf("NormalizeTaobaoImageURL(%q)\n got: %q\nwant: %q", tc.raw, got, tc.want)
		}
	}
}

func TestNormalizeEcommerceImageURLDispatch(t *testing.T) {
	if got := NormalizeEcommerceImageURL("https://m.media-amazon.com/images/I/619fvcDP+rL._AC_SL1500_.jpg"); got != "https://m.media-amazon.com/images/I/619fvcDP+rL.jpg" {
		t.Fatalf("amazon dispatch failed: %q", got)
	}
	if got := NormalizeEcommerceImageURL("//gw.alicdn.com/bao/uploaded/i1/O1CN01abc.jpg_.webp"); got != "https://gw.alicdn.com/bao/uploaded/i1/O1CN01abc.jpg" {
		t.Fatalf("alicdn dispatch failed: %q", got)
	}
	other := "https://example.com/photo._AC_SL1500_.jpg"
	if got := NormalizeEcommerceImageURL(other); got != other {
		t.Fatalf("non-ecommerce URL must remain untouched, got %q", got)
	}
}

func TestIsEcommercePlaceholderImage(t *testing.T) {
	placeholders := []string{
		"https://g.alicdn.com/s.gif/spaceball.gif",
		"https://m.media-amazon.com/images/G/01/x-locale/common/grey-pixel.gif",
		"https://m.media-amazon.com/images/G/01/x-locale/common/transparent-pixel.gif",
		"https://m.media-amazon.com/images/G/01/amazonui/sprite.png",
		"https://m.media-amazon.com/images/I/sash/badge.png",
		"https://m.media-amazon.com/images/I/51abc._SS40_.jpg",
		"https://m.media-amazon.com/images/I/51abc._SS64_.jpg",
		"https://m.media-amazon.com/images/I/51abc._AC_US40_.jpg",
		"https://img.alicdn.com/imgextra/i1/O1CN01_50x50.jpg",
		"https://img.alicdn.com/imgextra/i1/O1CN01.jpg_80x80q90.jpg",
		"https://img.alicdn.com/imgextra/i1/O1CN01_20x20.png",
		"https://img.alicdn.com/imgextra/i1/O1CN01_90x90.jpg",
		"",
	}
	for _, raw := range placeholders {
		if !IsEcommercePlaceholderImage(raw) {
			t.Errorf("expected placeholder=true for %q", raw)
		}
	}
	valid := []string{
		"https://m.media-amazon.com/images/I/619fvcDP+rL._AC_SL1500_.jpg",
		"https://img.alicdn.com/imgextra/i1/O1CN01abc.jpg",
		"https://img.alicdn.com/imgextra/i1/O1CN01_200x200.jpg",
		"https://img.alicdn.com/imgextra/i1/O1CN01_1200x1200.jpg",
		"https://img.alicdn.com/imgextra/i1/O1CN01_1920x1080.jpg",
	}
	for _, raw := range valid {
		if IsEcommercePlaceholderImage(raw) {
			t.Errorf("expected placeholder=false for %q", raw)
		}
	}
}

func TestSanitizeProductMeta(t *testing.T) {
	if SanitizeProductMeta(nil) != nil {
		t.Fatal("nil input must return nil")
	}
	if SanitizeProductMeta(&ProductMeta{Title: "   ", Bullets: []string{"  "}}) != nil {
		t.Fatal("empty meta must return nil")
	}

	var manyBullets []string
	for i := 0; i < 25; i++ {
		manyBullets = append(manyBullets, fmt.Sprintf("卖点 %d %s", i, strings.Repeat("长", 350)))
	}
	manyBullets = append(manyBullets, manyBullets[0]) // duplicate

	pm := SanitizeProductMeta(&ProductMeta{
		Platform:    "  Amazon  ",
		ASIN:        " b09v3kxjpb ",
		Title:       "  " + strings.Repeat("标", 320) + "  ",
		Brand:       "  Acme  ",
		Price:       " 29.99 ",
		Currency:    " USD ",
		Rating:      " 4.7 out of 5 ",
		ReviewCount: " 1,234 ",
		Bullets:     manyBullets,
		Specs:       []string{"重量：200g", "重量：200g", "材质：不锈钢"},
		Variants:    []string{"银色", "黑色", ""},
		MainImages: []string{
			"https://m.media-amazon.com/images/I/619fvcDP+rL._AC_SL1500_.jpg",
			"https://m.media-amazon.com/images/I/619fvcDP+rL._AC_SX679_.jpg", // dup after normalize
			"https://m.media-amazon.com/images/G/01/x-locale/common/grey-pixel.gif",
			"https://m.media-amazon.com/images/I/51abc._SS40_.jpg",
			"javascript:alert(1)",
		},
		SkuImages: []string{
			"//img.alicdn.com/imgextra/i1/123/O1CN01sku_red.jpg_400x400q90.jpg_.webp",
			"https://img.alicdn.com/imgextra/i1/123/O1CN01sku_red.jpg_.webp", // dup after normalize
			"https://m.media-amazon.com/images/I/51sku._AC_SL1000_.jpg",
			"https://g.alicdn.com/s.gif/spaceball.gif",
			"javascript:alert(2)",
		},
		DetailImages: []string{
			"//img.alicdn.com/imgextra/i1/123/O1CN01detail.jpg_q50.jpg_.webp",
			"https://g.alicdn.com/s.gif/spaceball.gif",
		},
		MainCount:   1,
		SkuCount:    1,
		DetailCount: 5,
	})
	if pm == nil {
		t.Fatal("expected sanitized ProductMeta")
	}
	if pm.Platform != "amazon" || pm.ASIN != "B09V3KXJPB" {
		t.Fatalf("unexpected platform/asin: %+v", pm)
	}
	if len([]rune(pm.Title)) != 300 {
		t.Fatalf("expected title capped at 300 runes, got %d", len([]rune(pm.Title)))
	}
	if len(pm.Bullets) != 20 {
		t.Fatalf("expected 20 bullets, got %d", len(pm.Bullets))
	}
	if len([]rune(pm.Bullets[0])) != 320 {
		t.Fatalf("expected bullet capped at 320 runes, got %d", len([]rune(pm.Bullets[0])))
	}
	if len(pm.Specs) != 2 || len(pm.Variants) != 2 {
		t.Fatalf("unexpected specs/variants: %v / %v", pm.Specs, pm.Variants)
	}
	if len(pm.MainImages) != 1 || pm.MainImages[0] != "https://m.media-amazon.com/images/I/619fvcDP+rL.jpg" {
		t.Fatalf("unexpected mainImages: %v", pm.MainImages)
	}
	if len(pm.SkuImages) != 2 ||
		pm.SkuImages[0] != "https://img.alicdn.com/imgextra/i1/123/O1CN01sku_red.jpg" ||
		pm.SkuImages[1] != "https://m.media-amazon.com/images/I/51sku.jpg" {
		t.Fatalf("unexpected skuImages: %v", pm.SkuImages)
	}
	if len(pm.DetailImages) != 1 || pm.DetailImages[0] != "https://img.alicdn.com/imgextra/i1/123/O1CN01detail.jpg" {
		t.Fatalf("unexpected detailImages: %v", pm.DetailImages)
	}
	if pm.MainCount != 1 || pm.SkuCount != 2 || pm.DetailCount != 5 {
		t.Fatalf("unexpected counts: main=%d sku=%d detail=%d", pm.MainCount, pm.SkuCount, pm.DetailCount)
	}

	// skuImages-only ProductMeta must not be discarded as empty, and must cap at 36 URLs.
	manySkus := make([]string, 0, 45)
	for i := 0; i < 45; i++ {
		manySkus = append(manySkus, fmt.Sprintf("https://m.media-amazon.com/images/I/sku%d._AC_SL1000_.jpg", i))
	}
	skuOnly := SanitizeProductMeta(&ProductMeta{SkuImages: manySkus})
	if skuOnly == nil {
		t.Fatal("skuImages-only meta must not return nil")
	}
	if len(skuOnly.SkuImages) != 36 || skuOnly.SkuCount != 36 {
		t.Fatalf("expected 36 capped skuImages and skuCount=36, got len=%d count=%d", len(skuOnly.SkuImages), skuOnly.SkuCount)
	}
}
