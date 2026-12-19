package core

// ArrayIndexOf handles the typed one-argument form. Holes and explicit
// undefined are not equal to any supported needle. Typed storage has no
// getters, so a sparse key scan with a minimum index has the same result
// as scanning all canonical indices, even near the maximum array length.
func ArrayIndexOf[T comparable](a *Array[T], needle T) float64 {
	first := ^uint32(0)
	for index, slot := range a.slots {
		if index < first && !slot.undefined && slot.value == needle {
			first = index
		}
	}
	if first == ^uint32(0) {
		return -1
	}
	return float64(first)
}

// ArrayIncludes uses SameValueZero for the same typed operands. Of the
// admitted types (number, bool, text and reference pointers), only numbers
// can compare unequal to themselves. Their only such value is NaN.
func ArrayIncludes[T comparable](a *Array[T], needle T) bool {
	for _, slot := range a.slots {
		if !slot.undefined &&
			(slot.value == needle || (needle != needle && slot.value != slot.value)) {
			return true
		}
	}
	return false
}
