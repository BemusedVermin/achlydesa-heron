package hexspace

import (
	"errors"
	"fmt"
	"math"

	"github.com/BemusedVermin/achlydesa-heron/physics"
	"github.com/BemusedVermin/achlydesa-heron/physics/geometry"
)

// Orientation is which way the hexes point; its zero value is invalid, so a Config always states it.
type Orientation uint8

const (
	// PointyTop hexes have a vertex at the top; axial q runs along X and r down the rows in Y.
	PointyTop Orientation = iota + 1
	// FlatTop hexes are PointyTop mirrored across the line X = Y: q runs along Y and r along X.
	FlatTop
)

// MaxChunkSize is the largest Config.ChunkSize, which bounds one chunk's memory (two bytes a cell) at 32 MiB.
const MaxChunkSize = 1 << 12

// Config is a game's hex layout, tick rate and physics; every field is required and Register rejects a zero or invalid one.
type Config struct {
	CellSize       float32     // metres between neighbouring cell centres, the flat-to-flat width of a hex
	LayerSpacing   float32     // metres between depth layers; a higher layer index is up
	ChunkSize      int32       // cells along each side of a chunk, from 1 to MaxChunkSize; generate fills ChunkSize² cells
	Orientation    Orientation // PointyTop or FlatTop
	TicksPerSecond float32     // the game's tick rate, which turns Speed in metres per second into a step per tick
	// Physics tunes collision and the spatial index (bucket size, slides, sliding along terrain, skin, buffer capacities); start from physics.DefaultConfig().
	Physics physics.Config
}

func positive(name string, v float32) error {
	if !(v > 0) || math.IsInf(float64(v), 0) {
		return fmt.Errorf("hexspace: Config.%s must be a positive finite number, got %v", name, v)
	}
	return nil
}

// Validate reports the first field of c that is zero or out of range.
func (c Config) Validate() error {
	if err := positive("CellSize", c.CellSize); err != nil {
		return err
	}
	if err := positive("LayerSpacing", c.LayerSpacing); err != nil {
		return err
	}
	if c.ChunkSize < 1 || c.ChunkSize > MaxChunkSize {
		return fmt.Errorf("hexspace: Config.ChunkSize must be from 1 to %d, got %d", MaxChunkSize, c.ChunkSize)
	}
	if c.Orientation != PointyTop && c.Orientation != FlatTop {
		return errors.New("hexspace: Config.Orientation must be PointyTop or FlatTop")
	}
	if err := positive("TicksPerSecond", c.TicksPerSecond); err != nil {
		return err
	}
	if err := c.Physics.Validate(); err != nil {
		return fmt.Errorf("hexspace: Config.Physics: %w", err)
	}
	return nil
}

// geom is the layout derived from a Config, in float64 for the cell maths.
type geom struct {
	across, apothem, circum, rowStep float64
	perAcross, perRow                float64 // 1/across and 1/rowStep, which only bound cell ranges
	layerGap                         float64
	n                                int32
	flat                             bool
}

func newGeom(c Config) geom {
	a := float64(c.CellSize)
	circum := a / math.Sqrt(3)
	return geom{
		across: a, apothem: a / 2, circum: circum, rowStep: 1.5 * circum,
		perAcross: 1 / a, perRow: 1 / (1.5 * circum),
		layerGap: float64(c.LayerSpacing),
		n:        c.ChunkSize,
		flat:     c.Orientation == FlatTop,
	}
}

var directions = [6][2]int32{{1, 0}, {1, -1}, {0, -1}, {-1, 0}, {-1, 1}, {0, 1}}

func layerOf(z float32) int32 { return geometry.LevelOf(z) }

// swap turns world X, Y into the pointy-top frame the maths uses, and back; it is its own inverse.
func (g *geom) swap(x, y float32) (float32, float32) {
	if g.flat {
		return y, x
	}
	return x, y
}

func (g *geom) cellOf(x, y float32) (q, r int32) {
	x, y = g.swap(x, y)
	fr := float64(y) / g.rowStep
	fq := float64(x)/g.across - fr/2
	fs := -fq - fr
	rq, rr, rs := math.Round(fq), math.Round(fr), math.Round(fs)
	dq, dr, ds := math.Abs(rq-fq), math.Abs(rr-fr), math.Abs(rs-fs)
	switch {
	case dq > dr && dq > ds:
		rq = -rr - rs
	case dr > ds:
		rr = -rq - rs
	}
	return int32(rq), int32(rr)
}

func (g *geom) center(q, r int32) (x, y float32) {
	return g.swap(float32(g.across*float64(q)+g.apothem*float64(r)), float32(g.rowStep*float64(r)))
}

func hexDistance(dq, dr int32) int32 {
	return (absolute32(dq) + absolute32(dr) + absolute32(dq+dr)) / 2
}

func absolute32(v int32) int32 {
	if v < 0 {
		return -v
	}
	return v
}

// floorDiv divides rounding toward negative infinity, so negative cells land in negative chunks.
func floorDiv(a, n int32) int32 {
	q := a / n
	if a%n != 0 && (a < 0) != (n < 0) {
		q--
	}
	return q
}

// Cells pack q and r in 24 bits each and the layer in 16, so coordinates outside these ranges alias onto others.
const (
	MinCoordinate = -1 << 23
	MaxCoordinate = 1<<23 - 1
	MinLayer      = math.MinInt16
	MaxLayer      = math.MaxInt16
)

const mask24 = 1<<24 - 1

func pack(q, r, layer int32) Cell {
	return Cell(uint64(uint32(q))&mask24 | (uint64(uint32(r))&mask24)<<24 | uint64(uint16(layer))<<48)
}

func unpack(c Cell) (q, r, layer int32) {
	q = int32(uint32(c)<<8) >> 8
	r = int32(uint32(c>>24)<<8) >> 8
	layer = int32(int16(c >> 48))
	return q, r, layer
}

func (g *geom) distance(a, b geometry.Point) float32 {
	dx, dy, dz := float64(a.X-b.X), float64(a.Y-b.Y), float64(float64(a.Z-b.Z)*g.layerGap)
	return float32(math.Sqrt(float64(dx*dx) + float64(dy*dy) + float64(dz*dz)))
}

// hexagon returns a cell's outline about its centre, counter-clockwise in world axes.
func (g *geom) hexagon() (geometry.Shape, error) {
	first := 30.0 // pointy-top: a vertex at the top; flat-top mirrors it across X = Y, which puts one at +X
	if g.flat {
		first = 0
	}
	var v []geometry.Vector
	for k := range 6 {
		a := (first + 60*float64(k)) * math.Pi / 180
		v = append(v, geometry.Vector{X: g.circum * math.Cos(a), Y: g.circum * math.Sin(a)})
	}
	p, err := geometry.NewPolygon(v)
	if err != nil {
		return geometry.Shape{}, err
	}
	return geometry.NewPolygonShape(p)
}
