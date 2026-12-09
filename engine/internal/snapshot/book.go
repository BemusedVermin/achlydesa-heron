// Package snapshot owns the section book that saves, restores and hashes the simulation, and the reflective value codec.
package snapshot

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"reflect"

	"github.com/BemusedVermin/achlydesa-heron/engine/internal/determinism"
)

// Section is one subsystem's share of a save: it puts its fields to the writer and takes them back from the reader.
type Section interface {
	Save(w *Writer) error
	Restore(r *Reader) error
}

// Hasher is implemented by a subsystem that contributes to the state hash.
type Hasher interface {
	Hash(h *determinism.Hasher)
}

// Writer collects a save's fields in the order they are put.
type Writer struct {
	keys []string
	vals []json.RawMessage
}

// Put adds a field; v is encoded now, so later changes to it do not show.
func (w *Writer) Put(name string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("engine: saving %s: %w", name, err)
	}
	w.keys = append(w.keys, name)
	w.vals = append(w.vals, b)
	return nil
}

// Reader holds a save's fields by name.
type Reader struct {
	raw   map[string]json.RawMessage
	world uint32 // the identity Get gives the entities it decodes
}

// Read parses a save written by a Book.
func Read(src io.Reader) (*Reader, error) {
	var raw map[string]json.RawMessage
	if err := json.NewDecoder(src).Decode(&raw); err != nil {
		return nil, fmt.Errorf("engine: reading save: %w", err)
	}
	return &Reader{raw: raw}, nil
}

// Get decodes a field into v, with numbers kept exact; a missing field leaves v alone.
func (r *Reader) Get(name string, v any) error {
	raw, ok := r.raw[name]
	if !ok {
		return nil
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(v); err != nil {
		return fmt.Errorf("engine: reading save field %s: %w", name, err)
	}
	adopt(reflect.ValueOf(v), r.world)
	return nil
}

// Book is the ordered list of sections a save is made of, and the ordered list of parts the state hash is made of.
type Book struct {
	Sections []Section // written and restored in this order
	Hashers  []Hasher  // hashed in this order
	World    uint32    // the identity of the world whose entities a restore decodes
}

// Save writes every section's fields as one JSON object, in section order.
func (b *Book) Save(dst io.Writer) error {
	var w Writer
	for _, s := range b.Sections {
		if err := s.Save(&w); err != nil {
			return err
		}
	}
	var out bytes.Buffer
	out.WriteByte('{')
	for i, k := range w.keys {
		if i > 0 {
			out.WriteByte(',')
		}
		key, _ := json.Marshal(k)
		out.Write(key)
		out.WriteByte(':')
		out.Write(w.vals[i])
	}
	out.WriteString("}\n")
	_, err := dst.Write(out.Bytes())
	return err
}

// Restore gives every section the save, in section order.
func (b *Book) Restore(r *Reader) error {
	r.world = b.World
	for _, s := range b.Sections {
		if err := s.Restore(r); err != nil {
			return err
		}
	}
	return nil
}

// Hash returns the hash of every part, in order.
func (b *Book) Hash() uint64 {
	h := determinism.NewHasher()
	for _, p := range b.Hashers {
		p.Hash(h)
	}
	return h.Sum()
}
