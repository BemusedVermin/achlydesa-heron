package engine

import (
	"reflect"
	"slices"
	"strconv"
)

// Entry is one component or relation on an entity, for debug tools such as an entity inspector.
type Entry struct {
	Name   string // the registered component or relation name
	Target Entity // the relation's target; zero for a component
	Value  any    // a copy of the value, so tools can format it without knowing its type
}

// String formats the entity as its ID and generation, such as 12.3, or none for the zero Entity.
func (e Entity) String() string {
	if e.IsZero() {
		return "none"
	}
	return strconv.FormatUint(uint64(e.id.ID()), 10) + "." + strconv.FormatUint(uint64(e.id.Gen()), 10)
}

// Alive reports whether e is an entity that exists now.
func Alive(s *Engine, e Entity) bool { return s.alive(e) }

// Inspect appends e's components and relations, in registration order, to buf; it is for debug tools, never a tick.
func Inspect(s *Engine, e Entity, buf []Entry) []Entry {
	if !s.alive(e) {
		return buf
	}
	ids := s.world.Unsafe().IDs(e.id)
	start := len(buf)
	for i := range ids.Len() {
		ti := s.arkTable[ids.Get(i).Index()]
		if ti < 0 {
			continue
		}
		st := s.tables[ti]
		en := Entry{Name: s.reg.tables[ti].name, Value: reflect.NewAt(st.typ(), st.ptr(e.id)).Elem().Interface()}
		if s.reg.tables[ti].rel {
			en.Target = Entity{st.target(e.id)}
		}
		buf = append(buf, en)
	}
	slices.SortFunc(buf[start:], func(a, b Entry) int {
		return int(s.reg.tableByName[a.Name]) - int(s.reg.tableByName[b.Name])
	})
	return buf
}

// DefName returns the name in data of the definition a reference points to, or "" for none.
func DefName[D any](s *Engine, ref Ref[D]) string {
	if int(ref.kind) >= len(s.defs) {
		return ""
	}
	return s.defs[ref.kind].name(ref.id)
}

// ModeName returns a registered mode's name, or "" if there is no such mode.
func ModeName(s *Engine, m ModeID) string { return s.modeName(m) }
