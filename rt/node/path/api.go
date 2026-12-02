package path

import (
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

// ToNamespacedPath is path.toNamespacedPath for the host platform.
func ToNamespacedPath(p string) string { return Default.ToNamespacedPath(p) }

func (a *API) ToNamespacedPath(p string) string {
	if a.win {
		return win32ToNamespacedPath(p)
	}
	return p
}

func (a *API) Join(parts ...string) string {
	if a.win {
		return win32Join(parts...)
	}
	return posixJoin(parts...)
}

func (a *API) Normalize(p string) string {
	if a.win {
		return win32Normalize(p)
	}
	return posixNormalize(p)
}

func (a *API) IsAbsolute(p string) bool {
	if a.win {
		return win32IsAbsolute(p)
	}
	return strings.HasPrefix(p, "/")
}

func (a *API) Resolve(parts ...string) string {
	if a.win {
		return win32Resolve(parts...)
	}
	return posixResolve(parts...)
}

func (a *API) Dirname(p string) string {
	if a.win {
		return win32Dirname(p)
	}
	return posixDirname(p)
}

func (a *API) Basename(p string, suffix ...string) string {
	sfx := ""
	if len(suffix) > 0 {
		sfx = suffix[0]
	}
	if a.win {
		return basename(p, sfx, win32DriveStart(p), isWinSep)
	}
	return basename(p, sfx, 0, isPosixSep)
}

func (a *API) Extname(p string) string {
	if a.win {
		return extname(p, win32DriveStart(p), isWinSep)
	}
	return extname(p, 0, isPosixSep)
}

func (a *API) Relative(from, to string) string {
	if a.win {
		return win32Relative(from, to)
	}
	return posixRelative(from, to)
}

func (a *API) Parse(p string) *ParsedPath {
	if a.win {
		return win32Parse(p)
	}
	return posixParse(p)
}

// Format is path.format(pathObject).
func (a *API) Format(obj rt.Value) string {
	field := func(k string) string {
		v := rt.GetProp(obj, k)
		if rt.IsNullish(v) {
			return ""
		}
		return rt.ToString(v)
	}
	return format(a.Sep, field("root"), field("dir"), field("base"), field("name"), field("ext"))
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
	case "join", "normalize", "isAbsolute", "resolve", "dirname", "basename", "extname", "relative", "parse", "toNamespacedPath", "format":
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
		return a.ToNamespacedPath(arg(0)), true
	case "format":
		if len(args) == 0 {
			return nil, false
		}
		return a.Format(args[0]), true
	}
	return nil, false
}
