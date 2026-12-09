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
	"github.com/BemusedVermin/achlydesa-heron/std/shapes"
)

func TestHitboxDecoding(t *testing.T) {
	good := "[template.a]\nhitbox = { x = -0.2, y = 0.3, radius = 0.1 }\n[template.b]\nhitbox = { half_x = 1, half_y = 0 }\nfacing = {}\n[template.c]\nfacing = { cos = 0, sin = 1 }\n"
	if _, _, err := terrainSpace(t, good); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{
		"[template.a]\nhitbox = { r = 0.4 }\n",
		"[template.a]\nhitbox = { radius = -1 }\n",
		"[template.a]\nhitbox = { half_x = -1 }\n",
		"[template.a]\nhitbox = { x = inf }\n",
		"[template.a]\nhitbox = { radius = 0.1, half_x = 0.2 }\n",
		"[template.a]\nhitbox = 3\n",
	} {
		if _, _, err := terrainSpace(t, bad); err == nil {
			t.Fatalf("loaded %q without an error", bad)
		}
	}
}

const offsetData = `
[template.walker]
body   = { radius = 0.3 }
facing = {}
hitbox = { radius = 0.3 }

[[template.walker.child]]
template = "arm"
relate   = "resource_of"

[[template.walker.child]]
template = "tail"
relate   = "resource_of"

[template.arm]
body_part = {}
hitbox    = { x = 0.5, y = 0.2, radius = 0.1 }

[template.tail]
body_part = {}
`

// TestPartsFollowWithOffset checks that a bodiless part with a hitbox sits at its owner plus its offset turned by the owner's Facing, re-turned when the facing changes, that one without a hitbox sits on its owner, and that a resource without the BodyPart marker is not listed.
func TestPartsFollowWithOffset(t *testing.T) {
	var r engine.Registry
	if _, err := Register(&r, testConfig, func(*content.Definitions, int32, int32, int32, []core.Reference[Terrain]) {}); err != nil {
		t.Fatal(err)
	}
	s, err := engine.Load(&r, fstest.MapFS{"t.toml": {Data: []byte(offsetData)}}, 1)
	if err != nil {
		t.Fatal(err)
	}
	sp, _ := From(s.Modules)
	walker, _ := content.Lookup[templates.TemplateDefinition](s.Content, "walker")
	w, err := spawnPlaced(s, sp, walker, geometry.Point{X: 1, Y: 2})
	if err != nil {
		t.Fatal(err)
	}
	step := func() {
		t.Helper()
		if err := s.Step(); err != nil {
			t.Fatal(err)
		}
	}
	step()
	var arm, tail core.Entity
	for e := range s.World.Resources(w) {
		if sp.Hitbox.Has(s.World, e) {
			arm = e
		} else {
			tail = e
		}
	}
	step()
	at := func(e core.Entity) geometry.Point { p, _ := sp.At(e); return p }
	if got, want := at(arm), (geometry.Point{X: 1.5, Y: 2.2}); got != want {
		t.Fatalf("arm facing +X at %+v, want %+v", got, want)
	}
	if at(tail) != at(w) {
		t.Fatalf("tail at %+v, want on its owner at %+v", at(tail), at(w))
	}
	*sp.Facing.Get(s.World, w) = geometry.Facing{Cos: 0, Sin: 1}
	step()
	if got, want := at(arm), (geometry.Point{X: 0.8, Y: 2.5}); got != want {
		t.Fatalf("arm facing +Y at %+v, want %+v", got, want)
	}
	parts, f := sp.Parts(w, nil)
	if f != (geometry.Facing{Cos: 0, Sin: 1}) || len(parts) != 2 || parts[0].Entity != w || parts[1] != (shapes.Part{Entity: arm, X: 0.5, Y: 0.2, Radius: 0.1}) {
		t.Fatalf("Parts = %+v, %+v", parts, f)
	}
	if parts, _ := sp.Parts(arm, nil); len(parts) != 0 {
		t.Fatalf("a bodiless part has parts of its own: %+v", parts)
	}
	if got, want := sp.Extent(), (shapes.Part{X: 0.5, Y: 0.2, Radius: 0.1}).Extent(); got != want {
		t.Fatalf("Extent = %v, want %v", got, want)
	}
	if err := sp.BodyPart.Remove(s.World, arm); err != nil {
		t.Fatal(err)
	}
	step()
	if parts, _ := sp.Parts(w, nil); len(parts) != 1 {
		t.Fatalf("Parts lists a resource without the BodyPart marker: %+v", parts)
	}
}

// TestNearOrder checks that Near lists entities in index order whether it scans grid cells (a small radius) or the whole index (a large one).
func TestNearOrder(t *testing.T) {
	w := newWander(t, 8)
	w.step(t, 120)
	all := w.sp.Near(geometry.Point{}, 1e6, nil)
	rng := rand.New(rand.NewPCG(8, 8))
	var got, want []core.Entity
	for range 200 {
		p := geometry.Point{X: rng.Float32()*80 - 40, Y: rng.Float32()*80 - 40}
		radius := rng.Float32() * 6
		got = w.sp.Near(p, radius, got[:0])
		want = want[:0]
		for _, e := range all {
			if q, _ := w.sp.At(e); tg.distance(p, q) <= radius {
				want = append(want, e)
			}
		}
		if !slices.Equal(got, want) {
			t.Fatalf("Near(%+v, %v) = %v, want index order %v", p, radius, got, want)
		}
	}
}

const brawlData = `
[terrain.floor]

[terrain.rock]
solid = true

[template.brawler]
policy  = "brawl"
body    = { radius = 0.3 }
heading = {}
speed   = 1.4
facing  = {}
hitbox  = { radius = 0.3 }

[[template.brawler.child]]
template = "arm"
relate   = "resource_of"

[[template.brawler.child]]
template = "blade"
relate   = "resource_of"

[[template.brawler.child]]
template = "shield"
relate   = "resource_of"

[template.solid_brawler]
policy  = "brawl"
body    = { radius = 0.3 }
solid   = {}
heading = {}
speed   = 1.4
facing  = {}
hitbox  = { radius = 0.3 }

[[template.solid_brawler.child]]
template = "arm"
relate   = "resource_of"

[[template.solid_brawler.child]]
template = "blade"
relate   = "resource_of"

[[template.solid_brawler.child]]
template = "shield"
relate   = "resource_of"

[template.arm]
body_part = {}
hitbox    = { x = 0.1, y = 0.3, radius = 0.1 }

[template.blade]
body_part = {}
hitbox    = { x = 0.45, y = -0.2, half_x = 0.25, half_y = 0.04 }

[template.shield]
body_part = {}
hitbox    = { x = 0.3, y = 0.3, half_x = 0.05, half_y = 0.2 }
`

// brawl is the wander scene with parts: each brawler faces where it steers and every tick swings a 90-degree, 1.2 m arc along its facing.
type brawl struct {
	h      Handles
	sp     *Space
	s      *engine.Engine
	bodies []core.Entity
	q      shapes.Query
	hits   []shapes.Hit
	count  int
	record bool   // fold every hit into sum, by entity String (allocates)
	sum    uint64 // FNV-1a of every hit in order
	solid  bool   // every solidEvery-th brawler is solid
}

func (b *brawl) register(tb testing.TB) *engine.Registry {
	tb.Helper()
	r := &engine.Registry{}
	var err error
	if b.h, err = Register(r, testConfig, wanderGenerate); err != nil {
		tb.Fatal(err)
	}
	err = rules.Policy(r.Rules(), "brawl", func(c *rules.Context, buf []actions.Intent) ([]actions.Intent, error) {
		heading, ok := wanderHeading(c, b.h)
		sp, found := From(c.Modules)
		f := b.h.Facing.Get(c.World, c.Agent)
		if !ok || f == nil || !found {
			return buf, nil
		}
		*f, _ = geometry.FacingTo(heading.X, heading.Y)
		at, _ := sp.At(c.Agent)
		sec, err := geometry.NewSector(geometry.Point(at), f.Cos, f.Sin, 1.2, 90)
		if err != nil {
			return buf, err
		}
		b.hits = b.q.SectorParts(sp, sp, &sec, c.Agent, b.hits[:0])
		b.count += len(b.hits)
		if b.record {
			for _, h := range b.hits {
				b.sum = hashString(hashString(b.sum, h.Entity.String()), h.Part.String())
			}
		}
		return buf, nil
	})
	if err != nil {
		tb.Fatal(err)
	}
	return r
}

func brawlFS() fstest.MapFS { return fstest.MapFS{"b.toml": {Data: []byte(brawlData)}} }

func newBrawl(tb testing.TB, seed uint64) *brawl { return newBrawlWith(tb, seed, false) }

func newBrawlWith(tb testing.TB, seed uint64, solid bool) *brawl {
	tb.Helper()
	b := &brawl{sum: fnvOffset, solid: solid}
	r := b.register(tb)
	var err error
	if b.s, err = engine.Load(r, brawlFS(), seed); err != nil {
		tb.Fatal(err)
	}
	b.sp, _ = From(b.s.Modules)
	tmpl, _ := content.Lookup[templates.TemplateDefinition](b.s.Content, "brawler")
	solidTmpl, _ := content.Lookup[templates.TemplateDefinition](b.s.Content, "solid_brawler")
	setup := rand.New(rand.NewPCG(seed, 1))
	for len(b.bodies) < wanderBodies {
		q, r := setup.Int32N(2*wanderArena+1)-wanderArena, setup.Int32N(2*wanderArena+1)-wanderArena
		if !wanderOpen(q, r) {
			continue
		}
		x, y := b.sp.CellCenter(q, r)
		t := tmpl
		if solid && len(b.bodies)%solidEvery == 0 {
			t = solidTmpl
		}
		e, err := spawnPlaced(b.s, b.sp, t, geometry.Point{X: x, Y: y})
		if err != nil {
			tb.Fatal(err)
		}
		b.bodies = append(b.bodies, e)
	}
	return b
}

func (b *brawl) step(tb testing.TB, n int) {
	tb.Helper()
	for range n {
		if err := b.s.Step(); err != nil {
			tb.Fatal(err)
		}
	}
}

func (b *brawl) hashes(tb testing.TB) [2]uint64 {
	tb.Helper()
	return [2]uint64{b.s.Hash(), b.sp.Hash()}
}

// TestBrawlSaveResume despawns some arms (reordering owners' resource lists), saves, and checks a resumed run matches the uninterrupted one in state, space and every hit in order.
func TestBrawlSaveResume(t *testing.T) {
	for _, solid := range []bool{false, true} {
		testBrawlSaveResume(t, solid)
	}
}

func testBrawlSaveResume(t *testing.T, solid bool) {
	b := newBrawlWith(t, 3, solid)
	b.step(t, 100)
	var parts []shapes.Part
	for _, e := range b.bodies[:60] {
		parts, _ = b.sp.Parts(e, parts[:0])
		if len(parts) != 4 {
			t.Fatalf("a brawler has %d parts, want 4", len(parts))
		}
		b.s.World.Despawn(parts[1].Entity) // the arm, so the shield moves into its place
	}
	b.step(t, 200)
	if b.count == 0 {
		t.Fatal("no swing hit anything")
	}
	var save bytes.Buffer
	if err := b.s.Save(&save); err != nil {
		t.Fatal(err)
	}
	saved := b.hashes(t)
	order := func(sp *Space) (out []string) {
		for _, e := range b.bodies {
			var carried core.Entity // the body as sp's engine's own, carried through its JSON encoding
			if data, err := e.MarshalJSON(); err != nil || carried.UnmarshalJSON(data) != nil {
				t.Fatal("cannot encode a body")
			}
			parts, _ = sp.Parts(sp.world.Adopt(carried), parts[:0])
			for _, p := range parts {
				out = append(out, p.Entity.String())
			}
		}
		return out
	}
	savedOrder := order(b.sp)
	b.record = true
	b.step(t, 300)

	v := &brawl{sum: fnvOffset, record: true}
	r := v.register(t)
	var err error
	if v.s, err = engine.Resume(r, brawlFS(), &save); err != nil {
		t.Fatal(err)
	}
	v.sp, _ = From(v.s.Modules)
	if got := v.hashes(t); got != saved {
		t.Fatalf("resumed hashes %x, saved %x", got, saved)
	}
	if got := order(v.sp); !slices.Equal(got, savedOrder) {
		t.Fatal("resumed bodies list their parts in another order")
	}
	if v.sp.Extent() != b.sp.Extent() || v.sp.Extent() == 0 {
		t.Fatalf("resumed extent %v, saved %v", v.sp.Extent(), b.sp.Extent())
	}
	v.step(t, 300)
	if a, c := b.hashes(t), v.hashes(t); a != c {
		t.Fatalf("resumed run hashes %x, uninterrupted run %x", c, a)
	}
	if b.sum != v.sum {
		t.Fatalf("resumed run hit order hash %x, uninterrupted run %x", v.sum, b.sum)
	}
}

func TestBrawlNoAllocPerTick(t *testing.T) {
	for _, solid := range []bool{false, true} {
		b := newBrawlWith(t, 1, solid)
		b.step(t, wanderWarmup)
		var err error
		allocs := testing.AllocsPerRun(200, func() { err = b.s.Step() })
		if err != nil {
			t.Fatal(err)
		}
		if allocs != 0 {
			t.Fatalf("solid %v: %v allocations per tick in steady state, want 0", solid, allocs)
		}
		if b.count == 0 {
			t.Fatal("no swing hit anything")
		}
	}
}

// BenchmarkBrawl reports the tick time of 500 wandering brawlers, each with three parts and a hit query a tick (report-only).
func BenchmarkBrawl(b *testing.B) { benchBrawl(b, false) }

// BenchmarkBrawlSolid is BenchmarkBrawl with every fifth brawler solid (report-only).
func BenchmarkBrawlSolid(b *testing.B) { benchBrawl(b, true) }

func benchBrawl(b *testing.B, solid bool) {
	w := newBrawlWith(b, 1, solid)
	w.step(b, wanderWarmup)
	n := max(b.N, wanderMin)
	durs := make([]time.Duration, n)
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
	}
	b.StopTimer()
	slices.Sort(durs)
	pct := func(p float64) float64 { return float64(durs[int(math.Ceil(p*float64(n)))-1].Nanoseconds()) }
	b.ReportMetric(pct(0.50), "p50-tick-ns")
	b.ReportMetric(pct(0.99), "p99-tick-ns")
	b.ReportMetric(float64(w.count)/float64(n+wanderWarmup), "hits/tick")
}
