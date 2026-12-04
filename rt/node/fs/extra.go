package fs

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"scriptgo/rt"
	"scriptgo/rt/node/stream"
)

// ---- streams ---------------------------------------------------------------

// ReadStream and WriteStream match Node's fs.ReadStream / fs.WriteStream types.
type (
	ReadStream  = stream.Readable
	WriteStream = stream.Writable
)

// CreateWriteStream is fs.createWriteStream(path, options?). It opens the
// file at once and emits "open" on the next turn, as Node does.
func CreateWriteStream(path rt.Value, opts ...rt.Value) *stream.Writable {
	if s, ok := firstString(opts); ok {
		opts = []rt.Value{rt.NewObject("encoding", s)}
	}
	p := PathOf(path)
	f, err := os.OpenFile(p, FlagsOf(optProp(opts, "flags"), "w"), ModeOf(optProp(opts, "mode"), 0o666))
	w := stream.NewWritableSink(nopCloserIfNil(f))
	if err != nil {
		jsErr := rt.ErrorFromGo(err)
		rt.SetImmediate(func() {
			w.Emit("error", jsErr)
			w.Emit("close")
		})
		return w
	}
	fd := register(f)
	rt.SetImmediate(func() {
		w.Emit("open", fd)
		w.Emit("ready")
	})
	return w
}

type nopWriteCloser struct{}

func (nopWriteCloser) Write(b []byte) (int, error) { return len(b), nil }
func (nopWriteCloser) Close() error                { return nil }

func nopCloserIfNil(f *os.File) interface {
	Write([]byte) (int, error)
	Close() error
} {
	if f == nil {
		return nopWriteCloser{}
	}
	return f
}

func firstString(opts []rt.Value) (string, bool) {
	if len(opts) > 0 {
		if s, ok := opts[0].(string); ok {
			return s, true
		}
	}
	return "", false
}

// CreateReadStream is fs.createReadStream(path, options?): the file is read
// off the JS thread and delivered as one "data" event followed by "end".
func CreateReadStream(path rt.Value, opts ...rt.Value) *stream.Readable {
	enc, _ := firstString(opts)
	if enc == "" {
		enc = encodingOf(opts...)
	}
	r := stream.NewPassThrough()
	if enc != "" {
		r.SetEncoding(enc)
	}
	p := PathOf(path)
	rt.ThenVoid(rt.Async(func() ([]byte, error) { return os.ReadFile(p) }), func(data []byte) {
		r.Emit("open")
		if len(data) > 0 {
			var chunk rt.Value = rt.BytesFromSlice(data, true)
			if enc != "" {
				chunk = string(data)
			}
			r.Write(chunk)
		}
		r.End() // emits "close" too
	}, func(reason rt.Value) {
		r.Emit("error", reason)
		r.Emit("close")
	})
	return r
}

// ---- watching --------------------------------------------------------------

type statWatcher struct {
	timer    float64
	last     *Stats
	listener []rt.Value
}

var statWatchers = map[string]*statWatcher{}

func statOrZero(p string) *Stats {
	info, err := os.Stat(p)
	if err != nil {
		return &Stats{}
	}
	return toStats(info)
}

// WatchFile is fs.watchFile(path, options?, listener): it polls the file and
// calls listener(curr, prev) when its modification time or size changes.
func WatchFile(path rt.Value, args ...rt.Value) {
	p := PathOf(path)
	interval := 5007.0
	var listener rt.Value
	for _, a := range args {
		if rt.TypeOf(a) == "function" {
			listener = a
		} else if !rt.IsNullish(a) {
			if iv := rt.GetProp(a, "interval"); !rt.IsNullish(iv) {
				interval = rt.ToNumber(iv)
			}
		}
	}
	w := statWatchers[p]
	if w == nil {
		w = &statWatcher{last: statOrZero(p)}
		statWatchers[p] = w
		w.timer = rt.SetInterval(func() {
			cur := statOrZero(p)
			prev := w.last
			if cur.MtimeMs != prev.MtimeMs || cur.Size != prev.Size || cur.Ino != prev.Ino {
				w.last = cur
				for _, l := range append([]rt.Value(nil), w.listener...) {
					rt.CallDynamic(l, cur, prev)
				}
			}
		}, interval)
		rt.UnrefTimer(w.timer)
	}
	if listener != nil {
		w.listener = append(w.listener, listener)
	}
}

// UnwatchFile is fs.unwatchFile(path, listener?).
func UnwatchFile(path rt.Value, listener ...rt.Value) {
	p := PathOf(path)
	w := statWatchers[p]
	if w == nil {
		return
	}
	if len(listener) > 0 && !rt.IsNullish(listener[0]) {
		kept := w.listener[:0]
		for _, l := range w.listener {
			if !rt.SameFunc(l, listener[0]) {
				kept = append(kept, l)
			}
		}
		w.listener = kept
		if len(kept) > 0 {
			return
		}
	}
	rt.ClearInterval(w.timer)
	delete(statWatchers, p)
}

// FSWatcher is the result of fs.watch.
type FSWatcher struct {
	*stream.PassThrough
	timer float64
}

// Close stops watching.
func (w *FSWatcher) Close() {
	rt.ClearInterval(w.timer)
	w.Emit("close")
}

// Ref and Unref control whether the watcher keeps the process alive.
func (w *FSWatcher) Ref() *FSWatcher   { rt.RefTimer(w.timer); return w }
func (w *FSWatcher) Unref() *FSWatcher { rt.UnrefTimer(w.timer); return w }

func (w *FSWatcher) HasMethod(name string) bool {
	switch name {
	case "close", "ref", "unref":
		return true
	}
	return w.PassThrough.HasMethod(name)
}

func (w *FSWatcher) CallMethod(name string, args ...rt.Value) (rt.Value, bool) {
	switch name {
	case "close":
		w.Close()
		return rt.Undefined, true
	case "ref":
		return w.Ref(), true
	case "unref":
		return w.Unref(), true
	}
	return w.PassThrough.CallMethod(name, args...)
}

func dirSnapshot(p string) map[string]float64 {
	out := map[string]float64{}
	info, err := os.Stat(p)
	if err != nil {
		return nil
	}
	if !info.IsDir() {
		out[filepath.Base(p)] = msOf(info.ModTime()) + float64(info.Size())
		return out
	}
	entries, _ := os.ReadDir(p)
	for _, e := range entries {
		if i, err := e.Info(); err == nil {
			out[e.Name()] = msOf(i.ModTime()) + float64(i.Size())
		}
	}
	return out
}

// Watch is fs.watch(path, options?, listener?). Changes are found by polling
// (every 250ms) and reported as listener(eventType, filename).
func Watch(path rt.Value, args ...rt.Value) *FSWatcher {
	p := PathOf(path)
	var listener rt.Value
	persistent := true
	for _, a := range args {
		if rt.TypeOf(a) == "function" {
			listener = a
		} else if !rt.IsNullish(a) && rt.TypeOf(a) == "object" {
			if pVal := rt.GetProp(a, "persistent"); pVal == false {
				persistent = false
			}
		}
	}
	if _, err := os.Stat(p); err != nil {
		rt.Throw(rt.ErrorFromGo(&os.PathError{Op: "watch", Path: p, Err: err}))
	}
	w := &FSWatcher{PassThrough: stream.NewPassThrough()}
	if listener != nil {
		w.On("change", listener)
	}
	last := dirSnapshot(p)
	w.timer = rt.SetInterval(func() {
		cur := dirSnapshot(p)
		if cur == nil {
			w.Emit("error", rt.ErrorFromGo(&os.PathError{Op: "watch", Path: p, Err: os.ErrNotExist}))
			rt.ClearInterval(w.timer)
			return
		}
		var names []string
		for name, v := range cur {
			if old, ok := last[name]; !ok || old != v {
				names = append(names, name)
			}
		}
		for name := range last {
			if _, ok := cur[name]; !ok {
				names = append(names, name)
			}
		}
		sort.Strings(names)
		for _, name := range names {
			kind := "change"
			if _, existed := last[name]; !existed {
				kind = "rename"
			} else if _, exists := cur[name]; !exists {
				kind = "rename"
			}
			w.Emit("change", kind, name)
		}
		last = cur
	}, 250)
	if !persistent {
		w.Unref()
	}
	return w
}

// ---- glob ------------------------------------------------------------------

// globRegexp compiles a glob pattern (with **, *, ?, [..] and {a,b}) to a
// regular expression over slash-separated relative paths.
func globRegexp(pattern string) *regexp.Regexp {
	var b strings.Builder
	b.WriteString("^")
	depth := 0
	for i := 0; i < len(pattern); i++ {
		c := pattern[i]
		switch c {
		case '*':
			if i+1 < len(pattern) && pattern[i+1] == '*' {
				i++
				if i+1 < len(pattern) && pattern[i+1] == '/' {
					i++
					b.WriteString("(?:.*/)?")
				} else {
					b.WriteString(".*")
				}
			} else {
				b.WriteString("[^/]*")
			}
		case '?':
			b.WriteString("[^/]")
		case '[':
			j := strings.IndexByte(pattern[i:], ']')
			if j < 0 {
				b.WriteString(`\[`)
				continue
			}
			class := pattern[i+1 : i+j]
			if strings.HasPrefix(class, "!") {
				class = "^" + class[1:]
			}
			b.WriteString("[" + class + "]")
			i += j
		case '{':
			depth++
			b.WriteString("(?:")
		case '}':
			if depth > 0 {
				depth--
				b.WriteString(")")
			} else {
				b.WriteString(`\}`)
			}
		case ',':
			if depth > 0 {
				b.WriteString("|")
			} else {
				b.WriteString(",")
			}
		default:
			b.WriteString(regexp.QuoteMeta(string(c)))
		}
	}
	b.WriteString("$")
	return regexp.MustCompile(b.String())
}

// GlobSync is fs.globSync(pattern, {cwd}): matches segment by segment, as
// Node does: a leading ./ is dropped, a trailing / matches directories
// only, * and ** do not match names starting with a dot unless the
// pattern's segment does, and ** matches zero or more directories.
func GlobSync(pattern rt.Value, opts ...rt.Value) *rt.Array[string] {
	var patterns []string
	if s, ok := pattern.(string); ok {
		patterns = []string{s}
	} else {
		for _, v := range rt.IterValues(pattern) {
			patterns = append(patterns, rt.ToString(v))
		}
	}
	cwd, _ := os.Getwd()
	if c := optProp(opts, "cwd"); !rt.IsNullish(c) {
		cwd = PathOf(c)
	}
	seen := map[string]bool{}
	var out []string
	for _, pat := range patterns {
		pat = filepath.ToSlash(pat)
		root, prefix := cwd, ""
		if strings.HasPrefix(pat, "/") {
			root, prefix = "/", "/"
			pat = strings.TrimLeft(pat, "/")
		}
		for strings.HasPrefix(pat, "./") {
			pat = strings.TrimLeft(pat[2:], "/")
		}
		dirOnly := strings.HasSuffix(pat, "/")
		pat = strings.TrimRight(pat, "/")
		var segs []string
		for _, sg := range strings.Split(pat, "/") {
			if sg != "" && sg != "." {
				segs = append(segs, sg)
			}
		}
		g := globWalker{dirOnly: dirOnly, emit: func(rel string) {
			res := prefix + rel
			if !seen[res] {
				seen[res] = true
				out = append(out, res)
			}
		}}
		g.walk(root, "", segs)
	}
	return rt.FromSlice(out)
}

type globWalker struct {
	dirOnly bool
	emit    func(rel string)
	cache   map[string]*regexp.Regexp
}

func (g *globWalker) segRegexp(seg string) *regexp.Regexp {
	if g.cache == nil {
		g.cache = map[string]*regexp.Regexp{}
	}
	if re, ok := g.cache[seg]; ok {
		return re
	}
	re := globRegexp(seg)
	g.cache[seg] = re
	return re
}

func isGlobMagic(seg string) bool { return strings.ContainsAny(seg, "*?[{") }

func joinRel(rel, name string) string {
	if rel == "" {
		return name
	}
	return rel + "/" + name
}

// walk matches segs against the directory dir (rel from the root).
func (g *globWalker) walk(dir, rel string, segs []string) {
	if len(segs) == 0 {
		if rel == "" {
			return
		}
		if g.dirOnly {
			if st, err := os.Stat(dir); err != nil || !st.IsDir() {
				return
			}
		}
		g.emit(rel)
		return
	}
	seg := segs[0]
	if seg == "**" {
		// Zero directories, then each visible subdirectory (not through
		// symbolic links) with ** still to match.
		g.walk(dir, rel, segs[1:])
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), ".") {
				continue
			}
			child, childRel := filepath.Join(dir, e.Name()), joinRel(rel, e.Name())
			if e.IsDir() {
				g.walk(child, childRel, segs)
			} else if len(segs) == 1 {
				// A trailing ** matches the entries themselves too.
				g.walk(child, childRel, nil)
			}
		}
		return
	}
	if seg == ".." {
		g.walk(filepath.Dir(dir), joinRel(rel, ".."), segs[1:])
		return
	}
	if !isGlobMagic(seg) {
		p := filepath.Join(dir, seg)
		if _, err := os.Lstat(p); err == nil {
			g.walk(p, joinRel(rel, seg), segs[1:])
		}
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	re := g.segRegexp(seg)
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") && !strings.HasPrefix(seg, ".") {
			continue
		}
		if re.MatchString(name) {
			g.walk(filepath.Join(dir, name), joinRel(rel, name), segs[1:])
		}
	}
}

var fsModule rt.Value

func init() {
	rt.RegisterBuiltinModule("fs", func() rt.Value {
		if fsModule == nil {
			o := rt.NewObject(
				"readFileSync", ReadFileSync, "writeFileSync", WriteFileSync, "appendFileSync", AppendFileSync,
				"existsSync", ExistsSync, "statSync", StatSync, "lstatSync", LstatSync, "readdirSync", ReaddirSync,
				"mkdirSync", MkdirSync, "mkdtempSync", MkdtempSync, "rmdirSync", RmdirSync, "rmSync", RmSync,
				"unlinkSync", UnlinkSync, "renameSync", RenameSync, "realpathSync", RealpathSync,
				"readlinkSync", ReadlinkSync, "symlinkSync", SymlinkSync, "chmodSync", ChmodSync,
				"utimesSync", UtimesSync, "truncateSync", TruncateSync, "copyFileSync", CopyFileSync,
				"accessSync", AccessSync, "openSync", OpenSync, "closeSync", CloseSync, "readSync", ReadSync,
				"writeSync", WriteSync, "fsyncSync", FsyncSync, "fstatSync", FstatSync,
				"createReadStream", CreateReadStream, "createWriteStream", CreateWriteStream,
				"watch", Watch, "watchFile", WatchFile, "unwatchFile", UnwatchFile, "globSync", GlobSync,
				"constants", Constants,
			)
			o.DefineAccessor("promises", func() rt.Value {
				m, _ := rt.BuiltinModule("fs/promises")
				return m
			}, nil)
			fsModule = o
		}
		return fsModule
	})
}

// Module is the module object (import * as m / a default import used as a
// value).
func Module() rt.Value { m, _ := rt.BuiltinModule("fs"); return m }
