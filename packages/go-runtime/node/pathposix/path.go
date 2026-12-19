// Package pathposix implements the lexical part of Node's POSIX path API.
// It does not resolve paths against the live filesystem or working directory.
package pathposix

import (
	"strings"

	"github.com/yukkes/scriptgo/packages/go-runtime/core"
)

type text = core.Text

const (
	slash  text = "\x00/"
	dot    text = "\x00."
	dotdot text = "\x00.\x00."
)

func unit(s text, i int) uint16 { return uint16(s[i])<<8 | uint16(s[i+1]) }

func IsAbsolute(s text) bool { return len(s) != 0 && unit(s, 0) == '/' }

func Dirname(s text) text {
	rooted := IsAbsolute(s)
	seenPart := false
	for i := len(s) - 2; i >= 2; i -= 2 {
		if unit(s, i) != '/' {
			seenPart = true
		} else if seenPart {
			// Node preserves "//" when dirname of "//name" is requested.
			if rooted && i == 2 {
				return slash + slash
			}
			return s[:i]
		}
	}
	if rooted {
		return slash
	}
	return dot
}

func valuesEnd(s text) int {
	end := len(s)
	for end != 0 && unit(s, end-2) == '/' {
		end -= 2
	}
	return end
}

func lastPart(s text, end int) int {
	for i := end - 2; i >= 0; i -= 2 {
		if unit(s, i) == '/' {
			return i + 2
		}
	}
	return 0
}

// Basename follows the suffix-removal contract from upstream scr_path.c.
// When the suffix consumes the whole path, the result is empty; when it
// consumes the last component but some directory exists, that component
// is usually returned intact rather than removed.
func Basename(s, suffix text) text {
	trimmed := valuesEnd(s)
	start := lastPart(s, trimmed)
	if len(suffix) == 0 || len(suffix) > len(s) {
		return s[start:trimmed]
	}
	if s == suffix {
		return ""
	}
	suffixAt, end := len(suffix)-2, -1
	for i := trimmed - 2; i >= start; i -= 2 {
		if suffixAt < 0 {
			break
		}
		if unit(s, i) == unit(suffix, suffixAt) {
			suffixAt -= 2
			if suffixAt < 0 {
				end = i
			}
		} else {
			end = trimmed
			break
		}
	}
	if end == start && trimmed > 0 {
		end = trimmed
	} else if end == -1 {
		end = len(s)
	}
	return s[start:end]
}

func Extname(s text) text {
	end := valuesEnd(s)
	start := lastPart(s, end)
	if s[start:end] == dotdot {
		return ""
	}
	for i := end - 2; i > start; i -= 2 {
		if unit(s, i) == '.' {
			return s[i:end]
		}
	}
	return ""
}

func Normalize(s text) text {
	if len(s) == 0 {
		return dot
	}
	rooted := IsAbsolute(s)
	trailing := unit(s, len(s)-2) == '/'
	var parts []text
	start := 0
	for end := 0; end <= len(s); end += 2 {
		if end < len(s) && unit(s, end) != '/' {
			continue
		}
		part := s[start:end]
		start = end + 2
		switch part {
		case "", dot:
			continue
		case dotdot:
			if len(parts) != 0 && parts[len(parts)-1] != dotdot {
				parts = parts[:len(parts)-1]
			} else if !rooted {
				parts = append(parts, dotdot)
			}
		default:
			parts = append(parts, part)
		}
	}
	if len(parts) == 0 && rooted {
		return slash
	}
	if len(parts) == 0 && !trailing {
		return dot
	}
	var b strings.Builder
	if rooted {
		b.WriteString(string(slash))
	}
	if len(parts) == 0 {
		b.WriteString(string(dot))
	}
	for i, part := range parts {
		if i != 0 {
			b.WriteString(string(slash))
		}
		b.WriteString(string(part))
	}
	if trailing {
		b.WriteString(string(slash))
	}
	return text(b.String())
}

func Join(parts ...text) text {
	var joined strings.Builder
	for _, part := range parts {
		if len(part) == 0 {
			continue
		}
		if joined.Len() != 0 {
			joined.WriteString(string(slash))
		}
		joined.WriteString(string(part))
	}
	return Normalize(text(joined.String()))
}

// Parse returns root, dir, base, ext and name in the typed frontend's
// field order. It does not normalize separators or access the filesystem.
func Parse(s text) [5]text {
	end := valuesEnd(s)
	start := lastPart(s, end)
	root := text("")
	dir := text("")
	if IsAbsolute(s) {
		root = slash
		dir = slash
	}
	if start >= 2 {
		parent := s[:start-2]
		if len(parent) != 0 {
			dir = parent
		}
	}
	base := s[start:end]
	ext := Extname(base)
	// Node's parse dot check for a single leading slash differs from its
	// Extname: "/.." has name "." and extension ".", but "//.." does not.
	if start == 2 && root != "" && base == dotdot {
		ext = dot
	}
	return [5]text{root, dir, base, ext, base[:len(base)-len(ext)]}
}

// Format combines already-lowered plain string fields without interpreting
// separators or reading object properties or the filesystem.
func Format(root, dir, base, name, ext text) text {
	if len(dir) == 0 {
		dir = root
	}
	if len(base) == 0 {
		if len(ext) != 0 && unit(ext, 0) != '.' {
			base = name + dot + ext
		} else {
			base = name + ext
		}
	}
	if len(dir) == 0 || dir == root {
		return dir + base
	}
	return dir + slash + base
}
