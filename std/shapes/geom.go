package shapes

import (
	"errors"
	"math"

	"github.com/BemusedVermin/achlydesa-heron/engine/core"
)

// The tests here work in float64 and take and return float32. Every sum of products converts each product to float64 first, which the Go spec says rounds it, so no platform may fuse it into an FMA and decide a hit differently.

// Facing is a direction in the plane as the cosine and sine of its angle from +X; the zero Facing faces +X, and any other is normalised where it is used.
type Facing struct {
	Cos float32 `toml:"cos"`
	Sin float32 `toml:"sin"`
}

// FacingTo returns the unit facing along (x, y); false for a zero or non-finite direction.
func FacingTo(x, y float32) (Facing, bool) {
	c, s, ok := unit(float64(x), float64(y))
	if !ok {
		return Facing{}, false
	}
	return Facing{Cos: float32(c), Sin: float32(s)}, true
}

// Rotate turns (x, y), given in the facing's frame (+X ahead), into the plane's frame.
func (f Facing) Rotate(x, y float32) (float32, float32) {
	c, s := f.axes()
	wx, wy := rotate(c, s, float64(x), float64(y))
	return float32(wx), float32(wy)
}

func (f Facing) axes() (c, s float64) {
	c, s, ok := unit(float64(f.Cos), float64(f.Sin))
	if !ok {
		return 1, 0
	}
	return c, s
}

func unit(x, y float64) (float64, float64, bool) {
	l := math.Hypot(x, y)
	if !(l > 0) || math.IsInf(l, 0) {
		return 0, 0, false
	}
	return x / l, y / l, true
}

func dot(ax, ay, bx, by float64) float64 { return float64(ax*bx) + float64(ay*by) }

// rotate turns (x, y) by the unit vector (c, s).
func rotate(c, s, x, y float64) (float64, float64) {
	return float64(c*x) - float64(s*y), float64(s*x) + float64(c*y)
}

// unrotate turns (x, y) by the inverse of the unit vector (c, s).
func unrotate(c, s, x, y float64) (float64, float64) {
	return float64(c*x) + float64(s*y), float64(c*y) - float64(s*x)
}

func clamp(v, h float64) float64 { return max(-h, min(h, v)) }

// Sector is a closed circular sector in the plane: the points within reach of the apex whose direction from it is within half the arc of the aim. Build it with NewSector and reuse it for every test of one swing.
type Sector struct {
	apex            core.Point
	x, y, ux, uy, r float64
	cosH, sinH      float64
	full            bool
}

// NewSector returns the sector at apex (whose Z only the spatial query uses), aimed along (aimX, aimY) of any non-zero length, reaching reach metres over arc degrees; an arc of 360 or more is a disc. It returns an error for a non-finite apex, a zero or non-finite aim, or a negative or non-finite reach or arc.
func NewSector(apex core.Point, aimX, aimY, reach, arc float32) (Sector, error) {
	if !finite(apex.X) || !finite(apex.Y) {
		return Sector{}, errors.New("shapes: the sector's apex is not finite")
	}
	ux, uy, ok := unit(float64(aimX), float64(aimY))
	if !ok || !finite(aimX) || !finite(aimY) {
		return Sector{}, errors.New("shapes: the sector's aim is zero or not finite")
	}
	if !(reach >= 0) || !finite(reach) {
		return Sector{}, errors.New("shapes: the sector's reach must be a non-negative finite number")
	}
	if !(arc >= 0) || !finite(arc) {
		return Sector{}, errors.New("shapes: the sector's arc must be a non-negative finite number of degrees")
	}
	s := Sector{apex: apex, x: float64(apex.X), y: float64(apex.Y), ux: ux, uy: uy, r: float64(reach)}
	if arc >= 360 {
		s.full = true
		return s, nil
	}
	h := float64(arc) * math.Pi / 360
	s.cosH, s.sinH = math.Cos(h), math.Sin(h)
	return s, nil
}

func finite(v float32) bool { return !math.IsNaN(float64(v)) && !math.IsInf(float64(v), 0) }

// Apex returns the point the sector was built at.
func (s *Sector) Apex() core.Point { return s.apex }

// Reach returns the sector's radius in metres.
func (s *Sector) Reach() float32 { return float32(s.r) }

// edges returns the ends of the sector's two straight sides relative to the apex, turned into a frame rotated by the inverse of (c, s).
func (s *Sector) edges(c, sn float64) (e1x, e1y, e2x, e2y float64) {
	ux, uy := unrotate(c, sn, s.ux, s.uy)
	e1x, e1y = rotate(s.cosH, s.sinH, ux, uy)
	e2x, e2y = rotate(s.cosH, -s.sinH, ux, uy)
	return e1x * s.r, e1y * s.r, e2x * s.r, e2y * s.r
}

// inside reports whether (px, py), relative to the apex, is in the sector whose aim is (ux, uy) in the same frame.
func (s *Sector) inside(px, py, ux, uy float64) bool {
	d2 := dot(px, py, px, py)
	if d2 > s.r*s.r {
		return false
	}
	return s.full || d2 == 0 || dot(px, py, ux, uy) >= math.Sqrt(d2)*s.cosH
}

// HitsCircle reports whether the sector and the closed circle of radius r at (cx, cy) overlap; false for a negative or NaN radius.
func (s *Sector) HitsCircle(cx, cy, r float32) bool {
	if !(r >= 0) {
		return false
	}
	dx, dy, rr := float64(cx)-s.x, float64(cy)-s.y, float64(r)
	d2 := dot(dx, dy, dx, dy)
	if rs := s.r + rr; d2 > rs*rs {
		return false
	}
	if s.full || d2 <= rr*rr || dot(dx, dy, s.ux, s.uy) >= math.Sqrt(d2)*s.cosH {
		return true // apex in the circle, or the centre within the arc's angle and so within r of the sector
	}
	// The centre is outside the arc's angle, so the nearest point of the sector is on one of its straight sides.
	e1x, e1y, e2x, e2y := s.edges(1, 0)
	r2 := rr * rr
	return segmentDistanceSquared(dx, dy, e1x, e1y) <= r2 || segmentDistanceSquared(dx, dy, e2x, e2y) <= r2
}

// segmentDistanceSquared is the squared distance from (px, py) to the segment from the origin to (bx, by).
func segmentDistanceSquared(px, py, bx, by float64) float64 {
	t := 0.0
	if bb := dot(bx, by, bx, by); bb > 0 {
		t = max(0, min(1, dot(px, py, bx, by)/bb))
	}
	dx, dy := px-float64(t*bx), py-float64(t*by)
	return dot(dx, dy, dx, dy)
}

// HitsRectangle reports whether the sector and the closed rectangle centred on (cx, cy) with half extents hx along f and hy across it overlap; false for a negative or NaN half extent.
func (s *Sector) HitsRectangle(cx, cy, hx, hy float32, f Facing) bool {
	if !(hx >= 0) || !(hy >= 0) {
		return false
	}
	c, sn := f.axes()
	X, Y := float64(hx), float64(hy)
	ax, ay := unrotate(c, sn, s.x-float64(cx), s.y-float64(cy)) // the apex in the rectangle's frame
	ex, ey := clamp(ax, X)-ax, clamp(ay, Y)-ay
	d2 := dot(ex, ey, ex, ey)
	if d2 > s.r*s.r {
		return false // the rectangle's nearest point is beyond reach
	}
	if s.full || d2 == 0 {
		return true // a disc within reach, or the apex in the rectangle
	}
	ux, uy := unrotate(c, sn, s.ux, s.uy)
	// Two closed simply connected regions overlap if one holds a point of the other (a corner, or the apex), or their boundaries cross.
	for _, k := range [4][2]float64{{X, Y}, {-X, Y}, {-X, -Y}, {X, -Y}} {
		if s.inside(k[0]-ax, k[1]-ay, ux, uy) {
			return true
		}
	}
	e1x, e1y, e2x, e2y := s.edges(c, sn)
	if segmentBox(ax, ay, e1x, e1y, X, Y) || segmentBox(ax, ay, e2x, e2y, X, Y) {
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
			if b := pb + db; b >= -half && b <= half && dot(da, db, ua, ub) >= minDot {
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

// CircleHitsCircle reports whether the closed circles of radius ar at (ax, ay) and br at (bx, by) overlap; false for a negative or NaN radius.
func CircleHitsCircle(ax, ay, ar, bx, by, br float32) bool {
	if !(ar >= 0) || !(br >= 0) {
		return false
	}
	dx, dy := float64(bx)-float64(ax), float64(by)-float64(ay)
	rs := float64(ar) + float64(br)
	return dot(dx, dy, dx, dy) <= rs*rs
}

// CircleHitsRectangle reports whether the closed circle of radius r at (cx, cy) and the closed rectangle centred on (rx, ry) with half extents hx along f and hy across it overlap; false for a negative or NaN size.
func CircleHitsRectangle(cx, cy, r, rx, ry, hx, hy float32, f Facing) bool {
	if !(r >= 0) || !(hx >= 0) || !(hy >= 0) {
		return false
	}
	c, s := f.axes()
	px, py := unrotate(c, s, float64(cx)-float64(rx), float64(cy)-float64(ry))
	ex, ey := clamp(px, float64(hx))-px, clamp(py, float64(hy))-py
	rr := float64(r)
	return dot(ex, ey, ex, ey) <= rr*rr
}
