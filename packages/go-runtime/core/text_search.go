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

// LastIndexOf considers UTF-16 starting positions at or below position.
// A byte-level match at an odd offset crosses two code-unit boundaries.
func (s Text) LastIndexOf(needle Text, position float64) float64 {
	if len(needle) > len(s) {
		return -1
	}
	start := len(s)
	if !math.IsNaN(position) {
		start = s.textOffset(position, false)
	}
	if len(needle) == 0 {
		return float64(start / 2)
	}
	maxStart := len(s) - len(needle)
	if start > maxStart {
		start = maxStart
	}
	for end := start + len(needle); end >= len(needle); {
		found := strings.LastIndex(string(s[:end]), string(needle))
		if found < 0 {
			return -1
		}
		if found&1 == 0 {
			return float64(found / 2)
		}
		// Cut off this odd candidate while retaining all earlier starts,
		// including earlier overlapping matches on valid boundaries.
		end = found + len(needle) - 1
	}
	return -1
}
