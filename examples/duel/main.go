// Command duel shows pairs of toy walkers striking each other in the render viewer.
package main

import (
	"embed"
	"errors"
	"io/fs"
	"log"

	engine "github.com/BemusedVermin/achlydesa-heron/engine"
	"github.com/BemusedVermin/achlydesa-heron/engine/content"
	"github.com/BemusedVermin/achlydesa-heron/engine/core"
	"github.com/BemusedVermin/achlydesa-heron/engine/templates"
	"github.com/BemusedVermin/achlydesa-heron/render"
	"github.com/BemusedVermin/achlydesa-heron/render/clock"
	"github.com/BemusedVermin/achlydesa-heron/render/options"
	"github.com/BemusedVermin/achlydesa-heron/render/scene"
	"github.com/hajimehoshi/ebiten/v2"
)

//go:embed data
var files embed.FS

// The example's game choices.
const (
	pairs       = 4   // duelling pairs, one row each
	rowSpacing  = 1.5 // world units between pairs' rows
	pairGap     = 1   // world units between the two walkers of a pair
	seed        = 1   // simulation seed
	cameraScale = 80  // starting zoom, pixels per world unit
	windowW     = 960 // window width, pixels
	windowH     = 600 // window height, pixels
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	var r engine.Registry
	if err := register(&r); err != nil {
		return err
	}
	data, err := fs.Sub(files, "data")
	if err != nil {
		return err
	}
	now, err := clock.Clock()
	if err != nil {
		return err
	}
	sim, err := engine.Load(&r, data, seed, engine.Clock(now))
	if err != nil {
		return err
	}
	walker, ok := content.Lookup[templates.TemplateDefinition](sim.Content, "walker")
	if !ok {
		return errors.New("duel: no walker template")
	}
	flat := flatOf(sim.Modules)
	for i := range pairs {
		y := float32(i) * rowSpacing
		for _, x := range [2]float32{0, pairGap} {
			e, err := sim.Templates.Spawn(walker)
			if err != nil {
				return err
			}
			flat.Place(e, point{X: x, Y: y})
		}
	}

	ebiten.SetWindowSize(windowW, windowH)
	ebiten.SetWindowTitle("duel")
	return ebiten.RunGame(&render.Viewer[struct{}]{
		Sim:     sim,
		Scene:   &duelScene{struck: map[core.Entity]uint64{}},
		Camera:  scene.Camera{X: pairGap / 2, Y: float32(pairs-1) * rowSpacing / 2, Scale: cameraScale},
		Options: options.DefaultOptions(),
	})
}
