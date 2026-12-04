//go:build darwin

package resources

import (
	"encoding/binary"
	"fmt"
	"os"
	"strings"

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
	var free, speculative, external, purgeable uint64
	if n, err := sysctlUint("vm.page_free_count"); err == nil {
		free = n
	}
	if n, err := sysctlUint("vm.page_speculative_count"); err == nil {
		speculative = n
	}
	if n, err := sysctlUint("vm.page_pageable_external_count"); err == nil {
		external = n
	}
	if n, err := sysctlUint("vm.page_purgeable_count"); err == nil {
		purgeable = n
	}
	swapTotal, swapUsed := readDarwinSwap()
	return computeDarwinMemory(total, pageSize, free, speculative, external, purgeable, swapTotal, swapUsed), nil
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
		Source:         "sysctl",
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
