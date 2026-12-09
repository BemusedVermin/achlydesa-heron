package world

import (
	"fmt"
	"reflect"
	"slices"

	"github.com/mlange-42/ark/ecs"

	"github.com/BemusedVermin/achlydesa-heron/engine/internal/determinism"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/snapshot"
)

// Pool is the world's share of a save and hash that holds which entities exist: the entity pool, the spawn reserve and the creation order.
type Pool struct{ w *World }

// Save puts the entity pool, the spawn reserve and the creation order in a save.
func (p *Pool) Save(out *snapshot.Writer) error {
	w := p.w
	for _, f := range []struct {
		name string
		v    any
	}{
		{"Pool", w.ecs.Unsafe().DumpEntities()}, {"Reserve", w.reserve}, {"ReserveTarget", w.reserveTarget},
		{"Born", w.born}, {"NextBorn", w.nextBorn},
	} {
		if err := out.Put(f.name, f.v); err != nil {
			return err
		}
	}
	return nil
}

// Restore loads what Save put.
func (p *Pool) Restore(in *snapshot.Reader) error {
	w := p.w
	var pool ecs.EntityDump
	if err := in.Get("Pool", &pool); err != nil {
		return err
	}
	w.ecs.Unsafe().LoadEntities(&pool)
	w.limit = uint32(len(pool.Entities))
	w.reserve, w.born = nil, nil
	for name, dst := range map[string]any{"Reserve": &w.reserve, "ReserveTarget": &w.reserveTarget, "Born": &w.born, "NextBorn": &w.nextBorn} {
		if err := in.Get(name, dst); err != nil {
			return err
		}
	}
	return nil
}

// Hash adds the creation counter to the state hash.
func (p *Pool) Hash(h *determinism.Hasher) { h.Uint64(p.w.nextBorn) }

// Tables is the world's share of a save and hash that holds every component and relation value.
type Tables struct{ w *World }

type savedEntity struct {
	E ecs.Entity
	C []savedComponent
}

type savedComponent struct {
	T  string
	To *ecs.Entity `json:",omitempty"`
	V  any
}

// Save puts every table's shape, every entity's components and every owner's resources in a save.
func (t *Tables) Save(out *snapshot.Writer) error {
	w := t.w
	shapes := map[string]string{}
	for i, tt := range w.schema.tables {
		shapes[tt.name] = snapshot.Shape(w.tables[i].typ())
	}
	pool := w.ecs.Unsafe().DumpEntities()
	u := w.ecs.Unsafe()
	var entities []savedEntity
	var owned [][]ecs.Entity
	var tables []int
	for _, idx := range pool.Alive {
		e := pool.Entities[idx]
		ids := u.IDs(e)
		tables = tables[:0]
		for i := range ids.Len() {
			tables = append(tables, int(w.arkTable[ids.Get(i).Index()]))
		}
		slices.Sort(tables)
		se := savedEntity{E: e}
		for _, ti := range tables {
			st := w.tables[ti]
			c := savedComponent{T: w.schema.tables[ti].name}
			if w.schema.tables[ti].rel {
				to := st.target(e)
				c.To = &to
			}
			v, err := w.codec.Encode(reflect.NewAt(st.typ(), st.ptr(e)).Elem())
			if err != nil {
				return fmt.Errorf("engine: saving %s: %w", c.T, err)
			}
			c.V = v
			se.C = append(se.C, c)
		}
		entities = append(entities, se)
		if list := w.owned.Of(e); len(list) > 0 {
			owned = append(owned, append([]ecs.Entity{e}, list...))
		}
	}
	for _, f := range []struct {
		name string
		v    any
	}{{"Shapes", shapes}, {"Entities", entities}, {"Owned", owned}} {
		if err := out.Put(f.name, f.v); err != nil {
			return err
		}
	}
	return nil
}

// Restore loads what Save put, after the entity pool is loaded.
func (t *Tables) Restore(in *snapshot.Reader) error {
	w := t.w
	var shapes map[string]string
	var entities []savedEntity
	var owned [][]ecs.Entity
	for name, dst := range map[string]any{"Shapes": &shapes, "Entities": &entities, "Owned": &owned} {
		if err := in.Get(name, dst); err != nil {
			return err
		}
	}
	for name, shape := range shapes {
		ti, ok := w.schema.byName[name]
		if !ok {
			return fmt.Errorf("engine: component %q in the save is no longer registered", name)
		}
		if snapshot.Shape(w.tables[ti].typ()) != shape {
			return fmt.Errorf("engine: component %q changed shape since the save was made and needs a migration", name)
		}
	}
	u := w.ecs.Unsafe()
	var ids []ecs.ID
	var rels []ecs.Relation
	for _, se := range entities {
		ids, rels = ids[:0], rels[:0]
		for _, c := range se.C {
			id := w.tables[w.schema.byName[c.T]].arkID()
			ids = append(ids, id)
			if c.To != nil {
				rels = append(rels, ecs.RelID(id, *c.To))
			}
		}
		if len(ids) == 0 {
			continue
		}
		u.AddRel(se.E, ids, rels...)
		for _, c := range se.C {
			st := w.tables[w.schema.byName[c.T]]
			if err := w.codec.Decode(reflect.NewAt(st.typ(), st.ptr(se.E)).Elem(), c.V); err != nil {
				return fmt.Errorf("engine: restoring %s: %w", c.T, err)
			}
		}
	}
	if owned == nil { // a save from before the order was stored: rebuild it in relation-table order
		q := ecs.NewFilter1[ResourceOf](w.ecs).Query()
		for q.Next() {
			if owner := q.GetRelation(0); w.ecs.Alive(owner) {
				w.owned.Add(owner, q.Entity())
			}
		}
	}
	for _, list := range owned {
		if len(list) == 0 {
			continue
		}
		for _, r := range list[1:] {
			if w.ecs.Alive(r) && w.tables[0].target(r) == list[0] {
				w.owned.Add(list[0], r)
			}
		}
	}
	return nil
}

// Hash adds every table's entities and values to the state hash, tables in registration order.
func (t *Tables) Hash(h *determinism.Hasher) {
	w := t.w
	for ti, st := range w.tables {
		h.Uint64(uint64(ti))
		q := ecs.NewUnsafeFilter(w.ecs, st.arkID()).Query()
		for q.Next() {
			e := q.Entity()
			h.Uint64(uint64(e.ID())<<32 | uint64(e.Gen()))
			if w.schema.tables[ti].rel {
				to := q.GetRelation(st.arkID())
				h.Uint64(uint64(to.ID())<<32 | uint64(to.Gen()))
			}
			h.Value(reflect.NewAt(st.typ(), q.Get(st.arkID())).Elem())
		}
	}
}
