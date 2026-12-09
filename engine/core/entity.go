// Package core owns the types every subsystem shares: entities, references to definitions, modes and the clock.
package core

import (
	"strconv"

	"github.com/mlange-42/ark/ecs"

	"github.com/BemusedVermin/achlydesa-heron/engine/internal/privilege"
)

// Entity is an ID that components and relations attach to, tagged with the world that issued it so another engine's world refuses it; the zero Entity is no entity.
type Entity struct {
	id    ecs.Entity
	world uint32 // the issuing world's identity; 0 for an entity decoded from JSON, which no world accepts until it adopts it
}

// Wrap returns the Entity for an ECS entity of the world with the identity given, for the subsystem that owns the world; a zero ECS entity gives the zero Entity.
func Wrap(_ privilege.Token, world uint32, e ecs.Entity) Entity {
	if e.IsZero() {
		return Entity{}
	}
	return Entity{e, world}
}

// Raw returns the ECS entity, for the subsystem that owns the world.
func (e Entity) Raw(_ privilege.Token) ecs.Entity { return e.id }

// World returns the identity of the world that issued the entity, for the subsystem that owns the world.
func (e Entity) World(_ privilege.Token) uint32 { return e.world }

// IsZero reports whether e is the zero Entity.
func (e Entity) IsZero() bool { return e.id.IsZero() }

// MarshalJSON encodes the entity's ID and generation, never its world, so a module can snapshot the entities it tracks.
func (e Entity) MarshalJSON() ([]byte, error) { return e.id.MarshalJSON() }

// UnmarshalJSON decodes an entity encoded by MarshalJSON; it belongs to no world until a world adopts it (World.Adopt).
func (e *Entity) UnmarshalJSON(data []byte) error {
	e.world = 0
	return e.id.UnmarshalJSON(data)
}

// String formats the entity as its ID and generation, such as 12.3, or none for the zero Entity.
func (e Entity) String() string {
	if e.IsZero() {
		return "none"
	}
	return strconv.FormatUint(uint64(e.id.ID()), 10) + "." + strconv.FormatUint(uint64(e.id.Gen()), 10)
}

// RelationMarker must be the first field of a relation type; it is an alias because Ark checks for its exact type.
type RelationMarker = ecs.RelationMarker

// ModeID is a registered mode.
type ModeID uint8

// Clock counts the ticks run; the engine advances it and subsystems read it.
type Clock struct{ Ticks uint64 }
