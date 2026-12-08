package engine

// Point is a position in metres; the space instance decides what Z means.
type Point struct{ X, Y, Z float32 }

// Cell is an opaque location minted by the space instance.
type Cell uint64

// Step is one traversable move to a neighbouring cell and what it costs.
type Step struct {
	To   Cell
	Cost float32
}

// Space answers locality, traversal and line-of-sight queries; list results follow the result-buffer rule.
type Space interface {
	Near(p Point, radius float32, buf []Entity) []Entity
	CellAt(p Point) Cell
	Center(c Cell) Point // the point a cell is centred on
	Neighbors(c Cell, buf []Step) []Step
	Distance(a, b Point) float32
	Visible(from, to Point) bool
	At(e Entity) (Point, bool) // where e is now; false if the instance has not placed it
	Place(e Entity, p Point)   // called at the commit that spawns e, so the instance can give it a position
	Snapshot() ([]byte, error) // called by Save to store the instance's state
	Restore(data []byte) error // called by Resume with what Snapshot returned
}

// Binder is optionally implemented by a space instance that needs the engine, which calls Bind once from Load or Resume, after definitions load and the space is restored and before any Place.
type Binder interface {
	Bind(s *Engine) error
}

// Forgetter is optionally implemented by a space instance to drop each entity at the commit that despawns it, in despawn order.
type Forgetter interface {
	Forget(e Entity)
}

// Hasher is optionally implemented by a space instance to hash its state, for Engine.SpaceHash.
type Hasher interface {
	Hash() uint64
}

// QueryCounter is optionally implemented by a space instance to report how many Near, CellAt, Neighbors, Distance and Visible calls it has answered in total; At and Center are not counted.
type QueryCounter interface {
	SpaceQueries() uint64
}
