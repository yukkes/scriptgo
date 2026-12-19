package core

// Reverse preserves this native array's identity and the presence state of
// every slot. The dense path swaps in place. Sparse storage relocates only
// present slots, including present undefined, regardless of logical length.
func (a *Array[T]) Reverse() *Array[T] {
	if a.length < 2 || len(a.slots) == 0 {
		return a
	}
	last := a.length - 1
	if uint64(len(a.slots)) == uint64(a.length) {
		for left := uint32(0); left < a.length/2; left++ {
			right := last - left
			a.slots[left], a.slots[right] = a.slots[right], a.slots[left]
		}
	} else {
		reversed := make(map[uint32]arraySlot[T], len(a.slots))
		for index, state := range a.slots {
			reversed[last-index] = state
		}
		a.slots = reversed
	}
	return a
}
