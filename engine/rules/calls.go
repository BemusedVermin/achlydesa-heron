package rules

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"reflect"

	"github.com/BemusedVermin/achlydesa-heron/engine/actions"
	"github.com/BemusedVermin/achlydesa-heron/engine/content"
	"github.com/BemusedVermin/achlydesa-heron/engine/core"
	"github.com/BemusedVermin/achlydesa-heron/engine/events"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/determinism"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/loading"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/privilege"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/probe"
	"github.com/BemusedVermin/achlydesa-heron/engine/module"
	"github.com/BemusedVermin/achlydesa-heron/engine/templates"
	"github.com/BemusedVermin/achlydesa-heron/engine/world"
)

// Environment is the subsystems of one engine, which every function can reach through its context and every user of the engine through the engine itself.
type Environment struct {
	World     *world.World
	Content   *content.Definitions
	Events    *events.Bus
	Modes     *world.Modes
	Modules   *module.Host // the attached modules, which game code reaches through each module's own package
	Actions   *actions.Actions
	Triggers  *actions.TriggerIndex
	Templates *templates.Templates
	Probe     *probe.Probe
	Clock     *core.Clock // the ticks run
}

// Context is what a registered function is called with: the environment, who it runs for and what for.
type Context struct {
	*Environment
	Agent  core.Entity
	Intent actions.Intent
	Phase  uint8
	Rand   *rand.Rand
	calls  *Calls
	action uint32 // running action instance + 1; 0 outside an action
}

// Mark reports whether this is the first time e is marked during the current action, or during the current event handler outside an action.
func (c *Context) Mark(e core.Entity) bool {
	if c.action != 0 {
		return c.Actions.Mark(privilege.Token{}, c.action, e)
	}
	for _, m := range c.calls.marks {
		if m == e {
			return false
		}
	}
	c.calls.marks = append(c.calls.marks, e)
	return true
}

// RunnableSystem is a registered system ready to run.
type RunnableSystem struct {
	Name  string
	Modes []core.ModeID // empty means every mode
	Run   func()
	Slot  int // its timing entry in the probe
}

// Calls runs the functions a game registered and implements actions.Host.
type Calls struct {
	environment *Environment
	schema      *Schema
	storage     []any // each function's decoded parameters
	random      []*rand.Rand
	callContext Context
	marks       []core.Entity
	systems     []RunnableSystem
	failure     *RuleError // the first error a registered function returned; no function runs after it
}

// RuleError is the first error a registered function returned, with where it stopped the tick.
type RuleError struct {
	Tick   uint64
	System string // the system running, or whose commit was running, when the function failed
	Rule   string // the function, such as `effect "heal"`; empty when the system itself failed
	Err    error
}

func (e *RuleError) Error() string {
	if e.Rule == "" {
		return fmt.Sprintf("engine: tick %d, system %q: %v", e.Tick, e.System, e.Err)
	}
	return fmt.Sprintf("engine: tick %d, system %q, %s: %v", e.Tick, e.System, e.Rule, e.Err)
}

func (e *RuleError) Unwrap() error { return e.Err }

// fail records the first error of the tick, which halts every later function.
func (c *Calls) fail(rule string, err error) {
	if c.failure == nil {
		c.failure = &RuleError{Rule: rule, Err: err}
	}
}

func (c *Calls) failFunction(function uint32, err error) {
	f := &c.schema.functions[function]
	c.fail(fmt.Sprintf("%s %q", f.kind, f.name), err)
}

// Failure returns the first error a registered function returned, or nil.
func (c *Calls) Failure() *RuleError { return c.failure }

// Halted reports whether a registered function has failed, after which the tick goes no further (actions.Host).
func (c *Calls) Halted() bool { return c.failure != nil }

// New returns the calls of an engine: it derives the random streams in order (core, each function, each reaction, each system), attaches the reactions, teaches the content how to resolve functions, and takes builtins, the decide, begin and advance systems, to interleave the registered systems with.
func New(schema *Schema, environment *Environment, bus *events.Controller, streams *determinism.Streams, builtins [3]func()) (*Calls, error) {
	schema.init()
	c := &Calls{environment: environment, schema: schema}
	c.storage = make([]any, len(schema.functions))
	c.random = make([]*rand.Rand, len(schema.functions))
	c.random[0] = streams.Derive("core")
	for i := 1; i < len(schema.functions); i++ {
		c.storage[i] = schema.functions[i].newStorage()
		c.random[i] = streams.Derive("fn:" + schema.functions[i].name)
		environment.Probe.AddFunction(privilege.Token{}, schema.functions[i].name)
	}
	for i, attach := range schema.reactions {
		if err := attach(c, bus, streams.Derive(fmt.Sprintf("on:%d", i))); err != nil {
			return nil, err
		}
	}
	names := [...]string{"decide", "begin", "advance"}
	for b, run := range builtins {
		c.systems = append(c.systems, RunnableSystem{Name: names[b], Run: run, Slot: environment.Probe.AddSystem(privilege.Token{}, names[b])})
		for _, sys := range schema.systems {
			if sys.after != actions.Builtin(b) {
				continue
			}
			random, fn := streams.Derive("system:"+sys.name), sys.run
			run := func() {
				if err := fn(environment, random); err != nil {
					c.fail("", err)
				}
			}
			c.systems = append(c.systems, RunnableSystem{Name: sys.name, Modes: sys.modes, Run: run, Slot: environment.Probe.AddSystem(privilege.Token{}, sys.name)})
		}
	}
	bus.BeforeHandler(c.beforeHandler)
	environment.Actions.SetHost(privilege.Token{}, c)
	for namespace, kind := range map[string]functionKind{loading.NamespaceCheck: kindCheck, loading.NamespaceClaim: kindClaim, loading.NamespaceEffect: kindEffect} {
		err := environment.Content.Namespace(privilege.Token{}, namespace, func(_ reflect.Type, v any) (loading.Resolved, error) { return c.resolveFunction(kind, v) })
		if err != nil {
			return nil, err
		}
	}
	err := environment.Content.Namespace(privilege.Token{}, loading.NamespacePolicy, func(_ reflect.Type, v any) (loading.Resolved, error) {
		name, _ := v.(string)
		index, ok := schema.byName[name]
		if !ok || schema.functions[index].kind != kindPolicy {
			return loading.Resolved{}, fmt.Errorf("unknown policy %q", name)
		}
		return loading.Resolved{ID: index}, nil
	})
	return c, err
}

// beforeHandler clears the handler marks and reports whether delivery goes on.
func (c *Calls) beforeHandler() bool {
	c.marks = c.marks[:0]
	return c.failure == nil
}

// Systems returns every system in the order it runs each tick.
func (c *Calls) Systems() []RunnableSystem { return c.systems }

func (c *Calls) resolveFunction(want functionKind, v any) (loading.Resolved, error) {
	var name string
	var raw map[string]any
	switch x := v.(type) {
	case string:
		name = x
	case map[string]any:
		use, ok := x["use"].(string)
		if !ok {
			return loading.Resolved{}, fmt.Errorf("a %s reference needs use = name", want)
		}
		name, raw = use, maps.Clone(x)
		delete(raw, "use")
	default:
		return loading.Resolved{}, fmt.Errorf("expected a %s reference, got %T", want, v)
	}
	index, ok := c.schema.byName[name]
	if !ok || c.schema.functions[index].kind != want {
		return loading.Resolved{}, fmt.Errorf("unknown %s %q", want, name)
	}
	p, err := c.schema.functions[index].decode(c, raw)
	return loading.Resolved{ID: index, Parameters: p}, err
}

func (c *Calls) newContext(agent core.Entity, in *actions.Intent, function uint32, action uint32) *Context {
	callContext := &c.callContext
	*callContext = Context{Environment: c.environment, Agent: agent, Intent: *in, Rand: c.random[function], calls: c, action: action}
	return callContext
}

// RunCheck runs a check (actions.Host).
func (c *Calls) RunCheck(agent core.Entity, in *actions.Intent, ref core.CheckReference) bool {
	if c.failure != nil {
		return false
	}
	callContext := c.newContext(agent, in, ref.Function, 0)
	t0 := c.environment.Probe.Now()
	ok, err := c.schema.functions[ref.Function].check(callContext, ref.Parameters)
	c.environment.Probe.FunctionSince(privilege.Token{}, int(ref.Function), t0)
	if err != nil {
		c.failFunction(ref.Function, err)
		return false
	}
	return ok
}

// RunClaim runs a claim (actions.Host).
func (c *Calls) RunClaim(agent core.Entity, in *actions.Intent, ref core.ClaimReference, claims *actions.Claims) {
	if c.failure != nil {
		return
	}
	callContext := c.newContext(agent, in, ref.Function, 0)
	t0 := c.environment.Probe.Now()
	err := c.schema.functions[ref.Function].claim(callContext, ref.Parameters, claims)
	c.environment.Probe.FunctionSince(privilege.Token{}, int(ref.Function), t0)
	if err != nil {
		c.failFunction(ref.Function, err)
	}
}

// RunEffects runs effects (actions.Host).
func (c *Calls) RunEffects(list []core.EffectReference, agent core.Entity, in *actions.Intent, phase uint8, action uint32) {
	intent := *in
	for _, ef := range list {
		if c.failure != nil {
			return
		}
		if ef.Function == 0 {
			continue
		}
		callContext := c.newContext(agent, &intent, ef.Function, action)
		callContext.Phase = phase
		t0 := c.environment.Probe.Now()
		err := c.schema.functions[ef.Function].effect(callContext, ef.Parameters)
		c.environment.Probe.FunctionSince(privilege.Token{}, int(ef.Function), t0)
		if err != nil {
			c.failFunction(ef.Function, err)
		}
	}
}

// Schedule appends the agents due to decide, by the registered schedule or else the default rule (actions.Host).
func (c *Calls) Schedule(buf []core.Entity) []core.Entity {
	if c.failure != nil {
		return buf
	}
	if c.schema.schedule != nil {
		due, err := c.schema.schedule(c.environment, buf)
		if err != nil {
			c.fail("schedule", err)
			return buf
		}
		return due
	}
	return actions.DefaultSchedule(c.environment.Actions, buf)
}

// PolicyActive reports whether a policy is asked in the current mode (actions.Host).
func (c *Calls) PolicyActive(policy uint16) bool {
	return c.environment.Modes.Active(c.schema.functions[policy].modes)
}

// RunPolicy appends an agent's intents (actions.Host).
func (c *Calls) RunPolicy(agent core.Entity, policy uint16, buf []actions.Intent) []actions.Intent {
	if c.failure != nil {
		return buf
	}
	callContext := c.newContext(agent, &actions.Intent{Agent: agent}, uint32(policy), 0)
	t0 := c.environment.Probe.Now()
	out, err := c.schema.functions[policy].policy(callContext, buf)
	c.environment.Probe.FunctionSince(privilege.Token{}, int(policy), t0)
	if err != nil {
		c.failFunction(uint32(policy), err)
		return buf
	}
	return out
}

// EffectWhen says which of a phase's effect lists an effect is in.
type EffectWhen string

// The effect lists of a phase.
const (
	WhenStart EffectWhen = "start"
	WhenEvery EffectWhen = "every"
	WhenEnd   EffectWhen = "end"
)

// EffectParameters is one effect of an action's phase with the parameters data gave it, for tools such as a preview of what an action will do.
type EffectParameters struct {
	Name       string // the effect's registered name
	When       EffectWhen
	Parameters any // a copy of the decoded parameters
}

// Effects appends the effects of an action's phase, start then every then end, to buf; it is for tools, never a tick.
func (c *Calls) Effects(action core.Reference[actions.ActionDefinition], phase int, buf []EffectParameters) []EffectParameters {
	d := content.Get(c.environment.Content, action)
	if d == nil || phase < 0 || phase >= len(d.Phases) {
		return buf
	}
	ph := &d.Phases[phase]
	for _, l := range [...]struct {
		when EffectWhen
		list []core.EffectReference
	}{{WhenStart, ph.Start}, {WhenEvery, ph.Every}, {WhenEnd, ph.End}} {
		for _, ef := range l.list {
			if ef.Function != 0 {
				f := &c.schema.functions[ef.Function]
				buf = append(buf, EffectParameters{Name: f.name, When: l.when, Parameters: f.parameters(c, ef.Parameters)})
			}
		}
	}
	return buf
}
