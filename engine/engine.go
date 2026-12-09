package engine

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"time"

	"github.com/BemusedVermin/achlydesa-heron/engine/actions"
	"github.com/BemusedVermin/achlydesa-heron/engine/content"
	"github.com/BemusedVermin/achlydesa-heron/engine/core"
	"github.com/BemusedVermin/achlydesa-heron/engine/events"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/determinism"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/identity"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/privilege"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/probe"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/snapshot"
	"github.com/BemusedVermin/achlydesa-heron/engine/module"
	"github.com/BemusedVermin/achlydesa-heron/engine/rules"
	"github.com/BemusedVermin/achlydesa-heron/engine/templates"
	"github.com/BemusedVermin/achlydesa-heron/engine/world"
)

// Timing is one system's or registered function's time in the last tick, as Probe.Timings lists it.
type Timing = probe.Timing

// Counters are the last completed tick's counters, as Probe.Counters returns them.
type Counters = probe.Counters

// ModuleCount is one module total's growth over the last completed tick, as Probe.ModuleCounters lists it.
type ModuleCount = probe.ModuleCount

// Limits bound what agents and actions hold, set with WithLimits.
type Limits = actions.Limits

// DefaultLimits returns the limits Load and Resume use unless told otherwise: 16 running actions an agent, 4 world claims an action and 64 own resources an entity.
func DefaultLimits() Limits { return actions.DefaultLimits() }

// Source names where input came from, such as a player or a device.
type Source = events.Source

// ErrInputFull is what Inject returns when the next tick already holds InputLimit events.
var ErrInputFull = events.ErrInputFull

// RuleError is the error a registered function returned, with the tick, system and function it stopped.
type RuleError = rules.RuleError

// Engine is a running simulation. It embeds its subsystems, so game code reaches them as fields: World, Content, Events, Modes, Modules, Actions, Triggers, Templates and Probe.
type Engine struct {
	rules.Environment

	calls            *rules.Calls
	log              *world.Log
	worldController  *world.Controller
	eventsController *events.Controller
	clock            core.Clock
	seed             uint64
	streams          determinism.Streams
	systems          []rules.RunnableSystem
	errs             []error // errors met during the current tick
	failure          error   // the *RuleError that stopped a tick; every later Step returns it
	book             snapshot.Book
	input            *events.Input // the next tick's injected input and the most recent ticks' recorded input
}

// LoadOption configures a simulation made by Load or Resume.
type LoadOption func(*loadOptions)

type loadOptions struct {
	inputHistory int
	inputLimit   int
	limits       Limits
	clock        func() int64
}

// Clock sets the monotonic nanosecond clock that times systems and functions, for a runner whose platform has a finer one than Go's.
func Clock(now func() int64) LoadOption {
	return func(o *loadOptions) { o.clock = now }
}

// InputHistory sets how many of the most recent ticks' input the simulation keeps for Save; the default is 3600 ticks.
func InputHistory(ticks int) LoadOption {
	return func(o *loadOptions) { o.inputHistory = ticks }
}

// InputLimit sets the most input events one tick holds, so recording never allocates per tick; the default is 16.
func InputLimit(events int) LoadOption {
	return func(o *loadOptions) { o.inputLimit = events }
}

// WithLimits sets the limits on what agents and actions hold; the default is DefaultLimits.
func WithLimits(l Limits) LoadOption {
	return func(o *loadOptions) { o.limits = l }
}

const saveFormat = 5

// maxInputLimit bounds InputLimit, so the input ring's memory stays bounded.
const maxInputLimit = 1 << 16

func newEngine(r *Registry, seed uint64, opts []LoadOption) (*Engine, error) {
	if err := r.init(); err != nil {
		return nil, err
	}
	o := loadOptions{inputHistory: 3600, inputLimit: 16, limits: DefaultLimits()}
	for _, opt := range opts {
		opt(&o)
	}
	if err := o.limits.Validate(); err != nil {
		return nil, err
	}
	if o.inputLimit < 1 || o.inputLimit > maxInputLimit {
		return nil, fmt.Errorf("engine: input limit of %d events is not from 1 to %d", o.inputLimit, maxInputLimit)
	}
	if o.clock == nil {
		epoch := time.Now()
		o.clock = func() int64 { return int64(time.Since(epoch)) }
	}
	if o.inputHistory < 0 {
		return nil, fmt.Errorf("engine: input history of %d ticks is negative", o.inputHistory)
	}
	e := &Engine{seed: seed, streams: determinism.NewStreams(seed)}

	environment := &e.Environment
	environment.Clock = &e.clock
	var err error
	environment.Probe = probe.New(o.clock)
	if environment.Modules, err = module.NewHost(&r.modules); err != nil {
		return nil, err
	}
	environment.Modules.Counters(func(name string, c module.Counter) { environment.Probe.AddCounter(privilege.Token{}, name, c) })
	environment.Content = content.New(&r.content)
	codec := snapshot.Codec{Names: environment.Content, World: identity.Next()}
	e.log = world.NewLog()
	if environment.World, e.worldController, err = world.New(&r.world, e.log, codec); err != nil {
		return nil, err
	}
	e.worldController.LimitOwn(o.limits.OwnResources)
	if environment.Modes, err = world.NewModes(environment.World); err != nil {
		return nil, err
	}
	environment.Events, e.eventsController = events.NewBus(&r.events, codec)
	e.input = e.eventsController.NewInput(o.inputHistory, o.inputLimit)
	environment.Actions, err = actions.New(r.actions, actions.Dependencies{
		World: environment.World, WorldController: e.worldController, Content: environment.Content, Events: environment.Events, EventsController: e.eventsController, Log: e.log, Probe: environment.Probe, Clock: &e.clock, Limits: o.limits, Fail: e.fail,
	})
	if err != nil {
		return nil, err
	}
	if environment.Triggers, err = actions.NewTriggerIndex(environment.Actions, &r.events); err != nil {
		return nil, err
	}
	environment.Templates, err = templates.New(r.templates, templates.Dependencies{
		World: environment.World, WorldController: e.worldController, Content: environment.Content, Log: e.log, Modes: environment.Modes,
		Actions: environment.Actions, Triggers: environment.Triggers, Fail: e.fail,
	})
	if err != nil {
		return nil, err
	}
	// The hooks are wired here, in one explicit order, which is part of the simulation: a despawn tells the actions, then the triggers, then the modules in registration order.
	e.worldController.OnRelease(environment.Actions)
	for _, despawner := range []world.Despawner{environment.Actions, environment.Triggers, environment.Modules} {
		e.worldController.OnDespawn(despawner)
	}
	e.eventsController.AddSource(environment.Triggers)

	builtins := [3]func(){
		func() { environment.Actions.Decide(privilege.Token{}) },
		func() { environment.Actions.Begin(privilege.Token{}) },
		func() { environment.Actions.Advance(privilege.Token{}) },
	}
	if e.calls, err = rules.New(&r.rules, environment, e.eventsController, &e.streams, builtins); err != nil {
		return nil, err
	}
	e.systems = e.calls.Systems()

	header, random := &header{e}, &randomSection{&e.streams}
	e.book.Sections = []snapshot.Section{
		header, environment.Modes, e.worldController.Pool(), random, e.worldController.Tables(),
		environment.Actions, environment.Triggers, environment.Events, e.log, e.input, environment.Modules,
	}
	e.book.World = codec.World
	e.book.Hashers = []snapshot.Hasher{
		header, environment.Modes, e.worldController.Pool(), random, e.worldController.Tables(), environment.Actions, e.log, environment.Events, environment.Modules,
	}
	return e, nil
}

// fail records an error met during the tick, for Step to return.
func (e *Engine) fail(err error) {
	if err != nil {
		e.errs = append(e.errs, err)
	}
}

// Load decodes every data file, resolves names and returns a simulation at tick 0.
func Load(r *Registry, data fs.FS, seed uint64, opts ...LoadOption) (*Engine, error) {
	e, err := newEngine(r, seed, opts)
	if err != nil {
		return nil, err
	}
	if err := e.Content.Load(data); err != nil {
		return nil, err
	}
	e.worldController.Refill()
	if err := e.bind(); err != nil {
		return nil, err
	}
	r.guard.Seal()
	return e, nil
}

// bind binds the modules once the content and any save are loaded, then takes their counters' totals as the base of the first tick's counts.
func (e *Engine) bind() error {
	if err := e.Modules.Bind(module.Binding{Content: e.Content, World: e.World}); err != nil {
		return err
	}
	e.Probe.Mark(privilege.Token{})
	return nil
}

// Resume decodes the data files and restores a save made by Save.
func Resume(r *Registry, data fs.FS, save io.Reader, opts ...LoadOption) (*Engine, error) {
	in, err := snapshot.Read(save)
	if err != nil {
		return nil, err
	}
	var format int
	var seed uint64
	if err := errors.Join(in.Get("Format", &format), in.Get("Seed", &seed)); err != nil {
		return nil, err
	}
	if format != saveFormat {
		return nil, fmt.Errorf("engine: save format %d is not supported, want %d", format, saveFormat)
	}
	e, err := newEngine(r, seed, opts)
	if err != nil {
		return nil, err
	}
	if err := e.Content.Load(data); err != nil {
		return nil, err
	}
	if err := e.book.Restore(in); err != nil {
		return nil, err
	}
	if err := e.bind(); err != nil {
		return nil, err
	}
	r.guard.Seal()
	return e, nil
}

// Reload swaps in changed definitions between ticks; running actions keep the ones they started with.
func (e *Engine) Reload(data fs.FS) error {
	if err := e.Content.Load(data); err != nil {
		return err
	}
	e.Triggers.Rebuild(privilege.Token{})
	return nil
}

// Tick returns the number of ticks run.
func (e *Engine) Tick() uint64 { return e.clock.Ticks }

// Inject queues an input event from source for the next Step, which records it and delivers it, ordered by source and then by injection order, before the first system runs; reactions read the source with Events.Source. It returns ErrInputFull once the next tick holds InputLimit events, and an error for a handle that is not an input event of this engine's registry.
func Inject[E any](e *Engine, source Source, ev events.Event[E], value E) error {
	if e == nil {
		return errors.New("engine: no engine")
	}
	return events.Inject(e.input, ev, source, value)
}

// InputLimit returns the most input events one tick holds.
func (e *Engine) InputLimit() int {
	if e == nil || e.input == nil {
		return 0
	}
	return e.input.Limit()
}

// Step runs one tick: it records the injected input and delivers it with any events queued since the last tick, then runs every system in order, each followed by a commit, and returns the errors the commits met. The first error a registered function returns stops the tick where it is (no later function, system or commit runs, and the tick is not counted) and fails the engine: Step returns it as a *RuleError, whose System is "input" if a reaction to the input failed, now and on every later call; Hash and every read still work, and Save refuses.
func (e *Engine) Step() error {
	if e.failure != nil {
		return e.failure
	}
	e.eventsController.ResetFeeds()
	e.errs = e.errs[:0]
	e.Probe.BeginTick(privilege.Token{})
	start := e.Probe.Now()
	e.input.Release()
	e.eventsController.Deliver()
	e.Probe.AddCommit(privilege.Token{}, time.Duration(e.Probe.Now()-start))
	if f := e.calls.Failure(); f != nil {
		f.Tick, f.System = e.clock.Ticks, "input"
		e.failure = f
		return f
	}
	for i := range e.systems {
		sys := &e.systems[i]
		e.Probe.SetSystem(privilege.Token{}, sys.Slot, 0)
		if !e.Modes.Active(sys.Modes) {
			continue
		}
		start := e.Probe.Now()
		sys.Run()
		mid := e.Probe.Now()
		e.Probe.SetSystem(privilege.Token{}, sys.Slot, time.Duration(mid-start))
		if !e.halted() {
			e.commit()
		}
		if f := e.calls.Failure(); f != nil {
			f.Tick, f.System = e.clock.Ticks, sys.Name
			e.failure = f
			if len(e.errs) == 0 {
				return f
			}
			return errors.Join(append([]error{f}, e.errs...)...)
		}
		e.Probe.AddCommit(privilege.Token{}, time.Duration(e.Probe.Now()-mid))
	}
	e.Probe.EndTick(privilege.Token{}, e.Actions.WheelSize())
	e.clock.Ticks++
	if len(e.errs) == 0 {
		return nil
	}
	return errors.Join(e.errs...)
}

// commit applies the queued changes in order, then tells the events' handlers, then tops up the spawn reserve; a failed function stops it.
func (e *Engine) commit() {
	e.log.Apply(e.fail, e.halted)
	if e.halted() {
		return
	}
	e.worldController.EndCommit()
	e.eventsController.Deliver()
	if e.halted() {
		return
	}
	e.worldController.Refill()
}

// halted reports whether a registered function has failed this tick.
func (e *Engine) halted() bool { return e.calls.Halted() }

// Hash returns a hash of the whole state, for checking determinism.
func (e *Engine) Hash() uint64 { return e.book.Hash() }

// Save writes a snapshot and the input of the most recent ticks the simulation keeps (InputHistory); on a failed engine, whose state is mid-tick, it returns the failure instead.
func (e *Engine) Save(w io.Writer) error {
	if e.failure != nil {
		return fmt.Errorf("engine: cannot save a failed engine: %w", e.failure)
	}
	return e.book.Save(w)
}

// header is the part of a save and hash that the engine itself owns: format, seed and tick.
type header struct{ e *Engine }

func (h *header) Save(w *snapshot.Writer) error {
	return errors.Join(w.Put("Format", saveFormat), w.Put("Seed", h.e.seed), w.Put("Tick", h.e.clock.Ticks))
}

func (h *header) Restore(r *snapshot.Reader) error { return r.Get("Tick", &h.e.clock.Ticks) }

func (h *header) Hash(d *determinism.Hasher) { d.Uint64(h.e.clock.Ticks) }

// randomSection is the state of every random stream.
type randomSection struct{ streams *determinism.Streams }

func (s *randomSection) Save(w *snapshot.Writer) error { return w.Put("Rand", s.streams.Save()) }

func (s *randomSection) Restore(r *snapshot.Reader) error {
	var states map[string][]byte
	if err := r.Get("Rand", &states); err != nil {
		return err
	}
	return s.streams.Restore(states)
}

func (s *randomSection) Hash(d *determinism.Hasher) { s.streams.WriteStates(d) }

// Effects appends the effects of an action's phase, start then every then end, with their registered names and data parameters, so a tool can show what an action will do from the data its effects use; it is for tools, never a tick.
func (e *Engine) Effects(action core.Reference[actions.ActionDefinition], phase int, buf []rules.EffectParameters) []rules.EffectParameters {
	return e.calls.Effects(action, phase, buf)
}
