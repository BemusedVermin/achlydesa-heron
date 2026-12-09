package gridspace

import (
	"bytes"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/BemusedVermin/achlydesa-heron/engine"
	"github.com/BemusedVermin/achlydesa-heron/engine/actions"
	"github.com/BemusedVermin/achlydesa-heron/engine/content"
	"github.com/BemusedVermin/achlydesa-heron/engine/core"
	"github.com/BemusedVermin/achlydesa-heron/engine/rules"
	"github.com/BemusedVermin/achlydesa-heron/engine/templates"
	"github.com/BemusedVermin/achlydesa-heron/physics/geometry"
)

const terrainData = `
[terrain.wall]
solid  = true
opaque = true

[terrain.glass]
solid = true

[terrain.smoke]
opaque = true

[template.dot]
`

var smallConfig = Config{CellSize: 2, Width: 10, Height: 8, Moves: Eight, Corners: NoCutting, Metric: Euclidean}

// smallGen walls x = 4 for y <= 5 and cells (1, 1) and (2, 2), with glass at (7, 1) and smoke at (7, 3).
func smallGen(defs *content.Definitions, cells []core.Reference[Terrain]) {
	wall, _ := content.Lookup[Terrain](defs, "wall")
	glass, _ := content.Lookup[Terrain](defs, "glass")
	smoke, _ := content.Lookup[Terrain](defs, "smoke")
	w := smallConfig.Width
	for i := range cells {
		x, y := int32(i)%w, int32(i)/w
		switch {
		case x == 4 && y <= 5, x == 1 && y == 1, x == 2 && y == 2:
			cells[i] = wall
		case x == 7 && y == 1:
			cells[i] = glass
		case x == 7 && y == 3:
			cells[i] = smoke
		}
	}
}

func smallSpace(t *testing.T, config Config) (*Space, *engine.Engine) {
	t.Helper()
	var r engine.Registry
	if err := Register(&r, config, smallGen); err != nil {
		t.Fatal(err)
	}
	s, err := engine.Load(&r, fstest.MapFS{"t.toml": {Data: []byte(terrainData)}}, 1)
	if err != nil {
		t.Fatal(err)
	}
	sp, ok := From(s.Modules)
	if !ok {
		t.Fatal("the engine's space is not a gridspace")
	}
	return sp, s
}

func TestConfigValidate(t *testing.T) {
	gen := func(*content.Definitions, []core.Reference[Terrain]) {}
	for _, bad := range []func(*Config){
		func(c *Config) { c.CellSize = 0 },
		func(c *Config) { c.CellSize = float32(math.Inf(1)) },
		func(c *Config) { c.Width = 0 },
		func(c *Config) { c.Width, c.Height = 1<<13, 1<<13 },
		func(c *Config) { c.Moves = 6 },
		func(c *Config) { c.Corners = 0 },
		func(c *Config) { c.Metric = 0 },
	} {
		c := smallConfig
		bad(&c)
		if err := Register(&engine.Registry{}, c, gen); err == nil {
			t.Fatalf("Register accepted %+v", c)
		}
	}
	four := smallConfig
	four.Moves, four.Corners = Four, 0
	if err := Register(&engine.Registry{}, four, gen); err != nil {
		t.Fatalf("Four moves need no Corners: %v", err)
	}
	if err := Register(&engine.Registry{}, smallConfig, nil); err == nil {
		t.Fatal("Register accepted a nil generator")
	}
}

func has(steps []Step, x, y int32) bool {
	return slices.ContainsFunc(steps, func(s Step) bool { return s.To == MakeCell(x, y) })
}

func TestNeighbors(t *testing.T) {
	four := smallConfig
	four.Moves = Four
	sp, _ := smallSpace(t, four)
	if got := sp.Neighbors(MakeCell(3, 4), nil); len(got) != 3 || has(got, 4, 4) || got[0].Cost != 2 {
		t.Fatalf("Four moves from (3,4) beside the wall: %v", got)
	}
	if got := sp.Neighbors(MakeCell(0, 0), nil); len(got) != 2 {
		t.Fatalf("the corner cell has %d moves, want 2", len(got))
	}
	if got := sp.Neighbors(MakeCell(4, 0), nil); len(got) != 0 {
		t.Fatalf("a solid cell has moves %v", got)
	}
	if got := sp.Neighbors(MakeCell(6, 3), nil); !has(got, 7, 3) {
		t.Fatal("smoke is opaque, not solid, yet cannot be entered")
	}
	if got := sp.Neighbors(MakeCell(6, 1), nil); has(got, 7, 1) {
		t.Fatal("glass is solid, yet can be entered")
	}

	// (3,5) to (4,6) passes one wall corner; (1,2) to (2,1) passes two.
	for _, c := range []struct {
		corners       Corners
		oneWall, both bool
	}{{NoCutting, false, false}, {CutOne, true, false}, {CutAny, true, true}} {
		config := smallConfig
		config.Corners = c.corners
		sp, _ := smallSpace(t, config)
		if got := has(sp.Neighbors(MakeCell(3, 5), nil), 4, 6); got != c.oneWall {
			t.Errorf("corners %d: diagonal past one wall allowed = %v", c.corners, got)
		}
		if got := has(sp.Neighbors(MakeCell(1, 2), nil), 2, 1); got != c.both {
			t.Errorf("corners %d: diagonal between two walls allowed = %v", c.corners, got)
		}
	}

	for _, c := range []struct {
		m    Metric
		diag float32
	}{{Euclidean, 2 * math.Sqrt2}, {Manhattan, 4}, {Chebyshev, 2}} {
		config := smallConfig
		config.Metric = c.m
		sp, _ := smallSpace(t, config)
		for _, st := range sp.Neighbors(MakeCell(6, 6), nil) {
			x, y := Coordinates(st.To)
			want := float32(2)
			if x != 6 && y != 6 {
				want = c.diag
			}
			if math.Abs(float64(st.Cost-want)) > 1e-5 {
				t.Fatalf("metric %d: step to (%d,%d) costs %v, want %v", c.m, x, y, st.Cost, want)
			}
		}
		if d := sp.Distance(geometry.Point{}, geometry.Point{X: 3, Y: 4}); math.Abs(float64(d)-map[Metric]float64{Euclidean: 5, Manhattan: 7, Chebyshev: 4}[c.m]) > 1e-5 {
			t.Fatalf("metric %d: Distance = %v", c.m, d)
		}
	}
}

func TestVisible(t *testing.T) {
	sp, _ := smallSpace(t, smallConfig)
	at := func(x, y int32) geometry.Point { return sp.Center(MakeCell(x, y)) }
	for _, c := range []struct {
		x0, y0, x1, y1 int32
		want           bool
	}{
		{2, 3, 6, 3, false}, // wall
		{2, 7, 6, 7, true},  // below the wall
		{2, 3, 4, 3, true},  // the wall itself
		{5, 1, 9, 1, true},  // through glass
		{5, 3, 9, 3, false}, // through smoke
		{0, 0, 0, 0, true},
	} {
		if got := sp.Visible(at(c.x0, c.y0), at(c.x1, c.y1)); got != c.want {
			t.Errorf("Visible (%d,%d) to (%d,%d) = %v, want %v", c.x0, c.y0, c.x1, c.y1, got, c.want)
		}
	}
	if sp.Visible(at(0, 0), geometry.Point{X: -1, Y: 1}) {
		t.Fatal("saw a point outside the bounds")
	}
	rng := rand.New(rand.NewPCG(1, 1))
	for range 2000 {
		a, b := at(rng.Int32N(10), rng.Int32N(8)), at(rng.Int32N(10), rng.Int32N(8))
		if sp.Visible(a, b) != sp.Visible(b, a) {
			t.Fatalf("Visible is not symmetric between %+v and %+v", a, b)
		}
	}
}

func TestPlaceNearDespawn(t *testing.T) {
	sp, s := smallSpace(t, smallConfig)
	dot, _ := content.Lookup[templates.TemplateDefinition](s.Content, "dot")
	spawn := func(x, y float32) core.Entity {
		e, err := s.Templates.Spawn(dot)
		if err != nil {
			t.Fatal(err)
		}
		sp.Place(e, geometry.Point{X: x, Y: y})
		return e
	}
	a, b, c := spawn(1, 1), spawn(1.9, 0.1), spawn(7, 1)
	out := spawn(-1, 1)
	if err := s.Step(); err != nil {
		t.Fatal(err)
	}
	if p, ok := sp.At(b); !ok || p != (geometry.Point{X: 1, Y: 1}) {
		t.Fatalf("At(b) = %+v, %v; want the centre of cell (0,0)", p, ok)
	}
	if _, ok := sp.At(out); ok {
		t.Fatal("an entity spawned outside the bounds was placed")
	}
	if got := sp.Near(geometry.Point{X: 1, Y: 1}, 6, nil); !slices.Equal(got, []core.Entity{a, b, c}) {
		t.Fatalf("Near = %v, want %v", got, []core.Entity{a, b, c})
	}
	if sp.Move(a, 4, 0) || !sp.Move(a, 3, 0) {
		t.Fatal("Move entered a wall or refused an open cell")
	}
	if got := sp.Near(geometry.Point{X: 1, Y: 1}, 6, nil); !slices.Equal(got, []core.Entity{b, c, a}) {
		t.Fatalf("after the move Near = %v, want %v", got, []core.Entity{b, c, a})
	}
	s.World.Despawn(b)
	if err := s.Step(); err != nil {
		t.Fatal(err)
	}
	if _, ok := sp.At(b); ok || slices.Contains(sp.Near(geometry.Point{}, 100, nil), b) || slices.Contains(sp.Entities(nil), b) {
		t.Fatal("a despawned entity is still in the grid")
	}
	if n := sp.Counters(nil); len(n) != 1 || n[0].Total == 0 {
		t.Fatal("no queries counted")
	}
}

// The walk scene: walkers on a 64 by 64 walled grid step to a random neighbour every tick.

const walkData = terrainData + `
[template.walker]
policy     = "walk"
every_tick = true
`

var walkConfig = Config{CellSize: 1, Width: 64, Height: 64, Moves: Eight, Corners: NoCutting, Metric: Euclidean}

func walkOpen(x, y int32) bool {
	h := uint32(x)*0x9E3779B1 ^ uint32(y)*0x85EBCA77
	h ^= h >> 15
	return x > 0 && y > 0 && x < 63 && y < 63 && h%9 != 0
}

func walkGen(defs *content.Definitions, cells []core.Reference[Terrain]) {
	wall, _ := content.Lookup[Terrain](defs, "wall")
	for i := range cells {
		if !walkOpen(int32(i)%64, int32(i)/64) {
			cells[i] = wall
		}
	}
}

func walkRegistry(t testing.TB) *engine.Registry {
	t.Helper()
	r := &engine.Registry{}
	if err := Register(r, walkConfig, walkGen); err != nil {
		t.Fatal(err)
	}
	var steps []Step
	var near []core.Entity
	err := rules.Policy(r.Rules(), "walk", func(c *rules.Context, buf []actions.Intent) ([]actions.Intent, error) {
		sp, ok := From(c.Modules)
		if !ok {
			return buf, nil
		}
		p, _ := sp.At(c.Agent)
		near = sp.Near(p, 3, near[:0])
		steps = sp.Neighbors(sp.CellAt(p), steps[:0])
		if len(steps) > 0 && len(near) < 6 {
			x, y := Coordinates(steps[c.Rand.IntN(len(steps))].To)
			sp.Move(c.Agent, x, y)
		}
		return buf, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func walkFS() fstest.MapFS { return fstest.MapFS{"walk.toml": {Data: []byte(walkData)}} }

func loadWalk(t testing.TB, r *engine.Registry, seed uint64) *engine.Engine {
	t.Helper()
	s, err := engine.Load(r, walkFS(), seed)
	if err != nil {
		t.Fatal(err)
	}
	tmpl, _ := content.Lookup[templates.TemplateDefinition](s.Content, "walker")
	sp, _ := From(s.Modules)
	setup := rand.New(rand.NewPCG(seed, 1))
	for n := 0; n < 300; {
		x, y := setup.Int32N(64), setup.Int32N(64)
		if !walkOpen(x, y) {
			continue
		}
		e, err := s.Templates.Spawn(tmpl)
		if err != nil {
			t.Fatal(err)
		}
		sp.Place(e, geometry.Point{X: float32(x) + 0.5, Y: float32(y) + 0.5})
		n++
	}
	return s
}

func step(t testing.TB, s *engine.Engine, n int) {
	t.Helper()
	for range n {
		if err := s.Step(); err != nil {
			t.Fatal(err)
		}
	}
}

func hashes(t testing.TB, s *engine.Engine) [2]uint64 {
	t.Helper()
	sp, ok := From(s.Modules)
	if !ok {
		t.Fatal("no gridspace")
	}
	return [2]uint64{s.Hash(), sp.Hash()}
}

func TestWalkDeterminism(t *testing.T) {
	run := func(seed uint64) [2]uint64 {
		s := loadWalk(t, walkRegistry(t), seed)
		step(t, s, 1000)
		sp, _ := From(s.Modules)
		for _, e := range sp.Entities(nil) {
			if x, y, _ := sp.CellOf(e); !walkOpen(x, y) {
				t.Fatalf("a walker stands in wall cell (%d,%d)", x, y)
			}
		}
		return hashes(t, s)
	}
	a := run(1)
	if b := run(1); a != b {
		t.Fatalf("same seed gave hashes %x and %x", a, b)
	}
	if c := run(2); a[0] == c[0] || a[1] == c[1] {
		t.Fatal("different seeds gave the same hashes")
	}
}

func TestWalkSaveResume(t *testing.T) {
	r := walkRegistry(t)
	s := loadWalk(t, r, 3)
	step(t, s, 200)
	var save bytes.Buffer
	if err := s.Save(&save); err != nil {
		t.Fatal(err)
	}
	saved := hashes(t, s)
	step(t, s, 200)
	v, err := engine.Resume(r, walkFS(), &save)
	if err != nil {
		t.Fatal(err)
	}
	if got := hashes(t, v); got != saved {
		t.Fatalf("resumed hashes %x, saved %x", got, saved)
	}
	step(t, v, 200)
	if a, b := hashes(t, s), hashes(t, v); a != b {
		t.Fatalf("resumed run hashes %x, uninterrupted run %x", b, a)
	}
}

func TestResumeRefusesAnotherConfig(t *testing.T) {
	_, s := smallSpace(t, smallConfig)
	var save bytes.Buffer
	if err := s.Save(&save); err != nil {
		t.Fatal(err)
	}
	other := smallConfig
	other.Metric = Chebyshev
	var r engine.Registry
	if err := Register(&r, other, smallGen); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.Resume(&r, fstest.MapFS{"t.toml": {Data: []byte(terrainData)}}, &save); err == nil || !strings.Contains(err.Error(), `"gridspace"`) {
		t.Fatalf("resuming under another config gave %v", err)
	}
}

func TestTwoEnginesIndependent(t *testing.T) {
	solo := func(seed uint64) [2]uint64 {
		s := loadWalk(t, walkRegistry(t), seed)
		step(t, s, 300)
		return hashes(t, s)
	}
	want1, want2 := solo(1), solo(2)
	r := walkRegistry(t)
	a, b := loadWalk(t, r, 1), loadWalk(t, r, 2)
	spaceA, _ := From(a.Modules)
	spaceB, _ := From(b.Modules)
	if spaceA == spaceB {
		t.Fatal("two engines share one space instance")
	}
	for range 300 {
		step(t, a, 1)
		step(t, b, 1)
	}
	if got := hashes(t, a); got != want1 {
		t.Fatalf("engine 1 hashes %x beside another engine, %x alone", got, want1)
	}
	if got := hashes(t, b); got != want2 {
		t.Fatalf("engine 2 hashes %x beside another engine, %x alone", got, want2)
	}
}

func TestWalkNoAllocPerTick(t *testing.T) {
	s := loadWalk(t, walkRegistry(t), 1)
	step(t, s, 100)
	var err error
	if allocs := testing.AllocsPerRun(200, func() { err = s.Step() }); err != nil || allocs != 0 {
		t.Fatalf("%v allocations per tick in steady state (err %v), want 0", allocs, err)
	}
}
