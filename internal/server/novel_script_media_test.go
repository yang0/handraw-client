package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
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

const soundScript = "林遥（我；白衣）\n[画面] 雨夜码头\n[旁白] 我赶到的时候，船已经开了。\n[SFX] 哗啦\n[画面] 岸边\n船夫：明天再来吧。\n我：好。"

func TestScriptTimeline(t *testing.T) {
	bible := &NovelBible{Characters: []NovelCharacter{
		{ID: "a", Name: "林遥", RoleTag: "女主"},
		{ID: "b", Name: "周叔", Aliases: []string{"船夫"}, VoiceID: "uncle"},
	}}
	it := BatchTopicItem{PlanSlides: make([]BatchSlidePlan, 2), SourceExcerpt: soundScript}
	tl, cast, n, e := scriptTimeline(&XHSBatchDoc{}, it, scriptCast(bible, nil), scriptMediaOptions{})
	if e != nil || n != 3 || len(tl.Shots[0].Beats) != 1 || len(tl.Shots[1].Beats) != 2 {
		t.Fatalf("wrong script %v %+v", e, tl)
	}
	if cast[0].Voice != cast[1].Voice || tl.Shots[0].Beats[0].VoiceID != tl.Shots[1].Beats[1].VoiceID || tl.Shots[1].Beats[0].VoiceID != "uncle" {
		t.Fatalf("casting %+v %+v", cast, tl)
	}
	if tl.Config.BGMMood != "auto" || tl.Config.AtmosphereMode != "auto" || !tl.Config.SFXEnabled {
		t.Fatalf("script media should enable the audible bed by default: %+v", tl.Config)
	}
	if tl.Shots[0].Atmosphere == "none" || tl.Shots[1].Atmosphere == "none" {
		t.Fatalf("script media should infer per-shot atmosphere: %+v", tl.Shots)
	}
	mutedBatch := &XHSBatchDoc{VideoConfig: &NovelVideoConfig{BGMMood: "none", AtmosphereMode: "none", SFXEnabled: false}}
	muted, _, _, e := scriptTimeline(mutedBatch, it, scriptCast(bible, nil), scriptMediaOptions{})
	if e != nil || muted.Config.BGMMood != "none" || muted.Config.AtmosphereMode != "none" || muted.Config.SFXEnabled || muted.Shots[0].Atmosphere != "none" {
		t.Fatalf("explicitly disabled audio settings must be preserved: %v %+v", e, muted)
	}
	explicit, _, _, e := scriptTimeline(&XHSBatchDoc{}, it, scriptCast(bible, nil), scriptMediaOptions{Narrator: "voice:other"})
	if e != nil || explicit.Shots[0].Beats[0].VoiceID != "other" || explicit.Shots[1].Beats[1].VoiceID == "other" {
		t.Fatal("independent narrator")
	}
	it.SourceExcerpt = "[画面] 空镜\n[SFX] 哗啦"
	if _, _, _, e := scriptTimeline(&XHSBatchDoc{}, it, bible, scriptMediaOptions{}); e == nil {
		t.Fatal("must not speak directions")
	}
}

func TestChapterMovieLookVoice(t *testing.T) {
	original := &NovelBible{Characters: []NovelCharacter{{Name: "林遥", ID: "a", ActiveLookID: "night", VoiceID: "old",
		Looks: []NovelCharacterLook{{ID: "night", Appearance: "夜行衣", VoiceID: "previous"}}}}}
	kit := &AssetKit{Characters: []NovelCharacter{{Name: "林遥", ID: "a", ActiveLookID: "day", VoiceID: "shared",
		Looks: []NovelCharacterLook{{ID: "day", VoiceID: "day"}, {ID: "night", VoicePrompt: "平静克制", Appearance: "礼服"}}}}}
	cast := scriptCast(original, kit)
	ch := cast.Characters[0]
	if original.Characters[0].Looks[0].VoiceID != "previous" || ch.ActiveLookID != "night" || ch.ActiveLook().Appearance != "夜行衣" || ch.EffectiveVoiceID() != "" || customScriptVoices(cast)["a"].Prompt != "平静克制" {
		t.Fatalf("incorrect look inheritance %+v", ch)
	}
	cast.NarratorVoicePrompt = "沉稳的讲述者"
	_, voices, _, err := scriptTimeline(&XHSBatchDoc{}, BatchTopicItem{SourceExcerpt: soundScript, PlanSlides: make([]BatchSlidePlan, 2)}, cast, scriptMediaOptions{})
	if err != nil || voices[0].Prompt != "沉稳的讲述者" || voices[1].Prompt != "平静克制" {
		t.Fatal(err, voices)
	}
}

func TestScriptMediaAudioBeforeImages(t *testing.T) {
	if _, e := resolveExternalMediaTool("ffmpeg"); e != nil {
		t.Skip("requires ffmpeg")
	}
	srv, stop := setupTestServer(t, "")
	defer stop()
	t.Setenv("VOLC_API_KEY", "test")
	wav := base64.StdEncoding.EncodeToString(makeShortToneWAVBytes(t, 250))
	var mu sync.Mutex
	var calls []string
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Params struct {
				Speaker, Text string
				Audio         struct {
					Rate int `json:"speech_rate"`
				} `json:"audio_params"`
			} `json:"req_params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if r.Header.Get("X-Api-Request-Id") == "" || body.Params.Audio.Rate != 5 {
			t.Error("missing request ID or incorrect speech rate")
		}
		mu.Lock()
		calls = append(calls, body.Params.Speaker+":"+body.Params.Text)
		mu.Unlock()
		fmt.Fprintf(w, "{\"code\":0,\"data\":\"%s\"}\n{\"code\":20000000}\n", wav)
	}))
	defer mock.Close()
	srv.volcTTSEndpoint = mock.URL
	runner := srv.xhsBatch()
	bible := &NovelBible{Title: "渡船", Characters: []NovelCharacter{
		{ID: "a", Name: "林遥", VoiceID: "old"}, {ID: "b", Name: "船夫", VoiceID: "boat"},
	}}
	kit, e := srv.saveAssetKitDocUnlocked(&AssetKit{ID: "kit_voice", Name: "人物", Characters: []NovelCharacter{{ID: "a", Name: "林遥", VoiceID: "new"}}})
	if e != nil {
		t.Fatal(e)
	}
	clip := filepath.Join(dataRoot(), "auditions", "role_000000000123.mp3")
	if err := os.MkdirAll(filepath.Dir(clip), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(clip, makeShortToneWAVBytes(t, 300), 0644); err != nil {
		t.Fatal(err)
	}
	if err := srv.rememberAudition(characterAuditionKey(kit.ID, "a"), clip, "这是旧试听。"); err != nil {
		t.Fatal(err)
	}
	b := &XHSBatchDoc{ID: "test_script_sound", Title: "渡船", WorkflowKind: WorkflowKindNovelPromo, NovelBible: bible, Items: []BatchTopicItem{
		{ID: "ep", Topic: "赶船", Enabled: true, ImageCount: 2, SourceExcerpt: soundScript, PlanSlides: []BatchSlidePlan{{Index: 0, ImageID: "im1"}, {Index: 1, ImageID: "im2"}}},
	}}
	runner.mu.Lock()
	e = runner.saveDocLocked(b)
	runner.mu.Unlock()
	if e != nil {
		t.Fatal(e)
	}
	h := srv.Handler()
	var resp struct {
		Cast                         []scriptCastMember
		Signature, Audio, Video      string
		PreviousAudio, PreviousVideo string
		MediaKey                     string
		RateExport                   *comicRateExport
		Ready, Lines                 int
	}
	call := func(action string, success bool) {
		t.Helper()
		rec := doReq(t, h, srv.Token, "POST", "/api/canvas/novel/video/script-media", map[string]any{"batchId": b.ID, "topicId": "ep", "kitId": kit.ID, "action": action, "signature": resp.Signature})
		if (rec.Code == 200) != success {
			t.Fatalf("%s: %d %s", action, rec.Code, rec.Body.String())
		}
		if success {
			if e := json.Unmarshal(rec.Body.Bytes(), &resp); e != nil {
				t.Fatal(e)
			}
		}
	}
	call("inspect", true)
	if len(resp.Cast) != 3 || resp.Cast[0].AuditionPath != clip || resp.Cast[1].AuditionText != "这是旧试听。" || resp.Cast[2].AuditionPath != "" {
		t.Fatalf("wrong saved previews: %+v", resp.Cast)
	}
	if resp.Ready != 0 || resp.Lines != 3 {
		t.Fatal(resp)
	}
	export := func(rate float64, mediaKey string, wantOK bool) {
		t.Helper()
		rec := doReq(t, h, srv.Token, "POST", "/api/canvas/novel/video/script-media", map[string]any{
			"batchId": b.ID, "topicId": "ep", "kitId": kit.ID, "action": "retime", "signature": resp.Signature, "mediaKey": mediaKey, "rate": rate,
		})
		if (rec.Code == 200) != wantOK {
			t.Fatalf("rate %.2f: %d %s", rate, rec.Code, rec.Body.String())
		}
		if wantOK {
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || resp.RateExport == nil || resp.RateExport.Rate != rate {
				t.Fatal("missing export", err)
			}
		}
	}
	call("video", false)
	export(1.25, "", false)
	call("audio", true)
	audio := resp.Audio
	export(1.2, "stale", false)
	export(3, resp.MediaKey, false)
	export(0.8, resp.MediaKey, true)
	if resp.Audio != audio || resp.RateExport.Audio == audio || resp.RateExport.Video != "" {
		t.Fatal("audio-only export changed its source")
	}
	if got, want := probeAudioDurationMs(context.Background(), resp.RateExport.Audio), probeAudioDurationMs(context.Background(), audio); got <= want {
		t.Fatalf("expected slower audio: %d vs %d", got, want)
	}
	if _, ok := pathWithinRoot(settings.Get().WorksDir, audio); !ok {
		t.Fatal("audio must be accessible from the works folder")
	}
	if st, e := os.Stat(audio); e != nil || st.Size() < 256 {
		t.Fatal("missing MP3", e)
	}
	dir := t.TempDir()
	img := filepath.Join(dir, "page.png")
	makeFourPanelComicPNG(t, img)
	if e = srv.DB.InsertRun(&store.Run{ID: "test_voice", Mode: "canvas", Dir: dir, Status: "done"}, []store.Image{{ID: "im1", Idx: 0, Status: "done", Path: img}, {ID: "im2", Idx: 1, Status: "done", Path: img}}); e != nil {
		t.Fatal(e)
	}
	call("inspect", true)
	if resp.Audio != audio || resp.Ready != 2 {
		t.Fatal(resp)
	}
	call("video", true)
	call("inspect", true)
	if st, e := os.Stat(resp.Video); e != nil || st.Size() < 256 || resp.Audio != audio {
		t.Fatal("missing MP4 or reused audio", e, resp)
	}
	ff, _ := resolveExternalMediaTool("ffmpeg")
	cmd := newHiddenCmd(context.Background(), ff, "-v", "error", "-i", resp.Video, "-map", "0:a:0", "-t", "0.1", "-f", "s16le", "-")
	if samples, err := cmd.Output(); err != nil || len(samples) == 0 {
		t.Fatalf("no decodable MP4 audio: %v", err)
	}
	originalVideo := resp.Video
	export(1.25, resp.MediaKey, true)
	copyPath := resp.RateExport.Video
	if copyPath == "" || copyPath == originalVideo || resp.Video != originalVideo || resp.Audio != audio {
		t.Fatal("missing or overwritten video")
	}
	adjusted := probeAudioDurationMs(context.Background(), copyPath)
	sourceMs := probeAudioDurationMs(context.Background(), originalVideo)
	soundMs := probeAudioDurationMs(context.Background(), resp.RateExport.Audio)
	if delta := adjusted - sourceMs*4/5; delta < -60 || delta > 60 || soundMs-adjusted > 100 || adjusted-soundMs > 100 {
		t.Fatalf("unexpected durations: original %d, adjusted %d, MP3 %d", sourceMs, adjusted, soundMs)
	}
	resp.RateExport = nil
	call("inspect", true)
	if resp.RateExport == nil || resp.RateExport.Video != copyPath {
		t.Fatal("reopen lost rate export")
	}
	export(1.25, resp.MediaKey, true)
	if resp.RateExport.Video != copyPath {
		t.Fatal("duplicate export")
	}
	mu.Lock()
	got := strings.Join(calls, "|")
	mu.Unlock()
	if got != "new:我赶到的时候，船已经开了。|boat:明天再来吧。|new:好。" {
		t.Fatal(got)
	}
	previousVideo := resp.Video
	kit.Characters[0].VoiceID = "changed"
	if _, e = srv.saveAssetKitDocUnlocked(kit); e != nil {
		t.Fatal(e)
	}
	call("audio", false)
	call("inspect", true)
	if resp.Audio != "" || resp.Video != "" || resp.RateExport != nil {
		t.Fatalf("stale media %+v", resp)
	}
	if resp.PreviousAudio != audio || resp.PreviousVideo != previousVideo {
		t.Fatal("changed voice hid the last playable media")
	}
	// Default final step must synthesize the new soundtrack without a separate MP3 click.
	call("video", true)
	if resp.Audio == "" || resp.Audio == audio || resp.Video == "" {
		t.Fatal("video action did not produce both files")
	}
	cmd = newHiddenCmd(context.Background(), ff, "-v", "error", "-i", resp.Video, "-map", "0:a:0", "-t", "0.1", "-f", "s16le", "-")
	if decoded, err := cmd.Output(); err != nil || len(decoded) == 0 {
		t.Fatalf("automatic voice track failed: %v", err)
	}
}

func TestScriptCustomVoiceMatchesAudition(t *testing.T) {
	if _, err := resolveExternalMediaTool("ffmpeg"); err != nil {
		t.Skip("requires ffmpeg")
	}
	srv, stop := setupTestServer(t, "")
	defer stop()
	t.Setenv("ARK_API_KEY", "test-ark")
	t.Setenv("VOLC_API_KEY", "test-tts")
	wav := makeShortToneWAVBytes(t, 240)
	var mu sync.Mutex
	var lines []string
	var ark *httptest.Server
	ark = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/sample" {
			_, _ = w.Write(wav)
			return
		}
		var body struct{ Content []struct{ Text string } }
		if e := json.NewDecoder(r.Body).Decode(&body); e != nil || len(body.Content) != 1 {
			t.Error("invalid voice request")
			http.Error(w, "bad", 400)
			return
		}
		line := body.Content[0].Text
		if strings.Contains(line, "故障测试") {
			http.Error(w, "voice unavailable", 502)
			return
		}
		mu.Lock()
		lines = append(lines, line)
		mu.Unlock()
		fmt.Fprintf(w, `{"content":{"audios":[{"url":"%s/sample"}]}}`, ark.URL)
	}))
	defer ark.Close()
	srv.volcArkAudioEndpoint = ark.URL
	tts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("unexpected fallback to a preset")
		http.Error(w, "unexpected", 500)
	}))
	defer tts.Close()
	srv.volcTTSEndpoint = tts.URL
	const voice = "声音清亮，语气坚定"
	const sample = "我赶到的时候，船已经开了。"
	h := srv.Handler()
	audition := func(line string) int {
		return doReq(t, h, srv.Token, "POST", "/api/canvas/novel/video/audition", map[string]any{
			"audioEngine": "seed_audio_1_5", "voicePrompt": voice, "characterName": "林遥", "role": "character", "text": line,
		}).Code
	}
	if audition("故障测试") == 200 {
		t.Fatal("custom voice failure must not switch speakers")
	}
	if audition(sample) != 200 {
		t.Fatal("audition failed")
	}
	source := "林遥（我；白衣）\n[画面] 码头\n[旁白] " + sample + "\n我：下一班几点出发？"
	bible := scriptCast(&NovelBible{Characters: []NovelCharacter{{ID: "a", Name: "林遥", VoiceID: "old"}}},
		&AssetKit{Characters: []NovelCharacter{{ID: "a", Name: "林遥", VoicePrompt: voice}}})
	tl, cast, _, err := scriptTimeline(&XHSBatchDoc{ID: "voice"}, BatchTopicItem{ID: "ep", SourceExcerpt: source, PlanSlides: make([]BatchSlidePlan, 1)}, bible, scriptMediaOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cast {
		if c.Prompt != voice || c.Actor != "林遥" || c.Voice != "" {
			t.Fatal(c)
		}
	}
	if err = srv.synthesizeTimelineAudioAndSubtitles(t.Context(), tl, bible, ""); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(lines) != 2 || !strings.Contains(lines[0], sample) || !strings.Contains(lines[1], "下一班几点出发？") {
		t.Fatalf("audition was not reused: %v", lines)
	}
	for _, line := range lines {
		if !strings.Contains(line, voice) || !strings.Contains(line, "角色「林遥」") {
			t.Fatal(line)
		}
	}
}
