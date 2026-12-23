package server

import (
	"strings"
	"testing"
)

func TestScriptLayoutStrategyFamiliesChangeOutput(t *testing.T) {
	slides := []BatchSlidePlan{
		{Index: 0, Role: "body", Layout: "SB-006", Theme: "开场"},
		{Index: 1, Role: "body", Layout: "SB-003", Theme: "冲突"},
		{Index: 2, Role: "body", Layout: "SB-007", Theme: "转折"},
	}
	valid := map[string]bool{
		"SB-002": true, "SB-003": true, "SB-006": true, "SB-007": true,
		"SC-003": true, "SC-005": true, "SC-008": true, "SC-024": true,
		"IG-002": true, "IG-004": true, "IG-009": true, "IP-008": true,
	}
	modes := []string{FormatStrategyComicStoryboard, FormatStrategySocialStoryCards, FormatStrategyInfographicDecode, FormatStrategySingleLayout}
	seen := map[string]string{}
	for _, mode := range modes {
		got := append([]BatchSlidePlan(nil), slides...)
		if mode == FormatStrategySingleLayout {
			if err := newScriptLayouts(mode, "SB-006", valid).apply(got); err != nil {
				t.Fatal(err)
			}
		} else if err := newScriptLayouts(mode, "", valid).apply(got); err != nil {
			t.Fatal(err)
		}
		codes := make([]string, len(got))
		for i, sl := range got {
			codes[i] = sl.Layout
			switch mode {
			case FormatStrategyComicStoryboard:
				if !strings.HasPrefix(sl.Layout, "SB-") {
					t.Fatalf("%s returned %v", mode, codes)
				}
			case FormatStrategySocialStoryCards:
				if !strings.HasPrefix(sl.Layout, "SC-") {
					t.Fatalf("%s returned %v", mode, codes)
				}
			case FormatStrategyInfographicDecode:
				if i%2 == 1 && !strings.HasPrefix(sl.Layout, "IG-") && !strings.HasPrefix(sl.Layout, "IP-") {
					t.Fatalf("%s returned %v", mode, codes)
				}
			case FormatStrategySingleLayout:
				if sl.Layout != "SB-006" {
					t.Fatalf("%s returned %v", mode, codes)
				}
			}
		}
		seen[mode] = strings.Join(codes, ",")
	}
	if seen[FormatStrategyComicStoryboard] == seen[FormatStrategySocialStoryCards] ||
		seen[FormatStrategySocialStoryCards] == seen[FormatStrategyInfographicDecode] {
		t.Fatalf("strategies unexpectedly produced the same layouts: %#v", seen)
	}
}

func TestScriptLayoutGuideNamesStrategy(t *testing.T) {
	for _, tc := range []struct {
		mode, want string
	}{
		{FormatStrategyComicStoryboard, "纯漫画分镜"},
		{FormatStrategySocialStoryCards, "社媒故事卡"},
		{FormatStrategyInfographicDecode, "解密信息图"},
		{FormatStrategySingleLayout, "锁定单一图型"},
		{FormatStrategyHybridPromo, "沉浸漫剧混排"},
	} {
		if got := scriptLayoutGuide(tc.mode, "SB-006"); !strings.Contains(got, tc.want) {
			t.Fatalf("%s guide %q missing %q", tc.mode, got, tc.want)
		}
	}
}
