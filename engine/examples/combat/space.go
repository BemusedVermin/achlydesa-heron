package main

import (
	"encoding/json"
	"math"

	engine "github.com/BemusedVermin/achlydesa-heron/engine"
)

// flatSpace is a toy space: an open plane where nothing moves after it is placed.
type flatSpace struct {
	entities []engine.Entity
	points   []engine.Point
	queries  uint64 // Near, CellAt, Neighbors, Distance and Visible calls answered, reported to the engine's counters
}

// flatOf returns the engine's flatSpace.
func flatOf(s *engine.Engine) *flatSpace {
	f, _ := s.Space().(*flatSpace)
	return f
}

func (f *flatSpace) At(e engine.Entity) (engine.Point, bool) {
	for i, other := range f.entities {
		if other == e {
			return f.points[i], true
		}
	}
	return engine.Point{}, false
}

func (f *flatSpace) Place(e engine.Entity, p engine.Point) {
	f.entities = append(f.entities, e)
	f.points = append(f.points, p)
}

func (f *flatSpace) SpaceQueries() uint64 { return f.queries }

func (f *flatSpace) Near(p engine.Point, radius float32, buf []engine.Entity) []engine.Entity {
	f.queries++
	for i, e := range f.entities {
		if distance(p, f.points[i]) <= radius {
			buf = append(buf, e)
		}
	}
	return buf
}

func (f *flatSpace) Distance(a, b engine.Point) float32 {
	f.queries++
	return distance(a, b)
}

func distance(a, b engine.Point) float32 {
	dx, dy, dz := float64(a.X-b.X), float64(a.Y-b.Y), float64(a.Z-b.Z)
	return float32(math.Sqrt(dx*dx + dy*dy + dz*dz))
}

type flatSnapshot struct {
	Entities []engine.Entity
	Points   []engine.Point
}

func (f *flatSpace) Snapshot() ([]byte, error) {
	return json.Marshal(flatSnapshot{f.entities, f.points})
}

func (f *flatSpace) Restore(data []byte) error {
	var snap flatSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return err
	}
	f.entities, f.points = snap.Entities, snap.Points
	return nil
}

func (f *flatSpace) CellAt(engine.Point) engine.Cell { f.queries++; return 0 }
func (f *flatSpace) Center(engine.Cell) engine.Point { return engine.Point{} }
func (f *flatSpace) Neighbors(_ engine.Cell, buf []engine.Step) []engine.Step {
	f.queries++
	return buf
}
func (f *flatSpace) Visible(_, _ engine.Point) bool { f.queries++; return true }
