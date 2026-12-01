package rt

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"syscall"
)

// errnoNames maps the errno values Node reports by name (err.code).
var errnoNames = map[syscall.Errno][2]string{
	syscall.ENOENT:       {"ENOENT", "no such file or directory"},
	syscall.EEXIST:       {"EEXIST", "file already exists"},
	syscall.EACCES:       {"EACCES", "permission denied"},
	syscall.EPERM:        {"EPERM", "operation not permitted"},
	syscall.ENOTDIR:      {"ENOTDIR", "not a directory"},
	syscall.EISDIR:       {"EISDIR", "illegal operation on a directory"},
	syscall.ENOTEMPTY:    {"ENOTEMPTY", "directory not empty"},
	syscall.EBUSY:        {"EBUSY", "resource busy or locked"},
	syscall.EMFILE:       {"EMFILE", "too many open files"},
	syscall.EXDEV:        {"EXDEV", "cross-device link not permitted"},
	syscall.EINVAL:       {"EINVAL", "invalid argument"},
	syscall.ELOOP:        {"ELOOP", "too many symbolic links encountered"},
	syscall.ENAMETOOLONG: {"ENAMETOOLONG", "name too long"},
	syscall.EAGAIN:       {"EAGAIN", "resource temporarily unavailable"},
	syscall.EPIPE:        {"EPIPE", "broken pipe"},
	syscall.ECONNREFUSED: {"ECONNREFUSED", "connection refused"},
	syscall.ECONNRESET:   {"ECONNRESET", "connection reset by peer"},
	syscall.ETIMEDOUT:    {"ETIMEDOUT", "connection timed out"},
	syscall.EROFS:        {"EROFS", "read-only file system"},
	syscall.ENOSPC:       {"ENOSPC", "no space left on device"},
	syscall.EBADF:        {"EBADF", "bad file descriptor"},
	syscall.EADDRINUSE:   {"EADDRINUSE", "address already in use"},
}

// nodeSyscall names the libuv operation Node reports for a Go os operation.
var nodeSyscall = map[string]string{
	"open": "open", "stat": "stat", "lstat": "lstat", "mkdir": "mkdir", "remove": "unlink",
	"unlinkat": "unlink", "rename": "rename", "readlink": "readlink", "symlink": "symlink",
	"chmod": "chmod", "readdirent": "scandir", "readdir": "scandir", "fdopendir": "scandir",
	"realpath": "realpath", "link": "link", "chdir": "chdir", "rmdir": "rmdir", "utimes": "utime",
	"truncate": "ftruncate", "copyfile": "copyfile",
}

// ErrorFromGo converts a Go error into the JavaScript error Node would raise:
// a filesystem or system error carries code, errno, syscall and path, so
// `err.code === "ENOENT"` checks behave as in Node.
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
		}
	}
	names, known := errnoNames[errno]
	if !known {
		var ee *exec.Error
		if errors.As(err, &ee) && errors.Is(ee.Err, exec.ErrNotFound) {
			e := NewError("spawn " + ee.Name + " ENOENT")
			e.Code = "ENOENT"
			e.SetField("errno", -float64(syscall.ENOENT))
			e.SetField("syscall", "spawn "+ee.Name)
			e.SetField("path", ee.Name)
			return e
		}
		return NewError(err.Error())
	}
	op, path, path2 := "", "", ""
	var pe *fs.PathError
	var le *os.LinkError
	var se *os.SyscallError
	switch {
	case errors.As(err, &pe):
		op, path = pe.Op, pe.Path
	case errors.As(err, &le):
		op, path, path2 = le.Op, le.Old, le.New
	case errors.As(err, &se):
		op = se.Syscall
	}
	if s, ok := nodeSyscall[op]; ok {
		op = s
	}
	msg := names[0] + ": " + names[1]
	if op != "" {
		msg += ", " + op
	}
	if path != "" {
		msg += " '" + path + "'"
		if path2 != "" {
			msg += " -> '" + path2 + "'"
		}
	}
	e := NewError(msg)
	e.Code = names[0]
	e.SetField("errno", -float64(errno))
	if op != "" {
		e.SetField("syscall", op)
	}
	if path != "" {
		e.SetField("path", path)
	}
	if path2 != "" {
		e.SetField("dest", path2)
	}
	return e
}

// ListenError is the error Node's server.listen() emits: "listen
// EADDRINUSE: address already in use 127.0.0.1:8080" with code, errno,
// syscall, address and port.
func ListenError(err error, host string, port float64) *Error {
	var errno syscall.Errno
	names, known := [2]string{}, false
	if errors.As(err, &errno) {
		names, known = errnoNames[errno]
	}
	if !known {
		return ErrorFromGo(err)
	}
	e := NewError("listen " + names[0] + ": " + names[1] + " " + host + ":" + NumberToString(port))
	e.Code = names[0]
	e.SetField("errno", -float64(errno))
	e.SetField("syscall", "listen")
	e.SetField("address", host)
	e.SetField("port", port)
	return e
}
