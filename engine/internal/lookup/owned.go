// Package lookup owns the lookup structures of the world: each owner's resources in order and the action slots by the entity they target.
package lookup

import (
	"slices"

	"github.com/mlange-42/ark/ecs"
)

// Owned holds every owner's resource list, by the owner's entity ID; its zero value is empty.
type Owned struct{ by [][]ecs.Entity }

// Add appends r to owner's list.
func (l *Owned) Add(owner, r ecs.Entity) {
	for int(owner.ID()) >= len(l.by) {
		l.by = append(l.by, nil)
	}
	l.by[owner.ID()] = append(l.by[owner.ID()], r)
}

// Remove takes r out of owner's list by moving the last resource into its place; a zero owner has no list.
func (l *Owned) Remove(owner, r ecs.Entity) {
	if owner.IsZero() || int(owner.ID()) >= len(l.by) {
		return
	}
	list := l.by[owner.ID()]
	if i := slices.Index(list, r); i >= 0 {
		list[i] = list[len(list)-1]
		l.by[owner.ID()] = list[:len(list)-1]
	}
}

// Clear empties owner's list, keeping its memory.
func (l *Owned) Clear(owner ecs.Entity) {
	if i := int(owner.ID()); i < len(l.by) {
		l.by[i] = l.by[i][:0]
	}
}

// Of returns owner's list, valid until the next change.
func (l *Owned) Of(owner ecs.Entity) []ecs.Entity {
	if i := int(owner.ID()); i < len(l.by) {
		return l.by[i]
	}
	return nil
}
