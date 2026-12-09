// Package identity numbers registrations, so a handle can tell the registry it came from; the numbers are never saved or hashed.
package identity

import "sync/atomic"

var counter atomic.Uint32

// Next returns a number no earlier call returned and that is not 0, which no registry has.
func Next() uint32 {
	for {
		if n := counter.Add(1); n != 0 {
			return n
		}
	}
}
