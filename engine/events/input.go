package events

import (
	"cmp"
	"errors"
	"fmt"
	"reflect"
	"slices"

	"github.com/BemusedVermin/achlydesa-heron/engine/core"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/snapshot"
)

// Source names where input came from, such as a player, a device or a network peer; a tick's input is ordered by source, then by injection order within a source.
type Source uint32

// ErrInputFull is what Inject returns when the next tick already holds as many input events as one tick may.
var ErrInputFull = errors.New("engine: the next tick's input is full")

// RegisterInput adds an event type that is injected from outside the simulation and recorded for replay; its values are copied whole, so it may hold no pointer, slice or map.
func RegisterInput[E any](s *Schema, name string, subject func(E) core.Entity) (Event[E], error) {
	if err := flat(reflect.TypeFor[E]()); err != nil {
		return Event[E]{}, fmt.Errorf("engine: input event %q: %w", name, err)
	}
	return register(s, name, subject, func(id uint16, b *Bus, limit int) inputStore {
		return &inputValues[E]{ev: Event[E]{id: id, owner: b.owner}, pending: make([]E, 0, limit)}
	})
}

func flat(t reflect.Type) error {
	switch t.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Map, reflect.Interface, reflect.Chan, reflect.Func, reflect.UnsafePointer:
		return fmt.Errorf("%s holds a %s", t, t.Kind())
	case reflect.Array:
		return flat(t.Elem())
	case reflect.Struct:
		for i := range t.NumField() {
			if err := flat(t.Field(i).Type); err != nil {
				return err
			}
		}
	}
	return nil
}

// inputStore is one input event type's values: the next tick's, and every recorded tick's in slots of limit values.
type inputStore interface {
	emit(b *Bus, source Source, idx uint32)
	record(idx uint32, at int, slots int)
	clear()
	encode(codec snapshot.Codec, at int) (any, error)
	decode(codec snapshot.Codec, at int, slots int, v any) error
}

type inputValues[E any] struct {
	ev      Event[E]
	pending []E
	history []E // slots*limit values, made at the first record
}

func (s *inputValues[E]) emit(b *Bus, source Source, idx uint32) {
	q := s.ev.queue(b)
	q.next = append(q.next, s.pending[idx])
	b.back = append(b.back, pending{typ: s.ev.id, idx: uint32(len(q.next) - 1), source: source, input: true})
}

func (s *inputValues[E]) ensure(slots int) {
	if s.history == nil {
		s.history = make([]E, slots)
	}
}

func (s *inputValues[E]) record(idx uint32, at int, slots int) {
	s.ensure(slots)
	s.history[at] = s.pending[idx]
}

func (s *inputValues[E]) clear() { s.pending = s.pending[:0] }

func (s *inputValues[E]) encode(codec snapshot.Codec, at int) (any, error) {
	return codec.Encode(reflect.ValueOf(&s.history[at]).Elem())
}

func (s *inputValues[E]) decode(codec snapshot.Codec, at int, slots int, v any) error {
	s.ensure(slots)
	return codec.Decode(reflect.ValueOf(&s.history[at]).Elem(), v)
}

type inputEntry struct {
	source Source
	typ    uint16
	idx    uint32 // in the type's pending values, or, once recorded, its history
}

// Input is one engine's injected input: the events waiting for the next tick and the most recent ticks' recorded input, which Save keeps for replay.
type Input struct {
	bus     *Bus
	codec   snapshot.Codec
	limit   int
	stores  []inputStore // by event type; nil for a type not registered as input
	pending []inputEntry
	slots   [][]inputEntry // the ring of recorded ticks, each up to limit entries
	first   int            // the oldest recorded tick's slot
	count   int            // recorded ticks
}

// NewInput returns the input of a bus, keeping history ticks of up to limit events each; both are checked by the engine.
func (c *Controller) NewInput(history, limit int) *Input {
	b := c.b
	in := &Input{bus: b, codec: b.codec, limit: limit, stores: make([]inputStore, len(b.schema.types)), slots: make([][]inputEntry, history)}
	for i, t := range b.schema.types {
		if t.newInput != nil {
			in.stores[i] = t.newInput(uint16(i), b, limit)
		}
	}
	entries := make([]inputEntry, history*limit)
	for i := range in.slots {
		in.slots[i] = entries[i*limit : i*limit : (i+1)*limit]
	}
	in.pending = make([]inputEntry, 0, limit)
	return in
}

// Limit returns the most input events one tick holds.
func (in *Input) Limit() int { return in.limit }

// Inject queues an input event from source for the next tick; it returns ErrInputFull when the tick already holds Limit events, and an error for a handle that is not an input event of this registry.
func Inject[E any](in *Input, ev Event[E], source Source, value E) error {
	if in == nil {
		return errors.New("engine: no input")
	}
	if ev.owner != in.bus.owner || int(ev.id) >= len(in.stores) {
		return fmt.Errorf("engine: events handle for %s is not from this registry", reflect.TypeFor[E]())
	}
	s, ok := in.stores[ev.id].(*inputValues[E])
	if !ok {
		return fmt.Errorf("engine: event %q is not registered as input", in.bus.schema.types[ev.id].name)
	}
	if len(in.pending) == in.limit {
		return ErrInputFull
	}
	s.pending = append(s.pending, value)
	in.pending = append(in.pending, inputEntry{source: source, typ: ev.id, idx: uint32(len(s.pending) - 1)})
	return nil
}

// Release queues the waiting input on the bus, ordered by source, records it as the newest tick and empties the wait.
func (in *Input) Release() {
	slices.SortStableFunc(in.pending, func(a, b inputEntry) int { return cmp.Compare(a.source, b.source) })
	slot := in.push()
	for _, e := range in.pending {
		s := in.stores[e.typ]
		s.emit(in.bus, e.source, e.idx)
		if slot >= 0 {
			at := slot*in.limit + len(in.slots[slot])
			s.record(e.idx, at, len(in.slots)*in.limit)
			in.slots[slot] = append(in.slots[slot], inputEntry{source: e.source, typ: e.typ, idx: uint32(at)})
		}
	}
	for _, e := range in.pending {
		in.stores[e.typ].clear()
	}
	in.pending = in.pending[:0]
}

// push makes the newest tick's slot, overwriting the oldest once the ring is full, and returns it; -1 if no history is kept.
func (in *Input) push() int {
	n := len(in.slots)
	if n == 0 {
		return -1
	}
	slot := (in.first + in.count) % n
	if in.count == n {
		in.first = (in.first + 1) % n
	} else {
		in.count++
	}
	in.slots[slot] = in.slots[slot][:0]
	return slot
}

type savedInput struct {
	S Source
	T string
	V any
}

// Save puts the recorded ticks in a save, oldest first, each event as its source, type name and value.
func (in *Input) Save(w *snapshot.Writer) error {
	ticks := make([][]savedInput, 0, in.count)
	for i := range in.count {
		slot := in.slots[(in.first+i)%len(in.slots)]
		var tick []savedInput
		for _, e := range slot {
			v, err := in.stores[e.typ].encode(in.codec, int(e.idx))
			if err != nil {
				return err
			}
			tick = append(tick, savedInput{S: e.source, T: in.bus.schema.types[e.typ].name, V: v})
		}
		ticks = append(ticks, tick)
	}
	return w.Put("Inputs", ticks)
}

// Restore records the ticks a save held, keeping the newest that fit.
func (in *Input) Restore(r *snapshot.Reader) error {
	var ticks [][]savedInput
	if err := r.Get("Inputs", &ticks); err != nil {
		return err
	}
	for _, tick := range ticks {
		if len(tick) > in.limit {
			return fmt.Errorf("engine: a saved tick holds %d input events, more than the limit of %d", len(tick), in.limit)
		}
		slot := in.push()
		for _, si := range tick {
			t, ok := in.bus.schema.names[si.T]
			if !ok || in.stores[t] == nil {
				return fmt.Errorf("engine: input event %q in the save is no longer registered as input", si.T)
			}
			if slot < 0 {
				continue
			}
			at := slot*in.limit + len(in.slots[slot])
			if err := in.stores[t].decode(in.codec, at, len(in.slots)*in.limit, si.V); err != nil {
				return err
			}
			in.slots[slot] = append(in.slots[slot], inputEntry{source: si.S, typ: t, idx: uint32(at)})
		}
	}
	return nil
}
