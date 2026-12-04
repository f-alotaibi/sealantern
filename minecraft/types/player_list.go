package types

import (
	"github.com/f-alotaibi/sealantern/minecraft/player/profile"
	"github.com/f-alotaibi/sealantern/pkg/component"
)

type PlayerListEntry struct {
	Profile     profile.PlayerProfile
	GameMode    Gamemode
	Ping        int
	DisplayName component.IChatComponent
}

type PlayerListAction uint8

const (
	PlayerListActionAddPlayer PlayerListAction = iota
	PlayerListActionUpdateGamemode
	PlayerListActionUpdateLatency
	PlayerListActionUpdateDisplayName
	PlayerListActionRemovePlayer
)
