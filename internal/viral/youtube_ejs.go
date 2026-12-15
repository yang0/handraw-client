package viral

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/dop251/goja"
	"github.com/yang0/handraw-client/internal/appdir"
)

//go:embed ejs/lib.min.js
var ytEJSLibJS string

//go:embed ejs/core.min.js
var ytEJSCoreJS string

var (
	ytEJSPreprocMu    sync.RWMutex
	ytEJSPreprocCache = map[string]string{}
)

type ytEJSChallengeReq struct {
	Type       string   `json:"type"` // "n" or "sig"
	Challenges []string `json:"challenges"`
}

type ytEJSResponseItem struct {
	Type  string            `json:"type"`
	Data  map[string]string `json:"data"`
	Error string            `json:"error"`
}

type ytEJSSolveResult struct {
	Type               string              `json:"type"`
	PreprocessedPlayer string              `json:"preprocessed_player"`
	Responses          []ytEJSResponseItem `json:"responses"`
	Error              string              `json:"error"`
}

type ytEJSPlayerDiskCache struct {
	STS          int    `json:"sts"`
	Preprocessed string `json:"preprocessed"`
}

func ytEJSPlayerCachePath(playerKey string) string {
	key := strings.TrimSpace(playerKey)
	if key == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(key))
	name := "yt_player_" + hex.EncodeToString(sum[:8]) + ".json"
	return filepath.Join(appdir.Root(), "cache", name)
}

func loadYTDiskPlayerCache(playerKey string) (sts int, preproc string) {
	ytEJSPreprocMu.RLock()
	cachedPre := ytEJSPreprocCache[playerKey]
	ytEJSPreprocMu.RUnlock()

	p := ytEJSPlayerCachePath(playerKey)
	if p == "" {
		return 0, cachedPre
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return 0, cachedPre
	}
	var item ytEJSPlayerDiskCache
	if json.Unmarshal(raw, &item) != nil {
		return 0, cachedPre
	}
	if cachedPre == "" && strings.TrimSpace(item.Preprocessed) != "" {
		cachedPre = item.Preprocessed
		ytEJSPreprocMu.Lock()
		ytEJSPreprocCache[playerKey] = cachedPre
		ytEJSPreprocMu.Unlock()
	}
	return item.STS, cachedPre
}

func saveYTDiskPlayerCache(playerKey string, sts int, preproc string) {
	if strings.TrimSpace(preproc) == "" || sts <= 0 {
		return
	}
	ytEJSPreprocMu.Lock()
	ytEJSPreprocCache[playerKey] = preproc
	ytEJSPreprocMu.Unlock()

	p := ytEJSPlayerCachePath(playerKey)
	if p == "" {
		return
	}
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	if b, err := json.Marshal(ytEJSPlayerDiskCache{STS: sts, Preprocessed: preproc}); err == nil {
		_ = os.WriteFile(p, b, 0o644)
	}
}

// solveYouTubeJSChallenges runs the embedded yt-dlp/ejs solver inside pure-Go goja
// (zero external node/deno/python/chrome dependencies) to resolve YouTube n-parameter
// and signatureCipher challenges for playerJS (#574).
func solveYouTubeJSChallenges(ctx context.Context, playerKey string, sts int, playerJS string, reqs []ytEJSChallengeReq) (map[string]map[string]string, error) {
	if len(reqs) == 0 {
		return map[string]map[string]string{}, nil
	}
	_, cachedPre := loadYTDiskPlayerCache(playerKey)
	if cachedPre == "" && strings.TrimSpace(playerJS) == "" {
		return nil, fmt.Errorf("missing playerJS for %s", playerKey)
	}

	var payload map[string]any
	if cachedPre != "" {
		payload = map[string]any{
			"type":                "preprocessed",
			"preprocessed_player": cachedPre,
			"requests":            reqs,
		}
	} else {
		payload = map[string]any{
			"type":                "player",
			"player":              playerJS,
			"requests":            reqs,
			"output_preprocessed": true,
		}
	}
	payloadJSON, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}

	vm := goja.New()
	doneWatch := make(chan struct{})
	defer close(doneWatch)
	if ctx != nil {
		go func() {
			select {
			case <-ctx.Done():
				vm.Interrupt("context canceled")
			case <-doneWatch:
			}
		}()
	}

	bootstrap := `
var globalThis = this;
if (typeof console === "undefined") {
  var console = { log: function(){}, warn: function(){}, error: function(){}, debug: function(){} };
}
if (typeof structuredClone !== "function") {
  var structuredClone = function(x) { return x === undefined ? undefined : JSON.parse(JSON.stringify(x)); };
  globalThis.structuredClone = structuredClone;
}
` + ytEJSLibJS + `
function require(name) {
  var root = (typeof lib !== "undefined" && lib && lib.lib) ? lib.lib : lib;
  var res = root ? root[name] : undefined;
  if (!res) { throw new Error("Missing EJS library: " + name); }
  return res;
}
` + ytEJSCoreJS

	if _, err := vm.RunString(bootstrap); err != nil {
		return nil, fmt.Errorf("init goja ejs bootstrap: %w", err)
	}
	if err := vm.Set("__ytEJSInputRaw", string(payloadJSON)); err != nil {
		return nil, err
	}
	val, err := vm.RunString(`JSON.stringify(jsc.default(JSON.parse(__ytEJSInputRaw)))`)
	if err != nil {
		return nil, fmt.Errorf("run goja jsc: %w", err)
	}

	var parsed ytEJSSolveResult
	if err := json.Unmarshal([]byte(val.String()), &parsed); err != nil {
		return nil, fmt.Errorf("decode jsc result: %w", err)
	}
	if strings.EqualFold(parsed.Type, "error") {
		return nil, fmt.Errorf("ejs solver error: %s", parsed.Error)
	}
	if playerKey != "" && strings.TrimSpace(parsed.PreprocessedPlayer) != "" {
		saveYTDiskPlayerCache(playerKey, sts, parsed.PreprocessedPlayer)
	}

	out := make(map[string]map[string]string)
	for i, req := range reqs {
		if i >= len(parsed.Responses) {
			break
		}
		resp := parsed.Responses[i]
		if strings.EqualFold(resp.Type, "error") {
			return nil, fmt.Errorf("ejs %s challenge error: %s", req.Type, resp.Error)
		}
		out[req.Type] = resp.Data
	}
	return out, nil
}
