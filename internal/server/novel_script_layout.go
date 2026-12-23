package server

import (
	"slices"
	"strings"
)

// The text planner only assigns layout and assets for adapted scripts.
// Keep the examples and the accepted layout families in sync.
func scriptLayoutGuide(strategy, locked string) string {
	switch strategy {
	case FormatStrategySingleLayout:
		return "锁定单一图型。layout 必须填写 " + firstStr(strings.TrimSpace(locked), "SB-002") + "，不另选图型。"
	case FormatStrategyComicStoryboard:
		return "纯漫画分镜。每页仅用 SB-* 漫画图型，按文字长度和对话轮次在 SB-006、SB-003、SB-007、SB-002 等图型中选择。"
	case FormatStrategySocialStoryCards:
		return "社媒故事卡。每页选 SC-* 故事卡，例如独白用 SC-008、对话用 SC-005、转折用 SC-003。不要封面或额外标题。"
	case FormatStrategyInfographicDecode:
		return "解密信息图。时间、对比和线索优先选 IG-009、IG-004、IG-002，人物关系可用 IP-008，穿插 SB-* 漫画格。只使用本页原文。"
	default:
		return "沉浸漫剧混排。对话和冲突选 SB-* 漫画分镜，独白和情绪停顿穿插 SC-005、SC-008、SC-024 故事卡。多页时兼用两类图型。"
	}
}

type scriptLayouts struct {
	strategy, locked    string
	comic, story, clues []string
}

func newScriptLayouts(strategy, locked string, valid map[string]bool) scriptLayouts {
	p := scriptLayouts{strategy: strategy, locked: firstStr(strings.TrimSpace(locked), "SB-002")}
	for code, ok := range valid {
		if !ok || code == "SC-001" {
			continue
		}
		switch {
		case strings.HasPrefix(code, "SB-"):
			p.comic = append(p.comic, code)
		case strings.HasPrefix(code, "SC-"):
			p.story = append(p.story, code)
		case isExplainerNovelLayout(code):
			p.clues = append(p.clues, code)
		}
	}
	// An unavailable or cover-only catalogue cannot validate story layouts.
	if len(p.comic)+len(p.story)+len(p.clues) == 0 {
		p.comic = []string{"SB-006", "SB-003", "SB-007", "SB-002", "SB-005", "SB-008"}
		p.story = []string{"SC-008", "SC-005", "SC-003", "SC-024", "SC-007", "SC-014", "SC-025"}
		p.clues = []string{"IG-009", "IG-004", "IG-002", "IG-008", "IP-008"}
	}
	slices.Sort(p.comic)
	slices.Sort(p.story)
	slices.Sort(p.clues)
	return p
}

func (p scriptLayouts) families() (primary, secondary []string) {
	switch p.strategy {
	case FormatStrategySingleLayout:
		return []string{p.locked}, nil
	case FormatStrategyComicStoryboard:
		return p.comic, nil
	case FormatStrategySocialStoryCards:
		return p.story, nil
	case FormatStrategyInfographicDecode:
		return p.clues, p.comic
	default:
		return p.comic, p.story
	}
}

func setScriptLayout(sl *BatchSlidePlan, code string) {
	sl.Layout = code
	if sl.Role == "cover" {
		sl.Role = "body"
	}
	switch {
	case code == "IP-008":
		sl.VisualKind = "world_map"
	case isExplainerNovelLayout(code):
		sl.VisualKind = "clue_infographic"
	case strings.HasPrefix(code, "SC-") && code != "SC-025":
		sl.VisualKind = "quote_card"
	default:
		sl.VisualKind = "comic_panel"
	}
}

// Respect valid model choices. If it ignores a mixed strategy altogether,
// place the missing family on an appropriate page without rewriting any text.
func (p scriptLayouts) apply(slides []BatchSlidePlan) error {
	primary, secondary := p.families()
	if len(primary) == 0 {
		return bad("当前图型库缺少所选策略需要的图型，请更新图型库或选择其他策略")
	}
	var nPrimary int
	for i := range slides {
		sl := &slides[i]
		code := strings.ToUpper(strings.TrimSpace(sl.Layout))
		switch {
		case slices.Contains(primary, code):
			nPrimary++
		case slices.Contains(secondary, code):
		default:
			code = primary[sl.Index%len(primary)]
			nPrimary++
		}
		setScriptLayout(sl, code)
	}
	if len(slides) < 2 || len(secondary) == 0 {
		return nil
	}
	switch p.strategy {
	case FormatStrategyHybridPromo:
		if nPrimary == 0 {
			setScriptLayout(&slides[0], primary[0])
		}
		if nPrimary == len(slides) {
			best := 1
			for i := 2; i < len(slides); i++ {
				if len(slides[i].OnScreenDialogues) < len(slides[best].OnScreenDialogues) ||
					(len(slides[i].OnScreenDialogues) == len(slides[best].OnScreenDialogues) && len([]rune(slides[i].Theme)) < len([]rune(slides[best].Theme))) {
					best = i
				}
			}
			setScriptLayout(&slides[best], secondary[0])
		}
	case FormatStrategyInfographicDecode:
		if nPrimary == 0 {
			for i := 1; i < len(slides); i += 2 {
				setScriptLayout(&slides[i], primary[(i/2)%len(primary)])
			}
		} else if nPrimary == len(slides) {
			setScriptLayout(&slides[0], secondary[0])
		}
	}
	return nil
}
