package stringdecoder

import "scriptgo/rt"

func init() {
	rt.RegisterBuiltinModule("string_decoder", func() rt.Value { return rt.NewObject("StringDecoder", NewStringDecoder) })
}

// Module is the module object (import * as m / a default import used as a
// value).
func Module() rt.Value { m, _ := rt.BuiltinModule("string_decoder"); return m }
