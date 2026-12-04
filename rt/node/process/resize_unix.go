//go:build unix

package process

import (
	"os"
	"os/signal"
	"syscall"
)

func notifyResize(ch chan os.Signal) { signal.Notify(ch, syscall.SIGWINCH) }

func signalByName(name string) (os.Signal, bool) {
	switch name {
	case "SIGWINCH":
		return syscall.SIGWINCH, true
	case "SIGINT":
		return syscall.SIGINT, true
	case "SIGKILL":
		return syscall.SIGKILL, true
	case "SIGHUP":
		return syscall.SIGHUP, true
	case "SIGUSR1":
		return syscall.SIGUSR1, true
	case "SIGUSR2":
		return syscall.SIGUSR2, true
	case "SIGTERM":
		return syscall.SIGTERM, true
	}
	return nil, false
}
