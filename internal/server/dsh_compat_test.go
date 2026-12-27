package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/dshbridge"
	"github.com/yang0/handraw-client/internal/settings"
)

func TestDSHPluginEndToEndInstallProxyAndGalleries(t *testing.T) {
	if p, _ := dshbridge.DetectNode(); p == "" {
		t.Skip("node not available")
	}

	srv, cancelJobs := setupTestServer(t, "")
	defer cancelJobs()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	addr, err := srv.Listen(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if srv.DSH != nil {
			srv.DSH.Stop()
		}
	})

	// Create a real local DSH plugin on disk.
	plugDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(plugDir, "package.json"), []byte(`{
		"name": "dsh-plugin-hair-demo",
		"version": "0.1.0",
		"type": "module",
		"exports": { ".": "./host.js", "./client": "./client.js" },
		"dsh": {
			"client": { "platform": "web", "inject": ["@deepseek-ai/dsh-client-ui-sidebar"] }
		}
	}`), 0o644)
	_ = os.WriteFile(filepath.Join(plugDir, "host.js"), []byte(`
export async function apply(ctx) {
  const hr = ctx.get('handraw');
  await hr.galleries.register({
    id: 'hairstyles',
    name: '发型',
    promptRole: 'hairstyle',
    items: [{ id: 'H-01', name: '双马尾', category: 'cute', traits: '双马尾手绘线条' }]
  });
  ctx.effect(() => ctx.connection.fetch.register({
    path: '/api/hair-demo.info',
    methods: ['GET'],
    async fetch() {
      const list = await hr.galleries.list();
      return Response.json({ ok: true, count: list.length, hasStyles: list.some(g => g.id === 'styles'), hasHair: list.some(g => g.id === 'hairstyles') });
    }
  }));
}
`), 0o644)
	_ = os.WriteFile(filepath.Join(plugDir, "client.js"), []byte(`
window.__ModuleLoader__.load({
  id: 'dsh-plugin-hair-demo',
  factory(require) {
    const React = require('react');
    return {
      apply(ctx) {
        ctx.slots.inject('main', () => ctx.slots.register({ name: 'main', key: 'hair-demo' }, () => React.createElement('div', null, 'Hair Demo OK')));
      }
    };
  }
});
`), 0o644)

	httpReq := func(method, path string, withAuth bool, body any) (*http.Response, string) {
		var r io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			r = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(method, addr+path, r)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if withAuth {
			req.Header.Set("X-Handraw-Token", srv.Token)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s %s failed: %v", method, path, err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp, string(b)
	}

	// 1. Install local DSH plugin via /api/plugins/install.
	resp, body := httpReq("POST", "/api/plugins/install", true, map[string]any{"source": plugDir})
	if resp.StatusCode != 200 || !strings.Contains(body, `"kind":"dsh"`) {
		t.Fatalf("install DSH plugin failed: %d %s", resp.StatusCode, body)
	}

	// Sidecar must still be off before enabling.
	if srv.DSH.Status().Running {
		t.Fatal("DSH sidecar should remain off while plugin is disabled")
	}

	// 2. Enable DSH plugin.
	resp, body = httpReq("PATCH", "/api/plugins/community:dsh-plugin-hair-demo", true, map[string]any{"enabled": true})
	if resp.StatusCode != 200 {
		t.Fatalf("enable DSH plugin failed: %d %s", resp.StatusCode, body)
	}
	if !srv.DSH.Status().Running {
		t.Fatalf("expected DSH sidecar to be running after enable: %+v", srv.DSH.Status())
	}

	// 3. Unauthenticated request to proxied DSH route MUST be rejected (403).
	resp, _ = httpReq("GET", "/api/hair-demo.info", false, nil)
	if resp.StatusCode != 403 {
		t.Fatalf("expected 403 for unauthenticated DSH route, got %d", resp.StatusCode)
	}

	// 4. Authenticated request to proxied DSH route succeeds and sees Host galleries!
	resp, body = httpReq("GET", "/api/hair-demo.info", true, nil)
	if resp.StatusCode != 200 || !strings.Contains(body, `"hasStyles":true`) || !strings.Contains(body, `"hasHair":true`) {
		t.Fatalf("proxied DSH route failed: %d %s", resp.StatusCode, body)
	}

	// 5. Client bundle is served cleanly.
	resp, body = httpReq("GET", "/files/dsh-client/dsh-plugin-hair-demo", true, nil)
	if resp.StatusCode != 200 || !strings.Contains(body, "__ModuleLoader__") {
		t.Fatalf("dsh-client bundle failed: %d %s", resp.StatusCode, body)
	}

	// 6. Disabling plugin stops sidecar and unregisters its gallery.
	resp, body = httpReq("PATCH", "/api/plugins/community:dsh-plugin-hair-demo", true, map[string]any{"enabled": false})
	if resp.StatusCode != 200 {
		t.Fatalf("disable DSH plugin failed: %d %s", resp.StatusCode, body)
	}
	if srv.DSH.Status().Running {
		t.Fatal("DSH sidecar should stop when last DSH plugin is disabled")
	}
	resp, _ = httpReq("GET", "/api/galleries/hairstyles/items", true, nil)
	if resp.StatusCode != 404 {
		t.Fatalf("expected DSH gallery to be unregistered on disable, got %d", resp.StatusCode)
	}
}

func TestDSHPluginRemoveDisposesStopsSidecarAndDeletesLockedDir(t *testing.T) {
	if p, _ := dshbridge.DetectNode(); p == "" {
		t.Skip("node not available")
	}

	srv, cancelJobs := setupTestServer(t, "")
	defer cancelJobs()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	addr, err := srv.Listen(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if srv.DSH != nil {
			srv.DSH.Stop()
		}
	})

	httpReq := func(method, path string, body any) (*http.Response, string) {
		var r io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			r = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(method, addr+path, r)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		req.Header.Set("X-Handraw-Token", srv.Token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s %s failed: %v", method, path, err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp, string(b)
	}

	// Install a copied (non-linked) DSH plugin directly into srv.Plugins.Dir so
	// DELETE /api/plugins/{id} deletes the actual folder locked by its child process.
	plugID := "dsh-plugin-lock-demo"
	plugDir := filepath.Join(srv.Plugins.Dir, plugID)
	if err := os.MkdirAll(plugDir, 0o755); err != nil {
		t.Fatal(err)
	}
	markerDir := t.TempDir()
	disposeMarker := filepath.Join(markerDir, "disposed.txt")
	disposeMarkerJSON, _ := json.Marshal(disposeMarker)

	_ = os.WriteFile(filepath.Join(plugDir, "package.json"), []byte(`{
		"name": "dsh-plugin-lock-demo",
		"version": "0.1.0",
		"type": "module",
		"exports": { ".": "./host.js", "./client": "./client.js" },
		"dsh": {
			"client": { "platform": "web", "inject": ["@deepseek-ai/dsh-client-ui-sidebar"] }
		}
	}`), 0o644)
	_ = os.WriteFile(filepath.Join(plugDir, "child.mjs"), []byte(`
import fs from 'node:fs';
const fd = fs.openSync(process.argv[2], 'w');
fs.writeSync(fd, 'held');
fs.writeFileSync(process.argv[3], String(process.pid));
setInterval(() => {}, 1000);
`), 0o644)
	_ = os.WriteFile(filepath.Join(plugDir, "host.js"), []byte(`
import { spawn } from 'node:child_process';
import fs from 'node:fs';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
const dir = fileURLToPath(new URL('.', import.meta.url));
export async function apply(ctx) {
  const hr = ctx.get('handraw');
  await hr.galleries.register({
    id: 'lock-poses',
    name: '锁定姿势',
    items: [{ id: 'P-1', name: '站姿' }]
  });
  const child = spawn(process.execPath, [join(dir, 'child.mjs'), join(dir, 'venv.lock'), join(dir, 'child.pid')], {
    stdio: 'ignore',
  });
  ctx.on('dispose', () => {
    try { child.kill(); } catch {}
    fs.writeFileSync(`+string(disposeMarkerJSON)+`, 'disposed');
  });
  ctx.effect(() => ctx.connection.fetch.register({
    path: '/api/lock-demo.ping',
    methods: ['GET'],
    fetch() { return Response.json({ ok: true }); }
  }));
}
`), 0o644)
	_ = os.WriteFile(filepath.Join(plugDir, "client.js"), []byte(`window.__ModuleLoader__.load({ id: 'dsh-plugin-lock-demo', factory() { return { apply() {} }; } });`), 0o644)

	// Enable the plugin and wait until its child process holds venv.lock inside plugDir.
	resp, body := httpReq("PATCH", "/api/plugins/community:"+plugID, map[string]any{"enabled": true})
	if resp.StatusCode != 200 {
		t.Fatalf("enable plugin failed: %d %s", resp.StatusCode, body)
	}
	if !srv.DSH.Status().Running {
		t.Fatal("expected DSH sidecar to be running")
	}
	pidFile := filepath.Join(plugDir, "child.pid")
	deadline := time.Now().Add(5 * time.Second)
	for {
		if b, err := os.ReadFile(pidFile); err == nil && strings.TrimSpace(string(b)) != "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("child process did not start and write %s", pidFile)
		}
		time.Sleep(25 * time.Millisecond)
	}

	// Uninstall directly while running (no manual disable step first).
	resp, body = httpReq("DELETE", "/api/plugins/"+plugID, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("DELETE running DSH plugin failed: %d %s", resp.StatusCode, body)
	}

	// Dispose must have executed before folder deletion.
	if b, err := os.ReadFile(disposeMarker); err != nil || string(b) != "disposed" {
		t.Fatalf("expected dispose marker before removal, got %q err=%v", string(b), err)
	}
	// Sidecar must be stopped, gallery unregistered, settings cleaned, and folder gone.
	if srv.DSH.Status().Running {
		t.Fatal("expected DSH sidecar to stop after removing last DSH plugin")
	}
	if _, ok := settings.Get().Plugins["community:"+plugID]; ok {
		t.Fatal("expected settings.Plugins entry to be deleted")
	}
	if _, err := os.Stat(plugDir); !os.IsNotExist(err) {
		t.Fatalf("expected plugin dir %s to be deleted, stat err=%v", plugDir, err)
	}
	resp, _ = httpReq("GET", "/api/galleries/lock-poses/items", nil)
	if resp.StatusCode != 404 {
		t.Fatalf("expected plugin gallery to be unregistered on remove, got %d", resp.StatusCode)
	}

	// Removing a nonexistent plugin returns 404, invalid ID returns 400.
	resp, _ = httpReq("DELETE", "/api/plugins/"+plugID, nil)
	if resp.StatusCode != 404 {
		t.Fatalf("expected 404 when removing already-deleted plugin, got %d", resp.StatusCode)
	}
	resp, _ = httpReq("DELETE", "/api/plugins/INVALID_ID", nil)
	if resp.StatusCode != 400 {
		t.Fatalf("expected 400 for invalid plugin id, got %d", resp.StatusCode)
	}
}

func TestDSHPluginRemoveMultiPluginUnloadsOnlyTarget(t *testing.T) {
	if p, _ := dshbridge.DetectNode(); p == "" {
		t.Skip("node not available")
	}

	srv, cancelJobs := setupTestServer(t, "")
	defer cancelJobs()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	addr, err := srv.Listen(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if srv.DSH != nil {
			srv.DSH.Stop()
		}
	})

	httpReq := func(method, path string, body any) (*http.Response, string) {
		var r io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			r = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(method, addr+path, r)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		req.Header.Set("X-Handraw-Token", srv.Token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s %s failed: %v", method, path, err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp, string(b)
	}

	markerDir := t.TempDir()
	writePlugin := func(id, route, marker string) string {
		dir := filepath.Join(srv.Plugins.Dir, id)
		_ = os.MkdirAll(dir, 0o755)
		markerJSON, _ := json.Marshal(marker)
		_ = os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{
			"name": "`+id+`",
			"version": "0.1.0",
			"type": "module",
			"exports": { ".": "./host.js", "./client": "./client.js" },
			"dsh": { "client": { "platform": "web", "inject": ["@deepseek-ai/dsh-client-ui-sidebar"] } }
		}`), 0o644)
		_ = os.WriteFile(filepath.Join(dir, "host.js"), []byte(`
import fs from 'node:fs';
export function apply(ctx) {
  ctx.on('dispose', () => fs.writeFileSync(`+string(markerJSON)+`, 'ok'));
  ctx.effect(() => ctx.connection.fetch.register({
    path: '`+route+`',
    methods: ['GET'],
    fetch() { return Response.json({ id: '`+id+`' }); }
  }));
}
`), 0o644)
		_ = os.WriteFile(filepath.Join(dir, "client.js"), []byte(`window.__ModuleLoader__.load({ id: '`+id+`', factory() { return { apply() {} }; } });`), 0o644)
		return dir
	}

	markerA := filepath.Join(markerDir, "a.disposed")
	markerB := filepath.Join(markerDir, "b.disposed")
	dirA := writePlugin("dsh-plug-a", "/api/plug-a.ping", markerA)
	dirB := writePlugin("dsh-plug-b", "/api/plug-b.ping", markerB)

	for _, id := range []string{"dsh-plug-a", "dsh-plug-b"} {
		resp, body := httpReq("PATCH", "/api/plugins/community:"+id, map[string]any{"enabled": true})
		if resp.StatusCode != 200 {
			t.Fatalf("enable %s failed: %d %s", id, resp.StatusCode, body)
		}
	}

	// Remove plug-a while plug-b remains enabled.
	resp, body := httpReq("DELETE", "/api/plugins/dsh-plug-a", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("remove plug-a failed: %d %s", resp.StatusCode, body)
	}
	if _, err := os.Stat(markerA); err != nil {
		t.Fatalf("expected plug-a dispose to run: %v", err)
	}
	if _, err := os.Stat(dirA); !os.IsNotExist(err) {
		t.Fatalf("expected plug-a dir deleted, err=%v", err)
	}
	if _, ok := settings.Get().Plugins["community:dsh-plug-a"]; ok {
		t.Fatal("plug-a still in settings")
	}
	st := srv.DSH.Status()
	if !st.Running || len(st.Plugins) != 1 || st.Plugins[0].ID != "dsh-plug-b" {
		t.Fatalf("expected only plug-b running in sidecar, got %+v", st)
	}
	resp, body = httpReq("GET", "/api/plug-b.ping", nil)
	if resp.StatusCode != 200 || !strings.Contains(body, "dsh-plug-b") {
		t.Fatalf("plug-b route broken after plug-a removal: %d %s", resp.StatusCode, body)
	}

	// Now remove plug-b -> sidecar stops completely.
	resp, body = httpReq("DELETE", "/api/plugins/dsh-plug-b", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("remove plug-b failed: %d %s", resp.StatusCode, body)
	}
	if _, err := os.Stat(markerB); err != nil {
		t.Fatalf("expected plug-b dispose to run: %v", err)
	}
	if _, err := os.Stat(dirB); !os.IsNotExist(err) {
		t.Fatalf("expected plug-b dir deleted, err=%v", err)
	}
	if srv.DSH.Status().Running {
		t.Fatal("expected sidecar stopped after removing last plugin")
	}
}

func TestDSHPluginRemoveBusyDirLeavesCleanDisabledState(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows file-lock removal failure semantics")
	}
	if p, _ := dshbridge.DetectNode(); p == "" {
		t.Skip("node not available")
	}

	srv, cancelJobs := setupTestServer(t, "")
	defer cancelJobs()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	addr, err := srv.Listen(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if srv.DSH != nil {
			srv.DSH.Stop()
		}
	})

	httpReq := func(method, path string, body any) (*http.Response, string) {
		var r io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			r = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(method, addr+path, r)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		req.Header.Set("X-Handraw-Token", srv.Token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s %s failed: %v", method, path, err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp, string(b)
	}

	plugID := "dsh-plug-ext-lock"
	plugDir := filepath.Join(srv.Plugins.Dir, plugID)
	_ = os.MkdirAll(plugDir, 0o755)
	_ = os.WriteFile(filepath.Join(plugDir, "package.json"), []byte(`{
		"name": "`+plugID+`",
		"version": "0.1.0",
		"type": "module",
		"exports": { ".": "./host.js", "./client": "./client.js" },
		"dsh": { "client": { "platform": "web", "inject": ["@deepseek-ai/dsh-client-ui-sidebar"] } }
	}`), 0o644)
	_ = os.WriteFile(filepath.Join(plugDir, "host.js"), []byte(`
export function apply(ctx) {
  ctx.effect(() => ctx.connection.fetch.register({
    path: '/api/ext-lock.ping',
    methods: ['GET'],
    fetch() { return Response.json({ ok: true }); }
  }));
}
`), 0o644)
	_ = os.WriteFile(filepath.Join(plugDir, "client.js"), []byte(`window.__ModuleLoader__.load({ id: '`+plugID+`', factory() { return { apply() {} }; } });`), 0o644)

	resp, body := httpReq("PATCH", "/api/plugins/community:"+plugID, map[string]any{"enabled": true})
	if resp.StatusCode != 200 || !srv.DSH.Status().Running {
		t.Fatalf("enable failed: %d %s", resp.StatusCode, body)
	}

	// Simulate an external process holding an open handle inside plugDir.
	held, err := os.OpenFile(filepath.Join(plugDir, "external.lock"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()

	resp, body = httpReq("DELETE", "/api/plugins/"+plugID, nil)
	if resp.StatusCode != http.StatusConflict || !strings.Contains(body, "已停用") {
		t.Fatalf("expected 409 with recoverable hint, got %d %s", resp.StatusCode, body)
	}
	// Plugin must remain cleanly disabled and unloaded from sidecar even though removal failed.
	if srv.DSH.Status().Running {
		t.Fatal("sidecar should be stopped even when folder deletion failed")
	}
	if _, ok := settings.Get().Plugins["community:"+plugID]; ok {
		t.Fatal("settings entry should be removed even when folder deletion failed")
	}

	// Releasing the external handle allows retry DELETE to succeed cleanly.
	_ = held.Close()
	resp, body = httpReq("DELETE", "/api/plugins/"+plugID, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("retry DELETE after releasing lock failed: %d %s", resp.StatusCode, body)
	}
	if _, err := os.Stat(plugDir); !os.IsNotExist(err) {
		t.Fatalf("expected plugDir removed on retry, err=%v", err)
	}
}
