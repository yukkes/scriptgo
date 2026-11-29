// Package fs implements Node.js node:fs.
package fs

import (
	"os"
	"path/filepath"
	"sort"

	"scriptgo/rt"
)

// Stats is Node.js fs.Stats.
type Stats struct {
	Size    float64
	MtimeMs float64
	isDir   bool
	isFile  bool
	isLink  bool
}

func (s *Stats) IsDirectory() bool    { return s.isDir }
func (s *Stats) IsFile() bool         { return s.isFile }
func (s *Stats) IsSymbolicLink() bool { return s.isLink }

// StatsFromFileInfo converts an os.FileInfo into a Node.js Stats value.
func StatsFromFileInfo(info os.FileInfo) *Stats {
	mode := info.Mode()
	return &Stats{
		Size:    float64(info.Size()),
		MtimeMs: float64(info.ModTime().UnixMilli()),
		isDir:   info.IsDir(),
		isFile:  mode.IsRegular(),
		isLink:  mode&os.ModeSymlink != 0,
	}
}

func toStats(info os.FileInfo) *Stats { return StatsFromFileInfo(info) }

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

func ReadFileSync(path string, opts ...rt.Value) rt.Value {
	data, err := os.ReadFile(path)
	if err != nil {
		rt.Throw(rt.NewError(err.Error()))
	}
	if enc := encodingOf(opts...); enc != "" {
		return rt.BytesFromSlice(data, true).ToString(enc)
	}
	return rt.BytesFromSlice(data, true)
}

func WriteFileSync(path string, data rt.Value) {
	var raw []byte
	switch x := data.(type) {
	case string:
		raw = []byte(x)
	case *rt.Bytes:
		raw = x.Data
	default:
		raw = []byte(rt.ToString(data))
	}
	rt.Must0(os.WriteFile(path, raw, 0o644))
}

func AppendFileSync(path string, data rt.Value) {
	var raw []byte
	switch x := data.(type) {
	case string:
		raw = []byte(x)
	case *rt.Bytes:
		raw = x.Data
	default:
		raw = []byte(rt.ToString(data))
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		rt.Throw(rt.NewError(err.Error()))
	}
	defer f.Close()
	_, err = f.Write(raw)
	rt.Must0(err)
}

func ExistsSync(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func MkdirSync(path string, opts ...rt.Value) {
	recursive := false
	if len(opts) > 0 && !rt.IsNullish(opts[0]) {
		recursive = rt.Truthy(rt.GetProp(opts[0], "recursive"))
	}
	if recursive {
		rt.Must0(os.MkdirAll(path, 0o755))
	} else {
		rt.Must0(os.Mkdir(path, 0o755))
	}
}

func ReaddirSync(path string) *rt.Array[string] {
	entries, err := os.ReadDir(path)
	if err != nil {
		rt.Throw(rt.NewError(err.Error()))
	}
	out := make([]string, len(entries))
	for i, e := range entries {
		out[i] = e.Name()
	}
	sort.Strings(out)
	return rt.FromSlice(out)
}

func StatSync(path string) *Stats {
	info, err := os.Stat(path)
	if err != nil {
		rt.Throw(rt.NewError(err.Error()))
	}
	return toStats(info)
}

func LstatSync(path string) *Stats {
	info, err := os.Lstat(path)
	if err != nil {
		rt.Throw(rt.NewError(err.Error()))
	}
	return toStats(info)
}

func UnlinkSync(path string) { rt.Must0(os.Remove(path)) }

func RmSync(path string, opts ...rt.Value) {
	recursive, force := false, false
	if len(opts) > 0 && !rt.IsNullish(opts[0]) {
		recursive = rt.Truthy(rt.GetProp(opts[0], "recursive"))
		force = rt.Truthy(rt.GetProp(opts[0], "force"))
	}
	var err error
	if recursive {
		err = os.RemoveAll(path)
	} else {
		err = os.Remove(path)
	}
	if err != nil && (!force || !os.IsNotExist(err)) {
		rt.Throw(rt.NewError(err.Error()))
	}
}

func RenameSync(oldPath, newPath string) { rt.Must0(os.Rename(oldPath, newPath)) }

func CopyFileSync(src, dst string) {
	data, err := os.ReadFile(src)
	rt.Must0(err)
	rt.Must0(os.WriteFile(dst, data, 0o644))
}

func RealpathSync(path string) string {
	p, err := filepath.EvalSymlinks(path)
	if err != nil {
		rt.Throw(rt.NewError(err.Error()))
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return p
	}
	return abs
}

func AccessSync(path string) {
	_, err := os.Stat(path)
	rt.Must0(err)
}

func WriteSync(fd float64, data rt.Value) float64 {
	var raw []byte
	switch x := data.(type) {
	case string:
		raw = []byte(x)
	case *rt.Bytes:
		raw = x.Data
	default:
		raw = []byte(rt.ToString(data))
	}
	f := os.NewFile(uintptr(int(fd)), "")
	n, err := f.Write(raw)
	rt.Must0(err)
	return float64(n)
}
