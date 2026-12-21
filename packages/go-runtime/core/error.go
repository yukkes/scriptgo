package core

// JSError is the identity-bearing subset of the standard Error object.
// The emitter exposes only its read-only defaults and constructor message;
// stack, options, prototype mutation, and subclasses need separate lowering.
type JSError struct {
	message    Text
	kind       uint8
	hasMessage bool
}

const (
	plainError uint8 = iota
	rangeError
	typeError
	syntaxError
)

func NewError() *JSError                    { return &JSError{} }
func NewErrorMessage(message Text) *JSError { return &JSError{message: message, hasMessage: true} }

func NewRangeError() *JSError { return &JSError{kind: rangeError} }
func NewTypeError() *JSError  { return &JSError{kind: typeError} }

func NewRangeErrorMessage(message Text) *JSError {
	return &JSError{message: message, hasMessage: true, kind: rangeError}
}

func NewTypeErrorMessage(message Text) *JSError {
	return &JSError{message: message, hasMessage: true, kind: typeError}
}

func NewSyntaxErrorMessage(message Text) *JSError {
	return &JSError{message: message, hasMessage: true, kind: syntaxError}
}

func (e *JSError) Message() Text    { return e.message }
func (e *JSError) HasMessage() bool { return e.hasMessage }
func (e *JSError) Name() Text {
	switch e.kind {
	case syntaxError:
		return asciiText("SyntaxError")
	case rangeError:
		return "\x00R\x00a\x00n\x00g\x00e\x00E\x00r\x00r\x00o\x00r"
	case typeError:
		return "\x00T\x00y\x00p\x00e\x00E\x00r\x00r\x00o\x00r"
	default:
		return "\x00E\x00r\x00r\x00o\x00r"
	}
}
func (*JSError) HasName() bool { return false }
