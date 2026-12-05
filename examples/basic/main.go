// Command basic runs a minimal SeaLantern server: one flat stone instance,
// chat broadcast, and a /spawn command.
//
// Run it from the repository root, since configuration is read from
// ./config.json:
//
//	go run ./examples/basic
//
// then connect with a 1.8.x client to localhost:25565.
package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/f-alotaibi/sealantern/config"
	"github.com/f-alotaibi/sealantern/minecraft/player"
	"github.com/f-alotaibi/sealantern/minecraft/player/connplayer"
	"github.com/f-alotaibi/sealantern/minecraft/types"
	"github.com/f-alotaibi/sealantern/minecraft/world"
	"github.com/f-alotaibi/sealantern/minecraft/world/chunk"
	"github.com/f-alotaibi/sealantern/minecraft/world/map_world"
	"github.com/f-alotaibi/sealantern/pkg/command"
	"github.com/f-alotaibi/sealantern/pkg/component"
	"github.com/f-alotaibi/sealantern/pkg/event"
	"github.com/f-alotaibi/sealantern/pkg/events"
	"github.com/f-alotaibi/sealantern/pkg/gameinstance"
	"github.com/f-alotaibi/sealantern/pkg/material"
	"github.com/f-alotaibi/sealantern/sealantern"
)

const platformRadius = 24

func main() {
	cfg, err := config.Load("config.json")
	if err != nil {
		slog.Error("loading config", "err", err)
		os.Exit(1)
	}
	server, err := sealantern.New(sealantern.Options{Config: cfg})
	if err != nil {
		slog.Error("creating server", "err", err)
		os.Exit(1)
	}

	lobby := &gameinstance.GameInstance{
		World:      flatWorld(),
		Gamemode:   types.CREATIVE,
		Difficulty: world.PEACEFUL,
		Players:    player.NewPlayerRegistry(),
	}
	if err := server.AddGameInstance("lobby", lobby); err != nil {
		panic(err)
	}

	// Every player that logs in joins the lobby.
	event.Subscribe(server.Event(), 0, func(e *events.PlayerPreJoinEvent) {
		e.SetInstance(lobby)
	})

	event.Subscribe(server.Event(), 0, func(e *events.PlayerJoinEvent) {
		e.Player.SendMessage(component.ChatMessage("Welcome to SeaLantern! Try /spawn"))
	})

	// The server does not broadcast chat by itself.
	event.Subscribe(server.Event(), 0, func(e *events.PlayerChatEvent) {
		msg := component.ChatMessage("<" + e.Player.Username() + "> " + e.Message)
		for p := range server.GetPlayerRegistry().All() {
			p.SendMessage(msg)
		}
	})

	if err := server.Command().Register("spawn", spawnCommand{lobby}); err != nil {
		panic(err)
	}

	// Ctrl-C or SIGTERM shuts down gracefully: players are told the
	// server is closing before connections are dropped.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := server.Start(ctx); err != nil {
		slog.Error("server failed", "err", err)
		os.Exit(1)
	}
}

// flatWorld builds a stone platform centred on the origin, spanning
// negative and positive chunk coordinates.
func flatWorld() *map_world.Map {
	m := &map_world.Map{
		Spawn:     world.Position{X: 0.5, Y: 65, Z: 0.5},
		Dimension: world.OVERWORLD,
		ChunkMap:  make(map[chunk.ChunkKey]*chunk.Chunk),
	}
	stone := uint16(material.Stone.GetID()) << 4
	for x := -platformRadius; x < platformRadius; x++ {
		for z := -platformRadius; z < platformRadius; z++ {
			m.SetBlockByID(x, 64, z, stone)
		}
	}
	// Chunks cache their encoded data; rebuild it after editing blocks.
	for _, c := range m.ChunkMap {
		c.Reload(true)
	}
	return m
}

type spawnCommand struct {
	instance *gameinstance.GameInstance
}

func (c spawnCommand) Execute(inv command.SimpleCommandInvocation) error {
	p, ok := inv.Source.(*connplayer.ConnectedPlayer)
	if !ok {
		return nil
	}
	p.Teleport(c.instance.World.Spawn)
	return nil
}

func (spawnCommand) Suggest(command.SimpleCommandInvocation) []string { return nil }
