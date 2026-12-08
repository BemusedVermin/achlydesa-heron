package render

import (
	"slices"
	"time"
)

// stepStats keeps the durations and start times of the last len(took) steps in a ring.
type stepStats struct {
	took   []time.Duration
	at     []time.Time
	next   int
	n      int
	sorted []time.Duration
}

type stepSummary struct {
	p50, p99, max time.Duration
	hz            float64
}

// resize empties the ring and makes it hold the last n steps.
func (st *stepStats) resize(n int) {
	*st = stepStats{took: make([]time.Duration, n), at: make([]time.Time, n), sorted: make([]time.Duration, 0, n)}
}

func (st *stepStats) add(at time.Time, took time.Duration) {
	st.took[st.next] = took
	st.at[st.next] = at
	st.next = (st.next + 1) % len(st.took)
	st.n = min(st.n+1, len(st.took))
}

func (st *stepStats) summary() stepSummary {
	if st.n == 0 {
		return stepSummary{}
	}
	win := len(st.took)
	oldest := (st.next - st.n + win) % win
	newest := (st.next - 1 + win) % win
	st.sorted = st.sorted[:0]
	for i := range st.n {
		st.sorted = append(st.sorted, st.took[(oldest+i)%win])
	}
	slices.Sort(st.sorted)
	sum := stepSummary{p50: nearestRank(st.sorted, 50), p99: nearestRank(st.sorted, 99), max: st.sorted[st.n-1]}
	if span := st.at[newest].Sub(st.at[oldest]); st.n > 1 && span > 0 {
		sum.hz = float64(st.n-1) / span.Seconds()
	}
	return sum
}

func nearestRank(sorted []time.Duration, pct int) time.Duration {
	i := (pct*len(sorted)+99)/100 - 1
	return sorted[max(i, 0)]
}
