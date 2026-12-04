//go:build unix && !linux

package fs

import (
	"os"
	"syscall"
)

const (
	oNoFollow  = syscall.O_NOFOLLOW
	oDirectory = syscall.O_DIRECTORY
)

func fillSys(s *Stats, info os.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return false
	}
	s.Dev, s.Ino, s.Mode, s.Nlink = float64(st.Dev), float64(st.Ino), float64(st.Mode), float64(st.Nlink)
	s.Uid, s.Gid = float64(st.Uid), float64(st.Gid)
	return true
}

func sysAccess(path string, mode int) error {
	return syscall.Access(path, uint32(mode))
}
