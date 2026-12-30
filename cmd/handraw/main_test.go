package main

import (
	"context"
	"reflect"
	"testing"
	"time"
)

func TestIsExpectedJobBusinessError(t *testing.T) {
	expected := []string{
		"接口返回 400：非常抱歉，该提示可能违反了关于与第三方内容相似性的防护限制。如果你认为此判断有误，请重试或修改提示语。",
		"余额不足，请充值",
		"Request rejected by safety content policy",
		"context canceled",
	}
	for _, msg := range expected {
		if !isExpectedJobBusinessError(msg) {
			t.Errorf("expected business/policy error to be ignored, got false for %q", msg)
		}
	}
	technical := []string{
		"接口返回 502：Bad Gateway",
		"dial tcp: i/o timeout",
		"unexpected EOF",
	}
	for _, msg := range technical {
		if isExpectedJobBusinessError(msg) {
			t.Errorf("expected technical error to be reported, got true for %q", msg)
		}
	}
}

func TestBackendCloserCancelsCtxFirstAndBoundsTelemetryFlush(t *testing.T) {
	var order []string
	var flushBudget time.Duration

	closeFn := newBackendCloser(
		func() { order = append(order, "cancel") },
		func() { order = append(order, "applyUpdate") },
		func(ctx context.Context) {
			order = append(order, "flushTelemetry")
			deadline, ok := ctx.Deadline()
			if !ok {
				t.Fatal("expected telemetry flush context to have a deadline")
			}
			flushBudget = time.Until(deadline)
		},
		func() { order = append(order, "stopDSH") },
		func() { order = append(order, "closeDB") },
		func() { order = append(order, "releaseLock") },
	)

	closeFn()
	closeFn() // idempotent

	wantOrder := []string{"cancel", "applyUpdate", "flushTelemetry", "stopDSH", "closeDB", "releaseLock"}
	if !reflect.DeepEqual(order, wantOrder) {
		t.Fatalf("shutdown order = %v, want %v", order, wantOrder)
	}
	if flushBudget <= 0 || flushBudget > shutdownTelemetryFlushTimeout+50*time.Millisecond {
		t.Fatalf("telemetry flush budget = %v, want <= %v", flushBudget, shutdownTelemetryFlushTimeout)
	}
}
