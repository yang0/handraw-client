package server

import (
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/yang0/handraw-client/internal/resources"
)

const (
	FormatStrategyCustom = "custom"

	CustomLayoutModePool     = "pool"
	CustomLayoutModeSlots    = "slots"
	CustomLayoutModeSequence = "sequence"

	CustomLayoutOverflowPinEndingLoop = "pin_ending_loop"
	CustomLayoutOverflowLoop          = "loop"
	CustomLayoutOverflowAIPool        = "ai_pool"

	customLayoutPresetsKVKey = "custom_layout_strategies_v1"
)

// CustomLayoutSlots assigns optional allowed layout pools to narrative positions.
// Empty slots inherit the strategy's default Pool.
type CustomLayoutSlots struct {
	Opening []string `json:"opening,omitempty"` // P1 (idx == 0)
	Hook    []string `json:"hook,omitempty"`    // P2..P3 (idx == 1 || idx == 2, when not ending)
	Body    []string `json:"body,omitempty"`    // middle slides
	Ending  []string `json:"ending,omitempty"`  // final slide (when total >= 2)
}

// CustomLayoutStrategy lets users freely compose comic/card layout choreography
// across pool selection, narrative-slot rules, or exact page-by-page sequences (#830).
type CustomLayoutStrategy struct {
	Mode        string            `json:"mode,omitempty"`        // pool | slots | sequence
	Pool        []string          `json:"pool,omitempty"`        // default allowed layout codes
	Exclude     []string          `json:"exclude,omitempty"`     // banned layout codes
	AvoidRepeat bool              `json:"avoidRepeat,omitempty"` // avoid identical adjacent layouts when pool >= 2
	PromptNote  string            `json:"promptNote,omitempty"`  // optional natural-language pacing preference
	Slots       CustomLayoutSlots `json:"slots,omitempty"`
	Sequence    []string          `json:"sequence,omitempty"` // ordered page sequence for mode=sequence
	Overflow    string            `json:"overflow,omitempty"` // pin_ending_loop | loop | ai_pool
}

// CustomLayoutStrategyPreset is a user-saved reusable layout choreography template.
type CustomLayoutStrategyPreset struct {
	ID          string                `json:"id"`
	Name        string                `json:"name"`
	Description string                `json:"description,omitempty"`
	Strategy    *CustomLayoutStrategy `json:"strategy"`
	CreatedAt   string                `json:"createdAt,omitempty"`
	UpdatedAt   string                `json:"updatedAt,omitempty"`
}

func normalizeLayoutCodeList(raw []string) []string {
	if len(raw) == 0 {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, item := range raw {
		code := strings.ToUpper(strings.TrimSpace(item))
		if code == "" || seen[code] {
			continue
		}
		seen[code] = true
		out = append(out, code)
	}
	return out
}

func normalizeLayoutSequence(raw []string) []string {
	if len(raw) == 0 {
		return nil
	}
	var out []string
	for _, item := range raw {
		code := strings.ToUpper(strings.TrimSpace(item))
		if code == "" {
			continue
		}
		out = append(out, code)
		if len(out) >= 40 {
			break
		}
	}
	return out
}

// NormalizeCustomLayoutStrategy returns a clean normalized copy (or nil if input is nil).
func NormalizeCustomLayoutStrategy(cs *CustomLayoutStrategy) *CustomLayoutStrategy {
	if cs == nil {
		return nil
	}
	mode := strings.ToLower(strings.TrimSpace(cs.Mode))
	switch mode {
	case CustomLayoutModePool, CustomLayoutModeSlots, CustomLayoutModeSequence:
	default:
		mode = CustomLayoutModePool
	}
	overflow := strings.ToLower(strings.TrimSpace(cs.Overflow))
	switch overflow {
	case CustomLayoutOverflowPinEndingLoop, CustomLayoutOverflowLoop, CustomLayoutOverflowAIPool:
	default:
		overflow = CustomLayoutOverflowPinEndingLoop
	}
	note := strings.TrimSpace(cs.PromptNote)
	if runes := []rune(note); len(runes) > 300 {
		note = string(runes[:300])
	}
	return &CustomLayoutStrategy{
		Mode:        mode,
		Pool:        normalizeLayoutCodeList(cs.Pool),
		Exclude:     normalizeLayoutCodeList(cs.Exclude),
		AvoidRepeat: cs.AvoidRepeat,
		PromptNote:  note,
		Slots: CustomLayoutSlots{
			Opening: normalizeLayoutCodeList(cs.Slots.Opening),
			Hook:    normalizeLayoutCodeList(cs.Slots.Hook),
			Body:    normalizeLayoutCodeList(cs.Slots.Body),
			Ending:  normalizeLayoutCodeList(cs.Slots.Ending),
		},
		Sequence: normalizeLayoutSequence(cs.Sequence),
		Overflow: overflow,
	}
}

func (cs *CustomLayoutStrategy) Clone() *CustomLayoutStrategy {
	if cs == nil {
		return nil
	}
	return NormalizeCustomLayoutStrategy(cs)
}

func (cs *CustomLayoutStrategy) Fingerprint() string {
	n := NormalizeCustomLayoutStrategy(cs)
	if n == nil {
		return ""
	}
	return fmt.Sprintf("m=%s|p=%s|x=%s|r=%t|o=%s|s=%s/%s/%s/%s|q=%s|n=%s",
		n.Mode,
		strings.Join(n.Pool, ","),
		strings.Join(n.Exclude, ","),
		n.AvoidRepeat,
		n.Overflow,
		strings.Join(n.Slots.Opening, ","),
		strings.Join(n.Slots.Hook, ","),
		strings.Join(n.Slots.Body, ","),
		strings.Join(n.Slots.Ending, ","),
		strings.Join(n.Sequence, ","),
		n.PromptNote,
	)
}

func (cs *CustomLayoutStrategy) isExcluded(code string) bool {
	if cs == nil {
		return false
	}
	return slices.Contains(cs.Exclude, strings.ToUpper(strings.TrimSpace(code)))
}

func filterValidLayouts(codes []string, exclude []string, valid map[string]bool) []string {
	if len(codes) == 0 {
		return nil
	}
	exSet := map[string]bool{}
	for _, x := range exclude {
		exSet[strings.ToUpper(strings.TrimSpace(x))] = true
	}
	var out []string
	seen := map[string]bool{}
	for _, c := range codes {
		u := strings.ToUpper(strings.TrimSpace(c))
		if u == "" || seen[u] || exSet[u] {
			continue
		}
		if len(valid) > 0 && !valid[u] {
			continue
		}
		seen[u] = true
		out = append(out, u)
	}
	return out
}

func filterSequenceLayouts(seq []string, valid map[string]bool) []string {
	if len(seq) == 0 {
		return nil
	}
	var out []string
	for _, c := range seq {
		u := strings.ToUpper(strings.TrimSpace(c))
		if u == "" {
			continue
		}
		if len(valid) > 0 && !valid[u] {
			continue
		}
		out = append(out, u)
	}
	return out
}

func allAvailableFallbackLayouts(exclude []string, valid map[string]bool) []string {
	exSet := map[string]bool{}
	for _, x := range exclude {
		exSet[strings.ToUpper(strings.TrimSpace(x))] = true
	}
	var out []string
	if len(valid) > 0 {
		for code, ok := range valid {
			if ok && !exSet[code] && code != "SC-001" {
				out = append(out, code)
			}
		}
		sort.Strings(out)
	}
	if len(out) == 0 {
		for _, c := range []string{"SB-006", "SB-003", "SB-007", "SB-002", "SB-005", "SC-008", "SC-005", "SC-024"} {
			if !exSet[c] {
				out = append(out, c)
			}
		}
	}
	return out
}

// SlotKeyForSlide returns the narrative slot name for a slide index within a sequence of length total.
func (cs *CustomLayoutStrategy) SlotKeyForSlide(idx, total int) string {
	switch {
	case idx <= 0:
		return "opening"
	case total >= 2 && idx >= total-1:
		return "ending"
	case idx == 1 || idx == 2:
		return "hook"
	default:
		return "body"
	}
}

func slotDisplayLabel(slotKey string) string {
	switch slotKey {
	case "opening":
		return "P1 开场"
	case "hook":
		return "P2~P3 留人区"
	case "ending":
		return "尾页断章"
	default:
		return "中段常规页"
	}
}

// SequenceLayoutForSlide returns the exact layout assigned by sequence mode,
// or "" if overflow is ai_pool and idx is beyond the configured sequence.
func (cs *CustomLayoutStrategy) SequenceLayoutForSlide(idx, total int, valid map[string]bool) string {
	if cs == nil {
		return ""
	}
	seq := filterSequenceLayouts(cs.Sequence, valid)
	if len(seq) == 0 {
		return ""
	}
	if idx < 0 {
		idx = 0
	}
	switch cs.Overflow {
	case CustomLayoutOverflowLoop:
		return seq[idx%len(seq)]
	case CustomLayoutOverflowAIPool:
		if idx < len(seq) {
			return seq[idx]
		}
		return ""
	default: // pin_ending_loop
		if len(seq) == 1 {
			return seq[0]
		}
		if total >= 2 && idx >= total-1 {
			return seq[len(seq)-1]
		}
		if idx < len(seq)-1 {
			return seq[idx]
		}
		body := seq[:len(seq)-1]
		return body[idx%len(body)]
	}
}

// AllowedForSlide returns the deduplicated, valid, non-excluded layout codes allowed for slide idx.
func (cs *CustomLayoutStrategy) AllowedForSlide(idx, total int, valid map[string]bool) []string {
	n := NormalizeCustomLayoutStrategy(cs)
	if n == nil {
		return nil
	}
	if n.Mode == CustomLayoutModeSequence {
		if pinned := n.SequenceLayoutForSlide(idx, total, valid); pinned != "" {
			return []string{pinned}
		}
	}
	var base []string
	if n.Mode == CustomLayoutModeSlots {
		switch n.SlotKeyForSlide(idx, total) {
		case "opening":
			base = n.Slots.Opening
		case "hook":
			base = n.Slots.Hook
		case "ending":
			base = n.Slots.Ending
		default:
			base = n.Slots.Body
		}
	}
	if len(base) > 0 {
		if filtered := filterValidLayouts(base, n.Exclude, valid); len(filtered) > 0 {
			return filtered
		}
	}
	if filtered := filterValidLayouts(n.Pool, n.Exclude, valid); len(filtered) > 0 {
		return filtered
	}
	if n.Mode == CustomLayoutModeSequence {
		if seq := filterSequenceLayouts(n.Sequence, valid); len(seq) > 0 {
			if filtered := filterValidLayouts(seq, n.Exclude, valid); len(filtered) > 0 {
				return filtered
			}
		}
	}
	return allAvailableFallbackLayouts(n.Exclude, valid)
}

// ResolveForSlide enforces the custom strategy for one slide, guaranteeing the
// returned code belongs to AllowedForSlide and avoiding adjacent repeats when requested.
func (cs *CustomLayoutStrategy) ResolveForSlide(raw string, idx, total int, prev string, valid map[string]bool) string {
	n := NormalizeCustomLayoutStrategy(cs)
	if n == nil {
		return ""
	}
	if n.Mode == CustomLayoutModeSequence {
		if pinned := n.SequenceLayoutForSlide(idx, total, valid); pinned != "" {
			return pinned
		}
	}
	allowed := n.AllowedForSlide(idx, total, valid)
	if len(allowed) == 0 {
		return ""
	}
	uRaw := strings.ToUpper(strings.TrimSpace(raw))
	uPrev := strings.ToUpper(strings.TrimSpace(prev))
	picked := ""
	if slices.Contains(allowed, uRaw) {
		picked = uRaw
	} else {
		picked = allowed[idx%len(allowed)]
	}
	if n.AvoidRepeat && len(allowed) >= 2 && uPrev != "" && picked == uPrev {
		start := slices.Index(allowed, picked)
		for step := 1; step < len(allowed); step++ {
			cand := allowed[(start+step)%len(allowed)]
			if cand != uPrev {
				picked = cand
				break
			}
		}
	}
	return picked
}

// applyCustomLayoutsToSlides enforces the custom layout strategy deterministically
// across a full planned episode while keeping cover/visualKind semantics coherent.
func applyCustomLayoutsToSlides(slides []BatchSlidePlan, cs *CustomLayoutStrategy, valid map[string]bool) {
	n := NormalizeCustomLayoutStrategy(cs)
	if n == nil || len(slides) == 0 {
		return
	}
	total := len(slides)
	prev := ""
	for i := range slides {
		sl := &slides[i]
		chosen := n.ResolveForSlide(sl.Layout, i, total, prev, valid)
		if chosen == "" {
			continue
		}
		setScriptLayout(sl, chosen)
		// Preserve cover role only when the user explicitly chose SC-001 on page 1.
		if i == 0 && chosen == "SC-001" {
			sl.Role = "cover"
			sl.VisualKind = "cover"
		}
		prev = chosen
	}
}

func formatLayoutChoices(codes []string, names map[string]string) string {
	const maxShow = 24
	show := codes
	suffix := ""
	if len(show) > maxShow {
		suffix = fmt.Sprintf(" 等共 %d 种", len(codes))
		show = show[:maxShow]
	}
	parts := make([]string, 0, len(show))
	for _, c := range show {
		if nm := strings.TrimSpace(names[c]); nm != "" {
			parts = append(parts, c+"（"+nm+"）")
		} else {
			parts = append(parts, c)
		}
	}
	return strings.Join(parts, "、") + suffix
}

func customLayoutGuide(cs *CustomLayoutStrategy, names map[string]string, valid map[string]bool) string {
	n := NormalizeCustomLayoutStrategy(cs)
	if n == nil {
		return ""
	}
	var b strings.Builder
	switch n.Mode {
	case CustomLayoutModeSequence:
		b.WriteString("图型编排策略为「自定义固定序列」：\n")
		seq := filterSequenceLayouts(n.Sequence, valid)
		if len(seq) > 0 {
			b.WriteString("- 预设序列：" + formatLayoutChoices(seq, names) + "\n")
		}
		switch n.Overflow {
		case CustomLayoutOverflowLoop:
			b.WriteString("- 页数超出序列时整体循环复用。")
		case CustomLayoutOverflowAIPool:
			b.WriteString("- 超出序列的页面请从以下候选池择优：" + formatLayoutChoices(n.AllowedForSlide(len(seq), len(seq)+2, valid), names) + "。")
		default:
			b.WriteString("- 页数超出序列时尾页固定为序列最后一张，中间页循环前段序列。")
		}
		b.WriteString("\n- 最终 layout 将由程序严格按序列锁定，请重点配合每页图型节奏安排内容与在场资产。")
	case CustomLayoutModeSlots:
		b.WriteString("图型编排策略为「自定义幕位规则」（请严格在对应幕位候选图型内选择）：\n")
		for _, pair := range []struct {
			idx, total int
			key        string
		}{
			{0, 6, "opening"},
			{1, 6, "hook"},
			{3, 6, "body"},
			{5, 6, "ending"},
		} {
			allowed := n.AllowedForSlide(pair.idx, pair.total, valid)
			b.WriteString(fmt.Sprintf("- %s：%s\n", slotDisplayLabel(pair.key), formatLayoutChoices(allowed, names)))
		}
	default:
		allowed := n.AllowedForSlide(0, 6, valid)
		b.WriteString("图型编排策略为「自定义图型池」：\n")
		b.WriteString("- 仅允许使用以下图型：" + formatLayoutChoices(allowed, names) + "\n")
	}
	if len(n.Exclude) > 0 && n.Mode != CustomLayoutModeSequence {
		b.WriteString("\n- 严禁使用以下图型：" + strings.Join(n.Exclude, "、"))
	}
	if n.AvoidRepeat && n.Mode != CustomLayoutModeSequence {
		b.WriteString("\n- 尽量避免相邻两页使用同一个图型。")
	}
	if n.PromptNote != "" {
		b.WriteString("\n- 用户节奏偏好：" + n.PromptNote)
	}
	return b.String()
}

func customLayoutSlotGuide(cs *CustomLayoutStrategy, idx, total int, names map[string]string, valid map[string]bool) string {
	n := NormalizeCustomLayoutStrategy(cs)
	if n == nil {
		return ""
	}
	allowed := n.AllowedForSlide(idx, total, valid)
	var b strings.Builder
	if len(allowed) == 1 {
		b.WriteString(fmt.Sprintf("本镜（P%d/%d · %s）按自定义编排固定使用图型 %s。", idx+1, total, slotDisplayLabel(n.SlotKeyForSlide(idx, total)), formatLayoutChoices(allowed, names)))
	} else {
		b.WriteString(fmt.Sprintf("本镜（P%d/%d · %s）按自定义编排仅允许从以下图型中选择：%s。", idx+1, total, slotDisplayLabel(n.SlotKeyForSlide(idx, total)), formatLayoutChoices(allowed, names)))
	}
	if n.AvoidRepeat && len(allowed) >= 2 {
		b.WriteString(" 避免与紧邻页使用同一图型。")
	}
	if n.PromptNote != "" {
		b.WriteString(" 用户节奏偏好：" + n.PromptNote)
	}
	return b.String()
}

func (r *XHSBatchRunner) layoutNameMap() map[string]string {
	out := map[string]string{}
	if p := resources.Current(); p != nil {
		for _, l := range p.Layouts {
			code := strings.ToUpper(strings.TrimSpace(l.ID))
			if code != "" {
				out[code] = firstStr(strings.TrimSpace(l.Name), strings.TrimSpace(l.Category))
			}
		}
	}
	if r != nil && r.s != nil {
		_, custom := r.s.customResources()
		for _, l := range custom {
			code := strings.ToUpper(strings.TrimSpace(l.ID))
			if code != "" {
				out[code] = strings.TrimSpace(l.Name)
			}
		}
	}
	return out
}

// ---------- User-Saved Custom Layout Strategy Presets CRUD ----------

func (s *Server) loadLayoutStrategyPresets() ([]CustomLayoutStrategyPreset, error) {
	var list []CustomLayoutStrategyPreset
	if err := s.DB.GetKV(customLayoutPresetsKVKey, &list); err != nil {
		return []CustomLayoutStrategyPreset{}, nil
	}
	out := make([]CustomLayoutStrategyPreset, 0, len(list))
	for _, p := range list {
		if strings.TrimSpace(p.ID) == "" || strings.TrimSpace(p.Name) == "" || p.Strategy == nil {
			continue
		}
		p.Strategy = NormalizeCustomLayoutStrategy(p.Strategy)
		out = append(out, p)
	}
	return out, nil
}

func (s *Server) saveLayoutStrategyPresets(list []CustomLayoutStrategyPreset) error {
	return s.DB.SetKV(customLayoutPresetsKVKey, list)
}

func (s *Server) listLayoutStrategies(w http.ResponseWriter, r *http.Request) (any, error) {
	list, err := s.loadLayoutStrategyPresets()
	if err != nil {
		return nil, err
	}
	return map[string]any{"strategies": list}, nil
}

func (s *Server) upsertLayoutStrategy(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		ID          string                `json:"id"`
		Name        string                `json:"name"`
		Description string                `json:"description"`
		Strategy    *CustomLayoutStrategy `json:"strategy"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return nil, bad("请填写策略名称")
	}
	if runes := []rune(name); len(runes) > 40 {
		name = string(runes[:40])
	}
	if req.Strategy == nil {
		return nil, bad("缺少图型编排策略内容")
	}
	norm := NormalizeCustomLayoutStrategy(req.Strategy)
	desc := strings.TrimSpace(req.Description)
	if runes := []rune(desc); len(runes) > 160 {
		desc = string(runes[:160])
	}
	list, err := s.loadLayoutStrategyPresets()
	if err != nil {
		return nil, err
	}
	now := time.Now().Format(time.RFC3339)
	id := strings.TrimSpace(req.ID)
	var saved CustomLayoutStrategyPreset
	updated := false
	if id != "" {
		for i := range list {
			if list[i].ID == id {
				list[i].Name = name
				list[i].Description = desc
				list[i].Strategy = norm
				list[i].UpdatedAt = now
				saved = list[i]
				updated = true
				break
			}
		}
	}
	if !updated {
		if id == "" {
			id = "ls_" + newShortID()
		}
		saved = CustomLayoutStrategyPreset{
			ID:          id,
			Name:        name,
			Description: desc,
			Strategy:    norm,
			CreatedAt:   now,
			UpdatedAt:   now,
		}
		list = append([]CustomLayoutStrategyPreset{saved}, list...)
	}
	if err := s.saveLayoutStrategyPresets(list); err != nil {
		return nil, err
	}
	return map[string]any{"strategy": saved, "strategies": list}, nil
}

func (s *Server) deleteLayoutStrategy(w http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		return nil, bad("缺少策略 ID")
	}
	list, err := s.loadLayoutStrategyPresets()
	if err != nil {
		return nil, err
	}
	out := make([]CustomLayoutStrategyPreset, 0, len(list))
	found := false
	for _, p := range list {
		if p.ID == id {
			found = true
			continue
		}
		out = append(out, p)
	}
	if !found {
		return nil, notFound("策略不存在")
	}
	if err := s.saveLayoutStrategyPresets(out); err != nil {
		return nil, err
	}
	return map[string]any{"deleted": true, "id": id, "strategies": out}, nil
}
