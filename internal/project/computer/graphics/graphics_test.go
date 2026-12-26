package graphics

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func write(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		file := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(text+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCards(t *testing.T) {
	sys := t.TempDir()
	write(t, sys, map[string]string{
		"class/drm/card0/device/vendor":                     "0x1002",
		"class/drm/card0/device/gpu_busy_percent":           "7",
		"class/drm/card0/device/mem_info_vram_used":         "1000",
		"class/drm/card0/device/mem_info_vram_total":        "4000",
		"class/drm/card0/device/hwmon/hwmon3/temp1_input":   "91000",
		"class/drm/card0-DP-1/device/vendor":                "0x1002",
		"class/drm/card1/device/vendor":                     "0x8086",
		"class/drm/card2/device/vendor":                     "0x1002",
		"class/drm/card2/device/power/runtime_status":       "suspended",
		"class/drm/card2/device/gpu_busy_percent":           "0",
		"bus/pci/drivers/nvidia/01:00/power/runtime_status": "active",
	})
	amd := Card{Name: "AMD graphics", Celsius: 91, CelsiusKnown: true, Busy: 7, BusyKnown: true, Used: 1000, Total: 4000, MemoryKnown: true}
	other := fromNvidia("GeForce X, 61, [N/A], 1024, 8192\nnot a card\n")
	if want := (Card{Name: "GeForce X", Celsius: 61, CelsiusKnown: true, Used: 1 << 30, Total: 8 << 30, MemoryKnown: true}); len(other) != 1 || other[0] != want {
		t.Errorf("%+v", other)
	}
	asked := 0
	r := &Reader{sys: sys, ask: func(context.Context) []Card { asked++; return other }}
	for range 3 {
		if got := r.Read(t.Context()); !reflect.DeepEqual(got, []Card{amd, other[0]}) {
			t.Fatalf("%+v", got)
		}
	}
	write(t, sys, map[string]string{"bus/pci/drivers/nvidia/01:00/power/runtime_status": "suspended"})
	if got := r.Read(t.Context()); len(got) != 1 || asked != 1 {
		t.Errorf("asleep: %+v, asked %d times", got, asked)
	}
	r = &Reader{sys: t.TempDir(), ask: func(context.Context) []Card { asked++; return nil }}
	r.Read(t.Context())
	if got := r.Read(t.Context()); len(got) != 0 || asked != 2 {
		t.Errorf("none: %+v, asked %d times", got, asked)
	}
	mac := fromMac("+-o AGXAcceleratorG16X  <class AGX>\n    {\n      \"PerformanceStatistics\" = {\"Tiler Utilization %\"=3,\"Device Utilization %\"=42}\n      \"model\" = \"Apple M4\"\n    }\n")
	if len(mac) != 1 || mac[0] != (Card{Name: "Apple M4", Busy: 42, BusyKnown: true}) {
		t.Errorf("%+v", mac)
	}
}
