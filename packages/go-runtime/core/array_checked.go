package core

import (
	"math"
	"slices"
	"strings"
)

// Node24MaxStringUnits is the published V8 limit exposed by
// node:buffer.constants.MAX_STRING_LENGTH on the pinned 64-bit Node 24
// oracle. All currently targeted Go platforms are 64-bit.
const Node24MaxStringUnits uint64 = 536870888

// ResizeChecked applies ArraySetLength for an already converted number and
// a native array with ordinary own slots. The typed lane does not admit
// indexed descriptors or proxy hooks.
func (a *Array[T]) ResizeChecked(length float64) *Thrown {
	if a == nil {
		return ThrowError(newTypeErrorMessage(asciiText("Cannot set properties of undefined (setting 'length')")))
	}
	if !(length >= 0 && length <= 4294967295) || math.Trunc(length) != length {
		return ThrowError(newRangeErrorMessage(asciiText("Invalid array length")))
	}
	a.ResizeValid(length)
	return nil
}

// PushChecked applies the JS append operations in order. At the uint32
// boundary, array indices still commit and non-index numeric properties
// remain own properties even though the final length write throws.
func (a *Array[T]) PushChecked(values ...T) (float64, *Thrown) {
	if a == nil {
		return 0, ThrowError(newTypeErrorMessage(asciiText("Cannot read properties of undefined (reading 'push')")))
	}
	first := uint64(a.length)
	if first+uint64(len(values)) <= 4294967295 {
		return a.PushBounded(values...), nil
	}
	for i, value := range values {
		index := first + uint64(i)
		if index < 4294967295 {
			a.Set(float64(index), value)
		} else {
			if a.overflow == nil {
				a.overflow = make(map[uint64]T)
			}
			a.overflow[index] = value
		}
	}
	return 0, ThrowError(newRangeErrorMessage(asciiText("Invalid array length")))
}

func JoinNumberArrayChecked(a *Array[float64], sep Text) (Text, *Thrown) {
	return joinArrayChecked(a, sep, Node24MaxStringUnits, NumberText)
}

func JoinBooleanArrayChecked(a *Array[bool], sep Text) (Text, *Thrown) {
	return joinArrayChecked(a, sep, Node24MaxStringUnits, BooleanText)
}

func JoinTextArrayChecked(a *Array[Text], sep Text) (Text, *Thrown) {
	return joinArrayChecked(a, sep, Node24MaxStringUnits, func(value Text) Text { return value })
}

// joinArrayChecked implements the primitive typed-array path. Only own
// in-range slots participate: the emitter excludes indexed prototype
// overrides, and primitive formatting has no JS-visible effects. Both
// a hole and own undefined contribute an empty element without changing
// the presence of either slot. Walk sparse present keys in increasing
// order, including when an empty separator joins a very long sparse array.
func joinArrayChecked[T any](a *Array[T], sep Text, limit uint64, format func(T) Text) (Text, *Thrown) {
	if a == nil {
		return "", ThrowError(newTypeErrorMessage(asciiText("Cannot read properties of undefined (reading 'join')")))
	}
	if a.length == 0 {
		return "", nil
	}
	separators := uint64(a.length - 1)
	separatorUnits := uint64(len(sep) / 2)
	overflow := func() (Text, *Thrown) {
		return "", ThrowError(newRangeErrorMessage(asciiText("Invalid string length")))
	}
	if separators != 0 && separatorUnits > limit/separators {
		return overflow()
	}
	total := separatorUnits * separators
	type element struct {
		index uint32
		text  Text
	}
	elements := make([]element, 0, len(a.slots))
	for index, item := range a.slots {
		if item.undefined {
			continue
		}
		text := format(item.value)
		if text == "" {
			continue
		}
		units := uint64(len(text) / 2)
		if units > limit-total {
			return overflow()
		}
		total += units
		elements = append(elements, element{index: index, text: text})
	}
	if total > uint64(int(^uint(0)>>1))/2 {
		return overflow()
	}
	slices.SortFunc(elements, func(a, b element) int {
		switch {
		case a.index < b.index:
			return -1
		case a.index > b.index:
			return 1
		default:
			return 0
		}
	})
	var out strings.Builder
	out.Grow(int(total * 2))
	appendSeparators := func(n uint32) {
		if sep == "" {
			return
		}
		for i := uint32(0); i < n; i++ {
			out.WriteString(string(sep))
		}
	}
	var next uint32
	for _, item := range elements {
		appendSeparators(item.index - next)
		out.WriteString(string(item.text))
		next = item.index
	}
	appendSeparators((a.length - 1) - next)
	return Text(out.String()), nil
}
