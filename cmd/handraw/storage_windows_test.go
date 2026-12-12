package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yang0/handraw-client/internal/appdir"
	"github.com/yang0/handraw-client/internal/storagehealth"
)

func TestStorageLockAndPointer(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	t.Setenv("HANDRAW_HOME", "")
	a, e := lockStorage(false)
	if e != nil {
		t.Fatal(e)
	}
	if b, e := lockStorage(true); e == nil {
		b.Close()
		t.Fatal("second process can migrate")
	}
	a.Close()
	b, e := lockStorage(true)
	if e != nil {
		t.Fatal(e)
	}
	defer b.Close()
	if c, e := lockStorage(false); e == nil {
		c.Close()
		t.Fatal("migration allows another user")
	}
	plan := storagehealth.Plan{Source: t.TempDir(), Parent: t.TempDir()}
	if e = storagehealth.Queue(plan); e != nil {
		t.Fatal(e)
	}
	if got, e := storagehealth.Pending(); e != nil || got != plan {
		t.Fatal(got, e)
	}
	if e = storagehealth.Cancel(); e != nil {
		t.Fatal(e)
	}
	for _, v := range []string{plan.Source, plan.Parent} {
		if e = storagehealth.Pin(v); e != nil {
			t.Fatal(e)
		}
		data, e := os.ReadFile(filepath.Join(appdir.ControlDir(), "data-dir.txt"))
		if e != nil || string(data) != v+"\n" {
			t.Fatal(e)
		}
	}
}
