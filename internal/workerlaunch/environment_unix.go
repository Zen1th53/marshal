//go:build unix

package workerlaunch

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"syscall"

	"github.com/Zen1th53/marshal/internal/workerenv"
)

const environmentArg = "__marshal_worker_environment"

func init() {
	if len(os.Args) < 4 || os.Args[1] != environmentArg {
		return
	}
	path := os.Args[2]
	command := os.Args[3:]
	env := scrub(scrub(workerenv.ChildEnv(os.Environ()).Set, path), canonicalPath(path))
	// The launcher should pass only stdio. Mark any unexpected inherited descriptors
	// close-on-exec before replacing the helper with provider code.
	entries, err := os.ReadDir("/dev/fd")
	if err != nil {
		fmt.Fprintln(os.Stderr, "worker descriptor confinement failed")
		os.Exit(125)
	}
	for _, entry := range entries {
		fd, err := strconv.Atoi(entry.Name())
		if err == nil && fd > 2 {
			syscall.CloseOnExec(fd)
		}
	}
	binary, err := exec.LookPath(command[0])
	if err == nil {
		err = syscall.Exec(binary, command, env)
	}
	fmt.Fprintln(os.Stderr, "worker environment confinement failed:", err)
	os.Exit(125)
}
