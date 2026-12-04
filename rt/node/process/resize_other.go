//go:build !unix

package process

import (
	"os"
	"syscall"
)

func notifyResize(ch chan os.Signal) {}

func signalByName(name string) (os.Signal, bool) {
	switch name {
	case "SIGINT":
		return syscall.SIGINT, true
	case "SIGKILL":
		return syscall.SIGKILL, true
	case "SIGHUP":
		return syscall.SIGHUP, true
	case "SIGTERM":
		return syscall.SIGTERM, true
	}
	return nil, false
}
