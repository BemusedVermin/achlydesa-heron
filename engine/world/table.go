package world

import (
	"errors"
	"iter"
	"reflect"
	"unsafe"

	"github.com/BurntSushi/toml"
	"github.com/mlange-42/ark/ecs"

	"github.com/BemusedVermin/achlydesa-heron/engine/core"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/privilege"
)

// RelationMarker must be the first field of a relation type.
type RelationMarker = core.RelationMarker

// Table is the handle for one registered component type.
type Table[T any] struct {
	id   uint16
	core bool
}

var (
	errCoreTable = errors.New("engine: core components are written only by the subsystem that owns them")
	errOwnLimit  = errors.New("engine: an entity has at most 64 own resources")
)

// Get returns e's component, or nil if it has none.
func (t Table[T]) Get(w *World, e core.Entity) *T {
	if !w.Alive(e) {
		return nil
	}
	return w.tables[t.id].(*store[T]).m.GetUnchecked(e.Raw(privilege.Token{}))
}

// Has reports whether e has the component.
func (t Table[T]) Has(w *World, e core.Entity) bool {
	return w.Alive(e) && w.tables[t.id].(*store[T]).m.HasUnchecked(e.Raw(privilege.Token{}))
}

// Add queues adding the component to e; it returns an error on a table a subsystem owns.
func (t Table[T]) Add(w *World, e core.Entity, v T) error {
	if t.core {
		return errCoreTable
	}
	st := w.tables[t.id].(*store[T])
	if len(st.adds) == 0 {
		w.dirty = append(w.dirty, t.id)
	}
	st.adds = append(st.adds, v)
	w.log.Queue(Command{Kind: CommandAdd, Table: t.id, Index: uint32(len(st.adds) - 1), Entity: e})
	return nil
}

// Remove queues removing the component from e; it returns an error on a table a subsystem owns.
func (t Table[T]) Remove(w *World, e core.Entity) error {
	if t.core {
		return errCoreTable
	}
	w.log.Queue(Command{Kind: CommandRemove, Table: t.id, Entity: e})
	return nil
}

// Index returns the table's index in registration order.
func (t Table[T]) Index() uint16 { return t.id }

// Links is the handle for one registered relation type.
type Links[R any] struct{ id uint16 }

// Relate queues linking from to to; an entity has at most one target per relation type.
func (l Links[R]) Relate(w *World, from, to core.Entity) {
	w.log.Queue(Command{Kind: CommandRelate, Table: l.id, Entity: from, Other: to})
}

// Unrelate queues removing from's link; unlinking a resource interrupts whatever holds it.
func (l Links[R]) Unrelate(w *World, from core.Entity) {
	w.log.Queue(Command{Kind: CommandUnrelate, Table: l.id, Entity: from})
}

// Target returns the entity from is linked to, or the zero entity.
func (l Links[R]) Target(w *World, from core.Entity) core.Entity {
	if !w.Alive(from) {
		return core.Entity{}
	}
	return core.Wrap(privilege.Token{}, w.tables[l.id].target(from.Raw(privilege.Token{})))
}

// Index returns the relation's table index.
func (l Links[R]) Index() uint16 { return l.id }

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

func filter[F any](w *World, key [5]uint16, mk func(*ecs.World) *F) *F {
	if f, ok := w.filters[key]; ok {
		return f.(*F)
	}
	f := mk(w.ecs)
	w.filters[key] = f
	return f
}

// The QueryN functions return a closure small enough to inline, so a range loop over it allocates nothing.

// Query1 iterates every entity that has the component.
func Query1[A any](w *World, a Table[A]) iter.Seq2[core.Entity, *A] {
	return func(yield func(core.Entity, *A) bool) { query1(w, a, yield) }
}

func query1[A any](w *World, a Table[A], yield func(core.Entity, *A) bool) {
	q := filter(w, [5]uint16{1, a.id}, ecs.NewFilter1[A]).Query()
	for q.Next() {
		if !yield(core.Wrap(privilege.Token{}, q.Entity()), q.Get()) {
			q.Close()
			return
		}
	}
}

// Query2 iterates every entity that has both components.
func Query2[A, B any](w *World, a Table[A], b Table[B]) iter.Seq2[core.Entity, Row2[A, B]] {
	return func(yield func(core.Entity, Row2[A, B]) bool) { query2(w, a, b, yield) }
}

func query2[A, B any](w *World, a Table[A], b Table[B], yield func(core.Entity, Row2[A, B]) bool) {
	q := filter(w, [5]uint16{2, a.id, b.id}, ecs.NewFilter2[A, B]).Query()
	for q.Next() {
		pa, pb := q.Get()
		if !yield(core.Wrap(privilege.Token{}, q.Entity()), Row2[A, B]{pa, pb}) {
			q.Close()
			return
		}
	}
}

// Query3 iterates every entity that has all three components.
func Query3[A, B, C any](w *World, a Table[A], b Table[B], c Table[C]) iter.Seq2[core.Entity, Row3[A, B, C]] {
	return func(yield func(core.Entity, Row3[A, B, C]) bool) { query3(w, a, b, c, yield) }
}

func query3[A, B, C any](w *World, a Table[A], b Table[B], c Table[C], yield func(core.Entity, Row3[A, B, C]) bool) {
	q := filter(w, [5]uint16{3, a.id, b.id, c.id}, ecs.NewFilter3[A, B, C]).Query()
	for q.Next() {
		pa, pb, pc := q.Get()
		if !yield(core.Wrap(privilege.Token{}, q.Entity()), Row3[A, B, C]{pa, pb, pc}) {
			q.Close()
			return
		}
	}
}

// Query4 iterates every entity that has all four components.
func Query4[A, B, C, D any](w *World, a Table[A], b Table[B], c Table[C], d Table[D]) iter.Seq2[core.Entity, Row4[A, B, C, D]] {
	return func(yield func(core.Entity, Row4[A, B, C, D]) bool) { query4(w, a, b, c, d, yield) }
}

func query4[A, B, C, D any](w *World, a Table[A], b Table[B], c Table[C], d Table[D], yield func(core.Entity, Row4[A, B, C, D]) bool) {
	q := filter(w, [5]uint16{4, a.id, b.id, c.id, d.id}, ecs.NewFilter4[A, B, C, D]).Query()
	for q.Next() {
		pa, pb, pc, pd := q.Get()
		if !yield(core.Wrap(privilege.Token{}, q.Entity()), Row4[A, B, C, D]{pa, pb, pc, pd}) {
			q.Close()
			return
		}
	}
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
