package server

import (
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/yang0/handraw-client/internal/mcpclient"
	"github.com/yang0/handraw-client/internal/settings"
)

type discoveredMCPServer struct {
	mcpclient.ServerConfig
	Source            string `json:"source"` // "cursor" | "codex" | "claude" | "local-bin"
	SourcePath        string `json:"sourcePath,omitempty"`
	AlreadyConfigured bool   `json:"alreadyConfigured"`
}

func parseJSONMCPFile(path, source string) []discoveredMCPServer {
	b, err := os.ReadFile(path)
	if err != nil || len(b) == 0 {
		return nil
	}
	var root struct {
		MCPServers map[string]json.RawMessage `json:"mcpServers"`
	}
	if json.Unmarshal(b, &root) != nil || len(root.MCPServers) == 0 {
		return nil
	}
	keys := make([]string, 0, len(root.MCPServers))
	for k := range root.MCPServers {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var out []discoveredMCPServer
	for _, id := range keys {
		var spec struct {
			Name      string            `json:"name"`
			Transport string            `json:"transport"`
			Type      string            `json:"type"`
			Command   string            `json:"command"`
			Args      []string          `json:"args"`
			Env       map[string]string `json:"env"`
			URL       string            `json:"url"`
			Headers   map[string]string `json:"headers"`
		}
		if json.Unmarshal(root.MCPServers[id], &spec) != nil {
			continue
		}
		norm, err := normalizeMCPConfig(mcpclient.ServerConfig{
			ID:        id,
			Name:      firstStr(spec.Name, id),
			Transport: firstStr(spec.Transport, spec.Type),
			Command:   spec.Command,
			Args:      spec.Args,
			Env:       spec.Env,
			URL:       spec.URL,
			Headers:   spec.Headers,
			Enabled:   true,
		})
		if err != nil {
			continue
		}
		out = append(out, discoveredMCPServer{
			ServerConfig: norm,
			Source:       source,
			SourcePath:   path,
		})
	}
	return out
}

var (
	reCodexMCPSection = regexp.MustCompile(`^\s*\[mcp_servers\.([^\]]+)\]\s*$`)
	reTomlKV          = regexp.MustCompile(`^\s*([a-zA-Z0-9_-]+)\s*=\s*(.+?)\s*$`)
)

func unquoteTomlScalar(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) >= 2 && ((s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'')) {
		if s[0] == '"' {
			var u string
			if json.Unmarshal([]byte(s), &u) == nil {
				return u
			}
		}
		return s[1 : len(s)-1]
	}
	return s
}

func parseCodexConfigTOML(path string) []discoveredMCPServer {
	b, err := os.ReadFile(path)
	if err != nil || len(b) == 0 {
		return nil
	}
	lines := strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n")
	entries := map[string]*mcpclient.ServerConfig{}
	var order []string
	var cur *mcpclient.ServerConfig
	inEnvSub := false
	for _, rawLn := range lines {
		ln := strings.TrimSpace(rawLn)
		if ln == "" || strings.HasPrefix(ln, "#") {
			continue
		}
		if strings.HasPrefix(ln, "[") && strings.HasSuffix(ln, "]") {
			inEnvSub = false
			cur = nil
			m := reCodexMCPSection.FindStringSubmatch(ln)
			if m == nil {
				continue
			}
			secName := strings.TrimSpace(m[1])
			if strings.HasSuffix(secName, ".env") {
				base := strings.Trim(strings.TrimSuffix(secName, ".env"), `"'`)
				if existing, ok := entries[base]; ok {
					cur = existing
					inEnvSub = true
				}
				continue
			}
			if strings.Contains(secName, ".") {
				continue
			}
			id := strings.Trim(secName, `"'`)
			if !mcpclient.ValidID(id) {
				continue
			}
			cfg := &mcpclient.ServerConfig{ID: id, Name: id, Enabled: true}
			entries[id] = cfg
			order = append(order, id)
			cur = cfg
			continue
		}
		if cur == nil {
			continue
		}
		kv := reTomlKV.FindStringSubmatch(ln)
		if kv == nil {
			continue
		}
		k := strings.TrimSpace(kv[1])
		v := strings.TrimSpace(kv[2])
		if inEnvSub {
			if cur.Env == nil {
				cur.Env = map[string]string{}
			}
			cur.Env[k] = unquoteTomlScalar(v)
			continue
		}
		switch strings.ToLower(k) {
		case "command":
			cur.Command = unquoteTomlScalar(v)
		case "url":
			cur.URL = unquoteTomlScalar(v)
		case "args":
			var arr []string
			if json.Unmarshal([]byte(v), &arr) == nil {
				cur.Args = arr
			} else {
				inner := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(v, "["), "]"))
				if inner != "" {
					for _, part := range strings.Split(inner, ",") {
						if u := unquoteTomlScalar(part); u != "" {
							cur.Args = append(cur.Args, u)
						}
					}
				}
			}
		}
	}
	var out []discoveredMCPServer
	for _, id := range order {
		norm, err := normalizeMCPConfig(*entries[id])
		if err != nil {
			continue
		}
		out = append(out, discoveredMCPServer{
			ServerConfig: norm,
			Source:       "codex",
			SourcePath:   path,
		})
	}
	return out
}

func discoverLocalMCPServersFromHome(homeDir, codexHome, wd string) []discoveredMCPServer {
	var all []discoveredMCPServer
	if homeDir != "" {
		all = append(all, parseJSONMCPFile(filepath.Join(homeDir, ".cursor", "mcp.json"), "cursor")...)
		all = append(all, parseJSONMCPFile(filepath.Join(homeDir, ".claude.json"), "claude")...)
	}
	cHome := strings.TrimSpace(codexHome)
	if cHome == "" && homeDir != "" {
		cHome = filepath.Join(homeDir, ".codex")
	}
	if cHome != "" {
		all = append(all, parseCodexConfigTOML(filepath.Join(cHome, "config.toml"))...)
	}
	// Auto-detect local handraw-mark binary if available.
	var markBin string
	if p, err := exec.LookPath("handraw-mark"); err == nil && p != "" {
		markBin = p
	} else if wd != "" {
		for _, cand := range []string{
			filepath.Join(filepath.Dir(wd), "handraw-mark", "handraw-mark.exe"),
			filepath.Join(filepath.Dir(wd), "handraw-mark", "handraw-mark"),
		} {
			if info, err := os.Stat(cand); err == nil && !info.IsDir() {
				markBin = cand
				break
			}
		}
	}
	if markBin != "" {
		all = append(all, discoveredMCPServer{
			ServerConfig: mcpclient.ServerConfig{
				ID:        "handraw-mark",
				Name:      "手绘图注 (handraw-mark)",
				Transport: "stdio",
				Command:   markBin,
				Args:      []string{"mcp"},
				Enabled:   true,
			},
			Source:     "local-bin",
			SourcePath: markBin,
		})
	}

	// Deduplicate by lowercase ID (prefer local-bin / cursor / codex / claude).
	existing := map[string]bool{}
	for _, cfg := range settings.Get().MCPServers {
		existing[strings.ToLower(strings.TrimSpace(cfg.ID))] = true
	}
	seen := map[string]bool{}
	dedup := make([]discoveredMCPServer, 0, len(all))
	for _, item := range all {
		k := strings.ToLower(strings.TrimSpace(item.ID))
		if k == "" || seen[k] {
			continue
		}
		seen[k] = true
		item.AlreadyConfigured = existing[k]
		dedup = append(dedup, item)
	}
	return dedup
}

func (s *Server) mcpDiscover(w http.ResponseWriter, r *http.Request) (any, error) {
	home, _ := os.UserHomeDir()
	wd, _ := os.Getwd()
	items := discoverLocalMCPServersFromHome(home, os.Getenv("CODEX_HOME"), wd)
	return map[string]any{
		"items": items,
	}, nil
}
