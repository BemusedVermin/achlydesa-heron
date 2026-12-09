// Package module owns the attached modules: per-engine state a game or library registers by name, such as a space, which the engine builds, binds, saves, restores, hashes and tells of despawns, and which game code reaches through the module's own package.
package module

import (
	"bytes"
	"errors"
	"fmt"
	"reflect"

	"github.com/BemusedVermin/achlydesa-heron/engine/content"
	"github.com/BemusedVermin/achlydesa-heron/engine/core"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/determinism"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/privilege"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/sealing"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/snapshot"
	"github.com/BemusedVermin/achlydesa-heron/engine/world"
)

// Module is one engine's instance of a registered module; Snapshot is called by Save, and Resume hands what it returned to Restore.
type Module interface {
	Snapshot() ([]byte, error)
	Restore(data []byte) error
}

// Binding is what a module may read once the content is loaded: the definitions and the world.
type Binding struct {
	Content *content.Definitions
	World   *world.World
}

// Binder is optionally implemented by a module that needs the content or the world, bound once by Load or Resume, after the content loads and the module is restored.
type Binder interface {
	Bind(b Binding) error
}

// Hasher is optionally implemented by a module whose state belongs in the engine's state hash.
type Hasher interface {
	Hash() uint64
}

// Configured is optionally implemented by a module whose configuration changes what it simulates, such as a space's layout: Load and Resume take its Configuration once, Save stores it with the module's snapshot, and Resume refuses a save made under another one.
type Configured interface {
	Configuration() ([]byte, error)
}

// Despawner is optionally implemented by a module that is told of each despawned entity at the commit that despawns it, in despawn order, while the entity's components are still readable.
type Despawner interface {
	Despawn(e core.Entity)
}

// Count is one running total a module reports, such as the queries it has answered.
type Count struct {
	Name  string
	Total uint64
}

// Counter is optionally implemented by a module that reports running totals, the same names in the same order every call; the probe shows each one's change over the last tick.
type Counter interface {
	Counters(buf []Count) []Count
}

// Schema is the registered modules, in registration order, which is also their order in saves, hashes and despawn notices.
type Schema struct {
	guard   *sealing.Guard
	entries []entry
}

type entry struct {
	name    string
	typ     reflect.Type
	factory func() (Module, error)
}

// Guard sets the flag that closes the schema to registration, which the registry shares among its schemas.
func (s *Schema) Guard(g *sealing.Guard) { s.guard = g }

// Register adds a module under a unique name whose factory builds each engine's own instance, once per Load or Resume; one instance type may be registered once, so Find is unambiguous.
func Register[T Module](s *Schema, name string, factory func() T) error {
	if err := s.guard.Check(); err != nil {
		return err
	}
	typ := reflect.TypeFor[T]()
	switch {
	case name == "":
		return errors.New("engine: a module needs a name")
	case factory == nil:
		return fmt.Errorf("engine: module %q has no factory", name)
	}
	for _, e := range s.entries {
		if e.name == name {
			return fmt.Errorf("engine: module %q registered twice", name)
		}
		if e.typ == typ {
			return fmt.Errorf("engine: module %q has the instance type %s of module %q", name, typ, e.name)
		}
	}
	s.entries = append(s.entries, entry{name: name, typ: typ, factory: func() (Module, error) {
		m := factory()
		if v := reflect.ValueOf(m); !v.IsValid() || v.Kind() == reflect.Pointer && v.IsNil() {
			return nil, fmt.Errorf("engine: module %q: the factory returned no instance", name)
		}
		return m, nil
	}})
	return nil
}

// Host is one engine's module instances and what the engine does with them.
type Host struct {
	names          []string
	instances      []Module
	configurations [][]byte // each instance's Configuration, nil for one that is not Configured
	despawners     []Despawner
	hashers        []Hasher
}

// NewHost builds one instance of every registered module, in registration order.
func NewHost(s *Schema) (*Host, error) {
	h := &Host{}
	for _, e := range s.entries {
		m, err := e.factory()
		if err != nil {
			return nil, err
		}
		var configuration []byte
		if c, ok := m.(Configured); ok {
			if configuration, err = c.Configuration(); err != nil {
				return nil, fmt.Errorf("engine: module %q: encoding its configuration: %w", e.name, err)
			}
		}
		h.names, h.instances = append(h.names, e.name), append(h.instances, m)
		h.configurations = append(h.configurations, configuration)
		if d, ok := m.(Despawner); ok {
			h.despawners = append(h.despawners, d)
		}
		if x, ok := m.(Hasher); ok {
			h.hashers = append(h.hashers, x)
		}
	}
	return h, nil
}

// Find returns the engine's instance of type T; false if no module of that type is registered.
func Find[T Module](h *Host) (T, bool) {
	if h != nil {
		for _, m := range h.instances {
			if t, ok := m.(T); ok {
				return t, true
			}
		}
	}
	var zero T
	return zero, false
}

// Counters calls fn with every module that implements Counter and its name, in registration order.
func (h *Host) Counters(fn func(name string, c Counter)) {
	for i, m := range h.instances {
		if c, ok := m.(Counter); ok {
			fn(h.names[i], c)
		}
	}
}

// Bind hands the content and the world to every module that implements Binder.
func (h *Host) Bind(b Binding) error {
	for i, m := range h.instances {
		if binder, ok := m.(Binder); ok {
			if err := binder.Bind(b); err != nil {
				return fmt.Errorf("engine: binding module %q: %w", h.names[i], err)
			}
		}
	}
	return nil
}

// Despawn tells every module that implements Despawner of a despawned entity (world.Despawner).
func (h *Host) Despawn(_ privilege.Token, e core.Entity) {
	for _, d := range h.despawners {
		d.Despawn(e)
	}
}

// Hash adds every hashing module's hash to the state hash, in registration order.
func (h *Host) Hash(d *determinism.Hasher) {
	for _, x := range h.hashers {
		d.Uint64(x.Hash())
	}
}

type savedModule struct {
	Name   string
	Config []byte `json:",omitempty"`
	Data   []byte
}

// Save puts every module's snapshot in a save.
func (h *Host) Save(w *snapshot.Writer) error {
	out := make([]savedModule, len(h.instances))
	for i, m := range h.instances {
		data, err := m.Snapshot()
		if err != nil {
			return fmt.Errorf("engine: saving module %q: %w", h.names[i], err)
		}
		out[i] = savedModule{Name: h.names[i], Config: h.configurations[i], Data: data}
	}
	return w.Put("Modules", out)
}

// Restore gives every module the snapshot a save held for it; a save must hold exactly the registered modules, each saved under its current configuration.
func (h *Host) Restore(r *snapshot.Reader) error {
	var saved []savedModule
	if err := r.Get("Modules", &saved); err != nil {
		return err
	}
	byName := make(map[string]savedModule, len(saved))
	for _, s := range saved {
		byName[s.Name] = s
	}
	for i, m := range h.instances {
		s, ok := byName[h.names[i]]
		if !ok {
			return fmt.Errorf("engine: the save has no state for module %q", h.names[i])
		}
		delete(byName, h.names[i])
		if !bytes.Equal(s.Config, h.configurations[i]) {
			return fmt.Errorf("engine: module %q was saved under another configuration", h.names[i])
		}
		if err := m.Restore(s.Data); err != nil {
			return fmt.Errorf("engine: restoring module %q: %w", h.names[i], err)
		}
	}
	for name := range byName {
		return fmt.Errorf("engine: module %q in the save is no longer registered", name)
	}
	return nil
}
