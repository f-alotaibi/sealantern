package stream

import (
	"bufio"
	"bytes"
	"errors"
	"math"
	"testing"
	"uuid"

	"github.com/f-alotaibi/sealantern/minecraft/world"
	"github.com/f-alotaibi/sealantern/minecraft/world/metadata"
	"github.com/f-alotaibi/sealantern/pkg/nbt"
)

func reader(b []byte) *ProtocolReader {
	return &ProtocolReader{Reader: bufio.NewReader(bytes.NewReader(b))}
}

// Test vectors from the protocol spec's VarInt table.
var varInts = []struct {
	v   int
	enc []byte
}{
	{0, []byte{0x00}},
	{1, []byte{0x01}},
	{127, []byte{0x7f}},
	{128, []byte{0x80, 0x01}},
	{255, []byte{0xff, 0x01}},
	{25565, []byte{0xdd, 0xc7, 0x01}},
	{2097151, []byte{0xff, 0xff, 0x7f}},
	{math.MaxInt32, []byte{0xff, 0xff, 0xff, 0xff, 0x07}},
	{-1, []byte{0xff, 0xff, 0xff, 0xff, 0x0f}},
	{math.MinInt32, []byte{0x80, 0x80, 0x80, 0x80, 0x08}},
}

func TestWriteVarInt(t *testing.T) {
	for _, tc := range varInts {
		var w ProtocolWriter
		if err := w.WriteVarInt(tc.v); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(w.Bytes(), tc.enc) {
			t.Errorf("WriteVarInt(%d) = % x, want % x", tc.v, w.Bytes(), tc.enc)
		}
	}
}

func TestReadVarInt(t *testing.T) {
	for _, tc := range varInts {
		got, err := reader(tc.enc).ReadVarInt()
		if err != nil || got != tc.v {
			t.Errorf("ReadVarInt(% x) = %d, %v; want %d", tc.enc, got, err, tc.v)
		}
	}
	if _, err := reader([]byte{0x80, 0x80, 0x80, 0x80, 0x80, 0x01}).ReadVarInt(); err == nil {
		t.Error("expected error for 6-byte VarInt")
	}
}

func TestRoundTrip(t *testing.T) {
	var w ProtocolWriter
	id := uuid.MustParse("069a79f4-44e9-4726-a5be-fca90e38aaf5")
	pos := world.BlockPosition{X: -1, Y: 64, Z: 300}
	must(t, w.WriteString("héllo"))
	must(t, w.WriteBool(true))
	must(t, w.WriteUInt16(0xbeef))
	must(t, w.WriteUInt32(0xdeadbeef))
	must(t, w.WriteUInt64(math.MaxUint64))
	must(t, w.WriteFloat32(1.5))
	must(t, w.WriteFloat64(-2.25))
	must(t, w.WriteUUID(id))
	must(t, w.WriteBlockPosition(pos))

	r := reader(w.Bytes())
	if s, err := r.ReadString(); err != nil || s != "héllo" {
		t.Errorf("string: %q %v", s, err)
	}
	if b, err := r.ReadBool(); err != nil || !b {
		t.Errorf("bool: %v %v", b, err)
	}
	if v, err := r.ReadUInt16(); err != nil || v != 0xbeef {
		t.Errorf("uint16: %x %v", v, err)
	}
	if v, err := r.ReadUInt32(); err != nil || v != 0xdeadbeef {
		t.Errorf("uint32: %x %v", v, err)
	}
	if v, err := r.ReadUInt64(); err != nil || v != math.MaxUint64 {
		t.Errorf("uint64: %x %v", v, err)
	}
	if v, err := r.ReadFloat32(); err != nil || v != 1.5 {
		t.Errorf("float32: %v %v", v, err)
	}
	if v, err := r.ReadFloat64(); err != nil || v != -2.25 {
		t.Errorf("float64: %v %v", v, err)
	}
	if v, err := r.ReadUUID(); err != nil || v != id {
		t.Errorf("uuid: %v %v", v, err)
	}
	if v, err := r.ReadBlockPosition(); err != nil || v != pos {
		t.Errorf("block position: %+v %v, want %+v", v, err, pos)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestBlockPositionSignExtension(t *testing.T) {
	for _, pos := range []world.BlockPosition{
		{X: -1, Y: -1, Z: -1},
		{X: -33554432, Y: -2048, Z: 33554431},
		{X: 100, Y: 255, Z: -100},
	} {
		var w ProtocolWriter
		must(t, w.WriteBlockPosition(pos))
		got, err := reader(w.Bytes()).ReadBlockPosition()
		if err != nil || got != pos {
			t.Errorf("round trip %+v = %+v, %v", pos, got, err)
		}
	}
}

// Item NBT comes from clients, so it must be decoded with a memory budget:
// a list of empty compounds is 1 byte each on the wire but a map each in memory.
func TestReadNBTCompoundIsBudgeted(t *testing.T) {
	n := 1 << 20
	in := []byte{byte(nbt.TypeCompound), 0, 0, byte(nbt.TypeList), 0, 1, 'l', byte(nbt.TypeCompound),
		byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)}
	in = append(in, make([]byte, n)...) // n empty compounds (TAG_End each)
	in = append(in, 0)
	if _, err := reader(in).ReadNBTCompound(); !errors.Is(err, nbt.ErrTooLarge) {
		t.Fatalf("got %v, want nbt.ErrTooLarge", err)
	}
}

func TestWriterHelpersDoNotAllocate(t *testing.T) {
	var w ProtocolWriter
	w.Grow(1024)
	allocs := testing.AllocsPerRun(100, func() {
		w.Reset()
		w.WriteUInt16(1)
		w.WriteUInt32(2)
		w.WriteUInt64(3)
		w.WriteInt16(-4)
		w.WriteInt32(-5)
		w.WriteFloat32(1.5)
		w.WriteFloat64(2.5)
		w.WriteLittleEndianUInt16(6)
		w.WriteVarInt(300)
	})
	if allocs != 0 {
		t.Errorf("writer helpers allocate %.0f times per run, want 0", allocs)
	}
}

// In 1.8, metadata type 3 (Float) is a 4-byte float; writing 8 bytes
// corrupts every entry after it.
func TestWriteMetadataFloatIsFourBytes(t *testing.T) {
	for _, v := range []any{float32(20), float64(20)} {
		var w ProtocolWriter
		must(t, w.WriteMetadata(metadata.MetadataMap{metadata.MetadataHealth: v}))
		want := []byte{3<<5 | 6, 0x41, 0xa0, 0x00, 0x00, 0x7f} // header, 20.0f, end
		if !bytes.Equal(w.Bytes(), want) {
			t.Errorf("%T: got % x, want % x", v, w.Bytes(), want)
		}
	}
}

// Types the writer doesn't implement yet must fail instead of writing an
// entry header with no data, which corrupts the rest of the packet.
func TestWriteMetadataUnsupportedTypeFails(t *testing.T) {
	idx := metadata.MetadataIndex{Index: 2, Type: metadata.MetadataTypeEulerAngle}
	var w ProtocolWriter
	if err := w.WriteMetadata(metadata.MetadataMap{idx: [3]float32{}}); err == nil {
		t.Errorf("unsupported metadata type written as % x", w.Bytes())
	}
}
