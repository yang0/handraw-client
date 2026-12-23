package server

import (
	"bufio"
	"context"
	"crypto/sha256"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Exports are derivatives, never inputs to a later speed change or synthesis.
type comicRateExport struct {
	Source string  `json:"source"`
	Rate   float64 `json:"rate"`
	Audio  string  `json:"audio"`
	Video  string  `json:"video,omitempty"`
}

func comicMediaKey(tl *NovelVideoTimeline) string {
	if tl.MasterAudioPath == "" || tl.TotalDurationMs <= 0 {
		return ""
	}
	h := sha256.New()
	fmt.Fprintf(h, "%s|%d", tl.AudioSignature, tl.TotalDurationMs)
	for _, path := range []string{tl.MasterAudioPath, tl.VideoPath} {
		if path == "" {
			continue
		}
		st, err := os.Stat(path)
		if err != nil || !st.Mode().IsRegular() || st.Size() == 0 {
			return ""
		}
		fmt.Fprintf(h, "|%s|%d|%d", path, st.Size(), st.ModTime().UnixNano())
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

func (s *Server) lastRateExport(key, source string) *comicRateExport {
	var last comicRateExport
	if source == "" || s.DB.GetKV("comic_rate:"+key, &last) != nil || last.Source != source || last.Audio == "" {
		return nil
	}
	for _, p := range []string{last.Audio, last.Video} {
		if p == "" {
			continue
		}
		if st, err := os.Stat(p); err != nil || !st.Mode().IsRegular() || st.Size() == 0 {
			return nil
		}
	}
	return &last
}

func exportComicRate(ctx context.Context, tl *NovelVideoTimeline, base string, rate float64, progress func(int)) (*comicRateExport, error) {
	if !(rate >= 0.8 && rate <= 2) || rate == 1 {
		return nil, bad("请选择 0.8 至 2 倍之间的非原速倍速")
	}
	source := comicMediaKey(tl)
	if source == "" {
		return nil, bad("原文件已变化，请重新打开配音与视频")
	}
	if err := ensureFFmpeg(ctx); err != nil {
		return nil, bad(err.Error())
	}
	ff, err := resolveExternalMediaTool("ffmpeg")
	if err != nil {
		return nil, bad("FFmpeg 安装后仍不可用，请重试")
	}
	dir := filepath.Dir(base)
	if err = os.MkdirAll(dir, 0755); err != nil {
		return nil, bad("无法创建调速文件目录，请检查作品保存位置")
	}
	temp, err := os.MkdirTemp(dir, ".retime-")
	if err != nil {
		return nil, bad("无法写入调速文件，请检查作品目录权限")
	}
	defer os.RemoveAll(temp)
	speed := strconv.FormatFloat(rate, 'f', -1, 64)
	out := &comicRateExport{Source: source, Rate: rate}
	stem := base + "_" + speed + "x_" + newShortID()
	mp3, mp4 := filepath.Join(temp, "audio.mp3"), filepath.Join(temp, "video.mp4")
	args := []string{"-nostdin", "-hide_banner", "-loglevel", "error", "-progress", "pipe:1", "-i", tl.MasterAudioPath}
	seconds := float64(tl.TotalDurationMs) / 1000 / rate
	hasVideo := tl.VideoPath != ""
	var graph string
	if hasVideo {
		args = append(args, "-i", tl.VideoPath)
		fps := NormalizeNovelVideoConfig(tl.Config).FPS
		frames := maxInt(1, int(math.Round(seconds*float64(fps))))
		seconds = float64(frames) / float64(fps)
		graph = fmt.Sprintf("[1:v:0]settb=AVTB,setpts=(PTS-STARTPTS)/%s,fps=%d,tpad=stop_mode=clone:stop_duration=1,trim=end_frame=%d[v];", speed, fps, frames)
	}
	// Both files use the same pitch-preserving mix. Bound it to the new
	// timeline even if the source MP3 ends just before the last frame.
	graph += fmt.Sprintf("[0:a:0]asetpts=PTS-STARTPTS,atempo=%s,apad=whole_dur=%.9f,atrim=duration=%.9f", speed, seconds, seconds)
	if hasVideo {
		graph += ",asplit=2[track][sound]"
	} else {
		graph += "[track]"
	}
	args = append(args, "-filter_complex", graph, "-map", "[track]", "-c:a", "libmp3lame", "-b:a", "192k", mp3)
	if hasVideo {
		args = append(args, "-map", "[v]", "-map", "[sound]", "-c:v", "libx264", "-preset", "veryfast", "-crf", "18", "-pix_fmt", "yuv420p", "-c:a", "aac", "-b:a", "192k", "-movflags", "+faststart", mp4)
	}
	cmd := newHiddenCmd(ctx, ff, args...)
	var diag strings.Builder
	cmd.Stderr = &diag
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err = cmd.Start(); err != nil {
		return nil, bad("无法启动 FFmpeg，请检查安装位置")
	}
	sc := bufio.NewScanner(stdout)
	last := -1
	for sc.Scan() {
		if value, ok := strings.CutPrefix(sc.Text(), "out_time_us="); ok && progress != nil {
			if us, e := strconv.ParseFloat(value, 64); e == nil {
				pct := minInt(99, int(us/10000/seconds))
				if pct > last {
					progress(pct)
					last = pct
				}
			}
		}
	}
	if err = cmd.Wait(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, bad("本地调速失败，原文件已保留。" + firstNRunes(strings.TrimSpace(diag.String()), 240))
	}
	if source != comicMediaKey(tl) {
		return nil, bad("调速期间原文件已变化，请重新打开后再试")
	}
	if err = os.Rename(mp3, stem+".mp3"); err != nil {
		return nil, bad("保存调速音频失败，请检查作品目录权限")
	}
	out.Audio = stem + ".mp3"
	if hasVideo {
		if err = os.Rename(mp4, stem+".mp4"); err != nil {
			_ = os.Remove(out.Audio)
			return nil, bad("保存调速视频失败，请检查作品目录权限")
		}
		out.Video = stem + ".mp4"
	}
	return out, nil
}
