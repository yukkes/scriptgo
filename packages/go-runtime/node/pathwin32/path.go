// Package pathwin32 implements the lexical Win32 path operations of Node's
// node:path API independently of the host's filesystem and working directory.
package pathwin32

import (
	"strings"

	"github.com/yukkes/scriptgo/packages/go-runtime/core"
)

type text = core.Text

const dot text = "\x00."

func unit(s text, i int) uint16 { return uint16(s[i])<<8 | uint16(s[i+1]) }
func separator(c uint16) bool   { return c == '/' || c == '\\' }

func drivePrefix(s text) int {
	if len(s) < 4 || unit(s, 2) != ':' {
		return 0
	}
	c := unit(s, 0) | 0x20
	if c >= 'a' && c <= 'z' {
		return 4
	}
	return 0
}

func IsAbsolute(s text) bool {
	if len(s) == 0 {
		return false
	}
	return separator(unit(s, 0)) ||
		(drivePrefix(s) != 0 && len(s) >= 6 && separator(unit(s, 4)))
}

// root returns the preserved prefix length for dirname; a full UNC share
// without further components is its own dirname.
func root(s text) int {
	if len(s) == 0 {
		return 0
	}
	if !separator(unit(s, 0)) {
		n := drivePrefix(s)
		if n != 0 && n < len(s) && separator(unit(s, n)) {
			return n + 2
		}
		return n
	}
	if len(s) < 4 || !separator(unit(s, 2)) {
		return 2
	}
	serverEnd := 4
	for serverEnd < len(s) && !separator(unit(s, serverEnd)) {
		serverEnd += 2
	}
	if serverEnd == 4 || serverEnd == len(s) {
		return 2
	}
	shareStart := serverEnd + 2
	for shareStart < len(s) && separator(unit(s, shareStart)) {
		shareStart += 2
	}
	if shareStart == len(s) {
		return 2
	}
	shareEnd := shareStart + 2
	for shareEnd < len(s) && !separator(unit(s, shareEnd)) {
		shareEnd += 2
	}
	if shareEnd == len(s) {
		return shareEnd
	}
	return shareEnd + 2
}

// component finds the final segment while ignoring trailing separators.
func component(s text, prefix int) (start, end int) {
	end = len(s)
	for end > prefix && separator(unit(s, end-2)) {
		end -= 2
	}
	start = end
	for start > prefix && !separator(unit(s, start-2)) {
		start -= 2
	}
	return start, end
}

func Dirname(s text) text {
	prefix := root(s)
	start, _ := component(s, prefix)
	if start > prefix {
		return s[:start-2]
	}
	if prefix != 0 {
		return s[:prefix]
	}
	return dot
}

// Basename preserves Node's whole-path versus final-component suffix rules,
// including a partial suffix match that can retain trailing separators.
func Basename(s, suffix text) text {
	start, end := component(s, drivePrefix(s))
	base := s[start:end]
	if len(suffix) == 0 || len(suffix) > len(s) {
		return base
	}
	if s == suffix {
		return ""
	}
	switch {
	case strings.HasSuffix(string(base), string(suffix)):
		if len(base) != len(suffix) {
			return base[:len(base)-len(suffix)]
		}
	case strings.HasSuffix(string(suffix), string(base)):
		return s[start:]
	}
	return base
}

func Extname(s text) text {
	start, end := component(s, drivePrefix(s))
	return partExtname(s[start:end])
}

func partExtname(base text) text {
	if base == dot+dot {
		return ""
	}
	for i := len(base) - 2; i > 0; i -= 2 {
		if unit(base, i) == '.' {
			return base[i:]
		}
	}
	return ""
}

// Parse preserves the Win32 device/UNC root and the original separators.
func Parse(s text) [5]text {
	prefix := root(s)
	start, end := component(s, prefix)
	rt := s[:prefix]
	dir := rt
	if start > prefix {
		dir = s[:start-2]
	}
	base := s[start:end]
	ext := partExtname(base)
	return [5]text{rt, dir, base, ext, base[:len(base)-len(ext)]}
}

// Format does not normalize its string fields or consult the host filesystem.
func Format(root, dir, base, name, ext text) text {
	return core.FormatPathFields(root, dir, base, name, ext, "\x00\\")
}
