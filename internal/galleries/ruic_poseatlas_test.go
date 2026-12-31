package galleries

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestRuiCPoseAtlasInstallCacheAndUninstall(t *testing.T) {
	var imgHits atomic.Int32
	fakeImg := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a, 0, 0, 0, 0x0d, 'I', 'H', 'D', 'R', 1, 2, 3, 4}

	mockGitee := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/data/poses.json":
			_, _ = w.Write([]byte(`{
				"angles":[
					{"key":"front","names":{"zh":"正面","en":"Front"}},
					{"key":"high","names":{"zh":"俯视","en":"High angle"}},
					{"key":"low","names":{"zh":"仰视","en":"Low angle"}},
					{"key":"side","names":{"zh":"侧面","en":"Side"}},
					{"key":"diagonal","names":{"zh":"斜侧","en":"Three-quarter"}}
				],
				"series":[{"key":"full_std","names":{"zh":"全身单人・标准系"},"short":{"zh":"标准全身"}}],
				"poses":[{
					"id":"full_std_P001","series":"full_std","category":"站姿","no":"P001",
					"names":{"zh":"自然站姿","en":"Natural stance"},
					"variants":[
						{"angle":"low","thumb":"thumbs/p1_low.jpg","full":"img/p1_low.png"},
						{"angle":"front","thumb":"thumbs/p1_front.jpg","full":"img/p1_front.png"},
						{"angle":"side","thumb":"thumbs/p1_side.jpg","full":"img/p1_side.png"},
						{"angle":"diagonal","thumb":"thumbs/p1_diag.jpg","full":"img/p1_diag.png"},
						{"angle":"high","thumb":"thumbs/p1_high.jpg","full":"img/p1_high.png"}
					]
				}]
			}`))
		case "/data/costumes.json":
			_, _ = w.Write([]byte(`{
				"categories":[{"key":"spring","names":{"zh":"春"}}],
				"groups":[{"key":"dress","names":{"zh":"连衣裙"}}],
				"costumes":[{"id":"SPR-0001","cat":"spring","group":"dress","color":"ivory","main":"knit","tags":["ivory","knit"],"thumb":"costume/thumbs/SPR-0001.webp","image":"costume/img/SPR-0001.webp"}]
			}`))
		case "/data/faces.json":
			_, _ = w.Write([]byte(`{
				"sections":[{"key":"face","names":{"zh":"脸部"}}],
				"hairs":[{"key":"short","names":{"zh":"短发"}}],
				"images":[{"id":"abc123456","sec":"face","hair":"short","thumb":"portrait/thumbs/abc123456.webp","full":"portrait/img/abc123456.png","full_remote":""}]
			}`))
		case "/img/p1_high.png", "/thumbs/p1_high.jpg":
			imgHits.Add(1)
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(fakeImg)
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockGitee.Close()

	prevBases := ruicMirrorRawBases
	ruicMirrorRawBases = map[string]string{
		RuiCMirrorGitee:  mockGitee.URL + "/",
		RuiCMirrorGitHub: mockGitee.URL + "/",
	}
	t.Cleanup(func() { ruicMirrorRawBases = prevBases })

	dir := t.TempDir()
	ctx := context.Background()

	// 1. Install all 3 packs using default Gitee mirror
	for _, id := range []string{"ruic-poses", "ruic-costumes", "ruic-faces"} {
		st, err := InstallExternalPack(ctx, dir, id, RuiCMirrorGitee)
		if err != nil {
			t.Fatalf("install %s failed: %v", id, err)
		}
		if !st.Installed || !st.LocalOnly || st.Mirror != RuiCMirrorGitee || st.ItemCount != 1 {
			t.Fatalf("unexpected pack status for %s: %+v", id, st)
		}
	}

	// 2. Load via Registry and verify 5-angle ordering & LocalOnly flag
	reg := New()
	list := reg.List(nil, dir)
	var poseMeta *Meta
	for i := range list {
		if list[i].ID == "ruic-poses" {
			poseMeta = &list[i]
		}
	}
	if poseMeta == nil || !poseMeta.LocalOnly || !poseMeta.MultiVariant || poseMeta.Count != 1 {
		t.Fatalf("unexpected ruic-poses meta: %+v", poseMeta)
	}

	it, ok := reg.Item(nil, "ruic-poses", "full_std_P001", dir)
	if !ok {
		t.Fatalf("expected full_std_P001 item")
	}
	wantOrder := []string{"front", "diagonal", "side", "high", "low"}
	if len(it.Variants) != 5 {
		t.Fatalf("expected 5 angle variants, got %d", len(it.Variants))
	}
	for i, w := range wantOrder {
		if it.Variants[i].Key != w {
			t.Fatalf("variant[%d] = %q, want %q", i, it.Variants[i].Key, w)
		}
	}

	// 3. On-demand cache for 'high' angle full image downloads once, then serves from disk
	target, ok := reg.ResolveImageTarget(nil, "ruic-poses", "full_std_P001", "high", false, dir)
	if !ok || target.CachePath == "" || len(target.RemoteURLs) == 0 {
		t.Fatalf("unexpected ResolveImageTarget: %+v ok=%v", target, ok)
	}
	p1, err := EnsureCachedImage(ctx, target)
	if err != nil || p1 == "" {
		t.Fatalf("EnsureCachedImage 1 failed: %v", err)
	}
	p2, err := EnsureCachedImage(ctx, target)
	if err != nil || p2 != p1 {
		t.Fatalf("EnsureCachedImage 2 failed: %v", err)
	}
	if imgHits.Load() != 1 {
		t.Fatalf("expected exactly 1 upstream download (second from disk cache), got %d", imgHits.Load())
	}

	// 4. Uninstall with purgeCache removes both JSON and cached image file
	if err := UninstallExternalPack(dir, "ruic-poses", true); err != nil {
		t.Fatalf("uninstall failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "ruic-poses.json")); !os.IsNotExist(err) {
		t.Fatalf("expected ruic-poses.json removed")
	}
	if _, err := os.Stat(p1); !os.IsNotExist(err) {
		t.Fatalf("expected cached pose image %s purged", p1)
	}

	// 5. EnsureDefaultExternalPacks respects explicit uninstall opt-out, while auto-installing all 3 on a fresh dir.
	if n := EnsureDefaultExternalPacks(ctx, dir); n != 0 {
		t.Fatalf("expected EnsureDefaultExternalPacks to respect uninstall opt-out, got %d", n)
	}
	freshDir := t.TempDir()
	if n := EnsureDefaultExternalPacks(ctx, freshDir); n != 3 {
		t.Fatalf("expected EnsureDefaultExternalPacks to auto-install all 3 packs on fresh dir, got %d", n)
	}
}

func TestRuiCPoseAtlas429CooldownAndMirrorFallback(t *testing.T) {
	ResetMarketHostCooldowns()
	origNow := marketNow
	prevBases := ruicMirrorRawBases
	t.Cleanup(func() {
		marketNow = origNow
		ruicMirrorRawBases = prevBases
		ResetMarketHostCooldowns()
	})

	var mu sync.Mutex
	curTime := time.Date(2026, 12, 30, 2, 0, 0, 0, time.UTC)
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

	var giteeHits, githubHits atomic.Int32
	fakeImg := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a, 0, 0, 0, 0x0d, 'I', 'H', 'D', 'R', 1, 2, 3, 4}

	giteeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		giteeHits.Add(1)
		w.Header().Set("Retry-After", "120")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer giteeSrv.Close()

	githubSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		githubHits.Add(1)
		switch r.URL.Path {
		case "/data/costumes.json":
			_, _ = w.Write([]byte(`{
				"categories":[{"key":"spring","names":{"zh":"春"}}],
				"groups":[{"key":"dress","names":{"zh":"连衣裙"}}],
				"costumes":[{"id":"SPR-0001","cat":"spring","group":"dress","color":"ivory","main":"knit","tags":["ivory"],"thumb":"costume/thumbs/SPR-0001.webp","image":"costume/img/SPR-0001.webp"}]
			}`))
		default:
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(fakeImg)
		}
	}))
	defer githubSrv.Close()

	ruicMirrorRawBases = map[string]string{
		RuiCMirrorGitee:  giteeSrv.URL + "/",
		RuiCMirrorGitHub: githubSrv.URL + "/",
	}

	dir := t.TempDir()
	ctx := context.Background()

	// 1. fetchBytes hits gitee 429 (Retry-After: 120), marks shared cooldown, falls back to github.
	st, err := InstallExternalPack(ctx, dir, "ruic-costumes", RuiCMirrorGitee)
	if err != nil {
		t.Fatalf("expected fallback install success, got err: %v", err)
	}
	if st.Mirror != RuiCMirrorGitHub || giteeHits.Load() != 1 || githubHits.Load() != 1 {
		t.Fatalf("unexpected first install state: mirror=%q gitee=%d github=%d", st.Mirror, giteeHits.Load(), githubHits.Load())
	}
	if !isMarketHostCoolingDown(giteeSrv.URL + "/data/costumes.json") {
		t.Fatalf("expected shared cooldown active for gitee host")
	}

	// 2. At +91s (past default 90s TTL, still within Retry-After: 120s), gitee is skipped.
	advance(91 * time.Second)
	if _, _, err := downloadBytes(ctx, giteeSrv.URL+"/data/costumes.json", 1024); err == nil || !strings.Contains(err.Error(), "冷却中") {
		t.Fatalf("expected shared downloadBytes cooldown error, got %v", err)
	}
	if _, err := InstallExternalPack(ctx, dir, "ruic-costumes", RuiCMirrorGitee); err != nil {
		t.Fatalf("expected second install failover success, got err: %v", err)
	}
	if giteeHits.Load() != 1 || githubHits.Load() != 2 {
		t.Fatalf("expected gitee skipped during Retry-After 120s cooldown: gitee=%d github=%d", giteeHits.Load(), githubHits.Load())
	}

	// 3. Test fetchImageBytes cooldown & immediate fallback across EnsureCachedImage.
	ResetMarketHostCooldowns()
	var imgGiteeHits, imgGitHubHits atomic.Int32
	imgGiteeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		imgGiteeHits.Add(1)
		w.Header().Set("Retry-After", "15")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer imgGiteeSrv.Close()
	imgGitHubSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		imgGitHubHits.Add(1)
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(fakeImg)
	}))
	defer imgGitHubSrv.Close()

	t1 := ImageTarget{
		CachePath:  filepath.Join(dir, "img1.png"),
		RemoteURLs: []string{imgGiteeSrv.URL + "/1.png", imgGitHubSrv.URL + "/1.png"},
	}
	if _, err := EnsureCachedImage(ctx, t1); err != nil {
		t.Fatalf("expected image fallback success, got %v", err)
	}
	if imgGiteeHits.Load() != 1 || imgGitHubHits.Load() != 1 {
		t.Fatalf("expected imgGitee=1 imgGitHub=1, got gitee=%d github=%d", imgGiteeHits.Load(), imgGitHubHits.Load())
	}
	if !isMarketHostCoolingDown(imgGiteeSrv.URL + "/2.png") {
		t.Fatalf("expected shared cooldown active for image host")
	}

	advance(5 * time.Second)
	t2 := ImageTarget{
		CachePath:  filepath.Join(dir, "img2.png"),
		RemoteURLs: []string{imgGiteeSrv.URL + "/2.png", imgGitHubSrv.URL + "/2.png"},
	}
	if _, err := EnsureCachedImage(ctx, t2); err != nil {
		t.Fatalf("expected second image cooldown skip success, got %v", err)
	}
	if imgGiteeHits.Load() != 1 || imgGitHubHits.Load() != 2 {
		t.Fatalf("expected imgGitee skipped during 15s cooldown: gitee=%d github=%d", imgGiteeHits.Load(), imgGitHubHits.Load())
	}

	advance(11 * time.Second)
	if isMarketHostCoolingDown(imgGiteeSrv.URL + "/3.png") {
		t.Fatalf("expected image host cooldown expired after 16s")
	}
}

func TestRuiCConvertersPreserveSensitiveAndAttribution(t *testing.T) {
	poseRaw := []byte(`{
		"attribution": "RuiC-PoseAtlas test attribution",
		"angles": [{"key":"front","names":{"zh":"正面"}},{"key":"side","names":{"zh":"侧面"}}],
		"series": [{"key":"full_std","names":{"zh":"标准"},"short":{"zh":"标准"}}],
		"poses": [
			{
				"id":"p-safe","series":"full_std","category":"站姿","no":"P1",
				"names":{"zh":"混合姿态"},
				"variants":[
					{"angle":"front","thumb":"t/f_s.jpg","full":"i/f_s.png","sensitive":true},
					{"angle":"side","thumb":"t/s_ok.jpg","full":"i/s_ok.png"}
				]
			},
			{
				"id":"p-sens","series":"full_std","category":"限定","no":"P2",
				"names":{"zh":"敏感姿态"},
				"sensitive":true,
				"variants":[{"angle":"front","thumb":"t/p2.jpg","full":"i/p2.png"}]
			}
		]
	}`)
	poseReg, err := convertRuiCPoses(poseRaw, "https://example.com/", RuiCMirrorGitHub)
	if err != nil {
		t.Fatalf("convertRuiCPoses failed: %v", err)
	}
	if poseReg.Attribution != "RuiC-PoseAtlas test attribution" {
		t.Fatalf("unexpected pose attribution: %q", poseReg.Attribution)
	}
	if poseReg.Items[0].RemoteThumb != "https://example.com/t/s_ok.jpg" || !poseReg.Items[0].Variants[0].Sensitive {
		t.Fatalf("expected pose default thumb to prefer safe side variant while preserving variant sensitive flag: %+v", poseReg.Items[0])
	}
	if !poseReg.Items[1].Sensitive {
		t.Fatalf("expected pose item sensitive flag preserved: %+v", poseReg.Items[1])
	}

	costumeRaw := []byte(`{
		"attribution": "RuiC costumes attribution",
		"costumes": [
			{"id":"c-safe","cat":"daily","group":"coat","thumb":"c/1.webp","image":"c/1.webp"},
			{"id":"c-sens","cat":"lingerie","group":"set","thumb":"c/2.webp","image":"c/2.webp","sensitive":true}
		]
	}`)
	costumeReg, err := convertRuiCCostumes(costumeRaw, "https://example.com/", RuiCMirrorGitHub)
	if err != nil {
		t.Fatalf("convertRuiCCostumes failed: %v", err)
	}
	if costumeReg.Attribution != "RuiC costumes attribution" || costumeReg.Items[0].Sensitive || !costumeReg.Items[1].Sensitive {
		t.Fatalf("unexpected costume conversion: %+v", costumeReg)
	}

	faceRaw := []byte(`{
		"attribution": "RuiC faces attribution",
		"images": [
			{"id":"f-sens","sec":"face","hair":"short","thumb":"f/1.webp","full":"f/1.png","sensitive":true}
		]
	}`)
	faceReg, err := convertRuiCFaces(faceRaw, "https://example.com/", RuiCMirrorGitHub)
	if err != nil {
		t.Fatalf("convertRuiCFaces failed: %v", err)
	}
	if faceReg.Attribution != "RuiC faces attribution" || !faceReg.Items[0].Sensitive {
		t.Fatalf("unexpected face conversion: %+v", faceReg)
	}
}
