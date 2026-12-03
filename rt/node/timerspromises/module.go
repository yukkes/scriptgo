package timerspromises

import "scriptgo/rt"

func init() {
	rt.RegisterBuiltinModule("timers/promises", func() rt.Value { return rt.NewObject("setTimeout", SetTimeout) })
}

// Module is the module object (import * as m / a default import used as a
// value).
func Module() rt.Value { m, _ := rt.BuiltinModule("timers/promises"); return m }
