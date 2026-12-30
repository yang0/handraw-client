// Package server is the local JSON API behind the window. It listens on
// 127.0.0.1 only and checks a per-run token so other local programs and web
// pages cannot drive it.
package server

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yang0/handraw-client/internal/appdir"
	"github.com/yang0/handraw-client/internal/dshbridge"
	"github.com/yang0/handraw-client/internal/galleries"
	"github.com/yang0/handraw-client/internal/harnesses"
	"github.com/yang0/handraw-client/internal/jobs"
	"github.com/yang0/handraw-client/internal/plugins"
	"github.com/yang0/handraw-client/internal/profile"
	"github.com/yang0/handraw-client/internal/prompt"
	"github.com/yang0/handraw-client/internal/promptpacks"
	"github.com/yang0/handraw-client/internal/providers"
	"github.com/yang0/handraw-client/internal/resources"
	"github.com/yang0/handraw-client/internal/secrets"
	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/site"
	"github.com/yang0/handraw-client/internal/skills"
	"github.com/yang0/handraw-client/internal/store"
	"github.com/yang0/handraw-client/internal/telemetry"
	"github.com/yang0/handraw-client/internal/updater"
	"github.com/yang0/handraw-client/internal/viral"
)

// Host is what the native shell provides (windows, clipboard, browser).
type Host interface {
	OpenURL(url string) error
	OpenPath(path string) error
	CopyImage(path string) error
	CopyFile(path string) error
	CopyText(text string) error
	StartFileDrag(path string) (bool, error)
	ShowMain()
	HideQuick()
	Restart()
	Quit()
	SetHotkey(spec string) error
	SetAutoStart(enabled bool) error
}

// NotifierHost is an optional Host capability for delivering non-intrusive OS
// tray/desktop notifications (#950).
type NotifierHost interface {
	Notify(title, message string) error
}

type nopHost struct{}

func (nopHost) OpenURL(string) error               { return errors.New("no desktop host") }
func (nopHost) OpenPath(string) error              { return errors.New("no desktop host") }
func (nopHost) CopyImage(string) error             { return errors.New("no desktop host") }
func (nopHost) CopyFile(string) error              { return errors.New("no desktop host") }
func (nopHost) CopyText(string) error              { return errors.New("no desktop host") }
func (nopHost) StartFileDrag(string) (bool, error) { return false, errors.New("no desktop host") }
func (nopHost) ShowMain()                          {}
func (nopHost) HideQuick()                         {}
func (nopHost) Restart()                           {}
func (nopHost) Quit()                              {}
func (nopHost) SetHotkey(string) error             { return nil }
func (nopHost) SetAutoStart(bool) error            { return nil }

type Server struct {
	videoTasks        videoTasks
	Version           string
	Token             string
	PluginStaticToken string
	DB                *store.DB
	Site              *site.Client
	Jobs              *jobs.Manager
	Updater           *updater.Updater
	Telemetry         *telemetry.Client
	Plugins           *plugins.Runtime
	Skills            *skills.Manager
	skillStages       *skills.StageStore
	Galleries         *galleries.Registry
	PromptPacks       *promptpacks.Registry
	viralRadarMu      sync.Mutex
	ViralRadar        *viral.RadarService
	viralTranscriptMu sync.Mutex
	viralTranscripts  map[string]*viralTranscriptJobState
	viralCacheMu      sync.RWMutex
	viralCacheItems   []viral.Item
	viralCacheValid   bool
	viralCacheDB      *store.DB
	viralCacheGen     uint64
	DSH               *dshbridge.Manager
	Host              Host
	Web               fs.FS // embedded UI
	PackDir           string
	Bundled           string // pack shipped next to the program (first run)
	Log               *slog.Logger

	mux                  *http.ServeMux
	events               *hub
	remix                pendingRemix
	login                *loginState
	dlMu                 sync.Mutex
	pendingDL            *DeepLinkIntent
	cacheMu              sync.Mutex
	cache                map[string]cached
	officialCatalogMu    sync.Mutex
	officialImageMu      sync.Mutex
	swrMu                sync.Mutex
	swrMem               map[string]swrCacheEntry
	swrRefreshing        map[string]bool
	pluginInstallMu      sync.Mutex
	pluginInstalls       map[string]*pluginInstallTask
	sizeProbeMu          sync.Mutex
	quotaNotifyMu        sync.Mutex
	nowFn                func() time.Time
	sizeProbing          map[string]bool
	syncResMu            sync.Mutex
	lastActiveUnix       atomic.Int64
	autoShare            *autoShareManager
	packImg              *packImageFetcher
	galleryThumbs        *galleryThumbsPack
	remoteBreakerMu      sync.Mutex
	remoteBreakers       map[string]*remoteHostBreaker
	remoteNegMu          sync.Mutex
	remoteNegCache       map[string]remoteNegEntry
	discoverRefreshMu    sync.Mutex
	discoverRefreshing   bool
	discoverPageCacheMu  sync.Mutex
	discoverPageCache    map[string]discoveryPageCacheEntry
	windvaneRefreshMu    sync.Mutex
	windvaneRefreshing   bool
	activitiesRefreshMu  sync.Mutex
	activitiesRefreshing bool
	plazaCacheMu         sync.Mutex
	plazaCache           map[string]plazaFeedCacheEntry
	plazaRefreshing      map[string]bool
	novelProjMu          sync.Mutex
	topicEditorMu        sync.Mutex
	briefingMu           sync.Mutex
	briefingJob          *BriefingJobProgress
	briefingChatFn       briefingChatFunc // optional test hook for deterministic briefing unit tests (#929)
	assetKitMu           sync.Mutex
	assetKitMigrated     atomic.Bool
	XHSBatch             *XHSBatchRunner
	Publisher            *PublishBroker
	approvalMu           sync.Mutex
	approvals            *articleApprovalBroker
	exportDownloadsMu    sync.Mutex
	exportDownloads      map[string]exportDownloadEntry
	volcTTSEndpoint      string // test override for Volcengine Seed-TTS 2.0 endpoint (#340)
	volcArkAudioEndpoint string // test override for Volcengine Ark Seed-Audio-1.5 endpoint (#342)
	addr                 string
	shutdownDone         chan struct{}
}

type cached struct {
	at   time.Time
	data json.RawMessage
}

func New(version string) *Server {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	pb := make([]byte, 24)
	_, _ = rand.Read(pb)
	tok := hex.EncodeToString(b)
	plugTok := hex.EncodeToString(pb)
	if plugTok == tok {
		_, _ = rand.Read(pb)
		plugTok = hex.EncodeToString(pb)
	}
	s := &Server{
		Version:           version,
		Token:             tok,
		PluginStaticToken: plugTok,
		Skills:            skills.New(appdir.Skills()),
		Galleries:         galleries.New(),
		PromptPacks:       promptpacks.New(),
		DSH:               dshbridge.New(filepath.Join(appdir.Cache(), "dsh-bridge")),
		events:            newHub(),
		login:             &loginState{},
		cache:             map[string]cached{},
		swrMem:            map[string]swrCacheEntry{},
		swrRefreshing:     map[string]bool{},
		pluginInstalls:    map[string]*pluginInstallTask{},
		sizeProbing:       map[string]bool{},
		packImg:           newPackImageFetcher(defaultPackImgConcurrency),
		Host:              nopHost{},
		Log:               slog.Default(),
	}
	_ = s.Skills.EnsureBuiltin()
	s.Galleries.OnChange = func() {
		s.Emit("galleries", map[string]any{"updated": true})
	}
	s.PromptPacks.OnChange = func() {
		s.Emit("prompt_packs", map[string]any{"updated": true})
	}
	s.XHSBatch = newXHSBatchRunner(s)
	s.Publisher = newPublishBroker(s)
	s.approvals = newArticleApprovalBroker()
	s.lastActiveUnix.Store(time.Now().Unix())
	return s
}

const (
	bgSyncActiveInterval = 30 * time.Minute
	bgSyncIdleThreshold  = 15 * time.Minute
	bgSyncIdleInterval   = 2 * time.Hour
	bgSyncCheckTick      = 5 * time.Minute
	bgSyncDirtyMinGap    = 5 * time.Minute
)

func jitteredBgSyncInterval(seed string) time.Duration {
	// Spread clients across [24m, 36m] around bgSyncActiveInterval (30m ±20%) to avoid synchronized bursts (#276).
	var h uint32 = 2166136261
	for i := 0; i < len(seed); i++ {
		h ^= uint32(seed[i])
		h *= 16777619
	}
	offsetSec := int64(h%721) - 360 // [-360s, +360s] = ±6m
	return bgSyncActiveInterval + time.Duration(offsetSec)*time.Second
}

func shouldRunBackgroundSync(now, lastSync, lastActive time.Time, hasDirty bool, activeInterval time.Duration) bool {
	if lastSync.IsZero() {
		return true
	}
	elapsed := now.Sub(lastSync)
	if elapsed < 0 {
		return false
	}
	if hasDirty && elapsed >= bgSyncDirtyMinGap {
		return true
	}
	if !lastActive.IsZero() && now.Sub(lastActive) >= bgSyncIdleThreshold {
		return elapsed >= bgSyncIdleInterval
	}
	if activeInterval <= 0 {
		activeInterval = bgSyncActiveInterval
	}
	return elapsed >= activeInterval
}

func (s *Server) touchActivity(path string) {
	if path == "/api/events" || path == "/api/queue" || path == "/api/update" {
		return
	}
	s.lastActiveUnix.Store(time.Now().Unix())
}

func (s *Server) hasDirtySyncDocs() bool {
	if s.DB == nil {
		return false
	}
	dirty, err := s.DB.HasDirtyDocKinds("style", "layout", "recipe")
	return err == nil && dirty
}

// Emit pushes an event to every open page.
func (s *Server) Emit(kind string, data any) {
	if kind == "novel_video_progress" && !s.videoTasks.progress(data) {
		return
	}
	if kind == "work_updated" || kind == "run" {
		s.invalidateWorksHealthCache()
	}
	if kind == "job" {
		if ev, ok := data.(jobs.Event); ok {
			if ev.Status == "done" || ev.Status == "failed" || ev.Status == "canceled" {
				s.invalidateWorksHealthCache()
			}
			if ev.Type == "image" && ev.Status == "done" && ev.RunID != "" {
				s.maybeWritebackCoverPK(ev.RunID)
			}
		}
	}
	s.events.send(kind, data)
}

// Pack returns the current pack with the user's own styles and layouts merged in.
func (s *Server) Pack() *resources.Pack {
	p := resources.Current()
	if p == nil {
		return nil
	}
	styles, layouts := s.customResources()
	if len(styles) == 0 && len(layouts) == 0 {
		return p
	}
	return p.WithCustom(styles, layouts)
}

func (s *Server) Rules() prompt.Rules {
	if p := resources.Current(); p != nil {
		return prompt.RulesFrom(p.Rules)
	}
	return prompt.DefaultRules()
}

// DefaultPort is the fixed loopback port shared with the Chrome clipper
// extension so pairing survives client restarts without reconfiguring (#98).
const DefaultPort = 18520

// Listen starts the API on the requested loopback port (falling back to
// nearby ports or an ephemeral port only if already in use) and returns its base URL.
func (s *Server) Listen(ctx context.Context, port int) (string, error) {
	s.routes()
	var (
		ln  net.Listener
		err error
	)
	if port > 0 {
		for offset := 0; offset < 3; offset++ {
			ln, err = net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port+offset))
			if err == nil {
				break
			}
		}
	}
	if ln == nil {
		ln, err = net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return "", err
		}
	}
	s.addr = "http://" + ln.Addr().String()
	s.initGalleryThumbsPack()
	if s.XHSBatch != nil {
		s.XHSBatch.SetParentContext(ctx)
		s.XHSBatch.RecoverOnStartup()
	}
	if s.DSH != nil {
		s.DSH.SetHostEndpoint(s.addr, s.Token)
	}
	if r := s.viralRadar(); r != nil {
		r.Start(ctx)
	}
	s.startBriefingScheduler(ctx)
	srv := &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 10 * time.Second}
	shutdownDone := make(chan struct{})
	s.shutdownDone = shutdownDone
	go func() {
		defer close(shutdownDone)
		<-ctx.Done()
		// Close SSE hub first so open /api/events streams disconnect immediately
		// and http.Server.Shutdown does not wait for idle EventSource clients (#995).
		if s.events != nil {
			s.events.Close()
		}
		s.StopAutoShare()
		if s.DSH != nil {
			s.DSH.StopWithTimeout(500 * time.Millisecond)
		}
		if s.galleryThumbs != nil {
			_ = s.galleryThumbs.Close()
		}
		sh, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
		defer cancel()
		_ = srv.Shutdown(sh)
	}()
	go func() { _ = srv.Serve(ln) }()
	if s.DSH != nil && s.Plugins != nil {
		go func() { _ = s.SyncDSH(ctx) }()
	}
	s.prewarmWorksHealth(ctx)
	s.StartGalleryPrewarm(ctx)
	go s.warmOfficialGallery(ctx)
	s.StartContentPrewarm(ctx)
	// Extension galleries are installed on demand by the user from the Gallery
	// Market (https://github.com/yang0/handraw-galleries) rather than auto-installed
	// on startup (#122).
	// Automatic background sync of website catalog (official/exclusive/community)
	// and personal cloud styles/layouts on startup + adaptive 30m active / 2h idle cadence (#220, #236, #276).
	go func() {
		var lastSync time.Time
		activeInterval := jitteredBgSyncInterval(s.Token)
		runSyncPass := func(initial bool) {
			if s.Site == nil {
				return
			}
			lastSync = time.Now()
			st := settings.Get()
			if st.AutoSyncResources {
				cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
				snap := s.communityCatalog(cctx, true)
				minePulled := 0
				if s.Site.LoggedIn() {
					if mRes, mErr := s.syncResourcesInternal(cctx); mErr == nil {
						if p, ok := mRes["pulled"].(int); ok {
							minePulled = p
						}
					}
				}
				cancel()
				if len(snap.Styles) > 0 || len(snap.Layouts) > 0 || len(snap.HiddenIDs) > 0 || minePulled > 0 {
					s.Emit("resources_changed", map[string]any{
						"communityStyles":  len(snap.Styles),
						"communityLayouts": len(snap.Layouts),
						"minePulled":       minePulled,
					})
				}
			}
			if initial && s.Site.LoggedIn() {
				s.ScanEnabledAutoShareCategories()
			}
		}
		t := time.NewTimer(5 * time.Second)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
		runSyncPass(true)
		ticker := time.NewTicker(bgSyncCheckTick)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				lastAct := time.Unix(s.lastActiveUnix.Load(), 0)
				hasDirty := s.Site != nil && s.Site.LoggedIn() && s.hasDirtySyncDocs()
				if shouldRunBackgroundSync(now, lastSync, lastAct, hasDirty, activeInterval) {
					runSyncPass(false)
				}
			}
		}
	}()
	// Background non-blocking check for built-in Handraw Skill updates.
	if s.Skills != nil {
		go func() {
			t := time.NewTimer(4 * time.Second)
			defer t.Stop()
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			st := settings.Get()
			if !st.AutoCheckUpdate && !st.AutoSyncResources {
				return
			}
			cctx, cancel := context.WithTimeout(ctx, 12*time.Second)
			defer cancel()
			if st.AutoSyncResources {
				if sk, changed, err := s.Skills.Update(cctx, skills.BuiltinHandrawSkillID); err == nil && changed {
					s.Emit("skills", map[string]any{"updated": true, "changed": true, "id": sk.ID, "version": sk.Version})
				}
				return
			}
			if res, err := s.Skills.CheckUpdate(cctx, skills.BuiltinHandrawSkillID); err == nil && res.UpdateAvailable {
				s.Emit("skills", map[string]any{"checked": true, "id": res.ID, "latestVersion": res.LatestVersion})
			}
		}()
	}
	return s.addr, nil
}

// SyncDSH reconciles the optional Node DSH sidecar with enabled DSH plugins.
func (s *Server) SyncDSH(ctx context.Context) error {
	if s.DSH == nil || s.Plugins == nil {
		return nil
	}
	st := settings.Get()
	list := s.Plugins.ListCommunity(st.Plugins)
	return s.DSH.Sync(ctx, list)
}

func (s *Server) Addr() string { return s.addr }

// Handler wraps routes with the token guard. Pages get the token from boot.js.
func (s *Server) Handler() http.Handler {
	if s.mux == nil {
		s.routes()
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		// DNS rebinding: a page on a foreign name that resolves to 127.0.0.1
		// must not even receive the UI (which carries the token cookie) (#171).
		if !isLocalHostHeader(r.Host) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		// Allow paired Chrome extension ("手绘风灵感捕手") to call ONLY the
		// dedicated local clip endpoints with X-Handraw-Clip-Token (#73).
		if isClipBridgePath(r.URL.Path) {
			if o := r.Header.Get("Origin"); isClipOrigin(o) {
				w.Header().Set("Access-Control-Allow-Origin", o)
				w.Header().Set("Access-Control-Allow-Headers", "Content-Type, X-Handraw-Clip-Token, X-Handraw-Token, X-Handraw-Worker-Version")
				w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
				w.Header().Set("Vary", "Origin")
			}
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			if !s.authorizedClip(r) {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			s.mux.ServeHTTP(w, r)
			return
		}
		// Allow paired Chrome extension ("手绘风多平台发布助手") to connect ONLY to
		// its dedicated loopback WebSocket, ping, and scoped job-media endpoints (#279).
		if isPublisherBridgePath(r.URL.Path) {
			if o := r.Header.Get("Origin"); isClipOrigin(o) {
				w.Header().Set("Access-Control-Allow-Origin", o)
				w.Header().Set("Access-Control-Allow-Headers", "Content-Type, X-Handraw-Publish-Token, X-Handraw-Token")
				w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
				w.Header().Set("Vary", "Origin")
			}
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			if !s.authorizedPublisher(r) {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			s.mux.ServeHTTP(w, r)
			return
		}
		if s.DSH != nil && s.DSH.MatchRoute(r.URL.Path) {
			if !s.authorized(r) {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			s.DSH.ServeHTTP(w, r)
			return
		}
		// Short-lived capability-token ZIP export download (#923): allows direct
		// browser <a href="/api/images/export-download?token=..."> downloads
		// without X-Handraw-Token while still enforcing local Host & Origin.
		if r.Method == http.MethodGet && r.URL.Path == "/api/images/export-download" {
			if o := r.Header.Get("Origin"); o != "" && o != "null" && !isLocalOrigin(o) {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			if !s.authorized(r) && strings.TrimSpace(r.URL.Query().Get("token")) == "" {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			s.touchActivity(r.URL.Path)
			s.mux.ServeHTTP(w, r)
			return
		}
		// Sandboxed plugin iframes use an isolated read-only PluginStaticToken so
		// ?t= in iframe.src never exposes the master API s.Token (#985).
		if strings.HasPrefix(r.URL.Path, "/files/plugin/") {
			if !s.authorizedPluginStatic(r) {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			s.mux.ServeHTTP(w, r)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/files/") {
			if !s.authorized(r) {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			// Writes must carry the token in a custom header. Browsers cannot
			// attach one cross-site without a CORS preflight, which this server
			// never approves, so a page that somehow learned the token still
			// cannot use form/text-plain "simple" requests (#171).
			if isStateChanging(r.Method) && r.Header.Get("X-Handraw-Token") == "" {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			if strings.HasPrefix(r.URL.Path, "/api/") {
				s.touchActivity(r.URL.Path)
			}
		}
		s.mux.ServeHTTP(w, r)
	})
}

func (s *Server) authorized(r *http.Request) bool {
	// Refuse requests from other sites (DNS rebinding / CSRF).
	if !isLocalHostHeader(r.Host) {
		return false
	}
	if o := r.Header.Get("Origin"); o != "" && o != "null" && !isLocalOrigin(o) {
		return false
	}
	tok := r.Header.Get("X-Handraw-Token")
	if tok == "" {
		tok = r.URL.Query().Get("t")
	}
	if tok == "" {
		if c, err := r.Cookie("hw"); err == nil {
			tok = c.Value
		}
	}
	return tok != "" && subtle.ConstantTimeCompare([]byte(tok), []byte(s.Token)) == 1
}

func (s *Server) authorizedPluginStatic(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	if !isLocalHostHeader(r.Host) {
		return false
	}
	if o := r.Header.Get("Origin"); o != "" && o != "null" && !isLocalOrigin(o) {
		return false
	}
	if s.PluginStaticToken != "" {
		tok := r.Header.Get("X-Handraw-Plugin-Token")
		if tok == "" {
			tok = r.URL.Query().Get("t")
		}
		if tok != "" && subtle.ConstantTimeCompare([]byte(tok), []byte(s.PluginStaticToken)) == 1 {
			return true
		}
	}
	return s.authorized(r)
}

func isClipBridgePath(p string) bool {
	return p == "/api/inspirations/clip/remix" ||
		p == "/api/inspirations/clip" ||
		p == "/api/inspirations/clip/ping" ||
		p == "/api/viral/clip" ||
		p == "/api/viral/clip/video" ||
		p == "/api/viral/radar/worker/next" ||
		p == "/api/viral/radar/worker/report" ||
		p == "/api/viral/radar/worker/auth-heartbeat" ||
		p == "/api/viral/deepfetch/worker/next" ||
		p == "/api/viral/deepfetch/worker/progress" ||
		p == "/api/viral/deepfetch/worker/report" ||
		p == "/api/viral/bookmarks/worker/next" ||
		p == "/api/viral/bookmarks/worker/progress" ||
		p == "/api/viral/bookmarks/worker/report"
}

func (s *Server) authorizedClip(r *http.Request) bool {
	if !isLocalHostHeader(r.Host) {
		return false
	}
	if s.authorized(r) {
		return true
	}
	if o := r.Header.Get("Origin"); o != "" && o != "null" && !isClipOrigin(o) {
		return false
	}
	clipTok := strings.TrimSpace(r.Header.Get("X-Handraw-Clip-Token"))
	expected := settings.EnsureClipToken()
	return clipTok != "" && expected != "" && subtle.ConstantTimeCompare([]byte(clipTok), []byte(expected)) == 1
}

// ---------- helpers ----------

type apiError struct {
	Status int
	Msg    string
	Code   string
	Extra  map[string]any
}

func (e *apiError) Error() string { return e.Msg }

func bad(msg string) error      { return &apiError{Status: 400, Msg: msg} }
func notFound(msg string) error { return &apiError{Status: 404, Msg: msg} }
func conflict(msg string) error { return &apiError{Status: 409, Msg: msg, Code: "conflict"} }

type handler func(w http.ResponseWriter, r *http.Request) (any, error)

func (s *Server) h(fn handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				s.Log.Error("panic", "path", r.URL.Path, "err", rec)
				if s.Telemetry != nil {
					s.Telemetry.ReportError(telemetry.ErrorReport{
						Category: "http_panic",
						Severity: "critical",
						Source:   "backend",
						Route:    telemetry.NormalizeRoute(r.Method, r.URL.Path),
						Status:   500,
						Message:  fmt.Sprint(rec),
						Stack:    string(debug.Stack()),
					})
				}
				writeJSON(w, 500, map[string]any{"error": fmt.Sprint("内部错误：", rec)})
			}
		}()
		out, err := fn(w, r)
		if err != nil {
			status := 500
			code := ""
			var ae *apiError
			var se *site.APIError
			var sne *site.NetworkError
			var pe *providers.APIError
			var he *harnesses.CLIError
			switch {
			case errors.As(err, &ae):
				status, code = ae.Status, ae.Code
			case errors.As(err, &he):
				status, code = he.Status, he.Code
				if status < 400 {
					status = 502
				}
			case errors.As(err, &sne):
				if sne.Timeout {
					status, code = http.StatusGatewayTimeout, "site_timeout"
				} else {
					status, code = http.StatusBadGateway, "site_unreachable"
				}
			case errors.As(err, &pe):
				status = pe.Status
				if status < 400 {
					status = 502
				}
				switch status {
				case http.StatusUnauthorized, http.StatusForbidden:
					code = "provider_auth_failed"
				case http.StatusNotFound:
					code = "provider_not_found"
				case http.StatusTooManyRequests:
					code = "provider_rate_limited"
				default:
					code = "provider_error"
				}
			case errors.As(err, &se):
				status, code = se.Status, se.Code
				if status == http.StatusUnauthorized {
					if code == "" || code == "unauthorized" || code == "invalid_token" || code == "token_expired" {
						code = "login_required"
					}
					if s.Site != nil && s.Site.LoggedIn() {
						_ = secrets.Delete(secrets.SiteToken)
						s.invalidateCommunityCache()
						s.Emit("account", map[string]any{
							"loggedIn": false,
							"expired":  true,
							"siteBase": s.Site.Base(),
						})
					}
				} else if status < 400 {
					status = 502
				}
			case errors.Is(err, store.ErrNotFound):
				status = 404
			}
			payload := map[string]any{"error": err.Error(), "code": code}
			if ae != nil {
				for k, v := range ae.Extra {
					payload[k] = v
				}
			}
			if se != nil {
				for k, v := range extractSiteAPIErrorExtra(se, s.siteBaseURL()) {
					payload[k] = v
				}
			}
			isClientCanceled := errors.Is(err, context.Canceled) || errors.Is(r.Context().Err(), context.Canceled)
			if status >= 400 && status != http.StatusUnauthorized && !isClientCanceled && !strings.HasPrefix(r.URL.Path, "/api/telemetry") && s.Log != nil {
				s.Log.Warn("api_error", "method", r.Method, "path", r.URL.Path, "status", status, "code", code, "err", err.Error())
			}
			if status >= 500 && !isClientCanceled && code != "harness_timeout" && code != "site_timeout" && code != "site_unreachable" && s.Telemetry != nil && !strings.HasPrefix(r.URL.Path, "/api/telemetry") {
				s.Telemetry.ReportError(telemetry.ErrorReport{
					Category: "http_5xx",
					Severity: "error",
					Source:   "backend",
					Route:    telemetry.NormalizeRoute(r.Method, r.URL.Path),
					Status:   status,
					Message:  err.Error(),
				})
			}
			writeJSON(w, status, payload)
			return
		}
		if out == nil {
			return // handler wrote the response itself
		}
		writeJSON(w, 200, out)
	}
}

type statusCaptureWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusCaptureWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusCaptureWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(p)
}

// observeMedia wraps non-JSON file/media proxy routes so panics, 5xx, 429, and
// internal /files/remote 403 host rejections are captured without leaking local
// file paths or query strings (#194).
func (s *Server) observeMedia(routeName string, fn http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cw := &statusCaptureWriter{ResponseWriter: w}
		defer func() {
			if rec := recover(); rec != nil {
				s.Log.Error("media panic", "route", routeName, "err", rec)
				if s.Telemetry != nil {
					s.Telemetry.ReportError(telemetry.ErrorReport{
						Category: "http_panic",
						Severity: "critical",
						Source:   "backend",
						Route:    routeName,
						Status:   500,
						Message:  fmt.Sprint(rec),
						Stack:    string(debug.Stack()),
					})
				}
				if cw.status == 0 {
					http.Error(w, "internal error", http.StatusInternalServerError)
				}
			}
		}()
		fn(cw, r)
		if s.Telemetry == nil {
			return
		}
		st := cw.status
		if st == 0 {
			st = http.StatusOK
		}
		isRemoteHost403 := routeName == "GET /files/remote" && st == http.StatusForbidden
		if cw.Header().Get("X-Handraw-Circuit") == "open" || r.Context().Err() != nil {
			return
		}
		if st >= 500 || st == http.StatusTooManyRequests || isRemoteHost403 {
			dom := ""
			if routeName == "GET /files/remote" {
				rawInner := strings.TrimSpace(r.URL.Query().Get("url"))
				if strings.HasPrefix(rawInner, "/") && s.Site != nil {
					dom = telemetry.SanitizeDomain(s.Site.Base())
				} else {
					dom = telemetry.SanitizeDomain(rawInner)
				}
			} else if routeName == "GET /files/pack" {
				dom = "pack"
			} else if routeName == "GET /files/local" {
				dom = "local"
			}
			sev := "warn"
			msg := fmt.Sprintf("%s returned HTTP %d", routeName, st)
			if up := strings.TrimSpace(cw.Header().Get("X-Handraw-Upstream-Status")); up != "" {
				msg += " (upstream " + up + ")"
			}
			s.Telemetry.ReportError(telemetry.ErrorReport{
				Category: "media_proxy_err",
				Severity: sev,
				Source:   "backend",
				Route:    routeName,
				Domain:   dom,
				Status:   st,
				Message:  msg,
			})
		}
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if raw, ok := v.(json.RawMessage); ok {
		_, _ = w.Write(raw)
		return
	}
	_ = json.NewEncoder(w).Encode(v)
}

func decode(r *http.Request, v any) error {
	b, err := io.ReadAll(io.LimitReader(r.Body, 64<<20))
	if err != nil {
		return bad("读取请求失败")
	}
	if len(b) == 0 {
		return nil
	}
	if err := json.Unmarshal(b, v); err != nil {
		return bad("请求格式错误：" + err.Error())
	}
	return nil
}

func qint(r *http.Request, name string, def int) int {
	if v, err := strconv.Atoi(r.URL.Query().Get(name)); err == nil {
		return v
	}
	return def
}

type ok struct {
	OK bool `json:"ok"`
}

var okv = ok{OK: true}

// ---------- file serving ----------

// validateAllowedLocalFile verifies that path resolves inside one of the
// server's allowed local media roots or is a registered safe media path (#873).
func (s *Server) validateAllowedLocalFile(path string) (string, os.FileInfo, int) {
	clean, err := filepath.Abs(strings.TrimSpace(path))
	if err != nil || strings.TrimSpace(path) == "" {
		return "", nil, http.StatusNotFound
	}
	curSettings := settings.Get()
	allowed := []string{curSettings.WorksDir, s.PackDir, filepath.Dir(s.DBPathHint()), appdir.Galleries(), officialGalleryDir()}
	if p := strings.TrimSpace(curSettings.CanvasProjectDir); p != "" {
		allowed = append(allowed, p)
	}
	allowed = append(allowed, curSettings.CanvasProjectDirs...)
	allowed = append(allowed, curSettings.LegacyWorksDirs...)
	if tk := profile.TukuDir(); tk != "" {
		allowed = append(allowed, tk)
	}
	if p := resources.Current(); p != nil {
		allowed = append(allowed, p.ImageRoot)
	}
	okRoot := false
	for _, a := range allowed {
		if a == "" {
			continue
		}
		aa, _ := filepath.Abs(a)
		if strings.HasPrefix(strings.ToLower(clean), strings.ToLower(aa)+string(os.PathSeparator)) {
			okRoot = true
			break
		}
	}
	if !okRoot && isSafeRegisteredMediaExt(clean) && s.DB != nil && s.DB.HasImagePath(clean) {
		okRoot = true
	}
	if !okRoot {
		return "", nil, http.StatusForbidden
	}
	st, err := os.Stat(clean)
	if err != nil || st.IsDir() {
		return "", nil, http.StatusNotFound
	}
	return clean, st, http.StatusOK
}

// serveFile serves a local file only if it is inside one of the allowed roots.
func (s *Server) serveLocal(w http.ResponseWriter, r *http.Request, path string) {
	clean, st, status := s.validateAllowedLocalFile(path)
	if status == http.StatusForbidden {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if status != http.StatusOK {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", localCacheControl(r))
	if isActiveDocumentExt(clean) {
		// Library folders can hold downloaded gallery content; an HTML/SVG file
		// opened directly must not run as a same-origin page with the token (#171).
		w.Header().Set("Content-Security-Policy", "sandbox")
	} else if reqW := qint(r, "w", 0); reqW > 0 {
		if serveLocalPreview(w, r, clean, st, reqW) {
			return
		}
	}
	if r.Header.Get("Range") == "" && checkLocalETagNotModified(w, r, localFileETag(st)) {
		return
	}
	http.ServeFile(w, r, clean)
}

// isSafeRegisteredMediaExt limits the DB-registered historical work fallback
// in serveLocal to static media extensions so non-media files are never exposed (#860).
func isSafeRegisteredMediaExt(p string) bool {
	switch strings.ToLower(filepath.Ext(p)) {
	case ".png", ".jpg", ".jpeg", ".webp", ".gif", ".bmp", ".mp4", ".mov", ".webm", ".mp3", ".wav", ".m4a":
		return true
	}
	return false
}

// isActiveDocumentExt reports file types a browser would execute script in
// when opened directly.
func isActiveDocumentExt(p string) bool {
	switch strings.ToLower(filepath.Ext(p)) {
	case ".html", ".htm", ".xhtml", ".svg", ".svgz", ".xml", ".xsl", ".mht", ".mhtml":
		return true
	}
	return false
}

// DBPathHint is the data root (library images live there).
func (s *Server) DBPathHint() string {
	return filepath.Join(dataRoot(), "x")
}
