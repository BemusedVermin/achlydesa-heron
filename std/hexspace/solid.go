package hexspace

import (
	"math"

	"github.com/BemusedVermin/achlydesa-heron/engine"
)

// solidSet is one motion pass's solid bodies: an index of where they stood when the pass began, their live positions and radii, and the Steer of each that may move this pass (nil for one that only blocks).
type solidSet struct {
	index
	pos    []*engine.Point
	radius []float32
	steer  []*Steer
	widest float32 // the largest solid radius
	moved  float64 // the longest step a solid body has taken so far this pass
}

func (ss *solidSet) add(e engine.Entity, p *engine.Point, b *Body, st *Steer) {
	ss.ents = append(ss.ents, e)
	ss.pts = append(ss.pts, *p)
	ss.pos = append(ss.pos, p)
	ss.radius = append(ss.radius, b.radius)
	ss.steer = append(ss.steer, st)
	ss.widest = max(ss.widest, b.radius)
}

// moveSolids moves the solid bodies one at a time in index order (the spatial index's order as of its last pass, which Snapshot keeps), each against the others' current positions; a solid body not yet indexed (spawned since the last index pass) blocks but first moves the tick after.
func (sp *Space) moveSolids(s *engine.Engine) {
	ss := &sp.solids
	ss.ents, ss.pts, ss.pos, ss.radius, ss.steer = ss.ents[:0], ss.pts[:0], ss.pos[:0], ss.radius[:0], ss.steer[:0]
	ss.widest, ss.moved = 0, 0
	var unindexed bool
	n := 0
	for e, row := range engine.Query2(s, sp.Position, sp.Body) {
		if row.B.solid {
			n++
			unindexed = unindexed || !sp.index.has(e, row.A.p)
		}
	}
	if n == 0 {
		return
	}
	for _, e := range sp.index.ents {
		if e.IsZero() {
			continue
		}
		b := sp.Body.Get(s, e)
		if b == nil || !b.solid {
			continue
		}
		if p := sp.Position.Get(s, e); p != nil {
			ss.add(e, &p.p, b, sp.Steer.Get(s, e))
		}
	}
	if unindexed {
		for e, row := range engine.Query2(s, sp.Position, sp.Body) {
			if row.B.solid && !sp.index.has(e, row.A.p) {
				ss.add(e, &row.A.p, row.B, nil)
			}
		}
	}
	ss.build()
	for i, e := range ss.ents {
		st := ss.steer[i]
		if st == nil {
			continue
		}
		pos := ss.pos[i]
		nx, ny, ok := sp.advance(pos, st)
		layer := layerOf(pos.Z)
		r := ss.radius[i]
		if !ok || sp.blocked(nx, ny, layer, r) || ss.blocks(e, pos, nx, ny, layer, r) {
			continue
		}
		ss.moved = max(ss.moved, math.Hypot(float64(nx)-float64(pos.X), float64(ny)-float64(pos.Y)))
		pos.X, pos.Y = nx, ny
	}
}

// blocks reports whether moving e, a solid body of radius r at from, to (nx, ny) on layer would overlap another solid body on that layer more than it does now; touching is not overlapping, as with terrain.
func (ss *solidSet) blocks(e engine.Entity, from *engine.Point, nx, ny float32, layer int32, r float32) bool {
	// Another body stood within its own step of where the pass began, so this reach finds every body the new circle can overlap.
	reach := math.Nextafter32(float32(float64(r)+float64(ss.widest)+ss.moved), float32(math.Inf(1)))
	for _, i := range ss.match(engine.Point{X: nx, Y: ny, Z: from.Z}, reach) {
		q := ss.pos[i]
		if ss.ents[i] == e || layerOf(q.Z) != layer {
			continue
		}
		sum := float64(r) + float64(ss.radius[i])
		after := sqDist(nx, ny, q.X, q.Y)
		if after < sum*sum && after < sqDist(from.X, from.Y, q.X, q.Y) {
			return true
		}
	}
	return false
}

// sqDist is the squared planar distance, each product rounded to float64 so no platform fuses it into an FMA.
func sqDist(ax, ay, bx, by float32) float64 {
	dx, dy := float64(ax)-float64(bx), float64(ay)-float64(by)
	return float64(dx*dx) + float64(dy*dy)
}
