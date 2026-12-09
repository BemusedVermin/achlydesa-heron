package world

import (
	"github.com/BurntSushi/toml"
	"github.com/mlange-42/ark/ecs"

	"github.com/BemusedVermin/achlydesa-heron/engine/core"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/privilege"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/snapshot"
)

// Controller is the privileged side of a World: what the engine and its subsystems use to build entities, write core tables and run commits. New returns it next to the World and only the engine's wiring passes it on, so game code, which holds the World alone, cannot reach any of it.
type Controller struct{ w *World }

// Schema returns the registered types the world was built from.
func (c *Controller) Schema() *Schema { return c.w.schema }

// OnDespawn adds a subsystem to tell of each despawn; they run in the order added.
func (c *Controller) OnDespawn(d Despawner) { c.w.onDespawn(d) }

// OnRelease adds a subsystem to tell before a resource is released.
func (c *Controller) OnRelease(r Releaser) { c.w.onRelease(r) }

// LimitOwn sets the most own resources an entity may have, from 1 to 64, before anything relates.
func (c *Controller) LimitOwn(n int) { c.w.ownLimit = n }

// OwnLimit returns the most own resources an entity may have.
func (c *Controller) OwnLimit() int { return c.w.ownLimit }

// Spawn returns a new live entity with no components, from the reserve made at the last commit when it has one.
func (c *Controller) Spawn() (core.Entity, error) { return c.w.spawn() }

// Create returns a new live entity with no components at once, for a commit that spawns children.
func (c *Controller) Create() core.Entity { return c.w.create() }

// Born returns when e was created relative to every other entity: a larger number is later; 0 for an entity never counted.
func (c *Controller) Born(e core.Entity) uint64 { return c.w.createdAt(e) }

// EndCommit clears the values queued adds held, once a commit has applied them.
func (c *Controller) EndCommit() { c.w.endCommit() }

// Refill tops the spawn reserve up, growing it to twice what the last commit's spawns needed.
func (c *Controller) Refill() { c.w.refill() }

// SetValue writes a component value of table index i to e at once, for a commit that builds an entity from a template.
func (c *Controller) SetValue(table uint16, e core.Entity, v any) { c.w.setValue(table, e, v) }

// DecodeValue decodes a template's value for the component at table index i.
func (c *Controller) DecodeValue(table uint16, metadata *toml.MetaData, primitive toml.Primitive) (any, error) {
	return c.w.decodeValue(table, metadata, primitive)
}

// Relate links e to to at once through the relation at table index i; a template's children use it.
func (c *Controller) Relate(e, to core.Entity, table uint16) error {
	return c.w.relateNow(e, to, table)
}

// ResourceOwner returns the owner of a live resource and the bit that marks it among its owner's resources, and whether it is one.
func (c *Controller) ResourceOwner(resource core.Entity) (owner core.Entity, bit uint8, ok bool) {
	return c.w.resourceOwner(resource)
}

// OwnedBy returns an owner's resources in order, valid until the next change.
func (c *Controller) OwnedBy(owner core.Entity) []ecs.Entity { return c.w.ownedBy(owner) }

// Target returns what e links to through the relation at table index i, or the zero entity.
func (c *Controller) Target(table uint16, e core.Entity) core.Entity { return c.w.target(table, e) }

// Wrap returns the entity for an ECS entity of this world.
func (c *Controller) Wrap(e ecs.Entity) core.Entity { return c.w.wrap(e) }

// Codec returns the codec that encodes this world's values and gives decoded entities its identity.
func (c *Controller) Codec() snapshot.Codec { return c.w.codec }

// Pool returns the section of the entity pool.
func (c *Controller) Pool() *Pool { return &Pool{c.w} }

// Tables returns the section of the component and relation tables.
func (c *Controller) Tables() *Tables { return &Tables{c.w} }

// Put writes the component of a core table to e at once; any other table, and a handle that is not from the world's registry, returns an error.
func Put[T any](c *Controller, t Table[T], e core.Entity, v T) error {
	if c == nil || !t.core {
		return errCoreTable
	}
	st := t.of(c.w)
	if st == nil {
		return errForeign
	}
	st.put(e.Raw(privilege.Token{}), &v)
	return nil
}

// Delete removes the component of a core table from e at once; any other table, and a handle that is not from the world's registry, returns an error.
func Delete[T any](c *Controller, t Table[T], e core.Entity) error {
	if c == nil || !t.core {
		return errCoreTable
	}
	if !c.w.has(t.owner, t.id) {
		return errForeign
	}
	c.w.tables[t.id].remove(e.Raw(privilege.Token{}))
	return nil
}
