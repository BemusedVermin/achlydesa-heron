// Package scheduling owns the scheduling structures of actions and input: a hashed timing wheel, an every-effects list and a ring of recent input.
package scheduling

// Size is the number of buckets.
const Size = 256

// Entry is one scheduled action slot and the generation it was scheduled with.
type Entry struct{ ID, Gen uint32 }

// Wheel holds entries in buckets; its zero value is empty and ready to use.
type Wheel struct {
	buckets [Size][]Entry
	spare   []Entry
	n       int
}

// Add appends e to the bucket of tick at.
func (w *Wheel) Add(at uint64, e Entry) {
	b := at % Size
	w.buckets[b] = append(w.buckets[b], e)
	w.n++
}

// Take empties tick's bucket and returns its entries in the order they were added; hand them back with Done.
func (w *Wheel) Take(tick uint64) []Entry {
	b := tick % Size
	due := w.buckets[b]
	w.buckets[b] = w.spare[:0]
	w.n -= len(due)
	return due
}

// Done keeps the memory of a slice Take returned for the next Take.
func (w *Wheel) Done(due []Entry) { w.spare = due[:0] }

// Len returns the number of entries across all buckets.
func (w *Wheel) Len() int { return w.n }

// Bucket returns bucket b's entries, for saving.
func (w *Wheel) Bucket(b int) []Entry { return w.buckets[b] }
