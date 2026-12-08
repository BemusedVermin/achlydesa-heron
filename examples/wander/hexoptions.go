package main

import (
	"errors"
	"fmt"
	"image/color"
	"math"

	"github.com/BemusedVermin/achlydesa-heron/render/options"
	"github.com/hajimehoshi/ebiten/v2"
)

// hexOptions is every tunable choice the hexView makes; there are no other defaults. Start from defaultHexOptions: a zero hexOptions is invalid and makes Update return an error.
type hexOptions struct {
	// GridMinPixels is the cell width, in pixels, below which the hex grid is not drawn; must be >= 0.
	GridMinPixels float64
	// GridMaxCells is the most cells the grid is drawn for; a bigger view skips the grid; must be > 0.
	GridMaxCells int64
	// GridWidth is the grid line width in pixels; must be > 0.
	GridWidth float32
	// TerrainMinPixels is the cell width, in pixels, below which terrain is not drawn; must be >= 0.
	TerrainMinPixels float64
	// TerrainMaxCells is the most terrain cells drawn per frame over all shown layers, bounding work when zoomed far out; must be > 0.
	TerrainMaxCells int
	// TileMinPixels is the cell width, in pixels, below which TerrainTile art gives way to flag fills; must be >= TerrainMinPixels.
	TileMinPixels float64
	// Filter samples terrain tile images; one of ebiten.FilterNearest, FilterLinear, FilterPixelated.
	Filter ebiten.Filter
	// GridKey toggles the hex grid; options.KeyNone unbinds it.
	GridKey ebiten.Key
	// TerrainKey toggles terrain; options.KeyNone unbinds it.
	TerrainKey ebiten.Key
	// LayerUpKey raises hexView.Layer by one; options.KeyNone unbinds it.
	LayerUpKey ebiten.Key
	// LayerDownKey lowers hexView.Layer by one; options.KeyNone unbinds it. Bound keys must be distinct.
	LayerDownKey ebiten.Key
	// Body fills bodies drawn without a BodyImage.
	Body color.RGBA
	// Grid strokes the hex grid.
	Grid color.RGBA
	// TerrainOpen fills terrain that is neither solid nor connects layers.
	TerrainOpen color.RGBA
	// TerrainSolid fills solid terrain.
	TerrainSolid color.RGBA
	// TerrainConnects fills terrain that connects layers.
	TerrainConnects color.RGBA
}

// defaultHexOptions returns the hexView's stock settings: every default the package has is here.
func defaultHexOptions() hexOptions {
	return hexOptions{
		GridMinPixels: 12, GridMaxCells: 30000, GridWidth: 1,
		TerrainMinPixels: 1.5, TerrainMaxCells: 200000, TileMinPixels: 6,
		Filter:  ebiten.FilterLinear,
		GridKey: ebiten.KeyF3, TerrainKey: ebiten.KeyF4, LayerUpKey: ebiten.KeyPageUp, LayerDownKey: ebiten.KeyPageDown,
		Body:            color.RGBA{R: 90, G: 160, B: 255, A: 255},
		Grid:            color.RGBA{R: 70, G: 70, B: 70, A: 255},
		TerrainOpen:     color.RGBA{R: 28, G: 32, B: 28, A: 255},
		TerrainSolid:    color.RGBA{R: 105, G: 95, B: 85, A: 255},
		TerrainConnects: color.RGBA{R: 40, G: 90, B: 80, A: 255},
	}
}

// Validate reports every option that is out of range, joined; nil if o is usable.
func (o hexOptions) Validate() error {
	var errs []error
	bad := func(field, rule string, v any) {
		errs = append(errs, fmt.Errorf("wander: hexOptions.%s = %v, must be %s", field, v, rule))
	}
	finite := func(f float64) bool { return !math.IsNaN(f) && !math.IsInf(f, 0) }
	if !(o.GridMinPixels >= 0) || !finite(o.GridMinPixels) {
		bad("GridMinPixels", ">= 0 and finite", o.GridMinPixels)
	}
	if o.GridMaxCells <= 0 {
		bad("GridMaxCells", "> 0", o.GridMaxCells)
	}
	if !(o.GridWidth > 0) || !finite(float64(o.GridWidth)) {
		bad("GridWidth", "> 0 and finite", o.GridWidth)
	}
	if !(o.TerrainMinPixels >= 0) || !finite(o.TerrainMinPixels) {
		bad("TerrainMinPixels", ">= 0 and finite", o.TerrainMinPixels)
	}
	if o.TerrainMaxCells <= 0 {
		bad("TerrainMaxCells", "> 0", o.TerrainMaxCells)
	}
	if !(o.TileMinPixels >= o.TerrainMinPixels) || !finite(o.TileMinPixels) {
		bad("TileMinPixels", ">= TerrainMinPixels and finite", o.TileMinPixels)
	}
	switch o.Filter {
	case ebiten.FilterNearest, ebiten.FilterLinear, ebiten.FilterPixelated:
	default:
		bad("Filter", "ebiten.FilterNearest, FilterLinear or FilterPixelated", o.Filter)
	}
	keys := []struct {
		name string
		k    ebiten.Key
	}{{"GridKey", o.GridKey}, {"TerrainKey", o.TerrainKey}, {"LayerUpKey", o.LayerUpKey}, {"LayerDownKey", o.LayerDownKey}}
	for i, k := range keys {
		if k.k == options.KeyNone {
			continue
		}
		if k.k < 0 || k.k > ebiten.KeyMax {
			bad(k.name, "an ebiten key or options.KeyNone", int(k.k))
			continue
		}
		for _, prev := range keys[:i] {
			if prev.k == k.k {
				bad(k.name, "distinct from "+prev.name, k.k)
			}
		}
	}
	return errors.Join(errs...)
}
