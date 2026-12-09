package main

import (
	"image"
	"image/color"
	"math"
	"math/rand/v2"
	"strings"
	"testing"
	"testing/fstest"

	engine "github.com/BemusedVermin/achlydesa-heron/engine"
	"github.com/BemusedVermin/achlydesa-heron/engine/content"
	"github.com/BemusedVermin/achlydesa-heron/engine/core"
	"github.com/BemusedVermin/achlydesa-heron/physics"
	"github.com/BemusedVermin/achlydesa-heron/render/scene"
	"github.com/BemusedVermin/achlydesa-heron/std/hexspace"
	"github.com/hajimehoshi/ebiten/v2"
)

func near(a, b float32) bool { return math.Abs(float64(a-b)) < 1e-3 }

func TestHexRangeCoversView(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	for _, o := range []hexspace.Orientation{hexspace.PointyTop, hexspace.FlatTop} {
		cfg := hexspace.Config{CellSize: 2, LayerSpacing: 1.5, ChunkSize: 8, Orientation: o, TicksPerSecond: 60, Physics: physics.DefaultConfig()}
		_, sp, _, _ := testSpace(t, cfg)
		g := newHexGeom(cfg)
		for range 50 {
			x0, y0 := rng.Float32()*100-50, rng.Float32()*100-50
			x1, y1 := x0+rng.Float32()*20, y0+rng.Float32()*20
			r0, r1 := g.rows(x0, y0, x1, y1)
			for range 50 {
				px, py := x0+rng.Float32()*(x1-x0), y0+rng.Float32()*(y1-y0)
				bq, br, bd := int32(0), int32(0), math.Inf(1)
				for r := r0 - 5; r <= r1+5; r++ {
					q0, q1 := g.cols(r, x0, y0, x1, y1)
					for q := q0 - 5; q <= q1+5; q++ {
						cx, cy := sp.CellCenter(q, r)
						if d := math.Hypot(float64(px-cx), float64(py-cy)); d < bd {
							bq, br, bd = q, r, d
						}
					}
				}
				if bd > g.circum+1e-4 {
					t.Fatalf("orientation %v: nearest centre to (%v,%v) is %v away", o, px, py, bd)
				}
				q0, q1 := g.cols(br, x0, y0, x1, y1)
				if br < r0 || br > r1 || bq < q0 || bq > q1 {
					t.Fatalf("orientation %v: cell (%d,%d) holding (%v,%v) is outside rows %d..%d cols %d..%d", o, bq, br, px, py, r0, r1, q0, q1)
				}
			}
		}
	}
}

func TestHexUV(t *testing.T) {
	src := image.Rect(10, 20, 110, 135)
	for _, o := range []hexspace.Orientation{hexspace.PointyTop, hexspace.FlatTop} {
		g := newHexGeom(hexspace.Config{CellSize: 2, Orientation: o})
		u, v := hexUV(g, src)
		if !near(u[0], 60) || !near(v[0], 77.5) {
			t.Errorf("orientation %v: centre maps to (%v,%v), want (60,77.5)", o, u[0], v[0])
		}
		var minU, maxU, minV, maxV float32 = 1e9, -1e9, 1e9, -1e9
		for i := 1; i < 7; i++ {
			minU, maxU = min(minU, u[i]), max(maxU, u[i])
			minV, maxV = min(minV, v[i]), max(maxV, v[i])
			cx, cy := g.corner(i - 1)
			if (!near(cx, 0) && (cx > 0) != (u[i] > 60)) || (!near(cy, 0) && (cy > 0) != (v[i] > 77.5)) {
				t.Errorf("orientation %v: corner %d (%v,%v) maps to the wrong side (%v,%v)", o, i-1, cx, cy, u[i], v[i])
			}
		}
		if !near(minU, 10) || !near(maxU, 110) || !near(minV, 20) || !near(maxV, 135) {
			t.Errorf("orientation %v: corners span u %v..%v v %v..%v, want the source rectangle", o, minU, maxU, minV, maxV)
		}
	}
}

func TestAppendHexFan(t *testing.T) {
	var cx, cy [6]float32
	var u, v [7]float32
	vs, is := appendHex(make([]ebiten.Vertex, 7), nil, 5, 5, &cx, &cy, &u, &v, white)
	if len(vs) != 14 || len(is) != 18 {
		t.Fatalf("got %d vertices %d indices, want 14 and 18", len(vs), len(is))
	}
	for i := 0; i < 18; i += 3 {
		if is[i] != 7 || is[i+1] < 8 || is[i+1] > 13 || is[i+2] < 8 || is[i+2] > 13 {
			t.Fatalf("triangle %d is %v", i/3, is[i:i+3])
		}
	}
	if is[17] != 8 {
		t.Fatalf("fan does not close: last index %d", is[17])
	}
}

func testTerrain(t *testing.T) (*engine.Engine, hexSpace, [3]core.Reference[hexspace.Terrain]) {
	t.Helper()
	sim, sp, refs, _ := testSpace(t, hexspace.Config{CellSize: 1, LayerSpacing: 1, ChunkSize: 8, Orientation: hexspace.PointyTop, TicksPerSecond: 60, Physics: physics.DefaultConfig()})
	return sim, sp, refs
}

// testSpace loads an engine with a hexspace laid out by cfg, returning its space instance as the hexView sees it, the terrain refs and the body tables.
func testSpace(t *testing.T, cfg hexspace.Config) (*engine.Engine, hexSpace, [3]core.Reference[hexspace.Terrain], *hexBodies) {
	t.Helper()
	var refs [3]core.Reference[hexspace.Terrain]
	var r engine.Registry
	h, err := hexspace.Register(&r, cfg, func(_ *content.Definitions, layer, cq, cr int32, cells []core.Reference[hexspace.Terrain]) {
		if layer == 0 && cq == 0 && cr == 0 {
			copy(cells, refs[:])
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	data := fstest.MapFS{"t.toml": {Data: []byte("[terrain.floor]\n[terrain.rock]\nsolid = true\n[terrain.stairs]\nconnects_layers = true\n")}}
	sim, err := engine.Load(&r, data, 1)
	if err != nil {
		t.Fatal(err)
	}
	for i, n := range []string{"floor", "rock", "stairs"} {
		ref, ok := content.Lookup[hexspace.Terrain](sim.Content, n)
		if !ok {
			t.Fatalf("no terrain %s", n)
		}
		refs[i] = ref
	}
	hs, ok := hexspace.From(sim.Modules)
	if !ok {
		t.Fatal("the engine has no hexspace module")
	}
	hs.GenerateTerrainAt(0, 0, 0)
	return sim, hs, refs, &hexBodies{Position: h.Position, Body: h.Body}
}

func TestTerrainTilesGroupByImage(t *testing.T) {
	sim, sp, refs := testTerrain(t)
	a, b := ebiten.NewImage(4, 4), ebiten.NewImage(4, 4)
	calls := 0
	v := &hexView{Options: defaultHexOptions()}
	v.sp = sp
	cam := scene.Camera{X: 4, Y: 3, Scale: 20}
	v.TerrainTile = func(ref core.Reference[hexspace.Terrain]) (*ebiten.Image, image.Rectangle) {
		calls++
		switch ref {
		case refs[0], refs[2]:
			return a, image.Rectangle{}
		case refs[1]:
			return b, image.Rect(0, 0, 2, 2)
		}
		return nil, image.Rectangle{}
	}
	g := newHexGeom(sp.Config())
	if cells := 0; !v.collectTerrain(sim, cam, g, 400, 300, 0, white, &cells) {
		t.Fatal("terrain not drawn at 20 px per world unit")
	}
	if calls != 4 {
		t.Errorf("TerrainTile called %d times, want once per distinct ref (4)", calls)
	}
	bs := v.tiles.batches
	if len(bs) != 2 || bs[0].img != a || bs[1].img != b {
		t.Fatalf("got %d batches, want a then b", len(bs))
	}
	if len(bs[0].is) != 2*18 || len(bs[1].is) != 18 {
		t.Errorf("batch a has %d indices, b %d; want floor and stairs in a, rock in b", len(bs[0].is), len(bs[1].is))
	}
	if v.fill[terrainOpen].Bounds().Empty() || !v.fill[terrainSolid].Bounds().Empty() {
		t.Errorf("open ground should fall back to the flag fill and rock should not")
	}

	minTilePixels := v.Options.TileMinPixels
	cam.Scale = float32(minTilePixels) / 2
	cells := 0
	v.collectTerrain(sim, cam, g, 400, 300, 0, white, &cells)
	if len(v.tiles.batches) != 0 || v.fill[terrainSolid].Bounds().Empty() {
		t.Errorf("below %v px a cell, tiles should give way to flag fills", minTilePixels)
	}
}

func TestCollectTerrainDoesNotAllocate(t *testing.T) {
	sim, sp, refs, bodies := testSpace(t, hexspace.Config{CellSize: 1, LayerSpacing: 1, ChunkSize: 8, Orientation: hexspace.PointyTop, TicksPerSecond: 60, Physics: physics.DefaultConfig()})
	img := ebiten.NewImage(4, 4)
	v := &hexView{Options: defaultHexOptions()}
	v.sp = sp
	cam := scene.Camera{X: 4, Y: 3, Scale: 20}
	v.TerrainTile = func(ref core.Reference[hexspace.Terrain]) (*ebiten.Image, image.Rectangle) {
		if ref == refs[1] {
			return img, image.Rectangle{}
		}
		return nil, image.Rectangle{}
	}
	g := newHexGeom(sp.Config())
	cells := 0
	v.collectTerrain(sim, cam, g, 400, 300, 0, white, &cells)
	if n := testing.AllocsPerRun(20, func() { cells = 0; v.collectTerrain(sim, cam, g, 400, 300, 0, white, &cells) }); n != 0 {
		t.Errorf("collectTerrain allocates %v times a frame", n)
	}
	v.Bodies = bodies
	var sprites []scene.Sprite
	sprites = v.Sprites(sim, cam, sprites)
	if n := testing.AllocsPerRun(20, func() { sprites = v.Sprites(sim, cam, sprites[:0]) }); n != 0 {
		t.Errorf("Sprites allocates %v times a frame", n)
	}
}

func TestLayersHook(t *testing.T) {
	sim, sp, refs := testTerrain(t)
	img := ebiten.NewImage(4, 4)
	half := color.RGBA{R: 64, G: 64, B: 64, A: 128}
	v := &hexView{Layer: 1, Options: defaultHexOptions()}
	v.sp = sp
	cam := scene.Camera{X: 4, Y: 3, Scale: 20}
	v.TerrainTile = func(ref core.Reference[hexspace.Terrain]) (*ebiten.Image, image.Rectangle) {
		if ref == refs[1] {
			return img, image.Rectangle{}
		}
		return nil, image.Rectangle{}
	}
	if draw, tint := v.layerShown(1); !draw || tint != white {
		t.Errorf("nil Layers: camera layer shown %v tint %v, want true white", draw, tint)
	}
	if draw, _ := v.layerShown(0); draw {
		t.Error("nil Layers shows a layer other than the camera's")
	}
	v.Layers = func(camera, layer int32) (bool, color.RGBA) { return layer < camera, half }
	if draw, tint := v.layerShown(0); !draw || tint != half {
		t.Errorf("Layers below the camera: shown %v tint %v", draw, tint)
	}
	if draw, _ := v.layerShown(1); draw {
		t.Error("Layers hook overridden for the camera's own layer")
	}
	if got := string(v.AppendOverlay(nil)); !strings.HasPrefix(got, "layer 1  ") {
		t.Errorf("overlay %q does not report the shown layer", got)
	}
	cells := 0
	v.collectTerrain(sim, cam, newHexGeom(sp.Config()), 400, 300, 0, half, &cells)
	if len(v.tiles.batches) != 1 || !near(v.tiles.batches[0].vs[0].ColorA, 128.0/255) || !near(v.tiles.batches[0].vs[0].ColorR, 64.0/255) {
		t.Fatalf("tiles on a tinted layer are not coloured by the tint")
	}
	if got := mulColor(color.RGBA{R: 90, G: 160, B: 255, A: 255}, half); got != (color.RGBA{R: 23, G: 40, B: 64, A: 128}) {
		t.Errorf("mulColor = %v", got)
	}
}

func TestOptionsValidate(t *testing.T) {
	if err := defaultHexOptions().Validate(); err != nil {
		t.Fatalf("defaultHexOptions invalid: %v", err)
	}
	if (hexOptions{}).Validate() == nil {
		t.Fatal("zero hexOptions passed validation")
	}
	cases := []struct {
		name  string
		edit  func(*hexOptions)
		field string
	}{
		{"no grid cells", func(o *hexOptions) { o.GridMaxCells = 0 }, "GridMaxCells"},
		{"zero grid width", func(o *hexOptions) { o.GridWidth = 0 }, "GridWidth"},
		{"NaN terrain cutoff", func(o *hexOptions) { o.TerrainMinPixels = math.NaN() }, "TerrainMinPixels"},
		{"no terrain cells", func(o *hexOptions) { o.TerrainMaxCells = -1 }, "TerrainMaxCells"},
		{"tiles below terrain cutoff", func(o *hexOptions) { o.TileMinPixels = 1 }, "TileMinPixels"},
		{"unknown filter", func(o *hexOptions) { o.Filter = 99 }, "Filter"},
		{"out of range key", func(o *hexOptions) { o.GridKey = -7 }, "GridKey"},
		{"same key twice", func(o *hexOptions) { o.LayerDownKey = o.GridKey }, "LayerDownKey"},
	}
	for _, c := range cases {
		o := defaultHexOptions()
		c.edit(&o)
		if err := o.Validate(); err == nil || !strings.Contains(err.Error(), c.field) {
			t.Errorf("%s: Validate = %v, want an error naming %s", c.name, err, c.field)
		}
	}
	sim, _, _ := testTerrain(t)
	v := &hexView{}
	if v.Update(sim) == nil {
		t.Error("Update ran with zero hexOptions")
	}
}
