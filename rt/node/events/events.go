// Package events implements Node.js node:events (EventEmitter).
package events

import (
	"reflect"

	"scriptgo/rt"
)

type listener struct {
	fn   rt.Value
	once bool
}

// EventEmitter is Node.js EventEmitter.
type EventEmitter struct {
	events map[string][]*listener
}

// NewEventEmitter is new EventEmitter(options?) (captureRejections is not
// supported: the options are accepted and ignored).
func NewEventEmitter(options ...rt.Value) *EventEmitter {
	return &EventEmitter{events: map[string][]*listener{}}
}

func (e *EventEmitter) On(event string, fn rt.Value) *EventEmitter {
	if e.events == nil {
		e.events = map[string][]*listener{}
	}
	e.events[event] = append(e.events[event], &listener{fn: fn})
	return e
}

func (e *EventEmitter) AddListener(event string, fn rt.Value) *EventEmitter {
	return e.On(event, fn)
}

func (e *EventEmitter) Once(event string, fn rt.Value) *EventEmitter {
	if e.events == nil {
		e.events = map[string][]*listener{}
	}
	e.events[event] = append(e.events[event], &listener{fn: fn, once: true})
	return e
}

func (e *EventEmitter) Off(event string, fn rt.Value) *EventEmitter {
	ls := e.events[event]
	target := reflect.ValueOf(fn)
	for i, l := range ls {
		if reflect.ValueOf(l.fn).Pointer() == target.Pointer() {
			e.events[event] = append(ls[:i], ls[i+1:]...)
			break
		}
	}
	return e
}

func (e *EventEmitter) RemoveListener(event string, fn rt.Value) *EventEmitter {
	return e.Off(event, fn)
}

func (e *EventEmitter) RemoveAllListeners(event ...string) *EventEmitter {
	if len(event) == 0 {
		e.events = map[string][]*listener{}
	} else {
		delete(e.events, event[0])
	}
	return e
}

func (e *EventEmitter) ListenerCount(event string) float64 {
	return float64(len(e.events[event]))
}

func invokeListener(fn rt.Value, args []rt.Value) {
	switch f := fn.(type) {
	case func():
		f()
		return
	case func(...rt.Value):
		f(args...)
		return
	case func(rt.Value):
		var a rt.Value = rt.Undefined
		if len(args) > 0 {
			a = args[0]
		}
		f(a)
		return
	case func(rt.Value, rt.Value):
		var a, b rt.Value = rt.Undefined, rt.Undefined
		if len(args) > 0 {
			a = args[0]
		}
		if len(args) > 1 {
			b = args[1]
		}
		f(a, b)
		return
	}
	// Any other signature: the runtime's typed-boundary conversion.
	rt.CallDynamic(fn, args...)
}

func (e *EventEmitter) Emit(event string, args ...rt.Value) bool {
	ls := e.events[event]
	if len(ls) == 0 {
		return false
	}
	snapshot := append([]*listener(nil), ls...)
	var kept []*listener
	for _, l := range ls {
		if !l.once {
			kept = append(kept, l)
		}
	}
	e.events[event] = kept
	for _, l := range snapshot {
		invokeListener(l.fn, args)
	}
	return true
}

func argStr(args []rt.Value, i int) string {
	if i < len(args) {
		return rt.ToString(args[i])
	}
	return ""
}

func argVal(args []rt.Value, i int) rt.Value {
	if i < len(args) {
		return args[i]
	}
	return rt.Undefined
}

// HasMethod and CallMethod serve an emitter held as a dynamic value (and
// every type that embeds one).
func (e *EventEmitter) HasMethod(name string) bool {
	switch name {
	case "on", "addListener", "once", "off", "removeListener", "removeAllListeners",
		"emit", "listenerCount", "setMaxListeners", "getMaxListeners", "prependListener":
		return true
	}
	return false
}

func (e *EventEmitter) CallMethod(name string, args ...rt.Value) (rt.Value, bool) {
	switch name {
	case "on", "addListener", "prependListener":
		e.On(argStr(args, 0), argVal(args, 1))
		return e, true
	case "once":
		e.Once(argStr(args, 0), argVal(args, 1))
		return e, true
	case "off", "removeListener":
		e.Off(argStr(args, 0), argVal(args, 1))
		return e, true
	case "removeAllListeners":
		if len(args) > 0 && !rt.IsNullish(args[0]) {
			e.RemoveAllListeners(rt.ToString(args[0]))
		} else {
			e.RemoveAllListeners()
		}
		return e, true
	case "emit":
		if len(args) == 0 {
			return false, true
		}
		return e.Emit(rt.ToString(args[0]), args[1:]...), true
	case "listenerCount":
		return e.ListenerCount(argStr(args, 0)), true
	case "setMaxListeners":
		return e, true
	case "getMaxListeners":
		return 10.0, true
	}
	return nil, false
}

// GetEventListeners is events.getEventListeners(emitterOrTarget, name).
func GetEventListeners(target rt.Value, name string) *rt.Array[rt.Value] {
	switch t := target.(type) {
	case *EventEmitter:
		out := rt.NewArray[rt.Value]()
		for _, l := range t.events[name] {
			out.Push(l.fn)
		}
		return out
	case *rt.AbortSignal:
		if name != "abort" {
			return rt.NewArray[rt.Value]()
		}
		return rt.NewArray[rt.Value](t.Listeners()...)
	case interface{ EventListeners(string) []rt.Value }:
		return rt.NewArray[rt.Value](t.EventListeners(name)...)
	}
	return rt.NewArray[rt.Value]()
}
