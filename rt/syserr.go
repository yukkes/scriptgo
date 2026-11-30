package rt

import (
	"errors"
	"io/fs"
	"os"
	"strings"
	"syscall"
)

// errnoInfo maps an errno to Node's code and libuv description.
var errnoInfo = map[syscall.Errno][2]string{
	syscall.ENOENT:       {"ENOENT", "no such file or directory"},
	syscall.EEXIST:       {"EEXIST", "file already exists"},
	syscall.EACCES:       {"EACCES", "permission denied"},
	syscall.EPERM:        {"EPERM", "operation not permitted"},
	syscall.ENOTDIR:      {"ENOTDIR", "not a directory"},
	syscall.EISDIR:       {"EISDIR", "illegal operation on a directory"},
	syscall.ENOTEMPTY:    {"ENOTEMPTY", "directory not empty"},
	syscall.EBUSY:        {"EBUSY", "resource busy or locked"},
	syscall.EXDEV:        {"EXDEV", "cross-device link not permitted"},
	syscall.ELOOP:        {"ELOOP", "too many symbolic links encountered"},
	syscall.EMFILE:       {"EMFILE", "too many open files"},
	syscall.EINVAL:       {"EINVAL", "invalid argument"},
	syscall.EBADF:        {"EBADF", "bad file descriptor"},
	syscall.EAGAIN:       {"EAGAIN", "resource temporarily unavailable"},
	syscall.ENOSPC:       {"ENOSPC", "no space left on device"},
	syscall.EROFS:        {"EROFS", "read-only file system"},
	syscall.EPIPE:        {"EPIPE", "broken pipe"},
	syscall.ENAMETOOLONG: {"ENAMETOOLONG", "name too long"},
	syscall.ECONNREFUSED: {"ECONNREFUSED", "connection refused"},
	syscall.ECONNRESET:   {"ECONNRESET", "connection reset by peer"},
	syscall.ETIMEDOUT:    {"ETIMEDOUT", "connection timed out"},
}

// nodeSyscall renames Go's operation names to the libuv syscall Node reports.
func nodeSyscall(op string) string {
	switch op {
	case "remove":
		return "unlink"
	case "readdirent", "readdir":
		return "scandir"
	case "mkdirat":
		return "mkdir"
	case "unlinkat":
		return "rmdir"
	}
	return op
}

// ErrorFromGo converts a Go error into a JavaScript Error. Operating-system
// errors become Node-style system errors carrying code, errno, syscall and
// path, e.g. "ENOENT: no such file or directory, open '/x'".
func ErrorFromGo(err error) *Error {
	if err == nil {
		return nil
	}
	var th *Thrown
	if errors.As(err, &th) {
		if e, ok := th.Value.(*Error); ok {
			return e
		}
		return NewError(ToString(th.Value))
	}
	var errno syscall.Errno
	if !errors.As(err, &errno) {
		switch {
		case errors.Is(err, fs.ErrNotExist):
			errno = syscall.ENOENT
		case errors.Is(err, fs.ErrExist):
			errno = syscall.EEXIST
		case errors.Is(err, fs.ErrPermission):
			errno = syscall.EACCES
		default:
			return NewError(err.Error())
		}
	}
	info, ok := errnoInfo[errno]
	if !ok {
		info = [2]string{"E" + strings.ToUpper(strings.ReplaceAll(errno.Error(), " ", "_")), errno.Error()}
	}
	op, path, dest := "", "", ""
	var pe *fs.PathError
	var le *os.LinkError
	var se *os.SyscallError
	switch {
	case errors.As(err, &pe):
		op, path = nodeSyscall(pe.Op), pe.Path
	case errors.As(err, &le):
		op, path, dest = nodeSyscall(le.Op), le.Old, le.New
	case errors.As(err, &se):
		op = nodeSyscall(se.Syscall)
	}
	msg := info[0] + ": " + info[1]
	if op != "" {
		msg += ", " + op
	}
	if path != "" {
		msg += " '" + path + "'"
	}
	if dest != "" {
		msg += " -> '" + dest + "'"
	}
	e := NewError(msg)
	e.Code = info[0]
	e.SetField("errno", -float64(errno))
	if op != "" {
		e.SetField("syscall", op)
	}
	if path != "" {
		e.SetField("path", path)
	}
	if dest != "" {
		e.SetField("dest", dest)
	}
	return e
}

// ThrowGo throws err (when non-nil) as a JavaScript exception.
func ThrowGo(err error) {
	if err != nil {
		Throw(ErrorFromGo(err))
	}
}
