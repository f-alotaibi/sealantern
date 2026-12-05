package map_world

import (
	"bytes"
	"sync"
	"testing"

	"github.com/f-alotaibi/sealantern/minecraft/world"
	"github.com/f-alotaibi/sealantern/minecraft/world/chunk"
)

func newMap() *Map {
	return &Map{Dimension: world.OVERWORLD, ChunkMap: map[chunk.ChunkKey]*chunk.Chunk{}}
}

func TestBlocksAtNegativeCoordinates(t *testing.T) {
	m := newMap()
	cases := [][3]int{{-1, 64, -1}, {-16, 0, -17}, {-17, 255, 15}, {15, 64, -1}, {0, 0, 0}}
	for i, c := range cases {
		id := uint16((i + 1) << 4)
		m.SetBlockByID(c[0], c[1], c[2], id)
		if got := m.GetBlock(c[0], c[1], c[2]).GetFullID(); got != int(id) {
			t.Errorf("block at %v = %d, want %d", c, got, id)
		}
	}
	// -1 belongs to chunk -1, not chunk 0.
	if _, ok := m.ChunkMap[chunk.ChunkKey{X: -1, Z: -1}]; !ok {
		t.Error("chunk (-1,-1) not created for block (-1,_,-1)")
	}
	if got := m.GetBlock(0, 64, 0).GetFullID(); got != 0 {
		t.Errorf("block (0,64,0) = %d, want air: negative writes leaked into chunk 0", got)
	}
}

func TestOutOfRangeY(t *testing.T) {
	m := newMap()
	for _, y := range []int{-1, 256, 4095, -2048} {
		m.SetBlockByID(0, y, 0, 1<<4) // must not panic
		if got := m.GetBlock(0, y, 0).GetFullID(); got != 0 {
			t.Errorf("block at y=%d = %d, want air", y, got)
		}
	}
}

// Connections and the tick loop load chunks concurrently. Concurrent writes
// to a Go map are a fatal error that recover cannot catch.
func TestConcurrentChunkLoadsAreSafe(t *testing.T) {
	m := newMap()
	var wg sync.WaitGroup
	for g := range 4 {
		wg.Go(func() {
			for i := range 5000 {
				m.GetChunk(int32(g*100000+i), int32(i))
				m.SetBlockByID(g*1000+i, 64, i, 1<<4)
				m.GetBlock(i, 64, g*1000+i)
			}
		})
	}
	wg.Wait()
}

// Chunk wire data is cached; a block change must not leave the old data
// to be sent to players who load the chunk later.
func TestBlockChangeInvalidatesChunkData(t *testing.T) {
	m := newMap()
	m.SetBlockByID(1, 64, 1, 1<<4)
	c := m.GetChunk(0, 0)
	c.Reload(true)
	before, _ := c.Data()
	before = bytes.Clone(before)

	m.SetBlockByID(1, 64, 1, 0)
	if data, _ := c.Data(); len(data) != 0 && bytes.Equal(data, before) {
		t.Fatal("chunk still serves its data from before the block change")
	}
}

// A copy (e.g. one map per game instance) must be independent: block
// changes in either must never show up in the other.
func TestCopyIsIndependent(t *testing.T) {
	const stone, dirt, glass, wool = 1 << 4, 3 << 4, 20 << 4, 35 << 4
	original := newMap()
	// Two block types besides air give the section palette spare capacity.
	original.SetBlockByID(0, 64, 0, stone)
	original.SetBlockByID(1, 64, 0, dirt)

	cp := original.Copy()
	cp.SetBlockByID(2, 64, 0, glass)      // new block type in the copy
	original.SetBlockByID(3, 64, 0, wool) // different new block type in the original

	if got := cp.GetBlock(2, 64, 0).GetFullID(); got != glass {
		t.Errorf("copy's glass block reads as %d after editing the original", got)
	}
	if got := cp.GetBlock(3, 64, 0).GetFullID(); got != 0 {
		t.Errorf("original's edit appeared in the copy: %d", got)
	}
	if got := original.GetBlock(2, 64, 0).GetFullID(); got != 0 {
		t.Errorf("copy's edit appeared in the original: %d", got)
	}
}
