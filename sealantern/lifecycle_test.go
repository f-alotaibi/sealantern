package sealantern

import (
	"bytes"
	"context"
	"net"
	"runtime"
	"testing"
	"time"

	"github.com/f-alotaibi/sealantern/config"
)

// Cancelling the context shuts the server down: players are told why,
// Serve returns, and no goroutines are left behind.
func TestServeShutsDownCleanly(t *testing.T) {
	baseline := runtime.NumGoroutine()
	c, err := New(Options{Config: config.Config{InfoFowarding: config.InfoFowardingOfflineMode}})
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

	cl := dial(t, ln.Addr().String())
	cl.login("Leaver")
	cl.until(0x01) // Join Game

	cancel()
	data := cl.until(0x40) // Play Disconnect
	if !bytes.Contains(data, []byte("Server closed")) {
		t.Errorf("disconnect reason = %q", data)
	}
	cl.conn.Close()
	select {
	case err := <-served:
		if err != nil {
			t.Fatalf("Serve returned %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Serve did not return after the context was cancelled")
	}
	waitFor(t, func() bool { return runtime.NumGoroutine() <= baseline }, "goroutines left after shutdown")
}

// A listen failure is returned, not turned into os.Exit.
func TestStartReturnsListenError(t *testing.T) {
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	c, err := New(Options{Config: config.Config{InfoFowarding: config.InfoFowardingOfflineMode, ListenAddress: busy.Addr().String()}})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Start(context.Background()); err == nil {
		t.Fatal("Start on a busy address returned nil")
	}
}
