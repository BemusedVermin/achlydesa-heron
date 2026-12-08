package world

import (
	"cmp"
	"fmt"
	"iter"
	"math/bits"
	"reflect"
	"slices"

	"github.com/BurntSushi/toml"
	"github.com/mlange-42/ark/ecs"

	"github.com/BemusedVermin/achlydesa-heron/engine/core"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/lookup"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/privilege"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/snapshot"
)

// Despawner is told of every entity about to be removed, after the entities it owns and before its components go, so a subsystem can drop what it holds for the entity.
type Despawner interface {
	Despawn(_ privilege.Token, e core.Entity)
}

// Releaser is told before a resource stops belonging to its owner, so a subsystem can end whatever holds it.
type Releaser interface {
	Release(_ privilege.Token, e core.Entity)
}

// World is one engine's entities and tables.
type World struct {
	// ResourceOf is the relation from an own resource to the agent it belongs to.
	ResourceOf Links[ResourceOf]

	ecs        *ecs.World
	schema     *Schema
	log        *Log
	codec      snapshot.Codec
	tables     []tableStore
	ownership  *store[ResourceOf] // table 0, held typed for the ownership lookups of every claim
	arkTable   [256]int16
	filters    map[[5]uint16]any
	owned      lookup.Owned
	despawners []Despawner
	releasers  []Releaser
	dirty      []uint16

	born               []uint64 // creation order by entity ID, for trigger ordering
	nextBorn           uint64
	reserve            []ecs.Entity // empty entities created at commits, handed out by Spawn
	reserveTarget      int
	spawnedSinceCommit int

	cascade      []core.Entity // a despawn's entities in reverse despawn order
	cascadeStack []core.Entity // owners whose resources a despawn has yet to collect
}

// New returns an empty world with a table for every registered type, whose queued changes go to log, and the Controller that only the engine's wiring holds.
func New(schema *Schema, log *Log, codec snapshot.Codec) (*World, *Controller, error) {
	if err := schema.init(); err != nil {
		return nil, nil, err
	}
	w := &World{
		ecs: ecs.NewWorld(), schema: schema, log: log, codec: codec,
		filters: map[[5]uint16]any{}, reserveTarget: 64, ResourceOf: schema.resourceOf,
	}
	for i := range w.arkTable {
		w.arkTable[i] = -1
	}
	for i, t := range schema.tables {
		st := t.newStore()
		st.bind(w.ecs)
		w.tables = append(w.tables, st)
		w.arkTable[st.arkID().Index()] = int16(i)
	}
	w.ownership = w.tables[0].(*store[ResourceOf])
	handlers := map[CommandKind]CommandHandler{
		CommandDespawn:  {Apply: w.applyDespawn, Save: w.saveCommand, Restore: w.restoreCommand},
		CommandAdd:      {Apply: w.applyAdd, Save: w.saveCommand, Restore: w.restoreCommand},
		CommandRemove:   {Apply: w.applyRemove, Save: w.saveCommand, Restore: w.restoreCommand},
		CommandRelate:   {Apply: w.applyRelate, Save: w.saveCommand, Restore: w.restoreCommand},
		CommandUnrelate: {Apply: w.applyUnrelate, Save: w.saveCommand, Restore: w.restoreCommand},
	}
	for _, kind := range []CommandKind{CommandDespawn, CommandAdd, CommandRemove, CommandRelate, CommandUnrelate} {
		if err := log.Handle(kind, handlers[kind]); err != nil {
			return nil, nil, err
		}
	}
	return w, &Controller{w}, nil
}

// onDespawn adds a subsystem to tell of each despawn; they run in the order added.
func (w *World) onDespawn(d Despawner) { w.despawners = append(w.despawners, d) }

// onRelease adds a subsystem to tell before a resource is released.
func (w *World) onRelease(r Releaser) { w.releasers = append(w.releasers, r) }

// Alive reports whether e is an entity that exists now.
func (w *World) Alive(e core.Entity) bool {
	return !e.IsZero() && w.ecs.Alive(e.Raw(privilege.Token{}))
}

// Despawn queues removing an entity and every entity it owns through resource_of, interrupting every action that runs on, holds or targets any of them.
func (w *World) Despawn(e core.Entity) { w.log.Queue(Command{Kind: CommandDespawn, Entity: e}) }

// spawn returns a new live entity with no components, from the reserve made at the last commit when it has one.
func (w *World) spawn() (core.Entity, error) {
	var e ecs.Entity
	if n := len(w.reserve); n > 0 {
		e = w.reserve[n-1]
		w.reserve = w.reserve[:n-1]
	} else if w.ecs.IsLocked() {
		return core.Entity{}, fmt.Errorf("engine: spawn reserve exhausted while a query runs")
	} else {
		e = w.ecs.NewEntity()
	}
	w.spawnedSinceCommit++
	w.setBorn(e)
	return core.Wrap(privilege.Token{}, e), nil
}

// create returns a new live entity with no components at once, for a commit that spawns children.
func (w *World) create() core.Entity {
	e := w.ecs.NewEntity()
	w.setBorn(e)
	return core.Wrap(privilege.Token{}, e)
}

func (w *World) setBorn(e ecs.Entity) {
	for int(e.ID()) >= len(w.born) {
		w.born = append(w.born, 0)
	}
	w.nextBorn++
	w.born[e.ID()] = w.nextBorn
}

// createdAt returns when e was created relative to every other entity: a larger number is later; 0 for an entity never counted.
func (w *World) createdAt(e core.Entity) uint64 {
	if int(e.Raw(privilege.Token{}).ID()) < len(w.born) {
		return w.born[e.Raw(privilege.Token{}).ID()]
	}
	return 0
}

// endCommit clears the values queued adds held, once the commit has applied them.
func (w *World) endCommit() {
	for _, id := range w.dirty {
		w.tables[id].clearAdds()
	}
	w.dirty = w.dirty[:0]
}

// refill tops the spawn reserve up, growing it to twice what the last commit's spawns needed.
func (w *World) refill() {
	if w.spawnedSinceCommit*2 > w.reserveTarget {
		w.reserveTarget = w.spawnedSinceCommit * 2
	}
	w.spawnedSinceCommit = 0
	for len(w.reserve) < w.reserveTarget {
		w.reserve = append(w.reserve, w.ecs.NewEntity())
	}
}

// setValue writes a component value of table index i to e at once, for a commit that builds an entity from a template.
func (w *World) setValue(table uint16, e core.Entity, v any) {
	w.tables[table].setValue(e.Raw(privilege.Token{}), v)
}

// decodeValue decodes a template's value for the component at table index i.
func (w *World) decodeValue(table uint16, metadata *toml.MetaData, primitive toml.Primitive) (any, error) {
	return w.tables[table].decode(metadata, primitive)
}

// relateNow links e to to at once through the relation at table index i; a template's children use it.
func (w *World) relateNow(e, to core.Entity, table uint16) error {
	return w.relate(e.Raw(privilege.Token{}), to.Raw(privilege.Token{}), table)
}

func (w *World) alive(e ecs.Entity) bool { return !e.IsZero() && w.ecs.Alive(e) }

func (w *World) relate(e, to ecs.Entity, table uint16) error {
	if table != 0 {
		w.tables[table].relate(e, to)
		return nil
	}
	old := w.tables[0].target(e)
	if old == to {
		return nil
	}
	var used uint64
	for r := range w.Resources(core.Wrap(privilege.Token{}, to)) {
		used |= 1 << w.resourceOf(r.Raw(privilege.Token{})).bit
	}
	if used == ^uint64(0) {
		return errOwnLimit
	}
	if !old.IsZero() {
		w.unrelate(e, 0)
	}
	w.tables[0].relate(e, to)
	w.owned.Add(to, e)
	w.resourceOf(e).bit = uint8(bits.TrailingZeros64(^used))
	return nil
}

func (w *World) unrelate(e ecs.Entity, table uint16) {
	if table != 0 {
		w.tables[table].remove(e)
		return
	}
	for _, r := range w.releasers {
		r.Release(privilege.Token{}, core.Wrap(privilege.Token{}, e))
	}
	w.owned.Remove(w.tables[0].target(e), e)
	w.tables[0].remove(e)
}

func (w *World) resourceOf(e ecs.Entity) *ResourceOf {
	return w.ownership.m.GetUnchecked(e)
}

// Resources iterates an entity's own resources: the entities related to it with resource_of, oldest first.
func (w *World) Resources(owner core.Entity) iter.Seq[core.Entity] {
	return func(yield func(core.Entity) bool) { w.resources(owner, yield) }
}

func (w *World) resources(owner core.Entity, yield func(core.Entity) bool) {
	if !w.Alive(owner) {
		return
	}
	for _, r := range w.owned.Of(owner.Raw(privilege.Token{})) {
		if !yield(core.Wrap(privilege.Token{}, r)) {
			return
		}
	}
}

// OwnerOf returns the entity a resource belongs to, or the zero entity.
func (w *World) OwnerOf(resource core.Entity) core.Entity {
	return core.Wrap(privilege.Token{}, w.ownership.target(resource.Raw(privilege.Token{})))
}

// resourceOwner returns the owner of a live resource and the bit that marks it among its owner's resources, and whether it is one.
func (w *World) resourceOwner(resource core.Entity) (owner core.Entity, bit uint8, ok bool) {
	e := resource.Raw(privilege.Token{})
	ro := w.ownership.m.GetUnchecked(e)
	if ro == nil {
		return core.Entity{}, 0, false
	}
	return core.Wrap(privilege.Token{}, w.ownership.m.GetRelationUnchecked(e)), ro.bit, true
}

// ownedBy returns an owner's resources in order, valid until the next change.
func (w *World) ownedBy(owner core.Entity) []ecs.Entity {
	return w.owned.Of(owner.Raw(privilege.Token{}))
}

// destroy removes e and, through resource_of, every entity it owns directly or down a chain at once: each owner's resources go first, oldest first, then the owner. Game code queues Despawn instead.
func (w *World) destroy(e core.Entity) {
	if !w.Alive(e) {
		return
	}
	order, stack := w.cascade[:0], append(w.cascadeStack[:0], e)
	for len(stack) > 0 {
		x := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		order = append(order, x)
		n := len(stack)
		for r := range w.Resources(x) {
			if r != e { // a resource_of cycle leads back only to e, since every other entity has one owner
				stack = append(stack, r)
			}
		}
		slices.SortFunc(stack[n:], func(a, b core.Entity) int { return cmp.Compare(w.createdAt(a), w.createdAt(b)) })
	}
	for i := len(order) - 1; i >= 0; i-- {
		w.destroyOne(order[i])
	}
	w.cascade, w.cascadeStack = order[:0], stack[:0]
}

func (w *World) destroyOne(e core.Entity) {
	if !w.Alive(e) {
		return
	}
	for _, d := range w.despawners {
		d.Despawn(privilege.Token{}, e)
	}
	w.owned.Remove(w.tables[0].target(e.Raw(privilege.Token{})), e.Raw(privilege.Token{}))
	w.owned.Clear(e.Raw(privilege.Token{}))
	w.ecs.RemoveEntity(e.Raw(privilege.Token{}))
}

func (w *World) applyDespawn(c Command) error { w.destroy(c.Entity); return nil }

func (w *World) applyAdd(c Command) error {
	if w.Alive(c.Entity) {
		w.tables[c.Table].applyAdd(c.Entity.Raw(privilege.Token{}), c.Index)
	}
	return nil
}

func (w *World) applyRemove(c Command) error {
	if w.Alive(c.Entity) {
		w.tables[c.Table].remove(c.Entity.Raw(privilege.Token{}))
	}
	return nil
}

func (w *World) applyRelate(c Command) error {
	if w.Alive(c.Entity) && w.Alive(c.Other) {
		return w.relate(c.Entity.Raw(privilege.Token{}), c.Other.Raw(privilege.Token{}), c.Table)
	}
	return nil
}

func (w *World) applyUnrelate(c Command) error {
	if w.Alive(c.Entity) {
		w.unrelate(c.Entity.Raw(privilege.Token{}), c.Table)
	}
	return nil
}

func (w *World) saveCommand(c Command) (SavedCommand, error) {
	sc := SavedCommand{Name: w.schema.tables[c.Table].name}
	if c.Kind == CommandAdd {
		st := w.tables[c.Table]
		v, err := w.codec.Encode(reflect.NewAt(st.typ(), st.addValue(c.Index)).Elem())
		if err != nil {
			return sc, err
		}
		sc.Value = v
	}
	return sc, nil
}

func (w *World) restoreCommand(sc SavedCommand) (Command, error) {
	ti, ok := w.schema.byName[sc.Name]
	if !ok {
		return Command{}, fmt.Errorf("engine: component %q in the save is no longer registered", sc.Name)
	}
	info := w.schema.Info(int(ti))
	switch sc.Kind {
	case CommandAdd, CommandRemove:
		if info.Relation || info.Core {
			return Command{}, fmt.Errorf("engine: component %q in the save cannot be added or removed", sc.Name)
		}
	case CommandRelate, CommandUnrelate:
		if !info.Relation {
			return Command{}, fmt.Errorf("engine: %q in the save is not a relation", sc.Name)
		}
	}
	c := Command{Table: ti}
	if sc.Kind != CommandAdd {
		return c, nil
	}
	st := w.tables[ti]
	c.Index = st.pushAdd()
	if c.Index == 0 {
		w.dirty = append(w.dirty, ti)
	}
	return c, w.codec.Decode(reflect.NewAt(st.typ(), st.addValue(c.Index)).Elem(), sc.Value)
}

// Entry is one component or relation on an entity, for debug tools such as an entity inspector.
type Entry struct {
	Name   string      // the registered component or relation name
	Target core.Entity // the relation's target; zero for a component
	Value  any         // a copy of the value, so tools can format it without knowing its type
}

// Inspect appends e's components and relations, in registration order, to buf; it is for debug tools, never a tick.
func Inspect(w *World, e core.Entity, buf []Entry) []Entry {
	if !w.Alive(e) {
		return buf
	}
	ids := w.ecs.Unsafe().IDs(e.Raw(privilege.Token{}))
	start := len(buf)
	for i := range ids.Len() {
		ti := w.arkTable[ids.Get(i).Index()]
		if ti < 0 {
			continue
		}
		st := w.tables[ti]
		en := Entry{Name: w.schema.tables[ti].name, Value: reflect.NewAt(st.typ(), st.ptr(e.Raw(privilege.Token{}))).Elem().Interface()}
		if w.schema.tables[ti].rel {
			en.Target = core.Wrap(privilege.Token{}, st.target(e.Raw(privilege.Token{})))
		}
		buf = append(buf, en)
	}
	slices.SortFunc(buf[start:], func(a, b Entry) int {
		return int(w.schema.byName[a.Name]) - int(w.schema.byName[b.Name])
	})
	return buf
}

// target returns what e links to through the relation at table index i, or the zero entity.
func (w *World) target(table uint16, e core.Entity) core.Entity {
	return core.Wrap(privilege.Token{}, w.tables[table].target(e.Raw(privilege.Token{})))
}
