package player

import (
	"net"
	"slices"
	"testing"

	"github.com/f-alotaibi/sealantern/minecraft/player/connplayer"
	"github.com/f-alotaibi/sealantern/minecraft/player/profile"
	"github.com/f-alotaibi/sealantern/minecraft/player/socket"
	"github.com/f-alotaibi/sealantern/pkg/uuidutil"
)

func newPlayer(t *testing.T, name string) *connplayer.ConnectedPlayer {
	t.Helper()
	server, client := net.Pipe()
	t.Cleanup(func() { server.Close(); client.Close() })
	id := uuidutil.GenerateOfflineUUID(name)
	return connplayer.NewconnPlayer(&profile.PlayerProfile{UUID: id, Name: name}, socket.NewConn(server), 1)
}

func names(r *PlayerRegistry) []string {
	var out []string
	for p := range r.All() {
		out = append(out, p.Username())
	}
	slices.Sort(out)
	return out
}

// All is used on hot paths (every movement packet is broadcast with it),
// so it must not allocate.
func TestAllDoesNotAllocate(t *testing.T) {
	r := NewPlayerRegistry()
	for _, n := range []string{"a", "b", "c"} {
		r.RegisterPlayer(newPlayer(t, n))
	}
	allocs := testing.AllocsPerRun(100, func() {
		for p := range r.All() {
			_ = p
		}
	})
	if allocs != 0 {
		t.Errorf("All allocates %.0f times per iteration, want 0", allocs)
	}
}

func TestAllReflectsRegisterAndUnregister(t *testing.T) {
	r := NewPlayerRegistry()
	a, b := newPlayer(t, "a"), newPlayer(t, "b")
	r.RegisterPlayer(a)
	r.RegisterPlayer(b)
	if got := names(r); !slices.Equal(got, []string{"a", "b"}) {
		t.Fatalf("after register: %v", got)
	}
	r.UnregisterPlayer(a)
	if got := names(r); !slices.Equal(got, []string{"b"}) {
		t.Fatalf("after unregister: %v", got)
	}
}

// Registering while iterating must not affect the iteration in progress.
func TestAllIteratesASnapshot(t *testing.T) {
	r := NewPlayerRegistry()
	r.RegisterPlayer(newPlayer(t, "a"))
	seen := 0
	for range r.All() {
		seen++
		r.RegisterPlayer(newPlayer(t, "late"))
	}
	if seen != 1 {
		t.Fatalf("iteration saw %d players, want 1", seen)
	}
	if got := names(r); !slices.Equal(got, []string{"a", "late"}) {
		t.Fatalf("after iteration: %v", got)
	}
}

// GetPlayers still returns a slice the caller owns.
func TestGetPlayersReturnsACopy(t *testing.T) {
	r := NewPlayerRegistry()
	r.RegisterPlayer(newPlayer(t, "a"))
	players := r.GetPlayers()
	players[0] = nil
	if got := names(r); !slices.Equal(got, []string{"a"}) {
		t.Fatalf("modifying GetPlayers' result changed the registry: %v", got)
	}
}
