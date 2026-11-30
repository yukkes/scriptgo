//go:build !linux

package nodeos

import "os/exec"

func osRelease() string {
	out, err := exec.Command("uname", "-r").Output()
	if err != nil {
		return ""
	}
	return string(trimNL(out))
}

func osVersion() string {
	out, err := exec.Command("uname", "-v").Output()
	if err != nil {
		return ""
	}
	return string(trimNL(out))
}

func trimNL(b []byte) []byte {
	for len(b) > 0 && (b[len(b)-1] == '\n' || b[len(b)-1] == '\r') {
		b = b[:len(b)-1]
	}
	return b
}

func totalMem() float64 { return 0 }
