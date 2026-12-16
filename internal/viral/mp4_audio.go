package viral

import (
	"bufio"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// ExtractedAudio describes a lightweight audio track extracted from a local video
// (or a safe direct fallback when the source is already compact audio/MP4).
type ExtractedAudio struct {
	Path        string  `json:"path"`
	Format      string  `json:"format"`      // "aac" | "mp4" | "m4a" | "mp3" | "wav" | "ogg"
	SizeBytes   int64   `json:"sizeBytes"`
	DurationMs  int64   `json:"durationMs"`
	DurationSec float64 `json:"durationSec"`
	SHA256      string  `json:"sha256"`
	Extracted   bool    `json:"extracted"`   // true if demuxed from MP4 into compact ADTS .aac
	SourceBytes int64   `json:"sourceBytes"`
}

var adtsSampleRates = [...]int{
	96000, 88200, 64000, 48000, 44100, 32000,
	24000, 22050, 16000, 12000, 11025, 8000, 7350,
}

type mp4Box struct {
	typ        string
	dataOffset int64
	endOffset  int64
}

func readBoxes(r io.ReadSeeker, start, end int64) ([]mp4Box, error) {
	var out []mp4Box
	pos := start
	var hdr [16]byte
	for pos+8 <= end {
		if _, err := r.Seek(pos, io.SeekStart); err != nil {
			return out, err
		}
		if _, err := io.ReadFull(r, hdr[:8]); err != nil {
			return out, err
		}
		sz := int64(binary.BigEndian.Uint32(hdr[0:4]))
		typ := string(hdr[4:8])
		hdrLen := int64(8)
		if sz == 1 {
			if pos+16 > end {
				break
			}
			if _, err := io.ReadFull(r, hdr[8:16]); err != nil {
				return out, err
			}
			sz = int64(binary.BigEndian.Uint64(hdr[8:16]))
			hdrLen = 16
		} else if sz == 0 {
			sz = end - pos
		}
		if sz < hdrLen || pos+sz > end {
			break
		}
		out = append(out, mp4Box{
			typ:        typ,
			dataOffset: pos + hdrLen,
			endOffset:  pos + sz,
		})
		pos += sz
	}
	return out, nil
}

func findBox(boxes []mp4Box, typ string) (mp4Box, bool) {
	for _, b := range boxes {
		if b.typ == typ {
			return b, true
		}
	}
	return mp4Box{}, false
}

type aacConfig struct {
	objectType   int // 1..4 (2 = AAC-LC)
	sampleIdx    int // 0..12
	channelCfg   int // 1..7
	sampleRateHz int
}

type stscEntry struct {
	firstChunk      uint32
	samplesPerChunk uint32
}

type audioTrackMeta struct {
	timescale      uint32
	durationUnits  uint64
	sttsDuration   uint64
	aac            aacConfig
	hasAAC         bool
	defaultSample  uint32
	sampleCount    uint32
	sampleSizes    []uint32
	stsc           []stscEntry
	chunkOffsets   []uint64
}

func parseMDHD(r io.ReadSeeker, b mp4Box) (uint32, uint64) {
	if _, err := r.Seek(b.dataOffset, io.SeekStart); err != nil {
		return 0, 0
	}
	var buf [32]byte
	n := int(b.endOffset - b.dataOffset)
	if n > len(buf) {
		n = len(buf)
	}
	if n < 20 {
		return 0, 0
	}
	if _, err := io.ReadFull(r, buf[:n]); err != nil {
		return 0, 0
	}
	ver := buf[0]
	if ver == 0 && n >= 20 {
		ts := binary.BigEndian.Uint32(buf[12:16])
		dur := uint64(binary.BigEndian.Uint32(buf[16:20]))
		return ts, dur
	}
	if ver == 1 && n >= 32 {
		ts := binary.BigEndian.Uint32(buf[20:24])
		dur := binary.BigEndian.Uint64(buf[24:32])
		return ts, dur
	}
	return 0, 0
}

func parseMVHDDurationMs(r io.ReadSeeker, moov mp4Box) int64 {
	boxes, err := readBoxes(r, moov.dataOffset, moov.endOffset)
	if err != nil {
		return 0
	}
	mvhd, ok := findBox(boxes, "mvhd")
	if !ok {
		return 0
	}
	ts, dur := parseMDHD(r, mvhd)
	if ts == 0 || dur == 0 {
		return 0
	}
	return int64((dur * 1000) / uint64(ts))
}

func parseHDLRType(r io.ReadSeeker, b mp4Box) string {
	if b.endOffset-b.dataOffset < 12 {
		return ""
	}
	if _, err := r.Seek(b.dataOffset+8, io.SeekStart); err != nil {
		return ""
	}
	var typ [4]byte
	if _, err := io.ReadFull(r, typ[:]); err != nil {
		return ""
	}
	return string(typ[:])
}

func parseAudioSpecificConfig(asc []byte) (aacConfig, bool) {
	if len(asc) < 2 {
		return aacConfig{}, false
	}
	b0 := asc[0]
	b1 := asc[1]
	objType := int((b0 >> 3) & 0x1F)
	srIdx := int(((b0 & 0x07) << 1) | ((b1 >> 7) & 0x01))
	chCfg := int((b1 >> 3) & 0x0F)
	if objType == 31 || srIdx < 0 || srIdx >= len(adtsSampleRates) {
		return aacConfig{}, false
	}
	// ADTS profile field is 2 bits (objectType - 1), valid for 1..4 (AAC Main/LC/SSR/LTP).
	// For HE-AAC (SBR=5, PS=29), base core frame is AAC-LC (2) when written in ADTS.
	if objType == 5 || objType == 29 {
		objType = 2
	}
	if objType < 1 || objType > 4 {
		objType = 2
	}
	if chCfg < 1 || chCfg > 7 {
		chCfg = 2
	}
	return aacConfig{
		objectType:   objType,
		sampleIdx:    srIdx,
		channelCfg:   chCfg,
		sampleRateHz: adtsSampleRates[srIdx],
	}, true
}

func readDescriptorLen(data []byte, pos int) (int, int) {
	length := 0
	for i := 0; i < 4 && pos < len(data); i++ {
		b := data[pos]
		pos++
		length = (length << 7) | int(b&0x7F)
		if (b & 0x80) == 0 {
			break
		}
	}
	return length, pos
}

func parseESDS(data []byte) (aacConfig, bool) {
	// Skip full-box version(1) + flags(3)
	pos := 4
	for pos+2 < len(data) {
		tag := data[pos]
		pos++
		dlen, next := readDescriptorLen(data, pos)
		pos = next
		switch tag {
		case 0x03: // ES_DescrTag
			if pos+3 > len(data) {
				return aacConfig{}, false
			}
			flags := data[pos+2]
			pos += 3
			if (flags & 0x80) != 0 {
				pos += 2
			}
			if (flags & 0x40) != 0 && pos < len(data) {
				urlLen := int(data[pos])
				pos += 1 + urlLen
			}
			if (flags & 0x20) != 0 {
				pos += 2
			}
		case 0x04: // DecoderConfigDescrTag
			if pos+13 > len(data) {
				return aacConfig{}, false
			}
			pos += 13
		case 0x05: // DecSpecificInfoTag (AudioSpecificConfig)
			if dlen >= 2 && pos+dlen <= len(data) {
				return parseAudioSpecificConfig(data[pos : pos+dlen])
			}
			return aacConfig{}, false
		default:
			if dlen <= 0 || pos+dlen > len(data) {
				return aacConfig{}, false
			}
			pos += dlen
		}
	}
	return aacConfig{}, false
}

func parseSTSDForAAC(r io.ReadSeeker, stsd mp4Box) (aacConfig, bool) {
	// stsd: version(1)+flags(3)+entry_count(4), then sample entry boxes
	if stsd.endOffset-stsd.dataOffset < 16 {
		return aacConfig{}, false
	}
	entries, err := readBoxes(r, stsd.dataOffset+8, stsd.endOffset)
	if err != nil {
		return aacConfig{}, false
	}
	mp4a, ok := findBox(entries, "mp4a")
	if !ok || mp4a.endOffset-mp4a.dataOffset < 28 {
		return aacConfig{}, false
	}
	// AudioSampleEntry header is 28 bytes (or more for QuickTime v1/v2)
	// Read default channel count & sample rate from AudioSampleEntry as fallback
	if _, err := r.Seek(mp4a.dataOffset, io.SeekStart); err != nil {
		return aacConfig{}, false
	}
	var ase [28]byte
	if _, err := io.ReadFull(r, ase[:]); err != nil {
		return aacConfig{}, false
	}
	qtVer := binary.BigEndian.Uint16(ase[8:10])
	hdrSkip := int64(28)
	if qtVer == 1 {
		hdrSkip = 28 + 16
	} else if qtVer == 2 {
		hdrSkip = 28 + 36
	}
	fallbackCh := int(binary.BigEndian.Uint16(ase[16:18]))
	fallbackSR := int(binary.BigEndian.Uint16(ase[24:26]))

	if mp4a.dataOffset+hdrSkip < mp4a.endOffset {
		children, err := readBoxes(r, mp4a.dataOffset+hdrSkip, mp4a.endOffset)
		if err == nil {
			if esds, ok := findBox(children, "esds"); ok {
				sz := esds.endOffset - esds.dataOffset
				if sz > 4 && sz <= 4096 {
					buf := make([]byte, sz)
					if _, err := r.Seek(esds.dataOffset, io.SeekStart); err == nil {
						if _, err := io.ReadFull(r, buf); err == nil {
							if cfg, ok := parseESDS(buf); ok {
								return cfg, true
							}
						}
					}
				}
			}
			// QuickTime wraps esds inside wave box occasionally
			if wave, ok := findBox(children, "wave"); ok {
				if wKids, err := readBoxes(r, wave.dataOffset, wave.endOffset); err == nil {
					if esds, ok := findBox(wKids, "esds"); ok {
						sz := esds.endOffset - esds.dataOffset
						if sz > 4 && sz <= 4096 {
							buf := make([]byte, sz)
							if _, err := r.Seek(esds.dataOffset, io.SeekStart); err == nil {
								if _, err := io.ReadFull(r, buf); err == nil {
									if cfg, ok := parseESDS(buf); ok {
										return cfg, true
									}
								}
							}
						}
					}
				}
			}
		}
	}

	// Fallback if esds was omitted but sample rate is a valid ADTS rate
	srIdx := -1
	for i, sr := range adtsSampleRates {
		if sr == fallbackSR {
			srIdx = i
			break
		}
	}
	if srIdx >= 0 {
		if fallbackCh < 1 || fallbackCh > 7 {
			fallbackCh = 2
		}
		return aacConfig{
			objectType:   2,
			sampleIdx:    srIdx,
			channelCfg:   fallbackCh,
			sampleRateHz: fallbackSR,
		}, true
	}
	return aacConfig{}, false
}

func parseSTSZ(r io.ReadSeeker, b mp4Box) (uint32, uint32, []uint32, error) {
	if b.endOffset-b.dataOffset < 12 {
		return 0, 0, nil, errors.New("truncated stsz")
	}
	if _, err := r.Seek(b.dataOffset+4, io.SeekStart); err != nil {
		return 0, 0, nil, err
	}
	var hdr [8]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return 0, 0, nil, err
	}
	defaultSz := binary.BigEndian.Uint32(hdr[0:4])
	count := binary.BigEndian.Uint32(hdr[4:8])
	if count > 2_000_000 {
		return 0, 0, nil, errors.New("unreasonable stsz sample count")
	}
	if defaultSz != 0 {
		return defaultSz, count, nil, nil
	}
	need := int64(count) * 4
	if b.dataOffset+12+need > b.endOffset {
		return 0, 0, nil, errors.New("stsz entry table truncated")
	}
	raw := make([]byte, need)
	if _, err := io.ReadFull(r, raw); err != nil {
		return 0, 0, nil, err
	}
	sizes := make([]uint32, count)
	for i := uint32(0); i < count; i++ {
		sizes[i] = binary.BigEndian.Uint32(raw[i*4 : i*4+4])
	}
	return 0, count, sizes, nil
}

func parseSTSC(r io.ReadSeeker, b mp4Box) ([]stscEntry, error) {
	if b.endOffset-b.dataOffset < 8 {
		return nil, errors.New("truncated stsc")
	}
	if _, err := r.Seek(b.dataOffset+4, io.SeekStart); err != nil {
		return nil, err
	}
	var cbuf [4]byte
	if _, err := io.ReadFull(r, cbuf[:]); err != nil {
		return nil, err
	}
	count := binary.BigEndian.Uint32(cbuf[:])
	if count == 0 || count > 1_000_000 {
		return nil, errors.New("invalid stsc count")
	}
	need := int64(count) * 12
	if b.dataOffset+8+need > b.endOffset {
		return nil, errors.New("stsc entries truncated")
	}
	raw := make([]byte, need)
	if _, err := io.ReadFull(r, raw); err != nil {
		return nil, err
	}
	out := make([]stscEntry, count)
	for i := uint32(0); i < count; i++ {
		base := i * 12
		out[i] = stscEntry{
			firstChunk:      binary.BigEndian.Uint32(raw[base : base+4]),
			samplesPerChunk: binary.BigEndian.Uint32(raw[base+4 : base+8]),
		}
	}
	return out, nil
}

func parseChunkOffsets(r io.ReadSeeker, b mp4Box, is64 bool) ([]uint64, error) {
	if b.endOffset-b.dataOffset < 8 {
		return nil, errors.New("truncated stco/co64")
	}
	if _, err := r.Seek(b.dataOffset+4, io.SeekStart); err != nil {
		return nil, err
	}
	var cbuf [4]byte
	if _, err := io.ReadFull(r, cbuf[:]); err != nil {
		return nil, err
	}
	count := binary.BigEndian.Uint32(cbuf[:])
	if count == 0 || count > 2_000_000 {
		return nil, errors.New("invalid chunk offset count")
	}
	elem := int64(4)
	if is64 {
		elem = 8
	}
	need := int64(count) * elem
	if b.dataOffset+8+need > b.endOffset {
		return nil, errors.New("chunk offset table truncated")
	}
	raw := make([]byte, need)
	if _, err := io.ReadFull(r, raw); err != nil {
		return nil, err
	}
	out := make([]uint64, count)
	for i := uint32(0); i < count; i++ {
		if is64 {
			out[i] = binary.BigEndian.Uint64(raw[i*8 : i*8+8])
		} else {
			out[i] = uint64(binary.BigEndian.Uint32(raw[i*4 : i*4+4]))
		}
	}
	return out, nil
}

func parseSTTSDuration(r io.ReadSeeker, b mp4Box) uint64 {
	if b.endOffset-b.dataOffset < 8 {
		return 0
	}
	if _, err := r.Seek(b.dataOffset+4, io.SeekStart); err != nil {
		return 0
	}
	var cbuf [4]byte
	if _, err := io.ReadFull(r, cbuf[:]); err != nil {
		return 0
	}
	count := binary.BigEndian.Uint32(cbuf[:])
	if count == 0 || count > 1_000_000 {
		return 0
	}
	need := int64(count) * 8
	if b.dataOffset+8+need > b.endOffset {
		return 0
	}
	raw := make([]byte, need)
	if _, err := io.ReadFull(r, raw); err != nil {
		return 0
	}
	var total uint64
	for i := uint32(0); i < count; i++ {
		sc := uint64(binary.BigEndian.Uint32(raw[i*8 : i*8+4]))
		sd := uint64(binary.BigEndian.Uint32(raw[i*8+4 : i*8+8]))
		total += sc * sd
	}
	return total
}

func parseAudioTrack(r io.ReadSeeker, trak mp4Box) (*audioTrackMeta, bool) {
	trakKids, err := readBoxes(r, trak.dataOffset, trak.endOffset)
	if err != nil {
		return nil, false
	}
	mdia, ok := findBox(trakKids, "mdia")
	if !ok {
		return nil, false
	}
	mdiaKids, err := readBoxes(r, mdia.dataOffset, mdia.endOffset)
	if err != nil {
		return nil, false
	}
	hdlr, ok := findBox(mdiaKids, "hdlr")
	if !ok || parseHDLRType(r, hdlr) != "soun" {
		return nil, false
	}
	minf, ok := findBox(mdiaKids, "minf")
	if !ok {
		return nil, false
	}
	minfKids, err := readBoxes(r, minf.dataOffset, minf.endOffset)
	if err != nil {
		return nil, false
	}
	stbl, ok := findBox(minfKids, "stbl")
	if !ok {
		return nil, false
	}
	stblKids, err := readBoxes(r, stbl.dataOffset, stbl.endOffset)
	if err != nil {
		return nil, false
	}

	meta := &audioTrackMeta{}
	if mdhd, ok := findBox(mdiaKids, "mdhd"); ok {
		meta.timescale, meta.durationUnits = parseMDHD(r, mdhd)
	}
	if stts, ok := findBox(stblKids, "stts"); ok {
		meta.sttsDuration = parseSTTSDuration(r, stts)
	}
	stsd, ok := findBox(stblKids, "stsd")
	if !ok {
		return nil, false
	}
	meta.aac, meta.hasAAC = parseSTSDForAAC(r, stsd)
	if !meta.hasAAC {
		return nil, false
	}
	stsz, ok := findBox(stblKids, "stsz")
	if !ok {
		return nil, false
	}
	defSz, cnt, sizes, err := parseSTSZ(r, stsz)
	if err != nil || cnt == 0 {
		return nil, false
	}
	meta.defaultSample = defSz
	meta.sampleCount = cnt
	meta.sampleSizes = sizes

	stsc, ok := findBox(stblKids, "stsc")
	if !ok {
		return nil, false
	}
	meta.stsc, err = parseSTSC(r, stsc)
	if err != nil {
		return nil, false
	}
	if co64, ok := findBox(stblKids, "co64"); ok {
		meta.chunkOffsets, err = parseChunkOffsets(r, co64, true)
	} else if stco, ok := findBox(stblKids, "stco"); ok {
		meta.chunkOffsets, err = parseChunkOffsets(r, stco, false)
	} else {
		return nil, false
	}
	if err != nil || len(meta.chunkOffsets) == 0 {
		return nil, false
	}
	return meta, true
}

func makeADTSHeader(cfg aacConfig, sampleLen int) [7]byte {
	frameLen := sampleLen + 7
	profile := cfg.objectType - 1
	var h [7]byte
	h[0] = 0xFF
	h[1] = 0xF1 // MPEG-4, Layer 0, no CRC
	h[2] = byte(((profile & 0x03) << 6) | ((cfg.sampleIdx & 0x0F) << 2) | ((cfg.channelCfg >> 2) & 0x01))
	h[3] = byte(((cfg.channelCfg & 0x03) << 6) | ((frameLen >> 11) & 0x03))
	h[4] = byte((frameLen >> 3) & 0xFF)
	h[5] = byte(((frameLen & 0x07) << 5) | 0x1F)
	h[6] = 0xFC
	return h
}

// ExtractAACFromMP4 demuxes the AAC audio track from a local MP4 file into a
// standalone ADTS .aac file using pure Go stdlib (zero ffmpeg/Python).
func ExtractAACFromMP4(mp4Path, outAACPath string) (ExtractedAudio, error) {
	f, err := os.Open(mp4Path)
	if err != nil {
		return ExtractedAudio{}, err
	}
	defer f.Close()

	st, err := f.Stat()
	if err != nil {
		return ExtractedAudio{}, err
	}
	fileSize := st.Size()
	topBoxes, err := readBoxes(f, 0, fileSize)
	if err != nil {
		return ExtractedAudio{}, fmt.Errorf("parse mp4 boxes: %w", err)
	}
	moov, ok := findBox(topBoxes, "moov")
	if !ok {
		return ExtractedAudio{}, errors.New("mp4 missing moov box")
	}
	mvhdDurMs := parseMVHDDurationMs(f, moov)

	moovKids, err := readBoxes(f, moov.dataOffset, moov.endOffset)
	if err != nil {
		return ExtractedAudio{}, err
	}
	var track *audioTrackMeta
	for _, b := range moovKids {
		if b.typ != "trak" {
			continue
		}
		if t, found := parseAudioTrack(f, b); found {
			track = t
			break
		}
	}
	if track == nil {
		return ExtractedAudio{}, errors.New("mp4 has no standard AAC audio track")
	}

	if err := os.MkdirAll(filepath.Dir(outAACPath), 0o755); err != nil {
		return ExtractedAudio{}, err
	}
	tmpPath := outAACPath + ".tmp"
	outFile, err := os.Create(tmpPath)
	if err != nil {
		return ExtractedAudio{}, err
	}
	bw := bufio.NewWriterSize(outFile, 64*1024)
	hasher := sha256.New()
	mw := io.MultiWriter(bw, hasher)

	var totalWritten int64
	var sampleIdx uint32
	var sampleBuf []byte

	numChunks := uint32(len(track.chunkOffsets))
	stscIdx := 0
	for chunkZero := uint32(0); chunkZero < numChunks && sampleIdx < track.sampleCount; chunkZero++ {
		chunkNum := chunkZero + 1
		for stscIdx+1 < len(track.stsc) && track.stsc[stscIdx+1].firstChunk <= chunkNum {
			stscIdx++
		}
		spc := track.stsc[stscIdx].samplesPerChunk
		offset := int64(track.chunkOffsets[chunkZero])
		if offset < 0 || offset >= fileSize {
			outFile.Close()
			_ = os.Remove(tmpPath)
			return ExtractedAudio{}, errors.New("chunk offset out of file bounds")
		}
		if _, err := f.Seek(offset, io.SeekStart); err != nil {
			outFile.Close()
			_ = os.Remove(tmpPath)
			return ExtractedAudio{}, err
		}
		for s := uint32(0); s < spc && sampleIdx < track.sampleCount; s++ {
			sz := track.defaultSample
			if sz == 0 {
				sz = track.sampleSizes[sampleIdx]
			}
			sampleIdx++
			if sz == 0 || sz > 8192-7 {
				if _, err := f.Seek(int64(sz), io.SeekCurrent); err != nil {
					outFile.Close()
					_ = os.Remove(tmpPath)
					return ExtractedAudio{}, err
				}
				continue
			}
			if cap(sampleBuf) < int(sz) {
				sampleBuf = make([]byte, sz)
			}
			frame := sampleBuf[:sz]
			if _, err := io.ReadFull(f, frame); err != nil {
				outFile.Close()
				_ = os.Remove(tmpPath)
				return ExtractedAudio{}, fmt.Errorf("read audio sample: %w", err)
			}
			adts := makeADTSHeader(track.aac, int(sz))
			if _, err := mw.Write(adts[:]); err != nil {
				outFile.Close()
				_ = os.Remove(tmpPath)
				return ExtractedAudio{}, err
			}
			if _, err := mw.Write(frame); err != nil {
				outFile.Close()
				_ = os.Remove(tmpPath)
				return ExtractedAudio{}, err
			}
			totalWritten += int64(7 + len(frame))
		}
	}

	if err := bw.Flush(); err != nil {
		outFile.Close()
		_ = os.Remove(tmpPath)
		return ExtractedAudio{}, err
	}
	if err := outFile.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return ExtractedAudio{}, err
	}
	if totalWritten == 0 {
		_ = os.Remove(tmpPath)
		return ExtractedAudio{}, errors.New("no AAC audio frames extracted")
	}
	if err := os.Rename(tmpPath, outAACPath); err != nil {
		_ = os.Remove(tmpPath)
		return ExtractedAudio{}, err
	}

	var durMs int64
	if track.timescale > 0 {
		units := track.durationUnits
		if track.sttsDuration > 0 {
			units = track.sttsDuration
		}
		if units > 0 {
			durMs = int64((units * 1000) / uint64(track.timescale))
		}
	}
	if durMs <= 0 && track.aac.sampleRateHz > 0 {
		durMs = (int64(sampleIdx) * 1024 * 1000) / int64(track.aac.sampleRateHz)
	}
	if durMs <= 0 {
		durMs = mvhdDurMs
	}

	return ExtractedAudio{
		Path:        outAACPath,
		Format:      "aac",
		SizeBytes:   totalWritten,
		DurationMs:  durMs,
		DurationSec: float64(durMs) / 1000.0,
		SHA256:      hex.EncodeToString(hasher.Sum(nil)),
		Extracted:   true,
		SourceBytes: fileSize,
	}, nil
}

// PrepareAudioForASR extracts a lightweight cached .aac track from a local video
// file (or falls back cleanly to the original file if it is already compact audio
// or a non-AAC MP4 within size limits).
func PrepareAudioForASR(mediaPath, cacheDir string, fallbackDurationSec int) (ExtractedAudio, error) {
	st, err := os.Stat(mediaPath)
	if err != nil {
		return ExtractedAudio{}, err
	}
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(mediaPath), "."))
	if ext == "mp3" || ext == "wav" || ext == "aac" || ext == "m4a" || ext == "ogg" || ext == "flac" {
		sha, err := fileSHA256(mediaPath)
		if err != nil {
			return ExtractedAudio{}, err
		}
		durMs := int64(fallbackDurationSec) * 1000
		return ExtractedAudio{
			Path:        mediaPath,
			Format:      ext,
			SizeBytes:   st.Size(),
			DurationMs:  durMs,
			DurationSec: float64(durMs) / 1000.0,
			SHA256:      sha,
			Extracted:   false,
			SourceBytes: st.Size(),
		}, nil
	}

	// Deterministic cache filename keyed on source path + size + mtime
	keyHash := sha256.Sum256([]byte(fmt.Sprintf("%s|%d|%d", mediaPath, st.Size(), st.ModTime().UnixNano())))
	outPath := filepath.Join(cacheDir, "asr_"+hex.EncodeToString(keyHash[:12])+".aac")

	// Try pure-Go AAC demux first (typically shrinks video by 90%+)
	if res, err := ExtractAACFromMP4(mediaPath, outPath); err == nil {
		if res.DurationMs <= 0 && fallbackDurationSec > 0 {
			res.DurationMs = int64(fallbackDurationSec) * 1000
			res.DurationSec = float64(fallbackDurationSec)
		}
		return res, nil
	}

	// Safe fallback: if MP4 is fragmented/non-AAC and small enough (<= 24 MiB), send directly
	const maxDirectBytes = 24 << 20
	if st.Size() <= maxDirectBytes {
		sha, err := fileSHA256(mediaPath)
		if err != nil {
			return ExtractedAudio{}, err
		}
		durMs := int64(fallbackDurationSec) * 1000
		if f, err := os.Open(mediaPath); err == nil {
			if top, err := readBoxes(f, 0, st.Size()); err == nil {
				if moov, ok := findBox(top, "moov"); ok {
					if mDur := parseMVHDDurationMs(f, moov); mDur > 0 {
						durMs = mDur
					}
				}
			}
			f.Close()
		}
		return ExtractedAudio{
			Path:        mediaPath,
			Format:      "mp4",
			SizeBytes:   st.Size(),
			DurationMs:  durMs,
			DurationSec: float64(durMs) / 1000.0,
			SHA256:      sha,
			Extracted:   false,
			SourceBytes: st.Size(),
		}, nil
	}
	return ExtractedAudio{}, errors.New("当前视频不是标准 AAC 编码且体积超过 24 MB，无法直接提取音轨")
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
