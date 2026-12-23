package workerlaunch

import (
	"os/exec"

	"github.com/Zen1th53/marshal/internal/centreproc"
	"github.com/Zen1th53/marshal/internal/processgroup"
)

// Run applies confinement after the caller finishes assembling the command.
func Run(cmd *exec.Cmd) error {
	cleanup, err := Prepare(cmd)
	if err != nil {
		return err
	}
	defer cleanup()
	return cmd.Run()
}

// Output applies confinement before collecting a provider's stdout.
func Output(cmd *exec.Cmd) ([]byte, error) {
	cleanup, err := Prepare(cmd)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	return cmd.Output()
}

// CombinedOutput applies confinement before collecting provider diagnostics.
func CombinedOutput(cmd *exec.Cmd) ([]byte, error) {
	cleanup, err := Prepare(cmd)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	return cmd.CombinedOutput()
}

// Start applies confinement before starting a streaming provider process. The
// process starts from the thread that lives as long as Marshal, because the
// confinement ends with the thread that started it. It gets no lifeline: some
// callers run it in the foreground of the terminal, and each stops it itself.
func Start(cmd *exec.Cmd) (func(), error) {
	cleanup, err := startUnrecorded(cmd)
	if err != nil {
		return nil, err
	}
	centreproc.Record(cmd.Process.Pid, cmd.Dir, nil)
	return cleanup, nil
}

// startUnrecorded is Start without the control centre's launch record.
func startUnrecorded(cmd *exec.Cmd) (func(), error) {
	cleanup, err := Prepare(cmd)
	if err != nil {
		return nil, err
	}
	if err := processgroup.Start(cmd); err != nil {
		cleanup()
		return nil, err
	}
	return cleanup, nil
}
