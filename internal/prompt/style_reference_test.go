package prompt

import (
	"strings"
	"testing"

	"github.com/yang0/handraw-client/internal/resources"
)

func TestStyleReferenceAcrossPromptModes(t *testing.T) {
	r := DefaultRules()
	for _, ref := range []string{"", " 自建画风。 ", "灵感复刻提取", "MY-S-012", "usr-420", "水墨长卷", "Ink Scroll", "真实作者"} {
		p := (&resources.Pack{}).WithCustom([]resources.Style{
			{Number: "MY-S-012", CommunityCode: "USR-420", GenerationName: "Ink Scroll", NameZh: "水墨长卷", Reference: ref, Traits: "淡墨晕染，纸张肌理", Source: "mine"},
			{Number: "MY-S-013", GenerationName: "Pastel", Reference: "灵感复刻提取"},
		}, []resources.Layout{{ID: "SB-007", Name: "对角切割", NameEn: "Split", PromptZh: "双格。", PromptEn: "Two panels."}})
		for _, in := range []Input{
			{Theme: "山间云海", Mode: "pure-image", Redraw: true},
			{Theme: "Mist", Mode: "graphic-text"},
			{Theme: "江岸", Mode: "poster", Layout: "SB-007"},
			{Theme: "Paper", Mode: "graphic-text", Layout: "SB-007"},
			{Theme: "我在山中。", OrderedComicText: true},
			{Theme: "我在山中。", OrderedComicText: true, Layout: "SB-007"},
		} {
			in.Style, in.Style2 = "MY-S-012", "MY-S-013"
			out, err := Build(p, r, in)
			if err != nil {
				t.Fatal(err)
			}
			for _, v := range []string{out.Zh, out.En, ForGeneration(out, r)} {
				if v == "" {
					continue
				}
				if strings.Contains(v, "自建画风") || strings.Contains(v, "灵感复刻提取") || strings.Contains(v, "Pastel（）") || strings.Contains(v, "Pastel ()") ||
					strings.Count(v, "Ink Scroll") != 1 || !strings.Contains(v, "Pastel") || !strings.Contains(v, in.Theme) {
					t.Fatalf("%q: unexpected metadata %s", ref, v)
				}
				hasRef := strings.Contains(v, "参考作者/风格名称") || strings.Contains(v, "Reference author/style name")
				if hasRef != (ref == "真实作者") || hasRef != strings.Contains(v, "真实作者") {
					t.Fatalf("%q: reference %s", ref, v)
				}
			}
		}
	}
}
