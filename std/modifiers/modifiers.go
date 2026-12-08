// Package modifiers computes derived values by passing a base value through the modifiers attached to entities.
package modifiers

import (
	"fmt"
	"math"
	"slices"

	"github.com/BemusedVermin/achlydesa-heron/engine"
	"github.com/BemusedVermin/achlydesa-heron/engine/content"
	"github.com/BemusedVermin/achlydesa-heron/engine/core"
	"github.com/BemusedVermin/achlydesa-heron/engine/world"
)

// Quantity is a named derived value, declared in data as [quantity.<name>].
type Quantity struct{}

// Modifiers is the handle for the modifiers attached to entities.
type Modifiers struct{ t world.Table[attached] }

const (
	opAdd uint8 = iota
	opMul
	opClamp
)

type modifier struct {
	quantity core.Reference[Quantity]
	op       uint8
	value    float32
	lo, hi   float32
	hasLo    bool
	hasHi    bool
	priority int16
}

type attached struct{ list []modifier }

var modifierKeys = []string{"quantity", "op", "value", "min", "max", "priority"}

func (a *attached) UnmarshalTOML(v any) error {
	items, ok := v.([]map[string]any)
	if !ok {
		return fmt.Errorf("modifiers: modifier must be an array of tables ([[template.<name>.modifier]]), got %T", v)
	}
	a.list = a.list[:0]
	for i, m := range items {
		md, err := decodeModifier(m)
		if err != nil {
			return fmt.Errorf("modifiers: modifier %d: %w", i, err)
		}
		a.list = append(a.list, md)
	}
	return nil
}

func decodeModifier(m map[string]any) (modifier, error) {
	var md modifier
	for k := range m {
		if !slices.Contains(modifierKeys, k) {
			return md, fmt.Errorf("unknown field %q", k)
		}
	}
	name, ok := m["quantity"].(string)
	if !ok {
		return md, fmt.Errorf("needs quantity = name")
	}
	if err := md.quantity.UnmarshalTOML(name); err != nil {
		return md, err
	}
	op, _ := m["op"].(string)
	switch op {
	case "add":
		md.op = opAdd
	case "mul":
		md.op = opMul
	case "clamp":
		md.op = opClamp
	default:
		return md, fmt.Errorf("op must be add, mul or clamp, got %v", m["op"])
	}
	if p, ok := m["priority"]; ok {
		n, ok := p.(int64)
		if !ok || n < math.MinInt16 || n > math.MaxInt16 {
			return md, fmt.Errorf("priority must be an integer from %d to %d, got %v", math.MinInt16, math.MaxInt16, p)
		}
		md.priority = int16(n)
	}
	_, hasValue := m["value"]
	_, hasMin := m["min"]
	_, hasMax := m["max"]
	if md.op == opClamp {
		if hasValue || (!hasMin && !hasMax) {
			return md, fmt.Errorf("clamp takes min, max or both, and no value")
		}
		var err error
		if hasMin {
			if md.lo, err = number(m, "min"); err != nil {
				return md, err
			}
		}
		if hasMax {
			if md.hi, err = number(m, "max"); err != nil {
				return md, err
			}
		}
		md.hasLo, md.hasHi = hasMin, hasMax
		if hasMin && hasMax && md.lo > md.hi {
			return md, fmt.Errorf("clamp min %v is above max %v", md.lo, md.hi)
		}
		return md, nil
	}
	if !hasValue || hasMin || hasMax {
		return md, fmt.Errorf("%s takes a value and no min or max", op)
	}
	var err error
	md.value, err = number(m, "value")
	return md, err
}

func number(m map[string]any, key string) (float32, error) {
	switch x := m[key].(type) {
	case float64:
		return float32(x), nil
	case int64:
		return float32(x), nil
	}
	return 0, fmt.Errorf("%s must be a number, got %v", key, m[key])
}

// Register registers the [quantity.<name>] definitions and the template key modifier, and returns the handle.
func Register(r *engine.Registry) (Modifiers, error) {
	if _, err := content.Register[Quantity](r.Content(), "quantity"); err != nil {
		return Modifiers{}, err
	}
	t, err := world.Component[attached](r.World(), "modifier")
	return Modifiers{t: t}, err
}

// Apply returns base passed through every modifier of quantity q attached to the entities: all adds, then all multiplies, then all clamps, each stage by descending priority, ties in entity then attachment order.
func (m Modifiers) Apply(w *world.World, q core.Reference[Quantity], base float32, entities []core.Entity) float32 {
	v := base
	for op := opAdd; op <= opClamp; op++ {
		bound := int32(math.MaxInt16) + 1
		for {
			next, found := int32(0), false
			for _, e := range entities {
				a := m.t.Get(w, e)
				if a == nil {
					continue
				}
				for i := range a.list {
					md := &a.list[i]
					p := int32(md.priority)
					if md.quantity == q && md.op == op && p < bound && (!found || p > next) {
						next, found = p, true
					}
				}
			}
			if !found {
				break
			}
			for _, e := range entities {
				a := m.t.Get(w, e)
				if a == nil {
					continue
				}
				for i := range a.list {
					md := &a.list[i]
					if md.quantity != q || md.op != op || int32(md.priority) != next {
						continue
					}
					switch op {
					case opAdd:
						v += md.value
					case opMul:
						v *= md.value
					case opClamp:
						if md.hasLo {
							v = max(v, md.lo)
						}
						if md.hasHi {
							v = min(v, md.hi)
						}
					}
				}
			}
			bound = next
		}
	}
	return v
}
