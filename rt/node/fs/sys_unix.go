//go:build !windows

package fs

import (
	"os"
	"syscall"
)

func fillSys(s *Stats, info os.FileInfo) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return
	}
	s.Dev, s.Ino, s.Nlink = float64(st.Dev), float64(st.Ino), float64(st.Nlink)
	s.Uid, s.Gid = float64(st.Uid), float64(st.Gid)
	s.Blksize, s.Blocks = float64(st.Blksize), float64(st.Blocks)
	s.Mode = float64(st.Mode)
	at, ct := statTimes(st)
	s.AtimeMs, s.CtimeMs = at, ct
}

func accessMode(path string, _ os.FileInfo, mode int) error {
	if mode == F_OK {
		return nil
	}
	if err := syscall.Access(path, uint32(mode)); err != nil {
		return &os.PathError{Op: "access", Path: path, Err: err}
	}
	return nil
}
