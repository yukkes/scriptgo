//go:build !linux

package fs

import "syscall"

func fillSys(s *Stats, st *syscall.Stat_t) {
	s.Mode, s.Uid, s.Gid = float64(st.Mode), float64(st.Uid), float64(st.Gid)
}
