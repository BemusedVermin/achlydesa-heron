// Package shapes answers arc and circle queries around an agent over the simulation's space, using Space.Near and Space.At, and tests sectors, circles and rotated rectangles against each other, so an attack can find which part of a body it struck.
package shapes

import (
	"math"

	"github.com/BemusedVermin/achlydesa-heron/engine"
)

// Arc appends the entities other than the agent within reach of it whose planar direction from it is within arc degrees centred on the intent's aim.
func Arc(c *engine.Ctx, reach, arc float32, buf []engine.Entity) []engine.Entity {
	sp, from, ok := origin(c)
	if !ok {
		return buf
	}
	fx, fy := float64(c.Intent.Aim.X-from.X), float64(c.Intent.Aim.Y-from.Y)
	fl := math.Hypot(fx, fy)
	if fl == 0 {
		return buf
	}
	cosHalf := math.Cos(float64(min(arc, 360)) * math.Pi / 360)
	n := len(buf)
	buf = sp.Near(from, reach, buf)
	out := buf[:n]
	for _, e := range buf[n:] {
		if e == c.Agent {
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
func Circle(c *engine.Ctx, radius float32, buf []engine.Entity) []engine.Entity {
	sp, from, ok := origin(c)
	if !ok {
		return buf
	}
	n := len(buf)
	buf = sp.Near(from, radius, buf)
	out := buf[:n]
	for _, e := range buf[n:] {
		if e != c.Agent {
			out = append(out, e)
		}
	}
	return out
}

// origin returns the space and the agent's position; false if there is no space or the agent has no position.
func origin(c *engine.Ctx) (engine.Space, engine.Point, bool) {
	sp := c.Engine.Space()
	if sp == nil {
		return nil, engine.Point{}, false
	}
	from, ok := sp.At(c.Agent)
	return sp, from, ok
}
