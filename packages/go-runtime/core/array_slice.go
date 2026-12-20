package core

import "math"

func sliceArrayIndex(value float64, n uint32) uint32 {
	if math.IsNaN(value) {
		return 0
	}
	value = math.Trunc(value)
	if value < 0 {
		return uint32(max(0, float64(n)+value))
	}
	return uint32(min(float64(n), value))
}

// SliceNativeChecked copies a range of an ordinary typed array: holes
// stay holes, but own undefined and object references are copied.
func (a *Array[T]) SliceNativeChecked(start, end float64) (*Array[T], *Thrown) {
	if a == nil {
		return nil, ThrowError(NewTypeErrorMessage(asciiText("Cannot read properties of undefined (reading 'slice')")))
	}
	from := sliceArrayIndex(start, a.length)
	to := max(from, sliceArrayIndex(end, a.length))
	out := &Array[T]{length: to - from}
	if from == to {
		return out, nil
	}
	if len(a.slots) == int(a.length) {
		out.slots = make(map[uint32]arraySlot[T], to-from)
		for i := from; i < to; i++ {
			out.slots[i-from] = a.slots[i]
		}
		return out, nil
	}
	for i, slot := range a.slots {
		if i >= from && i < to {
			if out.slots == nil {
				out.slots = make(map[uint32]arraySlot[T])
			}
			out.slots[i-from] = slot
		}
	}
	return out, nil
}
