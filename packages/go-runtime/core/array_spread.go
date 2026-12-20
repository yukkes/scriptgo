package core

// AppendOrdinarySpread models the unmodified Array iterator for a fresh
// nonescaping literal builder. Unlike SliceNativeChecked, the iterator
// gets each index: a hole becomes an own undefined slot. A real element
// (including an identity-bearing reference) is copied without coercion.
func (a *Array[T]) AppendOrdinarySpread(src *Array[T], notIterable Text) *Thrown {
	if a == nil || a == src {
		panic("scriptgo: invalid ordinary spread builder")
	}
	if src == nil {
		return ThrowError(NewTypeErrorMessage(notIterable))
	}
	start, count := a.length, src.length
	if uint64(start)+uint64(count) > 4294967295 {
		return ThrowError(NewRangeErrorMessage(asciiText("Invalid array length")))
	}
	if count == 0 {
		return nil
	}
	if a.slots == nil {
		a.slots = make(map[uint32]arraySlot[T])
	}
	for i := uint32(0); i < count; i++ {
		slot, ok := src.slots[i]
		if !ok {
			slot.undefined = true
		}
		a.slots[start+i] = slot
	}
	a.length = start + count
	return nil
}
