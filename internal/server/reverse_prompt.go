package server

import (
	"fmt"
	"strconv"
	"strings"
)

// VisualTopology describes the canvas-level structural partitioning of an image
// so pure text-only (no-ref-image) image generation faithfully reconstructs
// 2-panel grids, 2x2 grids, comic strips, and zoned posters without collapsing
// them into a single continuous scene (#916).
type VisualTopology struct {
	Kind        string `json:"kind"`                  // single | split_2_tb | split_2_lr | grid_2x2 | grid_3_tb | grid_3_lr | comic_asymmetric | infographic_zones
	Label       string `json:"label"`                 // Chinese label e.g. 上下两宫格
	PanelCount  int    `json:"panelCount"`            // 1..9
	SplitRatio  string `json:"splitRatio,omitempty"`  // e.g. 上50%:下50%
	OuterFrame  string `json:"outerFrame,omitempty"`  // e.g. 四周留白细边框 / 无框满版
	Divider     string `json:"divider,omitempty"`     // e.g. 清晰纯白水平分隔带
	AspectRatio string `json:"aspectRatio,omitempty"` // e.g. 3:4
}

// VisualPanelSpec captures an individual panel's visual content and verbatim text
// anchored to its spatial slot inside a multi-panel grid.
type VisualPanelSpec struct {
	Index         int    `json:"index"`
	Slot          string `json:"slot"`                    // 上格 | 下格 | 左格 | 右格 | 左上格...
	ShotScale     string `json:"shotScale,omitempty"`     // 平视中景 | 俯拍特写...
	Subject       string `json:"subject"`                 // Concrete self-contained subject, pose, props, action
	EnvLighting   string `json:"envLighting,omitempty"`   // Background geometry, lighting & local color contrast
	Text          string `json:"text,omitempty"`          // Verbatim on-image text belonging strictly to this panel
	TextPlacement string `json:"textPlacement,omitempty"` // Position & typography style inside this panel
}

// VisualStyleFingerprint decouples medium/linework/color/texture from scene nouns
// (inspired by LunarXuan/image-prompt-reverse + wuyoscar/GPT-Image2-Skill).
type VisualStyleFingerprint struct {
	PrimaryMedium     string   `json:"primaryMedium,omitempty"`
	LineAndEdge       string   `json:"lineAndEdge,omitempty"`
	ColorGrammar      string   `json:"colorGrammar,omitempty"`
	ShadingAndTexture string   `json:"shadingAndTexture,omitempty"`
	Palette           []string `json:"palette,omitempty"`
}

// VisualTopologySpec is the unified intermediate representation compiled into a
// deterministic, topology-first no-ref-image recreation prompt.
type VisualTopologySpec struct {
	Topology         *VisualTopology         `json:"topology,omitempty"`
	HeaderText       string                  `json:"headerText,omitempty"`
	Panels           []VisualPanelSpec       `json:"panels,omitempty"`
	StyleFingerprint *VisualStyleFingerprint `json:"styleFingerprint,omitempty"`
	SubjectFallback  string                  `json:"-"`
	CopyFallback     string                  `json:"-"`
}

// NormalizeTopologyKind maps VLM outputs and aliases into the canonical topology kind enum.
func NormalizeTopologyKind(raw string, panelCount int) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.ReplaceAll(s, "-", "_")
	s = strings.ReplaceAll(s, " ", "_")
	switch s {
	case "split_2_tb", "split_2_vertical", "vertical_2", "top_bottom", "2_panel_vertical", "two_panel_vertical", "上下两宫格", "上下分格", "上下二分":
		return "split_2_tb"
	case "split_2_lr", "split_2_horizontal", "horizontal_2", "left_right", "2_panel_horizontal", "two_panel_horizontal", "左右两宫格", "左右分格", "左右对比":
		return "split_2_lr"
	case "grid_2x2", "2x2", "4_panel", "four_panel", "quad", "四宫格":
		return "grid_2x2"
	case "grid_3_tb", "split_3_tb", "3_panel_vertical", "three_panel_vertical", "三格竖排", "三宫格竖排":
		return "grid_3_tb"
	case "grid_3_lr", "split_3_lr", "3_panel_horizontal", "three_panel_horizontal", "三格横排", "三宫格横排":
		return "grid_3_lr"
	case "comic_asymmetric", "comic", "comic_multi", "comic_strip", "manga", "storyboard", "漫画分格", "不规则分格":
		return "comic_asymmetric"
	case "infographic_zones", "infographic", "poster_zones", "multi_zone", "collage", "多区信息图", "多区排版":
		return "infographic_zones"
	case "single", "full", "full_bleed", "单幅", "单幅整图", "单图":
		if panelCount >= 2 {
			return inferTopologyKindByCount(panelCount)
		}
		return "single"
	}
	// Heuristic matching for Chinese/English freeform descriptions
	switch {
	case strings.Contains(s, "上下") && (strings.Contains(s, "两") || strings.Contains(s, "2") || strings.Contains(s, "双")):
		return "split_2_tb"
	case strings.Contains(s, "左右") && (strings.Contains(s, "两") || strings.Contains(s, "2") || strings.Contains(s, "双") || strings.Contains(s, "对比")):
		return "split_2_lr"
	case strings.Contains(s, "四宫格") || strings.Contains(s, "2x2") || strings.Contains(s, "四格"):
		return "grid_2x2"
	case strings.Contains(s, "三格") && strings.Contains(s, "横"):
		return "grid_3_lr"
	case strings.Contains(s, "三格") || strings.Contains(s, "三宫格"):
		return "grid_3_tb"
	case strings.Contains(s, "漫画") || strings.Contains(s, "分格"):
		return "comic_asymmetric"
	case strings.Contains(s, "信息图") || strings.Contains(s, "多区"):
		return "infographic_zones"
	}
	if panelCount >= 2 {
		return inferTopologyKindByCount(panelCount)
	}
	return "single"
}

func inferTopologyKindByCount(panelCount int) string {
	switch {
	case panelCount == 2:
		return "split_2_tb"
	case panelCount == 3:
		return "grid_3_tb"
	case panelCount == 4:
		return "grid_2x2"
	case panelCount > 4:
		return "comic_asymmetric"
	default:
		return "single"
	}
}

// NormalizeTopologyLabel returns a concise Chinese display label for any topology kind.
func NormalizeTopologyLabel(kind string, panelCount int) string {
	k := NormalizeTopologyKind(kind, panelCount)
	switch k {
	case "split_2_tb":
		return "上下两宫格"
	case "split_2_lr":
		return "左右两宫格"
	case "grid_2x2":
		return "四宫格"
	case "grid_3_tb":
		return "三格竖排"
	case "grid_3_lr":
		return "三格横排"
	case "comic_asymmetric":
		if panelCount >= 2 {
			return fmt.Sprintf("%d 格漫画分格", panelCount)
		}
		return "漫画分格"
	case "infographic_zones":
		return "多区信息图"
	default:
		return "单幅整图"
	}
}

func topologyLabelEn(kind string, panelCount int) string {
	switch NormalizeTopologyKind(kind, panelCount) {
	case "split_2_tb":
		return "2-panel vertical split-screen (top and bottom)"
	case "split_2_lr":
		return "2-panel horizontal split-screen (left and right)"
	case "grid_2x2":
		return "4-panel 2x2 grid"
	case "grid_3_tb":
		return "3-panel vertical stack"
	case "grid_3_lr":
		return "3-panel horizontal triptych"
	case "comic_asymmetric":
		if panelCount >= 2 {
			return fmt.Sprintf("%d-panel comic storyboard layout", panelCount)
		}
		return "multi-panel comic storyboard layout"
	case "infographic_zones":
		return "multi-zone structured infographic layout"
	default:
		return "single full-frame composition"
	}
}

func defaultSplitRatioForKind(kind string, panelCount int) string {
	switch kind {
	case "split_2_tb":
		return "上50% : 下50%"
	case "split_2_lr":
		return "左50% : 右50%"
	case "grid_2x2":
		return "2行×2列等分（各占25%）"
	case "grid_3_tb":
		return "上/中/下三等分"
	case "grid_3_lr":
		return "左/中/右三等分"
	case "comic_asymmetric":
		if panelCount >= 2 {
			return fmt.Sprintf("共 %d 个错落分格", panelCount)
		}
		return "多格漫画分区"
	case "infographic_zones":
		return "分区信息块网格"
	default:
		return ""
	}
}

func defaultDividerForKind(kind string) string {
	switch kind {
	case "split_2_tb", "grid_3_tb":
		return "清晰水平分隔带"
	case "split_2_lr", "grid_3_lr":
		return "清晰竖直分隔带"
	case "grid_2x2":
		return "清晰十字分隔线"
	case "comic_asymmetric":
		return "清晰漫画格边框与留白槽"
	case "infographic_zones":
		return "清晰分区边框与留白间距"
	default:
		return ""
	}
}

func defaultPanelSlot(kind string, idx, total int) string {
	switch kind {
	case "split_2_tb":
		if idx == 1 {
			return "上格"
		}
		return "下格"
	case "split_2_lr":
		if idx == 1 {
			return "左格"
		}
		return "右格"
	case "grid_2x2":
		slots := []string{"左上格", "右上格", "左下格", "右下格"}
		if idx >= 1 && idx <= len(slots) {
			return slots[idx-1]
		}
	case "grid_3_tb":
		slots := []string{"上格", "中格", "下格"}
		if idx >= 1 && idx <= len(slots) {
			return slots[idx-1]
		}
	case "grid_3_lr":
		slots := []string{"左格", "中格", "右格"}
		if idx >= 1 && idx <= len(slots) {
			return slots[idx-1]
		}
	}
	if total <= 1 {
		return "主画面"
	}
	return fmt.Sprintf("第%d格", idx)
}

// NormalizeVisualTopology guarantees consistent kind, Chinese label, panelCount,
// splitRatio, divider, and aspectRatio across all VLM outputs.
func NormalizeVisualTopology(in *VisualTopology, panels []VisualPanelSpec, fallbackRatio string) *VisualTopology {
	if in == nil && len(panels) == 0 {
		return nil
	}
	var out VisualTopology
	if in != nil {
		out = *in
	}
	out.Kind = strings.TrimSpace(out.Kind)
	out.SplitRatio = strings.TrimSpace(out.SplitRatio)
	out.OuterFrame = strings.TrimSpace(out.OuterFrame)
	out.Divider = strings.TrimSpace(out.Divider)
	out.AspectRatio = firstStr(strings.TrimSpace(out.AspectRatio), strings.TrimSpace(fallbackRatio), "3:4")

	if len(panels) > out.PanelCount {
		out.PanelCount = len(panels)
	}
	out.Kind = NormalizeTopologyKind(out.Kind, out.PanelCount)
	switch out.Kind {
	case "split_2_tb", "split_2_lr":
		if out.PanelCount < 2 {
			out.PanelCount = 2
		}
	case "grid_3_tb", "grid_3_lr":
		if out.PanelCount < 3 {
			out.PanelCount = 3
		}
	case "grid_2x2":
		if out.PanelCount < 4 {
			out.PanelCount = 4
		}
	case "single":
		if out.PanelCount <= 0 {
			out.PanelCount = 1
		}
	default:
		if out.PanelCount < 2 {
			out.PanelCount = max(2, len(panels))
		}
	}
	if out.PanelCount > 9 {
		out.PanelCount = 9
	}
	out.Label = NormalizeTopologyLabel(out.Kind, out.PanelCount)
	if out.PanelCount >= 2 {
		if out.SplitRatio == "" {
			out.SplitRatio = defaultSplitRatioForKind(out.Kind, out.PanelCount)
		}
		if out.Divider == "" {
			out.Divider = defaultDividerForKind(out.Kind)
		}
	}
	return &out
}

// NormalizeVisualPanels cleans panel indices, default slots, and text fields.
func NormalizeVisualPanels(panels []VisualPanelSpec, topo *VisualTopology) []VisualPanelSpec {
	if len(panels) == 0 {
		return nil
	}
	kind := "single"
	if topo != nil {
		kind = topo.Kind
	}
	out := make([]VisualPanelSpec, 0, len(panels))
	for i, p := range panels {
		p.Slot = strings.TrimSpace(p.Slot)
		p.ShotScale = strings.TrimSpace(p.ShotScale)
		p.Subject = strings.TrimSpace(p.Subject)
		p.EnvLighting = strings.TrimSpace(p.EnvLighting)
		p.Text = strings.TrimSpace(p.Text)
		p.TextPlacement = strings.TrimSpace(p.TextPlacement)
		if p.Subject == "" && p.Text == "" && p.EnvLighting == "" {
			continue
		}
		if p.Index <= 0 {
			p.Index = i + 1
		}
		if p.Slot == "" {
			p.Slot = defaultPanelSlot(kind, len(out)+1, len(panels))
		}
		out = append(out, p)
		if len(out) >= 9 {
			break
		}
	}
	for i := range out {
		out[i].Index = i + 1
	}
	return out
}

func formatStyleFingerprintZh(fp *VisualStyleFingerprint, visualGuide string) string {
	var parts []string
	if fp != nil {
		if s := strings.TrimSpace(fp.PrimaryMedium); s != "" {
			parts = append(parts, s)
		}
		if s := strings.TrimSpace(fp.LineAndEdge); s != "" {
			parts = append(parts, s)
		}
		if s := strings.TrimSpace(fp.ColorGrammar); s != "" {
			parts = append(parts, "色彩："+s)
		} else if len(fp.Palette) > 0 {
			parts = append(parts, "主辅配色："+strings.Join(fp.Palette, "、"))
		}
		if s := strings.TrimSpace(fp.ShadingAndTexture); s != "" {
			parts = append(parts, s)
		}
	}
	vg := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(visualGuide), "全局视觉风格："))
	if vg != "" {
		if len(parts) == 0 {
			parts = append(parts, vg)
		} else if !strings.Contains(strings.Join(parts, "，"), vg) {
			parts = append(parts, vg)
		}
	}
	return strings.Join(parts, "，")
}

// CompileNoRefRecreationPrompt deterministically compiles a structured visual
// topology + per-panel spec into topology-first Chinese and English prompts
// designed for zero-reference-image generation (GPT-Image, FLUX, Seedream, Gemini).
//
// Clause order (per wuyoscar/GPT-Image2-Skill craft.md & LunarXuan/image-prompt-reverse):
//  1. Canvas aspect ratio & hard grid/panel topology FIRST (opening tokens)
//  2. Cross-panel header/footer text (verbatim quoted)
//  3. Per-panel independent visual & verbatim quoted in-panel text
//  4. Noun-free decoupled style fingerprint + character guide
//  5. Positive visible-boundary anti-collapse guardrail (for panelCount >= 2)
func CompileNoRefRecreationPrompt(spec VisualTopologySpec, visualGuide, charGuide, fallbackRatio string) (zh string, en string) {
	topo := NormalizeVisualTopology(spec.Topology, spec.Panels, fallbackRatio)
	panels := NormalizeVisualPanels(spec.Panels, topo)
	if topo == nil {
		topo = NormalizeVisualTopology(&VisualTopology{Kind: "single", PanelCount: 1, AspectRatio: fallbackRatio}, panels, fallbackRatio)
	}
	ratio := firstStr(topo.AspectRatio, strings.TrimSpace(fallbackRatio), "3:4")
	isMulti := topo.PanelCount >= 2 || (topo.Kind != "" && topo.Kind != "single")

	var zhLines []string
	var enLines []string

	// Clause 1: Opening canvas & hard grid topology declaration (first 25–40 tokens)
	if isMulti {
		var geom []string
		geom = append(geom, fmt.Sprintf("%s画幅", ratio))
		geom = append(geom, fmt.Sprintf("整张画面严格划分为 %d 个独立画格", topo.PanelCount))
		if topo.SplitRatio != "" {
			geom = append(geom, "分区比例："+topo.SplitRatio)
		}
		if topo.Divider != "" {
			geom = append(geom, "格间采用"+topo.Divider)
		}
		if topo.OuterFrame != "" {
			geom = append(geom, topo.OuterFrame)
		}
		zhLines = append(zhLines, fmt.Sprintf("%s（%s）。", topo.Label, strings.Join(geom, "，")))

		var enGeom []string
		enGeom = append(enGeom, fmt.Sprintf("%s aspect ratio", ratio))
		enGeom = append(enGeom, fmt.Sprintf("strictly partitioned into %d distinct independent panels", topo.PanelCount))
		if topo.SplitRatio != "" {
			enGeom = append(enGeom, "proportions: "+topo.SplitRatio)
		}
		if topo.Divider != "" {
			enGeom = append(enGeom, "separated by "+topo.Divider)
		}
		if topo.OuterFrame != "" {
			enGeom = append(enGeom, "outer frame: "+topo.OuterFrame)
		}
		enLines = append(enLines, fmt.Sprintf("%s (%s).", topologyLabelEn(topo.Kind, topo.PanelCount), strings.Join(enGeom, ", ")))
	} else {
		frameSuffix := ""
		if topo.OuterFrame != "" {
			frameSuffix = "，" + topo.OuterFrame
		}
		zhLines = append(zhLines, fmt.Sprintf("单幅整图（%s画幅%s）。", ratio, frameSuffix))
		enFrame := ""
		if topo.OuterFrame != "" {
			enFrame = ", " + topo.OuterFrame
		}
		enLines = append(enLines, fmt.Sprintf("Single full-frame composition (%s aspect ratio%s).", ratio, enFrame))
	}

	// Clause 2: Cross-panel header / footer banner text (if any)
	if hdr := strings.TrimSpace(spec.HeaderText); hdr != "" {
		zhLines = append(zhLines, fmt.Sprintf("页面主标题/跨格文字精确显示：“%s”。", hdr))
		enLines = append(enLines, fmt.Sprintf(`Cross-panel header/banner text rendered verbatim: "%s".`, hdr))
	}

	// Clause 3: Per-panel independent visual breakdown + anchored quoted text
	if len(panels) > 0 {
		for _, p := range panels {
			var segs []string
			lead := p.Subject
			if p.ShotScale != "" && lead != "" {
				lead = p.ShotScale + "，" + lead
			} else if p.ShotScale != "" {
				lead = p.ShotScale
			}
			if lead != "" {
				segs = append(segs, lead)
			}
			if p.EnvLighting != "" {
				segs = append(segs, "背景与光色："+p.EnvLighting)
			}
			if p.Text != "" {
				if p.TextPlacement != "" {
					segs = append(segs, fmt.Sprintf("本格%s清晰显示文字：“%s”", p.TextPlacement, p.Text))
				} else {
					segs = append(segs, fmt.Sprintf("本格清晰显示文字：“%s”", p.Text))
				}
			}
			if len(segs) == 0 {
				continue
			}
			if isMulti {
				zhLines = append(zhLines, fmt.Sprintf("【第%d格 · %s】：%s。", p.Index, p.Slot, strings.Join(segs, "；")))
			} else {
				zhLines = append(zhLines, fmt.Sprintf("画面内容：%s。", strings.Join(segs, "；")))
			}

			var enSegs []string
			if p.ShotScale != "" {
				enSegs = append(enSegs, p.ShotScale)
			}
			if p.Subject != "" {
				enSegs = append(enSegs, p.Subject)
			}
			if p.EnvLighting != "" {
				enSegs = append(enSegs, "environment & lighting: "+p.EnvLighting)
			}
			if p.Text != "" {
				if p.TextPlacement != "" {
					enSegs = append(enSegs, fmt.Sprintf(`in-panel text (%s): "%s"`, p.TextPlacement, p.Text))
				} else {
					enSegs = append(enSegs, fmt.Sprintf(`in-panel text: "%s"`, p.Text))
				}
			}
			if isMulti {
				enLines = append(enLines, fmt.Sprintf("[Panel %d - %s]: %s.", p.Index, p.Slot, strings.Join(enSegs, "; ")))
			} else {
				enLines = append(enLines, fmt.Sprintf("Scene: %s.", strings.Join(enSegs, "; ")))
			}
		}
	} else {
		if fb := strings.TrimSpace(spec.SubjectFallback); fb != "" {
			zhLines = append(zhLines, "画面内容："+fb)
			enLines = append(enLines, "Scene: "+fb)
		}
		if cp := strings.TrimSpace(spec.CopyFallback); cp != "" {
			zhLines = append(zhLines, fmt.Sprintf("画面文字精确显示：“%s”。", cp))
			enLines = append(enLines, fmt.Sprintf(`On-image text rendered verbatim: "%s".`, cp))
		}
	}

	// Clause 4: Noun-free decoupled style fingerprint + character guide
	if styleStr := formatStyleFingerprintZh(spec.StyleFingerprint, visualGuide); styleStr != "" {
		zhLines = append(zhLines, "统一绘制画风："+styleStr+"。")
		enLines = append(enLines, "Unified visual style: "+styleStr+".")
	}
	if cg := strings.TrimSpace(charGuide); cg != "" {
		zhLines = append(zhLines, "出镜角色设定："+cg)
		enLines = append(enLines, "Character consistency: "+cg)
	}

	// Clause 5: Positive visible-boundary anti-collapse guardrail for multi-panel grids
	if isMulti {
		zhLines = append(zhLines, fmt.Sprintf("版式铁律：严格保持上述 %d 个独立画格与清晰可见的格间分隔边界，每格背景、视角与构图各自独立成框，严禁将多格合并为单一连续场景，严禁增减或颠倒画格顺序，图内文字逐字准确清晰无乱码，绝不将“第1格/上格/排版指令”等提示词标签印入画面。", topo.PanelCount))
		enLines = append(enLines, fmt.Sprintf("Layout integrity rule: strictly maintain all %d distinct framed panels and crisp visible dividers; keep each panel's background and camera framing completely self-contained; never merge panels into one continuous scene, never alter panel count or order, render quoted text accurately without typos, and never print panel numbers or layout instructions onto the image.", topo.PanelCount))
	} else {
		zhLines = append(zhLines, "画面要求：构图完整均衡、细节清晰无畸变，图内文字准确清晰无乱码，绝不将排版或方位指令词印入画面。")
		enLines = append(enLines, "Quality rule: coherent framing and crisp details, render any quoted text accurately without garbled characters, and never print layout instruction words onto the image.")
	}

	return strings.Join(zhLines, "\n"), strings.Join(enLines, "\n")
}

// BuildVisualTopologyVLMInstruction returns the forensic reverse-prompting VLM
// instructions combining LunarXuan/image-prompt-reverse + wuyoscar/GPT-Image2-Skill.
func BuildVisualTopologyVLMInstruction(aspectRatios []string, isPromptRecreate bool) string {
	var ratioLines []string
	for i, r := range aspectRatios {
		if rr := strings.TrimSpace(r); rr != "" {
			ratioLines = append(ratioLines, fmt.Sprintf("图 %d 实测画幅比例：%s", i+1, rr))
		}
	}
	ratioBlock := ""
	if len(ratioLines) > 0 {
		ratioBlock = "\n【实测原图画幅比例（直接采信，勿凭空猜测）】\n" + strings.Join(ratioLines, "；")
	}
	recreateEmphasis := ""
	if isPromptRecreate {
		recreateEmphasis = "\n5. 【无图参纯词复刻高还原铁律】生图阶段不会传任何参考图，你的结构化 JSON 是唯一还原依据！严禁压缩成笼统摘要；多宫格必须每格写透 80–160 字具体视觉细节（构图景别、主体姿态服饰、道具位置、背景层次、光色与格内逐字文字），彻底禁用 8K/masterpiece/高画质等空洞堆词。"
	}
	return fmt.Sprintf(`【版面拓扑优先与多宫格反推铁律（先判分格骨架、再填每格细节）】
1. **第一步先识别画幅拓扑（topology）**：严格数清每张图包含几个独立画格（panelCount）：
   - 上下两宫格/上下分屏填 kind="split_2_tb"（panelCount=2）；左右两宫格/左右对比填 kind="split_2_lr"（panelCount=2）；
   - 四宫格填 kind="grid_2x2"（panelCount=4）；三格竖排填 kind="grid_3_tb"；三格横排填 kind="grid_3_lr"；
   - 不规则漫画多格填 kind="comic_asymmetric"；多区信息图/海报分区填 kind="infographic_zones"；仅单幅整图填 kind="single"（panelCount=1）。
   - 若为多格（panelCount>=2），必须写清 splitRatio（如 "上50%%:下50%%" 或 "左40%%:右60%%"）、divider（分隔线颜色/粗细/留白槽材质）与 outerFrame（外留白/边框）。
2. **第二步逐格独立拆解（panels 数组）**：凡是 panelCount>=2 的多宫格图片，**严禁把多格内容压扁成一段单场景描述**！必须在 panels 数组中为每一格建立独立对象：
   - index（1..N）、slot（如 "上格"/"下格"/"左格"/"右格"/"左上格"）、shotScale（景别与机位，如 "平视中景"/"俯拍特写"）、subject（该格独立自包含的主体、五官服饰、动作道具与空间位置，禁用“同上/她/他”）、envLighting（该格独立背景与光影色调）、text（**仅属于该格的逐字可见文字**，无则 ""）、textPlacement（该文字在格内的位置与字体风格）。
   - 若画面顶部/底部有跨越所有画格的通栏主标题，填在 headerText 中，不要混进单个格子里。
3. **第三步画风与内容彻底解耦**：style 字段仅写绘画媒介、线条边缘、色彩语法（3–5 个具体色名与面积占比）、明暗光影与材质肌理，严禁写入具体人物/物体/场景名词。
4. **单页 subject 也需完整体现拓扑**：若是多宫格，subject 开头同样须先写明宫格结构与各格要点，确保阅读和单字段兜底都清晰无歧义。%s%s`, recreateEmphasis, ratioBlock)
}

func decodeVisualTopology(raw any, fallbackRatio string) *VisualTopology {
	m, ok := raw.(map[string]any)
	if !ok || len(m) == 0 {
		return nil
	}
	cnt := 0
	if rv := remixValue(m, "panelCount", "panel_count", "panelsCount", "count", "格数"); rv != nil {
		switch x := rv.(type) {
		case float64:
			cnt = int(x)
		case int:
			cnt = x
		case string:
			if n, err := strconv.Atoi(strings.TrimSpace(x)); err == nil {
				cnt = n
			}
		}
	}
	t := &VisualTopology{
		Kind:        remixText(remixValue(m, "kind", "type", "layoutType", "layout_type", "版式类型")),
		Label:       remixText(remixValue(m, "label", "name", "版式名")),
		PanelCount:  cnt,
		SplitRatio:  remixText(remixValue(m, "splitRatio", "split_ratio", "ratioSplit", "proportion", "分区比例")),
		OuterFrame:  remixText(remixValue(m, "outerFrame", "outer_frame", "border", "外框")),
		Divider:     remixText(remixValue(m, "divider", "gutter", "separator", "分隔线")),
		AspectRatio: remixText(remixValue(m, "aspectRatio", "aspect_ratio", "ratio", "画幅")),
	}
	if t.Kind == "" && t.PanelCount == 0 && t.SplitRatio == "" && t.Divider == "" && t.Label == "" {
		return nil
	}
	return NormalizeVisualTopology(t, nil, fallbackRatio)
}

func decodeVisualPanels(raw any, topo *VisualTopology) []VisualPanelSpec {
	list, ok := raw.([]any)
	if !ok || len(list) == 0 {
		return nil
	}
	out := make([]VisualPanelSpec, 0, len(list))
	for i, item := range list {
		row, ok := item.(map[string]any)
		if !ok {
			if txt := remixText(item); txt != "" {
				out = append(out, VisualPanelSpec{Index: i + 1, Subject: txt})
			}
			continue
		}
		idx := i + 1
		if rv := remixValue(row, "index", "panelIndex", "panel_index", "序号"); rv != nil {
			switch x := rv.(type) {
			case float64:
				if int(x) > 0 {
					idx = int(x)
				}
			case int:
				if x > 0 {
					idx = x
				}
			case string:
				if n, err := strconv.Atoi(strings.TrimSpace(x)); err == nil && n > 0 {
					idx = n
				}
			}
		}
		out = append(out, VisualPanelSpec{
			Index:         idx,
			Slot:          remixText(remixValue(row, "slot", "position", "region", "位置", "画格")),
			ShotScale:     remixText(remixValue(row, "shotScale", "shot_scale", "framing", "camera", "景别")),
			Subject:       remixText(remixValue(row, "subject", "subjectPoseAndProps", "scene", "content", "description", "画面", "主体")),
			EnvLighting:   remixText(remixValue(row, "envLighting", "env_lighting", "envLightingAndTone", "lightingColor", "background", "背景光色")),
			Text:          remixText(remixValue(row, "text", "exactText", "exact_text", "copy", "visibleText", "文字")),
			TextPlacement: remixText(remixValue(row, "textPlacement", "text_placement", "textPlacementAndStyle", "文字位置")),
		})
	}
	return NormalizeVisualPanels(out, topo)
}

func decodeVisualStyleFingerprint(raw any) *VisualStyleFingerprint {
	m, ok := raw.(map[string]any)
	if !ok || len(m) == 0 {
		return nil
	}
	fp := &VisualStyleFingerprint{
		PrimaryMedium:     remixText(remixValue(m, "primaryMedium", "primary_medium", "medium", "媒介")),
		LineAndEdge:       remixText(remixValue(m, "lineAndEdge", "line_and_edge", "linework", "线条")),
		ColorGrammar:      remixText(remixValue(m, "colorGrammar", "color_grammar", "color", "色彩")),
		ShadingAndTexture: remixText(remixValue(m, "shadingAndTexture", "shading_and_texture", "texture", "lighting", "质感")),
		Palette:           remixStringList(remixValue(m, "palette", "colors", "配色")),
	}
	if fp.PrimaryMedium == "" && fp.LineAndEdge == "" && fp.ColorGrammar == "" && fp.ShadingAndTexture == "" && len(fp.Palette) == 0 {
		return nil
	}
	return fp
}

// compileRemixPagePrompts populates CompiledPrompt / CompiledPromptEn on pages
// whenever fidelityMode == "prompt_recreate" or a page has multi-panel topology
// (panelCount >= 2 / len(panels) >= 2).
func compileRemixPagePrompts(plan *visualRemixPlan, fidelityMode string) {
	if plan == nil || len(plan.Pages) == 0 {
		return
	}
	isPromptRecreate := strings.EqualFold(strings.TrimSpace(fidelityMode), "prompt_recreate")
	isStyleSwap := strings.EqualFold(strings.TrimSpace(fidelityMode), "style_swap")
	for i := range plan.Pages {
		pg := &plan.Pages[i]
		// Inherit observation topology/panels when 1:1 aligned and page omitted them.
		if i < len(plan.Observations) {
			obs := plan.Observations[i]
			if pg.Topology == nil && obs.Topology != nil {
				cp := *obs.Topology
				pg.Topology = &cp
			}
			if len(pg.Panels) == 0 && len(obs.Panels) > 0 && (isPromptRecreate || isStyleSwap || len(plan.Pages) == len(plan.Observations)) {
				pg.Panels = append([]VisualPanelSpec(nil), obs.Panels...)
			}
		}
		if pg.Topology != nil || len(pg.Panels) > 0 {
			pg.Topology = NormalizeVisualTopology(pg.Topology, pg.Panels, pg.Ratio)
			pg.Panels = NormalizeVisualPanels(pg.Panels, pg.Topology)
		}
		hasMulti := (pg.Topology != nil && pg.Topology.PanelCount >= 2) || len(pg.Panels) >= 2
		if !isPromptRecreate && !hasMulti {
			continue
		}
		var charLines []string
		for _, cid := range pg.Cast {
			if cid >= 1 && cid <= len(plan.Characters) {
				charLines = append(charLines, fmt.Sprintf("角色 %d：%s", cid, plan.Characters[cid-1]))
			}
		}
		spec := VisualTopologySpec{
			Topology:        pg.Topology,
			HeaderText:      pg.HeaderText,
			Panels:          pg.Panels,
			SubjectFallback: pg.Subject,
			CopyFallback:    pg.Copy,
		}
		zh, en := CompileNoRefRecreationPrompt(spec, plan.Style, strings.Join(charLines, "；"), pg.Ratio)
		pg.CompiledPrompt = zh
		pg.CompiledPromptEn = en
		// Ensure page.Subject is never empty when panels are present.
		if strings.TrimSpace(pg.Subject) == "" && len(pg.Panels) > 0 {
			var parts []string
			if pg.Topology != nil && pg.Topology.PanelCount >= 2 {
				parts = append(parts, pg.Topology.Label)
			}
			for _, p := range pg.Panels {
				if p.Subject != "" {
					parts = append(parts, fmt.Sprintf("%s：%s", p.Slot, p.Subject))
				}
			}
			pg.Subject = strings.Join(parts, "；")
		}
	}
}
