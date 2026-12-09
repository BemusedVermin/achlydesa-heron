package hexspace

import (
	"errors"
	"math"
	"testing"
	"testing/fstest"

	"github.com/BemusedVermin/achlydesa-heron/engine"
	"github.com/BemusedVermin/achlydesa-heron/engine/content"
	"github.com/BemusedVermin/achlydesa-heron/engine/core"
	"github.com/BemusedVermin/achlydesa-heron/engine/templates"
	"github.com/BemusedVermin/achlydesa-heron/physics/geometry"
)

const solidData = `
[template.east]
body    = { radius = 0.3 }
solid   = {}
heading = { x = 1.0 }
speed   = 6.0

[template.west]
body    = { radius = 0.3 }
solid   = {}
heading = { x = -1.0 }
speed   = 6.0

[template.post]
body = { radius = 0.3 }
solid = {}

[template.fast]
body    = { radius = 0.3 }
solid   = {}
heading = { x = 1.0 }
speed   = 60.0

[template.ghost]
body    = { radius = 0.3 }
heading = { x = 1.0 }
speed   = 6.0

[template.ghost_post]
body = { radius = 0.3 }
`

type spawnAt struct {
	tmpl string
	x, z float32
	y    float32
}

// openSpace loads solidData on open ground and spawns the templates at (x, 0) on layer z.
func openSpace(t *testing.T, spawn ...spawnAt) (*Space, *engine.Engine, []core.Entity) {
	t.Helper()
	return openSpaceWith(t, testConfig, spawn...)
}

func openSpaceWith(t *testing.T, config Config, spawn ...spawnAt) (*Space, *engine.Engine, []core.Entity) {
	t.Helper()
	var r engine.Registry
	if _, err := Register(&r, config, func(*content.Definitions, int32, int32, int32, []core.Reference[Terrain]) {}); err != nil {
		t.Fatal(err)
	}
	s, err := engine.Load(&r, fstest.MapFS{"t.toml": {Data: []byte(solidData)}}, 1)
	if err != nil {
		t.Fatal(err)
	}
	sp, _ := From(s.Modules)
	var es []core.Entity
	for _, at := range spawn {
		tmpl, ok := content.Lookup[templates.TemplateDefinition](s.Content, at.tmpl)
		if !ok {
			t.Fatalf("no template %q", at.tmpl)
		}
		e, err := spawnPlaced(s, sp, tmpl, geometry.Point{X: at.x, Y: at.y, Z: at.z})
		if err != nil {
			t.Fatal(err)
		}
		es = append(es, e)
	}
	return sp, s, es
}

func stepX(t *testing.T, sp *Space, s *engine.Engine, es []core.Entity) []float32 {
	t.Helper()
	if err := s.Step(); err != nil {
		t.Fatal(err)
	}
	xs := make([]float32, len(es))
	for i, e := range es {
		p, ok := sp.At(e)
		if !ok {
			t.Fatalf("%v has no position", e)
		}
		xs[i] = p.X
	}
	return xs
}

func TestSolidBodiesDoNotOverlap(t *testing.T) {
	sp, s, es := openSpace(t, spawnAt{tmpl: "east", x: 0, z: 0}, spawnAt{tmpl: "west", x: 2, z: 0})
	var xs []float32
	for range 60 {
		xs = stepX(t, sp, s, es)
		if gap := xs[1] - xs[0]; gap < 0.6 {
			t.Fatalf("solid bodies %v m apart, want at least 0.6", gap)
		}
	}
	if xs[0] < 0.6 || xs[1] > 1.4 {
		t.Fatalf("bodies at %v: they should have closed in until they touched", xs)
	}
}

func TestNonSolidPassesThrough(t *testing.T) {
	// A non-solid mover passes a solid post, and a solid mover passes a non-solid post.
	sp, s, es := openSpace(t, spawnAt{tmpl: "ghost", x: 0, z: 0}, spawnAt{tmpl: "post", x: 1, z: 0}, spawnAt{tmpl: "east", x: 0, z: 1}, spawnAt{tmpl: "ghost_post", x: 1, z: 1})
	var xs []float32
	for range 60 {
		xs = stepX(t, sp, s, es)
	}
	if xs[0] < 3 || xs[2] < 3 {
		t.Fatalf("movers at %v and %v, want both past the post at 1", xs[0], xs[2])
	}
}

func TestSolidOverlapCanOnlySeparate(t *testing.T) {
	// a and b start overlapping and steer apart; c pushes into the post d it overlaps and stays put.
	sp, s, es := openSpace(t, spawnAt{tmpl: "west", x: 0, z: 0}, spawnAt{tmpl: "east", x: 0.2, z: 0}, spawnAt{tmpl: "east", x: 0, z: 1}, spawnAt{tmpl: "post", x: 0.2, z: 1})
	var xs []float32
	for range 30 {
		xs = stepX(t, sp, s, es)
	}
	if xs[0] > -1 || xs[1] < 1 {
		t.Fatalf("overlapping bodies steering apart are at %v and %v, want them separated", xs[0], xs[1])
	}
	if xs[2] != 0 {
		t.Fatalf("a body pushing deeper into a solid post moved to %v", xs[2])
	}
}

// TestSolidWanderNeverCloses checks, every tick of the solid wander scene, that solid bodies never begin to overlap and that overlapping ones never get closer.
func TestSolidWanderNeverCloses(t *testing.T) {
	w := newWanderWith(t, 7, true)
	w.step(t, 1)
	var solid []core.Entity
	for _, e := range w.bodies {
		if w.sp.Solid.Has(w.s.World, e) {
			solid = append(solid, e)
		}
	}
	if len(solid) != wanderBodies/solidEvery {
		t.Fatalf("%d solid bodies, want %d", len(solid), wanderBodies/solidEvery)
	}
	points := func() []geometry.Point {
		out := make([]geometry.Point, len(solid))
		for i, e := range solid {
			out[i], _ = w.sp.At(e)
		}
		return out
	}
	start, prev := points(), points()
	sum := 2*float64(0.3) - 1e-4 // float32 rounding may leave touching bodies a hair inside
	for range 600 {
		w.step(t, 1)
		cur := points()
		for i := range cur {
			for j := i + 1; j < len(cur); j++ {
				before, after := squaredDistance(prev[i].X, prev[i].Y, prev[j].X, prev[j].Y), squaredDistance(cur[i].X, cur[i].Y, cur[j].X, cur[j].Y)
				if after < sum*sum && after < before {
					t.Fatalf("solid bodies %d and %d closed from %v to %v while overlapping", i, j, before, after)
				}
			}
		}
		prev = cur
	}
	var moved int
	for i := range prev {
		if tg.distance(prev[i], start[i]) > 1 {
			moved++
		}
	}
	if moved < len(solid)/2 {
		t.Fatalf("only %d of %d solid bodies moved more than 1 m", moved, len(solid))
	}
}

// noSlideConfig stops a move at its first contact.
var noSlideConfig = func() Config { c := testConfig; c.Physics.SlideIterations = 0; return c }()

// stepClear steps n ticks and fails if any two of es ever come closer than the sum of their radii (0.6) beyond float32 rounding.
func stepClear(t *testing.T, sp *Space, s *engine.Engine, es []core.Entity, n int) {
	t.Helper()
	for range n {
		if err := s.Step(); err != nil {
			t.Fatal(err)
		}
		for i := range es {
			for j := i + 1; j < len(es); j++ {
				a, _ := sp.At(es[i])
				b, _ := sp.At(es[j])
				if d := math.Sqrt(squaredDistance(a.X, a.Y, b.X, b.Y)); d < 0.6-1e-4 {
					t.Fatalf("solid bodies %d and %d are %v m apart, want at least 0.6", i, j, d)
				}
			}
		}
	}
}

func TestSlideAlongPost(t *testing.T) {
	sp, s, es := openSpaceWith(t, testConfig, spawnAt{tmpl: "east"}, spawnAt{tmpl: "post", x: 1, y: 0.2})
	stepClear(t, sp, s, es, 60)
	if p, _ := sp.At(es[0]); p.X < 2 {
		t.Fatalf("mover at x = %v, want it slid past the post at 1", p.X)
	}
	sp, s, es = openSpaceWith(t, noSlideConfig, spawnAt{tmpl: "east"}, spawnAt{tmpl: "post", x: 1, y: 0.2})
	stepClear(t, sp, s, es, 60)
	if p, _ := sp.At(es[0]); p.X > 1 {
		t.Fatalf("with sliding off the mover is at x = %v, want it stopped short of the post", p.X)
	}
}

func TestSlidePassingIgnoresOrder(t *testing.T) {
	for _, flip := range []bool{false, true} {
		spawn := []spawnAt{{tmpl: "east"}, {tmpl: "west", x: 3, y: 0.1}}
		if flip {
			spawn[0], spawn[1] = spawn[1], spawn[0]
		}
		sp, s, es := openSpaceWith(t, testConfig, spawn...)
		stepClear(t, sp, s, es, 90)
		east, west := es[0], es[1]
		if flip {
			east, west = west, east
		}
		a, _ := sp.At(east)
		b, _ := sp.At(west)
		if a.X < 2.5 || b.X > 0.5 {
			t.Fatalf("flip %v: east at %v and west at %v, want them past each other", flip, a.X, b.X)
		}
	}
}

func TestSlideNoTunnellingAtSpeed(t *testing.T) {
	sp, s, es := openSpaceWith(t, testConfig, spawnAt{tmpl: "fast", y: 0.1}, spawnAt{tmpl: "post", x: 3})
	stepClear(t, sp, s, es, 10)
	if p, _ := sp.At(es[0]); p.X < 4 {
		t.Fatalf("fast mover at x = %v, want it past the post at 3", p.X)
	}
}

func TestSolidSwitchesAtRunTime(t *testing.T) {
	sp, s, es := openSpace(t, spawnAt{tmpl: "post"}, spawnAt{tmpl: "ghost", x: 0.2}, spawnAt{tmpl: "east", y: 3}, spawnAt{tmpl: "post", x: 1, y: 3})
	if err := s.Step(); err != nil { // the spawns commit
		t.Fatal(err)
	}
	before := s.Hash()
	// overlapping the post, the ghost may only move apart; the second post stops blocking
	if err := errors.Join(sp.Solid.Add(s.World, es[1], Solid{}), sp.Solid.Remove(s.World, es[3])); err != nil {
		t.Fatal(err)
	}
	if s.Hash() == before {
		t.Fatal("switching solidity did not change the engine hash")
	}
	var xs []float32
	for range 30 {
		xs = stepX(t, sp, s, es)
	}
	if xs[1] < 1 {
		t.Fatalf("a body made solid inside another is at x = %v, want it moved apart", xs[1])
	}
	if xs[2] < 2.5 {
		t.Fatalf("mover at x = %v, want it through the post made non-solid at 1", xs[2])
	}
}

// squaredDistance is the squared planar distance, each product rounded to float64.
func squaredDistance(ax, ay, bx, by float32) float64 {
	dx, dy := float64(ax)-float64(bx), float64(ay)-float64(by)
	return float64(dx*dx) + float64(dy*dy)
}
