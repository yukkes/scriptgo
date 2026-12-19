package core

// JSError is the identity-bearing subset of the standard Error object.
// The emitter exposes only its read-only defaults and constructor message;
// stack, options, prototype mutation, and subclasses need separate lowering.
type JSError struct {
	message    Text
	hasMessage bool
}

func NewError() *JSError                    { return &JSError{} }
func NewErrorMessage(message Text) *JSError { return &JSError{message: message, hasMessage: true} }

func (e *JSError) Message() Text    { return e.message }
func (e *JSError) HasMessage() bool { return e.hasMessage }
func (*JSError) Name() Text         { return Text("\x00E\x00r\x00r\x00o\x00r") }
func (*JSError) HasName() bool      { return false }
