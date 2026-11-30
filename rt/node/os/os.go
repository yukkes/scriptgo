// Package os implements Node.js node:os.
package nodeos

import (
	"os"
	"runtime"

	"scriptgo/rt"
)

const EOL = "\n"

func Homedir() string {
	h, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return h
}

func Tmpdir() string {
	return os.TempDir()
}

func Platform() string {
	if runtime.GOOS == "windows" {
		return "win32"
	}
	return runtime.GOOS
}

func Arch() string {
	switch runtime.GOARCH {
	case "amd64":
		return "x64"
	case "386":
		return "ia32"
	default:
		return runtime.GOARCH
	}
}

func Hostname() string {
	h, _ := os.Hostname()
	return h
}

func Cpus() *rt.Array[rt.Value] {
	n := runtime.NumCPU()
	out := make([]rt.Value, n)
	for i := range out {
		out[i] = rt.NewObject("model", "cpu", "speed", float64(0))
	}
	return rt.FromSlice(out)
}

// ConstantsNS is os.constants; Signals maps signal names to numbers.
type ConstantsNS struct {
	Signals *rt.Record[float64]
	Errno   *rt.Record[float64]
}

func (c *ConstantsNS) GetField(name string) (rt.Value, bool) {
	switch name {
	case "signals":
		return c.Signals, true
	case "errno":
		return c.Errno, true
	}
	return nil, false
}
func (c *ConstantsNS) SetField(string, rt.Value) bool { return false }

var Constants = &ConstantsNS{
	Signals: rt.NewRecord[float64](
		[]string{"SIGHUP", "SIGINT", "SIGQUIT", "SIGILL", "SIGTRAP", "SIGABRT", "SIGBUS", "SIGFPE", "SIGKILL", "SIGUSR1", "SIGSEGV", "SIGUSR2", "SIGPIPE", "SIGALRM", "SIGTERM", "SIGCHLD", "SIGCONT", "SIGSTOP", "SIGTSTP", "SIGTTIN", "SIGTTOU", "SIGWINCH"},
		[]float64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 17, 18, 19, 20, 21, 22, 28}),
	Errno: rt.NewRecord[float64](
		[]string{"ENOENT", "EEXIST", "EACCES", "EPERM", "ENOTDIR", "EISDIR", "ENOTEMPTY"},
		[]float64{2, 17, 13, 1, 20, 21, 39}),
}

func Release() string { return osRelease() }

func Version() string { return osVersion() }

func Type() string {
	switch runtime.GOOS {
	case "windows":
		return "Windows_NT"
	case "darwin":
		return "Darwin"
	case "linux":
		return "Linux"
	}
	return runtime.GOOS
}

func Userinfo(...rt.Value) rt.Value {
	name := os.Getenv("USER")
	if name == "" {
		name = os.Getenv("USERNAME")
	}
	return rt.NewObject("username", name, "homedir", Homedir(), "uid", float64(os.Getuid()), "gid", float64(os.Getgid()), "shell", os.Getenv("SHELL"))
}

func Totalmem() float64 { return totalMem() }

func Freemem() float64 { return 0 }

func Uptime() float64 { return 0 }

func Loadavg() *rt.Array[float64] { return rt.NewArray(0.0, 0.0, 0.0) }

func Endianness() string { return "LE" }
