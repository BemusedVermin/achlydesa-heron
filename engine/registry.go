package engine

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"

	"github.com/BurntSushi/toml"
)

// Registry collects a game's types and Go logic before Load; its zero value is ready to use, and one registry can build any number of engines.
type Registry struct {
	ready   bool
	initErr error

	tables      []tableType
	tableByName map[string]uint16

	kinds      []defKind
	kindByName map[string]uint16
	kindByType map[reflect.Type]uint16

	events      []eventType
	eventByName map[string]uint16
	feeds       []func() feedQueue
	modes       []string

	fns      []fnType // index 0 is unused so a zero reference means none
	fnByName map[string]uint32

	reactions int
	schedule  func(s *Engine, buf []Entity) []Entity
	systems   []systemType
	newSpace  func() Space
}

// Builtin names a built-in system that a registered system runs after.
type Builtin uint8

// The built-in systems, in the order they run each tick.
const (
	Decide Builtin = iota
	Begin
	Advance
)

type tableType struct {
	name     string
	core     bool
	rel      bool
	typ      reflect.Type
	newStore func() tableStore
}

type defKind struct {
	name     string
	typ      reflect.Type
	newTable func() defStore
}

type eventType struct {
	name     string
	def      any // *eventDef[E]
	newQueue func(id uint16) eventQueue
}

type fnKind uint8

const (
	fnCheck fnKind = iota + 1
	fnClaim
	fnEffect
	fnPolicy
)

func (k fnKind) String() string {
	return [...]string{"", "check", "claim", "effect", "policy"}[k]
}

type fnType struct {
	name      string
	kind      fnKind
	newParams func() any
	decode    func(s *Engine, raw map[string]any) (uint32, error)
	param     func(s *Engine, i uint32) any // a copy of decoded parameters i
	check     func(c *Ctx, params uint32) bool
	claim     func(c *Ctx, params uint32, claims *Claims)
	effect    func(c *Ctx, params uint32)
	policy    func(c *Ctx, buf []Intent) []Intent
	modes     []ModeID // a policy's modes; empty means all
}

type systemType struct {
	name  string
	after Builtin
	modes []ModeID
	fn    func(s *Engine, rng *rand.Rand)
}

// Indices of the core's own tables, definition kinds and events, registered first in every registry.
const (
	coreResourceOf uint16 = iota
	coreHeldBy
	coreAgent
	coreRunning
	coreTriggers
	coreScoped
	coreSpawned
)

const (
	kindAction uint16 = iota
	kindTemplate
	kindTrigger
)

func init() {
	Core.ResourceOf = Links[ResourceOf]{id: coreResourceOf}
	Core.HeldBy = Table[HeldBy]{id: coreHeldBy, core: true}
	Core.Agent = Table[Agent]{id: coreAgent, core: true}
	Core.Running = Table[Running]{id: coreRunning, core: true}
	Core.Triggers = Table[Triggers]{id: coreTriggers, core: true}
	Core.Scoped = Table[Scoped]{id: coreScoped, core: true}
	Core.Spawned = Table[Spawned]{id: coreSpawned, core: true}
	Core.Interrupted = Events[Interrupted]{id: 0}
}

var (
	reservedKeys    = []string{"policy", "every_tick", "scope", "child", "trigger", "place"}
	reservedTimings = []string{"commit", "decide", "begin", "advance"}
)

func (r *Registry) init() error {
	if r.ready {
		return r.initErr
	}
	r.ready = true
	r.tableByName = map[string]uint16{}
	r.kindByName = map[string]uint16{}
	r.kindByType = map[reflect.Type]uint16{}
	r.eventByName = map[string]uint16{}
	r.fnByName = map[string]uint32{}
	r.fns = []fnType{{}}

	var errs []error
	add := func(_ uint16, err error) { errs = append(errs, err) }
	add(addTable[ResourceOf](r, "resource_of", true, true))
	add(addTable[HeldBy](r, "held_by", true, false))
	add(addTable[Agent](r, "agent", true, false))
	add(addTable[Running](r, "running", true, false))
	add(addTable[Triggers](r, "triggers", true, false))
	add(addTable[Scoped](r, "scoped", true, false))
	add(addTable[Spawned](r, "spawned", true, false))
	errs = append(errs, Defs[ActionDef](r, "action"), Defs[TemplateDef](r, "template"), Defs[TriggerDef](r, "trigger"))
	_, err := Event(r, "interrupted", func(i Interrupted) Entity { return i.Agent })
	errs = append(errs, err)
	r.initErr = errors.Join(errs...)
	return r.initErr
}

func addTable[T any](r *Registry, name string, core, rel bool) (uint16, error) {
	if _, dup := r.tableByName[name]; dup {
		return 0, fmt.Errorf("engine: component or relation %q registered twice", name)
	}
	if slices.Contains(reservedKeys, name) {
		return 0, fmt.Errorf("engine: %q is a reserved template key", name)
	}
	if err := saveable(reflect.TypeFor[T](), map[reflect.Type]bool{}); err != nil {
		return 0, fmt.Errorf("engine: component or relation %q: %w", name, err)
	}
	if len(r.tables) >= 255 {
		return 0, fmt.Errorf("engine: too many component and relation types")
	}
	id := uint16(len(r.tables))
	r.tables = append(r.tables, tableType{
		name: name, core: core, rel: rel, typ: reflect.TypeFor[T](),
		newStore: func() tableStore { return &store[T]{} },
	})
	r.tableByName[name] = id
	return id, nil
}

// Component registers a component type that templates can set and returns its handle.
func Component[T any](r *Registry, name string) (Table[T], error) {
	if err := r.init(); err != nil {
		return Table[T]{}, err
	}
	id, err := addTable[T](r, name, false, false)
	if err != nil {
		return Table[T]{}, err
	}
	return Table[T]{id: id}, nil
}

// Relation registers a relation type, which must embed RelationMarker as its first field, and returns its handle.
func Relation[R any](r *Registry, name string) (Links[R], error) {
	if err := r.init(); err != nil {
		return Links[R]{}, err
	}
	t := reflect.TypeFor[R]()
	if t.Kind() != reflect.Struct || t.NumField() == 0 || t.Field(0).Type != reflect.TypeFor[RelationMarker]() {
		return Links[R]{}, fmt.Errorf("engine: relation %q must embed RelationMarker as its first field", name)
	}
	id, err := addTable[R](r, name, false, true)
	if err != nil {
		return Links[R]{}, err
	}
	return Links[R]{id: id}, nil
}

// Defs registers a table of definitions decoded from [kind.<name>] sections.
func Defs[D any](r *Registry, kind string) error {
	if err := r.init(); err != nil {
		return err
	}
	t := reflect.TypeFor[D]()
	if _, dup := r.kindByName[kind]; dup {
		return fmt.Errorf("engine: definition kind %q registered twice", kind)
	}
	if _, dup := r.kindByType[t]; dup {
		return fmt.Errorf("engine: definition type %s registered twice", t)
	}
	id := uint16(len(r.kinds))
	r.kinds = append(r.kinds, defKind{name: kind, typ: t, newTable: func() defStore { return newDefTable[D]() }})
	r.kindByName[kind] = id
	r.kindByType[t] = id
	return nil
}

// Event registers an event type, with subject saying which entity each event is about, and returns its handle.
func Event[E any](r *Registry, name string, subject func(E) Entity) (Events[E], error) {
	if err := r.init(); err != nil {
		return Events[E]{}, err
	}
	if _, dup := r.eventByName[name]; dup {
		return Events[E]{}, fmt.Errorf("engine: event %q registered twice", name)
	}
	if err := saveable(reflect.TypeFor[E](), map[reflect.Type]bool{}); err != nil {
		return Events[E]{}, fmt.Errorf("engine: event %q: %w", name, err)
	}
	id := uint16(len(r.events))
	def := &eventDef[E]{subject: subject}
	r.events = append(r.events, eventType{
		name: name, def: def,
		newQueue: func(id uint16) eventQueue {
			rs := slices.Clone(def.reactions)
			slices.SortStableFunc(rs, func(a, b reaction[E]) int { return cmp.Compare(b.priority, a.priority) })
			return &evQueue[E]{id: id, def: def, reactions: rs}
		},
	})
	r.eventByName[name] = id
	return Events[E]{id: id}, nil
}

// Presentation registers a presentation event type and returns its handle.
func Presentation[E any](r *Registry) (Feed[E], error) {
	if err := r.init(); err != nil {
		return Feed[E]{}, err
	}
	id := uint16(len(r.feeds))
	r.feeds = append(r.feeds, func() feedQueue { return &feedOf[E]{} })
	return Feed[E]{id: id}, nil
}

// Mode registers a mode; the first one registered is the mode a new simulation starts in.
func Mode(r *Registry, name string) (ModeID, error) {
	if err := r.init(); err != nil {
		return 0, err
	}
	if slices.Contains(r.modes, name) {
		return 0, fmt.Errorf("engine: mode %q registered twice", name)
	}
	r.modes = append(r.modes, name)
	return ModeID(len(r.modes) - 1), nil
}

func addFn[P any](r *Registry, name string, f fnType) (uint32, error) {
	if err := r.init(); err != nil {
		return 0, err
	}
	if _, dup := r.fnByName[name]; dup {
		return 0, fmt.Errorf("engine: function %q registered twice", name)
	}
	if slices.Contains(reservedTimings, name) {
		return 0, fmt.Errorf("engine: function name %q is reserved for a built-in timing entry", name)
	}
	if slices.ContainsFunc(r.systems, func(sys systemType) bool { return sys.name == name }) {
		return 0, fmt.Errorf("engine: function name %q is already a system's name", name)
	}
	idx := uint32(len(r.fns))
	f.name = name
	f.newParams = func() any { return new([]P) }
	f.param = func(s *Engine, i uint32) any { return (*s.params[idx].(*[]P))[i] }
	f.decode = func(s *Engine, raw map[string]any) (uint32, error) {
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
		ps := s.params[idx].(*[]P)
		*ps = append(*ps, p)
		return uint32(len(*ps) - 1), nil
	}
	r.fns = append(r.fns, f)
	r.fnByName[name] = idx
	return idx, nil
}

func params[P any](c *Ctx, fn, i uint32) P { return (*c.Engine.params[fn].(*[]P))[i] }

// Check registers a function that decides whether an action may start.
func Check[P any](r *Registry, name string, fn func(c *Ctx, params P) bool) error {
	var idx uint32
	var err error
	idx, err = addFn[P](r, name, fnType{kind: fnCheck, check: func(c *Ctx, i uint32) bool { return fn(c, params[P](c, idx, i)) }})
	return err
}

// Claim registers a function that appends the resources an action will hold.
func Claim[P any](r *Registry, name string, fn func(c *Ctx, params P, claims *Claims)) error {
	var idx uint32
	var err error
	idx, err = addFn[P](r, name, fnType{kind: fnClaim, claim: func(c *Ctx, i uint32, cl *Claims) { fn(c, params[P](c, idx, i), cl) }})
	return err
}

// Effect registers a function that phases and triggers run.
func Effect[P any](r *Registry, name string, fn func(c *Ctx, params P)) error {
	var idx uint32
	var err error
	idx, err = addFn[P](r, name, fnType{kind: fnEffect, effect: func(c *Ctx, i uint32) { fn(c, params[P](c, idx, i)) }})
	return err
}

// Policy registers a function that appends an agent's intents, asked only in the listed modes (none means all).
func Policy(r *Registry, name string, fn func(c *Ctx, buf []Intent) []Intent, modes ...ModeID) error {
	_, err := addFn[struct{}](r, name, fnType{kind: fnPolicy, policy: fn, modes: slices.Clone(modes)})
	return err
}

// Schedule replaces the default rule for which agents decide each tick.
func Schedule(r *Registry, fn func(s *Engine, buf []Entity) []Entity) error {
	if err := r.init(); err != nil {
		return err
	}
	r.schedule = fn
	return nil
}

// On registers a reaction to every event of type E.
func On[E any](r *Registry, events Events[E], fn func(c *Ctx, event E), priority int16) error {
	if err := r.init(); err != nil {
		return err
	}
	var def *eventDef[E]
	if int(events.id) < len(r.events) {
		def, _ = r.events[events.id].def.(*eventDef[E])
	}
	if def == nil {
		return fmt.Errorf("engine: events handle for %s is not from this registry", reflect.TypeFor[E]())
	}
	def.reactions = append(def.reactions, reaction[E]{fn: fn, priority: priority, global: r.reactions})
	r.reactions++
	return nil
}

// System registers a function run every tick after a built-in system, in the listed modes (nil means all).
func System(r *Registry, name string, after Builtin, modes []ModeID, fn func(s *Engine, rng *rand.Rand)) error {
	if err := r.init(); err != nil {
		return err
	}
	if slices.Contains(reservedTimings, name) {
		return fmt.Errorf("engine: system name %q is reserved for a built-in timing entry", name)
	}
	for _, sys := range r.systems {
		if sys.name == name {
			return fmt.Errorf("engine: system %q registered twice", name)
		}
	}
	if _, ok := r.fnByName[name]; ok {
		return fmt.Errorf("engine: system name %q is already a registered function's name", name)
	}
	r.systems = append(r.systems, systemType{name: name, after: after, modes: slices.Clone(modes), fn: fn})
	return nil
}

// UseSpace sets the function that builds each engine's own space instance, called once by every Load and Resume.
func UseSpace(r *Registry, newSpace func() Space) error {
	if err := r.init(); err != nil {
		return err
	}
	r.newSpace = newSpace
	return nil
}
