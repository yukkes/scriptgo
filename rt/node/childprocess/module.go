package childprocess

import "scriptgo/rt"

func init() {
	rt.RegisterBuiltinModule("child_process", func() rt.Value {
		return rt.NewObject(
			"spawn", Spawn, "spawnSync", SpawnSync, "execSync", ExecSync, "execFileSync", ExecFileSync,
			"exec", &customPromisify{call: Exec, promised: func(args ...rt.Value) rt.Value {
				cmd, rest := splitCommand(args)
				return ExecFileAsync(shell, append([]rt.Value{rt.NewArray[rt.Value]("-c", cmd)}, rest...)...)
			}},
			"execFile", &customPromisify{call: func(args ...rt.Value) rt.Value {
				file, rest := splitCommand(args)
				return ExecFile(file, rest...)
			}, promised: func(args ...rt.Value) rt.Value {
				file, rest := splitCommand(args)
				return ExecFileAsync(file, rest...)
			}},
		)
	})
}

const shell = "/bin/sh"

// Exec is exec(command, options?, callback?): the command run by the shell.
func Exec(args ...rt.Value) rt.Value {
	cmd, rest := splitCommand(args)
	return ExecFile(shell, append([]rt.Value{rt.NewArray[rt.Value]("-c", cmd)}, rest...)...)
}

func splitCommand(args []rt.Value) (string, []rt.Value) {
	if len(args) == 0 {
		return "", nil
	}
	return rt.ToString(args[0]), args[1:]
}

// customPromisify is a callback-style function with its own promisified form
// (util.promisify.custom): exec and execFile resolve to { stdout, stderr }.
type customPromisify struct {
	call     func(args ...rt.Value) rt.Value
	promised func(args ...rt.Value) rt.Value
}

func (f *customPromisify) Call(args ...rt.Value) rt.Value { return f.call(args...) }
func (f *customPromisify) Promisified() rt.Value          { return f.promised }

// Module is the module object (import * as m / a default import used as a
// value).
func Module() rt.Value { m, _ := rt.BuiltinModule("child_process"); return m }
