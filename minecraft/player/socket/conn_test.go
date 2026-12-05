package socket

import (
	"bufio"
	"bytes"
	"net"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/f-alotaibi/sealantern/config"
	"github.com/f-alotaibi/sealantern/minecraft/protocol/packet"
	"github.com/f-alotaibi/sealantern/minecraft/protocol/stream"
	"github.com/f-alotaibi/sealantern/minecraft/types"
	"github.com/f-alotaibi/sealantern/pkg/nbt"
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

func TestIdleConnectionTimesOut(t *testing.T) {
	defer setTimeouts(100*time.Millisecond, time.Second)()
	c, _ := pipe(t)
	start := time.Now()
	if _, _, err := c.ReadPacket(); err == nil {
		t.Fatal("expected a timeout error")
	}
	if waited := time.Since(start); waited > time.Second {
		t.Fatalf("timed out after %v, want about 100ms", waited)
	}
}

func setTimeouts(read, write time.Duration) func() {
	oldRead, oldWrite := readTimeout, writeTimeout
	readTimeout, writeTimeout = read, write
	return func() { readTimeout, writeTimeout = oldRead, oldWrite }
}

// The client side of a net.Pipe never reads, so every write would block.
func TestWritePacketDoesNotBlockOnSlowClient(t *testing.T) {
	server, client := net.Pipe()
	defer client.Close()
	c := NewConn(server)
	defer c.Close()
	c.State = types.STATUS

	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 20 {
			c.WritePacket(&packet.PacketStatusPing{Time: 1})
		}
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("WritePacket blocked on a client that is not reading")
	}
}

func TestSlowClientIsDroppedWhenQueueIsFull(t *testing.T) {
	defer setMaxQueued(64)()
	server, client := net.Pipe()
	defer client.Close()
	c := NewConn(server)
	defer c.Close()

	for range 20 { // 20 pings are far more than 64 bytes
		c.WritePacket(&packet.PacketStatusPing{Time: 1})
	}
	if c.Active() {
		t.Fatal("connection still active after its send queue overflowed")
	}
	client.SetReadDeadline(time.Now().Add(time.Second))
	buf := make([]byte, 4096)
	for {
		if _, err := client.Read(buf); err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				t.Fatal("socket not closed after the send queue overflowed")
			}
			return
		}
	}
}

func setMaxQueued(n int64) func() {
	old := maxQueuedBytes
	maxQueuedBytes = n
	return func() { maxQueuedBytes = old }
}

func TestWritePacketReturnsEncodingError(t *testing.T) {
	server, client := net.Pipe()
	defer client.Close()
	c := NewConn(server)
	defer c.Close()
	bad := nbt.Compound{"l": nbt.List{nbt.Int(1), nbt.String("mixed")}}
	if err := c.WritePacket(&packet.PacketPlayUpdateEntityNBT{Tag: bad}); err == nil {
		t.Fatal("expected the encoding error to be returned")
	}
}

func TestWritePacketCompressedRoundTrip(t *testing.T) {
	old := config.LanternConfig.Threshold
	config.LanternConfig.Threshold = 64
	defer func() { config.LanternConfig.Threshold = old }()

	server, client := net.Pipe()
	defer client.Close()
	c := NewConn(server)
	defer c.Close()
	c.Compression = true

	msgs := []string{"short", strings.Repeat("long enough to compress ", 20)}
	go func() {
		for _, m := range msgs {
			c.WritePacket(&packet.PacketStatusResponse{Response: m})
		}
	}()
	client.SetReadDeadline(time.Now().Add(2 * time.Second))
	r := bufio.NewReader(client)
	for _, m := range msgs {
		body, err := stream.ReadFrame(r, true, 64)
		if err != nil {
			t.Fatal(err)
		}
		want := append([]byte{0x00}, append(varint(len(m)), m...)...)
		if !bytes.Equal(body, want) {
			t.Fatalf("got % x\nwant % x", body, want)
		}
	}
}

// Disconnect is called from other goroutines (kicks, duplicate logins)
// while the connection's own goroutine is reading.
func TestDisconnectFromAnotherGoroutine(t *testing.T) {
	c, send := pipe(t)
	c.State = types.STATUS
	for range 50 {
		send(frame(0x01, []byte{0, 0, 0, 0, 0, 0, 0, 1}))
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for c.Active() {
			if _, _, err := c.ReadPacket(); err != nil {
				return
			}
		}
	}()
	c.Disconnect(nil)
	<-done
}

func TestKeepAliveTracking(t *testing.T) {
	c, _ := pipe(t)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 1; i <= 100; i++ {
			c.ExpectKeepAlive(i)
		}
	}()
	for i := 1; i <= 100; i++ {
		c.AckKeepAlive(i)
	}
	<-done
	c.ExpectKeepAlive(7)
	if c.AckKeepAlive(8) {
		t.Error("acknowledged the wrong keepalive ID")
	}
	if !c.AckKeepAlive(7) {
		t.Error("did not acknowledge the expected keepalive ID")
	}
}

// countingConn records every Write; the first one blocks until release is
// closed, so packets pile up behind it like they do under load.
type countingConn struct {
	net.Conn
	release chan struct{}
	mu      sync.Mutex
	writes  int
	data    bytes.Buffer
	first   sync.Once
}

func (c *countingConn) Write(b []byte) (int, error) {
	c.first.Do(func() { <-c.release })
	c.mu.Lock()
	defer c.mu.Unlock()
	c.writes++
	return c.data.Write(b)
}

func (c *countingConn) SetWriteDeadline(time.Time) error { return nil }
func (c *countingConn) SetReadDeadline(time.Time) error  { return nil }
func (c *countingConn) Close() error                     { return nil }

// Packets that queue up while a write is in progress must go out together
// in one write, not one system call per packet.
func TestQueuedPacketsAreWrittenTogether(t *testing.T) {
	fc := &countingConn{release: make(chan struct{})}
	c := NewConn(fc)
	defer c.Close()

	var want bytes.Buffer
	for i := range 100 {
		p := &packet.PacketStatusPing{Time: uint64(i)}
		if err := c.WritePacket(p); err != nil {
			t.Fatal(err)
		}
		want.Write(frame(0x01, []byte{0, 0, 0, 0, 0, 0, 0, byte(i)}))
	}
	close(fc.release)

	deadline := time.Now().Add(2 * time.Second)
	for {
		fc.mu.Lock()
		got, writes := fc.data.Len(), fc.writes
		fc.mu.Unlock()
		if got == want.Len() {
			if writes > 3 {
				t.Errorf("100 queued packets took %d writes, want at most 3", writes)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("only %d of %d bytes written", got, want.Len())
		}
		time.Sleep(5 * time.Millisecond)
	}
	fc.mu.Lock()
	defer fc.mu.Unlock()
	if !bytes.Equal(fc.data.Bytes(), want.Bytes()) {
		t.Error("bytes on the wire differ from the packets in order")
	}
}

// An idle connection should cost little memory; the send queue must not
// preallocate room for thousands of packets.
func TestNewConnIsSmall(t *testing.T) {
	const n = 200
	conns := make([]*Conn, 0, n)
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	for range n {
		server, client := net.Pipe()
		defer client.Close()
		conns = append(conns, NewConn(server))
	}
	runtime.ReadMemStats(&after)
	for _, c := range conns {
		c.Close()
	}
	// net.Pipe itself allocates a little; bufio's 4 KiB reader dominates.
	if per := (after.TotalAlloc - before.TotalAlloc) / n; per > 16<<10 {
		t.Errorf("NewConn allocates %d KiB per connection, want under 16 KiB", per>>10)
	}
}
