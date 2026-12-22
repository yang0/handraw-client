package server

import (
	"encoding/json"
	"testing"
)

func TestScriptMediaNarratorSettings(t *testing.T) {
	s, stop := setupTestServer(t, "")
	defer stop()
	b := &XHSBatchDoc{ID: "narrator", WorkflowKind: WorkflowKindNovelPromo,
		NovelBible: &NovelBible{NarratorMode: "character", NarratorCharacterID: "a", Characters: []NovelCharacter{{ID: "a", Name: "林遥", VoiceID: "first"}, {ID: "b", Name: "船夫", VoiceID: "second"}}},
		Items:      []BatchTopicItem{{ID: "ep", Enabled: true, Topic: "渡船", SourceExcerpt: soundScript, ImageCount: 2, PlanSlides: []BatchSlidePlan{{Index: 0}, {Index: 1}}}},
	}
	r := s.xhsBatch()
	r.mu.Lock()
	err := r.saveDocLocked(b)
	r.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	type response struct {
		Cast      []scriptCastMember
		Signature string
		Options   scriptMediaOptions
	}
	call := func(action string, options *scriptMediaOptions, success bool) response {
		t.Helper()
		rr := doReq(t, s.Handler(), s.Token, "POST", "/api/canvas/novel/video/script-media", map[string]any{"batchId": b.ID, "topicId": "ep", "action": action, "options": options})
		if (rr.Code == 200) != success {
			t.Fatal(rr.Code, rr.Body.String())
		}
		var got response
		if success && (json.Unmarshal(rr.Body.Bytes(), &got) != nil || len(got.Cast) != 3) {
			t.Fatal(rr.Body.String())
		}
		return got
	}
	initial := call("inspect", nil, true)
	call("configure", &scriptMediaOptions{Narrator: "custom", NarratorPrompt: "  "}, false)
	const prompt = "沉稳的成年女声，讲述往事"
	custom := call("configure", &scriptMediaOptions{Narrator: "custom", NarratorPrompt: prompt, Speed: 1.2}, true)
	saved := call("inspect", nil, true)
	if custom.Signature == initial.Signature || saved.Signature != custom.Signature || saved.Options.NarratorPrompt != prompt || saved.Options.Speed != 1.2 || saved.Cast[0].Prompt != prompt || saved.Cast[0].Actor != "" || saved.Cast[0].Voice != "" || saved.Cast[0].Sample == "" {
		t.Fatalf("narrator settings not persisted %+v", saved)
	}
	for i := 1; i < len(saved.Cast); i++ {
		if saved.Cast[i] != initial.Cast[i] {
			t.Fatal("overrode dialogue")
		}
	}
	bound := call("configure", &scriptMediaOptions{Narrator: "character:b"}, true)
	if bound.Cast[0].Voice != bound.Cast[2].Voice || bound.Cast[0].Prompt != "" || bound.Cast[0].Name != "旁白 · 船夫" {
		t.Fatal(bound)
	}
	if restored := call("configure", &scriptMediaOptions{Narrator: "auto"}, true); restored.Signature != initial.Signature {
		t.Fatal("changing back to auto lost existing binding")
	}
}
