package server

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yang0/handraw-client/internal/settings"
)

func TestAssetVoiceEvidence(t *testing.T) {
	v := newVoiceEvidence([]NovelCharacter{
		{ID: "a", Name: "安妤", Aliases: []string{"公主", "殿下"}},
		{ID: "b", Name: "任雁行", Aliases: []string{"小任"}},
		{ID: "c", Name: "光霁", Aliases: []string{"殿下"}},
	})
	v.read("安妤（我；十二岁）\n[画面] 光霁喊道：“跑！”\n[旁白] 光霁：今夜无月。\n[SFX] 光霁：咚。\n我：住手！\n[对白] 小任（低声）：公主，快走。\n殿下：不明身份\n---HANDOFF---\n光霁：不应解析")
	v.read("大光霁道：“别认错人。”\n任雁行低声说：“我守着光霁。”\n公主：等一下。\n“快走！”安妤喊道。")
	if len(v.samples["a"]) != 3 || len(v.samples["b"]) != 2 || len(v.samples["c"]) != 0 {
		t.Fatal(v.samples)
	}
	for _, c := range []NovelCharacter{{VoiceID: "custom"}, {VoicePrompt: "手工"}} {
		if fillCharacterVoice(&c, "自动") {
			t.Fatal("overwrote an existing voice")
		}
	}
}

func TestAssetVoiceWand(t *testing.T) {
	s, cancel := setupMockAssetArchitectServer(t, func(call int32, body string) string {
		if !strings.Contains(body, "渡船人") || !strings.Contains(body, "低沉") || !strings.Contains(body, "克制些") {
			t.Error("missing profile or direction")
		}
		if strings.Contains(body, "岸边等我") != (call == 1) || strings.Contains(body, "private-id") {
			t.Error("wrong context scope")
		}
		if call == 3 {
			return `{"voicePrompt":""}`
		}
		return `{"voicePrompt":"沉静，尾音收短。"}`
	})
	defer cancel()
	s.EnsureAssetKitsMigrated()
	kit, err := s.saveAssetKitDocUnlocked(&AssetKit{Name: "渡船", Characters: []NovelCharacter{{ID: "a", Name: "林遥", RoleTag: "渡船人", VoicePrompt: "低沉", Looks: []NovelCharacterLook{{ID: "l", Label: "白衣", VoiceID: "private-id"}}}}})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err = saveNovelStudioManifest(dir, &NovelStudioManifest{Title: "渡船", AssetKitID: kit.ID}); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(dir, novelStudioOriginalsDir, "第一卷")
	if err = os.MkdirAll(root, 0755); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, "001.md"), []byte("林遥说道：“去岸边等我。”"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err = settings.Update(func(st *settings.Settings) error { st.NovelProjectDir = dir; return nil }); err != nil {
		t.Fatal(err)
	}
	h := s.Handler()
	for i := 0; i < 3; i++ {
		rr := doReq(t, h, s.Token, "POST", "/api/asset-kits/"+kit.ID+"/voice-design", map[string]any{"characterId": "a", "lookId": "l", "hint": "克制些", "modelRef": "mockarch:txt-1", "useNovelContext": i == 0})
		if i == 2 {
			if rr.Code != 400 {
				t.Fatal(rr.Code, rr.Body.String())
			}
			continue
		}
		var res struct {
			VoicePrompt     string
			ReferencedNovel bool
		}
		if rr.Code != 200 || json.Unmarshal(rr.Body.Bytes(), &res) != nil || res.VoicePrompt != "沉静，尾音收短。" || res.ReferencedNovel != (i == 0) {
			t.Fatal(rr.Body.String())
		}
	}
	saved, err := s.loadAssetKitDocUnlocked(kit.ID)
	if err != nil || saved.Characters[0].VoicePrompt != "低沉" {
		t.Fatal("preview mutated kit")
	}
}

func TestAssetVoiceScanAndImport(t *testing.T) {
	var calls atomic.Int32
	s, cancel := setupMockAssetArchitectServer(t, func(_ int32, body string) string {
		calls.Add(1)
		var req struct {
			Messages []struct{ Role, Content string }
		}
		if err := json.Unmarshal([]byte(body), &req); err != nil {
			t.Error(err)
			return "{}"
		}
		var inputs []designCharInput
		for _, msg := range req.Messages {
			if msg.Role != "user" {
				continue
			}
			if i := strings.Index(msg.Content, "[{"); i >= 0 {
				if err := json.Unmarshal([]byte(msg.Content[i:]), &inputs); err != nil {
					t.Error(err)
				}
			}
		}
		var outputs []designCharOut
		for _, in := range inputs {
			if (len(in.DialogueSamples) > 0) != (in.Name == "安妤") {
				t.Errorf("incorrect attribution %+v", in)
			}
			outputs = append(outputs, designCharOut{ID: in.ID, Name: in.Name, VoicePrompt: "音色" + in.Name, BaseFeatures: "短发", Appearance: strings.Repeat("古代青衣黑发", 8)})
		}
		b, _ := json.Marshal(designBatchOutput{Characters: outputs})
		return string(b)
	})
	defer cancel()
	s.EnsureAssetKitsMigrated()
	kit, err := s.saveAssetKitDocUnlocked(&AssetKit{Name: "宫门", Characters: []NovelCharacter{{ID: "old", Name: "任雁行", VoiceID: "user-speaker"}}})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	m := &NovelStudioManifest{Title: "宫门", ActiveAdaptation: "推文", AssetKitID: kit.ID}
	if err := saveNovelStudioManifest(dir, m); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(dir, novelStudioAdaptationsDir, m.ActiveAdaptation)
	if err := os.MkdirAll(root, 0755); err != nil {
		t.Fatal(err)
	}
	const text = "[旁白] 光霁躲在屏风后。\n安妤：光霁，快走！\n任雁行：我来守门。"
	if err := os.WriteFile(filepath.Join(root, "a.md"), []byte(text), 0644); err != nil {
		t.Fatal(err)
	}
	node := NovelStudioChapterNode{Key: "a", Title: "宫门", HasAdaptation: true, AdaptationPath: "a.md"}
	key := buildScanWindowCacheKey("adaptation_first", "", []scanChapterInput{{Key: node.Key, Title: node.Title, Text: text}})
	saveNovelScanCache(dir, map[string]scanExtractWindowResult{key: {Characters: []scanExtractEntity{{Name: "安妤", Scope: "core"}, {Name: "光霁", Scope: "core"}, {Name: "任雁行", Scope: "core"}}}})
	job := &novelAssetScanJob{Status: "running"}
	s.runTwoPhaseAssetScan(context.Background(), twoPhaseScanParams{projAbs: dir, manifest: m, existingKit: kit, designModel: "mockarch:txt-1", adaptation: m.ActiveAdaptation, initEra: "古代", initWorld: "宫廷", textSource: "adaptation_first", job: job, windows: [][]NovelStudioChapterNode{{node}}, totalChs: 1})
	if job.Status != "done" || job.Report == nil || calls.Load() != 1 {
		t.Fatalf("unexpected scan: %d %+v", calls.Load(), job)
	}
	saved, err := s.loadAssetKitDocUnlocked(kit.ID)
	if err != nil || len(saved.Characters) != 3 {
		t.Fatal(err, saved)
	}
	for _, c := range saved.Characters {
		if c.VoicePrompt != map[string]string{"安妤": "音色安妤"}[c.Name] || c.VoiceID != map[string]string{"任雁行": "user-speaker"}[c.Name] {
			t.Fatalf("unexpected voice for %s: %s %s", c.Name, c.VoicePrompt, c.VoiceID)
		}
	}
}
