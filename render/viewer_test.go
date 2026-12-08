package render

import (
	"strings"
	"testing"
	"testing/fstest"

	engine "github.com/BemusedVermin/achlydesa-heron/engine"
	"github.com/BemusedVermin/achlydesa-heron/engine/core"
	"github.com/BemusedVermin/achlydesa-heron/render/options"
	"github.com/BemusedVermin/achlydesa-heron/render/scene"
	"github.com/hajimehoshi/ebiten/v2"
)

func TestPin(t *testing.T) {
	a, b := core.Entity{}, core.Entity{}
	if err := a.UnmarshalJSON([]byte(`[2,0]`)); err != nil {
		t.Fatal(err)
	}
	if err := b.UnmarshalJSON([]byte(`[3,0]`)); err != nil {
		t.Fatal(err)
	}
	var p pinState
	if got := p.target(a, false); got != a {
		t.Fatalf("hover without pin shows %v, want %v", got, a)
	}
	if got := p.target(a, true); got != a {
		t.Fatalf("click on a shows %v", got)
	}
	if got := p.target(b, false); got != a {
		t.Fatalf("pinned a, hovering b shows %v", got)
	}
	if got := p.target(core.Entity{}, true); !got.IsZero() || !p.pinned.IsZero() {
		t.Fatalf("click on empty space left pin %v", p.pinned)
	}
	if got := p.target(b, false); got != b {
		t.Fatalf("after unpin, hovering b shows %v", got)
	}
}

func TestUpdateChecksOptionsAndKeys(t *testing.T) {
	v := &Viewer{Sim: &engine.Engine{}, Scene: nilScene{}}
	if err := v.Update(); err == nil {
		t.Error("Update ran with zero Options")
	}
	v.Options = options.DefaultOptions()
	v.Painters = []scene.Painter{keyPainter{ebiten.KeyF5}, keyPainter{v.Options.Keys.Overlay}}
	if err := v.Update(); err == nil || !strings.Contains(err.Error(), "Painters[1]") {
		t.Errorf("painter key clashing with Keys.Overlay: Update = %v", err)
	}
	if err := v.checkKeys(); err == nil {
		t.Error("checkKeys passed a clash")
	}
	v.Painters = v.Painters[:1]
	if n := testing.AllocsPerRun(20, func() { _ = v.checkKeys() }); n != 0 {
		t.Errorf("checkKeys allocates %v times a tick", n)
	}
}

type keyPainter struct{ k ebiten.Key }

func (keyPainter) Update(*engine.Engine) error                       { return nil }
func (keyPainter) Paint(*engine.Engine, *ebiten.Image, scene.Camera) {}
func (keyPainter) Sprites(_ *engine.Engine, _ scene.Camera, b []scene.Sprite) []scene.Sprite {
	return b
}
func (p keyPainter) AppendKeys(b []ebiten.Key) []ebiten.Key { return append(b, p.k) }
func (keyPainter) AppendOverlay(b []byte) []byte            { return b }

type nilScene struct{}

func (nilScene) Input(_ *engine.Engine, _ scene.Camera, _, _ int, b []core.InputAction) []core.InputAction {
	return b
}
func (nilScene) Stepped(*engine.Engine)                                    {}
func (nilScene) Sprites(_ *engine.Engine, b []scene.Sprite) []scene.Sprite { return b }
func (nilScene) DrawUI(*engine.Engine, *ebiten.Image, scene.Camera)        {}

// countScene counts calls and returns one queued action per Input.
type countScene struct{ inputs, stepped int }

func (c *countScene) Input(_ *engine.Engine, _ scene.Camera, _, _ int, b []core.InputAction) []core.InputAction {
	c.inputs++
	return append(b, core.InputAction{Value: float32(c.inputs)})
}
func (c *countScene) Stepped(*engine.Engine)                                    { c.stepped++ }
func (c *countScene) Sprites(_ *engine.Engine, b []scene.Sprite) []scene.Sprite { return b }
func (c *countScene) DrawUI(*engine.Engine, *ebiten.Image, scene.Camera)        {}

func TestPauseQueuesInput(t *testing.T) {
	sim, err := engine.Load(&engine.Registry{}, fstest.MapFS{}, 1)
	if err != nil {
		t.Fatal(err)
	}
	sc := &countScene{}
	v := &Viewer{Sim: sim, Scene: sc, Options: options.DefaultOptions(), Paused: true}
	extra := core.MaxInputActions + 2
	for range extra {
		if err := v.Update(); err != nil {
			t.Fatal(err)
		}
	}
	if sim.Tick() != 0 || sc.stepped != 0 || sc.inputs != extra || len(v.actions) != extra {
		t.Fatalf("paused: tick %d, stepped %d, inputs %d, queued %d", sim.Tick(), sc.stepped, sc.inputs, len(v.actions))
	}
	v.Paused = false
	if err := v.Update(); err != nil {
		t.Fatal(err)
	}
	// The resume tick takes the oldest core.MaxInputActions; the rest, plus this update's, wait in order.
	if sim.Tick() != 1 || sc.stepped != 1 || len(v.actions) != 3 || v.actions[0].Value != float32(core.MaxInputActions+1) {
		t.Fatalf("resumed: tick %d, stepped %d, queued %v", sim.Tick(), sc.stepped, v.actions)
	}
	if err := v.Update(); err != nil {
		t.Fatal(err)
	}
	if sim.Tick() != 2 || len(v.actions) != 0 {
		t.Fatalf("second tick: tick %d, queued %d", sim.Tick(), len(v.actions))
	}
}

func TestPauseQueueCap(t *testing.T) {
	sim, err := engine.Load(&engine.Registry{}, fstest.MapFS{}, 1)
	if err != nil {
		t.Fatal(err)
	}
	sc := &countScene{}
	v := &Viewer{Sim: sim, Scene: sc, Options: options.DefaultOptions(), Paused: true}
	v.Options.Input.QueueCap = core.MaxInputActions
	if err := v.Update(); err != nil {
		t.Fatal(err)
	}
	if n := testing.AllocsPerRun(core.MaxInputActions-2, func() { _ = v.Update() }); n != 0 {
		t.Errorf("queuing below the cap allocates %v times an update", n)
	}
	for range 5 {
		if err := v.Update(); err != nil {
			t.Fatalf("a full queue stopped the viewer: %v", err)
		}
	}
	if len(v.actions) != core.MaxInputActions || cap(v.queue) != core.MaxInputActions || !strings.Contains(v.queueErr, "dropped 1 actions") {
		t.Fatalf("queued %d (cap %d), report %q", len(v.actions), cap(v.queue), v.queueErr)
	}
	if v.actions[core.MaxInputActions-1].Value != core.MaxInputActions {
		t.Errorf("the oldest actions should be kept, newest dropped: last kept %v", v.actions[core.MaxInputActions-1].Value)
	}
}
