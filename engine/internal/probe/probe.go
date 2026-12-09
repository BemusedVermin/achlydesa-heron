// Package probe owns the clock, the per-system and per-function timings, the per-tick counters and the modules' counters.
package probe

import (
	"time"

	"github.com/BemusedVermin/achlydesa-heron/engine/internal/privilege"
	"github.com/BemusedVermin/achlydesa-heron/engine/module"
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
}

// ModuleCount is how much one of a module's running totals grew from the end of the previous tick to the end of the last.
type ModuleCount struct {
	Module, Name string
	Count        int
}

// Probe holds the clock, the timings and the counters; the subsystems that run user code time it with it.
type Probe struct {
	now       func() int64
	systems   []slot
	functions []slot // index 0 is unused so a zero function index means none
	commit    time.Duration
	counting  Counters
	counters  Counters
	sources   []source
	totals    []uint64 // every module total as of the last mark, in source order
	counts    []ModuleCount
	scratch   []module.Count
}

type source struct {
	module  string
	counter module.Counter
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

// AddCounter adds a module whose running totals the probe reports.
func (p *Probe) AddCounter(_ privilege.Token, name string, c module.Counter) {
	p.sources = append(p.sources, source{module: name, counter: c})
}

// Mark takes every module's totals as the base of the next tick's counts, without counting them.
func (p *Probe) Mark(_ privilege.Token) { p.mark(false) }

// mark reads every module's totals into totals and, if count, the growth since the last mark into counts.
func (p *Probe) mark(count bool) {
	p.counts = p.counts[:0]
	at := 0
	for _, s := range p.sources {
		p.scratch = s.counter.Counters(p.scratch[:0])
		for _, c := range p.scratch {
			if at == len(p.totals) {
				p.totals = append(p.totals, c.Total)
			}
			if count {
				p.counts = append(p.counts, ModuleCount{Module: s.module, Name: c.Name, Count: int(c.Total - p.totals[at])})
			}
			p.totals[at] = c.Total
			at++
		}
	}
}

// ModuleCounters appends the last completed tick's module counts, modules in registration order and each module's in the order it reports them.
func (p *Probe) ModuleCounters(buf []ModuleCount) []ModuleCount { return append(buf, p.counts...) }

// EndTick finishes the tick's counters, taking the timing wheel's size.
func (p *Probe) EndTick(_ privilege.Token, wheelSize int) {
	p.counting.WheelSize = wheelSize
	p.mark(true)
	p.counters, p.counting = p.counting, Counters{}
}
