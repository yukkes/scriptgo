package fs

import (
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"scriptgo/rt"
	"scriptgo/rt/node/events"
)

// ReadStream is fs.ReadStream. It is an io.Reader, so readline and pipes
// consume it directly, and an async iterable of chunks.
type ReadStream struct {
	*events.EventEmitter
	f         *os.File
	src       io.Reader
	noClose   bool
	err       error
	Path      string
	BytesRead float64
	Destroyed bool
	Encoding  string
	Readable  bool
}

func CreateReadStream(path rt.Value, opts ...rt.Value) *ReadStream {
	rs := &ReadStream{EventEmitter: events.NewEventEmitter(), Path: PathArg(path), Encoding: EncodingOf(opts...), Readable: true}
	f, err := os.Open(rs.Path)
	if err != nil {
		rs.err = err
		rt.QueueMicrotask(func() { rs.Emit("error", rt.ErrorFromGo(err)); rs.Emit("close") })
		return rs
	}
	rs.f = f
	rt.QueueMicrotask(func() { rs.Emit("open", float64(f.Fd())); rs.Emit("ready") })
	return rs
}

// NewFileReadStream streams bytes [start, end] (inclusive; end < 0 means to
// EOF) of an open file, as FileHandle.createReadStream does.
func NewFileReadStream(f *os.File, start, end float64, autoClose bool) *ReadStream {
	rs := &ReadStream{EventEmitter: events.NewEventEmitter(), Path: f.Name(), Readable: true, f: f, noClose: !autoClose}
	rs.src = io.NewSectionReader(f, int64(start), 1<<62)
	if end >= 0 {
		rs.src = io.LimitReader(rs.src, int64(end)-int64(start)+1)
	}
	return rs
}

func (rs *ReadStream) Read(p []byte) (int, error) {
	if rs.err != nil {
		return 0, rs.err
	}
	if rs.f == nil || rs.Destroyed {
		return 0, io.EOF
	}
	if rs.src != nil {
		n, err := rs.src.Read(p)
		rs.BytesRead += float64(n)
		return n, err
	}
	n, err := rs.f.Read(p)
	rs.BytesRead += float64(n)
	return n, err
}

func (rs *ReadStream) On(event string, fn rt.Value) *ReadStream {
	rs.EventEmitter.On(event, fn)
	return rs
}

func (rs *ReadStream) Once(event string, fn rt.Value) *ReadStream {
	rs.EventEmitter.Once(event, fn)
	return rs
}

func (rs *ReadStream) SetEncoding(enc string) *ReadStream {
	rs.Encoding = enc
	return rs
}

func (rs *ReadStream) Destroy(_ ...rt.Value) *ReadStream {
	if rs.Destroyed {
		return rs
	}
	rs.Destroyed = true
	rs.Readable = false
	if rs.f != nil && !rs.noClose {
		_ = rs.f.Close()
	}
	rt.QueueMicrotask(func() { rs.Emit("close") })
	return rs
}

func (rs *ReadStream) Close(cb ...rt.Value) {
	rs.Destroy()
	if len(cb) > 0 && !rt.IsNullish(cb[0]) {
		rt.QueueMicrotask(func() { rt.CallDynamic(cb[0]) })
	}
}

// AsyncIterator yields the file in chunks without blocking the JS loop.
func (rs *ReadStream) AsyncIterator() *rt.AsyncGenerator[rt.Value] {
	return rt.NewAsyncGenerator(func(yield func(rt.Value)) {
		defer rs.Destroy()
		for {
			chunk := rt.Await(rt.Async(func() (rt.Value, error) {
				buf := make([]byte, 64*1024)
				n, err := rs.Read(buf)
				if n > 0 {
					b := rt.BytesFromSlice(buf[:n], true)
					if rs.Encoding != "" {
						return b.ToString(rs.Encoding), nil
					}
					return b, nil
				}
				if err == io.EOF {
					return rt.Undefined, nil
				}
				return rt.Undefined, err
			}))
			if rt.IsUndefined(chunk) {
				return
			}
			yield(chunk)
		}
	})
}

// WriteStream is fs.WriteStream with Node's event sequence:
// open → (write)* → finish → close, or error → close.
type WriteStream struct {
	*events.EventEmitter
	f            *os.File
	Path         string
	BytesWritten float64
	Writable     bool
	Destroyed    bool
	Pending      bool
	failed       bool
}

func CreateWriteStream(path rt.Value, opts ...rt.Value) *WriteStream {
	ws := &WriteStream{EventEmitter: events.NewEventEmitter(), Path: PathArg(path), Writable: true, Pending: true}
	flag := os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	if len(opts) > 0 {
		if s, ok := opts[0].(string); ok {
			_ = s // encoding only
		} else if fl := optProp(opts, "flags"); !rt.IsNullish(fl) {
			flag = OpenFlags(fl)
		}
	}
	f, err := os.OpenFile(ws.Path, flag, fileMode(opts, 0o666))
	if err != nil {
		ws.fail(err)
		return ws
	}
	ws.f = f
	rt.QueueMicrotask(func() {
		ws.Pending = false
		ws.Emit("open", float64(f.Fd()))
		ws.Emit("ready")
	})
	return ws
}

func (ws *WriteStream) fail(err error) {
	ws.failed = true
	ws.Writable = false
	ws.Destroyed = true
	if ws.f != nil {
		_ = ws.f.Close()
		ws.f = nil
	}
	e := rt.ErrorFromGo(err)
	rt.QueueMicrotask(func() {
		ws.Emit("error", e)
		ws.Emit("close")
	})
}

func (ws *WriteStream) Write(chunk rt.Value, args ...rt.Value) bool {
	if !ws.Writable || ws.f == nil {
		return false
	}
	enc := ""
	var cb rt.Value = rt.Undefined
	for _, a := range args {
		if s, ok := a.(string); ok {
			enc = s
		} else if !rt.IsNullish(a) {
			cb = a
		}
	}
	n, err := ws.f.Write(DataBytes(chunk, enc))
	ws.BytesWritten += float64(n)
	if err != nil {
		ws.fail(err)
		return false
	}
	if !rt.IsUndefined(cb) {
		rt.QueueMicrotask(func() { rt.CallDynamic(cb, rt.Null) })
	}
	return true
}

func (ws *WriteStream) End(args ...rt.Value) *WriteStream {
	var cb rt.Value = rt.Undefined
	if len(args) > 0 {
		if _, isFn := args[len(args)-1].(string); !isFn && rt.TypeOf(args[len(args)-1]) == "function" {
			cb = args[len(args)-1]
			args = args[:len(args)-1]
		}
	}
	if len(args) > 0 && !rt.IsNullish(args[0]) {
		ws.Write(args[0], args[1:]...)
	}
	if ws.failed || !ws.Writable {
		return ws
	}
	ws.Writable = false
	f := ws.f
	ws.f = nil
	rt.QueueMicrotask(func() {
		ws.Emit("finish")
		if !rt.IsUndefined(cb) {
			rt.CallDynamic(cb)
		}
		if f != nil {
			if err := f.Close(); err != nil {
				ws.Emit("error", rt.ErrorFromGo(err))
			}
		}
		ws.Destroyed = true
		ws.Emit("close")
	})
	return ws
}

func (ws *WriteStream) Destroy(errs ...rt.Value) *WriteStream {
	if ws.Destroyed {
		return ws
	}
	ws.Destroyed = true
	ws.Writable = false
	if ws.f != nil {
		_ = ws.f.Close()
		ws.f = nil
	}
	rt.QueueMicrotask(func() {
		if len(errs) > 0 && !rt.IsNullish(errs[0]) {
			ws.Emit("error", errs[0])
		}
		ws.Emit("close")
	})
	return ws
}

func (ws *WriteStream) Close(cb ...rt.Value) {
	ws.End(cb...)
}

func (ws *WriteStream) On(event string, fn rt.Value) *WriteStream {
	ws.EventEmitter.On(event, fn)
	return ws
}

func (ws *WriteStream) Once(event string, fn rt.Value) *WriteStream {
	ws.EventEmitter.Once(event, fn)
	return ws
}

// Write implements io.Writer for pipelines.
var _ io.Writer = writerFunc(nil)

type writerFunc func([]byte) (int, error)

func (w writerFunc) Write(p []byte) (int, error) { return w(p) }

// GoWriter exposes the stream as an io.Writer (used by stream.pipeline).
func (ws *WriteStream) GoWriter() io.Writer {
	return writerFunc(func(p []byte) (int, error) {
		if ws.f == nil {
			return 0, os.ErrClosed
		}
		n, err := ws.f.Write(p)
		ws.BytesWritten += float64(n)
		return n, err
	})
}

// ---- watchers ----

// FSWatcher is fs.FSWatcher, implemented by polling so it needs no OS-specific
// notification API. Change events are delivered on the JS thread.
type FSWatcher struct {
	*events.EventEmitter
	h    *rt.Handle
	stop chan struct{}
}

func snapshot(path string) map[string]time.Time {
	out := map[string]time.Time{}
	info, err := os.Stat(path)
	if err != nil {
		return nil
	}
	if !info.IsDir() {
		out[""] = info.ModTime()
		out["\x00size"] = time.Unix(0, info.Size())
		return out
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return out
	}
	for _, e := range entries {
		if fi, err := e.Info(); err == nil {
			out[e.Name()] = fi.ModTime().Add(time.Duration(fi.Size()))
		}
	}
	return out
}

func Watch(path rt.Value, args ...rt.Value) *FSWatcher {
	p := PathArg(path)
	if _, err := os.Stat(p); err != nil {
		rt.ThrowGo(&os.PathError{Op: "watch", Path: p, Err: err.(*os.PathError).Err})
	}
	var listener rt.Value = rt.Undefined
	for _, a := range args {
		if rt.TypeOf(a) == "function" {
			listener = a
		}
	}
	w := &FSWatcher{EventEmitter: events.NewEventEmitter(), h: rt.NewHandle(), stop: make(chan struct{})}
	if !rt.IsUndefined(listener) {
		w.EventEmitter.On("change", listener)
	}
	base := filepath.Base(p)
	go func() {
		prev := snapshot(p)
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-w.stop:
				return
			case <-ticker.C:
			}
			cur := snapshot(p)
			var changes [][2]string
			for name, t := range cur {
				if old, ok := prev[name]; !ok {
					changes = append(changes, [2]string{"rename", name})
				} else if !old.Equal(t) {
					changes = append(changes, [2]string{"change", name})
				}
			}
			for name := range prev {
				if _, ok := cur[name]; !ok {
					changes = append(changes, [2]string{"rename", name})
				}
			}
			prev = cur
			if len(changes) == 0 {
				continue
			}
			sort.Slice(changes, func(i, j int) bool { return changes[i][1] < changes[j][1] })
			w.h.Post(func() {
				seen := map[string]bool{}
				for _, c := range changes {
					name := c[1]
					if name == "" || name == "\x00size" {
						name = base
					}
					if seen[c[0]+name] {
						continue
					}
					seen[c[0]+name] = true
					w.Emit("change", c[0], name)
				}
			})
		}
	}()
	return w
}

func (w *FSWatcher) Close() {
	if w.h.Closed() {
		return
	}
	w.h.Close()
	close(w.stop)
	w.Emit("close")
}

func (w *FSWatcher) Ref() *FSWatcher   { w.h.Ref(); return w }
func (w *FSWatcher) Unref() *FSWatcher { w.h.Unref(); return w }

func (w *FSWatcher) On(event string, fn rt.Value) *FSWatcher {
	w.EventEmitter.On(event, fn)
	return w
}

type statWatcher struct {
	h         *rt.Handle
	stop      chan struct{}
	listeners []rt.Value
}

var statWatchers = map[string]*statWatcher{}

func emptyStats() *Stats {
	s := &Stats{}
	s.Atime, s.Mtime, s.Ctime, s.Birthtime = msDate(0), msDate(0), msDate(0), msDate(0)
	return s
}

func statOrEmpty(p string) *Stats {
	if info, err := os.Stat(p); err == nil {
		return toStats(info)
	}
	return emptyStats()
}

// WatchFile polls path every interval ms (default 5007) and calls
// listener(curr, prev) when its mtime or size changes.
func WatchFile(path rt.Value, args ...rt.Value) {
	p := PathArg(path)
	interval := 5007 * time.Millisecond
	persistent := true
	var listener rt.Value = rt.Undefined
	for _, a := range args {
		if rt.TypeOf(a) == "function" {
			listener = a
		} else if !rt.IsNullish(a) {
			if v := rt.GetProp(a, "interval"); !rt.IsNullish(v) {
				interval = time.Duration(rt.ToNumber(v)) * time.Millisecond
			}
			if v := rt.GetProp(a, "persistent"); !rt.IsNullish(v) {
				persistent = rt.Truthy(v)
			}
		}
	}
	if sw, ok := statWatchers[p]; ok {
		sw.listeners = append(sw.listeners, listener)
		return
	}
	sw := &statWatcher{h: rt.NewHandle(), stop: make(chan struct{}), listeners: []rt.Value{listener}}
	if !persistent {
		sw.h.Unref()
	}
	statWatchers[p] = sw
	prev := statOrEmpty(p)
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-sw.stop:
				return
			case <-ticker.C:
			}
			cur := statOrEmpty(p)
			if cur.MtimeMs == prev.MtimeMs && cur.Size == prev.Size && cur.Ino == prev.Ino {
				continue
			}
			old := prev
			prev = cur
			sw.h.Post(func() {
				for _, l := range append([]rt.Value(nil), sw.listeners...) {
					rt.CallDynamic(l, cur, old)
				}
			})
		}
	}()
}

// UnwatchFile removes listener (or every listener) watching path.
func UnwatchFile(path rt.Value, listener ...rt.Value) {
	p := PathArg(path)
	sw, ok := statWatchers[p]
	if !ok {
		return
	}
	if len(listener) > 0 && !rt.IsNullish(listener[0]) {
		kept := sw.listeners[:0]
		for _, l := range sw.listeners {
			if !rt.SameFunc(l, listener[0]) {
				kept = append(kept, l)
			}
		}
		sw.listeners = kept
		if len(kept) > 0 {
			return
		}
	}
	delete(statWatchers, p)
	sw.h.Close()
	close(sw.stop)
}

// ---- glob ----

// Glob expands pattern (with *, ?, [..], {a,b} and **) relative to cwd.
func Glob(pattern, cwd string, excludeFn func(string) bool) ([]string, error) {
	var out []string
	for _, pat := range expandBraces(filepath.ToSlash(pattern)) {
		abs := filepath.IsAbs(pat)
		root := cwd
		if abs {
			root = "/"
			pat = strings.TrimPrefix(pat, "/")
		}
		segs := strings.Split(pat, "/")
		var walk func(dir, rel string, segs []string)
		walk = func(dir, rel string, segs []string) {
			if len(segs) == 0 {
				out = append(out, rel)
				return
			}
			seg := segs[0]
			join := func(name string) string {
				if rel == "" {
					if abs {
						return "/" + name
					}
					return name
				}
				return rel + "/" + name
			}
			if seg == "**" {
				walk(dir, rel, segs[1:])
				entries, _ := os.ReadDir(dir)
				for _, e := range entries {
					if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
						r := join(e.Name())
						if excludeFn != nil && excludeFn(r) {
							continue
						}
						walk(filepath.Join(dir, e.Name()), r, segs)
					}
				}
				return
			}
			if !strings.ContainsAny(seg, "*?[") {
				p := filepath.Join(dir, seg)
				if _, err := os.Lstat(p); err == nil {
					walk(p, join(seg), segs[1:])
				}
				return
			}
			entries, _ := os.ReadDir(dir)
			for _, e := range entries {
				if strings.HasPrefix(e.Name(), ".") && !strings.HasPrefix(seg, ".") {
					continue
				}
				if ok, _ := filepath.Match(seg, e.Name()); ok {
					r := join(e.Name())
					if excludeFn != nil && excludeFn(r) {
						continue
					}
					if len(segs) > 1 && !e.IsDir() {
						continue
					}
					walk(filepath.Join(dir, e.Name()), r, segs[1:])
				}
			}
		}
		walk(root, "", segs)
	}
	sort.Strings(out)
	uniq := out[:0]
	for i, s := range out {
		if i == 0 || out[i-1] != s {
			uniq = append(uniq, filepath.FromSlash(s))
		}
	}
	return uniq, nil
}

func expandBraces(p string) []string {
	i := strings.IndexByte(p, '{')
	if i < 0 {
		return []string{p}
	}
	depth := 0
	for j := i; j < len(p); j++ {
		switch p[j] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				var out []string
				inner := p[i+1 : j]
				var parts []string
				d, start := 0, 0
				for k := 0; k < len(inner); k++ {
					switch inner[k] {
					case '{':
						d++
					case '}':
						d--
					case ',':
						if d == 0 {
							parts = append(parts, inner[start:k])
							start = k + 1
						}
					}
				}
				parts = append(parts, inner[start:])
				for _, alt := range parts {
					out = append(out, expandBraces(p[:i]+alt+p[j+1:])...)
				}
				return out
			}
		}
	}
	return []string{p}
}

func globOpts(opts []rt.Value) (string, func(string) bool) {
	cwd, _ := os.Getwd()
	if v := optProp(opts, "cwd"); !rt.IsNullish(v) {
		cwd = PathArg(v)
	}
	var exclude func(string) bool
	if v := optProp(opts, "exclude"); !rt.IsNullish(v) && rt.TypeOf(v) == "function" {
		exclude = func(p string) bool { return rt.Truthy(rt.CallDynamic(v, p)) }
	}
	return cwd, exclude
}

func GlobSync(pattern rt.Value, opts ...rt.Value) *rt.Array[string] {
	cwd, exclude := globOpts(opts)
	var pats []string
	if arr, ok := pattern.(*rt.Array[string]); ok {
		pats = arr.Items
	} else if arr, ok := pattern.(*rt.Array[rt.Value]); ok {
		for _, v := range arr.Items {
			pats = append(pats, rt.ToString(v))
		}
	} else {
		pats = []string{rt.ToString(pattern)}
	}
	var all []string
	for _, p := range pats {
		m, err := Glob(p, cwd, exclude)
		rt.ThrowGo(err)
		all = append(all, m...)
	}
	return rt.FromSlice(all)
}
