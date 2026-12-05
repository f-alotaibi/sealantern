// Command probe is a headless 1.8 (protocol 47) client for smoke-testing a
// running server. It does a status ping, logs in offline as "Probe",
// waits for Join Game, chunk data and a spawn position, then sends /spawn
// and expects to be teleported. It follows Set Compression, so it works
// with compression on or off. It prints PASS and exits 0 on success.
//
// With -hostile it first sends malformed and abusive packets (the attacks
// the server has been hardened against), checks that each offending
// connection is closed, and then runs the normal flow to prove the server
// survived.
//
// Start the example server first, then:
//
//	go run ./tools/probe -addr 127.0.0.1:25565 [-hostile]
//
// The /spawn step assumes the server registers a /spawn command that
// teleports the player, as examples/basic does.
package main

import (
	"bufio"
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"time"

	"github.com/f-alotaibi/sealantern/minecraft/protocol/stream"
)

var (
	addr    = flag.String("addr", "127.0.0.1:25565", "server address")
	hostile = flag.Bool("hostile", false, "send malicious packets first, then check the server still works")
)

func main() {
	flag.Parse()
	if *hostile {
		runHostile()
	}
	runNormal()
	fmt.Println("PASS")
}

func fail(f string, a ...any) {
	fmt.Printf("FAIL: "+f+"\n", a...)
	os.Exit(1)
}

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

func dial() *client {
	conn, err := net.Dial("tcp", *addr)
	if err != nil {
		fail("dial: %v", err)
	}
	conn.SetDeadline(time.Now().Add(10 * time.Second))
	return &client{conn: conn, r: bufio.NewReader(conn), threshold: -1}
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

func runNormal() {
	// Status
	c := dial()
	c.handshake(1)
	c.send(0x00)
	id, data, err := c.read()
	if err != nil || id != 0 {
		fail("status: id=%d err=%v", id, err)
	}
	fmt.Printf("status ok: %.60s...\n", data)
	c.conn.Close()

	// Login
	c = dial()
	defer c.conn.Close()
	c.handshake(2)
	c.send(0x00, str("Probe"))
	seen := map[string]bool{}
	for {
		id, data, err := c.read()
		if err != nil {
			fail("read: %v (seen %v)", err, seen)
		}
		switch {
		case !c.play && id == 0x03:
			fmt.Printf("set compression (threshold %d)\n", c.threshold)
		case !c.play && id == 0x00:
			fail("login disconnect: %s", data)
		case c.play && id == 0x02 && !seen["login"]:
			seen["login"] = true
			fmt.Println("login success")
		case id == 0x01:
			seen["join"] = true
			fmt.Println("join game")
		case id == 0x00:
			c.send(0x00, data) // keepalive echo
		case id == 0x26 || id == 0x21: // Map Chunk Bulk or Chunk Data
			if !seen["chunks"] {
				fmt.Printf("chunk data (0x%02x)\n", id)
				seen["chunks"] = true
			}
		case id == 0x40:
			fail("disconnected: %s", data)
		case id == 0x08:
			if !seen["spawn"] {
				seen["spawn"] = true
				fmt.Println("position and look")
				c.send(0x01, str("/spawn"))
				continue
			}
			fmt.Println("teleported by /spawn")
			if !seen["join"] || !seen["chunks"] {
				fail("missing join game or chunks: %v", seen)
			}
			return
		}
	}
}

// runHostile sends each attack on its own connection and requires the
// server to close that connection. runNormal afterwards proves it survived.
func runHostile() {
	attacks := []struct {
		name string
		run  func(c *client)
	}{
		{"negative string length in handshake", func(c *client) {
			body := append(append(varint(0x00), varint(47)...), varint(-1)...)
			c.raw(append(varint(len(body)), body...))
		}},
		{"2 GiB string length in handshake", func(c *client) {
			body := append(append(varint(0x00), varint(47)...), varint(1<<31-1)...)
			c.raw(append(varint(len(body)), body...))
		}},
		{"oversized frame length", func(c *client) {
			c.raw(varint(stream.MaxPacketLength + 1))
		}},
		{"negative frame length", func(c *client) {
			c.raw(varint(-1))
		}},
		{"handshake into play state", func(c *client) {
			c.handshake(3)
		}},
		{"invalid username", func(c *client) {
			c.handshake(2)
			c.send(0x00, str("not a valid name!"))
		}},
		{"plugin message shorter than its channel", func(c *client) {
			login(c, "Hostile")
			body := append(varint(0x17), str(strings.Repeat("a", 50))...)
			frame := append(varint(0), body...)
			if c.threshold < 0 {
				frame = body
			}
			c.raw(append(varint(3), frame...)) // declares 3 bytes, sends more
		}},
		{"packet flood (5000 arm swings at once)", func(c *client) {
			login(c, "Hostile")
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
		}},
		{"item NBT that expands far beyond its size", func(c *client) {
			login(c, "Hostile")
			// Creative Inventory Action into slot 36 with an item whose NBT is
			// a list of 1M empty compounds: 1 MiB on the wire, ~130 MiB if
			// decoded without a budget.
			n := 1 << 20
			data := []byte{0, 36, 0, 1, 1, 0, 0} // slot, item id 1, count 1, damage 0
			data = append(data, 10, 0, 0, 9, 0, 1, 'l', 10, byte(n>>24), byte(n>>16), byte(n>>8), byte(n))
			data = append(data, make([]byte, n+1)...) // n TAG_Ends, then the root's TAG_End
			c.send(0x10, data)
		}},
	}
	for _, a := range attacks {
		c := dial()
		a.run(c)
		if !c.closedByServer() {
			fail("hostile: %s: server did not close the connection", a.name)
		}
		c.conn.Close()
		fmt.Printf("hostile: %s: connection closed\n", a.name)
	}
}

// login logs in and reads until Join Game.
func login(c *client, name string) {
	c.handshake(2)
	c.send(0x00, str(name))
	for {
		id, data, err := c.read()
		if err != nil {
			fail("login %s: %v", name, err)
		}
		if !c.play && id == 0x00 {
			fail("login %s: disconnected: %s", name, data)
		}
		if c.play && id == 0x01 {
			return
		}
	}
}
