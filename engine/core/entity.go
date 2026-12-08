// Package core owns the types every subsystem and space instance shares: entities, points, cells, references to definitions, input and the space interfaces.
package core

import (
	"strconv"

	"github.com/mlange-42/ark/ecs"

	"github.com/BemusedVermin/achlydesa-heron/engine/internal/privilege"
)

// Entity is an ID that components and relations attach to; the zero Entity is no entity.
type Entity struct{ id ecs.Entity }

// Wrap returns the Entity for an ECS entity, for the subsystem that owns the world.
func Wrap(_ privilege.Token, e ecs.Entity) Entity { return Entity{e} }

// Raw returns the ECS entity, for the subsystem that owns the world.
func (e Entity) Raw(_ privilege.Token) ecs.Entity { return e.id }

// IsZero reports whether e is the zero Entity.
func (e Entity) IsZero() bool { return e.id.IsZero() }

// MarshalJSON encodes the entity, so a space instance can snapshot the entities it tracks.
func (e Entity) MarshalJSON() ([]byte, error) { return e.id.MarshalJSON() }

// UnmarshalJSON decodes an entity encoded by MarshalJSON.
func (e *Entity) UnmarshalJSON(data []byte) error { return e.id.UnmarshalJSON(data) }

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

// MaxInputActions is the most actions one tick's Input may hold, so the recorded input never allocates.
const MaxInputActions = 16

// Input is one tick's player input, device-independent and recorded for replay.
type Input struct {
	Actions []InputAction
}

// InputAction is one abstract input the client mapped from a device.
type InputAction struct {
	Action     uint16
	Value      float32
	AimX, AimY float32
}
