// Command wander shows bodies (500 by default) wandering a walled hexspace arena in the render viewer, mirroring std/hexspace's wander test; F5 or -plain toggles textures, and -help lists the other settings.
//
// It is a client of render, in its own module (examples/wander) so that render needs neither std nor any notion of space: render draws sprites through a Camera and hands the world to Painters, and this example supplies its own Painter for a hexspace in the hex*.go files (hex projection, grid, terrain fills and tiles, bodies, which layers show and the keys for all that, with every choice in hexOptions). A square-grid or continuous-space game writes its own Painter the same way. art.go loads the art with atlas.Atlas: two of Kenney's CC0 spritesheets embedded from assets (credited in assets/CREDITS.md).
package main

import (
	"embed"
	"errors"
	"flag"
	"fmt"
	"image"
	"io/fs"
	"log"
	"math"
	"math/rand/v2"

	engine "github.com/BemusedVermin/achlydesa-heron/engine"
	"github.com/BemusedVermin/achlydesa-heron/engine/actions"
	"github.com/BemusedVermin/achlydesa-heron/engine/content"
	"github.com/BemusedVermin/achlydesa-heron/engine/core"
	"github.com/BemusedVermin/achlydesa-heron/engine/rules"
	"github.com/BemusedVermin/achlydesa-heron/engine/templates"
	"github.com/BemusedVermin/achlydesa-heron/physics"
	"github.com/BemusedVermin/achlydesa-heron/physics/geometry"
	"github.com/BemusedVermin/achlydesa-heron/render"
	"github.com/BemusedVermin/achlydesa-heron/render/clock"
	"github.com/BemusedVermin/achlydesa-heron/render/options"
	"github.com/BemusedVermin/achlydesa-heron/render/scene"
	"github.com/BemusedVermin/achlydesa-heron/std/hexspace"
	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/ebitenutil"
	"github.com/hajimehoshi/ebiten/v2/inpututil"
)

//go:embed data
var files embed.FS

// The example's game choices: each is a flag, defaulting to the value here.
var (
	bodies       = flag.Int("bodies", 500, "number of wandering bodies")
	arena        = flag.Int("arena", 40, "arena radius in cells")
	seed         = flag.Uint64("seed", 1, "simulation and placement seed")
	cellSize     = flag.Float64("cell", 1.5, "hex cell size across flats, in world units")
	layerSpacing = flag.Float64("layer", 1.5, "vertical distance between hexspace layers, in world units")
	chunkSize    = flag.Int("chunk", 32, "hexspace chunk size, in cells per side")
	plain        = flag.Bool("plain", false, "start with plain fills instead of textures (F5 toggles)")
	scale        = flag.Float64("scale", 12, "starting zoom, in pixels per world unit")
	winW         = flag.Int("w", 1280, "window width in pixels")
	winH         = flag.Int("h", 800, "window height in pixels")
)

// Where the example's label sits, in pixels from the left and bottom edges.
const labelX, labelFromBottom = 4, 20

// texturesKey toggles the art against plain fills; it is the example's key, outside the viewer's bindings.
const texturesKey = ebiten.KeyF5

var (
	label               string
	handles             hexspace.Handles // registry-wide tables and layout; each engine has its own space instance
	floor, rock, stairs core.Reference[hexspace.Terrain]
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func hexDist(q, r int32) int32 {
	return (abs(q) + abs(r) + abs(q+r)) / 2
}

func abs(v int32) int32 {
	if v < 0 {
		return -v
	}
	return v
}

func open(q, r int32) bool {
	h := uint32(q)*0x9E3779B1 ^ uint32(r)*0x85EBCA77
	h ^= h >> 15
	return hexDist(q, r) <= int32(*arena) && h%11 != 0
}

// generate fills one chunk, looking the terrain up in the definitions it is given.
func generate(defs *content.Definitions, layer, cq, cr int32, cells []core.Reference[hexspace.Terrain]) {
	n := handles.Config().ChunkSize
	floor, _ := content.Lookup[hexspace.Terrain](defs, "floor")
	rock, _ := content.Lookup[hexspace.Terrain](defs, "rock")
	stairs, _ := content.Lookup[hexspace.Terrain](defs, "stairs")
	for i := range cells {
		q, r := cq*n+int32(i)%n, cr*n+int32(i)/n
		cells[i] = rock
		if layer == 0 && open(q, r) {
			cells[i] = floor
			if hexDist(q, r)%9 == 4 && (q-r)%5 == 0 {
				cells[i] = stairs
			}
		}
	}
}

func wander(c *rules.Context, buf []actions.Intent) ([]actions.Intent, error) {
	heading := handles.Heading.Get(c.World, c.Agent)
	if heading != nil && ((heading.X == 0 && heading.Y == 0) || c.Rand.IntN(120) == 0) {
		a := c.Rand.Float64() * 2 * math.Pi
		heading.X, heading.Y = float32(math.Cos(a)), float32(math.Sin(a))
	}
	return buf, nil
}

func run() error {
	flag.Parse()
	if *bodies < 0 || *arena < 0 || *chunkSize <= 0 || *chunkSize > math.MaxInt32 || *arena > math.MaxInt32/2 {
		return errors.New("wander: -bodies and -arena must be >= 0 and -chunk > 0, all within int32")
	}
	if *bodies > 0 && *arena == 0 {
		return errors.New("wander: -arena 0 has no open cells for -bodies")
	}
	label = fmt.Sprintf("wander: %d bodies on hexspace  %v textures (art: Kenney, CC0)", *bodies, texturesKey)
	config := hexspace.Config{
		CellSize: float32(*cellSize), LayerSpacing: float32(*layerSpacing), ChunkSize: int32(*chunkSize),
		Orientation: hexspace.PointyTop, TicksPerSecond: float32(ebiten.TPS()),
		Physics: physics.DefaultConfig(),
	}
	config.Physics.Capacity.Bodies = max(config.Physics.Capacity.Bodies, *bodies)
	var r engine.Registry
	var err error
	if handles, err = hexspace.Register(&r, config, generate); err != nil {
		return err
	}
	if err := rules.Policy(r.Rules(), "wander", wander); err != nil {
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
	sim, err := engine.Load(&r, data, *seed, engine.Clock(now))
	if err != nil {
		return err
	}
	var ok1, ok2, ok3 bool
	floor, ok1 = content.Lookup[hexspace.Terrain](sim.Content, "floor")
	rock, ok2 = content.Lookup[hexspace.Terrain](sim.Content, "rock")
	stairs, ok3 = content.Lookup[hexspace.Terrain](sim.Content, "stairs")
	tmpl, ok4 := content.Lookup[templates.TemplateDefinition](sim.Content, "wanderer")
	if !ok1 || !ok2 || !ok3 || !ok4 {
		return errors.New("wander: data is missing floor, rock, stairs or wanderer")
	}
	sp, ok := hexspace.From(sim.Modules)
	if !ok {
		return errors.New("wander: the engine's space is not a hexspace")
	}
	artwork, err := loadArt()
	if err != nil {
		return err
	}
	sc := &wanderScene{art: artwork, textured: !*plain, look: make(map[core.Entity]int, *bodies)}
	setup := rand.New(rand.NewPCG(*seed, 1))
	a := int32(*arena)
	for n := 0; n < *bodies; {
		q, r := setup.Int32N(2*a+1)-a, setup.Int32N(2*a+1)-a
		if !open(q, r) {
			continue
		}
		x, y := sp.CellCenter(q, r)
		e, err := sim.Templates.Spawn(tmpl)
		if err != nil {
			return err
		}
		sp.Place(e, geometry.Point{X: x, Y: y})
		sc.look[e] = n % len(bodySprites)
		n++
	}

	ebiten.SetWindowSize(*winW, *winH)
	ebiten.SetWindowTitle("wander")
	hex := &hexView{
		Bodies:      &hexBodies{Position: handles.Position, Body: handles.Body},
		Options:     defaultHexOptions(),
		BodyImage:   sc.bodyImage,
		TerrainTile: sc.terrainTile,
	}
	return ebiten.RunGame(&render.Viewer[struct{}]{
		Sim:      sim,
		Scene:    sc,
		Camera:   scene.Camera{Scale: float32(*scale)},
		Options:  options.DefaultOptions(),
		Painters: []scene.Painter{hex},
	})
}

type wanderScene struct {
	art      art
	textured bool
	look     map[core.Entity]int // index into bodySprites
}

// Input toggles the textures; wander injects no input events.
func (s *wanderScene) Input(_ *engine.Engine, _ scene.Camera, _, _ int, buf []struct{}) []struct{} {
	if inpututil.IsKeyJustPressed(texturesKey) {
		s.textured = !s.textured
	}
	return buf
}

func (s *wanderScene) Stepped(*engine.Engine)                                      {}
func (s *wanderScene) Sprites(_ *engine.Engine, buf []scene.Sprite) []scene.Sprite { return buf }
func (s *wanderScene) DrawUI(_ *engine.Engine, screen *ebiten.Image, _ scene.Camera) {
	ebitenutil.DebugPrintAt(screen, label, labelX, screen.Bounds().Dy()-labelFromBottom)
}

func (s *wanderScene) bodyImage(e core.Entity) (*ebiten.Image, image.Rectangle) {
	if !s.textured {
		return nil, image.Rectangle{}
	}
	return s.art.bodies, s.art.bodySrc[s.look[e]]
}

func (s *wanderScene) terrainTile(t core.Reference[hexspace.Terrain]) (*ebiten.Image, image.Rectangle) {
	if !s.textured {
		return nil, image.Rectangle{}
	}
	switch t {
	case floor:
		return s.art.terrain, s.art.floor
	case rock:
		return s.art.terrain, s.art.rock
	case stairs:
		return s.art.terrain, s.art.stairs
	}
	return nil, image.Rectangle{}
}
