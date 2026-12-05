// Command probe is a headless 1.8 (protocol 47) client for smoke-testing a
// running server (see internal/probe). It does a status ping, logs in
// offline as "Probe", waits for Join Game, chunk data and a spawn
// position, then sends /spawn and expects to be teleported. It prints PASS
// and exits 0 on success.
//
// With -hostile it first sends malformed and abusive packets (the attacks
// the server has been hardened against), checks that each offending
// connection is closed, and then runs the normal flow to prove the server
// survived.
//
// Start the example server first, then:
//
//	go run ./tools/probe -addr 127.0.0.1:25565 [-hostile]
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/f-alotaibi/sealantern/internal/probe"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:25565", "server address")
	hostile := flag.Bool("hostile", false, "send malicious packets first, then check the server still works")
	flag.Parse()

	logf := func(format string, args ...any) { fmt.Printf(format+"\n", args...) }
	if *hostile {
		if err := probe.Hostile(*addr, logf); err != nil {
			fmt.Println("FAIL:", err)
			os.Exit(1)
		}
	}
	if err := probe.Normal(*addr, logf); err != nil {
		fmt.Println("FAIL:", err)
		os.Exit(1)
	}
	fmt.Println("PASS")
}
