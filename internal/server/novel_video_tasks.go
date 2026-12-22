package server

import (
	"context"
	"net/http"
	"sync"
)

type videoTaskKey struct{ BatchID, TopicID string }
type videoTaskState struct {
	BatchID  string `json:"batchId"`
	TopicID  string `json:"topicId"`
	TaskID   string `json:"taskId"`
	Stage    string `json:"stage"`
	Pct      int    `json:"pct"`
	Stopping bool   `json:"stopping"`
}
type episodeTask struct {
	videoTaskState
	cancel   context.CancelFunc
	terminal map[string]any
}
type videoTasks struct {
	sync.Mutex
	running map[videoTaskKey]*episodeTask
}

// Ownership lasts until the worker has actually unwound (including ffmpeg).
// A delayed stop for an earlier take must never cancel its replacement.
func (s *Server) beginVideoTask(parent context.Context, batch, topic, stage string) (context.Context, func(), error) {
	if batch == "" || topic == "" {
		return nil, nil, bad("缺少分集信息，请重新打开工作流")
	}
	key := videoTaskKey{batch, topic}
	reg := &s.videoTasks
	reg.Lock()
	if reg.running[key] != nil {
		reg.Unlock()
		return nil, nil, bad("本集已有任务在运行，请先停止或等待完成")
	}
	if reg.running == nil {
		reg.running = make(map[videoTaskKey]*episodeTask)
	}
	ctx, cancel := context.WithCancel(parent)
	t := &episodeTask{videoTaskState: videoTaskState{BatchID: batch, TopicID: topic, TaskID: newShortID(), Stage: stage, Pct: 1}, cancel: cancel}
	reg.running[key] = t
	initial := t.videoTaskState
	reg.Unlock()
	s.events.send("novel_video_progress", initial)
	finish := func() {
		reg.Lock()
		delete(reg.running, key)
		d := t.terminal
		if d == nil {
			d = map[string]any{"batchId": batch, "topicId": topic, "done": true}
		}
		d["taskId"] = t.TaskID
		d["stopped"] = ctx.Err() != nil
		reg.Unlock()
		cancel()
		s.events.send("novel_video_progress", d)
	}
	return context.WithValue(ctx, videoTaskKey{}, key), finish, nil
}

// Intermediate audio stages can report 100% before video encoding starts.
func (reg *videoTasks) progress(data any) bool {
	d, ok := data.(map[string]any)
	if !ok {
		return true
	}
	batch, _ := d["batchId"].(string)
	topic, _ := d["topicId"].(string)
	reg.Lock()
	defer reg.Unlock()
	t := reg.running[videoTaskKey{batch, topic}]
	if t == nil {
		return true
	}
	if d["done"] == true {
		t.terminal = d
		return false
	}
	d["taskId"] = t.TaskID
	if stage, ok := d["stage"].(string); ok {
		t.Stage = stage
	}
	if pct, ok := d["pct"].(int); ok && pct < 100 {
		t.Pct = pct
	}
	return true
}

func (s *Server) canvasVideoTasks(_ http.ResponseWriter, r *http.Request) (any, error) {
	reg := &s.videoTasks
	reg.Lock()
	defer reg.Unlock()
	tasks := []videoTaskState{}
	batchID := r.URL.Query().Get("batchId")
	for k, t := range reg.running {
		if k.BatchID == batchID {
			tasks = append(tasks, t.videoTaskState)
		}
	}
	return map[string]any{"tasks": tasks}, nil
}

func (s *Server) canvasStopVideoTask(_ http.ResponseWriter, r *http.Request) (any, error) {
	var req struct{ BatchID, TopicID, TaskID string }
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	reg := &s.videoTasks
	reg.Lock()
	t := reg.running[videoTaskKey{req.BatchID, req.TopicID}]
	if t == nil || t.TaskID != req.TaskID {
		reg.Unlock()
		return map[string]bool{"stopping": false}, nil
	}
	t.Stopping = true
	reg.Unlock()
	t.cancel()
	return map[string]bool{"stopping": true}, nil
}

// Persisted progress is advisory. Only a live worker owns a running state.
func (reg *videoTasks) recoverInterrupted(b *XHSBatchDoc) {
	reg.Lock()
	defer reg.Unlock()
	for i := range b.Items {
		it := &b.Items[i]
		switch it.VideoStatus {
		case "rendering", "planning", "tts":
			if reg.running[videoTaskKey{b.ID, it.ID}] == nil {
				it.VideoStatus = ""
				if it.VideoPath != "" {
					it.VideoStatus = "done"
				}
				it.VideoError = "上次合成已中断，可以重新合成"
			}
		}
	}
}
