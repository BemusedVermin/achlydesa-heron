// Package probe owns the clock, the per-system and per-function timings and the per-tick counters.
package probe

import (
	"time"

	"github.com/BemusedVermin/achlydesa-heron/engine/core"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/privilege"
)

// Timing is how long one system, excluding the commit after it, or one registered function took in the last tick.
type Timing struct {
	Name string
	Time time.Duration
}

// Counters counts what the last completed tick did.
type Counters struct {
	ActionsStarted int // actions that started
	ActionsEnded   int // actions that stopped running, after their last phase or interrupted
	WheelSize      int // timing-wheel entries at the end of the tick, including stale ones of interrupted actions
	SpaceQueries   int // queries the space instance answered since the previous tick ended, as its QueryCounter reports; 0 if it does not implement one
}

// Probe holds the clock, the timings and the counters; the subsystems that run user code time it with it.
type Probe struct {
	now       func() int64
	systems   []slot
	functions []slot // index 0 is unused so a zero function index means none
	commit    time.Duration
	counting  Counters
	counters  Counters
	queries   core.QueryCounter
	seen      uint64
}

type slot struct {
	name string
	time time.Duration
}

// New returns a probe that reads time from now, in monotonic nanoseconds.
func New(now func() int64) *Probe { return &Probe{now: now, functions: make([]slot, 1)} }

// Now returns the clock's reading in nanoseconds.
func (p *Probe) Now() int64 { return p.now() }

// AddSystem registers a system's timing entry and returns its slot.
func (p *Probe) AddSystem(_ privilege.Token, name string) int {
	p.systems = append(p.systems, slot{name: name})
	return len(p.systems) - 1
}

// AddFunction registers a function's timing entry and returns its slot, which is also its function index.
func (p *Probe) AddFunction(_ privilege.Token, name string) int {
	p.functions = append(p.functions, slot{name: name})
	return len(p.functions) - 1
}

// SetSystem records how long a system's last run took.
func (p *Probe) SetSystem(_ privilege.Token, slot int, d time.Duration) { p.systems[slot].time = d }

// FunctionSince adds the time since t0, a Now reading, to a function's total for this tick.
func (p *Probe) FunctionSince(_ privilege.Token, slot int, t0 int64) {
	p.functions[slot].time += time.Duration(p.now() - t0)
}

// AddCommit adds to the time the tick's commits took.
func (p *Probe) AddCommit(_ privilege.Token, d time.Duration) { p.commit += d }

// BeginTick clears the timings of the last tick.
func (p *Probe) BeginTick(_ privilege.Token) {
	for i := range p.functions {
		p.functions[i].time = 0
	}
	p.commit = 0
}

// Timings appends every system's timing from the last tick in run order, then every registered function's, then one "commit" entry summing the tick's commits.
func (p *Probe) Timings(buf []Timing) []Timing {
	for _, s := range p.systems {
		buf = append(buf, Timing{Name: s.name, Time: s.time})
	}
	for _, f := range p.functions[1:] {
		buf = append(buf, Timing{Name: f.name, Time: f.time})
	}
	return append(buf, Timing{Name: "commit", Time: p.commit})
}

// Counting returns the counters of the tick being stepped, for subsystems to add to.
func (p *Probe) Counting(_ privilege.Token) *Counters { return &p.counting }

// Counters returns the last completed tick's counters.
func (p *Probe) Counters() Counters { return p.counters }

// CountQueries sets the instance whose queries the SpaceQueries counter reports, or none.
func (p *Probe) CountQueries(_ privilege.Token, q core.QueryCounter) {
	p.queries = q
	p.MarkQueries(privilege.Token{})
}

// MarkQueries returns how many queries the space instance answered since the last mark, and marks.
func (p *Probe) MarkQueries(_ privilege.Token) int {
	if p.queries == nil {
		return 0
	}
	n := p.queries.SpaceQueries()
	d := n - p.seen
	p.seen = n
	return int(d)
}

// EndTick finishes the tick's counters, taking the timing wheel's size.
func (p *Probe) EndTick(_ privilege.Token, wheelSize int) {
	p.counting.WheelSize = wheelSize
	p.counting.SpaceQueries = p.MarkQueries(privilege.Token{})
	p.counters, p.counting = p.counting, Counters{}
}
