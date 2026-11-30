//go:build windows

package childprocess

import (
	"os"
	"os/exec"
	"syscall"
)

func shellPath() string {
	if c := os.Getenv("ComSpec"); c != "" {
		return c
	}
	return "cmd.exe"
}
func shellFlag() string { return "/d /s /c" }

func setDetached(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x00000200} // CREATE_NEW_PROCESS_GROUP
}

func signalName(int) string { return "SIGTERM" }

func sendSignal(p *os.Process, _ string) error { return p.Kill() }

func exitStatus(cmd *exec.Cmd, _ error) (float64, string) {
	if cmd.ProcessState == nil {
		return -1, ""
	}
	return float64(cmd.ProcessState.ExitCode()), ""
}
