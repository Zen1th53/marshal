package process

import (
	"errors"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"syscall"
)

// bootID tells the starts of the computer apart: here a process has its start counted
// from that of the computer.
func bootID() string {
	data, _ := os.ReadFile("/proc/sys/kernel/random/boot_id")
	return strings.TrimSpace(string(data))
}

// identify pins a live process; alive is false when it is gone.
func identify(pid int) (id identity, alive bool, err error) {
	e, alive, err := readEntry(pid)
	return e.id, alive, err
}

func readEntry(pid int) (e entry, alive bool, err error) {
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ESRCH) {
		return entry{}, false, nil
	}
	if err != nil {
		return entry{}, false, err
	}
	// The name in parentheses can itself hold spaces and parentheses.
	text := string(data)
	fields := strings.Fields(text[strings.LastIndexByte(text, ')')+1:])
	if len(fields) < 20 {
		return entry{}, false, errors.New("the process cannot be read")
	}
	parent, err1 := strconv.Atoi(fields[1])
	group, err2 := strconv.Atoi(fields[2])
	if err := errors.Join(err1, err2); err != nil {
		return entry{}, false, err
	}
	return entry{id: identity{pid, fields[19]}, parent: parent, group: group}, fields[0] != "Z" && fields[0] != "X", nil
}

// processTable lists the live processes that this user can see.
func processTable() ([]entry, error) {
	names, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	var table []entry
	for _, name := range names {
		pid, err := strconv.Atoi(name.Name())
		if err != nil {
			continue
		}
		// One that cannot be read belongs to someone else.
		if e, alive, err := readEntry(pid); err == nil && alive {
			table = append(table, e)
		}
	}
	return table, nil
}
