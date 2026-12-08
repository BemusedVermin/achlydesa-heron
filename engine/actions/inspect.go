package actions

import (
	"slices"

	"github.com/BemusedVermin/achlydesa-heron/engine/core"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/privilege"
)

// State is one running action as game code and tools read it.
type State struct {
	Action    core.Reference[ActionDefinition]
	Phase     uint8  // index of the current phase
	PhaseName string // the phase's name in data, or ""
	Elapsed   uint64 // ticks since the phase started
	Remaining uint64 // ticks until the phase ends
	Intent    Intent // the intent that started the action, with its target and aim
}

// State returns the i-th of the agent's running actions, in the order Actions lists them, and appends the entities it holds to held.
func (r *Running) State(a *Actions, i int, held []core.Entity) (State, []core.Entity) {
	if i < 0 || i >= int(r.count) {
		return State{}, held
	}
	tick := a.dependencies.Clock.Ticks
	in := &a.instances[r.actions[i]]
	st := State{Action: in.ref, Phase: in.phase, PhaseName: in.def.Phases[in.phase].Name, Intent: in.intent}
	if tick > in.start {
		st.Elapsed = tick - in.start
	}
	if in.end > tick {
		st.Remaining = in.end - tick
	}
	for _, e := range a.dependencies.WorldController.OwnedBy(in.agent) {
		if _, bit, ok := a.dependencies.WorldController.ResourceOwner(core.Wrap(privilege.Token{}, e)); ok && in.own&(1<<bit) != 0 {
			held = append(held, core.Wrap(privilege.Token{}, e))
		}
	}
	return st, append(held, in.world[:in.nworld]...)
}

// HolderOf returns the agent whose running action holds a resource, own or world, and that action's index in its Running list.
func (a *Actions) HolderOf(resource core.Entity) (agent core.Entity, action int, ok bool) {
	if !a.dependencies.World.Alive(resource) {
		return core.Entity{}, 0, false
	}
	id, ok := a.holder(resource)
	if !ok {
		return core.Entity{}, 0, false
	}
	in := &a.instances[id]
	r := a.Running.Get(a.dependencies.World, in.agent)
	if r == nil {
		return core.Entity{}, 0, false
	}
	return in.agent, slices.Index(r.actions[:r.count], id), true
}

// Phases returns the phases of an action definition, for tools.
func (a *Actions) Phases(action core.Reference[ActionDefinition]) []PhaseDefinition {
	if d := a.definition(action); d != nil {
		return d.Phases
	}
	return nil
}
