// Package perfhooks implements Node.js node:perf_hooks.
package perfhooks

import (
	"time"

	"scriptgo/rt"
)

var startTime = time.Now()

type performanceObj struct{}

// Performance is the node:perf_hooks performance export.
var Performance = &performanceObj{}

func (*performanceObj) Now() float64 {
	return float64(time.Since(startTime).Nanoseconds()) / 1e6
}

func (p *performanceObj) GetField(name string) (rt.Value, bool) {
	if name == "now" {
		return func(...rt.Value) rt.Value { return p.Now() }, true
	}
	return nil, false
}
func (*performanceObj) SetField(string, rt.Value) bool { return false }
func (*performanceObj) HasMethod(name string) bool     { return name == "now" }
func (p *performanceObj) CallMethod(name string, _ ...rt.Value) (rt.Value, bool) {
	if name == "now" {
		return p.Now(), true
	}
	return nil, false
}
