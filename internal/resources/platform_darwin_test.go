//go:build darwin

package resources

import (
	"context"
	"net/http"
	"os"
	"testing"
)

func TestDarwinPlatformMemoryReportsRealRAM(t *testing.T) {
	mem, err := readPlatformMemory()
	if err != nil {
		t.Fatalf("readPlatformMemory: %v", err)
	}
	if mem.TotalBytes == 0 {
		t.Fatalf("expected non-zero TotalBytes, got %+v", mem)
	}
	if mem.AvailableBytes == 0 {
		t.Fatalf("expected non-zero AvailableBytes, got %+v", mem)
	}
	if mem.AvailableBytes > mem.TotalBytes {
		t.Fatalf("AvailableBytes (%d) exceeded TotalBytes (%d)", mem.AvailableBytes, mem.TotalBytes)
	}
	if mem.Source != "sysctl/vm_stat" {
		t.Fatalf("Source = %q, want sysctl/vm_stat", mem.Source)
	}

	c := NewCollector()
	c.LookPath = func(string) (string, error) { return "", os.ErrNotExist }
	c.HTTPClient = &http.Client{Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) { return nil, os.ErrNotExist })}
	snapshot := c.Collect(context.Background(), t.TempDir())
	if snapshot.Memory.TotalBytes == 0 || snapshot.Memory.AvailableBytes == 0 {
		t.Fatalf("Collect reported zero RAM on darwin: %+v", snapshot.Memory)
	}
	if snapshot.Memory.Source != "sysctl/vm_stat" {
		t.Fatalf("Collect memory source = %q, want sysctl/vm_stat", snapshot.Memory.Source)
	}
}

func TestComputeDarwinMemoryClampsAvailableToTotal(t *testing.T) {
	const page = 16384
	got := computeDarwinMemory(16<<30, page, 100000, 5000, 200000, 1000, 2<<30, 1<<30)
	wantAvail := uint64(100000+5000+200000+1000) * page
	if got.TotalBytes != 16<<30 || got.AvailableBytes != wantAvail || got.SwapTotalBytes != 2<<30 || got.SwapUsedBytes != 1<<30 || got.Source != "sysctl/vm_stat" {
		t.Fatalf("computeDarwinMemory = %+v, want avail=%d", got, wantAvail)
	}
	clamped := computeDarwinMemory(1<<30, page, 100000, 0, 100000, 0, 0, 0)
	if clamped.AvailableBytes != 1<<30 {
		t.Fatalf("expected AvailableBytes clamped to total 1 GiB, got %d", clamped.AvailableBytes)
	}
}
