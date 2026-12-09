package physics

import (
	"cmp"
	"math"
	"slices"

	"github.com/BemusedVermin/achlydesa-heron/physics/broadphase"
	"github.com/BemusedVermin/achlydesa-heron/physics/geometry"
	"github.com/BemusedVermin/achlydesa-heron/physics/movement"
)

// StaticSource supplies the static colliders (terrain) implicitly, so loading or dropping them costs the World nothing.
type StaticSource interface {
	// Static appends the static colliders on level whose shapes may reach into the box from minimum to maximum; it may append more, never fewer, and must append the same colliders, in the same order, for the same arguments and state.
	Static(level int32, minimum, maximum geometry.Vector, buf []geometry.Collider) []geometry.Collider
}

// World holds the bodies of one pass, rebuilt by Reset, Add and Build, and the static source; it moves circles through them and answers overlap, sector, ray and sight queries. It keeps no state between passes worth saving: a consumer rebuilds it from its own components.
type World struct {
	grid       broadphase.Grid
	config     Config
	static     StaticSource
	bodies     []geometry.Collider
	built      []geometry.Vector   // each body's position at Build
	widest     float64             // the largest body extent at Build
	drift      float64             // the furthest a body has moved since Build
	layers     geometry.Layers     // every layer some body is in
	statics    []geometry.Collider // scratch: what the static source gave one gather
	candidates []candidate
	planes     []movement.Plane
	growths    uint64
}

// candidate is a collider one move or query meets: a copy of a static one (body -1) or of body body.
type candidate struct {
	geometry.Collider
	body int32
}

// NewWorld returns an empty World with every buffer sized by config.Capacity; static may be nil. An error for a bad config.
func NewWorld(config Config, static StaticSource) (*World, error) {
	if err := config.Validate(); err != nil {
		return nil, err
	}
	c := config.Capacity
	w := &World{grid: broadphase.NewGrid(config.BucketSize, c.Bodies), config: config, static: static}
	w.bodies = make([]geometry.Collider, 0, c.Bodies)
	w.built = make([]geometry.Vector, 0, c.Bodies)
	w.statics = make([]geometry.Collider, 0, c.Candidates)
	w.candidates = make([]candidate, 0, c.Candidates)
	w.planes = make([]movement.Plane, 0, c.Planes)
	return w, nil
}

// Config returns the configuration the world was made with.
func (w *World) Config() Config { return w.config }

// Growths returns how many times one of the world's buffers had to grow past its Capacity.
func (w *World) Growths() uint64 { return w.growths }

// Reset drops every body; Add then Build fill the world again.
func (w *World) Reset() {
	w.bodies, w.grid.Keys = w.bodies[:0], w.grid.Keys[:0]
	w.Build()
}

// Add appends a body and returns its index, which Key, if unique, orders canonically; a body with no shape or a non-finite position is kept but touches nothing. Queries find it after the next Build.
func (w *World) Add(c geometry.Collider) int32 {
	w.bodies = broadphase.Push(&w.growths, w.bodies, c)
	w.grid.Keys = broadphase.Push(&w.growths, w.grid.Keys, w.grid.KeyAt(c.Position.X, c.Position.Y, c.Level))
	return int32(len(w.bodies) - 1)
}

// Build buckets the bodies where they are now and starts tracking how far they move.
func (w *World) Build() {
	n := len(w.bodies)
	w.built = broadphase.Fit(&w.growths, w.built, n)
	w.widest, w.drift, w.layers = 0, 0, 0
	for i := range w.bodies {
		b := &w.bodies[i]
		w.built[i] = b.Position
		if b.Valid() {
			w.widest = max(w.widest, b.Shape.Extent())
			w.layers |= b.Layers
		}
		w.grid.Keys[i] = w.grid.KeyAt(b.Position.X, b.Position.Y, b.Level)
	}
	w.grid.Build(&w.growths)
}

// Len returns how many bodies the world holds.
func (w *World) Len() int { return len(w.bodies) }

// Body returns body i; ok false for an index out of range.
func (w *World) Body(i int32) (geometry.Collider, bool) {
	if i < 0 || int(i) >= len(w.bodies) {
		return geometry.Collider{}, false
	}
	return w.bodies[i], true
}

// SetPosition puts body i at p, as a consumer does to round it to how it stores positions; nothing for an index out of range or a non-finite p.
func (w *World) SetPosition(i int32, p geometry.Vector) {
	if i < 0 || int(i) >= len(w.bodies) || !p.Finite() {
		return
	}
	w.bodies[i].Position = p
	w.drift = max(w.drift, p.Subtract(w.built[i]).Length())
}

// gather fills w.candidates with the colliders on level in mask, other than body skip, that may reach into the box: static ones first in the source's order, then bodies in canonical (Key) order.
func (w *World) gather(level int32, minimum, maximum geometry.Vector, mask geometry.Layers, skip int32) []candidate {
	out := w.candidates[:0]
	if w.static != nil {
		before := cap(w.statics)
		w.statics = w.static.Static(level, minimum, maximum, w.statics[:0])
		if cap(w.statics) != before {
			w.growths++
		}
		for i := range w.statics {
			if s := &w.statics[i]; s.Valid() && s.Layers&mask != 0 && reaches(s, minimum, maximum) {
				out = broadphase.Push(&w.growths, out, candidate{Collider: *s, body: -1})
			}
		}
	}
	firstBody := len(out)
	if mask&w.layers == 0 {
		w.candidates = out
		return out
	}
	margin := w.widest + w.drift
	gx0, gx1 := w.grid.Cell(minimum.X-margin), w.grid.Cell(maximum.X+margin)
	gy0, gy1 := w.grid.Cell(minimum.Y-margin), w.grid.Cell(maximum.Y+margin)
	if cells := (int64(gx1) - int64(gx0) + 1) * (int64(gy1) - int64(gy0) + 1); cells > int64(len(w.bodies)) {
		for i := range w.bodies {
			if reaches(&w.bodies[i], minimum, maximum) {
				out = w.consider(out, int32(i), level, mask, skip)
			}
		}
	} else {
		for gy := gy0; gy <= gy1; gy++ {
			for gx := gx0; gx <= gx1; gx++ {
				k := broadphase.CellKey(gx, gy, level)
				for _, i := range w.grid.Entries(k) {
					if w.grid.Keys[i] == k && reaches(&w.bodies[i], minimum, maximum) {
						out = w.consider(out, i, level, mask, skip)
					}
				}
			}
		}
	}
	slices.SortFunc(out[firstBody:], byKey)
	w.candidates = out
	return out
}

func (w *World) consider(out []candidate, i, level int32, mask geometry.Layers, skip int32) []candidate {
	if b := &w.bodies[i]; i != skip && b.Level == level && b.Layers&mask != 0 && b.Valid() {
		out = broadphase.Push(&w.growths, out, candidate{Collider: *b, body: i})
	}
	return out
}

// reaches reports whether c's bounding square meets the box.
func reaches(c *geometry.Collider, minimum, maximum geometry.Vector) bool {
	e := c.Shape.Extent()
	return c.Position.X+e >= minimum.X && c.Position.X-e <= maximum.X && c.Position.Y+e >= minimum.Y && c.Position.Y-e <= maximum.Y
}

func byKey(a, b candidate) int { return cmp.Or(cmp.Compare(a.Key, b.Key), cmp.Compare(a.body, b.body)) }

// Sweep moves circle c, following the shape of Box2D's character mover sample (collide, solve planes, cast, repeat; see NOTICE), by up to delta through the static colliders and bodies on its level in mask, skipping body skip (-1 for none), and returns how far it went. It goes until it would come within SkinWidth of something; with SlideIterations above zero it then carries the rest of the move along every contact, up to that many times, sliding along static colliders only with SlideOnStatic. Nothing is pushed: a circle overlapping something by more than SkinWidth may move away from it or along it, never closer; one less deep (rounding noise) eases back out to SkinWidth as it slides. A non-circle, a non-finite position or delta, or a zero delta does not move; a delta longer than MaxDistance is shortened to it.
func (w *World) Sweep(c *geometry.Collider, skip int32, delta geometry.Vector, mask geometry.Layers) geometry.Vector {
	if c.Shape.Kind() != geometry.KindCircle || !c.Valid() || !delta.Finite() {
		return geometry.Vector{}
	}
	dir, l, ok := delta.Normalize()
	if !ok {
		return geometry.Vector{}
	}
	if l > w.config.MaxDistance {
		l = w.config.MaxDistance
		delta = dir.Scale(l)
	}
	r, skin := c.Shape.Radius(), w.config.SkinWidth
	start := c.Position
	reach := l + r + skin
	candidates := w.gather(c.Level, geometry.Vector{X: start.X - reach, Y: start.Y - reach}, geometry.Vector{X: start.X + reach, Y: start.Y + reach}, mask, skip)
	if len(candidates) == 0 {
		c.Position = start.Add(delta)
		return delta
	}
	remaining := delta
	for iteration := 0; ; iteration++ {
		rl := remaining.Length()
		moved := remaining
		if iteration < w.config.SlideIterations {
			moved = w.slide(c.Position, r, remaining, rl, candidates)
		}
		t, hit := first(c.Position, moved, r, candidates)
		if !hit {
			c.Position = c.Position.Add(moved)
			break
		}
		ml := moved.Length()
		if ml > 0 {
			t = max(0, t-skin/ml)
		}
		c.Position = c.Position.AddScaled(t, moved)
		if iteration >= w.config.SlideIterations {
			break
		}
		remaining = moved.Scale(1 - t)
		if remaining.Length() <= w.config.SolverTolerance {
			break
		}
	}
	return c.Position.Subtract(start)
}

// slide returns remaining (of length rl) clipped by a plane for every candidate it could reach, no longer than remaining.
func (w *World) slide(at geometry.Vector, r float64, remaining geometry.Vector, rl float64, candidates []candidate) geometry.Vector {
	planes := w.planes[:0]
	for i := range candidates {
		k := &candidates[i]
		if k.body < 0 && !w.config.SlideOnStatic {
			continue
		}
		gap, n, ok := geometry.Separation(at, r, &k.Collider, remaining)
		if !ok || gap > rl+w.config.SkinWidth {
			continue
		}
		offset := gap - w.config.SkinWidth // approach to SkinWidth, or ease out to it from a contact rounding left a hair inside
		if gap < -w.config.SkinWidth {
			offset = 0 // a real overlap: move away or along, never closer, never pushed
		}
		planes = broadphase.Push(&w.growths, planes, movement.Plane{Normal: n, Offset: offset})
	}
	w.planes = planes
	if len(planes) == 0 {
		return remaining
	}
	moved := movement.SolvePlanes(remaining, planes, w.config.SolverIterations, w.config.SolverTolerance)
	if !moved.Finite() {
		return geometry.Vector{}
	}
	if ml := moved.Length(); ml > rl {
		moved = moved.Scale(rl / ml) // the solver may lengthen a move; a slide never goes further than the move it slides
	}
	return moved
}

// first returns the fraction of move at which a circle of radius r from at first touches a candidate; ties go to the earlier candidate, which gather orders canonically.
func first(at, move geometry.Vector, r float64, candidates []candidate) (float64, bool) {
	best, hit := 2.0, false
	for i := range candidates {
		if t, _, ok := movement.Cast(at, move, r, &candidates[i].Collider); ok && t < best {
			best, hit = t, true
		}
	}
	return best, hit
}

// MoveBody sweeps body i (a circle) by up to delta as Sweep does, skipping itself, and returns how far it went; later moves and queries in the pass see it where it ends.
func (w *World) MoveBody(i int32, delta geometry.Vector, mask geometry.Layers) geometry.Vector {
	if i < 0 || int(i) >= len(w.bodies) {
		return geometry.Vector{}
	}
	b := &w.bodies[i]
	moved := w.Sweep(b, i, delta, mask)
	w.drift = max(w.drift, b.Position.Subtract(w.built[i]).Length())
	return moved
}

// OverlapCircle reports whether the circle of radius at centre on level overlaps a static collider or a body in mask other than skip; touching is not overlapping. False for a negative or non-finite circle.
func (w *World) OverlapCircle(level int32, centre geometry.Vector, radius float64, mask geometry.Layers, skip int32) bool {
	if !centre.Finite() || !(radius >= 0) || math.IsInf(radius, 0) {
		return false
	}
	for i := range w.gather(level, geometry.Vector{X: centre.X - radius, Y: centre.Y - radius}, geometry.Vector{X: centre.X + radius, Y: centre.Y + radius}, mask, skip) {
		if gap, _, ok := geometry.Separation(centre, radius, &w.candidates[i].Collider, geometry.Vector{X: 1, Y: 0}); ok && gap < 0 {
			return true
		}
	}
	return false
}

// QueryCircle appends the bodies in mask on level that the closed circle of radius at centre touches, in index order. Nothing for a negative or non-finite circle.
func (w *World) QueryCircle(level int32, centre geometry.Vector, radius float64, mask geometry.Layers, buf []int32) []int32 {
	if !centre.Finite() || !(radius >= 0) || math.IsInf(radius, 0) {
		return buf
	}
	n := len(buf)
	for _, k := range w.gather(level, geometry.Vector{X: centre.X - radius, Y: centre.Y - radius}, geometry.Vector{X: centre.X + radius, Y: centre.Y + radius}, mask, -1) {
		if k.body < 0 {
			continue
		}
		if gap, _, ok := geometry.Separation(centre, radius, &k.Collider, geometry.Vector{X: 1, Y: 0}); ok && gap <= 0 {
			buf = append(buf, k.body)
		}
	}
	slices.Sort(buf[n:])
	return buf
}

// QuerySector appends the bodies in mask on level whose shapes the sector touches, in index order.
func (w *World) QuerySector(level int32, s *geometry.Sector, mask geometry.Layers, buf []int32) []int32 {
	n := len(buf)
	apex, reach := s.Apex().Planar(), float64(s.Reach())
	for _, k := range w.gather(level, geometry.Vector{X: apex.X - reach, Y: apex.Y - reach}, geometry.Vector{X: apex.X + reach, Y: apex.Y + reach}, mask, -1) {
		if k.body >= 0 && s.Hits(&k.Collider) {
			buf = append(buf, k.body)
		}
	}
	slices.Sort(buf[n:])
	return buf
}

// RayHit is where a ray first meets a collider: the fraction of the ray, the collider's outward normal there, the body (-1 for a static collider) and its Key.
type RayHit struct {
	Fraction float64
	Normal   geometry.Vector
	Body     int32
	Key      uint64
}

// pieces returns how many pieces of at most one bucket a segment of length l is walked in; false for a segment longer than MaxDistance or not finite.
func (w *World) pieces(from, d geometry.Vector, l float64) (int, bool) {
	if !from.Finite() || !geometry.Finite(l) || l > w.config.MaxDistance {
		return 0, false
	}
	return max(1, int(math.Ceil(l/w.config.BucketSize))), true
}

// piece gathers the candidates along piece k of n of the segment from + t*d and returns the fraction the piece ends at.
func (w *World) piece(level int32, from, d geometry.Vector, k, n int, mask geometry.Layers) ([]candidate, float64) {
	t0, t1 := float64(k)/float64(n), float64(k+1)/float64(n)
	a, b := from.AddScaled(t0, d), from.AddScaled(t1, d)
	return w.gather(level, geometry.Vector{X: min(a.X, b.X), Y: min(a.Y, b.Y)}, geometry.Vector{X: max(a.X, b.X), Y: max(a.Y, b.Y)}, mask, -1), t1
}

// Raycast returns where the segment from from to to on level first enters a static collider or body in mask; a collider holding from is not met. False if it meets nothing, or for a zero, non-finite or over-MaxDistance segment.
func (w *World) Raycast(level int32, from, to geometry.Vector, mask geometry.Layers) (RayHit, bool) {
	d := to.Subtract(from)
	l := d.Length()
	n, ok := w.pieces(from, d, l)
	if !ok || l == 0 {
		return RayHit{}, false
	}
	for k := range n {
		candidates, end := w.piece(level, from, d, k, n, mask)
		best, found := RayHit{Fraction: 2}, false
		for i := range candidates {
			c := &candidates[i]
			if f, normal, ok := geometry.CastRay(from, d, &c.Collider); ok && f < best.Fraction {
				best, found = RayHit{Fraction: f, Normal: normal, Body: c.body, Key: c.Key}, true
			}
		}
		if found && best.Fraction <= end {
			return best, true
		}
	}
	return RayHit{}, false
}

// Visible reports whether the segment from from to to on level passes through the inside of no static collider or body in mask, ignoring any that holds either end, so a wall itself is visible; grazing a boundary does not block. A zero segment is visible; a non-finite or over-MaxDistance one is not.
func (w *World) Visible(level int32, from, to geometry.Vector, mask geometry.Layers) bool {
	d := to.Subtract(from)
	l := d.Length()
	n, ok := w.pieces(from, d, l)
	if !ok || !to.Finite() {
		return false
	}
	if l == 0 {
		return true
	}
	for k := range n {
		candidates, _ := w.piece(level, from, d, k, n, mask)
		for i := range candidates {
			c := &candidates[i].Collider
			if !geometry.Contains(c, from) && !geometry.Contains(c, to) && geometry.Crosses(from, d, c) {
				return false
			}
		}
	}
	return true
}
