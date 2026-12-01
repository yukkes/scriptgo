package nodeos

import "scriptgo/rt"

func init() {
	rt.RegisterBuiltinModule("os", func() rt.Value {
		return rt.NewObject(
			"homedir", Homedir, "tmpdir", Tmpdir, "platform", Platform, "arch", Arch, "hostname", Hostname,
			"cpus", Cpus, "release", Release, "version", Version, "EOL", EOL, "constants", Constants,
		)
	})
}
