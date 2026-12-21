package usage

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

// agyProbes stubs both agy commands with usage printing the given text and
// counts how often each runs.
func agyProbes(t *testing.T, usage func() string) (models, usages *int) {
	t.Helper()
	t.Setenv("MARSHAL_NO_USAGE_PROBES", "")
	savedModels, savedUsage := agyModelsLister, agyUsageLister
	t.Cleanup(func() { agyModelsLister, agyUsageLister = savedModels, savedUsage; resetAgyOffer() })
	resetAgyOffer()
	models, usages = new(int), new(int)
	list := agyListing("gemini-4-neon-high", "claude-opus-5-5-high")
	agyModelsLister = func(ctx context.Context) ([]byte, error) {
		*models++
		return list(ctx)
	}
	agyUsageLister = func(context.Context) ([]byte, error) {
		*usages++
		return []byte(usage()), nil
	}
	return models, usages
}

func agyRow(group, window string, left float64, resets time.Time) string {
	return fmt.Sprintf("%s Models\t%s\t%g%%\t%s\n", group, window, left, resets.UTC().Format(time.RFC3339))
}

// agy is read at most every AgyQuotaEvery while it has room, and sooner
// only after an agy worker finished.
func TestAgyReadsBackOff(t *testing.T) {
	t0 := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	models, usages := agyProbes(t, func() string {
		return agyRow("Gemini", "Five Hour Limit", 40, t0.Add(3*time.Hour)) + agyRow("Claude and GPT", "Five Hour Limit", 70, t0.Add(3*time.Hour))
	})
	seen := filepath.Join(t.TempDir(), "private", "seen.json")
	read := func(at time.Time, wantModels, wantUsages int) {
		t.Helper()
		if q := ReadAgy(at, seen); !q.Known {
			t.Fatalf("reading at %v = %+v", at.Sub(t0), q)
		}
		if *models != wantModels || *usages != wantUsages {
			t.Fatalf("at +%v: agy models ran %d times, agy /usage %d times; want %d and %d", at.Sub(t0), *models, *usages, wantModels, wantUsages)
		}
	}
	read(t0, 1, 1)
	for m := 1; m < 12; m++ {
		read(t0.Add(time.Duration(m)*time.Minute), 1, 1) // the one-minute poll reads no CLI
	}
	read(t0.Add(AgyQuotaEvery), 2, 2)
	last := t0.Add(AgyQuotaEvery)
	NoteAgyUsed()
	read(last.Add(time.Minute), 2, 2) // used, but the last read is only a minute old
	read(last.Add(AgyAfterUseEvery), 2, 3)
	read(last.Add(AgyAfterUseEvery+time.Minute), 2, 3) // the regular interval again
}

// While every family is spent nothing can change before a reset: agy is not
// read again until the first family has room.
func TestAgySpentWaitsForTheReset(t *testing.T) {
	t.Run("idle", func(t *testing.T) { checkAgySpentHold(t, false) })
	t.Run("worker finished", func(t *testing.T) { checkAgySpentHold(t, true) })
}

func checkAgySpentHold(t *testing.T, finished bool) {
	t0 := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	geminiWeek, claudeFive, claudeWeek := t0.Add(48*time.Hour), t0.Add(2*time.Hour), t0.Add(26*time.Hour)
	models, usages := agyProbes(t, func() string {
		return agyRow("Gemini", "Weekly Limit", 0, geminiWeek) + agyRow("Gemini", "Five Hour Limit", 30, t0.Add(4*time.Hour)) +
			agyRow("Claude and GPT", "Five Hour Limit", 0, claudeFive) + agyRow("Claude and GPT", "Weekly Limit", 0, claudeWeek)
	})
	seen := filepath.Join(t.TempDir(), "private", "seen.json")
	ReadAgy(t0, seen)
	if *models != 1 || *usages != 1 {
		t.Fatalf("first read ran models %d, usage %d", *models, *usages)
	}
	if finished {
		NoteAgyUsed()
	}
	ReadAgy(t0.Add(AgyAfterUseEvery), seen)
	if *models != 1 || *usages != 1 {
		t.Fatalf("worker completion broke the hold: models %d, usage %d", *models, *usages)
	}
	// Claude and GPT has room again only when its weekly window resets too.
	for _, at := range []time.Duration{AgyQuotaEvery, time.Hour, 3 * time.Hour, 25 * time.Hour} {
		if q := ReadAgy(t0.Add(at), seen); !q.Known {
			t.Fatalf("held reading at +%v = %+v", at, q)
		}
		if *models != 1 || *usages != 1 {
			t.Fatalf("agy read while spent at +%v: models %d, usage %d", at, *models, *usages)
		}
	}
	ReadAgy(claudeWeek, seen)
	if *models != 2 || *usages != 2 {
		t.Fatalf("agy not read when Claude and GPT reset: models %d, usage %d", *models, *usages)
	}
}

func TestAgySpentUntil(t *testing.T) {
	now := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	w := func(label string, left float64, resets time.Duration) Window {
		return Window{Label: label, LeftPercent: left, ResetsAt: now.Add(resets)}
	}
	for _, tc := range []struct {
		name    string
		windows []Window
		want    time.Duration // 0: no hold
	}{
		{"room", []Window{w("Gemini 5h", 20, time.Hour), w("Claude and GPT 5h", 0, time.Hour)}, 0},
		{"one family spent", []Window{w("Gemini wk", 0, 48*time.Hour), w("Claude and GPT 5h", 3, time.Hour)}, 0},
		{"both spent", []Window{w("Gemini wk", 0, 48*time.Hour), w("Gemini 5h", 0, time.Hour), w("Claude and GPT 5h", 0, 3*time.Hour)}, 3 * time.Hour},
		{"a family waits for its last spent window", []Window{w("Gemini wk", 0, 48*time.Hour), w("Gemini 5h", 0, time.Hour), w("Claude and GPT 5h", 0, 3*time.Hour), w("Claude and GPT wk", 0, 50*time.Hour)}, 48 * time.Hour},
		{"a far reset is bounded", []Window{w("Gemini wk", 0, 40*24*time.Hour), w("Claude and GPT wk", 0, 30*24*time.Hour)}, agyHoldAtMost},
		{"no figures", nil, 0},
		{"disabled", []Window{{Label: "Gemini 5h", Disabled: true}}, 0},
	} {
		got := agySpentUntil(tc.windows, now)
		if tc.want == 0 && !got.IsZero() || tc.want != 0 && !got.Equal(now.Add(tc.want)) {
			t.Errorf("%s: spent until %v, want +%v", tc.name, got, tc.want)
		}
	}
}
