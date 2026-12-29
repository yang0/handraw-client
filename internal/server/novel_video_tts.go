package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/yang0/handraw-client/internal/appdir"
	"github.com/yang0/handraw-client/internal/secrets"
)

const (
	novelVideoDocKind = "novel_video"

	defaultVolcTTSURL = "https://openspeech.bytedance.com/api/v3/tts/unidirectional"
	defaultVolcASRURL = "https://openspeech.bytedance.com/api/v3/auc/bigmodel/recognize/flash"

	DefaultVolcNarratorVoice = "zh_male_dayi_uranus_bigtts"
)

type VolcVoicePreset struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Category   string `json:"category"` // narrator | male | female | character
	Gender     string `json:"gender"`   // male | female
	Desc       string `json:"desc"`
	SampleText string `json:"sampleText"`
}

var BuiltinVolcVoices = []VolcVoicePreset{
	{
		ID:         "zh_male_dayi_uranus_bigtts",
		Name:       "大壹 2.0（默认旁白）",
		Category:   "narrator",
		Gender:     "male",
		Desc:       "沉稳冷峻、极具穿透力与悬念张力的王牌说书男声",
		SampleText: "大雪封宫的第三夜……所有人都以为，他是来赐死我的。",
	},
	{
		ID:         "zh_female_vv_uranus_bigtts",
		Name:       "Vivi · 女旁白",
		Category:   "narrator",
		Gender:     "female",
		Desc:       "清冷克制、电影独白感强的叙事女声，适合女主第一人称视角",
		SampleText: "三年前我亲手折断他的青玉簪——如今，他成了权倾朝野的掌印。",
	},
	{
		ID:         "zh_male_m191_uranus_bigtts",
		Name:       "云舟 · 青年男声",
		Category:   "male",
		Gender:     "male",
		Desc:       "低沉压迫感青年男声，适合冷面男主、摄政王、高冷剑修",
		SampleText: "娘娘可知……满朝文武，联名请斩你全族？！",
	},
	{
		ID:         "zh_male_shaonianzixin_uranus_bigtts",
		Name:       "少年梓辛 · 少年音",
		Category:   "male",
		Gender:     "male",
		Desc:       "干净利落的少年青年音，适合成长型男主、少年侠客",
		SampleText: "这一局还没到终盘——谁输谁赢，现在下定论太早了！",
	},
	{
		ID:         "zh_female_xiaohe_uranus_bigtts",
		Name:       "小何 · 青年女声",
		Category:   "female",
		Gender:     "female",
		Desc:       "咬字细腻有韧劲的青年女声，适合清醒大女主、古风女角",
		SampleText: "这半截青玉断簪我留了三年……你若不信，便烧了它。",
	},
	{
		ID:         "zh_female_kefunvsheng_uranus_bigtts",
		Name:       "暖阳 · 温柔女声",
		Category:   "female",
		Gender:     "female",
		Desc:       "温润细腻、情绪感染力强，适合白月光、虐心独白或温婉配角",
		SampleText: "风雪这么大……你手上的伤，怎么还在流血？",
	},
	{
		ID:         "zh_male_liufei_uranus_bigtts",
		Name:       "刘飞 · 男声",
		Category:   "character",
		Gender:     "male",
		Desc:       "厚重威严中老年/反派低音，适合掌门、老怪、帝王或幕后反派",
		SampleText: "呵……区区蝼蚁，也敢在本座面前妄谈天命？！",
	},
	{
		ID:         "zh_female_shuangkuaisisi_uranus_bigtts",
		Name:       "爽快思思 · 女声",
		Category:   "female",
		Gender:     "female",
		Desc:       "清脆鲜活少女音，适合师妹、侍女、古灵精怪配角",
		SampleText: "不好啦！殿外朱雀长廊——有三千铁骑破门杀进来了！",
	},
}

type NovelVideoConfig struct {
	AudioEngine          string  `json:"audioEngine,omitempty"`          // auto (默认: 优先火山方舟 Seed-Audio-1.5 全景广播剧) | seed_audio_1_5 | seed_tts_2_0
	NarratorVoiceID      string  `json:"narratorVoiceId"`                // 默认 zh_male_dayi_uranus_bigtts
	NarratorVoicePrompt  string  `json:"narratorVoicePrompt,omitempty"`  // AI 设计或自定义的旁白声线描述（#348）
	NarratorAuditionLine string  `json:"narratorAuditionLine,omitempty"` // 旁白试听示例句（#348）
	NarratorSpeed        float64 `json:"narratorSpeed,omitempty"`        // 默认 1.08 (短视频叙事节奏紧凑自然)
	DialogueEnabled      bool    `json:"dialogueEnabled"`                // 多角色台词交错演播
	PresentationMode     string  `json:"presentationMode,omitempty"`     // webtoon_cinema (默认: 60fps 2.5D条漫长卷) | page_spotlight (整幅稳态演播)
	SpotlightMode        string  `json:"spotlightMode,omitempty"`        // auto | soft_sweep | off
	BGMMood              string  `json:"bgmMood,omitempty"`              // auto (默认: AI 导演按题材剧情自由配器) | palace_suspense | epic_tension | warm_melancholy | mystery_night | custom | none
	BGMPrompt            string  `json:"bgmPrompt,omitempty"`            // 可选：用户手写自然语言配乐风格描述（不限流派乐器，#351）
	CustomBGMPath        string  `json:"customBgmPath,omitempty"`        // 自选本地音乐文件
	BGMVolume            float64 `json:"bgmVolume,omitempty"`            // 0.0 ~ 1.0 (默认 0.24)
	SFXEnabled           bool    `json:"sfxEnabled"`                     // 翻页/悬念重音点睛音效
	AtmosphereMode       string  `json:"atmosphereMode,omitempty"`       // auto | snow | rain | embers | candle | dust | none
	SubtitleStyle        string  `json:"subtitleStyle,omitempty"`        // none (默认: 不烧录字幕，保留原漫文字) | cinema_safe | minimal
	ScriptModelRef       string  `json:"scriptModelRef,omitempty"`       // 台词节拍拆解文字模型
	FPS                  int     `json:"fps,omitempty"`                  // 默认 60
	Width                int     `json:"width,omitempty"`                // 默认 1080
	Height               int     `json:"height,omitempty"`               // 默认 1920
}

func NormalizeNovelVideoConfig(in NovelVideoConfig) NovelVideoConfig {
	out := in
	switch strings.ToLower(strings.TrimSpace(out.AudioEngine)) {
	case "auto", "seed_audio_1_5", "seed_tts_2_0":
		out.AudioEngine = strings.ToLower(strings.TrimSpace(out.AudioEngine))
	default:
		out.AudioEngine = "auto"
	}
	out.NarratorVoiceID = strings.TrimSpace(out.NarratorVoiceID)
	if out.NarratorVoiceID == "zh_male_dayi_saturn_bigt" {
		out.NarratorVoiceID = DefaultVolcNarratorVoice
	}
	out.NarratorVoicePrompt = strings.TrimSpace(out.NarratorVoicePrompt)
	out.NarratorAuditionLine = strings.TrimSpace(out.NarratorAuditionLine)
	if out.NarratorVoiceID == "" {
		out.NarratorVoiceID = DefaultVolcNarratorVoice
	}
	if out.NarratorSpeed <= 0.6 || out.NarratorSpeed > 1.6 {
		out.NarratorSpeed = 1.08
	}
	switch strings.ToLower(strings.TrimSpace(out.PresentationMode)) {
	case "webtoon_cinema", "page_spotlight":
		out.PresentationMode = strings.ToLower(strings.TrimSpace(out.PresentationMode))
	default:
		out.PresentationMode = "webtoon_cinema"
	}
	switch strings.ToLower(strings.TrimSpace(out.SpotlightMode)) {
	case "auto", "soft_sweep", "off":
		out.SpotlightMode = strings.ToLower(strings.TrimSpace(out.SpotlightMode))
	default:
		out.SpotlightMode = "auto"
	}
	switch strings.ToLower(strings.TrimSpace(out.BGMMood)) {
	case "auto", "palace_suspense", "epic_tension", "warm_melancholy", "mystery_night", "custom", "none":
		out.BGMMood = strings.ToLower(strings.TrimSpace(out.BGMMood))
	default:
		out.BGMMood = "auto"
	}
	out.BGMPrompt = strings.TrimSpace(out.BGMPrompt)
	if out.BGMVolume < 0 || out.BGMVolume > 1 {
		out.BGMVolume = 0.24
	}
	if out.BGMVolume == 0 && out.BGMMood != "none" {
		out.BGMVolume = 0.24
	}
	switch strings.ToLower(strings.TrimSpace(out.AtmosphereMode)) {
	case "auto", "snow", "rain", "embers", "candle", "dust", "none":
		out.AtmosphereMode = strings.ToLower(strings.TrimSpace(out.AtmosphereMode))
	default:
		out.AtmosphereMode = "auto"
	}
	switch strings.ToLower(strings.TrimSpace(out.SubtitleStyle)) {
	case "none", "cinema_safe", "minimal":
		out.SubtitleStyle = strings.ToLower(strings.TrimSpace(out.SubtitleStyle))
	default:
		out.SubtitleStyle = "none"
	}
	if out.FPS != 24 && out.FPS != 25 && out.FPS != 30 && out.FPS != 60 {
		out.FPS = 60
	}
	if out.Width <= 0 {
		out.Width = 1080
	}
	if out.Height <= 0 {
		out.Height = 1920
	}
	return out
}

type NovelCameraKeyframe struct {
	TNorm   float64 `json:"tNorm"`             // 0.0 ~ 1.0 within shot
	CX      float64 `json:"cx"`                // normalized center X on source image (0.0 ~ 1.0)
	CY      float64 `json:"cy"`                // normalized center Y on source image (0.0 ~ 1.0)
	Zoom    float64 `json:"zoom"`              // 1.0 = fit whole card, >1.0 = zoom into panel/detail
	TiltDeg float64 `json:"tiltDeg,omitempty"` // subtle Dutch angle (-2.0 ~ 2.0)
	Easing  string  `json:"easing,omitempty"`  // easeInOutCubic | whipOut | snapImpact | linear
}

type NovelAudioBeat struct {
	ID            string  `json:"id"`
	SpeakerRole   string  `json:"speakerRole"`             // narrator | character
	CharacterID   string  `json:"characterId,omitempty"`   // linked NovelBible character ID
	CharacterName string  `json:"characterName,omitempty"` // e.g. "谢危楼"
	VoiceID       string  `json:"voiceId"`                 // Volcengine speaker ID
	EmotionTag    string  `json:"emotionTag,omitempty"`    // hook | cold | tension | climax | cliffhanger
	Text          string  `json:"text"`                    // prosody-engineered spoken line
	Speed         float64 `json:"speed"`                   // 0.88 ~ 1.15
	PauseAfterSec float64 `json:"pauseAfterSec"`           // 0.25 ~ 0.75 physical breath gap
	ImpactSFX     string  `json:"impactSfx,omitempty"`     // none | boom | whoosh | heartbeat
	AudioPath     string  `json:"audioPath,omitempty"`     // cached synthesized MP3 clip
	AudioDurMs    int     `json:"audioDurMs,omitempty"`    // spoken clip duration in ms
	StartMs       int     `json:"startMs,omitempty"`       // global start ms in master audio
	EndMs         int     `json:"endMs,omitempty"`         // global end ms of spoken clip (before pause)
}

type NovelSubtitleCue struct {
	Index         int    `json:"index"`
	StartMs       int    `json:"startMs"`
	EndMs         int    `json:"endMs"`
	SpeakerRole   string `json:"speakerRole"`             // narrator | character
	CharacterName string `json:"characterName,omitempty"` // shown as seal nameplate when character speaks
	EmotionTag    string `json:"emotionTag,omitempty"`
	Text          string `json:"text"`
}

type NovelReadingBand struct {
	Y0 float64 `json:"y0"` // normalized top [0.0 ~ 1.0]
	Y1 float64 `json:"y1"` // normalized bottom [0.0 ~ 1.0]
}

type NovelVideoShot struct {
	Index             int                     `json:"index"`
	SlideIndex        int                     `json:"slideIndex"`
	Role              string                  `json:"role,omitempty"`              // cover | body | climax | cliffhanger
	VisualKind        string                  `json:"visualKind,omitempty"`        // cover | comic_panel | quote_card | world_map | cliffhanger
	Layout            string                  `json:"layout,omitempty"`            // SB-002 | SC-008 ...
	ImagePath         string                  `json:"imagePath"`                   // source slide image
	CameraPreset      string                  `json:"cameraPreset"`                // transition/stage mode: scroll_glide | page_curl | comic_slash | ink_dissolve | flash_cut
	SpotlightMode     string                  `json:"spotlightMode,omitempty"`     // auto | soft_sweep | off
	SceneFoley        string                  `json:"sceneFoley,omitempty"`        // 场景环境与动作拟音提示（供 Seed-Audio-1.5 生成真实拟音，#342）
	OnScreenDialogues []SlideOnScreenDialogue `json:"onScreenDialogues,omitempty"` // 画面对白气泡原文（声画强对齐 #367）
	OnScreenSFX       []string                `json:"onScreenSfx,omitempty"`       // 画面音效拟声词（声画强对齐 #367）
	ReadingBands      []NovelReadingBand      `json:"readingBands,omitempty"`      // full-width horizontal reading tiers [0..1] for spotlight guide
	Atmosphere        string                  `json:"atmosphere"`                  // snow | rain | embers | candle | dust | none
	ImpactFlash       bool                    `json:"impactFlash,omitempty"`       // subtle warm film flash at climax entry
	PanelCount        int                     `json:"panelCount,omitempty"`        // detected horizontal reading tiers on this slide
	CameraKeyframes   []NovelCameraKeyframe   `json:"cameraKeyframes,omitempty"`   // legacy compatibility
	Beats             []NovelAudioBeat        `json:"beats"`                       // narrator + character voice beats within this shot
	StartMs           int                     `json:"startMs"`                     // global start ms
	EndMs             int                     `json:"endMs"`                       // global end ms
	DurationMs        int                     `json:"durationMs"`                  // EndMs - StartMs
}

type NovelVideoTimeline struct {
	ScriptMedia *scriptMediaOptions `json:"scriptMedia,omitempty"`

	ID              string             `json:"id"`
	BatchID         string             `json:"batchId"`
	TopicID         string             `json:"topicId"`
	Title           string             `json:"title"`
	OpeningHookText string             `json:"openingHookText,omitempty"` // 3s top kinetic hook banner
	ScoreDirection  string             `json:"scoreDirection,omitempty"`  // AI 音频导演编排的整集配乐弧线与乐器指导 (#350)
	AudioSignature  string             `json:"audioSignature,omitempty"`  // 当前主音轨对应的声线/旁白绑定/配乐/拟音指纹，用于自动失效旧缓存 (#350)
	Config          NovelVideoConfig   `json:"config"`
	Shots           []NovelVideoShot   `json:"shots"`
	Subtitles       []NovelSubtitleCue `json:"subtitles,omitempty"`
	MasterAudioPath string             `json:"masterAudioPath,omitempty"` // mixed voice + ducked BGM + SFX preview/export audio
	VideoPath       string             `json:"videoPath,omitempty"`       // rendered 1080x1920 MP4
	SubtitlePath    string             `json:"subtitlePath,omitempty"`    // exported .srt
	TotalDurationMs int                `json:"totalDurationMs"`
	Status          string             `json:"status"` // draft | tts_ready | rendering | done | failed
	UpdatedAt       string             `json:"updatedAt,omitempty"`
}

// resolveVolcAPIKey reads the Volcengine API key from OS keyring first, then VOLC_API_KEY env var.
func resolveVolcAPIKey() (key string, source string) {
	if v, err := secrets.Get(secrets.VolcengineTTSKey); err == nil && strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v), "keyring"
	}
	if v := strings.TrimSpace(os.Getenv("VOLC_API_KEY")); v != "" {
		return v, "env"
	}
	return "", ""
}

// Old projects stored a mix of preset aliases and 1.0 speaker IDs.
// Resolve only known built-ins, leaving custom speakers untouched.
func seedTTSSpeaker(id string) string {
	switch id {
	case "zh_male_dayi_saturn_bigtts":
		return "zh_male_dayi_uranus_bigtts"
	case "zh_male_qingshuang":
		return "zh_male_shaonianzixin_uranus_bigtts"
	case "zh_female_wanwanxiaohe_moon_bigtts":
		return "zh_female_xiaohe_uranus_bigtts"
	case "zh_female_warm":
		return "zh_female_kefunvsheng_uranus_bigtts"
	case "zh_male_yuanboxiaoshu_moon_bigtts":
		return "zh_male_liufei_uranus_bigtts"
	case "zh_female_shuangkuaisisi_moon_bigtts":
		return "zh_female_shuangkuaisisi_uranus_bigtts"
	}
	return id
}

// resolveCharacterVoice assigns a consistent, non-colliding Volcengine speaker ID
// to a NovelBible character based on explicit ch.VoiceID or RoleTag/Appearance heuristics.
func resolveCharacterVoice(ch NovelCharacter, narratorVoice string, assigned map[string]string) string {
	if explicit := ch.EffectiveVoiceID(); explicit != "" {
		return explicit
	}
	if prev := assigned[ch.ID]; prev != "" {
		return prev
	}
	combined := strings.ToLower(ch.RoleTag + " " + ch.Name + " " + ch.Appearance + " " + ch.BaseFeatures)
	isFemale := strings.Contains(combined, "女") || strings.Contains(combined, "娘") ||
		strings.Contains(combined, "妃") || strings.Contains(combined, "后") ||
		strings.Contains(combined, "姐") || strings.Contains(combined, "妹") ||
		strings.Contains(combined, "妇") || strings.Contains(combined, "婢") ||
		strings.Contains(combined, "少女") || strings.Contains(combined, "裙") || strings.Contains(combined, "簪")
	isElderOrVillain := strings.Contains(combined, "反派") || strings.Contains(combined, "老") ||
		strings.Contains(combined, "师父") || strings.Contains(combined, "掌门") ||
		strings.Contains(combined, "太监") || strings.Contains(combined, "管事") || strings.Contains(combined, "帝")
	isYoungGirl := isFemale && (strings.Contains(combined, "少女") || strings.Contains(combined, "妹") ||
		strings.Contains(combined, "丫鬟") || strings.Contains(combined, "侍女") || strings.Contains(combined, "小"))

	var candidates []string
	if isFemale {
		if isYoungGirl {
			candidates = []string{"zh_female_shuangkuaisisi_uranus_bigtts", "zh_female_xiaohe_uranus_bigtts", "zh_female_kefunvsheng_uranus_bigtts", "zh_female_vv_uranus_bigtts"}
		} else {
			candidates = []string{"zh_female_xiaohe_uranus_bigtts", "zh_female_kefunvsheng_uranus_bigtts", "zh_female_shuangkuaisisi_uranus_bigtts", "zh_female_vv_uranus_bigtts"}
		}
	} else if isElderOrVillain {
		candidates = []string{"zh_male_liufei_uranus_bigtts", "zh_male_m191_uranus_bigtts", "zh_male_dayi_uranus_bigtts"}
	} else {
		candidates = []string{"zh_male_m191_uranus_bigtts", "zh_male_shaonianzixin_uranus_bigtts", "zh_male_liufei_uranus_bigtts"}
	}

	usedSet := map[string]bool{narratorVoice: true}
	for _, v := range assigned {
		usedSet[v] = true
	}
	for _, c := range candidates {
		if !usedSet[c] {
			assigned[ch.ID] = c
			return c
		}
	}
	for _, c := range candidates {
		if c != narratorVoice {
			assigned[ch.ID] = c
			return c
		}
	}
	return candidates[0]
}

var reCmdWrappedExe = regexp.MustCompile(`(?i)"([^"]+\.exe)"`)

var defaultDarwinMediaToolDirs = []string{"/opt/homebrew/bin", "/usr/local/bin"}

func unwrapWindowsCmdShim(p string) string {
	ext := strings.ToLower(filepath.Ext(p))
	if ext != ".cmd" && ext != ".bat" {
		return p
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return p
	}
	if m := reCmdWrappedExe.FindStringSubmatch(string(raw)); len(m) > 1 {
		cand := strings.TrimSpace(m[1])
		if !filepath.IsAbs(cand) {
			cand = filepath.Join(filepath.Dir(p), cand)
		}
		if st, sErr := os.Stat(cand); sErr == nil && !st.IsDir() {
			return cand
		}
	}
	return p
}

func findWinGetPackageBinary(packagesDir, binName string) string {
	entries, err := os.ReadDir(packagesDir)
	if err != nil || len(entries) == 0 {
		return ""
	}
	var prioritized, rest []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		name := e.Name()
		if strings.Contains(strings.ToLower(name), "ffmpeg") {
			prioritized = append(prioritized, filepath.Join(packagesDir, name))
		} else {
			rest = append(rest, filepath.Join(packagesDir, name))
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(prioritized)))
	sort.Sort(sort.Reverse(sort.StringSlice(rest)))

	var searchDir func(dir string, depth int) string
	searchDir = func(dir string, depth int) string {
		if depth > 4 {
			return ""
		}
		for _, cand := range []string{
			filepath.Join(dir, binName),
			filepath.Join(dir, "bin", binName),
		} {
			if st, err := os.Stat(cand); err == nil && !st.IsDir() {
				return cand
			}
		}
		if depth == 4 {
			return ""
		}
		subs, err := os.ReadDir(dir)
		if err != nil {
			return ""
		}
		subNames := make([]string, 0, len(subs))
		for _, sub := range subs {
			if sub.IsDir() {
				subNames = append(subNames, sub.Name())
			}
		}
		sort.Sort(sort.Reverse(sort.StringSlice(subNames)))
		for _, name := range subNames {
			if hit := searchDir(filepath.Join(dir, name), depth+1); hit != "" {
				return hit
			}
		}
		return ""
	}

	for _, pkgDir := range append(prioritized, rest...) {
		if hit := searchDir(pkgDir, 1); hit != "" {
			return hit
		}
	}
	return ""
}

func resolveExternalMediaToolWith(
	goos string,
	runtimeRoot string,
	localAppData string,
	darwinDirs []string,
	lookPath func(string) (string, error),
	toolName string,
) (string, error) {
	binName := toolName
	if goos == "windows" && !strings.HasSuffix(strings.ToLower(binName), ".exe") {
		binName += ".exe"
	}
	// 1. Prefer the per-user runtime directory so an installed media tool survives client updates.
	if runtimeRoot != "" && (goos == "windows" || goos == "darwin") {
		for _, dir := range []string{
			filepath.Join(runtimeRoot, "runtime", "ffmpeg"),
			filepath.Join(runtimeRoot, "runtime", "ffmpeg", "bin"),
		} {
			candidate := filepath.Join(dir, binName)
			if st, statErr := os.Stat(candidate); statErr == nil && !st.IsDir() {
				return candidate, nil
			}
		}
	}
	// 2. Standard PATH lookup.
	p, lookErr := lookPath(toolName)
	if lookErr == nil && p != "" {
		if goos == "windows" {
			return unwrapWindowsCmdShim(p), nil
		}
		return p, nil
	}
	// 3. OS-specific standard package-manager fallback paths (#985):
	// - macOS Finder-launched .app bundles inherit a minimal PATH without Homebrew.
	// - Windows processes started before winget install miss freshly created WinGet Links/Packages.
	switch goos {
	case "darwin":
		for _, dir := range darwinDirs {
			if strings.TrimSpace(dir) == "" {
				continue
			}
			candidate := filepath.Join(dir, toolName)
			if st, err := os.Stat(candidate); err == nil && !st.IsDir() {
				return candidate, nil
			}
		}
	case "windows":
		if strings.TrimSpace(localAppData) != "" {
			linksCand := filepath.Join(localAppData, "Microsoft", "WinGet", "Links", binName)
			if st, err := os.Stat(linksCand); err == nil && !st.IsDir() {
				return linksCand, nil
			}
			if pkgHit := findWinGetPackageBinary(filepath.Join(localAppData, "Microsoft", "WinGet", "Packages"), binName); pkgHit != "" {
				return pkgHit, nil
			}
		}
	}
	if lookErr == nil {
		lookErr = exec.ErrNotFound
	}
	return "", lookErr
}

// resolveExternalMediaTool locates ffmpeg/ffprobe cleanly across Windows & macOS,
// unwrapping .cmd/.bat shims (such as npm ffmpeg-static wrappers) to the real .exe
// so subprocesses run directly without cmd.exe argument-quoting hazards or console flashes.
func resolveExternalMediaTool(toolName string) (string, error) {
	localAppData := strings.TrimSpace(os.Getenv("LOCALAPPDATA"))
	if localAppData == "" && runtime.GOOS == "windows" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			localAppData = filepath.Join(home, "AppData", "Local")
		}
	}
	return resolveExternalMediaToolWith(
		runtime.GOOS,
		appdir.Root(),
		localAppData,
		defaultDarwinMediaToolDirs,
		exec.LookPath,
		toolName,
	)
}

func newHiddenCmd(ctx context.Context, bin string, args ...string) *exec.Cmd {
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		ext := strings.ToLower(filepath.Ext(bin))
		if ext == ".cmd" || ext == ".bat" {
			all := append([]string{"/c", bin}, args...)
			cmd = exec.CommandContext(ctx, "cmd.exe", all...)
		} else {
			cmd = exec.CommandContext(ctx, bin, args...)
		}
	} else {
		cmd = exec.CommandContext(ctx, bin, args...)
	}
	hideSubprocessWindow(cmd)
	return cmd
}

var reFFmpegDuration = regexp.MustCompile(`Duration:\s*(\d+):(\d+):(\d+(?:\.\d+)?)`)

// probeAudioDurationMs determines the exact millisecond duration of an audio file
// using ffmpeg stderr metadata (so even machines without ffprobe.exe succeed),
// with a WAV byte-size fallback.
func probeAudioDurationMs(ctx context.Context, audioPath string) int {
	if strings.EqualFold(filepath.Ext(audioPath), ".wav") {
		if st, err := os.Stat(audioPath); err == nil && st.Size() > 44 {
			// Check standard PCM header sample rate & byte rate
			if f, err := os.Open(audioPath); err == nil {
				var hdr [44]byte
				n, _ := io.ReadFull(f, hdr[:])
				_ = f.Close()
				if n == 44 && string(hdr[0:4]) == "RIFF" && string(hdr[8:12]) == "WAVE" {
					byteRate := binary.LittleEndian.Uint32(hdr[28:32])
					if byteRate > 0 {
						return int(((st.Size() - 44) * 1000) / int64(byteRate))
					}
				}
			}
		}
	}
	ff, err := resolveExternalMediaTool("ffmpeg")
	if err == nil {
		cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		cmd := newHiddenCmd(cctx, ff, "-hide_banner", "-i", audioPath)
		out, _ := cmd.CombinedOutput()
		if m := reFFmpegDuration.FindStringSubmatch(string(out)); len(m) == 4 {
			hh, _ := strconv.Atoi(m[1])
			mm, _ := strconv.Atoi(m[2])
			ss, _ := strconv.ParseFloat(m[3], 64)
			totalMs := int(math.Round((float64(hh*3600+mm*60) + ss) * 1000))
			if totalMs > 0 {
				return totalMs
			}
		}
	}
	// Fallback MP3 bitrate estimate (~48kbps mono 24kHz = 6000 bytes/s -> ~160kbps = 20000 bytes/s)
	if st, err := os.Stat(audioPath); err == nil && st.Size() > 0 {
		est := int((st.Size() * 1000) / 8000)
		if est >= 400 {
			return est
		}
	}
	return 1800
}

func novelVideoCacheDir() string {
	d := filepath.Join(appdir.Cache(), "novel-video-tts")
	_ = os.MkdirAll(d, 0o755)
	return d
}

func seedTTSFileName(speaker string, speed float64, text string) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("v4|seed-tts-2.0|%s|%.2f|%s", speaker, speed, text)))
	return "tts_" + hex.EncodeToString(sum[:12]) + ".mp3"
}

// synthVolcSeedTTS calls Volcengine v3 HTTP unidirectional Seed-TTS 2.0 API
// and caches synthesized MP3 clips by content hash.
func (s *Server) synthVolcSeedTTS(ctx context.Context, apiKey, voiceID, text string, speed float64, outPath string) (string, int, error) {
	cleanText := strings.TrimSpace(text)
	if cleanText == "" {
		return "", 0, fmt.Errorf("配音文本为空")
	}
	if strings.TrimSpace(apiKey) == "" {
		return "", 0, fmt.Errorf("尚未配置火山引擎语音合成 API Key（请在视频节点或设置中填入 VOLC_API_KEY）")
	}
	speaker := seedTTSSpeaker(strings.TrimSpace(voiceID))
	if speaker == "" {
		speaker = DefaultVolcNarratorVoice
	}
	if speed <= 0.6 || speed > 1.6 {
		speed = 1.0
	}

	if outPath == "" {
		outPath = filepath.Join(novelVideoCacheDir(), seedTTSFileName(speaker, speed, cleanText))
	}
	if st, err := os.Stat(outPath); err == nil && st.Size() > 256 {
		return outPath, probeAudioDurationMs(ctx, outPath), nil
	}

	ttsURL := defaultVolcTTSURL
	if s != nil && strings.TrimSpace(s.volcTTSEndpoint) != "" {
		ttsURL = strings.TrimSpace(s.volcTTSEndpoint)
	}

	audioParams := map[string]any{
		"format":      "mp3",
		"sample_rate": 24000,
	}
	if math.Abs(speed-1.0) >= 0.01 {
		audioParams["speech_rate"] = int(math.Round((speed - 1) * 100))
	}
	payload := map[string]any{
		"req_params": map[string]any{
			"text":         cleanText,
			"speaker":      speaker,
			"audio_params": audioParams,
		},
	}
	bodyBytes, _ := json.Marshal(payload)

	reqCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, ttsURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Api-Key", apiKey)
	req.Header.Set("X-Api-Request-Id", uuid.NewString())
	req.Header.Set("X-Api-Resource-Id", "seed-tts-2.0")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", 0, fmt.Errorf("请求火山引擎 TTS 失败：%w", err)
	}
	defer resp.Body.Close()
	rawResp, readErr := io.ReadAll(io.LimitReader(resp.Body, 24<<20))
	if readErr != nil {
		return "", 0, fmt.Errorf("语音接收中断，请重试：%w", readErr)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", 0, fmt.Errorf("火山引擎 TTS 返回 HTTP %d：%s", resp.StatusCode, firstNRunes(strings.TrimSpace(string(rawResp)), 160))
	}

	var audioBuf bytes.Buffer
	lastCode := 0
	lastMsg := ""
	for _, line := range strings.Split(string(rawResp), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		var chunk struct {
			Code    *int   `json:"code"`
			Message string `json:"message"`
			Data    string `json:"data"`
		}
		if json.Unmarshal([]byte(trimmed), &chunk) != nil {
			continue
		}
		if chunk.Data != "" {
			dec, dErr := base64.StdEncoding.DecodeString(chunk.Data)
			if dErr == nil {
				audioBuf.Write(dec)
			}
		}
		if chunk.Code != nil {
			lastCode = *chunk.Code
			if chunk.Message != "" {
				lastMsg = chunk.Message
			}
		}
	}
	if lastCode != 0 && lastCode != 20000000 {
		return "", 0, fmt.Errorf("火山引擎 TTS 报错 (%d)：%s", lastCode, firstStr(lastMsg, "请检查音色权限或 API Key"))
	}
	if audioBuf.Len() == 0 {
		return "", 0, fmt.Errorf("火山引擎 TTS 未返回有效音频数据")
	}

	tmpPath := outPath + "." + newShortID() + ".tmp"
	defer os.Remove(tmpPath)
	if err := os.WriteFile(tmpPath, audioBuf.Bytes(), 0o644); err != nil {
		return "", 0, err
	}
	if err := os.Rename(tmpPath, outPath); err != nil {
		return "", 0, err
	}
	durMs := probeAudioDurationMs(ctx, outPath)
	return outPath, durMs, nil
}

// splitBeatIntoSubtitleClauses breaks a single spoken beat into readable short
// subtitle phrases (<= 16 Chinese runes per cue) weighted by prosodic punctuation pauses.
func splitBeatIntoSubtitleClauses(beat NovelAudioBeat) []NovelSubtitleCue {
	text := strings.TrimSpace(beat.Text)
	if text == "" || beat.EndMs <= beat.StartMs {
		return nil
	}
	totalDur := beat.EndMs - beat.StartMs

	// Split at major punctuation while keeping terminal ? ! …… attached for emotional feel.
	var clauses []string
	var cur strings.Builder
	runes := []rune(text)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		cur.WriteRune(r)
		isBreak := false
		switch r {
		case '，', ',', '。', '；', ';', '：', ':':
			isBreak = true
		case '！', '!', '？', '?':
			if i+1 < len(runes) && (runes[i+1] == '！' || runes[i+1] == '？' || runes[i+1] == '!' || runes[i+1] == '?') {
				continue
			}
			isBreak = true
		case '…', '—':
			if i+1 < len(runes) && (runes[i+1] == '…' || runes[i+1] == '—') {
				continue
			}
			if utf8.RuneCountInString(cur.String()) >= 6 {
				isBreak = true
			}
		}
		if isBreak {
			seg := cleanSubtitleDisplayClause(cur.String())
			if seg != "" {
				clauses = append(clauses, seg)
			}
			cur.Reset()
		}
	}
	if tail := cleanSubtitleDisplayClause(cur.String()); tail != "" {
		clauses = append(clauses, tail)
	}
	if len(clauses) == 0 {
		clauses = []string{cleanSubtitleDisplayClause(text)}
	}

	// Further split any overly long clause (> 18 runes) near midpoint.
	var balanced []string
	for _, cl := range clauses {
		rs := []rune(cl)
		for len(rs) > 19 {
			cut := 14
			if len(rs) < 28 {
				cut = len(rs) / 2
			}
			balanced = append(balanced, strings.TrimSpace(string(rs[:cut])))
			rs = rs[cut:]
		}
		if len(rs) > 0 {
			balanced = append(balanced, strings.TrimSpace(string(rs)))
		}
	}

	weights := make([]float64, len(balanced))
	var sumW float64
	for i, cl := range balanced {
		w := float64(maxInt(1, utf8.RuneCountInString(cl)))
		if strings.Contains(cl, "……") || strings.Contains(cl, "——") {
			w += 1.5
		}
		weights[i] = w
		sumW += w
	}
	if sumW <= 0 {
		sumW = 1
	}

	cues := make([]NovelSubtitleCue, 0, len(balanced))
	cursor := beat.StartMs
	for i, cl := range balanced {
		end := beat.EndMs
		if i < len(balanced)-1 {
			dur := int(math.Round(float64(totalDur) * (weights[i] / sumW)))
			end = minInt(beat.EndMs-60, cursor+maxInt(220, dur))
		}
		if end <= cursor {
			end = cursor + 200
		}
		cues = append(cues, NovelSubtitleCue{
			StartMs:       cursor,
			EndMs:         end,
			SpeakerRole:   beat.SpeakerRole,
			CharacterName: beat.CharacterName,
			EmotionTag:    beat.EmotionTag,
			Text:          cl,
		})
		cursor = end
	}
	return cues
}

func cleanSubtitleDisplayClause(s string) string {
	t := strings.TrimSpace(s)
	t = strings.TrimLeft(t, "，,。；;：:、 ")
	t = strings.TrimRight(t, "，,。；;、 ")
	return strings.TrimSpace(t)
}

func formatSRTTimestamp(ms int) string {
	if ms < 0 {
		ms = 0
	}
	hh := ms / 3600000
	mm := (ms % 3600000) / 60000
	ss := (ms % 60000) / 1000
	rem := ms % 1000
	return fmt.Sprintf("%02d:%02d:%02d,%03d", hh, mm, ss, rem)
}

func formatASSTimestamp(ms int) string {
	if ms < 0 {
		ms = 0
	}
	hh := ms / 3600000
	mm := (ms % 3600000) / 60000
	ss := (ms % 60000) / 1000
	cs := (ms % 1000) / 10
	return fmt.Sprintf("%d:%02d:%02d.%02d", hh, mm, ss, cs)
}

func buildSRTContent(cues []NovelSubtitleCue) string {
	var b strings.Builder
	for i, c := range cues {
		if strings.TrimSpace(c.Text) == "" {
			continue
		}
		line := c.Text
		if c.SpeakerRole == "character" && c.CharacterName != "" {
			line = fmt.Sprintf("「%s」%s", c.CharacterName, c.Text)
		}
		fmt.Fprintf(&b, "%d\n%s --> %s\n%s\n\n", i+1, formatSRTTimestamp(c.StartMs), formatSRTTimestamp(c.EndMs), line)
	}
	return b.String()
}

func escapeASSText(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `{`, `\{`, `}`, `\}`, "\n", `\N`)
	return r.Replace(strings.TrimSpace(s))
}

// buildASSContent generates an Advanced SubStation Alpha (.ass) subtitle stylesheet
// tailored for 1080x1920 vertical motion-comics:
// - Artwork occupies y=148..1476;
// - Subtitles sit cleanly in the dedicated bottom safe zone (MarginV=215, y≈1660) so
//   speech bubbles and comic narration inside the panels are NEVER occluded!
// - Character lines display a vermilion nameplate tag 【角色名】 + crisp white text;
// - Opening 3s hook displays a kinetic header title above the frame (y≈88).
func buildASSContent(width, height int, hookTitle string, cues []NovelSubtitleCue, styleMode string) string {
	if styleMode == "none" {
		return ""
	}
	fontName := "Microsoft YaHei UI"
	if runtime.GOOS == "darwin" {
		fontName = "PingFang SC"
	}
	var b strings.Builder
	fmt.Fprintf(&b, `[Script Info]
ScriptType: v4.00+
PlayResX: %d
PlayResY: %d
WrapStyle: 0
ScaledBorderAndShadow: yes

[V4+ Styles]
Format: Name, Fontname, Fontsize, PrimaryColour, SecondaryColour, OutlineColour, BackColour, Bold, Italic, Underline, StrikeOut, ScaleX, ScaleY, Spacing, Angle, BorderStyle, Outline, Shadow, Alignment, MarginL, MarginR, MarginV, Encoding
Style: Narrator,%s,48,&H00E8F2FA,&H000000FF,&H00121418,&H96000000,1,0,0,0,100,100,1.2,0,1,3.6,1.8,2,72,72,215,1
Style: Dialogue,%s,50,&H00FFFFFF,&H000000FF,&H0014161C,&HA0000000,1,0,0,0,100,100,1.2,0,1,3.8,2.0,2,72,72,210,1
Style: HookTop,%s,44,&H00D8ECFF,&H000000FF,&H00182238,&HA0000000,1,0,0,0,100,100,2.0,0,1,3.5,1.5,8,64,64,58,1

[Events]
Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text
`, width, height, fontName, fontName, fontName)

	if ht := strings.TrimSpace(hookTitle); ht != "" && styleMode == "cinema_safe" {
		shortHook := firstNRunes(ht, 22)
		fmt.Fprintf(&b, "Dialogue: 2,0:00:00.05,0:00:03.60,HookTop,,0,0,0,,{\\fad(180,320)\\fscx94\\fscy94\\t(0,220,\\fscx100\\fscy100)}%s\n", escapeASSText(shortHook))
	}

	for _, c := range cues {
		txt := escapeASSText(c.Text)
		if txt == "" {
			continue
		}
		start := formatASSTimestamp(c.StartMs)
		end := formatASSTimestamp(c.EndMs)
		if c.SpeakerRole == "character" && strings.TrimSpace(c.CharacterName) != "" {
			// Vermilion character nameplate + subtle pop-in animation
			nameTag := fmt.Sprintf("{\\c&H00465CE0&\\b1}【%s】{\\rDialogue}", escapeASSText(c.CharacterName))
			anim := "{\\fad(80,70)\\fscx95\\fscy95\\t(0,120,\\fscx103\\fscy103)\\t(120,220,\\fscx100\\fscy100)}"
			fmt.Fprintf(&b, "Dialogue: 1,%s,%s,Dialogue,,0,0,0,,%s%s %s\n", start, end, anim, nameTag, txt)
		} else {
			anim := "{\\fad(90,80)}"
			if c.EmotionTag == "hook" || c.EmotionTag == "climax" {
				anim = "{\\fad(70,70)\\fscx94\\fscy94\\t(0,140,\\fscx105\\fscy105)\\t(140,240,\\fscx100\\fscy100)}"
			}
			fmt.Fprintf(&b, "Dialogue: 1,%s,%s,Narrator,,0,0,0,,%s%s\n", start, end, anim, txt)
		}
	}
	return b.String()
}

// writePCM16StereoWAV writes interleaved L/R float64 samples [-1, 1] as a 16-bit PCM WAV file.
func writePCM16StereoWAV(outPath string, sampleRate int, samplesL, samplesR []float64) error {
	n := len(samplesL)
	if len(samplesR) < n {
		n = len(samplesR)
	}
	dataBytes := uint32(n * 4)
	f, err := os.Create(outPath)
	if err != nil {
		return err
	}
	defer f.Close()

	var hdr [44]byte
	copy(hdr[0:4], "RIFF")
	binary.LittleEndian.PutUint32(hdr[4:8], 36+dataBytes)
	copy(hdr[8:12], "WAVE")
	copy(hdr[12:16], "fmt ")
	binary.LittleEndian.PutUint32(hdr[16:20], 16)
	binary.LittleEndian.PutUint16(hdr[20:22], 1) // PCM
	binary.LittleEndian.PutUint16(hdr[22:24], 2) // 2 channels
	binary.LittleEndian.PutUint32(hdr[24:28], uint32(sampleRate))
	binary.LittleEndian.PutUint32(hdr[28:32], uint32(sampleRate*4))
	binary.LittleEndian.PutUint16(hdr[32:34], 4)
	binary.LittleEndian.PutUint16(hdr[34:36], 16)
	copy(hdr[36:40], "data")
	binary.LittleEndian.PutUint32(hdr[40:44], dataBytes)
	if _, err := f.Write(hdr[:]); err != nil {
		return err
	}

	buf := make([]byte, 4096*4)
	pos := 0
	for i := 0; i < n; i++ {
		l := math.Max(-0.98, math.Min(0.98, samplesL[i]))
		r := math.Max(-0.98, math.Min(0.98, samplesR[i]))
		il := int16(l * 32767)
		ir := int16(r * 32767)
		binary.LittleEndian.PutUint16(buf[pos:pos+2], uint16(il))
		binary.LittleEndian.PutUint16(buf[pos+2:pos+4], uint16(ir))
		pos += 4
		if pos == len(buf) {
			if _, err := f.Write(buf); err != nil {
				return err
			}
			pos = 0
		}
	}
	if pos > 0 {
		if _, err := f.Write(buf[:pos]); err != nil {
			return err
		}
	}
	return nil
}

// synthesizeMoodBedAndSFXWav generates a custom-tailored stereo soundtrack matching the exact
// episode duration, with automatic voice-activity ducking (-11dB under speech, swelling during
// dramatic breath pauses & final cliffhanger) plus subtle cinematic SFX hits (boom / whoosh / heartbeat)!
func synthesizeMoodBedAndSFXWav(
	outPath string,
	totalDurMs int,
	cfg NovelVideoConfig,
	shots []NovelVideoShot,
) error {
	sr := 24000
	totalSamples := maxInt(sr, (totalDurMs*sr)/1000+sr/2)
	left := make([]float64, totalSamples)
	right := make([]float64, totalSamples)

	// Build speech-activity envelope for smooth sidechain-like ducking!
	duckEnv := make([]float64, totalSamples)
	for i := range duckEnv {
		duckEnv[i] = 1.0
	}
	for _, sh := range shots {
		for _, bt := range sh.Beats {
			if bt.EndMs <= bt.StartMs {
				continue
			}
			sIdx := maxInt(0, (bt.StartMs*sr)/1000)
			eIdx := minInt(totalSamples, (bt.EndMs*sr)/1000)
			for i := sIdx; i < eIdx; i++ {
				duckEnv[i] = 0.30 // -10.5dB ducking while character/narrator speaks
			}
		}
	}
	// Low-pass smooth the ducking envelope (~180ms attack/release) so volume breathes naturally.
	alpha := 1.0 / float64(sr*180/1000)
	curEnv := 0.85
	for i := range duckEnv {
		curEnv += (duckEnv[i] - curEnv) * alpha
		duckEnv[i] = curEnv
	}

	// 1. Procedural atmospheric BGM pad (unless user disabled BGM or supplied custom BGM file)
	if cfg.BGMMood != "none" && cfg.BGMMood != "custom" && cfg.BGMVolume > 0 {
		var baseFreqs []float64
		var pulseHz float64
		switch cfg.BGMMood {
		case "epic_tension":
			baseFreqs = []float64{73.42, 110.0, 146.83, 220.0, 261.63} // D2, A2, D3, A3, C4
			pulseHz = 1.6
		case "warm_melancholy":
			baseFreqs = []float64{87.31, 130.81, 174.61, 220.0, 261.63} // F2, C3, F3, A3, C4
			pulseHz = 0.45
		case "mystery_night":
			baseFreqs = []float64{65.41, 98.00, 155.56, 196.0, 246.94} // C2, G2, Eb3, G3, B3
			pulseHz = 0.75
		default: // palace_suspense (Oriental pentatonic minor suspense pad: D2, A2, D3, F3, A3, E4)
			baseFreqs = []float64{73.42, 110.0, 146.83, 174.61, 220.0, 329.63}
			pulseHz = 0.55
		}
		vol := cfg.BGMVolume * 0.28
		fadeOutSamples := minInt(totalSamples/4, sr*2)
		fadeInSamples := minInt(totalSamples/5, int(float64(sr)*0.8))

		for i := 0; i < totalSamples; i++ {
			t := float64(i) / float64(sr)
			var sigL, sigR float64
			for k, f := range baseFreqs {
				weight := 1.0 / float64(1+k)
				detune := 1.0 + 0.0018*math.Sin(2*math.Pi*0.17*t+float64(k))
				lfo := 0.72 + 0.28*math.Sin(2*math.Pi*(0.11+0.04*float64(k))*t+float64(k)*1.1)
				s := math.Sin(2*math.Pi*f*detune*t) * weight * lfo
				if k%2 == 0 {
					sigL += s * 1.08
					sigR += s * 0.88
				} else {
					sigL += s * 0.88
					sigR += s * 1.08
				}
			}
			// Subtle rhythmic low sub-pulse
			pulse := 0.84 + 0.16*math.Sin(2*math.Pi*pulseHz*t)
			masterFade := 1.0
			if i < fadeInSamples && fadeInSamples > 0 {
				masterFade = float64(i) / float64(fadeInSamples)
			} else if i > totalSamples-fadeOutSamples && fadeOutSamples > 0 {
				masterFade = float64(totalSamples-i) / float64(fadeOutSamples)
			}
			gain := vol * duckEnv[i] * pulse * masterFade
			left[i] += sigL * gain
			right[i] += sigR * gain
		}
	}

	// 2. Subtle Comic Beat SFX Punctuation (whoosh on multi-panel whip-pans, low boom on hook/climax/cliffhanger)
	if cfg.SFXEnabled {
		addBoom := func(atMs int, strength float64) {
			start := maxInt(0, (atMs*sr)/1000)
			dur := int(float64(sr) * 0.85)
			for j := 0; j < dur && start+j < totalSamples; j++ {
				tj := float64(j) / float64(sr)
				// Swept sub-bass 78Hz -> 34Hz cinematic impact boom
				freq := 34.0 + 44.0*math.Exp(-tj*6.5)
				env := math.Exp(-tj*4.2) * strength * 0.22
				v := math.Sin(2*math.Pi*freq*tj) * env
				left[start+j] += v
				right[start+j] += v
			}
		}
		addWhoosh := func(atMs int, strength float64) {
			start := maxInt(0, (atMs*sr)/1000)
			dur := int(float64(sr) * 0.26)
			var lp float64
			var rng uint32 = uint32(atMs*2654435761 + 17)
			for j := 0; j < dur && start+j < totalSamples; j++ {
				u := float64(j) / float64(dur)
				rng = rng*1664525 + 1013904223
				noise := (float64(rng&0xFFFF)/32768.0 - 1.0)
				cutoff := 0.08 + 0.28*math.Sin(math.Pi*u)
				lp += (noise - lp) * cutoff
				env := math.Sin(math.Pi*u) * strength * 0.09
				panL := env * (1.1 - 0.5*u)
				panR := env * (0.6 + 0.5*u)
				left[start+j] += lp * panL
				right[start+j] += lp * panR
			}
		}

		for sIdx, sh := range shots {
			if sIdx == 0 {
				addBoom(0, 0.95)
			} else if sh.ImpactFlash || sh.CameraPreset == "impact_hit" || sh.Role == "cliffhanger" {
				addBoom(sh.StartMs, 0.85)
			} else if sIdx > 0 {
				addWhoosh(maxInt(0, sh.StartMs-60), 0.70)
			}
			// Panel-to-panel camera whip-pan subtle whooshes inside Guided View shots
			if sh.CameraPreset == "guided_panels" && len(sh.CameraKeyframes) >= 3 && sh.DurationMs > 2400 {
				for k := 1; k < len(sh.CameraKeyframes)-1; k++ {
					kf := sh.CameraKeyframes[k]
					prev := sh.CameraKeyframes[k-1]
					if math.Hypot(kf.CX-prev.CX, kf.CY-prev.CY) > 0.14 {
						tMs := sh.StartMs + int(float64(sh.DurationMs)*prev.TNorm)
						addWhoosh(tMs, 0.52)
					}
				}
			}
		}
	}

	return writePCM16StereoWAV(outPath, sr, left, right)
}

// assembleTimelineMasterAudio concatenates all synthesized voice beats + exact breath silences,
// and mixes them with the ducked mood BGM & SFX bed into a single master audio file.
func assembleTimelineMasterAudio(ctx context.Context, workDir string, tl *NovelVideoTimeline) (string, error) {
	ff, err := resolveExternalMediaTool("ffmpeg")
	if err != nil {
		return "", fmt.Errorf("未检测到本机 ffmpeg，无法合成音轨：%w", err)
	}
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		return "", err
	}

	// Step 1: Concatenate spoken beats + quantified breath pauses on a sample-accurate timeline.
	var inputs []string
	var filterParts []string
	inIdx := 0
	globalCursorMs := 0
	var allCues []NovelSubtitleCue

	for sIdx := range tl.Shots {
		sh := &tl.Shots[sIdx]
		sh.StartMs = globalCursorMs
		for bIdx := range sh.Beats {
			bt := &sh.Beats[bIdx]
			if bt.AudioPath == "" {
				continue
			}
			durMs := bt.AudioDurMs
			if durMs <= 0 {
				durMs = probeAudioDurationMs(ctx, bt.AudioPath)
				bt.AudioDurMs = durMs
			}
			bt.StartMs = globalCursorMs
			bt.EndMs = globalCursorMs + durMs

			inputs = append(inputs, "-i", bt.AudioPath)
			filterParts = append(filterParts, fmt.Sprintf("[%d:a]aresample=24000,aformat=sample_fmts=fltp:channel_layouts=stereo[v%d];", inIdx, inIdx))
			inIdx++

			pauseMs := int(math.Round(bt.PauseAfterSec * 1000))
			if sIdx < 3 && (len(tl.Shots) <= 3 || sIdx < len(tl.Shots)-1) {
				if pauseMs < 180 {
					pauseMs = 240
				}
			} else if pauseMs < 220 {
				pauseMs = 300
			}
			if sIdx == len(tl.Shots)-1 && bIdx == len(sh.Beats)-1 {
				pauseMs = maxInt(pauseMs, 900) // dramatic tail hold on cliffhanger
			}
			silFile := filepath.Join(workDir, fmt.Sprintf("sil_%d_%d.wav", sIdx, bIdx))
			silSamples := make([]float64, maxInt(240, (pauseMs*24000)/1000))
			if err := writePCM16StereoWAV(silFile, 24000, silSamples, silSamples); err != nil {
				return "", err
			}
			inputs = append(inputs, "-i", silFile)
			filterParts = append(filterParts, fmt.Sprintf("[%d:a]aresample=24000,aformat=sample_fmts=fltp:channel_layouts=stereo[v%d];", inIdx, inIdx))
			inIdx++

			allCues = append(allCues, splitBeatIntoSubtitleClauses(*bt)...)
			globalCursorMs = bt.EndMs + pauseMs
		}
		if globalCursorMs == sh.StartMs {
			// Fallback silent hold if a shot had no spoken text
			holdMs := 2600
			silFile := filepath.Join(workDir, fmt.Sprintf("sil_shot_%d.wav", sIdx))
			silSamples := make([]float64, (holdMs*24000)/1000)
			if err := writePCM16StereoWAV(silFile, 24000, silSamples, silSamples); err != nil {
				return "", err
			}
			inputs = append(inputs, "-i", silFile)
			filterParts = append(filterParts, fmt.Sprintf("[%d:a]aresample=24000,aformat=sample_fmts=fltp:channel_layouts=stereo[v%d];", inIdx, inIdx))
			inIdx++
			globalCursorMs += holdMs
		}
		sh.EndMs = globalCursorMs
		sh.DurationMs = sh.EndMs - sh.StartMs
	}

	if inIdx == 0 {
		return "", fmt.Errorf("当前没有可合成的配音节拍")
	}

	for i := range allCues {
		allCues[i].Index = i + 1
	}
	tl.Subtitles = allCues
	tl.TotalDurationMs = globalCursorMs

	voiceOnlyWav := filepath.Join(workDir, "voice_track.wav")
	var concatIn strings.Builder
	for i := 0; i < inIdx; i++ {
		fmt.Fprintf(&concatIn, "[v%d]", i)
	}
	filterComplex := strings.Join(filterParts, "") + fmt.Sprintf("%sconcat=n=%d:v=0:a=1[voiceout]", concatIn.String(), inIdx)
	args := append([]string{"-y", "-hide_banner"}, inputs...)
	args = append(args, "-filter_complex", filterComplex, "-map", "[voiceout]", voiceOnlyWav)
	cmdVoice := newHiddenCmd(ctx, ff, args...)
	if out, err := cmdVoice.CombinedOutput(); err != nil {
		return "", fmt.Errorf("拼接人声节拍失败：%w (%s)", err, firstNRunes(string(out), 200))
	}

	// Step 2: Generate procedural BGM+SFX bed and mix (plus optional custom BGM file with ducking).
	bedWav := filepath.Join(workDir, "bed_sfx.wav")
	if err := synthesizeMoodBedAndSFXWav(bedWav, tl.TotalDurationMs, tl.Config, tl.Shots); err != nil {
		return "", err
	}

	masterMp3 := filepath.Join(workDir, "master_mix.mp3")
	if tl.Config.BGMMood == "custom" && strings.TrimSpace(tl.Config.CustomBGMPath) != "" {
		if st, err := os.Stat(tl.Config.CustomBGMPath); err == nil && !st.IsDir() {
			durSec := fmt.Sprintf("%.3f", float64(tl.TotalDurationMs)/1000.0)
			bgmVol := math.Max(0.05, math.Min(0.6, tl.Config.BGMVolume))
			mixFilter := fmt.Sprintf(
				"[0:a]volume=1.0[va];[1:a]volume=1.0[sfx];[2:a]aloop=loop=-1:size=2e+09,atrim=0:%s,volume=%.2f[bgm];[bgm][va]sidechaincompress=threshold=0.03:ratio=6:attack=60:release=380[ducked];[va][sfx][ducked]amix=inputs=3:duration=first:dropout_transition=0:normalize=0[aout]",
				durSec, bgmVol,
			)
			cmdMix := newHiddenCmd(ctx, ff,
				"-y", "-hide_banner",
				"-i", voiceOnlyWav,
				"-i", bedWav,
				"-i", tl.Config.CustomBGMPath,
				"-filter_complex", mixFilter,
				"-map", "[aout]",
				"-c:a", "libmp3lame", "-b:a", "192k",
				masterMp3,
			)
			if _, mErr := cmdMix.CombinedOutput(); mErr == nil {
				tl.MasterAudioPath = masterMp3
				return masterMp3, nil
			}
		}
	}

	cmdMix := newHiddenCmd(ctx, ff,
		"-y", "-hide_banner",
		"-i", voiceOnlyWav,
		"-i", bedWav,
		"-filter_complex", "[0:a][1:a]amix=inputs=2:duration=first:dropout_transition=0:normalize=0[aout]",
		"-map", "[aout]",
		"-c:a", "libmp3lame", "-b:a", "192k",
		masterMp3,
	)
	if out, err := cmdMix.CombinedOutput(); err != nil {
		return "", fmt.Errorf("混音合成失败：%w (%s)", err, firstNRunes(string(out), 200))
	}
	tl.MasterAudioPath = masterMp3
	return masterMp3, nil
}
