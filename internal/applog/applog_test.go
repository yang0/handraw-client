package applog

import (
	"os"
	"strings"
	"testing"
)

func TestRedactSecrets(t *testing.T) {
	in := "Authorization: Bearer abcdef1234567890 api_key=my_secret_key_123 sk-1234567890abcdef hw=cookie_val_999"
	got := Redact(in)
	for _, leaked := range []string{"abcdef1234567890", "my_secret_key_123", "1234567890abcdef", "cookie_val_999"} {
		if strings.Contains(got, leaked) {
			t.Fatalf("secret %q leaked in %q", leaked, got)
		}
	}
	if !strings.Contains(got, "Bearer [REDACTED]") || !strings.Contains(got, "sk-[REDACTED]") {
		t.Fatalf("expected redaction markers in %q", got)
	}
}

func TestRedactHandrawTokenPrefixes(t *testing.T) {
	in := `{"siteToken":"hwt_live_AbC123-xyZ_99-","publishToken":"hwp_pub_987654-abc","clipToken":"hwc_0123456789abcdef"} standalone hwt_tok_1 hwp_tok_2 sk-proj_1234567890abcdef1234`
	got := Redact(in)
	for _, leaked := range []string{
		"live_AbC123-xyZ_99",
		"pub_987654-abc",
		"0123456789abcdef",
		"tok_1",
		"tok_2",
		"proj_1234567890abcdef1234",
	} {
		if strings.Contains(got, leaked) {
			t.Fatalf("Redact leaked token fragment %q in %q", leaked, got)
		}
	}
	for _, marker := range []string{"hwt_[REDACTED]", "hwp_[REDACTED]", "hwc_[REDACTED]", "sk-[REDACTED]"} {
		if !strings.Contains(got, marker) {
			t.Fatalf("expected redaction marker %q in %q", marker, got)
		}
	}
}

func TestStoreRingBufferRotationPreloadAndClear(t *testing.T) {
	dir := t.TempDir()
	st, err := NewStore(dir, nil, 5, 120)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	for i := 0; i < 8; i++ {
		_, _ = st.Write([]byte("2026/12/14 line-payload-01234567890123456789\n"))
	}
	recent := st.Recent(10)
	if len(recent) != 5 {
		t.Fatalf("ring buffer len = %d, want 5", len(recent))
	}
	if _, err := os.Stat(st.FilePath() + ".1"); err != nil {
		t.Fatalf("expected rotated backup file .1: %v", err)
	}
	_ = st.Close()

	// New store on same dir should preload tail + session divider.
	st2, err := NewStore(dir, nil, 20, 4096)
	if err != nil {
		t.Fatalf("NewStore reopen: %v", err)
	}
	defer st2.Close()
	pre := st2.Recent(20)
	if len(pre) < 2 || !strings.Contains(pre[len(pre)-1], "本次启动") {
		t.Fatalf("expected preloaded lines with session divider, got %v", pre)
	}

	if err := st2.Clear(); err != nil {
		t.Fatalf("Clear: %v", err)
	}
	if got := st2.Recent(10); len(got) != 0 {
		t.Fatalf("expected 0 lines after Clear, got %d", len(got))
	}
}
