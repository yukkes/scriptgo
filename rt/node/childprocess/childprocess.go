// Package childprocess implements Node.js node:child_process.
package childprocess

import (
	"bytes"
	"context"
	"os/exec"

	"scriptgo/rt"
)

// SpawnSyncResult is the return value of spawnSync.
type SpawnSyncResult struct {
	Status float64
	Stdout rt.Value
	Stderr rt.Value
	Error  rt.Value
}

func extractArgs(args *rt.Array[string]) []string {
	if args == nil {
		return nil
	}
	return args.Items
}

func applyOpts(cmd *exec.Cmd, opts ...rt.Value) (encoding string) {
	if len(opts) == 0 || rt.IsNullish(opts[0]) {
		return ""
	}
	if cwd := rt.GetProp(opts[0], "cwd"); !rt.IsNullish(cwd) {
		cmd.Dir = rt.ToString(cwd)
	}
	if enc := rt.GetProp(opts[0], "encoding"); !rt.IsNullish(enc) {
		encoding = rt.ToString(enc)
	}
	if input := rt.GetProp(opts[0], "input"); !rt.IsNullish(input) {
		switch x := input.(type) {
		case string:
			cmd.Stdin = bytes.NewBufferString(x)
		case *rt.Bytes:
			cmd.Stdin = bytes.NewReader(x.Data)
		}
	}
	return encoding
}

func signalContext(opts ...rt.Value) context.Context {
	if len(opts) > 0 && !rt.IsNullish(opts[0]) {
		if sig, ok := rt.GetProp(opts[0], "signal").(*rt.AbortSignal); ok && sig != nil {
			return sig.Context()
		}
	}
	return context.Background()
}

func ExecFileSync(file string, args *rt.Array[string], opts ...rt.Value) rt.Value {
	cmd := exec.CommandContext(signalContext(opts...), file, extractArgs(args)...)
	enc := applyOpts(cmd, opts...)
	out, err := cmd.Output()
	if err != nil {
		rt.Throw(rt.NewError(err.Error()))
	}
	if enc != "" {
		return rt.BytesFromSlice(out, true).ToString(enc)
	}
	return rt.BytesFromSlice(out, true)
}

func SpawnSync(file string, args *rt.Array[string], opts ...rt.Value) *SpawnSyncResult {
	cmd := exec.CommandContext(signalContext(opts...), file, extractArgs(args)...)
	enc := applyOpts(cmd, opts...)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err := cmd.Run()
	status := 0.0
	var errVal rt.Value = rt.Undefined
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			status = float64(ee.ExitCode())
		} else {
			status = -1
			errVal = rt.NewError(err.Error())
		}
	}
	var stdout, stderr rt.Value
	if enc != "" {
		stdout = rt.BytesFromSlice(outBuf.Bytes(), true).ToString(enc)
		stderr = rt.BytesFromSlice(errBuf.Bytes(), true).ToString(enc)
	} else {
		stdout = rt.BytesFromSlice(outBuf.Bytes(), true)
		stderr = rt.BytesFromSlice(errBuf.Bytes(), true)
	}
	return &SpawnSyncResult{Status: status, Stdout: stdout, Stderr: stderr, Error: errVal}
}

// ExecFileAsync runs a command off the JS thread via rt.Async, respecting AbortSignal.
func ExecFileAsync(file string, args *rt.Array[string], opts ...rt.Value) *rt.Promise[*SpawnSyncResult] {
	ctx := signalContext(opts...)
	argv := append([]string(nil), extractArgs(args)...)
	var dir, enc string
	if len(opts) > 0 && !rt.IsNullish(opts[0]) {
		if cwd := rt.GetProp(opts[0], "cwd"); !rt.IsNullish(cwd) {
			dir = rt.ToString(cwd)
		}
		if e := rt.GetProp(opts[0], "encoding"); !rt.IsNullish(e) {
			enc = rt.ToString(e)
		}
	}
	return rt.Async(func() (*SpawnSyncResult, error) {
		cmd := exec.CommandContext(ctx, file, argv...)
		if dir != "" {
			cmd.Dir = dir
		}
		var outBuf, errBuf bytes.Buffer
		cmd.Stdout = &outBuf
		cmd.Stderr = &errBuf
		err := cmd.Run()
		status := 0.0
		var errVal rt.Value = rt.Undefined
		if err != nil {
			if ee, ok := err.(*exec.ExitError); ok {
				status = float64(ee.ExitCode())
			} else {
				return nil, err
			}
		}
		var stdout, stderr rt.Value
		if enc != "" {
			stdout = rt.BytesFromSlice(outBuf.Bytes(), true).ToString(enc)
			stderr = rt.BytesFromSlice(errBuf.Bytes(), true).ToString(enc)
		} else {
			stdout = rt.BytesFromSlice(outBuf.Bytes(), true)
			stderr = rt.BytesFromSlice(errBuf.Bytes(), true)
		}
		return &SpawnSyncResult{Status: status, Stdout: stdout, Stderr: stderr, Error: errVal}, nil
	})
}
