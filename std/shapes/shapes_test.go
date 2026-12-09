package shapes

import (
	"math"
	"slices"
	"strconv"
	"testing"

	"github.com/BemusedVermin/achlydesa-heron/engine/core"
	"github.com/BemusedVermin/achlydesa-heron/physics/geometry"
)

// plane is a Space of points in the plane, found in placement order.
type plane struct {
	entities []core.Entity
	points   []geometry.Point
}

// place returns a new entity at (x, y).
func (p *plane) place(t *testing.T, x, y float32) core.Entity {
	t.Helper()
	var e core.Entity
	if err := e.UnmarshalJSON([]byte("[" + strconv.Itoa(len(p.entities)+2) + ",0]")); err != nil {
		t.Fatal(err)
	}
	p.entities = append(p.entities, e)
	p.points = append(p.points, geometry.Point{X: x, Y: y})
	return e
}

func (p *plane) At(e core.Entity) (geometry.Point, bool) {
	if i := slices.Index(p.entities, e); i >= 0 {
		return p.points[i], true
	}
	return geometry.Point{}, false
}

func (p *plane) Near(at geometry.Point, radius float32, buf []core.Entity) []core.Entity {
	for i, e := range p.entities {
		if float32(math.Hypot(float64(at.X-p.points[i].X), float64(at.Y-p.points[i].Y))) <= radius {
			buf = append(buf, e)
		}
	}
	return buf
}

func TestArcAndCircle(t *testing.T) {
	sp := &plane{}
	spawn := func(deg, dist float64) core.Entity {
		a := deg * math.Pi / 180
		return sp.place(t, 5+float32(dist*math.Cos(a)), 5+float32(dist*math.Sin(a)))
	}
	agent := spawn(0, 0)
	ahead, inside, outside, side, behind := spawn(0, 1), spawn(44, 1), spawn(46, 1), spawn(90, 1), spawn(180, 1)
	spawn(0, 3)
	var keep core.Entity // already in buf, and never placed
	if err := keep.UnmarshalJSON([]byte("[100,0]")); err != nil {
		t.Fatal(err)
	}
	got := Arc(sp, agent, geometry.Facing{Cos: 4}, 2, 90, []core.Entity{keep})
	if want := []core.Entity{keep, ahead, inside}; !slices.Equal(got, want) {
		t.Fatalf("Arc = %v, want %v", got, want)
	}
	got = Circle(sp, agent, 2, got[:0])
	if want := []core.Entity{ahead, inside, outside, side, behind}; !slices.Equal(got, want) {
		t.Fatalf("Circle = %v, want %v", got, want)
	}
	if got = Arc(sp, agent, geometry.Facing{}, 2, 360, got[:0]); len(got) != 5 {
		t.Fatalf("a 360-degree arc found %d, want 5", len(got))
	}
}
