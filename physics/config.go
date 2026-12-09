package physics

import (
	"fmt"
	"math"

	"github.com/BemusedVermin/achlydesa-heron/physics/broadphase"
)

// Config holds every tunable of an Index or World. Its zero value is invalid (Validate rejects a zero BucketSize), so a consumer starts from DefaultConfig and changes what it needs.
type Config struct {
	// BucketSize is the broadphase bucket width in metres; it changes speed, never results. About twice the common body size is a good start.
	BucketSize float64
	// SlideIterations is how many times one move may stop at a contact and carry on along it; zero stops a move at its first contact.
	SlideIterations int
	// SlideOnStatic lets moves slide along static colliders (terrain) as along bodies; false stops a move dead at its first static contact.
	SlideOnStatic bool
	// SkinWidth is the gap in metres a move keeps from what it stops at, which must exceed the rounding of wherever the consumer stores positions (float32 at its world's extent).
	SkinWidth float64
	// SolverIterations bounds the passes of the plane solver over one slide's contacts (Box2D uses 20).
	SolverIterations int
	// SolverTolerance is the total push in metres below which the plane solver stops early.
	SolverTolerance float64
	// MaxDistance is the longest move, ray or line of sight in metres: a longer move is shortened to it, and a longer ray or sight line meets nothing or is not visible.
	MaxDistance float64
	// Capacity pre-sizes every buffer, so nothing allocates until a buffer outgrows it.
	Capacity Capacity
}

// Capacity is how big an Index's or World's buffers start. A buffer that outgrows its hint grows once (an allocation) and counts a growth, which Growths reports; zero sizes nothing and so grows on first use.
type Capacity struct {
	Bodies     int // colliders a World, or points an Index, holds
	Candidates int // colliders one move or query gathers, static and bodies together
	Planes     int // contact planes one slide keeps
	Results    int // entries one Near or query matches internally
}

// Limits on Config; broadphase.MaxCapacity bounds each Capacity.
const (
	MaxSlideIterations  = 16
	MaxSolverIterations = 100
)

// DefaultConfig returns a working configuration: 2 m buckets, 4 slides along bodies and terrain, a 0.1 mm skin (enough for float32 positions within about a kilometre of the origin), Box2D's 20 solver passes, moves and sight lines up to 4096 m, and room for 1024 bodies.
func DefaultConfig() Config {
	return Config{
		BucketSize:       2,
		SlideIterations:  4,
		SlideOnStatic:    true,
		SkinWidth:        1e-4,
		SolverIterations: 20,
		SolverTolerance:  1e-6,
		MaxDistance:      4096,
		Capacity:         Capacity{Bodies: 1024, Candidates: 256, Planes: 32, Results: 1024},
	}
}

func positiveFinite(name string, v float64) error {
	if !(v > 0) || math.IsInf(v, 0) {
		return fmt.Errorf("physics: Config.%s must be a positive finite number, got %v", name, v)
	}
	return nil
}

// Validate reports the first field of c that is zero where it may not be, or out of range.
func (c Config) Validate() error {
	if err := positiveFinite("BucketSize", c.BucketSize); err != nil {
		return err
	}
	if c.SlideIterations < 0 || c.SlideIterations > MaxSlideIterations {
		return fmt.Errorf("physics: Config.SlideIterations must be from 0 to %d, got %d", MaxSlideIterations, c.SlideIterations)
	}
	if !(c.SkinWidth >= 0) || math.IsInf(c.SkinWidth, 0) {
		return fmt.Errorf("physics: Config.SkinWidth must be a non-negative finite number, got %v", c.SkinWidth)
	}
	if c.SolverIterations < 1 || c.SolverIterations > MaxSolverIterations {
		return fmt.Errorf("physics: Config.SolverIterations must be from 1 to %d, got %d", MaxSolverIterations, c.SolverIterations)
	}
	if err := positiveFinite("SolverTolerance", c.SolverTolerance); err != nil {
		return err
	}
	if err := positiveFinite("MaxDistance", c.MaxDistance); err != nil {
		return err
	}
	for _, v := range [4]struct {
		name string
		n    int
	}{{"Bodies", c.Capacity.Bodies}, {"Candidates", c.Capacity.Candidates}, {"Planes", c.Capacity.Planes}, {"Results", c.Capacity.Results}} {
		if v.n < 0 || v.n > broadphase.MaxCapacity {
			return fmt.Errorf("physics: Config.Capacity.%s must be from 0 to %d, got %d", v.name, broadphase.MaxCapacity, v.n)
		}
	}
	return nil
}
