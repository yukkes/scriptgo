package rt

import (
	"context"
	"reflect"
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
