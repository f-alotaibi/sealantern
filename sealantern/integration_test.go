package sealantern

import (
	"context"
	"net"
	"testing"

	"github.com/f-alotaibi/sealantern/config"
	"github.com/f-alotaibi/sealantern/internal/probe"
	"github.com/f-alotaibi/sealantern/minecraft/player/connplayer"
	"github.com/f-alotaibi/sealantern/pkg/command"
)

// spawnCommand teleports the player to the first instance's spawn, like
// examples/basic; the probe's normal flow uses it.
type spawnCommand struct{ c *Core }

func (s spawnCommand) Execute(inv command.SimpleCommandInvocation) error {
	if p, ok := inv.Source.(*connplayer.ConnectedPlayer); ok {
		p.Teleport(s.c.GetGameInstance("lobby").World.Spawn)
	}
	return nil
}

func (spawnCommand) Suggest(command.SimpleCommandInvocation) []string { return nil }

// TestProbe runs the probe's hostile flow (every known attack must get its
// connection closed) and then its normal flow (status, login, chunks,
// /spawn) against in-process servers, with compression off and on.
func TestProbe(t *testing.T) {
	configs := map[string]func(*config.Config){
		"uncompressed": func(*config.Config) {},
		"compressed":   func(c *config.Config) { c.Compression, c.Threshold, c.CompressionLevel = true, 64, -1 },
	}
	for name, change := range configs {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			cfg := config.Config{InfoFowarding: config.InfoFowardingOfflineMode, MaxPacketsPerSecond: config.DefaultMaxPacketsPerSecond}
			change(&cfg)
			c, err := New(Options{Config: cfg})
			if err != nil {
				t.Fatal(err)
			}
			addLobby(c)
			if err := c.Command().Register("spawn", spawnCommand{c}); err != nil {
				t.Fatal(err)
			}
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			served := make(chan error, 1)
			go func() { served <- c.Serve(ctx, ln) }()
			defer func() {
				cancel()
				<-served
			}()

			addr := ln.Addr().String()
			if err := probe.Hostile(addr, t.Logf); err != nil {
				t.Fatal(err)
			}
			if err := probe.Normal(addr, t.Logf); err != nil {
				t.Fatal(err)
			}
		})
	}
}
