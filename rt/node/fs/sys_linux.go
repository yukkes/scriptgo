//go:build linux

package fs

import "syscall"

func statTimes(st *syscall.Stat_t) (atime, ctime float64) {
	return float64(st.Atim.Nano()) / 1e6, float64(st.Ctim.Nano()) / 1e6
}
