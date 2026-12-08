package engine

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"reflect"
	"slices"
	"sync"

	"github.com/BurntSushi/toml"

	"github.com/BemusedVermin/achlydesa-heron/engine/internal/tomlline"
)

// Ref names a definition in data and holds its ID after load.
type Ref[T any] struct {
	kind uint16
	id   uint32 // 0 means no definition
}

// UnmarshalTOML decodes a definition name for resolution at load.
func (r *Ref[T]) UnmarshalTOML(v any) error {
	l, err := currentLoader()
	if err != nil {
		return err
	}
	name, ok := v.(string)
	if !ok {
		return fmt.Errorf("expected a definition name, got %T", v)
	}
	kind, ok := l.r.kindByType[reflect.TypeFor[T]()]
	if !ok {
		return fmt.Errorf("definition type %s is not registered", reflect.TypeFor[T]())
	}
	id, ok := l.resolve(kind, name)
	if !ok {
		return fmt.Errorf("unknown %s %q", l.r.kinds[kind].name, name)
	}
	r.kind, r.id = kind, id
	return nil
}

// Def returns the definition a reference points to.
func Def[D any](s *Engine, ref Ref[D]) *D {
	if ref.id == 0 {
		return nil
	}
	items := s.defs[ref.kind].(*defTable[D]).items
	if int(ref.id) >= len(items) {
		return nil
	}
	return items[ref.id]
}

// CheckRef is a registered check with its decoded parameters.
type CheckRef struct{ fn, params uint32 }

// UnmarshalTOML decodes { use = name, ... } for resolution at load.
func (r *CheckRef) UnmarshalTOML(v any) (err error) {
	r.fn, r.params, err = decodeFnRef(v, fnCheck)
	return err
}

// ClaimRef is a registered claim with its decoded parameters.
type ClaimRef struct{ fn, params uint32 }

// UnmarshalTOML decodes { use = name, ... } for resolution at load.
func (r *ClaimRef) UnmarshalTOML(v any) (err error) {
	r.fn, r.params, err = decodeFnRef(v, fnClaim)
	return err
}

// EffectRef is a registered effect with its decoded parameters.
type EffectRef struct{ fn, params uint32 }

// UnmarshalTOML decodes { use = name, ... } for resolution at load.
func (r *EffectRef) UnmarshalTOML(v any) (err error) {
	r.fn, r.params, err = decodeFnRef(v, fnEffect)
	return err
}

// EventRef names a registered event type.
type EventRef struct{ id uint16 } // event index + 1; 0 means none

// UnmarshalTOML decodes an event name for resolution at load.
func (r *EventRef) UnmarshalTOML(v any) error {
	l, err := currentLoader()
	if err != nil {
		return err
	}
	name, _ := v.(string)
	id, ok := l.r.eventByName[name]
	if !ok {
		return fmt.Errorf("unknown event %q", name)
	}
	r.id = id + 1
	return nil
}

// ScopeRef says whose events a trigger hears: self, any, or the target of a registered relation.
type ScopeRef struct {
	kind     uint8
	relation uint16
}

// UnmarshalTOML decodes a scope name for resolution at load.
func (r *ScopeRef) UnmarshalTOML(v any) error {
	l, err := currentLoader()
	if err != nil {
		return err
	}
	name, _ := v.(string)
	switch name {
	case "self":
		*r = ScopeRef{kind: scopeSelf}
	case "any":
		*r = ScopeRef{kind: scopeAny}
	default:
		t, ok := l.r.tableByName[name]
		if !ok || !l.r.tables[t].rel {
			return fmt.Errorf("unknown scope %q: want self, any or a relation", name)
		}
		*r = ScopeRef{kind: scopeRelation, relation: t}
	}
	return nil
}

// Lookup returns the reference to a definition by its name in data, for setup code such as spawning a scene.
func Lookup[D any](s *Engine, name string) (Ref[D], bool) {
	kind, ok := s.reg.kindByType[reflect.TypeFor[D]()]
	if !ok {
		return Ref[D]{}, false
	}
	t := s.defs[kind].(*defTable[D])
	id, ok := t.byName[name]
	if !ok || t.items[id] == nil {
		return Ref[D]{}, false
	}
	return Ref[D]{kind: kind, id: id}, true
}

type defStore interface {
	clone() defStore
	declare(name string) uint32
	id(name string) (uint32, bool)
	name(id uint32) string
	decode(md *toml.MetaData, p toml.Primitive, id uint32) error
	set(id uint32, v any)
	prune(keep []bool)
}

// defTable holds one kind's definitions; IDs are stable across reloads, so a removed name leaves a nil slot.
type defTable[D any] struct {
	names  []string
	byName map[string]uint32
	items  []*D
}

func newDefTable[D any]() *defTable[D] {
	return &defTable[D]{names: []string{""}, byName: map[string]uint32{}, items: []*D{nil}}
}

func (t *defTable[D]) clone() defStore {
	return &defTable[D]{names: slices.Clone(t.names), byName: maps.Clone(t.byName), items: slices.Clone(t.items)}
}

func (t *defTable[D]) declare(name string) uint32 {
	if id, ok := t.byName[name]; ok {
		return id
	}
	id := uint32(len(t.names))
	t.names = append(t.names, name)
	t.items = append(t.items, nil)
	t.byName[name] = id
	return id
}

func (t *defTable[D]) id(name string) (uint32, bool) {
	id, ok := t.byName[name]
	return id, ok
}

func (t *defTable[D]) name(id uint32) string {
	if int(id) >= len(t.names) {
		return ""
	}
	return t.names[id]
}

func (t *defTable[D]) decode(md *toml.MetaData, p toml.Primitive, id uint32) error {
	v := new(D)
	if err := md.PrimitiveDecode(p, v); err != nil {
		return err
	}
	t.items[id] = v
	return nil
}

func (t *defTable[D]) set(id uint32, v any) { t.items[id] = v.(*D) }

func (t *defTable[D]) prune(keep []bool) {
	for id := 1; id < len(t.items); id++ {
		if id >= len(keep) || !keep[id] {
			t.items[id] = nil
		}
	}
}

type loader struct {
	s      *Engine
	r      *Registry
	defs   []defStore
	seen   [][]bool
	inline map[string]map[string]any // inline trigger contents by name, so a reused name must match
}

var (
	loadMu  sync.Mutex
	loading *loader
)

func currentLoader() (*loader, error) {
	if loading == nil {
		return nil, errors.New("engine: references decode only while loading data")
	}
	return loading, nil
}

func (l *loader) declare(kind uint16, name string) (uint32, bool) {
	id := l.defs[kind].declare(name)
	for int(id) >= len(l.seen[kind]) {
		l.seen[kind] = append(l.seen[kind], false)
	}
	dup := l.seen[kind][id]
	l.seen[kind][id] = true
	return id, !dup
}

func (l *loader) resolve(kind uint16, name string) (uint32, bool) {
	id, ok := l.defs[kind].id(name)
	return id, ok && int(id) < len(l.seen[kind]) && l.seen[kind][id]
}

func decodeFnRef(v any, want fnKind) (uint32, uint32, error) {
	l, err := currentLoader()
	if err != nil {
		return 0, 0, err
	}
	var name string
	var raw map[string]any
	switch x := v.(type) {
	case string:
		name = x
	case map[string]any:
		use, ok := x["use"].(string)
		if !ok {
			return 0, 0, fmt.Errorf("a %s reference needs use = name", want)
		}
		name, raw = use, maps.Clone(x)
		delete(raw, "use")
	default:
		return 0, 0, fmt.Errorf("expected a %s reference, got %T", want, v)
	}
	fn, ok := l.r.fnByName[name]
	if !ok || l.r.fns[fn].kind != want {
		return 0, 0, fmt.Errorf("unknown %s %q", want, name)
	}
	p, err := l.r.fns[fn].decode(l.s, raw)
	return fn, p, err
}

type dataFile struct {
	tomlline.File
	md   toml.MetaData
	raw  map[string]map[string]toml.Primitive
	defs []toml.Key
}

// load parses every TOML file in data and swaps in the definitions only if all of them decode.
func (s *Engine) load(data fs.FS) error {
	loadMu.Lock()
	defer loadMu.Unlock()
	l := &loader{s: s, r: s.reg, seen: make([][]bool, len(s.defs)), inline: map[string]map[string]any{}}
	for _, d := range s.defs {
		l.defs = append(l.defs, d.clone())
	}
	loading = l
	defer func() { loading = nil }()

	var files []*dataFile
	err := fs.WalkDir(data, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || path.Ext(p) != ".toml" {
			return err
		}
		b, err := fs.ReadFile(data, p)
		if err != nil {
			return err
		}
		f := &dataFile{File: tomlline.File{Path: p, Text: string(b)}}
		if f.md, err = toml.Decode(f.Text, &f.raw); err != nil {
			return fmt.Errorf("%s: %w", p, err)
		}
		files = append(files, f)
		return nil
	})
	if err != nil {
		return err
	}

	for _, f := range files {
		for _, k := range f.md.Keys() {
			if len(k) == 1 {
				if _, ok := l.r.kindByName[k[0]]; !ok {
					return f.ErrorAt(k, "unknown definition kind %q", k[0])
				}
			}
			if len(k) == 3 && k[0] == l.r.kinds[kindTemplate].name && !l.templateKey(k[2]) {
				return f.ErrorAt(k, "template %q: unknown component %q", k[1], k[2])
			}
			if len(k) != 2 || slices.ContainsFunc(f.defs, func(o toml.Key) bool { return slices.Equal(o, k) }) {
				continue
			}
			if _, fresh := l.declare(l.r.kindByName[k[0]], k[1]); !fresh {
				return f.ErrorAt(k, "%s %q is defined twice", k[0], k[1])
			}
			f.defs = append(f.defs, k)
		}
	}
	for _, f := range files {
		for _, k := range f.defs {
			kind := l.r.kindByName[k[0]]
			id, _ := l.defs[kind].id(k[1])
			p := f.raw[k[0]][k[1]]
			if kind == kindTemplate {
				err = l.decodeTemplate(f, p, k[1], id)
			} else {
				err = l.defs[kind].decode(&f.md, p, id)
			}
			if err != nil {
				return fmt.Errorf("%s: %s %q: %w", f.Path, k[0], k[1], err)
			}
			if kind == kindAction && len(l.defs[kind].(*defTable[ActionDef]).items[id].Phases) == 0 {
				return f.ErrorAt(k, "action %q has no phases", k[1])
			}
			if kind == kindTemplate {
				own, over := 0, -1
				for i, ch := range l.defs[kind].(*defTable[TemplateDef]).items[id].children {
					if ch.relation == coreResourceOf+1 {
						if own++; own == 65 {
							over = i
						}
					}
				}
				if own > 64 {
					return f.ChildError(k, over, "template %q: %d children relate with resource_of, but an entity has at most 64 own resources", k[1], own)
				}
			}
		}
		if un := f.md.Undecoded(); len(un) > 0 {
			return f.ErrorAt(un[0], "unknown field %q", un[0].String())
		}
	}
	for kind, d := range l.defs {
		d.prune(l.seen[kind])
	}
	s.defs = l.defs
	return nil
}

func (l *loader) templateKey(key string) bool {
	t, ok := l.r.tableByName[key]
	return slices.Contains(reservedKeys, key) || ok && !l.r.tables[t].core && !l.r.tables[t].rel
}

func (l *loader) decodeTemplate(f *dataFile, p toml.Primitive, name string, id uint32) error {
	md := &f.md
	var raw map[string]toml.Primitive
	if err := md.PrimitiveDecode(p, &raw); err != nil {
		return err
	}
	for key := range raw {
		if !l.templateKey(key) {
			return fmt.Errorf("unknown component %q", key)
		}
	}
	t := &TemplateDef{}
	for ti, tt := range l.r.tables {
		v, ok := raw[tt.name]
		if !ok || tt.core || tt.rel {
			continue
		}
		val, err := l.s.tables[ti].decode(md, v)
		if err != nil {
			return err
		}
		t.components = append(t.components, templateValue{table: uint16(ti), value: val})
	}
	if v, ok := raw["policy"]; ok {
		var policy string
		if err := md.PrimitiveDecode(v, &policy); err != nil {
			return err
		}
		fn, ok := l.r.fnByName[policy]
		if !ok || l.r.fns[fn].kind != fnPolicy {
			return fmt.Errorf("unknown policy %q", policy)
		}
		t.policy = uint16(fn)
	}
	if v, ok := raw["place"]; ok {
		place := true
		if err := md.PrimitiveDecode(v, &place); err != nil {
			return err
		}
		t.unplaced = !place
	}
	if v, ok := raw["every_tick"]; ok {
		if err := md.PrimitiveDecode(v, &t.everyTick); err != nil {
			return err
		}
	}
	if v, ok := raw["scope"]; ok {
		var mode string
		if err := md.PrimitiveDecode(v, &mode); err != nil {
			return err
		}
		m := slices.Index(l.r.modes, mode)
		if m < 0 {
			return fmt.Errorf("unknown mode %q", mode)
		}
		t.scope, t.scoped = ModeID(m), true
	}
	if v, ok := raw["child"]; ok {
		var children []struct {
			Template Ref[TemplateDef] `toml:"template"`
			Relate   string           `toml:"relate"`
		}
		if err := md.PrimitiveDecode(v, &children); err != nil {
			return err
		}
		for _, ch := range children {
			c := templateChild{template: ch.Template}
			if ch.Relate != "" {
				rel, ok := l.r.tableByName[ch.Relate]
				if !ok || !l.r.tables[rel].rel {
					return fmt.Errorf("unknown relation %q", ch.Relate)
				}
				c.relation = rel + 1
			}
			t.children = append(t.children, c)
		}
	}
	if v, ok := raw["trigger"]; ok {
		var triggers []struct {
			Name string `toml:"name"`
			TriggerDef
		}
		if err := md.PrimitiveDecode(v, &triggers); err != nil {
			return err
		}
		var contents []map[string]any
		if err := md.PrimitiveDecode(v, &contents); err != nil {
			return err
		}
		for i := range triggers {
			if triggers[i].Name == "" {
				return f.TriggerError(name, i, "trigger %d has no name", i)
			}
			if triggers[i].On.id == 0 {
				return fmt.Errorf("trigger %d has no on = event", i)
			}
			if prev, ok := l.inline[triggers[i].Name]; ok {
				if !reflect.DeepEqual(prev, contents[i]) {
					return f.TriggerError(name, i, "inline trigger %q is already defined with different contents", triggers[i].Name)
				}
				tid, _ := l.defs[kindTrigger].id(triggers[i].Name)
				ref := Ref[TriggerDef]{kind: kindTrigger, id: tid}
				if slices.Contains(t.triggers, ref) {
					return f.TriggerError(name, i, "inline trigger %q is listed twice in this template", triggers[i].Name)
				}
				t.triggers = append(t.triggers, ref)
				continue
			}
			tid, fresh := l.declare(kindTrigger, triggers[i].Name)
			if !fresh {
				return f.TriggerError(name, i, "trigger %q is defined twice", triggers[i].Name)
			}
			l.inline[triggers[i].Name] = contents[i]
			l.defs[kindTrigger].set(tid, &triggers[i].TriggerDef)
			t.triggers = append(t.triggers, Ref[TriggerDef]{kind: kindTrigger, id: tid})
		}
	}
	l.defs[kindTemplate].set(id, t)
	return nil
}

// refLike lets saves rewrite any Ref[T] by definition name.
type refLike interface {
	refParts() (kind uint16, id uint32)
	setRef(kind uint16, id uint32)
}

func (r *Ref[T]) refParts() (uint16, uint32)    { return r.kind, r.id }
func (r *Ref[T]) setRef(kind uint16, id uint32) { r.kind, r.id = kind, id }
