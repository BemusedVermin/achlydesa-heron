// Command combat runs two walkers striking each other, headless, until one falls.
package main

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"log"

	engine "github.com/BemusedVermin/achlydesa-heron/engine"
)

//go:embed data
var files embed.FS

func main() {
	var r engine.Registry
	if err := errors.Join(engine.UseSpace(&r, func() engine.Space { return &flatSpace{} }), register(&r)); err != nil {
		log.Fatal(err)
	}

	data, err := fs.Sub(files, "data")
	if err != nil {
		log.Fatal(err)
	}
	sim, err := engine.Load(&r, data, 1)
	if err != nil {
		log.Fatal(err)
	}

	walker, ok := engine.Lookup[engine.TemplateDef](sim, "walker")
	if !ok {
		log.Fatal("no walker template")
	}
	a, err := engine.Spawn(sim, walker, engine.Point{X: 0})
	if err != nil {
		log.Fatal(err)
	}
	b, err := engine.Spawn(sim, walker, engine.Point{X: 1})
	if err != nil {
		log.Fatal(err)
	}
	names := map[engine.Entity]string{a: "A", b: "B"}

	var hitBuf []Hit
	var fallBuf []Fell
	for sim.Tick() < 60*60 {
		if err := sim.Step(engine.Input{}); err != nil {
			log.Fatal(err)
		}

		hitBuf = hits.Drain(sim, hitBuf[:0])
		for _, h := range hitBuf {
			fmt.Printf("tick %4d  %s hits %s, %.0f left\n", sim.Tick(), names[h.Attacker], names[h.Victim], h.Left)
		}
		fallBuf = falls.Drain(sim, fallBuf[:0])
		for _, f := range fallBuf {
			fmt.Printf("tick %4d  %s falls\n", sim.Tick(), names[f.Who])
		}
		if len(fallBuf) > 0 {
			fmt.Printf("state hash %x\n", sim.Hash())
			return
		}
	}
	fmt.Println("nobody fell in a minute")
}
