package scheduling

import (
	"slices"
	"testing"
)

func TestTakeKeepsOrderAndReusesMemory(t *testing.T) {
	var w Wheel
	w.Add(3, Entry{ID: 1})
	w.Add(3+Size, Entry{ID: 2})
	w.Add(4, Entry{ID: 3})
	w.Add(3, Entry{ID: 4})
	due := w.Take(3 + Size)
	if want := []Entry{{ID: 1}, {ID: 2}, {ID: 4}}; !slices.Equal(due, want) {
		t.Fatalf("took %v, want %v", due, want)
	}
	if w.Len() != 1 {
		t.Fatalf("len %d after take, want 1", w.Len())
	}
	w.Add(3, due[1]) // re-added for a later revolution while the taken slice is still in use
	w.Done(due)
	if got := w.Take(3); !slices.Equal(got, []Entry{{ID: 2}}) {
		t.Fatalf("re-added bucket %v, want [{2 0}]", got)
	}
}
