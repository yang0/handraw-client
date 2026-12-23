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
		{"character", "短发", "年龄素模", true},
		{"character", "日常装", "常态", false},
		{"character", "不画四视图", "基准素模", false},
		{"scene", "四视图", "庭院", false},
		{"prop", "四视图", "宝剑", false},
	} {
		req := novelAssetImageReq{Kind: tc.kind, Name: "任雁行", Description: tc.desc, LookLabel: tc.label, PreviewOnly: true}
		out, err := s.executeNovelAssetImage(context.Background(), req)
		if err != nil {
			t.Fatal(err)
		}
		theme := asString(out["theme"])
		if strings.Contains(theme, "标注角色名称") != tc.want || tc.want && !strings.Contains(theme, "标注角色名称「任雁行」") {
			t.Fatal(theme)
		}
	}
	if _, err := s.executeNovelAssetImage(context.Background(), novelAssetImageReq{Kind: "character", Description: "四视图", PreviewOnly: true}); err == nil {
		t.Fatal("missing name not rejected")
	}
}

// The provider owns lettering. Saving must preserve its pixels and encoding.
func TestCastingSheetNameInModelPrompt(t *testing.T) {
	const name = "任雁行"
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
	requests := make(chan string, 1)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Prompt string `json:"prompt"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		select {
		case requests <- req.Prompt:
		default:
			t.Error("unexpected second generation request")
		}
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
	if !bytes.Equal(data, buf.Bytes()) {
		t.Fatal("client changed model output")
	}
	var actual string
	select {
	case actual = <-requests:
	default:
		t.Fatal("no model request")
	}
	if !strings.Contains(actual, "标注角色名称「"+name+"」") || !strings.Contains(actual, "只写一次姓名原文") || strings.Contains(actual, "客户端标注") {
		t.Fatal(actual)
	}
}
