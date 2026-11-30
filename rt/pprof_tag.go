//go:build scriptgo_pprof

package rt

import (
	"os"
	"runtime/pprof"
	"strconv"
	"time"
)

// With -tags scriptgo_pprof, SCRIPTGO_CPUPROFILE=file records a CPU profile
// for SCRIPTGO_CPUPROFILE_MS milliseconds (default 1000) from start-up.
func init() {
	path := os.Getenv("SCRIPTGO_CPUPROFILE")
	if path == "" {
		return
	}
	f, err := os.Create(path)
	if err != nil {
		return
	}
	ms, _ := strconv.Atoi(os.Getenv("SCRIPTGO_CPUPROFILE_MS"))
	if ms <= 0 {
		ms = 1000
	}
	_ = pprof.StartCPUProfile(f)
	go func() {
		time.Sleep(time.Duration(ms) * time.Millisecond)
		pprof.StopCPUProfile()
		f.Close()
	}()
}
