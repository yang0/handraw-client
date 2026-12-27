package skills

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/yang0/handraw-client/internal/ziputil"
)

const (
	maxRepoArchiveBytes    = 32 << 20 // 32 MiB max repo zip download
	maxRepoExtractFiles    = 1200     // cap extracted files per repo archive
	maxScanDepth           = 6
	maxFallbackDocsTotal   = 16000 // char budget fed to AI for non-standard repo conversion
	maxFallbackDocPerFile  = 4500
	stageSessionTTL        = 15 * time.Minute
	maxStageSessions       = 12
)

// ParsedSource describes a normalized user input (GitHub/AtomGit/Gitee/shorthand/npx/URL/local).
type ParsedSource struct {
	Raw          string `json:"raw"`
	Kind         string `json:"kind"` // github | atomgit | gitee | url | local | upload
	Owner        string `json:"owner,omitempty"`
	Repo         string `json:"repo,omitempty"`
	Branch       string `json:"branch,omitempty"`
	Subpath      string `json:"subpath,omitempty"`
	SkillFilter  string `json:"skillFilter,omitempty"`
	CanonicalURL string `json:"canonicalUrl,omitempty"`
	LocalPath    string `json:"localPath,omitempty"`
}

// ScannedSkill is one standard SKILL.md directory discovered anywhere in a source tree.
type ScannedSkill struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Version     string   `json:"version,omitempty"`
	RelDir      string   `json:"relDir"`
	AbsDir      string   `json:"-"`
	Content     string   `json:"content"`
	BodyPreview string   `json:"bodyPreview,omitempty"`
	ExtraFiles  []string `json:"extraFiles,omitempty"`
	Mentions    []string `json:"mentions,omitempty"`
}

// ScannedDoc is a non-SKILL.md manifest or markdown document collected for AI context.
type ScannedDoc struct {
	RelPath string `json:"relPath"`
	Kind    string `json:"kind"` // manifest | readme | prompt | rule | doc
	Excerpt string `json:"excerpt"`
}

// ScanBundle holds the Stage-1 deterministic full-tree scan result.
type ScanBundle struct {
	PlanID         string         `json:"planId"`
	Source         ParsedSource   `json:"source"`
	RepoLabel      string         `json:"repoLabel"`
	StageDir       string         `json:"-"`
	OwnsStageDir   bool           `json:"-"`
	StandardSkills []ScannedSkill `json:"standardSkills"`
	Manifests      []ScannedDoc   `json:"manifests,omitempty"`
	FallbackDocs   []ScannedDoc   `json:"fallbackDocs,omitempty"`
	FileTreeSample []string       `json:"fileTreeSample,omitempty"`
	CreatedAt      time.Time      `json:"-"`
}

// HeuristicSuiteGroup is a deterministic suite grouping proposed without AI cost.
type HeuristicSuiteGroup struct {
	SuiteID   string   `json:"suiteId"`
	SuiteName string   `json:"suiteName"`
	SuiteKind string   `json:"suiteKind"` // router | collection
	EntryID   string   `json:"entryId,omitempty"`
	SubIDs    []string `json:"subIds"`
	Reason    string   `json:"reason"`
}

// StageStore keeps short-lived scanned repo directories so commit doesn't re-download archives.
type StageStore struct {
	mu       sync.Mutex
	sessions map[string]*ScanBundle
}

func NewStageStore() *StageStore {
	return &StageStore{sessions: map[string]*ScanBundle{}}
}

func (st *StageStore) Put(b *ScanBundle) {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.pruneLocked()
	if b.CreatedAt.IsZero() {
		b.CreatedAt = time.Now()
	}
	st.sessions[b.PlanID] = b
}

func (st *StageStore) Get(planID string) (*ScanBundle, bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.pruneLocked()
	b, ok := st.sessions[strings.TrimSpace(planID)]
	return b, ok
}

func (st *StageStore) Delete(planID string) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if b, ok := st.sessions[planID]; ok {
		if b.OwnsStageDir && b.StageDir != "" {
			_ = os.RemoveAll(b.StageDir)
		}
		delete(st.sessions, planID)
	}
}

func (st *StageStore) pruneLocked() {
	now := time.Now()
	for id, b := range st.sessions {
		if now.Sub(b.CreatedAt) > stageSessionTTL {
			if b.OwnsStageDir && b.StageDir != "" {
				_ = os.RemoveAll(b.StageDir)
			}
			delete(st.sessions, id)
		}
	}
	if len(st.sessions) <= maxStageSessions {
		return
	}
	type pair struct {
		id string
		t  time.Time
	}
	arr := make([]pair, 0, len(st.sessions))
	for id, b := range st.sessions {
		arr = append(arr, pair{id: id, t: b.CreatedAt})
	}
	sort.Slice(arr, func(i, j int) bool { return arr[i].t.Before(arr[j].t) })
	for len(arr) > maxStageSessions {
		old := arr[0]
		arr = arr[1:]
		if b, ok := st.sessions[old.id]; ok {
			if b.OwnsStageDir && b.StageDir != "" {
				_ = os.RemoveAll(b.StageDir)
			}
			delete(st.sessions, old.id)
		}
	}
}

var (
	reOwnerRepoShort = regexp.MustCompile(`^([A-Za-z0-9_.-]+)/([A-Za-z0-9_.-]+)(?:/(.+))?$`)
	reNpxSkillsFlag  = regexp.MustCompile(`(?i)--skill(?:=|\s+)([^\s]+)`)
)

// ParseSmartSourceInput normalizes GitHub/AtomGit/Gitee URLs, owner/repo shorthand,
// `npx skills add ...` commands, HTTP direct links, and local paths.
func ParseSmartSourceInput(raw string) (ParsedSource, error) {
	s := strings.TrimSpace(raw)
	s = strings.Trim(s, `"'`+"`")
	if s == "" {
		return ParsedSource{}, errors.New("请粘贴 GitHub/AtomGit 仓库链接、命令或本地路径")
	}
	out := ParsedSource{Raw: s}

	// Support pasting CLI commands like: npx skills add owner/repo --skill foo
	low := strings.ToLower(s)
	if strings.HasPrefix(low, "npx ") || strings.HasPrefix(low, "pnpx ") || strings.HasPrefix(low, "bunx ") || strings.HasPrefix(low, "git clone ") {
		if m := reNpxSkillsFlag.FindStringSubmatch(s); len(m) == 2 {
			out.SkillFilter = strings.Trim(m[1], `"'`)
		}
		toks := strings.Fields(s)
		extracted := ""
		for i := len(toks) - 1; i >= 0; i-- {
			tok := strings.Trim(toks[i], `"'`)
			if strings.HasPrefix(tok, "-") {
				continue
			}
			if i > 0 && strings.EqualFold(toks[i-1], "--skill") {
				continue
			}
			if strings.HasPrefix(tok, "http://") || strings.HasPrefix(tok, "https://") || reOwnerRepoShort.MatchString(tok) {
				extracted = tok
				break
			}
		}
		if extracted != "" {
			s = extracted
		}
	}

	// Local filesystem path check (Windows drive, UNC, absolute Unix, or existing path)
	if isLikelyLocalPath(s) {
		out.Kind = "local"
		out.LocalPath = filepath.Clean(s)
		return out, nil
	}

	// Shorthand owner/repo[/subpath]
	if !strings.Contains(s, "://") && !strings.HasPrefix(s, "github.com/") && !strings.HasPrefix(s, "atomgit.com/") && !strings.HasPrefix(s, "gitee.com/") {
		if m := reOwnerRepoShort.FindStringSubmatch(s); len(m) >= 3 && !strings.Contains(m[1], ".") {
			owner, repo := m[1], strings.TrimSuffix(m[2], ".git")
			sub := strings.Trim(m[3], "/")
			out.Kind = "github"
			out.Owner = owner
			out.Repo = repo
			out.Subpath = sub
			out.CanonicalURL = fmt.Sprintf("https://github.com/%s/%s", owner, repo)
			return out, nil
		}
	}

	if strings.HasPrefix(strings.ToLower(s), "github.com/") || strings.HasPrefix(strings.ToLower(s), "atomgit.com/") || strings.HasPrefix(strings.ToLower(s), "gitee.com/") {
		s = "https://" + s
	}

	pu, err := url.Parse(s)
	if err != nil || (pu.Scheme != "http" && pu.Scheme != "https") {
		// Final fallback: check if local path exists
		if _, stErr := os.Stat(s); stErr == nil {
			out.Kind = "local"
			out.LocalPath = filepath.Clean(s)
			return out, nil
		}
		return ParsedSource{}, fmt.Errorf("无法识别该来源：%s（支持 GitHub/AtomGit/Gitee 链接、owner/repo、npx skills add 命令或本地路径）", s)
	}

	host := strings.ToLower(pu.Host)
	segs := strings.Split(strings.Trim(pu.Path, "/"), "/")

	if (host == "github.com" || host == "www.github.com") && len(segs) >= 2 {
		owner, repo := segs[0], strings.TrimSuffix(segs[1], ".git")
		out.Kind = "github"
		out.Owner = owner
		out.Repo = repo
		out.CanonicalURL = fmt.Sprintf("https://github.com/%s/%s", owner, repo)
		if len(segs) >= 4 && (segs[2] == "tree" || segs[2] == "blob") {
			out.Branch = segs[3]
			if len(segs) >= 5 {
				rest := strings.Join(segs[4:], "/")
				if segs[2] == "blob" {
					// If blob points directly to a markdown file inside repo, target its parent dir unless non-SKILL.md
					if strings.EqualFold(path.Base(rest), "SKILL.md") {
						d := path.Dir(rest)
						if d != "." {
							out.Subpath = d
						}
					} else {
						out.Subpath = rest
					}
				} else {
					out.Subpath = strings.Trim(rest, "/")
				}
			}
		}
		return out, nil
	}

	if (host == "atomgit.com" || host == "www.atomgit.com") && len(segs) >= 2 {
		owner, repo := segs[0], strings.TrimSuffix(segs[1], ".git")
		out.Kind = "atomgit"
		out.Owner = owner
		out.Repo = repo
		out.CanonicalURL = fmt.Sprintf("https://atomgit.com/%s/%s", owner, repo)
		if len(segs) >= 5 && segs[2] == "-" && (segs[3] == "tree" || segs[3] == "blob") {
			segs = append(segs[:2], segs[3:]...)
		}
		if len(segs) >= 4 && (segs[2] == "tree" || segs[2] == "blob") {
			out.Branch = segs[3]
			if len(segs) >= 5 {
				rest := strings.Join(segs[4:], "/")
				if segs[2] == "blob" && strings.EqualFold(path.Base(rest), "SKILL.md") {
					d := path.Dir(rest)
					if d != "." {
						out.Subpath = d
					}
				} else {
					out.Subpath = strings.Trim(rest, "/")
				}
			}
		}
		return out, nil
	}

	if host == "api.atomgit.com" && len(segs) >= 6 && segs[0] == "api" && segs[1] == "v5" && segs[2] == "repos" && segs[5] == "raw" {
		owner, repo := segs[3], strings.TrimSuffix(segs[4], ".git")
		out.Kind = "atomgit"
		out.Owner = owner
		out.Repo = repo
		out.Branch = strings.TrimSpace(pu.Query().Get("ref"))
		out.CanonicalURL = fmt.Sprintf("https://atomgit.com/%s/%s", owner, repo)
		if len(segs) >= 7 {
			rest := strings.Join(segs[6:], "/")
			if strings.EqualFold(path.Base(rest), "SKILL.md") {
				d := path.Dir(rest)
				if d != "." {
					out.Subpath = d
				}
			} else {
				out.Subpath = strings.Trim(rest, "/")
			}
		}
		return out, nil
	}

	if (host == "gitee.com" || host == "www.gitee.com") && len(segs) >= 2 {
		owner, repo := segs[0], strings.TrimSuffix(segs[1], ".git")
		out.Kind = "gitee"
		out.Owner = owner
		out.Repo = repo
		out.CanonicalURL = fmt.Sprintf("https://gitee.com/%s/%s", owner, repo)
		if len(segs) >= 4 && (segs[2] == "tree" || segs[2] == "blob") {
			out.Branch = segs[3]
			if len(segs) >= 5 {
				rest := strings.Join(segs[4:], "/")
				if segs[2] == "blob" && strings.EqualFold(path.Base(rest), "SKILL.md") {
					d := path.Dir(rest)
					if d != "." {
						out.Subpath = d
					}
				} else {
					out.Subpath = strings.Trim(rest, "/")
				}
			}
		}
		return out, nil
	}

	out.Kind = "url"
	out.CanonicalURL = s
	return out, nil
}

func isLikelyLocalPath(s string) bool {
	if len(s) >= 2 && s[1] == ':' && ((s[0] >= 'A' && s[0] <= 'Z') || (s[0] >= 'a' && s[0] <= 'z')) {
		return true
	}
	if strings.HasPrefix(s, "\\\\") || strings.HasPrefix(s, "/") || strings.HasPrefix(s, "./") || strings.HasPrefix(s, "../") || strings.HasPrefix(s, "~/") {
		return true
	}
	return false
}

// ScanSmartSource downloads/opens any source and performs a deterministic full-tree scan.
func ScanSmartSource(ctx context.Context, rawSource string, planID string) (*ScanBundle, error) {
	ps, err := ParseSmartSourceInput(rawSource)
	if err != nil {
		return nil, err
	}
	switch ps.Kind {
	case "local":
		return scanLocalPath(ps, planID)
	case "github":
		return scanGitRepoArchive(ctx, ps, planID)
	case "atomgit":
		return scanAtomGitRepo(ctx, ps, planID)
	case "gitee":
		return scanGitRepoArchive(ctx, ps, planID)
	case "url":
		return scanDirectURL(ctx, ps, planID)
	default:
		return nil, errors.New("不支持的 Skill 来源类型")
	}
}

// ScanUploadedBytes scans an uploaded .zip or .md file into a temporary staging dir.
func ScanUploadedBytes(filename string, raw []byte, planID string) (*ScanBundle, error) {
	if len(raw) == 0 {
		return nil, errors.New("上传文件内容为空")
	}
	if len(raw) > maxRepoArchiveBytes {
		return nil, errors.New("文件体积超过 32MB 限制")
	}
	ps := ParsedSource{
		Raw:          "upload:" + filepath.Base(filename),
		Kind:         "upload",
		CanonicalURL: "upload:" + filepath.Base(filename),
	}
	stageDir, err := os.MkdirTemp("", "handraw-skill-stage-*")
	if err != nil {
		return nil, err
	}
	isZip := strings.EqualFold(filepath.Ext(filename), ".zip") || (len(raw) >= 4 && string(raw[:4]) == "PK\x03\x04")
	if isZip {
		if err := extractArchiveToStage(raw, stageDir); err != nil {
			_ = os.RemoveAll(stageDir)
			return nil, err
		}
	} else {
		base := filepath.Base(filename)
		if base == "" || base == "." {
			base = "SKILL.md"
		}
		if err := os.WriteFile(filepath.Join(stageDir, base), raw, 0o644); err != nil {
			_ = os.RemoveAll(stageDir)
			return nil, err
		}
	}
	label := strings.TrimSuffix(filepath.Base(filename), filepath.Ext(filename))
	return buildScanBundleFromRoot(stageDir, true, ps, label, planID)
}

func scanLocalPath(ps ParsedSource, planID string) (*ScanBundle, error) {
	p := ps.LocalPath
	if strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			p = filepath.Join(home, p[2:])
		}
	}
	st, err := os.Stat(p)
	if err != nil {
		return nil, fmt.Errorf("找不到本地路径：%s", p)
	}
	if !st.IsDir() {
		raw, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		b, err := ScanUploadedBytes(filepath.Base(p), raw, planID)
		if err != nil {
			return nil, err
		}
		b.Source = ps
		return b, nil
	}
	return buildScanBundleFromRoot(p, false, ps, filepath.Base(p), planID)
}

func scanDirectURL(ctx context.Context, ps ParsedSource, planID string) (*ScanBundle, error) {
	hc := &http.Client{Timeout: 35 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ps.CanonicalURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "handraw-client")
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("下载失败（HTTP %d）：%s", resp.StatusCode, ps.CanonicalURL)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxRepoArchiveBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxRepoArchiveBytes {
		return nil, errors.New("远程文件超过 32MB 限制")
	}
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if strings.Contains(ct, "text/html") && !strings.HasPrefix(strings.TrimSpace(string(raw)), "---") {
		return nil, errors.New("该链接返回了 HTML 网页而非 Skill 文件或压缩包，请改贴 GitHub/AtomGit/Gitee 仓库链接")
	}
	pu, _ := url.Parse(ps.CanonicalURL)
	fname := path.Base(pu.Path)
	if fname == "" || fname == "/" || fname == "." {
		fname = "SKILL.md"
	}
	b, err := ScanUploadedBytes(fname, raw, planID)
	if err != nil {
		return nil, err
	}
	b.Source = ps
	return b, nil
}

// scanAtomGitRepo clones an AtomGit repository via shallow git clone because
// AtomGit's anonymous zipball/metadata endpoints return 401 and web archive URLs
// serve HTML SPA shells (#960).
func scanAtomGitRepo(ctx context.Context, ps ParsedSource, planID string) (*ScanBundle, error) {
	gitBin, err := exec.LookPath("git")
	if err != nil || gitBin == "" {
		return nil, errors.New("未检测到本机 git，无法拉取 AtomGit 仓库；请安装 git 或改用 GitHub 仓库链接")
	}
	stageDir, err := os.MkdirTemp("", "handraw-skill-stage-*")
	if err != nil {
		return nil, err
	}
	if strings.HasPrefix(ps.Branch, "-") {
		return nil, fmt.Errorf("非法的分支名称：%s", ps.Branch)
	}
	cloneURL := fmt.Sprintf("https://atomgit.com/%s/%s.git", ps.Owner, ps.Repo)
	branches := []string{"main", "master"}
	if ps.Branch != "" {
		branches = []string{ps.Branch}
	}
	var lastErr error
	cloned := false
	for _, br := range branches {
		_ = os.RemoveAll(stageDir)
		if mkErr := os.MkdirAll(stageDir, 0o755); mkErr != nil {
			lastErr = mkErr
			break
		}
		gctx, cancel := context.WithTimeout(ctx, 45*time.Second)
		cmd := exec.CommandContext(gctx, gitBin, "clone", "--depth", "1", "--branch", br, "--single-branch", "--", cloneURL, stageDir)
		cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GCM_INTERACTIVE=never", "GIT_ASKPASS=")
		out, cerr := cmd.CombinedOutput()
		cancel()
		if cerr == nil {
			ps.Branch = br
			cloned = true
			break
		}
		msg := strings.TrimSpace(string(out))
		if len(msg) > 200 {
			msg = msg[len(msg)-200:]
		}
		lastErr = fmt.Errorf("%v (%s)", cerr, msg)
	}
	if !cloned {
		_ = os.RemoveAll(stageDir)
		return nil, fmt.Errorf("无法拉取 AtomGit 仓库 %s/%s（请确认仓库公开且网络可访问）：%v", ps.Owner, ps.Repo, lastErr)
	}
	_ = os.RemoveAll(filepath.Join(stageDir, ".git"))
	scanRoot := stageDir
	if ps.Subpath != "" {
		cleanStage := filepath.Clean(stageDir)
		target := filepath.Clean(filepath.Join(cleanStage, filepath.FromSlash(ps.Subpath)))
		rel, rErr := filepath.Rel(cleanStage, target)
		if rErr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
			_ = os.RemoveAll(stageDir)
			return nil, fmt.Errorf("非法的子路径：%s", ps.Subpath)
		}
		if st, err := os.Stat(target); err == nil {
			if st.IsDir() {
				scanRoot = target
			} else {
				scanRoot = filepath.Dir(target)
			}
		}
	}
	bundle, err := buildScanBundleFromRoot(scanRoot, false, ps, ps.Repo, planID)
	if err != nil {
		_ = os.RemoveAll(stageDir)
		return nil, err
	}
	bundle.StageDir = stageDir
	bundle.OwnsStageDir = true
	return bundle, nil
}

func scanGitRepoArchive(ctx context.Context, ps ParsedSource, planID string) (*ScanBundle, error) {
	hc := &http.Client{Timeout: 45 * time.Second}
	branches := []string{}
	if ps.Branch != "" {
		branches = append(branches, ps.Branch)
	} else {
		branches = append(branches, "main", "master")
	}

	downloadArchive := func(u string) ([]byte, int, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return nil, 0, err
		}
		req.Header.Set("User-Agent", "handraw-client")
		resp, err := hc.Do(req)
		if err != nil {
			return nil, 0, err
		}
		defer resp.Body.Close()
		if resp.StatusCode >= 400 {
			return nil, resp.StatusCode, fmt.Errorf("HTTP %d", resp.StatusCode)
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, maxRepoArchiveBytes+1))
		if err != nil {
			return nil, resp.StatusCode, err
		}
		if len(data) > maxRepoArchiveBytes {
			return nil, resp.StatusCode, errors.New("仓库压缩包超过 32MB 限制，请改贴仓库内具体的子目录链接")
		}
		if len(data) < 4 || string(data[:4]) != "PK\x03\x04" {
			return nil, resp.StatusCode, errors.New("远端未返回有效的 ZIP 压缩包")
		}
		return data, resp.StatusCode, nil
	}

	var archiveBytes []byte
	var lastErr error
	tryBranches := func(list []string) {
		for _, br := range list {
			var archiveURL string
			if ps.Kind == "gitee" {
				archiveURL = fmt.Sprintf("https://gitee.com/%s/%s/repository/archive/%s.zip", ps.Owner, ps.Repo, url.PathEscape(br))
			} else {
				archiveURL = fmt.Sprintf("https://codeload.github.com/%s/%s/zip/refs/heads/%s", ps.Owner, ps.Repo, url.PathEscape(br))
			}
			data, _, err := downloadArchive(archiveURL)
			if err == nil {
				archiveBytes = data
				ps.Branch = br
				return
			}
			lastErr = err
		}
	}

	tryBranches(branches)

	// Fallback: query GitHub/Gitee repo metadata once to discover non-standard default branch (e.g. dev/v2).
	if len(archiveBytes) == 0 && ps.Branch == "" {
		var apiURL string
		if ps.Kind == "gitee" {
			apiURL = fmt.Sprintf("https://gitee.com/api/v5/repos/%s/%s", ps.Owner, ps.Repo)
		} else {
			apiURL = fmt.Sprintf("https://api.github.com/repos/%s/%s", ps.Owner, ps.Repo)
		}
		if req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil); err == nil {
			req.Header.Set("User-Agent", "handraw-client")
			if resp, err := hc.Do(req); err == nil {
				var meta struct {
					DefaultBranch string `json:"default_branch"`
				}
				_ = json.NewDecoder(io.LimitReader(resp.Body, 256<<10)).Decode(&meta)
				resp.Body.Close()
				if br := strings.TrimSpace(meta.DefaultBranch); br != "" && br != "main" && br != "master" {
					tryBranches([]string{br})
				}
			}
		}
	}

	if len(archiveBytes) == 0 {
		if lastErr != nil {
			return nil, fmt.Errorf("无法下载仓库 %s/%s（请确认仓库公开且网络可访问）：%v", ps.Owner, ps.Repo, lastErr)
		}
		return nil, fmt.Errorf("无法下载仓库 %s/%s", ps.Owner, ps.Repo)
	}

	stageDir, err := os.MkdirTemp("", "handraw-skill-stage-*")
	if err != nil {
		return nil, err
	}
	if err := extractArchiveToStage(archiveBytes, stageDir); err != nil {
		_ = os.RemoveAll(stageDir)
		return nil, err
	}

	scanRoot := stageDir
	if ps.Subpath != "" {
		cleanStage := filepath.Clean(stageDir)
		target := filepath.Clean(filepath.Join(cleanStage, filepath.FromSlash(ps.Subpath)))
		rel, rErr := filepath.Rel(cleanStage, target)
		if rErr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
			_ = os.RemoveAll(stageDir)
			return nil, fmt.Errorf("非法的子路径：%s", ps.Subpath)
		}
		if st, err := os.Stat(target); err == nil {
			if st.IsDir() {
				scanRoot = target
			} else {
				scanRoot = filepath.Dir(target)
			}
		}
	}
	bundle, err := buildScanBundleFromRoot(scanRoot, false, ps, ps.Repo, planID)
	if err != nil {
		_ = os.RemoveAll(stageDir)
		return nil, err
	}
	bundle.StageDir = stageDir
	bundle.OwnsStageDir = true
	return bundle, nil
}

func extractArchiveToStage(raw []byte, stageDir string) error {
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return fmt.Errorf("ZIP 解析失败：%w", err)
	}
	// Strip single common top-level wrapper folder (standard GitHub/Gitee archive layout).
	commonRoot := detectSingleZipTopDir(zr.File)
	_, err = ziputil.ExtractFiles(zr.File, stageDir, ziputil.Options{
		Prefix:        commonRoot,
		MaxFiles:      maxRepoExtractFiles,
		MaxFileBytes:  maxSkillFileBytes,
		MaxTotalBytes: maxRepoArchiveBytes * 2,
		SkipMacOSX:    true,
	})
	return err
}

func detectSingleZipTopDir(files []*zip.File) string {
	var top string
	for _, f := range files {
		clean := path.Clean(strings.ReplaceAll(f.Name, "\\", "/"))
		if clean == "." || strings.HasPrefix(clean, "__MACOSX") || strings.HasPrefix(clean, "../") {
			continue
		}
		parts := strings.Split(strings.TrimPrefix(clean, "/"), "/")
		if len(parts) < 2 {
			return ""
		}
		if top == "" {
			top = parts[0]
		} else if top != parts[0] {
			return ""
		}
	}
	if top == "" {
		return ""
	}
	return top + "/"
}

var skipScanDirs = map[string]bool{
	".git": true, "node_modules": true, "__pycache__": true, ".venv": true,
	"venv": true, "dist": true, "build": true, "target": true, ".next": true,
	".nuxt": true, "vendor": true, ".idea": true, ".vscode": true,
}

func buildScanBundleFromRoot(rootDir string, ownsStage bool, ps ParsedSource, label string, planID string) (*ScanBundle, error) {
	bundle := &ScanBundle{
		PlanID:       planID,
		Source:       ps,
		RepoLabel:    firstNonEmpty(label, filepath.Base(rootDir), "skill-repo"),
		StageDir:     rootDir,
		OwnsStageDir: ownsStage,
		CreatedAt:    time.Now(),
	}

	var treeSample []string
	var fallbackCandidates []struct {
		rel      string
		abs      string
		kind     string
		priority int
	}
	seenSkillDir := map[string]bool{}

	_ = filepath.WalkDir(rootDir, func(p string, d os.DirEntry, wErr error) error {
		if wErr != nil {
			return nil
		}
		rel, err := filepath.Rel(rootDir, p)
		if err != nil {
			return nil
		}
		relSlash := filepath.ToSlash(rel)
		if rel == "." {
			return nil
		}
		depth := strings.Count(relSlash, "/")
		base := d.Name()
		if d.IsDir() {
			if skipScanDirs[strings.ToLower(base)] || depth >= maxScanDepth {
				return filepath.SkipDir
			}
			return nil
		}
		if len(treeSample) < 80 {
			treeSample = append(treeSample, relSlash)
		}

		lowBase := strings.ToLower(base)
		// 1. Standard SKILL.md discovery
		if lowBase == "skill.md" {
			dirAbs := filepath.Dir(p)
			if seenSkillDir[dirAbs] {
				return nil
			}
			raw, rErr := readTextFileLimited(p, maxSkillFileBytes)
			if rErr != nil || strings.TrimSpace(raw) == "" {
				return nil
			}
			seenSkillDir[dirAbs] = true
			dirRel, _ := filepath.Rel(rootDir, dirAbs)
			dirRelSlash := filepath.ToSlash(dirRel)
			if dirRelSlash == "." {
				dirRelSlash = ""
			}
			name, desc, body, ver := ParseFrontmatterFull(raw)
			fallbackName := filepath.Base(dirAbs)
			if dirRelSlash == "" {
				fallbackName = bundle.RepoLabel
			}
			id := SanitizeID(firstNonEmpty(name, fallbackName))
			if id == "" {
				id = SanitizeID(fallbackName)
			}
			if id == BuiltinHandrawSkillID {
				id = id + "-imported"
			}
			var extras []string
			if entries, eErr := os.ReadDir(dirAbs); eErr == nil {
				for _, e := range entries {
					if strings.EqualFold(e.Name(), "SKILL.md") || strings.HasPrefix(e.Name(), ".") {
						continue
					}
					extras = append(extras, e.Name())
				}
			}
			bundle.StandardSkills = append(bundle.StandardSkills, ScannedSkill{
				ID:          id,
				Name:        firstNonEmpty(name, fallbackName, id),
				Description: desc,
				Version:     ver,
				RelDir:      dirRelSlash,
				AbsDir:      dirAbs,
				Content:     strings.ReplaceAll(raw, "\r\n", "\n"),
				BodyPreview: truncateRunes(body, 600),
				ExtraFiles:  extras,
			})
			return nil
		}

		// 2. Suite / Plugin manifests
		if lowBase == "plugin.json" || lowBase == "marketplace.json" || lowBase == "skills.json" || (lowBase == "package.json" && depth == 0) {
			if raw, rErr := readTextFileLimited(p, 16<<10); rErr == nil && strings.TrimSpace(raw) != "" {
				bundle.Manifests = append(bundle.Manifests, ScannedDoc{
					RelPath: relSlash,
					Kind:    "manifest",
					Excerpt: truncateRunes(raw, 2500),
				})
			}
			return nil
		}

		// 3. Fallback markdown/prompt/rule documents (used if 0 SKILL.md found, or root README context)
		ext := strings.ToLower(filepath.Ext(base))
		lowRel := strings.ToLower(relSlash)
		if lowBase == "readme.md" && depth <= 1 {
			fallbackCandidates = append(fallbackCandidates, struct {
				rel, abs, kind string
				priority       int
			}{relSlash, p, "readme", 10})
		} else if lowBase == "agents.md" || lowBase == "claude.md" || lowBase == ".cursorrules" || strings.HasSuffix(lowBase, ".mdc") {
			fallbackCandidates = append(fallbackCandidates, struct {
				rel, abs, kind string
				priority       int
			}{relSlash, p, "rule", 15})
		} else if (ext == ".md" || ext == ".txt") && (strings.Contains(lowRel, "prompt") || strings.Contains(lowRel, "skill") || strings.Contains(lowRel, "rule") || strings.Contains(lowRel, "agent")) {
			fallbackCandidates = append(fallbackCandidates, struct {
				rel, abs, kind string
				priority       int
			}{relSlash, p, "prompt", 20})
		} else if ext == ".md" && depth <= 2 && !strings.Contains(lowBase, "license") && !strings.Contains(lowBase, "changelog") && !strings.Contains(lowBase, "contributing") {
			fallbackCandidates = append(fallbackCandidates, struct {
				rel, abs, kind string
				priority       int
			}{relSlash, p, "doc", 30 + depth})
		}
		return nil
	})

	// Apply optional --skill filter from `npx skills add owner/repo --skill foo`
	if ps.SkillFilter != "" && len(bundle.StandardSkills) > 1 {
		want := SanitizeID(ps.SkillFilter)
		var matched []ScannedSkill
		for _, sk := range bundle.StandardSkills {
			if sk.ID == want || strings.EqualFold(sk.Name, ps.SkillFilter) || strings.EqualFold(filepath.Base(sk.RelDir), ps.SkillFilter) {
				matched = append(matched, sk)
			}
		}
		if len(matched) > 0 {
			bundle.StandardSkills = matched
		}
	}

	// Deduplicate IDs if two SKILL.md in different subdirs share the same frontmatter name
	usedIDs := map[string]int{}
	for i := range bundle.StandardSkills {
		id := bundle.StandardSkills[i].ID
		if usedIDs[id] > 0 {
			base := SanitizeID(filepath.Base(bundle.StandardSkills[i].RelDir))
			if base != "" && usedIDs[base] == 0 {
				id = base
			} else {
				id = fmt.Sprintf("%s-%d", id, usedIDs[id]+1)
			}
			bundle.StandardSkills[i].ID = id
		}
		usedIDs[id]++
	}

	// Compute outbound cross-references (mentions) among peer skills in the same scan
	if len(bundle.StandardSkills) > 1 {
		for i := range bundle.StandardSkills {
			lowBody := strings.ToLower(bundle.StandardSkills[i].Content)
			var mentions []string
			for j := range bundle.StandardSkills {
				if i == j {
					continue
				}
				peerID := strings.ToLower(bundle.StandardSkills[j].ID)
				if len(peerID) < 3 {
					continue
				}
				if strings.Contains(lowBody, peerID) {
					mentions = append(mentions, bundle.StandardSkills[j].ID)
				}
			}
			bundle.StandardSkills[i].Mentions = mentions
		}
	}

	sort.Slice(bundle.StandardSkills, func(i, j int) bool {
		if len(bundle.StandardSkills[i].Mentions) != len(bundle.StandardSkills[j].Mentions) {
			return len(bundle.StandardSkills[i].Mentions) > len(bundle.StandardSkills[j].Mentions)
		}
		return bundle.StandardSkills[i].ID < bundle.StandardSkills[j].ID
	})

	// Collect prioritized docs: always include root README for suite naming; if 0 SKILL.md found, collect up to budget.
	sort.Slice(fallbackCandidates, func(i, j int) bool {
		if fallbackCandidates[i].priority != fallbackCandidates[j].priority {
			return fallbackCandidates[i].priority < fallbackCandidates[j].priority
		}
		return fallbackCandidates[i].rel < fallbackCandidates[j].rel
	})
	totalChars := 0
	maxDocs := 12
	if len(bundle.StandardSkills) > 0 {
		maxDocs = 2 // Only need README / top doc for context when SKILL.md already exists
	}
	for _, c := range fallbackCandidates {
		if len(bundle.FallbackDocs) >= maxDocs || totalChars >= maxFallbackDocsTotal {
			break
		}
		raw, err := readTextFileLimited(c.abs, 64<<10)
		if err != nil || strings.TrimSpace(raw) == "" {
			continue
		}
		remain := maxFallbackDocsTotal - totalChars
		limit := maxFallbackDocPerFile
		if remain < limit {
			limit = remain
		}
		ex := truncateRunes(strings.ReplaceAll(raw, "\r\n", "\n"), limit)
		totalChars += len([]rune(ex))
		bundle.FallbackDocs = append(bundle.FallbackDocs, ScannedDoc{
			RelPath: c.rel,
			Kind:    c.kind,
			Excerpt: ex,
		})
	}
	bundle.FileTreeSample = treeSample
	return bundle, nil
}

func readTextFileLimited(p string, maxBytes int64) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxBytes))
	if err != nil {
		return "", err
	}
	// Reject obvious binary files containing NUL bytes
	if bytes.IndexByte(data, 0) >= 0 {
		return "", errors.New("binary file")
	}
	return string(data), nil
}

func truncateRunes(s string, max int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}

// AnalyzeSuiteHeuristic performs zero-cost deterministic grouping for a scanned multi-skill bundle.
func AnalyzeSuiteHeuristic(bundle *ScanBundle) []HeuristicSuiteGroup {
	if bundle == nil || len(bundle.StandardSkills) < 2 {
		return nil
	}
	items := make([]heuristicSkillInput, 0, len(bundle.StandardSkills))
	for _, sk := range bundle.StandardSkills {
		items = append(items, heuristicSkillInput{
			ID:          sk.ID,
			Name:        sk.Name,
			Description: sk.Description,
			Content:     sk.Content,
			Mentions:    sk.Mentions,
			GroupKey:    bundle.RepoLabel,
		})
	}
	// If all skills come from a single repo, first try single-repo suite analysis;
	// if distinct prefix families exist inside a mega-monorepo, still allow clean grouping.
	groups := analyzeSkillInputsHeuristic(items, true, bundle.RepoLabel)
	return groups
}

// AnalyzeInstalledHeuristic analyzes already-installed flat skills (e.g., from local harness imports)
// and proposes clean router / collection groupings without any LLM call.
func AnalyzeInstalledHeuristic(installed []Skill) []HeuristicSuiteGroup {
	var items []heuristicSkillInput
	for _, sk := range installed {
		if sk.Builtin {
			continue
		}
		items = append(items, heuristicSkillInput{
			ID:          sk.ID,
			Name:        sk.Name,
			Description: sk.Description,
			Content:     sk.Content,
			GroupKey:    extractPrefixFamily(sk.ID),
		})
	}
	if len(items) < 2 {
		return nil
	}
	// Populate cross-references among installed skills
	for i := range items {
		low := strings.ToLower(items[i].Content)
		for j := range items {
			if i == j || len(items[j].ID) < 3 {
				continue
			}
			if strings.Contains(low, strings.ToLower(items[j].ID)) {
				items[i].Mentions = append(items[i].Mentions, items[j].ID)
			}
		}
	}
	return analyzeSkillInputsHeuristic(items, false, "")
}

type heuristicSkillInput struct {
	ID          string
	Name        string
	Description string
	Content     string
	Mentions    []string
	GroupKey    string
}

var dispatcherKeywords = []string{
	"调度台", "总入口", "技能调度", "路由器", "编排器", "入口技能",
	"orchestrator", "dispatcher", "router", "entry point", "hub", "suite", "toolkit",
}

func extractPrefixFamily(id string) string {
	id = SanitizeID(id)
	if idx := strings.IndexByte(id, '-'); idx >= 2 {
		return id[:idx]
	}
	return id
}

func analyzeSkillInputsHeuristic(items []heuristicSkillInput, singleRepo bool, repoLabel string) []HeuristicSuiteGroup {
	// Bucket by prefix family first (so dbs + dbs-* land in bucket "dbs")
	buckets := map[string][]heuristicSkillInput{}
	for _, it := range items {
		k := extractPrefixFamily(it.ID)
		buckets[k] = append(buckets[k], it)
	}

	// If singleRepo and prefix bucketing leaves scattered singletons, merge them into one repo suite
	if singleRepo {
		hasMultiPrefix := false
		for _, b := range buckets {
			if len(b) >= 2 {
				hasMultiPrefix = true
				break
			}
		}
		if !hasMultiPrefix || len(buckets) > 4 {
			suiteID := SanitizeID(firstNonEmpty(repoLabel, "skill-suite"))
			buckets = map[string][]heuristicSkillInput{suiteID: items}
		} else {
			// If one dominant bucket has >= 60% of repo skills, pull stragglers into the same repo suite
			for _, b := range buckets {
				if len(b)*10 >= len(items)*6 && len(buckets) > 1 {
					suiteID := SanitizeID(firstNonEmpty(repoLabel, extractPrefixFamily(b[0].ID)))
					buckets = map[string][]heuristicSkillInput{suiteID: items}
					break
				}
			}
		}
	}

	var keys []string
	for k, b := range buckets {
		if len(b) >= 2 {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)

	var groups []HeuristicSuiteGroup
	for _, k := range keys {
		members := buckets[k]
		if len(members) < 2 {
			continue
		}
		memberSet := map[string]bool{}
		for _, m := range members {
			memberSet[m.ID] = true
		}

		// Score each member for being the suite's Router Entry
		bestIdx := -1
		bestScore := 0
		for i, m := range members {
			score := 0
			// Exact prefix root match (e.g., "dbs" among "dbs-action", "dbs-content"...)
			if m.ID == k {
				score += 40
			}
			// Outbound mentions of sibling skills inside the same group
			inGroupMentions := 0
			for _, target := range m.Mentions {
				if memberSet[target] {
					inGroupMentions++
				}
			}
			if inGroupMentions >= 2 {
				score += 30 + inGroupMentions*6
			} else if inGroupMentions == 1 && len(members) <= 3 {
				score += 18
			}
			// Dispatcher / router keywords in name or description
			metaLow := strings.ToLower(m.Name + " " + m.Description)
			for _, kw := range dispatcherKeywords {
				if strings.Contains(metaLow, kw) {
					score += 20
					break
				}
			}
			if score > bestScore {
				bestScore = score
				bestIdx = i
			}
		}

		suiteID := SanitizeID(firstNonEmpty(k, repoLabel, "suite"))
		if bestIdx >= 0 && bestScore >= 35 {
			entry := members[bestIdx]
			var subs []string
			for i, m := range members {
				if i == bestIdx {
					continue
				}
				subs = append(subs, m.ID)
			}
			sort.Strings(subs)
			groups = append(groups, HeuristicSuiteGroup{
				SuiteID:   suiteID,
				SuiteName: firstNonEmpty(entry.Name, repoLabel, suiteID),
				SuiteKind: SuiteKindRouter,
				EntryID:   entry.ID,
				SubIDs:    subs,
				Reason:    fmt.Sprintf("识别到主入口「%s」并关联 %d 个同源子技能", entry.Name, len(subs)),
			})
		} else {
			var subs []string
			for _, m := range members {
				subs = append(subs, m.ID)
			}
			sort.Strings(subs)
			suiteDisplay := firstNonEmpty(repoLabel, strings.ToUpper(k)+" 技能套件")
			if !singleRepo {
				suiteDisplay = k + " 工具集"
			}
			groups = append(groups, HeuristicSuiteGroup{
				SuiteID:   suiteID,
				SuiteName: suiteDisplay,
				SuiteKind: SuiteKindCollection,
				SubIDs:    subs,
				Reason:    fmt.Sprintf("归组 %d 个同前缀/同源平行技能为折叠工具集", len(subs)),
			})
		}
	}
	return groups
}
