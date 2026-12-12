package model

// WorkerInterruption is a runtime observation that an admitted worker stopped.
type WorkerInterruption uint8

const (
	WorkerCrash WorkerInterruption = iota + 1
	LostSession
	MachineSleep
)

func (i WorkerInterruption) Code() string {
	switch i {
	case WorkerCrash:
		return "worker_crash"
	case LostSession:
		return "lost_session"
	case MachineSleep:
		return "machine_sleep"
	default:
		return ""
	}
}

func (i WorkerInterruption) Error() string {
	switch i {
	case WorkerCrash:
		return "worker crashed"
	case LostSession:
		return "worker session was lost"
	case MachineSleep:
		return "machine sleep interrupted the worker"
	default:
		return "unknown worker interruption"
	}
}
