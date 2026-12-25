// Package harnesses discovers and invokes locally installed AI coding/agent
// harness CLIs (Antigravity agy, Claude Code, Codex, OpenCode, Gemini CLI, DSH,
// and user-defined custom CLIs) behind one cross-platform, stdin-safe interface (#119).
package harnesses

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

// Message is one role/content chat turn passed to a local harness.
type Message struct {
	Role    string `json:"role"`
	Content any    `json:"content,omitempty"`
}

const (
	DefaultTimeoutSec = 180
	MinTimeoutSec     = 15
	MaxTimeoutSec     = 600
	maxOutputBytes    = 4 << 20 // 4 MiB safety cap
)

// Spec defines a built-in supported local AI harness CLI.
type Spec struct {
	ID            string
	Name          string
	Driver        string
	Core          bool // flagship harnesses always shown prominently even when not installed
	Binaries      []string
	ExtraDirs     func() []string     // per-harness native installer locations
	ConfigDirs    []string            // relative to $HOME (or absolute)
	ConfigEnvVars []string            // env vars overriding config directory
	ConfigShared  bool                // config dir is shared with an editor/IDE (do not warn solely from dir)
	BinReject     func(string) bool   // optional collision filter (e.g. VS Code copilot-shim, Go goose)
	Description   string
	Homepage      string
}

// Config is the user-persisted configuration for a built-in override or custom harness.
type Config struct {
	ID         string   `json:"id"`
	Name       string   `json:"name,omitempty"`
	Driver     string   `json:"driver,omitempty"`
	Enabled    *bool    `json:"enabled,omitempty"`
	Command    string   `json:"command,omitempty"`   // optional explicit binary path or command name
	Model      string   `json:"model,omitempty"`     // optional sub-model flag value
	ExtraArgs  []string `json:"extraArgs,omitempty"` // optional extra CLI flags
	WorkDir    string   `json:"workDir,omitempty"`   // optional explicit working directory
	TimeoutSec int      `json:"timeoutSec,omitempty"`
	Custom     bool     `json:"custom,omitempty"`
}

// Status describes a harness's live detection, configuration, and availability.
type Status struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	Driver          string   `json:"driver"`
	Description     string   `json:"description,omitempty"`
	Homepage        string   `json:"homepage,omitempty"`
	Builtin         bool     `json:"builtin"`
	Core            bool     `json:"core,omitempty"`
	Custom          bool     `json:"custom,omitempty"`
	Detected        bool     `json:"detected"`
	Enabled         bool     `json:"enabled"`
	Available       bool     `json:"available"`
	SupportsVision  bool     `json:"supportsVision"`
	ResolvedPath    string   `json:"resolvedPath,omitempty"`
	DetectionSource string   `json:"detectionSource,omitempty"`
	Candidates      []string `json:"candidates,omitempty"`
	ConfigDetected  bool     `json:"configDetected,omitempty"`
	ConfigDir       string   `json:"configDir,omitempty"`
	DiagnosticHint  string   `json:"diagnosticHint,omitempty"`
	Command         string        `json:"command,omitempty"`
	Model           string        `json:"model,omitempty"`
	Models          []ModelOption `json:"models,omitempty"`
	ExtraArgs       []string      `json:"extraArgs,omitempty"`
	WorkDir         string        `json:"workDir,omitempty"`
	TimeoutSec      int           `json:"timeoutSec"`
	DefaultRef      string        `json:"defaultRef"`
}

// ChatRequest is a single text/planning/vision turn sent to a local harness.
type ChatRequest struct {
	Messages   []Message
	Images     []string // optional absolute local image file paths for multimodal CLIs
	JSONMode   bool
	Model      string // optional per-call sub-model override
	WorkDir    string // optional per-call workdir override
	SessionKey string // optional session key to reuse a warm persistent subprocess (e.g. agy stream-json)
	ToolMode   string // "", "read-only" (default), "workspace-write", or "full-access" (#435)
}

// BuildOptions controls optional tool/sandbox flags when constructing harness CLI args (#435).
type BuildOptions struct {
	ToolMode string // "", "read-only", "workspace-write", "full-access"
	WorkDir  string // workspace directory passed via --add-dir when tools are enabled
}

// NormalizeToolMode canonicalizes harness tool permission modes.
func NormalizeToolMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "workspace-write", "workspace", "write":
		return "workspace-write"
	case "full-access", "full", "danger-full-access", "exec":
		return "full-access"
	case "read-only", "readonly", "plan":
		return "read-only"
	default:
		return ""
	}
}

// ChatResult is the normalized assistant reply from a local harness.
type ChatResult struct {
	Text        string `json:"text"`
	HarnessID   string `json:"harnessId"`
	Driver      string `json:"driver"`
	Model       string `json:"model,omitempty"`
	ElapsedMs   int64  `json:"elapsedMs"`
	WarmSession bool   `json:"warmSession,omitempty"`
}

func envJoin(envKey string, elems ...string) string {
	base := strings.TrimSpace(os.Getenv(envKey))
	if base == "" {
		return ""
	}
	parts := append([]string{base}, elems...)
	return filepath.Join(parts...)
}

func homeJoin(elems ...string) string {
	home, _ := os.UserHomeDir()
	if home == "" {
		return ""
	}
	parts := append([]string{home}, elems...)
	return filepath.Join(parts...)
}

// BuiltinSpecs returns the catalog of first-class local AI harnesses,
// covering both core flagship CLIs and extended Magpie-catalog CLIs.
func BuiltinSpecs() []Spec {
	return []Spec{
		// ---- Core flagship harnesses (always visible in UI) ----
		{
			ID:       "agy",
			Name:     "Antigravity (agy)",
			Driver:   "agy",
			Core:     true,
			Binaries: []string{"agy"},
			ExtraDirs: func() []string {
				if runtime.GOOS == "windows" {
					return []string{
						envJoin("LOCALAPPDATA", "agy", "bin"),
						envJoin("LOCALAPPDATA", "Programs", "Antigravity", "bin"),
						envJoin("LOCALAPPDATA", "Programs", "Antigravity IDE", "bin"),
						envJoin("LOCALAPPDATA", "Programs", "antigravity", "bin"),
					}
				}
				return []string{
					homeJoin(".local", "bin"),
					"/Applications/Antigravity.app/Contents/Resources/app/bin",
				}
			},
			ConfigDirs:  []string{".gemini/antigravity", ".antigravity"},
			Description: "Google Antigravity CLI，支持本地 Skill、思考模式与流式输出",
			Homepage:    "https://antigravity.google",
		},
		{
			ID:       "claude",
			Name:     "Claude Code",
			Driver:   "claude",
			Core:     true,
			Binaries: []string{"claude"},
			ExtraDirs: func() []string {
				return []string{
					homeJoin(".local", "bin"),
					homeJoin(".claude", "local"),
				}
			},
			ConfigDirs:    []string{".claude"},
			ConfigEnvVars: []string{"CLAUDE_CONFIG_DIR"},
			Description:   "Anthropic Claude Code CLI，复用本机订阅与 Skills",
			Homepage:      "https://docs.anthropic.com/en/docs/claude-code",
		},
		{
			ID:       "codex",
			Name:     "Codex CLI",
			Driver:   "codex",
			Core:     true,
			Binaries: []string{"codex"},
			ExtraDirs: func() []string {
				if runtime.GOOS == "windows" {
					return []string{
						envJoin("LOCALAPPDATA", "Programs", "OpenAI", "Codex", "bin"),
						homeJoin(".codex", "packages", "standalone", "current", "bin"),
					}
				}
				return []string{
					homeJoin(".codex", "packages", "standalone", "current", "bin"),
				}
			},
			ConfigDirs:    []string{".codex"},
			ConfigEnvVars: []string{"CODEX_HOME"},
			Description:   "OpenAI Codex CLI，支持只读沙箱非交互执行",
			Homepage:      "https://github.com/openai/codex",
		},
		{
			ID:       "opencode",
			Name:     "OpenCode",
			Driver:   "opencode",
			Core:     true,
			Binaries: []string{"opencode"},
			ExtraDirs: func() []string {
				return []string{homeJoin(".opencode", "bin")}
			},
			ConfigDirs:    []string{".config/opencode", ".opencode"},
			ConfigEnvVars: []string{"OPENCODE_CONFIG_DIR"},
			Description:   "开源多模型终端 Agent，支持多提供商切换",
			Homepage:      "https://opencode.ai",
		},
		{
			ID:            "gemini",
			Name:          "Gemini CLI",
			Driver:        "gemini",
			Core:          true,
			Binaries:      []string{"gemini"},
			ConfigDirs:    []string{".gemini"},
			ConfigEnvVars: []string{"GEMINI_CLI_HOME"},
			Description:   "Google Gemini CLI，支持只读计划模式与结构化输出",
			Homepage:      "https://github.com/google-gemini/gemini-cli",
		},
		{
			ID:            "dsh",
			Name:          "DeepSeek Harness (DSH)",
			Driver:        "dsh",
			Core:          true,
			Binaries:      []string{"dsh"},
			ExtraDirs:     dshDesktopCliDirs,
			ConfigDirs:    []string{".dsh"},
			ConfigEnvVars: []string{"DSH_HOME"},
			Description:   "DeepSeek Harness 本地 CLI（自动识别 DeepSeek Harness 桌面端内置 dsh，以 headless 模式运行）",
			Homepage:      "https://github.com/deepseek-ai",
		},

		// ---- Extended Magpie-catalog harnesses ----
		{
			ID:       "kimi",
			Name:     "Kimi Code",
			Driver:   "kimi",
			Binaries: []string{"kimi"},
			ExtraDirs: func() []string {
				return []string{homeJoin(".kimi-code", "bin")}
			},
			ConfigDirs:  []string{".kimi", ".kimi-code"},
			Description: "Moonshot Kimi Code CLI，支持本地配置与非交互提示执行",
			Homepage:    "https://moonshotai.github.io/kimi-code/",
		},
		{
			ID:       "qwen",
			Name:     "Qwen Code",
			Driver:   "qwen",
			Binaries: []string{"qwen"},
			ExtraDirs: func() []string {
				if runtime.GOOS == "windows" {
					return []string{envJoin("LOCALAPPDATA", "qwen-code", "bin")}
				}
				return []string{homeJoin(".qwen", "bin")}
			},
			ConfigDirs:  []string{".qwen"},
			Description: "通义 Qwen Code CLI，支持标准输入与 JSON 结构化输出",
			Homepage:    "https://github.com/QwenLM/qwen-code",
		},
		{
			ID:            "hermes",
			Name:          "Hermes Agent",
			Driver:        "hermes",
			Binaries:      []string{"hermes"},
			ConfigDirs:    []string{".hermes"},
			ConfigEnvVars: []string{"HERMES_HOME"},
			Description:   "Hermes Agent 本地终端助手，支持单次静默查询与自定义提供商",
			Homepage:      "https://github.com/NousResearch/hermes-agent",
		},
		{
			ID:       "grok",
			Name:     "Grok Build",
			Driver:   "grok",
			Binaries: []string{"grok"},
			ExtraDirs: func() []string {
				return []string{homeJoin(".grok", "bin")}
			},
			ConfigDirs:  []string{".grok"},
			BinReject:   isNonGrokBuildBinary,
			Description: "xAI Grok Build CLI，支持只读计划模式与 JSON 输出",
			Homepage:    "https://x.ai",
		},
		{
			ID:       "omp",
			Name:     "Oh My Pi (omp)",
			Driver:   "omp",
			Binaries: []string{"omp"},
			ExtraDirs: func() []string {
				if runtime.GOOS == "windows" {
					return []string{envJoin("LOCALAPPDATA", "omp")}
				}
				return []string{homeJoin(".local", "bin")}
			},
			ConfigDirs:  []string{".omp"},
			Description: "Oh My Pi 多模型编程 Agent，支持非交互打印与多提供商路由",
			Homepage:    "https://omp.sh",
		},
		{
			ID:            "pi",
			Name:          "Pi Coding Agent",
			Driver:        "pi",
			Binaries:      []string{"pi"},
			ConfigDirs:    []string{".pi"},
			ConfigEnvVars: []string{"PI_CODING_AGENT_DIR"},
			Description:   "Pi 终端编程 Agent，支持轻量无头打印模式",
			Homepage:      "https://github.com/badlogic/pi-mono",
		},
		{
			ID:       "cursor",
			Name:     "Cursor CLI",
			Driver:   "cursor",
			Binaries: []string{"cursor-agent"},
			ExtraDirs: func() []string {
				if runtime.GOOS == "windows" {
					return []string{envJoin("LOCALAPPDATA", "cursor-agent")}
				}
				return []string{homeJoin(".local", "bin")}
			},
			ConfigDirs:   []string{".cursor"},
			ConfigShared: true, // shared with Cursor Editor
			BinReject:    isNonCursorAgentBinary,
			Description:  "Cursor 官方终端 Agent CLI（cursor-agent）",
			Homepage:     "https://cursor.com",
		},
		{
			ID:          "codebuddy",
			Name:        "CodeBuddy CLI",
			Driver:      "codebuddy",
			Binaries:    []string{"codebuddy"},
			ConfigDirs:  []string{".codebuddy"},
			Description: "腾讯 CodeBuddy 本地 CLI Agent",
			Homepage:    "https://copilot.tencent.com",
		},
		{
			ID:           "copilot",
			Name:         "GitHub Copilot CLI",
			Driver:       "copilot",
			Binaries:     []string{"copilot"},
			ConfigDirs:   []string{".copilot"},
			ConfigShared: true, // shared with VS Code / JetBrains plugin
			BinReject:    isEditorCopilotShim,
			Description:  "GitHub Copilot 独立命令行 Agent（自动排除 VS Code shim）",
			Homepage:     "https://github.com/features/copilot/cli",
		},
		{
			ID:          "goose",
			Name:        "Goose CLI",
			Driver:      "goose",
			Binaries:    []string{"goose"},
			ConfigDirs:  []string{".config/goose"},
			BinReject:   isGoBinary, // exclude Go pressly/goose SQL migration tool
			Description: "Block 开源 Goose 本地 Agent（自动排除同名 Go 数据库迁移工具）",
			Homepage:    "https://block.github.io/goose/",
		},
		{
			ID:          "cline",
			Name:        "Cline CLI",
			Driver:      "cline",
			Binaries:    []string{"cline"},
			ConfigDirs:  []string{".cline"},
			Description: "Cline 命令行编程助手",
			Homepage:    "https://cline.bot",
		},
		{
			ID:          "droid",
			Name:        "Factory Droid",
			Driver:      "droid",
			Binaries:    []string{"droid"},
			ConfigDirs:  []string{".factory"},
			Description: "Factory Droid 本地终端 Agent",
			Homepage:    "https://factory.ai",
		},
		{
			ID:          "crush",
			Name:        "Crush",
			Driver:      "crush",
			Binaries:    []string{"crush"},
			ConfigDirs:  []string{".config/crush"},
			Description: "Charm Crush 多模型终端编程助手",
			Homepage:    "https://github.com/charmbracelet/crush",
		},
		{
			ID:          "qoder",
			Name:        "Qoder CLI",
			Driver:      "qoder",
			Binaries:    []string{"qodercli", "qoder"},
			ConfigDirs:  []string{".qoder"},
			Description: "Qoder 本地终端 Agent CLI",
			Homepage:    "https://qoder.com",
		},
		{
			ID:          "kiro",
			Name:        "Kiro CLI",
			Driver:      "kiro",
			Binaries:    []string{"kiro-cli", "kiro"},
			ConfigDirs:  []string{".kiro"},
			Description: "AWS Kiro 本地终端 Agent CLI",
			Homepage:    "https://kiro.dev",
		},
	}
}

// ValidID checks whether a harness ID is safe for refs ("harness:<id>") and URLs.
var validIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,39}$`)

func ValidID(id string) bool {
	return validIDRe.MatchString(id)
}

// DriverSupportsVision reports whether a local CLI harness driver reliably
// forwards local image files / read access to a multimodal model (#899).
func DriverSupportsVision(driver string) bool {
	switch NormalizeDriver(driver) {
	case "codex", "opencode", "claude", "dsh":
		return true
	default:
		return false
	}
}

func NormalizeDriver(d string) string {
	switch strings.ToLower(strings.TrimSpace(d)) {
	case "agy", "antigravity":
		return "agy"
	case "claude", "claude-code":
		return "claude"
	case "codex":
		return "codex"
	case "opencode":
		return "opencode"
	case "gemini", "gemini-cli":
		return "gemini"
	case "dsh", "deepseek-harness":
		return "dsh"
	case "kimi", "kimi-code":
		return "kimi"
	case "qwen", "qwen-code":
		return "qwen"
	case "hermes", "hermes-agent":
		return "hermes"
	case "grok", "grok-build":
		return "grok"
	case "omp", "oh-my-pi":
		return "omp"
	case "pi":
		return "pi"
	case "cursor", "cursor-agent":
		return "cursor"
	case "codebuddy", "codebuddy-code":
		return "codebuddy"
	case "copilot", "copilot-cli":
		return "copilot"
	case "goose":
		return "goose"
	case "cline":
		return "cline"
	case "droid":
		return "droid"
	case "crush":
		return "crush"
	case "qoder", "qodercli":
		return "qoder"
	case "kiro", "kiro-cli":
		return "kiro"
	default:
		return "custom"
	}
}

func clampTimeout(sec int) int {
	if sec <= 0 {
		return DefaultTimeoutSec
	}
	if sec < MinTimeoutSec {
		return MinTimeoutSec
	}
	if sec > MaxTimeoutSec {
		return MaxTimeoutSec
	}
	return sec
}

const discoverCacheTTL = 60 * time.Second

var discoverSnapCache struct {
	mu      sync.Mutex
	key     string
	at      time.Time
	items   []Status
}

// InvalidateDiscoverCache clears the in-memory Discover snapshot cache so the
// next Discover call immediately reflects updated binaries or config (#469).
func InvalidateDiscoverCache() {
	discoverSnapCache.mu.Lock()
	discoverSnapCache.key = ""
	discoverSnapCache.at = time.Time{}
	discoverSnapCache.items = nil
	discoverSnapCache.mu.Unlock()
}

func cloneHarnessStatuses(src []Status) []Status {
	if src == nil {
		return nil
	}
	out := make([]Status, len(src))
	copy(out, src)
	for i := range out {
		if len(out[i].Candidates) > 0 {
			out[i].Candidates = append([]string(nil), out[i].Candidates...)
		}
		if len(out[i].ExtraArgs) > 0 {
			out[i].ExtraArgs = append([]string(nil), out[i].ExtraArgs...)
		}
		if len(out[i].Models) > 0 {
			out[i].Models = append([]ModelOption(nil), out[i].Models...)
		}
	}
	return out
}

func discoverCacheKey(configs []Config) string {
	b, _ := json.Marshal(configs)
	iso := "0"
	if isIsolated() {
		iso = "1"
	}
	return iso + "|" + os.Getenv("PATH") + "|" + string(b)
}

// Discover combines built-in specs with user overrides and custom harnesses,
// probing local executables and config directories without invoking CLIs.
func Discover(configs []Config) []Status {
	snapKey := discoverCacheKey(configs)
	discoverSnapCache.mu.Lock()
	if discoverSnapCache.key == snapKey && !discoverSnapCache.at.IsZero() && time.Since(discoverSnapCache.at) < discoverCacheTTL && discoverSnapCache.items != nil {
		cached := cloneHarnessStatuses(discoverSnapCache.items)
		discoverSnapCache.mu.Unlock()
		return cached
	}
	discoverSnapCache.mu.Unlock()

	cfgByID := map[string]Config{}
	cfgOrder := []string{}
	for _, c := range configs {
		id := strings.ToLower(strings.TrimSpace(c.ID))
		if id == "" {
			continue
		}
		c.ID = id
		if _, exists := cfgByID[id]; !exists {
			cfgOrder = append(cfgOrder, id)
		}
		cfgByID[id] = c
	}

	seen := map[string]bool{}
	out := make([]Status, 0, len(BuiltinSpecs())+len(configs))

	for _, sp := range BuiltinSpecs() {
		seen[sp.ID] = true
		cfg := cfgByID[sp.ID]
		var extraDirs []string
		if sp.ExtraDirs != nil {
			extraDirs = sp.ExtraDirs()
		}
		// If the user provided an explicit command override, bypass binNot so
		// they can intentionally point to any custom wrapper.
		reject := sp.BinReject
		if strings.TrimSpace(cfg.Command) != "" {
			reject = nil
		}
		res := resolveBinaryRich(cfg.Command, sp.Binaries, extraDirs, reject)
		detected := res.Path != ""

		var configDir string
		var configDetected bool
		if !isIsolated() || len(sp.ConfigEnvVars) > 0 {
			configDir, configDetected = detectConfigDir(sp.ConfigDirs, sp.ConfigEnvVars)
		}

		var hint string
		if !detected && configDetected && !sp.ConfigShared {
			hint = fmt.Sprintf("检测到本地配置目录（%s），但未找到可执行 CLI，请安装对应命令行工具或在「配置」中指定路径", shortenHomePath(configDir))
		} else if detected && len(res.Candidates) > 1 {
			hint = fmt.Sprintf("本机发现 %d 个安装版本，当前优先使用 %s", len(res.Candidates), res.Source)
		}

		enabled := detected
		if cfg.Enabled != nil {
			enabled = *cfg.Enabled
		}
		name := strings.TrimSpace(cfg.Name)
		if name == "" {
			name = sp.Name
		}
		driver := sp.Driver
		if strings.TrimSpace(cfg.Driver) != "" {
			driver = NormalizeDriver(cfg.Driver)
		}
		source := res.Source
		if !detected && configDetected && !sp.ConfigShared {
			source = "仅检测到配置目录"
		}
		out = append(out, Status{
			ID:              sp.ID,
			Name:            name,
			Driver:          driver,
			Description:     sp.Description,
			Homepage:        sp.Homepage,
			Builtin:         true,
			Core:            sp.Core,
			Detected:        detected,
			Enabled:         enabled,
			Available:       enabled && detected,
			SupportsVision:  DriverSupportsVision(driver),
			ResolvedPath:    res.Path,
			DetectionSource: source,
			Candidates:      res.Candidates,
			ConfigDetected:  configDetected,
			ConfigDir:       configDir,
			DiagnosticHint:  hint,
			Command:         strings.TrimSpace(cfg.Command),
			Model:           strings.TrimSpace(cfg.Model),
			ExtraArgs:       cleanArgs(cfg.ExtraArgs),
			WorkDir:         strings.TrimSpace(cfg.WorkDir),
			TimeoutSec:      clampTimeout(cfg.TimeoutSec),
			DefaultRef:      "harness:" + sp.ID,
		})
	}

	for _, id := range cfgOrder {
		if seen[id] {
			continue
		}
		cfg := cfgByID[id]
		if !ValidID(id) {
			continue
		}
		cmdStr := strings.TrimSpace(cfg.Command)
		var res lookupResult
		if cmdStr != "" {
			res = resolveBinaryRich(cmdStr, nil, nil, nil)
		}
		detected := res.Path != ""
		enabled := true
		if cfg.Enabled != nil {
			enabled = *cfg.Enabled
		}
		name := strings.TrimSpace(cfg.Name)
		if name == "" {
			name = id
		}
		driver := NormalizeDriver(cfg.Driver)
		out = append(out, Status{
			ID:              id,
			Name:            name,
			Driver:          driver,
			Description:     "用户自定义本地 CLI Harness",
			Builtin:         false,
			Custom:          true,
			Detected:        detected,
			Enabled:         enabled,
			Available:       enabled && detected,
			SupportsVision:  DriverSupportsVision(driver),
			ResolvedPath:    res.Path,
			DetectionSource: res.Source,
			Candidates:      res.Candidates,
			Command:         cmdStr,
			Model:           strings.TrimSpace(cfg.Model),
			ExtraArgs:       cleanArgs(cfg.ExtraArgs),
			WorkDir:         strings.TrimSpace(cfg.WorkDir),
			TimeoutSec:      clampTimeout(cfg.TimeoutSec),
			DefaultRef:      "harness:" + id,
		})
	}

	// Populate fast cached/preset model options for each harness (#136).
	for i := range out {
		out[i].Models = CachedOrPresetModels(out[i])
	}

	// Keep detected/ready harnesses at the top while preserving catalog order within each tier.
	sort.SliceStable(out, func(i, j int) bool {
		return harnessSortRank(out[i]) < harnessSortRank(out[j])
	})

	discoverSnapCache.mu.Lock()
	discoverSnapCache.key = snapKey
	discoverSnapCache.at = time.Now()
	discoverSnapCache.items = cloneHarnessStatuses(out)
	discoverSnapCache.mu.Unlock()
	return out
}

func harnessSortRank(s Status) int {
	switch {
	case s.Available && s.Core:
		return 0
	case s.Available && !s.Custom:
		return 1
	case s.Available && s.Custom:
		return 2
	case s.Detected && s.Core:
		return 3
	case s.Detected:
		return 4
	case s.Custom:
		return 5
	case s.Core && s.ConfigDetected:
		return 6
	case s.Core:
		return 7
	case s.ConfigDetected && s.DiagnosticHint != "":
		return 8
	default:
		return 9
	}
}

func shortenHomePath(p string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" || p == "" {
		return p
	}
	if strings.EqualFold(p, home) {
		return "~"
	}
	prefix := home + string(filepath.Separator)
	if len(p) > len(prefix) && strings.EqualFold(p[:len(prefix)], prefix) {
		return "~" + string(filepath.Separator) + p[len(prefix):]
	}
	return p
}

// Find looks up one harness status by ID.
func Find(configs []Config, id string) (Status, bool) {
	want := strings.ToLower(strings.TrimSpace(id))
	if want == "" {
		return Status{}, false
	}
	for _, st := range Discover(configs) {
		if st.ID == want {
			return st, true
		}
	}
	return Status{}, false
}

// ParseRef parses "harness:<id>" or "harness:<id>:<submodel>".
func ParseRef(ref string) (id string, subModel string, ok bool) {
	ref = strings.TrimSpace(ref)
	if !strings.HasPrefix(strings.ToLower(ref), "harness:") {
		return "", "", false
	}
	rest := strings.TrimSpace(ref[len("harness:"):])
	if rest == "" {
		return "", "", false
	}
	idPart, modPart, hasColon := strings.Cut(rest, ":")
	id = strings.ToLower(strings.TrimSpace(idPart))
	if id == "" {
		return "", "", false
	}
	if hasColon {
		subModel = strings.TrimSpace(modPart)
	}
	return id, subModel, true
}

func cleanArgs(in []string) []string {
	var out []string
	for _, a := range in {
		if s := strings.TrimSpace(a); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// Chat executes one non-interactive text/planning turn via the resolved local harness.
func Chat(ctx context.Context, st Status, req ChatRequest) (ChatResult, error) {
	if !st.Available || st.ResolvedPath == "" {
		if !st.Detected {
			return ChatResult{}, fmt.Errorf("未在本机检测到 %s，请先安装或在「设置 → 本地 Harness」中指定可执行路径", st.Name)
		}
		return ChatResult{}, fmt.Errorf("%s 当前未启用，请在「设置 → 本地 Harness」中开启", st.Name)
	}
	prompt := ComposePrompt(req.Messages, req.JSONMode)
	if strings.TrimSpace(prompt) == "" {
		return ChatResult{}, errors.New("消息内容不能为空")
	}

	var validImages []string
	for _, raw := range req.Images {
		p := strings.TrimSpace(raw)
		if p == "" {
			continue
		}
		if abs, err := filepath.Abs(p); err == nil {
			p = abs
		}
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			validImages = append(validImages, p)
		}
	}

	model := strings.TrimSpace(req.Model)
	if model == "" {
		model = strings.TrimSpace(st.Model)
	}

	timeout := time.Duration(clampTimeout(st.TimeoutSec)) * time.Second
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	// Prepare an isolated scratch directory by default so plan/read-only runs
	// cannot pollute or touch user project files unless explicitly configured.
	workDir := strings.TrimSpace(req.WorkDir)
	if workDir == "" {
		workDir = strings.TrimSpace(st.WorkDir)
	}
	driver := NormalizeDriver(st.Driver)

	toolMode := NormalizeToolMode(req.ToolMode)

	// Paseo-style warm persistent subprocess pool for agy stream-json sessions (#136).
	if driver == "agy" && strings.TrimSpace(req.SessionKey) != "" && len(validImages) == 0 {
		return chatViaAgyWarmSession(runCtx, st, model, workDir, prompt, strings.TrimSpace(req.SessionKey), toolMode)
	}

	// For drivers that read images via path references in prompt, prepend clear file instructions.
	effectivePrompt := prompt
	if len(validImages) > 0 && driver != "codex" && driver != "opencode" {
		var sb strings.Builder
		sb.WriteString("请先读取并仔细观察以下本地参考图文件，再严格按要求作答：\n")
		for _, imgPath := range validImages {
			sb.WriteString("- ")
			sb.WriteString(imgPath)
			sb.WriteByte('\n')
		}
		sb.WriteByte('\n')
		sb.WriteString(prompt)
		effectivePrompt = sb.String()
	}

	var scratchDir string
	if workDir == "" {
		if d, err := os.MkdirTemp("", "handraw-harness-*"); err == nil {
			scratchDir = d
			workDir = d
			defer os.RemoveAll(scratchDir)
		}
	}

	var auxFile string
	switch driver {
	case "codex":
		if f, err := os.CreateTemp("", "handraw-codex-out-*.txt"); err == nil {
			auxFile = f.Name()
			_ = f.Close()
			defer os.Remove(auxFile)
		}
	case "grok", "goose":
		if f, err := os.CreateTemp("", "handraw-prompt-*.txt"); err == nil {
			_, _ = f.WriteString(effectivePrompt)
			auxFile = f.Name()
			_ = f.Close()
			defer os.Remove(auxFile)
		}
	}
	codexOutFile := ""
	if driver == "codex" {
		codexOutFile = auxFile
	}

	args, stdinPayload := BuildArgsWithOptions(driver, model, st.ExtraArgs, effectivePrompt, auxFile, validImages, BuildOptions{
		ToolMode: toolMode,
		WorkDir:  workDir,
	})

	start := time.Now()
	cmd := exec.CommandContext(runCtx, st.ResolvedPath, args...)
	configureCommand(cmd)
	if workDir != "" {
		if info, err := os.Stat(workDir); err == nil && info.IsDir() {
			cmd.Dir = workDir
		}
	}
	cmd.Env = append(os.Environ(),
		"NO_COLOR=1",
		"FORCE_COLOR=0",
		"CLICOLOR=0",
		"PYTHONIOENCODING=utf-8",
	)
	if stdinPayload != "" {
		cmd.Stdin = strings.NewReader(stdinPayload)
	}

	var stdout, stderr limitedBuffer
	stdout.limit = maxOutputBytes
	stderr.limit = maxOutputBytes
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	elapsed := time.Since(start).Milliseconds()

	if runCtx.Err() == context.DeadlineExceeded {
		return ChatResult{}, &CLIError{
			Status:  504,
			Code:    "harness_timeout",
			Message: fmt.Sprintf("%s 响应超时（已等待 %d 秒），可在「设置 → 本地 Harness」中调大超时或换其他引擎", st.Name, clampTimeout(st.TimeoutSec)),
		}
	}
	if runCtx.Err() == context.Canceled {
		return ChatResult{}, context.Canceled
	}

	outStr := stdout.String()
	errStr := filterBenignCLILines(stripANSI(stderr.String()))

	// Codex writes its clean final message to -o <tmpfile>.
	if st.Driver == "codex" && codexOutFile != "" {
		if b, rerr := os.ReadFile(codexOutFile); rerr == nil && len(bytes.TrimSpace(b)) > 0 {
			text := strings.TrimSpace(stripANSI(string(b)))
			if text != "" {
				return ChatResult{
					Text:      text,
					HarnessID: st.ID,
					Driver:    st.Driver,
					Model:     model,
					ElapsedMs: elapsed,
				}, nil
			}
		}
	}

	parsed, parseErr := ParseOutput(st.Driver, outStr)
	if err != nil {
		if parseErr != nil {
			return ChatResult{}, classifyCLIError(st.Name, parseErr.Error())
		}
		detail := firstNonEmpty(errStr, filterBenignCLILines(stripANSI(outStr)), err.Error())
		if classified := classifyCLIError(st.Name, detail); classified != nil {
			var ce *CLIError
			if errors.As(classified, &ce) {
				return ChatResult{}, ce
			}
		}
		return ChatResult{}, fmt.Errorf("%s 执行失败：%s", st.Name, truncateErr(detail))
	}
	if parseErr != nil {
		return ChatResult{}, classifyCLIError(st.Name, parseErr.Error())
	}
	parsed = strings.TrimSpace(parsed)
	if parsed == "" {
		if errStr != "" {
			return ChatResult{}, classifyCLIError(st.Name, errStr)
		}
		return ChatResult{}, fmt.Errorf("%s 返回内容为空", st.Name)
	}
	return ChatResult{
		Text:      parsed,
		HarnessID: st.ID,
		Driver:    st.Driver,
		Model:     model,
		ElapsedMs: elapsed,
	}, nil
}

// CLIError is a typed error from a local AI CLI harness carrying an HTTP status
// and machine-readable code so rate limits / auth failures don't report as 500 (#311).
type CLIError struct {
	Status  int
	Code    string
	Message string
}

func (e *CLIError) Error() string { return e.Message }

func classifyCLIError(harnessName, detail string) error {
	clean := strings.TrimSpace(detail)
	low := strings.ToLower(clean)
	switch {
	case strings.Contains(low, "429") ||
		strings.Contains(low, "rate limit") ||
		strings.Contains(low, "rate_limit") ||
		strings.Contains(low, "too many requests") ||
		strings.Contains(clean, "频率限制") ||
		strings.Contains(clean, "使用量已超出") ||
		strings.Contains(clean, "请求过于频繁"):
		return &CLIError{
			Status:  429,
			Code:    "rate_limited",
			Message: fmt.Sprintf("%s 触发频率限制：%s", harnessName, truncateErr(clean)),
		}
	case strings.Contains(low, "401") ||
		strings.Contains(low, "unauthorized") ||
		strings.Contains(low, "invalid token") ||
		strings.Contains(low, "not logged in") ||
		strings.Contains(clean, "未登录") ||
		strings.Contains(clean, "认证失败"):
		return &CLIError{
			Status:  401,
			Code:    "auth_failed",
			Message: fmt.Sprintf("%s 登录或鉴权失效：%s", harnessName, truncateErr(clean)),
		}
	default:
		return fmt.Errorf("%s 未返回正文：%s", harnessName, truncateErr(clean))
	}
}

// filterBenignCLILines strips non-fatal Windows/Node/CLI startup banners (such as
// CodeBuddy's Git Bash notice on Windows) so they never obscure real errors or
// pollute plain-text output (#311).
func filterBenignCLILines(raw string) string {
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	var kept []string
	for _, ln := range lines {
		tr := strings.TrimSpace(ln)
		if tr == "" {
			continue
		}
		low := strings.ToLower(tr)
		if strings.HasPrefix(low, "note: git bash not detected") ||
			strings.Contains(low, "git bash-only features") ||
			strings.Contains(low, "deprecationwarning") ||
			strings.Contains(low, "experimentalwarning") ||
			strings.HasPrefix(low, "(use `node --trace-warnings") {
			continue
		}
		kept = append(kept, tr)
	}
	return strings.TrimSpace(strings.Join(kept, "\n"))
}

// BuildArgs constructs CLI flags and optional stdin payload for each supported
// harness driver. Prompts are passed via stdin or temp prompt file by default
// to avoid Windows .cmd length/escaping issues.
func BuildArgs(driver, model string, extraArgs []string, prompt, auxFile string) (args []string, stdinPayload string) {
	return BuildArgsWithImages(driver, model, extraArgs, prompt, auxFile, nil)
}

// BuildArgsWithImages constructs CLI flags with optional local image attachments
// for multimodal-capable local AI harnesses (#149).
func BuildArgsWithImages(driver, model string, extraArgs []string, prompt, auxFile string, images []string) (args []string, stdinPayload string) {
	return BuildArgsWithOptions(driver, model, extraArgs, prompt, auxFile, images, BuildOptions{})
}

// BuildArgsWithOptions constructs CLI flags with optional image attachments and
// tool/sandbox permission modes (#435). Default empty ToolMode stays read-only/plan.
func BuildArgsWithOptions(driver, model string, extraArgs []string, prompt, auxFile string, images []string, opts BuildOptions) (args []string, stdinPayload string) {
	driver = NormalizeDriver(driver)
	toolMode := NormalizeToolMode(opts.ToolMode)
	allowWorkspace := toolMode == "workspace-write" || toolMode == "full-access"
	allowFull := toolMode == "full-access"
	workDir := strings.TrimSpace(opts.WorkDir)
	stdinPayload = prompt
	switch driver {
	case "agy":
		if allowWorkspace {
			args = []string{"--input-format=stream-json", "--output-format=stream-json"}
		} else {
			args = []string{"--input-format=stream-json", "--output-format=stream-json", "--mode=plan", "--disable-slash-commands"}
		}
		if model != "" {
			args = append(args, "--model", model)
		}
		b, _ := json.Marshal(map[string]any{
			"event": "user",
			"message": map[string]any{
				"content": prompt,
			},
		})
		stdinPayload = string(b) + "\n"
	case "claude":
		if allowFull {
			args = []string{"-p", "--output-format", "json", "--permission-mode", "bypassPermissions", "--no-session-persistence"}
		} else if allowWorkspace {
			args = []string{"-p", "--output-format", "json", "--permission-mode", "acceptEdits", "--no-session-persistence"}
		} else {
			args = []string{"-p", "--output-format", "json", "--permission-mode", "plan", "--no-session-persistence", "--disable-slash-commands"}
			if !containsFlag(extraArgs, "--tools") {
				if len(images) > 0 {
					args = append(args, "--tools", "Read")
				} else {
					args = append(args, "--tools", "")
				}
			}
			if !containsFlag(extraArgs, "--mcp-config") && !containsFlag(extraArgs, "--strict-mcp-config") {
				args = append(args, "--strict-mcp-config")
			}
		}
		seenDirs := map[string]bool{}
		if allowWorkspace && workDir != "" {
			seenDirs[workDir] = true
			args = append(args, "--add-dir", workDir)
		}
		for _, img := range images {
			dir := filepath.Dir(img)
			if dir != "" && !seenDirs[dir] {
				seenDirs[dir] = true
				args = append(args, "--add-dir", dir)
			}
		}
		if model != "" {
			args = append(args, "--model", model)
		}
	case "codex":
		sandboxMode := "read-only"
		if allowFull {
			sandboxMode = "danger-full-access"
		} else if allowWorkspace {
			sandboxMode = "workspace-write"
		}
		args = []string{"exec", "--skip-git-repo-check", "--sandbox", sandboxMode, "--ephemeral", "--color", "never"}
		if model != "" {
			args = append(args, "-m", model)
		}
		if auxFile != "" {
			args = append(args, "-o", auxFile)
		}
		for _, img := range images {
			args = append(args, "-i", img)
		}
		// Extra flags go before the trailing "-" stdin sentinel.
		if len(extraArgs) > 0 {
			args = append(args, extraArgs...)
		}
		args = append(args, "-")
		return args, prompt
	case "opencode":
		args = []string{"run", "--format", "json"}
		if model != "" {
			args = append(args, "-m", model)
		}
		for _, img := range images {
			args = append(args, "-f", img)
		}
	case "gemini":
		// Gemini CLI appends -p value after stdin when stdin is piped.
		if allowFull {
			args = []string{"-p", "", "--yolo", "--output-format", "json"}
		} else if allowWorkspace {
			args = []string{"-p", "", "--approval-mode", "auto_edit", "--output-format", "json"}
		} else {
			args = []string{"-p", "", "--approval-mode", "plan", "--output-format", "json"}
		}
		if model != "" {
			args = append(args, "-m", model)
		}
	case "qwen":
		// Qwen Code shares Gemini CLI's stdin + -p "" + -o json convention.
		args = []string{"-p", "", "-o", "json"}
		if model != "" {
			args = append(args, "-m", model)
		}
	case "kimi":
		if allowWorkspace {
			args = []string{"-p", prompt, "--output-format", "text"}
		} else {
			args = []string{"-p", prompt, "--output-format", "text", "--plan"}
		}
		if model != "" {
			args = append(args, "-m", model)
		}
		stdinPayload = ""
	case "hermes":
		args = []string{"chat", "-Q", "-q", prompt}
		if model != "" {
			args = append(args, "-m", model)
		}
		stdinPayload = ""
	case "grok":
		permMode := "plan"
		if allowFull {
			permMode = "bypassPermissions"
		} else if allowWorkspace {
			permMode = "acceptEdits"
		}
		args = []string{"--output-format", "json", "--permission-mode", permMode}
		if model != "" {
			args = append(args, "-m", model)
		}
		if auxFile != "" {
			args = append(args, "--prompt-file", auxFile)
		} else {
			args = append(args, "-p", prompt)
		}
		stdinPayload = ""
	case "omp", "pi":
		args = []string{"-p", "--mode", "text"}
		if model != "" {
			args = append(args, "--model", model)
		}
	case "cursor", "codebuddy", "qoder":
		args = []string{"-p", "--output-format", "json"}
		if model != "" {
			args = append(args, "--model", model)
		}
	case "copilot":
		args = []string{"-p", prompt, "--silent"}
		if model != "" {
			args = append(args, "--model", model)
		}
		stdinPayload = ""
	case "goose":
		args = []string{"run", "--no-session"}
		if auxFile != "" {
			args = append(args, "-i", auxFile)
			stdinPayload = ""
		} else {
			args = append(args, "-t", prompt)
			stdinPayload = ""
		}
	case "cline":
		args = []string{"-y"}
		if model != "" {
			args = append(args, "--model", model)
		}
	case "droid":
		args = []string{"exec", "--output-format", "json"}
		if model != "" {
			args = append(args, "-m", model)
		}
	case "crush":
		args = []string{"run"}
		if model != "" {
			args = append(args, "-m", model)
		}
	case "kiro":
		args = []string{"chat", "--no-interactive"}
		if model != "" {
			args = append(args, "--model", model)
		}
	case "dsh":
		// DeepSeek Harness non-interactive headless profile (#203, #435):
		// `dsh --profile headless --approval-policy never [--add-dir ...] -`
		// reads the prompt from stdin, writes the clean answer to stdout, and
		// sends reasoning/diagnostics to stderr. Note: headless profile uses
		// the model configured in ~/.dsh and does not accept --model.
		args = []string{"--profile", "headless", "--approval-policy", "never"}
		seenDir := map[string]bool{}
		if allowWorkspace && workDir != "" {
			seenDir[workDir] = true
			args = append(args, "--add-dir", workDir)
		}
		for _, img := range images {
			dir := filepath.Dir(img)
			if dir != "" && !seenDir[dir] {
				seenDir[dir] = true
				args = append(args, "--add-dir", dir)
			}
		}
		hasPromptPlaceholder := false
		for _, a := range extraArgs {
			if strings.Contains(a, "{{prompt}}") {
				args = append(args, strings.ReplaceAll(a, "{{prompt}}", prompt))
				stdinPayload = ""
				hasPromptPlaceholder = true
			} else {
				args = append(args, a)
			}
		}
		if !hasPromptPlaceholder {
			args = append(args, "-")
		}
		return args, stdinPayload
	default:
		// custom: pass user extraArgs; support optional {{prompt}} placeholder.
		for _, a := range extraArgs {
			if strings.Contains(a, "{{prompt}}") {
				args = append(args, strings.ReplaceAll(a, "{{prompt}}", prompt))
				stdinPayload = ""
			} else {
				args = append(args, a)
			}
		}
		if model != "" && !containsFlag(args, "--model") && !containsFlag(args, "-m") {
			args = append(args, "--model", model)
		}
		return args, stdinPayload
	}
	if len(extraArgs) > 0 {
		args = append(args, extraArgs...)
	}
	return args, stdinPayload
}

func containsFlag(args []string, flag string) bool {
	for _, a := range args {
		if a == flag || strings.HasPrefix(a, flag+"=") {
			return true
		}
	}
	return false
}

// ComposePrompt serializes chat messages into one clear UTF-8 prompt suitable
// for non-interactive CLI harnesses.
func ComposePrompt(msgs []Message, jsonMode bool) string {
	var sysParts []string
	var convo []Message
	for _, m := range msgs {
		role := strings.ToLower(strings.TrimSpace(m.Role))
		txt := extractMessageText(m)
		if txt == "" {
			continue
		}
		if role == "system" {
			sysParts = append(sysParts, txt)
		} else {
			convo = append(convo, Message{Role: role, Content: txt})
		}
	}
	if len(sysParts) == 0 && len(convo) == 0 {
		return ""
	}
	var sb strings.Builder
	if len(sysParts) > 0 {
		sb.WriteString("【系统指令】\n")
		sb.WriteString(strings.Join(sysParts, "\n\n"))
		sb.WriteString("\n\n")
	}
	if len(convo) == 1 && convo[0].Role == "user" {
		if len(sysParts) > 0 {
			sb.WriteString("【用户输入】\n")
		}
		sb.WriteString(asText(convo[0].Content))
	} else if len(convo) > 0 {
		sb.WriteString("【对话上下文】\n")
		for _, m := range convo {
			label := "用户"
			if m.Role == "assistant" {
				label = "助手"
			}
			sb.WriteString(label)
			sb.WriteString("：\n")
			sb.WriteString(asText(m.Content))
			sb.WriteString("\n\n")
		}
		sb.WriteString("请直接给出助手对最后一条用户消息的回复。")
	}
	if jsonMode {
		sb.WriteString("\n\n请严格仅输出合法的 JSON 对象，不要包含额外解释或多余前后缀。")
	}
	return strings.TrimSpace(sb.String())
}

func extractMessageText(m Message) string {
	switch v := m.Content.(type) {
	case string:
		return strings.TrimSpace(v)
	case []map[string]any:
		var parts []string
		for _, mp := range v {
			if t, ok := mp["text"].(string); ok && strings.TrimSpace(t) != "" {
				parts = append(parts, strings.TrimSpace(t))
			}
		}
		return strings.Join(parts, "\n")
	case []any:
		var parts []string
		for _, item := range v {
			if mp, ok := item.(map[string]any); ok {
				if t, ok := mp["text"].(string); ok && strings.TrimSpace(t) != "" {
					parts = append(parts, strings.TrimSpace(t))
				}
			}
		}
		return strings.Join(parts, "\n")
	default:
		if v == nil {
			return ""
		}
		return strings.TrimSpace(fmt.Sprint(v))
	}
}

func asText(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}

// ParseOutput extracts the final assistant text from JSON, NDJSON/JSONL, or
// plain stdout emitted by any supported harness driver.
func ParseOutput(driver, raw string) (string, error) {
	cleaned := strings.TrimSpace(stripANSI(raw))
	if cleaned == "" {
		return "", nil
	}

	// 1. Try single top-level JSON object (claude / agy / gemini / custom JSON).
	if strings.HasPrefix(cleaned, "{") {
		if text, isErr, errMsg, ok := parseSingleJSONObj([]byte(cleaned)); ok {
			if isErr {
				return "", errors.New(firstNonEmpty(errMsg, "CLI 返回错误"))
			}
			if text != "" {
				return text, nil
			}
		}
	}

	// 2. Try NDJSON / JSONL event streams (opencode --format json, codex --json, stream-json).
	lines := strings.Split(cleaned, "\n")
	var jsonLines []string
	var streamParts []string
	var lastResult string
	for _, ln := range lines {
		ln = strings.TrimSpace(ln)
		if !strings.HasPrefix(ln, "{") {
			continue
		}
		jsonLines = append(jsonLines, ln)
		var obj map[string]any
		if json.Unmarshal([]byte(ln), &obj) != nil {
			continue
		}
		if isErr, _ := obj["is_error"].(bool); isErr {
			msg := extractStringField(obj, "result", "error", "message")
			return "", errors.New(firstNonEmpty(msg, "CLI 返回错误"))
		}
		// Antigravity (agy) stream-json events use {"event":"result","result":{status,response,error}}
		// and {"event":"step_update","step_update":{step_type:"agent_response",text_delta:"..."}}.
		ev := strings.ToLower(extractStringField(obj, "event"))
		if ev == "result" {
			if resObj, ok := obj["result"].(map[string]any); ok {
				if strings.EqualFold(extractStringField(resObj, "status"), "error") {
					return "", errors.New(firstNonEmpty(extractStringField(resObj, "error", "message"), "CLI 返回错误"))
				}
				if r := extractStringField(resObj, "response", "result", "text", "content"); r != "" {
					lastResult = r
				}
			}
		} else if ev == "step_update" {
			if su, ok := obj["step_update"].(map[string]any); ok {
				if strings.EqualFold(extractStringField(su, "step_type"), "agent_response") {
					if d, okStr := su["text_delta"].(string); okStr && d != "" {
						streamParts = append(streamParts, d)
					}
				}
			}
		}
		typ := strings.ToLower(extractStringField(obj, "type"))
		switch typ {
		case "result":
			if r := extractStringField(obj, "result", "response", "text", "content"); r != "" {
				lastResult = r
			}
		case "text":
			if part, ok := obj["part"].(map[string]any); ok {
				if t := extractStringField(part, "text", "content"); t != "" {
					streamParts = append(streamParts, t)
				}
			} else if t := extractStringField(obj, "text", "content"); t != "" {
				streamParts = append(streamParts, t)
			}
		case "item.completed":
			if item, ok := obj["item"].(map[string]any); ok {
				if t := extractStringField(item, "text", "content", "message"); t != "" {
					lastResult = t
				}
			}
		case "message", "assistant":
			if t := extractMessageContent(obj); t != "" {
				lastResult = t
			}
		default:
			if r := extractStringField(obj, "result", "response"); r != "" {
				lastResult = r
			}
		}
	}
	if lastResult != "" {
		return lastResult, nil
	}
	if len(streamParts) > 0 {
		return strings.Join(streamParts, ""), nil
	}
	// If stdout contained non-JSON prefix logs followed by a final JSON object on its own line:
	for i := len(jsonLines) - 1; i >= 0; i-- {
		if text, isErr, errMsg, ok := parseSingleJSONObj([]byte(jsonLines[i])); ok {
			if isErr {
				return "", errors.New(firstNonEmpty(errMsg, "CLI 返回错误"))
			}
			if text != "" {
				return text, nil
			}
		}
	}

	// 3. Plain text fallback (e.g. --output-format text or custom CLIs).
	return filterBenignCLILines(cleaned), nil
}

func parseSingleJSONObj(b []byte) (text string, isErr bool, errMsg string, ok bool) {
	var obj map[string]any
	if err := json.Unmarshal(b, &obj); err != nil || obj == nil {
		return "", false, "", false
	}
	if v, exists := obj["is_error"].(bool); exists && v {
		return "", true, extractStringField(obj, "result", "error", "message"), true
	}
	if errObj, exists := obj["error"]; exists && errObj != nil {
		if s, okStr := errObj.(string); okStr && strings.TrimSpace(s) != "" {
			return "", true, strings.TrimSpace(s), true
		}
		if m, okMap := errObj.(map[string]any); okMap {
			if msg := extractStringField(m, "message", "error"); msg != "" {
				return "", true, msg, true
			}
		}
	}
	if t := extractStringField(obj, "result", "response", "text", "output", "content"); t != "" {
		return t, false, "", true
	}
	if t := extractMessageContent(obj); t != "" {
		return t, false, "", true
	}
	return "", false, "", false
}

func extractMessageContent(obj map[string]any) string {
	if msg, ok := obj["message"].(map[string]any); ok {
		if t := extractStringField(msg, "content", "text"); t != "" {
			return t
		}
		if arr, ok := msg["content"].([]any); ok {
			var parts []string
			for _, it := range arr {
				if mp, ok := it.(map[string]any); ok {
					if t := extractStringField(mp, "text", "content"); t != "" {
						parts = append(parts, t)
					}
				}
			}
			if len(parts) > 0 {
				return strings.Join(parts, "\n")
			}
		}
	}
	return ""
}

func extractStringField(obj map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := obj[k].(string); ok && strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}

var ansiRe = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)`)

func stripANSI(s string) string {
	return ansiRe.ReplaceAllString(s, "")
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func truncateErr(s string) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) > 360 {
		return string(r[:360]) + "…"
	}
	return s
}

type limitedBuffer struct {
	buf   bytes.Buffer
	limit int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.limit <= 0 {
		return b.buf.Write(p)
	}
	remain := b.limit - b.buf.Len()
	if remain > 0 {
		if len(p) > remain {
			_, _ = b.buf.Write(p[:remain])
		} else {
			_, _ = b.buf.Write(p)
		}
	}
	return len(p), nil
}

func (b *limitedBuffer) String() string {
	return b.buf.String()
}
