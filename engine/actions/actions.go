package actions

import (
	"fmt"
	"slices"

	"github.com/BurntSushi/toml"

	"github.com/BemusedVermin/achlydesa-heron/engine/content"
	"github.com/BemusedVermin/achlydesa-heron/engine/core"
	"github.com/BemusedVermin/achlydesa-heron/engine/events"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/lookup"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/privilege"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/probe"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/scheduling"
	"github.com/BemusedVermin/achlydesa-heron/engine/world"
)

// Dependencies are what the actions subsystem is built on.
type Dependencies struct {
	World            *world.World
	WorldController  *world.Controller
	Content          *content.Definitions
	Events           *events.Bus
	EventsController *events.Controller
	Log              *world.Log
	Probe            *probe.Probe
	Clock            *core.Clock
	Limits           Limits
	Fail             func(error) // records an error met during the tick
}

// Actions is one engine's agents and running actions.
type Actions struct {
	Handles

	dependencies Dependencies
	host         Host

	instances []instance
	free      []uint32
	wheel     scheduling.Wheel
	every     scheduling.EveryList // actions in a phase with every effects, in entry order
	targeting lookup.ByTarget      // live actions whose intent has an object, by that entity's ID
	targetBuf []uint32
	intents   []Intent
	applying  Intent // the intent a commit starts, so tryStart can take its address without it escaping
	decided   []core.Entity
	claims    Claims
	spare     [][]uint32 // the running lists of despawned agents, for the next Enroll
}

// New returns the actions of a world; the host runs game functions and must be set with SetHost before the first tick.
func New(h Handles, dependencies Dependencies) (*Actions, error) {
	a := &Actions{Handles: h, dependencies: dependencies}
	handlers := []struct {
		kind  world.CommandKind
		apply func(world.Command) error
	}{{world.CommandInterrupt, a.applyInterrupt}, {world.CommandStart, a.applyStart}}
	for _, hd := range handlers {
		err := dependencies.Log.Handle(hd.kind, world.CommandHandler{Apply: hd.apply, Save: a.saveCommand, Restore: a.restoreCommand})
		if err != nil {
			return nil, err
		}
	}
	err := dependencies.Content.Hook("action", content.Hooks{Check: func(f *content.File, k toml.Key, def any) error {
		if len(def.(*ActionDefinition).Phases) == 0 {
			return f.ErrorAt(k, "action %q has no phases", k[1])
		}
		return nil
	}})
	if err != nil {
		return nil, err
	}
	return a, nil
}

// SetHost sets what runs the functions game code registered.
func (a *Actions) SetHost(_ privilege.Token, h Host) { a.host = h }

// WheelSize returns the timing-wheel entries, including stale ones of interrupted actions.
func (a *Actions) WheelSize() int { return a.wheel.Len() }

// Start queues starting an intent's action at the next commit, in log order, exactly as for a policy's intent; nothing happens if the agent or the intent's object is gone.
func (a *Actions) Start(in Intent) {
	a.dependencies.Log.Queue(world.Command{Kind: world.CommandStart, Table: in.Action.Kind(), Index: in.Action.ID(), Entity: in.Agent, Other: in.Object})
}

// Interrupt queues ending an agent's running instances of an action and releasing their claims.
func (a *Actions) Interrupt(agent core.Entity, action core.Reference[ActionDefinition]) {
	a.dependencies.Log.Queue(world.Command{Kind: world.CommandInterrupt, Table: action.Kind(), Index: action.ID(), Entity: agent})
}

func (a *Actions) applyStart(c world.Command) error {
	w := a.dependencies.World
	if !w.Alive(c.Entity) || !c.Other.IsZero() && !w.Alive(c.Other) {
		return nil
	}
	a.applying = Intent{Agent: c.Entity, Action: core.MakeReference[ActionDefinition](privilege.Token{}, c.Table, c.Index), Object: c.Other}
	return a.tryStart(&a.applying)
}

func (a *Actions) applyInterrupt(c world.Command) error {
	if a.dependencies.World.Alive(c.Entity) {
		a.interruptAll(c.Entity, core.MakeReference[ActionDefinition](privilege.Token{}, c.Table, c.Index))
	}
	return nil
}

func (a *Actions) saveCommand(c world.Command) (world.SavedCommand, error) {
	return world.SavedCommand{Name: a.dependencies.Content.NameOf(a.ActionKind, c.Index)}, nil
}

func (a *Actions) restoreCommand(s world.SavedCommand) (world.Command, error) {
	id, ok := a.dependencies.Content.ID(a.ActionKind, s.Name)
	if !ok {
		return world.Command{}, fmt.Errorf("engine: %s %q in the save is no longer defined", a.dependencies.Content.KindName(a.ActionKind), s.Name)
	}
	return world.Command{Table: a.ActionKind, Index: id}, nil
}

// Enroll makes an entity an agent with a policy at once, for a commit that builds an entity from a template.
func (a *Actions) Enroll(_ privilege.Token, e core.Entity, policy uint16, everyTick bool) {
	world.Put(a.dependencies.WorldController, a.Agents, e, Agent{policy: policy, everyTick: everyTick, due: true})
	var list []uint32
	if n := len(a.spare); n > 0 {
		list, a.spare = a.spare[n-1], a.spare[:n-1]
		clear(list)
	} else {
		list = make([]uint32, a.dependencies.Limits.RunningActions)
	}
	world.Put(a.dependencies.WorldController, a.Running, e, Running{actions: list})
}

// Mark reports whether this is the first time e is marked during the running action, whose number is action plus one.
func (a *Actions) Mark(_ privilege.Token, action uint32, e core.Entity) bool {
	marks := &a.instances[action-1].marks
	if slices.Contains(*marks, e) {
		return false
	}
	*marks = append(*marks, e)
	return true
}

// Free reports whether a resource, own or world, is held by no action.
func (a *Actions) Free(resource core.Entity) bool {
	w := a.dependencies.World
	if !w.Alive(resource) || a.Held.Has(w, resource) {
		return false
	}
	if owner, bit, ok := a.dependencies.WorldController.ResourceOwner(resource); ok {
		if r := a.Running.Get(w, owner); r != nil && r.held&(1<<bit) != 0 {
			return false
		}
	}
	return true
}

// Progress returns how far through its current phase an agent's action is, from 0 to 1.
func (a *Actions) Progress(agent core.Entity, action core.Reference[ActionDefinition]) float32 {
	r := a.Running.Get(a.dependencies.World, agent)
	if r == nil {
		return 0
	}
	for _, id := range r.actions[:r.count] {
		in := &a.instances[id]
		if in.ref != action {
			continue
		}
		if in.end <= in.start {
			return 1
		}
		return min(1, float32(a.dependencies.Clock.Ticks-in.start)/float32(in.end-in.start))
	}
	return 0
}

// Actions appends the definitions of the agent's running actions to buf and returns it.
func (r *Running) Actions(a *Actions, buf []core.Reference[ActionDefinition]) []core.Reference[ActionDefinition] {
	for _, id := range r.actions[:r.count] {
		buf = append(buf, a.instances[id].ref)
	}
	return buf
}

// Release ends whichever actions hold a resource about to stop belonging to its owner (world.Releaser).
func (a *Actions) Release(_ privilege.Token, e core.Entity) { a.interruptHolders(e) }

// Despawn ends every action that holds, runs on or has as its object an entity about to be removed (world.Despawner).
func (a *Actions) Despawn(_ privilege.Token, e core.Entity) {
	w := a.dependencies.World
	a.interruptHolders(e)
	for r := a.Running.Get(w, e); r != nil && r.count > 0; r = a.Running.Get(w, e) {
		a.endAction(r.actions[r.count-1], true)
	}
	if l := a.targeting.Of(e.Raw(privilege.Token{}).ID()); len(l) > 0 {
		ids := append(a.targetBuf[:0], l...)
		slices.Sort(ids) // slot order, as the interrupts always came
		for _, id := range ids {
			if in := &a.instances[id]; in.live && in.intent.Object == e {
				a.endAction(id, true)
			}
		}
		a.targetBuf = ids[:0]
	}
	if r := a.Running.Get(w, e); r != nil && len(r.actions) == a.dependencies.Limits.RunningActions {
		a.spare = append(a.spare, r.actions)
		r.actions = nil
	}
}

func (a *Actions) allocate() uint32 {
	if n := len(a.free); n > 0 {
		id := a.free[n-1]
		a.free = a.free[:n-1]
		return id
	}
	a.instances = append(a.instances, instance{world: make([]core.Entity, a.dependencies.Limits.WorldClaims)})
	return uint32(len(a.instances) - 1)
}

// DefaultSchedule appends the agents due under the default rule (spawned, an action ended, every_tick, or idle), for a custom schedule to call or wrap.
func DefaultSchedule(a *Actions, buf []core.Entity) []core.Entity {
	for e, ag := range world.Query1(a.dependencies.World, a.Agents) {
		if ag.everyTick || ag.due {
			buf = append(buf, e)
		}
	}
	return buf
}

// Decide is the built-in system that asks every due agent's policy for intents.
func (a *Actions) Decide(_ privilege.Token) {
	w := a.dependencies.World
	due := a.host.Schedule(a.decided[:0])
	if a.host.Halted() {
		return
	}
	active := due[:0]
	for _, e := range due {
		ag := a.Agents.Get(w, e)
		if ag == nil {
			continue
		}
		if !a.host.PolicyActive(ag.policy) {
			continue // inactive in this mode: it stays due and its running actions go on
		}
		active = append(active, e)
	}
	a.decided = active
	for _, e := range active {
		ag := a.Agents.Get(w, e)
		ag.due = false
		n := len(a.intents)
		a.intents = a.host.RunPolicy(e, ag.policy, a.intents)
		if a.host.Halted() {
			return
		}
		for i := n; i < len(a.intents); i++ {
			if a.intents[i].Agent.IsZero() {
				a.intents[i].Agent = e
			}
		}
	}
}

// Begin is the built-in system that starts the intents the policies gave.
func (a *Actions) Begin(_ privilege.Token) {
	w := a.dependencies.World
	for i := range a.intents {
		a.dependencies.Fail(a.tryStart(&a.intents[i]))
		if a.host.Halted() {
			return
		}
	}
	a.intents = a.intents[:0]
	for _, e := range a.decided {
		ag, r := a.Agents.Get(w, e), a.Running.Get(w, e)
		if ag != nil && r != nil && r.count == 0 {
			ag.due = true
		}
	}
	a.decided = a.decided[:0]
}

// tryStart starts the intent's action if it is legal; an error means the claim itself is invalid.
func (a *Actions) tryStart(in *Intent) error {
	w := a.dependencies.World
	agent := in.Agent
	run := a.Running.Get(w, agent)
	def := content.Get(a.dependencies.Content, in.Action)
	if run == nil || int(run.count) >= len(run.actions) || def == nil {
		return nil
	}
	if def.Check.Function != 0 && !a.host.RunCheck(agent, in, def.Check) {
		return nil
	}
	cl := &a.claims
	cl.Own, cl.World = cl.Own[:0], cl.World[:0]
	if def.Claim.Function != 0 {
		a.host.RunClaim(agent, in, def.Claim, cl)
	}
	if a.host.Halted() {
		return nil
	}
	if len(cl.World) > a.dependencies.Limits.WorldClaims {
		return fmt.Errorf("engine: action %q: an action holds at most %d world resources", a.actionName(in), a.dependencies.Limits.WorldClaims)
	}

	var own uint64
	for _, r := range cl.Own {
		if !w.Alive(r) {
			return nil // a required part that is missing (the zero Entity) or gone
		}
		owner, bit, _ := a.dependencies.WorldController.ResourceOwner(r)
		if owner != agent {
			return fmt.Errorf("engine: action %q: a claim's Own list holds an entity that is not the agent's resource", a.actionName(in))
		}
		if a.Held.Has(w, r) {
			return nil
		}
		own |= 1 << bit
	}
	if own&run.held != 0 {
		return nil
	}
	for i, r := range cl.World {
		if !w.Alive(r) || r == agent || a.Held.Has(w, r) || slices.Contains(cl.World[:i], r) {
			return nil
		}
		if w.OwnerOf(r) == agent {
			return fmt.Errorf("engine: action %q: a claim's World list holds one of the agent's own resources", a.actionName(in))
		}
	}

	for _, r := range cl.World {
		a.interruptHolders(r)
	}
	id := a.allocate()
	inst := &a.instances[id]
	*inst = instance{
		live: true, gen: inst.gen, agent: agent, ref: in.Action, def: def, intent: *in,
		own: own, nworld: uint8(len(cl.World)), marks: inst.marks[:0], world: inst.world,
	}
	copy(inst.world, cl.World)
	a.addTargeting(id)
	run = a.Running.Get(w, agent)
	run.held |= own
	run.actions[run.count] = id
	run.count++
	for _, r := range cl.World {
		world.Put(a.dependencies.WorldController, a.Held, r, HeldBy{agent: agent, action: id})
	}
	a.dependencies.Probe.Counting(privilege.Token{}).ActionsStarted++
	a.enterPhase(id)
	a.schedule(id)
	return nil
}

func (a *Actions) actionName(in *Intent) string {
	return a.dependencies.Content.NameOf(a.ActionKind, in.Action.ID())
}

// enterPhase starts the action's current phase and reports whether it lasts 0 ticks.
func (a *Actions) enterPhase(id uint32) bool {
	in := &a.instances[id]
	ph := &in.def.Phases[in.phase]
	in.start, in.end = a.dependencies.Clock.Ticks, a.dependencies.Clock.Ticks+uint64(ph.Ticks)
	a.host.RunEffects(ph.Start, in.agent, &in.intent, in.phase, id+1)
	return ph.Ticks == 0
}

func (a *Actions) schedule(id uint32) {
	in := &a.instances[id]
	a.wheel.Add(in.end, scheduling.Entry{ID: id, Gen: in.gen})
	if ph := &in.def.Phases[in.phase]; ph.Ticks > 0 && len(ph.Every) > 0 {
		in.inEvery = true
		in.everyIdx = a.every.Add(id)
	}
}

// Advance is the built-in system that ends the phases due this tick and runs every effects.
func (a *Actions) Advance(_ privilege.Token) {
	tick := a.dependencies.Clock.Ticks
	due := a.wheel.Take(tick)
	for _, we := range due {
		in := &a.instances[we.ID]
		if !in.live || in.gen != we.Gen {
			continue
		}
		if in.end != tick {
			a.wheel.Add(tick, we)
			continue
		}
		a.finishPhase(we.ID)
		if a.host.Halted() {
			return
		}
	}
	a.wheel.Done(due)
	for i, id := range a.every.Compact() {
		in := &a.instances[id]
		in.everyIdx = uint32(i)
		a.host.RunEffects(in.def.Phases[in.phase].Every, in.agent, &in.intent, in.phase, id+1)
		if a.host.Halted() {
			return
		}
	}
}

func (a *Actions) finishPhase(id uint32) {
	for {
		in := &a.instances[id]
		a.host.RunEffects(in.def.Phases[in.phase].End, in.agent, &in.intent, in.phase, id+1)
		if a.host.Halted() {
			return
		}
		a.leaveEvery(id)
		if int(in.phase)+1 >= len(in.def.Phases) {
			a.endAction(id, false)
			return
		}
		in.phase++
		if !a.enterPhase(id) || a.host.Halted() {
			a.schedule(id)
			return
		}
	}
}

func (a *Actions) leaveEvery(id uint32) {
	if in := &a.instances[id]; in.inEvery {
		in.inEvery = false
		a.every.Remove(in.everyIdx)
	}
}

// addTargeting indexes a started action under its intent's object, so despawn finds it without scanning every slot.
func (a *Actions) addTargeting(id uint32) {
	in := &a.instances[id]
	if in.intent.Object.IsZero() {
		return
	}
	in.targetIdx = a.targeting.Add(in.intent.Object.Raw(privilege.Token{}).ID(), id)
}

func (a *Actions) removeTargeting(id uint32) {
	in := &a.instances[id]
	if in.intent.Object.IsZero() {
		return
	}
	a.instances[a.targeting.Remove(in.intent.Object.Raw(privilege.Token{}).ID(), in.targetIdx)].targetIdx = in.targetIdx
}

func (a *Actions) endAction(id uint32, interrupted bool) {
	w := a.dependencies.World
	in := &a.instances[id]
	agent, ref := in.agent, in.ref
	a.dependencies.Probe.Counting(privilege.Token{}).ActionsEnded++
	a.leaveEvery(id)
	a.removeTargeting(id)
	if r := a.Running.Get(w, agent); r != nil {
		r.held &^= in.own
		if i := slices.Index(r.actions[:r.count], id); i >= 0 {
			copy(r.actions[i:], r.actions[i+1:r.count])
			r.count--
		}
	}
	if ag := a.Agents.Get(w, agent); ag != nil {
		ag.due = true
	}
	in.live = false
	in.gen++
	a.free = append(a.free, id)
	for _, r := range in.world[:in.nworld] {
		if h := a.Held.Get(w, r); h != nil && h.action == id && h.agent == agent {
			world.Delete(a.dependencies.WorldController, a.Held, r)
		}
	}
	if interrupted {
		a.Interrupted.Emit(a.dependencies.Events, Interrupted{Agent: agent, Action: ref})
	}
}

func (a *Actions) interruptAll(agent core.Entity, ref core.Reference[ActionDefinition]) {
	for {
		r := a.Running.Get(a.dependencies.World, agent)
		if r == nil {
			return
		}
		i := slices.IndexFunc(r.actions[:r.count], func(id uint32) bool { return a.instances[id].ref == ref })
		if i < 0 {
			return
		}
		a.endAction(r.actions[i], true)
	}
}

// interruptHolders ends whichever actions hold e, as a world resource or as its owner's own resource.
func (a *Actions) interruptHolders(e core.Entity) {
	w := a.dependencies.World
	if !w.Alive(e) {
		return
	}
	if h := a.Held.Get(w, e); h != nil {
		a.endAction(h.action, true)
	}
	if id, ok := a.ownHolder(e); ok {
		a.endAction(id, true)
	}
}

// holder returns the running action holding a live resource, by a world claim or else as its owner's own.
func (a *Actions) holder(e core.Entity) (uint32, bool) {
	if h := a.Held.Get(a.dependencies.World, e); h != nil {
		return h.action, true
	}
	return a.ownHolder(e)
}

// ownHolder returns the owner's running action holding a live resource as its own.
func (a *Actions) ownHolder(e core.Entity) (uint32, bool) {
	w := a.dependencies.World
	owner, b, ok := a.dependencies.WorldController.ResourceOwner(e)
	if !ok {
		return 0, false
	}
	bit := uint64(1) << b
	r := a.Running.Get(w, owner)
	if r == nil || r.held&bit == 0 {
		return 0, false
	}
	for _, id := range r.actions[:r.count] {
		if a.instances[id].own&bit != 0 {
			return id, true
		}
	}
	return 0, false
}
