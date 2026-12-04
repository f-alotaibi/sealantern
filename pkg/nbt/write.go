package nbt

import (
	"bufio"
	"compress/gzip"
	"encoding/binary"
	"fmt"
	"io"
	"math"
)

// Write writes tag to w as a named tag, uncompressed. A nil tag is
// written as a single TAG_End byte.
func Write(w io.Writer, name string, tag Tag) error {
	bw := bufio.NewWriter(w)
	e := encoder{w: bw}
	if tag == nil {
		e.u8(byte(TypeEnd))
	} else {
		e.u8(byte(tag.Type()))
		e.str(name)
		e.payload(tag)
	}
	if e.err != nil {
		return e.err
	}
	return bw.Flush()
}

// WriteCompressed writes tag to w as a gzip-compressed named tag.
func WriteCompressed(w io.Writer, name string, tag Tag) error {
	zw := gzip.NewWriter(w)
	if err := Write(zw, name, tag); err != nil {
		zw.Close()
		return err
	}
	return zw.Close()
}

type encoder struct {
	w   *bufio.Writer
	buf [8]byte
	err error
}

func (e *encoder) write(b []byte) {
	if e.err == nil {
		_, e.err = e.w.Write(b)
	}
}

func (e *encoder) u8(v byte) {
	if e.err == nil {
		e.err = e.w.WriteByte(v)
	}
}

func (e *encoder) u16(v uint16) {
	binary.BigEndian.PutUint16(e.buf[:2], v)
	e.write(e.buf[:2])
}

func (e *encoder) u32(v uint32) {
	binary.BigEndian.PutUint32(e.buf[:4], v)
	e.write(e.buf[:4])
}

func (e *encoder) u64(v uint64) {
	binary.BigEndian.PutUint64(e.buf[:8], v)
	e.write(e.buf[:8])
}

func (e *encoder) length(n int) {
	if n > math.MaxInt32 {
		e.fail(fmt.Errorf("nbt: length %d too large", n))
		return
	}
	e.u32(uint32(n))
}

func (e *encoder) str(s string) {
	if len(s) > math.MaxUint16 {
		e.fail(fmt.Errorf("nbt: string of %d bytes too long", len(s)))
		return
	}
	e.u16(uint16(len(s)))
	if e.err == nil {
		_, e.err = e.w.WriteString(s)
	}
}

func (e *encoder) fail(err error) {
	if e.err == nil {
		e.err = err
	}
}

func (e *encoder) payload(tag Tag) {
	switch v := tag.(type) {
	case Byte:
		e.u8(byte(v))
	case Short:
		e.u16(uint16(v))
	case Int:
		e.u32(uint32(v))
	case Long:
		e.u64(uint64(v))
	case Float:
		e.u32(math.Float32bits(float32(v)))
	case Double:
		e.u64(math.Float64bits(float64(v)))
	case String:
		e.str(string(v))
	case ByteArray:
		e.length(len(v))
		for _, b := range v {
			e.u8(byte(b))
		}
	case IntArray:
		e.length(len(v))
		for _, x := range v {
			e.u32(uint32(x))
		}
	case LongArray:
		e.length(len(v))
		for _, x := range v {
			e.u64(uint64(x))
		}
	case List:
		et, err := v.elemType()
		if err != nil {
			e.fail(err)
			return
		}
		e.u8(byte(et))
		e.length(len(v))
		for _, x := range v {
			e.payload(x)
		}
	case Compound:
		for name, x := range v {
			if x == nil {
				e.fail(fmt.Errorf("nbt: nil tag for key %q", name))
				return
			}
			e.u8(byte(x.Type()))
			e.str(name)
			e.payload(x)
		}
		e.u8(byte(TypeEnd))
	default:
		e.fail(fmt.Errorf("nbt: unsupported tag %T", tag))
	}
}
