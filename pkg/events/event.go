package events

import (
	"github.com/f-alotaibi/sealantern/minecraft/blocks"
	"github.com/f-alotaibi/sealantern/minecraft/player"
	"github.com/f-alotaibi/sealantern/minecraft/player/socket"
	"github.com/f-alotaibi/sealantern/minecraft/types"
	"github.com/f-alotaibi/sealantern/minecraft/world"
	"github.com/f-alotaibi/sealantern/pkg/component"
	"github.com/f-alotaibi/sealantern/pkg/gameinstance"
	"github.com/f-alotaibi/sealantern/pkg/inventory"
	"github.com/f-alotaibi/sealantern/pkg/npc"
	"github.com/f-alotaibi/sealantern/pkg/permission"
	"github.com/f-alotaibi/sealantern/pkg/slot"
)

type PlayerPreLoginResult uint8

const (
	AllowedPreLogin PlayerPreLoginResult = iota
	DeniedPreLogin
)

type PlayerPreLoginEvent struct {
	Connection     *socket.Conn
	PreLoginResult PlayerPreLoginResult
	Reason         component.IChatComponent
}

func (e *PlayerPreLoginEvent) Deny(component component.IChatComponent) {
	e.PreLoginResult = DeniedPreLogin
	e.Reason = component
}

func (e *PlayerPreLoginEvent) Allow(component component.IChatComponent) {
	e.PreLoginResult = AllowedPreLogin
	e.Reason = component
}

type PlayerPreJoinEvent struct {
	Player   player.IPlayer
	Instance *gameinstance.GameInstance
}

func (e *PlayerPreJoinEvent) SetInstance(instance *gameinstance.GameInstance) {
	e.Instance = instance
}

type PlayerJoinEvent struct {
	Player player.IPlayer
}

type PlayerQuitEvent struct {
	Player player.IPlayer
}

type PlayerKickEvent struct {
	Player player.IPlayer
	Reason string
}

type PlayerChatEvent struct {
	Player  player.IPlayer
	Message string
}

type PlayerMoveEvent struct {
	Player       player.IPlayer
	FromPosition world.Position
	ToPosition   world.Position
	OnGround     bool
	Allowed      bool
}

type PluginMessageEvent struct {
	Channel string
	Data    []byte
}

type PermissionSetupEvent struct {
	Subject     permission.Subject
	DefaultFunc permission.Func
	fn          permission.Func
}

func (p *PermissionSetupEvent) Func() permission.Func {
	if p.fn == nil {
		return p.DefaultFunc
	}
	return p.fn
}

func (p *PermissionSetupEvent) SetFunc(fn permission.Func) {
	if fn == nil {
		return
	}
	p.fn = fn
}

type PlayerDamageEvent struct {
	Victim   player.IPlayer
	Attacker player.IPlayer
	Allowed  bool
}

func (e *PlayerDamageEvent) SetAllowed(allowed bool) {
	e.Allowed = allowed
}

type ServerListPingEvent struct {
	ServerListPing *types.ServerListPing
	Allowed        bool
}

func (e *ServerListPingEvent) SetAllowed(allowed bool) {
	e.Allowed = allowed
}

type NpcInteractEvent struct {
	Player       player.IPlayer
	NPC          npc.NPC
	InteractType types.UseEntityType
}

type InventoryInteractEvent struct {
	Player         player.IPlayer
	Inventory      inventory.Inventory
	InteractedSlot uint16
	InteractedItem slot.SlotItem
	Allowed        bool
}

func (e *InventoryInteractEvent) SetAllowed(allowed bool) {
	e.Allowed = allowed
}

type PlayerBreakBlockEvent struct {
	Player   player.IPlayer
	Block    blocks.Block
	Location world.BlockPosition
	Allowed  bool
}

func (e *PlayerBreakBlockEvent) SetAllowed(allowed bool) {
	e.Allowed = allowed
}

type PlayerInteractEvent struct {
	Player          player.IPlayer
	Slot            slot.SlotItem
	Action          types.ClickAction
	BlockAt         int
	BlockAtLocation world.BlockPosition
}

type PlayerHeldItemChangeEvent struct {
	Player       player.IPlayer
	PreviousSlot uint8
	CurrentSlot  uint8
	Allowed      bool
}

func (e *PlayerHeldItemChangeEvent) SetAllowed(allowed bool) {
	e.Allowed = allowed
}

type PlayerSwitchInstanceEvent struct {
	Player           player.IPlayer
	PreviousInstance *gameinstance.GameInstance
	CurrentInstance  *gameinstance.GameInstance
}

type PlayerShootBowEvent struct {
	Player  player.IPlayer
	Force   float32
	Allowed bool
}

func (e *PlayerShootBowEvent) SetAllowed(allowed bool) {
	e.Allowed = allowed
}
