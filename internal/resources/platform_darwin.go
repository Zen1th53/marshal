//go:build darwin

package resources

import (
	"context"
	"encoding/binary"
	"fmt"
	"strings"

	"github.com/Zen1th53/marshal/internal/hostwatch"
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
	pages, err := hostwatch.ReadDarwinMemoryPages(context.Background())
	if err != nil {
		return Memory{}, err
	}
	swapTotal, swapUsed := readDarwinSwap()
	return computeDarwinMemory(pages.Total, pages.PageSize, pages.Free, pages.Speculative, pages.Reclaimable, 0, swapTotal, swapUsed), nil
}

func computeDarwinMemory(total, pageSize, free, speculative, reclaimable, purgeable, swapTotal, swapUsed uint64) Memory {
	pages := hostwatch.DarwinMemoryPages{
		Total: total, PageSize: pageSize, Free: free, Speculative: speculative,
		Reclaimable: reclaimable + purgeable,
	}
	return Memory{
		TotalBytes:     total,
		AvailableBytes: pages.AvailableBytes(),
		SwapTotalBytes: swapTotal,
		SwapUsedBytes:  swapUsed,
		Source:         "sysctl/vm_stat",
	}
}

func readDarwinSwap() (total, used uint64) {
	raw, err := unix.SysctlRaw("vm.swapusage")
	if err != nil || len(raw) < 24 {
		return 0, 0
	}
	return binary.LittleEndian.Uint64(raw[0:8]), binary.LittleEndian.Uint64(raw[16:24])
}
