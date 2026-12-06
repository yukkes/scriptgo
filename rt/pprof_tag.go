//go:build scriptgo_pprof

package rt

import (
	"os"
	"runtime"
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

// SCRIPTGO_MEMPROFILE=<file> records the allocations of the run (written at
// exit; read with go tool pprof -sample_index=alloc_space).
func init() {
	path := os.Getenv("SCRIPTGO_MEMPROFILE")
	if path == "" {
		return
	}
	runtime.MemProfileRate = 64 << 10
	AtExit(func() {
		f, err := os.Create(path)
		if err != nil {
			return
		}
		_ = pprof.Lookup("allocs").WriteTo(f, 0)
		_ = f.Close()
	})
}
