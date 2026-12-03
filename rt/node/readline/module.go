package readline

import "scriptgo/rt"

func init() {
	rt.RegisterBuiltinModule("readline", func() rt.Value { return rt.NewObject("createInterface", CreateInterface) })
}

// Module is the module object (import * as m / a default import used as a
// value).
func Module() rt.Value { m, _ := rt.BuiltinModule("readline"); return m }
