package fs

import "scriptgo/rt"

func init() {
	rt.RegisterBuiltinModule("fs", func() rt.Value {
		return rt.NewObject(
			"readFileSync", ReadFileSync, "writeFileSync", WriteFileSync, "appendFileSync", AppendFileSync,
			"existsSync", ExistsSync, "statSync", StatSync, "lstatSync", LstatSync,
			"readdirSync", ReaddirSync, "mkdirSync", MkdirSync, "rmSync", RmSync,
			"unlinkSync", UnlinkSync, "renameSync", RenameSync, "realpathSync", RealpathSync,
			"copyFileSync", CopyFileSync, "openSync", OpenSync, "closeSync", CloseSync,
			"readSync", ReadSync, "writeSync", WriteSync, "accessSync", AccessSync,
			"createReadStream", CreateReadStream, "createWriteStream", CreateWriteStream,
			"constants", Constants,
		)
	})
}
