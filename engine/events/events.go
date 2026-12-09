// Package events owns the typed event queues delivered at each commit, the reactions and trigger handlers that run on them in priority order, the input injected from outside and recorded for replay, and the presentation feeds that clients drain after a tick.
package events

import (
	"cmp"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"unsafe"

	"github.com/BemusedVermin/achlydesa-heron/engine/core"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/determinism"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/identity"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/privilege"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/sealing"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/snapshot"
)

// Schema is the event types and presentation feeds a game registers, shared by every Bus built from it.
type Schema struct {
	guard *sealing.Guard
	owner uint32 // names this schema in the handles it issues, once it has issued one or built a bus
	types []eventType
	names map[string]uint16
	feeds []func() feedQueue
}

type eventType struct {
	name     string
	typ      reflect.Type
	newQueue func(id uint16) queue
	newInput func(id uint16, b *Bus, limit int) inputStore // nil unless registered as input
}

// Event is the handle for one registered event type; used with a bus of another registry it does nothing.
type Event[E any] struct {
	id    uint16
	owner uint32 // the schema it came from, 0 for a zero handle
}

// Feed is the handle for one presentation event type; used with a bus of another registry it presents and drains nothing.
type Feed[E any] struct {
	id    uint16
	owner uint32 // the schema it came from, 0 for a zero handle
}

// Guard sets the flag that closes the schema to registration, which the registry shares among its schemas.
func (s *Schema) Guard(g *sealing.Guard) { s.guard = g }

// identity returns the number that names the schema in its handles, giving it one on first use.
func (s *Schema) identity() uint32 {
	if s.owner == 0 {
		s.owner = identity.Next()
	}
	return s.owner
}

// Register adds an event type, with subject saying which entity each event is about, and returns its handle.
func Register[E any](s *Schema, name string, subject func(E) core.Entity) (Event[E], error) {
	return register(s, name, subject, nil)
}

func register[E any](s *Schema, name string, subject func(E) core.Entity, newInput func(uint16, *Bus, int) inputStore) (Event[E], error) {
	if err := s.guard.Check(); err != nil {
		return Event[E]{}, err
	}
	if s.names == nil {
		s.names = map[string]uint16{}
	}
	if _, dup := s.names[name]; dup {
		return Event[E]{}, fmt.Errorf("engine: event %q registered twice", name)
	}
	if err := snapshot.Saveable(reflect.TypeFor[E]()); err != nil {
		return Event[E]{}, fmt.Errorf("engine: event %q: %w", name, err)
	}
	id := uint16(len(s.types))
	s.types = append(s.types, eventType{
		name: name, typ: reflect.TypeFor[E](),
		newQueue: func(id uint16) queue { return &typedQueue[E]{id: id, subject: subject} },
		newInput: newInput,
	})
	s.names[name] = id
	return Event[E]{id: id, owner: s.identity()}, nil
}

// RegisterFeed adds a presentation event type and returns its handle.
func RegisterFeed[E any](s *Schema) (Feed[E], error) {
	if err := s.guard.Check(); err != nil {
		return Feed[E]{}, err
	}
	id := uint16(len(s.feeds))
	s.feeds = append(s.feeds, func() feedQueue { return &typedFeed[E]{} })
	return Feed[E]{id: id, owner: s.identity()}, nil
}

// Count returns how many event types are registered.
func (s *Schema) Count() int { return len(s.types) }

// Index returns the index of the event type registered under name.
func (s *Schema) Index(name string) (uint16, bool) {
	id, ok := s.names[name]
	return id, ok
}

// Check reports whether a handle is one of this schema's.
func Check[E any](s *Schema, ev Event[E]) error {
	if ev.owner != s.owner || int(ev.id) >= len(s.types) || s.types[ev.id].typ != reflect.TypeFor[E]() {
		return fmt.Errorf("engine: events handle for %s is not from this registry", reflect.TypeFor[E]())
	}
	return nil
}

// Handler is one handler of an event: a reaction, or a trigger a source supplied.
type Handler struct {
	Priority int16
	Trigger  bool
	Order    uint64
	Carrier  core.Entity // the entity a trigger is attached to
	Argument uint32      // what the source needs to run it again

	source int // index of the source that supplied a trigger, set by the bus
}

// HandlerSource supplies handlers beyond the reactions, such as the triggers attached to entities.
type HandlerSource interface {
	// Handlers appends the handlers listening to an event type about subject.
	Handlers(_ privilege.Token, event uint16, subject core.Entity, buf []Handler) []Handler
	// Run runs a handler the source supplied.
	Run(_ privilege.Token, h Handler, subject core.Entity)
}

func compareHandlers(a, b Handler) int {
	if c := cmp.Compare(b.Priority, a.Priority); c != 0 {
		return c
	}
	if a.Trigger != b.Trigger {
		if a.Trigger {
			return 1
		}
		return -1
	}
	return cmp.Compare(a.Order, b.Order)
}

type pending struct {
	typ    uint16
	input  bool // injected from outside, from source
	idx    uint32
	source Source
}

// Bus holds the queued events of one engine and delivers them.
type Bus struct {
	schema   *Schema
	owner    uint32
	codec    snapshot.Codec
	queues   []queue
	feeds    []feedQueue
	front    []pending
	back     []pending
	order    []pending
	handlers []Handler
	sources  []HandlerSource
	before   func() bool
	current  pending // the event being delivered
}

// NewBus returns a bus with a queue for every registered event type and feed, and the Controller that only the engine's wiring holds.
func NewBus(s *Schema, codec snapshot.Codec) (*Bus, *Controller) {
	b := &Bus{schema: s, owner: s.identity(), codec: codec}
	for i, t := range s.types {
		b.queues = append(b.queues, t.newQueue(uint16(i)))
	}
	for _, f := range s.feeds {
		b.feeds = append(b.feeds, f())
	}
	return b, &Controller{b}
}

// Controller is the privileged side of a Bus: what the engine uses to wire sources and reactions and to run a commit's deliveries. NewBus returns it next to the Bus, and game code, which holds the Bus alone, cannot reach any of it.
type Controller struct{ b *Bus }

// AddSource adds a supplier of handlers.
func (c *Controller) AddSource(s HandlerSource) { c.b.sources = append(c.b.sources, s) }

// BeforeHandler sets a function to call before each handler runs; when it returns false, delivery stops and drops the events not yet delivered.
func (c *Controller) BeforeHandler(fn func() bool) { c.b.before = fn }

// ResetFeeds empties every presentation feed, at the start of a tick.
func (c *Controller) ResetFeeds() { c.b.resetFeeds() }

// Deliver runs the handlers of every queued event, front events first, until none is left to run at this commit.
func (c *Controller) Deliver() { c.b.deliver() }

// React adds a reaction to every event of a type; reactions run by priority, then in the order added.
func React[E any](c *Controller, ev Event[E], priority int16, fn func(E)) error {
	if c == nil {
		return errors.New("engine: no events controller")
	}
	b := c.b
	q := ev.queue(b)
	if q == nil {
		return fmt.Errorf("engine: events handle for %s is not from this registry", reflect.TypeFor[E]())
	}
	q.reactions = append(q.reactions, reaction[E]{fn: fn, priority: priority})
	slices.SortStableFunc(q.reactions, func(a, b reaction[E]) int { return cmp.Compare(b.priority, a.priority) })
	return nil
}

// queue returns the handle's queue on b, or nil if the handle is not from the registry b was built from.
func (ev Event[E]) queue(b *Bus) *typedQueue[E] {
	if b == nil || ev.owner != b.owner || int(ev.id) >= len(b.queues) {
		return nil
	}
	q, _ := b.queues[ev.id].(*typedQueue[E])
	return q
}

// Emit queues an event at the back of the queue, delivered at the next commit.
func (ev Event[E]) Emit(b *Bus, e E) {
	q := ev.queue(b)
	if q == nil {
		return
	}
	q.next = append(q.next, e)
	b.back = append(b.back, pending{typ: ev.id, idx: uint32(len(q.next) - 1)})
}

// EmitFirst queues an event at the front of the queue.
func (ev Event[E]) EmitFirst(b *Bus, e E) {
	q := ev.queue(b)
	if q == nil {
		return
	}
	q.next = append(q.next, e)
	b.front = append(b.front, pending{typ: ev.id, idx: uint32(len(q.next) - 1)})
}

// Present appends a presentation event for this tick.
func (f Feed[E]) Present(b *Bus, e E) {
	q := f.feed(b)
	if q == nil {
		return
	}
	q.items = append(q.items, e)
}

// Drain appends this tick's presentation events of the type to buf and returns it.
func (f Feed[E]) Drain(b *Bus, buf []E) []E {
	if q := f.feed(b); q != nil {
		buf = append(buf, q.items...)
	}
	return buf
}

// feed returns the handle's feed on b, or nil if the handle is not from the registry b was built from.
func (f Feed[E]) feed(b *Bus) *typedFeed[E] {
	if b == nil || f.owner != b.owner || int(f.id) >= len(b.feeds) {
		return nil
	}
	q, _ := b.feeds[f.id].(*typedFeed[E])
	return q
}

// Source returns the source of the injected input event being delivered; false while delivering any other event, or none.
func (b *Bus) Source() (Source, bool) { return b.current.source, b.current.input }

// resetFeeds empties every presentation feed.
func (b *Bus) resetFeeds() {
	for _, f := range b.feeds {
		f.reset()
	}
}

// deliver runs the handlers of every queued event, front events first.
func (b *Bus) deliver() {
	if len(b.front) == 0 && len(b.back) == 0 {
		return
	}
	for _, q := range b.queues {
		q.swap()
	}
	order := b.order[:0]
	for i := len(b.front) - 1; i >= 0; i-- {
		order = append(order, b.front[i])
	}
	order = append(order, b.back...)
	b.front, b.back = b.front[:0], b.back[:0]
	for _, ev := range order {
		b.current = ev
		if !b.queues[ev.typ].deliver(b, ev.idx) {
			break
		}
	}
	b.current = pending{}
	b.order = order[:0]
}

type feedQueue interface{ reset() }

type typedFeed[E any] struct{ items []E }

func (f *typedFeed[E]) reset() { f.items = f.items[:0] }

type reaction[E any] struct {
	fn       func(E)
	priority int16
}

type queue interface {
	swap()
	deliver(b *Bus, idx uint32) bool
	typ() reflect.Type
	pending(idx uint32) unsafe.Pointer
	pushPending() (uint32, unsafe.Pointer)
}

type typedQueue[E any] struct {
	id        uint16
	subject   func(E) core.Entity
	reactions []reaction[E] // sorted by priority, then registration order
	cur, next []E
}

func (q *typedQueue[E]) swap()                             { q.cur, q.next = q.next, q.cur[:0] }
func (q *typedQueue[E]) typ() reflect.Type                 { return reflect.TypeFor[E]() }
func (q *typedQueue[E]) pending(idx uint32) unsafe.Pointer { return unsafe.Pointer(&q.next[idx]) }

func (q *typedQueue[E]) pushPending() (uint32, unsafe.Pointer) {
	var zero E
	q.next = append(q.next, zero)
	return uint32(len(q.next) - 1), unsafe.Pointer(&q.next[len(q.next)-1])
}

// deliver runs an event's handlers in order and reports false if the before hook stopped it.
func (q *typedQueue[E]) deliver(b *Bus, idx uint32) bool {
	e := q.cur[idx]
	subject := q.subject(e)
	h := b.handlers[:0]
	for i := range q.reactions {
		h = append(h, Handler{Priority: q.reactions[i].priority, Order: uint64(i)})
	}
	for i, s := range b.sources {
		from := len(h)
		h = s.Handlers(privilege.Token{}, q.id, subject, h)
		for j := from; j < len(h); j++ {
			h[j].source = i
		}
	}
	slices.SortFunc(h, compareHandlers)
	b.handlers = h
	for _, hd := range h {
		if b.before != nil && !b.before() {
			return false
		}
		if hd.Trigger {
			b.sources[hd.source].Run(privilege.Token{}, hd, subject)
			continue
		}
		q.reactions[hd.Order].fn(e)
	}
	return true
}

// Hash adds the number of queued events to the state hash.
func (b *Bus) Hash(h *determinism.Hasher) { h.Uint64(uint64(len(b.front) + len(b.back))) }

type savedEvent struct {
	T string
	V any
}

// Save puts the queued events in a save, front events first.
func (b *Bus) Save(w *snapshot.Writer) error {
	var out []savedEvent
	add := func(ev pending) error {
		q := b.queues[ev.typ]
		v, err := b.codec.Encode(reflect.NewAt(q.typ(), q.pending(ev.idx)).Elem())
		out = append(out, savedEvent{T: b.schema.types[ev.typ].name, V: v})
		return err
	}
	for i := len(b.front) - 1; i >= 0; i-- {
		if err := add(b.front[i]); err != nil {
			return err
		}
	}
	for _, ev := range b.back {
		if err := add(ev); err != nil {
			return err
		}
	}
	return w.Put("Events", out)
}

// Restore queues the events a save held.
func (b *Bus) Restore(r *snapshot.Reader) error {
	var saved []savedEvent
	if err := r.Get("Events", &saved); err != nil {
		return err
	}
	for _, ev := range saved {
		t, ok := b.schema.names[ev.T]
		if !ok {
			return fmt.Errorf("engine: event %q in the save is no longer registered", ev.T)
		}
		q := b.queues[t]
		idx, p := q.pushPending()
		if err := b.codec.Decode(reflect.NewAt(q.typ(), p).Elem(), ev.V); err != nil {
			return err
		}
		b.back = append(b.back, pending{typ: t, idx: idx})
	}
	return nil
}
