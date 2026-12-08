// Package bytarget indexes action slots by the entity ID their intent targets, with constant-time removal.
package bytarget

// Index holds each target's action slots, unordered; its zero value is empty.
type Index struct{ by [][]uint32 }

// Add records id under target and returns its position there, which the caller keeps for Remove.
func (x *Index) Add(target, id uint32) uint32 {
	for int(target) >= len(x.by) {
		x.by = append(x.by, nil)
	}
	x.by[target] = append(x.by[target], id)
	return uint32(len(x.by[target]) - 1)
}

// Remove drops the slot at pos under target by moving the last slot into its place, and returns that moved slot, whose position is now pos.
func (x *Index) Remove(target, pos uint32) (moved uint32) {
	l := x.by[target]
	last := l[len(l)-1]
	l[pos] = last
	x.by[target] = l[:len(l)-1]
	return last
}

// Of returns target's slots, valid until the next change.
func (x *Index) Of(target uint32) []uint32 {
	if int(target) < len(x.by) {
		return x.by[target]
	}
	return nil
}
