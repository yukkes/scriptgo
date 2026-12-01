package nodecrypto

import "scriptgo/rt"

func init() {
	rt.RegisterBuiltinModule("crypto", func() rt.Value {
		return rt.NewObject(
			"createHash", CreateHash, "createHmac", CreateHmac, "randomBytes", RandomBytes,
			"randomUUID", RandomUUID, "getRandomValues", GetRandomValues, "timingSafeEqual", TimingSafeEqual,
		)
	})
}
