package scene

import (
	"math"
	"testing"

	"github.com/BemusedVermin/achlydesa-heron/engine/core"
)

// ent returns a test entity with index i.
func ent(t *testing.T, i int) core.Entity {
	t.Helper()
	var e core.Entity
	if err := e.UnmarshalJSON([]byte("[" + string(rune('0'+i)) + ",0]")); err != nil {
		t.Fatal(err)
	}
	return e
}

func TestPick(t *testing.T) {
	cam := Camera{X: 10, Y: 5, Scale: 20}
	sprites := []Sprite{
		{Entity: ent(t, 1), At: core.Point{X: 10, Y: 5}, Radius: 1},
		{Entity: ent(t, 2), At: core.Point{X: 10.5, Y: 5}, Radius: 1},
		{Entity: ent(t, 3), At: core.Point{X: 0, Y: 0}, Radius: 0.01},
		{Entity: ent(t, 4), At: core.Point{X: 20, Y: 5}, Radius: 1},
		{Entity: ent(t, 5), At: core.Point{X: 20, Y: 5}, Radius: 1},
		{At: core.Point{X: 15, Y: 5}, Radius: 1},
		{Entity: ent(t, 6), At: core.Point{X: 10, Y: 8}, HalfW: 2, HalfH: 0.5, Radius: 0.01},
	}
	const w, h = 200, 100
	cases := []struct {
		name string
		x, y float32
		want int
	}{
		{"centre of first", 100, 50, 0},
		{"overlap prefers nearest centre", 108, 50, 1},
		{"outside every sprite", 150, 90, -1},
		{"tiny sprite gets the minimum pick radius", -100 + 3, -50, 2},
		{"tie goes to the topmost", 300, 50, 4},
		{"zero entity never picked", 200, 50, -1},
		{"rectangle covers its corner", 100 + 39, 110 + 9, 6},
		{"rectangle is not a circle of its half-width", 100, 110 + 30, -1},
	}
	for _, c := range cases {
		if got := Pick(sprites, cam, c.x, c.y, w, h, 4); got != c.want {
			t.Errorf("%s: pick = %d, want %d", c.name, got, c.want)
		}
	}
}

func TestZoomKeepsCursorPoint(t *testing.T) {
	const w, h = 640, 480
	c := Camera{X: 3, Y: -2, Scale: 20}
	const minScale, maxScale = 0.5, 500
	for _, f := range []float32{1.15, 1 / 1.15, 1e6, 1e-6} {
		wx, wy := c.ToWorld(100, 400, w, h)
		z := c.ZoomAt(100, 400, w, h, f, minScale, maxScale)
		if z.Scale < minScale || z.Scale > maxScale {
			t.Fatalf("zoom %v gave scale %v", f, z.Scale)
		}
		gx, gy := z.ToWorld(100, 400, w, h)
		if math.Abs(float64(gx-wx)) > 1e-3 || math.Abs(float64(gy-wy)) > 1e-3 {
			t.Fatalf("zoom %v moved the cursor's world point from (%v,%v) to (%v,%v)", f, wx, wy, gx, gy)
		}
	}
	p := c.Pan(40, -20)
	if p.X != 1 || p.Y != -1 {
		t.Fatalf("pan gave %v,%v, want 1,-1", p.X, p.Y)
	}
}

func TestPickRotatedRect(t *testing.T) {
	cam := Camera{Scale: 10}
	const w, h = 200, 200
	// A 4 by 1 metre bar turned a quarter turn stands upright: 10 px wide, 40 px tall about (100, 100).
	sprites := []Sprite{{Entity: ent(t, 1), HalfW: 2, HalfH: 0.5, Angle: math.Pi / 2}}
	if got := Pick(sprites, cam, 100, 100+18, w, h, 0); got != 0 {
		t.Errorf("point along the turned bar not picked")
	}
	if got := Pick(sprites, cam, 100+18, 100, w, h, 0); got != -1 {
		t.Errorf("point where the unturned bar would be was picked")
	}
	if n := testing.AllocsPerRun(100, func() { Pick(sprites, cam, 100, 118, w, h, 0) }); n != 0 {
		t.Errorf("pick allocates %v times", n)
	}
}
