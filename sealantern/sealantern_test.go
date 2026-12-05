package sealantern

import (
	"bytes"
	"fmt"
	"net"
	"testing"
	"time"
	"uuid"

	"github.com/f-alotaibi/sealantern/minecraft/player"
	"github.com/f-alotaibi/sealantern/minecraft/player/socket"
	"github.com/f-alotaibi/sealantern/minecraft/protocol/packet"
	"github.com/f-alotaibi/sealantern/minecraft/protocol/packethandler"
	"github.com/f-alotaibi/sealantern/minecraft/protocol/stream"
	"github.com/f-alotaibi/sealantern/pkg/gameinstance"
)

func varint(v int) []byte {
	var w stream.ProtocolWriter
	w.WriteVarInt(v)
	return w.Bytes()
}

func frame(id int, data ...[]byte) []byte {
	body := append(varint(id), bytes.Join(data, nil)...)
	return append(varint(len(body)), body...)
}

func str(s string) []byte { return append(varint(len(s)), s...) }

// A panic while handling one connection must only drop that connection.
func TestHandlerPanicOnlyDropsConnection(t *testing.T) {
	c := &Core{} // no event manager: the status handler panics on Event().Fire
	packet.InitRegistry()
	packethandler.InitRegistry(c)

	server, client := net.Pipe()
	defer client.Close()
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.handleConnection(socket.NewConn(server), 1)
	}()

	client.SetDeadline(time.Now().Add(2 * time.Second))
	client.Write(frame(0x00, varint(47), str("localhost"), []byte{0x63, 0xdd}, varint(1)))
	client.Write(frame(0x00))

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("handleConnection did not return after the handler panicked")
	}
	if _, err := client.Read(make([]byte, 1)); err == nil {
		t.Error("connection still open after the panic")
	}
}

// Instances can be added while the server runs (e.g. a minigame starting
// a round) while connections and the tick loop iterate over them.
func TestAddGameInstanceWhileRunning(t *testing.T) {
	c := &Core{instances: map[string]*gameinstance.GameInstance{}}
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
				c.GetInstanceFromUUID(uuid.Nil())
			}
		}
	}()
	for i := range 500 {
		c.AddGameInstance(fmt.Sprint(i), &gameinstance.GameInstance{Players: player.NewPlayerRegistry()})
	}
	close(stop)
	<-done
}
