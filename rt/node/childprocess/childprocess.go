// Package childprocess implements Node.js node:child_process.
package childprocess

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"scriptgo/rt"
	nodeevents "scriptgo/rt/node/events"
	nodeprocess "scriptgo/rt/node/process"
	nodestream "scriptgo/rt/node/stream"
)

// SpawnSyncResult is the return value of spawnSync.
type SpawnSyncResult struct {
	Pid    float64
	Status rt.Value
	Signal rt.Value
	Stdout rt.Value
	Stderr rt.Value
	Output rt.Value
	Error  rt.Value
}

func (r *SpawnSyncResult) GetField(name string) (rt.Value, bool) {
	switch name {
	case "pid":
		return r.Pid, true
	case "status":
		return r.Status, true
	case "signal":
		return r.Signal, true
	case "stdout":
		return r.Stdout, true
	case "stderr":
		return r.Stderr, true
	case "output":
		return r.Output, true
	case "error":
		return r.Error, true
	}
	return nil, false
}
func (r *SpawnSyncResult) SetField(string, rt.Value) bool { return false }

func extractArgs(args rt.Value) []string {
	switch a := args.(type) {
	case nil:
		return nil
	case *rt.Array[string]:
		if a == nil {
			return nil
		}
		return a.Items
	}
	if rt.IsNullish(args) {
		return nil
	}
	var out []string
	for _, v := range rt.IterValues(args) {
		out = append(out, rt.ToString(v))
	}
	return out
}

// splitArgs separates the optional args array from the options object in
// spawn(file, args?, options?) style calls.
func splitArgs(rest []rt.Value) ([]string, rt.Value) {
	if len(rest) == 0 {
		return nil, rt.Undefined
	}
	first := rest[0]
	if _, isArr := first.(*rt.Array[string]); isArr || isArrayLike(first) {
		if len(rest) > 1 {
			return extractArgs(first), rest[1]
		}
		return extractArgs(first), rt.Undefined
	}
	return nil, first
}

func isArrayLike(v rt.Value) bool {
	if rt.IsNullish(v) {
		return false
	}
	return rt.IsArray(v)
}

func prop(opts rt.Value, name string) rt.Value {
	if rt.IsNullish(opts) {
		return rt.Undefined
	}
	return rt.GetProp(opts, name)
}

// options are the spawn options the runtime honors.
type options struct {
	cwd      string
	env      []string
	shell    string
	detached bool
	encoding string
	input    []byte
	timeout  time.Duration
	killSig  syscall.Signal
	stdio    [3]string
	ctx      context.Context
}

func parseOptions(opts rt.Value) options {
	o := options{ctx: context.Background(), killSig: syscall.SIGTERM, stdio: [3]string{"pipe", "pipe", "pipe"}}
	if rt.IsNullish(opts) {
		return o
	}
	if cwd := prop(opts, "cwd"); !rt.IsNullish(cwd) {
		o.cwd = rt.ToString(cwd)
	}
	if env := prop(opts, "env"); !rt.IsNullish(env) {
		for _, k := range rt.ObjectKeys(env).Items {
			v := rt.GetProp(env, k)
			if rt.IsUndefined(v) {
				continue
			}
			o.env = append(o.env, k+"="+rt.ToString(v))
		}
		if o.env == nil {
			o.env = []string{}
		}
	}
	switch sh := prop(opts, "shell").(type) {
	case string:
		o.shell = sh
	case bool:
		if sh {
			o.shell = defaultShell()
		}
	}
	o.detached = rt.Truthy(prop(opts, "detached"))
	if enc := prop(opts, "encoding"); !rt.IsNullish(enc) && rt.ToString(enc) != "buffer" {
		o.encoding = rt.ToString(enc)
	}
	switch in := prop(opts, "input").(type) {
	case string:
		o.input = []byte(in)
	case *rt.Bytes:
		o.input = in.Data
	}
	if t := prop(opts, "timeout"); !rt.IsNullish(t) && rt.ToNumber(t) > 0 {
		o.timeout = time.Duration(rt.ToNumber(t) * float64(time.Millisecond))
	}
	if ks := prop(opts, "killSignal"); !rt.IsNullish(ks) {
		o.killSig = SignalOf(ks)
	}
	switch st := prop(opts, "stdio").(type) {
	case string:
		o.stdio = [3]string{st, st, st}
	default:
		if !rt.IsNullish(st) {
			for i, v := range rt.IterValues(st) {
				if i < 3 {
					if s, ok := v.(string); ok {
						o.stdio[i] = s
					} else if rt.IsNullish(v) {
						o.stdio[i] = "pipe"
					} else {
						o.stdio[i] = "inherit"
					}
				}
			}
		}
	}
	if sig, ok := prop(opts, "signal").(*rt.AbortSignal); ok && sig != nil {
		o.ctx = sig.Context()
	}
	return o
}

func defaultShell() string {
	if runtime.GOOS == "windows" {
		return "cmd.exe"
	}
	return "/bin/sh"
}

// command builds the exec.Cmd for file and args under o.
func (o options) command(file string, args []string) *exec.Cmd {
	var cmd *exec.Cmd
	if o.shell != "" {
		line := strings.Join(append([]string{file}, args...), " ")
		if runtime.GOOS == "windows" {
			cmd = exec.Command(o.shell, "/d", "/s", "/c", line)
		} else {
			cmd = exec.Command(o.shell, "-c", line)
		}
	} else {
		cmd = exec.Command(file, args...)
	}
	cmd.Dir = o.cwd
	// A child inherits process.env as it is now, and a bare command name is
	// found on that PATH (exec.Command looked on the Go process's).
	env := o.env
	if env == nil {
		env = nodeprocess.Environ()
	}
	cmd.Env = env
	if o.shell == "" && !strings.ContainsAny(file, `/\`) {
		if p, ok := lookPath(file, env); ok {
			cmd.Path, cmd.Err = p, nil
		}
	}
	setProcAttr(cmd, o.detached)
	return cmd
}

// SignalOf converts a Node signal (name or number) to a syscall.Signal.
func SignalOf(v rt.Value) syscall.Signal {
	if f, ok := v.(float64); ok {
		return syscall.Signal(int(f))
	}
	if rt.IsNullish(v) {
		return syscall.SIGTERM
	}
	if s, ok := signalNums[rt.ToString(v)]; ok {
		return s
	}
	return syscall.SIGTERM
}

var signalNums = map[string]syscall.Signal{
	"SIGHUP": syscall.SIGHUP, "SIGINT": syscall.SIGINT, "SIGQUIT": syscall.SIGQUIT, "SIGKILL": syscall.SIGKILL,
	"SIGTERM": syscall.SIGTERM, "SIGPIPE": syscall.SIGPIPE, "SIGALRM": syscall.SIGALRM, "SIGABRT": syscall.SIGABRT,
	"SIGUSR1": sigUSR1, "SIGUSR2": sigUSR2, "SIGWINCH": sigWINCH, "SIGCONT": sigCONT, "SIGSTOP": sigSTOP, "SIGTSTP": sigTSTP,
}

// SignalName is the Node name of a signal, e.g. "SIGTERM".
func SignalName(s syscall.Signal) string {
	for name, n := range signalNums {
		if n == s {
			return name
		}
	}
	return "SIG" + strings.ToUpper(s.String())
}

func decode(data []byte, enc string) rt.Value {
	if enc != "" {
		return rt.BytesFromSlice(data, true).ToString(enc)
	}
	return rt.BytesFromSlice(data, true)
}

// exitStatus extracts (code, signal) from a finished command's state.
func exitStatus(ps *os.ProcessState) (rt.Value, rt.Value) {
	if ps == nil {
		return rt.Null, rt.Null
	}
	if ws, ok := ps.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return rt.Null, SignalName(ws.Signal())
	}
	return float64(ps.ExitCode()), rt.Null
}

// ---- spawn -----------------------------------------------------------------

// ChildProcess represents a spawned child process returned by spawn().
type ChildProcess struct {
	*nodeevents.EventEmitter
	Stdin      *nodestream.Writable
	Stdout     *nodestream.Readable
	Stderr     *nodestream.Readable
	Pid        rt.Opt[float64]
	ExitCode   rt.Value
	SignalCode rt.Value
	Killed     bool
	cmd        *exec.Cmd
	detached   bool
	exited     bool
	referenced bool
}

// Kill sends a signal (default SIGTERM) to the child.
func (c *ChildProcess) Kill(sig ...rt.Value) bool {
	if c.cmd == nil || c.cmd.Process == nil || c.exited {
		return false
	}
	s := syscall.SIGTERM
	if len(sig) > 0 {
		s = SignalOf(sig[0])
	}
	if err := c.cmd.Process.Signal(s); err != nil {
		return false
	}
	c.Killed = true
	return true
}

// Unref lets the parent exit while the child is still running.
func (c *ChildProcess) Unref() {
	if c.referenced {
		c.referenced = false
		rt.UnrefHandle()
	}
}

// Ref undoes Unref.
func (c *ChildProcess) Ref() {
	if !c.referenced && !c.exited {
		c.referenced = true
		rt.RefHandle()
	}
}

// The EventEmitter methods return the child so calls chain.
func (c *ChildProcess) On(event string, fn rt.Value) *ChildProcess {
	c.EventEmitter.On(event, fn)
	return c
}
func (c *ChildProcess) Once(event string, fn rt.Value) *ChildProcess {
	c.EventEmitter.Once(event, fn)
	return c
}
func (c *ChildProcess) Off(event string, fn rt.Value) *ChildProcess {
	c.EventEmitter.Off(event, fn)
	return c
}
func (c *ChildProcess) RemoveListener(event string, fn rt.Value) *ChildProcess {
	c.EventEmitter.RemoveListener(event, fn)
	return c
}

func (c *ChildProcess) GetField(name string) (rt.Value, bool) {
	switch name {
	case "stdin":
		return c.Stdin, true
	case "stdout":
		return c.Stdout, true
	case "stderr":
		return c.Stderr, true
	case "pid":
		return c.Pid.OptValue(), true
	case "exitCode":
		return c.ExitCode, true
	case "signalCode":
		return c.SignalCode, true
	case "killed":
		return c.Killed, true
	}
	return nil, false
}
func (c *ChildProcess) SetField(string, rt.Value) bool { return false }

// CallMethod is a call on the child as a dynamic value (proc.kill(...) when
// proc is typed loosely); the listener methods return the child, not its
// emitter.
func (c *ChildProcess) CallMethod(name string, args ...rt.Value) (rt.Value, bool) {
	switch name {
	case "kill":
		return c.Kill(args...), true
	case "ref":
		c.Ref()
		return rt.Undefined, true
	case "unref":
		c.Unref()
		return rt.Undefined, true
	}
	res, ok := c.EventEmitter.CallMethod(name, args...)
	if ok && res == rt.Value(c.EventEmitter) {
		res = c
	}
	return res, ok
}

func (c *ChildProcess) HasMethod(name string) bool {
	switch name {
	case "kill", "ref", "unref":
		return true
	}
	return c.EventEmitter.HasMethod(name)
}

// pump streams r into s as "data" events on the JS thread.
func pump(r io.ReadCloser, s *nodestream.Readable, wg *sync.WaitGroup) {
	defer wg.Done()
	defer r.Close()
	buf := make([]byte, 64*1024)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			postData(s, buf[:n])
		}
		if err != nil {
			postEnd(s)
			return
		}
	}
}

// postData delivers a chunk read from a child's output as a "data" event.
func postData(s *nodestream.Readable, b []byte) {
	chunk := append([]byte(nil), b...)
	rt.Post(func() {
		if s.Encoding != "" {
			s.Emit("data", rt.BytesFromSlice(chunk, true).ToString(s.Encoding))
		} else {
			s.Emit("data", rt.BytesFromSlice(chunk, true))
		}
	})
}

// postEnd ends a child's output stream ("end" then "close").
func postEnd(s *nodestream.Readable) {
	rt.Post(func() {
		s.Readable = false
		s.Emit("end")
		s.Emit("close")
	})
}

// pumpEach reads every pipe on its own goroutine: chunks from different
// pipes may be delivered in either order.
func pumpEach(files []*os.File, streams []*nodestream.Readable, wg *sync.WaitGroup) {
	for i, f := range files {
		wg.Add(1)
		go pump(f, streams[i], wg)
	}
}

// Spawn is child_process.spawn(file, args?, options?).
func Spawn(file string, rest ...rt.Value) *ChildProcess {
	args, opts := splitArgs(rest)
	o := parseOptions(opts)
	cmd := o.command(file, args)
	cp := &ChildProcess{
		EventEmitter: nodeevents.NewEventEmitter(),
		ExitCode:     rt.Null,
		SignalCode:   rt.Null,
		cmd:          cmd,
		detached:     o.detached,
	}
	// Output pipes are created here rather than with cmd.StdoutPipe, so Wait
	// does not close them before everything the child wrote has been read.
	var stdoutR, stderrR *os.File
	var childEnds []*os.File
	var stdinW io.WriteCloser
	var err error
	setup := func(i int, inherit *os.File) {
		switch o.stdio[i] {
		case "inherit":
			switch i {
			case 0:
				cmd.Stdin = inherit
			case 1:
				cmd.Stdout = inherit
			case 2:
				cmd.Stderr = inherit
			}
		case "ignore":
		default:
			switch i {
			case 0:
				stdinW, err = cmd.StdinPipe()
			case 1, 2:
				r, w, perr := os.Pipe()
				if perr != nil {
					err = perr
					break
				}
				childEnds = append(childEnds, w)
				if i == 1 {
					stdoutR, cmd.Stdout = r, w
				} else {
					stderrR, cmd.Stderr = r, w
				}
			}
		}
	}
	setup(0, os.Stdin)
	setup(1, os.Stdout)
	setup(2, os.Stderr)
	if stdinW != nil {
		cp.Stdin = nodestream.NewWritableSink(stdinW)
	}
	if stdoutR != nil {
		cp.Stdout = nodestream.NewPassThrough()
	}
	if stderrR != nil {
		cp.Stderr = nodestream.NewPassThrough()
	}
	if err == nil {
		err = cmd.Start()
	}
	for _, w := range childEnds {
		_ = w.Close()
	}
	if err != nil {
		for _, r := range []*os.File{stdoutR, stderrR} {
			if r != nil {
				_ = r.Close()
			}
		}
		jsErr := rt.ErrorFromGo(err)
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
			jsErr = rt.ErrorFromGo(&exec.Error{Name: file, Err: exec.ErrNotFound})
		}
		cp.exited = true
		rt.QueueMicrotask(func() {
			cp.Emit("error", jsErr)
			cp.Emit("close", rt.Value(float64(-2)), rt.Null)
		})
		return cp
	}
	cp.Pid = rt.Some(float64(cmd.Process.Pid))
	cp.referenced = true
	rt.RefHandle()
	rt.QueueMicrotask(func() {
		cp.Emit("spawn")
	})
	var wg sync.WaitGroup
	var files []*os.File
	var streams []*nodestream.Readable
	if stdoutR != nil {
		files, streams = append(files, stdoutR), append(streams, cp.Stdout)
	}
	if stderrR != nil {
		files, streams = append(files, stderrR), append(streams, cp.Stderr)
	}
	pumpAll(files, streams, &wg)
	// "close" once the child has exited and its output has ended, or its
	// output streams were destroyed (what a background process still
	// writes to them is then dropped, and does not keep the program alive).
	closed := false
	var exitCode, exitSig rt.Value
	closeOnce := func() {
		if closed {
			return
		}
		closed = true
		cp.Emit("close", exitCode, exitSig)
		if cp.referenced {
			cp.referenced = false
			rt.UnrefHandle()
		}
	}
	allDestroyed := func() bool {
		for _, st := range streams {
			if !st.Destroyed {
				return false
			}
		}
		return len(streams) > 0
	}
	for _, st := range streams {
		st.OnDestroy = func() {
			if cp.exited && allDestroyed() {
				closeOnce()
			}
		}
	}
	// Abort signal and timeout kill the child like Node does.
	done := make(chan struct{})
	go func() {
		var timeout <-chan time.Time
		if o.timeout > 0 {
			timeout = time.After(o.timeout)
		}
		select {
		case <-o.ctx.Done():
			rt.Post(func() {
				cp.Kill(rt.Value(float64(o.killSig)))
				cp.Emit("error", rt.NewError("The operation was aborted", rt.NewObject("cause", rt.Undefined)))
			})
		case <-timeout:
			rt.Post(func() { cp.Kill(rt.Value(float64(o.killSig))) })
		case <-done:
		}
	}()
	go func() {
		waitErr := cmd.Wait()
		close(done)
		code, sig := exitStatus(cmd.ProcessState)
		if cmd.ProcessState == nil && waitErr != nil {
			code = float64(-1)
		}
		// "exit" when the process ends; "close" once its output pipes have
		// ended too (a background process may hold them longer). What the
		// child wrote before ending is read first, as Node's event loop
		// usually delivers it: the pipes get a moment to drain.
		drained := make(chan struct{})
		go func() { wg.Wait(); close(drained) }()
		select {
		case <-drained:
		case <-time.After(50 * time.Millisecond):
		}
		rt.Post(func() {
			cp.exited = true
			cp.ExitCode, cp.SignalCode = code, sig
			exitCode, exitSig = code, sig
			cp.Emit("exit", code, sig)
			if allDestroyed() {
				closeOnce()
			}
		})
		<-drained
		rt.Post(closeOnce)
	}()
	return cp
}

// ---- synchronous variants -------------------------------------------------

func runSync(cmd *exec.Cmd, o options) (stdout, stderr []byte, ps *os.ProcessState, err error) {
	var outBuf, errBuf bytes.Buffer
	if o.stdio[1] == "inherit" {
		cmd.Stdout = os.Stdout
	} else {
		cmd.Stdout = &outBuf
	}
	if o.stdio[2] == "inherit" {
		cmd.Stderr = os.Stderr
	} else {
		cmd.Stderr = &errBuf
	}
	if o.input != nil {
		cmd.Stdin = bytes.NewReader(o.input)
	} else if o.stdio[0] == "inherit" {
		cmd.Stdin = os.Stdin
	}
	if err = cmd.Start(); err != nil {
		return nil, nil, nil, err
	}
	timer := (*time.Timer)(nil)
	if o.timeout > 0 {
		timer = time.AfterFunc(o.timeout, func() { _ = cmd.Process.Signal(o.killSig) })
	}
	err = cmd.Wait()
	if timer != nil {
		timer.Stop()
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		err = nil
	}
	return outBuf.Bytes(), errBuf.Bytes(), cmd.ProcessState, err
}

// SpawnSync is child_process.spawnSync(file, args?, options?).
func SpawnSync(file string, rest ...rt.Value) *SpawnSyncResult {
	args, opts := splitArgs(rest)
	o := parseOptions(opts)
	cmd := o.command(file, args)
	out, errOut, ps, err := runSync(cmd, o)
	res := &SpawnSyncResult{Status: rt.Null, Signal: rt.Null, Error: rt.Undefined}
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
			err = &exec.Error{Name: file, Err: exec.ErrNotFound}
		}
		res.Error = rt.ErrorFromGo(err)
	}
	if ps != nil {
		res.Pid = float64(ps.Pid())
		res.Status, res.Signal = exitStatus(ps)
	}
	res.Stdout, res.Stderr = decode(out, o.encoding), decode(errOut, o.encoding)
	res.Output = rt.NewArray[rt.Value](rt.Null, res.Stdout, res.Stderr)
	return res
}

// commandError is the error execSync/execFileSync throw for a failed child.
func commandError(file string, args []string, out, errOut []byte, ps *os.ProcessState, enc string) *rt.Error {
	code, sig := exitStatus(ps)
	msg := "Command failed: " + strings.Join(append([]string{file}, args...), " ")
	if len(errOut) > 0 {
		msg += "\n" + string(errOut)
	}
	e := rt.NewError(msg)
	e.SetField("status", code)
	e.SetField("signal", sig)
	e.SetField("stdout", decode(out, enc))
	e.SetField("stderr", decode(errOut, enc))
	return e
}

func failed(ps *os.ProcessState) bool {
	return ps == nil || !ps.Success()
}

// ExecFileSync is child_process.execFileSync(file, args?, options?).
func ExecFileSync(file string, rest ...rt.Value) rt.Value {
	args, opts := splitArgs(rest)
	o := parseOptions(opts)
	if o.stdio[2] == "pipe" && rt.IsNullish(prop(opts, "stdio")) {
		o.stdio[2] = "inherit"
	}
	out, errOut, ps, err := runSync(o.command(file, args), o)
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
			err = &exec.Error{Name: file, Err: exec.ErrNotFound}
		}
		rt.Throw(rt.ErrorFromGo(err))
	}
	if failed(ps) {
		rt.Throw(commandError(file, args, out, errOut, ps, o.encoding))
	}
	return decode(out, o.encoding)
}

// ExecSync is child_process.execSync(command, options?): the command runs in
// the shell.
func ExecSync(command string, opts ...rt.Value) rt.Value {
	var o options
	if len(opts) > 0 {
		o = parseOptions(opts[0])
	} else {
		o = parseOptions(rt.Undefined)
	}
	if o.shell == "" {
		o.shell = defaultShell()
	}
	if len(opts) == 0 || rt.IsNullish(prop(opts[0], "stdio")) {
		o.stdio[2] = "inherit"
	}
	out, errOut, ps, err := runSync(o.command(command, nil), o)
	if err != nil {
		rt.Throw(rt.ErrorFromGo(err))
	}
	if failed(ps) {
		rt.Throw(commandError(command, nil, out, errOut, ps, o.encoding))
	}
	return decode(out, o.encoding)
}

// ---- asynchronous buffered variants ------------------------------------------

type execResult struct {
	out, errOut []byte
	ps          *os.ProcessState
	err         error
}

func runAsync(file string, args []string, o options) *rt.Promise[execResult] {
	cmd := o.command(file, args)
	return rt.Async(func() (execResult, error) {
		ctx := o.ctx
		var outBuf, errBuf bytes.Buffer
		cmd.Stdout, cmd.Stderr = &outBuf, &errBuf
		if o.input != nil {
			cmd.Stdin = bytes.NewReader(o.input)
		}
		if err := cmd.Start(); err != nil {
			return execResult{err: err}, nil
		}
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		var timeout <-chan time.Time
		if o.timeout > 0 {
			timeout = time.After(o.timeout)
		}
		var err error
		select {
		case err = <-done:
		case <-ctx.Done():
			_ = cmd.Process.Signal(o.killSig)
			err = <-done
		case <-timeout:
			_ = cmd.Process.Signal(o.killSig)
			err = <-done
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			err = nil
		}
		return execResult{out: outBuf.Bytes(), errOut: errBuf.Bytes(), ps: cmd.ProcessState, err: err}, nil
	})
}

// ExecFile is child_process.execFile(file, args?, options?, callback?): the
// callback receives (error, stdout, stderr).
func ExecFile(file string, rest ...rt.Value) *ChildProcess {
	var callback rt.Value
	if n := len(rest); n > 0 && rt.TypeOf(rest[n-1]) == "function" {
		callback = rest[n-1]
		rest = rest[:n-1]
	}
	args, opts := splitArgs(rest)
	o := parseOptions(opts)
	if o.encoding == "" && (rt.IsNullish(opts) || rt.IsNullish(prop(opts, "encoding"))) {
		o.encoding = "utf8"
	}
	cp := &ChildProcess{EventEmitter: nodeevents.NewEventEmitter(), ExitCode: rt.Null, SignalCode: rt.Null}
	rt.ThenVoid(runAsync(file, args, o), func(r execResult) {
		cp.exited = true
		stdout, stderr := decode(r.out, o.encoding), decode(r.errOut, o.encoding)
		var errVal rt.Value = rt.Null
		if r.err != nil {
			errVal = rt.ErrorFromGo(r.err)
		} else if failed(r.ps) {
			e := commandError(file, args, r.out, r.errOut, r.ps, o.encoding)
			code, _ := exitStatus(r.ps)
			e.Code = code
			e.SetField("killed", cp.Killed)
			errVal = e
		}
		if r.ps != nil {
			cp.ExitCode, cp.SignalCode = exitStatus(r.ps)
		}
		if callback != nil {
			rt.CallDynamic(callback, errVal, stdout, stderr)
		}
		cp.Emit("exit", cp.ExitCode, cp.SignalCode)
		cp.Emit("close", cp.ExitCode, cp.SignalCode)
	})
	return cp
}

// ExecFileAsync runs a command off the JS thread (the promisified execFile),
// resolving to { stdout, stderr } or rejecting with the command error.
func ExecFileAsync(file string, rest ...rt.Value) *rt.Promise[*SpawnSyncResult] {
	args, opts := splitArgs(rest)
	o := parseOptions(opts)
	return rt.ThenPromise(runAsync(file, args, o), func(r execResult) *rt.Promise[*SpawnSyncResult] {
		if r.err != nil {
			return rt.PromiseReject[*SpawnSyncResult](rt.ErrorFromGo(r.err))
		}
		res := &SpawnSyncResult{Pid: 0, Signal: rt.Null, Error: rt.Undefined}
		res.Status, res.Signal = exitStatus(r.ps)
		res.Stdout, res.Stderr = decode(r.out, o.encoding), decode(r.errOut, o.encoding)
		if failed(r.ps) {
			return rt.PromiseReject[*SpawnSyncResult](commandError(file, args, r.out, r.errOut, r.ps, o.encoding))
		}
		return rt.PromiseResolve(res)
	})
}

// lookPath finds file on the PATH of env.
func lookPath(file string, env []string) (string, bool) {
	path := ""
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok && (k == "PATH" || runtime.GOOS == "windows" && strings.EqualFold(k, "PATH")) {
			path = v
		}
	}
	for _, dir := range filepath.SplitList(path) {
		if dir == "" {
			dir = "."
		}
		candidates := []string{filepath.Join(dir, file)}
		if runtime.GOOS == "windows" {
			for _, ext := range []string{".com", ".exe", ".bat", ".cmd"} {
				candidates = append(candidates, filepath.Join(dir, file+ext))
			}
		}
		for _, c := range candidates {
			if st, err := os.Stat(c); err == nil && !st.IsDir() && (runtime.GOOS == "windows" || st.Mode()&0o111 != 0) {
				return c, true
			}
		}
	}
	return "", false
}
