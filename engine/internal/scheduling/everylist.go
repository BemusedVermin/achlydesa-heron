package scheduling

const dead = ^uint32(0)

// EveryList holds slots in the order they were added; its zero value is empty.
type EveryList struct{ ids []uint32 }

// Add appends id and returns its position, which the caller keeps for Remove.
func (l *EveryList) Add(id uint32) uint32 {
	l.ids = append(l.ids, id)
	return uint32(len(l.ids) - 1)
}

// Remove marks the slot at pos removed until the next Compact.
func (l *EveryList) Remove(pos uint32) { l.ids[pos] = dead }

// Compact drops removed slots, keeping the order of the rest, and returns them; the slot at index i now has position i.
func (l *EveryList) Compact() []uint32 {
	n := 0
	for _, id := range l.ids {
		if id != dead {
			l.ids[n] = id
			n++
		}
	}
	l.ids = l.ids[:n]
	return l.ids
}

// AppendLive appends the slots not removed to buf, in order, and returns it.
func (l *EveryList) AppendLive(buf []uint32) []uint32 {
	for _, id := range l.ids {
		if id != dead {
			buf = append(buf, id)
		}
	}
	return buf
}

// Set replaces the list with ids, which it keeps; the slot at index i has position i.
func (l *EveryList) Set(ids []uint32) { l.ids = ids }
