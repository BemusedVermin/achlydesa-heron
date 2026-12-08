package content

import (
	"fmt"
	"io/fs"
	"path"
	"reflect"
	"slices"

	"github.com/BurntSushi/toml"

	"github.com/BemusedVermin/achlydesa-heron/engine/internal/loading"
)

// File is one data file being loaded; its methods report errors at the line of a key.
type File struct {
	source
	Metadata toml.MetaData
	raw      map[string]map[string]toml.Primitive
	defs     []toml.Key
}

// Loader is one load in progress: the definitions it will swap in and how names resolve to them.
type Loader struct {
	d      *Definitions
	stores []store
	seen   [][]bool
	inline map[string]map[string]any
}

// Declare adds the named definition of a kind, and reports whether this load had not declared it yet.
func (l *Loader) Declare(kind uint16, name string) (uint32, bool) {
	id := l.stores[kind].declare(name)
	for int(id) >= len(l.seen[kind]) {
		l.seen[kind] = append(l.seen[kind], false)
	}
	dup := l.seen[kind][id]
	l.seen[kind][id] = true
	return id, !dup
}

// ID returns the ID of the named definition of a kind in this load.
func (l *Loader) ID(kind uint16, name string) (uint32, bool) { return l.stores[kind].id(name) }

// Set stores a decoded definition, a *D of the kind's type.
func (l *Loader) Set(kind uint16, id uint32, def any) { l.stores[kind].set(id, def) }

// Inline returns the contents an inline definition of that name was declared with, if one was.
func (l *Loader) Inline(name string) (map[string]any, bool) {
	c, ok := l.inline[name]
	return c, ok
}

// SetInline records the contents an inline definition was declared with, so a reused name must match.
func (l *Loader) SetInline(name string, contents map[string]any) { l.inline[name] = contents }

func (l *Loader) resolve(kind uint16, name string) (uint32, bool) {
	id, ok := l.stores[kind].id(name)
	return id, ok && int(id) < len(l.seen[kind]) && l.seen[kind][id]
}

// Resolve answers references while data loads (loading.Resolver).
func (l *Loader) Resolve(ns string, t reflect.Type, v any) (loading.Resolved, error) {
	if ns == loading.NamespaceDefinition {
		kind, ok := l.d.schema.byType[t]
		if !ok {
			return loading.Resolved{}, fmt.Errorf("definition type %s is not registered", t)
		}
		name, _ := v.(string)
		id, ok := l.resolve(kind, name)
		if !ok {
			return loading.Resolved{}, fmt.Errorf("unknown %s %q", l.d.schema.kinds[kind].name, name)
		}
		return loading.Resolved{Kind: kind, ID: id}, nil
	}
	fn, ok := l.d.ns[ns]
	if !ok {
		return loading.Resolved{}, fmt.Errorf("engine: nothing resolves %s references", ns)
	}
	return fn(t, v)
}

// Load parses every TOML file in data and swaps in the definitions only if all of them decode.
func (d *Definitions) Load(data fs.FS) error {
	l := &Loader{d: d, seen: make([][]bool, len(d.stores)), inline: map[string]map[string]any{}}
	for _, s := range d.stores {
		l.stores = append(l.stores, s.clone())
	}
	return loading.Load(l, func() error {
		if err := l.load(data); err != nil {
			return err
		}
		d.stores = l.stores
		return nil
	})
}

func (l *Loader) load(data fs.FS) error {
	schema := l.d.schema
	var files []*File
	err := fs.WalkDir(data, ".", func(p string, de fs.DirEntry, err error) error {
		if err != nil || de.IsDir() || path.Ext(p) != ".toml" {
			return err
		}
		b, err := fs.ReadFile(data, p)
		if err != nil {
			return err
		}
		f := &File{source: source{Path: p, Text: string(b)}}
		if f.Metadata, err = toml.Decode(f.Text, &f.raw); err != nil {
			return fmt.Errorf("%s: %w", p, err)
		}
		files = append(files, f)
		return nil
	})
	if err != nil {
		return err
	}

	for _, f := range files {
		for _, k := range f.Metadata.Keys() {
			if len(k) == 1 {
				if _, ok := schema.byName[k[0]]; !ok {
					return f.ErrorAt(k, "unknown definition kind %q", k[0])
				}
			}
			if kind, ok := schema.byName[k[0]]; ok && len(k) == 3 && l.d.hooks[kind].Key != nil {
				if err := l.d.hooks[kind].Key(f, k); err != nil {
					return err
				}
			}
			if len(k) != 2 || slices.ContainsFunc(f.defs, func(o toml.Key) bool { return slices.Equal(o, k) }) {
				continue
			}
			if _, fresh := l.Declare(schema.byName[k[0]], k[1]); !fresh {
				return f.ErrorAt(k, "%s %q is defined twice", k[0], k[1])
			}
			f.defs = append(f.defs, k)
		}
	}
	for _, f := range files {
		for _, k := range f.defs {
			kind := schema.byName[k[0]]
			id, _ := l.stores[kind].id(k[1])
			p := f.raw[k[0]][k[1]]
			h := l.d.hooks[kind]
			if h.Decode != nil {
				err = h.Decode(l, f, p, k[1], id)
			} else {
				err = l.stores[kind].decode(&f.Metadata, p, id)
			}
			if err != nil {
				return fmt.Errorf("%s: %s %q: %w", f.Path, k[0], k[1], err)
			}
			if h.Check != nil {
				if err := h.Check(f, k, l.stores[kind].get(id)); err != nil {
					return err
				}
			}
		}
		if un := f.Metadata.Undecoded(); len(un) > 0 {
			return f.ErrorAt(un[0], "unknown field %q", un[0].String())
		}
	}
	for kind, s := range l.stores {
		s.prune(l.seen[kind])
	}
	return nil
}
