package engine

import (
	"fmt"
	"iter"
	"math/rand/v2"
	"slices"
	"time"

	"github.com/BemusedVermin/achlydesa-heron/engine/internal/wheel"
)

// Intent is a policy's request to start an action.
type Intent struct {
	Agent, Target Entity
	Action        Ref[ActionDef]
	Aim           Point
}

// Claims is what a claim function fills: own resources and up to 4 world resources.
type Claims struct {
	Own   []Entity
	World []Entity
}

// ActionDef is an action decoded from an [action.<name>] section.
type ActionDef struct {
	Check  CheckRef   `toml:"check"`
	Claim  ClaimRef   `toml:"claim"`
	Phases []PhaseDef `toml:"phase"`
}

// PhaseDef is one timed segment of an action; a phase of 0 ticks starts and ends in the same tick.
type PhaseDef struct {
	Name  string      `toml:"name"` // optional, for game code and tools
	Ticks uint16      `toml:"ticks"`
	Start []EffectRef `toml:"start"`
	Every []EffectRef `toml:"every"`
	End   []EffectRef `toml:"end"`
}

// Interrupted is the event emitted when an action ends before its last phase does.
type Interrupted struct {
	Agent  Entity
	Action Ref[ActionDef]
}

// Ctx is what a registered function is called with.
type Ctx struct {
	Engine *Engine
	Agent  Entity
	Intent Intent
	Input  Input // the input of the tick being stepped; set only for policies
	Phase  uint8
	Rand   *rand.Rand
	action uint32 // running action instance + 1; 0 outside an action
}

// Mark reports whether this is the first time e is marked during the current action.
func (c *Ctx) Mark(e Entity) bool {
	marks := &c.Engine.marks
	if c.action != 0 {
		marks = &c.Engine.acts[c.action-1].marks
	}
	if slices.Contains(*marks, e) {
		return false
	}
	*marks = append(*marks, e)
	return true
}

// Start queues starting an intent's action at the next commit, in log order, exactly as for a policy's intent; nothing happens if the agent or the intent's target is gone.
func Start(s *Engine, in Intent) {
	s.queue(command{kind: cmdStart, table: in.Action.kind, idx: in.Action.id, e: in.Agent, e2: in.Target, at: in.Aim})
}

func (s *Engine) startQueued(in Intent) error {
	if !s.alive(in.Agent) || !in.Target.IsZero() && !s.alive(in.Target) {
		return nil
	}
	return s.tryStart(in)
}

// Interrupt queues ending an agent's running instances of an action and releasing their claims.
func Interrupt(s *Engine, agent Entity, action Ref[ActionDef]) {
	s.queue(command{kind: cmdInterrupt, table: action.kind, idx: action.id, e: agent})
}

// Resources iterates an entity's own resources: the entities related to it with resource_of.
func Resources(s *Engine, owner Entity) iter.Seq[Entity] {
	return func(yield func(Entity) bool) { resources(s, owner, yield) }
}

func resources(s *Engine, owner Entity, yield func(Entity) bool) {
	if !s.alive(owner) {
		return
	}
	for _, r := range s.owned.Of(owner.id) {
		if !yield(Entity{r}) {
			return
		}
	}
}

// Free reports whether a resource, own or world, is held by no action.
func Free(s *Engine, resource Entity) bool {
	if !s.alive(resource) || Core.HeldBy.Has(s, resource) {
		return false
	}
	if ro := s.resourceOf(resource.id); ro != nil {
		if r := Core.Running.Get(s, s.ownerOf(resource)); r != nil && r.held&(1<<ro.bit) != 0 {
			return false
		}
	}
	return true
}

// Progress returns how far through its current phase an agent's action is, from 0 to 1.
func Progress(s *Engine, agent Entity, action Ref[ActionDef]) float32 {
	r := Core.Running.Get(s, agent)
	if r == nil {
		return 0
	}
	for _, id := range r.actions[:r.count] {
		a := &s.acts[id]
		if a.ref != action {
			continue
		}
		if a.end <= a.start {
			return 1
		}
		return min(1, float32(s.tick-a.start)/float32(a.end-a.start))
	}
	return 0
}

// Agent makes an entity an agent: it has a policy and is asked to decide when its schedule says.
type Agent struct {
	policy    uint16
	everyTick bool
	due       bool
}

// EveryTick reports whether the agent decides every tick, as the player's input policy does.
func (a *Agent) EveryTick() bool { return a.everyTick }

// Due reports whether the agent is due under the default rule: spawned, or an action ended, or idle since it last decided.
func (a *Agent) Due() bool { return a.due }

// Running holds an agent's running actions, up to 16, and its held own resources as a bitmask.
type Running struct {
	actions [16]uint32
	count   uint8
	held    uint64
}

// Actions appends the definitions of the agent's running actions to buf and returns it.
func (r *Running) Actions(s *Engine, buf []Ref[ActionDef]) []Ref[ActionDef] {
	for _, id := range r.actions[:r.count] {
		buf = append(buf, s.acts[id].ref)
	}
	return buf
}

// HeldBy marks a world resource as held by a running action.
type HeldBy struct {
	agent  Entity
	action uint32
}

// Agent returns the agent whose action holds the resource.
func (h *HeldBy) Agent() Entity { return h.agent }

func (s *Engine) ownerOf(resource Entity) Entity {
	return Entity{s.tables[coreResourceOf].target(resource.id)}
}

type actInst struct {
	live      bool
	inEvery   bool
	phase     uint8
	nworld    uint8
	gen       uint32
	everyIdx  uint32 // index in the every list while inEvery
	targetIdx uint32 // index in the targeting list of the intent's target, if it has one
	agent     Entity
	ref       Ref[ActionDef]
	def       *ActionDef // the definition the action started with, kept across hot reloads
	intent    Intent
	start     uint64
	end       uint64
	own       uint64
	world     [4]Entity
	marks     []Entity
}

func (s *Engine) allocAction() uint32 {
	if n := len(s.free); n > 0 {
		id := s.free[n-1]
		s.free = s.free[:n-1]
		return id
	}
	s.acts = append(s.acts, actInst{})
	return uint32(len(s.acts) - 1)
}

func (s *Engine) begin() {
	for i := range s.intents {
		s.fail(s.tryStart(s.intents[i]))
	}
	s.intents = s.intents[:0]
	for _, e := range s.decided {
		a, r := Core.Agent.Get(s, e), Core.Running.Get(s, e)
		if a != nil && r != nil && r.count == 0 {
			a.due = true
		}
	}
	s.decided = s.decided[:0]
}

// tryStart starts the intent's action if it is legal; an error means the claim itself is invalid.
func (s *Engine) tryStart(in Intent) error {
	agent := in.Agent
	run := Core.Running.Get(s, agent)
	def := Def(s, in.Action)
	if run == nil || run.count >= 16 || def == nil {
		return nil
	}
	if fn := def.Check.fn; fn != 0 {
		c := s.newCtx(agent, in, fn, 0)
		t0 := s.clock()
		ok := s.reg.fns[fn].check(c, def.Check.params)
		s.fnTimes[fn] += time.Duration(s.clock() - t0)
		if !ok {
			return nil
		}
	}
	cl := &s.claims
	cl.Own, cl.World = cl.Own[:0], cl.World[:0]
	if fn := def.Claim.fn; fn != 0 {
		c := s.newCtx(agent, in, fn, 0)
		t0 := s.clock()
		s.reg.fns[fn].claim(c, def.Claim.params, cl)
		s.fnTimes[fn] += time.Duration(s.clock() - t0)
	}
	name := s.defs[kindAction].name(in.Action.id)
	if len(cl.World) > 4 {
		return fmt.Errorf("engine: action %q: an action holds at most 4 world resources", name)
	}

	var own uint64
	for _, r := range cl.Own {
		if !s.alive(r) {
			return nil // a required part that is missing (the zero Entity) or gone
		}
		if s.ownerOf(r) != agent {
			return fmt.Errorf("engine: action %q: a claim's Own list holds an entity that is not the agent's resource", name)
		}
		if Core.HeldBy.Has(s, r) {
			return nil
		}
		own |= 1 << s.resourceOf(r.id).bit
	}
	if own&run.held != 0 {
		return nil
	}
	for i, w := range cl.World {
		if !s.alive(w) || w == agent || Core.HeldBy.Has(s, w) || slices.Contains(cl.World[:i], w) {
			return nil
		}
		if s.ownerOf(w) == agent {
			return fmt.Errorf("engine: action %q: a claim's World list holds one of the agent's own resources", name)
		}
	}

	for _, w := range cl.World {
		s.interruptHolders(w)
	}
	id := s.allocAction()
	a := &s.acts[id]
	*a = actInst{
		live: true, gen: a.gen, agent: agent, ref: in.Action, def: def, intent: in,
		own: own, nworld: uint8(len(cl.World)), marks: a.marks[:0],
	}
	copy(a.world[:], cl.World)
	s.addTargeting(id)
	run = Core.Running.Get(s, agent)
	run.held |= own
	run.actions[run.count] = id
	run.count++
	held := s.tables[coreHeldBy].(*store[HeldBy])
	for _, w := range cl.World {
		held.put(w.id, &HeldBy{agent: agent, action: id})
	}
	s.counting.ActionsStarted++
	s.enterPhase(id)
	s.schedule(id)
	return nil
}

func (s *Engine) newCtx(agent Entity, in Intent, fn uint32, action uint32) *Ctx {
	c := &s.ctx
	*c = Ctx{Engine: s, Agent: agent, Intent: in, Rand: s.fnRand[fn], action: action}
	return c
}

func (s *Engine) runEffects(list []EffectRef, agent Entity, in Intent, phase uint8, action uint32) {
	for _, ef := range list {
		if ef.fn == 0 {
			continue
		}
		c := s.newCtx(agent, in, ef.fn, action)
		c.Phase = phase
		t0 := s.clock()
		s.reg.fns[ef.fn].effect(c, ef.params)
		s.fnTimes[ef.fn] += time.Duration(s.clock() - t0)
	}
}

// enterPhase starts the action's current phase and reports whether it lasts 0 ticks.
func (s *Engine) enterPhase(id uint32) bool {
	a := &s.acts[id]
	ph := &a.def.Phases[a.phase]
	a.start, a.end = s.tick, s.tick+uint64(ph.Ticks)
	s.runEffects(ph.Start, a.agent, a.intent, a.phase, id+1)
	return ph.Ticks == 0
}

func (s *Engine) schedule(id uint32) {
	a := &s.acts[id]
	s.wheel.Add(a.end, wheel.Entry{ID: id, Gen: a.gen})
	if ph := &a.def.Phases[a.phase]; ph.Ticks > 0 && len(ph.Every) > 0 {
		a.inEvery = true
		a.everyIdx = s.every.Add(id)
	}
}

func (s *Engine) advance() {
	due := s.wheel.Take(s.tick)
	for _, w := range due {
		a := &s.acts[w.ID]
		if !a.live || a.gen != w.Gen {
			continue
		}
		if a.end != s.tick {
			s.wheel.Add(s.tick, w)
			continue
		}
		s.finishPhase(w.ID)
	}
	s.wheel.Done(due)
	for i, id := range s.every.Compact() {
		a := &s.acts[id]
		a.everyIdx = uint32(i)
		s.runEffects(a.def.Phases[a.phase].Every, a.agent, a.intent, a.phase, id+1)
	}
}

func (s *Engine) finishPhase(id uint32) {
	for {
		a := &s.acts[id]
		s.runEffects(a.def.Phases[a.phase].End, a.agent, a.intent, a.phase, id+1)
		s.leaveEvery(id)
		if int(a.phase)+1 >= len(a.def.Phases) {
			s.endAction(id, false)
			return
		}
		a.phase++
		if !s.enterPhase(id) {
			s.schedule(id)
			return
		}
	}
}

func (s *Engine) leaveEvery(id uint32) {
	if a := &s.acts[id]; a.inEvery {
		a.inEvery = false
		s.every.Remove(a.everyIdx)
	}
}

// addTargeting indexes a started action under its intent's target, so despawn finds it without scanning every slot.
func (s *Engine) addTargeting(id uint32) {
	a := &s.acts[id]
	if a.intent.Target.IsZero() {
		return
	}
	a.targetIdx = s.targeting.Add(a.intent.Target.id.ID(), id)
}

func (s *Engine) removeTargeting(id uint32) {
	a := &s.acts[id]
	if a.intent.Target.IsZero() {
		return
	}
	s.acts[s.targeting.Remove(a.intent.Target.id.ID(), a.targetIdx)].targetIdx = a.targetIdx
}

func (s *Engine) endAction(id uint32, interrupted bool) {
	a := &s.acts[id]
	agent, ref := a.agent, a.ref
	s.counting.ActionsEnded++
	s.leaveEvery(id)
	s.removeTargeting(id)
	if r := Core.Running.Get(s, agent); r != nil {
		r.held &^= a.own
		if i := slices.Index(r.actions[:r.count], id); i >= 0 {
			copy(r.actions[i:], r.actions[i+1:r.count])
			r.count--
		}
	}
	if ag := Core.Agent.Get(s, agent); ag != nil {
		ag.due = true
	}
	a.live = false
	a.gen++
	s.free = append(s.free, id)
	for _, w := range a.world[:a.nworld] {
		if h := Core.HeldBy.Get(s, w); h != nil && h.action == id && h.agent == agent {
			s.tables[coreHeldBy].remove(w.id)
		}
	}
	if interrupted {
		Core.Interrupted.Emit(s, Interrupted{Agent: agent, Action: ref})
	}
}

func (s *Engine) interruptAll(agent Entity, ref Ref[ActionDef]) {
	for {
		r := Core.Running.Get(s, agent)
		if r == nil {
			return
		}
		i := slices.IndexFunc(r.actions[:r.count], func(id uint32) bool { return s.acts[id].ref == ref })
		if i < 0 {
			return
		}
		s.endAction(r.actions[i], true)
	}
}

// interruptHolders ends whichever actions hold e, as a world resource or as its owner's own resource.
func (s *Engine) interruptHolders(e Entity) {
	if !s.alive(e) {
		return
	}
	if h := Core.HeldBy.Get(s, e); h != nil {
		s.endAction(h.action, true)
	}
	if id, ok := s.ownHolder(e); ok {
		s.endAction(id, true)
	}
}

// holder returns the running action holding a live resource, by a world claim or else as its owner's own.
func (s *Engine) holder(e Entity) (uint32, bool) {
	if h := Core.HeldBy.Get(s, e); h != nil {
		return h.action, true
	}
	return s.ownHolder(e)
}

// ownHolder returns the owner's running action holding a live resource as its own.
func (s *Engine) ownHolder(e Entity) (uint32, bool) {
	ro := s.resourceOf(e.id)
	if ro == nil {
		return 0, false
	}
	bit := uint64(1) << ro.bit
	r := Core.Running.Get(s, s.ownerOf(e))
	if r == nil || r.held&bit == 0 {
		return 0, false
	}
	for _, id := range r.actions[:r.count] {
		if s.acts[id].own&bit != 0 {
			return id, true
		}
	}
	return 0, false
}
