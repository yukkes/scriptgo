// Package fs implements Node.js node:fs.
package fs

import (
	"errors"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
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
	Mtime       *rt.Date
	Atime       *rt.Date
	Ctime       *rt.Date
	Birthtime   *rt.Date
	isDir       bool
	isFile      bool
	isLink      bool
}

func (s *Stats) IsDirectory() bool       { return s.isDir }
func (s *Stats) IsFile() bool            { return s.isFile }
func (s *Stats) IsSymbolicLink() bool    { return s.isLink }
func (s *Stats) IsFIFO() bool            { return uint32(s.Mode)&syscall.S_IFMT == syscall.S_IFIFO }
func (s *Stats) IsSocket() bool          { return uint32(s.Mode)&syscall.S_IFMT == syscall.S_IFSOCK }
func (s *Stats) IsCharacterDevice() bool { return uint32(s.Mode)&syscall.S_IFMT == syscall.S_IFCHR }
func (s *Stats) IsBlockDevice() bool     { return uint32(s.Mode)&syscall.S_IFMT == syscall.S_IFBLK }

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
	case "mtime":
		return s.Mtime, true
	case "atime":
		return s.Atime, true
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
		return s.IsFIFO(), true
	case "isSocket":
		return s.IsSocket(), true
	case "isCharacterDevice":
		return s.IsCharacterDevice(), true
	case "isBlockDevice":
		return s.IsBlockDevice(), true
	}
	return nil, false
}

func msOf(t time.Time) float64 { return float64(t.UnixNano()) / 1e6 }

// StatsFromFileInfo converts an os.FileInfo into a Node.js Stats value.
func StatsFromFileInfo(info os.FileInfo) *Stats {
	mode := info.Mode()
	s := &Stats{
		Size:    float64(info.Size()),
		MtimeMs: msOf(info.ModTime()),
		isDir:   info.IsDir(),
		isFile:  mode.IsRegular(),
		isLink:  mode&os.ModeSymlink != 0,
	}
	s.AtimeMs, s.CtimeMs, s.BirthtimeMs = s.MtimeMs, s.MtimeMs, s.MtimeMs
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		fillSys(s, st)
	} else {
		s.Mode = float64(mode.Perm())
		switch {
		case s.isDir:
			s.Mode += syscall.S_IFDIR
		case s.isLink:
			s.Mode += syscall.S_IFLNK
		case s.isFile:
			s.Mode += syscall.S_IFREG
		}
	}
	s.Mtime = rt.NewDate(s.MtimeMs)
	s.Atime = rt.NewDate(s.AtimeMs)
	s.Ctime = rt.NewDate(s.CtimeMs)
	s.Birthtime = rt.NewDate(s.BirthtimeMs)
	return s
}

func toStats(info os.FileInfo) *Stats { return StatsFromFileInfo(info) }

// PathOf converts a Node path argument (string, Buffer or file: URL) to a
// filesystem path.
func PathOf(v rt.Value) string {
	switch x := v.(type) {
	case string:
		return x
	case *rt.Bytes:
		return string(x.Data)
	case nil:
		return ""
	}
	if rt.IsNullish(v) {
		rt.Throw(rt.NewTypeError("The \"path\" argument must be of type string or an instance of Buffer or URL. Received " + rt.ToString(v)))
	}
	if proto := rt.GetProp(v, "protocol"); proto == "file:" {
		p, err := url.PathUnescape(rt.ToString(rt.GetProp(v, "pathname")))
		if err == nil {
			return p
		}
	}
	return rt.ToString(v)
}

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

// ModeOf parses a Node file mode (number or octal string).
func ModeOf(v rt.Value, def os.FileMode) os.FileMode {
	if rt.IsNullish(v) {
		return def
	}
	if s, ok := v.(string); ok {
		if n, err := strconv.ParseUint(s, 8, 32); err == nil {
			return os.FileMode(n)
		}
		return def
	}
	return os.FileMode(uint32(rt.ToNumber(v)))
}

// BytesOf converts write data (string, Buffer, typed array) to bytes.
func BytesOf(data rt.Value, encoding string) []byte {
	switch x := data.(type) {
	case string:
		if encoding != "" && encoding != "utf8" && encoding != "utf-8" {
			return rt.BufferFrom(x, encoding).Data
		}
		return []byte(rt.UTF8(x))
	case *rt.Bytes:
		return x.Data
	default:
		return []byte(rt.ToString(data))
	}
}

// FlagsOf converts Node open flags ("r", "w", "wx", "a+", or a number) to
// os.OpenFile flags.
func FlagsOf(v rt.Value, def string) int {
	if f, ok := v.(float64); ok {
		return int(f)
	}
	s := def
	if !rt.IsNullish(v) {
		s = rt.ToString(v)
	}
	switch s {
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
	rt.Throw(rt.NewTypeError("Invalid value in flags: " + s))
	return 0
}

func throw(err error) {
	if err != nil {
		rt.Throw(rt.ErrorFromGo(err))
	}
}

// ---- file descriptors ----------------------------------------------------

var (
	fdMu  sync.Mutex
	files = map[int]*os.File{}
)

func register(f *os.File) float64 {
	fdMu.Lock()
	defer fdMu.Unlock()
	fd := int(f.Fd())
	files[fd] = f
	return float64(fd)
}

// FileOf returns the *os.File for a descriptor opened through fs (or a
// standard stream).
func FileOf(fd float64) *os.File {
	fdMu.Lock()
	f := files[int(fd)]
	fdMu.Unlock()
	if f != nil {
		return f
	}
	switch int(fd) {
	case 0:
		return os.Stdin
	case 1:
		return os.Stdout
	case 2:
		return os.Stderr
	}
	return os.NewFile(uintptr(int(fd)), "fd"+strconv.Itoa(int(fd)))
}

func OpenSync(path rt.Value, flags ...rt.Value) float64 {
	fl := rt.Value(rt.Undefined)
	mode := rt.Value(rt.Undefined)
	if len(flags) > 0 {
		fl = flags[0]
	}
	if len(flags) > 1 {
		mode = flags[1]
	}
	f, err := os.OpenFile(PathOf(path), FlagsOf(fl, "r"), ModeOf(mode, 0o666))
	throw(err)
	return register(f)
}

func CloseSync(fd float64) {
	fdMu.Lock()
	f := files[int(fd)]
	delete(files, int(fd))
	fdMu.Unlock()
	if f == nil {
		throw(&fs.PathError{Op: "close", Err: syscall.EBADF})
	}
	throw(f.Close())
}

// ReadSync is fs.readSync(fd, buffer, offset?, length?, position?).
func ReadSync(fd float64, buffer *rt.Bytes, args ...rt.Value) float64 {
	offset, length := 0, len(buffer.Data)
	position := rt.Value(rt.Null)
	if len(args) == 1 && !rt.IsNullish(args[0]) {
		if _, isNum := args[0].(float64); !isNum {
			// readSync(fd, buffer, { offset, length, position })
			if o := rt.GetProp(args[0], "offset"); !rt.IsNullish(o) {
				offset = int(rt.ToNumber(o))
			}
			if l := rt.GetProp(args[0], "length"); !rt.IsNullish(l) {
				length = int(rt.ToNumber(l))
			} else {
				length = len(buffer.Data) - offset
			}
			position = rt.GetProp(args[0], "position")
			args = nil
		}
	}
	if len(args) > 0 && !rt.IsNullish(args[0]) {
		offset = int(rt.ToNumber(args[0]))
		length = len(buffer.Data) - offset
	}
	if len(args) > 1 && !rt.IsNullish(args[1]) {
		length = int(rt.ToNumber(args[1]))
	}
	if len(args) > 2 {
		position = args[2]
	}
	if offset < 0 || offset > len(buffer.Data) || length < 0 || offset+length > len(buffer.Data) {
		rt.Throw(rt.NewRangeError("The value of \"length\" is out of range."))
	}
	f := FileOf(fd)
	var n int
	var err error
	if rt.IsNullish(position) || rt.ToNumber(position) < 0 {
		n, err = f.Read(buffer.Data[offset : offset+length])
	} else {
		n, err = f.ReadAt(buffer.Data[offset:offset+length], int64(rt.ToNumber(position)))
	}
	if err != nil && !errors.Is(err, io.EOF) {
		throw(err)
	}
	return float64(n)
}

// WriteSync is fs.writeSync(fd, data, ...).
func WriteSync(fd float64, data rt.Value, _ ...rt.Value) float64 {
	n, err := FileOf(fd).Write(BytesOf(data, ""))
	throw(err)
	return float64(n)
}

func FsyncSync(fd float64) { throw(FileOf(fd).Sync()) }

func FstatSync(fd float64, _ ...rt.Value) *Stats {
	info, err := FileOf(fd).Stat()
	throw(err)
	return toStats(info)
}

// ---- whole-file operations ---------------------------------------------------

func ReadFileSync(path rt.Value, opts ...rt.Value) rt.Value {
	var data []byte
	var err error
	if fd, isFd := path.(float64); isFd {
		data, err = io.ReadAll(FileOf(fd))
	} else {
		data, err = os.ReadFile(PathOf(path))
	}
	throw(err)
	if enc := encodingOf(opts...); enc != "" && enc != "buffer" {
		return rt.BytesFromSlice(data, true).ToString(enc)
	}
	return rt.BytesFromSlice(data, true)
}

// WriteFile writes data to path (or descriptor) the way fs.writeFile does,
// honoring the flag, mode and encoding options.
func WriteFile(path rt.Value, data rt.Value, opts []rt.Value, defFlag string) error {
	raw := BytesOf(data, encodingOf(opts...))
	if fd, isFd := path.(float64); isFd {
		_, err := FileOf(fd).Write(raw)
		return err
	}
	f, err := os.OpenFile(PathOf(path), FlagsOf(optProp(opts, "flag"), defFlag), ModeOf(optProp(opts, "mode"), 0o666))
	if err != nil {
		return err
	}
	_, err = f.Write(raw)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

func WriteFileSync(path rt.Value, data rt.Value, opts ...rt.Value) {
	throw(WriteFile(path, data, opts, "w"))
}

func AppendFileSync(path rt.Value, data rt.Value, opts ...rt.Value) {
	throw(WriteFile(path, data, opts, "a"))
}

func ExistsSync(path rt.Value) bool {
	if rt.IsNullish(path) {
		return false
	}
	_, err := os.Stat(PathOf(path))
	return err == nil
}

// Access mode constants (fs.constants).
const (
	F_OK = 0
	X_OK = 1
	W_OK = 2
	R_OK = 4
)

// Access checks mode bits like access(2).
func Access(path string, mode int) error {
	return syscall.Access(path, uint32(mode))
}

func AccessSync(path rt.Value, mode ...float64) {
	m := F_OK
	if len(mode) > 0 {
		m = int(mode[0])
	}
	p := PathOf(path)
	if err := Access(p, m); err != nil {
		throw(&fs.PathError{Op: "access", Path: p, Err: err})
	}
}

func MkdirSync(path rt.Value, opts ...rt.Value) rt.Value {
	p := PathOf(path)
	recursive := rt.Truthy(optProp(opts, "recursive"))
	mode := ModeOf(optProp(opts, "mode"), 0o777)
	if f, ok := firstNumber(opts); ok {
		mode = os.FileMode(uint32(f))
	}
	if !recursive {
		throw(os.Mkdir(p, mode))
		return rt.Undefined
	}
	first := firstMissing(p)
	throw(os.MkdirAll(p, mode))
	if first == "" {
		return rt.Undefined
	}
	return first
}

func firstNumber(opts []rt.Value) (float64, bool) {
	if len(opts) > 0 {
		if f, ok := opts[0].(float64); ok {
			return f, true
		}
	}
	return 0, false
}

// firstMissing is the first directory mkdir -p would create, or "".
func firstMissing(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		return ""
	}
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
	return first
}

func MkdtempSync(prefix string, _ ...rt.Value) string {
	dir, base := filepath.Dir(prefix), filepath.Base(prefix)
	if strings.HasSuffix(prefix, string(filepath.Separator)) {
		dir, base = prefix, ""
	}
	p, err := os.MkdirTemp(dir, base+"*")
	throw(err)
	return p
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

// ReadDir lists a directory the way fs.readdir does: names (or Dirents) in
// the order the directory yields them, sorted for determinism like libuv's
// scandir.
func ReadDir(path string, opts []rt.Value) (rt.Value, error) {
	entries, err := os.ReadDir(path)
	if err != nil {
		return nil, err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	if rt.Truthy(optProp(opts, "withFileTypes")) {
		out := make([]rt.Value, len(entries))
		for i, e := range entries {
			mode := e.Type()
			out[i] = &Dirent{
				Name:       e.Name(),
				ParentPath: path,
				Path:       path,
				isDir:      e.IsDir(),
				isFile:     mode.IsRegular(),
				isLink:     mode&os.ModeSymlink != 0,
			}
		}
		return rt.NewArray(out...), nil
	}
	out := make([]string, len(entries))
	for i, e := range entries {
		out[i] = e.Name()
	}
	return rt.FromSlice(out), nil
}

func ReaddirSync(path rt.Value, opts ...rt.Value) rt.Value {
	p := PathOf(path)
	v, err := ReadDir(p, opts)
	if err != nil {
		throw(&fs.PathError{Op: "scandir", Path: p, Err: unwrapErrno(err)})
	}
	return v
}

func unwrapErrno(err error) error {
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return errno
	}
	return err
}

func statOpts(info os.FileInfo, err error, opts []rt.Value) *Stats {
	if err != nil {
		if rt.IsUndefined(optProp(opts, "throwIfNoEntry")) || rt.Truthy(optProp(opts, "throwIfNoEntry")) || !errors.Is(err, fs.ErrNotExist) {
			throw(err)
		}
		return nil
	}
	return toStats(info)
}

func StatSync(path rt.Value, opts ...rt.Value) *Stats {
	info, err := os.Stat(PathOf(path))
	return statOpts(info, err, opts)
}

func LstatSync(path rt.Value, opts ...rt.Value) *Stats {
	info, err := os.Lstat(PathOf(path))
	return statOpts(info, err, opts)
}

func UnlinkSync(path rt.Value) {
	p := PathOf(path)
	if info, err := os.Lstat(p); err == nil && info.IsDir() {
		throw(&fs.PathError{Op: "unlink", Path: p, Err: syscall.EISDIR})
	}
	throw(os.Remove(p))
}

func RmdirSync(path rt.Value, _ ...rt.Value) { throw(syscall.Rmdir(PathOf(path))) }

// Rm removes path like fs.rm with the recursive and force options.
func Rm(p string, opts []rt.Value) error {
	recursive, force := rt.Truthy(optProp(opts, "recursive")), rt.Truthy(optProp(opts, "force"))
	info, err := os.Lstat(p)
	if err != nil {
		if force && errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	if info.IsDir() {
		if !recursive {
			return &fs.PathError{Op: "rm", Path: p, Err: syscall.EISDIR}
		}
		return os.RemoveAll(p)
	}
	return os.Remove(p)
}

func RmSync(path rt.Value, opts ...rt.Value) { throw(Rm(PathOf(path), opts)) }

func RenameSync(oldPath, newPath rt.Value) { throw(os.Rename(PathOf(oldPath), PathOf(newPath))) }

// COPYFILE_EXCL makes copyFile fail when the destination exists.
const COPYFILE_EXCL = 1

// CopyFile copies src to dst keeping the source's permission bits.
func CopyFile(src, dst string, mode int) error {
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
	if mode&COPYFILE_EXCL != 0 {
		flags |= os.O_EXCL
	}
	out, err := os.OpenFile(dst, flags, info.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err = io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func CopyFileSync(src, dst rt.Value, mode ...float64) {
	m := 0
	if len(mode) > 0 {
		m = int(mode[0])
	}
	throw(CopyFile(PathOf(src), PathOf(dst), m))
}

func RealpathSync(path rt.Value, _ ...rt.Value) string {
	p, err := filepath.EvalSymlinks(PathOf(path))
	throw(err)
	abs, err := filepath.Abs(p)
	if err != nil {
		return p
	}
	return abs
}

func ReadlinkSync(path rt.Value, _ ...rt.Value) string {
	p, err := os.Readlink(PathOf(path))
	throw(err)
	return p
}

func SymlinkSync(target, path rt.Value, _ ...rt.Value) {
	throw(os.Symlink(PathOf(target), PathOf(path)))
}

func ChmodSync(path rt.Value, mode rt.Value) {
	throw(os.Chmod(PathOf(path), ModeOf(mode, 0)))
}

func UtimesSync(path rt.Value, atime, mtime rt.Value) {
	toTime := func(v rt.Value) time.Time {
		if d, ok := v.(*rt.Date); ok {
			return time.UnixMilli(int64(d.GetTime()))
		}
		return time.UnixMilli(int64(rt.ToNumber(v) * 1000))
	}
	throw(os.Chtimes(PathOf(path), toTime(atime), toTime(mtime)))
}

func TruncateSync(path rt.Value, length ...float64) {
	n := int64(0)
	if len(length) > 0 {
		n = int64(length[0])
	}
	throw(os.Truncate(PathOf(path), n))
}

// ConstantsT is fs.constants.
type ConstantsT struct {
	F_OK, R_OK, W_OK, X_OK                                         float64
	COPYFILE_EXCL, COPYFILE_FICLONE, COPYFILE_FICLONE_FORCE        float64
	O_RDONLY, O_WRONLY, O_RDWR, O_CREAT, O_EXCL, O_TRUNC, O_APPEND float64
	O_NOFOLLOW, O_SYNC, O_DIRECTORY                                float64
	S_IFMT, S_IFREG, S_IFDIR, S_IFLNK                              float64
}

// Constants is fs.constants.
var Constants = &ConstantsT{
	F_OK: F_OK, R_OK: R_OK, W_OK: W_OK, X_OK: X_OK,
	COPYFILE_EXCL: COPYFILE_EXCL, COPYFILE_FICLONE: 2, COPYFILE_FICLONE_FORCE: 4,
	O_RDONLY: float64(os.O_RDONLY), O_WRONLY: float64(os.O_WRONLY), O_RDWR: float64(os.O_RDWR),
	O_CREAT: float64(os.O_CREATE), O_EXCL: float64(os.O_EXCL), O_TRUNC: float64(os.O_TRUNC),
	O_APPEND: float64(os.O_APPEND), O_NOFOLLOW: float64(syscall.O_NOFOLLOW), O_SYNC: float64(os.O_SYNC),
	O_DIRECTORY: float64(syscall.O_DIRECTORY),
	S_IFMT:      syscall.S_IFMT, S_IFREG: syscall.S_IFREG, S_IFDIR: syscall.S_IFDIR, S_IFLNK: syscall.S_IFLNK,
}

func (c *ConstantsT) GetField(name string) (rt.Value, bool) {
	switch name {
	case "F_OK":
		return c.F_OK, true
	case "R_OK":
		return c.R_OK, true
	case "W_OK":
		return c.W_OK, true
	case "X_OK":
		return c.X_OK, true
	case "COPYFILE_EXCL":
		return c.COPYFILE_EXCL, true
	case "COPYFILE_FICLONE":
		return c.COPYFILE_FICLONE, true
	case "COPYFILE_FICLONE_FORCE":
		return c.COPYFILE_FICLONE_FORCE, true
	case "O_RDONLY":
		return c.O_RDONLY, true
	case "O_WRONLY":
		return c.O_WRONLY, true
	case "O_RDWR":
		return c.O_RDWR, true
	case "O_CREAT":
		return c.O_CREAT, true
	case "O_EXCL":
		return c.O_EXCL, true
	case "O_TRUNC":
		return c.O_TRUNC, true
	case "O_APPEND":
		return c.O_APPEND, true
	case "O_NOFOLLOW":
		return c.O_NOFOLLOW, true
	case "O_SYNC":
		return c.O_SYNC, true
	case "O_DIRECTORY":
		return c.O_DIRECTORY, true
	case "S_IFMT":
		return c.S_IFMT, true
	case "S_IFREG":
		return c.S_IFREG, true
	case "S_IFDIR":
		return c.S_IFDIR, true
	case "S_IFLNK":
		return c.S_IFLNK, true
	}
	return nil, false
}
func (c *ConstantsT) SetField(string, rt.Value) bool { return false }
