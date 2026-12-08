package shapes

import (
	"math"
	"slices"
	"testing"
	"testing/fstest"

	"github.com/BemusedVermin/achlydesa-heron/engine"
)

type plane struct {
	ents []engine.Entity
	pts  []engine.Point
}

func (p *plane) Place(e engine.Entity, at engine.Point) {
	p.ents = append(p.ents, e)
	p.pts = append(p.pts, at)
}

func (p *plane) At(e engine.Entity) (engine.Point, bool) {
	if i := slices.Index(p.ents, e); i >= 0 {
		return p.pts[i], true
	}
	return engine.Point{}, false
}

func (p *plane) Near(at engine.Point, radius float32, buf []engine.Entity) []engine.Entity {
	for i, e := range p.ents {
		if p.Distance(at, p.pts[i]) <= radius {
			buf = append(buf, e)
		}
	}
	return buf
}

func (p *plane) Distance(a, b engine.Point) float32 {
	return float32(math.Hypot(float64(a.X-b.X), float64(a.Y-b.Y)))
}

func (p *plane) CellAt(engine.Point) engine.Cell                          { return 0 }
func (p *plane) Center(engine.Cell) engine.Point                          { return engine.Point{} }
func (p *plane) Neighbors(_ engine.Cell, buf []engine.Step) []engine.Step { return buf }
func (p *plane) Visible(_, _ engine.Point) bool                           { return true }
func (p *plane) Snapshot() ([]byte, error)                                { return nil, nil }
func (p *plane) Restore([]byte) error                                     { return nil }

func TestArcAndCircle(t *testing.T) {
	var r engine.Registry
	if err := engine.UseSpace(&r, func() engine.Space { return &plane{} }); err != nil {
		t.Fatal(err)
	}
	s, err := engine.Load(&r, fstest.MapFS{"t.toml": {Data: []byte("[template.dot]\n")}}, 1)
	if err != nil {
		t.Fatal(err)
	}
	dot, _ := engine.Lookup[engine.TemplateDef](s, "dot")
	spawn := func(deg, dist float64) engine.Entity {
		a := deg * math.Pi / 180
		e, err := engine.Spawn(s, dot, engine.Point{X: 5 + float32(dist*math.Cos(a)), Y: 5 + float32(dist*math.Sin(a))})
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	agent := spawn(0, 0)
	ahead, inside, outside, side, behind := spawn(0, 1), spawn(44, 1), spawn(46, 1), spawn(90, 1), spawn(180, 1)
	spawn(0, 3)
	if err := s.Step(engine.Input{}); err != nil {
		t.Fatal(err)
	}
	c := &engine.Ctx{Engine: s, Agent: agent, Intent: engine.Intent{Aim: engine.Point{X: 9, Y: 5}}}

	keep := spawn(0, 0)
	got := Arc(c, 2, 90, []engine.Entity{keep})
	if want := []engine.Entity{keep, ahead, inside}; !slices.Equal(got, want) {
		t.Fatalf("Arc = %v, want %v", got, want)
	}
	got = Circle(c, 2, got[:0])
	if want := []engine.Entity{ahead, inside, outside, side, behind}; !slices.Equal(got, want) {
		t.Fatalf("Circle = %v, want %v", got, want)
	}
	if got = Arc(c, 2, 360, got[:0]); len(got) != 5 {
		t.Fatalf("a 360-degree arc found %d, want 5", len(got))
	}
}
