package prompt

import (
	"strings"
	"testing"

	"github.com/yang0/handraw-client/internal/resources"
)

func TestCheckTraitViolations(t *testing.T) {
	clean := "粗黑钢笔勾线，略微颤抖的手绘轮廓，暖白纸面水彩晕染，少量朱红点缀色，大面积留白。"
	if got := CheckTraitViolations(clean); len(got) != 0 {
		t.Fatalf("clean zh traits flagged: %v", got)
	}
	cleanEn := "Minimalist editorial ink linework, warm off-white paper grain, muted vermilion accent, manual wash texture."
	if got := CheckTraitViolations(cleanEn); len(got) != 0 {
		t.Fatalf("clean en traits flagged (word boundary check): %v", got)
	}
	dirty := "白色长裙的年轻女孩站在花田里手里拿着咖啡杯和雨伞，a woman wearing a dress with a coffee cup"
	got := CheckTraitViolations(dirty)
	if len(got) < 5 {
		t.Fatalf("expected subject violations, got %v", got)
	}
}

func TestSanitizeStyleTraitsForSubjectAndBuildGuard(t *testing.T) {
	fb027Traits := "爱德华时代复古时尚墨水插画风、精美利落的钢笔排线与羽化阴影、典雅复古的礼帽长裙剪影、极简复古蓝与芥末黄点缀平涂、大面积呼吸感留白与诗意文学氛围。"
	cleaned, stripped := SanitizeStyleTraitsForSubject(fb027Traits)
	if !stripped {
		t.Fatalf("expected FB-027 traits to strip dress/hat clause")
	}
	if strings.Contains(cleaned, "礼帽") || strings.Contains(cleaned, "长裙") {
		t.Fatalf("expected hat/dress removed from FB-027 traits, got: %q", cleaned)
	}
	if !strings.Contains(cleaned, "精美利落的钢笔排线与羽化阴影") || !strings.Contains(cleaned, "极简复古蓝与芥末黄点缀平涂") {
		t.Fatalf("expected visual traits preserved, got: %q", cleaned)
	}

	fg001Traits := "80年代末日本黑暗赛博朋克OVA赛璐珞动画风、锐利手绘勾线、冷艳魅惑的女性肖像与黄金时代动画胶片质感。"
	cleanedFG, strippedFG := SanitizeStyleTraitsForSubject(fg001Traits)
	if !strippedFG || strings.Contains(cleanedFG, "女性肖像") || !strings.Contains(cleanedFG, "黄金时代动画胶片质感") {
		t.Fatalf("expected FG-001 to strip female portrait half while preserving film grain, got: %q", cleanedFG)
	}

	p := (&resources.Pack{}).WithCustom([]resources.Style{
		{
			Number:         "FB-027",
			GenerationName: "Edwardian Vintage Ink Fashion Editorial",
			Reference:      "Edwardian Vintage Ink Fashion Editorial",
			Traits:         fb027Traits,
		},
	}, nil)
	res, err := Build(p, DefaultRules(), Input{
		Style: "FB-027",
		Theme: "层层阶梯边坡工程，男性工程师站在平台俯瞰岩土挡墙与截水沟",
		Mode:  "graphic-text",
	})
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	if strings.Contains(res.Primary, "典雅复古的礼帽长裙剪影") {
		t.Fatalf("expected dress/hat silhouette stripped from built prompt, got: %s", res.Primary)
	}
	if !strings.Contains(res.Primary, "主体忠实约束") || !strings.Contains(res.Primary, "男性工程师") {
		t.Fatalf("expected subject fidelity guard and original theme preserved, got: %s", res.Primary)
	}

	// FB-028 legacy traits with concrete character/pet/studio must be stripped (#303).
	fb028Dirty := "松散墨水线条与水粉手绘插画风、率性写意的笔触排线、大头蓬松卷发与胡须大叔与宠物鸭子、温馨充满故事感的欧式生活日常画室。"
	cleaned28, stripped28 := SanitizeStyleTraitsForSubject(fb028Dirty)
	if !stripped28 || strings.Contains(cleaned28, "大叔") || strings.Contains(cleaned28, "宠物鸭子") || strings.Contains(cleaned28, "生活日常画室") {
		t.Fatalf("expected FB-028 character/pet/studio stripped, got: %q", cleaned28)
	}
	if !strings.Contains(cleaned28, "松散墨水线条与水粉手绘插画风") || !strings.Contains(cleaned28, "率性写意的笔触排线") {
		t.Fatalf("expected FB-028 visual traits preserved, got: %q", cleaned28)
	}

	// SuppressStyleRefIsolation must omit blanket "所附图片仅用于参考画风" when subject/gallery refs are present (#303).
	resSup, err := Build(p, DefaultRules(), Input{
		Style:                     "FB-027",
		Theme:                     "全身单人插画",
		Mode:                      "pure-image",
		SuppressStyleRefIsolation: true,
	})
	if err != nil {
		t.Fatalf("Build with SuppressStyleRefIsolation failed: %v", err)
	}
	if strings.Contains(resSup.Primary, "所附图片仅用于参考画风") || strings.Contains(resSup.Primary, "不要使用、复制或延续参考图中的任何主体") {
		t.Fatalf("expected blanket style-ref isolation suppressed, got: %s", resSup.Primary)
	}
}
