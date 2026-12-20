package core

// AppendDenseSpread is used for a fresh nonescaping literal builder and a
// proven dense typed result. No callback runs during copying; a capacity
// failure withholds the JS array literal rather than exposing a partial one.
func (a *Array[T]) AppendDenseSpread(src *Array[T]) *Thrown {
	if a == nil || src == nil || a == src {
		panic("scriptgo: invalid fresh dense spread operands")
	}
	start, count := a.length, src.length
	if uint64(start)+uint64(count) > 4294967295 {
		return ThrowError(NewRangeErrorMessage(asciiText("Invalid array length")))
	}
	for i := uint32(0); i < count; i++ {
		a.Set(float64(start+i), src.GetPresent(float64(i)))
	}
	return nil
}
