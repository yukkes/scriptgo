package perfhooks

import "scriptgo/rt"

func init() {
	rt.RegisterBuiltinModule("perf_hooks", func() rt.Value {
		return rt.NewObject("performance", Performance)
	})
}

// Module is the module object (import * as m / a default import used as a
// value).
func Module() rt.Value { m, _ := rt.BuiltinModule("perf_hooks"); return m }
