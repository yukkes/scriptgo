package core

import "strings"

// ToUpperCase applies ECMAScript default Unicode case conversion (not a
// locale-dependent operation) to the original sequence of UTF-16 units.
func (s Text) ToUpperCase() Text {
	return s.defaultCase(uppercaseCaseRanges, uppercaseCaseExpansions, 'a', -32, nil)
}

// ToLowerCase also applies the contextual Unicode rule for Greek Final_Sigma.
func (s Text) ToLowerCase() Text {
	return s.defaultCase(lowercaseCaseRanges, lowercaseCaseExpansions, 'A', 32, lowerCaseFinalSigma)
}

func caseU24(data string, at int) uint32 {
	return uint32(data[at])<<16 | uint32(data[at+1])<<8 | uint32(data[at+2])
}

func caseDelta(ranges string, cp uint32) int32 {
	const width = 10 // first:3, last:3, step:1, signed delta:3
	lo, hi := 0, len(ranges)/width
	for lo < hi {
		mid := (lo + hi) / 2
		pos := mid * width
		first := caseU24(ranges, pos)
		if cp < first {
			hi = mid
		} else if cp > caseU24(ranges, pos+3) {
			lo = mid + 1
		} else {
			if ranges[pos+6] == 2 && (cp-first)&1 != 0 {
				return 0
			}
			return int32(caseU24(ranges, pos+7)<<8) >> 8
		}
	}
	return 0
}

func caseExpansion(table string, cp uint32) string {
	const width = 13 // scalar:3, count:1, up to three mapped scalars:9
	lo, hi := 0, len(table)/width
	for lo < hi {
		mid := (lo + hi) / 2
		pos := mid * width
		key := caseU24(table, pos)
		if cp < key {
			hi = mid
		} else if cp > key {
			lo = mid + 1
		} else {
			return table[pos+4 : pos+4+3*int(table[pos+3])]
		}
	}
	return ""
}

func caseMember(ranges string, cp uint32) bool {
	const width = 6
	lo, hi := 0, len(ranges)/width
	for lo < hi {
		mid := (lo + hi) / 2
		pos := mid * width
		if cp < caseU24(ranges, pos) {
			hi = mid
		} else if cp > caseU24(ranges, pos+3) {
			lo = mid + 1
		} else {
			return true
		}
	}
	return false
}

// A scalar belonging to both properties is skipped, not counted as the
// nearest cased point. Inspect original UTF-16, not partially mapped output.
// Since Sigma is not ignorable, each intervening run is scanned at most
// twice (from its two adjacent boundaries), even with many Sigmas.
func lowerCaseFinalSigma(s Text, before, next int) bool {
	casedBefore := false
	for before > 0 {
		before -= 2
		low := s.unit(before)
		if low >= 0xdc00 && low <= 0xdfff && before > 0 {
			hi := s.unit(before - 2)
			if hi >= 0xd800 && hi <= 0xdbff {
				before -= 2
			}
		}
		cp, _ := s.codePoint(before)
		if !caseMember(lowercaseIgnorableRanges, cp) {
			casedBefore = caseMember(lowercaseCasedRanges, cp)
			break
		}
	}
	if !casedBefore {
		return false
	}
	for next < len(s) {
		following, end := s.codePoint(next)
		next = end
		if !caseMember(lowercaseIgnorableRanges, following) {
			return !caseMember(lowercaseCasedRanges, following)
		}
	}
	return true
}

func caseWriteUnit(b *strings.Builder, n uint32) {
	b.WriteByte(byte(n >> 8))
	b.WriteByte(byte(n))
}

func caseWriteScalar(b *strings.Builder, n uint32) {
	if n < 0x10000 {
		caseWriteUnit(b, n)
		return
	}
	n -= 0x10000
	caseWriteUnit(b, 0xd800+n>>10)
	caseWriteUnit(b, 0xdc00+(n&0x3ff))
}

// Separate parameters rather than a direction-dispatching table reference
// keep unused direction data and Lowercase context out of linked programs.
func (s Text) defaultCase(
	ranges, expansions string, asciiStart uint32, asciiDelta int32,
	context func(Text, int, int) bool,
) Text {
	var b strings.Builder
	start := 0
	for i := 0; i < len(s); {
		cp, next := s.codePoint(i)
		delta := int32(0)
		expanded := ""
		switch {
		case cp == 0x03a3 && context != nil && context(s, i, next):
			delta = 0x03c2 - 0x03a3
		case cp < 128:
			if cp >= asciiStart && cp < asciiStart+26 {
				delta = asciiDelta
			}
		case cp >= 0xd800 && cp <= 0xdfff:
			// Isolated surrogate remains the same raw UTF-16 code unit.
		default:
			delta = caseDelta(ranges, cp)
			if delta == 0 {
				expanded = caseExpansion(expansions, cp)
			}
		}
		if delta != 0 || expanded != "" {
			if start == 0 {
				b.Grow(len(s))
			}
			b.WriteString(string(s[start:i]))
			if delta != 0 {
				caseWriteScalar(&b, uint32(int32(cp)+delta))
			} else {
				for at := 0; at < len(expanded); at += 3 {
					caseWriteScalar(&b, caseU24(expanded, at))
				}
			}
			start = next
		}
		i = next
	}
	if start == 0 {
		return s
	}
	b.WriteString(string(s[start:]))
	return Text(b.String())
}
