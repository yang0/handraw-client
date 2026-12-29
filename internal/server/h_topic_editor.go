package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/yang0/handraw-client/internal/jobs"
	"github.com/yang0/handraw-client/internal/providers"
	"github.com/yang0/handraw-client/internal/resources"
	"github.com/yang0/handraw-client/internal/skills"
	"github.com/yang0/handraw-client/internal/store"
)

func (s *Server) saveTopicEditor(ed *TopicEditorDoc) error {
	now := time.Now().UTC().Format(time.RFC3339)
	if ed.CreatedAt == "" {
		ed.CreatedAt = now
	}
	ed.UpdatedAt = now
	if ed.Version <= 0 {
		ed.Version = 1
	}
	ed.Platform = normalizeTopicPlatform(ed.Platform)
	if strings.TrimSpace(ed.Slug) == "" {
		ed.Slug = skills.SanitizeID(ed.Name)
		if ed.Slug == "" {
			ed.Slug = strings.TrimPrefix(ed.ID, "te_")
		}
	}
	ed.SkillID = topicEditorSkillID(ed.Slug, ed.ID)
	if strings.TrimSpace(ed.CompiledMD) == "" {
		ed.CompiledMD = renderTopicEditorSkillMD(ed)
	}
	raw, err := json.Marshal(ed)
	if err != nil {
		return err
	}
	return s.DB.PutDoc(&store.Doc{
		Kind:      topicEditorDocKind,
		ID:        ed.ID,
		Name:      ed.Name,
		Data:      raw,
		CreatedAt: ed.CreatedAt,
		UpdatedAt: ed.UpdatedAt,
	})
}

func (s *Server) loadTopicEditor(id string) (*TopicEditorDoc, error) {
	doc, err := s.DB.GetDoc(topicEditorDocKind, strings.TrimSpace(id))
	if err != nil {
		return nil, notFound("选题主编不存在")
	}
	var ed TopicEditorDoc
	if err := json.Unmarshal(doc.Data, &ed); err != nil {
		return nil, bad("选题主编数据损坏")
	}
	if ed.ID == "" {
		ed.ID = doc.ID
	}
	return &ed, nil
}

func (s *Server) syncTopicEditorSkillFile(ed *TopicEditorDoc) {
	if ed == nil || strings.TrimSpace(ed.CompiledMD) == "" {
		return
	}
	desc := fmt.Sprintf("专属爆款选题主编（%s · v%d）", firstStr(ed.Platform, "xiaohongshu"), maxInt(1, ed.Version))
	_, _ = s.skillsManager().InstallInline(ed.SkillID, ed.Name, desc, ed.CompiledMD, "topic-editor")
	s.Emit("skills", map[string]any{"action": "topic_editor_synced", "id": ed.SkillID})
}

func (s *Server) listTopicSamplesForEditor(editorID string) []TopicSampleDoc {
	docs, err := s.DB.ListDocs(topicSampleDocKind, false)
	if err != nil {
		return nil
	}
	var out []TopicSampleDoc
	for _, d := range docs {
		var sm TopicSampleDoc
		if json.Unmarshal(d.Data, &sm) == nil && sm.EditorID == editorID {
			if sm.ID == "" {
				sm.ID = d.ID
			}
			out = append(out, sm)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt > out[j].CreatedAt })
	return out
}

func (s *Server) saveTopicSample(sm *TopicSampleDoc) error {
	now := time.Now().UTC().Format(time.RFC3339)
	if sm.CreatedAt == "" {
		sm.CreatedAt = now
	}
	sm.UpdatedAt = now
	raw, err := json.Marshal(sm)
	if err != nil {
		return err
	}
	return s.DB.PutDoc(&store.Doc{
		Kind:      topicSampleDocKind,
		ID:        sm.ID,
		Name:      firstNRunes(sm.Title, 48),
		Data:      raw,
		CreatedAt: sm.CreatedAt,
		UpdatedAt: sm.UpdatedAt,
	})
}

func (s *Server) listTopicSessionsForEditor(editorID string, limit int) []TopicSessionDoc {
	docs, err := s.DB.ListDocs(topicSessionDocKind, false)
	if err != nil {
		return nil
	}
	var out []TopicSessionDoc
	for _, d := range docs {
		var ss TopicSessionDoc
		if json.Unmarshal(d.Data, &ss) == nil && ss.EditorID == editorID {
			if ss.ID == "" {
				ss.ID = d.ID
			}
			out = append(out, ss)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt > out[j].CreatedAt })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

func (s *Server) saveTopicSession(ss *TopicSessionDoc) error {
	now := time.Now().UTC().Format(time.RFC3339)
	if ss.CreatedAt == "" {
		ss.CreatedAt = now
	}
	ss.UpdatedAt = now
	raw, err := json.Marshal(ss)
	if err != nil {
		return err
	}
	return s.DB.PutDoc(&store.Doc{
		Kind:      topicSessionDocKind,
		ID:        ss.ID,
		Name:      firstNRunes(firstStr(ss.InputSummary, ss.Mode), 48),
		Data:      raw,
		CreatedAt: ss.CreatedAt,
		UpdatedAt: ss.UpdatedAt,
	})
}

func (s *Server) loadTopicSession(id string) (*TopicSessionDoc, error) {
	doc, err := s.DB.GetDoc(topicSessionDocKind, strings.TrimSpace(id))
	if err != nil {
		return nil, notFound("决策会话不存在")
	}
	var ss TopicSessionDoc
	if err := json.Unmarshal(doc.Data, &ss); err != nil {
		return nil, bad("决策会话数据损坏")
	}
	if ss.ID == "" {
		ss.ID = doc.ID
	}
	return &ss, nil
}

type workOutcomeSummary struct {
	RunID       string
	Title       string
	Style       string
	Layout      string
	Outcome     WorkOutcome
	CreatedAt   string
}

func (s *Server) collectRecentWorkOutcomes(editorID string, limit int) []workOutcomeSummary {
	editorID = strings.TrimSpace(editorID)
	if editorID == "" {
		return nil
	}
	if limit <= 0 {
		limit = 16
	}
	runs, _, err := s.DB.ListRuns(store.RunQuery{Limit: 120})
	if err != nil {
		return nil
	}
	var matched []workOutcomeSummary
	for _, r := range runs {
		if len(r.Meta) == 0 {
			continue
		}
		var meta map[string]any
		if json.Unmarshal(r.Meta, &meta) != nil {
			continue
		}
		rawOut, ok := meta["outcome"]
		if !ok || rawOut == nil {
			continue
		}
		b, _ := json.Marshal(rawOut)
		var out WorkOutcome
		if json.Unmarshal(b, &out) != nil || strings.TrimSpace(out.Rating) == "" {
			continue
		}
		tmEditorID := ""
		if tm, ok := meta["topicMeta"].(map[string]any); ok {
			tmEditorID = strings.TrimSpace(asString(tm["editorId"]))
			if out.PatternName == "" {
				out.PatternName = strings.TrimSpace(asString(tm["patternName"]))
			}
		}
		if tmEditorID != "" {
			out.TopicEditorID = tmEditorID
		} else {
			out.TopicEditorID = strings.TrimSpace(out.TopicEditorID)
		}
		if out.TopicEditorID != editorID {
			continue
		}
		var rec struct {
			StyleIds []string `json:"styleIds"`
			LayoutID string   `json:"layoutId"`
		}
		_ = json.Unmarshal(r.Recipe, &rec)
		styleCode := ""
		if len(rec.StyleIds) > 0 {
			styleCode = rec.StyleIds[0]
		}
		matched = append(matched, workOutcomeSummary{
			RunID:     r.ID,
			Title:     firstStr(r.Title, firstNRunes(r.OriginalRequest, 32), "未命名作品"),
			Style:     styleCode,
			Layout:    rec.LayoutID,
			Outcome:   out,
			CreatedAt: r.CreatedAt,
		})
		if len(matched) >= limit {
			break
		}
	}
	return matched
}

const (
	topicCompiledMDMaxRunes  = 6000
	topicLongLLMTimeout      = 120 * time.Second
	topicStandardLLMTimeout  = 90 * time.Second
)

var reSBCoverPrefix = regexp.MustCompile(`(?i)^\s*(?:P\s*1\s*)?封面(?:海报|大字|页)?\s*[：:·\-—]?\s*`)

func (s *Server) unmarshalTopicJSON(op, raw, finishReason string, dst any) error {
	repaired, ok := extractAndRepairJSON(raw)
	var unmarshalErr error
	if ok {
		if err := json.Unmarshal([]byte(repaired), dst); err == nil {
			return nil
		} else {
			unmarshalErr = err
		}
	}
	if s.Log != nil {
		errText := ""
		if unmarshalErr != nil {
			errText = unmarshalErr.Error()
		}
		s.Log.Warn("topic_editor_json_parse_failed",
			"op", op,
			"extractOK", ok,
			"err", errText,
			"diag", formatJSONDiagnosticSnippet(raw, finishReason))
	}
	return fmt.Errorf("invalid topic editor json (%s)", op)
}

type topicDecisionLLMResp struct {
	PrimaryPick  *TopicPickCard      `json:"primaryPick"`
	Alternatives []TopicPickCard     `json:"alternatives"`
	Rejected     []TopicRejectedItem `json:"rejected"`
}

func topicMapGet(m map[string]any, keys ...string) any {
	if m == nil {
		return nil
	}
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			return v
		}
	}
	for _, k := range keys {
		kl := strings.ToLower(k)
		for mk, mv := range m {
			if mv != nil && strings.ToLower(mk) == kl {
				return mv
			}
		}
	}
	return nil
}

func coerceTopicString(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(x)
	case float64:
		if x == float64(int64(x)) {
			return stringFromInt(int(x))
		}
		return fmt.Sprintf("%g", x)
	case bool:
		if x {
			return "true"
		}
		return "false"
	case []any:
		var parts []string
		for _, item := range x {
			if s := coerceTopicString(item); s != "" {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, "、")
	case map[string]any:
		for _, k := range []string{"text", "content", "title", "reason", "name", "summary", "desc", "value"} {
			if s := coerceTopicString(topicMapGet(x, k)); s != "" {
				return s
			}
		}
	}
	return ""
}

var reFirstPositiveInt = regexp.MustCompile(`\d+`)

func coerceTopicInt(v any) int {
	switch x := v.(type) {
	case float64:
		return int(x + 0.5)
	case int:
		return x
	case int64:
		return int(x)
	case string:
		if m := reFirstPositiveInt.FindString(strings.TrimSpace(x)); m != "" {
			n := 0
			for i := 0; i < len(m); i++ {
				n = n*10 + int(m[i]-'0')
			}
			return n
		}
	}
	return 0
}

func coerceTopicStringSlice(v any, splitLines bool) []string {
	switch x := v.(type) {
	case nil:
		return nil
	case string:
		t := strings.TrimSpace(x)
		if t == "" || t == "无" || t == "暂无" || t == "-" || strings.EqualFold(t, "none") || strings.EqualFold(t, "null") {
			return nil
		}
		if !splitLines {
			return []string{t}
		}
		var out []string
		for _, ln := range strings.Split(strings.ReplaceAll(t, "\r\n", "\n"), "\n") {
			if s := strings.TrimSpace(ln); s != "" {
				out = append(out, s)
			}
		}
		return out
	case []any:
		var out []string
		for _, item := range x {
			switch it := item.(type) {
			case string:
				if s := strings.TrimSpace(it); s != "" {
					out = append(out, s)
				}
			case map[string]any:
				var segs []string
				if pg := coerceTopicString(topicMapGet(it, "page", "pageNo", "index", "step")); pg != "" {
					if !strings.HasPrefix(strings.ToUpper(pg), "P") && reFirstPositiveInt.MatchString(pg) {
						pg = "P" + pg
					}
					segs = append(segs, pg)
				}
				if ttl := coerceTopicString(topicMapGet(it, "title", "heading", "name")); ttl != "" {
					segs = append(segs, ttl)
				}
				if body := coerceTopicString(topicMapGet(it, "content", "scene", "desc", "description", "text", "topic", "visual")); body != "" {
					segs = append(segs, body)
				}
				if joined := strings.TrimSpace(strings.Join(segs, "：")); joined != "" {
					out = append(out, joined)
				}
			default:
				if s := coerceTopicString(it); s != "" {
					out = append(out, s)
				}
			}
		}
		return out
	}
	return nil
}

func coerceTopicLightItem(v any) TopicLightItem {
	switch x := v.(type) {
	case string:
		st := strings.ToLower(strings.TrimSpace(x))
		if st == "green" || st == "yellow" || st == "red" {
			return TopicLightItem{Status: st}
		}
		return TopicLightItem{Status: "yellow", Reason: strings.TrimSpace(x)}
	case map[string]any:
		return TopicLightItem{
			Status: coerceTopicString(topicMapGet(x, "status", "level", "light")),
			Reason: coerceTopicString(topicMapGet(x, "reason", "detail", "desc", "comment")),
			FixTip: coerceTopicString(topicMapGet(x, "fixTip", "fix_tip", "tip", "suggestion")),
		}
	}
	return TopicLightItem{}
}

func coerceTopicPickCard(v any) *TopicPickCard {
	m, ok := v.(map[string]any)
	if !ok || m == nil {
		return nil
	}
	card := &TopicPickCard{
		ID:             coerceTopicString(topicMapGet(m, "id")),
		Slot:           coerceTopicString(topicMapGet(m, "slot")),
		GoalBadge:      coerceTopicString(topicMapGet(m, "goalBadge", "goal_badge", "badge")),
		CoverTitle:     coerceTopicString(topicMapGet(m, "coverTitle", "cover_title", "title")),
		CoverSubtitle:  coerceTopicString(topicMapGet(m, "coverSubtitle", "cover_subtitle", "subtitle")),
		VisualScene:    coerceTopicString(topicMapGet(m, "visualScene", "visual_scene", "scene")),
		AngleSummary:   coerceTopicString(topicMapGet(m, "angleSummary", "angle_summary", "angle")),
		HardReason:     coerceTopicString(topicMapGet(m, "hardReason", "hard_reason", "reason")),
		MatchedPattern: coerceTopicString(topicMapGet(m, "matchedPattern", "matched_pattern", "pattern")),
		EvidenceSource: coerceTopicString(topicMapGet(m, "evidenceSource", "evidence_source", "evidence")),
		CommentSignals: coerceTopicStringSlice(topicMapGet(m, "commentSignals", "comment_signals"), false),
		SourceIdx:      coerceTopicInt(topicMapGet(m, "sourceIdx", "source_idx", "candidateIdx", "candidate_idx")),
		SourceType:     coerceTopicString(topicMapGet(m, "sourceType", "source_type")),
		SourceID:       coerceTopicString(topicMapGet(m, "sourceId", "source_id")),
		SourceTitle:    coerceTopicString(topicMapGet(m, "sourceTitle", "source_title")),
		SourceURL:      coerceTopicString(topicMapGet(m, "sourceUrl", "source_url", "url")),
		Feedback:       coerceTopicString(topicMapGet(m, "feedback")),
	}
	if specMap, ok := topicMapGet(m, "recommendedSpec", "recommended_spec", "spec").(map[string]any); ok {
		card.RecommendedSpec = TopicVisualRecipe{
			Platform:   coerceTopicString(topicMapGet(specMap, "platform")),
			Ratio:      coerceTopicString(topicMapGet(specMap, "ratio")),
			Layout:     coerceTopicString(topicMapGet(specMap, "layout")),
			LayoutKind: coerceTopicString(topicMapGet(specMap, "layoutKind", "layout_kind")),
			Style:      coerceTopicString(topicMapGet(specMap, "style")),
			PageCount:  coerceTopicInt(topicMapGet(specMap, "pageCount", "page_count", "pages")),
			Outline:    coerceTopicStringSlice(topicMapGet(specMap, "outline", "pagesOutline", "slides"), true),
		}
	}
	if lightsMap, ok := topicMapGet(m, "lights", "fourLights", "four_lights").(map[string]any); ok {
		card.Lights = TopicFourLights{
			Visualizable: coerceTopicLightItem(topicMapGet(lightsMap, "visualizable")),
			Hook3s:       coerceTopicLightItem(topicMapGet(lightsMap, "hook3s", "hook_3s")),
			SaveWorthy:   coerceTopicLightItem(topicMapGet(lightsMap, "saveWorthy", "save_worthy")),
			InfoGap:      coerceTopicLightItem(topicMapGet(lightsMap, "infoGap", "info_gap")),
		}
	}
	if strings.TrimSpace(card.CoverTitle) == "" {
		return nil
	}
	return card
}

func coerceTopicRejectedList(v any) []TopicRejectedItem {
	var rawList []any
	switch x := v.(type) {
	case []any:
		rawList = x
	case map[string]any:
		rawList = []any{x}
	default:
		return nil
	}
	out := make([]TopicRejectedItem, 0, len(rawList))
	for _, it := range rawList {
		switch m := it.(type) {
		case map[string]any:
			title := coerceTopicString(topicMapGet(m, "title", "topic", "coverTitle", "name"))
			reason := coerceTopicString(topicMapGet(m, "reason", "why", "detail"))
			if title == "" && reason == "" {
				continue
			}
			out = append(out, TopicRejectedItem{
				Title:      firstStr(title, "未命名候选"),
				Reason:     reason,
				HitRule:    coerceTopicString(topicMapGet(m, "hitRule", "hit_rule", "rule")),
				FatalLight: coerceTopicString(topicMapGet(m, "fatalLight", "fatal_light", "light")),
				SourceIdx:  coerceTopicInt(topicMapGet(m, "sourceIdx", "source_idx", "candidateIdx")),
				SourceURL:  coerceTopicString(topicMapGet(m, "sourceUrl", "source_url", "url")),
			})
		case string:
			if s := strings.TrimSpace(m); s != "" {
				out = append(out, TopicRejectedItem{Title: s, Reason: "不符合主编标准"})
			}
		}
	}
	return out
}

func (s *Server) parseTopicDecisionPayload(raw, finishReason string) (*topicDecisionLLMResp, error) {
	var strict topicDecisionLLMResp
	if err := s.unmarshalTopicJSON("decide", raw, finishReason, &strict); err == nil && strict.PrimaryPick != nil && strings.TrimSpace(strict.PrimaryPick.CoverTitle) != "" {
		return &strict, nil
	}
	// Lenient fallback: handle LLM type quirks (e.g. pageCount:"5~7", outline objects, commentSignals:"无", lights string) (#933).
	repaired, ok := extractAndRepairJSON(raw)
	if !ok {
		return nil, fmt.Errorf("invalid topic decision json")
	}
	var root map[string]any
	if err := json.Unmarshal([]byte(repaired), &root); err != nil || root == nil {
		return nil, fmt.Errorf("invalid topic decision json object: %w", err)
	}
	res := &topicDecisionLLMResp{}
	res.PrimaryPick = coerceTopicPickCard(topicMapGet(root, "primaryPick", "primary_pick", "primary", "mainPick", "main_pick"))
	switch alts := topicMapGet(root, "alternatives", "altPicks", "alt_picks", "backups").(type) {
	case []any:
		for _, item := range alts {
			if c := coerceTopicPickCard(item); c != nil {
				res.Alternatives = append(res.Alternatives, *c)
			}
		}
	case map[string]any:
		if c := coerceTopicPickCard(alts); c != nil {
			res.Alternatives = append(res.Alternatives, *c)
		}
	}
	if res.PrimaryPick == nil && len(res.Alternatives) > 0 {
		first := res.Alternatives[0]
		res.PrimaryPick = &first
		res.Alternatives = res.Alternatives[1:]
	}
	if res.PrimaryPick == nil {
		if picks, ok := topicMapGet(root, "picks", "topics", "recommendations").([]any); ok && len(picks) > 0 {
			for i, item := range picks {
				c := coerceTopicPickCard(item)
				if c == nil {
					continue
				}
				if i == 0 && res.PrimaryPick == nil {
					res.PrimaryPick = c
				} else {
					res.Alternatives = append(res.Alternatives, *c)
				}
			}
		}
	}
	res.Rejected = coerceTopicRejectedList(topicMapGet(root, "rejected", "rejectedItems", "rejected_items", "eliminated"))
	if res.PrimaryPick == nil || strings.TrimSpace(res.PrimaryPick.CoverTitle) == "" {
		return nil, fmt.Errorf("missing valid primaryPick in topic decision payload")
	}
	if s.Log != nil {
		s.Log.Info("topic_editor_json_lenient_recovered", "op", "decide", "alts", len(res.Alternatives), "rejected", len(res.Rejected))
	}
	return res, nil
}

func matchTopicCandidateFromPools(sourceIdx int, sourceURL, sourceTitle, secondaryHint string, primaryPool, fallbackPool []TopicCandidateInput) (TopicCandidateInput, bool) {
	// 1. Direct 1-based candidate index reference from prompt [#N] (#934).
	if sourceIdx >= 1 && sourceIdx <= len(primaryPool) {
		return primaryPool[sourceIdx-1], true
	}

	allPools := make([]TopicCandidateInput, 0, len(primaryPool)+len(fallbackPool))
	allPools = append(allPools, primaryPool...)
	allPools = append(allPools, fallbackPool...)
	if len(allPools) == 0 {
		return TopicCandidateInput{}, false
	}

	// 2. Normalized URL exact match.
	if wantURL := normalizeTopicDedupURL(sourceURL); wantURL != "" {
		for _, c := range allPools {
			if normalizeTopicDedupURL(c.SourceURL) == wantURL {
				return c, true
			}
		}
	}

	// 3. Title exact / substring / bigram similarity match.
	matchByTitle := func(query string, minSim float64) (TopicCandidateInput, bool) {
		q := strings.TrimSpace(query)
		if q == "" {
			return TopicCandidateInput{}, false
		}
		qNorm := normalizeTopicDedupTitle(q)
		qBg := extractTopicBigrams(q)
		var best TopicCandidateInput
		bestScore := 0.0
		for _, c := range allPools {
			ct := strings.TrimSpace(c.Title)
			if ct == "" {
				continue
			}
			cNorm := normalizeTopicDedupTitle(ct)
			if qNorm != "" && cNorm != "" {
				if qNorm == cNorm {
					return c, true
				}
				if len([]rune(qNorm)) >= 6 && (strings.Contains(cNorm, qNorm) || strings.Contains(qNorm, cNorm)) {
					if 0.92 > bestScore {
						bestScore = 0.92
						best = c
					}
					continue
				}
			}
			if len(qBg) > 0 {
				cBg := extractTopicBigrams(ct)
				sim := bigramContainment(qBg, cBg)
				if jac := bigramJaccard(qBg, cBg); jac > sim {
					sim = jac
				}
				if sim > bestScore {
					bestScore = sim
					best = c
				}
			}
		}
		if bestScore >= minSim {
			return best, true
		}
		return TopicCandidateInput{}, false
	}

	if hit, ok := matchByTitle(sourceTitle, 0.42); ok {
		return hit, true
	}
	if hit, ok := matchByTitle(secondaryHint, 0.55); ok {
		return hit, true
	}
	// 4. If exactly 1 candidate was pinned into filter mode (e.g. single-item windvane/radar handoff), bind it directly.
	if len(primaryPool) == 1 && len(fallbackPool) <= 1 {
		return primaryPool[0], true
	}
	return TopicCandidateInput{}, false
}

func hydrateTopicPickSource(pick *TopicPickCard, primaryPool, fallbackPool []TopicCandidateInput) {
	if pick == nil {
		return
	}
	c, ok := matchTopicCandidateFromPools(
		pick.SourceIdx,
		pick.SourceURL,
		pick.SourceTitle,
		strings.TrimSpace(pick.EvidenceSource+" "+pick.CoverTitle),
		primaryPool,
		fallbackPool,
	)
	if !ok {
		return
	}
	if t := strings.TrimSpace(c.Title); t != "" {
		pick.SourceTitle = t
	}
	if u := strings.TrimSpace(c.SourceURL); u != "" {
		pick.SourceURL = u
	}
	if st := strings.TrimSpace(c.SourceType); st != "" {
		pick.SourceType = st
	}
	if sid := strings.TrimSpace(c.ID); sid != "" {
		pick.SourceID = sid
	}
	if pl := strings.TrimSpace(c.Platform); pl != "" {
		pick.SourcePlatform = pl
	}
	if au := strings.TrimSpace(c.AuthorName); au != "" {
		pick.SourceAuthor = au
	}
	if sm := strings.TrimSpace(c.Summary); sm != "" {
		pick.SourceSummary = firstNRunes(sm, 320)
	}
	if ex := topicCandidateExcerpt(c, 1600); ex != "" {
		pick.SourceExcerpt = ex
	}
	if cv := strings.TrimSpace(c.CoverURL); cv != "" {
		pick.SourceCoverURL = cv
	}
	if c.Likes > 0 {
		pick.SourceLikes = c.Likes
	}
	if c.Views > 0 {
		pick.SourceViews = c.Views
	}
	if pa := strings.TrimSpace(c.PublishedAt); pa != "" {
		pick.SourcePublishedAt = pa
	}
}

func hydrateTopicRejectedSource(rej *TopicRejectedItem, primaryPool, fallbackPool []TopicCandidateInput) {
	if rej == nil {
		return
	}
	c, ok := matchTopicCandidateFromPools(
		rej.SourceIdx,
		rej.SourceURL,
		rej.Title,
		"",
		primaryPool,
		fallbackPool,
	)
	if !ok {
		return
	}
	if u := strings.TrimSpace(c.SourceURL); u != "" {
		rej.SourceURL = u
	}
	if st := strings.TrimSpace(c.SourceType); st != "" {
		rej.SourceType = st
	}
	if sid := strings.TrimSpace(c.ID); sid != "" {
		rej.SourceID = sid
	}
	if pl := strings.TrimSpace(c.Platform); pl != "" {
		rej.SourcePlatform = pl
	}
	if au := strings.TrimSpace(c.AuthorName); au != "" {
		rej.SourceAuthor = au
	}
	if sm := strings.TrimSpace(c.Summary); sm != "" {
		rej.SourceSummary = firstNRunes(sm, 260)
	}
	if ex := topicCandidateExcerpt(c, 1200); ex != "" {
		rej.SourceExcerpt = ex
	}
}

func (s *Server) buildTopicCatalogPromptSnippet(hintText string) string {
	p := s.Pack()
	if p == nil {
		return "【真实可用的 Handraw 画风与图型目录（严禁杜撰不存在的编号！）】\n- 可选画风：FA-002、FA-018、FA-036、FA-037、FA-038、FB-008、FD-002、FD-007\n- 可选图型：IG-003、IG-007、IG-008、IG-032、SC-005、SC-008、SC-014、SC-020、SB-002、SB-003、SB-006、SB-007"
	}

	usablePool := filterUsableChatStyles(p.Styles, hintText)
	if len(usablePool) == 0 {
		usablePool = p.Styles
	}
	byCode := make(map[string]resources.Style, len(usablePool))
	for _, st := range usablePool {
		if k := strings.ToUpper(strings.TrimSpace(st.Number)); k != "" {
			byCode[k] = st
		}
	}
	var styleEntries []string
	addedStyle := map[string]bool{}
	addStyle := func(st resources.Style) {
		k := strings.ToUpper(strings.TrimSpace(st.Number))
		if k == "" || addedStyle[k] || len(styleEntries) >= 24 {
			return
		}
		addedStyle[k] = true
		name := firstStr(st.NameZh, st.GenerationName, st.Number)
		styleEntries = append(styleEntries, fmt.Sprintf("%s(%s)", st.Number, firstNRunes(name, 18)))
	}
	for _, rc := range recommendCanvasStylesLocally(hintText, usablePool, 10) {
		if st, ok := byCode[strings.ToUpper(strings.TrimSpace(rc.ID))]; ok {
			addStyle(st)
		}
	}
	byGroup := map[string][]resources.Style{}
	var groupKeys []string
	for _, st := range usablePool {
		grp := canvasStyleGroupCode(st)
		if _, exists := byGroup[grp]; !exists {
			groupKeys = append(groupKeys, grp)
		}
		byGroup[grp] = append(byGroup[grp], st)
	}
	sort.Strings(groupKeys)
	for round := 0; len(styleEntries) < 24; round++ {
		progressed := false
		for _, grp := range groupKeys {
			if len(styleEntries) >= 24 {
				break
			}
			list := byGroup[grp]
			if round < len(list) {
				addStyle(list[round])
				progressed = true
			}
		}
		if !progressed {
			break
		}
	}

	layoutEntries := curateChatPlanLayouts(p, true, "")
	seenLayout := make(map[string]bool, len(layoutEntries))
	for _, le := range layoutEntries {
		if idx := strings.IndexByte(le, '('); idx > 0 {
			seenLayout[strings.ToUpper(strings.TrimSpace(le[:idx]))] = true
		}
	}
	for _, extraID := range []string{"SB-006", "SB-003", "SB-007", "SB-002", "SC-005"} {
		if seenLayout[extraID] {
			continue
		}
		if l, ok := p.Layout(extraID); ok {
			seenLayout[strings.ToUpper(l.ID)] = true
			layoutEntries = append(layoutEntries, fmt.Sprintf("%s(%s)", l.ID, l.Name))
		}
	}
	if len(layoutEntries) > 36 {
		layoutEntries = layoutEntries[:36]
	}

	var sb strings.Builder
	sb.WriteString("【真实可用的 Handraw 画风与图型目录（必须从以下真实编号中挑选，严禁杜撰 FA-001/FA-005/FA-008/FA-012/FA-014 等不存在的编号！）】")
	if len(styleEntries) > 0 {
		sb.WriteString("\n- 可选画风：" + strings.Join(styleEntries, "、"))
	}
	if len(layoutEntries) > 0 {
		sb.WriteString("\n- 可选图型：" + strings.Join(layoutEntries, "、"))
	}
	return sb.String()
}

func (s *Server) validateTopicVisualRecipe(rec *TopicVisualRecipe) {
	if rec == nil {
		return
	}
	p := s.Pack()

	rawStyle := strings.TrimSpace(rec.Style)
	if p != nil {
		if st, ok := p.Style(rawStyle); ok {
			rec.Style = st.Number
		} else {
			rec.Style = "FA-002"
		}
	} else if rawStyle == "" {
		rec.Style = "FA-002"
	}

	rawLayout := strings.ToUpper(strings.TrimSpace(rec.Layout))
	wantSB := strings.EqualFold(strings.TrimSpace(rec.LayoutKind), "SB") || strings.HasPrefix(rawLayout, "SB-")
	fallbackLayout := "SC-005"
	if wantSB {
		fallbackLayout = "SB-006"
	}
	if p != nil {
		if l, ok := p.Layout(rawLayout); ok {
			rec.Layout = l.ID
		} else {
			rec.Layout = fallbackLayout
		}
	} else if rawLayout == "" {
		rec.Layout = fallbackLayout
	}
	rec.LayoutKind = inferLayoutKind(rec.Layout)
}

func (s *Server) validateTopicPatterns(patterns []TopicPattern) {
	if len(patterns) == 0 {
		return
	}
	p := s.Pack()
	for i := range patterns {
		if strings.TrimSpace(patterns[i].ID) == "" {
			patterns[i].ID = fmt.Sprintf("pat_%d", i+1)
		}
		if patterns[i].Weight <= 0 {
			patterns[i].Weight = 1.0
		}
		if p != nil {
			rawLayout := strings.ToUpper(strings.TrimSpace(patterns[i].PreferredLayout))
			if rawLayout != "" {
				if l, ok := p.Layout(rawLayout); ok {
					patterns[i].PreferredLayout = l.ID
				} else if strings.HasPrefix(rawLayout, "SB-") {
					patterns[i].PreferredLayout = "SB-006"
				} else {
					patterns[i].PreferredLayout = "SC-005"
				}
			}
			if len(patterns[i].PreferredStyles) > 0 {
				var validStyles []string
				seen := map[string]bool{}
				for _, sid := range patterns[i].PreferredStyles {
					if st, ok := p.Style(strings.TrimSpace(sid)); ok {
						if !seen[st.Number] {
							seen[st.Number] = true
							validStyles = append(validStyles, st.Number)
						}
					}
				}
				if len(validStyles) == 0 {
					validStyles = []string{"FA-002"}
				}
				patterns[i].PreferredStyles = validStyles
			}
		}
	}
}

func stripSBCoverPrefixFromOutline(outline []string) []string {
	if len(outline) == 0 {
		return outline
	}
	first := strings.TrimSpace(outline[0])
	if !reSBCoverPrefix.MatchString(first) {
		return outline
	}
	cleaned := strings.TrimSpace(reSBCoverPrefix.ReplaceAllString(first, ""))
	if cleaned == "" {
		outline[0] = "P1：直接进入第 1 幕具体场景与人物可见动作"
	} else {
		outline[0] = "P1：" + cleaned
	}
	return outline
}

// maybeWritebackCoverPK automatically persists the first finished image of a Cover PK run
// back onto TopicSessionDoc.PKEntries so switching tabs during Cover PK never loses the cover (#921).
func (s *Server) maybeWritebackCoverPK(runID string) {
	if s == nil || s.DB == nil {
		return
	}
	runID = strings.TrimSpace(runID)
	if runID == "" {
		return
	}
	run, err := s.DB.GetRun(runID)
	if err != nil || len(run.Meta) == 0 {
		return
	}
	if !strings.Contains(string(run.Meta), "isCoverPK") {
		return
	}
	var metaMap map[string]any
	if json.Unmarshal(run.Meta, &metaMap) != nil {
		return
	}
	tm, ok := metaMap["topicMeta"].(map[string]any)
	if !ok || tm == nil {
		return
	}
	isPK, _ := tm["isCoverPK"].(bool)
	if !isPK {
		return
	}
	editorID := strings.TrimSpace(asString(tm["editorId"]))
	sessionID := strings.TrimSpace(asString(tm["sessionId"]))
	pickID := strings.TrimSpace(asString(tm["pickId"]))
	if sessionID == "" || pickID == "" {
		return
	}

	var doneImg *store.Image
	for i := range run.Images {
		if run.Images[i].Status == "done" && strings.TrimSpace(run.Images[i].Path) != "" {
			cp := run.Images[i]
			doneImg = &cp
			break
		}
	}
	if doneImg == nil {
		return
	}

	var rec struct {
		StyleIds []string `json:"styleIds"`
		LayoutID string   `json:"layoutId"`
		Ratio    string   `json:"ratio"`
	}
	_ = json.Unmarshal(run.Recipe, &rec)
	styleCode := ""
	if len(rec.StyleIds) > 0 {
		styleCode = strings.TrimSpace(rec.StyleIds[0])
	}

	s.topicEditorMu.Lock()
	sess, lErr := s.loadTopicSession(sessionID)
	if lErr != nil || (editorID != "" && sess.EditorID != editorID) {
		s.topicEditorMu.Unlock()
		return
	}

	entry := TopicPKEntry{
		PickID:    pickID,
		RunID:     run.ID,
		ImagePath: strings.TrimSpace(doneImg.Path),
		ThumbPath: firstStr(strings.TrimSpace(doneImg.Thumb), strings.TrimSpace(doneImg.Path)),
		Style:     styleCode,
		Layout:    strings.TrimSpace(rec.LayoutID),
		Ratio:     strings.TrimSpace(rec.Ratio),
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
	}

	matchedIdx := -1
	for i := range sess.PKEntries {
		if (sess.PKEntries[i].RunID != "" && sess.PKEntries[i].RunID == entry.RunID) || sess.PKEntries[i].PickID == entry.PickID {
			matchedIdx = i
			break
		}
	}
	if matchedIdx >= 0 {
		existing := sess.PKEntries[matchedIdx]
		if existing.RunID == entry.RunID && existing.ImagePath == entry.ImagePath && existing.ThumbPath == entry.ThumbPath {
			s.topicEditorMu.Unlock()
			return
		}
		if entry.Style == "" {
			entry.Style = existing.Style
		}
		if entry.Layout == "" {
			entry.Layout = existing.Layout
		}
		if entry.Ratio == "" {
			entry.Ratio = existing.Ratio
		}
		if existing.CreatedAt != "" {
			entry.CreatedAt = existing.CreatedAt
		}
		sess.PKEntries[matchedIdx] = entry
	} else {
		sess.PKEntries = append(sess.PKEntries, entry)
	}
	saveErr := s.saveTopicSession(sess)
	sessEditorID := sess.EditorID
	sessID := sess.ID
	s.topicEditorMu.Unlock()

	if saveErr == nil {
		s.Emit("topic_session", map[string]any{
			"action":    "pk_updated",
			"editorId":  sessEditorID,
			"sessionId": sessID,
			"pickId":    pickID,
			"runId":     run.ID,
		})
	}
}

func (s *Server) bumpTopicEditorFeedback(editorID string) {
	editorID = strings.TrimSpace(editorID)
	if editorID == "" {
		return
	}
	s.topicEditorMu.Lock()
	defer s.topicEditorMu.Unlock()
	ed, err := s.loadTopicEditor(editorID)
	if err != nil {
		return
	}
	ed.FeedbackSinceCompile++
	if err := s.saveTopicEditor(ed); err != nil && s.Log != nil {
		s.Log.Warn("bump_topic_editor_feedback_save_failed", "editorId", editorID, "err", err)
	}
}

// ==================== HTTP Handlers ====================

func (s *Server) topicEditorsList(_ http.ResponseWriter, _ *http.Request) (any, error) {
	docs, err := s.DB.ListDocs(topicEditorDocKind, false)
	if err != nil {
		return nil, err
	}
	sampleDocs, _ := s.DB.ListDocs(topicSampleDocKind, false)
	posCounts := map[string]int{}
	negCounts := map[string]int{}
	for _, sd := range sampleDocs {
		var sm TopicSampleDoc
		if json.Unmarshal(sd.Data, &sm) == nil && sm.EditorID != "" {
			if sm.IsPositive {
				posCounts[sm.EditorID]++
			} else {
				negCounts[sm.EditorID]++
			}
		}
	}
	editors := make([]TopicEditorDoc, 0, len(docs))
	for _, d := range docs {
		var ed TopicEditorDoc
		if json.Unmarshal(d.Data, &ed) != nil {
			continue
		}
		if ed.ID == "" {
			ed.ID = d.ID
		}
		ed.PositiveCount = posCounts[ed.ID]
		ed.NegativeCount = negCounts[ed.ID]
		editors = append(editors, ed)
	}
	sort.Slice(editors, func(i, j int) bool { return editors[i].UpdatedAt > editors[j].UpdatedAt })
	return map[string]any{
		"ok":        true,
		"editors":   editors,
		"templates": builtinTopicEditorTemplates(),
	}, nil
}

func (s *Server) topicEditorsCreate(_ http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		TemplateID   string         `json:"templateId"`
		Name         string         `json:"name"`
		Platform     string         `json:"platform"`
		Niche        string         `json:"niche"`
		Audience     string         `json:"audience"`
		Goal         string         `json:"goal"`
		TasteProfile string         `json:"tasteProfile"`
		Patterns     []TopicPattern `json:"patterns"`
		AntiPatterns []string       `json:"antiPatterns"`
		CustomRules  []string       `json:"customRules"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	ed := &TopicEditorDoc{
		ID:       jobs.NewID("te"),
		Name:     strings.TrimSpace(body.Name),
		Platform: normalizeTopicPlatform(body.Platform),
		Niche:    strings.TrimSpace(body.Niche),
		Audience: strings.TrimSpace(body.Audience),
		Goal:     firstStr(strings.TrimSpace(body.Goal), "followers"),
		Version:  1,
	}
	if tplID := strings.TrimSpace(body.TemplateID); tplID != "" {
		if tplID == "tpl_xhs_handdraw_guide" {
			tplID = "tpl_xhs_pitfall"
		}
		foundTpl := false
		for _, tpl := range builtinTopicEditorTemplates() {
			if tpl.ID == tplID {
				foundTpl = true
				ed.BuiltinTemplateID = tpl.ID
				if ed.Name == "" {
					ed.Name = tpl.Name
				}
				if strings.TrimSpace(body.Platform) == "" {
					ed.Platform = tpl.Platform
				}
				if ed.Niche == "" {
					ed.Niche = tpl.Niche
				}
				if ed.Audience == "" {
					ed.Audience = tpl.Audience
				}
				if strings.TrimSpace(body.Goal) == "" {
					ed.Goal = tpl.Goal
				}
				ed.TasteProfile = firstStr(strings.TrimSpace(body.TasteProfile), tpl.TasteProfile)
				ed.Patterns = append([]TopicPattern{}, tpl.Patterns...)
				ed.AntiPatterns = append([]string{}, tpl.AntiPatterns...)
				break
			}
		}
		if !foundTpl {
			return nil, bad("未知的主编模板 ID")
		}
	}
	if ed.Name == "" {
		return nil, bad("请填写主编名称（例如：小红书 AI 效率干货主编）")
	}
	if len(body.Patterns) > 0 {
		ed.Patterns = body.Patterns
	}
	if len(body.AntiPatterns) > 0 {
		ed.AntiPatterns = body.AntiPatterns
	}
	if len(body.CustomRules) > 0 {
		ed.CustomRules = body.CustomRules
	}
	if strings.TrimSpace(body.TasteProfile) != "" {
		ed.TasteProfile = strings.TrimSpace(body.TasteProfile)
	}
	if ed.TasteProfile == "" {
		ed.TasteProfile = fmt.Sprintf("聚焦「%s」赛道，坚持可画、3 秒看懂、值得收藏的选题标准。", firstStr(ed.Niche, ed.Name))
	}
	if len(ed.AntiPatterns) == 0 {
		ed.AntiPatterns = []string{
			"纯抽象说教或正确废话，画不出具体画面",
			"平淡如工作汇报、无痛点无反差的标题",
		}
	}
	ed.CompiledMD = renderTopicEditorSkillMD(ed)
	if err := s.saveTopicEditor(ed); err != nil {
		return nil, err
	}
	s.syncTopicEditorSkillFile(ed)
	return map[string]any{"ok": true, "editor": ed}, nil
}

func (s *Server) topicEditorsGet(_ http.ResponseWriter, r *http.Request) (any, error) {
	ed, err := s.loadTopicEditor(r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	samples := s.listTopicSamplesForEditor(ed.ID)
	pos, neg := 0, 0
	for _, sm := range samples {
		if sm.IsPositive {
			pos++
		} else {
			neg++
		}
	}
	ed.PositiveCount = pos
	ed.NegativeCount = neg
	sessions := s.listTopicSessionsForEditor(ed.ID, 12)
	outcomes := s.collectRecentWorkOutcomes(ed.ID, 12)
	return map[string]any{
		"ok":       true,
		"editor":   ed,
		"samples":  samples,
		"sessions": sessions,
		"outcomes": outcomes,
	}, nil
}

func (s *Server) topicEditorsPatch(_ http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Name            *string         `json:"name"`
		Platform        *string         `json:"platform"`
		Niche           *string         `json:"niche"`
		Audience        *string         `json:"audience"`
		Goal            *string         `json:"goal"`
		TasteProfile    *string         `json:"tasteProfile"`
		Patterns        *[]TopicPattern `json:"patterns"`
		AntiPatterns    *[]string       `json:"antiPatterns"`
		CustomRules     *[]string       `json:"customRules"`
		BenchmarkInputs *[]string       `json:"benchmarkInputs"`
		CompiledMD      *string         `json:"compiledMd"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	s.topicEditorMu.Lock()
	ed, err := s.loadTopicEditor(r.PathValue("id"))
	if err != nil {
		s.topicEditorMu.Unlock()
		return nil, err
	}
	if body.Name != nil && strings.TrimSpace(*body.Name) != "" {
		ed.Name = strings.TrimSpace(*body.Name)
	}
	if body.Platform != nil {
		ed.Platform = normalizeTopicPlatform(*body.Platform)
	}
	if body.Niche != nil {
		ed.Niche = strings.TrimSpace(*body.Niche)
	}
	if body.Audience != nil {
		ed.Audience = strings.TrimSpace(*body.Audience)
	}
	if body.Goal != nil {
		ed.Goal = strings.TrimSpace(*body.Goal)
	}
	if body.TasteProfile != nil {
		ed.TasteProfile = strings.TrimSpace(*body.TasteProfile)
	}
	if body.Patterns != nil {
		ed.Patterns = *body.Patterns
	}
	if body.AntiPatterns != nil {
		ed.AntiPatterns = *body.AntiPatterns
	}
	if body.CustomRules != nil {
		ed.CustomRules = *body.CustomRules
	}
	if body.BenchmarkInputs != nil {
		ed.BenchmarkInputs = dedupeNonEmptyStrings(*body.BenchmarkInputs)
		if len(ed.BenchmarkInputs) > 8 {
			ed.BenchmarkInputs = ed.BenchmarkInputs[:8]
		}
	}
	if body.CompiledMD != nil && strings.TrimSpace(*body.CompiledMD) != "" {
		ed.CompiledMD = strings.TrimSpace(*body.CompiledMD)
	} else {
		ed.CompiledMD = renderTopicEditorSkillMD(ed)
	}
	if err := s.saveTopicEditor(ed); err != nil {
		s.topicEditorMu.Unlock()
		return nil, err
	}
	s.topicEditorMu.Unlock()
	s.syncTopicEditorSkillFile(ed)
	return map[string]any{"ok": true, "editor": ed}, nil
}

func (s *Server) topicEditorsDelete(_ http.ResponseWriter, r *http.Request) (any, error) {
	s.topicEditorMu.Lock()
	ed, err := s.loadTopicEditor(r.PathValue("id"))
	if err != nil {
		s.topicEditorMu.Unlock()
		return nil, err
	}
	for _, sm := range s.listTopicSamplesForEditor(ed.ID) {
		_ = s.DB.DeleteDocHard(topicSampleDocKind, sm.ID)
	}
	for _, ss := range s.listTopicSessionsForEditor(ed.ID, 0) {
		_ = s.DB.DeleteDocHard(topicSessionDocKind, ss.ID)
	}
	if err := s.DB.DeleteDocHard(topicEditorDocKind, ed.ID); err != nil {
		s.topicEditorMu.Unlock()
		return nil, err
	}
	s.topicEditorMu.Unlock()
	if r.URL.Query().Get("removeSkill") == "1" && ed.SkillID != "" {
		_ = s.skillsManager().Remove(ed.SkillID)
		s.Emit("skills", map[string]any{"action": "topic_editor_removed", "id": ed.SkillID})
	}
	return okv, nil
}

func (s *Server) topicEditorSamplesList(_ http.ResponseWriter, r *http.Request) (any, error) {
	ed, err := s.loadTopicEditor(r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "samples": s.listTopicSamplesForEditor(ed.ID)}, nil
}

func (s *Server) topicEditorSamplesAdd(_ http.ResponseWriter, r *http.Request) (any, error) {
	ed, err := s.loadTopicEditor(r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	var body struct {
		IsPositive  bool     `json:"isPositive"`
		SourceType  string   `json:"sourceType"`
		SourceID    string   `json:"sourceId"`
		ViralItemID string   `json:"viralItemId"`
		RadarPostID string   `json:"radarPostId"`
		WorkRunID   string   `json:"workRunId"`
		Platform    string   `json:"platform"`
		Title       string   `json:"title"`
		Content     string   `json:"content"`
		SourceURL   string   `json:"sourceUrl"`
		CoverPath   string   `json:"coverPath"`
		CoverURL    string   `json:"coverUrl"`
		ReasonTags  []string `json:"reasonTags"`
		UserNote    string   `json:"userNote"`
		ModelRef    string   `json:"modelRef"`
		SkipAI      bool     `json:"skipAi"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}

	sm := &TopicSampleDoc{
		ID:         jobs.NewID("ts"),
		EditorID:   ed.ID,
		IsPositive: body.IsPositive,
		SourceType: firstStr(strings.TrimSpace(body.SourceType), "manual"),
		SourceID:   strings.TrimSpace(body.SourceID),
		Platform:   strings.TrimSpace(body.Platform),
		Title:      strings.TrimSpace(body.Title),
		Content:    strings.TrimSpace(body.Content),
		SourceURL:  strings.TrimSpace(body.SourceURL),
		CoverPath:  strings.TrimSpace(body.CoverPath),
		CoverURL:   strings.TrimSpace(body.CoverURL),
		ReasonTags: body.ReasonTags,
		UserNote:   strings.TrimSpace(body.UserNote),
	}

	var commentsText []string
	var preGene *TopicGeneCard

	// Resolve source shortcuts (vault / radar / work)
	if vid := strings.TrimSpace(body.ViralItemID); vid != "" {
		if doc, gErr := s.DB.GetDoc(viralDocKind, vid); gErr == nil {
			if it, ok := decodeViralItem(doc); ok {
				sm.SourceType = "vault"
				sm.SourceID = it.ID
				sm.Platform = firstStr(sm.Platform, it.Platform)
				sm.Title = firstStr(sm.Title, it.Title)
				sm.Content = firstStr(sm.Content, firstStr(it.RawText, it.Summary))
				sm.SourceURL = firstStr(sm.SourceURL, it.SourceURL)
				sm.CoverPath = firstStr(sm.CoverPath, it.CoverPath)
				sm.CoverURL = firstStr(sm.CoverURL, it.CoverURL)
				for i, cm := range it.TopComments {
					if i >= 10 {
						break
					}
					if c := strings.TrimSpace(cm.Content); c != "" {
						commentsText = append(commentsText, firstNRunes(c, 120))
					}
				}
				if it.Analysis != nil && (it.Analysis.HookFormula != "" || it.Analysis.WhyItWorked != "") {
					preGene = &TopicGeneCard{
						HookPattern:       it.Analysis.HookFormula,
						HumanTrigger:      firstNRunes(it.Analysis.WhyItWorked, 120),
						StructureSkeleton: strings.Join(it.Analysis.Structure, " → "),
						VisualFit:         firstNRunes(it.Analysis.VisualStyleNotes, 120),
						WhyVerdict:        firstNRunes(it.Analysis.WhyItWorked, 140),
					}
				}
			}
		}
	} else if pid := strings.TrimSpace(body.RadarPostID); pid != "" && s.viralRadar() != nil {
		if post, gErr := s.viralRadar().GetPost(pid); gErr == nil && post != nil {
			sm.SourceType = "radar"
			sm.SourceID = post.ID
			sm.Platform = firstStr(sm.Platform, post.Platform)
			sm.Title = firstStr(sm.Title, post.Title)
			sm.Content = firstStr(sm.Content, firstStr(post.FullText, post.Summary))
			sm.SourceURL = firstStr(sm.SourceURL, post.SourceURL)
			sm.CoverURL = firstStr(sm.CoverURL, post.CoverURL)
			for i, cm := range post.TopComments {
				if i >= 10 {
					break
				}
				if c := strings.TrimSpace(cm.Content); c != "" {
					commentsText = append(commentsText, firstNRunes(c, 120))
				}
			}
		}
	} else if wid := strings.TrimSpace(body.WorkRunID); wid != "" {
		if run, gErr := s.DB.GetRun(wid); gErr == nil {
			sm.SourceType = "work"
			sm.SourceID = run.ID
			sm.Title = firstStr(sm.Title, run.Title, firstNRunes(run.OriginalRequest, 48))
			sm.Content = firstStr(sm.Content, firstStr(run.OriginalRequest, run.PromptZh))
			for _, im := range run.Images {
				if im.Status == "done" && im.Path != "" {
					sm.CoverPath = firstStr(sm.CoverPath, im.Path)
					break
				}
			}
		}
	}

	if sm.Title == "" && sm.Content == "" {
		return nil, bad("请提供样本标题、文案或关联爆款条目")
	}
	if sm.Title == "" {
		sm.Title = firstNRunes(sm.Content, 36)
	}

	// Stage A (Map): extract viral gene card
	if preGene != nil {
		sm.Gene = *preGene
	} else if !body.SkipAI {
		if extracted, eErr := s.extractTopicSampleGene(r.Context(), ed, sm, commentsText, body.ModelRef); eErr == nil {
			sm.Gene = extracted
		}
	}
	if sm.Gene.HookPattern == "" {
		sm.Gene.HookPattern = firstNRunes(sm.Title, 40)
	}
	if sm.Gene.WhyVerdict == "" {
		if sm.IsPositive {
			sm.Gene.WhyVerdict = firstStr(strings.Join(sm.ReasonTags, "、"), sm.UserNote, "用户精选正例爆款")
		} else {
			sm.Gene.WhyVerdict = firstStr(strings.Join(sm.ReasonTags, "、"), sm.UserNote, "用户标记反例避雷")
		}
	}
	sm.Gene.TopicBigrams = extractTopicBigrams(sm.Title + " " + sm.Gene.HookPattern + " " + strings.Join(sm.Gene.NicheTags, " "))

	// Niche drift detection for positive samples (prevent "split personality" skill)
	if sm.IsPositive {
		existing := s.listTopicSamplesForEditor(ed.ID)
		var posExisting []TopicSampleDoc
		for _, ex := range existing {
			if ex.IsPositive {
				posExisting = append(posExisting, ex)
			}
		}
		if len(posExisting) >= 3 {
			edBigrams := extractTopicBigrams(ed.Name + " " + ed.Niche + " " + ed.Audience + " " + ed.TasteProfile)
			maxSim := bigramJaccard(sm.Gene.TopicBigrams, edBigrams)
			for _, ex := range posExisting {
				bg := ex.Gene.TopicBigrams
				if len(bg) == 0 {
					bg = extractTopicBigrams(ex.Title)
				}
				if sim := bigramJaccard(sm.Gene.TopicBigrams, bg); sim > maxSim {
					maxSim = sim
				}
			}
			if maxSim < 0.03 && len(sm.Gene.TopicBigrams) >= 6 {
				sm.DriftWarning = "该样本与当前主编已有正例及赛道定位重合度很低，若属于不同栏目建议新建独立主编，避免把风格训杂。"
			}
		}
	}

	s.topicEditorMu.Lock()
	latestEd, lErr := s.loadTopicEditor(ed.ID)
	if lErr != nil {
		s.topicEditorMu.Unlock()
		return nil, lErr
	}
	if err := s.saveTopicSample(sm); err != nil {
		s.topicEditorMu.Unlock()
		return nil, err
	}
	s.recountTopicEditorSamples(latestEd)
	latestEd.FeedbackSinceCompile++
	if err := s.saveTopicEditor(latestEd); err != nil {
		s.topicEditorMu.Unlock()
		return nil, err
	}
	s.topicEditorMu.Unlock()

	return map[string]any{
		"ok":           true,
		"sample":       sm,
		"editor":       latestEd,
		"driftWarning": sm.DriftWarning,
	}, nil
}

func (s *Server) recountTopicEditorSamples(ed *TopicEditorDoc) {
	if ed == nil {
		return
	}
	pos, neg := 0, 0
	for _, sm := range s.listTopicSamplesForEditor(ed.ID) {
		if sm.IsPositive {
			pos++
		} else {
			neg++
		}
	}
	ed.PositiveCount = pos
	ed.NegativeCount = neg
}

func (s *Server) extractTopicSampleGene(ctx context.Context, ed *TopicEditorDoc, sm *TopicSampleDoc, comments []string, modelRef string) (TopicGeneCard, error) {
	polarity := "正例（用户认可的爆款/想做的方向）"
	if !sm.IsPositive {
		polarity = "反例（用户认为很水/划走不想看/实测发凉的反面教材）"
	}
	var promptBuf strings.Builder
	promptBuf.WriteString("你是资深的爆款内容基因分析师，专门把手绘风图文/短视频样本解构为可蒸馏的结构化基因卡。\n")
	promptBuf.WriteString("严格只输出一个 JSON 对象，不要 Markdown 代码块：\n")
	promptBuf.WriteString(`{"hookPattern":"封面/标题钩子句式模板（25字内）","humanTrigger":"底层人性触发点（如省事/避坑/反差爽感/焦虑化解）","structureSkeleton":"内容结构骨架（如前后对比/3步清单/情绪反转）","visualFit":"适合手绘风视觉化呈现的方式（构图/对比/流程图/条漫）","recommendedLayout":"推荐 Handraw 图型编号（如 IG-003/IG-007/SC-014/SB-006）","recommendedPages":6,"commentDemands":["如提供评论，按提问/抱怨/求推荐提炼1-3条"],"nicheTags":["2-4个核心领域标签"],"whyVerdict":"一句话总结为何它是好样本或为何应一票否决（40字内）"}`)
	promptBuf.WriteString("\n\n【主编赛道】" + firstStr(ed.Niche, ed.Name))
	promptBuf.WriteString("\n【样本极性】" + polarity)
	promptBuf.WriteString("\n【标题】" + sm.Title)
	if len(sm.ReasonTags) > 0 {
		promptBuf.WriteString("\n【用户直觉理由标签】" + strings.Join(sm.ReasonTags, "、"))
	}
	if sm.UserNote != "" {
		promptBuf.WriteString("\n【用户补充说明】" + sm.UserNote)
	}
	if sm.Content != "" {
		promptBuf.WriteString("\n【正文/摘要】" + firstNRunes(sm.Content, 1600))
	}
	if len(comments) > 0 {
		promptBuf.WriteString("\n【热门评论】\n- " + strings.Join(comments, "\n- "))
	}

	var imageURLs, imagePaths []string
	capability := "text"
	if sm.CoverPath != "" {
		if raw, err := os.ReadFile(sm.CoverPath); err == nil && len(raw) > 0 && len(raw) <= 4<<20 {
			mime := http.DetectContentType(raw)
			if strings.HasPrefix(mime, "image/") {
				imageURLs = []string{"data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(raw)}
				imagePaths = []string{sm.CoverPath}
				capability = "vision"
			}
		}
	}

	llmCtx, cancel := context.WithTimeout(ctx, topicStandardLLMTimeout)
	defer cancel()
	rawOut, _, err := s.runRemixLLMWithSkills(llmCtx, capability, modelRef, "", promptBuf.String(), imageURLs, imagePaths, 900, "topic_gene_extract", nil)
	if err != nil && capability == "vision" {
		rawOut, _, err = s.runRemixLLMWithSkills(llmCtx, "text", modelRef, "", promptBuf.String(), nil, nil, 900, "topic_gene_extract", nil)
	}
	if err != nil {
		return TopicGeneCard{}, err
	}
	var gene TopicGeneCard
	if err := s.unmarshalTopicJSON("gene_extract", rawOut, "", &gene); err != nil {
		return TopicGeneCard{}, err
	}
	return gene, nil
}

func (s *Server) topicEditorSamplesPatch(_ http.ResponseWriter, r *http.Request) (any, error) {
	edID := strings.TrimSpace(r.PathValue("id"))
	sid := strings.TrimSpace(r.PathValue("sid"))
	ed, err := s.loadTopicEditor(edID)
	if err != nil {
		return nil, err
	}
	doc, err := s.DB.GetDoc(topicSampleDocKind, sid)
	if err != nil {
		return nil, notFound("未找到该训练样例")
	}
	var sm TopicSampleDoc
	if err := json.Unmarshal(doc.Data, &sm); err != nil || sm.EditorID != ed.ID {
		return nil, notFound("未找到该训练样例")
	}
	if sm.ID == "" {
		sm.ID = doc.ID
	}

	var body struct {
		IsPositive    *bool     `json:"isPositive"`
		Title         *string   `json:"title"`
		Content       *string   `json:"content"`
		ReasonTags    *[]string `json:"reasonTags"`
		UserNote      *string   `json:"userNote"`
		ReExtractGene bool      `json:"reExtractGene"`
		ModelRef      string    `json:"modelRef"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	if body.IsPositive != nil {
		sm.IsPositive = *body.IsPositive
	}
	if body.Title != nil {
		t := strings.TrimSpace(*body.Title)
		if t != "" {
			sm.Title = t
		}
	}
	if body.Content != nil {
		sm.Content = strings.TrimSpace(*body.Content)
	}
	if body.ReasonTags != nil {
		sm.ReasonTags = dedupeNonEmptyStrings(*body.ReasonTags)
	}
	if body.UserNote != nil {
		sm.UserNote = strings.TrimSpace(*body.UserNote)
	}
	if sm.Title == "" && sm.Content == "" {
		return nil, bad("样例标题和正文不能同时为空")
	}
	if sm.Title == "" {
		sm.Title = firstNRunes(sm.Content, 36)
	}
	if body.ReExtractGene {
		if extracted, eErr := s.extractTopicSampleGene(r.Context(), ed, &sm, nil, body.ModelRef); eErr == nil {
			sm.Gene = extracted
		}
	}
	if sm.Gene.HookPattern == "" {
		sm.Gene.HookPattern = firstNRunes(sm.Title, 40)
	}
	sm.Gene.TopicBigrams = extractTopicBigrams(sm.Title + " " + sm.Gene.HookPattern + " " + strings.Join(sm.Gene.NicheTags, " "))
	if !sm.IsPositive {
		sm.DriftWarning = ""
	}

	s.topicEditorMu.Lock()
	latestEd, lErr := s.loadTopicEditor(ed.ID)
	if lErr != nil {
		s.topicEditorMu.Unlock()
		return nil, lErr
	}
	if err := s.saveTopicSample(&sm); err != nil {
		s.topicEditorMu.Unlock()
		return nil, err
	}
	s.recountTopicEditorSamples(latestEd)
	latestEd.FeedbackSinceCompile++
	if err := s.saveTopicEditor(latestEd); err != nil {
		s.topicEditorMu.Unlock()
		return nil, err
	}
	s.topicEditorMu.Unlock()
	return map[string]any{
		"ok":     true,
		"sample": sm,
		"editor": latestEd,
	}, nil
}

func (s *Server) topicEditorSamplesDelete(_ http.ResponseWriter, r *http.Request) (any, error) {
	edID := strings.TrimSpace(r.PathValue("id"))
	sid := strings.TrimSpace(r.PathValue("sid"))
	s.topicEditorMu.Lock()
	ed, err := s.loadTopicEditor(edID)
	if err != nil {
		s.topicEditorMu.Unlock()
		return nil, err
	}
	if err := s.DB.DeleteDocHard(topicSampleDocKind, sid); err != nil {
		s.topicEditorMu.Unlock()
		return nil, err
	}
	s.recountTopicEditorSamples(ed)
	if err := s.saveTopicEditor(ed); err != nil {
		s.topicEditorMu.Unlock()
		return nil, err
	}
	s.topicEditorMu.Unlock()
	return map[string]any{"ok": true, "editor": ed}, nil
}

func (s *Server) topicEditorCompile(_ http.ResponseWriter, r *http.Request) (any, error) {
	ed, err := s.loadTopicEditor(r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	var body struct {
		ModelRef string `json:"modelRef"`
	}
	_ = decode(r, &body)

	changelog, err := s.compileTopicEditor(r.Context(), ed, body.ModelRef)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"ok":        true,
		"editor":    ed,
		"changelog": changelog,
	}, nil
}

func (s *Server) compileTopicEditor(ctx context.Context, ed *TopicEditorDoc, modelRef string) (string, error) {
	samples := s.listTopicSamplesForEditor(ed.ID)
	var posSamples, negSamples []TopicSampleDoc
	for _, sm := range samples {
		if sm.IsPositive {
			posSamples = append(posSamples, sm)
		} else {
			negSamples = append(negSamples, sm)
		}
	}
	outcomes := s.collectRecentWorkOutcomes(ed.ID, 15)
	if len(posSamples) == 0 && len(negSamples) == 0 && len(outcomes) == 0 && len(ed.RejectedTopics) == 0 {
		// Re-render current rules cleanly if user just wants to refresh SKILL.md without samples.
		s.topicEditorMu.Lock()
		latestEd, lErr := s.loadTopicEditor(ed.ID)
		if lErr == nil {
			latestEd.CompiledMD = renderTopicEditorSkillMD(latestEd)
			if err := s.saveTopicEditor(latestEd); err != nil {
				s.topicEditorMu.Unlock()
				return "", err
			}
			*ed = *latestEd
		} else {
			ed.CompiledMD = renderTopicEditorSkillMD(ed)
			if err := s.saveTopicEditor(ed); err != nil {
				s.topicEditorMu.Unlock()
				return "", err
			}
		}
		s.topicEditorMu.Unlock()
		s.syncTopicEditorSkillFile(ed)
		return "已按当前规则重新同步 SKILL.md", nil
	}

	catalogSnippet := s.buildTopicCatalogPromptSnippet(ed.Niche + " " + ed.TasteProfile)
	sys := `你是「手绘风」首席爆款方法论蒸馏架构师。请把用户投喂的正例爆款基因、反例避雷基因、拒绝记录与实战作品战绩，对比蒸馏为一份锋利、具体、绝不说正确废话的专属「选题主编规则配方」。
硬性要求：
1. 严禁输出“标题吸引人、内容有干货、排版好看”这类正确废话，每一条母版必须包含可套用的句式/结构公式，并映射到下方目录中真实存在的 Handraw 图型与画风编号（SC-* 社媒卡 / IG-* 信息图 / SB-* 漫画分镜）。
2. 正反例对比提炼出的「一票否决红线」必须锋利具体，能直接用于毙掉低质选题。
3. 必须尊重用户自定义死命令（CustomRules），绝不能覆盖或删除。
4. 严格只输出一个 JSON 对象，不要 Markdown 代码块：
{
  "tasteProfile": "80~140字犀利品味画像（写清核心受众痛点、审美取向与内容边界）",
  "patterns": [
    {
      "id": "pat_1",
      "name": "母版短名（6~10字）",
      "formula": "可复用的具体切入公式（25~60字）",
      "bestFor": "适用目的（如高收藏涨精准粉 / 拉流量引评论）",
      "preferredLayout": "推荐图型编号（如 IG-003 / IG-007 / SC-014 / SB-006）",
      "preferredStyles": ["FA-002"],
      "pageRange": "5~7 页",
      "weight": 1.2,
      "exampleTitle": "1条标杆标题示例"
    }
  ],
  "antiPatterns": ["具体一票否决红线1", "红线2", "红线3"],
  "anchorSamples": [
    {"isPositive": true, "title": "代表正例标题", "takeaway": "为何它是满分标尺（30字内）"},
    {"isPositive": false, "title": "代表反例标题", "takeaway": "为何必须一票否决（30字内）"}
  ],
  "changelog": "本次相对上一版新增/调整了哪几条核心规律（2~3 句简洁说明）"
}

` + catalogSnippet

	var user strings.Builder
	user.WriteString(fmt.Sprintf("【主编名称】%s（当前版本 v%d · 目标平台 %s）\n", ed.Name, ed.Version, ed.Platform))
	user.WriteString("【赛道与定位】" + firstStr(ed.Niche, "未指定") + "\n")
	if ed.Audience != "" {
		user.WriteString("【目标受众】" + ed.Audience + "\n")
	}
	if ed.TasteProfile != "" {
		user.WriteString("【上一版品味画像】" + ed.TasteProfile + "\n")
	}
	if len(ed.CustomRules) > 0 {
		user.WriteString("【用户不可违背死命令】\n- " + strings.Join(ed.CustomRules, "\n- ") + "\n")
	}

	if len(posSamples) > 0 {
		user.WriteString(fmt.Sprintf("\n【正例爆款样本（共 %d 篇）】\n", len(posSamples)))
		for i, sm := range posSamples {
			if i >= 18 {
				break
			}
			user.WriteString(fmt.Sprintf("%d) 《%s》 | 标签：%s | 钩子：%s | 触发：%s | 骨架：%s | 视觉：%s | 判断：%s\n",
				i+1, firstNRunes(sm.Title, 40), strings.Join(sm.ReasonTags, "/"),
				sm.Gene.HookPattern, sm.Gene.HumanTrigger, sm.Gene.StructureSkeleton, sm.Gene.VisualFit, sm.Gene.WhyVerdict))
		}
	}
	if len(negSamples) > 0 {
		user.WriteString(fmt.Sprintf("\n【反例避雷样本（共 %d 篇，用来提炼红线）】\n", len(negSamples)))
		for i, sm := range negSamples {
			if i >= 12 {
				break
			}
			user.WriteString(fmt.Sprintf("%d) 《%s》 | 厌恶标签：%s | 问题：%s\n",
				i+1, firstNRunes(sm.Title, 40), strings.Join(sm.ReasonTags, "/"), firstStr(sm.Gene.WhyVerdict, sm.UserNote)))
		}
	}
	if len(ed.RejectedTopics) > 0 {
		user.WriteString("\n【近期用户直接点「没感觉」拒绝的选题】\n")
		for i, rj := range ed.RejectedTopics {
			if i >= 12 {
				break
			}
			user.WriteString(fmt.Sprintf("- 《%s》（原因：%s）\n", firstNRunes(rj.Title, 36), firstStr(rj.Reason, "不合胃口")))
		}
	}
	if len(outcomes) > 0 {
		user.WriteString("\n【实战发布战绩回流】\n")
		for _, oc := range outcomes {
			badge := "👍 正常"
			if oc.Outcome.Rating == "hot" {
				badge = "🔥 小爆"
			} else if oc.Outcome.Rating == "cold" {
				badge = "❄️ 偏凉"
			}
			user.WriteString(fmt.Sprintf("- [%s] 《%s》 图型:%s 画风:%s 赞:%d 藏:%d 复盘:%s\n",
				badge, firstNRunes(oc.Title, 34), firstStr(oc.Layout, "-"), firstStr(oc.Style, "-"),
				oc.Outcome.Likes, oc.Outcome.Collects, firstNRunes(oc.Outcome.Note, 50)))
		}
	}

	llmCtx, cancel := context.WithTimeout(ctx, topicLongLLMTimeout)
	defer cancel()
	chatRes, err := s.executeHostChatWithJSONFallback(llmCtx, hostChatRequest{
		ModelRef:   strings.TrimSpace(modelRef),
		Scene:      "canvas",
		Capability: "text",
		System:     sys,
		Messages:   []providers.ChatMessage{{Role: "user", Content: user.String()}},
		JSONMode:   true,
	})
	if err != nil {
		return "", fmt.Errorf("蒸馏编译失败：%w", err)
	}
	raw := strings.TrimSpace(asString(chatRes["text"]))
	var parsed struct {
		TasteProfile  string           `json:"tasteProfile"`
		Patterns      []TopicPattern   `json:"patterns"`
		AntiPatterns  []string         `json:"antiPatterns"`
		AnchorSamples []TopicAnchorRef `json:"anchorSamples"`
		Changelog     string           `json:"changelog"`
	}
	if err := s.unmarshalTopicJSON("compile", raw, asString(chatRes["finishReason"]), &parsed); err != nil {
		return "", bad("编译结果 JSON 解析失败，请重试")
	}

	s.validateTopicPatterns(parsed.Patterns)

	// Reload latest editor under lock before merging so concurrent edits/rejections are never clobbered (#921).
	s.topicEditorMu.Lock()
	latestEd, lErr := s.loadTopicEditor(ed.ID)
	if lErr != nil {
		s.topicEditorMu.Unlock()
		return "", lErr
	}

	// Archive previous version before bumping, then allocate maxVersion + 1 so branching off an older version never collides (#905)
	prevSnap := TopicEditorVersion{
		Version:       latestEd.Version,
		CompiledAt:    firstStr(latestEd.UpdatedAt, time.Now().UTC().Format(time.RFC3339)),
		Changelog:     latestEd.LastChangelog,
		TasteProfile:  latestEd.TasteProfile,
		Patterns:      append([]TopicPattern{}, latestEd.Patterns...),
		AntiPatterns:  append([]string{}, latestEd.AntiPatterns...),
		CustomRules:   append([]string{}, latestEd.CustomRules...),
		AnchorSamples: append([]TopicAnchorRef{}, latestEd.AnchorSamples...),
		CompiledMD:    latestEd.CompiledMD,
	}
	latestEd.Versions = prependTopicVersionDedup(latestEd.Versions, prevSnap, 15)

	latestEd.Version = maxTopicEditorVersion(latestEd) + 1
	latestEd.RestoredFrom = 0
	if strings.TrimSpace(parsed.TasteProfile) != "" {
		latestEd.TasteProfile = strings.TrimSpace(parsed.TasteProfile)
	}
	if len(parsed.Patterns) > 0 {
		latestEd.Patterns = parsed.Patterns
	}
	if len(parsed.AntiPatterns) > 0 {
		latestEd.AntiPatterns = parsed.AntiPatterns
	}
	if len(parsed.AnchorSamples) > 0 {
		latestEd.AnchorSamples = parsed.AnchorSamples
	}
	latestEd.LastChangelog = firstStr(strings.TrimSpace(parsed.Changelog), fmt.Sprintf("基于 %d 篇正例、%d 篇反例与 %d 条实战反馈升级至 v%d", len(posSamples), len(negSamples), len(outcomes), latestEd.Version))
	latestEd.FeedbackSinceCompile = 0
	s.recountTopicEditorSamples(latestEd)
	latestEd.CompiledMD = renderTopicEditorSkillMD(latestEd)
	latestEd.Versions = prependTopicVersionDedup(latestEd.Versions, TopicEditorVersion{
		Version:       latestEd.Version,
		CompiledAt:    time.Now().UTC().Format(time.RFC3339),
		Changelog:     latestEd.LastChangelog,
		TasteProfile:  latestEd.TasteProfile,
		Patterns:      append([]TopicPattern{}, latestEd.Patterns...),
		AntiPatterns:  append([]string{}, latestEd.AntiPatterns...),
		CustomRules:   append([]string{}, latestEd.CustomRules...),
		AnchorSamples: append([]TopicAnchorRef{}, latestEd.AnchorSamples...),
		CompiledMD:    latestEd.CompiledMD,
	}, 15)

	if err := s.saveTopicEditor(latestEd); err != nil {
		s.topicEditorMu.Unlock()
		return "", err
	}
	*ed = *latestEd
	s.topicEditorMu.Unlock()

	s.syncTopicEditorSkillFile(ed)
	return ed.LastChangelog, nil
}

func maxTopicEditorVersion(ed *TopicEditorDoc) int {
	mx := maxInt(1, ed.Version)
	for _, v := range ed.Versions {
		if v.Version > mx {
			mx = v.Version
		}
	}
	return mx
}

func prependTopicVersionDedup(existing []TopicEditorVersion, snap TopicEditorVersion, maxKeep int) []TopicEditorVersion {
	out := make([]TopicEditorVersion, 0, len(existing)+1)
	out = append(out, snap)
	for _, v := range existing {
		if v.Version == snap.Version {
			continue
		}
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Version > out[j].Version })
	if maxKeep > 0 && len(out) > maxKeep {
		out = out[:maxKeep]
	}
	return out
}

// POST /api/topic-editors/{id}/rollback (#885, #905)
// Switches active version in-place without bumping version number or creating duplicate versions.
func (s *Server) topicEditorRollback(_ http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Version int `json:"version"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	s.topicEditorMu.Lock()
	ed, err := s.loadTopicEditor(r.PathValue("id"))
	if err != nil {
		s.topicEditorMu.Unlock()
		return nil, err
	}
	if body.Version == ed.Version {
		s.topicEditorMu.Unlock()
		return map[string]any{"ok": true, "editor": ed}, nil
	}
	var target *TopicEditorVersion
	for i := range ed.Versions {
		if ed.Versions[i].Version == body.Version {
			cp := ed.Versions[i]
			target = &cp
			break
		}
	}
	if target == nil {
		s.topicEditorMu.Unlock()
		return nil, notFound("未找到目标历史版本")
	}

	// Preserve current active version snapshot in-place before switching so it is never lost (#885, #905).
	curSnap := TopicEditorVersion{
		Version:       ed.Version,
		CompiledAt:    firstStr(ed.UpdatedAt, time.Now().UTC().Format(time.RFC3339)),
		Changelog:     ed.LastChangelog,
		TasteProfile:  ed.TasteProfile,
		Patterns:      append([]TopicPattern{}, ed.Patterns...),
		AntiPatterns:  append([]string{}, ed.AntiPatterns...),
		CustomRules:   append([]string{}, ed.CustomRules...),
		AnchorSamples: append([]TopicAnchorRef{}, ed.AnchorSamples...),
		CompiledMD:    ed.CompiledMD,
	}
	ed.Versions = prependTopicVersionDedup(ed.Versions, curSnap, 15)

	ed.Version = target.Version
	ed.RestoredFrom = 0
	ed.TasteProfile = target.TasteProfile
	ed.Patterns = append([]TopicPattern{}, target.Patterns...)
	ed.AntiPatterns = append([]string{}, target.AntiPatterns...)
	ed.CustomRules = append([]string{}, target.CustomRules...)
	if len(target.AnchorSamples) > 0 {
		ed.AnchorSamples = append([]TopicAnchorRef{}, target.AnchorSamples...)
	}
	ed.LastChangelog = firstStr(strings.TrimSpace(target.Changelog), fmt.Sprintf("v%d 规则快照", target.Version))
	ed.CompiledMD = renderTopicEditorSkillMD(ed)
	if err := s.saveTopicEditor(ed); err != nil {
		s.topicEditorMu.Unlock()
		return nil, err
	}
	s.topicEditorMu.Unlock()
	s.syncTopicEditorSkillFile(ed)
	return map[string]any{"ok": true, "editor": ed}, nil
}

func (s *Server) normalizePickCard(c *TopicPickCard, fallbackSlot, fallbackBadge, platform string) {
	if c == nil {
		return
	}
	if strings.TrimSpace(c.ID) == "" {
		c.ID = jobs.NewID("pk")
	}
	if strings.TrimSpace(c.Slot) == "" {
		c.Slot = fallbackSlot
	}
	if strings.TrimSpace(c.GoalBadge) == "" {
		c.GoalBadge = fallbackBadge
	}
	if c.RecommendedSpec.Platform == "" {
		c.RecommendedSpec.Platform = platform
	}
	if c.RecommendedSpec.Ratio == "" {
		c.RecommendedSpec.Ratio = defaultRatioForTopicPlatform(c.RecommendedSpec.Platform)
	}
	s.validateTopicVisualRecipe(&c.RecommendedSpec)
	if c.RecommendedSpec.PageCount <= 0 {
		c.RecommendedSpec.PageCount = 6
	}
	if c.RecommendedSpec.LayoutKind == "SB" && len(c.RecommendedSpec.Outline) > 0 {
		c.RecommendedSpec.Outline = stripSBCoverPrefixFromOutline(c.RecommendedSpec.Outline)
	}
	normalizeOneLight := func(item *TopicLightItem) {
		rawStatus := strings.TrimSpace(item.Status)
		item.Status = normalizeLightStatus(rawStatus)
		item.Reason = strings.TrimSpace(item.Reason)
		item.FixTip = strings.TrimSpace(item.FixTip)
		if item.Reason == "" {
			if rawStatus == "" {
				item.Status = "yellow"
			}
			item.Reason = "待人工复核"
		}
	}
	normalizeOneLight(&c.Lights.Visualizable)
	normalizeOneLight(&c.Lights.Hook3s)
	normalizeOneLight(&c.Lights.SaveWorthy)
	normalizeOneLight(&c.Lights.InfoGap)
}

// resolveTopicEditorSnapshot resolves either the live editor or a historical compiled snapshot
// without mutating the live TopicEditorDoc (#892, #924).
func resolveTopicEditorSnapshot(ed *TopicEditorDoc, reqVersion int) (*TopicEditorDoc, int, string, error) {
	if ed == nil {
		return nil, 0, "", bad("选题主编不存在")
	}
	evalEd := *ed
	usedVersion := maxInt(1, ed.Version)
	compiledMD := ed.CompiledMD
	if reqVersion > 0 && reqVersion != ed.Version {
		found := false
		for _, v := range ed.Versions {
			if v.Version == reqVersion {
				found = true
				usedVersion = v.Version
				compiledMD = v.CompiledMD
				evalEd.Version = v.Version
				evalEd.TasteProfile = v.TasteProfile
				evalEd.Patterns = append([]TopicPattern(nil), v.Patterns...)
				evalEd.AntiPatterns = append([]string(nil), v.AntiPatterns...)
				evalEd.CustomRules = append([]string(nil), v.CustomRules...)
				if len(v.AnchorSamples) > 0 {
					evalEd.AnchorSamples = append([]TopicAnchorRef(nil), v.AnchorSamples...)
				}
				break
			}
		}
		if !found {
			return nil, 0, "", notFound(fmt.Sprintf("未找到 v%d 历史版本快照", reqVersion))
		}
	}
	if strings.TrimSpace(compiledMD) == "" {
		compiledMD = renderTopicEditorSkillMD(&evalEd)
	}
	evalEd.CompiledMD = compiledMD
	return &evalEd, usedVersion, compiledMD, nil
}

// POST /api/topic-editors/{id}/audition (#892)
// Sandbox dry-run for Distillation Studio: evaluates a benchmark topic or candidate list
// against the current or a historical editor version WITHOUT writing into formal TopicSessionDoc history.
func (s *Server) topicEditorAudition(_ http.ResponseWriter, r *http.Request) (any, error) {
	ed, err := s.loadTopicEditor(r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	var body struct {
		Mode       string                `json:"mode"` // generate | rewrite | filter
		Input      string                `json:"input"`
		Candidates []TopicCandidateInput `json:"candidates"`
		Version    int                   `json:"version"`
		Platform   string                `json:"platform"`
		ModelRef   string                `json:"modelRef"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	mode := strings.ToLower(strings.TrimSpace(body.Mode))
	if mode != "filter" && mode != "rewrite" && mode != "generate" {
		if len(body.Candidates) > 0 {
			mode = "filter"
		} else {
			mode = "rewrite"
		}
	}
	inputText := strings.TrimSpace(body.Input)
	if mode != "filter" && inputText == "" {
		if len(ed.BenchmarkInputs) > 0 && strings.TrimSpace(ed.BenchmarkInputs[0]) != "" {
			inputText = strings.TrimSpace(ed.BenchmarkInputs[0])
		} else {
			inputText = "普通人做副业到底怎么从 0 起步？"
		}
	}

	evalEd, usedVersion, compiledMD, err := resolveTopicEditorSnapshot(ed, body.Version)
	if err != nil {
		return nil, err
	}

	targetPlatform := normalizeTopicPlatform(firstStr(body.Platform, ed.Platform))
	targetRatio := defaultRatioForTopicPlatform(targetPlatform)
	catalogSnippet := s.buildTopicCatalogPromptSnippet(evalEd.Niche + " " + inputText)
	cappedCompiledMD := firstNRunes(compiledMD, topicCompiledMDMaxRunes)
	sys := fmt.Sprintf(`你是「手绘风」毒舌选题主编（沙盒试跑模式）。请严格依据下方主编 SKILL.md 的品味、母版与红线进行决策，输出 1 个 🏆 primaryPick、最多 1 个 alternative 以及 1~3 个 rejected（毫不留情指出踩雷点）。
硬性内容规范：
1. 每页 outline 必须独立自洽（40~90 汉字）：写明具体角色/主体与外貌特征（严禁使用“她/他/两人/主角/对方/同上”等裸代词）、具体时间地点、肉眼可见的动作神态与关键道具，严禁写抽象剧情概括。
2. 若推荐图型为漫画/故事分镜（SB-* 或 layoutKind="SB"），第 1 页必须直接进入故事第 1 幕具体动作画面，严禁做封面海报页，严禁在 P1 写“P1 封面”，严禁使用 SC-001 或 IG-*。
3. recommendedSpec.style 与 recommendedSpec.layout 必须从下方真实可用目录中选择。
4. 严格只输出一个 JSON 对象，不要 Markdown 代码块：
{
  "primaryPick": {
    "slot": "primary",
    "goalBadge": "🏆 主推试跑",
    "coverTitle": "≤15字封面主标题",
    "coverSubtitle": "副标题",
    "visualScene": "第一眼可画出来的具体画面意象",
    "angleSummary": "一句话切入角度",
    "hardReason": "最硬推荐理由",
    "matchedPattern": "命中的母版名",
    "recommendedSpec": {"platform": "%s", "ratio": "%s", "layout": "IG-003", "layoutKind": "IG", "style": "FA-002", "pageCount": 6, "outline": ["P1：...", "P2：..."]},
    "lights": {
      "visualizable": {"status": "green", "reason": "简短理由", "fixTip": ""},
      "hook3s": {"status": "green", "reason": "简短理由", "fixTip": ""},
      "saveWorthy": {"status": "green", "reason": "简短理由", "fixTip": ""},
      "infoGap": {"status": "green", "reason": "简短理由", "fixTip": ""}
    }
  },
  "alternatives": [],
  "rejected": [{"title": "被淘汰写法", "reason": "具体毒舌原因", "hitRule": "命中红线", "fatalLight": "hook3s"}]
}

%s

【本次试跑使用的主编 SKILL.md（v%d）】
%s`, targetPlatform, targetRatio, catalogSnippet, usedVersion, cappedCompiledMD)

	var user strings.Builder
	switch mode {
	case "filter":
		user.WriteString("【沙盒试跑：候选筛料】\n")
		for i, c := range body.Candidates {
			if i >= 12 {
				break
			}
			user.WriteString(fmt.Sprintf("%d. 《%s》%s\n", i+1, firstNRunes(c.Title, 60), func() string {
				if c.Summary != "" {
					return " | " + firstNRunes(c.Summary, 80)
				}
				return ""
			}()))
		}
		if len(body.Candidates) == 0 && inputText != "" {
			user.WriteString(inputText)
		}
	case "generate":
		user.WriteString("【沙盒试跑：按主编母版出题】\n主题方向：" + inputText)
	default:
		user.WriteString("【沙盒试跑：平庸选题整容】\n原始粗糙想法：" + inputText + "\n请先在 rejected 中指出原始写法的雷点，再输出整容后的主推版。")
	}

	llmCtx, cancel := context.WithTimeout(r.Context(), topicStandardLLMTimeout)
	defer cancel()
	chatRes, err := s.executeHostChatWithJSONFallback(llmCtx, hostChatRequest{
		ModelRef:   strings.TrimSpace(body.ModelRef),
		Scene:      "canvas",
		Capability: "text",
		System:     sys,
		Messages:   []providers.ChatMessage{{Role: "user", Content: user.String()}},
		JSONMode:   true,
	})
	if err != nil {
		return nil, fmt.Errorf("主编沙盒试跑失败：%w", err)
	}
	var parsed struct {
		PrimaryPick  *TopicPickCard      `json:"primaryPick"`
		Alternatives []TopicPickCard     `json:"alternatives"`
		Rejected     []TopicRejectedItem `json:"rejected"`
	}
	if err := s.unmarshalTopicJSON("audition", strings.TrimSpace(asString(chatRes["text"])), asString(chatRes["finishReason"]), &parsed); err != nil {
		return nil, bad("沙盒试跑返回格式解析失败，请重试")
	}
	if parsed.PrimaryPick == nil {
		return nil, bad("沙盒试跑未生成有效主推选题，请重试")
	}
	s.normalizePickCard(parsed.PrimaryPick, "primary", "🏆 主推试跑", targetPlatform)
	for i := range parsed.Alternatives {
		s.normalizePickCard(&parsed.Alternatives[i], "alt_traffic", "备选切角", targetPlatform)
	}
	return map[string]any{
		"ok": true,
		"audition": map[string]any{
			"version":      usedVersion,
			"mode":         mode,
			"input":        inputText,
			"primaryPick":  parsed.PrimaryPick,
			"alternatives": parsed.Alternatives,
			"rejected":     parsed.Rejected,
			"model":        asString(chatRes["model"]),
		},
	}, nil
}

func (s *Server) topicEditorDecide(_ http.ResponseWriter, r *http.Request) (any, error) {
	ed, err := s.loadTopicEditor(r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	var body struct {
		Mode            string                `json:"mode"` // filter | generate | rewrite
		Prompt          string                `json:"prompt"`
		Candidates      []TopicCandidateInput `json:"candidates"`
		AutoSources     []string              `json:"autoSources,omitempty"`     // radar | vault | archive | works | article
		UseLocalContext *bool                 `json:"useLocalContext,omitempty"` // default true in generate mode
		PreferComments  bool                  `json:"preferComments,omitempty"`
		Version         int                   `json:"version,omitempty"`
		Scope           *TopicDecisionScope   `json:"scope,omitempty"`
		ExcludeTitles   []string              `json:"excludeTitles,omitempty"`
		Platform        string                `json:"platform"`
		ModelRef        string                `json:"modelRef"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	evalEd, usedVersion, compiledMD, err := resolveTopicEditorSnapshot(ed, body.Version)
	if err != nil {
		return nil, err
	}
	mode := strings.ToLower(strings.TrimSpace(body.Mode))
	if mode != "filter" && mode != "rewrite" {
		mode = "generate"
	}
	targetPlatform := firstStr(strings.TrimSpace(body.Platform), evalEd.Platform, "xiaohongshu")
	targetRatio := defaultRatioForTopicPlatform(targetPlatform)
	useLocalCtx := body.UseLocalContext == nil || *body.UseLocalContext

	samples := s.listTopicSamplesForEditor(ed.ID)
	recentSessions := s.listTopicSessionsForEditor(ed.ID, 12)
	var recentTitles []string
	seenRecent := map[string]bool{}
	addRecentTitle := func(t string) {
		t = strings.TrimSpace(t)
		if t == "" || t == "未命名作品" || t == "直出创作" {
			return
		}
		k := strings.ToLower(t)
		if seenRecent[k] {
			return
		}
		seenRecent[k] = true
		recentTitles = append(recentTitles, t)
	}
	for _, rs := range recentSessions {
		if rs.PrimaryPick != nil && rs.PrimaryPick.CoverTitle != "" {
			addRecentTitle(rs.PrimaryPick.CoverTitle)
		}
		for _, alt := range rs.Alternatives {
			if alt.Feedback == "accepted" && alt.CoverTitle != "" {
				addRecentTitle(alt.CoverTitle)
			}
		}
	}
	if s.DB != nil {
		if runs, _, rErr := s.DB.ListRuns(store.RunQuery{Limit: 30}); rErr == nil {
			for _, run := range runs {
				if run.Status != "done" && run.Status != "partial" {
					continue
				}
				addRecentTitle(run.Title)
				if len(recentTitles) >= 30 {
					break
				}
			}
		}
	}

	var excludeTitles []string
	seenExclude := map[string]bool{}
	for _, raw := range body.ExcludeTitles {
		t := strings.TrimSpace(raw)
		if t == "" {
			continue
		}
		k := strings.ToLower(t)
		if seenExclude[k] {
			continue
		}
		seenExclude[k] = true
		excludeTitles = append(excludeTitles, firstNRunes(t, 80))
	}
	rankingRecentTitles := append(append([]string(nil), recentTitles...), excludeTitles...)

	// For filter mode, parse multi-line text prompt into candidates, or auto-pull from local pool (#861, #921, #924).
	candidates := body.Candidates
	autoPulled := false
	narrowScope := hasNarrowTopicScope(body.Scope)
	if mode == "filter" && len(candidates) == 0 && strings.TrimSpace(body.Prompt) != "" {
		for _, ln := range strings.Split(strings.ReplaceAll(body.Prompt, "\r\n", "\n"), "\n") {
			t := strings.TrimSpace(strings.TrimLeft(ln, "-•*0123456789.、) "))
			if len([]rune(t)) >= 4 {
				candidates = append(candidates, TopicCandidateInput{Title: t})
			}
		}
	}
	if mode == "filter" && len(candidates) == 0 {
		srcs := body.AutoSources
		if len(srcs) == 0 {
			srcs = []string{"radar", "vault", "windvane", "archive"}
		}
		poolOpts := localTopicPoolOptions{
			Context:        r.Context(),
			Sources:        srcs,
			LimitPerSource: 30,
			PreferComments: body.PreferComments,
			IncludeCounts:  false,
		}
		if body.Scope != nil {
			poolOpts.Platforms = body.Scope.Platforms
			poolOpts.TimeRange = strings.TrimSpace(body.Scope.TimeRange)
			poolOpts.Query = strings.TrimSpace(body.Scope.Query)
			poolOpts.RadarGroup = strings.TrimSpace(body.Scope.RadarGroup)
			poolOpts.AccountID = strings.TrimSpace(body.Scope.AccountID)
			poolOpts.VaultFolder = strings.TrimSpace(body.Scope.VaultFolder)
			poolOpts.Folder = strings.TrimSpace(body.Scope.ArticleFolder)
			poolOpts.OnlyHot = body.Scope.OnlyHot
			poolOpts.OnlyUnread = body.Scope.OnlyUnread
			poolOpts.MinLikes = body.Scope.MinLikes
		}
		pool := s.collectLocalTopicPoolWithOpts(poolOpts)
		if len(pool.Items) > 0 {
			candidates = balanceTopicCandidatesBySource(pool.Items, 35)
			autoPulled = true
		}
	}
	if mode == "filter" && len(candidates) == 0 {
		if narrowScope {
			return nil, bad("当前筛选条件下没有命中候选素材，请放宽时间/平台/分组范围或切换数据源")
		}
		return nil, bad("本地雷达、爆款库、每日风向标和已购档案里暂无候选素材，请先收录几条或粘贴待筛选标题")
	}
	if mode == "rewrite" && strings.TrimSpace(body.Prompt) == "" {
		return nil, bad("请输入你想到但觉得不够抓人的原始选题或标题，或从本地库直接点选一条")
	}

	var shortlisted []scoredTopicCandidate
	var autoDropped []TopicRejectedItem
	if mode == "filter" {
		shortlisted, autoDropped = rankTopicFilterCandidatesWithOpts(evalEd, samples, candidates, rankingRecentTitles, body.PreferComments)
		if len(shortlisted) == 0 && len(candidates) > 0 {
			// Ensure at least top 3 survive if everything hit soft threshold so user gets constructive rewrite
			for i := 0; i < len(candidates) && i < 3; i++ {
				shortlisted = append(shortlisted, scoredTopicCandidate{Item: candidates[i], Score: 0.5})
			}
		}
	}

	outcomes := s.collectRecentWorkOutcomes(ed.ID, 15)
	catalogSnippet := s.buildTopicCatalogPromptSnippet(evalEd.Niche + " " + body.Prompt)

	sys := fmt.Sprintf(`你是「手绘风」毒舌选题主编兼决策降维引擎。你的核心使命不是发散出 10 个“看起来都不错”的选题让用户陷入决策瘫痪，而是**替用户做减法和拍板**！

【不可违背的铁律】
1. 禁止当老好人！强制只输出：
   - 1 个 🏆 primaryPick（唯一主推：80%% 稳健命中主编高胜率母版或历史爆款战绩，告诉用户“拿不定主意今天就做这个”）；
   - 最多 2 个 alternatives（按目的分流：slot="alt_traffic"「拉流量·引评论」、slot="alt_followers"「涨精准粉·立人设」或 slot="alt_explore"「20%%跨界探索」）；
   - 2~5 个 rejected（淘汰/踩雷区：毫不留情写清为什么不能写，命中哪条红线）。
   - **每日风向标公平评判原则**：标注为「每日风向标·人工精选当日热点」的素材来自手绘风社区编辑部人工精选的当日前沿热点，不以官网点赞/评论数论英雄，**严禁以“赞数少/缺社媒互动数据”为由淘汰它**，请直接按信息差、切入角度和主编母题契合度公平评判！
2. 每张候选卡必须能直接渲染成**模拟封面卡**：
   - coverTitle：封面大字主标题，**严格 ≤15 字**，带数字/反差/具体痛点，绝不像工作汇报；
   - coverSubtitle：简短角标或副标题（≤16 字）；
   - visualScene：第一眼手绘画面意象（20~45 字，具体可见的人物动作/物件/对比结构，严禁抽象空词）。
3. 必须用**可证伪的手绘四维红绿灯**诚实体检（status 只能为 "green" | "yellow" | "red"，禁止全部无脑给 green，如果备选或原始想法确实有短板必须如实亮 yellow/red 并给出 fixTip）：
   - visualizable（能不能画出来）：具体场景/对比/流程 = green；抽象说教 = red
   - hook3s（3秒看不懂）：≤15字带数字/反差/痛点 = green；平淡汇报 = red
   - saveWorthy（划走后不后悔）：清单/公式/避坑表/强共鸣 = green；看完“哦有道理” = red
   - infoGap（是不是正确废话）：反直觉细节/案例 = green；烂大街常识 = red
4. 视觉配方绑定 Handraw 目录与单页自洽规范：
   - 默认目标平台：%s（比例 %s）；
   - recommendedSpec.style 与 recommendedSpec.layout 必须严格从下方真实目录中挑选，严禁杜撰不存在的编号；
   - **每页大纲自洽铁律（40~90 汉字/页）**：每页生图调用都是完全无状态的，outline 每页必须独立自洽——点明具体角色/主体与简短外貌穿搭（严禁使用“她/他/两人/主角/对方/同上”等裸代词）、写清具体时间与地点、描写肉眼可见的动作与表情（避免抽象剧情概括）并列出关键物件；
   - **漫画/故事禁止封面页铁律**：若推荐图型为 SB-*（或 layoutKind="SB"），第 1 页必须直接进入故事第 1 幕具体动作画面，严禁生成封面海报页，严禁在 P1 写“P1 封面”，严禁使用 SC-001 或 IG-*。
5. 严格只输出一个 JSON 对象，不要 Markdown 代码块：
{
  "primaryPick": {
    "slot": "primary",
    "goalBadge": "🏆 今日唯一主推",
    "coverTitle": "≤15字封面主标题",
    "coverSubtitle": "副标题或角标",
    "visualScene": "第一眼可画出来的具体画面意象",
    "angleSummary": "一句话切入角度",
    "hardReason": "唯一最硬推荐理由（优先引用命中的母版或用户历史战绩证据）",
    "matchedPattern": "命中的母版名",
    "evidenceSource": "证据来源（如：命中母版#1 / 历史2篇同类小爆 / 雷达3.2x高爆发动态）",
    "commentSignals": ["如引用了候选热评中的提问/抱怨/求模板需求，在此列出1-2条精炼信号，无则留空数组"],
    "sourceIdx": 1,
    "sourceTitle": "如源自候选列表某条素材，必须原样填其原标题；纯原创留空",
    "sourceUrl": "如源自候选素材则原样保留其 URL，否则留空",
    "recommendedSpec": {
      "platform": "%s",
      "ratio": "%s",
      "layout": "IG-003",
      "layoutKind": "IG",
      "style": "FA-002",
      "pageCount": 6,
      "outline": ["P1：...", "P2：...", "P3：...", "P4：...", "P5：...", "P6：..."]
    },
    "lights": {
      "visualizable": {"status": "green", "reason": "简短理由", "fixTip": ""},
      "hook3s": {"status": "green", "reason": "简短理由", "fixTip": ""},
      "saveWorthy": {"status": "green", "reason": "简短理由", "fixTip": ""},
      "infoGap": {"status": "green", "reason": "简短理由", "fixTip": ""}
    }
  },
  "alternatives": [],
  "rejected": [
    {"sourceIdx": 2, "title": "被淘汰的想法或素材", "reason": "毒舌具体淘汰理由", "hitRule": "命中的红线名", "fatalLight": "visualizable|hook3s|saveWorthy|infoGap"}
  ]
}

%s`, targetPlatform, targetRatio, targetPlatform, targetRatio, catalogSnippet)

	// Embed the selected editor version's compiled SKILL.md directly into system prompt (capped to 6000 runes #921, #924).
	if strings.TrimSpace(compiledMD) != "" {
		sys += fmt.Sprintf("\n\n【当前启用的个人爆款主编 SKILL.md（v%d · 最高品味与排雷依据）】\n<skill id=\"%s\" name=\"%s\">\n%s\n</skill>",
			usedVersion, evalEd.SkillID, evalEd.Name, firstNRunes(compiledMD, topicCompiledMDMaxRunes))
	}

	var promptSourcePool []TopicCandidateInput
	var user strings.Builder
	switch mode {
	case "filter":
		user.WriteString(fmt.Sprintf("【任务模式：漏斗筛选（从以下 %d 条初筛候选中毙掉 80%%，拍板 1 个主推 + 最多 2 个备选，其余写入 rejected；务必在 sourceIdx 中填对应的 [#序号] 并在 sourceTitle / sourceUrl 保留原帖信息）】\n", len(shortlisted)))
		for i, sc := range shortlisted {
			it := sc.Item
			promptSourcePool = append(promptSourcePool, it)
			isWindvane := strings.EqualFold(strings.TrimSpace(it.SourceType), "windvane")
			line := fmt.Sprintf("[#%d] 《%s》", i+1, firstNRunes(it.Title, 60))
			if isWindvane {
				line += " [每日风向标·人工精选当日热点]"
				if it.Views >= 50 {
					line += fmt.Sprintf(" 社区浏览:%d", it.Views)
				}
			} else {
				if it.Platform != "" {
					line += " [" + it.Platform + "]"
				}
				if it.Outlier >= 1.8 {
					line += fmt.Sprintf(" 爆款倍率:%.1fx", it.Outlier)
				}
				if it.Growth24h > 0 {
					line += fmt.Sprintf(" 24h增速:+%d", it.Growth24h)
				}
				if it.Likes > 0 || it.Collects > 0 {
					line += fmt.Sprintf(" 赞:%d 藏:%d", it.Likes, it.Collects)
				}
			}
			if sc.PatternHit != "" {
				line += " 初筛命中母版:" + sc.PatternHit
			}
			if it.Summary != "" {
				line += " | 摘要:" + firstNRunes(it.Summary, 100)
			}
			if len(it.TopComments) > 0 {
				maxC := len(it.TopComments)
				if maxC > 4 {
					maxC = 4
				}
				line += " | 热评:" + strings.Join(it.TopComments[:maxC], " / ")
			}
			if it.SourceURL != "" {
				line += " | URL:" + it.SourceURL
			}
			user.WriteString(line + "\n")
		}
	case "rewrite":
		user.WriteString("【任务模式：平庸选题整容】\n")
		user.WriteString("用户原始粗糙想法/标题：" + strings.TrimSpace(body.Prompt) + "\n")
		user.WriteString("请先在 rejected 中指出原始写法如直接发会踩什么雷，再按主编母版整容输出 1 个最强主推版 + 最多 2 个不同目的的备选改写版。\n")
	default:
		user.WriteString("【任务模式：按爆款母版主动出题】\n")
		if strings.TrimSpace(body.Prompt) != "" {
			user.WriteString("用户给出的主题方向/关键词：" + strings.TrimSpace(body.Prompt) + "\n")
		} else {
			user.WriteString("用户没有给具体词，请直接根据主编赛道、母版与下方本地实时热点，拍板“今天最值得发”的选题！\n")
		}
		if useLocalCtx {
			ctxPool := s.collectLocalTopicPoolWithOpts(localTopicPoolOptions{
				Context:        r.Context(),
				Sources:        []string{"radar", "vault", "windvane"},
				Query:          strings.TrimSpace(body.Prompt),
				LimitPerSource: 10,
				PreferComments: body.PreferComments,
				IncludeCounts:  false,
			})
			if len(ctxPool.Items) == 0 && strings.TrimSpace(body.Prompt) != "" {
				ctxPool = s.collectLocalTopicPoolWithOpts(localTopicPoolOptions{
					Context:        r.Context(),
					Sources:        []string{"radar", "vault", "windvane"},
					LimitPerSource: 10,
					PreferComments: body.PreferComments,
					IncludeCounts:  false,
				})
			}
			balancedCtx := balanceTopicCandidatesBySource(ctxPool.Items, 14)
			if len(balancedCtx) > 0 {
				user.WriteString("\n【本地实时热点与热评参考（请优先结合这些真实信号出题，并在 sourceIdx / sourceTitle / sourceUrl / evidenceSource 中注明对应的 [#序号] 原帖来源）】\n")
				for i, it := range balancedCtx {
					promptSourcePool = append(promptSourcePool, it)
					srcTag := it.SourceType
					if strings.EqualFold(strings.TrimSpace(it.SourceType), "windvane") {
						srcTag = "每日风向标·人工精选当日热点"
					}
					line := fmt.Sprintf("[#%d] [%s] 《%s》", i+1, srcTag, firstNRunes(it.Title, 52))
					if it.Outlier >= 1.8 {
						line += fmt.Sprintf(" %.1fx", it.Outlier)
					}
					if it.Growth24h > 0 {
						line += fmt.Sprintf(" +%d/24h", it.Growth24h)
					}
					if len(it.TopComments) > 0 {
						line += " | 热评:" + strings.Join(it.TopComments[:minInt(2, len(it.TopComments))], " / ")
					}
					if it.SourceURL != "" {
						line += " | URL:" + it.SourceURL
					}
					user.WriteString(line + "\n")
				}
			}
		}
	}

	if len(excludeTitles) > 0 {
		user.WriteString("\n【本轮「换一批」明确排除的上一轮选题与切角（严禁重复或换汤不换药，必须给出全新角度与不同素材切入）】\n- " + strings.Join(excludeTitles, "\n- ") + "\n")
	}
	if len(recentTitles) > 0 {
		user.WriteString("\n【近期已推过/已做过的主题（请避开重复，保持多样性）】\n- " + strings.Join(recentTitles, "\n- ") + "\n")
	}
	if len(evalEd.RejectedTopics) > 0 {
		user.WriteString("\n【用户明确点过「没感觉」拒绝的方向（严禁再推同类）】\n")
		for i, rj := range evalEd.RejectedTopics {
			if i >= 10 {
				break
			}
			user.WriteString(fmt.Sprintf("- 《%s》（%s）\n", firstNRunes(rj.Title, 32), firstStr(rj.Reason, "没感觉")))
		}
	}
	if len(outcomes) > 0 {
		user.WriteString("\n【用户近期实战作品战绩（请在 hardReason 和 evidenceSource 中优先引用真实战绩规律！）】\n")
		for _, oc := range outcomes {
			lbl := "正常"
			if oc.Outcome.Rating == "hot" {
				lbl = "🔥小爆"
			} else if oc.Outcome.Rating == "cold" {
				lbl = "❄️数据一般"
			}
			user.WriteString(fmt.Sprintf("- [%s] 《%s》 图型:%s 画风:%s 赞:%d 藏:%d %s\n",
				lbl, firstNRunes(oc.Title, 32), firstStr(oc.Layout, "-"), firstStr(oc.Style, "-"),
				oc.Outcome.Likes, oc.Outcome.Collects, firstNRunes(oc.Outcome.Note, 40)))
		}
	}

	llmCtx, cancel := context.WithTimeout(r.Context(), topicLongLLMTimeout)
	defer cancel()
	chatRes, err := s.executeHostChatWithJSONFallback(llmCtx, hostChatRequest{
		ModelRef:   strings.TrimSpace(body.ModelRef),
		Scene:      "canvas",
		Capability: "text",
		System:     sys,
		Messages:   []providers.ChatMessage{{Role: "user", Content: user.String()}},
		JSONMode:   true,
	})
	if err != nil {
		return nil, fmt.Errorf("选题主编分析失败：%w", err)
	}
	raw := strings.TrimSpace(asString(chatRes["text"]))
	finishReason := asString(chatRes["finishReason"])
	parsed, parseErr := s.parseTopicDecisionPayload(raw, finishReason)
	if parseErr != nil && len(raw) > 20 && llmCtx.Err() == nil {
		// Single automatic JSON repair pass when model output had unrecoverable syntax defects (#933).
		repairRes, rErr := s.executeHostChatWithJSONFallback(llmCtx, hostChatRequest{
			ModelRef:   strings.TrimSpace(body.ModelRef),
			Scene:      "canvas",
			Capability: "text",
			System:     "你是严格的 JSON 语法修复器。将用户提供的不规范 JSON 修复为严格合法、可直接 JSON.parse 的单个 JSON 对象，完整保留 primaryPick、alternatives、rejected 的内容与字段名，字符串内部双引号改为中文引号「」或正确转义，pageCount 必须为整数，不要输出任何解释或 Markdown 代码块。",
			Messages:   []providers.ChatMessage{{Role: "user", Content: raw}},
			JSONMode:   true,
		})
		if rErr == nil {
			raw2 := strings.TrimSpace(asString(repairRes["text"]))
			if p2, err2 := s.parseTopicDecisionPayload(raw2, asString(repairRes["finishReason"])); err2 == nil {
				parsed = p2
				parseErr = nil
			}
		}
	}
	if parseErr != nil {
		return nil, bad("选题主编返回结构解析失败，请重试")
	}
	if parsed.PrimaryPick == nil || strings.TrimSpace(parsed.PrimaryPick.CoverTitle) == "" {
		return nil, bad("选题主编未生成有效主推选题，请重试")
	}

	s.normalizePickCard(parsed.PrimaryPick, "primary", "🏆 今日唯一主推", targetPlatform)
	hydrateTopicPickSource(parsed.PrimaryPick, promptSourcePool, candidates)
	if len(parsed.Alternatives) > 2 {
		parsed.Alternatives = parsed.Alternatives[:2]
	}
	for i := range parsed.Alternatives {
		defSlot := "alt_traffic"
		defBadge := "🎯 拉流量 · 引评论"
		if i == 1 {
			defSlot = "alt_explore"
			defBadge = "✨ 20% 跨界探索"
		}
		s.normalizePickCard(&parsed.Alternatives[i], defSlot, defBadge, targetPlatform)
		hydrateTopicPickSource(&parsed.Alternatives[i], promptSourcePool, candidates)
	}
	for i := range parsed.Rejected {
		hydrateTopicRejectedSource(&parsed.Rejected[i], promptSourcePool, candidates)
	}
	allRejected := append(parsed.Rejected, autoDropped...)
	if len(allRejected) > 10 {
		allRejected = allRejected[:10]
	}

	inputSummary := strings.TrimSpace(body.Prompt)
	if mode == "filter" {
		if autoPulled {
			inputSummary = fmt.Sprintf("自动从本地库智能筛料 %d 条", len(candidates))
		} else {
			inputSummary = fmt.Sprintf("漏斗筛选 %d 条候选素材", len(candidates))
		}
	} else if inputSummary == "" {
		inputSummary = "结合本地热点拍板今日主推"
	}

	sess := &TopicSessionDoc{
		ID:            jobs.NewID("tsess"),
		EditorID:      ed.ID,
		EditorName:    ed.Name,
		EditorVersion: usedVersion,
		Mode:          mode,
		InputSummary:  firstNRunes(inputSummary, 80),
		PrimaryPick:   parsed.PrimaryPick,
		Alternatives:  parsed.Alternatives,
		Rejected:      allRejected,
		ModelUsed:     asString(chatRes["model"]),
	}
	if err := s.saveTopicSession(sess); err != nil {
		return nil, err
	}
	return map[string]any{
		"ok":      true,
		"session": sess,
	}, nil
}

func (s *Server) topicEditorFixLight(_ http.ResponseWriter, r *http.Request) (any, error) {
	ed, err := s.loadTopicEditor(r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	var body struct {
		SessionID string         `json:"sessionId"`
		PickID    string         `json:"pickId"`
		LightKey  string         `json:"lightKey"` // visualizable | hook3s | saveWorthy | infoGap
		Version   int            `json:"version,omitempty"`
		Pick      *TopicPickCard `json:"pick"`
		ModelRef  string         `json:"modelRef"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	lightLabels := map[string]string{
		"visualizable": "能不能画出来（视觉化潜力：改为具体人物动作、场景、左右对比或流程图）",
		"hook3s":       "3秒看不懂（首屏钩子：将 coverTitle 压缩到 ≤15 字并加入数字/反差/具体痛点）",
		"saveWorthy":   "划走后不后悔（收藏欲：补充可带走的清单、公式、避坑表或对比要点）",
		"infoGap":      "是不是正确废话（信息差：注入反直觉细节、具体场景或真实案例）",
	}
	lightDesc, ok := lightLabels[strings.TrimSpace(body.LightKey)]
	if !ok {
		return nil, bad("无效的红绿灯维度")
	}

	var sess *TopicSessionDoc
	var target *TopicPickCard
	if strings.TrimSpace(body.SessionID) != "" {
		if loaded, lErr := s.loadTopicSession(body.SessionID); lErr == nil && loaded.EditorID == ed.ID {
			sess = loaded
			if sess.PrimaryPick != nil && sess.PrimaryPick.ID == body.PickID {
				target = sess.PrimaryPick
			} else {
				for i := range sess.Alternatives {
					if sess.Alternatives[i].ID == body.PickID {
						target = &sess.Alternatives[i]
						break
					}
				}
			}
		}
	}
	if target == nil && body.Pick != nil {
		target = body.Pick
	}
	if target == nil {
		return nil, notFound("未找到待改绿的选题卡片")
	}

	reqVersion := body.Version
	if reqVersion <= 0 && sess != nil && sess.EditorVersion > 0 {
		reqVersion = sess.EditorVersion
	}
	evalEd := ed
	if reqVersion > 0 && reqVersion != ed.Version {
		if snap, _, _, snapErr := resolveTopicEditorSnapshot(ed, reqVersion); snapErr == nil && snap != nil {
			evalEd = snap
		}
	}

	cardJSON, _ := json.Marshal(target)
	sys := `你是手绘风毒舌选题主编，正在执行「一键消红灯」手术级改写。
只针对指定短板维度定向优化该选题的封面标题、副标题、第一眼画面意象、切入角度与大纲要点，使其真正达到绿灯标准，同时保留原选题的核心赛道与推荐图型定位，严禁违背主编的避雷红线（AntiPatterns）和用户死命令（CustomRules）。
硬性内容规范：
1. 每页 outline 必须独立自洽（40~90 汉字）：写明具体角色/主体与简短外貌特征（严禁“她/他/两人/主角/对方/同上”等裸代词）、具体时间地点、可见动作表情与关键道具，严禁抽象剧情概括。
2. 若当前推荐图型为 SB-*（layoutKind="SB"），第 1 页必须直接进入故事第 1 幕具体动作画面，严禁做封面海报页或写“P1 封面”。
3. 严格只输出一个 JSON 对象，不要 Markdown 代码块：
{
  "coverTitle": "优化后的 ≤15 字封面主标题",
  "coverSubtitle": "优化后的副标题/角标",
  "visualScene": "优化后的具体可画第一眼画面意象（20~45字）",
  "angleSummary": "优化后的切入角度",
  "outline": ["优化后的分镜要点列表"],
  "lightReason": "优化后该维度达到绿灯的具体依据（25字内）",
  "changeSummary": "一句话告诉用户改了哪里（如：把抽象词改成了左右对比场景，标题压缩到13字）"
}`
	var userBuf strings.Builder
	userBuf.WriteString("【主编品味】" + evalEd.TasteProfile + "\n")
	if len(evalEd.AntiPatterns) > 0 {
		userBuf.WriteString("【主编避雷红线（严禁触犯）】\n- " + strings.Join(evalEd.AntiPatterns, "\n- ") + "\n")
	}
	if len(evalEd.CustomRules) > 0 {
		userBuf.WriteString("【用户不可违背死命令】\n- " + strings.Join(evalEd.CustomRules, "\n- ") + "\n")
	}
	userBuf.WriteString("【需要一键改绿的维度】" + lightDesc + "\n")
	userBuf.WriteString("【当前选题卡 JSON】\n" + string(cardJSON))

	llmCtx, cancel := context.WithTimeout(r.Context(), topicStandardLLMTimeout)
	defer cancel()
	chatRes, err := s.executeHostChatWithJSONFallback(llmCtx, hostChatRequest{
		ModelRef:   strings.TrimSpace(body.ModelRef),
		Scene:      "canvas",
		Capability: "text",
		System:     sys,
		Messages:   []providers.ChatMessage{{Role: "user", Content: userBuf.String()}},
		JSONMode:   true,
	})
	if err != nil {
		return nil, fmt.Errorf("一键改绿失败：%w", err)
	}
	rawFix := strings.TrimSpace(asString(chatRes["text"]))
	fixFinish := asString(chatRes["finishReason"])
	var parsed struct {
		CoverTitle    string   `json:"coverTitle"`
		CoverSubtitle string   `json:"coverSubtitle"`
		VisualScene   string   `json:"visualScene"`
		AngleSummary  string   `json:"angleSummary"`
		Outline       []string `json:"outline"`
		LightReason   string   `json:"lightReason"`
		ChangeSummary string   `json:"changeSummary"`
	}
	if err := s.unmarshalTopicJSON("fix_light", rawFix, fixFinish, &parsed); err != nil {
		// Lenient fallback for fix_light (e.g. outline returned as objects or newline string) (#933).
		repaired, ok := extractAndRepairJSON(rawFix)
		var m map[string]any
		if !ok || json.Unmarshal([]byte(repaired), &m) != nil || m == nil {
			return nil, bad("改绿结果解析失败，请重试")
		}
		parsed.CoverTitle = coerceTopicString(topicMapGet(m, "coverTitle", "cover_title", "title"))
		parsed.CoverSubtitle = coerceTopicString(topicMapGet(m, "coverSubtitle", "cover_subtitle", "subtitle"))
		parsed.VisualScene = coerceTopicString(topicMapGet(m, "visualScene", "visual_scene", "scene"))
		parsed.AngleSummary = coerceTopicString(topicMapGet(m, "angleSummary", "angle_summary", "angle"))
		parsed.Outline = coerceTopicStringSlice(topicMapGet(m, "outline", "pagesOutline"), true)
		parsed.LightReason = coerceTopicString(topicMapGet(m, "lightReason", "light_reason", "reason"))
		parsed.ChangeSummary = coerceTopicString(topicMapGet(m, "changeSummary", "change_summary", "summary"))
		if parsed.CoverTitle == "" && parsed.VisualScene == "" && len(parsed.Outline) == 0 && parsed.LightReason == "" {
			return nil, bad("改绿结果解析失败，请重试")
		}
	}

	applyFix := func(dst *TopicPickCard) {
		if strings.TrimSpace(parsed.CoverTitle) != "" {
			dst.CoverTitle = strings.TrimSpace(parsed.CoverTitle)
		}
		if strings.TrimSpace(parsed.CoverSubtitle) != "" {
			dst.CoverSubtitle = strings.TrimSpace(parsed.CoverSubtitle)
		}
		if strings.TrimSpace(parsed.VisualScene) != "" {
			dst.VisualScene = strings.TrimSpace(parsed.VisualScene)
		}
		if strings.TrimSpace(parsed.AngleSummary) != "" {
			dst.AngleSummary = strings.TrimSpace(parsed.AngleSummary)
		}
		if len(parsed.Outline) > 0 {
			dst.RecommendedSpec.Outline = parsed.Outline
			if inferLayoutKind(dst.RecommendedSpec.Layout) == "SB" || strings.EqualFold(dst.RecommendedSpec.LayoutKind, "SB") {
				dst.RecommendedSpec.Outline = stripSBCoverPrefixFromOutline(dst.RecommendedSpec.Outline)
			}
		}
		greenItem := TopicLightItem{
			Status: "green",
			Reason: firstStr(strings.TrimSpace(parsed.LightReason), "已定向优化达标"),
			FixTip: "",
		}
		switch body.LightKey {
		case "visualizable":
			dst.Lights.Visualizable = greenItem
		case "hook3s":
			dst.Lights.Hook3s = greenItem
		case "saveWorthy":
			dst.Lights.SaveWorthy = greenItem
		case "infoGap":
			dst.Lights.InfoGap = greenItem
		}
	}

	if strings.TrimSpace(body.SessionID) != "" {
		s.topicEditorMu.Lock()
		if latestSess, lErr := s.loadTopicSession(body.SessionID); lErr == nil && latestSess.EditorID == ed.ID {
			sess = latestSess
			var freshTarget *TopicPickCard
			if sess.PrimaryPick != nil && sess.PrimaryPick.ID == body.PickID {
				freshTarget = sess.PrimaryPick
			} else {
				for i := range sess.Alternatives {
					if sess.Alternatives[i].ID == body.PickID {
						freshTarget = &sess.Alternatives[i]
						break
					}
				}
			}
			if freshTarget != nil {
				target = freshTarget
			}
			applyFix(target)
			if err := s.saveTopicSession(sess); err != nil {
				s.topicEditorMu.Unlock()
				return nil, err
			}
		} else {
			applyFix(target)
		}
		s.topicEditorMu.Unlock()
	} else {
		applyFix(target)
	}
	return map[string]any{
		"ok":            true,
		"pick":          target,
		"changeSummary": firstStr(strings.TrimSpace(parsed.ChangeSummary), "已将红灯优化为绿灯"),
		"session":       sess,
	}, nil
}

func (s *Server) topicEditorFeedback(_ http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		SessionID string `json:"sessionId"`
		PickID    string `json:"pickId"`
		Action    string `json:"action"` // accept | reject
		Title     string `json:"title"`
		Reason    string `json:"reason"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	act := strings.ToLower(strings.TrimSpace(body.Action))
	if act != "accept" && act != "reject" {
		return nil, bad("反馈动作必须为 accept 或 reject")
	}

	s.topicEditorMu.Lock()
	defer s.topicEditorMu.Unlock()

	ed, err := s.loadTopicEditor(r.PathValue("id"))
	if err != nil {
		return nil, err
	}

	var sess *TopicSessionDoc
	title := strings.TrimSpace(body.Title)
	if strings.TrimSpace(body.SessionID) != "" {
		if loadedSess, sErr := s.loadTopicSession(body.SessionID); sErr == nil && loadedSess.EditorID == ed.ID {
			sess = loadedSess
			if sess.PrimaryPick != nil && sess.PrimaryPick.ID == body.PickID {
				sess.PrimaryPick.Feedback = act + "ed"
				title = firstStr(title, sess.PrimaryPick.CoverTitle)
			} else {
				for i := range sess.Alternatives {
					if sess.Alternatives[i].ID == body.PickID {
						sess.Alternatives[i].Feedback = act + "ed"
						title = firstStr(title, sess.Alternatives[i].CoverTitle)
						break
					}
				}
			}
			if err := s.saveTopicSession(sess); err != nil {
				return nil, err
			}
		}
	}

	if act == "reject" && title != "" {
		ed.RejectedTopics = append([]RejectedTopicEntry{{
			Title:     firstNRunes(title, 60),
			Reason:    firstStr(strings.TrimSpace(body.Reason), "没感觉"),
			Bigrams:   extractTopicBigrams(title),
			CreatedAt: time.Now().UTC().Format(time.RFC3339),
		}}, ed.RejectedTopics...)
		if len(ed.RejectedTopics) > 60 {
			ed.RejectedTopics = ed.RejectedTopics[:60]
		}
		ed.FeedbackSinceCompile++
		if err := s.saveTopicEditor(ed); err != nil {
			return nil, err
		}
	}
	return map[string]any{
		"ok":                   true,
		"editor":               ed,
		"session":              sess,
		"feedbackSinceCompile": ed.FeedbackSinceCompile,
		"rejectedCount":        len(ed.RejectedTopics),
	}, nil
}

func (s *Server) topicEditorSessionsList(_ http.ResponseWriter, r *http.Request) (any, error) {
	ed, err := s.loadTopicEditor(r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "sessions": s.listTopicSessionsForEditor(ed.ID, 20)}, nil
}

func (s *Server) topicEditorSessionPatch(_ http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		PKEntry       *TopicPKEntry `json:"pkEntry"`
		WinningPickID *string       `json:"winningPickId"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	s.topicEditorMu.Lock()
	defer s.topicEditorMu.Unlock()

	ed, err := s.loadTopicEditor(r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	sess, err := s.loadTopicSession(r.PathValue("sid"))
	if err != nil || sess.EditorID != ed.ID {
		return nil, notFound("决策会话不存在")
	}
	if body.PKEntry != nil && strings.TrimSpace(body.PKEntry.PickID) != "" {
		entry := *body.PKEntry
		if entry.CreatedAt == "" {
			entry.CreatedAt = time.Now().UTC().Format(time.RFC3339)
		}
		replaced := false
		for i := range sess.PKEntries {
			if sess.PKEntries[i].PickID == entry.PickID || (entry.RunID != "" && sess.PKEntries[i].RunID == entry.RunID) {
				sess.PKEntries[i] = entry
				replaced = true
				break
			}
		}
		if !replaced {
			sess.PKEntries = append(sess.PKEntries, entry)
		}
	}
	if body.WinningPickID != nil {
		sess.WinningPickID = strings.TrimSpace(*body.WinningPickID)
	}
	if err := s.saveTopicSession(sess); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "session": sess}, nil
}
