package nodebuffer

import "scriptgo/rt"

func init() {
	rt.RegisterBuiltinModule("buffer", func() rt.Value { return rt.NewObject("Buffer", Buffer, "constants", Constants) })
}

// Module is the module object (import * as m / a default import used as a
// value).
func Module() rt.Value { m, _ := rt.BuiltinModule("buffer"); return m }
