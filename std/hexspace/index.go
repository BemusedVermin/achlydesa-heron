package hexspace

import (
	"math"
	"math/bits"
	"slices"

	"github.com/BemusedVermin/achlydesa-heron/engine/core"
)

type index struct {
	g        *geom
	entities []core.Entity
	points   []core.Point
	keys     []uint64
	slots    []uint32
	start    []int32
	order    []int32
	found    []int32 // scratch: the entries one near call matched, sorted into index order
	shift    uint
}

func hypot(x, y float32) float64 { return math.Hypot(float64(x), float64(y)) }

func (ix *index) gridOf(v float32) int32 { return int32(math.Floor(float64(v) / ix.g.gridCell)) }

func gridKey(gx, gy, layer int32) uint64 { return uint64(pack(gx, gy, layer)) }

func (ix *index) slot(key uint64) uint32 { return uint32((key * 0x9E3779B97F4A7C15) >> ix.shift) }

func (ix *index) build() {
	n := len(ix.entities)
	size := 16
	for size < 2*n {
		size *= 2
	}
	ix.shift = uint(64 - bits.TrailingZeros(uint(size)))
	ix.keys = resize(ix.keys, n)
	ix.slots = resize(ix.slots, n)
	ix.order = resize(ix.order, n)
	ix.start = resize(ix.start, size+1)
	clear(ix.start)
	for i, p := range ix.points {
		k := gridKey(ix.gridOf(p.X), ix.gridOf(p.Y), layerOf(p.Z))
		ix.keys[i] = k
		s := ix.slot(k)
		ix.slots[i] = s
		ix.start[s+1]++
	}
	for i := 1; i <= size; i++ {
		ix.start[i] += ix.start[i-1]
	}
	for i := range n {
		s := ix.slots[i]
		ix.order[ix.start[s]] = int32(i)
		ix.start[s]++
	}
	for i := size; i > 0; i-- {
		ix.start[i] = ix.start[i-1]
	}
	ix.start[0] = 0
}

func resize[T any](s []T, n int) []T {
	if cap(s) < n {
		return make([]T, n)
	}
	return s[:n]
}

func (ix *index) near(p core.Point, radius float32, buf []core.Entity) []core.Entity {
	for _, i := range ix.match(p, radius) {
		buf = append(buf, ix.entities[i])
	}
	return buf
}

// match returns the entries whose point is within radius of p, in index order, in a scratch slice the next call reuses.
func (ix *index) match(p core.Point, radius float32) []int32 {
	found := ix.found[:0]
	if len(ix.entities) == 0 || radius < 0 {
		return found
	}
	layer := layerOf(p.Z)
	dl := int32(float64(radius) / ix.g.layerGap)
	gx0, gx1 := ix.gridOf(p.X-radius), ix.gridOf(p.X+radius)
	gy0, gy1 := ix.gridOf(p.Y-radius), ix.gridOf(p.Y+radius)
	cells := int64(gx1-gx0+1) * int64(gy1-gy0+1) * int64(2*dl+1)
	if cells > int64(len(ix.entities)) {
		for i, q := range ix.points {
			if !ix.entities[i].IsZero() && ix.g.distance(p, q) <= radius {
				found = append(found, int32(i))
			}
		}
		ix.found = found
		return found
	}
	for l := layer - dl; l <= layer+dl; l++ {
		for gy := gy0; gy <= gy1; gy++ {
			for gx := gx0; gx <= gx1; gx++ {
				k := gridKey(gx, gy, l)
				s := ix.slot(k)
				for _, i := range ix.order[ix.start[s]:ix.start[s+1]] {
					if ix.keys[i] == k && !ix.entities[i].IsZero() && ix.g.distance(p, ix.points[i]) <= radius {
						found = append(found, i)
					}
				}
			}
		}
	}
	slices.Sort(found) // both paths give index order, whichever the radius picks
	ix.found = found
	return found
}

// has reports whether e is indexed at p.
func (ix *index) has(e core.Entity, p core.Point) bool {
	if len(ix.entities) == 0 {
		return false
	}
	k := gridKey(ix.gridOf(p.X), ix.gridOf(p.Y), layerOf(p.Z))
	s := ix.slot(k)
	for _, i := range ix.order[ix.start[s]:ix.start[s+1]] {
		if ix.entities[i] == e {
			return true
		}
	}
	return false
}

// forget blanks e's entry; p is its Position, which is where the last pass indexed it, since only motion moves an indexed entity.
func (ix *index) forget(e core.Entity, p core.Point) {
	if len(ix.entities) == 0 {
		return
	}
	k := gridKey(ix.gridOf(p.X), ix.gridOf(p.Y), layerOf(p.Z))
	s := ix.slot(k)
	for _, i := range ix.order[ix.start[s]:ix.start[s+1]] {
		if ix.entities[i] == e {
			ix.entities[i] = core.Entity{}
			return
		}
	}
}
