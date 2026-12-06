package rt

import (
	"os"
	"runtime"
	"runtime/debug"
)

// Thrown carries a JavaScript exception through a Go panic or Async rejection.
type Thrown struct {
	Value Value
}

// Error implements Go's error interface so custom JS error objects can be
// returned directly from rt.Async callbacks without losing their JS type/fields.
func (t *Thrown) Error() string {
	if t == nil {
		return ""
	}
	return ToString(t.Value)
}

// Throw is the throw statement.
func Throw(v Value) {
	pendingThis = nil
	if traceThrows {
		ErrorLog("scriptgo: throw " + Inspect(v) + "\n" + string(debug.Stack()))
	}
	if e, ok := v.(*Error); ok && e != nil && e.outer != nil {
		v = e.outer
	}
	panic(&Thrown{Value: v})
}

// traceThrows (SCRIPTGO_TRACE=1) prints the Go stack of every throw, to
// find the TypeScript source of a runtime error in the generated code.
var traceThrows = os.Getenv("SCRIPTGO_TRACE") != ""

// Error is a JavaScript Error object.
type Error struct {
	Name    string
	Message string
	Stack   string
	Cause   Value
	Code    Value
	extra   map[string]Value
	// outer is the instance of a generated Error subclass that embeds this
	// Error, so a value seen as a plain Error (a variable typed Error) still
	// answers instanceof Subclass, and a rethrow throws the subclass.
	outer Value
}

// SetOuter records the subclass instance that embeds e.
func (e *Error) SetOuter(v Value) { e.outer = v }

// ErrorOuter is the subclass instance embedding e, or e itself.
func ErrorOuter(e *Error) Value {
	if e == nil {
		return Undefined
	}
	if e.outer != nil {
		return e.outer
	}
	return e
}

// NewError is new Error(message, options?).
func NewError(message string, opts ...Value) *Error {
	e := &Error{Name: "Error", Message: message, Cause: Undefined, Code: Undefined}
	if len(opts) > 0 && !IsNullish(opts[0]) {
		if HasProp(opts[0], "cause") {
			e.Cause = GetProp(opts[0], "cause")
		}
	}
	return e
}

// NewRangeError is new RangeError(message, options?).
func NewRangeError(message string, opts ...Value) *Error {
	e := NewError(message, opts...)
	e.Name = "RangeError"
	return e
}

// NewSyntaxError is new SyntaxError(message, options?).
func NewSyntaxError(message string, opts ...Value) *Error {
	e := NewError(message, opts...)
	e.Name = "SyntaxError"
	return e
}

// NewEvalError is new EvalError(message, options?).
func NewEvalError(message string, opts ...Value) *Error {
	e := NewError(message, opts...)
	e.Name = "EvalError"
	return e
}

// NewReferenceError is new ReferenceError(message, options?).
func NewReferenceError(message string, opts ...Value) *Error {
	e := NewError(message, opts...)
	e.Name = "ReferenceError"
	return e
}

// NewURIError is new URIError(message, options?).
func NewURIError(message string, opts ...Value) *Error {
	e := NewError(message, opts...)
	e.Name = "URIError"
	return e
}

// errorBase is promoted to every type that embeds *Error (Error subclasses
// in generated code and runtime/SDK error types), so they count as Errors.
func (e *Error) errorBase() *Error { return e }

type errorSub interface{ errorBase() *Error }

// ErrorOf returns the Error part of v: v itself or the *Error it embeds.
func ErrorOf(v Value) (*Error, bool) {
	if s, ok := v.(errorSub); ok {
		if e := s.errorBase(); e != nil {
			return e, true
		}
	}
	return nil, false
}

// IsError is v instanceof Error.
func IsError(v Value) bool {
	_, ok := ErrorOf(v)
	return ok
}

// IsErrorNamed is v instanceof TypeError (or another built-in error class,
// or a class known only by name): an Error whose name matches.
func IsErrorNamed(v Value, name string) bool {
	e, ok := ErrorOf(v)
	return ok && e.Name == name
}

// ownField is the declared field name of e (code or cause).
func (e *Error) ownField(name string) Value {
	if name == "code" {
		return e.Code
	}
	return e.Cause
}

func (e *Error) GetField(name string) (Value, bool) {
	switch name {
	case "name":
		return e.Name, true
	case "message":
		return e.Message, true
	case "stack":
		return e.Stack, true
	case "cause":
		return e.Cause, true
	case "code":
		return e.Code, true
	}
	if e.extra != nil {
		if v, ok := e.extra[name]; ok {
			return v, true
		}
	}
	return nil, false
}

func (e *Error) SetField(name string, v Value) bool {
	switch name {
	case "name":
		e.Name = ToString(v)
		return true
	case "message":
		e.Message = ToString(v)
		return true
	case "stack":
		e.Stack = ToString(v)
		return true
	case "cause":
		e.Cause = v
		return true
	case "code":
		e.Code = v
		return true
	}
	if e.extra == nil {
		e.extra = map[string]Value{}
	}
	e.extra[name] = v
	return true
}

// JSString is Error.prototype.toString.
func (e *Error) JSString() string {
	if e.Message == "" {
		return e.Name
	}
	return e.Name + ": " + e.Message
}

// Try runs body; a JavaScript exception thrown inside it reaches catch.
// Go runtime panics that are not JavaScript exceptions keep propagating.
func Try(body func(), catch func(Value), finally func()) {
	if finally != nil {
		defer finally()
	}
	if catch == nil {
		body()
		return
	}
	var caught *Thrown
	func() {
		defer func() {
			if r := recover(); r != nil {
				t, ok := AsThrown(r)
				if !ok {
					panic(r)
				}
				caught = t
			}
		}()
		body()
	}()
	if caught != nil {
		catch(caught.Value)
	}
}

// TryJump is Try for a block that can exit via return, break or continue.
// When finally returns true (because it executed its own return, break or
// continue), any pending JavaScript exception from body or catch is suppressed.
func TryJump(body func(), catch func(Value), finally func() bool) {
	var pending *Thrown
	var stopped bool
	func() {
		defer func() {
			if r := recover(); r != nil {
				if _, ok := r.(genStop); ok {
					stopped = true
					return
				}
				t, ok := AsThrown(r)
				if !ok {
					panic(r)
				}
				pending = t
			}
		}()
		if catch == nil {
			body()
			return
		}
		var caught *Thrown
		func() {
			defer func() {
				if r := recover(); r != nil {
					t, ok := r.(*Thrown)
					if !ok {
						panic(r)
					}
					caught = t
				}
			}()
			body()
		}()
		if caught != nil {
			catch(caught.Value)
		}
	}()
	if finally != nil && finally() {
		return
	}
	if stopped {
		panic(genStop{})
	}
	if pending != nil {
		panic(pending)
	}
}

// Run runs a program's top-level code (including top-level await) and drains
// the cooperative event loop until all microtasks, timers and pending async I/O
// complete. An uncaught JavaScript exception is reported on stderr and exits with 1.
func Run(body func()) {
	var uncaught Value
	hasUncaught := false
	p := RunAsyncVoid(body)
	if p.state == promiseRejected {
		p.handled = true
		ErrorLog("Uncaught " + Inspect(p.reason))
		Exit(1)
	}
	p.onSettled(func() {
		if p.state == promiseRejected {
			uncaught = p.reason
			hasUncaught = true
		}
	})
	loop.drain(nil)
	if hasUncaught {
		ErrorLog("Uncaught " + Inspect(uncaught))
		Exit(1)
	}
	code := 0
	if ExitCodeHook != nil {
		code = ExitCodeHook()
	}
	Exit(code)
}

// ExitCodeHook, set by node:process, reports process.exitCode when the event
// loop drains.
var ExitCodeHook func() int

var atExit []func()

// AtExit registers fn to run before the process exits (terminal restore).
func AtExit(fn func()) { atExit = append(atExit, fn) }

// ExitHook, when set, replaces exiting: vitest makes an unmocked
// process.exit throw instead of ending the test run.
var ExitHook func(code int)

// Exit runs the AtExit hooks and exits with code.
func Exit(code int) {
	if ExitHook != nil {
		ExitHook(code)
		return
	}
	hooks := atExit
	atExit = nil
	for i := len(hooks) - 1; i >= 0; i-- {
		hooks[i]()
	}
	os.Exit(code)
}

// AsThrown is the JavaScript exception a recovered panic stands for: a
// thrown value, or a TypeError for a Go runtime error (a nil dereference or
// an index out of range in converted code, where JavaScript would throw
// "Cannot read properties of undefined"), with the Go stack in its stack.
func AsThrown(r any) (*Thrown, bool) {
	switch x := r.(type) {
	case *Thrown:
		return x, true
	case runtime.Error:
		e := NewTypeError(x.Error())
		e.Stack = "TypeError: " + x.Error() + "\n" + string(debug.Stack())
		if traceThrows {
			ErrorLog("scriptgo: Go runtime error " + e.Stack)
		}
		return &Thrown{Value: e}, true
	}
	return nil, false
}

// domExceptionCodes are the legacy codes of the DOMException names.
var domExceptionCodes = map[string]float64{
	"IndexSizeError": 1, "NotFoundError": 8, "NotSupportedError": 9, "InvalidStateError": 11,
	"SyntaxError": 12, "InvalidAccessError": 15, "TypeMismatchError": 17, "SecurityError": 18,
	"NetworkError": 19, "AbortError": 20, "TimeoutError": 23, "DataCloneError": 25,
}

// NewDOMException is new DOMException(message, name).
func NewDOMException(message string, name ...string) *Error {
	e := NewError(message)
	e.Name = "Error"
	if len(name) > 0 {
		e.Name = name[0]
	}
	e.Code = domExceptionCodes[e.Name]
	return e
}
