package fspromises

import "scriptgo/rt"

func init() {
	rt.RegisterBuiltinModule("fs/promises", func() rt.Value {
		return rt.NewObject(
			"readFile", ReadFile, "writeFile", WriteFile, "appendFile", AppendFile, "mkdir", Mkdir,
			"mkdtemp", Mkdtemp, "readdir", Readdir, "stat", Stat, "lstat", Lstat, "unlink", Unlink,
			"rmdir", Rmdir, "rm", Rm, "rename", Rename, "copyFile", CopyFile, "chmod", Chmod,
			"realpath", Realpath, "readlink", Readlink, "symlink", Symlink, "access", Access, "open", Open,
		)
	})
}

// Module is the module object (import * as m / a default import used as a
// value).
func Module() rt.Value { m, _ := rt.BuiltinModule("fs/promises"); return m }
