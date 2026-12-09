package physics

import (
	"math"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"github.com/BemusedVermin/achlydesa-heron/physics/broadphase"
	"github.com/BemusedVermin/achlydesa-heron/physics/geometry"
)

const (
	terrainLayer geometry.Layers = 1 << iota
	bodyLayer
)

// hexTerrain is a static source of pointy-top hexes, `across` metres flat to flat, solid where solid says; churn shifts which cells are solid, as chunks loading and unloading would.
type hexTerrain struct {
	across float64
	hex    *geometry.Polygon
	solid  func(q, r int) bool
	churn  int
}

func newHexTerrain(t testing.TB, across float64, solid func(q, r int) bool) *hexTerrain {
	t.Helper()
	circum := across / math.Sqrt(3)
	var v []geometry.Vector
	for k := range 6 {
		a := (30 + 60*float64(k)) * math.Pi / 180
		v = append(v, geometry.Vector{X: circum * math.Cos(a), Y: circum * math.Sin(a)})
	}
	p, err := geometry.NewPolygon(v)
	if err != nil {
		t.Fatal(err)
	}
	return &hexTerrain{across: across, hex: p, solid: solid}
}

func (h *hexTerrain) centre(q, r int) geometry.Vector {
	return geometry.Vector{X: h.across*float64(q) + h.across/2*float64(r), Y: 1.5 * h.across / math.Sqrt(3) * float64(r)}
}

func (h *hexTerrain) Static(level int32, minimum, maximum geometry.Vector, buf []geometry.Collider) []geometry.Collider {
	if level != 0 {
		return buf
	}
	row := 1.5 * h.across / math.Sqrt(3)
	shape, _ := geometry.NewPolygonShape(h.hex)
	for r := int(math.Floor(minimum.Y/row)) - 1; r <= int(math.Ceil(maximum.Y/row))+1; r++ {
		shift := h.across / 2 * float64(r)
		for q := int(math.Floor((minimum.X-shift)/h.across)) - 1; q <= int(math.Ceil((maximum.X-shift)/h.across))+1; q++ {
			if h.solid(q+h.churn, r) {
				buf = append(buf, geometry.Collider{Position: h.centre(q, r), Shape: shape, Layers: terrainLayer, Key: uint64(uint32(q)) | uint64(uint32(r))<<32})
			}
		}
	}
	return buf
}

func circle(t testing.TB, r float64) geometry.Shape {
	t.Helper()
	s, err := geometry.NewCircle(r)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func newWorld(t testing.TB, config Config, static StaticSource) *World {
	t.Helper()
	w, err := NewWorld(config, static)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

// clearOf fails if body i of w overlaps any static collider or other body by more than tol.
func clearOf(t *testing.T, w *World, i int32, tol float64) {
	t.Helper()
	b, _ := w.Body(i)
	if w.OverlapCircle(b.Level, b.Position, b.Shape.Radius()-tol, terrainLayer|bodyLayer, i) {
		t.Fatalf("body %d at %+v overlaps something", i, b.Position)
	}
}

func TestSlideAlongPost(t *testing.T) {
	for _, iterations := range []int{0, 4} {
		config := DefaultConfig()
		config.SlideIterations = iterations
		w := newWorld(t, config, nil)
		mover := w.Add(geometry.Collider{Shape: circle(t, 0.3), Layers: bodyLayer, Key: 1})
		w.Add(geometry.Collider{Position: geometry.Vector{X: 1, Y: 0.2}, Shape: circle(t, 0.3), Layers: bodyLayer, Key: 2})
		w.Build()
		for range 60 {
			w.MoveBody(mover, geometry.Vector{X: 0.1, Y: 0}, bodyLayer)
			clearOf(t, w, mover, 0)
		}
		b, _ := w.Body(mover)
		if iterations > 0 && b.Position.X < 2 {
			t.Fatalf("sliding: mover at %+v, want it past the post", b.Position)
		}
		if iterations == 0 && b.Position.X > 1 {
			t.Fatalf("no sliding: mover at %+v, want it stopped short of the post", b.Position)
		}
	}
}

func wallRow(q, r int) bool { return r == 1 }

func TestSlideAlongHexWall(t *testing.T) {
	for _, slide := range []bool{true, false} {
		config := DefaultConfig()
		config.SlideOnStatic = slide
		w := newWorld(t, config, newHexTerrain(t, 1, wallRow))
		mover := w.Add(geometry.Collider{Shape: circle(t, 0.3), Layers: bodyLayer})
		w.Build()
		step := geometry.Vector{X: 0.05, Y: 0.05}
		for range 100 {
			w.MoveBody(mover, step, terrainLayer)
			clearOf(t, w, mover, 0)
		}
		b, _ := w.Body(mover)
		if slide && b.Position.X < 2 {
			t.Fatalf("sliding: mover at %+v, want it slid along the wall", b.Position)
		}
		if !slide && b.Position.X > 1 {
			t.Fatalf("no static sliding: mover at %+v, want it stopped at the wall", b.Position)
		}
	}
}

func TestNoTunnellingAtSpeed(t *testing.T) {
	w := newWorld(t, DefaultConfig(), newHexTerrain(t, 1, func(q, r int) bool { return q == 20 && r == 0 }))
	mover := w.Add(geometry.Collider{Shape: circle(t, 0.1), Layers: bodyLayer})
	w.Add(geometry.Collider{Position: geometry.Vector{X: 8, Y: 0}, Shape: circle(t, 0.05), Layers: bodyLayer, Key: 1})
	w.Build()
	w.MoveBody(mover, geometry.Vector{X: 15, Y: 0}, bodyLayer|terrainLayer)
	if b, _ := w.Body(mover); b.Position.X > 8 {
		t.Fatalf("a 15 m step passed a post at 8 m: mover at %+v", b.Position)
	}
	w.SetPosition(1, geometry.Vector{X: 100, Y: 100})
	w.SetPosition(mover, geometry.Vector{})
	w.MoveBody(mover, geometry.Vector{X: 40, Y: 0}, bodyLayer|terrainLayer)
	if b, _ := w.Body(mover); b.Position.X > 20 {
		t.Fatalf("a 40 m step passed the hex at q = 20: mover at %+v", b.Position)
	}
}

// TestOrderIndependence moves a body through a crowd added in two orders and checks it ends bit for bit in the same place.
func TestOrderIndependence(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 3))
	var crowd []geometry.Vector
	for range 40 {
		crowd = append(crowd, geometry.Vector{X: rng.Float64()*6 + 1, Y: rng.Float64()*2 - 1})
	}
	run := func(perm []int) geometry.Vector {
		w := newWorld(t, DefaultConfig(), newHexTerrain(t, 1, func(q, r int) bool { return r == 3 || r == -3 }))
		for _, i := range perm {
			w.Add(geometry.Collider{Position: crowd[i], Shape: circle(t, 0.2), Layers: bodyLayer, Key: uint64(i) + 1})
		}
		mover := w.Add(geometry.Collider{Position: geometry.Vector{X: 0, Y: 0}, Shape: circle(t, 0.3), Layers: bodyLayer})
		w.Build()
		for range 200 {
			w.MoveBody(mover, geometry.Vector{X: 0.05, Y: 0.01}, bodyLayer|terrainLayer)
		}
		b, _ := w.Body(mover)
		return b.Position
	}
	order := make([]int, len(crowd))
	for i := range order {
		order[i] = i
	}
	a := run(order)
	rng.Shuffle(len(order), func(i, j int) { order[i], order[j] = order[j], order[i] })
	if b := run(order); a != b {
		t.Fatalf("the mover ended at %+v with one order and %+v with another", a, b)
	}
}

func TestDegenerateInputs(t *testing.T) {
	nan, inf := math.NaN(), math.Inf(1)
	if _, err := geometry.NewCircle(-1); err == nil {
		t.Error("geometry.NewCircle(-1) gave no error")
	}
	if _, err := geometry.NewCircle(nan); err == nil {
		t.Error("geometry.NewCircle(NaN) gave no error")
	}
	if _, err := geometry.NewBox(1, inf); err == nil {
		t.Error("geometry.NewBox(1, Inf) gave no error")
	}
	for _, v := range [][]geometry.Vector{nil, {{X: 0, Y: 0}, {X: 1, Y: 0}}, {{X: 0, Y: 0}, {X: 0, Y: 1}, {X: 1, Y: 0}}, {{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 1, Y: 0}, {X: 0, Y: 1}}, {{X: 0, Y: 0}, {X: nan, Y: 0}, {X: 0, Y: 1}}} {
		if _, err := geometry.NewPolygon(v); err == nil {
			t.Errorf("geometry.NewPolygon(%v) gave no error", v)
		}
	}
	if _, err := geometry.NewPolygonShape(nil); err == nil {
		t.Error("geometry.NewPolygonShape(nil) gave no error")
	}
	if _, err := NewWorld(Config{}, nil); err == nil {
		t.Error("NewWorld accepted the zero Config")
	}
	if _, err := broadphase.NewIndex(0, 1, 0, 0); err == nil {
		t.Error("broadphase.NewIndex accepted a zero bucket size")
	}
	if _, err := broadphase.NewIndex(2, 0, 0, 0); err == nil {
		t.Error("broadphase.NewIndex accepted a zero level spacing")
	}
	w := newWorld(t, DefaultConfig(), newHexTerrain(t, 1, wallRow))
	post := w.Add(geometry.Collider{Shape: circle(t, 0.3), Layers: bodyLayer, Key: 1})
	mover := w.Add(geometry.Collider{Shape: circle(t, 0.3), Layers: bodyLayer, Key: 2}) // coincident with the post
	point := w.Add(geometry.Collider{Position: geometry.Vector{X: -3, Y: 0}, Shape: circle(t, 0), Layers: bodyLayer, Key: 3})
	lost := w.Add(geometry.Collider{Position: geometry.Vector{X: nan, Y: 0}, Shape: circle(t, 0.3), Layers: bodyLayer, Key: 4})
	box, _ := geometry.NewBox(0.2, 0.2)
	crate := w.Add(geometry.Collider{Position: geometry.Vector{X: -6, Y: 0}, Shape: box, Layers: bodyLayer, Key: 5})
	w.Add(geometry.Collider{Position: geometry.Vector{X: 3, Y: 0}, Layers: bodyLayer, Key: 6}) // no shape
	w.Build()
	for _, d := range []geometry.Vector{{X: nan, Y: 0}, {X: 0, Y: inf}, {}} {
		if got := w.MoveBody(mover, d, bodyLayer); got != (geometry.Vector{}) {
			t.Errorf("MoveBody by %v moved %v", d, got)
		}
	}
	if got := w.MoveBody(mover, geometry.Vector{X: 0.1, Y: 0}, bodyLayer); got.X <= 0 {
		t.Errorf("a body coincident with a post could not move away: %v", got)
	}
	if got := w.MoveBody(point, geometry.Vector{X: 0.1, Y: 0}, bodyLayer); got.X <= 0 {
		t.Errorf("a zero-radius body did not move: %v", got)
	}
	if got := w.MoveBody(lost, geometry.Vector{X: 0.1, Y: 0}, bodyLayer); got != (geometry.Vector{}) {
		t.Errorf("a body at NaN moved %v", got)
	}
	if got := w.MoveBody(crate, geometry.Vector{X: 0.1, Y: 0}, bodyLayer); got != (geometry.Vector{}) {
		t.Errorf("a box moved %v: only circles sweep", got)
	}
	if got := w.MoveBody(99, geometry.Vector{X: 0.1, Y: 0}, bodyLayer); got != (geometry.Vector{}) {
		t.Errorf("an out-of-range body moved %v", got)
	}
	if got := w.MoveBody(point, geometry.Vector{X: 1e300, Y: 0}, bodyLayer|terrainLayer); got.X > w.Config().MaxDistance {
		t.Errorf("a huge step went %v", got)
	}
	_ = post
	if w.OverlapCircle(0, geometry.Vector{X: nan, Y: 0}, 1, bodyLayer, -1) || w.OverlapCircle(0, geometry.Vector{}, nan, bodyLayer, -1) {
		t.Error("OverlapCircle with NaN overlapped")
	}
	if _, ok := w.Raycast(0, geometry.Vector{}, geometry.Vector{X: nan, Y: 1}, bodyLayer); ok {
		t.Error("Raycast to NaN hit")
	}
	if w.Visible(0, geometry.Vector{}, geometry.Vector{X: inf, Y: 0}, terrainLayer) {
		t.Error("an infinite sight line is visible")
	}
	if !w.Visible(0, geometry.Vector{X: 1, Y: 1}, geometry.Vector{X: 1, Y: 1}, terrainLayer) {
		t.Error("a point cannot see itself")
	}
	ix, _ := broadphase.NewIndex(2, 1, 1024, 1024)
	ix.Add(geometry.Point{X: float32(nan)})
	ix.Add(geometry.Point{X: 1e30})
	ix.Build()
	if got := ix.Near(geometry.Point{}, float32(nan), nil); len(got) != 0 {
		t.Errorf("Near with a NaN radius found %v", got)
	}
	if got := ix.Near(geometry.Point{}, 1e38, nil); len(got) != 1 {
		t.Errorf("Near with a huge radius found %v, want the finite far point", got)
	}
}

func TestRaycastAndVisible(t *testing.T) {
	terrain := newHexTerrain(t, 1, func(q, r int) bool { return q == 4 && r == 0 })
	w := newWorld(t, DefaultConfig(), terrain)
	w.Add(geometry.Collider{Position: geometry.Vector{X: 2, Y: 3}, Shape: circle(t, 0.5), Layers: bodyLayer, Key: 7})
	w.Build()
	hit, ok := w.Raycast(0, geometry.Vector{}, geometry.Vector{X: 10, Y: 0}, terrainLayer|bodyLayer)
	if !ok || hit.Body != -1 || math.Abs(hit.Fraction*10-3.5) > 1e-9 || math.Abs(hit.Normal.X+1) > 1e-9 {
		t.Fatalf("ray along +X: %+v %v, want the hex face at x = 3.5", hit, ok)
	}
	if hit, ok := w.Raycast(0, geometry.Vector{X: 2, Y: 0}, geometry.Vector{X: 2, Y: 10}, terrainLayer|bodyLayer); !ok || hit.Body != 0 || math.Abs(hit.Fraction*10-2.5) > 1e-9 {
		t.Fatalf("ray along +Y: %+v %v, want the body at y = 2.5", hit, ok)
	}
	wall := terrain.centre(4, 0)
	switch {
	case w.Visible(0, geometry.Vector{}, geometry.Vector{X: 8, Y: 0}, terrainLayer):
		t.Fatal("saw through the hex")
	case !w.Visible(0, geometry.Vector{}, wall, terrainLayer):
		t.Fatal("the hex itself should be visible")
	case !w.Visible(0, geometry.Vector{X: 0, Y: 1}, geometry.Vector{X: 8, Y: 1}, terrainLayer):
		t.Fatal("a line clear of the hex was blocked")
	case !w.Visible(1, geometry.Vector{}, geometry.Vector{X: 8, Y: 0}, terrainLayer):
		t.Fatal("level 1 has no hex, but sight was blocked")
	}
}

func TestIndexNear(t *testing.T) {
	ix, err := broadphase.NewIndex(2, 1.5, 1024, 1024)
	if err != nil {
		t.Fatal(err)
	}
	rng := rand.New(rand.NewPCG(5, 5))
	for range 2000 {
		ix.Add(geometry.Point{X: rng.Float32()*100 - 50, Y: rng.Float32()*100 - 50, Z: float32(rng.IntN(3))})
	}
	ix.Build()
	ix.Forget(10)
	var got []int32
	for range 300 {
		p := geometry.Point{X: rng.Float32()*100 - 50, Y: rng.Float32()*100 - 50, Z: float32(rng.IntN(3))}
		radius := rng.Float32() * 20
		got = ix.Near(p, radius, got[:0])
		var want []int32
		for i := range int32(ix.Len()) {
			if ix.Alive(i) && ix.Distance(p, ix.Point(i)) <= radius {
				want = append(want, i)
			}
		}
		if !slices.Equal(got, want) {
			t.Fatalf("Near(%+v, %v) = %v, want %v", p, radius, got, want)
		}
	}
}

// arena is a crowd of circles in a ring of hex rock, every fifth one standing still, the rest steered by a seeded generator; tick rebuilds the world and moves every mover, as a consumer's pass would.
type arena struct {
	body    geometry.Shape
	w       *World
	terrain *hexTerrain
	pos     []geometry.Vector
	dir     []geometry.Vector
	moves   []bool
	rng     *rand.Rand
	ticks   int
}

func arenaRock(radius int) func(q, r int) bool {
	return func(q, r int) bool {
		d := (abs(q) + abs(r) + abs(q+r)) / 2
		h := uint32(int32(q))*0x9E3779B1 ^ uint32(int32(r))*0x85EBCA77
		h ^= h >> 15
		return d > radius || h%11 == 0
	}
}

func abs(v int) int { return max(v, -v) }

func newArena(t testing.TB, n int, seed uint64, config Config) *arena {
	radius := int(math.Sqrt(float64(n)) * 1.2)
	a := &arena{body: circle(t, 0.3), terrain: newHexTerrain(t, 1, arenaRock(radius)), rng: rand.New(rand.NewPCG(seed, 1))}
	a.w = newWorld(t, config, a.terrain)
	used := map[[2]int]bool{}
	for len(a.pos) < n {
		q, r := a.rng.IntN(2*radius+1)-radius, a.rng.IntN(2*radius+1)-radius
		if arenaRock(radius)(q, r) || used[[2]int{q, r}] {
			continue
		}
		used[[2]int{q, r}] = true
		a.pos = append(a.pos, a.terrain.centre(q, r))
		ang := a.rng.Float64() * 2 * math.Pi
		a.dir = append(a.dir, geometry.Vector{X: math.Cos(ang), Y: math.Sin(ang)}.Scale(1.4/60))
		a.moves = append(a.moves, len(a.pos)%5 != 0)
	}
	return a
}

func (a *arena) tick() {
	a.ticks++
	w := a.w
	w.Reset()
	for i, p := range a.pos {
		w.Add(geometry.Collider{Position: p, Shape: a.body, Layers: bodyLayer, Key: uint64(i)})
	}
	w.Build()
	for i := range a.pos {
		if !a.moves[i] {
			continue
		}
		if (a.ticks+i)%120 == 0 {
			ang := a.rng.Float64() * 2 * math.Pi
			a.dir[i] = geometry.Vector{X: math.Cos(ang), Y: math.Sin(ang)}.Scale(1.4 / 60)
		}
		w.MoveBody(int32(i), a.dir[i], bodyLayer|terrainLayer)
		b := &w.bodies[i]
		a.pos[i] = b.Position
	}
}

func (a *arena) hash() uint64 {
	h := uint64(broadphase.HashOffset)
	for _, p := range a.pos {
		h = broadphase.HashUint(broadphase.HashUint(h, math.Float64bits(p.X)), math.Float64bits(p.Y))
	}
	return h
}

func TestDeterminism(t *testing.T) {
	run := func() uint64 {
		a := newArena(t, 1000, 7, DefaultConfig())
		for range 600 {
			a.tick()
		}
		return a.hash()
	}
	if x, y := run(), run(); x != y {
		t.Fatalf("two runs ended with hashes %x and %x", x, y)
	}
	a := newArena(t, 1000, 7, DefaultConfig())
	for range 300 {
		a.tick()
	}
	for i := range a.pos {
		clearOf(t, a.w, int32(i), 1e-9)
	}
}

// TestNoAllocations sizes the config for the scene and checks, with no warm-up, that ticks, queries and terrain churn (the source changing which cells are solid, as chunk streaming does) allocate nothing and grow nothing.
func TestNoAllocations(t *testing.T) {
	config := DefaultConfig()
	config.Capacity = Capacity{Bodies: 1000, Candidates: 256, Planes: 64, Results: 1000}
	a := newArena(t, 1000, 9, config)
	ix, err := broadphase.NewIndex(config.BucketSize, 1, config.Capacity.Bodies, config.Capacity.Results)
	if err != nil {
		t.Fatal(err)
	}
	s, _ := geometry.NewSector(geometry.Point{}, 1, 0, 3, 90)
	found := make([]int32, 0, 1000)
	allocs := testing.AllocsPerRun(100, func() {
		a.terrain.churn++
		a.tick()
		ix.Reset()
		for _, p := range a.pos {
			ix.Add(geometry.Point{X: float32(p.X), Y: float32(p.Y)})
		}
		ix.Build()
		found = ix.Near(geometry.Point{}, 10, found[:0])
		found = a.w.QuerySector(0, &s, bodyLayer, found[:0])
		found = a.w.QueryCircle(0, geometry.Vector{}, 4, bodyLayer, found[:0])
		a.w.Raycast(0, geometry.Vector{}, geometry.Vector{X: 30, Y: 7}, terrainLayer|bodyLayer)
		a.w.Visible(0, geometry.Vector{}, geometry.Vector{X: -30, Y: 7}, terrainLayer)
	})
	if allocs != 0 {
		t.Fatalf("%v allocations per tick", allocs)
	}
	if g := a.w.Growths() + ix.Growths(); g != 0 {
		t.Fatalf("%d buffer growths past the configured capacity", g)
	}
}

// BenchmarkScale reports the tick-time distribution of 5000 and 50000 circle colliders, four in five moving, in a hex-rock arena (report-only).
func BenchmarkScale(b *testing.B) {
	for _, n := range []int{5000, 50000} {
		b.Run(itoa(n), func(b *testing.B) {
			config := DefaultConfig()
			config.Capacity.Bodies = n
			a := newArena(b, n, 1, config)
			for range 60 {
				a.tick()
			}
			ticks := max(b.N, 200)
			durs := make([]time.Duration, ticks)
			b.ReportAllocs()
			b.ResetTimer()
			for i := range ticks {
				t0 := time.Now()
				a.tick()
				durs[i] = time.Since(t0)
			}
			b.StopTimer()
			slices.Sort(durs)
			b.ReportMetric(float64(durs[ticks/2].Nanoseconds()), "p50-tick-ns")
			b.ReportMetric(float64(durs[ticks*99/100].Nanoseconds()), "p99-tick-ns")
			b.ReportMetric(float64(a.w.Growths()), "growths")
		})
	}
}

func itoa(n int) string {
	if n >= 1000 {
		return itoa(n/1000) + "k"
	}
	return string(rune('0'+n/100%10)) + string(rune('0'+n/10%10)) + string(rune('0'+n%10))
}
