//go:build !unix

package childprocess

import (
	"os/exec"
	"syscall"
)

const (
	sigUSR1  = syscall.Signal(10)
	sigUSR2  = syscall.Signal(12)
	sigWINCH = syscall.Signal(28)
	sigCONT  = syscall.Signal(18)
	sigSTOP  = syscall.Signal(19)
	sigTSTP  = syscall.Signal(20)
)

func setProcAttr(cmd *exec.Cmd, detached bool) {}
