// Package mcpclient provides a lightweight, zero-dependency JSON-RPC 2.0 MCP
// client supporting both local stdio subprocess servers and Streamable HTTP
// MCP endpoints (#436).
package mcpclient

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	protocolVersion  = "2024-11-05"
	clientName       = "handraw-client"
	clientVersion    = "1.0.0"
	defaultProbeSec  = 15
	defaultCallSec   = 60
	cacheTTL         = 2 * time.Minute
	maxToolResultRun = 16000
)

var validServerIDRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)

// ServerConfig is a persisted MCP server definition.
type ServerConfig struct {
	ID        string            `json:"id"`
	Name      string            `json:"name,omitempty"`
	Transport string            `json:"transport,omitempty"` // "stdio" (default) | "http"
	Command   string            `json:"command,omitempty"`
	Args      []string          `json:"args,omitempty"`
	Env       map[string]string `json:"env,omitempty"`
	URL       string            `json:"url,omitempty"`
	Headers   map[string]string `json:"headers,omitempty"`
	Enabled   bool              `json:"enabled"`
}

// Tool describes one tool exposed by an MCP server.
type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"inputSchema,omitempty"`
}

// ProbeResult is returned by Probe / CachedProbe.
type ProbeResult struct {
	OK              bool   `json:"ok"`
	ServerName      string `json:"serverName,omitempty"`
	ServerTitle     string `json:"serverTitle,omitempty"`
	ServerVersion   string `json:"serverVersion,omitempty"`
	ProtocolVersion string `json:"protocolVersion,omitempty"`
	Tools           []Tool `json:"tools"`
	ElapsedMs       int64  `json:"elapsedMs"`
	Error           string `json:"error,omitempty"`
}

// CallResult is returned by CallTool.
type CallResult struct {
	Text      string `json:"text"`
	IsError   bool   `json:"isError,omitempty"`
	ElapsedMs int64  `json:"elapsedMs"`
}

// ValidID checks whether an MCP server ID is safe and clean.
func ValidID(id string) bool {
	return validServerIDRe.MatchString(strings.TrimSpace(id))
}

// NormalizeTransport infers "http" or "stdio".
func NormalizeTransport(cfg ServerConfig) string {
	t := strings.ToLower(strings.TrimSpace(cfg.Transport))
	if t == "http" || t == "sse" || t == "streamable-http" {
		return "http"
	}
	if t == "stdio" {
		return "stdio"
	}
	if strings.TrimSpace(cfg.URL) != "" && strings.TrimSpace(cfg.Command) == "" {
		return "http"
	}
	return "stdio"
}

type cacheEntry struct {
	sig       string
	res       ProbeResult
	fetchedAt time.Time
}

var (
	cacheMu   sync.Mutex
	probeMem  = map[string]cacheEntry{}
)

func configSignature(cfg ServerConfig) string {
	b, _ := json.Marshal(cfg)
	return string(b)
}

// InvalidateCache clears cached probe metadata for one server (or all if id == "").
func InvalidateCache(id string) {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	if strings.TrimSpace(id) == "" {
		probeMem = map[string]cacheEntry{}
		return
	}
	delete(probeMem, strings.TrimSpace(id))
}

// GetCachedProbe returns the most recent probe snapshot if available (even if expired).
func GetCachedProbe(cfg ServerConfig) (ProbeResult, bool) {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	e, ok := probeMem[strings.TrimSpace(cfg.ID)]
	if !ok || e.sig != configSignature(cfg) {
		return ProbeResult{}, false
	}
	return e.res, true
}

// CachedProbe returns cached tools within cacheTTL, otherwise runs a live Probe.
func CachedProbe(ctx context.Context, cfg ServerConfig) ProbeResult {
	sig := configSignature(cfg)
	cacheMu.Lock()
	if e, ok := probeMem[strings.TrimSpace(cfg.ID)]; ok && e.sig == sig && time.Since(e.fetchedAt) < cacheTTL {
		cacheMu.Unlock()
		return e.res
	}
	cacheMu.Unlock()
	return Probe(ctx, cfg)
}

// Probe performs initialize + tools/list against the MCP server and caches the result.
func Probe(ctx context.Context, cfg ServerConfig) ProbeResult {
	start := time.Now()
	pCtx, cancel := context.WithTimeout(ctx, defaultProbeSec*time.Second)
	defer cancel()

	var (
		res ProbeResult
		err error
	)
	if NormalizeTransport(cfg) == "http" {
		res, err = probeHTTP(pCtx, cfg)
	} else {
		res, err = probeStdio(pCtx, cfg)
	}
	res.ElapsedMs = time.Since(start).Milliseconds()
	if err != nil {
		res.OK = false
		res.Error = err.Error()
	} else {
		res.OK = true
	}
	if res.Tools == nil {
		res.Tools = []Tool{}
	}

	if strings.TrimSpace(cfg.ID) != "" {
		cacheMu.Lock()
		probeMem[strings.TrimSpace(cfg.ID)] = cacheEntry{
			sig:       configSignature(cfg),
			res:       res,
			fetchedAt: time.Now(),
		}
		cacheMu.Unlock()
	}
	return res
}

// CallTool invokes one MCP tool and returns its flattened text output.
func CallTool(ctx context.Context, cfg ServerConfig, toolName string, arguments map[string]any) (CallResult, error) {
	start := time.Now()
	name := strings.TrimSpace(toolName)
	if name == "" {
		return CallResult{}, errors.New("MCP 工具名不能为空")
	}
	if arguments == nil {
		arguments = map[string]any{}
	}
	cCtx, cancel := context.WithTimeout(ctx, defaultCallSec*time.Second)
	defer cancel()

	var (
		rawResult json.RawMessage
		err       error
	)
	if NormalizeTransport(cfg) == "http" {
		rawResult, err = callToolHTTP(cCtx, cfg, name, arguments)
	} else {
		rawResult, err = callToolStdio(cCtx, cfg, name, arguments)
	}
	elapsed := time.Since(start).Milliseconds()
	if err != nil {
		return CallResult{ElapsedMs: elapsed}, err
	}
	text, isErr := flattenToolCallResult(rawResult)
	return CallResult{
		Text:      text,
		IsError:   isErr,
		ElapsedMs: elapsed,
	}, nil
}

type rpcRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      any    `json:"id,omitempty"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func initParams() map[string]any {
	return map[string]any{
		"protocolVersion": protocolVersion,
		"capabilities":    map[string]any{},
		"clientInfo": map[string]any{
			"name":    clientName,
			"version": clientVersion,
		},
	}
}

func parseInitResult(raw json.RawMessage, res *ProbeResult) {
	var initOut struct {
		ProtocolVersion string `json:"protocolVersion"`
		ServerInfo      struct {
			Name    string `json:"name"`
			Title   string `json:"title"`
			Version string `json:"version"`
		} `json:"serverInfo"`
	}
	if json.Unmarshal(raw, &initOut) == nil {
		res.ProtocolVersion = initOut.ProtocolVersion
		res.ServerName = initOut.ServerInfo.Name
		res.ServerTitle = initOut.ServerInfo.Title
		res.ServerVersion = initOut.ServerInfo.Version
	}
}

func parseToolsListResult(raw json.RawMessage) ([]Tool, error) {
	var out struct {
		Tools []Tool `json:"tools"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("解析 MCP tools/list 失败：%w", err)
	}
	return out.Tools, nil
}

func flattenToolCallResult(raw json.RawMessage) (string, bool) {
	var out struct {
		Content []struct {
			Type     string `json:"type"`
			Text     string `json:"text"`
			MimeType string `json:"mimeType"`
			URI      string `json:"uri"`
		} `json:"content"`
		IsError bool `json:"isError"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		s := strings.TrimSpace(string(raw))
		if len([]rune(s)) > maxToolResultRun {
			s = string([]rune(s)[:maxToolResultRun]) + "\n…（输出已截断）"
		}
		return s, false
	}
	var parts []string
	for _, c := range out.Content {
		switch c.Type {
		case "text":
			if strings.TrimSpace(c.Text) != "" {
				parts = append(parts, c.Text)
			}
		case "image":
			parts = append(parts, fmt.Sprintf("[image: %s]", firstNonEmpty(c.MimeType, "image/*")))
		case "resource":
			parts = append(parts, fmt.Sprintf("[resource: %s]", c.URI))
		default:
			if strings.TrimSpace(c.Text) != "" {
				parts = append(parts, c.Text)
			}
		}
	}
	joined := strings.TrimSpace(strings.Join(parts, "\n"))
	if joined == "" {
		joined = strings.TrimSpace(string(raw))
	}
	if len([]rune(joined)) > maxToolResultRun {
		joined = string([]rune(joined)[:maxToolResultRun]) + "\n…（输出已截断）"
	}
	return joined, out.IsError
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// --- stdio transport ---

type stdioSession struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout *bufio.Reader
	stderr bytes.Buffer
}

func startStdioSession(ctx context.Context, cfg ServerConfig) (*stdioSession, error) {
	bin := strings.TrimSpace(cfg.Command)
	if bin == "" {
		return nil, errors.New("stdio MCP 缺少 command")
	}
	cmd := exec.CommandContext(ctx, bin, cfg.Args...)
	configureCommand(cmd)
	cmd.WaitDelay = 3 * time.Second
	env := os.Environ()
	for k, v := range cfg.Env {
		if strings.TrimSpace(k) != "" {
			env = append(env, strings.TrimSpace(k)+"="+v)
		}
	}
	cmd.Env = env
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, err
	}
	sess := &stdioSession{
		cmd:    cmd,
		stdin:  stdin,
		stdout: bufio.NewReaderSize(stdoutPipe, 256<<10),
	}
	cmd.Stderr = &sess.stderr
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		return nil, fmt.Errorf("启动 MCP 进程失败：%w", err)
	}
	return sess, nil
}

func (s *stdioSession) close() {
	if s.stdin != nil {
		_ = s.stdin.Close()
	}
	if s.cmd != nil && s.cmd.Process != nil {
		done := make(chan struct{})
		go func() {
			_ = s.cmd.Wait()
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(600 * time.Millisecond):
			_ = s.cmd.Process.Kill()
			<-done
		}
	}
}

func (s *stdioSession) send(msg rpcRequest) error {
	b, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	_, err = s.stdin.Write(b)
	return err
}

func (s *stdioSession) call(ctx context.Context, id int, method string, params any) (json.RawMessage, error) {
	if err := s.send(rpcRequest{JSONRPC: "2.0", ID: id, Method: method, Params: params}); err != nil {
		return nil, err
	}
	wantID := fmt.Sprintf("%d", id)
	type readRes struct {
		raw json.RawMessage
		err error
	}
	ch := make(chan readRes, 1)
	go func() {
		for {
			line, err := s.stdout.ReadBytes('\n')
			if len(line) > 0 {
				trimmed := bytes.TrimSpace(line)
				if len(trimmed) > 0 && trimmed[0] == '{' {
					var resp rpcResponse
					if json.Unmarshal(trimmed, &resp) == nil && len(resp.ID) > 0 {
						gotID := strings.Trim(strings.TrimSpace(string(resp.ID)), `"`)
						if gotID == wantID {
							if resp.Error != nil {
								ch <- readRes{err: fmt.Errorf("MCP 错误 (%d): %s", resp.Error.Code, resp.Error.Message)}
								return
							}
							ch <- readRes{raw: resp.Result}
							return
						}
					}
				}
			}
			if err != nil {
				errMsg := strings.TrimSpace(s.stderr.String())
				if len([]rune(errMsg)) > 300 {
					errMsg = string([]rune(errMsg)[:300]) + "…"
				}
				if errMsg != "" {
					ch <- readRes{err: fmt.Errorf("读取 MCP 响应失败：%w（stderr: %s）", err, errMsg)}
				} else {
					ch <- readRes{err: fmt.Errorf("读取 MCP 响应失败：%w", err)}
				}
				return
			}
		}
	}()
	select {
	case <-ctx.Done():
		return nil, fmt.Errorf("MCP 调用超时（%s）", method)
	case r := <-ch:
		return r.raw, r.err
	}
}

func probeStdio(ctx context.Context, cfg ServerConfig) (ProbeResult, error) {
	sess, err := startStdioSession(ctx, cfg)
	if err != nil {
		return ProbeResult{}, err
	}
	defer sess.close()

	var res ProbeResult
	initRaw, err := sess.call(ctx, 1, "initialize", initParams())
	if err != nil {
		return res, err
	}
	parseInitResult(initRaw, &res)
	_ = sess.send(rpcRequest{JSONRPC: "2.0", Method: "notifications/initialized"})

	toolsRaw, err := sess.call(ctx, 2, "tools/list", map[string]any{})
	if err != nil {
		return res, err
	}
	tools, err := parseToolsListResult(toolsRaw)
	if err != nil {
		return res, err
	}
	res.Tools = tools
	return res, nil
}

func callToolStdio(ctx context.Context, cfg ServerConfig, toolName string, arguments map[string]any) (json.RawMessage, error) {
	sess, err := startStdioSession(ctx, cfg)
	if err != nil {
		return nil, err
	}
	defer sess.close()

	if _, err := sess.call(ctx, 1, "initialize", initParams()); err != nil {
		return nil, err
	}
	_ = sess.send(rpcRequest{JSONRPC: "2.0", Method: "notifications/initialized"})
	return sess.call(ctx, 2, "tools/call", map[string]any{
		"name":      toolName,
		"arguments": arguments,
	})
}

// --- Streamable HTTP transport ---

func postHTTPRPC(ctx context.Context, hc *http.Client, cfg ServerConfig, sessionID string, req rpcRequest) (json.RawMessage, string, error) {
	endpoint := strings.TrimSpace(cfg.URL)
	if endpoint == "" {
		return nil, sessionID, errors.New("HTTP MCP 缺少 url")
	}
	body, err := json.Marshal(req)
	if err != nil {
		return nil, sessionID, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, sessionID, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json, text/event-stream")
	if sessionID != "" {
		httpReq.Header.Set("Mcp-Session-Id", sessionID)
	}
	for k, v := range cfg.Headers {
		if strings.TrimSpace(k) != "" {
			httpReq.Header.Set(strings.TrimSpace(k), v)
		}
	}
	resp, err := hc.Do(httpReq)
	if err != nil {
		return nil, sessionID, err
	}
	defer resp.Body.Close()
	if sid := strings.TrimSpace(resp.Header.Get("Mcp-Session-Id")); sid != "" {
		sessionID = sid
	}
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(data))
		if len([]rune(msg)) > 200 {
			msg = string([]rune(msg)[:200]) + "…"
		}
		return nil, sessionID, fmt.Errorf("HTTP %d: %s", resp.StatusCode, msg)
	}
	if req.ID == nil {
		return nil, sessionID, nil
	}
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	var payload []byte
	if strings.Contains(ct, "text/event-stream") {
		sc := bufio.NewScanner(bytes.NewReader(data))
		for sc.Scan() {
			ln := strings.TrimSpace(sc.Text())
			if strings.HasPrefix(ln, "data:") {
				cand := strings.TrimSpace(strings.TrimPrefix(ln, "data:"))
				if strings.HasPrefix(cand, "{") {
					payload = []byte(cand)
				}
			}
		}
	} else {
		payload = bytes.TrimSpace(data)
	}
	if len(payload) == 0 {
		return nil, sessionID, errors.New("HTTP MCP 返回空响应")
	}
	var rpcResp rpcResponse
	if err := json.Unmarshal(payload, &rpcResp); err != nil {
		return nil, sessionID, fmt.Errorf("解析 HTTP MCP JSON 失败：%w", err)
	}
	if rpcResp.Error != nil {
		return nil, sessionID, fmt.Errorf("MCP 错误 (%d): %s", rpcResp.Error.Code, rpcResp.Error.Message)
	}
	return rpcResp.Result, sessionID, nil
}

func probeHTTP(ctx context.Context, cfg ServerConfig) (ProbeResult, error) {
	hc := &http.Client{Timeout: defaultProbeSec * time.Second}
	var res ProbeResult
	initRaw, sid, err := postHTTPRPC(ctx, hc, cfg, "", rpcRequest{JSONRPC: "2.0", ID: 1, Method: "initialize", Params: initParams()})
	if err != nil {
		return res, err
	}
	parseInitResult(initRaw, &res)
	_, sid, _ = postHTTPRPC(ctx, hc, cfg, sid, rpcRequest{JSONRPC: "2.0", Method: "notifications/initialized"})
	toolsRaw, _, err := postHTTPRPC(ctx, hc, cfg, sid, rpcRequest{JSONRPC: "2.0", ID: 2, Method: "tools/list", Params: map[string]any{}})
	if err != nil {
		return res, err
	}
	tools, err := parseToolsListResult(toolsRaw)
	if err != nil {
		return res, err
	}
	res.Tools = tools
	return res, nil
}

func callToolHTTP(ctx context.Context, cfg ServerConfig, toolName string, arguments map[string]any) (json.RawMessage, error) {
	hc := &http.Client{Timeout: defaultCallSec * time.Second}
	_, sid, err := postHTTPRPC(ctx, hc, cfg, "", rpcRequest{JSONRPC: "2.0", ID: 1, Method: "initialize", Params: initParams()})
	if err != nil {
		return nil, err
	}
	_, sid, _ = postHTTPRPC(ctx, hc, cfg, sid, rpcRequest{JSONRPC: "2.0", Method: "notifications/initialized"})
	raw, _, err := postHTTPRPC(ctx, hc, cfg, sid, rpcRequest{
		JSONRPC: "2.0",
		ID:      2,
		Method:  "tools/call",
		Params: map[string]any{
			"name":      toolName,
			"arguments": arguments,
		},
	})
	return raw, err
}
