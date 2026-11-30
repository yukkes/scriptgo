//go:build !windows

package childprocess

import (
	"os"
	"os/exec"
	"syscall"
)

func shellPath() string { return "/bin/sh" }
func shellFlag() string { return "-c" }

func setDetached(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

var signals = map[string]syscall.Signal{
	"SIGHUP": syscall.SIGHUP, "SIGINT": syscall.SIGINT, "SIGQUIT": syscall.SIGQUIT,
	"SIGKILL": syscall.SIGKILL, "SIGTERM": syscall.SIGTERM, "SIGUSR1": syscall.SIGUSR1,
	"SIGUSR2": syscall.SIGUSR2, "SIGPIPE": syscall.SIGPIPE, "SIGALRM": syscall.SIGALRM,
	"SIGCONT": syscall.SIGCONT, "SIGSTOP": syscall.SIGSTOP, "SIGTSTP": syscall.SIGTSTP,
	"SIGWINCH": syscall.SIGWINCH, "SIGABRT": syscall.SIGABRT,
}

func signalName(n int) string {
	for name, s := range signals {
		if int(s) == n {
			return name
		}
	}
	return "SIGTERM"
}

func sendSignal(p *os.Process, name string) error {
	s, ok := signals[name]
	if !ok {
		s = syscall.SIGTERM
	}
	return p.Signal(s)
}

// exitStatus returns the exit code, or the terminating signal's name.
func exitStatus(cmd *exec.Cmd, err error) (float64, string) {
	if cmd.ProcessState == nil {
		return -1, ""
	}
	if ws, ok := cmd.ProcessState.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return 0, signalName(int(ws.Signal()))
	}
	return float64(cmd.ProcessState.ExitCode()), ""
}
