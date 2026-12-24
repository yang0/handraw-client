package server

import (
	"sort"
	"strings"

	"github.com/yang0/handraw-client/internal/resources"
	"github.com/yang0/handraw-client/internal/skills"
)

func resolveActiveSkills(all []skills.Skill, explicitIDs []string, userText string) ([]skills.Skill, string, string) {
	byID := map[string]skills.Skill{}
	for _, sk := range all {
		byID[sk.ID] = sk
	}

	invokedID := ""
	cleaned := userText
	if strings.HasPrefix(userText, "/") {
		fields := strings.SplitN(userText[1:], " ", 2)
		cand := skills.SanitizeID(fields[0])
		if sk, ok := byID[cand]; ok && sk.Enabled {
			invokedID = cand
			if len(fields) > 1 && strings.TrimSpace(fields[1]) != "" {
				cleaned = strings.TrimSpace(fields[1])
			} else {
				cleaned = "请按技能「" + sk.Name + "」的规范开始协助我。"
			}
		}
	}

	seen := map[string]bool{}
	var active []skills.Skill
	add := func(id string) {
		id = skills.SanitizeID(id)
		if id == "" || seen[id] {
			return
		}
		if sk, ok := byID[id]; ok && sk.Enabled {
			seen[id] = true
			active = append(active, sk)
		}
	}

	if invokedID != "" {
		add(invokedID)
	}
	if explicitIDs != nil {
		for _, id := range explicitIDs {
			add(id)
		}
	} else {
		// Global auto-load skips collapsed sub-skills so large suites don't crowd out top-level skills (#847).
		for _, sk := range all {
			if !sk.Enabled {
				continue
			}
			if sk.Role == skills.SkillRoleSub && !sk.PinnedTop {
				continue
			}
			add(sk.ID)
		}
	}
	if len(active) > 6 {
		active = active[:6]
	}

	// Runtime progressive disclosure (#847): when an entry/router skill is active,
	// attach a compact index of its enabled child sub-skills without bloating context.
	for i := range active {
		if active[i].Role != skills.SkillRoleEntry || active[i].SuiteID == "" {
			continue
		}
		var children []skills.Skill
		for _, cand := range all {
			if !cand.Enabled || cand.ID == active[i].ID {
				continue
			}
			if cand.Role == skills.SkillRoleSub && (cand.SuiteID == active[i].SuiteID || cand.ParentID == active[i].ID) {
				children = append(children, cand)
			}
		}
		if len(children) == 0 {
			continue
		}
		sort.Slice(children, func(a, b int) bool { return children[a].ID < children[b].ID })
		if len(children) > 40 {
			children = children[:40]
		}
		var sb strings.Builder
		sb.WriteString(strings.TrimRight(active[i].Body, "\n"))
		sb.WriteString("\n\n---\n### 本套件已安装的可用子技能索引（按需调度，用户如需深入执行某子项可直接按其职责引导或由用户点选）\n")
		for _, ch := range children {
			desc := strings.TrimSpace(strings.ReplaceAll(ch.Description, "\n", " "))
			if r := []rune(desc); len(r) > 48 {
				desc = string(r[:48]) + "…"
			}
			if desc != "" {
				sb.WriteString("- `" + ch.ID + "`（" + ch.Name + "）：" + desc + "\n")
			} else {
				sb.WriteString("- `" + ch.ID + "`（" + ch.Name + "）\n")
			}
		}
		active[i].Body = sb.String()
	}

	return active, invokedID, cleaned
}

func buildCompactCatalogBlock(p *resources.Pack, snap communityCatalogSnapshot) string {
	if p == nil && len(snap.Styles) == 0 && len(snap.Layouts) == 0 {
		return ""
	}
	var sections []string
	// Merge online exclusive/community overrides over static pack entries (#212).
	overriddenStyles := map[string]bool{}
	var mergedStyles []resources.Style
	for _, st := range snap.Styles {
		k := strings.ToUpper(strings.TrimSpace(st.Number))
		if k == "" || overriddenStyles[k] {
			continue
		}
		overriddenStyles[k] = true
		mergedStyles = append(mergedStyles, st)
	}
	if p != nil {
		for _, st := range p.Styles {
			k := strings.ToUpper(strings.TrimSpace(st.Number))
			if k == "" || overriddenStyles[k] {
				continue
			}
			mergedStyles = append(mergedStyles, st)
		}
	}
	if len(mergedStyles) > 0 {
		sort.Slice(mergedStyles, func(i, j int) bool { return mergedStyles[i].Number < mergedStyles[j].Number })
		parts := make([]string, 0, len(mergedStyles))
		for _, st := range mergedStyles {
			nm := firstStr(st.NameZh, st.GenerationName)
			nm = strings.ReplaceAll(strings.TrimSpace(nm), "|", " ")
			if len([]rune(nm)) > 24 {
				nm = string([]rune(nm)[:24])
			}
			if (st.Source == "exclusive" || st.Source == "community") && !st.Unlocked && !st.IsMine {
				nm += "(需解锁)"
			}
			parts = append(parts, st.Number+":"+nm)
		}
		sections = append(sections, "可选画风编号（generate_images 的 style 必须从此目录挑选；未指定时优先选免费画风，不要默认挑标有「需解锁」的画风）：\n"+strings.Join(parts, "|"))
	}
	overriddenLayouts := map[string]bool{}
	var mergedLayouts []resources.Layout
	for _, l := range snap.Layouts {
		k := strings.ToUpper(strings.TrimSpace(l.ID))
		if k == "" || overriddenLayouts[k] {
			continue
		}
		overriddenLayouts[k] = true
		mergedLayouts = append(mergedLayouts, l)
	}
	if p != nil {
		for _, l := range p.Layouts {
			k := strings.ToUpper(strings.TrimSpace(l.ID))
			if k == "" || overriddenLayouts[k] {
				continue
			}
			mergedLayouts = append(mergedLayouts, l)
		}
	}
	if len(mergedLayouts) > 0 {
		sort.Slice(mergedLayouts, func(i, j int) bool { return mergedLayouts[i].ID < mergedLayouts[j].ID })
		parts := make([]string, 0, len(mergedLayouts))
		for _, l := range mergedLayouts {
			nm := strings.ReplaceAll(strings.TrimSpace(l.Name), "|", " ")
			if len([]rune(nm)) > 18 {
				nm = string([]rune(nm)[:18])
			}
			parts = append(parts, l.ID+":"+nm)
		}
		sections = append(sections, "可选图型编号（layout，纯意境自由构图或纯图模式可留空）：\n"+strings.Join(parts, "|"))
	}
	if p != nil && len(p.Colors) > 0 {
		items := append([]resources.Color(nil), p.Colors...)
		sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
		parts := make([]string, 0, len(items))
		for _, c := range items {
			nm := strings.ReplaceAll(strings.TrimSpace(c.NameZh), "|", " ")
			if len([]rune(nm)) > 12 {
				nm = string([]rune(nm)[:12])
			}
			parts = append(parts, c.ID+":"+nm)
		}
		sections = append(sections, "可选主题色编号（color，可选）：\n"+strings.Join(parts, "|"))
	}
	if p != nil && len(p.Tones) > 0 {
		items := append([]resources.Tone(nil), p.Tones...)
		sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
		parts := make([]string, 0, len(items))
		for _, t := range items {
			nm := strings.ReplaceAll(strings.TrimSpace(t.NameZh), "|", " ")
			if len([]rune(nm)) > 12 {
				nm = string([]rune(nm)[:12])
			}
			parts = append(parts, t.ID+":"+nm)
		}
		sections = append(sections, "可选影调编号：\n"+strings.Join(parts, "|"))
	}
	return strings.Join(sections, "\n\n")
}
