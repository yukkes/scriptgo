// Package process implements Node.js node:process.
package process

import (
	"io"
	"os"
	"runtime"
	"strings"
	"syscall"

	"scriptgo/rt"
)

// StreamWriter wraps stdout/stderr with Write and IsTTY.
type StreamWriter struct {
	w *os.File
}

func (s *StreamWriter) Write(chunk rt.Value) bool {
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

func (s *StreamWriter) IsTTY() bool {
	fi, err := s.w.Stat()
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeCharDevice != 0
}

var (
	Argv     *rt.Array[string]
	Env      *rt.Record[string]
	Pid      = float64(os.Getpid())
	Platform = platformName()
	Arch     = archName()
	Version  = "v24.0.0"
	Stdout   = &StreamWriter{w: os.Stdout}
	Stderr   = &StreamWriter{w: os.Stderr}
)

func init() {
	args := make([]string, 0, len(os.Args)+1)
	args = append(args, "scriptgo")
	args = append(args, os.Args...)
	Argv = rt.FromSlice(args)

	env := rt.NewRecord[string](nil, nil)
	for _, entry := range os.Environ() {
		if k, v, ok := strings.Cut(entry, "="); ok {
			env.Set(k, v)
		}
	}
	Env = env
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
