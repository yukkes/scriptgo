// Package fs implements Node.js node:fs.
package fs

import (
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"scriptgo/rt"
)

// Stats is Node.js fs.Stats.
type Stats struct {
	Dev         float64
	Ino         float64
	Mode        float64
	Nlink       float64
	Uid         float64
	Gid         float64
	Size        float64
	Blksize     float64
	Blocks      float64
	AtimeMs     float64
	MtimeMs     float64
	CtimeMs     float64
	BirthtimeMs float64
	Atime       *rt.Date
	Mtime       *rt.Date
	Ctime       *rt.Date
	Birthtime   *rt.Date
	isDir       bool
	isFile      bool
	isLink      bool
	isFIFO      bool
	isSocket    bool
	isChar      bool
	isBlock     bool
}

func (s *Stats) IsDirectory() bool       { return s.isDir }
func (s *Stats) IsFile() bool            { return s.isFile }
func (s *Stats) IsSymbolicLink() bool    { return s.isLink }
func (s *Stats) IsFIFO() bool            { return s.isFIFO }
func (s *Stats) IsSocket() bool          { return s.isSocket }
func (s *Stats) IsCharacterDevice() bool { return s.isChar }
func (s *Stats) IsBlockDevice() bool     { return s.isBlock }

func (s *Stats) GetField(name string) (rt.Value, bool) {
	switch name {
	case "dev":
		return s.Dev, true
	case "ino":
		return s.Ino, true
	case "mode":
		return s.Mode, true
	case "nlink":
		return s.Nlink, true
	case "uid":
		return s.Uid, true
	case "gid":
		return s.Gid, true
	case "size":
		return s.Size, true
	case "blksize":
		return s.Blksize, true
	case "blocks":
		return s.Blocks, true
	case "atimeMs":
		return s.AtimeMs, true
	case "mtimeMs":
		return s.MtimeMs, true
	case "ctimeMs":
		return s.CtimeMs, true
	case "birthtimeMs":
		return s.BirthtimeMs, true
	case "atime":
		return s.Atime, true
	case "mtime":
		return s.Mtime, true
	case "ctime":
		return s.Ctime, true
	case "birthtime":
		return s.Birthtime, true
	}
	return nil, false
}
func (s *Stats) SetField(string, rt.Value) bool { return false }
func (s *Stats) HasMethod(name string) bool {
	switch name {
	case "isDirectory", "isFile", "isSymbolicLink", "isFIFO", "isSocket", "isCharacterDevice", "isBlockDevice":
		return true
	}
	return false
}
func (s *Stats) CallMethod(name string, _ ...rt.Value) (rt.Value, bool) {
	switch name {
	case "isDirectory":
		return s.isDir, true
	case "isFile":
		return s.isFile, true
	case "isSymbolicLink":
		return s.isLink, true
	case "isFIFO":
		return s.isFIFO, true
	case "isSocket":
		return s.isSocket, true
	case "isCharacterDevice":
		return s.isChar, true
	case "isBlockDevice":
		return s.isBlock, true
	}
	return nil, false
}

func msDate(ms float64) *rt.Date { return rt.NewDate(ms) }

// StatsFromFileInfo converts an os.FileInfo into a Node.js Stats value.
func StatsFromFileInfo(info os.FileInfo) *Stats {
	mode := info.Mode()
	mtime := float64(info.ModTime().UnixNano()) / 1e6
	s := &Stats{
		Size:     float64(info.Size()),
		MtimeMs:  mtime,
		AtimeMs:  mtime,
		CtimeMs:  mtime,
		Mode:     float64(unixMode(mode)),
		Nlink:    1,
		Blksize:  4096,
		isDir:    info.IsDir(),
		isFile:   mode.IsRegular(),
		isLink:   mode&os.ModeSymlink != 0,
		isFIFO:   mode&os.ModeNamedPipe != 0,
		isSocket: mode&os.ModeSocket != 0,
		isChar:   mode&os.ModeCharDevice != 0,
		isBlock:  mode&os.ModeDevice != 0 && mode&os.ModeCharDevice == 0,
	}
	fillSys(s, info)
	s.BirthtimeMs = s.CtimeMs
	s.Atime, s.Mtime, s.Ctime, s.Birthtime = msDate(s.AtimeMs), msDate(s.MtimeMs), msDate(s.CtimeMs), msDate(s.BirthtimeMs)
	return s
}

// unixMode converts a Go FileMode into POSIX st_mode bits.
func unixMode(m os.FileMode) uint32 {
	bits := uint32(m.Perm())
	switch {
	case m&os.ModeDir != 0:
		bits |= 0o040000
	case m&os.ModeSymlink != 0:
		bits |= 0o120000
	case m&os.ModeNamedPipe != 0:
		bits |= 0o010000
	case m&os.ModeSocket != 0:
		bits |= 0o140000
	case m&os.ModeCharDevice != 0:
		bits |= 0o020000
	case m&os.ModeDevice != 0:
		bits |= 0o060000
	default:
		bits |= 0o100000
	}
	if m&os.ModeSetuid != 0 {
		bits |= 0o4000
	}
	if m&os.ModeSetgid != 0 {
		bits |= 0o2000
	}
	if m&os.ModeSticky != 0 {
		bits |= 0o1000
	}
	return bits
}

func toStats(info os.FileInfo) *Stats { return StatsFromFileInfo(info) }

// PathArg converts a Node PathLike (string, Buffer or file: URL) into a path.
func PathArg(p rt.Value) string {
	switch x := p.(type) {
	case string:
		return x
	case *rt.Bytes:
		return string(x.Data)
	case rt.Opt[string]:
		return x.OptValue().(string)
	}
	if rt.IsNullish(p) {
		rt.Throw(rt.NewTypeError(`The "path" argument must be of type string or an instance of Buffer or URL. Received ` + rt.ToString(p)))
	}
	if href := rt.GetProp(p, "href"); !rt.IsNullish(href) {
		s := rt.ToString(href)
		if strings.HasPrefix(s, "file://") {
			return rt.ToString(rt.GetProp(p, "pathname"))
		}
		return s
	}
	return rt.ToString(p)
}

// EncodingOf reads the encoding from a string or { encoding } options argument.
func EncodingOf(opts ...rt.Value) string {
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
	if _, ok := opts[0].(string); ok {
		return rt.Undefined
	}
	return rt.GetProp(opts[0], name)
}

// DataBytes converts string/Buffer/typed data into bytes.
func DataBytes(data rt.Value, enc ...string) []byte {
	switch x := data.(type) {
	case string:
		if len(enc) > 0 && enc[0] != "" && enc[0] != "utf8" && enc[0] != "utf-8" {
			return rt.BufferFrom(x, enc[0]).Data
		}
		return []byte(x)
	case *rt.Bytes:
		return x.Data
	}
	return []byte(rt.ToString(data))
}

func fileMode(opts []rt.Value, def os.FileMode) os.FileMode {
	if m := optProp(opts, "mode"); !rt.IsNullish(m) {
		return os.FileMode(int(rt.ToNumber(m)))
	}
	return def
}

// OpenFlags converts a Node open flag ("r", "wx", "a+", number) into os flags.
func OpenFlags(flags rt.Value) int {
	if rt.IsNullish(flags) {
		return os.O_RDONLY
	}
	if n, ok := flags.(float64); ok {
		return int(n)
	}
	switch rt.ToString(flags) {
	case "r", "rs", "sr":
		return os.O_RDONLY
	case "r+", "rs+", "sr+":
		return os.O_RDWR
	case "w":
		return os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	case "wx", "xw":
		return os.O_WRONLY | os.O_CREATE | os.O_TRUNC | os.O_EXCL
	case "w+":
		return os.O_RDWR | os.O_CREATE | os.O_TRUNC
	case "wx+", "xw+":
		return os.O_RDWR | os.O_CREATE | os.O_TRUNC | os.O_EXCL
	case "a":
		return os.O_WRONLY | os.O_CREATE | os.O_APPEND
	case "ax", "xa":
		return os.O_WRONLY | os.O_CREATE | os.O_APPEND | os.O_EXCL
	case "a+":
		return os.O_RDWR | os.O_CREATE | os.O_APPEND
	case "ax+", "xa+":
		return os.O_RDWR | os.O_CREATE | os.O_APPEND | os.O_EXCL
	}
	return os.O_RDONLY
}

func ReadFileSync(path rt.Value, opts ...rt.Value) rt.Value {
	var data []byte
	var err error
	if fd, ok := path.(float64); ok {
		data, err = io.ReadAll(fdFile(fd))
	} else {
		data, err = os.ReadFile(PathArg(path))
	}
	rt.ThrowGo(err)
	if enc := EncodingOf(opts...); enc != "" && enc != "buffer" {
		return rt.BytesFromSlice(data, true).ToString(enc)
	}
	return rt.BytesFromSlice(data, true)
}

func WriteFileSync(path rt.Value, data rt.Value, opts ...rt.Value) {
	raw := DataBytes(data, EncodingOf(opts...))
	if fd, ok := path.(float64); ok {
		_, err := fdFile(fd).Write(raw)
		rt.ThrowGo(err)
		return
	}
	flag := os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	if f := optProp(opts, "flag"); !rt.IsNullish(f) {
		flag = OpenFlags(f)
	}
	f, err := os.OpenFile(PathArg(path), flag, fileMode(opts, 0o666))
	rt.ThrowGo(err)
	defer f.Close()
	_, err = f.Write(raw)
	rt.ThrowGo(err)
}

func ChmodSync(path rt.Value, mode rt.Value) {
	rt.ThrowGo(os.Chmod(PathArg(path), os.FileMode(int(rt.ToNumber(mode)))))
}

func AppendFileSync(path rt.Value, data rt.Value, opts ...rt.Value) {
	raw := DataBytes(data, EncodingOf(opts...))
	if fd, ok := path.(float64); ok {
		_, err := fdFile(fd).Write(raw)
		rt.ThrowGo(err)
		return
	}
	f, err := os.OpenFile(PathArg(path), os.O_CREATE|os.O_WRONLY|os.O_APPEND, fileMode(opts, 0o666))
	rt.ThrowGo(err)
	defer f.Close()
	_, err = f.Write(raw)
	rt.ThrowGo(err)
}

func ExistsSync(path rt.Value) bool {
	if rt.IsNullish(path) {
		return false
	}
	_, err := os.Stat(PathArg(path))
	return err == nil
}

// MkdirSync returns the first directory created when recursive, else undefined.
func MkdirSync(path rt.Value, opts ...rt.Value) rt.Value {
	p := PathArg(path)
	recursive := rt.Truthy(optProp(opts, "recursive"))
	mode := fileMode(opts, 0o777)
	if len(opts) > 0 {
		if n, ok := opts[0].(float64); ok {
			mode = os.FileMode(int(n))
		}
	}
	if !recursive {
		rt.ThrowGo(os.Mkdir(p, mode))
		return rt.Undefined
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
	rt.ThrowGo(os.MkdirAll(p, mode))
	if first == "" {
		return rt.Undefined
	}
	return first
}

// Dirent is a Node.js fs.Dirent returned by readdirSync(p, { withFileTypes: true }).
type Dirent struct {
	Name       string
	ParentPath string
	Path       string
	isDir      bool
	isFile     bool
	isLink     bool
}

func (d *Dirent) IsDirectory() bool    { return d.isDir }
func (d *Dirent) IsFile() bool         { return d.isFile }
func (d *Dirent) IsSymbolicLink() bool { return d.isLink }
func (d *Dirent) GetField(name string) (rt.Value, bool) {
	switch name {
	case "name":
		return d.Name, true
	case "parentPath":
		return d.ParentPath, true
	case "path":
		return d.Path, true
	}
	return nil, false
}
func (d *Dirent) SetField(string, rt.Value) bool { return false }
func (d *Dirent) HasMethod(name string) bool {
	return name == "isDirectory" || name == "isFile" || name == "isSymbolicLink"
}
func (d *Dirent) CallMethod(name string, _ ...rt.Value) (rt.Value, bool) {
	switch name {
	case "isDirectory":
		return d.isDir, true
	case "isFile":
		return d.isFile, true
	case "isSymbolicLink":
		return d.isLink, true
	}
	return nil, false
}

// ReadDir lists a directory like readdir, honouring withFileTypes and recursive.
func ReadDir(dir string, opts ...rt.Value) (rt.Value, error) {
	withTypes := rt.Truthy(optProp(opts, "withFileTypes"))
	recursive := rt.Truthy(optProp(opts, "recursive"))
	var dirents []rt.Value
	var names []string
	var walk func(abs, rel string) error
	walk = func(abs, rel string) error {
		entries, err := os.ReadDir(abs)
		if err != nil {
			return err
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
		for _, e := range entries {
			name := e.Name()
			if rel != "" {
				name = filepath.Join(rel, name)
			}
			if withTypes {
				mode := e.Type()
				dirents = append(dirents, &Dirent{
					Name:       e.Name(),
					ParentPath: abs,
					Path:       abs,
					isDir:      e.IsDir(),
					isFile:     mode.IsRegular(),
					isLink:     mode&os.ModeSymlink != 0,
				})
			} else {
				names = append(names, name)
			}
			if recursive && e.IsDir() {
				if err := walk(filepath.Join(abs, e.Name()), name); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := walk(dir, ""); err != nil {
		return nil, err
	}
	if withTypes {
		return rt.NewArray(dirents...), nil
	}
	return rt.FromSlice(names), nil
}

func ReaddirSync(path rt.Value, opts ...rt.Value) rt.Value {
	v, err := ReadDir(PathArg(path), opts...)
	rt.ThrowGo(err)
	return v
}

func statOpts(opts []rt.Value) bool {
	v := optProp(opts, "throwIfNoEntry")
	return rt.IsNullish(v) || rt.Truthy(v)
}

// StatSync returns nil (undefined) for a missing entry when throwIfNoEntry is false.
func StatSync(path rt.Value, opts ...rt.Value) *Stats {
	info, err := os.Stat(PathArg(path))
	if err != nil {
		if os.IsNotExist(err) && !statOpts(opts) {
			return nil
		}
		rt.ThrowGo(err)
	}
	return toStats(info)
}

func LstatSync(path rt.Value, opts ...rt.Value) *Stats {
	info, err := os.Lstat(PathArg(path))
	if err != nil {
		if os.IsNotExist(err) && !statOpts(opts) {
			return nil
		}
		rt.ThrowGo(err)
	}
	return toStats(info)
}

func FstatSync(fd float64) *Stats {
	info, err := fdFile(fd).Stat()
	rt.ThrowGo(err)
	return toStats(info)
}

func UnlinkSync(path rt.Value) { rt.ThrowGo(os.Remove(PathArg(path))) }

func RmdirSync(path rt.Value, opts ...rt.Value) {
	if rt.Truthy(optProp(opts, "recursive")) {
		rt.ThrowGo(os.RemoveAll(PathArg(path)))
		return
	}
	rt.ThrowGo(os.Remove(PathArg(path)))
}

// Rm removes path like fs.rm.
func Rm(path string, opts ...rt.Value) error {
	recursive := rt.Truthy(optProp(opts, "recursive"))
	force := rt.Truthy(optProp(opts, "force"))
	if _, err := os.Lstat(path); err != nil {
		if force && os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if recursive {
		return os.RemoveAll(path)
	}
	return os.Remove(path)
}

func RmSync(path rt.Value, opts ...rt.Value) { rt.ThrowGo(Rm(PathArg(path), opts...)) }

func RenameSync(oldPath, newPath rt.Value) {
	rt.ThrowGo(os.Rename(PathArg(oldPath), PathArg(newPath)))
}

// CopyFile copies src to dst; mode&COPYFILE_EXCL fails when dst exists.
func CopyFile(src, dst string, mode float64) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	flags := os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	if int(mode)&COPYFILE_EXCL != 0 {
		flags |= os.O_EXCL
	}
	out, err := os.OpenFile(dst, flags, info.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func CopyFileSync(src, dst rt.Value, mode ...float64) {
	m := 0.0
	if len(mode) > 0 {
		m = mode[0]
	}
	rt.ThrowGo(CopyFile(PathArg(src), PathArg(dst), m))
}

func CpSync(src, dst rt.Value, opts ...rt.Value) {
	rt.ThrowGo(Cp(PathArg(src), PathArg(dst), opts...))
}

// Cp copies a file or (with recursive) a directory tree like fs.cp.
func Cp(src, dst string, opts ...rt.Value) error {
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		if info.Mode()&os.ModeSymlink != 0 {
			target, err := os.Readlink(src)
			if err != nil {
				return err
			}
			return os.Symlink(target, dst)
		}
		return CopyFile(src, dst, 0)
	}
	if !rt.Truthy(optProp(opts, "recursive")) {
		return &os.PathError{Op: "cp", Path: src, Err: errIsDir}
	}
	return filepath.Walk(src, func(p string, fi os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		target := filepath.Join(dst, rel)
		switch {
		case fi.IsDir():
			return os.MkdirAll(target, fi.Mode().Perm()|0o700)
		case fi.Mode()&os.ModeSymlink != 0:
			link, err := os.Readlink(p)
			if err != nil {
				return err
			}
			return os.Symlink(link, target)
		}
		return CopyFile(p, target, 0)
	})
}

func RealpathSync(path rt.Value, _ ...rt.Value) string {
	p, err := filepath.EvalSymlinks(PathArg(path))
	rt.ThrowGo(err)
	abs, err := filepath.Abs(p)
	if err != nil {
		return p
	}
	return abs
}

// Access checks path accessibility for mode (F_OK/R_OK/W_OK/X_OK).
func Access(path string, mode float64) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	return accessMode(path, info, int(mode))
}

func AccessSync(path rt.Value, mode ...float64) {
	m := 0.0
	if len(mode) > 0 {
		m = mode[0]
	}
	rt.ThrowGo(Access(PathArg(path), m))
}

func ReadlinkSync(path rt.Value, _ ...rt.Value) string {
	s, err := os.Readlink(PathArg(path))
	rt.ThrowGo(err)
	return s
}

func SymlinkSync(target, path rt.Value, _ ...rt.Value) {
	rt.ThrowGo(os.Symlink(PathArg(target), PathArg(path)))
}

func UtimesSync(path rt.Value, atime, mtime rt.Value) {
	rt.ThrowGo(os.Chtimes(PathArg(path), timeArg(atime), timeArg(mtime)))
}

func timeArg(v rt.Value) time.Time {
	switch x := v.(type) {
	case *rt.Date:
		return time.UnixMilli(int64(x.GetTime()))
	case float64:
		return time.UnixMilli(int64(x * 1000))
	}
	return time.Now()
}

func MkdtempSync(prefix rt.Value, _ ...rt.Value) string {
	p := PathArg(prefix)
	dir, base := filepath.Dir(p), filepath.Base(p)
	if strings.HasSuffix(p, string(filepath.Separator)) {
		dir, base = p, ""
	}
	d, err := os.MkdirTemp(dir, base+"*")
	rt.ThrowGo(err)
	return d
}

func TruncateSync(path rt.Value, length ...float64) {
	n := 0.0
	if len(length) > 0 {
		n = length[0]
	}
	rt.ThrowGo(os.Truncate(PathArg(path), int64(n)))
}

// ---- file descriptors ----

var fds = map[int]*os.File{
	0: os.Stdin,
	1: os.Stdout,
	2: os.Stderr,
}

// FileFromFd returns the *os.File for a descriptor opened through this package.
func FileFromFd(fd float64) *os.File { return fdFile(fd) }

func fdFile(fd float64) *os.File {
	if f, ok := fds[int(fd)]; ok {
		return f
	}
	return os.NewFile(uintptr(int(fd)), "")
}

// RegisterFile records f under its descriptor number and returns that number.
func RegisterFile(f *os.File) float64 {
	fd := int(f.Fd())
	fds[fd] = f
	return float64(fd)
}

func OpenSync(path rt.Value, flags ...rt.Value) float64 {
	var flag rt.Value = rt.Undefined
	if len(flags) > 0 {
		flag = flags[0]
	}
	mode := os.FileMode(0o666)
	if len(flags) > 1 && !rt.IsNullish(flags[1]) {
		mode = os.FileMode(int(rt.ToNumber(flags[1])))
	}
	f, err := os.OpenFile(PathArg(path), OpenFlags(flag), mode)
	rt.ThrowGo(err)
	return RegisterFile(f)
}

func CloseSync(fd float64) {
	f := fdFile(fd)
	delete(fds, int(fd))
	rt.ThrowGo(f.Close())
}

func FsyncSync(fd float64) { rt.ThrowGo(fdFile(fd).Sync()) }

// ReadSync reads into buffer[offset:offset+length] at position (or the
// current offset when position is null) and returns the bytes read.
func ReadSync(fd float64, buffer rt.Value, args ...rt.Value) float64 {
	b, ok := buffer.(*rt.Bytes)
	if !ok {
		rt.Throw(rt.NewTypeError("The \"buffer\" argument must be an instance of Buffer, TypedArray, or DataView."))
	}
	offset, length := 0, len(b.Data)
	var position rt.Value = rt.Null
	if len(args) == 1 && !rt.IsNullish(args[0]) {
		if _, isNum := args[0].(float64); !isNum {
			// readSync(fd, buffer, { offset, length, position })
			if v := rt.GetProp(args[0], "offset"); !rt.IsNullish(v) {
				offset = int(rt.ToNumber(v))
			}
			length = len(b.Data) - offset
			if v := rt.GetProp(args[0], "length"); !rt.IsNullish(v) {
				length = int(rt.ToNumber(v))
			}
			position = rt.GetProp(args[0], "position")
			args = nil
		}
	}
	if len(args) > 0 && !rt.IsNullish(args[0]) {
		offset = int(rt.ToNumber(args[0]))
		length = len(b.Data) - offset
	}
	if len(args) > 1 && !rt.IsNullish(args[1]) {
		length = int(rt.ToNumber(args[1]))
	}
	if len(args) > 2 {
		position = args[2]
	}
	if offset+length > len(b.Data) {
		length = len(b.Data) - offset
	}
	if length <= 0 {
		return 0
	}
	f := fdFile(fd)
	var n int
	var err error
	if rt.IsNullish(position) || rt.ToNumber(position) < 0 {
		n, err = f.Read(b.Data[offset : offset+length])
	} else {
		n, err = f.ReadAt(b.Data[offset:offset+length], int64(rt.ToNumber(position)))
	}
	if err == io.EOF {
		err = nil
	}
	rt.ThrowGo(err)
	return float64(n)
}

func WriteSync(fd float64, data rt.Value, args ...rt.Value) float64 {
	raw := DataBytes(data)
	if b, ok := data.(*rt.Bytes); ok && len(args) > 0 {
		if _, isNum := args[0].(float64); isNum {
			offset := int(rt.ToNumber(args[0]))
			length := len(b.Data) - offset
			if len(args) > 1 && !rt.IsNullish(args[1]) {
				length = int(rt.ToNumber(args[1]))
			}
			raw = b.Data[offset : offset+length]
		}
	}
	n, err := fdFile(fd).Write(raw)
	rt.ThrowGo(err)
	return float64(n)
}

func FtruncateSync(fd float64, length ...float64) {
	n := 0.0
	if len(length) > 0 {
		n = length[0]
	}
	rt.ThrowGo(fdFile(fd).Truncate(int64(n)))
}
