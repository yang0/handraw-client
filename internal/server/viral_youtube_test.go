package server

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestYouTubeHelperParsingAndSSRFGuard(t *testing.T) {
	if got := extractYouTubeVideoID("https://www.youtube.com/watch?v=g1bVK3P8tKA&t=10s"); got != "g1bVK3P8tKA" {
		t.Fatalf("watch id = %q", got)
	}
	if got := extractYouTubeVideoID("https://youtu.be/dQw4w9WgXcQ?si=abc"); got != "dQw4w9WgXcQ" {
		t.Fatalf("short id = %q", got)
	}
	if got := extractYouTubeVideoID("https://www.youtube.com/shorts/AbCdEfGh123"); got != "AbCdEfGh123" {
		t.Fatalf("shorts id = %q", got)
	}

	u, sig, sp := parseYTCipherFields(ytTVFormat{
		SignatureCipher: "s=XYZ999&sp=sig&url=https%3A%2F%2Frr1.googlevideo.com%2Fvideoplayback%3Fitag%3D18",
	})
	if u != "https://rr1.googlevideo.com/videoplayback?itag=18" || sig != "XYZ999" || sp != "sig" {
		t.Fatalf("unexpected cipher parse: u=%q sig=%q sp=%q", u, sig, sp)
	}

	if _, ok := isSafeYouTubeMediaURL("https://rr3---sn-abc.googlevideo.com/videoplayback?itag=18"); !ok {
		t.Fatalf("expected valid googlevideo URL to pass")
	}
	for _, badU := range []string{
		"http://rr3.googlevideo.com/videoplayback",
		"https://127.0.0.1/videoplayback",
		"https://evil.example.com/googlevideo.com/videoplayback",
		"https://rr3.googlevideo.com/otherpath",
	} {
		if _, ok := isSafeYouTubeMediaURL(badU); ok {
			t.Fatalf("expected SSRF URL %q to be rejected", badU)
		}
	}
}

func TestDownloadYouTubeMP4RangeChunked(t *testing.T) {
	// 2.5 MiB synthetic payload with valid ftyp MP4 header so concurrent chunk path runs.
	payload := make([]byte, 2*1024*1024+512*1024)
	copy(payload[0:12], []byte{0, 0, 0, 0x18, 'f', 't', 'y', 'p', 'm', 'p', '4', '2'})
	for i := 12; i < len(payload); i++ {
		payload[i] = byte((i * 31) & 0xff)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rng := strings.TrimPrefix(r.Header.Get("Range"), "bytes=")
		parts := strings.Split(rng, "-")
		if len(parts) != 2 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		start, _ := strconv.Atoi(parts[0])
		end, _ := strconv.Atoi(parts[1])
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(payload)))
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write(payload[start : end+1])
	}))
	defer srv.Close()

	dst := filepath.Join(t.TempDir(), "out.mp4")
	gotBytes, err := downloadYouTubeMP4RangeChunked(context.Background(), srv.Client(), srv.URL, "TestUA", dst, int64(len(payload)))
	if err != nil {
		t.Fatalf("downloadYouTubeMP4RangeChunked failed: %v", err)
	}
	if gotBytes != int64(len(payload)) {
		t.Fatalf("bytes = %d, want %d", gotBytes, len(payload))
	}
	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatalf("read dst: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("downloaded payload mismatch")
	}
}
