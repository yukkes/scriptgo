// Package perfhooks implements Node.js node:perf_hooks.
package perfhooks

import "time"

var startTime = time.Now()

type performanceObj struct{}

// Performance is the node:perf_hooks performance export.
var Performance = &performanceObj{}

func (*performanceObj) Now() float64 {
	return float64(time.Since(startTime).Nanoseconds()) / 1e6
}
