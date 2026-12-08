package lookup

import (
	"slices"
	"testing"
)

func TestRemoveMovesLastIntoPlace(t *testing.T) {
	var x ByTarget
	for id := range uint32(4) {
		if pos := x.Add(7, id+10); pos != id {
			t.Fatalf("slot %d at position %d, want %d", id+10, pos, id)
		}
	}
	if moved := x.Remove(7, 1); moved != 13 {
		t.Fatalf("moved %d, want the last slot 13", moved)
	}
	if got := x.Of(7); !slices.Equal(got, []uint32{10, 13, 12}) {
		t.Fatalf("slots %v, want [10 13 12]", got)
	}
	if x.Of(99) != nil {
		t.Fatal("an unseen target has slots")
	}
}
