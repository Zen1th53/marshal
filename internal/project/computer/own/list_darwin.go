package own

import (
	"context"
	"os/exec"
	"time"
)

const startsOne = true

// list asks the system's own ps: macOS has no files to read this from.
func list(ctx context.Context) string {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	out, _ := exec.CommandContext(ctx, "/bin/ps", "-axo", "pid=,ppid=,rss=").Output()
	return string(out)
}
