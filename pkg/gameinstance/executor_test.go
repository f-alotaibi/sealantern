package gameinstance

import (
	"runtime"
	"sync"
	"testing"
	"time"
)

// Tasks run one at a time on the instance's goroutine, so they can touch
// instance state without locks. Run under -race, this fails if they don't.
func TestExecuteRunsTasksOneAtATime(t *testing.T) {
	in := &GameInstance{}
	defer in.Stop()
	counter := 0 // deliberately unsynchronised: only tasks touch it
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 500 {
				in.Execute(func() { counter++ })
			}
		})
	}
	wg.Wait()
	var got int
	in.Sync(func() { got = counter })
	if got != 8*500 {
		t.Fatalf("counter = %d, want %d", got, 8*500)
	}
}

func TestPanicInTaskDoesNotStopTheLoop(t *testing.T) {
	in := &GameInstance{}
	defer in.Stop()
	in.Execute(func() { panic("boom") })
	ran := false
	in.Sync(func() { ran = true })
	if !ran {
		t.Fatal("task after a panic did not run")
	}
}

func TestRunAfterRunsOnTheLoop(t *testing.T) {
	in := &GameInstance{}
	defer in.Stop()
	fired := false // unsynchronised: only the loop touches it
	in.RunAfter(20*time.Millisecond, func() { fired = true })
	time.Sleep(60 * time.Millisecond)
	var got bool
	in.Sync(func() { got = fired })
	if !got {
		t.Fatal("RunAfter task did not run")
	}
}

func TestRepeatEveryCanBeCancelled(t *testing.T) {
	in := &GameInstance{}
	defer in.Stop()
	runs := 0
	cancel := in.RepeatEvery(5*time.Millisecond, func() { runs++ })
	time.Sleep(60 * time.Millisecond)
	cancel()
	var atCancel int
	in.Sync(func() { atCancel = runs })
	if atCancel < 3 {
		t.Fatalf("ran %d times in 60ms at a 5ms interval", atCancel)
	}
	time.Sleep(40 * time.Millisecond)
	var later int
	in.Sync(func() { later = runs })
	if later != atCancel {
		t.Fatalf("kept running after cancel: %d -> %d", atCancel, later)
	}
}

func TestStopEndsTheGoroutine(t *testing.T) {
	baseline := runtime.NumGoroutine()
	in := &GameInstance{}
	in.Sync(func() {})
	in.Stop()
	in.Execute(func() { t.Error("task ran after Stop") }) // dropped
	deadline := time.Now().Add(time.Second)
	for runtime.NumGoroutine() > baseline && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if n := runtime.NumGoroutine(); n > baseline {
		t.Fatalf("%d goroutines after Stop, baseline %d", n, baseline)
	}
}
