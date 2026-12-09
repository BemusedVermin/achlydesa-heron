package snapshot

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"unsafe"

	"github.com/BemusedVermin/achlydesa-heron/engine/core"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/privilege"
)

// Names turns definition references into names and back, so a save holds names and stays valid when definitions are renumbered.
type Names interface {
	ReferenceName(kind uint16, id uint32) (kindName, name string)
	ReferenceByName(kindName, name string) (kind uint16, id uint32, err error)
}

// Unsaveable is implemented by a type a save cannot hold, such as a reference to a registered function.
type Unsaveable interface{ Unsaveable() }

var (
	entityType        = reflect.TypeFor[core.Entity]()
	referenceLikeType = reflect.TypeFor[core.ReferenceLike]()
	unsaveableType    = reflect.TypeFor[Unsaveable]()
	errBadSave        = errors.New("value does not match its type")
)

// exposed returns an addressable value whose unexported fields can be read and set.
func exposed(v reflect.Value) reflect.Value {
	return reflect.NewAt(v.Type(), unsafe.Pointer(v.UnsafeAddr())).Elem()
}

// Shape describes a type's layout as a string, so a save made before a component changed shape is refused.
func Shape(t reflect.Type) string { return shapeOf(t, map[reflect.Type]bool{}) }

func shapeOf(t reflect.Type, seen map[reflect.Type]bool) string {
	switch t.Kind() {
	case reflect.Struct:
		if t == entityType {
			return "entity"
		}
		if reflect.PointerTo(t).Implements(referenceLikeType) {
			return "reference"
		}
		if seen[t] {
			return "recursive"
		}
		seen[t] = true
		var b strings.Builder
		b.WriteString("{")
		for i := range t.NumField() {
			fmt.Fprintf(&b, "%s %s;", t.Field(i).Name, shapeOf(t.Field(i).Type, seen))
		}
		b.WriteString("}")
		return b.String()
	case reflect.Pointer:
		return "*" + shapeOf(t.Elem(), seen)
	case reflect.Slice:
		return "[]" + shapeOf(t.Elem(), seen)
	case reflect.Array:
		return fmt.Sprintf("[%d]%s", t.Len(), shapeOf(t.Elem(), seen))
	case reflect.Map:
		return "map[" + shapeOf(t.Key(), seen) + "]" + shapeOf(t.Elem(), seen)
	default:
		return t.Kind().String()
	}
}

// Saveable returns the error Encode would give for some value of type t, or nil.
func Saveable(t reflect.Type) error { return saveable(t, map[reflect.Type]bool{}) }

func saveable(t reflect.Type, seen map[reflect.Type]bool) error {
	if seen[t] || t == entityType || reflect.PointerTo(t).Implements(referenceLikeType) {
		return nil
	}
	seen[t] = true
	if t.Implements(unsaveableType) {
		return fmt.Errorf("%s values cannot be saved", t)
	}
	switch t.Kind() {
	case reflect.Bool, reflect.String, reflect.Float32, reflect.Float64,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return nil
	case reflect.Pointer, reflect.Slice, reflect.Array:
		return saveable(t.Elem(), seen)
	case reflect.Struct:
		for i := range t.NumField() {
			if err := saveable(t.Field(i).Type, seen); err != nil {
				return err
			}
		}
		return nil
	}
	return fmt.Errorf("%s values cannot be saved", t)
}

// Codec encodes and decodes values by reflection, entities as their ID and generation and definition references by name.
type Codec struct {
	Names Names
	World uint32 // the identity of the world whose entities it decodes
}

// Encode encodes v as a tree of plain values that marshals to JSON.
func (c Codec) Encode(v reflect.Value) (any, error) {
	v = exposed(v)
	t := v.Type()
	switch {
	case t == entityType:
		return v.Interface().(core.Entity), nil
	case reflect.PointerTo(t).Implements(referenceLikeType):
		kind, id := v.Addr().Interface().(core.ReferenceLike).ReferenceParts()
		if id == 0 {
			return nil, nil
		}
		kindName, name := c.Names.ReferenceName(kind, id)
		return []string{kindName, name}, nil
	case t.Implements(unsaveableType):
		return nil, fmt.Errorf("%s values cannot be saved", t)
	}
	switch t.Kind() {
	case reflect.Bool:
		return v.Bool(), nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return v.Int(), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return v.Uint(), nil
	case reflect.Float32, reflect.Float64:
		return v.Float(), nil
	case reflect.String:
		return v.String(), nil
	case reflect.Pointer:
		if v.IsNil() {
			return nil, nil
		}
		return c.Encode(v.Elem())
	case reflect.Slice, reflect.Array, reflect.Struct:
		if t.Kind() == reflect.Slice && v.IsNil() {
			return nil, nil
		}
		n, at := v.Len, v.Index
		if t.Kind() == reflect.Struct {
			n, at = v.NumField, v.Field
		}
		out := make([]any, 0, n())
		for i := range n() {
			x, err := c.Encode(at(i))
			if err != nil {
				return nil, err
			}
			out = append(out, x)
		}
		return out, nil
	}
	return nil, fmt.Errorf("%s values cannot be saved", t)
}

// Decode decodes data, as Reader.Get produced it from what Encode made, into v.
func (c Codec) Decode(v reflect.Value, data any) error {
	v = exposed(v)
	t := v.Type()
	switch {
	case t == entityType:
		b, err := json.Marshal(data)
		if err != nil {
			return err
		}
		var e core.Entity
		if err := e.UnmarshalJSON(b); err != nil {
			return err
		}
		v.Set(reflect.ValueOf(core.Wrap(privilege.Token{}, c.World, e.Raw(privilege.Token{}))))
		return nil
	case reflect.PointerTo(t).Implements(referenceLikeType):
		v.SetZero()
		if data == nil {
			return nil
		}
		parts, _ := data.([]any)
		if len(parts) != 2 {
			return errBadSave
		}
		kindName, _ := parts[0].(string)
		name, _ := parts[1].(string)
		kind, id, err := c.Names.ReferenceByName(kindName, name)
		if err != nil {
			return err
		}
		v.Addr().Interface().(core.ReferenceLike).SetReference(privilege.Token{}, kind, id)
		return nil
	}
	switch t.Kind() {
	case reflect.Bool:
		b, ok := data.(bool)
		if !ok {
			return errBadSave
		}
		v.SetBool(b)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n, ok := data.(json.Number)
		i, err := n.Int64()
		if !ok || err != nil {
			return errBadSave
		}
		v.SetInt(i)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		n, ok := data.(json.Number)
		u, err := strconv.ParseUint(string(n), 10, 64)
		if !ok || err != nil {
			return errBadSave
		}
		v.SetUint(u)
	case reflect.Float32, reflect.Float64:
		n, ok := data.(json.Number)
		x, err := n.Float64()
		if !ok || err != nil {
			return errBadSave
		}
		v.SetFloat(x)
	case reflect.String:
		str, ok := data.(string)
		if !ok {
			return errBadSave
		}
		v.SetString(str)
	case reflect.Pointer:
		v.SetZero()
		if data == nil {
			return nil
		}
		v.Set(reflect.New(t.Elem()))
		return c.Decode(v.Elem(), data)
	case reflect.Slice, reflect.Array, reflect.Struct:
		v.SetZero()
		if data == nil && t.Kind() == reflect.Slice {
			return nil
		}
		items, ok := data.([]any)
		if !ok {
			return errBadSave
		}
		at := v.Index
		switch t.Kind() {
		case reflect.Slice:
			v.Set(reflect.MakeSlice(t, len(items), len(items)))
		case reflect.Array:
			if len(items) != t.Len() {
				return errBadSave
			}
		case reflect.Struct:
			if len(items) != t.NumField() {
				return errBadSave
			}
			at = v.Field
		}
		for i, item := range items {
			if err := c.Decode(at(i), item); err != nil {
				return err
			}
		}
	default:
		return fmt.Errorf("%s values cannot be restored", t)
	}
	return nil
}

// adopt gives every entity v holds through pointers, slices, arrays and structs, though not maps or interfaces, the world identity given.
func adopt(v reflect.Value, world uint32) {
	if !holdsEntity(v.Type(), map[reflect.Type]bool{}) {
		return
	}
	switch v.Kind() {
	case reflect.Pointer:
		if !v.IsNil() {
			adopt(v.Elem(), world)
		}
	case reflect.Slice, reflect.Array:
		for i := range v.Len() {
			adopt(v.Index(i), world)
		}
	case reflect.Struct:
		if v.Type() == entityType {
			v = exposed(v)
			e := v.Interface().(core.Entity)
			v.Set(reflect.ValueOf(core.Wrap(privilege.Token{}, world, e.Raw(privilege.Token{}))))
			return
		}
		for i := range v.NumField() {
			adopt(v.Field(i), world)
		}
	}
}

// holdsEntity reports whether a value of type t can hold an entity that adopt reaches.
func holdsEntity(t reflect.Type, seen map[reflect.Type]bool) bool {
	if t == entityType {
		return true
	}
	if seen[t] {
		return false
	}
	seen[t] = true
	switch t.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Array:
		return holdsEntity(t.Elem(), seen)
	case reflect.Struct:
		for i := range t.NumField() {
			if holdsEntity(t.Field(i).Type, seen) {
				return true
			}
		}
	}
	return false
}
