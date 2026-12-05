package entitymanager

import (
	"sync"
	"testing"
)

// Entity IDs are allocated from many goroutines (every login, NPCs,
// holograms); two entities must never share one.
func TestNextEIDIsUniqueUnderConcurrency(t *testing.T) {
	const goroutines, each = 8, 20000
	ids := make([][]int32, goroutines)
	var wg sync.WaitGroup
	for g := range goroutines {
		wg.Go(func() {
			for range each {
				ids[g] = append(ids[g], NextEID())
			}
		})
	}
	wg.Wait()
	seen := make(map[int32]bool, goroutines*each)
	for _, list := range ids {
		for _, id := range list {
			if seen[id] {
				t.Fatalf("entity ID %d handed out twice", id)
			}
			seen[id] = true
		}
	}
}
