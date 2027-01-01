package computer

import (
	"context"
	"unsafe"

	"golang.org/x/sys/windows"
)

var askHeat func(context.Context) string

var (
	kernel       = windows.NewLazySystemDLL("kernel32.dll")
	memoryStatus = kernel.NewProc("GlobalMemoryStatusEx")
	systemTimes  = kernel.NewProc("GetSystemTimes")
)

func readSystem(s *Sample) {
	// MEMORYSTATUSEX starts with two DWORDs followed by seven DWORDLONGs.
	var memory struct {
		length, load     uint32
		total, available uint64
		other            [5]uint64
	}
	memory.length = uint32(unsafe.Sizeof(memory))
	if ok, _, _ := memoryStatus.Call(uintptr(unsafe.Pointer(&memory))); ok != 0 && memory.total > 0 && memory.available <= memory.total {
		s.MemoryTotal, s.MemoryFree, s.MemoryKnown = memory.total, memory.available, true
	}
	// GetSystemTimes includes idle time in kernel time. On machines with
	// multiple processor groups it may cover only one group.
	s.Threads = int(windows.GetActiveProcessorCount(0xffff))
	if s.Threads == 0 || s.Threads != int(windows.GetActiveProcessorCount(0)) {
		return
	}
	var idle, system, user uint64
	if ok, _, _ := systemTimes.Call(uintptr(unsafe.Pointer(&idle)), uintptr(unsafe.Pointer(&system)), uintptr(unsafe.Pointer(&user))); ok != 0 {
		s.Ticks, s.Idle, s.TicksKnown = system+user, idle, true
	}
}
