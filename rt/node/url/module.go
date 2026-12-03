package nodeurl

import "scriptgo/rt"

func init() {
	rt.RegisterBuiltinModule("url", func() rt.Value {
		return rt.NewObject("fileURLToPath", FileURLToPath, "pathToFileURL", PathToFileURL, "URL", NewURL, "URLSearchParams", NewURLSearchParams)
	})
}

// Module is the module object (import * as m / a default import used as a
// value).
func Module() rt.Value { m, _ := rt.BuiltinModule("url"); return m }
