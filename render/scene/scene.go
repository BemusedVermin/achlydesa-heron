package scene

import (
	"image"
	"image/color"
	"math"

	engine "github.com/BemusedVermin/achlydesa-heron/engine"
	"github.com/BemusedVermin/achlydesa-heron/engine/core"
	"github.com/hajimehoshi/ebiten/v2"
)

// Vector is a point or offset in the world's plane, in world units, which the game chooses.
type Vector struct{ X, Y float32 }

// Sprite is one thing the viewer draws at a point in the world: a filled circle of Radius world units, a filled rectangle if HalfW and HalfH are set, or Image if set. Sprites with a zero Entity are drawn but never picked.
type Sprite struct {
	Entity core.Entity
	At     Vector
	Radius float32
	// HalfW and HalfH, if both > 0, make the sprite a rectangle 2*HalfW by 2*HalfH world units centred on At, for its fill, its Image and picking; otherwise it is a circle of Radius.
	HalfW, HalfH float32
	Color        color.RGBA
	// Image, if set, replaces the fill: its Src rectangle (empty means the whole image) is drawn centred on At, stretched over the rectangle if HalfW and HalfH are set, else scaled uniformly so its width spans 2*Radius world units.
	Image *ebiten.Image
	Src   image.Rectangle
	// MirrorHorizontal and MirrorVertical flip Image left-right and top-bottom about its own centre axes, before Angle rotates it; the quad, pick area and outline are unchanged. They have no visible effect on a plain circle or rectangle fill, which is symmetric, and on a circle sprite they flip only its Image.
	MirrorHorizontal, MirrorVertical bool
	// Angle rotates the rectangle's fill, pick area and outline, and the Image, about At by this many radians from +X towards +Y (clockwise on screen); zero is unrotated. A circle's fill and pick area are unaffected.
	Angle float32
	// Tint multiplies Image's colours, premultiplied; the zero value means no tint (a fully transparent sprite is better not yielded).
	Tint color.RGBA
}

// Scene is the game's side of the viewer: it maps device input to input events of type I, reads each tick's presentation feed and says what to draw.
type Scene[I any] interface {
	// Input appends the input events for the next ticks to buf and returns it, keeping what buf already holds (input queued while Viewer.Paused, or beyond what one tick takes); cam and the w by h screen size let it turn the cursor into a world point with cam.ToWorld. It is called every update, paused or not.
	Input(s *engine.Engine, cam Camera, w, h int, buf []I) []I
	// Stepped is called after every Step, failed or not, so the game can drain that tick's presentation feed.
	Stepped(s *engine.Engine)
	// Sprites appends what to draw this frame to buf and returns it.
	Sprites(s *engine.Engine, buf []Sprite) []Sprite
	// DrawUI draws the game's own UI over the world, under the viewer's overlay and inspector; cam places things at world positions.
	DrawUI(s *engine.Engine, screen *ebiten.Image, cam Camera)
}

// Painter is the game's code that draws the world under the sprites, such as its map or a backdrop, and may yield sprites; render knows nothing of how the world is laid out. Viewer.Painters run in order, all painting before any sprite is drawn.
type Painter interface {
	// Update runs once per tick, before Scene.Input, for the painter's own input; an error stops the game.
	Update(s *engine.Engine) error
	// Paint draws under every sprite; screen's bounds are the view and cam maps world to screen.
	Paint(s *engine.Engine, screen *ebiten.Image, cam Camera)
	// Sprites appends sprites the Viewer draws, picks and inspects like the Scene's, which come after.
	Sprites(s *engine.Engine, cam Camera, buf []Sprite) []Sprite
	// AppendKeys appends the keys the painter binds; the Viewer's Update fails if any clashes with its own or another painter's.
	AppendKeys(buf []ebiten.Key) []ebiten.Key
	// AppendOverlay appends the painter's status and key reminder to the overlay's help line, as "text  " items.
	AppendOverlay(b []byte) []byte
}

// Camera maps world X and Y to screen pixels: the world point at the centre of the screen and the scale in pixels per world unit.
type Camera struct {
	X, Y  float32
	Scale float32
}

// ToScreen returns the pixel on a w by h screen where world point p is drawn.
func (c Camera) ToScreen(p Vector, w, h int) (x, y float32) {
	return float32(w)/2 + (p.X-c.X)*c.Scale, float32(h)/2 + (p.Y-c.Y)*c.Scale
}

// ToWorld returns the world X and Y drawn at pixel (x, y) of a w by h screen.
func (c Camera) ToWorld(x, y float32, w, h int) (wx, wy float32) {
	return c.X + (x-float32(w)/2)/c.Scale, c.Y + (y-float32(h)/2)/c.Scale
}

// Pan returns the camera moved so the world follows a drag of (dx, dy) pixels.
func (c Camera) Pan(dx, dy float32) Camera {
	c.X -= dx / c.Scale
	c.Y -= dy / c.Scale
	return c
}

// ZoomAt scales the camera by factor, clamped to [lo, hi], keeping the world point under pixel (x, y) still.
func (c Camera) ZoomAt(x, y float32, w, h int, factor, lo, hi float32) Camera {
	wx, wy := c.ToWorld(x, y, w, h)
	c.Scale = min(max(c.Scale*factor, lo), hi)
	c.X = wx - (x-float32(w)/2)/c.Scale
	c.Y = wy - (y-float32(h)/2)/c.Scale
	return c
}

// IsRect reports whether sp is drawn and picked as a rectangle.
func (sp *Sprite) IsRect() bool { return sp.HalfW > 0 && sp.HalfH > 0 }

// SinCos returns the sine and cosine of sp's Angle, exactly 0 and 1 when it is unrotated.
func (sp *Sprite) SinCos() (sin, cos float32) {
	if sp.Angle == 0 {
		return 0, 1
	}
	s, c := math.Sincos(float64(sp.Angle))
	return float32(s), float32(c)
}

// Rotate turns offset (dx, dy) by the angle whose sine and cosine are sin and cos.
func Rotate(dx, dy, sin, cos float32) (float32, float32) {
	return dx*cos - dy*sin, dx*sin + dy*cos
}

// Pick returns the index of the sprite whose centre is nearest pixel (x, y) among those with an entity covering it, the topmost (last) on a tie, treating radii and half-extents under minPx pixels as minPx; -1 if none.
func Pick(sprites []Sprite, c Camera, x, y float32, w, h int, minPx float32) int {
	best, bestD := -1, float32(0)
	for i := range sprites {
		sp := &sprites[i]
		if sp.Entity.IsZero() {
			continue
		}
		sx, sy := c.ToScreen(sp.At, w, h)
		dx, dy := x-sx, y-sy
		d := dx*dx + dy*dy
		var in bool
		if sp.IsRect() {
			hw, hh := max(sp.HalfW*c.Scale, minPx), max(sp.HalfH*c.Scale, minPx)
			sin, cos := sp.SinCos()
			lx, ly := Rotate(dx, dy, -sin, cos)
			in = lx >= -hw && lx <= hw && ly >= -hh && ly <= hh
		} else {
			r := max(sp.Radius*c.Scale, minPx)
			in = d <= r*r
		}
		if in && (best < 0 || d <= bestD) {
			best, bestD = i, d
		}
	}
	return best
}
