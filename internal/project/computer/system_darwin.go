package computer

import (
	"context"
	"encoding/binary"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// The system's own library is called the way x/sys/unix does it, so that the
// readings are there in a program built without cgo too.
//go:cgo_import_dynamic libc_mach_host_self mach_host_self "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic libc_host_info host_info "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic libc_host_statistics host_statistics "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic libc_host_statistics64 host_statistics64 "/usr/lib/libSystem.B.dylib"

var machHostSelfAddr, hostInfoAddr, hostStatisticsAddr, hostStatistics64Addr uintptr

//go:linkname darwinSyscall6 syscall.syscall6
//go:noescape
//go:uintptrescapes
func darwinSyscall6(fn, a1, a2, a3, a4, a5, a6 uintptr) (uintptr, uintptr, syscall.Errno)

// machHost is asked for once: each answer would be one more right to give back.
var machHost = sync.OnceValue(func() uintptr {
	port, _, _ := darwinSyscall6(machHostSelfAddr, 0, 0, 0, 0, 0, 0)
	return uintptr(uint32(port))
})

const ( // from mach/host_info.h and mach/machine.h
	hostBasicInfo   = 1
	hostCPULoadInfo = 3
	hostVMInfo64    = 4
	cpuStateIdle    = 2
)

type facts struct {
	name    string
	threads int
	memory  uint64
}

var fixed = sync.OnceValue(func() facts {
	var f facts
	name, _ := unix.Sysctl("machdep.cpu.brand_string")
	f.name = strings.TrimSpace(name)
	// host_basic_info is twelve 32-bit words; the last two are the memory's size.
	var basic [12]uint32
	count := uint32(len(basic))
	result, _, _ := darwinSyscall6(hostInfoAddr, machHost(), hostBasicInfo,
		uintptr(unsafe.Pointer(&basic)), uintptr(unsafe.Pointer(&count)), 0, 0)
	if uint32(result) == 0 && count == uint32(len(basic)) {
		f.threads = int(basic[8])
		f.memory = uint64(basic[10]) | uint64(basic[11])<<32
	}
	if f.memory == 0 {
		f.memory, _ = unix.SysctlUint64("hw.memsize")
	}
	return f
})

func readSystem(s *Sample) {
	f := fixed()
	s.CPU, s.Threads = f.name, f.threads

	var ticks [4]uint32
	count := uint32(len(ticks))
	result, _, _ := darwinSyscall6(hostStatisticsAddr, machHost(), hostCPULoadInfo,
		uintptr(unsafe.Pointer(&ticks)), uintptr(unsafe.Pointer(&count)), 0, 0)
	if uint32(result) == 0 && count == uint32(len(ticks)) {
		for _, t := range ticks {
			s.Ticks += uint64(t)
		}
		s.Idle, s.TicksKnown = uint64(ticks[cpuStateIdle]), true
	}

	// struct loadavg: three 32-bit numbers and, at the next 8-byte place, the
	// 64-bit scale they are counted in.
	if raw, err := unix.SysctlRaw("vm.loadavg"); err == nil && len(raw) == 24 {
		if scale := float64(int64(binary.NativeEndian.Uint64(raw[16:]))); scale > 0 {
			for i := range s.Load {
				s.Load[i] = float64(binary.NativeEndian.Uint32(raw[4*i:])) / scale
			}
			s.LoadKnown = true
		}
	}
	readMemory(s, f.memory)
}

// readMemory counts what programs can still get, reclaimable pages once.
func readMemory(s *Sample, total uint64) {
	// vm_statistics64 through its first revision. As in vm_stat, speculative
	// pages are in the free ones.
	var pages struct {
		free, active, inactive, wired             uint32
		counters                                  [9]uint64
		purgeable, speculative                    uint32
		compression                               [4]uint64
		compressor, throttled, external, internal uint32
		uncompressed                              uint64
	}
	count := uint32(unsafe.Sizeof(pages) / 4)
	result, _, _ := darwinSyscall6(hostStatistics64Addr, machHost(), hostVMInfo64,
		uintptr(unsafe.Pointer(&pages)), uintptr(unsafe.Pointer(&count)), 0, 0)
	if uint32(result) != 0 || count < uint32(unsafe.Sizeof(pages)/4) || total == 0 {
		return
	}
	speculative := uint64(pages.speculative)
	cached := uint64(pages.external) - min(uint64(pages.external), speculative)
	free := max(uint64(pages.free), speculative) + max(uint64(pages.inactive), cached+uint64(pages.purgeable))
	s.MemoryTotal, s.MemoryFree, s.MemoryKnown = total, min(total, free*uint64(os.Getpagesize())), true
}

const heatKey = "com.apple.system.thermalpressurelevel"

// askHeat asks how hard macOS works against heat. It gives a level and no
// degrees, and needs no administrator. The program also prints 0 for a key that
// nobody has set, so "nominal" means only that macOS reports no problem.
func askHeat(ctx context.Context) string {
	ctx, cancel := context.WithTimeout(ctx, 350*time.Millisecond)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/bin/notifyutil", "-g", heatKey).Output()
	if err != nil {
		return ""
	}
	return heatWord(string(out))
}

// heatWord accepts exactly one line "key level". The levels are those of
// OSThermalPressureLevel in libkern/OSThermalNotification.h.
func heatWord(out string) string {
	f := strings.Fields(out)
	if len(f) != 2 || f[0] != heatKey {
		return ""
	}
	return map[string]string{"0": "nominal", "1": "moderate", "2": "heavy", "3": "trapping", "4": "sleeping"}[f[1]]
}
