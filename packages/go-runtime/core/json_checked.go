package core

// JSONQuoteChecked handles an ordinary String payload without a static size
// bound. The string's expansion must fit the same UTF-16 result ceiling as
// the pinned Node runtime; no OOM from an unchecked builder is used as a
// substitute for a JS RangeError.
func JSONQuoteChecked(s Text) (Text, *Thrown) {
	return jsonQuoteWithLimit(s, Node24MaxStringUnits)
}

func jsonQuoteWithLimit(s Text, max uint64) (Text, *Thrown) {
	if max >= 2 && uint64(len(s)/2) <= (max-2)/6 {
		return JSONQuote(s), nil
	}
	size := uint64(2)
	for i := 0; i < len(s) && size <= max; i += 2 {
		u := s.unit(i)
		if u >= 0xd800 && u <= 0xdbff && i+2 < len(s) {
			lo := s.unit(i + 2)
			if lo >= 0xdc00 && lo <= 0xdfff {
				size += 2
				i += 2
				continue
			}
		}
		switch u {
		case 34, 92, 8, 12, 10, 13, 9:
			size += 2
		default:
			if u < 32 || (u >= 0xd800 && u <= 0xdfff) {
				size += 6
			} else {
				size++
			}
		}
	}
	if size > max {
		return "", ThrowError(NewRangeErrorMessage(asciiText("Invalid string length")))
	}
	return JSONQuote(s), nil
}
