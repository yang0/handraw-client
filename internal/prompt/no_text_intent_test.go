package prompt

import (
	"strings"
	"testing"

	"github.com/yang0/handraw-client/internal/resources"
)

func TestHasExplicitNoTextIntent(t *testing.T) {
	yes := []string{
		"秋日森林里的橘猫，不要有文字",
		"画一只柴犬，不要文字",
		"雨夜便利店门口，画面中不要出现任何文字",
		"水彩山景，不要字",
		"不要加字，只要纯图",
		"雪山日出，无文字",
		"极简咖啡杯，不要文案",
		"不带文字的温暖插画",
		"A cozy cabin in snow, no text",
		"Watercolor whale, without any text, warm light",
		"text-free editorial illustration of a cat",
		"画面里别加字",
		"禁止出现文字",
		"去掉所有文字",
	}
	for _, s := range yes {
		if !HasExplicitNoTextIntent(s) {
			t.Errorf("expected true for %q", s)
		}
	}

	no := []string{
		"圣诞快乐，温馨插画",
		"秋日咖啡馆，不要有文字重叠",
		"知识卡片，不要文字遮挡主体",
		"海报标题清晰，不要文字错乱或乱码",
		"无文字错误，排版整齐",
		"不要出现错别字",
		"不要太多文字",
		"无字数限制，写满一点",
		"无字天书",
		"a poster with bold title, no text overlap",
		"clean infographic, no text errors",
		"clean layout, no text artifacts",
	}
	for _, s := range no {
		if HasExplicitNoTextIntent(s) {
			t.Errorf("expected false for %q", s)
		}
	}
}

func TestBuildSuppressesGraphicTextSuffixWhenFlagged(t *testing.T) {
	p := (&resources.Pack{}).WithCustom([]resources.Style{
		{Number: "FA-001", NameZh: "测试水彩", Traits: "柔和水彩"},
	}, nil)
	res, err := Build(p, DefaultRules(), Input{
		Style:                     "FA-001",
		Theme:                     "秋日森林里的橘猫，不要有文字",
		Mode:                      "graphic-text",
		SuppressGraphicTextSuffix: true,
	})
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	if strings.Contains(res.Primary, "【图文模式") || res.GraphicText {
		t.Fatalf("expected graphic-text suffix suppressed, got: %s", res.Primary)
	}
}
