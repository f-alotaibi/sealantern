package gameinstance

import (
	"fmt"
	"uuid"

	"github.com/f-alotaibi/sealantern/minecraft/player"
	"github.com/f-alotaibi/sealantern/minecraft/player/connplayer"
	"github.com/f-alotaibi/sealantern/minecraft/player/socket"
	"github.com/f-alotaibi/sealantern/minecraft/protocol"
	"github.com/f-alotaibi/sealantern/minecraft/protocol/packet"
	"github.com/f-alotaibi/sealantern/minecraft/types"
	"github.com/f-alotaibi/sealantern/minecraft/world"
	"github.com/f-alotaibi/sealantern/minecraft/world/chunk"
	"github.com/f-alotaibi/sealantern/minecraft/world/map_world"
	"github.com/f-alotaibi/sealantern/minecraft/world/metadata"
	"github.com/f-alotaibi/sealantern/pkg/npc"
)

type GameInstance struct {
	World      *map_world.Map
	Gamemode   types.Gamemode
	Difficulty world.Difficulty
	Players    *player.PlayerRegistry
	NPCs       []npc.NPC

	exec executor // the instance's goroutine; see executor.go
}

func (instance *GameInstance) JoinPlayer(p *connplayer.ConnectedPlayer) error {
	if instance.HasPlayerFromUUID(p.UUID()) {
		return fmt.Errorf("player already joined this instance")
	}
	instance.Players.RegisterPlayer(p)
	p.SetOwner(instance)
	p.Teleport(instance.World.Spawn)
	instance.World.SendChunksAroundPlayer(p)
	entries := make([]types.PlayerListEntry, 0)
	players := instance.Players.GetPlayers()
	for _, player := range players {
		entries = append(entries, types.PlayerListEntry{
			Profile:  *player.Profile(),
			GameMode: player.Gamemode(),
			Ping:     0,
		})
	}
	packetPlayerListItem := &packet.PacketPlayPlayerListItem{
		Action:  types.PlayerListActionAddPlayer,
		Entries: entries,
	}
	packetSpawnJoinedPlayer := &packet.PacketPlaySpawnPlayer{
		EntityID:       p.ID(),
		PlayerUUID:     p.UUID(),
		PlayerPosition: p.Position(),
		CurrentItem:    p.PlayerInventory().GetHeldItem().Material.GetID(),
	}
	packetHeadRotation := &packet.PacketPlayEntityHeadLook{
		EntityID: p.ID(),
		HeadYaw:  p.Position().IntYaw(),
	}
	p.WritePacket(packetPlayerListItem)
	if p.CurrentTeam != nil {
		p.WritePacket(p.CurrentTeam.GetPacket(types.TeamModeCreate))
	}
	for _, player := range players {
		if player.UUID() != p.UUID() {
			player.WritePacket(packetPlayerListItem)
			player.WritePacket(packetSpawnJoinedPlayer)
			player.WritePacket(&packet.PacketPlayEntityMetadata{
				EntityID: p.ID(),
				Metadata: metadata.MetadataMap{
					metadata.MetadataPlayerSkinFlags: uint8(p.ClientSettings().DisplayedSkinParts),
				},
			})
			for _, eqiupmentPacket := range p.PlayerInventory().GetArmorPackets(p.ID()) {
				player.WritePacket(eqiupmentPacket)
			}
			player.WritePacket(packetHeadRotation)
			p.WritePacket(&packet.PacketPlaySpawnPlayer{
				EntityID:       player.ID(),
				PlayerUUID:     player.UUID(),
				PlayerPosition: player.Position(),
				CurrentItem:    player.PlayerInventory().GetHeldItem().Material.GetID(),
			})
			p.WritePacket(&packet.PacketPlayEntityMetadata{
				EntityID: player.ID(),
				Metadata: metadata.MetadataMap{
					metadata.MetadataPlayerSkinFlags: uint8(player.ClientSettings().DisplayedSkinParts),
				},
			})
			for _, eqiupmentPacket := range player.PlayerInventory().GetArmorPackets(player.ID()) {
				p.WritePacket(eqiupmentPacket)
			}
			p.WritePacket(&packet.PacketPlayEntityHeadLook{
				EntityID: player.ID(),
				HeadYaw:  player.Position().IntYaw(),
			})
			if player.CurrentTeam != nil {
				p.WritePacket(player.CurrentTeam.GetPacket(types.TeamModeRemove))
				p.WritePacket(player.CurrentTeam.GetPacket(types.TeamModeCreate))
			}
			if p.CurrentTeam != nil {
				player.WritePacket(p.CurrentTeam.GetPacket(types.TeamModeRemove))
				player.WritePacket(p.CurrentTeam.GetPacket(types.TeamModeCreate))
			}
		}
	}
	for _, npc := range instance.NPCs {
		npc.SendPackets(p)
	}
	return nil
}

func (instance *GameInstance) QuitPlayer(p *connplayer.ConnectedPlayer) error {
	if !instance.HasPlayerFromUUID(p.UUID()) {
		return fmt.Errorf("player doesnt exist in this instance")
	}
	instance.Players.UnregisterPlayer(p)
	if p.Owner() == connplayer.Owner(instance) {
		p.SetOwner(nil)
	}
	entries := make([]types.PlayerListEntry, 0)
	entries = append(entries, types.PlayerListEntry{
		Profile: *p.Profile(),
	})
	packetPlayerListItem := &packet.PacketPlayPlayerListItem{
		Action:  types.PlayerListActionRemovePlayer,
		Entries: entries,
	}
	packetDestroyEntities := &packet.PacketPlayDestroyEntities{
		EntityIDs: make([]int32, 0),
	}
	packetDestroyEntities.EntityIDs = append(packetDestroyEntities.EntityIDs, p.ID())
	listItem, destroy := socket.Prepare(packetPlayerListItem), socket.Prepare(packetDestroyEntities)
	for player := range instance.Players.All() {
		player.WritePrepared(listItem)
		player.WritePrepared(destroy)
	}
	return nil
}

func (instance *GameInstance) MovePlayer(p *connplayer.ConnectedPlayer, from world.Position, to world.Position, onGround bool) {
	var movePacket protocol.PacketOut
	var headRotationPacket protocol.PacketOut
	if from.X == to.X && from.Y == to.Y && from.Z == to.Z {
		movePacket = &packet.PacketPlayEntityLook{
			EntityID: p.ID(),
			Yaw:      to.IntYaw(),
			Pitch:    to.IntPitch(),
			OnGround: onGround,
		}
		headRotationPacket = &packet.PacketPlayEntityHeadLook{
			EntityID: p.ID(),
			HeadYaw:  to.IntYaw(),
		}
	} else if from.Yaw == to.Yaw && from.Pitch == to.Pitch {
		movePacket = &packet.PacketPlayEntityRelativeMove{
			EntityID: p.ID(),
			DeltaX:   int8(to.IntX() - from.IntX()),
			DeltaY:   int8(to.IntY() - from.IntY()),
			DeltaZ:   int8(to.IntZ() - from.IntZ()),
			OnGround: onGround,
		}
	} else {
		movePacket = &packet.PacketPlayEntityLookAndRelativeMove{
			EntityID: p.ID(),
			DeltaX:   int8(to.IntX() - from.IntX()),
			DeltaY:   int8(to.IntY() - from.IntY()),
			DeltaZ:   int8(to.IntZ() - from.IntZ()),
			Yaw:      to.IntYaw(),
			Pitch:    to.IntPitch(),
			OnGround: onGround,
		}
		headRotationPacket = &packet.PacketPlayEntityHeadLook{
			EntityID: p.ID(),
			HeadYaw:  to.IntYaw(),
		}
	}
	// Encode once for all viewers instead of once per viewer.
	move := socket.Prepare(movePacket)
	var headRotation *socket.Prepared
	if headRotationPacket != nil {
		headRotation = socket.Prepare(headRotationPacket)
	}
	for player := range instance.Players.All() {
		if player.UUID() != p.UUID() {
			player.WritePrepared(move)
			if headRotation != nil {
				player.WritePrepared(headRotation)
			}
		}
	}
}

func (instance *GameInstance) HasPlayerFromUUID(uuid uuid.UUID) bool {
	return instance.Players.GetPlayerFromUUID(uuid) != nil
}

// basically load chunks around player
func (instance *GameInstance) Tick() {
	players := instance.Players.GetPlayers()
	for _, p := range players {
		newChunks, prevChunks := instance.World.SendChunksAroundPlayer(p)
		if len(newChunks) == 0 {
			continue
		}
		destroyedEntities := make([]int32, 0)
		for _, player := range players {
			if player.UUID() == p.UUID() {
				continue
			}
			pBlockPos := player.Position().ToBlockPosition()
			chunkKey := chunk.ChunkKey{
				X: int32(pBlockPos.X >> 4),
				Z: int32(pBlockPos.Z >> 4),
			}
			if newChunks[chunkKey] {
				p.WritePacket(&packet.PacketPlaySpawnPlayer{
					EntityID:       player.ID(),
					PlayerUUID:     player.UUID(),
					PlayerPosition: player.Position(),
					CurrentItem:    player.PlayerInventory().GetHeldItem().Material.GetID(),
				})
				for _, eqiupmentPacket := range player.PlayerInventory().GetArmorPackets(player.ID()) {
					p.WritePacket(eqiupmentPacket)
				}
			} else if prevChunks[chunkKey] {
				destroyedEntities = append(destroyedEntities, player.ID())
			}
		}
		for _, npc := range instance.NPCs {
			pBlockPos := npc.Position().ToBlockPosition()
			chunkKey := chunk.ChunkKey{
				X: int32(pBlockPos.X >> 4),
				Z: int32(pBlockPos.Z >> 4),
			}
			if newChunks[chunkKey] {
				npc.SendPackets(p)
			} else if prevChunks[chunkKey] {
				destroyedEntities = append(destroyedEntities, npc.GetDestructionID()...)
			}
		}
		if len(destroyedEntities) != 0 {
			p.WritePacket(&packet.PacketPlayDestroyEntities{
				EntityIDs: destroyedEntities,
			})
		}
	}
}
