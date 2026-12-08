package engine

import "github.com/BemusedVermin/achlydesa-heron/engine/core"

// ApplyCommands applies the queued commands outside a tick and returns the errors they met.
func ApplyCommands(e *Engine) (errs []error) {
	e.log.Apply(func(err error) { errs = append(errs, err) })
	return errs
}

// OwnedCount returns how many resources an owner has in the world's own list.
func OwnedCount(e *Engine, owner core.Entity) int { return len(e.worldController.OwnedBy(owner)) }
