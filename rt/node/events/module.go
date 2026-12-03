package events

import "scriptgo/rt"

func init() {
	rt.RegisterBuiltinModule("events", func() rt.Value {
		return rt.NewObject("EventEmitter", NewEventEmitter, "default", NewEventEmitter, "getEventListeners", GetEventListeners)
	})
}

// Module is the module object (import * as m / a default import used as a
// value).
func Module() rt.Value { m, _ := rt.BuiltinModule("events"); return m }
