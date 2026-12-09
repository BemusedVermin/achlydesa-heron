// Package gridspace is a bounded square-grid space laid out by a game's Config: terrain from a generator, 4- or 8-way moves, a configurable metric, Bresenham line of sight, and cell positions it keeps itself.
package gridspace

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"

	"github.com/BemusedVermin/achlydesa-heron/engine"
	"github.com/BemusedVermin/achlydesa-heron/engine/content"
	"github.com/BemusedVermin/achlydesa-heron/engine/core"
	"github.com/BemusedVermin/achlydesa-heron/engine/module"
	"github.com/BemusedVermin/achlydesa-heron/physics/geometry"
)

// Terrain is a terrain type decoded from a [terrain.<name>] section; solid blocks movement and opaque blocks sight, independently.
type Terrain struct {
	Solid  bool `toml:"solid"`
	Opaque bool `toml:"opaque"`
}

// MaxTerrains is how many distinct terrain references one grid holds; Bind fails beyond it.
const MaxTerrains = math.MaxUint16

// Space is one engine's square-grid space instance; each engine gets its own from Load or Resume, reached with From.
type Space struct {
	config   Config
	generate func(defs *content.Definitions, cells []core.Reference[Terrain])
	content  *content.Definitions
	terrain  []uint16 // palette index per cell, row-major
	palette  []core.Reference[Terrain]
	ortho    float32 // step costs under the metric
	diag     float32
	head     []int32 // per cell: its first occupant's slot, -1 if none; occupants form a ring in arrival order
	slots    map[core.Entity]int32
	entities []core.Entity
	cellOf   []int32
	next     []int32 // a free slot's next is the next free slot
	prev     []int32
	free     int32
	queries  uint64
}

// Register validates config, registers the [terrain.<name>] definitions and makes every engine Load or Resume builds get its own Space; generate fills cells[y*Width+x] from the engine's definitions during Bind (each Load and Resume), so it must depend only on them; a zero Ref is open ground.
func Register(r *engine.Registry, config Config, generate func(defs *content.Definitions, cells []core.Reference[Terrain])) error {
	if err := config.Validate(); err != nil {
		return err
	}
	if generate == nil {
		return errors.New("gridspace: a terrain generator is required")
	}
	if _, err := content.Register[Terrain](r.Content(), "terrain"); err != nil {
		return err
	}
	return module.Register(r.Modules(), "gridspace", func() *Space { return newSpace(config, generate) })
}

func newSpace(config Config, generate func(*content.Definitions, []core.Reference[Terrain])) *Space {
	n := int(config.Width) * int(config.Height)
	cs := float64(config.CellSize)
	sp := &Space{
		config: config, generate: generate,
		terrain: make([]uint16, n), palette: []core.Reference[Terrain]{{}},
		ortho: float32(cs), diag: float32(config.distance(cs, cs)),
		head: make([]int32, n), slots: map[core.Entity]int32{},
	}
	sp.clearPlacements()
	return sp
}

// From returns the engine's gridspace instance from its modules; false if gridspace is not registered.
func From(h *module.Host) (*Space, bool) {
	return module.Find[*Space](h)
}

// Config returns the layout the space was registered with.
func (sp *Space) Config() Config { return sp.config }

// Configuration returns the Config as JSON, so Resume refuses a save made under another layout (module.Configured).
func (sp *Space) Configuration() ([]byte, error) { return json.Marshal(sp.config) }

// Bind keeps the content, adopts the entities a restored snapshot held into the world and generates the terrain from its definitions (module.Binder).
func (sp *Space) Bind(b module.Binding) error {
	if b.Content == nil {
		return errors.New("gridspace: Bind needs the content")
	}
	sp.content = b.Content
	if b.World != nil {
		for i, e := range sp.entities {
			if adopted := b.World.Adopt(e); adopted != e { // Restore decoded them with no world
				delete(sp.slots, e)
				sp.entities[i], sp.slots[adopted] = adopted, int32(i)
			}
		}
	}
	cells := make([]core.Reference[Terrain], len(sp.terrain))
	sp.generate(b.Content, cells)
	sp.palette = sp.palette[:1]
	var prev core.Reference[Terrain]
	var idx uint16
	for i, ref := range cells {
		if i == 0 || ref != prev {
			k := 0
			for k < len(sp.palette) && sp.palette[k] != ref {
				k++
			}
			if k == len(sp.palette) {
				if k > MaxTerrains {
					return fmt.Errorf("gridspace: more than %d distinct terrains", MaxTerrains)
				}
				sp.palette = append(sp.palette, ref)
			}
			idx, prev = uint16(k), ref
		}
		sp.terrain[i] = idx
	}
	return nil
}

func (sp *Space) index(x, y int32) (int32, bool) {
	if x < 0 || y < 0 || x >= sp.config.Width || y >= sp.config.Height {
		return 0, false
	}
	return y*sp.config.Width + x, true
}

func (sp *Space) def(i int32) *Terrain {
	if sp.content == nil {
		return nil
	}
	return content.Get(sp.content, sp.palette[sp.terrain[i]])
}

// Solid reports whether cell (x, y) blocks movement; outside the bounds is solid. Not counted as a query.
func (sp *Space) Solid(x, y int32) bool {
	i, ok := sp.index(x, y)
	if !ok {
		return true
	}
	t := sp.def(i)
	return t != nil && t.Solid
}

// Opaque reports whether cell (x, y) blocks sight; outside the bounds is opaque. Not counted as a query.
func (sp *Space) Opaque(x, y int32) bool {
	i, ok := sp.index(x, y)
	if !ok {
		return true
	}
	t := sp.def(i)
	return t != nil && t.Opaque
}

// TerrainAt returns the terrain of cell (x, y); zero is open ground, and outside the bounds. For viewers and tools; not counted as a query.
func (sp *Space) TerrainAt(x, y int32) core.Reference[Terrain] {
	i, ok := sp.index(x, y)
	if !ok {
		return core.Reference[Terrain]{}
	}
	return sp.palette[sp.terrain[i]]
}

// Center returns the point a cell is centred on; Z is 0.
func (sp *Space) Center(c Cell) geometry.Point {
	x, y := Coordinates(c)
	cs := float64(sp.config.CellSize)
	return geometry.Point{X: float32((float64(x) + 0.5) * cs), Y: float32((float64(y) + 0.5) * cs)}
}

func (sp *Space) cellAt(p geometry.Point) (x, y int32) {
	return cellCoordinate(p.X, sp.config.CellSize), cellCoordinate(p.Y, sp.config.CellSize)
}

func (sp *Space) clearPlacements() {
	for i := range sp.head {
		sp.head[i] = -1
	}
	clear(sp.slots)
	sp.entities, sp.cellOf, sp.next, sp.prev = sp.entities[:0], sp.cellOf[:0], sp.next[:0], sp.prev[:0]
	sp.free = -1
}

// link appends slot i to cell c's ring.
func (sp *Space) link(i, c int32) {
	sp.cellOf[i] = c
	h := sp.head[c]
	if h < 0 {
		sp.head[c], sp.next[i], sp.prev[i] = i, i, i
		return
	}
	t := sp.prev[h]
	sp.next[t], sp.prev[i], sp.next[i], sp.prev[h] = i, t, h, i
}

func (sp *Space) unlink(i int32) {
	c := sp.cellOf[i]
	if sp.next[i] == i {
		sp.head[c] = -1
		return
	}
	n, p := sp.next[i], sp.prev[i]
	sp.next[p], sp.prev[n] = n, p
	if sp.head[c] == i {
		sp.head[c] = n
	}
}

// put places e in cell c, last among its occupants.
func (sp *Space) put(e core.Entity, c int32) {
	if i, ok := sp.slots[e]; ok {
		if sp.cellOf[i] != c {
			sp.unlink(i)
			sp.link(i, c)
		}
		return
	}
	i := sp.free
	if i >= 0 {
		sp.free = sp.next[i]
		sp.entities[i] = e
	} else {
		i = int32(len(sp.entities))
		sp.entities, sp.cellOf, sp.next, sp.prev = append(sp.entities, e), append(sp.cellOf, 0), append(sp.next, 0), append(sp.prev, 0)
	}
	sp.slots[e] = i
	sp.link(i, c)
}

// occupants appends cell c's occupants in arrival order.
func (sp *Space) occupants(c int32, buf []core.Entity) []core.Entity {
	h := sp.head[c]
	if h < 0 {
		return buf
	}
	for i := h; ; {
		buf = append(buf, sp.entities[i])
		if i = sp.next[i]; i == h {
			return buf
		}
	}
}

// Place puts an entity in the cell containing p now (Z is ignored), last among its occupants; the game calls it after Spawn, and a point outside the bounds leaves the entity unplaced.
func (sp *Space) Place(e core.Entity, p geometry.Point) {
	if c, ok := sp.index(sp.cellAt(p)); ok {
		sp.put(e, c)
	}
}

// Move puts a placed entity in cell (x, y) now, last among its occupants; false, and no move, if e is unplaced or the cell is solid or outside the bounds.
func (sp *Space) Move(e core.Entity, x, y int32) bool {
	c, ok := sp.index(x, y)
	if _, placed := sp.slots[e]; !ok || !placed || sp.Solid(x, y) {
		return false
	}
	sp.put(e, c)
	return true
}

// Despawn removes a despawned entity from the grid (module.Despawner).
func (sp *Space) Despawn(e core.Entity) {
	i, ok := sp.slots[e]
	if !ok {
		return
	}
	sp.unlink(i)
	delete(sp.slots, e)
	sp.entities[i] = core.Entity{}
	sp.next[i], sp.free = sp.free, i
}

// CellOf returns the cell e is in; false if it is unplaced.
func (sp *Space) CellOf(e core.Entity) (x, y int32, ok bool) {
	i, ok := sp.slots[e]
	if !ok {
		return 0, 0, false
	}
	c := sp.cellOf[i]
	return c % sp.config.Width, c / sp.config.Width, true
}

// At returns the centre of e's cell; false if it is unplaced.
func (sp *Space) At(e core.Entity) (geometry.Point, bool) {
	x, y, ok := sp.CellOf(e)
	if !ok {
		return geometry.Point{}, false
	}
	return sp.Center(MakeCell(x, y)), true
}

// Entities appends every placed entity, by cell in row-major order, then in arrival order within a cell.
func (sp *Space) Entities(buf []core.Entity) []core.Entity {
	for c := range sp.head {
		buf = sp.occupants(int32(c), buf)
	}
	return buf
}

// Near appends the entities whose cell centre is within radius of p under the metric (Z ignored), in the order of Entities; it visits every cell in the radius's bounding box.
func (sp *Space) Near(p geometry.Point, radius float32, buf []core.Entity) []core.Entity {
	sp.queries++
	if !(radius >= 0) || p.X != p.X || p.Y != p.Y || len(sp.slots) == 0 {
		return buf
	}
	cs, r := float64(sp.config.CellSize), float64(radius)
	span := func(v float64, n int32) (int32, int32) {
		lo := max(0, math.Ceil((v-r)/cs-0.5))
		hi := min(float64(n-1), math.Floor((v+r)/cs-0.5))
		return int32(min(lo, float64(n))), int32(max(hi, -1))
	}
	x0, x1 := span(float64(p.X), sp.config.Width)
	y0, y1 := span(float64(p.Y), sp.config.Height)
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			c := y*sp.config.Width + x
			if sp.head[c] >= 0 && sp.config.distance((float64(x)+0.5)*cs-float64(p.X), (float64(y)+0.5)*cs-float64(p.Y)) <= r {
				buf = sp.occupants(c, buf)
			}
		}
	}
	return buf
}

// CellAt returns the cell containing p; outside the bounds it is a cell with no neighbours.
func (sp *Space) CellAt(p geometry.Point) Cell {
	sp.queries++
	return MakeCell(sp.cellAt(p))
}

var directions = [8][2]int32{{1, 0}, {0, 1}, {-1, 0}, {0, -1}, {1, 1}, {-1, 1}, {-1, -1}, {1, -1}}

// Neighbors appends the open cells next to c: east, south, west, north, then with Eight moves the diagonals the Corners rule allows; each costs the metric's distance between the centres. None from a solid cell.
func (sp *Space) Neighbors(c Cell, buf []Step) []Step {
	sp.queries++
	x, y := Coordinates(c)
	if sp.Solid(x, y) {
		return buf
	}
	for k, d := range directions[:sp.config.Moves] {
		nx, ny := x+d[0], y+d[1]
		if sp.Solid(nx, ny) {
			continue
		}
		if k < 4 {
			buf = append(buf, Step{To: MakeCell(nx, ny), Cost: sp.ortho})
			continue
		}
		a, b := !sp.Solid(nx, y), !sp.Solid(x, ny)
		if sp.config.Corners == NoCutting && !(a && b) || sp.config.Corners == CutOne && !(a || b) {
			continue
		}
		buf = append(buf, Step{To: MakeCell(nx, ny), Cost: sp.diag})
	}
	return buf
}

// Distance returns the metric's distance in metres between two points in the plane; Z is ignored.
func (sp *Space) Distance(a, b geometry.Point) float32 {
	sp.queries++
	return float32(sp.config.distance(float64(a.X-b.X), float64(a.Y-b.Y)))
}

// Visible walks a Bresenham line between the two points' cells, always from the lower (x, then y) cell so the answer is symmetric; an opaque cell strictly between blocks it, the end cells never do, a diagonal step passes between two cells that only touch at a corner, and false if either point is outside the bounds.
func (sp *Space) Visible(from, to geometry.Point) bool {
	sp.queries++
	x0, y0 := sp.cellAt(from)
	x1, y1 := sp.cellAt(to)
	_, ok0 := sp.index(x0, y0)
	_, ok1 := sp.index(x1, y1)
	if !ok0 || !ok1 {
		return false
	}
	if x1 < x0 || x1 == x0 && y1 < y0 {
		x0, y0, x1, y1 = x1, y1, x0, y0
	}
	dx, dy := absolute32(x1-x0), -absolute32(y1-y0)
	sx, sy := sign32(x1-x0), sign32(y1-y0)
	e := dx + dy
	for x, y := x0, y0; ; {
		e2 := 2 * e
		if e2 >= dy {
			e += dy
			x += sx
		}
		if e2 <= dx {
			e += dx
			y += sy
		}
		if x == x1 && y == y1 {
			return true
		}
		if sp.Opaque(x, y) {
			return false
		}
	}
}

// Counters reports "queries", how many Near, CellAt, Neighbors, Distance and Visible calls the space has answered (module.Counter).
func (sp *Space) Counters(buf []module.Count) []module.Count {
	return append(buf, module.Count{Name: "queries", Total: sp.queries})
}

type placement struct {
	E    core.Entity
	X, Y int32
}

// Snapshot returns every placement in the order of Entities, for Save; terrain is not saved, since Bind regenerates it.
func (sp *Space) Snapshot() ([]byte, error) {
	var out []placement
	for c := range sp.head {
		h := sp.head[c]
		if h < 0 {
			continue
		}
		x, y := int32(c)%sp.config.Width, int32(c)/sp.config.Width
		for i := h; ; {
			out = append(out, placement{E: sp.entities[i], X: x, Y: y})
			if i = sp.next[i]; i == h {
				break
			}
		}
	}
	return json.Marshal(out)
}

// Restore replaces every placement with what Snapshot returned, keeping each cell's order; it needs no definitions, since Bind runs after it.
func (sp *Space) Restore(data []byte) error {
	var in []placement
	if len(data) > 0 {
		if err := json.Unmarshal(data, &in); err != nil {
			return fmt.Errorf("gridspace: restoring: %w", err)
		}
	}
	sp.clearPlacements()
	for _, pl := range in {
		c, ok := sp.index(pl.X, pl.Y)
		if _, dup := sp.slots[pl.E]; !ok || dup || pl.E.IsZero() {
			return fmt.Errorf("gridspace: restoring: bad placement of %v at (%d, %d)", pl.E, pl.X, pl.Y)
		}
		sp.put(pl.E, c)
	}
	return nil
}

// Hash returns a hash of the terrain, by definition name, and of every placement in the order of Entities (module.Hasher), which the engine adds to its state hash.
func (sp *Space) Hash() uint64 {
	names := make([]uint64, len(sp.palette))
	for i, ref := range sp.palette {
		if sp.content != nil && i > 0 {
			names[i] = hashString(fnvOffset, content.Name(sp.content, ref))
		}
	}
	h := uint64(fnvOffset)
	for _, t := range sp.terrain {
		h = hashUint(h, names[t])
	}
	for c := range sp.head {
		if sp.head[c] < 0 {
			continue
		}
		h = hashUint(h, uint64(c))
		for i := sp.head[c]; ; {
			h = hashString(h, sp.entities[i].String())
			if i = sp.next[i]; i == sp.head[c] {
				break
			}
		}
	}
	return h
}
