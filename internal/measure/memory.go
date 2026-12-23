package measure

import (
	"strconv"
	"strings"

	"github.com/Zen1th53/marshal/internal/processgroup"
)

// treeMemory adds up the resident memory of the processes below root, as the
// system reports it. Memory that processes share is counted for each of them.
// Root itself is Marshal's own supervisor and is left out. It reports false
// when nothing could be read.
func treeMemory(root processgroup.Reference) (uint64, bool) {
	refs, err := processgroup.Descendants(root)
	if err != nil || len(refs) == 0 {
		return 0, false
	}
	total, ok := residentMemory(refs)
	// A root that ended meanwhile was being taken apart during the reading.
	if running, err := processgroup.RunningReference(root); !ok || err != nil || !running {
		return 0, false
	}
	return total, true
}

// statmResident is the resident part of a Linux statm record, in pages.
func statmResident(statm string) (uint64, bool) {
	fields := strings.Fields(statm)
	if len(fields) < 2 {
		return 0, false
	}
	pages, err := strconv.ParseUint(fields[1], 10, 64)
	return pages, err == nil && pages > 0
}

// psResident adds up the memory column of `ps -o pid=,rss=`, in KiB, for the
// wanted processes. A process that ended before it was listed is left out.
func psResident(out string, wanted map[int]bool) (uint64, bool) {
	var total uint64
	found := false
	for line := range strings.Lines(out) {
		fields := strings.Fields(line)
		if len(fields) != 2 {
			continue
		}
		pid, pidErr := strconv.Atoi(fields[0])
		kib, err := strconv.ParseUint(fields[1], 10, 64)
		if pidErr != nil || err != nil || !wanted[pid] || kib == 0 {
			continue
		}
		total, found = total+kib<<10, true
	}
	return total, found
}
