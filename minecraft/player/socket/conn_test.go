package socket

import (
	"bufio"
	"bytes"
	"log/slog"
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
	"github.com/f-alotaibi/sealantern/minecraft/world/metadata"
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

// discardConn accepts every write instantly.
type discardConn struct{ net.Conn }

func (discardConn) Write(b []byte) (int, error)      { return len(b), nil }
func (discardConn) SetWriteDeadline(time.Time) error { return nil }
func (discardConn) SetReadDeadline(time.Time) error  { return nil }
func (discardConn) Close() error                     { return nil }
func (discardConn) RemoteAddr() net.Addr             { return &net.TCPAddr{} }

func setFlushDelay(d time.Duration) func() {
	old := FlushDelay
	FlushDelay = d
	return func() { FlushDelay = old }
}

func TestWritePacketSteadyStateAllocations(t *testing.T) {
	defer setFlushDelay(0)()
	c := NewConn(discardConn{})
	defer c.Close()
	p := &packet.PacketPlayEntityRelativeMove{EntityID: 7, DeltaX: 1, DeltaY: 2, DeltaZ: 3, OnGround: true}
	for range 100 { // warm up the reusable buffers
		c.WritePacket(p)
	}
	if allocs := testing.AllocsPerRun(1000, func() { c.WritePacket(p) }); allocs > 1 {
		t.Errorf("WritePacket allocates %.1f times per packet, want at most 1", allocs)
	}
}

// Packets sent within the flush window go out in one write.
func TestFlushWindowCoalescesWrites(t *testing.T) {
	defer setFlushDelay(50 * time.Millisecond)()
	fc := &countingConn{release: make(chan struct{})}
	close(fc.release)
	c := NewConn(fc)
	defer c.Close()
	for i := range 10 {
		c.WritePacket(&packet.PacketStatusPing{Time: uint64(i)})
		time.Sleep(time.Millisecond)
	}
	time.Sleep(150 * time.Millisecond)
	fc.mu.Lock()
	defer fc.mu.Unlock()
	if fc.data.Len() != 10*10 {
		t.Fatalf("wrote %d bytes, want 100", fc.data.Len())
	}
	if fc.writes > 2 {
		t.Errorf("10 packets within the flush window took %d writes, want at most 2", fc.writes)
	}
}

// A disconnect must not wait for the flush window.
func TestDisconnectIsNotDelayedByFlushWindow(t *testing.T) {
	defer setFlushDelay(10 * time.Second)()
	server, cl := net.Pipe()
	defer cl.Close()
	c := NewConn(server)
	defer c.Close()
	c.State = types.PLAY
	start := time.Now()
	c.Disconnect(nil)
	cl.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := stream.ReadFrame(bufio.NewReader(cl), false, 0); err != nil {
		t.Fatalf("no disconnect packet: %v", err)
	}
	if waited := time.Since(start); waited > time.Second {
		t.Fatalf("disconnect packet arrived after %v", waited)
	}
}

// A prepared packet is encoded once, when prepared, and sends exactly the
// bytes WritePacket would, with or without compression.
func TestPreparedMatchesWritePacket(t *testing.T) {
	defer setFlushDelay(0)()
	old := config.LanternConfig.Threshold
	config.LanternConfig.Threshold = 64
	defer func() { config.LanternConfig.Threshold = old }()

	for _, compressed := range []bool{false, true} {
		for _, msg := range []string{"short", strings.Repeat("long enough to compress ", 20)} {
			p := &packet.PacketStatusResponse{Response: msg}
			prepared := Prepare(p)
			p.Response = "changed after prepare"

			want := sent(t, compressed, func(c *Conn) { c.WritePacket(&packet.PacketStatusResponse{Response: msg}) })
			got := sent(t, compressed, func(c *Conn) {
				if err := c.WritePrepared(prepared); err != nil {
					t.Fatal(err)
				}
			})
			if !bytes.Equal(got, want) {
				t.Errorf("compressed=%v len=%d: prepared bytes differ from WritePacket", compressed, len(msg))
			}
		}
	}
}

// sent returns the bytes a connection writes for one call of write.
func sent(t *testing.T, compressed bool, write func(*Conn)) []byte {
	t.Helper()
	fc := &countingConn{release: make(chan struct{})}
	close(fc.release)
	c := NewConn(fc)
	defer c.Close()
	c.Compression = compressed
	write(c)
	for deadline := time.Now().Add(time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		fc.mu.Lock()
		n := fc.data.Len()
		fc.mu.Unlock()
		if n > 0 {
			break
		}
	}
	time.Sleep(10 * time.Millisecond)
	fc.mu.Lock()
	defer fc.mu.Unlock()
	return bytes.Clone(fc.data.Bytes())
}

// A connection must not keep buffers sized for its largest burst (the
// chunk data sent at join) for the rest of its life.
func TestBuffersShrinkAfterBurst(t *testing.T) {
	defer setFlushDelay(0)()
	c := NewConn(discardConn{})
	defer c.Close()

	c.WritePacket(&packet.PacketStatusResponse{Response: strings.Repeat("x", 200<<10)})
	for range 50 {
		c.WritePacket(&packet.PacketStatusPing{Time: 1})
		time.Sleep(time.Millisecond)
	}
	time.Sleep(20 * time.Millisecond)

	c.writeMu.Lock()
	scratch := c.scratch.Cap()
	c.writeMu.Unlock()
	c.outMu.Lock()
	pending := cap(c.pending)
	c.outMu.Unlock()
	const limit = 16 << 10
	if scratch > limit || pending > limit {
		t.Errorf("after a 200 KiB burst, scratch=%d KiB pending=%d KiB retained; want at most %d KiB each",
			scratch>>10, pending>>10, limit>>10)
	}
}

func TestAllowPacketEnforcesRate(t *testing.T) {
	old := packetWindow
	packetWindow = 2 * time.Second
	defer func() { packetWindow = old }()
	c := NewConn(discardConn{})
	defer c.Close()
	// 10 packets/s over a 2 s window: 20 allowed, the 21st is not.
	for i := range 20 {
		if !c.AllowPacket(10) {
			t.Fatalf("packet %d refused within the budget", i+1)
		}
	}
	if c.AllowPacket(10) {
		t.Fatal("packet beyond the budget allowed")
	}
	if !NewConn(discardConn{}).AllowPacket(0) {
		t.Fatal("0 must mean unlimited")
	}
}

// A packet whose encoding panics (here: metadata holding an int where the
// protocol needs a byte, an easy mistake for library users) must return
// an error, not panic. Broadcasts encode on the sender's goroutine, so a
// panic would drop the sender's connection.
func TestEncodePanicBecomesError(t *testing.T) {
	c := NewConn(discardConn{})
	defer c.Close()
	c.State = types.PLAY
	bad := &packet.PacketPlayEntityMetadata{EntityID: 1, Metadata: metadata.MetadataMap{metadata.MetadataIndexStatus: 1}}
	if err := c.WritePacket(bad); err == nil {
		t.Error("WritePacket: expected an error")
	}
	if err := c.WritePrepared(Prepare(bad)); err == nil {
		t.Error("WritePrepared: expected an error")
	}
}

// Decoders that leave bytes unread usually have a bug; log it at debug level.
func TestUnreadBytesAreLogged(t *testing.T) {
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	defer slog.SetDefault(old)

	c, send := pipe(t)
	c.State = types.STATUS
	send(frame(0x01, []byte{0, 0, 0, 0, 0, 0, 0, 1}, []byte{9, 9, 9}))
	if _, _, err := c.ReadPacket(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(logs.String(), "unread") {
		t.Errorf("no log about the 3 unread bytes; got: %s", logs.String())
	}
}

// Encoding a large chunk packet used to grow its buffer by repeated
// doubling, from scratch every time (about 3.5x the packet size in
// allocations). With a size hint and pooled large buffers, steady state
// costs little more than the one copy into the send buffer.
func TestLargePacketEncodingAllocations(t *testing.T) {
	defer setFlushDelay(0)()
	data := bytes.Repeat([]byte{1}, 64<<10)
	bulk := &packet.PacketPlayMapChunkBulk{Skylight: true}
	for i := range 16 { // 16 chunks of 64 KiB: about 1 MiB
		bulk.Packets = append(bulk.Packets, packet.PacketPlayChunkData{X: int32(i), Data: data})
	}
	c := NewConn(discardConn{})
	defer c.Close()
	for range 3 {
		c.WritePacket(bulk) // warm up
	}
	time.Sleep(20 * time.Millisecond)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for range 10 {
		c.WritePacket(bulk)
		time.Sleep(5 * time.Millisecond) // let the writer drain
	}
	runtime.ReadMemStats(&after)
	per := (after.TotalAlloc - before.TotalAlloc) / 10
	if limit := uint64(1.5 * float64(16*len(data))); per > limit {
		t.Errorf("%d KiB allocated per 1 MiB packet, want under %d KiB", per>>10, limit>>10)
	}
}
