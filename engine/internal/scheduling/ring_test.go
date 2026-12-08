package scheduling

import (
	"slices"
	"testing"
)

func TestKeepsLastN(t *testing.T) {
	r := NewRing[int](3)
	for i := range 5 {
		*r.Push() = i
	}
	var got []int
	for i := range r.Len() {
		got = append(got, *r.At(i))
	}
	if !slices.Equal(got, []int{2, 3, 4}) {
		t.Fatalf("held %v, want [2 3 4]", got)
	}
	if empty := NewRing[int](0); empty.Push() != nil || empty.Len() != 0 {
		t.Fatal("a ring of 0 kept an item")
	}
}
