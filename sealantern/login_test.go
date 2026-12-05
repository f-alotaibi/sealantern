package sealantern

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/f-alotaibi/sealantern/minecraft/player"
	"github.com/f-alotaibi/sealantern/minecraft/player/socket"
	"github.com/f-alotaibi/sealantern/minecraft/protocol/packet"
	"github.com/f-alotaibi/sealantern/minecraft/protocol/packethandler"
	"github.com/f-alotaibi/sealantern/minecraft/protocol/stream"
	"github.com/f-alotaibi/sealantern/minecraft/types"
	"github.com/f-alotaibi/sealantern/minecraft/world"
	"github.com/f-alotaibi/sealantern/minecraft/world/chunk"
	"github.com/f-alotaibi/sealantern/minecraft/world/map_world"
	"github.com/f-alotaibi/sealantern/pkg/command"
	"github.com/f-alotaibi/sealantern/pkg/component"
	"github.com/f-alotaibi/sealantern/pkg/event"
	"github.com/f-alotaibi/sealantern/pkg/events"
	"github.com/f-alotaibi/sealantern/pkg/gameinstance"
)

// testServer runs a Core with one lobby instance on a loopback listener.
func testServer(t *testing.T) (*Core, string) {
	t.Helper()
	c := &Core{
		playerRegistry: player.NewPlayerRegistry(),
		instances:      map[string]*gameinstance.GameInstance{},
		commandMgr:     command.NewManager(),
		eventMgr:       event.New(),
	}
	packet.InitRegistry()
	packethandler.InitRegistry(c)

	m := &map_world.Map{Spawn: world.Position{Y: 65}, Dimension: world.OVERWORLD, ChunkMap: map[chunk.ChunkKey]*chunk.Chunk{}}
	m.SetBlockByID(0, 64, 0, 1<<4)
	for _, ch := range m.ChunkMap {
		ch.Reload(true)
	}
	lobby := &gameinstance.GameInstance{World: m, Gamemode: types.CREATIVE, Players: player.NewPlayerRegistry()}
	c.AddGameInstance("lobby", lobby)
	event.Subscribe(c.Event(), 0, func(e *events.PlayerPreJoinEvent) { e.SetInstance(lobby) })

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	// Packet registries are package globals, so every connection must be
	// finished before the next test re-initialises them.
	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		conns []net.Conn
	)
	t.Cleanup(func() {
		ln.Close()
		mu.Lock()
		for _, conn := range conns {
			conn.Close()
		}
		mu.Unlock()
		wg.Wait()
	})
	wg.Go(func() {
		for n := 1; ; n++ {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			conns = append(conns, conn)
			mu.Unlock()
			wg.Go(func() { c.handleConnection(socket.NewConn(conn), n) })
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
