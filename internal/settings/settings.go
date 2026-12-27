// Package settings keeps the user's preferences in settings.json.
// Secrets (site token, API keys) never go here; see package secrets.
package settings

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/appdir"
	"github.com/yang0/handraw-client/internal/harnesses"
	"github.com/yang0/handraw-client/internal/mcpclient"
)

// Provider is a user-configured image and/or text/vision API. Its key lives in the keyring.
type Provider struct {
	ID             string  `json:"id"`
	Name           string  `json:"name"`
	Kind           string  `json:"kind"`    // "openai" (OpenAI compatible)
	Purpose        string  `json:"purpose"` // "all" (mixed), "image", or "text" (legacy)
	BaseURL        string  `json:"baseUrl"`
	ImageProtocol  string  `json:"imageProtocol,omitempty"`  // "auto" (default) | "images" | "chat" (#390)
	MaxConcurrency int     `json:"maxConcurrency,omitempty"` // 0 => follow global pool; 1 => sequential anti-429; max 15 (#390)
	Models         []Model `json:"models"`
	Enabled        bool    `json:"enabled"`
}

// EffectiveImageProtocol normalizes the configured image generation transport protocol (#390).
func (p Provider) EffectiveImageProtocol() string {
	switch strings.ToLower(strings.TrimSpace(p.ImageProtocol)) {
	case "images", "image":
		return "images"
	case "chat", "chat_completions":
		return "chat"
	default:
		return "auto"
	}
}

const MaxImageConcurrency = 15

// EffectiveMaxConcurrency returns the explicit per-provider concurrent image job cap
// (1..15), or 0 when following the global worker pool (#390).
func (p Provider) EffectiveMaxConcurrency() int {
	if p.MaxConcurrency <= 0 {
		return 0
	}
	if p.MaxConcurrency > MaxImageConcurrency {
		return MaxImageConcurrency
	}
	return p.MaxConcurrency
}

// Model is one model the user picked from a provider's catalog.
type Model struct {
	ID          string   `json:"id"`
	Label       string   `json:"label"`
	Kind        string   `json:"kind,omitempty"`  // "image" | "text" (empty falls back to Provider.Purpose)
	Sizes       []string `json:"sizes,omitempty"` // e.g. 1024x1024
	PriceCents  int      `json:"priceCents,omitempty"`
	CanEdit     bool     `json:"canEdit"`
	CanRefImage bool     `json:"canRefImage"`
	CanVision   bool     `json:"canVision,omitempty"`
}

// EffectiveModelKind returns "image" or "text" for a model under provider p,
// remaining backward-compatible with legacy provider-level Purpose settings.
func (p Provider) EffectiveModelKind(m Model) string {
	k := strings.ToLower(strings.TrimSpace(m.Kind))
	if k == "image" {
		return "image"
	}
	if k == "text" || k == "vision" {
		return "text"
	}
	purp := strings.ToLower(strings.TrimSpace(p.Purpose))
	if purp == "text" || purp == "vision" {
		return "text"
	}
	if purp == "image" {
		return "image"
	}
	return "text"
}

// ImageModels returns the subset of models configured for image generation.
func (p Provider) ImageModels() []Model {
	out := []Model{}
	for _, m := range p.Models {
		if p.EffectiveModelKind(m) == "image" {
			out = append(out, m)
		}
	}
	return out
}

// TextModels returns the subset of models configured for text / vision chat.
func (p Provider) TextModels() []Model {
	out := []Model{}
	for _, m := range p.Models {
		if p.EffectiveModelKind(m) == "text" {
			out = append(out, m)
		}
	}
	return out
}

// MarketSource is one subscribed Format 1 extension market index.json URL
// shared across plugins, skills, and galleries (#180).
type MarketSource struct {
	ID       string            `json:"id"`
	Name     string            `json:"name"`
	URL      string            `json:"url"`
	Mirrors  map[string]string `json:"mirrors,omitempty"`
	Official bool              `json:"official,omitempty"`
	Enabled  bool              `json:"enabled"`
}

// Type aliases preserve backward compatibility for existing callers across packages.
type (
	PluginMarketSource     = MarketSource
	SkillMarketSource      = MarketSource
	GalleryMarketSource    = MarketSource
	PromptPackMarketSource = MarketSource
)

func officialMarket(id, name, githubRepo, atomGitRepo string) []MarketSource {
	gh := "https://raw.githubusercontent.com/" + githubRepo + "/main/index.json"
	ag := "https://api.atomgit.com/api/v5/repos/" + atomGitRepo + "/raw/index.json?ref=main"
	return []MarketSource{
		{
			ID:   id,
			Name: name,
			URL:  gh,
			Mirrors: map[string]string{
				"atomgit": ag,
				"github":  gh,
			},
			Official: true,
			Enabled:  true,
		},
	}
}

func backfillOfficialMarkets(markets, defaults []MarketSource) []MarketSource {
	if len(markets) == 0 {
		return defaults
	}
	if len(defaults) == 0 {
		return markets
	}
	def := defaults[0]
	for i := range markets {
		if markets[i].ID == def.ID && strings.EqualFold(strings.TrimSpace(markets[i].URL), def.URL) {
			if len(markets[i].Mirrors) == 0 {
				markets[i].Mirrors = map[string]string{
					"atomgit": def.Mirrors["atomgit"],
					"github":  def.Mirrors["github"],
				}
			} else {
				// Seamlessly migrate legacy Gitee mirror entries on official sources (#960).
				delete(markets[i].Mirrors, "gitee")
				if strings.TrimSpace(markets[i].Mirrors["atomgit"]) == "" {
					markets[i].Mirrors["atomgit"] = def.Mirrors["atomgit"]
				}
				if strings.TrimSpace(markets[i].Mirrors["github"]) == "" {
					markets[i].Mirrors["github"] = def.Mirrors["github"]
				}
			}
		}
	}
	return markets
}

// DefaultPluginMarkets returns the built-in official plugin market sources.
func DefaultPluginMarkets() []PluginMarketSource {
	return officialMarket("handraw-official", "手绘风官方插件市场", "yang0/handraw-plugins", "yang0/handraw-plugins")
}

// DefaultSkillMarkets returns the built-in official AI Skills market sources.
func DefaultSkillMarkets() []SkillMarketSource {
	return officialMarket("handraw-skills-official", "手绘风官方 Skills 市场", "yang0/handraw-skills", "yang0/handraw-skills")
}

// DefaultGalleryMarkets returns the built-in official extension gallery market sources.
func DefaultGalleryMarkets() []GalleryMarketSource {
	return officialMarket("handraw-galleries-official", "手绘风官方图库市场", "yang0/handraw-galleries", "yang0/handraw-galleries")
}

// DefaultPromptPackMarkets returns the built-in official extension prompt pack market sources (#480).
func DefaultPromptPackMarkets() []PromptPackMarketSource {
	return officialMarket("handraw-prompt-packs-official", "手绘风官方提示词库市场", "yang0/handraw-prompt-packs", "yang0/handraw-prompt-packs")
}

type Settings struct {
	SiteBase          string   `json:"siteBase"`
	WorksDir          string   `json:"worksDir"`
	LegacyWorksDirs   []string `json:"legacyWorksDirs,omitempty"`
	CanvasProjectDir  string   `json:"canvasProjectDir,omitempty"`
	CanvasProjectDirs []string `json:"canvasProjectDirs,omitempty"`
	ArticleVaultDir   string   `json:"articleVaultDir,omitempty"`
	ArticleVaultDirs  []string `json:"articleVaultDirs,omitempty"`
	NovelProjectDir   string   `json:"novelProjectDir,omitempty"`
	NovelProjectDirs  []string `json:"novelProjectDirs,omitempty"`
	Theme             string   `json:"theme"` // light | dark | system
	AutoSyncResources bool     `json:"autoSyncResources"`
	AutoCheckUpdate   bool     `json:"autoCheckUpdate"`
	// AutoUpdateMode controls desktop auto-updates: "auto" (silent download &
	// apply on quit, default), "notify" (check & notify only), or "off" (#182).
	AutoUpdateMode              string                   `json:"autoUpdateMode,omitempty"`
	CostLimitCents              int                      `json:"costLimitCents"`
	DefaultModel                string                   `json:"defaultModel"`                          // "site:<id>" or "<providerId>:<modelId>"
	DefaultModelMigratedVersion string                   `json:"defaultModelMigratedVersion,omitempty"` // one-time migration marker (#309)
	DefaultTextModel            string                   `json:"defaultTextModel"`                      // "", "site:auto", "site:<id>", "<providerId>:<modelId>", or "harness:<id>"
	DefaultVisionModel          string                   `json:"defaultVisionModel"`                    // "", "site:auto", "site:<id>", or "<providerId>:<modelId>"
	QuickShotHotkey             string                   `json:"quickShotHotkey"`
	QuickShotEnabled            bool                     `json:"quickShotEnabled"`
	MinimizeToTray              bool                     `json:"minimizeToTray"`
	LaunchAtLogin               bool                     `json:"launchAtLogin"`
	Providers                   []Provider               `json:"providers"`
	Harnesses                   []harnesses.Config       `json:"harnesses,omitempty"`   // local CLI AI harness overrides & custom CLIs (#119)
	MCPServers                  []mcpclient.ServerConfig `json:"mcpServers,omitempty"`  // user-configured stdio/http MCP servers (#436)
	SceneModels                 map[string]string        `json:"sceneModels,omitempty"` // per-scene text/planning model overrides (#119)
	Plugins                     map[string]bool          `json:"plugins"`
	PluginConfig                map[string]any           `json:"pluginConfig"`
	PreferredMarketMirror       string                   `json:"preferredMarketMirror,omitempty"` // atomgit | github (#127, #960)
	PluginMarkets               []PluginMarketSource     `json:"pluginMarkets,omitempty"`
	GalleryMarkets              []GalleryMarketSource    `json:"galleryMarkets,omitempty"`
	PromptPackMarkets           []PromptPackMarketSource `json:"promptPackMarkets,omitempty"`
	SkillMarkets                []SkillMarketSource      `json:"skillMarkets,omitempty"`
	LastRecipeID                string                   `json:"lastRecipeId"`
	Onboarded                   bool                     `json:"onboarded"`
	// KeepSiteGenerationsPrivate stops website-model images from being
	// published to the community automatically (the website default is public).
	KeepSiteGenerationsPrivate bool `json:"keepSiteGenerationsPrivate"`
	// AutoShare configures opt-in automatic community publishing with a 30s grace
	// buffer, reference-image privacy guardrail, and per-category default prices (#220).
	AutoShare AutoShareConfig `json:"autoShare"`
	// AutoShareOnboarded records whether the user has seen the first-run
	// auto-publish welcome prompt (#220).
	AutoShareOnboarded bool `json:"autoShareOnboarded,omitempty"`
	// AuthOnboarded records whether the user has completed or dismissed the
	// first-run register/login welcome guide (#375).
	AuthOnboarded bool `json:"authOnboarded,omitempty"`
	// AutoGenerateMultiPlan opts into immediately starting image generation
	// after multi-image chat-plan instead of pausing on the storyboard review grid (#377).
	AutoGenerateMultiPlan bool `json:"autoGenerateMultiPlan,omitempty"`
	// ClipToken authenticates the local Chrome Inspiration Clipper extension (#73).
	ClipToken string `json:"clipToken,omitempty"`
	// PublishToken authenticates the local Chrome Multi-Platform Publisher extension (#279).
	PublishToken string `json:"publishToken,omitempty"`
	// TelemetryDisabled opts out of anonymous desktop usage telemetry (#174).
	// Default is true (opt-in only after explicit first-run consent, #191).
	TelemetryDisabled bool `json:"telemetryDisabled"`
	// TelemetryID is a locally generated random anonymous identifier (dc_...).
	TelemetryID string `json:"telemetryId,omitempty"`
	// PrivacyConsentVersion records which privacy/usage notice the user accepted (#191).
	PrivacyConsentVersion string `json:"privacyConsentVersion,omitempty"`
	// PrivacyConsentAt records the RFC3339 timestamp of the user's consent decision.
	PrivacyConsentAt string `json:"privacyConsentAt,omitempty"`
	// DesktopShortcutVersion records the app version for which desktop shortcut
	// presence was last verified (first run and once after each update, #292).
	DesktopShortcutVersion string `json:"desktopShortcutVersion,omitempty"`
	// MainWindow remembers the desktop main window's last size, position, and
	// maximized state across restarts (#301).
	MainWindow *WindowBounds `json:"mainWindow,omitempty"`
	// ASR configures speech-to-text transcription channel (site Volcengine relay
	// or optional BYOK OpenAI-compatible /v1/audio/transcriptions, #606).
	ASR ASRConfig `json:"asr,omitempty"`
	// HideNsfw controls the community inspiration plaza 18+/borderline safe filter (#641).
	// Nil defaults to true (safe mode ON).
	HideNsfw *bool `json:"hideNsfw,omitempty"`
}

// HideNsfwEnabled returns whether 18+/borderline inspiration filtering is enabled (defaults to true, #641).
func (s Settings) HideNsfwEnabled() bool {
	if s.HideNsfw == nil {
		return true
	}
	return *s.HideNsfw
}

// ASRConfig stores non-secret speech-to-text preferences (custom API key lives in OS keyring, #606).
type ASRConfig struct {
	Mode    string `json:"mode,omitempty"`    // "site" (default) | "custom"
	BaseURL string `json:"baseUrl,omitempty"` // OpenAI-compatible base URL (e.g. https://api.siliconflow.cn/v1)
	Model   string `json:"model,omitempty"`   // e.g. FunAudioLLM/SenseVoiceSmall or doubao-asr-2.0
	AutoPay bool   `json:"autoPay,omitempty"` // Skip confirmation dialog for site official-price ASR
}

// WindowBounds stores the main desktop window's last DIP position, size, and
// maximized flag (#301).
type WindowBounds struct {
	X         int  `json:"x"`
	Y         int  `json:"y"`
	Width     int  `json:"width"`
	Height    int  `json:"height"`
	Maximized bool `json:"maximized,omitempty"`
}

// AutoShareCategory configures opt-in automatic sharing & default pricing for
// one asset kind (#220).
type AutoShareCategory struct {
	Enabled      bool `json:"enabled"`
	DefaultPrice int  `json:"defaultPrice"`
}

// AutoShareConfig controls opt-in automatic community sharing with a grace
// buffer, privacy guardrails, and per-category default point pricing (#220).
type AutoShareConfig struct {
	Enabled      bool              `json:"enabled"`
	DelaySeconds int               `json:"delaySeconds"` // 0 | 30 (default) | 120
	SkipWithRefs bool              `json:"skipWithRefs"` // default true
	Works        AutoShareCategory `json:"works"`        // allowed: 1, 2, 3, 5, 10, 20; default 2
	Inspirations AutoShareCategory `json:"inspirations"` // 1..20; default 2
	Styles       AutoShareCategory `json:"styles"`       // 1..500; default 5
	Layouts      AutoShareCategory `json:"layouts"`      // 1..500; default 5
}

// DefaultAutoShare returns the safe opt-in defaults for auto-sharing (#220).
func DefaultAutoShare() AutoShareConfig {
	return AutoShareConfig{
		Enabled:      false,
		DelaySeconds: 30,
		SkipWithRefs: true,
		Works:        AutoShareCategory{Enabled: false, DefaultPrice: 2},
		Inspirations: AutoShareCategory{Enabled: false, DefaultPrice: 2},
		Styles:       AutoShareCategory{Enabled: false, DefaultPrice: 5},
		Layouts:      AutoShareCategory{Enabled: false, DefaultPrice: 5},
	}
}

// ValidWorkPrice reports whether p is an allowed community work price tier.
func ValidWorkPrice(p int) bool {
	switch p {
	case 1, 2, 3, 5, 10, 20:
		return true
	default:
		return false
	}
}

// ValidAutoShareDelay reports whether sec is an allowed grace-period delay.
func ValidAutoShareDelay(sec int) bool {
	return sec == 0 || sec == 30 || sec == 120
}

// NormalizeAutoShare clamps missing or out-of-range fields back to safe defaults.
// DelaySeconds (30s) and SkipWithRefs (true) are fixed safety guardrails, and
// Enabled is derived solely from the 4 independent category switches (#220).
func NormalizeAutoShare(in AutoShareConfig) AutoShareConfig {
	def := DefaultAutoShare()
	in.DelaySeconds = 30
	in.SkipWithRefs = true
	if !ValidWorkPrice(in.Works.DefaultPrice) {
		in.Works.DefaultPrice = def.Works.DefaultPrice
	}
	if in.Inspirations.DefaultPrice < 1 || in.Inspirations.DefaultPrice > 20 {
		in.Inspirations.DefaultPrice = def.Inspirations.DefaultPrice
	}
	if in.Styles.DefaultPrice < 1 || in.Styles.DefaultPrice > 500 {
		in.Styles.DefaultPrice = def.Styles.DefaultPrice
	}
	if in.Layouts.DefaultPrice < 1 || in.Layouts.DefaultPrice > 500 {
		in.Layouts.DefaultPrice = def.Layouts.DefaultPrice
	}
	in.Enabled = in.Works.Enabled || in.Inspirations.Enabled || in.Styles.Enabled || in.Layouts.Enabled
	return in
}

// CurrentPrivacyConsentVersion identifies the active first-run privacy & usage notice (#191).
const CurrentPrivacyConsentVersion = "2026-11"

// DefaultSiteImageModelRef is the recommended built-in site image model across all tabs (#309).
const DefaultSiteImageModelRef = "site:gpt-image-2.6"

// CurrentDefaultModelMigration marks the one-time automatic upgrade of legacy
// empty or site:gpt-image-2.5 defaults to site:gpt-image-2.6 (#309).
const CurrentDefaultModelMigration = "gpt-image-2.6"

// HasPrivacyConsent reports whether the user has explicitly accepted the first-run notice.
func (s Settings) HasPrivacyConsent() bool {
	return strings.TrimSpace(s.PrivacyConsentVersion) != ""
}

func Defaults() Settings {
	return Settings{
		SiteBase:                    "https://handraw-style.com",
		WorksDir:                    appdir.DefaultWorks(),
		Theme:                       "light",
		AutoSyncResources:           true,
		AutoCheckUpdate:             true,
		AutoUpdateMode:              "auto",
		CostLimitCents:              200,
		DefaultModel:                DefaultSiteImageModelRef,
		DefaultModelMigratedVersion: CurrentDefaultModelMigration,
		QuickShotHotkey:             "Alt+Space",
		QuickShotEnabled:            true,
		MinimizeToTray:              true,
		LaunchAtLogin:               false,
		TelemetryDisabled:           true,
		SceneModels:                 map[string]string{},
		Plugins:                     map[string]bool{},
		PluginConfig:                map[string]any{},
		PreferredMarketMirror:       "atomgit",
		PluginMarkets:               DefaultPluginMarkets(),
		GalleryMarkets:              DefaultGalleryMarkets(),
		PromptPackMarkets:           DefaultPromptPackMarkets(),
		SkillMarkets:                DefaultSkillMarkets(),
		AutoShare:                   DefaultAutoShare(),
	}
}

var (
	mu  sync.Mutex
	cur *Settings
)

// Get returns a copy of the current settings, loading them once.
func Get() Settings {
	mu.Lock()
	defer mu.Unlock()
	if cur == nil {
		s := load()
		cur = &s
	}
	return clone(*cur)
}

// Update applies fn to the settings and saves them atomically.
func Update(fn func(*Settings) error) (Settings, error) {
	mu.Lock()
	defer mu.Unlock()
	if cur == nil {
		s := load()
		cur = &s
	}
	next := clone(*cur)
	if err := fn(&next); err != nil {
		return clone(*cur), err
	}
	if err := save(next); err != nil {
		return clone(*cur), err
	}
	cur = &next
	return clone(next), nil
}

// Reset drops the cache (tests).
func Reset() { mu.Lock(); cur = nil; mu.Unlock() }

func newClipToken() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return "hwc_" + hex.EncodeToString(b)
}

// EnsureClipToken returns the persisted Chrome clipper pairing token, creating
// one on first use (#73).
func EnsureClipToken() string {
	st := Get()
	if tok := strings.TrimSpace(st.ClipToken); tok != "" {
		return tok
	}
	tok := newClipToken()
	_, _ = Update(func(s *Settings) error {
		if strings.TrimSpace(s.ClipToken) == "" {
			s.ClipToken = tok
		} else {
			tok = strings.TrimSpace(s.ClipToken)
		}
		return nil
	})
	return tok
}

// RotateClipToken replaces the pairing token for the Chrome clipper extension.
func RotateClipToken() (string, error) {
	tok := newClipToken()
	_, err := Update(func(s *Settings) error {
		s.ClipToken = tok
		return nil
	})
	return tok, err
}

func newPublishToken() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return "hwp_" + hex.EncodeToString(b)
}

// EnsurePublishToken returns the persisted Chrome publisher pairing token,
// creating one on first use (#279).
func EnsurePublishToken() string {
	st := Get()
	if tok := strings.TrimSpace(st.PublishToken); tok != "" {
		return tok
	}
	tok := newPublishToken()
	_, _ = Update(func(s *Settings) error {
		if strings.TrimSpace(s.PublishToken) == "" {
			s.PublishToken = tok
		} else {
			tok = strings.TrimSpace(s.PublishToken)
		}
		return nil
	})
	return tok
}

// RotatePublishToken replaces the pairing token for the Chrome publisher extension.
func RotatePublishToken() (string, error) {
	tok := newPublishToken()
	_, err := Update(func(s *Settings) error {
		s.PublishToken = tok
		return nil
	})
	return tok, err
}

func newTelemetryID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return "dc_" + hex.EncodeToString(b)
}

// EnsureTelemetryID returns a persisted random anonymous device ID for opt-in
// desktop usage statistics, creating one on first use (#174).
func EnsureTelemetryID() string {
	st := Get()
	if id := strings.TrimSpace(st.TelemetryID); id != "" {
		return id
	}
	id := newTelemetryID()
	_, _ = Update(func(s *Settings) error {
		if strings.TrimSpace(s.TelemetryID) == "" {
			s.TelemetryID = id
		} else {
			id = strings.TrimSpace(s.TelemetryID)
		}
		return nil
	})
	return id
}

// NormalizeAutoUpdateMode maps raw mode + legacy AutoCheckUpdate boolean into
// one of "auto", "notify", or "off" (#182).
func NormalizeAutoUpdateMode(raw string, legacyAutoCheck bool) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "auto":
		return "auto"
	case "notify":
		return "notify"
	case "off":
		return "off"
	default:
		if !legacyAutoCheck {
			return "off"
		}
		return "auto"
	}
}

// NormalizeMarketMirror maps empty or legacy "gitee" values to "atomgit"
// while keeping explicit "github" (#960).
func NormalizeMarketMirror(raw string) string {
	if strings.EqualFold(strings.TrimSpace(raw), "github") {
		return "github"
	}
	return "atomgit"
}

// EffectiveAutoUpdateMode returns the normalized auto-update mode.
func (s Settings) EffectiveAutoUpdateMode() string {
	return NormalizeAutoUpdateMode(s.AutoUpdateMode, s.AutoCheckUpdate)
}

func clone(s Settings) Settings {
	b, _ := json.Marshal(s)
	var out Settings
	_ = json.Unmarshal(b, &out)
	if out.Plugins == nil {
		out.Plugins = map[string]bool{}
	}
	if out.SceneModels == nil {
		out.SceneModels = map[string]string{}
	}
	if out.PluginConfig == nil {
		out.PluginConfig = map[string]any{}
	}
	out.PreferredMarketMirror = NormalizeMarketMirror(out.PreferredMarketMirror)
	out.AutoUpdateMode = NormalizeAutoUpdateMode(out.AutoUpdateMode, out.AutoCheckUpdate)
	out.AutoCheckUpdate = out.AutoUpdateMode != "off"
	out.PluginMarkets = backfillOfficialMarkets(out.PluginMarkets, DefaultPluginMarkets())
	out.GalleryMarkets = backfillOfficialMarkets(out.GalleryMarkets, DefaultGalleryMarkets())
	out.PromptPackMarkets = backfillOfficialMarkets(out.PromptPackMarkets, DefaultPromptPackMarkets())
	out.SkillMarkets = backfillOfficialMarkets(out.SkillMarkets, DefaultSkillMarkets())
	out.AutoShare = NormalizeAutoShare(out.AutoShare)
	return out
}

func load() Settings {
	s := Defaults()
	b, err := os.ReadFile(appdir.Settings())
	if err != nil {
		return s
	}
	// Clear AutoUpdateMode and default-model migration markers before unmarshaling
	// so legacy files accurately trigger one-time migrations instead of inheriting Defaults().
	s.AutoUpdateMode = ""
	s.DefaultModel = ""
	s.DefaultModelMigratedVersion = ""
	if err := json.Unmarshal(b, &s); err != nil {
		// Keep the broken file for the user; start from defaults.
		_ = os.Rename(appdir.Settings(), appdir.Settings()+".broken")
		return Defaults()
	}
	if s.SiteBase == "" {
		s.SiteBase = Defaults().SiteBase
	}
	if s.WorksDir == "" {
		s.WorksDir = appdir.DefaultWorks()
	}
	s.PreferredMarketMirror = NormalizeMarketMirror(s.PreferredMarketMirror)
	s.AutoUpdateMode = NormalizeAutoUpdateMode(s.AutoUpdateMode, s.AutoCheckUpdate)
	s.AutoCheckUpdate = s.AutoUpdateMode != "off"
	s.PluginMarkets = backfillOfficialMarkets(s.PluginMarkets, DefaultPluginMarkets())
	s.GalleryMarkets = backfillOfficialMarkets(s.GalleryMarkets, DefaultGalleryMarkets())
	s.PromptPackMarkets = backfillOfficialMarkets(s.PromptPackMarkets, DefaultPromptPackMarkets())
	s.SkillMarkets = backfillOfficialMarkets(s.SkillMarkets, DefaultSkillMarkets())
	s.AutoShare = NormalizeAutoShare(s.AutoShare)
	dirty := false
	if !testing.Testing() {
		if healPollutedSettings(&s, isLoopbackAddrListening) {
			dirty = true
		}
		if healUnwritableWorksDir(&s, appdir.ProbeDirWritable) {
			dirty = true
		}
	}
	if s.DefaultModelMigratedVersion != CurrentDefaultModelMigration {
		curDef := strings.TrimSpace(s.DefaultModel)
		if curDef == "" || strings.EqualFold(curDef, "site:gpt-image-2.5") {
			s.DefaultModel = DefaultSiteImageModelRef
		}
		s.DefaultModelMigratedVersion = CurrentDefaultModelMigration
		dirty = true
	}
	if dirty {
		_ = save(s)
	}
	return s
}

func isLoopbackAddrListening(addr string) bool {
	conn, err := net.DialTimeout("tcp", addr, 150*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

func isLoopbackHostname(host string) bool {
	h := strings.ToLower(strings.TrimSpace(strings.Trim(host, "[]")))
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	if ip := net.ParseIP(h); ip != nil {
		return ip.IsLoopback()
	}
	return false
}

func isGoTestTempSegment(seg string) bool {
	if len(seg) < 10 || !strings.HasPrefix(seg, "Test") {
		return false
	}
	// Go testing.T.TempDir names directories Test<UpperName><digits>
	b := seg[4]
	if b < 'A' || b > 'Z' {
		return false
	}
	last := seg[len(seg)-1]
	return last >= '0' && last <= '9'
}

func isTempDirPath(raw string) bool {
	p := strings.TrimSpace(raw)
	if p == "" {
		return false
	}
	norm := strings.ToLower(strings.ReplaceAll(filepath.Clean(p), `\`, "/"))
	if strings.Contains(norm, "/temp/") || strings.Contains(norm, "/tmp/") || strings.Contains(norm, "/var/folders/") {
		return true
	}
	if tmpRoot := strings.TrimSpace(os.TempDir()); tmpRoot != "" {
		tmpNorm := strings.ToLower(strings.ReplaceAll(filepath.Clean(tmpRoot), `\`, "/"))
		if norm == tmpNorm || strings.HasPrefix(norm, tmpNorm+"/") {
			return true
		}
	}
	return false
}

func isTempTestDirPath(raw string) bool {
	p := strings.TrimSpace(raw)
	if p == "" || !isTempDirPath(p) {
		return false
	}
	for _, seg := range strings.Split(strings.ReplaceAll(filepath.Clean(p), `\`, "/"), "/") {
		if isKnownTestOutputSegment(seg) {
			return true
		}
	}
	return false
}

func isDeletedTempTestPath(raw string) bool {
	p := strings.TrimSpace(raw)
	if p == "" {
		return false
	}
	if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
		return false
	}
	return isTempTestDirPath(p)
}

func isKnownTestOutputSegment(seg string) bool {
	low := strings.ToLower(strings.TrimSpace(seg))
	return (len(seg) > 4 && (strings.HasPrefix(seg, "TestRun") || strings.HasPrefix(seg, "TestSite") || isGoTestTempSegment(seg))) ||
		strings.HasPrefix(low, "handraw-test-") || strings.HasPrefix(low, "hw") ||
		low == "demo-vault" || low == "sync-test-vault" || low == "harness-vault"
}

func isKnownTestOutputPath(raw string) bool {
	p := strings.TrimSpace(raw)
	if p == "" {
		return false
	}
	for _, seg := range strings.Split(strings.ReplaceAll(filepath.Clean(p), `\`, "/"), "/") {
		if isKnownTestOutputSegment(seg) {
			return true
		}
	}
	return false
}

// healPollutedSettings repairs settings.json fields accidentally overwritten by
// historical un-isolated `go test` runs (ephemeral dead 127.0.0.1 httptest
// SiteBase, deleted t.TempDir() WorksDir, or deleted temp test vaults) (#313).
func healPollutedSettings(s *Settings, probeLoopback func(addr string) bool) bool {
	if s == nil {
		return false
	}
	dirty := false
	defBase := Defaults().SiteBase
	if curBase := strings.TrimSpace(s.SiteBase); curBase != "" && !strings.EqualFold(curBase, defBase) {
		if strings.TrimSpace(os.Getenv("HANDRAW_ALLOW_LOCAL_SITE")) == "" {
			if u, err := url.Parse(curBase); err == nil && isLoopbackHostname(u.Hostname()) {
				port := u.Port()
				if port == "" {
					if strings.EqualFold(u.Scheme, "https") {
						port = "443"
					} else {
						port = "80"
					}
				}
				alive := false
				if probeLoopback != nil {
					alive = probeLoopback(net.JoinHostPort(u.Hostname(), port))
				}
				if !alive {
					s.SiteBase = defBase
					dirty = true
				}
			}
		}
	}

	defWorks := appdir.DefaultWorks()
	if !strings.EqualFold(filepath.Clean(s.WorksDir), filepath.Clean(defWorks)) && (isKnownTestOutputPath(s.WorksDir) || isTempTestDirPath(s.WorksDir)) {
		// Like a manual directory switch, keep existing works readable after
		// repairing the output location. Never grant access to a temp parent.
		prev := filepath.Clean(strings.TrimSpace(s.WorksDir))
		if filepath.IsAbs(prev) && !strings.EqualFold(prev, filepath.Clean(os.TempDir())) {
			if info, err := os.Lstat(prev); err == nil && info.IsDir() && info.Mode()&os.ModeSymlink == 0 {
				s.LegacyWorksDirs = appendUniqueDirSetting(s.LegacyWorksDirs, prev)
			}
		}
		s.WorksDir = defWorks
		dirty = true
	}

	if len(s.LegacyWorksDirs) > 0 {
		kept := make([]string, 0, len(s.LegacyWorksDirs))
		for _, ld := range s.LegacyWorksDirs {
			if isDeletedTempTestPath(ld) {
				dirty = true
				continue
			}
			kept = append(kept, ld)
		}
		s.LegacyWorksDirs = kept
	}

	if len(s.CanvasProjectDirs) > 0 {
		kept := make([]string, 0, len(s.CanvasProjectDirs))
		for _, pd := range s.CanvasProjectDirs {
			if isDeletedTempTestPath(pd) {
				dirty = true
				continue
			}
			kept = append(kept, pd)
		}
		s.CanvasProjectDirs = kept
	}
	if isDeletedTempTestPath(s.CanvasProjectDir) {
		s.CanvasProjectDir = ""
		dirty = true
	}

	if len(s.ArticleVaultDirs) > 0 {
		kept := make([]string, 0, len(s.ArticleVaultDirs))
		for _, vd := range s.ArticleVaultDirs {
			if isDeletedTempTestPath(vd) {
				dirty = true
				continue
			}
			kept = append(kept, vd)
		}
		s.ArticleVaultDirs = kept
	}
	if isDeletedTempTestPath(s.ArticleVaultDir) {
		if len(s.ArticleVaultDirs) > 0 {
			s.ArticleVaultDir = s.ArticleVaultDirs[0]
		} else {
			s.ArticleVaultDir = ""
		}
		dirty = true
	}
	if len(s.NovelProjectDirs) > 0 {
		kept := make([]string, 0, len(s.NovelProjectDirs))
		for _, nd := range s.NovelProjectDirs {
			if isDeletedTempTestPath(nd) {
				dirty = true
				continue
			}
			kept = append(kept, nd)
		}
		s.NovelProjectDirs = kept
	}
	if isDeletedTempTestPath(s.NovelProjectDir) {
		if len(s.NovelProjectDirs) > 0 {
			s.NovelProjectDir = s.NovelProjectDirs[0]
		} else {
			s.NovelProjectDir = ""
		}
		dirty = true
	}
	return dirty
}

func appendUniqueDirSetting(list []string, dir string) []string {
	dir = filepath.Clean(strings.TrimSpace(dir))
	if dir == "" {
		return list
	}
	for _, existing := range list {
		if strings.EqualFold(filepath.Clean(strings.TrimSpace(existing)), dir) {
			return list
		}
	}
	return append(list, dir)
}

func healUnwritableWorksDir(s *Settings, probe func(string) bool) bool {
	if s == nil || probe == nil {
		return false
	}
	cur := strings.TrimSpace(s.WorksDir)
	if cur != "" && probe(cur) {
		return false
	}
	var candidates []string
	if def := appdir.DefaultWorks(); def != "" {
		candidates = append(candidates, def)
	}
	candidates = append(candidates, appdir.WorksFallbackCandidates()...)
	for _, cand := range candidates {
		cand = strings.TrimSpace(cand)
		if cand == "" || (cur != "" && strings.EqualFold(filepath.Clean(cand), filepath.Clean(cur))) {
			continue
		}
		if probe(cand) {
			if cur != "" {
				if st, err := os.Stat(cur); err == nil && st.IsDir() {
					s.LegacyWorksDirs = appendUniqueDirSetting(s.LegacyWorksDirs, cur)
				}
			}
			s.WorksDir = cand
			return true
		}
	}
	return false
}

// EnsureWritableWorksDir verifies WorksDir is writable and transparently moves
// it to a writable fallback location if permissions were revoked (#499).
func EnsureWritableWorksDir() (string, error) { return EnsureOutputDir(".") }

// EnsureOutputDir checks the actual output subdirectory under every candidate.
func EnsureOutputDir(rel string) (string, error) {
	if !filepath.IsLocal(rel) {
		return "", errors.New("作品子目录无效")
	}
	updated, err := Update(func(s *Settings) error {
		healUnwritableWorksDir(s, func(root string) bool { return appdir.ProbeDirWritable(filepath.Join(root, rel)) })
		return nil
	})
	return updated.WorksDir, err
}

func sanitizeProductionTempDirs(s *Settings) {
	if s == nil || testing.Testing() {
		return
	}
	if isTempTestDirPath(s.WorksDir) {
		s.WorksDir = appdir.DefaultWorks()
	}
	if len(s.LegacyWorksDirs) > 0 {
		kept := make([]string, 0, len(s.LegacyWorksDirs))
		for _, ld := range s.LegacyWorksDirs {
			if isDeletedTempTestPath(ld) {
				continue
			}
			kept = append(kept, ld)
		}
		s.LegacyWorksDirs = kept
	}
}

func save(s Settings) error {
	sanitizeProductionTempDirs(&s)
	path := appdir.Settings()
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return WriteFileAtomic(path, b)
}

// WriteFileAtomic writes via temp file + rename, keeping a .bak of the old file.
func WriteFileAtomic(path string, data []byte) error {
	if path == "" {
		return errors.New("empty path")
	}
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	tmp := path + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	f.Close()
	if _, err := os.Stat(path); err == nil {
		_ = copyFile(path, path+".bak")
	}
	return os.Rename(tmp, path)
}

func copyFile(src, dst string) error {
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, b, 0o644)
}
