package server

import (
	"strings"
	"unicode/utf8"
)

// A window may contain many chapters, and retries may repeat the same chapter.
// Count distinct visual appearances, never the number of extraction responses.
type scanReuseEvidence struct {
	required, individual, generic bool
	keys                          []string
}

func genericScanName(name string) bool {
	switch strings.TrimSpace(name) {
	case "路人", "路人甲", "路人乙", "群众", "村民", "行人", "守卫", "守门弟子", "弟子", "侍卫", "士兵", "店小二", "小二", "伙计", "客人", "围观者", "众人", "妖兽", "兽群":
		return true
	}
	return false
}

func (e *scanReuseEvidence) observe(rc scanExtractEntity, inputs []scanChapterInput, roster []scanExtractChapter) []string {
	switch strings.ToLower(strings.TrimSpace(rc.Continuity)) {
	case "mention":
		return nil
	case "generic":
		e.generic = true
	case "required":
		e.required = true
	case "individual":
		e.individual = true
	default:
		if genericScanName(rc.Name) {
			e.generic = true
		}
	}
	names := []string{strings.TrimSpace(rc.Name)}
	for _, a := range rc.Aliases {
		if !genericScanName(a) && utf8.RuneCountInString(strings.TrimSpace(a)) >= 2 {
			names = append(names, strings.TrimSpace(a))
		}
	}
	// Prefer the per-chapter cast. Text matching alone also finds off-screen mentions.
	var keys []string
	for i, ch := range roster {
		found := false
		for _, who := range ch.Characters {
			for _, n := range names {
				if normEntityKey(who) == normEntityKey(n) {
					found = true
					break
				}
			}
			if found {
				break
			}
		}
		if !found {
			continue
		}
		if i < len(inputs) && (ch.Title == "" || normEntityKey(ch.Title) == normEntityKey(inputs[i].Title)) {
			keys = append(keys, inputs[i].Key)
		} else {
			for _, in := range inputs {
				if normEntityKey(ch.Title) == normEntityKey(in.Title) {
					keys = append(keys, in.Key)
					break
				}
			}
		}
	}
	if len(keys) == 0 {
		for _, in := range inputs {
			for _, n := range names {
				if len(inputs) == 1 || (utf8.RuneCountInString(n) >= 2 && strings.Contains(in.Text, n)) {
					keys = append(keys, in.Key)
					break
				}
			}
		}
	}
	if rc.Continuity != "generic" {
		e.keys = appendUniqueStrings(e.keys, keys...)
	}
	return keys
}

func (e *scanReuseEvidence) classify(c *scannedAssetCharacter, prior NovelCharacter) {
	if scopeRank(prior.Scope) > scopeRank(c.Scope) {
		c.Scope = prior.Scope
	}
	current := withoutKeys(e.keys, prior.BlockedChapters)
	all := appendUniqueStrings(current, withoutKeys(prior.ChapterKeys, prior.BlockedChapters)...)
	if c.Scope == "ephemeral" && (e.required || (len(current) > 0 && len(all) >= 2 && (e.individual || !e.generic))) {
		c.Scope = "arc"
	}
	c.Selected = c.Scope == "arc" || c.Scope == "core"
}
