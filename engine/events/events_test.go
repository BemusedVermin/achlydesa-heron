package events_test

import (
	"slices"
	"testing"

	"github.com/BemusedVermin/achlydesa-heron/engine/core"
	"github.com/BemusedVermin/achlydesa-heron/engine/events"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/privilege"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/snapshot"
)

type ping struct{ N int }

// source supplies one trigger handler and records every run of it.
type source struct {
	name     string
	priority int16
	ran      *[]string
}

func (s source) Handlers(_ privilege.Token, _ uint16, _ core.Entity, buf []events.Handler) []events.Handler {
	return append(buf, events.Handler{Priority: s.priority, Trigger: true, Argument: 7})
}

func (s source) Run(_ privilege.Token, h events.Handler, _ core.Entity) {
	*s.ran = append(*s.ran, s.name)
}

func TestHandlerRunsOnlyInItsOwnSource(t *testing.T) {
	var schema events.Schema
	ev, err := events.Register(&schema, "ping", func(ping) core.Entity { return core.Entity{} })
	if err != nil {
		t.Fatal(err)
	}
	bus, control := events.NewBus(&schema, snapshot.Codec{})
	var ran []string
	control.AddSource(source{name: "first", priority: 1, ran: &ran})
	control.AddSource(source{name: "second", priority: 2, ran: &ran})
	if err := events.React(control, ev, 0, func(ping) { ran = append(ran, "reaction") }); err != nil {
		t.Fatal(err)
	}
	ev.Emit(bus, ping{})
	control.Deliver()
	if want := []string{"second", "first", "reaction"}; !slices.Equal(ran, want) {
		t.Fatalf("ran %v, want each trigger once, by its own source, in priority order: %v", ran, want)
	}
}

func TestForeignHandlesAreIgnored(t *testing.T) {
	var a, b events.Schema
	ev, _ := events.Register(&a, "ping", func(ping) core.Entity { return core.Entity{} })
	busB, _ := events.NewBus(&b, snapshot.Codec{})
	ev.Emit(busB, ping{}) // not from b's registry: ignored, not a panic
	ev.EmitFirst(busB, ping{})
	feed, _ := events.RegisterFeed[ping](&a)
	feed.Present(busB, ping{})
	if got := feed.Drain(busB, nil); len(got) != 0 {
		t.Fatalf("drained %v from a foreign feed", got)
	}
}
