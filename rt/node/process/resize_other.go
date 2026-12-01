//go:build !unix

package process

import "os"

func notifyResize(ch chan os.Signal) {}
