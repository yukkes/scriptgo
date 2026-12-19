package core

import (
	"math"
	"strings"
)

// textOffset converts a JavaScript code-unit position to an even byte offset.
// Negative slice positions are relative to the end. Other search/range
// positions clamp directly to the start instead.
func (s Text) textOffset(position float64, relative bool) int {
	n, length := math.Trunc(position), s.Length()
	if relative && n < 0 {
		n += length
	}
	switch {
	case math.IsNaN(n) || n <= 0:
		return 0
	case n >= length:
		return len(s)
	default:
		return int(n) * 2
	}
}

func (s Text) Slice(start, end float64) Text {
	a, b := s.textOffset(start, true), s.textOffset(end, true)
	if b <= a {
		return ""
	}
	return s[a:b]
}

func (s Text) Substring(start, end float64) Text {
	a, b := s.textOffset(start, false), s.textOffset(end, false)
	if a > b {
		a, b = b, a
	}
	return s[a:b]
}

func (s Text) IndexOf(needle Text, position float64) float64 {
	from := s.textOffset(position, false)
	for {
		relative := strings.Index(string(s[from:]), string(needle))
		if relative < 0 {
			return -1
		}
		found := from + relative
		if found&1 == 0 {
			return float64(found / 2)
		}
		// A byte match straddling UTF-16 units is not a substring. Search
		// from the next valid boundary, including overlapping candidates.
		from = found + 1
	}
}

func (s Text) Includes(needle Text, position float64) bool { return s.IndexOf(needle, position) >= 0 }

func (s Text) StartsWith(needle Text, position float64) bool {
	return strings.HasPrefix(string(s[s.textOffset(position, false):]), string(needle))
}

func (s Text) EndsWith(needle Text, position float64) bool {
	return strings.HasSuffix(string(s[:s.textOffset(position, false)]), string(needle))
}
