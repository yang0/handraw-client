package plugins

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func tgzOf(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)
	for name, body := range files {
		hdr := &tar.Header{
			Name:     name,
			Mode:     0o644,
			Size:     int64(len(body)),
			Typeflag: tar.TypeReg,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	_ = tw.Close()
	_ = gw.Close()
	return buf.Bytes()
}

func TestParseMarketIndexAndIconResolution(t *testing.T) {
	raw := []byte(`{
		"format": 1,
		"title": {"zh": "手绘风官方市场", "en": "Handraw Market"},
		"metadata": {"categories": {"creation": {"title": {"zh": "创作"}}}},
		"plugins": [{
			"name": "dsh-plugin-demo",
			"title": {"zh": "演示插件"},
			"icon": "./icons/demo.svg",
			"metadata": {"categories": ["creation"]},
			"versions": [{"version": "1.0.0", "publishTimestamp": 1700000000, "source": {"type": "npm"}}]
		}]
	}`)
	idx, err := ParseMarketIndex(raw, "https://raw.githubusercontent.com/yang0/handraw-plugins/main/index.json")
	if err != nil {
		t.Fatalf("ParseMarketIndex failed: %v", err)
	}
	wantIcon := "https://raw.githubusercontent.com/yang0/handraw-plugins/main/icons/demo.svg"
	if idx.Plugins[0].Icon != wantIcon {
		t.Fatalf("expected resolved icon %q, got %q", wantIcon, idx.Plugins[0].Icon)
	}
	if _, err := ParseMarketIndex([]byte(`{"format": 2}`), "https://example.com/index.json"); err == nil {
		t.Fatal("expected unsupported format error")
	}
}

func TestInstallZipSubdirAndNPMTarGz(t *testing.T) {
	r := NewRuntime(t.TempDir())

	// 1. Monorepo zip with subdirectory (like plugins/dsh-handraw-style).
	pkgJSON := `{"name":"dsh-plugin-sub","version":"0.5.0","exports":{".":"./host.js","./client":"./client.js"},"dsh":{"client":{"platform":"web"}}}`
	z := zipOf(t, map[string]string{
		"repo-main/README.md":                         "root",
		"repo-main/plugins/sub/package.json":          pkgJSON,
		"repo-main/plugins/sub/host.js":               "export function apply(){}",
		"repo-main/plugins/sub/client.js":             "window.__ModuleLoader__.load({id:'x',factory:()=>({})})",
	})
	c, err := r.InstallZipSubdir(z, "plugins/sub", "market:dsh-plugin-sub@0.5.0")
	if err != nil {
		t.Fatalf("InstallZipSubdir failed: %v", err)
	}
	if c.ID != "dsh-plugin-sub" || c.Kind != "dsh" || c.DSH == nil || c.DSH.Compat != "full" {
		t.Fatalf("unexpected monorepo plugin: %+v", c)
	}

	// 2. npm registry + .tgz unpack via InstallFromMarketVersion.
	npmPkg := `{"name":"dsh-npm-demo","version":"2.1.0","exports":{".":"./host.js","./client":"./client.js"},"dsh":{"client":{"platform":"web"}}}`
	tgz := tgzOf(t, map[string]string{
		"package/package.json": npmPkg,
		"package/host.js":      "export function apply(){}",
		"package/client.js":    "window.__ModuleLoader__.load({id:'y',factory:()=>({})})",
	})
	var mockNPM *httptest.Server
	mockNPM = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/dsh-npm-demo/2.1.0":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"dist":{"tarball":"` + mockNPM.URL + `/dsh-npm-demo-2.1.0.tgz"}}`))
		case "/dsh-npm-demo-2.1.0.tgz":
			w.Header().Set("Content-Type", "application/gzip")
			_, _ = w.Write(tgz)
		default:
			http.NotFound(w, req)
		}
	}))
	defer mockNPM.Close()

	c2, err := r.InstallFromMarketVersion(context.Background(), "dsh-npm-demo", MarketVersion{
		Version: "2.1.0",
		Source:  MarketSourceSpec{Type: "npm", Registry: mockNPM.URL},
	}, "https://example.com/index.json")
	if err != nil {
		t.Fatalf("InstallFromMarketVersion(npm) failed: %v", err)
	}
	if c2.ID != "dsh-npm-demo" || c2.Version != "2.1.0" || c2.Kind != "dsh" {
		t.Fatalf("unexpected npm plugin: %+v", c2)
	}

	// 3. Streaming tar.gz with GitHub-style wrapper + monorepo subdir.
	ghTar := tgzOf(t, map[string]string{
		"handraw-style-abc123/README.md":                           "root",
		"handraw-style-abc123/plugins/dsh-sub/package.json":        pkgJSON,
		"handraw-style-abc123/plugins/dsh-sub/host.js":             "export function apply(){}",
		"handraw-style-abc123/plugins/dsh-sub/client.js":           "window.__ModuleLoader__.load({id:'z',factory:()=>({})})",
	})
	c3, err := r.InstallTarGzStream(bytes.NewReader(ghTar), "plugins/dsh-sub", "git-tar")
	if err != nil {
		t.Fatalf("InstallTarGzStream(subdir) failed: %v", err)
	}
	if c3.ID != "dsh-plugin-sub" || c3.Kind != "dsh" {
		t.Fatalf("unexpected tar.gz subdir plugin: %+v", c3)
	}
}

func TestInstallGitShallowAndSparseSubdir(t *testing.T) {
	gitBin, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not available")
	}
	repo := t.TempDir()
	run := func(args ...string) string {
		cmd := exec.Command(gitBin, args...)
		cmd.Dir = repo
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
		return strings.TrimSpace(string(out))
	}
	run("init", "-b", "main")
	run("config", "user.email", "test@example.com")
	run("config", "user.name", "Test")

	_ = os.WriteFile(filepath.Join(repo, "BIG_UNRELATED.txt"), []byte("unrelated root file"), 0o644)
	sub := filepath.Join(repo, "plugins", "demo-git")
	_ = os.MkdirAll(sub, 0o755)
	_ = os.WriteFile(filepath.Join(sub, "package.json"), []byte(`{"name":"dsh-git-sparse","version":"0.3.0","exports":{".":"./host.js","./client":"./client.js"},"dsh":{"client":{"platform":"web"}}}`), 0o644)
	_ = os.WriteFile(filepath.Join(sub, "host.js"), []byte(`export function apply(){}`), 0o644)
	_ = os.WriteFile(filepath.Join(sub, "client.js"), []byte(`window.__ModuleLoader__.load({id:'g',factory:()=>({})})`), 0o644)
	run("add", ".")
	run("commit", "-m", "init")
	sha := run("rev-parse", "HEAD")

	r := NewRuntime(t.TempDir())
	c, err := r.InstallGit(context.Background(), repo, sha, "plugins/demo-git", "market:dsh-git-sparse@0.3.0")
	if err != nil {
		t.Fatalf("InstallGit sparse failed: %v", err)
	}
	if c.ID != "dsh-git-sparse" || c.Version != "0.3.0" || c.Kind != "dsh" {
		t.Fatalf("unexpected git plugin: %+v", c)
	}
	if _, err := os.Stat(filepath.Join(c.Dir, "BIG_UNRELATED.txt")); err == nil {
		t.Fatal("sparse subdir install leaked unrelated root file")
	}
}

func TestParseGitProgressLine(t *testing.T) {
	p, ok := parseGitProgressLine("Receiving objects:  42% (126/300), 18.40 MiB | 1.25 MiB/s", "atomgit")
	if !ok || p.Stage != "downloading" || p.Percent != 42 || p.Mirror != "atomgit" || !strings.Contains(p.Message, "18.40 MiB") || !strings.Contains(p.Message, "1.25 MiB/s") {
		t.Fatalf("unexpected receiving progress: ok=%v p=%+v", ok, p)
	}
	p2, ok := parseGitProgressLine("Resolving deltas: 100% (45/45), done.", "github")
	if !ok || p2.Stage != "extracting" || p2.Percent != 100 {
		t.Fatalf("unexpected resolving progress: ok=%v p=%+v", ok, p2)
	}
	p3, ok := parseGitProgressLine("Updating files:  75% (15/20)", "github")
	if !ok || p3.Stage != "extracting" || p3.Percent != 75 {
		t.Fatalf("unexpected updating progress: ok=%v p=%+v", ok, p3)
	}
	if _, ok := parseGitProgressLine("remote: Total 300 (delta 45)", "github"); ok {
		t.Fatal("expected non-progress line to be ignored")
	}
}

func TestAtomGitMirrorForGitHubRepo(t *testing.T) {
	if got := atomGitMirrorForGitHubRepo("https://github.com/yang0/handraw-style.git"); got != "https://atomgit.com/yang0/handraw-style.git" {
		t.Fatalf("unexpected mirror: %q", got)
	}
	if got := atomGitMirrorForGitHubRepo("https://github.com/yang0/dsh-handraw-style"); got != "https://atomgit.com/yang0/dsh-handraw-style.git" {
		t.Fatalf("unexpected mirror without .git: %q", got)
	}
	if got := atomGitMirrorForGitHubRepo("https://github.com/someoneelse/demo.git"); got != "" {
		t.Fatalf("expected third-party repo not to map to yang0 atomgit, got %q", got)
	}
}

func TestStallProgressReaderAbortsOnIdle(t *testing.T) {
	pr, pw := io.Pipe()
	defer pw.Close()

	var events []InstallProgress
	ctx := WithInstallProgress(context.Background(), func(p InstallProgress) {
		events = append(events, p)
	})
	sr := newStallProgressReader(ctx, pr, 1024, "github", 150*time.Millisecond)
	defer sr.Close()

	buf := make([]byte, 32)
	start := time.Now()
	_, err := sr.Read(buf)
	elapsed := time.Since(start)
	if err == nil || !strings.Contains(err.Error(), "停滞") {
		t.Fatalf("expected stall timeout error, got err=%v elapsed=%v", err, elapsed)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("stall timeout took too long: %v", elapsed)
	}
}

func TestProbeMarketPluginSize(t *testing.T) {
	// 1. Declared size in index.json returns immediately without network.
	sz, src, ok := ProbeMarketPluginSize(context.Background(), "demo", MarketVersion{
		Version:   "1.0.0",
		SizeBytes: 1234567,
		Source:    MarketSourceSpec{Type: "git", URL: "https://example.invalid/repo.git"},
	})
	if !ok || sz != 1234567 || src != "index" {
		t.Fatalf("expected index size, got sz=%d src=%q ok=%v", sz, src, ok)
	}

	// 2. GitHub repo API returns size in KiB -> converted to bytes.
	ghSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/repos/yang0/dsh-handraw-style" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"size": 372749}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer ghSrv.Close()
	prevBase := githubAPIBase
	githubAPIBase = ghSrv.URL
	defer func() { githubAPIBase = prevBase }()

	sz2, src2, ok2 := ProbeMarketPluginSize(context.Background(), "dsh-plugin-pose-studio", MarketVersion{
		Version: "0.7.9",
		Source:  MarketSourceSpec{Type: "git", URL: "https://github.com/yang0/dsh-handraw-style.git"},
	})
	if !ok2 || sz2 != 372749*1024 || src2 != "github-repo" {
		t.Fatalf("expected github repo size, got sz=%d src=%q ok=%v", sz2, src2, ok2)
	}

	// 3. npm registry dist.size / unpackedSize fallback.
	npmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/pkg-a/1.0.0":
			_, _ = w.Write([]byte(`{"dist":{"size":3237846,"unpackedSize":3632214}}`))
		case "/pkg-b/2.0.0":
			_, _ = w.Write([]byte(`{"dist":{"unpackedSize":999000}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer npmSrv.Close()

	sz3, src3, ok3 := ProbeMarketPluginSize(context.Background(), "pkg-a", MarketVersion{
		Version: "1.0.0",
		Source:  MarketSourceSpec{Type: "npm", Registry: npmSrv.URL},
	})
	if !ok3 || sz3 != 3237846 || src3 != "npm-tarball" {
		t.Fatalf("expected npm tarball size, got sz=%d src=%q ok=%v", sz3, src3, ok3)
	}
	sz4, src4, ok4 := ProbeMarketPluginSize(context.Background(), "pkg-b", MarketVersion{
		Version: "2.0.0",
		Source:  MarketSourceSpec{Type: "npm", Registry: npmSrv.URL},
	})
	if !ok4 || sz4 != 999000 || src4 != "npm-unpacked" {
		t.Fatalf("expected npm unpacked size, got sz=%d src=%q ok=%v", sz4, src4, ok4)
	}
}
