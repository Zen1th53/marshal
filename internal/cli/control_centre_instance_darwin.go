package cli

import (
	"bytes"
	"encoding/binary"

	"golang.org/x/sys/unix"
)

func centreInstanceMember(pid int, id string) (member, board bool) {
	data, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil || len(data) < 4 {
		return false, false
	}
	argc := binary.NativeEndian.Uint32(data)
	// Skip the executable path and its padding, then the argv entries.
	_, data, _ = bytes.Cut(data[4:], []byte{0})
	data = bytes.TrimLeft(data, "\x00")
	var subcommand, flag string
	for i := range argc {
		arg, rest, ok := bytes.Cut(data, []byte{0})
		if !ok {
			return false, false
		}
		switch i {
		case 1:
			subcommand = string(arg)
		case 2:
			flag = string(arg)
		}
		data = rest
	}
	return bytes.Contains(append([]byte{0}, data...), []byte("\x00"+centreInstanceEnv+"="+id+"\x00")),
		subcommand == "tui" && flag == telemetryChildFlag
}
