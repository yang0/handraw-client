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
	defaultVolcArkAudioURL  = "https://ark.cn-beijing.volces.com/api/v3/contents/generations"
	defaultSeedAudioModelID = "doubao-seed-audio-1-5-261128"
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

// defaultScoreDirectionForMood returns a vivid, audible cinema score arc for Seed-Audio-1.5
// so episodes reliably render unmistakable BGM instrumentation instead of dry speech (#350, #351).
func defaultScoreDirectionForMood(mood, genre string) string {
	g := strings.TrimSpace(genre)
	switch strings.ToLower(strings.TrimSpace(mood)) {
	case "auto":
		switch {
		case strings.Contains(g, "科幻") || strings.Contains(g, "赛博") || strings.Contains(g, "末世") || strings.Contains(g, "机甲"):
			return "开场由冷冽宽阔的模拟合成器氛围垫与低频电子脉冲清晰入场，中段随危机逼近加入紧绷的低音贝斯与金属质感节拍，结尾留出深空余韵渐弱"
		case strings.Contains(g, "都市") || strings.Contains(g, "现代") || strings.Contains(g, "推理") || strings.Contains(g, "悬疑") || strings.Contains(g, "商战"):
			return "开场由克制锐利的独奏钢琴单音与低频弦乐铺底建立电影质感，中段随人物心理博弈加入轻快紧张的弦乐拨奏与脉动节拍，结尾以悬停和弦收束"
		case strings.Contains(g, "甜") || strings.Contains(g, "校园") || strings.Contains(g, "治愈") || strings.Contains(g, "日常"):
			return "开场由明快温暖的原声木吉他与轻柔钢琴奏出清澈主旋律，中段配合情绪流动加入柔和弦乐衬托，结尾余韵轻盈舒缓收尾"
		case strings.Contains(g, "武侠") || strings.Contains(g, "江湖") || strings.Contains(g, "战争") || strings.Contains(g, "历史"):
			return "开场由苍劲洞箫与低沉中国大鼓奠定江湖厚重气场，中段随冲突激化加入凌厉二胡与紧促弦乐推进张力，结尾箫声与鼓韵悠长回响"
		case strings.Contains(g, "仙侠") || strings.Contains(g, "修仙") || strings.Contains(g, "玄幻"):
			return "开场由清越古琴拨弦与竹笛长音奠定古典仙侠山野意境，中段随命运转折渗入低沉大提琴弦乐铺陈厚重悬念张力，结尾琴音与弦乐余韵清晰延展收束"
		default:
			return "开场由清冷东方古琴泛音与电影低音弦乐清晰入场奠定叙事氛围，中段随剧情冲突逐步推高弦乐与低频节拍张力，结尾主旋律余韵悠长渐弱收束"
		}
	case "epic_tension":
		return "开场低音大提琴与沉稳战鼓脉冲清晰铺入，中段随人物交锋加入紧迫弦乐拨奏推进张力，结尾以强力低频弦乐与鼓点余韵悬停收束"
	case "warm_melancholy":
		return "开场由清润竹笛与拨弦古琴奏出质朴舒缓的叙事主旋律，中段配合情感起伏以温厚大提琴托底，结尾竹笛与弦乐悠长回响渐弱"
	case "mystery_night":
		return "开场低沉冷冽的悬疑低频弦乐与空灵古筝泛音清晰响起，中段加入克制的心跳般低音脉冲拉紧暗夜悬念，结尾余音拉长不散"
	case "none":
		return "无背景音乐，全程突出真实细腻的空间环境底声、物理动作拟音与近场人声对白"
	default: // palace_suspense
		if strings.Contains(g, "仙侠") || strings.Contains(g, "修仙") || strings.Contains(g, "玄幻") {
			return "开场由清越古琴拨弦与竹笛长音奠定古典仙侠山野意境，中段随剧情转折渗入低沉大提琴弦乐铺陈命运厚重与悬念张力，结尾琴音与弦乐余韵清晰延展收束"
		}
		return "开场由东方古琴清冷泛音与低音大提琴铺底建立影视悬疑氛围，中段随对白博弈逐步收紧弦乐节拍增强压迫感，结尾留出悠长悬念弦乐与琴音余韵"
	}
}

func openingScoreStageCue(mood, scoreDir string) string {
	switch strings.ToLower(strings.TrimSpace(mood)) {
	case "epic_tension":
		return "低音大提琴与沉稳鼓点影视配乐清晰响起，迅速奠定紧绷对峙氛围"
	case "warm_melancholy":
		return "清润竹笛与古琴拨弦主旋律柔和清晰地奏响，带出质朴而富有画面感的叙事呼吸"
	case "mystery_night":
		return "深沉冷冽的悬疑弦乐与空灵泛音清晰入场，拉满暗夜未知感"
	case "none":
		return ""
	default: // auto | palace_suspense | custom
		if strings.TrimSpace(scoreDir) != "" {
			return "影视原声配乐清晰响起：" + firstNRunes(strings.TrimRight(strings.TrimSpace(scoreDir), "。； "), 48)
		}
		return "定制电影原声配乐清晰奏响，迅速奠定故事时代质感与情绪基调"
	}
}

// inferFoleyFromBeatsAndAtmosphere mines concrete physical action & environment sound effects
// from a shot's spoken beats + atmosphere when sceneFoley is missing (#350).
func inferFoleyFromBeatsAndAtmosphere(sh NovelVideoShot, isOpening bool) string {
	var allText strings.Builder
	for _, bt := range sh.Beats {
		allText.WriteString(bt.Text)
		allText.WriteRune(' ')
	}
	txt := allText.String()
	checks := [][2]string{
		{"旱烟杆", "竹旱烟杆在鞋底轻轻磕击发出清脆啪嗒声"},
		{"啪嗒", "干脆的器物敲击啪嗒声清晰响起"},
		{"咚", "重物咚地一声沉沉按落在木桌上"},
		{"碎银", "几块碎银叮当清脆地滚落在粗糙木桌面上"},
		{"银子", "碎银相互碰撞发出清脆叮当金属声"},
		{"叮当", "清脆金属叮当碰撞声"},
		{"马车", "旧马车木轮轻碾土路发出吱呀声与马匹轻嘶"},
		{"柴捆", "草鞋踩在泥土院落上停步，沉重柴捆靠放柴垛发出干枝摩擦声"},
		{"背柴", "脚步踏过山间土路，背上柴火枝叶沙沙轻响"},
		{"油灯", "寂静深沉的乡村深夜，屋外微风穿过漏风屋檐，油灯灯芯偶尔轻爆一声"},
		{"屋顶", "深夜漏风老屋里细微的风声与远处虫鸣"},
		{"雾", "清晨山村薄雾里的微风轻拂与远处鸡鸣鸟叫"},
		{"包袱", "粗布包袱轻轻系紧的布料摩擦声与低微脚步声"},
		{"山门", "开阔山谷间阵阵山风掠过松林的呼啸环境声"},
		{"敲门", "沉闷急促的木门敲击声"},
		{"推门", "老旧木门吱呀一声被缓缓推开"},
		{"撞开", "厚重木门被猛地撞开伴随一阵穿堂风"},
		{"拔剑", "冷冽清脆的金属长剑出鞘摩擦声"},
		{"剑", "兵器寒光破风的清脆轻鸣"},
		{"茶", "瓷杯轻放桌面与温茶倾倒的水流声"},
		{"跪", "膝盖重重落在石板地上的沉闷摩擦声"},
		{"脚步", "沉稳脚步踩在石板与泥土上的清晰足音"},
		{"大雪", "寒风呼啸夹杂细密风雪吹打窗棂的声响"},
		{"雨", "细密夜雨敲打屋檐瓦片的淅沥雨声"},
		{"火", "室内炭火噼啪轻响与空气紧绷底声"},
		{"钟", "远处山寺沉厚悠远的铜钟回响"},
		{"雷", "低沉闷雷在远空缓缓滚过"},
	}
	var cues []string
	seen := map[string]bool{}
	for _, kv := range checks {
		if strings.Contains(txt, kv[0]) && !seen[kv[1]] {
			seen[kv[1]] = true
			cues = append(cues, kv[1])
			if len(cues) >= 2 {
				break
			}
		}
	}
	if len(cues) > 0 {
		return strings.Join(cues, "，")
	}
	base := defaultFoleyForAtmosphere(sh.Atmosphere, isOpening)
	if base != "" {
		return base
	}
	return "真实细腻的现场空间环境底声与细微衣袂动作摩擦声"
}

// resolveEffectiveNarratorAndCast resolves the active narrator vocal description, optional bound
// protagonist character, and per-character vocal profiles from Bible + VideoConfig (#349, #350).
func resolveEffectiveNarratorAndCast(cfg NovelVideoConfig, bible *NovelBible) (
	boundChar *NovelCharacter,
	narratorDesc string,
	narratorVoiceID string,
	charProfileByID map[string]string,
	charProfileByName map[string]string,
) {
	charProfileByID = map[string]string{}
	charProfileByName = map[string]string{}
	narratorVoiceID = firstStr(strings.TrimSpace(cfg.NarratorVoiceID), DefaultVolcNarratorVoice)

	if bible != nil {
		for i := range bible.Characters {
			ch := bible.Characters[i]
			effVP := ch.EffectiveVoicePrompt()
			vocal := firstStr(effVP, describeCharacterVocalProfile(ch))
			charProfileByID[ch.ID] = vocal
			if nm := strings.TrimSpace(ch.Name); nm != "" {
				charProfileByName[nm] = vocal
			}
			if bible.NarratorMode == "character" && strings.TrimSpace(bible.NarratorCharacterID) != "" {
				if ch.ID == strings.TrimSpace(bible.NarratorCharacterID) || strings.EqualFold(strings.TrimSpace(ch.Name), strings.TrimSpace(bible.NarratorCharacterID)) {
					cCopy := ch
					boundChar = &cCopy
				}
			}
		}
	}

	if boundChar != nil {
		narratorDesc = firstStr(boundChar.EffectiveVoicePrompt(), charProfileByID[boundChar.ID], describeCharacterVocalProfile(*boundChar))
		if effVID := boundChar.EffectiveVoiceID(); effVID != "" {
			narratorVoiceID = effVID
		}
	} else {
		bibleNarrPrompt := ""
		bibleNarrID := ""
		if bible != nil {
			bibleNarrPrompt = strings.TrimSpace(bible.NarratorVoicePrompt)
			bibleNarrID = strings.TrimSpace(bible.NarratorVoiceID)
		}
		if bibleNarrID != "" {
			narratorVoiceID = bibleNarrID
		}
		narratorDesc = firstStr(bibleNarrPrompt, strings.TrimSpace(cfg.NarratorVoicePrompt), defaultNarratorVoicePromptForID(narratorVoiceID))
	}
	return boundChar, narratorDesc, narratorVoiceID, charProfileByID, charProfileByName
}

// computeTimelineAudioSignature produces a deterministic fingerprint covering all vocal settings,
// narrator-character binding, BGM mood/score direction, Foley cues, and beat lines so any change
// in Node 3 (设定圣经) or Node 5 automatically invalidates stale master_audio.mp3 (#350).
func computeTimelineAudioSignature(tl *NovelVideoTimeline, bible *NovelBible) string {
	if tl == nil {
		return ""
	}
	cfg := NormalizeNovelVideoConfig(tl.Config)
	boundChar, narrDesc, narrVID, charProfID, charProfName := resolveEffectiveNarratorAndCast(cfg, bible)
	var sb strings.Builder
	fmt.Fprintf(&sb, "v3|eng=%s|bgm=%s|bgmp=%s|vol=%.2f|cbgm=%s|sfx=%v|spd=%.2f|nv=%s|np=%s|sd=%s|",
		cfg.AudioEngine, cfg.BGMMood, cfg.BGMPrompt, cfg.BGMVolume, cfg.CustomBGMPath, cfg.SFXEnabled,
		cfg.NarratorSpeed, narrVID, narrDesc, strings.TrimSpace(tl.ScoreDirection))
	if boundChar != nil {
		fmt.Fprintf(&sb, "bound=%s:%s:%s:%s:%s|", boundChar.ID, boundChar.Name, boundChar.ActiveLookID, boundChar.EffectiveVoiceID(), boundChar.EffectiveVoicePrompt())
	}
	if bible != nil {
		for _, ch := range bible.Characters {
			fmt.Fprintf(&sb, "ch=%s:%s:%s:%s:%s|", ch.ID, ch.Name, ch.ActiveLookID, ch.EffectiveVoiceID(), ch.EffectiveVoicePrompt())
		}
	}
	for _, sh := range tl.Shots {
		fmt.Fprintf(&sb, "sh=%d|at=%s|fl=%s|sfx=%s|", sh.Index, sh.Atmosphere, strings.TrimSpace(sh.SceneFoley), strings.Join(sh.OnScreenSFX, ","))
		for _, bt := range sh.Beats {
			cProf := firstStr(charProfID[bt.CharacterID], charProfName[strings.TrimSpace(bt.CharacterName)])
			fmt.Fprintf(&sb, "bt=%s:%s:%s:%s:%s:%.2f:%.2f:%s:%s|",
				bt.SpeakerRole, bt.CharacterID, bt.CharacterName, bt.VoiceID, bt.EmotionTag,
				bt.Speed, bt.PauseAfterSec, strings.TrimSpace(bt.Text), cProf)
		}
	}
	sum := sha256.Sum256([]byte(sb.String()))
	return hex.EncodeToString(sum[:12])
}

// buildSeedAudio15SoundScriptPrompt crafts a cohesive cinema radio-drama prompt following
// Volcengine's Seed-Audio-1.5 Sound Script specification (character vocal anchors + audible
// cinema score arc + sequential Foley actions & verbatim dialogue lines across all shots).
func buildSeedAudio15SoundScriptPrompt(tl *NovelVideoTimeline, bible *NovelBible) string {
	cfg := NormalizeNovelVideoConfig(tl.Config)
	var sb strings.Builder

	bibleGenre := ""
	if bible != nil {
		bibleGenre = bible.Genre
	}
	scoreArc := firstStr(strings.TrimSpace(tl.ScoreDirection), strings.TrimSpace(cfg.BGMPrompt), defaultScoreDirectionForMood(cfg.BGMMood, bibleGenre))

	// 1. Cinema Radio-Drama Production & Audible Score Direction (#350, #352)
	// Avoid hardcoded "有磁性" here because it strongly biases Seed-Audio-1.5 toward a deep adult male baritone
	// even when the protagonist/narrator is a young boy, teen, or female character!
	if cfg.BGMMood == "none" {
		sb.WriteString("电影级有声漫全景广播剧制作。无背景音乐，全程保留真实细腻的空间环境底声与高颗粒度物理动作拟音，人声近场清晰自然、严格贴合每个角色设定的性别与年龄音色。\n")
	} else {
		sb.WriteString("电影级有声漫全景广播剧制作。配乐编排：" + strings.TrimRight(scoreArc, "。") + "。全程保持清晰可听、有层次起伏的立体声影视配乐与真实物理动作拟音（SFX/Foley），人声近场清晰自然、严格贴合各自角色的性别与年龄音色，配乐与拟音自然交融，严禁做成没有配乐与音效的纯干声朗读。\n")
	}

	// 2. Character & narrator vocal anchors (#348, #349, #350)
	boundNarratorChar, narratorDesc, _, charProfileByID, charProfileByName := resolveEffectiveNarratorAndCast(cfg, bible)
	boundCharName := ""
	if boundNarratorChar != nil {
		boundCharName = strings.TrimSpace(boundNarratorChar.Name)
	}

	var activeSpeakers []string
	seenSpeaker := map[string]bool{}
	for _, sh := range tl.Shots {
		for _, bt := range sh.Beats {
			name := strings.TrimSpace(bt.CharacterName)
			if bt.SpeakerRole == "character" && name != "" && !seenSpeaker[name] {
				if boundCharName != "" && strings.EqualFold(name, boundCharName) {
					continue // unified with narrator anchor!
				}
				seenSpeaker[name] = true
				vProf := firstStr(charProfileByID[bt.CharacterID], charProfileByName[name], "成年角色声线鲜明有辨识度")
				activeSpeakers = append(activeSpeakers, fmt.Sprintf("角色「%s」（%s）", name, vProf))
			}
		}
	}

	if boundCharName != "" {
		sb.WriteString(fmt.Sprintf("人物声线铁律：本集由主角「%s」亲口以第一人称讲述并演绎自己的对白，没有外部成年男播音员！主角「%s」所有自述与对白必须严格共用同一声线（%s），全程保持同一性别、年龄与音高质感，绝不可切换成低沉成年男旁白", boundCharName, boundCharName, narratorDesc))
	} else {
		sb.WriteString("人物声线铁律：旁白（" + narratorDesc + "）")
	}
	for _, sp := range activeSpeakers {
		sb.WriteString("；" + sp)
	}
	sb.WriteString("。\n严格按以下顺序逐句演播，括号内的配乐与场景动作拟音只作声音渲染不可念出文字，双引号内必须逐字朗读原文，严禁扩写、重复或遗漏任何台词：\n")

	// Opening audible music entry cue — enters concurrently with Shot 1 speech so Page 1 never stalls (#350, #387)
	if openCue := openingScoreStageCue(cfg.BGMMood, tl.ScoreDirection); openCue != "" {
		sb.WriteString("（开场配乐入场：" + openCue + "，零前奏空拍、与首句人声同步切入。）\n")
	}

	// 3. Sequential per-shot Foley + score arc progression + verbatim dialogue/narration lines
	midIdx := len(tl.Shots) / 2
	for sIdx, sh := range tl.Shots {
		if cfg.BGMMood != "none" && len(tl.Shots) >= 4 {
			if sIdx == midIdx {
				sb.WriteString("（配乐推进：背景配乐层次微微抬升收紧，增强剧情转折与情绪张力。）\n")
			} else if sh.Role == "climax" || sh.Role == "cliffhanger" || sIdx == len(tl.Shots)-1 {
				sb.WriteString("（高潮悬念配乐：低音弦乐与主旋律张力拉紧，突出关键戏剧冲突与未完待续感。）\n")
			}
		}

		foley := firstStr(strings.TrimSpace(sh.SceneFoley), inferFoleyFromBeatsAndAtmosphere(sh, sIdx == 0))
		if len(sh.OnScreenSFX) > 0 {
			var missingSFX []string
			for _, sfx := range sh.OnScreenSFX {
				core := comicSFXCoreToken(sfx)
				if core != "" && !strings.Contains(foley, core) {
					missingSFX = append(missingSFX, describeComicSFXAsFoley(sfx))
				}
			}
			if len(missingSFX) > 0 {
				if foley == "" {
					foley = strings.Join(missingSFX, "；")
				} else {
					foley = strings.Join(missingSFX, "；") + "；" + foley
				}
			}
		}
		if foley != "" {
			foley = strings.TrimRight(foley, "。，； ")
			fastSyncSuffix := ""
			if sIdx < 3 && (len(tl.Shots) <= 3 || sIdx < len(tl.Shots)-1) {
				fastSyncSuffix = "，与本镜人声自然融合、节奏明快不抢词"
			}
			if len(sh.OnScreenSFX) > 0 {
				sb.WriteString("（画面同步音效与动作拟音：" + foley + fastSyncSuffix + "。）\n")
			} else {
				sb.WriteString("（场景与动作拟音：" + foley + fastSyncSuffix + "。）\n")
			}
		}

		for _, bt := range sh.Beats {
			line := cleanSpokenLineForSeedAudio(bt.Text)
			if line == "" {
				continue
			}
			if bt.SpeakerRole == "character" && strings.TrimSpace(bt.CharacterName) != "" {
				name := strings.TrimSpace(bt.CharacterName)
				spkProf := firstStr(charProfileByID[bt.CharacterID], charProfileByName[name])
				if boundCharName != "" && strings.EqualFold(name, boundCharName) {
					spkProf = narratorDesc
				}
				tone := emotionPerformancePhrase(bt.EmotionTag, bt.SpeakerRole, spkProf)
				sb.WriteString(fmt.Sprintf("角色「%s」%s说：“%s”\n", name, tone, line))
			} else if boundCharName != "" {
				// Omit the token "旁白" on every line when bound to a character so Seed-Audio-1.5
				// does NOT snap back to its deep adult-male audiobook narrator prior (#352)!
				tone := emotionPerformancePhrase(bt.EmotionTag, "character", narratorDesc)
				sb.WriteString(fmt.Sprintf("角色「%s」%s说：“%s”\n", boundCharName, tone, line))
			} else {
				tone := emotionPerformancePhrase(bt.EmotionTag, bt.SpeakerRole, narratorDesc)
				sb.WriteString(fmt.Sprintf("旁白%s说：“%s”\n", tone, line))
			}
		}
	}

	if cfg.BGMMood != "none" {
		sb.WriteString("（结尾配乐收束：最后一句台词落下后，主旋律影视配乐与环境余韵清晰扬起延展约2秒后自然渐弱收尾。）")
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

// Keep legacy lookup and synthesis on exactly the same cache key.
func seedAuditionSpec(voicePrompt, speakerRole, speakerName, sampleText string, speed float64) (string, int, string) {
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
	return script, speechRate, "aud_seed_" + hex.EncodeToString(sum[:10]) + ".mp3"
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
	take string,
) (clipPath string, durMs int, err error) {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return "", 0, err
	}
	script, speechRate, name := seedAuditionSpec(voicePrompt, speakerRole, speakerName, sampleText, speed)
	cachedMP3 := take
	if take == "" {
		cachedMP3 = filepath.Join(outDir, name)
	}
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
	tmp := cachedMP3 + "." + newShortID() + ".tmp"
	defer os.Remove(tmp)
	if err := os.WriteFile(tmp, audioBytes, 0o644); err != nil {
		return "", 0, err
	}
	if err := os.Rename(tmp, cachedMP3); err != nil {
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
	case !isFemale && (strings.Contains(combined, "十岁") || strings.Contains(combined, "九岁") || strings.Contains(combined, "八岁") || strings.Contains(combined, "十一岁") || strings.Contains(combined, "十二岁") || strings.Contains(combined, "小男孩") || strings.Contains(combined, "男孩") || strings.Contains(combined, "孩童") || strings.Contains(combined, "幼童")):
		return "十岁质朴农家男童音，尚未变声的清亮稚嫩小男孩嗓音，音调偏高干净、透着倔强与懂事"
	case !isFemale && strings.Contains(combined, "少年"):
		return "十五六岁清朗少年男声，音调明亮干净、朝气克制、带着隐忍与认真"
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

func isLighterPitchVocalProfile(voicePrompt string) bool {
	vp := strings.TrimSpace(voicePrompt)
	if vp == "" {
		return false
	}
	for _, kw := range []string{"男童", "童声", "小男孩", "男孩", "孩童", "尚未变声", "音调偏高", "少年", "少女", "女声", "女性", "清脆", "稚嫩", "清亮"} {
		if strings.Contains(vp, kw) {
			return true
		}
	}
	return false
}

func emotionPerformancePhrase(emotionTag, role, speakerVoicePrompt string) string {
	// For children, young teens, and female voices, avoid deep-pitch adjectives ("沉凝"/"低沉"/"压低声音"/"稳健")
	// that pull Seed-Audio-1.5 down toward a ~100Hz adult male narrator timbre (#352).
	lightPitch := isLighterPitchVocalProfile(speakerVoicePrompt)
	switch strings.ToLower(strings.TrimSpace(emotionTag)) {
	case "hook":
		if lightPitch {
			return "语气认真紧绷、带着一丝悬念感地"
		}
		return "语气沉凝抓人、略带悬念张力地"
	case "climax":
		if lightPitch {
			return "情绪骤然紧绷、清亮有力地"
		}
		if role == "character" {
			return "情绪骤然紧绷、掷地有声地"
		}
		return "语调收紧、字字有力地"
	case "cliffhanger":
		if lightPitch {
			return "放轻语气、带着忐忑与悬念余韵地"
		}
		return "压低声音、在句尾留出悬念余韵地"
	case "cold":
		if lightPitch {
			return "语气冷静克制、清澈平静地"
		}
		return "声音冷冽低沉、克制平静地"
	default:
		if lightPitch {
			return "自然真诚、贴合自身年龄口吻地"
		}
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
			isFastHook := si < 3 && (len(tl.Shots) <= 3 || si < len(tl.Shots)-1)
			minShotDur := 2000
			holdAfterMs := 360
			guardBeforeNextMs := 140
			if isFastHook {
				minShotDur = 1800
				holdAfterMs = 260
				guardBeforeNextMs = 110
			}
			desiredEnd := maxInt(curEnd+holdAfterMs, sh.StartMs+minShotDur)
			var boundary int
			if nxtStart > curEnd+180 {
				// Give each slide comfortable visual readability (using available pause up to minShotDur)
				// while still cutting right before the next shot's speech begins for strict audio-visual sync (#387, #393).
				boundary = maxInt(curEnd+140, minInt(nxtStart-guardBeforeNextMs, desiredEnd))
			} else {
				boundary = (curEnd + nxtStart) / 2
			}
			minEnd := sh.StartMs + minInt(minShotDur, maxInt(1100, nxtStart-sh.StartMs-80))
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
	if err := ensureFFmpeg(ctx); err != nil || strings.TrimSpace(audioPath) == "" || fps <= 0 || totalFrames <= 0 {
		return out
	}
	ff, err := resolveExternalMediaTool("ffmpeg")
	if err != nil {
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
