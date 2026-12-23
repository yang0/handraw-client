package server

import (
	"strings"
	"testing"
)

func TestNovelRewriteTargetMode(t *testing.T) {
	for _, tc := range []struct {
		mode                string
		fixed, source, want int
	}{
		{"half", 0, 3011, 1506}, {"half", 2500, 100, 50}, {"", 1800, 5000, 2500},
		{"fixed", 1800, 5000, 1800}, {"", 2300, 5000, 2300}, {"half", 0, 20000, 10000},
	} {
		r := NovelAdaptationRecipe{TargetMode: tc.mode, TargetRunes: tc.fixed}
		if got := r.rewriteTarget(tc.source); got != tc.want {
			t.Errorf("%+v got %d", tc, got)
		}
	}
}

func TestNovelRewriteInstalledSkills(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	mgr := srv.skillsManager()
	r := defaultNovelStudioRecipe("改写")
	r.Preset = "custom"
	r.SkillIDs = []string{"pace-test", "dialog-test"}
	for _, id := range r.SkillIDs {
		if _, err := mgr.InstallInline(id, id, "写作规则", "rule-"+id, "test"); err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	if err := saveAdaptationRecipe(dir, r.Name, r); err != nil {
		t.Fatal(err)
	}
	loaded := loadAdaptationRecipe(dir, r.Name)
	rules, err := srv.rewriteSkillRules(loaded)
	if err != nil || !strings.Contains(rules, "rule-pace-test") || !strings.Contains(rules, "rule-dialog-test") || loaded.TargetMode != "half" {
		t.Fatalf("rules %q error %v", rules, err)
	}
	if _, err := mgr.SetEnabled("pace-test", false); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.rewriteSkillRules(loaded); err == nil {
		t.Fatal("disabled skill accepted")
	}
	loaded.Preset = "comic_drama"
	if rules, err := srv.rewriteSkillRules(loaded); err != nil || rules != "" {
		t.Fatal("skill leaked into built-in preset")
	}
}
