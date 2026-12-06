package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/yang0/handraw-client/internal/secrets"
	"github.com/yang0/handraw-client/internal/settings"
)

const (
	defaultVolcArkAudioURL   = "https://ark.cn-beijing.volces.com/api/v3/contents/generations"
	defaultSeedAudioModelID  = "doubao-seed-audio-1-5-261128"
)

// resolveVolcArkAPIKey resolves the Volcengine Ark API key used by Doubao-Seed-Audio-1.5:
// 1. OS keyring (volcengine:ark)
// 2. ARK_API_KEY environment variable
// 3. Any configured Volcengine Ark provider in settings.Get().Providers
func resolveVolcArkAPIKey() (key string, source string) {
	if v, err := secrets.Get(secrets.VolcengineArkKey); err == nil && strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v), "keyring"
	}
	if v := strings.TrimSpace(os.Getenv("ARK_API_KEY")); v != "" {
		return v, "env"
	}
	for _, p := range settings.Get().Providers {
		if !p.Enabled {
			continue
		}
		low := strings.ToLower(p.BaseURL)
		if strings.Contains(low, "volces.com") || strings.Contains(low, "volcengine") {
			if k, err := secrets.Get(secrets.ProviderKey(p.ID)); err == nil && strings.TrimSpace(k) != "" {
				return strings.TrimSpace(k), "provider:" + p.Name
			}
		}
	}
	return "", ""
}

type seedAudioCharTiming struct {
	Char  string  `json:"char"`
	Start float64 `json:"start"`
	End   float64 `json:"end"`
}

func isAlignableRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsNumber(r)
}

func extractAlignableRunes(s string) []rune {
	var out []rune
	for _, r := range s {
		if isAlignableRune(r) {
			out = append(out, unicode.ToLower(r))
		}
	}
	return out
}

// buildSeedAudio15SoundScriptPrompt crafts a cohesive cinema radio-drama prompt following
// Volcengine's Seed-Audio-1.5 Sound Script specification (character vocal anchors + subtle
// score bed + sequential Foley actions & verbatim dialogue lines across all shots).
func buildSeedAudio15SoundScriptPrompt(tl *NovelVideoTimeline, bible *NovelBible) string {
	cfg := NormalizeNovelVideoConfig(tl.Config)
	var sb strings.Builder

	// 1. Genre & score atmosphere bed
	moodDesc := "克制细腻的东方古琴与低音弦乐影视配乐低音量铺底，有人声对白时配乐自动轻柔退后，突出人声咬字清晰度与真实动作环境音效"
	switch cfg.BGMMood {
	case "epic_tension":
		moodDesc = "张力十足的影视低音大提琴与鼓点脉冲低音量铺底，随冲突递进收紧，人声清晰突出"
	case "warm_melancholy":
		moodDesc = "温暖质朴的竹笛、木吉他与柔和弦乐低音量铺底，质朴克制、富有叙事呼吸感，不喧宾夺主"
	case "mystery_night":
		moodDesc = "深沉冷冽的悬疑低频氛围弦乐轻轻铺底，空间安静深邃，突出近场人声与细节拟音"
	case "none":
		moodDesc = "无背景音乐，仅保留真实细腻的空间环境底声与动作拟音，人声近场清晰"
	}
	sb.WriteString("影视级有声漫广播剧风格。" + moodDesc + "。\n")

	// 2. Character & narrator vocal anchors:
	// - If Bible sets narratorMode == "character" (e.g. 第一人称《凡人修仙传》直接用韩立声音),
	//   bind narrator directly to that character's voicePrompt so narration & dialogue share one unified voice (#349)!
	// - Otherwise honor Bible/Config NarratorVoicePrompt verbatim (#348).
	charProfileByID := map[string]string{}
	charProfileByName := map[string]string{}
	var boundNarratorChar *NovelCharacter
	if bible != nil {
		for i := range bible.Characters {
			ch := bible.Characters[i]
			vocal := firstStr(strings.TrimSpace(ch.VoicePrompt), describeCharacterVocalProfile(ch))
			charProfileByID[ch.ID] = vocal
			if strings.TrimSpace(ch.Name) != "" {
				charProfileByName[strings.TrimSpace(ch.Name)] = vocal
			}
			if bible.NarratorMode == "character" && strings.TrimSpace(bible.NarratorCharacterID) != "" {
				if ch.ID == strings.TrimSpace(bible.NarratorCharacterID) || strings.EqualFold(strings.TrimSpace(ch.Name), strings.TrimSpace(bible.NarratorCharacterID)) {
					cCopy := ch
					boundNarratorChar = &cCopy
				}
			}
		}
	}

	narratorDesc := ""
	boundCharName := ""
	if boundNarratorChar != nil {
		boundCharName = strings.TrimSpace(boundNarratorChar.Name)
		narratorDesc = firstStr(strings.TrimSpace(boundNarratorChar.VoicePrompt), charProfileByID[boundNarratorChar.ID], describeCharacterVocalProfile(*boundNarratorChar))
	} else {
		bibleNarrPrompt := ""
		bibleNarrID := ""
		if bible != nil {
			bibleNarrPrompt = strings.TrimSpace(bible.NarratorVoicePrompt)
			bibleNarrID = strings.TrimSpace(bible.NarratorVoiceID)
		}
		narratorDesc = firstStr(bibleNarrPrompt, strings.TrimSpace(cfg.NarratorVoicePrompt), defaultNarratorVoicePromptForID(firstStr(bibleNarrID, cfg.NarratorVoiceID)))
	}

	var activeSpeakers []string
	seenSpeaker := map[string]bool{}
	for _, sh := range tl.Shots {
		for _, bt := range sh.Beats {
			name := strings.TrimSpace(bt.CharacterName)
			if bt.SpeakerRole == "character" && name != "" && !seenSpeaker[name] {
				if boundCharName != "" && strings.EqualFold(name, boundCharName) {
					continue // already unified with narrator anchor!
				}
				seenSpeaker[name] = true
				vProf := firstStr(charProfileByID[bt.CharacterID], charProfileByName[name], "成年角色声线鲜明有辨识度")
				activeSpeakers = append(activeSpeakers, fmt.Sprintf("角色「%s」（%s）", name, vProf))
			}
		}
	}

	if boundCharName != "" {
		sb.WriteString(fmt.Sprintf("人物声线设定：旁白与主角「%s」共用同一声线（%s）", boundCharName, narratorDesc))
	} else {
		sb.WriteString("人物声线设定：旁白（" + narratorDesc + "）")
	}
	for _, sp := range activeSpeakers {
		sb.WriteString("；" + sp)
	}
	sb.WriteString("。\n严格按以下顺序逐句演播，只允许逐字朗读双引号内的台词原文，严禁自行扩写、重复或添加双引号之外的任何台词字词：\n")

	// 3. Sequential per-shot Foley + verbatim dialogue/narration lines (cleanly separated per line)
	for sIdx, sh := range tl.Shots {
		foley := strings.TrimSpace(sh.SceneFoley)
		if foley == "" {
			foley = defaultFoleyForAtmosphere(sh.Atmosphere, sIdx == 0)
		}
		if foley != "" {
			foley = strings.TrimRight(foley, "。，； ")
			sb.WriteString("（场景音效：" + foley + "。）\n")
		}

		for _, bt := range sh.Beats {
			line := cleanSpokenLineForSeedAudio(bt.Text)
			if line == "" {
				continue
			}
			tone := emotionPerformancePhrase(bt.EmotionTag, bt.SpeakerRole)
			if bt.SpeakerRole == "character" && strings.TrimSpace(bt.CharacterName) != "" {
				name := strings.TrimSpace(bt.CharacterName)
				sb.WriteString(fmt.Sprintf("角色「%s」%s说：“%s”\n", name, tone, line))
			} else {
				sb.WriteString(fmt.Sprintf("旁白%s说：“%s”\n", tone, line))
			}
		}
	}

	if cfg.BGMMood != "none" {
		sb.WriteString("结尾最后一句台词落下后，环境余韵与低音配乐短暂延展后自然衰减收束。")
	}
	return sb.String()
}

func defaultNarratorVoicePromptForID(voiceID string) string {
	low := strings.ToLower(strings.TrimSpace(voiceID))
	if strings.Contains(low, "female") {
		return "二十五岁青年女性讲述者，清冷细腻女声，吐字清晰克制、富有电影独白代入感"
	}
	return "二十八岁青年男性讲述者，低沉磁性男中音，咬字干净利落、富有影视说书张力"
}

// synthesizeSeedAudio15Audition generates (and caches by hash) a clean, zero-BGM audition clip
// using Volcengine Ark Doubao-Seed-Audio-1.5 so users hear the exact vocal timbre of any
// AI-designed or user-edited voicePrompt (#348).
func (s *Server) synthesizeSeedAudio15Audition(
	ctx context.Context,
	arkKey string,
	outDir string,
	voicePrompt string,
	speakerRole string,
	speakerName string,
	sampleText string,
	speed float64,
) (clipPath string, durMs int, err error) {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return "", 0, err
	}
	cleanLine := cleanSpokenLineForSeedAudio(sampleText)
	if cleanLine == "" {
		cleanLine = "风雪推开残门，这一局，才刚刚开始。"
	}
	cleanPrompt := strings.TrimSpace(voicePrompt)
	if cleanPrompt == "" {
		cleanPrompt = defaultNarratorVoicePromptForID("")
	}
	roleLabel := "旁白"
	if speakerRole == "character" && strings.TrimSpace(speakerName) != "" {
		roleLabel = fmt.Sprintf("角色「%s」", strings.TrimSpace(speakerName))
	}

	speechRate := int(math.Round((speed - 1.0) * 100.0))
	if speechRate < -30 {
		speechRate = -30
	} else if speechRate > 40 {
		speechRate = 40
	}

	script := fmt.Sprintf(
		"纯净干声试听模式。无背景音乐，无环境杂音，人声近场清晰饱满。\n人物声线设定：%s（%s）。\n严格逐字朗读双引号内的台词原文，绝不增删改写任何字词：\n%s自然投入地说：“%s”\n",
		roleLabel, cleanPrompt, roleLabel, cleanLine,
	)

	sum := sha256.Sum256([]byte(defaultSeedAudioModelID + fmt.Sprintf("|aud|sr=%d|", speechRate) + script))
	cachedMP3 := filepath.Join(outDir, "aud_seed_"+hex.EncodeToString(sum[:10])+".mp3")
	if st, sErr := os.Stat(cachedMP3); sErr == nil && st.Size() > 1024 {
		return cachedMP3, probeAudioDurationMs(ctx, cachedMP3), nil
	}

	endpoint := defaultVolcArkAudioURL
	if strings.TrimSpace(s.volcArkAudioEndpoint) != "" {
		endpoint = strings.TrimSpace(s.volcArkAudioEndpoint)
	}
	reqPayload := map[string]any{
		"model": defaultSeedAudioModelID,
		"content": []map[string]any{
			{"type": "text", "text": script},
		},
		"output_format": "mp3",
		"audio_config": map[string]any{
			"sample_rate":   44100,
			"speech_rate":   speechRate,
			"loudness_rate": 0,
			"pitch_rate":    0,
		},
		"watermark": false,
	}
	bodyBytes, _ := json.Marshal(reqPayload)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return "", 0, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+arkKey)

	client := &http.Client{Timeout: 90 * time.Second}
	resp, err := client.Do(httpReq)
	if err != nil {
		return "", 0, fmt.Errorf("连接火山方舟 Seed-Audio-1.5 试听失败：%w", err)
	}
	defer resp.Body.Close()
	respBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", 0, fmt.Errorf("Seed-Audio-1.5 试听失败 (HTTP %d)：%s", resp.StatusCode, firstNRunes(string(respBytes), 220))
	}

	var parsed struct {
		Content struct {
			Audios []struct {
				URL string `json:"url"`
			} `json:"audios"`
		} `json:"content"`
		Error *struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return "", 0, fmt.Errorf("解析 Seed-Audio-1.5 试听响应失败：%w", err)
	}
	if parsed.Error != nil && parsed.Error.Message != "" {
		return "", 0, fmt.Errorf("Seed-Audio-1.5 试听错误 (%s)：%s", parsed.Error.Code, parsed.Error.Message)
	}
	if len(parsed.Content.Audios) == 0 || strings.TrimSpace(parsed.Content.Audios[0].URL) == "" {
		return "", 0, fmt.Errorf("Seed-Audio-1.5 未返回试听音频地址")
	}

	audioBytes, err := downloadRemoteBytes(ctx, client, parsed.Content.Audios[0].URL, 32<<20)
	if err != nil || len(audioBytes) < 1024 {
		return "", 0, fmt.Errorf("下载 Seed-Audio-1.5 试听音频失败：%v", err)
	}
	if err := os.WriteFile(cachedMP3, audioBytes, 0o644); err != nil {
		return "", 0, err
	}
	return cachedMP3, probeAudioDurationMs(ctx, cachedMP3), nil
}

func describeCharacterVocalProfile(ch NovelCharacter) string {
	combined := ch.RoleTag + " " + ch.Appearance + " " + ch.BaseFeatures
	isFemale := strings.Contains(combined, "女") || strings.Contains(combined, "娘") ||
		strings.Contains(combined, "妃") || strings.Contains(combined, "后") ||
		strings.Contains(combined, "姐") || strings.Contains(combined, "妹") || strings.Contains(combined, "少女")
	switch {
	case strings.Contains(combined, "十岁") || strings.Contains(combined, "少年") || strings.Contains(combined, "男孩") || strings.Contains(combined, "孩童"):
		return "十二三岁质朴少年音，嗓音干净清亮、带着隐忍与认真"
	case isFemale && (strings.Contains(combined, "少女") || strings.Contains(combined, "小") || strings.Contains(combined, "妹")):
		return "十七八岁灵动少女音，清脆鲜活"
	case isFemale:
		return "二十岁左右年轻女性，清冷有韧劲的女声，吐字细腻清晰"
	case strings.Contains(combined, "父") || strings.Contains(combined, "爹") || strings.Contains(combined, "老农") || strings.Contains(combined, "沧桑"):
		return "四十多岁沧桑中年父亲，嗓音低沉粗粝、寡言沉重"
	case strings.Contains(combined, "叔") || strings.Contains(combined, "胖") || strings.Contains(combined, "富态") || strings.Contains(combined, "掌柜"):
		return "四十岁富态中年男子，声音洪亮圆滑、带着热络笑意"
	case strings.Contains(combined, "老") || strings.Contains(combined, "师父") || strings.Contains(combined, "掌门") || strings.Contains(combined, "大夫"):
		return "五十多岁深沉老者，嗓音低沉阴鸷、威严老练"
	default:
		return "二十四五岁冷峻青年男性，嗓音低沉有磁性与压迫感"
	}
}

func defaultFoleyForAtmosphere(atmos string, isOpening bool) string {
	switch atmos {
	case "snow":
		if isOpening {
			return "冬夜寒风呼啸夹杂细碎风雪声从开场轻轻响起"
		}
		return "窗外风雪持续轻响"
	case "rain":
		if isOpening {
			return "夜雨淅沥敲打屋檐的环境声轻轻进入"
		}
		return "细密雨声在背景轻响"
	case "embers":
		return "炭火噼啪作响与空气中紧绷的低频氛围轻响"
	case "candle":
		return "安静的室内空间底声，烛火微弱摇曳"
	default:
		if isOpening {
			return "开阔自然的院落与山村环境微风底声轻轻铺开"
		}
		return ""
	}
}

func emotionPerformancePhrase(emotionTag, role string) string {
	switch strings.ToLower(strings.TrimSpace(emotionTag)) {
	case "hook":
		return "语气沉凝抓人、略带悬念张力地"
	case "climax":
		if role == "character" {
			return "情绪骤然紧绷、掷地有声地"
		}
		return "语调收紧、字字有力地"
	case "cliffhanger":
		return "压低声音、在句尾留出悬念余韵地"
	case "cold":
		return "声音冷冽低沉、克制平静地"
	default:
		return "语速自然稳健、富有画面感地"
	}
}

func cleanSpokenLineForSeedAudio(s string) string {
	t := strings.TrimSpace(s)
	t = strings.Trim(t, "“”\"「」『』")
	// Replace ellipsis & long dashes inside spoken quotes with clean commas so Seed-Audio-1.5
	// never treats "……" as an abbreviated quote and improvises extra sentences!
	replacer := strings.NewReplacer(
		"\n", "，",
		"……", "，",
		"…", "，",
		"...", "，",
		"——", "，",
		"--", "，",
		"「", "",
		"」", "",
		"『", "",
		"』", "",
		"“", "",
		"”", "",
		"\"", "",
	)
	t = replacer.Replace(t)
	for strings.Contains(t, "，，") {
		t = strings.ReplaceAll(t, "，，", "，")
	}
	t = strings.Trim(t, "，、； ")
	if t != "" && !strings.HasSuffix(t, "。") && !strings.HasSuffix(t, "！") && !strings.HasSuffix(t, "？") {
		t += "。"
	}
	return strings.TrimSpace(t)
}

func (s *Server) synthesizeEpisodeWithSeedAudio15(
	ctx context.Context,
	arkKey string,
	workDir string,
	tl *NovelVideoTimeline,
	bible *NovelBible,
) error {
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		return err
	}
	prompt := buildSeedAudio15SoundScriptPrompt(tl, bible)
	sum := sha256.Sum256([]byte(defaultSeedAudioModelID + fmt.Sprintf("|sr=%d|", int(math.Round((tl.Config.NarratorSpeed-1.0)*100.0))) + prompt))
	cacheHash := hex.EncodeToString(sum[:10])
	cachedMP3 := filepath.Join(workDir, "seed_audio_"+cacheHash+".mp3")
	cachedJSONL := filepath.Join(workDir, "seed_audio_"+cacheHash+".jsonl")
	cachedSRT := filepath.Join(workDir, "seed_audio_"+cacheHash+".srt")

	var rawJSONL, rawSRT string
	if st, err := os.Stat(cachedMP3); err == nil && st.Size() > 2048 {
		bJ, _ := os.ReadFile(cachedJSONL)
		bS, _ := os.ReadFile(cachedSRT)
		rawJSONL = string(bJ)
		rawSRT = string(bS)
	} else {
		endpoint := defaultVolcArkAudioURL
		if strings.TrimSpace(s.volcArkAudioEndpoint) != "" {
			endpoint = strings.TrimSpace(s.volcArkAudioEndpoint)
		}

		s.Emit("novel_video_progress", map[string]any{
			"batchId": tl.BatchID,
			"topicId": tl.TopicID,
			"pct":     24,
			"stage":   "🎭 正在请求火山方舟 Doubao-Seed-Audio-1.5 合成全景多角色广播剧（对白 + 场景拟音 + 配乐）…",
		})

		speechRate := int(math.Round((tl.Config.NarratorSpeed - 1.0) * 100.0))
		if speechRate < -30 {
			speechRate = -30
		} else if speechRate > 40 {
			speechRate = 40
		}

		reqPayload := map[string]any{
			"model": defaultSeedAudioModelID,
			"content": []map[string]any{
				{
					"type": "text",
					"text": prompt,
				},
			},
			"output_format": "mp3",
			"audio_config": map[string]any{
				"sample_rate":   44100,
				"speech_rate":   speechRate,
				"loudness_rate": 0,
				"pitch_rate":    0,
			},
			"include":   []string{"subtitles.srt", "subtitles.jsonl"},
			"watermark": false,
		}
		bodyBytes, _ := json.Marshal(reqPayload)

		httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
		if err != nil {
			return err
		}
		httpReq.Header.Set("Content-Type", "application/json")
		httpReq.Header.Set("Authorization", "Bearer "+arkKey)

		client := &http.Client{Timeout: 180 * time.Second}
		resp, err := client.Do(httpReq)
		if err != nil {
			return fmt.Errorf("连接火山方舟 Seed-Audio-1.5 失败：%w", err)
		}
		defer resp.Body.Close()
		respBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return fmt.Errorf("Seed-Audio-1.5 请求失败 (HTTP %d)：%s", resp.StatusCode, firstNRunes(string(respBytes), 260))
		}

		var parsed struct {
			Content struct {
				Audios []struct {
					URL string `json:"url"`
				} `json:"audios"`
				Subtitles []struct {
					Format string `json:"format"`
					URL    string `json:"url"`
				} `json:"subtitles"`
			} `json:"content"`
			Usage struct {
				DurationMs int `json:"duration_ms"`
			} `json:"usage"`
			Error *struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(respBytes, &parsed); err != nil {
			return fmt.Errorf("解析 Seed-Audio-1.5 响应失败：%w", err)
		}
		if parsed.Error != nil && parsed.Error.Message != "" {
			return fmt.Errorf("Seed-Audio-1.5 错误 (%s)：%s", parsed.Error.Code, parsed.Error.Message)
		}
		if len(parsed.Content.Audios) == 0 || strings.TrimSpace(parsed.Content.Audios[0].URL) == "" {
			return fmt.Errorf("Seed-Audio-1.5 未返回音频下载地址")
		}

		s.Emit("novel_video_progress", map[string]any{
			"batchId": tl.BatchID,
			"topicId": tl.TopicID,
			"pct":     72,
			"stage":   "📥 正在下载全景广播剧母带与毫秒级字级时间戳…",
		})

		audioBytes, err := downloadRemoteBytes(ctx, client, parsed.Content.Audios[0].URL, 64<<20)
		if err != nil || len(audioBytes) < 1024 {
			return fmt.Errorf("下载 Seed-Audio-1.5 音频失败：%v", err)
		}
		if err := os.WriteFile(cachedMP3, audioBytes, 0o644); err != nil {
			return err
		}

		for _, sub := range parsed.Content.Subtitles {
			if strings.TrimSpace(sub.URL) == "" {
				continue
			}
			sbBytes, dErr := downloadRemoteBytes(ctx, client, sub.URL, 4<<20)
			if dErr != nil {
				continue
			}
			switch strings.ToLower(strings.TrimSpace(sub.Format)) {
			case "jsonl":
				rawJSONL = string(sbBytes)
				_ = os.WriteFile(cachedJSONL, sbBytes, 0o644)
			case "srt":
				rawSRT = string(sbBytes)
				_ = os.WriteFile(cachedSRT, sbBytes, 0o644)
			}
		}
	}

	masterCopy := filepath.Join(workDir, "master_audio.mp3")
	if raw, rErr := os.ReadFile(cachedMP3); rErr == nil {
		_ = os.WriteFile(masterCopy, raw, 0o644)
	} else {
		masterCopy = cachedMP3
	}

	totalDurMs := probeAudioDurationMs(ctx, masterCopy)
	if totalDurMs <= 0 {
		totalDurMs = maxInt(5000, tl.TotalDurationMs)
	}

	charTimings := parseSeedAudioJSONLTimings(rawJSONL)
	alignTimelineToSeedAudioCharTimings(tl, charTimings, totalDurMs)
	tl.MasterAudioPath = masterCopy
	tl.TotalDurationMs = totalDurMs
	if rawSRT != "" {
		srtOut := filepath.Join(workDir, "seed_subtitles.srt")
		_ = os.WriteFile(srtOut, []byte(rawSRT), 0o644)
	}
	return nil
}

func downloadRemoteBytes(ctx context.Context, client *http.Client, rawURL string, maxBytes int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, maxBytes))
}

func parseSeedAudioJSONLTimings(rawJSONL string) []seedAudioCharTiming {
	var out []seedAudioCharTiming
	for _, line := range strings.Split(rawJSONL, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var item seedAudioCharTiming
		if json.Unmarshal([]byte(line), &item) == nil && item.Char != "" {
			rs := []rune(item.Char)
			if len(rs) > 0 && isAlignableRune(rs[0]) && item.End >= item.Start {
				item.Char = string(unicode.ToLower(rs[0]))
				out = append(out, item)
			}
		}
	}
	return out
}

// alignTimelineToSeedAudioCharTimings maps each shot's beats onto the exact spoken character
// timestamps from Seed-Audio-1.5's subtitles.jsonl so page transitions fall precisely inside
// the natural breath/Foley gap between consecutive comic pages!
func alignTimelineToSeedAudioCharTimings(tl *NovelVideoTimeline, chars []seedAudioCharTiming, totalDurMs int) {
	if len(tl.Shots) == 0 {
		return
	}
	type beatRef struct {
		shotIdx int
		beatIdx int
		runes   []rune
	}
	var allBeats []beatRef
	totalExpectedRunes := 0
	for si := range tl.Shots {
		for bi := range tl.Shots[si].Beats {
			rs := extractAlignableRunes(tl.Shots[si].Beats[bi].Text)
			if len(rs) == 0 {
				rs = []rune{'a'}
			}
			allBeats = append(allBeats, beatRef{shotIdx: si, beatIdx: bi, runes: rs})
			totalExpectedRunes += len(rs)
		}
	}

	if len(chars) < 4 || len(allBeats) == 0 {
		// Proportional fallback scaling to exact totalDurMs
		populateEstimatedDraftTimings(&tl.Shots)
		oldTotal := maxInt(1, tl.Shots[len(tl.Shots)-1].EndMs)
		scale := float64(totalDurMs) / float64(oldTotal)
		for si := range tl.Shots {
			sh := &tl.Shots[si]
			sh.StartMs = int(math.Round(float64(sh.StartMs) * scale))
			if si == len(tl.Shots)-1 {
				sh.EndMs = totalDurMs
			} else {
				sh.EndMs = int(math.Round(float64(sh.EndMs) * scale))
			}
			sh.DurationMs = maxInt(400, sh.EndMs-sh.StartMs)
			for bi := range sh.Beats {
				bt := &sh.Beats[bi]
				bt.StartMs = int(math.Round(float64(bt.StartMs) * scale))
				bt.EndMs = int(math.Round(float64(bt.EndMs) * scale))
				bt.AudioDurMs = maxInt(200, bt.EndMs-bt.StartMs)
			}
		}
		return
	}

	// Greedy + lookahead monotonic character matching across chars[]
	cursor := 0
	nChars := len(chars)
	cumRunes := 0

	for _, br := range allBeats {
		bt := &tl.Shots[br.shotIdx].Beats[br.beatIdx]
		if cursor >= nChars {
			lastMs := int(chars[nChars-1].End * 1000.0)
			bt.StartMs = minInt(totalDurMs-300, lastMs)
			bt.EndMs = minInt(totalDurMs, bt.StartMs+300)
			bt.AudioDurMs = maxInt(150, bt.EndMs-bt.StartMs)
			continue
		}

		// Match first rune of beat within a narrow lookahead window
		startIdx := cursor
		firstR := br.runes[0]
		maxLook := minInt(nChars-1, cursor+10)
		for k := cursor; k <= maxLook; k++ {
			if []rune(chars[k].Char)[0] == firstR {
				startIdx = k
				break
			}
		}

		// Advance through beat runes with small tolerance for number/word normalization
		pos := startIdx
		for ri := 0; ri < len(br.runes) && pos < nChars; ri++ {
			targetR := br.runes[ri]
			matched := false
			for look := 0; look <= 4 && pos+look < nChars; look++ {
				if []rune(chars[pos+look].Char)[0] == targetR {
					pos = pos + look + 1
					matched = true
					break
				}
			}
			if !matched {
				// Proportional step if ASR/audio normalized digits (e.g. 3 -> 三)
				expectedFrac := float64(cumRunes+ri+1) / float64(maxInt(1, totalExpectedRunes))
				propPos := int(math.Round(expectedFrac * float64(nChars)))
				if propPos > pos && propPos <= nChars {
					pos = minInt(pos+2, propPos)
				}
			}
		}
		endIdx := maxInt(startIdx, minInt(nChars-1, pos-1))
		cursor = minInt(nChars, endIdx+1)
		cumRunes += len(br.runes)

		bt.StartMs = int(math.Round(chars[startIdx].Start * 1000.0))
		bt.EndMs = maxInt(bt.StartMs+180, int(math.Round(chars[endIdx].End*1000.0)))
		bt.AudioDurMs = bt.EndMs - bt.StartMs
	}

	// Derive clean, contiguous Shot [StartMs, EndMs] boundaries right inside the Foley/breath gaps!
	shotSpokenStart := make([]int, len(tl.Shots))
	shotSpokenEnd := make([]int, len(tl.Shots))
	for si, sh := range tl.Shots {
		if len(sh.Beats) > 0 {
			shotSpokenStart[si] = sh.Beats[0].StartMs
			shotSpokenEnd[si] = sh.Beats[len(sh.Beats)-1].EndMs
		} else if si > 0 {
			shotSpokenStart[si] = shotSpokenEnd[si-1] + 800
			shotSpokenEnd[si] = shotSpokenStart[si] + 2000
		} else {
			shotSpokenStart[si] = 0
			shotSpokenEnd[si] = minInt(totalDurMs, 2500)
		}
	}

	var cues []NovelSubtitleCue
	cueIdx := 1
	for si := range tl.Shots {
		sh := &tl.Shots[si]
		if si == 0 {
			sh.StartMs = 0
		} else {
			sh.StartMs = tl.Shots[si-1].EndMs
		}

		if si == len(tl.Shots)-1 {
			sh.EndMs = totalDurMs
		} else {
			curEnd := shotSpokenEnd[si]
			nxtStart := shotSpokenStart[si+1]
			var boundary int
			if nxtStart > curEnd+240 {
				// Place cut ~180ms before next page's voice begins so the transition settles right as they speak!
				boundary = maxInt(curEnd+120, nxtStart-180)
			} else {
				boundary = (curEnd + nxtStart) / 2
			}
			minEnd := sh.StartMs + 900
			maxEnd := totalDurMs - (len(tl.Shots)-1-si)*900
			sh.EndMs = maxInt(minEnd, minInt(maxEnd, boundary))
		}
		sh.DurationMs = maxInt(500, sh.EndMs-sh.StartMs)

		for _, bt := range sh.Beats {
			cues = append(cues, NovelSubtitleCue{
				Index:         cueIdx,
				StartMs:       bt.StartMs,
				EndMs:         bt.EndMs,
				SpeakerRole:   bt.SpeakerRole,
				CharacterName: bt.CharacterName,
				EmotionTag:    bt.EmotionTag,
				Text:          cleanSpokenLineForSeedAudio(bt.Text),
			})
			cueIdx++
		}
	}
	tl.Subtitles = cues
}

// extractAudioImpactEnvelope decodes masterAudioPath to 16kHz mono PCM via ffmpeg and returns
// a normalized [0.0 ~ 1.0] percussive transient envelope at exact video FPS so heavy Foley hits
// (door crash, pipe slam, sword draw) trigger subtle frame-accurate visual pulses!
func extractAudioImpactEnvelope(ctx context.Context, audioPath string, fps, totalFrames int) []float32 {
	out := make([]float32, maxInt(1, totalFrames))
	ff, err := resolveExternalMediaTool("ffmpeg")
	if err != nil || strings.TrimSpace(audioPath) == "" || fps <= 0 || totalFrames <= 0 {
		return out
	}
	sr := 16000
	cmd := newHiddenCmd(ctx, ff,
		"-hide_banner", "-loglevel", "error",
		"-i", audioPath,
		"-ac", "1",
		"-ar", strconv.Itoa(sr),
		"-f", "s16le",
		"pipe:1",
	)
	rawPCM, err := cmd.Output()
	if err != nil || len(rawPCM) < 64 {
		return out
	}

	nSamples := len(rawPCM) / 2
	rms := make([]float64, totalFrames)
	samplesPerFrame := float64(sr) / float64(fps)

	for f := 0; f < totalFrames; f++ {
		s0 := int(float64(f) * samplesPerFrame)
		s1 := minInt(nSamples, int(float64(f+1)*samplesPerFrame))
		if s1 <= s0 {
			continue
		}
		var sumSq float64
		for s := s0; s < s1; s++ {
			v := float64(int16(binary.LittleEndian.Uint16(rawPCM[s*2:]))) / 32768.0
			sumSq += v * v
		}
		rms[f] = math.Sqrt(sumSq / float64(s1-s0))
	}

	// Compute positive onset flux (percussive attack spikes above rolling 250ms floor)
	win := maxInt(3, fps/4)
	flux := make([]float64, totalFrames)
	maxFlux := 0.0
	for f := 0; f < totalFrames; f++ {
		var avgPrev float64
		cnt := 0
		for k := maxInt(0, f-win); k < f; k++ {
			avgPrev += rms[k]
			cnt++
		}
		if cnt > 0 {
			avgPrev /= float64(cnt)
		}
		diff := rms[f] - avgPrev*1.35
		if diff > 0.035 {
			flux[f] = diff
			if diff > maxFlux {
				maxFlux = diff
			}
		}
	}
	if maxFlux <= 1e-5 {
		return out
	}

	// Smooth attack + exponential 180ms decay envelope for organic damped micro-pulse
	decay := math.Exp(-1.0 / (0.11 * float64(fps)))
	curEnv := 0.0
	for f := 0; f < totalFrames; f++ {
		norm := flux[f] / maxFlux
		if norm > 0.42 {
			spike := (norm - 0.42) / 0.58
			if spike > curEnv {
				curEnv = spike
			}
		}
		out[f] = float32(math.Min(1.0, curEnv))
		curEnv *= decay
	}
	return out
}
