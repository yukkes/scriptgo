package core

import "slices"

// SortNativeChecked performs the in-place, comparator-driven JS Array sort.
// The backend admits native ordinary arrays and lowered comparators only:
// proxy/descriptor and indexed-prototype behavior is outside this entry.
func (a *Array[T]) SortNativeChecked(copyFirst bool, compare func(T, T) (float64, *Thrown)) (*Array[T], *Thrown) {
	if a == nil {
		if copyFirst {
			return nil, ThrowError(NewTypeErrorMessage(asciiText("Cannot read properties of undefined (reading 'toSorted')")))
		}
		return nil, ThrowError(NewTypeErrorMessage(asciiText("Cannot read properties of undefined (reading 'sort')")))
	}
	length := a.length
	items := make([]T, 0, len(a.slots))
	undefined := uint32(0)
	if len(a.slots) == int(length) {
		for i := uint32(0); i < length; i++ {
			slot := a.slots[i]
			if slot.undefined {
				undefined++
			} else {
				items = append(items, slot.value)
			}
		}
	} else {
		keys := make([]uint32, 0, len(a.slots))
		for i := range a.slots {
			if i < length {
				keys = append(keys, i)
			}
		}
		slices.Sort(keys)
		for _, i := range keys {
			slot := a.slots[i]
			if slot.undefined {
				undefined++
			} else {
				items = append(items, slot.value)
			}
		}
	}
	failure := sortArraySnapshot(items, func(x, y T) (bool, *Thrown) {
		r, err := compare(x, y)
		return r < 0, err
	})
	if failure != nil {
		// Nothing was written from the snapshot, but mutations actually
		// performed by comparator code have already taken effect.
		return nil, failure
	}
	if copyFirst {
		out := ArrayFromDense(items)
		for i := uint32(len(items)); i < length; i++ {
			out.SetUndefined(float64(i))
		}
		return out, nil
	}
	for i, item := range items {
		a.Set(float64(i), item)
	}
	count := uint32(len(items))
	tail := count + undefined
	for i := count; i < tail; i++ {
		a.SetUndefined(float64(i))
	}
	// The original length is the writeback range, not a length assignment.
	// Comparator mutations beyond that range are left alone.
	for i := range a.slots {
		if i >= tail && i < length {
			delete(a.slots, i)
		}
	}
	return a, nil
}
