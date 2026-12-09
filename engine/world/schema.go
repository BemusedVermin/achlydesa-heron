// Package world owns the entities, the component and relation tables, the ordered command log and the modes.
package world

import (
	"errors"
	"fmt"
	"reflect"
	"slices"

	"github.com/BemusedVermin/achlydesa-heron/engine/internal/identity"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/privilege"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/sealing"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/snapshot"
)

// ResourceOf is the relation from an own resource to the agent it belongs to.
type ResourceOf struct {
	RelationMarker
	bit uint8
}

type tableType struct {
	name     string
	core     bool
	rel      bool
	typ      reflect.Type
	newStore func() tableStore
}

// TableInfo describes one registered table.
type TableInfo struct {
	Name     string
	Core     bool // written only by the subsystem that registered it
	Relation bool // a relation
	Type     reflect.Type
}

// Schema is the component and relation types a game registers, shared by every World built from it; its zero value is ready to use.
type Schema struct {
	guard      *sealing.Guard
	ready      bool
	err        error
	owner      uint32 // names this schema in the handles it issues
	tables     []tableType
	byName     map[string]uint16
	reserved   []string
	resourceOf Links[ResourceOf]
	modes      []string
	scoped     Table[Scoped]
}

// Guard sets the flag that closes the schema to registration, which the registry shares among its schemas.
func (s *Schema) Guard(g *sealing.Guard) { s.guard = g }

func (s *Schema) init() error {
	if s.ready {
		return s.err
	}
	s.ready = true
	s.owner = identity.Next()
	s.byName = map[string]uint16{}
	id, err := addTable[ResourceOf](s, "resource_of", true, true)
	s.resourceOf = Links[ResourceOf]{id: id, owner: s.owner}
	s.err = err
	return err
}

// ResourceOf returns the handle of the resource_of relation, which is always table 0.
func (s *Schema) ResourceOf() Links[ResourceOf] {
	s.init()
	return s.resourceOf
}

// Reserve forbids registering a table under any of these names, because they are keys with another meaning in data.
func (s *Schema) Reserve(names ...string) error {
	s.init()
	if err := s.guard.Check(); err != nil {
		return err
	}
	s.reserved = append(s.reserved, names...)
	return nil
}

// Len returns how many tables are registered.
func (s *Schema) Len() int { return len(s.tables) }

// Info describes table i.
func (s *Schema) Info(i int) TableInfo {
	t := s.tables[i]
	return TableInfo{Name: t.name, Core: t.core, Relation: t.rel, Type: t.typ}
}

// Index returns the index of the table registered under name.
func (s *Schema) Index(name string) (uint16, bool) {
	id, ok := s.byName[name]
	return id, ok
}

func addTable[T any](s *Schema, name string, core, rel bool) (uint16, error) {
	if err := s.guard.Check(); err != nil {
		return 0, err
	}
	if _, dup := s.byName[name]; dup {
		return 0, fmt.Errorf("engine: component or relation %q registered twice", name)
	}
	if slices.Contains(s.reserved, name) {
		return 0, fmt.Errorf("engine: %q is a reserved template key", name)
	}
	if err := snapshot.Saveable(reflect.TypeFor[T]()); err != nil {
		return 0, fmt.Errorf("engine: component or relation %q: %w", name, err)
	}
	if len(s.tables) >= 255 {
		return 0, errors.New("engine: too many component and relation types")
	}
	id := uint16(len(s.tables))
	s.tables = append(s.tables, tableType{
		name: name, core: core, rel: rel, typ: reflect.TypeFor[T](),
		newStore: func() tableStore { return &store[T]{} },
	})
	s.byName[name] = id
	return id, nil
}

// Component registers a component type that templates can set and returns its handle.
func Component[T any](s *Schema, name string) (Table[T], error) {
	if err := s.init(); err != nil {
		return Table[T]{}, err
	}
	id, err := addTable[T](s, name, false, false)
	if err != nil {
		return Table[T]{}, err
	}
	return Table[T]{id: id, owner: s.owner}, nil
}

// CoreComponent registers a component only the registering subsystem writes, with Put and Delete on a Controller; game code reads it and cannot add or remove it, and templates cannot set it.
func CoreComponent[T any](_ privilege.Token, s *Schema, name string) (Table[T], error) {
	if err := s.init(); err != nil {
		return Table[T]{}, err
	}
	id, err := addTable[T](s, name, true, false)
	if err != nil {
		return Table[T]{}, err
	}
	return Table[T]{id: id, core: true, owner: s.owner}, nil
}

// Relation registers a relation type, which must embed RelationMarker as its first field, and returns its handle.
func Relation[R any](s *Schema, name string) (Links[R], error) {
	if err := s.init(); err != nil {
		return Links[R]{}, err
	}
	t := reflect.TypeFor[R]()
	if t.Kind() != reflect.Struct || t.NumField() == 0 || t.Field(0).Type != reflect.TypeFor[RelationMarker]() {
		return Links[R]{}, fmt.Errorf("engine: relation %q must embed RelationMarker as its first field", name)
	}
	id, err := addTable[R](s, name, false, true)
	if err != nil {
		return Links[R]{}, err
	}
	return Links[R]{id: id, owner: s.owner}, nil
}
