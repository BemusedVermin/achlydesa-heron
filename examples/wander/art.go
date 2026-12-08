package main

import (
	"embed"
	"fmt"
	"image"
	"image/png"

	"github.com/BemusedVermin/achlydesa-heron/render"
	"github.com/hajimehoshi/ebiten/v2"
)

// The art is two of Kenney's CC0 spritesheets, embedded from assets (see assets/CREDITS.md), decoded with image/png and cut up by name with render.Atlas. All terrain comes from one sheet image and all bodies from another, so each draws in one batch.
//
//go:embed assets/*.png assets/*.xml
var assets embed.FS

// The sheets: a PNG and its TextureAtlas XML each.
const (
	terrainSheet, terrainXML = "assets/hexagonTerrain_sheet.png", "assets/hexagonTerrain_sheet.xml"
	bodySheet, bodyXML       = "assets/spritesheet_default.png", "assets/spritesheet_default.xml"
)

// The terrain sprites, by name in the terrain sheet: pointy-top hexagons, as the example's hexspace.Config is.
const (
	floorSprite  = "dirt_06.png"  // bare dirt
	rockSprite   = "dirt_18.png"  // a rock outcrop
	stairsSprite = "stone_17.png" // a stone well: the way between layers
)

// tileRaisedSide is how many pixels at the bottom of a terrain sprite are the tile's raised side rather than its top face; the face, the rest of the sprite, is what the hexView stretches over a cell's bounding box (whose size comes from hexspace.Config). Measured from the sheet's alpha (TestArtMeasurements): within each 120 by 140 sprite the opaque pixels run from the top point at row 0 to the bottom point at row 139, full width at rows 35-104, a regular pointy-top hexagon with no side below it, so this pack's tiles are flat and the raised side is 0.
const tileRaisedSide = 0

// bodySprites names the wanderer looks in the body sheet; bodies cycle through them. Each is a circle filling its square sprite, so its width is the body's diameter, as render.Sprite scales it.
var bodySprites = [...]string{"blue_body_circle.png", "pink_body_circle.png", "yellow_body_circle.png"}

type art struct {
	terrain             *ebiten.Image
	floor, rock, stairs image.Rectangle // faces in terrain
	bodies              *ebiten.Image
	bodySrc             [len(bodySprites)]image.Rectangle
}

// decodeSheet decodes an embedded PNG sheet.
func decodeSheet(name string) (image.Image, error) {
	f, err := assets.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		return nil, fmt.Errorf("wander: decoding %s: %w", name, err)
	}
	return img, nil
}

// loadAtlas builds the render.Atlas for an embedded sheet and its XML, also returning the decoded image.
func loadAtlas(pngName, xmlName string) (*render.Atlas, image.Image, error) {
	img, err := decodeSheet(pngName)
	if err != nil {
		return nil, nil, err
	}
	x, err := assets.Open(xmlName)
	if err != nil {
		return nil, nil, err
	}
	defer x.Close()
	a, err := render.LoadTextureAtlasXML(ebiten.NewImageFromImage(img), x)
	if err != nil {
		return nil, nil, fmt.Errorf("wander: %s: %w", xmlName, err)
	}
	return a, img, nil
}

// sprite returns the named sprite's rectangle in a, or an error naming the sheet.
func sprite(a *render.Atlas, sheet, name string) (image.Rectangle, error) {
	r, ok := a.Rect(name)
	if !ok {
		return r, fmt.Errorf("wander: %s has no sprite %q", sheet, name)
	}
	return r, nil
}

// tileFace returns the named terrain sprite's top face: its rectangle less tileRaisedSide at the bottom.
func tileFace(a *render.Atlas, name string) (image.Rectangle, error) {
	r, err := sprite(a, terrainXML, name)
	if err != nil {
		return r, err
	}
	r.Max.Y -= tileRaisedSide
	if r.Empty() {
		return r, fmt.Errorf("wander: %s sprite %q has no face above its %d pixel side", terrainXML, name, tileRaisedSide)
	}
	return r, nil
}

func loadArt() (art, error) {
	var a art
	at, _, err := loadAtlas(terrainSheet, terrainXML)
	if err != nil {
		return a, err
	}
	for _, t := range [...]struct {
		dst  *image.Rectangle
		name string
	}{{&a.floor, floorSprite}, {&a.rock, rockSprite}, {&a.stairs, stairsSprite}} {
		if *t.dst, err = tileFace(at, t.name); err != nil {
			return a, err
		}
	}
	a.terrain = at.Image()
	if at, _, err = loadAtlas(bodySheet, bodyXML); err != nil {
		return a, err
	}
	for k, name := range bodySprites {
		if a.bodySrc[k], err = sprite(at, bodyXML, name); err != nil {
			return a, err
		}
	}
	a.bodies = at.Image()
	return a, nil
}
