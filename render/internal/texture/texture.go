// Package texture holds the viewer's image-source and quad-building helpers.
package texture

import (
	"image"
	"image/color"

	"github.com/BemusedVermin/achlydesa-heron/render/scene"
	"github.com/hajimehoshi/ebiten/v2"
)

// FitSrc resolves a sprite's source rectangle against its image's bounds: empty means the whole image, and the result is clipped to the bounds; false if nothing is left.
func FitSrc(bounds, src image.Rectangle) (image.Rectangle, bool) {
	if src.Empty() {
		src = bounds
	}
	src = src.Intersect(bounds)
	return src, !src.Empty()
}

// White leaves vertex colours and tints unchanged.
var White = color.RGBA{R: 255, G: 255, B: 255, A: 255}

// vertexColor returns c's premultiplied components scaled to [0, 1], for vertices drawn with ebiten.ColorScaleModePremultipliedAlpha.
func vertexColor(c color.RGBA) (r, g, b, a float32) {
	return float32(c.R) / 255, float32(c.G) / 255, float32(c.B) / 255, float32(c.A) / 255
}

// AppendQuad appends a quad showing src centred at screen (x, y), 2*hw by 2*hh pixels (hh <= 0 means as tall as src's aspect ratio makes it), rotated about its centre by the angle whose sine and cosine are sin and cos, its vertices coloured tint; flipX and flipY mirror src about its own centre axes before the rotation by swapping the source coordinates.
func AppendQuad(vs []ebiten.Vertex, is []uint32, src image.Rectangle, x, y, hw, hh, sin, cos float32, tint color.RGBA, flipX, flipY bool) ([]ebiten.Vertex, []uint32) {
	cr, cg, cb, ca := vertexColor(tint)
	if hh <= 0 {
		hh = hw * float32(src.Dy()) / float32(src.Dx())
	}
	// The top edge's centre is (ax, ay) = rotate(0, -hh) and its right half is (bx, by) = rotate(hw, 0).
	ax, ay := scene.Rotate(0, -hh, sin, cos)
	bx, by := scene.Rotate(hw, 0, sin, cos)
	base := uint32(len(vs))
	x0, y0, x1, y1 := float32(src.Min.X), float32(src.Min.Y), float32(src.Max.X), float32(src.Max.Y)
	if flipX {
		x0, x1 = x1, x0
	}
	if flipY {
		y0, y1 = y1, y0
	}
	vs = append(vs,
		ebiten.Vertex{DstX: x + ax - bx, DstY: y + ay - by, SrcX: x0, SrcY: y0, ColorR: cr, ColorG: cg, ColorB: cb, ColorA: ca},
		ebiten.Vertex{DstX: x + ax + bx, DstY: y + ay + by, SrcX: x1, SrcY: y0, ColorR: cr, ColorG: cg, ColorB: cb, ColorA: ca},
		ebiten.Vertex{DstX: x - ax - bx, DstY: y - ay - by, SrcX: x0, SrcY: y1, ColorR: cr, ColorG: cg, ColorB: cb, ColorA: ca},
		ebiten.Vertex{DstX: x - ax + bx, DstY: y - ay + by, SrcX: x1, SrcY: y1, ColorR: cr, ColorG: cg, ColorB: cb, ColorA: ca},
	)
	is = append(is, base, base+1, base+2, base+1, base+3, base+2)
	return vs, is
}
