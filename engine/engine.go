// Package engine is a headless, deterministic simulation core that provides patterns and no instances of them.
package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/rand/v2"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"github.com/mlange-42/ark/ecs"

	"github.com/BemusedVermin/achlydesa-heron/engine/internal/bytarget"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/everylist"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/owned"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/ring"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/rng"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/statehash"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/wheel"
)

// ModeID is a registered mode.
type ModeID uint8

// MaxInputActions is the most actions one tick's Input may hold, so the recorded input never allocates.
const MaxInputActions = 16

// Input is one tick's player input, device-independent and recorded for replay.
type Input struct {
	Actions []InputAction
}

// InputAction is one abstract input the client mapped from a device.
type InputAction struct {
	Action     uint16
	Value      float32
	AimX, AimY float32
}

// Engine is a running simulation.
type Engine struct {
	world *ecs.World
	reg   *Registry
	space Space
	tick  uint64
	mode  ModeID
	seed  uint64

	reserve            []ecs.Entity // empty entities created at commits, handed out by Spawn
	reserveTarget      int
	spawnedSinceCommit int
	born               []uint64 // creation order by entity ID, for trigger ordering
	nextBorn           uint64

	tables   []tableStore
	arkTable [256]int16
	filters  map[[5]uint16]any
	owned    owned.Lists
	defs     []defStore
	params   []any

	cmds  []command
	dirty []uint16

	evqs     []eventQueue
	evFront  []evRef
	evBack   []evRef
	evOrder  []evRef
	handlers []handler
	trigIdx  [][]trigEntry
	feeds    []feedQueue

	systems    []systemRun
	clock      func() int64    // monotonic nanoseconds, for timings only
	commitTime time.Duration   // all commits of the last tick
	fnTimes    []time.Duration // each registered function's calls in the last tick, by function index
	errs       []error         // errors met during the current tick
	rng        rng.Streams
	fnRand     []*rand.Rand
	reactRand  []*rand.Rand

	acts      []actInst
	free      []uint32
	wheel     wheel.Wheel
	every     everylist.List // actions in a phase with every effects, in entry order
	targeting bytarget.Index // live actions whose intent targets an entity, by that entity's ID
	targetBuf []uint32

	counting TickCounters // the tick being stepped
	counters TickCounters // the last completed tick

	queryCounter QueryCounter // the space instance, if it counts its queries
	forgetter    Forgetter    // the space instance, if it forgets despawned entities
	queriesSeen  uint64       // its count at the end of the last tick

	intents         []Intent
	decided         []Entity
	claims          Claims
	ctx             Ctx
	marks           []Entity
	scratchEntities []Entity
	cascade         []Entity // a despawn's entities in reverse despawn order
	cascadeStack    []Entity // owners whose resources a despawn has yet to collect

	inputs ring.Ring[Input] // the most recent ticks' input
	input  Input            // the input of the tick being stepped
}

type systemRun struct {
	name  string
	modes []ModeID
	run   func()
	last  time.Duration
}

// SystemTiming is how long one system, excluding the commit after it, or one registered function took in the last tick.
type SystemTiming struct {
	Name string
	Time time.Duration
}

// SystemTimings appends every system's timing from the last tick in run order, then every registered function's, then one "commit" entry summing the tick's commits.
func (s *Engine) SystemTimings(buf []SystemTiming) []SystemTiming {
	for i := range s.systems {
		buf = append(buf, SystemTiming{Name: s.systems[i].name, Time: s.systems[i].last})
	}
	for i := 1; i < len(s.reg.fns); i++ {
		buf = append(buf, SystemTiming{Name: s.reg.fns[i].name, Time: s.fnTimes[i]})
	}
	return append(buf, SystemTiming{Name: "commit", Time: s.commitTime})
}

// TickCounters counts what the last completed tick did.
type TickCounters struct {
	ActionsStarted int // actions that started
	ActionsEnded   int // actions that stopped running, after their last phase or interrupted
	WheelSize      int // timing-wheel entries at the end of the tick, including stale ones of interrupted actions
	SpaceQueries   int // queries the space instance answered since the previous tick ended, as its QueryCounter reports; 0 if it does not implement one
}

// Counters returns the last completed tick's counters.
func (s *Engine) Counters() TickCounters { return s.counters }

// markQueries returns how many queries the space instance answered since the last mark, and marks.
func (s *Engine) markQueries() int {
	if s.queryCounter == nil {
		return 0
	}
	n := s.queryCounter.SpaceQueries()
	d := n - s.queriesSeen
	s.queriesSeen = n
	return int(d)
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
	s := &Engine{
		world: ecs.NewWorld(), reg: r, seed: seed, clock: o.clock,
		filters: map[[5]uint16]any{}, reserveTarget: 64,
		inputs: ring.New[Input](o.inputHistory), rng: rng.New(seed), fnTimes: make([]time.Duration, len(r.fns)),
	}
	if r.newSpace != nil {
		if s.space = r.newSpace(); s.space == nil {
			return nil, errors.New("engine: the space function returned no space")
		}
	}
	slots := s.inputs.Slots()
	actions := make([]InputAction, len(slots)*MaxInputActions)
	for i := range slots {
		slots[i].Actions = actions[i*MaxInputActions : i*MaxInputActions : (i+1)*MaxInputActions]
	}
	s.queryCounter, _ = s.space.(QueryCounter)
	s.forgetter, _ = s.space.(Forgetter)
	s.markQueries()
	for i := range s.arkTable {
		s.arkTable[i] = -1
	}
	for i, t := range r.tables {
		st := t.newStore()
		st.bind(s.world)
		s.tables = append(s.tables, st)
		s.arkTable[st.arkID().Index()] = int16(i)
	}
	for _, k := range r.kinds {
		s.defs = append(s.defs, k.newTable())
	}
	s.params = make([]any, len(r.fns))
	s.fnRand = make([]*rand.Rand, len(r.fns))
	s.fnRand[0] = s.stream("core")
	for i := 1; i < len(r.fns); i++ {
		s.params[i] = r.fns[i].newParams()
		s.fnRand[i] = s.stream("fn:" + r.fns[i].name)
	}
	for i := range r.reactions {
		s.reactRand = append(s.reactRand, s.stream("on:"+strconv.Itoa(i)))
	}
	for i, et := range r.events {
		s.evqs = append(s.evqs, et.newQueue(uint16(i)))
	}
	s.trigIdx = make([][]trigEntry, len(r.events))
	for _, f := range r.feeds {
		s.feeds = append(s.feeds, f())
	}
	builtins := [...]systemRun{{name: "decide", run: s.decide}, {name: "begin", run: s.begin}, {name: "advance", run: s.advance}}
	for b, run := range builtins {
		s.systems = append(s.systems, run)
		for _, sys := range r.systems {
			if sys.after != Builtin(b) {
				continue
			}
			rng, fn := s.stream("system:"+sys.name), sys.fn
			s.systems = append(s.systems, systemRun{name: sys.name, modes: sys.modes, run: func() { fn(s, rng) }})
		}
	}
	return s, nil
}

func (s *Engine) stream(name string) *rand.Rand { return s.rng.Derive(name) }

// Load decodes every data file, resolves names and returns a simulation at tick 0.
func Load(r *Registry, data fs.FS, seed uint64, opts ...LoadOption) (*Engine, error) {
	s, err := newEngine(r, seed, opts)
	if err != nil {
		return nil, err
	}
	if err := s.load(data); err != nil {
		return nil, err
	}
	s.refill()
	if err := s.bindSpace(); err != nil {
		return nil, err
	}
	return s, nil
}

// bindSpace hands the engine to a space instance that implements Binder.
func (s *Engine) bindSpace() error {
	b, ok := s.space.(Binder)
	if !ok {
		return nil
	}
	if err := b.Bind(s); err != nil {
		return fmt.Errorf("engine: binding the space: %w", err)
	}
	return nil
}

// Step runs one tick: every system in order, each followed by a commit; it finishes the tick and returns any errors met, or runs nothing if the input holds more than MaxInputActions.
func (s *Engine) Step(in Input) error {
	if len(in.Actions) > MaxInputActions {
		return errTooManyInputs
	}
	s.input = s.record(in)
	for _, f := range s.feeds {
		f.reset()
	}
	s.errs = s.errs[:0]
	clear(s.fnTimes)
	s.commitTime = 0
	for i := range s.systems {
		sys := &s.systems[i]
		sys.last = 0
		if len(sys.modes) > 0 && !slices.Contains(sys.modes, s.mode) {
			continue
		}
		start := s.clock()
		sys.run()
		mid := s.clock()
		sys.last = time.Duration(mid - start)
		s.commit()
		s.commitTime += time.Duration(s.clock() - mid)
	}
	s.input = Input{}
	s.counting.WheelSize = s.wheel.Len()
	s.counting.SpaceQueries = s.markQueries()
	s.counters, s.counting = s.counting, TickCounters{}
	s.tick++
	if len(s.errs) == 0 {
		return nil
	}
	return errors.Join(s.errs...)
}

var errTooManyInputs = fmt.Errorf("engine: an input holds more than %d actions", MaxInputActions)

// record copies a tick's input into the ring, overwriting the oldest once it is full, and returns the copy.
func (s *Engine) record(in Input) Input {
	slot := s.inputs.Push()
	if slot == nil {
		return in
	}
	slot.Actions = append(slot.Actions[:0], in.Actions...)
	return *slot
}

// recorded returns the input the ring holds, oldest first.
func (s *Engine) recorded() []Input {
	out := make([]Input, 0, s.inputs.Len())
	for i := range s.inputs.Len() {
		in := *s.inputs.At(i)
		if len(in.Actions) == 0 {
			in.Actions = nil // so an empty input saves as null
		}
		out = append(out, in)
	}
	return out
}

// DefaultSchedule appends the agents due under the default rule (spawned, an action ended, every_tick, or idle), for a custom schedule to call or wrap.
func DefaultSchedule(s *Engine, buf []Entity) []Entity {
	for e, a := range Query1(s, Core.Agent) {
		if a.everyTick || a.due {
			buf = append(buf, e)
		}
	}
	return buf
}

func (s *Engine) decide() {
	due := s.decided[:0]
	if s.reg.schedule != nil {
		due = s.reg.schedule(s, due)
	} else {
		due = DefaultSchedule(s, due)
	}
	active := due[:0]
	for _, e := range due {
		a := Core.Agent.Get(s, e)
		if a == nil {
			continue
		}
		if modes := s.reg.fns[a.policy].modes; len(modes) > 0 && !slices.Contains(modes, s.mode) {
			continue // inactive in this mode: it stays due and its running actions go on
		}
		active = append(active, e)
	}
	s.decided = active
	for _, e := range active {
		a := Core.Agent.Get(s, e)
		a.due = false
		fn := uint32(a.policy)
		c := s.newCtx(e, Intent{Agent: e}, fn, 0)
		c.Input = s.input
		n := len(s.intents)
		t0 := s.clock()
		s.intents = s.reg.fns[fn].policy(c, s.intents)
		s.fnTimes[fn] += time.Duration(s.clock() - t0)
		for i := n; i < len(s.intents); i++ {
			if s.intents[i].Agent.IsZero() {
				s.intents[i].Agent = e
			}
		}
	}
}

// Tick returns the number of ticks run.
func (s *Engine) Tick() uint64 { return s.tick }

// Mode returns the current mode.
func (s *Engine) Mode() ModeID { return s.mode }

// Space returns this engine's space instance, or nil.
func (s *Engine) Space() Space { return s.space }

// Reload swaps in changed definitions between ticks; running actions keep the ones they started with.
func (s *Engine) Reload(data fs.FS) error {
	if err := s.load(data); err != nil {
		return err
	}
	s.rebuildTriggerIndex()
	return nil
}

// SetMode queues a mode change; entities scoped to the old mode are despawned.
func SetMode(s *Engine, m ModeID) { s.queue(command{kind: cmdSetMode, idx: uint32(m)}) }

// Scope queues tying an entity to a mode, so it is despawned when that mode ends.
func Scope(s *Engine, e Entity, m ModeID) { s.queue(command{kind: cmdScope, idx: uint32(m), e: e}) }

// Scoped ties an entity to the mode it is despawned with.
type Scoped struct{ mode ModeID }

// Mode returns the mode the entity is despawned with.
func (sc *Scoped) Mode() ModeID { return sc.mode }

// Spawned records the template that made an entity.
type Spawned struct{ template Ref[TemplateDef] }

// Template returns the template that made the entity.
func (sp *Spawned) Template() Ref[TemplateDef] { return sp.template }

// Hash returns a hash of the whole state, for checking determinism.
func (s *Engine) Hash() uint64 {
	h := statehash.New()
	w := h.Uint64
	w(s.tick)
	w(uint64(s.mode))
	w(s.nextBorn)
	s.rng.WriteStates(h)
	for ti, st := range s.tables {
		w(uint64(ti))
		q := ecs.NewUnsafeFilter(s.world, st.arkID()).Query()
		for q.Next() {
			e := q.Entity()
			w(uint64(e.ID())<<32 | uint64(e.Gen()))
			if s.reg.tables[ti].rel {
				t := q.GetRelation(st.arkID())
				w(uint64(t.ID())<<32 | uint64(t.Gen()))
			}
			h.Value(reflect.NewAt(st.typ(), q.Get(st.arkID())).Elem())
		}
	}
	for id := range s.acts {
		a := &s.acts[id]
		if !a.live {
			continue
		}
		w(uint64(id))
		w(uint64(a.ref.id))
		w(uint64(a.phase))
		w(a.start)
		w(a.end)
		w(a.own)
		h.Value(reflect.ValueOf(&a.intent).Elem())
		h.Value(reflect.ValueOf(&a.world).Elem())
		h.Value(reflect.ValueOf(&a.marks).Elem())
	}
	w(uint64(len(s.cmds)))
	w(uint64(len(s.evFront) + len(s.evBack)))
	return h.Sum()
}

// SpaceHash returns the space instance's own state hash, a heavier debug check kept out of Hash; false if the space has no Hasher.
func (s *Engine) SpaceHash() (uint64, bool) {
	h, ok := s.space.(Hasher)
	if !ok {
		return 0, false
	}
	return h.Hash(), true
}

const saveFormat = 2

type saveFile struct {
	Format        int
	Seed          uint64
	Tick          uint64
	Mode          string
	Pool          ecs.EntityDump
	Reserve       []ecs.Entity
	ReserveTarget int
	Born          []uint64
	NextBorn      uint64
	Rand          map[string][]byte
	Shapes        map[string]string
	Entities      []saveEntity
	Owned         [][]ecs.Entity // each owner's resources in Resources order, the owner first
	Actions       []saveAction
	Free          []uint32
	Wheel         [][][2]uint32
	Every         []uint32
	Events        []saveEvent
	Cmds          []saveCmd
	Inputs        []Input
	Space         []byte
}

type saveEntity struct {
	E ecs.Entity
	C []saveComp
}

type saveComp struct {
	T  string
	To *ecs.Entity `json:",omitempty"`
	V  any
}

type saveAction struct {
	Live    bool
	InEvery bool
	Gen     uint32
	Agent   ecs.Entity
	Action  string
	Intent  any
	Phase   uint8
	Start   uint64
	End     uint64
	Own     uint64
	World   []ecs.Entity
	Marks   []ecs.Entity
}

type saveEvent struct {
	T string
	V any
}

type saveCmd struct {
	Kind  cmdKind
	Name  string `json:",omitempty"`
	E, E2 ecs.Entity
	At    Point
	V     any `json:",omitempty"`
}

// Save writes a snapshot and the input of the most recent ticks the simulation keeps.
func (s *Engine) Save(w io.Writer) error {
	f := saveFile{
		Format: saveFormat, Seed: s.seed, Tick: s.tick, Mode: s.modeName(s.mode),
		Pool: s.world.Unsafe().DumpEntities(), Reserve: s.reserve, ReserveTarget: s.reserveTarget,
		Born: s.born, NextBorn: s.nextBorn, Rand: s.rng.Save(), Shapes: map[string]string{},
		Free: s.free, Every: s.every.AppendLive(nil), Inputs: s.recorded(),
	}
	for i, t := range s.reg.tables {
		f.Shapes[t.name] = shapeOf(s.tables[i].typ(), map[reflect.Type]bool{})
	}
	u := s.world.Unsafe()
	var tables []int
	for _, idx := range f.Pool.Alive {
		e := f.Pool.Entities[idx]
		ids := u.IDs(e)
		tables = tables[:0]
		for i := range ids.Len() {
			tables = append(tables, int(s.arkTable[ids.Get(i).Index()]))
		}
		slices.Sort(tables)
		se := saveEntity{E: e}
		for _, ti := range tables {
			st := s.tables[ti]
			c := saveComp{T: s.reg.tables[ti].name}
			if s.reg.tables[ti].rel {
				to := st.target(e)
				c.To = &to
			}
			v, err := s.encodeValue(reflect.NewAt(st.typ(), st.ptr(e)).Elem())
			if err != nil {
				return fmt.Errorf("engine: saving %s: %w", c.T, err)
			}
			c.V = v
			se.C = append(se.C, c)
		}
		f.Entities = append(f.Entities, se)
		if list := s.owned.Of(e); len(list) > 0 {
			f.Owned = append(f.Owned, append([]ecs.Entity{e}, list...))
		}
	}
	for i := range s.acts {
		a := &s.acts[i]
		sa := saveAction{Live: a.live, InEvery: a.inEvery, Gen: a.gen}
		if a.live {
			intent, err := s.encodeValue(reflect.ValueOf(&a.intent).Elem())
			if err != nil {
				return err
			}
			sa.Agent, sa.Action, sa.Intent = a.agent.id, s.defs[kindAction].name(a.ref.id), intent
			sa.Phase, sa.Start, sa.End, sa.Own = a.phase, a.start, a.end, a.own
			for _, e := range a.world[:a.nworld] {
				sa.World = append(sa.World, e.id)
			}
			for _, e := range a.marks {
				sa.Marks = append(sa.Marks, e.id)
			}
		}
		f.Actions = append(f.Actions, sa)
	}
	for i := range wheel.Size {
		var b [][2]uint32
		for _, we := range s.wheel.Bucket(i) {
			b = append(b, [2]uint32{we.ID, we.Gen})
		}
		f.Wheel = append(f.Wheel, b)
	}
	for i := len(s.evFront) - 1; i >= 0; i-- {
		if err := s.saveEvent(&f, s.evFront[i]); err != nil {
			return err
		}
	}
	for _, ev := range s.evBack {
		if err := s.saveEvent(&f, ev); err != nil {
			return err
		}
	}
	for _, c := range s.cmds {
		sc, err := s.saveCmd(c)
		if err != nil {
			return err
		}
		f.Cmds = append(f.Cmds, sc)
	}
	if s.space != nil {
		b, err := s.space.Snapshot()
		if err != nil {
			return fmt.Errorf("engine: saving the space: %w", err)
		}
		f.Space = b
	}
	return json.NewEncoder(w).Encode(&f)
}

func (s *Engine) saveEvent(f *saveFile, ev evRef) error {
	q := s.evqs[ev.typ]
	v, err := s.encodeValue(reflect.NewAt(q.typ(), q.pending(ev.idx)).Elem())
	f.Events = append(f.Events, saveEvent{T: s.reg.events[ev.typ].name, V: v})
	return err
}

func (s *Engine) saveCmd(c command) (saveCmd, error) {
	sc := saveCmd{Kind: c.kind, E: c.e.id, E2: c.e2.id, At: c.at}
	switch c.kind {
	case cmdSpawn:
		sc.Name = s.defs[kindTemplate].name(c.idx)
	case cmdAddTrigger, cmdRemoveTrigger:
		sc.Name = s.defs[kindTrigger].name(c.idx)
	case cmdInterrupt, cmdStart:
		sc.Name = s.defs[kindAction].name(c.idx)
	case cmdSetMode, cmdScope:
		sc.Name = s.modeName(ModeID(c.idx))
	case cmdAdd:
		sc.Name = s.reg.tables[c.table].name
		st := s.tables[c.table]
		v, err := s.encodeValue(reflect.NewAt(st.typ(), st.addValue(c.idx)).Elem())
		if err != nil {
			return sc, err
		}
		sc.V = v
	default:
		sc.Name = s.reg.tables[c.table].name
	}
	return sc, nil
}

func (s *Engine) modeName(m ModeID) string {
	if int(m) < len(s.reg.modes) {
		return s.reg.modes[m]
	}
	return ""
}

func (s *Engine) modeByName(name string) (ModeID, error) {
	if name == "" && len(s.reg.modes) == 0 {
		return 0, nil
	}
	m := slices.Index(s.reg.modes, name)
	if m < 0 {
		return 0, fmt.Errorf("engine: unknown mode %q in save", name)
	}
	return ModeID(m), nil
}

// Resume decodes the data files and restores a save made by Save.
func Resume(r *Registry, data fs.FS, save io.Reader, opts ...LoadOption) (*Engine, error) {
	var f saveFile
	dec := json.NewDecoder(save)
	dec.UseNumber()
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("engine: reading save: %w", err)
	}
	if f.Format != saveFormat {
		return nil, fmt.Errorf("engine: save format %d is not supported, want %d", f.Format, saveFormat)
	}
	s, err := newEngine(r, f.Seed, opts)
	if err != nil {
		return nil, err
	}
	if err := s.load(data); err != nil {
		return nil, err
	}
	if err := s.restore(&f); err != nil {
		return nil, err
	}
	if s.space != nil {
		if err := s.space.Restore(f.Space); err != nil {
			return nil, fmt.Errorf("engine: restoring the space: %w", err)
		}
	}
	if err := s.bindSpace(); err != nil {
		return nil, err
	}
	s.markQueries()
	return s, nil
}

func (s *Engine) restore(f *saveFile) error {
	var err error
	if s.mode, err = s.modeByName(f.Mode); err != nil {
		return err
	}
	for name, shape := range f.Shapes {
		ti, ok := s.reg.tableByName[name]
		if !ok {
			return fmt.Errorf("engine: component %q in the save is no longer registered", name)
		}
		if shapeOf(s.tables[ti].typ(), map[reflect.Type]bool{}) != shape {
			return fmt.Errorf("engine: component %q changed shape since the save was made and needs a migration", name)
		}
	}
	s.tick, s.reserveTarget, s.born, s.nextBorn = f.Tick, f.ReserveTarget, f.Born, f.NextBorn
	u := s.world.Unsafe()
	u.LoadEntities(&f.Pool)
	s.reserve = f.Reserve
	if err := s.rng.Restore(f.Rand); err != nil {
		return err
	}
	var ids []ecs.ID
	var rels []ecs.Relation
	for _, se := range f.Entities {
		ids, rels = ids[:0], rels[:0]
		for _, c := range se.C {
			id := s.tables[s.reg.tableByName[c.T]].arkID()
			ids = append(ids, id)
			if c.To != nil {
				rels = append(rels, ecs.RelID(id, *c.To))
			}
		}
		if len(ids) == 0 {
			continue
		}
		u.AddRel(se.E, ids, rels...)
		for _, c := range se.C {
			st := s.tables[s.reg.tableByName[c.T]]
			if err := s.decodeValue(reflect.NewAt(st.typ(), st.ptr(se.E)).Elem(), c.V); err != nil {
				return fmt.Errorf("engine: restoring %s: %w", c.T, err)
			}
		}
	}
	if f.Owned == nil { // a save from before the order was stored: rebuild it in relation-table order
		q := ecs.NewFilter1[ResourceOf](s.world).Query()
		for q.Next() {
			if owner := q.GetRelation(0); s.world.Alive(owner) {
				s.owned.Add(owner, q.Entity())
			}
		}
	}
	for _, list := range f.Owned {
		if len(list) == 0 {
			continue
		}
		for _, r := range list[1:] {
			if s.world.Alive(r) && s.tables[coreResourceOf].target(r) == list[0] {
				s.owned.Add(list[0], r)
			}
		}
	}
	actions := s.defs[kindAction].(*defTable[ActionDef])
	s.acts = make([]actInst, len(f.Actions))
	for i, sa := range f.Actions {
		a := &s.acts[i]
		a.live, a.inEvery, a.gen = sa.Live, sa.InEvery, sa.Gen
		if !sa.Live {
			continue
		}
		id, ok := actions.byName[sa.Action]
		if !ok || actions.items[id] == nil {
			return fmt.Errorf("engine: running action %q is no longer defined", sa.Action)
		}
		a.ref, a.def = Ref[ActionDef]{kind: kindAction, id: id}, actions.items[id]
		if int(sa.Phase) >= len(a.def.Phases) {
			return fmt.Errorf("engine: running action %q no longer has phase %d", sa.Action, sa.Phase)
		}
		if err := s.decodeValue(reflect.ValueOf(&a.intent).Elem(), sa.Intent); err != nil {
			return err
		}
		a.agent, a.phase, a.start, a.end, a.own = Entity{sa.Agent}, sa.Phase, sa.Start, sa.End, sa.Own
		a.nworld = uint8(len(sa.World))
		for j, e := range sa.World {
			a.world[j] = Entity{e}
		}
		for _, e := range sa.Marks {
			a.marks = append(a.marks, Entity{e})
		}
		s.addTargeting(uint32(i))
	}
	s.free = f.Free
	s.every.Set(f.Every)
	for i, id := range f.Every {
		if int(id) >= len(s.acts) {
			return fmt.Errorf("engine: save lists action %d in phases with every effects, but has %d actions", id, len(s.acts))
		}
		s.acts[id].everyIdx = uint32(i)
	}
	for b, bucket := range f.Wheel {
		for _, we := range bucket {
			s.wheel.Add(uint64(b), wheel.Entry{ID: we[0], Gen: we[1]})
		}
	}
	for _, ev := range f.Events {
		t, ok := s.reg.eventByName[ev.T]
		if !ok {
			return fmt.Errorf("engine: event %q in the save is no longer registered", ev.T)
		}
		q := s.evqs[t]
		idx, p := q.pushPending()
		if err := s.decodeValue(reflect.NewAt(q.typ(), p).Elem(), ev.V); err != nil {
			return err
		}
		s.evBack = append(s.evBack, evRef{t, idx})
	}
	for _, sc := range f.Cmds {
		if err := s.restoreCmd(sc); err != nil {
			return err
		}
	}
	for _, in := range f.Inputs {
		if len(in.Actions) > MaxInputActions {
			return errTooManyInputs
		}
		s.record(in)
	}
	s.rebuildTriggerIndex()
	return nil
}

func (s *Engine) restoreCmd(sc saveCmd) error {
	c := command{kind: sc.Kind, e: Entity{sc.E}, e2: Entity{sc.E2}, at: sc.At}
	defID := func(kind uint16) error {
		id, ok := s.defs[kind].id(sc.Name)
		if !ok {
			return fmt.Errorf("engine: %s %q in the save is no longer defined", s.reg.kinds[kind].name, sc.Name)
		}
		c.table, c.idx = kind, id
		return nil
	}
	var err error
	switch sc.Kind {
	case cmdSpawn:
		err = defID(kindTemplate)
	case cmdAddTrigger, cmdRemoveTrigger:
		err = defID(kindTrigger)
	case cmdInterrupt, cmdStart:
		err = defID(kindAction)
	case cmdSetMode, cmdScope:
		var m ModeID
		m, err = s.modeByName(sc.Name)
		c.idx = uint32(m)
	default:
		ti, ok := s.reg.tableByName[sc.Name]
		if !ok {
			return fmt.Errorf("engine: component %q in the save is no longer registered", sc.Name)
		}
		c.table = ti
		if sc.Kind == cmdAdd {
			st := s.tables[ti]
			c.idx = st.pushAdd()
			if c.idx == 0 {
				s.dirty = append(s.dirty, ti)
			}
			err = s.decodeValue(reflect.NewAt(st.typ(), st.addValue(c.idx)).Elem(), sc.V)
		}
	}
	s.queue(c)
	return err
}

var (
	entityType  = reflect.TypeFor[Entity]()
	refLikeType = reflect.TypeFor[refLike]()
	fnRefTypes  = []reflect.Type{reflect.TypeFor[CheckRef](), reflect.TypeFor[ClaimRef](), reflect.TypeFor[EffectRef](), reflect.TypeFor[EventRef](), reflect.TypeFor[ScopeRef]()}
)

// exposed returns an addressable value whose unexported fields can be read and set.
func exposed(v reflect.Value) reflect.Value {
	return reflect.NewAt(v.Type(), unsafe.Pointer(v.UnsafeAddr())).Elem()
}

func shapeOf(t reflect.Type, seen map[reflect.Type]bool) string {
	switch t.Kind() {
	case reflect.Struct:
		if t == entityType || reflect.PointerTo(t).Implements(refLikeType) || seen[t] {
			return t.String()
		}
		seen[t] = true
		var b strings.Builder
		b.WriteString("{")
		for i := range t.NumField() {
			fmt.Fprintf(&b, "%s %s;", t.Field(i).Name, shapeOf(t.Field(i).Type, seen))
		}
		b.WriteString("}")
		return b.String()
	case reflect.Pointer:
		return "*" + shapeOf(t.Elem(), seen)
	case reflect.Slice:
		return "[]" + shapeOf(t.Elem(), seen)
	case reflect.Array:
		return fmt.Sprintf("[%d]%s", t.Len(), shapeOf(t.Elem(), seen))
	case reflect.Map:
		return "map[" + shapeOf(t.Key(), seen) + "]" + shapeOf(t.Elem(), seen)
	default:
		return t.Kind().String()
	}
}

// saveable returns the error encodeValue would give for some value of type t, or nil.
func saveable(t reflect.Type, seen map[reflect.Type]bool) error {
	if seen[t] || t == entityType || reflect.PointerTo(t).Implements(refLikeType) {
		return nil
	}
	seen[t] = true
	if slices.Contains(fnRefTypes, t) {
		return fmt.Errorf("%s values cannot be saved", t)
	}
	switch t.Kind() {
	case reflect.Bool, reflect.String, reflect.Float32, reflect.Float64,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return nil
	case reflect.Pointer, reflect.Slice, reflect.Array:
		return saveable(t.Elem(), seen)
	case reflect.Struct:
		for i := range t.NumField() {
			if err := saveable(t.Field(i).Type, seen); err != nil {
				return err
			}
		}
		return nil
	}
	return fmt.Errorf("%s values cannot be saved", t)
}

func (s *Engine) encodeValue(v reflect.Value) (any, error) {
	v = exposed(v)
	t := v.Type()
	switch {
	case t == entityType:
		return v.Interface().(Entity).id, nil
	case reflect.PointerTo(t).Implements(refLikeType):
		kind, id := v.Addr().Interface().(refLike).refParts()
		if id == 0 {
			return nil, nil
		}
		return []string{s.reg.kinds[kind].name, s.defs[kind].name(id)}, nil
	case slices.Contains(fnRefTypes, t):
		return nil, fmt.Errorf("%s values cannot be saved", t)
	}
	switch t.Kind() {
	case reflect.Bool:
		return v.Bool(), nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return v.Int(), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return v.Uint(), nil
	case reflect.Float32, reflect.Float64:
		return v.Float(), nil
	case reflect.String:
		return v.String(), nil
	case reflect.Pointer:
		if v.IsNil() {
			return nil, nil
		}
		return s.encodeValue(v.Elem())
	case reflect.Slice, reflect.Array, reflect.Struct:
		if t.Kind() == reflect.Slice && v.IsNil() {
			return nil, nil
		}
		n, at := v.Len, v.Index
		if t.Kind() == reflect.Struct {
			n, at = v.NumField, v.Field
		}
		out := make([]any, 0, n())
		for i := range n() {
			x, err := s.encodeValue(at(i))
			if err != nil {
				return nil, err
			}
			out = append(out, x)
		}
		return out, nil
	}
	return nil, fmt.Errorf("%s values cannot be saved", t)
}

var errBadSave = errors.New("value does not match its type")

func (s *Engine) decodeValue(v reflect.Value, data any) error {
	v = exposed(v)
	t := v.Type()
	switch {
	case t == entityType:
		b, err := json.Marshal(data)
		if err != nil {
			return err
		}
		var e ecs.Entity
		if err := e.UnmarshalJSON(b); err != nil {
			return err
		}
		v.Set(reflect.ValueOf(Entity{e}))
		return nil
	case reflect.PointerTo(t).Implements(refLikeType):
		v.SetZero()
		if data == nil {
			return nil
		}
		parts, _ := data.([]any)
		if len(parts) != 2 {
			return errBadSave
		}
		kindName, _ := parts[0].(string)
		name, _ := parts[1].(string)
		kind, ok := s.reg.kindByName[kindName]
		if !ok {
			return fmt.Errorf("unknown definition kind %q", kindName)
		}
		id, ok := s.defs[kind].id(name)
		if !ok {
			return fmt.Errorf("%s %q is no longer defined", kindName, name)
		}
		v.Addr().Interface().(refLike).setRef(kind, id)
		return nil
	}
	switch t.Kind() {
	case reflect.Bool:
		b, ok := data.(bool)
		if !ok {
			return errBadSave
		}
		v.SetBool(b)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n, ok := data.(json.Number)
		i, err := n.Int64()
		if !ok || err != nil {
			return errBadSave
		}
		v.SetInt(i)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		n, ok := data.(json.Number)
		u, err := strconv.ParseUint(string(n), 10, 64)
		if !ok || err != nil {
			return errBadSave
		}
		v.SetUint(u)
	case reflect.Float32, reflect.Float64:
		n, ok := data.(json.Number)
		x, err := n.Float64()
		if !ok || err != nil {
			return errBadSave
		}
		v.SetFloat(x)
	case reflect.String:
		str, ok := data.(string)
		if !ok {
			return errBadSave
		}
		v.SetString(str)
	case reflect.Pointer:
		v.SetZero()
		if data == nil {
			return nil
		}
		v.Set(reflect.New(t.Elem()))
		return s.decodeValue(v.Elem(), data)
	case reflect.Slice, reflect.Array, reflect.Struct:
		v.SetZero()
		if data == nil && t.Kind() == reflect.Slice {
			return nil
		}
		items, ok := data.([]any)
		if !ok {
			return errBadSave
		}
		at := v.Index
		switch t.Kind() {
		case reflect.Slice:
			v.Set(reflect.MakeSlice(t, len(items), len(items)))
		case reflect.Array:
			if len(items) != t.Len() {
				return errBadSave
			}
		case reflect.Struct:
			if len(items) != t.NumField() {
				return errBadSave
			}
			at = v.Field
		}
		for i, item := range items {
			if err := s.decodeValue(at(i), item); err != nil {
				return err
			}
		}
	default:
		return fmt.Errorf("%s values cannot be restored", t)
	}
	return nil
}
