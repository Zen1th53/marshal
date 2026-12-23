package hostwatch

import (
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"os"
	"os/exec"
	"regexp"
	"slices"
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

//go:cgo_import_dynamic libc_host_statistics64 host_statistics64 "/usr/lib/libSystem.B.dylib"

var machHostSelfAddr, hostInfoAddr, hostStatisticsAddr, hostStatistics64Addr uintptr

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

const darwinProbeEvery = time.Minute

type platformSampler struct {
	mu       sync.Mutex
	probedAt time.Time
	route    string
	ifIndex  int
	pressure string
	gpuUse   float64
	gpuKnown bool

	notifyutil string // optional override for the notifyutil path
	thermal    string // heat level as a word; "" is unknown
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
		if iface == "" {
			iface = "en0"
		}
		index := 0
		if nic, err := net.InterfaceByName(iface); err == nil {
			index = nic.Index
		}
		pressure := darwinMemoryPressure(ctx)
		gpuUse, gpuKnown := darwinGPUUtilization(ctx)
		notifyutil := p.notifyutil
		if notifyutil == "" {
			notifyutil = darwinNotifyutil
		}
		thermal := darwinThermalPressure(ctx, notifyutil)
		if ctx.Err() != nil {
			return true
		}
		p.thermal = thermal
		p.probedAt, p.route, p.pressure = sample.At, iface, pressure
		p.ifIndex, p.gpuUse, p.gpuKnown = index, gpuUse, gpuKnown
	}
	sample.NetInterface = p.route
	sample.MemoryPressure = p.pressure
	sample.ThermalPressure = p.thermal
	sample.GPUUtilizationPercent, sample.GPUUtilizationKnown = p.gpuUse, p.gpuKnown
	readDarwinInterfaceCounters(p.ifIndex, sample)
	return true
}

// NET_RT_IFLIST2 exposes 64-bit link counters without a subprocess or a
// privileged routing socket. The interface index is resolved on the slow path.
func readDarwinInterfaceCounters(index int, sample *Sample) {
	if index == 0 {
		return
	}
	data, err := syscall.RouteRIB(unix.NET_RT_IFLIST2, index)
	if err != nil {
		return
	}
	for len(data) >= 4 {
		size := int(*(*uint16)(unsafe.Pointer(&data[0])))
		if size < 4 || size > len(data) {
			return
		}
		if size >= unix.SizeofIfMsghdr2 && data[2] == unix.RTM_VERSION && data[3] == unix.RTM_IFINFO2 {
			msg := (*unix.IfMsghdr2)(unsafe.Pointer(&data[0]))
			if int(msg.Index) == index {
				sample.NetRxBytes, sample.NetTxBytes = msg.Data.Ibytes, msg.Data.Obytes
				sample.NetRxBytesKnown, sample.NetTxBytesKnown = true, true
				return
			}
		}
		data = data[size:]
	}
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
	// A restricted process may be able to read the routing table even when
	// it cannot open the routing socket used by route(8).
	output, err := exec.CommandContext(ctx, "/usr/sbin/netstat", "-rn").Output()
	if err == nil {
		netif := -1
		for _, line := range strings.Split(string(output), "\n") {
			fields := strings.Fields(line)
			if len(fields) == 0 {
				continue
			}
			if fields[0] == "Destination" {
				netif = slices.Index(fields, "Netif")
			}
			if fields[0] == "default" && netif >= 0 && netif < len(fields) {
				return fields[netif]
			}
		}
	}
	return ""
}

var darwinGPUUse = regexp.MustCompile(`"Device Utilization %"\s*=\s*([0-9]+)(?:[, }]|$)`)

func darwinGPUUtilization(ctx context.Context) (float64, bool) {
	ctx, cancel := context.WithTimeout(ctx, 350*time.Millisecond)
	defer cancel()
	output, err := exec.CommandContext(ctx, "/usr/sbin/ioreg", "-r", "-c", "IOAccelerator", "-d", "1", "-w", "0").Output()
	if err != nil {
		return 0, false
	}
	var busiest float64
	var known bool
	for _, line := range strings.Split(string(output), "\n") {
		if !strings.Contains(line, `"PerformanceStatistics"`) {
			continue
		}
		if match := darwinGPUUse.FindStringSubmatch(line); match != nil {
			if use, err := strconv.ParseFloat(match[1], 64); err == nil && use <= 100 {
				busiest, known = max(busiest, use), true
			}
		}
	}
	return busiest, known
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
	if raw, err := unix.SysctlRaw("vm.loadavg"); err == nil {
		readDarwinLoad(raw, sample)
	}

	pages, err := ReadDarwinMemoryPages(ctx)
	if err != nil {
		return
	}
	sample.MemTotalBytes, sample.MemTotalBytesKnown = pages.Total, true
	sample.MemAvailableBytes, sample.MemAvailableBytesKnown = pages.AvailableBytes(), true
	sample.MemCachedBytes, sample.MemCachedBytesKnown = pages.CachedBytes, pages.CachedKnown
}

// DarwinMemoryPages is a Mach VM snapshot with reclaimable pages counted once.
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
	// HOST_VM_INFO64, vm_statistics64 through revision 1. Request the
	// prefix ending with total_uncompressed_pages_in_compressor. As in
	// vm_stat, speculative pages are included in the free count.
	var pages struct {
		free, active, inactive, wired             uint32
		counters                                  [9]uint64
		purgeable, speculative                    uint32
		compression                               [4]uint64
		compressor, throttled, external, internal uint32
		uncompressed                              uint64
	}
	const hostVMInfo64 = 4
	count := uint32(unsafe.Sizeof(pages) / 4)
	rc, _, _ := darwinSyscall6(hostStatistics64Addr, machHost(), hostVMInfo64,
		uintptr(unsafe.Pointer(&pages)), uintptr(unsafe.Pointer(&count)), 0, 0)
	if uint32(rc) != 0 || count < uint32(unsafe.Sizeof(pages)/4) {
		return DarwinMemoryPages{}, fmt.Errorf("host_statistics64: page counts unavailable")
	}
	speculative := uint64(pages.speculative)
	free := uint64(pages.free) - min(uint64(pages.free), speculative)
	cached := uint64(pages.external) - min(uint64(pages.external), speculative)
	reclaimable := max(uint64(pages.inactive), cached+uint64(pages.purgeable))
	pageSize := uint64(os.Getpagesize())
	return DarwinMemoryPages{
		Total: total, PageSize: pageSize, Free: free, Speculative: speculative,
		Reclaimable: reclaimable, CachedBytes: cached * pageSize, CachedKnown: true,
	}, nil
}

// readDarwinLoad reads the kernel's struct loadavg: three 32-bit numbers, and at
// the next 8-byte place the 64-bit scale they are counted in.
func readDarwinLoad(raw []byte, sample *Sample) {
	if len(raw) != 24 {
		return
	}
	scale := float64(int64(binary.NativeEndian.Uint64(raw[16:])))
	if scale <= 0 {
		return
	}
	for i, load := range []*float64{&sample.CPULoadAvg1, &sample.CPULoadAvg5, &sample.CPULoadAvg15} {
		*load = float64(binary.NativeEndian.Uint32(raw[4*i:])) / scale
	}
	sample.CPULoadAvgKnown = true
}
