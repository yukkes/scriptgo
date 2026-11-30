// Package fspromises implements Node.js node:fs/promises using rt.Async so
// filesystem operations never block the cooperative JS event loop.
package fspromises

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"scriptgo/rt"
	nodefs "scriptgo/rt/node/fs"
)

// Stats aliases node:fs Stats so both packages share one type.
type Stats = nodefs.Stats

func optProp(opts []rt.Value, name string) rt.Value {
	if len(opts) == 0 || rt.IsNullish(opts[0]) {
		return rt.Undefined
	}
	if _, ok := opts[0].(string); ok {
		return rt.Undefined
	}
	return rt.GetProp(opts[0], name)
}

func ReadFile(path rt.Value, opts ...rt.Value) *rt.Promise[rt.Value] {
	enc := nodefs.EncodingOf(opts...)
	if fh, ok := path.(*FileHandle); ok {
		return fh.ReadFile(opts...)
	}
	p := nodefs.PathArg(path)
	return rt.Async(func() (rt.Value, error) {
		data, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		if enc != "" && enc != "buffer" {
			return rt.BytesFromSlice(data, true).ToString(enc), nil
		}
		return rt.BytesFromSlice(data, true), nil
	})
}

func writeFlags(opts []rt.Value, def int) int {
	if f := optProp(opts, "flag"); !rt.IsNullish(f) {
		return nodefs.OpenFlags(f)
	}
	return def
}

func fileMode(opts []rt.Value) os.FileMode {
	if m := optProp(opts, "mode"); !rt.IsNullish(m) {
		return os.FileMode(int(rt.ToNumber(m)))
	}
	return 0o666
}

func WriteFile(path rt.Value, data rt.Value, opts ...rt.Value) *rt.Promise[rt.Void] {
	raw := append([]byte(nil), nodefs.DataBytes(data, nodefs.EncodingOf(opts...))...)
	if fh, ok := path.(*FileHandle); ok {
		return rt.AsyncVoid(func() error { _, err := fh.f.Write(raw); return err })
	}
	p := nodefs.PathArg(path)
	flags := writeFlags(opts, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	mode := fileMode(opts)
	return rt.AsyncVoid(func() error {
		f, err := os.OpenFile(p, flags, mode)
		if err != nil {
			return err
		}
		if _, err := f.Write(raw); err != nil {
			f.Close()
			return err
		}
		return f.Close()
	})
}

func AppendFile(path rt.Value, data rt.Value, opts ...rt.Value) *rt.Promise[rt.Void] {
	raw := append([]byte(nil), nodefs.DataBytes(data, nodefs.EncodingOf(opts...))...)
	p := nodefs.PathArg(path)
	mode := fileMode(opts)
	return rt.AsyncVoid(func() error {
		f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_APPEND, mode)
		if err != nil {
			return err
		}
		if _, err := f.Write(raw); err != nil {
			f.Close()
			return err
		}
		return f.Close()
	})
}

// Mkdir resolves to the first directory created when recursive, else undefined.
func Mkdir(path rt.Value, opts ...rt.Value) *rt.Promise[rt.Value] {
	p := nodefs.PathArg(path)
	recursive := rt.Truthy(optProp(opts, "recursive"))
	mode := os.FileMode(0o777)
	if m := optProp(opts, "mode"); !rt.IsNullish(m) {
		mode = os.FileMode(int(rt.ToNumber(m)))
	}
	return rt.Async(func() (rt.Value, error) {
		if !recursive {
			return rt.Undefined, os.Mkdir(p, mode)
		}
		abs, _ := filepath.Abs(p)
		first := ""
		for dir := abs; ; dir = filepath.Dir(dir) {
			if _, err := os.Stat(dir); err == nil {
				break
			}
			first = dir
			if filepath.Dir(dir) == dir {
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

// Readdir resolves to string[] or, with withFileTypes, Dirent[].
func Readdir(path rt.Value, opts ...rt.Value) *rt.Promise[rt.Value] {
	p := nodefs.PathArg(path)
	return rt.Async(func() (rt.Value, error) { return nodefs.ReadDir(p, opts...) })
}

func Stat(path rt.Value, _ ...rt.Value) *rt.Promise[*nodefs.Stats] {
	p := nodefs.PathArg(path)
	return rt.Async(func() (*nodefs.Stats, error) {
		info, err := os.Stat(p)
		if err != nil {
			return nil, err
		}
		return nodefs.StatsFromFileInfo(info), nil
	})
}

func Lstat(path rt.Value, _ ...rt.Value) *rt.Promise[*nodefs.Stats] {
	p := nodefs.PathArg(path)
	return rt.Async(func() (*nodefs.Stats, error) {
		info, err := os.Lstat(p)
		if err != nil {
			return nil, err
		}
		return nodefs.StatsFromFileInfo(info), nil
	})
}

func Unlink(path rt.Value) *rt.Promise[rt.Void] {
	p := nodefs.PathArg(path)
	return rt.AsyncVoid(func() error { return os.Remove(p) })
}

func Rmdir(path rt.Value, opts ...rt.Value) *rt.Promise[rt.Void] {
	p := nodefs.PathArg(path)
	recursive := rt.Truthy(optProp(opts, "recursive"))
	return rt.AsyncVoid(func() error {
		if recursive {
			return os.RemoveAll(p)
		}
		return os.Remove(p)
	})
}

func Rm(path rt.Value, opts ...rt.Value) *rt.Promise[rt.Void] {
	p := nodefs.PathArg(path)
	return rt.AsyncVoid(func() error { return nodefs.Rm(p, opts...) })
}

func Rename(oldPath, newPath rt.Value) *rt.Promise[rt.Void] {
	a, b := nodefs.PathArg(oldPath), nodefs.PathArg(newPath)
	return rt.AsyncVoid(func() error { return os.Rename(a, b) })
}

func CopyFile(src, dst rt.Value, mode ...float64) *rt.Promise[rt.Void] {
	a, b := nodefs.PathArg(src), nodefs.PathArg(dst)
	m := 0.0
	if len(mode) > 0 {
		m = mode[0]
	}
	return rt.AsyncVoid(func() error { return nodefs.CopyFile(a, b, m) })
}

func Cp(src, dst rt.Value, opts ...rt.Value) *rt.Promise[rt.Void] {
	a, b := nodefs.PathArg(src), nodefs.PathArg(dst)
	return rt.AsyncVoid(func() error { return nodefs.Cp(a, b, opts...) })
}

func Realpath(path rt.Value, _ ...rt.Value) *rt.Promise[string] {
	p := nodefs.PathArg(path)
	return rt.Async(func() (string, error) {
		r, err := filepath.EvalSymlinks(p)
		if err != nil {
			return "", err
		}
		return filepath.Abs(r)
	})
}

func Access(path rt.Value, mode ...float64) *rt.Promise[rt.Void] {
	p := nodefs.PathArg(path)
	m := 0.0
	if len(mode) > 0 {
		m = mode[0]
	}
	return rt.AsyncVoid(func() error { return nodefs.Access(p, m) })
}

func Chmod(path rt.Value, mode rt.Value) *rt.Promise[rt.Void] {
	p := nodefs.PathArg(path)
	m := os.FileMode(int(rt.ToNumber(mode)))
	return rt.AsyncVoid(func() error { return os.Chmod(p, m) })
}

func Readlink(path rt.Value, _ ...rt.Value) *rt.Promise[string] {
	p := nodefs.PathArg(path)
	return rt.Async(func() (string, error) { return os.Readlink(p) })
}

func Symlink(target, path rt.Value, _ ...rt.Value) *rt.Promise[rt.Void] {
	a, b := nodefs.PathArg(target), nodefs.PathArg(path)
	return rt.AsyncVoid(func() error { return os.Symlink(a, b) })
}

func Mkdtemp(prefix rt.Value, _ ...rt.Value) *rt.Promise[string] {
	p := nodefs.PathArg(prefix)
	return rt.Async(func() (string, error) {
		dir, base := filepath.Dir(p), filepath.Base(p)
		if strings.HasSuffix(p, string(filepath.Separator)) {
			dir, base = p, ""
		}
		return os.MkdirTemp(dir, base+"*")
	})
}

func Utimes(path rt.Value, atime, mtime rt.Value) *rt.Promise[rt.Void] {
	p := nodefs.PathArg(path)
	conv := func(v rt.Value) time.Time {
		switch x := v.(type) {
		case *rt.Date:
			return time.UnixMilli(int64(x.GetTime()))
		case float64:
			return time.UnixMilli(int64(x * 1000))
		}
		return time.Now()
	}
	a, m := conv(atime), conv(mtime)
	return rt.AsyncVoid(func() error { return os.Chtimes(p, a, m) })
}

func Truncate(path rt.Value, length ...float64) *rt.Promise[rt.Void] {
	p := nodefs.PathArg(path)
	n := 0.0
	if len(length) > 0 {
		n = length[0]
	}
	return rt.AsyncVoid(func() error { return os.Truncate(p, int64(n)) })
}

// FileHandle is fs/promises FileHandle.
type FileHandle struct {
	f  *os.File
	Fd float64
}

func Open(path rt.Value, args ...rt.Value) *rt.Promise[*FileHandle] {
	p := nodefs.PathArg(path)
	var flag rt.Value = rt.Undefined
	if len(args) > 0 {
		flag = args[0]
	}
	mode := os.FileMode(0o666)
	if len(args) > 1 && !rt.IsNullish(args[1]) {
		mode = os.FileMode(int(rt.ToNumber(args[1])))
	}
	flags := nodefs.OpenFlags(flag)
	return rt.Async(func() (*FileHandle, error) {
		f, err := os.OpenFile(p, flags, mode)
		if err != nil {
			return nil, err
		}
		return &FileHandle{f: f, Fd: float64(f.Fd())}, nil
	})
}

// Read reads into buffer and resolves to { bytesRead, buffer }.
func (h *FileHandle) Read(args ...rt.Value) *rt.Promise[rt.Value] {
	var buf *rt.Bytes
	offset, length := 0, -1
	var position rt.Value = rt.Null
	if len(args) > 0 {
		if b, ok := args[0].(*rt.Bytes); ok {
			buf = b
			if len(args) > 1 && !rt.IsNullish(args[1]) {
				if _, isNum := args[1].(float64); isNum {
					offset = int(rt.ToNumber(args[1]))
					if len(args) > 2 && !rt.IsNullish(args[2]) {
						length = int(rt.ToNumber(args[2]))
					}
					if len(args) > 3 {
						position = args[3]
					}
				} else {
					opts := args[1]
					if v := rt.GetProp(opts, "offset"); !rt.IsNullish(v) {
						offset = int(rt.ToNumber(v))
					}
					if v := rt.GetProp(opts, "length"); !rt.IsNullish(v) {
						length = int(rt.ToNumber(v))
					}
					position = rt.GetProp(opts, "position")
				}
			}
		} else if !rt.IsNullish(args[0]) {
			opts := args[0]
			if b, ok := rt.GetProp(opts, "buffer").(*rt.Bytes); ok {
				buf = b
			}
			if v := rt.GetProp(opts, "offset"); !rt.IsNullish(v) {
				offset = int(rt.ToNumber(v))
			}
			if v := rt.GetProp(opts, "length"); !rt.IsNullish(v) {
				length = int(rt.ToNumber(v))
			}
			position = rt.GetProp(opts, "position")
		}
	}
	if buf == nil {
		buf = rt.BytesFromSlice(make([]byte, 16384), true)
	}
	if length < 0 || offset+length > len(buf.Data) {
		length = len(buf.Data) - offset
	}
	pos := int64(-1)
	if !rt.IsNullish(position) {
		pos = int64(rt.ToNumber(position))
	}
	return rt.Async(func() (rt.Value, error) {
		var n int
		var err error
		dst := buf.Data[offset : offset+length]
		if pos >= 0 {
			n, err = h.f.ReadAt(dst, pos)
		} else {
			n, err = h.f.Read(dst)
		}
		if err == io.EOF {
			err = nil
		}
		if err != nil {
			return nil, err
		}
		return rt.NewObject("bytesRead", float64(n), "buffer", buf), nil
	})
}

func (h *FileHandle) ReadFile(opts ...rt.Value) *rt.Promise[rt.Value] {
	enc := nodefs.EncodingOf(opts...)
	return rt.Async(func() (rt.Value, error) {
		data, err := io.ReadAll(h.f)
		if err != nil {
			return nil, err
		}
		if enc != "" && enc != "buffer" {
			return rt.BytesFromSlice(data, true).ToString(enc), nil
		}
		return rt.BytesFromSlice(data, true), nil
	})
}

func (h *FileHandle) WriteFile(data rt.Value, opts ...rt.Value) *rt.Promise[rt.Void] {
	raw := append([]byte(nil), nodefs.DataBytes(data, nodefs.EncodingOf(opts...))...)
	return rt.AsyncVoid(func() error { _, err := h.f.Write(raw); return err })
}

func (h *FileHandle) Write(data rt.Value, _ ...rt.Value) *rt.Promise[rt.Value] {
	raw := append([]byte(nil), nodefs.DataBytes(data)...)
	return rt.Async(func() (rt.Value, error) {
		n, err := h.f.Write(raw)
		if err != nil {
			return nil, err
		}
		return rt.NewObject("bytesWritten", float64(n), "buffer", data), nil
	})
}

func (h *FileHandle) Stat(_ ...rt.Value) *rt.Promise[*nodefs.Stats] {
	return rt.Async(func() (*nodefs.Stats, error) {
		info, err := h.f.Stat()
		if err != nil {
			return nil, err
		}
		return nodefs.StatsFromFileInfo(info), nil
	})
}

func (h *FileHandle) Truncate(length ...float64) *rt.Promise[rt.Void] {
	n := 0.0
	if len(length) > 0 {
		n = length[0]
	}
	return rt.AsyncVoid(func() error { return h.f.Truncate(int64(n)) })
}

func (h *FileHandle) Sync() *rt.Promise[rt.Void] { return rt.AsyncVoid(h.f.Sync) }

func (h *FileHandle) Close() *rt.Promise[rt.Void] {
	return rt.AsyncVoid(func() error {
		err := h.f.Close()
		if err != nil && strings.Contains(err.Error(), "file already closed") {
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
	case "read", "readFile", "writeFile", "write", "stat", "truncate", "sync", "close":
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
	case "writeFile":
		if len(args) == 0 {
			args = []rt.Value{""}
		}
		return h.WriteFile(args[0], args[1:]...), true
	case "write":
		if len(args) == 0 {
			args = []rt.Value{""}
		}
		return h.Write(args[0], args[1:]...), true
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
	}
	return nil, false
}

// Glob is fs/promises glob(): an async iterable of matches.
func Glob(pattern rt.Value, opts ...rt.Value) *rt.AsyncGenerator[string] {
	matches := nodefs.GlobSync(pattern, opts...)
	return rt.NewAsyncGenerator(func(yield func(string)) {
		for _, m := range matches.Items {
			yield(m)
		}
	})
}

// Constants is fs/promises constants (same as fs.constants).
var Constants = nodefs.Constants

// CreateReadStream is filehandle.createReadStream({ start, end, encoding, autoClose }).
func (h *FileHandle) CreateReadStream(opts ...rt.Value) *nodefs.ReadStream {
	start, end := 0.0, -1.0
	autoClose := true
	enc := ""
	if len(opts) > 0 && !rt.IsNullish(opts[0]) {
		if v := rt.GetProp(opts[0], "start"); !rt.IsNullish(v) {
			start = rt.ToNumber(v)
		}
		if v := rt.GetProp(opts[0], "end"); !rt.IsNullish(v) {
			end = rt.ToNumber(v)
		}
		if v := rt.GetProp(opts[0], "autoClose"); !rt.IsNullish(v) {
			autoClose = rt.Truthy(v)
		}
		enc = nodefs.EncodingOf(opts[0])
	}
	rs := nodefs.NewFileReadStream(h.f, start, end, autoClose)
	rs.Encoding = enc
	return rs
}
