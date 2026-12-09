package gridspace

import (
	"errors"
	"fmt"
	"math"
)

// Moves is how many neighbours a cell has; its zero value is invalid, so a Config always states it.
type Moves uint8

const (
	// Four moves: east, south, west, north.
	Four Moves = 4
	// Eight moves: the four of Four, then the diagonals, which Corners may forbid.
	Eight Moves = 8
)

// Corners is the corner-cutting rule for a diagonal move; it looks at the two orthogonal cells beside the move.
type Corners uint8

const (
	// NoCutting allows a diagonal move only if both orthogonal cells beside it are open.
	NoCutting Corners = iota + 1
	// CutOne allows a diagonal move if at least one orthogonal cell beside it is open.
	CutOne
	// CutAny allows every diagonal move between two open cells.
	CutAny
)

// Metric is how Distance, Near and step costs measure; its zero value is invalid.
type Metric uint8

const (
	// Euclidean is straight-line distance.
	Euclidean Metric = iota + 1
	// Manhattan is |dx| + |dy|.
	Manhattan
	// Chebyshev is max(|dx|, |dy|).
	Chebyshev
)

// MaxCells bounds Width*Height, so one engine's grid stays under about 100 MiB.
const MaxCells = 1 << 24

// Config is a game's square grid; every field is required except Corners with Four moves, and Register rejects a zero or invalid one.
type Config struct {
	CellSize      float32 // metres along a cell's side
	Width, Height int32   // cells along X and Y; cell (x, y) spans [x, x+1) * CellSize on X and [y, y+1) * CellSize on Y
	Moves         Moves   // Four or Eight
	Corners       Corners // the corner-cutting rule for Eight; ignored for Four
	Metric        Metric  // Euclidean, Manhattan or Chebyshev
}

// Validate reports the first field of c that is zero or out of range.
func (c Config) Validate() error {
	if !(c.CellSize > 0) || math.IsInf(float64(c.CellSize), 0) {
		return fmt.Errorf("gridspace: Config.CellSize must be a positive finite number, got %v", c.CellSize)
	}
	if c.Width < 1 || c.Height < 1 || int64(c.Width)*int64(c.Height) > MaxCells {
		return fmt.Errorf("gridspace: Config.Width and Height must be positive with at most %d cells, got %d by %d", MaxCells, c.Width, c.Height)
	}
	if c.Moves != Four && c.Moves != Eight {
		return errors.New("gridspace: Config.Moves must be Four or Eight")
	}
	if c.Moves == Eight && (c.Corners < NoCutting || c.Corners > CutAny) {
		return errors.New("gridspace: Config.Corners must be NoCutting, CutOne or CutAny with Eight moves")
	}
	if c.Metric < Euclidean || c.Metric > Chebyshev {
		return errors.New("gridspace: Config.Metric must be Euclidean, Manhattan or Chebyshev")
	}
	return nil
}

func (c Config) distance(dx, dy float64) float64 {
	dx, dy = math.Abs(dx), math.Abs(dy)
	switch c.Metric {
	case Manhattan:
		return dx + dy
	case Chebyshev:
		return max(dx, dy)
	}
	return math.Hypot(dx, dy)
}

// Cell is an opaque cell this package packs from its coordinates with MakeCell.
type Cell uint64

// Step is one traversable move to a neighbouring cell and what it costs, in metres.
type Step struct {
	To   Cell
	Cost float32
}

// MakeCell packs cell (x, y) into a Cell; any int32 pair packs, inside the bounds or not.
func MakeCell(x, y int32) Cell { return Cell(uint64(uint32(x))<<32 | uint64(uint32(y))) }

// Coordinates unpacks a cell made by this package.
func Coordinates(c Cell) (x, y int32) { return int32(uint32(uint64(c) >> 32)), int32(uint32(c)) }

// cellCoordinate returns the cell coordinate holding metre v, clamped to the int32 range.
func cellCoordinate(v float32, size float32) int32 {
	f := math.Floor(float64(v) / float64(size))
	if f != f {
		return math.MinInt32
	}
	return int32(max(math.MinInt32, min(math.MaxInt32, f)))
}

func absolute32(v int32) int32 {
	if v < 0 {
		return -v
	}
	return v
}

func sign32(v int32) int32 {
	switch {
	case v > 0:
		return 1
	case v < 0:
		return -1
	}
	return 0
}

const (
	fnvOffset = 14695981039346656037
	fnvPrime  = 1099511628211
)

func hashUint(h, v uint64) uint64 {
	for range 8 {
		h = (h ^ v&0xff) * fnvPrime
		v >>= 8
	}
	return h
}

func hashString(h uint64, s string) uint64 {
	for i := range len(s) {
		h = (h ^ uint64(s[i])) * fnvPrime
	}
	return hashUint(h, uint64(len(s)))
}
