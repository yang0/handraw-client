package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProtectAndRestoreMarkdownTokens(t *testing.T) {
	src := "# 标题\n\n第一段文字\n\n![封面图](local://0)\n\n```go\nfmt.Println(\"hi\")\n```\n\n![[附图.png]]\n\n结尾。"
	protected, tokens := protectMarkdownTokens(src)
	if len(tokens) != 3 {
		t.Fatalf("expected 3 protected tokens, got %d", len(tokens))
	}
	if strings.Contains(protected, "local://0") || strings.Contains(protected, "fmt.Println") || strings.Contains(protected, "附图.png") {
		t.Fatalf("expected all images and code fences to be masked, got: %s", protected)
	}
	restored, missing := restoreMarkdownTokens(strings.ReplaceAll(protected, "第一段文字", "润色后的第一段"), tokens)
	if missing != 0 {
		t.Fatalf("expected 0 missing tokens, got %d", missing)
	}
	if !strings.Contains(restored, "![封面图](local://0)") || !strings.Contains(restored, "fmt.Println") || !strings.Contains(restored, "![[附图.png]]") {
		t.Fatalf("restored markdown lost protected tokens: %s", restored)
	}
}

func TestPublisherPreflightRules(t *testing.T) {
	tmp := t.TempDir()
	imgPath := filepath.Join(tmp, "sample.png")
	if err := os.WriteFile(imgPath, []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}, 0o600); err != nil {
		t.Fatal(err)
	}

	s := &Server{}

	// 1. WeChat newspic without images must fail with blocking error.
	body1, _ := json.Marshal(map[string]any{
		"title":   "测试小绿书",
		"targets": []string{"weixin"},
		"overrides": map[string]any{
			"weixin": map[string]any{"articleType": "newspic"},
		},
	})
	req1 := httptest.NewRequest(http.MethodPost, "/api/publisher/preflight", bytes.NewReader(body1))
	res1, err := s.publisherPreflight(httptest.NewRecorder(), req1)
	if err != nil {
		t.Fatalf("preflight error: %v", err)
	}
	m1 := res1.(map[string]any)
	if m1["canSubmit"].(bool) {
		t.Fatalf("expected newspic without images to block submission: %+v", m1)
	}

	// 2. Valid image + newspic + XHS should pass canSubmit=true, warning only if title > 20 runes for XHS.
	body2, _ := json.Marshal(map[string]any{
		"title":     "这是一个超过二十个字的小红书标题测试用来验证黄灯提醒是否触发",
		"plainText": "简短的正文内容",
		"targets":   []string{"weixin", "xiaohongshu"},
		"media": []map[string]any{
			{"path": imgPath, "role": "cover", "filename": "sample.png"},
		},
		"overrides": map[string]any{
			"weixin": map[string]any{"articleType": "newspic"},
		},
	})
	req2 := httptest.NewRequest(http.MethodPost, "/api/publisher/preflight", bytes.NewReader(body2))
	res2, err := s.publisherPreflight(httptest.NewRecorder(), req2)
	if err != nil {
		t.Fatalf("preflight error: %v", err)
	}
	m2 := res2.(map[string]any)
	if !m2["canSubmit"].(bool) {
		t.Fatalf("expected valid media to allow submission: %+v", m2)
	}
	if m2["warnCount"].(int) == 0 {
		t.Fatalf("expected XHS long title warning: %+v", m2)
	}
}
