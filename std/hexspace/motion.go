package hexspace

import (
	"github.com/BemusedVermin/achlydesa-heron/engine/core"
	"github.com/BemusedVermin/achlydesa-heron/engine/world"
	"github.com/BemusedVermin/achlydesa-heron/physics/geometry"
)

// The physics layers hexspace puts its colliders in.
const (
	layerTerrain geometry.Layers = 1 << iota
	layerSolid
)

// terrain is the space's solid cells as a physics.StaticSource: generated on demand like every chunk read, never stored by the physics.
type terrain struct{ sp *Space }

// Static appends a hexagon collider for every solid cell on layer whose hexagon may reach into the box.
func (t terrain) Static(layer int32, minimum, maximum geometry.Vector, buf []geometry.Collider) []geometry.Collider {
	sp := t.sp
	g := &sp.g
	x0, y0, x1, y1 := minimum.X, minimum.Y, maximum.X, maximum.Y
	if g.flat {
		x0, y0, x1, y1 = y0, x0, y1, x1
	}
	r0 := ceilCoordinate(((y0 - g.circum) * g.perRow))
	r1 := floorCoordinate(((y1 + g.circum) * g.perRow))
	reach := float64(g.circum * g.circum)
	for r := r0; r <= r1; r++ {
		shift := float64(g.apothem * float64(r))
		y := float64(g.rowStep * float64(r))
		dy := 0.0
		if y < y0 {
			dy = y0 - y
		} else if y > y1 {
			dy = y - y1
		}
		q0 := ceilCoordinate(((x0 - g.circum - shift) * g.perAcross))
		q1 := floorCoordinate(((x1 + g.circum - shift) * g.perAcross))
		for q := q0; q <= q1; q++ {
			x := float64(g.across*float64(q)) + shift
			dx := 0.0
			if x < x0 {
				dx = x0 - x
			} else if x > x1 {
				dx = x - x1
			}
			if float64(dx*dx)+float64(dy*dy) > reach || !sp.solid(q, r, layer) {
				continue // the hexagon's circumcircle misses the box, or the cell is open
			}
			at := geometry.Vector{X: x, Y: y}
			if g.flat {
				at.X, at.Y = y, x
			}
			buf = append(buf, geometry.Collider{Position: at, Shape: sp.hexagon, Level: layer, Layers: layerTerrain, Key: uint64(pack(q, r, layer))})
		}
	}
	return buf
}

// floorCoordinate and ceilCoordinate round v down or up to a coordinate within MinCoordinate..MaxCoordinate; NaN gives 0.
func floorCoordinate(v float64) int32 {
	if !(v > MinCoordinate) || !(v < MaxCoordinate) {
		return clampCoordinate(v)
	}
	f := int32(v)
	if float64(f) > v {
		f--
	}
	return f
}

func ceilCoordinate(v float64) int32 {
	if !(v > MinCoordinate) || !(v < MaxCoordinate) {
		return clampCoordinate(v)
	}
	f := int32(v)
	if float64(f) < v {
		f++
	}
	return f
}

func clampCoordinate(v float64) int32 {
	if v != v {
		return 0
	}
	return int32(max(MinCoordinate, min(MaxCoordinate, v)))
}

// blocked reports whether a circle of radius at (x, y) on layer overlaps a solid cell; touching is not overlapping.
func (sp *Space) blocked(x, y float32, layer int32, radius float32) bool {
	return sp.bodies.OverlapCircle(layer, geometry.Vector{X: float64(x), Y: float64(y)}, float64(radius), layerTerrain, -1)
}

// solidSet is one motion pass's solid bodies, by their index in the physics world: their entities, and the Heading and Speed of each that may move this pass.
type solidSet struct {
	entities []core.Entity
	moves    []bool // false for a body that only blocks
	heading  []Heading
	speed    []Speed
}

func (sp *Space) addSolid(e core.Entity, p geometry.Point, b *Body, heading *Heading, speed *Speed) {
	ss := &sp.solids
	shape, _ := geometry.NewCircle(float64(b.radius)) // a decoded radius is never negative
	sp.bodies.Add(geometry.Collider{Position: p.Planar(), Shape: shape, Level: layerOf(p.Z), Layers: layerSolid, Key: uint64(len(ss.entities))})
	ss.entities = append(ss.entities, e)
	moves := heading != nil && speed != nil
	ss.moves = append(ss.moves, moves)
	if moves {
		ss.heading, ss.speed = append(ss.heading, *heading), append(ss.speed, *speed)
	} else {
		ss.heading, ss.speed = append(ss.heading, Heading{}), append(ss.speed, 0)
	}
}

// motion moves each body along its Heading at its Speed, then puts each part at its owner, queuing a Position for a part that has none yet.
func (sp *Space) motion(s *world.World) {
	sp.refreshFlags()
	for e, row := range world.Query4(s, sp.Position, sp.Body, sp.Heading, sp.Speed) {
		if sp.Solid.Has(s, e) {
			continue // moved below, one at a time in index order
		}
		pos := &row.A.p
		delta, ok := geometry.Step(row.C.X, row.C.Y, float32(*row.D), sp.config.TicksPerSecond)
		if !ok {
			continue
		}
		shape, _ := geometry.NewCircle(float64(row.B.radius))
		c := geometry.Collider{Position: pos.Planar(), Shape: shape, Level: layerOf(pos.Z)}
		sp.bodies.Sweep(&c, -1, delta, layerTerrain)
		pos.X, pos.Y = float32(c.Position.X), float32(c.Position.Y)
	}
	sp.moveSolids(s)
	for e := range world.Query1(s, sp.BodyPart) {
		if sp.Body.Has(s, e) {
			continue // a part with a Body moves itself
		}
		o, at, ok := sp.anchor(s, e)
		if !ok {
			continue
		}
		if hb := sp.Hitbox.Get(s, e); hb != nil {
			at = geometry.Follow(at, sp.facing(s, o), hb.X, hb.Y)
		}
		if p := sp.Position.Get(s, e); p != nil {
			p.p = at
		} else {
			_ = sp.Position.Add(s, e, Position{p: at}) // only fails on a core table or a foreign handle
		}
	}
}

// moveSolids moves the solid bodies one at a time in index order (the spatial index's order as of its last pass, which Snapshot keeps), each against terrain and the others' positions as moved so far; a solid body not yet indexed (spawned since the last index pass) blocks but first moves the tick after.
func (sp *Space) moveSolids(s *world.World) {
	ss := &sp.solids
	ss.entities, ss.moves, ss.heading, ss.speed = ss.entities[:0], ss.moves[:0], ss.heading[:0], ss.speed[:0]
	w := sp.bodies
	w.Reset()
	var unindexed bool
	n := 0
	for e, row := range world.Query3(s, sp.Position, sp.Body, sp.Solid) {
		n++
		unindexed = unindexed || sp.indexed(e, row.A.p) < 0
	}
	if n == 0 {
		return
	}
	for i, e := range sp.entities {
		if !sp.index.Alive(int32(i)) || !sp.Solid.Has(s, e) {
			continue
		}
		b := sp.Body.Get(s, e)
		if b == nil {
			continue
		}
		if p := sp.Position.Get(s, e); p != nil {
			sp.addSolid(e, p.p, b, sp.Heading.Get(s, e), sp.Speed.Get(s, e))
		}
	}
	if unindexed {
		for e, row := range world.Query3(s, sp.Position, sp.Body, sp.Solid) {
			if sp.indexed(e, row.A.p) < 0 {
				sp.addSolid(e, row.A.p, row.B, nil, nil)
			}
		}
	}
	w.Build()
	for i, e := range ss.entities {
		if !ss.moves[i] {
			continue
		}
		delta, ok := geometry.Step(ss.heading[i].X, ss.heading[i].Y, float32(ss.speed[i]), sp.config.TicksPerSecond)
		if !ok {
			continue
		}
		w.MoveBody(int32(i), delta, layerTerrain|layerSolid)
		b, _ := w.Body(int32(i))
		x, y := float32(b.Position.X), float32(b.Position.Y)
		w.SetPosition(int32(i), geometry.Vector{X: float64(x), Y: float64(y)}) // as stored, so later bodies meet it where it is
		if p := sp.Position.Get(s, e); p != nil && (p.p.X != x || p.p.Y != y) {
			p.p.X, p.p.Y = x, y
		}
	}
}
