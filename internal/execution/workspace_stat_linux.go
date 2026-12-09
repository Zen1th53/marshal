//go:build linux

package execution

import "syscall"

func workspaceStatTimes(st *syscall.Stat_t) (ctime int64) {
	return st.Ctim.Nano()
}
