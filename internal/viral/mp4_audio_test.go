package viral

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func buildBox(typ string, body []byte) []byte {
	buf := make([]byte, 8+len(body))
	binary.BigEndian.PutUint32(buf[0:4], uint32(len(buf)))
	copy(buf[4:8], typ)
	copy(buf[8:], body)
	return buf
}

func buildFullBox(typ string, version byte, body []byte) []byte {
	full := make([]byte, 4+len(body))
	full[0] = version
	copy(full[4:], body)
	return buildBox(typ, full)
}

func buildSyntheticAACMP4(t *testing.T, frames [][]byte) []byte {
	t.Helper()
	ftyp := buildBox("ftyp", []byte("isom\x00\x00\x02\x00isommp41"))

	// Build mdat payload after ftyp
	var mdatBody bytes.Buffer
	for _, fr := range frames {
		mdatBody.Write(fr)
	}
	mdat := buildBox("mdat", mdatBody.Bytes())
	chunkOffset := uint32(len(ftyp) + 8) // first byte of mdat payload

	// mdhd (v0): creation(4), mod(4), timescale(4)=44100, duration(4)=len(frames)*1024, lang/pad(4)
	mdhdBody := make([]byte, 20)
	binary.BigEndian.PutUint32(mdhdBody[8:12], 44100)
	binary.BigEndian.PutUint32(mdhdBody[12:16], uint32(len(frames)*1024))
	mdhd := buildFullBox("mdhd", 0, mdhdBody)

	// hdlr: pre_defined(4), handler_type="soun"(4), reserved(12), name(1)
	hdlrBody := make([]byte, 21)
	copy(hdlrBody[4:8], "soun")
	hdlr := buildFullBox("hdlr", 0, hdlrBody)

	// esds with AudioSpecificConfig = 0x12 0x10 (AAC-LC=2, 44100Hz idx=4, stereo=2)
	esdsPayload := []byte{
		0x03, 0x19, 0x00, 0x01, 0x00,
		0x04, 0x11, 0x40, 0x15, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
		0x05, 0x02, 0x12, 0x10,
		0x06, 0x01, 0x02,
	}
	esds := buildFullBox("esds", 0, esdsPayload)
	ase := make([]byte, 28)
	binary.BigEndian.PutUint16(ase[16:18], 2)
	binary.BigEndian.PutUint16(ase[24:26], 44100)
	mp4a := buildBox("mp4a", append(ase, esds...))

	stsdBody := make([]byte, 4)
	binary.BigEndian.PutUint32(stsdBody[0:4], 1)
	stsd := buildFullBox("stsd", 0, append(stsdBody, mp4a...))

	// stts: 1 entry -> count=len(frames), delta=1024
	sttsBody := make([]byte, 12)
	binary.BigEndian.PutUint32(sttsBody[0:4], 1)
	binary.BigEndian.PutUint32(sttsBody[4:8], uint32(len(frames)))
	binary.BigEndian.PutUint32(sttsBody[8:12], 1024)
	stts := buildFullBox("stts", 0, sttsBody)

	// stsc: 1 entry -> firstChunk=1, samplesPerChunk=len(frames), descIdx=1
	stscBody := make([]byte, 16)
	binary.BigEndian.PutUint32(stscBody[0:4], 1)
	binary.BigEndian.PutUint32(stscBody[4:8], 1)
	binary.BigEndian.PutUint32(stscBody[8:12], uint32(len(frames)))
	binary.BigEndian.PutUint32(stscBody[12:16], 1)
	stsc := buildFullBox("stsc", 0, stscBody)

	// stsz: default=0, count=len(frames), sizes...
	stszBody := make([]byte, 8+4*len(frames))
	binary.BigEndian.PutUint32(stszBody[4:8], uint32(len(frames)))
	for i, fr := range frames {
		binary.BigEndian.PutUint32(stszBody[8+i*4:12+i*4], uint32(len(fr)))
	}
	stsz := buildFullBox("stsz", 0, stszBody)

	// stco: 1 chunk at chunkOffset
	stcoBody := make([]byte, 8)
	binary.BigEndian.PutUint32(stcoBody[0:4], 1)
	binary.BigEndian.PutUint32(stcoBody[4:8], chunkOffset)
	stco := buildFullBox("stco", 0, stcoBody)

	stbl := buildBox("stbl", bytes.Join([][]byte{stsd, stts, stsc, stsz, stco}, nil))
	minf := buildBox("minf", stbl)
	mdia := buildBox("mdia", bytes.Join([][]byte{mdhd, hdlr, minf}, nil))
	trak := buildBox("trak", mdia)
	moov := buildBox("moov", trak)

	return bytes.Join([][]byte{ftyp, mdat, moov}, nil)
}

func TestExtractAACFromMP4(t *testing.T) {
	dir := t.TempDir()
	mp4Path := filepath.Join(dir, "sample.mp4")
	outAAC := filepath.Join(dir, "sample.aac")

	// 43 AAC frames at 44.1 kHz (~998 ms)
	frames := make([][]byte, 43)
	for i := range frames {
		fr := make([]byte, 12)
		fr[0] = byte(i + 1)
		frames[i] = fr
	}
	mp4Data := buildSyntheticAACMP4(t, frames)
	if err := os.WriteFile(mp4Path, mp4Data, 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := ExtractAACFromMP4(mp4Path, outAAC)
	if err != nil {
		t.Fatalf("ExtractAACFromMP4 failed: %v", err)
	}
	if !res.Extracted || res.Format != "aac" {
		t.Fatalf("unexpected extraction metadata: %+v", res)
	}
	wantBytes := int64(43 * (7 + 12))
	if res.SizeBytes != wantBytes {
		t.Fatalf("size mismatch: got %d want %d", res.SizeBytes, wantBytes)
	}
	if res.DurationMs < 950 || res.DurationMs > 1050 {
		t.Fatalf("duration mismatch: got %d ms", res.DurationMs)
	}
	if len(res.SHA256) != 64 {
		t.Fatalf("invalid sha256: %q", res.SHA256)
	}

	// Verify ADTS syncwords and payload round-trip
	raw, err := os.ReadFile(outAAC)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) != int(wantBytes) {
		t.Fatalf("aac file length %d != %d", len(raw), wantBytes)
	}
	for i := 0; i < 43; i++ {
		off := i * 19
		if raw[off] != 0xFF || (raw[off+1]&0xF6) != 0xF0 {
			t.Fatalf("frame %d missing ADTS syncword: %02x %02x", i, raw[off], raw[off+1])
		}
		if raw[off+7] != byte(i+1) {
			t.Fatalf("frame %d payload mismatch: got %d want %d", i, raw[off+7], i+1)
		}
	}
}
