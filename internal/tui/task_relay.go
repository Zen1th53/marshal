package tui

import (
	"encoding/json"
	"io"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
)

// relayLatestPath is the file that holds the end of what the worker shown as id
// printed, or "". The ID joins its run and task (taskEvidenceIdentifier), and
// both can hold a dash.
func relayLatestPath(root, id string) string {
	name, ok := strings.CutPrefix(id, "task-")
	for i := 0; ok && i < len(name); i++ {
		if name[i] == '-' {
			if path := app.WorkerOutputFile(root, name[:i], name[i+1:], time.Time{}); path != "" {
				return path
			}
		}
	}
	return ""
}

// workerOutputTail is how much of the end of a worker's output providerWait reads.
const workerOutputTail = 16 << 10

// providerWait is the notice the end of the worker's saved output at path
// gives when its provider is retrying, out of capacity or rate limited: ""
// when the latest event shows progress or the file cannot be read. It reads
// on the Board's refresh, never while painting.
func providerWait(provider, path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return ""
	}
	buf := make([]byte, min(st.Size(), workerOutputTail))
	if _, err := f.ReadAt(buf, st.Size()-int64(len(buf))); err != nil && err != io.EOF {
		return ""
	}
	return providerWaitText(provider, string(buf))
}

var retryCount = regexp.MustCompile(`(\d+)/(\d+)`)

// providerWaitText reads the newest line of out (skipping a cut JSON line):
// an error naming a retry, capacity or a rate limit gives the notice;
// anything else means the worker went on.
func providerWaitText(provider, out string) string {
	lines := strings.Split(out, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			continue
		}
		msg := line
		if strings.HasPrefix(line, "{") {
			var ev struct{ Type, Message string }
			if json.Unmarshal([]byte(line), &ev) != nil {
				continue // a cut line at the start of the tail
			}
			if ev.Type != "error" {
				return ""
			}
			msg = ev.Message
		}
		low := strings.ToLower(msg)
		why := ""
		switch {
		case strings.Contains(low, "at capacity"):
			why = "at capacity"
		case strings.Contains(low, "rate limit") || (strings.Contains(low, "error") && strings.Contains(low, "429")):
			why = "rate limited"
		case strings.Contains(low, "overloaded") || (strings.Contains(low, "error") && strings.Contains(low, "529")):
			why = "overloaded"
		case strings.Contains(low, "reconnecting"):
			why = "reconnecting"
		default:
			// Only the newest plain line counts: an old one the worker
			// printed before it went on is not a wait.
			return ""
		}
		text := provider + " is " + why
		if why != "reconnecting" {
			text += ", retrying"
		}
		if strings.Contains(low, "reconnecting") || strings.Contains(low, "retry") {
			if m := retryCount.FindStringSubmatch(msg); m != nil {
				text += " (" + m[1] + "/" + m[2] + ")"
			}
		}
		return text
	}
	return ""
}
