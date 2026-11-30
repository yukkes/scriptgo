package path

import (
	pathpkg "path"
	"strings"

	"scriptgo/rt"
)

// Namespace is a path implementation object (path.posix, path.win32, or the
// default module object) usable as a first-class value.
type Namespace struct {
	win bool
}

var (
	Posix   = &Namespace{}
	Win32   = &Namespace{win: true}
	Default = native()
)

func native() *Namespace {
	if Sep == "\\" {
		return Win32
	}
	return Posix
}

// ToNamespacedPath is a no-op outside Windows, like Node's.
func ToNamespacedPath(p string) string {
	if Sep != "\\" {
		return p
	}
	return Win32.ToNamespacedPath(p)
}

func (ns *Namespace) Sep() string {
	if ns.win {
		return "\\"
	}
	return "/"
}

func (ns *Namespace) Delimiter() string {
	if ns.win {
		return ";"
	}
	return ":"
}

// winSplit separates a Windows root (drive "C:", "C:\", or UNC "\\host\share\")
// from the rest, with separators normalized to '/'.
func winSplit(p string) (root, rest string) {
	p = strings.ReplaceAll(p, "\\", "/")
	if strings.HasPrefix(p, "//") {
		parts := strings.SplitN(strings.TrimPrefix(p, "//"), "/", 3)
		if len(parts) >= 2 && parts[0] != "" && parts[1] != "" {
			root = "//" + parts[0] + "/" + parts[1]
			if len(parts) == 3 {
				return root + "/", parts[2]
			}
			return root + "/", ""
		}
	}
	if len(p) >= 2 && p[1] == ':' && ((p[0] >= 'a' && p[0] <= 'z') || (p[0] >= 'A' && p[0] <= 'Z')) {
		root, p = p[:2], p[2:]
	}
	if strings.HasPrefix(p, "/") {
		return root + "/", strings.TrimLeft(p, "/")
	}
	return root, p
}

func toWin(p string) string { return strings.ReplaceAll(p, "/", "\\") }

func (ns *Namespace) IsAbsolute(p string) bool {
	if !ns.win {
		return strings.HasPrefix(p, "/")
	}
	root, _ := winSplit(p)
	return strings.HasSuffix(root, "/")
}

func (ns *Namespace) Normalize(p string) string {
	if !ns.win {
		if p == "" {
			return "."
		}
		trailing := strings.HasSuffix(p, "/")
		c := pathpkg.Clean(p)
		if trailing && c != "/" {
			c += "/"
		}
		return c
	}
	if p == "" {
		return "."
	}
	trailing := strings.HasSuffix(p, "/") || strings.HasSuffix(p, "\\")
	root, rest := winSplit(p)
	abs := strings.HasSuffix(root, "/")
	var c string
	if abs {
		c = strings.TrimPrefix(pathpkg.Clean("/"+rest), "/")
	} else {
		c = pathpkg.Clean(rest)
		if c == "." && root != "" {
			c = ""
		}
	}
	out := root + c
	if trailing && c != "" && !strings.HasSuffix(out, "/") {
		out += "/"
	}
	if out == "" {
		out = "."
	}
	return toWin(out)
}

func (ns *Namespace) Join(parts ...string) string {
	var nonEmpty []string
	for _, s := range parts {
		if s != "" {
			nonEmpty = append(nonEmpty, s)
		}
	}
	if len(nonEmpty) == 0 {
		return "."
	}
	sep := ns.Sep()
	return ns.Normalize(strings.Join(nonEmpty, sep))
}

func (ns *Namespace) Resolve(parts ...string) string {
	if !ns.win {
		return Resolve(parts...)
	}
	res := ""
	for i := len(parts) - 1; i >= 0; i-- {
		if parts[i] == "" {
			continue
		}
		if res == "" {
			res = parts[i]
		} else {
			res = parts[i] + "\\" + res
		}
		if ns.IsAbsolute(res) {
			return strings.TrimSuffix(ns.Normalize(res), "\\") + rootSuffix(ns, res)
		}
	}
	return ns.Normalize(res)
}

func rootSuffix(ns *Namespace, p string) string {
	n := ns.Normalize(p)
	if len(n) == 3 && n[1] == ':' {
		return "\\"
	}
	return ""
}

func (ns *Namespace) Dirname(p string) string {
	if !ns.win {
		return Dirname(p)
	}
	root, rest := winSplit(p)
	rest = strings.TrimRight(rest, "/")
	i := strings.LastIndex(rest, "/")
	if i < 0 {
		if root == "" {
			return "."
		}
		return toWin(root)
	}
	return toWin(root + rest[:i])
}

func (ns *Namespace) Basename(p string, suffix ...string) string {
	if !ns.win {
		return Basename(p, suffix...)
	}
	_, rest := winSplit(p)
	rest = strings.TrimRight(rest, "/")
	if i := strings.LastIndex(rest, "/"); i >= 0 {
		rest = rest[i+1:]
	}
	if len(suffix) > 0 && suffix[0] != "" && suffix[0] != rest {
		rest = strings.TrimSuffix(rest, suffix[0])
	}
	return rest
}

func (ns *Namespace) Extname(p string) string {
	b := ns.Basename(p)
	if !ns.win {
		return Extname(p)
	}
	i := strings.LastIndex(b, ".")
	if i <= 0 {
		return ""
	}
	return b[i:]
}

func (ns *Namespace) Relative(from, to string) string {
	if !ns.win {
		return Relative(from, to)
	}
	a := strings.Split(strings.TrimSuffix(ns.Resolve(from), "\\"), "\\")
	b := strings.Split(strings.TrimSuffix(ns.Resolve(to), "\\"), "\\")
	if !strings.EqualFold(a[0], b[0]) {
		return ns.Resolve(to)
	}
	i := 0
	for i < len(a) && i < len(b) && strings.EqualFold(a[i], b[i]) {
		i++
	}
	var out []string
	for j := i; j < len(a); j++ {
		out = append(out, "..")
	}
	out = append(out, b[i:]...)
	return strings.Join(out, "\\")
}

func (ns *Namespace) ToNamespacedPath(p string) string {
	if !ns.win || p == "" {
		return p
	}
	r := ns.Resolve(p)
	if strings.HasPrefix(r, "\\\\") {
		return "\\\\?\\UNC\\" + r[2:]
	}
	if len(r) >= 3 && r[1] == ':' {
		return "\\\\?\\" + r
	}
	return p
}

func (ns *Namespace) Parse(p string) *ParsedPath {
	if !ns.win {
		return Parse(p)
	}
	root, _ := winSplit(p)
	base := ns.Basename(p)
	ext := ns.Extname(p)
	dir := ns.Dirname(p)
	if !strings.ContainsAny(p, "/\\") && root == "" {
		dir = ""
	}
	return &ParsedPath{Root: toWin(root), Dir: dir, Base: base, Ext: ext, Name: strings.TrimSuffix(base, ext)}
}

func strArgs(args []rt.Value) []string {
	out := make([]string, len(args))
	for i, a := range args {
		out[i] = rt.ToString(a)
	}
	return out
}

func arg(args []rt.Value, i int) string {
	if i < len(args) {
		return rt.ToString(args[i])
	}
	return ""
}

func (ns *Namespace) GetField(name string) (rt.Value, bool) {
	switch name {
	case "sep":
		return ns.Sep(), true
	case "delimiter":
		return ns.Delimiter(), true
	case "posix":
		return Posix, true
	case "win32":
		return Win32, true
	}
	return nil, false
}

func (ns *Namespace) SetField(string, rt.Value) bool { return false }

func (ns *Namespace) HasMethod(name string) bool {
	switch name {
	case "join", "resolve", "normalize", "isAbsolute", "dirname", "basename", "extname", "relative", "parse", "toNamespacedPath":
		return true
	}
	return false
}

func (ns *Namespace) CallMethod(name string, args ...rt.Value) (rt.Value, bool) {
	switch name {
	case "join":
		return ns.Join(strArgs(args)...), true
	case "resolve":
		return ns.Resolve(strArgs(args)...), true
	case "normalize":
		return ns.Normalize(arg(args, 0)), true
	case "isAbsolute":
		return ns.IsAbsolute(arg(args, 0)), true
	case "dirname":
		return ns.Dirname(arg(args, 0)), true
	case "basename":
		if len(args) > 1 && !rt.IsNullish(args[1]) {
			return ns.Basename(arg(args, 0), arg(args, 1)), true
		}
		return ns.Basename(arg(args, 0)), true
	case "extname":
		return ns.Extname(arg(args, 0)), true
	case "relative":
		return ns.Relative(arg(args, 0), arg(args, 1)), true
	case "parse":
		return ns.Parse(arg(args, 0)), true
	case "toNamespacedPath":
		return ns.ToNamespacedPath(arg(args, 0)), true
	}
	return nil, false
}
