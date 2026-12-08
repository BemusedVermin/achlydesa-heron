# std exported API

Every exported identifier in the std module, one line each. Module `github.com/BemusedVermin/achlydesa-heron/std`; each package imports only `engine` and its subsystem packages (`core`, `world`, `content`, `rules`, `space`, `templates`, `actions`), except `hexspace`, which also imports `shapes` to be a `shapes.PartSource`.

## Spaces are per engine

`space.Use(r.Space(), newSpace)` takes a factory, so every `Load` and `Resume` builds the engine its own space instance (Resume then calls `Restore`, then `Bind`). Each space package's `Register` therefore returns only registry-wide things (component tables, Config), and the instance is reached through the engine: `hexspace.From(s.Space)` / `gridspace.From(s.Space)`, a type assertion on the space host, `space.As`. Never keep an instance across engines; look it up from the engine you are given (in a policy, `c.Space`). Two engines from one Registry are independent.

**For render painters (`scene.Painter` in `render/scene`):** read the space from the `*engine.Engine` passed to each call (`s.Space.Instance()` asserted to the painter's own interface, or `hexspace.From(s.Space)` / `gridspace.From(s.Space)`), never from a value captured at setup; component tables (`hexspace.Handles`) are registry-wide and may be kept. A hexspace painter needs `Config()`, `LoadedChunks`, `TerrainAt`, `CellCenter` (`Center(Cell)` is also available), all pure reads that never load a chunk or change `SpaceHash`, so a viewer cannot alter the simulation (an unloaded chunk reads as the zero terrain) and, for sprites, `Handles.Position` / `Handles.Body` (also promoted on `*Space`). A gridspace painter needs `Config()` (CellSize, Width, Height), `TerrainAt(x, y)`, and `Entities(buf)` with `At(e)` or `CellOf(e)` for what stands where; cell (x, y) covers `[x, x+1)*CellSize` by `[y, y+1)*CellSize`, so the grid's origin is its corner.

## std/hexspace

Axial hex cells on depth layers, laid out entirely by the game's `Config`: nothing about size, spacing, chunking, orientation or tick rate is built in. Axial `q` runs along X and `r` down the rows (Y) for `PointyTop`; `FlatTop` mirrors that across X = Y. Cell (0, 0) is centred on the origin. `Point.X`/`Point.Y` are metres in the plane; `Point.Z` is the layer index (Place rounds it to an integer); a higher layer index is up.

- `type Config struct { CellSize, LayerSpacing float32; ChunkSize int32; Orientation Orientation; TicksPerSecond float32 }`: metres between neighbouring cell centres (flat-to-flat), metres between layers, cells per chunk side (1 to `MaxChunkSize`), `PointyTop` or `FlatTop`, and the game's tick rate (turns `Steer.Speed` into metres per tick). Every field is required; there are no defaults.
- `func (c Config) Validate() error`: the first zero, non-finite or out-of-range field, as an error.
- `type Orientation uint8`; `const PointyTop, FlatTop Orientation`: the zero Orientation is invalid.
- `const MaxChunkSize = 4096`: bounds one chunk's memory (2 bytes a cell) at 32 MiB.
- `const MinCoordinate, MaxCoordinate = -1<<23, 1<<23-1`; `const MinLayer, MaxLayer = -32768, 32767`: the range a `core.Cell` can hold (q and r in 24 bits each, layer in 16); `CellAt` and `Neighbors` outside it alias onto other cells.
- `const MaxTerrains = 65535`: distinct terrain references the space keeps apart; a cell with a further one reads as open ground.
- `func Register(r *engine.Registry, cfg Config, generate func(defs *content.Definitions, layer, cq, cr int32, cells []core.Reference[Terrain])) (Handles, error)`: validates cfg, registers components `position`, `body`, `steer`, `facing`, `hitbox`, definitions `[terrain.<name>]`, systems `hexspace.motion` then `hexspace.index` (both after `actions.Begin`, each finding the engine's instance with `From`), and calls `space.Use(r.Space(), newSpace)` with a factory, so each engine gets its own `*Space`; `generate` (shared by every engine) fills one chunk, looking terrain up in `defs`; `cells[row*ChunkSize+col]` is axial cell `(cq*ChunkSize+col, cr*ChunkSize+row)`; it must depend only on its arguments and the definitions (chunks loaded at Save regenerate in Bind after Resume, others when the simulation first touches them); a zero `core.Reference` is open ground.
- `type Handles struct { Position world.Table[Position]; Body world.Table[Body]; Steer world.Table[Steer]; Facing world.Table[shapes.Facing]; Hitbox world.Table[Hitbox] }` (+ the Config): the registry-wide component tables, the same for every engine. Position and Body are read-only to other packages (read methods only, never Add/Remove); Steer and Facing are input components others write directly; Hitbox comes from data (the game may change it).
- `func (h Handles) Config() Config`: the layout it was registered with, for viewers.
- `func From(h *space.Host) (*Space, bool)`: the space host's hexspace instance; false if its space is not one (or s is nil).
- `func Cell(q, r, layer int32) (core.Cell, error)`: packs a cell; an error outside the ranges above.
- `func Coordinates(c core.Cell) (q, r, layer int32)`: unpacks a cell.
- `type Space struct { Handles }` (+ unexported fields): one engine's space instance; embeds Handles, so `sp.Position` and `sp.Config()` work.
- `func (sp *Space) Bind(b space.Binding) error`: space.Binder; keeps the world and the content, reads terrain definitions and, after Resume, regenerates the chunks loaded at Save, so terrain and placement work from the end of Load or Resume. Terrain changed by Reload applies from the next tick's motion.
- `func (sp *Space) Place(e core.Entity, p core.Point)`: sets e's Position (adding it if missing) within the commit that spawns e; Z is rounded to a layer.
- `func (sp *Space) At(e core.Entity) (core.Point, bool)`: e's current Position; false if it has none.
- `func (sp *Space) Near(p core.Point, radius float32, buf []core.Entity) []core.Entity`: entities whose indexed position (as of the last index pass) is within `radius` (3D metres, layers `LayerSpacing` apart) of p, in index order: the order the last index pass met them (`Query1` over Position), which Snapshot keeps, so it is the same after Save/Resume. Whether the radius scans hash cells or the whole index, the order is the same.
- `func (sp *Space) CellAt(p core.Point) core.Cell`: the cell containing p.
- `func (sp *Space) Neighbors(c core.Cell, buf []core.Step) []core.Step`: open adjacent cells on c's layer (cost `CellSize`), plus open cells directly above and below if c's terrain connects layers (cost `LayerSpacing`); none from a solid cell.
- `func (sp *Space) Distance(a, b core.Point) float32`: 3D distance in metres, Z scaled by `LayerSpacing`.
- `func (sp *Space) Visible(from, to core.Point) bool`: same layer and no solid cell strictly between the two points' cells.
- `func (sp *Space) TerrainAt(q, r, layer int32) core.Reference[Terrain]`: the terrain of a cell if its chunk is loaded, else zero (open ground); a pure read for viewers and tools that never loads a chunk. Not counted in SpaceQueries.
- `func (sp *Space) GenerateTerrainAt(q, r, layer int32) core.Reference[Terrain]`: the terrain of a cell, generating its chunk if needed; simulation code only, since loading a chunk changes `Hash`. Not counted in SpaceQueries.
- `type ChunkCoordinate struct{ Layer, CQ, CR int32 }`: a chunk; it holds axial cells `(CQ*ChunkSize+col, CR*ChunkSize+row)`.
- `func (sp *Space) LoadedChunks(buf []ChunkCoordinate) []ChunkCoordinate`: appends the chunks generated so far, ordered by layer, CR, CQ; a pure read.
- `func (sp *Space) CellCenter(q, r int32) (x, y float32)`: a cell's centre in metres, honouring Orientation.
- `func (sp *Space) Center(c core.Cell) core.Point`: `CellCenter` of the cell's q, r, with Z its layer (core.Space).
- `func (sp *Space) Parts(e core.Entity, buf []shapes.Part) ([]shapes.Part, shapes.Facing)`: shapes.PartSource; if e has a Body, appends its own Hitbox (if any) then the Hitbox of each direct resource that has one and no Body, in `engine.Resources` order, and returns e's Facing (zero, meaning +X, if it has none). Nothing for an entity without a Body, so Near's bodiless part entities and a body with no hitbox are never hit. Deeper parts (a resource of a part) are positioned but not listed.
- `func (sp *Space) Extent() float32`: shapes.PartSource; the largest `shapes.Part.Extent` of any Hitbox as of the last index pass (saved by Snapshot).
- `func (sp *Space) Snapshot() ([]byte, error)`: the spatial index as of its last pass, the loaded chunk coordinates and the hitbox extent, for Save.
- `func (sp *Space) Restore(data []byte) error`: rebuilds the index from what Snapshot returned and drops chunks; needs no definitions, since Bind runs after it and regenerates the chunks loaded at Save.
- `func (sp *Space) Forget(e core.Entity)`: core.Forgetter; drops a despawned entity from the spatial index, so `Near` stops finding it within the same tick. It assumes e's components (its Position) are still readable during Forget, as the engine calls it before removing them.
- `func (sp *Space) Hash() uint64`: core.Hasher (`Engine.Space.Hash`); FNV-1a over the loaded chunks' terrain (by definition name, chunks in LoadedChunks order), the spatial index in order and the hitbox extent. Equal after Save/Resume and unaffected by viewer reads.
- `func (sp *Space) SpaceQueries() uint64`: running total of Near, CellAt, Neighbors, Distance and Visible calls (core.QueryCounter).
- `type Position struct{ /* unexported */ }`: an entity's position; Z is its layer.
- `func (p *Position) Point() core.Point`: reads the position.
- `type Body struct{ /* unexported */ }`: collision circle; template `body = { radius = 0.3 }`, or `body = { radius = 0.3, solid = true }` for a body that blocks other solid bodies (absent `solid` is false). Adding the field changed Body's saved shape, so a save made before it needs a migration to resume.
- `func (b *Body) Radius() float32`: reads the radius in metres.
- `func (b *Body) Solid() bool`: whether the body blocks, and is blocked by, other solid bodies.
- `func (b *Body) UnmarshalTOML(v any) error`: template decoding (needed because the fields are unexported); rejects unknown keys, a negative or non-numeric radius and a non-boolean solid.
- `type Hitbox struct { X, Y, Radius, HalfX, HalfY float32 }`: a part's shape relative to its owner: centre offset in the owner's frame (+X along the owner's Facing) and a circle of Radius or, when HalfX or HalfY > 0, a rectangle of those half extents turned with the owner; on a body itself the offset is from its own centre. Template `hitbox = { x = 0.2, y = 0.25, radius = 0.12 }` or `{ half_x = 0.3, half_y = 0.1 }`.
- `func (h *Hitbox) UnmarshalTOML(v any) error`: rejects unknown keys, non-finite values, negative sizes, and radius together with half extents.
- Facing component (`shapes.Facing`, template `facing = {}` or `facing = { cos = 0, sin = 1 }`): which way a body faces. The game writes it (for example `*sp.Facing.Get(s, e), _ = shapes.FacingTo(dx, dy)`); hexspace never derives it from Steer. An entity without one faces +X. It is an ordinary registered component, so the engine saves and hashes it.
- `type Steer struct { X, Y, Speed float32 }`: desired planar direction (any length, normalised by motion; zero = stand still) and speed in m/s; template `steer = { speed = 1.4 }`.
- `type Terrain struct { Solid, ConnectsLayers bool }`: `[terrain.<name>]` with `solid` and `connects_layers` keys.

Tick behaviour: motion moves every entity with Position, Body and Steer by `Speed/TicksPerSecond` m along Steer's direction, unless the new circle would overlap a solid cell on its layer, in which case it does not move that tick. A solid body also does not move that tick if its new circle would overlap another solid body's circle (radius sum, touching allowed) on its layer more than it does now: bodies that start overlapping (spawned or placed into each other) may move apart but never closer, and nothing is pushed or slid. Non-solid bodies neither block nor are blocked by bodies. Solid bodies resolve one at a time in index order (the order the last index pass met them, which Snapshot keeps), each against the others' current positions, so a body that moved earlier in the pass counts at its new place: order-dependent by design, but deterministic and the same after Save/Resume. A solid body spawned since the last index pass blocks at once but first moves the tick after. Neighbours come from a per-pass index of the solid bodies, so this allocates nothing once warm and costs nothing in a scene with no solid body beyond one pass over Position and Body. Then every part without a Body (an entity with a `resource_of` owner, such as a template child arm) takes the Position of its anchor, the first owner up its `resource_of` chain that has a Body, else the topmost owner with a Position, plus, if the part has a Hitbox, the Hitbox offset turned by the anchor's Facing (`shapes.Facing.Rotate`, so a query computes the same float32 centre); a part whose chain loops keeps its own. It reads only anchors, which this loop never moves, so the result does not depend on iteration order, and it allocates nothing. A part with a Body keeps its own position and is moved by motion like any other body. Index rebuilds the spatial hash from Position after motion's commit and recomputes Extent.

Hit location: `var q shapes.Query; hits, err = q.ArcParts(c, sp, reach, arc, hits[:0])` with `sp, _ := hexspace.From(c.Space)` (the Space is both the `core.Space` and the `shapes.PartSource`). gridspace has no Facing or parts: its entities have no components to hang them on; a grid game can implement `shapes.PartSource` itself.

## std/gridspace

A bounded square grid, laid out entirely by the game's `Config`. Cell (x, y) covers `[x, x+1)*CellSize` on X and `[y, y+1)*CellSize` on Y, so cell (0, 0)'s corner is the origin; the grid is flat and every query ignores `Point.Z` (`Center` and `At` return Z = 0). Positions are kept by the space itself, not a component: one cell per placed entity, saved by `Snapshot`, hashed by `Hash`, changed only by `Place` (at spawn) and `Move`. No systems are registered; no tick work, so nothing allocates per tick.

- `type Config struct { CellSize float32; Width, Height int32; Moves Moves; Corners Corners; Metric Metric }`: metres per cell side; cells along X and Y (`Width*Height` at most `MaxCells`); `Four` or `Eight`; the corner-cutting rule (required with `Eight`, ignored with `Four`); `Euclidean`, `Manhattan` or `Chebyshev`. No defaults.
- `func (c Config) Validate() error`: the first zero, non-finite or out-of-range field, as an error.
- `type Moves uint8`; `const Four, Eight Moves`.
- `type Corners uint8`; `const NoCutting, CutOne, CutAny Corners`: a diagonal move needs both, at least one, or neither of the two orthogonal cells beside it open (the target must always be open).
- `type Metric uint8`; `const Euclidean, Manhattan, Chebyshev Metric`: used by `Distance`, `Near` and step costs.
- `const MaxCells = 1 << 24`; `const MaxTerrains = 65535`: Bind fails with more distinct terrains.
- `func Register(r *engine.Registry, cfg Config, generate func(defs *content.Definitions, cells []core.Reference[Terrain])) error`: validates cfg, registers definitions `[terrain.<name>]`, and calls `space.Use(r.Space(), newSpace)` with a factory (each engine its own `*Space`); `generate` fills `cells[y*Width+x]` during Bind (every Load and Resume), looking terrain up in `defs`, and must depend only on the definitions; a zero `core.Reference` is open ground. Terrain is not saved.
- `func From(h *space.Host) (*Space, bool)`: the space host's gridspace instance.
- `func Cell(x, y int32) core.Cell`; `func Coordinates(c core.Cell) (x, y int32)`: pack/unpack; any int32 pair packs, inside the bounds or not.
- `type Terrain struct { Solid, Opaque bool }`: `[terrain.<name>]` with `solid` (blocks movement) and `opaque` (blocks sight), independent: glass is solid only, smoke opaque only.
- `func (sp *Space) Config() Config`.
- `func (sp *Space) Bind(b space.Binding) error`: space.Binder; keeps the content and generates the terrain. Terrain flags are read through `content.Get` at each query, so a Reload applies at once.
- `func (sp *Space) Solid(x, y int32) bool`; `func (sp *Space) Opaque(x, y int32) bool`: outside the bounds is both. `func (sp *Space) TerrainAt(x, y int32) core.Reference[Terrain]`: zero is open ground and outside. Not counted in SpaceQueries.
- `func (sp *Space) Place(e core.Entity, p core.Point)`: puts a spawning entity in the cell containing p; outside the bounds it stays unplaced. Solidity is not checked.
- `func (sp *Space) Move(e core.Entity, x, y int32) bool`: moves a placed entity to cell (x, y) at once, last among that cell's occupants; false and no move if e is unplaced or the cell is solid or outside. Adjacency is not checked.
- `func (sp *Space) Forget(e core.Entity)`: core.Forgetter; removes a despawned entity.
- `func (sp *Space) CellOf(e core.Entity) (x, y int32, ok bool)`; `func (sp *Space) At(e core.Entity) (core.Point, bool)`: e's cell, or its centre.
- `func (sp *Space) Entities(buf []core.Entity) []core.Entity`: every placed entity, cells in row-major order, arrival order within a cell (the canonical order Near, Snapshot and Hash share).
- `func (sp *Space) Center(c core.Cell) core.Point`: `((x+0.5)*CellSize, (y+0.5)*CellSize, 0)`.
- `func (sp *Space) Near(p core.Point, radius float32, buf []core.Entity) []core.Entity`: entities whose cell centre is within radius of p under the metric, in canonical order; cost is the cells in the radius's bounding box.
- `func (sp *Space) CellAt(p core.Point) core.Cell`: the cell containing p (floor of p/CellSize).
- `func (sp *Space) Neighbors(c core.Cell, buf []core.Step) []core.Step`: open cells east, south, west, north, then with `Eight` the diagonals Corners allows; cost is the metric's distance between centres (diagonal: `CellSize*sqrt 2`, `2*CellSize` or `CellSize`); none from a solid or outside cell.
- `func (sp *Space) Distance(a, b core.Point) float32`: the metric in the plane.
- `func (sp *Space) Visible(from, to core.Point) bool`: Bresenham line between the two cells, always walked from the lower (x, then y) cell so it is symmetric; an opaque cell strictly between blocks, the end cells never do (a wall is visible), a diagonal step passes between two opaque cells that only touch at a corner; false if either point is outside the bounds.
- `func (sp *Space) Snapshot() ([]byte, error)`; `func (sp *Space) Restore(data []byte) error`: every placement in canonical order, restored with each cell's order kept.
- `func (sp *Space) Hash() uint64`: core.Hasher; FNV-1a over every cell's terrain (by definition name) and the placements in canonical order.
- `func (sp *Space) SpaceQueries() uint64`: core.QueryCounter (Near, CellAt, Neighbors, Distance, Visible).

## Space hashes

Both `Hash` implementations are debug-grade (they allocate; `Engine.Space.Hash` is not for every tick): `core.Entity` has no cheap integer form, so entities are hashed through `Entity.String()`.

## std/shapes

Works over any `core.Space`, using `Near` and `At`; with no space, or an agent the space has not placed, the agent queries return buf unchanged. Results follow the result-buffer rule. The geometry is pure: float32 in and out, float64 inside, no atan2, no allocation, no globals, errors rather than panics; every sum of products converts each product to float64 so no platform may fuse it into an FMA.

- `func Arc(c *rules.Context, reach, arc float32, buf []core.Entity) []core.Entity`: entities other than `c.Agent` within `reach` of the agent (via `Space.Near`) whose planar direction from the agent is within `arc` degrees centred on the direction to `c.Intent.Aim`; an entity at the agent's own planar point counts as inside; returns buf unchanged if the aim equals the agent's position. (Unchanged.)
- `func Circle(c *rules.Context, radius float32, buf []core.Entity) []core.Entity`: entities other than `c.Agent` within `radius` of the agent. (Unchanged.)
- `type Facing struct { Cos, Sin float32 }` (toml `cos`, `sin`): a direction as cos/sin of its angle from +X; the zero Facing faces +X and any other is normalised where used.
- `func FacingTo(x, y float32) (Facing, bool)`: the unit facing along (x, y); false for a zero or non-finite direction.
- `func (f Facing) Rotate(x, y float32) (float32, float32)`: turns a vector from the facing's frame (+X ahead) into the plane's.
- `type Sector struct{ /* unexported */ }`: a closed circular sector; build once per swing and reuse.
- `func NewSector(apex core.Point, aimX, aimY, reach, arc float32) (Sector, error)`: aim is a direction of any non-zero length; arc in degrees, 360 or more is a disc, 0 is a segment, over 180 is a reflex sector; reach 0 is the apex point. Error for a non-finite apex, a zero or non-finite aim, or a negative or non-finite reach or arc. The apex's Z is used only for Near.
- `func (s *Sector) Apex() core.Point`; `func (s *Sector) Reach() float32`.
- `func (s *Sector) HitsCircle(cx, cy, r float32) bool`: closed sector vs closed circle; false for a negative or NaN radius.
- `func (s *Sector) HitsRectangle(cx, cy, hx, hy float32, f Facing) bool`: closed sector vs the closed rectangle centred on (cx, cy) with half extents hx along f and hy across it; exact (corner-in-sector, apex-in-rectangle, side-vs-radius and side-vs-arc tests), checked against a brute-force sampled grid.
- `func CircleHitsCircle(ax, ay, ar, bx, by, br float32) bool`; `func CircleHitsRectangle(cx, cy, r, rx, ry, hx, hy float32, f Facing) bool`.
- `type Part struct { Entity core.Entity; X, Y, Radius, HalfX, HalfY float32 }`: one hittable piece of a body: its entity, its centre's offset from the body's centre in the body's frame, and a circle of Radius or, when HalfX or HalfY > 0, a rectangle turned with the body.
- `func (p Part) IsRectangle() bool`; `func (p Part) Extent() float32`: offset length plus radius (or half diagonal).
- `type Hit struct{ Entity, Part core.Entity }`: the body Near found and the part struck.
- `type PartSource interface { Parts(e core.Entity, buf []Part) ([]Part, Facing); Extent() float32 }`: supplies a body's parts in a fixed order and its facing (none for a non-body), and a bound on every part's Extent. `*hexspace.Space` implements it.
- `type Query struct{ /* unexported */ }`: the reusable buffers the part queries need, so they allocate nothing once warm; the zero value is ready; keep one per caller.
- `func (q *Query) SectorParts(sp core.Space, src PartSource, s *Sector, skip core.Entity, buf []Hit) []Hit`: walks `sp.Near(apex, reach + src.Extent())` (rounded up one ulp), skips `skip`, and appends a Hit for each part the sector touches: bodies in Near order, each body's parts in src's order. A part's centre is `sp.At(body)` plus its offset turned by the body's facing (`Facing.Rotate`); a rectangle also turns with it. The test is planar.
- `func (q *Query) ArcParts(c *rules.Context, src PartSource, reach, arc float32, buf []Hit) ([]Hit, error)`: SectorParts for the agent's swing, at the agent's position, aimed at `c.Intent.Aim`, skipping the agent; buf unchanged (nil error) with no space, an unplaced agent or an aim at the agent's own planar point; the NewSector error for a bad reach or arc.

## std/modifiers

- `func Register(r *engine.Registry) (Modifiers, error)`: registers definitions `[quantity.<name>]` and the template key `modifier`.
- `type Modifiers struct{ /* unexported */ }`: the handle for attached modifiers.
- `func (m Modifiers) Apply(w *world.World, q core.Reference[Quantity], base float32, entities []core.Entity) float32`: pure; passes base through every modifier for q on the given entities: all `add`, then all `mul`, then all `clamp`; within a stage higher `priority` first, ties in the order of `entities`, then in attachment order. Does not allocate.
- `type Quantity struct{}`: a named derived value; declared in data as an empty `[quantity.<name>]` section and looked up with `content.Lookup[modifiers.Quantity]`.

Data schema, one entry per `[[template.<name>.modifier]]`: `quantity` (required name), `op` = `"add"` | `"mul"` | `"clamp"`, `value` (required for add/mul, forbidden for clamp), `min` / `max` (clamp only, at least one), `priority` (int16, default 0). Unknown keys are load errors.
