package core

import "strings"

func (s Text) unpairedFrom(start int) int {
	for i := start; i < len(s); i += 2 {
		u := s.unit(i)
		if u < 0xd800 || u > 0xdfff {
			continue
		}
		if u <= 0xdbff && i+2 < len(s) {
			next := s.unit(i + 2)
			if next >= 0xdc00 && next <= 0xdfff {
				i += 2
				continue
			}
		}
		return i
	}
	return -1
}

func (s Text) IsWellFormed() bool { return s.unpairedFrom(0) < 0 }

// ToWellFormed replaces each unpaired surrogate with one U+FFFD code
// unit. Valid pairs and existing U+FFFD text are left unchanged.
func (s Text) ToWellFormed() Text {
	first := s.unpairedFrom(0)
	if first < 0 {
		return s
	}
	var result strings.Builder
	result.Grow(len(s))
	start := 0
	for bad := first; bad >= 0; bad = s.unpairedFrom(start) {
		result.WriteString(string(s[start:bad]))
		result.WriteString("\xff\xfd")
		start = bad + 2
	}
	result.WriteString(string(s[start:]))
	return Text(result.String())
}
