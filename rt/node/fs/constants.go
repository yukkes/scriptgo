package fs

import (
	"os"
	"scriptgo/rt"
	"syscall"
)

// Access and copy mode flags (fs.constants).
const (
	F_OK          = 0
	X_OK          = 1
	W_OK          = 2
	R_OK          = 4
	COPYFILE_EXCL = 1
)

var errIsDir = syscall.EISDIR

// ConstantsNS is fs.constants.
type ConstantsNS struct {
	F_OK, R_OK, W_OK, X_OK                                                 float64
	COPYFILE_EXCL, COPYFILE_FICLONE, COPYFILE_FICLONE_FORCE                float64
	O_RDONLY, O_WRONLY, O_RDWR, O_CREAT, O_EXCL, O_TRUNC, O_APPEND, O_SYNC float64
	S_IFMT, S_IFREG, S_IFDIR, S_IFLNK                                      float64
}

func (c *ConstantsNS) GetField(name string) (rt.Value, bool) {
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

func (c *ConstantsNS) SetField(string, rt.Value) bool { return false }

var Constants = &ConstantsNS{
	F_OK: F_OK, R_OK: R_OK, W_OK: W_OK, X_OK: X_OK,
	COPYFILE_EXCL: COPYFILE_EXCL, COPYFILE_FICLONE: 2, COPYFILE_FICLONE_FORCE: 4,
	O_RDONLY: float64(os.O_RDONLY), O_WRONLY: float64(os.O_WRONLY), O_RDWR: float64(os.O_RDWR),
	O_CREAT: float64(os.O_CREATE), O_EXCL: float64(os.O_EXCL), O_TRUNC: float64(os.O_TRUNC),
	O_APPEND: float64(os.O_APPEND), O_SYNC: float64(os.O_SYNC),
	S_IFMT: 0o170000, S_IFREG: 0o100000, S_IFDIR: 0o040000, S_IFLNK: 0o120000,
}
