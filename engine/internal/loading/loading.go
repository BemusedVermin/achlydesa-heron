// Package loading holds the one deliberate global of the engine: the resolver that references decode through while data loads. It is global because toml.Unmarshaler gives UnmarshalTOML no context to carry one; a mutex lets one load run at a time.
package loading

import (
	"errors"
	"reflect"
	"sync"
)

// The namespaces a Resolver answers for; each subsystem that owns names registers its own.
const (
	NamespaceDefinition = "def"    // a definition by name; the type says which kind
	NamespaceCheck      = "check"  // a registered check, with its parameters
	NamespaceClaim      = "claim"  // a registered claim, with its parameters
	NamespaceEffect     = "effect" // a registered effect, with its parameters
	NamespacePolicy     = "policy" // a registered policy by name
	NamespaceEvent      = "event"  // a registered event type by name
	NamespaceScope      = "scope"  // a trigger scope: self, any or a relation
)

// Resolved is what a Resolver found: a definition kind and ID, or a function index and its decoded parameters.
type Resolved struct {
	Kind       uint16
	ID         uint32
	Parameters uint32
}

// Resolver turns a name or inline table found in data into IDs while definitions load; v is the decoded TOML value and t the reference's definition type, where one applies.
type Resolver interface {
	Resolve(namespace string, t reflect.Type, v any) (Resolved, error)
}

var (
	loadMutex sync.Mutex
	current   Resolver
)

// Load runs fn with r as the resolver every reference decodes through, one load at a time.
func Load(r Resolver, fn func() error) error {
	loadMutex.Lock()
	defer loadMutex.Unlock()
	current = r
	defer func() { current = nil }()
	return fn()
}

var errNotLoading = errors.New("engine: references decode only while loading data")

// Resolve asks the loading resolver; it is for reference types' UnmarshalTOML.
func Resolve(namespace string, t reflect.Type, v any) (Resolved, error) {
	if current == nil {
		return Resolved{}, errNotLoading
	}
	return current.Resolve(namespace, t, v)
}
