// Package os implements Node.js node:os.
package nodeos

import (
	"os"
	"runtime"

	"scriptgo/rt"
)

const EOL = "\n"

// Homedir is os.homedir(): $HOME (%USERPROFILE% on Windows) as
// process.env has it now, else the account's home directory.
func Homedir() string {
	key := "HOME"
	if runtime.GOOS == "windows" {
		key = "USERPROFILE"
	}
	if h, ok := rt.LookupEnv(key); ok && h != "" {
		return h
	}
	h, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return h
}

// Tmpdir is os.tmpdir(): $TMPDIR (TMP, TEMP) as process.env has it now,
// without a trailing slash, else /tmp.
func Tmpdir() string {
	for _, k := range []string{"TMPDIR", "TMP", "TEMP"} {
		if d, ok := rt.LookupEnv(k); ok && d != "" {
			if len(d) > 1 && (d[len(d)-1] == '/' || d[len(d)-1] == '\\') {
				d = d[:len(d)-1]
			}
			return d
		}
	}
	if runtime.GOOS == "windows" {
		return os.TempDir()
	}
	return "/tmp"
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

// Release is os.release(): the kernel release.
func Release() string { return kernelRelease() }

// Version is os.version(): the kernel version string.
func Version() string { return kernelVersion() }

// ConstantsT is os.constants.
type ConstantsT struct {
	Signals *rt.Record[float64]
}

// Constants is os.constants.
var Constants = &ConstantsT{Signals: signalRecord()}

func (c *ConstantsT) GetField(name string) (rt.Value, bool) {
	if name == "signals" {
		return c.Signals, true
	}
	return nil, false
}
func (c *ConstantsT) SetField(string, rt.Value) bool { return false }

func signalRecord() *rt.Record[float64] {
	r := rt.NewRecord[float64](nil, nil)
	for _, s := range []struct {
		name string
		num  float64
	}{{"SIGHUP", 1}, {"SIGINT", 2}, {"SIGQUIT", 3}, {"SIGILL", 4}, {"SIGTRAP", 5}, {"SIGABRT", 6}, {"SIGBUS", 7},
		{"SIGFPE", 8}, {"SIGKILL", 9}, {"SIGUSR1", 10}, {"SIGSEGV", 11}, {"SIGUSR2", 12}, {"SIGPIPE", 13},
		{"SIGALRM", 14}, {"SIGTERM", 15}, {"SIGCHLD", 17}, {"SIGCONT", 18}, {"SIGSTOP", 19}, {"SIGTSTP", 20},
		{"SIGTTIN", 21}, {"SIGTTOU", 22}, {"SIGWINCH", 28}} {
		r.Set(s.name, s.num)
	}
	return r
}
