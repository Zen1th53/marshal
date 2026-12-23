package processgroup

import (
	"os/exec"
	"runtime"
	"sync"
)

// starts carries work to the starter thread.
var starts = sync.OnceValue(func() chan<- func() {
	work := make(chan func())
	go func() {
		// Never unlocked, and the loop never ends, so the thread lives as long
		// as this process.
		runtime.LockOSThread()
		for do := range work {
			do()
		}
	}()
	return work
})

// Start starts a prepared command from the one thread that lives as long as
// this process. The Linux parent-death signal, which a sandbox around a
// provider also uses, fires when the starting thread ends, and Go ends threads
// while a program runs: a child started from any other thread can be killed
// under a healthy host.
//
// Only the start itself runs there. Waiting belongs to the caller, or one child
// would hold up every other launch.
func Start(cmd *exec.Cmd) error {
	started := make(chan error, 1)
	starts() <- func() { started <- cmd.Start() }
	if err := <-started; err != nil {
		return err
	}
	noteStarted(cmd)
	return nil
}
