// Command combat runs two walkers striking each other, headless, until one falls.
package main

import (
	"embed"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"

	"github.com/BemusedVermin/achlydesa-heron/engine"
	"github.com/BemusedVermin/achlydesa-heron/engine/content"
	"github.com/BemusedVermin/achlydesa-heron/engine/core"
	"github.com/BemusedVermin/achlydesa-heron/engine/module"
	"github.com/BemusedVermin/achlydesa-heron/engine/templates"
)

//go:embed data
var files embed.FS

func main() {
	if err := run(os.Stdout); err != nil {
		log.Fatal(err)
	}
}

// setup loads the data and spawns the two walkers.
func setup() (sim *engine.Engine, a, b core.Entity, err error) {
	var r engine.Registry
	if err := errors.Join(module.Register(r.Modules(), "flat", func() *flatSpace { return &flatSpace{} }), register(&r)); err != nil {
		return nil, a, b, err
	}
	data, err := fs.Sub(files, "data")
	if err != nil {
		return nil, a, b, err
	}
	if sim, err = engine.Load(&r, data, 1); err != nil {
		return nil, a, b, err
	}
	walker, ok := content.Lookup[templates.TemplateDefinition](sim.Content, "walker")
	if !ok {
		return nil, a, b, errors.New("no walker template")
	}
	flat := flatOf(&sim.Environment)
	if a, err = sim.Templates.Spawn(walker); err != nil {
		return nil, a, b, err
	}
	flat.Place(a, point{X: 0})
	if b, err = sim.Templates.Spawn(walker); err != nil {
		return nil, a, b, err
	}
	flat.Place(b, point{X: 1})
	return sim, a, b, nil
}

func run(out io.Writer) error {
	sim, a, b, err := setup()
	if err != nil {
		return err
	}
	names := map[core.Entity]string{a: "A", b: "B"}

	var hitBuf []Hit
	var fallBuf []Fell
	for sim.Tick() < 60*60 {
		if err := sim.Step(); err != nil {
			return err
		}

		hitBuf = hits.Drain(sim.Events, hitBuf[:0])
		for _, h := range hitBuf {
			fmt.Fprintf(out, "tick %4d  %s hits %s, %.0f left\n", sim.Tick(), names[h.Attacker], names[h.Victim], h.Left)
		}
		fallBuf = falls.Drain(sim.Events, fallBuf[:0])
		for _, f := range fallBuf {
			fmt.Fprintf(out, "tick %4d  %s falls\n", sim.Tick(), names[f.Who])
		}
		if len(fallBuf) > 0 {
			fmt.Fprintf(out, "state hash %x\n", sim.Hash())
			return nil
		}
	}
	fmt.Fprintln(out, "nobody fell in a minute")
	return nil
}
