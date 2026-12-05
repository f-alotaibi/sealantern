package gameinstance

import (
	"log/slog"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"
)

// Threading model: each instance's state (its world, its players and their
// game state, its NPCs) is owned by one goroutine, the instance's loop.
// The server runs packet handlers, joins, quits and the chunk tick on it,
// and so do event subscribers fired from those. Code on other goroutines
// (your own timers, other instances) must go through Execute or Sync.
// Network I/O stays on the connections' own goroutines.

// tickInterval is how often the loop streams chunks to moving players.
const tickInterval = 500 * time.Millisecond

type executor struct {
	startOnce sync.Once
	wake      chan struct{} // capacity 1: "tasks queued"
	done      chan struct{} // closed when the loop exits

	mu      sync.Mutex
	queue   []func()
	stopped bool
}

// Start starts the instance's loop if it isn't running. Execute starts it
// too; the server starts it when the instance is added.
func (instance *GameInstance) Start() {
	e := &instance.exec
	e.startOnce.Do(func() {
		e.wake = make(chan struct{}, 1)
		e.done = make(chan struct{})
		go instance.loop()
	})
}

// Execute runs fn on the instance's goroutine, after the tasks queued
// before it. It doesn't wait. A panic in fn is logged and the loop goes
// on. After Stop, fn is dropped.
func (instance *GameInstance) Execute(fn func()) {
	instance.Start()
	e := &instance.exec
	e.mu.Lock()
	if e.stopped {
		e.mu.Unlock()
		return
	}
	e.queue = append(e.queue, fn)
	e.mu.Unlock()
	select {
	case e.wake <- struct{}{}:
	default:
	}
}

// Sync runs fn on the instance's goroutine and waits for it. Never call it
// from the instance's own goroutine (a task, or an event subscriber fired
// by one): it would wait for itself forever. Use Execute there.
func (instance *GameInstance) Sync(fn func()) {
	done := make(chan struct{})
	instance.Execute(func() {
		defer close(done)
		fn()
	})
	select {
	case <-done:
	case <-instance.exec.done: // stopped; fn may not have run
	}
}

// RunAfter runs fn on the instance's goroutine after d. The returned func
// cancels it if it hasn't started.
func (instance *GameInstance) RunAfter(d time.Duration, fn func()) (cancel func()) {
	var cancelled atomic.Bool
	t := time.AfterFunc(d, func() {
		instance.Execute(func() {
			if !cancelled.Load() {
				fn()
			}
		})
	})
	return func() {
		cancelled.Store(true)
		t.Stop()
	}
}

// RepeatEvery runs fn on the instance's goroutine every d until the
// returned func is called or the instance stops.
func (instance *GameInstance) RepeatEvery(d time.Duration, fn func()) (cancel func()) {
	instance.Start()
	var cancelled atomic.Bool
	stop := make(chan struct{})
	var once sync.Once
	go func() {
		t := time.NewTicker(d)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				instance.Execute(func() {
					if !cancelled.Load() {
						fn()
					}
				})
			case <-stop:
				return
			case <-instance.exec.done:
				return
			}
		}
	}()
	return func() {
		once.Do(func() {
			cancelled.Store(true)
			close(stop)
		})
	}
}

// Stop runs the tasks already queued, then ends the loop. Later Execute
// calls are dropped. The server stops its instances when it shuts down.
func (instance *GameInstance) Stop() {
	instance.Start()
	e := &instance.exec
	e.mu.Lock()
	e.stopped = true
	e.mu.Unlock()
	select {
	case e.wake <- struct{}{}:
	default:
	}
	<-e.done
}

func (instance *GameInstance) loop() {
	e := &instance.exec
	defer close(e.done)
	tick := time.NewTicker(tickInterval)
	defer tick.Stop()
	for {
		select {
		case <-e.wake:
		case <-tick.C:
			if instance.World != nil && instance.Players != nil {
				run(instance.Tick)
			}
		}
		for {
			e.mu.Lock()
			tasks := e.queue
			e.queue = nil
			stopped := e.stopped
			e.mu.Unlock()
			for _, fn := range tasks {
				run(fn)
			}
			if len(tasks) == 0 {
				if stopped {
					return
				}
				break
			}
		}
	}
}

// run calls fn, logging a panic instead of ending the loop.
func run(fn func()) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("panic in instance task", "panic", r, "stack", string(debug.Stack()))
		}
	}()
	fn()
}

// QueueLen returns how many tasks are waiting to run on the instance's
// goroutine, for monitoring.
func (instance *GameInstance) QueueLen() int {
	e := &instance.exec
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.queue)
}
