// This file is the wander example's own hexspace painter: client code built on scene.Painter, not part of render.

package main

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"slices"
	"strconv"

	engine "github.com/BemusedVermin/achlydesa-heron/engine"
	"github.com/BemusedVermin/achlydesa-heron/engine/content"
	"github.com/BemusedVermin/achlydesa-heron/engine/core"
	"github.com/BemusedVermin/achlydesa-heron/engine/world"
	"github.com/BemusedVermin/achlydesa-heron/render/options"
	"github.com/BemusedVermin/achlydesa-heron/render/scene"
	"github.com/BemusedVermin/achlydesa-heron/std/hexspace"
	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/inpututil"
	"github.com/hajimehoshi/ebiten/v2/vector"
)

const (
	terrainOpen = iota
	terrainSolid
	terrainConnects
	terrainKinds
)

var errNoSim = errors.New("wander: no engine passed to the hexView")

// hexSpace is what a hexView needs of the engine's space instance, which it reads from Engine.Space on every call, so one hexView serves any engine whose space is a hexspace.
type hexSpace interface {
	Config() hexspace.Config
	LoadedChunks(buf []hexspace.ChunkCoordinate) []hexspace.ChunkCoordinate
	TerrainAt(q, r, layer int32) core.Reference[hexspace.Terrain]
	CellCenter(q, r int32) (x, y float32)
}

// hexBodies names the hexspace component tables (registry-wide, the same for every engine) whose entities a hexView draws as sprites.
type hexBodies struct {
	Position world.Table[hexspace.Position]
	Body     world.Table[hexspace.Body]
}

// hexView draws the engine's hexspace for a render.Viewer: add it to Viewer.Painters.
type hexView struct {
	// hexBodies, if set, are drawn as sprites on shown layers; nil draws none.
	Bodies *hexBodies
	// Layer is the layer shown (world Z); the layer keys in hexOptions move it.
	Layer int32
	// Options holds every tunable choice of the hexView: start from defaultHexOptions(); Update returns hexOptions.Validate's error, and nothing is drawn, while they are invalid.
	Options hexOptions
	// BodyImage, if set, gives the image and source rectangle drawn for body e, as Sprite.Image and Sprite.Src; a nil image keeps the plain circle.
	BodyImage func(e core.Entity) (*ebiten.Image, image.Rectangle)
	// TerrainTile, if set, gives the image and source rectangle drawn for cells of terrain t: the rectangle (empty means the whole image) is stretched over the cell's bounding box and clipped to the hexagon, so supply flat-top art for FlatTop spaces; a nil image keeps the flag-based fill, as do cells narrower than hexOptions.TileMinPixels.
	TerrainTile func(t core.Reference[hexspace.Terrain]) (*ebiten.Image, image.Rectangle)
	// Layers, if set, chooses which layers' terrain and bodies are drawn while hexView.Layer is shown, and the premultiplied tint each is multiplied by; drawn layers' terrain goes lowest first, under all sprites. Nil draws only the camera's layer, untinted.
	Layers func(shown, layer int32) (draw bool, tint color.RGBA)

	sp        hexSpace
	checked   hexOptions
	valid     bool
	optErr    error
	chunks    []hexspace.ChunkCoordinate
	layers    []int32
	path      vector.Path
	fill      [terrainKinds]vector.Path
	stroke    vector.StrokeOptions
	pathDraw  vector.DrawPathOptions
	fillDraw  [terrainKinds]vector.DrawPathOptions
	lastRef   core.Reference[hexspace.Terrain]
	lastKind  int
	tiles     tileState
	triDraw   ebiten.DrawTrianglesOptions
	noGrid    bool
	noTerrain bool
}

var _ scene.Painter = (*hexView)(nil)

// check fetches the engine's space into v.sp and validates hexOptions when they have changed since the last check, returning the standing error.
func (v *hexView) check(s *engine.Engine) error {
	if s == nil {
		return errNoSim
	}
	sp, ok := s.Space.Instance().(hexSpace)
	if !ok {
		return fmt.Errorf("wander: the engine's space %T lacks the hexSpace methods", s.Space.Instance())
	}
	v.sp = sp
	if v.valid && v.Options == v.checked {
		return nil
	}
	if v.optErr = v.Options.Validate(); v.optErr != nil {
		v.valid = false
		return v.optErr
	}
	v.checked, v.valid = v.Options, true
	return nil
}

func keyPressed(k ebiten.Key) bool {
	return k != options.KeyNone && inpututil.IsKeyJustPressed(k)
}

// Update toggles the grid and terrain and moves the layer on their keys.
func (v *hexView) Update(s *engine.Engine) error {
	if err := v.check(s); err != nil {
		return err
	}
	o := &v.Options
	if keyPressed(o.GridKey) {
		v.noGrid = !v.noGrid
	}
	if keyPressed(o.TerrainKey) {
		v.noTerrain = !v.noTerrain
	}
	if keyPressed(o.LayerUpKey) {
		v.Layer++
	}
	if keyPressed(o.LayerDownKey) {
		v.Layer--
	}
	return nil
}

// AppendKeys appends the hexView's bound keys.
func (v *hexView) AppendKeys(buf []ebiten.Key) []ebiten.Key {
	for _, k := range [...]ebiten.Key{v.Options.GridKey, v.Options.TerrainKey, v.Options.LayerUpKey, v.Options.LayerDownKey} {
		if k != options.KeyNone {
			buf = append(buf, k)
		}
	}
	return buf
}

// AppendOverlay appends the layer shown and the hexView's key reminder.
func (v *hexView) AppendOverlay(b []byte) []byte {
	b = append(b, "layer "...)
	b = strconv.AppendInt(b, int64(v.Layer), 10)
	b = append(b, "  "...)
	o := &v.Options
	for _, k := range [...]struct {
		k    ebiten.Key
		what string
	}{{o.GridKey, " grid  "}, {o.TerrainKey, " terrain  "}, {o.LayerUpKey, " layer up  "}, {o.LayerDownKey, " layer down  "}} {
		if k.k != options.KeyNone {
			b = append(b, k.k.String()...)
			b = append(b, k.what...)
		}
	}
	return b
}

// Paint draws the shown layers' terrain, then the grid.
func (v *hexView) Paint(s *engine.Engine, screen *ebiten.Image, cam scene.Camera) {
	if v.check(s) != nil {
		return
	}
	g := newHexGeom(v.sp.Config())
	w, h := screen.Bounds().Dx(), screen.Bounds().Dy()
	if !v.noTerrain {
		v.drawTerrain(s, screen, cam, g, w, h)
	}
	if !v.noGrid {
		v.drawGrid(screen, cam, g, w, h)
	}
}

// Sprites appends a sprite for each body on a shown layer.
func (v *hexView) Sprites(s *engine.Engine, _ scene.Camera, buf []scene.Sprite) []scene.Sprite {
	if v.check(s) != nil || v.Bodies == nil {
		return buf
	}
	for e, row := range world.Query2(s.World, v.Bodies.Position, v.Bodies.Body) {
		p := row.A.Point()
		draw, tint := v.layerShown(int32(math.Round(float64(p.Z))))
		if !draw {
			continue
		}
		sp := scene.Sprite{Entity: e, At: p, Radius: row.B.Radius(), Color: mulColor(v.Options.Body, tint), Tint: tint}
		if v.BodyImage != nil {
			sp.Image, sp.Src = v.BodyImage(e)
		}
		buf = append(buf, sp)
	}
	return buf
}

// layerShown says whether things on layer l are drawn this frame and with what tint, asking Layers if set.
func (v *hexView) layerShown(l int32) (bool, color.RGBA) {
	if v.Layers == nil {
		return l == v.Layer, white
	}
	return v.Layers(v.Layer, l)
}

func (v *hexView) terrainKind(s *engine.Engine, ref core.Reference[hexspace.Terrain]) int {
	if ref == v.lastRef {
		return v.lastKind
	}
	kind := terrainOpen
	if t := content.Get(s.Content, ref); t != nil {
		switch {
		case t.Solid:
			kind = terrainSolid
		case t.ConnectsLayers:
			kind = terrainConnects
		}
	}
	v.lastRef, v.lastKind = ref, kind
	return kind
}

// drawTerrain draws the terrain of each shown layer with a loaded chunk, lowest first, sharing hexOptions.TerrainMaxCells between them.
func (v *hexView) drawTerrain(s *engine.Engine, screen *ebiten.Image, cam scene.Camera, g hexGeom, w, h int) {
	v.layers = v.layers[:0]
	if v.Layers == nil {
		v.layers = append(v.layers, v.Layer)
	} else {
		v.chunks = v.sp.LoadedChunks(v.chunks[:0])
		for _, c := range v.chunks {
			v.layers = append(v.layers, c.Layer)
		}
		slices.Sort(v.layers)
		v.layers = slices.Compact(v.layers)
	}
	cells := 0
	for _, l := range v.layers {
		if draw, tint := v.layerShown(l); draw {
			v.drawLayer(s, screen, cam, g, w, h, l, tint, &cells)
		}
	}
}

func (v *hexView) drawLayer(s *engine.Engine, screen *ebiten.Image, cam scene.Camera, g hexGeom, w, h int, layer int32, tint color.RGBA, cells *int) {
	if !v.collectTerrain(s, cam, g, w, h, layer, tint, cells) {
		return
	}
	o := &v.Options
	colors := [terrainKinds]color.RGBA{terrainOpen: o.TerrainOpen, terrainSolid: o.TerrainSolid, terrainConnects: o.TerrainConnects}
	for i := range v.fill {
		v.fillDraw[i].ColorScale.Reset()
		v.fillDraw[i].ColorScale.ScaleWithColor(colors[i])
		v.fillDraw[i].ColorScale.ScaleWithColor(tint)
		vector.FillPath(screen, &v.fill[i], nil, &v.fillDraw[i])
	}
	v.triDraw.Filter = o.Filter
	v.triDraw.ColorScaleMode = ebiten.ColorScaleModePremultipliedAlpha
	for i := range v.tiles.batches {
		b := &v.tiles.batches[i]
		if len(b.is) > 0 {
			screen.DrawTriangles32(b.vs, b.is, b.img, &v.triDraw)
		}
	}
}

// collectTerrain fills the flag paths and tile batches (vertices coloured tint) for the visible loaded cells on layer, counting them in cells against hexOptions.TerrainMaxCells; false if cells are too small to draw.
func (v *hexView) collectTerrain(sim *engine.Engine, cam scene.Camera, g hexGeom, w, h int, layer int32, tint color.RGBA, cells *int) bool {
	s := cam.Scale
	o := &v.Options
	if g.across*float64(s) < o.TerrainMinPixels {
		return false
	}
	textured := g.across*float64(s) >= o.TileMinPixels
	var cx, cy [6]float32
	for i := range 6 {
		cx[i], cy[i] = g.corner(i)
		cx[i], cy[i] = cx[i]*s, cy[i]*s
	}
	x0, y0 := cam.ToWorld(0, 0, w, h)
	x1, y1 := cam.ToWorld(float32(w), float32(h), w, h)
	r0, r1 := g.rows(x0, y0, x1, y1)
	n := v.sp.Config().ChunkSize
	v.lastRef, v.lastKind = core.Reference[hexspace.Terrain]{}, terrainOpen
	for i := range v.fill {
		v.fill[i].Reset()
	}
	v.tiles.reset()
	v.chunks = v.sp.LoadedChunks(v.chunks[:0])
	for _, c := range v.chunks {
		if c.Layer != layer {
			continue
		}
		for r := max(r0, c.CR*n); r <= min(r1, c.CR*n+n-1) && *cells < o.TerrainMaxCells; r++ {
			q0, q1 := g.cols(r, x0, y0, x1, y1)
			for q := max(q0, c.CQ*n); q <= min(q1, c.CQ*n+n-1); q++ {
				*cells++
				ch := v.chooseTile(sim, v.sp.TerrainAt(q, r, c.Layer), g, textured)
				x, y := v.sp.CellCenter(q, r)
				sx, sy := cam.ToScreen(core.Point{X: x, Y: y}, w, h)
				if ch.batch >= 0 {
					b := &v.tiles.batches[ch.batch]
					b.vs, b.is = appendHex(b.vs, b.is, sx, sy, &cx, &cy, &ch.u, &ch.v, tint)
					continue
				}
				p := &v.fill[ch.kind]
				p.MoveTo(sx+cx[0], sy+cy[0])
				for i := 1; i < 6; i++ {
					p.LineTo(sx+cx[i], sy+cy[i])
				}
				p.Close()
			}
		}
	}
	return true
}

func (v *hexView) drawGrid(screen *ebiten.Image, cam scene.Camera, g hexGeom, w, h int) {
	s := cam.Scale
	if g.across*float64(s) < v.Options.GridMinPixels {
		return
	}
	x0, y0 := cam.ToWorld(0, 0, w, h)
	x1, y1 := cam.ToWorld(float32(w), float32(h), w, h)
	r0, r1 := g.rows(x0, y0, x1, y1)
	q0, q1 := g.cols(r0, x0, y0, x1, y1)
	if int64(r1-r0+1)*int64(q1-q0+3) > v.Options.GridMaxCells {
		return
	}
	var cx, cy [4]float32
	for i := range 4 {
		cx[i], cy[i] = g.corner(3 + i)
		cx[i], cy[i] = cx[i]*s, cy[i]*s
	}
	v.path.Reset()
	for r := r0; r <= r1; r++ {
		q0, q1 := g.cols(r, x0, y0, x1, y1)
		for q := q0; q <= q1; q++ {
			x, y := v.sp.CellCenter(q, r)
			sx, sy := cam.ToScreen(core.Point{X: x, Y: y}, w, h)
			v.path.MoveTo(sx+cx[0], sy+cy[0])
			for i := 1; i < 4; i++ {
				v.path.LineTo(sx+cx[i], sy+cy[i])
			}
		}
	}
	v.stroke.Width = v.Options.GridWidth
	v.pathDraw.ColorScale.Reset()
	v.pathDraw.ColorScale.ScaleWithColor(v.Options.Grid)
	vector.StrokePath(screen, &v.path, &v.stroke, &v.pathDraw)
}
