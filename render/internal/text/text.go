// Package text builds the viewer's overlay and inspector text.
package text

import (
	"fmt"
	"strconv"
	"time"

	engine "github.com/BemusedVermin/achlydesa-heron/engine"
	"github.com/BemusedVermin/achlydesa-heron/engine/actions"
	"github.com/BemusedVermin/achlydesa-heron/engine/content"
	"github.com/BemusedVermin/achlydesa-heron/engine/core"
	"github.com/BemusedVermin/achlydesa-heron/engine/templates"
	"github.com/BemusedVermin/achlydesa-heron/engine/world"
	"github.com/BemusedVermin/achlydesa-heron/render/internal/stats"
)

func appendMicros(b []byte, d time.Duration) []byte {
	b = strconv.AppendFloat(b, float64(d)/float64(time.Microsecond), 'f', 1, 64)
	return append(b, "us"...)
}

// unmeasured replaces system timings when every one reads zero: the engine's clock is coarser than the systems, or it does not time them.
const unmeasured = "<res"

// AppendOverlay appends the overlay's timing text and the modules' counts; when every system timing is zero it shows unmeasured instead of a misleading 0.0us.
func AppendOverlay(b []byte, tick uint64, sum stats.Summary, c engine.Counters, modules []engine.ModuleCount, timings []engine.Timing) []byte {
	b = append(b, "tick "...)
	b = strconv.AppendUint(b, tick, 10)
	b = append(b, "  step p50 "...)
	b = appendMicros(b, sum.P50)
	b = append(b, " p99 "...)
	b = appendMicros(b, sum.P99)
	b = append(b, " max "...)
	b = appendMicros(b, sum.Max)
	b = append(b, "  "...)
	b = strconv.AppendFloat(b, sum.Hz, 'f', 1, 64)
	b = append(b, " Hz\nstarted "...)
	b = strconv.AppendInt(b, int64(c.ActionsStarted), 10)
	b = append(b, "  ended "...)
	b = strconv.AppendInt(b, int64(c.ActionsEnded), 10)
	b = append(b, "  wheel "...)
	b = strconv.AppendInt(b, int64(c.WheelSize), 10)
	for _, m := range modules {
		b = append(b, "  "...)
		b = append(b, m.Module...)
		b = append(b, ' ')
		b = append(b, m.Name...)
		b = append(b, ' ')
		b = strconv.AppendInt(b, int64(m.Count), 10)
	}
	b = append(b, '\n')
	width, measured := 0, false
	for _, t := range timings {
		width = max(width, len(t.Name))
		measured = measured || t.Time != 0
	}
	for _, t := range timings {
		b = append(b, t.Name...)
		for range width - len(t.Name) + 2 {
			b = append(b, ' ')
		}
		if measured {
			b = appendMicros(b, t.Time)
		} else {
			b = append(b, unmeasured...)
		}
		b = append(b, '\n')
	}
	return b
}

// Scratch is reusable storage for AppendInspect.
type Scratch struct {
	entries  []world.Entry
	actions  []core.Reference[actions.ActionDefinition]
	triggers []core.Reference[actions.TriggerDefinition]
}

// AppendInspect appends the inspector's text for entity e, using sc to avoid allocating.
func AppendInspect(b []byte, s *engine.Engine, e core.Entity, sc *Scratch) []byte {
	b = append(b, "entity "...)
	b = append(b, e.String()...)
	own := 0
	for range s.World.Resources(e) {
		own++
	}
	b = append(b, "\nown resources "...)
	b = strconv.AppendInt(b, int64(own), 10)
	sc.entries = world.Inspect(s.World, e, sc.entries[:0])
	for _, en := range sc.entries {
		b = append(b, '\n')
		b = append(b, en.Name...)
		if !en.Target.IsZero() {
			b = append(b, " -> "...)
			b = append(b, en.Target.String()...)
		}
		b = append(b, ": "...)
		b = appendValue(b, s, en.Value, sc)
	}
	return b
}

func appendValue(b []byte, s *engine.Engine, v any, sc *Scratch) []byte {
	switch x := v.(type) {
	case templates.Spawned:
		return append(b, content.Name(s.Content, x.Template())...)
	case world.Scoped:
		return append(b, s.Modes.Name(x.Mode())...)
	case actions.Agent:
		if x.EveryTick() {
			return append(b, "every tick"...)
		}
		return append(b, "scheduled"...)
	case actions.HeldBy:
		return append(b, x.Agent().String()...)
	case actions.Running:
		sc.actions = x.Actions(s.Actions, sc.actions[:0])
		if len(sc.actions) == 0 {
			return append(b, "idle"...)
		}
		for i, a := range sc.actions {
			if i > 0 {
				b = append(b, ", "...)
			}
			b = append(b, content.Name(s.Content, a)...)
		}
		return b
	case actions.Triggers:
		sc.triggers = x.All(sc.triggers[:0])
		for i, t := range sc.triggers {
			if i > 0 {
				b = append(b, ", "...)
			}
			b = append(b, content.Name(s.Content, t)...)
		}
		return b
	}
	return fmt.Appendf(b, "%v", v)
}
