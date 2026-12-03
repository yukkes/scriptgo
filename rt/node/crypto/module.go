package nodecrypto

import "scriptgo/rt"

func init() {
	rt.RegisterBuiltinModule("crypto", func() rt.Value {
		return rt.NewObject(
			"createHash", CreateHash, "createHmac", CreateHmac, "randomBytes", RandomBytes,
			"randomUUID", RandomUUID, "getRandomValues", GetRandomValues, "timingSafeEqual", TimingSafeEqual,
			"subtle", rt.NewObject("digest", SubtleDigest),
		)
	})
}

// Module is the module object (import * as m / a default import used as a
// value).
func Module() rt.Value { m, _ := rt.BuiltinModule("crypto"); return m }
