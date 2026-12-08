package stats

import (
	"testing"
	"time"
)

const statWindow = 240

func TestStepStatsWindow(t *testing.T) {
	var st Steps
	st.Resize(statWindow)
	if got := st.Summary(); got != (Summary{}) {
		t.Fatalf("empty summary = %+v", got)
	}
	base := time.Unix(0, 0)
	for i := range statWindow + 100 {
		took := time.Duration(i) * time.Microsecond
		st.Add(base.Add(time.Duration(i)*time.Second/60), took)
	}
	sum := st.Summary()
	if want := time.Duration(statWindow+99) * time.Microsecond; sum.Max != want {
		t.Errorf("max = %v, want %v", sum.Max, want)
	}
	if want := time.Duration(100+statWindow/2-1) * time.Microsecond; sum.P50 != want {
		t.Errorf("p50 = %v, want %v", sum.P50, want)
	}
	if want := time.Duration(100+(99*statWindow+99)/100-1) * time.Microsecond; sum.P99 != want {
		t.Errorf("p99 = %v, want %v", sum.P99, want)
	}
	if sum.Hz < 59.99 || sum.Hz > 60.01 {
		t.Errorf("hz = %v, want 60", sum.Hz)
	}
}

func TestStepStatsOneSample(t *testing.T) {
	var st Steps
	st.Resize(statWindow)
	st.Add(time.Unix(0, 0), time.Millisecond)
	sum := st.Summary()
	if sum.P50 != time.Millisecond || sum.P99 != time.Millisecond || sum.Max != time.Millisecond || sum.Hz != 0 {
		t.Errorf("summary = %+v", sum)
	}
}

func TestStepStatsNoAllocs(t *testing.T) {
	var st Steps
	st.Resize(statWindow)
	for range statWindow {
		st.Add(time.Unix(0, 0), time.Millisecond)
	}
	st.Summary()
	if n := testing.AllocsPerRun(100, func() { st.Summary() }); n != 0 {
		t.Errorf("summary allocates %v times", n)
	}
}
