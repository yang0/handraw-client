package viral

import (
	"path/filepath"
	"testing"

	"github.com/yang0/handraw-client/internal/store"
)

func TestRadarCancelSyncDequeuesAndResetsStatus(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "test.sqlite"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	var events []string
	svc := NewRadarService(db, nil, nil, nil, func(name string, payload any) {
		if m, ok := payload.(map[string]any); ok {
			if act, _ := m["action"].(string); act != "" {
				events = append(events, act)
			}
		}
	})

	accNew := RadarAccount{
		ID:       "ra_new",
		Platform: "xiaohongshu",
		Engine:   RadarEngineExtension,
		Name:     "oye",
		Enabled:  true,
		Status:   RadarStatusQueued,
	}
	accPrev := RadarAccount{
		ID:            "ra_prev",
		Platform:      "douyin",
		Engine:        RadarEngineExtension,
		Name:          "prev",
		Enabled:       true,
		Status:        RadarStatusSyncing,
		LastCheckedAt: "2026-12-20T00:00:00Z",
	}
	if err := svc.saveAccount(&accNew); err != nil {
		t.Fatalf("save accNew: %v", err)
	}
	if err := svc.saveAccount(&accPrev); err != nil {
		t.Fatalf("save accPrev: %v", err)
	}
	svc.QueueExtensionSync(accNew.ID)
	svc.QueueExtensionSync(accPrev.ID)
	svc.setSyncStage(accNew.ID, "queued", "已入队", 18, 0)
	svc.setSyncStage(accPrev.ID, "connecting", "抓取中", 45, 0)

	// Cancel only ra_new first.
	if n := svc.CancelSync([]string{accNew.ID}); n != 1 {
		t.Fatalf("expected 1 canceled, got %d", n)
	}
	gotNew, err := svc.GetAccount(accNew.ID)
	if err != nil {
		t.Fatalf("get ra_new: %v", err)
	}
	if gotNew.Status != RadarStatusIdle || gotNew.Progress != 0 || gotNew.Stage != "" {
		t.Fatalf("expected ra_new reset to idle, got %+v", gotNew)
	}
	gotPrev, err := svc.GetAccount(accPrev.ID)
	if err != nil {
		t.Fatalf("get ra_prev: %v", err)
	}
	if gotPrev.Status != RadarStatusSyncing {
		t.Fatalf("expected ra_prev untouched, got %+v", gotPrev)
	}

	// Cancel all remaining.
	if n := svc.CancelSync(nil); n != 1 {
		t.Fatalf("expected 1 remaining canceled, got %d", n)
	}
	gotPrev, _ = svc.GetAccount(accPrev.ID)
	if gotPrev.Status != RadarStatusOK {
		t.Fatalf("expected ra_prev reset to ok (had LastCheckedAt), got %+v", gotPrev)
	}

	svc.mu.Lock()
	qLen := len(svc.priorityQueue)
	sLen := len(svc.syncStates)
	svc.mu.Unlock()
	if qLen != 0 || sLen != 0 {
		t.Fatalf("expected empty queue and syncStates, got queue=%d syncStates=%d", qLen, sLen)
	}
	foundEvent := false
	for _, ev := range events {
		if ev == "sync_canceled" {
			foundEvent = true
			break
		}
	}
	if !foundEvent {
		t.Fatalf("expected sync_canceled event emitted, got %v", events)
	}
}
