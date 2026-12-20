package core

// MapArrayPresentChecked is for the exact ScriptC ordinary map loop. The
// emitter proves that this entire input representation cannot have a
// present-but-undefined slot. Holes remain distinct and are not visited.
// Capture length once, but read each current slot after previous callbacks.
func MapArrayPresentChecked[T, U any](a *Array[T], apply func(T, float64, *Array[T]) (U, *Thrown)) (*Array[U], *Thrown) {
	if a == nil {
		return nil, ThrowError(NewTypeErrorMessage(asciiText("Cannot read properties of undefined (reading 'map')")))
	}
	length := a.length
	out := NewArray[U]()
	for i := uint32(0); i < length; i++ {
		slot, ok := a.slots[i]
		if !ok {
			continue
		}
		if slot.undefined {
			panic("scriptgo: own undefined violates native array map proof")
		}
		value, err := apply(slot.value, float64(i), a)
		if err != nil {
			return nil, err
		}
		out.Set(float64(i), value)
	}
	out.ResizeValid(float64(length))
	return out, nil
}

// MapArrayTypedProjection is only used when the TypeScript optional-to-plain
// adapter cannot escape and its original callback does not observe this.
// A hole never calls the callback. Own undefined must reach the exact
// throwing projection, not be silently skipped or mapped to a zero value.
func MapArrayTypedProjection[T, U any](a *Array[T], apply func(T) U, missing Text) (*Array[U], *Thrown) {
	if a == nil {
		return nil, ThrowError(NewTypeErrorMessage(asciiText("Cannot read properties of undefined (reading 'map')")))
	}
	length := a.length
	out := NewArray[U]()
	for i := uint32(0); i < length; i++ {
		slot, ok := a.slots[i]
		if !ok {
			continue
		}
		if slot.undefined {
			return nil, ThrowError(NewTypeErrorMessage(missing))
		}
		out.Set(float64(i), apply(slot.value))
	}
	out.ResizeValid(float64(length))
	return out, nil
}
