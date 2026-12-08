package render

import (
	"image"
	"math"
	"testing"

	engine "github.com/BemusedVermin/achlydesa-heron/engine"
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
		got, ok := fitSrc(b, c.src)
		if ok != c.ok || (ok && got != c.want) {
			t.Errorf("%s: fitSrc = %v, %v; want %v, %v", c.name, got, ok, c.want, c.ok)
		}
	}
}

func TestAppendQuadWidthSpansDiameter(t *testing.T) {
	cam := Camera{Scale: 20}
	sp := Sprite{At: engine.Point{X: 1, Y: 2}, Radius: 0.5}
	x, y := cam.ToScreen(sp.At, 200, 100)
	src := image.Rect(10, 20, 30, 60)
	vs, is := appendQuad(make([]ebiten.Vertex, 3), nil, src, x, y, sp.Radius*cam.Scale, 0, 0, 1, white)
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

func TestSpriteQuadsDoNotAllocate(t *testing.T) {
	img := ebiten.NewImage(4, 4)
	v := &Viewer{Options: DefaultOptions()}
	v.sprites = append(v.sprites[:0], Sprite{Radius: 1, Image: img}, Sprite{Radius: 1, Image: img})
	if n := testing.AllocsPerRun(20, func() {
		v.quadVs, v.quadIs = v.quadVs[:0], v.quadIs[:0]
		for i := range v.sprites {
			src, _ := fitSrc(v.sprites[i].Image.Bounds(), v.sprites[i].Src)
			v.quadVs, v.quadIs = appendQuad(v.quadVs, v.quadIs, src, 0, 0, 5, 0, 0.6, 0.8, white)
		}
	}); n != 0 {
		t.Errorf("sprite quads allocate %v times a frame", n)
	}
}

func TestAppendQuadRotated(t *testing.T) {
	sp := Sprite{Angle: math.Pi / 2}
	sin, cos := sp.sincos()
	vs, _ := appendQuad(nil, nil, image.Rect(0, 0, 4, 2), 100, 50, 20, 10, sin, cos, white)
	// A quarter turn clockwise on screen takes the top-left corner (-20, -10) to (10, -20) and the top-right (20, -10) to (10, 20).
	if !near(vs[0].DstX, 110) || !near(vs[0].DstY, 30) || !near(vs[1].DstX, 110) || !near(vs[1].DstY, 70) {
		t.Errorf("rotated corners (%v,%v) (%v,%v), want (110,30) (110,70)", vs[0].DstX, vs[0].DstY, vs[1].DstX, vs[1].DstY)
	}
	if !near(vs[3].DstX, 90) || !near(vs[3].DstY, 70) {
		t.Errorf("bottom-right corner (%v,%v), want (90,70)", vs[3].DstX, vs[3].DstY)
	}
	if s, c := (&Sprite{}).sincos(); s != 0 || c != 1 {
		t.Errorf("unrotated sincos = %v, %v", s, c)
	}
}
