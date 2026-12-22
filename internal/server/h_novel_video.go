package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/yang0/handraw-client/internal/appdir"
	"github.com/yang0/handraw-client/internal/providers"
	"github.com/yang0/handraw-client/internal/secrets"
	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/store"
)

func novelVideoTimelineDocID(batchID, topicID string) string {
	return fmt.Sprintf("nv_%s_%s", sanitizeName(batchID), sanitizeName(topicID))
}

func (s *Server) loadNovelVideoTimeline(batchID, topicID string) (*NovelVideoTimeline, error) {
	if s.DB == nil {
		return nil, os.ErrNotExist
	}
	doc, err := s.DB.GetDoc(novelVideoDocKind, novelVideoTimelineDocID(batchID, topicID))
	if err != nil {
		return nil, err
	}
	var tl NovelVideoTimeline
	if err := json.Unmarshal(doc.Data, &tl); err != nil {
		return nil, err
	}
	tl.Config = NormalizeNovelVideoConfig(tl.Config)
	return &tl, nil
}

func (s *Server) saveNovelVideoTimeline(tl *NovelVideoTimeline) error {
	if s.DB == nil || tl == nil {
		return nil
	}
	tl.ID = novelVideoTimelineDocID(tl.BatchID, tl.TopicID)
	tl.Config = NormalizeNovelVideoConfig(tl.Config)
	tl.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	raw, err := json.Marshal(tl)
	if err != nil {
		return err
	}
	name := firstStr(strings.TrimSpace(tl.Title), tl.TopicID, "漫剧视频")
	return s.DB.PutDoc(&store.Doc{
		ID:   tl.ID,
		Kind: novelVideoDocKind,
		Name: name,
		Data: raw,
	})
}

// GET /api/canvas/novel/video/config
func (s *Server) canvasNovelVideoConfig(w http.ResponseWriter, r *http.Request) (any, error) {
	ttsKey, ttsSrc := resolveVolcAPIKey()
	arkKey, arkSrc := resolveVolcArkAPIKey()
	ffPath, ffErr := resolveExternalMediaTool("ffmpeg")
	return map[string]any{
		"volcConfigured": ttsKey != "" || arkKey != "",
		"volcSource":     firstStr(arkSrc, ttsSrc),
		"ttsConfigured":  ttsKey != "",
		"ttsSource":      ttsSrc,
		"arkConfigured":  arkKey != "",
		"arkSource":      arkSrc,
		"ffmpegReady":    ffErr == nil && ffPath != "",
		"voices":         BuiltinVolcVoices,
		"audioEngines": []map[string]string{
			{"id": "auto", "label": "🎭 自动优选（优先火山方舟 Seed-Audio-1.5 全景广播剧 · 含动作拟音与配乐）"},
			{"id": "seed_audio_1_5", "label": "🎬 火山方舟 Doubao-Seed-Audio-1.5（全景广播剧对白 + 拟音 + 配乐）"},
			{"id": "seed_tts_2_0", "label": "🎙️ 豆包语音 Seed-TTS-2.0（指定角色音色库逐句拼接）"},
		},
		"bgmMoods": []map[string]string{
			{"id": "auto", "label": "✨ AI 导演自动推荐（按题材与剧情自由配器与情绪弧线 · 推荐）"},
			{"id": "palace_suspense", "label": "🏮 古风悬疑（古琴低音弦与空灵泛音）"},
			{"id": "epic_tension", "label": "⚔️ 燃战对峙（低频脉冲与张力弦垫）"},
			{"id": "warm_melancholy", "label": "🍂 质朴叙事（竹笛温润泛音与情绪留白）"},
			{"id": "mystery_night", "label": "🌙 诡谲暗夜（深潜悬念低频）"},
			{"id": "custom", "label": "🎵 自选本地音乐文件 (.mp3/.wav)"},
			{"id": "none", "label": "🔇 不叠加背景配乐"},
		},
		"atmospheres": []map[string]string{
			{"id": "auto", "label": "✨ 按场景语义自动匹配（雪/雨/火星/烛火/微尘）"},
			{"id": "snow", "label": "❄️ 寒夜飘雪"},
			{"id": "rain", "label": "🌧️ 疾风细雨"},
			{"id": "embers", "label": "🔥 炭火余烬"},
			{"id": "candle", "label": "🕯️ 孤烛暖影"},
			{"id": "dust", "label": "✨ 浮光微尘"},
			{"id": "none", "label": "🚫 无粒子叠加"},
		},
	}, nil
}

// POST /api/canvas/novel/video/secret
func (s *Server) canvasNovelVideoSecret(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		APIKey    string `json:"apiKey"`
		ArkAPIKey string `json:"arkApiKey"`
		Clear     bool   `json:"clear"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	if body.Clear {
		_ = secrets.Delete(secrets.VolcengineTTSKey)
		_ = secrets.Delete(secrets.VolcengineArkKey)
		tk, ts := resolveVolcAPIKey()
		ak, as := resolveVolcArkAPIKey()
		return map[string]any{
			"ok":             true,
			"volcConfigured": tk != "" || ak != "",
			"volcSource":     firstStr(as, ts),
			"ttsConfigured":  tk != "",
			"arkConfigured":  ak != "",
		}, nil
	}
	cleanTTS := strings.TrimSpace(body.APIKey)
	cleanArk := strings.TrimSpace(body.ArkAPIKey)
	if cleanTTS == "" && cleanArk == "" {
		return nil, bad("请输入火山方舟 API Key（ARK_API_KEY）或豆包语音 API Key（VOLC_API_KEY）")
	}
	if cleanTTS != "" {
		if err := secrets.Set(secrets.VolcengineTTSKey, cleanTTS); err != nil {
			return nil, err
		}
	}
	if cleanArk != "" {
		if err := secrets.Set(secrets.VolcengineArkKey, cleanArk); err != nil {
			return nil, err
		}
	}
	tk, ts := resolveVolcAPIKey()
	ak, as := resolveVolcArkAPIKey()
	return map[string]any{
		"ok":             true,
		"volcConfigured": tk != "" || ak != "",
		"volcSource":     firstStr(as, ts),
		"ttsConfigured":  tk != "",
		"arkConfigured":  ak != "",
	}, nil
}

// POST /api/canvas/novel/video/design-voices
// Uses the configured text LLM (with deterministic fallback) to design bespoke narrator and/or
// character vocal profiles (voicePrompt, voiceId, auditionLine, reason) tailored to the novel (#348).
func (s *Server) canvasNovelVideoDesignVoices(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Target                   string      `json:"target"` // all | narrator | character
		CharacterID              string      `json:"characterId"`
		Bible                    *NovelBible `json:"bible"`
		SampleText               string      `json:"sampleText"`
		ModelRef                 string      `json:"modelRef"`
		CurrentNarratorVoiceID   string      `json:"currentNarratorVoiceId"`
		CurrentNarratorVoiceDesc string      `json:"currentNarratorVoicePrompt"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}

	target := strings.ToLower(strings.TrimSpace(body.Target))
	if target != "narrator" && target != "character" {
		target = "all"
	}
	var bible *NovelBible
	if body.Bible != nil {
		bible = NormalizeNovelBible(body.Bible)
	}
	if bible == nil {
		bible = &NovelBible{Title: "未命名小说", NarrativePOV: "first_person"}
	}

	type designedNarrator struct {
		VoiceID      string `json:"voiceId"`
		VoicePrompt  string `json:"voicePrompt"`
		AuditionLine string `json:"auditionLine"`
		Reason       string `json:"reason"`
	}
	type designedCharacter struct {
		ID           string `json:"id"`
		Name         string `json:"name"`
		VoiceID      string `json:"voiceId"`
		VoicePrompt  string `json:"voicePrompt"`
		AuditionLine string `json:"auditionLine"`
		Reason       string `json:"reason"`
	}

	// Filter target characters
	var targetChars []NovelCharacter
	if target == "all" || target == "character" {
		for _, ch := range bible.Characters {
			if target == "character" && strings.TrimSpace(body.CharacterID) != "" && ch.ID != strings.TrimSpace(body.CharacterID) {
				continue
			}
			if strings.TrimSpace(ch.Name) == "" {
				continue
			}
			targetChars = append(targetChars, ch)
		}
	}

	// Build deterministic baseline first so response is ALWAYS rich & reliable even without LLM!
	wantFemaleNarr := strings.Contains(strings.ToLower(body.CurrentNarratorVoiceID), "female") ||
		(body.CurrentNarratorVoiceID == "" && bible.NarrativePOV == "first_person" &&
			(strings.Contains(bible.Genre, "言情") || strings.Contains(bible.Genre, "宫斗") || strings.Contains(bible.Genre, "大女主") ||
				(len(bible.Characters) > 0 && strings.Contains(bible.Characters[0].RoleTag, "女主"))))
	baseNarrVoiceID := DefaultVolcNarratorVoice
	baseNarrPrompt := fmt.Sprintf("二十八岁青年男性说书人，低沉磁性男中音，吐字干净沉稳、带%s氛围与悬念呼吸感", firstStr(bible.Genre, "古风叙事"))
	baseNarrLine := fmt.Sprintf("那天夜里的风很凉，没人知道，关于《%s》的故事，其实早在那句话出口前就改写了结局。", firstStr(bible.Title, "这场风波"))
	if wantFemaleNarr {
		baseNarrVoiceID = "zh_female_vv_uranus_bigtts"
		baseNarrPrompt = fmt.Sprintf("二十五岁青年女性讲述者，清冷细腻女声，克制而富有%s电影独白张力，尾音微沉", firstStr(bible.Genre, "叙事"))
		baseNarrLine = "三年前我以为自己早已看透世态炎凉，直到门扉推开的那一刻，才明白这一局才刚刚开始。"
	}
	narrResult := designedNarrator{
		VoiceID:      baseNarrVoiceID,
		VoicePrompt:  baseNarrPrompt,
		AuditionLine: baseNarrLine,
		Reason:       "依据小说题材、年代基调与叙事视角匹配的高质感旁白声线",
	}

	assigned := map[string]string{}
	charResults := make([]designedCharacter, 0, len(targetChars))
	for _, ch := range targetChars {
		vid := resolveCharacterVoice(ch, baseNarrVoiceID, assigned)
		vp := describeCharacterVocalProfile(ch)
		line := fmt.Sprintf("我是%s，这件事既然到了我手里，就没有半途而废的道理。", ch.Name)
		if strings.Contains(ch.RoleTag, "反派") || strings.Contains(ch.Appearance, "阴鸷") {
			line = "呵，区区小事也敢拿来敷衍我，你最好想清楚再开口。"
		} else if strings.Contains(ch.RoleTag, "父") || strings.Contains(ch.Name, "爹") || strings.Contains(ch.Name, "父") {
			line = "行，这事就这么定了，往后靠你自己。"
		} else if strings.Contains(ch.Name, "叔") || strings.Contains(ch.Appearance, "富态") {
			line = "这孩子听话懂事，机会五年才有一回，错过了可就再也遇不上了。"
		}
		charResults = append(charResults, designedCharacter{
			ID:           ch.ID,
			Name:         ch.Name,
			VoiceID:      vid,
			VoicePrompt:  vp,
			AuditionLine: line,
			Reason:       "按人物年龄、身份定位与性格气质自动匹配",
		})
	}

	// Build available Seed-TTS-2.0 speaker catalog for LLM reference
	var voiceCatalogSb strings.Builder
	for _, v := range BuiltinVolcVoices {
		fmt.Fprintf(&voiceCatalogSb, "- %s (%s): %s\n", v.ID, v.Name, v.Desc)
	}

	var userPrompt strings.Builder
	fmt.Fprintf(&userPrompt, "【小说书名】%s\n", bible.Title)
	if bible.Genre != "" {
		fmt.Fprintf(&userPrompt, "【题材风格】%s\n", bible.Genre)
	}
	if bible.EraSpec != "" {
		fmt.Fprintf(&userPrompt, "【年代与世界观】%s\n", bible.EraSpec)
	}
	if bible.WorldSummary != "" {
		fmt.Fprintf(&userPrompt, "【故事氛围】%s\n", firstNRunes(bible.WorldSummary, 220))
	}
	fmt.Fprintf(&userPrompt, "【叙事视角】%s\n", bible.NarrativePOV)
	if strings.TrimSpace(body.SampleText) != "" {
		fmt.Fprintf(&userPrompt, "【原文节选】\n%s\n", firstNRunes(strings.TrimSpace(body.SampleText), 700))
	}
	if len(targetChars) > 0 {
		userPrompt.WriteString("【需要设计声线的角色列表】\n")
		for _, ch := range targetChars {
			fmt.Fprintf(&userPrompt, "- id=%q name=%q roleTag=%q appearance=%q baseFeatures=%q\n",
				ch.ID, ch.Name, ch.RoleTag, firstNRunes(ch.Appearance, 80), firstNRunes(ch.BaseFeatures, 60))
		}
	}

	sysPrompt := fmt.Sprintf(`你是顶级有声广播剧与动态漫配音导演。请根据小说题材、时代质感与人物性格，设计辨识度极高的「旁白声线」与「角色声线方案」（同时服务于火山方舟 Seed-Audio-1.5 自然语言声线塑造 + 豆包 Seed-TTS-2.0 音色库映射）。

【可用 Seed-TTS-2.0 基础音色库】：
%s

【设计铁律】：
1. voicePrompt（20~48字中文声线描述）：必须写清「性别 + 具体年龄段 + 音质质感（如低沉微哑/尚未变声清亮男童音/清亮干脆/圆滑洪亮/清冷克制）+ 语速节奏与情绪底色」，让不同角色之间拉开明显听感差异，绝不千篇一律！
   - 注意：若角色本身是 8~13 岁男孩（如《凡人修仙传》开篇十岁的韩立），其角色 voicePrompt 必须明确写清「十岁质朴男童音、尚未变声、音调偏高清亮稚嫩」，避免模型配成成年男声；而独立旁白若未绑定主角，则可按成年讲述者设计。
2. auditionLine（18~36字试听台词）：写一句极有画面感、贴合该人物/小说当下情境的口语试听句，不要使用省略号“……”或破折号“——”（改用逗号、句号、感叹号）。
3. voiceId：必须从上方音色库 ID 中选最贴合的一个。
4. 严格只输出合法 JSON 对象：
{
  "narrator": {
    "voiceId": "音色ID",
    "voicePrompt": "20~48字旁白声线描述",
    "auditionLine": "18~36字旁白试听台词",
    "reason": "15字以内设计理由"
  },
  "characters": [
    {
      "id": "原角色id",
      "name": "原角色name",
      "voiceId": "音色ID",
      "voicePrompt": "20~48字角色声线描述",
      "auditionLine": "18~36字角色试听台词",
      "reason": "15字以内设计理由"
    }
  ]
}`, voiceCatalogSb.String())

	validVoiceID := map[string]bool{}
	for _, v := range BuiltinVolcVoices {
		validVoiceID[v.ID] = true
	}

	chatRes, err := s.executeHostChatWithJSONFallback(r.Context(), hostChatRequest{
		ModelRef:   strings.TrimSpace(body.ModelRef),
		Scene:      "canvas",
		Capability: "text",
		System:     sysPrompt,
		Messages:   []providers.ChatMessage{{Role: "user", Content: userPrompt.String()}},
		JSONMode:   true,
	})
	sourceMode := "fallback"
	if err == nil {
		cand := extractJSON(asString(chatRes["text"]))
		var parsed struct {
			Narrator   *designedNarrator   `json:"narrator"`
			Characters []designedCharacter `json:"characters"`
		}
		if cand != "" && json.Unmarshal([]byte(cand), &parsed) == nil {
			sourceMode = "ai"
			if parsed.Narrator != nil && strings.TrimSpace(parsed.Narrator.VoicePrompt) != "" {
				if validVoiceID[strings.TrimSpace(parsed.Narrator.VoiceID)] {
					narrResult.VoiceID = strings.TrimSpace(parsed.Narrator.VoiceID)
				}
				narrResult.VoicePrompt = strings.TrimSpace(parsed.Narrator.VoicePrompt)
				if strings.TrimSpace(parsed.Narrator.AuditionLine) != "" {
					narrResult.AuditionLine = cleanSpokenLineForSeedAudio(parsed.Narrator.AuditionLine)
				}
				if strings.TrimSpace(parsed.Narrator.Reason) != "" {
					narrResult.Reason = strings.TrimSpace(parsed.Narrator.Reason)
				}
			}
			byID := map[string]designedCharacter{}
			byName := map[string]designedCharacter{}
			for _, c := range parsed.Characters {
				if c.ID != "" {
					byID[c.ID] = c
				}
				if c.Name != "" {
					byName[strings.TrimSpace(c.Name)] = c
				}
			}
			for i := range charResults {
				hit, ok := byID[charResults[i].ID]
				if !ok {
					hit, ok = byName[strings.TrimSpace(charResults[i].Name)]
				}
				if !ok {
					continue
				}
				if validVoiceID[strings.TrimSpace(hit.VoiceID)] {
					charResults[i].VoiceID = strings.TrimSpace(hit.VoiceID)
				}
				if strings.TrimSpace(hit.VoicePrompt) != "" {
					charResults[i].VoicePrompt = strings.TrimSpace(hit.VoicePrompt)
				}
				if strings.TrimSpace(hit.AuditionLine) != "" {
					charResults[i].AuditionLine = cleanSpokenLineForSeedAudio(hit.AuditionLine)
				}
				if strings.TrimSpace(hit.Reason) != "" {
					charResults[i].Reason = strings.TrimSpace(hit.Reason)
				}
			}
		}
	}

	resp := map[string]any{
		"source": sourceMode,
		"target": target,
	}
	if target == "all" || target == "narrator" {
		resp["narrator"] = narrResult
	}
	if target == "all" || target == "character" {
		resp["characters"] = charResults
	}
	return resp, nil
}

// POST /api/canvas/novel/video/audition
// Supports live auditioning via Volcengine Ark Doubao-Seed-Audio-1.5 (honoring bespoke voicePrompt!)
// with automatic fallback to Seed-TTS-2.0 (#348).
func (s *Server) canvasNovelVideoAudition(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		KitID         string  `json:"kitId"`
		CharacterID   string  `json:"characterId"`
		VoiceID       string  `json:"voiceId"`
		VoicePrompt   string  `json:"voicePrompt"`
		Role          string  `json:"role"`          // narrator | character
		CharacterName string  `json:"characterName"` // optional
		AudioEngine   string  `json:"audioEngine"`   // auto | seed_audio_1_5 | seed_tts_2_0
		Text          string  `json:"text"`
		Speed         float64 `json:"speed"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	var key string
	if body.KitID != "" || body.CharacterID != "" {
		if _, err := s.auditionCharacter(body.KitID, body.CharacterID); err != nil {
			return nil, err
		}
		key = characterAuditionKey(body.KitID, body.CharacterID)
	}
	arkKey, _ := resolveVolcArkAPIKey()
	ttsKey, _ := resolveVolcAPIKey()
	if arkKey == "" && ttsKey == "" {
		return nil, bad("请先配置火山方舟 ARK_API_KEY 或豆包语音 API Key")
	}

	vid := firstStr(strings.TrimSpace(body.VoiceID), DefaultVolcNarratorVoice)
	sample := strings.TrimSpace(body.Text)
	if sample == "" {
		for _, v := range BuiltinVolcVoices {
			if v.ID == vid && v.SampleText != "" {
				sample = v.SampleText
				break
			}
		}
		if sample == "" {
			sample = "风雪推开残门，这一局，才刚刚开始。"
		}
	}
	spd := body.Speed
	if spd <= 0.6 || spd > 1.5 {
		spd = 1.05
	}

	audDir := filepath.Join(dataRoot(), "auditions")
	if err := os.MkdirAll(audDir, 0755); err != nil {
		return nil, bad("无法创建试听音频目录，请检查数据目录权限")
	}
	// Explicit workbench generation must not return an older take with
	// identical parameters. Ordinary timeline requests keep their cache.
	var take string
	if key != "" {
		take = filepath.Join(audDir, "role_"+newShortID()+".mp3")
	}

	enginePref := strings.ToLower(strings.TrimSpace(body.AudioEngine))
	voicePrompt := strings.TrimSpace(body.VoicePrompt)
	if enginePref == "seed_audio_1_5" && arkKey == "" {
		return nil, bad("自定义声音描述需要配置火山方舟 API Key")
	}
	useSeedAudio := arkKey != "" && enginePref != "seed_tts_2_0" && (voicePrompt != "" || ttsKey == "" || enginePref == "seed_audio_1_5")

	if useSeedAudio {
		if voicePrompt == "" {
			voicePrompt = defaultNarratorVoicePromptForID(vid)
		}
		clipPath, durMs, err := s.synthesizeSeedAudio15Audition(
			r.Context(), arkKey, audDir, voicePrompt,
			firstStr(strings.TrimSpace(body.Role), "narrator"),
			strings.TrimSpace(body.CharacterName),
			sample, spd, take,
		)
		if err == nil {
			if err := s.rememberAudition(key, clipPath, sample); err != nil {
				return nil, err
			}
			return map[string]any{
				"audioPath":   clipPath,
				"durationMs":  durMs,
				"voiceId":     vid,
				"voicePrompt": voicePrompt,
				"engine":      "seed_audio_1_5",
				"text":        sample,
			}, nil
		}
		if ttsKey == "" || enginePref == "seed_audio_1_5" {
			return nil, bad(err.Error())
		}
	}

	if ttsKey == "" {
		return nil, bad("请先配置火山引擎语音合成 API Key")
	}
	clipPath, durMs, err := s.synthVolcSeedTTS(r.Context(), ttsKey, vid, sample, spd, take)
	if err != nil {
		return nil, bad(err.Error())
	}
	dst := filepath.Join(audDir, filepath.Base(clipPath))
	if take == "" && !auditionExists(dst) {
		if _, err := copyFileAtomic(clipPath, dst, 0644); err != nil {
			return nil, bad("未能保存试听音频，请检查数据目录空间和权限")
		}
	}
	clipPath = dst
	if err := s.rememberAudition(key, clipPath, sample); err != nil {
		return nil, err
	}
	return map[string]any{
		"audioPath":   clipPath,
		"durationMs":  durMs,
		"voiceId":     vid,
		"voicePrompt": voicePrompt,
		"engine":      "seed_tts_2_0",
		"text":        sample,
	}, nil
}

// GET /api/canvas/novel/video/{batchId}/{topicId}
func (s *Server) canvasNovelVideoGet(w http.ResponseWriter, r *http.Request) (any, error) {
	batchID := strings.TrimSpace(r.PathValue("batchId"))
	topicID := strings.TrimSpace(r.PathValue("topicId"))
	tl, err := s.loadNovelVideoTimeline(batchID, topicID)
	if err != nil {
		return map[string]any{"timeline": nil}, nil
	}
	return map[string]any{"timeline": tl}, nil
}

// PUT /api/canvas/novel/video/{batchId}/{topicId}
func (s *Server) canvasNovelVideoPut(w http.ResponseWriter, r *http.Request) (any, error) {
	batchID := strings.TrimSpace(r.PathValue("batchId"))
	topicID := strings.TrimSpace(r.PathValue("topicId"))
	var body struct {
		Timeline NovelVideoTimeline `json:"timeline"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	tl := body.Timeline
	tl.BatchID = batchID
	tl.TopicID = topicID
	if err := s.saveNovelVideoTimeline(&tl); err != nil {
		return nil, err
	}
	return map[string]any{"timeline": tl}, nil
}

type slideWithPath struct {
	SlideIndex int
	Slide      BatchSlidePlan
	ImagePath  string
}

func (s *Server) collectReadySlidesForVideo(b *XHSBatchDoc, it BatchTopicItem) []slideWithPath {
	runner := s.xhsBatch()
	resolved := runner.resolveTopicSlideImages(it)
	var out []slideWithPath
	for idx, im := range resolved {
		if im == nil || im.Status != "done" || strings.TrimSpace(im.Path) == "" {
			continue
		}
		if st, err := os.Stat(im.Path); err != nil || st.IsDir() {
			continue
		}
		var sl BatchSlidePlan
		if idx < len(it.PlanSlides) {
			sl = it.PlanSlides[idx]
		} else {
			sl = BatchSlidePlan{Index: idx, Theme: im.Theme}
		}
		out = append(out, slideWithPath{
			SlideIndex: idx,
			Slide:      sl,
			ImagePath:  im.Path,
		})
	}
	return out
}

// POST /api/canvas/novel/video/plan
func (s *Server) canvasNovelVideoPlan(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		BatchID string           `json:"batchId"`
		TopicID string           `json:"topicId"`
		Bible   *NovelBible      `json:"bible"`
		Config  NovelVideoConfig `json:"config"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	tl, err := s.planEpisodeVideoTimeline(r.Context(), body.BatchID, body.TopicID, body.Bible, body.Config)
	if err != nil {
		return nil, err
	}
	return map[string]any{"timeline": tl}, nil
}

func (s *Server) planEpisodeVideoTimeline(
	ctx context.Context,
	batchID, topicID string,
	overrideBible *NovelBible,
	rawCfg NovelVideoConfig,
) (*NovelVideoTimeline, error) {
	runner := s.xhsBatch()
	b, err := runner.loadDoc(batchID)
	if err != nil {
		return nil, bad("未找到关联的推文批次，请先在「4. 漫画推文导演台」生成分镜与配图")
	}
	var targetItem *BatchTopicItem
	for i := range b.Items {
		if topicID == "" || b.Items[i].ID == topicID {
			if len(s.collectReadySlidesForVideo(b, b.Items[i])) > 0 {
				targetItem = &b.Items[i]
				break
			}
		}
	}
	if targetItem == nil {
		return nil, bad("该集尚未生成已完成的配图，请先在「4. 漫画推文导演台」完成出图后再规划视频")
	}

	if ctx.Value(videoTaskKey{}) != (videoTaskKey{batchID, targetItem.ID}) {
		var finish func()
		ctx, finish, err = s.beginVideoTask(ctx, batchID, targetItem.ID, "正在对齐分镜与台词")
		if err != nil {
			return nil, err
		}
		defer finish()
	}
	readySlides := s.collectReadySlidesForVideo(b, *targetItem)
	cfg := NormalizeNovelVideoConfig(rawCfg)
	bible := b.NovelBible
	if overrideBible != nil && len(overrideBible.Characters) > 0 {
		bible = NormalizeNovelBible(overrideBible)
	}

	// Map character IDs & names to consistent Volcengine voices!
	assignedVoices := map[string]string{}
	charVoiceMap := map[string]string{}
	charByID := map[string]NovelCharacter{}
	charByName := map[string]NovelCharacter{}
	if bible != nil {
		// Propagate Bible narrator casting into video config (including character-bound narrator like 韩立) (#349)
		if bible.NarratorMode == "character" && strings.TrimSpace(bible.NarratorCharacterID) != "" {
			for _, ch := range bible.Characters {
				if ch.ID == strings.TrimSpace(bible.NarratorCharacterID) || strings.EqualFold(strings.TrimSpace(ch.Name), strings.TrimSpace(bible.NarratorCharacterID)) {
					if effVID := ch.EffectiveVoiceID(); effVID != "" {
						cfg.NarratorVoiceID = effVID
					}
					if effVP := ch.EffectiveVoicePrompt(); effVP != "" {
						cfg.NarratorVoicePrompt = effVP
					}
					break
				}
			}
		} else {
			if strings.TrimSpace(bible.NarratorVoiceID) != "" && cfg.NarratorVoiceID == DefaultVolcNarratorVoice {
				cfg.NarratorVoiceID = strings.TrimSpace(bible.NarratorVoiceID)
			}
			if strings.TrimSpace(bible.NarratorVoicePrompt) != "" && strings.TrimSpace(cfg.NarratorVoicePrompt) == "" {
				cfg.NarratorVoicePrompt = strings.TrimSpace(bible.NarratorVoicePrompt)
			}
		}
		for _, ch := range bible.Characters {
			vid := resolveCharacterVoice(ch, cfg.NarratorVoiceID, assignedVoices)
			charVoiceMap[ch.ID] = vid
			charByID[ch.ID] = ch
			if nm := strings.TrimSpace(ch.Name); nm != "" {
				charByName[nm] = ch
			}
		}
	}

	// Ask LLM (with deterministic local fallback) to craft multi-cast emotional beats, scene Foley & score arc!
	beatsBySlide, foleyBySlide, scoreDir := s.generateEpisodeBeatsWithAIFallback(ctx, b, *targetItem, readySlides, bible, cfg, charVoiceMap, charByID, charByName)

	shots := make([]NovelVideoShot, 0, len(readySlides))
	prevPreset := ""
	for idx, sw := range readySlides {
		rgba, _ := loadSlideRGBA(sw.ImagePath)
		sceneHint := sw.Slide.Theme + " " + sw.Slide.Title
		if bible != nil && sw.Slide.SceneID != "" {
			for _, sc := range bible.Scenes {
				if sc.ID == sw.Slide.SceneID {
					sceneHint += " " + sc.Name + " " + sc.Description
					break
				}
			}
		}
		preset, panelCnt, impactFlash, bands := buildShotCameraChoreography(
			rgba,
			firstStr(sw.Slide.Layout, b.VisualConfig.Layout),
			sw.Slide.Role,
			sw.Slide.VisualKind,
			sceneHint,
			cfg.PresentationMode,
			idx,
			len(readySlides),
			prevPreset,
		)
		prevPreset = preset
		atmos := inferShotAtmosphere(cfg.AtmosphereMode, sceneHint, idx)

		slideBeats := beatsBySlide[idx]
		if len(slideBeats) == 0 {
			slideBeats = buildLocalSlideBeats(sw.Slide, idx, len(readySlides), *targetItem, cfg, charVoiceMap, charByID, charByName)
		}
		onDlgs, onSFX := extractSlideOnScreenAudioCues(sw.Slide, charByID, charByName)
		tmpShot := NovelVideoShot{Atmosphere: atmos, Beats: slideBeats}
		sceneFoley := firstStr(strings.TrimSpace(foleyBySlide[idx]), extractLocalSlideFoley(sw.Slide.Theme, atmos), inferFoleyFromBeatsAndAtmosphere(tmpShot, idx == 0))
		slideBeats, sceneFoley = enforceOnScreenAudioSync(idx, slideBeats, sceneFoley, onDlgs, onSFX, cfg, charVoiceMap, charByID, charByName)

		shots = append(shots, NovelVideoShot{
			Index:             idx,
			SlideIndex:        sw.SlideIndex,
			Role:              sw.Slide.Role,
			VisualKind:        sw.Slide.VisualKind,
			Layout:            firstStr(sw.Slide.Layout, b.VisualConfig.Layout),
			ImagePath:         sw.ImagePath,
			CameraPreset:      preset,
			SpotlightMode:     cfg.SpotlightMode,
			SceneFoley:        sceneFoley,
			OnScreenDialogues: onDlgs,
			OnScreenSFX:       onSFX,
			ReadingBands:      bands,
			Atmosphere:        atmos,
			ImpactFlash:       impactFlash,
			PanelCount:        panelCnt,
			Beats:             slideBeats,
		})
	}

	// Populate draft timing estimates so interactive preview works even before TTS runs!
	populateEstimatedDraftTimings(&shots)

	bibleGenre := ""
	if bible != nil {
		bibleGenre = bible.Genre
	}
	hookBanner := firstStr(strings.TrimSpace(targetItem.OpeningHook), strings.TrimSpace(targetItem.Topic))
	tl := &NovelVideoTimeline{
		ID:              novelVideoTimelineDocID(b.ID, targetItem.ID),
		BatchID:         b.ID,
		TopicID:         targetItem.ID,
		Title:           firstStr(strings.TrimSpace(targetItem.Topic), b.Title, "小说漫剧短片"),
		OpeningHookText: firstNRunes(hookBanner, 22),
		ScoreDirection:  firstStr(strings.TrimSpace(scoreDir), defaultScoreDirectionForMood(cfg.BGMMood, bibleGenre)),
		Config:          cfg,
		Shots:           shots,
		TotalDurationMs: shots[len(shots)-1].EndMs,
		Status:          "draft",
	}
	if ctx.Err() != nil {
		return nil, bad("任务已停止")
	}
	if err := s.saveNovelVideoTimeline(tl); err != nil {
		return nil, err
	}
	return tl, nil
}

func populateEstimatedDraftTimings(shots *[]NovelVideoShot) {
	cursor := 0
	total := len(*shots)
	for i := range *shots {
		sh := &(*shots)[i]
		sh.StartMs = cursor
		isFastHook := i < 3 && i < total-1
		for j := range sh.Beats {
			bt := &sh.Beats[j]
			dur := bt.AudioDurMs
			if dur <= 0 {
				runes := maxInt(3, utf8.RuneCountInString(bt.Text))
				effSpd := bt.Speed
				if effSpd <= 0 {
					if isFastHook {
						effSpd = 1.04
					} else {
						effSpd = 1.01
					}
				}
				dur = int(float64(runes) * 212.0 / math.Max(0.8, effSpd))
			}
			bt.StartMs = cursor
			bt.EndMs = cursor + dur
			pauseMs := int(math.Round(bt.PauseAfterSec * 1000))
			if isFastHook {
				if pauseMs < 180 {
					pauseMs = 240
				}
			} else {
				if pauseMs < 220 {
					pauseMs = 300
				}
			}
			cursor = bt.EndMs + pauseMs
		}
		if cursor == sh.StartMs {
			if isFastHook {
				cursor += 2500
			} else {
				cursor += 3000
			}
		}
		sh.EndMs = cursor
		sh.DurationMs = sh.EndMs - sh.StartMs
	}
}

// compactClauseRunes trims pure narrator filler cleanly at a natural Chinese punctuation boundary
// within [minR, maxR] runes so early shots stay brisk without awkward mid-phrase cuts (#387).
func compactClauseRunes(s string, minR, maxR int) string {
	s = strings.TrimSpace(s)
	rs := []rune(s)
	if len(rs) <= maxR {
		return s
	}
	bestStop := -1
	for i := minR; i <= maxR && i < len(rs); i++ {
		switch rs[i] {
		case '。', '！', '？', '；', '，', '、', '：':
			bestStop = i
		}
		if bestStop >= minR && (rs[i] == '。' || rs[i] == '！' || rs[i] == '？') {
			break
		}
	}
	if bestStop >= minR {
		out := strings.TrimRight(string(rs[:bestStop+1]), "，、：； ")
		if !strings.HasSuffix(out, "。") && !strings.HasSuffix(out, "！") && !strings.HasSuffix(out, "？") {
			out += "。"
		}
		return out
	}
	return strings.TrimRight(string(rs[:maxR]), "，、：； ") + "。"
}

// trimExcessNarratorForPacing keeps 100% of character & on-screen dialogue beats untouched
// and preserves fluent natural narrator sentences intact (only capping extreme run-on walls
// >38 runes on opening 3 slides or >54 runes on mid/late slides) so narration never sounds
// chopped or telegraphic (#387, #393).
func trimExcessNarratorForPacing(slideIdx, totalSlides int, beats []NovelAudioBeat, onDlgs []SlideOnScreenDialogue) []NovelAudioBeat {
	if len(beats) == 0 {
		return beats
	}
	isFastHook := slideIdx < 3 && (totalSlides <= 3 || slideIdx < totalSlides-1)
	maxPureNarrRunes := 54
	minClauseRunes := 30
	if isFastHook {
		maxPureNarrRunes = 38
		minClauseRunes = 20
	}
	matchesOnScreenDlg := func(txt string) bool {
		nb := normalizeComparableSpeech(txt)
		if nb == "" {
			return false
		}
		for _, d := range onDlgs {
			nd := normalizeComparableSpeech(d.Line)
			if nd != "" && (strings.Contains(nb, nd) || strings.Contains(nd, nb)) {
				return true
			}
		}
		return false
	}

	out := make([]NovelAudioBeat, 0, len(beats))
	keptPureNarr := 0
	for _, bt := range beats {
		if bt.SpeakerRole == "character" || matchesOnScreenDlg(bt.Text) {
			out = append(out, bt)
			continue
		}
		// Allow up to 2 fluent narrator beats per slide so contextual transitions are never dropped.
		if keptPureNarr >= 2 {
			continue
		}
		if utf8.RuneCountInString(bt.Text) > maxPureNarrRunes {
			bt.Text = compactClauseRunes(bt.Text, minClauseRunes, maxPureNarrRunes)
		}
		keptPureNarr++
		out = append(out, bt)
	}
	if len(out) == 0 {
		return beats[:1]
	}
	return out
}

func (s *Server) generateEpisodeBeatsWithAIFallback(
	ctx context.Context,
	b *XHSBatchDoc,
	it BatchTopicItem,
	slides []slideWithPath,
	bible *NovelBible,
	cfg NovelVideoConfig,
	charVoiceMap map[string]string,
	charByID map[string]NovelCharacter,
	charByName map[string]NovelCharacter,
) (map[int][]NovelAudioBeat, map[int]string, string) {
	out := make(map[int][]NovelAudioBeat, len(slides))
	foleyOut := make(map[int]string, len(slides))
	scoreDirection := ""

	var charDesc strings.Builder
	if bible != nil && cfg.DialogueEnabled {
		for _, ch := range bible.Characters {
			fmt.Fprintf(&charDesc, "- characterId=%q 姓名=%q 定位=%q 外貌特征=%q\n", ch.ID, ch.Name, firstStr(ch.RoleTag, "角色"), firstNRunes(ch.Appearance, 40))
		}
	}

	var slideDesc strings.Builder
	for i, sw := range slides {
		cleanTheme := stripMetaPromptsFromSlideTheme(sw.Slide.Theme)
		onDlgs, onSFX := extractSlideOnScreenAudioCues(sw.Slide, charByID, charByName)
		pacingTier := "中段流畅叙事（目标约4~5.5秒，总台词20~32字自然完整；画面对白100%原词保留并用旁白顺滑衔接前因后果）"
		if i < 3 && (len(slides) <= 3 || i < len(slides)-1) {
			pacingTier = "前3页紧凑开场（目标约2.5~3.5秒！总台词14~22字完整口语；若气泡台词很短≤6字，必须配一句8~14字自然旁白交代情境，严禁整页只念2~4个字导致画面闪切）"
		} else if i == len(slides)-1 {
			pacingTier = "集尾悬念收束（目标约4~5.5秒，总台词18~30字；画面对白100%原词优先，收尾自然留白）"
		}
		fmt.Fprintf(&slideDesc, "【第 %d 页画面】(layout=%s, role=%s, visualKind=%s, 登场角色ID=%v, 节奏档位=%s):\n%s\n",
			i+1, firstStr(sw.Slide.Layout, "单幅"), firstStr(sw.Slide.Role, "body"), firstStr(sw.Slide.VisualKind, "comic_panel"), sw.Slide.CharacterIDs, pacingTier, firstNRunes(cleanTheme, 680))
		if len(onDlgs) > 0 {
			var parts []string
			for _, d := range onDlgs {
				spk := firstStr(d.CharacterName, d.CharacterID, "角色")
				parts = append(parts, fmt.Sprintf("%s：「%s」", spk, d.Line))
			}
			fmt.Fprintf(&slideDesc, "  ▶ 【画面已出现对白·必须逐条原词配音】%s\n", strings.Join(parts, " ｜ "))
		}
		if len(onSFX) > 0 {
			fmt.Fprintf(&slideDesc, "  ▶ 【画面已出现音效词·必须全部在sceneFoley转化为真实拟音】%s\n", strings.Join(onSFX, "、"))
		}
	}

	dialogueRule := "将画面中的人物对白气泡拆为 speakerRole=\"character\" 的独立节拍（填入对应 characterId 与 characterName），与 speakerRole=\"narrator\" 的旁白交错演播！"
	if !cfg.DialogueEnabled {
		dialogueRule = "全程使用 speakerRole=\"narrator\" 单人说书演播。"
	}

	povHint := "第一人称（我）沉浸代入"
	if bible != nil && bible.NarrativePOV == "third_person" {
		povHint = "第三人称电影感说书"
	}

	bgmInstruction := fmt.Sprintf("基调偏好=%s", cfg.BGMMood)
	if cfg.BGMMood == "auto" {
		bgmInstruction = "由你全权 AI 推荐设计：不要局限于固定模板，请结合小说题材、时代背景与本集剧情转折，自由挑选最契合的乐器组合与配乐风格（如仙侠用古琴竹笛大提琴、都市悬疑用钢琴低频脉冲、科幻用合成器氛围垫、武侠用箫与战鼓、甜宠日常用木吉他与轻钢琴等）"
	}
	if strings.TrimSpace(cfg.BGMPrompt) != "" {
		bgmInstruction += "；用户指定风格倾向：「" + strings.TrimSpace(cfg.BGMPrompt) + "」"
	}

	sysPrompt := fmt.Sprintf(`你是顶级有声漫画与电影广播剧总导演（统筹配音剧本、真实动作拟音 SFX/Foley 与影视配乐编排）。视频画面中社媒卡会呈现醒目金句文字，而漫画分镜通常不含大段讲解旁白框、仅保留简短角色对白气泡、漫画音效拟声词与重点冲击词。请你为以下 %d 页画面编写「声画严丝合缝、音效与配乐极具电影临场感」的逐页演播与拟音剧本。
核心铁律：
1. **画面对白与音效 100%% 声画对齐（最高优先级）**：
   - 凡是某页「画面已出现对白」或分镜气泡台词（「…」/『…』/“…”），必须全部按顺序原词写入该页 beats 并绑定对应说话角色（speakerRole="character"），严禁漏念、改写或吞掉画面气泡台词！
   - 凡是某页「画面已出现音效词」（如轰！/铛！/咔嚓！/咚！/刷！），必须全部在对应页的 sceneFoley 中转化为逼真可听的物理拟音描述（严禁把拟声词当台词念出，而是作为真实音效响起）！
   - 对于无讲解文字框的漫画分镜页，由旁白（narrator）自然流畅地串联剧情画面，与角色对白和真实音效交错推进（切勿念出「大格构图/斜角特写」等作画指令）。
2. 整集配乐编排 scoreDirection（35~85字）：%s。明确写出开场乐器入场、中段冲突推进与结尾悬念收束的电影配乐弧线（具体到乐器层次）。
3. 逐页高颗粒度动作与环境拟音 sceneFoley（14~42字，每页必填不可留空！）：优先覆盖该页所有「画面已出现音效词」，再补充物理动作与道具声响（例如：草鞋踩土路停步与卸下柴捆摩擦声、竹旱烟杆磕鞋底啪嗒两声随后咚地按落木桌、碎银滚落桌面叮当清脆碰撞、老旧马车木轮吱呀碾过土路、油灯芯微爆与夜风吹过漏风屋檐等），供音频大模型生成逼真的临场音效！
4. **一气呵成的连续说书叙事流 + 舒适不闪切的节奏铁律（极其重要 #387 #393）**：
   - **声画同步与叙事流畅并重（最高优先级）**：把第 1 页到最后一页的旁白与对白当作**一整段完整连贯的有声故事**来写！相邻两页之间必须有清晰的因果承接和自然口语过渡（如「可刚推开石门」「没想到」「另一边」），严禁每页孤立蹦词或强行压字数把句子砍成半截！凡某页存在「画面已出现对白」，必须 100%% 原词念完才允许切下一页。
   - **严禁 1 秒闪切微镜头**：如果某页画面气泡台词极短（≤ 6 字，如「喝了吧。」「趁热。」「成了？」），**绝对禁止整页只念这两三个字**！必须在该句前后搭配一句 **8~16 字的自然流畅旁白**交代是谁在做、发生了什么、人物心理如何，确保观众听懂剧情且每页至少看清 **2.4 秒以上**！
   - **第 1~3 页（紧凑流畅开场 · 目标约 2.5~3.5 秒/页）**：每页用 1~2 句干净利落、一听就懂的完整口语（总台词约 **14~22 字**），speed 设 1.02~1.06，pauseAfterSec 设 0.22~0.30；既迅速拉起冲突与代入感，又绝不急促抢词或闪切。
   - **第 4 页起至尾页（中后段稳步叙事 · 目标约 4~5.5 秒/页）**：每页写 1~2 个完整流畅节拍，单页总台词约 **20~32 字**（speed 设 1.00~1.04，pauseAfterSec 设 0.28~0.38，最后一页结尾钩子 pauseAfterSec 可设 0.60~0.75）；%s
5. 严格只输出合法 JSON 对象：
{
  "scoreDirection": "35~85字整集电影配乐编排弧线与乐器层次",
  "slides": [
    {
      "slide": 1,
      "sceneFoley": "14~34字具体环境声与物理动作拟音（必填）",
      "beats": [
        {"speakerRole": "narrator", "characterId": "", "characterName": "", "emotionTag": "hook|cold|tension|climax|cliffhanger", "text": "演播台词", "speed": 1.08, "pauseAfterSec": 0.20}
      ]
    }
  ]
}`, len(slides), bgmInstruction, dialogueRule)

	var userPrompt strings.Builder
	fmt.Fprintf(&userPrompt, "【本集标题】%s\n【叙事视角】%s\n", it.Topic, povHint)
	if priorCtx := resolvePriorEpisodeContinuity(s, b, it.Index, bible); priorCtx != "" {
		fmt.Fprintf(&userPrompt, "【前章/上集承接（开场请自然衔接前情，勿突兀断层）】%s\n", priorCtx)
	}
	if it.OpeningHook != "" {
		fmt.Fprintf(&userPrompt, "【开场钩子】%s\n", it.OpeningHook)
	}
	if it.SourceExcerpt != "" {
		fmt.Fprintf(&userPrompt, "【本集剧情细纲】%s\n", firstNRunes(it.SourceExcerpt, 500))
	}
	if it.Cliffhanger != "" {
		fmt.Fprintf(&userPrompt, "【结尾断章钩子】%s\n", it.Cliffhanger)
	}
	if charDesc.Len() > 0 {
		fmt.Fprintf(&userPrompt, "【可用角色列表】\n%s", charDesc.String())
	}
	fmt.Fprintf(&userPrompt, "【逐镜画面】\n%s", slideDesc.String())

	modelRef := firstStr(strings.TrimSpace(cfg.ScriptModelRef), strings.TrimSpace(b.CopyConfig.ModelRef))
	chatRes, err := s.executeHostChatWithJSONFallback(ctx, hostChatRequest{
		ModelRef:   modelRef,
		Scene:      "canvas",
		Capability: "text",
		System:     sysPrompt,
		Messages:   []providers.ChatMessage{{Role: "user", Content: userPrompt.String()}},
		JSONMode:   true,
	})
	if err == nil {
		cand := extractJSON(asString(chatRes["text"]))
		var parsed struct {
			ScoreDirection string `json:"scoreDirection"`
			Slides         []struct {
				Slide      int    `json:"slide"`
				SceneFoley string `json:"sceneFoley"`
				Beats      []struct {
					SpeakerRole   string  `json:"speakerRole"`
					CharacterID   string  `json:"characterId"`
					CharacterName string  `json:"characterName"`
					EmotionTag    string  `json:"emotionTag"`
					Text          string  `json:"text"`
					Speed         float64 `json:"speed"`
					PauseAfterSec float64 `json:"pauseAfterSec"`
				} `json:"beats"`
			} `json:"slides"`
		}
		if cand != "" && json.Unmarshal([]byte(cand), &parsed) == nil && len(parsed.Slides) > 0 {
			if strings.TrimSpace(parsed.ScoreDirection) != "" {
				scoreDirection = strings.TrimSpace(parsed.ScoreDirection)
			}
			for idx, sp := range parsed.Slides {
				sIdx := sp.Slide - 1
				if sIdx < 0 || sIdx >= len(slides) {
					sIdx = idx
				}
				if sIdx < 0 || sIdx >= len(slides) {
					continue
				}
				var cleanBeats []NovelAudioBeat
				for bIdx, rb := range sp.Beats {
					txt := strings.TrimSpace(rb.Text)
					if txt == "" {
						continue
					}
					role := "narrator"
					cid := strings.TrimSpace(rb.CharacterID)
					cname := strings.TrimSpace(rb.CharacterName)
					vid := cfg.NarratorVoiceID
					if cfg.DialogueEnabled && strings.EqualFold(strings.TrimSpace(rb.SpeakerRole), "character") {
						role = "character"
						if ch, ok := charByID[cid]; ok {
							cname = firstStr(cname, ch.Name)
							vid = firstStr(charVoiceMap[ch.ID], vid)
						} else if ch, ok := charByName[cname]; ok {
							cid = ch.ID
							vid = firstStr(charVoiceMap[ch.ID], vid)
						}
					}
					isFastOpening := sIdx < 3 && (len(slides) <= 3 || sIdx < len(slides)-1)
					spd := rb.Speed
					if spd < 0.88 || spd > 1.18 {
						if isFastOpening {
							spd = math.Min(1.06, math.Max(1.02, cfg.NarratorSpeed+0.02))
						} else {
							spd = cfg.NarratorSpeed
						}
					} else if isFastOpening && spd > 1.08 {
						spd = 1.06
					}
					pause := rb.PauseAfterSec
					if isFastOpening {
						if pause < 0.20 || pause > 0.42 {
							pause = 0.26
						}
					} else if sIdx == len(slides)-1 && bIdx == len(sp.Beats)-1 {
						if pause < 0.40 || pause > 1.1 {
							pause = 0.68
						}
					} else {
						if pause < 0.22 || pause > 0.62 {
							pause = 0.32
						}
					}
					cleanBeats = append(cleanBeats, NovelAudioBeat{
						ID:            fmt.Sprintf("bt_%d_%d", sIdx+1, bIdx+1),
						SpeakerRole:   role,
						CharacterID:   cid,
						CharacterName: cname,
						VoiceID:       vid,
						EmotionTag:    firstStr(strings.TrimSpace(rb.EmotionTag), "tension"),
						Text:          txt,
						Speed:         spd,
						PauseAfterSec: pause,
					})
				}
				if strings.TrimSpace(sp.SceneFoley) != "" {
					foleyOut[sIdx] = strings.TrimSpace(sp.SceneFoley)
				}
				if len(cleanBeats) > 0 {
					onDlgsForTrim, _ := extractSlideOnScreenAudioCues(slides[sIdx].Slide, charByID, charByName)
					out[sIdx] = trimExcessNarratorForPacing(sIdx, len(slides), cleanBeats, onDlgsForTrim)
				}
			}
		}
	}

	for i, sw := range slides {
		if len(out[i]) == 0 {
			out[i] = buildLocalSlideBeats(sw.Slide, i, len(slides), it, cfg, charVoiceMap, charByID, charByName)
		}
	}
	return out, foleyOut, scoreDirection
}

var (
	reQuotedDialogue  = regexp.MustCompile(`[「“"『]([^」”"』]{1,68})[」”"』]`)
	reVisualMetaTags  = regexp.MustCompile(`【[^】]*(?:旁白陈述|气泡文字|背景上下文|漫画分镜禁写|纯视觉无字)[^】]*】`)
	rePanelPrefixMeta = regexp.MustCompile(`(?:对角大格|斜角小格特写|左上格|右上格|左下格|右下格|顶部横格|底部大格|中景大格|特写格|旁白短句[^：:]*)[：:]`)
	reExplicitSFXCue  = regexp.MustCompile(`(?:音效词?|拟声词|声效)[：:\s]*[「“"【]?([^」”"】\n，,。；;]{1,20})[」”"】]?`)
	reComicOnomato    = regexp.MustCompile(`(?:轰隆|咔嚓|哗啦|叮当|咯吱|嘎吱|哐当|啪嗒|砰砰|呼啦|轰|铛|砰|咚|啪|刷|铮|嘶|嗡|噗|嗖|咔嗒)[！!]+`)
	reStripSpeechPunc = regexp.MustCompile(`[\s，,。\.！!？\?、：:；;“”"‘’'「」『』《》—…\-]+`)
)

func normalizeComparableSpeech(s string) string {
	return strings.ToLower(reStripSpeechPunc.ReplaceAllString(strings.TrimSpace(s), ""))
}

func comicSFXCoreToken(sfx string) string {
	raw := strings.TrimSpace(sfx)
	if idx := strings.IndexAny(raw, "（("); idx > 0 {
		raw = strings.TrimSpace(raw[:idx])
	}
	raw = strings.Trim(raw, "！!。，,「」『』“”\"【】 ")
	return raw
}

func describeComicSFXAsFoley(sfx string) string {
	raw := strings.TrimSpace(sfx)
	if raw == "" {
		return ""
	}
	if strings.Contains(raw, "（") || strings.Contains(raw, "(") {
		if strings.HasPrefix(raw, "画面音效") {
			return raw
		}
		return "画面音效" + raw
	}
	core := comicSFXCoreToken(raw)
	foleyMap := map[string]string{
		"轰":  "剧烈轰鸣爆裂巨响",
		"轰隆": "雷鸣山崩般沉重轰隆巨响",
		"铛":  "清脆金属兵刃碰撞鸣响",
		"铮":  "利刃出鞘寒芒清冽铮鸣",
		"咔嚓": "清脆断裂或机关咬合声",
		"咔嗒": "机括轻扣落锁咔嗒声",
		"砰":  "沉重撞击闷响",
		"砰砰": "急促连续重击砰砰声",
		"咚":  "沉重物体落地撞击咚响",
		"啪":  "清脆拍击或抽打啪响",
		"啪嗒": "器物轻磕或落定啪嗒声",
		"刷":  "疾风衣袂或身法破空掠过声",
		"嗖":  "暗器或剑气破空疾掠嗖响",
		"哗啦": "水浪或器物倾倒散落哗啦声",
		"呼啦": "衣袍猎猎或风卷掀动呼啦声",
		"叮当": "碎银或金属器物清脆叮当碰撞声",
		"哐当": "重物金属摔落哐当声",
		"咯吱": "老旧木门或木轮吱呀摩擦声",
		"嘎吱": "木梁或门轴承重嘎吱摩擦声",
		"嘶":  "倒吸冷气或利刃划破空气嘶声",
		"嗡":  "法器灵光或阵法低频嗡鸣声",
		"噗":  "利器刺入或闷吐气息的噗声",
	}
	if desc, ok := foleyMap[core]; ok {
		return fmt.Sprintf("画面音效「%s」：%s", raw, desc)
	}
	return fmt.Sprintf("画面音效「%s」对应的真实物理拟音", raw)
}

// extractSlideOnScreenAudioCues gathers all on-screen dialogues and visual SFX onomatopoeia
// for a slide (combining explicit structured fields from storyboard planning with deterministic
// fallback parsing from sl.Theme) so video synthesis guarantees 100% audio-visual sync (#367).
func extractSlideOnScreenAudioCues(
	sl BatchSlidePlan,
	charByID map[string]NovelCharacter,
	charByName map[string]NovelCharacter,
) ([]SlideOnScreenDialogue, []string) {
	var dlgs []SlideOnScreenDialogue
	seenDlg := map[string]bool{}
	addDlg := func(cid, cname, line string) {
		line = strings.TrimSpace(line)
		norm := normalizeComparableSpeech(line)
		if norm == "" || utf8.RuneCountInString(norm) < 2 || seenDlg[norm] {
			return
		}
		if cid == "" && cname != "" {
			if ch, ok := charByName[cname]; ok {
				cid = ch.ID
			}
		}
		if cname == "" && cid != "" {
			if ch, ok := charByID[cid]; ok {
				cname = ch.Name
			}
		}
		if cid == "" && cname == "" && len(sl.CharacterIDs) > 0 {
			if ch, ok := charByID[sl.CharacterIDs[0]]; ok {
				cid = ch.ID
				cname = ch.Name
			}
		}
		seenDlg[norm] = true
		dlgs = append(dlgs, SlideOnScreenDialogue{
			CharacterID:   cid,
			CharacterName: cname,
			Line:          line,
		})
	}

	for _, d := range sl.OnScreenDialogues {
		addDlg(strings.TrimSpace(d.CharacterID), strings.TrimSpace(d.CharacterName), d.Line)
	}

	cleanTheme := stripMetaPromptsFromSlideTheme(sl.Theme)
	// Extract inline quoted dialogues from Theme on non-cover slides (covers often quote titles/hooks).
	// Skip generic placeholder themes so an episode title inside 「...」 is never mistaken for a speech bubble (#393).
	isCover := strings.EqualFold(strings.TrimSpace(sl.Role), "cover") || strings.EqualFold(strings.TrimSpace(sl.VisualKind), "cover")
	if !isCover && cleanTheme != "" && !isGenericPlaceholderSlideTheme(cleanTheme) {
		matches := reQuotedDialogue.FindAllStringSubmatchIndex(cleanTheme, -1)
		for _, m := range matches {
			if len(m) < 4 {
				continue
			}
			quote := strings.TrimSpace(cleanTheme[m[2]:m[3]])
			if quote == "" || utf8.RuneCountInString(quote) > 48 {
				continue
			}
			// Skip pure comic SFX tokens inside quotes (they belong to OnScreenSFX, not spoken dialogue!)
			if reComicOnomato.MatchString(quote) && utf8.RuneCountInString(comicSFXCoreToken(quote)) <= 2 {
				continue
			}
			// Check short window before quote for speaker name & avoid non-dialogue labels like "主标题：" or "围绕「...」"
			winStart := m[0] - 48
			if winStart < 0 {
				winStart = 0
			}
			before := cleanTheme[winStart:m[0]]
			if strings.Contains(before, "标题") || strings.Contains(before, "音效") || strings.Contains(before, "拟声词") || strings.Contains(before, "围绕") {
				continue
			}
			spkID, spkName := "", ""
			bestPos := -1
			for name, ch := range charByName {
				if name == "" {
					continue
				}
				if pos := strings.LastIndex(before, name); pos > bestPos {
					bestPos = pos
					spkID = ch.ID
					spkName = ch.Name
				}
			}
			addDlg(spkID, spkName, quote)
		}
	}

	var sfxs []string
	seenSFX := map[string]bool{}
	addSFX := func(raw string) {
		raw = strings.TrimSpace(raw)
		core := comicSFXCoreToken(raw)
		if core == "" || seenSFX[core] {
			return
		}
		seenSFX[core] = true
		sfxs = append(sfxs, raw)
	}
	for _, s := range sl.OnScreenSFX {
		addSFX(s)
	}
	if cleanTheme != "" {
		for _, m := range reExplicitSFXCue.FindAllStringSubmatch(cleanTheme, -1) {
			if len(m) >= 2 {
				addSFX(m[1])
			}
		}
		for _, tok := range reComicOnomato.FindAllString(cleanTheme, -1) {
			addSFX(tok)
		}
	}
	return dlgs, sfxs
}

// enforceOnScreenAudioSync guarantees that every dialogue bubble shown on screen has a matching
// spoken beat (voiced by the character when multi-cast dialogue is enabled) and every on-screen
// comic SFX onomatopoeia has a matching audible Foley cue in sceneFoley (#367).
func enforceOnScreenAudioSync(
	slideIdx int,
	beats []NovelAudioBeat,
	sceneFoley string,
	onDlgs []SlideOnScreenDialogue,
	onSFX []string,
	cfg NovelVideoConfig,
	charVoiceMap map[string]string,
	charByID map[string]NovelCharacter,
	charByName map[string]NovelCharacter,
) ([]NovelAudioBeat, string) {
	outBeats := append([]NovelAudioBeat(nil), beats...)
	for _, dlg := range onDlgs {
		normLine := normalizeComparableSpeech(dlg.Line)
		if normLine == "" {
			continue
		}
		cid := strings.TrimSpace(dlg.CharacterID)
		cname := strings.TrimSpace(dlg.CharacterName)
		if cid == "" && cname != "" {
			if ch, ok := charByName[cname]; ok {
				cid = ch.ID
			}
		}
		if cname == "" && cid != "" {
			if ch, ok := charByID[cid]; ok {
				cname = ch.Name
			}
		}
		vid := cfg.NarratorVoiceID
		if cid != "" && charVoiceMap[cid] != "" {
			vid = charVoiceMap[cid]
		}

		matchedIdx := -1
		for bi := range outBeats {
			nb := normalizeComparableSpeech(outBeats[bi].Text)
			if nb != "" && (strings.Contains(nb, normLine) || (utf8.RuneCountInString(nb) >= 4 && strings.Contains(normLine, nb))) {
				matchedIdx = bi
				break
			}
		}
		if matchedIdx >= 0 {
			// If LLM put an on-screen character bubble under narrator, upgrade it to the character voice!
			if cfg.DialogueEnabled && outBeats[matchedIdx].SpeakerRole != "character" && cname != "" {
				nb := normalizeComparableSpeech(outBeats[matchedIdx].Text)
				if utf8.RuneCountInString(nb) <= utf8.RuneCountInString(normLine)+6 {
					outBeats[matchedIdx].SpeakerRole = "character"
					outBeats[matchedIdx].CharacterID = cid
					outBeats[matchedIdx].CharacterName = cname
					outBeats[matchedIdx].VoiceID = vid
				}
			}
			continue
		}

		role := "narrator"
		if cfg.DialogueEnabled && (cname != "" || cid != "") {
			role = "character"
		}
		dlgPause := 0.30
		dlgSpeed := 1.03
		if slideIdx < 3 {
			dlgPause = 0.20
			dlgSpeed = 1.07
		}
		outBeats = append(outBeats, NovelAudioBeat{
			ID:            fmt.Sprintf("bt_%d_%d", slideIdx+1, len(outBeats)+1),
			SpeakerRole:   role,
			CharacterID:   cid,
			CharacterName: cname,
			VoiceID:       vid,
			EmotionTag:    "climax",
			Text:          strings.TrimSpace(dlg.Line),
			Speed:         dlgSpeed,
			PauseAfterSec: dlgPause,
		})
	}

	foley := strings.TrimSpace(sceneFoley)
	var extraSFX []string
	for _, sfx := range onSFX {
		core := comicSFXCoreToken(sfx)
		if core == "" {
			continue
		}
		if foley != "" && strings.Contains(foley, core) {
			continue
		}
		if desc := describeComicSFXAsFoley(sfx); desc != "" {
			extraSFX = append(extraSFX, desc)
		}
	}
	if len(extraSFX) > 0 {
		prefix := strings.Join(extraSFX, "；")
		if foley == "" {
			foley = prefix
		} else {
			foley = prefix + "；" + foley
		}
	}
	return outBeats, foley
}

func extractLocalSlideFoley(rawTheme, atmos string) string {
	var cues []string
	checks := [][2]string{
		{"旱烟杆", "竹旱烟杆轻轻磕击与按落木桌的沉实声响"},
		{"磕", "器物轻磕鞋底的干脆声响"},
		{"咚", "重物沉沉落在木桌上的咚响"},
		{"撞开", "沉重木门被猛地撞开的声响"},
		{"柴捆", "草鞋踩过泥土院落与卸下柴捆的细碎摩擦声"},
		{"马车", "院落安静的微风与远处车马停驻的环境底声"},
		{"拔剑", "清脆冷冽的金属拔剑摩擦声"},
		{"铜锣", "远处急促响起的铜锣与脚步声"},
		{"炭火", "室内炭火盆偶尔发出的轻微噼啪声"},
	}
	for _, kv := range checks {
		if strings.Contains(rawTheme, kv[0]) {
			cues = append(cues, kv[1])
			if len(cues) >= 2 {
				break
			}
		}
	}
	if len(cues) > 0 {
		return strings.Join(cues, "，")
	}
	return defaultFoleyForAtmosphere(atmos, false)
}

func stripMetaPromptsFromSlideTheme(raw string) string {
	s := reVisualMetaTags.ReplaceAllString(raw, "")
	s = rePanelPrefixMeta.ReplaceAllString(s, " ")
	s = strings.TrimPrefix(s, "小说推文悬念封面：")
	s = strings.TrimPrefix(s, "小红书封面图：")
	return strings.TrimSpace(s)
}

// buildLocalSlideBeats deterministically extracts narration & character dialogue beats
// from storyboard slide themes when offline or without an LLM.
func buildLocalSlideBeats(
	sl BatchSlidePlan,
	idx, total int,
	it BatchTopicItem,
	cfg NovelVideoConfig,
	charVoiceMap map[string]string,
	charByID map[string]NovelCharacter,
	charByName map[string]NovelCharacter,
) []NovelAudioBeat {
	raw := stripMetaPromptsFromSlideTheme(firstStr(sl.Theme, sl.Title))
	if raw == "" {
		if idx == 0 && strings.TrimSpace(it.OpeningHook) != "" {
			raw = strings.TrimSpace(it.OpeningHook)
		} else if idx == total-1 && strings.TrimSpace(it.Cliffhanger) != "" {
			raw = strings.TrimSpace(it.Cliffhanger)
		}
	}
	// Take concise story sentences rather than camera composition instructions
	lines := strings.FieldsFunc(raw, func(r rune) bool { return r == '\n' || r == '｜' || r == '|' })
	storyLine := ""
	for _, ln := range lines {
		t := strings.TrimSpace(ln)
		if t == "" {
			continue
		}
		if strings.HasPrefix(t, "构图") || strings.HasPrefix(t, "光影") || strings.HasPrefix(t, "景别") {
			continue
		}
		storyLine = t
		break
	}
	if storyLine == "" {
		storyLine = firstNRunes(raw, 42)
	}

	isFastHook := idx < 3 && (total <= 3 || idx < total-1)
	emotion := "tension"
	speed := math.Max(1.00, cfg.NarratorSpeed)
	pause := 0.32
	if idx == 0 {
		emotion = "hook"
		speed = math.Min(1.06, math.Max(1.03, cfg.NarratorSpeed+0.02))
		pause = 0.25
	} else if isFastHook {
		emotion = "hook"
		speed = math.Min(1.06, math.Max(1.02, cfg.NarratorSpeed+0.02))
		pause = 0.25
	} else if idx == total-1 {
		emotion = "cliffhanger"
		speed = math.Max(0.96, cfg.NarratorSpeed-0.02)
		pause = 0.68
	}

	// If multi-cast dialogue is enabled and the slide contains quoted speech + an on-stage character, split into Narrator + Character beats!
	if cfg.DialogueEnabled {
		if m := reQuotedDialogue.FindStringSubmatchIndex(storyLine); len(m) == 4 {
			before := strings.TrimSpace(storyLine[:m[0]])
			quote := strings.TrimSpace(storyLine[m[2]:m[3]])
			var speakerChar *NovelCharacter
			for name, ch := range charByName {
				if name != "" && strings.Contains(before, name) {
					cp := ch
					speakerChar = &cp
					break
				}
			}
			if speakerChar == nil && len(sl.CharacterIDs) > 0 {
				if ch, ok := charByID[sl.CharacterIDs[0]]; ok {
					speakerChar = &ch
				}
			}
			if speakerChar != nil && quote != "" {
				var beats []NovelAudioBeat
				cleanBefore := strings.TrimRight(before, "：:，, ")
				if isFastHook {
					if utf8.RuneCountInString(cleanBefore) >= 4 {
						beats = append(beats, NovelAudioBeat{
							ID:            fmt.Sprintf("bt_%d_1", idx+1),
							SpeakerRole:   "narrator",
							VoiceID:       cfg.NarratorVoiceID,
							EmotionTag:    emotion,
							Text:          compactClauseRunes(cleanBefore, 8, 14),
							Speed:         speed,
							PauseAfterSec: 0.22,
						})
					}
				} else if utf8.RuneCountInString(cleanBefore) >= 4 {
					beats = append(beats, NovelAudioBeat{
						ID:            fmt.Sprintf("bt_%d_1", idx+1),
						SpeakerRole:   "narrator",
						VoiceID:       cfg.NarratorVoiceID,
						EmotionTag:    emotion,
						Text:          compactClauseRunes(cleanBefore, 8, 16),
						Speed:         speed,
						PauseAfterSec: 0.22,
					})
				}
				beats = append(beats, NovelAudioBeat{
					ID:            fmt.Sprintf("bt_%d_%d", idx+1, len(beats)+1),
					SpeakerRole:   "character",
					CharacterID:   speakerChar.ID,
					CharacterName: speakerChar.Name,
					VoiceID:       firstStr(charVoiceMap[speakerChar.ID], cfg.NarratorVoiceID),
					EmotionTag:    "climax",
					Text:          quote,
					Speed:         math.Max(1.02, speed-0.03),
					PauseAfterSec: pause,
				})
				if idx == total-1 && strings.TrimSpace(it.Cliffhanger) != "" && !strings.Contains(storyLine, it.Cliffhanger) {
					beats = append(beats, NovelAudioBeat{
						ID:            fmt.Sprintf("bt_%d_%d", idx+1, len(beats)+1),
						SpeakerRole:   "narrator",
						VoiceID:       cfg.NarratorVoiceID,
						EmotionTag:    "cliffhanger",
						Text:          compactClauseRunes(strings.TrimSpace(it.Cliffhanger), 10, 22),
						Speed:         math.Max(0.96, cfg.NarratorSpeed-0.03),
						PauseAfterSec: 0.65,
					})
				}
				return beats
			}
		}
	}

	var shortNarr string
	if isFastHook {
		shortNarr = compactClauseRunes(storyLine, 12, 19)
	} else {
		shortNarr = compactClauseRunes(storyLine, 18, 28)
	}
	return []NovelAudioBeat{
		{
			ID:            fmt.Sprintf("bt_%d_1", idx+1),
			SpeakerRole:   "narrator",
			VoiceID:       cfg.NarratorVoiceID,
			EmotionTag:    emotion,
			Text:          shortNarr,
			Speed:         speed,
			PauseAfterSec: pause,
		},
	}
}

// resolveEffectiveNovelBible merges the latest frontend Node 3 Bible (overrideBible) over
// the batch's saved NovelBible so newly configured character voices & narrator binding are
// ALWAYS honored during TTS and MP4 render, and persists them back onto the batch doc (#350).
func (s *Server) resolveEffectiveNovelBible(batchID string, overrideBible *NovelBible) *NovelBible {
	runner := s.xhsBatch()
	var batchBible *NovelBible
	if batchID != "" {
		if b, err := runner.loadDoc(batchID); err == nil && b != nil && b.NovelBible != nil {
			batchBible = NormalizeNovelBible(b.NovelBible)
		}
	}
	if overrideBible == nil {
		return batchBible
	}
	ov := NormalizeNovelBible(overrideBible)
	if ov == nil {
		return batchBible
	}
	// If override has characters or explicit narrator settings, prefer it while filling any
	// blank metadata from batchBible.
	if batchBible != nil {
		if ov.Title == "" {
			ov.Title = batchBible.Title
		}
		if ov.Genre == "" {
			ov.Genre = batchBible.Genre
		}
		if ov.EraSpec == "" {
			ov.EraSpec = batchBible.EraSpec
		}
		if ov.WorldSummary == "" {
			ov.WorldSummary = batchBible.WorldSummary
		}
		if len(ov.Characters) == 0 && len(batchBible.Characters) > 0 {
			ov.Characters = append([]NovelCharacter(nil), batchBible.Characters...)
		}
	}
	// Persist the refreshed Bible back to the batch doc so future reloads/auto-renders keep
	// the user's latest voice casting (#350).
	if batchID != "" && runner != nil {
		runner.mu.Lock()
		if cur, lErr := runner.loadDoc(batchID); lErr == nil && cur != nil {
			cur.NovelBible = ov
			_ = runner.saveDocLocked(cur)
		}
		runner.mu.Unlock()
	}
	return ov
}

// applyBibleVoicesToTimeline synchronizes the effective Bible's narrator mode/character binding
// and per-character voices onto timeline config & beats (so both Seed-Audio-1.5 and Seed-TTS-2.0
// honor the latest Node 3 casting) (#350).
func applyBibleVoicesToTimeline(tl *NovelVideoTimeline, bible *NovelBible) {
	if tl == nil {
		return
	}
	tl.Config = NormalizeNovelVideoConfig(tl.Config)
	if bible == nil {
		return
	}
	boundChar, narrDesc, narrVID, _, _ := resolveEffectiveNarratorAndCast(tl.Config, bible)
	tl.Config.NarratorVoiceID = narrVID
	if boundChar != nil {
		tl.Config.NarratorVoicePrompt = narrDesc
	} else if strings.TrimSpace(bible.NarratorVoicePrompt) != "" {
		tl.Config.NarratorVoicePrompt = strings.TrimSpace(bible.NarratorVoicePrompt)
	}

	assigned := map[string]string{}
	charVoiceByID := map[string]string{}
	charVoiceByName := map[string]string{}
	for _, ch := range bible.Characters {
		vid := resolveCharacterVoice(ch, tl.Config.NarratorVoiceID, assigned)
		if ch.ID != "" {
			charVoiceByID[ch.ID] = vid
		}
		if nm := strings.TrimSpace(ch.Name); nm != "" {
			charVoiceByName[nm] = vid
		}
	}

	for sIdx := range tl.Shots {
		for bIdx := range tl.Shots[sIdx].Beats {
			bt := &tl.Shots[sIdx].Beats[bIdx]
			if bt.SpeakerRole == "character" {
				if v := firstStr(charVoiceByID[bt.CharacterID], charVoiceByName[strings.TrimSpace(bt.CharacterName)]); v != "" {
					bt.VoiceID = v
				}
			} else {
				bt.VoiceID = tl.Config.NarratorVoiceID
			}
		}
	}
}

// enrichTimelineAudioDirection invokes the AI Audio Director LLM (with deterministic local
// fallback) to craft an episode-level musical score arc (ScoreDirection) and vivid per-shot
// action/environment Foley cues (SceneFoley) whenever missing or forced (#350).
func (s *Server) enrichTimelineAudioDirection(ctx context.Context, tl *NovelVideoTimeline, bible *NovelBible, force bool) bool {
	if tl == nil || len(tl.Shots) == 0 {
		return false
	}
	tl.Config = NormalizeNovelVideoConfig(tl.Config)
	emptyFoleyCnt := 0
	for _, sh := range tl.Shots {
		if strings.TrimSpace(sh.SceneFoley) == "" {
			emptyFoleyCnt++
		}
	}
	needScore := force || strings.TrimSpace(tl.ScoreDirection) == ""
	needFoley := force || emptyFoleyCnt > 0
	if !needScore && !needFoley {
		return false
	}

	s.Emit("novel_video_progress", map[string]any{
		"batchId": tl.BatchID,
		"topicId": tl.TopicID,
		"pct":     14,
		"stage":   "🎼 AI 音频总导演正在编排本集配乐弧线与逐镜动作拟音（SFX/Foley）…",
	})

	bibleTitle, bibleGenre, bibleEra := "", "", ""
	if bible != nil {
		bibleTitle = bible.Title
		bibleGenre = bible.Genre
		bibleEra = bible.EraSpec
	}

	var shotsPrompt strings.Builder
	for i, sh := range tl.Shots {
		var lines []string
		for _, bt := range sh.Beats {
			spk := "旁白"
			if bt.SpeakerRole == "character" && strings.TrimSpace(bt.CharacterName) != "" {
				spk = bt.CharacterName
			}
			lines = append(lines, fmt.Sprintf("%s：%s", spk, strings.TrimSpace(bt.Text)))
		}
		fmt.Fprintf(&shotsPrompt, "第%d页 (role=%s, atmos=%s): %s\n",
			i+1, firstStr(sh.Role, "body"), firstStr(sh.Atmosphere, "dust"), strings.Join(lines, " / "))
	}

	sysPrompt := `你是顶级电影级有声漫与广播剧的「音效与配乐总导演」（专职服务于火山方舟 Doubao-Seed-Audio-1.5 全景音频大模型）。
请通读本集每一页的台词与氛围，一次性设计：
1. scoreDirection（40~90字）：结合用户选定的配乐基调与小说题材，设计整集电影配乐编排弧线——明确写出具体乐器（如古琴、竹笛、低音大提琴、二胡、战鼓、钟磬等）、开场铺入方式、中段情绪推进与结尾悬念余韵。若配乐基调为 none 则写「无背景音乐，纯空间环境与拟音」。
2. shots[].sceneFoley（每页必填，14~36字）：把每一页台词与画面中暗含的真实物理动作音效与环境底声具象化！例如「旱烟杆磕鞋底」就必须写「竹旱烟杆在鞋底轻轻磕击啪嗒两声，随后咚地重重按落木桌」，「碎银滚上桌面」就写「几块碎银叮当清脆地滚落在粗糙木桌面上」，「旧马车停在雾里」就写「清晨山村薄雾微风，老旧马车木轮碾过土路吱呀轻响与远处鸡鸣」。绝不能笼统敷衍或留空！
3. 严格只输出合法 JSON 对象：
{
  "scoreDirection": "40~90字整集电影配乐编排弧线",
  "shots": [
    {"index": 1, "sceneFoley": "14~36字具体动作与环境拟音"}
  ]
}`

	bgmMoodPrompt := tl.Config.BGMMood
	if bgmMoodPrompt == "auto" {
		bgmMoodPrompt = "AI自动推荐（不限固定模板，请完全根据小说题材、时代背景与本集剧情张力自由选择最契合的乐器组合与配乐风格）"
	}
	if strings.TrimSpace(tl.Config.BGMPrompt) != "" {
		bgmMoodPrompt += "；用户补充配乐偏好：" + strings.TrimSpace(tl.Config.BGMPrompt)
	}
	userPrompt := fmt.Sprintf("【小说书名】%s\n【题材风格】%s\n【时代背景】%s\n【本集标题】%s\n【选定配乐基调】%s\n【逐页演播台词】\n%s",
		firstStr(bibleTitle, "连载小说"), firstStr(bibleGenre, "东方幻想/古风叙事"), firstStr(bibleEra, "古代"),
		firstStr(tl.Title, "第1集"), bgmMoodPrompt, shotsPrompt.String())

	modelRef := strings.TrimSpace(tl.Config.ScriptModelRef)
	if modelRef == "" && tl.BatchID != "" {
		if b, err := s.xhsBatch().loadDoc(tl.BatchID); err == nil && b != nil {
			modelRef = strings.TrimSpace(b.CopyConfig.ModelRef)
		}
	}

	chatRes, err := s.executeHostChatWithJSONFallback(ctx, hostChatRequest{
		ModelRef:   modelRef,
		Scene:      "canvas",
		Capability: "text",
		System:     sysPrompt,
		Messages:   []providers.ChatMessage{{Role: "user", Content: userPrompt}},
		JSONMode:   true,
	})
	if err == nil {
		cand := extractJSON(asString(chatRes["text"]))
		var parsed struct {
			ScoreDirection string `json:"scoreDirection"`
			Shots          []struct {
				Index      int    `json:"index"`
				SceneFoley string `json:"sceneFoley"`
			} `json:"shots"`
		}
		if cand != "" && json.Unmarshal([]byte(cand), &parsed) == nil {
			if needScore && strings.TrimSpace(parsed.ScoreDirection) != "" {
				tl.ScoreDirection = strings.TrimSpace(parsed.ScoreDirection)
			}
			for i, item := range parsed.Shots {
				idx := item.Index - 1
				if idx < 0 || idx >= len(tl.Shots) {
					idx = i
				}
				if idx >= 0 && idx < len(tl.Shots) && strings.TrimSpace(item.SceneFoley) != "" {
					if force || strings.TrimSpace(tl.Shots[idx].SceneFoley) == "" {
						tl.Shots[idx].SceneFoley = strings.TrimSpace(item.SceneFoley)
					}
				}
			}
		}
	}

	// Deterministic safety net so EVERY episode has audible score direction & vivid Foley even offline!
	if needScore && strings.TrimSpace(tl.ScoreDirection) == "" {
		tl.ScoreDirection = firstStr(strings.TrimSpace(tl.Config.BGMPrompt), defaultScoreDirectionForMood(tl.Config.BGMMood, bibleGenre))
	}
	for i := range tl.Shots {
		if strings.TrimSpace(tl.Shots[i].SceneFoley) == "" {
			tl.Shots[i].SceneFoley = inferFoleyFromBeatsAndAtmosphere(tl.Shots[i], i == 0)
		}
	}
	return true
}

// POST /api/canvas/novel/video/direct-audio
// Explicitly runs the AI Audio Director to craft/refresh ScoreDirection and per-shot SceneFoley (#350).
func (s *Server) canvasNovelVideoDirectAudio(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		BatchID  string              `json:"batchId"`
		TopicID  string              `json:"topicId"`
		Bible    *NovelBible         `json:"bible,omitempty"`
		Config   *NovelVideoConfig   `json:"config,omitempty"`
		Timeline *NovelVideoTimeline `json:"timeline,omitempty"`
		Force    bool                `json:"force,omitempty"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	var tl *NovelVideoTimeline
	if body.Timeline != nil && len(body.Timeline.Shots) > 0 {
		cp := *body.Timeline
		cp.BatchID = firstStr(body.BatchID, cp.BatchID)
		cp.TopicID = firstStr(body.TopicID, cp.TopicID)
		tl = &cp
	} else {
		loaded, err := s.loadNovelVideoTimeline(body.BatchID, body.TopicID)
		if err != nil {
			return nil, bad("请先规划本集漫剧分镜与配音脚本")
		}
		tl = loaded
	}
	if body.Config != nil {
		newCfg := NormalizeNovelVideoConfig(*body.Config)
		if newCfg.BGMMood != tl.Config.BGMMood || newCfg.BGMPrompt != tl.Config.BGMPrompt {
			tl.ScoreDirection = ""
		}
		tl.Config = newCfg
	}
	ctx, finish, err := s.beginVideoTask(r.Context(), tl.BatchID, tl.TopicID, "正在准备音轨")
	if err != nil {
		return nil, err
	}
	defer finish()
	effectiveBible := s.resolveEffectiveNovelBible(tl.BatchID, body.Bible)
	applyBibleVoicesToTimeline(tl, effectiveBible)
	s.enrichTimelineAudioDirection(ctx, tl, effectiveBible, true)
	if ctx.Err() != nil {
		return nil, bad("任务已停止")
	}
	if err := s.saveNovelVideoTimeline(tl); err != nil {
		return nil, err
	}
	return map[string]any{"timeline": tl}, nil
}

// POST /api/canvas/novel/video/tts
func (s *Server) canvasNovelVideoTTS(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		BatchID  string              `json:"batchId"`
		TopicID  string              `json:"topicId"`
		BeatID   string              `json:"beatId,omitempty"` // optional: re-synthesize just 1 beat
		Bible    *NovelBible         `json:"bible,omitempty"`
		Config   *NovelVideoConfig   `json:"config,omitempty"`
		Timeline *NovelVideoTimeline `json:"timeline,omitempty"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	var tl *NovelVideoTimeline
	if body.Timeline != nil && len(body.Timeline.Shots) > 0 {
		cp := *body.Timeline
		cp.BatchID = firstStr(body.BatchID, cp.BatchID)
		cp.TopicID = firstStr(body.TopicID, cp.TopicID)
		tl = &cp
	} else {
		loaded, err := s.loadNovelVideoTimeline(body.BatchID, body.TopicID)
		if err != nil {
			return nil, bad("请先规划本集漫剧分镜与配音脚本")
		}
		tl = loaded
	}
	if body.Config != nil {
		newCfg := NormalizeNovelVideoConfig(*body.Config)
		if newCfg.BGMMood != tl.Config.BGMMood || newCfg.BGMPrompt != tl.Config.BGMPrompt {
			tl.ScoreDirection = ""
		}
		tl.Config = newCfg
	}
	ctx, finish, err := s.beginVideoTask(r.Context(), tl.BatchID, tl.TopicID, "正在准备音轨")
	if err != nil {
		return nil, err
	}
	defer finish()
	effectiveBible := s.resolveEffectiveNovelBible(tl.BatchID, body.Bible)
	applyBibleVoicesToTimeline(tl, effectiveBible)
	if strings.TrimSpace(body.BeatID) == "" {
		s.enrichTimelineAudioDirection(ctx, tl, effectiveBible, false)
	}

	if ctx.Err() != nil {
		return nil, bad("任务已停止")
	}
	if err := s.synthesizeTimelineAudioAndSubtitles(ctx, tl, effectiveBible, strings.TrimSpace(body.BeatID)); err != nil {
		if ctx.Err() != nil {
			return nil, bad("任务已停止")
		}
		return nil, bad(err.Error())
	}
	tl.AudioSignature = computeTimelineAudioSignature(tl, effectiveBible)
	if ctx.Err() != nil {
		return nil, bad("任务已停止")
	}
	if err := s.saveNovelVideoTimeline(tl); err != nil {
		return nil, err
	}
	return map[string]any{"timeline": tl}, nil
}

func (s *Server) synthesizeTimelineAudioAndSubtitles(ctx context.Context, tl *NovelVideoTimeline, overrideBible *NovelBible, onlyBeatID string) error {
	tl.Config = NormalizeNovelVideoConfig(tl.Config)
	ttsKey, _ := resolveVolcAPIKey()
	arkKey, _ := resolveVolcArkAPIKey()

	workDir := filepath.Join(dataRoot(), "novel_videos", sanitizeName(firstStr(tl.ID, novelVideoTimelineDocID(tl.BatchID, tl.TopicID))))

	// Always prefer freshly passed overrideBible (Node 3 latest voice casting & narrator binding)
	// over stale batch-creation-time b.NovelBible (#350)!
	bible := overrideBible
	if bible == nil {
		if b, err := s.xhsBatch().loadDoc(tl.BatchID); err == nil && b != nil && b.NovelBible != nil {
			bible = b.NovelBible
		}
	}
	applyBibleVoicesToTimeline(tl, bible)

	// Prefer Volcengine Ark Doubao-Seed-Audio-1.5 full-scene drama synthesis when enabled & configured!
	wantSeedAudio := onlyBeatID == "" && (tl.Config.AudioEngine == "seed_audio_1_5" || (tl.Config.AudioEngine == "auto" && arkKey != ""))
	if wantSeedAudio {
		if arkKey == "" {
			return fmt.Errorf("请先配置火山方舟 API Key（ARK_API_KEY）以使用 Doubao-Seed-Audio-1.5 全景广播剧引擎")
		}
		err := s.synthesizeEpisodeWithSeedAudio15(ctx, arkKey, workDir, tl, bible)
		if err == nil {
			tl.Status = "tts_ready"
			tl.AudioSignature = computeTimelineAudioSignature(tl, bible)
			s.Emit("novel_video_progress", map[string]any{
				"batchId": tl.BatchID,
				"topicId": tl.TopicID,
				"pct":     100,
				"stage":   "✅ Doubao-Seed-Audio-1.5 全景广播剧（多角色 + 动作拟音 + 配乐）已就绪！",
			})
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// If AudioEngine == "auto" and Seed-TTS-2.0 key is available, fall back smoothly; otherwise report error.
		if tl.Config.AudioEngine == "seed_audio_1_5" || ttsKey == "" {
			return err
		}
	}

	// Check all required services before making any billable requests.
	var custom map[string]scriptCastMember
	if tl.ScriptMedia != nil {
		custom = customScriptVoices(bible)
	}
	totalBeats := 0
	for _, sh := range tl.Shots {
		for _, bt := range sh.Beats {
			totalBeats++
			if custom[bt.CharacterID].Prompt != "" {
				if arkKey == "" {
					return fmt.Errorf("自定义声音描述需要配置火山方舟 API Key")
				}
			} else if ttsKey == "" {
				return fmt.Errorf("请先配置豆包语音 API Key（VOLC_API_KEY）")
			}
		}
	}
	doneBeats := 0

	for sIdx := range tl.Shots {
		sh := &tl.Shots[sIdx]
		for bIdx := range sh.Beats {
			bt := &sh.Beats[bIdx]
			if ctx.Err() != nil {
				return ctx.Err()
			}
			doneBeats++
			if onlyBeatID != "" && bt.ID != onlyBeatID && bt.AudioPath != "" {
				if st, err := os.Stat(bt.AudioPath); err == nil && st.Size() > 256 {
					continue
				}
			}
			voiceID := firstStr(strings.TrimSpace(bt.VoiceID), tl.Config.NarratorVoiceID)
			bt.VoiceID = voiceID
			s.Emit("novel_video_progress", map[string]any{
				"batchId": tl.BatchID,
				"topicId": tl.TopicID,
				"pct":     int((float64(doneBeats) / float64(maxInt(1, totalBeats))) * 60),
				"stage":   fmt.Sprintf("🎙️ 正在合成语音节拍 (%d/%d)：%s", doneBeats, totalBeats, firstNRunes(bt.Text, 16)),
			})
			var clipPath string
			var durMs int
			var err error
			if v := custom[bt.CharacterID]; v.Prompt != "" {
				clipPath, durMs, err = s.synthesizeSeedAudio15Audition(ctx, arkKey, filepath.Join(dataRoot(), "auditions"), v.Prompt, "character", v.Actor, bt.Text, bt.Speed, "")
			} else {
				clipPath, durMs, err = s.synthVolcSeedTTS(ctx, ttsKey, voiceID, bt.Text, bt.Speed, "")
			}
			if err != nil {
				return err
			}
			bt.AudioPath = clipPath
			bt.AudioDurMs = durMs
		}
	}

	if _, err := assembleTimelineMasterAudio(ctx, workDir, tl); err != nil {
		return err
	}
	tl.Status = "tts_ready"
	tl.AudioSignature = computeTimelineAudioSignature(tl, bible)
	s.Emit("novel_video_progress", map[string]any{
		"batchId": tl.BatchID,
		"topicId": tl.TopicID,
		"pct":     100,
		"stage":   "✅ 多角色配音与三轨混音就绪，可实时预览 60fps 有声漫！",
	})
	return nil
}

// POST /api/canvas/novel/video/render
func (s *Server) canvasNovelVideoRender(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		BatchID  string              `json:"batchId"`
		TopicID  string              `json:"topicId"`
		Bible    *NovelBible         `json:"bible,omitempty"`
		Config   *NovelVideoConfig   `json:"config,omitempty"`
		Timeline *NovelVideoTimeline `json:"timeline,omitempty"`
		Reveal   bool                `json:"reveal,omitempty"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}

	tl, err := s.executeFullEpisodeVideoRender(r.Context(), body.BatchID, body.TopicID, body.Bible, body.Config, body.Timeline)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return nil, bad("合成已停止")
		}
		return nil, bad(err.Error())
	}
	if body.Reveal && tl.VideoPath != "" && s.Host != nil {
		_ = s.Host.OpenPath(filepath.Dir(tl.VideoPath))
	}
	return map[string]any{
		"timeline":     tl,
		"videoPath":    tl.VideoPath,
		"subtitlePath": tl.SubtitlePath,
		"durationMs":   tl.TotalDurationMs,
	}, nil
}

func (s *Server) executeFullEpisodeVideoRender(
	ctx context.Context,
	batchID, topicID string,
	overrideBible *NovelBible,
	overrideCfg *NovelVideoConfig,
	providedTL *NovelVideoTimeline,
) (*NovelVideoTimeline, error) {
	runner := s.xhsBatch()
	b, err := runner.loadDoc(batchID)
	if err != nil {
		return nil, fmt.Errorf("未找到推文批次：%w", err)
	}

	var targetIdx = -1
	for i := range b.Items {
		if (topicID == "" || b.Items[i].ID == topicID) && len(s.collectReadySlidesForVideo(b, b.Items[i])) > 0 {
			targetIdx = i
			topicID = b.Items[i].ID
			break
		}
	}
	if targetIdx < 0 {
		return nil, fmt.Errorf("未找到已完成配图的分集，请先生成分镜配图")
	}

	ctx, finish, err := s.beginVideoTask(ctx, batchID, topicID, "正在准备视频")
	if err != nil {
		return nil, err
	}
	defer finish()
	defer func() {
		if ctx.Err() == nil {
			return
		}
		_, _ = runner.updateItem(batchID, topicID, func(_ *XHSBatchDoc, item *BatchTopicItem) {
			if item.VideoStatus == "done" {
				return
			}
			item.VideoStatus = ""
			if item.VideoPath != "" {
				item.VideoStatus = "done"
			}
			item.VideoError = "合成已停止，可以重新合成"
		})
	}()

	_, _ = runner.updateItem(batchID, topicID, func(_ *XHSBatchDoc, item *BatchTopicItem) {
		item.VideoStatus = "rendering"
		item.VideoError = ""
	})

	effectiveBible := s.resolveEffectiveNovelBible(batchID, overrideBible)

	var tl *NovelVideoTimeline
	if providedTL != nil && len(providedTL.Shots) > 0 {
		cp := *providedTL
		cp.BatchID = batchID
		cp.TopicID = topicID
		if overrideCfg != nil {
			newCfg := NormalizeNovelVideoConfig(*overrideCfg)
			if newCfg.BGMMood != cp.Config.BGMMood || newCfg.BGMPrompt != cp.Config.BGMPrompt {
				cp.ScoreDirection = ""
			}
			cp.Config = newCfg
		}
		tl = &cp
	} else if existing, lErr := s.loadNovelVideoTimeline(batchID, topicID); lErr == nil && len(existing.Shots) > 0 {
		tl = existing
		if overrideCfg != nil {
			newCfg := NormalizeNovelVideoConfig(*overrideCfg)
			if newCfg.BGMMood != tl.Config.BGMMood || newCfg.BGMPrompt != tl.Config.BGMPrompt {
				tl.ScoreDirection = ""
			}
			tl.Config = newCfg
		}
	} else {
		cfg := NovelVideoConfig{DialogueEnabled: true, SFXEnabled: true}
		if b.VideoConfig != nil {
			cfg = *b.VideoConfig
		}
		if overrideCfg != nil {
			cfg = *overrideCfg
		}
		s.Emit("novel_video_progress", map[string]any{
			"batchId": batchID,
			"topicId": topicID,
			"pct":     8,
			"stage":   "🎬 正在编排 60fps 镜头脚本与多角色台本…",
		})
		planned, pErr := s.planEpisodeVideoTimeline(ctx, batchID, topicID, effectiveBible, cfg)
		if pErr != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			_, _ = runner.updateItem(batchID, topicID, func(_ *XHSBatchDoc, item *BatchTopicItem) {
				item.VideoStatus = "failed"
				item.VideoError = pErr.Error()
			})
			s.Emit("novel_video_progress", map[string]any{
				"batchId": batchID,
				"topicId": topicID,
				"pct":     100,
				"done":    true,
				"error":   pErr.Error(),
			})
			return nil, pErr
		}
		tl = planned
	}

	// Sync latest Node 3 character voices & narrator binding into timeline, and auto-enrich
	// missing ScoreDirection / per-shot Foley via AI Audio Director (#350).
	applyBibleVoicesToTimeline(tl, effectiveBible)
	s.enrichTimelineAudioDirection(ctx, tl, effectiveBible, false)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}

	// Re-synthesize audio whenever master audio is missing OR any voice/narrator-binding/BGM/Foley/beat changed!
	wantAudioSig := computeTimelineAudioSignature(tl, effectiveBible)
	needTTS := tl.MasterAudioPath == "" || tl.AudioSignature != wantAudioSig
	if !needTTS {
		if st, sErr := os.Stat(tl.MasterAudioPath); sErr != nil || st.Size() < 256 {
			needTTS = true
		}
	}
	if needTTS {
		s.Emit("novel_video_progress", map[string]any{
			"batchId": batchID,
			"topicId": topicID,
			"pct":     18,
			"stage":   "🎙️ 正在合成多角色广播剧对白、旁白与场景拟音…",
		})
		if err := s.synthesizeTimelineAudioAndSubtitles(ctx, tl, effectiveBible, ""); err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			_, _ = runner.updateItem(batchID, topicID, func(_ *XHSBatchDoc, item *BatchTopicItem) {
				item.VideoStatus = "failed"
				item.VideoError = err.Error()
			})
			s.Emit("novel_video_progress", map[string]any{
				"batchId": batchID,
				"topicId": topicID,
				"pct":     100,
				"done":    true,
				"error":   err.Error(),
			})
			return nil, err
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		tl.AudioSignature = wantAudioSig
		_ = s.saveNovelVideoTimeline(tl)
	}

	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return s.renderEpisodeTimeline(ctx, b, targetIdx, tl)
}

func episodeMediaBase(b *XHSBatchDoc, targetIdx int) string {
	worksRoot := strings.TrimSpace(settings.Get().WorksDir)
	if worksRoot == "" {
		worksRoot = filepath.Join(appdir.Root(), "works")
	}
	bookName := ""
	if b.NovelBible != nil {
		bookName = b.NovelBible.Title
	}
	folderName := sanitizeName(firstNRunes(firstStr(bookName, b.Title, "小说漫剧视频"), 22))
	if folderName == "" || strings.HasPrefix(folderName, ".") {
		folderName = "小说漫剧视频"
	}
	videoDir := filepath.Join(worksRoot, "videos", folderName)

	epItem := b.Items[targetIdx]
	epSlug := sanitizeName(firstNRunes(firstStr(epItem.Topic, fmt.Sprintf("第%02d集", targetIdx+1)), 20))
	baseFile := fmt.Sprintf("E%02d_%s", targetIdx+1, epSlug)
	return filepath.Join(videoDir, baseFile)
}

func (s *Server) renderEpisodeTimeline(ctx context.Context, b *XHSBatchDoc, targetIdx int, tl *NovelVideoTimeline) (*NovelVideoTimeline, error) {
	runner := s.xhsBatch()
	batchID, topicID := b.ID, b.Items[targetIdx].ID
	baseFile := episodeMediaBase(b, targetIdx)
	// Never replace an existing export (including its subtitles) during a retry.
	if _, err := os.Stat(baseFile + ".mp4"); tl.ScriptMedia != nil || !os.IsNotExist(err) {
		baseFile += "_" + newShortID()
	}
	outMP4 := baseFile + ".mp4"
	outSRT := baseFile + ".srt"
	workDir := filepath.Join(dataRoot(), "novel_videos", sanitizeName(novelVideoTimelineDocID(batchID, topicID)))

	tl.Status = "rendering"
	err := renderMotionComicMP4(ctx, workDir, outMP4, outSRT, tl, func(pct int, stage string) {
		// Map internal 0..100 render progress into 28..99 so 100 is strictly terminal completion (#365).
		mapped := 28 + (pct*71)/100
		if mapped > 99 {
			mapped = 99
		}
		s.Emit("novel_video_progress", map[string]any{
			"batchId": batchID,
			"topicId": topicID,
			"pct":     mapped,
			"stage":   stage,
		})
	})
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		tl.Status = "failed"
		_ = s.saveNovelVideoTimeline(tl)
		_, _ = runner.updateItem(batchID, topicID, func(_ *XHSBatchDoc, item *BatchTopicItem) {
			item.VideoStatus = "failed"
			item.VideoError = err.Error()
		})
		s.Emit("novel_video_progress", map[string]any{
			"batchId": batchID,
			"topicId": topicID,
			"pct":     100,
			"done":    true,
			"error":   err.Error(),
		})
		return nil, err
	}

	tl.VideoPath = outMP4
	tl.SubtitlePath = outSRT
	tl.Status = "done"
	_ = s.saveNovelVideoTimeline(tl)

	durSec := float64(tl.TotalDurationMs) / 1000.0
	_, _ = runner.updateItem(batchID, topicID, func(_ *XHSBatchDoc, item *BatchTopicItem) {
		item.VideoPath = outMP4
		item.SubtitlePath = outSRT
		item.VideoDurationSec = math.Round(durSec*10) / 10
		item.VideoStatus = "done"
		item.VideoError = ""
	})
	s.Emit("novel_video_progress", map[string]any{
		"batchId":   batchID,
		"topicId":   topicID,
		"pct":       100,
		"done":      true,
		"stage":     "✓ MP4 合成完成",
		"videoPath": outMP4,
	})
	return tl, nil
}

// autoSynthesizeEpisodeVideo is invoked automatically by XHSBatchRunner when AutoRenderVideo is enabled.
func (s *Server) autoSynthesizeEpisodeVideo(ctx context.Context, batchID, topicID string) {
	runner := s.xhsBatch()
	b, err := runner.loadDoc(batchID)
	if err != nil || !b.AutoRenderVideo {
		return
	}
	if b.NovelBible != nil && b.NovelAutopilot != nil && b.NovelAutopilot.AutoDesignVoices {
		if ensureNovelBibleVoicesConfigured(b.NovelBible) {
			runner.mu.Lock()
			if cur, lErr := runner.loadDoc(batchID); lErr == nil {
				cur.NovelBible = NormalizeNovelBible(b.NovelBible)
				_ = runner.saveDocLocked(cur)
			}
			runner.mu.Unlock()
			if pid := strings.TrimSpace(b.NovelAutopilot.ProjectID); pid != "" {
				if proj, pErr := s.loadNovelProject(pid); pErr == nil && proj != nil {
					if mv := mergeBibleIntoNovelVault(&proj.Vault, b.NovelBible); mv != nil {
						proj.Vault = *mv
						_, _ = s.saveNovelProjectDoc(proj)
					}
				}
			}
		}
	}
	runner.mu.Lock()
	if cur, lErr := runner.loadDoc(batchID); lErr == nil {
		cur.AutopilotStage = "🎞️ 正在合成多角色配音与 9:16 分格动态漫成片…"
		_ = runner.saveDocLocked(cur)
		runner.emitBatch(cur)
	}
	runner.mu.Unlock()

	tl, rErr := s.executeFullEpisodeVideoRender(ctx, batchID, topicID, b.NovelBible, b.VideoConfig, nil)
	if rErr == nil && tl != nil && b.NovelAutopilot != nil && strings.TrimSpace(b.NovelAutopilot.ProjectID) != "" {
		for _, it := range b.Items {
			if it.ID == topicID && strings.TrimSpace(it.SourceLabel) != "" {
				s.markProjectChapterStatusByLabel(b.NovelAutopilot.ProjectID, it.SourceLabel, "done")
				break
			}
		}
	}

	runner.mu.Lock()
	if cur, lErr := runner.loadDoc(batchID); lErr == nil {
		cur.AutopilotStage = ""
		_ = runner.saveDocLocked(cur)
		runner.emitBatch(cur)
	}
	runner.mu.Unlock()
}
