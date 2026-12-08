package scheduling

import (
	"slices"
	"testing"
)

func TestCompactKeepsEntryOrder(t *testing.T) {
	var l EveryList
	pos := []uint32{l.Add(5), l.Add(6), l.Add(7), l.Add(8)}
	l.Remove(pos[1])
	l.Remove(pos[3])
	if got := l.AppendLive(nil); !slices.Equal(got, []uint32{5, 7}) {
		t.Fatalf("live %v before compacting, want [5 7]", got)
	}
	if p := l.Add(6); p != 4 {
		t.Fatalf("re-added at %d, want the end, 4", p)
	}
	if got := l.Compact(); !slices.Equal(got, []uint32{5, 7, 6}) {
		t.Fatalf("compacted %v, want [5 7 6]", got)
	}
}
