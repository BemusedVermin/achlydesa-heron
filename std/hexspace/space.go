// Package hexspace is a hex-and-depth space: axial hex cells on stacked depth layers, laid out by a game's Config, with motion, collision and parts that follow their owners, all done by the physics module, which hexspace feeds its bodies and, as a static source, its solid cells.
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
	"github.com/BemusedVermin/achlydesa-heron/engine/module"
	"github.com/BemusedVermin/achlydesa-heron/engine/rules"
	"github.com/BemusedVermin/achlydesa-heron/engine/world"
	"github.com/BemusedVermin/achlydesa-heron/physics"
	"github.com/BemusedVermin/achlydesa-heron/physics/broadphase"
	"github.com/BemusedVermin/achlydesa-heron/physics/geometry"
	"github.com/BemusedVermin/achlydesa-heron/std/shapes"
)

// Position is where an entity is, in metres; Z is its layer. Place sets it; a BodyPart without one takes its anchor's in the motion pass.
type Position struct{ p geometry.Point }

// Point returns the position.
func (p *Position) Point() geometry.Point { return p.p }

// Cell is an opaque cell this package packs from axial coordinates and a layer with MakeCell.
type Cell uint64

// Step is one traversable move to a neighbouring cell and what it costs, in metres.
type Step struct {
	To   Cell
	Cost float32
}

// Body is the circle an entity occupies for terrain collision and, with a Solid marker, for blocking other solid bodies; motion moves an entity only if it has one.
type Body struct{ radius float32 }

// Solid marks a Body that blocks, and is blocked by, other solid bodies; template `solid = {}`. Games add and remove it with the Handles.Solid table, which queues the change in the command log.
type Solid struct{}

// BodyPart marks an entity that follows its owner instead of moving itself, and that its owner's Parts lists when it has a Hitbox; template `body_part = {}`. An entity with a Body moves itself even if it has the marker.
type BodyPart struct{}

// Radius returns the body's radius in metres.
func (b *Body) Radius() float32 { return b.radius }

// UnmarshalTOML decodes { radius = metres } from a template.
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

// Heading is the planar direction a body wants to move in, of any length, normalised by motion; the zero Heading stands still. It is not the aim, which is Facing. Template `heading = { x = 1, y = 0 }`.
type Heading struct {
	X float32 `toml:"x"`
	Y float32 `toml:"y"`
}

// Speed is how fast a body wants to move along its Heading, in metres per second; zero or less stands still. Template `speed = 1.4`.
type Speed float32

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
	P geometry.Point
}

// Handles holds hexspace's component tables, which are registry-wide and the same for every engine, and the Config they were registered with.
type Handles struct {
	Position world.Table[Position]        // read-only outside this package: read methods only, never Add or Remove
	Body     world.Table[Body]            // read-only outside this package
	Solid    world.Table[Solid]           // marker: the body blocks other solid bodies; add and remove it at run time
	BodyPart world.Table[BodyPart]        // marker: the entity follows its owner and is one of its parts
	Heading  world.Table[Heading]         // an input component the game writes: the direction a body moves in
	Speed    world.Table[Speed]           // an input component the game writes: how fast a body moves
	Facing   world.Table[geometry.Facing] // an input component the game writes: which way a body faces and aims, turning its parts' offsets and rectangles
	Hitbox   world.Table[Hitbox]          // a part's offset and shape relative to its owner, from data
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
	recent   [64]chunkSlot     // a direct-mapped cache of chunks, which only saves map lookups
	scratch  []core.Reference[Terrain]
	palette  []core.Reference[Terrain]
	flags    []uint8
	index    *broadphase.Index // every positioned entity as of the last index pass, for Near
	entities []core.Entity     // the index's entries' entities; zero for a forgotten one
	found    []int32           // scratch for index queries
	bodies   *physics.World    // the solid bodies of one motion pass, and the terrain through Static
	hexagon  geometry.Shape    // a cell's outline
	solids   solidSet
	failure  error   // building the physics, reported by Bind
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
	if h.Solid, err = world.Component[Solid](r.World(), "solid"); err != nil {
		return Handles{}, err
	}
	if h.BodyPart, err = world.Component[BodyPart](r.World(), "body_part"); err != nil {
		return Handles{}, err
	}
	if h.Heading, err = world.Component[Heading](r.World(), "heading"); err != nil {
		return Handles{}, err
	}
	if h.Speed, err = world.Component[Speed](r.World(), "speed"); err != nil {
		return Handles{}, err
	}
	if h.Facing, err = world.Component[geometry.Facing](r.World(), "facing"); err != nil {
		return Handles{}, err
	}
	if h.Hitbox, err = world.Component[Hitbox](r.World(), "hitbox"); err != nil {
		return Handles{}, err
	}
	if _, err := content.Register[Terrain](r.Content(), "terrain"); err != nil {
		return Handles{}, err
	}
	motion := func(environment *rules.Environment, _ *rand.Rand) error {
		if sp, ok := From(environment.Modules); ok {
			sp.motion(environment.World)
		}
		return nil
	}
	if err := rules.System(r.Rules(), "hexspace.motion", actions.Begin, nil, motion); err != nil {
		return Handles{}, err
	}
	reindex := func(environment *rules.Environment, _ *rand.Rand) error {
		if sp, ok := From(environment.Modules); ok {
			sp.reindex(environment.World)
		}
		return nil
	}
	if err := rules.System(r.Rules(), "hexspace.index", actions.Begin, nil, reindex); err != nil {
		return Handles{}, err
	}
	if err := module.Register(r.Modules(), "hexspace", func() *Space { return newSpace(h, generate) }); err != nil {
		return Handles{}, err
	}
	return h, nil
}

func newSpace(h Handles, generate func(defs *content.Definitions, layer, cq, cr int32, cells []core.Reference[Terrain])) *Space {
	n := int(h.config.ChunkSize)
	sp := &Space{Handles: h, g: newGeom(h.config), generate: generate, scratch: make([]core.Reference[Terrain], n*n)}
	pc := h.config.Physics
	var err1, err2, err3 error
	sp.index, err1 = broadphase.NewIndex(pc.BucketSize, float64(h.config.LayerSpacing), pc.Capacity.Bodies, pc.Capacity.Results)
	sp.bodies, err2 = physics.NewWorld(pc, terrain{sp})
	sp.hexagon, err3 = sp.g.hexagon()
	sp.failure = errors.Join(err1, err2, err3)
	sp.entities = make([]core.Entity, 0, pc.Capacity.Bodies)
	sp.found = make([]int32, 0, pc.Capacity.Results)
	sp.reset()
	return sp
}

// From returns the engine's hexspace instance from its modules; false if hexspace is not registered.
func From(h *module.Host) (*Space, bool) {
	return module.Find[*Space](h)
}

// Configuration returns the Config as JSON, physics buffer capacities left out since they change no result, so Resume refuses a save made under another layout or physics (module.Configured).
func (sp *Space) Configuration() ([]byte, error) {
	config := sp.config
	config.Physics.Capacity = physics.Capacity{}
	return json.Marshal(config)
}

// Bind keeps the world and the content, adopts the entities a restored snapshot held, reads the terrain definitions and regenerates the chunks a restored snapshot had loaded, so placement and terrain queries work from the end of Load or Resume (module.Binder).
func (sp *Space) Bind(b module.Binding) error {
	if b.World == nil || b.Content == nil {
		return errors.New("hexspace: Bind needs the world and the content")
	}
	if sp.failure != nil {
		return fmt.Errorf("hexspace: building the physics: %w", sp.failure)
	}
	sp.world, sp.content = b.World, b.Content
	for i, e := range sp.entities {
		sp.entities[i] = b.World.Adopt(e) // Restore decoded them with no world
	}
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
	sp.recent = [64]chunkSlot{}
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

type chunkSlot struct {
	key   ChunkCoordinate
	cells []uint16
}

// cell returns the chunk holding (q, r) on a layer, generating it if needed, and the cell's index in it.
func (sp *Space) cell(q, r, layer int32) ([]uint16, int) {
	n := sp.g.n
	key := ChunkCoordinate{Layer: layer, CQ: floorDiv(q, n), CR: floorDiv(r, n)}
	slot := &sp.recent[(uint32(key.CQ)*0x9E3779B1^uint32(key.CR)*0x85EBCA77^uint32(key.Layer)*0xC2B2AE3D)>>26]
	c := slot.cells
	if c == nil || key != slot.key {
		c = sp.chunks[key]
		if c == nil {
			c = sp.generateChunk(key)
		}
		slot.cells, slot.key = c, key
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

// TerrainAt returns the terrain of axial cell (q, r) on a layer if its chunk is loaded, else the zero Ref (open ground); a pure read for viewers and tools that never loads a chunk, and is not counted as a query.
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

// GenerateTerrainAt returns the terrain of axial cell (q, r) on a layer, generating its chunk if needed; for simulation code only, since loading a chunk changes Hash. Not counted as a query.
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
func (sp *Space) Center(c Cell) geometry.Point {
	q, r, l := unpack(c)
	x, y := sp.g.center(q, r)
	return geometry.Point{X: x, Y: y, Z: float32(l)}
}

// MakeCell packs axial cell (q, r) on a layer into a Cell, or returns an error if a coordinate is outside MinCoordinate..MaxCoordinate or MinLayer..MaxLayer.
func MakeCell(q, r, layer int32) (Cell, error) {
	if q < MinCoordinate || q > MaxCoordinate || r < MinCoordinate || r > MaxCoordinate || layer < MinLayer || layer > MaxLayer {
		return 0, fmt.Errorf("hexspace: cell (%d, %d) on layer %d is outside the packable range", q, r, layer)
	}
	return pack(q, r, layer), nil
}

// Coordinates unpacks a cell made by this package into its axial coordinates and layer.
func Coordinates(c Cell) (q, r, layer int32) { return unpack(c) }

// Place queues setting the position of an entity, adding Position if it has none; called right after Spawn, the entity has it by the end of the spawning commit. Z is rounded to a layer. The engine places nothing itself: a template's BodyPart children take their anchor's position in the next motion pass, and any other child must be placed by the game. It does nothing before Bind.
func (sp *Space) Place(e core.Entity, p geometry.Point) {
	if sp.world == nil {
		return
	}
	p.Z = float32(layerOf(p.Z))
	_ = sp.Position.Add(sp.world, e, Position{p: p}) // only fails on a core table or a foreign handle
}

// Counters reports "queries", how many Near, CellAt, Neighbors, Distance and Visible calls the space has answered (module.Counter).
func (sp *Space) Counters(buf []module.Count) []module.Count {
	return append(buf, module.Count{Name: "queries", Total: sp.queries})
}

// At returns an entity's current Position; false if it has none or the space is not bound yet.
func (sp *Space) At(e core.Entity) (geometry.Point, bool) {
	if sp.world == nil {
		return geometry.Point{}, false
	}
	p := sp.Position.Get(sp.world, e)
	if p == nil {
		return geometry.Point{}, false
	}
	return p.p, true
}

// Near appends the entities whose indexed position is within radius of p, in index order: the order the last index pass met them, which Snapshot keeps.
func (sp *Space) Near(p geometry.Point, radius float32, buf []core.Entity) []core.Entity {
	sp.queries++
	sp.found = sp.index.Near(p, radius, sp.found[:0])
	for _, i := range sp.found {
		buf = append(buf, sp.entities[i])
	}
	return buf
}

// CellAt returns the cell containing p.
func (sp *Space) CellAt(p geometry.Point) Cell {
	sp.queries++
	q, r := sp.g.cellOf(p.X, p.Y)
	return pack(q, r, layerOf(p.Z))
}

// Neighbors appends the moves from c: the six adjacent open cells on its layer, and the open cells above and below if c connects layers.
func (sp *Space) Neighbors(c Cell, buf []Step) []Step {
	sp.queries++
	q, r, l := unpack(c)
	f := sp.flagsAt(q, r, l)
	if f&flagSolid != 0 {
		return buf
	}
	for _, d := range directions {
		if !sp.solid(q+d[0], r+d[1], l) {
			buf = append(buf, Step{To: pack(q+d[0], r+d[1], l), Cost: sp.config.CellSize})
		}
	}
	if f&flagConnects != 0 {
		for _, dl := range [2]int32{-1, 1} {
			if !sp.solid(q, r, l+dl) {
				buf = append(buf, Step{To: pack(q, r, l+dl), Cost: sp.config.LayerSpacing})
			}
		}
	}
	return buf
}

// Distance returns the distance in metres between two points, counting layers LayerSpacing apart.
func (sp *Space) Distance(a, b geometry.Point) float32 {
	sp.queries++
	return sp.index.Distance(a, b)
}

// Visible reports whether from and to are on one layer with no solid cell between them: the segment passes through the inside of no solid cell other than those holding its ends (grazing a cell's edge or corner does not block), up to the physics MaxDistance, beyond which nothing is visible.
func (sp *Space) Visible(from, to geometry.Point) bool {
	sp.queries++
	l := layerOf(from.Z)
	if l != layerOf(to.Z) {
		return false
	}
	return sp.bodies.Visible(l, from.Planar(), to.Planar(), layerTerrain)
}

// facing returns e's Facing, or the zero Facing (+X) if it has none.
func (sp *Space) facing(s *world.World, e core.Entity) geometry.Facing {
	if f := sp.Facing.Get(s, e); f != nil {
		return *f
	}
	return geometry.Facing{}
}

// anchor returns the owner a bodiless part follows and its position: the first owner up e's resource_of chain that has a Body, else the topmost owner with a Position; false if no owner has a position or the chain loops.
func (sp *Space) anchor(s *world.World, e core.Entity) (core.Entity, geometry.Point, bool) {
	var at geometry.Point
	var owner core.Entity
	found := false
	mark, lap, steps := e, 1, 0 // Brent's cycle check: mark jumps ahead at doubling lap lengths
	for o := s.ResourceOf.Target(s, e); !o.IsZero(); o = s.ResourceOf.Target(s, o) {
		if o == mark {
			return core.Entity{}, geometry.Point{}, false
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
	sp.index.Reset()
	sp.entities = sp.entities[:0]
	for e, p := range world.Query1(s, sp.Position) {
		sp.index.Add(p.p)
		sp.entities = append(sp.entities, e)
	}
	sp.index.Build()
	sp.extent = 0
	for e, hb := range world.Query1(s, sp.Hitbox) {
		sp.extent = max(sp.extent, hb.part(e).Extent())
	}
}

// indexed returns e's entry if the last index pass put it at p; -1 if not.
func (sp *Space) indexed(e core.Entity, p geometry.Point) int32 {
	sp.found = sp.index.Bucket(p, sp.found[:0])
	for _, i := range sp.found {
		if sp.entities[i] == e {
			return i
		}
	}
	return -1
}

// Parts appends e's parts if e has a Body (shapes.PartSource): its own Hitbox first, then each of its direct resources that has a BodyPart marker, a Hitbox and no Body, in resources order; it also returns e's Facing, the zero Facing (+X) if it has none. A body with no Hitbox anywhere has no parts.
func (sp *Space) Parts(e core.Entity, buf []shapes.Part) ([]shapes.Part, geometry.Facing) {
	s := sp.world
	if s == nil || !sp.Body.Has(s, e) {
		return buf, geometry.Facing{}
	}
	if hb := sp.Hitbox.Get(s, e); hb != nil {
		buf = append(buf, hb.part(e))
	}
	for r := range s.Resources(e) {
		if hb := sp.Hitbox.Get(s, r); hb != nil && sp.BodyPart.Has(s, r) && !sp.Body.Has(s, r) {
			buf = append(buf, hb.part(r))
		}
	}
	return buf, sp.facing(s, e)
}

// The space answers shapes queries and supplies their parts.
var (
	_ shapes.Space      = (*Space)(nil)
	_ shapes.PartSource = (*Space)(nil)
)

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
	for i, e := range sp.entities {
		if sp.index.Alive(int32(i)) {
			snap.Index = append(snap.Index, placement{E: e, P: sp.index.Point(int32(i))})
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
	sp.index.Reset()
	sp.entities = sp.entities[:0]
	for _, pl := range snap.Index {
		sp.index.Add(pl.P)
		sp.entities = append(sp.entities, pl.E)
	}
	sp.index.Build()
	sp.extent = snap.Extent
	sp.restored = snap.Chunks
	return nil
}

// Despawn drops a despawned entity from the spatial index, so Near stops finding it at once (module.Despawner); the engine calls it while e's components are still readable.
func (sp *Space) Despawn(e core.Entity) {
	if sp.world == nil {
		return
	}
	if p := sp.Position.Get(sp.world, e); p != nil {
		if i := sp.indexed(e, p.p); i >= 0 {
			sp.index.Forget(i)
			sp.entities[i] = core.Entity{}
		}
	}
}

// Hash returns a hash of the loaded chunks' terrain, by definition name, of the indexed entities in order, then the physics index's points, and of the hitbox extent (module.Hasher), which the engine adds to its state hash; viewer reads never change it.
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
	for i, e := range sp.entities {
		if sp.index.Alive(int32(i)) {
			h = hashString(h, e.String())
		}
	}
	h = sp.index.Hash(h)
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
