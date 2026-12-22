package measure

import (
	"context"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/processgroup"
)

// residentMemory asks the system's own ps: macOS gives other programs no file
// to read this from.
func residentMemory(refs []processgroup.Reference) (uint64, bool) {
	wanted := make(map[int]bool, len(refs))
	pids := make([]string, 0, len(refs))
	for _, ref := range refs {
		wanted[ref.PID] = true
		pids = append(pids, strconv.Itoa(ref.PID))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	// ps also fails when one of the processes has ended, and still lists the
	// others.
	out, _ := exec.CommandContext(ctx, "/bin/ps", "-o", "pid=,rss=", "-p", strings.Join(pids, ",")).Output()
	if ctx.Err() != nil {
		return 0, false
	}
	return psResident(string(out), wanted)
}
