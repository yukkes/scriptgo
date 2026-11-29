// Package childprocess implements Node.js node:child_process.
package childprocess

import (
	"bytes"
	"context"
	"io"
	"os/exec"

	"scriptgo/rt"
	nodeevents "scriptgo/rt/node/events"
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

func ExecSync(command string, opts ...rt.Value) rt.Value {
	cmd := exec.CommandContext(signalContext(opts...), "sh", "-c", command)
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

// ChildStream wraps a child process stdio stream with EventEmitter + SetEncoding.
type ChildStream struct {
	*nodeevents.EventEmitter
}

func (s *ChildStream) SetEncoding(_ string) *ChildStream { return s }

// ChildProcess represents a spawned child process returned by spawn().
type ChildProcess struct {
	*nodeevents.EventEmitter
	Stdout *ChildStream
	Stderr *ChildStream
	cmd    *exec.Cmd
	Pid    float64
	Killed bool
}

func (c *ChildProcess) Kill(sig ...rt.Value) bool {
	if c.cmd == nil || c.cmd.Process == nil {
		return false
	}
	c.Killed = true
	return c.cmd.Process.Kill() == nil
}

func Spawn(file string, args *rt.Array[string], opts ...rt.Value) *ChildProcess {
	cmd := exec.CommandContext(signalContext(opts...), file, extractArgs(args)...)
	applyOpts(cmd, opts...)
	cp := &ChildProcess{
		EventEmitter: nodeevents.NewEventEmitter(),
		Stdout:       &ChildStream{EventEmitter: nodeevents.NewEventEmitter()},
		Stderr:       &ChildStream{EventEmitter: nodeevents.NewEventEmitter()},
		cmd:          cmd,
	}
	stdoutPipe, err1 := cmd.StdoutPipe()
	stderrPipe, err2 := cmd.StderrPipe()
	if err1 != nil || err2 != nil {
		return cp
	}
	if err := cmd.Start(); err != nil {
		rt.QueueMicrotask(func() { cp.Emit("error", rt.NewError(err.Error())) })
		return cp
	}
	if cmd.Process != nil {
		cp.Pid = float64(cmd.Process.Pid)
	}
	// Run process I/O off the JS thread and deliver chunks/close back onto the event loop.
	type spawnOut struct {
		stdout []byte
		stderr []byte
		code   float64
	}
	p := rt.Async(func() (spawnOut, error) {
		outBytes, _ := io.ReadAll(stdoutPipe)
		errBytes, _ := io.ReadAll(stderrPipe)
		waitErr := cmd.Wait()
		code := 0.0
		if waitErr != nil {
			if ee, ok := waitErr.(*exec.ExitError); ok {
				code = float64(ee.ExitCode())
			} else {
				code = -1
			}
		}
		return spawnOut{stdout: outBytes, stderr: errBytes, code: code}, nil
	})
	rt.Then(p, func(res spawnOut) rt.Void {
		if len(res.stdout) > 0 {
			cp.Stdout.Emit("data", rt.BytesFromSlice(res.stdout, true))
		}
		if len(res.stderr) > 0 {
			cp.Stderr.Emit("data", rt.BytesFromSlice(res.stderr, true))
		}
		cp.Emit("close", res.code)
		return rt.Void{}
	})
	return cp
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
