//go:build !windows

package updater

import (
	"os"
	"path/filepath"
)

// replaceFile atomically moves from over to and fsyncs the target directory.
func replaceFile(from, to string) error {
	if err := os.Rename(from, to); err != nil {
		return err
	}
	syncDir(filepath.Dir(to))
	return nil
}

func syncDir(dir string) {
	f, err := os.Open(dir)
	if err != nil {
		return
	}
	_ = f.Sync()
	_ = f.Close()
}

func policyRefused(error) bool { return false }
