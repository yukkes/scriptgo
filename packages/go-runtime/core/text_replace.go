package core

import "strings"

// ReplaceLiteral replaces the first code-unit sequence and expands the
// string replacement grammar. The supported caller bounds the maximum
// UTF-16 length and supplies real strings, not a regex or callback.
func (s Text) ReplaceLiteral(needle, replacement Text) Text {
	startUnits := s.IndexOf(needle, 0)
	if startUnits < 0 {
		return s
	}
	start := int(startUnits) * 2
	end := start + len(needle)
	if replacement.IndexOf(Text("\x00$"), 0) < 0 {
		return s[:start] + replacement + s[end:]
	}
	var out strings.Builder
	out.Grow(len(s) - len(needle) + len(replacement))
	out.WriteString(string(s[:start]))
	for i := 0; i < len(replacement); i += 2 {
		if replacement.unit(i) == '$' && i+2 < len(replacement) {
			var part Text
			switch replacement.unit(i + 2) {
			case '$':
				part = Text("\x00$")
			case '&':
				part = s[start:end]
			case 0x60:
				part = s[:start]
			case '\'':
				part = s[end:]
			default:
				out.WriteString(string(replacement[i : i+2]))
				continue
			}
			out.WriteString(string(part))
			i += 2
			continue
		}
		out.WriteString(string(replacement[i : i+2]))
	}
	out.WriteString(string(s[end:]))
	return Text(out.String())
}
