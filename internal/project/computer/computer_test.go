package computer

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/project/computer/disks"
	"github.com/Zen1th53/marshal/internal/project/computer/drives"
	"github.com/Zen1th53/marshal/internal/project/computer/graphics"
)

// calm is a computer without any trouble.
var calm = Sample{Threads: 10, LoadKnown: true, TicksKnown: true, MemoryTotal: 64 << 30, MemoryFree: 32 << 30, MemoryKnown: true,
	DiskTotal: 1e12, DiskFree: 5e11, DiskKnown: true, Celsius: 50, CelsiusKnown: true, Heat: "moderate"}

func TestWarnings(t *testing.T) {
	count := new(uint64) // how often the processor slowed itself down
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
		"slowed down": {func(s *Sample) { *count += 20 }, func(s *Sample) { *count += 6 }, func(*Sample) {},
			30 * time.Second, Throttled, "about 240 times a minute"},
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
				s.Slowed, s.SlowedKnown = *count, true
				ticks, idle = ticks+100, idle+s.Idle
				s.Ticks, s.Idle = ticks, idle
				at = at.Add(Every)
				return w.add(s, Devices{})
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
	w := &Watcher{folder: t.TempDir(), heat: func(context.Context) string { return "nominal" }}
	r := w.Look(t.Context())
	if r.LoadKnown != (runtime.GOOS != "windows") || !r.TicksKnown || !r.MemoryKnown || !r.DiskKnown || r.Threads < 1 ||
		r.MemoryFree == 0 || r.MemoryFree > r.MemoryTotal || r.DiskFree > r.DiskTotal || r.Heat != "nominal" {
		t.Errorf("%+v", r)
	}
	t.Logf("%+v", r.Sample)
}

func TestLinuxFiles(t *testing.T) {
	dir := t.TempDir()
	for name, text := range map[string]string{
		"proc/cpuinfo": "processor\t: 0\nmodel name\t: A Chip @ 3 GHz\n\nprocessor\t: 1\nmodel name\t: A Chip @ 3 GHz\n",
		"proc/loadavg": "1.50 0.75 0.25 2/900 12345\n",
		"proc/stat":    "cpu  10 1 20 60 5 1 2 1 0 0\ncpu0 5 0 10 30 2 0 1 0 0 0\n",
		"proc/meminfo": "MemTotal:       2000 kB\nMemFree:         100 kB\nMemAvailable:   1000 kB\n",
		"sys/devices/system/cpu/cpu0/thermal_throttle/package_throttle_count": "7\n",
		"sys/devices/system/cpu/cpu0/topology/physical_package_id":            "0\n",
		"sys/devices/system/cpu/cpu1/thermal_throttle/package_throttle_count": "7\n",
		"sys/devices/system/cpu/cpu1/topology/physical_package_id":            "0\n",
		"sys/devices/system/cpu/cpu2/thermal_throttle/package_throttle_count": "2\n",
		"sys/devices/system/cpu/cpu2/topology/physical_package_id":            "1\n",
		"sys/class/hwmon/hwmon0/name":                                         "nvme\n",
		"sys/class/hwmon/hwmon0/temp1_input":                                  "99000\n",
		"sys/class/hwmon/hwmon1/name":                                         "coretemp\n",
		"sys/class/hwmon/hwmon1/temp1_label":                                  "Package id 0\n",
		"sys/class/hwmon/hwmon1/temp1_input":                                  "61500\n",
		"sys/class/hwmon/hwmon1/temp2_label":                                  "Core 0\n",
		"sys/class/hwmon/hwmon1/temp2_input":                                  "70000\n",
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
	want := Sample{Threads: 2, Load: [3]float64{1.5, 0.75, 0.25}, LoadKnown: true, Ticks: 100, Idle: 65, TicksKnown: true,
		MemoryTotal: 2000 << 10, MemoryFree: 1000 << 10, MemoryKnown: true, Celsius: 61.5, CelsiusKnown: true, Slowed: 9, SlowedKnown: true}
	if got != want {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
	got = Sample{}
	if readFrom(dir, dir, &got); got != (Sample{}) {
		t.Errorf("nothing is there, and yet %+v", got)
	}
}

// Two of a kind are warned of by themselves, and nothing is said of a disk that
// Marshal does not fill.
func TestWarningsOfDevices(t *testing.T) {
	w, at := &Watcher{}, time.Now()
	look := func(first, second, drive float64, free uint64) (kinds, begun []string) {
		at = at.Add(Every)
		s := calm
		s.At = at
		r := w.add(s, Devices{
			Cards:  []graphics.Card{{Name: "One", Celsius: first, CelsiusKnown: true}, {Name: "Two", Celsius: second, CelsiusKnown: true}, {Name: "Three"}},
			Drives: []drives.Drive{{Key: "a", Celsius: drive, Hot: 75}},
			Disks: []disks.Disk{{Place: "/work", Total: 1e12, Project: true}, {Place: "/", Total: 1e12, Free: free, System: true},
				{Place: "/cache", Total: 1e12, Free: 5e11, GoCache: true}, {Place: "/films", Total: 1e12}},
		})
		for _, one := range r.Warnings {
			kinds = append(kinds, one.Kind+" "+one.Name)
		}
		for _, one := range r.Begun {
			begun = append(begun, one.Kind+" "+one.Name)
		}
		return kinds, begun
	}
	for _, c := range []struct {
		first, second, drive float64
		free                 uint64
		kinds, begun         []string
	}{
		{60, 60, 50, 5e11, nil, nil},
		{90, 60, 50, 5e9, []string{"graphics One", "disks /"}, []string{"graphics One", "disks /"}},
		{82, 82, 80, 11e9, []string{"graphics One", "drive ", "disks /"}, []string{"drive "}},
		{60, 90, 71, 5e11, []string{"graphics Two", "drive "}, []string{"graphics Two"}},
		{60, 79, 69, 5e11, nil, nil},
	} {
		if kinds, begun := look(c.first, c.second, c.drive, c.free); !slices.Equal(kinds, c.kinds) || !slices.Equal(begun, c.begun) {
			t.Errorf("%+v: %q, begun %q", c, kinds, begun)
		}
	}
	w.Guard = func() Guard { return Guard{Off: true} }
	if kinds, _ := look(99, 99, 99, 5e9); !slices.Equal(kinds, []string{"disks /"}) {
		t.Errorf("switched off: %q", kinds)
	}
}

// What the user chooses counts from the next look on.
func TestGuard(t *testing.T) {
	w, at, chosen := &Watcher{}, time.Now(), Guard{}
	w.Guard = func() Guard { return chosen }
	warns := func(celsius float64) bool {
		at = at.Add(Every)
		s := calm
		s.At, s.Celsius = at, celsius
		return len(w.add(s, Devices{}).Warnings) == 1
	}
	if warns(80) {
		t.Error("80 °C is no trouble as usual")
	}
	chosen = Guard{From: 75, Until: 70, Over: time.Second}
	if !warns(80) || !warns(72) || warns(69) {
		t.Error("the chosen temperatures do not count")
	}
	chosen.Off = true
	if warns(99) {
		t.Error("switched off, and yet a warning")
	}
	for _, bad := range []Guard{{From: 80, Until: 80}, {From: 200}, {From: math.NaN()}, {Over: 2 * time.Minute}, {Until: -1}} {
		if bad.Check() == nil || bad.Sound() != Usual {
			t.Errorf("%+v is taken: %+v", bad, bad.Sound())
		}
	}
	if g := (Guard{From: 70}); g.Check() != nil || g.Sound() != (Guard{From: 70, Until: 65, Over: 30 * time.Second}) {
		t.Errorf("%+v", g.Sound())
	}
}
