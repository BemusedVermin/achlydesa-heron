// Package determinism owns determinism: named random streams from one seed and the state hash.
package determinism

import (
	"hash/fnv"
	"io"
	"math/rand/v2"
)

// Streams is every stream derived from a seed, in derivation order.
type Streams struct {
	seed  uint64
	names []string
	pcgs  []*rand.PCG
}

// NewStreams returns a set of streams derived from seed.
func NewStreams(seed uint64) Streams { return Streams{seed: seed} }

// Derive returns a new stream seeded by the seed and the FNV-1a hash of name.
func (s *Streams) Derive(name string) *rand.Rand {
	h := fnv.New64a()
	h.Write([]byte(name))
	p := rand.NewPCG(s.seed, h.Sum64())
	s.names = append(s.names, name)
	s.pcgs = append(s.pcgs, p)
	return rand.New(p)
}

// Save returns every stream's state by name.
func (s *Streams) Save() map[string][]byte {
	m := map[string][]byte{}
	for i, p := range s.pcgs {
		m[s.names[i]], _ = p.MarshalBinary()
	}
	return m
}

// Restore sets the state of every stream named in m.
func (s *Streams) Restore(m map[string][]byte) error {
	for i, name := range s.names {
		if b, ok := m[name]; ok {
			if err := s.pcgs[i].UnmarshalBinary(b); err != nil {
				return err
			}
		}
	}
	return nil
}

// WriteStates writes every stream's state to w in derivation order.
func (s *Streams) WriteStates(w io.Writer) {
	for _, p := range s.pcgs {
		b, _ := p.MarshalBinary()
		w.Write(b)
	}
}
