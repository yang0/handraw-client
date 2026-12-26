package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/viral"
)

func encodeTestJPEGDataURL(t *testing.T, w, h int) string {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, w, h)), &jpeg.Options{Quality: 60}); err != nil {
		t.Fatalf("encode jpeg %dx%d: %v", w, h, err)
	}
	return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
}

func TestClipRemixEcommerceProductMetaAndXHSCompat(t *testing.T) {
	s, cancel := setupTestServer(t, "")
	defer cancel()
	h := s.Handler()
	token := settings.EnsureClipToken()

	postClip := func(payload map[string]any) *httptest.ResponseRecorder {
		data, _ := json.Marshal(payload)
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18520/api/inspirations/clip/remix", bytes.NewReader(data))
		req.Header.Set("Origin", "chrome-extension://abcdefghijklmnopabcdefghijklmnop")
		req.Header.Set("X-Handraw-Clip-Token", token)
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		return rr
	}
	take := func() map[string]any {
		rr := doReq(t, h, s.Token, http.MethodPost, "/api/remix/take", nil)
		if rr.Code != 200 {
			t.Fatalf("takeRemix failed: %d %s", rr.Code, rr.Body.String())
		}
		var out struct {
			Note map[string]any `json:"note"`
		}
		if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode takeRemix: %v", err)
		}
		return out.Note
	}

	// 1. Amazon productMeta + tall 1080x2048 detail slice must succeed and default title to 商品复刻 when empty.
	tallJPEG := encodeTestJPEGDataURL(t, 1080, 2048)
	rr := postClip(map[string]any{
		"images":    []string{tallJPEG},
		"sourceUrl": "https://www.amazon.com/dp/B09V3KXJPB?tag=test",
		"productMeta": map[string]any{
			"platform":     "Amazon",
			"asin":         "b09v3kxjpb",
			"brand":        "Acme",
			"price":        "$29.99",
			"currency":     "USD",
			"rating":       "4.8",
			"reviewCount":  "2,340",
			"bullets":      []string{"Fast charging", "Fast charging", "Compact design"},
			"specs":        []string{"Color: Midnight Black", "Weight: 180g"},
			"mainImages":   []string{"https://m.media-amazon.com/images/I/619fvcDP+rL._AC_SL1500_.jpg"},
			"detailImages": []string{"https://m.media-amazon.com/images/S/aplus-media-library-service-media/123.__CR0,0,970,600_PT0_SX970_V1___.jpg"},
		},
	})
	if rr.Code != 200 {
		t.Fatalf("clipRemix amazon failed: %d %s", rr.Code, rr.Body.String())
	}
	note := take()
	if note["platform"] != "amazon" || note["title"] != "商品复刻" {
		t.Fatalf("unexpected amazon defaults: platform=%v title=%v", note["platform"], note["title"])
	}
	pmRaw, ok := note["productMeta"].(map[string]any)
	if !ok {
		t.Fatalf("expected productMeta in takeRemix note, got %T (%v)", note["productMeta"], note)
	}
	if pmRaw["asin"] != "B09V3KXJPB" || pmRaw["platform"] != "amazon" {
		t.Fatalf("expected sanitized productMeta, got %+v", pmRaw)
	}
	mains, _ := pmRaw["mainImages"].([]any)
	if len(mains) != 1 || mains[0] != "https://m.media-amazon.com/images/I/619fvcDP+rL.jpg" {
		t.Fatalf("expected normalized mainImages, got %v", mains)
	}
	details, _ := pmRaw["detailImages"].([]any)
	if len(details) != 1 || details[0] != "https://m.media-amazon.com/images/S/aplus-media-library-service-media/123.jpg" {
		t.Fatalf("expected normalized detailImages, got %v", details)
	}

	// 2. XHS backward compatibility: no productMeta field, default platform xiaohongshu & title 小红书笔记.
	smallJPEG := encodeTestJPEGDataURL(t, 24, 24)
	if rr := postClip(map[string]any{"images": []string{smallJPEG}}); rr.Code != 200 {
		t.Fatalf("clipRemix xhs compat failed: %d %s", rr.Code, rr.Body.String())
	}
	xhsNote := take()
	if xhsNote["platform"] != "xiaohongshu" || xhsNote["title"] != "小红书笔记" {
		t.Fatalf("unexpected xhs defaults: platform=%v title=%v", xhsNote["platform"], xhsNote["title"])
	}
	if _, hasPM := xhsNote["productMeta"]; hasPM {
		t.Fatalf("expected no productMeta key for non-ecommerce clip, got %v", xhsNote["productMeta"])
	}
}

func TestImageFetchDropsAVIFAcceptAndAddsEcommerceReferers(t *testing.T) {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 12, 12)), nil); err != nil {
		t.Fatal(err)
	}
	jpegBytes := buf.Bytes()

	var mu sync.Mutex
	var gotAccepts []string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotAccepts = append(gotAccepts, r.Header.Get("Accept"))
		mu.Unlock()
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write(jpegBytes)
	}))
	defer ts.Close()

	origGuard := viralCoverURLGuard
	viralCoverURLGuard = func(raw string) (*url.URL, bool) {
		u, err := url.Parse(raw)
		return u, err == nil
	}
	t.Cleanup(func() { viralCoverURLGuard = origGuard })

	if _, ct, err := fetchViralCoverBytes(context.Background(), ts.URL+"/cover.jpg"); err != nil || !strings.HasPrefix(ct, "image/") {
		t.Fatalf("fetchViralCoverBytes failed: ct=%q err=%v", ct, err)
	}
	if _, err := fetchRemoteImageBytes(context.Background(), ts.URL+"/insp.jpg"); err != nil {
		t.Fatalf("fetchRemoteImageBytes failed: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(gotAccepts) != 2 {
		t.Fatalf("expected 2 requests, got %d", len(gotAccepts))
	}
	for i, acc := range gotAccepts {
		if strings.Contains(strings.ToLower(acc), "avif") {
			t.Fatalf("request %d Accept header must not contain avif: %q", i, acc)
		}
	}

	refCases := []struct {
		host       string
		wantRef    string
		wantDirect bool
	}{
		{"img.alicdn.com", "https://item.taobao.com/", true},
		{"gw.alicdn.com", "https://item.taobao.com/", true},
		{"img.tbcdn.cn", "https://item.taobao.com/", true},
		{"gd1.taobaocdn.com", "https://item.taobao.com/", true},
		{"m.media-amazon.com", "https://www.amazon.com/", false},
		{"images-na.ssl-images-amazon.com", "https://www.amazon.com/", false},
		{"ecx.images-amazon.com", "https://www.amazon.com/", false},
	}
	for _, tc := range refCases {
		ref, direct := refererForViralCover(tc.host)
		if ref != tc.wantRef || direct != tc.wantDirect {
			t.Errorf("refererForViralCover(%q) = (%q, %v), want (%q, %v)", tc.host, ref, direct, tc.wantRef, tc.wantDirect)
		}
	}
}

func TestViralOpenRemixEcommerceImageCap(t *testing.T) {
	s, cancel := setupTestServer(t, "")
	defer cancel()
	h := s.Handler()

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 12, 12)), nil); err != nil {
		t.Fatal(err)
	}
	jpegBytes := buf.Bytes()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write(jpegBytes)
	}))
	defer ts.Close()

	origGuard := viralCoverURLGuard
	viralCoverURLGuard = func(raw string) (*url.URL, bool) {
		u, err := url.Parse(raw)
		return u, err == nil
	}
	t.Cleanup(func() { viralCoverURLGuard = origGuard })

	imgs := make([]any, 0, 10)
	for i := 0; i < 10; i++ {
		imgs = append(imgs, fmt.Sprintf("%s/img_%d.jpg", ts.URL, i))
	}

	ecomItem, err := s.saveViralItem(viral.Item{
		Platform:  "amazon",
		Title:     "Amazon Test Product",
		SourceURL: "https://www.amazon.com/dp/B09V3KXJPB",
		CoverURL:  fmt.Sprintf("%s/cover.jpg", ts.URL),
		Extra:     map[string]any{"imageUrls": imgs},
	})
	if err != nil {
		t.Fatal(err)
	}
	rr := doReq(t, h, s.Token, http.MethodPost, "/api/viral/"+ecomItem.ID+"/open-remix", nil)
	if rr.Code != 200 {
		t.Fatalf("open-remix amazon failed: %d %s", rr.Code, rr.Body.String())
	}
	var ecomRes struct {
		Count int `json:"count"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &ecomRes); err != nil {
		t.Fatal(err)
	}
	if ecomRes.Count != 11 {
		t.Fatalf("expected 11 ecommerce images cached (cap 20), got %d", ecomRes.Count)
	}

	xhsItem, err := s.saveViralItem(viral.Item{
		Platform:  viral.PlatformXiaohongshu,
		Title:     "XHS Note",
		SourceURL: "https://www.xiaohongshu.com/explore/66ab1234567890abcdef1234",
		CoverURL:  fmt.Sprintf("%s/xhs_cover.jpg", ts.URL),
		Extra:     map[string]any{"imageUrls": imgs},
	})
	if err != nil {
		t.Fatal(err)
	}
	rr2 := doReq(t, h, s.Token, http.MethodPost, "/api/viral/"+xhsItem.ID+"/open-remix", nil)
	if rr2.Code != 200 {
		t.Fatalf("open-remix xhs failed: %d %s", rr2.Code, rr2.Body.String())
	}
	var xhsRes struct {
		Count int `json:"count"`
	}
	if err := json.Unmarshal(rr2.Body.Bytes(), &xhsRes); err != nil {
		t.Fatal(err)
	}
	if xhsRes.Count != 4 {
		t.Fatalf("expected 4 non-ecommerce images cached (cap 4), got %d", xhsRes.Count)
	}
}

func TestBuildEcommerceRemixPromptBlock(t *testing.T) {
	if got := buildEcommerceRemixPromptBlock(nil); got != "" {
		t.Fatalf("expected empty prompt block for nil ProductMeta, got %q", got)
	}
	amz := buildEcommerceRemixPromptBlock(&viral.ProductMeta{
		Platform:    "amazon",
		ASIN:        "B09V3KXJPB",
		Title:       "Insulated Travel Mug",
		Brand:       "Acme",
		Price:       "29.99",
		Currency:    "USD",
		Rating:      "4.8",
		ReviewCount: "1,200",
		Bullets:     []string{"Keeps hot 12 hours", "Leak-proof lid"},
		Specs:       []string{"Capacity: 16oz"},
		Variants:    []string{"Black", "Silver"},
		MainCount:   6,
		DetailCount: 5,
	})
	for _, want := range []string{"Amazon", "B09V3KXJPB", "Acme", "USD 29.99", "Keeps hot 12 hours", "Capacity: 16oz", "Black / Silver", "1600×1600", "1464×600"} {
		if !strings.Contains(amz, want) {
			t.Errorf("amazon prompt block missing %q:\n%s", want, amz)
		}
	}

	tb := buildEcommerceRemixPromptBlock(&viral.ProductMeta{
		Platform: "taobao",
		ItemID:   "712345678901",
		Title:    "便携保温杯",
		ShopName: "Acme旗舰店",
		Price:    "¥89",
		Bullets:  []string{"316不锈钢内胆"},
	})
	for _, want := range []string{"淘宝", "712345678901", "Acme旗舰店", "¥89", "316不锈钢内胆", "3:4", "竖长切片"} {
		if !strings.Contains(tb, want) {
			t.Errorf("taobao prompt block missing %q:\n%s", want, tb)
		}
	}
}
