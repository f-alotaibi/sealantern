package stream

import (
	"bytes"
	"compress/zlib"
	"errors"
	"fmt"
	"io"
)

// Limits on what a client may send, matching the vanilla 1.8 server.
const (
	// MaxPacketLength is the largest frame: the largest 3-byte VarInt.
	MaxPacketLength = 1<<21 - 1
	// MaxDataLength is the largest decompressed packet.
	MaxDataLength = 1 << 21
	// MaxStringBytes is the longest protocol string: 32767 UTF-16 units,
	// each at most 4 bytes of UTF-8.
	MaxStringBytes = 32767 * 4
	// MaxNBTBytes is the estimated memory one NBT tag from a client may
	// decode into (see nbt.ReadLimited).
	MaxNBTBytes = 2 << 20
)

// DecodeVarInt reads a Minecraft VarInt (at most 5 bytes, 32-bit two's
// complement) from r.
func DecodeVarInt(r io.ByteReader) (int, error) {
	var v uint32
	for n := range 5 {
		b, err := r.ReadByte()
		if err != nil {
			return 0, err
		}
		v |= uint32(b&0x7f) << (7 * n)
		if b&0x80 == 0 {
			return int(int32(v)), nil
		}
	}
	return 0, errors.New("VarInt is too big")
}

// VarIntSize returns how many bytes v takes as a VarInt.
func VarIntSize(v int) int {
	u := uint32(int32(v))
	n := 1
	for u >= 0x80 {
		u >>= 7
		n++
	}
	return n
}

// ReadFrame reads one packet frame from r and returns its body: the packet
// ID followed by the packet data, decompressed if needed. It allocates
// fresh buffers each call; a connection should use a FrameReader.
func ReadFrame(r interface {
	io.Reader
	io.ByteReader
}, compressed bool, threshold int) ([]byte, error) {
	var fr FrameReader
	return fr.Read(r, compressed, threshold)
}

// FrameReader reads packet frames like ReadFrame, but reuses its zlib
// decompressor and buffers across frames. The body it returns is only
// valid until the next Read. Not safe for concurrent use.
type FrameReader struct {
	frame []byte
	data  []byte
	br    bytes.Reader
	zr    io.ReadCloser
	one   [1]byte
}

// maxRetainedFrame is the largest buffer a FrameReader keeps between frames.
const maxRetainedFrame = 64 << 10

// Read reads one frame from r. Every length the client declares is checked
// before anything is allocated, so a frame can never make it allocate more
// than MaxPacketLength+MaxDataLength. compressed reports whether Set
// Compression has been sent; threshold is the value sent with it.
func (fr *FrameReader) Read(r interface {
	io.Reader
	io.ByteReader
}, compressed bool, threshold int) ([]byte, error) {
	length, err := DecodeVarInt(r)
	if err != nil {
		return nil, err
	}
	if length <= 0 || length > MaxPacketLength {
		return nil, fmt.Errorf("bad packet length %d", length)
	}
	frame := buffer(&fr.frame, length)
	if _, err := io.ReadFull(r, frame); err != nil {
		return nil, err
	}
	if !compressed {
		return frame, nil
	}

	fr.br.Reset(frame)
	dataLength, err := DecodeVarInt(&fr.br)
	if err != nil {
		return nil, err
	}
	if dataLength == 0 {
		return frame[len(frame)-fr.br.Len():], nil
	}
	if dataLength < threshold || dataLength > MaxDataLength {
		return nil, fmt.Errorf("bad decompressed length %d (threshold %d)", dataLength, threshold)
	}
	if fr.zr == nil {
		if fr.zr, err = zlib.NewReader(&fr.br); err != nil {
			fr.zr = nil
			return nil, fmt.Errorf("decompress packet: %w", err)
		}
	} else if err := fr.zr.(zlib.Resetter).Reset(&fr.br, nil); err != nil {
		return nil, fmt.Errorf("decompress packet: %w", err)
	}
	data := buffer(&fr.data, dataLength)
	if _, err := io.ReadFull(fr.zr, data); err != nil {
		return nil, fmt.Errorf("decompress packet: %w", err)
	}
	// The stream must end exactly here; this also verifies the checksum.
	if n, err := fr.zr.Read(fr.one[:]); n != 0 || err != io.EOF {
		return nil, errors.New("decompressed packet is larger than declared")
	}
	return data, nil
}

// buffer returns *buf resized to n, reusing its storage when it is big
// enough. Storage above maxRetainedFrame is not kept for the next frame.
func buffer(buf *[]byte, n int) []byte {
	if cap(*buf) < n {
		b := make([]byte, n)
		if n <= maxRetainedFrame {
			*buf = b
		}
		return b
	}
	return (*buf)[:n]
}
