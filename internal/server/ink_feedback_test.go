package server

import (
	"io/fs"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/yang0/handraw-client/web"
)

func TestInkFeedbackAssetsAndImportIntegrity(t *testing.T) {
	s, stop := setupTestServer(t, "")
	defer stop()
	s.Web = web.FS
	h := s.Handler()

	// 1. ink-feedback.js is embedded and served cleanly.
	rrJS := doReq(t, h, "", http.MethodGet, "/js/ink-feedback.js", nil)
	if rrJS.Code != http.StatusOK {
		t.Fatalf("GET /js/ink-feedback.js HTTP %d", rrJS.Code)
	}
	jsBody := rrJS.Body.String()
	for _, want := range []string{"export function inkFeedback", "export function pulseAnchor", "initInkInteractionTracker"} {
		if !strings.Contains(jsBody, want) {
			t.Fatalf("expected %q in /js/ink-feedback.js", want)
		}
	}

	// 2. app.css includes hand-drawn ink feedback styles and reduced-motion override.
	rrCSS := doReq(t, h, "", http.MethodGet, "/css/app.css", nil)
	if rrCSS.Code != http.StatusOK {
		t.Fatalf("GET /css/app.css HTTP %d", rrCSS.Code)
	}
	cssBody := rrCSS.Body.String()
	for _, want := range []string{".hm-ink-fb", ".hm-ink-fb-underline-path", ".hm-ink-fb-spark-line", ".is-ink-confirmed", "prefers-reduced-motion: reduce"} {
		if !strings.Contains(cssBody, want) {
			t.Fatalf("expected %q in /css/app.css", want)
		}
	}

	// 3. Every embedded JS file calling inkFeedback() or pulseAnchor() must import it from api.js.
	reInkCall := regexp.MustCompile(`\binkFeedback\s*\(`)
	rePulseCall := regexp.MustCompile(`\bpulseAnchor\s*\(`)
	reInkImp := regexp.MustCompile(`import\s*\{[^}]*\binkFeedback\b[^}]*\}\s*from\s*["'][^"']*api\.js["']`)
	rePulseImp := regexp.MustCompile(`import\s*\{[^}]*\bpulseAnchor\b[^}]*\}\s*from\s*["'][^"']*api\.js["']`)

	err := fs.WalkDir(web.FS, "js", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".js") {
			return err
		}
		if path == "js/ink-feedback.js" || path == "js/api.js" {
			return nil
		}
		raw, rErr := fs.ReadFile(web.FS, path)
		if rErr != nil {
			return rErr
		}
		src := string(raw)
		if reInkCall.MatchString(src) && !reInkImp.MatchString(src) {
			t.Errorf("%s calls inkFeedback() without importing it from api.js", path)
		}
		if rePulseCall.MatchString(src) && !rePulseImp.MatchString(src) {
			t.Errorf("%s calls pulseAnchor() without importing it from api.js", path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk web.FS js: %v", err)
	}
}
