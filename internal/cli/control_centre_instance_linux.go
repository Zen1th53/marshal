package cli

import (
	"bytes"
	"fmt"
	"os"
)

func centreInstanceMember(pid int, id string) (member, board bool) {
	env, err := os.ReadFile(fmt.Sprintf("/proc/%d/environ", pid))
	if err != nil || !bytes.Contains(append([]byte{0}, env...), []byte("\x00"+centreInstanceEnv+"="+id+"\x00")) {
		return false, false
	}
	argv, _ := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	args := bytes.SplitN(argv, []byte{0}, 4)
	return true, len(args) >= 3 && string(args[1]) == "tui" && string(args[2]) == telemetryChildFlag
}
