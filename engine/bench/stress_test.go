package bench

import (
	"math"
	"math/rand/v2"
	"slices"
	"testing"
	"testing/fstest"
	"time"

	"github.com/BemusedVermin/achlydesa-heron/engine"
)

const (
	stressAgents = 500
	stressSize   = 100 // metres per side of the square the agents wander in
	stressWarmup = 600
)

type stressPos struct {
	X float32 `toml:"x"`
	Y float32 `toml:"y"`
}

type stressVel struct {
	X float32 `toml:"x"`
	Y float32 `toml:"y"`
}

type stressPart struct {
	Kind uint8 `toml:"kind"`
}

type stressScore struct {
	V int32 `toml:"v"`
}

type partParams struct {
	Kind uint8 `toml:"kind"`
	All  bool  `toml:"all"`
}

type pushParams struct {
	Speed float32 `toml:"speed"`
}

type stressScene struct {
	pos    engine.Table[stressPos]
	vel    engine.Table[stressVel]
	part   engine.Table[stressPart]
	score  engine.Table[stressScore]
	acts   []engine.Ref[engine.ActionDef]
	walker engine.Ref[engine.TemplateDef]
	agents []engine.Entity
}

// stressCfg varies the scene; the zero value of each field but agents keeps the base scene's.
type stressCfg struct {
	agents  int
	actions string                                                                    // action TOML
	names   []string                                                                  // actions in st.acts order
	policy  func(st *stressScene, c *engine.Ctx, buf []engine.Intent) []engine.Intent // registered as "busy"
	extra   func(r *engine.Registry, st *stressScene) error                           // more registrations
}

// stressSpace is a placeholder space; positions live in the stressPos component.
type stressSpace struct{}

func (stressSpace) At(engine.Entity) (engine.Point, bool)                             { return engine.Point{}, false }
func (stressSpace) Place(engine.Entity, engine.Point)                                 {}
func (stressSpace) Snapshot() ([]byte, error)                                         { return nil, nil }
func (stressSpace) Restore([]byte) error                                              { return nil }
func (stressSpace) Near(_ engine.Point, _ float32, b []engine.Entity) []engine.Entity { return b }
func (stressSpace) CellAt(engine.Point) engine.Cell                                   { return 0 }
func (stressSpace) Center(engine.Cell) engine.Point                                   { return engine.Point{} }
func (stressSpace) Neighbors(_ engine.Cell, buf []engine.Step) []engine.Step          { return buf }
func (stressSpace) Distance(engine.Point, engine.Point) float32                       { return 0 }
func (stressSpace) Visible(engine.Point, engine.Point) bool                           { return true }

// Arms are kind 1, legs kind 2, the head kind 3.
const stressActions = `
[action.swing]
claim = { use = "parts", kind = 1 }

[[action.swing.phase]]
ticks = 6
start = [ { use = "push", speed = 0.5 } ]

[[action.swing.phase]]
ticks = 3
every = [ { use = "tally" } ]

[[action.swing.phase]]
ticks = 8

[action.guard]
claim = { use = "parts", kind = 1, all = true }

[[action.guard.phase]]
ticks = 20
every = [ { use = "tally" } ]

[action.kick]
claim = { use = "parts", kind = 2 }

[[action.kick.phase]]
ticks = 5

[[action.kick.phase]]
ticks = 0
start = [ { use = "push", speed = 2.0 } ]

[[action.kick.phase]]
ticks = 7

[action.dash]
claim = { use = "parts", kind = 2, all = true }

[[action.dash.phase]]
ticks = 30
start = [ { use = "push", speed = 4.0 } ]
end = [ { use = "push", speed = 1.0 } ]

[action.look]
claim = { use = "parts", kind = 3 }

[[action.look.phase]]
ticks = 12
end = [ { use = "tally" } ]
`

const stressTemplates = `
[template.walker]
policy = "busy"
pos = { x = 0.0, y = 0.0 }
vel = { x = 1.0, y = 0.0 }
score = { v = 0 }

[[template.walker.child]]
template = "arm"
relate = "resource_of"

[[template.walker.child]]
template = "arm"
relate = "resource_of"

[[template.walker.child]]
template = "leg"
relate = "resource_of"

[[template.walker.child]]
template = "leg"
relate = "resource_of"

[[template.walker.child]]
template = "head"
relate = "resource_of"

[template.arm]
part = { kind = 1 }

[template.leg]
part = { kind = 2 }

[template.head]
part = { kind = 3 }
`

func newStress(tb testing.TB, seed uint64) *engine.Engine {
	tb.Helper()
	s, _ := newStressScene(tb, seed, stressCfg{agents: stressAgents})
	return s
}

func newStressScene(tb testing.TB, seed uint64, cfg stressCfg) (*engine.Engine, *stressScene) {
	tb.Helper()
	if cfg.actions == "" {
		cfg.actions, cfg.names = stressActions, []string{"swing", "guard", "kick", "dash", "look"}
	}
	st := &stressScene{}
	var r engine.Registry
	if err := engine.UseSpace(&r, func() engine.Space { return stressSpace{} }); err != nil {
		tb.Fatal(err)
	}
	var err error
	if st.pos, err = engine.Component[stressPos](&r, "pos"); err != nil {
		tb.Fatal(err)
	}
	if st.vel, err = engine.Component[stressVel](&r, "vel"); err != nil {
		tb.Fatal(err)
	}
	if st.part, err = engine.Component[stressPart](&r, "part"); err != nil {
		tb.Fatal(err)
	}
	if st.score, err = engine.Component[stressScore](&r, "score"); err != nil {
		tb.Fatal(err)
	}
	// Claims one free part of the kind, or every part of it; a busy part makes the claim conflict.
	err = engine.Claim(&r, "parts", func(c *engine.Ctx, p partParams, cl *engine.Claims) {
		var busy engine.Entity
		for e := range engine.Resources(c.Engine, c.Agent) {
			pt := st.part.Get(c.Engine, e)
			if pt == nil || pt.Kind != p.Kind {
				continue
			}
			if p.All {
				cl.Own = append(cl.Own, e)
			} else if engine.Free(c.Engine, e) {
				cl.Own = append(cl.Own, e)
				return
			} else {
				busy = e
			}
		}
		if len(cl.Own) == 0 && !busy.IsZero() {
			cl.Own = append(cl.Own, busy)
		}
	})
	if err != nil {
		tb.Fatal(err)
	}
	err = engine.Effect(&r, "push", func(c *engine.Ctx, p pushParams) {
		v := st.vel.Get(c.Engine, c.Agent)
		a := c.Rand.Float64() * 2 * math.Pi
		v.X, v.Y = p.Speed*float32(math.Cos(a)), p.Speed*float32(math.Sin(a))
	})
	if err != nil {
		tb.Fatal(err)
	}
	if err := engine.Effect(&r, "tally", func(c *engine.Ctx, _ struct{}) { st.score.Get(c.Engine, c.Agent).V++ }); err != nil {
		tb.Fatal(err)
	}
	policy := func(c *engine.Ctx, buf []engine.Intent) []engine.Intent {
		for range 3 {
			buf = append(buf, engine.Intent{Action: st.acts[c.Rand.IntN(len(st.acts))]})
		}
		return buf
	}
	if cfg.policy != nil {
		policy = func(c *engine.Ctx, buf []engine.Intent) []engine.Intent { return cfg.policy(st, c, buf) }
	}
	if err := engine.Policy(&r, "busy", policy); err != nil {
		tb.Fatal(err)
	}
	err = engine.System(&r, "move", engine.Begin, nil, func(s *engine.Engine, rng *rand.Rand) {
		for _, row := range engine.Query2(s, st.pos, st.vel) {
			p, v := row.A, row.B
			if rng.IntN(64) == 0 {
				v.X, v.Y = -v.Y, v.X
			}
			p.X += v.X / 60
			p.Y += v.Y / 60
			if p.X < 0 || p.X > stressSize {
				v.X = -v.X
			}
			if p.Y < 0 || p.Y > stressSize {
				v.Y = -v.Y
			}
		}
	})
	if err != nil {
		tb.Fatal(err)
	}
	if cfg.extra != nil {
		if err := cfg.extra(&r, st); err != nil {
			tb.Fatal(err)
		}
	}

	s, err := engine.Load(&r, fstest.MapFS{
		"actions.toml":   {Data: []byte(cfg.actions)},
		"templates.toml": {Data: []byte(stressTemplates)},
	}, seed)
	if err != nil {
		tb.Fatal(err)
	}
	for _, name := range cfg.names {
		a, ok := engine.Lookup[engine.ActionDef](s, name)
		if !ok {
			tb.Fatalf("no action %q", name)
		}
		st.acts = append(st.acts, a)
	}
	st.walker, _ = engine.Lookup[engine.TemplateDef](s, "walker")
	setup := rand.New(rand.NewPCG(seed, 1))
	for range cfg.agents {
		e, err := st.spawn(s, stressPos{X: setup.Float32() * stressSize, Y: setup.Float32() * stressSize})
		if err != nil {
			tb.Fatal(err)
		}
		st.agents = append(st.agents, e)
	}
	return s, st
}

func (st *stressScene) spawn(s *engine.Engine, p stressPos) (engine.Entity, error) {
	e, err := engine.Spawn(s, st.walker, engine.Point{X: p.X, Y: p.Y})
	if err != nil {
		return e, err
	}
	return e, st.pos.Add(s, e, p)
}

func stepN(tb testing.TB, s *engine.Engine, n int) {
	tb.Helper()
	for range n {
		if err := s.Step(engine.Input{}); err != nil {
			tb.Fatal(err)
		}
	}
}

// stressMinTicks ticks always run so percentiles are well defined; ticks past b.N run with the timer stopped.
const stressMinTicks = 2000

// BenchmarkStress reports the tick-time distribution and effective frequency (target: 8 ms per tick, report-only).
func BenchmarkStress(b *testing.B) {
	s := newStress(b, 1)
	stepN(b, s, stressWarmup)
	n := max(b.N, stressMinTicks)
	durs := make([]time.Duration, n)
	timings := s.SystemTimings(nil)
	sums := make([]time.Duration, len(timings))
	b.ReportAllocs()
	b.ResetTimer()
	for i := range n {
		if i == b.N {
			b.StopTimer()
		}
		t0 := stressNow()
		if err := s.Step(engine.Input{}); err != nil {
			b.Fatal(err)
		}
		durs[i] = time.Duration(stressNow() - t0)
		timings = s.SystemTimings(timings[:0])
		for j, t := range timings {
			sums[j] += t.Time
		}
	}
	b.StopTimer()
	for i, t := range timings {
		b.ReportMetric(float64(sums[i].Nanoseconds())/float64(n), t.Name+"-ns/tick")
	}
	reportDist(b, "", durs)
}

// reportDist reports tick-time percentiles and effective frequency, sorting durs in place.
func reportDist(b *testing.B, prefix string, durs []time.Duration) {
	n := len(durs)
	if n == 0 {
		return
	}
	var total time.Duration
	var sumF, sumF2 float64
	for _, d := range durs {
		total += d
		f := 1 / max(d, 1).Seconds()
		sumF += f
		sumF2 += f * f
	}
	slices.Sort(durs)
	pct := func(p float64) float64 {
		return float64(durs[int(math.Ceil(p*float64(n)))-1].Nanoseconds())
	}
	b.ReportMetric(pct(0.50), prefix+"p50-tick-ns")
	b.ReportMetric(pct(0.90), prefix+"p90-tick-ns")
	b.ReportMetric(pct(0.99), prefix+"p99-tick-ns")
	b.ReportMetric(pct(0.999), prefix+"p99.9-tick-ns")
	b.ReportMetric(float64(durs[n-1].Nanoseconds()), prefix+"max-tick-ns")

	meanF := sumF / float64(n)
	b.ReportMetric(float64(n)/total.Seconds(), prefix+"mean-eff-Hz")
	b.ReportMetric(math.Sqrt(max(sumF2/float64(n)-meanF*meanF, 0)), prefix+"sd-eff-Hz")
	b.ReportMetric(1/max(durs[n-1], 1).Seconds(), prefix+"min-eff-Hz")
}

func TestStressNoAllocPerTick(t *testing.T) {
	s := newStress(t, 1)
	stepN(t, s, stressWarmup)
	var err error
	allocs := testing.AllocsPerRun(200, func() { err = s.Step(engine.Input{}) })
	if err != nil {
		t.Fatal(err)
	}
	if allocs != 0 {
		t.Fatalf("%v allocations per tick in steady state, want 0", allocs)
	}
}

func TestInputRecordingNoAllocBeforeWrap(t *testing.T) {
	s := newStress(t, 1)
	stepN(t, s, stressWarmup)
	in := engine.Input{Actions: make([]engine.InputAction, engine.MaxInputActions)}
	var err error
	allocs := testing.AllocsPerRun(200, func() { err = s.Step(in) })
	if err != nil {
		t.Fatal(err)
	}
	if allocs != 0 || s.Tick() >= 3600 {
		t.Fatalf("%v allocations per tick recording input at tick %d, want 0 before the ring wraps", allocs, s.Tick())
	}
	if err := s.Step(engine.Input{Actions: make([]engine.InputAction, engine.MaxInputActions+1)}); err == nil {
		t.Fatal("an input over MaxInputActions was accepted")
	}
}

func TestStressDeterminism(t *testing.T) {
	run := func(seed uint64) uint64 {
		s := newStress(t, seed)
		stepN(t, s, 10_000)
		return s.Hash()
	}
	a := run(1)
	if b := run(1); a != b {
		t.Fatalf("same seed gave hashes %x and %x after 10,000 ticks", a, b)
	}
	if c := run(2); a == c {
		t.Fatal("different seeds gave the same hash after 10,000 ticks")
	}
}
