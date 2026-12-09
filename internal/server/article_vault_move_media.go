package server

import (
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	reHTMLMediaSrc     = regexp.MustCompile(`(?i)(<(?:img|video|audio|source)\b[^>]*?\bsrc\s*=\s*)(["'])([^"']+)(["'])`)
	reFrontmatterMedia = regexp.MustCompile(`(?i)^(\s*(?:cover|image|banner|thumbnail|poster|heroimage|ogimage)\s*:\s*)(["']?)([^"'\r\n]+?)(["']?\s*)$`)
)

func isSkippableExternalHref(href string) bool {
	h := strings.TrimSpace(href)
	if h == "" || strings.HasPrefix(h, "#") || strings.HasPrefix(h, "/") {
		return true
	}
	low := strings.ToLower(h)
	for _, pfx := range []string{"http://", "https://", "data:", "mailto:", "tel:", "javascript:", "file:", "blob:"} {
		if strings.HasPrefix(low, pfx) {
			return true
		}
	}
	// Windows drive path (e.g. C:\...)
	if len(h) >= 2 && ((h[0] >= 'a' && h[0] <= 'z') || (h[0] >= 'A' && h[0] <= 'Z')) && h[1] == ':' {
		return true
	}
	return false
}

func normalizeVaultDir(relFile string) string {
	d := path.Dir(strings.TrimLeft(strings.ReplaceAll(relFile, "\\", "/"), "/"))
	if d == "." || d == "/" {
		return ""
	}
	return d
}

// cleanVaultJoin joins a vault-relative directory ("" for root) with a relative target.
// Returns ("", false) if the target escapes outside the vault root.
func cleanVaultJoin(baseDir, relTarget string) (string, bool) {
	t := strings.ReplaceAll(strings.TrimSpace(relTarget), "\\", "/")
	if t == "" || strings.HasPrefix(t, "/") {
		return "", false
	}
	joined := t
	if baseDir != "" {
		joined = baseDir + "/" + t
	}
	cleaned := path.Clean(joined)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", false
	}
	return strings.TrimLeft(cleaned, "/"), true
}

// vaultRelPathBetweenDirs computes the forward-slash relative path from fromDir
// ("" for vault root) to targetVaultRel (no leading slash).
func vaultRelPathBetweenDirs(fromDir, targetVaultRel string) string {
	base := fromDir
	if base == "" {
		base = "."
	}
	rel, err := filepath.Rel(filepath.FromSlash(base), filepath.FromSlash(targetVaultRel))
	if err != nil {
		return targetVaultRel
	}
	return filepath.ToSlash(rel)
}

func splitHrefQueryAndHash(raw string) (base, tail string) {
	idx := len(raw)
	if q := strings.IndexByte(raw, '?'); q >= 0 && q < idx {
		idx = q
	}
	if h := strings.IndexByte(raw, '#'); h >= 0 && h < idx {
		idx = h
	}
	return raw[:idx], raw[idx:]
}

func splitMarkdownLinkInner(rawInner string) (target string, titleSuffix string, angleBracket bool) {
	trimmed := strings.TrimSpace(rawInner)
	if strings.HasPrefix(trimmed, "<") {
		if closeIdx := strings.IndexByte(trimmed, '>'); closeIdx > 1 {
			return trimmed[1:closeIdx], trimmed[closeIdx+1:], true
		}
	}
	// Detect trailing optional title: `path "title"` or `path 'title'`
	for _, quote := range []byte{'"', '\''} {
		if len(trimmed) >= 3 && trimmed[len(trimmed)-1] == quote {
			openIdx := strings.LastIndexByte(trimmed[:len(trimmed)-1], quote)
			if openIdx > 1 && (trimmed[openIdx-1] == ' ' || trimmed[openIdx-1] == '\t') {
				pathPart := strings.TrimRight(trimmed[:openIdx], " \t")
				if pathPart != "" {
					return pathPart, trimmed[len(pathPart):], false
				}
			}
		}
	}
	return trimmed, "", false
}

func encodeMarkdownHrefSpaces(p string, keepEncoded bool) string {
	if !keepEncoded && !strings.ContainsAny(p, " ()") {
		return p
	}
	out := strings.ReplaceAll(p, " ", "%20")
	out = strings.ReplaceAll(out, "(", "%28")
	out = strings.ReplaceAll(out, ")", "%29")
	return out
}

func formatRewrittenLinkPath(origRawPath, newRel string, forMarkdown, angleBracket bool) string {
	out := newRel
	if strings.HasPrefix(strings.TrimSpace(origRawPath), "./") && !strings.HasPrefix(out, "../") && !strings.HasPrefix(out, "./") {
		out = "./" + out
	}
	if forMarkdown {
		if angleBracket {
			return "<" + out + ">"
		}
		hadEncoded := strings.Contains(origRawPath, "%20") || strings.Contains(origRawPath, "%")
		return encodeMarkdownHrefSpaces(out, hadEncoded)
	}
	if strings.Contains(origRawPath, "%20") {
		out = strings.ReplaceAll(out, " ", "%20")
	}
	return out
}

func vaultFileExists(rootAbs, vaultRel string) bool {
	if vaultRel == "" {
		return false
	}
	abs, _, err := resolveVaultAnyFilePath(rootAbs, vaultRel)
	if err != nil {
		return false
	}
	st, err := os.Stat(abs)
	return err == nil && !st.IsDir()
}

// rewriteRelativeMediaInMovedNotes updates relative image/video/audio/document links
// inside Markdown notes that moved to a different directory, so embedded media never
// breaks after drag-and-drop or folder relocation (#448).
func rewriteRelativeMediaInMovedNotes(
	rootAbs string,
	movedNotes []renamedNotePair,
	movedAll []renamedNotePair,
) (updatedCount int, updatedFiles []string) {
	if len(movedNotes) == 0 || !statIsDir(rootAbs) {
		return 0, nil
	}
	movedMap := make(map[string]string, len(movedAll))
	for _, mv := range movedAll {
		o := strings.TrimLeft(strings.ReplaceAll(mv.OldRel, "\\", "/"), "/")
		n := strings.TrimLeft(strings.ReplaceAll(mv.NewRel, "\\", "/"), "/")
		if o != "" && n != "" {
			movedMap[strings.ToLower(o)] = n
		}
	}

	resolveTargetForMovedNote := func(oldDir, newDir, rawPath string) (string, bool) {
		if isSkippableExternalHref(rawPath) {
			return "", false
		}
		unesc := rawPath
		if u, err := url.PathUnescape(rawPath); err == nil && u != "" {
			unesc = u
		}
		norm := strings.ReplaceAll(strings.TrimSpace(unesc), "\\", "/")

		// 1. Resolve relative to the note's OLD directory.
		if cand, ok := cleanVaultJoin(oldDir, norm); ok {
			if movedTarget, wasMoved := movedMap[strings.ToLower(cand)]; wasMoved {
				newRel := vaultRelPathBetweenDirs(newDir, movedTarget)
				return newRel, true
			}
			if vaultFileExists(rootAbs, cand) {
				newRel := vaultRelPathBetweenDirs(newDir, cand)
				return newRel, true
			}
		}

		// 2. If not found relative to oldDir and written without ./ or ../, check vault-root fallback.
		if !strings.HasPrefix(norm, "./") && !strings.HasPrefix(norm, "../") {
			if candRoot, ok := cleanVaultJoin("", norm); ok {
				if movedTarget, wasMoved := movedMap[strings.ToLower(candRoot)]; wasMoved {
					newRel := vaultRelPathBetweenDirs(newDir, movedTarget)
					return newRel, true
				}
				if vaultFileExists(rootAbs, candRoot) {
					newRel := vaultRelPathBetweenDirs(newDir, candRoot)
					return newRel, true
				}
			}
		}
		return "", false
	}

	for _, mv := range movedNotes {
		oldDir := normalizeVaultDir(mv.OldRel)
		newDir := normalizeVaultDir(mv.NewRel)
		if oldDir == newDir {
			continue
		}
		absPath := filepath.Join(rootAbs, filepath.FromSlash(mv.NewRel))
		rawBytes, err := os.ReadFile(absPath)
		if err != nil {
			continue
		}
		origStr := string(rawBytes)
		useCRLF := strings.Contains(origStr, "\r\n")
		lines := strings.Split(strings.ReplaceAll(origStr, "\r\n", "\n"), "\n")

		inFence := false
		inFrontmatter := len(lines) > 0 && strings.TrimSpace(lines[0]) == "---"
		fileRewrites := 0

		for i, ln := range lines {
			trimmed := strings.TrimSpace(ln)
			if i > 0 && inFrontmatter {
				if trimmed == "---" || trimmed == "..." {
					inFrontmatter = false
					continue
				}
				if m := reFrontmatterMedia.FindStringSubmatch(ln); len(m) == 5 {
					prefix, quote, rawVal, suffix := m[1], m[2], strings.TrimSpace(m[3]), m[4]
					if quote != "" && !strings.HasPrefix(suffix, quote) {
						continue
					}
					baseHref, tail := splitHrefQueryAndHash(rawVal)
					if newRel, ok := resolveTargetForMovedNote(oldDir, newDir, baseHref); ok {
						formatted := formatRewrittenLinkPath(baseHref, newRel, false, false)
						if formatted != baseHref {
							lines[i] = prefix + quote + formatted + tail + suffix
							fileRewrites++
						}
					}
				}
				continue
			}

			if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
				inFence = !inFence
				continue
			}
			if inFence {
				continue
			}

			// 1. Markdown links & images: ![alt](path "title") and [label](path)
			nextLine := mdLinkRe.ReplaceAllStringFunc(ln, func(match string) string {
				sub := mdLinkRe.FindStringSubmatch(match)
				if len(sub) < 4 {
					return match
				}
				bang, label, inner := sub[1], sub[2], sub[3]
				rawTarget, titleSuffix, angleBracket := splitMarkdownLinkInner(inner)
				baseHref, tail := splitHrefQueryAndHash(rawTarget)
				if isSkippableExternalHref(baseHref) {
					return match
				}
				newRel, ok := resolveTargetForMovedNote(oldDir, newDir, baseHref)
				if !ok {
					return match
				}
				formatted := formatRewrittenLinkPath(baseHref, newRel, true, angleBracket)
				newInner := formatted
				if angleBracket && tail != "" {
					newInner = "<" + strings.TrimSuffix(strings.TrimPrefix(formatted, "<"), ">") + tail + ">"
				} else {
					newInner = formatted + tail
				}
				newInner += titleSuffix
				if newInner == inner {
					return match
				}
				fileRewrites++
				return fmt.Sprintf("%s[%s](%s)", bang, label, newInner)
			})

			// 2. HTML embedded media tags: <img|video|audio|source src="...">
			nextLine = reHTMLMediaSrc.ReplaceAllStringFunc(nextLine, func(match string) string {
				sub := reHTMLMediaSrc.FindStringSubmatch(match)
				if len(sub) < 5 || sub[2] != sub[4] {
					return match
				}
				openTag, quote, srcRaw := sub[1], sub[2], sub[3]
				baseHref, tail := splitHrefQueryAndHash(strings.TrimSpace(srcRaw))
				if isSkippableExternalHref(baseHref) {
					return match
				}
				newRel, ok := resolveTargetForMovedNote(oldDir, newDir, baseHref)
				if !ok {
					return match
				}
				formatted := formatRewrittenLinkPath(baseHref, newRel, false, false)
				if formatted == baseHref {
					return match
				}
				fileRewrites++
				return openTag + quote + formatted + tail + quote
			})

			// 3. Relative Obsidian wikilinks with directory separators: ![[./assets/a.png|400]]
			nextLine = wikiLinkRe.ReplaceAllStringFunc(nextLine, func(match string) string {
				sub := wikiLinkRe.FindStringSubmatch(match)
				if len(sub) < 3 {
					return match
				}
				bang, inner := sub[1], sub[2]
				targetPart := inner
				aliasPart := ""
				if pipe := strings.IndexByte(inner, '|'); pipe >= 0 {
					targetPart = inner[:pipe]
					aliasPart = inner[pipe:]
				}
				headingPart := ""
				if hash := strings.IndexByte(targetPart, '#'); hash >= 0 {
					headingPart = targetPart[hash:]
					targetPart = targetPart[:hash]
				}
				tClean := strings.TrimSpace(strings.ReplaceAll(targetPart, "\\", "/"))
				if !strings.Contains(tClean, "/") {
					// Bare shortest-path wikilinks (e.g. ![[cover.png]]) remain valid globally.
					return match
				}
				newRel, ok := resolveTargetForMovedNote(oldDir, newDir, tClean)
				if !ok {
					return match
				}
				formatted := formatRewrittenLinkPath(tClean, newRel, false, false)
				if formatted == tClean {
					return match
				}
				fileRewrites++
				return fmt.Sprintf("%s[[%s%s%s]]", bang, formatted, headingPart, aliasPart)
			})

			lines[i] = nextLine
		}

		if fileRewrites > 0 {
			joined := strings.Join(lines, "\n")
			if useCRLF {
				joined = strings.ReplaceAll(joined, "\n", "\r\n")
			}
			if wErr := os.WriteFile(absPath, []byte(joined), 0o644); wErr == nil {
				updatedCount += fileRewrites
				updatedFiles = append(updatedFiles, mv.NewRel)
			}
		}
	}
	return updatedCount, updatedFiles
}

// rewriteVaultMediaLinksOnAssetMove updates Markdown notes across the vault that
// reference moved/renamed non-Markdown assets (images, videos, audio, PDFs) (#448).
func rewriteVaultMediaLinksOnAssetMove(rootAbs string, movedAssets []renamedNotePair) (updatedCount int, updatedFiles []string) {
	if len(movedAssets) == 0 || !statIsDir(rootAbs) {
		return 0, nil
	}
	type assetMove struct {
		oldRel     string
		newRel     string
		oldRelLow  string
		oldBase    string
		newBase    string
		oldBaseLow string
	}
	var moves []assetMove
	for _, mv := range movedAssets {
		o := strings.TrimLeft(strings.ReplaceAll(mv.OldRel, "\\", "/"), "/")
		n := strings.TrimLeft(strings.ReplaceAll(mv.NewRel, "\\", "/"), "/")
		if o == "" || n == "" || o == n {
			continue
		}
		moves = append(moves, assetMove{
			oldRel:     o,
			newRel:     n,
			oldRelLow:  strings.ToLower(o),
			oldBase:    path.Base(o),
			newBase:    path.Base(n),
			oldBaseLow: strings.ToLower(path.Base(o)),
		})
	}
	if len(moves) == 0 {
		return 0, nil
	}

	idx := buildVaultLinkIndex(rootAbs)
	matchMovedAsset := func(noteDir, rawPath string) (string, bool) {
		if isSkippableExternalHref(rawPath) {
			return "", false
		}
		unesc := rawPath
		if u, err := url.PathUnescape(rawPath); err == nil && u != "" {
			unesc = u
		}
		norm := strings.ReplaceAll(strings.TrimSpace(unesc), "\\", "/")
		candDir, okDir := cleanVaultJoin(noteDir, norm)
		candRoot, okRoot := cleanVaultJoin("", norm)
		for _, mv := range moves {
			if (okDir && strings.ToLower(candDir) == mv.oldRelLow) ||
				(okRoot && !strings.HasPrefix(norm, "./") && !strings.HasPrefix(norm, "../") && strings.ToLower(candRoot) == mv.oldRelLow) {
				return vaultRelPathBetweenDirs(noteDir, mv.newRel), true
			}
		}
		return "", false
	}

	for _, note := range idx.Notes {
		absPath := filepath.Join(rootAbs, filepath.FromSlash(note.Path))
		rawBytes, err := os.ReadFile(absPath)
		if err != nil {
			continue
		}
		origStr := string(rawBytes)
		useCRLF := strings.Contains(origStr, "\r\n")
		lines := strings.Split(strings.ReplaceAll(origStr, "\r\n", "\n"), "\n")
		noteDir := normalizeVaultDir(note.Path)
		inFence := false
		inFrontmatter := len(lines) > 0 && strings.TrimSpace(lines[0]) == "---"
		fileRewrites := 0

		for i, ln := range lines {
			trimmed := strings.TrimSpace(ln)
			if i > 0 && inFrontmatter {
				if trimmed == "---" || trimmed == "..." {
					inFrontmatter = false
					continue
				}
				if m := reFrontmatterMedia.FindStringSubmatch(ln); len(m) == 5 {
					prefix, quote, rawVal, suffix := m[1], m[2], strings.TrimSpace(m[3]), m[4]
					if quote != "" && !strings.HasPrefix(suffix, quote) {
						continue
					}
					baseHref, tail := splitHrefQueryAndHash(rawVal)
					if newRel, ok := matchMovedAsset(noteDir, baseHref); ok {
						formatted := formatRewrittenLinkPath(baseHref, newRel, false, false)
						if formatted != baseHref {
							lines[i] = prefix + quote + formatted + tail + suffix
							fileRewrites++
						}
					}
				}
				continue
			}

			if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
				inFence = !inFence
				continue
			}
			if inFence {
				continue
			}

			nextLine := mdLinkRe.ReplaceAllStringFunc(ln, func(match string) string {
				sub := mdLinkRe.FindStringSubmatch(match)
				if len(sub) < 4 {
					return match
				}
				bang, label, inner := sub[1], sub[2], sub[3]
				rawTarget, titleSuffix, angleBracket := splitMarkdownLinkInner(inner)
				baseHref, tail := splitHrefQueryAndHash(rawTarget)
				newRel, ok := matchMovedAsset(noteDir, baseHref)
				if !ok {
					return match
				}
				formatted := formatRewrittenLinkPath(baseHref, newRel, true, angleBracket)
				newInner := formatted
				if angleBracket && tail != "" {
					newInner = "<" + strings.TrimSuffix(strings.TrimPrefix(formatted, "<"), ">") + tail + ">"
				} else {
					newInner = formatted + tail
				}
				newInner += titleSuffix
				if newInner == inner {
					return match
				}
				fileRewrites++
				return fmt.Sprintf("%s[%s](%s)", bang, label, newInner)
			})

			nextLine = reHTMLMediaSrc.ReplaceAllStringFunc(nextLine, func(match string) string {
				sub := reHTMLMediaSrc.FindStringSubmatch(match)
				if len(sub) < 5 || sub[2] != sub[4] {
					return match
				}
				openTag, quote, srcRaw := sub[1], sub[2], sub[3]
				baseHref, tail := splitHrefQueryAndHash(strings.TrimSpace(srcRaw))
				newRel, ok := matchMovedAsset(noteDir, baseHref)
				if !ok {
					return match
				}
				formatted := formatRewrittenLinkPath(baseHref, newRel, false, false)
				if formatted == baseHref {
					return match
				}
				fileRewrites++
				return openTag + quote + formatted + tail + quote
			})

			nextLine = wikiLinkRe.ReplaceAllStringFunc(nextLine, func(match string) string {
				sub := wikiLinkRe.FindStringSubmatch(match)
				if len(sub) < 3 {
					return match
				}
				bang, inner := sub[1], sub[2]
				targetPart := inner
				aliasPart := ""
				if pipe := strings.IndexByte(inner, '|'); pipe >= 0 {
					targetPart = inner[:pipe]
					aliasPart = inner[pipe:]
				}
				headingPart := ""
				if hash := strings.IndexByte(targetPart, '#'); hash >= 0 {
					headingPart = targetPart[hash:]
					targetPart = targetPart[:hash]
				}
				tClean := strings.TrimSpace(strings.ReplaceAll(targetPart, "\\", "/"))
				if strings.Contains(tClean, "/") {
					if newRel, ok := matchMovedAsset(noteDir, tClean); ok {
						formatted := formatRewrittenLinkPath(tClean, newRel, false, false)
						if formatted != tClean {
							fileRewrites++
							return fmt.Sprintf("%s[[%s%s%s]]", bang, formatted, headingPart, aliasPart)
						}
					}
				} else {
					low := strings.ToLower(tClean)
					for _, mv := range moves {
						if low == mv.oldBaseLow && mv.oldBase != mv.newBase {
							fileRewrites++
							return fmt.Sprintf("%s[[%s%s%s]]", bang, mv.newBase, headingPart, aliasPart)
						}
					}
				}
				return match
			})

			lines[i] = nextLine
		}

		if fileRewrites > 0 {
			joined := strings.Join(lines, "\n")
			if useCRLF {
				joined = strings.ReplaceAll(joined, "\n", "\r\n")
			}
			if wErr := os.WriteFile(absPath, []byte(joined), 0o644); wErr == nil {
				updatedCount += fileRewrites
				updatedFiles = append(updatedFiles, note.Path)
			}
		}
	}
	return updatedCount, updatedFiles
}
