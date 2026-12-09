package determinism

import (
	"encoding/binary"
	"hash"
	"hash/fnv"
	"math"
	"reflect"

	"github.com/BemusedVermin/achlydesa-heron/engine/core"
)

var entityType = reflect.TypeFor[core.Entity]()

// Hasher accumulates a 64-bit FNV-1a hash.
type Hasher struct {
	h   hash.Hash64
	buf [8]byte
}

// NewHasher returns an empty hasher.
func NewHasher() *Hasher { return &Hasher{h: fnv.New64a()} }

// Uint64 hashes v as 8 little-endian bytes.
func (h *Hasher) Uint64(v uint64) {
	binary.LittleEndian.PutUint64(h.buf[:], v)
	h.h.Write(h.buf[:])
}

// Write hashes b as is.
func (h *Hasher) Write(b []byte) (int, error) { return h.h.Write(b) }

// Sum returns the hash so far.
func (h *Hasher) Sum() uint64 { return h.h.Sum64() }

// Value hashes v's contents, following pointers and interfaces up to 32 levels deep; a map hashes only its length.
func (h *Hasher) Value(v reflect.Value) { h.value(v, 0) }

func (h *Hasher) value(v reflect.Value, depth int) {
	if depth > 32 {
		return
	}
	switch v.Kind() {
	case reflect.Bool:
		if v.Bool() {
			h.Uint64(1)
		} else {
			h.Uint64(0)
		}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		h.Uint64(uint64(v.Int()))
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		h.Uint64(v.Uint())
	case reflect.Float32, reflect.Float64:
		h.Uint64(math.Float64bits(v.Float()))
	case reflect.String:
		h.h.Write([]byte(v.String()))
	case reflect.Slice, reflect.Array:
		h.Uint64(uint64(v.Len()))
		for i := range v.Len() {
			h.value(v.Index(i), depth+1)
		}
	case reflect.Struct:
		if v.Type() == entityType {
			h.value(v.Field(0), depth+1) // the ID and generation, never the world, which differs between engines
			return
		}
		for i := range v.NumField() {
			h.value(v.Field(i), depth+1)
		}
	case reflect.Pointer, reflect.Interface:
		if !v.IsNil() {
			h.value(v.Elem(), depth+1)
		}
	case reflect.Map:
		h.Uint64(uint64(v.Len()))
	}
}
