package shapes

import (
	"slices"
	"testing"

	"github.com/BemusedVermin/achlydesa-heron/engine/core"
	"github.com/BemusedVermin/achlydesa-heron/physics/geometry"
)

type source struct {
	parts  map[core.Entity][]Part
	facing map[core.Entity]geometry.Facing
}

func (s *source) Parts(e core.Entity, buf []Part) ([]Part, geometry.Facing) {
	return append(buf, s.parts[e]...), s.facing[e]
}

func (s *source) Extent() float32 {
	var ext float32
	for _, ps := range s.parts {
		for _, p := range ps {
			ext = max(ext, p.Extent())
		}
	}
	return ext
}

// TestSectorParts checks offsets turned by facing, Near widened by the extent, the agent skipped, and hits in Near order then part order.
func TestSectorParts(t *testing.T) {
	sp := &plane{}
	agent, b, a := sp.place(t, 0, 0), sp.place(t, 1, 0.2), sp.place(t, 2.5, 0)
	var tags [6]core.Entity
	for i := range tags {
		tags[i] = sp.place(t, 100, 100)
	}
	src := &source{
		parts: map[core.Entity][]Part{
			agent: {{Entity: tags[0], Radius: 1}},
			a: {
				{Entity: tags[1], Radius: 0.3},                       // the centre, beyond reach
				{Entity: tags[2], X: 0, Y: 1, Radius: 0.1},           // left of a body facing +Y: (1.5, 0)
				{Entity: tags[3], X: 0, Y: -1, HalfX: 1, HalfY: 0.1}, // right: (3.5, 0), turned to lie along Y
			},
			b: {
				{Entity: tags[4], HalfX: 0.2, HalfY: 0.2},
				{Entity: tags[5], X: 0, Y: 1.4, Radius: 0.1},
			},
		},
		facing: map[core.Entity]geometry.Facing{a: {Cos: 0, Sin: 1}},
	}
	var q Query
	got, err := q.ArcParts(sp, src, agent, geometry.Facing{Cos: 5}, 1.5, 90, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []Hit{{b, tags[4]}, {a, tags[2]}}
	if !slices.Equal(got, want) {
		t.Fatalf("ArcParts = %v, want %v", got, want)
	}
	src.parts[a][2].HalfY = 2.1 // across a's facing, so along X: now it reaches back to (1.4, 0)
	got, _ = q.ArcParts(sp, src, agent, geometry.Facing{Cos: 5}, 1.5, 90, got[:0])
	if want := []Hit{{b, tags[4]}, {a, tags[2]}, {a, tags[3]}}; !slices.Equal(got, want) {
		t.Fatalf("after growing a's rectangle, ArcParts = %v, want %v", got, want)
	}
	if got, err := q.ArcParts(sp, src, agent, geometry.Facing{Cos: 5}, -1, 90, got[:0]); err == nil || len(got) != 0 {
		t.Fatalf("a negative reach gave %v, %v", got, err)
	}
	if got, err := q.ArcParts(sp, src, agent, geometry.Facing{}, 1.5, 90, got[:0]); err != nil || !slices.Equal(got, []Hit{{b, tags[4]}, {a, tags[2]}, {a, tags[3]}}) {
		t.Fatalf("the zero Facing gave %v, %v, not the +X swing", got, err)
	}
	got, _ = q.ArcParts(sp, src, agent, geometry.Facing{Cos: 5}, 1.5, 90, got[:0])
	if n := testing.AllocsPerRun(100, func() { got, _ = q.ArcParts(sp, src, agent, geometry.Facing{Cos: 5}, 1.5, 90, got[:0]) }); n != 0 {
		t.Fatalf("ArcParts allocates %v times once warm", n)
	}
}
