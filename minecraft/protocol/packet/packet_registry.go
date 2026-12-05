package packet

import (
	"reflect"

	"github.com/f-alotaibi/sealantern/minecraft/types"
)

var (
	serverBoundPackets map[int16]reflect.Type = make(map[int16]reflect.Type)
	clientBoundPackets map[reflect.Type]int16 = make(map[reflect.Type]int16)
)

func packetTypeHash(state types.State, id int) int16 {
	return int16(id) + (int16(state) << 8)
}

// The registries are the fixed 1.8 protocol tables, the same for every
// server, so they are built once when the package loads.
func init() { registerPackets() }

// InitRegistry is a no-op kept for compatibility; the registry is built
// when the package loads.
//
// Deprecated: there is nothing to initialise.
func InitRegistry() {}

func registerPackets() {
	serverBoundPackets[packetTypeHash(types.HANDSHAKING, 0x00)] = reflect.TypeFor[PacketHandshake]()
	serverBoundPackets[packetTypeHash(types.STATUS, 0x00)] = reflect.TypeFor[PacketStatusRequest]()
	serverBoundPackets[packetTypeHash(types.STATUS, 0x01)] = reflect.TypeFor[PacketStatusPing]()
	serverBoundPackets[packetTypeHash(types.LOGIN, 0x00)] = reflect.TypeFor[PacketLoginStart]()
	serverBoundPackets[packetTypeHash(types.PLAY, 0x00)] = reflect.TypeFor[PacketPlayKeepAlive]()
	serverBoundPackets[packetTypeHash(types.PLAY, 0x01)] = reflect.TypeFor[PacketPlayChat]()
	serverBoundPackets[packetTypeHash(types.PLAY, 0x02)] = reflect.TypeFor[PacketPlayUseEntity]()
	serverBoundPackets[packetTypeHash(types.PLAY, 0x03)] = reflect.TypeFor[PacketPlayPlayer]()
	serverBoundPackets[packetTypeHash(types.PLAY, 0x04)] = reflect.TypeFor[PacketPlayPlayerPosition]()
	serverBoundPackets[packetTypeHash(types.PLAY, 0x05)] = reflect.TypeFor[PacketPlayPlayerLook]()
	serverBoundPackets[packetTypeHash(types.PLAY, 0x06)] = reflect.TypeFor[PacketPlayPlayerPositionAndLook]()
	serverBoundPackets[packetTypeHash(types.PLAY, 0x07)] = reflect.TypeFor[PacketPlayPlayerDigging]()
	serverBoundPackets[packetTypeHash(types.PLAY, 0x08)] = reflect.TypeFor[PacketPlayBlockPlacement]()
	serverBoundPackets[packetTypeHash(types.PLAY, 0x09)] = reflect.TypeFor[PacketPlayHeldItemChange]()
	serverBoundPackets[packetTypeHash(types.PLAY, 0x0A)] = reflect.TypeFor[PacketPlaySwingArm]()
	serverBoundPackets[packetTypeHash(types.PLAY, 0x0B)] = reflect.TypeFor[PacketPlayEntityAction]()
	serverBoundPackets[packetTypeHash(types.PLAY, 0x0C)] = reflect.TypeFor[PacketPlaySteerVehicle]()
	serverBoundPackets[packetTypeHash(types.PLAY, 0x0D)] = reflect.TypeFor[PacketPlayCloseWindow]()
	serverBoundPackets[packetTypeHash(types.PLAY, 0x0E)] = reflect.TypeFor[PacketPlayClickWindow]()
	serverBoundPackets[packetTypeHash(types.PLAY, 0x0F)] = reflect.TypeFor[PacketPlayConfirmTransaction]()
	serverBoundPackets[packetTypeHash(types.PLAY, 0x10)] = reflect.TypeFor[PacketPlayCreativeInventoryAction]()
	serverBoundPackets[packetTypeHash(types.PLAY, 0x11)] = reflect.TypeFor[PacketPlayEnchantItem]()
	serverBoundPackets[packetTypeHash(types.PLAY, 0x12)] = reflect.TypeFor[PacketPlayUpdateSign]()
	serverBoundPackets[packetTypeHash(types.PLAY, 0x13)] = reflect.TypeFor[PacketPlayPlayerAbilitiesServer]()
	serverBoundPackets[packetTypeHash(types.PLAY, 0x14)] = reflect.TypeFor[PacketPlayTabCompleteServer]()
	serverBoundPackets[packetTypeHash(types.PLAY, 0x15)] = reflect.TypeFor[PacketPlayClientSettings]()
	serverBoundPackets[packetTypeHash(types.PLAY, 0x16)] = reflect.TypeFor[PacketPlayClientStatus]()
	serverBoundPackets[packetTypeHash(types.PLAY, 0x17)] = reflect.TypeFor[PacketPlayPluginMessage]()
	serverBoundPackets[packetTypeHash(types.PLAY, 0x18)] = reflect.TypeFor[PacketPlaySpectate]()
	serverBoundPackets[packetTypeHash(types.PLAY, 0x19)] = reflect.TypeFor[PacketPlayResourcePackStatus]()

	// Status
	clientBoundPackets[reflect.TypeFor[PacketStatusResponse]()] = 0x00
	clientBoundPackets[reflect.TypeFor[PacketStatusPing]()] = 0x01

	// Login
	clientBoundPackets[reflect.TypeFor[PacketLoginDisconnect]()] = 0x00
	clientBoundPackets[reflect.TypeFor[PacketLoginSuccess]()] = 0x02
	clientBoundPackets[reflect.TypeFor[PacketLoginSetCompression]()] = 0x03

	// Play
	clientBoundPackets[reflect.TypeFor[PacketPlayKeepAlive]()] = 0x00
	clientBoundPackets[reflect.TypeFor[PacketPlayJoinGame]()] = 0x01
	clientBoundPackets[reflect.TypeFor[PacketPlayMessage]()] = 0x02
	clientBoundPackets[reflect.TypeFor[PacketPlayTimeUpdate]()] = 0x03
	clientBoundPackets[reflect.TypeFor[PacketPlayEntityEquipment]()] = 0x04
	clientBoundPackets[reflect.TypeFor[PacketPlaySpawnPosition]()] = 0x05
	clientBoundPackets[reflect.TypeFor[PacketPlayUpdateHealth]()] = 0x06
	clientBoundPackets[reflect.TypeFor[PacketPlayRespawn]()] = 0x07
	clientBoundPackets[reflect.TypeFor[PacketPlayPlayerPositionAndLookClient]()] = 0x08
	clientBoundPackets[reflect.TypeFor[PacketPlayHeldItemChange]()] = 0x09
	clientBoundPackets[reflect.TypeFor[PacketPlayUseBed]()] = 0x0A
	clientBoundPackets[reflect.TypeFor[PacketPlayAnimationClient]()] = 0x0B
	clientBoundPackets[reflect.TypeFor[PacketPlaySpawnPlayer]()] = 0x0C
	clientBoundPackets[reflect.TypeFor[PacketPlayCollectItem]()] = 0x0D
	clientBoundPackets[reflect.TypeFor[PacketPlaySpawnObject]()] = 0x0E
	clientBoundPackets[reflect.TypeFor[PacketPlaySpawnMob]()] = 0x0F
	clientBoundPackets[reflect.TypeFor[PacketPlaySpawnPainting]()] = 0x10
	clientBoundPackets[reflect.TypeFor[PacketPlaySpawnEXPOrb]()] = 0x11
	clientBoundPackets[reflect.TypeFor[PacketPlayEntityVelocity]()] = 0x12
	clientBoundPackets[reflect.TypeFor[PacketPlayDestroyEntities]()] = 0x13
	clientBoundPackets[reflect.TypeFor[PacketPlayEntity]()] = 0x14
	clientBoundPackets[reflect.TypeFor[PacketPlayEntityRelativeMove]()] = 0x15
	clientBoundPackets[reflect.TypeFor[PacketPlayEntityLook]()] = 0x16
	clientBoundPackets[reflect.TypeFor[PacketPlayEntityLookAndRelativeMove]()] = 0x17
	clientBoundPackets[reflect.TypeFor[PacketPlayEntityTeleport]()] = 0x18
	clientBoundPackets[reflect.TypeFor[PacketPlayEntityHeadLook]()] = 0x19
	clientBoundPackets[reflect.TypeFor[PacketPlayEntityStatus]()] = 0x1A
	clientBoundPackets[reflect.TypeFor[PacketPlayAttachEntity]()] = 0x1B
	clientBoundPackets[reflect.TypeFor[PacketPlayEntityMetadata]()] = 0x1C
	clientBoundPackets[reflect.TypeFor[PacketPlayEntityEffect]()] = 0x1D
	clientBoundPackets[reflect.TypeFor[PacketPlayRemoveEntityEffect]()] = 0x1E
	clientBoundPackets[reflect.TypeFor[PacketPlaySetExperience]()] = 0x1F
	clientBoundPackets[reflect.TypeFor[PacketPlayEntityProperties]()] = 0x20
	clientBoundPackets[reflect.TypeFor[PacketPlayChunkData]()] = 0x21
	clientBoundPackets[reflect.TypeFor[PacketPlayMultiBlockChange]()] = 0x22
	clientBoundPackets[reflect.TypeFor[PacketPlayBlockChange]()] = 0x23
	clientBoundPackets[reflect.TypeFor[PacketPlayBlockAction]()] = 0x24
	clientBoundPackets[reflect.TypeFor[PacketPlayBlockBreakAnimation]()] = 0x25
	clientBoundPackets[reflect.TypeFor[PacketPlayMapChunkBulk]()] = 0x26
	clientBoundPackets[reflect.TypeFor[PacketPlayExplosion]()] = 0x27
	clientBoundPackets[reflect.TypeFor[PacketPlayEffect]()] = 0x28
	clientBoundPackets[reflect.TypeFor[PacketPlaySoundEffect]()] = 0x29
	clientBoundPackets[reflect.TypeFor[PacketPlayParticle]()] = 0x2A
	clientBoundPackets[reflect.TypeFor[PacketPlayChangeGameState]()] = 0x2B
	clientBoundPackets[reflect.TypeFor[PacketPlayOpenWindow]()] = 0x2D
	clientBoundPackets[reflect.TypeFor[PacketPlayCloseWindow]()] = 0x2E
	clientBoundPackets[reflect.TypeFor[PacketPlaySetSlot]()] = 0x2F
	clientBoundPackets[reflect.TypeFor[PacketPlayWindowItems]()] = 0x30
	clientBoundPackets[reflect.TypeFor[PacketPlayWindowProperty]()] = 0x31
	clientBoundPackets[reflect.TypeFor[PacketPlayConfirmTransaction]()] = 0x32
	clientBoundPackets[reflect.TypeFor[PacketPlayUpdateSign]()] = 0x33
	clientBoundPackets[reflect.TypeFor[PacketPlayMap]()] = 0x34
	clientBoundPackets[reflect.TypeFor[PacketPlayUpdateBlockEntity]()] = 0x35
	clientBoundPackets[reflect.TypeFor[PacketPlayOpenSignEditor]()] = 0x36
	clientBoundPackets[reflect.TypeFor[PacketPlayStatistics]()] = 0x37
	clientBoundPackets[reflect.TypeFor[PacketPlayPlayerListItem]()] = 0x38
	clientBoundPackets[reflect.TypeFor[PacketPlayPlayerAbilities]()] = 0x39
	clientBoundPackets[reflect.TypeFor[PacketPlayTabComplete]()] = 0x3A
	clientBoundPackets[reflect.TypeFor[PacketPlayScoreboardObjective]()] = 0x3B
	clientBoundPackets[reflect.TypeFor[PacketPlayUpdateScore]()] = 0x3C
	clientBoundPackets[reflect.TypeFor[PacketPlayDisplayScoreboard]()] = 0x3D
	clientBoundPackets[reflect.TypeFor[PacketPlayTeams]()] = 0x3E
	clientBoundPackets[reflect.TypeFor[PacketPlayPluginMessage]()] = 0x3F
	clientBoundPackets[reflect.TypeFor[PacketPlayDisconnect]()] = 0x40
	clientBoundPackets[reflect.TypeFor[PacketPlayServerDifficulty]()] = 0x41
	clientBoundPackets[reflect.TypeFor[PacketPlayCombatEvent]()] = 0x42
	clientBoundPackets[reflect.TypeFor[PacketPlayCamera]()] = 0x43
	clientBoundPackets[reflect.TypeFor[PacketPlayWorldBorder]()] = 0x44
	clientBoundPackets[reflect.TypeFor[PacketPlayTitle]()] = 0x45
	// 0x46 Doesnt work
	clientBoundPackets[reflect.TypeFor[PacketPlayerListHeaderFooter]()] = 0x47
	clientBoundPackets[reflect.TypeFor[PacketPlayResourcePackSend]()] = 0x48
	clientBoundPackets[reflect.TypeFor[PacketPlayUpdateEntityNBT]()] = 0x49
}

func GetPacketTypeFromRegistry(state types.State, id int) reflect.Type {
	return serverBoundPackets[packetTypeHash(state, id)]
}

func GetPacketIDFromClientPacket(packetType reflect.Type) int16 {
	id, ok := clientBoundPackets[packetType]
	if !ok {
		return -1
	}
	return id
}
