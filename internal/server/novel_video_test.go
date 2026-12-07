package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/store"
)

func makeFourPanelComicPNG(t *testing.T, outPath string) {
	t.Helper()
	w, h := 600, 800
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	// Fill cream white background + gutters
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 248, G: 245, B: 238, A: 255})
		}
	}
	// Draw 4 distinct colorful panels separated by white gutters at x=292..308, y=392..408
	fillPanel := func(x0, y0, x1, y1 int, base color.RGBA) {
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				v := uint8((x + y) % 45)
				img.SetRGBA(x, y, color.RGBA{
					R: base.R + v,
					G: base.G + v/2,
					B: base.B,
					A: 255,
				})
			}
		}
	}
	fillPanel(24, 24, 288, 388, color.RGBA{R: 48, G: 68, B: 112, A: 255})
	fillPanel(312, 24, 576, 388, color.RGBA{R: 138, G: 62, B: 52, A: 255})
	fillPanel(24, 412, 288, 776, color.RGBA{R: 54, G: 96, B: 82, A: 255})
	fillPanel(312, 412, 576, 776, color.RGBA{R: 92, G: 64, B: 118, A: 255})

	f, err := os.Create(outPath)
	if err != nil {
		t.Fatalf("create test png: %v", err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatalf("encode test png: %v", err)
	}
}

func makeShortToneWAVBytes(t *testing.T, durMs int) []byte {
	t.Helper()
	tmp := filepath.Join(t.TempDir(), "tone.wav")
	sr := 24000
	n := (durMs * sr) / 1000
	samples := make([]float64, n)
	for i := 0; i < n; i++ {
		samples[i] = 0.25 * math.Sin(2*math.Pi*260.0*float64(i)/float64(sr))
	}
	if err := writePCM16StereoWAV(tmp, sr, samples, samples); err != nil {
		t.Fatalf("write test wav: %v", err)
	}
	b, err := os.ReadFile(tmp)
	if err != nil {
		t.Fatalf("read test wav: %v", err)
	}
	return b
}

func TestComicPanelGutterDetectionAndGuidedCamera(t *testing.T) {
	pngPath := filepath.Join(t.TempDir(), "sb002_page.png")
	makeFourPanelComicPNG(t, pngPath)

	rgba, err := loadSlideRGBA(pngPath)
	if err != nil {
		t.Fatalf("loadSlideRGBA failed: %v", err)
	}
	preset0, _, _, _ := buildShotCameraChoreography(rgba, "SC-008", "cover", "cover", "封面大雪封宫", "webtoon_cinema", 0, 4, "")
	if preset0 != "ink_dissolve" {
		t.Fatalf("expected cover shot 0 to use ink_dissolve, got %q", preset0)
	}
	preset1, panelCnt, _, bands := buildShotCameraChoreography(rgba, "SB-002", "body", "comic_panel", "冷宫大雪夜对峙", "webtoon_cinema", 1, 4, preset0)
	if preset1 != "page_curl" || panelCnt < 2 || len(bands) < 2 {
		t.Fatalf("expected shot 1 page_curl with >=2 horizontal reading bands, got preset=%q panelCnt=%d bands=%+v", preset1, panelCnt, bands)
	}
	preset2, _, flash2, _ := buildShotCameraChoreography(rgba, "SB-002", "body", "comic_panel", "先太子破门惊变", "webtoon_cinema", 2, 4, preset1)
	if preset2 != "comic_slash" || !flash2 {
		t.Fatalf("expected climax shot to use comic_slash with impactFlash, got preset=%q flash=%v", preset2, flash2)
	}
	preset3, _, _, _ := buildShotCameraChoreography(rgba, "SB-002", "body", "comic_panel", "廊下对望", "webtoon_cinema", 3, 4, preset2)
	if preset3 != "scroll_glide" {
		t.Fatalf("expected standard webtoon continuation shot to use scroll_glide, got %q", preset3)
	}
}

func TestNovelMotionComicVideoEndToEndWithMockVolcTTS(t *testing.T) {
	srv, stopJobs := setupTestServer(t, "")
	defer stopJobs()

	// Mock Volcengine Seed-TTS 2.0 streaming JSON-lines endpoint returning valid audio bytes
	wavBytes := makeShortToneWAVBytes(t, 450)
	var mu sync.Mutex
	var requestedVoices []string
	mockVolc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != "volc-test-key-123" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if r.Header.Get("X-Api-Resource-Id") != "seed-tts-2.0" {
			http.Error(w, "bad resource id", http.StatusBadRequest)
			return
		}
		var body struct {
			ReqParams struct {
				Speaker string `json:"speaker"`
				Text    string `json:"text"`
			} `json:"req_params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		requestedVoices = append(requestedVoices, body.ReqParams.Speaker)
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		mid := len(wavBytes) / 2
		line1, _ := json.Marshal(map[string]any{"code": 0, "data": base64.StdEncoding.EncodeToString(wavBytes[:mid])})
		line2, _ := json.Marshal(map[string]any{"code": 0, "data": base64.StdEncoding.EncodeToString(wavBytes[mid:])})
		doneLine, _ := json.Marshal(map[string]any{"code": 20000000, "message": "OK"})
		_, _ = w.Write(bytes.Join([][]byte{line1, line2, doneLine}, []byte("\n")))
	}))
	t.Cleanup(mockVolc.Close)
	srv.volcTTSEndpoint = mockVolc.URL

	h := srv.Handler()

	// 1. Save Volcengine API key via /api/canvas/novel/video/secret and verify config endpoint
	rrSec := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/video/secret", map[string]any{
		"apiKey": "volc-test-key-123",
	})
	if rrSec.Code != 200 {
		t.Fatalf("save volc secret failed: %d %s", rrSec.Code, rrSec.Body.String())
	}
	rrCfg := doReq(t, h, srv.Token, http.MethodGet, "/api/canvas/novel/video/config", nil)
	if rrCfg.Code != 200 || !strings.Contains(rrCfg.Body.String(), `"volcConfigured":true`) {
		t.Fatalf("expected volcConfigured=true, got %d %s", rrCfg.Code, rrCfg.Body.String())
	}

	// 2. Seed a completed 2-slide Novel Promo episode (Slide 1 cover + Slide 2 SB-002 4-panel dialogue)
	runDir := filepath.Join(settings.Get().WorksDir, "2026-12-05", "run_vid_test")
	_ = os.MkdirAll(runDir, 0o755)
	slide1Path := filepath.Join(runDir, "slide1.png")
	slide2Path := filepath.Join(runDir, "slide2.png")
	makeFourPanelComicPNG(t, slide1Path)
	makeFourPanelComicPNG(t, slide2Path)

	if err := srv.DB.InsertRun(&store.Run{
		ID:     "run_vid_test",
		Mode:   "canvas",
		Title:  "烬雪断簪录·第1集",
		Status: "done",
		Dir:    runDir,
	}, []store.Image{
		{ID: "img_s1", Idx: 0, Status: "done", Path: slide1Path, Theme: "冷宫大雪封门"},
		{ID: "img_s2", Idx: 1, Status: "done", Path: slide2Path, Theme: "谢危楼沉声道：「娘娘可知，满朝文武联名请斩你全族？」"},
	}); err != nil {
		t.Fatalf("insert test run failed: %v", err)
	}

	bible := &NovelBible{
		Title:        "烬雪断簪录",
		Genre:        "古风悬疑",
		NarrativePOV: "first_person",
		Characters: []NovelCharacter{
			{ID: "char_1", Name: "沈清秋", RoleTag: "女主", VoiceID: "zh_female_wanwanxiaohe_moon_bigtts", Appearance: "素白旧袄清冷女子"},
			{ID: "char_2", Name: "谢危楼", RoleTag: "男主", VoiceID: "zh_male_m191_uranus_bigtts", Appearance: "玄黑飞鱼大氅权臣"},
		},
	}
	batchDoc := XHSBatchDoc{
		ID:             "xhsb_vid_e2e",
		Title:          "烬雪断簪录",
		WorkflowKind:   WorkflowKindNovelPromo,
		FormatStrategy: FormatStrategyHybridPromo,
		NovelBible:     bible,
		Status:         "completed",
		Items: []BatchTopicItem{
			{
				ID:          "tp_ep1",
				Index:       0,
				Topic:       "被废冷宫第三年，死对头成了摄政掌印",
				OpeningHook: "大雪封宫的第三夜，谢危楼带锦衣卫撞开了冷宫残门！",
				Cliffhanger: "殿外突然响起铜锣声——本该死在边关的人破门而入……",
				ImageCount:  2,
				Enabled:     true,
				Status:      "done",
				RunID:       "run_vid_test",
				PlanSlides: []BatchSlidePlan{
					{Index: 0, Role: "cover", VisualKind: "cover", Layout: "SC-008", Theme: "大雪封宫第三夜，谢危楼踏雪撞开冷宫残门", ImageID: "img_s1", ImageRunID: "run_vid_test"},
					{Index: 1, Role: "cliffhanger", VisualKind: "comic_panel", Layout: "SB-002", CharacterIDs: []string{"char_2"}, Theme: "谢危楼冷声开口：「娘娘可知，满朝文武请斩你全族？」", ImageID: "img_s2", ImageRunID: "run_vid_test"},
				},
			},
		},
	}
	runner := srv.xhsBatch()
	runner.mu.Lock()
	if err := runner.saveDocLocked(&batchDoc); err != nil {
		runner.mu.Unlock()
		t.Fatalf("save batch doc failed: %v", err)
	}
	runner.mu.Unlock()

	// 3. Plan multi-cast timeline & verify character voice binding + non-cropping 60fps transition choreography
	rrPlan := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/video/plan", map[string]any{
		"batchId": "xhsb_vid_e2e",
		"topicId": "tp_ep1",
		"config": map[string]any{
			"audioEngine":      "seed_tts_2_0",
			"presentationMode": "webtoon_cinema",
			"narratorVoiceId":  "zh_male_dayi_saturn_bigtts",
			"dialogueEnabled":  true,
			"bgmMood":          "palace_suspense",
			"sfxEnabled":       true,
			"atmosphereMode":   "snow",
			"subtitleStyle":    "none",
			"width":            360,
			"height":           640,
			"fps":              60,
		},
	})
	if rrPlan.Code != 200 {
		t.Fatalf("video plan failed: %d %s", rrPlan.Code, rrPlan.Body.String())
	}
	var planOut struct {
		Timeline NovelVideoTimeline `json:"timeline"`
	}
	_ = json.Unmarshal(rrPlan.Body.Bytes(), &planOut)
	if len(planOut.Timeline.Shots) != 2 {
		t.Fatalf("expected 2 shots in timeline, got %d", len(planOut.Timeline.Shots))
	}
	if planOut.Timeline.Config.SubtitleStyle != "none" || planOut.Timeline.Config.FPS != 60 {
		t.Fatalf("expected default subtitleStyle=none and fps=60, got %+v", planOut.Timeline.Config)
	}
	if planOut.Timeline.Shots[1].CameraPreset != "page_curl" {
		t.Fatalf("expected slide 2 (cover -> story opening) to use page_curl transition, got %q", planOut.Timeline.Shots[1].CameraPreset)
	}

	// 4. Render real MP4 video if ffmpeg is available on test host
	if _, ffErr := resolveExternalMediaTool("ffmpeg"); ffErr != nil {
		t.Skip("ffmpeg not installed on test machine; skipping MP4 mux assertion")
	}

	// Keep test resolution fast (360x640 @ 24fps) while exercising the full RGB24 sub-pixel pipe + ASS burn-in + 3-track audio mix!
	planOut.Timeline.Config.Width = 360
	planOut.Timeline.Config.Height = 640
	planOut.Timeline.Config.FPS = 24

	rrRender := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/video/render", map[string]any{
		"batchId":  "xhsb_vid_e2e",
		"topicId":  "tp_ep1",
		"timeline": planOut.Timeline,
	})
	if rrRender.Code != 200 {
		t.Fatalf("video render failed: %d %s", rrRender.Code, rrRender.Body.String())
	}
	var renderOut struct {
		VideoPath    string `json:"videoPath"`
		SubtitlePath string `json:"subtitlePath"`
		DurationMs   int    `json:"durationMs"`
	}
	_ = json.Unmarshal(rrRender.Body.Bytes(), &renderOut)
	if renderOut.VideoPath == "" || renderOut.DurationMs <= 500 {
		t.Fatalf("unexpected render output: %+v", renderOut)
	}
	mp4Bytes, err := os.ReadFile(renderOut.VideoPath)
	if err != nil || len(mp4Bytes) < 4096 || !bytes.Contains(mp4Bytes[:64], []byte("ftyp")) {
		t.Fatalf("expected valid non-empty H.264 MP4 with ftyp header at %s, size=%d err=%v", renderOut.VideoPath, len(mp4Bytes), err)
	}
	srtBytes, err := os.ReadFile(renderOut.SubtitlePath)
	if err != nil || !strings.Contains(string(srtBytes), "-->") {
		t.Fatalf("expected valid companion .srt file at %s, err=%v", renderOut.SubtitlePath, err)
	}

	// Verify multi-cast voices (both narrator zh_male_dayi_saturn_bigtts AND character zh_male_m191_uranus_bigtts) were invoked!
	mu.Lock()
	voicesCopy := append([]string{}, requestedVoices...)
	mu.Unlock()
	joinedVoices := strings.Join(voicesCopy, ",")
	if !strings.Contains(joinedVoices, "zh_male_dayi_saturn_bigtts") || !strings.Contains(joinedVoices, "zh_male_m191_uranus_bigtts") {
		t.Fatalf("expected both narrator and character locked voices to be synthesized, got voices=%v", voicesCopy)
	}

	// Verify BatchTopicItem.VideoPath was persisted back to the batch doc
	updatedBatch, _ := runner.loadDoc("xhsb_vid_e2e")
	if updatedBatch == nil || updatedBatch.Items[0].VideoPath != renderOut.VideoPath || updatedBatch.Items[0].VideoStatus != "done" {
		t.Fatalf("expected batch item VideoPath=%q VideoStatus=done, got %+v", renderOut.VideoPath, updatedBatch.Items[0])
	}
}

func TestSeedAudio15CharTimestampAlignmentAndEndToEndRender(t *testing.T) {
	srv, stopJobs := setupTestServer(t, "")
	defer stopJobs()

	wavBytes := makeShortToneWAVBytes(t, 3200)
	mockArk := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/contents/generations"):
			if r.Header.Get("Authorization") != "Bearer ark-test-key-999" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			baseURL := "http://" + r.Host
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":    "ark_req_1",
				"model": "doubao-seed-audio-1-5-261128",
				"content": map[string]any{
					"audios": []map[string]any{
						{"url": baseURL + "/asset/audio.wav"},
					},
					"subtitles": []map[string]any{
						{"format": "jsonl", "url": baseURL + "/asset/subs.jsonl"},
						{"format": "srt", "url": baseURL + "/asset/subs.srt"},
					},
				},
				"usage": map[string]any{"duration_ms": 3200},
			})
		case r.URL.Path == "/asset/audio.wav":
			w.Header().Set("Content-Type", "audio/wav")
			_, _ = w.Write(wavBytes)
		case r.URL.Path == "/asset/subs.jsonl":
			lines := []string{
				`{"char":"全","start":0.20,"end":0.35}`,
				`{"char":"村","start":0.35,"end":0.50}`,
				`{"char":"二","start":0.50,"end":0.65}`,
				`{"char":"愣","start":0.65,"end":0.80}`,
				`{"char":"子","start":0.80,"end":1.05}`,
				`{"char":"行","start":1.85,"end":2.40}`,
			}
			_, _ = w.Write([]byte(strings.Join(lines, "\n")))
		case r.URL.Path == "/asset/subs.srt":
			_, _ = w.Write([]byte("1\n00:00:00,200 --> 00:00:01,050\n全村二愣子\n\n2\n00:00:01,850 --> 00:00:02,400\n行\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(mockArk.Close)
	srv.volcArkAudioEndpoint = mockArk.URL + "/contents/generations"

	h := srv.Handler()
	rrSec := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/video/secret", map[string]any{
		"arkApiKey": "ark-test-key-999",
	})
	if rrSec.Code != 200 {
		t.Fatalf("save ark secret failed: %d %s", rrSec.Code, rrSec.Body.String())
	}

	runDir := filepath.Join(settings.Get().WorksDir, "2026-12-05", "run_ark_test")
	_ = os.MkdirAll(runDir, 0o755)
	s1 := filepath.Join(runDir, "p1.png")
	s2 := filepath.Join(runDir, "p2.png")
	makeFourPanelComicPNG(t, s1)
	makeFourPanelComicPNG(t, s2)
	_ = srv.DB.InsertRun(&store.Run{ID: "run_ark_test", Mode: "canvas", Status: "done", Dir: runDir}, []store.Image{
		{ID: "im1", Idx: 0, Status: "done", Path: s1},
		{ID: "im2", Idx: 1, Status: "done", Path: s2},
	})

	batchDoc := XHSBatchDoc{
		ID:           "xhsb_ark_e2e",
		Title:        "凡人测试",
		WorkflowKind: WorkflowKindNovelPromo,
		Status:       "completed",
		Items: []BatchTopicItem{
			{
				ID:     "tp_ark_1",
				Topic:  "二愣子入七玄门",
				Status: "done",
				RunID:  "run_ark_test",
				PlanSlides: []BatchSlidePlan{
					{Index: 0, Role: "cover", Layout: "SC-008", Theme: "全村二愣子", ImageID: "im1", ImageRunID: "run_ark_test"},
					{Index: 1, Role: "body", Layout: "SB-002", Theme: "韩父把旱烟杆咚地按在桌上：「行。」", ImageID: "im2", ImageRunID: "run_ark_test"},
				},
			},
		},
	}
	runner := srv.xhsBatch()
	runner.mu.Lock()
	_ = runner.saveDocLocked(&batchDoc)
	runner.mu.Unlock()

	tl := NovelVideoTimeline{
		ID:      novelVideoTimelineDocID("xhsb_ark_e2e", "tp_ark_1"),
		BatchID: "xhsb_ark_e2e",
		TopicID: "tp_ark_1",
		Title:   "二愣子入七玄门",
		Config: NovelVideoConfig{
			AudioEngine:      "seed_audio_1_5",
			PresentationMode: "webtoon_cinema",
			SubtitleStyle:    "none",
			Width:            270,
			Height:           480,
			FPS:              30,
		},
		Shots: []NovelVideoShot{
			{
				Index:        0,
				ImagePath:    s1,
				CameraPreset: "ink_dissolve",
				Beats:        []NovelAudioBeat{{ID: "b1", SpeakerRole: "narrator", Text: "全村二愣子"}},
			},
			{
				Index:        1,
				ImagePath:    s2,
				CameraPreset: "scroll_glide",
				SceneFoley:   "竹旱烟杆咚地按在桌上",
				Beats:        []NovelAudioBeat{{ID: "b2", SpeakerRole: "character", CharacterName: "韩父", Text: "行。"}},
			},
		},
	}

	rrTTS := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/video/tts", map[string]any{
		"batchId":  "xhsb_ark_e2e",
		"topicId":  "tp_ark_1",
		"timeline": tl,
	})
	if rrTTS.Code != 200 {
		t.Fatalf("seed_audio_1_5 tts failed: %d %s", rrTTS.Code, rrTTS.Body.String())
	}
	var ttsOut struct {
		Timeline NovelVideoTimeline `json:"timeline"`
	}
	_ = json.Unmarshal(rrTTS.Body.Bytes(), &ttsOut)
	// Verify shot cut landed inside the Foley gap [1050ms .. 1850ms] between Beat 1 ("子" ends 1.05s) and Beat 2 ("行" starts 1.85s)!
	cutMs := ttsOut.Timeline.Shots[0].EndMs
	if cutMs < 1100 || cutMs > 1850 {
		t.Fatalf("expected shot 0->1 boundary inside Foley gap [1100..1850ms], got %d (shots=%+v)", cutMs, ttsOut.Timeline.Shots)
	}
}

func TestSeedAudio15PromptSanitizesEllipsisAndExcludesSilentCharacters(t *testing.T) {
	bible := &NovelBible{
		NarrativePOV: "first_person",
		Characters: []NovelCharacter{
			{ID: "c1", Name: "韩立", RoleTag: "男主", Appearance: "十岁山村少年"},
			{ID: "c2", Name: "三叔", RoleTag: "配角", Appearance: "四十岁富态中年掌柜"},
			{ID: "c3", Name: "韩母", RoleTag: "配角", Appearance: "四十岁农妇母亲"},
		},
	}
	tl := &NovelVideoTimeline{
		Config: NormalizeNovelVideoConfig(NovelVideoConfig{
			NarratorVoiceID: DefaultVolcNarratorVoice,
			BGMMood:         "warm_melancholy",
		}),
		Shots: []NovelVideoShot{
			{
				Index:      0,
				SceneFoley: "山村微风与脚步声",
				Beats: []NovelAudioBeat{
					{ID: "b1", SpeakerRole: "narrator", Text: "全村都叫我二愣子……我只听清了五年——指节发白"},
					{ID: "b2", SpeakerRole: "character", CharacterID: "c2", CharacterName: "三叔", Text: "一个月后，我来接人。"},
				},
			},
		},
	}

	prompt := buildSeedAudio15SoundScriptPrompt(tl, bible)
	if strings.Contains(prompt, "……") || strings.Contains(prompt, "——") {
		t.Fatalf("expected spoken lines in Seed-Audio-1.5 prompt to strip ellipsis/long-dashes, got:\n%s", prompt)
	}
	if strings.Contains(prompt, "韩母") {
		t.Fatalf("expected silent background character 韩母 to be excluded from Seed-Audio-1.5 prompt, got:\n%s", prompt)
	}
	if !strings.Contains(prompt, "三叔") || !strings.Contains(prompt, "男性讲述者") {
		t.Fatalf("expected active speaker 三叔 and male narrator anchor in prompt, got:\n%s", prompt)
	}
}

func TestNovelVideoDesignVoicesAndSeedAudio15Audition(t *testing.T) {
	srv, stop := setupTestServer(t, "")
	defer stop()

	// Mock Volcengine Ark Seed-Audio-1.5 endpoint for audition testing
	var capturedScript string
	fakeMP3 := bytes.Repeat([]byte{0xFF, 0xFB, 0x90, 0x00}, 400)
	var arkSrv *httptest.Server
	arkSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/dl/audition.mp3" {
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = w.Write(fakeMP3)
			return
		}
		var req struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if len(req.Content) > 0 {
			capturedScript = req.Content[0].Text
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"content": map[string]any{
				"audios": []map[string]any{
					{"url": arkSrv.URL + "/dl/audition.mp3"},
				},
			},
		})
	}))
	defer arkSrv.Close()
	srv.volcArkAudioEndpoint = arkSrv.URL
	t.Setenv("ARK_API_KEY", "test-ark-audition-key")

	h := srv.Handler()

	// 1. POST /api/canvas/novel/video/design-voices returns tailored narrator & character voice profiles
	rrDes := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/video/design-voices", map[string]any{
		"target": "all",
		"bible": map[string]any{
			"title":        "凡人修仙传",
			"genre":        "古风修仙",
			"narrativePov": "first_person",
			"characters": []map[string]any{
				{"id": "c_san", "name": "三叔", "roleTag": "配角", "appearance": "四十岁富态中年掌柜"},
				{"id": "c_fu", "name": "韩父", "roleTag": "配角", "appearance": "四十多岁沧桑老农父亲"},
			},
		},
	})
	if rrDes.Code != 200 {
		t.Fatalf("design-voices failed: %d %s", rrDes.Code, rrDes.Body.String())
	}
	var desOut struct {
		Narrator struct {
			VoiceID      string `json:"voiceId"`
			VoicePrompt  string `json:"voicePrompt"`
			AuditionLine string `json:"auditionLine"`
		} `json:"narrator"`
		Characters []struct {
			ID           string `json:"id"`
			Name         string `json:"name"`
			VoiceID      string `json:"voiceId"`
			VoicePrompt  string `json:"voicePrompt"`
			AuditionLine string `json:"auditionLine"`
		} `json:"characters"`
	}
	if err := json.Unmarshal(rrDes.Body.Bytes(), &desOut); err != nil {
		t.Fatal(err)
	}
	if desOut.Narrator.VoiceID == "" || desOut.Narrator.VoicePrompt == "" || desOut.Narrator.AuditionLine == "" {
		t.Fatalf("expected non-empty narrator voice design, got %+v", desOut.Narrator)
	}
	if len(desOut.Characters) != 2 || desOut.Characters[0].VoicePrompt == "" || desOut.Characters[1].VoicePrompt == "" {
		t.Fatalf("expected 2 designed character voices, got %+v", desOut.Characters)
	}

	// 2. POST /api/canvas/novel/video/audition uses Seed-Audio-1.5 when ARK_API_KEY + voicePrompt are present
	customPrompt := "四十二岁老练商贾，微带沙哑，笑意圆滑精明"
	rrAud := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/video/audition", map[string]any{
		"voiceId":       desOut.Characters[0].VoiceID,
		"voicePrompt":   customPrompt,
		"role":          "character",
		"characterName": "三叔",
		"text":          "一个月后，我来接人。",
	})
	if rrAud.Code != 200 {
		t.Fatalf("audition failed: %d %s", rrAud.Code, rrAud.Body.String())
	}
	var audOut struct {
		AudioPath string `json:"audioPath"`
		Engine    string `json:"engine"`
	}
	_ = json.Unmarshal(rrAud.Body.Bytes(), &audOut)
	if audOut.Engine != "seed_audio_1_5" || audOut.AudioPath == "" {
		t.Fatalf("expected seed_audio_1_5 audition clip, got %+v", audOut)
	}
	if !strings.Contains(capturedScript, customPrompt) || !strings.Contains(capturedScript, "一个月后，我来接人。") {
		t.Fatalf("expected custom voicePrompt and text in Seed-Audio-1.5 audition script, got:\n%s", capturedScript)
	}

	// 3. buildSeedAudio15SoundScriptPrompt must honor custom NarratorVoicePrompt & Character.VoicePrompt
	tl := &NovelVideoTimeline{
		Config: NormalizeNovelVideoConfig(NovelVideoConfig{
			NarratorVoicePrompt: "三十岁沧桑评书男声，节奏沉稳有力",
		}),
		Shots: []NovelVideoShot{
			{
				Index: 0,
				Beats: []NovelAudioBeat{
					{ID: "b1", SpeakerRole: "narrator", Text: "那一夜风雪漫天。"},
					{ID: "b2", SpeakerRole: "character", CharacterID: "c_san", CharacterName: "三叔", Text: "一个月后，我来接人。"},
				},
			},
		},
	}
	bible := &NovelBible{
		Characters: []NovelCharacter{
			{ID: "c_san", Name: "三叔", VoicePrompt: customPrompt},
		},
	}
	fullPrompt := buildSeedAudio15SoundScriptPrompt(tl, bible)
	if !strings.Contains(fullPrompt, "三十岁沧桑评书男声，节奏沉稳有力") || !strings.Contains(fullPrompt, customPrompt) {
		t.Fatalf("expected custom narrator & character voicePrompts in Seed-Audio-1.5 script, got:\n%s", fullPrompt)
	}

	// 4. Character-bound narrator mode (e.g. 第一人称《凡人修仙传》直接用韩立声音, #349)
	bibleCharNarr := NormalizeNovelBible(&NovelBible{
		Title:               "凡人修仙传",
		NarrativePOV:        "first_person",
		NarratorMode:        "character",
		NarratorCharacterID: "c_hanli",
		Characters: []NovelCharacter{
			{ID: "c_hanli", Name: "韩立", RoleTag: "男主", VoicePrompt: "16岁质朴少年音，嗓音清亮隐忍、带着认真与克制"},
			{ID: "c_san", Name: "三叔", RoleTag: "配角", VoicePrompt: customPrompt},
		},
	})
	tlCharNarr := &NovelVideoTimeline{
		Config: NormalizeNovelVideoConfig(NovelVideoConfig{}),
		Shots: []NovelVideoShot{
			{
				Index: 0,
				Beats: []NovelAudioBeat{
					{ID: "b1", SpeakerRole: "narrator", Text: "我背着半人高的柴捆走到院门口。"},
					{ID: "b2", SpeakerRole: "character", CharacterID: "c_hanli", CharacterName: "韩立", Text: "三叔好。"},
					{ID: "b3", SpeakerRole: "character", CharacterID: "c_san", CharacterName: "三叔", Text: "这孩子听话懂事。"},
				},
			},
		},
	}
	charNarrPrompt := buildSeedAudio15SoundScriptPrompt(tlCharNarr, bibleCharNarr)
	if !strings.Contains(charNarrPrompt, "主角「韩立」") || !strings.Contains(charNarrPrompt, "共用同一声线（16岁质朴少年音") {
		t.Fatalf("expected unified character-bound narrator anchor for 韩立, got:\n%s", charNarrPrompt)
	}
	if !strings.Contains(charNarrPrompt, "角色「韩立」自然真诚") {
		t.Fatalf("expected narration beats bound to 韩立 to use unified pitch-safe speaker tag without '旁白', got:\n%s", charNarrPrompt)
	}
	if strings.Contains(charNarrPrompt, "有磁性") || strings.Contains(charNarrPrompt, "语气沉凝") || strings.Contains(charNarrPrompt, "旁白独白") || strings.Contains(charNarrPrompt, "旁白语气") || strings.Contains(charNarrPrompt, "旁白语速") {
		t.Fatalf("character-bound youth narrator prompt must not contain adult-male bias tokens, got:\n%s", charNarrPrompt)
	}
	if strings.Contains(charNarrPrompt, "；角色「韩立」") {
		t.Fatalf("bound narrator character 韩立 should not be duplicated as a second anchor, got:\n%s", charNarrPrompt)
	}
	if !strings.Contains(charNarrPrompt, "角色「三叔」") {
		t.Fatalf("expected active speaker 三叔 preserved alongside bound narrator, got:\n%s", charNarrPrompt)
	}
	if !strings.Contains(charNarrPrompt, "开场配乐入场") || !strings.Contains(charNarrPrompt, "柴捆") {
		t.Fatalf("expected audible BGM entry cue and inferred Foley from beat text, got:\n%s", charNarrPrompt)
	}
}

// TestNovelVideoTTSAndRenderHonorUpdatedBibleAndEnrichFoley verifies (#350):
// 1. Updating Node 3 Bible voices + narratorMode="character" invalidates stale AudioSignature.
// 2. POST /api/canvas/novel/video/tts honors the request's fresh Bible instead of stale batch.NovelBible.
// 3. Missing SceneFoley & ScoreDirection on an older timeline are automatically enriched before Seed-Audio-1.5 synthesis.
func TestNovelVideoTTSAndRenderHonorUpdatedBibleAndEnrichFoley(t *testing.T) {
	srv, stop := setupTestServer(t, "")
	defer stop()
	t.Setenv("ARK_API_KEY", "test-ark-key-350")
	t.Setenv("VOLC_API_KEY", "")

	// Seed a batch whose saved NovelBible has NO voices configured (stale batch snapshot)
	batchID := "xhsb_stale_350"
	topicID := "tp_ep1_350"
	staleBatch := &XHSBatchDoc{
		ID:    batchID,
		Title: "凡人修仙传",
		NovelBible: &NovelBible{
			Title:        "凡人修仙传",
			Genre:        "仙侠修仙",
			NarratorMode: "custom",
			Characters: []NovelCharacter{
				{ID: "char_1", Name: "韩立", RoleTag: "男主"},
				{ID: "char_2", Name: "三叔", RoleTag: "配角"},
			},
		},
		Items: []BatchTopicItem{
			{ID: topicID, Topic: "二愣子入七玄门", Status: "done"},
		},
	}
	runner := srv.xhsBatch()
	runner.mu.Lock()
	if err := runner.saveDocLocked(staleBatch); err != nil {
		runner.mu.Unlock()
		t.Fatalf("save stale batch: %v", err)
	}
	runner.mu.Unlock()

	// Seed an older saved timeline with EMPTY SceneFoley, EMPTY ScoreDirection, and stale MasterAudioPath
	oldTL := &NovelVideoTimeline{
		ID:              novelVideoTimelineDocID(batchID, topicID),
		BatchID:         batchID,
		TopicID:         topicID,
		Title:           "二愣子入七玄门",
		Config:          NormalizeNovelVideoConfig(NovelVideoConfig{AudioEngine: "seed_audio_1_5", BGMMood: "palace_suspense", DialogueEnabled: true, SFXEnabled: true}),
		MasterAudioPath: filepath.Join(t.TempDir(), "stale_master.mp3"),
		Shots: []NovelVideoShot{
			{
				Index:      0,
				Atmosphere: "dust",
				SceneFoley: "", // empty on legacy timeline!
				Beats: []NovelAudioBeat{
					{ID: "bt_1_1", SpeakerRole: "narrator", Text: "爹不吭声，旱烟杆在鞋底磕了磕，屋里只剩啪嗒啪嗒。"},
					{ID: "bt_1_2", SpeakerRole: "character", CharacterID: "char_1", CharacterName: "韩立", Text: "五年，错过了又得再等五年？"},
				},
			},
			{
				Index:      1,
				Atmosphere: "candle",
				SceneFoley: "", // empty on legacy timeline!
				Beats: []NovelAudioBeat{
					{ID: "bt_2_1", SpeakerRole: "narrator", Text: "三四块碎银叮当滚上桌面。"},
					{ID: "bt_2_2", SpeakerRole: "character", CharacterID: "char_2", CharacterName: "三叔", Text: "一个月后，我来接人。"},
				},
			},
		},
	}
	oldSig := computeTimelineAudioSignature(oldTL, staleBatch.NovelBible)
	oldTL.AudioSignature = oldSig
	if err := srv.saveNovelVideoTimeline(oldTL); err != nil {
		t.Fatalf("save old timeline: %v", err)
	}

	// Mock Ark Seed-Audio-1.5 server returning valid MP3 + JSONL
	fakeMP3 := bytes.Repeat([]byte{0xFF, 0xFB, 0x90, 0x00}, 900)
	var capturedPrompt string
	var arkSrv *httptest.Server
	arkSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/gen":
			var req struct {
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			if len(req.Content) > 0 {
				capturedPrompt = req.Content[0].Text
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"content":{"audios":[{"url":"` + arkSrv.URL + `/audio.mp3"}],"subtitles":[{"format":"jsonl","url":"` + arkSrv.URL + `/sub.jsonl"}]}}`))
		case "/audio.mp3":
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = w.Write(fakeMP3)
		case "/sub.jsonl":
			_, _ = w.Write([]byte("{\"char\":\"爹\",\"start\":0.2,\"end\":0.5}\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer arkSrv.Close()
	srv.volcArkAudioEndpoint = arkSrv.URL + "/gen"

	// User configures custom voices & binds narrator to 韩立 in Node 3 Bible
	freshBible := &NovelBible{
		Title:               "凡人修仙传",
		Genre:               "仙侠修仙",
		NarrativePOV:        "first_person",
		NarratorMode:        "character",
		NarratorCharacterID: "char_1",
		Characters: []NovelCharacter{
			{ID: "char_1", Name: "韩立", RoleTag: "男主", VoiceID: "zh_male_qingshuang", VoicePrompt: "十八岁清朗隐忍青年男声，沉着内敛有书卷韧劲"},
			{ID: "char_2", Name: "三叔", RoleTag: "配角", VoiceID: "zh_male_yuanboxiaoshu_moon_bigtts", VoicePrompt: "四十二岁圆滑热络中年男声，语调洪亮带几分精明笑意"},
		},
	}

	// Verify AudioSignature changes immediately when Bible voices / narrator binding change
	newSig := computeTimelineAudioSignature(oldTL, freshBible)
	if newSig == oldSig {
		t.Fatalf("expected AudioSignature to change when Bible voices & narrator binding are updated")
	}

	// Call POST /api/canvas/novel/video/tts with freshBible
	rr := doReq(t, srv.Handler(), srv.Token, http.MethodPost, "/api/canvas/novel/video/tts", map[string]any{
		"batchId": batchID,
		"topicId": topicID,
		"bible":   freshBible,
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("tts endpoint failed (%d): %s", rr.Code, rr.Body.String())
	}

	var resp struct {
		Timeline NovelVideoTimeline `json:"timeline"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode tts response: %v", err)
	}

	// Assertions:
	// 1. Prompt sent to Seed-Audio-1.5 MUST contain the fresh custom voicePrompts & unified 韩立 narrator anchor!
	if !strings.Contains(capturedPrompt, "十八岁清朗隐忍青年男声，沉着内敛有书卷韧劲") {
		t.Fatalf("expected fresh 韩立 voicePrompt in Seed-Audio-1.5 prompt, got:\n%s", capturedPrompt)
	}
	if !strings.Contains(capturedPrompt, "四十二岁圆滑热络中年男声，语调洪亮带几分精明笑意") {
		t.Fatalf("expected fresh 三叔 voicePrompt in Seed-Audio-1.5 prompt, got:\n%s", capturedPrompt)
	}
	if !strings.Contains(capturedPrompt, "角色「韩立」") || strings.Contains(capturedPrompt, "旁白独白") || strings.Contains(capturedPrompt, "有磁性") {
		t.Fatalf("expected unified bound character label for 韩立 without adult-male narrator bias, got:\n%s", capturedPrompt)
	}
	// 2. Empty SceneFoley & ScoreDirection MUST be auto-enriched with concrete Foley & audible BGM!
	if strings.TrimSpace(resp.Timeline.ScoreDirection) == "" {
		t.Fatalf("expected ScoreDirection to be auto-enriched on legacy timeline")
	}
	for i, sh := range resp.Timeline.Shots {
		if strings.TrimSpace(sh.SceneFoley) == "" {
			t.Fatalf("expected shot %d SceneFoley to be auto-enriched", i)
		}
	}
	if !strings.Contains(capturedPrompt, "旱烟杆") || !strings.Contains(capturedPrompt, "碎银") {
		t.Fatalf("expected concrete inferred Foley cues (旱烟杆 / 碎银) in prompt, got:\n%s", capturedPrompt)
	}
	if !strings.Contains(capturedPrompt, "开场配乐入场") || !strings.Contains(capturedPrompt, "结尾配乐收束") {
		t.Fatalf("expected audible BGM stage directions in prompt, got:\n%s", capturedPrompt)
	}
	// 3. Batch doc NovelBible MUST be synced with the fresh voice casting!
	updatedBatch, err := runner.loadDoc(batchID)
	if err != nil || updatedBatch.NovelBible == nil || updatedBatch.NovelBible.NarratorMode != "character" || updatedBatch.NovelBible.NarratorCharacterID != "char_1" {
		t.Fatalf("expected batch.NovelBible to be refreshed with fresh voice casting, got %+v (err=%v)", updatedBatch, err)
	}
	// 4. AudioSignature MUST be stamped on the saved timeline!
	if resp.Timeline.AudioSignature == "" || resp.Timeline.AudioSignature == oldSig {
		t.Fatalf("expected fresh AudioSignature stamped on timeline, got %q (old=%q)", resp.Timeline.AudioSignature, oldSig)
	}
}

func TestNovelVideoAutoBGMAndCustomBGMPrompt(t *testing.T) {
	// 1. Default BGMMood is "auto" (AI-recommended)
	cfg := NormalizeNovelVideoConfig(NovelVideoConfig{})
	if cfg.BGMMood != "auto" {
		t.Fatalf("expected default BGMMood='auto', got %q", cfg.BGMMood)
	}

	// 2. Genre-aware auto score directions differ across genres
	xianxia := defaultScoreDirectionForMood("auto", "古典仙侠修仙")
	scifi := defaultScoreDirectionForMood("auto", "赛博朋克科幻")
	urban := defaultScoreDirectionForMood("auto", "都市悬疑推理")
	if !strings.Contains(xianxia, "古琴") || !strings.Contains(scifi, "合成器") || !strings.Contains(urban, "钢琴") {
		t.Fatalf("expected genre-tailored auto score arcs, got xianxia=%q scifi=%q urban=%q", xianxia, scifi, urban)
	}

	// 3. Custom BGMPrompt flows into Seed-Audio-1.5 prompt and invalidates AudioSignature
	tlA := &NovelVideoTimeline{
		Config: NormalizeNovelVideoConfig(NovelVideoConfig{BGMMood: "auto"}),
		Shots:  []NovelVideoShot{{Index: 0, Beats: []NovelAudioBeat{{ID: "b1", SpeakerRole: "narrator", Text: "推开山门。"}}}},
	}
	tlB := &NovelVideoTimeline{
		Config: NormalizeNovelVideoConfig(NovelVideoConfig{BGMMood: "auto", BGMPrompt: "苍凉洞箫独奏配低沉大提琴与远山钟磬"}),
		Shots:  tlA.Shots,
	}
	if computeTimelineAudioSignature(tlA, nil) == computeTimelineAudioSignature(tlB, nil) {
		t.Fatalf("expected custom BGMPrompt to invalidate AudioSignature")
	}
	promptB := buildSeedAudio15SoundScriptPrompt(tlB, nil)
	if !strings.Contains(promptB, "苍凉洞箫独奏配低沉大提琴与远山钟磬") {
		t.Fatalf("expected custom BGMPrompt in Seed-Audio-1.5 prompt, got:\n%s", promptB)
	}

	// 4. Ten-year-old boy profile explicitly specifies pre-puberty high-pitched boy voice (#352)
	boyProf := describeCharacterVocalProfile(NovelCharacter{Name: "韩立", RoleTag: "男主", Appearance: "十岁农家皮肤黝黑小男孩"})
	if !strings.Contains(boyProf, "男童音") || !strings.Contains(boyProf, "尚未变声") {
		t.Fatalf("expected pre-puberty boy voice profile for 10-year-old male character, got %q", boyProf)
	}
}

// TestCrossChapterVoicePersistenceAndPerLookVoiceOverrides verifies (#355):
// 1. Voices configured on a Chapter 1 canvas are automatically backfilled into NovelProject.Vault
//    and preserved by buildScopedActiveChapterBible (including NarratorMode="character") in Chapter 3.
// 2. Different NovelCharacterLooks share the character's main voice by default when look.VoicePrompt=="",
//    and override with look-specific VoicePrompt/VoiceID when configured on the active look.
func TestCrossChapterVoicePersistenceAndPerLookVoiceOverrides(t *testing.T) {
	srv, stop := setupTestServer(t, "")
	defer stop()

	// Seed a Chapter 1 canvas where the user configured 韩立's voice & narrator binding
	ch1CanvasJSON, _ := json.Marshal(map[string]any{
		"nodes": []map[string]any{
			{
				"id":         "nb_bk1",
				"type":       "novel_book",
				"bookId":     "bk_fanren_355",
				"novelTitle": "凡人修仙传 人界篇",
			},
			{
				"id":                  "nb_bib1",
				"type":                "novel_bible",
				"novelTitle":          "凡人修仙传 人界篇",
				"narratorMode":        "character",
				"narratorCharacterId": "c1",
				"characters": []map[string]any{
					{
						"id":          "c1",
						"name":        "韩立",
						"roleTag":     "男主",
						"voiceId":     "zh_male_qingshuang",
						"voicePrompt": "十岁质朴农家男童音，尚未变声的清亮稚嫩小男孩嗓音",
					},
				},
			},
		},
	})
	if err := srv.DB.PutDoc(&store.Doc{
		ID:   "canvas_ch1_355",
		Kind: "canvas",
		Name: "凡人修仙传·第1章",
		Data: ch1CanvasJSON,
	}); err != nil {
		t.Fatalf("put ch1 canvas: %v", err)
	}

	// Seed a NovelProject whose Vault initially lacks voicePrompt (stale pre-voice snapshot)
	proj, err := srv.saveNovelProjectDoc(&NovelProject{
		ID:     "np_fanren_355",
		Title:  "凡人修仙传 人界篇",
		BookID: "bk_fanren_355",
		Vault: NovelBible{
			Title: "凡人修仙传 人界篇",
			Characters: []NovelCharacter{
				{
					ID:         "char_1",
					Name:       "韩立",
					RoleTag:    "男主",
					Scope:      "core",
					Appearance: "十岁农家少年",
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("save project: %v", err)
	}

	// Calling GET /api/canvas/novel/projects/{id} backfills voices from Chapter 1 canvas into Vault!
	rr := doReq(t, srv.Handler(), srv.Token, http.MethodGet, "/api/canvas/novel/projects/"+proj.ID, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("get project failed: %d %s", rr.Code, rr.Body.String())
	}
	var gotProj struct {
		Project NovelProject `json:"project"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &gotProj)
	if gotProj.Project.Vault.NarratorMode != "character" || gotProj.Project.Vault.NarratorCharacterID != "char_1" {
		t.Fatalf("expected narrator binding backfilled into Vault, got mode=%q id=%q",
			gotProj.Project.Vault.NarratorMode, gotProj.Project.Vault.NarratorCharacterID)
	}
	if len(gotProj.Project.Vault.Characters) == 0 || !strings.Contains(gotProj.Project.Vault.Characters[0].VoicePrompt, "十岁质朴农家男童音") {
		t.Fatalf("expected 韩立 voicePrompt backfilled into Vault, got %+v", gotProj.Project.Vault.Characters)
	}

	// Scoping Chapter 3 on-stage Bible from Vault MUST preserve both character voice & narrator binding!
	ch3Incoming := &NovelBible{
		Title: "凡人修仙传 人界篇",
		Characters: []NovelCharacter{
			{Name: "韩立", Appearance: "十岁农家少年"},
			{Name: "墨大夫", RoleTag: "反派", Appearance: "五十多岁阴鸷老者"},
		},
	}
	scopedCh3 := buildScopedActiveChapterBible(&gotProj.Project.Vault, ch3Incoming)
	if scopedCh3.NarratorMode != "character" || scopedCh3.NarratorCharacterID != "char_1" {
		t.Fatalf("expected Chapter 3 scoped Bible to preserve NarratorMode=character, got %+v", scopedCh3)
	}
	if len(scopedCh3.Characters) < 1 || !strings.Contains(scopedCh3.Characters[0].VoicePrompt, "十岁质朴农家男童音") {
		t.Fatalf("expected Chapter 3 韩立 to retain Chapter 1 voicePrompt, got %+v", scopedCh3.Characters)
	}

	// Part 2: Per-Look shared voice (default) vs per-look dedicated voice override (#355)
	multiLookBible := NormalizeNovelBible(&NovelBible{
		Title:               "凡人修仙传 人界篇",
		NarratorMode:        "character",
		NarratorCharacterID: "char_1",
		Characters: []NovelCharacter{
			{
				ID:           "char_1",
				Name:         "韩立",
				RoleTag:      "男主",
				VoiceID:      "zh_male_qingshuang",
				VoicePrompt:  "十岁质朴农家男童音，尚未变声清亮稚嫩",
				ActiveLookID: "look_1",
				Looks: []NovelCharacterLook{
					{ID: "look_1", Label: "十岁山村·粗布短褂", Appearance: "十岁农家男孩"}, // empty VoicePrompt -> shares main voice
					{ID: "look_2", Label: "十六岁七玄门·青衫少年", Appearance: "十六岁青衫少年", VoiceID: "zh_male_m191_uranus_bigtts", VoicePrompt: "十六岁沉稳清朗少年男声，褪去童音稚气"},
					{ID: "look_3", Label: "夜行黑斗篷", Appearance: "身穿黑斗篷"}, // empty VoicePrompt -> shares main voice
				},
			},
		},
	})
	tl := &NovelVideoTimeline{
		Config: NormalizeNovelVideoConfig(NovelVideoConfig{}),
		Shots: []NovelVideoShot{
			{Index: 0, Beats: []NovelAudioBeat{
				{ID: "b1", SpeakerRole: "narrator", Text: "我站在山崖边。"},
				{ID: "b2", SpeakerRole: "character", CharacterID: "char_1", CharacterName: "韩立", Text: "就是这儿了。"},
			}},
		},
	}

	// Look 1 (shared main voice)
	sigLook1 := computeTimelineAudioSignature(tl, multiLookBible)
	promptLook1 := buildSeedAudio15SoundScriptPrompt(tl, multiLookBible)
	if !strings.Contains(promptLook1, "十岁质朴农家男童音") {
		t.Fatalf("expected look_1 (blank look voice) to inherit main character voice, got:\n%s", promptLook1)
	}

	// Switch to Look 2 (dedicated 16yo voice override)
	multiLookBible.Characters[0].ActiveLookID = "look_2"
	sigLook2 := computeTimelineAudioSignature(tl, multiLookBible)
	promptLook2 := buildSeedAudio15SoundScriptPrompt(tl, multiLookBible)
	if sigLook1 == sigLook2 {
		t.Fatalf("expected switching to a look with dedicated voice override to invalidate AudioSignature")
	}
	if !strings.Contains(promptLook2, "十六岁沉稳清朗少年男声，褪去童音稚气") || strings.Contains(promptLook2, "十岁质朴农家男童音") {
		t.Fatalf("expected look_2 dedicated voice to override main voice in prompt, got:\n%s", promptLook2)
	}

	// Switch to Look 3 (another outfit with blank look voice -> shares main voice again!)
	multiLookBible.Characters[0].ActiveLookID = "look_3"
	promptLook3 := buildSeedAudio15SoundScriptPrompt(tl, multiLookBible)
	if !strings.Contains(promptLook3, "十岁质朴农家男童音") {
		t.Fatalf("expected look_3 (blank look voice) to fall back to shared main voice, got:\n%s", promptLook3)
	}
}

func TestChapterScopedBibleExcludesOffStageVaultAssets(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer db.Close()
	srv := &Server{DB: db}

	proj, err := srv.saveNovelProjectDoc(&NovelProject{
		Title:  "凡人修仙传",
		BookID: "nb_fanren_scope",
		Vault: NovelBible{
			Title:               "凡人修仙传",
			NarrativePOV:        "first_person",
			NarratorMode:        "character",
			NarratorCharacterID: "char_1",
			Characters: []NovelCharacter{
				{ID: "char_1", Name: "韩立", Aliases: []string{"二愣子"}, RoleTag: "男主（第一人称“我”）", Scope: "core", VoicePrompt: "十岁农家男童音"},
				{ID: "char_2", Name: "韩父", RoleTag: "主角之父", Scope: "arc", VoicePrompt: "憨厚中年农夫音"},
				{ID: "char_3", Name: "墨居仁", Aliases: []string{"墨大夫"}, RoleTag: "师父", Scope: "arc", VoicePrompt: "低沉冷峻中年男声"},
			},
			Props: []NovelProp{
				{ID: "prop_1", Name: "干粮袋", Scope: "arc", Description: "粗布干粮袋"},
				{ID: "prop_2", Name: "七玄门测试木牌", Scope: "arc", Description: "刻字玄木令牌"},
			},
			Scenes: []NovelScene{
				{ID: "scene_1", Name: "青牛镇茅草农舍", Scope: "arc", Description: "村口土坯草屋"},
				{ID: "scene_2", Name: "七玄门试炼山道", Scope: "arc", Description: "陡峭青石山路"},
			},
		},
	})
	if err != nil {
		t.Fatalf("save project: %v", err)
	}

	// 1. Verify project lookup by BookID and Title works even when ProjectID is empty (#357)
	byBook := srv.findNovelProjectByBookOrTitle("nb_fanren_scope", "")
	if byBook == nil || byBook.ID != proj.ID {
		t.Fatalf("expected lookup by bookId to find %s, got %#v", proj.ID, byBook)
	}
	byTitle := srv.findNovelProjectByBookOrTitle("", "《凡人修仙传》")
	if byTitle == nil || byTitle.ID != proj.ID {
		t.Fatalf("expected lookup by title to find %s, got %#v", proj.ID, byTitle)
	}

	// 2. Simulate Chapter 3 analysis where LLM accidentally echoes off-stage Vault assets (韩父, 干粮袋, 青牛镇茅草农舍)
	// alongside actual Chapter 3 assets (韩立 via "我", 墨居仁 via alias "墨大夫", brand-new 张铁, and 神手谷石屋).
	preVault := proj.Vault
	ch3Analyzed := &NovelBible{
		Title:        "凡人修仙传",
		NarrativePOV: "first_person",
		Characters: []NovelCharacter{
			{ID: "char_1", Name: "韩立", RoleTag: "男主"},
			{ID: "char_2", Name: "韩父", RoleTag: "主角之父"},
			{ID: "char_3", Name: "墨居仁", RoleTag: "师父"},
			{ID: "char_4", Name: "张铁", RoleTag: "同门少年", Scope: "arc"},
		},
		Props: []NovelProp{
			{ID: "prop_1", Name: "干粮袋"},
			{ID: "prop_2", Name: "七玄门测试木牌"},
		},
		Scenes: []NovelScene{
			{ID: "scene_1", Name: "青牛镇茅草农舍"},
			{ID: "scene_2", Name: "七玄门试炼山道"},
			{ID: "scene_3", Name: "神手谷石屋", Scope: "arc"},
		},
	}
	ch3Text := "第三章 七玄门收徒。我握着七玄门测试木牌沿着七玄门试炼山道往上爬，身旁的张铁累得气喘吁吁。山顶神手谷里，墨大夫冷眼打量着我们二人。"

	scoped := buildScopedActiveChapterBible(&proj.Vault, ch3Analyzed)
	filtered := filterScopedBibleByChapterCorpus(&preVault, scoped, ch3Text)

	charNames := map[string]bool{}
	for _, c := range filtered.Characters {
		charNames[c.Name] = true
	}
	if !charNames["韩立"] || !charNames["墨居仁"] || !charNames["张铁"] {
		t.Fatalf("expected 韩立, 墨居仁 (alias 墨大夫), 张铁 (new) in Chapter 3 on-stage cast, got %v", charNames)
	}
	if charNames["韩父"] {
		t.Fatalf("expected off-stage Vault character 韩父 to be excluded from Chapter 3 on-stage cast, got %v", charNames)
	}

	propNames := map[string]bool{}
	for _, p := range filtered.Props {
		propNames[p.Name] = true
	}
	if !propNames["七玄门测试木牌"] || propNames["干粮袋"] {
		t.Fatalf("expected only 七玄门测试木牌 in Chapter 3 props (excluding 干粮袋), got %v", propNames)
	}

	sceneNames := map[string]bool{}
	for _, sc := range filtered.Scenes {
		sceneNames[sc.Name] = true
	}
	if !sceneNames["七玄门试炼山道"] || !sceneNames["神手谷石屋"] || sceneNames["青牛镇茅草农舍"] {
		t.Fatalf("expected 七玄门试炼山道 + 神手谷石屋 in Chapter 3 scenes (excluding 青牛镇茅草农舍), got %v", sceneNames)
	}

	// 3. Verify ID-collision regression (#358): brand-new Chapter 3 char_2 ("张铁"), prop_1 ("墨大夫药瓶"),
	// and scene_1 ("神手谷竹林石屋") numbered from 1 by LLM MUST NOT collide with Chapter 1's char_2/prop_1/scene_1!
	ch3CollisionAnalyzed := &NovelBible{
		Title:        "凡人修仙传",
		NarrativePOV: "first_person",
		Characters: []NovelCharacter{
			{ID: "char_1", Name: "韩立", RoleTag: "男主"},
			{ID: "char_2", Name: "张铁", RoleTag: "同门少年", Scope: "arc"},
		},
		Props: []NovelProp{
			{ID: "prop_1", Name: "墨大夫药瓶", Scope: "arc", Description: "青瓷小药瓶"},
		},
		Scenes: []NovelScene{
			{ID: "scene_1", Name: "神手谷竹林石屋", Scope: "arc", Description: "翠竹环绕的青石药庐"},
			{ID: "scene_2", Name: "七玄门试炼山道", Scope: "arc"},
		},
	}
	scopedNoCollide := buildScopedActiveChapterBible(&proj.Vault, ch3CollisionAnalyzed)
	filteredNoCollide := filterScopedBibleByChapterCorpus(&preVault, scopedNoCollide, ch3Text)

	gotCharNames := map[string]bool{}
	for _, c := range filteredNoCollide.Characters {
		gotCharNames[c.Name] = true
	}
	if !gotCharNames["张铁"] || gotCharNames["韩父"] {
		t.Fatalf("expected new char_2 张铁 NOT to collide with Vault char_2 韩父, got %v", gotCharNames)
	}
	gotPropNames := map[string]bool{}
	for _, p := range filteredNoCollide.Props {
		gotPropNames[p.Name] = true
	}
	if !gotPropNames["墨大夫药瓶"] || gotPropNames["干粮袋"] {
		t.Fatalf("expected new prop_1 墨大夫药瓶 NOT to collide with Vault prop_1 干粮袋, got %v", gotPropNames)
	}
	gotSceneNames := map[string]bool{}
	for _, sc := range filteredNoCollide.Scenes {
		gotSceneNames[sc.Name] = true
	}
	if !gotSceneNames["神手谷竹林石屋"] || !gotSceneNames["七玄门试炼山道"] || gotSceneNames["青牛镇茅草农舍"] {
		t.Fatalf("expected new scene_1 神手谷竹林石屋 and returning 七玄门试炼山道 without colliding with 青牛镇茅草农舍, got %v", gotSceneNames)
	}
}

func TestMotionComicRendererJitterFreeStagePoseAndSubpixelBlit(t *testing.T) {
	// 1. Verify Mitchell-Netravali kernel satisfies exact partition of unity across fractional phases (#359)
	for _, frac := range []float64{0.0, 0.13, 0.25, 0.5, 0.77, 0.99} {
		sum := mitchellNetravaliWeight(frac+1.0) +
			mitchellNetravaliWeight(frac) +
			mitchellNetravaliWeight(1.0-frac) +
			mitchellNetravaliWeight(2.0-frac)
		if math.Abs(sum-1.0) > 1e-6 {
			t.Fatalf("expected Mitchell-Netravali weights at frac=%.2f to sum to 1.0, got %.8f", frac, sum)
		}
	}

	// 2. Verify horizontal framing stays pixel-locked 1:1 and vertical glide is strictly monotonic with zero oscillation
	pngPath := filepath.Join(t.TempDir(), "comic_page.png")
	makeFourPanelComicPNG(t, pngPath)
	rgba, err := loadSlideRGBA(pngPath)
	if err != nil {
		t.Fatalf("loadSlideRGBA: %v", err)
	}
	outW, outH := 540, 960
	cardW, cardH, cardX0 := computeCardDimensions(rgba.Bounds().Dx(), rgba.Bounds().Dy(), outW, outH, "webtoon_cinema", false)
	ps := preparedVideoShot{
		shot:          NovelVideoShot{Index: 1, Role: "body", StartMs: 0, EndMs: 4000, DurationMs: 4000},
		transition:    "scroll_glide",
		spotlightMode: "auto",
		bands:         []NovelReadingBand{{Y0: 0, Y1: 0.5}, {Y0: 0.5, Y1: 1.0}},
		cardW:         cardW,
		cardH:         cardH,
		cardX0:        cardX0,
		cardRGB:       resampleCardRGB24(rgba, cardW, cardH),
		backdrop:      buildMoodBackdropRGB(rgba, outW, outH),
	}

	prevY := math.Inf(1)
	for step := 0; step <= 60; step++ {
		u := float64(step) / 60.0
		x0, topY, w, h := computeShotStagePose(ps, outW, outH, "webtoon_cinema", false, u, 0)
		if w != float64(cardW) || h != float64(cardH) || x0 != math.Floor(x0) {
			t.Fatalf("expected 1:1 pixel-locked horizontal framing at u=%.2f, got x0=%.3f w=%.3f (cardW=%d) h=%.3f (cardH=%d)", u, x0, w, cardW, h, cardH)
		}
		if topY > prevY+1e-9 {
			t.Fatalf("expected strictly monotonic smooth vertical glide (no bounce/jitter), got topY=%.4f > prevY=%.4f at step %d", topY, prevY, step)
		}
		prevY = topY
	}

	// 3. Verify high audioImpact spikes on a normal non-ImpactFlash narration shot produce identical jitter-free frames
	dstQuiet := make([]byte, outW*outH*3)
	dstLoud := make([]byte, outW*outH*3)
	scA := make([]byte, outW*outH*3)
	scB := make([]byte, outW*outH*3)
	renderSingleFrameRGB24(dstQuiet, scA, scB, outW, outH, []preparedVideoShot{ps}, 24, "webtoon_cinema", false, 1250.0, 0.0, 4000)
	renderSingleFrameRGB24(dstLoud, scA, scB, outW, outH, []preparedVideoShot{ps}, 24, "webtoon_cinema", false, 1250.0, 0.95, 4000)
	if !bytes.Equal(dstQuiet, dstLoud) {
		t.Fatalf("expected normal narration shot frame to be 100%% immune to speech audioImpact camera shake (#359)")
	}
}

func TestNovelSeriesOverviewAndAutopilotVoicePreservation(t *testing.T) {
	srv, stopJobs := setupTestServer(t, "")
	defer stopJobs()

	// 1. Verify ensureNovelBibleVoicesConfigured binds first-person protagonist narrator,
	// preserves existing Chapter 1 voicePrompt, and fills unvoiced Chapter 3 new characters (#362).
	bible := &NovelBible{
		Title:        "凡人修仙传",
		Genre:        "古风仙侠",
		NarrativePOV: "first_person",
		Characters: []NovelCharacter{
			{ID: "char_1", Name: "韩立", RoleTag: "男主（第一人称“我”）", VoicePrompt: "十岁质朴农家男童音，尚未变声"},
			{ID: "char_2", Name: "墨居仁", RoleTag: "师父", Appearance: "五十岁阴鸷清癯老者"},
		},
	}
	if !ensureNovelBibleVoicesConfigured(bible) {
		t.Fatalf("expected ensureNovelBibleVoicesConfigured to configure narrator binding and unvoiced 墨居仁")
	}
	if bible.NarratorMode != "character" || bible.NarratorCharacterID != "char_1" {
		t.Fatalf("expected first_person protagonist 韩立 bound as narrator, got mode=%q id=%q", bible.NarratorMode, bible.NarratorCharacterID)
	}
	if got := bible.Characters[0].EffectiveVoicePrompt(); got != "十岁质朴农家男童音，尚未变声" {
		t.Fatalf("expected existing 韩立 voicePrompt preserved verbatim, got %q", got)
	}
	if bible.Characters[1].EffectiveVoicePrompt() == "" || bible.Characters[1].EffectiveVoiceID() == "" {
		t.Fatalf("expected unvoiced 墨居仁 to receive automatic voiceId & voicePrompt, got %+v", bible.Characters[1])
	}

	// 2. Verify SegmentQueue autopilot gating stops cleanly when queue empties (#362).
	runner := srv.xhsBatch()
	docWithQueue := &XHSBatchDoc{
		WorkflowKind: WorkflowKindNovelPromo,
		NovelAutopilot: &NovelAutopilotConfig{
			Enabled:         true,
			BookID:          "nb_demo",
			UseSegmentQueue: true,
			SegmentQueue:    []int{0, 1, 2},
		},
	}
	if !runner.canAutoSliceMoreNovel(docWithQueue) {
		t.Fatalf("expected canAutoSliceMoreNovel=true while SegmentQueue has chapters")
	}
	docWithQueue.NovelAutopilot.SegmentQueue = nil
	if runner.canAutoSliceMoreNovel(docWithQueue) {
		t.Fatalf("expected canAutoSliceMoreNovel=false once SegmentQueue is empty")
	}

	// 3. Verify GET /api/canvas/novel/series-overview aggregates chapters, episodes, and rendered MP4s (#361).
	mp4File := filepath.Join(t.TempDir(), "E01_test.mp4")
	if err := os.WriteFile(mp4File, []byte("fake-mp4-bytes"), 0o644); err != nil {
		t.Fatalf("write fake mp4: %v", err)
	}
	proj, err := srv.saveNovelProjectDoc(&NovelProject{
		Title: "凡人修仙传",
		Chapters: []NovelProjectChapter{
			{ID: "ch_1", Seq: 1, Title: "第一章 山边小村", Status: "done", EpisodeCount: 1},
			{ID: "ch_2", Seq: 2, Title: "第二章 青牛镇", Status: "analyzed", EpisodeCount: 1},
		},
	})
	if err != nil {
		t.Fatalf("save project: %v", err)
	}
	batchDoc := XHSBatchDoc{
		ID:           "xb_series_test",
		Title:        "《凡人修仙传》多章漫剧",
		WorkflowKind: WorkflowKindNovelPromo,
		NovelBible:   &NovelBible{ProjectID: proj.ID, Title: "凡人修仙传"},
		Status:       "completed",
		Items: []BatchTopicItem{
			{ID: "tp_1", Index: 0, SourceLabel: "第一章 山边小村", Topic: "十岁农家娃进山应考", Enabled: true, Status: "done", VideoPath: mp4File, VideoStatus: "done", VideoDurationSec: 42.5},
			{ID: "tp_2", Index: 1, SourceLabel: "第二章 青牛镇", Topic: "三叔引路酒楼见世面", Enabled: true, Status: "done"},
		},
	}
	rawBatch, _ := json.Marshal(batchDoc)
	if err := srv.DB.PutDoc(&store.Doc{ID: batchDoc.ID, Kind: xhsBatchDocKind, Name: batchDoc.Title, Data: rawBatch}); err != nil {
		t.Fatalf("put batch doc: %v", err)
	}

	rec := doReq(t, srv.Handler(), srv.Token, http.MethodGet, "/api/canvas/novel/series-overview?projectId="+proj.ID, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("series-overview HTTP %d: %s", rec.Code, rec.Body.String())
	}
	var ov struct {
		Title    string                  `json:"title"`
		Episodes []seriesOverviewEpisode `json:"episodes"`
		Stats    struct {
			AdaptedChapterCount int `json:"adaptedChapterCount"`
			TotalEpisodes       int `json:"totalEpisodes"`
			RenderedVideoCount  int `json:"renderedVideoCount"`
		} `json:"stats"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &ov); err != nil {
		t.Fatalf("unmarshal series-overview: %v", err)
	}
	if ov.Stats.AdaptedChapterCount != 2 || ov.Stats.TotalEpisodes != 2 || ov.Stats.RenderedVideoCount != 1 {
		t.Fatalf("unexpected series-overview stats: %+v", ov.Stats)
	}
	if len(ov.Episodes) != 2 || ov.Episodes[0].VideoPath != mp4File {
		t.Fatalf("unexpected series-overview episodes: %+v", ov.Episodes)
	}

	// 4. Verify multi-chapter snapshots on the SAME canvasId never overwrite each other (#363).
	seg0 := 0
	seg1 := 1
	rrSync0 := doReq(t, srv.Handler(), srv.Token, http.MethodPost, "/api/canvas/novel/projects/"+proj.ID+"/sync-chapter", map[string]any{
		"chapter": NovelProjectChapter{
			Seq:          1,
			SegmentIndex: &seg0,
			Title:        "第一章 山边小村",
			CanvasID:     "cv_shared_1",
			BatchID:      "xb_ch1",
			StoryCore:    "韩立离家进山参选",
			Episodes:     []BatchTopicItem{{ID: "ep_c1", Topic: "七玄门收徒"}},
		},
		"chapterBible": &NovelBible{
			Title:      "凡人修仙传",
			Characters: []NovelCharacter{{ID: "char_1", Name: "韩立", RoleTag: "男主", VoicePrompt: "十岁农家男童音"}},
			Scenes:     []NovelScene{{ID: "scene_1", Name: "青牛镇茅草农舍", Description: "村口农舍"}},
		},
	})
	if rrSync0.Code != http.StatusOK {
		t.Fatalf("sync chapter 1 failed: %d %s", rrSync0.Code, rrSync0.Body.String())
	}
	rrSync1 := doReq(t, srv.Handler(), srv.Token, http.MethodPost, "/api/canvas/novel/projects/"+proj.ID+"/sync-chapter", map[string]any{
		"chapter": NovelProjectChapter{
			Seq:          2,
			SegmentIndex: &seg1,
			Title:        "第二章 墨大夫",
			CanvasID:     "cv_shared_1", // same canvas!
			BatchID:      "xb_ch2",
			StoryCore:    "神手谷拜师学无名口诀",
			Episodes:     []BatchTopicItem{{ID: "ep_c2", Topic: "神手谷暗藏玄机"}},
		},
		"chapterBible": &NovelBible{
			Title:      "凡人修仙传",
			Characters: []NovelCharacter{{ID: "char_1", Name: "韩立", RoleTag: "男主"}, {ID: "char_2", Name: "墨居仁", RoleTag: "师父"}},
			Scenes:     []NovelScene{{ID: "scene_2", Name: "神手谷竹林石屋", Description: "竹林药庐"}},
		},
	})
	if rrSync1.Code != http.StatusOK {
		t.Fatalf("sync chapter 2 failed: %d %s", rrSync1.Code, rrSync1.Body.String())
	}

	reloadedProj, err := srv.loadNovelProject(proj.ID)
	if err != nil || len(reloadedProj.Chapters) < 2 {
		t.Fatalf("expected >=2 distinct chapters preserved on shared canvas, got err=%v chapters=%+v", err, reloadedProj.Chapters)
	}
	var gotCh1, gotCh2 *NovelProjectChapter
	for i := range reloadedProj.Chapters {
		c := &reloadedProj.Chapters[i]
		if c.SegmentIndex != nil && *c.SegmentIndex == 0 {
			gotCh1 = c
		} else if c.SegmentIndex != nil && *c.SegmentIndex == 1 {
			gotCh2 = c
		}
	}
	if gotCh1 == nil || gotCh2 == nil {
		t.Fatalf("expected both seg 0 and seg 1 snapshots saved distinctly, got %+v", reloadedProj.Chapters)
	}
	if gotCh1.BatchID != "xb_ch1" || len(gotCh1.Episodes) != 1 || gotCh1.Episodes[0].Topic != "七玄门收徒" {
		t.Fatalf("expected Chapter 1 snapshot intact (not overwritten by Chapter 2 on same canvasId), got %+v", gotCh1)
	}
	if gotCh2.BatchID != "xb_ch2" || len(gotCh2.Episodes) != 1 || gotCh2.Episodes[0].Topic != "神手谷暗藏玄机" {
		t.Fatalf("expected Chapter 2 snapshot stored cleanly, got %+v", gotCh2)
	}
	if gotCh2.ChapterBible == nil || len(gotCh2.ChapterBible.Scenes) != 1 || gotCh2.ChapterBible.Scenes[0].Name != "神手谷竹林石屋" {
		t.Fatalf("expected Chapter 2 scoped ChapterBible preserved without Chapter 1 scene leak, got %+v", gotCh2.ChapterBible)
	}
}

// TestNovelSeriesRenameAndDeleteDuplicateChapters verifies (#366):
// 1. Renaming a chapter and episode updates book segment metadata on disk, NovelProject ledger,
//    XHSBatchDoc sourceLabels/topics, and canvas sliceLabel.
// 2. Deleting a duplicate Chapter 2 episode + duplicate canvas removes both from series-overview
//    without affecting the kept Chapter 2 canvas/batch.
func TestNovelSeriesRenameAndDeleteDuplicateChapters(t *testing.T) {
	srv, stop := setupTestServer(t, "")
	defer stop()

	bookText := "第一章 山村少年\n" + strings.Repeat("韩立在村口望着远山，心中记挂家里弟妹。", 45) +
		"\n\n第二章 青牛镇\n" + strings.Repeat("马车驶入青牛镇春香酒楼，三叔带着韩立等候管事。", 45)
	rrImp := doReq(t, srv.Handler(), srv.Token, http.MethodPost, "/api/canvas/novel/books/import", map[string]any{
		"title":       "凡人修仙传·测试卷",
		"text":        bookText,
		"windowRunes": 5000,
	})
	if rrImp.Code != http.StatusOK {
		t.Fatalf("import book failed: %d %s", rrImp.Code, rrImp.Body.String())
	}
	var impResp struct {
		Book NovelBookMeta `json:"book"`
	}
	_ = json.Unmarshal(rrImp.Body.Bytes(), &impResp)
	bookID := impResp.Book.ID
	if bookID == "" || impResp.Book.SegmentCount < 2 {
		t.Fatalf("expected >=2 book segments, got %+v", impResp.Book)
	}

	seg1 := 1
	proj, err := srv.saveNovelProjectDoc(&NovelProject{
		ID:     "np_366_test",
		Title:  "凡人修仙传·测试卷",
		BookID: bookID,
		Chapters: []NovelProjectChapter{
			{ID: "ch_2", Seq: 2, SegmentIndex: &seg1, Title: "第二章 青牛镇", CanvasID: "canvas_ch2_keep", BatchID: "xb_ch2_keep", Status: "done"},
		},
	})
	if err != nil {
		t.Fatalf("save project: %v", err)
	}

	putCanvas := func(id, name, batchID string) {
		raw, _ := json.Marshal(map[string]any{
			"nodes": []map[string]any{
				{"id": "bk1", "type": "novel_book", "bookId": bookID, "projectId": proj.ID, "sliceSegmentStart": 1, "sliceLabel": "第二章 青牛镇（1200 字）"},
				{"id": "dir1", "type": "novel_director", "batchId": batchID},
			},
		})
		if err := srv.DB.PutDoc(&store.Doc{ID: id, Kind: "canvas", Name: name, Data: raw}); err != nil {
			t.Fatalf("put canvas %s: %v", id, err)
		}
	}
	putCanvas("canvas_ch2_keep", "凡人修仙传·第二章正式版", "xb_ch2_keep")
	putCanvas("canvas_ch2_dup", "凡人修仙传·第二章重复草稿", "xb_ch2_dup")

	runner := srv.xhsBatch()
	runner.mu.Lock()
	_ = runner.saveDocLocked(&XHSBatchDoc{
		ID:           "xb_ch2_keep",
		WorkflowKind: "novel_promo",
		CanvasID:     "canvas_ch2_keep",
		Status:       "completed",
		NovelBible:   &NovelBible{Title: "凡人修仙传·测试卷"},
		NovelAutopilot: &NovelAutopilotConfig{
			BookID:         bookID,
			ProjectID:      proj.ID,
			LastSliceLabel: "第二章 青牛镇",
		},
		Items: []BatchTopicItem{
			{ID: "ep_keep", Topic: "春香酒楼初见王护法", SourceLabel: "第二章 青牛镇", Enabled: true, Status: "done"},
		},
	})
	_ = runner.saveDocLocked(&XHSBatchDoc{
		ID:           "xb_ch2_dup",
		WorkflowKind: "novel_promo",
		CanvasID:     "canvas_ch2_dup",
		Status:       "completed",
		NovelBible:   &NovelBible{Title: "凡人修仙传·测试卷"},
		NovelAutopilot: &NovelAutopilotConfig{
			BookID:         bookID,
			ProjectID:      proj.ID,
			LastSliceLabel: "第二章 青牛镇",
		},
		Items: []BatchTopicItem{
			{ID: "ep_dup", Topic: "第二章重复废稿", SourceLabel: "第二章 青牛镇", Enabled: true, Status: "done"},
		},
	})
	runner.mu.Unlock()

	// 1. Verify overview lists both episodes and both canvases initially
	rrOv1 := doReq(t, srv.Handler(), srv.Token, http.MethodGet, "/api/canvas/novel/series-overview?bookId="+bookID+"&projectId="+proj.ID, nil)
	if rrOv1.Code != http.StatusOK {
		t.Fatalf("overview 1 failed: %d %s", rrOv1.Code, rrOv1.Body.String())
	}
	var ov1 struct {
		Episodes []seriesOverviewEpisode `json:"episodes"`
		Canvases []map[string]any        `json:"canvases"`
	}
	_ = json.Unmarshal(rrOv1.Body.Bytes(), &ov1)
	if len(ov1.Episodes) != 2 || len(ov1.Canvases) != 2 {
		t.Fatalf("expected 2 episodes and 2 canvases before cleanup, got eps=%d canvases=%d", len(ov1.Episodes), len(ov1.Canvases))
	}

	// 2. Rename Chapter 2 + kept episode title
	rrRen := doReq(t, srv.Handler(), srv.Token, http.MethodPost, "/api/canvas/novel/series-rename", map[string]any{
		"bookId":          bookID,
		"projectId":       proj.ID,
		"segmentIndex":    1,
		"oldChapterLabel": "第二章 青牛镇",
		"chapterTitle":    "第2章 七玄门测试",
		"batchId":         "xb_ch2_keep",
		"topicId":         "ep_keep",
		"episodeTitle":    "攀爬炼骨崖",
	})
	if rrRen.Code != http.StatusOK {
		t.Fatalf("series-rename failed: %d %s", rrRen.Code, rrRen.Body.String())
	}
	metaAfter, err := loadNovelBookMeta(bookID)
	if err != nil || metaAfter.Segments[1].Title != "第2章 七玄门测试" {
		t.Fatalf("expected disk book segment renamed to '第2章 七玄门测试', got err=%v seg=%+v", err, metaAfter)
	}

	// 3. Delete duplicate Chapter 2 episode AND its duplicate canvas
	rrDel := doReq(t, srv.Handler(), srv.Token, http.MethodPost, "/api/canvas/novel/series-delete", map[string]any{
		"scope":        "episode",
		"bookId":       bookID,
		"projectId":    proj.ID,
		"batchId":      "xb_ch2_dup",
		"topicId":      "ep_dup",
		"canvasId":     "canvas_ch2_dup",
		"deleteCanvas": true,
	})
	if rrDel.Code != http.StatusOK {
		t.Fatalf("series-delete failed: %d %s", rrDel.Code, rrDel.Body.String())
	}

	rrOv2 := doReq(t, srv.Handler(), srv.Token, http.MethodGet, "/api/canvas/novel/series-overview?bookId="+bookID+"&projectId="+proj.ID, nil)
	if rrOv2.Code != http.StatusOK {
		t.Fatalf("overview 2 failed: %d %s", rrOv2.Code, rrOv2.Body.String())
	}
	var ov2 struct {
		Episodes []seriesOverviewEpisode `json:"episodes"`
		Canvases []map[string]any        `json:"canvases"`
	}
	_ = json.Unmarshal(rrOv2.Body.Bytes(), &ov2)
	if len(ov2.Episodes) != 1 || len(ov2.Canvases) != 1 {
		t.Fatalf("expected 1 kept episode and 1 kept canvas after deleting duplicate, got eps=%+v canvases=%+v", ov2.Episodes, ov2.Canvases)
	}
	if ov2.Episodes[0].Topic != "攀爬炼骨崖" || ov2.Episodes[0].ChapterLabel != "第2章 七玄门测试" {
		t.Fatalf("expected kept episode to reflect renamed chapter & topic, got %+v", ov2.Episodes[0])
	}
}

// TestNovelComicOnScreenDialogueAndSFXAudioSync verifies (#367):
// Every dialogue bubble and comic SFX onomatopoeia appearing on screen (both explicit structured
// fields and inline cues in slide.Theme) MUST be present in the planned video timeline's character
// voice beats and audible SceneFoley / Seed-Audio-1.5 sound script.
func TestNovelComicOnScreenDialogueAndSFXAudioSync(t *testing.T) {
	bible := NormalizeNovelBible(&NovelBible{
		Title: "凡人修仙传",
		Genre: "古典仙侠",
		Characters: []NovelCharacter{
			{ID: "char_1", Name: "韩立", RoleTag: "男主", VoiceID: "zh_male_qingshuang", VoicePrompt: "十岁质朴农家男童音"},
			{ID: "char_2", Name: "墨大夫", RoleTag: "师父", VoiceID: "zh_male_shenyeboke", VoicePrompt: "五十多岁低沉沙哑老者嗓音"},
		},
	})
	charByID := map[string]NovelCharacter{}
	charByName := map[string]NovelCharacter{}
	charVoiceMap := map[string]string{}
	for _, ch := range bible.Characters {
		charByID[ch.ID] = ch
		charByName[ch.Name] = ch
		charVoiceMap[ch.ID] = ch.VoiceID
	}

	sl := BatchSlidePlan{
		Index:        1,
		Role:         "body",
		VisualKind:   "comic_panel",
		Layout:       "SB-006",
		CharacterIDs: []string{"char_1", "char_2"},
		Theme:        "神手谷石屋内，墨大夫骤然挥袖打翻药炉，轰！火光冲天，韩立拔出短刃挡在身前，铛！火花四溅，韩立怒喝：「你根本不是在教我长生诀！」",
		OnScreenDialogues: []SlideOnScreenDialogue{
			{CharacterID: "char_2", CharacterName: "墨大夫", Line: "现在才看穿，太晚了！"},
		},
		OnScreenSFX: []string{"咔嚓！（石门暗锁闭合脆响）"},
	}

	onDlgs, onSFX := extractSlideOnScreenAudioCues(sl, charByID, charByName)
	if len(onDlgs) < 2 {
		t.Fatalf("expected both explicit (墨大夫) and inline (韩立) on-screen dialogues extracted, got %+v", onDlgs)
	}
	if len(onSFX) < 3 {
		t.Fatalf("expected explicit (咔嚓) + inline (轰！, 铛！) on-screen SFX extracted, got %+v", onSFX)
	}

	// Simulate an LLM output that forgot both character dialogues and omitted the visual SFX!
	cfg := NormalizeNovelVideoConfig(NovelVideoConfig{DialogueEnabled: true, SFXEnabled: true})
	initialBeats := []NovelAudioBeat{
		{ID: "bt_2_1", SpeakerRole: "narrator", VoiceID: cfg.NarratorVoiceID, Text: "石屋内骤生异变。"},
	}
	syncedBeats, syncedFoley := enforceOnScreenAudioSync(1, initialBeats, "室内微风", onDlgs, onSFX, cfg, charVoiceMap, charByID, charByName)

	var foundMo, foundHan bool
	for _, bt := range syncedBeats {
		if bt.SpeakerRole == "character" && bt.CharacterName == "墨大夫" && strings.Contains(bt.Text, "现在才看穿") {
			foundMo = true
		}
		if bt.SpeakerRole == "character" && bt.CharacterName == "韩立" && strings.Contains(bt.Text, "你根本不是在教我长生诀") {
			foundHan = true
		}
	}
	if !foundMo || !foundHan {
		t.Fatalf("expected BOTH on-screen character dialogues enforced as character beats, foundMo=%v foundHan=%v beats=%+v", foundMo, foundHan, syncedBeats)
	}
	if !strings.Contains(syncedFoley, "咔嚓") || !strings.Contains(syncedFoley, "轰") || !strings.Contains(syncedFoley, "铛") {
		t.Fatalf("expected ALL on-screen SFX (咔嚓/轰/铛) enforced into SceneFoley, got %q", syncedFoley)
	}

	// Verify Seed-Audio-1.5 sound script prompt renders the synced SFX & both character voices!
	tl := &NovelVideoTimeline{
		Config: cfg,
		Shots: []NovelVideoShot{
			{
				Index:             0,
				Layout:            "SB-006",
				VisualKind:        "comic_panel",
				SceneFoley:        syncedFoley,
				OnScreenDialogues: onDlgs,
				OnScreenSFX:       onSFX,
				Beats:             syncedBeats,
			},
		},
	}
	script := buildSeedAudio15SoundScriptPrompt(tl, bible)
	if !strings.Contains(script, "画面同步音效与动作拟音") || !strings.Contains(script, "金属兵刃碰撞") || !strings.Contains(script, "剧烈轰鸣") {
		t.Fatalf("expected Seed-Audio-1.5 prompt to contain visual-synced Foley directions, got:\n%s", script)
	}
	if !strings.Contains(script, "角色「墨大夫」") || !strings.Contains(script, "角色「韩立」") {
		t.Fatalf("expected Seed-Audio-1.5 prompt to voice both on-screen characters, got:\n%s", script)
	}
}

// TestEnsureBibleMissingAssetsLockedParallelCoversAllUnlockedAssets verifies (#368):
// 1. Already-locked characters (e.g. 韩立 from Chapter 1) are preserved and skipped.
// 2. Missing arc/supporting characters, props, and scenes are ALL generated in parallel
//    (instead of being skipped by isAutoRefEligibleCoreCharacter) with live progress updates.
func TestEnsureBibleMissingAssetsLockedParallelCoversAllUnlockedAssets(t *testing.T) {
	srv, stop := setupTestServer(t, "http://127.0.0.1:1")
	defer stop()
	_, _, _ = setupMockOpenAIForBatch(t)
	srv.xhsBatch().pollInterval = 25 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	srv.Jobs.Start(ctx, 3)

	bible := NormalizeNovelBible(&NovelBible{
		Title: "凡人修仙传",
		Style: "FA-002",
		Characters: []NovelCharacter{
			{
				ID:         "char_1",
				Name:       "韩立",
				RoleTag:    "男主",
				Scope:      "core",
				Appearance: "十岁农家少年",
				RefSpecs:   []generateItemRef{{Path: "/already/locked/hanli.png", Role: "角色长相", Label: "韩立"}},
			},
			{
				ID:         "char_2",
				Name:       "三叔",
				RoleTag:    "亲戚配角",
				Scope:      "arc", // previously skipped by isAutoRefEligibleCoreCharacter!
				Appearance: "四十岁精明酒楼掌柜",
			},
			{
				ID:         "char_3",
				Name:       "墨大夫",
				RoleTag:    "师父",
				Scope:      "arc",
				Appearance: "五十多岁清瘦黑袍老者",
			},
			{
				ID:         "char_4",
				Name:       "舞岩",
				RoleTag:    "同批弟子",
				Scope:      "ephemeral", // listed in chapter Bible -> MUST NOT be skipped when skipEphemeral=false!
				Appearance: "十二岁锦衣华服傲气少年",
			},
		},
		Props: []NovelProp{
			{ID: "prop_1", Name: "绿液小瓶", Description: "掌心大小的墨绿色暗纹神秘小瓶"},
		},
		Scenes: []NovelScene{
			{ID: "scene_1", Name: "青牛镇酒楼", Description: "青砖木楼酒肆大堂"},
		},
	})

	var progressDone []int
	var progressTotal int
	genCnt, err := srv.ensureBibleMissingAssetsLockedParallel(
		ctx,
		bible,
		"mockxhs:img-1",
		"1k",
		3,
		false,
		func(done, total int, _ string, _ *NovelBible) {
			progressDone = append(progressDone, done)
			progressTotal = total
		},
	)
	if err != nil {
		t.Fatalf("ensureBibleMissingAssetsLockedParallel failed: %v", err)
	}
	if genCnt != 5 || progressTotal != 5 {
		t.Fatalf("expected 5 newly locked assets (3 unlocked chars incl. ephemeral + 1 prop + 1 scene), got genCnt=%d total=%d", genCnt, progressTotal)
	}
	if bible.Characters[0].RefSpecs[0].Path != "/already/locked/hanli.png" {
		t.Fatalf("expected already-locked 韩立 refSpec untouched, got %+v", bible.Characters[0].RefSpecs)
	}
	if len(bible.Characters[1].RefSpecs) == 0 || len(bible.Characters[2].RefSpecs) == 0 || len(bible.Characters[3].RefSpecs) == 0 {
		t.Fatalf("expected all 3 unlocked characters locked (including ephemeral listed in chapter Bible), got ch1=%+v ch2=%+v ch3=%+v",
			bible.Characters[1].RefSpecs, bible.Characters[2].RefSpecs, bible.Characters[3].RefSpecs)
	}
	if len(bible.Props[0].RefSpecs) == 0 || len(bible.Scenes[0].RefSpecs) == 0 {
		t.Fatalf("expected prop & scene locked, got prop=%+v scene=%+v", bible.Props[0].RefSpecs, bible.Scenes[0].RefSpecs)
	}
	if len(progressDone) < 6 || progressDone[0] != 0 || progressDone[len(progressDone)-1] != 5 {
		t.Fatalf("expected progress callbacks from 0 to 5, got %v", progressDone)
	}
}

// TestNovelBookSegmentsBatchReadAndUpdatePreservesOffsets verifies (#370):
// 1. batch-read returns exact chapter text and flags short-chapter & web-scrape ad warnings.
// 2. batch-update persists edited chapter titles & texts back to disk while keeping untouched
//    subsequent chapters' byte/rune offsets 100% intact for sliceNovelBySegments.
func TestNovelBookSegmentsBatchReadAndUpdatePreservesOffsets(t *testing.T) {
	srv, stop := setupTestServer(t, "")
	defer stop()

	bookText := "第一章 山边小村\n" + strings.Repeat("韩立背着柴捆走进院子，灶台升起青烟。", 25) + "\n求月票求收藏请访问www.biquge-demo.com\n\n" +
		"第二章 卷首说明\n" + strings.Repeat("本章为作者请假条与简短剧情过渡说明。", 11) + "\n\n" +
		"第三章 七玄门测试\n" + strings.Repeat("墨大夫在神手谷石屋里静静看着韩立练功。", 25) + "\n"

	rrImp := doReq(t, srv.Handler(), srv.Token, http.MethodPost, "/api/canvas/novel/books/import", map[string]any{
		"title":       "校对测试小说",
		"text":        bookText,
		"windowRunes": 5000,
	})
	if rrImp.Code != http.StatusOK {
		t.Fatalf("import book failed: %d %s", rrImp.Code, rrImp.Body.String())
	}
	var impResp struct {
		Book NovelBookMeta `json:"book"`
	}
	_ = json.Unmarshal(rrImp.Body.Bytes(), &impResp)
	bookID := impResp.Book.ID
	if bookID == "" || impResp.Book.SegmentCount != 3 {
		t.Fatalf("expected 3 segments, got %+v", impResp.Book)
	}

	// 1. Batch-read all 3 segments and check anomaly detection
	rrRead := doReq(t, srv.Handler(), srv.Token, http.MethodPost, "/api/canvas/novel/books/"+bookID+"/segments/batch-read", map[string]any{
		"segmentIndices": []int{0, 1, 2},
	})
	if rrRead.Code != http.StatusOK {
		t.Fatalf("batch-read failed: %d %s", rrRead.Code, rrRead.Body.String())
	}
	var readResp struct {
		Segments []struct {
			Index     int      `json:"index"`
			Title     string   `json:"title"`
			Text      string   `json:"text"`
			RuneCount int      `json:"runeCount"`
			Warnings  []string `json:"warnings"`
		} `json:"segments"`
	}
	_ = json.Unmarshal(rrRead.Body.Bytes(), &readResp)
	if len(readResp.Segments) != 3 {
		t.Fatalf("expected 3 segments in batch-read, got %d", len(readResp.Segments))
	}
	if !strings.Contains(strings.Join(readResp.Segments[0].Warnings, " "), "广告") {
		t.Fatalf("expected ad-noise warning on chapter 1, got %v", readResp.Segments[0].Warnings)
	}
	if !strings.Contains(strings.Join(readResp.Segments[1].Warnings, " "), "字数偏少") {
		t.Fatalf("expected short-chapter warning on chapter 2, got %v", readResp.Segments[1].Warnings)
	}

	// 2. Batch-update Chapter 1 (clean ad noise + change length + rename title) while leaving Chapter 3 untouched
	cleanedCh1 := "第一章 山边小村（精修）\n韩立背着柴捆走进院子，发现三叔正坐在堂屋里抽旱烟。"
	rrUpd := doReq(t, srv.Handler(), srv.Token, http.MethodPost, "/api/canvas/novel/books/"+bookID+"/segments/batch-update", map[string]any{
		"updates": []map[string]any{
			{"index": 0, "title": "第一章 山边小村（精修）", "text": cleanedCh1},
		},
	})
	if rrUpd.Code != http.StatusOK {
		t.Fatalf("batch-update failed: %d %s", rrUpd.Code, rrUpd.Body.String())
	}

	// 3. Verify Chapter 1 reflects new title & text AND untouched Chapter 3 slices cleanly with exact recalculated offsets!
	metaAfter, err := loadNovelBookMeta(bookID)
	if err != nil {
		t.Fatalf("load meta after update: %v", err)
	}
	contentAfter, err := loadNovelBookContent(bookID)
	if err != nil {
		t.Fatalf("load content after update: %v", err)
	}
	sl0 := sliceNovelBySegments(metaAfter, contentAfter, 0, 0)
	sl2 := sliceNovelBySegments(metaAfter, contentAfter, 2, 2)
	if !strings.Contains(asString(sl0["text"]), "三叔正坐在堂屋里抽旱烟") || strings.Contains(asString(sl0["text"]), "biquge") {
		t.Fatalf("expected updated chapter 1 text without ad noise, got %q", asString(sl0["text"]))
	}
	if !strings.HasPrefix(asString(sl0["label"]), "第一章 山边小村（精修）") {
		t.Fatalf("expected updated chapter 1 title in slice label, got %q", asString(sl0["label"]))
	}
	if !strings.Contains(asString(sl2["text"]), "墨大夫在神手谷石屋里静静看着韩立练功") || strings.Contains(asString(sl2["text"]), "卷首目录") {
		t.Fatalf("expected untouched chapter 3 offsets recalculated accurately, got %q", asString(sl2["text"]))
	}
}

func TestNovelProjectBackfillsStyleFromHistoricalCanvasAndBatch(t *testing.T) {
	srv, stop := setupTestServer(t, "")
	defer stop()

	// 1. Seed a historical canvas where the user picked style FA-036 on novel_director (even if NovelProject.Style was blank)
	canvasGraph := map[string]any{
		"nodes": []map[string]any{
			{"id": "nbk_1", "type": "novel_book", "bookId": "book_style_1", "novelTitle": "青衫剑影"},
			{"id": "nbib_1", "type": "novel_bible", "novelTitle": "青衫剑影", "characters": []map[string]any{{"id": "c1", "name": "陆青"}}},
			{"id": "ndir_1", "type": "novel_director", "style1": "FA-036", "styleUserPicked": true, "batchId": "batch_old_1"},
		},
	}
	rawCanvas, _ := json.Marshal(canvasGraph)
	if err := srv.DB.PutDoc(&store.Doc{ID: "cv_hist_1", Kind: "canvas", Name: "青衫剑影·第1章", Data: rawCanvas}); err != nil {
		t.Fatalf("save historical canvas: %v", err)
	}

	// 2. Seed a NovelProject for the same book with empty Style & Vault.Style
	proj := &NovelProject{
		ID:     "nproj_style_1",
		Title:  "青衫剑影",
		BookID: "book_style_1",
		Vault: NovelBible{
			Title:      "青衫剑影",
			Characters: []NovelCharacter{{ID: "c1", Name: "陆青"}},
		},
	}
	if _, err := srv.saveNovelProjectDoc(proj); err != nil {
		t.Fatalf("save novel project: %v", err)
	}

	// 3. GET /api/canvas/novel/projects/{id} should backfill Style & Vault.Style from historical canvas and persist it
	rr := doReq(t, srv.Handler(), srv.Token, http.MethodGet, "/api/canvas/novel/projects/nproj_style_1", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("get project failed: %d %s", rr.Code, rr.Body.String())
	}
	var resp struct {
		Project NovelProject `json:"project"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode project: %v", err)
	}
	if resp.Project.Style != "FA-036" || resp.Project.Vault.Style != "FA-036" {
		t.Fatalf("expected style FA-036 backfilled onto project & vault, got proj.Style=%q vault.Style=%q", resp.Project.Style, resp.Project.Vault.Style)
	}

	// 4. Seed a newer blank draft canvas with an unpicked random style on novel_director; history resolver must NOT let it override FA-036!
	draftGraph := map[string]any{
		"nodes": []map[string]any{
			{"id": "nbk_2", "type": "novel_book", "bookId": "book_style_1", "novelTitle": "青衫剑影"},
			{"id": "ndir_2", "type": "novel_director", "style1": "FB-099", "styleUserPicked": false},
		},
	}
	rawDraft, _ := json.Marshal(draftGraph)
	if err := srv.DB.PutDoc(&store.Doc{ID: "cv_draft_2", Kind: "canvas", Name: "新画布草稿", Data: rawDraft}); err != nil {
		t.Fatalf("save draft canvas: %v", err)
	}
	hist := srv.newNovelBookHistoryResolver().resolve("book_style_1", "青衫剑影")
	if hist == nil || hist.Style != "FA-036" {
		t.Fatalf("expected book history style to remain FA-036 despite newer blank draft canvas, got %+v", hist)
	}
}

func TestCrossChapterBibleBatchPlanAndApplyWithReadOnlyAnchor(t *testing.T) {
	srv, stop := setupTestServer(t, "")
	defer stop()

	var capturedUserPrompt string
	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if len(req.Messages) > 0 {
			capturedUserPrompt = req.Messages[len(req.Messages)-1].Content
		}
		planJSON := `{
			"summary": "第4~5章承接第3章入山剧情，建议为韩立新增七玄门青衣杂役造型",
			"characters": [
				{
					"id": "char_1",
					"name": "韩立",
					"aliases": ["二愣子"],
					"roleTag": "男主",
					"scope": "core",
					"baseFeatures": "皮肤微黑、浓眉黑眸",
					"appearance": "十岁少年，洗旧粗布短褂",
					"proposedLooks": [
						{
							"id": "new_look_1",
							"label": "七玄门青衣杂役",
							"periodTag": "第4章入山后~第5章",
							"appearance": "十岁少年，合身青灰粗布杂役短衫、腰系黑布带",
							"triggerChapterIndex": 3,
							"triggerQuote": "领了一套青衣杂役服换上",
							"reason": "入山后长期穿着制服"
						}
					]
				}
			],
			"props": [
				{"id": "new_prop_1", "name": "掌天瓶", "scope": "core", "description": "墨绿色带细密叶纹的小巧古瓶"}
			],
			"scenes": [
				{"id": "new_scene_1", "name": "神手谷药园", "scope": "arc", "description": "山谷青石篱笆与成片灵草药田"}
			],
			"chapterSchedules": [
				{
					"segmentIndex": 3,
					"chapterTitle": "第四章 入门换装",
					"directives": [
						{
							"characterId": "char_1",
							"characterName": "韩立",
							"lookId": "look_1",
							"lookLabel": "村野粗布少年",
							"switchToLookId": "new_look_1",
							"switchTrigger": "拜入七玄门领青衣杂役服后切换",
							"deltaNote": "",
							"reason": "前半段仍在山道，后半段入山换装"
						}
					],
					"endState": {
						"location": "七玄门外门大院",
						"timeNote": "次日黄昏",
						"summary": "韩立换上青衣杂役服正式留山",
						"characterLooks": {"韩立": "new_look_1:七玄门青衣杂役"},
						"keyProps": ["掌天瓶"]
					}
				},
				{
					"segmentIndex": 4,
					"chapterTitle": "第五章 雨夜药园",
					"directives": [
						{
							"characterId": "char_1",
							"characterName": "韩立",
							"lookId": "new_look_1",
							"lookLabel": "七玄门青衣杂役",
							"switchToLookId": "",
							"switchTrigger": "",
							"deltaNote": "雨夜淋湿额发、鞋底沾泥（无需新建三视图）",
							"reason": "延续第4章末青衣杂役造型"
						}
					],
					"endState": {
						"location": "神手谷药园",
						"timeNote": "雨夜深夜",
						"summary": "韩立冒雨照看药园发现异常",
						"characterLooks": {"韩立": "new_look_1:七玄门青衣杂役"},
						"characterState": {"韩立": "浑身微湿"},
						"keyProps": ["掌天瓶"]
					}
				}
			],
			"continuityWarnings": [
				{
					"segmentIndex": 3,
					"severity": "info",
					"characterName": "韩立",
					"issue": "承接第3章末山道剧情，第4章中途换装青衣",
					"suggestion": "确保前3镜仍穿粗布短褂，换装后切换新造型"
				}
			]
		}`
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]any{"content": planJSON}},
			},
		})
	}))
	defer mockLLM.Close()

	h := srv.Handler()
	rrProv := doReq(t, h, srv.Token, http.MethodPost, "/api/providers", map[string]any{
		"id":      "mock_batch_llm",
		"name":    "Mock Batch LLM",
		"kind":    "openai",
		"purpose": "text",
		"baseUrl": mockLLM.URL + "/v1",
		"apiKey":  "sk-mock-batch",
		"enabled": true,
		"models":  []map[string]any{{"id": "gpt-4o", "label": "gpt-4o"}},
	})
	if rrProv.Code != http.StatusOK {
		t.Fatalf("add mock provider failed: %d %s", rrProv.Code, rrProv.Body.String())
	}

	// 1. Import a 5-chapter book
	bookText := "第一章 山边小村\n" + strings.Repeat("韩立在村口拾柴。", 30) + "\n\n" +
		"第二章 三叔来访\n" + strings.Repeat("三叔带韩立启程。", 30) + "\n\n" +
		"第三章 山道考核\n" + strings.Repeat("韩立穿着粗布短褂艰难爬上七玄门山道。", 30) + "\n\n" +
		"第四章 入门换装\n" + strings.Repeat("韩立领了一套青衣杂役服换上，拾得掌天瓶。", 30) + "\n\n" +
		"第五章 雨夜药园\n" + strings.Repeat("雨夜里韩立在神手谷药园淋湿额发照看灵草。", 30) + "\n"
	rrImp := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/books/import", map[string]any{
		"title": "凡人跨章测试",
		"text":  bookText,
	})
	if rrImp.Code != http.StatusOK {
		t.Fatalf("import failed: %d %s", rrImp.Code, rrImp.Body.String())
	}
	var impOut struct {
		Book NovelBookMeta `json:"book"`
	}
	_ = json.Unmarshal(rrImp.Body.Bytes(), &impOut)
	bookID := impOut.Book.ID

	// 2. Seed NovelProject with Chapter 3 (segIdx=2) already locked with look_1 refSpec & EndState
	seg2 := 2
	origCh3EndSummary := "第3章已锁定：韩立站在七玄门山道石阶前"
	seedProj := &NovelProject{
		ID:     "nproj_batch_373",
		Title:  "凡人跨章测试",
		BookID: bookID,
		Style:  "FA-036",
		Vault: NovelBible{
			Title: "凡人跨章测试",
			Style: "FA-036",
			Characters: []NovelCharacter{
				{
					ID:           "char_1",
					Name:         "韩立",
					Scope:        "core",
					BaseFeatures: "皮肤微黑、浓眉黑眸",
					ActiveLookID: "look_1",
					Appearance:   "十岁少年，洗旧粗布短褂",
					Looks: []NovelCharacterLook{
						{
							ID:         "look_1",
							Label:      "村野粗布少年",
							Appearance: "十岁少年，洗旧粗布短褂",
							RefSpecs:   []generateItemRef{{Path: "locked/hanli_look1.png"}},
						},
					},
					RefSpecs: []generateItemRef{{Path: "locked/hanli_look1.png"}},
				},
			},
		},
		Chapters: []NovelProjectChapter{
			{
				ID:           "seg_2",
				Seq:          3,
				SegmentIndex: &seg2,
				Title:        "第三章 山道考核",
				Status:       "done",
				EndState: &ChapterContinuityState{
					Location:       "七玄门山道",
					Summary:        origCh3EndSummary,
					CharacterLooks: map[string]string{"韩立": "look_1:村野粗布少年"},
				},
			},
		},
	}
	if _, err := srv.saveNovelProjectDoc(seedProj); err != nil {
		t.Fatalf("save seed project: %v", err)
	}

	// 3. Plan Chapters 4~5 (segmentIndices=[3,4]) -> should auto-attach Chapter 3 (index=2) as READ-ONLY anchor
	rrPlan := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/bible/batch-plan", map[string]any{
		"bookId":         bookID,
		"projectId":      "nproj_batch_373",
		"segmentIndices": []int{3, 4},
		"modelRef":       "mock_batch_llm:gpt-4o",
	})
	if rrPlan.Code != http.StatusOK {
		t.Fatalf("batch-plan failed: %d %s", rrPlan.Code, rrPlan.Body.String())
	}
	if !strings.Contains(capturedUserPrompt, "只读衔接锚点") || !strings.Contains(capturedUserPrompt, "七玄门山道") {
		t.Fatalf("expected prompt to include Chapter 3 read-only anchor context, got:\n%s", capturedUserPrompt)
	}
	var planResp struct {
		Plan BatchBiblePlanPayload `json:"plan"`
	}
	if err := json.Unmarshal(rrPlan.Body.Bytes(), &planResp); err != nil {
		t.Fatalf("decode plan: %v", err)
	}
	if planResp.Plan.Anchor == nil || planResp.Plan.Anchor.SegmentIndex != 2 {
		t.Fatalf("expected auto read-only anchor segIdx=2, got %+v", planResp.Plan.Anchor)
	}
	if len(planResp.Plan.Characters) != 1 || !planResp.Plan.Characters[0].IsExisting || len(planResp.Plan.Characters[0].ProposedLooks) != 1 {
		t.Fatalf("expected 1 existing character with 1 proposed Look, got %+v", planResp.Plan.Characters)
	}
	if planResp.Plan.Characters[0].ProposedLooks[0].ID != "look_2" {
		t.Fatalf("expected canonicalized proposed look ID look_2, got %q", planResp.Plan.Characters[0].ProposedLooks[0].ID)
	}
	if len(planResp.Plan.ChapterSchedules) != 2 || planResp.Plan.ChapterSchedules[0].SegmentIndex != 3 || planResp.Plan.ChapterSchedules[1].SegmentIndex != 4 {
		t.Fatalf("expected schedules strictly for segments [3,4], got %+v", planResp.Plan.ChapterSchedules)
	}

	// 4. Apply approved plan -> Vault merges look_2 while keeping look_1 locked ref intact; Chapter 3 untouched; Chapters 4 & 5 scheduled!
	rrApply := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/bible/batch-apply", planResp.Plan)
	if rrApply.Code != http.StatusOK {
		t.Fatalf("batch-apply failed: %d %s", rrApply.Code, rrApply.Body.String())
	}
	var applyResp struct {
		Project         NovelProject `json:"project"`
		AppliedChapters int          `json:"appliedChapters"`
		AddedLooks      int          `json:"addedLooks"`
	}
	_ = json.Unmarshal(rrApply.Body.Bytes(), &applyResp)
	if applyResp.AppliedChapters != 2 || applyResp.AddedLooks != 1 {
		t.Fatalf("expected appliedChapters=2 addedLooks=1, got %+v", applyResp)
	}
	hanli := applyResp.Project.Vault.Characters[0]
	if len(hanli.Looks) != 2 || len(hanli.Looks[0].RefSpecs) != 1 || hanli.Looks[0].RefSpecs[0].Path != "locked/hanli_look1.png" || hanli.Looks[1].Label != "七玄门青衣杂役" {
		t.Fatalf("expected look_1 ref preserved + look_2 appended, got %+v", hanli.Looks)
	}
	ch3 := findProjectChapterBySegment(&applyResp.Project, 2)
	if ch3 == nil || ch3.EndState == nil || ch3.EndState.Summary != origCh3EndSummary || ch3.Status != "done" {
		t.Fatalf("expected read-only anchor Chapter 3 untouched, got %+v", ch3)
	}
	ch4 := findProjectChapterBySegment(&applyResp.Project, 3)
	ch5 := findProjectChapterBySegment(&applyResp.Project, 4)
	if ch4 == nil || ch4.LookAssignments["char_1"] != "look_1" || len(ch4.LookDirectives) != 1 || ch4.LookDirectives[0].SwitchToLookID != "look_2" || len(ch4.ActiveCharacterIDs) == 0 {
		t.Fatalf("expected Chapter 4 start look_1 with switchToLookId=look_2 and activeCharacterIds, got %+v", ch4)
	}
	if ch5 == nil || ch5.LookAssignments["char_1"] != "look_2" || ch5.EndState == nil || ch5.EndState.Location != "神手谷药园" || len(ch5.ActiveCharacterIDs) == 0 {
		t.Fatalf("expected Chapter 5 look_2 + endState + activeCharacterIds, got %+v", ch5)
	}

	// 5. Verify downstream enforcement: applying Chapter 5 schedule activates look_2 + attaches LookDirectives
	activeCh5Bible := applyResp.Project.Vault
	applyChapterLookScheduleToBible(&activeCh5Bible, ch5)
	if activeCh5Bible.Characters[0].ActiveLookID != "look_2" || len(activeCh5Bible.LookDirectives) != 1 || !strings.Contains(activeCh5Bible.LookDirectives[0].DeltaNote, "淋湿额发") {
		t.Fatalf("expected downstream Chapter 5 bible to enforce look_2 & deltaNote, got activeLook=%q directives=%+v", activeCh5Bible.Characters[0].ActiveLookID, activeCh5Bible.LookDirectives)
	}
}

func TestBookLexiconLookaheadAntiLeakPropPromptAndTrueNameMerge(t *testing.T) {
	srv, stop := setupTestServer(t, "")
	defer stop()

	// 1. Verify anti-meta-label-leak prop prompt vs explicit Inscription
	noLeakTheme := buildPropAssetSheetTheme("墨大夫的旧书", "", "泛黄蓝皮线装「墨大夫的旧书」古籍", "")
	if strings.Contains(noLeakTheme, "「墨大夫的旧书」") || !strings.Contains(noLeakTheme, "无字表面铁律") {
		t.Fatalf("expected placeholder label stripped and blank-surface rule enforced, got:\n%s", noLeakTheme)
	}
	inscTheme := buildPropAssetSheetTheme("长生经", "", "深蓝靛染线装古籍", "长生经")
	if !strings.Contains(inscTheme, "表面题字规范") || !strings.Contains(inscTheme, "「长生经」") {
		t.Fatalf("expected explicit inscription rule for 长生经, got:\n%s", inscTheme)
	}

	// 2. Import a 7-chapter novel where Chapters 1-3 say "墨大夫的旧书" and Chapter 7 reveals "《长生经》"
	var chParts []string
	for i := 1; i <= 6; i++ {
		chParts = append(chParts, fmt.Sprintf("第%d章 山谷修行\n%s", i, strings.Repeat("韩立在石屋里瞥见桌角放着墨大夫的旧书，封皮磨损泛黄。", 18)))
	}
	chParts = append(chParts, "第7章 真名揭晓\n"+strings.Repeat("韩立拂去灰尘，看清那本泛黄旧书封皮上三个古篆正是《长生经》，记载着长春功总纲。", 18))
	bookText := strings.Join(chParts, "\n\n") + "\n"

	h := srv.Handler()
	rrImp := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/books/import", map[string]any{
		"title": "长生经探针测试",
		"text":  bookText,
	})
	if rrImp.Code != http.StatusOK {
		t.Fatalf("import book failed: %d %s", rrImp.Code, rrImp.Body.String())
	}
	var impOut struct {
		Book NovelBookMeta `json:"book"`
	}
	_ = json.Unmarshal(rrImp.Body.Bytes(), &impOut)
	bookID := impOut.Book.ID
	meta, _ := loadNovelBookMeta(bookID)
	content, _ := loadNovelBookContent(bookID)

	// Verify 0-LLM-cost lookahead probe from Chapter 3 (afterSegIdx=2) finds 《长生经》 at segmentIndex=6 (Chapter 7)!
	probeCtx := BuildLookaheadProbeContext(meta, content, 2, 25)
	if !strings.Contains(probeCtx, "《长生经》") || !strings.Contains(probeCtx, "segmentIndex=6 第7章") {
		t.Fatalf("expected lookahead probe to surface 《长生经》 at Chapter 7, got:\n%s", probeCtx)
	}

	// 3. Seed Vault with placeholder prop_1 "墨大夫的旧书" (already locked with wrong cover image), then batch-plan Chapter 7!
	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		planJSON := `{
			"summary": "第7章揭晓前文墨大夫的旧书真名为《长生经》，合并至prop_1并建议按真名重绘",
			"characters": [],
			"props": [
				{
					"id": "prop_1",
					"mergeIntoId": "prop_1",
					"name": "长生经",
					"aliases": ["墨大夫的旧书"],
					"inscription": "长生经",
					"revealedAtSegment": 6,
					"redrawRef": true,
					"scope": "core",
					"description": "深蓝靛染泛黄线装古籍，封皮竖排古篆题写长生经"
				}
			],
			"scenes": [],
			"chapterSchedules": [
				{"segmentIndex": 6, "chapterTitle": "第7章 真名揭晓", "directives": [], "endState": {"location": "石屋"}}
			],
			"continuityWarnings": []
		}`
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": planJSON}}},
		})
	}))
	defer mockLLM.Close()

	_ = doReq(t, h, srv.Token, http.MethodPost, "/api/providers", map[string]any{
		"id":      "mock_lex_llm",
		"name":    "Mock Lex LLM",
		"kind":    "openai",
		"purpose": "text",
		"baseUrl": mockLLM.URL + "/v1",
		"apiKey":  "sk-mock-lex",
		"enabled": true,
		"models":  []map[string]any{{"id": "gpt-4o", "label": "gpt-4o"}},
	})

	seedProj := &NovelProject{
		ID:     "nproj_lex_382",
		Title:  "长生经探针测试",
		BookID: bookID,
		Vault: NovelBible{
			Title: "长生经探针测试",
			Props: []NovelProp{
				{
					ID:          "prop_1",
					Name:        "墨大夫的旧书",
					Scope:       "arc",
					Description: "泛黄线装古书",
					RefSpecs:    []generateItemRef{{Path: "locked/wrong_old_label.png"}},
				},
			},
		},
	}
	_, _ = srv.saveNovelProjectDoc(seedProj)

	rrPlan := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/bible/batch-plan", map[string]any{
		"bookId":         bookID,
		"projectId":      "nproj_lex_382",
		"segmentIndices": []int{6},
		"modelRef":       "mock_lex_llm:gpt-4o",
	})
	if rrPlan.Code != http.StatusOK {
		t.Fatalf("batch-plan failed: %d %s", rrPlan.Code, rrPlan.Body.String())
	}
	var planResp struct {
		Plan BatchBiblePlanPayload `json:"plan"`
	}
	_ = json.Unmarshal(rrPlan.Body.Bytes(), &planResp)
	if len(planResp.Plan.Props) != 1 {
		t.Fatalf("expected 1 merged prop, got %+v", planResp.Plan.Props)
	}
	mp := planResp.Plan.Props[0]
	if mp.ID != "prop_1" || mp.Name != "长生经" || mp.ReplacedOldName != "墨大夫的旧书" || !mp.RedrawRef {
		t.Fatalf("expected prop_1 promoted 墨大夫的旧书 -> 长生经 with RedrawRef=true, got %+v", mp)
	}

	rrApply := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/bible/batch-apply", planResp.Plan)
	if rrApply.Code != http.StatusOK {
		t.Fatalf("batch-apply failed: %d %s", rrApply.Code, rrApply.Body.String())
	}
	var applyResp struct {
		Project NovelProject `json:"project"`
	}
	_ = json.Unmarshal(rrApply.Body.Bytes(), &applyResp)
	if len(applyResp.Project.Vault.Props) != 1 {
		t.Fatalf("expected single unified prop_1 in Vault (no duplicate prop_2), got %+v", applyResp.Project.Vault.Props)
	}
	vp := applyResp.Project.Vault.Props[0]
	if vp.ID != "prop_1" || vp.Name != "长生经" || vp.Inscription != "长生经" || len(vp.RefSpecs) != 0 {
		t.Fatalf("expected prop_1 promoted to 长生经 with old RefSpecs cleared for clean redraw, got %+v", vp)
	}

	// 4. Verify alias-aware chapter corpus scoping matches BOTH pre-reveal Chapter 1 text AND Chapter 7 text!
	scopedCh1 := filterScopedBibleByChapterCorpus(&applyResp.Project.Vault, &applyResp.Project.Vault, "韩立看着桌上的墨大夫的旧书")
	scopedCh7 := filterScopedBibleByChapterCorpus(&applyResp.Project.Vault, &applyResp.Project.Vault, "韩立翻开《长生经》细读")
	if len(scopedCh1.Props) != 1 || len(scopedCh7.Props) != 1 {
		t.Fatalf("expected unified prop_1 matched in both Chapter 1 (via alias) and Chapter 7 (via true name), got ch1=%d ch7=%d", len(scopedCh1.Props), len(scopedCh7.Props))
	}
}

func TestCrossChapterBibleBatchAdviseSemanticOutfitInference(t *testing.T) {
	srv, stop := setupTestServer(t, "")
	defer stop()

	var capturedSys string
	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if len(req.Messages) > 0 && req.Messages[0].Role == "system" {
			capturedSys = req.Messages[0].Content
		}
		replyJSON := `{
			"reply": "虽然原文未明写换衣细节，但韩立从第1章山村砍柴进入第3章七玄门拜师后身份已切换，画面若继续穿砍柴粗布短褂会严重违和，建议新增「七玄门青衣杂役」造型。",
			"patch": {
				"addOrUpdateLooks": [
					{
						"characterId": "char_1",
						"characterName": "韩立",
						"lookId": "new_look_sect",
						"label": "七玄门青衣杂役",
						"periodTag": "第3章入山后",
						"appearance": "十岁微黑少年，合身青灰门派粗布短衫、腰系黑布带、布鞋整洁",
						"triggerChapterIndex": 2,
						"basisKind": "semantic",
						"triggerQuote": "由山村砍柴少年转为七玄门外门弟子，视觉语义需换门派服饰",
						"reason": "身份与场合跃迁，视觉上不能继续穿砍柴破褂"
					}
				],
				"updateDirectives": [
					{
						"segmentIndex": 2,
						"characterId": "char_1",
						"characterName": "韩立",
						"lookId": "new_look_sect",
						"lookLabel": "七玄门青衣杂役",
						"reason": "入山后默认穿青衣门服"
					}
				]
			}
		}`
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": replyJSON}}},
		})
	}))
	defer mockLLM.Close()

	h := srv.Handler()
	_ = doReq(t, h, srv.Token, http.MethodPost, "/api/providers", map[string]any{
		"id":      "mock_adv_llm",
		"name":    "Mock Advisor LLM",
		"kind":    "openai",
		"purpose": "text",
		"baseUrl": mockLLM.URL + "/v1",
		"apiKey":  "sk-mock-adv",
		"enabled": true,
		"models":  []map[string]any{{"id": "gpt-4o", "label": "gpt-4o"}},
	})

	rrAdv := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/bible/batch-advise", map[string]any{
		"segmentIndices": []int{0, 1, 2},
		"userPrompt":     "帮我排查哪些地方原文没写换衣服但画面不换会很奇怪",
		"modelRef":       "mock_adv_llm:gpt-4o",
		"plan": map[string]any{
			"segmentIndices": []int{0, 1, 2},
			"characters": []map[string]any{
				{"id": "char_1", "name": "韩立", "existingLooks": []map[string]any{{"id": "look_1", "label": "村野砍柴粗布褂"}}},
			},
		},
	})
	if rrAdv.Code != http.StatusOK {
		t.Fatalf("batch-advise failed: %d %s", rrAdv.Code, rrAdv.Body.String())
	}
	if !strings.Contains(capturedSys, "视觉语义") || !strings.Contains(capturedSys, "semantic") {
		t.Fatalf("expected visual-semantic outfit inference guidance in advisor system prompt")
	}
	var advOut struct {
		Reply string                 `json:"reply"`
		Patch *BatchBibleAdvisePatch `json:"patch"`
	}
	if err := json.Unmarshal(rrAdv.Body.Bytes(), &advOut); err != nil {
		t.Fatalf("decode advise response: %v", err)
	}
	if !strings.Contains(advOut.Reply, "七玄门青衣杂役") || advOut.Patch == nil || len(advOut.Patch.AddOrUpdateLooks) != 1 || advOut.Patch.AddOrUpdateLooks[0].BasisKind != "semantic" || len(advOut.Patch.UpdateDirectives) != 1 {
		t.Fatalf("unexpected advise response: %+v", advOut)
	}
}

func TestFastOpeningThreePagesPacingWithStrictAudioVisualSync(t *testing.T) {
	// 1. Storyboard capacity & fast-hook opening layouts (#387)
	if got := clampNovelImageCount(14, 8); got != 14 {
		t.Fatalf("expected clampNovelImageCount(14, 8)=14, got %d", got)
	}
	for idx := 1; idx < 3; idx++ {
		lay := defaultLayoutForNovelVisualKind("comic_panel", FormatStrategyHybridPromo, "", idx, 9)
		if lay == "SB-002" || lay == "SB-008" {
			t.Fatalf("opening page %d must avoid heavy 4-panel layout by default, got %q", idx+1, lay)
		}
	}

	// 2. Two-gear shot duration curve: Pages 1..3 <= 3.0s, Pages 4..6 ~3.5s-5.5s
	cfg := NormalizeNovelVideoConfig(NovelVideoConfig{DialogueEnabled: true, NarratorSpeed: 1.03})
	charVoiceMap := map[string]string{"char_1": DefaultVolcNarratorVoice}
	charByID := map[string]NovelCharacter{"char_1": {ID: "char_1", Name: "韩立"}}
	charByName := map[string]NovelCharacter{"韩立": {ID: "char_1", Name: "韩立"}}
	topic := BatchTopicItem{
		OpeningHook: "柴房门栓在风雪夜被一脚踹裂！",
		Cliffhanger: "月光下那只小绿瓶表面竟渗出了一滴晶莹绿液，正缓缓滚落。",
	}

	slides := []BatchSlidePlan{
		{Index: 0, Role: "cover", VisualKind: "cover", Theme: "风雪夜柴房门栓被铁靴猛地踹裂，寒风倒灌进屋内，油灯火苗剧烈摇晃。"},
		{Index: 1, Role: "body", VisualKind: "comic_panel", Theme: "青石板上一双沾满黑血的鹿皮靴踏过门槛，刀鞘重重磕在门框上发出闷响。"},
		{Index: 2, Role: "body", VisualKind: "comic_panel", Theme: "少年背靠柴垛屏住呼吸，指尖悄然扣住了袖口藏着的那枚生锈铁钎。"},
		{Index: 3, Role: "body", VisualKind: "comic_panel", Theme: "黑衣刀客环视昏暗柴房，忽然俯身拨开散落干草，一步步逼近角落柴垛。"},
		{Index: 4, Role: "body", VisualKind: "comic_panel", Theme: "千钧一发之际院外骤然响起急促铜锣声，刀客脸色微变转身掠出院墙消失不见。"},
		{Index: 5, Role: "summary", VisualKind: "cliffhanger", Theme: "月光重新洒进残破柴房，草屑间竟遗落了一只遍布神秘花纹的翠绿小瓶。"},
	}
	shots := make([]NovelVideoShot, len(slides))
	for i, sl := range slides {
		shots[i] = NovelVideoShot{
			Index: i,
			Role:  sl.Role,
			Beats: buildLocalSlideBeats(sl, i, len(slides), topic, cfg, charVoiceMap, charByID, charByName),
		}
	}
	populateEstimatedDraftTimings(&shots)
	for i := 0; i < 3; i++ {
		if shots[i].DurationMs < 2000 || shots[i].DurationMs > 4600 {
			t.Fatalf("expected opening shot %d in comfortable [2000..4600ms] range (no flash-cut), got %dms (beats=%+v)", i+1, shots[i].DurationMs, shots[i].Beats)
		}
	}
	for i := 3; i < len(shots); i++ {
		if shots[i].DurationMs < 3200 || shots[i].DurationMs > 6800 {
			t.Fatalf("expected mid/late narrative shot %d in [3200..6800ms], got %dms (beats=%+v)", i+1, shots[i].DurationMs, shots[i].Beats)
		}
	}

	// 3. Fluent narration preservation + Audio-Visual Sync Override (#387, #393):
	//    Natural 16-24 char narration bridges are preserved intact without mechanical 4-8 char truncation,
	//    while on-screen dialogue bubbles remain 100% verbatim.
	longBubble := "小子，这株百年黄精你到底是在哪座山头挖出来的？"
	onDlgs := []SlideOnScreenDialogue{{CharacterID: "char_1", CharacterName: "韩立", Line: longBubble}}
	fluentLead := "我刚掀开药布，掌柜的眼神瞬间就变了。"
	fluentBeats := []NovelAudioBeat{
		{ID: "b_n1", SpeakerRole: "narrator", Text: fluentLead},
		{ID: "b_c1", SpeakerRole: "character", CharacterID: "char_1", CharacterName: "韩立", Text: longBubble},
		{ID: "b_n2", SpeakerRole: "narrator", Text: "我心里一沉，不动声色往后退了半步。"},
	}
	trimmed := trimExcessNarratorForPacing(1, 8, fluentBeats, onDlgs)
	if len(trimmed) != 3 || trimmed[0].Text != fluentLead || trimmed[1].Text != longBubble {
		t.Fatalf("expected fluent narrator bridge and verbatim dialogue preserved intact, got %+v", trimmed)
	}

	// 4. Seed-Audio-1.5 opening cue & anti-flash-cut visual readability floor (#393)
	tl := &NovelVideoTimeline{
		Config: NormalizeNovelVideoConfig(NovelVideoConfig{BGMMood: "epic_tension"}),
		Shots: []NovelVideoShot{
			{Index: 0, SceneFoley: "铁靴踹裂木门", Beats: []NovelAudioBeat{{ID: "s1", SpeakerRole: "narrator", Text: "门栓断了。"}}},
			{Index: 1, SceneFoley: "拔刀出鞘铮鸣", Beats: []NovelAudioBeat{{ID: "s2", SpeakerRole: "narrator", Text: "寒光逼命。"}}},
		},
	}
	scriptPrompt := buildSeedAudio15SoundScriptPrompt(tl, nil)
	if !strings.Contains(scriptPrompt, "开场配乐入场") || !strings.Contains(scriptPrompt, "零前奏空拍") {
		t.Fatalf("expected simultaneous zero-delay opening music cue in Seed-Audio prompt, got:\n%s", scriptPrompt)
	}
	charTimings := []seedAudioCharTiming{
		{Char: "门", Start: 0.15, End: 0.35},
		{Char: "栓", Start: 0.35, End: 0.55},
		{Char: "断", Start: 0.55, End: 0.78},
		{Char: "了", Start: 0.78, End: 1.00},
		// 1.2s gap [1.00s .. 2.20s] before Shot 1's speech starts: Shot 0 should hold to ~1.8s (readable, not 1.1s flash-cut)
		// while still cutting before Shot 1 starts speaking at 2.20s!
		{Char: "寒", Start: 2.20, End: 2.45},
		{Char: "光", Start: 2.45, End: 2.70},
		{Char: "逼", Start: 2.70, End: 2.95},
		{Char: "命", Start: 2.95, End: 3.20},
	}
	alignTimelineToSeedAudioCharTimings(tl, charTimings, 3600)
	if tl.Shots[0].EndMs < 1700 || tl.Shots[0].EndMs > 2120 {
		t.Fatalf("expected Shot 0 to hold comfortably around 1800ms before Shot 1 speaks at 2200ms (anti-flash-cut + AV sync), got %dms", tl.Shots[0].EndMs)
	}
}

func TestResilientNovelSlideParsingAndCoherenceGuards(t *testing.T) {
	// 1. Quirky LLM JSON types (characterLooks=[], onScreenSfx string, characterIds string) must NOT wipe out slides (#393)
	quirkyJSON := `{
		"style": "FA-002",
		"slides": [
			{
				"role": "cover",
				"visualKind": "cover",
				"layout": "SC-001",
				"title": "落叶绿瓶",
				"theme": "深秋荒山枯叶堆里，少年揉着撞疼的脚踝扒开落叶，露出半截翠绿细颈小瓶。",
				"characterIds": "char_1",
				"characterLooks": [],
				"onScreenSfx": "咚！（脚尖踢到硬物闷响）"
			},
			{
				"role": "body",
				"visualKind": "comic_panel",
				"layout": "SB-006",
				"title": "瓶盖封死",
				"theme": "少年双手攥紧绿瓶使劲拧动瓶盖，指节发白却纹丝不动，嘴里低声嘀咕：「这玩意怎么沉得像铁？」",
				"characterIds": ["char_1"],
				"onScreenDialogues": [{"characterId": "char_1", "characterName": "韩立", "line": "这玩意怎么沉得像铁？"}]
			}
		]
	}`
	style, _, parsed := parseNovelPromoSlidesResponse(quirkyJSON)
	if style != "FA-002" || len(parsed) != 2 {
		t.Fatalf("expected resilient parser to recover 2 slides from quirky JSON, got style=%q len=%d", style, len(parsed))
	}
	if len(parsed[0].CharacterIDs) != 1 || parsed[0].CharacterIDs[0] != "char_1" {
		t.Fatalf("expected string characterIds normalized to slice, got %+v", parsed[0].CharacterIDs)
	}
	if len(parsed[0].OnScreenSFX) != 1 || !strings.Contains(parsed[0].OnScreenSFX[0], "咚") {
		t.Fatalf("expected string onScreenSfx normalized to slice, got %+v", parsed[0].OnScreenSFX)
	}

	// 2. Truncated trailing JSON still recovers all complete preceding slides
	truncated := `{"slides":[{"title":"第1幕","theme":"清晨山道薄雾弥漫，少年背着柴捆停步回头。"},{"title":"第2幕","theme":"林间滚出一只墨绿小瓶，触手冰凉沉重。"},{"title":"第3幕","theme":"未写完`
	_, _, recovered := parseNovelPromoSlidesResponse(truncated)
	if len(recovered) != 2 {
		t.Fatalf("expected 2 complete slides recovered from truncated JSON, got %d", len(recovered))
	}

	// 3. Generic placeholder slide themes must NEVER be mistaken for character dialogue bubbles (#393)
	placeholder := BatchSlidePlan{
		Role:  "body",
		Theme: "围绕「师父禁我碰刀，我却在落叶里踢出一只打不开的绿瓶」推进第 1 幕核心冲突情节",
	}
	if !isGenericPlaceholderSlideTheme(placeholder.Theme) {
		t.Fatalf("expected placeholder theme to be flagged")
	}
	dlgs, _ := extractSlideOnScreenAudioCues(placeholder, map[string]NovelCharacter{"char_1": {ID: "char_1", Name: "韩立"}}, map[string]NovelCharacter{"韩立": {ID: "char_1", Name: "韩立"}})
	if len(dlgs) != 0 {
		t.Fatalf("expected 0 dialogues extracted from placeholder theme, got %+v", dlgs)
	}
}
