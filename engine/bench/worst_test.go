package bench

import (
	"fmt"
	"math"
	"math/rand/v2"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/BemusedVermin/achlydesa-heron/engine"
	"github.com/BemusedVermin/achlydesa-heron/engine/actions"
	"github.com/BemusedVermin/achlydesa-heron/engine/core"
	"github.com/BemusedVermin/achlydesa-heron/engine/rules"
)

// measure steps at least minTicks ticks and returns each one's time, also passing it to after if set.
func measure(b *testing.B, s *engine.Engine, minTicks int, after func(time.Duration)) []time.Duration {
	b.Helper()
	n := max(b.N, minTicks)
	all := make([]time.Duration, n)
	b.ReportAllocs()
	b.ResetTimer()
	for i := range n {
		if i == b.N {
			b.StopTimer()
		}
		t0 := stressNow()
		err := s.Step()
		all[i] = time.Duration(stressNow() - t0)
		if err != nil {
			b.Fatalf("tick %d: %v", s.Tick()-1, err)
		}
		if after != nil {
			after(all[i])
		}
	}
	b.StopTimer()
	return all
}

// reportWorst reports the tick-time distribution plus the ticks over the 8 ms target and the 16.6 ms frame.
func reportWorst(b *testing.B, prefix string, durs []time.Duration) {
	var over8, over16, run, longest int
	for _, d := range durs {
		if d > 8*time.Millisecond {
			over8++
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
		if d > 16600*time.Microsecond {
			over16++
		}
	}
	b.ReportMetric(float64(over8), prefix+"over8ms-ticks")
	b.ReportMetric(float64(over16), prefix+"over16.6ms-ticks")
	b.ReportMetric(float64(longest), prefix+"longest-over8ms-run")
	reportDistance(b, prefix, durs)
}

func heapNow() int64 {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return int64(m.HeapAlloc)
}

func BenchmarkScale(b *testing.B) {
	for _, n := range []int{500, 5_000, 50_000} {
		b.Run(fmt.Sprintf("agents=%d", n), func(b *testing.B) {
			if n > 5_000 && testing.Short() {
				b.Skip("long variant")
			}
			s, _ := newStressScene(b, 1, stressConfig{agents: n})
			stepN(b, s, stressWarmup)
			reportWorst(b, "", measure(b, s, stressMinTicks, nil))
		})
	}
}

const herdTicks = 20

// Every herd action lasts herdTicks, so an agent's three actions end together and it decides again on the next tick.
var herdActions = fmt.Sprintf(`
[action.herd_arms]
claim = { use = "parts", kind = 1, all = true }
[[action.herd_arms.phase]]
ticks = %[1]d
start = [ { use = "push", speed = 1.0 } ]
end = [ { use = "tally" }, { use = "herd_end" } ]

[action.herd_legs]
claim = { use = "parts", kind = 2, all = true }
[[action.herd_legs.phase]]
ticks = %[1]d
start = [ { use = "push", speed = 2.0 } ]
end = [ { use = "herd_end" } ]

[action.herd_head]
claim = { use = "parts", kind = 3 }
[[action.herd_head.phase]]
ticks = %[1]d
end = [ { use = "herd_end" } ]
`, herdTicks)

// BenchmarkHerd starts every agent's actions on the same tick, so decide, claims and the wheel spike together every herdTicks+1 ticks.
func BenchmarkHerd(b *testing.B) {
	for _, n := range []int{500, 5_000} {
		b.Run(fmt.Sprintf("agents=%d", n), func(b *testing.B) {
			var decides, ends int
			s, _ := newStressScene(b, 1, stressConfig{
				agents:  n,
				actions: herdActions,
				names:   []string{"herd_arms", "herd_legs", "herd_head"},
				policy: func(st *stressScene, _ *rules.Context, buf []actions.Intent) []actions.Intent {
					decides++
					for _, a := range st.acts {
						buf = append(buf, actions.Intent{Action: a})
					}
					return buf
				},
				extra: func(r *engine.Registry, _ *stressScene) error {
					return rules.Effect(r.Rules(), "herd_end", func(*rules.Context, struct{}) error {
						ends++
						return nil
					})
				},
			})
			stepN(b, s, stressWarmup)
			decides, ends = 0, 0
			var spikes []time.Duration
			all := measure(b, s, stressMinTicks, func(d time.Duration) {
				if decides*2 >= n || ends*2 >= n {
					spikes = append(spikes, d)
				}
				decides, ends = 0, 0
			})
			b.ReportMetric(float64(len(spikes)), "spike-ticks")
			reportWorst(b, "", all)
			reportWorst(b, "spike-", spikes)
		})
	}
}

const churnPeriod = 120

// BenchmarkMassDespawn despawns every other agent, and with it its parts while it holds them, then respawns them half a period later.
func BenchmarkMassDespawn(b *testing.B) {
	for _, n := range []int{500, 5_000} {
		b.Run(fmt.Sprintf("agents=%d", n), func(b *testing.B) {
			var interrupts, cycles, churn int // churn is 1 on a despawn tick, 2 on a respawn tick
			var spawnErr error
			var gone []stressPosition
			s, _ := newStressScene(b, 1, stressConfig{agents: n, extra: func(r *engine.Registry, st *stressScene) error {
				if err := rules.On(r.Rules(), r.Actions().Interrupted, func(*rules.Context, actions.Interrupted) error {
					interrupts++
					return nil
				}, 0); err != nil {
					return err
				}
				return rules.System(r.Rules(), "churn", actions.Advance, nil, func(environment *rules.Environment, _ *rand.Rand) error {
					switch environment.Clock.Ticks % churnPeriod {
					case 0:
						kept := st.agents[:0]
						for i, e := range st.agents {
							if i%2 == 1 {
								kept = append(kept, e)
								continue
							}
							gone = append(gone, *st.pos.Get(environment.World, e))
							environment.World.Despawn(e) // its parts cascade
						}
						st.agents = kept
						cycles++
						churn = 1
					case churnPeriod / 2:
						for _, p := range gone {
							e, err := st.spawn(environment, p)
							if err != nil {
								spawnErr = err
								return nil
							}
							st.agents = append(st.agents, e)
						}
						gone = gone[:0]
						churn = 2
					}
					return nil
				})
			}})
			stepN(b, s, stressWarmup)
			interrupts, cycles = 0, 0
			heap0 := heapNow()
			var despawns, respawns []time.Duration
			all := measure(b, s, stressMinTicks, func(d time.Duration) {
				switch churn {
				case 1:
					despawns = append(despawns, d)
				case 2:
					respawns = append(respawns, d)
				}
				churn = 0
			})
			if spawnErr != nil {
				b.Fatal(spawnErr)
			}
			b.ReportMetric(float64(heapNow()-heap0), "heap-growth-B")
			b.ReportMetric(float64(interrupts)/float64(max(cycles, 1)), "interrupts/cycle")
			reportWorst(b, "", all)
			reportWorst(b, "despawn-", despawns)
			reportWorst(b, "respawn-", respawns)
		})
	}
}

const (
	planUnits   = 1024 // work units one plan costs
	planIdle    = 0
	planPending = 1
	planReady   = 2
)

type planState struct {
	state  uint8
	choice uint64
	asked  uint64
}

// planner serves plan requests in FIFO order, spending at most limit work units per tick (0 means no limit).
type planner struct {
	limit      int
	plans      map[core.Entity]*planState
	queue      []core.Entity
	head       int
	spent      int // units already spent on the request at the head
	lat        []int
	maxBacklog int
}

// planUnit is one unit of deterministic planning work: 16 rounds of splitmix64.
func planUnit(x uint64) uint64 {
	for range 16 {
		x += 0x9e3779b97f4a7c15
		x = (x ^ x>>30) * 0xbf58476d1ce4e5b9
		x = (x ^ x>>27) * 0x94d049bb133111eb
		x ^= x >> 31
	}
	return x
}

func (p *planner) policy(st *stressScene, c *rules.Context, buf []actions.Intent) []actions.Intent {
	ps := p.plans[c.Agent]
	if ps == nil {
		ps = &planState{}
		p.plans[c.Agent] = ps
	}
	switch ps.state {
	case planIdle:
		ps.state, ps.asked, ps.choice = planPending, c.Clock.Ticks, c.Rand.Uint64()
		p.queue = append(p.queue, c.Agent)
		p.maxBacklog = max(p.maxBacklog, len(p.queue)-p.head)
	case planReady:
		ps.state = planIdle
		for i := range 3 {
			buf = append(buf, actions.Intent{Action: st.acts[(ps.choice>>(8*i))%uint64(len(st.acts))]})
		}
	}
	return buf
}

func (p *planner) run(environment *rules.Environment, _ *rand.Rand) error {
	budget := p.limit
	for p.head < len(p.queue) {
		ps := p.plans[p.queue[p.head]]
		n := planUnits - p.spent
		if p.limit > 0 {
			n = min(n, budget)
			budget -= n
		}
		if n == 0 {
			break
		}
		for range n {
			ps.choice = planUnit(ps.choice)
		}
		if p.spent += n; p.spent < planUnits {
			break
		}
		ps.state = planReady
		p.lat = append(p.lat, int(environment.Clock.Ticks-ps.asked))
		p.head++
		p.spent = 0
	}
	if p.head*2 > len(p.queue) {
		p.queue = p.queue[:copy(p.queue, p.queue[p.head:])]
		p.head = 0
	}
	return nil
}

// BenchmarkHeavyPolicy makes each decision queue a plan of planUnits work units, served under a per-tick work-unit cap.
func BenchmarkHeavyPolicy(b *testing.B) {
	for _, limit := range []int{2_048, 8_192, 32_768, 0} {
		name := fmt.Sprintf("cap=%d", limit)
		if limit == 0 {
			name = "cap=unlimited"
		}
		b.Run(name, func(b *testing.B) {
			p := &planner{limit: limit, plans: map[core.Entity]*planState{}, lat: make([]int, 0, 1<<16)}
			s, _ := newStressScene(b, 1, stressConfig{agents: stressAgents, policy: p.policy, extra: func(r *engine.Registry, _ *stressScene) error {
				return rules.System(r.Rules(), "planner", actions.Advance, nil, p.run)
			}})
			stepN(b, s, stressWarmup)
			p.lat, p.maxBacklog = p.lat[:0], len(p.queue)-p.head
			all := measure(b, s, stressMinTicks, nil)
			slices.Sort(p.lat)
			if n := len(p.lat); n > 0 {
				pct := func(q float64) float64 { return float64(p.lat[int(math.Ceil(q*float64(n)))-1]) }
				b.ReportMetric(pct(0.50), "plan-lat-p50-ticks")
				b.ReportMetric(pct(0.99), "plan-lat-p99-ticks")
				b.ReportMetric(float64(p.lat[n-1]), "plan-lat-max-ticks")
			}
			b.ReportMetric(float64(len(p.lat))/float64(len(all)), "plans/tick")
			b.ReportMetric(float64(p.maxBacklog), "max-backlog")
			reportWorst(b, "", all)
		})
	}
}

const soakTicks = 36_000

// BenchmarkSoak runs the base scene for ten minutes of simulated time.
func BenchmarkSoak(b *testing.B) {
	if testing.Short() {
		b.Skip("long run")
	}
	s := newStress(b, 1)
	stepN(b, s, stressWarmup)
	heap0 := heapNow()
	all := measure(b, s, soakTicks, nil)
	b.ReportMetric(float64(heapNow()-heap0), "heap-growth-B")
	reportWorst(b, "", all)
}
