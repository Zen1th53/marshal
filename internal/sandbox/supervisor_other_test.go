//go:build !linux || (!amd64 && !arm64)

package sandbox

import (
	"errors"
	"os/exec"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/model"
)

func TestUnsupportedSupervisorReportsUnavailable(t *testing.T) {
	argv, socket, err := SupervisedArgv([]string{"/bin/true"})
	if !errors.Is(err, model.ErrUnavailable) || !strings.Contains(err.Error(), "required isolation cannot be enforced") || argv != nil || socket != "" {
		t.Fatalf("unsupported supervisor returned runnable command: %v %q %v", argv, socket, err)
	}
	cleanup, err := AttachSupervisor(t.Context(), exec.Command("/bin/true"), "", nil)
	if !errors.Is(err, model.ErrUnavailable) || cleanup != nil {
		t.Fatalf("unsupported supervisor attachment: %v", err)
	}
}
