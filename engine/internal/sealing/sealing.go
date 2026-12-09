// Package sealing is the one flag that closes a registry to registration once an engine has been built from it, shared by every schema of the registry.
package sealing

import "errors"

// ErrSealed is what every registration returns after the registry is sealed.
var ErrSealed = errors.New("engine: registry is sealed: it was already used to build an engine")

// Guard is the sealed flag; a nil guard, as a schema used without a registry has, never seals.
type Guard struct{ sealed bool }

// Seal closes registration for good.
func (g *Guard) Seal() { g.sealed = true }

// Check returns ErrSealed once the guard is sealed.
func (g *Guard) Check() error {
	if g != nil && g.sealed {
		return ErrSealed
	}
	return nil
}
