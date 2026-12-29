package applog

import (
	"bufio"
	"io"
	"log"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

const (
	defaultMaxLines  = 1500
	defaultMaxBytes  = 2 * 1024 * 1024 // 2 MB per file before rotating to .1
	preloadTailLines = 200
)

var (
	reBearer   = regexp.MustCompile(`(?i)(Bearer\s+)[A-Za-z0-9._\-~+/=]{8,}`)
	reHWToken  = regexp.MustCompile(`\b(hw[ctp])_[A-Za-z0-9_-]+`)
	reKVSecret = regexp.MustCompile(`(?i)\b(token|api[_-]?key|secret|password|passwd|cookie|hw)\s*([=:])\s*([^\s&;,}"']{6,})`)
	reSKKey    = regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{12,}`)
)

// Redact masks common credentials, bearer tokens, cookies, and API keys so
// users can safely copy and share runtime logs for troubleshooting (#542, #985).
func Redact(s string) string {
	if s == "" {
		return ""
	}
	s = reBearer.ReplaceAllString(s, "${1}[REDACTED]")
	s = reHWToken.ReplaceAllString(s, "${1}_[REDACTED]")
	s = reKVSecret.ReplaceAllString(s, "${1}${2}[REDACTED]")
	s = reSKKey.ReplaceAllString(s, "sk-[REDACTED]")
	return s
}

// Store captures log lines into an in-memory ring buffer and a rotating file.
type Store struct {
	mu       sync.Mutex
	maxLines int
	maxBytes int64
	lines    []string
	pending  string
	filePath string
	dirPath  string
	file     *os.File
	fileSize int64
	mirror   io.Writer
}

var (
	globalMu    sync.RWMutex
	globalStore *Store
)

// NewStore creates a Store backed by dir/logs/handraw.log (when dir != "") and
// an optional mirror writer (e.g. os.Stderr).
func NewStore(dir string, mirror io.Writer, maxLines int, maxBytes int64) (*Store, error) {
	if maxLines <= 0 {
		maxLines = defaultMaxLines
	}
	if maxBytes <= 0 {
		maxBytes = defaultMaxBytes
	}
	st := &Store{
		maxLines: maxLines,
		maxBytes: maxBytes,
		mirror:   mirror,
	}
	if strings.TrimSpace(dir) != "" {
		logDir := filepath.Join(dir, "logs")
		if err := os.MkdirAll(logDir, 0o755); err != nil {
			return st, err
		}
		st.dirPath = logDir
		st.filePath = filepath.Join(logDir, "handraw.log")
		st.preloadTail()
		if err := st.openFileLocked(); err != nil {
			return st, err
		}
	}
	return st, nil
}

// Install initializes the global applog Store under appRoot/logs/handraw.log
// and redirects both Go's standard log and slog.Default() into it.
func Install(appRoot string) *Store {
	st, err := NewStore(appRoot, os.Stderr, defaultMaxLines, defaultMaxBytes)
	globalMu.Lock()
	globalStore = st
	globalMu.Unlock()

	log.SetFlags(log.LstdFlags | log.Lmicroseconds)
	log.SetOutput(st)
	slog.SetDefault(slog.New(slog.NewTextHandler(st, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	})))
	if err != nil {
		log.Printf("[applog] 日志文件初始化降级为仅内存模式：%v", err)
	}
	return st
}

// Default returns the active global Store, creating an in-memory fallback if
// Install has not been called yet.
func Default() *Store {
	globalMu.RLock()
	st := globalStore
	globalMu.RUnlock()
	if st != nil {
		return st
	}
	globalMu.Lock()
	defer globalMu.Unlock()
	if globalStore == nil {
		globalStore = &Store{maxLines: defaultMaxLines, maxBytes: defaultMaxBytes}
	}
	return globalStore
}

func (s *Store) openFileLocked() error {
	if s.filePath == "" {
		return nil
	}
	f, err := os.OpenFile(s.filePath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	var sz int64
	if info, err := f.Stat(); err == nil {
		sz = info.Size()
	}
	s.file = f
	s.fileSize = sz
	return nil
}

func (s *Store) preloadTail() {
	if s.filePath == "" {
		return
	}
	f, err := os.Open(s.filePath)
	if err != nil {
		return
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 512*1024)
	tail := make([]string, 0, preloadTailLines)
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), "\r\n")
		if line == "" {
			continue
		}
		if len(tail) >= preloadTailLines {
			copy(tail, tail[1:])
			tail[len(tail)-1] = line
		} else {
			tail = append(tail, line)
		}
	}
	if len(tail) > 0 {
		s.lines = append(s.lines, tail...)
		s.lines = append(s.lines, "────────── 本次启动 ──────────")
	}
}

func (s *Store) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	clean := Redact(string(p))

	s.mu.Lock()
	if s.mirror != nil {
		_, _ = io.WriteString(s.mirror, clean)
	}
	if s.file != nil {
		if s.fileSize+int64(len(clean)) > s.maxBytes {
			s.rotateLocked()
		}
		if s.file != nil {
			if n, err := io.WriteString(s.file, clean); err == nil {
				s.fileSize += int64(n)
			}
		}
	}
	s.pending += clean
	for {
		idx := strings.IndexByte(s.pending, '\n')
		if idx < 0 {
			break
		}
		line := strings.TrimRight(s.pending[:idx], "\r")
		s.pending = s.pending[idx+1:]
		if line != "" {
			s.appendLineLocked(line)
		}
	}
	s.mu.Unlock()
	return len(p), nil
}

func (s *Store) appendLineLocked(line string) {
	if len(s.lines) >= s.maxLines {
		drop := len(s.lines) - s.maxLines + 1
		copy(s.lines, s.lines[drop:])
		s.lines = s.lines[:len(s.lines)-drop]
	}
	s.lines = append(s.lines, line)
}

func (s *Store) rotateLocked() {
	if s.file != nil {
		_ = s.file.Close()
		s.file = nil
	}
	if s.filePath == "" {
		return
	}
	backup := s.filePath + ".1"
	_ = os.Remove(backup)
	_ = os.Rename(s.filePath, backup)
	_ = s.openFileLocked()
}

// Recent returns up to limit most recent log lines (oldest first).
func (s *Store) Recent(limit int) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	total := len(s.lines)
	if limit <= 0 || limit > total {
		limit = total
	}
	out := make([]string, limit)
	copy(out, s.lines[total-limit:])
	return out
}

// Clear empties the in-memory ring buffer and truncates the active log file.
func (s *Store) Clear() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lines = nil
	s.pending = ""
	if s.file != nil {
		_ = s.file.Close()
		s.file = nil
	}
	if s.filePath != "" {
		_ = os.Remove(s.filePath + ".1")
		if err := os.WriteFile(s.filePath, nil, 0o600); err != nil {
			return err
		}
		return s.openFileLocked()
	}
	return nil
}

// Close flushes and closes the underlying log file.
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.file != nil {
		err := s.file.Close()
		s.file = nil
		return err
	}
	return nil
}

func (s *Store) FilePath() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.filePath
}

func (s *Store) DirPath() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.dirPath
}
