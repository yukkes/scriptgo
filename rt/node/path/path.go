// Package path implements Node.js node:path: path.posix and path.win32 are
// ports of Node's lib/path.js (node.go), and the module's functions are the
// host platform's flavor.
package path

import "path/filepath"

const (
	Sep       = string(filepath.Separator)
	Delimiter = string(filepath.ListSeparator)
)

func Join(parts ...string) string                { return Default.Join(parts...) }
func Resolve(parts ...string) string             { return Default.Resolve(parts...) }
func Dirname(p string) string                    { return Default.Dirname(p) }
func Basename(p string, suffix ...string) string { return Default.Basename(p, suffix...) }
func Extname(p string) string                    { return Default.Extname(p) }
func Relative(from, to string) string            { return Default.Relative(from, to) }
func IsAbsolute(p string) bool                   { return Default.IsAbsolute(p) }
func Normalize(p string) string                  { return Default.Normalize(p) }
func Parse(p string) *ParsedPath                 { return Default.Parse(p) }

// ParsedPath is the result of path.parse().
type ParsedPath struct {
	Root string
	Dir  string
	Base string
	Ext  string
	Name string
}
