package render

import (
	"strings"
	"testing"
	"testing/fstest"

	engine "github.com/BemusedVermin/achlydesa-heron/engine"
	"github.com/BemusedVermin/achlydesa-heron/engine/core"
	"github.com/BemusedVermin/achlydesa-heron/engine/events"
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
	v := &Viewer[testInput]{Sim: &engine.Engine{}, Scene: nilScene{}}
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

// testInput is the viewer tests' input event.
type testInput struct{ Value float32 }

type nilScene struct{}

func (nilScene) Input(_ *engine.Engine, _ scene.Camera, _, _ int, b []testInput) []testInput {
	return b
}
func (nilScene) Stepped(*engine.Engine)                                    {}
func (nilScene) Sprites(_ *engine.Engine, b []scene.Sprite) []scene.Sprite { return b }
func (nilScene) DrawUI(*engine.Engine, *ebiten.Image, scene.Camera)        {}

// countScene counts calls and returns one queued event per Input.
type countScene struct{ inputs, stepped int }

func (c *countScene) Input(_ *engine.Engine, _ scene.Camera, _, _ int, b []testInput) []testInput {
	c.inputs++
	return append(b, testInput{Value: float32(c.inputs)})
}
func (c *countScene) Stepped(*engine.Engine)                                    { c.stepped++ }
func (c *countScene) Sprites(_ *engine.Engine, b []scene.Sprite) []scene.Sprite { return b }
func (c *countScene) DrawUI(*engine.Engine, *ebiten.Image, scene.Camera)        {}

// inputViewer returns a paused viewer of a countScene over an engine that takes testInput events.
func inputViewer(t *testing.T) (*Viewer[testInput], *countScene, *engine.Engine) {
	t.Helper()
	var r engine.Registry
	input, err := events.RegisterInput(r.Events(), "test_input", func(testInput) core.Entity { return core.Entity{} })
	if err != nil {
		t.Fatal(err)
	}
	sim, err := engine.Load(&r, fstest.MapFS{}, 1)
	if err != nil {
		t.Fatal(err)
	}
	sc := &countScene{}
	return &Viewer[testInput]{Sim: sim, Scene: sc, Input: input, Options: options.DefaultOptions(), Paused: true}, sc, sim
}

func TestPauseQueuesInput(t *testing.T) {
	v, sc, sim := inputViewer(t)
	limit := sim.InputLimit()
	extra := limit + 2
	for range extra {
		if err := v.Update(); err != nil {
			t.Fatal(err)
		}
	}
	if sim.Tick() != 0 || sc.stepped != 0 || sc.inputs != extra || len(v.inputs) != extra {
		t.Fatalf("paused: tick %d, stepped %d, inputs %d, queued %d", sim.Tick(), sc.stepped, sc.inputs, len(v.inputs))
	}
	v.Paused = false
	if err := v.Update(); err != nil {
		t.Fatal(err)
	}
	// The resume tick takes the oldest InputLimit events; the rest, plus this update's, wait in order.
	if sim.Tick() != 1 || sc.stepped != 1 || len(v.inputs) != 3 || v.inputs[0].Value != float32(limit+1) || v.injectErr != "" {
		t.Fatalf("resumed: tick %d, stepped %d, queued %v, %q", sim.Tick(), sc.stepped, v.inputs, v.injectErr)
	}
	if err := v.Update(); err != nil {
		t.Fatal(err)
	}
	if sim.Tick() != 2 || len(v.inputs) != 0 {
		t.Fatalf("second tick: tick %d, queued %d", sim.Tick(), len(v.inputs))
	}
}

func TestPauseQueueCap(t *testing.T) {
	v, _, _ := inputViewer(t)
	const queue = 16
	v.Options.Input.QueueCap = queue
	if err := v.Update(); err != nil {
		t.Fatal(err)
	}
	if n := testing.AllocsPerRun(queue-2, func() { _ = v.Update() }); n != 0 {
		t.Errorf("queuing below the cap allocates %v times an update", n)
	}
	for range 5 {
		if err := v.Update(); err != nil {
			t.Fatalf("a full queue stopped the viewer: %v", err)
		}
	}
	if len(v.inputs) != queue || cap(v.queue) != queue || !strings.Contains(v.queueErr, "dropped 1 events") {
		t.Fatalf("queued %d (cap %d), report %q", len(v.inputs), cap(v.queue), v.queueErr)
	}
	if v.inputs[queue-1].Value != queue {
		t.Errorf("the oldest events should be kept, newest dropped: last kept %v", v.inputs[queue-1].Value)
	}
}
