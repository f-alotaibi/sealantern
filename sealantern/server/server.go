package server

import (
	"github.com/f-alotaibi/sealantern/config"
	"uuid"

	"github.com/f-alotaibi/sealantern/minecraft/player"
	"github.com/f-alotaibi/sealantern/pkg/command"
	"github.com/f-alotaibi/sealantern/pkg/gameinstance"

	"github.com/f-alotaibi/sealantern/pkg/event"
)

type Server interface {
	GetPlayerRegistry() *player.PlayerRegistry
	Event() event.Manager
	Command() *command.Manager
	GetInstanceFromUUID(uuid.UUID) *gameinstance.GameInstance
	Brand() string
	// Config returns the server's configuration. Treat it as read-only.
	Config() *config.Config
}
