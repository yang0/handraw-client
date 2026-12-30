package galleries

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestCandidateSourceURLsOrder(t *testing.T) {
	src := MarketGallerySource{
		Type: "json",
		URL:  "https://raw.githubusercontent.com/yang0/handraw-galleries/main/galleries/demo.json",
		Mirrors: map[string]string{
			RuiCMirrorGitHub:  "https://raw.githubusercontent.com/yang0/handraw-galleries/main/galleries/demo.json",
			RuiCMirrorGitee:   "https://gitee.com/yang02010/handraw-galleries/raw/main/galleries/demo.json",
			RuiCMirrorAtomGit: "https://api.atomgit.com/api/v5/repos/yang0/handraw-galleries/raw/galleries/demo.json?ref=main",
		},
	}

	gotDefault := candidateSourceURLs(src, "")
	wantDefault := []string{
		src.Mirrors[RuiCMirrorAtomGit],
		src.Mirrors[RuiCMirrorGitee],
		src.Mirrors[RuiCMirrorGitHub],
	}
	if !reflect.DeepEqual(gotDefault, wantDefault) {
		t.Fatalf("default order mismatch:\n got: %v\nwant: %v", gotDefault, wantDefault)
	}

	// Missing atomgit must still try gitee before falling back to GitHub / src.URL.
	noAtomGit := MarketGallerySource{
		Type: "json",
		URL:  "https://raw.githubusercontent.com/yang0/handraw-galleries/main/galleries/demo.json",
		Mirrors: map[string]string{
			RuiCMirrorGitee:  "https://gitee.com/yang02010/handraw-galleries/raw/main/galleries/demo.json",
			RuiCMirrorGitHub: "https://raw.githubusercontent.com/yang0/handraw-galleries/main/galleries/demo.json",
		},
	}
	gotNoAG := candidateSourceURLs(noAtomGit, RuiCMirrorAtomGit)
	wantNoAG := []string{
		noAtomGit.Mirrors[RuiCMirrorGitee],
		noAtomGit.Mirrors[RuiCMirrorGitHub],
	}
	if !reflect.DeepEqual(gotNoAG, wantNoAG) {
		t.Fatalf("missing-atomgit order mismatch:\n got: %v\nwant: %v", gotNoAG, wantNoAG)
	}

	// Explicit preferred mirror comes first, followed by atomgit -> gitee -> github -> src.URL.
	srcWithDistinctURL := MarketGallerySource{
		Type: "json",
		URL:  "https://example.com/fallback.json",
		Mirrors: map[string]string{
			RuiCMirrorAtomGit: "https://atomgit.example/demo.json",
			RuiCMirrorGitee:   "https://gitee.example/demo.json",
			RuiCMirrorGitHub:  "https://github.example/demo.json",
			"custom":          "https://custom.example/demo.json",
		},
	}
	gotGH := candidateSourceURLs(srcWithDistinctURL, RuiCMirrorGitHub)
	wantGH := []string{
		"https://github.example/demo.json",
		"https://atomgit.example/demo.json",
		"https://gitee.example/demo.json",
		"https://custom.example/demo.json",
		"https://example.com/fallback.json",
	}
	if !reflect.DeepEqual(gotGH, wantGH) {
		t.Fatalf("github-preferred order mismatch:\n got: %v\nwant: %v", gotGH, wantGH)
	}
}

func TestBuiltinFallbackGalleriesCompletenessAndAtomGit(t *testing.T) {
	fb := BuiltinFallbackGalleries()
	byID := map[string]MarketGallery{}
	for _, g := range fb {
		byID[g.ID] = g
	}
	wantIDs := []string{
		"ruic-poses",
		"ruic-costumes",
		"ruic-faces",
		"hanfu-poses",
		"hanfu-costumes",
		"hanfu-heads",
		"pose-lineart",
	}
	for _, id := range wantIDs {
		g, ok := byID[id]
		if !ok {
			t.Fatalf("missing fallback gallery %q", id)
		}
		ag := g.Source.Mirrors[RuiCMirrorAtomGit]
		if !strings.HasPrefix(ag, "https://api.atomgit.com/api/v5/repos/yang0/") || !strings.HasSuffix(ag, "?ref=main") {
			t.Fatalf("gallery %q has invalid atomgit mirror URL: %q", id, ag)
		}
		cands := candidateSourceURLs(g.Source, RuiCMirrorAtomGit)
		if len(cands) == 0 || cands[0] != ag {
			t.Fatalf("gallery %q default candidate[0] = %v, want atomgit %q", id, cands, ag)
		}
	}
}

func TestListExternalPacksDefaultsToAtomGitAndMirrorOrder(t *testing.T) {
	dir := t.TempDir()
	// Installed manifest without explicit mirror should report AtomGit as default.
	if err := os.WriteFile(filepath.Join(dir, "ruic-poses.json"), []byte(`{"id":"ruic-poses","name":"Poses","items":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	// Installed manifest with explicit gitee mirror should keep gitee.
	if err := os.WriteFile(filepath.Join(dir, "ruic-faces.json"), []byte(`{"id":"ruic-faces","name":"Faces","mirror":"gitee","items":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	packs := ListExternalPacks(dir)
	got := map[string]string{}
	for _, p := range packs {
		got[p.ID] = p.Mirror
	}
	if got["ruic-poses"] != RuiCMirrorAtomGit {
		t.Fatalf("expected default mirror %q for ruic-poses, got %q", RuiCMirrorAtomGit, got["ruic-poses"])
	}
	if got["ruic-faces"] != RuiCMirrorGitee {
		t.Fatalf("expected explicit mirror %q preserved for ruic-faces, got %q", RuiCMirrorGitee, got["ruic-faces"])
	}

	if !reflect.DeepEqual(mirrorOrder(""), []string{RuiCMirrorAtomGit, RuiCMirrorGitee, RuiCMirrorGitHub}) {
		t.Fatalf("unexpected default mirrorOrder: %v", mirrorOrder(""))
	}
	if !reflect.DeepEqual(mirrorOrder(RuiCMirrorGitee), []string{RuiCMirrorGitee, RuiCMirrorAtomGit, RuiCMirrorGitHub}) {
		t.Fatalf("unexpected gitee mirrorOrder: %v", mirrorOrder(RuiCMirrorGitee))
	}
	if !reflect.DeepEqual(mirrorOrder(RuiCMirrorGitHub), []string{RuiCMirrorGitHub, RuiCMirrorAtomGit, RuiCMirrorGitee}) {
		t.Fatalf("unexpected github mirrorOrder: %v", mirrorOrder(RuiCMirrorGitHub))
	}
}

func TestCandidateMirrorsSupportJSDelivrWhitelist(t *testing.T) {
	gSrc := MarketGallerySource{
		Type: "json",
		URL:  "https://example.com/fallback.json",
		Mirrors: map[string]string{
			RuiCMirrorGitHub:      "https://github.example/demo.json",
			galleryMirrorJSDelivr: "https://cdn.jsdelivr.net/gh/yang0/handraw-galleries@main/galleries/demo.json",
			RuiCMirrorGitee:       "https://gitee.example/demo.json",
			RuiCMirrorAtomGit:     "https://atomgit.example/demo.json",
		},
	}
	gotDefault := candidateSourceURLs(gSrc, "")
	wantDefault := []string{
		gSrc.Mirrors[RuiCMirrorAtomGit],
		gSrc.Mirrors[RuiCMirrorGitee],
		gSrc.Mirrors[galleryMirrorJSDelivr],
		gSrc.Mirrors[RuiCMirrorGitHub],
		gSrc.URL,
	}
	if !reflect.DeepEqual(gotDefault, wantDefault) {
		t.Fatalf("default order with jsdelivr mismatch:\n got: %v\nwant: %v", gotDefault, wantDefault)
	}
	gotJS := candidateSourceURLs(gSrc, galleryMirrorJSDelivr)
	wantJS := []string{
		gSrc.Mirrors[galleryMirrorJSDelivr],
		gSrc.Mirrors[RuiCMirrorAtomGit],
		gSrc.Mirrors[RuiCMirrorGitee],
		gSrc.Mirrors[RuiCMirrorGitHub],
		gSrc.URL,
	}
	if !reflect.DeepEqual(gotJS, wantJS) {
		t.Fatalf("jsdelivr-preferred order mismatch:\n got: %v\nwant: %v", gotJS, wantJS)
	}

	mSrc := MarketSource{
		ID:  "official",
		URL: "https://example.com/index.json",
		Mirrors: map[string]string{
			RuiCMirrorGitHub:      "https://github.example/index.json",
			galleryMirrorJSDelivr: "https://cdn.jsdelivr.net/gh/yang0/handraw-galleries@main/index.json",
			RuiCMirrorAtomGit:     "https://atomgit.example/index.json",
			"zeta":                "https://zeta.example/index.json",
			"alpha":               "https://alpha.example/index.json",
		},
	}
	cands := marketSourceCandidates(mSrc, galleryMirrorJSDelivr)
	wantURLs := []string{
		mSrc.Mirrors[galleryMirrorJSDelivr],
		mSrc.Mirrors[RuiCMirrorAtomGit],
		mSrc.Mirrors[RuiCMirrorGitHub],
		mSrc.Mirrors["alpha"],
		mSrc.Mirrors["zeta"],
		mSrc.URL,
	}
	gotURLs := make([]string, 0, len(cands))
	for _, c := range cands {
		gotURLs = append(gotURLs, c.url)
	}
	if !reflect.DeepEqual(gotURLs, wantURLs) {
		t.Fatalf("marketSourceCandidates order mismatch:\n got: %v\nwant: %v", gotURLs, wantURLs)
	}
}

func TestMarketHost429CooldownAndMirrorFailover(t *testing.T) {
	ClearMarketCache()
	ResetMarketHostCooldowns()
	origNow := marketNow
	origTTL := marketHostCooldownTTL
	t.Cleanup(func() {
		marketNow = origNow
		marketHostCooldownTTL = origTTL
		ClearMarketCache()
		ResetMarketHostCooldowns()
	})

	var mu sync.Mutex
	curTime := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)
	marketNow = func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return curTime
	}
	advance := func(d time.Duration) {
		mu.Lock()
		curTime = curTime.Add(d)
		mu.Unlock()
	}
	marketHostCooldownTTL = 60 * time.Second

	var atomHits, jsdHits, atomReturnOK atomic.Int32
	atomSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomHits.Add(1)
		if atomReturnOK.Load() == 1 {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"format":1,"galleries":[{"id":"atom-ok","name":"Atom OK","source":{"type":"json","url":"https://example.com/a.json"}}]}`))
			return
		}
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer atomSrv.Close()

	jsdSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		jsdHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"format":1,"galleries":[{"id":"jsd-ok","name":"JSD OK","source":{"type":"json","url":"https://example.com/j.json"}}]}`))
	}))
	defer jsdSrv.Close()

	src := MarketSource{
		ID:      "official",
		Enabled: true,
		URL:     jsdSrv.URL + "/index.json",
		Mirrors: map[string]string{
			RuiCMirrorAtomGit:     atomSrv.URL + "/index.json",
			galleryMirrorJSDelivr: jsdSrv.URL + "/index.json",
		},
	}

	// 1. First fetch hits atomgit -> 429 triggers host cooldown -> immediately falls back to jsdelivr.
	idx, activeMirror, activeURL, err := FetchMarketIndexForSource(context.Background(), src, RuiCMirrorAtomGit, true)
	if err != nil {
		t.Fatalf("expected failover success, got err: %v", err)
	}
	if activeMirror != galleryMirrorJSDelivr || activeURL != jsdSrv.URL+"/index.json" || len(idx.Galleries) != 1 || idx.Galleries[0].ID != "jsd-ok" {
		t.Fatalf("unexpected failover result: mirror=%q url=%q idx=%+v", activeMirror, activeURL, idx)
	}
	if atomHits.Load() != 1 || jsdHits.Load() != 1 {
		t.Fatalf("expected atom=1 jsd=1 after first fetch, got atom=%d jsd=%d", atomHits.Load(), jsdHits.Load())
	}

	// 2. Subsequent fetches within cooldown must NOT hit the rate-limited atomgit host.
	advance(30 * time.Second)
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, m, _, gerr := FetchMarketIndexForSource(context.Background(), src, RuiCMirrorAtomGit, true)
			if gerr != nil || m != galleryMirrorJSDelivr {
				t.Errorf("expected cooldown skip to %q, got mirror=%q err=%v", galleryMirrorJSDelivr, m, gerr)
			}
		}()
	}
	wg.Wait()
	if atomHits.Load() != 1 {
		t.Fatalf("expected atomgit skipped during cooldown (hits=1), got %d", atomHits.Load())
	}
	if jsdHits.Load() != 5 {
		t.Fatalf("expected 4 additional jsdelivr hits (total=5), got %d", jsdHits.Load())
	}

	// 3. Direct downloadBytes on cooled host skips HTTP completely and falls back in installJSONFromURLs.
	packDir := t.TempDir()
	var packAtomHits, packJsdHits atomic.Int32
	packAtomSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		packAtomHits.Add(1)
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer packAtomSrv.Close()
	packJsdSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		packJsdHits.Add(1)
		_, _ = w.Write([]byte(`{"id":"demo-pack","name":"Demo","items":[]}`))
	}))
	defer packJsdSrv.Close()
	packMeta := MarketPackStatus{ID: "demo-pack", Name: "Demo", SourceType: "json"}
	if _, err := installJSONFromURLs(context.Background(), packDir, []string{packAtomSrv.URL + "/p.json", packJsdSrv.URL + "/p.json"}, packMeta, RuiCMirrorAtomGit); err != nil {
		t.Fatalf("expected installJSONFromURLs failover success, got %v", err)
	}
	if _, err := installJSONFromURLs(context.Background(), packDir, []string{packAtomSrv.URL + "/p.json", packJsdSrv.URL + "/p.json"}, packMeta, RuiCMirrorAtomGit); err != nil {
		t.Fatalf("expected second installJSONFromURLs cooldown skip success, got %v", err)
	}
	if packAtomHits.Load() != 1 || packJsdHits.Load() != 2 {
		t.Fatalf("expected packAtom=1 packJsd=2 with cooldown, got packAtom=%d packJsd=%d", packAtomHits.Load(), packJsdHits.Load())
	}

	// 4. After TTL expires, atomgit is retried and succeeds.
	atomReturnOK.Store(1)
	advance(31 * time.Second)
	idx2, activeMirror2, _, err := FetchMarketIndexForSource(context.Background(), src, RuiCMirrorAtomGit, true)
	if err != nil {
		t.Fatalf("expected recovery after cooldown, got err: %v", err)
	}
	if activeMirror2 != RuiCMirrorAtomGit || len(idx2.Galleries) != 1 || idx2.Galleries[0].ID != "atom-ok" {
		t.Fatalf("unexpected recovery result: mirror=%q idx=%+v", activeMirror2, idx2)
	}
	if atomHits.Load() != 2 {
		t.Fatalf("expected atomgit retried after TTL (hits=2), got %d", atomHits.Load())
	}
}

func TestParseRetryAfter(t *testing.T) {
	now := time.Date(2026, 12, 30, 1, 0, 0, 600_000_000, time.UTC)
	cases := []struct {
		name   string
		header string
		want   time.Duration
	}{
		{name: "empty", header: "", want: marketHostCooldownTTL},
		{name: "whitespace", header: "   ", want: marketHostCooldownTTL},
		{name: "invalid", header: "later", want: marketHostCooldownTTL},
		{name: "negative seconds", header: "-5", want: marketHostCooldownTTL},
		{name: "float seconds", header: "12.5", want: marketHostCooldownTTL},
		{name: "zero seconds clamped to 1s", header: "0", want: time.Second},
		{name: "one second", header: "1", want: time.Second},
		{name: "delta seconds", header: " 120 ", want: 120 * time.Second},
		{name: "max seconds", header: "300", want: 300 * time.Second},
		{name: "above max clamped to 300s", header: "999", want: 300 * time.Second},
		{name: "overflow huge integer clamped to 300s", header: "99999999999999999999999999", want: 300 * time.Second},
		{name: "http date future", header: now.Truncate(time.Second).Add(46 * time.Second).Format(http.TimeFormat), want: 45*time.Second + 400*time.Millisecond},
		{name: "http date sub-second clamped to 1s", header: now.Truncate(time.Second).Add(time.Second).Format(http.TimeFormat), want: time.Second},
		{name: "http date above max clamped to 300s", header: now.Add(10 * time.Minute).UTC().Format(http.TimeFormat), want: 300 * time.Second},
		{name: "http date past", header: now.Add(-10 * time.Second).UTC().Format(http.TimeFormat), want: marketHostCooldownTTL},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := parseRetryAfter(tc.header, now); got != tc.want {
				t.Fatalf("parseRetryAfter(%q) = %v, want %v", tc.header, got, tc.want)
			}
		})
	}
}

func TestBuiltinFallbackGalleriesMirrorsMatchIndex(t *testing.T) {
	wantMirrors := map[string]map[string]string{
		"ruic-poses": {
			RuiCMirrorAtomGit:     StandardRuiCRawBaseAtomGit + "ruic-poses.json?ref=main",
			galleryMirrorOfficial: StandardRuiCPosesOfficialURL,
			RuiCMirrorGitHub:      StandardRuiCRawBaseGitHub + "ruic-poses.json",
		},
		"ruic-costumes": {
			RuiCMirrorAtomGit: StandardRuiCRawBaseAtomGit + "ruic-costumes.json?ref=main",
			RuiCMirrorGitee:   StandardRuiCRawBaseGitee + "ruic-costumes.json",
			RuiCMirrorGitHub:  StandardRuiCRawBaseGitHub + "ruic-costumes.json",
		},
		"ruic-faces": {
			RuiCMirrorAtomGit: StandardRuiCRawBaseAtomGit + "ruic-faces.json?ref=main",
			RuiCMirrorGitee:   StandardRuiCRawBaseGitee + "ruic-faces.json",
			RuiCMirrorGitHub:  StandardRuiCRawBaseGitHub + "ruic-faces.json",
		},
		"hanfu-poses": {
			RuiCMirrorAtomGit: StandardGalleriesRawBaseAtomGit + "hanfu-pose/hanfu-poses.json?ref=main",
			RuiCMirrorGitee:   StandardGalleriesRawBaseGitee + "hanfu-pose/hanfu-poses.json",
			RuiCMirrorGitHub:  StandardGalleriesRawBaseGitHub + "hanfu-pose/hanfu-poses.json",
		},
		"hanfu-costumes": {
			RuiCMirrorAtomGit: StandardGalleriesRawBaseAtomGit + "hanfu-pose/hanfu-costumes.json?ref=main",
			RuiCMirrorGitee:   StandardGalleriesRawBaseGitee + "hanfu-pose/hanfu-costumes.json",
			RuiCMirrorGitHub:  StandardGalleriesRawBaseGitHub + "hanfu-pose/hanfu-costumes.json",
		},
		"hanfu-heads": {
			RuiCMirrorAtomGit: StandardGalleriesRawBaseAtomGit + "hanfu-pose/hanfu-heads.json?ref=main",
			RuiCMirrorGitee:   StandardGalleriesRawBaseGitee + "hanfu-pose/hanfu-heads.json",
			RuiCMirrorGitHub:  StandardGalleriesRawBaseGitHub + "hanfu-pose/hanfu-heads.json",
		},
		"pose-lineart": {
			RuiCMirrorAtomGit: StandardGalleriesRawBaseAtomGit + "pose-lineart/pose-lineart.json?ref=main",
			RuiCMirrorGitee:   StandardGalleriesRawBaseGitee + "pose-lineart/pose-lineart.json",
			RuiCMirrorGitHub:  StandardGalleriesRawBaseGitHub + "pose-lineart/pose-lineart.json",
		},
	}

	fb := BuiltinFallbackGalleries()
	if len(fb) != len(wantMirrors) {
		t.Fatalf("BuiltinFallbackGalleries count = %d, want %d", len(fb), len(wantMirrors))
	}
	for _, g := range fb {
		want, ok := wantMirrors[g.ID]
		if !ok {
			t.Fatalf("unexpected gallery %q in BuiltinFallbackGalleries", g.ID)
		}
		if !reflect.DeepEqual(g.Source.Mirrors, want) {
			t.Fatalf("gallery %q mirrors mismatch:\n got: %v\nwant: %v", g.ID, g.Source.Mirrors, want)
		}
	}

	// Verify ruic-poses includes official URL in fallback candidates.
	var poses MarketGallery
	for _, g := range fb {
		if g.ID == "ruic-poses" {
			poses = g
			break
		}
	}
	cands := candidateSourceURLs(poses.Source, RuiCMirrorAtomGit)
	wantCands := []string{
		StandardRuiCRawBaseAtomGit + "ruic-poses.json?ref=main",
		StandardRuiCPosesOfficialURL,
		StandardRuiCRawBaseGitHub + "ruic-poses.json",
	}
	if !reflect.DeepEqual(cands, wantCands) {
		t.Fatalf("ruic-poses candidateSourceURLs mismatch:\n got: %v\nwant: %v", cands, wantCands)
	}
}
