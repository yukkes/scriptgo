package core

// PopTyped implements indexed pop on an ordinary typed array, with no
// prototype-index overrides. Empty arrays, holes and present undefined
// all produce undefined; a removed slot never remains visible to aliases.
func (a *Array[T]) PopTyped() (T, bool) {
	var zero T
	if a.length == 0 {
		return zero, false
	}
	a.length--
	slot, ok := a.slots[a.length]
	delete(a.slots, a.length)
	if !ok || slot.undefined {
		return zero, false
	}
	return slot.value, true
}
