// Package process implements Node.js node:process.
package process

import (
	"io"
	"os"
	"runtime"
	"strings"
	"syscall"
	"time"

	"scriptgo/rt"
	nodeevents "scriptgo/rt/node/events"
)

// StreamWriter wraps stdout/stderr with Write, Fd, Columns, Rows, IsTTY, and EventEmitter.
type StreamWriter struct {
	*nodeevents.EventEmitter
	w              *os.File
	override       rt.Value
	Fd             float64
	Columns        float64
	Rows           float64
	IsTTY          bool
	WritableLength float64
	Writable       bool
	Destroyed      bool
}

func (s *StreamWriter) GetField(name string) (rt.Value, bool) {
	switch name {
	case "write":
		if s.override != nil {
			return s.override, true
		}
		return rt.Value(func(args ...rt.Value) rt.Value {
			if len(args) == 0 {
				return s.rawWrite(rt.Undefined)
			}
			return s.rawWrite(args[0], args[1:]...)
		}), true
	case "fd":
		return s.Fd, true
	case "columns":
		return s.Columns, true
	case "rows":
		return s.Rows, true
	case "isTTY":
		return s.IsTTY, true
	case "writableLength":
		return s.WritableLength, true
	case "writable":
		return s.Writable, true
	case "destroyed":
		return s.Destroyed, true
	}
	return nil, false
}

func (s *StreamWriter) SetField(name string, v rt.Value) bool {
	switch name {
	case "write":
		s.override = v
		return true
	case "columns":
		s.Columns = rt.ToNumber(v)
		return true
	case "rows":
		s.Rows = rt.ToNumber(v)
		return true
	}
	return false
}

func newStreamWriter(f *os.File) *StreamWriter {
	isTTY := false
	if fi, err := f.Stat(); err == nil {
		isTTY = fi.Mode()&os.ModeCharDevice != 0
	}
	return &StreamWriter{
		EventEmitter: nodeevents.NewEventEmitter(),
		w:            f,
		Fd:           float64(f.Fd()),
		Columns:      80,
		Rows:         24,
		IsTTY:        isTTY,
		Writable:     true,
	}
}

// Write is stream.write. Code may replace it (process.stdout.write = fn), as
// output guards do; the replacement then receives every write.
func (s *StreamWriter) Write(chunk rt.Value, args ...rt.Value) bool {
	if s.override != nil {
		return rt.Truthy(rt.CallDynamic(s.override, append([]rt.Value{chunk}, args...)...))
	}
	return s.rawWrite(chunk, args...)
}

func (s *StreamWriter) rawWrite(chunk rt.Value, args ...rt.Value) bool {
	var cb rt.Value
	for _, a := range args {
		if rt.TypeOf(a) == "function" {
			cb = a
		}
	}
	defer func() {
		if cb != nil {
			rt.QueueMicrotask(func() { rt.CallDynamic(cb, rt.Null) })
		}
	}()
	switch x := chunk.(type) {
	case string:
		_, _ = io.WriteString(s.w, x)
	case *rt.Bytes:
		_, _ = s.w.Write(x.Data)
	default:
		_, _ = io.WriteString(s.w, rt.ToString(chunk))
	}
	return true
}

// StreamReader wraps stdin with EventEmitter and TTY methods.
type StreamReader struct {
	*nodeevents.EventEmitter
	r     *os.File
	Fd    float64
	IsTTY bool
	IsRaw bool
}

func newStreamReader(f *os.File) *StreamReader {
	isTTY := false
	if fi, err := f.Stat(); err == nil {
		isTTY = fi.Mode()&os.ModeCharDevice != 0
	}
	return &StreamReader{
		EventEmitter: nodeevents.NewEventEmitter(),
		r:            f,
		Fd:           float64(f.Fd()),
		IsTTY:        isTTY,
	}
}

func (s *StreamReader) SetRawMode(_ bool) *StreamReader    { return s }
func (s *StreamReader) SetEncoding(_ string) *StreamReader { return s }
func (s *StreamReader) Resume() *StreamReader              { return s }
func (s *StreamReader) Pause() *StreamReader               { return s }
func (s *StreamReader) Ref() *StreamReader                 { return s }
func (s *StreamReader) Unref() *StreamReader               { return s }

var (
	emitter  = nodeevents.NewEventEmitter()
	Argv     *rt.Array[string]
	Env      *rt.Record[rt.Opt[string]]
	Pid      = float64(os.Getpid())
	Platform = platformName()
	Arch     = archName()
	Version  = "v24.0.0"
	Versions = rt.NewObject("node", "24.0.0")
	ExecPath = execPath()
	Stdin    = newStreamReader(os.Stdin)
	Stdout   = newStreamWriter(os.Stdout)
	Stderr   = newStreamWriter(os.Stderr)
)

func execPath() string {
	p, _ := os.Executable()
	return p
}

func init() {
	args := make([]string, 0, len(os.Args)+1)
	args = append(args, "scriptgo")
	args = append(args, os.Args...)
	Argv = rt.FromSlice(args)

	env := rt.NewRecord[rt.Opt[string]](nil, nil)
	for _, entry := range os.Environ() {
		if k, v, ok := strings.Cut(entry, "="); ok {
			env.Set(k, rt.Some(v))
		}
	}
	Env = env
}

func On(event string, fn rt.Value) rt.Value {
	emitter.On(event, fn)
	watchSignal(event)
	return rt.Undefined
}
func Once(event string, fn rt.Value) rt.Value {
	emitter.Once(event, fn)
	watchSignal(event)
	return rt.Undefined
}
func Off(event string, fn rt.Value) rt.Value { emitter.Off(event, fn); return rt.Undefined }
func RemoveListener(event string, fn rt.Value) rt.Value {
	emitter.RemoveListener(event, fn)
	return rt.Undefined
}

func platformName() string {
	if runtime.GOOS == "windows" {
		return "win32"
	}
	return runtime.GOOS
}

func archName() string {
	switch runtime.GOARCH {
	case "amd64":
		return "x64"
	case "386":
		return "ia32"
	default:
		return runtime.GOARCH
	}
}

func Cwd() string {
	d, err := os.Getwd()
	if err != nil {
		rt.ThrowGo(err)
	}
	return d
}

func Chdir(dir string) { rt.Must0(os.Chdir(dir)) }

// ExitCode is process.exitCode, used when the process exits naturally.
var ExitCode rt.Value = rt.Undefined

var exiting bool

// Exit is process.exit: it emits "exit" and terminates. It never returns; the
// result type only lets `return process.exit()` compile.
func Exit(code ...rt.Value) rt.Value {
	if len(code) > 0 && !rt.IsNullish(code[0]) {
		ExitCode = code[0]
	}
	c := currentExitCode()
	if !exiting {
		exiting = true
		emitter.Emit("exit", float64(c))
	}
	os.Exit(c)
	return rt.Undefined
}

func currentExitCode() int {
	if rt.IsNullish(ExitCode) {
		return 0
	}
	return int(rt.ToNumber(ExitCode))
}

func init() {
	rt.ExitHook = func() int {
		if !exiting {
			exiting = true
			emitter.Emit("beforeExit", float64(currentExitCode()))
			emitter.Emit("exit", float64(currentExitCode()))
		}
		return currentExitCode()
	}
}

// NextTick is process.nextTick(fn, ...args).
func NextTick(fn rt.Value, args ...rt.Value) {
	rt.QueueMicrotask(func() { rt.CallDynamic(fn, args...) })
}

func Kill(pid float64, sig ...rt.Value) bool {
	p, err := os.FindProcess(int(pid))
	if err != nil {
		rt.ThrowGo(err)
	}
	var s os.Signal = syscall.SIGTERM
	if len(sig) > 0 && !rt.IsNullish(sig[0]) {
		switch x := sig[0].(type) {
		case float64:
			if x == 0 {
				// Signal 0 only checks that the process exists.
				return p.Signal(syscall.Signal(0)) == nil
			}
			s = syscall.Signal(int(x))
		case string:
			if named, ok := signalNames[x]; ok && named != nil {
				s = named
			} else if x == "SIGKILL" {
				s = os.Kill
			}
		}
	}
	if err := p.Signal(s); err != nil {
		rt.ThrowGo(err)
	}
	return true
}

// Self returns a dynamic object view of the Node process object for code that
// references bare `process` as a value (e.g. `typeof process !== "undefined"`).
func Self() rt.Value {
	return rt.NewObject(
		"env", Env,
		"argv", Argv,
		"pid", Pid,
		"platform", Platform,
		"arch", Arch,
		"version", Version,
		"execPath", ExecPath,
		"stdin", Stdin,
		"stdout", Stdout,
		"stderr", Stderr,
		"cwd", Cwd,
		"exit", Exit,
		"nextTick", NextTick,
	)
}

func PrependListener(event string, fn rt.Value) rt.Value {
	emitter.PrependListener(event, fn)
	watchSignal(event)
	return rt.Undefined
}

func Emit(event string, args ...rt.Value) bool { return emitter.Emit(event, args...) }

func ListenerCount(event string) float64 { return emitter.ListenerCount(event) }

func Listeners(event string) *rt.Array[rt.Value] { return emitter.Listeners(event) }

// Features is process.features.
var Features = rt.NewObject("inspector", false, "ipv6", true, "tls", true, "typescript", false, "sea", false)

// Report is process.report; getReport() returns a minimal report object.
var Report = rt.NewObject("getReport", func(...rt.Value) rt.Value {
	return rt.NewObject(
		"header", rt.NewObject("glibcVersionRuntime", rt.Undefined, "osName", runtime.GOOS, "arch", archName()),
		"sharedObjects", rt.NewArray[rt.Value](),
	)
})

// GetBuiltinModule is process.getBuiltinModule; scriptgo binaries expose no
// runtime module objects, so every lookup reports a missing module.
func GetBuiltinModule(string) rt.Value { return rt.Undefined }

func Uptime() float64 { return time.Since(startTime).Seconds() }

var startTime = time.Now()

func Hrtime(prev ...rt.Value) *rt.Array[float64] {
	ns := time.Since(startTime).Nanoseconds() + startTime.UnixNano()
	return rt.NewArray(float64(ns/1e9), float64(ns%1e9))
}

func MemoryUsage() rt.Value {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return rt.NewObject("rss", float64(m.Sys), "heapTotal", float64(m.HeapSys), "heapUsed", float64(m.HeapAlloc), "external", 0.0, "arrayBuffers", 0.0)
}

func Umask(...rt.Value) float64 { return 0o022 }

func Getuid() float64 { return float64(os.Getuid()) }
func Getgid() float64 { return float64(os.Getgid()) }
