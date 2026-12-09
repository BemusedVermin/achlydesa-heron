// SolvePlanes is ported from b2SolvePlanes in Box2D v3 (https://github.com/erincatto/box2d, src/mover.c), MIT licence, Copyright (c) 2025 Erin Catto. Adapted: float64 with products rounded against FMA; a plane's offset is how far the move may still approach SkinWidth, eased out from within SkinWidth but never pushed out of a deeper overlap, so Box2D's slop and push limit drop out; the pass count and tolerance are the caller's. sweepRounded composes geometry's Box2D ports as in the collision-survey prototype. See NOTICE.

// Package movement is the maths of a moving circle: when a swept circle first touches a collider, and the plane solver that turns a blocked move into a slide.
package movement

import (
	"math"

	"github.com/BemusedVermin/achlydesa-heron/physics/geometry"
)

// Plane is one contact of a slide: the move may go no further toward it than Offset along -Normal.
type Plane struct {
	Normal geometry.Vector
	Offset float64
	push   float64
}

// SolvePlanes returns the delta nearest target that keeps n·delta >= -offset for every plane, by projected Gauss-Seidel over accumulated pushes.
func SolvePlanes(target geometry.Vector, planes []Plane, iterations int, tolerance float64) geometry.Vector {
	for i := range planes {
		planes[i].push = 0
	}
	delta := target
	for range iterations {
		total := 0.0
		for i := range planes {
			p := &planes[i]
			separation := p.Normal.Dot(delta) + p.Offset
			accumulated := p.push
			p.push = max(0, p.push-separation)
			push := p.push - accumulated
			delta = delta.AddScaled(push, p.Normal)
			total += math.Abs(push)
		}
		if total < tolerance {
			break
		}
	}
	return delta
}

// Cast returns the fraction of translation at which a circle of radius moving from origin first touches c, and the normal there. A circle already overlapping c touches it at once if it moves closer and never if it moves apart, so overlaps may separate but never deepen.
func Cast(origin, translation geometry.Vector, radius float64, c *geometry.Collider) (float64, geometry.Vector, bool) {
	gap, n, ok := geometry.Separation(origin, radius, c, translation)
	if !ok {
		return 0, geometry.Vector{}, false
	}
	if gap < 0 {
		if n.Dot(translation) < 0 {
			return 0, n, true
		}
		return 0, geometry.Vector{}, false
	}
	var t float64
	var normal geometry.Vector
	if c.Shape.Kind() == geometry.KindCircle {
		t, normal, ok = geometry.RayCircle(origin, translation, c.Position, radius+c.Shape.Radius())
	} else {
		var vertices, normals [geometry.MaxPolygonVertices]geometry.Vector
		count := c.Outline(&vertices, &normals)
		t, normal, ok = sweepRounded(origin, translation, radius, &vertices, &normals, count)
	}
	if !ok && n.Dot(translation) < 0 && gap <= 1e-12*(1+math.Abs(origin.X)+math.Abs(origin.Y)) {
		return 0, n, true // touching: rounding may put the start a hair inside, where the sweep sees no entry
	}
	return t, normal, ok
}

// sweepRounded returns the fraction of translation at which a circle of radius from origin first touches the polygon, and the normal there; false if it does not within the translation. The circle must start clear of the polygon.
func sweepRounded(origin, translation geometry.Vector, radius float64, vertices, normals *[geometry.MaxPolygonVertices]geometry.Vector, count int) (float64, geometry.Vector, bool) {
	best, normal, hit := 2.0, geometry.Vector{}, false
	for i := range count {
		a, b, n := vertices[i], vertices[(i+1)%count], normals[i]
		if den := n.Dot(translation); den < 0 {
			t := (n.Dot(origin.Subtract(a)) - radius) / -den
			if t >= 0 && t < best {
				h := origin.AddScaled(t, translation)
				e := b.Subtract(a)
				if u := h.Subtract(a).Dot(e); u >= 0 && u <= e.Dot(e) {
					best, normal, hit = t, n, true
				}
			}
		}
		if t, n, ok := geometry.RayCircle(origin, translation, a, radius); ok && t < best {
			best, normal, hit = t, n, true
		}
	}
	if !hit || best > 1 {
		return 0, geometry.Vector{}, false
	}
	return best, normal, true
}
