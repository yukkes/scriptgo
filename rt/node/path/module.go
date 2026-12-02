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
