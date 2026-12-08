package render

import (
	"math"
	"strings"
	"testing"
	"testing/fstest"

	engine "github.com/BemusedVermin/achlydesa-heron/engine"
	"github.com/hajimehoshi/ebiten/v2"
)

// ent returns a test entity with index i.
func ent(t *testing.T, i int) engine.Entity {
	t.Helper()
	var e engine.Entity
	if err := e.UnmarshalJSON([]byte("[" + string(rune('0'+i)) + ",0]")); err != nil {
		t.Fatal(err)
	}
	return e
}

func TestPick(t *testing.T) {
	cam := Camera{X: 10, Y: 5, Scale: 20}
	sprites := []Sprite{
		{Entity: ent(t, 1), At: engine.Point{X: 10, Y: 5}, Radius: 1},
		{Entity: ent(t, 2), At: engine.Point{X: 10.5, Y: 5}, Radius: 1},
		{Entity: ent(t, 3), At: engine.Point{X: 0, Y: 0}, Radius: 0.01},
		{Entity: ent(t, 4), At: engine.Point{X: 20, Y: 5}, Radius: 1},
		{Entity: ent(t, 5), At: engine.Point{X: 20, Y: 5}, Radius: 1},
		{At: engine.Point{X: 15, Y: 5}, Radius: 1},
		{Entity: ent(t, 6), At: engine.Point{X: 10, Y: 8}, HalfW: 2, HalfH: 0.5, Radius: 0.01},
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
		if got := pick(sprites, cam, c.x, c.y, w, h, 4); got != c.want {
			t.Errorf("%s: pick = %d, want %d", c.name, got, c.want)
		}
	}
}

func TestPin(t *testing.T) {
	a, b := engine.Entity{}, engine.Entity{}
	if err := a.UnmarshalJSON([]byte(`[2,0]`)); err != nil {
		t.Fatal(err)
	}
	if err := b.UnmarshalJSON([]byte(`[3,0]`)); err != nil {
		t.Fatal(err)
	}
	var p pinState
	if got := p.target(a, false); got != a {
		t.Fatalf("hover without pin shows %v, want %v", got, a)
	}
	if got := p.target(a, true); got != a {
		t.Fatalf("click on a shows %v", got)
	}
	if got := p.target(b, false); got != a {
		t.Fatalf("pinned a, hovering b shows %v", got)
	}
	if got := p.target(engine.Entity{}, true); !got.IsZero() || !p.pinned.IsZero() {
		t.Fatalf("click on empty space left pin %v", p.pinned)
	}
	if got := p.target(b, false); got != b {
		t.Fatalf("after unpin, hovering b shows %v", got)
	}
}

func TestZoomKeepsCursorPoint(t *testing.T) {
	const w, h = 640, 480
	c := Camera{X: 3, Y: -2, Scale: 20}
	const minScale, maxScale = 0.5, 500
	for _, f := range []float32{1.15, 1 / 1.15, 1e6, 1e-6} {
		wx, wy := c.ToWorld(100, 400, w, h)
		z := c.zoomAt(100, 400, w, h, f, minScale, maxScale)
		if z.Scale < minScale || z.Scale > maxScale {
			t.Fatalf("zoom %v gave scale %v", f, z.Scale)
		}
		gx, gy := z.ToWorld(100, 400, w, h)
		if math.Abs(float64(gx-wx)) > 1e-3 || math.Abs(float64(gy-wy)) > 1e-3 {
			t.Fatalf("zoom %v moved the cursor's world point from (%v,%v) to (%v,%v)", f, wx, wy, gx, gy)
		}
	}
	p := c.pan(40, -20)
	if p.X != 1 || p.Y != -1 {
		t.Fatalf("pan gave %v,%v, want 1,-1", p.X, p.Y)
	}
}

func TestOptionsValidate(t *testing.T) {
	if err := DefaultOptions().Validate(); err != nil {
		t.Fatalf("DefaultOptions invalid: %v", err)
	}
	if (Options{}).Validate() == nil {
		t.Fatal("zero Options passed validation")
	}
	cases := []struct {
		name  string
		edit  func(*Options)
		field string
	}{
		{"zero min scale", func(o *Options) { o.Camera.MinScale = 0 }, "Camera.MinScale"},
		{"max below min", func(o *Options) { o.Camera.MaxScale = 0.1 }, "Camera.MaxScale"},
		{"start outside limits", func(o *Options) { o.Camera.StartScale = 1000 }, "Camera.StartScale"},
		{"zoom step not above 1", func(o *Options) { o.Camera.ZoomStep = 1 }, "Camera.ZoomStep"},
		{"NaN pick radius", func(o *Options) { o.Camera.PickPixels = float32(math.NaN()) }, "Camera.PickPixels"},
		{"zero ring width", func(o *Options) { o.Draw.RingWidth = 0 }, "Draw.RingWidth"},
		{"unknown filter", func(o *Options) { o.Draw.Filter = 99 }, "Draw.Filter"},
		{"duplicate key", func(o *Options) { o.Keys.Inspector = o.Keys.Overlay }, "Keys.Inspector"},
		{"out of range key", func(o *Options) { o.Keys.Inspector = -5 }, "Keys.Inspector"},
		{"pin and pan share a button", func(o *Options) { o.Mouse.Pan = o.Mouse.Pin }, "Mouse.Pan"},
		{"zero refresh", func(o *Options) { o.Layout.RefreshFrames = 0 }, "Layout.RefreshFrames"},
		{"zero stats window", func(o *Options) { o.Stats.Window = 0 }, "Stats.Window"},
		{"queue below a tick's input", func(o *Options) { o.Input.QueueCap = engine.MaxInputActions - 1 }, "Input.QueueCap"},
	}
	for _, c := range cases {
		o := DefaultOptions()
		c.edit(&o)
		err := o.Validate()
		if err == nil || !strings.Contains(err.Error(), c.field) {
			t.Errorf("%s: Validate = %v, want an error naming %s", c.name, err, c.field)
		}
	}
	o := DefaultOptions()
	o.Keys.Overlay, o.Keys.Inspector, o.Mouse.Pin, o.Mouse.Pan = KeyNone, KeyNone, MouseNone, MouseNone
	if err := o.Validate(); err != nil {
		t.Errorf("unbound keys and buttons rejected: %v", err)
	}
	v := &Viewer{Sim: &engine.Engine{}, Scene: nilScene{}}
	if err := v.Update(); err == nil {
		t.Error("Update ran with zero Options")
	}
	v.Options = DefaultOptions()
	v.Painters = []Painter{keyPainter{ebiten.KeyF5}, keyPainter{v.Options.Keys.Overlay}}
	if err := v.Update(); err == nil || !strings.Contains(err.Error(), "Painters[1]") {
		t.Errorf("painter key clashing with Keys.Overlay: Update = %v", err)
	}
	if err := v.checkKeys(); err == nil {
		t.Error("checkKeys passed a clash")
	}
	v.Painters = v.Painters[:1]
	if n := testing.AllocsPerRun(20, func() { _ = v.checkKeys() }); n != 0 {
		t.Errorf("checkKeys allocates %v times a tick", n)
	}
}

type keyPainter struct{ k ebiten.Key }

func (keyPainter) Update(*engine.Engine) error                             { return nil }
func (keyPainter) Paint(*engine.Engine, *ebiten.Image, Camera)             {}
func (keyPainter) Sprites(_ *engine.Engine, _ Camera, b []Sprite) []Sprite { return b }
func (p keyPainter) AppendKeys(b []ebiten.Key) []ebiten.Key                { return append(b, p.k) }
func (keyPainter) AppendOverlay(b []byte) []byte                           { return b }

type nilScene struct{}

func (nilScene) Input(_ *engine.Engine, _ Camera, _, _ int, b []engine.InputAction) []engine.InputAction {
	return b
}
func (nilScene) Stepped(*engine.Engine)                        {}
func (nilScene) Sprites(_ *engine.Engine, b []Sprite) []Sprite { return b }
func (nilScene) DrawUI(*engine.Engine, *ebiten.Image, Camera)  {}

func TestPickRotatedRect(t *testing.T) {
	cam := Camera{Scale: 10}
	const w, h = 200, 200
	// A 4 by 1 metre bar turned a quarter turn stands upright: 10 px wide, 40 px tall about (100, 100).
	sprites := []Sprite{{Entity: ent(t, 1), HalfW: 2, HalfH: 0.5, Angle: math.Pi / 2}}
	if got := pick(sprites, cam, 100, 100+18, w, h, 0); got != 0 {
		t.Errorf("point along the turned bar not picked")
	}
	if got := pick(sprites, cam, 100+18, 100, w, h, 0); got != -1 {
		t.Errorf("point where the unturned bar would be was picked")
	}
	if n := testing.AllocsPerRun(100, func() { pick(sprites, cam, 100, 118, w, h, 0) }); n != 0 {
		t.Errorf("pick allocates %v times", n)
	}
}

// countScene counts calls and returns one queued action per Input.
type countScene struct{ inputs, stepped int }

func (c *countScene) Input(_ *engine.Engine, _ Camera, _, _ int, b []engine.InputAction) []engine.InputAction {
	c.inputs++
	return append(b, engine.InputAction{Value: float32(c.inputs)})
}
func (c *countScene) Stepped(*engine.Engine)                        { c.stepped++ }
func (c *countScene) Sprites(_ *engine.Engine, b []Sprite) []Sprite { return b }
func (c *countScene) DrawUI(*engine.Engine, *ebiten.Image, Camera)  {}

func TestPauseQueuesInput(t *testing.T) {
	sim, err := engine.Load(&engine.Registry{}, fstest.MapFS{}, 1)
	if err != nil {
		t.Fatal(err)
	}
	sc := &countScene{}
	v := &Viewer{Sim: sim, Scene: sc, Options: DefaultOptions(), Paused: true}
	extra := engine.MaxInputActions + 2
	for range extra {
		if err := v.Update(); err != nil {
			t.Fatal(err)
		}
	}
	if sim.Tick() != 0 || sc.stepped != 0 || sc.inputs != extra || len(v.actions) != extra {
		t.Fatalf("paused: tick %d, stepped %d, inputs %d, queued %d", sim.Tick(), sc.stepped, sc.inputs, len(v.actions))
	}
	v.Paused = false
	if err := v.Update(); err != nil {
		t.Fatal(err)
	}
	// The resume tick takes the oldest engine.MaxInputActions; the rest, plus this update's, wait in order.
	if sim.Tick() != 1 || sc.stepped != 1 || len(v.actions) != 3 || v.actions[0].Value != float32(engine.MaxInputActions+1) {
		t.Fatalf("resumed: tick %d, stepped %d, queued %v", sim.Tick(), sc.stepped, v.actions)
	}
	if err := v.Update(); err != nil {
		t.Fatal(err)
	}
	if sim.Tick() != 2 || len(v.actions) != 0 {
		t.Fatalf("second tick: tick %d, queued %d", sim.Tick(), len(v.actions))
	}
}

func TestPauseQueueCap(t *testing.T) {
	sim, err := engine.Load(&engine.Registry{}, fstest.MapFS{}, 1)
	if err != nil {
		t.Fatal(err)
	}
	sc := &countScene{}
	v := &Viewer{Sim: sim, Scene: sc, Options: DefaultOptions(), Paused: true}
	v.Options.Input.QueueCap = engine.MaxInputActions
	if err := v.Update(); err != nil {
		t.Fatal(err)
	}
	if n := testing.AllocsPerRun(engine.MaxInputActions-2, func() { _ = v.Update() }); n != 0 {
		t.Errorf("queuing below the cap allocates %v times an update", n)
	}
	for range 5 {
		if err := v.Update(); err != nil {
			t.Fatalf("a full queue stopped the viewer: %v", err)
		}
	}
	if len(v.actions) != engine.MaxInputActions || cap(v.queue) != engine.MaxInputActions || !strings.Contains(v.queueErr, "dropped 1 actions") {
		t.Fatalf("queued %d (cap %d), report %q", len(v.actions), cap(v.queue), v.queueErr)
	}
	if v.actions[engine.MaxInputActions-1].Value != engine.MaxInputActions {
		t.Errorf("the oldest actions should be kept, newest dropped: last kept %v", v.actions[engine.MaxInputActions-1].Value)
	}
}
