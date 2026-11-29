//go:build !linux || (!amd64 && !arm64)

package workerlaunch

import "fmt"

func supervisedWorkerArgs([]string, []string) ([]string, error) {
	return nil, fmt.Errorf("worker socket supervisor unavailable")
}

func RestrictSocketDestinations() error { return fmt.Errorf("worker socket filter unavailable") }
