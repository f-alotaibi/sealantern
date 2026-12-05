// Package probe is a headless 1.8 (protocol 47) client used to check a
// running server end to end: tools/probe runs it from the command line,
// and the integration tests run it against in-process servers. It follows
// Set Compression, so it works with compression on or off.
//
// Normal expects the server to register a /spawn command that teleports
// the player, as examples/basic does.
package probe

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"time"

	"github.com/f-alotaibi/sealantern/minecraft/protocol/stream"
)

func varint(v int) []byte {
	var w stream.ProtocolWriter
	w.WriteVarInt(v)
	return w.Bytes()
}

func str(s string) []byte { return append(varint(len(s)), s...) }

type client struct {
	conn      net.Conn
	r         *bufio.Reader
	threshold int // -1 until the server sends Set Compression
	play      bool
}

func dial(addr string) (*client, error) {
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("dial: %w", err)
	}
	conn.SetDeadline(time.Now().Add(10 * time.Second))
	return &client{conn: conn, r: bufio.NewReader(conn), threshold: -1}, nil
}

// raw writes bytes exactly as given, bypassing framing.
func (c *client) raw(b []byte) { c.conn.Write(b) }

func (c *client) send(id int, data ...[]byte) {
	body := append(varint(id), bytes.Join(data, nil)...)
	if c.threshold >= 0 {
		// The probe only sends small packets, so they go uncompressed.
		body = append(varint(0), body...)
	}
	c.raw(append(varint(len(body)), body...))
}

func (c *client) handshake(next int) {
	c.send(0x00, varint(47), str("localhost"), []byte{0x63, 0xdd}, varint(next)) // port 25565, unused by servers
}

func (c *client) read() (int, []byte, error) {
	body, err := stream.ReadFrame(c.r, c.threshold >= 0, max(c.threshold, 0))
	if err != nil {
		return 0, nil, err
	}
	br := bytes.NewReader(body)
	id, err := stream.DecodeVarInt(br)
	if err != nil {
		return 0, nil, err
	}
	data := body[len(body)-br.Len():]
	if !c.play {
		switch id {
		case 0x03: // Set Compression
			t, err := stream.DecodeVarInt(bytes.NewReader(data))
			if err != nil {
				return 0, nil, err
			}
			c.threshold = t
		case 0x02: // Login Success
			c.play = true
		}
	}
	return id, data, nil
}

// closedByServer reports whether the server closes the connection within
// a few seconds, reading and discarding anything it sends first.
func (c *client) closedByServer() bool {
	c.conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, err := io.Copy(io.Discard, c.r)
	var ne net.Error
	return !(errors.As(err, &ne) && ne.Timeout())
}

// Normal runs the normal flow against the server at addr: a status ping,
// then an offline login as "Probe" that must reach Join Game, chunk data
// and a spawn position, then /spawn, which must teleport the player.
// Progress is reported through logf.
func Normal(addr string, logf func(format string, args ...any)) error {
	c, err := dial(addr)
	if err != nil {
		return err
	}
	c.handshake(1)
	c.send(0x00)
	id, data, err := c.read()
	c.conn.Close()
	if err != nil || id != 0 {
		return fmt.Errorf("status: id=%d err=%v", id, err)
	}
	logf("status ok: %.60s...", data)

	if c, err = dial(addr); err != nil {
		return err
	}
	defer c.conn.Close()
	c.handshake(2)
	c.send(0x00, str("Probe"))
	seen := map[string]bool{}
	for {
		id, data, err := c.read()
		if err != nil {
			return fmt.Errorf("read: %v (seen %v)", err, seen)
		}
		switch {
		case !c.play && id == 0x03:
			logf("set compression (threshold %d)", c.threshold)
		case !c.play && id == 0x00:
			return fmt.Errorf("login disconnect: %s", data)
		case c.play && id == 0x02 && !seen["login"]:
			seen["login"] = true
			logf("login success")
		case id == 0x01:
			seen["join"] = true
			logf("join game")
		case id == 0x00:
			c.send(0x00, data) // keepalive echo
		case id == 0x26 || id == 0x21: // Map Chunk Bulk or Chunk Data
			if !seen["chunks"] {
				logf("chunk data (0x%02x)", id)
				seen["chunks"] = true
			}
		case id == 0x40:
			return fmt.Errorf("disconnected: %s", data)
		case id == 0x08:
			if !seen["spawn"] {
				seen["spawn"] = true
				logf("position and look")
				c.send(0x01, str("/spawn"))
				continue
			}
			logf("teleported by /spawn")
			if !seen["join"] || !seen["chunks"] {
				return fmt.Errorf("missing join game or chunks: %v", seen)
			}
			return nil
		}
	}
}

// Hostile sends each known attack on its own connection to the server at
// addr and requires the server to close that connection. Run Normal
// afterwards to prove the server survived. Progress is reported through logf.
func Hostile(addr string, logf func(format string, args ...any)) error {
	attacks := []struct {
		name string
		run  func(c *client) error
	}{
		{"negative string length in handshake", func(c *client) error {
			body := append(append(varint(0x00), varint(47)...), varint(-1)...)
			c.raw(append(varint(len(body)), body...))
			return nil
		}},
		{"2 GiB string length in handshake", func(c *client) error {
			body := append(append(varint(0x00), varint(47)...), varint(1<<31-1)...)
			c.raw(append(varint(len(body)), body...))
			return nil
		}},
		{"oversized frame length", func(c *client) error {
			c.raw(varint(stream.MaxPacketLength + 1))
			return nil
		}},
		{"negative frame length", func(c *client) error {
			c.raw(varint(-1))
			return nil
		}},
		{"handshake into play state", func(c *client) error {
			c.handshake(3)
			return nil
		}},
		{"invalid username", func(c *client) error {
			c.handshake(2)
			c.send(0x00, str("not a valid name!"))
			return nil
		}},
		{"plugin message shorter than its channel", func(c *client) error {
			if err := login(c, "Hostile"); err != nil {
				return err
			}
			body := append(varint(0x17), str(strings.Repeat("a", 50))...)
			frame := append(varint(0), body...)
			if c.threshold < 0 {
				frame = body
			}
			c.raw(append(varint(3), frame...)) // declares 3 bytes, sends more
			return nil
		}},
		{"packet flood (5000 arm swings at once)", func(c *client) error {
			if err := login(c, "Hostile"); err != nil {
				return err
			}
			// Arm swings are rebroadcast to every player; a flood must be
			// cut off by the packet rate limit (default 500/s over 7 s).
			var flood []byte
			for range 5000 {
				body := varint(0x0A)
				if c.threshold >= 0 {
					body = append(varint(0), body...)
				}
				flood = append(flood, append(varint(len(body)), body...)...)
			}
			c.raw(flood)
			return nil
		}},
		{"item NBT that expands far beyond its size", func(c *client) error {
			if err := login(c, "Hostile"); err != nil {
				return err
			}
			// Creative Inventory Action into slot 36 with an item whose NBT is
			// a list of 1M empty compounds: 1 MiB on the wire, ~130 MiB if
			// decoded without a budget.
			n := 1 << 20
			data := []byte{0, 36, 0, 1, 1, 0, 0} // slot, item id 1, count 1, damage 0
			data = append(data, 10, 0, 0, 9, 0, 1, 'l', 10, byte(n>>24), byte(n>>16), byte(n>>8), byte(n))
			data = append(data, make([]byte, n+1)...) // n TAG_Ends, then the root's TAG_End
			c.send(0x10, data)
			return nil
		}},
	}
	for _, a := range attacks {
		c, err := dial(addr)
		if err != nil {
			return err
		}
		err = a.run(c)
		closed := err == nil && c.closedByServer()
		c.conn.Close()
		if err != nil {
			return fmt.Errorf("hostile: %s: %w", a.name, err)
		}
		if !closed {
			return fmt.Errorf("hostile: %s: server did not close the connection", a.name)
		}
		logf("hostile: %s: connection closed", a.name)
	}
	return nil
}

// login logs in and reads until Join Game.
func login(c *client, name string) error {
	c.handshake(2)
	c.send(0x00, str(name))
	for {
		id, data, err := c.read()
		if err != nil {
			return fmt.Errorf("login %s: %v", name, err)
		}
		if !c.play && id == 0x00 {
			return fmt.Errorf("login %s: disconnected: %s", name, data)
		}
		if c.play && id == 0x01 {
			return nil
		}
	}
}
