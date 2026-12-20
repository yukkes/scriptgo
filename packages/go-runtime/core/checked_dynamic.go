package core

// dynamicKindName names the represented tag for ScriptC checked casts.
// It is not JS typeof: null reports "null", and errors report "object".
func (v Val) dynamicKindName() string {
	switch v.Tag {
	case UndefinedTag:
		return "undefined"
	case NullTag:
		return "null"
	case NumberTag:
		return "number"
	case BooleanTag:
		return "boolean"
	case TextTag:
		return "string"
	case ErrorTag:
		return "object"
	case jsonViewTag:
		if v.jsonView().length != nil {
			return "array"
		}
		return "object"
	default:
		panic("scriptgo: invalid scalar value tag")
	}
}

func DynamicTypeOf(v Val) Text {
	if v.Tag == NullTag || v.Tag == jsonViewTag {
		return asciiText("object")
	}
	return asciiText(v.dynamicKindName())
}

// DynamicCheckFailure makes a real catchable TypeError, not a Go panic
// and not a conversion/coercion. Its path is chosen by the typed frontend.
func DynamicCheckFailure(v Val, want, path Text) *Thrown {
	message := asciiText("expected ") + want + asciiText(" at ") + path +
		asciiText(", got "+v.dynamicKindName())
	return ThrowError(NewTypeErrorMessage(message))
}

func CheckedDynamicNumber(v Val, path Text) (float64, *Thrown) {
	if v.Tag == NumberTag {
		return v.Num, nil
	}
	return 0, DynamicCheckFailure(v, asciiText("number"), path)
}

func CheckedDynamicBoolean(v Val, path Text) (bool, *Thrown) {
	if v.Tag == BooleanTag {
		return v.Num != 0, nil
	}
	return false, DynamicCheckFailure(v, asciiText("boolean"), path)
}

func CheckedDynamicText(v Val, path Text) (Text, *Thrown) {
	if v.Tag == TextTag {
		return v.NarrowText(), nil
	}
	return "", DynamicCheckFailure(v, asciiText("string"), path)
}

func CheckedDynamicError(v Val, kind ErrorClass, path Text) (*JSError, *Thrown) {
	if obj := matchingStandardError(v, kind); obj != nil {
		return obj, nil
	}
	return nil, DynamicCheckFailure(v, asciiText(errorClassName(kind)), path)
}
