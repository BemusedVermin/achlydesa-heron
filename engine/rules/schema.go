// Package rules owns the game's own logic and how it is registered and called: checks, claims, effects, policies, systems, reactions and the schedule, the environment of subsystems and the context handed to every function.
package rules

import (
	"bytes"
	"errors"
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"

	"github.com/BurntSushi/toml"

	"github.com/BemusedVermin/achlydesa-heron/engine/actions"
	"github.com/BemusedVermin/achlydesa-heron/engine/core"
	"github.com/BemusedVermin/achlydesa-heron/engine/events"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/sealing"
)

type functionKind uint8

const (
	kindCheck functionKind = iota + 1
	kindClaim
	kindEffect
	kindPolicy
)

func (k functionKind) String() string {
	return [...]string{"", "check", "claim", "effect", "policy"}[k]
}

type function struct {
	name       string
	kind       functionKind
	newStorage func() any
	decode     func(c *Calls, raw map[string]any) (uint32, error)
	parameters func(c *Calls, i uint32) any // a copy of decoded parameters i
	check      func(c *Context, parameters uint32) (bool, error)
	claim      func(c *Context, parameters uint32, claims *actions.Claims) error
	effect     func(c *Context, parameters uint32) error
	policy     func(c *Context, buf []actions.Intent) ([]actions.Intent, error)
	modes      []core.ModeID // a policy's modes; empty means all
}

type systemRegistration struct {
	name  string
	after actions.Builtin
	modes []core.ModeID
	run   func(environment *Environment, random *rand.Rand) error
}

type reactionRegistration func(c *Calls, bus *events.Controller, random *rand.Rand) error

// reservedTimings are names of the engine's own timing entries.
var reservedTimings = []string{"commit", "decide", "begin", "advance"}

// Schema is the functions, systems and reactions a game registers, shared by every Calls built from it; its zero value is ready to use once linked to the events schema.
type Schema struct {
	guard     *sealing.Guard
	events    *events.Schema
	functions []function // index 0 is unused so a zero reference means none
	byName    map[string]uint32
	reactions []reactionRegistration
	schedule  func(environment *Environment, buf []core.Entity) ([]core.Entity, error)
	systems   []systemRegistration
}

// Link sets the events schema that reactions are registered against.
func (s *Schema) Link(schema *events.Schema) { s.events = schema }

// Guard sets the flag that closes the schema to registration, which the registry shares among its schemas.
func (s *Schema) Guard(g *sealing.Guard) { s.guard = g }

func (s *Schema) init() {
	if s.byName == nil {
		s.byName = map[string]uint32{}
		s.functions = []function{{}}
	}
}

func addFunction[P any](s *Schema, name string, f function) error {
	s.init()
	if err := s.guard.Check(); err != nil {
		return err
	}
	if _, dup := s.byName[name]; dup {
		return fmt.Errorf("engine: function %q registered twice", name)
	}
	if slices.Contains(reservedTimings, name) {
		return fmt.Errorf("engine: function name %q is reserved for a built-in timing entry", name)
	}
	if slices.ContainsFunc(s.systems, func(sys systemRegistration) bool { return sys.name == name }) {
		return fmt.Errorf("engine: function name %q is already a system's name", name)
	}
	index := uint32(len(s.functions))
	f.name = name
	f.newStorage = func() any { return new([]P) }
	f.parameters = func(c *Calls, i uint32) any { return (*c.storage[index].(*[]P))[i] }
	f.decode = func(c *Calls, raw map[string]any) (uint32, error) {
		var p P
		if len(raw) > 0 {
			var buf bytes.Buffer
			if err := toml.NewEncoder(&buf).Encode(raw); err != nil {
				return 0, err
			}
			md, err := toml.Decode(buf.String(), &p)
			if err != nil {
				return 0, err
			}
			if un := md.Undecoded(); len(un) > 0 {
				return 0, fmt.Errorf("unknown parameter %q for %s %q", un[0].String(), f.kind, name)
			}
		}
		ps := c.storage[index].(*[]P)
		*ps = append(*ps, p)
		return uint32(len(*ps) - 1), nil
	}
	s.functions = append(s.functions, f)
	s.byName[name] = index
	return nil
}

func parametersOf[P any](c *Context, function, i uint32) P {
	return (*c.calls.storage[function].(*[]P))[i]
}

// Every registered function returns an error to stop the tick; see Step.

// Check registers a function that decides whether an action may start.
func Check[P any](s *Schema, name string, fn func(c *Context, parameters P) (bool, error)) error {
	s.init()
	index := uint32(len(s.functions))
	return addFunction[P](s, name, function{kind: kindCheck, check: func(c *Context, i uint32) (bool, error) { return fn(c, parametersOf[P](c, index, i)) }})
}

// Claim registers a function that appends the resources an action will hold.
func Claim[P any](s *Schema, name string, fn func(c *Context, parameters P, claims *actions.Claims) error) error {
	s.init()
	index := uint32(len(s.functions))
	return addFunction[P](s, name, function{kind: kindClaim, claim: func(c *Context, i uint32, cl *actions.Claims) error { return fn(c, parametersOf[P](c, index, i), cl) }})
}

// Effect registers a function that phases and triggers run.
func Effect[P any](s *Schema, name string, fn func(c *Context, parameters P) error) error {
	s.init()
	index := uint32(len(s.functions))
	return addFunction[P](s, name, function{kind: kindEffect, effect: func(c *Context, i uint32) error { return fn(c, parametersOf[P](c, index, i)) }})
}

// Policy registers a function that appends an agent's intents, asked only in the listed modes (none means all).
func Policy(s *Schema, name string, fn func(c *Context, buf []actions.Intent) ([]actions.Intent, error), modes ...core.ModeID) error {
	return addFunction[struct{}](s, name, function{kind: kindPolicy, policy: fn, modes: slices.Clone(modes)})
}

// Schedule replaces the default rule for which agents decide each tick.
func Schedule(s *Schema, fn func(environment *Environment, buf []core.Entity) ([]core.Entity, error)) error {
	if err := s.guard.Check(); err != nil {
		return err
	}
	s.schedule = fn
	return nil
}

// On registers a reaction to every event of type E.
func On[E any](s *Schema, ev events.Event[E], fn func(c *Context, event E) error, priority int16) error {
	if err := s.guard.Check(); err != nil {
		return err
	}
	if s.events == nil {
		return errors.New("engine: the rules schema is not linked to the events schema")
	}
	if err := events.Check(s.events, ev); err != nil {
		return err
	}
	rule := "reaction to " + reflect.TypeFor[E]().String()
	s.reactions = append(s.reactions, func(c *Calls, bus *events.Controller, random *rand.Rand) error {
		return events.React(bus, ev, priority, func(e E) {
			if c.failure != nil {
				return
			}
			callContext := c.newContext(core.Entity{}, &actions.Intent{}, 0, 0)
			callContext.Rand = random
			if err := fn(callContext, e); err != nil {
				c.fail(rule, err)
			}
		})
	})
	return nil
}

// System registers a function run every tick after a built-in system, in the listed modes (nil means all).
func System(s *Schema, name string, after actions.Builtin, modes []core.ModeID, fn func(environment *Environment, random *rand.Rand) error) error {
	s.init()
	if err := s.guard.Check(); err != nil {
		return err
	}
	if slices.Contains(reservedTimings, name) {
		return fmt.Errorf("engine: system name %q is reserved for a built-in timing entry", name)
	}
	for _, sys := range s.systems {
		if sys.name == name {
			return fmt.Errorf("engine: system %q registered twice", name)
		}
	}
	if _, ok := s.byName[name]; ok {
		return fmt.Errorf("engine: system name %q is already a registered function's name", name)
	}
	s.systems = append(s.systems, systemRegistration{name: name, after: after, modes: slices.Clone(modes), run: fn})
	return nil
}
