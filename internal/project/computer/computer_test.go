package computer

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// calm is a computer without any trouble.
var calm = Sample{Threads: 10, LoadKnown: true, TicksKnown: true, MemoryTotal: 64 << 30, MemoryFree: 32 << 30, MemoryKnown: true,
	DiskTotal: 1e12, DiskFree: 5e11, DiskKnown: true, Celsius: 50, CelsiusKnown: true, Heat: "moderate"}

func TestWarnings(t *testing.T) {
	cases := map[string]struct {
		bad, still, good func(*Sample) // starts it, does not end it, ends it
		after            time.Duration // how long bad must last
		kind, reading    string
	}{
		"degrees": {func(s *Sample) { s.Celsius = 95 }, func(s *Sample) { s.Celsius = 88 }, func(s *Sample) { s.Celsius = 60 },
			25 * time.Second, Hot, "processor at 95 °C"},
		"macOS": {func(s *Sample) { s.CelsiusKnown, s.Heat = false, "heavy" }, func(s *Sample) { s.CelsiusKnown, s.Heat = false, "trapping" },
			func(s *Sample) { s.CelsiusKnown = false }, 0, Hot, "macOS slows it down against the heat"},
		"disk": {func(s *Sample) { s.DiskFree = 9e9 }, func(s *Sample) { s.DiskFree = 11e9 }, func(s *Sample) { s.DiskFree = 13e9 },
			0, Disk, "9.0 GB of 1000 GB free"},
		"small disk": {func(s *Sample) { s.DiskTotal, s.DiskFree = 1e11, 4e9 }, func(s *Sample) { s.DiskTotal, s.DiskFree = 1e11, 5.5e9 },
			func(s *Sample) { s.DiskTotal, s.DiskFree = 1e11, 7e9 }, 0, Disk, "4.0 GB of 100 GB free"},
		"memory": {func(s *Sample) { s.MemoryFree = 6 << 30 }, func(s *Sample) { s.MemoryFree = 7 << 30 }, func(s *Sample) { s.MemoryFree = 10 << 30 },
			0, Memory, "6.4 GB of 68 GB free"},
		"load": {func(s *Sample) { s.Load[0], s.Idle = 14, 0 }, func(s *Sample) { s.Load[0], s.Idle = 11, 0 }, func(s *Sample) { s.Load[0] = 2 },
			30 * time.Second, Load, "load 14.0 on 10 processor threads"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			w, at := &Watcher{}, time.Now()
			var ticks, idle uint64
			next := func(change func(*Sample)) Reading {
				s := calm
				s.At, s.Idle = at, 90
				change(&s)
				ticks, idle = ticks+100, idle+s.Idle
				s.Ticks, s.Idle = ticks, idle
				at = at.Add(Every)
				return w.add(s)
			}
			if r := next(func(*Sample) {}); len(r.Warnings) != 0 {
				t.Fatalf("warned of nothing: %+v", r.Warnings)
			}
			var r Reading
			begun := 0
			for range 7 {
				r = next(c.bad)
				begun += len(r.Begun)
			}
			if begun != 1 || len(r.Warnings) != 1 || r.Warnings[0].Kind != c.kind || r.Warnings[0].Reading != c.reading {
				t.Fatalf("after a while: begun %d, %+v", begun, r.Warnings)
			}
			for range 20 {
				if r = next(c.still); len(r.Warnings) != 1 || len(r.Begun) != 0 {
					t.Fatalf("it went and came: %+v", r)
				}
			}
			for range 20 {
				r = next(c.good)
			}
			if len(r.Warnings) != 0 {
				t.Errorf("it stayed: %+v", r.Warnings)
			}
		})
	}
}

// One look at the real computer, without the program that knows the heat.
func TestLook(t *testing.T) {
	w := New(t.TempDir())
	w.heat = func(context.Context) string { return "nominal" }
	r := w.Look(t.Context())
	if !r.LoadKnown || !r.TicksKnown || !r.MemoryKnown || !r.DiskKnown || r.Threads < 1 || r.CPU == "" ||
		r.MemoryFree == 0 || r.MemoryFree > r.MemoryTotal || r.DiskFree > r.DiskTotal || r.Heat != "nominal" {
		t.Errorf("%+v", r)
	}
	t.Logf("%+v", r.Sample)
}

func TestLinuxFiles(t *testing.T) {
	dir := t.TempDir()
	for name, text := range map[string]string{
		"proc/cpuinfo":                       "processor\t: 0\nmodel name\t: A Chip @ 3 GHz\n\nprocessor\t: 1\nmodel name\t: A Chip @ 3 GHz\n",
		"proc/loadavg":                       "1.50 0.75 0.25 2/900 12345\n",
		"proc/stat":                          "cpu  10 1 20 60 5 1 2 1 0 0\ncpu0 5 0 10 30 2 0 1 0 0 0\n",
		"proc/meminfo":                       "MemTotal:       2000 kB\nMemFree:         100 kB\nMemAvailable:   1000 kB\n",
		"sys/class/hwmon/hwmon0/name":        "nvme\n",
		"sys/class/hwmon/hwmon0/temp1_input": "99000\n",
		"sys/class/hwmon/hwmon1/name":        "coretemp\n",
		"sys/class/hwmon/hwmon1/temp1_label": "Package id 0\n",
		"sys/class/hwmon/hwmon1/temp1_input": "61500\n",
		"sys/class/hwmon/hwmon1/temp2_label": "Core 0\n",
		"sys/class/hwmon/hwmon1/temp2_input": "70000\n",
	} {
		file := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var got Sample
	readFrom(filepath.Join(dir, "proc"), filepath.Join(dir, "sys"), &got)
	want := Sample{CPU: "A Chip @ 3 GHz", Threads: 2, Load: [3]float64{1.5, 0.75, 0.25}, LoadKnown: true, Ticks: 100, Idle: 65, TicksKnown: true,
		MemoryTotal: 2000 << 10, MemoryFree: 1000 << 10, MemoryKnown: true, Celsius: 61.5, CelsiusKnown: true}
	if got != want {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
	got = Sample{}
	if readFrom(dir, dir, &got); got != (Sample{}) {
		t.Errorf("nothing is there, and yet %+v", got)
	}
}
