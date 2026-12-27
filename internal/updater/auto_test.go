package updater

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestRolloutBucketAndEvaluateAutoDownload(t *testing.T) {
	b1 := RolloutBucket("dc_device_a", "v0.7.0")
	b2 := RolloutBucket("dc_device_a", "0.7.0")
	if b1 != b2 || b1 < 0 || b1 >= 100 {
		t.Fatalf("RolloutBucket must be deterministic in [0,99], got %d and %d", b1, b2)
	}

	pub := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	spread := 2.0
	rel := &Release{
		Tag:            "v0.7.0",
		Published:      pub.Format(time.RFC3339),
		RolloutPercent: 100,
		SpreadHours:    &spread,
	}
	// Find a device key with bucket >= 50 so its slot is at least 1 hour after pub.
	key := "dc_high"
	for i := 0; i < 200; i++ {
		cand := fmt.Sprintf("dc_probe_%d", i)
		if RolloutBucket(cand, "0.7.0") >= 50 {
			key = cand
			break
		}
	}
	okNow, until := EvaluateAutoDownload(rel, key, pub.Add(10*time.Minute))
	if okNow || until.IsZero() || !until.After(pub.Add(50*time.Minute)) {
		t.Fatalf("expected spread-window deferral, got ok=%v until=%v", okNow, until)
	}
	okLater, untilLater := EvaluateAutoDownload(rel, key, pub.Add(2*time.Hour))
	if !okLater || !untilLater.IsZero() {
		t.Fatalf("expected eligible after spread window, got ok=%v until=%v", okLater, untilLater)
	}

	// RolloutPercent smaller than bucket excludes device from automatic download.
	relSmall := &Release{
		Tag:            "v0.7.0",
		Published:      pub.Format(time.RFC3339),
		RolloutPercent: 10,
		SpreadHours:    &spread,
	}
	okSmall, untilSmall := EvaluateAutoDownload(relSmall, key, pub.Add(24*time.Hour))
	if okSmall || !untilSmall.IsZero() {
		t.Fatalf("expected bucket %d excluded from 10%% rollout, got ok=%v until=%v", RolloutBucket(key, "0.7.0"), okSmall, untilSmall)
	}

	// Negative RolloutPercent pauses automatic rollout completely.
	relPaused := &Release{Tag: "v0.7.0", RolloutPercent: -1}
	if okPaused, _ := EvaluateAutoDownload(relPaused, key, pub.Add(24*time.Hour)); okPaused {
		t.Fatalf("negative RolloutPercent must pause auto downloads")
	}
}

func TestAutoUpdateETag304CooldownMirrorsAndStagedRestore(t *testing.T) {
	curAsset := assetName()
	if curAsset == "" {
		t.Skip("self-update binary assets are only published for windows/darwin (#180)")
	}

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	origPub := PublicKey
	origFeeds := Feeds
	PublicKey = base64.StdEncoding.EncodeToString(pub)
	t.Cleanup(func() {
		PublicKey = origPub
		Feeds = origFeeds
	})

	payload := []byte("signed-handraw-v0.6.7-auto-binary")
	sum := sha256.Sum256(payload)
	sumsText := fmt.Sprintf("%s  %s\n", hex.EncodeToString(sum[:]), curAsset)
	sig := ed25519.Sign(priv, append([]byte("handraw release 0.6.7\n"), []byte(sumsText)...))
	sigB64 := base64.StdEncoding.EncodeToString(sig)

	var metadataHits, notModifiedHits, mirrorHits, originBinHits atomic.Int32
	zeroSpread := 0.0
	pubTime := time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)

	// Primary mirror (simulating AtomGit Releases CDN) serves the binary.
	cdnMirror := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/atomgit/" + curAsset:
			mirrorHits.Add(1)
			_, _ = w.Write(payload)
		case "/atomgit/SHA256SUMS":
			_, _ = w.Write([]byte(sumsText))
		case "/atomgit/SHA256SUMS.sig":
			_, _ = w.Write([]byte(sigB64))
		default:
			http.NotFound(w, r)
		}
	}))
	defer cdnMirror.Close()

	// Metadata server (simulating Cloudflare-cached latest.json with ETag/304).
	metaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest.json":
			metadataHits.Add(1)
			const tag = `"v0.6.7-etag"`
			if r.Header.Get("If-None-Match") == tag {
				notModifiedHits.Add(1)
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("ETag", tag)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(Release{
				Tag:            "v0.6.7",
				Name:           "手绘风 v0.6.7",
				Body:           "无感自动更新测试",
				Published:      pubTime.Format(time.RFC3339),
				RolloutPercent: 100,
				SpreadHours:    &zeroSpread,
				Assets: []Asset{
					{
						Name:    curAsset,
						URL:     "http://127.0.0.1:1/should-not-hit-origin",
						Mirrors: []string{cdnMirror.URL + "/atomgit/" + curAsset},
						Size:    int64(len(payload)),
					},
					{
						Name:    "SHA256SUMS",
						URL:     "http://127.0.0.1:1/sums",
						Mirrors: []string{cdnMirror.URL + "/atomgit/SHA256SUMS"},
						Size:    int64(len(sumsText)),
					},
					{
						Name:    "SHA256SUMS.sig",
						URL:     "http://127.0.0.1:1/sig",
						Mirrors: []string{cdnMirror.URL + "/atomgit/SHA256SUMS.sig"},
						Size:    int64(len(sigB64)),
					},
				},
			})
		default:
			originBinHits.Add(1)
			http.NotFound(w, r)
		}
	}))
	defer metaSrv.Close()

	Feeds = []string{metaSrv.URL + "/latest.json"}
	stageDir := t.TempDir()
	now := pubTime.Add(1 * time.Hour)

	u := New("v0.6.6", stageDir)
	u.Now = func() time.Time { return now }
	u.Mode = func() string { return AutoModeAuto }
	u.BucketKey = func() string { return "dc_test_user" }
	busy := true
	u.IsBusy = func() bool { return busy }

	// 1. Busy state: CheckAuto runs, sees v0.6.7, defers download by 2 minutes.
	wake := u.AutoStep(context.Background())
	if wake != 2*time.Minute {
		t.Fatalf("expected 2m busy deferral, got %v", wake)
	}
	if metadataHits.Load() != 1 || mirrorHits.Load() != 0 {
		t.Fatalf("expected 1 metadata hit and 0 downloads while busy, got meta=%d mirror=%d", metadataHits.Load(), mirrorHits.Load())
	}

	// 2. Idle 2 minutes later (still inside 5m cooldown): CheckAuto must NOT hit
	//    network again, and AutoStep must silently download via CDN mirror!
	now = now.Add(2 * time.Minute)
	busy = false
	_ = u.AutoStep(context.Background())
	if metadataHits.Load() != 1 {
		t.Fatalf("expected 5m cooldown to prevent second metadata request, got %d hits", metadataHits.Load())
	}
	if mirrorHits.Load() != 1 || originBinHits.Load() != 0 {
		t.Fatalf("expected download from mirror (1) without touching origin (0), got mirror=%d origin=%d", mirrorHits.Load(), originBinHits.Load())
	}
	st := u.Status()
	if !st.Ready || !st.AutoApplyOnQuit || st.StagedVersion != "0.6.7" {
		t.Fatalf("expected ready & autoApplyOnQuit after AutoStep, got %+v", st)
	}

	// 2b. Once the 5m cooldown expires, CheckAuto checks again using If-None-Match -> 304 (#253).
	now = now.Add(5 * time.Minute)
	if _, err := u.CheckAuto(context.Background()); err != nil {
		t.Fatalf("CheckAuto after cooldown failed: %v", err)
	}
	if notModifiedHits.Load() != 1 {
		t.Fatalf("expected 304 Not Modified on CheckAuto after cooldown expiry, got %d", notModifiedHits.Load())
	}

	// 3. Manual Check bypasses cooldown and sends If-None-Match -> 304 Not Modified!
	if _, err := u.Check(context.Background()); err != nil {
		t.Fatalf("manual Check failed: %v", err)
	}
	if notModifiedHits.Load() != 2 {
		t.Fatalf("expected 304 Not Modified on manual Check with ETag, got %d", notModifiedHits.Load())
	}
	if !u.Status().Ready {
		t.Fatalf("304 check must preserve already-staged Ready state")
	}

	// 4. Restarting with a new Updater instance restores staged Ready state from disk with 0 downloads.
	u2 := New("v0.6.6", stageDir)
	u2.Mode = func() string { return AutoModeAuto }
	u2.LoadStaged()
	if !u2.Status().Ready || u2.Status().StagedVersion != "0.6.7" || !u2.Status().AutoApplyOnQuit {
		t.Fatalf("expected LoadStaged to restore verified update, got %+v", u2.Status())
	}

	// 5. After upgrading to v0.6.7, LoadStaged cleans up the old staged file.
	uUpgraded := New("v0.6.7", stageDir)
	uUpgraded.LoadStaged()
	if uUpgraded.Status().Ready {
		t.Fatalf("upgraded version must not report Ready for older staged file")
	}
	if _, err := os.Stat(filepath.Join(stageDir, curAsset)); !os.IsNotExist(err) {
		t.Fatalf("expected old staged binary cleaned up after upgrade, stat err=%v", err)
	}
}

func TestAutoDownloadFailureBackoffCap(t *testing.T) {
	u := New("v0.6.6", t.TempDir())
	base := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	u.Now = func() time.Time { return base }

	u.recordAutoDownloadFailure("0.6.7")
	ps := u.loadState()
	if ps.AutoFailCount != 1 || ps.NextRetryAt != base.Add(30*time.Minute).Format(time.RFC3339) {
		t.Fatalf("unexpected 1st backoff state: %+v", ps)
	}
	u.recordAutoDownloadFailure("0.6.7")
	ps = u.loadState()
	if ps.AutoFailCount != 2 || ps.NextRetryAt != base.Add(2*time.Hour).Format(time.RFC3339) {
		t.Fatalf("unexpected 2nd backoff state: %+v", ps)
	}
	u.recordAutoDownloadFailure("0.6.7")
	ps = u.loadState()
	if ps.AutoFailCount != 3 || ps.NextRetryAt != base.Add(6*time.Hour).Format(time.RFC3339) {
		t.Fatalf("unexpected 3rd backoff state: %+v", ps)
	}
}

func TestApplyPreventsDoubleApplyOnQuitAndFallbackOldName(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("direct exe swap test targets windows/linux binary replacement")
	}
	dir := t.TempDir()
	exe := filepath.Join(dir, "handraw-windows-amd64.exe")
	stagedDir := filepath.Join(dir, "updates")
	if err := os.MkdirAll(stagedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	staged := filepath.Join(stagedDir, "handraw-windows-amd64.exe")
	oldBytes := []byte("old-v0.6.9-binary")
	newBytes := []byte("new-v0.6.10-binary")
	if err := os.WriteFile(exe, oldBytes, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(staged, newBytes, 0o755); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(newBytes)

	// Block the default ".old" path with a non-empty directory so os.Remove(old)
	// fails and applyWindowsOrDirect must fall back to ".old.<pid>" (#192).
	blocker := exe + ".old"
	if err := os.MkdirAll(filepath.Join(blocker, "locked"), 0o755); err != nil {
		t.Fatal(err)
	}

	u := New("v0.6.9", stagedDir)
	u.Mode = func() string { return AutoModeAuto }
	u.executableFn = func() (string, error) { return exe, nil }
	u.mu.Lock()
	u.staged = staged
	u.stagedVersion = "0.6.10"
	u.stagedSHA256 = hex.EncodeToString(sum[:])
	u.status.Ready = true
	u.status.StagedVersion = "0.6.10"
	u.status.AutoApplyOnQuit = true
	u.mu.Unlock()
	u.updateState(func(s *persistedState) {
		s.StagedVersion = "0.6.10"
		s.StagedPath = staged
		s.StagedSHA256 = hex.EncodeToString(sum[:])
	})

	// 1. Manual Apply ("重启升级") succeeds even with .old blocked.
	gotExe, err := u.Apply()
	if err != nil {
		t.Fatalf("first Apply failed: %v", err)
	}
	fiGot, err1 := os.Stat(gotExe)
	fiWant, err2 := os.Stat(exe)
	if err1 != nil || err2 != nil || !os.SameFile(fiGot, fiWant) {
		t.Fatalf("Apply returned %q, want same file as %q (errs: %v, %v)", gotExe, exe, err1, err2)
	}
	diskBytes, err := os.ReadFile(exe)
	if err != nil || string(diskBytes) != string(newBytes) {
		t.Fatalf("expected replaced binary %q, got %q (err=%v)", newBytes, diskBytes, err)
	}

	// 2. Subsequent ApplyIfReady during graceful shutdown must be a clean no-op
	// (never re-renaming the newly replaced binary or setting ApplyFailedVersion).
	appliedOnQuit, err := u.ApplyIfReady()
	if err != nil {
		t.Fatalf("ApplyIfReady after manual Apply returned unexpected error: %v", err)
	}
	if appliedOnQuit {
		t.Fatalf("ApplyIfReady after manual Apply should return applied=false")
	}
	ps := u.loadState()
	if ps.ApplyFailedVersion != "" || ps.StagedVersion != "" || ps.StagedPath != "" {
		t.Fatalf("expected clean state after manual Apply, got %+v", ps)
	}

	// 3. CleanupOld removes PID-qualified backup files.
	pidBackup := fmt.Sprintf("%s.old.%d", exe, os.Getpid())
	if _, err := os.Stat(pidBackup); err != nil {
		t.Fatalf("expected PID-qualified backup %s to exist: %v", pidBackup, err)
	}
	cleanupOldFor(exe)
	if _, err := os.Stat(pidBackup); !os.IsNotExist(err) {
		t.Fatalf("expected cleanupOldFor to remove %s, stat err=%v", pidBackup, err)
	}
}

// #196: Starting Download() for a newer release must immediately clear any
// previous Ready/AutoApplyOnQuit/StagedVersion flags so Downloading and Ready
// are strictly mutually exclusive across topbar and Settings UI.
func TestDownloadClearsPreviousReadyState(t *testing.T) {
	curAsset := assetName()
	if curAsset == "" {
		t.Skip("self-update binary assets are only published for windows/darwin (#180)")
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	origPub := PublicKey
	PublicKey = base64.StdEncoding.EncodeToString(pub)
	t.Cleanup(func() { PublicKey = origPub })

	payload := []byte("signed-handraw-v0.6.12-binary-payload")
	sum := sha256.Sum256(payload)
	sumsText := fmt.Sprintf("%s  %s\n", hex.EncodeToString(sum[:]), curAsset)
	sig := ed25519.Sign(priv, append([]byte("handraw release 0.6.12\n"), []byte(sumsText)...))
	sigB64 := base64.StdEncoding.EncodeToString(sig)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/" + curAsset:
			_, _ = w.Write(payload)
		case "/SHA256SUMS":
			_, _ = w.Write([]byte(sumsText))
		case "/SHA256SUMS.sig":
			_, _ = w.Write([]byte(sigB64))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	u := New("v0.6.9", t.TempDir())
	u.Mode = func() string { return AutoModeAuto }
	u.mu.Lock()
	u.release = &Release{
		Tag: "v0.6.12",
		Assets: []Asset{
			{Name: curAsset, URL: srv.URL + "/" + curAsset, Size: int64(len(payload))},
			{Name: "SHA256SUMS", URL: srv.URL + "/SHA256SUMS"},
			{Name: "SHA256SUMS.sig", URL: srv.URL + "/SHA256SUMS.sig"},
		},
	}
	u.status.Latest = "0.6.12"
	u.status.Available = true
	// Simulate stale Ready state from an older staged build.
	u.status.Ready = true
	u.status.AutoApplyOnQuit = true
	u.status.StagedVersion = "0.6.10"
	u.mu.Unlock()

	var sawDownloadingWithReady bool
	u.OnChange = func(st Status) {
		if st.Downloading && (st.Ready || st.AutoApplyOnQuit || st.StagedVersion != "") {
			sawDownloadingWithReady = true
		}
	}
	if err := u.Download(context.Background()); err != nil {
		t.Fatalf("Download failed: %v", err)
	}
	if sawDownloadingWithReady {
		t.Fatalf("Downloading and Ready/AutoApplyOnQuit/StagedVersion overlapped during Download")
	}
	st := u.Status()
	if st.Downloading || !st.Ready || st.StagedVersion != "0.6.12" {
		t.Fatalf("expected clean Ready state for 0.6.12 after Download, got %+v", st)
	}
}

func TestAssetURLsPrioritizesDomesticMirrorsBeforeGitHub(t *testing.T) {
	a := Asset{
		Name: "handraw-darwin-arm64.zip",
		URL:  "https://handraw-style.com/static/client/v0.6.18/handraw-darwin-arm64.zip",
		Mirrors: []string{
			"https://atomgit.com/yang0/handraw-client/releases/download/v0.6.18/handraw-darwin-arm64.zip",
			"https://github.com/yang0/handraw-client/releases/download/v0.6.18/handraw-darwin-arm64.zip",
			"https://handraw-style.com/static/client/v0.6.18/handraw-darwin-arm64.zip",
		},
	}
	got := assetURLs(a)
	if len(got) != 3 {
		t.Fatalf("expected 3 deduplicated URLs, got %v", got)
	}
	if got[0] != a.Mirrors[0] || got[1] != a.URL || got[2] != a.Mirrors[1] {
		t.Fatalf("expected AtomGit -> handraw-style.com -> GitHub order, got %v", got)
	}
}

// #249: progress is reported per chunk; notifications must only fire when the
// integer percentage changes, or the UI is flooded with update events.
func TestDownloadProgressNotifiesOnlyOnPercentChange(t *testing.T) {
	curAsset := assetName()
	if curAsset == "" {
		t.Skip("self-update binary assets are only published for windows/darwin (#180)")
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	origPub := PublicKey
	PublicKey = base64.StdEncoding.EncodeToString(pub)
	t.Cleanup(func() { PublicKey = origPub })

	payload := make([]byte, 4<<20)
	for i := range payload {
		payload[i] = byte(i)
	}
	sum := sha256.Sum256(payload)
	sumsText := fmt.Sprintf("%s  %s\n", hex.EncodeToString(sum[:]), curAsset)
	sig := ed25519.Sign(priv, append([]byte("handraw release 0.6.12\n"), []byte(sumsText)...))

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/" + curAsset:
			fl, _ := w.(http.Flusher)
			for off := 0; off < len(payload); off += 4096 {
				_, _ = w.Write(payload[off : off+4096])
				if fl != nil {
					fl.Flush()
				}
			}
		case "/SHA256SUMS":
			_, _ = w.Write([]byte(sumsText))
		case "/SHA256SUMS.sig":
			_, _ = w.Write([]byte(base64.StdEncoding.EncodeToString(sig)))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	u := New("v0.6.9", t.TempDir())
	u.Mode = func() string { return AutoModeAuto }
	u.mu.Lock()
	u.release = &Release{
		Tag: "v0.6.12",
		Assets: []Asset{
			{Name: curAsset, URL: srv.URL + "/" + curAsset, Size: int64(len(payload))},
			{Name: "SHA256SUMS", URL: srv.URL + "/SHA256SUMS"},
			{Name: "SHA256SUMS.sig", URL: srv.URL + "/SHA256SUMS.sig"},
		},
	}
	u.status.Latest = "0.6.12"
	u.status.Available = true
	u.mu.Unlock()

	var events int
	u.OnChange = func(Status) { events++ }
	if err := u.Download(context.Background()); err != nil {
		t.Fatalf("Download failed: %v", err)
	}
	if events > 110 {
		t.Fatalf("expected at most ~101 progress notifications, got %d", events)
	}
	if st := u.Status(); !st.Ready {
		t.Fatalf("expected Ready after download, got %+v", st)
	}
}

func TestApplyWindowsOrDirectHandlesMissingSourceExe(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "handraw-windows-amd64.exe") // intentionally missing on disk
	staged := filepath.Join(dir, "staged.exe")
	want := []byte("new-handraw-binary")
	if err := os.WriteFile(staged, want, 0o755); err != nil {
		t.Fatal(err)
	}

	got, err := applyWindowsOrDirect(exe, staged)
	if err != nil {
		t.Fatalf("expected direct copy when source exe is missing inside existing dir, got err=%v", err)
	}
	if got != exe {
		t.Fatalf("expected target %q, got %q", exe, got)
	}
	if b, err := os.ReadFile(exe); err != nil || string(b) != string(want) {
		t.Fatalf("expected staged bytes copied to %q, got %q (err=%v)", exe, string(b), err)
	}

	// Missing parent directory must surface a clear Chinese message instead of raw rename ENOENT.
	missingDirExe := filepath.Join(dir, "removed-folder", "handraw.exe")
	_, err = applyWindowsOrDirect(missingDirExe, staged)
	if err == nil || !strings.Contains(err.Error(), "重新下载") {
		t.Fatalf("expected friendly Chinese error for missing parent folder, got %v", err)
	}
}

// #906: After MaxAutoDownloadRetries failures, the per-version lockout must
// expire after 24 hours (AutoFailResetAfter) so healed mirrors never strand
// devices permanently.
func TestAutoDownloadFailureExpiresAfter24Hours(t *testing.T) {
	curAsset := assetName()
	if curAsset == "" {
		t.Skip("self-update binary assets are only published for windows/darwin")
	}

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	_, wrongPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	origPub := PublicKey
	origFeeds := Feeds
	PublicKey = base64.StdEncoding.EncodeToString(pub)
	t.Cleanup(func() {
		PublicKey = origPub
		Feeds = origFeeds
	})

	payload := []byte("signed-handraw-v0.6.68-recovery-binary")
	sum := sha256.Sum256(payload)
	sumsText := fmt.Sprintf("%s  %s\n", hex.EncodeToString(sum[:]), curAsset)
	goodSig := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, append([]byte("handraw release 0.6.68\n"), []byte(sumsText)...)))
	badSig := base64.StdEncoding.EncodeToString(ed25519.Sign(wrongPriv, append([]byte("handraw release 0.6.68\n"), []byte(sumsText)...)))

	var mirrorHealed atomic.Bool
	var sigHits atomic.Int32
	zeroSpread := 0.0
	pubTime := time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest.json":
			const etag = `"v0.6.68-fixed-etag"`
			if r.Header.Get("If-None-Match") == etag {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("ETag", etag)
			_ = json.NewEncoder(w).Encode(Release{
				Tag:            "v0.6.68",
				Published:      pubTime.Format(time.RFC3339),
				RolloutPercent: 100,
				SpreadHours:    &zeroSpread,
				Assets: []Asset{
					{Name: curAsset, URL: "http://" + r.Host + "/" + curAsset, Size: int64(len(payload))},
					{Name: "SHA256SUMS", URL: "http://" + r.Host + "/SHA256SUMS", Size: int64(len(sumsText))},
					{Name: "SHA256SUMS.sig", URL: "http://" + r.Host + "/SHA256SUMS.sig", Size: int64(len(goodSig))},
				},
			})
		case "/SHA256SUMS":
			_, _ = w.Write([]byte(sumsText))
		case "/SHA256SUMS.sig":
			sigHits.Add(1)
			if mirrorHealed.Load() {
				_, _ = w.Write([]byte(goodSig))
			} else {
				_, _ = w.Write([]byte(badSig))
			}
		case "/" + curAsset:
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	Feeds = []string{srv.URL + "/latest.json"}
	now := pubTime.Add(1 * time.Hour)
	u := New("v0.6.59", t.TempDir())
	u.Now = func() time.Time { return now }
	u.Mode = func() string { return AutoModeAuto }
	u.BucketKey = func() string { return "dc_lockout_test" }

	// Fail 3 times across backoff windows to hit MaxAutoDownloadRetries.
	_ = u.AutoStep(context.Background())
	now = now.Add(31 * time.Minute)
	_ = u.AutoStep(context.Background())
	now = now.Add(2*time.Hour + 1*time.Minute)
	_ = u.AutoStep(context.Background())

	ps := u.loadState()
	if ps.AutoFailCount != MaxAutoDownloadRetries || ps.AutoFailAt == "" {
		t.Fatalf("expected AutoFailCount=%d and AutoFailAt set, got %+v", MaxAutoDownloadRetries, ps)
	}
	if sigHits.Load() != 3 {
		t.Fatalf("expected 3 failed signature attempts, got %d", sigHits.Load())
	}

	// Mirror heals, but ETag stays unchanged (304). Before 24h elapses, AutoStep stays locked out.
	mirrorHealed.Store(true)
	now = now.Add(23*time.Hour + 50*time.Minute)
	_ = u.AutoStep(context.Background())
	if sigHits.Load() != 3 || u.Status().Ready {
		t.Fatalf("expected lockout still active before 24h, sigHits=%d ready=%v", sigHits.Load(), u.Status().Ready)
	}

	// Once 24h has elapsed since AutoFailAt, AutoStep automatically resets and recovers!
	now = now.Add(15 * time.Minute)
	_ = u.AutoStep(context.Background())
	if !u.Status().Ready || u.Status().StagedVersion != "0.6.68" {
		t.Fatalf("expected automatic recovery after 24h expiry, got status=%+v", u.Status())
	}
	psAfter := u.loadState()
	if psAfter.AutoFailCount != 0 || psAfter.AutoFailAt != "" || psAfter.AutoFailVersion != "" {
		t.Fatalf("expected failure state cleared after recovery, got %+v", psAfter)
	}
}

// #906: When upstream latest.json changes its ETag (e.g. after a server-side
// mirror hotfix), a locked-out or backed-off device must immediately reset
// AutoFailCount and retry without waiting 24 hours.
func TestAutoDownloadFailureUnlocksImmediatelyOnETagChange(t *testing.T) {
	curAsset := assetName()
	if curAsset == "" {
		t.Skip("self-update binary assets are only published for windows/darwin")
	}

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	_, wrongPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	origPub := PublicKey
	origFeeds := Feeds
	PublicKey = base64.StdEncoding.EncodeToString(pub)
	t.Cleanup(func() {
		PublicKey = origPub
		Feeds = origFeeds
	})

	payload := []byte("signed-handraw-v0.6.68-etag-unlock")
	sum := sha256.Sum256(payload)
	sumsText := fmt.Sprintf("%s  %s\n", hex.EncodeToString(sum[:]), curAsset)
	goodSig := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, append([]byte("handraw release 0.6.68\n"), []byte(sumsText)...)))
	badSig := base64.StdEncoding.EncodeToString(ed25519.Sign(wrongPriv, append([]byte("handraw release 0.6.68\n"), []byte(sumsText)...)))

	var etagRev atomic.Int32
	etagRev.Store(1)
	var sigHits atomic.Int32
	zeroSpread := 0.0
	pubTime := time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest.json":
			curETag := fmt.Sprintf(`"v0.6.68-rev-%d"`, etagRev.Load())
			if r.Header.Get("If-None-Match") == curETag {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("ETag", curETag)
			_ = json.NewEncoder(w).Encode(Release{
				Tag:            "v0.6.68",
				Published:      pubTime.Format(time.RFC3339),
				RolloutPercent: 100,
				SpreadHours:    &zeroSpread,
				Assets: []Asset{
					{Name: curAsset, URL: "http://" + r.Host + "/" + curAsset, Size: int64(len(payload))},
					{Name: "SHA256SUMS", URL: "http://" + r.Host + "/SHA256SUMS", Size: int64(len(sumsText))},
					{Name: "SHA256SUMS.sig", URL: "http://" + r.Host + "/SHA256SUMS.sig", Size: int64(len(goodSig))},
				},
			})
		case "/SHA256SUMS":
			_, _ = w.Write([]byte(sumsText))
		case "/SHA256SUMS.sig":
			sigHits.Add(1)
			if etagRev.Load() >= 2 {
				_, _ = w.Write([]byte(goodSig))
			} else {
				_, _ = w.Write([]byte(badSig))
			}
		case "/" + curAsset:
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	Feeds = []string{srv.URL + "/latest.json"}
	now := pubTime.Add(1 * time.Hour)
	u := New("v0.6.59", t.TempDir())
	u.Now = func() time.Time { return now }
	u.Mode = func() string { return AutoModeAuto }
	u.BucketKey = func() string { return "dc_etag_unlock" }

	// Exhaust all 3 retries while rev-1 serves badSig.
	_ = u.AutoStep(context.Background())
	now = now.Add(31 * time.Minute)
	_ = u.AutoStep(context.Background())
	now = now.Add(2*time.Hour + 1*time.Minute)
	_ = u.AutoStep(context.Background())
	if ps := u.loadState(); ps.AutoFailCount != MaxAutoDownloadRetries {
		t.Fatalf("expected lockout after 3 failures, got %+v", ps)
	}

	// Same ETag after 10 minutes (cooldown expired -> 304) must remain locked out.
	now = now.Add(10 * time.Minute)
	_ = u.AutoStep(context.Background())
	if sigHits.Load() != 3 || u.Status().Ready {
		t.Fatalf("expected 304 to preserve lockout, sigHits=%d ready=%v", sigHits.Load(), u.Status().Ready)
	}

	// Server publishes hotfix (new ETag rev-2 + goodSig): next AutoStep after 5m cooldown
	// unlocks immediately and stages v0.6.68 without waiting 24h!
	etagRev.Store(2)
	now = now.Add(6 * time.Minute)
	_ = u.AutoStep(context.Background())
	if !u.Status().Ready || u.Status().StagedVersion != "0.6.68" {
		t.Fatalf("expected immediate unlock and staging on ETag change, got %+v", u.Status())
	}
	if sigHits.Load() != 4 {
		t.Fatalf("expected exactly 1 retry attempt after ETag change, got total sigHits=%d", sigHits.Load())
	}
}

// #906: Feeds without ETag headers serving an unchanged manifest must NOT
// reset AutoFailCount or spin-loop retries.
func TestAutoDownloadFailureDoesNotResetWithoutETagOrManifestChange(t *testing.T) {
	curAsset := assetName()
	if curAsset == "" {
		t.Skip("self-update binary assets are only published for windows/darwin")
	}
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	_, wrongPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	origPub := PublicKey
	origFeeds := Feeds
	PublicKey = base64.StdEncoding.EncodeToString(pub)
	t.Cleanup(func() {
		PublicKey = origPub
		Feeds = origFeeds
	})

	sumsText := fmt.Sprintf("%s  %s\n", strings.Repeat("a", 64), curAsset)
	badSig := base64.StdEncoding.EncodeToString(ed25519.Sign(wrongPriv, append([]byte("handraw release 0.6.68\n"), []byte(sumsText)...)))

	var sigHits atomic.Int32
	zeroSpread := 0.0
	pubTime := time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest.json":
			// Intentionally NO ETag header!
			_ = json.NewEncoder(w).Encode(Release{
				Tag:            "v0.6.68",
				Published:      pubTime.Format(time.RFC3339),
				RolloutPercent: 100,
				SpreadHours:    &zeroSpread,
				Assets: []Asset{
					{Name: curAsset, URL: "http://" + r.Host + "/" + curAsset, Size: 100},
					{Name: "SHA256SUMS", URL: "http://" + r.Host + "/SHA256SUMS", Size: int64(len(sumsText))},
					{Name: "SHA256SUMS.sig", URL: "http://" + r.Host + "/SHA256SUMS.sig", Size: int64(len(badSig))},
				},
			})
		case "/SHA256SUMS":
			_, _ = w.Write([]byte(sumsText))
		case "/SHA256SUMS.sig":
			sigHits.Add(1)
			_, _ = w.Write([]byte(badSig))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	Feeds = []string{srv.URL + "/latest.json"}
	now := pubTime.Add(1 * time.Hour)
	u := New("v0.6.59", t.TempDir())
	u.Now = func() time.Time { return now }
	u.Mode = func() string { return AutoModeAuto }
	u.BucketKey = func() string { return "dc_no_etag" }

	_ = u.AutoStep(context.Background())
	now = now.Add(10 * time.Minute) // cooldown expired, inside 30m backoff
	_ = u.AutoStep(context.Background())
	if sigHits.Load() != 1 {
		t.Fatalf("unchanged manifest without ETag must respect 30m backoff, got sigHits=%d", sigHits.Load())
	}
}
