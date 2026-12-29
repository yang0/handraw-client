package server

import (
	"encoding/json"
	"strings"
	"testing"
)

const sampleScriptMD = `# 【五点整的回执】
## 场1 内 · 社区服务台 · 傍晚
人物：林遥（我；黑长直低马尾，浅杏针织衫）、办事员、走廊同事

林遥把手写回执拍回窗口台面，食指点住右上角。

林遥（压低声音）：看清楚，我是五点前交的材料。

办事员（推过文件夹）：手写的不算，系统里没你的记录。

[OS] 走廊同事：别吵了，系统后台刚吐出机打回执。

[VO] 林遥：三年了，这次绝不退让。

[SFX] 滋啦。

[画面文字] 机打回执首行：提交时间 16:52

[连续性] 林遥右手攥着机打回执；手写回执仍摊在台面上。

## 场2 外 · 社区服务中心门口 · 傍晚
人物：林遥

16:52的提交时间还在纸上，林遥推开玻璃门走上台阶。

林遥：妹妹，助学金稳了。`

const sampleScriptMDNoTags = `## 场1 内 · 社区服务台 · 傍晚
人物：林遥、办事员

林遥把手写回执拍回窗口台面。

林遥（压低声音）：看清楚，我是五点前交的材料。

办事员抬眼看了一眼挂钟。

办事员：超时了，明年再来吧。`

const sampleScriptTriangle = `1-1 傍晚 内 社区服务台
人物：林遥（我；黑长直、浅杏针织衫）、办事员（蓝制服）
△ 夕阳斜照进空荡的服务大厅。
▲ 林遥把手写回执拍回窗口台面。
林遥（压低声音）：看清楚，我是五点前交的材料。
林遥OS：三年了，这笔账该算清了。
【音效】打印机吐纸声。
【字幕】16:52 提交成功
1-2 夜 外 社区服务中心门口
人物：林遥（浅杏针织衫，手持机打回执）
△ 路灯亮起暖黄的光。
▲ 林遥展平纸条，脸色骤变。
我OS：五点整，谁替我撤的？`

const sampleScriptTriangleNoSFX = `1-1 傍晚 内 社区服务台
人物：林遥、办事员
△ 夕阳斜照进空荡的服务大厅。
▲ 林遥把手写回执拍回窗口台面。
林遥（压低声音）：看清楚，我是五点前交的材料。
办事员：超时了，明年再来吧。`

const sampleProse = `傍晚的社区服务大厅空荡荡的，林遥把退回的牛皮纸文件夹按在台面上。

林遥推开玻璃窗，冷冷说：“你自己写的，四点五十二分。”

“手写的不算。”办事员靠回椅背。`

func TestDetectNovelScriptFormats(t *testing.T) {
	_, promoSample, _ := strings.Cut(novelRewriteFormatInstructions("promo_script"), "格式示例：")
	_, mdSample, _ := strings.Cut(novelRewriteFormatInstructions("script_md"), "格式示例：")
	_, triSample, _ := strings.Cut(novelRewriteFormatInstructions("script_triangle"), "格式示例：")

	cases := []struct {
		name string
		text string
		want string
	}{
		{"promo_builtin_sample", promoSample, ScriptFormatPromo},
		{"promo_minimal", "[画面] 码头\n[旁白] 天亮了。", ScriptFormatPromo},
		{"md_builtin_sample", mdSample, ScriptFormatMD},
		{"md_full", sampleScriptMD, ScriptFormatMD},
		{"md_no_vo_sfx", sampleScriptMDNoTags, ScriptFormatMD},
		{"triangle_builtin_sample", triSample, ScriptFormatTriangle},
		{"triangle_full", sampleScriptTriangle, ScriptFormatTriangle},
		{"triangle_no_sfx", sampleScriptTriangleNoSFX, ScriptFormatTriangle},
		{"prose", sampleProse, ScriptFormatProse},
		{"prose_short", "小说散文，没有分镜。", ScriptFormatProse},
		{"prose_range_minutes", "1-2 分钟后，林遥走回三号窗口前。\n\n“手写的不算。”办事员靠回椅背。", ScriptFormatProse},
		{"prose_range_days", "3-5 天后，社区服务大厅重新贴出公告。\n\n2026-03 北京的傍晚下起了雨。", ScriptFormatProse},
		{"md_ep_heading", "## EP1 内 · 社区服务台 · 傍晚\n人物：林遥、办事员\n\n林遥：看清楚时间。", ScriptFormatMD},
		{"md_ep_spaced_lowercase", "## ep 2 外 · 社区门口 · 夜\n林遥：谁替我撤的？", ScriptFormatMD},
		{"empty", "", ScriptFormatProse},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := detectNovelScriptFormat(tc.text); got != tc.want {
				t.Fatalf("detectNovelScriptFormat got %q, want %q", got, tc.want)
			}
			if tc.text != "" {
				if got := resolveChapterAdaptationFormat("", tc.text, ScriptFormatProse); got != tc.want {
					t.Fatalf("resolveChapterAdaptationFormat got %q, want %q", got, tc.want)
				}
			}
		})
	}
	// Regression check: prose lines starting with numeric ranges must not be parsed as structured script_triangle.
	for _, prose := range []string{
		"1-2 分钟后，林遥把回执重新递进窗口。",
		"3-5 天后，整条街的告示都换了新纸。",
	} {
		if sc := parseNovelScript(prose, 2); sc.IsStructured() || sc.Format() != ScriptFormatProse {
			t.Fatalf("prose misparsed as structured script: format=%q structured=%v for %q", sc.Format(), sc.IsStructured(), prose)
		}
	}
}

func TestScriptMDCanonicalParsingAndComposition(t *testing.T) {
	for _, src := range []string{sampleScriptMD, sampleScriptMDNoTags} {
		raw := scanNovelScript(src)
		if raw.Format() != ScriptFormatMD {
			t.Fatalf("expected script_md, got %q", raw.Format())
		}
		pages := raw.comicPages()
		if pages < 2 || pages > 20 {
			t.Fatalf("expected sensible comicPages in [2,20], got %d", pages)
		}
		if raw.draftLength(src) <= raw.spokenRunes() {
			t.Fatalf("expected draftLength (%d) > spokenRunes (%d) because stage actions are counted", raw.draftLength(src), raw.spokenRunes())
		}
	}

	sc := parseNovelScript(sampleScriptMD, 2)
	if sc.Format() != ScriptFormatMD || !sc.IsStructured() || !sc.HasVisualStaging() {
		t.Fatalf("unexpected script metadata: format=%q structured=%v staging=%v", sc.Format(), sc.IsStructured(), sc.HasVisualStaging())
	}

	// Verify cues on page 1: dialogue, [OS] -> 画外音, [VO] -> 心声 (no speaker prefix leaked), [SFX] -> 音效字.
	var sawOS, sawVO, sawSFX, sawLeadDlg bool
	for _, p := range sc.pages {
		for _, c := range p {
			if strings.Contains(c.text, "林遥：") || strings.Contains(c.text, "走廊同事：") {
				t.Fatalf("speaker prefix leaked into cue text: %+v", c)
			}
			if c.speaker == "16" {
				t.Fatalf("timestamp misparsed as speaker: %+v", c)
			}
			switch {
			case c.kind == "画外音" && c.speaker == "走廊同事" && strings.Contains(c.text, "机打回执"):
				sawOS = true
			case c.kind == "心声" && c.speaker == "林遥" && strings.Contains(c.text, "绝不退让"):
				sawVO = true
			case c.kind == "音效字" && strings.Contains(c.text, "滋啦"):
				sawSFX = true
			case c.kind == "对白气泡" && c.speaker == "林遥" && strings.Contains(c.text, "五点前"):
				sawLeadDlg = true
			}
		}
	}
	if !sawOS || !sawVO || !sawSFX || !sawLeadDlg {
		t.Fatalf("missing parsed cues: os=%v vo=%v sfx=%v dlg=%v pages=%+v", sawOS, sawVO, sawSFX, sawLeadDlg, sc.pages)
	}

	// Visual staging must be preserved in PageVisual, planningText, and pageTopic;
	// [画面文字] is routed as a printable lettering cue (addCue), not non-printed visual staging (#980).
	if v0 := sc.PageVisual(0); !strings.Contains(v0, "社区服务台") || !strings.Contains(v0, "拍回窗口台面") {
		t.Fatalf("page 0 missing visual staging: %q", v0)
	}
	if txt0, _, _ := sc.lettering(BatchSlidePlan{Index: 0}, true, true); !strings.Contains(txt0, "画面文字：「机打回执首行：提交时间 16:52」") {
		t.Fatalf("page 0 missing [画面文字] cue in lettering: %q", txt0)
	}
	if v1 := sc.PageVisual(1); !strings.Contains(v1, "社区服务中心门口") || !strings.Contains(v1, "推开玻璃门") {
		t.Fatalf("page 1 missing visual staging: %q", v1)
	}
	if pt := sc.planningText(); !strings.Contains(pt, "【画面】") || !strings.Contains(pt, "拍回窗口台面") || !strings.Contains(pt, "机打回执") {
		t.Fatalf("planningText missing visual staging or verbatim cues:\n%s", pt)
	}

	// Lettering toggles: narration controls 心声/旁白框, bubble controls 对白气泡/画外音/音效字.
	narrOnly, hasN, hasB := sc.lettering(BatchSlidePlan{Index: 0}, true, false)
	if !hasN || hasB || !strings.Contains(narrOnly, "绝不退让") || strings.Contains(narrOnly, "五点前") || strings.Contains(narrOnly, "别吵了") {
		t.Fatalf("narration-only filter failed: %q (n=%v b=%v)", narrOnly, hasN, hasB)
	}
	bubOnly, hasN, hasB := sc.lettering(BatchSlidePlan{Index: 0}, false, true)
	if hasN || !hasB || !strings.Contains(bubOnly, "五点前") || !strings.Contains(bubOnly, "别吵了") || strings.Contains(bubOnly, "绝不退让") {
		t.Fatalf("bubble-only filter failed: %q (n=%v b=%v)", bubOnly, hasN, hasB)
	}

	// composition() keeps printable lettering in subject and non-printed visual staging in extra.
	sl := BatchSlidePlan{Index: 0, Theme: sc.pageTopic(0)}
	subj, extra, ordered, _, _ := sc.composition(sl, sl.Theme, true, true)
	if !ordered {
		t.Fatalf("expected ordered=true when lettering enabled")
	}
	if strings.Contains(subj, "拍回窗口台面") || strings.Contains(subj, eventMarker) {
		t.Fatalf("visual staging leaked into printable subject: %q", subj)
	}
	if !strings.Contains(subj, "五点前") || !strings.Contains(subj, "绝不退让") {
		t.Fatalf("verbatim lettering missing from subject: %q", subj)
	}
	if !strings.HasPrefix(extra, eventMarker) || !strings.Contains(extra, "拍回窗口台面") {
		t.Fatalf("visual staging missing from extra: %q", extra)
	}

	// Silent mode: ordered=false, subject gets visual staging, muted dialogue must NOT leak.
	silentSubj, silentExtra, silentOrd, _, _ := sc.composition(sl, sl.Theme, false, false)
	if silentOrd || !strings.HasPrefix(silentSubj, eventMarker) || !strings.Contains(silentSubj, "拍回窗口台面") || strings.Contains(silentSubj, "五点前") || !strings.Contains(silentExtra, "无字剧情画面") {
		t.Fatalf("silent composition failed: subj=%q extra=%q ord=%v", silentSubj, silentExtra, silentOrd)
	}

	// bindSlide binds 对白气泡, 画外音, named 心声, and 音效字.
	sc.bindSlide(&sl, 0, map[string]string{"林遥": "c_lin", "办事员": "c_clerk", "走廊同事": "c_col"})
	if len(sl.OnScreenDialogues) < 4 || len(sl.OnScreenSFX) != 1 {
		t.Fatalf("bindSlide missed cues: dlgs=%+v sfx=%+v", sl.OnScreenDialogues, sl.OnScreenSFX)
	}
}

func TestScriptTriangleCanonicalParsingAndNormalization(t *testing.T) {
	for _, tc := range []struct {
		src      string
		minPages int
	}{
		{sampleScriptTriangle, 2},
		{sampleScriptTriangleNoSFX, 1},
	} {
		raw := scanNovelScript(tc.src)
		if raw.Format() != ScriptFormatTriangle {
			t.Fatalf("expected script_triangle, got %q", raw.Format())
		}
		if pages := raw.comicPages(); pages < tc.minPages || pages > 20 {
			t.Fatalf("expected sensible comicPages in [%d,20], got %d", tc.minPages, pages)
		}
	}

	sc := parseNovelScript(sampleScriptTriangle, 2)
	if sc.Format() != ScriptFormatTriangle || !sc.IsStructured() || !sc.HasVisualStaging() {
		t.Fatalf("unexpected triangle metadata: format=%q", sc.Format())
	}

	var sawCharOS, sawLeadOS, sawSFX bool
	for _, p := range sc.pages {
		for _, c := range p {
			if strings.HasSuffix(c.speaker, "OS") {
				t.Fatalf("OS suffix was not stripped from speaker: %+v", c)
			}
			switch {
			case c.kind == "心声" && c.speaker == "林遥" && strings.Contains(c.text, "算清了"):
				sawCharOS = true
			case c.kind == "心声" && c.speaker == "林遥" && strings.Contains(c.text, "谁替我撤"):
				sawLeadOS = true
			case c.kind == "音效字" && strings.Contains(c.text, "打印机"):
				sawSFX = true
			}
		}
	}
	if !sawCharOS || !sawLeadOS || !sawSFX {
		t.Fatalf("missing triangle cues: charOS=%v leadOS=%v sfx=%v pages=%+v", sawCharOS, sawLeadOS, sawSFX, sc.pages)
	}
	if v0 := sc.PageVisual(0); !strings.Contains(v0, "1-1 傍晚 内 社区服务台") || !strings.Contains(v0, "夕阳斜照") || !strings.Contains(v0, "拍回窗口台面") {
		t.Fatalf("triangle page 0 missing visual staging: %q", v0)
	}
	if txt0, _, _ := sc.lettering(BatchSlidePlan{Index: 0}, true, true); !strings.Contains(txt0, "字幕：「16:52 提交成功」") {
		t.Fatalf("triangle page 0 missing 【字幕】 cue in lettering: %q", txt0)
	}
	if v1 := sc.PageVisual(1); !strings.Contains(v1, "1-2 夜 外 社区服务中心门口") || !strings.Contains(v1, "脸色骤变") {
		t.Fatalf("triangle page 1 missing visual staging: %q", v1)
	}
}

func TestVoiceEvidenceAndDialogueStatusAcrossAll4Formats(t *testing.T) {
	chars := []NovelCharacter{
		{ID: "lin", Name: "林遥"},
		{ID: "clerk", Name: "办事员"},
		{ID: "col", Name: "走廊同事"},
		{ID: "boss", Name: "主任"},
	}

	// 1. script_md: [OS] and [VO] attribute to their named speakers.
	vMD := newVoiceEvidence(chars)
	vMD.read(sampleScriptMD)
	if len(vMD.samples["lin"]) == 0 || len(vMD.samples["clerk"]) == 0 || len(vMD.samples["col"]) == 0 || len(vMD.samples["boss"]) != 0 {
		t.Fatalf("script_md voice attribution failed: %+v", vMD.samples)
	}

	// 2. script_triangle: 角色OS： and 我OS： attribute to 林遥 (not "林遥OS").
	vTri := newVoiceEvidence(chars)
	vTri.read("1-1 夜 内 房间\n人物：林遥（我；白衣）、办事员\n▲ 林遥站在窗边。\n林遥OS：不能再等了。\n我 OS：明天一早就出发。")
	if len(vTri.samples["lin"]) != 2 || len(vTri.samples["clerk"]) != 0 {
		t.Fatalf("script_triangle OS attribution failed: %+v", vTri.samples)
	}

	// 3. assetDialogueStatus endpoint across script_md, script_triangle, and prose with unattributed quotes.
	s, cancel := setupTestServer(t, "")
	defer cancel()
	checkStatus := func(text string, want map[string]string) {
		t.Helper()
		rr := doReq(t, s.Handler(), s.Token, "POST", "/api/asset-kits/dialogue-status", map[string]any{
			"characters": chars,
			"text":       text,
		})
		var res struct {
			Statuses map[string]string `json:"statuses"`
		}
		if rr.Code != 200 || json.Unmarshal(rr.Body.Bytes(), &res) != nil {
			t.Fatalf("%d %s", rr.Code, rr.Body.String())
		}
		for id, expected := range want {
			if res.Statuses[id] != expected {
				t.Fatalf("for %q char %s: got %q, want %q (all=%+v)", text, id, res.Statuses[id], expected, res.Statuses)
			}
		}
	}

	// script_md where 走廊同事 only speaks via [OS] and 林遥 only speaks via [VO]: both MUST be "spoken".
	checkStatus("## 场1 内 · 大厅 · 夜\n人物：林遥、走廊同事\n[OS] 走廊同事：别动！\n[VO] 林遥：终于来了。", map[string]string{
		"lin":   "spoken",
		"col":   "spoken",
		"clerk": "silent",
		"boss":  "silent",
	})

	// script_triangle where 林遥 only speaks via 林遥OS： -> MUST be "spoken".
	checkStatus("1-1 夜 内 大厅\n人物：林遥、办事员\n▲ 林遥推开门。\n林遥OS：就是今天。", map[string]string{
		"lin":   "spoken",
		"clerk": "silent",
		"boss":  "silent",
	})

	// prose with action-bridged speech + unattributed quote:
	// 林遥 has attributed action-bridge speech -> "spoken";
	// 办事员 is mentioned alongside an unattributed quote -> "unknown" (NOT false "silent");
	// 主任 is not mentioned at all -> "silent".
	checkStatus("林遥推开玻璃门，冷冷说：“给我看看记录。”\n办事员皱了皱眉。\n“今天不办了。”", map[string]string{
		"lin":   "spoken",
		"clerk": "unknown",
		"boss":  "silent",
	})
}

func TestArtBibleVisualLinesAndWardrobesAcrossFormats(t *testing.T) {
	// 1. script_md visual lines: extracts bare action lines, leaves dialogue & tags intact.
	mdLines, mdItems := extractScriptVisualLines(sampleScriptMD)
	if len(mdItems) != 2 {
		t.Fatalf("expected 2 bare action lines in script_md, got %d: %+v", len(mdItems), mdItems)
	}
	patchedMD := applyScriptVisualUpdates(mdLines, mdItems, map[int]string{
		mdItems[0].LineIdx: "林遥将泛黄的手写回执重重拍在冷白玻璃台面上。",
	})
	if !strings.Contains(patchedMD, "林遥将泛黄的手写回执重重拍在冷白玻璃台面上。") || !strings.Contains(patchedMD, "[OS] 走廊同事：") || !strings.Contains(patchedMD, "[VO] 林遥：") {
		t.Fatalf("script_md art director patch corrupted script:\n%s", patchedMD)
	}

	// 2. script_triangle visual lines: extracts △ (场景) and ▲ (画面) and preserves prefixes.
	triLines, triItems := extractScriptVisualLines(sampleScriptTriangle)
	if len(triItems) != 4 || triItems[0].Kind != "场景" || triItems[0].Prefix != "△" || triItems[1].Kind != "画面" || triItems[1].Prefix != "▲" {
		t.Fatalf("unexpected triangle visual items: %+v", triItems)
	}
	patchedTri := applyScriptVisualUpdates(triLines, triItems, map[int]string{
		triItems[0].LineIdx: "橘红夕阳斜照进空旷服务大厅的玻璃台面。",
		triItems[1].LineIdx: "林遥将折起的手写回执拍在台面中央。",
	})
	if !strings.Contains(patchedTri, "△ 橘红夕阳斜照进空旷服务大厅的玻璃台面。") || !strings.Contains(patchedTri, "▲ 林遥将折起的手写回执拍在台面中央。") || !strings.Contains(patchedTri, "林遥OS：") {
		t.Fatalf("script_triangle art director patch failed:\n%s", patchedTri)
	}

	// 3. prose visual lines: returns 0 items.
	if _, proseItems := extractScriptVisualLines(sampleProse); len(proseItems) != 0 {
		t.Fatalf("expected 0 visual items for prose, got %+v", proseItems)
	}

	// 4. extractScriptCastWardrobes on script_triangle with 1-1 / 1-2 headings & inner commas/顿号.
	ws := extractScriptCastWardrobes("ch1", "回执", sampleScriptTriangle, []string{"林遥"})
	if len(ws) != 2 {
		t.Fatalf("expected 2 wardrobe entries across 1-1 and 1-2, got %d: %+v", len(ws), ws)
	}
	if ws[0].SceneHeading != "1-1 傍晚 内 社区服务台" || !strings.Contains(ws[0].Description, "黑长直、浅杏针织衫") {
		t.Fatalf("scene 1 wardrobe mismatch: %+v", ws[0])
	}
	if ws[1].SceneHeading != "1-2 夜 外 社区服务中心门口" || !strings.Contains(ws[1].Description, "手持机打回执") {
		t.Fatalf("scene 2 wardrobe mismatch: %+v", ws[1])
	}
}
