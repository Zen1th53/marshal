package hostwatch

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Use the Darwin system library with the same call mechanism as x/sys/unix
// so the host readings are also available in CGO_ENABLED=0 release builds.
//go:cgo_import_dynamic libc_mach_host_self mach_host_self "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic libc_host_info host_info "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic libc_host_statistics host_statistics "/usr/lib/libSystem.B.dylib"

var machHostSelfAddr, hostInfoAddr, hostStatisticsAddr uintptr

//go:linkname darwinSyscall6 syscall.syscall6
//go:noescape
//go:uintptrescapes
func darwinSyscall6(fn, a1, a2, a3, a4, a5, a6 uintptr) (uintptr, uintptr, syscall.Errno)

// Keep a single Mach host send right for the process.
var machHost = sync.OnceValue(func() uintptr {
	port, _, _ := darwinSyscall6(machHostSelfAddr, 0, 0, 0, 0, 0, 0)
	return uintptr(uint32(port))
})

const (
	hostBasicInfo   = 1 // HOST_BASIC_INFO, mach/host_info.h
	hostCPULoadInfo = 3 // HOST_CPU_LOAD_INFO, mach/host_info.h
	cpuStateIdle    = 2 // CPU_STATE_IDLE, mach/machine.h
)

type darwinFacts struct {
	memory         uint64
	cores, threads int
	brand          string
}

var darwinHostFacts = sync.OnceValue(func() darwinFacts {
	var facts darwinFacts
	brand, _ := unix.Sysctl("machdep.cpu.brand_string")
	facts.brand = strings.TrimSpace(brand)
	// host_basic_info is twelve 32-bit words. Its last two words
	// contain max_mem, the uncapped physical memory size.
	var basic [12]uint32
	count := uint32(len(basic))
	result, _, _ := darwinSyscall6(hostInfoAddr, machHost(), hostBasicInfo,
		uintptr(unsafe.Pointer(&basic)), uintptr(unsafe.Pointer(&count)), 0, 0)
	if uint32(result) == 0 && count == uint32(len(basic)) {
		facts.cores, facts.threads = int(basic[6]), int(basic[8])
		facts.memory = uint64(basic[10]) | uint64(basic[11])<<32
	}
	if facts.memory == 0 {
		facts.memory, _ = unix.SysctlUint64("hw.memsize")
	}
	return facts
})

const darwinProbeEvery = 5 * time.Second

type platformSampler struct {
	mu       sync.Mutex
	probedAt time.Time
	route    string
	pressure string
}

func defaultDiskMount() string {
	if _, err := os.Stat(DarwinDataVolume); err == nil {
		return DarwinDataVolume
	}
	return "/"
}

func (p *platformSampler) read(ctx context.Context, sample *Sample) bool {
	readPlatformHost(ctx, sample)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.probedAt.IsZero() || sample.At.Sub(p.probedAt) >= darwinProbeEvery {
		iface := sample.NetInterface
		if iface == "" {
			iface = darwinDefaultRoute(ctx)
		}
		pressure := darwinMemoryPressure(ctx)
		if ctx.Err() != nil {
			return true
		}
		p.probedAt, p.route, p.pressure = sample.At, iface, pressure
	}
	sample.NetInterface = p.route
	sample.MemoryPressure = p.pressure
	return true
}

func darwinDefaultRoute(ctx context.Context) string {
	ctx, cancel := context.WithTimeout(ctx, 350*time.Millisecond)
	defer cancel()
	for _, family := range []string{"-inet", "-inet6"} {
		output, err := exec.CommandContext(ctx, "/sbin/route", "-n", "get", family, "default").Output()
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(output), "\n") {
			if value, ok := strings.CutPrefix(strings.TrimSpace(line), "interface:"); ok {
				return strings.TrimSpace(value)
			}
		}
	}
	return ""
}

func darwinMemoryPressure(ctx context.Context) string {
	level, _ := unix.SysctlUint32("kern.memorystatus_vm_pressure_level")
	switch level {
	case 1:
		return "normal"
	case 2:
		return "warning"
	case 4:
		return "critical"
	}
	ctx, cancel := context.WithTimeout(ctx, 350*time.Millisecond)
	defer cancel()
	output, err := exec.CommandContext(ctx, "/usr/bin/memory_pressure", "-Q").Output()
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(output), "\n") {
		if value, ok := strings.CutPrefix(line, "System-wide memory free percentage:"); ok {
			return strings.TrimSpace(value) + " system-wide memory free"
		}
	}
	return ""
}

func readPlatformHost(ctx context.Context, sample *Sample) {
	facts := darwinHostFacts()
	sample.CPUModelName = facts.brand
	sample.CPUCores, sample.CPUThreads = facts.cores, facts.threads
	if strings.HasPrefix(facts.brand, "Apple ") {
		sample.GPUModelName = facts.brand + " GPU"
	}

	// Read cumulative ticks once. The Host view calculates busy CPU from
	// consecutive samples, with no sleep or subprocess on the CPU path.
	var ticks [4]uint32
	count := uint32(len(ticks))
	result, _, _ := darwinSyscall6(hostStatisticsAddr, machHost(), hostCPULoadInfo,
		uintptr(unsafe.Pointer(&ticks)), uintptr(unsafe.Pointer(&count)), 0, 0)
	if uint32(result) == 0 && count == uint32(len(ticks)) {
		var total uint64
		for _, tick := range ticks {
			total += uint64(tick)
		}
		sample.CPUTicksTotal = total
		sample.CPUTicksIdle = uint64(ticks[cpuStateIdle])
		sample.CPUTicksKnown = true
	}

	pages, err := ReadDarwinMemoryPages(ctx)
	if err != nil {
		return
	}
	sample.MemTotalBytes, sample.MemTotalBytesKnown = pages.Total, true
	sample.MemAvailableBytes, sample.MemAvailableBytesKnown = pages.AvailableBytes(), true
	sample.MemCachedBytes, sample.MemCachedBytesKnown = pages.CachedBytes, pages.CachedKnown
}

// DarwinMemoryPages is a vm_stat snapshot with reclaimable pages counted once.
type DarwinMemoryPages struct {
	Total, PageSize, Free, Speculative, Reclaimable uint64
	CachedBytes                                     uint64
	CachedKnown                                     bool
}

func (p DarwinMemoryPages) AvailableBytes() uint64 {
	return min(p.Total, (p.Free+p.Speculative+p.Reclaimable)*p.PageSize)
}

// ReadDarwinMemoryPages is shared by live host health and the diagnostic snapshot.
func ReadDarwinMemoryPages(ctx context.Context) (DarwinMemoryPages, error) {
	total := darwinHostFacts().memory
	if total == 0 {
		return DarwinMemoryPages{}, fmt.Errorf("physical memory size unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	output, err := exec.CommandContext(ctx, "vm_stat").Output()
	if err != nil {
		return DarwinMemoryPages{}, fmt.Errorf("vm_stat: %w", err)
	}

	counts := make(map[string]uint64)
	for _, line := range strings.Split(string(output), "\n") {
		key, raw, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		if n, err := strconv.ParseUint(strings.TrimSuffix(strings.TrimSpace(raw), "."), 10, 64); err == nil {
			counts[key] = n
		}
	}
	free, freeOK := counts["Pages free"]
	inactive, inactiveOK := counts["Pages inactive"]
	if !freeOK || !inactiveOK {
		return DarwinMemoryPages{}, fmt.Errorf("vm_stat: page counts unavailable")
	}
	speculative := counts["Pages speculative"]
	fileBacked, cachedKnown := counts["File-backed pages"]
	// Speculative pages are already counted as free. Inactive pages overlap
	// file-backed and purgeable pages, so use the larger reclaimable estimate.
	cached := fileBacked - min(fileBacked, speculative)
	reclaimable := max(inactive, cached+counts["Pages purgeable"])
	pageSize := uint64(os.Getpagesize())
	return DarwinMemoryPages{
		Total: total, PageSize: pageSize, Free: free, Speculative: speculative,
		Reclaimable: reclaimable, CachedBytes: cached * pageSize, CachedKnown: cachedKnown,
	}, nil
}
