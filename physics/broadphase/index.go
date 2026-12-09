package broadphase

import (
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/BemusedVermin/achlydesa-heron/physics/geometry"
)

// MaxCapacity is the most entries any physics buffer may be sized for.
const MaxCapacity = 1 << 24

// Index is a point index for neighbour queries: points on levels LevelSpacing metres apart, rebuilt in one pass, answering Near in entry order (the order Add met them), which a consumer saves to make Near the same after a resume.
type Index struct {
	grid    Grid
	spacing float64
	points  []geometry.Point
	alive   []bool
	found   []int32 // scratch: the entries one Near matched
	growths uint64
}

// NewIndex returns an index of bucketSize-metre buckets whose levels are levelSpacing metres apart, sized for points points and results matches per Near (as physics.Config's BucketSize, Capacity.Bodies and Capacity.Results); an error for a bad size or spacing.
func NewIndex(bucketSize, levelSpacing float64, points, results int) (*Index, error) {
	if !(bucketSize > 0) || math.IsInf(bucketSize, 0) {
		return nil, fmt.Errorf("physics: an index's bucket size must be a positive finite number, got %v", bucketSize)
	}
	if !(levelSpacing > 0) || math.IsInf(levelSpacing, 0) {
		return nil, errors.New("physics: an index's level spacing must be a positive finite number")
	}
	if points < 0 || points > MaxCapacity || results < 0 || results > MaxCapacity {
		return nil, fmt.Errorf("physics: an index's capacities must be from 0 to %d, got %d and %d", MaxCapacity, points, results)
	}
	ix := &Index{grid: NewGrid(bucketSize, points), spacing: levelSpacing}
	ix.points = make([]geometry.Point, 0, points)
	ix.alive = make([]bool, 0, points)
	ix.found = make([]int32, 0, results)
	return ix, nil
}

// Reset empties the index; Add then Build fill it again.
func (ix *Index) Reset() {
	ix.points, ix.alive, ix.grid.Keys = ix.points[:0], ix.alive[:0], ix.grid.Keys[:0]
	ix.grid.Build(&ix.growths)
}

// Add appends a point and returns its entry; Near finds it after the next Build.
func (ix *Index) Add(p geometry.Point) int32 {
	ix.points = Push(&ix.growths, ix.points, p)
	ix.alive = Push(&ix.growths, ix.alive, true)
	ix.grid.Keys = Push(&ix.growths, ix.grid.Keys, ix.grid.KeyAt(float64(p.X), float64(p.Y), geometry.LevelOf(p.Z)))
	return int32(len(ix.points) - 1)
}

// Build buckets every point added since Reset.
func (ix *Index) Build() { ix.grid.Build(&ix.growths) }

// Len returns how many entries the index holds, forgotten ones included.
func (ix *Index) Len() int { return len(ix.points) }

// Point returns an entry's point.
func (ix *Index) Point(i int32) geometry.Point { return ix.points[i] }

// Alive reports whether an entry has not been forgotten; false for an entry out of range.
func (ix *Index) Alive(i int32) bool { return i >= 0 && int(i) < len(ix.alive) && ix.alive[i] }

// Forget drops an entry from every later query.
func (ix *Index) Forget(i int32) {
	if ix.Alive(i) {
		ix.alive[i] = false
	}
}

// Growths returns how many times one of the index's buffers had to grow past what it was sized for.
func (ix *Index) Growths() uint64 { return ix.growths }

// Distance returns the distance between two points, Z levels counted LevelSpacing apart, as float32.
func (ix *Index) Distance(a, b geometry.Point) float32 {
	dx, dy, dz := float64(a.X-b.X), float64(a.Y-b.Y), float64(float64(a.Z-b.Z)*ix.spacing)
	return float32(math.Sqrt(float64(dx*dx) + float64(dy*dy) + float64(dz*dz)))
}

// Bucket appends the live entries bucketed with p's bucket and level, which holds every entry added at exactly p.
func (ix *Index) Bucket(p geometry.Point, buf []int32) []int32 {
	k := ix.grid.KeyAt(float64(p.X), float64(p.Y), geometry.LevelOf(p.Z))
	for _, i := range ix.grid.Entries(k) {
		if ix.grid.Keys[i] == k && ix.alive[i] {
			buf = append(buf, i)
		}
	}
	return buf
}

// Near appends the live entries within radius of p in entry order; a negative or NaN radius finds none.
func (ix *Index) Near(p geometry.Point, radius float32, buf []int32) []int32 {
	for _, i := range ix.match(p, radius) {
		buf = append(buf, i)
	}
	return buf
}

// match returns the live entries within radius of p, in entry order, in a scratch slice the next call reuses.
func (ix *Index) match(p geometry.Point, radius float32) []int32 {
	found := ix.found[:0]
	if len(ix.points) == 0 || !(radius >= 0) {
		return found
	}
	level := geometry.LevelOf(p.Z)
	dl := int32(min(float64(radius)/ix.spacing, math.MaxInt16))
	gx0, gx1 := ix.grid.Cell(float64(p.X-radius)), ix.grid.Cell(float64(p.X+radius))
	gy0, gy1 := ix.grid.Cell(float64(p.Y-radius)), ix.grid.Cell(float64(p.Y+radius))
	cells := (int64(gx1) - int64(gx0) + 1) * (int64(gy1) - int64(gy0) + 1) * int64(2*dl+1)
	if cells > int64(len(ix.points)) || cells <= 0 {
		for i, q := range ix.points {
			if ix.alive[i] && ix.Distance(p, q) <= radius {
				found = Push(&ix.growths, found, int32(i))
			}
		}
		ix.found = found
		return found
	}
	for l := level - dl; l <= level+dl; l++ {
		for gy := gy0; gy <= gy1; gy++ {
			for gx := gx0; gx <= gx1; gx++ {
				k := CellKey(gx, gy, l)
				for _, i := range ix.grid.Entries(k) {
					if ix.grid.Keys[i] == k && ix.alive[i] && ix.Distance(p, ix.points[i]) <= radius {
						found = Push(&ix.growths, found, i)
					}
				}
			}
		}
	}
	slices.Sort(found) // both paths give entry order, whichever the radius picks
	ix.found = found
	return found
}

// Hash folds every live entry's point, in entry order, into h with FNV-1a.
func (ix *Index) Hash(h uint64) uint64 {
	for i, p := range ix.points {
		if ix.alive[i] {
			h = HashUint(h, uint64(math.Float32bits(p.X))|uint64(math.Float32bits(p.Y))<<32)
			h = HashUint(h, uint64(math.Float32bits(p.Z)))
		}
	}
	return h
}

// FNV-1a, which Hash and its consumers share.
const (
	HashOffset = 14695981039346656037
	hashPrime  = 1099511628211
)

// HashUint folds v's eight bytes into the FNV-1a hash h.
func HashUint(h, v uint64) uint64 {
	for range 8 {
		h = (h ^ v&0xff) * hashPrime
		v >>= 8
	}
	return h
}
