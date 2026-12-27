package extensions

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEnsureClipperExtractsAndPrePairsDefaults(t *testing.T) {
	dst := filepath.Join(t.TempDir(), "extensions", "handraw-clipper")
	defs := ClipperDefaults{
		ClientURL: "http://127.0.0.1:18520/",
		ClipToken: "hwc_test_token_1234",
		SiteBase:  "https://handraw-style.com/",
	}
	if err := EnsureClipper(dst, defs); err != nil {
		t.Fatalf("EnsureClipper failed: %v", err)
	}

	for _, rel := range []string{
		"manifest.json",
		"background/service-worker.js",
		"popup/popup.html",
		"popup/popup.js",
		"content/x-clipper.js",
		"icons/icon-128.png",
		"defaults.json",
	} {
		p := filepath.Join(dst, filepath.FromSlash(rel))
		st, err := os.Stat(p)
		if err != nil || st.IsDir() || st.Size() == 0 {
			t.Fatalf("expected non-empty extracted file %s, err=%v", rel, err)
		}
	}

	raw, err := os.ReadFile(filepath.Join(dst, "defaults.json"))
	if err != nil {
		t.Fatal(err)
	}
	var got ClipperDefaults
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("invalid defaults.json: %v", err)
	}
	if got.ClientURL != "http://127.0.0.1:18520" || got.ClipToken != "hwc_test_token_1234" || got.SiteBase != "https://handraw-style.com" || got.PairedAt == "" {
		t.Fatalf("unexpected defaults.json: %+v", got)
	}

	// Rotating token updates defaults.json cleanly.
	defs.ClipToken = "hwc_rotated_token_5678"
	if err := WriteClipperDefaults(dst, defs); err != nil {
		t.Fatalf("WriteClipperDefaults failed: %v", err)
	}
	raw2, _ := os.ReadFile(filepath.Join(dst, "defaults.json"))
	if !strings.Contains(string(raw2), "hwc_rotated_token_5678") {
		t.Fatalf("expected rotated token in defaults.json, got %s", string(raw2))
	}
}

func TestEnsurePublisherExtractsAndPrePairsDefaults(t *testing.T) {
	dst := filepath.Join(t.TempDir(), "extensions", "handraw-publisher")
	defs := PublisherDefaults{
		ClientURL:    "http://127.0.0.1:18520/",
		PublishToken: "hwp_test_token_abcd",
		SiteBase:     "https://handraw-style.com/",
	}
	if err := EnsurePublisher(dst, defs); err != nil {
		t.Fatalf("EnsurePublisher failed: %v", err)
	}
	for _, rel := range []string{
		"manifest.json",
		"background/service-worker.js",
		"background/bridge.js",
		"background/dnr.js",
		"background/adapters/weixin.js",
		"background/adapters/xiaohongshu.js",
		"background/adapters/douyin.js",
		"background/adapters/x-article.js",
		"background/adapters/x-post.js",
		"content/xhs-composer.js",
		"content/douyin-composer.js",
		"content/x-composer.js",
		"content/wx-newspic-composer.js",
		"popup/popup.html",
		"popup/popup.js",
		"icons/icon-128.png",
		"defaults.json",
	} {
		p := filepath.Join(dst, filepath.FromSlash(rel))
		st, err := os.Stat(p)
		if err != nil || st.IsDir() || st.Size() == 0 {
			t.Fatalf("expected non-empty extracted publisher file %s, err=%v", rel, err)
		}
	}
	raw, err := os.ReadFile(filepath.Join(dst, "defaults.json"))
	if err != nil {
		t.Fatal(err)
	}
	var got PublisherDefaults
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("invalid defaults.json: %v", err)
	}
	if got.ClientURL != "http://127.0.0.1:18520" || got.PublishToken != "hwp_test_token_abcd" || got.PairedAt == "" {
		t.Fatalf("unexpected defaults.json: %+v", got)
	}
}

func TestEnsureClipperCacheHitAndRecovery(t *testing.T) {
	dst := filepath.Join(t.TempDir(), "extensions", "handraw-clipper")
	defs := ClipperDefaults{
		ClientURL: "http://127.0.0.1:18520",
		ClipToken: "hwc_cache_token_1",
		SiteBase:  "https://handraw-style.com",
	}
	if err := EnsureClipper(dst, defs); err != nil {
		t.Fatalf("initial EnsureClipper failed: %v", err)
	}
	defPath := filepath.Join(dst, "defaults.json")
	info1, err := os.Stat(defPath)
	if err != nil {
		t.Fatal(err)
	}

	// Second call with identical defaults hits memory cache without rewriting files.
	if err := EnsureClipper(dst, defs); err != nil {
		t.Fatalf("cached EnsureClipper failed: %v", err)
	}
	info2, err := os.Stat(defPath)
	if err != nil {
		t.Fatal(err)
	}
	if !info1.ModTime().Equal(info2.ModTime()) {
		t.Fatalf("expected defaults.json untouched on cache hit")
	}

	// Deleting target directory (manifest.json missing) triggers re-extraction.
	if err := os.RemoveAll(dst); err != nil {
		t.Fatal(err)
	}
	if err := EnsureClipper(dst, defs); err != nil {
		t.Fatalf("recovery EnsureClipper failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dst, "manifest.json")); err != nil {
		t.Fatalf("expected manifest.json restored after delete: %v", err)
	}

	// Changing token invalidates cache and updates defaults.json.
	defs.ClipToken = "hwc_cache_token_2"
	if err := EnsureClipper(dst, defs); err != nil {
		t.Fatalf("rotated EnsureClipper failed: %v", err)
	}
	raw, _ := os.ReadFile(defPath)
	if !strings.Contains(string(raw), "hwc_cache_token_2") {
		t.Fatalf("expected rotated token written, got %s", string(raw))
	}
}
