package dshbridge

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/plugins"
)

func TestBridgeLifecycleRoutesAndHandrawHostBridge(t *testing.T) {
	nodePath, _ := DetectNode()
	if nodePath == "" {
		t.Skip("node not installed in test environment")
	}

	// Mock Go host server verifying X-Handraw-Token and serving galleries + models.
	const tok = "test-host-token"
	var registeredGallery string
	mockHost := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Handraw-Token") != tok {
			http.Error(w, "unauthorized", 401)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "GET" && r.URL.Path == "/api/galleries":
			_, _ = w.Write([]byte(`{"galleries":[{"id":"styles","name":"画风"},{"id":"hairstyles","name":"发型"}]}`))
		case r.Method == "POST" && r.URL.Path == "/api/host/galleries/register":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			registeredGallery, _ = body["id"].(string)
			_, _ = w.Write([]byte(`{"ok":true}`))
		case r.Method == "GET" && r.URL.Path == "/api/host/models":
			_, _ = w.Write([]byte(`{"defaultTextModel":"p1:demo-llm","text":[{"ref":"p1:demo-llm","label":"Demo LLM"}]}`))
		case r.Method == "POST" && r.URL.Path == "/api/host/models/chat":
			_, _ = w.Write([]byte(`{"content":"来自宿主模型的回复"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockHost.Close()

	// Create a synthetic DSH plugin exercising connection.fetch, webServer, llm, and ctx.get('handraw').
	plugDir := t.TempDir()
	hostJS := `
export function apply(ctx) {
  ctx.effect(() => ctx.connection.fetch.register({
    path: '/api/demo.inspect',
    methods: ['GET'],
    async fetch() {
      const hr = ctx.get('handraw');
      const gals = await hr.galleries.list();
      await hr.galleries.register({ id: 'dsh-poses', name: 'DSH姿势', items: [] });
      const llm = ctx.get('llm');
      const sel = ctx.get('agentDefaultModel').currentSelection();
      const call = await llm.prepareCall({ provider: sel.provider, model: sel.model });
      let reply = '';
      for await (const chunk of call.stream({ messages: [{ role: 'user', content: 'hi' }] })) {
        if (chunk.type === 'text-delta') reply += chunk.text;
      }
      return Response.json({ galleries: gals.map(g => g.id), reply, model: sel.model });
    }
  }));
  ctx.effect(() => ctx.connection.fetch.register({
    path: '/api/demo.hold',
    methods: ['POST'],
    async fetch(request) {
      const text = await request.text();
      await new Promise((resolve) => setTimeout(resolve, 400));
      return Response.json({ aborted: request.signal.aborted, text });
    }
  }));
  ctx.effect(() => ctx.webServer.register({
    kind: 'prefix',
    path: '/demo-desk',
    handler(req, res) {
      res.writeHead(200, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify({ path: req.url, admitted: ctx.connection.admit(req, res) }));
    }
  }));
}
`
	if err := os.WriteFile(filepath.Join(plugDir, "host.js"), []byte(hostJS), 0o644); err != nil {
		t.Fatal(err)
	}

	mgr := New(t.TempDir())
	defer mgr.Stop()
	mgr.SetHostEndpoint(mockHost.URL, tok)

	// 1. Zero overhead when no DSH plugins are enabled.
	if err := mgr.Sync(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if mgr.Status().Running {
		t.Fatal("sidecar should not run when no DSH plugins are enabled")
	}

	// 2. Enable our DSH plugin.
	comm := plugins.Community{
		ID:      "dsh-demo",
		Kind:    "dsh",
		Name:    "Demo DSH",
		Dir:     plugDir,
		Enabled: true,
		DSH: &plugins.DSHMeta{
			PackageName: "dsh-demo",
			HostEntry:   "host.js",
			Compat:      "full",
		},
	}
	if err := mgr.Sync(context.Background(), []plugins.Community{comm}); err != nil {
		t.Fatalf("Sync failed: %v", err)
	}
	st := mgr.Status()
	if !st.Running || !mgr.MatchRoute("/api/demo.inspect") || !mgr.MatchRoute("/demo-desk/state") {
		t.Fatalf("unexpected bridge status: %+v", st)
	}

	// 3. Invoke exact connection.fetch route via ReverseProxy.
	rr := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "http://127.0.0.1/api/demo.inspect", nil)
	mgr.ServeHTTP(rr, req)
	body, _ := io.ReadAll(rr.Result().Body)
	if rr.Code != 200 {
		t.Fatalf("exact route returned %d: %s", rr.Code, string(body))
	}
	sBody := string(body)
	if !strings.Contains(sBody, "hairstyles") || !strings.Contains(sBody, "来自宿主模型的回复") || registeredGallery != "dsh-poses" {
		t.Fatalf("unexpected exact route body=%s registeredGallery=%q", sBody, registeredGallery)
	}

	// 3b. A POST must keep running after the body is read. Treating request
	// "close" as cancellation aborts planning (499) and generation (502).
	rrHold := httptest.NewRecorder()
	reqHold := httptest.NewRequest("POST", "http://127.0.0.1/api/demo.hold", strings.NewReader(`{"theme":"雨夜"}`))
	reqHold.Header.Set("Content-Type", "application/json")
	mgr.ServeHTTP(rrHold, reqHold)
	holdBody, _ := io.ReadAll(rrHold.Result().Body)
	if rrHold.Code != 200 || !strings.Contains(string(holdBody), `"aborted":false`) || !strings.Contains(string(holdBody), "雨夜") {
		t.Fatalf("held POST was cancelled early: %d %s", rrHold.Code, string(holdBody))
	}

	// 4. Invoke webServer prefix route.
	rr2 := httptest.NewRecorder()
	req2 := httptest.NewRequest("GET", "http://127.0.0.1/demo-desk/state?x=1", nil)
	mgr.ServeHTTP(rr2, req2)
	if rr2.Code != 200 || !strings.Contains(rr2.Body.String(), `"admitted":true`) {
		t.Fatalf("prefix route failed: %d %s", rr2.Code, rr2.Body.String())
	}

	// 5. Disable all DSH plugins -> sidecar stops automatically.
	if err := mgr.Sync(context.Background(), []plugins.Community{}); err != nil {
		t.Fatal(err)
	}
	if mgr.Status().Running {
		t.Fatal("sidecar should stop when all DSH plugins are disabled")
	}
}

func isProcessAlive(nodePath string, pid int) bool {
	if pid <= 0 {
		return false
	}
	cmd := exec.Command(nodePath, "-e", "try { process.kill("+strconv.Itoa(pid)+", 0); process.exit(0); } catch { process.exit(1); }")
	hideWindow(cmd)
	return cmd.Run() == nil
}

func waitForFile(t *testing.T, path string, timeout time.Duration) string {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		b, err := os.ReadFile(path)
		if err == nil && strings.TrimSpace(string(b)) != "" {
			return strings.TrimSpace(string(b))
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s: %v", path, err)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func TestBridgeStopReapsChildProcessTreeAndNoDoubleWaitRace(t *testing.T) {
	nodePath, _ := DetectNode()
	if nodePath == "" {
		t.Skip("node not installed in test environment")
	}

	plugDir := t.TempDir()
	lockFile := filepath.Join(plugDir, "venv-held.lock")
	pidFile := filepath.Join(plugDir, "child.pid")
	childScript := `
import fs from 'node:fs';
const fd = fs.openSync(process.argv[2], 'w');
fs.writeSync(fd, 'locked');
fs.writeFileSync(process.argv[3], String(process.pid));
setInterval(() => {}, 1000);
`
	if err := os.WriteFile(filepath.Join(plugDir, "child.mjs"), []byte(childScript), 0o644); err != nil {
		t.Fatal(err)
	}
	// Plugin spawns a long-lived child process holding an open handle inside plugDir
	// and intentionally hangs during dispose so stopLocked() must force-reap the tree.
	hostJS := `
import { spawn } from 'node:child_process';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
const dir = fileURLToPath(new URL('.', import.meta.url));
export function apply(ctx) {
  spawn(process.execPath, [join(dir, 'child.mjs'), join(dir, 'venv-held.lock'), join(dir, 'child.pid')], {
    stdio: 'ignore',
  });
  ctx.on('dispose', () => new Promise(() => {}));
  ctx.effect(() => ctx.connection.fetch.register({
    path: '/api/hung.ping',
    methods: ['GET'],
    fetch() { return Response.json({ ok: true }); }
  }));
}
`
	if err := os.WriteFile(filepath.Join(plugDir, "host.js"), []byte(hostJS), 0o644); err != nil {
		t.Fatal(err)
	}

	mgr := New(t.TempDir())
	mgr.stopTimeout = 450 * time.Millisecond
	defer mgr.Stop()

	comm := plugins.Community{
		ID:      "dsh-hung-child",
		Kind:    "dsh",
		Name:    "Hung Child",
		Dir:     plugDir,
		Enabled: true,
		DSH: &plugins.DSHMeta{
			PackageName: "dsh-hung-child",
			HostEntry:   "host.js",
			Compat:      "full",
		},
	}
	if err := mgr.Sync(context.Background(), []plugins.Community{comm}); err != nil {
		t.Fatalf("Sync failed: %v", err)
	}

	pidStr := waitForFile(t, pidFile, 5*time.Second)
	childPID, err := strconv.Atoi(pidStr)
	if err != nil || childPID <= 0 {
		t.Fatalf("invalid child pid %q: %v", pidStr, err)
	}
	if !isProcessAlive(nodePath, childPID) {
		t.Fatalf("expected child process %d to be alive before stop", childPID)
	}

	// Concurrent Stop + Sync(empty) exercises locking and verifies zero double-Wait race.
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_ = mgr.Sync(context.Background(), nil)
	}()
	go func() {
		defer wg.Done()
		mgr.Stop()
	}()
	wg.Wait()

	if mgr.Status().Running {
		t.Fatal("expected sidecar to be stopped")
	}

	// Child process must be reaped shortly after Stop returns.
	deadline := time.Now().Add(3 * time.Second)
	for isProcessAlive(nodePath, childPID) {
		if time.Now().After(deadline) {
			t.Fatalf("child process %d survived sidecar stop", childPID)
		}
		time.Sleep(50 * time.Millisecond)
	}

	// File previously locked by child must now be removable.
	if err := os.Remove(lockFile); err != nil && !os.IsNotExist(err) {
		t.Fatalf("failed to remove previously locked file: %v", err)
	}
}

func TestBridgeGracefulDisposeRunsBeforeStop(t *testing.T) {
	nodePath, _ := DetectNode()
	if nodePath == "" {
		t.Skip("node not installed in test environment")
	}

	plugDir := t.TempDir()
	markerDir := t.TempDir()
	markerFile := filepath.Join(markerDir, "disposed.txt")
	markerJSON, _ := json.Marshal(markerFile)

	hostJS := `
import fs from 'node:fs';
export function apply(ctx) {
  ctx.on('dispose', async () => {
    await new Promise((r) => setTimeout(r, 80));
    fs.writeFileSync(` + string(markerJSON) + `, 'disposed-ok');
  });
  ctx.effect(() => ctx.connection.fetch.register({
    path: '/api/graceful.ping',
    methods: ['GET'],
    fetch() { return Response.json({ ok: true }); }
  }));
}
`
	if err := os.WriteFile(filepath.Join(plugDir, "host.js"), []byte(hostJS), 0o644); err != nil {
		t.Fatal(err)
	}

	mgr := New(t.TempDir())
	defer mgr.Stop()

	comm := plugins.Community{
		ID:      "dsh-graceful",
		Kind:    "dsh",
		Name:    "Graceful Dispose",
		Dir:     plugDir,
		Enabled: true,
		DSH: &plugins.DSHMeta{
			PackageName: "dsh-graceful",
			HostEntry:   "host.js",
			Compat:      "full",
		},
	}
	if err := mgr.Sync(context.Background(), []plugins.Community{comm}); err != nil {
		t.Fatalf("Sync failed: %v", err)
	}
	if err := mgr.Sync(context.Background(), nil); err != nil {
		t.Fatalf("Sync(empty) failed: %v", err)
	}
	if mgr.Status().Running {
		t.Fatal("sidecar should be stopped after Sync(empty)")
	}
	got, err := os.ReadFile(markerFile)
	if err != nil || string(got) != "disposed-ok" {
		t.Fatalf("expected graceful dispose marker, got %q err=%v", string(got), err)
	}
}

func TestBridgeStopWithTimeoutWhenMutexBusy(t *testing.T) {
	mgr := &Manager{
		runtimeDir:  t.TempDir(),
		exactRoutes: map[string]bool{},
	}
	startCancel := make(chan struct{})
	mgr.fastMu.Lock()
	mgr.startCancel = startCancel
	mgr.fastMu.Unlock()

	// Hold m.mu to simulate an in-flight slow Sync/ensureRunningLocked.
	mgr.mu.Lock()
	defer mgr.mu.Unlock()

	start := time.Now()
	mgr.StopWithTimeout(240 * time.Millisecond)
	elapsed := time.Since(start)

	if elapsed > 450*time.Millisecond {
		t.Fatalf("StopWithTimeout blocked too long when mutex was busy: %v", elapsed)
	}
	select {
	case <-startCancel:
	default:
		t.Fatal("expected StopWithTimeout to cancel in-flight start immediately")
	}
}

func TestBridgeStopWithTimeoutBoundsHungSidecar(t *testing.T) {
	nodePath, _ := DetectNode()
	if nodePath == "" {
		t.Skip("node not installed in test environment")
	}

	plugDir := t.TempDir()
	hostJS := `
export function apply(ctx) {
  ctx.on('dispose', () => new Promise(() => {}));
  ctx.effect(() => ctx.connection.fetch.register({
    path: '/api/faststop.ping',
    methods: ['GET'],
    fetch() { return Response.json({ ok: true }); }
  }));
}
`
	if err := os.WriteFile(filepath.Join(plugDir, "host.js"), []byte(hostJS), 0o644); err != nil {
		t.Fatal(err)
	}

	mgr := New(t.TempDir())
	defer mgr.Stop()

	comm := plugins.Community{
		ID:      "dsh-faststop",
		Kind:    "dsh",
		Name:    "Fast Stop",
		Dir:     plugDir,
		Enabled: true,
		DSH: &plugins.DSHMeta{
			PackageName: "dsh-faststop",
			HostEntry:   "host.js",
			Compat:      "full",
		},
	}
	if err := mgr.Sync(context.Background(), []plugins.Community{comm}); err != nil {
		t.Fatalf("Sync failed: %v", err)
	}
	if !mgr.Status().Running {
		t.Fatal("expected sidecar to be running")
	}

	start := time.Now()
	mgr.StopWithTimeout(500 * time.Millisecond)
	elapsed := time.Since(start)

	if elapsed > 800*time.Millisecond {
		t.Fatalf("StopWithTimeout exceeded shutdown budget: %v", elapsed)
	}
	if mgr.Status().Running {
		t.Fatal("expected sidecar to be stopped after StopWithTimeout")
	}
}
