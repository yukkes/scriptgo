package rt

import (
	"fmt"
	"os"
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
	if traceThrows {
		fmt.Fprintf(os.Stderr, "scriptgo: throw %s\n%s\n", Inspect(v), debug.Stack())
	}
	panic(&Thrown{Value: v})
}

// traceThrows (SCRIPTGO_TRACE_THROW=1) prints the Go stack of every throw.
var traceThrows = os.Getenv("SCRIPTGO_TRACE_THROW") != ""

// Error is a JavaScript Error object.
type Error struct {
	Name    string
	Message string
	Stack   string
	Cause   Value
	Code    Value
	extra   map[string]Value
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
				t, ok := r.(*Thrown)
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
		os.Exit(1)
	}
	p.onSettled(func() {
		if p.state == promiseRejected {
			uncaught = p.reason
			hasUncaught = true
		}
	})
	loop.drain()
	if hasUncaught {
		ErrorLog("Uncaught " + Inspect(uncaught))
		os.Exit(1)
	}
	if ExitHook != nil {
		code := ExitHook()
		loop.drain()
		if code != 0 {
			os.Exit(code)
		}
	}
}

// ExitHook, when set (by node:process), runs once the event loop is empty; it
// emits process "beforeExit"/"exit" and returns process.exitCode.
var ExitHook func() int

// TryGet evaluates an object-literal getter while the object is built. A
// struct field cannot hold an accessor, so the getter runs once here; if it
// throws (it reads state that is only ready later), the field stays empty.
func TryGet[T any](get func() T) (v T) {
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(*Thrown); !ok {
				panic(r)
			}
		}
	}()
	return get()
}
