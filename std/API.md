# std exported API

Every exported identifier in the std module, one line each. Module `github.com/BemusedVermin/achlydesa-heron/std`; each package imports only `engine`.

## Spaces are per engine

`engine.UseSpace` takes a factory, so every `Load` and `Resume` builds the engine its own space instance (Resume then calls `Restore`, then `Bind`). Each space package's `Register` therefore returns only registry-wide things (component tables, Config), and the instance is reached through the engine: `hexspace.From(s)` / `gridspace.From(s)`, a type assertion on `s.Space()`. Never keep an instance across engines; look it up from the engine you are given (in a policy, `c.Engine`). Two engines from one Registry are independent.

**For render painters:** read the space from the `*engine.Engine` passed to each call (`s.Space()` asserted to the painter's own interface, or `hexspace.From(s)` / `gridspace.From(s)`), never from a value captured at setup; component tables (`hexspace.Handles`) are registry-wide and may be kept. A hexspace painter needs `Config()`, `LoadedChunks`, `TerrainAt`, `CellCenter` (`Center(Cell)` is also available), all pure reads that never load a chunk or change `SpaceHash`, so a viewer cannot alter the simulation (an unloaded chunk reads as the zero terrain) and, for sprites, `Handles.Position` / `Handles.Body` (also promoted on `*Space`). A gridspace painter needs `Config()` (CellSize, Width, Height), `TerrainAt(x, y)`, and `Entities(buf)` with `At(e)` or `CellOf(e)` for what stands where; cell (x, y) covers `[x, x+1)*CellSize` by `[y, y+1)*CellSize`, so the grid's origin is its corner.

## std/hexspace

Axial hex cells on depth layers, laid out entirely by the game's `Config`: nothing about size, spacing, chunking, orientation or tick rate is built in. Axial `q` runs along X and `r` down the rows (Y) for `PointyTop`; `FlatTop` mirrors that across X = Y. Cell (0, 0) is centred on the origin. `Point.X`/`Point.Y` are metres in the plane; `Point.Z` is the layer index (Place rounds it to an integer); a higher layer index is up.

- `type Config struct { CellSize, LayerSpacing float32; ChunkSize int32; Orientation Orientation; TicksPerSecond float32 }`: metres between neighbouring cell centres (flat-to-flat), metres between layers, cells per chunk side (1 to `MaxChunkSize`), `PointyTop` or `FlatTop`, and the game's tick rate (turns `Steer.Speed` into metres per tick). Every field is required; there are no defaults.
- `func (c Config) Validate() error`: the first zero, non-finite or out-of-range field, as an error.
- `type Orientation uint8`; `const PointyTop, FlatTop Orientation`: the zero Orientation is invalid.
- `const MaxChunkSize = 4096`: bounds one chunk's memory (2 bytes a cell) at 32 MiB.
- `const MinCoord, MaxCoord = -1<<23, 1<<23-1`; `const MinLayer, MaxLayer = -32768, 32767`: the range an `engine.Cell` can hold (q and r in 24 bits each, layer in 16); `CellAt` and `Neighbors` outside it alias onto other cells.
- `const MaxTerrains = 65535`: distinct terrain references the space keeps apart; a cell with a further one reads as open ground.
- `func Register(r *engine.Registry, cfg Config, generate func(s *engine.Engine, layer, cq, cr int32, cells []engine.Ref[Terrain])) (Handles, error)`: validates cfg, registers components `position`, `body`, `steer`, definitions `[terrain.<name>]`, systems `hexspace.motion` then `hexspace.index` (both after `engine.Begin`, each finding the engine's instance with `From`), and calls `engine.UseSpace` with a factory, so each engine gets its own `*Space`; `generate` (shared by every engine) fills one chunk for engine `s`, looking terrain up in it; `cells[row*ChunkSize+col]` is axial cell `(cq*ChunkSize+col, cr*ChunkSize+row)`; it must depend only on its arguments and the definitions (chunks loaded at Save regenerate in Bind after Resume, others when the simulation first touches them); a zero Ref is open ground.
- `type Handles struct { Position engine.Table[Position]; Body engine.Table[Body]; Steer engine.Table[Steer] }` (+ the Config): the registry-wide component tables, the same for every engine. Position and Body are read-only to other packages (read methods only, never Add/Remove); Steer is an input component others write directly.
- `func (h Handles) Config() Config`: the layout it was registered with, for viewers.
- `func From(s *engine.Engine) (*Space, bool)`: the engine's hexspace instance; false if its space is not one (or s is nil).
- `func Cell(q, r, layer int32) (engine.Cell, error)`: packs a cell; an error outside the ranges above.
- `func Coords(c engine.Cell) (q, r, layer int32)`: unpacks a cell.
- `type Space struct { Handles }` (+ unexported fields): one engine's space instance; embeds Handles, so `sp.Position` and `sp.Config()` work.
- `func (sp *Space) Bind(s *engine.Engine) error`: engine.Binder; keeps the engine, reads terrain definitions and, after Resume, regenerates the chunks loaded at Save, so terrain and placement work from the end of Load or Resume. Terrain changed by Reload applies from the next tick's motion.
- `func (sp *Space) Place(e engine.Entity, p engine.Point)`: sets e's Position (adding it if missing) within the commit that spawns e; Z is rounded to a layer.
- `func (sp *Space) At(e engine.Entity) (engine.Point, bool)`: e's current Position; false if it has none.
- `func (sp *Space) Near(p engine.Point, radius float32, buf []engine.Entity) []engine.Entity`: entities whose indexed position (as of the last index pass) is within `radius` (3D metres, layers `LayerSpacing` apart) of p.
- `func (sp *Space) CellAt(p engine.Point) engine.Cell`: the cell containing p.
- `func (sp *Space) Neighbors(c engine.Cell, buf []engine.Step) []engine.Step`: open adjacent cells on c's layer (cost `CellSize`), plus open cells directly above and below if c's terrain connects layers (cost `LayerSpacing`); none from a solid cell.
- `func (sp *Space) Distance(a, b engine.Point) float32`: 3D distance in metres, Z scaled by `LayerSpacing`.
- `func (sp *Space) Visible(from, to engine.Point) bool`: same layer and no solid cell strictly between the two points' cells.
- `func (sp *Space) TerrainAt(q, r, layer int32) engine.Ref[Terrain]`: the terrain of a cell if its chunk is loaded, else zero (open ground); a pure read for viewers and tools that never loads a chunk. Not counted in SpaceQueries.
- `func (sp *Space) GenerateTerrainAt(q, r, layer int32) engine.Ref[Terrain]`: the terrain of a cell, generating its chunk if needed; simulation code only, since loading a chunk changes `Hash`. Not counted in SpaceQueries.
- `type ChunkCoord struct{ Layer, CQ, CR int32 }`: a chunk; it holds axial cells `(CQ*ChunkSize+col, CR*ChunkSize+row)`.
- `func (sp *Space) LoadedChunks(buf []ChunkCoord) []ChunkCoord`: appends the chunks generated so far, ordered by layer, CR, CQ; a pure read.
- `func (sp *Space) CellCenter(q, r int32) (x, y float32)`: a cell's centre in metres, honouring Orientation.
- `func (sp *Space) Center(c engine.Cell) engine.Point`: `CellCenter` of the cell's q, r, with Z its layer (engine.Space).
- `func (sp *Space) Snapshot() ([]byte, error)`: the spatial index as of its last pass and the loaded chunk coordinates, for Save.
- `func (sp *Space) Restore(data []byte) error`: rebuilds the index from what Snapshot returned and drops chunks; needs no definitions, since Bind runs after it and regenerates the chunks loaded at Save.
- `func (sp *Space) Forget(e engine.Entity)`: engine.Forgetter; drops a despawned entity from the spatial index, so `Near` stops finding it within the same tick. It assumes e's components (its Position) are still readable during Forget, as the engine calls it before removing them.
- `func (sp *Space) Hash() uint64`: engine.Hasher (`Engine.SpaceHash`); FNV-1a over the loaded chunks' terrain (by definition name, chunks in LoadedChunks order) and the spatial index in order. Equal after Save/Resume and unaffected by viewer reads.
- `func (sp *Space) SpaceQueries() uint64`: running total of Near, CellAt, Neighbors, Distance and Visible calls (engine.QueryCounter).
- `type Position struct{ /* unexported */ }`: an entity's position; Z is its layer.
- `func (p *Position) Point() engine.Point`: reads the position.
- `type Body struct{ /* unexported */ }`: collision circle; template `body = { radius = 0.3 }`.
- `func (b *Body) Radius() float32`: reads the radius in metres.
- `func (b *Body) UnmarshalTOML(v any) error`: template decoding (needed because the field is unexported).
- `type Steer struct { X, Y, Speed float32 }`: desired planar direction (any length, normalised by motion; zero = stand still) and speed in m/s; template `steer = { speed = 1.4 }`.
- `type Terrain struct { Solid, ConnectsLayers bool }`: `[terrain.<name>]` with `solid` and `connects_layers` keys.

Tick behaviour: motion moves every entity with Position, Body and Steer by `Speed/TicksPerSecond` m along Steer's direction, unless the new circle would overlap a solid cell on its layer, in which case it does not move that tick. Then every part without a Body (an entity with a `resource_of` owner, such as a template child arm) takes the Position of the first owner up its `resource_of` chain that has a Body, else of the topmost owner with a Position; a part whose chain loops keeps its own. A part with a Body keeps its own position and is moved by motion like any other body. Index rebuilds the spatial hash from Position after motion's commit.

## std/gridspace

A bounded square grid, laid out entirely by the game's `Config`. Cell (x, y) covers `[x, x+1)*CellSize` on X and `[y, y+1)*CellSize` on Y, so cell (0, 0)'s corner is the origin; the grid is flat and every query ignores `Point.Z` (`Center` and `At` return Z = 0). Positions are kept by the space itself, not a component: one cell per placed entity, saved by `Snapshot`, hashed by `Hash`, changed only by `Place` (at spawn) and `Move`. No systems are registered; no tick work, so nothing allocates per tick.

- `type Config struct { CellSize float32; Width, Height int32; Moves Moves; Corners Corners; Metric Metric }`: metres per cell side; cells along X and Y (`Width*Height` at most `MaxCells`); `Four` or `Eight`; the corner-cutting rule (required with `Eight`, ignored with `Four`); `Euclidean`, `Manhattan` or `Chebyshev`. No defaults.
- `func (c Config) Validate() error`: the first zero, non-finite or out-of-range field, as an error.
- `type Moves uint8`; `const Four, Eight Moves`.
- `type Corners uint8`; `const NoCutting, CutOne, CutAny Corners`: a diagonal move needs both, at least one, or neither of the two orthogonal cells beside it open (the target must always be open).
- `type Metric uint8`; `const Euclidean, Manhattan, Chebyshev Metric`: used by `Distance`, `Near` and step costs.
- `const MaxCells = 1 << 24`; `const MaxTerrains = 65535`: Bind fails with more distinct terrains.
- `func Register(r *engine.Registry, cfg Config, generate func(s *engine.Engine, cells []engine.Ref[Terrain])) error`: validates cfg, registers definitions `[terrain.<name>]`, and calls `engine.UseSpace` with a factory (each engine its own `*Space`); `generate` fills `cells[y*Width+x]` during Bind (every Load and Resume), looking terrain up in `s`, and must depend only on the definitions; a zero Ref is open ground. Terrain is not saved.
- `func From(s *engine.Engine) (*Space, bool)`: the engine's gridspace instance.
- `func Cell(x, y int32) engine.Cell`; `func Coords(c engine.Cell) (x, y int32)`: pack/unpack; any int32 pair packs, inside the bounds or not.
- `type Terrain struct { Solid, Opaque bool }`: `[terrain.<name>]` with `solid` (blocks movement) and `opaque` (blocks sight), independent: glass is solid only, smoke opaque only.
- `func (sp *Space) Config() Config`.
- `func (sp *Space) Bind(s *engine.Engine) error`: engine.Binder; keeps the engine and generates the terrain. Terrain flags are read through `engine.Def` at each query, so a Reload applies at once.
- `func (sp *Space) Solid(x, y int32) bool`; `func (sp *Space) Opaque(x, y int32) bool`: outside the bounds is both. `func (sp *Space) TerrainAt(x, y int32) engine.Ref[Terrain]`: zero is open ground and outside. Not counted in SpaceQueries.
- `func (sp *Space) Place(e engine.Entity, p engine.Point)`: puts a spawning entity in the cell containing p; outside the bounds it stays unplaced. Solidity is not checked.
- `func (sp *Space) Move(e engine.Entity, x, y int32) bool`: moves a placed entity to cell (x, y) at once, last among that cell's occupants; false and no move if e is unplaced or the cell is solid or outside. Adjacency is not checked.
- `func (sp *Space) Forget(e engine.Entity)`: engine.Forgetter; removes a despawned entity.
- `func (sp *Space) CellOf(e engine.Entity) (x, y int32, ok bool)`; `func (sp *Space) At(e engine.Entity) (engine.Point, bool)`: e's cell, or its centre.
- `func (sp *Space) Entities(buf []engine.Entity) []engine.Entity`: every placed entity, cells in row-major order, arrival order within a cell (the canonical order Near, Snapshot and Hash share).
- `func (sp *Space) Center(c engine.Cell) engine.Point`: `((x+0.5)*CellSize, (y+0.5)*CellSize, 0)`.
- `func (sp *Space) Near(p engine.Point, radius float32, buf []engine.Entity) []engine.Entity`: entities whose cell centre is within radius of p under the metric, in canonical order; cost is the cells in the radius's bounding box.
- `func (sp *Space) CellAt(p engine.Point) engine.Cell`: the cell containing p (floor of p/CellSize).
- `func (sp *Space) Neighbors(c engine.Cell, buf []engine.Step) []engine.Step`: open cells east, south, west, north, then with `Eight` the diagonals Corners allows; cost is the metric's distance between centres (diagonal: `CellSize*sqrt 2`, `2*CellSize` or `CellSize`); none from a solid or outside cell.
- `func (sp *Space) Distance(a, b engine.Point) float32`: the metric in the plane.
- `func (sp *Space) Visible(from, to engine.Point) bool`: Bresenham line between the two cells, always walked from the lower (x, then y) cell so it is symmetric; an opaque cell strictly between blocks, the end cells never do (a wall is visible), a diagonal step passes between two opaque cells that only touch at a corner; false if either point is outside the bounds.
- `func (sp *Space) Snapshot() ([]byte, error)`; `func (sp *Space) Restore(data []byte) error`: every placement in canonical order, restored with each cell's order kept.
- `func (sp *Space) Hash() uint64`: engine.Hasher; FNV-1a over every cell's terrain (by definition name) and the placements in canonical order.
- `func (sp *Space) SpaceQueries() uint64`: engine.QueryCounter (Near, CellAt, Neighbors, Distance, Visible).

## Space hashes

Both `Hash` implementations are debug-grade (they allocate; `Engine.SpaceHash` is not for every tick): `engine.Entity` has no cheap integer form, so entities are hashed through `Entity.String()`.

## std/shapes

Works over any `engine.Space`, using `Near` and `At`; with no space, or an agent the space has not placed, both functions return buf unchanged. Results follow the result-buffer rule.

- `func Arc(c *engine.Ctx, reach, arc float32, buf []engine.Entity) []engine.Entity`: entities other than `c.Agent` within `reach` of the agent (via `Space.Near`) whose planar direction from the agent is within `arc` degrees centred on the direction to `c.Intent.Aim`; an entity at the agent's own planar point counts as inside; returns buf unchanged if the aim equals the agent's position.
- `func Circle(c *engine.Ctx, radius float32, buf []engine.Entity) []engine.Entity`: entities other than `c.Agent` within `radius` of the agent.

## std/modifiers

- `func Register(r *engine.Registry) (Modifiers, error)`: registers definitions `[quantity.<name>]` and the template key `modifier`.
- `type Modifiers struct{ /* unexported */ }`: the handle for attached modifiers.
- `func (m Modifiers) Apply(s *engine.Engine, q engine.Ref[Quantity], base float32, entities []engine.Entity) float32`: pure; passes base through every modifier for q on the given entities: all `add`, then all `mul`, then all `clamp`; within a stage higher `priority` first, ties in the order of `entities`, then in attachment order. Does not allocate.
- `type Quantity struct{}`: a named derived value; declared in data as an empty `[quantity.<name>]` section and looked up with `engine.Lookup[modifiers.Quantity]`.

Data schema, one entry per `[[template.<name>.modifier]]`: `quantity` (required name), `op` = `"add"` | `"mul"` | `"clamp"`, `value` (required for add/mul, forbidden for clamp), `min` / `max` (clamp only, at least one), `priority` (int16, default 0). Unknown keys are load errors.
