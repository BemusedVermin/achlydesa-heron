package hexspace

import (
	"math"
	"math/rand/v2"
	"testing"
	"testing/fstest"

	"github.com/BemusedVermin/achlydesa-heron/engine"
	"github.com/BemusedVermin/achlydesa-heron/engine/content"
	"github.com/BemusedVermin/achlydesa-heron/engine/core"
	"github.com/BemusedVermin/achlydesa-heron/engine/templates"
	"github.com/BemusedVermin/achlydesa-heron/physics"
	"github.com/BemusedVermin/achlydesa-heron/physics/geometry"
)

var testConfig = Config{CellSize: 1.5, LayerSpacing: 1.5, ChunkSize: 32, Orientation: PointyTop, TicksPerSecond: 60, Physics: physics.DefaultConfig()}

var tg = newGeom(testConfig)

func TestConfigValidate(t *testing.T) {
	gen := func(*content.Definitions, int32, int32, int32, []core.Reference[Terrain]) {}
	for _, bad := range []func(*Config){
		func(c *Config) { c.CellSize = 0 },
		func(c *Config) { c.CellSize = float32(math.Inf(1)) },
		func(c *Config) { c.LayerSpacing = -1 },
		func(c *Config) { c.ChunkSize = 0 },
		func(c *Config) { c.ChunkSize = MaxChunkSize + 1 },
		func(c *Config) { c.Orientation = 0 },
		func(c *Config) { c.TicksPerSecond = float32(math.NaN()) },
		func(c *Config) { c.Physics = physics.Config{} },
		func(c *Config) { c.Physics.SlideIterations = physics.MaxSlideIterations + 1 },
	} {
		c := testConfig
		bad(&c)
		if _, err := Register(&engine.Registry{}, c, gen); err == nil {
			t.Fatalf("Register accepted %+v", c)
		}
	}
	if _, err := Register(&engine.Registry{}, testConfig, nil); err == nil {
		t.Fatal("Register accepted a nil generator")
	}
	if _, err := MakeCell(MaxCoordinate+1, 0, 0); err == nil {
		t.Fatal("Cell accepted q beyond MaxCoordinate")
	}
}

func TestCellOfRoundTrip(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	for _, o := range []Orientation{PointyTop, FlatTop} {
		c := testConfig
		c.Orientation, c.CellSize = o, 1.7
		g := newGeom(c)
		for range 2000 {
			q, r := rng.Int32N(2001)-1000, rng.Int32N(2001)-1000
			x, y := g.center(q, r)
			a := rng.Float64() * 2 * math.Pi
			d := rng.Float64() * g.apothem * 0.99
			gq, gr := g.cellOf(x+float32(d*math.Cos(a)), y+float32(d*math.Sin(a)))
			if gq != q || gr != r {
				t.Fatalf("orientation %d: point %.3f m from the centre of (%d,%d) fell in (%d,%d)", o, d, q, r, gq, gr)
			}
		}
	}
}

func TestNeighbourCentresAreOneCellApart(t *testing.T) {
	x0, y0 := tg.center(3, -2)
	for _, d := range directions {
		x, y := tg.center(3+d[0], -2+d[1])
		if got := math.Hypot(float64(x-x0), float64(y-y0)); math.Abs(got-tg.across) > 1e-4 {
			t.Fatalf("neighbour %v is %.5f m away, want 1.5", d, got)
		}
		if hexDistance(d[0], d[1]) != 1 {
			t.Fatalf("hexDistance(%v) = %d, want 1", d, hexDistance(d[0], d[1]))
		}
	}
}

func TestPackUnpack(t *testing.T) {
	for _, c := range [][3]int32{{0, 0, 0}, {-1, -1, -1}, {8388607, -8388608, 32767}, {-5, 7, -32768}} {
		q, r, l := unpack(pack(c[0], c[1], c[2]))
		if q != c[0] || r != c[1] || l != c[2] {
			t.Fatalf("unpack(pack(%v)) = %d, %d, %d", c, q, r, l)
		}
	}
}

const terrainData = `
[terrain.floor]

[terrain.rock]
solid = true

[terrain.shaft]
connects_layers = true
`

func terrainSpace(t *testing.T, extra string) (*Space, *engine.Engine, error) {
	t.Helper()
	return terrainSpaceWith(t, testConfig, extra)
}

func terrainSpaceWith(t *testing.T, config Config, extra string) (*Space, *engine.Engine, error) {
	t.Helper()
	var r engine.Registry
	n := config.ChunkSize
	_, err := Register(&r, config, func(defs *content.Definitions, layer, cq, cr int32, cells []core.Reference[Terrain]) {
		var refs struct{ floor, rock, shaft core.Reference[Terrain] }
		refs.floor, _ = content.Lookup[Terrain](defs, "floor")
		refs.rock, _ = content.Lookup[Terrain](defs, "rock")
		refs.shaft, _ = content.Lookup[Terrain](defs, "shaft")
		for i := range cells {
			q, rr := cq*n+int32(i)%n, cr*n+int32(i)/n
			switch {
			case layer < 0 || layer > 1:
				cells[i] = refs.rock
			case layer == 0 && q == 2:
				cells[i] = refs.rock
			case q == 0 && rr == 0:
				cells[i] = refs.shaft
			default:
				cells[i] = refs.floor
			}
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	s, err := engine.Load(&r, fstest.MapFS{"t.toml": {Data: []byte(terrainData + extra)}}, 1)
	if err != nil {
		return nil, nil, err
	}
	sp, ok := From(s.Modules)
	if !ok {
		t.Fatal("the engine's space is not a hexspace")
	}
	return sp, s, nil
}

// TestNeighborsAndVisible reads terrain right after Load, before any tick.
func TestNeighborsAndVisible(t *testing.T) {
	sp, _, err := terrainSpace(t, "")
	if err != nil {
		t.Fatal(err)
	}
	steps := sp.Neighbors(pack(1, 0, 0), nil)
	if len(steps) != 4 {
		t.Fatalf("(1,0) beside the wall has %d moves, want 4: %v", len(steps), steps)
	}
	steps = sp.Neighbors(pack(0, 0, 0), steps[:0])
	var up, down bool
	for _, st := range steps {
		q, r, l := unpack(st.To)
		up = up || (q == 0 && r == 0 && l == 1)
		down = down || l == -1
	}
	if len(steps) != 7 || !up || down {
		t.Fatalf("shaft at (0,0) gives %v, want 6 flat moves and one up", steps)
	}
	if n := sp.Neighbors(pack(2, 0, 0), steps[:0]); len(n) != 0 {
		t.Fatalf("a solid cell has %d moves, want 0", len(n))
	}

	if c := sp.Center(pack(4, 0, 1)); c.Z != 1 {
		t.Fatalf("Center of a layer-1 cell has Z %v", c.Z)
	} else if x, y := tg.center(4, 0); c.X != x || c.Y != y {
		t.Fatalf("Center = %+v, want (%v, %v)", c, x, y)
	}
	ax, ay := tg.center(0, 0)
	bx, by := tg.center(4, 0)
	if sp.Visible(geometry.Point{X: ax, Y: ay}, geometry.Point{X: bx, Y: by}) {
		t.Fatal("saw through the wall at q = 2")
	}
	if !sp.Visible(geometry.Point{X: ax, Y: ay, Z: 1}, geometry.Point{X: bx, Y: by, Z: 1}) {
		t.Fatal("layer 1 has no wall, but sight was blocked")
	}
	if sp.Visible(geometry.Point{X: ax, Y: ay}, geometry.Point{X: ax, Y: ay, Z: 1}) {
		t.Fatal("saw between layers")
	}
	wx, wy := tg.center(2, 0)
	if !sp.Visible(geometry.Point{X: ax, Y: ay}, geometry.Point{X: wx, Y: wy}) {
		t.Fatal("the wall itself should be visible")
	}
}

func TestBlocked(t *testing.T) {
	sp, _, err := terrainSpace(t, "")
	if err != nil {
		t.Fatal(err)
	}
	wx, wy := tg.center(2, 0)
	edge := wx - float32(tg.apothem)
	if sp.blocked(edge-0.31, wy, 0, 0.3) {
		t.Fatal("a body 0.01 m clear of the wall was blocked")
	}
	if !sp.blocked(edge-0.29, wy, 0, 0.3) {
		t.Fatal("a body overlapping the wall by 0.01 m was not blocked")
	}
	if sp.blocked(edge-0.29, wy, 1, 0.3) {
		t.Fatal("the wall on layer 0 blocked a body on layer 1")
	}
}

// TestSlideAlongTerrain steers a body into the wall at q = 2 at a slant: with SlideOnStatic it slides along the wall, clear of it, and without it stops at the wall.
func TestSlideAlongTerrain(t *testing.T) {
	const mover = `
[template.mover]
body    = { radius = 0.3 }
heading = { x = 1.0, y = 0.3 }
speed   = 3.0
`
	for _, slide := range []bool{true, false} {
		config := testConfig
		config.Physics.SlideOnStatic = slide
		sp, s, err := terrainSpaceWith(t, config, mover)
		if err != nil {
			t.Fatal(err)
		}
		tmpl, _ := content.Lookup[templates.TemplateDefinition](s.Content, "mover")
		x, y := tg.center(0, 0)
		e, err := spawnPlaced(s, sp, tmpl, geometry.Point{X: x, Y: y})
		if err != nil {
			t.Fatal(err)
		}
		for range 120 {
			if err := s.Step(); err != nil {
				t.Fatal(err)
			}
			if p, _ := sp.At(e); sp.blocked(p.X, p.Y, 0, 0.3-1e-4) {
				t.Fatalf("slide %v: the body overlaps the wall at %+v", slide, p)
			}
		}
		p, _ := sp.At(e)
		if slide && p.Y < 1.5 {
			t.Fatalf("sliding: the body is at %+v, want it slid along the wall", p)
		}
		if !slide && p.Y > 1 {
			t.Fatalf("no sliding on terrain: the body is at %+v, want it stopped at the wall", p)
		}
	}
}

func TestBodyDecoding(t *testing.T) {
	tmpl := "[template.a]\nbody = { radius = 0.4 }\n[template.b]\nbody = { radius = 1 }\nsolid = {}\n"
	if _, _, err := terrainSpace(t, tmpl); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{
		"[template.a]\nbody = { size = 0.4 }\n",
		"[template.a]\nbody = { radius = -1 }\n",
		"[template.a]\nbody = { radius = \"big\" }\n",
		"[template.a]\nbody = { radius = 0.4, solid = 1 }\n",
		"[template.a]\nposition = { x = 1.0 }\n",
	} {
		if _, _, err := terrainSpace(t, bad); err == nil {
			t.Fatalf("loaded %q without an error", bad)
		}
	}
}

const partsData = `
[template.walker]
body    = { radius = 0.3 }
heading = { x = 1.0 }
speed   = 6.0

[[template.walker.child]]
template = "arm"
relate   = "resource_of"

[[template.walker.child]]
template = "drone"
relate   = "resource_of"

[template.arm]
body_part = {}

[template.drone]
body    = { radius = 0.1 }
heading = { y = 1.0 }
speed   = 6.0
`

// TestPlaceAndParts checks that Place applies at the spawning commit, that a bodiless arm takes and follows its owner's position and that a child with a Body, which the game places, moves on its own.
func TestPlaceAndParts(t *testing.T) {
	var r engine.Registry
	if _, err := Register(&r, testConfig, func(*content.Definitions, int32, int32, int32, []core.Reference[Terrain]) {}); err != nil {
		t.Fatal(err)
	}
	s, err := engine.Load(&r, fstest.MapFS{"t.toml": {Data: []byte(partsData)}}, 1)
	if err != nil {
		t.Fatal(err)
	}
	sp, _ := From(s.Modules)
	walker, _ := content.Lookup[templates.TemplateDefinition](s.Content, "walker")
	start := geometry.Point{X: 1, Y: 2, Z: 0.9}
	w, err := spawnPlaced(s, sp, walker, start)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Step(); err != nil {
		t.Fatal(err)
	}
	if !sp.Position.Has(s.World, w) {
		t.Fatal("the walker has no Position after the tick that spawned it")
	}
	var arm, drone core.Entity
	for e := range s.World.Resources(w) {
		if sp.Body.Has(s.World, e) {
			drone = e
		} else {
			arm = e
		}
	}
	if arm.IsZero() || drone.IsZero() {
		t.Fatal("the walker lacks its arm or drone")
	}
	sp.Place(drone, start)
	for range 10 {
		if err := s.Step(); err != nil {
			t.Fatal(err)
		}
	}
	wp, ok1 := sp.At(w)
	ap, ok2 := sp.At(arm)
	if !ok1 || !ok2 || wp != ap || wp.Z != 1 || wp.X < start.X+0.5 {
		t.Fatalf("walker at %+v (%v), arm at %+v (%v): want the arm on the moved walker, on layer 1", wp, ok1, ap, ok2)
	}
	if dp, _ := sp.At(drone); dp.X != start.X || dp.Y < start.Y+0.5 {
		t.Fatalf("drone at %+v: a part with a Body should move on its own Heading, not follow the walker at %+v", dp, wp)
	}
}

// TestTerrainCollidersMatchCells checks, for both orientations, that a point inside the physics' terrain colliders is exactly a point in a solid cell.
func TestTerrainCollidersMatchCells(t *testing.T) {
	for _, o := range []Orientation{PointyTop, FlatTop} {
		config := testConfig
		config.Orientation = o
		sp, _, err := terrainSpaceWith(t, config, "")
		if err != nil {
			t.Fatal(err)
		}
		rng := rand.New(rand.NewPCG(uint64(o), 2))
		for range 5000 {
			x, y := rng.Float32()*12-6, rng.Float32()*12-6
			q, r := sp.g.cellOf(x, y)
			cx, cy := sp.g.center(q, r)
			if d := math.Hypot(float64(x-cx), float64(y-cy)); d > sp.g.apothem*0.99 {
				continue // too near a cell boundary for cellOf's rounding to be the judge
			}
			if got, want := sp.blocked(x, y, 0, 0), sp.solid(q, r, 0); got != want {
				t.Fatalf("orientation %d: point (%v, %v) in cell (%d, %d) blocked %v, solid %v", o, x, y, q, r, got, want)
			}
		}
	}
}

// spawnPlaced spawns a template and places it at p, as a game does.
func spawnPlaced(s *engine.Engine, sp *Space, tmpl core.Reference[templates.TemplateDefinition], p geometry.Point) (core.Entity, error) {
	e, err := s.Templates.Spawn(tmpl)
	if err == nil {
		sp.Place(e, p)
	}
	return e, err
}
