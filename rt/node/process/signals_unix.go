//go:build !windows

package process

import "syscall"

var (
	sigwinch = syscall.SIGWINCH
	sigusr1  = syscall.SIGUSR1
	sigusr2  = syscall.SIGUSR2
	sigcont  = syscall.SIGCONT
	sigtstp  = syscall.SIGTSTP
)
