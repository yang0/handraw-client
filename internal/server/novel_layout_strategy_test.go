package server

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yang0/handraw-client/internal/resources"
)

func TestCustomLayoutStrategyPoolSlotsAndSequence(t *testing.T) {
	valid := map[string]bool{
		"SB-002": true, "SB-003": true, "SB-005": true, "SB-006": true,
		"SC-001": true, "SC-008": true, "IG-002": true,
	}

	// 1. Pool mode: clamps out-of-pool, enforces exclude, honors avoidRepeat.
	pool := NormalizeCustomLayoutStrategy(&CustomLayoutStrategy{
		Mode:        "pool",
		Pool:        []string{"sb-006", "SB-003", "SB-002", "SB-006", "DELETED-99"},
		Exclude:     []string{"sb-002"},
		AvoidRepeat: true,
		PromptNote:  "冲突页多用爆发格",
	})
	if got := strings.Join(pool.Pool, ","); got != "SB-006,SB-003,SB-002,DELETED-99" {
		t.Fatalf("unexpected normalized pool: %s", got)
	}
	if p := pool.ResolveForSlide("IG-002", 0, 4, "", valid); p != "SB-006" {
		t.Fatalf("expected out-of-pool clamped to SB-006, got %q", p)
	}
	if p := pool.ResolveForSlide("SB-002", 0, 4, "", valid); p != "SB-006" {
		t.Fatalf("expected excluded SB-002 clamped, got %q", p)
	}
	if p := pool.ResolveForSlide("SB-006", 1, 4, "SB-006", valid); p != "SB-003" {
		t.Fatalf("expected avoidRepeat to switch to SB-003, got %q", p)
	}
	guide := customLayoutGuide(pool, map[string]string{"SB-006": "中央大格"}, valid)
	if !strings.Contains(guide, "SB-006（中央大格）") || !strings.Contains(guide, "冲突页多用爆发格") || strings.Contains(guide, "DELETED-99") {
		t.Fatalf("unexpected pool guide: %s", guide)
	}

	// 2. Slots mode: opening/hook/body/ending and empty slot fallback to default pool.
	slots := NormalizeCustomLayoutStrategy(&CustomLayoutStrategy{
		Mode: "slots",
		Pool: []string{"SB-003", "SC-008"},
		Slots: CustomLayoutSlots{
			Opening: []string{"SC-001"},
			Ending:  []string{"SB-005"},
		},
	})
	slides := make([]BatchSlidePlan, 5)
	for i := range slides {
		slides[i] = BatchSlidePlan{Index: i, Role: "body", Layout: "IG-002"}
	}
	applyCustomLayoutsToSlides(slides, slots, valid)
	if slides[0].Layout != "SC-001" || slides[0].Role != "cover" {
		t.Fatalf("expected opening SC-001 with cover role, got %+v", slides[0])
	}
	if slides[1].Layout != "SC-008" && slides[1].Layout != "SB-003" {
		t.Fatalf("expected hook to inherit default pool, got %q", slides[1].Layout)
	}
	if slides[4].Layout != "SB-005" {
		t.Fatalf("expected ending SB-005, got %q", slides[4].Layout)
	}

	// 3. Sequence mode: pin_ending_loop, loop, ai_pool.
	seq := NormalizeCustomLayoutStrategy(&CustomLayoutStrategy{
		Mode:     "sequence",
		Pool:     []string{"SC-008"},
		Sequence: []string{"SB-006", "SB-003", "DELETED-1", "SB-005"},
		Overflow: "pin_ending_loop",
	})
	gotPin := make([]string, 6)
	for i := range gotPin {
		gotPin[i] = seq.ResolveForSlide("IG-002", i, 6, "", valid)
	}
	if strings.Join(gotPin, ",") != "SB-006,SB-003,SB-006,SB-003,SB-006,SB-005" {
		t.Fatalf("unexpected pin_ending_loop: %v", gotPin)
	}
	seq.Overflow = "loop"
	if got := seq.ResolveForSlide("IG-002", 3, 6, "", valid); got != "SB-006" {
		t.Fatalf("expected loop index 3 -> SB-006, got %q", got)
	}
	seq.Overflow = "ai_pool"
	if got := seq.ResolveForSlide("IG-002", 4, 6, "", valid); got != "SC-008" {
		t.Fatalf("expected ai_pool overflow to clamp to pool SC-008, got %q", got)
	}
	if sg := customLayoutSlotGuide(seq, 0, 6, map[string]string{"SB-006": "爆发"}, valid); !strings.Contains(sg, "固定使用图型 SB-006（爆发）") {
		t.Fatalf("unexpected slot guide: %s", sg)
	}
}

func TestCustomLayoutStrategyPlanningIntegration(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	layouts := `[
		{"id":"SB-002","category":"comic-storyboard","name":"四格"},
		{"id":"SB-005","category":"comic-storyboard","name":"收尾"},
		{"id":"SB-006","category":"comic-storyboard","name":"中央大格"},
		{"id":"SC-008","category":"social-card","name":"留白卡"}
	]`
	if err := os.WriteFile(filepath.Join(srv.PackDir, "references", "layouts.json"), []byte(layouts), 0644); err != nil {
		t.Fatal(err)
	}
	pack, err := resources.Load(srv.PackDir)
	if err != nil {
		t.Fatal(err)
	}
	resources.SetCurrent(pack)
	setupMockOpenAIForBatch(t)
	r := srv.xhsBatch()

	doc := XHSBatchDoc{
		ID:             "batch_custom_layout",
		WorkflowKind:   WorkflowKindNovelPromo,
		FormatStrategy: FormatStrategyCustom,
		CustomLayoutStrategy: &CustomLayoutStrategy{
			Mode:        "slots",
			Pool:        []string{"SC-008"},
			AvoidRepeat: true,
			Slots: CustomLayoutSlots{
				Opening: []string{"SB-006"},
				Ending:  []string{"SB-005"},
			},
		},
		VisualConfig: BatchVisualConfig{Style1: "FA-002", ModelRef: "mockxhs:img-1"},
		CopyConfig:   BatchCopyConfig{Platform: "xiaohongshu", ModelRef: "mockxhs:txt-1"},
		NovelBible: NormalizeNovelBible(&NovelBible{
			Characters: []NovelCharacter{{ID: "lin", Name: "林遥", Appearance: "浅色风衣"}},
		}),
		Items: []BatchTopicItem{{
			ID:            "ep",
			Topic:         "大厅风波",
			SourceExcerpt: letteringFixture,
			Enabled:       true,
			ImageCount:    2,
		}},
	}
	planned, _, _, err := r.planNovelPromoSlides(context.Background(), &doc, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(planned) != 2 || planned[0].Layout != "SB-006" || planned[1].Layout != "SB-005" {
		t.Fatalf("expected custom slots [SB-006, SB-005], got %+v", planned)
	}
	doc.Items[0].PlanSlides = planned
	doc.CustomLayoutStrategy = &CustomLayoutStrategy{
		Mode:     "sequence",
		Sequence: []string{"SC-008", "SB-005"},
		Overflow: "loop",
	}
	replanned, err := r.planSingleNovelPromoSlide(context.Background(), &doc, 0, 0, PlanSingleSlideOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if replanned.Layout != "SC-008" {
		t.Fatalf("expected replanned P1 locked to SC-008, got %q", replanned.Layout)
	}
}

func TestLayoutStrategyPresetCRUDAPI(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	h := srv.Handler()

	// Empty list initially.
	rr := doReq(t, h, srv.Token, http.MethodGet, "/api/mine/layout-strategies", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("list status=%d body=%s", rr.Code, rr.Body.String())
	}

	// Create validation: empty name rejected.
	rrBad := doReq(t, h, srv.Token, http.MethodPost, "/api/mine/layout-strategies", map[string]any{
		"name":     "  ",
		"strategy": map[string]any{"mode": "pool", "pool": []string{"SB-006"}},
	})
	if rrBad.Code == http.StatusOK {
		t.Fatalf("expected empty name rejected, got 200")
	}

	// Create preset.
	rrCreate := doReq(t, h, srv.Token, http.MethodPost, "/api/mine/layout-strategies", map[string]any{
		"name":        "快节奏爽文 6 页",
		"description": "开场爆发，中段穿插留白卡",
		"strategy": map[string]any{
			"mode":     "sequence",
			"sequence": []string{"sb-006", "sb-003", "sc-008", "sb-005"},
			"overflow": "pin_ending_loop",
		},
	})
	if rrCreate.Code != http.StatusOK {
		t.Fatalf("create status=%d body=%s", rrCreate.Code, rrCreate.Body.String())
	}
	var created struct {
		Strategy   CustomLayoutStrategyPreset   `json:"strategy"`
		Strategies []CustomLayoutStrategyPreset `json:"strategies"`
	}
	if err := json.Unmarshal(rrCreate.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.Strategy.ID == "" || len(created.Strategies) != 1 || created.Strategy.Strategy.Sequence[0] != "SB-006" {
		t.Fatalf("unexpected created preset: %+v", created)
	}

	// Update existing preset.
	rrUpd := doReq(t, h, srv.Token, http.MethodPost, "/api/mine/layout-strategies", map[string]any{
		"id":       created.Strategy.ID,
		"name":     "快节奏爽文（修订版）",
		"strategy": map[string]any{"mode": "pool", "pool": []string{"SB-006", "SC-008"}, "avoidRepeat": true},
	})
	if rrUpd.Code != http.StatusOK {
		t.Fatalf("update status=%d body=%s", rrUpd.Code, rrUpd.Body.String())
	}

	// Delete preset.
	rrDel := doReq(t, h, srv.Token, http.MethodDelete, "/api/mine/layout-strategies/"+created.Strategy.ID, nil)
	if rrDel.Code != http.StatusOK {
		t.Fatalf("delete status=%d body=%s", rrDel.Code, rrDel.Body.String())
	}

	// Deleting again returns 404.
	rr404 := doReq(t, h, srv.Token, http.MethodDelete, "/api/mine/layout-strategies/"+created.Strategy.ID, nil)
	if rr404.Code != http.StatusNotFound {
		t.Fatalf("expected 404 on second delete, got %d body=%s", rr404.Code, rr404.Body.String())
	}
}
