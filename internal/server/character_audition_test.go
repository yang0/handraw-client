package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/yang0/handraw-client/internal/store"
)

func TestCharacterAuditionPersistence(t *testing.T) {
	s, stop := setupTestServer(t, "")
	defer stop()
	s.EnsureAssetKitsMigrated()
	create := func(name string) *AssetKit {
		k, err := s.saveAssetKitDocUnlocked(&AssetKit{Name: name, Characters: []NovelCharacter{{ID: "a", Name: "林遥"}, {ID: "b", Name: "船夫"}}})
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	kit, other := create("渡船"), create("过河")
	var calls atomic.Int32
	data := bytes.Repeat([]byte{0xff, 0xfb, 0x90, 0x00}, 400)
	var mock *httptest.Server
	mock = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/audio":
			w.Write(data)
		case "/ark":
			calls.Add(1)
			json.NewEncoder(w).Encode(map[string]any{"content": map[string]any{"audios": []any{map[string]any{"url": mock.URL + "/audio"}}}})
		case "/tts":
			calls.Add(1)
			json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": data})
		default:
			http.Error(w, "failed", http.StatusBadRequest)
		}
	}))
	defer mock.Close()
	t.Setenv("ARK_API_KEY", "test")
	t.Setenv("VOLC_API_KEY", "test")
	s.volcArkAudioEndpoint = mock.URL + "/ark"
	s.volcTTSEndpoint = mock.URL + "/tts"
	h := s.Handler()
	type clip struct{ AudioPath, Text string }
	get := func(k, id string) clip {
		t.Helper()
		rr := doReq(t, h, s.Token, "GET", "/api/asset-kits/"+k+"/characters/"+id+"/audition", nil)
		var c clip
		if rr.Code != 200 || json.Unmarshal(rr.Body.Bytes(), &c) != nil {
			t.Fatalf("lookup failed %d %s", rr.Code, rr.Body.String())
		}
		return c
	}
	const path = "/api/canvas/novel/video/audition"
	input := map[string]any{"kitId": kit.ID, "characterId": "a", "characterName": "林遥", "role": "character", "voicePrompt": "清亮", "text": "去码头等我。", "audioEngine": "seed_audio_1_5"}
	if get(kit.ID, "a").AudioPath != "" {
		t.Fatal("unexpected first clip")
	}
	if rr := doReq(t, h, s.Token, "POST", path, input); rr.Code != 200 {
		t.Fatal(rr.Body.String())
	}
	first := get(kit.ID, "a")
	if !auditionExists(first.AudioPath) || first.Text != input["text"] {
		t.Fatal(first)
	}
	if get(kit.ID, "b").AudioPath != "" || get(other.ID, "a").AudioPath != "" {
		t.Fatal("cross-character or cross-kit leak")
	}
	kit.Characters[0].VoicePrompt = "更轻"
	kit.Characters[0].AuditionLine = "换一条。"
	if _, err := s.saveAssetKitDocUnlocked(kit); err != nil {
		t.Fatal(err)
	}
	s.volcArkAudioEndpoint = mock.URL + "/error"
	input["text"] = "换一条。"
	if rr := doReq(t, h, s.Token, "POST", path, input); rr.Code == 200 {
		t.Fatal("unexpected success")
	}
	if get(kit.ID, "a") != first {
		t.Fatal("failed synthesis replaced old audio")
	}
	input["audioEngine"] = "seed_tts_2_0"
	input["voiceId"] = "custom-voice"
	delete(input, "voicePrompt")
	if rr := doReq(t, h, s.Token, "POST", path, input); rr.Code != 200 {
		t.Fatal(rr.Body.String())
	}
	second := get(kit.ID, "a")
	if !auditionExists(second.AudioPath) || second.AudioPath == first.AudioPath || second.Text != input["text"] {
		t.Fatal(second)
	}
	// A deliberate second take with unchanged settings is a new generation.
	if rr := doReq(t, h, s.Token, "POST", path, input); rr.Code != 200 {
		t.Fatal(rr.Body.String())
	}
	third := get(kit.ID, "a")
	if third.AudioPath == second.AudioPath || auditionExists(second.AudioPath) {
		t.Fatal("did not replace take")
	}
	second = third
	invalid := filepath.Join(dataRoot(), "auditions", "role_000000000000.mp3")
	if err := os.WriteFile(invalid, bytes.Repeat([]byte("<html>oops</html>"), 100), 0644); err != nil {
		t.Fatal(err)
	}
	if err := s.rememberAudition(characterAuditionKey(kit.ID, "a"), invalid, "failed"); err == nil || get(kit.ID, "a") != second {
		t.Fatal("invalid content replaced the last good clip")
	}
	if err := s.rememberAudition(characterAuditionKey(kit.ID, "a"), "missing.mp3", "failed"); err == nil {
		t.Fatal("missing file accepted")
	}
	t.Setenv("ARK_API_KEY", "")
	t.Setenv("VOLC_API_KEY", "")
	// A fresh server and SQLite connection must not depend on the old WebView or API keys.
	db, err := store.Open(filepath.Join(dataRoot(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	restarted := New("test")
	restarted.DB = db
	req := httptest.NewRequest("GET", "/", nil)
	req.SetPathValue("id", kit.ID)
	req.SetPathValue("charId", "a")
	restored, err := restarted.lastCharacterAudition(nil, req)
	if err != nil || restored.(map[string]any)["audioPath"] != second.AudioPath || calls.Load() != 3 {
		t.Fatal(restored, err, calls.Load())
	}
	if err := os.Remove(second.AudioPath); err != nil {
		t.Fatal(err)
	}
	if _, err := restarted.lastCharacterAudition(nil, req); err == nil {
		t.Fatal("missing file silently accepted")
	}
}

func TestCharacterAuditionLegacyMatch(t *testing.T) {
	s, stop := setupTestServer(t, "")
	defer stop()
	s.EnsureAssetKitsMigrated()
	k, err := s.saveAssetKitDocUnlocked(&AssetKit{Name: "试音", Characters: []NovelCharacter{
		{ID: "one", Name: "小林", VoicePrompt: "明亮"},
		{ID: "two", Name: "小江", VoiceID: "custom", AuditionLine: "试试。"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(dataRoot(), "auditions")
	if err = os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	for i, c := range k.Characters {
		f := legacyAudition(c)
		if err = os.WriteFile(filepath.Join(dir, f.File), bytes.Repeat([]byte{0xff, 0xfb, 0x90, 0x00}, 400), 0644); err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest("GET", "/", nil)
		req.SetPathValue("id", k.ID)
		req.SetPathValue("charId", c.ID)
		if _, err = s.lastCharacterAudition(nil, req); err != nil {
			t.Fatal(err)
		}
		k.Characters[i].AuditionLine = "改了台词"
		if _, err = s.saveAssetKitDocUnlocked(k); err != nil {
			t.Fatal(err)
		}
		res, err := s.lastCharacterAudition(nil, req)
		if err != nil || res.(map[string]any)["text"] != f.Text {
			t.Fatal(res, err)
		}
	}
}
