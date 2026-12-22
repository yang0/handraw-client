package server

import (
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
	explicit, _, _, e := scriptTimeline(&XHSBatchDoc{}, it, scriptCast(bible, nil), scriptMediaOptions{Narrator: "voice:other"})
	if e != nil || explicit.Shots[0].Beats[0].VoiceID != "other" || explicit.Shots[1].Beats[1].VoiceID == "other" {
		t.Fatal("independent narrator")
	}
	it.SourceExcerpt = "[画面] 空镜\n[SFX] 哗啦"
	if _, _, _, e := scriptTimeline(&XHSBatchDoc{}, it, bible, scriptMediaOptions{}); e == nil {
		t.Fatal("must not speak directions")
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
		Signature, Audio, Video string
		Ready, Lines            int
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
	if resp.Ready != 0 || resp.Lines != 3 {
		t.Fatal(resp)
	}
	call("video", false)
	call("audio", true)
	audio := resp.Audio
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
	mu.Lock()
	got := strings.Join(calls, "|")
	mu.Unlock()
	if got != "new:我赶到的时候，船已经开了。|boat:明天再来吧。|new:好。" {
		t.Fatal(got)
	}
	kit.Characters[0].VoiceID = "changed"
	if _, e = srv.saveAssetKitDocUnlocked(kit); e != nil {
		t.Fatal(e)
	}
	call("audio", false)
	call("inspect", true)
	if resp.Audio != "" || resp.Video != "" {
		t.Fatalf("stale media %+v", resp)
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
