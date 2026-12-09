package geometry

import (
	"math"
	"math/rand/v2"
	"testing"
)

func sector(t *testing.T, aimDeg, reach, arc float32) Sector {
	t.Helper()
	a := float64(aimDeg) * math.Pi / 180
	s, err := NewSector(Point{}, float32(math.Cos(a)), float32(math.Sin(a)), reach, arc)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestNewSectorErrors(t *testing.T) {
	nan, inf := float32(math.NaN()), float32(math.Inf(1))
	for _, c := range []struct {
		apex               Point
		ax, ay, reach, arc float32
	}{
		{Point{}, 0, 0, 1, 90},
		{Point{}, nan, 1, 1, 90},
		{Point{}, inf, 0, 1, 90},
		{Point{}, 1, 0, -1, 90},
		{Point{}, 1, 0, nan, 90},
		{Point{}, 1, 0, inf, 90},
		{Point{}, 1, 0, 1, -1},
		{Point{}, 1, 0, 1, nan},
		{Point{}, 1, 0, 1, inf},
		{Point{X: nan}, 1, 0, 1, 90},
	} {
		if _, err := NewSector(c.apex, c.ax, c.ay, c.reach, c.arc); err == nil {
			t.Errorf("NewSector(%+v) gave no error", c)
		}
	}
	if _, err := NewSector(Point{Z: 3}, 0, -5, 0, 0); err != nil {
		t.Errorf("zero reach and arc with a long aim: %v", err)
	}
}

func TestFacing(t *testing.T) {
	f, ok := FacingTo(0, 3)
	if !ok || f.Cos != 0 || f.Sin != 1 {
		t.Fatalf("FacingTo(0, 3) = %+v, %v", f, ok)
	}
	if _, ok := FacingTo(0, 0); ok {
		t.Fatal("FacingTo(0, 0) is ok")
	}
	for _, c := range []struct {
		f            Facing
		x, y, wx, wy float32
	}{
		{Facing{}, 1, 2, 1, 2},                // zero faces +X
		{Facing{Cos: 0, Sin: 1}, 1, 0, 0, 1},  // ahead turns to +Y
		{Facing{Cos: 0, Sin: 2}, 0, 1, -1, 0}, // left turns to -X, length ignored
		{Facing{Cos: -1, Sin: 0}, 1, 1, -1, -1},
	} {
		if x, y := c.f.Rotate(c.x, c.y); x != c.wx || y != c.wy {
			t.Errorf("%+v.Rotate(%v, %v) = (%v, %v), want (%v, %v)", c.f, c.x, c.y, x, y, c.wx, c.wy)
		}
	}
}

func TestSectorHitsCircle(t *testing.T) {
	cases := []struct {
		name            string
		aim, reach, arc float32
		x, y, r         float32
		want            bool
	}{
		{"inside", 0, 2, 90, 1, 0, 0.1, true},
		{"on apex", 0, 2, 90, 0, 0, 0.1, true},
		{"behind apex touching it", 0, 2, 90, -0.05, 0, 0.1, true},
		{"touches arc", 0, 2, 90, 2.05, 0, 0.1, true},
		{"beyond reach", 0, 2, 90, 2.2, 0, 0.1, false},
		{"outside 45-degree side", 0, 2, 90, 1, 1.2, 0.1, false},
		{"touches side", 0, 2, 90, 1, 1.05, 0.1, true},
		{"behind", 0, 2, 90, -1, 0, 0.1, false},
		{"zero reach, circle over apex", 0, 0, 90, 0.05, 0, 0.1, true},
		{"zero reach, circle clear", 0, 0, 90, 0.2, 0, 0.1, false},
		{"zero arc, touching the ray", 0, 2, 0, 1, 0.05, 0.1, true},
		{"zero arc, clear of the ray", 0, 2, 0, 1, 0.2, 0.1, false},
		{"360, behind", 0, 2, 360, -1.5, 0, 0.1, true},
		{"360, beyond", 0, 2, 360, -2.2, 0, 0.1, false},
		{"reflex 270, behind-left", 0, 2, 270, -1, 1, 0.1, true},
		{"reflex 270, straight behind", 0, 2, 270, -1, 0, 0.1, false},
		{"reflex 270, touching a side from behind", 0, 2, 270, -1, 0.95, 0.1, true},
		{"rotated aim", 90, 2, 90, 0, 1.5, 0.1, true},
		{"rotated aim, ahead of +X", 90, 2, 60, 1.5, 0, 0.1, false},
		{"point part on apex", 0, 2, 90, 0, 0, 0, true},
		{"negative radius", 0, 2, 90, 1, 0, -0.1, false},
	}
	for _, c := range cases {
		s := sector(t, c.aim, c.reach, c.arc)
		if got := s.HitsCircle(c.x, c.y, c.r); got != c.want {
			t.Errorf("%s: HitsCircle = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestSectorHitsRectangle(t *testing.T) {
	up := Facing{Cos: 0, Sin: 1}
	diag, _ := FacingTo(1, 1)
	cases := []struct {
		name            string
		aim, reach, arc float32
		x, y, hx, hy    float32
		f               Facing
		want            bool
	}{
		{"inside", 0, 2, 90, 1, 0, 0.1, 0.1, Facing{}, true},
		{"holds the apex", 0, 2, 90, 0, 0, 0.5, 0.5, Facing{}, true},
		{"behind, apex on its edge", 0, 2, 90, -0.5, 0, 0.5, 0.5, Facing{}, true},
		{"behind, clear", 0, 2, 90, -0.7, 0, 0.5, 0.5, Facing{}, false},
		{"beyond reach", 0, 2, 90, 2.2, 0, 0.1, 0.1, Facing{}, false},
		{"crosses the arc", 0, 2, 90, 2.05, 0, 0.1, 0.1, Facing{}, true},
		{"long thin, crosses a side", 0, 2, 90, 1, 1.5, 0.05, 1, Facing{}, true},
		{"long thin, turned clear", 0, 2, 90, 1, 1.5, 0.05, 1, up, false},
		{"corner reaches into the wedge", 0, 2, 90, 1.2, 1.45, 0.3, 0.3, diag, true},
		{"corner short of the wedge", 0, 2, 90, 1.0, 1.45, 0.3, 0.3, diag, false},
		{"wider than the sector", 0, 2, 30, 1, 0, 5, 5, Facing{}, true},
		{"only the arc enters", 0, 2, 20, 2.1, 0, 0.15, 3, Facing{}, true},
		{"zero reach, apex in it", 0, 0, 90, 0.1, 0, 0.2, 0.2, Facing{}, true},
		{"zero reach, clear", 0, 0, 90, 0.5, 0, 0.2, 0.2, Facing{}, false},
		{"zero arc, ray crosses", 0, 2, 0, 1, 0, 0.01, 0.5, Facing{}, true},
		{"zero arc, beside the ray", 0, 2, 0, 1, 0.6, 0.5, 0.5, Facing{}, false},
		{"360, behind", 0, 2, 360, -1.5, 0, 0.2, 0.2, diag, true},
		{"360, beyond", 0, 2, 360, -2.5, 0, 0.2, 0.2, Facing{}, false},
		{"reflex 270, behind-left", 0, 2, 270, -1, 1, 0.1, 0.1, Facing{}, true},
		{"reflex 270, straight behind", 0, 2, 270, -1, 0, 0.1, 0.1, Facing{}, false},
		{"reflex 300, straight behind", 0, 2, 300, -1, 0, 0.1, 0.1, Facing{}, false},
		{"reflex 300, across the gap", 0, 2, 300, -1, 0, 0.1, 0.6, Facing{}, true},
		{"point rect on apex", 0, 2, 90, 0, 0, 0, 0, Facing{}, true},
		{"negative half extent", 0, 2, 90, 1, 0, -1, 0.1, Facing{}, false},
	}
	for _, c := range cases {
		s := sector(t, c.aim, c.reach, c.arc)
		if got := s.HitsRectangle(c.x, c.y, c.hx, c.hy, c.f); got != c.want {
			t.Errorf("%s: HitsRectangle = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestCircleTests(t *testing.T) {
	if !CircleHitsCircle(0, 0, 1, 1.5, 0, 0.5) || CircleHitsCircle(0, 0, 1, 1.6, 0, 0.5) || CircleHitsCircle(0, 0, -1, 0, 0, 1) {
		t.Fatal("CircleHitsCircle")
	}
	up := Facing{Cos: 0, Sin: 1}
	if !CircleHitsRectangle(0, 1.5, 0.6, 0, 0, 1, 0.1, up) { // the rectangle runs along Y when facing +Y
		t.Fatal("CircleHitsRectangle missed along the turned rectangle")
	}
	if CircleHitsRectangle(0, 1.5, 0.3, 0, 0, 1, 0.1, Facing{}) {
		t.Fatal("CircleHitsRectangle hit an unturned rectangle")
	}
	if !CircleHitsRectangle(1.1, 0.1, 0.15, 0, 0, 1, 0.1, Facing{}) || CircleHitsRectangle(1.2, 0.2, 0.1, 0, 0, 1, 0.1, Facing{}) {
		t.Fatal("CircleHitsRectangle at the corner")
	}
}

// refInside is an independent point-in-sector test using angles.
func refInside(s *Sector, px, py float64) bool {
	dx, dy := px-s.x, py-s.y
	d := math.Hypot(dx, dy)
	if d > s.r {
		return false
	}
	if s.full || d == 0 {
		return true
	}
	diff := math.Abs(math.Atan2(s.ux*dy-s.uy*dx, s.ux*dx+s.uy*dy))
	return diff <= math.Atan2(s.sinH, s.cosH)
}

// referenceDistance is an independent distance from a point to the sector.
func referenceDistance(s *Sector, px, py float64) float64 {
	if refInside(s, px, py) {
		return 0
	}
	dx, dy := px-s.x, py-s.y
	d := math.Hypot(dx, dy)
	h := math.Atan2(s.sinH, s.cosH)
	if s.full || math.Abs(math.Atan2(s.ux*dy-s.uy*dx, s.ux*dx+s.uy*dy)) <= h {
		return d - s.r
	}
	a := math.Atan2(s.uy, s.ux)
	best := math.Inf(1)
	for _, e := range []float64{a + h, a - h} {
		ex, ey := s.r*math.Cos(e), s.r*math.Sin(e)
		t := 0.0
		if l := ex*ex + ey*ey; l > 0 {
			t = math.Max(0, math.Min(1, (dx*ex+dy*ey)/l))
		}
		best = math.Min(best, math.Hypot(dx-t*ex, dy-t*ey))
	}
	return best
}

// TestSectorRectangleAgainstGrid compares HitsRectangle with a brute-force grid of points over each rectangle: a sample inside the sector must mean a hit, and a hit must have a sample within one grid step of the sector.
func TestSectorRectangleAgainstGrid(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 7))
	arcs := []float32{0, 30, 90, 179, 180, 181, 270, 359, 360}
	const n = 40
	var hits, misses int
	for trial := range 4000 {
		arc := arcs[rng.IntN(len(arcs))]
		if trial%3 == 0 {
			arc = rng.Float32() * 360
		}
		reach := rng.Float32() * 3
		if trial%17 == 0 {
			reach = 0
		}
		apex := Point{X: rng.Float32()*2 - 1, Y: rng.Float32()*2 - 1}
		a := rng.Float64() * 2 * math.Pi
		s, err := NewSector(apex, float32(math.Cos(a)), float32(math.Sin(a)), reach, arc)
		if err != nil {
			t.Fatal(err)
		}
		cx, cy := rng.Float32()*8-4, rng.Float32()*8-4
		hx, hy := rng.Float32()*1.5, rng.Float32()*1.5
		if trial%11 == 0 {
			hy = 0
		}
		b := rng.Float64() * 2 * math.Pi
		f := Facing{Cos: float32(math.Cos(b)), Sin: float32(math.Sin(b))}
		got := s.HitsRectangle(cx, cy, hx, hy, f)
		in, near := false, math.Inf(1)
		fr := f.axes()
		for i := range n + 1 {
			for j := range n + 1 {
				lx := (2*float64(i)/n - 1) * float64(hx)
				ly := (2*float64(j)/n - 1) * float64(hy)
				w := rotate(fr, Vector{lx, ly})
				px, py := float64(cx)+w.X, float64(cy)+w.Y
				in = in || refInside(&s, px, py)
				near = math.Min(near, referenceDistance(&s, px, py))
			}
		}
		tol := math.Hypot(float64(hx), float64(hy))/n + 1e-6
		if in && !got {
			t.Fatalf("trial %d: a grid point is inside sector %+v but HitsRectangle(%v, %v, %v, %v, %+v) is false", trial, s, cx, cy, hx, hy, f)
		}
		if got && near > tol {
			t.Fatalf("trial %d: HitsRectangle(%v, %v, %v, %v, %+v) is true but the grid is %v from sector %+v", trial, cx, cy, hx, hy, f, near, s)
		}
		if got {
			hits++
		} else {
			misses++
		}
	}
	if hits < 400 || misses < 400 {
		t.Fatalf("an unbalanced sample: %d hits, %d misses", hits, misses)
	}
}

// boxPolygon returns the rectangle as a polygon collider, so hitsPolygon is checked against hitsBox; nil for a degenerate one.
func boxPolygon(t *testing.T, cx, cy, hx, hy float64, f Facing) *Collider {
	t.Helper()
	if hx == 0 || hy == 0 {
		return nil
	}
	p, err := NewPolygon([]Vector{{hx, -hy}, {hx, hy}, {-hx, hy}, {-hx, -hy}})
	if err != nil {
		t.Fatal(err)
	}
	shape, _ := NewPolygonShape(p)
	return &Collider{Position: Vector{cx, cy}, Facing: f, Shape: shape}
}

func TestGeometryDoesNotAllocate(t *testing.T) {
	s := sector(t, 30, 2, 120)
	f := Facing{Cos: 0.6, Sin: 0.8}
	n := testing.AllocsPerRun(100, func() {
		s.HitsCircle(1, 1, 0.2)
		s.HitsRectangle(1, 1, 0.2, 0.4, f)
		CircleHitsRectangle(0, 0, 1, 1, 1, 0.2, 0.2, f)
		f.Rotate(1, 2)
	})
	if n != 0 {
		t.Fatalf("%v allocations", n)
	}
}
