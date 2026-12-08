package engine

import (
	"cmp"
	"reflect"
	"slices"
	"unsafe"

	"github.com/mlange-42/ark/ecs"
)

// Events is the handle for one registered event type.
type Events[E any] struct{ id uint16 }

// Emit queues an event at the back of the queue, delivered at the next commit.
func (ev Events[E]) Emit(s *Engine, e E) {
	q := s.evqs[ev.id].(*evQueue[E])
	q.next = append(q.next, e)
	s.evBack = append(s.evBack, evRef{ev.id, uint32(len(q.next) - 1)})
}

// EmitFirst queues an event at the front of the queue.
func (ev Events[E]) EmitFirst(s *Engine, e E) {
	q := s.evqs[ev.id].(*evQueue[E])
	q.next = append(q.next, e)
	s.evFront = append(s.evFront, evRef{ev.id, uint32(len(q.next) - 1)})
}

// TriggerDef runs effects when an event of a type happens within a scope of the entity carrying it.
type TriggerDef struct {
	On       EventRef    `toml:"on"`
	Scope    ScopeRef    `toml:"scope"`
	Priority int16       `toml:"priority"`
	Run      []EffectRef `toml:"run"`
}

// AddTrigger queues attaching a trigger to an entity.
func AddTrigger(s *Engine, e Entity, t Ref[TriggerDef]) {
	s.queue(command{kind: cmdAddTrigger, idx: t.id, e: e})
}

// RemoveTrigger queues detaching a trigger from an entity.
func RemoveTrigger(s *Engine, e Entity, t Ref[TriggerDef]) {
	s.queue(command{kind: cmdRemoveTrigger, idx: t.id, e: e})
}

// Triggers holds the triggers attached to an entity.
type Triggers struct {
	list []Ref[TriggerDef]
}

// All appends the entity's triggers to buf and returns it.
func (t *Triggers) All(buf []Ref[TriggerDef]) []Ref[TriggerDef] { return append(buf, t.list...) }

// Feed is the handle for one presentation event type.
type Feed[E any] struct{ id uint16 }

// Present appends a presentation event for this tick.
func (f Feed[E]) Present(s *Engine, e E) {
	q := s.feeds[f.id].(*feedOf[E])
	q.items = append(q.items, e)
}

// Drain appends this tick's presentation events of the type to buf and returns it.
func (f Feed[E]) Drain(s *Engine, buf []E) []E {
	return append(buf, s.feeds[f.id].(*feedOf[E]).items...)
}

type feedQueue interface{ reset() }

type feedOf[E any] struct{ items []E }

func (f *feedOf[E]) reset() { f.items = f.items[:0] }

type eventDef[E any] struct {
	subject   func(E) Entity
	reactions []reaction[E]
}

type reaction[E any] struct {
	fn       func(c *Ctx, event E)
	priority int16
	global   int
}

type evRef struct {
	typ uint16
	idx uint32
}

type eventQueue interface {
	swap()
	deliver(s *Engine, idx uint32)
	typ() reflect.Type
	pending(idx uint32) unsafe.Pointer
	pushPending() (uint32, unsafe.Pointer)
}

type evQueue[E any] struct {
	id        uint16
	def       *eventDef[E]
	reactions []reaction[E] // sorted by priority, then registration order
	cur, next []E
}

func (q *evQueue[E]) swap()                             { q.cur, q.next = q.next, q.cur[:0] }
func (q *evQueue[E]) typ() reflect.Type                 { return reflect.TypeFor[E]() }
func (q *evQueue[E]) pending(idx uint32) unsafe.Pointer { return unsafe.Pointer(&q.next[idx]) }

func (q *evQueue[E]) pushPending() (uint32, unsafe.Pointer) {
	var zero E
	q.next = append(q.next, zero)
	return uint32(len(q.next) - 1), unsafe.Pointer(&q.next[len(q.next)-1])
}

type handler struct {
	priority int16
	trigger  bool
	order    uint64
	carrier  Entity
	def      *TriggerDef
}

func compareHandlers(a, b handler) int {
	if c := cmp.Compare(b.priority, a.priority); c != 0 {
		return c
	}
	if a.trigger != b.trigger {
		if a.trigger {
			return 1
		}
		return -1
	}
	return cmp.Compare(a.order, b.order)
}

func (q *evQueue[E]) deliver(s *Engine, idx uint32) {
	e := q.cur[idx]
	subject := q.def.subject(e)
	h := s.handlers[:0]
	for i := range q.reactions {
		h = append(h, handler{priority: q.reactions[i].priority, order: uint64(i)})
	}
	for _, t := range s.trigIdx[q.id] {
		d := Def(s, Ref[TriggerDef]{kind: kindTrigger, id: t.def})
		if d == nil || !s.inScope(d.Scope, t.e, subject) {
			continue
		}
		h = append(h, handler{priority: d.Priority, trigger: true, order: t.born<<16 | uint64(t.slot), carrier: t.e, def: d})
	}
	slices.SortFunc(h, compareHandlers)
	s.handlers = h
	for _, hd := range h {
		s.marks = s.marks[:0]
		if hd.trigger {
			s.runEffects(hd.def.Run, hd.carrier, Intent{Agent: hd.carrier, Target: subject}, 0, 0)
			continue
		}
		r := &q.reactions[hd.order]
		c := s.newCtx(Entity{}, Intent{}, 0, 0)
		c.Rand = s.reactRand[r.global]
		r.fn(c, e)
	}
}

func (s *Engine) deliver() {
	if len(s.evFront) == 0 && len(s.evBack) == 0 {
		return
	}
	for _, q := range s.evqs {
		q.swap()
	}
	order := s.evOrder[:0]
	for i := len(s.evFront) - 1; i >= 0; i-- {
		order = append(order, s.evFront[i])
	}
	order = append(order, s.evBack...)
	s.evFront, s.evBack = s.evFront[:0], s.evBack[:0]
	for _, ev := range order {
		s.evqs[ev.typ].deliver(s, ev.idx)
	}
	s.evOrder = order[:0]
}

const (
	scopeSelf uint8 = iota
	scopeAny
	scopeRelation
)

func (s *Engine) inScope(sc ScopeRef, carrier, subject Entity) bool {
	switch sc.kind {
	case scopeSelf:
		return carrier == subject
	case scopeAny:
		return true
	default:
		return Entity{s.tables[sc.relation].target(carrier.id)} == subject
	}
}

type trigEntry struct {
	e    Entity
	def  uint32
	born uint64
	slot uint16
}

func (s *Engine) addTrigger(e ecs.Entity, t Ref[TriggerDef]) {
	st := s.tables[coreTriggers].(*store[Triggers])
	tr := st.m.GetUnchecked(e)
	if tr == nil {
		st.put(e, &Triggers{})
		tr = st.m.GetUnchecked(e)
	} else {
		s.unindexTriggers(Entity{e}, tr)
	}
	tr.list = append(tr.list, t)
	s.indexTriggers(e, tr)
}

func (s *Engine) removeTrigger(e ecs.Entity, t Ref[TriggerDef]) {
	tr := Core.Triggers.Get(s, Entity{e})
	if tr == nil {
		return
	}
	s.unindexTriggers(Entity{e}, tr)
	tr.list = removeFirst(tr.list, t)
	s.indexTriggers(e, tr)
}

func (s *Engine) indexTriggers(e ecs.Entity, tr *Triggers) {
	for slot, ref := range tr.list {
		d := Def(s, ref)
		if d == nil || d.On.id == 0 {
			continue
		}
		ev := d.On.id - 1
		s.trigIdx[ev] = append(s.trigIdx[ev], trigEntry{e: Entity{e}, def: ref.id, born: s.born[e.ID()], slot: uint16(slot)})
	}
}

func (s *Engine) unindexTriggers(e Entity, tr *Triggers) {
	for _, ref := range tr.list {
		if d := Def(s, ref); d != nil && d.On.id != 0 {
			ev := d.On.id - 1
			s.trigIdx[ev] = slices.DeleteFunc(s.trigIdx[ev], func(t trigEntry) bool { return t.e == e })
		}
	}
}

func (s *Engine) rebuildTriggerIndex() {
	for i := range s.trigIdx {
		s.trigIdx[i] = s.trigIdx[i][:0]
	}
	for e, tr := range Query1(s, Core.Triggers) {
		s.indexTriggers(e.id, tr)
	}
}
