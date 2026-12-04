//go:build darwin

package resources

import (
	"context"
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

func readPlatformCPU() (string, string, error) {
	brand, err := unix.Sysctl("machdep.cpu.brand_string")
	if err != nil {
		return "", "", err
	}
	brand = strings.TrimSpace(brand)
	if brand == "" {
		return "", "", fmt.Errorf("empty cpu brand string")
	}
	return brand, "sysctl", nil
}

func readPlatformMemory() (Memory, error) {
	total, err := sysctlUint("hw.memsize")
	if err != nil || total == 0 {
		return Memory{}, fmt.Errorf("sysctl hw.memsize: %w", err)
	}
	pageSize, err := sysctlUint("hw.pagesize")
	if err != nil || pageSize == 0 {
		pageSize = uint64(os.Getpagesize())
	}
	free, speculative, purgeable, ok := readDarwinPageCounts(pageSize)
	if !ok {
		return Memory{}, fmt.Errorf("vm_stat: page counts unavailable")
	}
	swapTotal, swapUsed := readDarwinSwap()
	return computeDarwinMemory(total, pageSize, free, speculative, 0, purgeable, swapTotal, swapUsed), nil
}

func readDarwinPageCounts(_ uint64) (free, speculative, purgeable uint64, ok bool) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, "vm_stat").Output()
	if err != nil {
		return 0, 0, 0, false
	}
	for _, line := range strings.Split(string(output), "\n") {
		line = strings.TrimSpace(line)
		parts := strings.SplitN(line, ":", 2)
		if len(parts) != 2 {
			continue
		}
		value := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(parts[1]), "."))
		value = strings.ReplaceAll(value, ".", "")
		n, parseErr := strconv.ParseUint(value, 10, 64)
		if parseErr != nil {
			continue
		}
		switch parts[0] {
		case "Pages free":
			free = n
		case "Pages speculative":
			speculative = n
		case "Pages purgeable":
			purgeable = n
		}
	}
	return free, speculative, purgeable, free+speculative+purgeable > 0
}

func computeDarwinMemory(total, pageSize, free, speculative, external, purgeable, swapTotal, swapUsed uint64) Memory {
	available := (free + speculative + external + purgeable) * pageSize
	if available > total {
		available = total
	}
	return Memory{
		TotalBytes:     total,
		AvailableBytes: available,
		SwapTotalBytes: swapTotal,
		SwapUsedBytes:  swapUsed,
		Source:         "sysctl/vm_stat",
	}
}

func sysctlUint(name string) (uint64, error) {
	raw, err := unix.SysctlRaw(name)
	if err != nil {
		return 0, err
	}
	switch len(raw) {
	case 4:
		return uint64(binary.LittleEndian.Uint32(raw)), nil
	case 8:
		return binary.LittleEndian.Uint64(raw), nil
	default:
		return 0, fmt.Errorf("unexpected sysctl %s size %d", name, len(raw))
	}
}

func readDarwinSwap() (total, used uint64) {
	raw, err := unix.SysctlRaw("vm.swapusage")
	if err != nil || len(raw) < 24 {
		return 0, 0
	}
	return binary.LittleEndian.Uint64(raw[0:8]), binary.LittleEndian.Uint64(raw[16:24])
}
