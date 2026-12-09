package resources

import (
	"os"
	"path/filepath"
	"testing"
)

func TestEnsureBuiltinMaterializesAndLoadsPack(t *testing.T) {
	dir := t.TempDir()
	if err := EnsureBuiltin(dir); err != nil {
		t.Fatalf("EnsureBuiltin failed: %v", err)
	}
	if !HasBuiltinMarker(dir) {
		t.Fatalf("expected HasBuiltinMarker(dir) == true after EnsureBuiltin")
	}

	p, err := Load(dir)
	if err != nil {
		t.Fatalf("Load(dir) failed: %v", err)
	}
	if len(p.Styles) < 200 {
		t.Fatalf("expected >= 200 embedded styles, got %d", len(p.Styles))
	}
	if len(p.Layouts) < 100 {
		t.Fatalf("expected >= 100 embedded layouts, got %d", len(p.Layouts))
	}
	if len(p.Colors) < 20 {
		t.Fatalf("expected >= 20 embedded colors, got %d", len(p.Colors))
	}
	if len(p.Tones) < 5 {
		t.Fatalf("expected >= 5 embedded tones, got %d", len(p.Tones))
	}
	if _, ok := p.Style("FA-002"); !ok {
		t.Fatalf("expected FA-002 in embedded styles")
	}
	// Copyrighted styles replaced by closed-source exclusive styles on handraw-web
	// must never be bundled in the public client resource pack (#212).
	for _, purged := range []string{"FA-001", "FA-013", "FB-001", "FC-001", "FD-001", "FE-001", "FG-013", "FH-044", "FI-016"} {
		if _, ok := p.Style(purged); ok {
			t.Fatalf("expected purged copyrighted style %s to be absent from embedded pack", purged)
		}
	}
	if l, ok := p.Layout("SB-001"); !ok || l.PromptZh == "" {
		t.Fatalf("expected SB-001 layout with hydrated PromptZh, got ok=%v len=%d", ok, len(l.PromptZh))
	}

	// Simulate an older builtin marker + cached image: upgrade must refresh references
	// while keeping any cached image intact.
	cachedImg := filepath.Join(dir, "images", "individual", "FA", "FA-002.webp")
	if err := os.MkdirAll(filepath.Dir(cachedImg), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cachedImg, []byte("cached-webp"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "builtin_version.json"), []byte(`{"version":"0.0.1"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := EnsureBuiltin(dir); err != nil {
		t.Fatalf("EnsureBuiltin upgrade failed: %v", err)
	}
	if got, err := os.ReadFile(cachedImg); err != nil || string(got) != "cached-webp" {
		t.Fatalf("expected cached image preserved across builtin upgrade, got %q err=%v", string(got), err)
	}
}

func TestEnsureBuiltinRespectsSignedManifestPack(t *testing.T) {
	dir := t.TempDir()
	refDir := filepath.Join(dir, "references")
	if err := os.MkdirAll(refDir, 0o755); err != nil {
		t.Fatal(err)
	}
	sentinel := `[{"number":"FA-001","group":"FA Test / Test","generation_name":"CustomSigned"}]`
	if err := os.WriteFile(filepath.Join(refDir, "styles.json"), []byte(sentinel), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(`{"version":"9.9.9","files":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := EnsureBuiltin(dir); err != nil {
		t.Fatalf("EnsureBuiltin failed: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(refDir, "styles.json"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != sentinel {
		t.Fatalf("EnsureBuiltin overwrote signed manifest pack!")
	}
	if HasBuiltinMarker(dir) {
		t.Fatalf("signed manifest pack must not report HasBuiltinMarker == true")
	}
}

func TestEnsureBuiltinUpgradesLegacyDateManifestPack(t *testing.T) {
	dir := t.TempDir()
	refDir := filepath.Join(dir, "references")
	if err := os.MkdirAll(refDir, 0o755); err != nil {
		t.Fatal(err)
	}
	oldSentinel := `[{"number":"FA-001","group":"FA Old / Old","generation_name":"LegacyOld"}]`
	if err := os.WriteFile(filepath.Join(refDir, "styles.json"), []byte(oldSentinel), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(`{"version":"2026.11.17.1","files":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cachedImg := filepath.Join(dir, "images", "individual", "FA", "FA-002.webp")
	if err := os.MkdirAll(filepath.Dir(cachedImg), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cachedImg, []byte("keep-me"), 0o644); err != nil {
		t.Fatal(err)
	}

	if !ShouldUpgradeBuiltin(dir) {
		t.Fatalf("expected ShouldUpgradeBuiltin == true for legacy date manifest (#264)")
	}
	if err := EnsureBuiltin(dir); err != nil {
		t.Fatalf("EnsureBuiltin failed on legacy date manifest: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "manifest.json")); !os.IsNotExist(err) {
		t.Fatalf("expected legacy manifest.json to be removed after upgrade")
	}
	if !HasBuiltinMarker(dir) {
		t.Fatalf("expected HasBuiltinMarker == true after upgrading legacy date manifest")
	}
	p, err := Load(dir)
	if err != nil {
		t.Fatalf("Load after legacy upgrade failed: %v", err)
	}
	for _, code := range []string{"FA-002", "FC-033", "fc-033", "FI-035"} {
		if _, ok := p.Style(code); !ok {
			t.Fatalf("expected upgraded builtin pack to contain %s", code)
		}
	}
	if _, ok := p.Style("FA-001"); ok {
		t.Fatalf("expected legacy FA-001 to be replaced during upgrade")
	}
	if got, err := os.ReadFile(cachedImg); err != nil || string(got) != "keep-me" {
		t.Fatalf("expected cached image preserved, got %q err=%v", string(got), err)
	}

	// Non-legacy signed semver manifest must NOT trigger ShouldUpgradeBuiltin
	signedDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(signedDir, "manifest.json"), []byte(`{"version":"2.5.0","files":[]}`), 0o644)
	if ShouldUpgradeBuiltin(signedDir) {
		t.Fatalf("expected ShouldUpgradeBuiltin == false for signed semver manifest")
	}
}

func TestEnsureBuiltinSelfHealsHybridLegacyManifestWithBuiltinMarker(t *testing.T) {
	// Reproduces #264: InstallBundled previously copied a legacy 2026.11.17.1
	// manifest.json + old styles.json over a dir that already had builtin_version.json=2.1.0.
	dir := t.TempDir()
	refDir := filepath.Join(dir, "references")
	if err := os.MkdirAll(refDir, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(refDir, "styles.json"), []byte(`[{"number":"FA-001","group":"FA Old","generation_name":"Stale"}]`), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(`{"version":"2026.11.17.1","files":[]}`), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "builtin_version.json"), []byte(`{"version":"`+BuiltinVersion()+`"}`), 0o644)

	if !ShouldUpgradeBuiltin(dir) {
		t.Fatalf("expected ShouldUpgradeBuiltin == true for hybrid legacy dir")
	}
	if err := EnsureBuiltin(dir); err != nil {
		t.Fatalf("EnsureBuiltin self-heal failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "manifest.json")); !os.IsNotExist(err) {
		t.Fatalf("expected legacy manifest.json deleted during self-heal")
	}
	p, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := p.Style("fc-033"); !ok {
		t.Fatalf("expected FC-033 restored after self-heal")
	}
	if _, ok := p.Style("FA-001"); ok {
		t.Fatalf("expected stale FA-001 purged after self-heal")
	}
}

func TestPackLayoutStripsNameSuffixes(t *testing.T) {
	dir := t.TempDir()
	if err := EnsureBuiltin(dir); err != nil {
		t.Fatalf("EnsureBuiltin failed: %v", err)
	}
	p, err := Load(dir)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	for _, raw := range []string{
		"SC-014",
		"sc-014",
		"SC-014:留白驱动主视觉信息卡",
		"SC-014：留白驱动主视觉信息卡",
		"SC-014 留白驱动主视觉信息卡",
		"SC-014(留白驱动主视觉信息卡)",
		"SC-014（留白驱动主视觉信息卡）",
	} {
		l, ok := p.Layout(raw)
		if !ok || l.ID != "SC-014" {
			t.Fatalf("Layout(%q) = (%q, %v), want SC-014", raw, l.ID, ok)
		}
	}
}
