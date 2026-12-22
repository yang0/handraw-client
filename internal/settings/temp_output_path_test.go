package settings

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yang0/handraw-client/internal/appdir"
)

func TestHealPollutedSettingsRepairsExistingGoTestOutputPath(t *testing.T) {
	root := t.TempDir()
	appdir.SetRoot(root)
	t.Cleanup(func() { appdir.SetRoot("") })
	work := filepath.Join(os.TempDir(), "TestRunSitePersistsRemoteURLBeforeDownloadAndRetriesWithoutDoubl731634969", "001")
	s := Defaults()
	s.WorksDir = work
	if !healPollutedSettings(&s, func(string) bool { return true }) {
		t.Fatal("expected polluted test path to be repaired")
	}
	if filepath.Clean(s.WorksDir) != filepath.Clean(appdir.DefaultWorks()) {
		t.Fatalf("worksDir=%q", s.WorksDir)
	}
}
