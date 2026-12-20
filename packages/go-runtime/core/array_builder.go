package core

// SetBuilderEnd lowers the pinned fresh output builder's ArraySet at
// its snapshotted length. At the maximal canonical length this is the
// non-index property 4294967295, not a hole, length increase or push.
func (a *Array[T]) SetBuilderEnd(index float64, value T) {
	if index != a.Length() {
		panic("scriptgo: changed length at an isolated array builder")
	}
	if a.length < ^uint32(0) {
		a.Set(index, value)
		return
	}
	if a.overflow == nil {
		a.overflow = make(map[uint64]T)
	}
	a.overflow[uint64(a.length)] = value
}
