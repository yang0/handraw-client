package server

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMotionComicTimelineOwnsDuration(t *testing.T) {
	ff, err := resolveExternalMediaTool("ffmpeg")
	if err != nil {
		t.Skip("FFmpeg unavailable")
	}
	dir := t.TempDir()
	image := filepath.Join(dir, "panel.png")
	makeFourPanelComicPNG(t, image)
	for _, tc := range []struct {
		name    string
		audioMs int
	}{
		{"short audio", 430},
		{"long audio", 3200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			work := t.TempDir()
			audio := filepath.Join(work, "mix.wav")
			if err := os.WriteFile(audio, makeShortToneWAVBytes(t, tc.audioMs), 0600); err != nil {
				t.Fatal(err)
			}
			const ms, fps = 2010, 30
			const frames = (ms*fps + 999) / 1000
			tl := &NovelVideoTimeline{
				Config:          NovelVideoConfig{Width: 180, Height: 320, FPS: fps, SubtitleStyle: "none"},
				MasterAudioPath: audio, TotalDurationMs: ms,
				Shots: []NovelVideoShot{{ImagePath: image, DurationMs: ms, EndMs: ms}},
			}
			video := filepath.Join(work, "result.mp4")
			if err := renderMotionComicMP4(ctx, work, video, "", tl, nil); err != nil {
				t.Fatal(err)
			}
			// Count decoded frames, not just the container duration. A successful
			// FFmpeg exit used to hide truncated video with buffered encoders.
			pixels, err := newHiddenCmd(ctx, ff, "-v", "error", "-i", video, "-map", "0:v:0", "-vf", "scale=2:2", "-pix_fmt", "rgb24", "-f", "rawvideo", "pipe:1").Output()
			if err != nil || len(pixels) != frames*12 {
				t.Fatalf("decoded %d frames, want %d: %v", len(pixels)/12, frames, err)
			}
			samples, err := newHiddenCmd(ctx, ff, "-v", "error", "-i", video, "-map", "0:a:0", "-ac", "1", "-ar", "24000", "-f", "s16le", "pipe:1").Output()
			// The final decoded AAC packet can include up to 1024 padding samples.
			if delta := len(samples)/2 - frames*24000/fps; err != nil || delta < -1 || delta > 1024 {
				t.Fatalf("audio differs from frame duration by %d samples: %v", delta, err)
			}
			if tc.audioMs < ms {
				for _, b := range samples[len(samples)-4800:] {
					if b != 0 {
						t.Fatal("short soundtrack must end in silence")
					}
				}
			}
		})
	}
}

func TestMotionComicEncoderErrors(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	exit := errors.New("exit status 1")
	if err := videoEncodeError(ctx, io.ErrClosedPipe, exit, "missing input\n", 0, 80); err == nil || !strings.Contains(err.Error(), "missing input") || strings.Contains(err.Error(), "pipe") {
		t.Fatalf("expected the encoder diagnostic: %v", err)
	}
	if err := videoEncodeError(ctx, io.ErrClosedPipe, nil, "", 70, 80); err == nil || !strings.Contains(err.Error(), "70/80") || strings.Contains(err.Error(), "()") {
		t.Fatalf("expected premature exit with progress: %v", err)
	}
	if err := videoEncodeError(ctx, nil, exit, "", 80, 80); !errors.Is(err, exit) {
		t.Fatalf("lost the encoder exit error: %v", err)
	}
	cancel()
	if err := videoEncodeError(ctx, io.ErrClosedPipe, exit, "", 2, 80); !errors.Is(err, context.Canceled) {
		t.Fatalf("lost cancellation: %v", err)
	}
}
