package nbt

import (
	"bytes"
	"errors"
	"reflect"
	"testing"
)

// helloWorld is the canonical "hello world" example from the NBT spec.
var helloWorld = []byte{
	0x0a, 0x00, 0x0b, 'h', 'e', 'l', 'l', 'o', ' ', 'w', 'o', 'r', 'l', 'd',
	0x08, 0x00, 0x04, 'n', 'a', 'm', 'e',
	0x00, 0x09, 'B', 'a', 'n', 'a', 'n', 'r', 'a', 'm', 'a',
	0x00,
}

func TestReadHelloWorld(t *testing.T) {
	name, tag, err := Read(bytes.NewReader(helloWorld))
	if err != nil {
		t.Fatal(err)
	}
	if name != "hello world" {
		t.Errorf("name = %q", name)
	}
	want := Compound{"name": String("Bananrama")}
	if !reflect.DeepEqual(tag, want) {
		t.Errorf("tag = %#v, want %#v", tag, want)
	}
}

func TestWriteHelloWorld(t *testing.T) {
	var buf bytes.Buffer
	if err := Write(&buf, "hello world", Compound{"name": String("Bananrama")}); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(buf.Bytes(), helloWorld) {
		t.Errorf("got % x\nwant % x", buf.Bytes(), helloWorld)
	}
}

func TestRoundTrip(t *testing.T) {
	in := Compound{
		"byte":   Byte(-1),
		"short":  Short(-300),
		"int":    Int(-70000),
		"long":   Long(-1 << 40),
		"float":  Float(1.5),
		"double": Double(-2.25),
		"bytes":  ByteArray{-1, 0, 1},
		"ints":   IntArray{-1, 0, 1 << 30},
		"longs":  LongArray{-1, 0, 1 << 60},
		"str":    String("héllo"),
		"empty":  List{},
		"lore":   List{String("a"), String("b")},
		"nested": Compound{"list": List{Compound{"x": Int(1)}, Compound{}}},
	}
	for _, compressed := range []bool{false, true} {
		var buf bytes.Buffer
		var err error
		if compressed {
			err = WriteCompressed(&buf, "root", in)
		} else {
			err = Write(&buf, "root", in)
		}
		if err != nil {
			t.Fatal(err)
		}
		var name string
		var out Tag
		if compressed {
			name, out, err = ReadCompressed(&buf)
		} else {
			name, out, err = Read(&buf)
		}
		if err != nil {
			t.Fatal(err)
		}
		if name != "root" || !reflect.DeepEqual(out, in) {
			t.Errorf("compressed=%v: got %q %#v", compressed, name, out)
		}
	}
}

// An item slot without NBT is a single TAG_End byte on the wire.
func TestNilRoot(t *testing.T) {
	var buf bytes.Buffer
	if err := Write(&buf, "", nil); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(buf.Bytes(), []byte{0}) {
		t.Fatalf("got % x", buf.Bytes())
	}
	_, tag, err := Read(&buf)
	if err != nil || tag != nil {
		t.Fatalf("got %v, %v", tag, err)
	}
}

func TestMixedListRejected(t *testing.T) {
	err := Write(&bytes.Buffer{}, "", Compound{"l": List{Int(1), String("x")}})
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestHostileInput(t *testing.T) {
	cases := map[string][]byte{
		// Int array claiming 0x00ffffff elements with no data.
		"huge array": {0x0b, 0x00, 0x00, 0x00, 0xff, 0xff, 0xff},
		// Byte array with a negative length.
		"negative":  {0x07, 0x00, 0x00, 0xff, 0xff, 0xff, 0xff},
		"truncated": helloWorld[:len(helloWorld)-3],
		"bad type":  {0x0a, 0x00, 0x00, 0x42, 0x00, 0x00},
	}
	for name, in := range cases {
		if _, _, err := Read(bytes.NewReader(in)); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}

	// Deeply nested lists of lists.
	var deep bytes.Buffer
	deep.Write([]byte{0x09, 0x00, 0x00})
	for range maxDepth + 1 {
		deep.Write([]byte{0x09, 0x00, 0x00, 0x00, 0x01})
	}
	if _, _, err := Read(&deep); !errors.Is(err, ErrTooDeep) {
		t.Errorf("deep: got %v, want ErrTooDeep", err)
	}
}
