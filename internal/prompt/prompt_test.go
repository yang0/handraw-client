package prompt

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yang0/handraw-client/internal/resources"
)

func skillRoot(t *testing.T) string {
	root := os.Getenv("HANDRAW_SKILL_DIR")
	if root == "" {
		t.Skip("HANDRAW_SKILL_DIR not set; skipping local skill golden test")
	}
	if _, err := os.Stat(filepath.Join(root, "skills", "handdraw-style-prompter", "references", "styles.json")); err != nil {
		t.Skip("skill checkout not available")
	}
	return root
}

// TestGolden checks the Skill's golden cases when the resource pack provides them.
func TestGolden(t *testing.T) {
	root := skillRoot(t)
	golden := filepath.Join(root, "tests", "fixtures", "prompt_golden.json")
	b, err := os.ReadFile(golden)
	if err != nil {
		t.Skip("no golden file yet")
	}
	var file struct {
		Cases []struct {
			Name     string `json:"name"`
			Input    struct {
				Style, Layout, Color, Theme, Ratio, Subject, Text, Model, Mode, Language *string
				Redraw                                                                   bool
			} `json:"input"`
			Expected struct {
				Zh       string `json:"zh"`
				En       string `json:"en"`
				Kind     string `json:"kind"`
				Language string `json:"language"`
			} `json:"expected"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(b, &file); err != nil {
		t.Fatal(err)
	}
	packDir := os.Getenv("HANDRAW_PACK_DIR")
	if packDir == "" {
		packDir = filepath.Join(root, "dist", "client-resources")
	}
	if _, err := os.Stat(filepath.Join(packDir, "manifest.json")); err != nil {
		packDir = root
	}
	p, err := resources.Load(packDir)
	if err != nil {
		t.Fatal(err)
	}
	rules := RulesFrom(p.Rules)
	s := func(v *string) string {
		if v == nil {
			return ""
		}
		return *v
	}
	if len(file.Cases) == 0 {
		t.Fatal("golden file has no cases")
	}
	for i, c := range file.Cases {
		in := Input{Style: s(c.Input.Style), Layout: s(c.Input.Layout), Color: s(c.Input.Color), Theme: s(c.Input.Theme),
			Ratio: s(c.Input.Ratio), Subject: s(c.Input.Subject), Text: s(c.Input.Text), Model: s(c.Input.Model),
			Mode: s(c.Input.Mode), Language: s(c.Input.Language), Redraw: c.Input.Redraw}
		if c.Expected.Kind == "layout" {
			for _, lang := range []string{"zh", "en"} {
				in2 := in
				in2.Language = lang
				res, err := Build(p, rules, in2)
				if err != nil {
					t.Errorf("case %d %s: %v", i, c.Name, err)
					continue
				}
				want := c.Expected.Zh
				if lang == "en" {
					want = c.Expected.En
				}
				if want != "" && res.Primary != want {
					t.Errorf("case %d %s %s:\n got  %q\n want %q", i, c.Name, lang, res.Primary, want)
				}
			}
			continue
		}
		res, err := Build(p, rules, in)
		if err != nil {
			t.Errorf("case %d %s: %v", i, c.Name, err)
			continue
		}
		if res.Zh != c.Expected.Zh {
			t.Errorf("case %d %s zh:\n got  %q\n want %q", i, c.Name, res.Zh, c.Expected.Zh)
		}
		if res.En != c.Expected.En {
			t.Errorf("case %d %s en:\n got  %q\n want %q", i, c.Name, res.En, c.Expected.En)
		}
	}
	t.Logf("checked %d golden cases against %s", len(file.Cases), packDir)
}

// TestAgainstPython runs the real prompt_style.py for a few inputs.
func TestAgainstPython(t *testing.T) {
	root := skillRoot(t)
	py, err := exec.LookPath("python")
	if err != nil {
		t.Skip("python not found")
	}
	p, err := resources.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	rules := RulesFrom(p.Rules)
	script := filepath.Join(root, "skills", "handdraw-style-prompter", "scripts", "prompt_style.py")
	cases := []Input{
		{Style: "FA-001", Theme: "猫咪在咖啡馆喝咖啡"},
		{Style: "FB-020", Color: "C-15", Theme: "秋日桂花野餐"},
		{Style: "FC-010", Color: "C-01+C-12", Theme: "城市夜跑", Ratio: "3:4"},
		{Layout: "SC-008", Style: "FB-020", Color: "C-15", Theme: "秋日桂花野餐"},
		{Layout: "IG-001", Theme: "Coffee brewing guide"},
		{Style: "FI-001", Theme: "Cyberpunk street on a rainy night", Redraw: true},
		{Style: "FE-048", Theme: "春节", Mode: "graphic-text"},
		{Color: "C-03", Theme: "海边日落"},
	}
	for _, in := range cases {
		args := []string{"-X", "utf8", script}
		if in.Style != "" {
			args = append(args, "--style", in.Style)
		}
		if in.Layout != "" {
			args = append(args, "--layout", in.Layout)
		}
		if in.Color != "" {
			args = append(args, "--color", in.Color)
		}
		if in.Ratio != "" {
			args = append(args, "--ratio", in.Ratio)
		}
		if in.Redraw {
			args = append(args, "--redraw")
		}
		if in.Mode != "" {
			args = append(args, "--mode", in.Mode)
		}
		args = append(args, "--theme", in.Theme)
		out, err := exec.Command(py, args...).Output()
		if err != nil {
			t.Fatalf("python %v: %v", args, err)
		}
		text := strings.ReplaceAll(string(out), "\r\n", "\n")
		res, err := Build(p, rules, in)
		if err != nil {
			t.Fatal(err)
		}
		// Python prints absolute local reference paths; ours are pack-relative.
		if res.ReferenceImage != "" {
			abs := filepath.Join(root, filepath.FromSlash(res.ReferenceImage))
			text = strings.ReplaceAll(text, abs, res.ReferenceImage)
		}
		if in.Layout != "" {
			if !strings.Contains(text, "\nPrompt:\n"+res.Primary+"\n") {
				t.Errorf("layout %v mismatch:\npython:\n%s\ngo:\n%s", in, text, res.Primary)
			}
			continue
		}
		if !strings.Contains(text, "中文提示词：\n"+res.Zh+"\n") {
			t.Errorf("zh %v mismatch:\npython:\n%s\ngo:\n%s", in, text, res.Zh)
		}
		if !strings.Contains(text, "English prompt:\n"+res.En+"\n") {
			t.Errorf("en %v mismatch:\npython:\n%s\ngo:\n%s", in, text, res.En)
		}
	}
}

func TestBuildLogoLayoutForcesPureImageMode(t *testing.T) {
	dir := t.TempDir()
	if err := resources.EnsureBuiltin(dir); err != nil {
		t.Fatalf("EnsureBuiltin failed: %v", err)
	}
	p, err := resources.Load(dir)
	if err != nil {
		t.Fatalf("resources.Load failed: %v", err)
	}
	rules := DefaultRules()
	res, err := Build(p, rules, Input{
		Style:  "FA-002",
		Layout: "LG-001",
		Color:  "C-01",
		Theme:  "手绘风咖啡馆品牌标志",
		Mode:   "graphic-text", // Even if caller asks for graphic-text, Logo layout must stay pure-image!
	})
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	if res.GraphicText {
		t.Fatalf("expected GraphicText=false for logo layout, got true")
	}
	if strings.Contains(res.Primary, rules.GraphicTextSuffix) || strings.Contains(res.Primary, "文字参与构图") {
		t.Fatalf("logo layout prompt must NOT include GraphicTextSuffix, got: %s", res.Primary)
	}
	if !strings.Contains(res.Primary, rules.LogoDesignInstruction) {
		t.Fatalf("logo layout prompt must include LogoDesignInstruction %q, got: %s", rules.LogoDesignInstruction, res.Primary)
	}
	if !strings.Contains(res.Primary, "独立图形标志") {
		t.Fatalf("logo layout prompt must include layout definition, got: %s", res.Primary)
	}
}

func TestComicStoryboardNarrationAndBubbleParams(t *testing.T) {
	dir := t.TempDir()
	if err := resources.EnsureBuiltin(dir); err != nil {
		t.Fatalf("EnsureBuiltin failed: %v", err)
	}
	p, err := resources.Load(dir)
	if err != nil {
		t.Fatalf("resources.Load failed: %v", err)
	}
	rules := DefaultRules()
	const narrTag = "【在图片上方或底部有清晰的旁白陈述】"
	const bubTag = "【气泡文字清晰】"

	// 1. Both checked on SB-002 -> stitches both keywords.
	resBoth, err := Build(p, rules, Input{
		Style:          "FA-002",
		Layout:         "SB-002",
		Theme:          "雨夜破庙对峙，少年拔剑",
		Mode:           "graphic-text",
		ComicNarration: true,
		ComicBubble:    true,
	})
	if err != nil {
		t.Fatalf("Build both failed: %v", err)
	}
	if !strings.Contains(resBoth.Primary, narrTag) || !strings.Contains(resBoth.Primary, bubTag) {
		t.Fatalf("expected both comic tags in SB-002 prompt, got: %s", resBoth.Primary)
	}

	// 2. Only narration checked -> stitches narration only.
	resNarrOnly, err := Build(p, rules, Input{
		Style:          "FA-002",
		Layout:         "SB-002",
		Theme:          "雨夜破庙对峙",
		Mode:           "graphic-text",
		ComicNarration: true,
		ComicBubble:    false,
	})
	if err != nil {
		t.Fatalf("Build narr-only failed: %v", err)
	}
	if !strings.Contains(resNarrOnly.Primary, narrTag) || strings.Contains(resNarrOnly.Primary, bubTag) {
		t.Fatalf("expected only narration tag, got: %s", resNarrOnly.Primary)
	}

	// 3. Only bubble checked -> stitches bubble only.
	resBubOnly, err := Build(p, rules, Input{
		Style:          "FA-002",
		Layout:         "SB-002",
		Theme:          "雨夜破庙对峙",
		Mode:           "graphic-text",
		ComicNarration: false,
		ComicBubble:    true,
	})
	if err != nil {
		t.Fatalf("Build bubble-only failed: %v", err)
	}
	if strings.Contains(resBubOnly.Primary, narrTag) || !strings.Contains(resBubOnly.Primary, bubTag) {
		t.Fatalf("expected only bubble tag, got: %s", resBubOnly.Primary)
	}

	// 4. Non-comic layout (SC-001) must NOT stitch comic tags even if flags are true.
	resNonComic, err := Build(p, rules, Input{
		Style:          "FA-002",
		Layout:         "SC-001",
		Theme:          "手冲咖啡五步法",
		Mode:           "graphic-text",
		ComicNarration: true,
		ComicBubble:    true,
	})
	if err != nil {
		t.Fatalf("Build non-comic failed: %v", err)
	}
	if strings.Contains(resNonComic.Primary, narrTag) || strings.Contains(resNonComic.Primary, bubTag) {
		t.Fatalf("non-comic layout must not include comic tags, got: %s", resNonComic.Primary)
	}
}

func TestRulesFromIgnoresLegacyGraphicTextSuffix(t *testing.T) {
	want := DefaultRules().GraphicTextSuffix
	for _, tc := range []struct {
		name   string
		suffix string
	}{
		{
			name:   "v1_without_must_have_text",
			suffix: "【如果主题直白包含画面元素那就按主题出图，文案由你来升华，但是不要直接描述画面。 如果主题比较概念化，那么文案和主题尽量保持一致，如果文案较长由你提炼，由你先设计画面隐喻（人类和非人类都行）再出图   。    文字参与构图，图文一体】",
		},
		{
			name:   "v2_with_must_have_text",
			suffix: "【图片必须有文字。 如果主题直白包含画面元素那就按主题出图。如果用户提供了文案则直接使用，否则的话文案由你根据主题来升华，但是不要直接描述画面。 如果主题比较概念化，那么文案和主题尽量保持一致，如果文案较长由你提炼，由你先设计画面隐喻（人类和非人类都行）再出图   。    文字参与构图，图文一体】",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, _ := json.Marshal(map[string]any{
				"schema_version":      1,
				"reference_isolation": map[string]string{"zh": "iso-zh", "en": "iso-en"},
				"graphic_text_suffix": tc.suffix,
			})
			got := RulesFrom(raw)
			if got.GraphicTextSuffix != want {
				t.Fatalf("legacy suffix leaked through RulesFrom:\n got  %q\n want %q", got.GraphicTextSuffix, want)
			}
			if got.ReferenceIsolationZh != "iso-zh" {
				t.Fatalf("non-legacy field should still merge, got %q", got.ReferenceIsolationZh)
			}
		})
	}

	t.Run("custom_suffix_still_overrides", func(t *testing.T) {
		custom := "【自定义图文后缀】"
		raw, _ := json.Marshal(map[string]any{
			"graphic_text_suffix": custom,
		})
		got := RulesFrom(raw)
		if got.GraphicTextSuffix != custom {
			t.Fatalf("custom suffix should override, got %q", got.GraphicTextSuffix)
		}
	})
}


