package texture

import (
	"image"
	"math"
	"testing"

	"github.com/BemusedVermin/achlydesa-heron/render/scene"
	"github.com/hajimehoshi/ebiten/v2"
)

func near(a, b float32) bool { return math.Abs(float64(a-b)) < 1e-3 }

func TestFitSrc(t *testing.T) {
	b := image.Rect(0, 0, 64, 32)
	cases := []struct {
		name string
		src  image.Rectangle
		want image.Rectangle
		ok   bool
	}{
		{"zero means whole image", image.Rectangle{}, b, true},
		{"inside kept", image.Rect(8, 0, 24, 16), image.Rect(8, 0, 24, 16), true},
		{"clipped to bounds", image.Rect(48, 16, 80, 40), image.Rect(48, 16, 64, 32), true},
		{"outside is nothing", image.Rect(100, 100, 110, 110), image.Rectangle{}, false},
	}
	for _, c := range cases {
		got, ok := FitSrc(b, c.src)
		if ok != c.ok || (ok && got != c.want) {
			t.Errorf("%s: FitSrc = %v, %v; want %v, %v", c.name, got, ok, c.want, c.ok)
		}
	}
}

func TestAppendQuadWidthSpansDiameter(t *testing.T) {
	cam := scene.Camera{Scale: 20}
	sp := scene.Sprite{At: scene.Vector{X: 1, Y: 2}, Radius: 0.5}
	x, y := cam.ToScreen(sp.At, 200, 100)
	src := image.Rect(10, 20, 30, 60)
	vs, is := AppendQuad(make([]ebiten.Vertex, 3), nil, src, x, y, sp.Radius*cam.Scale, 0, 0, 1, White, false, false)
	q := vs[3:]
	if len(q) != 4 || len(is) != 6 || is[0] != 3 {
		t.Fatalf("got %d vertices, indices %v", len(q), is)
	}
	if w := q[1].DstX - q[0].DstX; !near(w, 20) {
		t.Errorf("width %v px, want 2*Radius*Scale = 20", w)
	}
	if h := q[2].DstY - q[0].DstY; !near(h, 40) {
		t.Errorf("height %v px, want 40 (keeps the 1:2 source aspect)", h)
	}
	if cx, cy := (q[0].DstX+q[3].DstX)/2, (q[0].DstY+q[3].DstY)/2; !near(cx, x) || !near(cy, y) {
		t.Errorf("centre (%v,%v), want (%v,%v)", cx, cy, x, y)
	}
	if q[0].SrcX != 10 || q[0].SrcY != 20 || q[3].SrcX != 30 || q[3].SrcY != 60 {
		t.Errorf("source corners %v,%v %v,%v", q[0].SrcX, q[0].SrcY, q[3].SrcX, q[3].SrcY)
	}
}

func TestAppendQuadDoesNotAllocate(t *testing.T) {
	img := ebiten.NewImage(4, 4)
	vs, is := make([]ebiten.Vertex, 0, 8), make([]uint32, 0, 12)
	if n := testing.AllocsPerRun(20, func() {
		vs, is = vs[:0], is[:0]
		for range 2 {
			src, _ := FitSrc(img.Bounds(), image.Rectangle{})
			vs, is = AppendQuad(vs, is, src, 0, 0, 5, 0, 0.6, 0.8, White, true, true)
		}
	}); n != 0 {
		t.Errorf("sprite quads allocate %v times a frame", n)
	}
}

func TestAppendQuadRotated(t *testing.T) {
	sp := scene.Sprite{Angle: math.Pi / 2}
	sin, cos := sp.SinCos()
	vs, _ := AppendQuad(nil, nil, image.Rect(0, 0, 4, 2), 100, 50, 20, 10, sin, cos, White, false, false)
	// A quarter turn clockwise on screen takes the top-left corner (-20, -10) to (10, -20) and the top-right (20, -10) to (10, 20).
	if !near(vs[0].DstX, 110) || !near(vs[0].DstY, 30) || !near(vs[1].DstX, 110) || !near(vs[1].DstY, 70) {
		t.Errorf("rotated corners (%v,%v) (%v,%v), want (110,30) (110,70)", vs[0].DstX, vs[0].DstY, vs[1].DstX, vs[1].DstY)
	}
	if !near(vs[3].DstX, 90) || !near(vs[3].DstY, 70) {
		t.Errorf("bottom-right corner (%v,%v), want (90,70)", vs[3].DstX, vs[3].DstY)
	}
	if s, c := (&scene.Sprite{}).SinCos(); s != 0 || c != 1 {
		t.Errorf("unrotated sincos = %v, %v", s, c)
	}
}

func TestAppendQuadMirrorSwapsSource(t *testing.T) {
	src := image.Rect(10, 20, 30, 60)
	for _, c := range []struct {
		name           string
		flipX, flipY   bool
		x0, y0, x1, y1 float32
	}{
		{"none", false, false, 10, 20, 30, 60},
		{"horizontal", true, false, 30, 20, 10, 60},
		{"vertical", false, true, 10, 60, 30, 20},
		{"both", true, true, 30, 60, 10, 20},
	} {
		vs, _ := AppendQuad(nil, nil, src, 0, 0, 5, 5, 0, 1, White, c.flipX, c.flipY)
		if vs[0].SrcX != c.x0 || vs[0].SrcY != c.y0 || vs[3].SrcX != c.x1 || vs[3].SrcY != c.y1 {
			t.Errorf("%s: source corners (%v,%v) (%v,%v)", c.name, vs[0].SrcX, vs[0].SrcY, vs[3].SrcX, vs[3].SrcY)
		}
		if vs[0].DstX != -5 || vs[0].DstY != -5 {
			t.Errorf("%s: destination moved: (%v,%v)", c.name, vs[0].DstX, vs[0].DstY)
		}
	}
}
