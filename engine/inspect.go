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

// ActionState is one running action as game code and tools read it.
type ActionState struct {
	Action    Ref[ActionDef]
	Phase     uint8  // index of the current phase
	PhaseName string // the phase's name in data, or ""
	Elapsed   uint64 // ticks since the phase started
	Remaining uint64 // ticks until the phase ends
	Intent    Intent // the intent that started the action, with its target and aim
}

// State returns the i-th of the agent's running actions, in the order Actions lists them, and appends the entities it holds to held.
func (r *Running) State(s *Engine, i int, held []Entity) (ActionState, []Entity) {
	if i < 0 || i >= int(r.count) {
		return ActionState{}, held
	}
	a := &s.acts[r.actions[i]]
	st := ActionState{Action: a.ref, Phase: a.phase, PhaseName: a.def.Phases[a.phase].Name, Intent: a.intent}
	if s.tick > a.start {
		st.Elapsed = s.tick - a.start
	}
	if a.end > s.tick {
		st.Remaining = a.end - s.tick
	}
	for _, e := range s.owned.Of(a.agent.id) {
		if ro := s.resourceOf(e); ro != nil && a.own&(1<<ro.bit) != 0 {
			held = append(held, Entity{e})
		}
	}
	return st, append(held, a.world[:a.nworld]...)
}

// HolderOf returns the agent whose running action holds a resource, own or world, and that action's index in its Running list.
func HolderOf(s *Engine, resource Entity) (agent Entity, action int, ok bool) {
	if !s.alive(resource) {
		return Entity{}, 0, false
	}
	id, ok := s.holder(resource)
	if !ok {
		return Entity{}, 0, false
	}
	a := &s.acts[id]
	r := Core.Running.Get(s, a.agent)
	if r == nil {
		return Entity{}, 0, false
	}
	return a.agent, slices.Index(r.actions[:r.count], id), true
}

// EffectWhen says which of a phase's effect lists an effect is in.
type EffectWhen string

// The effect lists of a phase.
const (
	WhenStart EffectWhen = "start"
	WhenEvery EffectWhen = "every"
	WhenEnd   EffectWhen = "end"
)

// EffectParams is one effect of an action's phase with the parameters data gave it, for tools such as a telegraph.
type EffectParams struct {
	Name   string // the effect's registered name
	When   EffectWhen
	Params any // a copy of the decoded parameters
}

// Effects appends the effects of an action's phase, start then every then end, to buf; it is for tools, never a tick.
func Effects(s *Engine, action Ref[ActionDef], phase int, buf []EffectParams) []EffectParams {
	d := Def(s, action)
	if d == nil || phase < 0 || phase >= len(d.Phases) {
		return buf
	}
	ph := &d.Phases[phase]
	for _, l := range [...]struct {
		when EffectWhen
		list []EffectRef
	}{{WhenStart, ph.Start}, {WhenEvery, ph.Every}, {WhenEnd, ph.End}} {
		for _, ef := range l.list {
			if ef.fn != 0 {
				f := &s.reg.fns[ef.fn]
				buf = append(buf, EffectParams{Name: f.name, When: l.when, Params: f.param(s, ef.params)})
			}
		}
	}
	return buf
}
