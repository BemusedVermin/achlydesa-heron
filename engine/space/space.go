// Package space owns the host of the game's space instance: its registration, its binding to the world and the content, placing and forgetting entities, its state hash and its share of a save.
package space

import (
	"errors"
	"fmt"

	"github.com/BemusedVermin/achlydesa-heron/engine/content"
	"github.com/BemusedVermin/achlydesa-heron/engine/core"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/privilege"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/snapshot"
	"github.com/BemusedVermin/achlydesa-heron/engine/world"
)

// Schema is the registered factory of space instances; its zero value means the game has no space.
type Schema struct{ factory func() core.Space }

// Use sets the function that builds each engine's own space instance, called once by every Load and Resume.
func Use(s *Schema, newSpace func() core.Space) error {
	s.factory = newSpace
	return nil
}

// Binding is what a space instance may read once the content is loaded: the definitions and the world.
type Binding struct {
	Content *content.Definitions
	World   *world.World
}

// Binder is optionally implemented by a space instance that needs the content or the world, which the host binds once from Load or Resume, after the content loads and the space is restored and before any Place.
type Binder interface {
	Bind(b Binding) error
}

// Host is one engine's space instance and what the engine does with it.
type Host struct {
	instance  core.Space
	forgetter core.Forgetter
	counter   core.QueryCounter
}

// NewHost builds the instance the schema's factory makes, or an empty host when the game has no space.
func NewHost(s *Schema) (*Host, error) {
	h := &Host{}
	if s.factory == nil {
		return h, nil
	}
	if h.instance = s.factory(); h.instance == nil {
		return nil, errors.New("engine: the space function returned no space")
	}
	h.forgetter, _ = h.instance.(core.Forgetter)
	h.counter, _ = h.instance.(core.QueryCounter)
	return h, nil
}

// Instance returns this engine's space instance, or nil.
func (h *Host) Instance() core.Space { return h.instance }

// As returns the host's instance as a type a space package asserts, such as its own Space.
func As[T core.Space](h *Host) (T, bool) {
	if h == nil {
		var zero T
		return zero, false
	}
	t, ok := h.instance.(T)
	return t, ok
}

// QueryCounter returns the instance's query counter, if it has one.
func (h *Host) QueryCounter() core.QueryCounter { return h.counter }

// Place puts a spawning entity in the instance, if there is one.
func (h *Host) Place(e core.Entity, p core.Point) {
	if h.instance != nil {
		h.instance.Place(e, p)
	}
}

// Despawn drops a despawned entity from the instance, if it forgets.
func (h *Host) Despawn(_ privilege.Token, e core.Entity) {
	if h.forgetter != nil {
		h.forgetter.Forget(e)
	}
}

// Bind hands the content and the world to an instance that implements Binder.
func (h *Host) Bind(b Binding) error {
	binder, ok := h.instance.(Binder)
	if !ok {
		return nil
	}
	if err := binder.Bind(b); err != nil {
		return fmt.Errorf("engine: binding the space: %w", err)
	}
	return nil
}

// Hash returns the instance's own state hash, a heavier debug check kept out of the engine's hash; false if the instance has no Hasher.
func (h *Host) Hash() (uint64, bool) {
	hasher, ok := h.instance.(core.Hasher)
	if !ok {
		return 0, false
	}
	return hasher.Hash(), true
}

// Save puts the instance's snapshot in a save.
func (h *Host) Save(w *snapshot.Writer) error {
	var data []byte
	if h.instance != nil {
		var err error
		if data, err = h.instance.Snapshot(); err != nil {
			return fmt.Errorf("engine: saving the space: %w", err)
		}
	}
	return w.Put("Space", data)
}

// Restore gives the instance the snapshot a save held.
func (h *Host) Restore(r *snapshot.Reader) error {
	var data []byte
	if err := r.Get("Space", &data); err != nil {
		return err
	}
	if h.instance != nil {
		if err := h.instance.Restore(data); err != nil {
			return fmt.Errorf("engine: restoring the space: %w", err)
		}
	}
	return nil
}
