//go:build scriptgo_pprof

package rt

import (
	"os"
	"runtime/pprof"
)

// Built with -tags scriptgo_pprof, SCRIPTGO_CPUPROFILE=<file> records a CPU
// profile of the whole run (written at exit).
func init() {
	path := os.Getenv("SCRIPTGO_CPUPROFILE")
	if path == "" {
		return
	}
	f, err := os.Create(path)
	if err != nil {
		return
	}
	if pprof.StartCPUProfile(f) != nil {
		return
	}
	AtExit(func() {
		pprof.StopCPUProfile()
		_ = f.Close()
	})
}
