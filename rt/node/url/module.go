package nodeurl

import "scriptgo/rt"

func init() {
	rt.RegisterBuiltinModule("url", func() rt.Value {
		return rt.NewObject("fileURLToPath", FileURLToPath, "pathToFileURL", PathToFileURL)
	})
}
