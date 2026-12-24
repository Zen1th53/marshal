package graphics

import (
	"context"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Card is a graphics card. A value counts only with its Known.
type Card struct {
	Name         string
	Celsius      float64
	CelsiusKnown bool
	Busy         float64 // percent
	BusyKnown    bool
	Used, Total  uint64 // bytes of its own memory
	MemoryKnown  bool
}

const (
	often  = 15 * time.Second // between two starts of a program
	seldom = 5 * time.Minute  // the same, after it told nothing
)

// Reader reads the cards again and again. It is for one goroutine.
type Reader struct {
	sys  string
	ask  func(context.Context) []Card // starts a program; nil where there is none
	at   time.Time
	last []Card
}

// New returns a reader for this computer.
func New() *Reader { return &Reader{sys: "/sys", ask: ask} }

// WithoutPrograms keeps the reader from starting a program.
func (r *Reader) WithoutPrograms() { r.ask = nil }

// Read returns the cards that tell something about themselves. A card that
// sleeps is not woken for it, and is left out.
func (r *Reader) Read(ctx context.Context) []Card {
	cards := fromFiles(r.sys)
	if r.ask == nil {
		return cards
	}
	if asleep(r.sys) {
		r.last, r.at = nil, time.Time{}
		return cards
	}
	pause := often
	if len(r.last) == 0 {
		pause = seldom
	}
	if r.at.IsZero() || time.Since(r.at) >= pause {
		r.last, r.at = r.ask(ctx), time.Now()
	}
	return append(cards, r.last...)
}

// fromFiles reads the cards that Linux tells about in files: those of AMD.
func fromFiles(sys string) (cards []Card) {
	devices, _ := filepath.Glob(filepath.Join(sys, "class/drm/card*/device"))
	for _, device := range devices {
		if strings.Contains(filepath.Base(filepath.Dir(device)), "-") || // an outlet of a card
			text(filepath.Join(device, "vendor")) != "0x1002" || text(filepath.Join(device, "power/runtime_status")) == "suspended" {
			continue
		}
		c := Card{Name: text(filepath.Join(device, "product_name"))}
		if c.Name == "" {
			c.Name = "AMD graphics"
		}
		c.Busy, c.BusyKnown = number(text(filepath.Join(device, "gpu_busy_percent")), 100)
		used, known := number(text(filepath.Join(device, "mem_info_vram_used")), 1<<50)
		total, too := number(text(filepath.Join(device, "mem_info_vram_total")), 1<<50)
		if known && too && total > 0 {
			c.Used, c.Total, c.MemoryKnown = uint64(used), uint64(total), true
		}
		inputs, _ := filepath.Glob(filepath.Join(device, "hwmon/hwmon*/temp1_input"))
		for _, input := range inputs {
			if milli, ok := number(text(input), 150_000); ok && milli > 0 {
				c.Celsius, c.CelsiusKnown = milli/1000, true
			}
		}
		if c.BusyKnown || c.MemoryKnown || c.CelsiusKnown {
			cards = append(cards, c)
		}
	}
	return cards
}

// asleep says that there are cards of NVIDIA and that all of them sleep.
func asleep(sys string) bool {
	states, _ := filepath.Glob(filepath.Join(sys, "bus/pci/drivers/nvidia/*/power/runtime_status"))
	return len(states) > 0 && !slices.ContainsFunc(states, func(file string) bool { return text(file) != "suspended" })
}

// fromNvidia reads the answer of NVIDIA's own program, a line for each card. A
// value that a card does not tell stands there as words.
func fromNvidia(out string) (cards []Card) {
	for line := range strings.Lines(out) {
		f := strings.Split(line, ",")
		if len(f) != 5 {
			continue
		}
		for i := range f {
			f[i] = strings.TrimSpace(f[i])
		}
		c := Card{Name: f[0]}
		c.Celsius, c.CelsiusKnown = number(f[1], 150)
		c.Busy, c.BusyKnown = number(f[2], 100)
		used, known := number(f[3], 1<<30)
		total, too := number(f[4], 1<<30)
		if known && too && total > 0 {
			c.Used, c.Total, c.MemoryKnown = uint64(used)<<20, uint64(total)<<20, true
		}
		cards = append(cards, c)
	}
	return cards
}

var (
	macModel = regexp.MustCompile(`(?m)^\s*"model" = "([^"]+)"`)
	macBusy  = regexp.MustCompile(`"Device Utilization %"=([0-9]+)`)
)

// fromMac reads what macOS lists about its graphics. It tells no temperature, and
// the memory is the computer's own.
func fromMac(out string) (cards []Card) {
	for part := range strings.SplitSeq(out, "\n+-o ") {
		busy := macBusy.FindStringSubmatch(part)
		if busy == nil {
			continue
		}
		c := Card{Name: "Graphics"}
		if model := macModel.FindStringSubmatch(part); model != nil {
			c.Name = model[1]
		}
		c.Busy, c.BusyKnown = number(busy[1], 100)
		cards = append(cards, c)
	}
	return cards
}

// output is what a program prints, or "" when it fails or takes too long.
func output(ctx context.Context, name string, args ...string) string {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).Output()
	if err != nil {
		return ""
	}
	return string(out)
}

func number(text string, most float64) (float64, bool) {
	n, err := strconv.ParseFloat(text, 64)
	if err != nil || !(n >= 0 && n <= most) {
		return 0, false
	}
	return n, true
}
