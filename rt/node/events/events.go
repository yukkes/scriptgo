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

func NewEventEmitter() *EventEmitter {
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
	for i, l := range ls {
		if rt.SameFunc(l.fn, fn) || rt.StrictEquals(l.fn, fn) {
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
	rv := reflect.ValueOf(fn)
	if !rv.IsValid() || rv.Kind() != reflect.Func {
		return
	}
	ft := rv.Type()
	in := make([]reflect.Value, ft.NumIn())
	for i := 0; i < ft.NumIn(); i++ {
		pt := ft.In(i)
		if i < len(args) && args[i] != nil {
			av := reflect.ValueOf(args[i])
			if av.Type().AssignableTo(pt) {
				in[i] = av
				continue
			}
		}
		in[i] = reflect.Zero(pt)
	}
	rv.Call(in)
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

func (e *EventEmitter) PrependListener(event string, fn rt.Value) *EventEmitter {
	if e.events == nil {
		e.events = map[string][]*listener{}
	}
	e.events[event] = append([]*listener{{fn: fn}}, e.events[event]...)
	return e
}

func (e *EventEmitter) PrependOnceListener(event string, fn rt.Value) *EventEmitter {
	if e.events == nil {
		e.events = map[string][]*listener{}
	}
	e.events[event] = append([]*listener{{fn: fn, once: true}}, e.events[event]...)
	return e
}

func (e *EventEmitter) Listeners(event string) *rt.Array[rt.Value] {
	out := make([]rt.Value, 0, len(e.events[event]))
	for _, l := range e.events[event] {
		out = append(out, l.fn)
	}
	return rt.FromSlice(out)
}

func (e *EventEmitter) RawListeners(event string) *rt.Array[rt.Value] { return e.Listeners(event) }

func (e *EventEmitter) EventNames() *rt.Array[string] {
	var out []string
	for name, ls := range e.events {
		if len(ls) > 0 {
			out = append(out, name)
		}
	}
	return rt.FromSlice(out)
}

func (e *EventEmitter) SetMaxListeners(float64) *EventEmitter { return e }
func (e *EventEmitter) GetMaxListeners() float64              { return 10 }
