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
// ID followed by the packet data, decompressed if needed. Every length the
// client declares is checked before anything is allocated, so a frame can
// never make the server allocate more than MaxPacketLength+MaxDataLength.
//
// compressed reports whether Set Compression has been sent; threshold is
// the value that was sent with it.
func ReadFrame(r interface {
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
	frame := make([]byte, length)
	if _, err := io.ReadFull(r, frame); err != nil {
		return nil, err
	}
	if !compressed {
		return frame, nil
	}

	br := bytes.NewReader(frame)
	dataLength, err := DecodeVarInt(br)
	if err != nil {
		return nil, err
	}
	if dataLength == 0 {
		return frame[len(frame)-br.Len():], nil
	}
	if dataLength < threshold || dataLength > MaxDataLength {
		return nil, fmt.Errorf("bad decompressed length %d (threshold %d)", dataLength, threshold)
	}
	zr, err := zlib.NewReader(br)
	if err != nil {
		return nil, fmt.Errorf("decompress packet: %w", err)
	}
	defer zr.Close()
	data := make([]byte, dataLength)
	if _, err := io.ReadFull(zr, data); err != nil {
		return nil, fmt.Errorf("decompress packet: %w", err)
	}
	// The stream must end exactly here; this also verifies the checksum.
	if n, err := zr.Read(make([]byte, 1)); n != 0 || err != io.EOF {
		return nil, errors.New("decompressed packet is larger than declared")
	}
	return data, nil
}
