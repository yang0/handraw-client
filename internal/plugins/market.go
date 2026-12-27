package plugins

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yang0/handraw-client/internal/ziputil"
)

// Max unpacked size per plugin (2 GiB) so asset-heavy galleries (poses, outfits, styles) install cleanly.
const maxPluginUnpackedBytes int64 = 2 << 30
const maxPluginSingleFileBytes int64 = 256 << 20

// InstallProgress reports live stage, percentage, and byte counters during plugin installs (#293).
type InstallProgress struct {
	Stage           string `json:"stage"`                     // connecting | downloading | extracting | enabling
	Message         string `json:"message"`                   // human-readable Chinese progress summary
	Percent         int    `json:"percent,omitempty"`         // 0..100 (0 when indeterminate)
	DownloadedBytes int64  `json:"downloadedBytes,omitempty"` // bytes received so far when known
	TotalBytes      int64  `json:"totalBytes,omitempty"`      // total bytes when known
	Mirror          string `json:"mirror,omitempty"`          // atomgit | github | npm | url
}

type installProgressCtxKey struct{}
type preferMirrorCtxKey struct{}

// WithInstallProgress attaches a live progress callback to a plugin install context.
func WithInstallProgress(ctx context.Context, fn func(InstallProgress)) context.Context {
	if fn == nil {
		return ctx
	}
	return context.WithValue(ctx, installProgressCtxKey{}, fn)
}

// WithPreferMirror hints which domestic mirror (e.g. "atomgit") to try first for official GitHub repos.
func WithPreferMirror(ctx context.Context, mirror string) context.Context {
	return context.WithValue(ctx, preferMirrorCtxKey{}, strings.ToLower(strings.TrimSpace(mirror)))
}

func preferredMirrorFromCtx(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if v, ok := ctx.Value(preferMirrorCtxKey{}).(string); ok {
		return v
	}
	return ""
}

func emitInstallProgress(ctx context.Context, p InstallProgress) {
	if ctx == nil {
		return
	}
	if fn, ok := ctx.Value(installProgressCtxKey{}).(func(InstallProgress)); ok && fn != nil {
		fn(p)
	}
}

func newPluginDownloadClient(totalTimeout time.Duration) *http.Client {
	if totalTimeout <= 0 {
		totalTimeout = 10 * time.Minute
	}
	return &http.Client{
		Timeout: totalTimeout,
		Transport: &http.Transport{
			Proxy: http.ProxyFromEnvironment,
			DialContext: (&net.Dialer{
				Timeout:   15 * time.Second,
				KeepAlive: 30 * time.Second,
			}).DialContext,
			TLSHandshakeTimeout:   15 * time.Second,
			ResponseHeaderTimeout: 30 * time.Second,
			IdleConnTimeout:       60 * time.Second,
		},
	}
}

func formatBytesShort(n int64) string {
	if n <= 0 {
		return "0 B"
	}
	const (
		kb = 1024
		mb = 1024 * kb
		gb = 1024 * mb
	)
	switch {
	case n >= gb:
		return fmt.Sprintf("%.2f GB", float64(n)/float64(gb))
	case n >= mb:
		return fmt.Sprintf("%.1f MB", float64(n)/float64(mb))
	case n >= kb:
		return fmt.Sprintf("%.0f KB", float64(n)/float64(kb))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

// stallProgressReader wraps an HTTP response body to abort if no bytes arrive within
// idleTimeout and periodically emit live download progress via ctx (#293).
type stallProgressReader struct {
	ctx        context.Context
	src        io.ReadCloser
	total      int64
	mirror     string
	downloaded int64
	lastBytes  int64
	lastEmit   time.Time
	lastActive atomic.Int64
	stalled    atomic.Bool
	done       chan struct{}
	closeOnce  sync.Once
}

func newStallProgressReader(ctx context.Context, src io.ReadCloser, total int64, mirror string, idleTimeout time.Duration) *stallProgressReader {
	if idleTimeout <= 0 {
		idleTimeout = 35 * time.Second
	}
	now := time.Now()
	sr := &stallProgressReader{
		ctx:      ctx,
		src:      src,
		total:    total,
		mirror:   mirror,
		lastEmit: now,
		done:     make(chan struct{}),
	}
	sr.lastActive.Store(now.UnixNano())
	checkEvery := idleTimeout / 3
	if checkEvery > 2*time.Second {
		checkEvery = 2 * time.Second
	}
	if checkEvery < 50*time.Millisecond {
		checkEvery = 50 * time.Millisecond
	}
	go func() {
		tick := time.NewTicker(checkEvery)
		defer tick.Stop()
		for {
			select {
			case <-sr.done:
				return
			case <-ctx.Done():
				_ = src.Close()
				return
			case <-tick.C:
				last := time.Unix(0, sr.lastActive.Load())
				if time.Since(last) >= idleTimeout {
					sr.stalled.Store(true)
					_ = src.Close()
					return
				}
			}
		}
	}()
	return sr
}

func (sr *stallProgressReader) Read(p []byte) (int, error) {
	n, err := sr.src.Read(p)
	if n > 0 {
		now := time.Now()
		sr.lastActive.Store(now.UnixNano())
		sr.downloaded += int64(n)
		if now.Sub(sr.lastEmit) >= 300*time.Millisecond {
			dt := now.Sub(sr.lastEmit).Seconds()
			speed := int64(0)
			if dt > 0 {
				speed = int64(float64(sr.downloaded-sr.lastBytes) / dt)
			}
			pct := 0
			msg := fmt.Sprintf("下载中 %s", formatBytesShort(sr.downloaded))
			if sr.total > 0 {
				pct = int(sr.downloaded * 100 / sr.total)
				if pct > 99 {
					pct = 99
				}
				msg = fmt.Sprintf("下载中 %d%% · %s / %s", pct, formatBytesShort(sr.downloaded), formatBytesShort(sr.total))
			}
			if speed > 0 {
				msg += fmt.Sprintf(" (%s/s)", formatBytesShort(speed))
			}
			emitInstallProgress(sr.ctx, InstallProgress{
				Stage:           "downloading",
				Message:         msg,
				Percent:         pct,
				DownloadedBytes: sr.downloaded,
				TotalBytes:      sr.total,
				Mirror:          sr.mirror,
			})
			sr.lastEmit = now
			sr.lastBytes = sr.downloaded
		}
	}
	if err != nil {
		if sr.stalled.Load() {
			return n, errors.New("下载停滞超过 35 秒已自动中断，请检查网络或代理后重试")
		}
		if sr.ctx.Err() != nil {
			return n, sr.ctx.Err()
		}
	}
	return n, err
}

func (sr *stallProgressReader) Close() error {
	sr.closeOnce.Do(func() { close(sr.done) })
	return sr.src.Close()
}

// atomGitMirrorForGitHubRepo maps official yang0 GitHub repos onto their domestic AtomGit mirror.
func atomGitMirrorForGitHubRepo(repoURL string) string {
	m := ghGitRe.FindStringSubmatch(strings.TrimSpace(repoURL))
	if m == nil {
		return ""
	}
	if !strings.EqualFold(m[1], "yang0") {
		return ""
	}
	repo := strings.TrimSuffix(m[2], ".git")
	if repo == "" {
		return ""
	}
	return fmt.Sprintf("https://atomgit.com/yang0/%s.git", repo)
}

var (
	gitRecvRe    = regexp.MustCompile(`(?i)Receiving objects:\s+(\d+)%\s+\([^)]+\)(?:,\s*([0-9.]+\s*[KMG]i?B)(?:\s*\|\s*([0-9.]+\s*[KMG]i?B/s))?)?`)
	gitResolveRe = regexp.MustCompile(`(?i)Resolving deltas:\s+(\d+)%`)
	gitUpdateRe  = regexp.MustCompile(`(?i)Updating files:\s+(\d+)%`)
	gitEnumRe    = regexp.MustCompile(`(?i)(?:Enumerating|Counting|Compressing) objects:\s+(\d+)%`)
)

func parseGitProgressLine(line, mirror string) (InstallProgress, bool) {
	s := strings.TrimSpace(line)
	if s == "" {
		return InstallProgress{}, false
	}
	if m := gitRecvRe.FindStringSubmatch(s); m != nil {
		pct, _ := strconv.Atoi(m[1])
		msg := fmt.Sprintf("下载中 %d%%", pct)
		if m[2] != "" {
			msg += " · " + strings.TrimSpace(m[2])
		}
		if m[3] != "" {
			msg += " (" + strings.TrimSpace(m[3]) + ")"
		}
		return InstallProgress{Stage: "downloading", Message: msg, Percent: pct, Mirror: mirror}, true
	}
	if m := gitResolveRe.FindStringSubmatch(s); m != nil {
		pct, _ := strconv.Atoi(m[1])
		return InstallProgress{Stage: "extracting", Message: fmt.Sprintf("校验解压 %d%%", pct), Percent: pct, Mirror: mirror}, true
	}
	if m := gitUpdateRe.FindStringSubmatch(s); m != nil {
		pct, _ := strconv.Atoi(m[1])
		return InstallProgress{Stage: "extracting", Message: fmt.Sprintf("写入文件 %d%%", pct), Percent: pct, Mirror: mirror}, true
	}
	if m := gitEnumRe.FindStringSubmatch(s); m != nil {
		pct, _ := strconv.Atoi(m[1])
		return InstallProgress{Stage: "connecting", Message: fmt.Sprintf("准备拉取 %d%%", pct), Percent: pct / 4, Mirror: mirror}, true
	}
	return InstallProgress{}, false
}

// MarketLocalizedText maps BCP-47 language codes ("zh", "en", ...) to strings.
type MarketLocalizedText map[string]string

func (t MarketLocalizedText) Pick(prefs ...string) string {
	for _, k := range prefs {
		if v := strings.TrimSpace(t[k]); v != "" {
			return v
		}
	}
	for _, v := range t {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

type MarketMetaItem struct {
	Title MarketLocalizedText `json:"title"`
}

type MarketIndexMetadata struct {
	Categories map[string]MarketMetaItem `json:"categories,omitempty"`
	Labels     map[string]MarketMetaItem `json:"labels,omitempty"`
	SortKeys   map[string]MarketMetaItem `json:"sortKeys,omitempty"`
}

type MarketRepository struct {
	URL       string `json:"url"`
	Directory string `json:"directory,omitempty"`
}

type MarketPluginMetadata struct {
	Categories []string           `json:"categories,omitempty"`
	Labels     []string           `json:"labels,omitempty"`
	SortKeys   map[string]float64 `json:"sortKeys,omitempty"`
}

type MarketSourceSpec struct {
	Type      string `json:"type"`                // "git" | "npm"
	Registry  string `json:"registry,omitempty"`  // npm only
	URL       string `json:"url,omitempty"`       // git only
	Commit    string `json:"commit,omitempty"`    // git only
	Directory string `json:"directory,omitempty"` // git monorepo subdir
}

type MarketVersion struct {
	Version          string            `json:"version"`
	PublishTimestamp int64             `json:"publishTimestamp"`
	SizeBytes        int64             `json:"sizeBytes,omitempty"`
	Source           MarketSourceSpec  `json:"source"`
	Engines          map[string]string `json:"engines,omitempty"`
}

type MarketPricing struct {
	Model      string `json:"model,omitempty"` // free | pro | credits | paid
	Credits    int    `json:"credits,omitempty"`
	PriceCents int    `json:"priceCents,omitempty"`
}

type MarketDelivery struct {
	Auth string `json:"auth,omitempty"` // none | handraw-account
}

type MarketPlugin struct {
	Name        string               `json:"name"`
	Title       MarketLocalizedText  `json:"title,omitempty"`
	Description MarketLocalizedText  `json:"description,omitempty"`
	Icon        string               `json:"icon,omitempty"`
	Author      string               `json:"author,omitempty"`
	Homepage    string               `json:"homepage,omitempty"`
	SizeBytes   int64                `json:"sizeBytes,omitempty"`
	Repository  *MarketRepository    `json:"repository,omitempty"`
	Pricing     *MarketPricing       `json:"pricing,omitempty"`
	Delivery    *MarketDelivery      `json:"delivery,omitempty"`
	Metadata    MarketPluginMetadata `json:"metadata"`
	Versions    []MarketVersion      `json:"versions"`
}

// MarketIndex is DSH Format 1 (@deepseek-ai/dsh-plugin-market-index).
type MarketIndex struct {
	Format      int                 `json:"format"`
	Title       MarketLocalizedText `json:"title"`
	Description MarketLocalizedText `json:"description,omitempty"`
	Mirrors     map[string]string   `json:"mirrors,omitempty"`
	Metadata    MarketIndexMetadata `json:"metadata"`
	Plugins     []MarketPlugin      `json:"plugins"`
}

// ParseMarketIndex parses and validates a DSH Format 1 index.json and resolves
// relative icon URLs against indexURL.
func ParseMarketIndex(raw []byte, indexURL string) (MarketIndex, error) {
	var idx MarketIndex
	if err := json.Unmarshal(raw, &idx); err != nil {
		return MarketIndex{}, fmt.Errorf("插件市场索引 JSON 无效：%w", err)
	}
	if idx.Format != 1 {
		return MarketIndex{}, fmt.Errorf("不支持的插件市场索引格式：format=%d（仅支持 DSH Format 1）", idx.Format)
	}
	base, _ := url.Parse(strings.TrimSpace(indexURL))
	for i := range idx.Plugins {
		p := &idx.Plugins[i]
		if p.Icon != "" && base != nil && !strings.HasPrefix(p.Icon, "data:") && !strings.HasPrefix(p.Icon, "http://") && !strings.HasPrefix(p.Icon, "https://") {
			if ref, err := url.Parse(p.Icon); err == nil {
				p.Icon = base.ResolveReference(ref).String()
			}
		}
	}
	return idx, nil
}

// FetchMarketIndex downloads and parses a DSH Format 1 market index URL.
func FetchMarketIndex(ctx context.Context, indexURL string) (MarketIndex, error) {
	indexURL = strings.TrimSpace(indexURL)
	if !strings.HasPrefix(indexURL, "https://") && !strings.HasPrefix(indexURL, "http://127.0.0.1") && !strings.HasPrefix(indexURL, "http://localhost") {
		return MarketIndex{}, errors.New("市场源地址必须是 https:// 链接")
	}
	req, err := http.NewRequestWithContext(ctx, "GET", indexURL, nil)
	if err != nil {
		return MarketIndex{}, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "handraw-client")
	client := &http.Client{Timeout: 20 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return MarketIndex{}, fmt.Errorf("获取插件市场失败：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return MarketIndex{}, fmt.Errorf("插件市场返回 HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return MarketIndex{}, err
	}
	return ParseMarketIndex(data, indexURL)
}

var ghGitRe = regexp.MustCompile(`^https://github\.com/([A-Za-z0-9_.-]+)/([A-Za-z0-9_.-]+?)(?:\.git)?/?$`)

// InstallFromMarketVersion downloads and installs a plugin version from a DSH
// Format 1 market entry (supporting Git shallow/sparse clone, streaming tar.gz,
// disk-backed zip, and npm .tgz without forcing zip-only installs).
func (r *Runtime) InstallFromMarketVersion(ctx context.Context, pkgName string, ver MarketVersion, marketURL string) (Community, error) {
	sourceTag := fmt.Sprintf("market:%s@%s", pkgName, ver.Version)
	if marketURL != "" {
		sourceTag += " (" + marketURL + ")"
	}
	var c Community
	var err error
	switch ver.Source.Type {
	case "git":
		c, err = r.InstallGit(ctx, ver.Source.URL, ver.Source.Commit, ver.Source.Directory, sourceTag)
	case "npm":
		c, err = r.InstallNPM(ctx, pkgName, ver.Version, ver.Source.Registry, sourceTag)
	default:
		return Community{}, fmt.Errorf("不支持的市场安装源类型：%q", ver.Source.Type)
	}
	if err != nil {
		return c, err
	}
	meta := InstallMeta{
		Type:      "market",
		Source:    sourceTag,
		MarketURL: marketURL,
		Package:   pkgName,
		Registry:  ver.Source.Registry,
		RepoURL:   ver.Source.URL,
		Subdir:    cleanRelSubdir(ver.Source.Directory),
		Commit:    strings.TrimSpace(ver.Source.Commit),
	}
	if c.Install != nil && c.Install.Commit != "" && meta.Commit == "" {
		meta.Commit = c.Install.Commit
	}
	_ = r.SaveInstallMeta(c.ID, meta)
	c.Install = &meta
	return c, nil
}

// InstallNPM fetches a package from npm (with npmmirror fallback) and unpacks
// its .tgz tarball directly in streaming Go (no local npm CLI required).
func (r *Runtime) InstallNPM(ctx context.Context, pkgName, version, registry, sourceTag string) (Community, error) {
	if strings.TrimSpace(version) == "" {
		version = "latest"
	}
	tarballURL, err := resolveNPMTarballURL(ctx, pkgName, version, registry)
	if err != nil {
		return Community{}, err
	}
	c, err := r.InstallTarGzURL(ctx, tarballURL, "", sourceTag)
	if err != nil {
		return c, err
	}
	meta := InstallMeta{
		Type:     "npm",
		Source:   sourceTag,
		Package:  pkgName,
		Registry: strings.TrimSpace(registry),
	}
	_ = r.SaveInstallMeta(c.ID, meta)
	c.Install = &meta
	return c, nil
}

// InstallGit installs a plugin from any Git repository URL (with optional commit
// and monorepo subdirectory). When local `git` is installed, it uses shallow
// fetch + sparse-checkout (only fetching the target subdir for huge monorepos!).
// Otherwise it falls back to streaming GitHub tar.gz (constant RAM, no zip size cap).
func (r *Runtime) InstallGit(ctx context.Context, repoURL, commit, subdir, sourceTag string) (Community, error) {
	repoURL = strings.TrimSpace(repoURL)
	commit = strings.TrimSpace(commit)
	cleanSub := cleanRelSubdir(subdir)

	// Direct archive URLs (e.g. test mocks or direct .zip / .tgz links).
	lower := strings.ToLower(repoURL)
	if strings.HasSuffix(lower, ".zip") {
		c, err := r.InstallZipURL(ctx, repoURL, cleanSub, sourceTag)
		if err == nil {
			meta := InstallMeta{Type: "url", Source: sourceTag, RepoURL: repoURL, Subdir: cleanSub, Commit: commit}
			_ = r.SaveInstallMeta(c.ID, meta)
			c.Install = &meta
		}
		return c, err
	}
	if strings.HasSuffix(lower, ".tgz") || strings.HasSuffix(lower, ".tar.gz") {
		c, err := r.InstallTarGzURL(ctx, repoURL, cleanSub, sourceTag)
		if err == nil {
			meta := InstallMeta{Type: "url", Source: sourceTag, RepoURL: repoURL, Subdir: cleanSub, Commit: commit}
			_ = r.SaveInstallMeta(c.ID, meta)
			c.Install = &meta
		}
		return c, err
	}

	// Strategy 1: Native Git shallow clone / sparse-checkout (works on GitHub, AtomGit, Gitee, GitLab, any repo size).
	if gitBin, err := exec.LookPath("git"); err == nil && gitBin != "" {
		// Build ordered mirror candidates: when domestic AtomGit mirror is preferred (default in China)
		// and this is an official yang0 GitHub repo, try AtomGit first (fails fast in <1s if 401/404 or
		// commit not synced yet), then GitHub.
		type gitCand struct {
			url    string
			mirror string
		}
		var cands []gitCand
		atomGitMirror := atomGitMirrorForGitHubRepo(repoURL)
		if atomGitMirror != "" && preferredMirrorFromCtx(ctx) != "github" {
			cands = append(cands, gitCand{url: atomGitMirror, mirror: "atomgit"})
		}
		cands = append(cands, gitCand{url: repoURL, mirror: mirrorLabelForURL(repoURL)})
		if atomGitMirror != "" && preferredMirrorFromCtx(ctx) == "github" {
			cands = append(cands, gitCand{url: atomGitMirror, mirror: "atomgit"})
		}

		var lastGitErr error
		for _, cand := range cands {
			if ctx.Err() != nil {
				return Community{}, ctx.Err()
			}
			emitInstallProgress(ctx, InstallProgress{
				Stage:   "connecting",
				Message: fmt.Sprintf("正在连接 %s 仓库…", cand.mirror),
				Mirror:  cand.mirror,
			})
			c, gitErr := r.installViaGitCLI(ctx, gitBin, cand.url, repoURL, cand.mirror, commit, cleanSub, sourceTag)
			if gitErr == nil {
				return c, nil
			}
			lastGitErr = gitErr
			if ctx.Err() != nil {
				return Community{}, ctx.Err()
			}
		}
		if !ghGitRe.MatchString(repoURL) {
			return Community{}, fmt.Errorf("Git 拉取插件失败：%w", lastGitErr)
		}
		// If git CLI failed on a GitHub URL (e.g. proxy mismatch), fall through to HTTPS streaming tar.gz.
	}

	// Strategy 2: Streaming GitHub tar.gz (zero git CLI required, constant RAM, no 80 MB truncation).
	if m := ghGitRe.FindStringSubmatch(repoURL); m != nil {
		ref := commit
		if ref == "" {
			ref = "HEAD"
		}
		emitInstallProgress(ctx, InstallProgress{
			Stage:   "connecting",
			Message: "正在切换 GitHub 归档直连下载…",
			Mirror:  "github",
		})
		tarURL := fmt.Sprintf("https://codeload.github.com/%s/%s/tar.gz/%s", m[1], m[2], url.PathEscape(ref))
		c, err := r.InstallTarGzURL(ctx, tarURL, cleanSub, sourceTag)
		if err == nil {
			resolvedCommit := commit
			if resolvedCommit == "" || strings.EqualFold(resolvedCommit, "HEAD") {
				if sha, hErr := ResolveGitHeadCommit(ctx, repoURL); hErr == nil {
					resolvedCommit = sha
				}
			}
			meta := InstallMeta{Type: "git", Source: sourceTag, RepoURL: repoURL, Subdir: cleanSub, Commit: resolvedCommit}
			_ = r.SaveInstallMeta(c.ID, meta)
			c.Install = &meta
		}
		return c, err
	}

	return Community{}, fmt.Errorf("未检测到本机 git，且暂无法直接归档下载该仓库：%s", repoURL)
}

func mirrorLabelForURL(rawURL string) string {
	low := strings.ToLower(strings.TrimSpace(rawURL))
	switch {
	case strings.Contains(low, "atomgit.com"):
		return "atomgit"
	case strings.Contains(low, "gitee.com"):
		return "gitee"
	case strings.Contains(low, "github.com"):
		return "github"
	default:
		return "git"
	}
}

func (r *Runtime) installViaGitCLI(ctx context.Context, gitBin, fetchURL, canonicalRepoURL, mirror, commit, cleanSub, sourceTag string) (Community, error) {
	if err := os.MkdirAll(r.Dir, 0o755); err != nil {
		return Community{}, err
	}
	tmp, err := os.MkdirTemp(r.Dir, ".git-install-")
	if err != nil {
		return Community{}, err
	}
	defer os.RemoveAll(tmp)

	gitCtx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()

	// Harden git against Windows Credential Manager prompts and silent 10-minute stalls (#293):
	// abort cleanly if transfer stays below 1 KB/s for 25 seconds.
	gitBaseFlags := []string{
		"-c", "credential.helper=",
		"-c", "http.lowSpeedLimit=1024",
		"-c", "http.lowSpeedTime=25",
		"-c", "core.askPass=",
	}

	runGit := func(streamProgress bool, args ...string) error {
		fullArgs := append(append([]string{}, gitBaseFlags...), args...)
		cmd := exec.CommandContext(gitCtx, gitBin, fullArgs...)
		cmd.Dir = tmp
		cmd.Env = append(os.Environ(),
			"GIT_TERMINAL_PROMPT=0",
			"GCM_INTERACTIVE=never",
			"GIT_ASKPASS=",
		)
		hideWindow(cmd)

		if !streamProgress {
			out, err := cmd.CombinedOutput()
			if err != nil {
				msg := strings.TrimSpace(string(out))
				if len(msg) > 260 {
					msg = msg[len(msg)-260:]
				}
				return fmt.Errorf("%s: %w (%s)", strings.Join(args, " "), err, msg)
			}
			return nil
		}

		stderr, err := cmd.StderrPipe()
		if err != nil {
			return err
		}
		var stdoutBuf bytes.Buffer
		cmd.Stdout = &stdoutBuf
		if err := cmd.Start(); err != nil {
			return err
		}

		var tailLines []string
		sc := bufio.NewScanner(stderr)
		sc.Buffer(make([]byte, 0, 16*1024), 256*1024)
		sc.Split(func(data []byte, atEOF bool) (advance int, token []byte, err error) {
			if atEOF && len(data) == 0 {
				return 0, nil, nil
			}
			if i := bytes.IndexAny(data, "\r\n"); i >= 0 {
				return i + 1, data[:i], nil
			}
			if atEOF {
				return len(data), data, nil
			}
			return 0, nil, nil
		})
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" {
				continue
			}
			tailLines = append(tailLines, line)
			if len(tailLines) > 12 {
				tailLines = tailLines[len(tailLines)-12:]
			}
			if p, ok := parseGitProgressLine(line, mirror); ok {
				emitInstallProgress(ctx, p)
			}
		}
		waitErr := cmd.Wait()
		if waitErr != nil {
			msg := strings.TrimSpace(strings.Join(tailLines, " | "))
			if msg == "" {
				msg = strings.TrimSpace(stdoutBuf.String())
			}
			if len(msg) > 260 {
				msg = msg[len(msg)-260:]
			}
			return fmt.Errorf("%s: %w (%s)", strings.Join(args, " "), waitErr, msg)
		}
		return nil
	}

	if err := runGit(false, "init", "-q"); err != nil {
		return Community{}, err
	}
	if err := runGit(false, "remote", "add", "origin", fetchURL); err != nil {
		return Community{}, err
	}
	targetRef := commit
	if targetRef == "" {
		targetRef = "HEAD"
	}

	if cleanSub != "" {
		// Monorepo sparse-checkout: fetch only the plugin subdirectory blobs!
		_ = runGit(false, "sparse-checkout", "init", "--cone")
		_ = runGit(false, "sparse-checkout", "set", cleanSub)
		if err := runGit(true, "fetch", "--depth", "1", "--filter=blob:none", "--progress", "origin", targetRef); err != nil {
			if ctx.Err() != nil {
				return Community{}, ctx.Err()
			}
			if err2 := runGit(true, "fetch", "--depth", "1", "--progress", "origin", targetRef); err2 != nil {
				return Community{}, err2
			}
		}
	} else {
		if err := runGit(true, "fetch", "--depth", "1", "--progress", "origin", targetRef); err != nil {
			return Community{}, err
		}
	}
	emitInstallProgress(ctx, InstallProgress{Stage: "extracting", Message: "正在检出并整理插件文件…", Percent: 92, Mirror: mirror})
	if err := runGit(true, "checkout", "--force", "--progress", "FETCH_HEAD"); err != nil {
		return Community{}, err
	}

	// Record exact checked-out commit SHA before deleting .git metadata.
	resolvedCommit := commit
	revCmd := exec.CommandContext(gitCtx, gitBin, "rev-parse", "HEAD")
	revCmd.Dir = tmp
	hideWindow(revCmd)
	if revOut, revErr := revCmd.Output(); revErr == nil {
		if sha := strings.TrimSpace(string(revOut)); len(sha) >= 7 {
			resolvedCommit = sha
		}
	}

	// Prepare final clean unpacked directory without .git metadata.
	var c Community
	if cleanSub != "" {
		srcDir := filepath.Join(tmp, filepath.FromSlash(cleanSub))
		if st, err := os.Stat(srcDir); err != nil || !st.IsDir() {
			return Community{}, fmt.Errorf("仓库中找不到插件子目录 %s", cleanSub)
		}
		cleanTmp, err := os.MkdirTemp(r.Dir, ".install-")
		if err != nil {
			return Community{}, err
		}
		// Move the extracted subdirectory out so tmp (.git) gets deleted cleanly.
		_ = os.RemoveAll(cleanTmp)
		if err := os.Rename(srcDir, cleanTmp); err != nil {
			return Community{}, err
		}
		defer os.RemoveAll(cleanTmp)
		c, err = r.commitUnpackedDir(cleanTmp, sourceTag)
		if err != nil {
			return c, err
		}
	} else {
		_ = os.RemoveAll(filepath.Join(tmp, ".git"))
		c, err = r.commitUnpackedDir(tmp, sourceTag)
		if err != nil {
			return c, err
		}
	}
	meta := InstallMeta{
		Type:    "git",
		Source:  sourceTag,
		RepoURL: canonicalRepoURL,
		Subdir:  cleanSub,
		Commit:  resolvedCommit,
	}
	_ = r.SaveInstallMeta(c.ID, meta)
	c.Install = &meta
	return c, nil
}

func resolveNPMTarballURL(ctx context.Context, pkgName, version, registry string) (string, error) {
	registries := []string{}
	if strings.TrimSpace(registry) != "" {
		registries = append(registries, strings.TrimRight(strings.TrimSpace(registry), "/"))
	} else {
		registries = append(registries, "https://registry.npmmirror.com", "https://registry.npmjs.org")
	}
	escapedName := url.PathEscape(pkgName)
	escapedVer := url.PathEscape(version)
	var lastErr error
	for _, reg := range registries {
		metaURL := fmt.Sprintf("%s/%s/%s", reg, escapedName, escapedVer)
		b, err := downloadBytes(ctx, metaURL, 2<<20)
		if err != nil {
			lastErr = err
			continue
		}
		var meta struct {
			Dist struct {
				Tarball string `json:"tarball"`
			} `json:"dist"`
		}
		if err := json.Unmarshal(b, &meta); err != nil {
			lastErr = err
			continue
		}
		if strings.HasPrefix(meta.Dist.Tarball, "https://") || strings.HasPrefix(meta.Dist.Tarball, "http://127.0.0.1") || strings.HasPrefix(meta.Dist.Tarball, "http://localhost") {
			return meta.Dist.Tarball, nil
		}
		lastErr = errors.New("npm 元数据缺少有效的 tarball 地址")
	}
	if lastErr == nil {
		lastErr = errors.New("无法解析 npm 插件下载地址")
	}
	return "", fmt.Errorf("查询 npm 包 %s@%s 失败：%w", pkgName, version, lastErr)
}

var githubAPIBase = "https://api.github.com"

// ProbeMarketPluginSize estimates the repository or package size in bytes for a market plugin (#294).
// It returns declared index size immediately when present, otherwise queries npm registry metadata
// (dist.size / dist.unpackedSize) or GitHub repo metadata (size in KiB * 1024).
func ProbeMarketPluginSize(ctx context.Context, pkgName string, ver MarketVersion) (int64, string, bool) {
	if ver.SizeBytes > 0 {
		return ver.SizeBytes, "index", true
	}
	probeCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()

	srcType := strings.ToLower(strings.TrimSpace(ver.Source.Type))
	if srcType == "npm" {
		registries := []string{}
		if reg := strings.TrimRight(strings.TrimSpace(ver.Source.Registry), "/"); reg != "" {
			registries = append(registries, reg)
		} else {
			registries = append(registries, "https://registry.npmmirror.com", "https://registry.npmjs.org")
		}
		escapedName := url.PathEscape(pkgName)
		escapedVer := url.PathEscape(ver.Version)
		for _, reg := range registries {
			metaURL := fmt.Sprintf("%s/%s/%s", reg, escapedName, escapedVer)
			b, err := downloadBytes(probeCtx, metaURL, 2<<20)
			if err != nil {
				continue
			}
			var meta struct {
				Dist struct {
					Size         int64 `json:"size"`
					UnpackedSize int64 `json:"unpackedSize"`
				} `json:"dist"`
			}
			if err := json.Unmarshal(b, &meta); err != nil {
				continue
			}
			if meta.Dist.Size > 0 {
				return meta.Dist.Size, "npm-tarball", true
			}
			if meta.Dist.UnpackedSize > 0 {
				return meta.Dist.UnpackedSize, "npm-unpacked", true
			}
		}
		return 0, "", false
	}

	rawURL := strings.TrimSpace(ver.Source.URL)
	if m := ghGitRe.FindStringSubmatch(rawURL); m != nil {
		apiURL := fmt.Sprintf("%s/repos/%s/%s", strings.TrimRight(githubAPIBase, "/"), url.PathEscape(m[1]), url.PathEscape(m[2]))
		b, err := downloadBytes(probeCtx, apiURL, 256<<10)
		if err != nil {
			return 0, "", false
		}
		var repo struct {
			Size int64 `json:"size"` // GitHub reports size in KiB
		}
		if err := json.Unmarshal(b, &repo); err != nil || repo.Size <= 0 {
			return 0, "", false
		}
		return repo.Size * 1024, "github-repo", true
	}
	return 0, "", false
}

func downloadBytes(ctx context.Context, rawURL string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "handraw-client")
	client := &http.Client{Timeout: 2 * time.Minute}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, limit))
}

// InstallZipURL downloads a zip archive to a temporary file on disk (no RAM cap
// truncation) and unpacks it safely.
func (r *Runtime) InstallZipURL(ctx context.Context, rawURL, subdir, source string) (Community, error) {
	if err := os.MkdirAll(r.Dir, 0o755); err != nil {
		return Community{}, err
	}
	req, err := http.NewRequestWithContext(ctx, "GET", rawURL, nil)
	if err != nil {
		return Community{}, err
	}
	req.Header.Set("User-Agent", "handraw-client")
	client := newPluginDownloadClient(10 * time.Minute)
	resp, err := client.Do(req)
	if err != nil {
		return Community{}, fmt.Errorf("下载插件压缩包失败：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return Community{}, fmt.Errorf("下载插件压缩包失败：HTTP %d", resp.StatusCode)
	}
	tmpFile, err := os.CreateTemp(r.Dir, ".download-*.zip")
	if err != nil {
		return Community{}, err
	}
	tmpPath := tmpFile.Name()
	defer os.Remove(tmpPath)
	sr := newStallProgressReader(ctx, resp.Body, resp.ContentLength, mirrorLabelForURL(rawURL), 35*time.Second)
	defer sr.Close()
	n, err := io.Copy(tmpFile, io.LimitReader(sr, maxPluginUnpackedBytes+1))
	_ = tmpFile.Close()
	if err != nil {
		return Community{}, fmt.Errorf("保存插件压缩包失败：%w", err)
	}
	if n > maxPluginUnpackedBytes {
		return Community{}, errors.New("插件压缩包超过 2 GB 限制")
	}
	emitInstallProgress(ctx, InstallProgress{Stage: "extracting", Message: "正在解压插件包…", Percent: 95})
	zr, err := zip.OpenReader(tmpPath)
	if err != nil {
		return Community{}, errors.New("下载的文件不是有效的 zip（可能网络中断或源地址返回了错误页）")
	}
	defer zr.Close()
	return r.unpackZipFiles(zr.File, subdir, source)
}

// InstallTarGzURL streams a .tar.gz / .tgz directly from HTTP into r.Dir with
// constant memory usage (supports both npm tarballs and GitHub codeload tar.gz).
func (r *Runtime) InstallTarGzURL(ctx context.Context, rawURL, subdir, source string) (Community, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", rawURL, nil)
	if err != nil {
		return Community{}, err
	}
	req.Header.Set("User-Agent", "handraw-client")
	client := newPluginDownloadClient(10 * time.Minute)
	resp, err := client.Do(req)
	if err != nil {
		return Community{}, fmt.Errorf("下载插件包失败：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return Community{}, fmt.Errorf("下载插件包失败：HTTP %d", resp.StatusCode)
	}
	sr := newStallProgressReader(ctx, resp.Body, resp.ContentLength, mirrorLabelForURL(rawURL), 35*time.Second)
	defer sr.Close()
	return r.InstallTarGzStream(sr, subdir, source)
}

// InstallZipSubdir unpacks a plugin zip byte slice, optionally extracting only
// a clean relative subdirectory.
func (r *Runtime) InstallZipSubdir(data []byte, subdir, source string) (Community, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return Community{}, errors.New("插件包不是有效的 zip")
	}
	return r.unpackZipFiles(zr.File, subdir, source)
}

func (r *Runtime) unpackZipFiles(files []*zip.File, subdir, source string) (Community, error) {
	if err := os.MkdirAll(r.Dir, 0o755); err != nil {
		return Community{}, err
	}
	tmp, err := os.MkdirTemp(r.Dir, ".install-")
	if err != nil {
		return Community{}, err
	}
	defer os.RemoveAll(tmp)

	prefix := detectZipSingleTopPrefix(files)
	cleanSub := cleanRelSubdir(subdir)
	if cleanSub != "" {
		prefix += cleanSub + "/"
	}

	if _, err := ziputil.ExtractFiles(files, tmp, ziputil.Options{
		Prefix:        prefix,
		MaxFileBytes:  maxPluginSingleFileBytes,
		MaxTotalBytes: maxPluginUnpackedBytes,
		SkipMacOSX:    true,
	}); err != nil {
		return Community{}, err
	}
	return r.commitUnpackedDir(tmp, source)
}

func detectZipSingleTopPrefix(files []*zip.File) string {
	if len(files) == 0 {
		return ""
	}
	first := files[0].Name
	i := strings.IndexByte(first, '/')
	if i <= 0 {
		return ""
	}
	prefix := first[:i+1]
	for _, f := range files {
		if !strings.HasPrefix(f.Name, prefix) {
			return ""
		}
	}
	return prefix
}

func cleanRelSubdir(subdir string) string {
	s := strings.TrimSpace(subdir)
	if s == "" {
		return ""
	}
	cleaned := strings.Trim(path.Clean("/"+strings.ReplaceAll(s, "\\", "/")), "/")
	if cleaned == "." {
		return ""
	}
	return cleaned
}

// InstallTarGz unpacks a .tgz / .tar.gz byte slice safely into r.Dir.
func (r *Runtime) InstallTarGz(data []byte, source string) (Community, error) {
	return r.InstallTarGzStream(bytes.NewReader(data), "", source)
}

// InstallTarGzStream streams a .tgz / .tar.gz reader safely into r.Dir,
// stripping the single top-level wrapper folder (such as npm's "package/" or
// GitHub's "<repo>-<commit>/") and optional monorepo subdir.
func (r *Runtime) InstallTarGzStream(rd io.Reader, subdir, source string) (Community, error) {
	gr, err := gzip.NewReader(rd)
	if err != nil {
		return Community{}, errors.New("插件包不是有效的 .tar.gz / .tgz 格式")
	}
	defer gr.Close()
	tr := tar.NewReader(gr)
	if err := os.MkdirAll(r.Dir, 0o755); err != nil {
		return Community{}, err
	}
	tmp, err := os.MkdirTemp(r.Dir, ".install-")
	if err != nil {
		return Community{}, err
	}
	defer os.RemoveAll(tmp)

	cleanSub := cleanRelSubdir(subdir)
	topPrefix := ""
	topPrefixSet := false

	var total int64
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return Community{}, fmt.Errorf("解压插件 tar.gz 失败：%w", err)
		}
		if hdr.Typeflag == tar.TypeXGlobalHeader || hdr.Typeflag == tar.TypeXHeader {
			continue
		}
		if hdr.Typeflag == tar.TypeSymlink || hdr.Typeflag == tar.TypeLink {
			continue
		}
		rawName := strings.TrimPrefix(strings.ReplaceAll(hdr.Name, "\\", "/"), "./")
		if rawName == "" || rawName == "." {
			continue
		}
		if !topPrefixSet {
			if idx := strings.IndexByte(rawName, '/'); idx > 0 {
				topPrefix = rawName[:idx+1]
			}
			topPrefixSet = true
		}
		name := rawName
		if topPrefix != "" && strings.HasPrefix(name, topPrefix) {
			name = strings.TrimPrefix(name, topPrefix)
		}
		if cleanSub != "" {
			subPfx := cleanSub + "/"
			if !strings.HasPrefix(name, subPfx) {
				continue
			}
			name = strings.TrimPrefix(name, subPfx)
		}
		if name == "" || strings.Contains(name, "..") || strings.HasPrefix(name, "/") {
			continue
		}
		dst := filepath.Join(tmp, filepath.FromSlash(name))
		if hdr.Typeflag == tar.TypeDir {
			_ = os.MkdirAll(dst, 0o755)
			continue
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		total += hdr.Size
		if total > maxPluginUnpackedBytes {
			return Community{}, errors.New("插件包解压体积超过 2 GB 上限")
		}
		_ = os.MkdirAll(filepath.Dir(dst), 0o755)
		outF, err := os.Create(dst)
		if err != nil {
			return Community{}, err
		}
		_, cpErr := io.Copy(outF, io.LimitReader(tr, maxPluginSingleFileBytes))
		_ = outF.Close()
		if cpErr != nil {
			return Community{}, cpErr
		}
	}
	return r.commitUnpackedDir(tmp, source)
}

func (r *Runtime) commitUnpackedDir(tmp, source string) (Community, error) {
	c, err := ReadCommunity(tmp)
	if err != nil {
		return c, err
	}
	final := filepath.Join(r.Dir, c.ID)
	_ = os.RemoveAll(final + ".old")
	if _, err := os.Stat(final); err == nil {
		if err := os.Rename(final, final+".old"); err != nil {
			return c, err
		}
	}
	if err := os.Rename(tmp, final); err != nil {
		_ = os.Rename(final+".old", final)
		return c, err
	}
	_ = os.RemoveAll(final + ".old")
	_ = os.WriteFile(filepath.Join(final, ".source"), []byte(source), 0o644)
	c.Dir = final
	c.Source = source
	return c, nil
}
