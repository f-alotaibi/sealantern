package sealantern

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/f-alotaibi/sealantern/config"
	"github.com/f-alotaibi/sealantern/minecraft/player"
	"github.com/f-alotaibi/sealantern/minecraft/protocol/stream"
	"github.com/f-alotaibi/sealantern/minecraft/types"
	"github.com/f-alotaibi/sealantern/minecraft/world"
	"github.com/f-alotaibi/sealantern/minecraft/world/chunk"
	"github.com/f-alotaibi/sealantern/minecraft/world/map_world"
	"github.com/f-alotaibi/sealantern/pkg/component"
	"github.com/f-alotaibi/sealantern/pkg/event"
	"github.com/f-alotaibi/sealantern/pkg/events"
	"github.com/f-alotaibi/sealantern/pkg/gameinstance"
)

// addLobby gives c one small instance that every player joins.
func addLobby(c *Core) {
	m := &map_world.Map{Spawn: world.Position{Y: 65}, Dimension: world.OVERWORLD, ChunkMap: map[chunk.ChunkKey]*chunk.Chunk{}}
	m.SetBlockByID(0, 64, 0, 1<<4)
	for _, ch := range m.ChunkMap {
		ch.Reload(true)
	}
	lobby := &gameinstance.GameInstance{World: m, Gamemode: types.CREATIVE, Players: player.NewPlayerRegistry()}
	c.AddGameInstance("lobby", lobby)
	event.Subscribe(c.Event(), 0, func(e *events.PlayerPreJoinEvent) { e.SetInstance(lobby) })
}

// testServer runs a server with one lobby instance on a loopback listener.
// Limits and quotas are off unless a change turns them on.
func testServer(t *testing.T, changes ...func(*config.Config)) (*Core, string) {
	t.Helper()
	cfg := config.Config{InfoFowarding: config.InfoFowardingOfflineMode}
	for _, change := range changes {
		change(&cfg)
	}
	c, err := New(Options{Config: cfg})
	if err != nil {
		t.Fatal(err)
	}

	addLobby(c)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- c.Serve(ctx, ln) }()
	t.Cleanup(func() {
		cancel()
		if err := <-served; err != nil {
			t.Errorf("Serve: %v", err)
		}
	})
	return c, ln.Addr().String()
}

type client struct {
	t    *testing.T
	conn net.Conn
	r    *bufio.Reader
}

func dial(t *testing.T, addr string) *client {
	t.Helper()
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	return &client{t, conn, bufio.NewReader(conn)}
}

func (c *client) send(b []byte) { c.conn.Write(b) }

func (c *client) handshake(next int) {
	c.send(frame(0x00, varint(47), str("localhost"), []byte{0x63, 0xdd}, varint(next)))
}

func (c *client) login(name string) {
	c.handshake(2)
	c.send(frame(0x00, str(name)))
}

// next returns the next packet's ID and data, or io.EOF once the server closes.
func (c *client) next() (int, []byte, error) {
	body, err := stream.ReadFrame(c.r, false, 0)
	if err != nil {
		return 0, nil, err
	}
	br := bytes.NewReader(body)
	id, _ := stream.DecodeVarInt(br)
	return id, body[len(body)-br.Len():], nil
}

// until reads packets until one has the given ID; it fails the test on EOF.
func (c *client) until(id int) []byte {
	c.t.Helper()
	for {
		got, data, err := c.next()
		if err != nil {
			c.t.Fatalf("waiting for packet %#x: %v", id, err)
		}
		if got == id {
			return data
		}
	}
}

// closed reports whether the server closes the connection, skipping packets.
func (c *client) closed() bool {
	for {
		if _, _, err := c.next(); err != nil {
			return err == io.EOF || isReset(err)
		}
	}
}

func isReset(err error) bool {
	var ne *net.OpError
	return errors.As(err, &ne) && !ne.Timeout()
}

func TestDeniedLoginIsDisconnectedBeforeSuccess(t *testing.T) {
	c, addr := testServer(t)
	event.Subscribe(c.Event(), 0, func(e *events.PlayerPreLoginEvent) {
		e.Deny(component.ChatMessage("you are banned"))
	})
	cl := dial(t, addr)
	cl.login("Banned")

	id, data, err := cl.next()
	if err != nil || id != 0x00 || !bytes.Contains(data, []byte("you are banned")) {
		t.Fatalf("first packet: id=%#x data=%q err=%v; want login disconnect with the reason", id, data, err)
	}
	if !cl.closed() {
		t.Fatal("connection still open after deny")
	}
	if n := len(c.GetPlayerRegistry().GetPlayers()); n != 0 {
		t.Fatalf("%d players registered after deny", n)
	}
}

func TestHandshakeRejectsUnknownNextState(t *testing.T) {
	_, addr := testServer(t)
	for _, next := range []int{0, 3, 7} {
		cl := dial(t, addr)
		cl.handshake(next)
		if !cl.closed() {
			t.Errorf("next state %d: connection not closed", next)
		}
	}
}

func TestInvalidUsernameRejected(t *testing.T) {
	c, addr := testServer(t)
	for _, name := range []string{"", "seventeen_chars__", "bad name", "nämé"} {
		cl := dial(t, addr)
		cl.login(name)
		id, _, err := cl.next()
		if err != nil || id != 0x00 {
			t.Errorf("name %q: first packet id=%#x err=%v; want login disconnect", name, id, err)
			continue
		}
		if !cl.closed() {
			t.Errorf("name %q: connection not closed", name)
		}
	}
	if n := len(c.GetPlayerRegistry().GetPlayers()); n != 0 {
		t.Fatalf("%d players registered", n)
	}
}

func TestDuplicateLoginReplacesOldSession(t *testing.T) {
	c, addr := testServer(t)
	old := dial(t, addr)
	old.login("Alice")
	old.until(0x01) // Join Game

	fresh := dial(t, addr)
	fresh.login("Alice")
	fresh.until(0x01)

	old.until(0x40) // Play Disconnect
	if !old.closed() {
		t.Fatal("old session still open")
	}

	// Once the old session is cleaned up, the new one must still be online.
	time.Sleep(200 * time.Millisecond)
	players := c.GetPlayerRegistry().GetPlayers()
	if len(players) != 1 || players[0].Conn.RemoteAddr().String() != fresh.conn.LocalAddr().String() {
		t.Fatalf("registry after duplicate login: %d players", len(players))
	}
	lobby := c.GetGameInstance("lobby")
	if got := lobby.Players.GetPlayers(); len(got) != 1 || got[0] != players[0] {
		t.Fatalf("lobby after duplicate login: %d players", len(got))
	}
}

// A login that fails after the player was registered (here: no instance
// chosen) must not leave a registry entry that locks the name out.
func TestFailedJoinDoesNotLockOutUsername(t *testing.T) {
	c, addr := testServer(t)
	var refuse atomic.Bool
	refuse.Store(true)
	event.Subscribe(c.Event(), 10, func(e *events.PlayerPreJoinEvent) {
		if refuse.Load() {
			e.Player.Disconnect(component.ChatMessage("not now"))
		}
	})
	// The lower-priority lobby subscriber from testServer still runs, so
	// make the first attempt fail through a missing instance instead.
	event.Subscribe(c.Event(), -10, func(e *events.PlayerPreJoinEvent) {
		if refuse.Load() {
			e.SetInstance(nil)
		}
	})

	first := dial(t, addr)
	first.login("Carol")
	if !first.closed() {
		t.Fatal("first attempt not closed")
	}
	first.conn.Close() // as a real client does on disconnect
	waitFor(t, func() bool { return len(c.GetPlayerRegistry().GetPlayers()) == 0 },
		"registry still holds the player after a failed join")

	refuse.Store(false)
	second := dial(t, addr)
	second.login("Carol")
	second.until(0x01) // Join Game
}

func waitFor(t *testing.T, cond func() bool, msg string) {
	t.Helper()
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if cond() {
			return
		}
	}
	t.Fatal(msg)
}

// rejected reports whether the server closes a fresh connection without
// it sending anything (the limits act at accept time).
func rejected(cl *client) bool {
	cl.conn.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
	_, err := cl.conn.Read(make([]byte, 1))
	var ne net.Error
	return !(errors.As(err, &ne) && ne.Timeout())
}

func TestPerIPConnectionLimit(t *testing.T) {
	_, addr := testServer(t, func(c *config.Config) { c.MaxConnectionsPerIP = 2 })
	first, second := dial(t, addr), dial(t, addr)
	if third := dial(t, addr); !rejected(third) {
		t.Fatal("third connection from one IP was accepted")
	}
	if rejected(first) || rejected(second) {
		t.Fatal("connections within the limit were closed")
	}
	first.conn.Close()
	time.Sleep(100 * time.Millisecond)
	if again := dial(t, addr); rejected(again) {
		t.Fatal("a slot freed by a closed connection was not reused")
	}
}

func TestGlobalConnectionLimit(t *testing.T) {
	_, addr := testServer(t, func(c *config.Config) { c.MaxConnections = 1 })
	dial(t, addr)
	if second := dial(t, addr); !rejected(second) {
		t.Fatal("connection beyond the global limit was accepted")
	}
}

// Behind a proxy every player connects from the proxy's IP.
func TestPerIPLimitIgnoredBehindProxy(t *testing.T) {
	_, addr := testServer(t, func(c *config.Config) {
		c.MaxConnectionsPerIP = 1
		c.InfoFowarding = config.InfoFowardingBungeeMode
	})
	dial(t, addr)
	if second := dial(t, addr); rejected(second) {
		t.Fatal("per-IP limit applied to a proxy's connections")
	}
}

func forwardedHandshake(cl *client, uuidHex, properties string) {
	address := "localhost\x00203.0.113.7\x00" + uuidHex
	if properties != "" {
		address += "\x00" + properties
	}
	cl.send(frame(0x00, varint(47), str(address), []byte{0x63, 0xdd}, varint(2)))
}

const forwardedUUID = "069a79f444e94726a5befca90e38aaf5"

func TestBungeeGuardAcceptsValidToken(t *testing.T) {
	c, addr := testServer(t, func(c *config.Config) {
		c.InfoFowarding = config.InfoFowardingBungeeGuardMode
		c.BungeeGuardTokens = []string{"old-token", "s3cret"}
	})
	cl := dial(t, addr)
	forwardedHandshake(cl, forwardedUUID,
		`[{"name":"textures","value":"skin"},{"name":"bungeeguard-token","value":"s3cret"}]`)
	cl.send(frame(0x00, str("Guarded")))
	cl.until(0x01) // Join Game

	players := c.GetPlayerRegistry().GetPlayers()
	if len(players) != 1 {
		t.Fatalf("%d players registered", len(players))
	}
	props := players[0].Profile().Properties
	if len(props) != 1 || props[0].Name != "textures" {
		t.Errorf("profile properties = %+v; want only textures, with the token removed", props)
	}
}

func TestBungeeGuardRejectsBadTokens(t *testing.T) {
	c, addr := testServer(t, func(c *config.Config) {
		c.InfoFowarding = config.InfoFowardingBungeeGuardMode
		c.BungeeGuardTokens = []string{"s3cret"}
	})
	for name, props := range map[string]string{
		"no properties": "",
		"no token":      `[{"name":"textures","value":"skin"}]`,
		"wrong token":   `[{"name":"bungeeguard-token","value":"guess"}]`,
		"two tokens":    `[{"name":"bungeeguard-token","value":"s3cret"},{"name":"bungeeguard-token","value":"s3cret"}]`,
		"not json":      `not json`,
	} {
		cl := dial(t, addr)
		forwardedHandshake(cl, forwardedUUID, props)
		cl.send(frame(0x00, str("Guarded")))
		id, _, err := cl.next()
		if err != nil || id != 0x00 {
			t.Errorf("%s: first packet id=%#x err=%v; want login disconnect", name, id, err)
			continue
		}
		if !cl.closed() {
			t.Errorf("%s: connection not closed", name)
		}
	}
	if n := len(c.GetPlayerRegistry().GetPlayers()); n != 0 {
		t.Fatalf("%d players registered", n)
	}
}

// Behind a proxy with trusted_proxies set, only the proxy may connect:
// anyone else could otherwise use up the connection slots the proxy needs.
func TestUntrustedConnectionsRefusedBehindProxy(t *testing.T) {
	_, addr := testServer(t, func(c *config.Config) {
		c.InfoFowarding = config.InfoFowardingBungeeGuardMode
		c.BungeeGuardTokens = []string{"s3cret"}
		c.TrustedProxies = []string{"192.0.2.10"} // not the loopback address the test dials from
	})
	if cl := dial(t, addr); !rejected(cl) {
		t.Fatal("connection from an untrusted address was accepted behind a proxy")
	}
}

// A trusted proxy carries many players, so it is exempt from the per-IP limit.
func TestTrustedProxyExemptFromPerIPLimit(t *testing.T) {
	_, addr := testServer(t, func(c *config.Config) {
		c.InfoFowarding = config.InfoFowardingBungeeMode
		c.MaxConnectionsPerIP = 1
		c.TrustedProxies = []string{"127.0.0.1"}
	})
	dial(t, addr)
	if second := dial(t, addr); rejected(second) {
		t.Fatal("per-IP limit applied to a trusted proxy")
	}
}

// A client that floods packets is disconnected: many packets (arm swing,
// entity actions) are rebroadcast to every player, amplifying a flood.
func TestPacketFloodDisconnects(t *testing.T) {
	c, addr := testServer(t, func(c *config.Config) { c.MaxPacketsPerSecond = 5 })
	cl := dial(t, addr)
	cl.login("Flooder")
	cl.until(0x01) // Join Game
	for range 200 {
		cl.send(frame(0x0A)) // Animation (arm swing)
	}
	data := cl.until(0x40) // Play Disconnect
	if !bytes.Contains(data, []byte("too many packets")) {
		t.Errorf("disconnect reason = %q", data)
	}
	if !cl.closed() {
		t.Fatal("flooding connection not closed")
	}
	waitFor(t, func() bool { return len(c.GetPlayerRegistry().GetPlayers()) == 0 }, "flooder still registered")
}

func TestConnectionRateQuota(t *testing.T) {
	_, addr := testServer(t, func(c *config.Config) { c.ConnectionsPerSecond, c.ConnectionBurst = 0.1, 2 })
	dial(t, addr)
	dial(t, addr)
	if third := dial(t, addr); !rejected(third) {
		t.Fatal("connection beyond the burst was accepted")
	}
}

func TestLoginRateQuota(t *testing.T) {
	_, addr := testServer(t, func(c *config.Config) { c.LoginsPerSecond, c.LoginBurst = 0.1, 1 })
	first := dial(t, addr)
	first.login("First")
	first.until(0x01)
	second := dial(t, addr)
	second.login("Second")
	id, data, err := second.next()
	if err != nil || id != 0x00 || !bytes.Contains(data, []byte("Too many logins")) {
		t.Fatalf("second login: id=%#x data=%q err=%v; want a login disconnect", id, data, err)
	}
}

// Behind a proxy without trusted_proxies, every player has the proxy's
// address, so the per-address quotas cannot apply.
func TestRateQuotasIgnoredBehindProxy(t *testing.T) {
	_, addr := testServer(t, func(c *config.Config) {
		c.InfoFowarding = config.InfoFowardingBungeeMode
		c.ConnectionsPerSecond, c.ConnectionBurst = 0.1, 1
	})
	dial(t, addr)
	if second := dial(t, addr); rejected(second) {
		t.Fatal("connection rate quota applied to a proxy")
	}
}

// Two servers with different configs in one process must each follow their
// own: config and packet handlers used to be package globals.
func TestTwoServersInOneProcess(t *testing.T) {
	plain, plainAddr := testServer(t)
	compressed, compressedAddr := testServer(t, func(c *config.Config) { c.Compression, c.Threshold = true, 64 })

	a := dial(t, compressedAddr)
	a.login("Alice")
	if id, _, err := a.next(); err != nil || id != 0x03 {
		t.Fatalf("compressed server: first packet id=%#x err=%v; want Set Compression", id, err)
	}
	b := dial(t, plainAddr)
	b.login("Bob")
	b.until(0x01) // Join Game, uncompressed

	waitFor(t, func() bool { return len(compressed.GetPlayerRegistry().GetPlayers()) == 1 }, "Alice not on the compressed server")
	if names := plain.GetPlayerRegistry().GetPlayers(); len(names) != 1 || names[0].Username() != "Bob" {
		t.Fatalf("plain server's players: %d; want only Bob", len(names))
	}
}

// Player state must be owned by the instance's goroutine. Here a client
// keeps changing its view distance (written by its packet handler) while
// the chunk tick reads it to stream chunks. Under -race this fails if the
// two run on different goroutines without synchronisation. (Skin parts
// stay the same so the handler sends nothing, which would otherwise order
// the accesses by accident through the connection's lock.)
func TestPlayerStateOwnedByInstance(t *testing.T) {
	_, addr := testServer(t)
	cl := dial(t, addr)
	cl.login("Settler")
	cl.until(0x01)
	go func() { // drain so the client doesn't stall the server
		for {
			if _, _, err := cl.next(); err != nil {
				return
			}
		}
	}()
	deadline := time.Now().Add(1600 * time.Millisecond) // a few 500 ms ticks
	for i := 0; time.Now().Before(deadline); i++ {
		settings := append(str("en_US"), byte(2+i%6), 0, 1, 0x7f) // view distance, chat mode, colours, skin parts
		cl.send(frame(0x15, settings))
		time.Sleep(5 * time.Millisecond)
	}
}

// A client must not be able to queue packets on its instance faster than
// the instance handles them: the connection waits for each packet to be
// handled, so the queue holds at most one task per connection.
func TestInstanceQueueIsBounded(t *testing.T) {
	c, addr := testServer(t)
	lobby := c.GetGameInstance("lobby")
	cl := dial(t, addr)
	cl.login("Flooder")
	cl.until(0x01)

	release := make(chan struct{})
	lobby.Execute(func() { <-release }) // the instance is busy
	defer close(release)
	for range 200 {
		cl.send(frame(0x0A)) // arm swing
	}
	time.Sleep(200 * time.Millisecond)
	if n := lobby.QueueLen(); n > 2 {
		t.Fatalf("%d tasks queued on the instance from one connection", n)
	}
}

// A player who disconnects in the middle of an instance switch must not be
// left behind in the new instance: the switch's join runs on the new
// instance's goroutine after the old instance processed the quit.
func TestDisconnectDuringInstanceSwitchLeavesNoGhost(t *testing.T) {
	c, addr := testServer(t)
	lobby := c.GetGameInstance("lobby")
	arenaMap := &map_world.Map{Spawn: world.Position{Y: 65}, Dimension: world.OVERWORLD, ChunkMap: map[chunk.ChunkKey]*chunk.Chunk{}}
	arena := &gameinstance.GameInstance{World: arenaMap, Gamemode: types.CREATIVE, Players: player.NewPlayerRegistry()}
	c.AddGameInstance("arena", arena)

	cl := dial(t, addr)
	cl.login("Ghost")
	cl.until(0x01)
	p := c.GetPlayerRegistry().GetPlayers()[0]

	lobbyGate, arenaGate := make(chan struct{}), make(chan struct{})
	lobby.Execute(func() { <-lobbyGate })
	arena.Execute(func() { <-arenaGate })
	c.SwitchToInstance(p, arena) // queued on the lobby
	cl.conn.Close()              // the quit queues behind it
	time.Sleep(100 * time.Millisecond)
	close(lobbyGate) // lobby runs the switch (queuing the join on the arena), then the quit
	waitFor(t, func() bool { return len(c.GetPlayerRegistry().GetPlayers()) == 0 }, "player still registered")
	time.Sleep(100 * time.Millisecond)
	close(arenaGate) // now the arena runs the queued join
	time.Sleep(100 * time.Millisecond)

	var ghosts int
	arena.Sync(func() { ghosts = len(arena.Players.GetPlayers()) })
	if ghosts != 0 {
		t.Fatalf("%d disconnected player(s) left in the new instance", ghosts)
	}
}
