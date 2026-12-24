package drives

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestDrives(t *testing.T) {
	sys := t.TempDir()
	for name, text := range map[string]string{
		"hwmon0/name": "nvme", "hwmon0/device/model": "Fast One   ", "hwmon0/temp1_input": "76850", "hwmon0/temp2_input": "90000",
		"hwmon1/name": "coretemp", "hwmon1/temp1_input": "50000",
		"hwmon2/name": "drivetemp", "hwmon2/temp1_input": "41000", "hwmon2/device/block/sda/queue/rotational": "1",
		"hwmon3/name": "drivetemp", "hwmon3/temp1_input": "42000", "hwmon3/device/block/sdb/queue/rotational": "0",
		"hwmon4/name": "nvme", "hwmon4/temp1_input": "-273000",
	} {
		file := filepath.Join(sys, "class/hwmon", name)
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(text+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want := []Drive{{"Fast One", 76.85, 75, "hwmon0"}, {"", 41, 60, "hwmon2"}, {"", 42, 75, "hwmon3"}}
	if got := from(sys); !reflect.DeepEqual(got, want) {
		t.Errorf("%+v", got)
	}
}
