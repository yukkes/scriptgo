// Package childprocess implements Node.js node:child_process.
package childprocess

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"

	"scriptgo/rt"
	nodeevents "scriptgo/rt/node/events"
	nodestream "scriptgo/rt/node/stream"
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
	if env := rt.GetProp(opts[0], "env"); !rt.IsNullish(env) {
		cmd.Env = envList(env)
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
		rt.ThrowGo(err)
	}
	if enc != "" {
		return rt.BytesFromSlice(out, true).ToString(enc)
	}
	return rt.BytesFromSlice(out, true)
}

// ChildProcess represents a spawned child process returned by spawn().
type ChildProcess struct {
	*nodeevents.EventEmitter
	Stdin      *nodestream.Writable
	Stdout     *nodestream.Readable
	Stderr     *nodestream.Readable
	cmd        *exec.Cmd
	h          *rt.Handle
	Pid        rt.Opt[float64]
	ExitCode   rt.Opt[float64]
	SignalCode rt.Opt[string]
	Killed     bool
	detached   bool
}

func (c *ChildProcess) Kill(sig ...rt.Value) bool {
	if c.cmd == nil || c.cmd.Process == nil || c.ExitCode.Ok || c.SignalCode.Ok {
		return false
	}
	name := "SIGTERM"
	if len(sig) > 0 && !rt.IsNullish(sig[0]) {
		if n, ok := sig[0].(float64); ok {
			name = signalName(int(n))
		} else {
			name = rt.ToString(sig[0])
		}
	}
	if err := sendSignal(c.cmd.Process, name); err != nil {
		return false
	}
	c.Killed = true
	return true
}

func (c *ChildProcess) Unref() *ChildProcess {
	if c.h != nil {
		c.h.Unref()
	}
	return c
}

func (c *ChildProcess) Ref() *ChildProcess {
	if c.h != nil {
		c.h.Ref()
	}
	return c
}

func (c *ChildProcess) On(event string, fn rt.Value) *ChildProcess {
	c.EventEmitter.On(event, fn)
	return c
}

func (c *ChildProcess) Once(event string, fn rt.Value) *ChildProcess {
	c.EventEmitter.Once(event, fn)
	return c
}

// stdioModes reads options.stdio into modes for stdin, stdout and stderr.
func stdioModes(opts ...rt.Value) [3]string {
	modes := [3]string{"pipe", "pipe", "pipe"}
	if len(opts) == 0 || rt.IsNullish(opts[0]) {
		return modes
	}
	v := rt.GetProp(opts[0], "stdio")
	switch x := v.(type) {
	case string:
		modes = [3]string{x, x, x}
	case *rt.Array[string]:
		for i := 0; i < 3 && i < len(x.Items); i++ {
			modes[i] = x.Items[i]
		}
	case *rt.Array[rt.Value]:
		for i := 0; i < 3 && i < len(x.Items); i++ {
			if s, ok := x.Items[i].(string); ok {
				modes[i] = s
			} else if rt.IsNullish(x.Items[i]) {
				modes[i] = "pipe"
			} else {
				modes[i] = "inherit"
			}
		}
	}
	return modes
}

func Spawn(file string, args ...rt.Value) *ChildProcess {
	var argv []string
	var opts []rt.Value
	if len(args) > 0 {
		switch x := args[0].(type) {
		case *rt.Array[string]:
			argv = x.Items
			opts = args[1:]
		case *rt.Array[rt.Value]:
			for _, a := range x.Items {
				argv = append(argv, rt.ToString(a))
			}
			opts = args[1:]
		default:
			if rt.IsNullish(args[0]) && len(args) > 1 {
				opts = args[1:]
			} else {
				opts = args
			}
		}
	}
	shell := false
	if len(opts) > 0 && !rt.IsNullish(opts[0]) {
		if sh := rt.GetProp(opts[0], "shell"); !rt.IsNullish(sh) && sh != false {
			shell = true
		}
	}
	var cmd *exec.Cmd
	if shell {
		line := strings.Join(append([]string{file}, argv...), " ")
		cmd = exec.Command(shellPath(), shellFlag(), line)
	} else {
		cmd = exec.Command(file, argv...)
	}
	applyOpts(cmd, opts...)
	cp := &ChildProcess{
		EventEmitter: nodeevents.NewEventEmitter(),
		Stdout:       nodestream.NewPassThrough(),
		Stderr:       nodestream.NewPassThrough(),
		cmd:          cmd,
	}
	if len(opts) > 0 && !rt.IsNullish(opts[0]) && rt.Truthy(rt.GetProp(opts[0], "detached")) {
		cp.detached = true
		setDetached(cmd)
	}
	modes := stdioModes(opts...)
	var stdinPipe io.WriteCloser
	var outPipe, errPipe io.ReadCloser
	var err error
	switch modes[0] {
	case "inherit":
		cmd.Stdin = os.Stdin
	case "ignore":
	default:
		if cmd.Stdin == nil {
			stdinPipe, err = cmd.StdinPipe()
		}
	}
	switch modes[1] {
	case "inherit":
		cmd.Stdout = os.Stdout
	case "ignore":
	default:
		if err == nil {
			outPipe, err = cmd.StdoutPipe()
		}
	}
	switch modes[2] {
	case "inherit":
		cmd.Stderr = os.Stderr
	case "ignore":
	default:
		if err == nil {
			errPipe, err = cmd.StderrPipe()
		}
	}
	if stdinPipe != nil {
		cp.Stdin = nodestream.NewWritableSink(stdinPipe)
	} else {
		cp.Stdin = nodestream.NewPassThrough()
	}
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		e := rt.ErrorFromGo(err)
		if ee, ok := err.(*exec.Error); ok && ee.Err == exec.ErrNotFound {
			e = rt.NewError("spawn " + file + " ENOENT")
			e.Code = "ENOENT"
			e.SetField("errno", -2.0)
			e.SetField("syscall", "spawn "+file)
			e.SetField("path", file)
		}
		rt.QueueMicrotask(func() { cp.Emit("error", e) })
		return cp
	}
	cp.Pid = rt.Some(float64(cmd.Process.Pid))
	cp.h = rt.NewHandle()
	h := cp.h
	var wg sync.WaitGroup
	pump := func(r io.Reader, dst *nodestream.PassThrough) {
		defer wg.Done()
		buf := make([]byte, 32*1024)
		for {
			n, rerr := r.Read(buf)
			if n > 0 {
				data := append([]byte(nil), buf[:n]...)
				h.Post(func() { dst.Push(data) })
			}
			if rerr != nil {
				return
			}
		}
	}
	if outPipe != nil {
		wg.Add(1)
		go pump(outPipe, cp.Stdout)
	}
	if errPipe != nil {
		wg.Add(1)
		go pump(errPipe, cp.Stderr)
	}
	go func() {
		wg.Wait()
		waitErr := cmd.Wait()
		code, sig := exitStatus(cmd, waitErr)
		h.Post(func() {
			if outPipe != nil {
				cp.Stdout.EndReadable()
			}
			if errPipe != nil {
				cp.Stderr.EndReadable()
			}
			var codeV, sigV rt.Value = rt.Null, rt.Null
			if sig != "" {
				cp.SignalCode = rt.Some(sig)
				sigV = sig
			} else {
				cp.ExitCode = rt.Some(code)
				codeV = code
			}
			cp.Emit("exit", codeV, sigV)
			cp.Emit("close", codeV, sigV)
			h.Close()
		})
	}()
	if signal := abortSignal(opts...); signal != nil {
		signal.AddEventListener("abort", func() {
			if cp.Kill("SIGTERM") {
				e := rt.NewError("The operation was aborted")
				e.Name = "AbortError"
				e.Code = "ABORT_ERR"
				cp.Emit("error", e)
			}
		})
	}
	return cp
}

func abortSignal(opts ...rt.Value) *rt.AbortSignal {
	if len(opts) > 0 && !rt.IsNullish(opts[0]) {
		if sig, ok := rt.GetProp(opts[0], "signal").(*rt.AbortSignal); ok {
			return sig
		}
	}
	return nil
}

// ExecFile runs file and calls callback(error, stdout, stderr) when it exits.
func ExecFile(file string, args ...rt.Value) *ChildProcess {
	var argv []rt.Value
	var opts []rt.Value
	var cb rt.Value = rt.Undefined
	for i, a := range args {
		switch {
		case rt.TypeOf(a) == "function":
			cb = a
		case i == 0 && isArray(a):
			argv = append(argv, a)
		case !rt.IsNullish(a):
			opts = append(opts, a)
		}
	}
	enc := "utf8"
	if len(opts) > 0 {
		if e := rt.GetProp(opts[0], "encoding"); !rt.IsNullish(e) {
			enc = rt.ToString(e)
		}
	}
	spawnArgs := append(argv, opts...)
	if len(argv) == 0 {
		spawnArgs = append([]rt.Value{rt.NewArray[string]()}, opts...)
	}
	cp := Spawn(file, spawnArgs...)
	var outBuf, errBuf []byte
	cp.Stdout.EventEmitter.On("data", rt.Value(func(chunk rt.Value) { outBuf = append(outBuf, chunkBytes(chunk)...) }))
	cp.Stderr.EventEmitter.On("data", rt.Value(func(chunk rt.Value) { errBuf = append(errBuf, chunkBytes(chunk)...) }))
	done := false
	finish := func(errV rt.Value) {
		if done || rt.IsUndefined(cb) {
			return
		}
		done = true
		var so, se rt.Value
		if enc == "buffer" {
			so, se = rt.BytesFromSlice(outBuf, true), rt.BytesFromSlice(errBuf, true)
		} else {
			so, se = string(outBuf), string(errBuf)
		}
		rt.CallDynamic(cb, errV, so, se)
	}
	cp.EventEmitter.On("error", rt.Value(func(e rt.Value) { finish(e) }))
	cp.EventEmitter.On("close", rt.Value(func(code, sig rt.Value) {
		if rt.IsNullish(sig) && rt.ToNumber(code) == 0 {
			finish(rt.Null)
			return
		}
		e := rt.NewError("Command failed: " + file + "\n" + string(errBuf))
		e.Code = code
		e.SetField("killed", cp.Killed)
		e.SetField("signal", sig)
		finish(e)
	}))
	return cp
}

// Exec runs command through the shell like child_process.exec.
func Exec(command string, args ...rt.Value) *ChildProcess {
	return ExecFile(shellPath(), append([]rt.Value{rt.NewArray(shellFlag(), command)}, args...)...)
}

func isArray(v rt.Value) bool {
	switch v.(type) {
	case *rt.Array[string], *rt.Array[rt.Value]:
		return true
	}
	return false
}

func chunkBytes(chunk rt.Value) []byte {
	switch x := chunk.(type) {
	case string:
		return []byte(x)
	case *rt.Bytes:
		return x.Data
	}
	return []byte(rt.ToString(chunk))
}

func ExecFileSync(file string, args *rt.Array[string], opts ...rt.Value) rt.Value {
	cmd := exec.CommandContext(signalContext(opts...), file, extractArgs(args)...)
	enc := applyOpts(cmd, opts...)
	out, err := cmd.Output()
	if err != nil {
		rt.ThrowGo(err)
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
			errVal = rt.ErrorFromGo(err)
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

// envList converts an env object (record or plain object) into KEY=VALUE pairs,
// skipping undefined values as Node does.
func envList(env rt.Value) []string {
	var out []string
	for _, k := range rt.ObjectKeys(env).Items {
		v := rt.GetProp(env, k)
		if rt.IsNullish(v) {
			continue
		}
		out = append(out, k+"="+rt.ToString(v))
	}
	return out
}
