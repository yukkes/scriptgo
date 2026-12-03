package rt

import (
	"context"
	"reflect"
	"sync"
)

// AbortSignal is a JavaScript AbortSignal bridged to a Go context.Context.
type AbortSignal struct {
	Aborted   bool
	Reason    Value
	ctx       context.Context
	cancel    context.CancelFunc
	listeners []func()
}

// AbortController is a JavaScript AbortController.
type AbortController struct {
	Signal *AbortSignal
}

func (c *AbortController) GetField(name string) (Value, bool) {
	if name == "signal" {
		return c.Signal, true
	}
	return nil, false
}
func (*AbortController) SetField(string, Value) bool { return false }
func (*AbortController) HasMethod(name string) bool  { return name == "abort" }
func (c *AbortController) CallMethod(name string, args ...Value) (Value, bool) {
	if name == "abort" {
		c.Abort(args...)
		return Undefined, true
	}
	return nil, false
}

// NewAbortController creates an AbortController backed by a cancellable Go context.
func NewAbortController() *AbortController {
	ctx, cancel := context.WithCancel(context.Background())
	return &AbortController{
		Signal: &AbortSignal{
			Reason: Undefined,
			ctx:    ctx,
			cancel: cancel,
		},
	}
}

// Abort marks the signal aborted, cancels the underlying Go context, and
// invokes any registered "abort" listeners.
func (c *AbortController) Abort(reason ...Value) {
	s := c.Signal
	if s.Aborted {
		return
	}
	s.Aborted = true
	if len(reason) > 0 && !IsUndefined(reason[0]) {
		s.Reason = reason[0]
	} else {
		s.Reason = &Error{Name: "AbortError", Message: "This operation was aborted"}
	}
	if s.cancel != nil {
		s.cancel()
	}
	ls := s.listeners
	s.listeners = nil
	for _, fn := range ls {
		fn()
	}
}

// Context returns the Go context.Context cancelled when this signal aborts.
func (s *AbortSignal) Context() context.Context {
	if s == nil || s.ctx == nil {
		return context.Background()
	}
	return s.ctx
}

// ThrowIfAborted is AbortSignal.prototype.throwIfAborted().
func (s *AbortSignal) ThrowIfAborted() {
	if s != nil && s.Aborted {
		Throw(s.Reason)
	}
}

// AddEventListener registers an "abort" listener.
func (s *AbortSignal) AddEventListener(event string, fn func()) {
	if event != "abort" || fn == nil {
		return
	}
	if s.Aborted {
		return
	}
	s.listeners = append(s.listeners, fn)
}

// RemoveEventListener unregisters an "abort" listener.
func (s *AbortSignal) RemoveEventListener(event string, fn func()) {
	if event != "abort" || fn == nil {
		return
	}
	target := reflect.ValueOf(fn).Pointer()
	for i, l := range s.listeners {
		if reflect.ValueOf(l).Pointer() == target {
			s.listeners = append(s.listeners[:i], s.listeners[i+1:]...)
			return
		}
	}
}

// AbortSignalAbort is AbortSignal.abort(reason?).
func AbortSignalAbort(reason ...Value) *AbortSignal {
	c := NewAbortController()
	c.Abort(reason...)
	return c.Signal
}

// AbortSignalTimeout is AbortSignal.timeout(ms). As in Node, its timer does
// not keep the process alive.
func AbortSignalTimeout(ms float64) *AbortSignal {
	c := NewAbortController()
	id := SetTimeout(func() {
		c.Abort(&Error{Name: "TimeoutError", Message: "The operation was aborted due to timeout"})
	}, ms)
	UnrefTimer(id)
	return c.Signal
}

// AbortSignalAny is AbortSignal.any(signals).
func AbortSignalAny(signals Value) *AbortSignal {
	c := NewAbortController()
	for _, v := range IterValues(signals) {
		sig, ok := v.(*AbortSignal)
		if !ok || sig == nil {
			continue
		}
		if sig.Aborted {
			c.Abort(sig.Reason)
			return c.Signal
		}
		s := sig
		s.AddEventListener("abort", func() {
			c.Abort(s.Reason)
		})
	}
	return c.Signal
}

// Listeners returns the signal's "abort" listeners (events.getEventListeners).
func (s *AbortSignal) Listeners() []Value {
	out := make([]Value, len(s.listeners))
	for i, l := range s.listeners {
		out[i] = l
	}
	return out
}

// GetField, SetField, HasMethod and CallMethod read a signal held as a
// dynamic value (signal.aborted, signal.throwIfAborted()).
func (s *AbortSignal) GetField(name string) (Value, bool) {
	switch name {
	case "aborted":
		return s.Aborted, true
	case "reason":
		if s.Reason == nil {
			return Undefined, true
		}
		return s.Reason, true
	}
	return nil, false
}

func (s *AbortSignal) SetField(string, Value) bool { return false }

func (s *AbortSignal) HasMethod(name string) bool {
	switch name {
	case "throwIfAborted", "addEventListener", "removeEventListener":
		return true
	}
	return false
}

func (s *AbortSignal) CallMethod(name string, args ...Value) (Value, bool) {
	listener := func() (string, func()) {
		if len(args) < 2 {
			return "", nil
		}
		fn := args[1]
		return ToString(args[0]), abortListener(fn)
	}
	switch name {
	case "throwIfAborted":
		s.ThrowIfAborted()
		return Undefined, true
	case "addEventListener":
		ev, fn := listener()
		s.AddEventListener(ev, fn)
		return Undefined, true
	case "removeEventListener":
		ev, fn := listener()
		s.RemoveEventListener(ev, fn)
		return Undefined, true
	}
	return nil, false
}

// abortListener is a dynamic listener as the func() AddEventListener keeps;
// the same function value gives the same func, so removing it works.
func abortListener(fn Value) func() {
	if f, ok := fn.(func()); ok {
		return f
	}
	abortListenersMu.Lock()
	defer abortListenersMu.Unlock()
	key := funcIdentity(fn)
	if f, ok := abortListeners[key]; ok {
		return f
	}
	f := func() { CallDynamic(fn) }
	abortListeners[key] = f
	return f
}

var (
	abortListenersMu sync.Mutex
	abortListeners   = map[any]func(){}
)
