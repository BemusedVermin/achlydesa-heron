package main

import (
	"encoding/json"
	"math"

	"github.com/BemusedVermin/achlydesa-heron/engine/core"
	"github.com/BemusedVermin/achlydesa-heron/engine/module"
	"github.com/BemusedVermin/achlydesa-heron/engine/rules"
)

// point is a position on the flat plane, in world units.
type point struct{ X, Y, Z float32 }

// flatSpace is a toy space module: an open plane where nothing moves after it is placed.
type flatSpace struct {
	entities []core.Entity
	points   []point
	queries  uint64 // Near and Distance calls answered, reported to the engine's probe
}

// flatOf returns the engine's flatSpace.
func flatOf(environment *rules.Environment) *flatSpace {
	f, _ := module.Find[*flatSpace](environment.Modules)
	return f
}

// Place puts an entity on the plane now.
func (f *flatSpace) Place(e core.Entity, p point) {
	f.entities = append(f.entities, e)
	f.points = append(f.points, p)
}

func (f *flatSpace) At(e core.Entity) (point, bool) {
	for i, other := range f.entities {
		if other == e {
			return f.points[i], true
		}
	}
	return point{}, false
}

func (f *flatSpace) Near(p point, radius float32, buf []core.Entity) []core.Entity {
	f.queries++
	for i, e := range f.entities {
		if distance(p, f.points[i]) <= radius {
			buf = append(buf, e)
		}
	}
	return buf
}

func (f *flatSpace) Distance(a, b point) float32 {
	f.queries++
	return distance(a, b)
}

func distance(a, b point) float32 {
	dx, dy, dz := float64(a.X-b.X), float64(a.Y-b.Y), float64(a.Z-b.Z)
	return float32(math.Sqrt(dx*dx + dy*dy + dz*dz))
}

// Counters reports the queries answered (module.Counter).
func (f *flatSpace) Counters(buf []module.Count) []module.Count {
	return append(buf, module.Count{Name: "queries", Total: f.queries})
}

type flatSnapshot struct {
	Entities []core.Entity
	Points   []point
}

func (f *flatSpace) Snapshot() ([]byte, error) {
	return json.Marshal(flatSnapshot{f.entities, f.points})
}

// Bind adopts the entities Restore decoded into the engine's world (module.Binder).
func (f *flatSpace) Bind(b module.Binding) error {
	for i, e := range f.entities {
		f.entities[i] = b.World.Adopt(e)
	}
	return nil
}

func (f *flatSpace) Restore(data []byte) error {
	var snap flatSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return err
	}
	f.entities, f.points = snap.Entities, snap.Points
	return nil
}
