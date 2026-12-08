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
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/privilege"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/probe"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/scheduling"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/snapshot"
	"github.com/BemusedVermin/achlydesa-heron/engine/rules"
	"github.com/BemusedVermin/achlydesa-heron/engine/space"
	"github.com/BemusedVermin/achlydesa-heron/engine/templates"
	"github.com/BemusedVermin/achlydesa-heron/engine/world"
)

// Timing is one system's or registered function's time in the last tick, as Probe.Timings lists it.
type Timing = probe.Timing

// Counters are the last completed tick's counters, as Probe.Counters returns them.
type Counters = probe.Counters

// Engine is a running simulation. It embeds its subsystems, so game code reaches them as fields: World, Content, Events, Modes, Space, Actions, Triggers, Templates and Probe.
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
	book             snapshot.Book
	inputs           scheduling.Ring[core.Input] // the most recent ticks' input
}

// LoadOption configures a simulation made by Load or Resume.
type LoadOption func(*loadOptions)

type loadOptions struct {
	inputHistory int
	clock        func() int64
}

// Clock sets the monotonic nanosecond clock that times systems and functions, for a runner whose platform has a finer one than Go's.
func Clock(now func() int64) LoadOption {
	return func(o *loadOptions) { o.clock = now }
}

// InputHistory sets how many of the most recent ticks' input the simulation keeps for Save; the default is 3600.
func InputHistory(ticks int) LoadOption {
	return func(o *loadOptions) { o.inputHistory = ticks }
}

const saveFormat = 3

var errTooManyInputs = fmt.Errorf("engine: an input holds more than %d actions", core.MaxInputActions)

func newEngine(r *Registry, seed uint64, opts []LoadOption) (*Engine, error) {
	if err := r.init(); err != nil {
		return nil, err
	}
	o := loadOptions{inputHistory: 3600}
	for _, opt := range opts {
		opt(&o)
	}
	if o.clock == nil {
		epoch := time.Now()
		o.clock = func() int64 { return int64(time.Since(epoch)) }
	}
	if o.inputHistory < 0 {
		return nil, fmt.Errorf("engine: input history of %d ticks is negative", o.inputHistory)
	}
	e := &Engine{seed: seed, streams: determinism.NewStreams(seed), inputs: scheduling.NewRing[core.Input](o.inputHistory)}
	slots := e.inputs.Slots()
	actionBuffer := make([]core.InputAction, len(slots)*core.MaxInputActions)
	for i := range slots {
		slots[i].Actions = actionBuffer[i*core.MaxInputActions : i*core.MaxInputActions : (i+1)*core.MaxInputActions]
	}

	environment := &e.Environment
	environment.Clock = &e.clock
	var err error
	environment.Probe = probe.New(o.clock)
	if environment.Space, err = space.NewHost(&r.space); err != nil {
		return nil, err
	}
	environment.Probe.CountQueries(privilege.Token{}, environment.Space.QueryCounter())
	environment.Content = content.New(&r.content)
	codec := snapshot.Codec{Names: environment.Content}
	e.log = world.NewLog()
	if environment.World, e.worldController, err = world.New(&r.world, e.log, codec); err != nil {
		return nil, err
	}
	if environment.Modes, err = world.NewModes(environment.World); err != nil {
		return nil, err
	}
	environment.Events, e.eventsController = events.NewBus(&r.events, codec)
	environment.Actions, err = actions.New(r.actions, actions.Dependencies{
		World: environment.World, WorldController: e.worldController, Content: environment.Content, Events: environment.Events, EventsController: e.eventsController, Log: e.log, Probe: environment.Probe, Clock: &e.clock, Fail: e.fail,
	})
	if err != nil {
		return nil, err
	}
	if environment.Triggers, err = actions.NewTriggerIndex(environment.Actions, &r.events); err != nil {
		return nil, err
	}
	environment.Templates, err = templates.New(r.templates, templates.Dependencies{
		World: environment.World, WorldController: e.worldController, Content: environment.Content, Log: e.log, Modes: environment.Modes, Space: environment.Space,
		Actions: environment.Actions, Triggers: environment.Triggers, Fail: e.fail,
	})
	if err != nil {
		return nil, err
	}
	// The hooks are wired here, in one explicit order, which is part of the simulation: a despawn tells the actions, then the triggers, then the space.
	e.worldController.OnRelease(environment.Actions)
	for _, despawner := range []world.Despawner{environment.Actions, environment.Triggers, environment.Space} {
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

	header, random, inputs := &header{e}, &randomSection{&e.streams}, &inputSection{e}
	e.book.Sections = []snapshot.Section{
		header, environment.Modes, e.worldController.Pool(), random, e.worldController.Tables(),
		environment.Actions, environment.Triggers, environment.Events, e.log, inputs, environment.Space,
	}
	e.book.Hashers = []snapshot.Hasher{
		header, environment.Modes, e.worldController.Pool(), random, e.worldController.Tables(), environment.Actions, e.log, environment.Events,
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
	return e, nil
}

func (e *Engine) bind() error {
	return e.Space.Bind(space.Binding{Content: e.Content, World: e.World})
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
	e.Probe.MarkQueries(privilege.Token{})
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

// Step runs one tick: every system in order, each followed by a commit; it finishes the tick and returns any errors met, or runs nothing if the input holds more than core.MaxInputActions.
func (e *Engine) Step(in core.Input) error {
	if len(in.Actions) > core.MaxInputActions {
		return errTooManyInputs
	}
	e.calls.SetInput(e.record(in))
	e.eventsController.ResetFeeds()
	e.errs = e.errs[:0]
	e.Probe.BeginTick(privilege.Token{})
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
		e.commit()
		e.Probe.AddCommit(privilege.Token{}, time.Duration(e.Probe.Now()-mid))
	}
	e.calls.SetInput(core.Input{})
	e.Probe.EndTick(privilege.Token{}, e.Actions.WheelSize())
	e.clock.Ticks++
	if len(e.errs) == 0 {
		return nil
	}
	return errors.Join(e.errs...)
}

// commit applies the queued changes in order, then tells the events' handlers, then tops up the spawn reserve.
func (e *Engine) commit() {
	e.log.Apply(e.fail)
	e.worldController.EndCommit()
	e.eventsController.Deliver()
	e.worldController.Refill()
}

// record copies a tick's input into the ring, overwriting the oldest once it is full, and returns the copy.
func (e *Engine) record(in core.Input) core.Input {
	slot := e.inputs.Push()
	if slot == nil {
		return in
	}
	slot.Actions = append(slot.Actions[:0], in.Actions...)
	return *slot
}

// Hash returns a hash of the whole state, for checking determinism.
func (e *Engine) Hash() uint64 { return e.book.Hash() }

// Save writes a snapshot and the input of the most recent ticks the simulation keeps.
func (e *Engine) Save(w io.Writer) error { return e.book.Save(w) }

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

// inputSection is the recorded input of the most recent ticks.
type inputSection struct{ e *Engine }

func (s *inputSection) Save(w *snapshot.Writer) error {
	out := make([]core.Input, 0, s.e.inputs.Len())
	for i := range s.e.inputs.Len() {
		in := *s.e.inputs.At(i)
		if len(in.Actions) == 0 {
			in.Actions = nil // so an empty input saves as null
		}
		out = append(out, in)
	}
	return w.Put("Inputs", out)
}

func (s *inputSection) Restore(r *snapshot.Reader) error {
	var inputs []core.Input
	if err := r.Get("Inputs", &inputs); err != nil {
		return err
	}
	for _, in := range inputs {
		if len(in.Actions) > core.MaxInputActions {
			return errTooManyInputs
		}
		s.e.record(in)
	}
	return nil
}

// Effects appends the effects of an action's phase, start then every then end, with their registered names and data parameters, so a viewer can draw a telegraph from the data a hit uses; it is for tools, never a tick.
func (e *Engine) Effects(action core.Reference[actions.ActionDefinition], phase int, buf []rules.EffectParameters) []rules.EffectParameters {
	return e.calls.Effects(action, phase, buf)
}
