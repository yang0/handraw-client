package server

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

// Normalize model output only. Never use the source note as generated copy.
func remixValue(m map[string]any, keys ...string) any {
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			return v
		}
	}
	return nil
}
func remixText(v any) string {
	var lines []string
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x)
	case float64:
		return fmt.Sprint(x)
	case []any:
		for _, e := range x {
			if s := remixText(e); s != "" {
				lines = append(lines, s)
			}
		}
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if s := remixText(x[k]); s != "" {
				lines = append(lines, k+"："+s)
			}
		}
	}
	return strings.Join(lines, "\n")
}

// Read only fully decoded fields and slides from a cut-off response.
func partialRemix(raw string) map[string]any {
	d := json.NewDecoder(strings.NewReader(raw))
	start, err := d.Token()
	if err != nil || start != json.Delim('{') {
		return nil
	}
	m := map[string]any{}
	for d.More() {
		k, err := d.Token()
		if err != nil {
			break
		}
		key, ok := k.(string)
		if !ok {
			break
		}
		if key == "pages" || key == "items" || key == "slides" {
			tok, e := d.Token()
			if e != nil || tok != json.Delim('[') {
				break
			}
			var pages []any
			for d.More() {
				var v any
				if d.Decode(&v) != nil {
					break
				}
				pages = append(pages, v)
			}
			if len(pages) > 0 {
				m["pages"] = pages
			}
			if _, e = d.Token(); e != nil {
				break
			}
		} else {
			var value any
			if d.Decode(&value) != nil {
				break
			}
			m[key] = value
		}
	}
	if m["pages"] == nil {
		return nil
	}
	return m
}

func decodeRemixDraft(raw string) (visualRemixPlan, error) {
	var plan visualRemixPlan
	if strings.TrimSpace(raw) == "" {
		return plan, bad("识图模型没有返回内容，请检查模型是否支持图片输入")
	}
	var v any
	candidate := extractJSON(raw)
	if err := json.Unmarshal([]byte(candidate), &v); err != nil {
		if partial := partialRemix(candidate); partial != nil {
			v = partial
			plan.Warnings = append(plan.Warnings, "回复不完整，仅保留已完整读取的分镜和字段。")
		} else if strings.Contains(err.Error(), "unexpected end") {
			return plan, bad("模型回复不完整，请减少生成页数后重试")
		} else {
			return plan, bad("识图模型未返回可解析的 JSON，请选择支持结构化输出的识图模型")
		}
	}
	m, _ := v.(map[string]any)
	if list, ok := v.([]any); ok {
		m = map[string]any{"pages": list}
	}
	for _, key := range []string{"data", "result", "plan"} {
		if nested, ok := m[key].(map[string]any); ok && m["pages"] == nil {
			m = nested
		}
	}
	get := func(keys ...string) string { return remixText(remixValue(m, keys...)) }
	plan.Summary = get("summary", "analysis", "概述")
	plan.StyleName = get("styleName", "style_name", "画风名", "画风名称")
	plan.Style = get("style", "visualStyle", "visual_style", "画风")
	plan.Title = get("title", "noteTitle", "标题")
	plan.Content = get("content", "body", "description", "正文")
	split := func(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune("#＃,，、", r) }
	plan.Tags = strings.FieldsFunc(get("tags", "hashtags", "话题"), split)
	plan.Observations = decodeRemixObservations(remixValue(m, "observations", "imageObservations", "visionObservations", "识图观察"))
	names := map[string]int{}
	chars, _ := remixValue(m, "characters", "roles", "角色").([]any)
	for _, ch := range chars {
		desc := remixText(ch)
		plan.Characters = append(plan.Characters, desc)
		names[desc] = len(plan.Characters)
		if obj, ok := ch.(map[string]any); ok {
			for _, key := range []string{"name", "id"} {
				if s := remixText(obj[key]); s != "" {
					names[s] = len(plan.Characters)
				}
			}
		}
	}
	pages, _ := remixValue(m, "pages", "items", "slides", "分镜").([]any)
	if len(pages) == 0 {
		return plan, bad("识图模型没有返回分镜列表，请确认模型支持图文分析和 JSON 输出")
	}
	if len(pages) > maxRemixImages {
		return plan, bad(fmt.Sprintf("模型返回了 %d 页，超过 %d 页上限，请减少页数后再分析", len(pages), maxRemixImages))
	}
	for _, item := range pages {
		row, _ := item.(map[string]any)
		pageRatio := remixText(remixValue(row, "ratio", "aspectRatio", "aspect_ratio"))
		pageTopo := decodeVisualTopology(remixValue(row, "topology", "layoutSpec", "layout_spec", "layout"), pageRatio)
		pagePanels := decodeVisualPanels(remixValue(row, "panels", "gridPanels", "cells", "画格"), pageTopo)
		if pageTopo != nil || len(pagePanels) > 0 {
			pageTopo = NormalizeVisualTopology(pageTopo, pagePanels, pageRatio)
			pagePanels = NormalizeVisualPanels(pagePanels, pageTopo)
		}
		page := remixPage{
			Title:      remixText(remixValue(row, "title", "name", "标题")),
			Subject:    remixText(remixValue(row, "subject", "prompt", "description", "scene", "画面描述")),
			Copy:       remixText(remixValue(row, "copy", "displayCopy", "text", "画面文字")),
			Ratio:      pageRatio,
			Topology:   pageTopo,
			Panels:     pagePanels,
			HeaderText: remixText(remixValue(row, "headerText", "header_text", "headerOrFooterText", "bannerText", "跨格标题")),
		}
		if str, ok := item.(string); ok {
			page.Subject = strings.TrimSpace(str)
		}
		if page.Subject == "" && len(page.Panels) > 0 {
			var parts []string
			if page.Topology != nil && page.Topology.PanelCount >= 2 {
				parts = append(parts, page.Topology.Label)
			}
			for _, p := range page.Panels {
				if p.Subject != "" {
					parts = append(parts, p.Slot+"："+p.Subject)
				}
			}
			page.Subject = strings.Join(parts, "；")
		}
		cast := row["cast"]
		values, ok := cast.([]any)
		if !ok && cast != nil {
			values = []any{cast}
		}
		for _, x := range values {
			name := remixText(x)
			if id, ok := names[name]; ok {
				page.Cast = append(page.Cast, id)
				continue
			}
			for _, s := range strings.FieldsFunc(name, split) {
				id, err := strconv.Atoi(s)
				if err != nil {
					id = names[s]
				}
				page.Cast = append(page.Cast, id)
			}
		}
		plan.Pages = append(plan.Pages, page)
	}
	for _, page := range plan.Pages {
		if page.Subject != "" {
			return plan, nil
		}
	}
	return plan, bad("没有读到有效画面描述，请确认所选模型支持看图")
}

func remixStringList(v any) []string {
	switch x := v.(type) {
	case []string:
		var out []string
		for _, s := range x {
			if t := strings.TrimSpace(s); t != "" {
				out = append(out, t)
			}
		}
		return out
	case []any:
		var out []string
		for _, item := range x {
			if t := remixText(item); t != "" {
				out = append(out, t)
			}
		}
		return out
	case string:
		var out []string
		for _, part := range strings.FieldsFunc(x, func(r rune) bool {
			return r == ',' || r == '，' || r == '、' || r == ';' || r == '；' || r == '\n'
		}) {
			if t := strings.TrimSpace(part); t != "" {
				out = append(out, t)
			}
		}
		return out
	default:
		return nil
	}
}

func decodeRemixObservations(raw any) []remixObservation {
	list, ok := raw.([]any)
	if !ok || len(list) == 0 {
		return nil
	}
	out := make([]remixObservation, 0, len(list))
	for i, item := range list {
		row, ok := item.(map[string]any)
		if !ok {
			if txt := remixText(item); txt != "" {
				out = append(out, remixObservation{Index: i + 1, MainSubject: txt})
			}
			continue
		}
		idx := i + 1
		if rawIdx := remixValue(row, "index", "imageIndex", "image_index", "序号"); rawIdx != nil {
			switch n := rawIdx.(type) {
			case float64:
				if int(n) > 0 {
					idx = int(n)
				}
			case int:
				if n > 0 {
					idx = n
				}
			case string:
				if parsed, err := strconv.Atoi(strings.TrimSpace(n)); err == nil && parsed > 0 {
					idx = parsed
				}
			}
		}
		obsTopo := decodeVisualTopology(remixValue(row, "topology", "layoutSpec", "layout_spec", "layout"), "")
		obsPanels := decodeVisualPanels(remixValue(row, "panels", "gridPanels", "cells", "画格"), obsTopo)
		if obsTopo != nil || len(obsPanels) > 0 {
			obsTopo = NormalizeVisualTopology(obsTopo, obsPanels, "")
			obsPanels = NormalizeVisualPanels(obsPanels, obsTopo)
		}
		obs := remixObservation{
			Index:              idx,
			SourceImage:        remixText(remixValue(row, "sourceImage", "source_image")),
			MainSubject:        remixText(remixValue(row, "mainSubject", "main_subject", "subject", "content", "description", "画面主体", "主体")),
			VisibleText:        remixText(remixValue(row, "visibleText", "visible_text", "text", "ocr", "可见文字", "图中文字")),
			Palette:            remixStringList(remixValue(row, "palette", "colors", "配色")),
			DetectedCharacters: remixStringList(remixValue(row, "detectedCharacters", "detected_characters", "characters", "人物", "角色")),
			StyleCues:          remixStringList(remixValue(row, "styleCues", "style_cues", "style", "画风特征")),
			Topology:           obsTopo,
			Panels:             obsPanels,
		}
		if obs.MainSubject == "" && obs.VisibleText == "" && len(obs.Palette) == 0 && len(obs.DetectedCharacters) == 0 && len(obs.StyleCues) == 0 && obs.Topology == nil && len(obs.Panels) == 0 {
			continue
		}
		out = append(out, obs)
	}
	return out
}
