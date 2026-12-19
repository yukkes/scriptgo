package core

import "strings"

// JoinText receives only already ordered, bounded, primitive conversions.
func JoinText(separator Text, parts ...Text) Text {
	var out strings.Builder
	n := 0
	for _, part := range parts {
		n += len(part)
	}
	if len(parts) != 0 {
		n += (len(parts) - 1) * len(separator)
	}
	out.Grow(n)
	for i, part := range parts {
		if i != 0 {
			out.WriteString(string(separator))
		}
		out.WriteString(string(part))
	}
	return Text(out.String())
}
