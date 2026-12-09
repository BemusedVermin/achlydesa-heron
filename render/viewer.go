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
	"github.com/BemusedVermin/achlydesa-heron/engine/core"
	"github.com/BemusedVermin/achlydesa-heron/engine/events"
	"github.com/BemusedVermin/achlydesa-heron/render/internal/stats"
	"github.com/BemusedVermin/achlydesa-heron/render/internal/text"
	"github.com/BemusedVermin/achlydesa-heron/render/internal/texture"
	"github.com/BemusedVermin/achlydesa-heron/render/options"
	"github.com/BemusedVermin/achlydesa-heron/render/scene"
	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/ebitenutil"
	"github.com/hajimehoshi/ebiten/v2/inpututil"
	"github.com/hajimehoshi/ebiten/v2/vector"
)

var (
	errNoSim   = errors.New("render: Viewer.Sim is nil")
	errNoScene = errors.New("render: Viewer.Scene is nil")
)

// Viewer is an ebiten.Game that injects the Scene's input events of type I, runs one Step per Update and draws its Painters, the painters' and the Scene's sprites, the Scene's UI, a timings overlay and an entity inspector; its key and mouse use, set in Options, is also visible to Scene.Input.
type Viewer[I any] struct {
	Sim    *engine.Engine
	Scene  scene.Scene[I]
	Camera scene.Camera
	// Input is the input event the Scene's events are injected as, registered with events.RegisterInput; Source is the source they are injected from.
	Input  events.Event[I]
	Source engine.Source
	// Options holds every tunable choice of the viewer: start from DefaultOptions(); Update returns Options.Validate's error, and Draw draws nothing, while they are invalid. They may be changed between frames.
	Options options.Options
	// Paused stops the simulation: Update keeps handling the camera, inspector and painters and keeps calling Scene.Input, but does not inject, Step or call Stepped. The events Input returns while paused are queued, not dropped, and from the first update after resuming each tick takes the oldest queued events, as many as the engine's InputLimit, so orders a game issues while paused take effect, in order, from the first tick after it resumes. Options.Keys.Pause toggles it; the game may also set it (a Scene holding the *Viewer can read it, e.g. to issue orders only while paused). The queue only grows while paused, by what Input returns.
	Paused bool
	// Painters are the game's world drawing, run in order under the sprites; their sprites come before the Scene's.
	Painters []scene.Painter

	checked     options.Options
	optErr      error
	help        string
	keys        []ebiten.Key
	inputs      []I
	sprites     []scene.Sprite
	timings     []engine.Timing
	stats       stats.Steps
	scratch     text.Scratch
	pins        pinState
	triDraw     ebiten.DrawTrianglesOptions
	shape       vector.Path
	shapeDraw   vector.DrawPathOptions
	shapeStroke vector.StrokeOptions
	quadVs      []ebiten.Vertex
	quadIs      []uint32
	quadImg     *ebiten.Image
	buf         []byte
	overlay     string
	inspect     string
	inspectW    int
	stepErr     string
	queueErr    string
	queue       []I
	modules     []engine.ModuleCount
	injectErr   string
	shown       core.Entity
	frames      int
	w, h        int
	dragX       int
	dragY       int
	clicked     bool
	dirty       bool
	noOverlay   bool
	noInspect   bool
}

// pinState tracks the entity pinned in the inspector.
type pinState struct {
	pinned core.Entity
}

// target returns the entity the inspector shows: a click pins hovered (or unpins on empty space), and a pin wins over hovering.
func (p *pinState) target(hovered core.Entity, clicked bool) core.Entity {
	if clicked {
		p.pinned = hovered
	}
	if !p.pinned.IsZero() {
		return p.pinned
	}
	return hovered
}

// Update handles the viewer's keys and mouse, then runs one simulation tick; a Step error is shown in the overlay and the game keeps running, except an *engine.RuleError, which failed the engine and so is returned to end the game.
func (v *Viewer[I]) Update() error {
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
	v.inputs = v.Scene.Input(v.Sim, v.Camera, v.w, v.h, v.inputs)
	if c := v.Options.Input.QueueCap; len(v.inputs) > c {
		v.queueErr = "input queue full: dropped " + strconv.Itoa(len(v.inputs)-c) + " events past Options.Input.QueueCap " + strconv.Itoa(c) + " at tick " + strconv.FormatUint(v.Sim.Tick(), 10) + "\n"
		v.inputs = v.queue[:copy(v.queue[:c], v.inputs)]
		v.dirty = true
	}
	if v.Paused {
		return nil
	}
	n := 0
	for ; n < len(v.inputs); n++ {
		err := engine.Inject(v.Sim, v.Source, v.Input, v.inputs[n])
		if errors.Is(err, engine.ErrInputFull) {
			break
		}
		if err != nil {
			v.injectErr = "dropped an input event at tick " + strconv.FormatUint(v.Sim.Tick(), 10) + ": " + err.Error() + "\n"
			v.dirty = true
		}
	}
	v.inputs = v.inputs[:copy(v.inputs, v.inputs[n:])]
	start := time.Now()
	err := v.Sim.Step()
	v.stats.Add(start, time.Since(start))
	if _, failed := errors.AsType[*engine.RuleError](err); failed {
		return err
	}
	if err != nil {
		v.stepErr = "last step error, tick " + strconv.FormatUint(v.Sim.Tick(), 10) + ": " + err.Error()
		v.dirty = true
	}
	v.Scene.Stepped(v.Sim)
	return nil
}

// checkOptions validates Options when they have changed since the last check, rebuilding what depends on them; it returns the standing validation error.
func (v *Viewer[I]) checkOptions() error {
	if v.Options == v.checked && v.help != "" {
		return v.optErr
	}
	v.optErr = v.Options.Validate()
	if v.optErr != nil {
		v.help = ""
		return v.optErr
	}
	if c := v.Options.Input.QueueCap; c != cap(v.queue) {
		v.queue = make([]I, c)
		v.inputs = v.queue[:copy(v.queue, v.inputs)]
	}
	if v.Options.Stats.Window != v.checked.Stats.Window || v.stats.Size() == 0 {
		v.stats.Resize(v.Options.Stats.Window)
	}
	v.checked = v.Options
	v.help = v.Options.HelpText()
	v.dirty = true
	return nil
}

// checkKeys fails if a painter binds a key outside ebiten's range or one already bound by the Viewer or an earlier painter; it does not allocate unless it fails.
func (v *Viewer[I]) checkKeys() error {
	v.keys = v.keys[:0]
	for _, k := range [...]ebiten.Key{v.Options.Keys.Overlay, v.Options.Keys.Inspector, v.Options.Keys.Pause} {
		if k != options.KeyNone {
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
	return k != options.KeyNone && inpututil.IsKeyJustPressed(k)
}

func (v *Viewer[I]) handleInput() {
	o := &v.Options
	if v.Camera.Scale <= 0 {
		v.Camera.Scale = o.Camera.StartScale
	}
	switch {
	case keyPressed(o.Keys.Overlay):
		v.noOverlay = !v.noOverlay
	case keyPressed(o.Keys.Inspector):
		v.noInspect = !v.noInspect
	case keyPressed(o.Keys.Pause):
		v.Paused = !v.Paused
		v.dirty = true
	}
	cx, cy := ebiten.CursorPosition()
	if pan := o.Mouse.Pan; pan != options.MouseNone && ebiten.IsMouseButtonPressed(pan) {
		if !inpututil.IsMouseButtonJustPressed(pan) {
			v.Camera = v.Camera.Pan(float32(cx-v.dragX), float32(cy-v.dragY))
		}
		v.dragX, v.dragY = cx, cy
	}
	if _, wy := ebiten.Wheel(); wy != 0 && o.Mouse.WheelZoom {
		v.Camera = v.Camera.ZoomAt(float32(cx), float32(cy), v.w, v.h, float32(math.Pow(o.Camera.ZoomStep, wy)), o.Camera.MinScale, o.Camera.MaxScale)
	}
	if o.Mouse.Pin != options.MouseNone && inpututil.IsMouseButtonJustPressed(o.Mouse.Pin) {
		v.clicked = true
	}
}

// Draw runs the painters, draws their sprites and the scene's, the scene's UI, then the overlay and the inspector.
func (v *Viewer[I]) Draw(screen *ebiten.Image) {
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
	hovered := core.Entity{}
	if i := scene.Pick(v.sprites, v.Camera, float32(cx), float32(cy), w, h, o.Camera.PickPixels); i >= 0 {
		hovered = v.sprites[i].Entity
		v.ring(screen, i, w, h, o.Colors.Hover)
	}
	if !v.pins.pinned.IsZero() && !v.Sim.World.Alive(v.pins.pinned) {
		v.pins.pinned = core.Entity{}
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
func (v *Viewer[I]) drawSprites(screen *ebiten.Image, w, h int) {
	v.quadVs, v.quadIs, v.quadImg = v.quadVs[:0], v.quadIs[:0], nil
	for i := range v.sprites {
		sp := &v.sprites[i]
		x, y := v.Camera.ToScreen(sp.At, w, h)
		s := v.Camera.Scale
		src, ok := image.Rectangle{}, sp.Image != nil
		if ok {
			src, ok = texture.FitSrc(sp.Image.Bounds(), sp.Src)
		}
		if !ok {
			v.flushQuads(screen)
			switch {
			case sp.IsRect() && sp.Angle != 0:
				v.rectPath(x, y, sp.HalfW*s, sp.HalfH*s, sp)
				v.shapeDraw.AntiAlias = v.Options.Draw.AntiAlias
				v.shapeDraw.ColorScale.Reset()
				v.shapeDraw.ColorScale.ScaleWithColor(sp.Color)
				vector.FillPath(screen, &v.shape, nil, &v.shapeDraw)
			case sp.IsRect():
				vector.FillRect(screen, x-sp.HalfW*s, y-sp.HalfH*s, 2*sp.HalfW*s, 2*sp.HalfH*s, sp.Color, v.Options.Draw.AntiAlias)
			default:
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
			tint = texture.White
		}
		hw, hh := sp.Radius*s, float32(0)
		if sp.IsRect() {
			hw, hh = sp.HalfW*s, sp.HalfH*s
		}
		sin, cos := sp.SinCos()
		v.quadVs, v.quadIs = texture.AppendQuad(v.quadVs, v.quadIs, src, x, y, hw, hh, sin, cos, tint, sp.MirrorHorizontal, sp.MirrorVertical)
	}
	v.flushQuads(screen)
}

func (v *Viewer[I]) flushQuads(screen *ebiten.Image) {
	if len(v.quadIs) > 0 && v.quadImg != nil {
		v.triDraw.Filter = v.Options.Draw.Filter
		v.triDraw.ColorScaleMode = ebiten.ColorScaleModePremultipliedAlpha
		screen.DrawTriangles32(v.quadVs, v.quadIs, v.quadImg, &v.triDraw)
	}
	v.quadVs, v.quadIs = v.quadVs[:0], v.quadIs[:0]
}

func (v *Viewer[I]) ring(screen *ebiten.Image, i, w, h int, c color.RGBA) {
	sp := &v.sprites[i]
	x, y := v.Camera.ToScreen(sp.At, w, h)
	s, minPx, d := v.Camera.Scale, v.Options.Camera.PickPixels, &v.Options.Draw
	if sp.IsRect() {
		hw, hh := max(sp.HalfW*s, minPx), max(sp.HalfH*s, minPx)
		if sp.Angle == 0 {
			vector.StrokeRect(screen, x-hw, y-hh, 2*hw, 2*hh, d.RingWidth, c, d.AntiAlias)
			return
		}
		v.rectPath(x, y, hw, hh, sp)
		v.shapeStroke.Width = d.RingWidth
		v.shapeDraw.AntiAlias = d.AntiAlias
		v.shapeDraw.ColorScale.Reset()
		v.shapeDraw.ColorScale.ScaleWithColor(c)
		vector.StrokePath(screen, &v.shape, &v.shapeStroke, &v.shapeDraw)
		return
	}
	vector.StrokeCircle(screen, x, y, max(sp.Radius*s, minPx), d.RingWidth, c, d.AntiAlias)
}

// rectPath sets v.shape to the closed outline of a 2*hw by 2*hh pixel rectangle centred at screen (x, y), rotated by sp's Angle.
func (v *Viewer[I]) rectPath(x, y, hw, hh float32, sp *scene.Sprite) {
	sin, cos := sp.SinCos()
	v.shape.Reset()
	for i, c := range [4][2]float32{{-hw, -hh}, {hw, -hh}, {hw, hh}, {-hw, hh}} {
		dx, dy := scene.Rotate(c[0], c[1], sin, cos)
		if i == 0 {
			v.shape.MoveTo(x+dx, y+dy)
		} else {
			v.shape.LineTo(x+dx, y+dy)
		}
	}
	v.shape.Close()
}

func (v *Viewer[I]) refresh(target core.Entity) {
	v.dirty = false
	v.timings = v.Sim.Probe.Timings(v.timings[:0])
	v.buf = v.buf[:0]
	if v.Paused {
		v.buf = append(v.buf, "paused, "...)
		v.buf = strconv.AppendInt(v.buf, int64(len(v.inputs)), 10)
		v.buf = append(v.buf, " input events queued\n"...)
	}
	v.modules = v.Sim.Probe.ModuleCounters(v.modules[:0])
	v.buf = text.AppendOverlay(v.buf, v.Sim.Tick(), v.stats.Summary(), v.Sim.Probe.Counters(), v.modules, v.timings)
	v.buf = append(v.buf, v.help...)
	for _, p := range v.Painters {
		v.buf = p.AppendOverlay(v.buf)
	}
	for len(v.buf) > 0 && v.buf[len(v.buf)-1] == ' ' {
		v.buf = v.buf[:len(v.buf)-1]
	}
	v.buf = append(v.buf, '\n')
	v.buf = append(v.buf, v.queueErr...)
	v.buf = append(v.buf, v.injectErr...)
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
		v.buf = append(v.buf, options.MouseName(v.Options.Mouse.Pin)...)
		v.buf = append(v.buf, "-click empty space to unpin)\n"...)
	}
	v.buf = text.AppendInspect(v.buf, v.Sim, target, &v.scratch)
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
func (v *Viewer[I]) Layout(outsideWidth, outsideHeight int) (int, int) {
	v.w, v.h = outsideWidth, outsideHeight
	return outsideWidth, outsideHeight
}
