// Ported from Box2D v3 (https://github.com/erincatto/box2d), MIT licence, Copyright (c) 2023 Erin Catto: RayCircle is b2RayCastCircle and clipPolygon the radius-zero path of b2RayCastPolygon (src/geometry.c), polygonSeparation is the separating-edge and vertex-region search of b2CollidePolygonAndCircle (src/manifold.c). Adapted to float64 with products rounded against FMA, no asserts, and results returned instead of written to structs. See NOTICE.

package geometry

import "math"

// RayCircle returns the fraction of translation at which a ray from origin enters the circle of radius at centre, and the outward normal there; false if it misses, starts inside, or has zero length.
func RayCircle(origin, translation, centre Vector, radius float64) (float64, Vector, bool) {
	s := origin.Subtract(centre)
	d, l, ok := translation.Normalize()
	if !ok {
		return 0, Vector{}, false
	}
	t := -s.Dot(d)
	c := s.AddScaled(t, d)
	cc, rr := c.Dot(c), float64(radius*radius)
	if cc > rr {
		return 0, Vector{}, false
	}
	fraction := t - math.Sqrt(rr-cc)
	if fraction < 0 || l < fraction {
		return 0, Vector{}, false
	}
	n, _, ok := s.AddScaled(fraction, d).Normalize()
	if !ok {
		n = d.Scale(-1)
	}
	return fraction / l, n, true
}

// clipPolygon clips the segment origin + t*translation, t in [0, maxFraction], to the polygon and returns the interval and the index of the edge it enters by (-1 if it starts inside); false if it misses.
func clipPolygon(origin, translation Vector, vertices, normals *[MaxPolygonVertices]Vector, count int, maxFraction float64) (lower, upper float64, index int, ok bool) {
	lower, upper, index = 0, maxFraction, -1
	for i := range count {
		numerator := normals[i].Dot(vertices[i].Subtract(origin))
		denominator := normals[i].Dot(translation)
		if denominator == 0 {
			if numerator < 0 {
				return 0, 0, -1, false
			}
		} else if denominator < 0 && numerator < float64(lower*denominator) {
			lower, index = numerator/denominator, i
		} else if denominator > 0 && numerator < float64(upper*denominator) {
			upper = numerator / denominator
		}
		if upper < lower {
			return 0, 0, -1, false
		}
	}
	return lower, upper, index, true
}

// polygonSeparation returns the signed distance from point c to the polygon's boundary (negative inside) and the outward normal of the nearest feature.
func polygonSeparation(c Vector, vertices, normals *[MaxPolygonVertices]Vector, count int) (float64, Vector) {
	index, separation := 0, math.Inf(-1)
	for i := range count {
		if s := normals[i].Dot(c.Subtract(vertices[i])); s > separation {
			separation, index = s, i
		}
	}
	v1, v2 := vertices[index], vertices[(index+1)%count]
	const epsilon = 1.1920929e-07 // FLT_EPSILON, as Box2D uses it
	if separation > epsilon {
		edge := v2.Subtract(v1)
		u1, u2 := c.Subtract(v1).Dot(edge), c.Subtract(v2).Dot(edge.Scale(-1))
		switch {
		case u1 < 0 || edge.Dot(edge) == 0:
			if n, l, ok := c.Subtract(v1).Normalize(); ok {
				return l, n
			}
		case u2 < 0:
			if n, l, ok := c.Subtract(v2).Normalize(); ok {
				return l, n
			}
		}
	}
	return separation, normals[index]
}

// Separation returns the gap between a circle of radius at centre and collider c (negative when they overlap) and the unit normal from c toward the circle; ok false if c has no shape. Coincident circle centres give the normal along fallback (a move's direction, so it reads as moving apart), or +X for a zero fallback.
func Separation(centre Vector, radius float64, c *Collider, fallback Vector) (float64, Vector, bool) {
	switch c.Shape.kind {
	case KindCircle:
		n, l, ok := centre.Subtract(c.Position).Normalize()
		if !ok {
			if n, _, ok = fallback.Normalize(); !ok {
				n = Vector{1, 0}
			}
		}
		return l - radius - c.Shape.radius, n, true
	case KindBox, KindPolygon:
		var vertices, normals [MaxPolygonVertices]Vector
		count := c.Outline(&vertices, &normals)
		s, n := polygonSeparation(centre, &vertices, &normals, count)
		return s - radius, n, true
	}
	return 0, Vector{}, false
}

// Contains reports whether p is inside c or on its boundary.
func Contains(c *Collider, p Vector) bool {
	gap, _, ok := Separation(p, 0, c, Vector{1, 0})
	return ok && gap <= 0
}

// CastRay returns the fraction of d at which the segment from + t*d, t in [0, 1], enters c and c's outward normal there; false if it misses or starts inside.
func CastRay(from, d Vector, c *Collider) (float64, Vector, bool) {
	if c.Shape.kind == KindCircle {
		return RayCircle(from, d, c.Position, c.Shape.radius)
	}
	var vertices, normals [MaxPolygonVertices]Vector
	count := c.Outline(&vertices, &normals)
	lower, _, index, ok := clipPolygon(from, d, &vertices, &normals, count, 1)
	if !ok || index < 0 {
		return 0, Vector{}, false
	}
	return lower, normals[index], true
}

// Crosses reports whether the segment from + t*d, t in [0, 1], passes through c's inside.
func Crosses(from, d Vector, c *Collider) bool {
	if c.Shape.kind == KindCircle {
		t := 0.0
		if dd := d.Dot(d); dd > 0 {
			t = max(0, min(1, c.Position.Subtract(from).Dot(d)/dd))
		}
		off := from.AddScaled(t, d).Subtract(c.Position)
		return off.Dot(off) < float64(c.Shape.radius*c.Shape.radius)
	}
	var vertices, normals [MaxPolygonVertices]Vector
	count := c.Outline(&vertices, &normals)
	lower, upper, _, ok := clipPolygon(from, d, &vertices, &normals, count, 1)
	if !ok || !(upper > lower) {
		return false
	}
	gap, _ := polygonSeparation(from.AddScaled((lower+upper)/2, d), &vertices, &normals, count)
	return gap < 0
}
