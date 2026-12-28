package server

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

type assetKitRescanCharReq struct {
	Dir          string   `json:"dir,omitempty"`
	ModelRef     string   `json:"modelRef,omitempty"`
	FastModelRef string   `json:"fastModelRef,omitempty"`
	TextSource   string   `json:"textSource,omitempty"` // adaptation_first | original_only
	Scope        string   `json:"scope,omitempty"`      // linked (default) | full_book
	ChapterKeys  []string `json:"chapterKeys,omitempty"`
}

type rescanChNodeInfo struct {
	order          int
	key            string
	title          string
	hasAdaptation  bool
	adaptationPath string
}

type rescanChEvidence struct {
	order       int
	key         string
	title       string
	content     string
	score       int
	isSeed      bool
	usedAdapted bool
}

// collectRescanChapterEvidences resolves and reads chapter text for single-character rescan (#737).
// Fixes two root causes:
// 1. Uses novelStudioAdaptationsDir ("02-改写稿") + default adaptation fallback instead of non-existent "adaptations".
// 2. When scope != "full_book" and seedKeys are present, strictly stays within seedKeys instead of scanning the entire book.
func collectRescanChapterEvidences(projAbs, activeAdapt, textSource, scope string, names, seedKeys []string) (evidences []rescanChEvidence, allHits []rescanChEvidence, totalScanned int, adaptHitCount int, nodeByKey map[string]rescanChNodeInfo, keyByTitle map[string]string) {
	nodeByKey = map[string]rescanChNodeInfo{}
	keyByTitle = map[string]string{}
	if strings.TrimSpace(projAbs) == "" {
		return nil, nil, 0, 0, nodeByKey, keyByTitle
	}
	activeAdapt = firstStr(strings.TrimSpace(activeAdapt), novelStudioDefaultAdaptation)
	if textSource != "original_only" {
		textSource = "adaptation_first"
	}
	if scope != "full_book" {
		scope = "linked"
	}

	var allNodes []rescanChNodeInfo
	if vols, _, tErr := buildNovelStudioTree(projAbs, activeAdapt); tErr == nil {
		for _, v := range vols {
			for _, ch := range v.Chapters {
				info := rescanChNodeInfo{
					order:          len(allNodes),
					key:            ch.Key,
					title:          ch.Title,
					hasAdaptation:  ch.HasAdaptation,
					adaptationPath: ch.AdaptationPath,
				}
				allNodes = append(allNodes, info)
				nodeByKey[ch.Key] = info
				if nt := normEntityKey(ch.Title); nt != "" {
					keyByTitle[nt] = ch.Key
				}
			}
		}
	}
	if len(allNodes) == 0 {
		return nil, nil, 0, 0, nodeByKey, keyByTitle
	}

	seedSet := map[string]bool{}
	for _, k := range seedKeys {
		if _, ok := nodeByKey[k]; ok {
			seedSet[k] = true
		} else if mapped, ok := keyByTitle[normEntityKey(k)]; ok {
			seedSet[mapped] = true
		}
	}

	adaptRoot := filepath.Join(projAbs, novelStudioAdaptationsDir, activeAdapt)
	readChapterBody := func(info rescanChNodeInfo) (title string, body string, usedAdapted bool) {
		if textSource == "adaptation_first" && info.hasAdaptation && info.adaptationPath != "" {
			if abs, _, sErr := safeNovelSubPath(adaptRoot, info.adaptationPath); sErr == nil {
				if raw, rErr := os.ReadFile(abs); rErr == nil {
					_, _, txt := parseSimpleYAMLFrontmatter(string(raw))
					if strings.TrimSpace(txt) != "" {
						return firstStr(info.title, info.key), txt, true
					}
				}
			}
		}
		t, origBody, _, _, _, rErr := readOriginalChapterText(projAbs, info.key)
		if rErr != nil {
			return "", "", false
		}
		return firstStr(t, info.title, info.key), origBody, false
	}

	strictSeedOnly := scope == "linked" && len(seedSet) > 0
	for _, info := range allNodes {
		if strictSeedOnly {
			if !seedSet[info.key] {
				continue
			}
		} else if len(seedSet) > 0 && !seedSet[info.key] && len(allNodes) > 80 {
			nearSeed := false
			for sk := range seedSet {
				if sInfo, ok := nodeByKey[sk]; ok && absInt(sInfo.order-info.order) <= 12 {
					nearSeed = true
					break
				}
			}
			if !nearSeed {
				continue
			}
		}
		totalScanned++
		title, body, usedAdapted := readChapterBody(info)
		trimmed := strings.TrimSpace(body)
		if trimmed == "" {
			continue
		}
		ctxText, sc := buildChapterContextForChar(trimmed, names)
		// Never silently drop an explicitly selected/linked chapter (e.g. first-person "我" narrative).
		if ctxText == "" && strictSeedOnly {
			ctxText = firstNRunes(trimmed, 5000)
		}
		if ctxText != "" {
			if usedAdapted {
				adaptHitCount++
			}
			allHits = append(allHits, rescanChEvidence{
				order:       info.order,
				key:         info.key,
				title:       title,
				content:     ctxText,
				score:       sc,
				isSeed:      seedSet[info.key],
				usedAdapted: usedAdapted,
			})
		}
	}

	if len(allHits) <= 12 {
		evidences = allHits
	} else {
		picked := map[string]bool{}
		for i := 0; i < 3 && i < len(allHits); i++ {
			picked[allHits[i].key] = true
		}
		for i := max(0, len(allHits)-2); i < len(allHits); i++ {
			picked[allHits[i].key] = true
		}
		sortedByScore := append([]rescanChEvidence(nil), allHits...)
		sort.Slice(sortedByScore, func(i, j int) bool {
			if sortedByScore[i].score != sortedByScore[j].score {
				return sortedByScore[i].score > sortedByScore[j].score
			}
			if sortedByScore[i].isSeed != sortedByScore[j].isSeed {
				return sortedByScore[i].isSeed
			}
			return sortedByScore[i].order < sortedByScore[j].order
		})
		for _, h := range sortedByScore {
			if len(picked) >= 12 {
				break
			}
			picked[h.key] = true
		}
		for _, h := range allHits {
			if picked[h.key] {
				evidences = append(evidences, h)
			}
		}
	}
	return evidences, allHits, totalScanned, adaptHitCount, nodeByKey, keyByTitle
}

type scriptCastWardrobe struct {
	ChapterKey   string
	ChapterTitle string
	SceneHeading string
	Description  string
}

// extractScriptCastWardrobes deterministically pulls explicit per-scene `人物：` wardrobe
// declarations from rewritten promo_script chapters so same-age outfit changes (e.g. 寝衣 vs 宫装)
// are never skimmed or merged away during rescan (#737).
func extractScriptCastWardrobes(chKey, chTitle, body string, names []string) []scriptCastWardrobe {
	if strings.TrimSpace(body) == "" || len(names) == 0 {
		return nil
	}
	matchesName := func(raw string) bool {
		cand := strings.TrimSpace(raw)
		for _, n := range names {
			n = strings.TrimSpace(n)
			if n != "" && (cand == n || strings.HasPrefix(cand, n)) {
				return true
			}
		}
		return false
	}
	extractParen := func(s string) string {
		s = strings.TrimSpace(s)
		start := strings.IndexAny(s, "（(")
		if start < 0 {
			return ""
		}
		openRune := rune(s[start])
		if strings.HasPrefix(s[start:], "（") {
			openRune = '（'
		}
		rest := s[start+utf8.RuneLen(openRune):]
		end := strings.LastIndexAny(rest, "）)")
		if end < 0 {
			end = len(rest)
		}
		desc := strings.TrimSpace(rest[:end])
		desc = strings.TrimPrefix(desc, "我；")
		desc = strings.TrimPrefix(desc, "我;")
		desc = strings.TrimPrefix(desc, "我，")
		desc = strings.TrimPrefix(desc, "我、")
		desc = strings.TrimSpace(desc)
		if desc == "" || desc == "我" {
			return ""
		}
		return desc
	}

	var out []scriptCastWardrobe
	seen := map[string]bool{}
	lines := strings.Split(body, "\n")
	curScene := ""
	inCast := false
	for _, rawLn := range lines {
		ln := strings.TrimSpace(rawLn)
		if ln == "---HANDOFF---" {
			break
		}
		if strings.HasPrefix(ln, "## ") {
			curScene = strings.TrimSpace(strings.TrimPrefix(ln, "## "))
			inCast = false
			continue
		}
		if scriptTriangleScene.MatchString(ln) {
			curScene = ln
			inCast = false
			continue
		}
		if ln == "" || strings.HasPrefix(ln, "场景：") || strings.HasPrefix(ln, "场景:") || strings.HasPrefix(ln, "[") || strings.HasPrefix(ln, "【") || strings.HasPrefix(ln, "△") || strings.HasPrefix(ln, "▲") {
			inCast = false
			continue
		}
		if ln == "人物：" || ln == "人物:" {
			inCast = true
			continue
		}
		if strings.HasPrefix(ln, "人物：") || strings.HasPrefix(ln, "人物:") {
			inCast = false
			rest := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(ln, "人物："), "人物:"))
			// Single-line cast entry: split only top-level separators outside parentheses.
			parts := splitTopLevelCastEntries(rest)
			for _, part := range parts {
				part = strings.TrimSpace(part)
				namePart := part
				if idx := strings.IndexAny(part, "（("); idx > 0 {
					namePart = strings.TrimSpace(part[:idx])
				}
				if !matchesName(namePart) {
					continue
				}
				desc := extractParen(part)
				if desc == "" {
					continue
				}
				k := normEntityKey(curScene + "|" + desc)
				if !seen[k] {
					seen[k] = true
					out = append(out, scriptCastWardrobe{ChapterKey: chKey, ChapterTitle: chTitle, SceneHeading: curScene, Description: desc})
				}
			}
			continue
		}
		if inCast {
			namePart := ln
			if idx := strings.IndexAny(ln, "（("); idx > 0 {
				namePart = strings.TrimSpace(ln[:idx])
			}
			if !matchesName(namePart) {
				continue
			}
			desc := extractParen(ln)
			if desc == "" {
				continue
			}
			k := normEntityKey(curScene + "|" + desc)
			if !seen[k] {
				seen[k] = true
				out = append(out, scriptCastWardrobe{ChapterKey: chKey, ChapterTitle: chTitle, SceneHeading: curScene, Description: desc})
			}
		}
	}
	return out
}

// buildChapterContextForChar preserves full chapter context (up to 5000 runes, matching main scan)
// instead of cutting isolated ±100-rune fragments that lose scene/era atmosphere and confuse speakers (#737).
// For chapters > 5000 runes, keeps the opening 3200 runes plus high-scoring late excerpts around names.
func buildChapterContextForChar(body string, names []string) (string, int) {
	trimmed := strings.TrimSpace(body)
	if trimmed == "" {
		return "", 0
	}
	exAll, score := extractCharVisualExcerptsWithScore(trimmed, names, 10, 3200)
	if len(exAll) == 0 {
		return "", 0
	}
	runes := []rune(trimmed)
	if len(runes) <= 5000 {
		return trimmed, score
	}
	head := strings.TrimSpace(string(runes[:3200]))
	tailText := string(runes[3200:])
	lateEx, _ := extractCharVisualExcerptsWithScore(tailText, names, 5, 1600)
	if len(lateEx) == 0 {
		return head, score
	}
	return head + "\n\n[…同章后段该角色相关段落…]\n" + strings.Join(lateEx, "\n---\n"), score
}

var charVisualCueWords = []string{
	"身穿", "一袭", "衣", "袍", "衫", "裙", "甲", "胄", "铠", "裤", "裳", "褂", "袄", "靴", "鞋",
	"帽", "冠", "斗笠", "巾", "簪", "钗", "发", "髻", "鬓", "辫", "胡", "须", "眉", "眼", "眸", "瞳",
	"脸", "面容", "面色", "肤", "皱", "疤", "痣", "印记", "身材", "身形", "瘦", "胖", "高大", "矮",
	"苍老", "少年", "少女", "青年", "中年", "老者", "老妇", "幼年", "孩童", "俊", "丑", "苍白", "黝黑",
	"披", "斗篷", "面具", "蒙面", "面纱", "腰间", "头戴", "背负", "佩", "饰", "玉", "环", "镯", "链", "戒",
	"鳞", "角", "爪", "毛", "翼", "尾", "羽", "甲壳", "獠牙", "口器", "兽", "丈", "尺",
	"血", "伤", "战损", "破", "湿", "脏", "黑", "白", "青", "红", "蓝", "绿", "黄", "紫", "灰", "褐", "金", "银", "淡", "深", "暗",
	"麻", "丝", "绸", "皮", "铁", "铜", "木", "骨", "粗布", "锦", "换上", "褪下", "罩着", "裹着", "一身", "装束",
}

func filterSearchNames(primary string, aliases []string) []string {
	var out []string
	seen := map[string]bool{}
	skip := map[string]bool{"我": true, "他": true, "她": true, "你": true, "它": true, "老": true, "小": true, "人": true}
	add := func(raw string, allowSingle bool) {
		n := strings.TrimSpace(raw)
		if n == "" || seen[n] || skip[n] {
			return
		}
		if !allowSingle && utf8.RuneCountInString(n) < 2 {
			return
		}
		seen[n] = true
		out = append(out, n)
	}
	add(primary, true)
	for _, a := range aliases {
		add(a, false)
	}
	return out
}

// extractCharVisualExcerpts collects multiple non-overlapping visual excerpts around mentions
// of names in text, scoring by visual cue density while also preserving the opening mention (#734).
// Returns (excerpts, totalVisualScore).
func extractCharVisualExcerptsWithScore(text string, names []string, maxSnippets int, maxTotalRunes int) ([]string, int) {
	if strings.TrimSpace(text) == "" || len(names) == 0 {
		return nil, 0
	}
	if maxSnippets <= 0 {
		maxSnippets = 10
	}
	if maxTotalRunes <= 0 {
		maxTotalRunes = 3200
	}
	runes := []rune(text)
	totalLen := len(runes)

	type span struct {
		start int
		end   int
		score int
		first bool
	}
	var hits []span
	for _, rawName := range names {
		name := strings.TrimSpace(rawName)
		if name == "" {
			continue
		}
		nRunes := []rune(name)
		nLen := len(nRunes)
		if nLen == 0 || nLen > totalLen {
			continue
		}
		foundCount := 0
		for i := 0; i <= totalLen-nLen && foundCount < 150; i++ {
			match := true
			for j := 0; j < nLen; j++ {
				if runes[i+j] != nRunes[j] {
					match = false
					break
				}
			}
			if !match {
				continue
			}
			foundCount++
			s := max(0, i-100)
			e := min(totalLen, i+nLen+200)
			for k := i - 1; k >= max(0, i-140); k-- {
				if runes[k] == '\n' || runes[k] == '。' || runes[k] == '！' || runes[k] == '？' {
					s = k + 1
					break
				}
			}
			for k := i + nLen; k < min(totalLen, i+nLen+240); k++ {
				if runes[k] == '\n' || runes[k] == '。' || runes[k] == '！' || runes[k] == '？' {
					e = k + 1
					break
				}
			}
			seg := string(runes[s:e])
			score := 0
			for _, w := range charVisualCueWords {
				if strings.Contains(seg, w) {
					score++
				}
			}
			hits = append(hits, span{start: s, end: e, score: score, first: foundCount == 1 && len(hits) == 0})
			i += nLen + 16
		}
	}
	if len(hits) == 0 {
		return nil, 0
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].start != hits[j].start {
			return hits[i].start < hits[j].start
		}
		return hits[i].score > hits[j].score
	})
	var merged []span
	for _, h := range hits {
		if len(merged) > 0 && h.start <= merged[len(merged)-1].end+24 {
			prev := &merged[len(merged)-1]
			if h.end > prev.end {
				prev.end = h.end
			}
			if h.score > prev.score {
				prev.score = h.score
			}
			if h.first {
				prev.first = true
			}
			if prev.end-prev.start > 700 {
				prev.end = prev.start + 700
			}
			continue
		}
		merged = append(merged, h)
	}
	sort.Slice(merged, func(i, j int) bool {
		if merged[i].score != merged[j].score {
			return merged[i].score > merged[j].score
		}
		if merged[i].first != merged[j].first {
			return merged[i].first
		}
		return merged[i].start < merged[j].start
	})
	var chosen []span
	usedRunes := 0
	totalScore := 0
	for _, sp := range merged {
		if len(chosen) >= maxSnippets {
			break
		}
		sz := sp.end - sp.start
		if len(chosen) > 0 && usedRunes+sz > maxTotalRunes {
			continue
		}
		chosen = append(chosen, sp)
		usedRunes += sz
		totalScore += sp.score
	}
	sort.Slice(chosen, func(i, j int) bool { return chosen[i].start < chosen[j].start })
	out := make([]string, 0, len(chosen))
	for _, sp := range chosen {
		s := strings.TrimSpace(string(runes[sp.start:sp.end]))
		if s != "" {
			out = append(out, s)
		}
	}
	return out, totalScore
}

func extractCharVisualExcerpts(text string, names []string, maxSnippets int, maxTotalRunes int) []string {
	ex, _ := extractCharVisualExcerptsWithScore(text, names, maxSnippets, maxTotalRunes)
	return ex
}

func isCreatureRoleTag(roleTag string) bool {
	rt := strings.TrimSpace(roleTag)
	for _, kw := range []string{"妖兽", "灵兽", "坐骑", "怪物", "灵虫", "傀儡", "兽", "虫", "妖"} {
		if strings.Contains(rt, kw) {
			return true
		}
	}
	return false
}

func (s *Server) assetKitRescanCharacter(_ http.ResponseWriter, r *http.Request) (any, error) {
	s.EnsureAssetKitsMigrated()
	kitID := strings.TrimSpace(r.PathValue("id"))
	charID := strings.TrimSpace(r.PathValue("charId"))
	var req assetKitRescanCharReq
	_ = decode(r, &req)

	s.assetKitMu.Lock()
	kit, err := s.loadAssetKitDocUnlocked(kitID)
	if err != nil || kit == nil {
		s.assetKitMu.Unlock()
		return nil, notFound("未找到指定的资产库")
	}
	charIdx := -1
	for i := range kit.Characters {
		if kit.Characters[i].ID == charID {
			charIdx = i
			break
		}
	}
	if charIdx < 0 {
		s.assetKitMu.Unlock()
		return nil, notFound("未找到指定的角色")
	}
	origChar := kit.Characters[charIdx]
	bookTitle := kit.Name
	eraSpec := kit.EraSpec
	worldSetting := kit.Summary
	linkedDir := firstStr(strings.TrimSpace(req.Dir), strings.TrimSpace(kit.LinkedNovelStudioDir))
	s.assetKitMu.Unlock()

	if linkedDir == "" {
		for _, summary := range s.listAllNovelStudioProjectSummaries() {
			if asString(summary["assetKitId"]) == kitID {
				linkedDir = strings.TrimSpace(asString(summary["dir"]))
				break
			}
		}
	}

	textSource := strings.TrimSpace(req.TextSource)
	if textSource != "original_only" {
		textSource = "adaptation_first"
	}
	scope := strings.TrimSpace(req.Scope)
	if scope != "full_book" {
		scope = "linked"
	}

	projAbs := ""
	activeAdapt := novelStudioDefaultAdaptation
	if linkedDir != "" {
		if abs, pErr := s.activeNovelProjectDir(linkedDir); pErr == nil {
			projAbs = abs
			// Do NOT silently auto-generate/overwrite Art Bible during single-character rescan (#737).
			if m, _ := loadNovelStudioManifest(projAbs); m != nil {
				bookTitle = firstStr(m.Title, bookTitle)
				eraSpec = firstStr(m.EraSpec, eraSpec)
				worldSetting = firstStr(m.WorldSetting, worldSetting)
				activeAdapt = firstStr(strings.TrimSpace(m.ActiveAdaptation), novelStudioDefaultAdaptation)
			}
		}
	}

	names := filterSearchNames(origChar.Name, origChar.Aliases)
	seedKeys := cleanStringList(req.ChapterKeys, 120)
	if len(seedKeys) == 0 {
		seedKeys = append(seedKeys, origChar.ChapterKeys...)
		for _, lk := range origChar.Looks {
			seedKeys = append(seedKeys, lk.ChapterKeys...)
		}
		seedKeys = cleanStringList(seedKeys, 120)
	}

	evidences, allHits, totalScanned, adaptHitCount, _, _ := collectRescanChapterEvidences(
		projAbs, activeAdapt, textSource, scope, names, seedKeys,
	)

	matchedChKeys := make([]string, 0, len(allHits))
	for _, h := range allHits {
		matchedChKeys = append(matchedChKeys, h.key)
	}

	ctx := r.Context()
	designModel := strings.TrimSpace(req.ModelRef)
	fastModel := firstStr(strings.TrimSpace(req.FastModelRef), designModel)
	entityKind := "character"
	if isCreatureRoleTag(origChar.RoleTag) {
		entityKind = "creature"
	}

	// Build target-name lookup set so Map-Reduce keeps only the requested entity (matching by name or alias).
	targetKeys := map[string]bool{}
	for _, n := range names {
		if nk := normEntityKey(n); nk != "" {
			targetKeys[nk] = true
		}
	}
	matchesTargetEntity := func(rc scanExtractEntity) bool {
		if targetKeys[normEntityKey(rc.Name)] {
			return true
		}
		for _, al := range rc.Aliases {
			al = strings.TrimSpace(al)
			if utf8.RuneCountInString(al) >= 2 && targetKeys[normEntityKey(al)] {
				return true
			}
		}
		return false
	}

	// ============================================================
	// Phase 1 (Map): EXACT same pipeline as main window!
	// Uses computeScanWindows + scanNovelAssetExtractWindow with bisect retry (#737).
	// ============================================================
	type winOutcome struct {
		inputs  []scanChapterInput
		results []*scanExtractWindowResult
		err     error
	}
	var outcomes []winOutcome
	windowCount := 0
	if len(evidences) > 0 {
		chosenNodes := make([]NovelStudioChapterNode, 0, len(evidences))
		evByKey := map[string]rescanChEvidence{}
		for _, ev := range evidences {
			chosenNodes = append(chosenNodes, NovelStudioChapterNode{
				Key:       ev.key,
				Title:     ev.title,
				RuneCount: utf8.RuneCountInString(ev.content),
			})
			evByKey[ev.key] = ev
		}
		windows := computeScanWindows(chosenNodes)
		windowCount = len(windows)
		outcomes = make([]winOutcome, len(windows))

		rescanLookHints := formatExistingKitLookHints([]NovelCharacter{origChar})
		var extractWithBisect func(inputs []scanChapterInput) ([]*scanExtractWindowResult, error)
		extractWithBisect = func(inputs []scanChapterInput) ([]*scanExtractWindowResult, error) {
			res, wErr := s.scanNovelAssetExtractWindow(ctx, fastModel, bookTitle, eraSpec, worldSetting, rescanLookHints, "", false, inputs)
			if wErr == nil {
				return []*scanExtractWindowResult{res}, nil
			}
			if len(inputs) <= 1 || ctx.Err() != nil {
				return nil, wErr
			}
			mid := len(inputs) / 2
			r1, e1 := extractWithBisect(inputs[:mid])
			r2, e2 := extractWithBisect(inputs[mid:])
			out := append(r1, r2...)
			if e1 != nil {
				return out, e1
			}
			return out, e2
		}

		sem := make(chan struct{}, scanConcurrency)
		var wg sync.WaitGroup
		for wi, win := range windows {
			if ctx.Err() != nil {
				break
			}
			inputs := make([]scanChapterInput, 0, len(win))
			for _, ch := range win {
				ev := evByKey[ch.Key]
				inputs = append(inputs, scanChapterInput{Key: ch.Key, Title: ch.Title, Text: ev.content})
			}
			wg.Add(1)
			go func(idx int, ins []scanChapterInput) {
				defer wg.Done()
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-ctx.Done():
					return
				}
				resList, wErr := extractWithBisect(ins)
				outcomes[idx] = winOutcome{inputs: ins, results: resList, err: wErr}
			}(wi, inputs)
		}
		wg.Wait()
	}

	// ============================================================
	// Reduce: EXACT same deterministic chapter-order merge as main window!
	// ============================================================
	roleTag := origChar.RoleTag
	mergedAliases := append([]string(nil), origChar.Aliases...)
	var generalClues []string
	type reducedLookBucket struct {
		label       string
		period      string
		age         string
		identity    string
		outfitScene string
		chapters    []string
		clues       []string
	}
	lookOrder := []string{}
	lookBuckets := map[string]*reducedLookBucket{}
	matchedInMap := false
	var firstMapErr error
	successWindows := 0

	mergeEntity := func(rc scanExtractEntity, kind string, winInputs []scanChapterInput) {
		if !matchesTargetEntity(rc) {
			return
		}
		matchedInMap = true
		if kind == "creature" {
			entityKind = "creature"
		}
		if rt := strings.TrimSpace(rc.RoleTag); rt != "" {
			roleTag = rt
		}
		appendUniqueClue(&generalClues, rc.Clues, 6)
		for _, al := range rc.Aliases {
			al = strings.TrimSpace(al)
			if al == "" || normEntityKey(al) == normEntityKey(origChar.Name) {
				continue
			}
			dup := false
			for _, ex := range mergedAliases {
				if normEntityKey(ex) == normEntityKey(al) {
					dup = true
					break
				}
			}
			if !dup {
				mergedAliases = append(mergedAliases, al)
			}
		}
		for _, lc := range rc.LookClues {
			lbl := strings.TrimSpace(lc.Label)
			if lbl == "" || isBaseModelLabel(lbl) || normEntityKey(lbl) == normEntityKey("默认常态") {
				continue
			}
			lk := normEntityKey(lbl)
			b := lookBuckets[lk]
			if b == nil {
				b = &reducedLookBucket{label: lbl, period: strings.TrimSpace(lc.PeriodTag), age: strings.TrimSpace(lc.Age), identity: strings.TrimSpace(lc.Identity), outfitScene: strings.TrimSpace(lc.OutfitScene)}
				lookBuckets[lk] = b
				lookOrder = append(lookOrder, lk)
			}
			if b.period == "" && strings.TrimSpace(lc.PeriodTag) != "" {
				b.period = strings.TrimSpace(lc.PeriodTag)
			}
			if b.age == "" && strings.TrimSpace(lc.Age) != "" {
				b.age = strings.TrimSpace(lc.Age)
			}
			if b.identity == "" && strings.TrimSpace(lc.Identity) != "" {
				b.identity = strings.TrimSpace(lc.Identity)
			}
			if b.outfitScene == "" && strings.TrimSpace(lc.OutfitScene) != "" {
				b.outfitScene = strings.TrimSpace(lc.OutfitScene)
			}
			for _, in := range winInputs {
				if slices.Contains(lc.ChapterTitles, in.Title) || len(winInputs) == 1 || strings.Contains(in.Text, lbl) || (lc.PeriodTag != "" && strings.Contains(in.Text, lc.PeriodTag)) {
					b.chapters = appendUniqueStrings(b.chapters, in.Key)
				}
			}
			appendUniqueClue(&b.clues, lc.Clues, 4)
		}
	}

	for _, oc := range outcomes {
		if oc.err != nil && firstMapErr == nil {
			firstMapErr = oc.err
		}
		for _, res := range oc.results {
			if res == nil {
				continue
			}
			successWindows++
			for _, rc := range res.Characters {
				mergeEntity(rc, "character", oc.inputs)
			}
			for _, rc := range res.Creatures {
				mergeEntity(rc, "creature", oc.inputs)
			}
		}
	}
	if len(outcomes) > 0 && successWindows == 0 && firstMapErr != nil {
		return nil, fmt.Errorf("重新提取章节线索失败：%w", firstMapErr)
	}

	cluesText := joinClues(generalClues, 260)
	var lookClues []scanExtractLookClue
	lookChKeys := map[string][]string{}
	for _, lk := range lookOrder {
		b := lookBuckets[lk]
		lookClues = append(lookClues, scanExtractLookClue{
			Label:       b.label,
			PeriodTag:   b.period,
			Age:         b.age,
			BaseAge:     b.age,
			Identity:    b.identity,
			OutfitScene: b.outfitScene,
			Clues:       joinClues(b.clues, 180),
		})
		if len(b.chapters) > 0 {
			lookChKeys[normEntityKey(b.label)] = b.chapters
		}
	}

	// ============================================================
	// Phase 2 (Design): EXACT same synthesizeAssetCharBatch call as main window!
	// ============================================================
	designIn := designCharInput{
		ID:         origChar.ID,
		Name:       origChar.Name,
		EntityKind: entityKind,
		RoleTag:    roleTag,
		Aliases:    cleanStringList(mergedAliases, 12),
		Clues:      cluesText,
		Looks:      lookClues,
	}
	if entityKind != "creature" && needsCharacterVoice(origChar) {
		v := newVoiceEvidence(kit.Characters)
		for _, hit := range allHits {
			v.read(hit.content)
		}
		designIn.DialogueSamples = v.samples[origChar.ID]
	}
	out, dErr := s.synthesizeAssetCharBatch(ctx, designModel, bookTitle, eraSpec, worldSetting, "", []designCharInput{designIn})
	if dErr != nil {
		out, dErr = s.synthesizeAssetCharBatch(ctx, designModel, bookTitle, eraSpec, worldSetting, "", []designCharInput{designIn})
	}
	if dErr != nil {
		return nil, dErr
	}
	allChars := out.allCharacters()
	if len(allChars) == 0 {
		return nil, fmt.Errorf("模型未返回有效的角色设计，请重试")
	}
	designed := allChars[0]

	var newLooks []NovelCharacterLook
	seenLookKey := map[string]bool{}
	for _, dl := range designed.Looks {
		lbl := firstStr(strings.TrimSpace(dl.Label), "默认常态")
		if isBaseModelLabel(lbl) {
			continue
		}
		app := firstStr(strings.TrimSpace(dl.Appearance), strings.TrimSpace(designed.Appearance))
		if app == "" {
			continue
		}
		nk := normEntityKey(lbl)
		if seenLookKey[nk] {
			continue
		}
		seenLookKey[nk] = true
		dm := inferLookDeriveMode(lbl, dl.PeriodTag, app)
		age := canonicalizeAgeKey(firstStr(strings.TrimSpace(dl.Age), strings.TrimSpace(designed.Age)))
		newLooks = append(newLooks, NovelCharacterLook{
			ID:          "look_" + newShortID(),
			Label:       lbl,
			PeriodTag:   strings.TrimSpace(dl.PeriodTag),
			Age:         age,
			BaseAge:     firstStr(canonicalizeAgeKey(dl.BaseAge), age),
			Identity:    strings.TrimSpace(dl.Identity),
			OutfitScene: strings.TrimSpace(dl.OutfitScene),
			Appearance:  app,
			ChapterKeys: lookChKeys[nk],
			DeriveMode:  dm,
			LockBaseRef: dm != "independent",
		})
	}

	// Single targeted retry for any missing lookClue; NEVER dump raw uncleaned clues as a formal look.
	if len(newLooks) > 0 {
		var droppedLooks []scanExtractLookClue
		for _, lc := range lookClues {
			if !seenLookKey[normEntityKey(lc.Label)] {
				droppedLooks = append(droppedLooks, lc)
			}
		}
		if len(droppedLooks) > 0 {
			retryIn := designIn
			retryIn.Looks = droppedLooks
			if rOut, rErr := s.synthesizeAssetCharBatch(ctx, designModel, bookTitle, eraSpec, worldSetting, "", []designCharInput{retryIn}); rErr == nil && len(rOut.allCharacters()) > 0 {
				for _, dl := range rOut.allCharacters()[0].Looks {
					lbl := strings.TrimSpace(dl.Label)
					if lbl == "" || isBaseModelLabel(lbl) || seenLookKey[normEntityKey(lbl)] {
						continue
					}
					app := strings.TrimSpace(dl.Appearance)
					if app == "" {
						continue
					}
					nk := normEntityKey(lbl)
					seenLookKey[nk] = true
					dm := inferLookDeriveMode(lbl, dl.PeriodTag, app)
					age := canonicalizeAgeKey(firstStr(strings.TrimSpace(dl.Age), strings.TrimSpace(designed.Age)))
					newLooks = append(newLooks, NovelCharacterLook{
						ID:          "look_" + newShortID(),
						Label:       lbl,
						PeriodTag:   strings.TrimSpace(dl.PeriodTag),
						Age:         age,
						BaseAge:     firstStr(canonicalizeAgeKey(dl.BaseAge), age),
						Identity:    strings.TrimSpace(dl.Identity),
						OutfitScene: strings.TrimSpace(dl.OutfitScene),
						Appearance:  app,
						ChapterKeys: lookChKeys[nk],
						DeriveMode:  dm,
						LockBaseRef: dm != "independent",
					})
				}
			}
		}
	}

	// First real look serves as baseline — never label it "age_shift" against nothing (#737).
	if len(newLooks) > 0 && newLooks[0].DeriveMode == "age_shift" {
		newLooks[0].DeriveMode = "lock_face"
	}

	if len(newLooks) == 0 {
		app := strings.TrimSpace(designed.Appearance)
		if app == "" {
			return nil, fmt.Errorf("模型未返回有效的角色外貌描述，请重试")
		}
		age := canonicalizeAgeKey(designed.Age)
		newLooks = append(newLooks, NovelCharacterLook{
			ID:          "look_" + newShortID(),
			Label:       "默认常态",
			Age:         age,
			BaseAge:     firstStr(canonicalizeAgeKey(designed.BaseAge), age),
			Identity:    strings.TrimSpace(designed.Identity),
			OutfitScene: strings.TrimSpace(designed.OutfitScene),
			Appearance:  app,
			ChapterKeys: append([]string(nil), matchedChKeys...),
			DeriveMode:  "independent",
			LockBaseRef: false,
		})
	}

	s.assetKitMu.Lock()
	defer s.assetKitMu.Unlock()
	freshKit, err := s.loadAssetKitDocUnlocked(kitID)
	if err != nil || freshKit == nil {
		return nil, notFound("未找到指定的资产库")
	}
	targetIdx := -1
	for i := range freshKit.Characters {
		if freshKit.Characters[i].ID == charID {
			targetIdx = i
			break
		}
	}
	if targetIdx < 0 {
		return nil, notFound("未找到指定的角色")
	}
	c := &freshKit.Characters[targetIdx]
	fillCharacterVoice(c, designed.VoicePrompt)
	// Preserve identity, voice bindings, and union of chapter links; wipe all old prompts & images.
	c.RoleTag = roleTag
	if len(mergedAliases) > 0 {
		c.Aliases = cleanStringList(mergedAliases, 12)
	}
	c.ChapterKeys = cleanStringList(append(append([]string(nil), origChar.ChapterKeys...), matchedChKeys...), 120)
	c.BaseFeatures = strings.TrimSpace(designed.BaseFeatures)
	c.Wardrobe = ""
	// A rescan replaces the artwork, not a matching outfit's explicit style.
	for i := range newLooks {
		for _, old := range c.Looks {
			if old.StylePinned && normEntityKey(old.Label) == normEntityKey(newLooks[i].Label) && canonicalizeAgeKey(old.Age) == canonicalizeAgeKey(newLooks[i].Age) {
				newLooks[i].StyleID, newLooks[i].StylePinned = old.StyleID, true
				break
			}
		}
	}
	c.Looks = newLooks
	c.ActiveLookID = newLooks[0].ID
	c.Appearance = newLooks[0].Appearance
	c.RefSpecs = nil
	c.AssetReview = AssetReview{}
	ensureCharacterBaseModelLook(c, freshKit.DefaultStyleID)
	freshKit.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	savedKit, err := s.saveAssetKitDocUnlocked(freshKit)
	if err != nil {
		return nil, err
	}
	var savedChar NovelCharacter
	for _, sc := range savedKit.Characters {
		if sc.ID == charID {
			savedChar = sc
			break
		}
	}
	return map[string]any{
		"ok":             true,
		"kit":            savedKit,
		"character":      savedChar,
		"scannedCount":   totalScanned,
		"evidenceCount":  len(evidences),
		"totalHitsCount": len(allHits),
		"adaptHitCount":  adaptHitCount,
		"windowCount":    windowCount,
		"matchedInMap":   matchedInMap,
		"clueCount":      len(generalClues),
		"lookCount":      len(newLooks),
		"textSource":     textSource,
		"scope":          scope,
		"hasNovelLink":   projAbs != "",
	}, nil
}

func absInt(x int) int {
	if x < 0 {
		return -x
	}
	return x
}
