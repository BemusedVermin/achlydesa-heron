# physics exported API

Module `github.com/BemusedVermin/achlydesa-heron/physics`. Package `physics` (the root) holds `Config` and `World`; `physics/geometry` the shapes and maths, `physics/broadphase` the grid and point index, `physics/movement` the swept circle and plane solver. Imports go root → broadphase, movement → geometry; the module imports only the Go standard library and knows no engine. A space module composes it: std/hexspace feeds it its bodies each pass and its solid cells as a `StaticSource`, and keeps Position, Snapshot and Hash itself. Borrowed routines (Box2D v3, MIT) are listed in [NOTICE](NOTICE). Determinism, "zero allocations" and "no panics" are defined in the package doc (`doc.go`).

## Config (`physics`)

- `type Config struct { BucketSize float64; SlideIterations int; SlideOnStatic bool; SkinWidth float64; SolverIterations int; SolverTolerance, MaxDistance float64; Capacity Capacity }`: broadphase bucket width; slides per move (0 to `MaxSlideIterations` = 16, 0 stops at first contact); whether moves slide along static colliders (false stops dead at them); the gap a move keeps (must exceed the consumer's storage rounding); plane-solver passes (1 to 100) and early-out tolerance; the longest move, ray or sight line. The zero Config is invalid.
- `type Capacity struct { Bodies, Candidates, Planes, Results int }`: initial buffer sizes (0 to `broadphase.MaxCapacity` = 1<<24). A buffer that outgrows its hint grows once and counts a growth.
- `func DefaultConfig() Config`: 2 m buckets, 4 slides, slide on static, 0.1 mm skin, 20 passes, 1e-6 tolerance, 4096 m, capacity 1024 bodies / 256 candidates / 32 planes / 1024 results.
- `func (c Config) Validate() error`.

## Shapes and colliders (`geometry`)

- `type Vector struct{ X, Y float64 }`; `type Point struct{ X, Y, Z float32 }` (the position currency of the space modules); `func (p Point) Planar() Vector`; `func (p Point) Level() int32`; `func LevelOf(z float32) int32`.
- `type ShapeKind uint8`; `KindCircle`, `KindBox`, `KindPolygon` (zero is no shape: touches nothing).
- `func NewCircle(radius float64) (Shape, error)`; `func NewBox(halfX, halfY float64) (Shape, error)`; `func NewPolygon(vertices []Vector) (*Polygon, error)` (convex, counter-clockwise, 3 to `MaxPolygonVertices` = 8); `func NewPolygonShape(p *Polygon) (Shape, error)`.
- `func (s Shape) Kind() ShapeKind`; `Radius() float64`; `HalfExtents() (float64, float64)`; `Extent() float64`.
- `type Layers uint32`: collision layers the consumer names.
- `type Collider struct { Position Vector; Facing Facing; Shape Shape; Level int32; Layers Layers; Key uint64 }`: a body, hitbox or terrain cell alike; Key orders colliders canonically.
- `type StaticSource interface { Static(level int32, minimum, maximum Vector, buf []Collider) []Collider }` (in `physics`): static colliders (terrain) supplied on demand.

## World: moves and queries (`physics`)

- `func NewWorld(config Config, static StaticSource) (*World, error)`; `Config() Config`; `Growths() uint64`.
- `func (w *World) Reset()`; `Add(c Collider) int32`; `Build()`; `Len() int`; `Body(i int32) (Collider, bool)`; `SetPosition(i int32, p Vector)`: rebuild per pass; positions may change after Build (the broadphase widens by how far bodies moved).
- `func (w *World) Sweep(c *Collider, skip int32, delta Vector, mask Layers) Vector`: moves circle c by up to delta (move-and-slide, Box2D plane solver), returns how far it went.
- `func (w *World) MoveBody(i int32, delta Vector, mask Layers) Vector`: Sweep for body i.
- `func (w *World) OverlapCircle(level int32, centre Vector, radius float64, mask Layers, skip int32) bool`: open overlap (touching is not).
- `func (w *World) QueryCircle(level int32, centre Vector, radius float64, mask Layers, buf []int32) []int32`; `QuerySector(level int32, s *Sector, mask Layers, buf []int32) []int32`: bodies touched, index order.
- `type RayHit struct { Fraction float64; Normal Vector; Body int32; Key uint64 }`; `func (w *World) Raycast(level int32, from, to Vector, mask Layers) (RayHit, bool)`: first entry; Body -1 for static.
- `func (w *World) Visible(level int32, from, to Vector, mask Layers) bool`: no collider's inside crossed, ignoring those holding either end.

## Index: neighbour queries (`broadphase`)

- `func NewIndex(bucketSize, levelSpacing float64, points, results int) (*Index, error)` (pass a Config's `BucketSize`, `Capacity.Bodies`, `Capacity.Results`); `const MaxCapacity`; `Reset()`; `Add(p Point) int32`; `Build()`; `Len() int`; `Point(i int32) Point`; `Alive(i int32) bool`; `Forget(i int32)`; `Growths() uint64`.
- `func (ix *Index) Near(p Point, radius float32, buf []int32) []int32`: live entries within radius (3D, levels `levelSpacing` apart), entry order.
- `func (ix *Index) Bucket(p Point, buf []int32) []int32`: live entries sharing p's bucket (every entry added at exactly p).
- `func (ix *Index) Distance(a, b Point) float32`; `func (ix *Index) Hash(h uint64) uint64`: FNV-1a over live points in order; `const HashOffset`; `func HashUint(h, v uint64) uint64`.

## Geometry and motion helpers (`geometry`)

- `func (a Vector) Add(b Vector) Vector`; `Subtract`; `Scale(s float64)`; `AddScaled(s float64, b Vector)`; `Dot(b Vector) float64`; `Cross(b Vector) float64`; `Length() float64`; `Normalize() (Vector, float64, bool)`; `Finite() bool`; `func Finite(v float64) bool`: products rounded to float64 (no FMA).
- `func (c *Collider) Valid() bool`; `Outline(vertices, normals *[MaxPolygonVertices]Vector) int`: world-space polygon of a box or polygon.
- `func RayCircle(origin, translation, centre Vector, radius float64) (float64, Vector, bool)`; `func CastRay(from, d Vector, c *Collider) (float64, Vector, bool)`; `func Crosses(from, d Vector, c *Collider) bool`; `func Separation(centre Vector, radius float64, c *Collider, fallback Vector) (float64, Vector, bool)`; `func Contains(c *Collider, p Vector) bool`: contact maths (Box2D ports).

- `type Facing struct { Cos, Sin float32 }` (toml `cos`, `sin`; zero faces +X); `func FacingTo(x, y float32) (Facing, bool)`; `func (f Facing) Rotate(x, y float32) (float32, float32)`.
- `func Follow(anchor Point, facing Facing, x, y float32) Point`: a part's position from its anchor.
- `func Step(headingX, headingY, speed, ticksPerSecond float32) (Vector, bool)`: one tick's displacement.
- `type Sector`; `func NewSector(apex Point, aimX, aimY, reach, arc float32) (Sector, error)`; `Apex() Point`; `Reach() float32`; `Hits(c *Collider) bool`; `HitsCircle(cx, cy, r float32) bool`; `HitsRectangle(cx, cy, hx, hy float32, f Facing) bool`; `func CircleHitsCircle(...)`; `func CircleHitsRectangle(...)`: as std/shapes had them.

## Broadphase grid (`broadphase`)

- `type Grid struct { Keys []uint64 }`; `func NewGrid(bucketSize float64, entries int) Grid`; `Cell(v float64) int32`; `KeyAt(x, y float64, level int32) uint64`; `Build(growths *uint64)`; `Entries(key uint64) []int32`; `func CellKey(gx, gy, level int32) uint64`; `func Fit[T any](growths *uint64, s []T, n int) []T`; `func Push[T any](growths *uint64, s []T, v T) []T`.

## Movement (`movement`)

- `type Plane struct { Normal Vector; Offset float64 }`; `func SolvePlanes(target Vector, planes []Plane, iterations int, tolerance float64) Vector`: Box2D's plane solver.
- `func Cast(origin, translation Vector, radius float64, c *Collider) (float64, Vector, bool)`: when a moving circle first touches c; overlaps may separate, never deepen.
