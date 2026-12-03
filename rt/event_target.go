package rt

import "reflect"

// DynamicClass represents a function-scoped JavaScript class (or class
// expression): it is callable as a constructor and carries static properties.
type DynamicClass struct {
	*Object
	ctor func(...Value) Value
}

// NewDynamicClass builds a DynamicClass backed by the given constructor closure.
func NewDynamicClass(ctor func(...Value) Value) *DynamicClass {
	return &DynamicClass{Object: NewObject(), ctor: ctor}
}

// Call invokes the class constructor (new C(...args)).
func (c *DynamicClass) Call(args ...Value) Value {
	return c.ctor(args...)
}

func (c *DynamicClass) GetField(name string) (Value, bool) {
	if c.Object.Has(name) {
		return c.Object.Get(name), true
	}
	return nil, false
}

func (c *DynamicClass) SetField(name string, v Value) bool {
	c.Object.Put(name, v)
	return true
}

func (c *DynamicClass) HasMethod(name string) bool {
	return c.Object.Has(name) && TypeOf(c.Object.Get(name)) == "function"
}

func (c *DynamicClass) CallMethod(name string, args ...Value) (Value, bool) {
	if c.Object.Has(name) {
		fn := c.Object.Get(name)
		if TypeOf(fn) == "function" {
			return CallDynamic(fn, args...), true
		}
	}
	return nil, false
}

type eventListenerEntry struct {
	fn   Value
	once bool
}

// EventTargetObject implements Web/Node EventTarget backed by an *Object so
// subclasses (including local classes extending EventTarget) can attach arbitrary
// properties and methods while supporting addEventListener/removeEventListener/dispatchEvent.
type EventTargetObject struct {
	*Object
	listeners map[string][]*eventListenerEntry
}

// NewEventTargetObject creates a new EventTarget instance.
func NewEventTargetObject() *EventTargetObject {
	et := &EventTargetObject{
		Object:    NewObject(),
		listeners: map[string][]*eventListenerEntry{},
	}
	et.Put("addEventListener", func(args ...Value) Value {
		if len(args) < 2 {
			return Undefined
		}
		typ := ToString(args[0])
		fn := args[1]
		if IsNullish(fn) {
			return Undefined
		}
		once := false
		var sig *AbortSignal
		if len(args) >= 3 && !IsNullish(args[2]) {
			if HasProp(args[2], "once") {
				once = Truthy(GetProp(args[2], "once"))
			}
			if s, ok := GetProp(args[2], "signal").(*AbortSignal); ok {
				sig = s
			}
		}
		if sig != nil && sig.Aborted {
			return Undefined
		}
		// Deduplicate by listener identity as per DOM EventTarget spec.
		for _, existing := range et.listeners[typ] {
			if sameListener(existing.fn, fn) {
				return Undefined
			}
		}
		entry := &eventListenerEntry{fn: fn, once: once}
		et.listeners[typ] = append(et.listeners[typ], entry)
		if sig != nil {
			sig.AddEventListener("abort", func() {
				et.removeListener(typ, fn)
			})
		}
		return Undefined
	})
	et.Put("removeEventListener", func(args ...Value) Value {
		if len(args) < 2 {
			return Undefined
		}
		et.removeListener(ToString(args[0]), args[1])
		return Undefined
	})
	et.Put("dispatchEvent", func(args ...Value) Value {
		if len(args) == 0 || IsNullish(args[0]) {
			return true
		}
		ev := args[0]
		typ := ToString(GetProp(ev, "type"))
		SetProp(ev, "target", et)
		SetProp(ev, "currentTarget", et)
		ls := et.listeners[typ]
		if len(ls) == 0 {
			return true
		}
		snapshot := append([]*eventListenerEntry(nil), ls...)
		var kept []*eventListenerEntry
		for _, l := range ls {
			if !l.once {
				kept = append(kept, l)
			}
		}
		et.listeners[typ] = kept
		for _, l := range snapshot {
			if TypeOf(l.fn) == "function" {
				CallDynamic(l.fn, ev)
			} else if HasProp(l.fn, "handleEvent") {
				CallMethod(l.fn, "handleEvent", ev)
			}
		}
		return !Truthy(GetProp(ev, "defaultPrevented"))
	})
	return et
}

func sameListener(a, b Value) bool {
	if a == nil || b == nil {
		return a == b
	}
	ra, rb := reflect.ValueOf(a), reflect.ValueOf(b)
	if ra.Type() != rb.Type() {
		return false
	}
	if ra.Kind() == reflect.Func {
		return funcIdentity(a) == funcIdentity(b)
	}
	if ra.Type().Comparable() {
		return a == b
	}
	return false
}

func (et *EventTargetObject) removeListener(typ string, fn Value) {
	ls := et.listeners[typ]
	for i, l := range ls {
		if sameListener(l.fn, fn) {
			et.listeners[typ] = append(ls[:i], ls[i+1:]...)
			return
		}
	}
}

// EventListeners returns the registered listeners for typ (used by node:events getEventListeners).
func (et *EventTargetObject) EventListeners(typ string) []Value {
	ls := et.listeners[typ]
	out := make([]Value, 0, len(ls))
	for _, l := range ls {
		out = append(out, l.fn)
	}
	return out
}

func (et *EventTargetObject) GetField(name string) (Value, bool) {
	if et.Object.Has(name) {
		return et.Object.Get(name), true
	}
	return nil, false
}

func (et *EventTargetObject) SetField(name string, v Value) bool {
	et.Object.Put(name, v)
	return true
}

func (et *EventTargetObject) HasMethod(name string) bool {
	return et.Object.Has(name) && TypeOf(et.Object.Get(name)) == "function"
}

func (et *EventTargetObject) CallMethod(name string, args ...Value) (Value, bool) {
	if et.Object.Has(name) {
		fn := et.Object.Get(name)
		if TypeOf(fn) == "function" {
			return CallDynamic(fn, args...), true
		}
	}
	return nil, false
}

// NewEvent constructs a Web/Node Event (or MessageEvent/CloseEvent/ErrorEvent/CustomEvent).
func NewEvent(args ...Value) *Object {
	typ := ""
	if len(args) > 0 {
		typ = ToString(args[0])
	}
	ev := NewObject(
		"type", typ,
		"bubbles", false,
		"cancelable", false,
		"composed", false,
		"defaultPrevented", false,
		"target", Null,
		"currentTarget", Null,
	)
	ev.Put("preventDefault", func(...Value) Value {
		if Truthy(ev.Get("cancelable")) {
			ev.Put("defaultPrevented", true)
		}
		return Undefined
	})
	ev.Put("stopPropagation", func(...Value) Value { return Undefined })
	ev.Put("stopImmediatePropagation", func(...Value) Value { return Undefined })
	if len(args) > 1 && !IsNullish(args[1]) {
		ObjectAssign(ev, args[1])
	}
	return ev
}
