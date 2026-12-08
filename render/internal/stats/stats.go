// Package stats keeps the viewer's step timing statistics.
package stats

import (
	"slices"
	"time"
)

// Steps keeps the durations and start times of the last Size steps in a ring.
type Steps struct {
	took   []time.Duration
	at     []time.Time
	next   int
	n      int
	sorted []time.Duration
}

// Summary is the percentiles and rate of the steps in a window.
type Summary struct {
	P50, P99, Max time.Duration
	Hz            float64
}

// Resize empties the ring and makes it hold the last n steps.
func (st *Steps) Resize(n int) {
	*st = Steps{took: make([]time.Duration, n), at: make([]time.Time, n), sorted: make([]time.Duration, 0, n)}
}

// Size returns how many steps the ring holds; 0 before Resize.
func (st *Steps) Size() int { return len(st.took) }

// Add records a step that began at at and took took.
func (st *Steps) Add(at time.Time, took time.Duration) {
	st.took[st.next] = took
	st.at[st.next] = at
	st.next = (st.next + 1) % len(st.took)
	st.n = min(st.n+1, len(st.took))
}

// Summary returns the percentiles and step rate over the recorded steps without allocating.
func (st *Steps) Summary() Summary {
	if st.n == 0 {
		return Summary{}
	}
	win := len(st.took)
	oldest := (st.next - st.n + win) % win
	newest := (st.next - 1 + win) % win
	st.sorted = st.sorted[:0]
	for i := range st.n {
		st.sorted = append(st.sorted, st.took[(oldest+i)%win])
	}
	slices.Sort(st.sorted)
	sum := Summary{P50: nearestRank(st.sorted, 50), P99: nearestRank(st.sorted, 99), Max: st.sorted[st.n-1]}
	if span := st.at[newest].Sub(st.at[oldest]); st.n > 1 && span > 0 {
		sum.Hz = float64(st.n-1) / span.Seconds()
	}
	return sum
}

func nearestRank(sorted []time.Duration, pct int) time.Duration {
	i := (pct*len(sorted)+99)/100 - 1
	return sorted[max(i, 0)]
}
