// Package fspromises implements Node.js node:fs/promises using rt.Async so
// filesystem operations never block the cooperative JS event loop.
package fspromises

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	"scriptgo/rt"
	nodefs "scriptgo/rt/node/fs"
)

func encodingOf(opts ...rt.Value) string {
	if len(opts) == 0 || rt.IsNullish(opts[0]) {
		return ""
	}
	if s, ok := opts[0].(string); ok {
		return s
	}
	if enc := rt.GetProp(opts[0], "encoding"); !rt.IsNullish(enc) {
		return rt.ToString(enc)
	}
	return ""
}

func optProp(opts []rt.Value, name string) rt.Value {
	if len(opts) == 0 || rt.IsNullish(opts[0]) {
		return rt.Undefined
	}
	if _, isStr := opts[0].(string); isStr {
		return rt.Undefined
	}
	return rt.GetProp(opts[0], name)
}

func decode(data []byte, enc string) rt.Value {
	if enc != "" && enc != "buffer" {
		return rt.BytesFromSlice(data, true).ToString(enc)
	}
	return rt.BytesFromSlice(data, true)
}

func ReadFile(path rt.Value, opts ...rt.Value) *rt.Promise[rt.Value] {
	enc := encodingOf(opts...)
	if fh, ok := path.(*FileHandle); ok {
		return fh.ReadFile(opts...)
	}
	p := nodefs.PathOf(path)
	return rt.Async(func() (rt.Value, error) {
		data, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		return decode(data, enc), nil
	})
}

// copyData snapshots write data on the JS thread so the background write
// never races with later mutation of a Buffer.
func copyData(data rt.Value) rt.Value {
	if b, ok := data.(*rt.Bytes); ok {
		return rt.BytesFromSlice(append([]byte(nil), b.Data...), true)
	}
	if _, ok := data.(string); !ok {
		return rt.ToString(data)
	}
	return data
}

func resolvePath(path rt.Value) rt.Value {
	if _, isFd := path.(float64); isFd {
		return path
	}
	return nodefs.PathOf(path)
}

func WriteFile(path rt.Value, data rt.Value, opts ...rt.Value) *rt.Promise[rt.Void] {
	data, p := copyData(data), resolvePath(path)
	return rt.AsyncVoid(func() error { return nodefs.WriteFile(p, data, opts, "w") })
}

func AppendFile(path rt.Value, data rt.Value, opts ...rt.Value) *rt.Promise[rt.Void] {
	data, p := copyData(data), resolvePath(path)
	return rt.AsyncVoid(func() error { return nodefs.WriteFile(p, data, opts, "a") })
}

func Mkdir(path rt.Value, opts ...rt.Value) *rt.Promise[rt.Value] {
	p := nodefs.PathOf(path)
	recursive := rt.Truthy(optProp(opts, "recursive"))
	mode := nodefs.ModeOf(optProp(opts, "mode"), 0o777)
	return rt.Async(func() (rt.Value, error) {
		if !recursive {
			return rt.Undefined, os.Mkdir(p, mode)
		}
		abs, _ := filepath.Abs(p)
		first := ""
		for cur := abs; ; cur = filepath.Dir(cur) {
			if _, err := os.Stat(cur); err == nil {
				break
			}
			first = cur
			if filepath.Dir(cur) == cur {
				break
			}
		}
		if err := os.MkdirAll(p, mode); err != nil {
			return nil, err
		}
		if first == "" {
			return rt.Undefined, nil
		}
		return first, nil
	})
}

func Mkdtemp(prefix string, _ ...rt.Value) *rt.Promise[string] {
	return rt.Async(func() (string, error) {
		return os.MkdirTemp(filepath.Dir(prefix), filepath.Base(prefix)+"*")
	})
}

func Readdir(path rt.Value, opts ...rt.Value) *rt.Promise[rt.Value] {
	p := nodefs.PathOf(path)
	return rt.Async(func() (rt.Value, error) {
		v, err := nodefs.ReadDir(p, opts)
		if err != nil {
			return nil, &fs.PathError{Op: "scandir", Path: p, Err: unwrap(err)}
		}
		return v, nil
	})
}

func unwrap(err error) error {
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return errno
	}
	return err
}

// Stats aliases node:fs Stats so both packages share one type.
type Stats = nodefs.Stats

func Stat(path rt.Value, _ ...rt.Value) *rt.Promise[*nodefs.Stats] {
	p := nodefs.PathOf(path)
	return rt.Async(func() (*nodefs.Stats, error) {
		info, err := os.Stat(p)
		if err != nil {
			return nil, err
		}
		return nodefs.StatsFromFileInfo(info), nil
	})
}

func Lstat(path rt.Value, _ ...rt.Value) *rt.Promise[*nodefs.Stats] {
	p := nodefs.PathOf(path)
	return rt.Async(func() (*nodefs.Stats, error) {
		info, err := os.Lstat(p)
		if err != nil {
			return nil, err
		}
		return nodefs.StatsFromFileInfo(info), nil
	})
}

func Unlink(path rt.Value) *rt.Promise[rt.Void] {
	p := nodefs.PathOf(path)
	return rt.AsyncVoid(func() error { return os.Remove(p) })
}

func Rmdir(path rt.Value, _ ...rt.Value) *rt.Promise[rt.Void] {
	p := nodefs.PathOf(path)
	return rt.AsyncVoid(func() error { return syscall.Rmdir(p) })
}

func Rm(path rt.Value, opts ...rt.Value) *rt.Promise[rt.Void] {
	p := nodefs.PathOf(path)
	return rt.AsyncVoid(func() error { return nodefs.Rm(p, opts) })
}

func Rename(oldPath, newPath rt.Value) *rt.Promise[rt.Void] {
	a, b := nodefs.PathOf(oldPath), nodefs.PathOf(newPath)
	return rt.AsyncVoid(func() error { return os.Rename(a, b) })
}

func CopyFile(src, dst rt.Value, mode ...float64) *rt.Promise[rt.Void] {
	a, b := nodefs.PathOf(src), nodefs.PathOf(dst)
	m := 0
	if len(mode) > 0 {
		m = int(mode[0])
	}
	return rt.AsyncVoid(func() error { return nodefs.CopyFile(a, b, m) })
}

func Chmod(path rt.Value, mode rt.Value) *rt.Promise[rt.Void] {
	p, m := nodefs.PathOf(path), nodefs.ModeOf(mode, 0)
	return rt.AsyncVoid(func() error { return os.Chmod(p, m) })
}

func Realpath(path rt.Value, _ ...rt.Value) *rt.Promise[string] {
	p := nodefs.PathOf(path)
	return rt.Async(func() (string, error) {
		r, err := filepath.EvalSymlinks(p)
		if err != nil {
			return "", err
		}
		return filepath.Abs(r)
	})
}

func Readlink(path rt.Value, _ ...rt.Value) *rt.Promise[string] {
	p := nodefs.PathOf(path)
	return rt.Async(func() (string, error) { return os.Readlink(p) })
}

func Symlink(target, path rt.Value, _ ...rt.Value) *rt.Promise[rt.Void] {
	t, p := nodefs.PathOf(target), nodefs.PathOf(path)
	return rt.AsyncVoid(func() error { return os.Symlink(t, p) })
}

func Access(path rt.Value, mode ...float64) *rt.Promise[rt.Void] {
	p := nodefs.PathOf(path)
	m := nodefs.F_OK
	if len(mode) > 0 {
		m = int(mode[0])
	}
	return rt.AsyncVoid(func() error {
		if err := nodefs.Access(p, m); err != nil {
			return &fs.PathError{Op: "access", Path: p, Err: err}
		}
		return nil
	})
}

// FileHandle is the object fs/promises.open resolves to.
type FileHandle struct {
	f  *os.File
	Fd float64
}

// Open is fsPromises.open(path, flags?, mode?).
func Open(path rt.Value, args ...rt.Value) *rt.Promise[rt.Value] {
	p := nodefs.PathOf(path)
	flags, mode := rt.Value(rt.Undefined), rt.Value(rt.Undefined)
	if len(args) > 0 {
		flags = args[0]
	}
	if len(args) > 1 {
		mode = args[1]
	}
	fl, m := nodefs.FlagsOf(flags, "r"), nodefs.ModeOf(mode, 0o666)
	return rt.Async(func() (rt.Value, error) {
		f, err := os.OpenFile(p, fl, m)
		if err != nil {
			return nil, err
		}
		return &FileHandle{f: f, Fd: float64(f.Fd())}, nil
	})
}

// Read is filehandle.read(buffer, offset?, length?, position?) resolving to
// { bytesRead, buffer }.
func (h *FileHandle) Read(args ...rt.Value) *rt.Promise[rt.Value] {
	var buf *rt.Bytes
	offset, length := 0, -1
	position := rt.Value(rt.Null)
	if len(args) > 0 {
		if b, ok := args[0].(*rt.Bytes); ok {
			buf = b
			if len(args) > 1 && !rt.IsNullish(args[1]) {
				offset = int(rt.ToNumber(args[1]))
			}
			if len(args) > 2 && !rt.IsNullish(args[2]) {
				length = int(rt.ToNumber(args[2]))
			}
			if len(args) > 3 {
				position = args[3]
			}
		} else if !rt.IsNullish(args[0]) {
			if b, ok := rt.GetProp(args[0], "buffer").(*rt.Bytes); ok {
				buf = b
			}
			if o := rt.GetProp(args[0], "offset"); !rt.IsNullish(o) {
				offset = int(rt.ToNumber(o))
			}
			if l := rt.GetProp(args[0], "length"); !rt.IsNullish(l) {
				length = int(rt.ToNumber(l))
			}
			position = rt.GetProp(args[0], "position")
		}
	}
	if buf == nil {
		buf = rt.BytesFromSlice(make([]byte, 16384), true)
	}
	if length < 0 {
		length = len(buf.Data) - offset
	}
	if offset < 0 || length < 0 || offset+length > len(buf.Data) {
		return rt.PromiseReject[rt.Value](rt.NewRangeError("The value of \"length\" is out of range."))
	}
	target := buf.Data[offset : offset+length]
	pos := int64(-1)
	if !rt.IsNullish(position) {
		pos = int64(rt.ToNumber(position))
	}
	scratch := make([]byte, len(target))
	p := rt.Async(func() (float64, error) {
		var n int
		var err error
		if pos >= 0 {
			n, err = h.f.ReadAt(scratch, pos)
		} else {
			n, err = h.f.Read(scratch)
		}
		if errors.Is(err, io.EOF) {
			err = nil
		}
		return float64(n), err
	})
	return rt.Then(p, func(n float64) rt.Value {
		copy(target, scratch[:int(n)])
		return rt.NewObject("bytesRead", n, "buffer", buf)
	})
}

// ReadFile is filehandle.readFile(options?).
func (h *FileHandle) ReadFile(opts ...rt.Value) *rt.Promise[rt.Value] {
	enc := encodingOf(opts...)
	return rt.Async(func() (rt.Value, error) {
		data, err := io.ReadAll(h.f)
		if err != nil {
			return nil, err
		}
		return decode(data, enc), nil
	})
}

// Write is filehandle.write(data, ...) resolving to { bytesWritten, buffer }.
func (h *FileHandle) Write(data rt.Value, _ ...rt.Value) *rt.Promise[rt.Value] {
	data = copyData(data)
	raw := nodefs.BytesOf(data, "")
	return rt.Async(func() (rt.Value, error) {
		n, err := h.f.Write(raw)
		if err != nil {
			return nil, err
		}
		return rt.NewObject("bytesWritten", float64(n), "buffer", data), nil
	})
}

// WriteFile is filehandle.writeFile(data, options?).
func (h *FileHandle) WriteFile(data rt.Value, opts ...rt.Value) *rt.Promise[rt.Void] {
	raw := append([]byte(nil), nodefs.BytesOf(data, encodingOf(opts...))...)
	return rt.AsyncVoid(func() error {
		_, err := h.f.Write(raw)
		return err
	})
}

// Stat is filehandle.stat().
func (h *FileHandle) Stat(_ ...rt.Value) *rt.Promise[*nodefs.Stats] {
	return rt.Async(func() (*nodefs.Stats, error) {
		info, err := h.f.Stat()
		if err != nil {
			return nil, err
		}
		return nodefs.StatsFromFileInfo(info), nil
	})
}

// Truncate is filehandle.truncate(len?).
func (h *FileHandle) Truncate(n ...float64) *rt.Promise[rt.Void] {
	size := int64(0)
	if len(n) > 0 {
		size = int64(n[0])
	}
	return rt.AsyncVoid(func() error { return h.f.Truncate(size) })
}

// Sync is filehandle.sync().
func (h *FileHandle) Sync() *rt.Promise[rt.Void] { return rt.AsyncVoid(h.f.Sync) }

// Close is filehandle.close().
func (h *FileHandle) Close() *rt.Promise[rt.Void] {
	return rt.AsyncVoid(func() error {
		err := h.f.Close()
		if errors.Is(err, os.ErrClosed) {
			return nil
		}
		return err
	})
}

func (h *FileHandle) GetField(name string) (rt.Value, bool) {
	if name == "fd" {
		return h.Fd, true
	}
	return nil, false
}
func (h *FileHandle) SetField(string, rt.Value) bool { return false }
func (h *FileHandle) HasMethod(name string) bool {
	switch name {
	case "read", "readFile", "write", "writeFile", "stat", "truncate", "sync", "close", "createReadStream":
		return true
	}
	return false
}
func (h *FileHandle) CallMethod(name string, args ...rt.Value) (rt.Value, bool) {
	switch name {
	case "read":
		return h.Read(args...), true
	case "readFile":
		return h.ReadFile(args...), true
	case "write":
		if len(args) == 0 {
			return h.Write(rt.Undefined), true
		}
		return h.Write(args[0], args[1:]...), true
	case "writeFile":
		if len(args) == 0 {
			return h.WriteFile(rt.Undefined), true
		}
		return h.WriteFile(args[0], args[1:]...), true
	case "stat":
		return h.Stat(), true
	case "truncate":
		var n []float64
		if len(args) > 0 {
			n = append(n, rt.ToNumber(args[0]))
		}
		return h.Truncate(n...), true
	case "sync":
		return h.Sync(), true
	case "close":
		return h.Close(), true
	case "createReadStream":
		return h.CreateReadStream(args...), true
	}
	return nil, false
}

// CreateReadStream is filehandle.createReadStream({ start?, end?, highWaterMark? }):
// an async iterable of Buffer chunks from start to end (inclusive), read
// off the JS thread. The handle stays open (autoClose is not applied).
func (h *FileHandle) CreateReadStream(opts ...rt.Value) *rt.AsyncGenerator[rt.Value] {
	start, end, hwm := int64(0), int64(-1), 64*1024
	if len(opts) > 0 && !rt.IsNullish(opts[0]) {
		if v := rt.GetProp(opts[0], "start"); !rt.IsNullish(v) {
			start = int64(rt.ToNumber(v))
		}
		if v := rt.GetProp(opts[0], "end"); !rt.IsNullish(v) {
			end = int64(rt.ToNumber(v))
		}
		if v := rt.GetProp(opts[0], "highWaterMark"); !rt.IsNullish(v) {
			hwm = int(rt.ToNumber(v))
		}
	}
	return rt.NewAsyncGenerator(func(yield func(rt.Value)) {
		pos := start
		for end < 0 || pos <= end {
			n := hwm
			if end >= 0 && int64(n) > end-pos+1 {
				n = int(end - pos + 1)
			}
			at := pos
			chunk := rt.Await(rt.Async(func() ([]byte, error) {
				b := make([]byte, n)
				k, err := h.f.ReadAt(b, at)
				if k > 0 || err == io.EOF {
					return b[:k], nil
				}
				return nil, err
			}))
			if len(chunk) == 0 {
				return
			}
			pos += int64(len(chunk))
			yield(rt.BytesFromSlice(chunk, true))
		}
	})
}
