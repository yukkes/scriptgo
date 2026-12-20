package core

func localeRef(cp uint32) uint16 {
	if cp < uint32(len(localeOffsets)/2) {
		off := int(cp) * 2
		return uint16(localeOffsets[off]) | uint16(localeOffsets[off+1])<<8
	}
	if cp == 0x2044 {
		return localeFraction
	}
	return 0
}
func localeWeight(i int) uint32 {
	i *= 4
	return uint32(localeWeights[i]) | uint32(localeWeights[i+1])<<8 |
		uint32(localeWeights[i+2])<<16 | uint32(localeWeights[i+3])<<24
}

func localeCodePoint(s Text, at int) (uint32, int) {
	c := uint32(s.unit(at))
	at += 2
	if c >= 0xd800 && c <= 0xdbff && at < len(s) {
		d := uint32(s.unit(at))
		if d >= 0xdc00 && d <= 0xdfff {
			return 0x10000 + ((c - 0xd800) << 10) + (d - 0xdc00), at + 2
		}
	}
	return c, at
}

func localeCodePointOrder(a, b Text) float64 {
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		x, ni := localeCodePoint(a, i)
		y, nj := localeCodePoint(b, j)
		if x < y {
			return -1
		}
		if x > y {
			return 1
		}
		i, j = ni, nj
	}
	if i < len(a) {
		return 1
	}
	if j < len(b) {
		return -1
	}
	return 0
}

func localeElements(s Text, out []uint32) ([]uint32, bool) {
	for i := 0; i < len(s); {
		cp, next := localeCodePoint(s, i)
		i = next
		ref := localeRef(cp)
		if i < len(s) {
			for _, c := range localeContractions {
				if c.first != cp {
					continue
				}
				after, end := localeCodePoint(s, i)
				if c.second == after {
					ref, i = c.ref, end
					break
				}
			}
		}
		if ref == 0 {
			return nil, false
		}
		start, count := int(ref>>2)-1, int(ref&3)
		for j := start; j < start+count; j++ {
			x := localeWeight(j)
			ccc := x >> 25
			at := len(out)
			out = append(out, x)
			for ccc != 0 && at > 0 && out[at-1]>>25 > ccc {
				out[at] = out[at-1]
				at--
			}
			out[at] = x
		}
	}
	return out, true
}

func localePart(weight uint32, level int) uint32 {
	switch level {
	case 0:
		return weight & 1023
	case 1:
		return (weight >> 10) & 255
	default:
		return (weight >> 18) & 127
	}
}

func localeElementsOrder(a, b []uint32) float64 {
	for level := 0; level < 3; level++ {
		i, j := 0, 0
		for {
			if level == 0 {
				for i < len(a) && localePart(a[i], 0) == 0 {
					i++
				}
				for j < len(b) && localePart(b[j], 0) == 0 {
					j++
				}
			}
			if i == len(a) || j == len(b) {
				if i < len(a) {
					return 1
				}
				if j < len(b) {
					return -1
				}
				break
			}
			x, y := localePart(a[i], level), localePart(b[j], level)
			if x < y {
				return -1
			}
			if x > y {
				return 1
			}
			i, j = i+1, j+1
		}
	}
	return 0
}

func localePlainASCII(s Text) bool {
	for i := 0; i < len(s); i += 2 {
		c := s.unit(i)
		ref := localeRef(uint32(c))
		if c >= 128 || ref&3 != 1 {
			return false
		}
		weight := localeWeight(int(ref>>2) - 1)
		if localePart(weight, 0) == 0 || weight>>25 != 0 {
			return false
		}
	}
	return true
}

func localeASCIIOrder(a, b Text) float64 {
	k := min(len(a), len(b))
	for level := 0; level < 3; level++ {
		for i := 0; i < k; i += 2 {
			x := localePart(localeWeight(int(localeRef(uint32(a[i+1]))>>2)-1), level)
			y := localePart(localeWeight(int(localeRef(uint32(b[i+1]))>>2)-1), level)
			if x < y {
				return -1
			}
			if x > y {
				return 1
			}
		}
		if len(a) < len(b) {
			return -1
		}
		if len(a) > len(b) {
			return 1
		}
	}
	return 0
}

// LocaleCompare mirrors the fixed upstream root-locale Latin table and
// its documented code-point-order fallback for out-of-table text.
func LocaleCompare(a, b Text) float64 {
	if a == b {
		return 0
	}
	if localePlainASCII(a) && localePlainASCII(b) {
		return localeASCIIOrder(a, b)
	}
	var ab, bb [32]uint32
	ea, ok := localeElements(a, ab[:0])
	if !ok {
		return localeCodePointOrder(a, b)
	}
	eb, ok := localeElements(b, bb[:0])
	if !ok {
		return localeCodePointOrder(a, b)
	}
	return localeElementsOrder(ea, eb)
}
