package nodeos

import "scriptgo/rt"

func init() {
	rt.RegisterBuiltinModule("os", func() rt.Value {
		return rt.NewObject("homedir", Homedir, "tmpdir", Tmpdir, "platform", Platform, "arch", Arch,
			"hostname", Hostname, "release", Release, "type", Type, "EOL", EOL, "constants", Constants)
	})
}
