package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/Zen1th53/marshal/internal/processgroup"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/google/uuid"
)

// hostChildrenSchema is the format of a hostChildrenFile.
const hostChildrenSchema = 1

// hostChildrenLimit bounds one file; a record of a process is about 40 bytes.
const hostChildrenLimit = 4 << 20

// hostChildrenFile is what one run of the host knows about its processes. PID
// and start value identify a process only within one start of the computer, so
// that is part of the proof.
type hostChildrenFile struct {
	Schema   int                        `json:"schema"`
	Root     string                     `json:"root"`
	Boot     string                     `json:"boot"`
	Host     processgroup.Reference     `json:"host"`
	Children []processgroup.ChildRecord `json:"children"`
}

// HostChildren is the host's list of the provider processes it runs. It is kept
// on disk while there are any, so that after a crash the next host can stop
// what was left. Open it before the host starts a process and close it after
// the last one has ended.
type HostChildren struct {
	// Stopped counts the processes of earlier hosts, each with everything below
	// it, that were stopped now.
	Stopped int
	// Left are processes of earlier hosts that were not stopped, because they
	// could not be proven to be this project's or did not react. They are for
	// the owner to see.
	Left []processgroup.Leftover

	list *processgroup.Children
	root string
	boot string
	host processgroup.Reference
	path string
}

// OpenHostChildren stops what a crashed host of this project left running and
// begins the list of this one. The runtime must own the project: that proves
// that no other host is at work.
func OpenHostChildren(ctx context.Context, r *Runtime) (*HostChildren, error) {
	r.ownerMu.Lock()
	owner := !r.closed && r.ownerLock != nil
	r.ownerMu.Unlock()
	if !owner {
		return nil, ErrRuntimeOwned
	}
	h := &HostChildren{root: r.ProjectRoot()}
	dir := statepath.Path(h.root, "host-children")
	h.path = filepath.Join(dir, uuid.NewString()+".json")
	if err := statepath.CheckPath(h.root, dir); err != nil {
		return nil, err
	}
	// Without these the list proves nothing later, but the host can work: its
	// children end with it in any case.
	h.boot, _ = processgroup.BootID()
	h.host, _, _ = processgroup.ReferenceOf(os.Getpid())
	list, err := processgroup.FollowChildren(h.save)
	if err != nil {
		return nil, err
	}
	h.list = list
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		h.Close()
		return nil, fmt.Errorf("read the processes of earlier hosts: %w", err)
	}
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".json") {
			h.recover(ctx, filepath.Join(dir, entry.Name()))
		}
	}
	return h, nil
}

// Close ends the list. If a process still runs, its record stays for the next
// host.
func (h *HostChildren) Close() { h.list.Close() }

func (h *HostChildren) save(children []processgroup.ChildRecord) error {
	if err := statepath.CheckPath(h.root, h.path); err != nil {
		return err
	}
	if len(children) == 0 {
		if err := os.Remove(h.path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	data, err := json.Marshal(hostChildrenFile{Schema: hostChildrenSchema, Root: h.root, Boot: h.boot, Host: h.host, Children: children})
	if err != nil {
		return err
	}
	dir := filepath.Dir(h.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".children-*") // private from the start
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err = errors.Join(err, f.Close()); err == nil {
		err = os.Rename(f.Name(), h.path)
	}
	if err != nil {
		_ = os.Remove(f.Name())
	}
	return err
}

// recover handles the list of one earlier host. The file goes when nothing in
// it runs any more; otherwise it stays, and the next start looks again.
func (h *HostChildren) recover(ctx context.Context, path string) {
	file, err := h.read(path)
	if err != nil {
		h.Left = append(h.Left, processgroup.Leftover{Reason: fmt.Sprintf("the list %s cannot be read: %v", filepath.Base(path), err)})
		return
	}
	if file.Boot != "" && h.boot != "" && file.Boot != h.boot {
		_ = os.Remove(path) // the computer was restarted since
		return
	}
	running, err := processgroup.RunningOf(file.Children...)
	if err == nil && len(running) == 0 {
		_ = os.Remove(path)
		return
	}
	switch {
	case err != nil:
		h.leave(file, err.Error())
	case file.Root != h.root:
		h.leave(file, "it was started for another project folder")
	case file.Boot == "" || h.boot == "":
		h.leave(file, "it cannot be proven that the computer was not restarted since")
	case h.hostRuns(file.Host):
		h.leave(file, "the Marshal host that started it still runs")
	default:
		stopped, left := processgroup.StopLeftovers(ctx, file.Children)
		h.Stopped += stopped
		h.Left = append(h.Left, left...)
		if len(left) == 0 {
			_ = os.Remove(path)
		}
	}
}

func (h *HostChildren) read(path string) (hostChildrenFile, error) {
	var file hostChildrenFile
	if err := statepath.CheckPath(h.root, path); err != nil {
		return file, err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return file, err
	}
	if !info.Mode().IsRegular() {
		return file, errors.New("it is not a regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return file, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, hostChildrenLimit+1))
	if err != nil {
		return file, err
	}
	if len(data) > hostChildrenLimit {
		return file, errors.New("it is too large")
	}
	if err := json.Unmarshal(bytes.TrimSpace(data), &file); err != nil {
		return file, errors.New("it is damaged")
	}
	if file.Schema != hostChildrenSchema {
		return file, fmt.Errorf("it has format %d, which this Marshal does not know", file.Schema)
	}
	return file, nil
}

// hostRuns reports whether the host that wrote a list is alive. This process can
// be that host itself, after it replaced its program: then the list is an old
// one all the same.
func (h *HostChildren) hostRuns(host processgroup.Reference) bool {
	if host == h.host {
		return false
	}
	running, err := processgroup.RunningOf(processgroup.ChildRecord{Supervisor: host})
	return err != nil || len(running) > 0
}

func (h *HostChildren) leave(file hostChildrenFile, reason string) {
	for _, child := range file.Children {
		running, err := processgroup.RunningOf(child)
		if err == nil && len(running) == 0 {
			continue
		}
		h.Left = append(h.Left, processgroup.Leftover{ChildRecord: child, Running: running, Reason: reason})
	}
}
