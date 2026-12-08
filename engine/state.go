package engine

import (
	"cmp"
	"errors"
	"iter"
	"math/bits"
	"reflect"
	"slices"
	"unsafe"

	"github.com/BurntSushi/toml"
	"github.com/mlange-42/ark/ecs"
)

// Table is the handle for one registered component type.
type Table[T any] struct {
	id   uint16
	core bool
}

// Get returns e's component, or nil if it has none.
func (t Table[T]) Get(s *Engine, e Entity) *T {
	if !s.alive(e) {
		return nil
	}
	return s.tables[t.id].(*store[T]).m.GetUnchecked(e.id)
}

// Has reports whether e has the component.
func (t Table[T]) Has(s *Engine, e Entity) bool {
	return s.alive(e) && s.tables[t.id].(*store[T]).m.HasUnchecked(e.id)
}

var (
	errCoreTable = errors.New("engine: core components are written only by the core")
	errOwnLimit  = errors.New("engine: an entity has at most 64 own resources")
)

// Add queues adding the component to e; it returns an error on a table the core owns.
func (t Table[T]) Add(s *Engine, e Entity, v T) error {
	if t.core {
		return errCoreTable
	}
	st := s.tables[t.id].(*store[T])
	if len(st.adds) == 0 {
		s.dirty = append(s.dirty, t.id)
	}
	st.adds = append(st.adds, v)
	s.queue(command{kind: cmdAdd, table: t.id, idx: uint32(len(st.adds) - 1), e: e})
	return nil
}

// Remove queues removing the component from e; it returns an error on a table the core owns.
func (t Table[T]) Remove(s *Engine, e Entity) error {
	if t.core {
		return errCoreTable
	}
	s.queue(command{kind: cmdRemove, table: t.id, e: e})
	return nil
}

// Links is the handle for one registered relation type.
type Links[R any] struct{ id uint16 }

// Relate queues linking from to to; an entity has at most one target per relation type.
func (l Links[R]) Relate(s *Engine, from, to Entity) {
	s.queue(command{kind: cmdRelate, table: l.id, e: from, e2: to})
}

// Unrelate queues removing from's link; unlinking a resource interrupts whatever holds it.
func (l Links[R]) Unrelate(s *Engine, from Entity) {
	s.queue(command{kind: cmdUnrelate, table: l.id, e: from})
}

// Target returns the entity from is linked to, or the zero entity.
func (l Links[R]) Target(s *Engine, from Entity) Entity {
	if !s.alive(from) {
		return Entity{}
	}
	return Entity{s.tables[l.id].target(from.id)}
}

// ResourceOf is the relation from an own resource to the agent it belongs to.
type ResourceOf struct {
	RelationMarker
	bit uint8
}

// Core holds the handles of the core's own components, which are read through their read methods.
var Core struct {
	ResourceOf  Links[ResourceOf]
	HeldBy      Table[HeldBy]
	Agent       Table[Agent]
	Running     Table[Running]
	Triggers    Table[Triggers]
	Scoped      Table[Scoped]
	Spawned     Table[Spawned]
	Interrupted Events[Interrupted]
}

// Row2 is one entity's components in a two-component query.
type Row2[A, B any] struct {
	A *A
	B *B
}

// Row3 is one entity's components in a three-component query.
type Row3[A, B, C any] struct {
	A *A
	B *B
	C *C
}

// Row4 is one entity's components in a four-component query.
type Row4[A, B, C, D any] struct {
	A *A
	B *B
	C *C
	D *D
}

func filter[F any](s *Engine, key [5]uint16, mk func(*ecs.World) *F) *F {
	if f, ok := s.filters[key]; ok {
		return f.(*F)
	}
	f := mk(s.world)
	s.filters[key] = f
	return f
}

// The QueryN functions return a closure small enough to inline, so a range loop over it allocates nothing.

// Query1 iterates every entity that has the component.
func Query1[A any](s *Engine, a Table[A]) iter.Seq2[Entity, *A] {
	return func(yield func(Entity, *A) bool) { query1(s, a, yield) }
}

func query1[A any](s *Engine, a Table[A], yield func(Entity, *A) bool) {
	q := filter(s, [5]uint16{1, a.id}, ecs.NewFilter1[A]).Query()
	for q.Next() {
		if !yield(Entity{q.Entity()}, q.Get()) {
			q.Close()
			return
		}
	}
}

// Query2 iterates every entity that has both components.
func Query2[A, B any](s *Engine, a Table[A], b Table[B]) iter.Seq2[Entity, Row2[A, B]] {
	return func(yield func(Entity, Row2[A, B]) bool) { query2(s, a, b, yield) }
}

func query2[A, B any](s *Engine, a Table[A], b Table[B], yield func(Entity, Row2[A, B]) bool) {
	q := filter(s, [5]uint16{2, a.id, b.id}, ecs.NewFilter2[A, B]).Query()
	for q.Next() {
		pa, pb := q.Get()
		if !yield(Entity{q.Entity()}, Row2[A, B]{pa, pb}) {
			q.Close()
			return
		}
	}
}

// Query3 iterates every entity that has all three components.
func Query3[A, B, C any](s *Engine, a Table[A], b Table[B], c Table[C]) iter.Seq2[Entity, Row3[A, B, C]] {
	return func(yield func(Entity, Row3[A, B, C]) bool) { query3(s, a, b, c, yield) }
}

func query3[A, B, C any](s *Engine, a Table[A], b Table[B], c Table[C], yield func(Entity, Row3[A, B, C]) bool) {
	q := filter(s, [5]uint16{3, a.id, b.id, c.id}, ecs.NewFilter3[A, B, C]).Query()
	for q.Next() {
		pa, pb, pc := q.Get()
		if !yield(Entity{q.Entity()}, Row3[A, B, C]{pa, pb, pc}) {
			q.Close()
			return
		}
	}
}

// Query4 iterates every entity that has all four components.
func Query4[A, B, C, D any](s *Engine, a Table[A], b Table[B], c Table[C], d Table[D]) iter.Seq2[Entity, Row4[A, B, C, D]] {
	return func(yield func(Entity, Row4[A, B, C, D]) bool) { query4(s, a, b, c, d, yield) }
}

func query4[A, B, C, D any](s *Engine, a Table[A], b Table[B], c Table[C], d Table[D], yield func(Entity, Row4[A, B, C, D]) bool) {
	q := filter(s, [5]uint16{4, a.id, b.id, c.id, d.id}, ecs.NewFilter4[A, B, C, D]).Query()
	for q.Next() {
		pa, pb, pc, pd := q.Get()
		if !yield(Entity{q.Entity()}, Row4[A, B, C, D]{pa, pb, pc, pd}) {
			q.Close()
			return
		}
	}
}

// TemplateDef spawns an entity with its components, children, triggers, mode scope and whether the space places it.
type TemplateDef struct {
	policy     uint16
	everyTick  bool
	components []templateValue
	children   []templateChild
	triggers   []Ref[TriggerDef]
	scope      ModeID
	scoped     bool
	unplaced   bool // place = false: the space never places the entity
}

type templateValue struct {
	table uint16
	value any
}

type templateChild struct {
	template Ref[TemplateDef]
	relation uint16 // table index + 1; 0 means the child is not related to its parent
}

// Spawn returns a new entity now and queues its template's components, which Table.Add calls made after it override.
func Spawn(s *Engine, t Ref[TemplateDef], at Point) (Entity, error) {
	var e ecs.Entity
	if n := len(s.reserve); n > 0 {
		e = s.reserve[n-1]
		s.reserve = s.reserve[:n-1]
	} else if s.world.IsLocked() {
		return Entity{}, errors.New("engine: spawn reserve exhausted while a query runs")
	} else {
		e = s.world.NewEntity()
	}
	s.spawnedSinceCommit++
	s.setBorn(e)
	s.queue(command{kind: cmdSpawn, table: t.kind, idx: t.id, e: Entity{e}, at: at})
	return Entity{e}, nil
}

// Despawn queues removing an entity and every entity it owns through resource_of, interrupting every action that runs on, holds or targets any of them.
func Despawn(s *Engine, e Entity) {
	s.queue(command{kind: cmdDespawn, e: e})
}

type tableStore interface {
	bind(w *ecs.World)
	arkID() ecs.ID
	typ() reflect.Type
	ptr(e ecs.Entity) unsafe.Pointer
	decode(md *toml.MetaData, p toml.Primitive) (any, error)
	setValue(e ecs.Entity, v any)
	applyAdd(e ecs.Entity, i uint32)
	remove(e ecs.Entity)
	relate(e, to ecs.Entity)
	target(e ecs.Entity) ecs.Entity
	clearAdds()
	addValue(i uint32) unsafe.Pointer
	pushAdd() uint32
}

type store[T any] struct {
	id   ecs.ID
	m    *ecs.Map[T]
	adds []T
}

func (st *store[T]) bind(w *ecs.World) {
	st.id = ecs.ComponentID[T](w)
	st.m = ecs.NewMap[T](w)
}

func (st *store[T]) arkID() ecs.ID     { return st.id }
func (st *store[T]) typ() reflect.Type { return reflect.TypeFor[T]() }
func (st *store[T]) clearAdds()        { st.adds = st.adds[:0] }
func (st *store[T]) remove(e ecs.Entity) {
	if st.m.HasUnchecked(e) {
		st.m.Remove(e)
	}
}

func (st *store[T]) ptr(e ecs.Entity) unsafe.Pointer { return unsafe.Pointer(st.m.GetUnchecked(e)) }

func (st *store[T]) decode(md *toml.MetaData, p toml.Primitive) (any, error) {
	var v T
	err := md.PrimitiveDecode(p, &v)
	return v, err
}

func (st *store[T]) put(e ecs.Entity, v *T) {
	if c := st.m.GetUnchecked(e); c != nil {
		*c = *v
		return
	}
	st.m.Add(e, v)
}

func (st *store[T]) setValue(e ecs.Entity, v any) {
	val := v.(T)
	st.put(e, &val)
}

func (st *store[T]) applyAdd(e ecs.Entity, i uint32) { st.put(e, &st.adds[i]) }

func (st *store[T]) relate(e, to ecs.Entity) {
	if st.m.HasUnchecked(e) {
		st.m.SetRelation(e, to)
		return
	}
	var zero T
	st.m.Add(e, &zero, to)
}

func (st *store[T]) target(e ecs.Entity) ecs.Entity {
	if !st.m.HasUnchecked(e) {
		return ecs.Entity{}
	}
	return st.m.GetRelationUnchecked(e)
}

func (st *store[T]) addValue(i uint32) unsafe.Pointer { return unsafe.Pointer(&st.adds[i]) }

func (st *store[T]) pushAdd() uint32 {
	var zero T
	st.adds = append(st.adds, zero)
	return uint32(len(st.adds) - 1)
}

type cmdKind uint8

const (
	cmdSpawn cmdKind = iota
	cmdDespawn
	cmdAdd
	cmdRemove
	cmdRelate
	cmdUnrelate
	cmdAddTrigger
	cmdRemoveTrigger
	cmdInterrupt
	cmdSetMode
	cmdScope
	cmdStart
)

// command is one queued structural change; table and idx mean different things per kind.
type command struct {
	kind  cmdKind
	table uint16
	idx   uint32
	e, e2 Entity
	at    Point
}

func (s *Engine) queue(c command) { s.cmds = append(s.cmds, c) }

func (s *Engine) alive(e Entity) bool { return !e.IsZero() && s.world.Alive(e.id) }

func (s *Engine) setBorn(e ecs.Entity) {
	for int(e.ID()) >= len(s.born) {
		s.born = append(s.born, 0)
	}
	s.nextBorn++
	s.born[e.ID()] = s.nextBorn
}

func (s *Engine) newEntity() ecs.Entity {
	e := s.world.NewEntity()
	s.setBorn(e)
	return e
}

// fail records an error met during the tick, for Step to return.
func (s *Engine) fail(err error) {
	if err != nil {
		s.errs = append(s.errs, err)
	}
}

func (s *Engine) commit() {
	for i := 0; i < len(s.cmds); i++ {
		s.fail(s.apply(s.cmds[i]))
	}
	s.cmds = s.cmds[:0]
	for _, id := range s.dirty {
		s.tables[id].clearAdds()
	}
	s.dirty = s.dirty[:0]
	s.deliver()
	s.refill()
}

func (s *Engine) refill() {
	if s.spawnedSinceCommit*2 > s.reserveTarget {
		s.reserveTarget = s.spawnedSinceCommit * 2
	}
	s.spawnedSinceCommit = 0
	for len(s.reserve) < s.reserveTarget {
		s.reserve = append(s.reserve, s.world.NewEntity())
	}
}

func (s *Engine) apply(c command) error {
	switch c.kind {
	case cmdSpawn:
		if s.alive(c.e) {
			ref := Ref[TemplateDef]{kind: c.table, id: c.idx}
			s.spawnTemplate(c.e.id, ref, c.at)
			s.place(c.e, ref, c.at)
		}
	case cmdDespawn:
		s.despawn(c.e)
	case cmdAdd:
		if s.alive(c.e) {
			s.tables[c.table].applyAdd(c.e.id, c.idx)
		}
	case cmdRemove:
		if s.alive(c.e) {
			s.tables[c.table].remove(c.e.id)
		}
	case cmdRelate:
		if s.alive(c.e) && s.alive(c.e2) {
			return s.relate(c.e.id, c.e2.id, c.table)
		}
	case cmdUnrelate:
		if s.alive(c.e) {
			s.unrelate(c.e.id, c.table)
		}
	case cmdAddTrigger:
		if s.alive(c.e) {
			s.addTrigger(c.e.id, Ref[TriggerDef]{kind: kindTrigger, id: c.idx})
		}
	case cmdRemoveTrigger:
		if s.alive(c.e) {
			s.removeTrigger(c.e.id, Ref[TriggerDef]{kind: kindTrigger, id: c.idx})
		}
	case cmdInterrupt:
		if s.alive(c.e) {
			s.interruptAll(c.e, Ref[ActionDef]{kind: c.table, id: c.idx})
		}
	case cmdSetMode:
		s.changeMode(ModeID(c.idx))
	case cmdStart:
		return s.startQueued(Intent{Agent: c.e, Target: c.e2, Action: Ref[ActionDef]{kind: c.table, id: c.idx}, Aim: c.at})
	case cmdScope:
		if s.alive(c.e) {
			s.tables[coreScoped].setValue(c.e.id, Scoped{mode: ModeID(c.idx)})
		}
	}
	return nil
}

func (s *Engine) spawnTemplate(e ecs.Entity, ref Ref[TemplateDef], at Point) {
	t := Def(s, ref)
	if t == nil {
		return
	}
	for _, v := range t.components {
		s.tables[v.table].setValue(e, v.value)
	}
	s.tables[coreSpawned].setValue(e, Spawned{template: ref})
	if t.policy != 0 {
		s.tables[coreAgent].setValue(e, Agent{policy: t.policy, everyTick: t.everyTick, due: true})
		s.tables[coreRunning].setValue(e, Running{})
	}
	if t.scoped {
		s.tables[coreScoped].setValue(e, Scoped{mode: t.scope})
	}
	for _, tr := range t.triggers {
		s.addTrigger(e, tr)
	}
	for _, ch := range t.children {
		ce := s.newEntity()
		s.spawnTemplate(ce, ch.template, at)
		s.place(Entity{ce}, ch.template, at)
		if ch.relation != 0 {
			s.fail(s.relate(ce, e, ch.relation-1))
		}
	}
}

func (s *Engine) place(e Entity, ref Ref[TemplateDef], at Point) {
	if t := Def(s, ref); s.space != nil && (t == nil || !t.unplaced) {
		s.space.Place(e, at)
	}
}

func (s *Engine) relate(e, to ecs.Entity, table uint16) error {
	if table != coreResourceOf {
		s.tables[table].relate(e, to)
		return nil
	}
	old := s.tables[coreResourceOf].target(e)
	if old == to {
		return nil
	}
	var used uint64
	for r := range Resources(s, Entity{to}) {
		used |= 1 << Core.ResourceOf.get(s, r).bit
	}
	if used == ^uint64(0) {
		return errOwnLimit
	}
	if !old.IsZero() {
		s.unrelate(e, coreResourceOf)
	}
	s.tables[coreResourceOf].relate(e, to)
	s.owned.Add(to, e)
	s.resourceOf(e).bit = uint8(bits.TrailingZeros64(^used))
	return nil
}

func (s *Engine) unrelate(e ecs.Entity, table uint16) {
	if table != coreResourceOf {
		s.tables[table].remove(e)
		return
	}
	s.interruptHolders(Entity{e})
	s.owned.Remove(s.ownerOf(Entity{e}).id, e)
	s.tables[table].remove(e)
}

func (s *Engine) resourceOf(e ecs.Entity) *ResourceOf {
	return s.tables[coreResourceOf].(*store[ResourceOf]).m.GetUnchecked(e)
}

func (l Links[R]) get(s *Engine, e Entity) *R {
	return s.tables[l.id].(*store[R]).m.GetUnchecked(e.id)
}

// despawn removes e and, through resource_of, every entity it owns directly or down a chain: each owner's resources go first, oldest first, then the owner.
func (s *Engine) despawn(e Entity) {
	if !s.alive(e) {
		return
	}
	order, stack := s.cascade[:0], append(s.cascadeStack[:0], e)
	for len(stack) > 0 {
		x := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		order = append(order, x)
		n := len(stack)
		for r := range Resources(s, x) {
			if r != e { // a resource_of cycle leads back only to e, since every other entity has one owner
				stack = append(stack, r)
			}
		}
		slices.SortFunc(stack[n:], func(a, b Entity) int { return cmp.Compare(s.bornOf(a), s.bornOf(b)) })
	}
	for i := len(order) - 1; i >= 0; i-- {
		s.despawnOne(order[i])
	}
	s.cascade, s.cascadeStack = order[:0], stack[:0]
}

func (s *Engine) bornOf(e Entity) uint64 {
	if int(e.id.ID()) < len(s.born) {
		return s.born[e.id.ID()]
	}
	return 0
}

func (s *Engine) despawnOne(e Entity) {
	if !s.alive(e) {
		return
	}
	s.interruptHolders(e)
	for r := Core.Running.Get(s, e); r != nil && r.count > 0; r = Core.Running.Get(s, e) {
		s.endAction(r.actions[r.count-1], true)
	}
	if l := s.targeting.Of(e.id.ID()); len(l) > 0 {
		ids := append(s.targetBuf[:0], l...)
		slices.Sort(ids) // slot order, as the interrupts always came
		for _, id := range ids {
			if a := &s.acts[id]; a.live && a.intent.Target == e {
				s.endAction(id, true)
			}
		}
		s.targetBuf = ids[:0]
	}
	if t := Core.Triggers.Get(s, e); t != nil {
		s.unindexTriggers(e, t)
	}
	s.owned.Remove(s.ownerOf(e).id, e.id)
	s.owned.Clear(e.id)
	if s.forgetter != nil {
		s.forgetter.Forget(e)
	}
	s.world.RemoveEntity(e.id)
}

func (s *Engine) changeMode(m ModeID) {
	if m == s.mode {
		return
	}
	old := s.mode
	s.mode = m
	doomed := s.scratchEntities[:0]
	for e, sc := range Query1(s, Core.Scoped) {
		if sc.mode == old {
			doomed = append(doomed, e)
		}
	}
	for _, e := range doomed {
		s.despawn(e)
	}
	s.scratchEntities = doomed[:0]
}

func removeFirst[T comparable](list []T, v T) []T {
	if i := slices.Index(list, v); i >= 0 {
		return slices.Delete(list, i, i+1)
	}
	return list
}
