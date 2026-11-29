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
