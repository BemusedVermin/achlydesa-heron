package render

import (
	"strings"
	"testing"
	"time"

	engine "github.com/BemusedVermin/achlydesa-heron/engine"
)

const statWindow = 240

func TestStepStatsWindow(t *testing.T) {
	var st stepStats
	st.resize(statWindow)
	if got := st.summary(); got != (stepSummary{}) {
		t.Fatalf("empty summary = %+v", got)
	}
	base := time.Unix(0, 0)
	for i := range statWindow + 100 {
		took := time.Duration(i) * time.Microsecond
		st.add(base.Add(time.Duration(i)*time.Second/60), took)
	}
	sum := st.summary()
	if want := time.Duration(statWindow+99) * time.Microsecond; sum.max != want {
		t.Errorf("max = %v, want %v", sum.max, want)
	}
	if want := time.Duration(100+statWindow/2-1) * time.Microsecond; sum.p50 != want {
		t.Errorf("p50 = %v, want %v", sum.p50, want)
	}
	if want := time.Duration(100+(99*statWindow+99)/100-1) * time.Microsecond; sum.p99 != want {
		t.Errorf("p99 = %v, want %v", sum.p99, want)
	}
	if sum.hz < 59.99 || sum.hz > 60.01 {
		t.Errorf("hz = %v, want 60", sum.hz)
	}
}

func TestStepStatsOneSample(t *testing.T) {
	var st stepStats
	st.resize(statWindow)
	st.add(time.Unix(0, 0), time.Millisecond)
	sum := st.summary()
	if sum.p50 != time.Millisecond || sum.p99 != time.Millisecond || sum.max != time.Millisecond || sum.hz != 0 {
		t.Errorf("summary = %+v", sum)
	}
}

func TestStepStatsNoAllocs(t *testing.T) {
	var st stepStats
	st.resize(statWindow)
	for range statWindow {
		st.add(time.Unix(0, 0), time.Millisecond)
	}
	st.summary()
	if n := testing.AllocsPerRun(100, func() { st.summary() }); n != 0 {
		t.Errorf("summary allocates %v times", n)
	}
}

func TestOverlayUnmeasuredTimings(t *testing.T) {
	zero := []engine.SystemTiming{{Name: "move"}, {Name: "act"}}
	got := string(appendOverlay(nil, 1, stepSummary{}, engine.TickCounters{}, zero))
	if strings.Contains(got, "move  0.0us") || !strings.Contains(got, "move  "+unmeasured) {
		t.Errorf("all-zero timings shown as %q, want %s", got, unmeasured)
	}
	some := []engine.SystemTiming{{Name: "move", Time: 2 * time.Microsecond}, {Name: "act"}}
	got = string(appendOverlay(nil, 1, stepSummary{}, engine.TickCounters{}, some))
	if !strings.Contains(got, "move  2.0us") || !strings.Contains(got, "act   0.0us") {
		t.Errorf("measured timings shown as %q", got)
	}
}
