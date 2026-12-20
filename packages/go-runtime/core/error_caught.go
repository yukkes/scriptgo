package core

// ErrorClass is the established typed Go Error family. Unknown or user
// subclasses remain outside these particular checked-cast entry points.
type ErrorClass uint8

const (
	ErrorClassError      ErrorClass = ErrorClass(plainError)
	ErrorClassRangeError ErrorClass = ErrorClass(rangeError)
	ErrorClassTypeError  ErrorClass = ErrorClass(typeError)
)

func matchingStandardError(v Val, kind ErrorClass) *JSError {
	if v.Tag != ErrorTag {
		return nil
	}
	obj := v.NarrowError()
	if obj != nil && (kind == ErrorClassError || obj.kind == uint8(kind)) {
		return obj
	}
	return nil
}

func IsCaughtError(e *Thrown, kind ErrorClass) bool {
	return e != nil && matchingStandardError(e.Value, kind) != nil
}

func errorClassName(kind ErrorClass) string {
	switch kind {
	case ErrorClassTypeError:
		return "TypeError"
	case ErrorClassRangeError:
		return "RangeError"
	default:
		return "Error"
	}
}

// CheckedCaughtError follows the upstream typed catch-boundary cast, which
// validates instead of silently erasing an unsupported TypeScript assertion.
// The match returns the original JS error identity, not a reconstructed copy.
func CheckedCaughtError(e *Thrown, kind ErrorClass) (*JSError, *Thrown) {
	if e != nil {
		if obj := matchingStandardError(e.Value, kind); obj != nil {
			return obj, nil
		}
	}
	msg := asciiText("caught value is not an instance of " + errorClassName(kind) + " (checked cast)")
	return nil, ThrowError(NewTypeErrorMessage(msg))
}
