package core

// InspectNumberText preserves the sign of negative zero, unlike NumberText.
func InspectNumberText(n float64) Text { return asciiText(InspectNumber(n)) }

// InspectScalar renders only Go's non-Error dynamic primitives. The
// emitter proves no caught exception can enter the dynamic value path
// before calling it; Error/stack inspection has separate semantics.
func InspectScalar(v Val) Text {
	switch v.Tag {
	case UndefinedTag:
		return "\x00u\x00n\x00d\x00e\x00f\x00i\x00n\x00e\x00d"
	case NullTag:
		return "\x00n\x00u\x00l\x00l"
	case NumberTag:
		return InspectNumberText(v.Num)
	case BooleanTag:
		return BooleanText(v.NarrowBoolean())
	case TextTag:
		return v.NarrowText()
	default:
		panic("scriptgo: non-scalar value reached proven primitive inspection")
	}
}
