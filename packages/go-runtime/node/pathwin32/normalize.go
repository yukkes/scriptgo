package pathwin32

import "strings"

const backslash text = "\x00\\"
const parentPart text = dot + dot
const deviceQuestion text = "\x00?"

func skipSeparators(s text, at int) int {
	for at < len(s) && separator(unit(s, at)) {
		at += 2
	}
	return at
}

func skipComponent(s text, at int) int {
	for at < len(s) && !separator(unit(s, at)) {
		at += 2
	}
	return at
}

func colonAt(s text, at int) int {
	for ; at < len(s); at += 2 {
		if unit(s, at) == ':' {
			return at
		}
	}
	return -2 // Node's negative-one index, in byte units.
}

func foldedUnit(s text, at int) uint16 {
	u := unit(s, at)
	if u >= 'a' && u <= 'z' {
		return u - ('a' - 'A')
	}
	return u
}

// The names in Node's reserved-device set have an ASCII prefix and an
// optional decimal (including superscript one, two and three) suffix.
func reservedPrefix(s text, end int) bool {
	if end == -2 {
		end = len(s) - 2
	}
	if end != 6 && end != 8 {
		return false
	}
	a, b, c := foldedUnit(s, 0), foldedUnit(s, 2), foldedUnit(s, 4)
	if end == 6 {
		return a == 'C' && b == 'O' && c == 'N' ||
			a == 'P' && b == 'R' && c == 'N' ||
			a == 'A' && b == 'U' && c == 'X' ||
			a == 'N' && b == 'U' && c == 'L'
	}
	if !(a == 'C' && b == 'O' && c == 'M' || a == 'L' && b == 'P' && c == 'T') {
		return false
	}
	n := unit(s, 6)
	return n >= '1' && n <= '9' || n == '¹' || n == '²' || n == '³'
}

// Normalize is purely lexical. It uses UTF-16 code-unit boundaries, does not
// resolve a drive's current directory, and does not open the returned path.
func Normalize(s text) text {
	if len(s) == 0 {
		return dot
	}
	if len(s) == 2 {
		if unit(s, 0) == '/' {
			return backslash
		}
		return s
	}
	c := colonAt(s, 0)
	prefixEnd := 0
	var device text
	absolute := separator(unit(s, 0))
	if absolute {
		if !separator(unit(s, 2)) {
			prefixEnd = 2
		} else {
			serverEnd := skipComponent(s, 4)
			if serverEnd > 4 && serverEnd < len(s) {
				shareStart := skipSeparators(s, serverEnd)
				if shareStart < len(s) {
					server := s[4:serverEnd]
					shareEnd := skipComponent(s, shareStart)
					if server == dot || server == deviceQuestion {
						device = backslash + backslash + server
						prefixEnd = 8
						if c >= prefixEnd {
							component := s[prefixEnd : c+2]
							if reservedPrefix(component, len(component)-2) {
								device = backslash + backslash + deviceQuestion + backslash + component
								prefixEnd = c + 2
							}
						}
					} else {
						device = backslash + backslash + server + backslash + s[shareStart:shareEnd]
						prefixEnd = shareEnd
						if shareEnd == len(s) {
							return device + backslash
						}
					}
				}
			}
		}
	} else if drive := drivePrefix(s); drive != 0 {
		device, prefixEnd = s[:drive], drive
		absolute = drive < len(s) && separator(unit(s, drive))
		if absolute {
			prefixEnd += 2
		}
	} else if c > 0 && reservedPrefix(s, c) {
		device, prefixEnd = s[:c+2], c+2
	}

	var parts []text
	for start := skipSeparators(s, prefixEnd); start < len(s); {
		end := skipComponent(s, start)
		part := s[start:end]
		switch part {
		case dot:
		case parentPart:
			if last := len(parts) - 1; last >= 0 && parts[last] != parentPart {
				parts = parts[:last]
			} else if !absolute {
				parts = append(parts, part)
			}
		default:
			parts = append(parts, part)
		}
		start = skipSeparators(s, end)
	}
	var tail strings.Builder
	if len(parts) == 0 && !absolute {
		tail.WriteString(string(dot))
	}
	for i, part := range parts {
		if i > 0 {
			tail.WriteString(string(backslash))
		}
		tail.WriteString(string(part))
	}
	if tail.Len() > 0 && separator(unit(s, len(s)-2)) {
		tail.WriteString(string(backslash))
	}
	rest := text(tail.String())
	// Keep unqualified paths relative even if removing dot components
	// changes the apparent device spelling.
	if !absolute && device == "" && c >= 0 {
		if drivePrefix(rest) != 0 {
			return dot + backslash + rest
		}
		for i := c; i >= 0; i = colonAt(s, i+2) {
			if i+2 == len(s) || separator(unit(s, i+2)) {
				return dot + backslash + rest
			}
		}
	}
	if reservedPrefix(s, c) {
		return dot + backslash + device + rest
	}
	if absolute {
		return device + backslash + rest
	}
	return device + rest
}

// Join does not splice in the process working directory.
func Join(parts ...text) text {
	var joined strings.Builder
	var first text
	for _, part := range parts {
		if part == "" {
			continue
		}
		if joined.Len() == 0 {
			first = part
		} else {
			joined.WriteString(string(backslash))
		}
		joined.WriteString(string(part))
	}
	s := text(joined.String())
	if s == "" {
		return dot
	}
	intentionalUNC := len(first) >= 6 && separator(unit(first, 0)) &&
		separator(unit(first, 2)) && !separator(unit(first, 4))
	if !intentionalUNC {
		if count := skipSeparators(s, 0); count >= 4 {
			s = backslash + s[count:]
		}
	}
	for start, at := 0, 0; at <= len(s); at += 2 {
		if at < len(s) && unit(s, at) != '\\' {
			continue
		}
		part := s[start:at]
		start = at + 2
		if i := colonAt(part, 0); i >= 0 && reservedPrefix(part, i) {
			// Node preserves dot segments when a device-name component is
			// present in the joined string, but still changes slash spelling.
			out := []byte(s)
			for j := 0; j < len(s); j += 2 {
				if unit(s, j) == '/' {
					out[j+1] = '\\'
				}
			}
			return text(out)
		}
	}
	return Normalize(s)
}
