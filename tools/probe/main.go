// Command probe is a headless 1.8 (protocol 47) client for smoke-testing a
// running server. It does a status ping, logs in offline as "Probe",
// waits for Join Game, chunk data and a spawn position, then sends /spawn
// and expects to be teleported. It prints PASS and exits 0 on success.
//
// Start the example server first, then:
//
//	go run ./tools/probe -addr 127.0.0.1:25565
//
// The /spawn step assumes the server registers a /spawn command that
// teleports the player, as examples/basic does.
package main

import (
	"bufio"
	"encoding/binary"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"time"
)

func varint(v int) []byte {
	u := uint32(int32(v))
	var b []byte
	for u >= 0x80 {
		b = append(b, byte(u)|0x80)
		u >>= 7
	}
	return append(b, byte(u))
}
func str(s string) []byte { return append(varint(len(s)), s...) }
func send(c net.Conn, id int, data ...[]byte) {
	body := varint(id)
	for _, d := range data {
		body = append(body, d...)
	}
	c.Write(append(varint(len(body)), body...))
}
func readPacket(r *bufio.Reader) (int, []byte, error) {
	n, err := binary.ReadUvarint(r)
	if err != nil {
		return 0, nil, err
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		return 0, nil, err
	}
	id, k := binary.Uvarint(buf)
	return int(id), buf[k:], nil
}
func fail(f string, a ...any) { fmt.Printf("FAIL: "+f+"\n", a...); os.Exit(1) }

var addr = flag.String("addr", "127.0.0.1:25565", "server address")

func handshake(next int) (net.Conn, *bufio.Reader) {
	c, err := net.Dial("tcp", *addr)
	if err != nil {
		fail("dial: %v", err)
	}
	c.SetDeadline(time.Now().Add(10 * time.Second))
	send(c, 0x00, varint(47), str("localhost"), []byte{0x63, 0xdd}, varint(next)) // port 25565, unused by servers
	return c, bufio.NewReader(c)
}

func main() {
	flag.Parse()

	// Status
	c, r := handshake(1)
	send(c, 0x00)
	id, data, err := readPacket(r)
	if err != nil || id != 0 {
		fail("status: id=%d err=%v", id, err)
	}
	fmt.Printf("status ok: %.80s...\n", data)
	c.Close()

	// Login
	c, r = handshake(2)
	defer c.Close()
	send(c, 0x00, str("Probe"))
	seen := map[int]bool{}
	sentSpawn := false
	for {
		id, data, err := readPacket(r)
		if err != nil {
			fail("read: %v (seen %v)", err, seen)
		}
		seen[id] = true
		switch {
		case id == 0x02 && !seen[0x01]:
			fmt.Println("login success")
		case id == 0x01:
			fmt.Println("join game")
		case id == 0x00:
			send(c, 0x00, data) // keepalive echo
		case id == 0x26 || id == 0x21: // Map Chunk Bulk or Chunk Data
			if !seen[-1] {
				fmt.Printf("chunk data (0x%02x)\n", id)
				seen[-1] = true
			}
		case id == 0x08:
			if !sentSpawn {
				fmt.Println("position and look")
				send(c, 0x01, str("/spawn"))
				sentSpawn = true
			} else {
				fmt.Println("teleported by /spawn")
				if !seen[0x01] || !seen[-1] {
					fail("missing join game or chunks: %v", seen)
				}
				fmt.Println("PASS")
				return
			}
		}
	}
}
