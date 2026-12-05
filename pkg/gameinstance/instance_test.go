package gameinstance

import (
	"fmt"
	"net"
	"testing"
	"time"

	"github.com/f-alotaibi/sealantern/minecraft/player"
	"github.com/f-alotaibi/sealantern/minecraft/player/connplayer"
	"github.com/f-alotaibi/sealantern/minecraft/player/profile"
	"github.com/f-alotaibi/sealantern/minecraft/player/socket"
	"github.com/f-alotaibi/sealantern/minecraft/protocol/packet"
	"github.com/f-alotaibi/sealantern/minecraft/world"
	"github.com/f-alotaibi/sealantern/minecraft/world/chunk"
	"github.com/f-alotaibi/sealantern/minecraft/world/map_world"
	"github.com/f-alotaibi/sealantern/pkg/uuidutil"
)

type discardConn struct{ net.Conn }

func (discardConn) Write(b []byte) (int, error)      { return len(b), nil }
func (discardConn) SetWriteDeadline(time.Time) error { return nil }
func (discardConn) SetReadDeadline(time.Time) error  { return nil }
func (discardConn) Close() error                     { return nil }
func (discardConn) RemoteAddr() net.Addr             { return &net.TCPAddr{} }

// The tick loop sends chunks to every player in the instance while a
// login goroutine is joining a new player, which also sends its chunks.
func TestJoinWhileTicking(t *testing.T) {
	packet.InitRegistry()
	m := &map_world.Map{Spawn: world.Position{X: 8, Y: 65, Z: 8}, Dimension: world.OVERWORLD, ChunkMap: map[chunk.ChunkKey]*chunk.Chunk{}}
	instance := &GameInstance{World: m, Players: player.NewPlayerRegistry()}

	stop := make(chan struct{})
	ticked := make(chan struct{})
	go func() {
		defer close(ticked)
		for {
			select {
			case <-stop:
				return
			default:
				instance.Tick()
			}
		}
	}()
	for i := range 300 {
		name := fmt.Sprint("p", i)
		id := uuidutil.GenerateOfflineUUID(name)
		p := connplayer.NewconnPlayer(&profile.PlayerProfile{UUID: id, Name: name}, socket.NewConn(discardConn{}), int32(i+1))
		if err := instance.JoinPlayer(p); err != nil {
			t.Fatal(err)
		}
	}
	close(stop)
	<-ticked
}
