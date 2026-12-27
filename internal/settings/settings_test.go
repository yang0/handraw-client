package settings

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/yang0/handraw-client/internal/appdir"
)

func TestSettingsPersistenceAndUnifiedMarkets(t *testing.T) {
	t.Setenv("HANDRAW_HOME", t.TempDir())
	Reset()
	t.Cleanup(Reset)

	st := Get()
	if st.PreferredMarketMirror != "atomgit" {
		t.Fatalf("expected default mirror atomgit, got %q", st.PreferredMarketMirror)
	}
	if got := NormalizeMarketMirror("gitee"); got != "atomgit" {
		t.Fatalf("expected legacy gitee mirror normalized to atomgit, got %q", got)
	}
	if got := NormalizeMarketMirror("github"); got != "github" {
		t.Fatalf("expected github mirror preserved, got %q", got)
	}
	if len(st.PluginMarkets) != 1 || len(st.SkillMarkets) != 1 || len(st.GalleryMarkets) != 1 {
		t.Fatalf("expected all 4 official markets initialized")
	}

	// Update persists atomically and backfills missing mirrors on official source.
	_, err := Update(func(s *Settings) error {
		s.Theme = "dark"
		s.TelemetryDisabled = true
		s.PluginMarkets[0].Mirrors = nil
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	Reset()
	reloaded := Get()
	if reloaded.Theme != "dark" || !reloaded.TelemetryDisabled {
		t.Fatalf("settings did not persist: %+v", reloaded)
	}
	if reloaded.PluginMarkets[0].Mirrors["atomgit"] == "" {
		t.Fatalf("expected official market mirrors to be backfilled")
	}
	if !strings.Contains(reloaded.PluginMarkets[0].Mirrors["atomgit"], "https://api.atomgit.com/api/v5/repos/yang0/handraw-plugins/raw/index.json?ref=main") {
		t.Fatalf("unexpected atomgit mirror URL: %q", reloaded.PluginMarkets[0].Mirrors["atomgit"])
	}

	// Legacy settings.json with preferredMarketMirror="gitee" and gitee mirror map seamlessly upgrades.
	if err := os.WriteFile(appdir.Settings(), []byte(`{
		"preferredMarketMirror": "gitee",
		"pluginMarkets": [{
			"id": "handraw-official",
			"name": "手绘风官方插件市场",
			"url": "https://raw.githubusercontent.com/yang0/handraw-plugins/main/index.json",
			"mirrors": {"gitee": "https://gitee.com/yang02010/handraw-plugins/raw/main/index.json"},
			"official": true,
			"enabled": true
		}]
	}`), 0o600); err != nil {
		t.Fatal(err)
	}
	Reset()
	migrated := Get()
	if migrated.PreferredMarketMirror != "atomgit" {
		t.Fatalf("expected legacy preferredMarketMirror=gitee migrated to atomgit, got %q", migrated.PreferredMarketMirror)
	}
	if _, hasOld := migrated.PluginMarkets[0].Mirrors["gitee"]; hasOld {
		t.Fatalf("expected legacy gitee mirror removed from official source: %+v", migrated.PluginMarkets[0].Mirrors)
	}
	if migrated.PluginMarkets[0].Mirrors["atomgit"] == "" || migrated.PluginMarkets[0].Mirrors["github"] == "" {
		t.Fatalf("expected atomgit and github mirrors backfilled: %+v", migrated.PluginMarkets[0].Mirrors)
	}

	// EnsureClipToken / RotateClipToken / EnsureTelemetryID
	tok1 := EnsureClipToken()
	tok2 := EnsureClipToken()
	if tok1 == "" || tok1 != tok2 {
		t.Fatalf("clip token should be stable: %q vs %q", tok1, tok2)
	}
	tok3, err := RotateClipToken()
	if err != nil || tok3 == "" || tok3 == tok1 {
		t.Fatalf("rotated clip token invalid: %q err=%v", tok3, err)
	}
	tid1 := EnsureTelemetryID()
	tid2 := EnsureTelemetryID()
	if tid1 == "" || tid1 != tid2 {
		t.Fatalf("telemetry id should be stable: %q vs %q", tid1, tid2)
	}

	// Provider model kind resolution
	p := Provider{Purpose: "image", Models: []Model{{ID: "m1"}, {ID: "m2", Kind: "text"}}}
	if len(p.ImageModels()) != 1 || len(p.TextModels()) != 1 {
		t.Fatalf("unexpected model split: img=%d txt=%d", len(p.ImageModels()), len(p.TextModels()))
	}
}

func TestAutoUpdateModeMigration(t *testing.T) {
	appdir.SetRoot(t.TempDir())
	Reset()
	t.Cleanup(func() {
		appdir.SetRoot("")
		Reset()
	})

	// Fresh defaults -> "auto", LaunchAtLogin=false, TelemetryDisabled=true, no consent yet (#191).
	if st0 := Get(); st0.EffectiveAutoUpdateMode() != "auto" || st0.LaunchAtLogin || !st0.TelemetryDisabled || st0.HasPrivacyConsent() {
		t.Fatalf("expected privacy-first defaults (auto update, launch=false, telemetryDisabled=true, consent=false), got mode=%q launch=%v telDis=%v consent=%v",
			st0.EffectiveAutoUpdateMode(), st0.LaunchAtLogin, st0.TelemetryDisabled, st0.HasPrivacyConsent())
	}

	// Legacy settings.json with only autoCheckUpdate=false -> migrates to "off".
	if err := os.WriteFile(appdir.Settings(), []byte(`{"autoCheckUpdate":false}`), 0o600); err != nil {
		t.Fatal(err)
	}
	Reset()
	st := Get()
	if st.AutoUpdateMode != "off" || st.AutoCheckUpdate {
		t.Fatalf("expected legacy autoCheckUpdate=false to migrate to off, got mode=%q check=%v", st.AutoUpdateMode, st.AutoCheckUpdate)
	}

	// Legacy settings.json with only autoCheckUpdate=true -> migrates to "auto".
	if err := os.WriteFile(appdir.Settings(), []byte(`{"autoCheckUpdate":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	Reset()
	st = Get()
	if st.AutoUpdateMode != "auto" || !st.AutoCheckUpdate {
		t.Fatalf("expected legacy autoCheckUpdate=true to migrate to auto, got mode=%q check=%v", st.AutoUpdateMode, st.AutoCheckUpdate)
	}
}

func TestDefaultModelMigrationToGPTImage26(t *testing.T) {
	appdir.SetRoot(t.TempDir())
	Reset()
	t.Cleanup(func() {
		appdir.SetRoot("")
		Reset()
	})

	// 1. Fresh defaults use site:gpt-image-2.6.
	if st := Get(); st.DefaultModel != DefaultSiteImageModelRef || st.DefaultModelMigratedVersion != CurrentDefaultModelMigration {
		t.Fatalf("expected fresh defaultModel=%q migrated=%q, got model=%q migrated=%q",
			DefaultSiteImageModelRef, CurrentDefaultModelMigration, st.DefaultModel, st.DefaultModelMigratedVersion)
	}

	// 2. Legacy settings.json with defaultModel="site:gpt-image-2.5" migrates once to site:gpt-image-2.6.
	if err := os.WriteFile(appdir.Settings(), []byte(`{"defaultModel":"site:gpt-image-2.5"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	Reset()
	st := Get()
	if st.DefaultModel != DefaultSiteImageModelRef {
		t.Fatalf("expected legacy site:gpt-image-2.5 to migrate to %q, got %q", DefaultSiteImageModelRef, st.DefaultModel)
	}
	if st.DefaultModelMigratedVersion != CurrentDefaultModelMigration {
		t.Fatalf("expected migration marker %q, got %q", CurrentDefaultModelMigration, st.DefaultModelMigratedVersion)
	}

	// 3. After migration, explicit user switch back to site:gpt-image-2.5 persists across reload.
	if _, err := Update(func(s *Settings) error {
		s.DefaultModel = "site:gpt-image-2.5"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	Reset()
	if st2 := Get(); st2.DefaultModel != "site:gpt-image-2.5" {
		t.Fatalf("expected post-migration manual override to persist, got %q", st2.DefaultModel)
	}

	// 4. Legacy custom BYOK provider defaultModel is preserved untouched.
	if err := os.WriteFile(appdir.Settings(), []byte(`{"defaultModel":"openai:gpt-image-1"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	Reset()
	if st3 := Get(); st3.DefaultModel != "openai:gpt-image-1" || st3.DefaultModelMigratedVersion != CurrentDefaultModelMigration {
		t.Fatalf("expected custom BYOK defaultModel preserved, got model=%q migrated=%q", st3.DefaultModel, st3.DefaultModelMigratedVersion)
	}
}

func TestHealPollutedSettingsRepairsDeadLoopbackAndDeletedTempPaths(t *testing.T) {
	home := t.TempDir()
	appdir.SetRoot(home)
	Reset()
	t.Cleanup(func() {
		appdir.SetRoot("")
		Reset()
	})
	t.Setenv("HANDRAW_ALLOW_LOCAL_SITE", "")

	realVaultA := filepath.Join(home, "vault-a")
	realVaultB := filepath.Join(home, "vault-b")
	if err := os.MkdirAll(realVaultA, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(realVaultB, 0o755); err != nil {
		t.Fatal(err)
	}

	deletedTestWorks := filepath.Join(os.TempDir(), "TestRunSitePersistsRemoteURL731634969", "001")
	deletedTempVault := filepath.Join(os.TempDir(), "hw129_7va2mady", "demo-vault")

	// 1. Dead loopback httptest URL + deleted Go test temp worksDir + deleted temp vaults heal cleanly.
	s := Defaults()
	s.SiteBase = "http://127.0.0.1:55944"
	s.WorksDir = deletedTestWorks
	s.ArticleVaultDir = deletedTempVault
	s.ArticleVaultDirs = []string{realVaultA, deletedTempVault, realVaultB}

	changed := healPollutedSettings(&s, func(addr string) bool { return false })
	if !changed {
		t.Fatal("expected healPollutedSettings to report dirty=true")
	}
	if s.SiteBase != Defaults().SiteBase {
		t.Fatalf("expected dead loopback siteBase healed to %q, got %q", Defaults().SiteBase, s.SiteBase)
	}
	if s.WorksDir != appdir.DefaultWorks() {
		t.Fatalf("expected deleted temp worksDir healed to %q, got %q", appdir.DefaultWorks(), s.WorksDir)
	}
	if want := []string{realVaultA, realVaultB}; !reflect.DeepEqual(s.ArticleVaultDirs, want) {
		t.Fatalf("expected real vaults preserved and dead temp vault pruned, got %v want %v", s.ArticleVaultDirs, want)
	}
	if s.ArticleVaultDir != realVaultA {
		t.Fatalf("expected active ArticleVaultDir to fall back to %q, got %q", realVaultA, s.ArticleVaultDir)
	}

	// 2. Live local dev server on loopback OR custom HTTPS domain is preserved.
	liveDev := Defaults()
	liveDev.SiteBase = "http://127.0.0.1:3000"
	if healPollutedSettings(&liveDev, func(addr string) bool { return addr == "127.0.0.1:3000" }) {
		t.Fatal("expected live local dev server to remain untouched")
	}
	if liveDev.SiteBase != "http://127.0.0.1:3000" {
		t.Fatalf("unexpected siteBase change: %q", liveDev.SiteBase)
	}

	customHTTPS := Defaults()
	customHTTPS.SiteBase = "https://mirror.example.com"
	customHTTPS.WorksDir = filepath.FromSlash("/data/user-custom-works-dir")
	if healPollutedSettings(&customHTTPS, func(string) bool { return false }) {
		t.Fatal("expected custom HTTPS domain and non-temp user folder to remain untouched")
	}
}

func TestHealUnwritableWorksDirFallsBackAndPreservesLegacy(t *testing.T) {
	tmp := t.TempDir()
	appdir.SetRoot(tmp)
	t.Cleanup(func() { appdir.SetRoot("") })

	lockedWorks := filepath.Join(tmp, "locked-works")
	if err := os.MkdirAll(lockedWorks, 0o755); err != nil {
		t.Fatal(err)
	}
	s := Defaults()
	s.WorksDir = lockedWorks

	changed := healUnwritableWorksDir(&s, func(dir string) bool {
		return !strings.EqualFold(filepath.Clean(dir), filepath.Clean(lockedWorks))
	})
	if !changed {
		t.Fatal("expected healUnwritableWorksDir to relocate unwritable WorksDir")
	}
	if strings.EqualFold(filepath.Clean(s.WorksDir), filepath.Clean(lockedWorks)) {
		t.Fatalf("WorksDir must not remain on unwritable path %q", lockedWorks)
	}
	if len(s.LegacyWorksDirs) != 1 || !strings.EqualFold(filepath.Clean(s.LegacyWorksDirs[0]), filepath.Clean(lockedWorks)) {
		t.Fatalf("expected old WorksDir recorded in LegacyWorksDirs, got %+v", s.LegacyWorksDirs)
	}
}

func TestImageConcurrencyLimit(t *testing.T) {
	for configured, want := range map[int]int{-1: 0, 0: 0, 1: 1, 4: 4, 8: 8, 15: 15, 16: 15} {
		p := Provider{MaxConcurrency: configured}
		if got := p.EffectiveMaxConcurrency(); got != want {
			t.Errorf("configured %d: got %d, want %d", configured, got, want)
		}
	}
}
