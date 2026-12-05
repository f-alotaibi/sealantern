package stream

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"uuid"

	"github.com/f-alotaibi/sealantern/minecraft/world"
	"github.com/f-alotaibi/sealantern/minecraft/world/metadata"
	"github.com/f-alotaibi/sealantern/pkg/component"
	"github.com/f-alotaibi/sealantern/pkg/nbt"
	"github.com/f-alotaibi/sealantern/pkg/slot"
)

type ProtocolWriter struct {
	bytes.Buffer
}

// WriteVarInt writes i as a Minecraft VarInt. i is truncated to 32 bits,
// so negative values take the full 5 bytes.
func (w *ProtocolWriter) WriteVarInt(i int) (err error) {
	v := uint32(int32(i))
	for v >= 0x80 {
		w.WriteByte(byte(v) | 0x80)
		v >>= 7
	}
	return w.WriteByte(byte(v))
}

func (w *ProtocolWriter) WriteBool(b bool) (err error) {
	if b {
		err = w.WriteByte(0x01)
	} else {
		err = w.WriteByte(0x00)
	}
	return
}

func (w *ProtocolWriter) WriteUInt8(b uint8) (err error) {
	err = w.WriteByte(b)
	return
}

func (w *ProtocolWriter) WriteUInt16(i uint16) (err error) {
	var b [2]byte
	binary.BigEndian.PutUint16(b[:], i)
	_, err = w.Write(b[:])
	return
}

func (w *ProtocolWriter) WriteLittleEndianUInt16(i uint16) (err error) {
	var b [2]byte
	binary.LittleEndian.PutUint16(b[:], i)
	_, err = w.Write(b[:])
	return
}

func (w *ProtocolWriter) WriteUInt32(i uint32) (err error) {
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], i)
	_, err = w.Write(b[:])
	return
}

func (w *ProtocolWriter) WriteUInt64(i uint64) (err error) {
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], i)
	_, err = w.Write(b[:])
	return
}

func (w *ProtocolWriter) WriteInt8(i int8) (err error) {
	err = w.WriteByte(byte(i))
	return
}

func (w *ProtocolWriter) WriteInt16(i int16) (err error) {
	err = w.WriteUInt16(uint16(i))
	return
}

func (w *ProtocolWriter) WriteInt32(i int32) (err error) {
	err = w.WriteUInt32(uint32(i))
	return
}

func (w *ProtocolWriter) WriteFloat32(i float32) (err error) {
	return w.WriteUInt32(math.Float32bits(i))
}

func (w *ProtocolWriter) WriteFloat64(i float64) (err error) {
	return w.WriteUInt64(math.Float64bits(i))
}

func (w *ProtocolWriter) WriteByteArray(data []byte) (err error) {
	_, err = w.Write(data)
	return
}

func (w *ProtocolWriter) WriteString(s string) (err error) {
	err = w.WriteVarInt(len(s))
	if err != nil {
		return err
	}
	_, err = w.Buffer.WriteString(s)
	return
}

func (w *ProtocolWriter) WriteUUID(u uuid.UUID) (err error) {
	b := u[:]
	err = w.WriteByteArray(b)
	return err
}

func (w *ProtocolWriter) WriteNBTCompound(tag nbt.Compound) (err error) {
	return nbt.Write(w, "", tag)
}

func (w *ProtocolWriter) WriteBlockPosition(i world.BlockPosition) (err error) {
	return w.WriteUInt64(
		((uint64(i.X) & 0x3FFFFFF) << 38) |
			((uint64(i.Y) & 0xFFF) << 26) |
			(uint64(i.Z) & 0x3FFFFFF))
}

func (w *ProtocolWriter) WriteChatComponent(component component.IChatComponent) (err error) {
	componentText := `{"translate":""}` // Empty text.
	if component != nil {
		componentJSON, jsonError := component.JSON()
		if jsonError == nil {
			componentText = componentJSON
		}
	}
	err = w.WriteString(componentText)
	return
}

func (w *ProtocolWriter) WriteSlotItem(item slot.SlotItem) (err error) {
	if item.Material.GetID() == 0 {
		err = w.WriteInt16(-1)
		return
	}
	err = w.WriteUInt16(item.Material.GetID())
	if err != nil {
		return
	}
	err = w.WriteUInt8(item.Amount)
	if err != nil {
		return
	}
	err = w.WriteUInt16(item.Durability)
	if err != nil {
		return
	}
	if item.NBT != nil || len(item.NBT) > 0 {
		err = w.WriteNBTCompound(item.NBT)
		if err != nil {
			return
		}
	} else {
		err = w.WriteByte(0)
		if err != nil {
			return
		}
	}
	return
}

func (w *ProtocolWriter) WriteMetadata(entries metadata.MetadataMap) (err error) {
	for index, value := range entries {
		if value == nil {
			continue
		}
		indexType := index.Type
		indexId := index.Index
		err = w.WriteByte((uint8(indexType) << 5) | indexId)
		if err != nil {
			return
		}
		switch indexType {
		case metadata.MetadataTypeByte:
			{
				err = w.WriteByte(value.(uint8))
				if err != nil {
					return
				}
			}
		case metadata.MetadataTypeShort:
			{
				err = w.WriteUInt16(value.(uint16))
				if err != nil {
					return
				}
			}
		case metadata.MetadataTypeInt:
			{
				err = w.WriteInt32(value.(int32))
				if err != nil {
					return
				}
			}
		case metadata.MetadataTypeFloat:
			// 1.8 metadata floats are 4 bytes; accept float64 values too.
			switch v := value.(type) {
			case float32:
				err = w.WriteFloat32(v)
			case float64:
				err = w.WriteFloat32(float32(v))
			default:
				err = fmt.Errorf("metadata index %d: float value has type %T", indexId, value)
			}
			if err != nil {
				return
			}
		case metadata.MetadataTypeString:
			{
				err = w.WriteString(value.(string))
				if err != nil {
					return
				}
			}
		case metadata.MetadataTypeSlot:
			{
				// Write slot
			}
		case metadata.MetadataTypeVector, metadata.MetadataTypeEulerAngle:
			// Not implemented yet: fail rather than write a header without
			// data, which would corrupt the rest of the packet.
			return fmt.Errorf("metadata index %d: type %d is not supported yet", indexId, indexType)
		}
	}
	err = w.WriteByte(127)
	return
}
