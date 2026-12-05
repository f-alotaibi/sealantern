package stream

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"runtime"
	"testing"
)

func varint(v int) []byte {
	var w ProtocolWriter
	w.WriteVarInt(v)
	return w.Bytes()
}

func frameReader(parts ...[]byte) *bufio.Reader {
	return bufio.NewReader(bytes.NewReader(bytes.Join(parts, nil)))
}

func zlibBytes(t *testing.T, b []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zlib.NewWriter(&buf)
	zw.Write(b)
	zw.Close()
	return buf.Bytes()
}

func TestReadFrameUncompressed(t *testing.T) {
	body := []byte{0x00, 0xaa, 0xbb}
	got, err := ReadFrame(frameReader(varint(len(body)), body), false, 0)
	if err != nil || !bytes.Equal(got, body) {
		t.Fatalf("got % x, %v; want % x", got, err, body)
	}
}

func TestReadFrameRejectsBadLength(t *testing.T) {
	for name, length := range map[string]int{
		"negative": -1,
		"zero":     0,
		"too big":  MaxPacketLength + 1,
		"2 GiB":    1<<31 - 1,
	} {
		if _, err := ReadFrame(frameReader(varint(length)), false, 0); err == nil {
			t.Errorf("%s: expected error for length %d", name, length)
		}
	}
}

func TestReadFrameTruncated(t *testing.T) {
	if _, err := ReadFrame(frameReader(varint(10), []byte{1, 2, 3}), false, 0); err == nil {
		t.Fatal("expected error for truncated frame")
	}
}

func TestReadFrameCompressed(t *testing.T) {
	small := []byte{0x01, 0x02}
	got, err := ReadFrame(frameReader(varint(1+len(small)), varint(0), small), true, 256)
	if err != nil || !bytes.Equal(got, small) {
		t.Fatalf("below threshold: got % x, %v", got, err)
	}

	big := bytes.Repeat([]byte{0x42}, 300)
	z := zlibBytes(t, big)
	dl := varint(len(big))
	got, err = ReadFrame(frameReader(varint(len(dl)+len(z)), dl, z), true, 256)
	if err != nil || !bytes.Equal(got, big) {
		t.Fatalf("compressed: got %d bytes, %v", len(got), err)
	}
}

func TestReadFrameCompressedRejects(t *testing.T) {
	big := bytes.Repeat([]byte{0x42}, 300)
	z := zlibBytes(t, big)
	frame := func(dataLength int, payload []byte) *bufio.Reader {
		dl := varint(dataLength)
		return frameReader(varint(len(dl)+len(payload)), dl, payload)
	}
	cases := map[string]*bufio.Reader{
		"declared size too big":    frame(MaxDataLength+1, z),
		"declared size negative":   frame(-1, z),
		"declared size wrong":      frame(len(big)+5, z),
		"declared below threshold": frame(10, zlibBytes(t, big[:10])),
		"not zlib":                 frame(len(big), bytes.Repeat([]byte{0xff}, 20)),
		"bomb past declared size":  frame(300, zlibBytes(t, make([]byte, 1<<20))),
	}
	for name, r := range cases {
		if _, err := ReadFrame(r, true, 256); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}

func TestDecodeVarIntFromByteReader(t *testing.T) {
	for _, tc := range varInts {
		got, err := DecodeVarInt(bytes.NewReader(tc.enc))
		if err != nil || got != tc.v {
			t.Errorf("DecodeVarInt(% x) = %d, %v; want %d", tc.enc, got, err, tc.v)
		}
	}
}

func TestReadStringRejectsBadLengths(t *testing.T) {
	for _, n := range []int{-1, MaxStringBytes + 1, 1<<31 - 1} {
		if _, err := reader(varint(n)).ReadString(); err == nil {
			t.Errorf("ReadString with length %d: expected error", n)
		}
	}
}

func TestReadByteArray(t *testing.T) {
	if _, err := reader([]byte{1, 2, 3}).ReadByteArray(5); err == nil {
		t.Error("short input: expected error")
	}
	if _, err := reader(nil).ReadByteArray(-1); err == nil {
		t.Error("negative length: expected error")
	}
	got, err := reader([]byte{1, 2, 3}).ReadByteArray(3)
	if err != nil || !bytes.Equal(got, []byte{1, 2, 3}) {
		t.Errorf("got % x, %v", got, err)
	}
}

func TestVarIntSize(t *testing.T) {
	for _, tc := range varInts {
		if got := VarIntSize(tc.v); got != len(tc.enc) {
			t.Errorf("VarIntSize(%d) = %d, want %d", tc.v, got, len(tc.enc))
		}
	}
}

// Decompressing with a fresh zlib reader per frame costs tens of KiB; a
// FrameReader reuses its decompressor and buffers.
func TestFrameReaderReusesBuffers(t *testing.T) {
	big := bytes.Repeat([]byte{0x42}, 300)
	z := zlibBytes(t, big)
	dl := varint(len(big))
	frame := bytes.Join([][]byte{varint(len(dl) + len(z)), dl, z}, nil)

	var fr FrameReader
	src := bytes.NewReader(nil)
	br := bufio.NewReader(src)
	read := func() {
		src.Reset(frame)
		br.Reset(src)
		body, err := fr.Read(br, true, 256)
		if err != nil || !bytes.Equal(body, big) {
			t.Fatalf("got %d bytes, %v", len(body), err)
		}
	}
	for range 10 {
		read() // warm up
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for range 100 {
		read()
	}
	runtime.ReadMemStats(&after)
	if per := (after.TotalAlloc - before.TotalAlloc) / 100; per > 8<<10 {
		t.Errorf("%d bytes allocated per compressed frame, want under 8 KiB", per)
	}
}
