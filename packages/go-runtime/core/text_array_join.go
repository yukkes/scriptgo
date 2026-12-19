package core

import "strings"

// JoinBoundedTextArray is emitted only for a closed array of primitive text
// whose element count and total UTF-16 length are bounded before build time.
func JoinBoundedTextArray(a *Array[Text], separator Text) Text {
	size := 0
	if a.length > 0 {
		size = int(a.length-1) * len(separator)
	}
	for _, slot := range a.slots {
		if !slot.undefined {
			size += len(slot.value)
		}
	}
	var out strings.Builder
	out.Grow(size)
	for i := uint32(0); i < a.length; i++ {
		if i != 0 {
			out.WriteString(string(separator))
		}
		if v, ok := a.slots[i]; ok && !v.undefined {
			out.WriteString(string(v.value))
		}
	}
	return Text(out.String())
}
