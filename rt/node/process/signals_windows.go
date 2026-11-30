//go:build windows

package process

import "os"

var sigwinch, sigusr1, sigusr2, sigcont, sigtstp os.Signal
