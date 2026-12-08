package core

import (
	"fmt"
	"reflect"

	"github.com/BemusedVermin/achlydesa-heron/engine/internal/loading"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/privilege"
)

// Reference names a definition in data and holds its ID after load.
type Reference[T any] struct {
	kind uint16
	id   uint32 // 0 means no definition
}

// MakeReference returns the reference to definition id of a kind; only the subsystem that owns definitions can make one, so a reference never names a definition that is not there.
func MakeReference[T any](_ privilege.Token, kind uint16, id uint32) Reference[T] {
	return Reference[T]{kind: kind, id: id}
}

// Kind returns the definition kind's index.
func (r *Reference[T]) Kind() uint16 { return r.kind }

// ID returns the definition's ID; 0 means none.
func (r *Reference[T]) ID() uint32 { return r.id }

// UnmarshalTOML decodes a definition name for resolution at load.
func (r *Reference[T]) UnmarshalTOML(v any) error {
	name, ok := v.(string)
	if !ok {
		return fmt.Errorf("expected a definition name, got %T", v)
	}
	res, err := loading.Resolve(loading.NamespaceDefinition, reflect.TypeFor[T](), name)
	if err != nil {
		return err
	}
	r.kind, r.id = res.Kind, res.ID
	return nil
}

// ReferenceLike lets saves rewrite any Reference[T] by definition name.
type ReferenceLike interface {
	ReferenceParts() (kind uint16, id uint32)
	SetReference(_ privilege.Token, kind uint16, id uint32)
}

// ReferenceParts returns the reference's kind and ID.
func (r *Reference[T]) ReferenceParts() (uint16, uint32) { return r.kind, r.id }

// SetReference sets, for saves and the loader, the reference's kind and ID.
func (r *Reference[T]) SetReference(_ privilege.Token, kind uint16, id uint32) {
	r.kind, r.id = kind, id
}

// CheckReference is a registered check with its decoded parameters.
type CheckReference struct{ Function, Parameters uint32 }

// UnmarshalTOML decodes { use = name, ... } for resolution at load.
func (r *CheckReference) UnmarshalTOML(v any) error {
	return decodeFunction(loading.NamespaceCheck, v, &r.Function, &r.Parameters)
}

// Unsaveable marks the type as one a save cannot hold.
func (CheckReference) Unsaveable() {}

// ClaimReference is a registered claim with its decoded parameters.
type ClaimReference struct{ Function, Parameters uint32 }

// UnmarshalTOML decodes { use = name, ... } for resolution at load.
func (r *ClaimReference) UnmarshalTOML(v any) error {
	return decodeFunction(loading.NamespaceClaim, v, &r.Function, &r.Parameters)
}

// Unsaveable marks the type as one a save cannot hold.
func (ClaimReference) Unsaveable() {}

// EffectReference is a registered effect with its decoded parameters.
type EffectReference struct{ Function, Parameters uint32 }

// UnmarshalTOML decodes { use = name, ... } for resolution at load.
func (r *EffectReference) UnmarshalTOML(v any) error {
	return decodeFunction(loading.NamespaceEffect, v, &r.Function, &r.Parameters)
}

// Unsaveable marks the type as one a save cannot hold.
func (EffectReference) Unsaveable() {}

func decodeFunction(namespace string, v any, function, parameters *uint32) error {
	res, err := loading.Resolve(namespace, nil, v)
	if err != nil {
		return err
	}
	*function, *parameters = res.ID, res.Parameters
	return nil
}
