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
	narrTag := rules.ComicNarrationInstruction
	bubTag := rules.ComicBubbleInstruction

	if !strings.Contains(bubTag, "白色漫画对白气泡") || !strings.Contains(bubTag, "指向说话人") {
		t.Fatalf("ComicBubbleInstruction should carry clear speech-bubble directive, got: %s", bubTag)
	}
	if !strings.Contains(narrTag, "旁白框") || !strings.Contains(narrTag, "旁白陈述") {
		t.Fatalf("ComicNarrationInstruction should carry clear narration box directive, got: %s", narrTag)
	}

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

	// 4. Non-SB layout (SC-001) still honors explicit ComicNarration/ComicBubble flags (#980),
	//    and omits comic tags when both flags are false.
	resExplicitNonSB, err := Build(p, rules, Input{
		Style:          "FA-002",
		Layout:         "SC-001",
		Theme:          "雨夜对话分镜",
		Mode:           "graphic-text",
		ComicNarration: true,
		ComicBubble:    true,
	})
	if err != nil {
		t.Fatalf("Build non-SB explicit comic failed: %v", err)
	}
	if !strings.Contains(resExplicitNonSB.Primary, narrTag) || !strings.Contains(resExplicitNonSB.Primary, bubTag) {
		t.Fatalf("explicit comic flags on non-SB layout must include comic tags, got: %s", resExplicitNonSB.Primary)
	}

	resNonComic, err := Build(p, rules, Input{
		Style:          "FA-002",
		Layout:         "SC-001",
		Theme:          "手冲咖啡五步法",
		Mode:           "graphic-text",
		ComicNarration: false,
		ComicBubble:    false,
	})
	if err != nil {
		t.Fatalf("Build non-comic failed: %v", err)
	}
	if strings.Contains(resNonComic.Primary, narrTag) || strings.Contains(resNonComic.Primary, bubTag) || strings.Contains(resNonComic.Primary, "纯视觉无字漫画分镜") {
		t.Fatalf("non-comic layout with false flags must not include comic tags, got: %s", resNonComic.Primary)
	}

	// 5. Layout == "" with explicit ComicBubble/ComicNarration MUST emit ComicStoryboardTags (#980).
	resNoLayout, err := Build(p, rules, Input{
		Style:          "FA-002",
		Layout:         "",
		Theme:          "午夜来电，陈默惊恐接起电话",
		Mode:           "graphic-text",
		ComicNarration: true,
		ComicBubble:    true,
	})
	if err != nil {
		t.Fatalf("Build no-layout comic failed: %v", err)
	}
	if !strings.Contains(resNoLayout.Primary, narrTag) || !strings.Contains(resNoLayout.Primary, bubTag) {
		t.Fatalf("layout==\"\" with explicit comic flags must emit ComicStoryboardTags, got: %s", resNoLayout.Primary)
	}

	// 6. OrderedComicText == true MUST keep ComicStoryboardTags (both with SB-* layout and with Layout == "") (#980).
	resOrderedSB, err := Build(p, rules, Input{
		Style:            "FA-002",
		Layout:           "SB-002",
		Theme:            "旁白：「夜深了。」\n对白气泡（指向陈默）：「别信警察！」",
		Mode:             "graphic-text",
		OrderedComicText: true,
		ComicNarration:   true,
		ComicBubble:      true,
	})
	if err != nil {
		t.Fatalf("Build ordered SB failed: %v", err)
	}
	if !strings.Contains(resOrderedSB.Primary, narrTag) || !strings.Contains(resOrderedSB.Primary, bubTag) {
		t.Fatalf("OrderedComicText on SB-* must retain ComicStoryboardTags, got: %s", resOrderedSB.Primary)
	}
	if strings.Index(resOrderedSB.Primary, bubTag) >= strings.Index(resOrderedSB.Primary, "主题：") {
		t.Fatalf("ComicStoryboardTags must precede 主题： in OrderedComicText, got: %s", resOrderedSB.Primary)
	}

	resOrderedNoLayout, err := Build(p, rules, Input{
		Style:            "FA-002",
		Layout:           "",
		Theme:            "对白气泡（指向陈默）：「别信警察！」",
		Mode:             "graphic-text",
		OrderedComicText: true,
		ComicNarration:   false,
		ComicBubble:      true,
	})
	if err != nil {
		t.Fatalf("Build ordered no-layout failed: %v", err)
	}
	if !strings.Contains(resOrderedNoLayout.Primary, bubTag) {
		t.Fatalf("OrderedComicText with layout==\"\" and ComicBubble=true must include bubble directive, got: %s", resOrderedNoLayout.Primary)
	}
	if strings.Index(resOrderedNoLayout.Primary, bubTag) >= strings.Index(resOrderedNoLayout.Primary, "主题：") {
		t.Fatalf("ComicStoryboardTags must precede 主题： when layout==\"\", got: %s", resOrderedNoLayout.Primary)
	}

	// 7. Logo layout must still never include comic tags.
	resLogo, err := Build(p, rules, Input{
		Style:          "FA-002",
		Layout:         "LG-001",
		Theme:          "咖啡品牌标志",
		Mode:           "graphic-text",
		ComicNarration: true,
		ComicBubble:    true,
	})
	if err != nil {
		t.Fatalf("Build logo failed: %v", err)
	}
	if strings.Contains(resLogo.Primary, narrTag) || strings.Contains(resLogo.Primary, bubTag) {
		t.Fatalf("logo layout must not include comic tags, got: %s", resLogo.Primary)
	}
}

func TestHasExplicitNoTextIntentScriptNarrativeGuards(t *testing.T) {
	// Casual narrative / script lines must NOT trigger no-text mode (#980).
	falseCases := []string{
		"屏幕上没有字，只有不断跳动的来电红点。",
		"石碑上没有文字，风雪刮过斑驳的石面。",
		"他没有字迹，信封里只剩一把黑血黄铜钥匙。",
		"掌心里没有字条，只有一道裂口。",
		"白纸上没有一个字，也没有文字记载。",
		"墓碑上无字，唯有雨滴顺着石沿滑落。",
		"石碑上无文字，众人都愣住了。",
		"陈默低声说：“纸上没有字，不要字幕，别写字了。”",
		"他不写字，只是盯着墙上的挂钟。",
		"别让他写字，先把门关上。",
		"林遥翻开古籍，里面没有任何文字记录。",
	}
	for _, s := range falseCases {
		if HasExplicitNoTextIntent(s) {
			t.Errorf("narrative prose falsely triggered HasExplicitNoTextIntent: %q", s)
		}
	}

	// Explicit rendering instructions MUST still trigger no-text mode (#980).
	trueCases := []string{
		"纯图不要文字",
		"画面无字",
		"生成纯图无文字",
		"不要字幕",
		"画面没有文字",
		"图片里不要出现任何字",
		"生成没有文字的插画",
		"雪山日出，无文字",
		"水彩森林，画面里别加字",
	}
	for _, s := range trueCases {
		if !HasExplicitNoTextIntent(s) {
			t.Errorf("explicit no-text instruction missed by HasExplicitNoTextIntent: %q", s)
		}
	}
}

func TestRulesFromIgnoresLegacyWeakComicInstructions(t *testing.T) {
	want := DefaultRules()
	raw, _ := json.Marshal(map[string]any{
		"comic_narration_instruction": "【在图片上方或底部有清晰的旁白陈述】",
		"comic_bubble_instruction":    "【气泡文字清晰】",
	})
	got := RulesFrom(raw)
	if got.ComicBubbleInstruction != want.ComicBubbleInstruction {
		t.Fatalf("legacy weak bubble instruction leaked: got %q", got.ComicBubbleInstruction)
	}
	if got.ComicNarrationInstruction != want.ComicNarrationInstruction {
		t.Fatalf("legacy weak narration instruction leaked: got %q", got.ComicNarrationInstruction)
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


