package main

import (
	"image"
	"image/color"
	"math"

	engine "github.com/BemusedVermin/achlydesa-heron/engine"
	"github.com/BemusedVermin/achlydesa-heron/engine/core"
	"github.com/BemusedVermin/achlydesa-heron/std/hexspace"
	"github.com/hajimehoshi/ebiten/v2"
)

// fitSrc resolves a tile source rectangle against its image's bounds: empty means the whole image, and the result is clipped to the bounds; false if nothing is left.
func fitSrc(bounds, src image.Rectangle) (image.Rectangle, bool) {
	if src.Empty() {
		src = bounds
	}
	src = src.Intersect(bounds)
	return src, !src.Empty()
}

// white leaves vertex colours and tints unchanged.
var white = color.RGBA{R: 255, G: 255, B: 255, A: 255}

// vertexColor returns c's premultiplied components scaled to [0, 1], for vertices drawn with ebiten.ColorScaleModePremultipliedAlpha.
func vertexColor(c color.RGBA) (r, g, b, a float32) {
	return float32(c.R) / 255, float32(c.G) / 255, float32(c.B) / 255, float32(c.A) / 255
}

// mulColor multiplies two premultiplied colours component by component.
func mulColor(a, b color.RGBA) color.RGBA {
	m := func(x, y uint8) uint8 { return uint8((uint16(x)*uint16(y) + 127) / 255) }
	return color.RGBA{R: m(a.R, b.R), G: m(a.G, b.G), B: m(a.B, b.B), A: m(a.A, b.A)}
}

// hexUV returns the source point for a cell's centre (index 0) and its six corners: src is stretched over the hexagon's bounding box.
func hexUV(g hexGeom, src image.Rectangle) (u, v [7]float32) {
	var hw, hh float32
	var cx, cy [6]float32
	for i := range 6 {
		cx[i], cy[i] = g.corner(i)
		hw = max(hw, float32(math.Abs(float64(cx[i]))))
		hh = max(hh, float32(math.Abs(float64(cy[i]))))
	}
	mx, my := float32(src.Min.X+src.Max.X)/2, float32(src.Min.Y+src.Max.Y)/2
	sx, sy := float32(src.Dx())/2/hw, float32(src.Dy())/2/hh
	u[0], v[0] = mx, my
	for i := range 6 {
		u[i+1], v[i+1] = mx+cx[i]*sx, my+cy[i]*sy
	}
	return u, v
}

// appendHex appends a six-triangle fan for the cell centred at screen (x, y), with corner offsets cx, cy in pixels, source points u, v from hexUV and vertices coloured tint.
func appendHex(vs []ebiten.Vertex, is []uint32, x, y float32, cx, cy *[6]float32, u, v *[7]float32, tint color.RGBA) ([]ebiten.Vertex, []uint32) {
	cr, cg, cb, ca := vertexColor(tint)
	base := uint32(len(vs))
	vs = append(vs, ebiten.Vertex{DstX: x, DstY: y, SrcX: u[0], SrcY: v[0], ColorR: cr, ColorG: cg, ColorB: cb, ColorA: ca})
	for i := range 6 {
		vs = append(vs, ebiten.Vertex{DstX: x + cx[i], DstY: y + cy[i], SrcX: u[i+1], SrcY: v[i+1], ColorR: cr, ColorG: cg, ColorB: cb, ColorA: ca})
	}
	for i := range uint32(6) {
		is = append(is, base, base+1+i, base+1+(i+1)%6)
	}
	return vs, is
}

// tileBatch holds one frame's terrain triangles that sample the same image.
type tileBatch struct {
	img *ebiten.Image
	vs  []ebiten.Vertex
	is  []uint32
}

// tileChoice is how one terrain ref is drawn this frame: into tile batch batch with source points u, v, or, when batch is negative, as flag fill kind.
type tileChoice struct {
	ref   core.Reference[hexspace.Terrain]
	batch int
	kind  int
	u, v  [7]float32
}

// tileState groups terrain cells by image; it is reset each frame and keeps its buffers.
type tileState struct {
	choices []tileChoice
	batches []tileBatch
	last    int
}

func (ts *tileState) reset() {
	ts.choices = ts.choices[:0]
	for i := range ts.batches {
		ts.batches[i].img = nil
		ts.batches[i].vs = ts.batches[i].vs[:0]
		ts.batches[i].is = ts.batches[i].is[:0]
	}
	ts.batches = ts.batches[:0]
	ts.last = -1
}

// batchFor returns the index of the batch drawing img, opening one after the existing ones if none does.
func (ts *tileState) batchFor(img *ebiten.Image) int {
	for i := range ts.batches {
		if ts.batches[i].img == img {
			return i
		}
	}
	n := len(ts.batches)
	if n < cap(ts.batches) {
		ts.batches = ts.batches[:n+1]
	} else {
		ts.batches = append(ts.batches, tileBatch{})
	}
	ts.batches[n].img = img
	return n
}

// lookup returns the choice already made for ref this frame, if any.
func (ts *tileState) lookup(ref core.Reference[hexspace.Terrain]) *tileChoice {
	if ts.last >= 0 && ts.choices[ts.last].ref == ref {
		return &ts.choices[ts.last]
	}
	for i := range ts.choices {
		if ts.choices[i].ref == ref {
			ts.last = i
			return &ts.choices[i]
		}
	}
	return nil
}

// chooseTile returns how cells of ref are drawn this frame, asking TerrainTile (when textured) once per ref per frame.
func (v *hexView) chooseTile(s *engine.Engine, ref core.Reference[hexspace.Terrain], g hexGeom, textured bool) *tileChoice {
	ts := &v.tiles
	if c := ts.lookup(ref); c != nil {
		return c
	}
	c := tileChoice{ref: ref, batch: -1}
	if textured && v.TerrainTile != nil {
		if img, src := v.TerrainTile(ref); img != nil {
			if src, ok := fitSrc(img.Bounds(), src); ok {
				c.batch = ts.batchFor(img)
				c.u, c.v = hexUV(g, src)
			}
		}
	}
	if c.batch < 0 {
		c.kind = v.terrainKind(s, ref)
	}
	ts.choices = append(ts.choices, c)
	ts.last = len(ts.choices) - 1
	return &ts.choices[ts.last]
}
