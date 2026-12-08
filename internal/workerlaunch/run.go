package workerlaunch

import (
	"os/exec"

	"github.com/Zen1th53/marshal/internal/centreproc"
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

// Start applies confinement before starting a streaming provider process.
func Start(cmd *exec.Cmd) (func(), error) {
	cleanup, err := Prepare(cmd)
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		cleanup()
		return nil, err
	}
	centreproc.Record(cmd.Process.Pid, cmd.Dir, nil)
	return cleanup, nil
}
