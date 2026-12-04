package event

import (
	"reflect"
	"testing"
)

type myEvent struct{ s string }

func TestTypeOf(t *testing.T) {
	if typeOf(&myEvent{}) != reflect.TypeFor[*myEvent]() {
		t.Error("typeOf(&myEvent{}) mismatch")
	}
	if typeOf(reflect.TypeFor[*myEvent]()) != reflect.TypeFor[*myEvent]() {
		t.Error("typeOf(reflect.Type) mismatch")
	}
	if typeOf(reflect.TypeFor[myEvent]()) == reflect.TypeFor[*myEvent]() {
		t.Error("value and pointer types must differ")
	}
}

func TestPriorityAndCorrectType(t *testing.T) {
	m := New()
	if m.HasSubscriber(&myEvent{}) {
		t.Fatal("unexpected subscriber")
	}

	m.Subscribe(typeOf(&myEvent{}), -1, func(e Event) {
		ev := e.(*myEvent)
		ev.s += "c"
	})
	m.Subscribe(&myEvent{}, 1, func(e Event) {
		ev := e.(*myEvent)
		ev.s += "a"
	})
	m.Subscribe(typeOf(myEvent{}), 0, func(e Event) {
		ev := e.(myEvent)
		ev.s += "d"
	})
	Subscribe(m, 0, func(ev *myEvent) {
		ev.s += "b"
	})

	var noPtr bool
	m.Subscribe(myEvent{}, 2, func(e Event) {
		_ = e.(myEvent)
		noPtr = true
	})

	e := &myEvent{s: "_"}
	m.Fire(e)
	if noPtr {
		t.Error("value-type subscriber was called for pointer event")
	}
	if e.s != "_abc" {
		t.Errorf("got %q, want %q", e.s, "_abc")
	}
	if !m.HasSubscriber(&myEvent{}) {
		t.Error("expected subscriber")
	}
}
