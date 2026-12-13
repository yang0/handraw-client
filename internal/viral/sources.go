package viral

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/yang0/handraw-client/internal/netutil"
	"github.com/yang0/handraw-client/internal/ziputil"
)

const (
	DriverRSS      = "rss"
	DriverHTTPJSON = "http-json"
	DriverPack     = "pack"
	DriverCommand  = "command"
	DriverPush     = "push"

	ModeFeed    = "feed"
	ModeSearch  = "search"
	ModeCatalog = "catalog"
	ModePush    = "push"

	manifestFileName = "manifest.json"
	pushItemsFile    = "push-items.json"
	maxFeedItems     = 500
	maxPushItems     = 300
)

var validSourceIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,60}$`)

// InputField declares a runtime query/filter parameter for a source (especially
// mode="search" command or http-json drivers).
type InputField struct {
	Key         string   `json:"key"`
	Label       string   `json:"label"`
	Type        string   `json:"type"` // text | select | multiselect | toggle
	Placeholder string   `json:"placeholder,omitempty"`
	Options     []string `json:"options,omitempty"`
	Default     any      `json:"default,omitempty"`
	Required    bool     `json:"required,omitempty"`
}

// SettingField declares a persistent configuration field for a source.
// Fields with Type="secret" are stored via the host secrets manager and never
// written into manifest.json.
type SettingField struct {
	Key         string `json:"key"`
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	Type        string `json:"type"` // string | secret | bool | int
	Default     any    `json:"default,omitempty"`
	Required    bool   `json:"required,omitempty"`
}

// RequiresSpec declares optional host binary requirements for command drivers.
type RequiresSpec struct {
	Binary     string `json:"binary,omitempty"`
	MinVersion string `json:"minVersion,omitempty"`
}

// PostProcessSpec lets a source request host-side LLM brief generation so
// adapters do not need duplicate LLM API keys.
type PostProcessSpec struct {
	GenerateBrief bool   `json:"generateBrief,omitempty"`
	PromptHint    string `json:"promptHint,omitempty"`
}

// SourceManifest defines one installed Viral Source Extension (manifest.json).
type SourceManifest struct {
	Schema         string           `json:"schema"`
	ID             string           `json:"id"`
	Name           string           `json:"name"`
	Description    string           `json:"description,omitempty"`
	Author         string           `json:"author,omitempty"`
	License        string           `json:"license,omitempty"`
	Homepage       string           `json:"homepage,omitempty"`
	Badge          string           `json:"badge,omitempty"`
	Driver         string           `json:"driver"` // rss | http-json | pack | command | push
	Mode           string           `json:"mode"`   // feed | search | catalog | push
	Enabled        bool             `json:"enabled"`
	CacheMinutes   int              `json:"cacheMinutes,omitempty"`
	TimeoutSeconds int              `json:"timeoutSeconds,omitempty"`
	Requires       *RequiresSpec    `json:"requires,omitempty"`
	Inputs         []InputField     `json:"inputs,omitempty"`
	Settings       []SettingField   `json:"settings,omitempty"`
	PostProcess    *PostProcessSpec `json:"postProcess,omitempty"`
	Config         json.RawMessage  `json:"config"`

	// Runtime / local state fields (persisted in manifest or computed on read).
	TrustedHash string         `json:"trustedHash,omitempty"`
	SettingsVal map[string]any `json:"settingsVal,omitempty"`
	InstalledAt string         `json:"installedAt,omitempty"`
	Dir         string         `json:"-"`
}

// SourceStatus is the UI-safe projection of a SourceManifest.
type SourceStatus struct {
	SourceManifest
	Trusted        bool     `json:"trusted"`
	NeedsTrust     bool     `json:"needsTrust"`
	CommandPreview string   `json:"commandPreview,omitempty"`
	EnvReady       bool     `json:"envReady"`
	EnvMessage     string   `json:"envMessage,omitempty"`
	SecretKeysSet  []string `json:"secretKeysSet,omitempty"`
}

// ProgressEvent is streamed from long-running drivers (e.g. command).
type ProgressEvent struct {
	Percent int    `json:"percent,omitempty"`
	Message string `json:"message"`
}

// RunOptions controls a single Fetch / Search / Test execution against a source.
type RunOptions struct {
	Inputs      map[string]any
	Secrets     map[string]string
	ForceFresh  bool
	Query       string
	Category    string
	Limit       int
	Offset      int
	OnProgress  func(ProgressEvent)
	HTTPClient  *http.Client
	DirectHTTP  *http.Client
}

type cachedFeed struct {
	result    FeedResult
	expiresAt time.Time
}

// Registry manages installed Viral Source Extensions under a root directory.
type Registry struct {
	mu    sync.Mutex
	cache map[string]cachedFeed
}

func NewRegistry() *Registry {
	return &Registry{
		cache: map[string]cachedFeed{},
	}
}

// ValidSourceID checks whether id is safe for directory and URL routing.
func ValidSourceID(id string) bool {
	return validSourceIDRe.MatchString(strings.TrimSpace(id))
}

// SanitizeSourceID builds a clean slug from an arbitrary user label.
func SanitizeSourceID(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	var b strings.Builder
	prevDash := false
	for _, r := range s {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			prevDash = false
		case r == '-' || r == '_':
			if b.Len() > 0 && !prevDash {
				b.WriteRune(r)
				prevDash = true
			}
		default:
			if b.Len() > 0 && !prevDash {
				b.WriteRune('-')
				prevDash = true
			}
		}
		if b.Len() >= 48 {
			break
		}
	}
	out := strings.Trim(b.String(), "-_")
	if out == "" {
		sum := sha256.Sum256([]byte(raw + time.Now().Format(time.RFC3339Nano)))
		return "src-" + hex.EncodeToString(sum[:5])
	}
	return out
}

// CommandFingerprint hashes the executable command + cwd of a command driver
// so any edit to the command automatically revokes prior user trust.
func (m *SourceManifest) CommandFingerprint() string {
	if m.Driver != DriverCommand {
		return ""
	}
	var cfg CommandConfig
	_ = json.Unmarshal(m.Config, &cfg)
	payload, _ := json.Marshal(struct {
		Command []string `json:"command"`
		Cwd     string   `json:"cwd"`
	}{
		Command: cfg.Command,
		Cwd:     cfg.Cwd,
	})
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:16])
}

func (m *SourceManifest) Normalize() error {
	m.ID = strings.TrimSpace(m.ID)
	if !ValidSourceID(m.ID) {
		return fmt.Errorf("信源 ID 无效（仅支持小写字母、数字、-、_）：%q", m.ID)
	}
	m.Name = strings.TrimSpace(m.Name)
	if m.Name == "" {
		m.Name = m.ID
	}
	if strings.TrimSpace(m.Schema) == "" {
		m.Schema = SchemaSource
	}
	m.Driver = strings.ToLower(strings.TrimSpace(m.Driver))
	switch m.Driver {
	case DriverRSS, DriverHTTPJSON, DriverPack, DriverCommand, DriverPush:
	default:
		return fmt.Errorf("不支持的信源驱动类型：%q", m.Driver)
	}
	m.Mode = strings.ToLower(strings.TrimSpace(m.Mode))
	if m.Mode == "" {
		switch m.Driver {
		case DriverPack:
			m.Mode = ModeCatalog
		case DriverPush:
			m.Mode = ModePush
		default:
			m.Mode = ModeFeed
		}
	}
	if m.CacheMinutes < 0 {
		m.CacheMinutes = 0
	}
	if m.TimeoutSeconds <= 0 {
		if m.Driver == DriverCommand {
			m.TimeoutSeconds = 120
		} else {
			m.TimeoutSeconds = 20
		}
	}
	if len(bytes.TrimSpace(m.Config)) == 0 {
		m.Config = json.RawMessage(`{}`)
	}
	return nil
}

// List returns all installed sources sorted by name.
func (r *Registry) List(dir string, secretChecker func(sourceID, key string) bool) []SourceStatus {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []SourceStatus
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		m, err := r.Load(dir, e.Name())
		if err != nil {
			continue
		}
		out = append(out, r.BuildStatus(m, secretChecker))
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Enabled != out[j].Enabled {
			return out[i].Enabled
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out
}

func (r *Registry) BuildStatus(m *SourceManifest, secretChecker func(sourceID, key string) bool) SourceStatus {
	st := SourceStatus{
		SourceManifest: *m,
		EnvReady:       true,
	}
	if m.Driver == DriverCommand {
		fp := m.CommandFingerprint()
		st.Trusted = fp != "" && m.TrustedHash == fp
		st.NeedsTrust = !st.Trusted
		var cfg CommandConfig
		if json.Unmarshal(m.Config, &cfg) == nil {
			st.CommandPreview = strings.Join(cfg.Command, " ")
		}
		if m.Requires != nil && strings.TrimSpace(m.Requires.Binary) != "" {
			ok, msg := ProbeBinaryRequirement(m.Requires.Binary, m.Requires.MinVersion)
			st.EnvReady = ok
			st.EnvMessage = msg
		}
	} else {
		st.Trusted = true
	}
	if secretChecker != nil {
		for _, sf := range m.Settings {
			if sf.Type == "secret" && secretChecker(m.ID, sf.Key) {
				st.SecretKeysSet = append(st.SecretKeysSet, sf.Key)
			}
		}
	}
	return st
}

// Load reads a single manifest from <dir>/<id>/manifest.json.
func (r *Registry) Load(dir, id string) (*SourceManifest, error) {
	if !ValidSourceID(id) {
		return nil, fmt.Errorf("无效的信源 ID：%q", id)
	}
	sdir := filepath.Join(dir, id)
	raw, err := os.ReadFile(filepath.Join(sdir, manifestFileName))
	if err != nil {
		return nil, err
	}
	var m SourceManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("解析 manifest.json 失败：%w", err)
	}
	if m.ID == "" {
		m.ID = id
	}
	if err := m.Normalize(); err != nil {
		return nil, err
	}
	m.Dir = sdir
	return &m, nil
}

// Save writes a manifest to <dir>/<id>/manifest.json and invalidates its cache.
func (r *Registry) Save(dir string, m *SourceManifest) error {
	if err := m.Normalize(); err != nil {
		return err
	}
	if m.InstalledAt == "" {
		m.InstalledAt = time.Now().UTC().Format(time.RFC3339)
	}
	sdir := filepath.Join(dir, m.ID)
	if err := os.MkdirAll(sdir, 0o755); err != nil {
		return err
	}
	m.Dir = sdir
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(sdir, manifestFileName), raw, 0o600); err != nil {
		return err
	}
	r.Invalidate(m.ID)
	return nil
}

// Delete removes an installed source folder and clears its cache.
func (r *Registry) Delete(dir, id string) error {
	if !ValidSourceID(id) {
		return fmt.Errorf("无效的信源 ID：%q", id)
	}
	r.Invalidate(id)
	return os.RemoveAll(filepath.Join(dir, id))
}

// ApproveCommand marks the current command fingerprint as trusted by the user.
func (r *Registry) ApproveCommand(dir, id string) (*SourceManifest, error) {
	m, err := r.Load(dir, id)
	if err != nil {
		return nil, err
	}
	if m.Driver != DriverCommand {
		return m, nil
	}
	m.TrustedHash = m.CommandFingerprint()
	if err := r.Save(dir, m); err != nil {
		return nil, err
	}
	return m, nil
}

func (r *Registry) Invalidate(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if id == "" {
		r.cache = map[string]cachedFeed{}
		return
	}
	delete(r.cache, id)
}

func defaultHTTPClients(timeout time.Duration) (proxyClient, directClient *http.Client) {
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	proxyClient = &http.Client{
		Timeout:   timeout,
		Transport: netutil.NewTransport(),
	}
	tr := netutil.NewTransport()
	tr.Proxy = nil
	directClient = &http.Client{
		Timeout:   timeout,
		Transport: tr,
	}
	return proxyClient, directClient
}

// Run executes the source driver and returns normalized FeedItems (and optional Brief).
func (r *Registry) Run(ctx context.Context, dir, id string, opts RunOptions) (FeedResult, error) {
	m, err := r.Load(dir, id)
	if err != nil {
		return FeedResult{}, err
	}
	cacheable := m.Driver != DriverCommand && m.Mode != ModeSearch && !opts.ForceFresh && m.CacheMinutes > 0 && opts.Query == "" && opts.Category == "" && opts.Offset == 0
	if cacheable {
		r.mu.Lock()
		if c, ok := r.cache[id]; ok && time.Now().Before(c.expiresAt) {
			res := c.result
			res.Cached = true
			r.mu.Unlock()
			return res, nil
		}
		r.mu.Unlock()
	}

	timeout := time.Duration(m.TimeoutSeconds) * time.Second
	if opts.HTTPClient == nil || opts.DirectHTTP == nil {
		pc, dc := defaultHTTPClients(timeout)
		if opts.HTTPClient == nil {
			opts.HTTPClient = pc
		}
		if opts.DirectHTTP == nil {
			opts.DirectHTTP = dc
		}
	}

	var res FeedResult
	switch m.Driver {
	case DriverRSS:
		res, err = runRSSDriver(ctx, m, opts)
	case DriverHTTPJSON:
		res, err = runHTTPJSONDriver(ctx, m, opts)
	case DriverPack:
		res, err = runPackDriver(ctx, m, opts)
	case DriverCommand:
		res, err = runCommandDriver(ctx, m, opts)
	case DriverPush:
		res, err = runPushDriver(m, opts)
	default:
		return FeedResult{}, fmt.Errorf("未知信源驱动：%s", m.Driver)
	}
	if err != nil {
		return FeedResult{}, err
	}
	res.Schema = SchemaFeed
	res.SourceID = m.ID
	if res.FetchedAt == "" {
		res.FetchedAt = time.Now().UTC().Format(time.RFC3339)
	}
	if res.Items == nil {
		res.Items = []FeedItem{}
	}
	for i := range res.Items {
		normalizeFeedItem(&res.Items[i], m.ID)
	}
	if res.Total == 0 {
		res.Total = len(res.Items)
	}
	if cacheable {
		r.mu.Lock()
		r.cache[id] = cachedFeed{
			result:    res,
			expiresAt: time.Now().Add(time.Duration(m.CacheMinutes) * time.Minute),
		}
		r.mu.Unlock()
	}
	return res, nil
}

func normalizeFeedItem(it *FeedItem, sourceID string) {
	it.Title = strings.TrimSpace(it.Title)
	it.Summary = strings.TrimSpace(it.Summary)
	it.SourceURL = CanonicalizeURL(it.SourceURL)
	if it.Platform == "" {
		if it.SourceURL != "" {
			it.Platform = InferPlatformFromURL(it.SourceURL)
		} else {
			it.Platform = PlatformOther
		}
	} else {
		it.Platform = NormalizePlatform(it.Platform)
	}
	it.ContentType = InferContentType(it.Platform, it.ContentType)
	if it.CanonicalKey == "" {
		fallback := it.ID
		if fallback == "" {
			fallback = sourceID + ":" + it.Title
		}
		it.CanonicalKey = CanonicalKeyFor(it.Platform, it.SourceURL, fallback)
	}
	if it.ID == "" {
		it.ID = it.CanonicalKey
	}
	it.Tags = NormalizeTags(it.Tags)
	if it.CapturedAt == "" {
		it.CapturedAt = time.Now().UTC().Format(time.RFC3339)
	}
}

// AppendPushItems stores pushed items into a push-driver source folder.
func (r *Registry) AppendPushItems(dir, id string, incoming []FeedItem) (int, error) {
	m, err := r.Load(dir, id)
	if err != nil {
		return 0, err
	}
	if m.Driver != DriverPush {
		return 0, fmt.Errorf("信源 %q 不是 push 驱动类型", id)
	}
	existing := loadPushItems(m.Dir)
	byKey := map[string]int{}
	for i, it := range existing {
		if it.CanonicalKey != "" {
			byKey[it.CanonicalKey] = i
		}
	}
	added := 0
	for _, it := range incoming {
		if strings.TrimSpace(it.Title) == "" && strings.TrimSpace(it.SourceURL) == "" {
			continue
		}
		if it.Metrics.MetricSource == "" {
			it.Metrics.MetricSource = "push"
		}
		normalizeFeedItem(&it, m.ID)
		if idx, ok := byKey[it.CanonicalKey]; ok {
			existing[idx] = it
		} else {
			existing = append([]FeedItem{it}, existing...)
			added++
			byKey[it.CanonicalKey] = 0
			for k := range byKey {
				if k != it.CanonicalKey {
					byKey[k]++
				}
			}
		}
	}
	if len(existing) > maxPushItems {
		existing = existing[:maxPushItems]
	}
	raw, err := json.MarshalIndent(existing, "", "  ")
	if err != nil {
		return 0, err
	}
	if err := os.WriteFile(filepath.Join(m.Dir, pushItemsFile), raw, 0o600); err != nil {
		return 0, err
	}
	r.Invalidate(id)
	return added, nil
}

func loadPushItems(sourceDir string) []FeedItem {
	raw, err := os.ReadFile(filepath.Join(sourceDir, pushItemsFile))
	if err != nil {
		return nil
	}
	var items []FeedItem
	if json.Unmarshal(raw, &items) != nil {
		return nil
	}
	return items
}

func runPushDriver(m *SourceManifest, opts RunOptions) (FeedResult, error) {
	items := filterFeedItems(loadPushItems(m.Dir), opts.Query, opts.Category)
	total := len(items)
	items = paginateFeedItems(items, opts.Offset, opts.Limit)
	return FeedResult{
		Items: items,
		Total: total,
	}, nil
}

// ImportFromDir installs a source extension from a local directory containing manifest.json.
func (r *Registry) ImportFromDir(rootDir, srcDir string) (*SourceManifest, error) {
	raw, err := os.ReadFile(filepath.Join(srcDir, manifestFileName))
	if err != nil {
		return nil, fmt.Errorf("目录中未找到 manifest.json：%w", err)
	}
	var m SourceManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("解析 manifest.json 失败：%w", err)
	}
	if m.ID == "" {
		m.ID = SanitizeSourceID(filepath.Base(srcDir))
	}
	// Never trust imported command manifests automatically; user must approve explicitly.
	m.TrustedHash = ""
	if err := m.Normalize(); err != nil {
		return nil, err
	}
	dstDir := filepath.Join(rootDir, m.ID)
	if err := os.RemoveAll(dstDir); err != nil {
		return nil, err
	}
	if err := copyDirLimited(srcDir, dstDir, 64<<20); err != nil {
		return nil, err
	}
	m.InstalledAt = time.Now().UTC().Format(time.RFC3339)
	if err := r.Save(rootDir, &m); err != nil {
		return nil, err
	}
	return &m, nil
}

// ImportFromZip installs a source extension from a ZIP archive containing manifest.json.
func (r *Registry) ImportFromZip(rootDir string, zipBytes []byte) (*SourceManifest, error) {
	zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil {
		return nil, fmt.Errorf("无效的 ZIP 压缩包：%w", err)
	}
	tmpDir, err := os.MkdirTemp("", "handraw-viral-zip-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmpDir)
	if _, err := ziputil.ExtractFiles(zr.File, tmpDir, ziputil.Options{
		MaxFiles:         2000,
		MaxFileBytes:     32 << 20,
		MaxTotalBytes:    120 << 20,
		SkipMacOSX:       true,
		RejectUnsafePath: true,
	}); err != nil {
		return nil, err
	}
	manifestDir, err := findManifestDir(tmpDir)
	if err != nil {
		return nil, err
	}
	return r.ImportFromDir(rootDir, manifestDir)
}

func findManifestDir(base string) (string, error) {
	if _, err := os.Stat(filepath.Join(base, manifestFileName)); err == nil {
		return base, nil
	}
	entries, err := os.ReadDir(base)
	if err != nil {
		return "", err
	}
	for _, e := range entries {
		if e.IsDir() {
			sub := filepath.Join(base, e.Name())
			if _, err := os.Stat(filepath.Join(sub, manifestFileName)); err == nil {
				return sub, nil
			}
		}
	}
	return "", errors.New("压缩包中未找到 manifest.json")
}

func copyDirLimited(src, dst string, maxBytes int64) error {
	var copied int64
	return filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		if rel == "." {
			return os.MkdirAll(dst, 0o755)
		}
		if d.IsDir() {
			if d.Name() == ".git" || d.Name() == "node_modules" || d.Name() == ".venv" || d.Name() == "__pycache__" {
				return filepath.SkipDir
			}
			return os.MkdirAll(filepath.Join(dst, rel), 0o755)
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		copied += info.Size()
		if copied > maxBytes {
			return errors.New("扩展包体积超过限制（64 MB）")
		}
		in, err := os.Open(p)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(filepath.Join(dst, rel), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			return err
		}
		defer out.Close()
		_, err = io.Copy(out, in)
		return err
	})
}

func filterFeedItems(items []FeedItem, query, category string) []FeedItem {
	q := strings.ToLower(strings.TrimSpace(query))
	cat := strings.ToLower(strings.TrimSpace(category))
	if q == "" && cat == "" {
		return items
	}
	out := make([]FeedItem, 0, len(items))
	for _, it := range items {
		if cat != "" && strings.ToLower(strings.TrimSpace(it.Category)) != cat {
			continue
		}
		if q != "" {
			hay := strings.ToLower(it.Title + " " + it.Summary + " " + it.AuthorName + " " + strings.Join(it.Tags, " "))
			if !strings.Contains(hay, q) {
				continue
			}
		}
		out = append(out, it)
	}
	return out
}

func paginateFeedItems(items []FeedItem, offset, limit int) []FeedItem {
	if offset < 0 {
		offset = 0
	}
	if offset >= len(items) {
		return []FeedItem{}
	}
	end := len(items)
	if limit > 0 && offset+limit < end {
		end = offset + limit
	}
	return items[offset:end]
}
