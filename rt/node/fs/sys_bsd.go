//go:build darwin || freebsd || netbsd || openbsd

package fs

import "syscall"

func statTimes(st *syscall.Stat_t) (atime, ctime float64) {
	return float64(st.Atimespec.Nano()) / 1e6, float64(st.Ctimespec.Nano()) / 1e6
}
