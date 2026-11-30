package path

import "scriptgo/rt"

func init() {
	rt.RegisterBuiltinModule("path", func() rt.Value { return Default })
}
