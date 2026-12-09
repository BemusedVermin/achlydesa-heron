package text

import (
	"strings"
	"testing"
	"time"

	engine "github.com/BemusedVermin/achlydesa-heron/engine"
	"github.com/BemusedVermin/achlydesa-heron/render/internal/stats"
)

func TestOverlayUnmeasuredTimings(t *testing.T) {
	zero := []engine.Timing{{Name: "move"}, {Name: "act"}}
	got := string(AppendOverlay(nil, 1, stats.Summary{}, engine.Counters{}, nil, zero))
	if strings.Contains(got, "move  0.0us") || !strings.Contains(got, "move  "+unmeasured) {
		t.Errorf("all-zero timings shown as %q, want %s", got, unmeasured)
	}
	some := []engine.Timing{{Name: "move", Time: 2 * time.Microsecond}, {Name: "act"}}
	got = string(AppendOverlay(nil, 1, stats.Summary{}, engine.Counters{}, []engine.ModuleCount{{Module: "flat", Name: "queries", Count: 3}}, some))
	if !strings.Contains(got, "move  2.0us") || !strings.Contains(got, "act   0.0us") || !strings.Contains(got, "flat queries 3") {
		t.Errorf("measured timings shown as %q", got)
	}
}
