package harnesses

import (
	"errors"
	"testing"
)

func TestFilterBenignCLILinesAndClassifyErrors(t *testing.T) {
	raw := "Note: Git Bash not detected. CodeBuddy Code will use PowerShell for shell commands.\nGit Bash-only features (/enter-worktree) are disabled.\n429 您的使用量已超出频率限制，将在 2026-12-05 02:00:41 UTC+8 重置"
	cleaned := filterBenignCLILines(raw)
	if cleaned != "429 您的使用量已超出频率限制，将在 2026-12-05 02:00:41 UTC+8 重置" {
		t.Fatalf("unexpected cleaned stderr: %q", cleaned)
	}

	err := classifyCLIError("CodeBuddy CLI", cleaned)
	var ce *CLIError
	if !errors.As(err, &ce) {
		t.Fatalf("expected *CLIError for 429 rate limit, got %T: %v", err, err)
	}
	if ce.Status != 429 || ce.Code != "rate_limited" {
		t.Fatalf("unexpected CLIError: %+v", ce)
	}

	authErr := classifyCLIError("CodeBuddy CLI", "401 Unauthorized: invalid token")
	var authCE *CLIError
	if !errors.As(authErr, &authCE) || authCE.Status != 401 || authCE.Code != "auth_failed" {
		t.Fatalf("expected 401 auth CLIError, got %+v", authErr)
	}

	// Plain-text stdout fallback should also strip benign Git Bash notice.
	out, pErr := ParseOutput("codebuddy", "Note: Git Bash not detected.\n这是正常的中文回复")
	if pErr != nil || out != "这是正常的中文回复" {
		t.Fatalf("ParseOutput did not filter benign line: out=%q err=%v", out, pErr)
	}
}
