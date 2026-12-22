package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/store"
)

func TestVideoTaskStopAndRecovery(t *testing.T) {
	s, stop := setupTestServer(t, "")
	defer stop()
	h := s.Handler()
	b := XHSBatchDoc{ID: "series", Items: []BatchTopicItem{{ID: "one", VideoStatus: "rendering", VideoPath: "previous.mp4"}, {ID: "two", VideoStatus: "tts"}}}
	raw, _ := json.Marshal(b)
	if err := s.DB.PutDoc(&store.Doc{ID: b.ID, Kind: xhsBatchDocKind, Name: "series", Data: raw}); err != nil {
		t.Fatal(err)
	}
	read := func() *XHSBatchDoc {
		doc, err := s.xhsBatch().loadDoc(b.ID)
		if err != nil {
			t.Fatal(err)
		}
		return doc
	}
	tasks := func() []videoTaskState {
		w := doReq(t, h, s.Token, "GET", "/api/canvas/novel/video/tasks?batchId=series", nil)
		var result struct {
			Tasks []videoTaskState `json:"tasks"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || result.Tasks == nil {
			t.Fatal(w.Body.String())
		}
		return result.Tasks
	}
	ctx, finish, err := s.beginVideoTask(context.Background(), b.ID, "one", "准备")
	if err != nil {
		t.Fatal(err)
	}
	s.Emit("novel_video_progress", map[string]any{"batchId": b.ID, "topicId": "one", "pct": 14, "stage": "编排音效"})
	if got := read(); got.Items[0].VideoStatus != "rendering" || got.Items[1].VideoStatus == "tts" {
		t.Fatal("live and interrupted episodes confused")
	}
	list := tasks()
	if len(list) != 1 || list[0].Pct != 14 || list[0].Stage != "编排音效" {
		t.Fatalf("unexpected state: %+v", list)
	}
	cancel := func() {
		w := doReq(t, h, s.Token, "POST", "/api/canvas/novel/video/stop", list[0])
		if w.Code != 200 {
			t.Fatal(w.Body.String())
		}
	}
	cancel()
	if ctx.Err() == nil || !tasks()[0].Stopping {
		t.Fatal("worker not cancelled")
	}
	if _, _, e := s.beginVideoTask(context.Background(), b.ID, "one", "重复"); e == nil {
		t.Fatal("worker still unwinding")
	}
	finish()
	if got := read(); len(tasks()) != 0 || got.Items[0].VideoStatus != "done" || got.Items[0].VideoPath != "previous.mp4" {
		t.Fatal("original video lost or stale task")
	}
	next, done, err := s.beginVideoTask(context.Background(), b.ID, "one", "新任务")
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	if next.Err() != nil {
		t.Fatal("old stop request affected new task")
	}
	done()
	if len(tasks()) != 0 {
		t.Fatal("task without terminal progress stayed active")
	}
}

func TestVideoTaskStopCancelsActiveVoiceRequest(t *testing.T) {
	s, stop := setupTestServer(t, "")
	defer stop()
	t.Setenv("ARK_API_KEY", "local-fixture")
	started, cancelled := make(chan struct{}), make(chan struct{})
	release := make(chan struct{})
	voice := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		close(started)
		select {
		case <-r.Context().Done():
			close(cancelled)
		case <-release:
		}
	}))
	defer voice.Close()
	defer close(release)
	s.volcArkAudioEndpoint = voice.URL
	h := s.Handler()
	tl := NovelVideoTimeline{BatchID: "local", TopicID: "s1", ScoreDirection: "古琴", Config: NovelVideoConfig{AudioEngine: "seed_audio_1_5"},
		Shots: []NovelVideoShot{{SceneFoley: "风声", Beats: []NovelAudioBeat{{ID: "n1", SpeakerRole: "narrator", Text: "风吹过小桥。"}}}}}
	result := make(chan string, 1)
	go func() {
		rr := doReq(t, h, s.Token, "POST", "/api/canvas/novel/video/tts", map[string]any{"timeline": tl})
		result <- rr.Body.String()
	}()
	select {
	case <-started:
	case res := <-result:
		t.Fatal("unexpected early exit", res)
	case <-time.After(5 * time.Second):
		t.Fatal("no voice request")
	}
	rr := doReq(t, h, s.Token, "GET", "/api/canvas/novel/video/tasks?batchId=local", nil)
	var reply struct{ Tasks []videoTaskState }
	if json.Unmarshal(rr.Body.Bytes(), &reply) != nil || len(reply.Tasks) != 1 {
		t.Fatal(rr.Body.String())
	}
	doReq(t, h, s.Token, "POST", "/api/canvas/novel/video/stop", reply.Tasks[0])
	select {
	case <-cancelled:
	case <-time.After(5 * time.Second):
		t.Fatal("upstream voice request not cancelled")
	}
	select {
	case res := <-result:
		if !strings.Contains(res, "已停止") {
			t.Fatal(res)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("voice task did not return")
	}
	if got := doReq(t, h, s.Token, "GET", "/api/canvas/novel/video/tasks?batchId=local", nil); !strings.Contains(got.Body.String(), `"tasks":[]`) {
		t.Fatal(got.Body.String())
	}
}
