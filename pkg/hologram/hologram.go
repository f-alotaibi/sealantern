package hologram

import (
	"github.com/f-alotaibi/sealantern/minecraft/protocol"
	"github.com/f-alotaibi/sealantern/minecraft/protocol/packet"
	"github.com/f-alotaibi/sealantern/minecraft/types"
	"github.com/f-alotaibi/sealantern/minecraft/world"
	"github.com/f-alotaibi/sealantern/minecraft/world/metadata"
)

type Hologram struct {
	entityID    int32
	DisplayName string
	position    world.Position
}

func NewHologram(entityID int32, displayName string, position world.Position) *Hologram {
	return &Hologram{
		entityID:    entityID,
		DisplayName: displayName,
		position:    position,
	}
}

func (hologram Hologram) EntityID() int32 {
	return hologram.entityID
}

func (hologram Hologram) Position() world.Position {
	return hologram.position
}

func (hologram Hologram) GetCreationPacket() []protocol.PacketOut {
	return []protocol.PacketOut{
		&packet.PacketPlaySpawnObject{
			EntityID:   hologram.entityID,
			ObjectType: types.ObjectTypeArmorStand,
			Position:   hologram.position,
			Data:       0,
		},
		&packet.PacketPlayEntityMetadata{
			EntityID: hologram.entityID,
			Metadata: metadata.MetadataMap{
				metadata.MetadataIndexStatus:     metadata.StatusFlagInvisible,
				metadata.MetadataNameTag:         hologram.DisplayName,
				metadata.MetadataShowNameTag:     uint8(1),
				metadata.MetadataArmorstandFlags: uint8(0x19), // Small armorstand, No baseplate, marker
			},
		},
	}
}
