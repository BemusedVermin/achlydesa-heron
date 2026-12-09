// Package geometry is the physics module's planar maths: vectors, points and facings, collider shapes, the Box2D contact routines between them, and sectors.
package geometry

import "math"

// Vector is a planar vector in metres.
type Vector struct{ X, Y float64 }

// Point is a position as a space stores it: planar metres and a level in Z.
type Point struct{ X, Y, Z float32 }

// Planar returns the point's X and Y as a Vector.
func (p Point) Planar() Vector { return Vector{float64(p.X), float64(p.Y)} }

// Level returns the level the point's Z rounds to.
func (p Point) Level() int32 { return LevelOf(p.Z) }

// LevelOf rounds a Z to its level.
func LevelOf(z float32) int32 { return int32(math.Round(float64(z))) }

// Add returns a + b.
func (a Vector) Add(b Vector) Vector { return Vector{a.X + b.X, a.Y + b.Y} }

// Subtract returns a - b.
func (a Vector) Subtract(b Vector) Vector { return Vector{a.X - b.X, a.Y - b.Y} }

// Scale returns a times s.
func (a Vector) Scale(s float64) Vector { return Vector{float64(a.X * s), float64(a.Y * s)} }

// AddScaled returns a + s*b, each product rounded to float64.
func (a Vector) AddScaled(s float64, b Vector) Vector {
	return Vector{a.X + float64(s*b.X), a.Y + float64(s*b.Y)}
}

// Dot rounds each product to float64 so no platform fuses it into an FMA; every sum of products in the physics module does the same.
func (a Vector) Dot(b Vector) float64 { return float64(a.X*b.X) + float64(a.Y*b.Y) }

// Cross returns the z of the cross product of a and b.
func (a Vector) Cross(b Vector) float64 { return float64(a.X*b.Y) - float64(a.Y*b.X) }

// Length returns the vector's length.
func (a Vector) Length() float64 { return math.Sqrt(a.Dot(a)) }

// Finite reports whether both components are finite.
func (a Vector) Finite() bool { return Finite(a.X) && Finite(a.Y) }

// Normalize returns a unit vector along a and a's length; false for a zero or non-finite a.
func (a Vector) Normalize() (Vector, float64, bool) {
	l := a.Length()
	if !(l > 0) || math.IsInf(l, 0) {
		return Vector{}, 0, false
	}
	return Vector{a.X / l, a.Y / l}, l, true
}

// Finite reports whether v is neither NaN nor infinite.
func Finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

func finite(v float32) bool { return Finite(float64(v)) }

// Facing is a direction in the plane as the cosine and sine of its angle from +X; the zero Facing faces +X, and any other is normalised where it is used. Template `facing = { cos = 0, sin = 1 }`.
type Facing struct {
	Cos float32 `toml:"cos"`
	Sin float32 `toml:"sin"`
}

// FacingTo returns the unit facing along (x, y); false for a zero or non-finite direction.
func FacingTo(x, y float32) (Facing, bool) {
	u, _, ok := Vector{float64(x), float64(y)}.Normalize()
	if !ok {
		return Facing{}, false
	}
	return Facing{Cos: float32(u.X), Sin: float32(u.Y)}, true
}

// Rotate turns (x, y), given in the facing's frame (+X ahead), into the plane's frame.
func (f Facing) Rotate(x, y float32) (float32, float32) {
	w := rotate(f.axes(), Vector{float64(x), float64(y)})
	return float32(w.X), float32(w.Y)
}

// axes returns the facing as a unit vector, +X for the zero or a non-finite facing.
func (f Facing) axes() Vector {
	u, _, ok := Vector{float64(f.Cos), float64(f.Sin)}.Normalize()
	if !ok {
		return Vector{1, 0}
	}
	return u
}

// rotate turns v by the unit vector r.
func rotate(r, v Vector) Vector {
	return Vector{float64(r.X*v.X) - float64(r.Y*v.Y), float64(r.Y*v.X) + float64(r.X*v.Y)}
}

// unrotate turns v by the inverse of the unit vector r.
func unrotate(r, v Vector) Vector {
	return Vector{float64(r.X*v.X) + float64(r.Y*v.Y), float64(r.X*v.Y) - float64(r.Y*v.X)}
}

// Follow returns where a part sits whose centre is offset (x, y) from its anchor in the anchor's frame: the anchor plus the offset turned by facing, in float32 as Facing.Rotate gives it, on the anchor's level.
func Follow(anchor Point, facing Facing, x, y float32) Point {
	ox, oy := facing.Rotate(x, y)
	return Point{X: anchor.X + ox, Y: anchor.Y + oy, Z: anchor.Z}
}

// Step returns how far a body moving along heading (any length) at speed metres per second goes in one tick of a ticksPerSecond simulation; false for a zero or non-finite heading, a speed not above zero, or a bad tick rate.
func Step(headingX, headingY, speed, ticksPerSecond float32) (Vector, bool) {
	if !(speed > 0) || !(ticksPerSecond > 0) || !finite(speed) || !finite(ticksPerSecond) {
		return Vector{}, false
	}
	u, _, ok := Vector{float64(headingX), float64(headingY)}.Normalize()
	if !ok {
		return Vector{}, false
	}
	return u.Scale(float64(speed) / float64(ticksPerSecond)), true
}
