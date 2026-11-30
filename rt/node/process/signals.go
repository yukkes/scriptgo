package process

import (
	"os"
	"os/signal"
	"strings"
	"syscall"

	"scriptgo/rt"
)

var signalNames = map[string]os.Signal{
	"SIGINT":   syscall.SIGINT,
	"SIGTERM":  syscall.SIGTERM,
	"SIGHUP":   syscall.SIGHUP,
	"SIGQUIT":  syscall.SIGQUIT,
	"SIGWINCH": sigwinch,
	"SIGUSR1":  sigusr1,
	"SIGUSR2":  sigusr2,
	"SIGCONT":  sigcont,
	"SIGTSTP":  sigtstp,
}

var watchedSignals = map[string]*rt.Handle{}

// watchSignal starts delivering OS signal event to process listeners. Like
// Node, a signal listener does not keep the process alive.
func watchSignal(event string) {
	if !strings.HasPrefix(event, "SIG") {
		return
	}
	sig, ok := signalNames[event]
	if !ok || sig == nil {
		return
	}
	if _, ok := watchedSignals[event]; ok {
		return
	}
	h := rt.NewHandle()
	h.Unref()
	watchedSignals[event] = h
	ch := make(chan os.Signal, 4)
	signal.Notify(ch, sig)
	go func() {
		for range ch {
			h.Post(func() {
				if emitter.ListenerCount(event) == 0 {
					// Default action once every listener is gone.
					if event == "SIGINT" || event == "SIGTERM" || event == "SIGHUP" {
						os.Exit(128 + signalNumber(sig))
					}
					return
				}
				emitter.Emit(event, event)
			})
		}
	}()
}

func signalNumber(s os.Signal) int {
	if n, ok := s.(syscall.Signal); ok {
		return int(n)
	}
	return 1
}
