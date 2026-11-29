// Package goadapter demonstrates a thin Go binding adapter for an npm package,
// backed by Go's standard library (just as pi-scriptgo binds npm packages to
// PiG's Go libraries).
package goadapter

import (
	"path"

	"scriptgo/rt"
)

const VERSION = "1.0.0"

func Match(pattern, name string) bool {
	return rt.Must(path.Match(pattern, name))
}

func FilterMatch(pattern string, names *rt.Array[string]) *rt.Array[string] {
	var out []string
	for _, n := range rt.ToSlice(names) {
		if rt.Must(path.Match(pattern, n)) {
			out = append(out, n)
		}
	}
	return rt.FromSlice(out)
}

type Matcher struct {
	Pattern string
}

func NewMatcher(pattern string) *Matcher {
	return &Matcher{Pattern: pattern}
}

func (m *Matcher) Test(name string) bool {
	return rt.Must(path.Match(m.Pattern, name))
}
