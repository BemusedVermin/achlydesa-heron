package render

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"strconv"
	"time"

	engine "github.com/BemusedVermin/achlydesa-heron/engine"
	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/ebitenutil"
	"github.com/hajimehoshi/ebiten/v2/inpututil"
	"github.com/hajimehoshi/ebiten/v2/vector"
)

var (
	errNoSim   = errors.New("render: Viewer.Sim is nil")
	errNoScene = errors.New("render: Viewer.Scene is nil")
)

// Viewer is an ebiten.Game that runs one Step per Update and draws its Painters, the painters' and the Scene's sprites, the Scene's UI, a timings overlay and an entity inspector; its key and mouse use, set in Options, is also visible to Scene.Input.
type Viewer struct {
	Sim    *engine.Engine
	Scene  Scene
	Camera Camera
	// Options holds every tunable choice of the viewer: start from DefaultOptions(); Update returns Options.Validate's error, and Draw draws nothing, while they are invalid. They may be changed between frames.
	Options Options
	// Painters are the game's world drawing, run in order under the sprites; their sprites come before the Scene's.
	Painters []Painter

	checked   Options
	optErr    error
	help      string
	keys      []ebiten.Key
	actions   []engine.InputAction
	sprites   []Sprite
	timings   []engine.SystemTiming
	stats     stepStats
	scratch   inspectScratch
	pins      pinState
	triDraw   ebiten.DrawTrianglesOptions
	quadVs    []ebiten.Vertex
	quadIs    []uint32
	quadImg   *ebiten.Image
	buf       []byte
	overlay   string
	inspect   string
	inspectW  int
	stepErr   string
	shown     engine.Entity
	frames    int
	w, h      int
	dragX     int
	dragY     int
	clicked   bool
	dirty     bool
	noOverlay bool
	noInspect bool
}

// Update handles the viewer's keys and mouse, then runs one simulation tick; a Step error is shown in the overlay and the game keeps running.
func (v *Viewer) Update() error {
	if v.Sim == nil {
		return errNoSim
	}
	if v.Scene == nil {
		return errNoScene
	}
	if err := v.checkOptions(); err != nil {
		return err
	}
	if err := v.checkKeys(); err != nil {
		return err
	}
	v.handleInput()
	for _, p := range v.Painters {
		if err := p.Update(v.Sim); err != nil {
			return err
		}
	}
	v.actions = v.Scene.Input(v.Sim, v.Camera, v.w, v.h, v.actions[:0])
	start := time.Now()
	err := v.Sim.Step(engine.Input{Actions: v.actions})
	v.stats.add(start, time.Since(start))
	if err != nil {
		v.stepErr = "last step error, tick " + strconv.FormatUint(v.Sim.Tick(), 10) + ": " + err.Error()
		v.dirty = true
	}
	v.Scene.Stepped(v.Sim)
	return nil
}

// checkOptions validates Options when they have changed since the last check, rebuilding what depends on them; it returns the standing validation error.
func (v *Viewer) checkOptions() error {
	if v.Options == v.checked && v.help != "" {
		return v.optErr
	}
	v.optErr = v.Options.Validate()
	if v.optErr != nil {
		v.help = ""
		return v.optErr
	}
	if v.Options.Stats.Window != v.checked.Stats.Window || len(v.stats.took) == 0 {
		v.stats.resize(v.Options.Stats.Window)
	}
	v.checked = v.Options
	v.help = v.Options.helpText()
	v.dirty = true
	return nil
}

// checkKeys fails if a painter binds a key outside ebiten's range or one already bound by the Viewer or an earlier painter; it does not allocate unless it fails.
func (v *Viewer) checkKeys() error {
	v.keys = v.keys[:0]
	for _, k := range [...]ebiten.Key{v.Options.Keys.Overlay, v.Options.Keys.Inspector} {
		if k != KeyNone {
			v.keys = append(v.keys, k)
		}
	}
	for pi, p := range v.Painters {
		n := len(v.keys)
		v.keys = p.AppendKeys(v.keys)
		for i := n; i < len(v.keys); i++ {
			k := v.keys[i]
			if k < 0 || k > ebiten.KeyMax {
				return fmt.Errorf("render: Painters[%d] binds key %d, which is not an ebiten key", pi, int(k))
			}
			for j := range i {
				if v.keys[j] == k {
					return fmt.Errorf("render: Painters[%d] binds key %v, already bound by the Viewer or another painter", pi, k)
				}
			}
		}
	}
	return nil
}

func keyPressed(k ebiten.Key) bool {
	return k != KeyNone && inpututil.IsKeyJustPressed(k)
}

func (v *Viewer) handleInput() {
	o := &v.Options
	if v.Camera.Scale <= 0 {
		v.Camera.Scale = o.Camera.StartScale
	}
	switch {
	case keyPressed(o.Keys.Overlay):
		v.noOverlay = !v.noOverlay
	case keyPressed(o.Keys.Inspector):
		v.noInspect = !v.noInspect
	}
	cx, cy := ebiten.CursorPosition()
	if pan := o.Mouse.Pan; pan != MouseNone && ebiten.IsMouseButtonPressed(pan) {
		if !inpututil.IsMouseButtonJustPressed(pan) {
			v.Camera = v.Camera.pan(float32(cx-v.dragX), float32(cy-v.dragY))
		}
		v.dragX, v.dragY = cx, cy
	}
	if _, wy := ebiten.Wheel(); wy != 0 && o.Mouse.WheelZoom {
		v.Camera = v.Camera.zoomAt(float32(cx), float32(cy), v.w, v.h, float32(math.Pow(o.Camera.ZoomStep, wy)), o.Camera.MinScale, o.Camera.MaxScale)
	}
	if o.Mouse.Pin != MouseNone && inpututil.IsMouseButtonJustPressed(o.Mouse.Pin) {
		v.clicked = true
	}
}

// Draw runs the painters, draws their sprites and the scene's, the scene's UI, then the overlay and the inspector.
func (v *Viewer) Draw(screen *ebiten.Image) {
	if v.Sim == nil || v.Scene == nil || v.Camera.Scale <= 0 || v.checkOptions() != nil {
		return
	}
	o := &v.Options
	w, h := screen.Bounds().Dx(), screen.Bounds().Dy()
	v.sprites = v.sprites[:0]
	for _, p := range v.Painters {
		p.Paint(v.Sim, screen, v.Camera)
	}
	for _, p := range v.Painters {
		v.sprites = p.Sprites(v.Sim, v.Camera, v.sprites)
	}
	v.sprites = v.Scene.Sprites(v.Sim, v.sprites)
	v.drawSprites(screen, w, h)

	cx, cy := ebiten.CursorPosition()
	hovered := engine.Entity{}
	if i := pick(v.sprites, v.Camera, float32(cx), float32(cy), w, h, o.Camera.PickPixels); i >= 0 {
		hovered = v.sprites[i].Entity
		v.ring(screen, i, w, h, o.Colors.Hover)
	}
	if !v.pins.pinned.IsZero() && !engine.Alive(v.Sim, v.pins.pinned) {
		v.pins.pinned = engine.Entity{}
	}
	target := v.pins.target(hovered, v.clicked)
	v.clicked = false
	if !v.pins.pinned.IsZero() {
		for i := range v.sprites {
			if v.sprites[i].Entity == v.pins.pinned {
				v.ring(screen, i, w, h, o.Colors.Pin)
			}
		}
	}

	v.Scene.DrawUI(v.Sim, screen, v.Camera)

	if v.dirty || v.frames%o.Layout.RefreshFrames == 0 || target != v.shown {
		v.refresh(target)
	}
	v.frames++
	if !v.noOverlay {
		ebitenutil.DebugPrintAt(screen, v.overlay, o.Layout.OverlayX, o.Layout.OverlayY)
	}
	if v.inspect != "" && !v.noInspect {
		if v.pins.pinned.IsZero() {
			ebitenutil.DebugPrintAt(screen, v.inspect, cx+o.Layout.CursorDX, cy+o.Layout.CursorDY)
		} else {
			ebitenutil.DebugPrintAt(screen, v.inspect, w-v.inspectW-o.Layout.PinnedMarginX, o.Layout.PinnedMarginY)
		}
	}
}

// drawSprites draws each sprite in order, merging runs of sprites that share an image into one DrawTriangles32 call.
func (v *Viewer) drawSprites(screen *ebiten.Image, w, h int) {
	v.quadVs, v.quadIs, v.quadImg = v.quadVs[:0], v.quadIs[:0], nil
	for i := range v.sprites {
		sp := &v.sprites[i]
		x, y := v.Camera.ToScreen(sp.At, w, h)
		s := v.Camera.Scale
		src, ok := image.Rectangle{}, sp.Image != nil
		if ok {
			src, ok = fitSrc(sp.Image.Bounds(), sp.Src)
		}
		if !ok {
			v.flushQuads(screen)
			if sp.isRect() {
				vector.FillRect(screen, x-sp.HalfW*s, y-sp.HalfH*s, 2*sp.HalfW*s, 2*sp.HalfH*s, sp.Color, v.Options.Draw.AntiAlias)
			} else {
				vector.FillCircle(screen, x, y, sp.Radius*s, sp.Color, v.Options.Draw.AntiAlias)
			}
			continue
		}
		if sp.Image != v.quadImg {
			v.flushQuads(screen)
			v.quadImg = sp.Image
		}
		tint := sp.Tint
		if tint == (color.RGBA{}) {
			tint = white
		}
		hw, hh := sp.Radius*s, float32(0)
		if sp.isRect() {
			hw, hh = sp.HalfW*s, sp.HalfH*s
		}
		v.quadVs, v.quadIs = appendQuad(v.quadVs, v.quadIs, src, x, y, hw, hh, tint)
	}
	v.flushQuads(screen)
}

func (v *Viewer) flushQuads(screen *ebiten.Image) {
	if len(v.quadIs) > 0 && v.quadImg != nil {
		v.triDraw.Filter = v.Options.Draw.Filter
		v.triDraw.ColorScaleMode = ebiten.ColorScaleModePremultipliedAlpha
		screen.DrawTriangles32(v.quadVs, v.quadIs, v.quadImg, &v.triDraw)
	}
	v.quadVs, v.quadIs = v.quadVs[:0], v.quadIs[:0]
}

func (v *Viewer) ring(screen *ebiten.Image, i, w, h int, c color.RGBA) {
	sp := &v.sprites[i]
	x, y := v.Camera.ToScreen(sp.At, w, h)
	s, minPx, d := v.Camera.Scale, v.Options.Camera.PickPixels, &v.Options.Draw
	if sp.isRect() {
		hw, hh := max(sp.HalfW*s, minPx), max(sp.HalfH*s, minPx)
		vector.StrokeRect(screen, x-hw, y-hh, 2*hw, 2*hh, d.RingWidth, c, d.AntiAlias)
		return
	}
	vector.StrokeCircle(screen, x, y, max(sp.Radius*s, minPx), d.RingWidth, c, d.AntiAlias)
}

func (v *Viewer) refresh(target engine.Entity) {
	v.dirty = false
	v.timings = v.Sim.SystemTimings(v.timings[:0])
	v.buf = appendOverlay(v.buf[:0], v.Sim.Tick(), v.stats.summary(), v.Sim.Counters(), v.timings)
	v.buf = append(v.buf, v.help...)
	for _, p := range v.Painters {
		v.buf = p.AppendOverlay(v.buf)
	}
	for len(v.buf) > 0 && v.buf[len(v.buf)-1] == ' ' {
		v.buf = v.buf[:len(v.buf)-1]
	}
	v.buf = append(v.buf, '\n')
	v.buf = append(v.buf, v.stepErr...)
	v.overlay = string(v.buf)
	v.shown = target
	v.inspect = ""
	if target.IsZero() {
		return
	}
	v.buf = v.buf[:0]
	if !v.pins.pinned.IsZero() {
		v.buf = append(v.buf, "pinned ("...)
		v.buf = append(v.buf, mouseName(v.Options.Mouse.Pin)...)
		v.buf = append(v.buf, "-click empty space to unpin)\n"...)
	}
	v.buf = appendInspect(v.buf, v.Sim, target, &v.scratch)
	v.inspect = string(v.buf)
	v.inspectW = 0
	line := 0
	for _, c := range v.buf {
		if c == '\n' {
			line = 0
			continue
		}
		line++
		v.inspectW = max(v.inspectW, line*v.Options.Layout.CharWidth)
	}
}

// Layout uses the window's size as the screen's, one pixel per pixel.
func (v *Viewer) Layout(outsideWidth, outsideHeight int) (int, int) {
	v.w, v.h = outsideWidth, outsideHeight
	return outsideWidth, outsideHeight
}
