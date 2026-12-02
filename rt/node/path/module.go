package path

import "scriptgo/rt"

func init() {
	rt.RegisterBuiltinModule("path", func() rt.Value {
		return rt.NewObject(
			"join", Join, "resolve", Resolve, "dirname", Dirname, "basename", Basename, "extname", Extname,
			"relative", Relative, "isAbsolute", IsAbsolute, "normalize", Normalize, "parse", Parse,
			"toNamespacedPath", ToNamespacedPath, "format", Default.Format, "sep", Sep, "delimiter", Default.Delimiter,
			"posix", Posix, "win32", Win32,
		)
	})
}

// Module is the module object (import * as m / a default import used as a
// value).
func Module() rt.Value { m, _ := rt.BuiltinModule("path"); return m }
