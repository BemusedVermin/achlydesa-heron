package main

import (
	"math"

	"github.com/BemusedVermin/achlydesa-heron/std/hexspace"
)

type hexGeom struct {
	across, apothem, circum, rowStep float64
	flat                             bool
}

func newHexGeom(c hexspace.Config) hexGeom {
	a := float64(c.CellSize)
	circ := a / math.Sqrt(3)
	return hexGeom{across: a, apothem: a / 2, circum: circ, rowStep: 1.5 * circ, flat: c.Orientation == hexspace.FlatTop}
}

func (g hexGeom) swap(x, y float32) (float32, float32) {
	if g.flat {
		return y, x
	}
	return x, y
}

func (g hexGeom) corner(i int) (x, y float32) {
	a := math.Pi/6 + math.Pi/3*float64(i)
	return g.swap(float32(g.circum*math.Cos(a)), float32(g.circum*math.Sin(a)))
}

func (g hexGeom) rows(minX, minY, maxX, maxY float32) (r0, r1 int32) {
	_, minY = g.swap(minX, minY)
	_, maxY = g.swap(maxX, maxY)
	return int32(math.Floor((float64(minY) - g.circum) / g.rowStep)), int32(math.Ceil((float64(maxY) + g.circum) / g.rowStep))
}

func (g hexGeom) cols(r int32, minX, minY, maxX, maxY float32) (q0, q1 int32) {
	minX, _ = g.swap(minX, minY)
	maxX, _ = g.swap(maxX, maxY)
	off := g.apothem * float64(r)
	return int32(math.Floor((float64(minX) - g.apothem - off) / g.across)), int32(math.Ceil((float64(maxX) + g.apothem - off) / g.across))
}
