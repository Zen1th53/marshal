package workerlaunch

import "os/exec"

// Run applies confinement after the caller finishes assembling the command.
func Run(cmd *exec.Cmd) error {
	if err := Prepare(cmd); err != nil {
		return err
	}
	return cmd.Run()
}

// Output applies confinement before collecting a provider's stdout.
func Output(cmd *exec.Cmd) ([]byte, error) {
	if err := Prepare(cmd); err != nil {
		return nil, err
	}
	return cmd.Output()
}

// CombinedOutput applies confinement before collecting provider diagnostics.
func CombinedOutput(cmd *exec.Cmd) ([]byte, error) {
	if err := Prepare(cmd); err != nil {
		return nil, err
	}
	return cmd.CombinedOutput()
}

// Start applies confinement before starting a streaming provider process.
func Start(cmd *exec.Cmd) error {
	if err := Prepare(cmd); err != nil {
		return err
	}
	return cmd.Start()
}
