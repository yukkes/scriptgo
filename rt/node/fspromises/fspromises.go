// Package fspromises implements Node.js node:fs/promises using rt.Async so
// filesystem operations never block the cooperative JS event loop.
package fspromises

import (
	"os"
	"path/filepath"
	"sort"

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

func ReadFile(path string, opts ...rt.Value) *rt.Promise[rt.Value] {
	enc := encodingOf(opts...)
	return rt.Async(func() (rt.Value, error) {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		if enc != "" {
			return rt.BytesFromSlice(data, true).ToString(enc), nil
		}
		return rt.BytesFromSlice(data, true), nil
	})
}

func WriteFile(path string, data rt.Value) *rt.Promise[rt.Void] {
	var raw []byte
	switch x := data.(type) {
	case string:
		raw = []byte(x)
	case *rt.Bytes:
		raw = append([]byte(nil), x.Data...)
	default:
		raw = []byte(rt.ToString(data))
	}
	return rt.AsyncVoid(func() error {
		return os.WriteFile(path, raw, 0o644)
	})
}

func Mkdir(path string, opts ...rt.Value) *rt.Promise[rt.Void] {
	recursive := false
	if len(opts) > 0 && !rt.IsNullish(opts[0]) {
		recursive = rt.Truthy(rt.GetProp(opts[0], "recursive"))
	}
	return rt.AsyncVoid(func() error {
		if recursive {
			return os.MkdirAll(path, 0o755)
		}
		return os.Mkdir(path, 0o755)
	})
}

func Readdir(path string) *rt.Promise[*rt.Array[string]] {
	return rt.Async(func() (*rt.Array[string], error) {
		entries, err := os.ReadDir(path)
		if err != nil {
			return nil, err
		}
		out := make([]string, len(entries))
		for i, e := range entries {
			out[i] = e.Name()
		}
		sort.Strings(out)
		return rt.FromSlice(out), nil
	})
}

// Stats aliases node:fs Stats so both packages share one type.
type Stats = nodefs.Stats

func Stat(path string) *rt.Promise[*nodefs.Stats] {
	return rt.Async(func() (*nodefs.Stats, error) {
		info, err := os.Stat(path)
		if err != nil {
			return nil, err
		}
		return nodefs.StatsFromFileInfo(info), nil
	})
}

func Unlink(path string) *rt.Promise[rt.Void] {
	return rt.AsyncVoid(func() error { return os.Remove(path) })
}

func Rm(path string, opts ...rt.Value) *rt.Promise[rt.Void] {
	recursive, force := false, false
	if len(opts) > 0 && !rt.IsNullish(opts[0]) {
		recursive = rt.Truthy(rt.GetProp(opts[0], "recursive"))
		force = rt.Truthy(rt.GetProp(opts[0], "force"))
	}
	return rt.AsyncVoid(func() error {
		var err error
		if recursive {
			err = os.RemoveAll(path)
		} else {
			err = os.Remove(path)
		}
		if err != nil && force && os.IsNotExist(err) {
			return nil
		}
		return err
	})
}

func Realpath(path string) *rt.Promise[string] {
	return rt.Async(func() (string, error) {
		p, err := filepath.EvalSymlinks(path)
		if err != nil {
			return "", err
		}
		return filepath.Abs(p)
	})
}

func Access(path string) *rt.Promise[rt.Void] {
	return rt.AsyncVoid(func() error {
		_, err := os.Stat(path)
		return err
	})
}
