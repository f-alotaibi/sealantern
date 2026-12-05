package socket

import (
	"bytes"
	"net"
	"testing"
	"time"

	"github.com/f-alotaibi/sealantern/minecraft/protocol/packet"
	"github.com/f-alotaibi/sealantern/minecraft/protocol/stream"
	"github.com/f-alotaibi/sealantern/minecraft/types"
)

func init() { packet.InitRegistry() }

func varint(v int) []byte {
	var w stream.ProtocolWriter
	w.WriteVarInt(v)
	return w.Bytes()
}

func frame(id int, data ...[]byte) []byte {
	body := append(varint(id), bytes.Join(data, nil)...)
	return append(varint(len(body)), body...)
}

// pipe returns a server-side Conn and a function that writes raw bytes from the client.
func pipe(t *testing.T) (*Conn, func([]byte)) {
	t.Helper()
	server, client := net.Pipe()
	t.Cleanup(func() { server.Close(); client.Close() })
	return NewConn(server), func(b []byte) {
		go func() {
			client.SetWriteDeadline(time.Now().Add(time.Second))
			client.Write(b)
		}()
	}
}

func TestReadPacketNegativeStringLength(t *testing.T) {
	c, send := pipe(t)
	// Handshake: protocol 47, then an address string with length -1.
	send(append(varint(1+1+5), append(append(varint(0x00), varint(47)...), varint(-1)...)...))
	if _, _, err := c.ReadPacket(); err == nil {
		t.Fatal("expected error")
	}
}

func TestReadPacketSkipsUnknownWithoutDesync(t *testing.T) {
	c, send := pipe(t)
	c.State = types.STATUS
	// 0x7f is not a status packet; the ping after it must still decode.
	send(append(frame(0x7f, []byte{1, 2, 3}), frame(0x01, []byte{0, 0, 0, 0, 0, 0, 0, 42})...))
	id, pk, err := c.ReadPacket()
	if err != nil || pk != nil || id != 0x7f {
		t.Fatalf("unknown packet: id=%#x pk=%v err=%v", id, pk, err)
	}
	id, pk, err = c.ReadPacket()
	if err != nil {
		t.Fatal(err)
	}
	ping, ok := pk.(*packet.PacketStatusPing)
	if id != 0x01 || !ok || ping.Time != 42 {
		t.Fatalf("after unknown packet: id=%#x pk=%#v", id, pk)
	}
}

func TestReadPacketIgnoresTrailingBytes(t *testing.T) {
	c, send := pipe(t)
	c.State = types.STATUS
	// A ping with 3 extra bytes, then a second ping.
	send(append(frame(0x01, []byte{0, 0, 0, 0, 0, 0, 0, 1}, []byte{9, 9, 9}), frame(0x01, []byte{0, 0, 0, 0, 0, 0, 0, 2})...))
	for want := uint64(1); want <= 2; want++ {
		_, pk, err := c.ReadPacket()
		if err != nil {
			t.Fatal(err)
		}
		if ping := pk.(*packet.PacketStatusPing); ping.Time != want {
			t.Fatalf("ping %d: got %d", want, ping.Time)
		}
	}
}
