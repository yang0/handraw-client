package server

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestArticleHarnessLocalToolsAndSandbox(t *testing.T) {
	srv, _ := setupTestServer(t, "")
	vault := t.TempDir()

	// 1. write_file inside vault succeeds; traversal outside vault fails.
	rel, n, err := srv.localToolWriteFile(vault, "notes/demo.md", "# Hello\nLine two keyword-alpha\n", false)
	if err != nil {
		t.Fatalf("localToolWriteFile failed: %v", err)
	}
	if rel != "notes/demo.md" || n == 0 {
		t.Fatalf("unexpected write result: rel=%q n=%d", rel, n)
	}
	if _, _, err := srv.localToolWriteFile(vault, "../escape.txt", "bad", false); err == nil {
		t.Fatalf("expected path traversal outside vault to be rejected")
	}

	// 2. list_files finds written note.
	listOut, cnt, err := srv.localToolListFiles(vault, ".", 3)
	if err != nil || cnt < 2 || !strings.Contains(listOut, "notes/demo.md") {
		t.Fatalf("localToolListFiles unexpected: cnt=%d err=%v out=%s", cnt, err, listOut)
	}

	// 3. read_file reads line range and rejects traversal.
	readOut, lineCnt, err := srv.localToolReadFile(vault, "notes/demo.md", 1, 2)
	if err != nil || lineCnt != 2 || !strings.Contains(readOut, "keyword-alpha") {
		t.Fatalf("localToolReadFile unexpected: lines=%d err=%v out=%s", lineCnt, err, readOut)
	}
	if _, _, err := srv.localToolReadFile(vault, "../escape.txt", 1, 10); err == nil {
		t.Fatalf("expected read_file traversal to be rejected")
	}

	// 4. search_files finds keyword.
	searchOut, hits, err := srv.localToolSearchFiles(vault, "keyword-alpha", ".")
	if err != nil || hits != 1 || !strings.Contains(searchOut, "notes/demo.md:2:") {
		t.Fatalf("localToolSearchFiles unexpected: hits=%d err=%v out=%s", hits, err, searchOut)
	}

	// 5. run_command runs in vaultDir and returns stdout.
	cmdOut, exitCode, err := srv.localToolRunCommand(context.Background(), vault, "echo HANDRAW_LOCAL_TOOL_OK", 15)
	if err != nil || exitCode != 0 || !strings.Contains(cmdOut, "HANDRAW_LOCAL_TOOL_OK") {
		t.Fatalf("localToolRunCommand unexpected: exit=%d err=%v out=%s", exitCode, err, cmdOut)
	}

	// 6. parseHarnessToolCalls recognizes all new local tools.
	calls := parseHarnessToolCalls(`{"toolCalls":[{"tool":"list_files","path":"."},{"tool":"read_file","path":"notes/demo.md"},{"tool":"write_file","path":"a.txt","content":"hi"},{"tool":"run_command","command":"echo 1"}]}`)
	if len(calls) != 4 {
		t.Fatalf("expected 4 parsed local tool calls, got %d (%+v)", len(calls), calls)
	}
	if calls[3].Tool != "run_command" || calls[3].Command != "echo 1" {
		t.Fatalf("unexpected run_command call: %+v", calls[3])
	}

	// Ensure write_file append works.
	if _, _, err := srv.localToolWriteFile(vault, "notes/demo.md", "Line three\n", true); err != nil {
		t.Fatalf("append failed: %v", err)
	}
	b, _ := os.ReadFile(filepath.Join(vault, "notes", "demo.md"))
	if !strings.Contains(string(b), "Line three") {
		t.Fatalf("expected appended content, got %q", string(b))
	}
}
