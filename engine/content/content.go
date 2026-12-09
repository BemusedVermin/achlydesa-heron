// Package content owns the definitions data files declare, by kind (name lookup and the TOML loader): it decodes every TOML file, resolves names to IDs and swaps the result in only if every file decodes.
package content

import (
	"fmt"
	"maps"
	"reflect"
	"slices"

	"github.com/BurntSushi/toml"

	"github.com/BemusedVermin/achlydesa-heron/engine/core"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/loading"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/privilege"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/sealing"
)

// Schema is the definition kinds a game registers, shared by every Definitions built from it.
type Schema struct {
	guard  *sealing.Guard
	kinds  []kind
	byName map[string]uint16
	byType map[reflect.Type]uint16
}

type kind struct {
	name     string
	typ      reflect.Type
	newStore func() store
}

// Guard sets the flag that closes the schema to registration, which the registry shares among its schemas.
func (s *Schema) Guard(g *sealing.Guard) { s.guard = g }

// Register adds a kind of definition decoded from [kind.<name>] sections and returns its index.
func Register[D any](s *Schema, name string) (uint16, error) {
	if err := s.guard.Check(); err != nil {
		return 0, err
	}
	if s.byName == nil {
		s.byName, s.byType = map[string]uint16{}, map[reflect.Type]uint16{}
	}
	t := reflect.TypeFor[D]()
	if _, dup := s.byName[name]; dup {
		return 0, fmt.Errorf("engine: definition kind %q registered twice", name)
	}
	if _, dup := s.byType[t]; dup {
		return 0, fmt.Errorf("engine: definition type %s registered twice", t)
	}
	id := uint16(len(s.kinds))
	s.kinds = append(s.kinds, kind{name: name, typ: t, newStore: func() store { return newTable[D]() }})
	s.byName[name] = id
	s.byType[t] = id
	return id, nil
}

// Kinds returns how many kinds are registered.
func (s *Schema) Kinds() int { return len(s.kinds) }

// KindOf returns the index of the kind a definition type was registered as.
func KindOf[D any](s *Schema) (uint16, bool) {
	k, ok := s.byType[reflect.TypeFor[D]()]
	return k, ok
}

// NamespaceFunction resolves a name or inline table of one namespace while data loads.
type NamespaceFunction func(t reflect.Type, v any) (loading.Resolved, error)

// Hooks are how a kind's owner shapes the load of its definitions.
type Hooks struct {
	// Key checks a key nested in a definition of the kind, three parts deep such as template.walker.integrity; nil accepts every one.
	Key func(f *File, k toml.Key) error
	// Decode replaces the plain decoding of one definition, for a kind that needs the rest of the engine to decode.
	Decode func(l *Loader, f *File, p toml.Primitive, name string, id uint32) error
	// Check validates one decoded definition.
	Check func(f *File, k toml.Key, def any) error
}

// Definitions is one engine's definitions; IDs are stable across reloads, so a removed name leaves a nil slot.
type Definitions struct {
	schema *Schema
	stores []store
	hooks  []Hooks
	ns     map[string]NamespaceFunction
}

// New returns an empty set of definitions of the schema's kinds.
func New(s *Schema) *Definitions {
	d := &Definitions{schema: s, hooks: make([]Hooks, len(s.kinds)), ns: map[string]NamespaceFunction{}}
	for _, k := range s.kinds {
		d.stores = append(d.stores, k.newStore())
	}
	return d
}

// Schema returns the kinds the definitions were built from.
func (d *Definitions) Schema() *Schema { return d.schema }

// Hook sets how the named kind loads.
func (d *Definitions) Hook(kindName string, h Hooks) error {
	k, ok := d.schema.byName[kindName]
	if !ok || int(k) >= len(d.hooks) {
		return fmt.Errorf("engine: definition kind %q is not registered", kindName)
	}
	d.hooks[k] = h
	return nil
}

// Namespace sets the function that resolves references of a namespace, such as loading.NamespaceCheck.
func (d *Definitions) Namespace(_ privilege.Token, ns string, fn NamespaceFunction) error {
	if _, dup := d.ns[ns]; dup {
		return fmt.Errorf("engine: namespace %q is resolved twice", ns)
	}
	d.ns[ns] = fn
	return nil
}

// KindName returns a kind's name in data, or "" for an unknown kind.
func (d *Definitions) KindName(kind uint16) string {
	if d == nil || int(kind) >= len(d.schema.kinds) {
		return ""
	}
	return d.schema.kinds[kind].name
}

// ID returns the ID of the named definition of a kind.
func (d *Definitions) ID(kind uint16, name string) (uint32, bool) {
	if d == nil || int(kind) >= len(d.stores) {
		return 0, false
	}
	return d.stores[kind].id(name)
}

// NameOf returns the name in data of definition id of a kind, or "" for none.
func (d *Definitions) NameOf(kind uint16, id uint32) string {
	if d == nil || int(kind) >= len(d.stores) {
		return ""
	}
	return d.stores[kind].name(id)
}

// ReferenceName returns a reference's kind name and definition name, for saves.
func (d *Definitions) ReferenceName(kind uint16, id uint32) (string, string) {
	return d.KindName(kind), d.NameOf(kind, id)
}

// ReferenceByName returns the kind and ID of a definition named in a save.
func (d *Definitions) ReferenceByName(kindName, name string) (uint16, uint32, error) {
	k, ok := d.schema.byName[kindName]
	if !ok || int(k) >= len(d.stores) {
		return 0, 0, fmt.Errorf("unknown definition kind %q", kindName)
	}
	id, ok := d.stores[k].id(name)
	if !ok {
		return 0, 0, fmt.Errorf("%s %q is no longer defined", kindName, name)
	}
	return k, id, nil
}

// Get returns the definition a reference points to, or nil if it points to none, to a kind other than D or past the definitions; a reference carries no registry, so one from another registry's data names whatever those definitions hold at its kind and ID.
func Get[D any](d *Definitions, ref core.Reference[D]) *D {
	if d == nil || ref.ID() == 0 || int(ref.Kind()) >= len(d.stores) {
		return nil
	}
	t, ok := d.stores[ref.Kind()].(*table[D])
	if !ok {
		return nil
	}
	items := t.items
	if int(ref.ID()) >= len(items) {
		return nil
	}
	return items[ref.ID()]
}

// Lookup returns the reference to a definition by its name in data, for setup code such as spawning a scene; D must be a kind of d's registry.
func Lookup[D any](d *Definitions, name string) (core.Reference[D], bool) {
	if d == nil {
		return core.Reference[D]{}, false
	}
	kind, ok := d.schema.byType[reflect.TypeFor[D]()]
	if !ok || int(kind) >= len(d.stores) {
		return core.Reference[D]{}, false
	}
	t, ok := d.stores[kind].(*table[D])
	if !ok {
		return core.Reference[D]{}, false
	}
	id, ok := t.byName[name]
	if !ok || t.items[id] == nil {
		return core.Reference[D]{}, false
	}
	return core.MakeReference[D](privilege.Token{}, kind, id), true
}

// Name returns the name in data of the definition a reference points to, or "" for none.
func Name[D any](d *Definitions, ref core.Reference[D]) string { return d.NameOf(ref.Kind(), ref.ID()) }

type store interface {
	clone() store
	declare(name string) uint32
	id(name string) (uint32, bool)
	name(id uint32) string
	decode(md *toml.MetaData, p toml.Primitive, id uint32) error
	set(id uint32, v any)
	get(id uint32) any
	prune(keep []bool)
}

// table holds one kind's definitions.
type table[D any] struct {
	names  []string
	byName map[string]uint32
	items  []*D
}

func newTable[D any]() *table[D] {
	return &table[D]{names: []string{""}, byName: map[string]uint32{}, items: []*D{nil}}
}

func (t *table[D]) clone() store {
	return &table[D]{names: slices.Clone(t.names), byName: maps.Clone(t.byName), items: slices.Clone(t.items)}
}

func (t *table[D]) declare(name string) uint32 {
	if id, ok := t.byName[name]; ok {
		return id
	}
	id := uint32(len(t.names))
	t.names = append(t.names, name)
	t.items = append(t.items, nil)
	t.byName[name] = id
	return id
}

func (t *table[D]) id(name string) (uint32, bool) {
	id, ok := t.byName[name]
	return id, ok
}

func (t *table[D]) name(id uint32) string {
	if int(id) >= len(t.names) {
		return ""
	}
	return t.names[id]
}

func (t *table[D]) decode(md *toml.MetaData, p toml.Primitive, id uint32) error {
	v := new(D)
	if err := md.PrimitiveDecode(p, v); err != nil {
		return err
	}
	t.items[id] = v
	return nil
}

func (t *table[D]) set(id uint32, v any) { t.items[id] = v.(*D) }
func (t *table[D]) get(id uint32) any    { return t.items[id] }

func (t *table[D]) prune(keep []bool) {
	for id := 1; id < len(t.items); id++ {
		if id >= len(keep) || !keep[id] {
			t.items[id] = nil
		}
	}
}
