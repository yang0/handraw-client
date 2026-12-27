package skills

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func buildTestZip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create %s: %v", name, err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatalf("zip write %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return buf.Bytes()
}

func TestSmartSourceParseInputs(t *testing.T) {
	cases := []struct {
		in      string
		kind    string
		owner   string
		repo    string
		branch  string
		subpath string
		filter  string
	}{
		{"owner/repo", "github", "owner", "repo", "", "", ""},
		{"npx skills add acme/dbs-skills --skill dbs-action", "github", "acme", "dbs-skills", "", "", "dbs-action"},
		{"https://github.com/acme/toolbox/tree/dev/skills/writer", "github", "acme", "toolbox", "dev", "skills/writer", ""},
		{"https://atomgit.com/yang0/handraw-skills", "atomgit", "yang0", "handraw-skills", "", "", ""},
		{"https://atomgit.com/yang0/handraw-skills/tree/main/skills/writer", "atomgit", "yang0", "handraw-skills", "main", "skills/writer", ""},
		{"https://api.atomgit.com/api/v5/repos/yang0/handraw-skills/raw/skills/writer/SKILL.md?ref=main", "atomgit", "yang0", "handraw-skills", "main", "skills/writer", ""},
		{"https://gitee.com/acme/cn-skills", "gitee", "acme", "cn-skills", "", "", ""},
	}
	for _, tc := range cases {
		ps, err := ParseSmartSourceInput(tc.in)
		if err != nil {
			t.Fatalf("ParseSmartSourceInput(%q) err=%v", tc.in, err)
		}
		if ps.Kind != tc.kind || ps.Owner != tc.owner || ps.Repo != tc.repo || ps.Branch != tc.branch || ps.Subpath != tc.subpath || ps.SkillFilter != tc.filter {
			t.Fatalf("ParseSmartSourceInput(%q) = %+v, want kind=%s owner=%s repo=%s br=%s sub=%s filter=%s",
				tc.in, ps, tc.kind, tc.owner, tc.repo, tc.branch, tc.subpath, tc.filter)
		}
	}
}

func TestSmartSourceScanMultiSkillZipAndRouterHeuristic(t *testing.T) {
	raw := buildTestZip(t, map[string]string{
		"dbs-repo-main/README.md": "# DBS Commercial Toolkit\nA multi-skill suite.",
		"dbs-repo-main/skills/dbs/SKILL.md": `---
name: dbs
description: 商业工具箱技能调度台，自动调度 dbs-action 与 dbs-jtbd
---
根据用户问题调度 dbs-action 和 dbs-jtbd。`,
		"dbs-repo-main/skills/dbs-action/SKILL.md": `---
name: dbs-action
description: 用阿德勒心理学诊断执行阻滞
---
诊断拖延问题。`,
		"dbs-repo-main/skills/dbs-jtbd/SKILL.md": `---
name: dbs-jtbd
description: 用 Jobs to Be Done 分析顾客动机
---
分析切换方案力量。`,
		"dbs-repo-main/skills/dbs-jtbd/references/guide.md": "JTBD reference notes",
	})

	bundle, err := ScanUploadedBytes("dbs-repo.zip", raw, "plan_test_1")
	if err != nil {
		t.Fatalf("ScanUploadedBytes failed: %v", err)
	}
	defer func() {
		if bundle.OwnsStageDir {
			_ = os.RemoveAll(bundle.StageDir)
		}
	}()

	if len(bundle.StandardSkills) != 3 {
		t.Fatalf("expected 3 skills scanned, got %d", len(bundle.StandardSkills))
	}
	groups := AnalyzeSuiteHeuristic(bundle)
	if len(groups) != 1 {
		t.Fatalf("expected 1 router group, got %+v", groups)
	}
	g := groups[0]
	if g.SuiteKind != SuiteKindRouter || g.EntryID != "dbs" || len(g.SubIDs) != 2 {
		t.Fatalf("expected router entry=dbs with 2 subs, got %+v", g)
	}
}

func TestSmartSourceScanCollectionHeuristicAndFallbackDocs(t *testing.T) {
	// 1. Peer tool collection (no single router)
	rawCol := buildTestZip(t, map[string]string{
		"baoyu-main/skills/baoyu-comic/SKILL.md": "---\nname: baoyu-comic\ndescription: 生成知识漫画\n---\n画漫画",
		"baoyu-main/skills/baoyu-slide/SKILL.md": "---\nname: baoyu-slide\ndescription: 生成PPT幻灯片\n---\n做幻灯片",
	})
	bCol, err := ScanUploadedBytes("baoyu.zip", rawCol, "plan_col")
	if err != nil {
		t.Fatalf("scan collection failed: %v", err)
	}
	defer os.RemoveAll(bCol.StageDir)
	groups := AnalyzeSuiteHeuristic(bCol)
	if len(groups) != 1 || groups[0].SuiteKind != SuiteKindCollection || groups[0].EntryID != "" || len(groups[0].SubIDs) != 2 {
		t.Fatalf("expected collection suite without entry, got %+v", groups)
	}

	// 2. Non-standard repo (0 SKILL.md, only README + prompts)
	rawNonStd := buildTestZip(t, map[string]string{
		"prompt-repo-main/README.md":          "# Writing Prompts\nCollection of viral copywriting prompts.",
		"prompt-repo-main/prompts/headline.md": "Write punchy titles with concrete numbers.",
	})
	bNon, err := ScanUploadedBytes("prompt-repo.zip", rawNonStd, "plan_nonstd")
	if err != nil {
		t.Fatalf("scan non-standard failed: %v", err)
	}
	defer os.RemoveAll(bNon.StageDir)
	if len(bNon.StandardSkills) != 0 || len(bNon.FallbackDocs) < 2 {
		t.Fatalf("expected 0 standard skills and >=2 fallback docs, got std=%d docs=%d", len(bNon.StandardSkills), len(bNon.FallbackDocs))
	}
}

func TestHierarchyMetaSuiteToggleAndRemove(t *testing.T) {
	mgr := New(filepath.Join(t.TempDir(), "skills"))
	_, err := mgr.InstallInlineWithMeta("dbs", "DBS调度台", "商业调度入口", "Body entry", InstallMetaOptions{
		SuiteID:   "dbs",
		SuiteName: "商业工具箱",
		SuiteKind: SuiteKindRouter,
		Role:      SkillRoleEntry,
	})
	if err != nil {
		t.Fatalf("install entry: %v", err)
	}
	_, err = mgr.InstallInlineWithMeta("dbs-action", "执行诊断", "诊断拖延", "Body sub", InstallMetaOptions{
		SuiteID:   "dbs",
		SuiteName: "商业工具箱",
		SuiteKind: SuiteKindRouter,
		Role:      SkillRoleSub,
		ParentID:  "dbs",
	})
	if err != nil {
		t.Fatalf("install sub: %v", err)
	}

	if _, err := mgr.SetSuiteEnabled("dbs", false); err != nil {
		t.Fatalf("SetSuiteEnabled(false): %v", err)
	}
	skSub, err := mgr.Get("dbs-action")
	if err != nil || skSub.Enabled || skSub.Role != SkillRoleSub || skSub.SuiteID != "dbs" {
		t.Fatalf("unexpected sub state after suite disable: %+v err=%v", skSub, err)
	}

	if err := mgr.ResetAllHierarchy(); err != nil {
		t.Fatalf("ResetAllHierarchy: %v", err)
	}
	skSub2, _ := mgr.Get("dbs-action")
	if skSub2.SuiteID != "" || skSub2.Role != SkillRoleStandalone {
		t.Fatalf("expected flattened standalone after reset, got %+v", skSub2)
	}
}
