package geometry

import (
	"errors"
	"math"
)

// Sector is a closed circular sector in the plane: the points within reach of the apex whose direction from it is within half the arc of the aim. Build it with NewSector and reuse it for every test of one swing.
type Sector struct {
	apex            Point
	x, y, ux, uy, r float64
	cosH, sinH      float64
	full            bool
}

// NewSector returns the sector at apex (whose Z only a spatial query uses), aimed along (aimX, aimY) of any non-zero length, reaching reach metres over arc degrees; an arc of 360 or more is a disc. It returns an error for a non-finite apex, a zero or non-finite aim, or a negative or non-finite reach or arc.
func NewSector(apex Point, aimX, aimY, reach, arc float32) (Sector, error) {
	if !finite(apex.X) || !finite(apex.Y) {
		return Sector{}, errors.New("physics: the sector's apex is not finite")
	}
	u, _, ok := Vector{float64(aimX), float64(aimY)}.Normalize()
	if !ok || !finite(aimX) || !finite(aimY) {
		return Sector{}, errors.New("physics: the sector's aim is zero or not finite")
	}
	if !(reach >= 0) || !finite(reach) {
		return Sector{}, errors.New("physics: the sector's reach must be a non-negative finite number")
	}
	if !(arc >= 0) || !finite(arc) {
		return Sector{}, errors.New("physics: the sector's arc must be a non-negative finite number of degrees")
	}
	s := Sector{apex: apex, x: float64(apex.X), y: float64(apex.Y), ux: u.X, uy: u.Y, r: float64(reach)}
	if arc >= 360 {
		s.full = true
		return s, nil
	}
	h := float64(arc) * math.Pi / 360
	s.cosH, s.sinH = math.Cos(h), math.Sin(h)
	return s, nil
}

// Apex returns the point the sector was built at.
func (s *Sector) Apex() Point { return s.apex }

// Reach returns the sector's radius in metres.
func (s *Sector) Reach() float32 { return float32(s.r) }

func ddot(ax, ay, bx, by float64) float64 { return float64(ax*bx) + float64(ay*by) }

func clamp(v, h float64) float64 { return max(-h, min(h, v)) }

// edges returns the ends of the sector's two straight sides relative to the apex, turned into a frame rotated by the inverse of r.
func (s *Sector) edges(r Vector) (e1, e2 Vector) {
	u := unrotate(r, Vector{s.ux, s.uy})
	e1 = rotate(Vector{s.cosH, s.sinH}, u)
	e2 = rotate(Vector{s.cosH, -s.sinH}, u)
	return e1.Scale(s.r), e2.Scale(s.r)
}

// inside reports whether (px, py), relative to the apex, is in the sector whose aim is (ux, uy) in the same frame.
func (s *Sector) inside(px, py, ux, uy float64) bool {
	d2 := ddot(px, py, px, py)
	if d2 > s.r*s.r {
		return false
	}
	return s.full || d2 == 0 || ddot(px, py, ux, uy) >= math.Sqrt(d2)*s.cosH
}

// Hits reports whether the sector and the collider's shape overlap; false for a collider with no shape or a non-finite position.
func (s *Sector) Hits(c *Collider) bool {
	if !c.Valid() {
		return false
	}
	switch c.Shape.kind {
	case KindCircle:
		return s.hitsCircle(c.Position.X, c.Position.Y, c.Shape.radius)
	case KindBox:
		return s.hitsBox(c.Position.X, c.Position.Y, c.Shape.halfX, c.Shape.halfY, c.Facing)
	}
	var vertices, normals [MaxPolygonVertices]Vector
	count := c.Outline(&vertices, &normals)
	return s.hitsPolygon(&vertices, &normals, count)
}

// HitsCircle reports whether the sector and the closed circle of radius r at (cx, cy) overlap; false for a negative or NaN radius.
func (s *Sector) HitsCircle(cx, cy, r float32) bool {
	return s.hitsCircle(float64(cx), float64(cy), float64(r))
}

func (s *Sector) hitsCircle(cx, cy, rr float64) bool {
	if !(rr >= 0) {
		return false
	}
	dx, dy := cx-s.x, cy-s.y
	d2 := ddot(dx, dy, dx, dy)
	if rs := s.r + rr; d2 > rs*rs {
		return false
	}
	if s.full || d2 <= rr*rr || ddot(dx, dy, s.ux, s.uy) >= math.Sqrt(d2)*s.cosH {
		return true // apex in the circle, or the centre within the arc's angle and so within r of the sector
	}
	// The centre is outside the arc's angle, so the nearest point of the sector is on one of its straight sides.
	e1, e2 := s.edges(Vector{1, 0})
	r2 := rr * rr
	return segmentDistanceSquared(dx, dy, e1.X, e1.Y) <= r2 || segmentDistanceSquared(dx, dy, e2.X, e2.Y) <= r2
}

// segmentDistanceSquared is the squared distance from (px, py) to the segment from the origin to (bx, by).
func segmentDistanceSquared(px, py, bx, by float64) float64 {
	t := 0.0
	if bb := ddot(bx, by, bx, by); bb > 0 {
		t = max(0, min(1, ddot(px, py, bx, by)/bb))
	}
	dx, dy := px-float64(t*bx), py-float64(t*by)
	return ddot(dx, dy, dx, dy)
}

// HitsRectangle reports whether the sector and the closed rectangle centred on (cx, cy) with half extents hx along f and hy across it overlap; false for a negative or NaN half extent.
func (s *Sector) HitsRectangle(cx, cy, hx, hy float32, f Facing) bool {
	return s.hitsBox(float64(cx), float64(cy), float64(hx), float64(hy), f)
}

func (s *Sector) hitsBox(cx, cy, X, Y float64, f Facing) bool {
	if !(X >= 0) || !(Y >= 0) {
		return false
	}
	r := f.axes()
	a := unrotate(r, Vector{s.x - cx, s.y - cy}) // the apex in the rectangle's frame
	ax, ay := a.X, a.Y
	ex, ey := clamp(ax, X)-ax, clamp(ay, Y)-ay
	d2 := ddot(ex, ey, ex, ey)
	if d2 > s.r*s.r {
		return false // the rectangle's nearest point is beyond reach
	}
	if s.full || d2 == 0 {
		return true // a disc within reach, or the apex in the rectangle
	}
	u := unrotate(r, Vector{s.ux, s.uy})
	ux, uy := u.X, u.Y
	// Two closed simply connected regions overlap if one holds a point of the other (a corner, or the apex), or their boundaries cross.
	for _, k := range [4][2]float64{{X, Y}, {-X, Y}, {-X, -Y}, {X, -Y}} {
		if s.inside(k[0]-ax, k[1]-ay, ux, uy) {
			return true
		}
	}
	e1, e2 := s.edges(r)
	if segmentBox(ax, ay, e1.X, e1.Y, X, Y) || segmentBox(ax, ay, e2.X, e2.Y, X, Y) {
		return true
	}
	// The arc against each side of the rectangle: where the circle of reach meets the side's line, within the side and within the arc's angle.
	r2, minDot := s.r*s.r, s.r*s.cosH
	for _, side := range [4][3]float64{{X, Y, 0}, {-X, Y, 0}, {Y, X, 1}, {-Y, X, 1}} {
		at, half, across := side[0], side[1], side[2] == 1
		pa, pb, ua, ub := ax, ay, ux, uy // a along the side's normal, b along the side
		if across {
			pa, pb, ua, ub = ay, ax, uy, ux
		}
		da := at - pa
		rem := r2 - float64(da*da)
		if rem < 0 {
			continue
		}
		sq := math.Sqrt(rem)
		for _, db := range [2]float64{sq, -sq} {
			if b := pb + db; b >= -half && b <= half && ddot(da, db, ua, ub) >= minDot {
				return true
			}
		}
	}
	return false
}

// segmentBox reports whether the segment from (px, py) along (dx, dy) meets the closed box [-X, X] by [-Y, Y].
func segmentBox(px, py, dx, dy, X, Y float64) bool {
	t0, t1 := 0.0, 1.0
	for _, a := range [2][3]float64{{px, dx, X}, {py, dy, Y}} {
		p, d, h := a[0], a[1], a[2]
		if d == 0 {
			if p < -h || p > h {
				return false
			}
			continue
		}
		lo, hi := (-h-p)/d, (h-p)/d
		if lo > hi {
			lo, hi = hi, lo
		}
		t0, t1 = max(t0, lo), min(t1, hi)
		if t0 > t1 {
			return false
		}
	}
	return true
}

// hitsPolygon is hitsBox for a convex polygon in world space, by the same four tests.
func (s *Sector) hitsPolygon(vertices, normals *[MaxPolygonVertices]Vector, count int) bool {
	apex := Vector{s.x, s.y}
	gap, _ := polygonSeparation(apex, vertices, normals, count)
	if gap > s.r {
		return false
	}
	if s.full || gap <= 0 {
		return true
	}
	for i := range count {
		v := vertices[i].Subtract(apex)
		if s.inside(v.X, v.Y, s.ux, s.uy) {
			return true
		}
	}
	e1, e2 := s.edges(Vector{1, 0})
	for _, e := range [2]Vector{e1, e2} {
		if _, _, _, ok := clipPolygon(apex, e, vertices, normals, count, 1); ok {
			return true
		}
	}
	r2, minDot := s.r*s.r, s.r*s.cosH
	for i := range count {
		a, b := vertices[i].Subtract(apex), vertices[(i+1)%count].Subtract(apex)
		e := b.Subtract(a)
		ee := e.Dot(e)
		if ee == 0 {
			continue
		}
		// Points a + t*e at distance r: ee t² + 2 (a·e) t + a·a - r² = 0.
		ae := a.Dot(e)
		disc := float64(ae*ae) - float64(ee*(a.Dot(a)-r2))
		if disc < 0 {
			continue
		}
		sq := math.Sqrt(disc)
		for _, t := range [2]float64{(-ae - sq) / ee, (-ae + sq) / ee} {
			if p := a.AddScaled(t, e); t >= 0 && t <= 1 && ddot(p.X, p.Y, s.ux, s.uy) >= minDot {
				return true
			}
		}
	}
	return false
}

// CircleHitsCircle reports whether the closed circles of radius ar at (ax, ay) and br at (bx, by) overlap; false for a negative or NaN radius.
func CircleHitsCircle(ax, ay, ar, bx, by, br float32) bool {
	if !(ar >= 0) || !(br >= 0) {
		return false
	}
	dx, dy := float64(bx)-float64(ax), float64(by)-float64(ay)
	rs := float64(ar) + float64(br)
	return ddot(dx, dy, dx, dy) <= rs*rs
}

// CircleHitsRectangle reports whether the closed circle of radius r at (cx, cy) and the closed rectangle centred on (rx, ry) with half extents hx along f and hy across it overlap; false for a negative or NaN size.
func CircleHitsRectangle(cx, cy, r, rx, ry, hx, hy float32, f Facing) bool {
	if !(r >= 0) || !(hx >= 0) || !(hy >= 0) {
		return false
	}
	p := unrotate(f.axes(), Vector{float64(cx) - float64(rx), float64(cy) - float64(ry)})
	ex, ey := clamp(p.X, float64(hx))-p.X, clamp(p.Y, float64(hy))-p.Y
	rr := float64(r)
	return ddot(ex, ey, ex, ey) <= rr*rr
}
