package app

import (
	"context"
	"math"
	"strconv"
	"strings"
	"sync"

	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// MarshalTaskUsage is what the worker's CLI and its process reported about the
// attempt of h. No record, more than one, or one of other work is unknown.
func MarshalTaskUsage(h marshal.HandIn, runID, taskID string) execution.ProviderUsage {
	var usage execution.ProviderUsage
	lane, found := "", false
	// The approved check results are appended last and are not observations.
	for _, record := range h.RuntimeObserved[:max(0, len(h.RuntimeObserved)-len(h.CheckResults))] {
		switch {
		case strings.HasPrefix(record.Command, providerObservationRecordPrefix) && h.Mode == marshal.Governed && lane != "":
		case record.Command == execution.NativeWorkerObservationCommand && h.Mode == marshal.Native:
			lane = runID
		default:
			if id, ok := strings.CutPrefix(record.Command, "process05 "); ok &&
				record.ExitCode == 0 && strings.HasPrefix(record.Output, "imported ") {
				lane = id
			}
			continue
		}
		o, _, err := decodeProviderObservationRecord(record)
		if err != nil || found || o.RunID != lane || o.TaskID != taskID ||
			marshal.WorkerProviderID(o.Provider) != marshal.WorkerProviderID(h.Provider) {
			return execution.ProviderUsage{}
		}
		usage, found = o.Usage, true
	}
	return usage
}

// ChangedLines counts what one commit has over another. A binary file is a
// file without lines.
type ChangedLines struct{ Files, Added, Removed int }

// Two commits never change, so their figures are read once.
var changedLines struct {
	sync.Mutex
	seen map[string]ChangedLines
}

const maxChangedLinesKept = 1024

// CountChangedLines reads the figures of base..result in the repository of dir;
// ok is false when they are not known.
func CountChangedLines(ctx context.Context, dir, base, result string) (n ChangedLines, ok bool) {
	if !commitID(base) || !commitID(result) {
		return n, false
	}
	key := dir + "\x00" + base + "\x00" + result
	changedLines.Lock()
	n, ok = changedLines.seen[key]
	changedLines.Unlock()
	if ok || ctx.Err() != nil {
		return n, ok
	}
	out, cut, err := diffGit(ctx, dir, DiffMaxTotalBytes, "diff", "--no-ext-diff", "--no-textconv", "--no-renames", "--numstat", "-z", base, result, "--")
	if err != nil || cut {
		return ChangedLines{}, false
	}
	for _, row := range strings.Split(strings.TrimSuffix(out, "\x00"), "\x00") {
		if row == "" {
			continue
		}
		f := strings.SplitN(row, "\t", 3)
		if len(f) != 3 {
			return ChangedLines{}, false
		}
		n.Files++
		if f[0] == "-" && f[1] == "-" {
			continue
		}
		added, err1 := strconv.Atoi(f[0])
		removed, err2 := strconv.Atoi(f[1])
		if err1 != nil || err2 != nil || added > math.MaxInt32 || removed > math.MaxInt32 {
			return ChangedLines{}, false
		}
		n.Added, n.Removed = n.Added+added, n.Removed+removed
	}
	changedLines.Lock()
	defer changedLines.Unlock()
	if changedLines.seen == nil || len(changedLines.seen) >= maxChangedLinesKept {
		changedLines.seen = map[string]ChangedLines{}
	}
	changedLines.seen[key] = n
	return n, true
}

// commitID reports whether id is a full commit ID, which no option or revision
// expression is.
func commitID(id string) bool {
	return (len(id) == 40 || len(id) == 64) && strings.Trim(id, "0123456789abcdef") == ""
}
