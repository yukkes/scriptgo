// Package process implements Node.js node:process.
package process

import (
	"io"
	"os"
	"runtime"
	"strings"
	"syscall"

	"scriptgo/rt"
	nodeevents "scriptgo/rt/node/events"
)

// StreamWriter wraps stdout/stderr with Write, Fd, Columns, Rows, IsTTY, and EventEmitter.
type StreamWriter struct {
	*nodeevents.EventEmitter
	w       *os.File
	Fd      float64
	Columns float64
	Rows    float64
	IsTTY   bool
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
	}
}

func (s *StreamWriter) Write(chunk rt.Value, _ ...rt.Value) bool {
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

func (s *StreamReader) SetRawMode(_ bool) *StreamReader      { return s }
func (s *StreamReader) SetEncoding(_ string) *StreamReader   { return s }
func (s *StreamReader) Resume() *StreamReader                { return s }
func (s *StreamReader) Pause() *StreamReader                 { return s }
func (s *StreamReader) Ref() *StreamReader                   { return s }
func (s *StreamReader) Unref() *StreamReader                 { return s }

var (
	emitter  = nodeevents.NewEventEmitter()
	Argv     *rt.Array[string]
	Env      *rt.Record[rt.Opt[string]]
	Pid      = float64(os.Getpid())
	Platform = platformName()
	Arch     = archName()
	Version  = "v24.0.0"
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

func On(event string, fn rt.Value) rt.Value             { emitter.On(event, fn); return rt.Undefined }
func Once(event string, fn rt.Value) rt.Value           { emitter.Once(event, fn); return rt.Undefined }
func Off(event string, fn rt.Value) rt.Value            { emitter.Off(event, fn); return rt.Undefined }
func RemoveListener(event string, fn rt.Value) rt.Value { emitter.RemoveListener(event, fn); return rt.Undefined }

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
		rt.Throw(rt.NewError(err.Error()))
	}
	return d
}

func Chdir(dir string) { rt.Must0(os.Chdir(dir)) }

func Exit(code ...float64) {
	c := 0
	if len(code) > 0 {
		c = int(code[0])
	}
	os.Exit(c)
}

func NextTick(fn func()) { rt.QueueMicrotask(fn) }

func Kill(pid float64, sig ...rt.Value) bool {
	p, err := os.FindProcess(int(pid))
	if err != nil {
		rt.Throw(rt.NewError(err.Error()))
	}
	s := syscall.SIGTERM
	if len(sig) > 0 && !rt.IsNullish(sig[0]) {
		switch x := sig[0].(type) {
		case float64:
			s = syscall.Signal(int(x))
		case string:
			switch x {
			case "SIGWINCH":
				s = syscall.SIGWINCH
			case "SIGINT":
				s = syscall.SIGINT
			case "SIGKILL":
				s = syscall.SIGKILL
			case "SIGHUP":
				s = syscall.SIGHUP
			case "SIGUSR1":
				s = syscall.SIGUSR1
			case "SIGUSR2":
				s = syscall.SIGUSR2
			case "SIGTERM":
				s = syscall.SIGTERM
			}
		}
	}
	if err := p.Signal(s); err != nil {
		rt.Throw(rt.NewError(err.Error()))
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
