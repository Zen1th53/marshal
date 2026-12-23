package legacycentre

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/Zen1th53/marshal/internal/isolatedhome"
	"github.com/Zen1th53/marshal/internal/processgroup"
	"github.com/Zen1th53/marshal/internal/projectid"
	"github.com/Zen1th53/marshal/internal/statepath"
)

// maxRecord bounds one record file; real ones stay below a kilobyte.
const maxRecord = 64 << 10

// launchRecord is what an older Marshal wrote for its Board ("owner") and for
// each program the Board started (named after the process ID).
type launchRecord struct {
	PID   int
	Start string
	Dir   string
	Root  string
	ID    string
}

// paneRecord holds the fields read from an older Marshal's record of one
// chat or worker pane.
type paneRecord struct {
	Namespace  string                 `json:"state_namespace"`
	Project    string                 `json:"project"`
	Role       string                 `json:"role"`
	TaskID     string                 `json:"task_id"`
	Provider   string                 `json:"provider"`
	PanePID    int                    `json:"pane_pid"`
	Supervisor processgroup.Reference `json:"supervisor"`
}

// readState reads one regular file of the project's state.
func readState(root, path string) ([]byte, error) {
	if err := statepath.CheckPath(root, path); err != nil {
		return nil, err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", filepath.Base(path))
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return io.ReadAll(io.LimitReader(file, maxRecord))
}

// readInstance returns the name an older launcher gave its last Board. It
// becomes part of a path, so anything but a plain identifier is refused.
func readInstance(root string) (string, error) {
	data, err := readState(root, statepath.Path(root, "runtime", "control-centre-instance"))
	if err != nil {
		return "", err
	}
	id := strings.TrimSpace(string(data))
	if len(id) != 36 || strings.Trim(id, "0123456789abcdef-") != "" {
		return "", errors.New("invalid control centre instance identifier")
	}
	return id, nil
}

func launchDir(root, id string) string {
	return statepath.Path(root, "runtime", "control-centre-launches", id)
}

func readLaunch(root, id, name string) (launchRecord, error) {
	var record launchRecord
	data, err := readState(root, filepath.Join(launchDir(root, id), name))
	if err != nil {
		return record, err
	}
	if err := json.Unmarshal(data, &record); err != nil {
		return launchRecord{}, err
	}
	// A copied project folder brings records that name another root.
	if record.Root != root || record.ID != id || record.PID <= 1 || record.Start == "" {
		return launchRecord{}, errors.New("invalid or foreign launch record")
	}
	return record, nil
}

// reference turns the recorded start into the form the kernel is asked for
// now. On Linux the record is "<boot id>:<ticks>"; another boot means that
// the process is gone. ok is false when it cannot be running.
func (r launchRecord) reference() (ref processgroup.Reference, ok bool) {
	start := r.Start
	if runtime.GOOS == "linux" {
		boot, ticks, found := strings.Cut(r.Start, ":")
		current, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
		if !found || err != nil || boot != strings.TrimSpace(string(current)) {
			return processgroup.Reference{}, false
		}
		start = ticks
	}
	return processgroup.Reference{PID: r.PID, Start: start}, true
}

// running reports the recorded process, and only that one: a reused process
// number has another start time.
func (r launchRecord) running() (processgroup.Reference, bool) {
	ref, ok := r.reference()
	if !ok {
		return ref, false
	}
	alive, err := processgroup.RunningReference(ref)
	return ref, err == nil && alive
}

// leftovers lists what an older Marshal started for root and what may still
// run, once each. board is left out.
func leftovers(root, id string, board int) []Process {
	launched := map[int]bool{} // process number -> still the recorded process
	launches := map[int]launchRecord{}
	var order []int
	if id != "" {
		entries, _ := os.ReadDir(launchDir(root, id))
		for _, entry := range entries {
			pid, err := strconv.Atoi(entry.Name())
			if err != nil || pid == board {
				continue
			}
			record, err := readLaunch(root, id, entry.Name())
			if err != nil || record.PID != pid {
				continue
			}
			_, launched[pid] = record.running()
			launches[pid] = record
			order = append(order, pid)
		}
	}

	var found []Process
	seen := map[int]bool{}
	dir := statepath.Path(root, "tmux-panes")
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), "pane-") || filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		var record paneRecord
		data, err := readState(root, filepath.Join(dir, entry.Name()))
		if err != nil || json.Unmarshal(data, &record) != nil ||
			record.Project != projectid.PathHash(root) ||
			record.Namespace != "" && record.Namespace != statepath.DirName {
			continue
		}
		process := Process{PID: record.PanePID, Kind: Worker, Provider: record.Provider, Task: record.TaskID}
		if record.Role == "marshal-chat" {
			process.Kind, process.Task = Chat, ""
		}
		// A launch record or a supervisor has a start time, which settles it.
		alive, settled := launched[record.PanePID]
		process.Proven = alive
		if !alive && record.Supervisor.PID > 1 && record.Supervisor.Start != "" {
			settled = true
			if ok, err := processgroup.RunningReference(record.Supervisor); err == nil && ok {
				alive, process.PID, process.Proven = true, record.Supervisor.PID, true
			}
		}
		if !settled {
			info, err := entry.Info()
			alive = mayBePane(record.PanePID) && (err != nil || !processgroup.StartedAfter(record.PanePID, info.ModTime()))
		}
		seen[record.PanePID] = true
		if alive && !seenProcess(found, process.PID) {
			found = append(found, process)
		}
	}
	for _, pid := range order {
		if launched[pid] && !seen[pid] && !seenProcess(found, pid) {
			found = append(found, Process{PID: launches[pid].PID, Kind: Program, Proven: true})
		}
	}
	return found
}

func seenProcess(processes []Process, pid int) bool {
	for _, process := range processes {
		if process.PID == pid {
			return true
		}
	}
	return false
}

// mayBePane says whether pid can still be the program of a recorded pane.
// Such a record has no start time, so this is a suspicion and never a reason
// to signal. After a restart of the computer another program can have the
// number; it began after the record was written, which the caller checks. A
// pane's program always leads its own session, which rules out most processes
// that got the number later. When the leader has ended, its group can go on;
// the kernel does not reuse a number while it names a group.
func mayBePane(pid int) bool {
	if pid <= 1 {
		return false
	}
	session, err := unix.Getsid(pid)
	if errors.Is(err, unix.ESRCH) {
		return syscall.Kill(-pid, 0) == nil
	}
	return err != nil || session == pid
}

// sessionName is the name an older Marshal gave its terminal session for
// root. Running sessions carry it, so it must never change.
func sessionName(root string) string {
	var name strings.Builder
	for _, r := range filepath.Base(root) {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			name.WriteRune(r)
		} else {
			name.WriteByte('-')
		}
	}
	base := strings.Trim(name.String(), "-")
	if base == "" {
		base = "proj"
	}
	return statepath.Name + "-" + base + "-" + projectid.PathHash(root)
}

// liveSockets lists the servers an older Marshal may have used that still
// accept a connection. It kept them in a folder of its own below the
// temporary folder, which differs between a desktop and a remote shell, or
// below TMUX_TMPDIR when that was set. Nothing is sent to them.
func liveSockets() []string {
	server := filepath.Join(fmt.Sprintf("tmux-%d", os.Getuid()), "default")
	own := fmt.Sprintf(statepath.Name+"-tmux-%d", os.Getuid())
	var paths []string
	if dir := os.Getenv("TMUX_TMPDIR"); dir != "" {
		paths = append(paths, filepath.Join(dir, server))
	}
	bases := []string{os.TempDir(), "/tmp", "/var/tmp"}
	if isolatedhome.On() {
		bases = []string{isolatedhome.Path("/tmp")} // never the user's own server
	}
	for _, base := range bases {
		paths = append(paths, filepath.Join(base, own, server))
	}
	var live []string
	seen := map[string]bool{}
	for _, path := range paths {
		key := path
		if real, err := filepath.EvalSymlinks(path); err == nil {
			key = real
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		if info, err := os.Lstat(path); err != nil || info.Mode()&os.ModeSocket == 0 {
			continue
		}
		conn, err := net.DialTimeout("unix", path, time.Second)
		if err != nil {
			continue // left behind by a server that ended
		}
		_ = conn.Close()
		live = append(live, path)
	}
	return live
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
