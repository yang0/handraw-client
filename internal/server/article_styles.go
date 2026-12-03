package server

import (
	"context"
	"net/http"
	"strings"

	"github.com/yang0/handraw-client/internal/prompt"
	"github.com/yang0/handraw-client/internal/resources"
)

func articleMentionsFashionOrWomen(text string) bool {
	low := strings.ToLower(strings.TrimSpace(text))
	if low == "" {
		return false
	}
	for _, kw := range []string{
		"时尚", "穿搭", "女装", "礼服", "连衣裙", "婚纱", "美妆", "护肤", "口红",
		"少女", "女性杂志", "女士穿搭", "时装周", "闺蜜", "模特写真", "fashion", "editorial portrait",
	} {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

// recommendArticleStyles picks up to `limit` usable (free/unlocked/mine) styles
// matching the article's title/content, honoring valid LLM suggestions first and
// filtering out gender/fashion-biased styles for non-fashion articles (#290).
func (s *Server) recommendArticleStyles(ctx context.Context, title, content, extraTheme string, rawSuggested []string, limit int) []canvasStyleRecommendation {
	if limit <= 0 {
		limit = 3
	}
	p := s.Pack()
	var snap communityCatalogSnapshot
	if s.Site != nil {
		snap = s.communityCatalog(ctx, false)
	}
	allStyles := mergedCanvasStyles(p, snap)
	if len(allStyles) == 0 {
		return nil
	}
	sample := strings.TrimSpace(strings.Join([]string{
		strings.TrimSpace(title),
		firstNRunes(stripMarkdownLead(content), 700),
		strings.TrimSpace(extraTheme),
	}, "\n"))
	mentioned := extractExplicitStyleMentions(sample, allStyles)
	allowBiased := articleMentionsFashionOrWomen(sample)

	byCode := make(map[string]resources.Style, len(allStyles))
	filteredPool := make([]resources.Style, 0, len(allStyles))
	for _, st := range allStyles {
		codeUpper := strings.ToUpper(strings.TrimSpace(st.Number))
		if codeUpper == "" {
			continue
		}
		byCode[codeUpper] = st
		if !allowBiased && !mentioned[codeUpper] && prompt.StyleHasSubjectBias(st.GenerationName, st.Traits) {
			continue
		}
		filteredPool = append(filteredPool, st)
	}
	if len(filteredPool) == 0 {
		filteredPool = allStyles
	}

	var out []canvasStyleRecommendation
	seen := map[string]bool{}
	for _, rawID := range rawSuggested {
		st, ok := resolveCanvasStyleCode(rawID, p, snap, byCode)
		if !ok {
			continue
		}
		codeUpper := strings.ToUpper(strings.TrimSpace(st.Number))
		if seen[codeUpper] {
			continue
		}
		if isCanvasStyleLocked(st) && !mentioned[codeUpper] {
			continue
		}
		if !allowBiased && !mentioned[codeUpper] && prompt.StyleHasSubjectBias(st.GenerationName, st.Traits) {
			continue
		}
		seen[codeUpper] = true
		out = append(out, canvasStyleRecommendation{
			ID:     st.Number,
			Name:   canvasStyleDisplayName(st),
			Reason: buildCanvasStyleReason(st, ""),
		})
		if len(out) >= limit {
			return out
		}
	}

	localRecs := recommendCanvasStylesLocally(sample, filteredPool, limit+2)
	for _, rc := range localRecs {
		codeUpper := strings.ToUpper(strings.TrimSpace(rc.ID))
		if codeUpper == "" || seen[codeUpper] {
			continue
		}
		seen[codeUpper] = true
		out = append(out, rc)
		if len(out) >= limit {
			break
		}
	}
	return out
}

func (s *Server) attachArticleRecommendedStyles(ctx context.Context, title, content string, res map[string]any) map[string]any {
	if res == nil {
		return res
	}
	var rawIDs []string
	switch v := res["recommendedStyles"].(type) {
	case []string:
		rawIDs = v
	case []any:
		for _, it := range v {
			if str, ok := it.(string); ok && strings.TrimSpace(str) != "" {
				rawIDs = append(rawIDs, strings.TrimSpace(str))
			}
		}
	}
	recs := s.recommendArticleStyles(ctx, title, content, "", rawIDs, 3)
	if len(recs) == 0 {
		return res
	}
	ids := make([]string, 0, len(recs))
	for _, rc := range recs {
		ids = append(ids, rc.ID)
	}
	res["recommendedStyles"] = ids
	res["recommendedStyleDetails"] = recs
	return res
}

func (s *Server) articleRecommendStyles(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Title   string `json:"title"`
		Content string `json:"content"`
		Theme   string `json:"theme"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	recs := s.recommendArticleStyles(r.Context(), body.Title, body.Content, body.Theme, nil, 3)
	ids := make([]string, 0, len(recs))
	for _, rc := range recs {
		ids = append(ids, rc.ID)
	}
	return map[string]any{
		"recommendedStyles":       ids,
		"recommendedStyleDetails": recs,
	}, nil
}
