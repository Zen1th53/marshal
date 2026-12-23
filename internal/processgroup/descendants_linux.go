//go:build linux

package processgroup

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// processTable lists the live processes this user can see.
func processTable() ([]processEntry, error) { return readProcessTable("/proc") }

func readProcessTable(root string) ([]processEntry, error) {
	names, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	var table []processEntry
	for _, name := range names {
		pid, err := strconv.Atoi(name.Name())
		if err != nil {
			continue
		}
		data, err := os.ReadFile(filepath.Join(root, name.Name(), "stat"))
		if err != nil {
			// It ended after the directory was read, or belongs to someone else.
			if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ESRCH) || errors.Is(err, os.ErrPermission) {
				continue
			}
			return nil, err
		}
		if entry, ok := statEntry(pid, data); ok {
			table = append(table, entry)
		}
	}
	return table, nil
}

// BootID names this start of the machine. A PID and a start value prove a
// process only within the same one: start ticks begin again at every boot.
func BootID() (string, error) {
	data, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	return strings.TrimSpace(string(data)), err
}

// statEntry reads the fields after the command name, which may itself hold
// spaces and brackets. The start value stays in raw ticks since boot, so
// setting the clock does not change it.
func statEntry(pid int, data []byte) (processEntry, bool) {
	fields := bytes.Fields(data[bytes.LastIndexByte(data, ')')+1:])
	if len(fields) < 20 {
		return processEntry{}, false
	}
	if state := string(fields[0]); state == "Z" || state == "X" {
		return processEntry{}, false
	}
	parent, parentErr := strconv.Atoi(string(fields[1]))
	group, groupErr := strconv.Atoi(string(fields[2]))
	if parentErr != nil || groupErr != nil {
		return processEntry{}, false
	}
	return processEntry{ref: Reference{pid, string(fields[19])}, parent: parent, group: group}, true
}

// signalReference signals exactly the pinned process; one that has exited, or
// whose PID now belongs to another process, is left alone without an error.
func signalReference(ref Reference, sig syscall.Signal) error {
	// The handle is opened before the identity check, so the checked process
	// and the signalled one cannot differ.
	fd, err := unix.PidfdOpen(ref.PID, 0)
	if errors.Is(err, unix.ESRCH) {
		return nil
	}
	handle := err == nil
	if handle {
		defer unix.Close(fd)
	}
	current, alive, err := ReferenceOf(ref.PID)
	if err != nil {
		return err
	}
	if !alive || current != ref {
		return nil
	}
	if handle {
		err = unix.PidfdSendSignal(fd, sig, nil, 0)
	} else { // a kernel or container without process handles
		err = syscall.Kill(ref.PID, sig)
	}
	if errors.Is(err, syscall.ESRCH) {
		return nil
	}
	return err
}
