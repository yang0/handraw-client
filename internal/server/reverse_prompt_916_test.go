package server

import (
	"encoding/json"
	"image/color"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yang0/handraw-client/internal/jobs"
	"github.com/yang0/handraw-client/internal/prompt"
	"github.com/yang0/handraw-client/internal/resources"
)

func TestCompileNoRefRecreationPromptTopologies_916(t *testing.T) {
	// 1. 2-panel top/bottom (上下两宫格)
	zhTB, enTB := CompileNoRefRecreationPrompt(VisualTopologySpec{
		Topology: &VisualTopology{
			Kind:        "split_2_tb",
			PanelCount:  2,
			SplitRatio:  "上50% : 下50%",
			Divider:     "8px纯白水平分隔带",
			OuterFrame:  "四周柔和留白",
			AspectRatio: "3:4",
		},
		HeaderText: "早起前后对比",
		Panels: []VisualPanelSpec{
			{Index: 1, Slot: "上格", ShotScale: "平视中景", Subject: "短发女孩睡眼惺忪坐在床边打哈欠", EnvLighting: "清晨冷灰微光卧室", Text: "7:00 闹钟响了", TextPlacement: "左上角手写黑字"},
			{Index: 2, Slot: "下格", ShotScale: "平视中景", Subject: "同一短发女孩微笑端着热咖啡坐在阳光书桌前", EnvLighting: "金色朝阳窗光", Text: "7:20 元气满满", TextPlacement: "右下角手写黑字"},
		},
		StyleFingerprint: &VisualStyleFingerprint{
			PrimaryMedium:     "彩铅水彩手绘插画",
			LineAndEdge:       "细暖棕钢笔轮廓线",
			ColorGrammar:      "米白背景占55%、暖杏黄25%、浅灰蓝20%",
			ShadingAndTexture: "轻柔水彩晕染与细纸纹",
		},
	}, "", "", "3:4")
	if !strings.HasPrefix(zhTB, "上下两宫格") {
		t.Fatalf("expected split_2_tb zh prompt to start with 上下两宫格, got: %s", zhTB)
	}
	for _, want := range []string{"3:4画幅", "严格划分为 2 个独立画格", "上50% : 下50%", "8px纯白水平分隔带", "“早起前后对比”", "【第1格 · 上格】", "“7:00 闹钟响了”", "【第2格 · 下格】", "“7:20 元气满满”", "彩铅水彩手绘插画", "严禁将多格合并为单一连续场景"} {
		if !strings.Contains(zhTB, want) {
			t.Fatalf("split_2_tb zh prompt missing %q:\n%s", want, zhTB)
		}
	}
	if !strings.HasPrefix(enTB, "2-panel vertical split-screen") || !strings.Contains(enTB, "[Panel 1 - 上格]") || !strings.Contains(enTB, "[Panel 2 - 下格]") || !strings.Contains(enTB, "never merge panels") {
		t.Fatalf("unexpected split_2_tb en prompt:\n%s", enTB)
	}

	// 2. 2-panel left/right (左右两宫格)
	zhLR, enLR := CompileNoRefRecreationPrompt(VisualTopologySpec{
		Topology: &VisualTopology{Kind: "split_2_lr", PanelCount: 2, AspectRatio: "16:9"},
		Panels: []VisualPanelSpec{
			{Index: 1, Subject: "杂乱堆满纸张的办公桌", Text: "整理前"},
			{Index: 2, Subject: "整洁极简摆着绿植的木质书桌", Text: "整理后"},
		},
	}, "扁平手绘风", "", "16:9")
	if !strings.HasPrefix(zhLR, "左右两宫格") || !strings.Contains(zhLR, "【第1格 · 左格】") || !strings.Contains(zhLR, "【第2格 · 右格】") || !strings.Contains(zhLR, "严禁将多格合并") {
		t.Fatalf("unexpected split_2_lr zh prompt:\n%s", zhLR)
	}
	if !strings.HasPrefix(enLR, "2-panel horizontal split-screen") {
		t.Fatalf("unexpected split_2_lr en prompt:\n%s", enLR)
	}

	// 3. 2x2 4-panel grid (四宫格)
	zhQuad, _ := CompileNoRefRecreationPrompt(VisualTopologySpec{
		Topology: &VisualTopology{Kind: "grid_2x2", PanelCount: 4, AspectRatio: "1:1"},
		Panels: []VisualPanelSpec{
			{Index: 1, Subject: "春天樱花树下的橘猫"},
			{Index: 2, Subject: "夏天吃西瓜的橘猫"},
			{Index: 3, Subject: "秋天踩落叶的橘猫"},
			{Index: 4, Subject: "冬天烤火炉的橘猫"},
		},
	}, "治愈绘本风", "", "1:1")
	for _, want := range []string{"四宫格", "严格划分为 4 个独立画格", "【第1格 · 左上格】", "【第2格 · 右上格】", "【第3格 · 左下格】", "【第4格 · 右下格】", "严禁将多格合并"} {
		if !strings.Contains(zhQuad, want) {
			t.Fatalf("grid_2x2 prompt missing %q:\n%s", want, zhQuad)
		}
	}

	// 4. Single full-frame image (单幅整图)
	zhSingle, enSingle := CompileNoRefRecreationPrompt(VisualTopologySpec{
		Topology:        &VisualTopology{Kind: "single", PanelCount: 1, AspectRatio: "3:4"},
		SubjectFallback: "窗边木桌上一杯冒着热气的拿铁咖啡",
		CopyFallback:    "早安咖啡",
	}, "柔和手绘插画", "", "3:4")
	if !strings.HasPrefix(zhSingle, "单幅整图") || strings.Contains(zhSingle, "严禁将多格合并") || !strings.Contains(zhSingle, "“早安咖啡”") {
		t.Fatalf("unexpected single zh prompt:\n%s", zhSingle)
	}
	if !strings.HasPrefix(enSingle, "Single full-frame composition") {
		t.Fatalf("unexpected single en prompt:\n%s", enSingle)
	}
}

func TestRemixPlanPromptRecreateTwoPanelGrid_916(t *testing.T) {
	var nextReply string
	var sawUserPrompt string
	fakeLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		rawBody, _ := json.Marshal(body)
		sawUserPrompt = string(rawBody)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": nextReply}}},
		})
	}))
	defer fakeLLM.Close()

	srv, cancel := setupTestServer(t, "http://127.0.0.1:1")
	defer cancel()
	h := srv.Handler()

	if rr := doReq(t, h, srv.Token, http.MethodPost, "/api/providers", map[string]any{
		"id":      "mock-vis-916",
		"name":    "Mock Vision",
		"kind":    "openai",
		"baseUrl": fakeLLM.URL,
		"apiKey":  "sk-mock-916",
		"enabled": true,
		"models":  []map[string]any{{"id": "gpt-4o", "name": "GPT-4o", "type": "text", "supportsVision": true}},
	}); rr.Code != 200 {
		t.Fatalf("save provider failed: %d %s", rr.Code, rr.Body.String())
	}

	imgPath := filepath.Join(t.TempDir(), "two_panel.png")
	writeTestPNGFile(t, imgPath, 300, 400, color.RGBA{220, 180, 140, 255})

	nextReply = `{
		"observations": [{
			"index": 1,
			"mainSubject": "上下两宫格对比漫画：上格女孩在雨中打伞，下格女孩在晴天微笑",
			"visibleText": "雨天 / 晴天",
			"palette": ["浅米白", "雾蓝", "暖黄"],
			"detectedCharacters": ["短发黄雨衣女孩"],
			"styleCues": ["水彩手绘", "细钢笔线"],
			"topology": {"kind": "split_2_tb", "panelCount": 2, "splitRatio": "上50% : 下50%", "divider": "纯白水平粗分隔带", "outerFrame": "四周细白边", "aspectRatio": "3:4"}
		}],
		"summary": "识别为上下两宫格情绪对比图，已按无图参纯词复刻拆解双格结构",
		"styleName": "清新水彩钢笔绘本风",
		"style": "细腻钢笔轮廓配通透水彩晕染，浅米白底色，雾蓝与暖黄情绪冷暖对比",
		"characters": [],
		"pages": [{
			"title": "晴雨两宫格",
			"subject": "上下两宫格对比：上格雨中打伞女孩，下格晴天收伞微笑女孩",
			"copy": "雨天\n晴天",
			"cast": [],
			"topology": {"kind": "split_2_tb", "panelCount": 2, "splitRatio": "上50% : 下50%", "divider": "纯白水平粗分隔带", "outerFrame": "四周细白边", "aspectRatio": "3:4"},
			"headerText": "心情晴雨表",
			"panels": [
				{"index": 1, "slot": "上格", "shotScale": "平视中景", "subject": "短发女孩穿鹅黄雨衣撑透明伞站在灰蓝细雨街道", "envLighting": "阴雨冷蓝漫射光", "text": "雨天也要慢慢走", "textPlacement": "左上角手写圆体"},
				{"index": 2, "slot": "下格", "shotScale": "平视中景", "subject": "同一短发女孩收起雨伞抬头迎向阳光露出舒展微笑", "envLighting": "温暖晴朗金色侧逆光", "text": "转角总会放晴", "textPlacement": "右下角手写圆体"}
			]
		}],
		"title": "阴天也会放晴的秘密",
		"content": "上下两格情绪对照，记录治愈瞬间。",
		"tags": ["治愈漫画", "两宫格"]
	}`

	rr := doReq(t, h, srv.Token, http.MethodPost, "/api/remix/plan", map[string]any{
		"paths":        []string{imgPath},
		"fidelityMode": "prompt_recreate",
		"count":        1,
		"modelRef":     "mock-vis-916:gpt-4o",
	})
	if rr.Code != 200 {
		t.Fatalf("POST /api/remix/plan prompt_recreate failed: %d %s", rr.Code, rr.Body.String())
	}
	if !strings.Contains(sawUserPrompt, "实测原图画幅比例") || !strings.Contains(sawUserPrompt, "split_2_tb") {
		t.Fatalf("expected VLM prompt to inject ground-truth aspect ratio & topology instructions")
	}

	var plan visualRemixPlan
	if err := json.Unmarshal(rr.Body.Bytes(), &plan); err != nil {
		t.Fatal(err)
	}
	if plan.FidelityMode != "prompt_recreate" || !plan.PreserveLayout || plan.Exact {
		t.Fatalf("unexpected plan metadata: fm=%q preserveLayout=%v exact=%v", plan.FidelityMode, plan.PreserveLayout, plan.Exact)
	}
	if len(plan.Observations) != 1 || plan.Observations[0].Topology == nil || plan.Observations[0].Topology.PanelCount != 2 || plan.Observations[0].Topology.Label != "上下两宫格" {
		t.Fatalf("expected observation topology panelCount=2 label=上下两宫格, got %+v", plan.Observations)
	}
	if len(plan.Pages) != 1 {
		t.Fatalf("expected 1 page, got %d", len(plan.Pages))
	}
	pg := plan.Pages[0]
	if pg.RefMode != "text_only" {
		t.Fatalf("expected prompt_recreate refMode=text_only, got %q", pg.RefMode)
	}
	if pg.Topology == nil || pg.Topology.Kind != "split_2_tb" || pg.Topology.PanelCount != 2 || pg.Topology.Label != "上下两宫格" {
		t.Fatalf("unexpected page topology: %+v", pg.Topology)
	}
	if len(pg.Panels) != 2 || pg.Panels[0].Text != "雨天也要慢慢走" || pg.Panels[1].Text != "转角总会放晴" {
		t.Fatalf("unexpected page panels: %+v", pg.Panels)
	}
	if !strings.HasPrefix(pg.CompiledPrompt, "上下两宫格") || !strings.Contains(pg.CompiledPrompt, "【第1格 · 上格】") || !strings.Contains(pg.CompiledPrompt, "【第2格 · 下格】") || !strings.Contains(pg.CompiledPrompt, "严禁将多格合并") {
		t.Fatalf("unexpected compiledPrompt:\n%s", pg.CompiledPrompt)
	}
	if pg.CompiledPromptEn == "" {
		t.Fatal("expected non-empty compiledPromptEn")
	}

	// Refine keeps topology, updates panel 2 text, and recompiles compiledPrompt cleanly.
	nextReply = `{
		"summary": "已把下格文字改为『阳光正好』",
		"style": "细腻钢笔轮廓配通透水彩晕染，浅米白底色，雾蓝与暖黄情绪冷暖对比",
		"characters": [],
		"pages": [{
			"title": "晴雨两宫格",
			"subject": "上下两宫格对比：上格雨中打伞女孩，下格晴天收伞微笑女孩",
			"copy": "雨天也要慢慢走\n阳光正好",
			"cast": [],
			"topology": {"kind": "split_2_tb", "panelCount": 2, "splitRatio": "上50% : 下50%", "divider": "纯白水平粗分隔带", "outerFrame": "四周细白边", "aspectRatio": "3:4"},
			"headerText": "心情晴雨表",
			"panels": [
				{"index": 1, "slot": "上格", "shotScale": "平视中景", "subject": "短发女孩穿鹅黄雨衣撑透明伞站在灰蓝细雨街道", "envLighting": "阴雨冷蓝漫射光", "text": "雨天也要慢慢走", "textPlacement": "左上角手写圆体"},
				{"index": 2, "slot": "下格", "shotScale": "平视中景", "subject": "同一短发女孩收起雨伞抬头迎向阳光露出舒展微笑", "envLighting": "温暖晴朗金色侧逆光", "text": "阳光正好", "textPlacement": "右下角手写圆体"}
			]
		}],
		"title": "阴天也会放晴的秘密",
		"content": "上下两格情绪对照，记录治愈瞬间。",
		"tags": ["治愈漫画", "两宫格"]
	}`
	rrRef := doReq(t, h, srv.Token, http.MethodPost, "/api/remix/refine", map[string]any{
		"plan":           plan,
		"instruction":    "把下格文字改成『阳光正好』",
		"modelRef":       "mock-vis-916:gpt-4o",
		"preserveLayout": true,
	})
	if rrRef.Code != 200 {
		t.Fatalf("refine failed: %d %s", rrRef.Code, rrRef.Body.String())
	}
	var refined visualRemixPlan
	_ = json.Unmarshal(rrRef.Body.Bytes(), &refined)
	if len(refined.Pages) != 1 || refined.Pages[0].Topology == nil || refined.Pages[0].Topology.PanelCount != 2 || !strings.Contains(refined.Pages[0].CompiledPrompt, "“阳光正好”") {
		t.Fatalf("expected refined page to keep topology and recompile updated panel text, got %+v", refined.Pages)
	}
}

func TestInspirationsReversePromptTwoPanelGrid_916(t *testing.T) {
	fakeLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{
				"message": map[string]any{
					"content": `{
						"topology": {"kind": "split_2_tb", "panelCount": 2, "splitRatio": "上50% : 下50%", "divider": "纯白水平细分隔线", "outerFrame": "留白边距", "aspectRatio": "3:4"},
						"headerText": "周末松弛感",
						"panels": [
							{"index": 1, "slot": "上格", "shotScale": "俯拍近景", "subject": "木桌上刚磨好的手冲咖啡与牛角包", "envLighting": "暖晨斜射光", "text": "慢慢喝咖啡", "textPlacement": "右上角手写体"},
							{"index": 2, "slot": "下格", "shotScale": "中景平视", "subject": "窗边沙发上蜷缩晒太阳的橘猫", "envLighting": "金色午后柔光", "text": "发呆也值得", "textPlacement": "左下角手写体"}
						],
						"styleFingerprint": {"primaryMedium": "暖色调水彩手账插画", "lineAndEdge": "轻柔棕色铅笔线", "colorGrammar": "奶油白60%、焦糖棕25%、暖橘15%", "shadingAndTexture": "细腻冷压水彩纸肌理"},
						"prompt": "raw fallback",
						"promptZh": "raw fallback",
						"editableTemplateZh": "上下两宫格（3:4画幅，纯白水平分隔线）：上格画【替换清晨场景与物体】配字【上格短句】；下格画【替换午后治愈画面】配字【下格短句】；暖色调水彩手账插画。",
						"negativePrompt": "禁止合并为单幅画面，禁止遗漏白色水平分隔线",
						"title": "周末松弛两宫格",
						"ratio": "3:4",
						"style": "暖色调水彩手账插画，轻柔棕色铅笔线",
						"subject": "周末咖啡与晒太阳橘猫两宫格",
						"composition": "上下两宫格等分对比",
						"lighting": "柔和暖晨光与午后金光",
						"text": "慢慢喝咖啡 / 发呆也值得"
					}`,
				},
			}},
		})
	}))
	defer fakeLLM.Close()

	srv, cancel := setupTestServer(t, "http://127.0.0.1:1")
	defer cancel()
	h := srv.Handler()

	if rr := doReq(t, h, srv.Token, http.MethodPost, "/api/providers", map[string]any{
		"id":      "insp-vis-916",
		"name":    "Insp Vision",
		"kind":    "openai",
		"baseUrl": fakeLLM.URL,
		"apiKey":  "sk-insp-916",
		"enabled": true,
		"models":  []map[string]any{{"id": "gpt-4o", "name": "GPT-4o", "type": "text", "supportsVision": true}},
	}); rr.Code != 200 {
		t.Fatalf("save provider failed: %d %s", rr.Code, rr.Body.String())
	}

	imgPath := filepath.Join(t.TempDir(), "insp_2panel.png")
	writeTestPNGFile(t, imgPath, 300, 400, color.RGBA{230, 200, 160, 255})

	rrCreate := doReq(t, h, srv.Token, http.MethodPost, "/api/inspirations", map[string]any{
		"title":     "未命名灵感",
		"imagePath": imgPath,
	})
	if rrCreate.Code != 200 {
		t.Fatalf("create inspiration failed: %d %s", rrCreate.Code, rrCreate.Body.String())
	}
	var created struct {
		Item struct {
			ID string `json:"id"`
		} `json:"item"`
	}
	_ = json.Unmarshal(rrCreate.Body.Bytes(), &created)

	rrRev := doReq(t, h, srv.Token, http.MethodPost, "/api/inspirations/"+created.Item.ID+"/reverse-prompt", map[string]any{"apply": true})
	if rrRev.Code != 200 {
		t.Fatalf("reverse-prompt failed: %d %s", rrRev.Code, rrRev.Body.String())
	}
	var revResp struct {
		OK                 bool              `json:"ok"`
		Topology           *VisualTopology   `json:"topology"`
		Panels             []VisualPanelSpec `json:"panels"`
		EditableTemplateZh string            `json:"editableTemplateZh"`
		Result             map[string]any    `json:"result"`
	}
	if err := json.Unmarshal(rrRev.Body.Bytes(), &revResp); err != nil {
		t.Fatal(err)
	}
	if !revResp.OK || revResp.Topology == nil || revResp.Topology.Kind != "split_2_tb" || revResp.Topology.PanelCount != 2 || revResp.Topology.Label != "上下两宫格" {
		t.Fatalf("unexpected reverse-prompt topology: %+v", revResp.Topology)
	}
	if len(revResp.Panels) != 2 {
		t.Fatalf("expected 2 panels, got %+v", revResp.Panels)
	}
	if !strings.Contains(revResp.EditableTemplateZh, "【") {
		t.Fatalf("expected editableTemplateZh with bracket placeholders, got %q", revResp.EditableTemplateZh)
	}
	compiledZh := asString(revResp.Result["promptZh"])
	if !strings.HasPrefix(compiledZh, "上下两宫格") || !strings.Contains(compiledZh, "【第1格 · 上格】") || !strings.Contains(compiledZh, "【第2格 · 下格】") || !strings.Contains(compiledZh, "严禁将多格合并") {
		t.Fatalf("expected compiled multi-panel promptZh, got:\n%s", compiledZh)
	}
}

func TestGenerateSuppressGraphicTextSuffixAndPreserveLayout_916(t *testing.T) {
	srv, cancel := setupTestServer(t, "http://127.0.0.1:1")
	defer cancel()
	h := srv.Handler()

	fakeProv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer fakeProv.Close()
	if rr := doReq(t, h, srv.Token, http.MethodPost, "/api/providers", map[string]any{
		"id":      "byok-gen-916",
		"name":    "BYOK Gen",
		"kind":    "openai",
		"baseUrl": fakeProv.URL,
		"apiKey":  "sk-gen-916",
		"enabled": true,
		"models":  []map[string]any{{"id": "gpt-image-1", "name": "GPT Image", "type": "image", "canRefImage": true}},
	}); rr.Code != 200 {
		t.Fatalf("save provider failed: %d %s", rr.Code, rr.Body.String())
	}

	// 1. SuppressGraphicTextSuffix prevents appending generic GraphicTextSuffix onto a graphic-text prompt.
	rrSup := doReq(t, h, srv.Token, http.MethodPost, "/api/generate", map[string]any{
		"mode":                      "single",
		"modelRef":                  "byok-gen-916:gpt-image-1",
		"suppressGraphicTextSuffix": true,
		"items": []map[string]any{{
			"theme": "上下两宫格（3:4画幅，严格划分为 2 个独立画格）",
			"style": "FA-002",
			"mode":  "graphic-text",
			"ratio": "3:4",
		}},
	})
	if rrSup.Code != 200 {
		t.Fatalf("POST /api/generate suppress failed: %d %s", rrSup.Code, rrSup.Body.String())
	}
	var supResp struct {
		Images []struct {
			Prompt string `json:"prompt"`
		} `json:"images"`
	}
	_ = json.Unmarshal(rrSup.Body.Bytes(), &supResp)
	if len(supResp.Images) != 1 || strings.Contains(supResp.Images[0].Prompt, "【图文模式：画面必须包含清晰可读的文字") {
		t.Fatalf("expected GraphicTextSuffix to be suppressed, got prompt:\n%s", supResp.Images[0].Prompt)
	}

	// 2. PreserveLayout in style_ref mode emits 【借风保构图视觉参考图】 instead of 独立重构新构图.
	refImg := filepath.Join(t.TempDir(), "grid_ref.png")
	writeTestPNGFile(t, refImg, 300, 400, color.RGBA{180, 140, 200, 255})
	rrKeep := doReq(t, h, srv.Token, http.MethodPost, "/api/generate", map[string]any{
		"mode":           "single",
		"modelRef":       "byok-gen-916:gpt-image-1",
		"directPrompt":   true,
		"remixRefMode":   "style_ref",
		"preserveLayout": true,
		"items": []map[string]any{{
			"theme":       "上下两宫格换主体",
			"prompt":      "上下两宫格换主体",
			"ratio":       "3:4",
			"refMode":     "style_ref",
			"sourceImage": refImg,
			"refSpecs": []map[string]any{{
				"path": refImg, "localPath": refImg, "source": "style_ref_remix", "role": "借风复刻参考图", "label": "参考原图",
			}},
		}},
	})
	if rrKeep.Code != 200 {
		t.Fatalf("POST /api/generate preserveLayout failed: %d %s", rrKeep.Code, rrKeep.Body.String())
	}
	var keepResp struct {
		Images []struct {
			Prompt string          `json:"prompt"`
			Meta   json.RawMessage `json:"meta"`
		} `json:"images"`
	}
	_ = json.Unmarshal(rrKeep.Body.Bytes(), &keepResp)
	if len(keepResp.Images) != 1 {
		t.Fatalf("expected 1 image, got %d", len(keepResp.Images))
	}
	var spec jobs.Spec
	_ = json.Unmarshal(keepResp.Images[0].Meta, &spec)
	if !strings.Contains(spec.Prompt, "借风保构图视觉参考图") || strings.Contains(spec.Prompt, "独立重构新构图") {
		t.Fatalf("expected preserveLayout directive in spec.Prompt, got:\n%s", spec.Prompt)
	}
}

func TestPutCustomLayoutPreservesPromptZhOverShortDescription_916(t *testing.T) {
	srv, cancel := setupTestServer(t, "http://127.0.0.1:1")
	defer cancel()
	h := srv.Handler()

	longGridPrompt := "上下两宫格（3:4画幅，整张画面严格划分为 2 个独立画格：上50% : 下50%，格间采用清晰纯白水平分隔带），上格承载对比前画面，下格承载对比后画面，严禁将两格合并为单幅连续场景。"
	rr := doReq(t, h, srv.Token, http.MethodPost, "/api/mine/layouts", map[string]any{
		"name":        "上下两宫格对比卡",
		"description": "适合前后对比的简洁两格版式",
		"prompt_zh":   longGridPrompt,
		"prompt_en":   "2-panel vertical split-screen (50/50) with crisp white horizontal divider.",
	})
	if rr.Code != 200 {
		t.Fatalf("POST /api/mine/layouts failed: %d %s", rr.Code, rr.Body.String())
	}
	var resp struct {
		Layout struct {
			ID          string `json:"id"`
			Description string `json:"description"`
			PromptZh    string `json:"prompt_zh"`
		} `json:"layout"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &resp)
	if resp.Layout.PromptZh != longGridPrompt {
		t.Fatalf("putCustomLayout overwrote prompt_zh with short description: got %q, want %q", resp.Layout.PromptZh, longGridPrompt)
	}
	if resp.Layout.Description != "适合前后对比的简洁两格版式" {
		t.Fatalf("expected description preserved, got %q", resp.Layout.Description)
	}
}

func TestPureImageCustomLayoutAndChatPlanPreserveLayout_916(t *testing.T) {
	srv, cancel := setupTestServer(t, "http://127.0.0.1:1")
	defer cancel()
	h := srv.Handler()

	// Create a real custom 2-panel layout via POST /api/mine/layouts so it enters srv.pack().
	rrLay := doReq(t, h, srv.Token, http.MethodPost, "/api/mine/layouts", map[string]any{
		"name":        "上下两宫格对比卡",
		"description": "简洁两格版式",
		"prompt_zh":   "严格上下两宫格（上50%:下50%），纯白水平分隔线，严禁合并画格。",
	})
	if rrLay.Code != 200 {
		t.Fatalf("create custom layout failed: %d %s", rrLay.Code, rrLay.Body.String())
	}
	var layResp struct {
		Layout resources.Layout `json:"layout"`
	}
	_ = json.Unmarshal(rrLay.Body.Bytes(), &layResp)
	customLayID := layResp.Layout.ID

	if rrSB := doReq(t, h, srv.Token, http.MethodPost, "/api/mine/layouts", map[string]any{
		"id":          "SB-002",
		"name":        "上下两格漫画",
		"description": "上下两格分镜漫画布局",
		"prompt_zh":   "上下两格分镜漫画布局",
	}); rrSB.Code != 200 {
		t.Fatalf("create SB-002 fixture failed: %d %s", rrSB.Code, rrSB.Body.String())
	}

	p, err := srv.pack()
	if err != nil {
		t.Fatalf("srv.pack failed: %v", err)
	}
	// 1. prompt.Build with explicit Mode="pure-image" + custom MY-L-* preserves 排版要求 without appending GraphicTextSuffix.
	rules := prompt.DefaultRules()
	res, err := prompt.Build(p, rules, prompt.Input{
		Style:  "FA-002",
		Layout: customLayID,
		Theme:  "清晨雨景与午后晴空对比",
		Mode:   "pure-image",
	})
	if err != nil {
		t.Fatalf("prompt.Build error: %v", err)
	}
	if !strings.Contains(res.Primary, "排版要求：严格上下两宫格") {
		t.Fatalf("expected pure-image custom layout to preserve 排版要求, got:\n%s", res.Primary)
	}
	if res.GraphicText || strings.Contains(res.Primary, rules.GraphicTextSuffix) {
		t.Fatalf("expected explicit pure-image mode to omit GraphicTextSuffix, got GraphicText=%v prompt:\n%s", res.GraphicText, res.Primary)
	}

	// 2. finalizeChatPlanWithOverrides preserves custom MY-L-* & SB-002 layouts in pure-image mode.
	cp := &chatPlanResponse{
		Common: chatPlanCommon{Mode: "pure-image", Ratio: "3:4"},
		Items: []chatPlanItem{
			{Index: 1, Subject: "两宫格测试", Layout: customLayID, DisplayCopy: "不该保留的文案"},
		},
	}
	finalizeChatPlanWithOverrides(cp, p, communityCatalogSnapshot{}, chatPlanSelected{Mode: "pure-image", Layout: customLayID}, "两宫格测试")
	if cp.Items[0].Layout != customLayID || cp.Items[0].DisplayCopy != "" {
		t.Fatalf("expected %s preserved in pure-image mode with empty displayCopy, got %+v", customLayID, cp.Items[0])
	}
	cpSB := &chatPlanResponse{
		Common: chatPlanCommon{Mode: "pure-image", Ratio: "3:4"},
		Items:  []chatPlanItem{{Index: 1, Subject: "两格漫画", Layout: "SB-002"}},
	}
	finalizeChatPlanWithOverrides(cpSB, p, communityCatalogSnapshot{}, chatPlanSelected{Mode: "pure-image"}, "两格漫画")
	if cpSB.Items[0].Layout != "SB-002" {
		t.Fatalf("expected SB-002 preserved in pure-image mode, got %+v", cpSB.Items[0])
	}
}

func TestInspirationsReversePromptSinglePanelCompositionAndRecipeRatio_916(t *testing.T) {
	fakeLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{
				"message": map[string]any{
					"content": `{
						"topology": {"kind": "single", "panelCount": 1, "aspectRatio": "3:4"},
						"prompt": "Warm hand-drawn coffee cup on wooden windowsill.",
						"promptZh": "窗边木桌上一杯冒着热气的拿铁咖啡，暖棕水彩手绘质感。",
						"composition": "三分法偏左主体构图，右侧大片柔焦留白，微俯45度镜头",
						"title": "窗边拿铁",
						"ratio": "3:4",
						"style": "暖棕水彩手绘"
					}`,
				},
			}},
		})
	}))
	defer fakeLLM.Close()

	srv, cancel := setupTestServer(t, "http://127.0.0.1:1")
	defer cancel()
	h := srv.Handler()

	if rr := doReq(t, h, srv.Token, http.MethodPost, "/api/providers", map[string]any{
		"id":      "insp-single-916",
		"name":    "Insp Single",
		"kind":    "openai",
		"baseUrl": fakeLLM.URL,
		"apiKey":  "sk-single-916",
		"enabled": true,
		"models":  []map[string]any{{"id": "gpt-4o", "name": "GPT-4o", "type": "text", "supportsVision": true}},
	}); rr.Code != 200 {
		t.Fatalf("save provider failed: %d %s", rr.Code, rr.Body.String())
	}

	imgPath := filepath.Join(t.TempDir(), "single_3x4.png")
	writeTestPNGFile(t, imgPath, 300, 400, color.RGBA{210, 175, 140, 255})
	rrCreate := doReq(t, h, srv.Token, http.MethodPost, "/api/inspirations", map[string]any{
		"title":     "未命名灵感",
		"imagePath": imgPath,
	})
	if rrCreate.Code != 200 {
		t.Fatalf("create inspiration failed: %d %s", rrCreate.Code, rrCreate.Body.String())
	}
	var created struct {
		Item struct {
			ID string `json:"id"`
		} `json:"item"`
	}
	_ = json.Unmarshal(rrCreate.Body.Bytes(), &created)

	rrRev := doReq(t, h, srv.Token, http.MethodPost, "/api/inspirations/"+created.Item.ID+"/reverse-prompt", map[string]any{"apply": true})
	if rrRev.Code != 200 {
		t.Fatalf("reverse-prompt single failed: %d %s", rrRev.Code, rrRev.Body.String())
	}
	var revResp struct {
		Result map[string]any `json:"result"`
		Item   struct {
			PromptZh string         `json:"promptZh"`
			Recipe   map[string]any `json:"recipe"`
		} `json:"item"`
	}
	_ = json.Unmarshal(rrRev.Body.Bytes(), &revResp)
	if !strings.Contains(revResp.Item.PromptZh, "三分法偏左主体构图") {
		t.Fatalf("expected single-panel composition woven into promptZh, got: %q", revResp.Item.PromptZh)
	}
	if revResp.Item.Recipe == nil || revResp.Item.Recipe["ratio"] != "3:4" {
		t.Fatalf("expected persisted item.recipe.ratio=3:4, got %+v", revResp.Item.Recipe)
	}
}
