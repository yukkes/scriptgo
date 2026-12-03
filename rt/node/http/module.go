package nodehttp

import "scriptgo/rt"

func init() {
	reg := func() rt.Value {
		return rt.NewObject("createServer", CreateServer, "Agent", NewAgent)
	}
	rt.RegisterBuiltinModule("http", reg)
	rt.RegisterBuiltinModule("https", reg)
}

// Module is the module object (import * as m / a default import used as a
// value).
func Module() rt.Value { m, _ := rt.BuiltinModule("http"); return m }
