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
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestMetadataMirrorPairsPrefersOfficialAndKeepsOriginsCoupled(t *testing.T) {
	sumsA := Asset{
		Name: "SHA256SUMS",
		URL:  "https://handraw-style.com/static/client/v0.6.67/SHA256SUMS",
		Mirrors: []string{
			"https://atomgit.com/yang0/handraw-client/releases/download/v0.6.67/SHA256SUMS",
			"https://handraw-style.com/static/client/v0.6.67/SHA256SUMS",
			"https://github.com/yang0/handraw-client/releases/download/v0.6.67/SHA256SUMS",
		},
	}
	sigA := Asset{
		Name: "SHA256SUMS.sig",
		URL:  "https://handraw-style.com/static/client/v0.6.67/SHA256SUMS.sig",
		Mirrors: []string{
			"https://atomgit.com/yang0/handraw-client/releases/download/v0.6.67/SHA256SUMS.sig",
			"https://handraw-style.com/static/client/v0.6.67/SHA256SUMS.sig",
			"https://github.com/yang0/handraw-client/releases/download/v0.6.67/SHA256SUMS.sig",
		},
	}

	pairs := metadataMirrorPairs(sumsA, sigA, "https://handraw-style.com/static/client/latest.json")
	if len(pairs) != 3 {
		t.Fatalf("expected 3 origin-coupled pairs, got %d: %+v", len(pairs), pairs)
	}
	if !strings.Contains(pairs[0][0], "handraw-style.com") || !strings.Contains(pairs[0][1], "handraw-style.com") {
		t.Fatalf("expected official handraw-style.com pair first, got %+v", pairs[0])
	}
	if !strings.Contains(pairs[1][0], "atomgit.com") || !strings.Contains(pairs[1][1], "atomgit.com") {
		t.Fatalf("expected atomgit pair second, got %+v", pairs[1])
	}
	if !strings.Contains(pairs[2][0], "github.com") || !strings.Contains(pairs[2][1], "github.com") {
		t.Fatalf("expected github pair third, got %+v", pairs[2])
	}
}

// TestDownloadFailsOverWhenFirstMirrorHasStaleSignatureAndCorruptBinary verifies #952:
// when the first mirror (e.g. AtomGit CDN after a multi-platform release republish)
// serves a stale SHA256SUMS.sig or stale installer binary with HTTP 200, Download
// fails over to the next mirror while strictly enforcing ed25519 + SHA-256 verification.
func TestDownloadFailsOverWhenFirstMirrorHasStaleSignatureAndCorruptBinary(t *testing.T) {
	curAsset := assetName()
	if curAsset == "" {
		t.Skip("self-update binary assets are only published for windows/darwin")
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

	goodPayload := []byte("valid-signed-handraw-v0.6.67-binary")
	stalePayload := []byte("stale-windows-only-handraw-binary")
	sum := sha256.Sum256(goodPayload)
	goodSums := fmt.Sprintf("%s  %s\n", hex.EncodeToString(sum[:]), curAsset)
	goodSig := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, append([]byte("handraw release 0.6.67\n"), []byte(goodSums)...)))

	// Stale signature signed over an older Windows-only SHA256SUMS.
	staleSums := fmt.Sprintf("%s  %s\n", hex.EncodeToString(sha256.New().Sum(nil)), curAsset)
	staleSig := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, append([]byte("handraw release 0.6.67\n"), []byte(staleSums)...)))

	var staleMirrorSigHits, staleMirrorBinHits, goodMirrorSigHits, goodMirrorBinHits atomic.Int32
	staleMirror := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/SHA256SUMS":
			_, _ = w.Write([]byte(goodSums))
		case "/SHA256SUMS.sig":
			staleMirrorSigHits.Add(1)
			_, _ = w.Write([]byte(staleSig))
		case "/" + curAsset:
			staleMirrorBinHits.Add(1)
			_, _ = w.Write(stalePayload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer staleMirror.Close()

	goodMirror := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/SHA256SUMS":
			_, _ = w.Write([]byte(goodSums))
		case "/SHA256SUMS.sig":
			goodMirrorSigHits.Add(1)
			_, _ = w.Write([]byte(goodSig))
		case "/" + curAsset:
			goodMirrorBinHits.Add(1)
			_, _ = w.Write(goodPayload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer goodMirror.Close()

	feedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(Release{
			Tag: "v0.6.67",
			Assets: []Asset{
				{
					Name:    curAsset,
					URL:     goodMirror.URL + "/" + curAsset,
					Mirrors: []string{staleMirror.URL + "/" + curAsset, goodMirror.URL + "/" + curAsset},
					Size:    int64(len(goodPayload)),
				},
				{
					Name:    "SHA256SUMS",
					URL:     goodMirror.URL + "/SHA256SUMS",
					Mirrors: []string{staleMirror.URL + "/SHA256SUMS", goodMirror.URL + "/SHA256SUMS"},
					Size:    int64(len(goodSums)),
				},
				{
					Name:    "SHA256SUMS.sig",
					URL:     goodMirror.URL + "/SHA256SUMS.sig",
					Mirrors: []string{staleMirror.URL + "/SHA256SUMS.sig", goodMirror.URL + "/SHA256SUMS.sig"},
					Size:    int64(len(goodSig)),
				},
			},
		})
	}))
	defer feedSrv.Close()

	Feeds = []string{feedSrv.URL + "/latest.json"}
	u := New("v0.6.62", t.TempDir())
	st, err := u.Check(context.Background())
	if err != nil || !st.Available {
		t.Fatalf("Check failed: st=%+v err=%v", st, err)
	}
	if err := u.Download(context.Background()); err != nil {
		t.Fatalf("expected Download to fail over cleanly to valid mirror, got err=%v", err)
	}
	if staleMirrorSigHits.Load() != 1 || goodMirrorSigHits.Load() != 1 {
		t.Fatalf("expected stale mirror sig tried once then good mirror tried once, got stale=%d good=%d", staleMirrorSigHits.Load(), goodMirrorSigHits.Load())
	}
	if staleMirrorBinHits.Load() != 1 || goodMirrorBinHits.Load() != 1 {
		t.Fatalf("expected stale binary discarded then good mirror downloaded, got stale=%d good=%d", staleMirrorBinHits.Load(), goodMirrorBinHits.Load())
	}
	if !u.Status().Ready {
		t.Fatalf("expected status.Ready=true after failover download")
	}
}

// TestDownloadRemainsStrictlyFailClosedWhenAllMirrorsHaveBadSignature guarantees
// that #952 mirror failover NEVER weakens or bypasses ed25519 signature checks.
func TestDownloadRemainsStrictlyFailClosedWhenAllMirrorsHaveBadSignature(t *testing.T) {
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

	payload := []byte("attacker-binary")
	sum := sha256.Sum256(payload)
	sumsText := fmt.Sprintf("%s  %s\n", hex.EncodeToString(sum[:]), curAsset)
	wrongSig := base64.StdEncoding.EncodeToString(ed25519.Sign(wrongPriv, append([]byte("handraw release 0.6.67\n"), []byte(sumsText)...)))

	badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest.json":
			_ = json.NewEncoder(w).Encode(Release{
				Tag: "v0.6.67",
				Assets: []Asset{
					{Name: curAsset, URL: "http://" + r.Host + "/" + curAsset, Size: int64(len(payload))},
					{Name: "SHA256SUMS", URL: "http://" + r.Host + "/SHA256SUMS", Size: int64(len(sumsText))},
					{Name: "SHA256SUMS.sig", URL: "http://" + r.Host + "/SHA256SUMS.sig", Size: int64(len(wrongSig))},
				},
			})
		case "/SHA256SUMS":
			_, _ = w.Write([]byte(sumsText))
		case "/SHA256SUMS.sig":
			_, _ = w.Write([]byte(wrongSig))
		case "/" + curAsset:
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer badSrv.Close()

	Feeds = []string{badSrv.URL + "/latest.json"}
	u := New("v0.6.62", t.TempDir())
	if _, err := u.Check(context.Background()); err != nil {
		t.Fatalf("Check failed: %v", err)
	}
	err = u.Download(context.Background())
	if err == nil || !strings.Contains(err.Error(), "签名校验失败") {
		t.Fatalf("expected strict signature rejection error, got %v", err)
	}
	if u.Status().Ready {
		t.Fatalf("unverified update must never become Ready")
	}
}

func TestEnrichedAssetRestoresDomesticMirrorsForFallbackFeeds(t *testing.T) {
	// 1. Release discovered via GitHub API fallback (no mirrors[] in payload):
	//    must synthesize AtomGit + handraw-style.com ahead of GitHub.
	ghRel := &Release{
		Tag:  "v0.7.0",
		Feed: "https://api.github.com/repos/yang0/handraw-client/releases/latest",
	}
	ghBin := Asset{
		Name: "handraw-windows-amd64.exe",
		URL:  "https://github.com/yang0/handraw-client/releases/download/v0.7.0/handraw-windows-amd64.exe",
	}
	binURLs := assetURLs(enrichedAsset(ghRel, ghBin))
	if len(binURLs) != 3 {
		t.Fatalf("expected 3 binary URLs after enrichment, got %v", binURLs)
	}
	if !strings.Contains(binURLs[0], "atomgit.com/") || !strings.Contains(binURLs[1], "handraw-style.com/") || !strings.Contains(binURLs[2], "github.com/") {
		t.Fatalf("expected atomgit -> handraw-style.com -> github order, got %v", binURLs)
	}

	// 1b. Release discovered via AtomGit API fallback (no mirrors[] in payload):
	//     must preserve AtomGit first, then handraw-style.com, then GitHub.
	agRel := &Release{
		Tag:  "v0.7.0",
		Feed: "https://api.atomgit.com/api/v5/repos/yang0/handraw-client/releases/latest",
	}
	agBin := Asset{
		Name: "handraw-windows-amd64.exe",
		URL:  "https://atomgit.com/yang0/handraw-client/releases/download/v0.7.0/handraw-windows-amd64.exe",
	}
	agURLs := assetURLs(enrichedAsset(agRel, agBin))
	if len(agURLs) != 3 {
		t.Fatalf("expected 3 binary URLs after AtomGit enrichment, got %v", agURLs)
	}
	if !strings.Contains(agURLs[0], "atomgit.com/") || !strings.Contains(agURLs[1], "handraw-style.com/") || !strings.Contains(agURLs[2], "github.com/") {
		t.Fatalf("expected atomgit -> handraw-style.com -> github order, got %v", agURLs)
	}

	// 2. Official latest.json intentionally omits AtomGit from SHA256SUMS/sig for
	//    <0.7.0 safety; >=0.7.0 enriches AtomGit as secondary coupled fallback
	//    while keeping handraw-style.com strictly first.
	officialRel := &Release{
		Tag:  "v0.7.0",
		Feed: "https://handraw-style.com/static/client/latest.json",
	}
	sumsA := enrichedAsset(officialRel, Asset{
		Name: "SHA256SUMS",
		URL:  "https://handraw-style.com/static/client/v0.7.0/SHA256SUMS",
		Mirrors: []string{
			"https://handraw-style.com/static/client/v0.7.0/SHA256SUMS",
			"https://github.com/yang0/handraw-client/releases/download/v0.7.0/SHA256SUMS",
		},
	})
	sigA := enrichedAsset(officialRel, Asset{
		Name: "SHA256SUMS.sig",
		URL:  "https://handraw-style.com/static/client/v0.7.0/SHA256SUMS.sig",
		Mirrors: []string{
			"https://handraw-style.com/static/client/v0.7.0/SHA256SUMS.sig",
			"https://github.com/yang0/handraw-client/releases/download/v0.7.0/SHA256SUMS.sig",
		},
	})
	pairs := metadataMirrorPairs(sumsA, sigA, officialRel.Feed)
	if len(pairs) != 3 {
		t.Fatalf("expected 3 coupled metadata pairs, got %+v", pairs)
	}
	if !strings.Contains(pairs[0][0], "handraw-style.com/") || !strings.Contains(pairs[1][0], "atomgit.com/") || !strings.Contains(pairs[2][0], "github.com/") {
		t.Fatalf("expected handraw-style.com -> atomgit.com -> github.com metadata pairs, got %+v", pairs)
	}

	// 3. Non-official / localhost test server releases must remain untouched.
	localRel := &Release{
		Tag:  "v0.7.0",
		Feed: "http://127.0.0.1:9999/latest.json",
	}
	localAsset := Asset{
		Name: "handraw-windows-amd64.exe",
		URL:  "http://127.0.0.1:9999/handraw-windows-amd64.exe",
	}
	gotLocal := enrichedAsset(localRel, localAsset)
	if len(gotLocal.Mirrors) != 0 || gotLocal.URL != localAsset.URL {
		t.Fatalf("expected localhost test asset unchanged, got %+v", gotLocal)
	}
}

func TestFetchVerifiedSumsStallTimeoutFailsOverToNextMirror(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	origPub := PublicKey
	PublicKey = base64.StdEncoding.EncodeToString(pub)
	t.Cleanup(func() { PublicKey = origPub })

	sumsText := fmt.Sprintf("%s  handraw-windows-amd64.exe\n", strings.Repeat("a", 64))
	sigB64 := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, append([]byte("handraw release 0.7.0\n"), []byte(sumsText)...)))

	stalledSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}))
	defer stalledSrv.Close()

	healthySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/SHA256SUMS":
			_, _ = w.Write([]byte(sumsText))
		case "/SHA256SUMS.sig":
			_, _ = w.Write([]byte(sigB64))
		default:
			http.NotFound(w, r)
		}
	}))
	defer healthySrv.Close()

	u := New("v0.6.67", t.TempDir())
	u.HTTP = &http.Client{Timeout: 30 * time.Second}
	u.DownloadStallTimeout = 150 * time.Millisecond

	sumsA := Asset{
		Name:    "SHA256SUMS",
		Mirrors: []string{stalledSrv.URL + "/SHA256SUMS", healthySrv.URL + "/SHA256SUMS"},
	}
	sigA := Asset{
		Name:    "SHA256SUMS.sig",
		Mirrors: []string{stalledSrv.URL + "/SHA256SUMS.sig", healthySrv.URL + "/SHA256SUMS.sig"},
	}

	start := time.Now()
	table, err := u.fetchVerifiedSums(context.Background(), "0.7.0", sumsA, sigA, "")
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("expected fetchVerifiedSums to fail over after stall timeout, got err=%v", err)
	}
	if table["handraw-windows-amd64.exe"] != strings.Repeat("a", 64) {
		t.Fatalf("unexpected checksum table: %+v", table)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("expected prompt stall failover in getLimit, took %v", elapsed)
	}
}

func TestMultiMirrorNetworkFailurePreservesAllMirrorHosts(t *testing.T) {
	srv1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "mirror1 bad gateway", http.StatusBadGateway)
	}))
	defer srv1.Close()
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "mirror2 unavailable", http.StatusServiceUnavailable)
	}))
	defer srv2.Close()

	u := New("v0.7.0", t.TempDir())
	err := u.downloadVerifiedToFileAny(
		context.Background(),
		[]string{srv1.URL + "/bin", srv2.URL + "/bin"},
		t.TempDir()+"/out.bin",
		maxBinaryBytes,
		strings.Repeat("b", 64),
		nil,
	)
	if err == nil {
		t.Fatalf("expected combined mirror failure error")
	}
	msg := err.Error()
	if !strings.Contains(msg, hostOf(srv1.URL)) || !strings.Contains(msg, hostOf(srv2.URL)) {
		t.Fatalf("expected both mirror hosts in error message, got %q", msg)
	}
	if !strings.Contains(msg, "502") || !strings.Contains(msg, "503") {
		t.Fatalf("expected both mirror HTTP statuses in error message, got %q", msg)
	}
}
