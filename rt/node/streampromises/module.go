package streampromises

import "scriptgo/rt"

func init() {
	rt.RegisterBuiltinModule("stream/promises", func() rt.Value { return rt.NewObject("pipeline", Pipeline) })
}

// Module is the module object (import * as m / a default import used as a
// value).
func Module() rt.Value { m, _ := rt.BuiltinModule("stream/promises"); return m }
