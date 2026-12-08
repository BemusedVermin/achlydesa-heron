package engine

import "github.com/mlange-42/ark/ecs"

// Entity is an ID that components and relations attach to; the zero Entity is no entity.
type Entity struct{ id ecs.Entity }

// IsZero reports whether e is the zero Entity.
func (e Entity) IsZero() bool { return e.id.IsZero() }

// MarshalJSON encodes the entity, so a space instance can snapshot the entities it tracks.
func (e Entity) MarshalJSON() ([]byte, error) { return e.id.MarshalJSON() }

// UnmarshalJSON decodes an entity encoded by MarshalJSON.
func (e *Entity) UnmarshalJSON(data []byte) error { return e.id.UnmarshalJSON(data) }

// RelationMarker must be the first field of a relation type; it is an alias because Ark checks for its exact type.
type RelationMarker = ecs.RelationMarker
