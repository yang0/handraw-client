package settings

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yang0/handraw-client/internal/appdir"
)

func TestRepairedOutputRetainsExistingWorksOnly(t *testing.T) {
	root := t.TempDir()
	appdir.SetRoot(root)
	t.Cleanup(func() { appdir.SetRoot("") })
	parent := filepath.Join(t.TempDir(), "TestRunSiteFixture")
	prev := filepath.Join(parent, "001")
	if err := os.MkdirAll(prev, 0700); err != nil {
		t.Fatal(err)
	}
	s := Defaults()
	s.WorksDir = prev
	for i := 0; i < 2; i++ {
		if !healPollutedSettings(&s, nil) || s.WorksDir != appdir.DefaultWorks() {
			t.Fatal("new works were not redirected")
		}
		if len(s.LegacyWorksDirs) != 1 || s.LegacyWorksDirs[0] != prev {
			t.Fatalf("only the old works directory should be readable: %v", s.LegacyWorksDirs)
		}
		s.WorksDir = prev
	}
	s.WorksDir = filepath.Join(parent, "missing")
	healPollutedSettings(&s, nil)
	if len(s.LegacyWorksDirs) != 1 || s.LegacyWorksDirs[0] != prev {
		t.Fatal("missing directory added to the allowlist")
	}
}

func TestHealPollutedSettingsPrunesDeletedTempLegacyWorksDirs(t *testing.T) {
	root := t.TempDir()
	appdir.SetRoot(root)
	t.Cleanup(func() { appdir.SetRoot("") })

	realLegacy := t.TempDir()
	deadTempTest := filepath.Join(os.TempDir(), "TestRunSitePersistsRemoteURLBeforeDownload999999", "001")
	_ = os.RemoveAll(deadTempTest)

	s := Defaults()
	s.LegacyWorksDirs = []string{realLegacy, deadTempTest}
	if !healPollutedSettings(&s, nil) {
		t.Fatal("expected healPollutedSettings to report dirty when pruning deleted temp test legacy dir")
	}
	if len(s.LegacyWorksDirs) != 1 || s.LegacyWorksDirs[0] != realLegacy {
		t.Fatalf("expected only realLegacy kept, got %v", s.LegacyWorksDirs)
	}
}
