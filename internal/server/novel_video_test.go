package server

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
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
	preset, panelCnt, _, kfs := buildShotCameraChoreography(rgba, "SB-002", "body", "comic_panel", "冷宫大雪夜对峙", 1, 4, "crash_push")
	if preset != "guided_panels" || panelCnt < 4 {
		t.Fatalf("expected guided_panels with >=4 detected panels, got preset=%q panelCnt=%d", preset, panelCnt)
	}
	if len(kfs) < 8 {
		t.Fatalf("expected multi-stop camera keyframes for 4 panels, got %d keyframes", len(kfs))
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

	// 3. Plan multi-cast timeline & verify character voice binding + Guided Panel camera
	rrPlan := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/novel/video/plan", map[string]any{
		"batchId": "xhsb_vid_e2e",
		"topicId": "tp_ep1",
		"config": map[string]any{
			"narratorVoiceId": "zh_male_dayi_saturn_bigtts",
			"dialogueEnabled": true,
			"bgmMood":         "palace_suspense",
			"sfxEnabled":      true,
			"atmosphereMode":  "snow",
			"subtitleStyle":   "cinema_safe",
			"width":           360,
			"height":          640,
			"fps":             24,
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
	if planOut.Timeline.Shots[1].CameraPreset != "guided_panels" {
		t.Fatalf("expected slide 2 (SB-002) to use guided_panels camera, got %q", planOut.Timeline.Shots[1].CameraPreset)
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
