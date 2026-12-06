package process

import (
	"os"
	"runtime"
	"time"

	"scriptgo/rt"
)

// ExitCode is process.exitCode: the status the process exits with when the
// event loop drains or process.exit() is called without a code.
var ExitCode rt.Value = rt.Undefined

// Versions is process.versions.
var Versions rt.Value = rt.NewObject("node", "24.0.0", "v8", "13.6.233.10", "uv", "1.51.0", "modules", "137")

// Features is process.features.
var Features rt.Value = rt.NewObject("inspector", false, "typescript", false)

// Report is process.report; diagnostic reports are not produced.
var Report rt.Value = rt.NewObject("getReport", func(...rt.Value) rt.Value { return rt.NewObject("header", rt.NewObject()) })

func exitCodeInt() int {
	if rt.IsNullish(ExitCode) {
		return 0
	}
	return int(rt.ToNumber(ExitCode))
}

func init() {
	rt.ExitCodeHook = exitCodeInt
	// 'exit' listeners run last thing before the process ends, however it ends.
	rt.AtExit(func() { emitter.Emit("exit", float64(exitCodeInt())) })
}

// PrependListener is process.prependListener; listeners run in registration
// order, which matches Node for the single-listener uses of the runtime.
func PrependListener(event string, fn rt.Value) rt.Value {
	emitter.On(event, fn)
	return rt.Undefined
}

// GetBuiltinModule is process.getBuiltinModule(id): the module object of a
// Node built-in the program links, else undefined.
func GetBuiltinModule(id string) rt.Value {
	if m, ok := rt.BuiltinModule(id); ok {
		return m
	}
	return rt.Undefined
}

// Emit is process.emit.
// ListenerCount is process.listenerCount(event).
func ListenerCount(event string) float64 { return emitter.ListenerCount(event) }

func Emit(event string, args ...rt.Value) bool { return emitter.Emit(event, args...) }

// Uptime is process.uptime().
func Uptime() float64 { return time.Since(startTime).Seconds() }

var startTime = time.Now()

// Getuid is process.getuid().
func Getuid() float64 { return float64(os.Getuid()) }

// ExecArgv is process.execArgv: the runtime's own options, which a compiled
// program has none of.
var ExecArgv = rt.NewArray[string]()

// MemoryUsage is process.memoryUsage(), from the Go runtime's statistics.
func MemoryUsage() rt.Value {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return rt.NewObject("rss", float64(m.Sys), "heapTotal", float64(m.HeapSys), "heapUsed", float64(m.HeapAlloc),
		"external", 0.0, "arrayBuffers", 0.0)
}
