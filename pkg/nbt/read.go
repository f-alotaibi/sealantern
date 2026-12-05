package nbt

import (
	"compress/gzip"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
)

// Limits that keep malformed or hostile input from exhausting memory or stack.
const (
	maxDepth    = 512
	maxElements = 1 << 24 // per array or list
)

var (
	ErrTooDeep  = errors.New("nbt: nesting too deep")
	ErrTooLarge = errors.New("nbt: length too large")
)

// Read reads one named tag (uncompressed) from r. A root TAG_End is
// returned as a nil Tag with no error. Use ReadLimited for untrusted input.
func Read(r io.Reader) (name string, tag Tag, err error) {
	return ReadLimited(r, math.MaxInt64)
}

// ReadLimited is Read with a memory budget: every tag is charged an
// estimate of the memory it will take before it is allocated, and decoding
// stops with ErrTooLarge once budget bytes are used. This bounds memory for
// untrusted input, where a tag can be far bigger in memory than on the
// wire (an empty compound is 1 byte but allocates a map). Vanilla charges
// network NBT the same way.
func ReadLimited(r io.Reader, budget int64) (name string, tag Tag, err error) {
	d := decoder{r: r, budget: budget}
	t, err := d.u8()
	if err != nil {
		return "", nil, err
	}
	if Type(t) == TypeEnd {
		return "", nil, nil
	}
	if name, err = d.str(); err != nil {
		return "", nil, err
	}
	tag, err = d.payload(Type(t), 0)
	return name, tag, err
}

// ReadCompressed reads one gzip-compressed named tag from r.
func ReadCompressed(r io.Reader) (name string, tag Tag, err error) {
	zr, err := gzip.NewReader(r)
	if err != nil {
		return "", nil, err
	}
	defer zr.Close()
	return Read(zr)
}

type decoder struct {
	r      io.Reader
	buf    [8]byte
	budget int64 // estimated bytes still allowed
}

// Estimated memory costs, rounded up from what the Go runtime allocates.
const (
	costTag      = 32 // interface slot and boxed value
	costCompound = 64 // map header
	costEntry    = 48 // map entry: key header and value
	costElement  = 32 // list slot, with room for slice growth
)

func (d *decoder) charge(n int64) error {
	if n > d.budget {
		d.budget = 0
		return ErrTooLarge
	}
	d.budget -= n
	return nil
}

func (d *decoder) read(n int) ([]byte, error) {
	b := d.buf[:n]
	_, err := io.ReadFull(d.r, b)
	return b, err
}

func (d *decoder) u8() (byte, error) {
	b, err := d.read(1)
	if err != nil {
		return 0, err
	}
	return b[0], nil
}

func (d *decoder) u16() (uint16, error) {
	b, err := d.read(2)
	if err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint16(b), nil
}

func (d *decoder) u32() (uint32, error) {
	b, err := d.read(4)
	if err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint32(b), nil
}

func (d *decoder) u64() (uint64, error) {
	b, err := d.read(8)
	if err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint64(b), nil
}

// length reads a signed 32-bit length prefix.
func (d *decoder) length() (int, error) {
	n, err := d.u32()
	if err != nil {
		return 0, err
	}
	if int32(n) < 0 {
		return 0, fmt.Errorf("nbt: negative length %d", int32(n))
	}
	if n > maxElements {
		return 0, ErrTooLarge
	}
	return int(n), nil
}

// bytes reads exactly n bytes without trusting n for the allocation size.
func (d *decoder) bytes(n int) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(d.r, int64(n)))
	if err != nil {
		return nil, err
	}
	if len(b) != n {
		return nil, io.ErrUnexpectedEOF
	}
	return b, nil
}

func (d *decoder) str() (string, error) {
	n, err := d.u16()
	if err != nil {
		return "", err
	}
	if err := d.charge(int64(n)); err != nil {
		return "", err
	}
	b, err := d.bytes(int(n))
	return string(b), err
}

func (d *decoder) payload(t Type, depth int) (Tag, error) {
	if err := d.charge(costTag); err != nil {
		return nil, err
	}
	switch t {
	case TypeByte:
		v, err := d.u8()
		return Byte(int8(v)), err
	case TypeShort:
		v, err := d.u16()
		return Short(int16(v)), err
	case TypeInt:
		v, err := d.u32()
		return Int(int32(v)), err
	case TypeLong:
		v, err := d.u64()
		return Long(int64(v)), err
	case TypeFloat:
		v, err := d.u32()
		return Float(math.Float32frombits(v)), err
	case TypeDouble:
		v, err := d.u64()
		return Double(math.Float64frombits(v)), err
	case TypeString:
		s, err := d.str()
		return String(s), err
	case TypeByteArray:
		n, err := d.length()
		if err != nil {
			return nil, err
		}
		if err := d.charge(2 * int64(n)); err != nil {
			return nil, err
		}
		b, err := d.bytes(n)
		if err != nil {
			return nil, err
		}
		out := make(ByteArray, n)
		for i, v := range b {
			out[i] = int8(v)
		}
		return out, nil
	case TypeIntArray:
		n, err := d.length()
		if err != nil {
			return nil, err
		}
		if err := d.charge(2 * 4 * int64(n)); err != nil {
			return nil, err
		}
		b, err := d.bytes(n * 4)
		if err != nil {
			return nil, err
		}
		out := make(IntArray, n)
		for i := range out {
			out[i] = int32(binary.BigEndian.Uint32(b[i*4:]))
		}
		return out, nil
	case TypeLongArray:
		n, err := d.length()
		if err != nil {
			return nil, err
		}
		if err := d.charge(2 * 8 * int64(n)); err != nil {
			return nil, err
		}
		b, err := d.bytes(n * 8)
		if err != nil {
			return nil, err
		}
		out := make(LongArray, n)
		for i := range out {
			out[i] = int64(binary.BigEndian.Uint64(b[i*8:]))
		}
		return out, nil
	case TypeList:
		if depth >= maxDepth {
			return nil, ErrTooDeep
		}
		et, err := d.u8()
		if err != nil {
			return nil, err
		}
		n, err := d.length()
		if err != nil {
			return nil, err
		}
		if Type(et) == TypeEnd {
			if n != 0 {
				return nil, errors.New("nbt: non-empty list of End")
			}
			return List{}, nil
		}
		out := make(List, 0, min(n, 1024))
		for range n {
			if err := d.charge(costElement); err != nil {
				return nil, err
			}
			e, err := d.payload(Type(et), depth+1)
			if err != nil {
				return nil, err
			}
			out = append(out, e)
		}
		return out, nil
	case TypeCompound:
		if depth >= maxDepth {
			return nil, ErrTooDeep
		}
		if err := d.charge(costCompound); err != nil {
			return nil, err
		}
		out := Compound{}
		for {
			et, err := d.u8()
			if err != nil {
				return nil, err
			}
			if Type(et) == TypeEnd {
				return out, nil
			}
			if err := d.charge(costEntry); err != nil {
				return nil, err
			}
			name, err := d.str()
			if err != nil {
				return nil, err
			}
			e, err := d.payload(Type(et), depth+1)
			if err != nil {
				return nil, err
			}
			out[name] = e
		}
	default:
		return nil, fmt.Errorf("nbt: unknown tag type %d", byte(t))
	}
}
