package stream

import "scriptgo/rt"

func init() {
	rt.RegisterBuiltinModule("stream", func() rt.Value { return rt.NewObject("PassThrough", NewPassThrough, "Readable", NewReadable) })
}

// Module is the module object (import * as m / a default import used as a
// value).
func Module() rt.Value { m, _ := rt.BuiltinModule("stream"); return m }
