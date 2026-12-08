package main

import (
	"encoding/json"
	"math"

	"github.com/BemusedVermin/achlydesa-heron/engine/core"
	"github.com/BemusedVermin/achlydesa-heron/engine/rules"
	"github.com/BemusedVermin/achlydesa-heron/engine/space"
)

// flatSpace is a toy space: an open plane where nothing moves after it is placed.
type flatSpace struct {
	entities []core.Entity
	points   []core.Point
	queries  uint64 // Near, CellAt, Neighbors, Distance and Visible calls answered, reported to the engine's counters
}

// flatOf returns the engine's flatSpace.
func flatOf(environment *rules.Environment) *flatSpace {
	f, _ := space.As[*flatSpace](environment.Space)
	return f
}

func (f *flatSpace) At(e core.Entity) (core.Point, bool) {
	for i, other := range f.entities {
		if other == e {
			return f.points[i], true
		}
	}
	return core.Point{}, false
}

func (f *flatSpace) Place(e core.Entity, p core.Point) {
	f.entities = append(f.entities, e)
	f.points = append(f.points, p)
}

func (f *flatSpace) SpaceQueries() uint64 { return f.queries }

func (f *flatSpace) Near(p core.Point, radius float32, buf []core.Entity) []core.Entity {
	f.queries++
	for i, e := range f.entities {
		if distance(p, f.points[i]) <= radius {
			buf = append(buf, e)
		}
	}
	return buf
}

func (f *flatSpace) Distance(a, b core.Point) float32 {
	f.queries++
	return distance(a, b)
}

func distance(a, b core.Point) float32 {
	dx, dy, dz := float64(a.X-b.X), float64(a.Y-b.Y), float64(a.Z-b.Z)
	return float32(math.Sqrt(dx*dx + dy*dy + dz*dz))
}

type flatSnapshot struct {
	Entities []core.Entity
	Points   []core.Point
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

func (f *flatSpace) CellAt(core.Point) core.Cell { f.queries++; return 0 }
func (f *flatSpace) Center(core.Cell) core.Point { return core.Point{} }
func (f *flatSpace) Neighbors(_ core.Cell, buf []core.Step) []core.Step {
	f.queries++
	return buf
}
func (f *flatSpace) Visible(_, _ core.Point) bool { f.queries++; return true }
