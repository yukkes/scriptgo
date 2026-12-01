package path

import (
	"path"
	"strings"

	"scriptgo/rt"
)

// API is a path flavor object: path.posix, path.win32, or the module's
// default export. Generated code calls its methods directly when it knows
// the static type, and through CallMethod/GetField when it holds the object
// dynamically.
type API struct {
	win       bool
	Sep       string
	Delimiter string
}

var (
	// Posix is path.posix.
	Posix = &API{Sep: "/", Delimiter: ":"}
	// Win32 is path.win32.
	Win32 = &API{win: true, Sep: "\\", Delimiter: ";"}
	// Default is the module object of node:path for the host platform.
	Default = func() *API {
		if Sep == "\\" {
			return Win32
		}
		return Posix
	}()
)

// ToNamespacedPath is path.toNamespacedPath: the identity on POSIX.
func ToNamespacedPath(p string) string { return p }

// winSplit splits a win32 path into its root ("C:\\", "\\\\server\\share\\",
// "\\" or "") and the rest, with forward slashes turned into backslashes.
func winSplit(p string) (string, string) {
	p = strings.ReplaceAll(p, "/", "\\")
	if len(p) >= 2 && p[1] == ':' {
		if len(p) >= 3 && p[2] == '\\' {
			return p[:3], p[3:]
		}
		return p[:2], p[2:]
	}
	if strings.HasPrefix(p, "\\\\") {
		rest := p[2:]
		parts := strings.SplitN(rest, "\\", 3)
		if len(parts) >= 2 {
			root := "\\\\" + parts[0] + "\\" + parts[1] + "\\"
			if len(parts) == 3 {
				return root, parts[2]
			}
			return root, ""
		}
	}
	if strings.HasPrefix(p, "\\") {
		return "\\", p[1:]
	}
	return "", p
}

// winClean normalizes the segments of a win32 path.
func winClean(p string) string {
	if p == "" {
		return "."
	}
	root, rest := winSplit(p)
	trailing := strings.HasSuffix(rest, "\\") && rest != ""
	var out []string
	for _, seg := range strings.Split(rest, "\\") {
		switch seg {
		case "", ".":
		case "..":
			if len(out) > 0 && out[len(out)-1] != ".." {
				out = out[:len(out)-1]
			} else if root == "" || !strings.HasSuffix(root, "\\") {
				out = append(out, "..")
			}
		default:
			out = append(out, seg)
		}
	}
	s := root + strings.Join(out, "\\")
	if s == "" {
		return "."
	}
	if trailing && len(out) > 0 {
		s += "\\"
	}
	return s
}

func (a *API) Join(parts ...string) string {
	if !a.win {
		var kept []string
		for _, p := range parts {
			if p != "" {
				kept = append(kept, p)
			}
		}
		if len(kept) == 0 {
			return "."
		}
		return posixNormalize(strings.Join(kept, "/"))
	}
	var kept []string
	for _, p := range parts {
		if p != "" {
			kept = append(kept, p)
		}
	}
	if len(kept) == 0 {
		return "."
	}
	return winClean(strings.Join(kept, "\\"))
}

// posixNormalize is Node's posix normalize: it keeps a trailing slash.
func posixNormalize(p string) string {
	if p == "" {
		return "."
	}
	trailing := strings.HasSuffix(p, "/")
	c := path.Clean(p)
	if trailing && c != "/" {
		c += "/"
	}
	return c
}

func (a *API) Normalize(p string) string {
	if a.win {
		return winClean(p)
	}
	return posixNormalize(p)
}

func (a *API) IsAbsolute(p string) bool {
	if !a.win {
		return strings.HasPrefix(p, "/")
	}
	root, _ := winSplit(p)
	return strings.HasSuffix(root, "\\")
}

func (a *API) Resolve(parts ...string) string {
	if !a.win {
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
		if a.IsAbsolute(res) {
			break
		}
	}
	return winClean(res)
}

func (a *API) Dirname(p string) string {
	if !a.win {
		if p == "" {
			return "."
		}
		d := path.Dir(strings.TrimRight(p, "/"))
		if strings.TrimRight(p, "/") == "" {
			return "/"
		}
		return d
	}
	root, rest := winSplit(p)
	rest = strings.TrimRight(rest, "\\")
	i := strings.LastIndexByte(rest, '\\')
	if i < 0 {
		if root != "" {
			return root
		}
		return "."
	}
	return root + rest[:i]
}

func (a *API) Basename(p string, suffix ...string) string {
	sep := "/"
	if a.win {
		_, p = winSplit(p)
		sep = "\\"
	}
	p = strings.TrimRight(p, sep)
	if i := strings.LastIndex(p, sep); i >= 0 {
		p = p[i+1:]
	}
	if len(suffix) > 0 && suffix[0] != "" && suffix[0] != p && strings.HasSuffix(p, suffix[0]) {
		p = strings.TrimSuffix(p, suffix[0])
	}
	return p
}

func (a *API) Extname(p string) string {
	b := a.Basename(p)
	i := strings.LastIndexByte(b, '.')
	if i <= 0 {
		return ""
	}
	return b[i:]
}

func (a *API) Relative(from, to string) string {
	if !a.win {
		return Relative(from, to)
	}
	f := strings.Split(strings.TrimRight(a.Resolve(from), "\\"), "\\")
	t := strings.Split(strings.TrimRight(a.Resolve(to), "\\"), "\\")
	i := 0
	for i < len(f) && i < len(t) && strings.EqualFold(f[i], t[i]) {
		i++
	}
	var out []string
	for range f[i:] {
		out = append(out, "..")
	}
	out = append(out, t[i:]...)
	return strings.Join(out, "\\")
}

func (a *API) Parse(p string) *ParsedPath {
	if !a.win {
		return Parse(p)
	}
	root, _ := winSplit(p)
	base := a.Basename(p)
	ext := a.Extname(p)
	return &ParsedPath{Root: root, Dir: a.Dirname(p), Base: base, Ext: ext, Name: strings.TrimSuffix(base, ext)}
}

func strArgs(args []rt.Value) []string {
	out := make([]string, len(args))
	for i, a := range args {
		out[i] = rt.ToString(a)
	}
	return out
}

func (a *API) GetField(name string) (rt.Value, bool) {
	switch name {
	case "sep":
		return a.Sep, true
	case "delimiter":
		return a.Delimiter, true
	case "posix":
		return Posix, true
	case "win32":
		return Win32, true
	}
	return nil, false
}

func (a *API) SetField(string, rt.Value) bool { return false }

func (a *API) HasMethod(name string) bool {
	switch name {
	case "join", "normalize", "isAbsolute", "resolve", "dirname", "basename", "extname", "relative", "parse", "toNamespacedPath":
		return true
	}
	return false
}

func (a *API) CallMethod(name string, args ...rt.Value) (rt.Value, bool) {
	s := strArgs(args)
	arg := func(i int) string {
		if i < len(s) {
			return s[i]
		}
		return ""
	}
	switch name {
	case "join":
		return a.Join(s...), true
	case "normalize":
		return a.Normalize(arg(0)), true
	case "isAbsolute":
		return a.IsAbsolute(arg(0)), true
	case "resolve":
		return a.Resolve(s...), true
	case "dirname":
		return a.Dirname(arg(0)), true
	case "basename":
		return a.Basename(arg(0), s[min(1, len(s)):]...), true
	case "extname":
		return a.Extname(arg(0)), true
	case "relative":
		return a.Relative(arg(0), arg(1)), true
	case "parse":
		return a.Parse(arg(0)), true
	case "toNamespacedPath":
		return arg(0), true
	}
	return nil, false
}
