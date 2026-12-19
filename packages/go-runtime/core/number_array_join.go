package core

import "strings"

// JoinBoundedNumberArray is selected only for a compile-time bounded typed
// array. Join uses JavaScript Number-to-String, not Node's InspectNumber.
func JoinBoundedNumberArray(a *Array[float64], separator Text) Text {
	var out strings.Builder
	if a.length > 0 {
		out.Grow(int(a.length-1)*len(separator) + 4*int(a.length))
	}
	for i := uint32(0); i < a.length; i++ {
		if i != 0 {
			out.WriteString(string(separator))
		}
		if v, ok := a.slots[i]; ok && !v.undefined {
			ascii := FormatNumber(v.value)
			for j := 0; j < len(ascii); j++ {
				out.WriteByte(0)
				out.WriteByte(ascii[j])
			}
		}
	}
	return Text(out.String())
}
