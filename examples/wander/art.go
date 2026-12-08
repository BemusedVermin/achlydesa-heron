package main

import (
	"image"
	"image/color"
	"math"

	"github.com/hajimehoshi/ebiten/v2"
)

// The art here is placeholder art generated in code at start-up, not downloaded assets: three pointy-top hex tiles and a strip of blob sprites.

const (
	tileW     = 64
	tileH     = 74
	blobSize  = 32
	blobKinds = 3
)

// The placeholder palette: tile base colours and speckle strengths in percent, blob body colours, and eye colours.
var (
	floorColor, rockColor, stairsColor       = color.RGBA{48, 78, 44, 255}, color.RGBA{110, 100, 90, 255}, color.RGBA{40, 110, 100, 255}
	floorSpeckle, rockSpeckle, stairsSpeckle = 18.0, 30.0, 14.0
	blobColors                               = [blobKinds]color.RGBA{{90, 160, 255, 255}, {250, 150, 70, 255}, {170, 230, 90, 255}}
	eyeWhite, eyePupil                       = color.RGBA{250, 250, 250, 255}, color.RGBA{20, 20, 30, 255}
)

type art struct {
	floor, rock, stairs *ebiten.Image
	blobs               *ebiten.Image
}

func newArt() art {
	return art{
		floor:  ebiten.NewImageFromImage(tile(floorColor, floorSpeckle, false)),
		rock:   ebiten.NewImageFromImage(tile(rockColor, rockSpeckle, false)),
		stairs: ebiten.NewImageFromImage(tile(stairsColor, stairsSpeckle, true)),
		blobs:  ebiten.NewImageFromImage(blobStrip()),
	}
}

// noise is a cheap deterministic hash of a pixel, in [0, 1).
func noise(x, y int) float64 {
	h := uint32(x)*0x9E3779B1 ^ uint32(y)*0x85EBCA77
	h ^= h >> 13
	h *= 0xC2B2AE35
	h ^= h >> 16
	return float64(h%1024) / 1024
}

func shade(c color.RGBA, f float64) color.RGBA {
	s := func(v uint8) uint8 { return uint8(min(max(float64(v)*f, 0), 255)) }
	return color.RGBA{s(c.R), s(c.G), s(c.B), c.A}
}

// tile fills a tileW by tileH image with speckled base colour, darkening towards the hexagon's edge; rings adds concentric bands for stairs.
func tile(base color.RGBA, speckle float64, rings bool) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, tileW, tileH))
	for y := range tileH {
		for x := range tileW {
			nx := math.Abs((float64(x)+0.5)/tileW*2 - 1)
			ny := math.Abs((float64(y)+0.5)/tileH*2 - 1)
			d := max(nx, nx/2+ny)
			f := 1 + (noise(x, y)-0.5)*speckle/100
			if d > 0.86 {
				f *= 0.7
			}
			if rings && int(d*8)%2 == 0 {
				f *= 1.3
			}
			img.SetRGBA(x, y, shade(base, f))
		}
	}
	return img
}

// blobStrip draws blobKinds round blobs with eyes side by side, blobSize pixels each.
func blobStrip() *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, blobSize*blobKinds, blobSize))
	r := float64(blobSize)/2 - 1
	for k, c := range blobColors {
		for y := range blobSize {
			for x := range blobSize {
				dx, dy := float64(x)+0.5-blobSize/2, float64(y)+0.5-blobSize/2
				d := math.Hypot(dx, dy)
				if d > r {
					continue
				}
				col := shade(c, 1.15-0.45*d/r-0.15*dy/r)
				if d > r-2 {
					col = shade(c, 0.45)
				}
				for _, ex := range []float64{-5, 5} {
					if e := math.Hypot(dx-ex, dy+3); e < 3.5 {
						col = eyeWhite
						if e < 1.8 {
							col = eyePupil
						}
					}
				}
				img.SetRGBA(k*blobSize+x, y, col)
			}
		}
	}
	return img
}
