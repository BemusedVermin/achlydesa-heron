package shapes

import (
	"math"

	"github.com/BemusedVermin/achlydesa-heron/engine/core"
	"github.com/BemusedVermin/achlydesa-heron/engine/rules"
)

// Part is one hittable piece of a body: the entity that stands for it, its centre's offset from the body's centre in the body's frame (+X along the body's Facing), and its size: a circle of Radius, or, when HalfX or HalfY is above zero, a rectangle of those half extents turned with the body.
type Part struct {
	Entity       core.Entity
	X, Y         float32
	Radius       float32
	HalfX, HalfY float32
}

// IsRectangle reports whether the part is a rectangle rather than a circle.
func (p Part) IsRectangle() bool { return p.HalfX > 0 || p.HalfY > 0 }

// Extent returns how far the part reaches from its body's centre: the offset's length plus the radius, or the half diagonal for a rectangle.
func (p Part) Extent() float32 {
	size := float64(p.Radius)
	if p.IsRectangle() {
		size = math.Hypot(float64(p.HalfX), float64(p.HalfY))
	}
	return float32(math.Hypot(float64(p.X), float64(p.Y)) + size)
}

// Hit is one part a query struck: the body found by Space.Near and the part's entity.
type Hit struct{ Entity, Part core.Entity }

// PartSource supplies the parts of hittable bodies; std/hexspace's *Space is one.
type PartSource interface {
	// Parts appends e's parts to buf in a fixed order and returns e's facing; it appends none if e is not a body with parts.
	Parts(e core.Entity, buf []Part) ([]Part, Facing)
	// Extent bounds every body's parts' Extent, so a query can widen its Near radius by it.
	Extent() float32
}

// Query holds the buffers part queries reuse, so they allocate nothing once warm; its zero value is ready. Keep one per caller and never share one between concurrent queries.
type Query struct {
	near  []core.Entity
	parts []Part
}

// SectorParts appends a Hit for every part the sector touches, of every body other than skip that sp.Near finds within the sector's reach plus src.Extent of its apex: bodies in Near's order, each body's parts in src's order. A part's centre is the body's sp.At position plus its offset turned by the body's facing; a rectangle part also turns with it. The test is planar: Z only chooses what Near returns.
func (q *Query) SectorParts(sp core.Space, src PartSource, s *Sector, skip core.Entity, buf []Hit) []Hit {
	if sp == nil || src == nil {
		return buf
	}
	radius := float32(s.r + float64(max(0, src.Extent())))
	q.near = sp.Near(s.apex, math.Nextafter32(radius, float32(math.Inf(1))), q.near[:0])
	for _, e := range q.near {
		if e == skip {
			continue
		}
		var f Facing
		if q.parts, f = src.Parts(e, q.parts[:0]); len(q.parts) == 0 {
			continue
		}
		at, ok := sp.At(e)
		if !ok {
			continue
		}
		for _, p := range q.parts {
			ox, oy := f.Rotate(p.X, p.Y)
			cx, cy := at.X+ox, at.Y+oy
			var hit bool
			if p.IsRectangle() {
				hit = s.HitsRectangle(cx, cy, p.HalfX, p.HalfY, f)
			} else {
				hit = s.HitsCircle(cx, cy, p.Radius)
			}
			if hit {
				buf = append(buf, Hit{Entity: e, Part: p.Entity})
			}
		}
	}
	return buf
}

// ArcParts is SectorParts for the agent's swing: the sector at the agent's position, aimed at c.Intent.Aim, reaching reach over arc degrees, skipping the agent. It returns buf unchanged if there is no space, the agent is unplaced or the aim is the agent's own planar point, and an error for a bad reach or arc.
func (q *Query) ArcParts(c *rules.Context, src PartSource, reach, arc float32, buf []Hit) ([]Hit, error) {
	sp, from, ok := origin(c)
	if !ok {
		return buf, nil
	}
	ax, ay := c.Intent.Aim.X-from.X, c.Intent.Aim.Y-from.Y
	if ax == 0 && ay == 0 {
		return buf, nil
	}
	s, err := NewSector(from, ax, ay, reach, arc)
	if err != nil {
		return buf, err
	}
	return q.SectorParts(sp, src, &s, c.Agent, buf), nil
}
