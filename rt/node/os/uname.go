package nodeos

import (
	"os"
	"strings"
)

func procValue(name string) string {
	b, err := os.ReadFile("/proc/sys/kernel/" + name)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func kernelRelease() string { return procValue("osrelease") }
func kernelVersion() string { return procValue("version") }
