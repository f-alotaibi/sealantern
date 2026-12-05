package player

import (
	"iter"
	"slices"
	"sync"
	"sync/atomic"
	"uuid"

	"github.com/f-alotaibi/sealantern/minecraft/player/connplayer"
)

type PlayerRegistry struct {
	playersMutex sync.RWMutex
	playerIDs    map[uuid.UUID]*connplayer.ConnectedPlayer // uuids map
	// snapshot is an immutable list of the players, replaced on every
	// register and unregister, so iterating needs no lock or copy.
	snapshot atomic.Pointer[[]*connplayer.ConnectedPlayer]
}

// refresh rebuilds the snapshot; the caller holds the write lock.
func (r *PlayerRegistry) refresh() {
	players := make([]*connplayer.ConnectedPlayer, 0, len(r.playerIDs))
	for _, p := range r.playerIDs {
		if p != nil {
			players = append(players, p)
		}
	}
	r.snapshot.Store(&players)
}

// All iterates over the players registered when it is called. It does not
// allocate or lock, so use it for broadcasts; players registered or
// removed during the iteration are not reflected in it.
func (r *PlayerRegistry) All() iter.Seq[*connplayer.ConnectedPlayer] {
	return func(yield func(*connplayer.ConnectedPlayer) bool) {
		snap := r.snapshot.Load()
		if snap == nil {
			return
		}
		for _, p := range *snap {
			if !yield(p) {
				return
			}
		}
	}
}

func NewPlayerRegistry() *PlayerRegistry {
	return &PlayerRegistry{
		playerIDs: map[uuid.UUID]*connplayer.ConnectedPlayer{},
	}
}

func (r *PlayerRegistry) RegisterPlayer(p *connplayer.ConnectedPlayer) bool {
	r.playersMutex.Lock()
	defer r.playersMutex.Unlock()

	if _, ok := r.playerIDs[p.UUID()]; ok {
		return false
	}
	r.playerIDs[p.UUID()] = p
	r.refresh()
	return true
}

func (r *PlayerRegistry) UnregisterPlayer(p *connplayer.ConnectedPlayer) bool {
	if p == nil {
		return false
	}
	r.playersMutex.Lock()
	defer r.playersMutex.Unlock()
	_, ok := r.playerIDs[p.UUID()]
	delete(r.playerIDs, p.UUID())
	r.refresh()
	return ok
}

func (r *PlayerRegistry) GetPlayerFromUUID(uuid uuid.UUID) *connplayer.ConnectedPlayer {
	r.playersMutex.RLock()
	defer r.playersMutex.RUnlock()
	player, ok := r.playerIDs[uuid]
	if ok {
		return player
	}
	return nil
}

func (r *PlayerRegistry) GetPlayerFromEID(eid int32) *connplayer.ConnectedPlayer {
	for player := range r.All() {
		if player.ID() == eid {
			return player
		}
	}
	return nil
}

// GetPlayers returns a copy of the player list. Prefer All for iterating.
func (r *PlayerRegistry) GetPlayers() []*connplayer.ConnectedPlayer {
	snap := r.snapshot.Load()
	if snap == nil {
		return []*connplayer.ConnectedPlayer{}
	}
	return slices.Clone(*snap)
}
