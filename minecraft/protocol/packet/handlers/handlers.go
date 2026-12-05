package handlers

import (
	"crypto/subtle"
	"encoding/binary"
	"encoding/json"
	"log/slog"
	"strings"
	"time"
	"uuid"

	"github.com/f-alotaibi/sealantern/config"
	"github.com/f-alotaibi/sealantern/minecraft/player/connplayer"
	"github.com/f-alotaibi/sealantern/minecraft/player/profile"
	"github.com/f-alotaibi/sealantern/minecraft/player/socket"
	"github.com/f-alotaibi/sealantern/minecraft/protocol"
	"github.com/f-alotaibi/sealantern/minecraft/protocol/packet"
	"github.com/f-alotaibi/sealantern/minecraft/types"
	"github.com/f-alotaibi/sealantern/minecraft/world"
	"github.com/f-alotaibi/sealantern/minecraft/world/metadata"
	"github.com/f-alotaibi/sealantern/pkg/command"
	"github.com/f-alotaibi/sealantern/pkg/component"
	"github.com/f-alotaibi/sealantern/pkg/events"
	"github.com/f-alotaibi/sealantern/pkg/inventory"
	"github.com/f-alotaibi/sealantern/pkg/itemutil"
	"github.com/f-alotaibi/sealantern/pkg/material"
	"github.com/f-alotaibi/sealantern/pkg/slot"
	"github.com/f-alotaibi/sealantern/pkg/uuidutil"
	"github.com/f-alotaibi/sealantern/sealantern/entitymanager"
	"github.com/f-alotaibi/sealantern/sealantern/server"
)

type HandshakeHandler struct {
	Server server.Server
}

func (h *HandshakeHandler) Handle(p *socket.Conn, protoPacket protocol.Packet) {
	// set player state, address
	packet, _ := protoPacket.(*packet.PacketHandshake)
	if packet.State != types.STATUS && packet.State != types.LOGIN {
		p.Disconnect(nil)
		return
	}
	if forwarding(h.Server.Config()) {
		split := strings.Split(packet.Address, "\x00")
		if (len(split) == 3 && split[2] != "") || len(split) == 4 {
			p.ProxyData = split
		}
	}
	p.State = packet.State
	p.Protocol = int32(packet.Protocol)
}

// forwarding reports whether player data is forwarded by a BungeeCord proxy.
func forwarding(cfg *config.Config) bool {
	m := cfg.InfoFowarding
	return m == config.InfoFowardingBungeeMode || m == config.InfoFowardingBungeeGuardMode
}

// bungeeGuardProperty is the profile property BungeeGuard adds to the
// forwarded data, holding the proxy's secret token.
const bungeeGuardProperty = "bungeeguard-token"

// checkBungeeGuard reports whether properties hold exactly one BungeeGuard
// token and it is one of tokens, and returns the properties without it so
// the secret never reaches clients (properties are sent with skins).
func checkBungeeGuard(properties []profile.Property, tokens []string) ([]profile.Property, bool) {
	var token string
	found := 0
	rest := make([]profile.Property, 0, len(properties))
	for _, prop := range properties {
		if prop.Name == bungeeGuardProperty {
			token = prop.Value
			found++
			continue
		}
		rest = append(rest, prop)
	}
	if found != 1 {
		return nil, false
	}
	valid := false
	for _, t := range tokens {
		if subtle.ConstantTimeCompare([]byte(token), []byte(t)) == 1 {
			valid = true
		}
	}
	return rest, valid
}

// validUsername reports whether name is a valid 1.8 username:
// 1 to 16 characters from [A-Za-z0-9_].
func validUsername(name string) bool {
	if len(name) == 0 || len(name) > 16 {
		return false
	}
	for _, r := range name {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_') {
			return false
		}
	}
	return true
}

// replaceExistingSession kicks the player already online with id, as
// vanilla does, and waits for that session to be cleaned up so the new one
// can register. It reports false if the old session did not go away.
func (h *LoginStartHandler) replaceExistingSession(id uuid.UUID) bool {
	registry := h.Server.GetPlayerRegistry()
	old := registry.GetPlayerFromUUID(id)
	if old == nil {
		return true
	}
	old.Disconnect(component.ChatMessage("You logged in from another location"))
	for deadline := time.Now().Add(sessionReplaceTimeout); time.Now().Before(deadline); {
		if registry.GetPlayerFromUUID(id) == nil {
			return true
		}
		time.Sleep(20 * time.Millisecond)
	}
	return false
}

const sessionReplaceTimeout = 5 * time.Second

type StatusRequestHandler struct {
	Server server.Server
}

func (h *StatusRequestHandler) Handle(p *socket.Conn, protoPacket protocol.Packet) {
	serverListPing := &types.ServerListPing{
		Version: types.ServerListPingVersion{
			Name:     "SeaLantern",
			Protocol: 47,
		},
		Players: types.ServerListPingPlayers{
			MaxPlayers:    0,
			OnlinePlayers: 0,
			Sample:        make([]types.ServerListPingSample, 0),
		},
		Description: types.ServerListPingDescription{
			Motd: "",
		},
		Favicon: "",
		ModInfo: types.ServerListPingModInfo{
			ModType: "FML",
			ModList: make([]string, 0),
		},
	}
	serverListPingEvent := &events.ServerListPingEvent{
		ServerListPing: serverListPing,
		Allowed:        true,
	}
	h.Server.Event().Fire(serverListPingEvent)
	if !serverListPingEvent.Allowed {
		return
	}
	b, _ := json.Marshal(serverListPing)
	p.WritePacket(&packet.PacketStatusResponse{
		Response: string(b),
	})
}

type StatusPingHandler struct {
}

func (h *StatusPingHandler) Handle(p *socket.Conn, protoPacket protocol.Packet) {
	packet, _ := protoPacket.(*packet.PacketStatusPing)
	p.WritePacket(packet)
}

type LoginStartHandler struct {
	Server server.Server
}

func (h *LoginStartHandler) Handle(p *socket.Conn, protoPacket protocol.Packet) {
	loginStartPacket, _ := protoPacket.(*packet.PacketLoginStart)
	if p.Protocol != 47 {
		slog.Debug("rejected login: unsupported protocol", "protocol", p.Protocol)
		p.Disconnect(component.ChatMessage("Unsupported version: this server runs Minecraft 1.8"))
		return
	}
	if !validUsername(loginStartPacket.Username) {
		p.Disconnect(component.ChatMessage("Invalid username"))
		return
	}

	p.Username = loginStartPacket.Username
	var playerProfile *profile.PlayerProfile
	cfg := h.Server.Config()
	if forwarding(cfg) {
		if p.ProxyData == nil {
			p.Disconnect(component.ChatMessage("If you wish to use IP forwarding, please enable it in your BungeeCord config as well!"))
			return
		}
		proxyData := p.ProxyData
		// 0: hostname
		// 1: spoofed addres
		forwarded, err := uuid.Parse(proxyData[2])
		if err != nil {
			p.Disconnect(component.ChatMessage("Invalid forwarded UUID"))
			return
		}
		p.UUID = forwarded
		playerProfile = &profile.PlayerProfile{
			UUID: p.UUID,
			Name: p.Username,
		}
		var properties []profile.Property
		if len(proxyData) == 4 {
			if err := json.Unmarshal([]byte(proxyData[3]), &properties); err != nil {
				p.Disconnect(component.ChatMessage("Unable to retrieve properties"))
				return
			}
		}
		if cfg.InfoFowarding == config.InfoFowardingBungeeGuardMode {
			var ok bool
			if properties, ok = checkBungeeGuard(properties, cfg.BungeeGuardTokens); !ok {
				slog.Warn("rejected forwarded login: missing or invalid BungeeGuard token", "remote", p.RemoteAddr().String(), "name", p.Username)
				p.Disconnect(component.ChatMessage("Unable to authenticate"))
				return
			}
		}
		playerProfile.Properties = properties
	} else {
		p.UUID = uuidutil.GenerateOfflineUUID(p.Username)
		playerProfile = &profile.PlayerProfile{
			UUID: p.UUID,
			Name: p.Username,
		}
	}

	preLoginEvent := &events.PlayerPreLoginEvent{
		Connection:     p,
		PreLoginResult: events.AllowedPreLogin,
	}
	h.Server.Event().Fire(preLoginEvent)
	if preLoginEvent.PreLoginResult == events.DeniedPreLogin {
		p.Disconnect(preLoginEvent.Reason)
		return
	}
	if !h.replaceExistingSession(p.UUID) {
		p.Disconnect(component.ChatMessage("You are already logged in"))
		return
	}

	// check if compression is on
	if cfg.Compression {
		p.WritePacket(&packet.PacketLoginSetCompression{
			Threshold: cfg.Threshold,
		})
		p.Compression = true
	}

	p.WritePacket(&packet.PacketLoginSuccess{
		UUID:     p.UUID,
		Username: p.Username,
	})

	player := connplayer.NewconnPlayer(playerProfile, p, entitymanager.NextEID())
	h.Server.GetPlayerRegistry().RegisterPlayer(player)
	loginEvent := &events.PlayerPreJoinEvent{
		Player: player,
	}
	h.Server.Event().Fire(loginEvent)
	if loginEvent.Instance == nil {
		p.Disconnect(component.ChatMessage("No instances found for you"))
		return
	}
	selectedInstance := loginEvent.Instance

	permissionSetupEvent := &events.PermissionSetupEvent{
		Subject:     player,
		DefaultFunc: player.PermFunc,
	}
	h.Server.Event().Fire(permissionSetupEvent)
	player.PermFunc = permissionSetupEvent.Func()

	p.State = types.PLAY
	p.WritePacket(&packet.PacketPlayJoinGame{
		Gamemode:     selectedInstance.Gamemode,
		Dimension:    selectedInstance.World.Dimension,
		Difficulty:   selectedInstance.Difficulty,
		LevelType:    world.DEFAULT,
		MaxPlayers:   0xFF,
		ReducedDebug: false,
	})
	p.WritePacket(&packet.PacketPlayPlayerAbilities{
		Invulnerable: false,
		Fly:          false,
		CanFly:       false,
		Creative:     false,
		FlyingSpeed:  0.1,
		FieldOfView:  0.1,
	})
	player.SetGamemode(selectedInstance.Gamemode)
	// Join on the instance's goroutine, which owns its players' state; the
	// join event's subscribers run there too.
	var err error
	selectedInstance.Sync(func() {
		h.Server.Event().Fire(&events.PlayerJoinEvent{
			Player: player,
		})
		err = selectedInstance.JoinPlayer(player)
	})
	if err != nil {
		p.Disconnect(component.ChatMessage(err.Error()))
		return
	}
}

type PlayKeepAliveHandler struct{}

func (h *PlayKeepAliveHandler) Handle(p *connplayer.ConnectedPlayer, protoPacket protocol.Packet) {
	// set player's keepalive identifier
	packet, _ := protoPacket.(*packet.PacketPlayKeepAlive)
	p.Conn.AckKeepAlive(packet.Identifier)
}

type PlayChatHandler struct {
	Server server.Server
}

func (h *PlayChatHandler) Handle(p *connplayer.ConnectedPlayer, protoPacket protocol.Packet) {
	packet, _ := protoPacket.(*packet.PacketPlayChat)
	if len(packet.Message) <= 0 {
		return
	}
	if packet.Message[0] != '/' {
		// Call chat event
		h.Server.Event().Fire(&events.PlayerChatEvent{
			Player:  p,
			Message: packet.Message,
		})
	} else {
		// Treat message as command.
		if len(packet.Message) == 1 || strings.HasPrefix(packet.Message, "/ ") {
			return
		}
		parsedCmd := strings.Split(packet.Message, " ")
		cmdName := parsedCmd[0][1:]
		var args []string = nil
		if len(parsedCmd) > 1 {
			args = parsedCmd[1:]
		}
		cmd, err := h.Server.Command().GetCommand(cmdName)
		if err != nil {
			return
		}
		cmd.Execute(command.SimpleCommandInvocation{
			Arguments: args,
			Source:    p,
		})
	}
}

type PlayPluginMessageHandler struct {
	Server server.Server
}

func (h *PlayPluginMessageHandler) Handle(p *connplayer.ConnectedPlayer, protoPacket protocol.Packet) {
	packet, _ := protoPacket.(*packet.PacketPlayPluginMessage)
	if packet.Channel == "MC|Brand" {
		serverBrand := h.Server.Brand()
		buff := make([]byte, len(serverBrand)+1)
		length := binary.PutUvarint(buff, uint64(len(serverBrand)))
		copy(buff[length:], []byte(serverBrand))
	}

	h.Server.Event().Fire(&events.PluginMessageEvent{
		Channel: packet.Channel,
		Data:    packet.Data,
	})
}

type PlayPlayerPositionAndLookHandler struct {
	Server server.Server
}

func (h *PlayPlayerPositionAndLookHandler) Handle(p *connplayer.ConnectedPlayer, protoPacket protocol.Packet) {
	packet, _ := protoPacket.(*packet.PacketPlayPlayerPositionAndLook)
	moveEvent := &events.PlayerMoveEvent{
		Player:       p,
		FromPosition: p.Position(),
		ToPosition:   packet.Position,
		OnGround:     packet.OnGround,
		Allowed:      true,
	}
	h.Server.Event().Fire(moveEvent)
	if !moveEvent.Allowed {
		// teleport back
		return
	}
	instance := h.Server.GetInstanceFromUUID(p.UUID())
	if instance == nil {
		return
	}
	p.SetPosition(packet.Position)
	instance.MovePlayer(p, moveEvent.FromPosition, moveEvent.ToPosition, packet.OnGround)
}

type PlayPlayerPositionHandler struct {
	Server server.Server
}

func (h *PlayPlayerPositionHandler) Handle(p *connplayer.ConnectedPlayer, protoPacket protocol.Packet) {
	packet, _ := protoPacket.(*packet.PacketPlayPlayerPosition)
	position := world.Position{
		X:     packet.X,
		Y:     packet.FeetY,
		Z:     packet.Z,
		Yaw:   p.Position().Yaw,
		Pitch: p.Position().Pitch,
	}
	moveEvent := &events.PlayerMoveEvent{
		Player:       p,
		FromPosition: p.Position(),
		ToPosition:   position,
		OnGround:     packet.OnGround,
		Allowed:      true,
	}
	h.Server.Event().Fire(moveEvent)
	if !moveEvent.Allowed {
		// teleport back
		return
	}
	instance := h.Server.GetInstanceFromUUID(p.UUID())
	if instance == nil {
		return
	}
	p.SetPosition(position)
	instance.MovePlayer(p, moveEvent.FromPosition, moveEvent.ToPosition, packet.OnGround)
}

type PlayPlayerLookHandler struct {
	Server server.Server
}

func (h *PlayPlayerLookHandler) Handle(p *connplayer.ConnectedPlayer, protoPacket protocol.Packet) {
	packet, _ := protoPacket.(*packet.PacketPlayPlayerLook)
	position := world.Position{
		X:     p.Position().X,
		Y:     p.Position().Y,
		Z:     p.Position().Z,
		Yaw:   packet.Yaw,
		Pitch: packet.Pitch,
	}
	moveEvent := &events.PlayerMoveEvent{
		Player:       p,
		FromPosition: p.Position(),
		ToPosition:   position,
		OnGround:     packet.OnGround,
		Allowed:      true,
	}
	h.Server.Event().Fire(moveEvent)
	if !moveEvent.Allowed {
		// teleport back
		return
	}
	instance := h.Server.GetInstanceFromUUID(p.UUID())
	if instance == nil {
		return
	}
	p.SetPosition(position)
	instance.MovePlayer(p, moveEvent.FromPosition, moveEvent.ToPosition, packet.OnGround)
}

type PlayEntityActionHandler struct {
	Server server.Server
}

func (h *PlayEntityActionHandler) Handle(p *connplayer.ConnectedPlayer, protoPacket protocol.Packet) {
	actionPacket, _ := protoPacket.(*packet.PacketPlayEntityAction)
	if actionPacket.ActionID == types.StartSneaking {
		p.SetSneaking(true)
		instance := h.Server.GetInstanceFromUUID(p.UUID())
		metaDataPacket := &packet.PacketPlayEntityMetadata{
			EntityID: p.ID(),
			Metadata: p.GetMetadata(),
		}
		metaDataPacketPrepared := socket.Prepare(metaDataPacket)
		for player := range instance.Players.All() {
			if player.UUID() != p.UUID() {
				player.WritePrepared(metaDataPacketPrepared)
			}
		}
	} else if actionPacket.ActionID == types.StopSneaking {
		p.SetSneaking(false)
		instance := h.Server.GetInstanceFromUUID(p.UUID())
		metaDataPacket := &packet.PacketPlayEntityMetadata{
			EntityID: p.ID(),
			Metadata: p.GetMetadata(),
		}
		metaDataPacketPrepared := socket.Prepare(metaDataPacket)
		for player := range instance.Players.All() {
			if player.UUID() != p.UUID() {
				player.WritePrepared(metaDataPacketPrepared)
			}
		}
	}
}

type PlaySwingArmHandler struct {
	Server server.Server
}

func (h *PlaySwingArmHandler) Handle(p *connplayer.ConnectedPlayer, protoPacket protocol.Packet) {
	instance := h.Server.GetInstanceFromUUID(p.UUID())
	animationPacket := &packet.PacketPlayAnimationClient{
		EntityID:  p.ID(),
		Animation: types.SwingArm,
	}
	animationPacketPrepared := socket.Prepare(animationPacket)
	for player := range instance.Players.All() {
		if player.UUID() != p.UUID() {
			player.WritePrepared(animationPacketPrepared)
		}
	}
}

type PlayEntityUseHandler struct {
	Server server.Server
}

func (h *PlayEntityUseHandler) Handle(p *connplayer.ConnectedPlayer, protoPacket protocol.Packet) {
	entityUsePacket, _ := protoPacket.(*packet.PacketPlayUseEntity)
	instance := h.Server.GetInstanceFromUUID(p.UUID())
	// get victim id from instnace
	// the id exists in id, p is just for the attacker
	targetID := int32(entityUsePacket.TargetID)
	victim := instance.Players.GetPlayerFromEID(targetID)
	if victim == nil {
		for _, npc := range instance.NPCs {
			if npc.EntityID() == targetID {
				h.Server.Event().Fire(&events.NpcInteractEvent{
					Player:       p,
					NPC:          npc,
					InteractType: entityUsePacket.Type,
				})
			}
		}
		return
	}
	if entityUsePacket.Type != types.UseEntityAttack {
		return
	}
	damageEvent := &events.PlayerDamageEvent{
		Attacker: p,
		Victim:   victim,
		Allowed:  true,
	}
	h.Server.Event().Fire(damageEvent)
}

type PlayClientSettingsHandler struct {
	Server server.Server
}

func (h *PlayClientSettingsHandler) Handle(p *connplayer.ConnectedPlayer, protoPacket protocol.Packet) {
	clientSettingsPacket, _ := protoPacket.(*packet.PacketPlayClientSettings)
	if p.Settings.DisplayedSkinParts != clientSettingsPacket.ClientSettings.DisplayedSkinParts {
		instance := h.Server.GetInstanceFromUUID(p.UUID())
		if instance != nil {
			p.WritePacket(&packet.PacketPlayEntityMetadata{
				EntityID: 0,
				Metadata: metadata.MetadataMap{
					metadata.MetadataPlayerSkinFlags: uint8(clientSettingsPacket.ClientSettings.DisplayedSkinParts),
				},
			})
			metadataPacket := &packet.PacketPlayEntityMetadata{
				EntityID: p.ID(),
				Metadata: metadata.MetadataMap{
					metadata.MetadataPlayerSkinFlags: uint8(clientSettingsPacket.ClientSettings.DisplayedSkinParts),
				},
			}
			for player := range instance.Players.All() {
				if p.UUID() == player.UUID() {
					continue
				}
				player.WritePacket(metadataPacket)
			}
		}
	}
	p.Settings = clientSettingsPacket.ClientSettings
}

type PlayClickWindowHandler struct {
	Server server.Server
}

func (h *PlayClickWindowHandler) Handle(p *connplayer.ConnectedPlayer, protoPacket protocol.Packet) {
	clickWindowPacket, _ := protoPacket.(*packet.PacketPlayClickWindow)
	var clickedInventory inventory.Inventory
	if clickWindowPacket.WindowID == 0 {
		clickedInventory = p.Inventory
	} else {
		clickedInventory = p.OpenedInventory
	}
	if clickWindowPacket.Slot == 64537 {
		return // Dropping
	}
	clickEvent := &events.InventoryInteractEvent{
		Player:         p,
		Inventory:      clickedInventory,
		InteractedSlot: clickWindowPacket.Slot,
		InteractedItem: clickWindowPacket.ClickedItem,
		Allowed:        true,
	}
	h.Server.Event().Fire(clickEvent)
	p.WritePacket(&packet.PacketPlayConfirmTransaction{
		WindowID:     clickWindowPacket.WindowID,
		ActionNumber: clickWindowPacket.ActionNumber,
		Accepted:     clickEvent.Allowed,
	})
	if !clickEvent.Allowed {
		p.WritePacket(&packet.PacketPlaySetSlot{
			WindowID: 0xff,
			Slot:     -1,
			SlotData: p.ItemOnCursor,
		})
		p.UpdateInventory()
		return
	}
	if clickWindowPacket.WindowID == 0 {
		// Save stuff
		if clickWindowPacket.Mode == 0 {
			if p.Inventory.GetDirectSlot(int(clickWindowPacket.Slot)).Material != material.Air {
				p.Inventory.SetDirectSlot(int(clickWindowPacket.Slot), slot.SlotItem{Material: material.Air})
			}
			if p.ItemOnCursor.Material != material.Air {
				// process inventory
				p.Inventory.SetDirectSlot(int(clickWindowPacket.Slot), p.ItemOnCursor)
			}
			p.ItemOnCursor = clickWindowPacket.ClickedItem
		}
		if clickWindowPacket.Mode == 1 {
			if clickWindowPacket.ClickedItem.Material == material.Air {
				return
			}
			p.Inventory.SetDirectSlot(int(clickWindowPacket.Slot), slot.SlotItem{Material: material.Air})
			// Hotbar shift click
			toAdd := int(clickWindowPacket.ClickedItem.Amount)
			if clickWindowPacket.Slot >= 36 {
				for i := 9; i <= 35; i++ {
					item := p.Inventory.GetDirectSlot(i)
					if item.Material == material.Air {
						clickWindowPacket.ClickedItem.Amount = uint8(toAdd)
						p.Inventory.SetDirectSlot(i, clickWindowPacket.ClickedItem)
						toAdd -= toAdd
						break
					}
					if itemutil.IsEqual(item, clickWindowPacket.ClickedItem) {
						space := int(item.Material.GetStack()) - int(item.Amount)
						if space < 0 {
							continue
						}
						if space > toAdd {
							space = toAdd
						}
						item.Amount += uint8(space)
						p.Inventory.SetDirectSlot(i, item)
						toAdd -= space
						if toAdd <= 0 {
							break
						}
					}
				}
				if toAdd > 0 {
					clickWindowPacket.ClickedItem.Amount = uint8(toAdd)
					p.Inventory.SetDirectSlot(int(clickWindowPacket.Slot), clickWindowPacket.ClickedItem)
				}
			} else {
				for i := 36; i <= 44; i++ {

					item := p.Inventory.GetDirectSlot(i)
					if item.Material == material.Air {
						clickWindowPacket.ClickedItem.Amount = uint8(toAdd)
						p.Inventory.SetDirectSlot(i, clickWindowPacket.ClickedItem)
						toAdd -= toAdd
						break
					}
					if itemutil.IsEqual(item, clickWindowPacket.ClickedItem) {
						space := int(item.Material.GetStack()) - int(item.Amount)
						if space < 0 {
							continue
						}
						if space > toAdd {
							space = toAdd
						}
						item.Amount += uint8(space)
						p.Inventory.SetDirectSlot(i, item)
						toAdd -= space
						if toAdd <= 0 {
							break
						}
					}
				}
				if toAdd > 0 {
					clickWindowPacket.ClickedItem.Amount = uint8(toAdd)
					p.Inventory.SetDirectSlot(int(clickWindowPacket.Slot), clickWindowPacket.ClickedItem)
				}
			}
		}
		if clickWindowPacket.Mode == 2 {
			selectedItem := p.Inventory.GetDirectSlot(int(clickWindowPacket.Slot))
			movedItem := p.Inventory.GetDirectSlot(36 + int(clickWindowPacket.Button))
			p.Inventory.SetDirectSlot(int(clickWindowPacket.Slot), movedItem)
			p.Inventory.SetDirectSlot(36+int(clickWindowPacket.Button), selectedItem)
		}
	}
}

type PlayCloseWindowHandler struct{}

func (h *PlayCloseWindowHandler) Handle(p *connplayer.ConnectedPlayer, protoPacket protocol.Packet) {
	closeWindowPacket, _ := protoPacket.(*packet.PacketPlayCloseWindow)
	if closeWindowPacket.WindowID != 0 {
		p.OpenedInventory = nil
	}
	p.ItemOnCursor = slot.SlotItem{Material: material.Air}
}

type PlayPlayerDiggingHandler struct {
	Server server.Server
}

func (h *PlayPlayerDiggingHandler) Handle(p *connplayer.ConnectedPlayer, protoPacket protocol.Packet) {
	diggingPacket, _ := protoPacket.(*packet.PacketPlayPlayerDigging)
	if diggingPacket.Status == types.FinishedDigging {
		// Break event
		instance := h.Server.GetInstanceFromUUID(p.UUID())
		block := instance.World.GetBlock(diggingPacket.Location.X, diggingPacket.Location.Y, diggingPacket.Location.Z)
		breakEvent := &events.PlayerBreakBlockEvent{
			Player:   p,
			Block:    block,
			Location: diggingPacket.Location,
			Allowed:  true,
		}
		h.Server.Event().Fire(breakEvent)
		if !breakEvent.Allowed {
			p.WritePacket(&packet.PacketPlayBlockChange{
				Location: diggingPacket.Location,
				Type:     block.GetFullID(),
			})
			return
		}
		blockChangePacket := &packet.PacketPlayBlockChange{
			Location: diggingPacket.Location,
			Type:     0,
		}
		instance.World.SetBlockByID(diggingPacket.Location.X, diggingPacket.Location.Y, diggingPacket.Location.Z, 0)
		blockChangePacketPrepared := socket.Prepare(blockChangePacket)
		for player := range instance.Players.All() {
			player.WritePrepared(blockChangePacketPrepared)
		}
	} else if diggingPacket.Status == types.ShootArrowOrFinishEating {
		instance := h.Server.GetInstanceFromUUID(p.UUID())
		heldItem := p.Inventory.GetHeldItem()
		if material.IsSword(heldItem.Material) || heldItem.Material == material.Bow {
			// Send blocking packet
			p.SetBlocking(false)
			metadataPacket := &packet.PacketPlayEntityMetadata{
				EntityID: p.ID(),
				Metadata: p.GetMetadata(),
			}
			if heldItem.Material == material.Bow {
				if !p.BowDrawStart.IsZero() {
					p.BowCharge = float32(min(1, time.Since(p.BowDrawStart).Seconds()))
					p.BowDrawStart = time.Time{}
				}
				if p.PlayerInventory().HasItem(material.Arrow) {
					shootEvent := &events.PlayerShootBowEvent{
						Player:  p,
						Force:   p.BowCharge,
						Allowed: true,
					}
					h.Server.Event().Fire(shootEvent)
					if !shootEvent.Allowed {
						p.UpdateInventory()
					}
				}
				p.BowCharge = 0
			}
			metadataPacketPrepared := socket.Prepare(metadataPacket)
			for player := range instance.Players.All() {
				if player.UUID() != p.UUID() {
					player.WritePrepared(metadataPacketPrepared)
				}
			}
		}
	}
}

type PlayBlockPlacementHandler struct {
	Server server.Server
}

func (h *PlayBlockPlacementHandler) Handle(p *connplayer.ConnectedPlayer, protoPacket protocol.Packet) {
	blockPlacementPacket, _ := protoPacket.(*packet.PacketPlayBlockPlacement)
	action := types.ClickActionRightClickBlock
	instance := h.Server.GetInstanceFromUUID(p.UUID())
	var blockIDAt int
	if blockPlacementPacket.Face == 0xff {
		previous := p.LastPlacementPacket
		if previous == nil || previous.HeldItem.Material != blockPlacementPacket.HeldItem.Material {
			action = types.ClickActionRightClickAir
			blockIDAt = -1
		} else {
			p.LastPlacementPacket = nil
			return
		}
	} else {
		blockIDAt = instance.World.GetBlock(blockPlacementPacket.Location.X, blockPlacementPacket.Location.Y, blockPlacementPacket.Location.Z).GetFullID()
	}
	if material.IsSword(blockPlacementPacket.HeldItem.Material) || (blockPlacementPacket.HeldItem.Material == material.Bow && p.PlayerInventory().HasItem(material.Arrow)) {
		// Send blocking packet
		// Deep copying the metadata
		removeBlockingMetadata := make(metadata.MetadataMap)
		for k, v := range p.GetMetadata() {
			if k == metadata.MetadataIndexStatus {
				var status uint8 = 0
				status, _ = v.(uint8)
				removeBlockingMetadata[k] = status & ^metadata.StatusFlagBlocking
			}
			removeBlockingMetadata[k] = v
		}
		removeBlockingPacket := &packet.PacketPlayEntityMetadata{
			EntityID: p.ID(),
			Metadata: removeBlockingMetadata,
		}

		p.SetBlocking(true)
		metadataPacket := &packet.PacketPlayEntityMetadata{
			EntityID: p.ID(),
			Metadata: p.GetMetadata(),
		}
		// Charge is measured from this moment when the arrow is shot
		// (0 to 1 over a second), instead of by a goroutine counting up.
		p.BowCharge = 0
		p.BowDrawStart = time.Now()
		metadataPacketPrepared := socket.Prepare(metadataPacket)
		removeBlockingPacketPrepared := socket.Prepare(removeBlockingPacket)
		for player := range instance.Players.All() {
			if player.UUID() != p.UUID() {
				player.WritePrepared(removeBlockingPacketPrepared)
			}
		}
		// Send the blocking metadata a moment later, on the instance's
		// goroutine (one task, not one goroutine per player).
		instance.RunAfter(50*time.Millisecond, func() {
			for player := range instance.Players.All() {
				if player.UUID() != p.UUID() {
					player.WritePrepared(metadataPacketPrepared)
				}
			}
		})
	}
	p.LastPlacementPacket = blockPlacementPacket
	if owner := p.Owner(); owner != nil {
		go func() { // forget it after 2 ticks, on the instance's goroutine
			time.Sleep(100 * time.Millisecond)
			owner.Execute(func() {
				if p.LastPlacementPacket == blockPlacementPacket {
					p.LastPlacementPacket = nil
				}
			})
		}()
	}
	// TODO: Placaement
	h.Server.Event().Fire(&events.PlayerInteractEvent{
		Player:          p,
		Slot:            p.PlayerInventory().GetHeldItem(),
		Action:          action,
		BlockAt:         blockIDAt,
		BlockAtLocation: blockPlacementPacket.Location,
	})
}

type PlayHeldItemChangeHandler struct {
	Server server.Server
}

func (h *PlayHeldItemChangeHandler) Handle(p *connplayer.ConnectedPlayer, protoPacket protocol.Packet) {
	heldItemChange, _ := protoPacket.(*packet.PacketPlayHeldItemChange)
	slotChangeEvent := &events.PlayerHeldItemChangeEvent{
		Player:       p,
		PreviousSlot: p.PlayerInventory().HeldSlot,
		CurrentSlot:  heldItemChange.Slot,
		Allowed:      true,
	}
	p.SetBlocking(false)
	p.BowCharge = 0
	p.BowDrawStart = time.Time{}
	h.Server.Event().Fire(slotChangeEvent)
	if !slotChangeEvent.Allowed {
		p.WritePacket(&packet.PacketPlayHeldItemChange{
			Slot: p.PlayerInventory().HeldSlot,
		})
		return
	}
	p.PlayerInventory().SetHeldItemSlot(heldItemChange.Slot)
	instance := h.Server.GetInstanceFromUUID(p.UUID())
	entityEquipmentPacket := &packet.PacketPlayEntityEquipment{
		EntityID: p.ID(),
		Slot:     types.EquipmentSlotHeldItem,
		Item:     p.PlayerInventory().GetHeldItem(),
	}
	entityEquipmentPacketPrepared := socket.Prepare(entityEquipmentPacket)
	for player := range instance.Players.All() {
		if player.UUID() != p.UUID() {
			player.WritePrepared(entityEquipmentPacketPrepared)
		}
	}
}

type PlayTabCompleteHandler struct {
	Server server.Server
}

func (h *PlayTabCompleteHandler) Handle(p *connplayer.ConnectedPlayer, protoPacket protocol.Packet) {
	tabCompletePacket, _ := protoPacket.(*packet.PacketPlayTabCompleteServer)
	if len(tabCompletePacket.Text) == 0 {
		return
	}
	// TODO: fire tab complete event
	splitString := strings.Split(tabCompletePacket.Text, "")
	if splitString[0] != "/" {
		return
	}
	splitString = splitString[1:] // remove the first slash
	splitCmd := strings.Split(strings.Join(splitString, ""), " ")
	cmdText := splitCmd[0]
	args := splitCmd[1:]
	if len(args) == 0 {
		return
	}
	cmd, err := h.Server.Command().GetCommand(cmdText)
	if err != nil {
		// not found
		return
	}
	suggestions := cmd.Suggest(command.SimpleCommandInvocation{
		Arguments: args,
		Source:    p,
	})
	p.WritePacket(&packet.PacketPlayTabComplete{
		Matches: suggestions,
	})
}
