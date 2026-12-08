package options

import (
	"errors"
	"fmt"
	"image/color"
	"math"
	"strings"

	"github.com/BemusedVermin/achlydesa-heron/engine/core"
	"github.com/hajimehoshi/ebiten/v2"
)

// KeyNone, as a key binding, leaves that viewer command unbound.
const KeyNone ebiten.Key = -1

// MouseNone, as a mouse binding, leaves that viewer command unbound.
const MouseNone ebiten.MouseButton = -1

// Options is every tunable choice the Viewer makes; there are no other defaults. Start from DefaultOptions and change what the game needs: a zero Options is invalid and makes Update return an error.
type Options struct {
	Camera CameraOptions
	Draw   DrawOptions
	Keys   KeyOptions
	Mouse  MouseOptions
	Colors ColorOptions
	Layout LayoutOptions
	Stats  StatsOptions
	Input  InputOptions
}

// CameraOptions bounds and steps the camera.
type CameraOptions struct {
	// MinScale is the smallest zoom, in pixels per metre; must be > 0.
	MinScale float32
	// MaxScale is the largest zoom, in pixels per metre; must be >= MinScale.
	MaxScale float32
	// StartScale replaces Viewer.Camera.Scale when that is 0 or less at Update; must lie in [MinScale, MaxScale].
	StartScale float32
	// ZoomStep is the scale factor of one mouse-wheel notch; must be > 1.
	ZoomStep float64
	// PickPixels is the smallest on-screen radius, in pixels, a sprite is hovered, clicked and ringed at; must be >= 0.
	PickPixels float32
}

// DrawOptions sets how sprites and rings are drawn.
type DrawOptions struct {
	// RingWidth is the width in pixels of the hover and pin rings; must be > 0.
	RingWidth float32
	// AntiAlias smooths circles and rings.
	AntiAlias bool
	// Filter samples sprite images; one of ebiten.FilterNearest, FilterLinear, FilterPixelated.
	Filter ebiten.Filter
}

// KeyOptions binds the viewer's keys; KeyNone unbinds one. Bound keys must be distinct ebiten keys, and Update fails if a painter binds one of them too.
type KeyOptions struct {
	// Overlay toggles the timings overlay.
	Overlay ebiten.Key
	// Inspector toggles the entity inspector.
	Inspector ebiten.Key
	// Pause toggles Viewer.Paused.
	Pause ebiten.Key
}

// MouseOptions binds the viewer's mouse use; MouseNone unbinds a button. Bound buttons must be distinct.
type MouseOptions struct {
	// Pin pins the hovered entity in the inspector on press; pressing over empty space unpins.
	Pin ebiten.MouseButton
	// Pan pans the camera while held and dragged.
	Pan ebiten.MouseButton
	// WheelZoom zooms the camera about the cursor with the mouse wheel.
	WheelZoom bool
}

// ColorOptions colours what the viewer itself draws.
type ColorOptions struct {
	// Hover rings the sprite under the cursor.
	Hover color.RGBA
	// Pin rings the pinned entity's sprite.
	Pin color.RGBA
}

// LayoutOptions places the viewer's text, in screen pixels.
type LayoutOptions struct {
	// OverlayX and OverlayY are the timings overlay's top-left corner.
	OverlayX, OverlayY int
	// CursorDX and CursorDY offset the unpinned inspector from the cursor.
	CursorDX, CursorDY int
	// PinnedMarginX and PinnedMarginY keep the pinned inspector this far from the screen's right and top edges.
	PinnedMarginX, PinnedMarginY int
	// CharWidth is the debug font's glyph width, used to right-align the pinned inspector; must be > 0.
	CharWidth int
	// RefreshFrames is how many frames the overlay and inspector text is kept before being rebuilt; must be > 0.
	RefreshFrames int
}

// InputOptions bounds the queue of input actions waiting to be stepped.
type InputOptions struct {
	// QueueCap is the most input actions the viewer holds for later ticks (while paused, or beyond core.MaxInputActions a tick); actions past it are dropped and reported in the overlay. The queue is allocated once at this size; must be >= core.MaxInputActions.
	QueueCap int
}

// StatsOptions sizes the step timing statistics.
type StatsOptions struct {
	// Window is how many recent steps the overlay's percentiles and rate cover; must be > 0.
	Window int
}

// DefaultOptions returns the viewer's stock settings: every default the package has is here.
func DefaultOptions() Options {
	return Options{
		Camera: CameraOptions{MinScale: 0.5, MaxScale: 500, StartScale: 20, ZoomStep: 1.15, PickPixels: 4},
		Draw:   DrawOptions{RingWidth: 1, AntiAlias: true, Filter: ebiten.FilterLinear},
		Keys: KeyOptions{
			Overlay: ebiten.KeyF1, Inspector: ebiten.KeyF2, Pause: KeyNone,
		},
		Mouse: MouseOptions{Pin: ebiten.MouseButtonLeft, Pan: ebiten.MouseButtonRight, WheelZoom: true},
		Colors: ColorOptions{
			Hover: color.RGBA{R: 255, G: 255, B: 255, A: 255},
			Pin:   color.RGBA{R: 255, G: 210, B: 0, A: 255},
		},
		Layout: LayoutOptions{
			OverlayX: 4, OverlayY: 4, CursorDX: 16, CursorDY: 16,
			PinnedMarginX: 4, PinnedMarginY: 4, CharWidth: 6, RefreshFrames: 15,
		},
		Stats: StatsOptions{Window: 240},
		Input: InputOptions{QueueCap: 1024},
	}
}

// Validate reports every option that is out of range, joined; nil if o is usable.
func (o Options) Validate() error {
	var errs []error
	bad := func(field, rule string, v any) {
		errs = append(errs, fmt.Errorf("render: Options.%s = %v, must be %s", field, v, rule))
	}
	finite := func(f float64) bool { return !math.IsNaN(f) && !math.IsInf(f, 0) }
	c := o.Camera
	if !(c.MinScale > 0) || !finite(float64(c.MinScale)) {
		bad("Camera.MinScale", "> 0 and finite", c.MinScale)
	}
	if !(c.MaxScale >= c.MinScale) || !finite(float64(c.MaxScale)) {
		bad("Camera.MaxScale", ">= Camera.MinScale and finite", c.MaxScale)
	}
	if !(c.StartScale >= c.MinScale && c.StartScale <= c.MaxScale) {
		bad("Camera.StartScale", "within [Camera.MinScale, Camera.MaxScale]", c.StartScale)
	}
	if !(c.ZoomStep > 1) || !finite(c.ZoomStep) {
		bad("Camera.ZoomStep", "> 1 and finite", c.ZoomStep)
	}
	if !(c.PickPixels >= 0) || !finite(float64(c.PickPixels)) {
		bad("Camera.PickPixels", ">= 0 and finite", c.PickPixels)
	}
	d := o.Draw
	if !(d.RingWidth > 0) || !finite(float64(d.RingWidth)) {
		bad("Draw.RingWidth", "> 0 and finite", d.RingWidth)
	}
	switch d.Filter {
	case ebiten.FilterNearest, ebiten.FilterLinear, ebiten.FilterPixelated:
	default:
		bad("Draw.Filter", "ebiten.FilterNearest, FilterLinear or FilterPixelated", d.Filter)
	}
	keys := []struct {
		name string
		k    ebiten.Key
	}{
		{"Keys.Overlay", o.Keys.Overlay}, {"Keys.Inspector", o.Keys.Inspector}, {"Keys.Pause", o.Keys.Pause},
	}
	for i, k := range keys {
		if k.k == KeyNone {
			continue
		}
		if k.k < 0 || k.k > ebiten.KeyMax {
			bad(k.name, "an ebiten key or KeyNone", int(k.k))
			continue
		}
		for _, prev := range keys[:i] {
			if prev.k == k.k {
				bad(k.name, "distinct from "+prev.name, k.k)
			}
		}
	}
	for _, m := range []struct {
		name string
		b    ebiten.MouseButton
	}{{"Mouse.Pin", o.Mouse.Pin}, {"Mouse.Pan", o.Mouse.Pan}} {
		if m.b != MouseNone && (m.b < 0 || m.b > ebiten.MouseButtonMax) {
			bad(m.name, "an ebiten mouse button or MouseNone", int(m.b))
		}
	}
	if o.Mouse.Pin != MouseNone && o.Mouse.Pin == o.Mouse.Pan {
		bad("Mouse.Pan", "distinct from Mouse.Pin", int(o.Mouse.Pan))
	}
	if o.Layout.CharWidth <= 0 {
		bad("Layout.CharWidth", "> 0", o.Layout.CharWidth)
	}
	if o.Layout.RefreshFrames <= 0 {
		bad("Layout.RefreshFrames", "> 0", o.Layout.RefreshFrames)
	}
	if o.Input.QueueCap < core.MaxInputActions {
		bad("Input.QueueCap", fmt.Sprintf(">= core.MaxInputActions (%d)", core.MaxInputActions), o.Input.QueueCap)
	}
	if o.Stats.Window <= 0 {
		bad("Stats.Window", "> 0", o.Stats.Window)
	}
	return errors.Join(errs...)
}

// MouseName is the lower-case name of b used in help text and the inspector.
func MouseName(b ebiten.MouseButton) string {
	switch b {
	case ebiten.MouseButtonLeft:
		return "left"
	case ebiten.MouseButtonMiddle:
		return "middle"
	case ebiten.MouseButtonRight:
		return "right"
	}
	return fmt.Sprintf("mouse%d", int(b))
}

// HelpText is the overlay's one-line reminder of the bound keys and mouse use.
func (o Options) HelpText() string {
	var b strings.Builder
	for _, k := range []struct {
		k    ebiten.Key
		what string
	}{{o.Keys.Overlay, "overlay"}, {o.Keys.Inspector, "inspector"}, {o.Keys.Pause, "pause"}} {
		if k.k != KeyNone {
			b.WriteString(k.k.String())
			b.WriteString(" ")
			b.WriteString(k.what)
			b.WriteString("  ")
		}
	}
	if o.Mouse.Pan != MouseNone {
		b.WriteString(MouseName(o.Mouse.Pan))
		b.WriteString("-drag pan  ")
	}
	if o.Mouse.WheelZoom {
		b.WriteString("wheel zoom  ")
	}
	if o.Mouse.Pin != MouseNone {
		b.WriteString(MouseName(o.Mouse.Pin))
		b.WriteString("-click pin  ")
	}
	return b.String()
}
