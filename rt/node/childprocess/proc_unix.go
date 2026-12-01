//go:build unix

package childprocess

import (
	"os/exec"
	"syscall"
)

const (
	sigUSR1  = syscall.SIGUSR1
	sigUSR2  = syscall.SIGUSR2
	sigWINCH = syscall.SIGWINCH
	sigCONT  = syscall.SIGCONT
	sigSTOP  = syscall.SIGSTOP
	sigTSTP  = syscall.SIGTSTP
)

// setProcAttr puts a detached child in its own process group (and session),
// so the parent can signal the whole group with process.kill(-pid).
func setProcAttr(cmd *exec.Cmd, detached bool) {
	if detached {
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	}
}
