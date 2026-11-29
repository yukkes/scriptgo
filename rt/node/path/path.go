// Package path implements Node.js node:path.
package path

import (
	"os"
	"path/filepath"
	"strings"
)

const (
	Sep       = string(filepath.Separator)
	Delimiter = string(filepath.ListSeparator)
)

func Join(parts ...string) string {
	if len(parts) == 0 {
		return "."
	}
	return filepath.Join(parts...)
}

func Resolve(parts ...string) string {
	var res string
	for i := len(parts) - 1; i >= 0; i-- {
		p := parts[i]
		if p == "" {
			continue
		}
		if res == "" {
			res = p
		} else {
			res = filepath.Join(p, res)
		}
		if filepath.IsAbs(res) {
			return filepath.Clean(res)
		}
	}
	cwd, err := os.Getwd()
	if err != nil {
		return filepath.Clean(res)
	}
	if res == "" {
		return cwd
	}
	return filepath.Join(cwd, res)
}

func Dirname(p string) string {
	if p == "" {
		return "."
	}
	return filepath.Dir(p)
}

func Basename(p string, suffix ...string) string {
	if p == "" {
		return ""
	}
	b := filepath.Base(p)
	if len(suffix) > 0 && suffix[0] != "" && strings.HasSuffix(b, suffix[0]) {
		b = strings.TrimSuffix(b, suffix[0])
	}
	return b
}

func Extname(p string) string {
	b := filepath.Base(p)
	if b == "." || b == ".." || (strings.HasPrefix(b, ".") && !strings.Contains(b[1:], ".")) {
		return ""
	}
	return filepath.Ext(b)
}

func Relative(from, to string) string {
	a, b := Resolve(from), Resolve(to)
	r, err := filepath.Rel(a, b)
	if err != nil {
		return to
	}
	if r == "." {
		return ""
	}
	return r
}

func IsAbsolute(p string) bool { return filepath.IsAbs(p) }

func Normalize(p string) string {
	if p == "" {
		return "."
	}
	return filepath.Clean(p)
}

// ParsedPath is the result of path.parse().
type ParsedPath struct {
	Root string
	Dir  string
	Base string
	Ext  string
	Name string
}

func Parse(p string) *ParsedPath {
	dir := Dirname(p)
	base := Basename(p)
	ext := Extname(p)
	name := strings.TrimSuffix(base, ext)
	root := ""
	if filepath.IsAbs(p) {
		root = Sep
	}
	return &ParsedPath{Root: root, Dir: dir, Base: base, Ext: ext, Name: name}
}
