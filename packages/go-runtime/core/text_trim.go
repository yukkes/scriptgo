package core

// ECMAScript TrimString uses WhiteSpace and LineTerminator (not Unicode's
// broader White_Space property). The fixed Node version's members are BMP
// code points, so an unpaired surrogate is never changed into another value.
func trimTextUnit(unit uint16) bool {
	switch unit {
	case 0x0009, 0x000a, 0x000b, 0x000c, 0x000d, 0x0020, 0x00a0, 0x1680,
		0x2028, 0x2029, 0x202f, 0x205f, 0x3000, 0xfeff:
		return true
	}
	return unit >= 0x2000 && unit <= 0x200a
}

func (s Text) TrimStart() Text {
	i := 0
	for i < len(s) && trimTextUnit(s.unit(i)) {
		i += 2
	}
	return s[i:]
}

func (s Text) TrimEnd() Text {
	end := len(s)
	for end > 0 && trimTextUnit(s.unit(end-2)) {
		end -= 2
	}
	return s[:end]
}

func (s Text) Trim() Text { return s.TrimStart().TrimEnd() }
