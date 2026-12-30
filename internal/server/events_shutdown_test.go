package server

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestServerShutdownClosesOpenSSEPromptly(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	srv := New("0.7.7-test")
	addr, err := srv.Listen(ctx, 0)
	if err != nil {
		t.Fatalf("Listen failed: %v", err)
	}

	req, err := http.NewRequest("GET", addr+"/api/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Handraw-Token", srv.Token)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("open SSE failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("SSE status = %d, want 200", resp.StatusCode)
	}

	reader := bufio.NewReader(resp.Body)
	line, err := reader.ReadString('\n')
	if err != nil {
		t.Fatalf("failed reading initial SSE handshake: %v", err)
	}
	if !strings.Contains(line, "hello") {
		t.Fatalf("unexpected initial SSE line: %q", line)
	}

	streamClosed := make(chan error, 1)
	go func() {
		_, rerr := io.Copy(io.Discard, reader)
		streamClosed <- rerr
	}()

	start := time.Now()
	cancel()

	select {
	case <-streamClosed:
		if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
			t.Fatalf("SSE stream took too long to close on shutdown: %v", elapsed)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("SSE client stayed open after server ctx cancel")
	}

	select {
	case <-srv.shutdownDone:
		if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
			t.Fatalf("http.Server.Shutdown took too long with open SSE client: %v", elapsed)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("http.Server.Shutdown did not complete promptly after ctx cancel")
	}
}
