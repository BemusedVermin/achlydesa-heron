package main

import (
	"image"
	"testing"
)

// opaqueBounds is the bounding box of img's pixels within r that are at least half opaque.
func opaqueBounds(img image.Image, r image.Rectangle) image.Rectangle {
	var o image.Rectangle
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			if _, _, _, a := img.At(x, y).RGBA(); a >= 0x8000 {
				o = o.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	return o
}

// TestArtMeasurements checks the measurements art.go relies on: each terrain sprite's opaque pixels are exactly its face (no raised side left over), and each body fills its square sprite, so its width is its diameter.
func TestArtMeasurements(t *testing.T) {
	at, img, err := loadAtlas(terrainSheet, terrainXML)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{floorSprite, rockSprite, stairsSprite} {
		face, err := tileFace(at, name)
		if err != nil {
			t.Fatal(err)
		}
		r, _ := at.Rect(name)
		if got := opaqueBounds(img, r); got != face {
			t.Errorf("%s: opaque %v, face %v", name, got, face)
		}
	}
	at, img, err = loadAtlas(bodySheet, bodyXML)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range bodySprites {
		r, err := sprite(at, bodyXML, name)
		if err != nil {
			t.Fatal(err)
		}
		if got := opaqueBounds(img, r); got != r || r.Dx() != r.Dy() {
			t.Errorf("%s: opaque %v in %v, want a circle filling a square", name, got, r)
		}
	}
	if _, err := loadArt(); err != nil {
		t.Fatal(err)
	}
}
