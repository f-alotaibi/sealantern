package npc

import (
	"github.com/f-alotaibi/sealantern/minecraft/player"
	"github.com/f-alotaibi/sealantern/minecraft/world"
)

type NPC interface {
	EntityID() int32
	Position() world.Position
	SendPackets(player.IPlayer)
	GetDestructionID() []int32
}
