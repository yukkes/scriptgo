// Package v8 implements Node.js node:v8 (getHeapStatistics, setFlagsFromString, GCProfiler).
package v8

import (
	"runtime"
	"time"

	"scriptgo/rt"
)

// SetFlagsFromString is v8.setFlagsFromString(flags). Go's runtime always
// exposes runtime.GC(), so flags such as "--expose-gc" are accepted as no-ops.
func SetFlagsFromString(_ string) {}

// GetHeapStatistics is v8.getHeapStatistics() backed by Go runtime.MemStats.
func GetHeapStatistics() rt.Value {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return rt.NewObject(
		"total_heap_size", float64(ms.HeapSys),
		"total_heap_size_executable", 0.0,
		"total_physical_size", float64(ms.HeapInuse),
		"total_available_size", float64(ms.HeapIdle),
		"used_heap_size", float64(ms.HeapAlloc),
		"heap_size_limit", float64(ms.HeapSys),
		"malloced_memory", float64(ms.Mallocs),
		"peak_malloced_memory", float64(ms.HeapAlloc),
		"does_zap_garbage", 0.0,
		"number_of_native_contexts", 1.0,
		"number_of_detached_contexts", 0.0,
		"total_global_handles_size", 0.0,
		"used_global_handles_size", 0.0,
		"external_memory", 0.0,
	)
}

// GCProfiler implements Node.js v8.GCProfiler using Go's runtime.MemStats
// TotalAlloc and HeapAlloc counters so (after - before + freed) equals total
// bytes allocated during the profiled window.
type GCProfiler struct {
	startTime  time.Time
	startHeap  uint64
	startTotal uint64
	running    bool
}

func NewGCProfiler() *GCProfiler {
	return &GCProfiler{}
}

func (p *GCProfiler) Start() {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	p.startTime = time.Now()
	p.startHeap = ms.HeapAlloc
	p.startTotal = ms.TotalAlloc
	p.running = true
}

func (p *GCProfiler) Stop() rt.Value {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	endTime := time.Now()
	stats := rt.NewArray[rt.Value]()
	if p.running {
		p.running = false
		allocDelta := int64(ms.TotalAlloc - p.startTotal)
		heapDelta := int64(ms.HeapAlloc) - int64(p.startHeap)
		freed := allocDelta - heapDelta
		if freed > 0 {
			afterUsed := float64(ms.HeapAlloc)
			beforeUsed := afterUsed + float64(freed)
			stats.Push(rt.NewObject(
				"gcType", "MarkSweepCompact",
				"cost", float64(endTime.Sub(p.startTime).Microseconds()),
				"beforeGC", rt.NewObject(
					"heapStatistics", rt.NewObject(
						"heapSizeLimit", float64(ms.HeapSys),
						"totalHeapSize", float64(ms.HeapSys),
						"usedHeapSize", beforeUsed,
						"totalPhysicalSize", float64(ms.HeapInuse),
						"totalAvailableSize", float64(ms.HeapIdle),
					),
					"heapSpaceStatistics", rt.NewArray[rt.Value](),
				),
				"afterGC", rt.NewObject(
					"heapStatistics", rt.NewObject(
						"heapSizeLimit", float64(ms.HeapSys),
						"totalHeapSize", float64(ms.HeapSys),
						"usedHeapSize", afterUsed,
						"totalPhysicalSize", float64(ms.HeapInuse),
						"totalAvailableSize", float64(ms.HeapIdle),
					),
					"heapSpaceStatistics", rt.NewArray[rt.Value](),
				),
			))
		}
	}
	return rt.NewObject(
		"version", 1.0,
		"startTime", float64(p.startTime.UnixMilli()),
		"endTime", float64(endTime.UnixMilli()),
		"statistics", stats,
	)
}

func (p *GCProfiler) GetField(string) (rt.Value, bool) { return nil, false }
func (p *GCProfiler) SetField(string, rt.Value) bool   { return false }
func (p *GCProfiler) HasMethod(name string) bool       { return name == "start" || name == "stop" }
func (p *GCProfiler) CallMethod(name string, _ ...rt.Value) (rt.Value, bool) {
	switch name {
	case "start":
		p.Start()
		return rt.Undefined, true
	case "stop":
		return p.Stop(), true
	}
	return nil, false
}
