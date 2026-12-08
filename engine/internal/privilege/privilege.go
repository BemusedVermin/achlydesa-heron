// Package privilege holds the token that gates the engine's wiring calls: a method that takes a Token is for the subsystems of this module, and code outside it cannot name the type to call one.
package privilege

// Token is passed to calls that only the engine's own packages may make.
type Token struct{}
