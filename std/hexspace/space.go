// Package hexspace is a hex-and-depth space: axial hex cells on stacked depth layers, laid out by a game's Config, with motion, terrain collision and parts that follow their owners.
package hexspace

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"

	"github.com/BemusedVermin/achlydesa-heron/engine"
	"github.com/BemusedVermin/achlydesa-heron/engine/actions"
	"github.com/BemusedVermin/achlydesa-heron/engine/content"
	"github.com/BemusedVermin/achlydesa-heron/engine/core"
	"github.com/BemusedVermin/achlydesa-heron/engine/rules"
	"github.com/BemusedVermin/achlydesa-heron/engine/space"
	"github.com/BemusedVermin/achlydesa-heron/engine/world"
	"github.com/BemusedVermin/achlydesa-heron/std/shapes"
)

// Position is where an entity is; Z is its layer.
type Position struct{ p core.Point }

// Point returns the position.
func (p *Position) Point() core.Point { return p.p }

// Body is the circle an entity occupies for terrain collision and, if solid, for blocking other solid bodies.
type Body struct {
	radius float32
	solid  bool
}

// Radius returns the body's radius in metres.
func (b *Body) Radius() float32 { return b.radius }

// Solid reports whether the body blocks, and is blocked by, other solid bodies.
func (b *Body) Solid() bool { return b.solid }

// UnmarshalTOML decodes { radius = metres, solid = bool } from a template; solid is optional and false when absent.
func (b *Body) UnmarshalTOML(v any) error {
	m, ok := v.(map[string]any)
	if !ok {
		return fmt.Errorf("hexspace: body must be a table, got %T", v)
	}
	for k, x := range m {
		switch k {
		case "radius":
			f, ok := number(x)
			if !ok || f < 0 {
				return fmt.Errorf("hexspace: body radius must be a non-negative number, got %v", x)
			}
			b.radius = float32(f)
		case "solid":
			t, ok := x.(bool)
			if !ok {
				return fmt.Errorf("hexspace: body solid must be a boolean, got %v", x)
			}
			b.solid = t
		default:
			return fmt.Errorf("hexspace: body has unknown field %q", k)
		}
	}
	return nil
}

func number(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case int64:
		return float64(x), true
	}
	return 0, false
}

// Hitbox is a part's shape relative to its owner: its centre's offset from the owner's centre in the owner's frame (+X along the owner's Facing) and its size, a circle of Radius or, when HalfX or HalfY is above zero, a rectangle of those half extents turned with the owner. Template `hitbox = { x = 0.2, y = 0.25, radius = 0.12 }` or `{ half_x = 0.3, half_y = 0.1 }`; on a body itself the offset is from its own centre.
type Hitbox struct {
	X, Y         float32
	Radius       float32
	HalfX, HalfY float32
}

// UnmarshalTOML decodes a hitbox from a template, rejecting unknown keys, negative or non-finite sizes, and a radius given with half extents.
func (h *Hitbox) UnmarshalTOML(v any) error {
	m, ok := v.(map[string]any)
	if !ok {
		return fmt.Errorf("hexspace: hitbox must be a table, got %T", v)
	}
	fields := map[string]*float32{"x": &h.X, "y": &h.Y, "radius": &h.Radius, "half_x": &h.HalfX, "half_y": &h.HalfY}
	for k, x := range m {
		dst, ok := fields[k]
		if !ok {
			return fmt.Errorf("hexspace: hitbox has unknown field %q", k)
		}
		f, ok := number(x)
		if !ok || math.IsInf(f, 0) || math.IsNaN(f) || (k != "x" && k != "y" && f < 0) {
			return fmt.Errorf("hexspace: hitbox %s must be a finite number (non-negative for a size), got %v", k, x)
		}
		*dst = float32(f)
	}
	if h.Radius > 0 && (h.HalfX > 0 || h.HalfY > 0) {
		return errors.New("hexspace: a hitbox is a circle (radius) or a rectangle (half_x, half_y), not both")
	}
	return nil
}

func (h *Hitbox) part(e core.Entity) shapes.Part {
	return shapes.Part{Entity: e, X: h.X, Y: h.Y, Radius: h.Radius, HalfX: h.HalfX, HalfY: h.HalfY}
}

// Steer is the movement an entity wants, written by policies and effects: a direction in the plane and a speed in metres per second.
type Steer struct {
	X     float32 `toml:"x"`
	Y     float32 `toml:"y"`
	Speed float32 `toml:"speed"`
}

// Terrain is a terrain type decoded from a [terrain.<name>] section.
type Terrain struct {
	Solid          bool `toml:"solid"`
	ConnectsLayers bool `toml:"connects_layers"`
}

const (
	flagSolid uint8 = 1 << iota
	flagConnects
)

// ChunkCoordinate names a loaded chunk: its layer and chunk coordinates; it holds the axial cells (CQ*ChunkSize+col, CR*ChunkSize+row).
type ChunkCoordinate struct{ Layer, CQ, CR int32 }

type placement struct {
	E core.Entity
	P core.Point
}

// Handles holds hexspace's component tables, which are registry-wide and the same for every engine, and the Config they were registered with.
type Handles struct {
	Position world.Table[Position]      // read-only outside this package: read methods only, never Add or Remove
	Body     world.Table[Body]          // read-only outside this package
	Steer    world.Table[Steer]         // an input component that policies and effects write directly
	Facing   world.Table[shapes.Facing] // an input component the game writes: which way a body faces, turning its parts' offsets and rectangles
	Hitbox   world.Table[Hitbox]        // a part's offset and shape relative to its owner, from data
	config   Config
}

// Config returns the layout the space was registered with.
func (h Handles) Config() Config { return h.config }

// Space is one engine's hex-and-depth space instance; each engine gets its own from Load or Resume, reached with From.
type Space struct {
	Handles

	g        geom
	generate func(defs *content.Definitions, layer, cq, cr int32, cells []core.Reference[Terrain])
	world    *world.World
	content  *content.Definitions
	chunks   map[ChunkCoordinate][]uint16
	restored []ChunkCoordinate // chunks loaded at Save, which Bind regenerates
	last     []uint16
	lastKey  ChunkCoordinate
	scratch  []core.Reference[Terrain]
	palette  []core.Reference[Terrain]
	flags    []uint8
	index    index
	solids   solidSet
	extent   float32 // the largest hitbox Extent as of the last index pass
	queries  uint64
}

// Register validates config, registers hexspace's components, terrain definitions and systems, and makes every engine Load or Resume builds get its own Space; generate fills a chunk's cells, indexed row*ChunkSize+column, for the layer and chunk coordinates given, looking terrain up in the engine, and must depend only on its arguments and the definitions.
func Register(r *engine.Registry, config Config, generate func(defs *content.Definitions, layer, cq, cr int32, cells []core.Reference[Terrain])) (Handles, error) {
	if err := config.Validate(); err != nil {
		return Handles{}, err
	}
	if generate == nil {
		return Handles{}, errors.New("hexspace: a chunk generator is required")
	}
	h := Handles{config: config}
	var err error
	if h.Position, err = world.Component[Position](r.World(), "position"); err != nil {
		return Handles{}, err
	}
	if h.Body, err = world.Component[Body](r.World(), "body"); err != nil {
		return Handles{}, err
	}
	if h.Steer, err = world.Component[Steer](r.World(), "steer"); err != nil {
		return Handles{}, err
	}
	if h.Facing, err = world.Component[shapes.Facing](r.World(), "facing"); err != nil {
		return Handles{}, err
	}
	if h.Hitbox, err = world.Component[Hitbox](r.World(), "hitbox"); err != nil {
		return Handles{}, err
	}
	if _, err := content.Register[Terrain](r.Content(), "terrain"); err != nil {
		return Handles{}, err
	}
	motion := func(environment *rules.Environment, _ *rand.Rand) {
		if sp, ok := From(environment.Space); ok {
			sp.motion(environment.World)
		}
	}
	if err := rules.System(r.Rules(), "hexspace.motion", actions.Begin, nil, motion); err != nil {
		return Handles{}, err
	}
	reindex := func(environment *rules.Environment, _ *rand.Rand) {
		if sp, ok := From(environment.Space); ok {
			sp.reindex(environment.World)
		}
	}
	if err := rules.System(r.Rules(), "hexspace.index", actions.Begin, nil, reindex); err != nil {
		return Handles{}, err
	}
	if err := space.Use(r.Space(), func() core.Space { return newSpace(h, generate) }); err != nil {
		return Handles{}, err
	}
	return h, nil
}

func newSpace(h Handles, generate func(defs *content.Definitions, layer, cq, cr int32, cells []core.Reference[Terrain])) *Space {
	n := int(h.config.ChunkSize)
	sp := &Space{Handles: h, g: newGeom(h.config), generate: generate, scratch: make([]core.Reference[Terrain], n*n)}
	sp.index.g = &sp.g
	sp.solids.index.g = &sp.g
	sp.reset()
	return sp
}

// From returns the space host's hexspace instance; false if its space is not one.
func From(h *space.Host) (*Space, bool) {
	return space.As[*Space](h)
}

// Bind keeps the world and the content, reads the terrain definitions and regenerates the chunks a restored snapshot had loaded, so placement and terrain queries work from the end of Load or Resume (space.Binder).
func (sp *Space) Bind(b space.Binding) error {
	if b.World == nil || b.Content == nil {
		return errors.New("hexspace: Bind needs the world and the content")
	}
	sp.world, sp.content = b.World, b.Content
	sp.refreshFlags()
	for _, k := range sp.restored {
		sp.generateChunk(k)
	}
	sp.restored = nil
	return nil
}

func (sp *Space) reset() {
	sp.world, sp.content = nil, nil
	sp.chunks = map[ChunkCoordinate][]uint16{}
	sp.restored = nil
	sp.last = nil
	sp.palette = append(sp.palette[:0], core.Reference[Terrain]{})
	sp.flags = append(sp.flags[:0], 0)
}

func terrainFlags(t *Terrain) uint8 {
	var f uint8
	if t == nil {
		return f
	}
	if t.Solid {
		f |= flagSolid
	}
	if t.ConnectsLayers {
		f |= flagConnects
	}
	return f
}

// refreshFlags rereads every known terrain, so a Reload's changes apply from the next tick.
func (sp *Space) refreshFlags() {
	if sp.world == nil {
		return
	}
	for i, ref := range sp.palette {
		sp.flags[i] = terrainFlags(content.Get(sp.content, ref))
	}
}

// cell returns the chunk holding (q, r) on a layer, generating it if needed, and the cell's index in it.
func (sp *Space) cell(q, r, layer int32) ([]uint16, int) {
	n := sp.g.n
	key := ChunkCoordinate{Layer: layer, CQ: floorDiv(q, n), CR: floorDiv(r, n)}
	c := sp.last
	if c == nil || key != sp.lastKey {
		c = sp.chunks[key]
		if c == nil {
			c = sp.generateChunk(key)
		}
		sp.last, sp.lastKey = c, key
	}
	nn := int(n)
	return c, (int(r)-int(key.CR)*nn)*nn + int(q) - int(key.CQ)*nn
}

func (sp *Space) flagsAt(q, r, layer int32) uint8 {
	c, i := sp.cell(q, r, layer)
	return sp.flags[c[i]]
}

func (sp *Space) generateChunk(key ChunkCoordinate) []uint16 {
	clear(sp.scratch)
	sp.generate(sp.content, key.Layer, key.CQ, key.CR, sp.scratch)
	c := make([]uint16, len(sp.scratch))
	var prev core.Reference[Terrain]
	var idx uint16
	for i, ref := range sp.scratch {
		if i == 0 || ref != prev {
			idx, prev = sp.paletteIndex(ref), ref
		}
		c[i] = idx
	}
	sp.chunks[key] = c
	return c
}

// MaxTerrains is how many distinct terrain references the space keeps apart; a chunk cell with a further one reads as open ground.
const MaxTerrains = math.MaxUint16

func (sp *Space) paletteIndex(ref core.Reference[Terrain]) uint16 {
	for i, p := range sp.palette {
		if p == ref {
			return uint16(i)
		}
	}
	if len(sp.palette) > MaxTerrains {
		return 0
	}
	sp.palette = append(sp.palette, ref)
	var f uint8
	if sp.world != nil {
		f = terrainFlags(content.Get(sp.content, ref))
	}
	sp.flags = append(sp.flags, f)
	return uint16(len(sp.palette) - 1)
}

func (sp *Space) solid(q, r, layer int32) bool { return sp.flagsAt(q, r, layer)&flagSolid != 0 }

// TerrainAt returns the terrain of axial cell (q, r) on a layer if its chunk is loaded, else the zero Ref (open ground); a pure read for viewers and tools that never loads a chunk, and is not counted in SpaceQueries.
func (sp *Space) TerrainAt(q, r, layer int32) core.Reference[Terrain] {
	n := sp.g.n
	key := ChunkCoordinate{Layer: layer, CQ: floorDiv(q, n), CR: floorDiv(r, n)}
	c := sp.chunks[key]
	if c == nil {
		return core.Reference[Terrain]{}
	}
	nn := int(n)
	return sp.palette[c[(int(r)-int(key.CR)*nn)*nn+int(q)-int(key.CQ)*nn]]
}

// GenerateTerrainAt returns the terrain of axial cell (q, r) on a layer, generating its chunk if needed; for simulation code only, since loading a chunk changes Hash. Not counted in SpaceQueries.
func (sp *Space) GenerateTerrainAt(q, r, layer int32) core.Reference[Terrain] {
	c, i := sp.cell(q, r, layer)
	return sp.palette[c[i]]
}

// LoadedChunks appends the chunks generated so far to buf, ordered by layer, then CR, then CQ; a pure read.
func (sp *Space) LoadedChunks(buf []ChunkCoordinate) []ChunkCoordinate {
	n := len(buf)
	for k := range sp.chunks {
		buf = append(buf, k)
	}
	slices.SortFunc(buf[n:], func(a, b ChunkCoordinate) int {
		return cmp.Or(cmp.Compare(a.Layer, b.Layer), cmp.Compare(a.CR, b.CR), cmp.Compare(a.CQ, b.CQ))
	})
	return buf
}

// CellCenter returns the centre of axial cell (q, r) in metres in the plane; a layer's Z is its index.
func (sp *Space) CellCenter(q, r int32) (x, y float32) { return sp.g.center(q, r) }

// Center returns the point a cell is centred on, with Z its layer.
func (sp *Space) Center(c core.Cell) core.Point {
	q, r, l := unpack(c)
	x, y := sp.g.center(q, r)
	return core.Point{X: x, Y: y, Z: float32(l)}
}

// Cell packs axial cell (q, r) on a layer into an core.Cell, or returns an error if a coordinate is outside MinCoordinate..MaxCoordinate or MinLayer..MaxLayer.
func Cell(q, r, layer int32) (core.Cell, error) {
	if q < MinCoordinate || q > MaxCoordinate || r < MinCoordinate || r > MaxCoordinate || layer < MinLayer || layer > MaxLayer {
		return 0, fmt.Errorf("hexspace: cell (%d, %d) on layer %d is outside the packable range", q, r, layer)
	}
	return pack(q, r, layer), nil
}

// Coordinates unpacks a cell made by this package into its axial coordinates and layer.
func Coordinates(c core.Cell) (q, r, layer int32) { return unpack(c) }

// Place sets the position of an entity being spawned, adding Position if it has none, so it is there by the end of the spawning commit; Z is rounded to a layer. It does nothing before Bind, which the engine always calls first.
func (sp *Space) Place(e core.Entity, p core.Point) {
	if sp.world == nil {
		return
	}
	p.Z = float32(layerOf(p.Z))
	if pos := sp.Position.Get(sp.world, e); pos != nil {
		pos.p = p
		return
	}
	_ = sp.Position.Add(sp.world, e, Position{p: p}) // only fails on a core table
}

// SpaceQueries returns how many Near, CellAt, Neighbors, Distance and Visible calls the space has answered.
func (sp *Space) SpaceQueries() uint64 { return sp.queries }

// At returns an entity's current Position; false if it has none or the space is not bound yet.
func (sp *Space) At(e core.Entity) (core.Point, bool) {
	if sp.world == nil {
		return core.Point{}, false
	}
	p := sp.Position.Get(sp.world, e)
	if p == nil {
		return core.Point{}, false
	}
	return p.p, true
}

// Near appends the entities whose indexed position is within radius of p, in index order: the order the last index pass met them, which Snapshot keeps.
func (sp *Space) Near(p core.Point, radius float32, buf []core.Entity) []core.Entity {
	sp.queries++
	return sp.index.near(p, radius, buf)
}

// CellAt returns the cell containing p.
func (sp *Space) CellAt(p core.Point) core.Cell {
	sp.queries++
	q, r := sp.g.cellOf(p.X, p.Y)
	return pack(q, r, layerOf(p.Z))
}

// Neighbors appends the moves from c: the six adjacent open cells on its layer, and the open cells above and below if c connects layers.
func (sp *Space) Neighbors(c core.Cell, buf []core.Step) []core.Step {
	sp.queries++
	q, r, l := unpack(c)
	f := sp.flagsAt(q, r, l)
	if f&flagSolid != 0 {
		return buf
	}
	for _, d := range directions {
		if !sp.solid(q+d[0], r+d[1], l) {
			buf = append(buf, core.Step{To: pack(q+d[0], r+d[1], l), Cost: sp.config.CellSize})
		}
	}
	if f&flagConnects != 0 {
		for _, dl := range [2]int32{-1, 1} {
			if !sp.solid(q, r, l+dl) {
				buf = append(buf, core.Step{To: pack(q, r, l+dl), Cost: sp.config.LayerSpacing})
			}
		}
	}
	return buf
}

// Distance returns the distance in metres between two points, counting layers LayerSpacing apart.
func (sp *Space) Distance(a, b core.Point) float32 {
	sp.queries++
	return sp.g.distance(a, b)
}

// Visible reports whether from and to are on one layer with no solid cell strictly between their cells.
func (sp *Space) Visible(from, to core.Point) bool {
	sp.queries++
	l := layerOf(from.Z)
	if l != layerOf(to.Z) {
		return false
	}
	fq, fr := sp.g.cellOf(from.X, from.Y)
	tq, tr := sp.g.cellOf(to.X, to.Y)
	n := 2 * hexDistance(tq-fq, tr-fr)
	for i := int32(1); i < n; i++ {
		t := float32(i) / float32(n)
		q, r := sp.g.cellOf(from.X+(to.X-from.X)*t, from.Y+(to.Y-from.Y)*t)
		if (q == fq && r == fr) || (q == tq && r == tr) {
			continue
		}
		if sp.solid(q, r, l) {
			return false
		}
	}
	return true
}

func (sp *Space) blocked(x, y float32, layer int32, radius float32) bool {
	g := &sp.g
	q, r := g.cellOf(x, y)
	reach := float64(radius) + g.circum
	k := int32((reach+g.circum)/g.rowStep) + 1
	for dq := -k; dq <= k; dq++ {
		for dr := max(-k, -dq-k); dr <= min(k, -dq+k); dr++ {
			cx, cy := g.center(q+dq, r+dr)
			ox, oy := float64(x-cx), float64(y-cy)
			if ox*ox+oy*oy > reach*reach || !sp.solid(q+dq, r+dr, layer) {
				continue
			}
			if g.sdf(ox, oy) < float64(radius) {
				return true
			}
		}
	}
	return false
}

// advance returns where st takes a body at pos this tick; false if it stands still.
func (sp *Space) advance(pos *core.Point, st *Steer) (float32, float32, bool) {
	if st.Speed <= 0 || (st.X == 0 && st.Y == 0) {
		return 0, 0, false
	}
	step := st.Speed / sp.config.TicksPerSecond / float32(hypot(st.X, st.Y))
	return pos.X + st.X*step, pos.Y + st.Y*step, true
}

func (sp *Space) motion(s *world.World) {
	sp.refreshFlags()
	for _, row := range world.Query3(s, sp.Position, sp.Body, sp.Steer) {
		if row.B.solid {
			continue // moved below, one at a time in index order
		}
		pos := &row.A.p
		nx, ny, ok := sp.advance(pos, row.C)
		if ok && !sp.blocked(nx, ny, layerOf(pos.Z), row.B.radius) {
			pos.X, pos.Y = nx, ny
		}
	}
	sp.moveSolids(s)
	for e, pos := range world.Query1(s, sp.Position) {
		if sp.Body.Has(s, e) {
			continue // a part with a Body moves itself
		}
		o, at, ok := sp.anchor(s, e)
		if !ok {
			continue
		}
		if hb := sp.Hitbox.Get(s, e); hb != nil {
			ox, oy := sp.facing(s, o).Rotate(hb.X, hb.Y)
			at.X, at.Y = at.X+ox, at.Y+oy
		}
		pos.p = at
	}
}

// facing returns e's Facing, or the zero Facing (+X) if it has none.
func (sp *Space) facing(s *world.World, e core.Entity) shapes.Facing {
	if f := sp.Facing.Get(s, e); f != nil {
		return *f
	}
	return shapes.Facing{}
}

// anchor returns the owner a bodiless part follows and its position: the first owner up e's resource_of chain that has a Body, else the topmost owner with a Position; false if no owner has a position or the chain loops.
func (sp *Space) anchor(s *world.World, e core.Entity) (core.Entity, core.Point, bool) {
	var at core.Point
	var owner core.Entity
	found := false
	mark, lap, steps := e, 1, 0 // Brent's cycle check: mark jumps ahead at doubling lap lengths
	for o := s.ResourceOf.Target(s, e); !o.IsZero(); o = s.ResourceOf.Target(s, o) {
		if o == mark {
			return core.Entity{}, core.Point{}, false
		}
		if p := sp.Position.Get(s, o); p != nil {
			at, owner, found = p.p, o, true
			if sp.Body.Has(s, o) {
				return owner, at, true
			}
		}
		if steps++; steps == lap {
			mark, lap, steps = o, 2*lap, 0
		}
	}
	return owner, at, found
}

func (sp *Space) reindex(s *world.World) {
	ix := &sp.index
	ix.entities, ix.points = ix.entities[:0], ix.points[:0]
	for e, p := range world.Query1(s, sp.Position) {
		ix.entities = append(ix.entities, e)
		ix.points = append(ix.points, p.p)
	}
	ix.build()
	sp.extent = 0
	for e, hb := range world.Query1(s, sp.Hitbox) {
		sp.extent = max(sp.extent, hb.part(e).Extent())
	}
}

// Parts appends e's parts if e has a Body (shapes.PartSource): its own Hitbox first, then each of its direct resources that has a Hitbox and no Body, in resources order; it also returns e's Facing, the zero Facing (+X) if it has none. A body with no Hitbox anywhere has no parts.
func (sp *Space) Parts(e core.Entity, buf []shapes.Part) ([]shapes.Part, shapes.Facing) {
	s := sp.world
	if s == nil || !sp.Body.Has(s, e) {
		return buf, shapes.Facing{}
	}
	if hb := sp.Hitbox.Get(s, e); hb != nil {
		buf = append(buf, hb.part(e))
	}
	for r := range s.Resources(e) {
		if hb := sp.Hitbox.Get(s, r); hb != nil && !sp.Body.Has(s, r) {
			buf = append(buf, hb.part(r))
		}
	}
	return buf, sp.facing(s, e)
}

// Extent returns the largest shapes.Part.Extent of any Hitbox as of the last index pass, which bounds how far a body's parts reach from its centre (shapes.PartSource).
func (sp *Space) Extent() float32 { return sp.extent }

type snapshot struct {
	Index  []placement
	Chunks []ChunkCoordinate
	Extent float32
}

// Snapshot returns the spatial index as of its last pass and which chunks are loaded, for Save; positions themselves are saved by the engine.
func (sp *Space) Snapshot() ([]byte, error) {
	var snap snapshot
	for i, e := range sp.index.entities {
		if !e.IsZero() {
			snap.Index = append(snap.Index, placement{E: e, P: sp.index.points[i]})
		}
	}
	snap.Chunks = sp.LoadedChunks(nil)
	snap.Extent = sp.extent
	return json.Marshal(snap)
}

// Restore rebuilds the spatial index from what Snapshot returned and drops every chunk; it needs no definitions, since Bind, which the engine calls after it, regenerates the chunks that were loaded at Save.
func (sp *Space) Restore(data []byte) error {
	var snap snapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return fmt.Errorf("hexspace: restoring: %w", err)
	}
	sp.reset()
	ix := &sp.index
	ix.entities, ix.points = ix.entities[:0], ix.points[:0]
	for _, pl := range snap.Index {
		ix.entities = append(ix.entities, pl.E)
		ix.points = append(ix.points, pl.P)
	}
	ix.build()
	sp.extent = snap.Extent
	sp.restored = snap.Chunks
	return nil
}

// Forget drops a despawned entity from the spatial index, so Near stops finding it at once (core.Forgetter); it assumes e's components are still readable, as the engine calls it before removing them.
func (sp *Space) Forget(e core.Entity) {
	if sp.world == nil {
		return
	}
	if p := sp.Position.Get(sp.world, e); p != nil {
		sp.index.forget(e, p.p)
	}
}

// Hash returns a hash of the loaded chunks' terrain, by definition name, of the spatial index in order and of the hitbox extent (core.Hasher); viewer reads never change it, and entities are hashed by String, which is debug-grade.
func (sp *Space) Hash() uint64 {
	keys := sp.LoadedChunks(nil)
	names := make([]uint64, len(sp.palette))
	for i, ref := range sp.palette {
		if sp.content != nil && i > 0 {
			names[i] = hashString(fnvOffset, content.Name(sp.content, ref))
		}
	}
	h := uint64(fnvOffset)
	for _, k := range keys {
		h = hashUint(hashUint(hashUint(h, uint64(k.Layer)), uint64(k.CQ)), uint64(k.CR))
		for _, t := range sp.chunks[k] {
			h = hashUint(h, names[t])
		}
	}
	for i, e := range sp.index.entities {
		if e.IsZero() {
			continue
		}
		p := sp.index.points[i]
		h = hashString(h, e.String())
		h = hashUint(h, uint64(math.Float32bits(p.X))|uint64(math.Float32bits(p.Y))<<32)
		h = hashUint(h, uint64(math.Float32bits(p.Z)))
	}
	return hashUint(h, uint64(math.Float32bits(sp.extent)))
}

const (
	fnvOffset = 14695981039346656037
	fnvPrime  = 1099511628211
)

func hashUint(h, v uint64) uint64 {
	for range 8 {
		h = (h ^ v&0xff) * fnvPrime
		v >>= 8
	}
	return h
}

func hashString(h uint64, s string) uint64 {
	for i := range len(s) {
		h = (h ^ uint64(s[i])) * fnvPrime
	}
	return hashUint(h, uint64(len(s)))
}
