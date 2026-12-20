package core

import "math"

type arraySlot[T any] struct {
	value     T
	undefined bool
}

// Array stores canonical indices only. Missing map entries are holes, which
// are different from a present undefined entry. Holding a pointer preserves
// identity even when setting length or growing by a distant index.
type Array[T any] struct {
	length uint32
	slots  map[uint32]arraySlot[T]
	// A failing Array.push can have written ordinary numeric properties
	// beyond the last canonical index before it sets an invalid length.
	overflow map[uint64]T
}

func NewArray[T any]() *Array[T] { return &Array[T]{} }
func (a *Array[T]) Length() float64 {
	return float64(a.length)
}

func canonicalIndex(index float64) (uint32, bool) {
	if !(index >= 0 && index < 4294967295) || math.Trunc(index) != index {
		return 0, false
	}
	return uint32(index), true
}

// ResizeValid is used only where the emitter proves the canonical length.
func (a *Array[T]) ResizeValid(length float64) {
	if !(length >= 0 && length <= 4294967295) || math.Trunc(length) != length {
		panic("scriptgo: invalid length at validated array resize")
	}
	n := uint32(length)
	if n < a.length {
		for index := range a.slots {
			if index >= n {
				delete(a.slots, index)
			}
		}
	}
	a.length = n
}

func (a *Array[T]) store(index float64, slot arraySlot[T]) {
	i, ok := canonicalIndex(index)
	if !ok {
		panic("scriptgo: invalid index at validated array store")
	}
	if a.slots == nil {
		a.slots = make(map[uint32]arraySlot[T])
	}
	a.slots[i] = slot
	if i >= a.length {
		a.length = i + 1
	}
}

func (a *Array[T]) Set(index float64, value T) {
	a.store(index, arraySlot[T]{value: value})
}
func (a *Array[T]) SetUndefined(index float64) {
	a.store(index, arraySlot[T]{undefined: true})
}
func (a *Array[T]) Delete(index float64) {
	if i, ok := canonicalIndex(index); ok {
		delete(a.slots, i)
	} else if i, ok := overflowArrayKey(index); ok {
		delete(a.overflow, i)
	}
}

func (a *Array[T]) State(index float64) float64 {
	i, ok := canonicalIndex(index)
	if !ok {
		return 0
	}
	slot, present := a.slots[i]
	if !present {
		return 0
	}
	if slot.undefined {
		return 2
	}
	return 1
}

func overflowArrayKey(index float64) (uint64, bool) {
	if !(index >= 4294967295 && index <= 9007199254740991) || math.Trunc(index) != index {
		return 0, false
	}
	return uint64(index), true
}

func (a *Array[T]) Has(index float64) bool {
	if a.State(index) != 0 {
		return true
	}
	if i, ok := overflowArrayKey(index); ok {
		_, present := a.overflow[i]
		return present
	}
	return false
}

// GetPresent is paired with the IR proof (normally the state-1 branch of
// the compiler-generated ordinary-index helper), not the JavaScript read.
func (a *Array[T]) GetPresent(index float64) T {
	i, ok := canonicalIndex(index)
	slot, present := a.slots[i]
	if !ok || !present || slot.undefined {
		panic("scriptgo: unsupported read without a present array element")
	}
	return slot.value
}

// NextPresent returns an index at or after start, including present
// undefined. A missing result is the current array length. The IR uses
// this to skip a sparse range without losing the distinction from holes.
func (a *Array[T]) NextPresent(start float64) float64 {
	length := float64(a.length)
	if !(start < length) {
		return length
	}
	if start > 0 {
		start = math.Ceil(start)
	} else {
		start = 0
	}
	first := a.length
	for index := range a.slots {
		if index < first && float64(index) >= start {
			first = index
		}
	}
	return float64(first)
}

// ArrayFromDense is the collector for a proven direct promise literal.
// It allocates one identity-bearing result, shared by later reactions.
func ArrayFromDense[T any](values []T) *Array[T] {
	if uint64(len(values)) > 4294967295 {
		panic("scriptgo: invalid dense array length")
	}
	out := &Array[T]{length: uint32(len(values))}
	if len(values) != 0 {
		out.slots = make(map[uint32]arraySlot[T], len(values))
		for i, value := range values {
			out.slots[uint32(i)] = arraySlot[T]{value: value}
		}
	}
	return out
}

// eachDense is used only for seeds and spreads that the emitter proves
// originate from a dense literal without aliased mutation. Holes and
// present undefined are not silently read as zero or omitted.
func (a *Array[T]) eachDense(visit func(T)) {
	for i := uint32(0); i < a.length; i++ {
		slot, present := a.slots[i]
		if !present || slot.undefined {
			panic("scriptgo: unsupported non-dense collection seed")
		}
		visit(slot.value)
	}
}

// PushBounded is emitted only when the current length and every appended
// value are proven within the canonical array range.
func (a *Array[T]) PushBounded(values ...T) float64 {
	if uint64(a.length)+uint64(len(values)) > 4294967295 {
		panic("scriptgo: invalid length at validated array push")
	}
	for _, value := range values {
		a.Set(float64(a.length), value)
	}
	return a.Length()
}
