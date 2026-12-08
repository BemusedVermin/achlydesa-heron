package hexspace

import (
	"testing"
	"testing/fstest"

	"github.com/BemusedVermin/achlydesa-heron/engine"
)

const solidData = `
[template.east]
body  = { radius = 0.3, solid = true }
steer = { x = 1.0, speed = 6.0 }

[template.west]
body  = { radius = 0.3, solid = true }
steer = { x = -1.0, speed = 6.0 }

[template.post]
body = { radius = 0.3, solid = true }

[template.ghost]
body  = { radius = 0.3 }
steer = { x = 1.0, speed = 6.0 }

[template.ghost_post]
body = { radius = 0.3 }
`

type spawnAt struct {
	tmpl string
	x, z float32
}

// openSpace loads solidData on open ground and spawns the templates at (x, 0) on layer z.
func openSpace(t *testing.T, spawn ...spawnAt) (*Space, *engine.Engine, []engine.Entity) {
	t.Helper()
	var r engine.Registry
	if _, err := Register(&r, testConfig, func(*engine.Engine, int32, int32, int32, []engine.Ref[Terrain]) {}); err != nil {
		t.Fatal(err)
	}
	s, err := engine.Load(&r, fstest.MapFS{"t.toml": {Data: []byte(solidData)}}, 1)
	if err != nil {
		t.Fatal(err)
	}
	sp, _ := From(s)
	var es []engine.Entity
	for _, at := range spawn {
		tmpl, ok := engine.Lookup[engine.TemplateDef](s, at.tmpl)
		if !ok {
			t.Fatalf("no template %q", at.tmpl)
		}
		e, err := engine.Spawn(s, tmpl, engine.Point{X: at.x, Z: at.z})
		if err != nil {
			t.Fatal(err)
		}
		es = append(es, e)
	}
	return sp, s, es
}

func stepX(t *testing.T, sp *Space, s *engine.Engine, es []engine.Entity) []float32 {
	t.Helper()
	if err := s.Step(engine.Input{}); err != nil {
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
	sp, s, es := openSpace(t, spawnAt{"east", 0, 0}, spawnAt{"west", 2, 0})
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
	sp, s, es := openSpace(t, spawnAt{"ghost", 0, 0}, spawnAt{"post", 1, 0}, spawnAt{"east", 0, 1}, spawnAt{"ghost_post", 1, 1})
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
	sp, s, es := openSpace(t, spawnAt{"west", 0, 0}, spawnAt{"east", 0.2, 0}, spawnAt{"east", 0, 1}, spawnAt{"post", 0.2, 1})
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
	var solid []engine.Entity
	for _, e := range w.bodies {
		if w.sp.Body.Get(w.s, e).Solid() {
			solid = append(solid, e)
		}
	}
	if len(solid) != wanderBodies/solidEvery {
		t.Fatalf("%d solid bodies, want %d", len(solid), wanderBodies/solidEvery)
	}
	pts := func() []engine.Point {
		out := make([]engine.Point, len(solid))
		for i, e := range solid {
			out[i], _ = w.sp.At(e)
		}
		return out
	}
	start, prev := pts(), pts()
	sum := 2 * float64(0.3)
	for range 600 {
		w.step(t, 1)
		cur := pts()
		for i := range cur {
			for j := i + 1; j < len(cur); j++ {
				before, after := sqDist(prev[i].X, prev[i].Y, prev[j].X, prev[j].Y), sqDist(cur[i].X, cur[i].Y, cur[j].X, cur[j].Y)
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
