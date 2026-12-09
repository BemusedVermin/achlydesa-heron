package hexspace

import (
	"bytes"
	"math"
	"math/rand/v2"
	"slices"
	"testing"
	"testing/fstest"
	"time"

	"github.com/BemusedVermin/achlydesa-heron/engine"
	"github.com/BemusedVermin/achlydesa-heron/engine/actions"
	"github.com/BemusedVermin/achlydesa-heron/engine/content"
	"github.com/BemusedVermin/achlydesa-heron/engine/core"
	"github.com/BemusedVermin/achlydesa-heron/engine/rules"
	"github.com/BemusedVermin/achlydesa-heron/engine/templates"
	"github.com/BemusedVermin/achlydesa-heron/physics/geometry"
)

const (
	wanderBodies = 500
	wanderArena  = 40
	wanderWarmup = 600
	wanderMin    = 2000
	solidEvery   = 5 // in a scene with solid bodies, every fifth body is solid
)

const wanderData = `
[terrain.floor]

[terrain.rock]
solid = true

[template.wanderer]
policy  = "wander"
body    = { radius = 0.3 }
heading = {}
speed   = 1.4

[template.solid_wanderer]
policy  = "wander"
body    = { radius = 0.3 }
solid   = {}
heading = {}
speed   = 1.4
`

type wanderScene struct {
	h           Handles
	sp          *Space
	s           *engine.Engine
	floor, rock core.Reference[Terrain]
	bodies      []core.Entity
	solid       bool // every solidEvery-th body is solid
}

func wanderOpen(q, r int32) bool {
	h := uint32(q)*0x9E3779B1 ^ uint32(r)*0x85EBCA77
	h ^= h >> 15
	return hexDistance(q, r) <= wanderArena && h%11 != 0
}

func wanderGenerate(defs *content.Definitions, layer, cq, cr int32, cells []core.Reference[Terrain]) {
	floor, _ := content.Lookup[Terrain](defs, "floor")
	rock, _ := content.Lookup[Terrain](defs, "rock")
	for i := range cells {
		n := testConfig.ChunkSize
		q, r := cq*n+int32(i)%n, cr*n+int32(i)/n
		cells[i] = rock
		if layer == 0 && wanderOpen(q, r) {
			cells[i] = floor
		}
	}
}

func (w *wanderScene) register(tb testing.TB) *engine.Registry {
	tb.Helper()
	r := &engine.Registry{}
	var err error
	if w.h, err = Register(r, testConfig, wanderGenerate); err != nil {
		tb.Fatal(err)
	}
	err = rules.Policy(r.Rules(), "wander", func(c *rules.Context, buf []actions.Intent) ([]actions.Intent, error) {
		wanderHeading(c, w.h)
		return buf, nil
	})
	if err != nil {
		tb.Fatal(err)
	}
	return r
}

// wanderHeading turns the agent to a random direction when it stands still and now and then otherwise, and returns the heading it will have; false if it has none.
func wanderHeading(c *rules.Context, h Handles) (Heading, bool) {
	heading := h.Heading.Get(c.World, c.Agent)
	if heading == nil {
		return Heading{}, false
	}
	next := *heading
	if (next.X == 0 && next.Y == 0) || c.Rand.IntN(120) == 0 {
		a := c.Rand.Float64() * 2 * math.Pi
		next = Heading{X: float32(math.Cos(a)), Y: float32(math.Sin(a))}
		*heading = next
	}
	return next, true
}

func (w *wanderScene) lookup(tb testing.TB) {
	tb.Helper()
	var ok1, ok2 bool
	w.floor, ok1 = content.Lookup[Terrain](w.s.Content, "floor")
	w.rock, ok2 = content.Lookup[Terrain](w.s.Content, "rock")
	if !ok1 || !ok2 {
		tb.Fatal("terrain missing")
	}
	var ok bool
	if w.sp, ok = From(w.s.Modules); !ok {
		tb.Fatal("the engine's space is not a hexspace")
	}
}

func wanderFS() fstest.MapFS { return fstest.MapFS{"wander.toml": {Data: []byte(wanderData)}} }

func newWander(tb testing.TB, seed uint64) *wanderScene { return newWanderWith(tb, seed, false) }

func newWanderWith(tb testing.TB, seed uint64, solid bool) *wanderScene {
	tb.Helper()
	w := &wanderScene{solid: solid}
	return w.load(tb, w.register(tb), seed)
}

// load builds an engine from r, which w registered, and spawns the wanderers.
func (w *wanderScene) load(tb testing.TB, r *engine.Registry, seed uint64) *wanderScene {
	tb.Helper()
	v := &wanderScene{h: w.h, solid: w.solid}
	var err error
	if v.s, err = engine.Load(r, wanderFS(), seed); err != nil {
		tb.Fatal(err)
	}
	v.lookup(tb)
	tmpl, ok1 := content.Lookup[templates.TemplateDefinition](v.s.Content, "wanderer")
	solidTmpl, ok2 := content.Lookup[templates.TemplateDefinition](v.s.Content, "solid_wanderer")
	if !ok1 || !ok2 {
		tb.Fatal("no wanderer template")
	}
	setup := rand.New(rand.NewPCG(seed, 1))
	for len(v.bodies) < wanderBodies {
		q, r := setup.Int32N(2*wanderArena+1)-wanderArena, setup.Int32N(2*wanderArena+1)-wanderArena
		if !wanderOpen(q, r) {
			continue
		}
		x, y := v.sp.CellCenter(q, r)
		t := tmpl
		if v.solid && len(v.bodies)%solidEvery == 0 {
			t = solidTmpl
		}
		e, err := spawnPlaced(v.s, v.sp, t, geometry.Point{X: x, Y: y})
		if err != nil {
			tb.Fatal(err)
		}
		v.bodies = append(v.bodies, e)
	}
	return v
}

func (w *wanderScene) hashes(tb testing.TB) [2]uint64 {
	tb.Helper()
	return [2]uint64{w.s.Hash(), w.sp.Hash()}
}

func (w *wanderScene) step(tb testing.TB, n int) {
	tb.Helper()
	for range n {
		if err := w.s.Step(); err != nil {
			tb.Fatal(err)
		}
	}
}

func (w *wanderScene) checkClear(tb testing.TB) {
	tb.Helper()
	for _, e := range w.bodies {
		p, b := w.sp.Position.Get(w.s.World, e), w.sp.Body.Get(w.s.World, e)
		if p == nil || b == nil {
			tb.Fatalf("body %v lost its position or body", e)
		}
		pt := p.Point()
		if w.sp.blocked(pt.X, pt.Y, layerOf(pt.Z), b.Radius()-1e-4) {
			tb.Fatalf("body at %+v overlaps solid terrain", pt)
		}
	}
}

func TestWanderDeterminism(t *testing.T) {
	for _, solid := range []bool{false, true} {
		testWanderDeterminism(t, solid)
	}
}

func testWanderDeterminism(t *testing.T, solid bool) {
	run := func(seed uint64) uint64 {
		w := newWanderWith(t, seed, solid)
		w.step(t, 10_000)
		w.checkClear(t)
		var indexed int
		for _, e := range w.bodies {
			if _, ok := w.sp.At(e); ok {
				indexed++
			}
		}
		if indexed != wanderBodies {
			t.Fatalf("%d of %d bodies are indexed", indexed, wanderBodies)
		}
		return w.s.Hash()
	}
	a := run(1)
	if b := run(1); a != b {
		t.Fatalf("same seed gave hashes %x and %x after 10,000 ticks", a, b)
	}
	if c := run(2); a == c {
		t.Fatal("different seeds gave the same hash after 10,000 ticks")
	}
}

func TestWanderNoAllocPerTick(t *testing.T) {
	for _, solid := range []bool{false, true} {
		w := newWanderWith(t, 1, solid)
		w.step(t, wanderWarmup)
		var err error
		allocs := testing.AllocsPerRun(200, func() { err = w.s.Step() })
		if err != nil {
			t.Fatal(err)
		}
		if allocs != 0 {
			t.Fatalf("solid %v: %v allocations per tick in steady state, want 0", solid, allocs)
		}
	}
}

func TestWanderSaveResume(t *testing.T) {
	for _, solid := range []bool{false, true} {
		testWanderSaveResume(t, solid)
	}
}

func testWanderSaveResume(t *testing.T, solid bool) {
	w := newWanderWith(t, 3, solid)
	w.step(t, 300)
	var save bytes.Buffer
	if err := w.s.Save(&save); err != nil {
		t.Fatal(err)
	}
	saved := w.hashes(t)
	w.step(t, 300)

	v := &wanderScene{solid: solid}
	r := v.register(t)
	var err error
	if v.s, err = engine.Resume(r, wanderFS(), &save); err != nil {
		t.Fatal(err)
	}
	v.lookup(t)
	if got := v.hashes(t); got != saved {
		t.Fatalf("resumed hashes %x, saved %x", got, saved)
	}
	near := v.sp.Near(geometry.Point{}, 1000, nil)
	if len(near) != wanderBodies {
		t.Fatalf("after Resume Near finds %d bodies, want %d", len(near), wanderBodies)
	}
	v.step(t, 300)
	if a, b := w.hashes(t), v.hashes(t); a != b {
		t.Fatalf("resumed run hashes %x, uninterrupted run %x", b, a)
	}
}

// TestTwoEnginesIndependent runs two engines from one Registry interleaved, each matching a run of its own.
func TestTwoEnginesIndependent(t *testing.T) {
	solo := func(seed uint64) [2]uint64 {
		w := newWander(t, seed)
		w.step(t, 500)
		return w.hashes(t)
	}
	want1, want2 := solo(1), solo(2)
	base := &wanderScene{}
	r := base.register(t)
	a, b := base.load(t, r, 1), base.load(t, r, 2)
	if a.sp == b.sp {
		t.Fatal("two engines share one space instance")
	}
	for range 500 {
		a.step(t, 1)
		b.step(t, 1)
	}
	if got := a.hashes(t); got != want1 {
		t.Fatalf("engine 1 hashes %x beside another engine, %x alone", got, want1)
	}
	if got := b.hashes(t); got != want2 {
		t.Fatalf("engine 2 hashes %x beside another engine, %x alone", got, want2)
	}
}

// TestDespawn despawns a body after the index pass and checks Near and At no longer find it.
func TestDespawn(t *testing.T) {
	w := &wanderScene{}
	r := w.register(t)
	var victim core.Entity
	err := rules.System(r.Rules(), "test.despawn", actions.Advance, nil, func(environment *rules.Environment, _ *rand.Rand) error {
		if !victim.IsZero() {
			environment.World.Despawn(victim)
			victim = core.Entity{}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	v := w.load(t, r, 5)
	v.step(t, 10)
	e := v.bodies[0]
	p, _ := v.sp.At(e)
	if !slices.Contains(v.sp.Near(p, 0.01, nil), e) {
		t.Fatal("Near misses a live body at its own position")
	}
	victim = e
	v.step(t, 1)
	if v.s.World.Alive(e) {
		t.Fatal("the body survived its despawn")
	}
	if slices.Contains(v.sp.Near(p, 1000, nil), e) {
		t.Fatal("Near still finds a body despawned after the index pass")
	}
	if _, ok := v.sp.At(e); ok {
		t.Fatal("At still places a despawned body")
	}
}

func TestWanderNear(t *testing.T) {
	w := newWander(t, 4)
	w.step(t, 60)
	before := make([]geometry.Point, len(w.bodies))
	for i, e := range w.bodies {
		before[i], _ = w.sp.At(e)
	}
	w.step(t, 60)
	var moved int
	for i, e := range w.bodies {
		if p, _ := w.sp.At(e); tg.distance(p, before[i]) > 0.5 {
			moved++
		}
	}
	if moved < wanderBodies/2 {
		t.Fatalf("only %d of %d bodies moved more than 0.5 m in a second", moved, wanderBodies)
	}
	rng := rand.New(rand.NewPCG(4, 4))
	var got []core.Entity
	for range 200 {
		p := geometry.Point{X: rng.Float32()*120 - 60, Y: rng.Float32()*120 - 60}
		radius := rng.Float32() * 12
		got = w.sp.Near(p, radius, got[:0])
		var want int
		for _, e := range w.bodies {
			q, _ := w.sp.At(e)
			if tg.distance(p, q) <= radius {
				want++
				if !slices.Contains(got, e) {
					t.Fatalf("Near(%+v, %v) missed %v", p, radius, e)
				}
			}
		}
		if len(got) != want {
			t.Fatalf("Near(%+v, %v) found %d, want %d", p, radius, len(got), want)
		}
	}
}

// BenchmarkWander reports the tick-time distribution of 500 wandering bodies (report-only).
func BenchmarkWander(b *testing.B) { benchWander(b, false) }

// BenchmarkWanderSolid is BenchmarkWander with every fifth body solid (report-only).
func BenchmarkWanderSolid(b *testing.B) { benchWander(b, true) }

func benchWander(b *testing.B, solid bool) {
	w := newWanderWith(b, 1, solid)
	w.step(b, wanderWarmup)
	n := max(b.N, wanderMin)
	durs := make([]time.Duration, n)
	timings := w.s.Probe.Timings(nil)
	sums := make([]time.Duration, len(timings))
	b.ReportAllocs()
	b.ResetTimer()
	for i := range n {
		if i == b.N {
			b.StopTimer()
		}
		t0 := benchNow()
		if err := w.s.Step(); err != nil {
			b.Fatal(err)
		}
		durs[i] = time.Duration(benchNow() - t0)
		timings = w.s.Probe.Timings(timings[:0])
		for j, t := range timings {
			sums[j] += t.Time
		}
	}
	b.StopTimer()
	for i, t := range timings {
		b.ReportMetric(float64(sums[i].Nanoseconds())/float64(n), t.Name+"-ns/tick")
	}
	slices.Sort(durs)
	pct := func(p float64) float64 { return float64(durs[int(math.Ceil(p*float64(n)))-1].Nanoseconds()) }
	b.ReportMetric(pct(0.50), "p50-tick-ns")
	b.ReportMetric(pct(0.99), "p99-tick-ns")
	b.ReportMetric(pct(0.999), "p99.9-tick-ns")
	b.ReportMetric(float64(durs[n-1].Nanoseconds()), "max-tick-ns")
}

// TestViewerReadsArePure checks that the viewer-side accessors never load a chunk or change SpaceHash.
func TestViewerReadsArePure(t *testing.T) {
	w := newWander(t, 6)
	w.step(t, 30)
	before, chunks := w.hashes(t), w.sp.LoadedChunks(nil)
	if got := w.sp.TerrainAt(0, 0, 0); got != w.floor && got != w.rock {
		t.Fatal("TerrainAt of a loaded cell gave no terrain")
	}
	for _, c := range [][3]int32{{10_000, 0, 0}, {0, -10_000, 0}, {0, 0, 5}} {
		if got := w.sp.TerrainAt(c[0], c[1], c[2]); got != (core.Reference[Terrain]{}) {
			t.Fatalf("TerrainAt%v of an unloaded chunk = %v, want zero", c, got)
		}
		w.sp.CellCenter(c[0], c[1])
		w.sp.Center(pack(c[0], c[1], c[2]))
	}
	w.sp.Config()
	if after := w.hashes(t); after != before || !slices.Equal(w.sp.LoadedChunks(nil), chunks) {
		t.Fatalf("viewer reads changed the space: hashes %x to %x", before, after)
	}
	if w.sp.GenerateTerrainAt(10_000, 0, 0) != w.rock {
		t.Fatal("GenerateTerrainAt did not generate the chunk")
	}
	if w.hashes(t) == before {
		t.Fatal("loading a chunk left SpaceHash unchanged")
	}
}
