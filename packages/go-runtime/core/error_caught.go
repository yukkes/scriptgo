package core

// ErrorClass is the established typed Go Error family. Unknown or user
// subclasses remain outside these particular checked-cast entry points.
type ErrorClass uint8

const (
	ErrorClassError      ErrorClass = ErrorClass(plainError)
	ErrorClassRangeError ErrorClass = ErrorClass(rangeError)
	ErrorClassTypeError  ErrorClass = ErrorClass(typeError)
)

func IsCaughtError(e *Thrown, kind ErrorClass) bool {
	if e == nil || e.Value.Tag != ErrorTag {
		return false
	}
	obj := e.Value.NarrowError()
	return obj != nil && (kind == ErrorClassError || obj.kind == uint8(kind))
}

// CheckedCaughtError follows the upstream typed catch-boundary cast, which
// validates instead of silently erasing an unsupported TypeScript assertion.
// The match returns the original JS error identity, not a reconstructed copy.
func CheckedCaughtError(e *Thrown, kind ErrorClass) (*JSError, *Thrown) {
	if IsCaughtError(e, kind) {
		return e.Value.NarrowError(), nil
	}
	name := "Error"
	switch kind {
	case ErrorClassTypeError:
		name = "TypeError"
	case ErrorClassRangeError:
		name = "RangeError"
	}
	msg := asciiText("caught value is not an instance of " + name + " (checked cast)")
	return nil, ThrowError(NewTypeErrorMessage(msg))
}
