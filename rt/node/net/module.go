package nodenet

import "scriptgo/rt"

func init() {
	rt.RegisterBuiltinModule("net", func() rt.Value {
		return rt.NewObject(
			"isIP", IsIP,
			"isIPv4", IsIPv4,
			"isIPv6", IsIPv6,
			"Socket", NewSocket,
			"Server", CreateServer,
			"createConnection", CreateConnection,
			"connect", CreateConnection,
			"createServer", CreateServer,
		)
	})
}

// Module is the module object (import * as m / a default import used as a
// value).
func Module() rt.Value { m, _ := rt.BuiltinModule("net"); return m }
