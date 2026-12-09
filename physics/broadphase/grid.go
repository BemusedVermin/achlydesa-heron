// Package broadphase is the physics module's one broadphase, a grid of square buckets per level rebuilt in one counting sort, and the point index built on it.
package broadphase

import (
	"math"
	"math/bits"
)

// Grid is a hash of square buckets per level, rebuilt in one counting sort over the entries' keys, so a rebuild allocates nothing once sized and every bucket lists its entries in entry order. Index and the physics World both use it.
type Grid struct {
	// Keys holds each entry's cell key (CellKey or KeyAt), which the owner sets before Build.
	Keys   []uint64
	bucket float64
	slots  []uint32
	start  []int32
	order  []int32
	shift  uint
}

// NewGrid returns an empty grid of bucketSize-metre buckets sized for entries entries; the caller validates both.
func NewGrid(bucketSize float64, entries int) Grid {
	g := Grid{bucket: bucketSize}
	g.Keys = make([]uint64, 0, entries)
	g.slots = make([]uint32, 0, entries)
	g.order = make([]int32, 0, entries)
	g.start = make([]int32, 0, tableSize(entries)+1)
	var growths uint64
	g.Build(&growths)
	return g
}

// Cells pack the bucket coordinates in 24 bits each and the level in 16; far-apart buckets that alias share a slot, which costs time, never a result, as entries are tested exactly.
const mask24 = 1<<24 - 1

// CellKey packs bucket coordinates and a level into a cell key.
func CellKey(gx, gy, level int32) uint64 {
	return uint64(uint32(gx))&mask24 | (uint64(uint32(gy))&mask24)<<24 | uint64(uint16(level))<<48
}

// Cell returns the bucket coordinate holding v, saturated to int32.
func (g *Grid) Cell(v float64) int32 {
	c := math.Floor(v / g.bucket)
	switch {
	case c != c:
		return 0
	case c <= math.MinInt32:
		return math.MinInt32 // saturate, so a range past the grid's reach is wide and falls back to a full scan
	case c >= math.MaxInt32:
		return math.MaxInt32
	}
	return int32(c)
}

// KeyAt returns the cell key of the bucket holding (x, y) on level.
func (g *Grid) KeyAt(x, y float64, level int32) uint64 {
	return CellKey(g.Cell(x), g.Cell(y), level)
}

func (g *Grid) slot(key uint64) uint32 { return uint32((key * 0x9E3779B97F4A7C15) >> g.shift) }

// tableSize is the slot count for n entries: at least twice n, a power of two, at least 16.
func tableSize(n int) int {
	size := 16
	for size < 2*n {
		size *= 2
	}
	return size
}

// Build sorts the entries, whose keys the caller set in Keys, into their slots; it counts each buffer that had to grow.
func (g *Grid) Build(growths *uint64) {
	n := len(g.Keys)
	size := tableSize(n)
	g.shift = uint(64 - bits.TrailingZeros(uint(size)))
	g.slots = Fit(growths, g.slots, n)
	g.order = Fit(growths, g.order, n)
	g.start = Fit(growths, g.start, size+1)
	clear(g.start)
	for i, k := range g.Keys {
		s := g.slot(k)
		g.slots[i] = s
		g.start[s+1]++
	}
	for i := 1; i <= size; i++ {
		g.start[i] += g.start[i-1]
	}
	for i := range n {
		s := g.slots[i]
		g.order[g.start[s]] = int32(i)
		g.start[s]++
	}
	for i := size; i > 0; i-- {
		g.start[i] = g.start[i-1]
	}
	g.start[0] = 0
}

// Entries returns the entries in key's slot; the caller checks Keys[i] == key.
func (g *Grid) Entries(key uint64) []int32 {
	if len(g.start) == 0 {
		return nil
	}
	s := g.slot(key)
	return g.order[g.start[s]:g.start[s+1]]
}

// Fit returns s resized to n, reallocating and counting a growth only when n exceeds its capacity.
func Fit[T any](growths *uint64, s []T, n int) []T {
	if cap(s) < n {
		*growths++
		return make([]T, n, n+n/2)
	}
	return s[:n]
}

// Push appends v to s, counting a growth when s has to reallocate.
func Push[T any](growths *uint64, s []T, v T) []T {
	if len(s) == cap(s) {
		*growths++
	}
	return append(s, v)
}
