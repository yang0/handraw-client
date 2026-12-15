package viral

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
	"sync/atomic"
	"testing"

	"github.com/Eyevinn/mp4ff/mp4"
)

func TestParseYouTubeCommentsFromNextJSON(t *testing.T) {
	modern := `{
		"frameworkUpdates": {
			"entityBatchUpdate": {
				"mutations": [
					{
						"payload": {
							"commentEntityPayload": {
								"properties": {
									"content": {"content": "This tutorial is super clear!"},
									"publishedTime": "2 days ago"
								},
								"author": {"displayName": "@alice"},
								"toolbar": {"likeCountNotliked": "1.2K"}
							}
						}
					}
				]
			}
		}
	}`
	got := parseYouTubeCommentsFromNextJSON([]byte(modern), 10)
	if len(got) != 1 {
		t.Fatalf("expected 1 modern comment, got %d", len(got))
	}
	if got[0].Author != "@alice" || got[0].Content != "This tutorial is super clear!" || got[0].Likes != 1200 || got[0].Time != "2 days ago" {
		t.Fatalf("unexpected modern comment: %+v", got[0])
	}

	legacy := `{
		"onResponseReceivedEndpoints": [{
			"reloadContinuationItemsCommand": {
				"continuationItems": [{
					"commentThreadRenderer": {
						"comment": {
							"commentRenderer": {
								"authorText": {"simpleText": "Bob"},
								"contentText": {"runs": [{"text": "Great "}, {"text": "video!"}]},
								"publishedTimeText": {"runs": [{"text": "1 week ago"}]},
								"voteCount": {"simpleText": "345"}
							}
						}
					}
				}]
			}
		}]
	}`
	got2 := parseYouTubeCommentsFromNextJSON([]byte(legacy), 10)
	if len(got2) != 1 || got2[0].Author != "Bob" || got2[0].Content != "Great video!" || got2[0].Likes != 345 {
		t.Fatalf("unexpected legacy comment: %+v", got2)
	}
}

func TestExtractYouTubeContinuationAndLikes(t *testing.T) {
	initialData := `{
		"contents": {
			"twoColumnWatchNextResults": {
				"results": {
					"results": {
						"contents": [
							{"videoPrimaryInfoRenderer": {"likeCount": 48210}},
							{"itemSectionRenderer": {"sectionIdentifier": "comments-section", "contents": [{"continuationItemRenderer": {"continuationEndpoint": {"continuationCommand": {"token": "Eg0SC2RRdzR3OVdnWGNRGAYyJSIRIgtEUnc0dzlXZ1hjUTAAGAE"}}}}]}}
						]
					}
				}
			}
		}
	}`
	if likes := extractYouTubeLikeCountFromInitialData(initialData); likes != 48210 {
		t.Fatalf("likes = %d, want 48210", likes)
	}
	if tok := extractYouTubeCommentsContinuation(initialData); tok != "Eg0SC2RRdzR3OVdnWGNRGAYyJSIRIgtEUnc0dzlXZ1hjUTAAGAE" {
		t.Fatalf("continuation token = %q", tok)
	}
}

func TestSelectYouTubeNativeStreamPlan(t *testing.T) {
	// Adaptive <=720p H.264 + AAC M4A skips 1080p & vp9, pairs 136 + 140.
	adapt := []ytPlayerFormat{
		{Itag: 137, URL: "https://example.com/1080.mp4", MimeType: `video/mp4; codecs="avc1.640028"`, Height: 1080, ContentLength: "120000000"},
		{Itag: 247, URL: "https://example.com/720.webm", MimeType: `video/webm; codecs="vp9"`, Height: 720, ContentLength: "40000000"},
		{Itag: 136, URL: "https://example.com/720.mp4", MimeType: `video/mp4; codecs="avc1.4D401F"`, Height: 720, ContentLength: "36000000"},
		{Itag: 135, URL: "https://example.com/480.mp4", MimeType: `video/mp4; codecs="avc1.4D401F"`, Height: 480, ContentLength: "20000000"},
		{Itag: 140, URL: "https://example.com/audio.m4a", MimeType: `audio/mp4; codecs="mp4a.40.2"`, Bitrate: 128000, ContentLength: "10000000"},
	}
	plan, sawCipher := selectYouTubeNativeStreamPlan(nil, adapt, "TestUA/1.0", 60*1024*1024)
	if sawCipher || plan == nil || plan.Video == nil || plan.Audio == nil {
		t.Fatalf("expected valid adaptive plan, got plan=%+v sawCipher=%v", plan, sawCipher)
	}
	if plan.Video.Itag != 136 || plan.Audio.Itag != 140 {
		t.Fatalf("unexpected itags: video=%d audio=%d", plan.Video.Itag, plan.Audio.Itag)
	}

	// Tight budget downgrades from 720p (46MB total) to 480p (30MB total).
	planSmall, _ := selectYouTubeNativeStreamPlan(nil, adapt, "TestUA/1.0", 35*1000*1000)
	if planSmall == nil || planSmall.Video == nil || planSmall.Video.Itag != 135 {
		t.Fatalf("expected fallback to 480p itag 135 under tight budget, got %+v", planSmall)
	}

	// Muxed progressive MP4 <=720p is preferred when present.
	muxed := []ytPlayerFormat{
		{Itag: 18, URL: "https://example.com/360muxed.mp4", MimeType: `video/mp4; codecs="avc1.42001E, mp4a.40.2"`, Height: 360, ContentLength: "18000000"},
	}
	planMux, _ := selectYouTubeNativeStreamPlan(muxed, adapt, "TestUA/1.0", ytMaxLocalMP4Bytes)
	if planMux == nil || planMux.Muxed == nil || planMux.Muxed.Itag != 18 {
		t.Fatalf("expected muxed itag 18 priority, got %+v", planMux)
	}
}

func TestDownloadYouTubeStreamChunked(t *testing.T) {
	payload := bytes.Repeat([]byte("HANDRAW-YT-MP4-"), 700) // ~10.5 KiB
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		if n == 1 {
			http.Error(w, "transient hiccup", http.StatusServiceUnavailable)
			return
		}
		rng := strings.TrimPrefix(r.Header.Get("Range"), "bytes=")
		parts := strings.Split(rng, "-")
		if len(parts) == 2 {
			start, _ := strconv.Atoi(parts[0])
			end, _ := strconv.Atoi(parts[1])
			if end >= len(payload) {
				end = len(payload) - 1
			}
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(payload)))
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(payload[start : end+1])
			return
		}
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	dst := filepath.Join(t.TempDir(), "chunked.bin")
	if err := downloadYouTubeStreamChunked(context.Background(), srv.Client(), srv.URL, "TestUA", dst, int64(len(payload)), nil); err != nil {
		t.Fatalf("chunked download failed: %v", err)
	}
	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatalf("read downloaded: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("payload mismatch: got %d bytes, want %d bytes", len(got), len(payload))
	}
}

func TestMuxFragmentedAVToMP4(t *testing.T) {
	tmp := t.TempDir()
	vPath := filepath.Join(tmp, "video.fmp4")
	aPath := filepath.Join(tmp, "audio.fmp4")
	outPath := filepath.Join(tmp, "muxed.mp4")

	// Build minimal fragmented H.264 video fMP4.
	vInit := mp4.CreateEmptyInit()
	vTrak := vInit.AddEmptyTrack(1000, "video", "und")
	_ = vTrak.SetAVCDescriptor("avc1", [][]byte{{0x67, 0x42, 0x00, 0x1e, 0x9a, 0x74, 0x05, 0x81, 0xec, 0x80}}, [][]byte{{0x68, 0xce, 0x3c, 0x80}}, true)
	vFile, _ := os.Create(vPath)
	if err := vInit.Encode(vFile); err != nil {
		t.Fatalf("encode video init: %v", err)
	}
	for i := uint32(0); i < 2; i++ {
		frag, err := mp4.CreateFragment(i+1, 1)
		if err != nil {
			t.Fatalf("CreateFragment v: %v", err)
		}
		frag.AddFullSample(mp4.FullSample{
			Sample:     mp4.Sample{Flags: mp4.SyncSampleFlags, Dur: 1000, Size: 8},
			DecodeTime: uint64(i) * 1000,
			Data:       []byte{0, 0, 0, 4, 0x65, 0x88, 0x84, 0x21},
		})
		seg := mp4.NewMediaSegmentWithoutStyp()
		seg.AddFragment(frag)
		if err := seg.Encode(vFile); err != nil {
			t.Fatalf("encode video seg: %v", err)
		}
	}
	_ = vFile.Close()

	// Build minimal fragmented AAC audio fMP4 (also track_ID=1 before remapping).
	aInit := mp4.CreateEmptyInit()
	aTrak := aInit.AddEmptyTrack(48000, "audio", "und")
	_ = aTrak.SetAACDescriptor(2, 48000)
	aFile, _ := os.Create(aPath)
	if err := aInit.Encode(aFile); err != nil {
		t.Fatalf("encode audio init: %v", err)
	}
	for i := uint32(0); i < 2; i++ {
		frag, err := mp4.CreateFragment(i+1, 1)
		if err != nil {
			t.Fatalf("CreateFragment a: %v", err)
		}
		frag.AddFullSample(mp4.FullSample{
			Sample:     mp4.Sample{Flags: mp4.SyncSampleFlags, Dur: 48000, Size: 6},
			DecodeTime: uint64(i) * 48000,
			Data:       []byte{0x21, 0x10, 0x04, 0x60, 0x8c, 0x1c},
		})
		seg := mp4.NewMediaSegmentWithoutStyp()
		seg.AddFragment(frag)
		if err := seg.Encode(aFile); err != nil {
			t.Fatalf("encode audio seg: %v", err)
		}
	}
	_ = aFile.Close()

	if err := muxFragmentedAVToMP4(vPath, aPath, outPath); err != nil {
		t.Fatalf("muxFragmentedAVToMP4 failed: %v", err)
	}
	muxed, err := mp4.ReadMP4File(outPath)
	if err != nil {
		t.Fatalf("read muxed mp4: %v", err)
	}
	if !muxed.IsFragmented() || muxed.Init == nil || muxed.Init.Moov == nil {
		t.Fatalf("expected fragmented muxed mp4")
	}
	if got := len(muxed.Init.Moov.Traks); got != 2 {
		t.Fatalf("expected 2 tracks in muxed mp4, got %d", got)
	}
	if muxed.Init.Moov.Traks[0].Tkhd.TrackID == muxed.Init.Moov.Traks[1].Tkhd.TrackID {
		t.Fatalf("expected distinct track IDs, both %d", muxed.Init.Moov.Traks[0].Tkhd.TrackID)
	}
	var gotFrags []*mp4.Fragment
	for _, seg := range muxed.Segments {
		gotFrags = append(gotFrags, seg.Fragments...)
	}
	if len(gotFrags) != 4 {
		t.Fatalf("expected 4 interleaved fragments, got %d", len(gotFrags))
	}
	wantTracks := []uint32{1, 2, 1, 2}
	for i, fr := range gotFrags {
		if fr.Moof.Mfhd.SequenceNumber != uint32(i+1) {
			t.Fatalf("frag %d seq=%d, want %d", i, fr.Moof.Mfhd.SequenceNumber, i+1)
		}
		if fr.Moof.Traf.Tfhd.TrackID != wantTracks[i] {
			t.Fatalf("frag %d trackID=%d, want %d", i, fr.Moof.Traf.Tfhd.TrackID, wantTracks[i])
		}
	}
}

func TestExtractFormatRawAndCipherAndJSBootstrap(t *testing.T) {
	u, sig, sp := extractFormatRawAndCipher(&ytPlayerFormat{
		SignatureCipher: "s=ABCD1234&sp=sig&url=https%3A%2F%2Fexample.com%2Fvideoplayback%3Fitag%3D18%26n%3Dxyz",
	})
	if u != "https://example.com/videoplayback?itag=18&n=xyz" || sig != "ABCD1234" || sp != "sig" {
		t.Fatalf("unexpected cipher parse: url=%q sig=%q sp=%q", u, sig, sp)
	}
	if _, err := solveYouTubeJSChallenges(context.Background(), "", 0, "", nil); err != nil {
		t.Fatalf("empty reqs should succeed cleanly: %v", err)
	}
	// Verify goja initializes embedded lib.min.js + core.min.js without ReferenceError
	// by supplying an explicit player script failing only on missing YouTube sig/n AST.
	_, err := solveYouTubeJSChallenges(context.Background(), "test-key", 1, "var x = 1;", []ytEJSChallengeReq{{Type: "n", Challenges: []string{"abc"}}})
	if err == nil {
		t.Fatalf("expected clean error on trivial dummy player JS without n-solver")
	}
	if strings.Contains(err.Error(), "ReferenceError") || strings.Contains(err.Error(), "init goja ejs bootstrap") {
		t.Fatalf("unexpected goja runtime/bootstrap error: %v", err)
	}
}
