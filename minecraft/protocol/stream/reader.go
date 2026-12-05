package stream

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"uuid"

	"github.com/f-alotaibi/sealantern/minecraft/world"
	"github.com/f-alotaibi/sealantern/pkg/component"
	"github.com/f-alotaibi/sealantern/pkg/material"
	"github.com/f-alotaibi/sealantern/pkg/nbt"
	"github.com/f-alotaibi/sealantern/pkg/slot"
)

type ProtocolReader struct {
	*bufio.Reader
	Buffer [16]byte
}

// ReadVarInt reads a Minecraft VarInt: a 32-bit two's complement integer
// encoded in at most 5 bytes, 7 bits per byte, least significant group first.
func (r *ProtocolReader) ReadVarInt() (i int, err error) {
	return DecodeVarInt(r)
}

func (r *ProtocolReader) ReadBool() (b bool, err error) {
	data, err := r.ReadByte()
	if err != nil {
		return false, err
	}
	return data == 0x01, nil
}

func (r *ProtocolReader) ReadUInt8() (i uint8, err error) {
	v, err := r.ReadByte()
	if err != nil {
		return 0, err
	}
	return v, nil
}

func (r *ProtocolReader) ReadUInt16() (i uint16, err error) {
	buff := r.Buffer[:2]
	_, err = io.ReadFull(r, buff)
	if err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint16(buff), nil
}

func (r *ProtocolReader) ReadUInt32() (i uint32, err error) {
	buff := r.Buffer[:4]
	_, err = io.ReadFull(r, buff)
	if err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint32(buff), nil
}

func (r *ProtocolReader) ReadUInt64() (i uint64, err error) {
	buff := r.Buffer[:8]
	_, err = io.ReadFull(r, buff)
	if err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint64(buff), nil
}

func (r *ProtocolReader) ReadBlockPosition() (i world.BlockPosition, err error) {
	val, err := r.ReadUInt64()
	if err != nil {
		return world.BlockPosition{}, err
	}
	pos := world.BlockPosition{}
	// X and Z are signed 26-bit, Y is signed 12-bit; shift as int64 to sign-extend.
	v := int64(val)
	pos.X = int(v >> 38)
	pos.Y = int(v << 26 >> 52)
	pos.Z = int(v << 38 >> 38)
	return pos, nil
}

func (r *ProtocolReader) ReadFloat32() (i float32, err error) {
	buff := r.Buffer[:4]
	_, err = io.ReadFull(r, buff)
	if err != nil {
		return 0, err
	}
	return math.Float32frombits(binary.BigEndian.Uint32(buff)), nil
}

func (r *ProtocolReader) ReadFloat64() (i float64, err error) {
	buff := r.Buffer[:8]
	_, err = io.ReadFull(r, buff)
	if err != nil {
		return 0, err
	}
	return math.Float64frombits(binary.BigEndian.Uint64(buff)), nil
}

func (r *ProtocolReader) ReadString() (s string, err error) {
	length, err := r.ReadVarInt()
	if err != nil {
		return "", err
	}
	if length < 0 || length > MaxStringBytes {
		return "", fmt.Errorf("bad string length %d", length)
	}
	buffer := make([]byte, length)
	_, err = io.ReadFull(r, buffer)
	if err != nil {
		return "", err
	}
	return string(buffer), nil
}

// ReadByteArray reads exactly length bytes. Callers must bound length;
// within a frame it is at most MaxDataLength.
func (r *ProtocolReader) ReadByteArray(length int) (data []byte, err error) {
	if length < 0 || length > MaxDataLength {
		return nil, fmt.Errorf("bad byte array length %d", length)
	}
	data = make([]byte, length)
	if _, err = io.ReadFull(r, data); err != nil {
		return nil, err
	}
	return data, nil
}

func (r *ProtocolReader) ReadNBTCompound() (tag nbt.Compound, err error) {
	_, nbtTag, err := nbt.ReadLimited(r, MaxNBTBytes)
	if err != nil || nbtTag == nil {
		return nil, err
	}
	tag, ok := nbtTag.(nbt.Compound)
	if !ok {
		return nil, fmt.Errorf("expected NBT compound, got %v", nbtTag.Type())
	}
	return tag, nil
}

func (r *ProtocolReader) ReadSlotItem() (slotItem slot.SlotItem, err error) {
	itemID, err := r.ReadUInt16()
	if err != nil {
		return slot.SlotItem{}, err
	}
	if int16(itemID) == -1 {
		return slot.SlotItem{}, err
	}
	amount, err := r.ReadByte()
	if err != nil {
		return slot.SlotItem{}, err
	}
	durability, err := r.ReadUInt16()
	if err != nil {
		return slot.SlotItem{}, err
	}
	compoundTag, err := r.ReadNBTCompound()
	if err != nil {
		return slot.SlotItem{}, err
	}
	slotItem = slot.SlotItem{
		Material:   material.FindMaterialByID(itemID),
		Amount:     amount,
		Durability: durability,
		NBT:        compoundTag,
	}
	return slotItem, err
}

func (r *ProtocolReader) ReadUUID() (uid uuid.UUID, err error) {
	uuidArray, err := r.ReadByteArray(16)
	if err != nil {
		return uuid.Nil(), err
	}
	if len(uuidArray) != len(uid) {
		return uuid.Nil(), fmt.Errorf("invalid UUID length %d", len(uuidArray))
	}
	copy(uid[:], uuidArray)
	return uid, nil
}

func (r *ProtocolReader) ReadChatComponent() (chat *component.ChatComponent, err error) {
	componentJSON, err := r.ReadString()
	if err != nil {
		return nil, err
	}
	err = json.Unmarshal([]byte(componentJSON), chat)
	if err != nil {
		return nil, err
	}
	return chat, err
}
