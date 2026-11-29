package rt

import "os"

// Thrown carries a JavaScript exception through a Go panic.
type Thrown struct {
	Value Value
}

// Throw is the throw statement.
func Throw(v Value) {
	panic(&Thrown{Value: v})
}

// Error is a JavaScript Error object.
type Error struct {
	Name    string
	Message string
}

// NewError is new Error(message).
func NewError(message string) *Error {
	return &Error{Name: "Error", Message: message}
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
}
