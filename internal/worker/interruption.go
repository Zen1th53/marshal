package worker

import (
	"os"
	"runtime"
	"syscall"
	"time"

	"github.com/Zen1th53/marshal/internal/model"
)

// ProcessInterruption classifies a real signal exit. Callers must exclude
// exits they requested themselves, including cancellation and deadlines.
func ProcessInterruption(state *os.ProcessState, sleepAtStart time.Duration) model.WorkerInterruption {
	if state == nil {
		return 0
	}
	status, ok := state.Sys().(syscall.WaitStatus)
	if !ok {
		return 0
	}
	signal := status.Signal()
	if !status.Signaled() {
		if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
			return 0
		}
		// The process supervisor reaps its child and returns the
		// child's signal as a conventional 128+signal exit status.
		signal = syscall.Signal(state.ExitCode() - 128)
		switch signal {
		case syscall.SIGHUP, syscall.SIGQUIT, syscall.SIGILL, syscall.SIGABRT, syscall.SIGFPE,
			syscall.SIGKILL, syscall.SIGBUS, syscall.SIGSEGV, syscall.SIGPIPE, syscall.SIGTERM:
		default:
			return 0
		}
	}
	if slept := HostSleepTime(); sleepAtStart >= 0 && slept-sleepAtStart >= time.Second {
		return model.MachineSleep
	}
	if signal == syscall.SIGHUP {
		return model.LostSession
	}
	return model.WorkerCrash
}
