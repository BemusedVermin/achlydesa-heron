package geometry

import (
	"errors"
	"fmt"
	"math"
)

// ShapeKind says which shape a Shape is; the zero kind is no shape, which nothing touches.
type ShapeKind uint8

const (
	// KindCircle is a disc of Radius about the collider's position.
	KindCircle ShapeKind = iota + 1
	// KindBox is a rectangle of half extents about the position, turned by the collider's Facing.
	KindBox
	// KindPolygon is a convex polygon about the position, turned by the collider's Facing.
	KindPolygon
)

// MaxPolygonVertices is the most vertices a Polygon may have.
const MaxPolygonVertices = 8

// Polygon is a convex polygon's vertices counter-clockwise and its outward edge normals, local to its collider; build it once with NewPolygon and share it between colliders.
type Polygon struct {
	count    int
	vertices [MaxPolygonVertices]Vector
	normals  [MaxPolygonVertices]Vector
	extent   float64
}

// NewPolygon checks that vertices form a convex polygon wound counter-clockwise, with 3 to MaxPolygonVertices finite vertices and no zero-length edge, and returns it.
func NewPolygon(vertices []Vector) (*Polygon, error) {
	n := len(vertices)
	if n < 3 || n > MaxPolygonVertices {
		return nil, fmt.Errorf("physics: a polygon needs 3 to %d vertices, got %d", MaxPolygonVertices, n)
	}
	p := &Polygon{count: n}
	for i, v := range vertices {
		if !v.Finite() {
			return nil, errors.New("physics: a polygon vertex is not finite")
		}
		p.vertices[i] = v
		p.extent = max(p.extent, v.Length())
	}
	for i := range n {
		a, b, c := vertices[i], vertices[(i+1)%n], vertices[(i+2)%n]
		normal, _, ok := Vector{b.Y - a.Y, a.X - b.X}.Normalize()
		if !ok {
			return nil, errors.New("physics: a polygon has a zero-length edge")
		}
		if b.Subtract(a).Cross(c.Subtract(b)) <= 0 {
			return nil, errors.New("physics: a polygon must be convex and counter-clockwise")
		}
		p.normals[i] = normal
	}
	return p, nil
}

// Shape is a collider's outline about its position; build it with NewCircle, NewBox or NewPolygonShape.
type Shape struct {
	kind         ShapeKind
	radius       float64
	halfX, halfY float64
	polygon      *Polygon
}

// NewCircle returns a disc of radius metres; zero is a point. An error for a negative or non-finite radius.
func NewCircle(radius float64) (Shape, error) {
	if !(radius >= 0) || math.IsInf(radius, 0) {
		return Shape{}, fmt.Errorf("physics: a circle's radius must be a non-negative finite number, got %v", radius)
	}
	return Shape{kind: KindCircle, radius: radius}, nil
}

// NewBox returns a rectangle of half extents halfX along the collider's facing and halfY across it. An error for a negative or non-finite half extent.
func NewBox(halfX, halfY float64) (Shape, error) {
	if !(halfX >= 0) || !(halfY >= 0) || math.IsInf(halfX, 0) || math.IsInf(halfY, 0) {
		return Shape{}, fmt.Errorf("physics: a box's half extents must be non-negative finite numbers, got %v, %v", halfX, halfY)
	}
	return Shape{kind: KindBox, halfX: halfX, halfY: halfY}, nil
}

// NewPolygonShape returns the shape of a polygon; an error for a nil one.
func NewPolygonShape(p *Polygon) (Shape, error) {
	if p == nil {
		return Shape{}, errors.New("physics: no polygon")
	}
	return Shape{kind: KindPolygon, polygon: p}, nil
}

// Kind returns which shape it is.
func (s Shape) Kind() ShapeKind { return s.kind }

// Radius returns a circle's radius, else 0.
func (s Shape) Radius() float64 { return s.radius }

// HalfExtents returns a box's half extents, else 0, 0.
func (s Shape) HalfExtents() (float64, float64) { return s.halfX, s.halfY }

// Extent returns how far the shape reaches from its position.
func (s Shape) Extent() float64 {
	switch s.kind {
	case KindCircle:
		return s.radius
	case KindBox:
		return math.Hypot(s.halfX, s.halfY)
	case KindPolygon:
		return s.polygon.extent
	}
	return 0
}

// Layers is a set of up to 32 collision layers, which the consumer names; a collider is in its Layers, and a move or query meets only colliders in its mask.
type Layers uint32

// Collider is one shape in the world: a body, a hitbox or a terrain cell alike. Key orders colliders canonically where order matters (ties in a sweep, the planes of a slide); give each collider a distinct one.
type Collider struct {
	Position Vector
	Facing   Facing
	Shape    Shape
	Level    int32
	Layers   Layers
	Key      uint64
}

// Valid reports whether the collider can touch anything: a shape and a finite position.
func (c *Collider) Valid() bool { return c.Shape.kind != 0 && c.Position.Finite() }

// Outline writes the collider's polygon (a box or a polygon) into vertices and normals in world space and returns the vertex count; 0 for a circle.
func (c *Collider) Outline(vertices, normals *[MaxPolygonVertices]Vector) int {
	switch c.Shape.kind {
	case KindBox:
		r := c.Facing.axes()
		hx, hy := c.Shape.halfX, c.Shape.halfY
		corners := [4]Vector{{hx, -hy}, {hx, hy}, {-hx, hy}, {-hx, -hy}}
		axes := [4]Vector{{1, 0}, {0, 1}, {-1, 0}, {0, -1}}
		for i := range 4 {
			vertices[i] = c.Position.Add(rotate(r, corners[i]))
			normals[i] = rotate(r, axes[i])
		}
		return 4
	case KindPolygon:
		p := c.Shape.polygon
		if c.Facing == (Facing{}) || c.Facing == (Facing{Cos: 1}) {
			for i := range p.count {
				vertices[i] = c.Position.Add(p.vertices[i])
				normals[i] = p.normals[i]
			}
			return p.count
		}
		r := c.Facing.axes()
		for i := range p.count {
			vertices[i] = c.Position.Add(rotate(r, p.vertices[i]))
			normals[i] = rotate(r, p.normals[i])
		}
		return p.count
	}
	return 0
}
