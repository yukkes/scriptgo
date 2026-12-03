// Package process implements Node.js node:process.
package process

import (
	"os"
	"runtime"
	"strings"
	"syscall"

	"scriptgo/rt"
	nodeevents "scriptgo/rt/node/events"
)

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
	rt.LookupEnv = func(k string) (string, bool) {
		if v := Env.Get(k); v.Ok {
			return v.V, true
		}
		return "", false
	}
}

func On(event string, fn rt.Value) rt.Value   { emitter.On(event, fn); return rt.Undefined }
func Once(event string, fn rt.Value) rt.Value { emitter.Once(event, fn); return rt.Undefined }
func Off(event string, fn rt.Value) rt.Value  { emitter.Off(event, fn); return rt.Undefined }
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

// replaced is the value code put in place of the process object's method
// name (vi.spyOn(process, "exit")), which calls through process.exit(...)
// then reach: they are Go calls, not property reads.
func replaced(name string) (rt.Value, bool) {
	if self == nil {
		return nil, false
	}
	v := rt.GetProp(self, name)
	switch v.(type) {
	case func(...rt.Value), func() string, func(float64, ...rt.Value) bool:
		return nil, false
	}
	return v, !rt.IsNullish(v)
}

func Cwd() string {
	if f, ok := replaced("cwd"); ok {
		return rt.ToString(rt.CallDynamic(f))
	}
	d, err := os.Getwd()
	if err != nil {
		rt.Throw(rt.ErrorFromGo(err))
	}
	return d
}

func Chdir(dir string) { rt.Must0(os.Chdir(dir)) }

func Exit(code ...rt.Value) {
	if f, ok := replaced("exit"); ok {
		rt.CallDynamic(f, code...)
		return
	}
	c := exitCodeInt()
	if len(code) > 0 && !rt.IsNullish(code[0]) {
		c = int(rt.ToNumber(code[0]))
	}
	ExitCode = float64(c)
	rt.Exit(c)
}

// NextTick is process.nextTick(fn, ...args).
func NextTick(fn rt.Value, args ...rt.Value) {
	rt.QueueMicrotask(func() { rt.CallDynamic(fn, args...) })
}

func Kill(pid float64, sig ...rt.Value) bool {
	if f, ok := replaced("kill"); ok {
		args := make([]rt.Value, 0, 1+len(sig))
		args = append(args, pid)
		args = append(args, sig...)
		return rt.Truthy(rt.CallDynamic(f, args...))
	}
	p, err := os.FindProcess(int(pid))
	if err != nil {
		rt.Throw(rt.ErrorFromGo(err))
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
		rt.Throw(rt.ErrorFromGo(err))
	}
	return true
}

// Self returns a dynamic object view of the Node process object for code that
// references bare `process` as a value (e.g. `typeof process !== "undefined"`,
// `process.exitCode = 1`). It is one object, so properties set on it stay;
// exitCode reads and writes ExitCode.
func Self() rt.Value {
	if self == nil {
		self = rt.NewObject(
			"env", Env,
			"argv", Argv,
			"pid", Pid,
			"version", Version,
			"stdin", Stdin,
			"stdout", Stdout,
			"stderr", Stderr,
			"cwd", Cwd,
			"exit", Exit,
			"kill", Kill,
			"nextTick", NextTick,
			"on", On, "once", Once, "off", Off, "removeListener", RemoveListener, "emit", Emit, "listenerCount", ListenerCount,
			"getBuiltinModule", GetBuiltinModule, "versions", Versions,
		).DefineVar("exitCode", func() rt.Value { return ExitCode }, func(v rt.Value) { ExitCode = v }).
			// Code reads these variables directly; tests redefine them
			// (Object.defineProperty(process, "platform", ...)).
			DefineVar("platform", func() rt.Value { return Platform }, func(v rt.Value) { Platform = rt.ToString(v) }).
			DefineVar("arch", func() rt.Value { return Arch }, func(v rt.Value) { Arch = rt.ToString(v) }).
			DefineVar("execPath", func() rt.Value { return ExecPath }, func(v rt.Value) { ExecPath = rt.ToString(v) })
	}
	return self
}

var self *rt.Object

// Environ is process.env as "KEY=value" strings: the environment a child
// process inherits (writes to process.env do not reach the Go process's).
func Environ() []string {
	keys := Env.Keys()
	out := make([]string, 0, len(keys.Items))
	for _, k := range keys.Items {
		if v := Env.Get(k); v.Ok {
			out = append(out, k+"="+v.V)
		}
	}
	return out
}

// Stream is process.stdin, stdout or stderr read through the process object,
// so a getter a test put there (vi.spyOn(process, "stdin", "get")) answers.
func Stream(name string) rt.Value {
	if self != nil {
		if v := rt.GetProp(self, name); !rt.IsNullish(v) {
			return v
		}
	}
	switch name {
	case "stdin":
		return Stdin
	case "stdout":
		return Stdout
	}
	return Stderr
}
