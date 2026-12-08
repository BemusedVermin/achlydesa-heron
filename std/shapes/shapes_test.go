package shapes

import (
	"math"
	"slices"
	"testing"
	"testing/fstest"

	"github.com/BemusedVermin/achlydesa-heron/engine"
	"github.com/BemusedVermin/achlydesa-heron/engine/actions"
	"github.com/BemusedVermin/achlydesa-heron/engine/content"
	"github.com/BemusedVermin/achlydesa-heron/engine/core"
	"github.com/BemusedVermin/achlydesa-heron/engine/rules"
	"github.com/BemusedVermin/achlydesa-heron/engine/space"
	"github.com/BemusedVermin/achlydesa-heron/engine/templates"
)

type plane struct {
	entities []core.Entity
	points   []core.Point
}

func (p *plane) Place(e core.Entity, at core.Point) {
	p.entities = append(p.entities, e)
	p.points = append(p.points, at)
}

func (p *plane) At(e core.Entity) (core.Point, bool) {
	if i := slices.Index(p.entities, e); i >= 0 {
		return p.points[i], true
	}
	return core.Point{}, false
}

func (p *plane) Near(at core.Point, radius float32, buf []core.Entity) []core.Entity {
	for i, e := range p.entities {
		if p.Distance(at, p.points[i]) <= radius {
			buf = append(buf, e)
		}
	}
	return buf
}

func (p *plane) Distance(a, b core.Point) float32 {
	return float32(math.Hypot(float64(a.X-b.X), float64(a.Y-b.Y)))
}

func (p *plane) CellAt(core.Point) core.Cell                        { return 0 }
func (p *plane) Center(core.Cell) core.Point                        { return core.Point{} }
func (p *plane) Neighbors(_ core.Cell, buf []core.Step) []core.Step { return buf }
func (p *plane) Visible(_, _ core.Point) bool                       { return true }
func (p *plane) Snapshot() ([]byte, error)                          { return nil, nil }
func (p *plane) Restore([]byte) error                               { return nil }

func TestArcAndCircle(t *testing.T) {
	var r engine.Registry
	if err := space.Use(r.Space(), func() core.Space { return &plane{} }); err != nil {
		t.Fatal(err)
	}
	s, err := engine.Load(&r, fstest.MapFS{"t.toml": {Data: []byte("[template.dot]\n")}}, 1)
	if err != nil {
		t.Fatal(err)
	}
	dot, _ := content.Lookup[templates.TemplateDefinition](s.Content, "dot")
	spawn := func(deg, dist float64) core.Entity {
		a := deg * math.Pi / 180
		e, err := s.Templates.Spawn(dot, core.Point{X: 5 + float32(dist*math.Cos(a)), Y: 5 + float32(dist*math.Sin(a))})
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	agent := spawn(0, 0)
	ahead, inside, outside, side, behind := spawn(0, 1), spawn(44, 1), spawn(46, 1), spawn(90, 1), spawn(180, 1)
	spawn(0, 3)
	if err := s.Step(core.Input{}); err != nil {
		t.Fatal(err)
	}
	c := &rules.Context{Environment: &s.Environment, Agent: agent, Intent: actions.Intent{Aim: core.Point{X: 9, Y: 5}}}

	keep := spawn(0, 0)
	got := Arc(c, 2, 90, []core.Entity{keep})
	if want := []core.Entity{keep, ahead, inside}; !slices.Equal(got, want) {
		t.Fatalf("Arc = %v, want %v", got, want)
	}
	got = Circle(c, 2, got[:0])
	if want := []core.Entity{ahead, inside, outside, side, behind}; !slices.Equal(got, want) {
		t.Fatalf("Circle = %v, want %v", got, want)
	}
	if got = Arc(c, 2, 360, got[:0]); len(got) != 5 {
		t.Fatalf("a 360-degree arc found %d, want 5", len(got))
	}
}
