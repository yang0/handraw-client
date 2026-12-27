package server

import (
	"net/http"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/yang0/handraw-client/extensions"
	"github.com/yang0/handraw-client/internal/appdir"
)

type extensionVersionInfo struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	Dir              string `json:"dir,omitempty"`
	BundledVersion   string `json:"bundledVersion"`
	InstalledVersion string `json:"installedVersion,omitempty"`
	Connected        bool   `json:"connected"`
	Mismatch         bool   `json:"mismatch"`
	Outdated         bool   `json:"outdated"`
}

// CompareSemver compares dot-separated numeric versions (e.g. "1.3.22" vs "1.3.23"),
// tolerating leading "v"/"V". Returns -1 if a < b, 0 if equal, 1 if a > b.
func CompareSemver(a, b string) int {
	parse := func(raw string) []int {
		s := strings.TrimSpace(strings.TrimLeft(raw, "vV"))
		if idx := strings.IndexAny(s, "-+"); idx >= 0 {
			s = s[:idx]
		}
		if s == "" {
			return nil
		}
		parts := strings.Split(s, ".")
		out := make([]int, 0, len(parts))
		for _, p := range parts {
			n, err := strconv.Atoi(strings.TrimSpace(p))
			if err != nil || n < 0 {
				n = 0
			}
			out = append(out, n)
		}
		return out
	}
	pa, pb := parse(a), parse(b)
	maxLen := len(pa)
	if len(pb) > maxLen {
		maxLen = len(pb)
	}
	for i := 0; i < maxLen; i++ {
		va, vb := 0, 0
		if i < len(pa) {
			va = pa[i]
		}
		if i < len(pb) {
			vb = pb[i]
		}
		if va < vb {
			return -1
		}
		if va > vb {
			return 1
		}
	}
	return 0
}

func (b *PublishBroker) snapshotVersion() (connected bool, extVersion string) {
	if b == nil {
		return false, ""
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.conn != nil, strings.TrimSpace(b.extVersion)
}

func buildExtensionVersionInfo(id, name, dir, bundled, installed string, connected bool) extensionVersionInfo {
	b := strings.TrimSpace(strings.TrimLeft(bundled, "vV"))
	inst := strings.TrimSpace(strings.TrimLeft(installed, "vV"))
	mismatch := false
	outdated := false
	if b != "" && inst != "" {
		cmp := CompareSemver(inst, b)
		mismatch = cmp != 0
		outdated = cmp < 0
	}
	return extensionVersionInfo{
		ID:               id,
		Name:             name,
		Dir:              dir,
		BundledVersion:   b,
		InstalledVersion: inst,
		Connected:        connected,
		Mismatch:         mismatch,
		Outdated:         outdated,
	}
}

func (s *Server) extensionsVersions(_ http.ResponseWriter, _ *http.Request) (any, error) {
	clipDir := filepath.Join(appdir.Root(), "extensions", "handraw-clipper")
	pubDir := filepath.Join(appdir.Root(), "extensions", "handraw-publisher")

	clipInstalled := ""
	clipConnected := false
	if r := s.viralRadar(); r != nil {
		st := r.Stats()
		clipInstalled = strings.TrimSpace(st.WorkerVersion)
		clipConnected = st.WorkerOnline || clipInstalled != ""
	}
	pubConnected, pubInstalled := s.Publisher.snapshotVersion()

	items := []extensionVersionInfo{
		buildExtensionVersionInfo("clipper", "灵感捕手", clipDir, extensions.ClipperVersion(), clipInstalled, clipConnected),
		buildExtensionVersionInfo("publisher", "多平台发布助手", pubDir, extensions.PublisherVersion(), pubInstalled, pubConnected),
	}
	hasOutdated := false
	hasMismatch := false
	for _, it := range items {
		if it.Outdated {
			hasOutdated = true
		}
		if it.Mismatch {
			hasMismatch = true
		}
	}
	return map[string]any{
		"ok":          true,
		"hasOutdated": hasOutdated,
		"hasMismatch": hasMismatch,
		"extensions":  items,
	}, nil
}
