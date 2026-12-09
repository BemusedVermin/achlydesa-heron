// Package shapes answers arc and circle queries around an agent over a space, using Space.Near and Space.At, and finds which parts of which bodies a swing strikes, testing each part with the physics geometry (geometry.Sector).
package shapes

import (
	"math"

	"github.com/BemusedVermin/achlydesa-heron/engine/core"
	"github.com/BemusedVermin/achlydesa-heron/physics/geometry"
)

// Space is what the queries read: where entities are and which are near a point; std/hexspace's *Space is one.
type Space interface {
	Near(p geometry.Point, radius float32, buf []core.Entity) []core.Entity
	At(e core.Entity) (geometry.Point, bool)
}

// Arc appends the entities other than the agent within reach of it whose planar direction from it is within arc degrees centred on aim (the zero Facing aims along +X).
func Arc(sp Space, agent core.Entity, aim geometry.Facing, reach, arc float32, buf []core.Entity) []core.Entity {
	from, ok := origin(sp, agent)
	if !ok {
		return buf
	}
	aimX, aimY := aim.Rotate(1, 0)
	fx, fy := float64(aimX), float64(aimY)
	fl := math.Hypot(fx, fy)
	cosHalf := math.Cos(float64(min(arc, 360)) * math.Pi / 360)
	n := len(buf)
	buf = sp.Near(from, reach, buf)
	out := buf[:n]
	for _, e := range buf[n:] {
		if e == agent {
			continue
		}
		p, ok := sp.At(e)
		if !ok {
			continue
		}
		dx, dy := float64(p.X-from.X), float64(p.Y-from.Y)
		dl := math.Hypot(dx, dy)
		if dl == 0 || (dx*fx+dy*fy)/(dl*fl) >= cosHalf {
			out = append(out, e)
		}
	}
	return out
}

// Circle appends the entities other than the agent within radius of it.
func Circle(sp Space, agent core.Entity, radius float32, buf []core.Entity) []core.Entity {
	from, ok := origin(sp, agent)
	if !ok {
		return buf
	}
	n := len(buf)
	buf = sp.Near(from, radius, buf)
	out := buf[:n]
	for _, e := range buf[n:] {
		if e != agent {
			out = append(out, e)
		}
	}
	return out
}

// origin returns the agent's position; false if there is no space or the agent has no position.
func origin(sp Space, agent core.Entity) (geometry.Point, bool) {
	if sp == nil {
		return geometry.Point{}, false
	}
	return sp.At(agent)
}
