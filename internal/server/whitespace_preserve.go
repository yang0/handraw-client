package server

import (
	"strings"
)

func isHorizontalSpaceRune(r rune) bool {
	return r == ' ' || r == '\t' || r == '\u3000'
}

func normalizeLineEndings(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.ReplaceAll(s, "\r", "\n")
}

// hasIntentionalHorizontalSpacing reports whether s uses leading indentation or
// consecutive internal spaces (e.g. ASCII trees, branching word-root diagrams,
// aligned columns) that must not be stripped or collapsed during planning (#843).
func hasIntentionalHorizontalSpacing(s string) bool {
	if s == "" {
		return false
	}
	norm := normalizeLineEndings(s)
	lines := strings.Split(norm, "\n")
	nonEmptyCount := 0
	hasLeading := false
	hasMultiInternal := false
	for _, ln := range lines {
		rightTrimmed := strings.TrimRightFunc(ln, isHorizontalSpaceRune)
		if rightTrimmed == "" {
			continue
		}
		nonEmptyCount++
		runes := []rune(rightTrimmed)
		if len(runes) > 0 && isHorizontalSpaceRune(runes[0]) {
			hasLeading = true
		}
		// Detect 2+ consecutive horizontal spaces (or a tab / full-width space run) between visible tokens.
		seenNonSpace := false
		spaceRun := 0
		for _, r := range runes {
			if isHorizontalSpaceRune(r) {
				if seenNonSpace {
					if r == '\t' {
						spaceRun += 2
					} else {
						spaceRun++
					}
				}
			} else {
				if seenNonSpace && spaceRun >= 2 {
					hasMultiInternal = true
				}
				seenNonSpace = true
				spaceRun = 0
			}
		}
	}
	return hasMultiInternal || (nonEmptyCount >= 2 && hasLeading)
}

// trimOuterBlankLines trims leading and trailing empty lines while preserving
// leading horizontal indentation and internal multi-space alignment when the
// input contains intentional horizontal spacing (#843).
func trimOuterBlankLines(s string) string {
	if strings.TrimSpace(s) == "" {
		return ""
	}
	norm := normalizeLineEndings(s)
	if !hasIntentionalHorizontalSpacing(norm) {
		return strings.TrimSpace(norm)
	}
	lines := strings.Split(norm, "\n")
	start := 0
	for start < len(lines) && strings.TrimSpace(lines[start]) == "" {
		start++
	}
	end := len(lines)
	for end > start && strings.TrimSpace(lines[end-1]) == "" {
		end--
	}
	out := make([]string, 0, end-start)
	for i := start; i < end; i++ {
		out = append(out, strings.TrimRightFunc(lines[i], isHorizontalSpaceRune))
	}
	return strings.Join(out, "\n")
}

func canonicalNoHorizontalSpace(ln string) string {
	if ln == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(ln))
	for _, r := range ln {
		if !isHorizontalSpaceRune(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func splitKnownSlidePrefix(ln string) (string, string) {
	trimmed := strings.TrimLeftFunc(ln, isHorizontalSpaceRune)
	for _, pfx := range []string{"主题：", "主题:", "文案：", "文案:", "画面：", "画面:"} {
		if strings.HasPrefix(trimmed, pfx) {
			return pfx, strings.TrimLeftFunc(strings.TrimPrefix(trimmed, pfx), isHorizontalSpaceRune)
		}
	}
	return "", ""
}

// restoreSourceLineWhitespace restores exact leading indentation and internal
// multi-space alignment from rawSource onto plannedText whenever an LLM planner
// collapsed whitespace while splitting structured diagrams into storyboard slides (#843).
func restoreSourceLineWhitespace(rawSource, plannedText string) string {
	cleanedPlanned := trimOuterBlankLines(plannedText)
	if cleanedPlanned == "" || !hasIntentionalHorizontalSpacing(rawSource) {
		return cleanedPlanned
	}

	rawLinesRaw := strings.Split(normalizeLineEndings(rawSource), "\n")
	rawLines := make([]string, len(rawLinesRaw))
	rawCanon := make([]string, len(rawLinesRaw))
	for i, ln := range rawLinesRaw {
		r := strings.TrimRightFunc(ln, isHorizontalSpaceRune)
		rawLines[i] = r
		rawCanon[i] = canonicalNoHorizontalSpace(r)
	}

	pLines := strings.Split(cleanedPlanned, "\n")
	pCanon := make([]string, len(pLines))
	pPrefix := make([]string, len(pLines))
	pRestCanon := make([]string, len(pLines))
	for i, ln := range pLines {
		pCanon[i] = canonicalNoHorizontalSpace(ln)
		if pfx, rest := splitKnownSlidePrefix(ln); pfx != "" && rest != "" {
			pPrefix[i] = pfx
			pRestCanon[i] = canonicalNoHorizontalSpace(rest)
		}
	}

	matchesAt := func(pi, ri int) bool {
		rc := rawCanon[ri]
		if rc == "" {
			return false
		}
		if pCanon[pi] == rc {
			return true
		}
		return pPrefix[pi] != "" && pRestCanon[pi] == rc
	}

	// Find the best contiguous anchor region in rawLines for this slide's lines
	// so identical separator/arrow lines in different diagram blocks match their own block.
	bestStart := -1
	bestScore := 0
	for pi := 0; pi < len(pLines); pi++ {
		if pCanon[pi] == "" {
			continue
		}
		for ri := 0; ri < len(rawLines); ri++ {
			if !matchesAt(pi, ri) {
				continue
			}
			score := 1
			rCur := ri + 1
			for pj := pi + 1; pj < len(pLines) && rCur < len(rawLines); pj++ {
				if pCanon[pj] == "" {
					continue
				}
				// Scan ahead up to 4 raw lines to tolerate blank lines inside a block.
				limit := rCur + 5
				if limit > len(rawLines) {
					limit = len(rawLines)
				}
				found := -1
				for rk := rCur; rk < limit; rk++ {
					if matchesAt(pj, rk) {
						found = rk
						break
					}
				}
				if found >= 0 {
					score++
					rCur = found + 1
				}
			}
			if score > bestScore {
				bestScore = score
				bestStart = ri
			}
		}
	}

	if bestScore == 0 {
		return cleanedPlanned
	}

	cursor := bestStart
	out := make([]string, 0, len(pLines))
	for pi, ln := range pLines {
		if pCanon[pi] == "" {
			out = append(out, "")
			continue
		}
		matchedIdx := -1
		// First search forward from cursor (staying in order within the anchored block).
		for ri := cursor; ri < len(rawLines); ri++ {
			if matchesAt(pi, ri) {
				matchedIdx = ri
				break
			}
		}
		// Fallback: allow matching slightly earlier in the same block if the LLM reordered a line.
		if matchedIdx < 0 {
			for ri := bestStart; ri < cursor && ri < len(rawLines); ri++ {
				if matchesAt(pi, ri) {
					matchedIdx = ri
					break
				}
			}
		}
		if matchedIdx >= 0 {
			if pCanon[pi] == rawCanon[matchedIdx] {
				out = append(out, rawLines[matchedIdx])
			} else if pPrefix[pi] != "" && pRestCanon[pi] == rawCanon[matchedIdx] {
				// Keep the label on its own line so the aligned diagram line starts at column 0.
				out = append(out, pPrefix[pi], rawLines[matchedIdx])
			} else {
				out = append(out, ln)
			}
			if matchedIdx >= cursor {
				cursor = matchedIdx + 1
			}
		} else {
			out = append(out, ln)
		}
	}

	return strings.Join(out, "\n")
}
