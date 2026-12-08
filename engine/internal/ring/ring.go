// Package ring keeps the last N items pushed, reusing each overwritten item's memory.
package ring

// Ring holds up to a fixed number of items, oldest first.
type Ring[T any] struct {
	items     []T
	head, len int
}

// New returns a ring that keeps the last n items; with n of 0 it keeps none.
func New[T any](n int) Ring[T] { return Ring[T]{items: make([]T, n)} }

// Push returns the slot for a new item, which is the oldest item's once the ring is full, or nil if it keeps none.
func (r *Ring[T]) Push() *T {
	n := len(r.items)
	if n == 0 {
		return nil
	}
	slot := &r.items[(r.head+r.len)%n]
	if r.len < n {
		r.len++
	} else {
		r.head = (r.head + 1) % n
	}
	return slot
}

// Slots returns every slot, held or not, so a caller can give each one reusable memory up front.
func (r *Ring[T]) Slots() []T { return r.items }

// Len returns the number of items held.
func (r *Ring[T]) Len() int { return r.len }

// At returns the i-th item held, oldest first.
func (r *Ring[T]) At(i int) *T { return &r.items[(r.head+i)%len(r.items)] }
